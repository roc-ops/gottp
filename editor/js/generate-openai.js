/**
 * A ModelRunner (see js/generate-core.js) backed by a model server with an
 * OpenAI-compatible chat-completions endpoint (#608): Ollama
 * (http://localhost:11434/v1), LM Studio (http://localhost:1234/v1),
 * llama.cpp's llama-server (http://localhost:8080/v1) and vLLM. One runner
 * covers them all; what differs between them is only how the model's
 * context size is found and whether the server counts tokens:
 *
 * - Ollama: POST /api/show first (required: it says whether the model is
 *   forwarded, and its maximum); then GET /api/ps → the running model's
 *   context_length (often far below the maximum: Ollama sizes it from the
 *   GPU's memory); else serving_context_length or num_ctx from /api/show.
 *   model_info's <arch>.context_length is the model's maximum: it caps the
 *   figure but is never taken alone, since Ollama cuts a longer prompt
 *   silently. A typed size wins, capped at the maximum. Every request then
 *   goes to Ollama's own /api/chat with options.num_ctx set to that window
 *   (its /v1 API has no num_ctx, so each /v1 request runs at the server's
 *   default and may reload the model smaller). Ollama has no tokenize
 *   endpoint.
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
 * A server on this machine may forward a model elsewhere: an Ollama cloud
 * model (its /api/show has remote_host) runs on that host, so the runner
 * then reports leavesMachine, with host the upstream one, and the panel
 * guards and asks before sending, as for a server on another machine.
 *
 * Requests refuse redirects; a reply that isn't JSON, is streamed, or is
 * over MAX_REPLY_BYTES is an error that says so.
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
    /** The largest reply the runner reads: a template reply is a few KB. */
    const MAX_REPLY_BYTES = 8 * 1024 * 1024;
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
        // A query (Azure's ?api-version=…) or fragment would be lost when the
        // runner adds /models or /chat/completions: refuse it, never drop it.
        if (u.search || u.hash || /[?#]/.test(s)) {
            throw runnerError('bad-url', `${s} has a query string or fragment (?… or #…), which this runner can't keep: give the base URL alone.`);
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

    function userAgent() {
        try {
            return (root && root.navigator && root.navigator.userAgent) || '';
        } catch (e) {
            return '';
        }
    }

    /**
     * hardcodesLocalhostNames reports whether a browser resolves every name
     * under .localhost to loopback itself (Chrome, Edge and Firefox do).
     * Safari, and every browser on iOS (WebKit), asks DNS, so a name under
     * .localhost may be anywhere.
     */
    function hardcodesLocalhostNames(ua) {
        const a = String(ua === undefined ? userAgent() : ua);
        // Every iOS browser (CriOS, FxiOS, EdgiOS) is WebKit underneath.
        const webkit = /CriOS\/|FxiOS\/|EdgiOS\//.test(a) || (/Safari\//.test(a) && !/Chrome\/|Chromium\/|Edg\/|OPR\/|Firefox\//.test(a));
        return !webkit;
    }

    /**
     * isLoopback reports whether a URL's host is this machine: localhost,
     * 127.0.0.0/8, ::1, or a name under .localhost in a browser that
     * resolves those to loopback itself (not Safari). Anything else means
     * the samples leave the machine. opts.ua: the user agent (default the
     * browser's).
     */
    function isLoopback(url, opts = {}) {
        const h = hostOf(url);
        if (h === 'localhost') return true;
        if (h.endsWith('.localhost')) return hardcodesLocalhostNames(opts.ua);
        if (/^127(\.\d{1,3}){3}$/.test(h)) return true;
        return h === '::1';
    }

    /**
     * addressSpace is the Local Network Access hint Chrome wants on a fetch
     * from a public page to this machine ('loopback') or the local network
     * ('local'), or null. Other browsers ignore the option.
     */
    function addressSpace(url, opts = {}) {
        if (isLoopback(url, opts)) return 'loopback';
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

    /** detailItems are a FastAPI/pydantic validation reply's {detail: [{loc, msg}]} items, or []. */
    function detailItems(body) {
        const d = body && typeof body === 'object' ? body.detail : null;
        return Array.isArray(d) ? d.filter(x => x && typeof x === 'object') : [];
    }

    /**
     * errorFields are the request fields a validation reply's detail items
     * name: the last part of each item's loc (['body', 'chat_template_kwargs']
     * → chat_template_kwargs).
     */
    function errorFields(body) {
        return detailItems(body).map(x => (Array.isArray(x.loc) && x.loc.length ? String(x.loc[x.loc.length - 1]) : '')).filter(Boolean);
    }

    /**
     * errorText is the message in a server's error reply (OpenAI's {error:
     * {message}}, Ollama's {error: "..."}, a string detail, or a
     * FastAPI/pydantic detail list: each item's loc joined by "." and its
     * msg), or ''.
     */
    function errorText(body) {
        if (!body) return '';
        if (typeof body === 'string') return body.slice(0, 300);
        const e = body.error;
        if (typeof e === 'string') return e;
        if (e && typeof e.message === 'string') return e.message;
        if (typeof body.message === 'string') return body.message;
        if (typeof body.detail === 'string') return body.detail;
        const items = detailItems(body);
        if (items.length) {
            return items.map(x => [Array.isArray(x.loc) ? x.loc.join('.') : '', typeof x.msg === 'string' ? x.msg : ''].filter(Boolean).join(': ')).filter(Boolean).join('; ');
        }
        return '';
    }

    /**
     * readCapped reads a reply's body as UTF-8 text, at most max bytes: from
     * its stream when it has one, stopping (and cancelling it) as soon as it
     * passes max, so a reply with no Content-Length can't fill memory; else
     * from text(), measured in bytes. Past max it throws {code: 'too-big'}.
     */
    async function readCapped(res, max) {
        const over = () => Object.assign(new Error('too big'), { code: 'too-big' });
        const body = res.body;
        if (body && typeof body.getReader === 'function' && typeof TextDecoder === 'function') {
            const reader = body.getReader();
            const dec = new TextDecoder('utf-8');
            let n = 0;
            let out = '';
            for (;;) {
                const { done, value } = await reader.read();
                if (done) break;
                n += value.byteLength;
                if (n > max) {
                    try {
                        await reader.cancel();
                    } catch (e) {
                        // Gone already.
                    }
                    throw over();
                }
                out += dec.decode(value, { stream: true });
            }
            return out + dec.decode();
        }
        const text = await res.text();
        const bytes = typeof TextEncoder === 'function' ? new TextEncoder().encode(text).length : text.length;
        if (bytes > max) throw over();
        return text;
    }

    function looksModelNotFound(status, text) {
        return status === 404 || /model[^.]*not (been )?found|not found[^.]*model|no such model|model[^.]*does not exist|unknown model|failed to load model|invalid model/i.test(text);
    }

    /** positive returns n when it is a positive whole number, else null. */
    function positive(n) {
        const v = typeof n === 'string' && /^\d+$/.test(n.trim()) ? Number(n) : n;
        return typeof v === 'number' && Number.isInteger(v) && v > 0 ? v : null;
    }

    /** ollamaMax is the model's own maximum context from /api/show's model_info (<arch>.context_length), or null. */
    function ollamaMax(show) {
        let max = null;
        if (show && show.model_info && typeof show.model_info === 'object') {
            for (const [k, v] of Object.entries(show.model_info)) {
                if (/\.context_length$/.test(k) && positive(v)) max = positive(v);
            }
        }
        return max;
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
     * thinkingFields are the fields a chat-completions request carries to
     * turn the model's thinking off, or (thinking true) on (#636). Thinking
     * counts against max_tokens on all of these servers, so off is the
     * default: the whole reply budget then goes on the template.
     *
     * - chat_template_kwargs {enable_thinking}: passed to the model's chat
     *   template, which is where Qwen3-style models read the switch.
     *   llama.cpp: tools/server/README.md, "chat_template_kwargs: Allows
     *   sending additional parameters to the json templating system. For
     *   example: {"enable_thinking": false}". vLLM: docs/features/
     *   reasoning_outputs.md, "To disable it, you must pass
     *   enable_thinking=False in your chat_template_kwargs" (request-level
     *   kwargs win over the server's). A template that doesn't read the
     *   variable ignores it.
     * - reasoning_effort "none", thinking off only, for the servers that
     *   document it as the off switch for any template: llama.cpp's README
     *   ("If none, reasoning/thinking is disabled") and vLLM's reasoning
     *   docs ("reasoning_effort = "none" → enable_thinking = false"). Not
     *   sent to LM Studio, whose chat-completions docs list neither field
     *   (it is sent chat_template_kwargs, which it may ignore), nor to an
     *   unknown server, where "none" may be no valid effort.
     * - Ollama has its own field on /api/chat, think (see ollamaChat).
     *
     * A strict OpenAI-compatible server may refuse a field it doesn't know
     * (HTTP 400 naming it): the runner then retries once without it, and
     * leaves it out for the rest of the connection (chatCompletion).
     */
    function thinkingFields(kind, thinking) {
        const out = { chat_template_kwargs: { enable_thinking: !!thinking } };
        if (!thinking && (kind === 'llamacpp' || kind === 'vllm')) out.reasoning_effort = 'none';
        return out;
    }

    /**
     * rejectedField names the request field a server's refusal names, out
     * of fields, or ''. A 400 or 422 counts ("Unrecognized request argument
     * supplied: chat_template_kwargs", "Unsupported parameter:
     * 'reasoning_effort'", a validator's "extra fields not permitted"), and
     * Ollama's "… does not support thinking" names think. A validation
     * reply's loc (err.fields, errorFields) names the field outright.
     */
    function rejectedField(err, fields) {
        if (!err || err.code !== 'http' || (err.status !== 400 && err.status !== 422)) return '';
        const named = Array.isArray(err.fields) ? fields.find(f => err.fields.includes(f)) : '';
        if (named) return named;
        const msg = String(err.message || '');
        if (fields.includes('think') && /does not support thinking/i.test(msg)) return 'think';
        return fields.find(f => new RegExp(`(^|[^A-Za-z0-9_])${f}([^A-Za-z0-9_]|$)`).test(msg)) || '';
    }

    /** thinkTagChars is the length of a <think>…</think> (or an unclosed <think>…) in a reply's content, the thinking of a server that didn't split it out; 0 when there is none. */
    function thinkTagChars(content) {
        const m = /<think>([\s\S]*?)(<\/think>|$)/.exec(String(content || ''));
        return m ? m[1].trim().length : 0;
    }

    /**
     * reasoningOf is what a reply says went on thinking: {reasoningTokens}
     * when the server counts it (usage.completion_tokens_details
     * .reasoning_tokens), else {reasoningChars}, the length of its thinking
     * text (message.reasoning_content: llama.cpp, LM Studio; message
     * .reasoning: vLLM; Ollama's message.thinking, mapped to
     * reasoning_content by ollamaChat; else a <think> block in content).
     */
    function reasoningOf(res, choice) {
        const u = res && res.usage;
        const d = u && u.completion_tokens_details;
        const n = d && d.reasoning_tokens;
        if (typeof n === 'number' && Number.isFinite(n) && n > 0) return { reasoningTokens: n };
        const msg = (choice && choice.message) || {};
        const text = typeof msg.reasoning_content === 'string' && msg.reasoning_content ? msg.reasoning_content
            : typeof msg.reasoning === 'string' ? msg.reasoning : '';
        const chars = text.trim().length || thinkTagChars(msg.content);
        return chars ? { reasoningChars: chars } : {};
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
     *   thinking: let the model think (default false: every request asks
     *     the server to turn thinking off, thinkingFields; runner.thinking
     *     can change it later);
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
        const space = addressSpace(baseURL, { ua: opts.userAgent });
        const typedContext = positive(opts.contextTokens);
        let loaded = false;
        /** dropped: the fields this server refused (rejectedField): never sent again on this connection. */
        const dropped = new Set();

        /**
         * request sends one request to the server and returns its JSON, or
         * null for an empty reply. A fetch that fails before any reply is a
         * "connect" error with the CORS help; a reply that isn't 2xx is an
         * "http" error (or "model-not-found") with the server's message.
         */
        async function request(url, { method = 'GET', body, signal, timeoutMs, emptyOK = false } = {}) {
            const headers = {};
            if (body !== undefined) headers['Content-Type'] = 'application/json';
            if (opts.apiKey) headers.Authorization = `Bearer ${opts.apiKey}`;
            // A redirect could take the request (and its key and samples)
            // somewhere else: the server must answer itself.
            const init = { method, headers, redirect: 'error' };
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
            const header = name => {
                try {
                    return (res.headers && typeof res.headers.get === 'function' && res.headers.get(name)) || '';
                } catch (e) {
                    return '';
                }
            };
            const tooBig = () => runnerError('bad-reply', `The reply from ${url} is over ${MAX_REPLY_BYTES / 1024 / 1024} MB: no template reply is that big, so it was not read.`);
            if (Number(header('content-length')) > MAX_REPLY_BYTES) throw tooBig();
            let text = '';
            try {
                text = await readCapped(res, MAX_REPLY_BYTES);
            } catch (err) {
                if (err && err.code === 'too-big') throw tooBig();
                if (signal && signal.aborted) throw abortError();
                throw runnerError('connect', `The reply from ${url} broke off: ${err.message || err}`);
            }
            let json = null;
            let isJSON = false;
            if (text.trim()) {
                try {
                    json = JSON.parse(text);
                    isJSON = true;
                } catch (e) {
                    json = text;
                }
            }
            if (!res.ok) {
                const msg = errorText(json) || `HTTP ${res.status}`;
                throw runnerError('http', msg, { status: res.status, fields: errorFields(json) });
            }
            if (/text\/event-stream/i.test(header('content-type')) || (!isJSON && /^\s*data:/.test(text))) {
                throw runnerError('bad-reply', `${url} streamed its reply (server-sent events), though the runner asked for one JSON reply (stream: false).`);
            }
            if (!isJSON) {
                if (!text.trim() && emptyOK) return null;
                const kind = header('content-type') || 'no content type';
                throw runnerError('bad-reply', `${url} answered with something that isn't JSON (${kind}${text.trim() ? `: ${text.trim().slice(0, 60)}…` : ', empty'}): is the base URL the server's OpenAI-compatible API?`);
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
                const show = server.show;
                const ps = await probe(`${rootURL}/api/ps`);
                const running = ps && Array.isArray(ps.models) ? ps.models.find(m => sameOllamaModel(m.name || m.model, model) || sameOllamaModel(m.model, model)) : null;
                const max = ollamaMax(show);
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
                // A cloud model runs on the upstream host with its maximum
                // context (Ollama's cloud docs).
                if (runner.forwardedTo && max) {
                    tokens = max;
                    from = 'ollama /api/show (a cloud model: its maximum)';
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

        /**
         * ollamaShow reads POST /api/show for the model. Without it the panel
         * can't know whether Ollama runs the model here or forwards it (a
         * cloud model's remote_host), nor its context size, so a failure
         * refuses to connect (or to run): model-not-found for a 404, else
         * "no-show". It is read before anything goes to the model.
         */
        async function ollamaShow() {
            try {
                const show = await request(`${rootURL}/api/show`, { method: 'POST', body: { model }, timeoutMs: META_TIMEOUT_MS });
                if (!show || typeof show !== 'object') throw runnerError('http', 'an empty reply');
                return show;
            } catch (err) {
                if (err.code === 'connect' || err.code === 'timeout') throw err;
                if (err.code === 'http' && looksModelNotFound(err.status, err.message)) {
                    throw runnerError('model-not-found', `${baseURL} has no model named ${model}: ${err.message}`);
                }
                throw runnerError('no-show', `Ollama at ${baseURL} didn't describe ${model} (POST /api/show: ${err.message}). Without it the panel can't tell whether Ollama runs the model on this machine or forwards it to another host, nor its context size, so it doesn't use it.`);
            }
        }

        /** setForwarding marks the runner as sending to the upstream host a server forwards the model to. */
        function setForwarding(remote) {
            runner.forwardedTo = remote;
            runner.leavesMachine = true;
            runner.host = hostOf(remote) || remote;
            runner.label = `${KIND_NAMES[runner.serverKind] || 'server'}: ${model} via ${runner.host}`;
        }

        const remoteOf = show => (show && typeof show.remote_host === 'string' && show.remote_host.trim() ? show.remote_host.trim() : '');

        /**
         * ollamaChat is one request to Ollama's own POST /api/chat, which,
         * unlike its /v1 API, takes options.num_ctx: every request names the
         * window the panel fitted the prompt to, so a model another client
         * loaded with another window is reloaded with this one instead of
         * cutting the prompt; and truncate/shift false make Ollama refuse a
         * prompt over the window instead of cutting it. Its reply is mapped to the OpenAI shape the
         * rest of the runner reads: done_reason → finish_reason,
         * prompt_eval_count / eval_count → usage.
         */
        async function ollamaChat(messages, { signal, numPredict, temperature, timeoutMs }) {
            const options = { num_predict: numPredict, temperature };
            if (runner.numCtx) options.num_ctx = runner.numCtx;
            // truncate and shift false: a prompt over the window is refused
            // (HTTP 400), never cut or shifted without a word (Ollama 0.40).
            const body = { model, messages, stream: false, truncate: false, shift: false, options };
            // think (#636): Ollama's own switch on /api/chat ("false: request
            // no thinking output", docs.ollama.com/capabilities/thinking).
            // Not sent for a model /api/show lists without the "thinking"
            // capability, nor once Ollama has refused it.
            if (runner.ollamaThinks !== false) body.think = runner.thinking === true;
            const res = await chatCompletion(`${rootURL}/api/chat`, body, { signal, timeoutMs }, ['think']);
            const msg = (res && res.message) || {};
            const content = typeof msg.content === 'string' ? msg.content : '';
            const usage = res && (typeof res.prompt_eval_count === 'number' || typeof res.eval_count === 'number')
                ? { prompt_tokens: res.prompt_eval_count, completion_tokens: res.eval_count } : null;
            const message = { role: 'assistant', content };
            if (typeof msg.thinking === 'string' && msg.thinking) message.reasoning_content = msg.thinking;
            return { choices: [{ message, finish_reason: (res && res.done_reason) || null }], usage };
        }

        /**
         * chatCompletion POSTs a chat request whose body may carry optional
         * fields (extras: their names). A refusal naming one of them
         * (rejectedField) is retried without it, once per field, and the
         * field stays out for the rest of the connection (dropped).
         */
        async function chatCompletion(url, body, init, extras) {
            for (;;) {
                const sent = Object.assign({}, body);
                for (const f of dropped) delete sent[f];
                try {
                    return await request(url, Object.assign({ method: 'POST', body: sent }, init));
                } catch (err) {
                    const f = rejectedField(err, extras.filter(x => x in sent));
                    if (!f) throw err;
                    dropped.add(f);
                }
            }
        }

        /** openAIBody is a /v1/chat/completions body with this server's thinking fields (thinkingFields). */
        function openAIBody(fields) {
            return Object.assign({ model }, fields, thinkingFields(runner.serverKind, runner.thinking === true));
        }
        const OPENAI_EXTRAS = ['chat_template_kwargs', 'reasoning_effort'];

        const runner = {
            modelId: model,
            modelVersion: 'openai-compatible',
            baseURL,
            /** source: what kind of runner this is, for the panel. */
            source: 'server',
            /**
             * leavesMachine: the samples go to another machine: the server
             * isn't on loopback, or it forwards the model's requests
             * elsewhere (an Ollama cloud model). host is where they go.
             */
            leavesMachine: !isLoopback(baseURL, { ua: opts.userAgent }),
            host: hostOf(baseURL),
            /** forwardedTo: the upstream URL the server forwards this model to (an Ollama cloud model's remote_host), or ''. */
            forwardedTo: '',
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
            /** numCtx: the window every Ollama request asks for (options.num_ctx), once loaded; null on other servers. */
            numCtx: null,
            /** models: the ids the server listed, once loaded. */
            models: [],
            /** thinking: let the model think (#636); off asks the server to turn it off. The panel may change it between runs. */
            thinking: opts.thinking === true,
            /** ollamaThinks: whether Ollama's /api/show lists the "thinking" capability; null when it doesn't say, or on other servers. */
            ollamaThinks: null,
            /** droppedFields: the optional request fields this server refused, left out since. */
            get droppedFields() {
                return Array.from(dropped);
            },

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
                if (server.kind === 'ollama') {
                    // Before anything goes to the model: where it runs (a
                    // cloud model is forwarded), and its maximum window.
                    say(0.3, `Asking Ollama about ${model}…`);
                    server.show = await ollamaShow();
                    if (remoteOf(server.show)) setForwarding(remoteOf(server.show));
                    const caps = server.show.capabilities;
                    runner.ollamaThinks = Array.isArray(caps) ? caps.includes('thinking') : null;
                    const max = ollamaMax(server.show);
                    // A typed window is asked for from the first request on.
                    if (typedContext && !runner.forwardedTo) runner.numCtx = max ? Math.min(typedContext, max) : typedContext;
                }
                say(0.35, `Starting ${model} on the server (the first reply can take a while as it loads)…`);
                try {
                    // llama-server answers 503 while it is still loading its model.
                    for (let tries = 0; ; tries++) {
                        try {
                            if (server.kind === 'ollama') {
                                await ollamaChat([{ role: 'user', content: 'Reply with OK.' }], { numPredict: 1, temperature: 0, timeoutMs: WARMUP_TIMEOUT_MS });
                            } else {
                                // With the thinking fields, so a server that refuses one is found out here.
                                await chatCompletion(`${baseURL}/chat/completions`,
                                    openAIBody({ messages: [{ role: 'user', content: 'Reply with OK.' }], max_tokens: 1, temperature: 0, stream: false }),
                                    { timeoutMs: WARMUP_TIMEOUT_MS }, OPENAI_EXTRAS);
                            }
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
                    runner.contextTokens = ctx.max && typedContext > ctx.max ? ctx.max : typedContext;
                    runner.contextFrom = runner.contextTokens < typedContext ? `typed in, capped at the model's maximum` : 'typed in';
                } else if (ctx.tokens) {
                    runner.contextTokens = ctx.tokens;
                    runner.contextFrom = ctx.from;
                } else {
                    const hint = ctx.max ? ` The model itself takes up to ${ctx.max} tokens, but the server may run it with fewer.` : '';
                    throw runnerError('no-context', `${KIND_NAMES[server.kind]} at ${baseURL} doesn't report the context size ${model} runs with: type it in (Context tokens).${hint}`, { max: ctx.max || null });
                }
                // Ollama: every request asks for this window (num_ctx).
                if (server.kind === 'ollama' && !runner.forwardedTo) runner.numCtx = runner.contextTokens;
                loaded = true;
                say(1, `${runner.label} is ready (${runner.contextTokens} tokens of context, ${runner.contextFrom}).`);
            },

            /**
             * generate returns the model's reply to messages; an aborted
             * signal cancels the request. onFinish gets {finishReason, usage,
             * reasoningTokens or reasoningChars (reasoningOf, when the reply
             * thought)} from the reply: finishReason "length" means it was
             * cut off. Thinking is off unless runner.thinking (#636).
             * maxTokens is this call's reply budget (default opts.maxTokens,
             * else 1024).
             */
            async generate(messages, { signal, onFinish, maxTokens } = {}) {
                if (!loaded) throw new Error('the model server is not connected: call load() first');
                if (signal && signal.aborted) throw abortError();
                let res;
                const temperature = opts.temperature === undefined ? 0.2 : opts.temperature;
                const budget = maxTokens || opts.maxTokens || 1024;
                try {
                    res = runner.serverKind === 'ollama'
                        ? await ollamaChat(messages, { signal, numPredict: budget, temperature })
                        : await chatCompletion(`${baseURL}/chat/completions`, openAIBody({ messages, stream: false, temperature, max_tokens: budget }), { signal }, OPENAI_EXTRAS);
                } catch (err) {
                    if (err.code === 'http' && looksModelNotFound(err.status, err.message)) {
                        throw runnerError('model-not-found', `${baseURL} has no model named ${model} any more: ${err.message}`);
                    }
                    throw err;
                }
                if (signal && signal.aborted) throw abortError();
                const choice = (res && Array.isArray(res.choices) && res.choices[0]) || null;
                if (onFinish) onFinish(Object.assign({ finishReason: (choice && choice.finish_reason) || null, usage: (res && res.usage) || null }, reasoningOf(res, choice)));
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

            /**
             * refresh runs before each Generate or Refine. For Ollama it
             * reads /api/show again: a model that now forwards (its
             * remote_host) makes the runner off-machine for this run, and
             * refresh resolves {forwardedTo}; a failed /api/show rejects, so
             * nothing is sent. The window isn't read again: every request
             * names it (num_ctx). Other servers: nothing to do (null).
             */
            async refresh() {
                if (!loaded || runner.serverKind !== 'ollama') return null;
                const show = await ollamaShow();
                const remote = remoteOf(show);
                if (remote && remote !== runner.forwardedTo) {
                    setForwarding(remote);
                    runner.numCtx = null;
                    return { forwardedTo: remote };
                }
                return null;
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
        PRESETS, KIND_NAMES, MAX_REPLY_BYTES, normalizeBaseURL, serverRoot, isLoopback, hardcodesLocalhostNames, addressSpace, connectHelp,
        createOpenAIRunner, listModels, thinkingFields, rejectedField, reasoningOf,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.GenerateOpenAI = api;
    }
})(typeof window !== 'undefined' ? window : this);
