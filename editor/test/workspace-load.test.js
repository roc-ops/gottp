// Tests for loading a saved workspace (#574). File → Load workspace…
// (loadWorkspace, the prompt) and the Manage workspaces modal's Load
// (loadWorkspaceByName) restore the same state: the template, inputs,
// variables and lookups, the YANG modules, the source-map on/off setting,
// each theme's custom highlight colours (read at the workspace's
// optionsVersion) and word wrap. The real app.js runs in a vm context on a
// minimal fake DOM, with GottpEditor's own methods on a bare object. Run
// from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const JS = path.join(__dirname, '..', 'js');
const HighlightColors = require('../js/highlight-colors.js');
const EditorShell = require('../js/shell.js');
const EditorInputHints = require('../js/input-hints.js');
const EditorSamples = require('../js/samples.js');
const EditorInputs = require('../js/inputs.js');
const EditorProblems = require('../js/problems.js');

const YANG = 'module ex { namespace "urn:example:ex"; prefix ex; }\n';

/** The saved workspace both paths load: everything set away from the defaults. */
function savedWorkspace() {
    return {
        name: 'ws',
        template: '{{ name }} {{ state }}\n',
        inputs: { show_ports: 'ge-0/0/1 up\n' },
        variables: { site: 'lab' },
        lookups: { t: { a: 'b' } },
        yangModules: { ex: YANG },
        sourceMapsEnabled: false,
        sourceMapColorsByTheme: {
            dark: { matchHighlight: { color: '#112233', opacity: 50 } },
            light: { groupHighlight: { color: '#445566', opacity: 30 } },
        },
        optionsVersion: EditorShell.OPTIONS_VERSION,
        wordWrap: { input: true, template: false, output: true },
        timestamp: '2026-12-01T00:00:00.000Z',
    };
}

/** load runs app.js in a vm context with a fake page holding workspaces. */
function load(workspaces, shared) {
    const ids = {};
    for (const id of ['source-maps-enabled', 'input-word-wrap', 'template-word-wrap', 'output-word-wrap']) {
        ids[id] = { checked: id === 'source-maps-enabled' };
    }
    // shared: another tab's storage (one browser profile, several tabs).
    const storage = shared || new Map([['gottp_workspaces', JSON.stringify(workspaces)]]);
    const loadedModules = [];
    const fakeEditor = () => ({ value: '', options: {}, setValue(v) { this.value = v; }, updateOptions(o) { Object.assign(this.options, o); } });
    const ctx = {
        console,
        setTimeout,
        clearTimeout,
        document: {
            readyState: 'loading', // app.js waits for DOMContentLoaded: no GottpEditor of its own
            addEventListener: () => {},
            documentElement: { dataset: { theme: 'dark' } },
            getElementById: id => ids[id] || null,
        },
        localStorage: {
            getItem: k => (storage.has(k) ? storage.get(k) : null),
            setItem: (k, v) => {
                if (storage.failKeys && storage.failKeys.has(k)) {
                    const e = new Error('quota');
                    e.name = 'QuotaExceededError';
                    throw e;
                }
                storage.set(k, String(v));
            },
            removeItem: k => storage.delete(k),
        },
        prompt: () => 'ws',
        wasmBridge: { loadYANGModule: async (name, content) => { loadedModules.push([name, content]); } },
        HighlightColors,
        EditorShell,
        EditorInputHints,
        EditorSamples,
        EditorInputs,
        EditorProblems,
        templateEditor: fakeEditor(),
        inputEditor: fakeEditor(),
        outputEditor: fakeEditor(),
    };
    ctx.window = ctx;
    vm.createContext(ctx);
    vm.runInContext(`${fs.readFileSync(path.join(JS, 'app.js'), 'utf8')}\nwindow.GottpEditor = GottpEditor;`, ctx, { filename: 'app.js' });

    const app = Object.create(ctx.GottpEditor.prototype);
    const calls = { processed: 0, drawnColors: 0, notifications: [], renderedProblems: 0, inputViews: 0 };
    Object.assign(app, {
        state: {
            template: '',
            inputs: { Default_Input: '' },
            variables: null,
            lookups: {},
            yangModules: {},
            compiledTemplate: 'stale',
            sourceMapsEnabled: true,
            autoProcess: true,
            theme: 'dark',
            customColors: { dark: {}, light: {} },
            sourceMapColors: HighlightColors.effectiveColors({ dark: {}, light: {} }, 'dark'),
            lastResult: [{ stale: true }],
            lastSourceMap: { stale: true },
        },
        setInputs(inputs) { this.state.inputs = { ...inputs }; },
        saveStateToStorage() {},
        refreshContextPanel() {},
        showNotification(message, type) { calls.notifications.push([message, type]); },
        updateYANGModulesList() {},
        problemSources: { validationResults: { g: {} }, sourceMap: {}, inputs: { a: 'x' }, inputOrder: ['a', 'b'], compileError: null, macroMarkers: [] },
        renderProblems() { calls.renderedProblems++; },
        clearInputDecorations() {},
        updateInputViews() { calls.inputViews++; },
        updateSourceMapColors() { calls.drawnColors++; },
        process() { calls.processed++; },
    });
    return { ctx, app, ids, loadedModules, calls, storage };
}

/** restored is the state a load gave, in plain objects (vm objects aren't deepEqual's). */
function restored({ ctx, app, ids, loadedModules, calls }) {
    const plain = v => JSON.parse(JSON.stringify(v));
    return plain({
        template: app.state.template,
        templateEditor: ctx.templateEditor.value,
        inputs: app.state.inputs,
        variables: app.state.variables,
        lookups: app.state.lookups,
        yangModules: app.state.yangModules,
        loadedModules,
        compiledTemplate: app.state.compiledTemplate,
        sourceMapsEnabled: app.state.sourceMapsEnabled,
        sourceMapsCheckbox: ids['source-maps-enabled'].checked,
        customColors: app.state.customColors,
        sourceMapColors: app.state.sourceMapColors,
        wordWrap: [ids['input-word-wrap'].checked, ids['template-word-wrap'].checked, ids['output-word-wrap'].checked],
        wrapOptions: [ctx.inputEditor.options.wordWrap, ctx.templateEditor.options.wordWrap, ctx.outputEditor.options.wordWrap],
        drawnColors: calls.drawnColors > 0,
        processed: calls.processed,
    });
}

const PATHS = [
    ['File → Load workspace… (loadWorkspace)', app => app.loadWorkspace()],
    ['Manage workspaces → Load (loadWorkspaceByName)', app => app.loadWorkspaceByName('ws')],
];

for (const [label, run] of PATHS) {
    test(`${label} restores the whole workspace (#574)`, async () => {
        const env = load({ ws: savedWorkspace() });
        await run(env.app);
        const got = restored(env);
        assert.equal(got.template, '{{ name }} {{ state }}\n');
        assert.equal(got.templateEditor, '{{ name }} {{ state }}\n');
        assert.deepEqual(got.inputs, { show_ports: 'ge-0/0/1 up\n' });
        assert.deepEqual(got.variables, { site: 'lab' });
        assert.deepEqual(got.lookups, { t: { a: 'b' } });
        assert.equal(got.compiledTemplate, null);
        assert.deepEqual(got.yangModules, { ex: YANG }, 'YANG modules');
        assert.deepEqual(got.loadedModules, [['ex', YANG]], 'YANG modules loaded into the engine');
        assert.equal(got.sourceMapsEnabled, false, 'the source-map setting');
        assert.equal(got.sourceMapsCheckbox, false, 'the source-map checkbox');
        assert.deepEqual(got.customColors, {
            dark: { matchHighlight: { color: '#112233', opacity: 50 } },
            light: { groupHighlight: { color: '#445566', opacity: 30 } },
        }, 'each theme\'s custom colours');
        assert.deepEqual(got.sourceMapColors.matchHighlight, { color: '#112233', opacity: 50 }, 'the dark theme\'s colours drawn');
        assert.equal(got.drawnColors, true);
        assert.deepEqual(got.wordWrap, [true, false, true]);
        assert.deepEqual(got.wrapOptions, ['on', 'off', 'on']);
        assert.equal(got.processed, 1, 'auto-process runs once');
    });
}

test('both load paths give the same state, old-format colours included (#574)', async () => {
    // A v3 workspace: one set of colours (the dark theme's), no per-theme map.
    const legacy = savedWorkspace();
    delete legacy.sourceMapColorsByTheme;
    legacy.optionsVersion = 3;
    legacy.sourceMapColors = { matchHighlight: { color: '#abcdef', opacity: 40 } };
    for (const ws of [savedWorkspace(), legacy]) {
        const a = load({ ws });
        await PATHS[0][1](a.app);
        const b = load({ ws });
        await PATHS[1][1](b.app);
        assert.deepEqual(restored(a), restored(b));
    }
});

test('a workspace with no YANG modules clears the ones loaded before (#574)', async () => {
    for (const [label, run] of PATHS) {
        const ws = savedWorkspace();
        delete ws.yangModules;
        const env = load({ ws });
        env.app.state.yangModules = { old: YANG };
        await run(env.app);
        assert.deepEqual(JSON.parse(JSON.stringify(env.app.state.yangModules)), {}, label);
    }
});

test('loadWorkspace: a cancelled prompt or an unknown name loads nothing', async () => {
    const env = load({ ws: savedWorkspace() });
    env.ctx.prompt = () => null;
    await env.app.loadWorkspace();
    env.ctx.prompt = () => 'nope';
    await env.app.loadWorkspace();
    assert.equal(env.app.state.template, '');
    assert.equal(env.calls.processed, 0);
});

// ---- Import from file is the same load (#574 review) -----------------------

test('Export → Import gives the same state as Save → Load (#574 review)', async () => {
    // One page with a workspace loaded: what it exports and what it saves.
    const src = load({ ws: savedWorkspace() });
    await src.app.loadWorkspaceByName('ws');
    src.ctx.prompt = () => 'again';
    src.app.saveWorkspace();
    const saved = src.app.getWorkspaces().again;
    const exported = src.app.exportConfigData();
    for (const stale of [{}, { old: YANG }]) {
        const a = load({ again: saved });
        a.app.state.yangModules = { ...stale };
        await a.app.loadWorkspaceByName('again');
        const b = load({});
        b.app.state.yangModules = { ...stale };
        await b.app.importConfigText(JSON.stringify(exported));
        assert.deepEqual(restored(b), restored(a));
    }
});

test('Import: no YANG modules clears the loaded ones, and a missing template empties the template, as Load does', async () => {
    const cfg = savedWorkspace();
    delete cfg.yangModules;
    delete cfg.template;
    for (const run of [env => env.app.importConfigText(JSON.stringify(cfg)), env => env.app.loadWorkspaceByName('ws')]) {
        const env = load({ ws: cfg });
        env.app.state.yangModules = { old: YANG };
        env.app.state.template = 'old template';
        env.ctx.templateEditor.value = 'old template';
        await run(env);
        assert.deepEqual(JSON.parse(JSON.stringify(env.app.state.yangModules)), {});
        assert.equal(env.app.state.template, '');
        assert.equal(env.ctx.templateEditor.value, '');
    }
});

test('Import: a file that is not JSON fails with a notification and changes nothing', async () => {
    const env = load({});
    await env.app.importConfigText('{nope');
    assert.equal(env.calls.notifications.length, 1);
    assert.match(env.calls.notifications[0][0], /^Import failed/);
    assert.equal(env.calls.notifications[0][1], 'error');
    assert.equal(env.calls.processed, 0);
});

test('the load notification says when it cleared the YANG modules', async () => {
    const ws = savedWorkspace();
    delete ws.yangModules;
    const env = load({ ws });
    env.app.state.yangModules = { old: YANG };
    await env.app.loadWorkspaceByName('ws');
    assert.deepEqual(env.calls.notifications.at(-1), ['Workspace "ws" loaded (YANG modules cleared)', 'success']);
    const none = load({ ws });
    await none.app.loadWorkspaceByName('ws');
    assert.deepEqual(none.calls.notifications.at(-1), ['Workspace "ws" loaded', 'success'], 'nothing to clear');
    const imp = load({});
    imp.app.state.yangModules = { old: YANG };
    await imp.app.importConfigText(JSON.stringify(ws));
    assert.deepEqual(imp.calls.notifications.at(-1), ['Configuration imported (YANG modules cleared)', 'success']);
});

// ---- Stale results (#566 review) -------------------------------------------

test('loading a workspace clears the last output, Problems and the Output label', async () => {
    const env = load({ ws: savedWorkspace() });
    env.app.state.autoProcess = false;
    await env.app.loadWorkspaceByName('ws');
    const ps = env.app.problemSources;
    assert.equal(ps.inputOrder, null);
    assert.equal(ps.inputs, null);
    assert.equal(ps.sourceMap, null);
    assert.equal(ps.validationResults, null);
    assert.equal(env.app.state.lastResult, null);
    assert.equal(env.app.state.lastSourceMap, null);
    assert.ok(env.calls.renderedProblems > 0, 'Problems redrawn');
    assert.ok(env.calls.inputViews > 0, 'the Output label redrawn');
});

test('renaming or removing a parsed input clears the stale results; adding one does not', () => {
    for (const [label, next, cleared] of [
        ['rename', { b: 'x', c: 'y' }, true],
        ['remove', { a: 'x' }, true],
        ['add', { a: 'x', b: 'y', c: '' }, false],
    ]) {
        const env = load({});
        Object.assign(env.app, { updateStatusBar() {}, debounceProcess() {} });
        env.app.problemSources.inputs = { a: 'x', b: 'y' };
        env.app.problemSources.inputOrder = ['a', 'b'];
        env.app.onInputsChanged(next);
        assert.equal(env.app.problemSources.inputOrder === null, cleared, label);
        assert.equal(env.app.state.lastResult === null, cleared, label);
    }
});

test('a Problems chip for an input that no longer exists says so', () => {
    const env = load({});
    let revealed = 0;
    Object.assign(env.app, {
        inputTabs: { hasTab: n => n === 'a' },
        revealInput() { revealed++; },
    });
    env.app.jumpToChip({ kind: 'unmatched', input: 'gone', line: 3 }, { kind: 'input', input: 'gone' });
    assert.equal(revealed, 0);
    assert.equal(env.calls.notifications.length, 1);
    assert.match(env.calls.notifications[0][0], /"gone" no longer exists/);
    assert.equal(env.calls.notifications[0][1], 'warning');
    env.app.jumpToChip({ kind: 'unmatched', input: 'a', line: 3 }, { kind: 'input', input: 'a' });
    assert.equal(revealed, 1);
});

// ---- The same-command hint (#567): a hint only, with Dismiss ----------------

/** fakeEl is a minimal element: children, dataset, hidden, append, remove, click. */
function fakeEl(tag) {
    const el = {
        tagName: tag, children: [], dataset: {}, hidden: true, textContent: '', listeners: {}, parent: null,
        append(...kids) { for (const k of kids) { k.parent = el; el.children.push(k); } },
        remove() { if (el.parent) { el.parent.children = el.parent.children.filter(c => c !== el); } },
        addEventListener(type, fn) { el.listeners[type] = fn; },
        click() { el.listeners.click(); },
    };
    return el;
}

/**
 * fakeTabs is the part of InputTabs (js/inputs.js) app.js uses for the
 * scratch pad's inputs and samples, over a map of sample sets.
 */
function fakeTabs(sets, active) {
    const t = {
        sets: JSON.parse(JSON.stringify(sets)),
        active: active || Object.keys(sets)[0],
        isSampleMode: () => false,
        names: () => Object.keys(t.sets),
        activeName: () => t.active,
        hasTab: n => Object.prototype.hasOwnProperty.call(t.sets, n),
        hasSample: (i, smp) => t.hasTab(i) && t.sets[i].samples.some(x => x.name === smp),
        sampleCount: i => (t.hasTab(i) ? t.sets[i].samples.length : 0),
        sampleSets: () => JSON.parse(JSON.stringify(t.sets)),
        values: () => EditorSamples.selectedTexts(t.sets),
        setSets(next, a) {
            t.sets = JSON.parse(JSON.stringify(next));
            t.active = t.hasTab(a) ? a : Object.keys(t.sets)[0];
        },
        setCounts() {},
    };
    return t;
}

function hintEnv(shared) {
    const env = load({}, shared);
    const hint = fakeEl('div');
    const text = fakeEl('span');
    hint.append(text);
    env.ids['input-hint'] = hint;
    env.ids['input-hint-text'] = text;
    env.ctx.document.createElement = fakeEl;
    let saved = 0;
    Object.assign(env.app, {
        inputTabs: fakeTabs({ r1: EditorSamples.singleSet('R1#show ip route\n'), r2: EditorSamples.singleSet('R2#show ip route\n') }),
        saveStateToStorage() { saved++; },
    });
    env.app.state.inputs = { r1: 'R1#show ip route\n', r2: 'R2#show ip route\n' };
    return { ...env, hint, text, saved: () => saved };
}

test('The same-command hint offers to move the inputs into one input as samples, or Dismiss', () => {
    const env = hintEnv();
    env.app.updateInputHint();
    assert.equal(env.hint.hidden, false);
    assert.match(env.text.textContent, /^r1 and r2 look like captures of the same command\./);
    assert.match(env.text.textContent, /different commands or sources/);
    assert.match(env.text.textContent, /samples of one input, each parsed on its own/);
    const buttons = env.hint.children.filter(c => c !== env.text);
    assert.deepEqual(buttons.map(b => b.textContent), ['Move into r1 as samples', 'Dismiss']);
    assert.equal(typeof env.app.mergeSameCommandInputs, 'undefined');
});

test('Dismiss hides the same-command hint and keeps it dismissed', () => {
    const env = hintEnv();
    env.app.updateInputHint();
    env.hint.children.find(c => c.textContent === 'Dismiss').click();
    assert.equal(env.hint.hidden, true);
    assert.equal(env.saved(), 1);
    assert.ok(env.app.dismissedInputHints.has(EditorInputHints.groupKey(['r1', 'r2'])));
    // Still dismissed on the next redraw (as after a reload restores the set).
    env.app.updateInputHint();
    assert.equal(env.hint.hidden, true);
});

// ---- Sample sets (#585): the hint's move, Undo, the workspace format ----------

test('Move into samples is lossless and undoable: each capture one sample, text unchanged; Undo puts the inputs back exactly', () => {
    const env = hintEnv();
    const version = EditorSamples.singleSet('Cisco IOS Software\n');
    env.app.inputTabs.setSets({ r1: env.app.inputTabs.sets.r1, version, r2: env.app.inputTabs.sets.r2 }, 'version');
    env.app.state.inputs = env.app.inputTabs.values();
    env.app.state.template = '<group name="routes">\n{{ x }}\n</group>\n';
    const before = env.app.inputTabs.sampleSets();
    env.app.updateInputHint();
    env.hint.children.find(c => c.textContent === 'Move into r1 as samples').click();
    const after = env.app.inputTabs.sampleSets();
    assert.deepEqual(Object.keys(after), ['r1', 'version']);
    assert.deepEqual(after.r1.samples.map(s => [s.name, s.text]), [['r1', 'R1#show ip route\n'], ['r2', 'R2#show ip route\n']]);
    assert.deepEqual(after.version, JSON.parse(JSON.stringify(version)));
    assert.equal(env.app.inputTabs.activeName(), 'r1');
    assert.deepEqual(JSON.parse(JSON.stringify(env.app.state.inputs)), { r1: 'R1#show ip route\n', version: 'Cisco IOS Software\n' });
    assert.equal(env.calls.processed, 1, 'the checks run again');
    // The hint now says what moved and offers Undo.
    assert.match(env.text.textContent, /^Moved r2 into r1 as samples \(r2\), each capture's text unchanged/);
    assert.deepEqual(env.hint.children.filter(c => c !== env.text).map(b => b.textContent), ['Undo', 'OK']);
    env.hint.children.find(c => c.textContent === 'Undo').click();
    assert.deepEqual(env.app.inputTabs.sampleSets(), before, 'Undo restores every input, sample and text');
    assert.equal(env.app.inputTabs.activeName(), 'version');
    assert.equal(env.app.sampleMove, null);
    // The hint offers the move again.
    assert.deepEqual(env.hint.children.filter(c => c !== env.text).map(b => b.textContent), ['Move into r1 as samples', 'Dismiss']);
});

test('Move into samples: an edit since takes Undo away (Undo would lose it); a template routing a moved input is warned about', () => {
    const env = hintEnv();
    env.app.state.template = '<group name="a" input="r2">\n{{ x }}\n</group>\n';
    env.app.updateInputHint();
    env.hint.children.find(c => c.textContent === 'Move into r1 as samples').click();
    assert.ok(env.app.sampleMove);
    assert.match(env.calls.notifications.at(-1)[0], /still routes input="r2", which is now samples of r1/);
    assert.equal(env.calls.notifications.at(-1)[1], 'warning');
    assert.equal(env.app.state.template, '<group name="a" input="r2">\n{{ x }}\n</group>\n', 'the template is not changed');
    // Typing in the shown sample.
    env.app.inputTabs.activeKey = () => 'r1';
    env.app.library = null;
    env.ctx.inputEditor.getValue = () => 'R1#show ip route\nedited\n';
    env.app.onInputChange();
    assert.equal(env.app.sampleMove, null);
    env.app.undoSampleMove(); // nothing to undo
    assert.deepEqual(Object.keys(env.app.inputTabs.sampleSets()), ['r1']);
});

test('Save workspace writes each input\'s samples (inputs: the shown ones, for older pages); both load paths give them back; an old workspace is one sample per input', async () => {
    const env = load({});
    const sets = { routes: { samples: [{ name: 'r1', text: 'R1#show ip route\n' }, { name: 'r2', text: 'R2#show ip route\n' }], active: 1 }, version: EditorSamples.singleSet('v\n') };
    env.app.inputTabs = fakeTabs(sets);
    env.app.state.inputs = env.app.inputTabs.values();
    const snap = JSON.parse(JSON.stringify(env.app.workspaceSnapshot()));
    assert.deepEqual(snap.inputs, { routes: 'R2#show ip route\n', version: 'v\n' });
    assert.deepEqual(snap.inputSamples, { routes: { samples: [{ name: 'r1', text: 'R1#show ip route\n' }, { name: 'r2', text: null }], active: 1 } });
    for (const [, run] of PATHS) {
        const e = load({ ws: Object.assign(savedWorkspace(), { inputs: snap.inputs, inputSamples: snap.inputSamples }) });
        const got = [];
        e.app.setInputs = (inputs, active, inputSamples) => got.push(JSON.parse(JSON.stringify([inputs, inputSamples === undefined ? null : inputSamples])));
        e.app.clearResults = () => {};
        await run(e.app);
        assert.deepEqual(got, [[snap.inputs, snap.inputSamples]]);
        assert.deepEqual(JSON.parse(JSON.stringify(EditorSamples.setsFromSaved(got[0][0], got[0][1]))), sets);
    }
    // A workspace from before #585.
    const old = load({ ws: savedWorkspace() });
    const got = [];
    old.app.setInputs = (inputs, active, inputSamples) => got.push([inputs, inputSamples]);
    old.app.clearResults = () => {};
    await old.app.loadWorkspaceByName('ws');
    assert.equal(got[0][1], undefined);
    assert.deepEqual(JSON.parse(JSON.stringify(EditorSamples.setsFromSaved(got[0][0], got[0][1]))), { show_ports: EditorSamples.singleSet('ge-0/0/1 up\n') });
});

test('Process parses each other sample of an input on its own, with its own output and problems (real engine)', async (t) => {
    const { engine } = require('./engine.js');
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const env = load({});
    env.ctx.wasmBridge = bridge;
    const R1 = 'S 192.0.2.0/24 via 198.51.100.1\n';
    const R2 = 'S 198.51.100.0/24 via 192.0.2.1\nC 203.0.113.0/24 is directly connected\n';
    env.app.inputTabs = fakeTabs({
        routes: { samples: [{ name: 'r1', text: R1 }, { name: 'r2', text: R2 }], active: 0 },
        version: EditorSamples.singleSet('Version 9.0\n'),
    });
    env.app.state.template = '<group name="routes*">\n{{ code }} {{ prefix }} via {{ nexthop }}\n</group>\n';
    const compiled = await bridge.compileTemplate(env.app.state.template);
    env.app.state.compiledTemplate = compiled.compiledJSON || compiled;
    env.app.state.templateCacheKey = compiled.cacheKey || env.app.state.template;
    env.app.state.sourceMapsEnabled = true;
    const inputs = env.app.inputTabs.values();
    const r = await env.app.parseOtherSamples(inputs, null, null, null);
    assert.deepEqual(JSON.parse(JSON.stringify(r.shown)), { routes: 'r1' });
    assert.equal(r.runs.length, 1);
    const run = r.runs[0];
    assert.deepEqual([run.input, run.sample, run.error], ['routes', 'r2', '']);
    assert.equal(run.inputs.routes, R2, 'the sample\'s own text, under its input\'s name');
    assert.equal(run.inputs.version, 'Version 9.0\n', 'the other inputs as shown');
    assert.match(JSON.stringify(run.output), /198\.51\.100\.0\/24/, 'its own output');
    assert.doesNotMatch(JSON.stringify(run.output), /192\.0\.2\.0\/24/);
    const rows = EditorProblems.collectProblems({ sampleRuns: r.runs, shownSamples: r.shown }).filter(p => p.kind === 'unmatched');
    assert.deepEqual(rows.map(p => [p.input, p.sample, p.line]), [['routes', 'r2', 2]]);
    // A library's samples are the library's to check: none here.
    env.app.inputTabs.isSampleMode = () => true;
    assert.equal((await env.app.parseOtherSamples(inputs, null, null, null)).runs.length, 0);
});

// ---- #585 review S1: samples an older page dropped are offered back -------------

/**
 * s1Env is a page with the real saveStateToStorage, and reload() as a
 * reload: the inputs from gottp_state, then the restore offer.
 */
function s1Env(sets, shared) {
    const env = hintEnv(shared);
    delete env.app.saveStateToStorage; // the real one
    env.app.library = null;
    env.app.inputTabs = fakeTabs(sets);
    env.app.state.inputs = env.app.inputTabs.values();
    const KEY = env.ctx.GottpEditor.SAMPLES_BACKUP_KEY;
    const save = () => env.app.saveStateToStorage();
    const reload = () => {
        const state = JSON.parse(env.storage.get('gottp_state'));
        env.app.sampleRestore = null;
        env.app.inputTabs = fakeTabs(EditorSamples.setsFromSaved(EditorInputs.normalizeSavedInputs(state.inputs), state.inputSamples));
        env.app.state.inputs = env.app.inputTabs.values();
        env.app.offerSampleRestore(state);
    };
    /** olderPageSaves is a page from before #585 saving the scratch pad: inputs only. */
    const olderPageSaves = (inputs) => env.storage.set('gottp_state', JSON.stringify({ template: '', inputs }));
    const backup = () => JSON.parse(env.storage.get(KEY) || 'null');
    const buttons = () => env.hint.children.filter(c => c !== env.text).map(b => b.textContent);
    return Object.assign(env, { save, reload, olderPageSaves, backup, buttons, KEY });
}

const ROUTES = { samples: [{ name: 'r1', text: 'R1#show ip route\n' }, { name: 'r2', text: 'R2#show ip route\n' }], active: 1 };
const V = EditorSamples.singleSet('Version 9.0\n');

test('S1a: an older page edits the shown sample and saves: the samples are offered, and survive a keystroke before the answer', () => {
    const env = s1Env({ routes: ROUTES, v: V });
    env.save();
    assert.ok(JSON.parse(env.storage.get('gottp_state')).samplesStamp);
    env.olderPageSaves({ routes: 'R2#show ip route\nedited there\n', v: 'Version 9.0\n' });
    env.reload();
    assert.match(env.text.textContent, /The samples of routes \(2 samples\) were left out/);
    assert.match(env.text.textContent, /Restore adds them to routes, which keeps its current samples and shown text/);
    assert.deepEqual(env.buttons(), ['Restore', 'Discard']);
    // One keystroke (a save) before answering: the backup still holds them.
    env.save();
    assert.deepEqual(env.backup().pending.routes.samples, ROUTES.samples);
    // And after another reload, they are still offered.
    env.reload();
    assert.deepEqual(env.app.sampleRestore.offers.map(o => o.from), ['routes']);
    env.hint.children.find(c => c.textContent === 'Restore').click();
    const got = env.app.inputTabs.sampleSets().routes;
    // Restore adds the backed-up samples after the live one (round 3, B2).
    assert.deepEqual(got.samples.map(x => x.text), ['R2#show ip route\nedited there\n', 'R1#show ip route\n', 'R2#show ip route\n']);
    assert.equal(got.samples[got.active].text, 'R2#show ip route\nedited there\n', 'the current text is the shown sample');
    assert.deepEqual(env.backup().pending, {});
    assert.equal(env.backup().inputs.routes.samples.length, 3);
});

test('S1a: an older page renames the input: its samples are offered as a new input of the old name, not dropped', () => {
    const env = s1Env({ routes: ROUTES });
    env.save();
    env.olderPageSaves({ r_table: 'R2#show ip route\n' });
    env.reload();
    assert.match(env.text.textContent, /routes was renamed or deleted there: they come back as a new input of that name/);
    env.save();
    assert.ok(env.backup().pending.routes);
    env.hint.children.find(c => c.textContent === 'Restore').click();
    assert.deepEqual(Object.keys(env.app.inputTabs.sampleSets()), ['r_table', 'routes']);
    assert.deepEqual(env.app.inputTabs.sampleSets().routes, JSON.parse(JSON.stringify(ROUTES)));
});

test('S1b: another input gaining samples while the offer is open doesn\'t hide it or drop it', () => {
    const env = s1Env({ routes: ROUTES, v: V });
    env.save();
    env.olderPageSaves({ routes: 'R2#show ip route\n', v: 'Version 9.0\n' });
    env.reload();
    assert.ok(env.app.sampleRestore);
    // Add sample on v, then save and reload.
    env.app.inputTabs.setSets(Object.assign(env.app.inputTabs.sampleSets(), { v: { samples: [V.samples[0], { name: 'sample-2', text: 'Version 9.1\n' }], active: 0 } }), 'v');
    env.save();
    assert.deepEqual([Object.keys(env.backup().inputs), Object.keys(env.backup().pending)], [['v'], ['routes']]);
    env.reload();
    assert.deepEqual(env.app.sampleRestore.offers.map(o => o.from), ['routes']);
});

test('S1: no offer when this page saved last; Discard forgets only what it was asked about', () => {
    const env = s1Env({ routes: ROUTES });
    env.save();
    // This page itself takes routes down to one sample: its own choice.
    env.app.inputTabs.setSets({ routes: EditorSamples.singleSet('R2#show ip route\n') });
    env.save();
    env.reload();
    assert.equal(env.app.sampleRestore, null);
    assert.equal(env.hint.hidden, true);
    // An older page drops them; Discard answers.
    const again = s1Env({ routes: ROUTES });
    again.save();
    again.olderPageSaves({ routes: 'R2#show ip route\n' });
    again.reload();
    again.hint.children.find(c => c.textContent === 'Discard').click();
    assert.equal(again.app.sampleRestore, null);
    assert.deepEqual(again.backup().pending, {});
    again.reload();
    assert.equal(again.app.sampleRestore, null, 'answered: not offered again');
    assert.equal(again.app.inputTabs.sampleCount('routes'), 1);
    // A backup that can't be read is ignored.
    again.storage.set(again.KEY, '{not json');
    again.reload();
    assert.equal(again.app.sampleRestore, null);
});

// ---- #585 review round 3 (S1 backup) ------------------------------------------------

const R3 = { samples: [{ name: 'a', text: 'A\n' }, { name: 'b', text: 'B\n' }, { name: 'c', text: 'C\n' }], active: 0 };

test('R3 B1: Add sample on the input before answering doesn\'t drop the offer; b and c are still offered after a reload', () => {
    const env = s1Env({ r1: R3 });
    env.save();
    env.olderPageSaves({ r1: 'A edited\n' });
    env.reload();
    assert.ok(env.app.sampleRestore);
    env.app.inputTabs.setSets({ r1: { samples: [{ name: 'sample-1', text: 'A edited\n' }, { name: 'sample-2', text: '' }], active: 1 } }, 'r1');
    env.save();
    assert.deepEqual(Object.keys(env.backup().pending), ['r1']);
    env.reload();
    assert.deepEqual(env.app.sampleRestore.offers.map(o => o.from), ['r1']);
    env.hint.children.find(c => c.textContent === 'Restore').click();
    assert.deepEqual(env.app.inputTabs.sampleSets().r1.samples.map(x => x.text), ['A edited\n', '', 'A\n', 'B\n', 'C\n'], 'every live sample kept, b and c back');
});

test('R3 B3: a renamed input\'s samples never merge into a new, unrelated input of that name; the bar says where they go', () => {
    const env = s1Env({ r1: R3 });
    env.save();
    env.olderPageSaves({ routes: 'A\n' });
    env.reload();
    // The person makes a new r1 before answering.
    env.app.inputTabs.setSets(Object.assign(env.app.inputTabs.sampleSets(), { r1: EditorSamples.singleSet('unrelated\n') }), 'r1');
    env.app.state.inputs = env.app.inputTabs.values();
    env.save();
    env.reload();
    assert.match(env.text.textContent, /come back as a new input, r1-restored/);
    assert.doesNotMatch(env.text.textContent, /edited there/);
    env.hint.children.find(c => c.textContent === 'Restore').click();
    const sets = env.app.inputTabs.sampleSets();
    assert.deepEqual(Object.keys(sets), ['routes', 'r1', 'r1-restored']);
    assert.deepEqual(sets.r1.samples.map(x => x.text), ['unrelated\n']);
    assert.deepEqual(sets['r1-restored'].samples.map(x => x.text), ['A\n', 'B\n', 'C\n']);
});

test('R3 B4/N1: gottp_state is written first; a backup that doesn\'t fit says so once and keeps the earlier stamp', () => {
    const env = s1Env({ r1: R3 });
    env.save();
    const stamp = JSON.parse(env.storage.get('gottp_state')).samplesStamp;
    assert.ok(stamp);
    env.storage.failKeys = new Set([env.KEY]);
    env.app.state.template = 'newest edit';
    env.app.inputTabs.setSets({ r1: EditorSamples.singleSet('A\n') }, 'r1');
    env.calls.notifications.length = 0;
    env.save();
    env.save();
    const state = JSON.parse(env.storage.get('gottp_state'));
    assert.equal(state.template, 'newest edit', 'the newest edits are saved');
    assert.equal(state.samplesStamp, stamp, 'the earlier stamp: what was deleted on purpose isn\'t offered back');
    const notes = env.calls.notifications.filter(n => /older versions of the editor/.test(n[0]));
    assert.equal(notes.length, 1, 'said once');
    env.reload();
    assert.equal(env.app.sampleRestore, null);
    // gottp_state itself failing: no backup is written either.
    env.storage.failKeys = new Set(['gottp_state']);
    const before = env.storage.get(env.KEY);
    env.app.inputTabs.setSets({ r1: R3 }, 'r1');
    env.save();
    assert.equal(env.storage.get(env.KEY), before);
});

test('R3 N2: pending samples over the budget are kept, and the bar says they are waiting to be answered', () => {
    const env = s1Env({ r1: R3 });
    env.save();
    env.olderPageSaves({ r1: 'A edited\n' });
    const budget = env.ctx.GottpEditor.SAMPLES_PENDING_BUDGET;
    env.ctx.GottpEditor.SAMPLES_PENDING_BUDGET = 4;
    try {
        env.reload();
        assert.match(env.text.textContent, /take a lot of this browser's storage \(6 characters waiting\): answer this/);
        env.save();
        assert.deepEqual(Object.keys(env.backup().pending), ['r1'], 'kept, not dropped');
    } finally {
        env.ctx.GottpEditor.SAMPLES_PENDING_BUDGET = budget;
    }
});

// ---- #585 review round 5: two tabs ----------------------------------------------------

test('R5 B1: two tabs show the offer; one restores, the other saves an edit: the samples are still kept and offered', () => {
    const t1 = s1Env({ r1: { samples: [{ name: 'a', text: 'A\n' }, { name: 'b', text: 'B\n' }], active: 0 } });
    t1.save();
    t1.olderPageSaves({ r1: 'A\n' });
    const t2 = s1Env({ r1: EditorSamples.singleSet('A\n') }, t1.storage);
    t1.reload();
    t2.reload();
    assert.ok(t1.app.sampleRestore && t2.app.sampleRestore, 'both tabs show the offer');
    // Tab 1 restores: its state holds B; the pending entry goes.
    t1.hint.children.find(c => c.textContent === 'Restore').click();
    assert.deepEqual(t1.backup().pending, {});
    // Tab 2, still showing the offer, saves an edit: its r1 is {A}.
    t2.save();
    const state = JSON.parse(t1.storage.get('gottp_state'));
    assert.equal(JSON.stringify(state).includes('B\\n'), false, 'the state has no B now');
    assert.deepEqual(t1.backup().pending.r1.samples.map(x => x.text), ['A\n', 'B\n'], 'tab 2 kept its own unanswered offer');
    // A reload offers B again.
    t1.reload();
    assert.deepEqual(t1.app.sampleRestore.offers.map(o => o.from), ['r1']);
});

/**
 * The backup invariant, over the real app code (#585 review round 5): two
 * new-page tabs (s1Env, sharing one storage) and older pages (which write
 * gottp_state with inputs only, as a page from before #585 does) make
 * random moves: new-page add sample, save, reload, Restore, Discard,
 * deliberate delete and Move into samples; older-page edit, rename,
 * delete input, Clear all and workspace load. The protected texts are
 * the non-empty texts a new page backed up (an input's several samples),
 * and every text offered and not answered (waiting in the backup, or
 * shown in a tab's bar) until a new page saves it live again. New-page tabs are last save wins with each
 * other, as the whole scratch pad always was: a tab's save replaces what
 * the other tab backed up, except what is offered and unanswered. After
 * each move, every protected text is still in storage (gottp_state, the
 * backup's inputs or pending) or in an open tab (live, or in its bar's
 * unanswered offer, which its next save writes back). Discard answers
 * its texts in every tab. A deliberate delete is never offered back.
 */
test('R5 invariant: over random moves of two tabs and older pages, nothing backed up is lost unanswered, and a deliberate delete is never offered back', () => {
    let seed = 987; // reaches the answerPending case (round 5) at run 913
    // mulberry32: 32-bit integer steps, so every bit is used (a float LCG
    // loses its low bits and would repeat the same few moves).
    const rnd = (n) => {
        seed = (seed + 0x6D2B79F5) | 0;
        let x = Math.imul(seed ^ (seed >>> 15), 1 | seed);
        x = (x + Math.imul(x ^ (x >>> 7), 61 | x)) ^ x;
        return ((x ^ (x >>> 14)) >>> 0) % n;
    };
    const textsOfSets = sets => Object.values(sets).flatMap(s => s.samples.map(x => x.text));
    for (let run = 0; run < 2000; run++) {
        let k = 0;
        const fresh = () => `t${run}-${k++}\n`;
        const t1 = s1Env({ r1: { samples: [{ name: 'a', text: fresh() }, { name: 'b', text: fresh() }], active: 0 }, r2: EditorSamples.singleSet(fresh()) });
        const t2 = s1Env({ r1: EditorSamples.singleSet('x\n') }, t1.storage);
        const tabs = [t1, t2];
        t1.save();
        t2.reload();
        const tracked = new Set();
        const answered = new Set(); // discarded: answered, in every tab
        const released = new Set(); // saved live by a new page since it was last backed up
        const offersOf = t => (t.app.sampleRestore ? t.app.sampleRestore.offers : []);
        const state = () => JSON.parse(t1.storage.get('gottp_state'));
        const olderWrites = (fn) => {
            const ins = Object.assign({}, EditorInputs.normalizeSavedInputs(state().inputs));
            t1.storage.set('gottp_state', JSON.stringify({ template: '', inputs: fn(ins) }));
        };
        for (let step = 0; step < 20; step++) {
            const t = tabs[rnd(2)];
            const sets = t.app.inputTabs.sampleSets();
            const names = Object.keys(sets);
            const name = names[rnd(names.length)];
            const op = rnd(12);
            let what = '';
            let newSave = false;
            if (op === 0) {
                what = 'add sample';
                newSave = true;
                sets[name].samples.push({ name: `n${k}`, text: fresh() });
                t.app.inputTabs.setSets(sets, name);
                t.save();
            } else if (op === 1) {
                what = 'save';
                newSave = true;
                t.save();
            } else if (op === 2) {
                what = 'reload';
                t.reload();
            } else if (op === 3 && t.app.sampleRestore) {
                what = 'Restore';
                newSave = true;
                t.app.restoreSamples(true);
            } else if (op === 4 && t.app.sampleRestore) {
                what = 'Discard';
                newSave = true;
                offersOf(t).forEach(o => o.samples.forEach(x => { tracked.delete(x.text); answered.add(x.text); }));
                t.app.restoreSamples(false);
            } else if (op === 5) {
                // A deliberate delete of a text held nowhere else: never offered back.
                const s = sets[name];
                const elsewhere = new Set(tabs.flatMap(x => (x === t ? [] : textsOfSets(x.app.inputTabs.sampleSets())))
                    .concat(tabs.flatMap(x => offersOf(x).flatMap(o => o.samples.map(y => y.text))))
                    .concat(Object.values((t1.backup() && t1.backup().pending) || {}).flatMap(e => e.samples.map(y => y.text))));
                const i = s.samples.findIndex((x, j) => j !== s.active && !elsewhere.has(x.text) && textsOfSets(sets).filter(y => y === x.text).length === 1);
                if (s.samples.length > 1 && i >= 0) {
                    what = 'delete on purpose';
                    newSave = true;
                    const gone = s.samples[i].text;
                    s.samples.splice(i, 1);
                    if (s.active > i) s.active--;
                    t.app.inputTabs.setSets(sets, name);
                    t.save();
                    tracked.delete(gone);
                    t.reload();
                    const offered = offersOf(t).some(o => o.samples.some(x => x.text === gone));
                    assert.equal(offered, false, `run ${run} step ${step}: ${JSON.stringify(gone)}, deleted on purpose, was offered back`);
                }
            } else if (op === 6 && names.length >= 2) {
                what = 'Move into samples';
                newSave = true;
                t.app.moveIntoSamples(names.slice(0, 2));
                t.save();
            } else if (op === 7) {
                what = 'older: edit';
                olderWrites(ins => { const n = Object.keys(ins)[rnd(Object.keys(ins).length)]; ins[n] = fresh(); return ins; });
            } else if (op === 8) {
                what = 'older: rename';
                olderWrites(ins => { const o = {}; const ks = Object.keys(ins); const r = ks[rnd(ks.length)]; for (const n of ks) o[n === r ? `${n}x` : n] = ins[n]; return o; });
            } else if (op === 9) {
                what = 'older: delete input';
                olderWrites(ins => { const ks = Object.keys(ins); if (ks.length > 1) delete ins[ks[rnd(ks.length)]]; return ins; });
            } else if (op === 10) {
                what = 'older: Clear all';
                olderWrites(() => ({ Default_Input: '' }));
            } else if (op === 11) {
                what = 'older: load workspace';
                olderWrites(() => ({ [`ws${k}`]: fresh() }));
            }
            const b = t1.backup();
            const textsOf = part => Object.values((b && b[part]) || {}).flatMap(e => e.samples.map(x => x.text)).filter(Boolean);
            const offered = new Set(tabs.flatMap(x => offersOf(x).flatMap(o => o.samples.map(y => y.text))).concat(textsOf('pending')));
            const saved = new Set();
            const st0 = state();
            Object.values(st0.inputs || {}).forEach(x => saved.add(x));
            Object.values(st0.inputSamples || {}).forEach(e => e.samples.forEach(x => typeof x.text === 'string' && saved.add(x.text)));
            if (newSave) {
                // A new page saved: it keeps what it backed up and what is
                // offered and unanswered, unless this save holds it live: then
                // it is the page's own text again (as a plain input, an older
                // page may delete it, as before #585), released until it is
                // backed up again. (Restore in one tab and a save in the other
                // that still shows the offer: the R5 B1 test above.)
                for (const text of [...tracked]) {
                    if (!offered.has(text) || saved.has(text)) {
                        tracked.delete(text);
                        released.add(text);
                    }
                }
            }
            textsOf('inputs').forEach(x => { tracked.add(x); released.delete(x); });
            offered.forEach(x => x && !answered.has(x) && !released.has(x) && tracked.add(x));
            const reach = new Set();
            const st = state();
            Object.values(st.inputs || {}).forEach(x => reach.add(x));
            Object.values(st.inputSamples || {}).forEach(e => e.samples.forEach(x => typeof x.text === 'string' && reach.add(x.text)));
            for (const part of ['inputs', 'pending']) {
                Object.values((b && b[part]) || {}).forEach(e => e.samples.forEach(x => reach.add(x.text)));
            }
            // An open tab's samples and its bar's unanswered offers (its next
            // save writes them back) are reachable.
            tabs.forEach(x => textsOfSets(x.app.inputTabs.sampleSets()).forEach(y => reach.add(y)));
            tabs.forEach(x => offersOf(x).forEach(o => o.samples.forEach(y => reach.add(y.text))));
            for (const text of tracked) {
                assert.ok(reach.has(text), `run ${run} step ${step} (${what}): ${JSON.stringify(text)} was lost unanswered`);
            }
        }
    }
});
