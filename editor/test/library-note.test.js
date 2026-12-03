// Tests for the library verdict's schema note (#494): what the verdict
// checks while the Generate panel has another schema bound. The real
// library-mode.js (LibraryMode's schemaNote, showVerdict and
// schemaBindingChanged) and app.js (GottpEditor's setLibraryVerdict,
// updateStatusBar, renderProblems and jumpToProblem) run in a vm context on
// a minimal fake DOM, with a fake app: the Library panel's note, the status
// bar's mark and tooltip, the Problems info row and its click, and a bind or
// unbind that re-notes the verdict without running it again. Run from the
// repo root:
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
    for (const id of ['status-verdict', 'status-problems', 'status-inputs', 'problems-list', 'problems-badge', 'problems-empty']) {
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
 * library mode with the parser P open, whose saved schema.yang is SAVED
 * when saved is true. bound maps a parser path to the schema the Generate
 * panel has bound for it.
 */
function setup({ saved = true } = {}) {
    const { ctx, ids } = load();
    const opened = [];
    const bound = {};
    const app = Object.create(ctx.GottpEditor.prototype);
    Object.assign(app, {
        state: { inputs: {}, template: '', sourceMapsEnabled: true },
        problemSources: {},
        problems: [],
        renderOutputMarkers: () => {},
        shell: { openPanel: id => opened.push(id) },
        generate: { boundSchemaFor: p => bound[p] || null },
    });
    const lib = Object.create(ctx.LibraryMode.prototype);
    const entry = { parser: { path: P }, schema: saved ? `${P}/schema.yang` : null };
    Object.assign(lib, {
        app,
        session: {},
        current: entry,
        files: new Map(saved ? [[`${P}/schema.yang`, new TextEncoder().encode(SAVED)]] : []),
        ui: { verdict: new FakeNode('div') },
        shownVerdict: null,
        schemaNoteEl: null,
        runs: 0,
    });
    lib.runVerdict = () => {
        lib.runs++;
    };
    app.library = lib;
    // What runVerdict shows once the engine has answered.
    lib.ui.verdict.replaceChildren(new FakeNode('div'));
    return { app, lib, entry, ids, opened, bound };
}

const notes = lib => lib.ui.verdict.find(n => n.className.includes('lib-schema-note'));
const noteRows = app => app.problems.filter(p => p.kind === 'library-note');

// ------------------------------------------------------------ tests

test('schemaNote: none with nothing bound or the saved schema bound; otherwise which schema the verdict checks', () => {
    const { lib, entry, bound } = setup();
    assert.equal(lib.schemaNote(entry), null, 'nothing bound');
    bound[P] = { module: 'saved', schema: SAVED };
    assert.equal(lib.schemaNote(entry), null, 'the saved schema is the bound one');
    bound[P] = BOUND;
    const n = lib.schemaNote(entry);
    assert.equal(n.short, 'saved schema.yang');
    assert.match(n.text, /checks the parser's saved schema\.yang, not the schema bound in the Generate panel \(inferred\)/);
    bound[OTHER] = BOUND;
    delete bound[P];
    assert.equal(lib.schemaNote(entry), null, 'a schema bound for another parser');

    const none = setup({ saved: false });
    none.bound[P] = BOUND;
    const m = none.lib.schemaNote(none.entry);
    assert.equal(m.short, 'no schema.yang');
    assert.match(m.text, /has no schema\.yang, so its verdict runs no gate 2/);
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
    const note = { short: 'saved schema.yang', text: 'The library verdict checks the saved schema.yang.' };
    app.setLibraryVerdict({ kind: 'fail', text: 'Fails on edge-1', note });
    const v = ids['status-verdict'];
    assert.equal(v.textContent, '● Fails on edge-1 (saved schema.yang)');
    assert.equal(v.title, 'Fails on edge-1: show the problems\nThe library verdict checks the saved schema.yang.');
    const rows = noteRows(app);
    assert.equal(rows.length, 1);
    assert.equal(rows[0].severity, 'info');
    assert.equal(rows[0].message, note.text);
    // The row in the Problems list: clicking it opens the Generate panel.
    const list = ids['problems-list'];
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
    const { app, lib, entry, ids, bound } = setup();
    bound[P] = BOUND;
    lib.showVerdict(entry, 'fail', 'Fails on edge-1');
    assert.equal(notes(lib).length, 1);
    assert.equal(lib.ui.verdict.children[0], notes(lib)[0], 'above the failures');
    assert.match(notes(lib)[0].textContent, /saved schema\.yang, not the schema bound/);
    assert.equal(ids['status-verdict'].textContent, '● Fails on edge-1 (saved schema.yang)');
    assert.equal(noteRows(app).length, 1);
    assert.equal(lib.runs, 0);
});

test('a bind or unbind re-notes the shown verdict without running it again (#496)', () => {
    const { app, lib, entry, ids, bound } = setup();
    lib.showVerdict(entry, 'fail', 'Fails on edge-1');
    assert.equal(notes(lib).length, 0);
    // Bind: the note, the mark and the row, and no engine run.
    bound[P] = BOUND;
    lib.schemaBindingChanged();
    assert.equal(lib.runs, 0, 'the verdict did not run again');
    assert.equal(notes(lib).length, 1);
    assert.equal(ids['status-verdict'].textContent, '● Fails on edge-1 (saved schema.yang)');
    assert.equal(noteRows(app).length, 1);
    // A second bind replaces the note rather than adding one.
    lib.schemaBindingChanged();
    assert.equal(notes(lib).length, 1);
    // Unbind: all three go.
    delete bound[P];
    lib.schemaBindingChanged();
    assert.equal(lib.runs, 0);
    assert.equal(notes(lib).length, 0);
    assert.equal(ids['status-verdict'].textContent, '● Fails on edge-1');
    assert.deepEqual(noteRows(app), []);
});

test('a parser switch with a schema bound runs the verdict once: the panel\'s unbind leaves the new parser\'s verdict alone (#496)', () => {
    const { app, lib, entry, ids, bound } = setup();
    bound[P] = BOUND;
    lib.showVerdict(entry, 'fail', 'Fails on edge-1');
    assert.equal(notes(lib).length, 1);
    // Library mode opens another parser; its verdict hasn't come back yet
    // when the Generate panel sees the switch and drops its schema.
    lib.current = { parser: { path: OTHER }, schema: null };
    delete bound[P];
    lib.schemaBindingChanged();
    assert.equal(lib.runs, 0, 'no second run');
    assert.equal(ids['status-verdict'].textContent, '● Fails on edge-1 (saved schema.yang)', 'the old verdict is left until the new one shows');
    // The new parser's verdict, run once by the switch, shows with no note.
    lib.ui.verdict.replaceChildren(new FakeNode('div'));
    lib.showVerdict(lib.current, 'pass', 'Gate 1 passes on arp-1');
    assert.equal(notes(lib).length, 0);
    assert.equal(ids['status-verdict'].textContent, '● Gate 1 passes on arp-1');
    assert.deepEqual(noteRows(app), []);
    assert.equal(lib.runs, 0);
});

test('with no verdict shown (closed, or an engine error), a bind does nothing', () => {
    const { app, lib, bound } = setup();
    bound[P] = BOUND;
    lib.schemaBindingChanged();
    assert.equal(lib.runs, 0);
    assert.equal(notes(lib).length, 0);
    assert.equal(app.libraryVerdict, undefined);
});
