// Tests for #966 item 6 (#925 item 2): a table row whose first cell is
// empty. Its first word then sits under a later header cell, so the row
// is indented more than the header and the rows. It was read as a line
// nested under the row before it: the table became sections with junk
// names ("name", "name_2"), and gate 1 passed (silent). It is now a row of
// the table when each of its cells starts where a header cell after the
// first starts, and the row above it fills each of those columns. By
// positions only. Run from the repo root:
//   node --test editor/test/*.test.js
// The inputs are invented (documentation IPs, made-up names).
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

async function check(bridge, samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { tpl, r, fail: JSON.stringify(r.gate1.failures) + '\n' + tpl };
}

function records(data) {
    const out = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if (Object.values(x).every(v => v === null || typeof v !== 'object')) out.push(x);
            else Object.values(x).forEach(walk);
        }
    };
    walk(data);
    return out;
}

async function parse(bridge, tpl, text) {
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    return records(p.data);
}

/** drop leaves out a record's empty values (an empty optional cell reads ""). */
const drop = recs => recs.map(x => Object.fromEntries(Object.entries(x).filter(([, v]) => v !== '')));

const RX = [
    'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n12345    eth0   1500  678      up\n         eth1   9000           down\n55       eth2   1500  9        up\n',
    'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n7        gi3    1500  12       up\n         gi4    9000  44       down\n',
];

test('#966.6 a row with an empty first cell under a numeric first column is a row of the table', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(RX));
    assert.equal(r.gate1.passed, true, fail);
    assert.match(tpl, /<group name="rx_pkts\*">/, tpl);
    assert.doesNotMatch(tpl, /name_2|sections/, tpl);
    assert.deepEqual(drop(await parse(bridge, tpl, RX[0])), [
        { rx_pkts: 12345, name: 'eth0', mtu: 1500, tx_pkts: 678, state: 'up' },
        { name: 'eth1', mtu: 9000, state: 'down' },
        { rx_pkts: 55, name: 'eth2', mtu: 1500, tx_pkts: 9, state: 'up' },
    ], fail);
    assert.deepEqual(drop(await parse(bridge, tpl, RX[1])), [
        { rx_pkts: 7, name: 'gi3', mtu: 1500, tx_pkts: 12, state: 'up' },
        { name: 'gi4', mtu: 9000, tx_pkts: '44', state: 'down' },
    ], fail);
}));

test('#966.6 the same with a first column of words: the empty cell, not the column\x27s kind, is what counts', withEngine(async (t, bridge) => {
    const texts = RX.map(x => x.replace('RX-PKTS', 'PEER   ').replace('12345  ', 'abc0   ').replace(/^55   /m, 'abc5 ').replace(/^7    /m, 'xy7  '));
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(drop(await parse(bridge, tpl, texts[0])).map(x => [x.peer, x.name, x.state]), [['abc0', 'eth0', 'up'], [undefined, 'eth1', 'down'], ['abc5', 'eth2', 'up']], fail);
}));

test('#966.6 twin: the same table with every first cell filled reads as before', withEngine(async (t, bridge) => {
    const texts = [RX[0].replace('         eth1', '3        eth1'), RX[1].replace('         gi4', '9        gi4')];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.doesNotMatch(tpl, /^ +\{\{/m, tpl);
    assert.deepEqual(drop(await parse(bridge, tpl, texts[1])).map(x => x.rx_pkts), [7, 9], fail);
}));

// The row above must fill each column the indented line fills: a line
// that fills the columns its row left empty goes on that row (a RouterOS
// comment row "1   ;;; test ip1" over its address line), and stays as it
// was read before.
test('#966.6 a line that fills the columns the row above left empty is not read as a row of its own', withEngine(async (t, bridge) => {
    const text = 'Flags: X - disabled, D - dynamic\n #   ADDRESS            NETWORK         INTERFACE\n 0   192.0.2.6/30       192.0.2.4       ether1\n 1   ;;; test ip1\n     198.51.100.5/27    198.51.100.0    vlan1\n 2   203.0.113.53/24    203.0.113.0     lte1\n';
    const { tpl } = await check(bridge, named([text]));
    const recs = await parse(bridge, tpl, text);
    assert.ok(!recs.some(x => Object.values(x).includes(';;;')), `${JSON.stringify(recs)}\n${tpl}`);
    assert.ok(recs.some(x => Object.values(x).includes('ip1') && Object.values(x).includes('198.51.100.5/27')), `${JSON.stringify(recs)}\n${tpl}`);
}));

// A line under a row whose cells don't start where header cells do is
// still nested under it, as before.
test('#966.6 an indented line off the header\x27s cells stays a nested line', withEngine(async (t, bridge) => {
    const text = 'PORT   NAME   MTU   STATE\n1      eth0   1500  up\n         note  for eth0\n2      eth1   9000  down\n         note  for eth1\n';
    const { tpl } = await check(bridge, named([text]));
    const recs = await parse(bridge, tpl, text);
    assert.ok(!recs.some(x => x.name === 'note' || x.mtu === 'note'), `${JSON.stringify(recs)}\n${tpl}`);
}));

// An unseen row with an empty first cell, its other cells of the kinds the
// samples show, reads right.
test('#966.6 an unseen row with an empty first cell reads right', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(RX));
    assert.equal(r.gate1.passed, true, fail);
    const recs = drop(await parse(bridge, tpl, 'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n9        eth7   1500  3        up\n         eth8   1500  5        down\n'));
    assert.deepEqual(recs, [{ rx_pkts: 9, name: 'eth7', mtu: 1500, tx_pkts: 3, state: 'up' }, { name: 'eth8', mtu: 1500, tx_pkts: '5', state: 'down' }], fail);
}));

// #925.2 (#829 item 8): a sample whose first row right under the header
// has its first cell empty. That row sets the rows' indent, so the table
// is not found there; gate 1 fails (loud), as on base.
test('#966.6 known limit: an empty first cell in the first row under the header stays loud', withEngine(async (t, bridge) => {
    const texts = [
        'ID   NAME    MTU   STATE\n1    eth0    1500  up\n     eth1    9000  down\n3    eth2    1500  up\n',
        'ID   NAME    MTU   STATE\n     gi1     1500  up\n12   gi2     9000  down\n',
    ];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#966.6 known limit: an empty first cell in the first row under the header is read as a row', { todo: 'the first row under the header sets the rows\x27 indent' }, withEngine(async (t, bridge) => {
    const texts = [
        'ID   NAME    MTU   STATE\n1    eth0    1500  up\n     eth1    9000  down\n3    eth2    1500  up\n',
        'ID   NAME    MTU   STATE\n     gi1     1500  up\n12   gi2     9000  down\n',
    ];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
}));

// A right-aligned value in a row with an empty first cell ends where its
// header cell ends ("6472" under "SPEED"), so the row is matched by its
// cells' ends too. Matched by starts only, the rule took the first such
// row and not the next, and the table was cut in two there: a tx_pkts
// group over the first rows and a sections group over the rest, a lucky
// right on generate-core/67 (its values, under made-up names) gone loud.
const RA = [
    'TX-PKTS    Age        Port       SPEED\n11         po7        eth22         40\n6790       gi5        srv-429    33188\n521827     po3        eth43     338013\n',
    'TX-PKTS    Age        Port       SPEED\n24784      po6        active       987\n           po1        srv-460    14920\n386699     xe-0/0/38  eth51     305403\n           gi72       Gi0/3       6472\n           eth99      eth97      64371\n2837       xe-0/0/23  eth68        887\n',
];

test('#966.6 a right-aligned value in a row with an empty first cell matches its header cell by its end', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(RA));
    assert.equal(r.gate1.passed, true, fail);
    assert.match(tpl, /<group name="tx_pkts\*">/, tpl);
    assert.doesNotMatch(tpl, /sections|name_2|interface/, tpl);
    assert.deepEqual(drop(await parse(bridge, tpl, RA[1])), [
        { tx_pkts: 24784, age: 'po6', port: 'active', speed: 987 },
        { age: 'po1', port: 'srv-460', speed: 14920 },
        { tx_pkts: 386699, age: 'xe-0/0/38', port: 'eth51', speed: 305403 },
        { age: 'gi72', port: 'Gi0/3', speed: 6472 },
        { age: 'eth99', port: 'eth97', speed: 64371 },
        { tx_pkts: 2837, age: 'xe-0/0/23', port: 'eth68', speed: 887 },
    ], fail);
}));

test('#966.6 all or nothing: a table whose rows stop at an empty-first-cell row off the header cells is read as before', withEngine(async (t, bridge) => {
    // "gi72" starts a column past "Age" and "6472" ends short of "SPEED":
    // that row is no row the rule can place, so none of the table's rows
    // is read by it (generate-core/67's reading, sections), rather than a
    // table cut in two at that row.
    const text = 'TX-PKTS    Age        Port       SPEED\n24784      po6        active       987\n           po1        srv-460    14920\n386699     xe-0/0/38  eth51     305403\n            gi72       Gi0/3     6472\n2837       xe-0/0/23  eth68        887\n';
    const { tpl, r, fail } = await check(bridge, named([text]));
    assert.equal(r.gate1.passed, true, fail);
    assert.doesNotMatch(tpl, /tx_pkts/, tpl);
    assert.match(tpl, /<group name="sections\*">/, tpl);
}));

// All or nothing across samples and headers (fuzzer fzk, #966): where
// the rule would read such a row in one sample and leave a line like it
// in another, or the header it reads under may itself be a row, the
// input is read as before (generate-core/67): loud here, as it was.
const SPEED = [
    '    SPEED    Name     Age\n    srv-976  Gi0/41   989\n    Gi0/33   active   43\n             srv-777  1336\n',
    '    SPEED    Name     Age\n             lab      2\n             eth37    34\n    idle     srv-836  53975\n',
];

test('#966.6 all or nothing: an empty first cell right under the header in another sample turns the rule off for the input', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(SPEED));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#966.6 twin: the sample with its empty-first-cell row under a row reads right alone', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([SPEED[0]]));
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(drop(records(r.samples[0].output)), [
        { speed: 'srv-976', name: 'Gi0/41', age: 989 },
        { speed: 'Gi0/33', name: 'active', age: 43 },
        { name: 'srv-777', age: 1336 },
    ], fail);
}));

const ONE = [
    'PEER       COUNT      TYPE\ndown       Gi0/14     192.0.2.183\n           srv-950\n           edge       198.51.100.180\nsrv-790    Gi0/9      203.0.113.219\n',
    'PEER       COUNT      TYPE\nGi0/42     eth26      198.51.100.136\n           Gi0/32     198.51.100.27\nsrv-719    Gi0/26     198.51.100.110\n',
];

test('#966.6 all or nothing: a one-word line with an empty first cell in another sample turns the rule off for the input', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(ONE));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#966.6 twin: the sample with no such one-word line reads right alone', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([ONE[1]]));
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(drop(records(r.samples[0].output)), [
        { peer: 'Gi0/42', count: 'eth26', type: '198.51.100.136' },
        { count: 'Gi0/32', type: '198.51.100.27' },
        { peer: 'srv-719', count: 'Gi0/26', type: '198.51.100.110' },
    ], fail);
}));

test('#966.6 a header that may be a row of the table above (a row lined up with it right above) reads no row by the rule', withEngine(async (t, bridge) => {
    const SLOT = [
        '    Slot  Cost     Role\n          access   no link\n    dn    Gi0/44   admin down\n    A     alpha    not present\n    64    srv-491  full duplex\n    B     Gi0/18   no link\n          Gi0/4    not present\n',
        '    Slot  Cost     Role\n    A     eth25    full duplex\n    dn    eth62    not present\n          Gi0/7    full duplex\n    59    Gi0/5    full duplex\n',
    ];
    const { r, fail } = await check(bridge, named(SLOT));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#966.6 #923 an empty-first-cell row with a cell of words one space apart is not read by the rule', withEngine(async (t, bridge) => {
    const TX = [
        'TX-PKTS         TYPE     Peer     Tx Bytes\n203.0.113.251   eth31    access   full duplex\n                eth78    down     no link\n198.51.100.81   srv-118  mgmt     full duplex\n198.51.100.221  eth24    srv-982  admin down\n                active   srv-63   admin down\n                Gi0/35   srv-548  full duplex\n',
        'TX-PKTS         TYPE     Peer     Tx Bytes\n198.51.100.205  Gi0/27   eth84    full duplex\n192.0.2.73      Gi0/5    srv-865  full duplex\n198.51.100.34   active   Gi0/15   no link\n203.0.113.37    down     srv-621  admin down\n203.0.113.36    mgmt     srv-79   no link\n',
    ];
    const { r, fail } = await check(bridge, named(TX));
    assert.equal(r.gate1.passed, false, fail);
}));
