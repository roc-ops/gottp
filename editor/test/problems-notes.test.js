// Tests for the Output pane's Problems and Notes tabs (#867): every kind
// problems.js collects goes to one tab by one rule, blocks(p) (it fails a
// gate or blocks Save and approve), never by colour. The rule itself, the
// real engine's gate 1 on a human-made and a model-made template with the
// same allowlist breach, and app.js's renderProblems and status bar (the
// real GottpEditor methods in a vm context, on a minimal fake DOM). Run
// from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const P = require('../js/problems.js');
const { engine } = require('./engine.js');

/** withEngine runs fn with the real engine, or skips the test when gottp.wasm can't load. */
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

// ---------------------------------------------------------------- the rule

test('blocks: each kind problems.js collects goes to one tab', () => {
    const cases = [
        // Problems: they fail a gate or block Save and approve.
        [{ severity: 'error', kind: 'compile' }, true],
        [{ severity: 'error', kind: 'sample' }, true],
        [{ severity: 'error', kind: 'library' }, true], // gate 1 (and gate 2) failures
        [{ severity: 'error', kind: 'yang' }, true],
        [{ severity: 'warning', kind: 'yang' }, true], // a YANG warning fails gate 2
        [{ severity: 'warning', kind: 'diff' }, true], // blocks approval
        [{ severity: 'error', kind: 'generate' }, true],
        // Notes: passed, worth a look.
        [{ severity: 'warning', kind: 'library' }, false], // Gate1Result.Warnings
        [{ severity: 'warning', kind: 'macro' }, false],
        [{ severity: 'info', kind: 'guard' }, false],
        [{ severity: 'info', kind: 'unmatched' }, false],
        [{ severity: 'info', kind: 'library-note' }, false],
    ];
    for (const [p, want] of cases) {
        assert.equal(P.blocks(p), want, `${p.severity} ${p.kind}`);
    }
    // Every kind is named in the rule's table; a kind it doesn't know
    // blocks, so nothing new is ever hidden among the notes.
    assert.deepEqual(Object.keys(P.KIND_BLOCKS).sort(), ['compile', 'diff', 'generate', 'guard', 'library', 'library-note', 'macro', 'sample', 'unmatched', 'yang']);
    assert.equal(P.blocks({ severity: 'info', kind: 'something-new' }), true);
});

test('splitProblems: each problem in one tab, in collectProblems order', () => {
    const vr = { 'ports*': { Errors: [{ Message: 'bad', Line: 1, Input: 'Default_Input' }], Warnings: [{ Message: 'odd', Line: 2, Input: 'Default_Input' }] } };
    const all = P.collectProblems({
        validationResults: vr,
        compileError: null,
        macroMarkers: [{ line: 3, message: 'macro m: not found' }],
        library: { failures: [{ rule: 'unmatched-line', message: 'no template line matches', lines: [4] }], warnings: [{ rule: 'allowlist', message: 'tag <macro> is not on the template allowlist', template_line: 1 }], input: 'edge-1' },
        compare: { failures: [{ differences: [{ path: '/0/ports', kind: 'changed', expected: 1, actual: 2 }] }] },
        guard: { findings: [{ kind: 'ipv4', preview: '203.0.113.x', file: 'p/samples/edge-1.txt', line: 2, column: 1 }], input: 'edge-1' },
        libraryNote: 'no gate 2',
    });
    const { problems, notes } = P.splitProblems(all);
    assert.equal(problems.length + notes.length, all.length);
    assert.deepEqual(problems.map(p => `${p.severity} ${p.kind}`), ['error yang', 'error library', 'warning yang', 'warning diff']);
    assert.deepEqual(notes.map(p => `${p.severity} ${p.kind}`), ['warning macro', 'warning library', 'info library-note', 'info guard']);
    // The rows are the very objects collectProblems made: nothing else changes.
    assert.ok(problems.every(p => all.includes(p)) && notes.every(p => all.includes(p)));
    assert.deepEqual(P.splitProblems(null), { problems: [], notes: [] });
});

// ------------------------------------------------- the engine's gate 1 (#867)

const D = 'example-os/1-2-3-a/show-interfaces-brief';
const enc = s => new TextEncoder().encode(s);
// replace() is not on the template allowlist: a breach, the same template either way.
const BREACH = '<group name="interfaces*">\n{{ name | re("Gi\\\\S+") }} {{ ip | IP }} {{ status | replace("up", "UP") }}\n</group>\n';
const SAMPLE = 'Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.2 down\n';

function parserFiles(provenance) {
    return {
        'library.yaml': enc('format_version: 1\nid: 0b7d3c1e-5a2f-4e8d-9c6b-3f1a2e4d5c6b\nname: example-parsers\n'),
        'example-os/platform.yaml': enc('platform: Example OS\n'),
        [`${D}/manifest.yaml`]: enc(`format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show interfaces brief\ncommand_stem: show-interfaces-brief\nprovenance:\n${provenance}samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n`),
        [`${D}/template.ttp`]: enc(BREACH),
        [`${D}/samples/edge-1.txt`]: enc(SAMPLE),
    };
}

/** The Problems rows of one engine parse, as library mode hands them over (runVerdict, setMarkers). */
async function libraryRows(bridge, provenance) {
    const res = await bridge.engineParse(parserFiles(provenance), D, 'edge-1', enc(SAMPLE), false);
    assert.equal(res.error, '', JSON.stringify(res.problems));
    const r = res.result;
    const failures = r.failures.concat(r.sample.gate1.failures, r.sample.gate2 ? r.sample.gate2.failures : []);
    return { r, ...P.splitProblems(P.collectProblems({ library: { failures, warnings: r.warnings, input: 'edge-1' } })) };
}

test('a human-made or human-edited template\'s allowlist breach is a note; the same template made by a model, a problem', withEngine(async (t, bridge) => {
    const human = await libraryRows(bridge, '  generator: human\n');
    assert.equal(human.r.passed, true, JSON.stringify(human.r.failures));
    assert.equal(human.problems.length, 0, JSON.stringify(human.problems));
    assert.equal(human.notes.length, 1, JSON.stringify(human.notes));
    assert.match(human.notes[0].message, /^allowlist: .*not on the template allowlist/);

    const version = `  allowlist_version: ${human.r.allowlist_version}\n`;
    const edited = await libraryRows(bridge, `  generator: model\n  model_id: example-model\n  human_edited: true\n${version}`);
    assert.equal(edited.r.passed, true, JSON.stringify(edited.r.failures));
    assert.deepEqual([edited.problems.length, edited.notes.length], [0, 1], JSON.stringify(edited));

    const model = await libraryRows(bridge, `  generator: model\n  model_id: example-model\n${version}`);
    assert.equal(model.notes.length, 0, JSON.stringify(model.notes));
    assert.equal(model.problems.length, 1, JSON.stringify(model.problems));
    assert.match(model.problems[0].message, /^allowlist: .*not on the template allowlist/);
    // The same row either way, but for its severity: only where it's listed changes.
    assert.equal(model.problems[0].templateLine, human.notes[0].templateLine);
}));

// ------------------------------------------------------- the editor's tabs

/** A fake element: text, hidden, classes, children and listeners. */
class FakeNode {
    constructor(tag) {
        this.tagName = String(tag).toUpperCase();
        this.children = [];
        this.listeners = {};
        this.dataset = {};
        this.attrs = {};
        this.className = '';
        this.textContent = '';
        this.hidden = false;
        this.title = '';
        const classes = new Set();
        this.classes = classes;
        this.classList = {
            toggle: (c, on) => (on === undefined ? !classes.has(c) : on) ? classes.add(c) : classes.delete(c),
            add: c => classes.add(c),
            remove: c => classes.delete(c),
            contains: c => classes.has(c),
        };
    }
    setAttribute(k, v) { this.attrs[k] = v; }
    addEventListener(type, fn) { this.listeners[type] = fn; }
    append(...kids) { this.children.push(...kids); }
    replaceChildren(...kids) { this.children = kids; }
}

const IDS = ['status-verdict', 'status-problems', 'status-inputs', 'problems-badge', 'notes-badge', 'problems-empty', 'notes-empty', 'problems-list', 'notes-list', 'problems-unmatched', 'problems-hint', 'notes-hint'];

function setup() {
    const ids = {};
    for (const id of IDS) {
        ids[id] = new FakeNode('div');
    }
    const ctx = {
        console,
        document: {
            readyState: 'loading', // app.js waits for DOMContentLoaded: no GottpEditor of its own
            addEventListener: () => {},
            createElement: tag => new FakeNode(tag),
            getElementById: id => ids[id] || null,
        },
        EditorProblems: P,
    };
    ctx.window = ctx;
    vm.createContext(ctx);
    vm.runInContext(`${fs.readFileSync(path.join(__dirname, '..', 'js', 'app.js'), 'utf8')}\nwindow.GottpEditor = GottpEditor;`, ctx, { filename: 'app.js' });
    const app = Object.create(ctx.GottpEditor.prototype);
    const selected = [];
    Object.assign(app, {
        state: { inputs: {}, template: '', sourceMapsEnabled: true },
        problemSources: {},
        problems: [],
        renderOutputMarkers: () => {},
        expandPane: () => {},
        outputTabs: { select: tab => selected.push(tab) },
    });
    return { app, ids, selected };
}

const BREACH_WARNING = { rule: 'allowlist', message: 'tag <macro> is not on the template allowlist (template allowlist version 5)', template_line: 2 };

test('a human-edited template\'s allowlist breach: 0 problems and 1 note, with a neutral badge', () => {
    const { app, ids, selected } = setup();
    app.setLibraryProblems([], [BREACH_WARNING], 'edge-1');
    assert.equal(ids['problems-badge'].hidden, true, 'no Problems count');
    assert.equal(ids['problems-empty'].hidden, false, '"No problems." shows');
    assert.equal(ids['problems-list'].children.length, 0);
    assert.equal(ids['notes-badge'].hidden, false);
    assert.equal(ids['notes-badge'].textContent, '1');
    assert.ok(!ids['notes-badge'].classes.has('badge-error') && !ids['notes-badge'].classes.has('badge-warning'), 'the Notes badge is not alarm-coloured');
    assert.equal(ids['notes-empty'].hidden, true);
    assert.equal(ids['notes-list'].children.length, 1);
    assert.equal(ids['status-problems'].textContent, 'No problems, 1 note');
    assert.ok(!/status-(error|warning)/.test(ids['status-problems'].className), ids['status-problems'].className);
    // The status bar opens the tab with something in it.
    app.showProblems();
    assert.deepEqual(selected, ['notes']);
    // The row is the same row as before: its message, severity and place.
    const row = ids['notes-list'].children[0].children.find(c => c.className === 'problem-row');
    assert.equal(row.dataset.severity, 'warning');
    assert.equal(app.problems.length, 1, 'markers and jumps still see every row');
});

test('the same breach made by a model: 1 problem, 0 notes', () => {
    const { app, ids, selected } = setup();
    app.setLibraryProblems([BREACH_WARNING], [], 'edge-1');
    assert.equal(ids['problems-badge'].hidden, false);
    assert.equal(ids['problems-badge'].textContent, '1');
    assert.ok(ids['problems-badge'].classes.has('badge-error'));
    assert.equal(ids['problems-list'].children.length, 1);
    assert.equal(ids['notes-badge'].hidden, true);
    assert.equal(ids['notes-empty'].hidden, false);
    assert.equal(ids['notes-list'].children.length, 0);
    assert.equal(ids['status-problems'].textContent, '● 1 problem');
    assert.match(ids['status-problems'].className, /status-error/);
    app.showProblems();
    assert.deepEqual(selected, ['problems']);
});

test('the unmatched-lines count goes with its rows, in Notes; a blocking YANG warning stays a problem', () => {
    const { app, ids } = setup();
    app.problemSources = {
        inputs: { Default_Input: 'a\nb\n' },
        sourceMap: { Inputs: { Default_Input: { Lines: [{ LineNumber: 0, Matched: false, Matches: [] }, { LineNumber: 1, Matched: false, Matches: [] }] } } },
        validationResults: { 'g': { Errors: [], Warnings: [{ Message: 'odd value' }] } },
    };
    app.renderProblems();
    assert.equal(ids['problems-badge'].textContent, '1');
    assert.ok(!ids['problems-badge'].classes.has('badge-error'), 'warnings only: amber, as before');
    assert.equal(ids['notes-badge'].textContent, '2');
    assert.equal(ids['problems-unmatched'].textContent, '2 unmatched lines');
    assert.equal(ids['status-problems'].textContent, '● 1 problem, 2 notes');
    assert.match(ids['status-problems'].className, /status-warning/);
});

test('the status bar\'s tooltips name the tab its click opens', () => {
    const { app, ids, selected } = setup();
    app.libraryVerdict = { kind: 'pass', text: 'Gate 1 and gate 2 pass on edge-1, 1 note' };
    app.setLibraryProblems([], [BREACH_WARNING], 'edge-1');
    assert.equal(ids['status-verdict'].title, 'Gate 1 and gate 2 pass on edge-1, 1 note: show the notes');
    assert.equal(ids['status-problems'].title, 'Show the notes');
    ids['status-verdict'].hidden = false;
    app.showProblems();
    assert.deepEqual(selected, ['notes']);
    // A problem too: both open Problems, and say so.
    app.libraryVerdict = { kind: 'fail', text: 'Fails on edge-1' };
    app.setLibraryProblems([BREACH_WARNING], [BREACH_WARNING], 'edge-1');
    assert.equal(ids['status-verdict'].title, 'Fails on edge-1: show the problems');
    assert.equal(ids['status-problems'].title, 'Show the problems');
    // Nothing at all: Problems, as before.
    app.setLibraryProblems([], [], null);
    assert.equal(ids['status-problems'].title, 'Show the problems');
});

test('source maps off: both tabs say their rows have no input locations', () => {
    const { app, ids } = setup();
    app.state.sourceMapsEnabled = false;
    app.setLibraryProblems([], [BREACH_WARNING], 'edge-1');
    assert.equal(ids['problems-hint'].hidden, false);
    assert.equal(ids['notes-hint'].hidden, false);
    app.state.sourceMapsEnabled = true;
    app.renderProblems();
    assert.equal(ids['problems-hint'].hidden, true);
    assert.equal(ids['notes-hint'].hidden, true);
});

// ------------------------------------- an unmatched line, shown once (#886)

const UNMATCHED_FAIL = 'no template line matches this sample line and no void group ignores it';
/** unmatchedMap is a source map of one input whose lines (0-based) in un have no match and the rest one. */
function unmatchedMap(n, un) {
    const Lines = [];
    for (let i = 0; i < n; i++) {
        Lines.push(un.includes(i) ? { LineNumber: i, Matched: false, Matches: [] } : { LineNumber: i, Matched: true, Matches: [{ StartCol: 0, EndCol: 1, ResultPath: 'g' }] });
    }
    return { Lines };
}
const rowsOf = (all, kind) => all.filter(p => p.kind === kind).map(p => `${p.input} ${p.line}`);

test('a single-command parser: the line gate 1 fails is a problem only; a line it doesn\'t fail stays a note (#886)', () => {
    const all = P.collectProblems({
        inputs: { Default_Input: 'a\nb\nc\n' },
        sourceMap: { Inputs: { Default_Input: unmatchedMap(3, [1, 2]) } },
        // Gate 1 fails line 2 only (its sample is the shown text; line 3
        // it didn't see, e.g. a verdict not yet run on the newest edit).
        library: { failures: [{ rule: 'unmatched-line', message: UNMATCHED_FAIL, lines: [2] }], warnings: [], input: 'edge-1' },
    });
    const tabs = P.splitProblems(all);
    assert.deepEqual(tabs.problems.map(p => `${p.kind} ${p.message} ${p.line}`), [`library unmatched-line: ${UNMATCHED_FAIL} 2`]);
    assert.deepEqual(rowsOf(tabs.notes, 'unmatched'), ['Default_Input 3']);
});

test('a multi-input parser: only the capture gate 1 failed on loses its note (#886)', () => {
    const all = P.collectProblems({
        inputs: { arp: 'x\ny\n', intf: 'x\ny\n' },
        sourceMap: { Inputs: { arp: unmatchedMap(2, [0]), intf: unmatchedMap(2, [0, 1]) } },
        library: { failures: [{ rule: 'unmatched-line', message: UNMATCHED_FAIL, input: 'intf', lines: [1] }], warnings: [], input: 'set-1' },
    });
    assert.deepEqual(rowsOf(all, 'library'), ['intf 1']);
    assert.deepEqual(rowsOf(all, 'unmatched'), ['arp 1', 'intf 2']);
});

test('an unmatched line stays a note with no library, with another gate 1 rule on it, or with a warning on it (#886)', () => {
    const base = { inputs: { Default_Input: 'a\nb\n' }, sourceMap: { Inputs: { Default_Input: unmatchedMap(2, [0, 1]) } } };
    assert.deepEqual(rowsOf(P.collectProblems(base), 'unmatched'), ['Default_Input 1', 'Default_Input 2'], 'no library: as before');
    const other = P.collectProblems(Object.assign({}, base, { library: { failures: [{ rule: 'catch-all', message: 'c', lines: [1] }], warnings: [], input: 'edge-1' } }));
    assert.deepEqual(rowsOf(other, 'unmatched'), ['Default_Input 1', 'Default_Input 2'], 'another rule on line 1 is another finding');
    const warned = P.collectProblems(Object.assign({}, base, { library: { failures: [], warnings: [{ rule: 'unmatched-line', message: UNMATCHED_FAIL, lines: [1] }], input: 'edge-1' } }));
    assert.deepEqual(rowsOf(warned, 'unmatched'), ['Default_Input 1', 'Default_Input 2'], 'only a gate 1 failure (a problem) takes the row');
});

test('a gate 1 failure with no input, beside several inputs, can\'t say whose line it is: both rows stay (#886)', () => {
    const all = P.collectProblems({
        inputs: { a: 'x\n', b: 'x\n' },
        sourceMap: { Inputs: { a: unmatchedMap(1, [0]), b: unmatchedMap(1, [0]) } },
        library: { failures: [{ rule: 'unmatched-line', message: UNMATCHED_FAIL, lines: [1] }], warnings: [], input: 'edge-1' },
    });
    assert.deepEqual(rowsOf(all, 'unmatched'), ['a 1', 'b 1']);
    assert.equal(rowsOf(all, 'library').length, 1);
});

test('another sample\'s unmatched line (#585) is not the shown sample\'s gate 1 failure: it stays a note (#886)', () => {
    const all = P.collectProblems({
        inputs: { Default_Input: 'a\n' },
        sourceMap: { Inputs: { Default_Input: unmatchedMap(1, [0]) } },
        library: { failures: [{ rule: 'unmatched-line', message: UNMATCHED_FAIL, lines: [1] }], warnings: [], input: 'edge-1' },
        sampleRuns: [{ input: 'Default_Input', sample: 'edge-2', inputs: { Default_Input: 'a\n' }, sourceMap: { Inputs: { Default_Input: unmatchedMap(1, [0]) } } }],
    });
    assert.deepEqual(all.filter(p => p.kind === 'unmatched').map(p => `${p.sample} ${p.line}`), ['edge-2 1']);
});

test('with a library open, the unmatched line gate 1 fails counts once: 1 problem, no note (#886)', () => {
    const { app, ids } = setup();
    app.problemSources = {
        inputs: { Default_Input: 'a\nb\n' },
        sourceMap: { Inputs: { Default_Input: unmatchedMap(2, [1]) } },
    };
    app.setLibraryProblems([{ rule: 'unmatched-line', message: UNMATCHED_FAIL, lines: [2] }], [], 'edge-1');
    assert.equal(ids['problems-badge'].textContent, '1');
    assert.equal(ids['notes-badge'].hidden, true);
    assert.equal(ids['problems-unmatched'].hidden, true, 'no "1 unmatched line" in Notes');
    assert.equal(ids['notes-list'].children.length, 0);
    assert.equal(ids['status-problems'].textContent, '● 1 problem');
});

// ------------------------- a single-command parser's input name (#905)

test('a single-command parser: the editor\'s own rows on its input name the shown sample, as the library rows do (#905)', () => {
    const all = P.collectProblems({
        inputs: { Default_Input: 'a\nb\nc\n' },
        sourceMap: { Inputs: { Default_Input: unmatchedMap(3, [1, 2]) } },
        library: { failures: [{ rule: 'unmatched-line', message: UNMATCHED_FAIL, lines: [2] }], warnings: [], input: 'core-1' },
        guard: { findings: [{ kind: 'ipv4', preview: '203.0.113.x', file: 'p/samples/core-1.txt', line: 1, column: 1 }], input: 'core-1' },
        inputLabels: { Default_Input: 'core-1' },
    });
    assert.deepEqual(all.map(p => P.problemLocation(p)), ['core-1 2', 'core-1 1:1', 'core-1 3']);
    // What a row is on doesn't change: its jump still goes to the editor's input.
    const note = all.find(p => p.kind === 'unmatched');
    assert.equal(note.input, 'Default_Input');
    assert.equal(note.inputLabel, 'core-1');
});

test('no input labels (a scratch pad, a multi-input parser): the location is the input\'s name, as before (#905)', () => {
    const base = { inputs: { Default_Input: 'a\n' }, sourceMap: { Inputs: { Default_Input: unmatchedMap(1, [0]) } } };
    assert.deepEqual(P.collectProblems(base).map(p => P.problemLocation(p)), ['Default_Input 1']);
    const other = P.collectProblems(Object.assign({}, base, { inputLabels: { arp: 'set-1' } }));
    assert.deepEqual(other.map(p => P.problemLocation(p)), ['Default_Input 1'], 'a label for another input changes nothing');
    // A row that names its sample (#585) keeps input/sample.
    assert.equal(P.problemLocation({ input: 'routes', sample: 'r2', line: 4 }), 'routes/r2 4');
});

// ---------------------------- what an input tab's count counts (#906)

test('unmatchedSplit: each input\'s unmatched lines, and how many of them gate 1 lists in Problems (#906)', () => {
    const src = {
        inputs: { arp: 'x\ny\n', intf: 'x\ny\n' },
        sourceMap: { Inputs: { arp: unmatchedMap(2, [0]), intf: unmatchedMap(2, [0, 1]) } },
        library: { failures: [{ rule: 'unmatched-line', message: UNMATCHED_FAIL, input: 'intf', lines: [1, 2] }], warnings: [], input: 'set-1' },
    };
    assert.deepEqual(JSON.parse(JSON.stringify(P.unmatchedSplit(src))), { arp: { lines: 1, inProblems: 0 }, intf: { lines: 2, inProblems: 2 } });
    assert.deepEqual(JSON.parse(JSON.stringify(P.unmatchedSplit({}))), {});
});

test('unmatchedTitle says where the counted lines are listed (#906)', () => {
    assert.equal(P.unmatchedTitle(1, 0), '1 unmatched line, listed in Notes');
    assert.equal(P.unmatchedTitle(2, 0), '2 unmatched lines, listed in Notes');
    assert.equal(P.unmatchedTitle(1, 1), '1 unmatched line, listed in Problems (gate 1 fails it)');
    assert.equal(P.unmatchedTitle(3, 3), '3 unmatched lines, listed in Problems (gate 1 fails them)');
    assert.equal(P.unmatchedTitle(3, 1), '3 unmatched lines: 1 listed in Problems (gate 1 fails it), 2 in Notes');
    assert.equal(P.unmatchedTitle(4, 2), '4 unmatched lines: 2 listed in Problems (gate 1 fails them), 2 in Notes');
});

test('the Notes footer says how many more unmatched lines Problems lists; with none in Notes it stays hidden (#906)', () => {
    const { app, ids } = setup();
    app.problemSources = {
        inputs: { Default_Input: 'a\nb\nc\n' },
        sourceMap: { Inputs: { Default_Input: unmatchedMap(3, [1, 2]) } },
    };
    app.setLibraryProblems([{ rule: 'unmatched-line', message: UNMATCHED_FAIL, lines: [2] }], [], 'edge-1');
    assert.equal(ids['problems-unmatched'].hidden, false);
    assert.equal(ids['problems-unmatched'].textContent, '1 unmatched line (1 more in Problems: gate 1 fails it)');
    app.setLibraryProblems([{ rule: 'unmatched-line', message: UNMATCHED_FAIL, lines: [2, 3] }], [], 'edge-1');
    assert.equal(ids['problems-unmatched'].hidden, true);
    app.setLibraryProblems([], [], null);
    assert.equal(ids['problems-unmatched'].textContent, '2 unmatched lines');
});

test('problemInputLabels: only a single-command library parser\'s one input is named by its shown sample (#905)', () => {
    const { app } = setup();
    const tabs = (sample, capture, name) => ({ isSampleMode: () => sample, isCaptureMode: () => capture, activeName: () => name });
    app.inputTabs = tabs(true, false, 'core-1');
    assert.deepEqual(JSON.parse(JSON.stringify(app.problemInputLabels({ Default_Input: 'a\n' }))), { Default_Input: 'core-1' });
    assert.equal(app.problemInputLabels({ a: '', b: '' }), null);
    app.inputTabs = tabs(true, true, 'arp');
    assert.equal(app.problemInputLabels({ arp: '' }), null, 'a capture\'s tab is its input');
    app.inputTabs = tabs(false, false, 'Default_Input');
    assert.equal(app.problemInputLabels({ Default_Input: '' }), null, 'the scratch pad');
});

test('a capture tab\'s count: every unmatched line, with how many Problems lists as gate 1 failures (#906)', () => {
    const { app } = setup();
    const got = [];
    Object.assign(app, {
        clearInputDecorations: () => {},
        buildInputNavigation: () => {},
        inputTabs: { isSampleMode: () => true, isCaptureMode: () => true, modelOf: () => null, setCounts: (...a) => got.push(JSON.parse(JSON.stringify(a))) },
    });
    app.problemSources = {
        inputs: { arp: 'x\ny\n', intf: 'x\ny\n' },
        library: { failures: [{ rule: 'unmatched-line', message: UNMATCHED_FAIL, input: 'intf', lines: [1] }], warnings: [], input: 'set-1' },
    };
    app.visualizeSourceMap({ Inputs: { arp: unmatchedMap(2, [0]), intf: unmatchedMap(2, [0, 1]) } });
    assert.deepEqual(got, [[{ arp: 1, intf: 2 }, {}, { arp: 0, intf: 1 }]]);
});

test('a library verdict after the parse updates the capture tabs\' tooltips (#906)', () => {
    const { app } = setup();
    const got = [];
    app.inputTabs = { captures: [{ name: 'arp' }, { name: 'intf' }], isSampleMode: () => true, isCaptureMode: () => true, setCountsInProblems: m => got.push(JSON.parse(JSON.stringify(m))) };
    app.problemSources = {
        inputs: { arp: 'x\ny\n', intf: 'x\ny\n' },
        sourceMap: { Inputs: { arp: unmatchedMap(2, [0]), intf: unmatchedMap(2, [0, 1]) } },
    };
    app.setLibraryProblems([{ rule: 'unmatched-line', message: UNMATCHED_FAIL, input: 'intf', lines: [1, 2] }], [], 'set-1');
    assert.deepEqual(got, [{ arp: 0, intf: 2 }]);
});
