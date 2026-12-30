// Tests for #966 item 6 (#925 item 2): a table row whose first cell is
// empty, and the shapes laid out like one. Such a row's first word sits
// under a later header cell, so the row is indented more than the header
// and the other rows. The column model reads it as a line nested under
// the row before it, or as a line of its own: sections with made-up
// names, a second group, or a double match (gate 1 fails).
//
// A reading of such rows under the header's names was tried in PR #1038
// (rounds 0 and 1) and dropped by owner decision (2026-12-24). Positions
// can't tell such a row from a total line that fills the same columns
// (`        Total  30    x`), from a sub-table's lines lined up under
// the header's later cells, or from the header and rows of a table that
// follows with no blank line; telling them apart by words such as
// "Total" would be a text cue. So each shape here is a known limit: a
// test pins generate-core/67's reading (gate 1 and what the records
// hold), a todo states the reading wanted, and a twin with the first
// cell filled reads right. Run from the repo root:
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
    return { tpl, r, recs: records(r.samples.map(s => s.output)), fail: JSON.stringify(r.gate1.failures) + '\n' + tpl };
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

/** has: some record holds every key and value of want. */
const has = (recs, want) => recs.some(x => Object.entries(want).every(([k, v]) => x[k] === v));

const RX = [
    'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n12345    eth0   1500  678      up\n         eth1   9000           down\n55       eth2   1500  9        up\n',
    'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n7        gi3    1500  12       up\n         gi4    9000  44       down\n',
];

// Each case: the samples; generate-core/67's gate 1 on them (loud: false;
// silent: true, with the wanted records missing); the records a reading
// under the header's names would give (want, for the todo); and a twin,
// the same samples with the first cells filled (or the extra lines
// gone), with records it reads right (twinWant).
const CASES = [
    {
        id: '#966.6 / #925.2 a row with an empty first cell under a numeric first column (#829 item 6 input)',
        texts: RX,
        g67: true,
        want: [{ name: 'eth1', mtu: 9000, state: 'down' }, { name: 'gi4', mtu: 9000, tx_pkts: 44, state: 'down' }],
        twin: [RX[0].replace('         eth1   9000         ', '3        eth1   9000  5      '), RX[1].replace('         gi4', '9        gi4')],
        twinWant: [{ rx_pkts: 3, name: 'eth1', mtu: 9000, state: 'down' }, { rx_pkts: 9, name: 'gi4', mtu: 9000, tx_pkts: 44, state: 'down' }],
    },
    {
        id: '#966.6 the same with a first column of words',
        texts: RX.map(x => x.replace('RX-PKTS', 'PEER   ').replace('12345  ', 'abc0   ').replace(/^55   /m, 'abc5 ').replace(/^7    /m, 'xy7  ')),
        g67: true,
        want: [{ name: 'eth1', mtu: 9000, state: 'down' }],
        twin: RX.map(x => x.replace('RX-PKTS', 'PEER   ').replace('12345  ', 'abc0   ').replace(/^55   /m, 'abc5 ').replace(/^7    /m, 'xy7  ').replace('         eth1', 'abc1     eth1').replace('         gi4', 'xy4      gi4')),
        twinWant: [{ peer: 'abc1', name: 'eth1', mtu: 9000, state: 'down' }],
    },
    {
        id: '#966.6 a right-aligned value in a row with an empty first cell',
        texts: [
            'TX-PKTS    Age        Port       SPEED\n11         po7        eth22         40\n6790       gi5        srv-429    33188\n521827     po3        eth43     338013\n',
            'TX-PKTS    Age        Port       SPEED\n24784      po6        active       987\n           po1        srv-460    14920\n386699     xe-0/0/38  eth51     305403\n           gi72       Gi0/3       6472\n4096       eth99      eth97      64371\n2837       xe-0/0/23  eth68        887\n',
        ],
        g67: false,
        want: [{ age: 'po1', port: 'srv-460', speed: 14920 }, { age: 'gi72', port: 'Gi0/3', speed: 6472 }],
        twin: [
            'TX-PKTS    Age        Port       SPEED\n11         po7        eth22         40\n6790       gi5        srv-429    33188\n521827     po3        eth43     338013\n',
            'TX-PKTS    Age        Port       SPEED\n24784      po6        active       987\n5          po1        srv-460    14920\n386699     xe-0/0/38  eth51     305403\n8          gi72       Gi0/3       6472\n4096       eth99      eth97      64371\n2837       xe-0/0/23  eth68        887\n',
        ],
        twinWant: [{ tx_pkts: 5, age: 'po1', port: 'srv-460', speed: 14920 }, { tx_pkts: 8, age: 'gi72', port: 'Gi0/3', speed: 6472 }],
    },
    {
        id: '#966.6 / #925.2 (#829 item 8) an empty first cell in the first row under the header',
        texts: [
            'ID   NAME    MTU   STATE\n1    eth0    1500  up\n     eth1    9000  down\n3    eth2    1500  up\n',
            'ID   NAME    MTU   STATE\n     gi1     1500  up\n12   gi2     9000  down\n',
        ],
        g67: false,
        want: [{ name: 'eth1', mtu: 9000, state: 'down' }, { name: 'gi1', mtu: 1500, state: 'up' }],
        twin: [
            'ID   NAME    MTU   STATE\n1    eth0    1500  up\n2    eth1    9000  down\n3    eth2    1500  up\n',
            'ID   NAME    MTU   STATE\n11   gi1     1500  up\n12   gi2     9000  down\n',
        ],
        twinWant: [{ id: 2, name: 'eth1', mtu: 9000, state: 'down' }, { id: 11, name: 'gi1', mtu: 1500, state: 'up' }],
    },
    {
        id: '#966.6 rows with an empty first cell, one of them right under the header',
        texts: [
            '    SPEED    Name     Age    Port\n    srv-976  Gi0/41   989    p1\n    Gi0/33   active   43     p2\n             srv-777  1336   p3\n    Gi0/8    eth3     17     p4\n',
            '    SPEED    Name     Age    Port\n             lab      2      p5\n             eth37    34     p6\n    idle     srv-836  53975  p7\n',
        ],
        g67: false,
        want: [{ name: 'srv-777', age: 1336, port: 'p3' }, { name: 'lab', age: 2, port: 'p5' }],
        twin: [
            '    SPEED    Name     Age    Port\n    srv-976  Gi0/41   989    p1\n    Gi0/33   active   43     p2\n    up       srv-777  1336   p3\n    Gi0/8    eth3     17     p4\n',
            '    SPEED    Name     Age    Port\n    down     lab      2      p5\n    up       eth37    34     p6\n    idle     srv-836  53975  p7\n',
        ],
        twinWant: [{ speed: 'up', name: 'srv-777', age: 1336, port: 'p3' }, { speed: 'down', name: 'lab', age: 2, port: 'p5' }],
    },
    {
        id: '#966.6 a one-word line with an empty first cell',
        texts: [
            'PEER       COUNT      TYPE            ZONE\ndown       Gi0/14     192.0.2.183     z1\n           srv-950\n           edge       198.51.100.180  z2\nsrv-790    Gi0/9      203.0.113.219   z3\n',
            'PEER       COUNT      TYPE            ZONE\nGi0/42     eth26      198.51.100.136  z4\n           Gi0/32     198.51.100.27   z5\nsrv-719    Gi0/26     198.51.100.110  z6\n',
        ],
        g67: false,
        want: [{ count: 'edge', type: '198.51.100.180', zone: 'z2' }, { count: 'Gi0/32', type: '198.51.100.27', zone: 'z5' }],
        twin: [
            'PEER       COUNT      TYPE            ZONE\ndown       Gi0/14     192.0.2.183     z1\nup         edge       198.51.100.180  z2\nsrv-790    Gi0/9      203.0.113.219   z3\n',
            'PEER       COUNT      TYPE            ZONE\nGi0/42     eth26      198.51.100.136  z4\nup         Gi0/32     198.51.100.27   z5\nsrv-719    Gi0/26     198.51.100.110  z6\n',
        ],
        twinWant: [{ peer: 'up', count: 'edge', type: '198.51.100.180', zone: 'z2' }, { peer: 'up', count: 'Gi0/32', type: '198.51.100.27', zone: 'z5' }],
    },
    {
        id: '#966.6 #923 a row with an empty first cell and a cell of words one space apart',
        texts: [
            'TX-PKTS         TYPE     Peer     Tx Bytes\n203.0.113.251   eth31    access   full duplex\n                eth78    down     no link\n198.51.100.81   srv-118  mgmt     full duplex\n198.51.100.221  eth24    srv-982  admin down\n                active   srv-63   admin down\n                Gi0/35   srv-548  full duplex\n',
            'TX-PKTS         TYPE     Peer     Tx Bytes\n198.51.100.205  Gi0/27   eth84    full duplex\n192.0.2.73      Gi0/5    srv-865  full duplex\n198.51.100.34   active   Gi0/15   no link\n203.0.113.37    down     srv-621  admin down\n203.0.113.36    mgmt     srv-79   no link\n',
        ],
        g67: false,
        want: [{ type: 'eth78', peer: 'down', tx_bytes: 'no link' }],
        twin: [
            'TX-PKTS         TYPE     Peer     Tx Bytes\n203.0.113.251   eth31    access   full duplex\n192.0.2.9       eth78    down     no link\n198.51.100.81   srv-118  mgmt     full duplex\n198.51.100.221  eth24    srv-982  admin down\n192.0.2.10      active   srv-63   admin down\n192.0.2.11      Gi0/35   srv-548  full duplex\n',
            'TX-PKTS         TYPE     Peer     Tx Bytes\n198.51.100.205  Gi0/27   eth84    full duplex\n192.0.2.73      Gi0/5    srv-865  full duplex\n198.51.100.34   active   Gi0/15   no link\n203.0.113.37    down     srv-621  admin down\n203.0.113.36    mgmt     srv-79   no link\n',
        ],
        // The header's two-word cell and the values one space apart split in
        // two (#923, pinned in generate-leftovers-966-923.test.js).
        twinWant: [{ tx_pkts: '192.0.2.9', type: 'eth78', peer: 'down', tx: 'no', bytes: 'link' }],
    },
    {
        id: '#966.6 a row with an empty first cell ending its table',
        texts: [RX[0], 'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n7        gi3    1500  12       up\n8        gi5    1500  3        up\n         gi4    9000  44       down\n'],
        g67: false,
        want: [{ name: 'gi4', mtu: 9000, tx_pkts: 44, state: 'down' }],
        twin: [RX[0].replace('         eth1   9000         ', '3        eth1   9000  5      '), 'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n7        gi3    1500  12       up\n8        gi5    1500  3        up\n9        gi4    9000  44       down\n'],
        twinWant: [{ rx_pkts: 9, name: 'gi4', mtu: 9000, tx_pkts: 44, state: 'down' }],
    },
    {
        id: '#966.6 two rows with an empty first cell, one under the other',
        texts: [RX[0], 'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n7        gi3    1500  12       up\n         gi4    9000  44       down\n         gi6    1500  5        up\n8        gi5    1500  3        up\n'],
        g67: true,
        want: [{ name: 'gi4', mtu: 9000, tx_pkts: 44, state: 'down' }, { name: 'gi6', mtu: 1500, tx_pkts: 5, state: 'up' }],
        twin: [RX[0].replace('         eth1   9000         ', '3        eth1   9000  5      '), 'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n7        gi3    1500  12       up\n9        gi4    9000  44       down\n6        gi6    1500  5        up\n8        gi5    1500  3        up\n'],
        twinWant: [{ rx_pkts: 9, name: 'gi4', mtu: 9000, tx_pkts: 44, state: 'down' }, { rx_pkts: 6, name: 'gi6', mtu: 1500, tx_pkts: 5, state: 'up' }],
    },
];

// Lines laid out like a row with an empty first cell that are no rows: a
// total or summary line, a sub-table lined up under the header's later
// cells, a table that follows with no blank line, a repeated header. The
// column model reads each as generate-core/67 does (pinned here); the
// todo is that it is read apart from the table's rows; the twin drops
// those lines, or fills the first cell of the one real such row.
const LIKE = [
    {
        id: '#966.6 a total line ending the table',
        texts: [
            '  Port  Name   Vlan  State\n  1     eth0   10    up\n  2     eth1   20    down\n        Total  2\n',
            '  Port  Name   Vlan  State\n  3     eth5   30    up\n  4     eth6   40    up\n  5     eth7   50    down\n        Total  3\n',
        ],
        g67: false,
        twin: [
            '  Port  Name   Vlan  State\n  1     eth0   10    up\n  2     eth1   20    down\n',
            '  Port  Name   Vlan  State\n  3     eth5   30    up\n  4     eth6   40    up\n  5     eth7   50    down\n',
        ],
        twinWant: [{ port: 2, name: 'eth1', vlan: 20, state: 'down' }],
        no: x => x.name === 'Total' || Object.values(x).includes('Total'),
    },
    {
        id: '#966.6 a total line mid-table filling every column past the first',
        texts: [
            '  Port  Name   Vlan  State\n  1     eth0   10    up\n        Total  30    x\n  2     eth1   20    down\n',
            '  Port  Name   Vlan  State\n  3     eth5   30    up\n        Total  80    y\n  4     eth6   40    up\n  5     eth7   50    down\n',
        ],
        g67: false,
        twin: [
            '  Port  Name   Vlan  State\n  1     eth0   10    up\n  2     eth1   20    down\n',
            '  Port  Name   Vlan  State\n  3     eth5   30    up\n  4     eth6   40    up\n  5     eth7   50    down\n',
        ],
        twinWant: [{ port: 2, name: 'eth1', vlan: 20, state: 'down' }],
        no: x => Object.values(x).includes('Total'),
    },
    {
        id: '#966.6 a two-cell total line mid-table',
        texts: [
            '    ERRS       IF        Zone         Site\n    1029                 0x7e08       5:58:53\n                         Aggregate    1993\n    535632     18:08:45  0x36d2       3:36:36\n',
            '    ERRS       IF        Zone         Site\n    1929       12:22:04  0xc69        10:26:03\n    2659       13:08:31  0xb98e       14:50:04\n                         0xa7d7       14:22:13\n    9526375    5:21:31   0x377b       10:12:50\n    82                   0x64fb       23:03:53\n    3699675    15:38:20  0x609b       15:01:45\n',
        ],
        g67: false,
        twin: [
            '    ERRS       IF        Zone         Site\n    1029                 0x7e08       5:58:53\n    535632     18:08:45  0x36d2       3:36:36\n',
            '    ERRS       IF        Zone         Site\n    1929       12:22:04  0xc69        10:26:03\n    2659       13:08:31  0xb98e       14:50:04\n    4          9:01:12   0xa7d7       14:22:13\n    9526375    5:21:31   0x377b       10:12:50\n    82                   0x64fb       23:03:53\n    3699675    15:38:20  0x609b       15:01:45\n',
        ],
        twinWant: [{ errs: 535632, zone: '0x36d2' }],
        no: x => Object.values(x).includes('Aggregate'),
    },
    {
        id: '#966.6 a right-aligned summary line ending each table',
        texts: [
            ' Iface      Site     Label             IF\n     5    0xaf4c     203.0.113.178     0x8bca\n     -    0x4a65     203.0.113.253     0x1d30\n    ok    0x37c6     198.51.100.138    0x9d33\n                     Entries           4133\n',
            ' Iface      Site     Label             IF\n     0    0x9a75     203.0.113.201     0xcaaf\n    ok    0x5844     192.0.2.131       0xcd1b\n     *    0xb691     198.51.100.74     0x843c\n     X    0xdb21     198.51.100.182    0x9c1d\n     2    0x9047     192.0.2.88        0xbc68\n         Summary                       9537\n',
        ],
        g67: false,
        twin: [
            ' Iface      Site     Label             IF\n     5    0xaf4c     203.0.113.178     0x8bca\n     -    0x4a65     203.0.113.253     0x1d30\n    ok    0x37c6     198.51.100.138    0x9d33\n',
            ' Iface      Site     Label             IF\n     0    0x9a75     203.0.113.201     0xcaaf\n    ok    0x5844     192.0.2.131       0xcd1b\n     *    0xb691     198.51.100.74     0x843c\n     X    0xdb21     198.51.100.182    0x9c1d\n     2    0x9047     192.0.2.88        0xbc68\n',
        ],
        twinWant: [{ site: '0x9047', label: '192.0.2.88', if: '0xbc68' }],
        no: x => Object.values(x).includes('Summary') || Object.values(x).includes('Entries'),
    },
    {
        id: '#966.6 a sub-table lined up under the header\x27s later cells',
        texts: [
            '  Port  Name   Vlan  State\n  1     eth0   10    up\n  2     eth1   20    down\n        Peer   Cost\n        r1     5\n        r2     7\n',
            '  Port  Name   Vlan  State\n  3     eth3   30    up\n        Peer   Cost\n        r9     4\n',
        ],
        g67: true,
        ok67: true,
        twin: [
            '  Port  Name   Vlan  State\n  1     eth0   10    up\n  2     eth1   20    down\n',
            '  Port  Name   Vlan  State\n  3     eth3   30    up\n',
        ],
        twinWant: [{ port: 2, name: 'eth1', vlan: 20, state: 'down' }],
        no: x => x.name === 'Peer' || x.vlan === 'Cost',
    },
    {
        id: '#966.6 a table after a table with no blank line, the first with a row with an empty first cell',
        texts: ['Pri       Pkts            RTT       TX   NAME\nvlan2414  198.51.100.213  362       *    n34\n          198.51.100.94   7         -    yes\nvlan1676  192.0.2.145     83775     S    n17\nTtl       Hold    State\n0x3cba  0xc615    xe-2/2\n0xd551  0x90d1    xe-3/3\n'],
        g67: false,
        twin: ['Pri       Pkts            RTT       TX   NAME\nvlan2414  198.51.100.213  362       *    n34\nvlan9     198.51.100.94   7         -    yes\nvlan1676  192.0.2.145     83775     S    n17\nTtl       Hold    State\n0x3cba  0xc615    xe-2/2\n0xd551  0x90d1    xe-3/3\n'],
        twinWant: [{ pri: 'vlan9', pkts: '198.51.100.94', rtt: 7 }],
        no: x => x.pri === 'Ttl' || x.pkts === 'Hold',
    },
    {
        id: '#966.6 a repeated header with a row with an empty first cell under each copy',
        texts: [
            '      QUEUE   OCTETS   Uptime  Host\n       8561   h354      92984  ge-6/0/4\n         32   local    672533  Te1/2\n      QUEUE   OCTETS   Uptime  Host\n       8561   h354      92984  ge-6/0/4\n         32   local    672533  Te1/2\n',
            '      QUEUE   OCTETS   Uptime  Host\n       3940   blue      40613  ge-4/0/4\n                        47365  Te1/4\n         62   Te1/32        2  h599\n       4590   Te1/6   8939494  h579\n      QUEUE   OCTETS   Uptime  Host\n       3940   blue      40613  ge-4/0/4\n                        47365  Te1/4\n',
        ],
        g67: false,
        twin: [
            '      QUEUE   OCTETS   Uptime  Host\n       8561   h354      92984  ge-6/0/4\n         32   local    672533  Te1/2\n      QUEUE   OCTETS   Uptime  Host\n       8561   h354      92984  ge-6/0/4\n         32   local    672533  Te1/2\n',
            '      QUEUE   OCTETS   Uptime  Host\n       3940   blue      40613  ge-4/0/4\n         17   red       47365  Te1/4\n         62   Te1/32        2  h599\n       4590   Te1/6   8939494  h579\n      QUEUE   OCTETS   Uptime  Host\n       3940   blue      40613  ge-4/0/4\n         17   red       47365  Te1/4\n',
        ],
        twinWant: [{ queue: 17, octets: 'red', uptime: 47365, host: 'Te1/4' }],
        no: x => Object.keys(x).some(k => /^name|^value/.test(k)),
    },
];

const PROBE = !!process.env.PROBE;

async function pin(bridge, c) {
    const { r, recs, fail } = await check(bridge, named(c.texts));
    if (PROBE) console.log('PROBE', c.id, 'gate1', r.gate1.passed, 'want', c.want ? c.want.map(w => has(recs, w)) : '-', 'no', c.no ? recs.some(c.no) : '-');
    assert.equal(r.gate1.passed, c.g67, fail);
    return { r, recs, fail };
}

for (const c of CASES) {
    test(`${c.id}: read as generate-core/67 reads it (known limit)`, withEngine(async (t, bridge) => {
        const { r, recs, fail } = await pin(bridge, c);
        // Silent or loud, the rows are not read under the header's names.
        assert.ok(!r.gate1.passed || !c.want.every(w => has(recs, w)), `${JSON.stringify(recs)}\n${fail}`);
    }));
    test(`${c.id}: read under the header\x27s names`, { todo: 'positions can\x27t tell such a row from a total line or a sub-table\x27s line (#966)' }, withEngine(async (t, bridge) => {
        const { r, recs, fail } = await check(bridge, named(c.texts));
        assert.equal(r.gate1.passed, true, fail);
        for (const w of c.want) assert.ok(has(recs, w), `${JSON.stringify(w)} in ${JSON.stringify(recs)}\n${fail}`);
    }));
    test(`${c.id}: twin, the first cell filled, reads right`, withEngine(async (t, bridge) => {
        const { r, recs, fail } = await check(bridge, named(c.twin));
        assert.equal(r.gate1.passed, true, fail);
        for (const w of c.twinWant) assert.ok(has(recs, w), `${JSON.stringify(w)} in ${JSON.stringify(recs)}\n${fail}`);
    }));
}

for (const c of LIKE) {
    test(`${c.id}: read as generate-core/67 reads it (known limit)`, withEngine(async (t, bridge) => {
        await pin(bridge, c);
    }));
    // ok67: generate-core/67 already keeps these lines out of the rows.
    const todo = c.ok67 ? {} : { todo: 'positions can\x27t tell such a line from a row with an empty first cell (#966)' };
    test(`${c.id}: read apart from the table\x27s rows`, todo, withEngine(async (t, bridge) => {
        const { r, recs, fail } = await check(bridge, named(c.texts));
        assert.equal(r.gate1.passed, true, fail);
        assert.ok(!recs.some(c.no), `${JSON.stringify(recs)}\n${fail}`);
    }));
    test(`${c.id}: twin, without those lines, reads right`, withEngine(async (t, bridge) => {
        const { r, recs, fail } = await check(bridge, named(c.twin));
        assert.equal(r.gate1.passed, true, fail);
        for (const w of c.twinWant) assert.ok(has(recs, w), `${JSON.stringify(w)} in ${JSON.stringify(recs)}\n${fail}`);
    }));
}

// Lines that are no rows of their own stay as they are: a RouterOS
// comment row's address line fills the columns its row left empty, and a
// line off the header's cells is nested under its row.
test('#966.6 a line that fills the columns the row above left empty is not read as a row of its own', withEngine(async (t, bridge) => {
    const text = 'Flags: X - disabled, D - dynamic\n #   ADDRESS            NETWORK         INTERFACE\n 0   192.0.2.6/30       192.0.2.4       ether1\n 1   ;;; test ip1\n     198.51.100.5/27    198.51.100.0    vlan1\n 2   203.0.113.53/24    203.0.113.0     lte1\n';
    const { tpl } = await check(bridge, named([text]));
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    const recs = records(p.data);
    assert.ok(!recs.some(x => Object.values(x).includes(';;;')), `${JSON.stringify(recs)}\n${tpl}`);
}));

test('#966.6 an indented line off the header\x27s cells stays a nested line', withEngine(async (t, bridge) => {
    const text = 'PORT   NAME   MTU   STATE\n1      eth0   1500  up\n         note  for eth0\n2      eth1   9000  down\n         note  for eth1\n';
    const { tpl } = await check(bridge, named([text]));
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    const recs = records(p.data);
    assert.ok(!recs.some(x => x.name === 'note' || x.mtu === 'note'), `${JSON.stringify(recs)}\n${tpl}`);
}));
