// Tests for #604: a model reply cut off mid-template is a failed candidate
// (and retried once: with a doubled reply budget when it hit its token
// limit, #607, else with a smaller prompt), the prompt is fitted by the
// model's own tokenizer when the runner has one (else by a digit-aware
// estimate), and a template that doesn't compile shows and ranks as such.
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
const { createWebLLMRunner } = require('../js/generate-webllm.js');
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

/**
 * strictCount is a stand-in tokenizer stricter than Qwen2.5's on CLI text:
 * each digit, each punctuation character, each word and each run of spaces
 * is a token.
 */
function strictCount(text) {
    return (String(text).match(/[0-9]|[^\w\s]|[A-Za-z_]+|\s+/g) || []).length;
}

/**
 * fakeRunner answers from a list of replies: a string, or {content,
 * finishReason}. It reports finishReason through onFinish, as the WebLLM
 * runner does, and counts tokens with countTokens when given.
 */
function fakeRunner(replies, opts = {}) {
    const calls = [];
    const r = {
        modelId: 'fake-model', modelVersion: 'fake-1', calls,
        async load() {},
        async generate(messages, { signal, onFinish } = {}) {
            calls.push(messages);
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

const ROUTES_DIR = path.join(__dirname, '..', 'testdata', 'prompt-fit');
// A long, digit-heavy "show ip route" capture (documentation addresses).
const ROUTES = fs.readdirSync(ROUTES_DIR).filter(f => f.endsWith('.txt')).sort()
    .map(f => ({ name: f.slice(0, -4), text: fs.readFileSync(path.join(ROUTES_DIR, f), 'utf8') }));

// Three small samples: the first prompt shape shows all three, so a retry
// has smaller shapes to go to.
const VLANS = [
    { name: 'lab-1', text: 'vlan group VLAN_NAME_1 : 1\nvlan group VLAN2 : 2\n' },
    { name: 'lab-2', text: 'vlan group MULTI_1 : 5, 66\n' },
    { name: 'lab-3', text: 'vlan group TEST_123 : 123\n' },
];
const VLANS_FIX = '<group name="vlan_groups*">\nvlan group {{ name | _start_ }} : {{ vlans | ORPHRASE }}\n</group>\n';
const CUT = '<group void="">\nCodes: L - local, C - connected, S - static, R - RIP, M - mobile, B -';

// ------------------------------------------------------------ runner

/** fakeWebLLM is a stand-in for @mlc-ai/web-llm that replies with finishReason and has a tokenizer. */
function fakeWebLLM(reply) {
    return {
        async CreateMLCEngine() {
            return {
                chat: { completions: { async create() { return reply; } } },
                async tokenize(text) { return Int32Array.from({ length: strictCount(text) }, (_, i) => i); },
                interruptGenerate() {},
                async unload() {},
            };
        },
    };
}

test('the WebLLM runner reports finish_reason and usage through onFinish, and still returns the reply text', async () => {
    const usage = { prompt_tokens: 3900, completion_tokens: 40 };
    const runner = createWebLLMRunner('m', { importer: async () => fakeWebLLM({ choices: [{ message: { content: fence(CUT) }, finish_reason: 'length' }], usage }) });
    await runner.load();
    let finish = null;
    const reply = await runner.generate([{ role: 'user', content: 'u' }], { onFinish: f => { finish = f; } });
    assert.equal(typeof reply, 'string');
    assert.equal(reply, fence(CUT));
    assert.deepEqual(finish, { finishReason: 'length', usage });
    // Without onFinish it is the same call as before.
    assert.equal(await runner.generate([{ role: 'user', content: 'u' }]), fence(CUT));
});

test('the WebLLM runner counts tokens with the model\'s tokenizer once loaded', async () => {
    const runner = createWebLLMRunner('m', { importer: async () => fakeWebLLM({ choices: [] }) });
    await assert.rejects(runner.countTokens('x'), /not loaded/);
    await runner.load();
    assert.equal(await runner.countTokens('192.0.2.1'), strictCount('192.0.2.1'));
    // A WebLLM without engine.tokenize: countTokens rejects, so the panel estimates.
    const old = createWebLLMRunner('m', { importer: async () => ({ async CreateMLCEngine() { return { chat: { completions: { async create() { return {}; } } }, async unload() {} }; } }) });
    await old.load();
    await assert.rejects(old.countTokens('x'), /no tokenizer/);
});

// ------------------------------------------------------------ cut-off replies

test('hasUnclosedGroup spots a template cut off mid-group', () => {
    assert.equal(gp.hasUnclosedGroup(CUT + '\n'), true);
    assert.equal(gp.hasUnclosedGroup(VLANS_FIX), false);
    assert.equal(gp.hasUnclosedGroup('<group name="a">\n<group name="b">\nx {{ y }}\n</group>\n'), true);
    assert.equal(gp.hasUnclosedGroup(''), false);
});

test('a reply cut off at the token limit (finish_reason "length") is a failed candidate with no template, after one retry', withEngine(async (t, bridge) => {
    const runner = fakeRunner([{ content: fence(VLANS_FIX), finishReason: 'length' }, { content: fence(VLANS_FIX), finishReason: 'length' }]);
    const steps = [];
    // A 6144-token window: a 1024-token first reply (#607), and room to double it
    // beside the prompt with the no-tokenizer margin (#608).
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner, onStep: s => steps.push(s), contextTokens: 6144 });
    const model = res.candidates.find(c => c.generator === 'model');
    assert.equal(model.template, '');
    // The reply ran out, not the prompt (#607): the message names the limit.
    assert.match(model.error, /^the model's reply was cut off before the template ended: it reached the editor's 2048-token reply budget in the model's 6144-token context window/);
    assert.match(model.error, /after a retry that doubled it from 1024/);
    assert.equal(runner.calls.length, 2, 'one retry, no more');
    assert.ok(steps.some(s => /reached the editor's 1024-token reply budget in the model's 6144-token context window before the template ended: retrying with a 2048-token reply budget \(3 samples, up to 40 lines each\)/.test(s)), steps.join('\n'));
    assert.equal(gp.statusText(model), `not checked: ${model.error}`);
    assert.equal(res.candidates[res.candidates.length - 1], model, 'a failed candidate ranks last');
}));

test('a reply holding an unclosed <group> is a cut-off reply, even when the runner says "stop"', withEngine(async (t, bridge) => {
    const runner = fakeRunner([fence(CUT), fence(CUT)]);
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner });
    const model = res.candidates.find(c => c.generator === 'model');
    assert.equal(model.template, '');
    assert.match(model.error, /cut off before the template ended/);
    assert.equal(runner.calls.length, 2);
}));

test('a reply ending with an unclosed <group> is retried once with a smaller prompt, and the retry\'s template is the candidate', withEngine(async (t, bridge) => {
    const runner = fakeRunner([fence(CUT), fence(VLANS_FIX)]);
    const steps = [];
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner, onStep: s => steps.push(s) });
    const model = res.candidates.find(c => c.generator === 'model');
    assert.equal(model.error, '');
    assert.equal(model.template, VLANS_FIX);
    assert.equal(model.gate1.passed, true, JSON.stringify(model.gate1.failures));
    assert.equal(runner.calls.length, 2);
    const user = runner.calls[1][runner.calls[1].length - 1].content;
    assert.ok(!user.includes('lab-3'), 'the retry leaves out a sample');
    assert.ok(steps.some(s => /retrying with a smaller prompt/.test(s)), steps.join('\n'));
}));

test('a reply ending with an unclosed <group> and no smaller prompt to go to fails without a retry', withEngine(async (t, bridge) => {
    const one = [{ name: 'lab-1', text: 'vlan group VLAN_NAME_1 : 1\n' }];
    const runner = fakeRunner([fence(CUT)]);
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: one }, samples: one, runner });
    const model = res.candidates.find(c => c.generator === 'model');
    assert.match(model.error, /cut off before the template ended: a <group> was never closed \(no smaller prompt to retry with\)/);
    assert.equal(runner.calls.length, 1);
}));

test('refining also reports a cut-off reply as failed', withEngine(async (t, bridge) => {
    const runner = fakeRunner([{ content: fence(CUT), finishReason: 'length' }, { content: fence(CUT), finishReason: 'length' }]);
    const c = await gp.refineCandidate({ engine: bridge, source: { samples: VLANS }, samples: VLANS, runner, template: VLANS_FIX, generator: 'model', failures: [] });
    assert.equal(c.template, '');
    assert.match(c.error, /cut off before the template ended/);
}));

// ------------------------------------------------------------ prompt fit

test('estimateTokens counts each digit and punctuation character as a token, hex letters in addresses too, other letters at three a token', () => {
    assert.equal(gp.estimateTokens('abcdef'), 2);
    assert.equal(gp.estimateTokens('192.0.2.1'), 6 + 3);
    assert.equal(gp.estimateTokens(''), 0);
    // A MAC or IPv6 address: Qwen2.5 splits its hex letters one by one (#608).
    assert.equal(gp.estimateTokens('02:00:5e:10:00:01'), 17);
    assert.equal(gp.estimateTokens('2001:db8::1'), 11);
    // But a word is still a word, and a ---- rule costs little past its first dash.
    assert.equal(gp.estimateTokens('deadbeef'), 3);
    assert.equal(gp.estimateTokens('-'.repeat(17)), 3);
    // A digit-heavy route table is estimated well above chars / 3.
    const text = ROUTES[0].text;
    assert.ok(gp.estimateTokens(text) > Math.ceil(text.length / 3) * 1.4, `${gp.estimateTokens(text)} vs ${text.length / 3}`);
});

test('fitPrompt on a digit-heavy show ip route capture keeps the reply budget, by the model\'s tokenizer', async () => {
    const SMALL = gp.MODEL.fallbackContextTokens;
    const doc = Array.from({ length: 400 }, (_, i) => `Route 198.51.100.${i % 256}/32 metric ${i * 10} age 00:${String(i % 60).padStart(2, '0')}:00.`).join('\n');
    // The model's window; and a larger one, which leaves room for the doc.
    for (const [referenceDoc, contextTokens] of [[undefined, SMALL], [doc, SMALL], [doc, 8192]]) {
        const fit = await gp.fitPromptCounted(ROUTES, { command: 'show ip route', referenceDoc, contextTokens }, strictCount);
        assert.equal(fit.counted, true);
        const real = fit.messages.reduce((n, m) => n + strictCount(m.content) + 8, 0);
        assert.equal(fit.tokens, real);
        assert.ok(real + gp.MODEL.replyTokens <= contextTokens, `prompt ${real} tokens leaves the reply ${contextTokens - real}`);
        if (contextTokens > SMALL) assert.ok(fit.doc.used && fit.doc.cut, JSON.stringify(fit.doc));
    }
    // The old chars / 3 guess picks a prompt this tokenizer counts as overflowing.
    // (The largest of the shapes for a small window: 3 samples of 40 lines.
    // A window of BIG_CONTEXT_TOKENS or more would get the bigger shapes, #608.)
    const old = gp.fitPrompt(ROUTES, { command: 'show ip route', contextTokens: gp.BIG_CONTEXT_TOKENS - 1 });
    assert.deepEqual([old.maxSamples, old.maxLines], [3, 40]);
    const budget = SMALL - gp.MODEL.replyTokens - 160;
    const oldGuess = old.messages.reduce((n, m) => n + Math.ceil(m.content.length / 3) + 8, 0);
    const oldReal = old.messages.reduce((n, m) => n + strictCount(m.content) + 8, 0);
    assert.ok(oldGuess <= budget * 1.5 && oldReal > budget, `${oldGuess} guessed, ${oldReal} counted, budget ${budget}`);
});

test('fitPrompt by the estimate also keeps the reply budget on the digit-heavy capture, with a digit-heavy doc', () => {
    const doc = Array.from({ length: 400 }, (_, i) => `Route 198.51.100.${i % 256}/32 metric ${i * 10}.`).join('\n');
    for (const contextTokens of [gp.MODEL.fallbackContextTokens, 8192]) {
        const fit = gp.fitPrompt(ROUTES, { command: 'show ip route', referenceDoc: doc, contextTokens });
        assert.ok(fit.tokens + gp.MODEL.replyTokens <= contextTokens - 160, `${fit.tokens} tokens`);
        assert.equal(fit.tokens, gp.messagesTokens(fit.messages));
        if (contextTokens > gp.MODEL.fallbackContextTokens) assert.ok(fit.doc.used && fit.doc.cut, JSON.stringify(fit.doc));
    }
});

test('the panel fits by the runner\'s tokenizer when it has one, and by the estimate when counting fails', withEngine(async (t, bridge) => {
    const counted = fakeRunner([fence(VLANS_FIX), fence(VLANS_FIX)], { countTokens: strictCount });
    // The 4096-token window, where the two counts pick different prompts.
    const contextTokens = gp.MODEL.fallbackContextTokens;
    await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner: counted, contextTokens });
    const n = counted.calls[0].reduce((a, m) => a + strictCount(m.content) + 8, 0);
    assert.ok(n + gp.MODEL.replyTokens <= contextTokens, `${n} tokens`);

    const broken = fakeRunner([fence(VLANS_FIX), fence(VLANS_FIX)], { countTokens: () => { throw new Error('no tokenizer'); } });
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: ROUTES }, samples: ROUTES, runner: broken, contextTokens });
    // By the estimate, with its wider margin (#608).
    assert.deepEqual(broken.calls[0], gp.fitPrompt(ROUTES, { contextTokens, marginTokens: gp.estimateMargin(contextTokens) }).messages);
    // The tokenizer's own fit, with the usual margin.
    const byTokenizer = await gp.fitPromptCounted(ROUTES, { contextTokens, replyTokens: gp.MODEL.replyTokens }, strictCount);
    assert.deepEqual(counted.calls[0], byTokenizer.messages);
    assert.equal(byTokenizer.margin, 160);
    assert.ok(res.candidates.some(c => c.generator === 'model'));
}));

// ------------------------------------------------------------ doesn't compile

test('a template that doesn\'t compile shows no unmatched count, ranks below every compiling one and above a failed one', withEngine(async (t, bridge) => {
    const broken = await gc.checkCandidate(bridge, { samples: VLANS }, CUT + '\n');
    assert.ok(gc.failsToCompile(broken), JSON.stringify(broken.gate1.failures));
    assert.equal(gp.statusText(broken), 'doesn\'t compile');
    const near = await gc.checkCandidate(bridge, { samples: VLANS }, '<group name="vlan_groups*">\nvlan group {{ name | _start_ }} : {{ vlans | DIGIT }}\n</group>\n');
    assert.equal(near.gate1.passed, false);
    assert.equal(gc.failsToCompile(near), false);
    assert.match(gp.statusText(near), /unmatched/);
    const good = await gc.checkCandidate(bridge, { samples: VLANS }, VLANS_FIX);
    const failed = { template: '', generator: 'model', error: 'cut off', gate1: { passed: false, failures: [] }, unmatched: 0 };
    assert.deepEqual(gc.rankCandidates([failed, broken, near, good]), [good, near, broken, failed]);
}));

test('rankCandidates puts a non-compiling template after a gate 1 failure with more unmatched lines', () => {
    const c = (name, rules, unmatched) => ({ template: name, generator: 'model', error: '', gate1: { passed: rules.length === 0, failures: rules.map(rule => ({ rule })) }, unmatched, capturedDigitTokens: 0, groups: 1 });
    const broken = c('broken', ['compile'], 1);
    const bad = c('bad', ['unmatched-line'], 99);
    assert.deepEqual(gc.rankCandidates([broken, bad]).map(x => x.template), ['bad', 'broken']);
});
