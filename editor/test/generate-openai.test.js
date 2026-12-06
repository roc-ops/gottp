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
        calls.push({ method, url, body, headers: init.headers || {}, targetAddressSpace: init.targetAddressSpace });
        if (init.signal && init.signal.aborted) throw Object.assign(new Error('aborted'), { name: 'AbortError' });
        let r = routes[`${method} ${url}`];
        if (typeof r === 'function') r = r(body, calls);
        if (r instanceof Error) throw r;
        if (!r) r = { status: 404, body: { error: { message: 'File Not Found', type: 'not_found_error', code: 404 } } };
        const status = r.status || 200;
        const text = typeof r.body === 'string' ? r.body : JSON.stringify(r.body === undefined ? {} : r.body);
        return { ok: status >= 200 && status < 300, status, async text() { return text; }, async json() { return JSON.parse(text); } };
    };
    return { fetch, calls };
}

const reply = (content, finish = 'stop') => ({ body: { choices: [{ index: 0, message: { role: 'assistant', content }, finish_reason: finish }], usage: { prompt_tokens: 10, completion_tokens: 1 } } });

// The shapes below are from each server's API docs, and were checked
// against Ollama 0.40.21 and llama-server b13019 (see the PR).
function ollama(o = {}) {
    const B = 'http://localhost:11434';
    return Object.assign({
        [`GET ${B}/v1/models`]: { body: { object: 'list', data: [{ id: 'qwen2.5-coder:14b', object: 'model', owned_by: 'library' }, { id: 'llama3.2:latest', object: 'model', owned_by: 'library' }] } },
        [`GET ${B}/api/version`]: { body: { version: '0.40.21' } },
        [`POST ${B}/v1/chat/completions`]: reply('OK', 'length'),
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
    // The one-token warm-up loads the model before its context is read.
    const warm = srv.calls.findIndex(c => c.url.endsWith('/v1/chat/completions'));
    const ps = srv.calls.findIndex(c => c.url.endsWith('/api/ps'));
    assert.ok(warm >= 0 && warm < ps, srv.calls.map(c => c.url).join('\n'));
    assert.equal(srv.calls[warm].body.max_tokens, 1);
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

test('generate sends the messages and this call\'s reply budget, and reports finish_reason "length"', async () => {
    const B = 'http://localhost:11434';
    let sent = null;
    const { runner } = runnerOn(ollama({
        [`POST ${B}/v1/chat/completions`]: body => {
            if (body.max_tokens === 1) return reply('OK', 'length');
            sent = body;
            return reply('```ttp\n<group name="routes">\n', 'length');
        },
    }), { baseURL: `${B}/v1`, model: 'qwen2.5-coder:14b', apiKey: 'sk-test' });
    await assert.rejects(runner.generate([{ role: 'user', content: 'u' }]), /not connected/);
    await runner.load();
    let finish = null;
    const text = await runner.generate([{ role: 'user', content: 'u' }], { maxTokens: 3000, onFinish: f => { finish = f; } });
    assert.equal(text, '```ttp\n<group name="routes">\n');
    assert.equal(finish.finishReason, 'length');
    assert.equal(sent.max_tokens, 3000);
    assert.equal(sent.model, 'qwen2.5-coder:14b');
    assert.equal(sent.stream, false);
    assert.deepEqual(sent.messages, [{ role: 'user', content: 'u' }]);
    // Without a per-call budget, the runner's default.
    await runner.generate([{ role: 'user', content: 'v' }]);
    assert.equal(sent.max_tokens, 1024);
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

test('a 404 for the model from chat/completions is "not found" (Ollama\'s reply)', async () => {
    const B = 'http://localhost:11434';
    const { runner } = runnerOn(ollama({
        [`GET ${B}/v1/models`]: { body: { data: [] } },
        [`POST ${B}/v1/chat/completions`]: { status: 404, body: { error: { message: 'model \'nope:1b\' not found', type: 'not_found_error' } } },
    }), { baseURL: `${B}/v1`, model: 'nope:1b' });
    await assert.rejects(runner.load(), err => err.code === 'model-not-found' && /has no model named nope:1b: model 'nope:1b' not found/.test(err.message));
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
    assert.deepEqual(gp.serverSettings(null), { source: 'webllm', preset: 'ollama', baseURL: 'http://localhost:11434/v1', model: '', contextTokens: null, rememberKey: false });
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
    assert.match(model.error, /reached its \d+-token reply limit/);
    assert.equal(model.modelVersion, 'llama.cpp b13019-7f6ead10d');
    assert.ok(bodies.length >= 2, 'retried with a larger budget');
    assert.ok(bodies[1].max_tokens > bodies[0].max_tokens, JSON.stringify(bodies.map(b => b.max_tokens)));
    // The whole captures went: 32768 tokens of context is a big one.
    const text = bodies[0].messages.map(m => m.content).join('\n');
    for (const s of ROUTES) assert.ok(text.includes(lastLine(s.text)));
}));
