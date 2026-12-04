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

test('outputLabel says which input the Input pane shows and its item of the output, in the engine\'s order', () => {
    // Tab order r1_routes, r2_routes, version; the engine's (input=, <input>) puts version first.
    const order = ['version', 'r1_routes', 'r2_routes'];
    assert.deepEqual(H.outputLabel(NAMES, 'r2_routes', {}, order), { text: 'Input r2_routes → output item 3 of 3', index: 1, item: 2, total: 3 });
    assert.deepEqual(H.outputLabel(NAMES, 'version', { version: 'show version' }, order),
        { text: 'Input version (show version) → output item 1 of 3', index: 2, item: 0, total: 3 });
    assert.equal(H.outputLabel(NAMES, 'r1_routes', { r1_routes: 'r1_routes' }, NAMES).text, 'Input r1_routes → output item 1 of 3', 'a command equal to the name is not repeated');
});

test('outputLabel with the engine\'s order from a compiled template whose input= and <input> differ from the tabs', () => {
    const EditorInputs = require('../js/inputs.js');
    // Tabs: alpha, zeta, mid. <input name="mid"> comes first, then the
    // groups' input= (zeta), then the rest sorted (alpha).
    const compiled = { Inputs: [{ Name: 'mid' }], Groups: [{ Input: 'zeta' }] };
    const tabs = ['alpha', 'zeta', 'mid'];
    const order = EditorInputs.engineInputOrder(compiled, tabs);
    assert.deepEqual(order, ['mid', 'zeta', 'alpha']);
    assert.equal(H.outputLabel(tabs, 'alpha', {}, order).text, 'Input alpha → output item 3 of 3', 'tab 1 is item 3');
    assert.equal(H.outputLabel(tabs, 'mid', {}, order).text, 'Input mid → output item 1 of 3', 'tab 3 is item 1');
});

test('outputLabel: no item before a parse; "not in the last output" for an input the last parse didn\'t have', () => {
    assert.deepEqual(H.outputLabel(NAMES, 'r2_routes'), { text: 'Input r2_routes', index: 1, item: null, total: null });
    assert.deepEqual(H.outputLabel(NAMES, 'version', {}, ['r1_routes', 'r2_routes']),
        { text: 'Input version → not in the last output; process to see it', index: 2, item: null, total: null });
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

const ROUTES_R1 = 'R1#show ip route\nCodes: L - local, C - connected, S - static\n\nGateway of last resort is not set\n      192.0.2.0/24 is variably subnetted\n';
const ROUTES_R2 = '\n  r2>show ip route\nCodes: L - local,   C - connected, S - static\n\nGateway of last resort is 198.51.100.1\n';
const VERSION = 'Example OS Software, Version 1.2(3)A\nuptime is 3 weeks\n';

test('sameCommandGroups: the first two lines matching (case, spacing and numbers aside) are one command', () => {
    assert.deepEqual(H.sameCommandGroups([
        { name: 'r1', text: ROUTES_R1 },
        { name: 'ver', text: VERSION },
        { name: 'r2', text: ROUTES_R2 },
        { name: 'ver2', text: 'example os software, version 4.5(6)A\nuptime is 12 weeks\n' },
    ]), [['r1', 'r2'], ['ver', 'ver2']]);
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: 'Total 12 routes in table 4\nActive 3 routes in table 4\n' },
        { name: 'b', text: 'total 7 routes in table 10\nactive 1 routes in table 10\n' },
    ]), [['a', 'b']]);
});

test('sameCommandGroups: one matching first line is not enough', () => {
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: 'Total 12 routes in table 4\nInterface ge-0/0/1 is up\n' },
        { name: 'b', text: 'total 7 routes in table 10\nNeighbor 192.0.2.1 is established\n' },
    ]), []);
});

test('sameCommandGroups: a prompt line gives the command typed after it', () => {
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: 'R1#show ip route\nCodes: …\n' },
        { name: 'b', text: 'edge-2.example>  show  ip route\nsomething else\n' },
        { name: 'c', text: 'R1#show version\nExample OS\n' },
        { name: 'd', text: 'RP/0/RSP0/CPU0:edge-3#show version\nother\n' },
    ]), [['a', 'b'], ['c', 'd']]);
});

test('sameCommandGroups: a prompt line wins over a shared header before it', () => {
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: '<rpc-reply xmlns="urn:example">\nuser@edge-1> show route\n' },
        { name: 'b', text: '<rpc-reply xmlns="urn:example">\nuser@edge-1> show interfaces\n' },
    ]), []);
});

test('sameCommandGroups: shared headers do not group different commands (#567 review)', () => {
    const codes = 'Codes: L - local, C - connected, S - static, R - RIP\n       D - EIGRP, EX - EIGRP external\n\n';
    assert.deepEqual(H.sameCommandGroups([
        { name: 'route', text: `${codes}Gateway of last resort is not set\n      192.0.2.0/24 is variably subnetted\n` },
        { name: 'route6', text: `${codes}IPv6 Routing Table - default - 4 entries\nC   2001:db8::/64 [0/0]\n` },
    ]), [], 'a Codes: legend');
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: '<rpc-reply xmlns:junos="http://xml.example.net/junos/1.0">\n<route-information>\n</route-information>\n' },
        { name: 'b', text: '<rpc-reply xmlns:junos="http://xml.example.net/junos/1.0">\n<interface-information>\n</interface-information>\n' },
    ]), [], 'an <rpc-reply> line');
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: '{\n  "routes": [1, 2]\n}\n' },
        { name: 'b', text: '{\n  "interfaces": [1, 2]\n}\n' },
    ]), [], 'JSON');
    const bgp = 'BGP table version is 12, local router ID is 192.0.2.1\nStatus codes: s suppressed, d damped, h history, * valid, > best\n              r RIB-failure, S Stale\nOrigin codes: i - IGP, e - EGP, ? - incomplete\n\n     Network          Next Hop            Metric LocPrf Weight Path\n';
    assert.deepEqual(H.sameCommandGroups([
        { name: 'v4', text: `${bgp} *>  198.51.100.0/24   192.0.2.2                0             0 65001 i\n` },
        { name: 'vpn', text: `${bgp}Route Distinguisher: 65000:1 (default for vrf red)\n *>  203.0.113.0/24   192.0.2.3                0             0 65002 i\n` },
    ]), [], 'BGP table headers');
});

test('sameCommandGroups: a URL is not a prompt', () => {
    assert.doesNotMatch(String(H.textKey('http://x/abc>def\nsecond line here\n')), /^cmd:/);
    assert.equal(H.textKey('R1#show ip route\n'), 'cmd:show ip route');
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: 'see http://example.net/a>show ip route\nfoo bar baz\n' },
        { name: 'b', text: 'http://example.net/b>show ip route\nqux quux corge\n' },
    ]), []);
});

test('sameCommandGroups: the same command (and platform) fields are one command; different ones are not', () => {
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: 'x', command: 'show ip route', platform: 'Example OS' },
        { name: 'b', text: 'y', command: 'Show IP  route', platform: 'example os' },
        { name: 'c', text: 'x', command: 'show ip route', platform: 'Other OS' },
        { name: 'd', text: 'x', command: 'show version', platform: 'Example OS' },
    ]), [['a', 'b']]);
    // A command overrides the text: different commands, same text.
    assert.deepEqual(H.sameCommandGroups([
        { name: 'a', text: VERSION, command: 'show ip route' },
        { name: 'b', text: VERSION, command: 'show ip route vrf red' },
    ]), []);
});

test('sameCommandGroups: different commands, empty inputs and too-common lines give no hint', () => {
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

// ---- merging <input> tags (#567 review) ------------------------------------

test('retargetTemplate renames a merged input\'s <input name=…> tag when the kept input has none', () => {
    const t = '<input name="r2" load="text"/>\n<group name="a" input="r2">\n{{ x }}\n</group>\n';
    assert.deepEqual(H.retargetTemplate(t, ['r2'], 'r1'),
        { template: '<input name="r1" load="text"/>\n<group name="a" input="r1">\n{{ x }}\n</group>\n', error: null });
    const short = "<in name='r2'>\ngroups = \"a\"\n</in>\n";
    assert.equal(H.retargetTemplate(short, ['r2'], 'r1').template, "<in name='r1'>\ngroups = \"a\"\n</in>\n", 'a short tag, with a body');
});

test('retargetTemplate merges routing-only tags of both inputs into the kept one', () => {
    const t = '<input name="r1" groups="a"/>\n<input name="r2" groups="b,a"/>\n<group name="a">\n{{ x }}\n</group>\n<group name="b">\n{{ y }}\n</group>\n';
    assert.deepEqual(H.retargetTemplate(t, ['r2'], 'r1'),
        { template: '<input name="r1" groups="a,b"/>\n<group name="a">\n{{ x }}\n</group>\n<group name="b">\n{{ y }}\n</group>\n', error: null });
    // A tag with no groups= routes to every group: so does the merged one.
    const all = '<input name="r1" groups="a"></input>\n<input name="r2"/>\n';
    assert.equal(H.retargetTemplate(all, ['r2'], 'r1').template, '<input name="r1"></input>\n');
});

test('retargetTemplate refuses tags it cannot merge, and leaves the template', () => {
    const t = '<input name="r1" load="text">\nsome data\n</input>\n<input name="r2" groups="b"/>\n';
    const got = H.retargetTemplate(t, ['r2'], 'r1');
    assert.equal(got.template, t);
    assert.match(got.error, /<input name="r1">.*<input name="r2">/);
    const both = '<input name="r1" groups="a"/>\n<input name="r2" url="captures/r2.txt"/>\n';
    assert.match(H.retargetTemplate(both, ['r2'], 'r1').error, /by hand/);
});

test('retargetTemplate leaves other tags and data lines alone', () => {
    const t = '<input name="ver"/>\n<group name="g" input="r2">\n<i>r2</i> {{ x }}\n</group>\n';
    assert.equal(H.retargetTemplate(t, ['r2'], 'r1').template, '<input name="ver"/>\n<group name="g" input="r1">\n<i>r2</i> {{ x }}\n</group>\n');
});
