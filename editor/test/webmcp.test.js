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
        guardFiles: () => (opts.library ? { saved: Object.assign({}, opts.library.files), edited: opts.library.edited ? Object.assign({}, opts.library.files, opts.library.edited()) : null } : null),
        busy: () => st.busy || '',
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
            const parsed = Object.entries(st.inputs).map(([name, text]) => ({ name, text }));
            if (opts.duringResults) opts.duringResults(st);
            return { output: [{ fake: 'output' }], error: st.template.trim().length < 3 ? 'The template is empty or too short to process.' : '', parsed };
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
    assert.match(c.statusText(), /8 tools offered; no agent has used them yet/);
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
    assert.equal(toolsOf(fakePage(null, {})).set_template.annotations.consequentialHint, true);
});

test('input given as a JSON string (Chrome before 155) is read', () => {
    assert.deepEqual(W.argsOf('{"name":"a"}'), { name: 'a' });
    assert.deepEqual(W.argsOf('not json'), {});
    assert.deepEqual(W.argsOf(undefined), {});
});

// ---- The tools ---------------------------------------------------------------

test('list_inputs: names, line counts and context, no text', withEngine(async (t, bridge) => {
    const page = fakePage(bridge, { one: CLEAN, two: '' });
    const r = await toolsOf(page).list_inputs.execute({});
    assert.deepEqual(r, { mode: 'scratch', inputs: [{ name: 'one', lines: 3 }, { name: 'two', lines: 0, empty: true }] });
    const lib = fakePage(bridge, { s1: CLEAN }, { library: { files: {}, paths: { s1: 'x' } } });
    const l = await toolsOf(lib).list_inputs.execute({});
    assert.equal(l.command, 'show interfaces');
    assert.equal(l.platform, 'ios');
}));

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
    // A library arranged by command (ADR 0005); the page names the sample
    // by its path in the library's view, which the guard maps back.
    const enc = s => new TextEncoder().encode(s);
    const path = 'ios/15-1/show-interfaces/samples/s1.txt';
    const files = {
        'library.yaml': enc('format_version: 1\nid: 6f1d2c3b-4a5e-4f60-8a7b-9c0d1e2f3a4b\nname: webmcp-test\n'),
        'ios/platform.yaml': enc('platform: ios\n'),
        'ios/versions/15-1.yaml': enc('software_version: "15.1"\ncommands:\n  show-interfaces:\n    template: 1\n'),
        'ios/commands/show-interfaces/command.yaml': enc('command: show interfaces\ncommand_stem: show-interfaces\nsamples:\n  15-1:\n    s1:\n      software_version: "15.1"\n      version_source: asserted\n'),
        'ios/commands/show-interfaces/templates.yaml': enc('templates:\n  1:\n    provenance:\n      generator: human\n'),
        'ios/commands/show-interfaces/templates/1.ttp': enc('<group name="interfaces">\n{{ name }} {{ ip }}\n</group>\n'),
        'ios/commands/show-interfaces/samples/15-1/s1.txt': enc('stale text\n'),
    };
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
    const acc = await bridge.engineGuardAccept(Object.assign({}, files, { [path]: enc(LEAKY) }), {
        file: path, value: REAL_IP, kind: 'ipv4', reason: 'lab address', by: 'Test Person', at: '2026-12-05T10:00:00Z', scope: 'file',
    });
    assert.equal(acc.error, '');
    Object.assign(lib.files, acc.files);
    assert.equal((await tools.read_input.execute({ name: 's1' })).text, LEAKY);
}));

test('get_template and set_template: set replaces the template through the page (undoable there)', withEngine(async (t, bridge) => {
    const page = fakePage(bridge, {}, { template: 'old' });
    const tools = toolsOf(page);
    assert.deepEqual(await tools.get_template.execute({}), { template: 'old', lines: 1 });
    assert.equal((await tools.set_template.execute({ template: PASSING })).ok, true);
    assert.deepEqual(page.st.edits, [PASSING]);
    assert.equal((await tools.get_template.execute({})).template, PASSING);
    assert.match((await tools.set_template.execute({})).error, /template is required/);
    // Refused while Generate runs.
    page.st.busy = 'Generate is running.';
    assert.match((await tools.set_template.execute({ template: 'x' })).error, /can't be set now: Generate is running/);
    assert.equal(page.st.template, PASSING);
}));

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

test('a blocked check_template gives only the masked findings: no verdict, counts or text', withEngine(async (t, bridge) => {
    const page = fakePage(bridge, { first: CLEAN, leaky: LEAKY }, { template: FAILING });
    const r = await toolsOf(page).check_template.execute({});
    assert.equal(r.blocked, true);
    assert.deepEqual(Object.keys(r).sort(), ['blocked', 'findings', 'how_to_resolve', 'problems', 'reason']);
    assert.deepEqual(r.findings, [{ input: 'leaky', line: 2, kind: 'ipv4', value: '***' }]);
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
    const page = fakePage(bridge, { first: CLEAN }, { template: PASSING });
    const r = await toolsOf(page).get_results.execute({});
    assert.deepEqual(r, { inputs: ['first'], output: [{ fake: 'output' }] });
    assert.equal(page.st.processed, 1);
    const leaky = fakePage(bridge, { first: CLEAN, leaky: LEAKY }, { template: PASSING });
    const b = await toolsOf(leaky).get_results.execute({});
    assert.equal(b.blocked, true);
    assert.equal(b.output, undefined);
    // A template too short to process: an error, not stale output.
    const short = fakePage(bridge, { first: CLEAN }, { template: '' });
    assert.deepEqual(await toolsOf(short).get_results.execute({}), { error: 'The template is empty or too short to process.' });
}));

test('read_reference_doc: the loaded doc, or loaded false', withEngine(async (t, bridge) => {
    assert.deepEqual(await toolsOf(fakePage(bridge, {})).read_reference_doc.execute({}), { loaded: false });
    const r = await toolsOf(fakePage(bridge, {}, { doc: { name: 'fields.txt', text: 'MTU: the maximum transmission unit' } })).read_reference_doc.execute({});
    assert.deepEqual(r, { loaded: true, name: 'fields.txt', chars: 34, text: 'MTU: the maximum transmission unit' });
}));

test('the editor shows the last call: tool, time and outcome', withEngine(async (t, bridge) => {
    const mc = fakeModelContext();
    const page = fakePage(bridge, { leaky: LEAKY });
    const c = new W.Controller({ document: { modelContext: mc } }, page, { now: () => new Date(2026, 11, 5, 9, 7).getTime() });
    await c.enable();
    assert.equal((await mc.tools.get('list_inputs').execute({}, {})).inputs.length, 1);
    assert.match(c.statusText(), /an agent has used the tools: last call list_inputs at 09:07\./);
    await mc.tools.get('read_input').execute('{"name":"leaky"}', {});
    assert.match(c.statusText(), /last call read_input at 09:07 \(blocked\)/);
    assert.equal(c.calls, 2);
    // A cancelled call rejects with the signal's reason.
    const ac = new AbortController();
    ac.abort(new Error('cancelled by the agent'));
    await assert.rejects(mc.tools.get('get_template').execute({}, { signal: ac.signal }), /cancelled by the agent/);
    c.disable();
}));

// ---- Review round 1 (#611) -------------------------------------------------

const enc = s => new TextEncoder().encode(s);
// Values the field layer flags: captured under sensitive names.
const CONFIG = 'hostname edge-gw-acme\nusername jdoe privilege 15\n';
const CONFIG_TPL = '<group name="sys">\nhostname {{ hostname }}\nusername {{ username }} privilege {{ priv }}\n</group>\n';
const RENAMED_TPL = '<group name="sys">\nhostname {{ a }}\nusername {{ b }} privilege {{ c }}\n</group>\n';
const P = 'other-os/9-0/show-run';

function configLibrary() {
    return {
        'library.yaml': enc('format_version: 1\nid: 7c1d2e3f-4a5b-4c6d-8e7f-0a1b2c3d4e5f\nname: example-parsers\n'),
        'other-os/platform.yaml': enc('platform: Other-OS\n'),
        [`${P}/manifest.yaml`]: enc('format_version: 1\nplatform: Other-OS\nsoftware_version: "9.0"\ncommand: show run\ncommand_stem: show-run\nprovenance:\n  generator: human\nsamples:\n  s1:\n    software_version: "9.0"\n    version_source: asserted\n'),
        [`${P}/template.ttp`]: enc(CONFIG_TPL),
        [`${P}/samples/s1.txt`]: enc(CONFIG),
    };
}

test('in a library, set_template renaming the variables doesn\'t unblock read_input', withEngine(async (t, bridge) => {
    const lib = { files: configLibrary(), paths: { s1: `${P}/samples/s1.txt` } };
    const page = fakePage(bridge, { s1: CONFIG }, { library: lib, template: CONFIG_TPL });
    lib.edited = () => (page.st.template !== CONFIG_TPL ? { [`${P}/template.ttp`]: enc(page.st.template) } : {});
    const tools = toolsOf(page);
    const r1 = await tools.read_input.execute({ name: 's1' });
    assert.equal(r1.blocked, true);
    assert.deepEqual(r1.findings.map(f => f.kind).sort(), ['hostname', 'username']);
    assert.equal((await tools.set_template.execute({ template: RENAMED_TPL })).ok, true);
    const r2 = await tools.read_input.execute({ name: 's1' });
    assert.equal(r2.blocked, true, 'the agent\'s template lowered the guard');
    assert.ok(!JSON.stringify(r2).includes('edge-gw-acme'));
    // An edited template that doesn't load blocks nothing by itself.
    await tools.set_template.execute({ template: '<group name="x">\nbroken {{' });
    assert.deepEqual((await tools.read_input.execute({ name: 's1' })).problems, []);
}));

test('in the scratch pad, the guard reads labels, the template at turn-on, and the current one', withEngine(async (t, bridge) => {
    // No template at all: the engine's label rule still finds the host name and username.
    const bare = fakePage(bridge, { a: CONFIG });
    const r0 = await toolsOf(bare).read_input.execute({ name: 'a' });
    assert.equal(r0.blocked, true);
    assert.deepEqual(r0.findings.map(f => f.kind).sort(), ['hostname', 'username']);
    // The template at turn-on is scanned whatever the agent sets.
    const page = fakePage(bridge, { a: CONFIG }, { template: CONFIG_TPL });
    const mc = fakeModelContext();
    const c = new W.Controller({ document: { modelContext: mc } }, page);
    await c.enable();
    await mc.tools.get('set_template').execute({ template: RENAMED_TPL }, {});
    const r = await mc.tools.get('check_template').execute({}, {});
    assert.equal(r.blocked, true);
    assert.ok(!JSON.stringify(r).includes('edge-gw-acme'), JSON.stringify(r));
    c.disable();
    // The editor builds no template of its own from the inputs (#616).
    assert.equal(W.probeTemplate, undefined);
}));

test('get_template is guarded: a heuristic draft copying digit-free host name lines, or an address', withEngine(async (t, bridge) => {
    const S = 'hostname edge-gw-acme\nsnmp-server location Springfield-POP\nInterface Gi0/3 is up\n  MTU 1500 bytes\n';
    const page = fakePage(bridge, { a: S });
    const draft = gc.heuristicTemplate(page.checkSource().samples, { explain: true });
    assert.ok(draft.includes('hostname edge-gw-acme'), 'the fixture no longer copies the line');
    page.st.template = draft;
    const r = await toolsOf(page).get_template.execute({});
    assert.equal(r.blocked, true);
    assert.equal(r.template, undefined);
    const f = r.findings.find(x => x.kind === 'hostname');
    assert.ok(f && f.copied_from_input && f.in === 'template', JSON.stringify(r.findings));
    assert.ok(!JSON.stringify(r).includes('edge-gw-acme'));
    // heuristic_draft is blocked too.
    assert.equal((await toolsOf(page).heuristic_draft.execute({})).blocked, true);

    const S2 = `Building configuration\n  peer ${REAL_IP} remote\nInterface Gi0/3 is up\n  MTU 1500 bytes\n`;
    const p2 = fakePage(bridge, { a: S2 });
    p2.st.template = `<group void="">\n  peer ${REAL_IP} remote {{ _start_ }}\n</group>`;
    const r2 = await toolsOf(p2).get_template.execute({});
    assert.equal(r2.blocked, true);
    assert.equal(r2.findings[0].kind, 'ipv4');
    assert.ok(!JSON.stringify(r2).includes(REAL_IP));
    // Once the person lets the agent read the input, its values may be in the template.
    const c = new W.Controller({}, page);
    await toolsOf(page, c.guard).read_input.execute({ name: 'a' });
    c.approve('a');
    assert.equal((await toolsOf(page, c.guard).get_template.execute({})).template, draft);
}));

test('read_reference_doc is guarded by the pattern layer', withEngine(async (t, bridge) => {
    const r = await toolsOf(fakePage(bridge, {}, { doc: { name: 'notes', text: `the peer is ${REAL_IP}\n` } })).read_reference_doc.execute({});
    assert.equal(r.blocked, true);
    assert.equal(r.findings[0].in, 'reference doc');
    assert.ok(!JSON.stringify(r).includes(REAL_IP));
}));

test('a flagged input name is shown as "input <n>" everywhere', withEngine(async (t, bridge) => {
    const name = 'cmts-10-20-30-40';
    const path = `${P}/samples/${name}.txt`;
    const lib = fakePage(bridge, { [name]: 'Gi0/1 192.0.2.1 up\n' }, { library: { files: { [path]: enc('x') }, paths: { [name]: path } } });
    const tools = toolsOf(lib);
    const l = await tools.list_inputs.execute({});
    assert.deepEqual(l.inputs.map(i => i.name), ['input 1']);
    assert.match((await tools.read_input.execute({ name: 'zz' })).error, /The inputs are: input 1\./);
    assert.deepEqual(await tools.read_input.execute({ name: 'input 1' }), { name: 'input 1', lines: 1, text: 'Gi0/1 192.0.2.1 up\n' });
    // Scratch pad: in a blocked result's name, findings and verdict.
    const sname = `rtr ${REAL_IP}`;
    const page = fakePage(bridge, { ok: CLEAN, [sname]: LEAKY }, { template: FAILING });
    const st = toolsOf(page);
    const b = await st.read_input.execute({ name: 'input 2' });
    assert.equal(b.name, 'input 2');
    const ch = await st.check_template.execute({});
    assert.deepEqual(ch.findings.map(f => f.input), ['input 2']);
    for (const r of [l, b, ch, await st.list_inputs.execute({}), await st.read_input.execute({ name: 'nope' })]) {
        const s = JSON.stringify(r);
        assert.ok(!s.includes(REAL_IP) && !s.includes('10-20-30-40'), s);
    }
}));

test('the texts guarded are the texts returned: a change during the run is not let through', withEngine(async (t, bridge) => {
    const ANON = LEAKY.replace(REAL_IP, '192.0.2.77');
    // check_template: the input is anonymized while the engine check runs.
    const page = fakePage(bridge, { a: LEAKY }, { template: FAILING });
    const slow = Object.create(bridge);
    slow.engineCheck = async (...x) => { const r = await bridge.engineCheck(...x); page.st.inputs.a = ANON; return r; };
    page.engine = slow;
    const r = await toolsOf(page).check_template.execute({});
    assert.equal(r.blocked, true);
    assert.ok(!JSON.stringify(r).includes(REAL_IP));
    // get_results: the input is anonymized while Process runs.
    const p2 = fakePage(bridge, { a: LEAKY }, { template: PASSING, duringResults: st => { st.inputs.a = ANON; } });
    assert.equal((await toolsOf(p2).get_results.execute({})).blocked, true);
}));

test('turning the tools off stops calls already running, and a turn-off during turn-on', withEngine(async (t, bridge) => {
    const mc = fakeModelContext();
    const page = fakePage(bridge, { a: CLEAN }, { template: PASSING });
    let release;
    page.results = () => new Promise(r => { release = () => r({ output: [], error: '', parsed: [{ name: 'a', text: CLEAN }] }); });
    const c = new W.Controller({ document: { modelContext: mc } }, page);
    await c.enable();
    const running = mc.tools.get('get_results').execute({}, {});
    c.disable();
    release();
    assert.deepEqual(await running, { error: W.OFF });

    // disable() while registerTool is pending: nothing stays registered.
    const slowMc = fakeModelContext();
    const reg = slowMc.registerTool;
    let go;
    const gate = new Promise(r => { go = r; });
    slowMc.registerTool = async (tool, o) => { await gate; return reg(tool, o); };
    slowMc.unregisterTool = n => slowMc.tools.delete(n);
    const c2 = new W.Controller({ document: { modelContext: slowMc } }, page);
    const on = c2.enable();
    c2.disable();
    go();
    assert.deepEqual(await on, []);
    assert.equal(slowMc.tools.size, 0);
    assert.deepEqual(c2.registered, []);
}));

test('modelContextOf falls back to navigator when document.modelContext can\'t register', () => {
    const n = fakeModelContext();
    assert.equal(W.modelContextOf({ document: { modelContext: {} }, navigator: { modelContext: n } }), n);
});

test('the guard fails closed when a library page gives no saved files', withEngine(async (t, bridge) => {
    const page = fakePage(bridge, { s1: CLEAN }, { library: { files: {}, paths: { s1: 'x.txt' } } });
    page.guardFiles = () => ({ 'x.txt': enc(CLEAN) }); // the old flat shape
    const r = await toolsOf(page).read_input.execute({ name: 's1' });
    assert.equal(r.blocked, true);
    assert.match(r.reason, /saved files are not available/);
    page.guardFiles = () => null;
    assert.equal((await toolsOf(page).read_input.execute({ name: 's1' })).blocked, true);
}));

// ---- Review round 2 (#611) -------------------------------------------------

const HOSTLINE = 'hostname edgegwacme\n';
/**
 * labelLibrary: a library whose saved template captures the host name under
 * a name the guard doesn't flag, as the editor holds it: the library's own
 * files (arranged by command, ADR 0005) and each parser's folder of its
 * view (engineView).
 */
async function labelLibrary(bridge, sample, manifestExtra = '') {
    return viewed(bridge, {
        'library.yaml': enc('format_version: 1\nid: 7c1d2e3f-4a5b-4c6d-8e7f-0a1b2c3d4e5f\nname: example-parsers\n'),
        'other-os/platform.yaml': enc('platform: Other-OS\n'),
        'other-os/versions/9-0.yaml': enc('software_version: "9.0"\ncommands:\n  show-run:\n    template: 1\n'),
        'other-os/commands/show-run/command.yaml': enc(`command: show run\ncommand_stem: show-run\n${manifestExtra}samples:\n  9-0:\n    s1:\n      software_version: "9.0"\n      version_source: asserted\n`),
        'other-os/commands/show-run/templates.yaml': enc('templates:\n  1:\n    provenance:\n      generator: human\n'),
        'other-os/commands/show-run/templates/1.ttp': enc('<group name="sys">\nhostname {{ h }}\n</group>\n<group name="intf">\ninterface {{ name }}\n</group>\n'),
        'other-os/commands/show-run/samples/9-0/s1.txt': enc(sample),
    });
}

/** viewed is files with each parser's folder of their view put together again (engineView). */
async function viewed(bridge, files) {
    const out = {};
    for (const [p, b] of Object.entries(files)) {
        const parts = p.split('/');
        if (!(parts.length >= 4 && parts[1] !== 'commands' && parts[1] !== 'versions')) out[p] = b;
    }
    const v = await bridge.engineView(out);
    return Object.assign(out, v.files || {});
}

test('while blocked, check_template is no oracle: a value can\'t be recovered by trying templates', withEngine(async (t, bridge) => {
    const SECRET = 'edge-gw-acme';
    const S = `hostname ${SECRET}\ninterface Gi0/1\n mtu 1500\n`;
    const tools = toolsOf(fakePage(bridge, { a: S }));
    const r0 = await tools.read_input.execute({ name: 'a' });
    assert.deepEqual(r0.findings, [{ input: 'a', line: 1, kind: 'hostname', value: '***' }]);
    // Two templates, one matching the value and one not: the same answer.
    const tpl = re => `<group name="h">\nhostname {{ h | re("${re}") }}\n</group>\n<group name="i">\ninterface {{ i }}\n mtu {{ m }}\n</group>`;
    const hit = await tools.check_template.execute({ template: tpl('edge.*') });
    const miss = await tools.check_template.execute({ template: tpl('zzz.*') });
    assert.deepEqual(hit, miss);
    assert.deepEqual(Object.keys(hit).sort(), ['blocked', 'findings', 'how_to_resolve', 'problems', 'reason']);
    for (const r of [r0, hit, await tools.heuristic_draft.execute({}), await tools.get_results.execute({})]) {
        const s = JSON.stringify(r);
        assert.ok(!s.includes('edg') && !s.includes('12') && !/\*{4,}/.test(s), s);
    }
}));

test('each input is read whole: a big table in one input doesn\'t hide another\'s host name', withEngine(async (t, bridge) => {
    let T = '';
    for (let i = 1; i <= 250; i++) T += `Gi1/0/${i}  up  up  port ${i}\n`;
    const page = fakePage(bridge, { table: T, cfg: HOSTLINE }, { template: '<group name="x">\n{{ a }} {{ b }}\n</group>' });
    const tools = toolsOf(page);
    const r = await tools.check_template.execute({});
    assert.equal(r.blocked, true);
    assert.ok(!JSON.stringify(r).includes('edgegwacme'));
    assert.equal((await tools.get_results.execute({})).blocked, true);
    // Many labelled lines: the engine reads them all (no group limit).
    let labels = '';
    for (let i = 0; i < 450; i++) labels += `${' '.repeat(i % 40)}hostname edge-v${i}\n`;
    const big = await toolsOf(fakePage(bridge, { big: labels })).read_input.execute({ name: 'big' });
    assert.equal(big.blocked, true);
    assert.equal(big.findings.filter(f => f.kind === 'hostname').length, 450);
    assert.ok(!big.findings.some(f => f.kind === 'unscanned'));
}));

test('the guard\'s label rule reads Junos, LLDP and SNMP layouts', withEngine(async (t, bridge) => {
    const cases = {
        'set system host-name edgegwacme\n': 'hostname',
        'system {\n    host-name edgegwacme;\n}\n': 'hostname',
        'System Name: edgegwacme\n': 'hostname',
        'sysName.0 = STRING: edgegwacme\n': 'hostname',
        'SNMPv2-MIB::sysName.0 = STRING: edgegwacme\n': 'hostname',
        'Hostname           : edgegwacme\n': 'hostname',
        'hostname = edgegwacme\n': 'hostname',
        'interface Gi0/1\n description uplink to acmecore\n': 'description',
        // No label at all: a prompt's device name (the guard's prompt rule).
        'edgegwacme#show version\nCisco IOS Software\n': 'hostname',
    };
    for (const [S, kind] of Object.entries(cases)) {
        const r = await toolsOf(fakePage(bridge, { a: S })).read_input.execute({ name: 'a' });
        assert.equal(r.blocked, true, S);
        assert.ok(r.findings.some(f => f.kind === kind), `${S}: ${JSON.stringify(r.findings)}`);
    }
    // A CDP neighbors table: the value isn't after its label (a known gap).
    const cdp = 'Device ID        Local Intrfce     Holdtme    Capability  Platform  Port ID\nedgegwacme       Gig 0/1           150         R S I      C9300     Gig 1/0/1\n';
    assert.equal((await toolsOf(fakePage(bridge, { a: cdp })).read_input.execute({ name: 'a' })).blocked, undefined);
}));

test('in a library, the label rule runs too: guard.yaml accepts its findings, and anonymize clears them, tagged or not (#616)', withEngine(async (t, bridge) => {
    const SAMPLE = `${HOSTLINE}interface Gi0/1\n`;
    const path = `${P}/samples/s1.txt`;
    const lib = { files: await labelLibrary(bridge, SAMPLE), paths: { s1: path } };
    const page = fakePage(bridge, { s1: SAMPLE }, { library: lib });
    const tools = toolsOf(page);
    const r = await tools.read_input.execute({ name: 's1' });
    assert.equal(r.blocked, true);
    assert.deepEqual(r.findings, [{ input: 's1', line: 1, kind: 'hostname', value: '***' }]);
    // Accepted in guard.yaml: it passes.
    const acc = await bridge.engineGuardAccept(lib.files, { file: path, value: 'edgegwacme', kind: 'hostname', reason: 'lab', by: 'Test Person', at: '2026-12-05T10:00:00Z', scope: 'file' });
    assert.equal(acc.error, '');
    const accepted = await viewed(bridge, Object.assign({}, lib.files, acc.files));
    const p2 = fakePage(bridge, { s1: SAMPLE }, { library: { files: accepted, paths: { s1: path } } });
    assert.equal((await toolsOf(p2).read_input.execute({ name: 's1' })).text, SAMPLE);
    // Anonymize replaces only what the saved template's sensitive variables
    // capture: with h tagged sensitive, it replaces the host name.
    const tagged = await labelLibrary(bridge, SAMPLE, 'sensitive:\n  sys.h: hostname\n');
    const key = (await bridge.engineNewKey()).result.key;
    const an = await bridge.engineAnonymize(tagged, { paths: [path], key, by: 'Test Person', at: '2026-12-05T10:00:00Z' });
    assert.equal(an.error, '');
    const after = await viewed(bridge, Object.assign({}, tagged, an.files));
    const text = new TextDecoder().decode(after[path]);
    assert.ok(!text.includes('edgegwacme'), text);
    const p3 = fakePage(bridge, { s1: text }, { library: { files: after, paths: { s1: path } } });
    assert.equal((await toolsOf(p3).read_input.execute({ name: 's1' })).text, text);
    // Untagged, anonymize replaces it too: the guard flags it after its
    // label, and the anonymizer takes what the guard flags (#616).
    const plain = await bridge.engineAnonymize(await labelLibrary(bridge, SAMPLE), { paths: [path], key, by: 'Test Person', at: '2026-12-05T10:00:00Z' });
    assert.equal(plain.error, '');
    const plainAfter = await viewed(bridge, Object.assign({}, await labelLibrary(bridge, SAMPLE), plain.files));
    const plainText = new TextDecoder().decode(plainAfter[path]);
    assert.ok(!plainText.includes('edgegwacme') && plainText.startsWith('hostname '), plainText);
    const p4 = fakePage(bridge, { s1: plainText }, { library: { files: plainAfter, paths: { s1: path } } });
    assert.equal((await toolsOf(p4).read_input.execute({ name: 's1' })).text, plainText);
}));

test('a result that didn\'t pass with no finding blocks, as does an error in any extra scan', withEngine(async (t, bridge) => {
    const fake = (fn) => { const e = Object.create(bridge); e.engineGuard = fn; return e; };
    const notPassed = fakePage(bridge, { a: CLEAN });
    notPassed.engine = fake(async () => ({ result: { passed: false, findings: [], problems: [] } }));
    assert.equal((await toolsOf(notPassed).read_input.execute({ name: 'input 1' })).blocked, true);
    // Only the extra scans (as a sample, turn-on and current templates) fail.
    for (const which of ['sample', 'template']) {
        const page = fakePage(bridge, { a: CLEAN }, { template: PASSING });
        page.engine = fake(async (files, o) => {
            const tpl = Object.keys(files).find(p => p.endsWith('/template.ttp'));
            const isSampleScan = tpl && /no-template-line/.test(new TextDecoder().decode(files[tpl]));
            if (tpl && (which === 'sample' ? isSampleScan : !isSampleScan)) return { error: 'boom' };
            return bridge.engineGuard(files, o);
        });
        const r = await toolsOf(page).read_input.execute({ name: 'a' });
        assert.equal(r.blocked, true, which);
        assert.match(r.reason, /boom/);
    }
}));

test('name masks: never the raw name, and a tab named like a mask gets another', withEngine(async (t, bridge) => {
    const page = fakePage(bridge, { 'input 2': CLEAN, [`rtr ${REAL_IP}`]: CLEAN });
    const l = await toolsOf(page).list_inputs.execute({});
    assert.deepEqual(l.inputs.map(i => i.name), ['input 2', 'input #2']);
    const r = await toolsOf(page).read_input.execute({ name: 'input #2' });
    assert.equal(r.name, 'input #2');
    assert.equal(r.text, CLEAN);
    assert.equal((await toolsOf(page).read_input.execute({ name: 'input 2' })).text, CLEAN);
}));

// ---- Review round 3 (#611) -------------------------------------------------

/** answers runs the four guarded tools that return input data, after set_template with tpl. */
async function answers(tools, tpl, name) {
    assert.equal((await tools.set_template.execute({ template: tpl })).ok, true);
    const out = {};
    for (const n of ['read_input', 'check_template', 'get_results', 'heuristic_draft']) {
        out[n] = await tools[n].execute(n === 'read_input' ? { name } : {});
    }
    return out;
}

const HIT = '<group name="h">\nhostname {{ username | re("e.*") }}\n</group>';
const MISS = '<group name="h">\nhostname {{ username | re("x.*") }}\n</group>';

test('scratch pad: the agent\'s template can\'t change what a blocked result says (no prefix oracle)', withEngine(async (t, bridge) => {
    const page = fakePage(bridge, { a: 'hostname edge-gw-acme\ninterface Gi0/1\n mtu 1500\n' });
    const tools = toolsOf(page);
    const hit = await answers(tools, HIT, 'a');
    const miss = await answers(tools, MISS, 'a');
    assert.equal(hit.read_input.blocked, true);
    assert.deepEqual(hit, miss);
    assert.deepEqual(hit.read_input.findings, [{ input: 'a', line: 1, kind: 'hostname', value: '***' }]);
    // With nothing else blocking, the agent's template may still block.
    const clean = fakePage(bridge, { a: 'Interface Gi0/1 is up\n' });
    const ct = toolsOf(clean);
    await ct.set_template.execute({ template: '<group name="h">\nInterface {{ username }} is {{ s }}\n</group>' });
    const r = await ct.read_input.execute({ name: 'a' });
    assert.equal(r.blocked, true);
    assert.equal(r.findings[0].kind, 'username');
}));

test('library: the agent\'s template can\'t change what a blocked result says (no prefix oracle)', withEngine(async (t, bridge) => {
    const SAMPLE = `${HOSTLINE}interface Gi0/1\n`;
    const path = `${P}/samples/s1.txt`;
    const lib = { files: await labelLibrary(bridge, SAMPLE), paths: { s1: path } };
    const page = fakePage(bridge, { s1: SAMPLE }, { library: lib });
    lib.edited = () => ({ [`${P}/template.ttp`]: enc(page.st.template) });
    const tools = toolsOf(page);
    const hit = await answers(tools, HIT, 's1');
    const miss = await answers(tools, MISS, 's1');
    assert.equal(hit.read_input.blocked, true);
    assert.deepEqual(hit, miss);
    // Captured under the name its label gives: still the same answer.
    const hit2 = await answers(tools, HIT.replace('username', 'hostname'), 's1');
    assert.deepEqual(hit2, miss);
    // The person is told to accept or anonymize: Anonymize reaches it.
    const c = new W.Controller({}, page);
    await toolsOf(page, c.guard).read_input.execute({ name: 's1' });
    assert.deepEqual(W.personNotes(c.blocked()[0].findings), ['Accept each finding (Sample guard…) or anonymize the sample.']);
}));

test('library: a labelled line the saved template doesn\'t capture is replaced by Anonymize, and then passes (#616)', withEngine(async (t, bridge) => {
    const SAMPLE = `${HOSTLINE}interface Gi0/1\n`;
    const path = `${P}/samples/s1.txt`;
    // Captured under a name the guard doesn't know (h): only its label flags it.
    const files = await labelLibrary(bridge, SAMPLE);
    // Before: blocked, with the usual note.
    const before = fakePage(bridge, { s1: SAMPLE }, { library: { files, paths: { s1: path } } });
    const c0 = new W.Controller({}, before);
    const r0 = await toolsOf(before, c0.guard).read_input.execute({ name: 's1' });
    assert.equal(r0.blocked, true);
    assert.deepEqual(r0.findings, [{ input: 's1', line: 1, kind: 'hostname', value: '***' }]);
    assert.doesNotMatch(r0.how_to_resolve, /stays as it is after Anonymize/);
    assert.deepEqual(W.personNotes(c0.blocked()[0].findings), ['Accept each finding (Sample guard…) or anonymize the sample.']);
    // Anonymize replaces it, and the agent may then read the sample.
    const key = (await bridge.engineNewKey()).result.key;
    const an = await bridge.engineAnonymize(files, { paths: [path], key, by: 'Test Person', at: '2026-12-05T10:00:00Z' });
    assert.equal(an.error, '');
    const after = await viewed(bridge, Object.assign({}, files, an.files || {}));
    const text = new TextDecoder().decode(after[path]);
    assert.ok(!text.includes('edgegwacme') && /^hostname [a-z]{10}\n/.test(text), text);
    const page = fakePage(bridge, { s1: text }, { library: { files: after, paths: { s1: path } } });
    assert.equal((await toolsOf(page).read_input.execute({ name: 's1' })).text, text);
    // Captured under a variable the manifest tags none: not flagged at all.
    const none = await labelLibrary(bridge, SAMPLE, 'sensitive:\n  sys.h: none\n');
    const p5 = fakePage(bridge, { s1: SAMPLE }, { library: { files: none, paths: { s1: path } } });
    assert.equal((await toolsOf(p5).read_input.execute({ name: 's1' })).text, SAMPLE);
}));

test('library: an input that isn\'t a parser\'s sample is read as one too, so its labels are found (#616)', withEngine(async (t, bridge) => {
    const SAMPLE = `${HOSTLINE}interface Gi0/1\n`;
    const files = await labelLibrary(bridge, 'interface Gi0/1\n');
    for (const path of [`${P}/notes.txt`, undefined]) {
        const page = fakePage(bridge, { s1: SAMPLE }, { library: { files, paths: { s1: path } } });
        const r = await toolsOf(page).read_input.execute({ name: 's1' });
        assert.equal(r.blocked, true, String(path));
        assert.deepEqual(r.findings, [{ input: 's1', line: 1, kind: 'hostname', value: '***' }]);
    }
}));

// ---- A library arranged by command (ADR 0005, #662) -----------------------

test('libraryContext gives the parser and its template and revision by their addresses, with the versions sharing them', () => {
    const Tree = require('../js/library-tree.js');
    const loaded = {
        platforms: [{ path: 'example-os', platform: 'Example-OS' }],
        parsers: [{ parser: { path: 'example-os/1-0/show-arp' } }, { parser: { path: 'example-os/1-1/show-arp' } }],
        commands: [{
            platform: 'example-os', dir: 'example-os/commands/show-arp', command_stem: 'show-arp', command: 'show arp',
            templates: [{ number: 1, ref: 'example-os/commands/show-arp/templates/1', path: 'example-os/commands/show-arp/templates/1.ttp', generator: 'human', users: ['example-os/1-0/show-arp', 'example-os/1-1/show-arp'] }],
            revisions: [{ number: 1, path: 'example-os/commands/show-arp/schema/1.yang', published: { date: '2026-12-01', sha256: 'x' }, users: ['example-os/1-0/show-arp', 'example-os/1-1/show-arp'] }],
            versions: [
                { folder: '1-0', software_version: '1.0', parser: 'example-os/1-0/show-arp', template: 1, schema: 1, samples: [] },
                { folder: '1-1', software_version: '1.1', parser: 'example-os/1-1/show-arp', template: 1, schema: 1, samples: [] },
            ],
        }],
        version_lists: [
            { platform: 'example-os', folder: '1-0', path: 'example-os/versions/1-0.yaml', software_version: '1.0', commands: { 'show-arp': { template: 1, schema: 1 } } },
            { platform: 'example-os', folder: '1-1', path: 'example-os/versions/1-1.yaml', software_version: '1.1', commands: { 'show-arp': { template: 1, schema: 1 } } },
        ],
    };
    const tree = Tree.build(loaded);
    const entry = { parser: { path: 'example-os/1-1/show-arp', platform: 'Example-OS', software_version: '1.1', command: 'show arp' } };
    const c = W.libraryContext(entry, Tree.parserInfo(tree, entry.parser.path));
    assert.equal(c.mode, 'library');
    assert.equal(c.parser, 'example-os/1-1/show-arp');
    assert.equal(c.template, 'example-os/commands/show-arp/templates/1');
    assert.deepEqual(c.template_used_by, ['1.0', '1.1']);
    assert.equal(c.schema_revision, 'example-os/commands/show-arp/schema/1');
    assert.equal(c.schema_revision_published, '2026-12-01');
    assert.match(c.saving, /Only the person saves/);
    // With no tree information, the parser alone.
    const bare = W.libraryContext(entry, null);
    assert.equal(bare.template, undefined);
});

test('no WebMCP tool saves or exports, or takes a refused save\'s answer (a new number, a command-wide confirmation) or an export\'s (a confirmed or raised revision label)', () => {
    const touched = [];
    const base = fakePage(null, {});
    // A page whose save-side members record any use.
    const page = new Proxy(base, {
        get(target, prop) {
            if (['save', 'session', 'writeback', 'library', 'store'].includes(String(prop))) touched.push(String(prop));
            return target[prop];
        },
    });
    const tools = W.buildTools(page, new W.Guard(page));
    assert.deepEqual(W.WRITE_OPTIONS, ['new_number', 'command_wide', 'confirm_incompatible', 'raise']);
    for (const t of tools) {
        const props = Object.keys((t.inputSchema && t.inputSchema.properties) || {});
        for (const o of W.WRITE_OPTIONS.concat(['confirm', 'command_wide_confirmed', 'save'])) {
            assert.ok(!props.includes(o), `${t.name} takes ${o}`);
        }
        assert.doesNotMatch(t.name, /save|approve|write|export|accept|anonymi/, `${t.name} writes`);
    }
    // The tools' source never names the engine's write options or its writes.
    const src = require('node:fs').readFileSync(require('node:path').join(__dirname, '../js/webmcp.js'), 'utf8');
    const body = src.slice(src.indexOf('function buildTools'), src.indexOf('class Controller'));
    assert.doesNotMatch(body, /new_number|command_wide|engineWriteback|engineApprove|engineSaveGenerated|session\.save|answerRefusal/);
    // Nor an export's revision label answers (#674).
    assert.doesNotMatch(body, /confirm_incompatible|\braise\b|answerLabels|exportBundle|engineExportBundle|bundleExtraOptions/);
    assert.deepEqual(touched, []);
});
