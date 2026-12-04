// Tests for editor/js/input-hints.js: the Output pane's input label and the
// Problems rows' input chips (#566), and same-command inputs (#567). Run
// from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const H = require('../js/input-hints.js');
const EditorProblems = require('../js/problems.js');

const NAMES = ['r1_routes', 'r2_routes', 'version'];

// ---- outputLabel (#566) -------------------------------------------------

test('outputLabel names the shown input by number and name, with its command when it has one', () => {
    assert.deepEqual(H.outputLabel(NAMES, 'r2_routes'), { text: 'Output — input 2: r2_routes', index: 1 });
    assert.deepEqual(H.outputLabel(NAMES, 'version', { version: 'show version' }), { text: 'Output — input 3: version (show version)', index: 2 });
    assert.equal(H.outputLabel(NAMES, 'r1_routes', { r1_routes: 'r1_routes' }).text, 'Output — input 1: r1_routes', 'a command equal to the name is not repeated');
});

test('outputLabel: none with one input, or for a name that is not an input', () => {
    assert.equal(H.outputLabel(['Default_Input'], 'Default_Input'), null);
    assert.equal(H.outputLabel([], null), null);
    assert.equal(H.outputLabel(NAMES, 'nope'), null);
    assert.equal(H.outputLabel(null, 'x'), null);
});

// ---- problemChip (#566) -------------------------------------------------

test('problemChip: a problem on an input names it, with its number and line', () => {
    const c = H.problemChip({ kind: 'unmatched', input: 'version', line: 16 }, NAMES);
    assert.deepEqual(c, { kind: 'input', input: 'version', index: 2, text: 'version', title: 'Input 3: version. Open it at line 16' });
    assert.equal(H.problemChip({ kind: 'library', input: 'r2_routes' }, NAMES).title, 'Input 2: r2_routes. Open it', 'no line');
});

test('problemChip: template-level problems get a template chip; a difference an output chip', () => {
    const template = [
        { kind: 'compile', message: 'bad XML', templateLine: 3 },
        { kind: 'macro', message: 'macro failed', templateLine: 2 },
        { kind: 'yang', message: 'no such leaf', group: 'routes' }, // no input line
        { kind: 'generate', message: 'Generate: gate 1 allowlist: …', templateLine: 4 },
        { kind: 'generate', message: 'Generate: gate 1 provenance: …' },
        { kind: 'library', message: 'doc: <doc> missing' },
        { kind: 'library-note', message: 'binds yang= paths with no schema' },
    ];
    for (const p of template) {
        assert.equal(H.problemChip(p, NAMES).kind, 'template', p.message);
        assert.equal(H.problemChip(p, NAMES).text, 'template');
    }
    assert.equal(H.problemChip({ kind: 'diff', pointer: '/0/routes' }, NAMES).kind, 'output');
});

test('problemChip: an input that is not a tab (a library sample or sample set) counts as none', () => {
    assert.equal(H.problemChip({ kind: 'library', input: 'edge-1', message: 'x' }, NAMES).kind, 'template');
});

test('problemChip: none with one input', () => {
    assert.equal(H.problemChip({ kind: 'unmatched', input: 'Default_Input', line: 1 }, ['Default_Input']), null);
    assert.equal(H.problemChip({ kind: 'compile' }, []), null);
});

test('problemChip maps every problem collectProblems gives to the input it came from', () => {
    const inputs = { r1_routes: 'a\nb\n', r2_routes: 'a\nb\n', version: 'v\n' };
    const sourceMap = {
        Inputs: {
            r1_routes: { Lines: [{ LineNumber: 0, Matched: true }, { LineNumber: 1, Matched: false }] },
            r2_routes: { Lines: [{ LineNumber: 0, Matched: false }, { LineNumber: 1, Matched: true }] },
            version: { Lines: [{ LineNumber: 0, Matched: true }] },
        },
    };
    const problems = EditorProblems.collectProblems({
        sourceMap, inputs,
        compileError: 'line 3: bad tag',
        validationResults: { routes: { Errors: [{ Message: 'bad', Input: 'version', Line: 1, Column: 2 }, { Message: 'unplaced' }] } },
        generate: [
            { gate: 1, rule: 'two-lines', message: 'm', input: 'r2_routes', line: 2 },
            { gate: 1, rule: 'allowlist', message: 'm', input: '', line: 0, templateLine: 5 },
        ],
    });
    const got = problems.map(p => {
        const c = H.problemChip(p, Object.keys(inputs));
        return [p.kind, c.kind, c.input || null, p.line || null];
    });
    assert.deepEqual(got, [
        ['compile', 'template', null, null],
        ['yang', 'input', 'version', 1],
        ['yang', 'template', null, null],
        ['generate', 'input', 'r2_routes', 2],
        ['generate', 'template', null, null],
        ['unmatched', 'input', 'r1_routes', 2],
        ['unmatched', 'input', 'r2_routes', 1],
    ]);
});

// ---- same-command detection (#567) --------------------------------------

const ROUTES_R1 = 'Codes: L - local, C - connected, S - static\n\nGateway of last resort is not set\n      192.0.2.0/24 is variably subnetted\n';
const ROUTES_R2 = '\n  Codes: L - local,   C - connected, S - static\n\nGateway of last resort is 198.51.100.1\n';
const VERSION = 'Example OS Software, Version 1.2(3)A\nuptime is 3 weeks\n';

test('sameCommandGroups: near-identical first lines (case, spacing and numbers aside) are one command', () => {
    assert.deepEqual(H.sameCommandGroups([
        { name: 'r1', text: ROUTES_R1 },
        { name: 'ver', text: VERSION },
        { name: 'r2', text: ROUTES_R2 },
    ]), [['r1', 'r2']]);
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: 'Total 12 routes in table 4\n' },
        { name: 'b', text: 'total 7 routes in table 10\n' },
    ]), [['a', 'b']]);
});

test('sameCommandGroups: a prompt line gives the command typed after it', () => {
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: 'R1#show ip route\nCodes: …\n' },
        { name: 'b', text: 'edge-2.example>  show  ip route\nsomething else\n' },
        { name: 'c', text: 'R1#show version\nExample OS\n' },
    ]), [['a', 'b']]);
});

test('sameCommandGroups: the same command (and platform) fields are one command; different ones are not', () => {
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: 'x', command: 'show ip route', platform: 'Example OS' },
        { name: 'b', text: 'y', command: 'Show IP  route', platform: 'example os' },
        { name: 'c', text: 'x', command: 'show ip route', platform: 'Other OS' },
        { name: 'd', text: 'x', command: 'show version', platform: 'Example OS' },
    ]), [['a', 'b']]);
    // A command overrides the first line: different commands, same banner.
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: ROUTES_R1, command: 'show ip route' },
        { name: 'b', text: ROUTES_R1, command: 'show ip route vrf red' },
    ]), []);
});

test('sameCommandGroups: different commands, empty inputs and too-common first lines give no hint', () => {
    assert.deepEqual(H.sameCommandGroups([{ name: 'r1', text: ROUTES_R1 }, { name: 'ver', text: VERSION }]), []);
    assert.deepEqual(H.sameCommandGroups([{ name: 'a', text: '' }, { name: 'b', text: '\n  \n' }]), [], 'empty tabs');
    assert.deepEqual(H.sameCommandGroups([{ name: 'a', text: '{\n "a": 1\n}' }, { name: 'b', text: '{\n "b": 2\n}' }]), [], 'a lone brace');
    assert.deepEqual(H.sameCommandGroups([{ name: 'a', text: '-------\nx' }, { name: 'b', text: '-------\ny' }]), [], 'a rule');
    assert.deepEqual(H.sameCommandGroups([{ name: 'only', text: ROUTES_R1 }]), [], 'one input');
    assert.deepEqual(H.sameCommandGroups(null), []);
});

test('sameCommandGroups: several groups, each in tab order', () => {
    assert.deepEqual(H.sameCommandGroups([
        { name: 'v1', text: VERSION },
        { name: 'r1', text: ROUTES_R1 },
        { name: 'v2', text: VERSION },
        { name: 'r2', text: ROUTES_R2 },
        { name: 'r3', text: ROUTES_R1 },
    ]), [['v1', 'v2'], ['r1', 'r2', 'r3']]);
});

test('groupKey is the same whatever the order', () => {
    assert.equal(H.groupKey(['b', 'a']), H.groupKey(['a', 'b']));
    assert.notEqual(H.groupKey(['a', 'b']), H.groupKey(['a', 'c']));
});

// ---- merging --------------------------------------------------------------

test('mergeInputs keeps every capture whole in the first input, in its place', () => {
    const inputs = { ver: VERSION, r1: ROUTES_R1, mid: 'x\n', r2: ROUTES_R2 };
    const m = H.mergeInputs(inputs, ['r1', 'r2']);
    assert.equal(m.name, 'r1');
    assert.deepEqual(Object.keys(m.inputs), ['ver', 'r1', 'mid']);
    assert.equal(m.inputs.r1, `${ROUTES_R1.trimEnd()}\n\n${ROUTES_R2.trimEnd()}\n`);
    assert.ok(m.inputs.r1.includes(ROUTES_R1.trimEnd()) && m.inputs.r1.includes(ROUTES_R2.trimEnd()));
    assert.equal(m.inputs.ver, VERSION);
    assert.throws(() => H.mergeInputs(inputs, ['r1']), /two or more/);
    assert.throws(() => H.mergeInputs(inputs, ['r1', 'gone']), /two or more/);
});

test('retargetTemplateInputs points input= at the merged input, listed once', () => {
    const t = '<group name="a" input="r1">\n{{ x }}\n</group>\n<group name="b" input=\'r2, ver\'>\n{{ y }}\n</group>\n<group name="c" input="r1,r2">\n{{ z }}\n</group>\n<group name="d" input="ver">\n</group>';
    assert.equal(H.retargetTemplateInputs(t, ['r2'], 'r1'),
        '<group name="a" input="r1">\n{{ x }}\n</group>\n<group name="b" input=\'r1,ver\'>\n{{ y }}\n</group>\n<group name="c" input="r1">\n{{ z }}\n</group>\n<group name="d" input="ver">\n</group>');
    assert.equal(H.retargetTemplateInputs('{{ a }}', ['r2'], 'r1'), '{{ a }}');
});
