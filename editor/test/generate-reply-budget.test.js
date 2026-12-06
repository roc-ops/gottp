// Tests for #607: the model's reply budget is sized to the job. A hybrid
// (or any refine) rewrites a draft, so its reply budget covers the draft
// (counted by the runner's tokenizer when it has one, else estimated), with
// a floor; the prompt is fitted into what the context window has left; a
// reply cut off at its token limit is retried with a doubled budget; the
// message names the limit; and the WebLLM runner takes a per-call
// maxTokens and asks WebLLM for a larger context window, falling back to
// the smaller one when that fails to load.
// A fake ModelRunner and a fake WebLLM module; no model is downloaded.
// Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const gp = require('../js/generate-panel.js');
const gc = require('../js/generate-core.js');
const { createWebLLMRunner, isGPUMemoryError } = require('../js/generate-webllm.js');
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

/** strictCount is a stand-in tokenizer: each digit, punctuation character, word and run of spaces is a token. */
function strictCount(text) {
    return (String(text).match(/[0-9]|[^\w\s]|[A-Za-z_]+|\s+/g) || []).length;
}

/**
 * fakeRunner answers from a list of replies (a string, or {content,
 * finishReason}) and records each call's messages and maxTokens.
 */
function fakeRunner(replies, opts = {}) {
    const calls = [];
    const r = {
        modelId: 'fake-model', modelVersion: 'fake-1', calls,
        async load() {},
        async generate(messages, { signal, onFinish, maxTokens } = {}) {
            calls.push({ messages, maxTokens });
            if (signal && signal.aborted) throw Object.assign(new Error('aborted'), { name: 'AbortError' });
            const next = replies.shift();
            const reply = typeof next === 'string' ? { content: next, finishReason: 'stop' } : next;
            if (onFinish) onFinish({ finishReason: reply.finishReason, usage: null });
            return reply.content;
        },
        async unload() {},
    };
    if (opts.countTokens) r.countTokens = async t => opts.countTokens(t);
    return r;
}

const fence = t => '```ttp\n' + t + '```';

/**
 * routeDraft is a show ip route-like draft template (documentation
 * addresses): the legend, the gateway line, and one routes group for each
 * of the first n route codes. routeDraft(7) is about 1180 tokens by the
 * estimate; routeDraft(4) about 1120 by strictCount.
 */
function routeDraft(n) {
    const out = [
        '<group void="">',
        'Codes: L - local, C - connected, S - static, R - RIP, M - mobile, B - BGP {{ _start_ }}',
        '       D - EIGRP, EX - EIGRP external, O - OSPF, IA - OSPF inter area {{ _line_ }}',
        '       N1 - OSPF NSSA external type 1, N2 - OSPF NSSA external type 2 {{ _line_ }}',
        '       E1 - OSPF external type 1, E2 - OSPF external type 2 {{ _line_ }}',
        '       i - IS-IS, su - IS-IS summary, L1 - IS-IS level-1, L2 - IS-IS level-2 {{ _line_ }}',
        '</group>',
        '<group name="gateway">',
        'Gateway of last resort is {{ gateway | IP }} to network {{ network | IP }}',
        '</group>',
    ];
    ['C', 'L', 'S', 'O', 'O IA', 'O E2', 'B'].slice(0, n).forEach((code, i) => {
        out.push(`<group name="routes_${i + 1}*">`);
        out.push(`${code}{{ _start_ }}  {{ network | IP }}/{{ prefix_length | DIGIT }} [{{ distance | DIGIT }}/{{ metric | DIGIT }}] via {{ next_hop | IP }}, {{ age }}, {{ interface }}`);
        out.push('  {{ network | IP }}/{{ prefix_length | DIGIT }} is directly connected, {{ interface }}');
        out.push(`  [{{ distance | DIGIT }}/{{ metric | DIGIT }}] via 198.51.100.${10 + i}, 00:0${i}:1${i}, GigabitEthernet0/0/${i}`);
        out.push('</group>');
    });
    return out.join('\n') + '\n';
}

const ROUTES = [{
    name: 'edge-1',
    text: [
        'Codes: L - local, C - connected, S - static, R - RIP, M - mobile, B - BGP',
        '',
        'Gateway of last resort is 192.0.2.1 to network 0.0.0.0',
        '',
        'S*    0.0.0.0/0 [1/0] via 192.0.2.1',
        'C     192.0.2.0/24 is directly connected, GigabitEthernet0/0/0',
        'L     192.0.2.10/32 is directly connected, GigabitEthernet0/0/0',
        'O     198.51.100.0/24 [110/2] via 192.0.2.2, 00:10:11, GigabitEthernet0/0/0',
        'B     203.0.113.0/24 [20/0] via 192.0.2.3, 1d02h',
    ].join('\n') + '\n',
}];
const ROUTES_FIX = '<group name="routes*">\n{{ code }} {{ network }} {{ rest | ORPHRASE }}\n</group>\n';
const msgTokens = (messages, count) => messages.reduce((n, m) => n + count(m.content) + 8, 0);

// ------------------------------------------------------------ the reply budget

test('the panel offers an 8192-token context window, with a 4096-token fallback, and a 1024-token reply floor', () => {
    assert.equal(gp.MODEL.contextTokens, 8192);
    assert.equal(gp.MODEL.fallbackContextTokens, 4096);
    assert.equal(gp.MODEL.replyTokens, 1024);
    assert.match(gp.MODEL.kvCacheText, /300 MB/);
});

test('replyTokensFor: without a draft 2048 in an 8192-token window, else 1024; a long draft\'s count × 1.5 + 128, by the tokenizer or the estimate', async () => {
    assert.equal(await gp.replyTokensFor(null, {}), 2048, 'no runner: the window the panel asks for');
    assert.equal(await gp.replyTokensFor(null, { contextTokens: 8192 }), 2048);
    assert.equal(await gp.replyTokensFor(null, { contextTokens: 16384 }), 2048);
    assert.equal(await gp.replyTokensFor(null, { contextTokens: 4096 }), 1024);
    assert.equal(await gp.replyTokensFor(Object.assign(fakeRunner([]), { contextTokens: 8192 }), {}), 2048);
    assert.equal(await gp.replyTokensFor(fakeRunner([]), {}), 1024, 'a runner that reports no window: 4096');
    assert.equal(await gp.replyTokensFor(null, { previous: { template: 'a {{ b }}\n' } }), 1024, 'a short draft keeps the 1024 floor');
    const est = routeDraft(7);
    assert.ok(gp.estimateTokens(est) > 1024, `${gp.estimateTokens(est)} tokens`);
    assert.equal(await gp.replyTokensFor(fakeRunner([]), { previous: { template: est } }), Math.ceil(gp.estimateTokens(est) * 1.5) + 128);
    const counted = routeDraft(4);
    const n = strictCount(counted);
    assert.ok(n > 1024 && n < 1200, `${n} tokens`);
    assert.equal(await gp.replyTokensFor(fakeRunner([], { countTokens: strictCount }), { previous: { template: counted } }), Math.ceil(n * 1.5) + 128);
    // A tokenizer that fails: the estimate.
    const broken = fakeRunner([], { countTokens: () => { throw new Error('no tokenizer'); } });
    assert.equal(await gp.replyTokensFor(broken, { previous: { template: counted } }), Math.max(1024, Math.ceil(gp.estimateTokens(counted) * 1.5) + 128));
});

test('a hybrid whose draft is over 1024 tokens gets a reply budget above 1024, and its prompt plus reply fits the context', withEngine(async (t, bridge) => {
    for (const [runnerOpts, count, draft] of [[{ countTokens: strictCount }, strictCount, routeDraft(4)], [{}, gp.estimateTokens, routeDraft(7)]]) {
        assert.ok(count(draft) > 1024, `${count(draft)} tokens`);
        // The 4096-token fallback window has no room for this draft and its
        // reply: that is a failed candidate before the model is asked.
        const small = fakeRunner([], runnerOpts);
        const no = await gp.refineCandidate({
            engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner: small, template: draft, generator: 'heuristic',
            failures: [], command: 'show ip route', contextTokens: 4096,
        });
        assert.equal(small.calls.length, 0);
        assert.match(no.error, /^no prompt fits the model's 4096-token context window with room for a \d+-token reply/);
        for (const contextTokens of [8192, 16384]) {
            const runner = fakeRunner([fence(ROUTES_FIX)], runnerOpts);
            const c = await gp.refineCandidate({
                engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner, template: draft, generator: 'heuristic',
                failures: [], command: 'show ip route', contextTokens,
            });
            assert.equal(c.generator, 'hybrid');
            assert.equal(c.error, '', c.error);
            assert.equal(runner.calls.length, 1);
            const { messages, maxTokens } = runner.calls[0];
            assert.equal(maxTokens, Math.ceil(count(draft) * 1.5) + 128);
            assert.ok(maxTokens > 1024);
            const prompt = msgTokens(messages, count);
            assert.ok(prompt + maxTokens + 160 <= contextTokens, `prompt ${prompt} + reply ${maxTokens} in ${contextTokens}`);
            assert.ok(messages[messages.length - 1].content.includes(draft.split('\n')[1]), 'the prompt holds the draft');
        }
    }
}));

test('generateCandidates sizes the hybrid\'s reply by the heuristic draft, and the model-only reply is 2048 in an 8192-token window', withEngine(async (t, bridge) => {
    // A long draft that fails gate 1 on this capture, in place of the heuristic's, so a hybrid runs.
    const draft = routeDraft(4);
    const runner = Object.assign(fakeRunner([fence(ROUTES_FIX), fence(ROUTES_FIX)], { countTokens: strictCount }), { contextTokens: 8192 });
    const real = gc.heuristicTemplate;
    gc.heuristicTemplate = () => draft;
    let res;
    try {
        res = await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner, command: 'show ip route' });
    } finally {
        gc.heuristicTemplate = real;
    }
    assert.ok(!res.heuristic.gate1.passed);
    assert.equal(runner.calls.length, 2);
    assert.equal(runner.calls[0].maxTokens, 2048, 'the model-only candidate');
    assert.ok(res.candidates.find(c => c.generator === 'hybrid' && !c.error), 'the hybrid finished');
    assert.equal(runner.calls[1].maxTokens, Math.ceil(strictCount(draft) * 1.5) + 128);
    assert.ok(runner.calls[1].maxTokens > 1024);
    const prompt = msgTokens(runner.calls[1].messages, strictCount);
    assert.ok(prompt + runner.calls[1].maxTokens + 160 <= gp.MODEL.contextTokens);
}));

test('a draft too long for any prompt to fit with its reply is a failed candidate that says so, and the model is not asked', withEngine(async (t, bridge) => {
    const runner = fakeRunner([fence(ROUTES_FIX)]);
    const draft = routeDraft(7);
    const c = await gp.refineCandidate({
        engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner, template: draft, generator: 'heuristic',
        failures: [], command: 'show ip route', contextTokens: 2048,
    });
    assert.equal(c.template, '');
    assert.equal(runner.calls.length, 0, 'no reply that could not finish');
    const reply = Math.ceil(gp.estimateTokens(draft) * 1.5) + 128;
    assert.match(c.error, new RegExp(`no prompt fits the model's 2048-token context window with room for a ${reply}-token reply`));
    assert.match(c.error, /draft/);
}));

// ------------------------------------------------------------ cut off at the limit

test('a reply cut off at its token limit is retried with double the reply budget, and the message names the limit', withEngine(async (t, bridge) => {
    const VLANS = [{ name: 'lab-1', text: 'vlan group VLAN_NAME_1 : 1\nvlan group VLAN2 : 2\n' }];
    const VLANS_FIX = '<group name="vlan_groups*">\nvlan group {{ name | _start_ }} : {{ vlans | ORPHRASE }}\n</group>\n';
    // One sample: no smaller prompt shape, but the retry still runs, with a larger reply.
    const steps = [];
    const ok = fakeRunner([{ content: fence('<group name="a">\nvlan'), finishReason: 'length' }, fence(VLANS_FIX)]);
    // A 6144-token window: a 1024-token first reply, and room to double it
    // beside the prompt with the no-tokenizer margin (#608).
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner: ok, onStep: s => steps.push(s), contextTokens: 6144 });
    const model = res.candidates.find(c => c.generator === 'model');
    assert.equal(model.error, '');
    assert.equal(model.template, VLANS_FIX);
    assert.deepEqual(ok.calls.map(c => c.maxTokens), [1024, 2048]);
    assert.ok(steps.some(s => /reached the editor's 1024-token reply budget in the model's 6144-token context window before the template ended: retrying with a 2048-token reply budget/.test(s)), steps.join('\n'));

    const cut = fakeRunner([{ content: fence(VLANS_FIX), finishReason: 'length' }, { content: fence(VLANS_FIX), finishReason: 'length' }]);
    const res2 = await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner: cut, contextTokens: 6144 });
    const failed = res2.candidates.find(c => c.generator === 'model');
    assert.equal(failed.template, '');
    assert.match(failed.error, /^the model's reply was cut off before the template ended: it reached the editor's 2048-token reply budget in the model's 6144-token context window \(after a retry that doubled it from 1024\)/);
    assert.doesNotMatch(failed.error, /prompt left too little room/);

    // A doubled reply doesn't fit beside the prompt: the retry gets what the window has left, when that is more.
    const P = gp.fitPrompt(VLANS, {}).tokens;
    // (These runners count tokens, as the estimate does: a runner with no
    // tokenizer gets a wider margin, ESTIMATE_MARGIN_SHARE of the window, #608.)
    const roomy = fakeRunner([{ content: fence(VLANS_FIX), finishReason: 'length' }, fence(VLANS_FIX)], { countTokens: gp.estimateTokens });
    const ctx = P + 1024 + 160 + 200;
    const res3 = await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner: roomy, contextTokens: ctx });
    assert.deepEqual(roomy.calls.map(c => c.maxTokens), [1024, 1224]);
    assert.equal(res3.candidates.find(c => c.generator === 'model').error, '');
    // No more room than the first reply had: no retry, and the message says why.
    const tight = fakeRunner([{ content: fence(VLANS_FIX), finishReason: 'length' }], { countTokens: gp.estimateTokens });
    const ctx2 = P + 1024 + 160;
    const res4 = await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner: tight, contextTokens: ctx2 });
    const t4 = res4.candidates.find(c => c.generator === 'model');
    assert.equal(tight.calls.length, 1);
    assert.match(t4.error, new RegExp(`it reached the editor's 1024-token reply budget in the model's ${ctx2}-token context window, and a 2048-token reply budget leaves no room for the prompt in the model's ${ctx2}-token context window`));
}));

// ------------------------------------------------------------ the WebLLM runner

/** fakeWebLLM records CreateMLCEngine's chatOpts and each request's max_tokens; failContext makes loads with that window fail. */
function fakeWebLLM(opts = {}) {
    const log = [];
    return {
        log,
        async CreateMLCEngine(modelId, config, chatOpts) {
            log.push(['create', chatOpts === undefined ? undefined : Object.assign({}, chatOpts)]);
            if (chatOpts && chatOpts.context_window_size === opts.failContext) throw new Error('device lost: out of memory');
            return {
                chat: { completions: { async create(req) { log.push(['max_tokens', req.max_tokens]); return { choices: [{ message: { content: 'ok' }, finish_reason: 'stop' }] }; } } },
                interruptGenerate() {},
                async unload() { log.push(['unload']); },
            };
        },
    };
}

test('the WebLLM runner takes maxTokens per call, else its default', async () => {
    const web = fakeWebLLM();
    const runner = createWebLLMRunner('m', { importer: async () => web, maxTokens: 1024 });
    await runner.load();
    await runner.generate([{ role: 'user', content: 'u' }]);
    await runner.generate([{ role: 'user', content: 'u' }], { maxTokens: 1778 });
    assert.deepEqual(web.log.filter(e => e[0] === 'max_tokens').map(e => e[1]), [1024, 1778]);
});

test('the WebLLM runner asks for its context window through chatOpts, and falls back when that fails to load', async () => {
    const web = fakeWebLLM();
    const runner = createWebLLMRunner('m', { importer: async () => web, contextTokens: 8192, fallbackContextTokens: 4096 });
    assert.equal(runner.contextTokens, null, 'nothing loaded yet');
    await runner.load();
    assert.deepEqual(web.log[0], ['create', { context_window_size: 8192 }]);
    assert.equal(runner.contextTokens, 8192);

    const failing = fakeWebLLM({ failContext: 8192 });
    const progress = [];
    const fb = createWebLLMRunner('m', { importer: async () => failing, contextTokens: 8192, fallbackContextTokens: 4096 });
    await fb.load(p => progress.push(p.text));
    assert.deepEqual(failing.log.map(e => e[1]), [{ context_window_size: 8192 }, { context_window_size: 4096 }]);
    assert.equal(fb.contextTokens, 4096);
    assert.ok(progress.some(s => /8192-token context window didn't fit in GPU memory \(device lost: out of memory\).*4096/.test(s)), progress.join('\n'));
    assert.deepEqual(fb.contextFallback, { wanted: 8192, reason: 'device lost: out of memory' });

    // Both fail: the load fails.
    const both = createWebLLMRunner('m', { importer: async () => ({ async CreateMLCEngine() { throw Object.assign(new Error('lost'), { name: 'DeviceLostError' }); } }), contextTokens: 8192, fallbackContextTokens: 4096 });
    await assert.rejects(both.load(), /lost/);
    assert.equal(both.contextTokens, null);

    // Without contextTokens it passes no chatOpts, and reports the model record's window (4096 when the record doesn't say).
    const plain = fakeWebLLM();
    const p = createWebLLMRunner('m', { importer: async () => plain });
    await p.load();
    assert.deepEqual(plain.log[0], ['create', undefined]);
    assert.equal(p.contextTokens, 4096);
    assert.equal(p.contextFallback, null);
    const recorded = Object.assign(fakeWebLLM(), { prebuiltAppConfig: { model_list: [{ model_id: 'm', overrides: { context_window_size: 2048 } }] } });
    const r = createWebLLMRunner('m', { importer: async () => recorded });
    await r.load();
    assert.equal(r.contextTokens, 2048);
    await r.unload();
    assert.equal(r.contextTokens, null);
});

test('the WebLLM runner falls back to the smaller window only on a GPU memory error', async () => {
    // web-llm 0.2.89's errors, by name and message.
    const named = (name, message) => Object.assign(new Error(message), { name });
    const gpu = [
        named('DeviceLostError', 'The WebGPU device was lost while loading the model. This issue often occurs due to running out of memory (OOM).'),
        named('GPUOutOfMemoryError', 'Out of memory'),
        new Error('Failed to execute \'createBuffer\' on \'GPUDevice\': buffer size exceeds maxBufferSize'),
    ];
    const other = [
        new TypeError('Failed to fetch'),
        named('WebGPUNotAvailableError', 'WebGPU is not supported in your current environment'),
        named('ShaderF16SupportError', 'This model requires WebGPU extension shader-f16'),
        new Error('no adapter'),
    ];
    for (const err of gpu) assert.equal(isGPUMemoryError(err), true, err.message);
    for (const err of other) assert.equal(isGPUMemoryError(err), false, err.message);
    for (const err of gpu) {
        const tries = [];
        const web = { async CreateMLCEngine(id, config, chatOpts) {
            tries.push(chatOpts.context_window_size);
            if (chatOpts.context_window_size === 8192) throw err;
            return { chat: { completions: { async create() { return {}; } } }, async unload() {} };
        } };
        const r = createWebLLMRunner('m', { importer: async () => web, contextTokens: 8192, fallbackContextTokens: 4096 });
        await r.load();
        assert.deepEqual(tries, [8192, 4096]);
        assert.equal(r.contextTokens, 4096);
        assert.equal(r.contextFallback.reason, err.message);
    }
    for (const err of other) {
        const tries = [];
        const web = { async CreateMLCEngine(id, config, chatOpts) { tries.push(chatOpts.context_window_size); throw err; } };
        const r = createWebLLMRunner('m', { importer: async () => web, contextTokens: 8192, fallbackContextTokens: 4096 });
        await assert.rejects(r.load(), e => e === err);
        assert.deepEqual(tries, [8192], `${err.message}: no retry at 4096`);
        assert.equal(r.contextTokens, null);
    }
});

test('the prompt fit and the reply budget read the context window from the runner (ModelRunner.contextTokens)', withEngine(async (t, bridge) => {
    const draft = routeDraft(4);
    // A runner that loaded with the 4096-token fallback: no room for this draft's reply.
    const small = Object.assign(fakeRunner([], { countTokens: strictCount }), { contextTokens: 4096 });
    const no = await gp.refineCandidate({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner: small, template: draft, generator: 'heuristic', failures: [] });
    assert.equal(small.calls.length, 0);
    assert.match(no.error, /4096-token context window/);
    // A runner that reports no window is taken to have 4096: the same.
    const silent = fakeRunner([], { countTokens: strictCount });
    const no2 = await gp.refineCandidate({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner: silent, template: draft, generator: 'heuristic', failures: [] });
    assert.equal(silent.calls.length, 0);
    assert.match(no2.error, /4096-token context window/);
    // The same draft on a runner with the larger window runs.
    for (const contextTokens of [8192, 16384]) {
        const big = Object.assign(fakeRunner([fence(ROUTES_FIX)], { countTokens: strictCount }), { contextTokens });
        const c = await gp.refineCandidate({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner: big, template: draft, generator: 'heuristic', failures: [] });
        assert.equal(c.error, '');
        const prompt = msgTokens(big.calls[0].messages, strictCount);
        assert.ok(prompt + big.calls[0].maxTokens + 160 <= contextTokens);
    }
}));

test('the draft is counted as the prompt shows it: without the heuristic\'s <doc> notes', withEngine(async (t, bridge) => {
    // The route captures, with explainTemplates on (the editor's default): the notes are most of the draft.
    const dir = path.join(__dirname, '..', 'testdata', 'prompt-fit');
    const routes = fs.readdirSync(dir).filter(f => f.endsWith('.txt')).sort().map(f => ({ name: f.slice(0, -4), text: fs.readFileSync(path.join(dir, f), 'utf8') }));
    const explained = gc.heuristicTemplate(routes, { explain: true });
    const plain = gc.stripDoc(explained);
    assert.ok(/<doc>/.test(explained) && strictCount(explained) > strictCount(plain) * 1.3, `${strictCount(explained)} vs ${strictCount(plain)}`);
    const want = Math.max(1024, Math.ceil(strictCount(plain) * 1.5) + 128);
    assert.ok(Math.ceil(strictCount(explained) * 1.5) + 128 > want, 'counting the notes would raise the budget');
    const counter = Object.assign(fakeRunner([], { countTokens: strictCount }), { contextTokens: 8192 });
    assert.equal(await gp.replyTokensFor(counter, { previous: { template: explained } }), want);
    // Refine with the heuristic's template in the editor.
    const refine = Object.assign(fakeRunner([fence(ROUTES_FIX)], { countTokens: strictCount }), { contextTokens: 8192 });
    await gp.refineCandidate({ engine: bridge, source: { samples: routes }, samples: routes, runner: refine, template: explained, generator: 'heuristic', failures: [] });
    assert.equal(refine.calls[0].maxTokens, want);
    // Generate's hybrid, from a failing draft that carries notes.
    const noted = '<doc>\n' + 'Notes on how this draft was built: each route code has its own group. '.repeat(20) + '\n</doc>\n' + routeDraft(4);
    assert.equal(gc.stripDoc(noted).trim(), routeDraft(4).trim());
    const gen = Object.assign(fakeRunner([fence(ROUTES_FIX), fence(ROUTES_FIX)], { countTokens: strictCount }), { contextTokens: 8192 });
    const real = gc.heuristicTemplate;
    gc.heuristicTemplate = () => noted;
    let res;
    try {
        res = await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner: gen, explain: true });
    } finally {
        gc.heuristicTemplate = real;
    }
    assert.ok(!res.heuristic.gate1.passed);
    assert.equal(gen.calls.length, 2);
    assert.equal(gen.calls[1].maxTokens, Math.ceil(strictCount(routeDraft(4)) * 1.5) + 128);
}));

test('noRoom names the draft only when the draft raised the reply budget', withEngine(async (t, bridge) => {
    // A short draft keeps the floor: the message doesn't blame it.
    const runner = Object.assign(fakeRunner([]), { contextTokens: 1500 });
    const c = await gp.refineCandidate({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner, template: 'a {{ b }}\n', generator: 'model', failures: [] });
    assert.match(c.error, /^no prompt fits the model's 1500-token context window with room for a 1024-token reply: the smallest prompt is \d+ tokens\.$/);
    const long = await gp.refineCandidate({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner, template: routeDraft(7), generator: 'model', failures: [] });
    assert.match(long.error, /\(the draft it rewrites needs that much\)/);
}));

// ------------------------------------------------------------ a model server's window (#636)

test('localBudget scales a model server\'s reply budget with its window: 4096, 8192, 32K and 1M', () => {
    // A 1000-token smallest prompt and a 160-token margin.
    const at = (ctx, thinking, need) => gp.localBudget(ctx, 1000, 160, thinking, need);
    assert.deepEqual([4096, 8192, 32768, 1048576].map(c => at(c, false).reply), [1024, 2048, 8192, 16384]);
    assert.deepEqual([4096, 8192, 32768, 1048576].map(c => at(c, false).think), [0, 0, 0, 0], 'no thinking allowance with thinking off');
    // Thinking on: an allowance on top, from what the window has left.
    assert.deepEqual([4096, 8192, 32768, 1048576].map(c => at(c, true).think), [1024, 2048, 8192, 16384]);
    assert.equal(gp.LOCAL.replyCeilingTokens, 16384);
    // Never below today's numbers, even with no room: noRoom then says so.
    assert.equal(gp.localBudget(8192, 8000, 160, false).reply, 2048);
    assert.equal(gp.localBudget(8192, 8000, 160, true).think, 0);
    // The room left after the smallest prompt, when that is under the share.
    assert.equal(gp.localBudget(65536, 60000, 160, false).reply, 65536 - 60000 - 160);
    // A draft's need is still the floor.
    const d = at(32768, true, 12000);
    assert.equal(d.reply, 12000);
    assert.equal(d.byDraft, true);
    assert.equal(d.think, 8192);
    assert.equal(at(32768, false, 3000).byDraft, false);
});

test('replyTokensFor: a model server\'s run is sized by its window; WebLLM and a runner that isn\'t a server keep 2048', async () => {
    const SAMPLES = [{ name: 'lab-1', text: 'vlan group VLAN_NAME_1 : 1\nvlan group VLAN2 : 2\n' }];
    const server = ctx => Object.assign(fakeRunner([]), { source: 'server', contextTokens: ctx });
    assert.equal(await gp.replyTokensFor(server(1048576), {}, SAMPLES), 16384);
    assert.equal(await gp.replyTokensFor(server(32768), {}, SAMPLES), 8192);
    assert.equal(await gp.replyTokensFor(server(8192), {}, SAMPLES), 2048);
    assert.equal(await gp.replyTokensFor(server(4096), {}, SAMPLES), 1024);
    // A typed budget still wins.
    assert.equal(await gp.replyTokensFor(server(1048576), { replyTokens: 3000 }, SAMPLES), 3000);
    // WebLLM's runner (no source) is unchanged, whatever its window.
    assert.equal(await gp.replyTokensFor(Object.assign(fakeRunner([]), { contextTokens: 1048576 }), {}, SAMPLES), 2048);
    assert.equal(await gp.replyTokensFor(Object.assign(fakeRunner([]), { contextTokens: 4096 }), {}, SAMPLES), 1024);
    assert.equal(await gp.replyTokensFor(null, { contextTokens: 1048576 }, SAMPLES), 2048);
    // A draft-rewriting run on a server: the draft's need, or the scaled budget when more.
    const draft = routeDraft(7);
    const need = Math.ceil(gp.estimateTokens(draft) * 1.5) + 128;
    assert.equal(await gp.replyTokensFor(server(8192), { previous: { template: draft } }, SAMPLES), need);
    assert.equal(await gp.replyTokensFor(server(1048576), { previous: { template: draft } }, SAMPLES), 16384);
});

test('through Generate, a server runner with a 1M window asks for 16384 first, and a cut-off is retried within the window', withEngine(async (t, bridge) => {
    const VLANS = [{ name: 'lab-1', text: 'vlan group VLAN_NAME_1 : 1\nvlan group VLAN2 : 2\n' }];
    const runner = Object.assign(fakeRunner([{ content: fence('<group name="a">\nvlan'), finishReason: 'length' }, { content: fence('<group name="a">\nvlan'), finishReason: 'length' }]), { source: 'server', contextTokens: 1048576 });
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner });
    assert.deepEqual(runner.calls.map(c => c.maxTokens), [16384, 32768]);
    const model = res.candidates.find(c => c.generator === 'model');
    assert.match(model.error, /it reached the editor's 32768-token reply budget in the model's 1048576-token context window \(after a retry that doubled it from 16384\)\.$/);
    // A thinking runner: the allowance rides on top, and the reply part is what doubles.
    const thinker = Object.assign(fakeRunner([{ content: '', finishReason: 'length' }, fence('<group name="a">\nvlan group {{ name }} : {{ vlans }}\n</group>\n')]), { source: 'server', contextTokens: 32768, thinking: true });
    await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner: thinker });
    assert.deepEqual(thinker.calls.map(c => c.maxTokens), [16384, 24576]);
}));

test('a cut-off message names thinking the runner reported, and suggests turning thinking off only when it is on', withEngine(async (t, bridge) => {
    const VLANS = [{ name: 'lab-1', text: 'vlan group VLAN_NAME_1 : 1\nvlan group VLAN2 : 2\n' }];
    const cutRunner = (extra, finish) => {
        const r = Object.assign(fakeRunner([]), { source: 'server', contextTokens: 8192 }, extra);
        r.generate = async (messages, { onFinish, maxTokens } = {}) => {
            r.calls.push({ maxTokens });
            if (onFinish) onFinish(Object.assign({ finishReason: 'length', usage: null }, finish));
            return '<think>…';
        };
        return r;
    };
    const run = async r => (await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner: r })).candidates.find(c => c.generator === 'model').error;
    const a = await run(cutRunner({ thinking: true }, { reasoningTokens: 1900 }));
    assert.match(a, /\(1900 tokens of it went on thinking\)/);
    assert.match(a, /Turning off "Let the model think" in the model-server settings/);
    const b = await run(cutRunner({}, { reasoningChars: 3000 }));
    assert.match(b, /\(about 1000 tokens of it, 3000 characters, went on thinking\)/);
    assert.doesNotMatch(b, /Let the model think/);
    const c = await run(cutRunner({}, {}));
    assert.doesNotMatch(c, /thinking/);
    assert.equal(gp.thinkingText(null), '');
    assert.equal(gp.budgetText({ reply: 3000, contextTokens: 8192 }, 1000), 'the editor\'s 2000-token reply budget (plus 1000 tokens for thinking) in the model\'s 8192-token context window');
}));

test('a reply of thinking only, or of nothing, fails with its own message instead of being checked', withEngine(async (t, bridge) => {
    const VLANS = [{ name: 'lab-1', text: 'vlan group VLAN_NAME_1 : 1\nvlan group VLAN2 : 2\n' }];
    const once = (content, finish, extra) => {
        const r = Object.assign(fakeRunner([]), { source: 'server', contextTokens: 8192 }, extra);
        r.generate = async (messages, { onFinish, maxTokens } = {}) => {
            r.calls.push({ maxTokens });
            if (onFinish) onFinish(Object.assign({ finishReason: 'stop', usage: null }, finish));
            return content;
        };
        return r;
    };
    const run = async r => {
        const res = await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner: r });
        assert.equal(r.calls.length, 1, 'not retried');
        return res.candidates.find(c => c.generator === 'model');
    };
    // Thinking reported by the server, content empty, thinking on: the hint.
    const a = await run(once('', { reasoningTokens: 812 }, { thinking: true }));
    assert.equal(a.template, '');
    assert.equal(a.error, 'the model replied with thinking only (812 tokens) and no template. Turning off "Let the model think" in the model-server settings leaves the whole budget for the template.');
    // A <think> block in the content and nothing after it, thinking off: no hint.
    const b = await run(once('<think>\n' + 'x'.repeat(300) + '\n</think>\n', {}));
    assert.equal(b.error, 'the model replied with thinking only (about 100 tokens) and no template.');
    // Nothing at all.
    const c = await run(once('', {}, { thinking: true }));
    assert.equal(c.error, 'the model\'s reply was empty.');
    assert.equal(gp.statusText(c), 'not checked: the model\'s reply was empty.');
}));
