/**
 * A ModelRunner (see js/generate-core.js) backed by WebLLM: an in-browser
 * model on WebGPU. WebLLM is not loaded with the editor: load() imports it
 * from jsDelivr, pinned to one exact version, only when a person asks for a
 * model. The model id is a parameter (a WebLLM prebuilt id such as
 * "Qwen2.5-Coder-3B-Instruct-q4f16_1-MLC", or a custom model given through
 * engineConfig.appConfig).
 *
 * Loaded as a plain script in the editor (the global GenerateWebLLM) and as
 * a CommonJS module by editor/test/generate-core.test.js, which drives it
 * through a fake WebLLM module (opts.importer) and never downloads anything.
 */
(function (root) {
    'use strict';

    /** The pinned WebLLM release (published 2026-11-17). */
    const WEBLLM_VERSION = '0.2.89';
    const WEBLLM_URL = `https://cdn.jsdelivr.net/npm/@mlc-ai/web-llm@${WEBLLM_VERSION}/+esm`;

    /** The window a model record gives when nothing overrides it, and when the record doesn't say. */
    const DEFAULT_CONTEXT_TOKENS = 4096;

    /**
     * isGPUMemoryError reports whether a failed load is one a smaller
     * context window can help: the GPU ran out of memory. In web-llm 0.2.89
     * that is a DeviceLostError (reload() throws it when the device is lost
     * while loading, "mostly due to OOM"; a failed buffer allocation in
     * tryCreateBuffer's out-of-memory error scope destroys the device, so it
     * ends there too), or a WebGPU out-of-memory or buffer allocation error.
     * Anything else (a network error, WebGPUNotAvailableError,
     * ShaderF16SupportError, ...) is not.
     */
    function isGPUMemoryError(err) {
        if (!err) return false;
        const name = String(err.name || '');
        if (name === 'WebGPUNotAvailableError' || name === 'WebGPUNotFoundError' || name === 'ShaderF16SupportError' || name === 'FeatureSupportError') {
            return false;
        }
        if (name === 'DeviceLostError' || name === 'GPUOutOfMemoryError') return true;
        const msg = String(err.message || err);
        return /out of memory|\bOOM\b|device (was |is )?lost|failed to allocate|allocation fail|createBuffer|maxBufferSize|maxStorageBufferBindingSize/i.test(msg);
    }

    /** recordContextTokens is the context window web-llm's model record (or a custom appConfig's) gives modelId. */
    function recordContextTokens(webllm, modelId, engineConfig) {
        const lists = [engineConfig && engineConfig.appConfig, webllm && webllm.prebuiltAppConfig];
        for (const app of lists) {
            const rec = app && Array.isArray(app.model_list) && app.model_list.find(m => m && m.model_id === modelId);
            if (rec) {
                const n = rec.overrides && rec.overrides.context_window_size;
                return typeof n === 'number' && n > 0 ? n : DEFAULT_CONTEXT_TOKENS;
            }
        }
        return DEFAULT_CONTEXT_TOKENS;
    }

    function abortError() {
        try {
            return new DOMException('generation aborted', 'AbortError');
        } catch (e) {
            const err = new Error('generation aborted');
            err.name = 'AbortError';
            return err;
        }
    }

    /**
     * createWebLLMRunner returns a ModelRunner for modelId.
     * opts: {
     *   modelVersion: what provenance records as model_version (default
     *     "web-llm@<version>"; a custom model should give its own);
     *   engineConfig: extra options for WebLLM's CreateMLCEngine (appConfig
     *     for a custom model, ...);
     *   temperature (default 0.2), maxTokens (the reply budget when a
     *     generate() call gives none; default 1024);
     *   contextTokens: the context window to ask WebLLM for (the
     *     context_window_size override, passed in CreateMLCEngine's chatOpts,
     *     which web-llm 0.2.89 applies over the model record's overrides);
     *     none keeps the model record's own;
     *   fallbackContextTokens: the window to load with instead when loading
     *     with contextTokens runs out of GPU memory (isGPUMemoryError: its KV
     *     cache didn't fit); any other failure fails the load;
     *   importer: () => Promise<module>, the WebLLM module (tests pass a
     *     fake; the default imports WEBLLM_URL).
     * }
     */
    function createWebLLMRunner(modelId, opts = {}) {
        if (!modelId) throw new Error('a model id is required');
        const importer = opts.importer || (() => import(WEBLLM_URL));
        let engine = null;
        let loading = null;
        let busy = false;
        // Each unload() starts a new epoch: a load still running from an
        // earlier one frees what it made instead of keeping it.
        let epoch = 0;
        const runner = {
            modelId,
            modelVersion: opts.modelVersion || `web-llm@${WEBLLM_VERSION}`,
            webllmVersion: WEBLLM_VERSION,
            /**
             * ModelRunner.contextTokens: the window the model loaded with:
             * contextTokens, the fallback, or (none asked for) the model
             * record's own (4096 for the prebuilt Qwen2.5-Coder-3B); null
             * until loaded.
             */
            contextTokens: null,
            /** ModelRunner.contextFallback: {wanted, reason} when the load fell back to a smaller window; else null. */
            contextFallback: null,

            /** load imports WebLLM and starts the model; progress gets {progress: 0..1, text}. */
            load(progress) {
                if (engine) return Promise.resolve();
                if (!loading) {
                    const mine = epoch;
                    loading = (async () => {
                        const webllm = await importer();
                        const config = Object.assign({}, opts.engineConfig || {}, {
                            initProgressCallback: r => {
                                if (progress) progress({ progress: typeof r.progress === 'number' ? r.progress : 0, text: r.text || '' });
                            },
                        });
                        const want = opts.contextTokens || 0;
                        const fallback = opts.fallbackContextTokens || 0;
                        let made;
                        let window = want || null;
                        let fellBack = null;
                        if (!want) {
                            made = await webllm.CreateMLCEngine(modelId, config);
                            window = recordContextTokens(webllm, modelId, opts.engineConfig);
                        } else {
                            try {
                                made = await webllm.CreateMLCEngine(modelId, config, { context_window_size: want });
                            } catch (err) {
                                // Only a smaller KV cache can help, so only GPU memory errors fall back.
                                if (!fallback || fallback >= want || mine !== epoch || !isGPUMemoryError(err)) throw err;
                                const reason = String((err && err.message) || err);
                                if (progress) progress({ progress: 0, text: `The ${want}-token context window didn't fit in GPU memory (${reason}): loading with ${fallback} tokens instead…` });
                                made = await webllm.CreateMLCEngine(modelId, config, { context_window_size: fallback });
                                window = fallback;
                                fellBack = { wanted: want, reason };
                            }
                        }
                        if (mine !== epoch) {
                            await made.unload();
                            throw new Error('the model was unloaded while it loaded');
                        }
                        engine = made;
                        runner.contextTokens = window;
                        runner.contextFallback = fellBack;
                    })().catch(err => {
                        if (mine === epoch) loading = null;
                        throw err;
                    });
                }
                return loading;
            },

            /**
             * generate is ModelRunner.generate (js/generate-core.js): the
             * reply to messages, interrupted by an aborted signal, with
             * maxTokens as WebLLM's max_tokens (else the runner's maxTokens).
             * onFinish gets WebLLM's finish_reason, and its usage
             * (prompt_tokens, completion_tokens).
             */
            async generate(messages, { signal, onFinish, maxTokens } = {}) {
                if (!engine) throw new Error('the model is not loaded: call load() first');
                if (busy) throw new Error('the model is already generating');
                if (signal && signal.aborted) throw abortError();
                busy = true;
                let onAbort = null;
                try {
                    const aborted = new Promise((_, reject) => {
                        if (signal) {
                            onAbort = () => {
                                reject(abortError());
                                engine.interruptGenerate();
                            };
                            signal.addEventListener('abort', onAbort, { once: true });
                        }
                    });
                    const reply = Promise.resolve(engine.chat.completions.create({
                        messages,
                        temperature: opts.temperature === undefined ? 0.2 : opts.temperature,
                        max_tokens: maxTokens || opts.maxTokens || 1024,
                        stream: false,
                    }));
                    // An interrupted reply may still settle; nothing waits for it then.
                    reply.catch(() => {});
                    let res;
                    try {
                        res = await Promise.race([reply, aborted]);
                    } catch (err) {
                        // An interrupted reply rejects too: report the abort.
                        throw signal && signal.aborted ? abortError() : err;
                    }
                    if (signal && signal.aborted) throw abortError();
                    const choice = (res && res.choices && res.choices[0]) || null;
                    if (onFinish) onFinish({ finishReason: (choice && choice.finish_reason) || null, usage: (res && res.usage) || null });
                    return (choice && choice.message && choice.message.content) || '';
                } finally {
                    busy = false;
                    if (signal && onAbort) signal.removeEventListener('abort', onAbort);
                }
            },

            /**
             * countTokens counts text's tokens with the loaded model's own
             * tokenizer (WebLLM's engine.tokenize: no chat template added).
             * It rejects when the model isn't loaded or this WebLLM has no
             * tokenizer; the panel then falls back to its estimate.
             */
            async countTokens(text) {
                if (!engine) throw new Error('the model is not loaded: call load() first');
                if (typeof engine.tokenize !== 'function') throw new Error('this WebLLM has no tokenizer');
                const ids = await engine.tokenize(String(text || ''));
                return ids.length;
            },

            /** unload frees the model (its cached weights stay in the browser). */
            async unload() {
                const e = engine;
                epoch++;
                engine = null;
                loading = null;
                runner.contextTokens = null;
                runner.contextFallback = null;
                if (e) await e.unload();
            },
        };
        return runner;
    }

    const api = { WEBLLM_VERSION, WEBLLM_URL, DEFAULT_CONTEXT_TOKENS, createWebLLMRunner, isGPUMemoryError };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.GenerateWebLLM = api;
    }
})(typeof window !== 'undefined' ? window : this);
