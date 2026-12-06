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
     *     with contextTokens fails (the device may not have the memory for
     *     its KV cache);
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
            /** ModelRunner.contextTokens: the window the model loaded with (contextTokens, or the fallback); null when not loaded or none was asked for. */
            contextTokens: null,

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
                        if (!want) {
                            made = await webllm.CreateMLCEngine(modelId, config);
                        } else {
                            try {
                                made = await webllm.CreateMLCEngine(modelId, config, { context_window_size: want });
                            } catch (err) {
                                if (!fallback || fallback === want || mine !== epoch) throw err;
                                if (progress) progress({ progress: 0, text: `The ${want}-token context window didn't load (${(err && err.message) || err}): loading with ${fallback} tokens instead…` });
                                made = await webllm.CreateMLCEngine(modelId, config, { context_window_size: fallback });
                                window = fallback;
                            }
                        }
                        if (mine !== epoch) {
                            await made.unload();
                            throw new Error('the model was unloaded while it loaded');
                        }
                        engine = made;
                        runner.contextTokens = window;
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
                if (e) await e.unload();
            },
        };
        return runner;
    }

    const api = { WEBLLM_VERSION, WEBLLM_URL, createWebLLMRunner };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.GenerateWebLLM = api;
    }
})(typeof window !== 'undefined' ? window : this);
