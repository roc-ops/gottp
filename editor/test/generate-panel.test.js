// Tests for editor/js/generate-panel.js, the Generate panel's logic with no
// DOM: the candidate pipeline (a fake ModelRunner and the real engine, the
// built gottp.wasm through ./engine.js), the hybrid only when the
// heuristic's draft fails gate 1, refining, save enablement, the reference
// doc cut to the model's context window, and provenance. No model is
// downloaded. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const gp = require('../js/generate-panel.js');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

// templatesFile is the templates.yaml (each template's provenance) of the
// command of parser id, in the library arranged by command (ADR 0005).
const templatesFile = id => `${id.split('/')[0]}/commands/${id.split('/')[2]}/templates.yaml`;

const enc = s => new TextEncoder().encode(s);
const dec = b => new TextDecoder().decode(b);
const FIXTURES = path.join(__dirname, '..', 'testdata', 'generate');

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

/** fakeRunner is a ModelRunner that answers from a list of replies (a function reply is called). */
function fakeRunner(replies) {
    const calls = [];
    return {
        modelId: 'fake-model', modelVersion: 'fake-1', calls,
        async load(progress) {
            if (progress) progress({ progress: 1, text: 'ready' });
        },
        async generate(messages, { signal } = {}) {
            calls.push(messages);
            if (signal && signal.aborted) throw Object.assign(new Error('aborted'), { name: 'AbortError' });
            const r = replies.shift();
            if (r instanceof Error) throw r;
            return typeof r === 'function' ? r(messages) : r;
        },
        async unload() {},
    };
}

const fence = t => '```ttp\n' + t + '```';

// Samples from ntc-templates' cisco_ios show vlan group (public, Apache
// 2.0), split in two, and the template that parses them.
const VLAN_GROUPS = [
    { name: 'lab-1', text: 'vlan group VLAN_NAME_1 : 1\nvlan group VLAN2 : 2\nvlan group VLAN_TEST_123 : 123\n' },
    { name: 'lab-2', text: 'vlan group MULTI_VLAN_TEST_1 : 5, 66\nvlan group MULTI_VLAN_TEST_2 : 761-763, 197, 200, 208\n' },
];
const VLAN_GROUPS_FIX = '<group name="vlan_groups*">\nvlan group {{ name | _start_ }} : {{ vlans | ORPHRASE }}\n</group>\n';

// A hand-written heuristic draft that fails gate 1 on VLAN_GROUPS: two
// groups' lines both match "vlan group VLAN2 : 2" (double-match). The
// pipeline tests stand it in for the heuristic's own draft (withDraft), so
// a better heuristic doesn't leave them without a failing draft.
const FAILING_DRAFT = '<group name="vlan_groups*">\nvlan group {{ name }} : {{ vlans | ORPHRASE }}\n</group>\n<group name="single*">\nvlan group {{ name }} : {{ vlan | DIGIT }}\n</group>\n';

/** withDraft runs fn with GenerateCore.heuristicTemplate giving draft, and puts it back after. */
async function withDraft(draft, fn) {
    const real = gc.heuristicTemplate;
    gc.heuristicTemplate = () => draft;
    try {
        return await fn();
    } finally {
        gc.heuristicTemplate = real;
    }
}

const PORTS = fs.readdirSync(path.join(FIXTURES, 'interfaces-brief')).filter(f => f.endsWith('.txt')).sort()
    .map(f => ({ name: f.slice(0, -4), text: fs.readFileSync(path.join(FIXTURES, 'interfaces-brief', f), 'utf8') }));

// ------------------------------------------------------- reference doc

test('cutReferenceDoc cuts to the limit, at a line end near it', () => {
    assert.deepEqual(gp.cutReferenceDoc('short', 100), { text: 'short', cut: false });
    const doc = 'a'.repeat(90) + '\n' + 'b'.repeat(50);
    assert.deepEqual(gp.cutReferenceDoc(doc, 100), { text: 'a'.repeat(90), cut: true });
    // No line end in the last fifth: a hard cut.
    assert.deepEqual(gp.cutReferenceDoc('x'.repeat(10) + '\n' + 'y'.repeat(200), 100), { text: 'x'.repeat(10) + '\n' + 'y'.repeat(89), cut: true });
    assert.deepEqual(gp.cutReferenceDoc('', 0), { text: '', cut: false });
});

test('fitPrompt gives the doc what the context window leaves after the samples and instructions', () => {
    const doc = Array.from({ length: 4000 }, (_, i) => `Line ${i} of the CLI reference.`).join('\n');
    const contextTokens = gp.MODEL.fallbackContextTokens;
    const fit = gp.fitPrompt(PORTS, { command: 'show ports', referenceDoc: doc, contextTokens });
    assert.ok(fit.doc.given && fit.doc.used && fit.doc.cut, JSON.stringify(fit.doc));
    // The prompt and the reply fit the window, by the panel's own estimate.
    assert.ok(fit.tokens + gp.MODEL.replyTokens <= contextTokens, `${fit.tokens} tokens`);
    assert.equal(fit.fits, true);
    // The default window is the larger one.
    assert.ok(gp.fitPrompt(PORTS, { command: 'show ports', referenceDoc: doc }).doc.chars > fit.doc.chars);
    // Not a flat 4000 characters: the cut follows the space left.
    const roomy = gp.fitPrompt(PORTS, { command: 'show ports', referenceDoc: doc, contextTokens: 16384 });
    assert.ok(roomy.doc.chars > fit.doc.chars + 20000, `${roomy.doc.chars} vs ${fit.doc.chars}`);
    assert.ok(roomy.tokens + gp.MODEL.replyTokens <= 16384);
    const user = fit.messages[fit.messages.length - 1].content;
    assert.match(user, /Vendor documentation for this command/);
    assert.match(user, /cut to fit the model's context window/);
    // The samples come first: they are all in the prompt.
    PORTS.forEach(s => assert.ok(user.includes(s.text.split('\n')[0]), s.name));

    // A doc that fits is used whole.
    const small = gp.fitPrompt(PORTS, { referenceDoc: 'Status is up or down.' });
    assert.deepEqual(small.doc, { given: true, used: true, cut: false, chars: 21 });
    // No doc, no doc section.
    const none = gp.fitPrompt(PORTS, {});
    assert.equal(none.doc.used, false);
    assert.doesNotMatch(none.messages[none.messages.length - 1].content, /Vendor documentation/);
});

test('fitPrompt shrinks the samples shown before the window overflows, and leaves out a doc with no room', () => {
    const big = [1, 2, 3].map(n => ({ name: `s${n}`, text: Array.from({ length: 60 }, (_, i) => `Gi0/${i} 198.51.100.${i} up up ${'x'.repeat(40)} ${n}`).join('\n') + '\n' }));
    const contextTokens = gp.MODEL.fallbackContextTokens;
    const fit = gp.fitPrompt(big, { referenceDoc: 'some doc text '.repeat(100), contextTokens });
    assert.ok(fit.maxSamples < 3 || fit.maxLines < 40, JSON.stringify({ s: fit.maxSamples, l: fit.maxLines }));
    assert.ok(fit.tokens + gp.MODEL.replyTokens <= contextTokens || fit.maxLines === 15);
    const tiny = gp.fitPrompt(big, { referenceDoc: 'doc', contextTokens: 2200 });
    assert.equal(tiny.doc.used, false);
});

// ------------------------------------------------------------ pipeline

test('without a model only the heuristic runs', withEngine(async (t, bridge) => {
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: PORTS }, samples: PORTS, runner: null });
    assert.equal(res.candidates.length, 1);
    assert.equal(res.best.generator, 'heuristic');
    assert.ok(res.best.gate1.passed, JSON.stringify(res.best.gate1.failures));
    assert.equal(res.best.template, gc.heuristicTemplate(PORTS));
}));

test('generateCandidates writes the heuristic\'s <doc> of notes when asked (#562)', withEngine(async (t, bridge) => {
    const plain = await gp.generateCandidates({ engine: bridge, source: { samples: PORTS }, samples: PORTS, runner: null });
    assert.doesNotMatch(plain.heuristic.template, /<doc>/);
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: PORTS }, samples: PORTS, runner: null, explain: true });
    assert.match(res.heuristic.template, /^<doc>\nGenerated by generate-core\/66 \(the Generate heuristic\)/);
    assert.equal(res.heuristic.template.replace(/^<doc>\n[\s\S]*?\n<\/doc>\n/, ''), plain.heuristic.template);
    assert.equal(res.heuristic.gate1.passed, plain.heuristic.gate1.passed, JSON.stringify(res.heuristic.gate1.failures));
}));

test('a passing heuristic draft gets a model candidate and no hybrid', withEngine(async (t, bridge) => {
    const runner = fakeRunner([fence('<group name="x">\n{{ a }}\n</group>\n')]);
    const steps = [];
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: PORTS }, samples: PORTS, runner, command: 'show ports', onStep: s => steps.push(s) });
    assert.equal(runner.calls.length, 1, 'the model ran once: no hybrid');
    assert.deepEqual(res.candidates.map(c => c.generator).sort(), ['heuristic', 'model']);
    assert.equal(res.best.generator, 'heuristic', 'the heuristic passes, the model\'s catch-all does not');
    assert.ok(!res.candidates.find(c => c.generator === 'model').gate1.passed);
    assert.ok(steps.length >= 2);
}));

test('a failing heuristic draft gets a hybrid: the model refines it with its gate 1 failures', withEngine(async (t, bridge) => {
    const runner = fakeRunner([fence('<group name="x">\n{{ a }}\n</group>\n'), fence(VLAN_GROUPS_FIX)]);
    const res = await withDraft(FAILING_DRAFT, () => gp.generateCandidates({ engine: bridge, source: { samples: VLAN_GROUPS }, samples: VLAN_GROUPS, runner }));
    assert.ok(!res.heuristic.gate1.passed, 'the heuristic draft fails');
    assert.equal(runner.calls.length, 2);
    const hybridPrompt = runner.calls[1][runner.calls[1].length - 1].content;
    assert.ok(hybridPrompt.includes(res.heuristic.template.trim()), 'the hybrid prompt holds the heuristic draft');
    assert.match(hybridPrompt, /Problems with it:/);
    assert.match(hybridPrompt, /matched by two template lines/);
    assert.deepEqual(res.candidates.map(c => c.generator).sort(), ['heuristic', 'hybrid', 'model']);
    assert.equal(res.best.generator, 'hybrid');
    assert.ok(res.best.gate1.passed, JSON.stringify(res.best.gate1.failures));
    assert.equal(res.best.label, 'hybrid');
}));

test('when every candidate fails, the best-ranked one is still given, with its failures', withEngine(async (t, bridge) => {
    const res = await withDraft(FAILING_DRAFT, () => gp.generateCandidates({ engine: bridge, source: { samples: VLAN_GROUPS }, samples: VLAN_GROUPS, runner: null }));
    assert.equal(res.best.generator, 'heuristic');
    assert.ok(!res.best.gate1.passed);
    const rows = gp.failureRows(res.best, { 'lab-1': 'Lab 1' });
    assert.ok(rows.length > 0);
    assert.ok(rows.every(r => r.gate === 1 && r.rule));
}));

test('a model failure is a failed candidate ranked last; an abort rejects', withEngine(async (t, bridge) => {
    const runner = fakeRunner([new Error('out of memory')]);
    const res = await gp.generateCandidates({ engine: bridge, source: { samples: PORTS }, samples: PORTS, runner });
    assert.equal(res.candidates.length, 2);
    assert.equal(res.candidates[1].generator, 'model');
    assert.match(res.candidates[1].error, /out of memory/);

    const ac = new AbortController();
    ac.abort();
    await assert.rejects(gp.generateCandidates({ engine: bridge, source: { samples: PORTS }, samples: PORTS, runner: fakeRunner(['x']), signal: ac.signal }), { name: 'AbortError' });
}));

test('refineCandidate sends the failures and the note; a refined heuristic draft is a hybrid', withEngine(async (t, bridge) => {
    const heur = await gc.checkCandidate(bridge, { samples: VLAN_GROUPS }, FAILING_DRAFT, { generator: 'heuristic' });
    const runner = fakeRunner([fence(VLAN_GROUPS_FIX)]);
    const c = await gp.refineCandidate({
        engine: bridge, source: { samples: VLAN_GROUPS }, samples: VLAN_GROUPS, runner, template: heur.template, generator: 'heuristic',
        failures: heur.gate1.failures, note: 'the vlans are a list',
    });
    assert.equal(c.generator, 'hybrid');
    assert.ok(c.gate1.passed);
    const prompt = runner.calls[0][runner.calls[0].length - 1].content;
    assert.match(prompt, /The user says: the vlans are a list/);
    assert.match(prompt, /Your previous template was/);
    const again = await gp.refineCandidate({ engine: bridge, source: { samples: VLAN_GROUPS }, samples: VLAN_GROUPS, runner: fakeRunner([fence(VLAN_GROUPS_FIX)]), template: VLAN_GROUPS_FIX, generator: 'model', failures: [], note: '' });
    assert.equal(again.generator, 'model');
    await assert.rejects(gp.refineCandidate({ engine: bridge, source: { samples: VLAN_GROUPS }, samples: VLAN_GROUPS, runner: null, template: 'x' }), /download/);
}));

// --------------------------------------------------------------- save

test('saveState: library only, a parser open, a fresh check, gate 1, gate 2 when bound, no sample edits', () => {
    const pass = { template: 'T', error: '', gate1: { passed: true, failures: [] }, gate2: null };
    const ok = { libraryOpen: true, parserOpen: true, busy: false, check: pass, template: 'T', schemaBound: false, sampleEdits: false };
    assert.deepEqual(gp.saveState(ok), { enabled: true, reason: '' });
    const off = (patch, re) => {
        const s = gp.saveState(Object.assign({}, ok, patch));
        assert.equal(s.enabled, false, JSON.stringify(patch));
        assert.match(s.reason, re);
    };
    off({ libraryOpen: false }, /copy the template/);
    off({ parserOpen: false }, /New parser/);
    off({ busy: true }, /Wait/);
    off({ check: null }, /Generate a template first/);
    off({ template: 'T edited' }, /Checking/);
    off({ check: Object.assign({}, pass, { error: 'boom' }) }, /couldn't check/);
    off({ check: Object.assign({}, pass, { gate1: { passed: false, failures: [{}, {}] } }) }, /Gate 1 fails \(2 failures\)/);
    off({ schemaBound: true }, /gate 2/);
    off({ schemaBound: true, check: Object.assign({}, pass, { gate2: { passed: false, failures: [{}] } }) }, /gate 2/);
    off({ check: Object.assign({}, pass, { gate2: { passed: false, failures: [{}] } }) }, /Gate 2 fails/);
    off({ sampleEdits: true }, /unsaved edits/);
    assert.equal(gp.saveState(Object.assign({}, ok, { schemaBound: true, check: Object.assign({}, pass, { gate2: { passed: true, failures: [] } }) })).enabled, true);
});

test('replaceWarning: unsaved or hand edits and a human-made template are never replaced silently', () => {
    assert.equal(gp.replaceWarning({ current: '', baseline: '' }), '');
    assert.equal(gp.replaceWarning({ current: 'T', baseline: 'T' }), '');
    assert.match(gp.replaceWarning({ current: 'T2', baseline: 'T' }), /not saved or generated/);
    assert.match(gp.replaceWarning({ current: 'T', baseline: 'T', humanMade: true }), /human-made/);
    assert.equal(gp.replaceWarning({ current: '  ', baseline: '', humanMade: true }), '');
});

test('scratchSamples: blank inputs left out, names made sample names, mapped back to their tabs', () => {
    const { samples, inputOf } = gp.scratchSamples({ Default_Input: 'a 1\n', Empty: '  \n', 'Edge 1': 'b 2\n' });
    assert.deepEqual(samples.map(s => s.name), ['default_input', 'edge-1']);
    assert.deepEqual(inputOf, { default_input: 'Default_Input', 'edge-1': 'Edge 1' });
    const rows = gp.failureRows({ gate1: { failures: [{ rule: 'unmatched-line', message: 'm', sample: 'edge-1', lines: [3, 4] }, { rule: 'outside-group', message: 'o', template_line: 2 }] }, gate2: { failures: [{ rule: 'yang-error', message: 'y', sample: 'default_input', validation: { line: 1 } }] } }, inputOf);
    assert.deepEqual(rows.map(r => [r.gate, r.input, r.line, r.templateLine]), [[1, 'Edge 1', 3, 0], [1, '', 0, 2], [2, 'Default_Input', 1, 0]]);
});

test('provenance: the true generator, the model only for model and hybrid, the doc only when it was in the prompt', withEngine(async (t, bridge) => {
    const files = {
        'library.yaml': enc('format_version: 1\nid: 0b7d3c1e-5a2f-4e8d-9c6b-3f1a2e4d5c6b\nname: example-parsers\n'),
        'example-os/platform.yaml': enc('platform: Example OS\n'),
    };
    const hash = await gc.referenceDocHash('the doc');
    const doc = { name: 'cli-guide.txt', hash };
    const runner = fakeRunner([fence(VLAN_GROUPS_FIX), fence(VLAN_GROUPS_FIX)]);
    const res = await withDraft(FAILING_DRAFT, () => gp.generateCandidates({ engine: bridge, source: { samples: VLAN_GROUPS }, samples: VLAN_GROUPS, runner, referenceDoc: 'the doc' }));
    const hybrid = res.candidates.find(c => c.generator === 'hybrid');
    const heur = res.candidates.find(c => c.generator === 'heuristic');
    assert.ok(hybrid.docUsed && !heur.docUsed);
    assert.deepEqual(gp.provenanceFor(heur, { runner, referenceDoc: doc }), { generator: 'heuristic', generator_version: gc.GENERATOR_VERSION, allowlist_version: heur.allowlistVersion });
    const prov = gp.provenanceFor(hybrid, { runner, referenceDoc: doc });
    assert.deepEqual(prov, { generator: 'hybrid', model_id: 'fake-model', model_version: 'fake-1', generator_version: gc.GENERATOR_VERSION, allowlist_version: hybrid.allowlistVersion, reference_doc: doc });

    // Through the engine's save: the manifest records it, never the doc's text.
    const r = await bridge.engineSaveGenerated(files, {
        platform: 'Example OS', software_version: 'unknown', command: 'show members', template: hybrid.template, schema: null, provenance: prov,
        samples: VLAN_GROUPS.map(s => ({ name: s.name, text: s.text, expect_empty: false })), created: '2026-12-03T10:00:00Z',
    });
    assert.equal(r.error, '', JSON.stringify(r.problems));
    const m = dec(r.files[templatesFile(r.result.path)]);
    assert.match(m, /generator: hybrid\n/);
    assert.match(m, /model_id: fake-model/);
    assert.match(m, new RegExp(`hash: ${hash}`));
    assert.doesNotMatch(m, /the doc\b/);
    assert.doesNotMatch(m, /accepted/);
    assert.ok(!Object.keys(r.files).some(p => p.includes('/expected/')));
}));

test('the inferred schema binds and gives gate 2 (engineInferSchema over a scratch parser)', withEngine(async (t, bridge) => {
    const template = gc.heuristicTemplate(PORTS);
    const src = await gc.resolveSource(bridge, { samples: PORTS });
    const files = gc.scratchFiles(src, template, { generator: 'human' });
    const res = await bridge.engineInferSchema(files, gc.SCRATCH.dir, {});
    assert.equal(res.error, '');
    assert.ok(res.result.passed, res.result.message);
    assert.match(res.result.template, /yang=/);
    const c = await gc.checkCandidate(bridge, { samples: PORTS, schema: res.result.schema }, res.result.template, { generator: 'heuristic' });
    assert.ok(c.gate1.passed, JSON.stringify(c.gate1.failures));
    assert.ok(c.gate2 && c.gate2.passed, JSON.stringify(c.gate2));
    assert.equal(gp.saveState({ libraryOpen: true, parserOpen: true, check: c, template: res.result.template, schemaBound: true }).enabled, true);
}));

// ------------------------------------------- <doc> kept out of prompts (#581)

test('a template\'s <doc> stays out of the model\'s prompt: with or without one, the prompts are identical (#581)', () => {
    const plain = gc.heuristicTemplate(PORTS);
    const explained = gc.heuristicTemplate(PORTS, { explain: true });
    assert.match(explained, /^<doc>\n/);
    const feedback = '- The user asks for a better template.';
    for (const key of ['previous', 'draft']) {
        const with_ = t => (key === 'previous' ? { previous: { template: t, feedback } } : { draft: t });
        const a = gp.fitPrompt(PORTS, Object.assign({ command: 'show ports' }, with_(plain)));
        const b = gp.fitPrompt(PORTS, Object.assign({ command: 'show ports' }, with_(explained)));
        assert.deepEqual(b.messages, a.messages, key);
        assert.equal(b.maxLines, a.maxLines);
        assert.equal(b.maxSamples, a.maxSamples);
        assert.doesNotMatch(b.messages[b.messages.length - 1].content, /<doc>|Generate heuristic/, key);
        // In the <template> wrapper too.
        const wrapped = gc.buildMessages(PORTS, with_('<template>\n' + explained + '</template>\n'));
        assert.equal(wrapped[wrapped.length - 1].content, gc.buildMessages(PORTS, with_('<template>\n' + plain + '</template>\n')).at(-1).content);
    }
    assert.equal(gc.stripDoc('<!-- c -->\n<DOC>\nnotes\n</DOC >\n<group name="a">\nx {{ a }}\n</group>\n'), '<!-- c -->\n<group name="a">\nx {{ a }}\n</group>\n');
    assert.equal(gc.stripDoc(plain), plain);
});

test('hybrid and refined candidates drop the heuristic\'s <doc>, never regenerating it (#581)', withEngine(async (t, bridge) => {
    const heuristicDoc = gc.heuristicTemplate(PORTS, { explain: true }).match(/^<doc>\n[\s\S]*?\n<\/doc>\n/)[0];
    const draft = heuristicDoc + FAILING_DRAFT;
    // The model copies the heuristic's stamp onto its own template.
    const runner = fakeRunner([fence('<group name="x">\n{{ a }}\n</group>\n'), fence(heuristicDoc + VLAN_GROUPS_FIX)]);
    const res = await withDraft(draft, () => gp.generateCandidates({ engine: bridge, source: { samples: VLAN_GROUPS }, samples: VLAN_GROUPS, runner, explain: true }));
    assert.match(res.heuristic.template, /^<doc>\n/, 'the heuristic keeps its notes');
    const hybridPrompt = runner.calls[1].at(-1).content;
    assert.ok(hybridPrompt.includes(FAILING_DRAFT.trim()));
    assert.doesNotMatch(hybridPrompt, /<doc>|Generate heuristic/);
    const hybrid = res.candidates.find(c => c.generator === 'hybrid');
    assert.equal(hybrid.template, VLAN_GROUPS_FIX);

    const refiner = fakeRunner([fence(heuristicDoc + VLAN_GROUPS_FIX)]);
    const c = await gp.refineCandidate({ engine: bridge, source: { samples: VLAN_GROUPS }, samples: VLAN_GROUPS, runner: refiner, template: draft, generator: 'heuristic', failures: [] });
    assert.doesNotMatch(refiner.calls[0].at(-1).content, /<doc>/);
    assert.equal(c.template, VLAN_GROUPS_FIX);
    // A model's own <doc> (no heuristic stamp) is kept.
    const own = '<doc>\nmy notes\n</doc>\n' + VLAN_GROUPS_FIX;
    const kept = await gp.refineCandidate({ engine: bridge, source: { samples: VLAN_GROUPS }, samples: VLAN_GROUPS, runner: fakeRunner([fence(own)]), template: draft, generator: 'model', failures: [] });
    assert.equal(kept.template, own);
}));

// #966 round 5 (review r968c M1): a tabbed table whose header is indented
// with eight spaces and whose rows are indented with a tab. Generate's
// draft is loud; the panel re-checks it (generator heuristic) after each
// edit to the input, and Save follows that check. After more edits than
// the doubt cache holds, then an undo back to the text Generate saw, the
// re-check is as loud as Generate was, and Save stays off.
const EVICT = '        Flaps         Status    Type\n\t-----         ------    ----\n\tTe1/0/25      full      access\n\txGi0/26       half      access\n\txe-0/0/27     half      trunk\n\ternet1/28     full      routed\n';

test('a loud tabbed draft stays loud on the panel\'s re-check after nine edits and an undo (#966 round 5)', withEngine(async (t, bridge) => {
    const samples = [{ name: 's1', text: EVICT }];
    const res = await gp.generateCandidates({ engine: bridge, source: { samples }, samples, runner: null });
    const h = res.heuristic;
    assert.equal(h.gate1.passed, false, h.template);
    const rules = h.gate1.failures.map(f => f.rule);
    for (let i = 0; i < 9; i++) {
        const edited = [{ name: 's1', text: EVICT.slice(0, EVICT.length - 1 - i) }];
        await gc.checkCandidate(bridge, { samples: edited }, h.template, { generator: 'heuristic' });
    }
    const again = await gc.checkCandidate(bridge, { samples }, h.template, { generator: 'heuristic' });
    assert.equal(again.gate1.passed, false, JSON.stringify(again.gate1.failures));
    assert.deepEqual(again.gate1.failures.map(f => f.rule), rules);
    const save = gp.saveState({ libraryOpen: true, parserOpen: true, busy: false, check: again, template: h.template });
    assert.equal(save.enabled, false, save.reason);
}));
