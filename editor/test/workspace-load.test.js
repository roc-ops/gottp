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
function load(workspaces) {
    const ids = {};
    for (const id of ['source-maps-enabled', 'input-word-wrap', 'template-word-wrap', 'output-word-wrap']) {
        ids[id] = { checked: id === 'source-maps-enabled' };
    }
    const storage = new Map([['gottp_workspaces', JSON.stringify(workspaces)]]);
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
            setItem: (k, v) => storage.set(k, String(v)),
        },
        prompt: () => 'ws',
        wasmBridge: { loadYANGModule: async (name, content) => { loadedModules.push([name, content]); } },
        HighlightColors,
        EditorShell,
        EditorInputHints,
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
    return { ctx, app, ids, loadedModules, calls };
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

function hintEnv() {
    const env = load({});
    const hint = fakeEl('div');
    const text = fakeEl('span');
    hint.append(text);
    env.ids['input-hint'] = hint;
    env.ids['input-hint-text'] = text;
    env.ctx.document.createElement = fakeEl;
    let saved = 0;
    Object.assign(env.app, {
        inputTabs: { isSampleMode: () => false, names: () => ['r1', 'r2'] },
        saveStateToStorage() { saved++; },
    });
    env.app.state.inputs = { r1: 'R1#show ip route\n', r2: 'R2#show ip route\n' };
    return { ...env, hint, text, saved: () => saved };
}

test('The same-command hint points to the library\'s samples and offers only Dismiss, no Merge', () => {
    const env = hintEnv();
    env.app.updateInputHint();
    assert.equal(env.hint.hidden, false);
    assert.match(env.text.textContent, /^r1 and r2 look like captures of the same command\./);
    assert.match(env.text.textContent, /different commands or sources/);
    assert.match(env.text.textContent, /gottp sample add/);
    assert.doesNotMatch(env.text.textContent, /merge|#585/i);
    const buttons = env.hint.children.filter(c => c !== env.text);
    assert.deepEqual(buttons.map(b => b.textContent), ['Dismiss']);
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
