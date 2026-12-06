// Tests for #608: a model server as a Generate model source. The
// OpenAI-compatible runner (editor/js/generate-openai.js) is driven through a
// fake fetch for each server shape (Ollama, LM Studio, llama.cpp, vLLM): the
// model list, the context size each reports, finish_reason "length", a
// failed fetch (CORS), and a model the server doesn't have. The panel's
// pipeline gives a big context the bigger prompt shapes, and runs the sample
// guard before samples go to a server on another machine. No server is
// called. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const oa = require('../js/generate-openai.js');
const gp = require('../js/generate-panel.js');
const { engine } = require('./engine.js');

function withEngine(fn) {
    return async t => {
        const { bridge, skip } = await engine();
        if (!bridge) {
            t.skip(skip);
            return;
        }
        await fn(t, bridge);
    };
}

const ORIGIN = 'https://editor.example.org';

/**
 * fakeServer is a fetch over a table of routes: "METHOD url" → a reply
 * ({status, body}) or a function of the request's parsed body. A route not
 * in the table answers 404, as the servers do for an API they don't have.
 * calls records every request.
 */
function fakeServer(routes) {
    const calls = [];
    const fetch = async (url, init = {}) => {
        const method = init.method || 'GET';
        const body = init.body ? JSON.parse(init.body) : undefined;
        calls.push({ method, url, body, headers: init.headers || {}, targetAddressSpace: init.targetAddressSpace, redirect: init.redirect });
        if (init.signal && init.signal.aborted) throw Object.assign(new Error('aborted'), { name: 'AbortError' });
        let r = routes[`${method} ${url}`];
        if (typeof r === 'function') r = r(body, calls);
        if (r instanceof Error) throw r;
        if (!r) r = { status: 404, body: { error: { message: 'File Not Found', type: 'not_found_error', code: 404 } } };
        const status = r.status || 200;
        const text = typeof r.body === 'string' ? r.body : JSON.stringify(r.body === undefined ? {} : r.body);
        const hdrs = Object.fromEntries(Object.entries(r.headers || {}).map(([k, v]) => [k.toLowerCase(), String(v)]));
        return {
            ok: status >= 200 && status < 300, status, headers: { get: k => (hdrs[k.toLowerCase()] === undefined ? null : hdrs[k.toLowerCase()]) },
            async text() { return text; }, async json() { return JSON.parse(text); },
        };
    };
    return { fetch, calls };
}

/** oreply is Ollama's own /api/chat reply (stream: false), as Ollama 0.40.21 sends it. */
const oreply = (content, done = 'stop', prompt = 10, evalCount = 1) => ({ body: { model: 'm', message: { role: 'assistant', content }, done: true, done_reason: done, prompt_eval_count: prompt, eval_count: evalCount } });
const reply = (content, finish = 'stop') => ({ body: { choices: [{ index: 0, message: { role: 'assistant', content }, finish_reason: finish }], usage: { prompt_tokens: 10, completion_tokens: 1 } } });

// The shapes below are from each server's API docs, and were checked
// against Ollama 0.40.21 and llama-server b13019 (see the PR).
function ollama(o = {}) {
    const B = 'http://localhost:11434';
    return Object.assign({
        [`GET ${B}/v1/models`]: { body: { object: 'list', data: [{ id: 'qwen2.5-coder:14b', object: 'model', owned_by: 'library' }, { id: 'llama3.2:latest', object: 'model', owned_by: 'library' }] } },
        [`GET ${B}/api/version`]: { body: { version: '0.40.21' } },
        [`POST ${B}/api/chat`]: oreply('OK', 'length'),
        [`GET ${B}/api/ps`]: { body: { models: [{ name: 'qwen2.5-coder:14b', model: 'qwen2.5-coder:14b', size_vram: 1, context_length: 8192 }] } },
        [`POST ${B}/api/show`]: { body: { parameters: 'stop "<|im_end|>"', model_info: { 'general.architecture': 'qwen2', 'qwen2.context_length': 32768 } } },
    }, o);
}

function lmstudio(o = {}) {
    const B = 'http://localhost:1234';
    return Object.assign({
        [`GET ${B}/v1/models`]: { body: { object: 'list', data: [{ id: 'qwen2.5-coder-14b-instruct', object: 'model', owned_by: 'organization_owner' }] } },
        [`POST ${B}/v1/chat/completions`]: reply('OK', 'length'),
        [`GET ${B}/api/v1/models`]: {
            body: {
                models: [{
                    type: 'llm', key: 'qwen2.5-coder-14b-instruct', display_name: 'Qwen2.5 Coder 14B',
                    loaded_instances: [{ id: 'qwen2.5-coder-14b-instruct', config: { context_length: 16384 } }], max_context_length: 131072,
                }],
            },
        },
    }, o);
}

function llamacpp(o = {}) {
    const B = 'http://localhost:8080';
    return Object.assign({
        [`GET ${B}/v1/models`]: { body: { object: 'list', data: [{ id: 'qwen2.5-coder-14b-q4_k_m.gguf', object: 'model', owned_by: 'llamacpp', meta: { n_ctx: 32768, n_ctx_train: 32768 } }] } },
        [`GET ${B}/props`]: { body: { default_generation_settings: { n_ctx: 32768, params: {} }, total_slots: 1, build_info: 'b13019-7f6ead10d' } },
        [`POST ${B}/v1/chat/completions`]: reply('OK', 'length'),
        [`POST ${B}/tokenize`]: body => ({ body: { tokens: Array.from({ length: String(body.content).split(/\s+/).filter(Boolean).length }, (_, i) => i) } }),
    }, o);
}

function runnerOn(routes, opts) {
    const srv = fakeServer(routes);
    const runner = oa.createOpenAIRunner(Object.assign({ fetch: srv.fetch, origin: ORIGIN, retryDelayMs: 0 }, opts));
    runnerOn.last = { runner, srv };
    return { runner, srv };
}

// ------------------------------------------------------------ URLs

test('normalizeBaseURL tidies a base URL and adds /v1 to a bare host', () => {
    assert.equal(oa.normalizeBaseURL('http://localhost:11434'), 'http://localhost:11434/v1');
    assert.equal(oa.normalizeBaseURL(' http://localhost:1234/v1/ '), 'http://localhost:1234/v1');
    assert.equal(oa.normalizeBaseURL('https://gpu.example.net/openai/v1'), 'https://gpu.example.net/openai/v1');
    assert.throws(() => oa.normalizeBaseURL('ftp://x/v1'), /not an http or https URL/);
    assert.throws(() => oa.normalizeBaseURL(''), /base URL/);
    assert.throws(() => oa.normalizeBaseURL('http://user:secret@localhost:1/v1'), /API key in its own field/);
});

test('isLoopback is this machine only: localhost, 127.0.0.0/8 and ::1', () => {
    for (const u of ['http://localhost:11434/v1', 'http://127.0.0.1:1234/v1', 'http://127.1.2.3/v1', 'http://[::1]:8080/v1', 'http://ollama.localhost/v1']) {
        assert.equal(oa.isLoopback(u), true, u);
    }
    for (const u of ['http://192.168.1.20:11434/v1', 'http://10.0.0.5/v1', 'https://gpu.example.net/v1', 'http://localhost.example.com/v1', 'http://[2001:db8::1]/v1']) {
        assert.equal(oa.isLoopback(u), false, u);
    }
    assert.equal(oa.addressSpace('http://localhost:11434/v1'), 'loopback');
    assert.equal(oa.addressSpace('http://192.168.1.20:11434/v1'), 'local');
    assert.equal(oa.addressSpace('https://gpu.example.net/v1'), null);
});

// ------------------------------------------------------------ per server

test('Ollama: the model list, the running context (/api/ps) over the model\'s maximum, and no tokenizer', async () => {
    const { runner, srv } = runnerOn(ollama(), { baseURL: 'http://localhost:11434/v1', model: 'qwen2.5-coder:14b' });
    const steps = [];
    await runner.load(p => steps.push(p.text));
    assert.equal(runner.serverKind, 'ollama');
    assert.equal(runner.label, 'ollama: qwen2.5-coder:14b');
    assert.equal(runner.modelVersion, 'ollama 0.40.21');
    assert.equal(runner.contextTokens, 8192, 'the running num_ctx, not model_info\'s 32768');
    assert.equal(runner.maxContextTokens, 32768);
    assert.match(runner.contextFrom, /api\/ps/);
    assert.deepEqual(runner.models, ['qwen2.5-coder:14b', 'llama3.2:latest']);
    assert.equal(runner.leavesMachine, false);
    // /api/show first, then the one-token warm-up (Ollama's own /api/chat)
    // loads the model before its context is read.
    const show = srv.calls.findIndex(c => c.url.endsWith('/api/show'));
    const warm = srv.calls.findIndex(c => c.url.endsWith('/api/chat'));
    const ps = srv.calls.findIndex(c => c.url.endsWith('/api/ps'));
    assert.ok(show >= 0 && show < warm && warm < ps, srv.calls.map(c => c.url).join('\n'));
    assert.equal(srv.calls[warm].body.options.num_predict, 1);
    assert.ok(!srv.calls.some(c => c.url.endsWith('/v1/chat/completions')), 'Ollama is never asked through /v1');
    // Every later request asks for the window read at connect.
    assert.equal(runner.numCtx, 8192);
    assert.ok(srv.calls.every(c => c.targetAddressSpace === 'loopback'));
    await assert.rejects(runner.countTokens('a b c'), /no tokenize endpoint/);
    assert.ok(steps.some(s => /ready \(8192 tokens of context/.test(s)), steps.join('\n'));
});

test('Ollama: "qwen2.5-coder" names "qwen2.5-coder:latest", and num_ctx from /api/show is used when the model isn\'t running', async () => {
    const B = 'http://localhost:11434';
    const { runner } = runnerOn(ollama({
        [`GET ${B}/v1/models`]: { body: { data: [{ id: 'qwen2.5-coder:latest' }] } },
        [`GET ${B}/api/ps`]: { body: { models: [] } },
        [`POST ${B}/api/show`]: { body: { parameters: 'num_ctx                        12288\nstop "<|im_end|>"', model_info: { 'qwen2.context_length': 32768 } } },
    }), { baseURL: 'http://localhost:11434/v1', model: 'qwen2.5-coder' });
    await runner.load();
    assert.equal(runner.contextTokens, 12288);
    assert.match(runner.contextFrom, /num_ctx/);
});

test('a server that reports only the model\'s maximum asks for the context size; a typed one always wins', async () => {
    const B = 'http://localhost:11434';
    const routes = ollama({ [`GET ${B}/api/ps`]: { body: { models: [] } } });
    const { runner } = runnerOn(routes, { baseURL: 'http://localhost:11434/v1', model: 'qwen2.5-coder:14b' });
    await assert.rejects(runner.load(), err => {
        assert.equal(err.code, 'no-context');
        assert.match(err.message, /doesn't report the context size .* type it in \(Context tokens\)/);
        assert.match(err.message, /up to 32768 tokens/);
        return true;
    });
    const typed = runnerOn(ollama(), { baseURL: 'http://localhost:11434/v1', model: 'qwen2.5-coder:14b', contextTokens: 24576 }).runner;
    await typed.load();
    assert.equal(typed.contextTokens, 24576);
    assert.equal(typed.contextFrom, 'typed in');
});

test('LM Studio: the loaded instance\'s context_length from /api/v1/models, not max_context_length', async () => {
    const { runner } = runnerOn(lmstudio(), { baseURL: 'http://localhost:1234/v1', model: 'qwen2.5-coder-14b-instruct' });
    await runner.load();
    assert.equal(runner.serverKind, 'lmstudio');
    assert.equal(runner.label, 'lm-studio: qwen2.5-coder-14b-instruct');
    assert.equal(runner.contextTokens, 16384);
    assert.equal(runner.maxContextTokens, 131072);
});

test('llama.cpp: n_ctx from /props, tokens counted by /tokenize, and any model name accepted', async () => {
    const { runner, srv } = runnerOn(llamacpp(), { baseURL: 'http://localhost:8080/v1', model: 'local-model' });
    await runner.load();
    assert.equal(runner.serverKind, 'llamacpp');
    assert.equal(runner.modelVersion, 'llama.cpp b13019-7f6ead10d');
    assert.equal(runner.contextTokens, 32768);
    assert.equal(await runner.countTokens('show ip route 192.0.2.1'), 4);
    const tok = srv.calls.find(c => c.url === 'http://localhost:8080/tokenize');
    assert.deepEqual(tok.body, { content: 'show ip route 192.0.2.1', add_special: false });
});

test('llama.cpp: a 503 while the server loads its model is waited out', async () => {
    let n = 0;
    const { runner } = runnerOn(llamacpp({
        'POST http://localhost:8080/v1/chat/completions': () => (n++ < 2 ? { status: 503, body: { error: { message: 'Loading model', code: 503 } } } : reply('OK')),
    }), { baseURL: 'http://localhost:8080/v1', model: 'm' });
    await runner.load();
    assert.equal(n, 3);
});

test('vLLM: max_model_len from /v1/models', async () => {
    const B = 'http://localhost:8000';
    const { runner } = runnerOn({
        [`GET ${B}/v1/models`]: { body: { data: [{ id: 'Qwen/Qwen2.5-Coder-32B-Instruct', owned_by: 'vllm', max_model_len: 32768 }] } },
        [`POST ${B}/v1/chat/completions`]: reply('OK'),
    }, { baseURL: 'http://localhost:8000/v1', model: 'Qwen/Qwen2.5-Coder-32B-Instruct' });
    await runner.load();
    assert.equal(runner.serverKind, 'vllm');
    assert.equal(runner.contextTokens, 32768);
});

test('listModels lists a server\'s models, sorted', async () => {
    const srv = fakeServer(ollama());
    assert.deepEqual(await oa.listModels('http://localhost:11434', { fetch: srv.fetch }), ['llama3.2:latest', 'qwen2.5-coder:14b']);
});

// ------------------------------------------------------------ generate

test('generate sends the messages and this call\'s reply budget, and reports finish_reason "length" (llama.cpp, /v1)', async () => {
    const B = 'http://localhost:8080';
    let sent = null;
    const { runner } = runnerOn(llamacpp({
        [`POST ${B}/v1/chat/completions`]: body => {
            if (body.max_tokens === 1) return reply('OK', 'length');
            sent = body;
            return reply('```ttp\n<group name="routes">\n', 'length');
        },
    }), { baseURL: `${B}/v1`, model: 'm', apiKey: 'sk-test' });
    await assert.rejects(runner.generate([{ role: 'user', content: 'u' }]), /not connected/);
    await runner.load();
    let finish = null;
    const text = await runner.generate([{ role: 'user', content: 'u' }], { maxTokens: 3000, onFinish: f => { finish = f; } });
    assert.equal(text, '```ttp\n<group name="routes">\n');
    assert.equal(finish.finishReason, 'length');
    assert.equal(sent.max_tokens, 3000);
    assert.equal(sent.model, 'm');
    assert.equal(sent.stream, false);
    assert.deepEqual(sent.messages, [{ role: 'user', content: 'u' }]);
    // Without a per-call budget, the runner's default.
    await runner.generate([{ role: 'user', content: 'v' }]);
    assert.equal(sent.max_tokens, 1024);
});

test('Ollama: generate goes to /api/chat with num_ctx, no truncation or shift, and maps done_reason and the counts', async () => {
    const B = 'http://localhost:11434';
    let sent = null;
    const { runner } = runnerOn(ollama({
        [`POST ${B}/api/chat`]: body => {
            if (body.options.num_predict === 1) return oreply('OK', 'length');
            sent = body;
            return oreply('```ttp\n<group name="routes">\n', 'length', 4054, 3000);
        },
    }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b' });
    await runner.load();
    let finish = null;
    const text = await runner.generate([{ role: 'user', content: 'u' }], { maxTokens: 3000, onFinish: f => { finish = f; } });
    assert.equal(text, '```ttp\n<group name="routes">\n');
    assert.deepEqual(finish, { finishReason: 'length', usage: { prompt_tokens: 4054, completion_tokens: 3000 } });
    assert.deepEqual(sent.options, { num_predict: 3000, temperature: 0.2, num_ctx: 8192 });
    assert.equal(sent.truncate, false);
    assert.equal(sent.shift, false);
    assert.equal(sent.stream, false);
    assert.deepEqual(sent.messages, [{ role: 'user', content: 'u' }]);
    // A prompt over the window: Ollama refuses (400) rather than cutting it, and the error says so.
    const over = runnerOn(ollama({
        [`POST ${B}/api/chat`]: body => (body.options.num_predict === 1 ? oreply('OK') : { status: 400, body: { error: 'the prompt is longer than the context length currently available to the model; shorten the prompt, adjust the context length in settings, or use a model with a longer context length' } }),
    }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b' }).runner;
    await over.load();
    await assert.rejects(over.generate([{ role: 'user', content: 'u' }]), /the prompt is longer than the context length/);
});

test('Ollama: a typed window is asked for from the first request on, capped at the model\'s maximum', async () => {
    const B = 'http://localhost:11434';
    const { runner, srv } = runnerOn(ollama(), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b', contextTokens: 65536 });
    await runner.load();
    assert.equal(runner.contextTokens, 32768);
    assert.match(runner.contextFrom, /typed in, capped at the model's maximum/);
    const warm = srv.calls.find(c => c.url.endsWith('/api/chat'));
    assert.equal(warm.body.options.num_ctx, 32768);
});

test('the API key goes in an Authorization header, never in the URL', async () => {
    const { runner, srv } = runnerOn(lmstudio(), { baseURL: 'http://localhost:1234/v1', model: 'qwen2.5-coder-14b-instruct', apiKey: 'sk-test' });
    await runner.load();
    assert.ok(srv.calls.every(c => c.headers.Authorization === 'Bearer sk-test' && !c.url.includes('sk-test')));
    const none = runnerOn(lmstudio(), { baseURL: 'http://localhost:1234/v1', model: 'qwen2.5-coder-14b-instruct' });
    await none.runner.load();
    assert.ok(none.srv.calls.every(c => !('Authorization' in c.headers)));
});

test('an aborted signal cancels a reply with an AbortError', async () => {
    const { runner } = runnerOn(ollama(), { baseURL: 'http://localhost:11434/v1', model: 'qwen2.5-coder:14b' });
    await runner.load();
    const ac = new AbortController();
    ac.abort();
    await assert.rejects(runner.generate([{ role: 'user', content: 'u' }], { signal: ac.signal }), err => err.name === 'AbortError');
});

// ------------------------------------------------------------ errors

test('a fetch that fails outright (CORS) says how to allow this page\'s origin on each server', async () => {
    const { runner } = runnerOn({ 'GET http://localhost:11434/v1/models': new TypeError('Failed to fetch') }, { baseURL: 'http://localhost:11434/v1', model: 'm' });
    await assert.rejects(runner.load(), err => {
        assert.equal(err.code, 'connect');
        assert.match(err.message, /Couldn't reach http:\/\/localhost:11434\/v1/);
        assert.match(err.message, /OLLAMA_ORIGINS=https:\/\/editor\.example\.org/);
        assert.match(err.message, /Enable CORS/);
        assert.match(err.message, /--cors-origins/);
        assert.match(err.message, /Safari blocks http:\/\/ servers from an https page/);
        return true;
    });
    // listModels says the same.
    const srv = fakeServer({ 'GET http://localhost:1234/v1/models': new TypeError('Failed to fetch') });
    await assert.rejects(oa.listModels('http://localhost:1234/v1', { fetch: srv.fetch, origin: ORIGIN }), err => err.code === 'connect' && /allow https:\/\/editor\.example\.org/.test(err.message));
});

test('a model the server doesn\'t list is "not found", with the models it has', async () => {
    const { runner, srv } = runnerOn(ollama(), { baseURL: 'http://localhost:11434/v1', model: 'qwen2.5-coder:32b' });
    await assert.rejects(runner.load(), err => {
        assert.equal(err.code, 'model-not-found');
        assert.match(err.message, /has no model named qwen2\.5-coder:32b\. It lists: qwen2\.5-coder:14b, llama3\.2:latest/);
        assert.match(err.message, /ollama pull qwen2\.5-coder:32b/);
        return true;
    });
    assert.ok(!srv.calls.some(c => c.url.endsWith('/chat/completions')), 'nothing generated');
});

test('a 404 for the model is "not found" (Ollama\'s replies: /api/show, and /v1 on other servers)', async () => {
    const B = 'http://localhost:11434';
    const { runner } = runnerOn(ollama({
        [`GET ${B}/v1/models`]: { body: { data: [] } },
        [`POST ${B}/api/show`]: { status: 404, body: { error: 'model \'nope:1b\' not found' } },
    }), { baseURL: `${B}/v1`, model: 'nope:1b' });
    await assert.rejects(runner.load(), err => err.code === 'model-not-found' && /has no model named nope:1b: model 'nope:1b' not found/.test(err.message));
    const L = 'http://localhost:8000';
    const v = runnerOn({
        [`GET ${L}/v1/models`]: { body: { data: [] } },
        [`POST ${L}/v1/chat/completions`]: { status: 404, body: { error: { message: 'model \'nope:1b\' not found', type: 'not_found_error' } } },
    }, { baseURL: `${L}/v1`, model: 'nope:1b' }).runner;
    await assert.rejects(v.load(), err => err.code === 'model-not-found');
});

test('Ollama: /api/show failing refuses to connect, saying why (item: team-model)', async () => {
    const B = 'http://localhost:11434';
    const { runner, srv } = runnerOn(ollama({
        [`GET ${B}/v1/models`]: { body: { data: [{ id: 'team-model:latest' }] } },
        [`POST ${B}/api/show`]: { status: 500, body: { error: 'internal error' } },
    }), { baseURL: `${B}/v1`, model: 'team-model' });
    await assert.rejects(runner.load(), err => {
        assert.equal(err.code, 'no-show');
        assert.match(err.message, /didn't describe team-model \(POST \/api\/show: internal error\)/);
        assert.match(err.message, /can't tell whether Ollama runs the model on this machine or forwards it/);
        return true;
    });
    assert.ok(!srv.calls.some(c => c.url.endsWith('/api/chat')), 'nothing went to the model');
});

test('another HTTP error keeps the server\'s message', async () => {
    const B = 'http://localhost:1234';
    const { runner } = runnerOn(lmstudio({ [`POST ${B}/v1/chat/completions`]: { status: 401, body: { error: { message: 'Invalid API key' } } } }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder-14b-instruct' });
    await assert.rejects(runner.load(), err => err.code === 'http' && err.status === 401 && /Invalid API key/.test(err.message));
});

// ------------------------------------------------------------ the panel

const ROUTES_DIR = path.join(__dirname, '..', 'testdata', 'prompt-fit');
const ROUTES = fs.readdirSync(ROUTES_DIR).filter(f => f.endsWith('.txt')).sort()
    .map(f => ({ name: f.slice(0, -4), text: fs.readFileSync(path.join(ROUTES_DIR, f), 'utf8') }));
const lastLine = t => t.trimEnd().split('\n').pop();

test('a big context gives the bigger prompt shapes: every sample with all its lines, then the reference doc', () => {
    const doc = 'show ip route: displays the routing table.\n'.repeat(40);
    const big = gp.fitPrompt(ROUTES, { contextTokens: 32768, referenceDoc: doc });
    assert.equal(big.maxSamples, Infinity);
    assert.equal(big.maxLines, Infinity);
    assert.equal(gp.shapeText(big), 'every sample, all of its lines');
    const text = big.messages.map(m => m.content).join('\n');
    for (const s of ROUTES) assert.ok(text.includes(lastLine(s.text)), `${s.name}'s last line is in the prompt`);
    assert.equal(big.doc.used, true);
    assert.equal(big.doc.cut, false);
    // WebLLM's 4096 tokens keep the old shapes: never all lines of a long capture.
    const small = gp.fitPrompt(ROUTES, { contextTokens: 4096 });
    assert.ok(small.maxLines <= 40 && small.maxSamples <= 3, JSON.stringify({ s: small.maxSamples, l: small.maxLines }));
    // Just under the bar, still the old shapes.
    assert.ok(gp.fitPrompt(ROUTES, { contextTokens: gp.BIG_CONTEXT_TOKENS - 1 }).maxLines <= 40);
});

test('a model candidate\'s name says what made it', () => {
    assert.equal(gp.candidateLabel('model', { label: 'ollama: qwen2.5-coder:32b' }), 'model (ollama: qwen2.5-coder:32b)');
    assert.equal(gp.candidateLabel('hybrid', { label: 'ollama: qwen2.5-coder:32b' }, true), 'hybrid (ollama: qwen2.5-coder:32b, refined)');
    assert.equal(gp.candidateLabel('model', { modelId: 'x' }), 'model');
    assert.equal(gp.candidateLabel('model', null, true), 'model (refined)');
});

test('provenance names the model that made the candidate, not the one connected now', () => {
    const p = gp.provenanceFor({ generator: 'model', modelId: 'qwen2.5-coder:32b', modelVersion: 'ollama 0.40.21', allowlistVersion: '4' }, { runner: { modelId: 'other', modelVersion: 'web-llm@0.2.89' } });
    assert.equal(p.model_id, 'qwen2.5-coder:32b');
    assert.equal(p.model_version, 'ollama 0.40.21');
});

test('serverSettings keeps known fields only, with defaults (the key is never among them)', () => {
    assert.deepEqual(gp.serverSettings(null), { source: 'webllm', preset: 'ollama', baseURL: 'http://localhost:11434/v1', model: '', contextTokens: null, rememberKey: false, thinking: false });
    assert.equal(gp.serverSettings({ thinking: true }).thinking, true, 'Let the model think is remembered');
    assert.equal(gp.serverSettings({ thinking: 'yes' }).thinking, false);
    const s = gp.serverSettings({ source: 'server', preset: 'lmstudio', baseURL: 'http://localhost:1234/v1', model: 'm', contextTokens: '16384', rememberKey: true, apiKey: 'sk-x' });
    assert.equal(s.contextTokens, 16384);
    assert.equal(s.source, 'server');
    assert.ok(!('apiKey' in s));
});

/** fakeRunner answers every call with reply, and records the prompts. */
function fakeRunner(replyText, extra = {}) {
    const calls = [];
    return Object.assign({
        modelId: 'm', modelVersion: 'v', calls,
        async load() {},
        async generate(messages, { onFinish } = {}) {
            calls.push(messages);
            if (onFinish) onFinish({ finishReason: 'stop', usage: null });
            return replyText;
        },
        async unload() {},
    }, extra);
}

test('offMachineCheck runs the guard only for a server on another machine, and blocks on findings with the host', async () => {
    const scans = [];
    const flagged = {
        async engineGuard(files, opts) {
            scans.push({ files: Object.keys(files), opts });
            return { result: { passed: false, findings: [{ file: 'samples/edge-1.txt', line: 3, kind: 'ipv4', preview: '192.0.x.x' }], problems: [] }, error: '' };
        },
    };
    const local = await gp.offMachineCheck(flagged, fakeRunner('', { leavesMachine: false, host: 'localhost' }), ROUTES);
    assert.equal(local.passed, true);
    assert.equal(scans.length, 0, 'loopback: no scan');
    const off = await gp.offMachineCheck(flagged, fakeRunner('', { leavesMachine: true, host: 'gpu.example.net' }), ROUTES);
    assert.equal(off.passed, false);
    assert.deepEqual(scans[0].files, ['samples/edge-1.txt', 'samples/edge-2.txt']);
    assert.match(off.message, /The samples would go to gpu\.example\.net, off this machine, and the sample guard found 1 finding not accepted \(ipv4 192\.0\.x\.x \(samples\/edge-1\.txt:3\)\)\. Nothing was sent\./);
    // A library parser's guard files and paths are used as given.
    await gp.offMachineCheck(flagged, fakeRunner('', { leavesMachine: true, host: 'h' }), ROUTES, { files: { 'guard.yaml': '', 'p/samples/a.txt': 'x' }, paths: ['p/samples'] });
    assert.deepEqual(scans[1].opts, { paths: ['p/samples'] });
    assert.match((await gp.offMachineCheck(flagged, fakeRunner('', { leavesMachine: true, host: 'h' }), ROUTES, { files: {}, paths: [] })).message, /Anonymize the samples or accept the findings/);
});

test('refine with a server on another machine and guard findings rejects before anything is sent', async () => {
    const engineStub = { async engineGuard() { return { result: { passed: false, findings: [{ file: 'samples/a.txt', line: 1, kind: 'mac', preview: 'x' }], problems: [] } }; } };
    const runner = fakeRunner('```ttp\n<group name="x">\n</group>\n```', { leavesMachine: true, host: '198.51.100.7' });
    await assert.rejects(gp.refineCandidate({ engine: engineStub, source: {}, samples: ROUTES, runner, template: 'x', generator: 'model' }),
        err => err.code === 'guard-blocked' && /198\.51\.100\.7/.test(err.message));
    assert.equal(runner.calls.length, 0);
});

test('Generate with a server on another machine runs the guard on the samples and sends nothing on findings', withEngine(async (t, bridge) => {
    // A private address, which the guard flags (documentation ranges it never flags).
    const samples = [{ name: 'lab-1', text: 'Gateway of last resort is 10.20.30.40 to network 0.0.0.0\nS*    0.0.0.0/0 [1/0] via 10.20.30.40\n' }];
    const runner = fakeRunner('```ttp\n<group name="x">\n</group>\n```', { leavesMachine: true, host: 'gpu.example.net', label: 'ollama: qwen2.5-coder:32b' });
    const res = await gp.generateCandidates({ engine: bridge, source: { samples }, samples, runner });
    assert.equal(runner.calls.length, 0, 'nothing went to the server');
    assert.ok(res.blocked);
    assert.match(res.blocked.message, /gpu\.example\.net, off this machine/);
    const model = res.candidates.find(c => c.generator === 'model');
    assert.equal(model.label, 'model (ollama: qwen2.5-coder:32b)');
    assert.match(model.error, /sample guard found/);
    assert.ok(res.candidates.some(c => c.generator === 'heuristic' && !c.error), 'the heuristic still runs');
    // On this machine, the same samples go to the model, named after it.
    const near = fakeRunner('```ttp\n<group name="x">\n</group>\n```', { leavesMachine: false, label: 'ollama: qwen2.5-coder:32b' });
    const ok = await gp.generateCandidates({ engine: bridge, source: { samples }, samples, runner: near });
    assert.equal(ok.blocked, null);
    assert.ok(near.calls.length >= 1);
    assert.ok(ok.candidates.some(c => c.label === 'model (ollama: qwen2.5-coder:32b)' && c.modelId === 'm'));
    // Off the machine, samples the guard passes (documentation addresses) are sent.
    const clean = [{ name: 'lab-1', text: 'Gateway of last resort is 192.0.2.1 to network 0.0.0.0\nS*    0.0.0.0/0 [1/0] via 192.0.2.1\n' }];
    const far = fakeRunner('```ttp\n<group name="x">\n</group>\n```', { leavesMachine: true, host: 'gpu.example.net' });
    const sent = await gp.generateCandidates({ engine: bridge, source: { samples: clean }, samples: clean, runner: far });
    assert.equal(sent.blocked, null);
    assert.ok(far.calls.length >= 1);
}));

test('Generate fits the prompt to the runner\'s own context size', withEngine(async (t, bridge) => {
    const big = fakeRunner('```ttp\n<group name="x">\n</group>\n```', { contextTokens: 32768 });
    await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner: big });
    const text = big.calls[0].map(m => m.content).join('\n');
    for (const s of ROUTES) assert.ok(text.includes(lastLine(s.text)), `${s.name} is in the prompt whole`);
    const small = fakeRunner('```ttp\n<group name="x">\n</group>\n```');
    await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner: small });
    assert.ok(small.calls[0].map(m => m.content).join('\n').length < text.length);
}));

// An invented library parser whose samples hold locally administered MACs,
// which the guard flags; documentation addresses it doesn't.
const P = 'other-os/9-0/show-arp';
const MAC1 = '02:00:5e:10:00:01';
const MAC2 = '02:00:5e:10:00:02';
const LIB = {
    'library.yaml': 'format_version: 1\nid: 0b7d3c1e-5a2f-4e8d-9c6b-3f1a2e4d5c6b\nname: example-parsers\n',
    'other-os/platform.yaml': 'platform: Other-OS\n',
    [`${P}/manifest.yaml`]: 'format_version: 1\nplatform: Other-OS\nsoftware_version: "9.0"\ncommand: show arp\ncommand_stem: show-arp\nprovenance:\n  generator: human\nsamples:\n  dist-1:\n    software_version: "9.0"\n    version_source: asserted\n',
    [`${P}/template.ttp`]: '<group name="arp*">\n{{ ip | IP }} {{ mac | MAC }} {{ interface | re("Gi\\\\S+") }}\n</group>\n',
    [`${P}/samples/dist-1.txt`]: `192.0.2.10 ${MAC1} Gi0/0\n198.51.100.20 ${MAC2} Gi0/1\n`,
};
const libFiles = extra => Object.fromEntries(Object.entries(Object.assign({}, LIB, extra)).map(([p, s]) => [p, new TextEncoder().encode(s)]));

test('with a library open, the guard runs over the parser\'s samples and the library\'s acceptances apply', withEngine(async (t, bridge) => {
    const runner = fakeRunner('', { leavesMachine: true, host: 'gpu.example.net' });
    const blocked = await gp.offMachineCheck(bridge, runner, [], { files: libFiles(), paths: [`${P}/samples`] });
    assert.equal(blocked.passed, false, JSON.stringify(blocked.result));
    assert.match(blocked.message, /2 findings not accepted/);
    assert.ok(!blocked.message.includes(MAC1), 'the message shows the masked preview only');
    const accepted = 'format_version: 1\naccepted:\n' + [MAC1, MAC2].map(v => `  - value: "${v}"\n    kind: mac\n    scope: library\n    reason: Invented for tests.\n    accepted_by: Test Person\n    accepted_at: "2026-12-03T10:00:00Z"\n`).join('');
    const ok = await gp.offMachineCheck(bridge, runner, [], { files: libFiles({ 'guard.yaml': accepted }), paths: [`${P}/samples`] });
    assert.equal(ok.passed, true, ok.message);
}));

test('through Generate, the server gets each call\'s reply budget (#607), and a reply cut off at it says so', withEngine(async (t, bridge) => {
    const B = 'http://localhost:8080';
    const bodies = [];
    const { runner } = runnerOn(llamacpp({
        [`POST ${B}/v1/chat/completions`]: body => {
            if (body.max_tokens === 1) return reply('OK');
            bodies.push(body);
            return reply('```ttp\n<group name="routes*">\n', 'length');
        },
    }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder-14b' });
    await runner.load();
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner });
    const model = res.candidates.find(c => c.label === 'model (llama.cpp: qwen2.5-coder-14b)');
    assert.ok(model, res.candidates.map(c => c.label).join(', '));
    assert.equal(model.template, '');
    assert.match(model.error, /reached the editor's \d+-token reply budget in the model's 32768-token context window/);
    // A 32768-token window: a quarter of it, not 2048, for the first reply (#636).
    assert.equal(bodies[0].max_tokens, 8192);
    assert.equal(model.modelVersion, 'llama.cpp b13019-7f6ead10d');
    assert.ok(bodies.length >= 2, 'retried with a larger budget');
    assert.ok(bodies[1].max_tokens > bodies[0].max_tokens, JSON.stringify(bodies.map(b => b.max_tokens)));
    // The whole captures went: 32768 tokens of context is a big one.
    const text = bodies[0].messages.map(m => m.content).join('\n');
    for (const s of ROUTES) assert.ok(text.includes(lastLine(s.text)));
}));

// ------------------------------------------------------------ fix round 1

const CHROME_UA = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36';
const SAFARI_UA = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/27.0 Safari/605.1.15';
const FIREFOX_UA = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:150.0) Gecko/20100101 Firefox/150.0';

test('an Ollama cloud model (remote_host in /api/show) is off this machine, named after the host it is forwarded to', async () => {
    const B = 'http://localhost:11434';
    const { runner } = runnerOn(ollama({
        [`GET ${B}/v1/models`]: { body: { data: [{ id: 'qwen3-coder:480b-cloud' }] } },
        [`GET ${B}/api/ps`]: { body: { models: [] } },
        [`POST ${B}/api/show`]: { body: { remote_model: 'qwen3-coder:480b', remote_host: 'https://ollama.com:443', model_info: { 'qwen3moe.context_length': 262144 } } },
    }), { baseURL: `${B}/v1`, model: 'qwen3-coder:480b-cloud' });
    assert.equal(runner.leavesMachine, false, 'loopback, before it is known to forward');
    await runner.load();
    assert.equal(runner.leavesMachine, true);
    assert.equal(runner.host, 'ollama.com');
    assert.equal(runner.forwardedTo, 'https://ollama.com:443');
    assert.equal(runner.label, 'ollama: qwen3-coder:480b-cloud via ollama.com');
    assert.equal(runner.contextTokens, 262144, 'a cloud model runs with its maximum');
    // Every message names that host, and the server that forwards there.
    const flagged = { async engineGuard() { return { result: { passed: false, findings: [{ file: 'samples/a.txt', line: 1, kind: 'ipv4', preview: '10.x.x.x' }], problems: [] } }; } };
    const g = await gp.offMachineCheck(flagged, runner, [{ name: 'a', text: 'x' }]);
    assert.match(g.message, /would go to ollama\.com \(the model server at localhost:11434 forwards it there\), off this machine/);
    assert.match(gp.offMachineConfirmText(runner, { inputs: ['a'] }), /^Send to ollama\.com \(the model server at localhost:11434 forwards it there\), off this machine\?/);
    // Nothing went to the model before /api/show said where it runs, and no num_ctx goes upstream.
    const calls = runnerOn.last.srv.calls.map(c => c.url.replace(B, ''));
    assert.ok(calls.indexOf('/api/show') < calls.indexOf('/api/chat'), calls.join(' '));
    assert.equal(runner.numCtx, null);
    // The per-run check finds nothing new.
    assert.equal(await runner.refresh(), null);
});

test('a model that starts forwarding after connecting is off this machine for the next run: guarded, and nothing sent on findings', async () => {
    const B = 'http://localhost:11434';
    let remote = '';
    const { runner, srv } = runnerOn(ollama({
        [`POST ${B}/api/show`]: () => ({ body: Object.assign({ model_info: { 'qwen2.context_length': 32768 } }, remote ? { remote_host: remote } : {}) }),
    }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b' });
    await runner.load();
    assert.equal(runner.leavesMachine, false);
    remote = 'https://ollama.com:443';
    const scans = [];
    const flagged = { async engineGuard(files) { scans.push(Object.keys(files)); return { result: { passed: false, findings: [{ file: 'samples/a.txt', line: 1, kind: 'ipv4', preview: '10.x.x.x' }], problems: [] } }; } };
    const before = srv.calls.filter(c => c.url.endsWith('/api/chat')).length;
    const steps = [];
    await assert.rejects(gp.refineCandidate({ engine: flagged, source: {}, samples: [{ name: 'a', text: 'x' }], runner, template: 't', generator: 'model', onStep: x => steps.push(x) }),
        err => err.code === 'guard-blocked' && /would go to ollama\.com \(the model server at localhost:11434 forwards it there\)/.test(err.message));
    assert.equal(scans.length, 1, 'the guard ran');
    assert.equal(srv.calls.filter(c => c.url.endsWith('/api/chat')).length, before, 'nothing sent');
    assert.ok(steps.some(x => /now forwards qwen2\.5-coder:14b to ollama\.com/.test(x)), steps.join('\n'));
    assert.equal(runner.leavesMachine, true);
});

test('a per-run /api/show that fails stops the run before anything is sent', async () => {
    const B = 'http://localhost:11434';
    let up = true;
    const { runner, srv } = runnerOn(ollama({
        [`POST ${B}/api/show`]: () => (up ? { body: { model_info: { 'qwen2.context_length': 32768 } } } : { status: 500, body: { error: 'internal error' } }),
    }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b' });
    await runner.load();
    up = false;
    const before = srv.calls.filter(c => c.url.endsWith('/api/chat')).length;
    await assert.rejects(gp.refineCandidate({ engine: {}, source: {}, samples: [{ name: 'a', text: 'x' }], runner, template: 't', generator: 'model' }),
        err => err.code === 'guard-blocked' && /didn't describe qwen2\.5-coder:14b .* Nothing was sent\./.test(err.message));
    assert.equal(srv.calls.filter(c => c.url.endsWith('/api/chat')).length, before);
});

test('the guard also scans the reference doc and the template, then asks before sending, once per host', async () => {
    const scans = [];
    const clean = { async engineGuard(files, o) { scans.push({ files: Object.keys(files).sort(), paths: o.paths }); return { result: { passed: true, findings: [], problems: [] } }; } };
    const runner = fakeRunner('', { leavesMachine: true, host: 'gpu.example.net' });
    const asked = [];
    const confirmSend = gp.createSendConfirmer(text => { asked.push(text); return true; });
    const samples = [{ name: 'lab-1', text: 'x' }];
    const g = await gp.offMachineCheck(clean, runner, samples, undefined, { referenceDoc: 'doc text', template: '<group name="a">\n</group>\n', confirm: confirmSend, what: { inputs: ['lab-1'], referenceDoc: 'cli-ref.txt', template: true } });
    assert.equal(g.passed, true);
    assert.deepEqual(scans[0].files, ['generate-prompt/reference-doc.txt', 'generate-prompt/template.ttp', 'samples/lab-1.txt']);
    assert.equal(asked.length, 1);
    assert.match(asked[0], /^Send to gpu\.example\.net, off this machine\?/);
    assert.match(asked[0], /the sample \(lab-1\)/);
    assert.match(asked[0], /the reference doc \(cli-ref\.txt\)/);
    assert.match(asked[0], /the template in Template, with its failures and your note/);
    assert.ok(asked[0].includes(gp.GUARD_LIMITS));
    assert.match(gp.GUARD_LIMITS, /does not catch host names, usernames, serial numbers or free-text descriptions/);
    // Once per host: a second run doesn't ask; another host does.
    await gp.offMachineCheck(clean, runner, samples, undefined, { confirm: confirmSend });
    assert.equal(asked.length, 1);
    await gp.offMachineCheck(clean, fakeRunner('', { leavesMachine: true, host: '198.51.100.9' }), samples, undefined, { confirm: confirmSend });
    assert.equal(asked.length, 2);
    // Library mode: the extra files are added to the scanned paths.
    await gp.offMachineCheck(clean, runner, samples, { files: { 'p/samples/a.txt': 'x' }, paths: ['p/samples'] }, { referenceDoc: 'doc' });
    assert.deepEqual(scans[scans.length - 1].paths, ['p/samples', 'generate-prompt/reference-doc.txt']);
});

test('a no to the question sends nothing, and is asked again next time', withEngine(async (t, bridge) => {
    const samples = [{ name: 'lab-1', text: 'Gateway of last resort is 192.0.2.1 to network 0.0.0.0\n' }];
    let answers = [false, true];
    const confirmSend = gp.createSendConfirmer(() => answers.shift());
    const runner = fakeRunner('```ttp\n<group name="x">\n</group>\n```', { leavesMachine: true, host: 'gpu.example.net' });
    const no = await gp.generateCandidates({ engine: bridge, source: { samples }, samples, runner, confirmSend });
    assert.equal(runner.calls.length, 0);
    assert.equal(no.blocked.declined, true);
    assert.match(no.blocked.message, /Nothing was sent to gpu\.example\.net/);
    await gp.generateCandidates({ engine: bridge, source: { samples }, samples, runner, confirmSend });
    assert.ok(runner.calls.length >= 1);
    assert.equal(answers.length, 0, 'asked twice: the no wasn\'t remembered');
}));

test('a private address in the reference doc or the template blocks Generate and Refine (real guard)', withEngine(async (t, bridge) => {
    const samples = [{ name: 'lab-1', text: 'Gateway of last resort is 192.0.2.1 to network 0.0.0.0\n' }];
    const runner = fakeRunner('```ttp\n<group name="x">\n</group>\n```', { leavesMachine: true, host: 'gpu.example.net' });
    const res = await gp.generateCandidates({ engine: bridge, source: { samples }, samples, runner, referenceDoc: 'Example: ping 10.20.30.40' });
    assert.ok(res.blocked);
    assert.match(res.blocked.message, /generate-prompt\/reference-doc\.txt/);
    await assert.rejects(gp.refineCandidate({ engine: bridge, source: { samples }, samples, runner, template: '<group name="x">\nvia 10.20.30.40 {{ x }}\n</group>\n', generator: 'model' }),
        err => err.code === 'guard-blocked' && /generate-prompt\/template\.ttp/.test(err.message));
    assert.equal(runner.calls.length, 0);
}));

test('with no tokenizer, the prompt keeps a margin of 15% of the window (at least 160 tokens)', async () => {
    assert.equal(gp.estimateMargin(4096), 615);
    assert.equal(gp.estimateMargin(1000), 160);
    assert.equal(gp.estimateMargin(32768), 4916);
    const B = 'http://localhost:11434';
    let sent = null;
    const { runner } = runnerOn(ollama({
        [`POST ${B}/api/chat`]: body => { if (body.options.num_predict !== 1) sent = body; return oreply('```ttp\n<group name="x">\n</group>\n```'); },
        [`GET ${B}/api/ps`]: { body: { models: [{ name: 'qwen2.5-coder:14b', model: 'qwen2.5-coder:14b', context_length: 4096 }] } },
    }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b' });
    await runner.load();
    const fakeEngine = {};
    // modelRun via refineCandidate, which needs no engine check before the model is asked.
    await gp.refineCandidate({ engine: fakeEngine, source: {}, samples: ROUTES, runner, template: '', generator: 'model' }).catch(() => {});
    assert.ok(sent, 'the model was asked');
    assert.ok(gp.messagesTokens(sent.messages) + sent.options.num_predict <= 4096 - gp.estimateMargin(4096), `${gp.messagesTokens(sent.messages)} + ${sent.options.num_predict}`);
    assert.equal(sent.options.num_ctx, 4096);
});

test('trimWarning: the server read noticeably fewer prompt tokens than were sent', () => {
    const est = { tokens: 3000, counted: false };
    assert.equal(gp.trimWarning(est, { usage: { prompt_tokens: 2500 } }), '', 'the estimate guesses high');
    assert.match(gp.trimWarning(est, { usage: { prompt_tokens: 1500 } }), /^the server may have trimmed the prompt: it read 1500 tokens of a prompt estimated at 3000/);
    const counted = { tokens: 3000, counted: true };
    assert.match(gp.trimWarning(counted, { usage: { prompt_tokens: 2500 } }), /counted at 3000/);
    assert.equal(gp.trimWarning(counted, { usage: { prompt_tokens: 2950 } }), '');
    assert.equal(gp.trimWarning(est, { usage: null }), '', 'no usage, no judgement');
    assert.equal(gp.trimWarning({ tokens: 300, counted: false }, { usage: { prompt_tokens: 10 } }), '', 'too small to judge');
});

test('a candidate whose prompt the server trimmed is marked with a warning', withEngine(async (t, bridge) => {
    const B = 'http://localhost:11434';
    const { runner } = runnerOn(ollama({
        [`POST ${B}/api/chat`]: body => (body.options.num_predict === 1 ? oreply('OK') : oreply('```ttp\n<group name="x">\n</group>\n```', 'stop', 600, 20)),
    }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b' });
    await runner.load();
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner });
    const model = res.candidates.find(c => c.generator === 'model');
    assert.match(model.serverWarning, /the server may have trimmed the prompt/);
    assert.match(gp.statusText(model), /⚠ the server may have trimmed the prompt/);
}));

test('Ollama: another client reloading the model with another window changes nothing: every request asks for the window read at connect', withEngine(async (t, bridge) => {
    // The re-review's case: /api/ps shows the size the last client loaded
    // the model with. The runner must not adopt it; its requests name their own.
    const B = 'http://localhost:11434';
    let ctx = 4096;
    const bodies = [];
    const { runner } = runnerOn(ollama({
        [`GET ${B}/api/ps`]: () => ({ body: { models: [{ name: 'qwen2.5-coder:14b', model: 'qwen2.5-coder:14b', context_length: ctx }] } }),
        [`POST ${B}/api/chat`]: body => { if (body.options.num_predict !== 1) bodies.push(body); return oreply('```ttp\n<group name="x">\n</group>\n```'); },
    }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b' });
    await runner.load();
    assert.equal(runner.contextTokens, 4096);
    ctx = 8192; // another client loaded it larger
    await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner });
    assert.equal(runner.contextTokens, 4096, 'not grown to what another client loaded');
    assert.ok(bodies.length >= 1);
    for (const b of bodies) {
        assert.equal(b.options.num_ctx, 4096);
        assert.ok(gp.messagesTokens(b.messages) + b.options.num_predict <= 4096);
    }
    ctx = 2048; // or smaller: still asks for its own
    bodies.length = 0;
    await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner });
    assert.ok(bodies.every(b => b.options.num_ctx === 4096));
}));

// ---- switching source: the races

function slowRunner(name, events) {
    let release;
    const gate = new Promise(r => { release = r; });
    return {
        modelId: name, events, release,
        async load() { events.push(`load ${name}`); await gate; },
        async generate() { return ''; },
        async unload() { events.push(`unload ${name}`); },
    };
}

test('a load overtaken by another is unloaded when it ends, and never becomes the model', async () => {
    const events = [];
    const slot = gp.createRunnerSlot();
    const a = slowRunner('a', events);
    const b = slowRunner('b', events);
    const pa = slot.use(a);
    const pb = slot.use(b);
    b.release();
    assert.deepEqual(await pb, { status: 'ready' });
    a.release();
    assert.deepEqual(await pa, { status: 'stale' });
    assert.equal(slot.current, b);
    assert.deepEqual(events, ['load a', 'load b', 'unload a']);
});

test('a switch of source during a load drops it, unloading it, and frees the model in use', async () => {
    const events = [];
    const slot = gp.createRunnerSlot();
    const a = slowRunner('a', events);
    a.release();
    await slot.use(a);
    const b = slowRunner('b', events);
    const pb = slot.use(b); // a goes as b starts
    await slot.clear(); // the source switch
    b.release();
    assert.deepEqual(await pb, { status: 'stale' });
    assert.equal(slot.current, null);
    assert.deepEqual(events, ['load a', 'unload a', 'load b', 'unload b']);
    // A stale load's failure is dropped too.
    const c = { modelId: 'c', async load() { throw new Error('no GPU'); }, async generate() {}, async unload() { events.push('unload c'); } };
    const pc = slot.use(c);
    await slot.clear();
    assert.deepEqual(await pc, { status: 'stale' });
    // A current load's failure is reported.
    await assert.rejects(slot.use(c), /no GPU/);
});

test('the source select is locked while a model loads or connects, or a run is going', () => {
    assert.equal(gp.sourceLocked({ modelState: 'loading', busy: false }), true);
    assert.equal(gp.sourceLocked({ modelState: 'ready', busy: true }), true);
    assert.equal(gp.sourceLocked({ modelState: 'ready', busy: false }), false);
    assert.equal(gp.sourceLocked({ modelState: 'failed', busy: false }), false);
});

// ---- hardening

test('every request refuses redirects', async () => {
    const { runner, srv } = runnerOn(ollama(), { baseURL: 'http://localhost:11434/v1', model: 'qwen2.5-coder:14b' });
    await runner.load();
    assert.ok(srv.calls.length > 3 && srv.calls.every(c => c.redirect === 'error'));
});

test('a 200 reply that isn\'t JSON, or is streamed, or is too big is an error that says so', async () => {
    const B = 'http://localhost:11434';
    const html = runnerOn(ollama({ [`GET ${B}/v1/models`]: { body: '<!doctype html><title>Router</title>', headers: { 'Content-Type': 'text/html' } } }), { baseURL: `${B}/v1`, model: 'm' }).runner;
    await assert.rejects(html.load(), err => err.code === 'bad-reply' && /isn't JSON \(text\/html: <!doctype html>/.test(err.message));
    const sse = runnerOn(ollama({ [`POST ${B}/api/chat`]: { body: 'data: {"choices":[]}\n\ndata: [DONE]\n', headers: { 'Content-Type': 'text/event-stream' } } }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b' }).runner;
    await assert.rejects(sse.load(), err => err.code === 'bad-reply' && /streamed its reply/.test(err.message));
    const big = runnerOn(ollama({ [`GET ${B}/v1/models`]: { body: '{}', headers: { 'Content-Length': String(oa.MAX_REPLY_BYTES + 1) } } }), { baseURL: `${B}/v1`, model: 'm' }).runner;
    await assert.rejects(big.load(), err => err.code === 'bad-reply' && /over 8 MB/.test(err.message));
    const huge = '{"data":[],"pad":"' + 'x'.repeat(oa.MAX_REPLY_BYTES) + '"}';
    const big2 = runnerOn(ollama({ [`GET ${B}/v1/models`]: { body: huge } }), { baseURL: `${B}/v1`, model: 'm' }).runner;
    await assert.rejects(big2.load(), err => err.code === 'bad-reply' && /over 8 MB/.test(err.message));
});

test('a base URL with a query string or fragment is refused, not cut', () => {
    assert.throws(() => oa.normalizeBaseURL('https://gpu.example.net/v1?api-version=2024-10-21'), err => err.code === 'bad-url' && /query string or fragment/.test(err.message));
    assert.throws(() => oa.normalizeBaseURL('http://localhost:11434/v1#x'), /query string or fragment/);
    assert.throws(() => oa.normalizeBaseURL('http://localhost:11434/v1?'), /query string or fragment/);
});

test('a name under .localhost is this machine only where the browser hardcodes it (not Safari)', () => {
    assert.equal(oa.isLoopback('http://ollama.localhost:11434/v1', { ua: CHROME_UA }), true);
    assert.equal(oa.isLoopback('http://ollama.localhost:11434/v1', { ua: FIREFOX_UA }), true);
    assert.equal(oa.isLoopback('http://ollama.localhost:11434/v1', { ua: SAFARI_UA }), false);
    assert.equal(oa.isLoopback('http://localhost:11434/v1', { ua: SAFARI_UA }), true);
    const r = oa.createOpenAIRunner({ baseURL: 'http://ollama.localhost:11434/v1', model: 'm', fetch: async () => {}, userAgent: SAFARI_UA });
    assert.equal(r.leavesMachine, true);
    assert.equal(oa.isLoopback('http://[::1]:8080/v1'), true);
});

// ------------------------------------------------------------ fix round 2

test('a yes is remembered per scheme, host and port and forwarding target, and asked again for a kind of text not listed', async () => {
    const r = (baseURL, forwardedTo = '') => ({ baseURL, host: new URL(baseURL).hostname, forwardedTo });
    assert.equal(gp.sendKey(r('http://gpu.example.net:11434/v1')), 'http://gpu.example.net:11434');
    assert.equal(gp.sendKey(r('http://localhost:11434/v1', 'https://ollama.com:443')), 'http://localhost:11434 → https://ollama.com:443');
    const asked = [];
    const confirm = gp.createSendConfirmer(text => { asked.push(text); return true; });
    const clean = { async engineGuard() { return { result: { passed: true, findings: [], problems: [] } }; } };
    const samples = [{ name: 'lab-1', text: 'x' }];
    const run = (runner, what) => gp.offMachineCheck(clean, Object.assign({ leavesMachine: true }, runner), samples, undefined, { confirm, what, referenceDoc: what.referenceDoc ? 'doc' : '' });
    await run(r('http://gpu.example.net:11434/v1'), { inputs: ['lab-1'] });
    assert.equal(asked.length, 1);
    await run(r('http://gpu.example.net:11434/v1'), { inputs: ['lab-1'] });
    assert.equal(asked.length, 1, 'same server, same kinds: not asked again');
    await run(r('https://gpu.example.net:11434/v1'), { inputs: ['lab-1'] });
    assert.equal(asked.length, 2, 'another scheme');
    await run(r('http://gpu.example.net:8080/v1'), { inputs: ['lab-1'] });
    assert.equal(asked.length, 3, 'another port');
    await run(r('http://gpu.example.net:11434/v1'), { inputs: ['lab-1'], referenceDoc: 'cli-ref.txt' });
    assert.equal(asked.length, 4, 'a reference doc added after the yes');
    assert.match(asked[3], /the reference doc \(cli-ref\.txt\)/);
    await run(r('http://gpu.example.net:11434/v1'), { inputs: ['lab-1'], referenceDoc: 'cli-ref.txt' });
    assert.equal(asked.length, 4);
    await run(r('http://gpu.example.net:11434/v1'), { inputs: ['lab-1'], template: true });
    assert.equal(asked.length, 5, 'the template, on Refine');
    // Forwarding to another host is another key.
    await run(r('http://localhost:11434/v1', 'https://ollama.com:443'), { inputs: ['lab-1'] });
    await run(r('http://localhost:11434/v1', 'https://other.example.org'), { inputs: ['lab-1'] });
    assert.equal(asked.length, 7);
});

test('the doubled-reply retry\'s fallback room counts the wider no-tokenizer margin', withEngine(async (t, bridge) => {
    // No tokenizer: margin = estimateMargin(ctx). Pick a window where the
    // first reply fits, the doubled one doesn't, and the room left beside
    // the prompt (ctx - margin - prompt) is more than the first reply.
    const VLANS = [{ name: 'lab-1', text: 'vlan group VLAN_NAME_1 : 1\nvlan group VLAN2 : 2\n' }];
    const FIX = '<group name="vlan_groups*">\nvlan group {{ name | _start_ }} : {{ vlans | ORPHRASE }}\n</group>\n';
    const P = gp.fitPrompt(VLANS, { contextTokens: 3000 }).tokens;
    const ctx = Math.ceil((P + 1024 + 300) / 0.85);
    const margin = gp.estimateMargin(ctx);
    assert.ok(P + 1024 + margin <= ctx && P + 2048 + margin > ctx, JSON.stringify({ P, ctx, margin }));
    const calls = [];
    const runner = {
        modelId: 'm', async load() {}, async unload() {},
        async generate(messages, { onFinish, maxTokens }) {
            calls.push(maxTokens);
            const first = calls.length === 1;
            if (onFinish) onFinish({ finishReason: first ? 'length' : 'stop', usage: null });
            return '```ttp\n' + FIX + '```';
        },
    };
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner, contextTokens: ctx });
    const room = ctx - margin - P;
    assert.deepEqual(calls, [1024, room], `the retry gets ctx - ${margin} - ${P}`);
    assert.equal(res.candidates.find(c => c.generator === 'model').error, '');
}));

test('every iOS browser is WebKit: a name under .localhost is off-machine there', () => {
    const ios = [
        'Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/158.0.0.0 Mobile/15E148 Safari/604.1',
        'Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) FxiOS/150.0 Mobile/15E148 Safari/605.1.15',
        'Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.0 EdgiOS/150.0 Mobile/15E148 Safari/605.1.15',
    ];
    for (const ua of ios) assert.equal(oa.isLoopback('http://ollama.localhost:11434/v1', { ua }), false, ua);
    assert.equal(oa.hardcodesLocalhostNames(CHROME_UA), true);
});

test('the size cap counts bytes, and a body with no Content-Length is read only up to it', async () => {
    // Multi-byte text: under the cap in characters, over it in bytes.
    const chars = Math.floor(oa.MAX_REPLY_BYTES / 3) + 10;
    const wide = JSON.stringify({ data: [], pad: '€'.repeat(chars) });
    assert.ok(wide.length < oa.MAX_REPLY_BYTES);
    const B = 'http://localhost:11434';
    const r1 = runnerOn(ollama({ [`GET ${B}/v1/models`]: { body: wide } }), { baseURL: `${B}/v1`, model: 'm' }).runner;
    await assert.rejects(r1.load(), err => err.code === 'bad-reply' && /over 8 MB/.test(err.message));
    // A streamed body: reading stops (and cancels) once past the cap.
    let pulled = 0;
    let cancelled = false;
    const chunk = new Uint8Array(1024 * 1024).fill(0x20);
    const stream = { getReader() { return { async read() { pulled++; return pulled > 50 ? { done: true } : { done: false, value: chunk }; }, async cancel() { cancelled = true; } }; } };
    const fetch = async () => ({ ok: true, status: 200, headers: { get: () => null }, body: stream, async text() { throw new Error('read the stream'); } });
    const r2 = oa.createOpenAIRunner({ baseURL: `${B}/v1`, model: 'm', fetch });
    await assert.rejects(r2.listModels(), err => err.code === 'bad-reply' && /over 8 MB/.test(err.message));
    assert.ok(pulled <= 10 && cancelled, `read ${pulled} MB before stopping`);
});

test('two input names that tidy to the same file for the guard stop the run instead of hiding one', async () => {
    const clean = { async engineGuard() { return { result: { passed: true, findings: [], problems: [] } }; } };
    const g = await gp.offMachineCheck(clean, { leavesMachine: true, host: 'gpu.example.net' }, [{ name: 'core rtr', text: 'a' }, { name: 'core/rtr', text: 'b' }]);
    assert.equal(g.passed, false);
    assert.match(g.message, /tidy to the same name for the sample guard \(samples\/core_rtr\.txt\): rename one\. Nothing was sent\./);
});

// ------------------------------------------------------------ fix round 3

const VLAN3 = [
    { name: 'lab-1', text: 'vlan group VLAN_NAME_1 : 1\nvlan group VLAN2 : 2\n' },
    { name: 'lab-2', text: 'vlan group MULTI_1 : 5, 66\n' },
    { name: 'lab-3', text: 'vlan group TEST_123 : 123\n' },
];
const VLAN_FIX = '<group name="vlan_groups*">\nvlan group {{ name | _start_ }} : {{ vlans | ORPHRASE }}\n</group>\n';
const TOO_LONG = 'the prompt is longer than the context length currently available to the model; shorten the prompt, adjust the context length in settings, or use a model with a longer context length';

/** ollamaRefusing answers /api/chat with Ollama's 400 for the first `refusals` prompts, then a template. */
function ollamaRefusing(refusals) {
    const B = 'http://localhost:11434';
    const prompts = [];
    const r = runnerOn(ollama({
        [`POST ${B}/api/chat`]: body => {
            if (body.options.num_predict === 1) return oreply('OK');
            prompts.push(body.messages.map(m => m.content).join('').length);
            return prompts.length <= refusals ? { status: 400, body: { error: TOO_LONG } } : oreply('```ttp\n' + VLAN_FIX + '```');
        },
    }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b' });
    return Object.assign(r, { prompts });
}

test('Ollama refusing the prompt as too long is retried once with a smaller prompt', withEngine(async (t, bridge) => {
    const { runner, prompts } = ollamaRefusing(1);
    await runner.load();
    const steps = [];
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: VLAN3 }, samples: VLAN3, runner, onStep: s => steps.push(s) });
    const model = res.candidates.find(c => c.generator === 'model');
    assert.equal(model.error, '');
    assert.equal(model.template, VLAN_FIX);
    assert.equal(prompts.length, 2);
    assert.ok(prompts[1] < prompts[0], 'a smaller prompt');
    assert.ok(steps.some(s => /refused the model \(ollama: qwen2\.5-coder:14b\) prompt as longer than its 8192-token window \(it counted more tokens than estimated\): retrying with a smaller prompt/.test(s)), steps.join('\n'));
}));

test('refused again, or with no smaller prompt left, it fails in the panel\'s words, not Ollama\'s', withEngine(async (t, bridge) => {
    const again = ollamaRefusing(99);
    await again.runner.load();
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: VLAN3 }, samples: VLAN3, runner: again.runner });
    const model = res.candidates.find(c => c.generator === 'model');
    assert.equal(model.template, '');
    assert.equal(model.error, 'the prompt didn\'t fit the model\'s 8192-token context window (the server counted more tokens than estimated, and refused it), again after a retry with a smaller prompt');
    assert.doesNotMatch(model.error, /adjust the context length in settings/);
    assert.equal(again.prompts.length, 2, 'one retry');
    // One small sample: every shape is the same prompt, so none is smaller.
    const one = ollamaRefusing(99);
    await one.runner.load();
    const single = [VLAN3[0]];
    const res2 = await gp.generateCandidates({ engine: bridge, source: { samples: single }, samples: single, runner: one.runner });
    assert.equal(res2.candidates.find(c => c.generator === 'model').error, 'the prompt didn\'t fit the model\'s 8192-token context window (the server counted more tokens than estimated, and refused it), and no smaller prompt is left to retry with');
    assert.equal(one.prompts.length, 1);
    assert.equal(gp.promptTooLong(Object.assign(new Error(TOO_LONG), { code: 'http', status: 400 })), true);
    assert.equal(gp.promptTooLong(Object.assign(new Error('bad request'), { code: 'http', status: 400 })), false);
}));

test('a reply that stopped because the window filled says so, and retries with a smaller prompt and the same reply budget', withEngine(async (t, bridge) => {
    const calls = [];
    const runner = {
        modelId: 'm', contextTokens: 6144, async load() {}, async unload() {},
        async generate(messages, { onFinish, maxTokens }) {
            calls.push({ chars: messages.map(m => m.content).join('').length, maxTokens });
            // The server counted the prompt bigger than estimated: the window filled 300 tokens into the reply.
            if (onFinish) onFinish({ finishReason: 'length', usage: { prompt_tokens: 6144 - 300, completion_tokens: 300 } });
            return '```ttp\n<group name="a">\nvlan';
        },
    };
    const steps = [];
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: VLAN3 }, samples: VLAN3, runner, onStep: s => steps.push(s) });
    assert.ok(steps.some(s => /reply filled its 6144-token context window before the template ended \(the prompt took 5844 tokens, leaving 300 of the 1024-token reply budget\): retrying with a smaller prompt/.test(s)), steps.join('\n'));
    assert.ok(!steps.some(s => /reached the editor's/.test(s)), 'not called the editor\'s reply budget');
    assert.equal(calls.length, 2);
    assert.equal(calls[1].maxTokens, calls[0].maxTokens, 'the same reply budget');
    assert.ok(calls[1].chars < calls[0].chars);
    const model = res.candidates.find(c => c.generator === 'model');
    assert.match(model.error, /^the prompt didn't fit the model's 6144-token context window \(it filled the window: the server counted 5844 prompt tokens, more than estimated, leaving 300 for the reply\), again after a retry with a smaller prompt$/);
    // A reply that used its whole budget is the reply limit, as before.
    assert.equal(gp.windowFull({ reply: 1024, contextTokens: 8192 }, { usage: { prompt_tokens: 7168, completion_tokens: 1024 } }), null);
    assert.equal(gp.windowFull({ reply: 1024, contextTokens: 8192 }, { usage: null }), null);
    assert.deepEqual(gp.windowFull({ reply: 1024, contextTokens: 8192 }, { usage: { prompt_tokens: 7900, completion_tokens: 292 } }), { prompt: 7900, reply: 292 });
}));

// ------------------------------------------------------------ thinking (#636)

function vllm(o = {}) {
    const B = 'http://localhost:8000';
    return Object.assign({
        [`GET ${B}/v1/models`]: { body: { data: [{ id: 'Qwen/Qwen3-32B', owned_by: 'vllm', max_model_len: 32768 }] } },
        [`POST ${B}/v1/chat/completions`]: reply('OK', 'length'),
    }, o);
}

function other(o = {}) {
    const B = 'http://localhost:9000';
    return Object.assign({
        [`GET ${B}/v1/models`]: { body: { data: [{ id: 'm', owned_by: 'someone' }] } },
        [`POST ${B}/v1/chat/completions`]: reply('OK', 'length'),
    }, o);
}

/** The thinking fields each OpenAI-compatible server is sent, off and on. */
const THINK_OFF = {
    llamacpp: { chat_template_kwargs: { enable_thinking: false }, reasoning_effort: 'none' },
    vllm: { chat_template_kwargs: { enable_thinking: false }, reasoning_effort: 'none' },
    lmstudio: { chat_template_kwargs: { enable_thinking: false } },
    openai: { chat_template_kwargs: { enable_thinking: false } },
};

for (const [kind, routes, base, model, ctx] of [
    ['llamacpp', llamacpp, 'http://localhost:8080', 'qwen2.5-coder-14b-q4_k_m.gguf'],
    ['vllm', vllm, 'http://localhost:8000', 'Qwen/Qwen3-32B'],
    ['lmstudio', lmstudio, 'http://localhost:1234', 'qwen2.5-coder-14b-instruct'],
    ['openai', other, 'http://localhost:9000', 'm', 8192],
]) {
    for (const thinking of [false, true]) {
        test(`${kind}: every chat request asks for thinking ${thinking ? 'on' : 'off'}${thinking ? ' (Let the model think)' : ' by default'}`, async () => {
            const { runner, srv } = runnerOn(routes(), Object.assign({ baseURL: `${base}/v1`, model, contextTokens: ctx }, thinking ? { thinking: true } : {}));
            await runner.load();
            assert.equal(runner.serverKind, kind);
            await runner.generate([{ role: 'user', content: 'u' }], { maxTokens: 500 });
            const chats = srv.calls.filter(c => c.url === `${base}/v1/chat/completions`);
            assert.equal(chats.length, 2, 'the warm-up and the reply');
            const want = thinking ? { chat_template_kwargs: { enable_thinking: true } } : THINK_OFF[kind];
            for (const c of chats) {
                assert.deepEqual(c.body.chat_template_kwargs, want.chat_template_kwargs);
                assert.equal(c.body.reasoning_effort, want.reasoning_effort);
            }
            // The panel's box changes it for the next run, on the same connection.
            runner.thinking = !thinking;
            await runner.generate([{ role: 'user', content: 'v' }], { maxTokens: 500 });
            const last = srv.calls[srv.calls.length - 1].body;
            assert.equal(last.chat_template_kwargs.enable_thinking, !thinking);
        });
    }
}

test('Ollama: /api/chat carries think false by default, think true with thinking on, and none for a model without the thinking capability', async () => {
    const B = 'http://localhost:11434';
    const thinks = { body: { parameters: '', capabilities: ['completion', 'thinking'], model_info: { 'general.architecture': 'qwen3', 'qwen3.context_length': 32768 } } };
    for (const [thinking, show, want] of [[false, thinks, false], [true, thinks, true], [false, undefined, false], [true, { body: { capabilities: ['completion'], model_info: {} } }, undefined]]) {
        const { runner, srv } = runnerOn(ollama(show ? { [`POST ${B}/api/show`]: show } : {}), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b', thinking });
        await runner.load();
        await runner.generate([{ role: 'user', content: 'u' }], { maxTokens: 500 });
        const chats = srv.calls.filter(c => c.url === `${B}/api/chat`);
        assert.equal(chats.length, 2);
        for (const c of chats) assert.equal(c.body.think, want, JSON.stringify({ thinking, show: !!show }));
        assert.ok(!('chat_template_kwargs' in chats[1].body));
    }
});

test('a server that refuses an unknown field is retried once without it, and the field stays out for the connection', async () => {
    const B = 'http://localhost:9000';
    const seen = [];
    const { runner, srv } = runnerOn(other({
        [`POST ${B}/v1/chat/completions`]: body => {
            seen.push(Object.keys(body).sort().join(','));
            if ('chat_template_kwargs' in body) return { status: 400, body: { error: { message: 'Unrecognized request argument supplied: chat_template_kwargs', type: 'invalid_request_error' } } };
            return reply(body.max_tokens === 1 ? 'OK' : '```ttp\nx {{ y }}\n```');
        },
    }), { baseURL: `${B}/v1`, model: 'm', contextTokens: 8192 });
    await runner.load();
    assert.deepEqual(runner.droppedFields, ['chat_template_kwargs']);
    assert.equal(seen.length, 2, 'the warm-up, then once more without the field');
    const text = await runner.generate([{ role: 'user', content: 'u' }], { maxTokens: 500 });
    assert.equal(text, '```ttp\nx {{ y }}\n```');
    assert.equal(seen.length, 3, 'no second refusal: the field is left out from then on');
    assert.ok(!seen[2].includes('chat_template_kwargs'));
    assert.equal(srv.calls.filter(c => c.method === 'POST').length, 3);

    // vLLM-style: one field at a time, each named, each dropped once.
    const named = [];
    const r2 = runnerOn(vllm({
        'POST http://localhost:8000/v1/chat/completions': body => {
            if ('reasoning_effort' in body) { named.push('reasoning_effort'); return { status: 400, body: { error: { message: "Unsupported parameter: 'reasoning_effort' is not supported with this model." } } }; }
            if ('chat_template_kwargs' in body) { named.push('chat_template_kwargs'); return { status: 422, body: { detail: 'chat_template_kwargs: extra fields not permitted' } }; }
            return reply('OK');
        },
    }), { baseURL: 'http://localhost:8000/v1', model: 'Qwen/Qwen3-32B' }).runner;
    await r2.load();
    assert.deepEqual(named, ['reasoning_effort', 'chat_template_kwargs']);
    assert.deepEqual(r2.droppedFields.sort(), ['chat_template_kwargs', 'reasoning_effort']);

    // A 400 that names no field it sent is the server's error, not retried.
    let n = 0;
    const r3 = runnerOn(other({
        'POST http://localhost:9000/v1/chat/completions': body => {
            n++;
            return body.max_tokens === 1 ? reply('OK') : { status: 400, body: { error: { message: 'messages: too many' } } };
        },
    }), { baseURL: 'http://localhost:9000/v1', model: 'm', contextTokens: 8192 }).runner;
    await r3.load();
    await assert.rejects(r3.generate([{ role: 'user', content: 'u' }]), /too many/);
    assert.equal(n, 2);
    assert.deepEqual(r3.droppedFields, []);
});

test('Ollama refusing think ("does not support thinking") is retried without it', async () => {
    const B = 'http://localhost:11434';
    const bodies = [];
    const { runner } = runnerOn(ollama({
        [`POST ${B}/api/chat`]: body => {
            bodies.push(body);
            return 'think' in body ? { status: 400, body: { error: '"qwen2.5-coder:14b" does not support thinking' } } : oreply('OK');
        },
    }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b' });
    await runner.load();
    assert.deepEqual(runner.droppedFields, ['think']);
    await runner.generate([{ role: 'user', content: 'u' }]);
    assert.equal(bodies.length, 3);
    assert.ok(!('think' in bodies[2]));
});

test('onFinish reports what went on thinking: reasoning_tokens, reasoning_content or reasoning, Ollama\'s thinking, or a <think> block', async () => {
    const B = 'http://localhost:8080';
    const cases = [
        [{ choices: [{ message: { content: 'x' }, finish_reason: 'length' }], usage: { prompt_tokens: 5, completion_tokens: 900, completion_tokens_details: { reasoning_tokens: 700 } } }, { reasoningTokens: 700 }],
        [{ choices: [{ message: { content: '', reasoning_content: 'a'.repeat(300) }, finish_reason: 'length' }] }, { reasoningChars: 300 }],
        [{ choices: [{ message: { content: '', reasoning: 'b'.repeat(90) }, finish_reason: 'length' }] }, { reasoningChars: 90 }],
        [{ choices: [{ message: { content: '<think>\n' + 'c'.repeat(60) }, finish_reason: 'length' }] }, { reasoningChars: 60 }],
        [{ choices: [{ message: { content: '```ttp\nx\n```' }, finish_reason: 'stop' }] }, {}],
    ];
    for (const [body, want] of cases) {
        const { runner } = runnerOn(llamacpp({
            [`POST ${B}/v1/chat/completions`]: b => (b.max_tokens === 1 ? reply('OK') : { body }),
        }), { baseURL: `${B}/v1`, model: 'm' });
        await runner.load();
        let finish = null;
        await runner.generate([{ role: 'user', content: 'u' }], { onFinish: f => { finish = f; } });
        assert.equal(finish.reasoningTokens, want.reasoningTokens, JSON.stringify(body));
        assert.equal(finish.reasoningChars, want.reasoningChars, JSON.stringify(body));
    }
    const O = 'http://localhost:11434';
    const { runner } = runnerOn(ollama({
        [`POST ${O}/api/chat`]: b => (b.options.num_predict === 1 ? oreply('OK') : { body: { message: { role: 'assistant', content: '', thinking: 'd'.repeat(120) }, done: true, done_reason: 'length', prompt_eval_count: 9, eval_count: 40 } }),
    }), { baseURL: `${O}/v1`, model: 'qwen2.5-coder:14b', thinking: true });
    await runner.load();
    let finish = null;
    await runner.generate([{ role: 'user', content: 'u' }], { onFinish: f => { finish = f; } });
    assert.equal(finish.reasoningChars, 120);
});

test('through Generate, a 1M-token llama.cpp window gives the reply the 16K ceiling, thinking its allowance, and the cut-off says what went on thinking', withEngine(async (t, bridge) => {
    const B = 'http://localhost:8080';
    const bodies = [];
    const { runner } = runnerOn(llamacpp({
        [`GET ${B}/props`]: { body: { default_generation_settings: { n_ctx: 1048576, params: {} }, total_slots: 1, build_info: 'b13019-7f6ead10d' } },
        [`POST ${B}/v1/chat/completions`]: body => {
            if (body.max_tokens === 1) return reply('OK');
            bodies.push(body);
            return { body: { choices: [{ message: { content: '', reasoning_content: 'hmm' }, finish_reason: 'length' }], usage: { prompt_tokens: 3000, completion_tokens: body.max_tokens, completion_tokens_details: { reasoning_tokens: body.max_tokens - 10 } } } };
        },
    }), { baseURL: `${B}/v1`, model: 'qwen3.6-35b-a3b', thinking: true });
    await runner.load();
    assert.equal(runner.contextTokens, 1048576);
    const steps = [];
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner, onStep: s => steps.push(s) });
    // 16384 for the reply and 16384 for thinking, then the reply doubled.
    assert.deepEqual(bodies.map(b => b.max_tokens), [32768, 49152]);
    assert.deepEqual(bodies[0].chat_template_kwargs, { enable_thinking: true });
    const model = res.candidates.find(c => c.generator === 'model');
    assert.ok(steps.some(s => /reached the editor's 16384-token reply budget \(plus 16384 tokens for thinking\) in the model's 1048576-token context window before the template ended \(32758 tokens of it went on thinking\): retrying with a 32768-token reply budget/.test(s)), steps.join('\n'));
    assert.match(model.error, /it reached the editor's 32768-token reply budget \(plus 16384 tokens for thinking\) in the model's 1048576-token context window \(after a retry that doubled it from 16384\) \(49142 tokens of it went on thinking\)/);
    assert.match(model.error, /Turning off "Let the model think"/);

    // Thinking off: the reply alone gets the ceiling, and no hint to turn it off.
    bodies.length = 0;
    runner.thinking = false;
    const res2 = await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner });
    assert.deepEqual(bodies.map(b => b.max_tokens), [16384, 32768]);
    assert.deepEqual(bodies[0].chat_template_kwargs, { enable_thinking: false });
    assert.equal(bodies[0].reasoning_effort, 'none');
    assert.doesNotMatch(res2.candidates.find(c => c.generator === 'model').error, /Let the model think/);
}));

test('a FastAPI/pydantic server refusing chat_template_kwargs (detail list, 422) connects and generates after one retry without it', async () => {
    const B = 'http://localhost:9000';
    const seen = [];
    const { runner } = runnerOn(other({
        [`POST ${B}/v1/chat/completions`]: body => {
            seen.push('chat_template_kwargs' in body);
            if ('chat_template_kwargs' in body) {
                return { status: 422, body: { detail: [{ type: 'extra_forbidden', loc: ['body', 'chat_template_kwargs'], msg: 'Extra inputs are not permitted', input: { enable_thinking: false } }] } };
            }
            return reply(body.max_tokens === 1 ? 'OK' : '```ttp\nx {{ y }}\n```');
        },
    }), { baseURL: `${B}/v1`, model: 'm', contextTokens: 8192 });
    await runner.load();
    assert.deepEqual(runner.droppedFields, ['chat_template_kwargs']);
    assert.deepEqual(seen, [true, false], 'connect: refused once, then without the field');
    const text = await runner.generate([{ role: 'user', content: 'u' }], { maxTokens: 500 });
    assert.equal(text, '```ttp\nx {{ y }}\n```');
    assert.deepEqual(seen, [true, false, false], 'the first generate goes without it straight away');
    // The detail list reads as a message, not a bare "HTTP 422".
    const r2 = runnerOn(other({
        [`POST ${B}/v1/chat/completions`]: { status: 422, body: { detail: [{ type: 'missing', loc: ['body', 'messages'], msg: 'Field required' }] } },
    }), { baseURL: `${B}/v1`, model: 'm', contextTokens: 8192 }).runner;
    await assert.rejects(r2.load(), /body\.messages: Field required/);
});

test('the connected line says when the server refused the thinking switch', () => {
    assert.match(gp.thinkingLine({ thinking: false, droppedFields: [] }), /asks the server to turn the model's thinking off/);
    assert.match(gp.thinkingLine({ thinking: true, droppedFields: ['reasoning_effort'] }), /Let the model think is on/);
    for (const f of ['chat_template_kwargs', 'think']) {
        assert.match(gp.thinkingLine({ thinking: false, droppedFields: [f] }), new RegExp(`refused the thinking switch \\(${f}\\), so the model may think whatever "Let the model think" says`));
    }
});
