// Tests for the library verdict's schema note (#494). The verdict checks
// the parser as edited, a schema Infer schema bound (kept in the parser's
// draft) included, for single-command and multi-input parsers alike
// (#536): the note says only that the template binds yang= paths with no
// schema at all. The real library-mode.js (LibraryMode's schemaNote,
// showVerdict, setDraftSchema and schemaBindingChanged) and app.js
// (GottpEditor's setLibraryVerdict, updateStatusBar, renderProblems and
// jumpToProblem) run in a vm context on a minimal fake DOM, with a fake app:
// the Library panel's note, the status bar's mark and tooltip, the Notes
// info row and its click, a bind or unbind that runs the verdict once, and
// a parser switch that doesn't run it again. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const JS = path.join(__dirname, '..', 'js');
const P = 'example-os/1-2-3-a/show-interfaces-brief';
const OTHER = 'example-os/1-2-3-a/show-arp';
const SAVED = 'module saved { namespace "urn:example:saved"; prefix s; }\n';
const BOUND = { module: 'inferred', schema: 'module inferred { namespace "urn:example:inferred"; prefix i; }\n' };
const PLAIN = '<group name="ports*">\n{{ name }} {{ state }}\n</group>\n';
const BINDS = '<group name="ports*" yang="/inferred:ports/port">\n{{ name }} {{ state }}\n</group>\n';

// ------------------------------------------------------------ fake DOM

class FakeNode {
    constructor(tag) {
        this.tagName = String(tag).toUpperCase();
        this.children = [];
        this.parent = null;
        this.attrs = {};
        this.listeners = {};
        this.dataset = {};
        this.className = '';
        this.textContent = '';
        this.hidden = false;
        this.title = '';
        this.classList = { toggle: () => {}, add: () => {}, remove: () => {} };
    }
    setAttribute(k, v) {
        this.attrs[k] = v;
    }
    addEventListener(type, fn) {
        this.listeners[type] = fn;
    }
    adopt(kids) {
        for (const k of kids) {
            if (k instanceof FakeNode) {
                if (k.parent) k.remove();
                k.parent = this;
            }
        }
        return kids;
    }
    append(...kids) {
        this.children.push(...this.adopt(kids));
    }
    prepend(...kids) {
        this.children.unshift(...this.adopt(kids));
    }
    replaceChildren(...kids) {
        for (const c of this.children) if (c instanceof FakeNode) c.parent = null;
        this.children = this.adopt(kids);
    }
    remove() {
        if (this.parent) {
            this.parent.children = this.parent.children.filter(c => c !== this);
            this.parent = null;
        }
    }
    /** find is every node under this one (itself included) that pred accepts. */
    find(pred) {
        const out = pred(this) ? [this] : [];
        for (const c of this.children) if (c instanceof FakeNode) out.push(...c.find(pred));
        return out;
    }
}

// ------------------------------------------------------------ the scripts

/**
 * load runs app.js and library-mode.js in one vm context, as the page
 * would, and returns the context with the fake page's status bar and
 * Problems list.
 */
function load() {
    const ids = {};
    for (const id of ['status-verdict', 'status-problems', 'status-inputs', 'problems-list', 'problems-badge', 'problems-empty', 'notes-list', 'notes-badge', 'notes-empty']) {
        ids[id] = new FakeNode('div');
    }
    const ctx = {
        console,
        TextEncoder,
        TextDecoder,
        setTimeout,
        clearTimeout,
        document: {
            readyState: 'loading', // app.js waits for DOMContentLoaded: no GottpEditor of its own
            addEventListener: () => {},
            createElement: tag => new FakeNode(tag),
            createTextNode: text => text,
            getElementById: id => ids[id] || null,
        },
        // A bind or unbind must never run the engine (#496).
        wasmBridge: new Proxy({}, { get: (_, k) => () => assert.fail(`the engine ran: ${String(k)}`) }),
        LibraryStore: {},
        LibraryDialogs: require('../js/library-dialogs.js'),
        LibraryTree: require('../js/library-tree.js'),
        EditorProblems: require('../js/problems.js'),
        EditorGenerate: require('../js/generate-panel.js'),
    };
    ctx.window = ctx;
    vm.createContext(ctx);
    vm.runInContext(fs.readFileSync(path.join(JS, 'library-mode.js'), 'utf8'), ctx, { filename: 'library-mode.js' });
    vm.runInContext(`${fs.readFileSync(path.join(JS, 'app.js'), 'utf8')}\nwindow.GottpEditor = GottpEditor;`, ctx, { filename: 'app.js' });
    return { ctx, ids };
}

/**
 * setup is a fake app (GottpEditor's own methods on a bare object) and a
 * library mode with the single-command parser P open, whose saved
 * schema.yang is SAVED when saved is true, and whose saved template is
 * template. bind(path, bound) is the Generate panel's bind (bound null:
 * unbind) through library mode's draft.
 */
function setup({ saved = true, template = BINDS } = {}) {
    const { ctx, ids } = load();
    const opened = [];
    const app = Object.create(ctx.GottpEditor.prototype);
    Object.assign(app, {
        state: { inputs: {}, template: '', sourceMapsEnabled: true },
        problemSources: {},
        problems: [],
        renderOutputMarkers: () => {},
        shell: { openPanel: id => opened.push(id) },
    });
    const lib = Object.create(ctx.LibraryMode.prototype);
    const entry = { parser: { path: P }, template: `${P}/template.ttp`, schema: saved ? `${P}/schema.yang` : null };
    const files = [[`${P}/template.ttp`, new TextEncoder().encode(template)]];
    if (saved) files.push([`${P}/schema.yang`, new TextEncoder().encode(SAVED)]);
    Object.assign(lib, {
        app,
        session: {},
        current: entry,
        drafts: new Map(),
        files: new Map(files),
        ui: { verdict: new FakeNode('div') },
        shownVerdict: null,
        schemaNoteEl: null,
        runs: 0,
    });
    lib.runVerdict = () => {
        lib.runs++;
    };
    lib.updateTreeMarks = () => {};
    app.library = lib;
    // The Generate panel's bind or unbind: kept in the draft, then the note.
    const bind = (path, bound) => {
        lib.setDraftSchema(path, bound);
        lib.schemaBindingChanged();
    };
    // What runVerdict shows once the engine has answered.
    lib.ui.verdict.replaceChildren(new FakeNode('div'));
    return { app, lib, entry, ids, opened, bind };
}

const notes = lib => lib.ui.verdict.find(n => n.className.includes('lib-schema-note'));
const noteRows = app => app.problems.filter(p => p.kind === 'library-note');

// ------------------------------------------------------------ tests

test('schemaNote: none while the parser has a schema (saved or bound) or binds no yang= paths; otherwise no gate 2 runs (#536)', () => {
    const { lib, entry, bind } = setup();
    assert.equal(lib.schemaNote(entry), null, 'a saved schema.yang');
    bind(P, BOUND);
    assert.equal(lib.schemaNote(entry), null, 'a bound schema, checked by the verdict as an edit: nothing to note');

    const plain = setup({ saved: false, template: PLAIN });
    assert.equal(plain.lib.schemaNote(plain.entry), null, 'no yang= bindings: nothing to check');

    const none = setup({ saved: false });
    const m = none.lib.schemaNote(none.entry);
    assert.equal(m.short, 'no schema.yang');
    assert.match(m.text, /binds yang= paths, but the parser has no schema\.yang and no schema is bound, so its verdict runs no gate 2/);
    none.bind(P, BOUND);
    assert.equal(none.lib.schemaNote(none.entry), null, 'bound');
    none.bind(OTHER, BOUND);
    none.bind(P, null);
    assert.ok(none.lib.schemaNote(none.entry), 'unbound; a schema bound for another parser is not this one\'s');
});

test('setLibraryVerdict with no note: no mark, no tooltip line, no Problems row', () => {
    const { app, ids } = setup();
    app.setLibraryVerdict({ kind: 'pass', text: 'Gate 1 and gate 2 pass on edge-1' });
    const v = ids['status-verdict'];
    assert.equal(v.hidden, false);
    assert.equal(v.textContent, '● Gate 1 and gate 2 pass on edge-1');
    assert.equal(v.title, 'Gate 1 and gate 2 pass on edge-1: show the problems');
    assert.deepEqual(noteRows(app), []);
});

test('setLibraryVerdict with a note: the status bar mark and tooltip, and an info row that opens the Generate panel', () => {
    const { app, ids, opened } = setup();
    const note = { short: 'no schema.yang', text: 'The template binds yang= paths, but the parser has no schema.yang.' };
    app.setLibraryVerdict({ kind: 'fail', text: 'Fails on edge-1', note });
    const v = ids['status-verdict'];
    assert.equal(v.textContent, '● Fails on edge-1 (no schema.yang)');
    // Its only row is the note, so the click opens Notes (#867).
    assert.equal(v.title, 'Fails on edge-1: show the notes\nThe template binds yang= paths, but the parser has no schema.yang.');
    const rows = noteRows(app);
    assert.equal(rows.length, 1);
    assert.equal(rows[0].severity, 'info');
    assert.equal(rows[0].message, note.text);
    // The row in the Notes list (it blocks nothing, #867): clicking it opens the Generate panel.
    assert.equal(ids['problems-list'].children.length, 0);
    const list = ids['notes-list'];
    const buttons = list.find(n => n.className === 'problem-row' && n.find(m => m.textContent === note.text).length > 0);
    assert.equal(buttons.length, 1);
    buttons[0].listeners.click();
    assert.deepEqual(opened, ['generate']);
    // The verdict without its note takes the mark and the row away.
    app.setLibraryVerdict({ kind: 'fail', text: 'Fails on edge-1' });
    assert.equal(v.textContent, '● Fails on edge-1');
    assert.deepEqual(noteRows(app), []);
});

test('showVerdict puts the note in the Library panel and on the status bar', () => {
    const { app, lib, entry, ids } = setup({ saved: false });
    lib.showVerdict(entry, 'pass', 'Gate 1 passes on edge-1');
    assert.equal(notes(lib).length, 1);
    assert.equal(lib.ui.verdict.children[0], notes(lib)[0], 'above the failures');
    assert.match(notes(lib)[0].textContent, /no schema\.yang and no schema is bound/);
    assert.equal(ids['status-verdict'].textContent, '● Gate 1 passes on edge-1 (no schema.yang)');
    assert.equal(noteRows(app).length, 1);
    assert.equal(lib.runs, 0);
});

test('a bind or unbind runs the verdict once, as the parser\'s edit, and re-notes it (#496, #536)', () => {
    const { app, lib, entry, ids, bind } = setup({ saved: false });
    lib.showVerdict(entry, 'pass', 'Gate 1 passes on edge-1');
    assert.equal(notes(lib).length, 1);
    // Bind: the verdict runs once (it checks the bound schema), and the note goes.
    bind(P, BOUND);
    assert.equal(lib.runs, 1, 'the verdict ran once');
    assert.equal(notes(lib).length, 0);
    assert.equal(ids['status-verdict'].textContent, '● Gate 1 passes on edge-1');
    assert.deepEqual(noteRows(app), []);
    // Unbind: once more, and the note is back, once.
    bind(P, null);
    assert.equal(lib.runs, 2);
    assert.equal(notes(lib).length, 1);
    lib.schemaBindingChanged();
    assert.equal(notes(lib).length, 1, 're-noting replaces the note rather than adding one');
    assert.equal(noteRows(app).length, 1);
    // A bind for a parser that isn't open runs nothing.
    bind(OTHER, BOUND);
    assert.equal(lib.runs, 2);
});

test('a parser switch re-notes without running the verdict again: the old verdict stays until the new one shows (#496)', () => {
    const { app, lib, entry, ids } = setup({ saved: false });
    lib.showVerdict(entry, 'pass', 'Gate 1 passes on edge-1');
    assert.equal(notes(lib).length, 1);
    // Library mode opens another parser; its verdict hasn't come back yet
    // when the Generate panel sees the switch and says so.
    lib.current = { parser: { path: OTHER }, template: `${OTHER}/template.ttp`, schema: null };
    lib.schemaBindingChanged();
    assert.equal(lib.runs, 0, 'no second run');
    assert.equal(ids['status-verdict'].textContent, '● Gate 1 passes on edge-1 (no schema.yang)', 'the old verdict is left until the new one shows');
    // The new parser's verdict, run once by the switch, shows with no note.
    lib.ui.verdict.replaceChildren(new FakeNode('div'));
    lib.showVerdict(lib.current, 'pass', 'Gate 1 passes on arp-1');
    assert.equal(notes(lib).length, 0);
    assert.equal(ids['status-verdict'].textContent, '● Gate 1 passes on arp-1');
    assert.deepEqual(noteRows(app), []);
    assert.equal(lib.runs, 0);
});

test('with no verdict shown (closed, or an engine error), a re-note does nothing', () => {
    const { app, lib } = setup({ saved: false });
    lib.schemaBindingChanged();
    assert.equal(lib.runs, 0);
    assert.equal(notes(lib).length, 0);
    assert.equal(app.libraryVerdict, undefined);
});

test('verdictHead: a pass with gate 1 warnings says how many notes it has (#867); other verdicts are as before', () => {
    const { lib } = setup();
    const parse = { sample: { sample: 'edge-1' } };
    const w = [{ rule: 'allowlist', message: 'm' }, { rule: 'allowlist', message: 'n' }];
    assert.equal(lib.verdictHead('pass', true, parse, w), 'Gate 1 and gate 2 pass on edge-1, 2 notes');
    assert.equal(lib.verdictHead('pass', false, undefined, w.slice(1)), 'Gate 1 passes (no schema.yang, so no gate 2), 1 note');
    assert.equal(lib.verdictHead('pass', true, parse, []), 'Gate 1 and gate 2 pass on edge-1');
    assert.equal(lib.verdictHead('pass', true, parse), 'Gate 1 and gate 2 pass on edge-1');
    assert.equal(lib.verdictHead('fail', true, parse, w), 'Fails on edge-1');
    assert.equal(lib.verdictHead('unapproved', true, undefined, w), 'Unapproved samples');
});

// ------------------------------------------------- the panel's Notes (#885)

const items = (node, cls) => node.find(n => n.className.split(' ').includes(cls));
/** textOf is a node's text: its own and its children's, in order (text nodes are strings here). */
const textOf = n => (typeof n === 'string' ? n : n.textContent + n.children.map(textOf).join(''));

test('renderFailures: a passing parser\'s gate 1 warnings are notes, not WARN rows (#885)', () => {
    const { lib } = setup();
    const parse = { sample: { sample: 'edge-1' } };
    const w = [{ rule: 'allowlist', message: 'macro is outside the allowlist', template_line: 3 }];
    const box = lib.renderFailures([], w, 'pass', true, parse);
    // The verdict as before: it passed, with 1 note.
    assert.equal(items(box, 'lib-verdict')[0].textContent, 'Gate 1 and gate 2 pass on edge-1, 1 note');
    // No WARN row, and no row in the failures list.
    assert.equal(items(box, 'lib-warn-item').length, 0, 'no WARN row');
    assert.equal(items(box, 'lib-fail-item').length, 0);
    // The warning is a note, under a Notes heading, with its rule, place and message.
    const notes = items(box, 'lib-note-item');
    assert.equal(notes.length, 1);
    assert.match(textOf(notes[0]), /allowlist/);
    assert.match(textOf(notes[0]), /\(template line 3\) macro is outside the allowlist/);
    assert.equal(items(box, 'lib-notes-title').length, 1);
    assert.equal(items(box, 'lib-notes-title')[0].textContent, 'Notes');
});

test('renderFailures: a failing parser\'s failures are FAIL rows, its warnings notes; none, no Notes heading (#885)', () => {
    const { lib } = setup();
    const parse = { sample: { sample: 'edge-1' } };
    const f = [{ rule: 'unmatched-line', message: 'no template line matches this sample line and no void group ignores it', lines: [2] }];
    const w = [{ rule: 'allowlist', message: 'm' }];
    const box = lib.renderFailures(f, w, 'fail', true, parse);
    assert.equal(items(box, 'lib-verdict')[0].textContent, 'Fails on edge-1');
    const fails = items(box, 'lib-fail-item');
    assert.equal(fails.length, 1);
    assert.match(textOf(fails[0]), /\(sample line 2\) no template line matches/);
    assert.equal(items(box, 'lib-warn-item').length, 0);
    assert.equal(items(box, 'lib-note-item').length, 1);
    // The notes come after the failures.
    const order = box.find(n => /lib-(fail|note)-item/.test(n.className)).map(n => n.className);
    assert.deepEqual(order, ['lib-fail-item', 'lib-note-item']);

    const clean = lib.renderFailures([], [], 'pass', true, parse);
    assert.equal(items(clean, 'lib-notes-title').length, 0);
    assert.equal(items(clean, 'lib-failures').length, 0, 'no empty list');
    const failsOnly = lib.renderFailures(f, [], 'fail', true, parse);
    assert.equal(items(failsOnly, 'lib-notes-title').length, 0);
    assert.equal(items(failsOnly, 'lib-fail-item').length, 1);
});

test('renderFailures goes by the Output pane\'s rule (EditorProblems.blocks): the same rows in Problems and Notes (#885)', () => {
    const { lib, app } = setup();
    const f = [{ rule: 'catch-all', message: 'c', template_line: 2 }];
    const w = [{ rule: 'allowlist', message: 'a', template_line: 4 }, { rule: 'allowlist', message: 'b' }];
    const box = lib.renderFailures(f, w, 'fail', true);
    app.setLibraryProblems(f, w, 'edge-1');
    const tabs = app.problems.reduce((o, p) => {
        (EditorProblemsBlocks(p) ? o.problems : o.notes).push(p);
        return o;
    }, { problems: [], notes: [] });
    assert.equal(items(box, 'lib-fail-item').length, tabs.problems.length);
    assert.equal(items(box, 'lib-note-item').length, tabs.notes.length);
});

/** EditorProblemsBlocks is the Output pane's rule: blocks in problems.js. */
function EditorProblemsBlocks(p) {
    return require('../js/problems.js').blocks(p);
}
