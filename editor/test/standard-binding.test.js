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
