// Tests for editor/js/webmcp.js (#609): feature detection, registration
// through a fake modelContext, and each tool's execute against a fake page
// state over the real engine (the built gottp.wasm, loaded by ./engine.js),
// with the sample guard blocking text that may identify a real network.
// Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const W = require('../js/webmcp.js');
const { engine } = require('./engine.js');

/** withEngine runs fn with the real engine, or skips the test with the reason. */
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

// Documentation-range addresses: the guard never flags them.
const CLEAN = 'Interface Gi0/1 is up\n  Internet address is 192.0.2.1/24\n  MTU 1500 bytes\n';
const CLEAN2 = 'Interface Gi0/2 is down\n  Internet address is 198.51.100.7/24\n  MTU 9000 bytes\n';
// A private address: real-looking, so the guard flags it.
const REAL_IP = '10.20.30.40';
const LEAKY = `Interface Gi0/3 is up\n  Internet address is ${REAL_IP}/24\n  MTU 1500 bytes\n`;

const PASSING = [
    '<group name="interfaces*">',
    'Interface {{ name }} is {{ state }}',
    '  Internet address is {{ address | PREFIX }}',
    '  MTU {{ mtu | to_int }} bytes',
    '</group>',
].join('\n');
const FAILING = [
    '<group name="interfaces*">',
    'Interface {{ name }} is {{ state }}',
    '</group>',
].join('\n');

/**
 * fakePage is the page-state interface app.js provides, over plain data:
 * the scratch pad's inputs ({name: text}) unless opts.library gives the
 * library's files and each input's path.
 */
function fakePage(bridge, inputs, opts = {}) {
    const st = { inputs: Object.assign({}, inputs), template: opts.template || '', edits: [], doc: opts.doc || null, processed: 0 };
    const page = {
        st,
        engine: bridge,
        context: () => (opts.library ? { mode: 'library', parser: 'ios/15.1/show_interfaces', platform: 'ios', software_version: '15.1', command: 'show interfaces' } : { mode: 'scratch' }),
        inputs: () => Object.entries(st.inputs).map(([name, text]) => Object.assign({ name, text }, opts.library ? { path: opts.library.paths[name] } : {})),
        guardFiles: () => (opts.library ? Object.assign({}, opts.library.files) : null),
        template: () => st.template,
        setTemplate: t => { st.template = t; st.edits.push(t); },
        checkSource: () => {
            const entries = Object.entries(st.inputs).filter(([, t]) => t.trim() !== '');
            if (entries.length === 0) return { error: 'Type or paste CLI output into an input first.' };
            const samples = gc.normalizeSamples(entries.map(([name, text]) => ({ name, text })));
            const inputOf = {};
            samples.forEach((s, i) => { inputOf[s.name] = entries[i][0]; });
            return { samples, inputOf, check: { samples } };
        },
        results: async () => {
            st.processed++;
            return { output: [{ fake: 'output' }], error: '', inputs: Object.keys(st.inputs) };
        },
        referenceDoc: () => st.doc,
    };
    return page;
}

/** tools maps each tool by name. */
function toolsOf(page, guard) {
    const out = {};
    for (const t of W.buildTools(page, guard || new W.Guard(page))) out[t.name] = t;
    return out;
}

/** fakeModelContext records registrations and drops a tool when its signal aborts. */
function fakeModelContext() {
    const mc = {
        tools: new Map(),
        async registerTool(tool, options) {
            if (mc.tools.has(tool.name)) throw new Error(`duplicate tool ${tool.name}`);
            mc.tools.set(tool.name, tool);
            if (options && options.signal) {
                options.signal.addEventListener('abort', () => mc.tools.delete(tool.name));
            }
        },
    };
    return mc;
}

const NAMES = ['check_template', 'get_results', 'get_template', 'heuristic_draft', 'list_inputs', 'read_input', 'read_reference_doc', 'set_template'];

// ---- Feature detection and registration -----------------------------------

test('no modelContext: turning WebMCP on registers nothing and throws nothing', async () => {
    for (const env of [{}, { document: {}, navigator: {} }, { document: { modelContext: {} } }]) {
        assert.equal(W.modelContextOf(env), null);
        let changes = 0;
        const c = new W.Controller(env, fakePage(null, {}), { onChange: () => changes++ });
        assert.equal(c.available(), false);
        assert.deepEqual(await c.enable(), []);
        assert.match(c.statusText(), /no WebMCP/);
        c.disable();
        assert.equal(c.statusText(), '');
        assert.ok(changes >= 2);
    }
});

test('document.modelContext is preferred, navigator.modelContext is the fallback', () => {
    const d = fakeModelContext();
    const n = fakeModelContext();
    assert.equal(W.modelContextOf({ document: { modelContext: d }, navigator: { modelContext: n } }), d);
    assert.equal(W.modelContextOf({ document: {}, navigator: { modelContext: n } }), n);
});

test('enable registers every tool with a valid name; disable unregisters them by the signal', async () => {
    const mc = fakeModelContext();
    const c = new W.Controller({ document: { modelContext: mc } }, fakePage(null, {}));
    assert.deepEqual((await c.enable()).sort(), NAMES);
    assert.deepEqual([...mc.tools.keys()].sort(), NAMES);
    for (const t of mc.tools.values()) {
        assert.match(t.name, /^[A-Za-z0-9_.-]{1,128}$/);
        assert.ok(t.description.length > 40, t.name);
        assert.equal(t.inputSchema.type, 'object', t.name);
        assert.equal(typeof t.execute, 'function');
    }
    assert.match(c.statusText(), /8 tools offered; no agent has called one yet/);
    c.disable();
    assert.equal(mc.tools.size, 0);
    // On again: registered afresh, no duplicate.
    assert.equal((await c.enable()).length, 8);
    c.disable();
});

test('an old build\'s unregisterTool is called too, and a refused tool is reported', async () => {
    const mc = fakeModelContext();
    const gone = [];
    mc.unregisterTool = n => { gone.push(n); mc.tools.delete(n); };
    const reg = mc.registerTool;
    mc.registerTool = (tool, o) => (tool.name === 'get_results' ? Promise.reject(new Error('refused')) : reg(tool, o));
    const c = new W.Controller({ navigator: { modelContext: mc } }, fakePage(null, {}));
    assert.equal((await c.enable()).length, 7);
    assert.match(c.statusText(), /1 refused \(get_results: refused\)/);
    c.disable();
    assert.equal(gone.length, 7);
});

test('the gate 1 description says what gate 1 is and how to read a failure', () => {
    const t = toolsOf(fakePage(null, {})).check_template;
    for (const w of ['unmatched-line', 'double-match', 'uncaptured-digits', '1-based line numbers', 'void group']) {
        assert.ok(t.description.includes(w), w);
    }
    assert.ok(toolsOf(fakePage(null, {})).read_input.annotations.untrustedContentHint);
    assert.equal(toolsOf(fakePage(null, {})).set_template.annotations.readOnlyHint, false);
});

test('input given as a JSON string (Chrome before 155) is read', () => {
    assert.deepEqual(W.argsOf('{"name":"a"}'), { name: 'a' });
    assert.deepEqual(W.argsOf('not json'), {});
    assert.deepEqual(W.argsOf(undefined), {});
});

// ---- The tools ---------------------------------------------------------------

test('list_inputs: names, line counts and context, no text', async () => {
    const page = fakePage(null, { one: CLEAN, two: '' });
    const r = await toolsOf(page).list_inputs.execute({});
    assert.deepEqual(r, { mode: 'scratch', inputs: [{ name: 'one', lines: 3 }, { name: 'two', lines: 0, empty: true }] });
    const lib = fakePage(null, { s1: CLEAN }, { library: { files: {}, paths: { s1: 'x' } } });
    const l = await toolsOf(lib).list_inputs.execute({});
    assert.equal(l.command, 'show interfaces');
    assert.equal(l.platform, 'ios');
});

test('read_input returns clean text, and says which names exist for an unknown one', withEngine(async (t, bridge) => {
    const tools = toolsOf(fakePage(bridge, { one: CLEAN }));
    assert.deepEqual(await tools.read_input.execute({ name: 'one' }), { name: 'one', lines: 3, text: CLEAN });
    assert.match((await tools.read_input.execute({ name: 'nope' })).error, /The inputs are: one/);
}));

test('the guard blocks read_input on a sample with a real-looking address', withEngine(async (t, bridge) => {
    const page = fakePage(bridge, { one: CLEAN, leaky: LEAKY });
    let changes = 0;
    const c = new W.Controller({}, page, { onChange: () => changes++ });
    const tools = toolsOf(page, c.guard);
    const r = await tools.read_input.execute({ name: 'leaky' });
    assert.equal(r.blocked, true);
    assert.equal(r.text, undefined);
    assert.equal(r.findings.length, 1);
    assert.deepEqual({ input: r.findings[0].input, line: r.findings[0].line, kind: r.findings[0].kind }, { input: 'leaky', line: 2, kind: 'ipv4' });
    assert.ok(!JSON.stringify(r).includes(REAL_IP), 'the blocked result holds the address');
    assert.match(r.how_to_resolve, /Let the agent read/);
    assert.deepEqual(c.blocked().map(b => b.input), ['leaky']);
    // The person lets the agent read it as it is now.
    assert.equal(c.approve('leaky'), true);
    assert.equal((await tools.read_input.execute({ name: 'leaky' })).text, LEAKY);
    assert.deepEqual(c.blocked(), []);
    // An edit takes the approval back.
    page.st.inputs.leaky = LEAKY + `  peer ${REAL_IP}\n`;
    assert.equal((await tools.read_input.execute({ name: 'leaky' })).blocked, true);
    assert.equal(c.approve('nope'), false);
}));

test('in a library, the guard runs over the sample file as edited, and guard.yaml acceptances apply', withEngine(async (t, bridge) => {
    const path = 'ios/15.1/show_interfaces/samples/s1.txt';
    const files = { [path]: new TextEncoder().encode('stale text') };
    const lib = { files, paths: { s1: path } };
    const page = fakePage(bridge, { s1: LEAKY }, { library: lib });
    const c = new W.Controller({}, page);
    const tools = toolsOf(page, c.guard);
    const r = await tools.read_input.execute({ name: 's1' });
    assert.equal(r.blocked, true);
    assert.equal(r.findings[0].input, 's1');
    assert.match(r.how_to_resolve, /guard\.yaml/);
    // No session approval in a library: guard.yaml or anonymize only.
    assert.equal(c.approve('s1'), false);
    const acc = await bridge.engineGuardAccept(Object.assign({}, files, { [path]: new TextEncoder().encode(LEAKY) }), {
        file: path, value: REAL_IP, kind: 'ipv4', reason: 'lab address', by: 'Test Person', at: '2026-12-05T10:00:00Z', scope: 'file',
    });
    assert.equal(acc.error, '');
    Object.assign(lib.files, acc.files);
    assert.equal((await tools.read_input.execute({ name: 's1' })).text, LEAKY);
}));

test('get_template and set_template: set replaces the template through the page (undoable there)', async () => {
    const page = fakePage(null, {}, { template: 'old' });
    const tools = toolsOf(page);
    assert.deepEqual(await tools.get_template.execute({}), { template: 'old', lines: 1 });
    assert.equal((await tools.set_template.execute({ template: PASSING })).ok, true);
    assert.deepEqual(page.st.edits, [PASSING]);
    assert.equal((await tools.get_template.execute({})).template, PASSING);
    assert.match((await tools.set_template.execute({})).error, /template is required/);
});

test('check_template, set_template with a fix, check_template again (the manual check)', withEngine(async (t, bridge) => {
    const page = fakePage(bridge, { first: CLEAN, second: CLEAN2 }, { template: FAILING });
    const tools = toolsOf(page);
    const bad = await tools.check_template.execute({});
    assert.equal(bad.template, 'the Template pane');
    assert.equal(bad.gate1.passed, false);
    const um = bad.gate1.failures.filter(f => f.rule === 'unmatched-line');
    assert.ok(um.length > 0);
    assert.equal(um[0].input, 'first');
    assert.deepEqual(um[0].lines[0], { line: 2, text: '  Internet address is 192.0.2.1/24' });
    assert.equal(bad.inputs.length, 2);
    assert.equal(bad.inputs[1].input, 'second');
    assert.deepEqual(bad.inputs[0].unmatched_lines.map(l => l.line), [2, 3]);
    assert.ok(bad.unmatched_lines >= 4);

    // A given template is checked without touching Template.
    const given = await tools.check_template.execute({ template: PASSING });
    assert.equal(given.template, 'the template given');
    assert.equal(given.gate1.passed, true, JSON.stringify(given.gate1));
    assert.equal(page.st.template, FAILING);

    await tools.set_template.execute({ template: PASSING });
    const good = await tools.check_template.execute({});
    assert.equal(good.gate1.passed, true);
    assert.equal(good.unmatched_lines, 0);
    assert.equal(good.double_matches, 0);
    assert.deepEqual(good.inputs[0].output, [{ interfaces: [{ name: 'Gi0/1', state: 'up', address: '192.0.2.1/24', mtu: 1500 }] }]);

    const broken = await tools.check_template.execute({ template: '<group name="x">\nInterface {{ name }}' });
    assert.equal(broken.gate1.passed, false);
    assert.equal(broken.gate1.failures[0].rule, 'compile');
}));

test('check_template is the same check Generate uses (GenerateCore.checkCandidate)', withEngine(async (t, bridge) => {
    const page = fakePage(bridge, { first: CLEAN, second: CLEAN2 }, { template: FAILING });
    const src = page.checkSource();
    const c = await gc.checkCandidate(bridge, src.check, FAILING, { generator: 'model' });
    const r = await toolsOf(page).check_template.execute({});
    assert.equal(r.gate1.passed, c.gate1.passed);
    assert.deepEqual(r.gate1.failures.map(f => [f.rule, f.input, f.lines && f.lines.map(l => l.line)]),
        c.gate1.failures.map(f => [f.rule, src.inputOf[f.sample], f.lines]));
}));

test('a blocked check_template gives the verdict and counts, never the sample text', withEngine(async (t, bridge) => {
    const page = fakePage(bridge, { first: CLEAN, leaky: LEAKY }, { template: FAILING });
    const r = await toolsOf(page).check_template.execute({});
    assert.equal(r.blocked, true);
    assert.equal(r.verdict.gate1_passed, false);
    assert.ok(r.verdict.failure_counts['unmatched-line'] > 0);
    assert.deepEqual(r.verdict.inputs.map(i => i.input), ['first', 'leaky']);
    const s = JSON.stringify(r);
    assert.ok(!s.includes(REAL_IP) && !s.includes('Internet address'), s);
}));

test('heuristic_draft: the heuristic\'s template and notes, guarded', withEngine(async (t, bridge) => {
    const tools = toolsOf(fakePage(bridge, { first: CLEAN, second: CLEAN2 }));
    const r = await tools.heuristic_draft.execute({});
    assert.equal(r.template, gc.heuristicTemplate(fakePage(bridge, { first: CLEAN, second: CLEAN2 }).checkSource().samples, { explain: true }));
    assert.match(r.notes, /Generate heuristic/);
    assert.ok(!r.notes.includes('<doc>'));
    const blocked = await toolsOf(fakePage(bridge, { leaky: LEAKY })).heuristic_draft.execute({});
    assert.equal(blocked.blocked, true);
    assert.equal(blocked.template, undefined);
    assert.match((await toolsOf(fakePage(bridge, {})).heuristic_draft.execute({})).error, /paste CLI output/);
}));

test('get_results runs the template and returns its output, guarded', withEngine(async (t, bridge) => {
    const page = fakePage(bridge, { first: CLEAN });
    const r = await toolsOf(page).get_results.execute({});
    assert.deepEqual(r, { inputs: ['first'], output: [{ fake: 'output' }] });
    assert.equal(page.st.processed, 1);
    const leaky = fakePage(bridge, { first: CLEAN, leaky: LEAKY });
    const b = await toolsOf(leaky).get_results.execute({});
    assert.equal(b.blocked, true);
    assert.equal(b.output, undefined);
}));

test('read_reference_doc: the loaded doc, or loaded false', async () => {
    assert.deepEqual(await toolsOf(fakePage(null, {})).read_reference_doc.execute({}), { loaded: false });
    const r = await toolsOf(fakePage(null, {}, { doc: { name: 'fields.txt', text: 'MTU: the maximum transmission unit' } })).read_reference_doc.execute({});
    assert.deepEqual(r, { loaded: true, name: 'fields.txt', chars: 34, text: 'MTU: the maximum transmission unit' });
});

test('the editor shows the last call: tool, time and outcome', withEngine(async (t, bridge) => {
    const mc = fakeModelContext();
    const page = fakePage(bridge, { leaky: LEAKY });
    const c = new W.Controller({ document: { modelContext: mc } }, page, { now: () => new Date(2026, 11, 5, 9, 7).getTime() });
    await c.enable();
    assert.equal((await mc.tools.get('list_inputs').execute({}, {})).inputs.length, 1);
    assert.match(c.statusText(), /an agent is connected: last call list_inputs at 09:07\./);
    await mc.tools.get('read_input').execute('{"name":"leaky"}', {});
    assert.match(c.statusText(), /last call read_input at 09:07 \(blocked\)/);
    assert.equal(c.calls, 2);
    // A cancelled call rejects with the signal's reason.
    const ac = new AbortController();
    ac.abort(new Error('cancelled by the agent'));
    await assert.rejects(mc.tools.get('get_template').execute({}, { signal: ac.signal }), /cancelled by the agent/);
    c.disable();
}));
