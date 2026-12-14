// Tests for editor sample sets (#585): editor/js/samples.js (an input's
// samples, the saved workspace format, the same-command hint's move into
// samples), Generate and gate 1 reading an input's samples as one sample
// set (generate-panel.js scratchSamples, GenerateCore.checkCandidate over
// the real engine), each sample parsed on its own (problems.js), and "Save
// scratch pad as parser" writing an input's samples as library samples
// (library-steps.js scratchProposal, newParser, addSample) that open again
// as the same samples. Inputs are invented, with documentation-range
// addresses. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const S = require('../js/samples.js');
const I = require('../js/inputs.js');
const P = require('../js/problems.js');
const GC = require('../js/generate-core.js');
const gp = require('../js/generate-panel.js');
const ls = require('../js/library-store.js');
const steps = require('../js/library-steps.js');
const { FakeDirectoryHandle } = require('./fakes.js');
const { engine } = require('./engine.js');

const R1 = 'R1#show ip route\nS 192.0.2.0/24 via 198.51.100.1\nC 203.0.113.0/24 is directly connected, Gi0/0\n';
const R2 = 'R2#show ip route\nS 198.51.100.0/24 via 192.0.2.1\n';
const R3 = 'R3#show ip route\nC 192.0.2.128/25 is directly connected, Gi0/2\n';

/** A plain copy (to compare with deepEqual, and to see a function changed nothing). */
const plain = v => JSON.parse(JSON.stringify(v));

// ---- Names and sample actions ---------------------------------------------

test('sample names: not empty, no spaces around, no /, unique in the input; new ones are sample-<n>', () => {
    assert.equal(S.validateSampleName('lab-1', ['a']), null);
    assert.equal(S.validateSampleName('', []), 'Name is empty');
    assert.equal(S.validateSampleName(' a', []), 'Name has leading or trailing spaces');
    assert.equal(S.validateSampleName('a/b', []), 'Name can\'t contain /');
    assert.equal(S.validateSampleName('a', ['a']), 'This input already has a sample named a');
    assert.equal(S.validateSampleName('a', ['a'], 'a'), null);
    assert.equal(S.nextSampleName([]), 'sample-1');
    assert.equal(S.nextSampleName(['sample-1', 'sample-3']), 'sample-2');
});

test('add, rename, remove and reorder samples; the shown sample stays shown', () => {
    let set = S.singleSet('one\n');
    const before = plain(set);
    const a = S.addSample(set, 'two\n');
    assert.deepEqual(plain(set), before, 'addSample changes nothing it was given');
    set = a.set;
    assert.equal(a.name, 'sample-2');
    assert.equal(set.active, 1, 'a new sample is shown');
    set = S.addSample(set, 'three\n', 'lab-3').set;
    assert.deepEqual(S.sampleNames(set), ['sample-1', 'sample-2', 'lab-3']);
    set = S.renameSample(set, 0, 'lab-1');
    assert.throws(() => S.renameSample(set, 1, 'lab-1'), /already has a sample named lab-1/);
    assert.throws(() => S.renameSample(set, 1, 'x/y'), /can't contain \//);
    set = Object.assign({}, set, { active: 1 });
    // Moving keeps the shown one shown, wherever it goes.
    set = S.moveSample(set, 1, 0);
    assert.deepEqual(S.sampleNames(set), ['sample-2', 'lab-1', 'lab-3']);
    assert.equal(set.samples[set.active].name, 'sample-2');
    set = S.moveSample(set, 2, 1);
    assert.deepEqual(S.sampleNames(set), ['sample-2', 'lab-3', 'lab-1']);
    assert.equal(S.activeText(set), 'two\n');
    // Removing the shown one shows its neighbour; the last can't go.
    set = S.removeSample(set, 0);
    assert.deepEqual(S.sampleNames(set), ['lab-3', 'lab-1']);
    assert.equal(S.activeText(set), 'three\n');
    set = S.removeSample(set, 1);
    assert.throws(() => S.removeSample(set, 0), /last sample/);
    assert.deepEqual(plain(set), { samples: [{ name: 'lab-3', text: 'three\n' }], active: 0 });
});

test('cleanSet repairs a saved set: names, texts, active', () => {
    assert.deepEqual(plain(S.cleanSet({ samples: [{ name: 'a', text: 'x' }, { name: 'a', text: 5 }, null, { name: 'b/c' }], active: 9 })),
        { samples: [{ name: 'a', text: 'x' }, { name: 'sample-1', text: '' }, { name: 'sample-2', text: '' }], active: 0 });
    assert.deepEqual(plain(S.cleanSet(null)), plain(S.singleSet('')));
    assert.deepEqual(plain(S.cleanSet({ samples: [] })), plain(S.singleSet('')));
});

// ---- The saved workspace format -------------------------------------------

test('an old workspace (no inputSamples) opens as one sample per input, unchanged', () => {
    const inputs = I.normalizeSavedInputs({ r1: R1, version: 'Cisco IOS Software\n' });
    const sets = S.setsFromSaved(inputs, undefined);
    assert.deepEqual(plain(sets), {
        r1: { samples: [{ name: 'sample-1', text: R1 }], active: 0 },
        version: { samples: [{ name: 'sample-1', text: 'Cisco IOS Software\n' }], active: 0 },
    });
    assert.deepEqual(S.selectedTexts(sets), { r1: R1, version: 'Cisco IOS Software\n' });
    // Saved again with no samples added, it is byte for byte the old format.
    assert.deepEqual(plain(S.savedFromSets(sets)), { inputs: { r1: R1, version: 'Cisco IOS Software\n' } });
    // Garbage in inputSamples never throws and never drops an input.
    for (const bad of [null, 'x', [], { r1: 'x' }, { r1: { samples: 'x' } }, { r1: { samples: [] } }]) {
        assert.deepEqual(Object.keys(S.setsFromSaved(inputs, bad)), ['r1', 'version']);
        assert.equal(S.setsFromSaved(inputs, bad).r1.samples[0].text, R1);
    }
});

test('the new format: inputs holds each shown sample (older pages read it); inputSamples the rest, without repeating the shown text', () => {
    const sets = {
        routes: { samples: [{ name: 'r1', text: R1 }, { name: 'r2', text: R2 }, { name: 'r3', text: R3 }], active: 1 },
        version: S.singleSet('Cisco IOS Software\n'),
    };
    const saved = S.savedFromSets(sets);
    assert.deepEqual(plain(saved), {
        inputs: { routes: R2, version: 'Cisco IOS Software\n' },
        inputSamples: { routes: { samples: [{ name: 'r1', text: R1 }, { name: 'r2', text: null }, { name: 'r3', text: R3 }], active: 1 } },
    });
    // What an older page sees: the inputs map, each input's shown sample.
    assert.deepEqual(I.normalizeSavedInputs(saved.inputs), { routes: R2, version: 'Cisco IOS Software\n' });
    // Loaded again (through JSON, as storage keeps it): the same sets.
    const back = plain(saved);
    assert.deepEqual(plain(S.setsFromSaved(I.normalizeSavedInputs(back.inputs), back.inputSamples)), plain(sets));
    // inputs wins for the shown sample: an older page's edit is kept.
    back.inputs.routes = 'edited by an older page\n';
    assert.equal(S.setsFromSaved(back.inputs, back.inputSamples).routes.samples[1].text, 'edited by an older page\n');
    // An input inputSamples doesn't know is one sample; one inputs doesn't have is ignored.
    const odd = S.setsFromSaved({ routes: R2, extra: 'x\n' }, Object.assign({ gone: { samples: [{ name: 'a', text: 'b' }] } }, back.inputSamples));
    assert.deepEqual(Object.keys(odd), ['routes', 'extra']);
    assert.equal(odd.extra.samples.length, 1);
    // A lone sample with its own name is kept too.
    assert.deepEqual(plain(S.savedFromSets({ a: { samples: [{ name: 'lab-1', text: 'x' }], active: 0 } })),
        { inputs: { a: 'x' }, inputSamples: { a: { samples: [{ name: 'lab-1', text: null }], active: 0 } } });
});

// ---- The same-command hint's move (#567, #585) ------------------------------

test('moveIntoSamples is lossless: each capture becomes one sample, its text unchanged; the given sets are the undo', () => {
    const sets = {
        r1_routes: S.singleSet(R1),
        version: S.singleSet('Cisco IOS Software\n'),
        r2_routes: S.singleSet(R2),
        r3_routes: { samples: [{ name: 'a', text: R3 }, { name: 'b', text: R3.replace('R3', 'R4') }], active: 1 },
    };
    const before = plain(sets);
    const r = S.moveIntoSamples(sets, ['r1_routes', 'r2_routes', 'r3_routes']);
    assert.deepEqual(plain(sets), before, 'the sets given are unchanged: they are the undo');
    assert.equal(r.target, 'r1_routes');
    assert.deepEqual(Object.keys(r.sets), ['r1_routes', 'version'], 'the moved inputs go; the others stay in order');
    assert.deepEqual(plain(r.sets.version), before.version);
    const t = r.sets.r1_routes;
    assert.deepEqual(t.samples.map(s => s.name), ['r1_routes', 'r2_routes', 'r3_routes-a', 'r3_routes-b']);
    assert.equal(t.active, 0, 'the first input\'s shown sample stays shown');
    // Every capture is there once, byte for byte, in tab and sample order.
    assert.deepEqual(t.samples.map(s => s.text), [R1, R2, R3, R3.replace('R3', 'R4')]);
    assert.deepEqual(r.moved, [
        { from: 'r2_routes', sample: 'sample-1', name: 'r2_routes' },
        { from: 'r3_routes', sample: 'a', name: 'r3_routes-a' },
        { from: 'r3_routes', sample: 'b', name: 'r3_routes-b' },
    ]);
    // Clashing names get -2; a first input with its own samples keeps them.
    const own = S.moveIntoSamples({ x: { samples: [{ name: 'y', text: '1' }], active: 0 }, y: S.singleSet('2') }, ['x', 'y']);
    assert.deepEqual(own.sets.x.samples.map(s => [s.name, s.text]), [['y', '1'], ['y-2', '2']]);
    assert.throws(() => S.moveIntoSamples(sets, ['r1_routes']), /two or more/);
});

// ---- Each sample parsed on its own: its problems ----------------------------

test('Problems: another sample\'s parse gives rows of its own input only, named by sample; the shown sample\'s rows name it', () => {
    const smap = (input, lines) => ({ Inputs: { [input]: { Lines: lines.map(([n, m]) => ({ LineNumber: n, Matched: m })) } } });
    const problems = P.collectProblems({
        inputs: { routes: R1, version: 'v\n' },
        sourceMap: smap('routes', [[0, false], [1, true], [2, true]]),
        shownSamples: { routes: 'r1' },
        sampleRuns: [
            // The other input in this run is the shown sample's: not counted again.
            { input: 'routes', sample: 'r2', inputs: { routes: R2, version: 'v\n' }, sourceMap: { Inputs: { routes: { Lines: [{ LineNumber: 1, Matched: false }] }, version: { Lines: [{ LineNumber: 0, Matched: false }] } } } },
            { input: 'routes', sample: 'r3', inputs: { routes: R3 }, error: 'boom' },
        ],
    });
    const rows = problems.map(p => [p.kind, p.input, p.sample, p.line || null]);
    assert.deepEqual(rows, [
        ['sample', 'routes', 'r3', null],
        ['unmatched', 'routes', 'r1', 1],
        ['unmatched', 'routes', 'r2', 2],
    ]);
    assert.equal(P.problemLocation(problems[2]), 'routes/r2 2');
});

// ---- Generate and gate 1 see a sample set ------------------------------------

test('scratchSamples: an input\'s samples are one sample set; a lone sample keeps its input\'s name, as before', () => {
    const sets = {
        routes: { samples: [{ name: 'r1', text: R1 }, { name: 'blank', text: '  \n' }, { name: 'r2', text: R2 }], active: 0 },
        Version: S.singleSet('Cisco IOS Software\n'),
    };
    const { samples, inputOf, sampleOf } = gp.scratchSamples(sets);
    assert.deepEqual(samples.map(s => [s.name, s.text]), [['routes-r1', R1], ['routes-r2', R2], ['version', 'Cisco IOS Software\n']]);
    assert.deepEqual(inputOf, { 'routes-r1': 'routes', 'routes-r2': 'routes', version: 'Version' });
    assert.deepEqual(sampleOf, { 'routes-r1': 'r1', 'routes-r2': 'r2' });
    // The old map form is still read as one sample per input.
    assert.deepEqual(gp.scratchSamples({ Default_Input: 'a 1\n' }).samples.map(s => s.name), ['default_input']);
    // A failure names its input tab and, for an input of several, its sample.
    const rows = gp.failureRows({ gate1: { failures: [{ rule: 'unmatched-line', message: 'm', sample: 'routes-r2', lines: [2] }] } }, inputOf, sampleOf);
    assert.equal(rows[0].input, 'routes');
    assert.equal(rows[0].inputSample, 'r2');
    const p = P.collectProblems({ generate: rows });
    assert.deepEqual([p[0].input, p[0].sample, p[0].line], ['routes', 'r2', 2]);
});

const ROUTES_TEMPLATE = '<group name="routes*">\n{{ code }} {{ prefix | PREFIX }} via {{ nexthop | IP }}\n</group>\n';

test('gate 1 checks every sample of an input as one sample set (real engine)', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const sets = {
        routes: { samples: [
            { name: 'r1', text: 'S 192.0.2.0/24 via 198.51.100.1\nS 203.0.113.0/24 via 198.51.100.2\n' },
            { name: 'r2', text: 'S 198.51.100.0/24 via 192.0.2.1\nC 203.0.113.0/24 is directly connected, Gi0/0\n' },
        ], active: 0 },
    };
    const src = gp.scratchSamples(sets);
    const c = await GC.checkCandidate(bridge, { samples: src.samples }, ROUTES_TEMPLATE, { generator: 'heuristic' });
    assert.equal(c.error, '', c.error);
    // Both samples were checked, each with its own output.
    assert.deepEqual(c.samples.map(s => s.sample).sort(), ['routes-r1', 'routes-r2']);
    const r1 = c.samples.find(s => s.sample === 'routes-r1');
    const r2 = c.samples.find(s => s.sample === 'routes-r2');
    assert.equal(r1.unmatched, 0);
    assert.deepEqual(r2.unmatchedLines, [2], 'the second sample\'s connected route is its own unmatched line');
    // Its failure goes back to the input's second sample.
    const rows = gp.failureRows(c, src.inputOf, src.sampleOf).filter(r => r.rule === 'unmatched-line');
    assert.deepEqual(rows.map(r => [r.input, r.inputSample, r.line]), [['routes', 'r2', 2]]);
    // The heuristic drafts from the whole set.
    const draft = GC.heuristicTemplate(src.samples, {});
    const d = await GC.checkCandidate(bridge, { samples: src.samples }, draft, { generator: 'heuristic' });
    assert.equal(d.samples.length, 2);
});

// ---- Library: an input's samples saved as library samples, and opened again ----

const ID = '0b7d3c1e-5a2f-4e8d-9c6b-3f1a2e4d5c6b';
const LIBRARY = {
    'library.yaml': `format_version: 1\nid: ${ID}\nname: example-parsers\n`,
    'other-os/platform.yaml': 'platform: Other-OS\n',
};

test('scratchProposal: one input of several samples proposes each as a library sample, names under the sample name rule', () => {
    const saved = S.savedFromSets({ Routes: { samples: [{ name: 'R1 lab', text: R1 }, { name: 'empty', text: ' \n' }, { name: 'r2', text: R2 }, { name: 'r2 ', text: R3 }].map((s, i) => (i === 3 ? { name: 'R2', text: R3 } : s)), active: 2 } });
    const p = steps.scratchProposal(Object.assign({ template: 'T' }, saved));
    assert.equal(p.kind, 'single');
    assert.equal(p.text, R1);
    assert.equal(p.name, 'r1-lab');
    assert.deepEqual(p.more.map(m => [m.from, m.name, m.text]), [['r2', 'r2', R2], ['R2', 'r2-2', R3]]);
    // One sample: as before.
    assert.deepEqual(steps.scratchProposal({ template: 'T', inputs: { a: 'x\n' } }), { kind: 'single', template: 'T', text: 'x\n' });
});

test('library round trip: an input\'s samples saved through New parser and Add sample open again as the same samples (real engine)', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const sets = { routes: { samples: [{ name: 'lab-1', text: R1 }, { name: 'lab-2', text: R2 }, { name: 'lab-3', text: R3 }], active: 0 } };
    const proposal = steps.scratchProposal(Object.assign({ template: ROUTES_TEMPLATE }, S.savedFromSets(sets)));
    const dir = new FakeDirectoryHandle('lib');
    for (const [p, s] of Object.entries(LIBRARY)) {
        await dir.put(p, s);
    }
    const session = new ls.LibrarySession(new ls.FolderStore(dir));
    const ctx = { session, engine: bridge, keys: null, files: await session.open(), libraryId: ID };
    // New parser with the first sample (the form the dialog fills from the proposal)…
    const first = { name: proposal.name, text: proposal.text, version: '9.0', how: 'asserted' };
    const req = steps.newParserRequest({ platform: 'Other-OS', version: '9.0', command: 'show ip route', template: proposal.template, sample: first });
    assert.equal(req.error, undefined, req.error);
    const made = await steps.newParser(ctx, req.options);
    assert.equal(made.status, 'created', JSON.stringify(made));
    // …then each other sample through Add sample, as addMoreSamples does: the
    // engine's checks, one change set each, unapproved.
    const added = [made.result.sample];
    for (const m of proposal.more) {
        ctx.files = await session.readAll();
        // The person ticked "same software version": the
        // version is their assertion; nothing else of the first is copied.
        const a = steps.addSampleRequest(made.result.parser, steps.extraSampleForm(first, m, true), added);
        assert.equal(a.error, undefined, a.error);
        const r = await steps.addSample(ctx, a.options);
        assert.equal(r.status, 'added', JSON.stringify(r));
        added.push(r.result.sample);
    }
    // The samples are library samples, samples/<sv>/<name>.txt, byte for byte.
    const cmd = 'other-os/commands/show-ip-route';
    for (const s of sets.routes.samples) {
        assert.equal(await dir.get(`${cmd}/samples/9-0/${s.name}.txt`), s.text);
    }
    assert.equal(dir.writes.some(p => p.includes('/expected/')), false, 'nothing is approved');
    // Opened again as library mode opens a library (its files with the
    // engine's view of each parser folder beside them, then the tree), the
    // parser's samples are the input's samples.
    const files = Object.fromEntries(await session.readAll());
    const view = await bridge.engineView(files);
    const all = Object.assign({}, files, view.files || {});
    const load = await bridge.engineLoad(all);
    assert.equal(load.error, '');
    const entry = load.result.parsers.find(p => p.parser.path === made.result.parser);
    const dec = b => new TextDecoder().decode(b);
    const opened = { samples: entry.samples.map(s => ({ name: s.name, text: dec(all[s.path]) })), active: 0 };
    assert.deepEqual(opened, plain(sets.routes));
});

// ---- InputTabs: the sample strip (fake DOM) ----------------------------------

class Node {
    constructor(tag) {
        this.tagName = tag.toUpperCase();
        this.children = [];
        this.listeners = {};
        this.attrs = {};
        this.dataset = {};
        this.className = '';
        this.textContent = '';
        this.hidden = false;
        const cls = new Set();
        this.classList = { toggle: (c, on) => (on ? cls.add(c) : cls.delete(c)), contains: c => cls.has(c) };
    }
    setAttribute(k, v) { this.attrs[k] = v; }
    addEventListener(t, fn) { this.listeners[t] = fn; }
    append(...k) { this.children.push(...k); }
    replaceChildren(...k) { this.children = k; }
    querySelector() { return null; }
}

function tabsEnv(t, opts = {}) {
    global.document = { createElement: tag => new Node(tag), body: new Node('body'), addEventListener() {}, removeEventListener() {} };
    t.after(() => {
        delete global.document;
        delete global.monaco;
    });
    let n = 0;
    const disposed = [];
    const model = text => ({ id: ++n, text, getValue() { return this.text; }, dispose() { disposed.push(this.id); }, isDisposed: () => false });
    global.monaco = { editor: { createModel: model } };
    const editor = { model: null, setModel(m) { this.model = m; }, saveViewState: () => null, restoreViewState() {} };
    const container = new Node('div');
    const strip = new Node('div');
    const events = [];
    const tabs = new I.InputTabs(Object.assign({
        container, sampleContainer: strip, editor,
        onChange: v => events.push(['change', Object.keys(v)]),
        onSwitch: name => events.push(['switch', name]),
        onSampleSwitch: (input, sample) => events.push(['sample', input, sample]),
        confirm: () => true,
    }, opts));
    return { tabs, container, strip, editor, events, disposed };
}

const stripTabs = strip => strip.children.filter(c => (c.className || '').split(' ').includes('sample-tab'));

test('InputTabs: the sample strip shows the shown input\'s samples when it has several; add, rename, reorder, remove and select', (t) => {
    const prompts = [];
    const env = tabsEnv(t, { prompt: (msg, v) => prompts.shift() });
    const { tabs, strip, editor, events } = env;
    tabs.setInputs({ routes: R1, version: 'v\n' }, 'routes');
    assert.equal(strip.hidden, true, 'one sample: no strip');
    // Add sample (the input's ⋯ menu, or the palette): an empty sample, shown.
    const added = tabs.addSample();
    assert.equal(added, 'sample-2');
    assert.equal(strip.hidden, false);
    assert.deepEqual(stripTabs(strip).map(c => c.dataset.sample), ['sample-1', 'sample-2']);
    assert.equal(strip.children[0].textContent, 'Samples of routes');
    assert.equal(tabs.activeSample(), 'sample-2');
    assert.equal(editor.model.getValue(), '');
    editor.model.text = R2; // typing in the shown sample
    assert.deepEqual(tabs.values(), { routes: R2, version: 'v\n' }, 'values() is each input\'s shown sample');
    // The input tab says how many samples it has.
    const routesTab = env.container.children.find(c => c.dataset.name === 'routes');
    assert.equal(routesTab.children[0].children[1].textContent, '×2');
    // Select the first sample from its strip tab.
    stripTabs(strip)[0].children[0].listeners.click();
    assert.equal(editor.model.getValue(), R1);
    assert.deepEqual(events.filter(e => e[0] === 'sample').at(-1), ['sample', 'routes', 'sample-1']);
    // Rename, with the name rule.
    prompts.push('r1', 'r1');
    tabs.renameSample('sample-1');
    tabs.renameSample('sample-2'); // to r1 again: refused
    assert.deepEqual(stripTabs(strip).map(c => c.dataset.sample), ['r1', 'sample-2']);
    // Reorder: the shown sample stays shown, its model the same.
    const shownModel = editor.model;
    tabs.moveSampleBy('r1', 1);
    assert.deepEqual(stripTabs(strip).map(c => c.dataset.sample), ['sample-2', 'r1']);
    assert.equal(editor.model, shownModel);
    assert.equal(tabs.activeSample(), 'r1');
    assert.deepEqual(JSON.parse(JSON.stringify(tabs.sampleSets().routes)), { samples: [{ name: 'sample-2', text: R2 }, { name: 'r1', text: R1 }], active: 1 });
    // The sample ⋯ menu: Move left/right are disabled at the ends; the last sample can't be deleted.
    const items = tabs.sampleMenuItems('r1');
    assert.deepEqual(items.map(i => [i[0], !!i[2]]), [['Rename…', false], ['Move left', false], ['Move right', true], ['Load from file…', false], ['Delete', false]]);
    assert.ok(tabs.menuItems('routes').some(i => i[0] === 'Add sample'));
    // Remove the shown sample: its neighbour is shown.
    tabs.removeSample('r1');
    assert.equal(tabs.activeSample(), 'sample-2');
    assert.equal(editor.model.getValue(), R2);
    assert.equal(strip.hidden, true, 'one sample again: no strip');
    assert.equal(tabs.sampleMenuItems('sample-2').at(-1)[2], true);
    // Switching input shows that input's shown sample; its strip is its own.
    tabs.select('version');
    assert.equal(editor.model.getValue(), 'v\n');
    assert.equal(strip.hidden, true);
});

test('InputTabs: a workspace\'s samples load into the tabs and come back the same; sample counts show on the strip', (t) => {
    const { tabs, strip, editor, container } = tabsEnv(t);
    const sets = { routes: { samples: [{ name: 'r1', text: R1 }, { name: 'r2', text: R2 }], active: 1 }, version: S.singleSet('v\n') };
    const saved = JSON.parse(JSON.stringify(S.savedFromSets(sets)));
    tabs.setInputs(saved.inputs, 'routes', saved.inputSamples);
    assert.equal(editor.model.getValue(), R2, 'the shown sample is the saved one');
    assert.deepEqual(JSON.parse(JSON.stringify(tabs.sampleSets())), sets);
    assert.equal(tabs.hasSample('routes', 'r1'), true);
    assert.equal(tabs.hasSample('routes', 'nope'), false);
    assert.equal(tabs.sampleCount('routes'), 2);
    assert.equal(tabs.modelOf('routes', 'r1').getValue(), R1);
    tabs.setCounts({ routes: 1 }, { routes: { r1: 2, r2: 1 } });
    const counts = stripTabs(strip).map(c => (c.children[0].children[1] || {}).textContent);
    assert.deepEqual(counts, ['2', '1']);
    // Each count says where its lines are listed (#906).
    assert.deepEqual(stripTabs(strip).map(c => c.children[0].children[1].title), ['2 unmatched lines, listed in Notes', '1 unmatched line, listed in Notes']);
    assert.equal(container.children[0].children[0].children.at(-1).title, '1 unmatched line, listed in Notes');
    tabs.setCounts({ routes: 3 }, {}, { routes: 1 });
    assert.equal(container.children[0].children[0].children.at(-1).title, '3 unmatched lines: 1 listed in Problems (gate 1 fails it), 2 in Notes');
    tabs.setCountsInProblems({ routes: 3 });
    assert.equal(container.children[0].children[0].children.at(-1).title, '3 unmatched lines, listed in Problems (gate 1 fails them)');
    // revealInput's path: another input's sample, shown at once.
    tabs.select('version');
    tabs.selectSample('r1', 'routes');
    assert.equal(tabs.activeName(), 'routes');
    assert.equal(editor.model.getValue(), R1);
    // Duplicate copies every sample; delete asks about them all.
    tabs.duplicate('routes');
    assert.equal(tabs.sampleCount('routes_copy'), 2);
});

test('InputTabs: a library parser\'s samples are one input\'s samples: its command on the input row, the samples on the strip', (t) => {
    const { tabs, container, strip } = tabsEnv(t);
    tabs.setInputs({ a: 'x' });
    const picked = [];
    tabs.onAddSample = () => picked.push('+');
    tabs.showSamples([{ name: 'lab-1', mark: '✓' }, { name: 'lab-2', mark: '○' }], 'lab-1', name => picked.push(name), 'show ip route');
    assert.equal(container.children.length, 1, 'one input, no + for inputs');
    assert.equal(container.children[0].children[0].children[0].textContent, 'show ip route');
    assert.equal(strip.hidden, false);
    assert.deepEqual(stripTabs(strip).map(c => c.children[0].children[0].textContent), ['✓ lab-1', '○ lab-2']);
    stripTabs(strip)[1].children[0].listeners.click();
    strip.children.at(-1).listeners.click(); // + is Add sample, the library's step
    assert.deepEqual(picked, ['lab-2', '+']);
    assert.equal(tabs.activeKey(), I.DEFAULT_INPUT);
    // Back to the scratch pad: the strip follows the scratch input.
    tabs.showScratch();
    assert.equal(strip.hidden, true);
    assert.deepEqual(tabs.names(), ['a']);
});
