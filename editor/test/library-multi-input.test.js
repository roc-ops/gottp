// Tests for the editor on multi-input parsers (format_version 2, #477
// slice 7): the real engine (the built gottp.wasm through ./engine.js)
// over testdata/multi-input-library, and the real library-mode.js,
// library-steps.js, library-dialogs.js, library-store.js and
// generate-panel.js in a vm context on a minimal fake DOM, fake editors
// and a fake folder (the File System Access API). A multi-input parser
// opens with its sample sets in the set picker and the open set's
// captures as the tabs; a capture edits, saves with every capture of its
// set as one change set (refused under the gottp command's write lock),
// checks, and approves; Add sample adds a set; New parser and "Save
// scratch pad as parser" make one; Generate is off with a note, and Infer
// schema works. A single-command parser beside it edits as before. Run
// from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { engine } = require('./engine.js');
const { FakeDirectoryHandle } = require('./fakes.js');

const JS = path.join(__dirname, '..', 'js');
const LIBRARY = path.join(__dirname, '..', '..', 'testdata', 'multi-input-library');
const MULTI = 'example-os/1-2-3-a/interfaces-with-version';
const SINGLE = 'example-os/1-2-3-a/show-version';
const IFACES = `${MULTI}/samples/edge-1/interfaces.txt`;
const VERSION = `${MULTI}/samples/edge-1/version.txt`;
const enc = s => new TextEncoder().encode(s);
// Values made in the vm context have its prototypes: compare them as data.
const plain = v => JSON.parse(JSON.stringify(v));
const dec = b => new TextDecoder().decode(b);

/** storeFiles reads every file of the store, path → bytes. */
async function storeFiles(store) {
    const files = {};
    for (const p of await store.listFiles()) {
        const b = await store.readFile(p);
        if (b !== null) files[p] = b;
    }
    return files;
}

/**
 * viewRead reads a file of the store's library as the editor shows it: a
 * parser's file of the library's view (the engine's engineView), any
 * other file as it is.
 */
async function viewRead(store, bridge, p) {
    const files = await storeFiles(store);
    if (p in files) return files[p];
    const v = await bridge.engineView(files);
    return v.files ? v.files[p] : null;
}

/** realOf is the library file a path of the view comes from. */
async function realOf(store, bridge, p) {
    const res = await bridge.engineWriteback(await storeFiles(store), {}, [p]);
    return res.result.reads[0];
}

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
        this.value = '';
        this.classList = { toggle: () => {}, add: () => {}, remove: () => {}, contains: () => false };
    }
    setAttribute(k, v) {
        this.attrs[k] = v;
        if (k === 'id') this.id = v;
        if (k === 'value') this.value = v;
        if (k === 'checked') this.checked = true;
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
    remove() {}
    replaceWith() {}
    querySelectorAll() {
        return [];
    }
    get childElementCount() {
        return this.children.length;
    }
    /** text is every string under this node, joined. */
    text() {
        return [this.textContent, ...this.children.map(c => (c instanceof FakeNode ? c.text() : String(c)))].join(' ');
    }
    /** all is this node and every node under it. */
    all() {
        return [this, ...this.children.filter(c => c instanceof FakeNode).flatMap(c => c.all())];
    }
}

function fakeEditor() {
    let value = '';
    const model = {
        getLineCount: () => value.split('\n').length,
        getLineMaxColumn: l => (value.split('\n')[l - 1] || '').length + 1,
    };
    const ed = {
        readOnly: false,
        listener: null,
        getValue: () => value,
        getModel: () => model,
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

/** fakeTabs records what library mode tells the Input pane's tabs. */
function fakeTabs() {
    const t = {
        mode: 'scratch', samples: [], selectedSample: null, captures: null, selectedCapture: null, onSelectSample: null, onSelectCapture: null, calls: [],
        showSamples(samples, sel, on) {
            Object.assign(t, { mode: 'samples', samples, selectedSample: sel, onSelectSample: on, captures: null, selectedCapture: null });
            t.calls.push('showSamples');
        },
        showCaptures(sets, set, onSet, caps, cap, onCap) {
            Object.assign(t, { mode: 'captures', samples: sets, selectedSample: set, onSelectSample: onSet, captures: caps, selectedCapture: cap, onSelectCapture: onCap });
            t.calls.push('showCaptures');
        },
        setCaptureMarks(marks) {
            t.captures = t.captures.map(c => ({ name: c.name, mark: marks[c.name] || '' }));
        },
        markCapture(n) {
            t.selectedCapture = n;
        },
        markSelected(n) {
            t.selectedSample = n;
        },
        isSampleMode: () => t.mode !== 'scratch',
        isCaptureMode: () => t.mode === 'captures',
        hasTab: n => t.mode === 'captures' && t.captures.some(c => c.name === n),
        showScratch() {
            t.mode = 'scratch';
        },
    };
    return t;
}

/**
 * setup puts the fixture library in a fake folder and opens it through
 * the real store and engine, in a library mode built from library-mode.js
 * in a vm context with fake editors, tabs and app. engineApprove's real
 * write is simulated from its own dry run: a development build of the
 * engine refuses to stamp (the Go tests approve with a versioned engine).
 */
async function setup(bridge, opts = {}) {
    const dir = new FakeDirectoryHandle('multi-input-library');
    for (const [p, b] of Object.entries(readLibrary())) {
        await dir.put(p, b);
    }
    const templateEditor = fakeEditor();
    const inputEditor = fakeEditor();
    const engineCalls = [];
    const markers = {};
    const ctx = {
        console,
        TextEncoder,
        TextDecoder,
        setTimeout: () => 0,
        clearTimeout: () => {},
        templateEditor,
        inputEditor,
        monaco: {
            MarkerSeverity: { Error: 8, Warning: 4, Info: 2 },
            editor: { setModelMarkers: (m, owner, marks) => { markers[`${m === templateEditor.getModel() ? 'template' : 'input'}:${owner}`] = marks; } },
        },
        document: {
            readyState: 'loading',
            addEventListener: () => {},
            createElement: tag => new FakeNode(tag),
            createTextNode: text => text,
            getElementById: () => null,
            querySelector: () => null,
        },
        wasmBridge: new Proxy({}, {
            get: (_, k) => async (...args) => {
                engineCalls.push(String(k));
                if (k === 'engineApprove' && !args[1].dry_run) {
                    const dry = await bridge.engineApprove(args[0], Object.assign({}, args[1], { dry_run: true }));
                    const files = {};
                    for (const c of dry.result.changes) {
                        if (c.status !== 'unchanged') files[c.path] = enc(c.data);
                    }
                    return Object.assign({}, dry, { files });
                }
                return bridge[k](...args);
            },
        }),
        LibraryStore: require('../js/library-store.js'),
        LibraryDialogs: require('../js/library-dialogs.js'),
        LibraryTree: require('../js/library-tree.js'),
        EditorProblems: require('../js/problems.js'), // the page loads it before library-mode.js
        LibrarySteps: require('../js/library-steps.js'),
        KeyStore: require('../js/key-store.js'),
        AbortController,
    };
    ctx.window = ctx;
    vm.createContext(ctx);
    vm.runInContext(fs.readFileSync(path.join(JS, 'library-mode.js'), 'utf8'), ctx, { filename: 'library-mode.js' });
    vm.runInContext(fs.readFileSync(path.join(JS, 'generate-core.js'), 'utf8'), ctx, { filename: 'generate-core.js' });
    vm.runInContext(fs.readFileSync(path.join(JS, 'generate-panel.js'), 'utf8'), ctx, { filename: 'generate-panel.js' });

    const notes = [];
    const problems = [];
    const app = {
        state: { inputs: {}, template: '', yangModules: {} },
        showNotification: (m, type) => notes.push({ m, type }),
        inputTabs: fakeTabs(),
        updateYANGModulesList: () => {},
        extractYANGModuleName: () => '',
        process: () => engineCalls.push('process'),
        refreshInputView: () => engineCalls.push('refreshInputView'),
        setLibraryVerdict: () => {},
        setLibraryCompare: () => {},
        setLibraryProblems: (f, w, input) => problems.push({ f, w, input }),
        setGuardProblems: () => {},
        clearParseProblems: () => {},
    };
    const store = new ctx.LibraryStore.FolderStore(dir, { now: () => '2026-12-03T10:00:00.000Z' });
    const session = new ctx.LibraryStore.LibrarySession(store);
    const lib = Object.create(ctx.LibraryMode.prototype);
    Object.assign(lib, {
        app,
        session,
        store,
        loaded: null,
        problems: [],
        files: await session.open(),
        drafts: new Map(),
        checks: new Map(),
        current: null,
        sample: null,
        capture: null,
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
            badge: new FakeNode('span'), name: new FakeNode('div'), digest: new FakeNode('code'), summary: new FakeNode('div'),
            problems: new FakeNode('div'), guardLine: new FakeNode('div'),
        },
    });
    // The anonymizer key store isn't needed: no step here anonymizes.
    lib.keyStore = async () => null;
    lib.showProblemsDialog = (title, error, problems) => notes.push({ m: `${title}: ${error} ${JSON.stringify(problems)}`, type: 'dialog' });
    lib.dialogs = [];
    lib.stepDialog = async (title, body, buttons) => {
        lib.dialogs.push({ title, body, buttons });
        return opts.dialogAnswer === undefined ? true : opts.dialogAnswer;
    };
    app.library = lib;
    templateEditor.onDidChangeModelContent(() => lib.onEditorChange('template'));
    inputEditor.onDidChangeModelContent(() => lib.onEditorChange('input'));
    await lib.refresh();
    return { ctx, lib, app, dir, store, notes, problems, markers, templateEditor, inputEditor, engineCalls, tabs: app.inputTabs };
}

/** open selects the multi-input parser and waits for its verdict. */
async function open(env) {
    env.lib.selectParser(MULTI);
    await env.lib.runVerdict();
}

test('opening a multi-input parser: one tree entry, a set picker of its sample sets, and its captures as the tabs', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { lib, tabs, templateEditor, inputEditor, engineCalls, notes } = env;
    // The tree lists it once, by name, as a command (ADR 0005), and its
    // software version's parser under it, with its input count.
    const labels = lib.ui.tree.all().filter(n => String(n.className).includes('lib-command-title')).map(n => n.textContent);
    assert.deepEqual(plain(labels.filter(l => l === 'interfaces with version')), ['interfaces with version']);
    const parsers = lib.ui.tree.all().filter(n => String(n.className).includes('lib-parser') && n.attrs && n.attrs['data-path'] === MULTI);
    assert.equal(parsers.length, 1);
    assert.ok(lib.ui.tree.all().some(n => n.className.includes('lib-inputs-count') && n.textContent === ' (2 inputs)'));

    await open(env);
    assert.equal(notes.filter(n => n.type === 'warning').length, 0, JSON.stringify(notes));
    assert.equal(tabs.mode, 'captures');
    assert.deepEqual(plain(tabs.samples.map(s => s.name)), ['edge-1', 'edge-2']);
    // The check marks the sets: edge-1 passes, edge-2 is unapproved.
    assert.deepEqual(plain(tabs.samples.map(s => s.mark)), ['✓', '○']);
    assert.equal(tabs.selectedSample, 'edge-1');
    assert.deepEqual(plain(tabs.captures.map(c => c.name)), ['interfaces', 'version']);
    assert.equal(tabs.selectedCapture, 'interfaces');
    // Each capture marked from the engine's parse of the set.
    assert.deepEqual(plain(tabs.captures.map(c => c.mark)), ['✓', '✓']);
    assert.equal(templateEditor.readOnly, false);
    assert.equal(inputEditor.readOnly, false);
    assert.equal(inputEditor.getValue(), dec(env.lib.files.get(IFACES)));
    // The parse (source map, click-to-source) is of the whole set, each
    // capture under its input's name.
    assert.deepEqual(plain(Object.keys(env.app.state.inputs)), ['interfaces', 'version']);
    assert.equal(env.app.state.inputs.version, dec(env.lib.files.get(VERSION)));
    assert.ok(engineCalls.includes('engineParseInputs'), engineCalls.join(','));
    assert.ok(!engineCalls.includes('engineParse'), 'no single-text parse of a set');
    assert.match(lib.ui.verdict.text(), /Gate 1 passes .* on edge-1/);
    assert.match(lib.ui.approved.textContent, /"interfaces"/);
    assert.equal(lib.breadcrumbInfo().command, 'interfaces with version');

    // Another capture: its text, decorations redrawn from the last parse.
    tabs.onSelectCapture('version');
    assert.equal(inputEditor.getValue(), dec(env.lib.files.get(VERSION)));
    assert.equal(lib.capture, 'version');
    assert.ok(engineCalls.includes('refreshInputView'));
    // Another set: the capture shown stays the same input.
    tabs.onSelectSample('edge-2');
    await lib.runVerdict();
    assert.equal(lib.sample, 'edge-2');
    assert.equal(tabs.selectedCapture, 'version');
    assert.equal(inputEditor.getValue(), dec(env.lib.files.get(`${MULTI}/samples/edge-2/version.txt`)));
    assert.match(lib.ui.approved.textContent, /Unapproved: sample set edge-2/);
});

test('a capture edit: failures mark its tab and its lines, and Save writes the set whole as one change set', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { lib, tabs, inputEditor, markers, problems, store } = env;
    await open(env);
    const before = dec(lib.files.get(VERSION));
    // An unmatched line in the interfaces capture.
    inputEditor.setValue('Gi0/0 192.0.2.1 up\nnot an interface line at all\n');
    assert.equal(lib.isUnsaved(MULTI), true);
    await lib.runVerdict();
    assert.deepEqual(plain(tabs.captures.map(c => [c.name, c.mark])), [['interfaces', '✗'], ['version', '✓']]);
    const f = problems.at(-1).f.find(x => x.rule === 'unmatched-line');
    assert.equal(f.input, 'interfaces');
    assert.deepEqual(plain(f.lines), [2]);
    // The line is marked in the shown capture, and the failure names it.
    assert.deepEqual(plain(markers['input:gottp-engine'].map(m => m.startLineNumber)), [2]);
    assert.match(lib.ui.verdict.text(), /interfaces line 2/);
    // On the other capture, no input marks: the failure isn't in it.
    tabs.onSelectCapture('version');
    await lib.runVerdict();
    assert.deepEqual(plain(markers['input:gottp-engine']), []);
    // The edit stays with its capture.
    tabs.onSelectCapture('interfaces');
    assert.equal(inputEditor.getValue(), 'Gi0/0 192.0.2.1 up\nnot an interface line at all\n');

    // The change set: the edited capture, and the set's unedited ones as
    // its reads (refused whole when any changed on disk; not rewritten).
    const changed = lib.changedFiles(MULTI);
    assert.deepEqual(plain(changed.map(x => x.path)), [IFACES]);
    assert.deepEqual(plain(lib.changeSetOf(MULTI).reads), [VERSION]);
    inputEditor.setValue('Gi0/0 192.0.2.1 up\nGi0/9 203.0.113.9 down\n');
    env.dir.writes.length = 0;
    await lib.saveCurrent();
    assert.equal(lib.isUnsaved(MULTI), false);
    assert.equal(dec(await viewRead(store, bridge, IFACES)), 'Gi0/0 192.0.2.1 up\nGi0/9 203.0.113.9 down\n');
    assert.equal(dec(await viewRead(store, bridge, VERSION)), before);
    assert.ok(!env.dir.writes.some(w => w.endsWith('version.txt')), env.dir.writes.join(','));
    const hist = await store.history();
    assert.equal(hist.at(-1).reason, `edit ${MULTI}: samples/edge-1/interfaces.txt`);
    // The check of the saved library: edge-1 now differs from its
    // approved output, and its set and capture tabs say so.
    assert.equal(tabs.samples.find(s => s.name === 'edge-1').mark, '✗');
    assert.match(lib.ui.diff.text(), /Differs from the approved output/);

    // Approve sample: the engine's diff, then the set's approved output
    // and the stamped manifest, written as one change set.
    await lib.approveCurrent(false);
    assert.equal(lib.dialogs.at(-1).title, `Approve ${MULTI}/samples/edge-1`);
    assert.match(dec(await viewRead(store, bridge, `${MULTI}/expected/edge-1.json`)), /203\.0\.113\.9/);
    assert.equal((await store.history()).at(-1).reason, `approve sample edge-1 of ${MULTI}`);
    await lib.runVerdict();
    assert.equal(tabs.samples.find(s => s.name === 'edge-1').mark, '✓');
});

test('a set edit whose sibling capture changed on disk is refused as a conflict, and saves once the library is reloaded', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { lib, inputEditor, dir, store } = env;
    const conflicts = [];
    lib.showConflictDialog = paths => conflicts.push(plain(paths));
    await open(env);
    inputEditor.setValue('Gi0/7 192.0.2.7 up\n');
    // Another program rewrites the set's other capture.
    const theirs = 'Example OS Software, Version 1.2(3)A\nuptime is 9 days\n';
    await dir.put(await realOf(store, bridge, VERSION), enc(theirs));
    await lib.saveCurrent();
    assert.deepEqual(conflicts, [['example-os/commands/interfaces-with-version/samples/1-2-3-a/edge-1/version.txt']]);
    assert.equal(lib.isUnsaved(MULTI), true, 'the edit is kept');
    assert.equal(dec(await viewRead(store, bridge, IFACES)), dec(readLibrary()['example-os/commands/interfaces-with-version/samples/1-2-3-a/edge-1/interfaces.txt']));
    // Reload takes the new version.txt; the edit of interfaces stays and
    // now saves, leaving version.txt as the other program wrote it.
    await lib.reload();
    assert.equal(lib.isUnsaved(MULTI), true);
    await lib.saveCurrent();
    assert.equal(conflicts.length, 1, JSON.stringify(conflicts));
    assert.equal(lib.isUnsaved(MULTI), false);
    assert.equal(dec(await viewRead(store, bridge, IFACES)), 'Gi0/7 192.0.2.7 up\n');
    assert.equal(dec(await viewRead(store, bridge, VERSION)), theirs);
});

test('capture marks come from failures only: a warning outside every capture leaves a passing set ✓', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { ctx, lib, tabs } = env;
    const real = ctx.wasmBridge;
    ctx.wasmBridge = new Proxy({}, {
        get: (_, k) => async (...args) => {
            const res = await real[k](...args);
            if (k === 'engineParseInputs' && res.result) {
                res.result.warnings = (res.result.warnings || []).concat([{ rule: 'some-warning', message: 'a warning of the parser' }]);
            }
            return res;
        },
    });
    await open(env);
    assert.deepEqual(plain(tabs.captures.map(c => [c.name, c.mark])), [['interfaces', '✓'], ['version', '✓']]);
});

test('Save of a multi-input parser is refused while the gottp command holds the library write lock', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { lib, inputEditor, dir, store, notes } = env;
    await open(env);
    inputEditor.setValue('Gi0/7 192.0.2.7 up\n');
    await dir.put('.gottp.lock', 'command: gottp approve\npid: 4242\nhost: build-02.example.net\nsince: 2026-12-03T09:00:00Z\ntoken: 0123\n');
    dir.writes.length = 0;
    await lib.saveCurrent();
    assert.deepEqual(dir.writes, []);
    assert.ok(notes.some(n => n.type === 'error' && /nothing was saved/.test(n.m) && /\.gottp\.lock/.test(n.m)), JSON.stringify(notes));
    assert.equal(lib.isUnsaved(MULTI), true, 'the edit is kept');
    assert.equal(dec(await viewRead(store, bridge, IFACES)), dec(readLibrary()['example-os/commands/interfaces-with-version/samples/1-2-3-a/edge-1/interfaces.txt']));
});

test('Add sample on a multi-input parser adds a set: one capture per input, its version from a capture', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { lib, store, tabs } = env;
    await open(env);
    let view = null;
    lib.stepForm = async (title, v, applyText, check, run) => {
        view = v;
        const nodes = v.node.all();
        const byId = id => nodes.find(n => n.id === id);
        assert.match(title, /Add sample set/);
        // One capture box per declared input, and a "from the version
        // capture" choice.
        assert.ok(byId('lib-add-set-input-interfaces-text') && byId('lib-add-set-input-version-text'));
        assert.ok(nodes.some(n => n.tagName === 'OPTION' && n.attrs.value === 'input:version'));
        assert.equal(byId('lib-add-set-how').value, 'input:version', 'the version input is guessed from its name');
        byId('lib-add-set-name').value = 'edge-3';
        assert.match(check(), /The interfaces capture is empty/);
        byId('lib-add-set-input-interfaces-text').value = 'Gi0/2 203.0.113.5 up\r\n';
        byId('lib-add-set-input-version-text').value = 'Example OS Software, Version 1.2(3)A\nlab-rtr-gamma uptime is 2 days\n';
        assert.equal(check(), '');
        return run();
    };
    await lib.addSampleDialog();
    assert.ok(view);
    assert.equal(dec(await viewRead(store, bridge, `${MULTI}/samples/edge-3/interfaces.txt`)), 'Gi0/2 203.0.113.5 up\r\n');
    assert.match(dec(await viewRead(store, bridge, `${MULTI}/manifest.yaml`)), /edge-3:\n {4}software_version: 1\.2\(3\)A\n {4}version_source: input\n {4}version_input: version/);
    assert.equal((await store.history()).at(-1).reason, `add sample edge-3 to ${MULTI}`);
    // The new set opens, unapproved.
    assert.equal(lib.sample, 'edge-3');
    assert.equal(tabs.selectedSample, 'edge-3');
    assert.equal(tabs.samples.find(s => s.name === 'edge-3').mark, '○');
});

test('New parser with Inputs rows makes a multi-input parser; the form refuses what the gottp command refuses', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { lib, store, tabs } = env;
    const tmpl = '<group name="arp*" input="arp">\n{{ ip }} {{ mac }} {{ interface }}\n</group>\n<group name="ver" input="version">\nExample OS Software, Version {{ version }}\n</group>\n';
    lib.stepForm = async (title, v, applyText, check, run) => {
        const nodes = v.node.all();
        const byId = id => nodes.find(n => n.id === id);
        byId('lib-new-parser-platform').value = 'Example OS';
        byId('lib-new-parser-version').value = '1.2(3)A';
        byId('lib-new-parser-kind-one').checked = false;
        byId('lib-new-parser-kind-multi').checked = true;
        byId('lib-new-parser-kind-multi').listeners.change();
        byId('lib-new-parser-template').value = tmpl;
        byId('lib-new-parser-input-1-name').value = 'arp';
        byId('lib-new-parser-input-1-command').value = 'show ip arp';
        byId('lib-new-parser-input-2-name').value = 'version';
        byId('lib-new-parser-input-2-command').value = 'Show  IP  ARP';
        byId('lib-new-parser-name').value = 'arp with version';
        assert.match(check(), /one command once cleaned/);
        byId('lib-new-parser-input-2-command').value = 'show version';
        byId('lib-new-parser-name').value = 'show ip arp';
        assert.match(check(), /cleans to show-ip-arp, the cleaned form of input arp's command/);
        byId('lib-new-parser-name').value = 'arp with version';
        // A first sample set, its captures in the rows.
        byId('lib-new-parser-input-1-text').value = '192.0.2.30 02:00:5e:10:00:30 Gi0/3\n';
        byId('lib-new-parser-input-2-text').value = 'Example OS Software, Version 1.2(3)A\n';
        byId('lib-new-parser-set-name').value = 'lab-1';
        byId('lib-new-parser-set-how').value = 'input';
        byId('lib-new-parser-set-version-input').value = 'version';
        assert.equal(check(), '');
        // A dashed host name as the name: the engine refuses it (#487).
        byId('lib-new-parser-name').value = 'rtr1-corp-lab-zz arp';
        const refused = await run();
        assert.equal(refused.status, 'error');
        assert.match(refused.error, /hostname/);
        byId('lib-new-parser-name').value = 'arp with version';
        return run();
    };
    await lib.newParserDialog();
    const P = 'example-os/1-2-3-a/arp-with-version';
    const m = dec(await viewRead(store, bridge, `${P}/manifest.yaml`));
    assert.match(m, /format_version: 2/);
    assert.match(m, /name: arp with version/);
    assert.match(m, /inputs:\n {2}arp: show ip arp\n {2}version: show version/);
    assert.equal(dec(await viewRead(store, bridge, `${P}/samples/lab-1/arp.txt`)), '192.0.2.30 02:00:5e:10:00:30 Gi0/3\n');
    assert.equal(lib.current.parser.path, P);
    assert.equal(tabs.mode, 'captures');
    assert.equal(tabs.selectedSample, 'lab-1');
});

test('Save scratch pad as parser: one input per tab (named from it, command asked), the first set from the tab texts', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { lib, store } = env;
    lib.scratch = {
        template: '<group name="ifs*" input="Interfaces">\n{{ name }} {{ ip }} {{ status }}\n</group>\n<group name="ver" input="version">\nExample OS Software, Version {{ version }}\n</group>\n',
        inputs: { Interfaces: 'Gi0/0 192.0.2.1 up\n', version: 'Example OS Software, Version 1.2(3)A\n' },
    };
    lib.stepForm = async (title, v, applyText, check, run) => {
        assert.equal(title, 'Save scratch pad as parser');
        const nodes = v.node.all();
        const byId = id => nodes.find(n => n.id === id);
        assert.equal(byId('lib-new-parser-kind-multi').checked, true);
        assert.equal(byId('lib-new-parser-input-1-name').value, 'interfaces');
        assert.equal(byId('lib-new-parser-input-2-name').value, 'version');
        // The renamed tab is renamed in the template too, and said so.
        assert.match(byId('lib-new-parser-template').value, /input="interfaces"/);
        assert.ok(nodes.some(n => /Interfaces → interfaces/.test(n.textContent)));
        assert.match(check(), /A new parser needs the platform/);
        byId('lib-new-parser-platform').value = 'Example OS';
        byId('lib-new-parser-version').value = '1.2(3)A';
        byId('lib-new-parser-name').value = 'scratch join';
        assert.match(check(), /Input interfaces needs its full command/);
        byId('lib-new-parser-input-1-command').value = 'show interfaces brief';
        byId('lib-new-parser-input-2-command').value = 'show version';
        assert.match(check(), /First sample set: A sample set needs a name/);
        byId('lib-new-parser-set-name').value = 'lab-1';
        assert.equal(check(), '');
        return run();
    };
    await lib.saveScratchAsParser();
    const P = 'example-os/1-2-3-a/scratch-join';
    // The set's software version is unknown: it is in unknown's parser
    // of the new command, on the same template.
    assert.equal(dec(await viewRead(store, bridge, 'example-os/unknown/scratch-join/samples/lab-1/interfaces.txt')), 'Gi0/0 192.0.2.1 up\n');
    assert.match(dec(await viewRead(store, bridge, `${P}/template.ttp`)), /input="interfaces"/);
    assert.equal(lib.current.parser.path, P);
});

test('Generate is off on a multi-input parser with a note; Infer schema binds a schema that the verdict checks and Save writes', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { ctx, lib, store, notes } = env;
    await open(env);
    const panel = Object.create(ctx.EditorGenerate.GeneratePanel.prototype);
    Object.assign(panel, { app: env.app, engine: ctx.wasmBridge, busy: false, schema: null, current: null, schemaCheck: null, contextKey: `lib:${MULTI}`, ui: null, applying: false });
    panel.setStatus = () => {};
    panel.render = () => {};
    env.app.library = lib;
    env.app.generate = panel;
    const src = panel.source();
    assert.equal(src.multi, true);
    assert.match(src.error, /multi-input parser: Generate makes templates for single-command parsers only .*#37/);
    await panel.generate();
    assert.ok(notes.some(n => /#37/.test(n.m)));
    assert.ok(!env.engineCalls.includes('engineCheck'), 'Generate ran nothing');

    await panel.inferSchema();
    assert.ok(panel.schema && panel.schema.module, JSON.stringify(notes.slice(-2)));
    assert.match(env.templateEditor.getValue(), /yang=/);
    // The bound schema and the bound template are the parser's unsaved edits.
    const changed = lib.changedFiles(MULTI).map(f => f.path);
    assert.deepEqual(plain(changed.sort()), [`${MULTI}/schema.yang`, `${MULTI}/template.ttp`]);
    await lib.runVerdict();
    assert.match(lib.ui.verdict.text(), /Gate 1 and gate 2 pass on edge-1/);
    // Away to another parser and back: the bound schema is the parser's
    // unsaved edit, as its yang= template is, and the panel shows it again.
    const bound = plain(panel.schema);
    lib.selectParser(SINGLE);
    panel.contextChanged();
    assert.equal(panel.schema, null);
    lib.selectParser(MULTI);
    panel.contextChanged();
    assert.deepEqual(plain(panel.schema), bound);
    assert.deepEqual(plain(lib.changedFiles(MULTI).map(f => f.path).sort()), [`${MULTI}/schema.yang`, `${MULTI}/template.ttp`]);
    assert.equal(lib.schemaNote(lib.current), null);
    await lib.saveCurrent();
    assert.equal(dec(await viewRead(store, bridge, `${MULTI}/schema.yang`)), bound.schema);
    assert.match(dec(await viewRead(store, bridge, `${MULTI}/template.ttp`)), /yang=/);
    assert.equal(lib.isUnsaved(MULTI), false);
});

test('a multi-input template with yang= bindings and no schema is noted', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { ctx, lib } = env;
    await open(env);
    const panel = Object.create(ctx.EditorGenerate.GeneratePanel.prototype);
    Object.assign(panel, { app: env.app, engine: ctx.wasmBridge, busy: false, schema: null, current: null, schemaCheck: null, contextKey: `lib:${MULTI}`, ui: null, applying: false });
    panel.setStatus = () => {};
    panel.render = () => {};
    panel.recheck = () => {};
    env.app.generate = panel;
    assert.equal(lib.schemaNote(lib.current), null);
    await panel.inferSchema();
    assert.ok(panel.schema);
    assert.equal(lib.schemaNote(lib.current), null);
    // Unbinding drops the schema but leaves the template's yang= bindings.
    panel.unbindSchema();
    assert.deepEqual(plain(lib.changedFiles(MULTI).map(f => f.path)), [`${MULTI}/template.ttp`]);
    const note = lib.schemaNote(lib.current);
    assert.ok(note, 'a note');
    assert.match(note.text, /yang=/);
    assert.match(note.text, /no schema\.yang/);
});

test('a single-command parser beside it opens and edits as before', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { lib, tabs, inputEditor, templateEditor, engineCalls } = env;
    await open(env);
    lib.selectParser(SINGLE);
    await lib.runVerdict();
    assert.equal(tabs.mode, 'samples');
    assert.equal(tabs.captures, null);
    assert.equal(templateEditor.readOnly, false);
    assert.equal(inputEditor.readOnly, false);
    assert.ok(engineCalls.includes('engineParse'));
    assert.deepEqual(plain(env.app.state.inputs), { Default_Input: dec(lib.files.get(`${SINGLE}/samples/core-1.txt`)) });
    inputEditor.setValue('Version 9.9\n');
    assert.deepEqual(plain(Array.from(lib.changedFiles(SINGLE), f => f.path)), [`${SINGLE}/samples/core-1.txt`]);
    assert.equal(lib.breadcrumbInfo().command, 'show version');
});

test('a single-command parser keeps an inferred schema in its draft as a multi-input one does: the verdict checks it and Save writes it (#536)', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { ctx, lib, store, notes } = env;
    await open(env);
    lib.selectParser(SINGLE);
    await lib.runVerdict();
    const panel = Object.create(ctx.EditorGenerate.GeneratePanel.prototype);
    Object.assign(panel, { app: env.app, engine: ctx.wasmBridge, busy: false, schema: null, current: null, schemaCheck: null, contextKey: `lib:${SINGLE}`, ui: null, applying: false });
    panel.setStatus = () => {};
    panel.render = () => {};
    panel.recheck = () => {};
    env.app.library = lib;
    env.app.generate = panel;
    assert.ok(!lib.current.schema, 'no schema.yang to start with');

    await panel.inferSchema();
    assert.ok(panel.schema && panel.schema.module, JSON.stringify(notes.slice(-2)));
    assert.match(env.templateEditor.getValue(), /yang=/);
    // The bound schema and the bound template are the parser's unsaved edits.
    assert.deepEqual(plain(lib.draftSchema(SINGLE)), plain(panel.schema));
    assert.deepEqual(plain(lib.changedFiles(SINGLE).map(f => f.path).sort()), [`${SINGLE}/schema.yang`, `${SINGLE}/template.ttp`]);
    // The verdict checks the parser as edited, the bound schema included,
    // so there's no note (#494) saying it checks another one.
    await lib.runVerdict();
    assert.match(lib.ui.verdict.text(), /Gate 1 and gate 2 pass on core-1/);
    assert.equal(lib.schemaNote(lib.current), null);
    // A bound schema isn't a sample edit: the Generate panel's own Save
    // isn't held back by it.
    assert.doesNotMatch(panel.saveState().reason, /samples have unsaved edits/);
    // Away and back: kept, and the panel shows it again.
    const bound = plain(panel.schema);
    lib.selectParser(MULTI);
    panel.contextChanged();
    assert.equal(panel.schema, null);
    lib.selectParser(SINGLE);
    panel.contextChanged();
    assert.deepEqual(plain(panel.schema), bound);
    // Save parser writes the template and schema.yang in one change set.
    await lib.saveCurrent();
    assert.equal(dec(await viewRead(store, bridge, `${SINGLE}/schema.yang`)), bound.schema);
    assert.match(dec(await viewRead(store, bridge, `${SINGLE}/template.ttp`)), /yang=/);
    assert.equal(lib.isUnsaved(SINGLE), false);
    const last = (await store.history()).slice(-1)[0];
    assert.deepEqual(plain(last.paths), ['example-os/commands/show-version/schema/1.yang', 'example-os/commands/show-version/templates/1.ttp', 'example-os/commands/show-version/templates.yaml', 'example-os/versions/1-2-3-a.yaml']);
});

test('a single-command template with yang= bindings and no schema is noted, as a multi-input one is (#536)', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) return t.skip(skip);
    const env = await setup(bridge);
    const { ctx, lib } = env;
    await open(env);
    lib.selectParser(SINGLE);
    const panel = Object.create(ctx.EditorGenerate.GeneratePanel.prototype);
    Object.assign(panel, { app: env.app, engine: ctx.wasmBridge, busy: false, schema: null, current: null, schemaCheck: null, contextKey: `lib:${SINGLE}`, ui: null, applying: false });
    panel.setStatus = () => {};
    panel.render = () => {};
    panel.recheck = () => {};
    env.app.library = lib;
    env.app.generate = panel;
    await panel.inferSchema();
    assert.ok(panel.schema);
    assert.equal(lib.schemaNote(lib.current), null);
    panel.unbindSchema();
    assert.equal(lib.draftSchema(SINGLE), null);
    assert.deepEqual(plain(lib.changedFiles(SINGLE).map(f => f.path)), [`${SINGLE}/template.ttp`]);
    const note = lib.schemaNote(lib.current);
    assert.ok(note, 'a note');
    assert.match(note.text, /yang=/);
    assert.match(note.text, /no schema\.yang/);
});
