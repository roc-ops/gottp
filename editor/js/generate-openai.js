/**
 * A ModelRunner (see js/generate-core.js) backed by a model server with an
 * OpenAI-compatible chat-completions endpoint (#608): Ollama
 * (http://localhost:11434/v1), LM Studio (http://localhost:1234/v1),
 * llama.cpp's llama-server (http://localhost:8080/v1) and vLLM. One runner
 * covers them all; what differs between them is only how the model's
 * context size is found and whether the server counts tokens:
 *
 * - Ollama: GET /api/ps → the running model's context_length (the context
 *   the server actually gives a request, often far below the model's own
 *   maximum: Ollama sizes it from the GPU's memory); else POST /api/show →
 *   serving_context_length, or num_ctx in its parameters. model_info's
 *   <arch>.context_length is the model's maximum: it caps the figure but
 *   is never taken alone, since Ollama cuts a longer prompt silently.
 *   Ollama has no tokenize endpoint.
 * - LM Studio: GET /api/v1/models → the model's loaded_instances[].config
 *   .context_length (its max_context_length is the model's maximum, not
 *   what it was loaded with). LM Studio has no tokenize endpoint.
 * - llama.cpp: GET /props → default_generation_settings.n_ctx (one slot's
 *   context), and POST /tokenize counts tokens.
 * - vLLM: GET /v1/models → data[].max_model_len.
 *
 * When the server reports no context size, the person types it in
 * (opts.contextTokens, which always wins). load() checks the connection,
 * finds the model (a one-token reply, which also loads a model the server
 * loads on demand), and finds the context size; runner.contextTokens then
 * holds it for the panel's prompt fit.
 *
 * The browser calls the server directly: nothing is proxied. A fetch that
 * fails outright from a page on another origin is nearly always CORS (or,
 * in Safari, mixed content: Safari blocks http://localhost from an https
 * page), so the error says how to allow this page's origin.
 *
 * Loaded as a plain script in the editor (the global GenerateOpenAI) and as
 * a CommonJS module by editor/test/generate-openai.test.js, which drives it
 * through a fake fetch for each server shape and never calls a server.
 */
(function (root) {
    'use strict';

    /** The servers offered in the panel, with their usual base URLs. */
    const PRESETS = [
        { kind: 'ollama', label: 'Ollama', baseURL: 'http://localhost:11434/v1' },
        { kind: 'lmstudio', label: 'LM Studio', baseURL: 'http://localhost:1234/v1' },
        { kind: 'llamacpp', label: 'llama.cpp (llama-server)', baseURL: 'http://localhost:8080/v1' },
    ];

    /** What each kind is called in a candidate's name and in provenance. */
    const KIND_NAMES = { ollama: 'ollama', lmstudio: 'lm-studio', llamacpp: 'llama.cpp', vllm: 'vllm', openai: 'openai-compatible' };

    /** How long a metadata request may take before the panel gives up on it. */
    const META_TIMEOUT_MS = 20000;
    /** How long the first, one-token reply may take: it may load the model. */
    const WARMUP_TIMEOUT_MS = 300000;
    /** How many times a 503 "loading" reply is retried (2 s apart). */
    const LOADING_RETRIES = 60;

    function abortError() {
        try {
            return new DOMException('generation aborted', 'AbortError');
        } catch (e) {
            const err = new Error('generation aborted');
            err.name = 'AbortError';
            return err;
        }
    }

    function isAbort(err) {
        return !!err && err.name === 'AbortError';
    }

    /** runnerError is an Error with a code the panel and tests can test. */
    function runnerError(code, message, extra) {
        return Object.assign(new Error(message), { code }, extra || {});
    }

    /**
     * normalizeBaseURL checks a base URL and tidies it: http or https only,
     * no trailing slash, and /v1 added when the URL has no path at all
     * ("http://localhost:11434" → "http://localhost:11434/v1").
     */
    function normalizeBaseURL(text) {
        const s = String(text || '').trim();
        if (!s) throw runnerError('bad-url', 'Give the server\'s base URL, for example http://localhost:11434/v1.');
        let u;
        try {
            u = new URL(s);
        } catch (e) {
            throw runnerError('bad-url', `${s} is not a URL: give one like http://localhost:11434/v1.`);
        }
        if (u.protocol !== 'http:' && u.protocol !== 'https:') {
            throw runnerError('bad-url', `${s} is not an http or https URL.`);
        }
        if (u.username || u.password) {
            throw runnerError('bad-url', 'Put the API key in its own field, not in the URL.');
        }
        let path = u.pathname.replace(/\/+$/, '');
        if (path === '') path = '/v1';
        return `${u.protocol}//${u.host}${path}`;
    }

    /** serverRoot is the base URL without its trailing /v1: where the servers' own APIs live. */
    function serverRoot(baseURL) {
        return baseURL.replace(/\/v1$/, '');
    }

    function hostOf(baseURL) {
        try {
            return new URL(baseURL).hostname.replace(/^\[|\]$/g, '').toLowerCase();
        } catch (e) {
            return '';
        }
    }

    /**
     * isLoopback reports whether a URL's host is this machine: localhost (or
     * a name under .localhost), 127.0.0.0/8, or ::1. Anything else means the
     * samples leave the machine.
     */
    function isLoopback(url) {
        const h = hostOf(url);
        if (h === 'localhost' || h.endsWith('.localhost')) return true;
        if (/^127(\.\d{1,3}){3}$/.test(h)) return true;
        return h === '::1' || h === '0:0:0:0:0:0:0:1';
    }

    /**
     * addressSpace is the Local Network Access hint Chrome wants on a fetch
     * from a public page to this machine ('loopback') or the local network
     * ('local'), or null. Other browsers ignore the option.
     */
    function addressSpace(url) {
        if (isLoopback(url)) return 'loopback';
        const h = hostOf(url);
        if (/^10(\.\d{1,3}){3}$/.test(h) || /^192\.168(\.\d{1,3}){2}$/.test(h) || /^172\.(1[6-9]|2\d|3[01])(\.\d{1,3}){2}$/.test(h) || /^169\.254(\.\d{1,3}){2}$/.test(h)) return 'local';
        if (h.endsWith('.local') || /^f[cd][0-9a-f]{2}:/.test(h) || /^fe80:/.test(h)) return 'local';
        return null;
    }

    function pageOrigin() {
        try {
            return (root && root.location && root.location.origin) || '';
        } catch (e) {
            return '';
        }
    }

    /**
     * connectHelp says what to do when a fetch to the server fails before
     * any reply: start the server, or allow this page's origin (CORS), per
     * server, and the browser limits on reaching http://localhost from an
     * https page.
     */
    function connectHelp(baseURL, origin) {
        const o = origin || 'this page\'s origin';
        const parts = [
            `Couldn't reach ${baseURL}. Check that the server is running there.`,
            `If it is, it is refusing this page's origin (CORS): allow ${o}.`,
            `Ollama: set OLLAMA_ORIGINS=${o} where Ollama runs, then restart it.`,
            `LM Studio: Developer → server settings → turn on Enable CORS.`,
            `llama-server: it allows any origin unless started with --cors-origins; then add ${o} to that list.`,
        ];
        if (/^https:/.test(o) && /^http:/.test(baseURL)) {
            parts.push('Chrome and Edge ask once whether this site may reach apps on this device: allow it. Safari blocks http:// servers from an https page: use Chrome, Edge or Firefox, or run the editor locally.');
        }
        return parts.join(' ');
    }

    /** errorText is the message in a server's error reply (OpenAI's {error: {message}}, Ollama's {error: "..."}), or ''. */
    function errorText(body) {
        if (!body) return '';
        if (typeof body === 'string') return body.slice(0, 300);
        const e = body.error;
        if (typeof e === 'string') return e;
        if (e && typeof e.message === 'string') return e.message;
        if (typeof body.message === 'string') return body.message;
        if (typeof body.detail === 'string') return body.detail;
        return '';
    }

    function looksModelNotFound(status, text) {
        return status === 404 || /model[^.]*not (been )?found|not found[^.]*model|no such model|model[^.]*does not exist|unknown model|failed to load model|invalid model/i.test(text);
    }

    /** positive returns n when it is a positive whole number, else null. */
    function positive(n) {
        const v = typeof n === 'string' && /^\d+$/.test(n.trim()) ? Number(n) : n;
        return typeof v === 'number' && Number.isInteger(v) && v > 0 ? v : null;
    }

    /**
     * ollamaName matches Ollama's model names, where "qwen2.5-coder" means
     * "qwen2.5-coder:latest".
     */
    function sameOllamaModel(a, b) {
        const n = s => (String(s || '').includes(':') ? String(s) : `${s}:latest`);
        return n(a) === n(b);
    }

    /**
     * createOpenAIRunner returns a ModelRunner for a model on an
     * OpenAI-compatible server.
     * opts: {
     *   baseURL: the server's /v1 URL (normalizeBaseURL tidies it);
     *   model: the model's id on the server;
     *   apiKey: sent as "Authorization: Bearer <key>" when given;
     *   contextTokens: the context size, when the person typed one (it
     *     wins over what the server reports);
     *   temperature (default 0.2), maxTokens (the default reply budget,
     *     1024; generate's maxTokens overrides it per call);
     *   fetch: the fetch to use (tests pass a fake);
     *   origin: this page's origin, for the CORS help (default location.origin).
     * }
     */
    function createOpenAIRunner(opts = {}) {
        const baseURL = normalizeBaseURL(opts.baseURL);
        const model = String(opts.model || '').trim();
        if (!model) throw runnerError('no-model', 'Pick or type the model to use.');
        const fetchFn = opts.fetch || (typeof fetch === 'function' ? fetch.bind(root) : null);
        if (!fetchFn) throw new Error('this browser has no fetch');
        const rootURL = serverRoot(baseURL);
        const space = addressSpace(baseURL);
        const typedContext = positive(opts.contextTokens);
        let loaded = false;

        /**
         * request sends one request to the server and returns its JSON, or
         * null for an empty reply. A fetch that fails before any reply is a
         * "connect" error with the CORS help; a reply that isn't 2xx is an
         * "http" error (or "model-not-found") with the server's message.
         */
        async function request(url, { method = 'GET', body, signal, timeoutMs } = {}) {
            const headers = {};
            if (body !== undefined) headers['Content-Type'] = 'application/json';
            if (opts.apiKey) headers.Authorization = `Bearer ${opts.apiKey}`;
            const init = { method, headers };
            if (body !== undefined) init.body = JSON.stringify(body);
            if (space) init.targetAddressSpace = space;
            let timer = null;
            let timedOut = false;
            const ctl = typeof AbortController === 'function' ? new AbortController() : null;
            let onAbort = null;
            if (ctl) {
                init.signal = ctl.signal;
                if (signal) {
                    if (signal.aborted) throw abortError();
                    onAbort = () => ctl.abort();
                    signal.addEventListener('abort', onAbort, { once: true });
                }
                if (timeoutMs) timer = setTimeout(() => { timedOut = true; ctl.abort(); }, timeoutMs);
            }
            let res;
            try {
                res = await fetchFn(url, init);
            } catch (err) {
                if (timedOut) throw runnerError('timeout', `${url} didn't answer within ${Math.round(timeoutMs / 1000)} seconds. ${space === 'loopback' ? 'If the browser asked whether this site may reach apps on this device, allow it. ' : ''}Check that the server is running.`);
                if ((signal && signal.aborted) || isAbort(err)) throw abortError();
                throw runnerError('connect', connectHelp(baseURL, opts.origin || pageOrigin()), { cause: err });
            } finally {
                if (timer) clearTimeout(timer);
                if (signal && onAbort) signal.removeEventListener('abort', onAbort);
            }
            let text = '';
            try {
                text = await res.text();
            } catch (err) {
                if (signal && signal.aborted) throw abortError();
                throw runnerError('connect', `The reply from ${url} broke off: ${err.message || err}`);
            }
            let json = null;
            if (text.trim()) {
                try {
                    json = JSON.parse(text);
                } catch (e) {
                    json = text;
                }
            }
            if (!res.ok) {
                const msg = errorText(json) || `HTTP ${res.status}`;
                throw runnerError('http', msg, { status: res.status });
            }
            return json;
        }

        /** probe is request() that answers null instead of failing: for finding out what the server is. */
        async function probe(url, init) {
            try {
                const j = await request(url, Object.assign({ timeoutMs: META_TIMEOUT_MS }, init));
                return j && typeof j === 'object' ? j : null;
            } catch (err) {
                if (err.code === 'connect' || err.code === 'timeout') throw err;
                return null;
            }
        }

        /** detect finds which server this is, from the APIs it answers: {kind, version, info}. */
        async function detect(modelsList) {
            const ver = await probe(`${rootURL}/api/version`);
            if (ver && typeof ver.version === 'string') return { kind: 'ollama', version: ver.version };
            const props = await probe(`${rootURL}/props`);
            if (props && props.default_generation_settings && typeof props.default_generation_settings === 'object') {
                return { kind: 'llamacpp', version: typeof props.build_info === 'string' ? props.build_info : '', info: props };
            }
            const lms = await probe(`${rootURL}/api/v1/models`);
            if (lms && Array.isArray(lms.models)) return { kind: 'lmstudio', version: '', info: lms };
            const lms0 = await probe(`${rootURL}/api/v0/models`);
            if (lms0 && Array.isArray(lms0.data) && lms0.data.some(m => m && 'max_context_length' in m)) return { kind: 'lmstudio', version: '', info0: lms0 };
            if (modelsList && modelsList.some(m => m && m.owned_by === 'vllm')) return { kind: 'vllm', version: '' };
            return { kind: 'openai', version: '' };
        }

        /**
         * discoverContext asks the server for the model's context size:
         * {tokens, from, max}. tokens is null when the server doesn't say
         * (max, when known, is the model's own maximum: a hint only).
         */
        async function discoverContext(server, modelsList) {
            if (server.kind === 'ollama') {
                const ps = await probe(`${rootURL}/api/ps`);
                const running = ps && Array.isArray(ps.models) ? ps.models.find(m => sameOllamaModel(m.name || m.model, model) || sameOllamaModel(m.model, model)) : null;
                const show = await probe(`${rootURL}/api/show`, { method: 'POST', body: { model } });
                let max = null;
                if (show && show.model_info && typeof show.model_info === 'object') {
                    for (const [k, v] of Object.entries(show.model_info)) {
                        if (/\.context_length$/.test(k) && positive(v)) max = positive(v);
                    }
                }
                let tokens = running ? positive(running.context_length) : null;
                let from = tokens ? 'ollama /api/ps (the running model)' : '';
                if (!tokens && show) {
                    tokens = positive(show.serving_context_length);
                    if (tokens) from = 'ollama /api/show (serving_context_length)';
                }
                if (!tokens && show && typeof show.parameters === 'string') {
                    const m = show.parameters.match(/^\s*num_ctx\s+(\d+)/m);
                    tokens = m ? positive(m[1]) : null;
                    if (tokens) from = 'ollama /api/show (num_ctx)';
                }
                if (tokens && max && tokens > max) tokens = max;
                return { tokens, from, max };
            }
            if (server.kind === 'llamacpp') {
                const props = (await probe(`${rootURL}/props`)) || server.info;
                const s = props && props.default_generation_settings;
                const tokens = s ? positive(s.n_ctx) : null;
                const meta = (modelsList || []).map(m => m && m.meta).find(Boolean);
                return { tokens, from: tokens ? 'llama-server /props (n_ctx)' : '', max: meta ? positive(meta.n_ctx_train) : null };
            }
            if (server.kind === 'lmstudio') {
                const lms = (await probe(`${rootURL}/api/v1/models`)) || server.info;
                if (lms && Array.isArray(lms.models)) {
                    const entry = lms.models.find(m => m && (m.key === model || (Array.isArray(m.loaded_instances) && m.loaded_instances.some(i => i && i.id === model))));
                    if (entry) {
                        const insts = Array.isArray(entry.loaded_instances) ? entry.loaded_instances : [];
                        const inst = insts.find(i => i && i.id === model) || insts[0];
                        const tokens = inst && inst.config ? positive(inst.config.context_length) : null;
                        return { tokens, from: tokens ? 'LM Studio /api/v1/models (the loaded instance)' : '', max: positive(entry.max_context_length) };
                    }
                }
                const lms0 = server.info0;
                const e0 = lms0 && Array.isArray(lms0.data) ? lms0.data.find(m => m && m.id === model) : null;
                return { tokens: null, from: '', max: e0 ? positive(e0.max_context_length) : null };
            }
            const card = (modelsList || []).find(m => m && m.id === model);
            const tokens = card ? positive(card.max_model_len) : null;
            return { tokens, from: tokens ? '/v1/models (max_model_len)' : '', max: null };
        }

        const runner = {
            modelId: model,
            modelVersion: 'openai-compatible',
            baseURL,
            /** source: what kind of runner this is, for the panel. */
            source: 'server',
            /** leavesMachine: the samples go to another machine (not loopback). */
            leavesMachine: !isLoopback(baseURL),
            host: hostOf(baseURL),
            /** serverKind: ollama, lmstudio, llamacpp, vllm or openai (unknown), once loaded. */
            serverKind: null,
            serverVersion: '',
            /** label: what made a candidate, e.g. "ollama: qwen2.5-coder:32b". */
            label: model,
            /** contextTokens: the context size the prompt is fitted to, once loaded. */
            contextTokens: typedContext,
            /** contextFrom: where contextTokens came from (the server's API, or "typed in"). */
            contextFrom: typedContext ? 'typed in' : '',
            /** maxContextTokens: the model's own maximum, when the server gives it (a hint). */
            maxContextTokens: null,
            /** models: the ids the server listed, once loaded. */
            models: [],

            /**
             * load checks the connection, finds the server and the model,
             * and the context size. progress gets {progress: 0..1, text}.
             * It rejects with a coded error: connect (with the CORS help),
             * timeout, model-not-found, http, or no-context (the server
             * doesn't report the context size and none was typed in).
             */
            async load(progress) {
                const say = (p, text) => { if (progress) progress({ progress: p, text }); };
                say(0.05, `Asking ${baseURL} for its models…`);
                let list = null;
                try {
                    list = await request(`${baseURL}/models`, { timeoutMs: META_TIMEOUT_MS });
                } catch (err) {
                    if (err.code !== 'http' || err.status !== 404) throw err;
                }
                const data = list && Array.isArray(list.data) ? list.data : [];
                runner.models = data.map(m => m && m.id).filter(id => typeof id === 'string');
                say(0.2, 'Finding out which server this is…');
                const server = await detect(data);
                runner.serverKind = server.kind;
                runner.serverVersion = server.version || '';
                const kindName = KIND_NAMES[server.kind];
                runner.modelVersion = server.version ? `${kindName} ${server.version}` : kindName;
                runner.label = `${kindName}: ${model}`;
                // llama-server answers with whatever model it was started
                // with, whatever the name; the others name their models.
                const listed = server.kind === 'ollama' ? runner.models.some(id => sameOllamaModel(id, model)) : runner.models.includes(model);
                if (runner.models.length && !listed && server.kind !== 'llamacpp') {
                    const some = runner.models.slice(0, 8).join(', ') + (runner.models.length > 8 ? ', …' : '');
                    throw runnerError('model-not-found', `${baseURL} has no model named ${model}. It lists: ${some}.${server.kind === 'ollama' ? ` Pull it with "ollama pull ${model}", or pick one of these.` : ''}`);
                }
                say(0.35, `Starting ${model} on the server (the first reply can take a while as it loads)…`);
                try {
                    // llama-server answers 503 while it is still loading its model.
                    for (let tries = 0; ; tries++) {
                        try {
                            await request(`${baseURL}/chat/completions`, {
                                method: 'POST', timeoutMs: WARMUP_TIMEOUT_MS,
                                body: { model, messages: [{ role: 'user', content: 'Reply with OK.' }], max_tokens: 1, temperature: 0, stream: false },
                            });
                            break;
                        } catch (err) {
                            if (!(err.code === 'http' && err.status === 503 && tries < LOADING_RETRIES)) throw err;
                            say(0.4, `The server is still loading ${model}…`);
                            await new Promise(r => setTimeout(r, opts.retryDelayMs === undefined ? 2000 : opts.retryDelayMs));
                        }
                    }
                } catch (err) {
                    if (err.code === 'http' && looksModelNotFound(err.status, err.message)) {
                        throw runnerError('model-not-found', `${baseURL} has no model named ${model}: ${err.message}`);
                    }
                    if (err.code === 'http') throw runnerError('http', `${baseURL} refused a reply from ${model}: ${err.message}`, { status: err.status });
                    throw err;
                }
                say(0.8, 'Asking the server for the model\'s context size…');
                const ctx = await discoverContext(server, data);
                runner.maxContextTokens = ctx.max || null;
                if (typedContext) {
                    runner.contextTokens = typedContext;
                    runner.contextFrom = 'typed in';
                } else if (ctx.tokens) {
                    runner.contextTokens = ctx.tokens;
                    runner.contextFrom = ctx.from;
                } else {
                    const hint = ctx.max ? ` The model itself takes up to ${ctx.max} tokens, but the server may run it with fewer.` : '';
                    throw runnerError('no-context', `${KIND_NAMES[server.kind]} at ${baseURL} doesn't report the context size ${model} runs with: type it in (Context tokens).${hint}`, { max: ctx.max || null });
                }
                loaded = true;
                say(1, `${runner.label} is ready (${runner.contextTokens} tokens of context, ${runner.contextFrom}).`);
            },

            /**
             * generate returns the model's reply to messages; an aborted
             * signal cancels the request. onFinish gets {finishReason, usage}
             * from the reply: finishReason "length" means it was cut off.
             * maxTokens is this call's reply budget (default opts.maxTokens,
             * else 1024).
             */
            async generate(messages, { signal, onFinish, maxTokens } = {}) {
                if (!loaded) throw new Error('the model server is not connected: call load() first');
                if (signal && signal.aborted) throw abortError();
                let res;
                try {
                    res = await request(`${baseURL}/chat/completions`, {
                        method: 'POST', signal,
                        body: {
                            model, messages, stream: false,
                            temperature: opts.temperature === undefined ? 0.2 : opts.temperature,
                            max_tokens: maxTokens || opts.maxTokens || 1024,
                        },
                    });
                } catch (err) {
                    if (err.code === 'http' && looksModelNotFound(err.status, err.message)) {
                        throw runnerError('model-not-found', `${baseURL} has no model named ${model} any more: ${err.message}`);
                    }
                    throw err;
                }
                if (signal && signal.aborted) throw abortError();
                const choice = (res && Array.isArray(res.choices) && res.choices[0]) || null;
                if (onFinish) onFinish({ finishReason: (choice && choice.finish_reason) || null, usage: (res && res.usage) || null });
                const content = choice && choice.message && choice.message.content;
                return typeof content === 'string' ? content : '';
            },

            /**
             * countTokens counts text's tokens with the server's tokenizer:
             * llama-server's /tokenize. The other servers have none, so it
             * rejects and the panel falls back to its estimate.
             */
            async countTokens(text) {
                if (runner.serverKind !== 'llamacpp') throw new Error(`${KIND_NAMES[runner.serverKind] || 'this server'} has no tokenize endpoint`);
                const res = await request(`${rootURL}/tokenize`, { method: 'POST', body: { content: String(text || ''), add_special: false }, timeoutMs: META_TIMEOUT_MS });
                if (!res || !Array.isArray(res.tokens)) throw new Error('the server\'s /tokenize gave no tokens');
                return res.tokens.length;
            },

            /** listModels is the ids the server lists (GET <base>/models), sorted. */
            async listModels() {
                const list = await request(`${baseURL}/models`, { timeoutMs: META_TIMEOUT_MS });
                const data = list && Array.isArray(list.data) ? list.data : [];
                return data.map(m => m && m.id).filter(id => typeof id === 'string').sort();
            },

            /** unload forgets the connection; the server keeps its model. */
            async unload() {
                loaded = false;
            },
        };
        return runner;
    }

    /**
     * listModels asks a server for its models (GET <base>/models): the ids,
     * sorted. It rejects as load() does (connect with the CORS help, http).
     * opts: {apiKey, fetch, origin}.
     */
    async function listModels(baseURL, opts = {}) {
        return createOpenAIRunner(Object.assign({}, opts, { baseURL, model: '-' })).listModels();
    }

    const api = {
        PRESETS, KIND_NAMES, normalizeBaseURL, serverRoot, isLoopback, addressSpace, connectHelp,
        createOpenAIRunner, listModels,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.GenerateOpenAI = api;
    }
})(typeof window !== 'undefined' ? window : this);
