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
        templateEditor: fakeEditor(),
        inputEditor: fakeEditor(),
        outputEditor: fakeEditor(),
    };
    ctx.window = ctx;
    vm.createContext(ctx);
    vm.runInContext(`${fs.readFileSync(path.join(JS, 'app.js'), 'utf8')}\nwindow.GottpEditor = GottpEditor;`, ctx, { filename: 'app.js' });

    const app = Object.create(ctx.GottpEditor.prototype);
    const calls = { processed: 0, drawnColors: 0 };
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
        },
        setInputs(inputs) { this.state.inputs = { ...inputs }; },
        saveStateToStorage() {},
        refreshContextPanel() {},
        showNotification() {},
        updateYANGModulesList() {},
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
