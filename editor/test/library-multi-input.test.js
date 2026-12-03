// Tests that the editor keeps a multi-input parser (format_version 2,
// #477) read-only until it can open one: the real engine (the built
// gottp.wasm through ./engine.js) loads testdata/multi-input-library, and
// the real library-mode.js and generate-panel.js run in a vm context on a
// minimal fake DOM and fake editors. An edit of the parser's sample or
// template makes no change set, Save, Add sample, Approve and Generate are
// off, and the editor says why. A single-command parser beside it still
// edits as before. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { engine } = require('./engine.js');

const JS = path.join(__dirname, '..', 'js');
const LIBRARY = path.join(__dirname, '..', '..', 'testdata', 'multi-input-library');
const MULTI = 'example-os/1-2-3-a/interfaces-with-version';
const SINGLE = 'example-os/1-2-3-a/show-version';
const MESSAGE = "Multi-input parsers can't be opened in the editor yet (#477)";

class FakeNode {
    constructor(tag) {
        this.tagName = String(tag).toUpperCase();
        this.children = [];
        this.attrs = {};
        this.listeners = {};
        this.dataset = {};
        this.style = {};
        this.className = '';
        this.textContent = '';
        this.hidden = false;
        this.disabled = false;
        this.title = '';
        this.classList = { toggle: () => {}, add: () => {}, remove: () => {} };
    }
    setAttribute(k, v) {
        this.attrs[k] = v;
    }
    addEventListener(type, fn) {
        this.listeners[type] = fn;
    }
    append(...kids) {
        this.children.push(...kids);
    }
    prepend(...kids) {
        this.children.unshift(...kids);
    }
    replaceChildren(...kids) {
        this.children = kids;
    }
    replaceWith() {}
    querySelectorAll() {
        return [];
    }
    /** text is every string under this node, joined. */
    text() {
        return [this.textContent, ...this.children.map(c => (c instanceof FakeNode ? c.text() : String(c)))].join(' ');
    }
}

function fakeEditor() {
    let value = '';
    const ed = {
        readOnly: false,
        listener: null,
        getValue: () => value,
        setValue: v => {
            value = v;
            if (ed.listener) ed.listener();
        },
        updateOptions: o => {
            if ('readOnly' in o) ed.readOnly = o.readOnly;
        },
        onDidChangeModelContent: fn => {
            ed.listener = fn;
        },
    };
    return ed;
}

function readLibrary() {
    const files = {};
    const walk = dir => {
        for (const d of fs.readdirSync(path.join(LIBRARY, dir), { withFileTypes: true })) {
            const rel = dir ? `${dir}/${d.name}` : d.name;
            if (d.isDirectory()) walk(rel);
            else files[rel] = new Uint8Array(fs.readFileSync(path.join(LIBRARY, rel)));
        }
    };
    walk('');
    return files;
}

/**
 * setup loads the fixture library through the real engine and returns a
 * library mode over it (library-mode.js in a vm context), with fake
 * editors, a fake app that records notifications, and the Generate panel's
 * class from generate-panel.js.
 */
async function setup(bridge) {
    const files = readLibrary();
    const load = await bridge.engineLoad(files);
    assert.ok(!load.error, load.error);
    const templateEditor = fakeEditor();
    const inputEditor = fakeEditor();
    const engineCalls = [];
    const ctx = {
        console,
        TextEncoder,
        TextDecoder,
        setTimeout: () => 0,
        clearTimeout: () => {},
        templateEditor,
        inputEditor,
        document: {
            readyState: 'loading',
            addEventListener: () => {},
            createElement: tag => new FakeNode(tag),
            createTextNode: text => text,
            getElementById: () => null,
            querySelector: () => null,
        },
        // Library mode must not ask the engine about a multi-input parser.
        wasmBridge: new Proxy({}, { get: (_, k) => (...args) => { engineCalls.push(String(k)); return bridge[k](...args); } }),
        LibraryStore: {},
        LibraryDialogs: require('../js/library-dialogs.js'),
    };
    ctx.window = ctx;
    vm.createContext(ctx);
    vm.runInContext(fs.readFileSync(path.join(JS, 'library-mode.js'), 'utf8'), ctx, { filename: 'library-mode.js' });
    vm.runInContext(fs.readFileSync(path.join(JS, 'generate-panel.js'), 'utf8'), ctx, { filename: 'generate-panel.js' });

    const notes = [];
    const tabs = [];
    const app = {
        state: { inputs: {}, template: '' },
        showNotification: (m, type) => notes.push({ m, type }),
        inputTabs: { showSamples: (s, sel) => tabs.push({ s, sel }), markSelected: () => {} },
        updateYANGModulesList: () => {},
        extractYANGModuleName: () => '',
        process: () => engineCalls.push('process'),
        setLibraryVerdict: () => {},
        setLibraryCompare: () => {},
        setLibraryProblems: () => {},
        clearParseProblems: () => {},
    };
    const lib = Object.create(ctx.LibraryMode.prototype);
    Object.assign(lib, {
        app,
        session: {},
        store: {},
        loaded: load.result,
        files: new Map(Object.entries(files)),
        drafts: new Map(),
        checks: new Map(),
        current: null,
        sample: null,
        applying: false,
        busy: false,
        verdictSeq: 0,
        guardSeq: 0,
        shownVerdict: null,
        schemaNoteEl: null,
        ui: {
            parserTitle: new FakeNode('div'), tree: new FakeNode('ul'), verdict: new FakeNode('div'),
            approved: new FakeNode('pre'), diff: new FakeNode('div'), save: new FakeNode('button'),
            addSample: new FakeNode('a'), approveSample: new FakeNode('button'), approveParser: new FakeNode('button'),
        },
    });
    app.library = lib;
    templateEditor.onDidChangeModelContent(() => lib.onEditorChange('template'));
    inputEditor.onDidChangeModelContent(() => lib.onEditorChange('input'));
    return { ctx, lib, app, notes, tabs, templateEditor, inputEditor, engineCalls, files };
}

test('a multi-input parser is read-only in the editor: an edit makes no change set, and Add, Generate, Approve and Save are off', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const { ctx, lib, notes, tabs, templateEditor, inputEditor, engineCalls } = await setup(bridge);
    const entry = lib.loaded.parsers.find(p => p.parser.path === MULTI);
    assert.equal(entry.multi_input, true);
    assert.equal(entry.parser.name, 'interfaces with version');
    for (const s of entry.samples) {
        assert.equal(s.path, '', `sample ${s.name} has a path the editor could write`);
    }

    lib.selectParser(MULTI);
    assert.ok(notes.some(n => n.m.includes(MESSAGE) && n.type === 'warning'), JSON.stringify(notes));
    assert.equal(templateEditor.readOnly, true, 'the template is read-only');
    assert.equal(inputEditor.readOnly, true, 'the sample is read-only');
    assert.equal(lib.sample, 'edge-1');
    assert.deepEqual(Array.from(tabs.at(-1).s, s => s.name), ['edge-1', 'edge-2']);
    assert.match(lib.ui.verdict.text(), /Multi-input parsers can't be opened in the editor yet \(#477\)/);
    assert.deepEqual(engineCalls, [], 'no engine call on a multi-input parser');

    // An edit (were the editor to let one through) makes no change set.
    inputEditor.setValue('192.0.2.1 up\n');
    templateEditor.setValue('{{ x }}\n');
    lib.onEditorChange('input');
    lib.onEditorChange('template');
    assert.equal(lib.changedFiles(MULTI).length, 0);
    assert.equal(lib.isUnsaved(MULTI), false);
    assert.equal(lib.unsavedParsers().length, 0);
    // Even a draft put there directly is never written.
    lib.drafts.set(MULTI, { template: 'x', samples: { 'edge-1': 'y' } });
    assert.equal(lib.changedFiles(MULTI).length, 0);

    lib.updateTreeMarks();
    assert.equal(lib.ui.save.disabled, true, 'Save is off');
    assert.equal(lib.ui.approveSample.disabled, true, 'Approve sample is off');
    assert.equal(lib.ui.approveParser.disabled, true, 'Approve parser is off');

    notes.length = 0;
    await lib.saveCurrent();
    await lib.addSampleDialog();
    await lib.approveCurrent(false);
    assert.equal(notes.length, 3, JSON.stringify(notes));
    assert.ok(notes.every(n => n.m.includes(MESSAGE)), JSON.stringify(notes));
    assert.deepEqual(engineCalls, []);

    // Generate: the panel has nothing to generate from, so Generate,
    // Infer schema and Save are off.
    const panel = Object.create(ctx.EditorGenerate.GeneratePanel.prototype);
    panel.app = { library: lib };
    assert.match(panel.source().error, /Multi-input parsers can't be opened in the editor yet \(#477\)/);

    // A single-command parser opened after it edits as before. (Its
    // verdict, which the other tests cover, isn't run here.)
    lib.runVerdict = () => {};
    lib.selectParser(SINGLE);
    assert.equal(templateEditor.readOnly, false);
    assert.equal(inputEditor.readOnly, false);
    inputEditor.setValue('Version 9.9\n');
    assert.deepEqual(Array.from(lib.changedFiles(SINGLE), f => f.path), [`${SINGLE}/samples/core-1.txt`]);
    lib.updateTreeMarks();
    assert.equal(lib.ui.save.disabled, false);
});
