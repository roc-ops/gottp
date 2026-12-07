// A parser bound to a standard YANG model (#633): the editor checks it
// against a module folder held in memory (setModules), never saved, and
// against the library's own yang/ folder among the files it passes.
// Run from the repo root:
//   node --test editor/test/*.test.js
// The model is the invented module set of parser/testdata/standard.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const { engine } = require('./engine.js');

const STD = path.join(__dirname, '..', '..', 'parser', 'testdata', 'standard');

function withEngine(fn) {
    return async t => {
        const { bridge, skip } = await engine();
        if (!bridge) {
            t.skip(skip);
            return;
        }
        try {
            await fn(t, bridge);
        } finally {
            bridge.setModules(null);
        }
    };
}

const enc = s => new TextEncoder().encode(s);
const read = f => new Uint8Array(fs.readFileSync(path.join(STD, f)));
const sha = b => crypto.createHash('sha256').update(b).digest('hex');

function boundParser() {
    const types = read('ex-types@2024-01-10.yang');
    const ifs = read('ex-interfaces@2024-02-01.yang');
    const manifest = 'format_version: 1\nplatform: Example OS\nsoftware_version: "1.0"\ncommand: show interfaces\ncommand_stem: show-interfaces\nprovenance:\n  generator: human\nsamples:\n  edge-1:\n    software_version: "1.0"\n    version_source: asserted\nbinding:\n' +
        `  - name: ex-interfaces\n    revision: 2024-02-01\n    sha256: ${sha(ifs)}\n` +
        `  - name: ex-types\n    revision: 2024-01-10\n    sha256: ${sha(types)}\n`;
    const files = {
        'p/manifest.yaml': enc(manifest),
        'p/template.ttp': enc('<group name="interface*" yang="ex-interfaces:interfaces/interface">\nInterface {{ name }}\n<group name="config">\n  config name {{ name }} mtu {{ mtu | to_int }}\n</group>\n</group>\n'),
        'p/samples/edge-1.txt': enc('Interface eth0\n  config name eth0 mtu 1500\n'),
    };
    return { files, modules: { 'ex-types@2024-01-10.yang': types, 'ex-interfaces@2024-02-01.yang': ifs } };
}

const rules = res => res.result.failures.map(f => f.rule);

test('a bound parser is checked against a module folder held in memory', withEngine(async (t, bridge) => {
    const { files, modules } = boundParser();
    let res = await bridge.engineCheck(files, 'p');
    assert.equal(res.error, '');
    assert.ok(rules(res).includes('standard-module-missing'), JSON.stringify(rules(res)));

    bridge.setModules(modules);
    assert.deepEqual(bridge.moduleNames(), ['ex-interfaces@2024-02-01.yang', 'ex-types@2024-01-10.yang']);
    res = await bridge.engineCheck(files, 'p');
    assert.deepEqual(rules(res), []);
    const parsed = await bridge.engineParse(files, 'p', 'x', 'Interface eth1\n  config name eth1 mtu 9000\n');
    assert.equal(parsed.result.passed, true, JSON.stringify(parsed.result.failures));

    bridge.setModules(null);
    assert.deepEqual(bridge.moduleNames(), []);
    res = await bridge.engineCheck(files, 'p');
    assert.ok(rules(res).includes('standard-module-missing'));
}));

test('the library\'s own yang/ folder among the files is read', withEngine(async (t, bridge) => {
    const { files, modules } = boundParser();
    for (const [name, b] of Object.entries(modules)) {
        files[`yang/${name}`] = b;
    }
    const res = await bridge.engineCheck(files, 'p');
    assert.deepEqual(rules(res), []);
}));

/** boundLibrary is a library (by command) with show interfaces bound to ex-interfaces. */
function boundLibrary() {
    const types = read('ex-types@2024-01-10.yang');
    const ifs = read('ex-interfaces@2024-02-01.yang');
    const cdir = 'example-os/commands/show-interfaces';
    const files = {
        'library.yaml': enc('format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: example-parsers\n'),
        'example-os/platform.yaml': enc('platform: Example OS\n'),
        'example-os/versions/1-0.yaml': enc('software_version: "1.0"\ncommands:\n  show-interfaces:\n    binding: 1\n    template: 1\n'),
        [`${cdir}/command.yaml`]: enc('command: show interfaces\ncommand_stem: show-interfaces\nsamples:\n  1-0:\n    edge-1:\n      software_version: "1.0"\n      version_source: asserted\n'),
        [`${cdir}/templates.yaml`]: enc('templates:\n  1:\n    provenance:\n      generator: human\n'),
        [`${cdir}/templates/1.ttp`]: enc('<group name="interface*" yang="ex-interfaces:interfaces/interface">\nInterface {{ name }}\n<group name="config">\n  config name {{ name }} mtu {{ mtu | to_int }}\n</group>\n</group>\n'),
        [`${cdir}/bindings.yaml`]: enc(`bindings:\n  1:\n    modules:\n      - name: ex-interfaces\n        revision: 2024-02-01\n        sha256: ${sha(ifs)}\n      - name: ex-types\n        revision: 2024-01-10\n        sha256: ${sha(types)}\n`),
        [`${cdir}/samples/1-0/edge-1.txt`]: enc('Interface eth0\n  config name eth0 mtu 1500\n'),
    };
    return { files, modules: { 'ex-types@2024-01-10.yang': types, 'ex-interfaces@2024-02-01.yang': ifs } };
}

test('approve, a write and a bundle export read the module folder held in memory', withEngine(async (t, bridge) => {
    const { files, modules } = boundLibrary();
    const opts = { id: 'example-os/1-0/show-interfaces/samples/edge-1', dry_run: true };
    let res = await bridge.engineApprove(files, opts);
    assert.equal(res.error, '', res.error);
    assert.equal(res.result.passed, false, 'without the modules, the gates fail');
    bridge.setModules(modules);
    res = await bridge.engineApprove(files, opts);
    assert.equal(res.error, '', res.error);
    assert.equal(res.result.passed, true, JSON.stringify(res.result.failures));

    // The proof checks the bound parser against the loaded modules: gate 2
    // runs and passes (its sample is unapproved, so the export stops).
    const bundle = await bridge.engineExportBundle(files, { platforms: ['example-os'], dry_run: true });
    const proof = bundle.result.bundle.proof[0];
    assert.deepEqual(proof.failures.map(f => f.rule), []);
    assert.equal(proof.samples[0].gate2.passed, true, JSON.stringify(proof.samples[0]));
}));

test('a module folder with two different copies of one module is refused, naming both', () => {
    const { GottpWasmBridge } = loadBridgeClass();
    const a = { path: 'yang/a/ex-types@2024-01-10.yang', name: 'ex-types@2024-01-10.yang', bytes: enc('module a {}') };
    const b = { path: 'yang/b/ex-types@2024-01-10.yang', name: 'ex-types@2024-01-10.yang', bytes: enc('module b {}') };
    const bad = GottpWasmBridge.moduleFolder([a, b]);
    assert.equal(bad.files, null);
    assert.match(bad.error, /yang\/a\/ex-types@2024-01-10\.yang and yang\/b\/ex-types@2024-01-10\.yang/);
    const same = GottpWasmBridge.moduleFolder([a, { ...a, path: 'copy/ex-types@2024-01-10.yang' }, { path: 'README.md', name: 'README.md', bytes: enc('x') }]);
    assert.equal(same.error, '');
    assert.deepEqual(Object.keys(same.files), ['ex-types@2024-01-10.yang']);
});

/** loadBridgeClass loads the GottpWasmBridge class without the engine. */
function loadBridgeClass() {
    const src = fs.readFileSync(path.join(__dirname, '..', 'js', 'wasm-bridge.js'), 'utf8');
    const cls = src.slice(0, src.indexOf('const wasmBridge = new GottpWasmBridge();'));
    return { GottpWasmBridge: new Function(`${cls}\nreturn GottpWasmBridge;`)() };
}
