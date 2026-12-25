// Pins for the leftovers of #519, #520 and #696 that stay as they are
// (known limits, generate-core/67), each with a twin that reads right.
// Each item is measured on generate-core/67: its reading is right (values
// whole, under names or groups the issue wants otherwise) or loud (gate 1
// fails); none is a silent wrong value. No rule from positions and spacing
// alone was found that reads them better without turning other shapes
// silent (#695, #973). Run from the repo root:
//   node --test editor/test/*.test.js
// The inputs are invented (documentation-range addresses, made-up names).
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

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

const named = texts => texts.map((text, i) => ({ name: `s${i + 1}`, text }));

async function check(bridge, texts) {
    const samples = named(texts);
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    const out = r.samples.map(s => s.output && s.output[0]);
    return { tpl, r, out, fail: JSON.stringify(r.gate1.failures) + '\n' + tpl + '\n' + JSON.stringify(out) };
}

const rules = r => (r.gate1.failures || []).map(f => f.rule);
// The list groups of a sample's output: { name: records }.
const lists = o => Object.fromEntries(Object.entries(o || {}).filter(([, v]) => Array.isArray(v)));

// --- #519: rows with different key sets (optional keys) ---
// One template line per key sequence in one entries* group: every value is
// read right, but a key set no sample shows is unmatched (loud). One line
// with an optional `comment=` would need an optional literal, which the
// template allowlist can't express (owner, #595).
const KOPT = [
    ' 0  name=ether1 mtu=1500 type=ether\n 1  name=ether2 mtu=1500 comment=uplink type=ether\n 2  name=ether3 mtu=9000 type=ether\n',
    ' 0  name=sfp1 mtu=1500 type=ether\n 1  name=sfp2 mtu=1500 comment=core type=ether\n',
];

test('#519 known limit: rows with an optional key are one group, one line per key set, every value right', withEngine(async (t, bridge) => {
    const { tpl, r, out, fail } = await check(bridge, KOPT);
    assert.equal(r.gate1.passed, true, fail);
    assert.equal(tpl.split('\n').filter(l => l.includes('name={{')).length, 2, fail);
    assert.deepEqual(Object.keys(out[0]), ['entries'], fail);
    assert.deepEqual(out[0].entries.map(x => [x.name, x.mtu, x.comment, x.type]),
        [['ether1', 1500, undefined, 'ether'], ['ether2', 1500, 'uplink', 'ether'], ['ether3', 9000, undefined, 'ether']], fail);
}));

test('#519 known limit: rows with an optional key are read by one template line', { todo: 'the allowlist has no optional literal key= (#595)' }, withEngine(async (t, bridge) => {
    const { tpl, fail } = await check(bridge, KOPT);
    assert.equal(tpl.split('\n').filter(l => l.includes('name={{')).length, 1, fail);
}));

test('#519 twin: rows of one key set are one line', withEngine(async (t, bridge) => {
    const { tpl, r, out, fail } = await check(bridge, KOPT.map(s => s.replace(/ comment=\S+/g, '')));
    assert.equal(r.gate1.passed, true, fail);
    assert.equal(tpl.split('\n').filter(l => l.includes('name={{')).length, 1, fail);
    assert.equal(out[0].entries.length, 3, fail);
}));

// --- #519: a key with a digit on a line that reads one row ---
// Since #983 such a key is literal where every line holding it reads two
// or more rows. Where one line reads a single row, the key stays a
// `<name>_key` capture on every line (one name for the field in every
// record), so records carry a constant `l2mtu_key: "l2mtu"`; the values
// are right.
const KONE = [' 0  name=ether1 mtu=1500 l2mtu=1598\n 1  name=ether2 mtu=1500 l2mtu=1598\n 2  name=ether3 mtu=1500 max-l2mtu=9000 l2mtu=1598\n'];

test('#519 known limit: a digit key on a line that reads one row stays a <name>_key capture, values right', withEngine(async (t, bridge) => {
    const { r, out, fail } = await check(bridge, KONE);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(out[0].entries.map(x => [x.l2mtu_key, x.l2mtu, x.max_l2mtu]),
        [['l2mtu', 1598, undefined], ['l2mtu', 1598, undefined], ['l2mtu', 1598, 9000]], fail);
}));

test('#519 known limit: no record carries a constant <name>_key field', { todo: 'a key read on one row stays captured (#983)' }, withEngine(async (t, bridge) => {
    const { out, fail } = await check(bridge, KONE);
    assert.ok(out[0].entries.every(x => Object.keys(x).every(k => !k.endsWith('_key'))), fail);
}));

test('#519 twin: with max-l2mtu on two rows, both keys are literal and no record has a _key field', withEngine(async (t, bridge) => {
    const { tpl, r, out, fail } = await check(bridge, [KONE[0] + ' 3  name=ether4 mtu=1500 max-l2mtu=9216 l2mtu=1598\n']);
    assert.equal(r.gate1.passed, true, fail);
    assert.match(tpl, / max-l2mtu=\{\{ max_l2mtu /, fail);
    assert.ok(out[0].entries.every(x => Object.keys(x).every(k => !k.endsWith('_key'))), fail);
}));

// --- #519: colN where a column has no type and no connecting word ---
// A header-less column is named by its values' type (ip, prefix, mac,
// interface, age) or by a connecting word before it (`metric`). A word in
// every row that is no connecting word (`route`, `tag`) is read as a
// value, so it and the number after it are col1, col3 and col4. Reading
// any word constant in the samples as a label would make values that are
// constant in the samples literal (an unseen row with another value
// unmatched), and choosing label words by their text is a text cue.
const LABEL = [
    'route 192.0.2.0/24 tag 100 metric 20\nroute 198.51.100.0/24 tag 200 metric 30\n',
    'route 203.0.113.0/24 tag 300 metric 40\n',
];

test('#519 known limit: a label word that is no connecting word is a colN value, values right', withEngine(async (t, bridge) => {
    const { r, out, fail } = await check(bridge, LABEL);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(out[0].rows[0], { col1: 'route', prefix: '192.0.2.0/24', col3: 'tag', col4: 100, metric: 20 }, fail);
}));

test('#519 known limit: `tag 100` names its value tag', { todo: 'label words are found from a word list (connecting words), never from the text alone' }, withEngine(async (t, bridge) => {
    const { out, fail } = await check(bridge, LABEL);
    assert.equal(out[0].rows[0].tag, 100, fail);
}));

test('#519 twin: a connecting word (`metric`) is literal and names the number after it', withEngine(async (t, bridge) => {
    const { tpl, out, fail } = await check(bridge, LABEL);
    assert.match(tpl, / metric \{\{ metric \| DIGIT \| to_int \}\}/, fail);
    assert.deepEqual(out[1].rows.map(x => x.metric), [40], fail);
}));

// --- #519: NX-OS `show ip route` next hops ---
// A `*via` line of another shape (`, direct` with no protocol cells) is a
// line of the prefix's group with names of its own (via_2, via_3, via_4),
// and the next hops' cells with no type are col4, col6, col7. The values
// are right; on the ntc sample of the command gate 1 fails (double-match).
const VIA = '192.0.2.0/24, ubest/mbest: 1/0\n    *via 198.51.100.1, Eth1/1, [110/41], 3w2d, ospf-1, intra\n198.51.100.0/24, ubest/mbest: 2/0\n    *via 198.51.100.1, Eth1/1, [110/41], 3w2d, ospf-1, intra\n    *via 198.51.100.2, Eth1/2, [110/41], 3w2d, ospf-1, intra\n';
const VIA_DIRECT = '203.0.113.0/24, ubest/mbest: 1/0, attached\n    *via 203.0.113.1, Vlan10, [0/0], 5d01h, direct\n';

test('#519 known limit: a *via line of another shape gets names of its own (via_2…), values right', withEngine(async (t, bridge) => {
    const { r, out, fail } = await check(bridge, [VIA + VIA_DIRECT]);
    assert.equal(r.gate1.passed, true, fail);
    const p = out[0].prefixes;
    assert.deepEqual(p[0].rows[0], { ip: '198.51.100.1', interface: 'Eth1/1', col4: '110/41', uptime: '3w2d', col6: 'ospf-1', col7: 'intra' }, fail);
    assert.equal(p[2].via, '203.0.113.1', fail);
    assert.equal(p[2].via_2, 'Vlan10', fail);
}));

test('#519 known limit: every next hop is a row of one group with one set of names', { todo: 'one table\'s rows of another token signature are lines of their own (#520)' }, withEngine(async (t, bridge) => {
    const { out, fail } = await check(bridge, [VIA + VIA_DIRECT]);
    assert.equal(out[0].prefixes[2].rows && out[0].prefixes[2].rows[0].ip, '203.0.113.1', fail);
}));

test('#519 twin: next hops of one shape are rows of one group', withEngine(async (t, bridge) => {
    const { r, out, fail } = await check(bridge, [VIA]);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(out[0].prefixes.map(p => p.rows.map(x => x.ip)), [['198.51.100.1'], ['198.51.100.1', '198.51.100.2']], fail);
}));

// --- #519: NX-OS `show port-channel summary` ---
// The stacked header (`Port-` over `Channel`), the member list that wraps
// to a line of its own and a row with `--` for no members are read as
// sections and statements: gate 1 fails (loud).
const PC_HEAD = 'Flags:  D - Down        P - Up in port-channel (members)\n        I - Individual  H - Hot-standby (LACP only)\n--------------------------------------------------------------------------------\nGroup Port-       Type     Protocol  Member Ports\n      Channel\n--------------------------------------------------------------------------------\n';
const PC = PC_HEAD + '1     Po1(SU)     Eth      LACP      Eth1/1(P)    Eth1/2(P)\n2     Po2(SU)     Eth      LACP      Eth1/3(P)    Eth1/4(P)\n                                     Eth1/5(P)\n3     Po3(SD)     Eth      NONE      --\n';

test('#519 known limit: show port-channel summary fails gate 1', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, [PC]);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(rules(r).includes('unmatched-line'), fail);
}));

test('#519 known limit: show port-channel summary reads one record per channel', { todo: 'a stacked hyphenated header and wrapped member lists have no positions-only reading' }, withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, [PC]);
    assert.equal(r.gate1.passed, true, fail);
}));

test('#519 twin: the same table with a one-line header and rows of one shape reads one record per channel', withEngine(async (t, bridge) => {
    const text = '--------------------------------------------------------------------------------\nGroup Port-Channel  Type     Protocol  Member Ports\n--------------------------------------------------------------------------------\n1     Po1(SU)       Eth      LACP      Eth1/1(P)    Eth1/2(P)\n2     Po2(SU)       Eth      LACP      Eth1/3(P)    Eth1/4(P)\n3     Po3(SD)       Eth      LACP      Eth1/5(D)    Eth1/6(D)\n';
    const { r, out, fail } = await check(bridge, [text]);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(out[0].groups.map(x => [x.group, x.port_channel, x.protocol]), [[1, 'Po1(SU)', 'LACP'], [2, 'Po2(SU)', 'LACP'], [3, 'Po3(SD)', 'LACP']], fail);
}));

// --- #519: ARP rows of other shapes in group s* ---
// Rows of another token signature (`<incomplete>`, `PERM`) are a group of
// their own, named from the rows' lead (`?` gives `s`), with names of
// their own (value, value_2, at, ether_perm). Every value is whole; the
// records are split over two lists (#520).
const ARP = [
    '? (192.0.2.6) at 00:01:02:03:04:c8 [ether]  on vlan1\n? (192.0.2.10) at 00:01:02:03:04:90 [ether]  on vlan2\n? (192.0.2.8) at <incomplete>  on vlan4\n? (192.0.2.4) at 00:01:02:03:04:05 [ether] PERM on eth0\n',
    '? (198.51.100.6) at 00:01:02:03:04:c9 [ether]  on vlan7\n? (198.51.100.7) at 00:01:02:03:04:ca [ether]  on vlan8\n',
];

test('#519 known limit: ARP rows of other shapes are a second group s*, values whole', withEngine(async (t, bridge) => {
    const { r, out, fail } = await check(bridge, ARP);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(Object.keys(lists(out[0])).sort(), ['rows', 's'], fail);
    assert.deepEqual(out[0].s, [{ value: '192.0.2.8', value_2: 'vlan4' }, { value: '192.0.2.4', at: '00:01:02:03:04:05', ether_perm: 'eth0' }], fail);
}));

test('#519 known limit: every ARP row is a record of one group', { todo: 'one table\'s rows of another token signature are a group of their own (#520)' }, withEngine(async (t, bridge) => {
    const { out, fail } = await check(bridge, ARP);
    assert.deepEqual(Object.keys(lists(out[0])), ['rows'], fail);
}));

test('#519 twin: ARP rows of one shape are one group rows*', withEngine(async (t, bridge) => {
    const texts = [ARP[0].replace('? (192.0.2.8) at <incomplete>  on vlan4\n', '').replace('[ether] PERM on', '[ether]  on'), ARP[1]];
    const { r, out, fail } = await check(bridge, texts);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(Object.keys(lists(out[0])), ['rows'], fail);
    assert.deepEqual(out[0].rows.map(x => x.interface), ['vlan1', 'vlan2', 'eth0'], fail);
}));

// --- #520: one table split by token signature ---
// Traceroute hops that time out (`  2 * * *`) are another token
// signature: a sibling group rows_2* (or one statement of the info group
// where one sample has one). Every value is whole; the hops are split
// over two lists. Joining them would decide one table from rows of
// another shape with no header over them, as a following table is laid
// out (#695, #973).
const TR_HEAD = 'Tracing the route to 192.0.2.9\n\n';
const hop = (n, ip) => `${String(n).padStart(3)} ${ip} 4 msec 2 msec 2 msec\n`;
const lost = n => `${String(n).padStart(3)} * * *\n`;
const TR = [TR_HEAD + hop(1, '198.51.100.1') + lost(2) + lost(3) + hop(4, '192.0.2.9'), TR_HEAD + hop(1, '198.51.100.1') + hop(2, '192.0.2.77')];

test('#520 known limit: timed-out hops are a sibling group rows_2, values whole', withEngine(async (t, bridge) => {
    const { r, out, fail } = await check(bridge, TR);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(out[0].rows.map(x => [x.col1, x.ip]), [[1, '198.51.100.1'], [4, '192.0.2.9']], fail);
    assert.deepEqual(out[0].rows_2.map(x => x.col1), [2, 3], fail);
}));

test('#520 known limit: every hop is a record of one group', { todo: 'no positions-only rule tells one table\'s rows of another signature from another table' }, withEngine(async (t, bridge) => {
    const { out, fail } = await check(bridge, TR);
    assert.deepEqual(Object.keys(lists(out[0])), ['rows'], fail);
    assert.equal(out[0].rows.length, 4, fail);
}));

test('#520 twin: hops of one signature are one group, rows at one- and two-space indents included', withEngine(async (t, bridge) => {
    const texts = [TR_HEAD + hop(1, '198.51.100.1') + hop(2, '198.51.100.5') + hop(9, '203.0.113.9') + hop(10, '192.0.2.9'), TR[1]];
    const { r, out, fail } = await check(bridge, texts);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(Object.keys(lists(out[0])), ['rows'], fail);
    assert.deepEqual(out[0].rows.map(x => x.col1), [1, 2, 9, 10], fail);
}));

// --- #696: sibling sections named from values ---
// Section rows whose cells are all words (`rule-a  allow  any`) are read
// as statements led by a value: groups named from values (rule_a,
// rule_d), with lines the other samples don't share. Gate 1 fails (loud),
// as it must where the reading would be guessed (#695).
const SIBS = [
    'inbound:\n  rule-a   allow  192.0.2.0/24\n  rule-b   deny   any\noutbound:\n  rule-c   allow  198.51.100.0/24\n',
    'lab-zone:\n  rule-d   allow  203.0.113.0/24\n  rule-e   deny   any\n',
];

test('#696 known limit: sections of word rows are groups named from values and fail gate 1', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, SIBS);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(rules(r).includes('unmatched-line'), fail);
    assert.match(tpl, /<group name="rule_a">/, fail);
}));

test('#696 known limit: sections of word rows are read as one table of rules', { todo: 'a row of words only has no positions-only reading as a row (#557, #973)' }, withEngine(async (t, bridge) => {
    const { r, out, fail } = await check(bridge, SIBS);
    assert.equal(r.gate1.passed, true, fail);
    assert.equal(out[0].rows.length, 3, fail);
}));

test('#696 twin: the same sections with a typed cell in every row read one table of rules', withEngine(async (t, bridge) => {
    const texts = SIBS.map(s => s.replace(/deny   any/g, 'deny   192.0.2.0/24'));
    const { r, out, fail } = await check(bridge, texts);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(out[0].rows.map(x => [x.col1, x.col2, x.prefix]),
        [['rule-a', 'allow', '192.0.2.0/24'], ['rule-b', 'deny', '192.0.2.0/24'], ['rule-c', 'allow', '198.51.100.0/24']], fail);
}));

// --- #696: void line against data line (double match) ---
// A port list that wraps to lines of its own under `Untagged Ports:` is a
// section that also matches the record's `Untagged Ports: {{ … }}` line:
// gate 1 fails on double-match (loud). #695 handed such a void line to
// the data line and was reverted: it read wrong values that look right.
const VLAN = ' VLAN ID: 1\n Name: default\n Tagged   Ports:   none\n Untagged Ports:\n    GigabitEthernet1/0/1     GigabitEthernet1/0/2\n    GigabitEthernet1/0/3\n\n VLAN ID: 10\n Name: lab\n Tagged   Ports:\n    GigabitEthernet1/0/4\n Untagged Ports:   none\n';

test('#696 known limit: a wrapped port list fails gate 1 on double-match', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, [VLAN]);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(rules(r).includes('double-match'), fail);
}));

test('#696 known limit: a wrapped port list is read into its VLAN record', { todo: 'double matches stay loud unless every value reads right (#695)' }, withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, [VLAN]);
    assert.equal(r.gate1.passed, true, fail);
}));

test('#696 twin: port lists on the label\'s line read one record per VLAN', withEngine(async (t, bridge) => {
    const text = ' VLAN ID: 1\n Name: default\n Tagged   Ports:   none\n Untagged Ports:   GigabitEthernet1/0/1\n\n VLAN ID: 10\n Name: lab\n Tagged   Ports:   GigabitEthernet1/0/4\n Untagged Ports:   none\n';
    const { r, out, fail } = await check(bridge, [text]);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(out[0].vlan_ids.map(x => [x.vlan_id, x.untagged_ports, x.tagged_ports]), [[1, 'GigabitEthernet1/0/1', 'none'], [10, 'none', 'GigabitEthernet1/0/4']], fail);
}));
