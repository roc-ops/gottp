// Tests for the Generate heuristic, group 3 (follow-ups #557, #590, #597).
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: documentation IPs and made-up names.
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

const sample = (name, lines) => ({ name, text: lines.join('\n') + '\n' });

/** records is every object in a parse's output that has the key field. */
function records(out, key) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if (key in x) found.push(x);
            Object.values(x).forEach(v => typeof v === 'object' && walk(v));
        }
    };
    walk(out);
    return found;
}

/** fieldNames is the name of every {{ variable }} in a template. */
const fieldNames = tpl => [...tpl.matchAll(/\{\{\s*([A-Za-z_][\w]*)/g)].map(m => m[1]).filter(n => !n.startsWith('_') && n !== 'ignore');

/** run generates a template from train and parses check with it. */
async function run(bridge, train, check = train) {
    const tpl = gc.heuristicTemplate(train);
    const r = await gc.checkCandidate(bridge, { samples: check }, tpl, { generator: 'heuristic' });
    const out = name => (r.samples.find(s => s.sample === name) || {}).output;
    return { tpl, r, out };
}

// ---------------- no header guessed inside a table (review of #697, #557 1c/P2)
// #557 1c/P1 and P2 stay open: a second header and a header-less word
// table's first row need header evidence the heuristic doesn't have yet.
// These guard base's reading against the rules tried and removed in #697.

/** rowsOf is every record of the template's one list group. */
const rowsOf = (out, key) => records(out, key);

test('a digit-free data row among a table\'s rows heads no second table (review of #697)', withEngine(async (t, bridge) => {
    const cases = [
        { s: sample('names', ['Name      Role      Site', 'alice     admin     hq1', 'bob       user      lab2', 'Carol     Owner     Core', 'dave      guest     dc3', 'erin      admin     lab2']), key: 'name', want: 'Carol' },
        { s: sample('ports', ['Port      Name        Status', 'Gi0/1     uplink      connected', 'Gi0/2     server      notconnect', 'Mgmt      oob         disabled', 'Gi0/3     printer     connected', 'Gi0/4     camera      connected']), key: 'port', want: 'Mgmt' },
        { s: sample('hosts', ['Host          Address        State', 'web1          192.0.2.1      up', 'web2          192.0.2.2      up', 'LOCALHOST     loopback       local', 'db1           192.0.2.9      down']), key: 'host', want: 'LOCALHOST' },
    ];
    for (const { s, key, want } of cases) {
        const { tpl, r, out } = await run(bridge, [s]);
        assert.ok(r.gate1.passed, `${s.name} gate 1: ${JSON.stringify(r.gate1.failures)}\n${tpl}`);
        const recs = rowsOf(out(s.name), key);
        // Every data row is a record of the one table, under the header's names.
        assert.equal(recs.length, s.text.trim().split('\n').length - 1, `${s.name}:\n${tpl}\n${JSON.stringify(out(s.name))}`);
        assert.ok(recs.some(x => x[key] === want), `${s.name}: ${want} is no row:\n${tpl}`);
    }
}));

test('two samples with different headers keep them headers, an unseen header is no row (review of #697)', withEngine(async (t, bridge) => {
    const a = sample('a', ['Port      Status    Mode', 'Uplink    Active    Trunk', 'Backup    Standby   Access']);
    const b = sample('b', ['Name      State     Type', 'Primary   Active    Trunk', 'Spare     Down      Access']);
    const u = sample('u', ['Port      Status    Mode', 'Mgmt      Active    Access']);
    const { tpl, r, out } = await run(bridge, [a, b]);
    assert.ok(r.gate1.passed, `gate 1: ${JSON.stringify(r.gate1.failures)}\n${tpl}`);
    for (const w of ['Port', 'Name']) assert.ok(!JSON.stringify(out(w === 'Port' ? 'a' : 'b')).includes(`"${w}"`), `${w} is a value:\n${tpl}`);
    const r2 = await gc.checkCandidate(bridge, { samples: [u] }, tpl, { generator: 'heuristic' });
    const got = JSON.stringify((r2.samples[0] || {}).output);
    assert.ok(!got.includes('"Port"') && !got.includes('"Status"'), `unseen header read as a row:\n${tpl}\n${got}`);
}));

// ------------------------------------------ optional counter parts (#557 P3)

const ifaces = sample('if', [
    'Gi0/1 is up, line protocol is up',
    '  Hardware is Gigabit Ethernet, address is 0011.2233.4455',
    '     0 input errors, 0 CRC, 0 frame, 0 overrun, 0 ignored',
    '     5 output errors, 0 collisions',
    'Gi0/2 is down, line protocol is down',
    '  Hardware is Gigabit Ethernet, address is 0011.2233.4466',
    '     3 input errors, 1 CRC, 0 frame, 0 overrun, 0 ignored, 0 abort',
    '     0 output errors, 0 collisions',
]);

test('a counter line with an optional tail keeps the names of the line without it (#557 P3)', withEngine(async (t, bridge) => {
    const { tpl, r, out } = await run(bridge, [ifaces]);
    assert.ok(r.gate1.passed, `gate 1: ${JSON.stringify(r.gate1.failures)}\n${tpl}`);
    assert.ok(!fieldNames(tpl).some(n => /^(input_errors|crc|frame|overrun|ignored)_\d+$/.test(n)), tpl);
    const recs = records(out('if'), 'input_errors');
    assert.deepEqual(recs.map(x => [x.input_errors, x.crc, x.abort]), [[0, 0, undefined], [3, 1, 0]], tpl);
}));

test('an unseen interface with the optional tail reads under the same names (#557 P3)', withEngine(async (t, bridge) => {
    const unseen = sample('if-b', [
        'Gi0/7 is up, line protocol is up',
        '  Hardware is Gigabit Ethernet, address is 0011.2233.4477',
        '     9 input errors, 2 CRC, 0 frame, 0 overrun, 0 ignored, 4 abort',
        '     1 output errors, 0 collisions',
    ]);
    const { tpl, r, out } = await run(bridge, [ifaces], [unseen]);
    assert.ok(r.gate1.passed, `gate 1: ${JSON.stringify(r.gate1.failures)}\n${tpl}`);
    assert.deepEqual(records(out('if-b'), 'input_errors').map(x => [x.input_errors, x.crc, x.abort]), [[9, 2, 4]], tpl);
}));

test('the shorter line\'s names win when the longer line comes first (#557 P3, review of #697)', () => {
    const s = sample('cap', [
        'Neighbor 192.0.2.1',
        '  4-Byte AS capability: advertised received',
        'Neighbor 192.0.2.2',
        '  4-Byte AS capability: advertised',
    ]);
    const tpl = gc.heuristicTemplate([s]);
    const lines = tpl.split('\n').filter(l => /AS capability: advertised/.test(l));
    assert.equal(lines.length, 2, tpl);
    const nameOf = l => (l.match(/\{\{\s*(\w+)/) || [])[1];
    const short = lines.find(l => /advertised$/.test(l.trim()));
    assert.ok(short && !/received/.test(nameOf(short)), `the shorter line is named from words it lacks:\n${tpl}`);
    assert.equal(nameOf(lines[0]), nameOf(lines[1]), tpl);
});

test('both forms in one record lose no value in silence (#557 P3 guard)', withEngine(async (t, bridge) => {
    const both = sample('both', [
        'Gi0/1 is up, line protocol is up',
        '     0 input errors, 0 CRC, 0 frame, 0 overrun, 0 ignored',
        '     7 input errors, 6 CRC, 0 frame, 0 overrun, 0 ignored, 2 abort',
        'Gi0/2 is up, line protocol is up',
        '     1 input errors, 0 CRC, 0 frame, 0 overrun, 0 ignored',
        '     8 input errors, 5 CRC, 0 frame, 0 overrun, 0 ignored, 3 abort',
    ]);
    const { tpl, r, out } = await run(bridge, [both]);
    // Either both values are kept (a list, or names of their own), or gate 1 reports the line.
    if (r.gate1.passed) {
        const s = JSON.stringify(out('both'));
        for (const v of ['7', '8']) assert.ok(new RegExp(`[\\[:,]${v}[,\\]}]`).test(s), `value ${v} lost:\n${tpl}\n${s}`);
    }
}));

test('lines that both fall in one record keep names of their own (#557 P3 guard)', withEngine(async (t, bridge) => {
    const s = sample('cnt', [
        'Queue alpha',
        '  3 drops, 1 errors',
        '  4 drops, 2 errors, 5 resets',
        'Queue bravo',
        '  6 drops, 0 errors',
        '  7 drops, 8 errors, 9 resets',
    ]);
    const { tpl, r, out } = await run(bridge, [s]);
    assert.ok(r.gate1.passed, `gate 1: ${JSON.stringify(r.gate1.failures)}\n${tpl}`);
    assert.ok(!/joinmatches/.test(tpl), tpl);
    const got = JSON.stringify(out('cnt'));
    for (const v of [3, 4, 5, 6, 7, 8, 9]) assert.ok(new RegExp(`:${v}[,}]`).test(got), `${v} lost:\n${tpl}\n${got}`);
}));

// ------------------------------------- lookup field names (#590.3)

const flagged = sample('flags', [
    'Flags: D - dynamic, X - disabled, R - running, S - slave',
    ' #     NAME                                TYPE       ACTUAL-MTU L2MTU  MAX-L2MTU MAC-ADDRESS',
    ' 0     port1                               ether            1500  1598       2028 00:00:5E:00:53:AA',
    ' 1 D   port2                               ether            1500  1598            00:00:5E:00:53:AB',
    ' 2  R  port3                               ether            1500                  00:00:5E:00:53:AC',
    ' 3   S port4                               ether            1500  1598',
    ' 4 DR  port5                               ether            1500',
    ' 5  RS port6                               ether            1500  1598       2028 00:00:5E:00:53:AD',
    ' 6 D S lte1                                lte              1500  1598       2028 00:00:5E:00:53:AE',
    ' 7 DRS tun-out1                            pptp-out         1450  1598       2028',
]);

test('a lookup on a generic capture is named from the legend title (#590.3)', () => {
    const tpl = gc.heuristicTemplate([flagged]);
    const fields = [...tpl.matchAll(/add_field="([^"]+)"/g)].map(m => m[1]);
    assert.ok(fields.length > 0, tpl);
    // The first generic capture reading the legend is named from its
    // title; once flags_meaning is taken in the group, another capture
    // keeps its own name (review of #697), never flags_meaning_2.
    assert.ok(fields.includes('flags_meaning'), tpl);
    assert.ok(!fields.includes('col2_meaning'), tpl);
    assert.ok(!fields.some(f => /^flags_meaning_\d/.test(f)), tpl);
});

// ------------------------------------ sub-label parents (#597.2)

test('a sub-label takes no name from a label with another group\'s line between them (#597.2)', () => {
    const a = sample('sys-a', [
        '',
        ' Status and Counters - General System Information',
        '',
        '  System Name        : edge-sw-01',
        '  System Contact     : Ops Team',
        '',
        '  Software revision  : K.15.06.0017         Base MAC Addr      : 0000.5e00.5301',
        '  ROM Version        : K.15.29              Serial Number      : AB12CDE3FG',
        '',
        '  Up Time            : 15 days              Memory   - Total   : 128,380,928',
        '  CPU Util (%)       : 22                              Free    : 61,999,280',
        '',
        '  IP Mgmt  - Pkts Rx : 39,808,402           Packet   - Total   : 6750',
        '             Pkts Tx : 4,524,902            Buffers    Free    : 5086',
        '                                                       Lowest  : 3416',
        '                                                       Missed  : 0',
    ]);
    const b = sample('sys-b', [
        '',
        ' Status and Counters - General System Information',
        '',
        '  System Name        : lab-sw-02',
        '  System Contact     : IT Support',
        '',
        '  Software revision  : WC.16.11.0027',
        '  Base MAC Addr      : 0000.5e00.5302',
        '',
        '  ROM Version        : WC.16.01.0010',
        '  Up Time            : 84 days',
        '  CPU Util (%)       : 0',
        '  MAC Addr           : 0000.5e00.5303',
        '  Memory   - Total   : 333,451,776',
        '             Free    : 210,899,116',
    ]);
    const tpl = gc.heuristicTemplate([a, b]);
    assert.ok(fieldNames(tpl).includes('pkts_tx'), tpl);
    assert.ok(!fieldNames(tpl).some(n => /^cpu_util_pkts/.test(n)), tpl);
});

// ------------------------------------ "*via" rows (#597.5)

const nxRoutes = sample('nx', [
    '192.0.2.0/24, ubest/mbest: 1/0',
    '    *via 198.51.100.1, [1/0], 6d02h, static',
    '192.0.2.10/32, ubest/mbest: 2/0, attached',
    '    *via 192.0.2.10, Lo1, [0/0], 6d00h, local',
    '    *via 192.0.2.10, Lo1, [0/0], 6d00h, direct',
    '198.51.100.0/24, ubest/mbest: 2/0',
    '    *via 203.0.113.2, Eth2/2, [110/3], 5d18h, ospf-10, intra',
    '    *via 203.0.113.6, Eth2/4, [110/3], 5d18h, ospf-10, intra',
    '198.51.100.128/25, ubest/mbest: 1/0, pending',
    '    *via 203.0.113.9, Vlan120, [1/0], 00:00:01, static, tag 100',
    '203.0.113.0/24, ubest/mbest: 3/0',
    '    *via 192.0.2.74, Eth1/1, [170/51712], 4w4d, eigrp-CORE, external, tag 65422',
    '    *via 192.0.2.76, Eth1/3, [170/51712], 4w4d, eigrp-CORE, external, tag 65422',
    '203.0.113.128/25, ubest/mbest: 2/0',
    '    *via 192.0.2.74, Eth1/1, [170/3072], 4w4d, eigrp-CORE, external',
    '    *via 192.0.2.76, Eth1/3, [170/3072], 3w4d, eigrp-CORE, external',
    '192.0.2.128/25, ubest/mbest: 1/0, attached',
    '    *via 192.0.2.129, Vlan5, [0/0], 5d18h, direct',
]);

test('a connecting word with a mark glued to it is literal text, not col1 (#597.5)', withEngine(async (t, bridge) => {
    const { tpl, r } = await run(bridge, [nxRoutes]);
    assert.ok(!fieldNames(tpl).includes('col1'), tpl);
    assert.ok(!JSON.stringify(r.samples).includes('"*via"'), tpl);
}));

// ------------------------------------ "##" void lines (#597.7)

test('a void line starting "##" matches its own sample line (#597.7)', withEngine(async (t, bridge) => {
    const a = sample('hash-a', ['## Port Status Speed', 'Gi0/1 up 1000']);
    const b = sample('hash-b', ['## Port Status Speed', 'Gi0/2 down 100', 'Gi0/3 up 10']);
    const { tpl, r } = await run(bridge, [a, b]);
    assert.ok(r.gate1.passed, `gate 1: ${JSON.stringify(r.gate1.failures)}\n${tpl}`);
    assert.ok(!/^\s*##/m.test(tpl.replace(/<doc>[\s\S]*?<\/doc>/, '')), tpl);
}));

test('an unseen sample with the "##" line passes gate 1 (#597.7)', withEngine(async (t, bridge) => {
    const a = sample('hash-a', ['Summary', '## Port Status Speed', 'Total 3']);
    const b = sample('hash-b', ['Summary', '## Port Status Speed', 'Total 9']);
    const { tpl, r, out } = await run(bridge, [a], [b]);
    assert.ok(r.gate1.passed, `gate 1: ${JSON.stringify(r.gate1.failures)}\n${tpl}`);
    assert.equal(records(out('hash-b'), 'total')[0].total, 9, tpl);
}));

test('a data line starting "##" writes no ignore() outside the void group (#597.7, review of #697)', withEngine(async (t, bridge) => {
    const a = sample('sa', ['Interface Gi0/1', '    ##pkts encaps: 10, ##pkts encrypt: 10', '    ##pkts replay failed (rcv): 0', 'Interface Gi0/2', '    ##pkts encaps: 20, ##pkts encrypt: 19', '    ##pkts replay failed (rcv): 3']);
    const tpl = gc.heuristicTemplate([a]);
    const body = tpl.replace(/<doc>[\s\S]*?<\/doc>\n?/, '');
    const dataPart = body.replace(/<group void="">[\s\S]*?<\/group>\n?/g, '');
    assert.ok(!/ignore\(/.test(dataPart), `ignore() in a data group:\n${tpl}`);
    const r = await gc.checkCandidate(bridge, { samples: [a] }, tpl, { generator: 'heuristic' });
    assert.ok(!r.gate1.failures.some(f => f.rule === 'allowlist' || /ignore-outside-void/.test(JSON.stringify(f))), `allowlist: ${JSON.stringify(r.gate1.failures)}\n${tpl}`);
}));

// ------------------------------------ route uptime (#597.8)

test('a duration in a route table is uptime, in an ARP table age (#597.8)', () => {
    const route = sample('rt', [
        'Codes: C - connected, S - static, O - OSPF',
        '',
        'O    192.0.2.0/24 [110/2] via 198.51.100.1, 00:01:02, Gi0/1',
        'O    203.0.113.0/24 [110/3] via 198.51.100.2, 1d02h, Gi0/2',
        'S    198.51.100.0/24 [1/0] via 192.0.2.254, 2w0d, Gi0/3',
    ]);
    const tpl = gc.heuristicTemplate([route]);
    assert.ok(fieldNames(tpl).includes('uptime'), tpl);
    assert.ok(!fieldNames(tpl).includes('age'), tpl);
    // Rows led by "*via": a route's next hops.
    const nx = gc.heuristicTemplate([nxRoutes]);
    assert.ok(fieldNames(nx).includes('uptime'), nx);
    assert.ok(!fieldNames(nx).includes('age'), nx);
    // An ARP table's duration stays age.
    const arp = sample('arp', [
        'Address          Age       MAC Address     Interface',
        '192.0.2.1        00:01:02  0000.5e00.5301  Vlan10',
        '192.0.2.2        1d02h     0000.5e00.5302  Vlan10',
    ]);
    assert.ok(!fieldNames(gc.heuristicTemplate([arp])).includes('uptime'));
});
