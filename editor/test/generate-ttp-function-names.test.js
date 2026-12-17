// Tests for the Generate heuristic (#780): a match variable is never named
// after a function in TTP's extract-function table (ttp.py
// _variable_class.extract_functions) or an indicator. TTP runs the
// function a variable's name denotes ({{ default }} is {{ default |
// default() }}, {{ chain }} fails to load), so such a name is renamed with
// a "_value" suffix, kept unique within its group.
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: documentation IPs and made-up names.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

// TTP 0.10.1's extract_funcs keys (ttp.py:2121), and the reserved words.
const FUNCTION_NAMES = ['chain', 'set', 'default', 'joinmatches', 're', 'contains_re', 'startswith_re', 'endswith_re', 'notstartswith_re',
    'notendswith_re', 'exclude_re', 'exclude', 'contains', 'equal', 'notequal', 'sformat', 'columns'];
const INDICATORS = ['_start_', '_end_', '_line_', '_exact_', '_exact_space_', '_headers_', 'ignore'];
const FORBIDDEN = new Set([...FUNCTION_NAMES, ...INDICATORS]);

/** varNames is every match variable name in a template, in order. */
const varNames = tpl => [...tpl.matchAll(/\{\{\s*([A-Za-z_][A-Za-z0-9_]*)/g)].map(m => m[1]).filter(n => n !== '_start_' && n !== 'ignore');

const pairSamples = label => [
    { name: 'a', text: `Name: edge-1\n${label}: 10\nMtu: 1500\n` },
    { name: 'b', text: `Name: edge-2\n${label}: 20\nMtu: 9000\n` },
];

const expected = {
    _start_: 'start_value',
    _end_: 'end_value',
    _line_: 'line_value',
    _exact_: 'exact_value',
    _exact_space_: 'exact_space',
    _headers_: 'headers_value',
};

for (const word of [...FUNCTION_NAMES, ...INDICATORS]) {
    test(`a label "${word}" is never a variable named after a TTP function`, () => {
        const names = varNames(gc.heuristicTemplate(pairSamples(word)));
        assert.deepEqual(names, ['name', expected[word] || `${word}_value`, 'mtu']);
    });
}

test('table columns named Default, Chain, Re and Equal get the "_value" suffix', () => {
    const tpl = gc.heuristicTemplate([{
        name: 'a',
        text: 'Name     Default  Chain    Re     Equal\nedge-1   10       input    a1     yes\nedge-2   20       output   b2     no\n',
    }]);
    // (Lines for row shapes the samples don't show repeat the names, #971.)
    assert.deepEqual([...new Set(varNames(tpl))], ['name', 'default_value', 'chain_value', 're_value', 'equal_value']);
});

test('a renamed variable stays unique within its group', () => {
    const tpl = gc.heuristicTemplate([
        { name: 'a', text: 'Name: edge-1\nDefault: 10\nDefault Value: 30\n' },
        { name: 'b', text: 'Name: edge-2\nDefault: 20\nDefault Value: 40\n' },
    ]);
    const names = varNames(tpl);
    assert.equal(new Set(names).size, names.length, tpl);
    names.forEach(n => assert.ok(!FORBIDDEN.has(n), `${n} in\n${tpl}`));
    assert.ok(names.includes('default_value') && names.includes('default_value_2'), tpl);
});

test('a template with a renamed variable passes gate 1 with the right values', async t => {
    const { bridge, skip } = await engine();
    if (!bridge) {
        t.skip(skip);
        return;
    }
    const samples = [
        { name: 'a', text: 'Name     Default  Chain\nedge-1   10       input\nedge-2   20       output\n' },
        { name: 'b', text: 'Name     Default  Chain\nedge-3   30       forward\n' },
    ];
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.ok(r.gate1.passed, `${tpl}\n${JSON.stringify(r.gate1)}`);
    const rows = JSON.stringify(r.samples[0].output);
    assert.match(rows, /"chain_value":"input"/);
    assert.match(rows, /"default_value":"?10/);
});

test('a renamed variable on several line variants of a group keeps one name', () => {
    const tpl = gc.heuristicTemplate([
        { name: 'a', text: ' 0 chain=input action=accept protocol=tcp\n 1 chain=forward action=drop dst-address=192.0.2.0/24\n 2 chain=input action=accept in-interface=ether1\n' },
        { name: 'b', text: ' 0 chain=output action=accept protocol=udp\n 1 chain=input action=drop dst-address=198.51.100.0/24\n' },
    ]);
    const names = varNames(tpl);
    assert.ok(names.includes('chain_value'), tpl);
    assert.ok(!names.some(n => /^chain_value_\d+$/.test(n)), tpl);
    names.forEach(n => assert.ok(!FORBIDDEN.has(n), `${n} in\n${tpl}`));
});
