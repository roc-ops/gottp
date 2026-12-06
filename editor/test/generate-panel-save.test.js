// Tests for the Generate panel's Save guard (editor/js/generate-panel.js's
// GeneratePanel class), on a minimal fake DOM and the real engine (the
// built gottp.wasm through ./engine.js): only a template the panel
// generated in this session, for the parser open now, can be saved as
// generated. Infer schema with no generated candidate binds the schema
// only; after a switch of parser, pasted text never becomes saveable; a hand
// edit still asks before Save. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { engine } = require('./engine.js');

const LIBRARY = path.join(__dirname, '..', 'testdata', 'example-library');
const BRIEF = 'example-os/1-2-3-a/show-interfaces-brief';
const ARP = 'example-os/1-2-3-a/show-arp';

// ------------------------------------------------------------ fake DOM

class FakeNode {
    constructor(tag) {
        this.tagName = String(tag).toUpperCase();
        this.children = [];
        this.attrs = {};
        this.listeners = {};
        this.className = '';
        this.textContent = '';
        this.hidden = false;
        this.disabled = false;
        this.open = false;
        this.value = '';
        this.title = '';
        const classes = new Set();
        this.classList = { add: c => classes.add(c), remove: c => classes.delete(c), contains: c => classes.has(c) };
    }
    setAttribute(k, v) {
        this.attrs[k] = v;
        if (k in this) this[k] = v === '' ? true : v;
    }
    addEventListener(type, fn) {
        this.listeners[type] = fn;
    }
    append(...kids) {
        this.children.push(...kids);
    }
    replaceChildren(...kids) {
        this.children = kids;
    }
}

function installDOM() {
    const body = new FakeNode('div');
    global.document = { createElement: tag => new FakeNode(tag), querySelector: q => (q.includes('panel-body') ? body : null) };
    let text = '';
    let listener = null;
    global.templateEditor = {
        getValue: () => text,
        setValue: v => {
            text = v;
            if (listener) listener();
        },
        onDidChangeModelContent: fn => {
            listener = fn;
        },
    };
    // generate-panel.js exports GeneratePanel only when document exists at load.
    delete require.cache[require.resolve('../js/generate-panel.js')];
    return require('../js/generate-panel.js');
}

// ------------------------------------------------------------ fake app

function readLibrary() {
    const files = new Map();
    const walk = dir => {
        for (const d of fs.readdirSync(path.join(LIBRARY, dir), { withFileTypes: true })) {
            const rel = dir ? `${dir}/${d.name}` : d.name;
            if (d.isDirectory()) walk(rel);
            else files.set(rel, new Uint8Array(fs.readFileSync(path.join(LIBRARY, rel))));
        }
    };
    walk('');
    return files;
}

/** entryFor is the library mode's entry for a parser folder, with the provenance given. */
function entryFor(files, dir, generator) {
    const m = new TextDecoder().decode(files.get(`${dir}/manifest.yaml`));
    const field = k => (m.match(new RegExp(`^${k}: (.*)$`, 'm')) || [])[1];
    const samples = [...files.keys()].filter(p => p.startsWith(`${dir}/samples/`)).map(p => ({ name: path.basename(p, '.txt') }));
    return {
        parser: { path: dir, platform: field('platform'), software_version: field('software_version'), command: field('command') },
        template: `${dir}/template.ttp`, samples, generator, human_edited: false,
        schema: files.has(`${dir}/schema.yang`) ? `${dir}/schema.yang` : null,
    };
}

/**
 * withView adds each parser's folder of the library's view (engineView) to
 * files, as library mode holds them beside the library's own files.
 */
async function withView(bridge, files) {
    const v = await bridge.engineView(Object.fromEntries(files));
    for (const [p, b] of Object.entries(v.files || {})) files.set(p, b);
    return files;
}

function fakeApp(entry, files = readLibrary()) {
    const notes = [];
    const saves = [];
    const text = p => (files.has(p) ? new TextDecoder().decode(files.get(p)) : null);
    const library = {
        files, current: entry(files),
        isOpen: () => true,
        parserFiles(e) {
            const out = {};
            for (const [p, b] of files) if (p.startsWith(e.parser.path + '/')) out[p] = b;
            return out;
        },
        sampleText: (e, name) => text(`${e.parser.path}/samples/${name}.txt`),
        fileText: text,
        changedFiles: () => [],
        bindingChanges: 0,
        schemaBindingChanged() {
            library.bindingChanges++;
        },
        // The bound schema kept in each parser's draft, as library mode keeps it.
        drafts: {},
        draftSchema: p => library.drafts[p] || null,
        setDraftSchema(p, bound) {
            library.drafts[p] = bound ? { module: bound.module, schema: bound.schema } : null;
        },
        async saveGenerated(req) {
            saves.push(req);
            return { status: 'saved', result: { path: library.current.parser.path } };
        },
        showProblemsDialog() {},
    };
    return {
        files, notes, saves, library,
        state: {},
        showNotification: (msg, kind) => notes.push({ msg, kind }),
        setGenerateProblems() {},
    };
}

async function setup(t, generator = 'model') {
    const { bridge, skip } = await engine();
    if (!bridge) {
        t.skip(skip);
        return null;
    }
    const gp = installDOM();
    const app = fakeApp(files => entryFor(files, BRIEF, generator), await withView(bridge, readLibrary()));
    // Template shows the open parser's saved template, as library mode does.
    templateEditor.setValue(app.library.fileText(`${BRIEF}/template.ttp`));
    const asked = [];
    const answers = [];
    const panel = new gp.GeneratePanel(app, { engine: bridge, confirm: msg => (asked.push(msg), answers.length ? answers.shift() : true) });
    t.after(() => {
        clearTimeout(panel.recheckTimer);
        delete global.document;
        delete global.templateEditor;
    });
    return { app, panel, asked, answers, bridge };
}

// ------------------------------------------------------------ tests

test('Infer schema with no generated candidate binds the schema only: Save stays off', async t => {
    const s = await setup(t, 'model');
    if (!s) return;
    const { app, panel } = s;
    const before = templateEditor.getValue();
    await panel.inferSchema();
    assert.ok(panel.schema, 'the schema is bound');
    assert.equal(panel.current, null, 'no candidate is made up for the open template');
    assert.ok(panel.schemaCheck && panel.schemaCheck.gate2, 'gate 2 ran on the open template');
    assert.equal(panel.schemaCheck.template, templateEditor.getValue());
    assert.ok(templateEditor.getValue().includes('yang=') || templateEditor.getValue() === before);
    const st = panel.saveState();
    assert.equal(st.enabled, false);
    assert.match(st.reason, /Generate a template first/);
    assert.equal(panel.ui.save.disabled, true);
    assert.match(panel.ui.schemaLine.textContent, /Library mode's verdict checks it, and its Save parser writes it as schema\.yang with the open template/);
    assert.deepEqual(app.library.drafts[BRIEF], panel.schema, 'kept in the parser\'s draft (#536)');
    await panel.save();
    assert.equal(app.saves.length, 0, 'nothing is saved as generated');
});

test('after a switch of parser, pasted candidate text is never saveable as generated', async t => {
    const s = await setup(t, 'human');
    if (!s) return;
    const { app, panel } = s;
    await panel.generate();
    assert.ok(panel.current, 'Generate loaded a candidate');
    await panel.inferSchema(); // the parser's own schema.yang fails gate 2
    const generated = templateEditor.getValue();
    assert.equal(panel.saveState().enabled, true, `generated for this parser: ${panel.saveState().reason}`);

    // Library mode switched parser without telling the panel yet: the
    // candidate is for the other parser, so Save is off.
    app.library.current = entryFor(app.files, ARP, 'model');
    assert.equal(panel.saveState().enabled, false);
    await panel.save();
    assert.equal(app.saves.length, 0);

    // The switch clears the candidate; pasting the generated text back in
    // doesn't make it one, nor does Infer schema.
    panel.contextChanged();
    assert.equal(panel.current, null);
    templateEditor.setValue(generated);
    assert.match(panel.saveState().reason, /Generate a template first/);
    await panel.inferSchema();
    assert.equal(panel.current, null);
    assert.equal(panel.saveState().enabled, false);
    await panel.save();
    assert.equal(app.saves.length, 0);

    // Back on the first parser: still nothing generated in this context.
    app.library.current = entryFor(app.files, BRIEF, 'human');
    panel.contextChanged();
    templateEditor.setValue(generated);
    assert.equal(panel.saveState().enabled, false);
});

test('a generated candidate saves with its own generator; a hand edit asks first', async t => {
    const s = await setup(t, 'human');
    if (!s) return;
    const { app, panel, asked, answers } = s;
    await panel.generate();
    assert.equal(panel.current.generator, 'heuristic');
    // Gate 2 on the parser's own schema.yang may fail: Infer schema keeps
    // the candidate, and its generator.
    await panel.inferSchema();
    assert.equal(panel.current.generator, 'heuristic');
    assert.equal(panel.saveState().enabled, true, panel.saveState().reason);

    // A hand edit: re-checked, and Save asks; declining saves nothing.
    templateEditor.setValue(templateEditor.getValue() + '\n');
    await panel.recheck();
    assert.equal(panel.saveState().enabled, true, panel.saveState().reason);
    asked.length = 0;
    answers.push(false);
    await panel.save();
    assert.equal(asked.length, 1);
    assert.match(asked[0], /edits since the .* candidate was loaded/);
    assert.match(asked[0], /stays unapproved until a person approves it/);
    assert.equal(app.saves.length, 0);

    answers.push(true);
    await panel.save();
    assert.equal(app.saves.length, 1);
    assert.equal(app.saves[0].provenance.generator, 'heuristic');
    assert.ok(!app.saves[0].provenance.model_id);
    assert.ok(app.notes.some(n => /heuristic-generated parser, unapproved/.test(n.msg)));

    // Through the engine: the heuristic save over a parser with approved
    // outputs is unapproved (never pass or fail) until a person approves it.
    const files = Object.fromEntries(app.files);
    const r = await s.bridge.engineSaveGenerated(files, Object.assign({ created: '2026-12-03T10:00:00Z' }, app.saves[0]));
    assert.equal(r.error, '', JSON.stringify(r.problems));
    assert.match(new TextDecoder().decode(r.files['example-os/commands/show-interfaces-brief/templates.yaml']), /generator: heuristic\n/);
    const res = await s.bridge.engineTest(Object.assign({}, files, r.files), { paths: [BRIEF] });
    const p = res.result.parsers[0];
    assert.equal(p.unapproved, true);
    assert.equal(p.passed, false);
    assert.equal(require('../js/library-dialogs.js').verdictOf(p), 'model-unapproved');
});

test('the bound schema is kept in the open parser\'s draft, and library mode hears of every change (#494, #536)', async t => {
    const s = await setup(t, 'model');
    if (!s) return;
    const { app, panel } = s;
    await panel.inferSchema();
    assert.ok(panel.schema);
    assert.equal(app.library.bindingChanges, 1, 'Infer schema tells library mode');
    assert.deepEqual(app.library.draftSchema(BRIEF), panel.schema);
    assert.equal(app.library.draftSchema(ARP), null, 'not for another parser');
    // Another parser: the panel shows its draft's schema (none); the first
    // parser's stays in its draft.
    const bound = panel.schema;
    app.library.current = entryFor(app.files, ARP, 'model');
    panel.contextChanged();
    assert.equal(panel.schema, null);
    assert.equal(app.library.bindingChanges, 2, 'the switch says so');
    assert.deepEqual(app.library.draftSchema(BRIEF), bound);
    // Back: the panel shows it again.
    app.library.current = entryFor(app.files, BRIEF, 'model');
    panel.contextChanged();
    assert.deepEqual(panel.schema, bound);
    assert.equal(app.library.bindingChanges, 3);
    panel.unbindSchema();
    assert.equal(app.library.draftSchema(BRIEF), null, 'Unbind drops it from the draft');
    assert.equal(app.library.bindingChanges, 4, 'Unbind tells library mode');
});

/**
 * switchDuringInfer makes the panel's engine switch the open parser (and
 * tell the panel, as library mode does) while engineInferSchema is still
 * running, as a click on another parser would.
 */
function switchDuringInfer(app, panel, infer) {
    const real = panel.engine;
    panel.engine = Object.create(real);
    panel.engine.engineInferSchema = async (...args) => {
        const r = infer ? await infer(...args) : await real.engineInferSchema(...args);
        app.library.current = entryFor(app.files, ARP, 'model');
        panel.contextChanged();
        templateEditor.setValue(app.library.fileText(`${ARP}/template.ttp`));
        return r;
    };
}

test('a switch of parser while Infer schema runs drops the result: nothing lands on the new parser', async t => {
    const s = await setup(t, 'model');
    if (!s) return;
    const { app, panel } = s;
    switchDuringInfer(app, panel);
    const arpTemplate = app.library.fileText(`${ARP}/template.ttp`);
    await panel.inferSchema();
    assert.equal(templateEditor.getValue(), arpTemplate, 'the new parser\'s template is untouched');
    assert.equal(app.library.draftSchema(ARP), null, 'no schema in the new parser\'s draft');
    assert.equal(app.library.draftSchema(BRIEF), null, 'nor in the old one\'s');
    assert.equal(panel.schema, null, 'the panel shows the new parser\'s schema (none)');
    assert.ok(app.notes.some(n => /parser changed/i.test(n.msg)), JSON.stringify(app.notes));
});

test('a switch of parser while a multi-input Infer schema runs drops the result', async t => {
    const s = await setup(t, 'model');
    if (!s) return;
    const { app, panel } = s;
    const bound = { module: 'invented-mod', schema: 'module invented-mod {}' };
    switchDuringInfer(app, panel, async () => ({ result: { passed: true, module: bound.module, schema: bound.schema, template: '<group name="x">\n{{ a }}\n</group>' } }));
    const arpTemplate = app.library.fileText(`${ARP}/template.ttp`);
    await panel.inferMultiInputSchema(app.library.current);
    assert.equal(templateEditor.getValue(), arpTemplate, 'the new parser\'s template is untouched');
    assert.equal(app.library.draftSchema(ARP), null);
    assert.equal(app.library.draftSchema(BRIEF), null);
    assert.equal(panel.schema, null);
    assert.ok(app.notes.some(n => /parser changed/i.test(n.msg)), JSON.stringify(app.notes));
});

test('the panel fits prompts to the context window the model loaded with, and says which (#607)', async t => {
    const s = await setup(t, 'model');
    if (!s) return;
    const { panel } = s;
    assert.equal(panel.contextTokens(), 8192, 'before a load: the window it asks for');
    // A runner for the panel's model that fell back to the smaller window while it loaded.
    const runner = {
        modelId: 'Qwen2.5-Coder-3B-Instruct-q4f16_1-MLC', contextTokens: null, contextFallback: null,
        async load(progress) {
            progress({ progress: 0.5, text: 'Fetching' });
            assert.match(panel.ui.modelLine.textContent, /^Loading Qwen2.5-Coder-3B with a context window of 8192 tokens \(its cache takes about 300 MB of GPU memory; if that doesn't fit, it loads with 4096 tokens\): Fetching/);
            runner.contextTokens = 4096;
            runner.contextFallback = { wanted: 8192, reason: 'The WebGPU device was lost' };
        },
        async generate() {
            return '```ttp\n<group name="x">\n{{ a }}\n</group>\n```';
        },
        async unload() {},
    };
    await panel.useRunner(runner);
    assert.equal(panel.modelState, 'ready');
    assert.equal(panel.contextTokens(), 4096);
    assert.match(panel.ui.modelLine.textContent, /is loaded with a context window of 4096 tokens \(8192 didn't fit in GPU memory: The WebGPU device was lost\):/);

    // Another model's runner: the loading line names it, and one that reports no window has 4096.
    let line = '';
    const other = {
        modelId: 'local-coder-7b',
        async load(progress) {
            progress({ progress: 0.1, text: 'Connecting' });
            line = panel.ui.modelLine.textContent;
        },
        async generate() { return ''; },
        async unload() {},
    };
    await panel.useRunner(other);
    assert.equal(line, 'Loading local-coder-7b: Connecting');
    assert.equal(panel.contextTokens(), 4096);
    assert.match(panel.ui.modelLine.textContent, /^local-coder-7b is loaded with a context window of 4096 tokens: /);
});
