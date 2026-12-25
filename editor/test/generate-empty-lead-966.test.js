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

/** byName sorts records by name: two groups of one name list their
 * records group by group, not in line order (the engine's order). */
const byName = recs => recs.slice().sort((x, y) => String(x.name).localeCompare(String(y.name)));

/** drop leaves out a record's empty values (an empty optional cell reads ""). */
const drop = recs => recs.map(x => Object.fromEntries(Object.entries(x).filter(([, v]) => v !== '')));

const RX = [
    'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n12345    eth0   1500           up\n         eth1   9000           down\n55       eth2   1500  9        up\n',
    'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n7        gi3    1500  12       up\n         gi4    9000  44       down\n8        gi5    1500  3        up\n',
];

test('#966.6 a row with an empty first cell under a numeric first column is a row of the table', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(RX));
    assert.equal(r.gate1.passed, true, fail);
    assert.match(tpl, /<group name="rx_pkts\*">/, tpl);
    assert.doesNotMatch(tpl, /name_2|sections/, tpl);
    assert.deepEqual(byName(drop(await parse(bridge, tpl, RX[0]))), [
        { rx_pkts: 12345, name: 'eth0', mtu: 1500, state: 'up' },
        { name: 'eth1', mtu: 9000, state: 'down' },
        { rx_pkts: 55, name: 'eth2', mtu: 1500, tx_pkts: '9', state: 'up' },
    ], fail);
    assert.deepEqual(byName(drop(await parse(bridge, tpl, RX[1]))), [
        { rx_pkts: 7, name: 'gi3', mtu: 1500, tx_pkts: '12', state: 'up' },
        { name: 'gi4', mtu: 9000, tx_pkts: '44', state: 'down' },
        { rx_pkts: 8, name: 'gi5', mtu: 1500, tx_pkts: '3', state: 'up' },
    ], fail);
}));

test('#966.6 the same with a first column of words: the empty cell, not the column\x27s kind, is what counts', withEngine(async (t, bridge) => {
    const texts = RX.map(x => x.replace('RX-PKTS', 'PEER   ').replace('12345  ', 'abc0   ').replace(/^55   /m, 'abc5 ').replace(/^7    /m, 'xy7  '));
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(byName(drop(await parse(bridge, tpl, texts[0]))).map(x => [x.peer, x.name, x.state]), [['abc0', 'eth0', 'up'], [undefined, 'eth1', 'down'], ['abc5', 'eth2', 'up']], fail);
}));

test('#966.6 twin: the same table with every first cell filled reads as before', withEngine(async (t, bridge) => {
    const texts = [RX[0].replace('         eth1', '3        eth1'), RX[1].replace('         gi4', '9        gi4')];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.doesNotMatch(tpl, /^ +\{\{/m, tpl);
    assert.deepEqual(drop(await parse(bridge, tpl, texts[1])).map(x => x.rx_pkts), [7, 9, 8], fail);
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
    assert.deepEqual(recs, [{ rx_pkts: 9, name: 'eth7', mtu: 1500, tx_pkts: '3', state: 'up' }, { name: 'eth8', mtu: 1500, tx_pkts: '5', state: 'down' }], fail);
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
    'TX-PKTS    Age        Port       SPEED\n24784      po6        active       987\n           po1        srv-460    14920\n386699     xe-0/0/38  eth51     305403\n           gi72       Gi0/3       6472\n4096       eth99      eth97      64371\n2837       xe-0/0/23  eth68        887\n',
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
        { tx_pkts: 4096, age: 'eth99', port: 'eth97', speed: 64371 },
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
    '    SPEED    Name     Age    Port\n    srv-976  Gi0/41   989    p1\n    Gi0/33   active   43     p2\n             srv-777  1336   p3\n    Gi0/8    eth3     17     p4\n',
    '    SPEED    Name     Age    Port\n             lab      2      p5\n             eth37    34     p6\n    idle     srv-836  53975  p7\n',
];

test('#966.6 all or nothing: an empty first cell right under the header in another sample turns the rule off for the input', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(SPEED));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#966.6 twin: the sample with its empty-first-cell row under a row reads right alone', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([SPEED[0]]));
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(drop(records(r.samples[0].output)), [
        { speed: 'srv-976', name: 'Gi0/41', age: 989, port: 'p1' },
        { speed: 'Gi0/33', name: 'active', age: 43, port: 'p2' },
        { name: 'srv-777', age: 1336, port: 'p3' },
        { speed: 'Gi0/8', name: 'eth3', age: 17, port: 'p4' },
    ], fail);
}));

const ONE = [
    'PEER       COUNT      TYPE            ZONE\ndown       Gi0/14     192.0.2.183     z1\n           srv-950\n           edge       198.51.100.180  z2\nsrv-790    Gi0/9      203.0.113.219   z3\n',
    'PEER       COUNT      TYPE            ZONE\nGi0/42     eth26      198.51.100.136  z4\n           Gi0/32     198.51.100.27   z5\nsrv-719    Gi0/26     198.51.100.110  z6\n',
];

test('#966.6 all or nothing: a one-word line with an empty first cell in another sample turns the rule off for the input', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(ONE));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#966.6 twin: the sample with no such one-word line reads right alone', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([ONE[1]]));
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(drop(records(r.samples[0].output)), [
        { peer: 'Gi0/42', count: 'eth26', type: '198.51.100.136', zone: 'z4' },
        { count: 'Gi0/32', type: '198.51.100.27', zone: 'z5' },
        { peer: 'srv-719', count: 'Gi0/26', type: '198.51.100.110', zone: 'z6' },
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

// Round 1 (#1038 review r1038a, fuzzer fzq). The rule never reads a line
// that positions can't tell from a row with an empty first cell: a footer
// or total line ending the table ("        Total  2"), the lines of a
// table lined up under the header's later cells ("Peer  Cost" over
// "r1  5"), or such a line left anywhere after the header unplaced. The
// input is then read as before (generate-core/67), byte for byte: loud
// in these inputs, as it was.
const FOOT = [
    "  Port  Name   Vlan  State\n  1     eth0   10    up\n  2     eth1   20    down\n        Total  2\n",
    "  Port  Name   Vlan  State\n  3     eth5   30    up\n  4     eth6   40    up\n  5     eth7   50    down\n        Total  3\n",
];

const SUB = [
    "  Port  Name   Vlan  State\n  1     eth0   10    up\n  2     eth1   20    down\n        Peer   Cost\n        r1     5\n        r2     7\n",
    "  Port  Name   Vlan  State\n  3     eth3   30    up\n        Peer   Cost\n        r9     4\n",
];

const SUMMARY = [
    " Iface      Site     Label             IF\n     5    0xaf4c     203.0.113.178     0x8bca\n     -    0x4a65     203.0.113.253     0x1d30\n    ok    0x37c6     198.51.100.138    0x9d33\n                     Entries           4133\n",
    " Iface      Site     Label             IF\n     0    0x9a75     203.0.113.201     0xcaaf\n    ok    0x5844     192.0.2.131       0xcd1b\n     *    0xb691     198.51.100.74     0x843c\n     X    0xdb21     198.51.100.182    0x9c1d\n          0x8740     192.0.2.82        0x257c\n     *    0xf0fd     198.51.100.193    0x8b30\n     2    0x9047     192.0.2.88        0xbc68\n         Summary                       9537\n",
    " Iface      Site     Label             IF\n     -    0x6636     203.0.113.231     0x6af9\n     X    0x3cba     203.0.113.207     0x3a95\n     U    0x5391     198.51.100.158    0x404b\n    ok    0xf8e7     192.0.2.153       0xc693\n          0x4530     203.0.113.242     0xbad5\n         Entries                       9395\n",
];

const SUBTAB = [
    "    Gateway     Errs    Neighbor     Owner   Metric\n    dynamic     *        7644798     0xda35  Te1/20\n    static      3          88976     0x6e0d  h734\n    Te1/6       8        5140844     0xd39a  blue\n    h662        5              9     0xc846  h839\n                errsx   neighborx\n                ok      4574061\n                2       17991\n                ok      72958\n",
    "    Gateway     Errs    Neighbor     Owner   Metric\n    Te1/24      ok       2764674     0x9cda  ge-7/0/10\n                U           7617     0x2d60  h355\n    Te1/19      X           4176     0xfa59  local\n    Te1/26      9          36213     0x2912  Te1/4\n                errsx   neighborx\n                ok      4574061\n                2       17991\n                ok      72958\n",
];

const LEFT = [
    "   Tag  PRIO  Metric     Uptime\n0x80e7                   6765399\n0x6314  10      3703     53961\n0xe914        837474     897843\n                1795     0\n",
    "   Tag  PRIO  Metric     Uptime\n0x402e                   3414305\n 0x264           803     617\n0x6b68                   15395\n                  96     49\n0x6400        352967     13686\n",
];

const LEFT3 = [
    "    Iface  Octets          RING        ERRS   Lane     Gateway     Drops\n      107                  Te1/14    0x4440   0x9b1f   h440           19\n                           vl2113    0x2158   0x3930   yes            78\n       33  198.51.100.195  lo5       0x8422   0xd803   Te1/15    3883215\n",
    "    Iface  Octets          RING        ERRS   Lane     Gateway     Drops\n   309700  192.0.2.62      lo9       0x940c   0x6388   on            345\n           192.0.2.22      lo3        0xdeb   0xf2fb                 252\n     2592                  bond4     0x9cf3   0xfbcd   h410         4676\n     2369                  lo7       0x8b9f   0xf5ce              232347\n    95123                  bond6     0x5409   0x76fa                7340\n",
    "    Iface  Octets          RING        ERRS   Lane     Gateway     Drops\n      398  198.51.100.170  lo5       0x54b3   0x62e1   h926           77\n      643                  Te1/24    0xb78f   0x32ae   h821            7\n    41204                  lo1       0x62d0   0xa37f   ge-9/0/6  7424557\n                           vl2233    0x9a57   0x1822                 706\n  4577484                  bond7     0xeb45   0xe6ec   Te1/4     4515243\n           203.0.113.246   vl3194    0x6861   0x137b   fail            6\n",
];

const REHDR = [
    "      QUEUE   OCTETS   Uptime  Host\n       8561   h354      92984  ge-6/0/4\n         32   local    672533  Te1/2\n      QUEUE   OCTETS   Uptime  Host\n       8561   h354      92984  ge-6/0/4\n         32   local    672533  Te1/2\n",
    "      QUEUE   OCTETS   Uptime  Host\n       3940   blue      40613  ge-4/0/4\n                        47365  Te1/4\n         62   Te1/32        2  h599\n       4590   Te1/6   8939494  h579\n        382   h914       6014  h549\n    3951809   Te1/14       55  h819\n     388941   h398    7977193  blue\n      QUEUE   OCTETS   Uptime  Host\n       3940   blue      40613  ge-4/0/4\n                        47365  Te1/4\n",
];

test('#966.6 r1038a M1: a total line under the table\x27s columns, its last line, is no row', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(FOOT));
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(!records(r.samples.map(s => s.output)).some(x => x.name === 'Total' && x.vlan !== undefined), fail);
}));

test('#966.6 r1038a M1: a right-aligned summary line ending each table is no row', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(SUMMARY));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#966.6 r1038a M2: a sub-table\x27s header and rows under the header\x27s cells are no rows of the table', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(SUBTAB));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#966.6 r1038a M2: a sub-table\x27s header words are no record, and the column keeps its type', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(SUB));
    const recs = records(r.samples.map(s => s.output));
    assert.ok(!recs.some(x => x.name === 'Peer' || x.vlan === 'Cost'), `${JSON.stringify(recs)}\n${fail}`);
    assert.ok(!recs.some(x => x.vlan === '10'), `${JSON.stringify(recs)}\n${tpl}`);
}));

test('#966.6 r1038a M3: such a row left in another table of another sample turns the rule off for the input', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(LEFT));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#966.6 r1038a M3: the same with three samples, the row in a sections block', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(LEFT3));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#966.6 r1038a M4: a repeated header with such a row under each copy is read as before, never a passing reading with a row lost into sections', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(REHDR));
    assert.equal(r.gate1.passed, false, fail);
}));

// A total line mid-table (fuzzer fzq seeds 9101 and 9112): a row with an
// empty first cell has three cells or more and fills every column past
// the first that the row above fills. "Aggregate  1993" (two cells) and
// "Total  187" under a three-column header are no rows, nor is a line
// that leaves empty a cell the row above fills.
const AGG = [
    "    ERRS       IF        Zone         Site\n    1029                 0x7e08       5:58:53\n                         Aggregate    1993\n    535632     18:08:45  0x36d2       3:36:36\n",
    "    ERRS       IF        Zone         Site\n    1929       12:22:04  0xc69        10:26:03\n    2659       13:08:31  0xb98e       14:50:04\n                         0xa7d7       14:22:13\n    9526375    5:21:31   0x377b       10:12:50\n    82                   0x64fb       23:03:53\n    3699675    15:38:20  0x609b       15:01:45\n",
];

const TOT3 = [
    "  Queue              Site     ZONE\n  198.51.100.78    818586     4833\n                    Total     187\n  192.0.2.135        8612     435\n",
    "  Queue              Site     ZONE\n  198.51.100.254   831241     46\n                        3     1875\n  203.0.113.185        96     0\n  203.0.113.96       1743     8767971\n",
];

const PART = [
    "PORT  NAME   VLAN  MTU   STATE\n1     eth0   10    1500  up\n      eth1   20    9000  down\n3     eth2   30    1500  up\n",
    "PORT  NAME   VLAN  MTU   STATE\n4     gi4    40    1500  up\n      Sum    90    3000\n6     gi6    50    1500  down\n",
];

test('#966.6 r1038a M1: a two-cell total line mid-table is no row', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(AGG));
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(!records(r.samples.map(s => s.output)).some(x => Object.values(x).includes('Aggregate')), fail);
}));

test('#966.6 r1038a M1: a two-cell total line under a three-column header is no row', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(TOT3));
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(!records(r.samples.map(s => s.output)).some(x => Object.values(x).includes('Total')), fail);
}));

test('#966.6 r1038a M1: a line leaving empty a cell the row above fills is no row', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(PART));
    assert.ok(!records(r.samples.map(s => s.output)).some(x => x.name === 'Sum' && x.vlan !== undefined), fail);
}));

test('#966.6 r1038a S4: the column keeps one type on the empty-first-cell line and the others', withEngine(async (t, bridge) => {
    const texts = [RX[0].replace('1500           up', '1500  678      up'), RX[1]].map(x => x.replace('9000           down', '9000  5        down'));
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    const recs = drop(await parse(bridge, tpl, texts[0]));
    assert.deepEqual(recs.map(x => x.tx_pkts), [678, 5, 9], fail);
    assert.deepEqual(drop(await parse(bridge, tpl, texts[1])).map(x => x.tx_pkts), [12, 44, 3], fail);
}));

// Known limits of the position guard: a row with an empty first cell that
// leaves a further cell empty where the row above fills it, or that has
// two cells only, is laid out as a total line is; the rule stays off
// (loud, as on generate-core/67). A total line filling every column past
// the first, three cells or more, is laid out as such a row and read as
// one (#973: positions can't tell them apart).
const RX_GAP = [RX[0].replace('1500           up', '1500  678      up'), RX[1]];

test('#966.6 known limit: a row with an empty first cell and a further empty cell is read as a row', { todo: 'laid out as a total line is (#973)' }, withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(RX_GAP));
    assert.equal(r.gate1.passed, true, fail);
}));

test('#966.6 twin: the same row, the row above leaving that cell empty too, is read as a row', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(RX));
    assert.equal(r.gate1.passed, true, fail);
}));

const SPEED3 = [
    '    SPEED    Name     Age\n    srv-976  Gi0/41   989\n    Gi0/33   active   43\n             srv-777  1336\n    Gi0/8    eth3     17\n',
    '    SPEED    Name     Age\n             lab      2\n             eth37    34\n    idle     srv-836  53975\n',
];

test('#966.6 known limit: a two-cell row with an empty first cell under a three-column header is read as a row', { todo: 'laid out as a total line is (#973)' }, withEngine(async (t, bridge) => {
    const texts = [SPEED3[0], SPEED3[0].replace('srv-976', 'srv-971')];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(records(r.samples.map(s => s.output)).some(x => x.name === 'srv-777' && x.age === 1336), fail);
}));

test('#966.6 known limit: a total line filling every column past the first is read as a row', withEngine(async (t, bridge) => {
    const texts = [RX[0], RX[1].replace('         gi4    9000  44       down', '         Sum    9000  44       all')];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(drop(await parse(bridge, tpl, texts[1])).some(x => x.name === 'Sum'), fail);
}));

// Known limits of round 1: a row with an empty first cell that ends its
// table, or one right under another such row, is laid out as a total
// line or a sub-table's line is; positions don't tell them apart, so the
// rule stays off for the input (stay quiet, #973).
test('#966.6 known limit: a row with an empty first cell ending its table is read as a row', { todo: 'a table\x27s last line laid out so may be a total line (#973)' }, withEngine(async (t, bridge) => {
    const texts = [RX[0], 'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n7        gi3    1500  12       up\n         gi4    9000  44       down\n'];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.match(tpl, /<group name="rx_pkts\*">/, tpl);
}));

test('#966.6 twin: the same row with a row after it is read as a row', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(RX));
    assert.equal(r.gate1.passed, true, fail);
    assert.match(tpl, /<group name="rx_pkts\*">/, tpl);
}));

test('#966.6 known limit: two rows with an empty first cell, one under the other, are read as rows', { todo: 'lines under such a row may be a sub-table\x27s (#973)' }, withEngine(async (t, bridge) => {
    const texts = [RA[0], RA[1].replace('4096       eth99', '           eth99')];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.match(tpl, /<group name="tx_pkts\*">/, tpl);
}));

test('#966.6 twin: with a full row between them, each is read as a row', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(RA));
    assert.equal(r.gate1.passed, true, fail);
    assert.match(tpl, /<group name="tx_pkts\*">/, tpl);
}));
