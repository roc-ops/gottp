// Tests for the Generate heuristic: a header cell renamed by place only
// between near-synonyms (#763), and #770 items 1, 3 and 4 (an unframed "|"
// header row, "I2C Bus …" dot-leader labels, fields named from values).
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: documentation IPs and made-up names.
//
// A missing field is acceptable; a wrong value is not. Where gate 1
// passes, every record must be part of one row of truth.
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

async function run(bridge, samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { tpl, r };
}

/** records is every object in a parse's output that has the key field. */
function records(out, key) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if (key in x && (x[key] === null || typeof x[key] !== 'object')) found.push(x);
            Object.values(x).forEach(v => typeof v === 'object' && walk(v));
        }
    };
    walk(out);
    return found;
}

/** scalars is every {field, value} of an output. */
function scalars(v, out = []) {
    if (Array.isArray(v)) v.forEach(x => scalars(x, out));
    else if (v && typeof v === 'object') {
        for (const [k, x] of Object.entries(v)) {
            if (x !== null && typeof x === 'object') scalars(x, out);
            else out.push({ field: k, value: String(x) });
        }
    }
    return out;
}

/**
 * noSilentWrong: when gate 1 passes, each record of sample i is part of
 * one row of truths[i] (an empty value may stand for a missing one).
 * Returns per sample the rows seen, or null when gate 1 failed.
 */
function noSilentWrong(r, truths, key, tpl) {
    if (!r.gate1.passed) return null;
    return r.samples.map((s, i) => {
        const seen = new Set();
        records(s.output, key).forEach(rec => {
            const fits = truths[i].map((want, k) => ({ want, k })).filter(({ want }) => Object.entries(rec).every(([f, v]) => (want[f] === undefined && v === '') || String(v) === String(want[f])));
            assert.ok(fits.length > 0, `gate 1 passes with a record part of no row (sample ${i}): ${JSON.stringify(rec)}\n${tpl}`);
            fits.forEach(({ k }) => seen.add(k));
        });
        return seen;
    });
}

// ------------------------------------------------ #763: renames by place

const { nearSynonyms } = gc._internal;

test('near-synonyms: cells that share a word or abbreviate one another, with no side word apart (#763)', () => {
    for (const [a, b] of [
        ['Main IP', 'Primary IP'], ['Proto', 'Protocol'], ['Dplx', 'Duplex'], ['Pkts', 'Packets'],
        ['State', 'Status'], ['Addr', 'Address'], ['Vlan', 'VLAN No'], ['Port #', 'Port No'], ['Num', 'Number'], ['Rcvd', 'Received'],
        ['Rx Pkts', 'Input Packets'],
    ]) {
        assert.equal(nearSynonyms(a, b), true, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), true, `${b} / ${a}`);
    }
});

test('no near-synonyms: another side or way, or no shared word (#763)', () => {
    for (const [a, b] of [
        ['RxPkts', 'TxPkts'], ['Rx', 'Tx'], ['In', 'Out'], ['InOctets', 'OutOctets'], ['Input Drops', 'Output Drops'],
        ['Local Addr', 'Remote Addr'], ['Local', 'Remote'], ['Remote Port', 'Port'], ['Src', 'Dst'], ['Src IP', 'Dst IP'],
        ['Source', 'Destination'], ['Proto', 'Media'], ['In', 'Index'], ['Prt', 'Priority'], ['Channel', 'Change'],
        ['Min', 'Max'], ['Admin', 'Oper'], ['Up', 'Uptime'], ['Total Mem', 'Free Mem'], ['Speed', 'Status'],
    ]) {
        assert.equal(nearSynonyms(a, b), false, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), false, `${b} / ${a}`);
    }
});

for (const [label, ha, hb, rowsA, rowsB, key] of [
    ['counters: RxPkts against TxPkts',
        'Port      Vlan  RxPkts', 'Port      Vlan  TxPkts',
        [['Gi0/1     10    1200', { port: 'Gi0/1', vlan: 10, rxpkts: 1200 }], ['Gi0/2     20    3400', { port: 'Gi0/2', vlan: 20, rxpkts: 3400 }]],
        [['Gi0/3     30    5600', { port: 'Gi0/3', vlan: 30, txpkts: 5600 }], ['Gi0/4     40    7800', { port: 'Gi0/4', vlan: 40, txpkts: 7800 }]], 'port'],
    ['addresses: Local Addr against Remote Addr',
        'Peer          Local Addr     State', 'Peer          Remote Addr    State',
        [['peer-a        192.0.2.1      up', { peer: 'peer-a', local_addr: '192.0.2.1', state: 'up' }], ['peer-b        192.0.2.2      down', { peer: 'peer-b', local_addr: '192.0.2.2', state: 'down' }]],
        [['peer-c        198.51.100.1   up', { peer: 'peer-c', remote_addr: '198.51.100.1', state: 'up' }], ['peer-d        198.51.100.2   down', { peer: 'peer-d', remote_addr: '198.51.100.2', state: 'down' }]], 'peer'],
    ['a two-word cell against a one-word one: Remote Port against Port',
        'Device        Remote Port    Hold', 'Device        Port           Hold',
        [['sw-a          Gi0/1          120', { device: 'sw-a', remote_port: 'Gi0/1', hold: 120 }], ['sw-b          Gi0/2          90', { device: 'sw-b', remote_port: 'Gi0/2', hold: 90 }]],
        [['sw-c          Gi0/3          120', { device: 'sw-c', port: 'Gi0/3', hold: 120 }], ['sw-d          Gi0/4          90', { device: 'sw-d', port: 'Gi0/4', hold: 90 }]], 'device'],
    ['words: Proto against Media',
        'Port      Vlan    Proto', 'Port      Vlan    Media',
        [['Gi0/1     10      tcp', { port: 'Gi0/1', vlan: 10, proto: 'tcp' }], ['Gi0/2     20      udp', { port: 'Gi0/2', vlan: 20, proto: 'udp' }]],
        [['Gi0/3     30      sfp', { port: 'Gi0/3', vlan: 30, media: 'sfp' }], ['Gi0/4     40      rj45', { port: 'Gi0/4', vlan: 40, media: 'rj45' }]], 'port'],
]) {
    test(`a one-cell rename at the same widths to no near-synonym is another column: ${label} (#763)`, withEngine(async (t, bridge) => {
        const samples = [
            sample('a', [ha, ...rowsA.map(x => x[0])]),
            sample('b', [hb, ...rowsB.map(x => x[0])]),
        ];
        const { tpl, r } = await run(bridge, samples);
        noSilentWrong(r, [rowsA.map(x => x[1]), rowsB.map(x => x[1])], key, tpl);
    }));
}

test('a one-cell rename at the same widths between near-synonyms is one column: Main IP and Primary IP (#763 guard)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Interface            Link Protocol Main IP         Description',
        'Vlan10               UP   UP       192.0.2.1       uplink one',
        'Vlan20               DOWN DOWN     192.0.2.2',
    ]), sample('b', [
        'Interface            Link Protocol Primary IP      Description',
        'Vlan30               UP   UP       198.51.100.1    lab',
        'Vlan40               UP   UP       198.51.100.2    desk two',
    ])];
    const { tpl, r } = await run(bridge, samples);
    assert.equal(r.gate1.passed, true, `${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 400)}`);
    const all = r.samples.flatMap(s => records(s.output, 'interface'));
    assert.deepEqual(all.map(x => x.main_ip), ['192.0.2.1', '192.0.2.2', '198.51.100.1', '198.51.100.2'], tpl);
}));

test('a one-cell rename at the same widths between near-synonyms is one column: State and Status (#763 guard)', withEngine(async (t, bridge) => {
    for (const [x, y, name] of [['State   ', 'Status  ', 'state']]) {
        const samples = [sample('a', [
            `Vlan  Type  ${x}  Mtu`,
            'v10   enet  7         1500',
            'v20   enet  8         1500',
        ]), sample('b', [
            `Vlan  Type  ${y}  Mtu`,
            'v30   fddi  9         1500',
            'v40   fddi  6         1500',
        ])];
        const { tpl, r } = await run(bridge, samples);
        assert.equal(r.gate1.passed, true, `${x}/${y}\n${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 400)}`);
        const all = r.samples.flatMap(s => records(s.output, 'vlan'));
        assert.equal(all.length, 4, tpl);
        const n = name || x.trim().toLowerCase();
        assert.deepEqual(all.map(v => String(v[n])), ['7', '8', '9', '6'], tpl);
    }
}));

// (RingNo and BridgeNo share only "No": two columns since #775, as in IOS
// "show vlan", where both stand in one header. Gate 1 may fail; it never
// passes with a bridge number read as ringno.)
test('RingNo and BridgeNo at the same widths never pass with one read as the other (#775, was a #763 guard)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Vlan  Type  RingNo    Mtu',
        'v10   enet  7         1500',
        'v20   enet  8         1500',
    ]), sample('b', [
        'Vlan  Type  BridgeNo  Mtu',
        'v30   fddi  9         1500',
        'v40   fddi  6         1500',
    ])];
    const { tpl, r } = await run(bridge, samples);
    noSilentWrong(r, [
        [{ vlan: 'v10', type: 'enet', ringno: 7, mtu: 1500 }, { vlan: 'v20', type: 'enet', ringno: 8, mtu: 1500 }],
        [{ vlan: 'v30', type: 'fddi', bridgeno: 9, mtu: 1500 }, { vlan: 'v40', type: 'fddi', bridgeno: 6, mtu: 1500 }],
    ], 'vlan', tpl);
}));

// ---------------------------------------------- #770 item 1: "|" header

test('an unframed "|" table\'s header row heads its rows: no record of header words (#770 item 1)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        '| Port   | Speed | Status |',
        '| Gi0/1  | 1000  | up     |',
        '| Gi0/2  | 100   | down   |',
    ]), sample('b', [
        '| Port   | Speed | Status |',
        '| Gi0/3  | 10    | up     |',
    ])];
    const { tpl, r } = await run(bridge, samples);
    const seen = noSilentWrong(r, [[
        { port: 'Gi0/1', speed: 1000, status: 'up' }, { port: 'Gi0/2', speed: 100, status: 'down' },
    ], [
        { port: 'Gi0/3', speed: 10, status: 'up' },
    ]], 'port', tpl);
    assert.ok(seen && seen[0].size === 2 && seen[1].size === 1, `${tpl}\n${JSON.stringify(r.samples.map(s => s.output))}`);
    for (const s of r.samples) assert.ok(!scalars(s.output).some(x => /^(?:Port|Speed|Status)$/.test(x.value)), JSON.stringify(s.output));
}));

test('unframed "|" rows of one shape stay rows: no header guessed from names or states (#770 item 1 guard)', withEngine(async (t, bridge) => {
    for (const lines of [
        ['| alice | admin |', '| bob   | user  |', '| carol | ops   |'],
        ['| Mgmt  | up    |', '| eth0  | down  |', '| eth1  | up    |'],
        ['| Area  | Size   |', '| Ram   | 256MiB |', '| Flash | 512MiB |'],
        // (A label table's first row: "Key Status" is a label, "Generated"
        // its value.)
        ['+----------------------+-------------------+', '| Key Status           | Generated         |', '| Key Fingerprint [MD5]| 1a:2b:3c:4d:5e:6f |', '+----------------------+-------------------+'],
    ]) {
        const { tpl } = await run(bridge, [sample('a', lines)]);
        // (Read as a row, as base reads it, or left out; never a header
        // whose words name the other rows' values.)
        const top = lines.find(l => l.startsWith('|'));
        const names = [...tpl.matchAll(/\{\{ (\w+)/g)].map(m => m[1]);
        const row = top.split('|').map(c => c.trim().toLowerCase().replace(/\W+/g, '_')).filter(Boolean);
        // (The first cell may name a label's value, "key_status" in a
        // label table; the second, a value, never names one.)
        assert.ok(!names.includes(row[1]), `${tpl}`);
        if (!/Key Status/.test(top)) assert.ok(!names.includes(row[0]), tpl);
    }
}));

test('a framed "|" header still heads its rows (#770 item 1 guard)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        '+--------+-------+',
        '| Port   | Speed |',
        '+--------+-------+',
        '| Gi0/1  | 1000  |',
        '| Gi0/2  | 100   |',
        '+--------+-------+',
    ])];
    const { tpl, r } = await run(bridge, samples);
    assert.equal(r.gate1.passed, true, tpl);
    assert.deepEqual(records(r.samples[0].output, 'port').map(x => [x.port, x.speed]), [['Gi0/1', 1000], ['Gi0/2', 100]], tpl);
}));

// ------------------------------- #770 item 3: a dot-leader "I2C" label

test('a dot-leader label led by a word of letters and digits ("I2C Bus Initialization") is a label: its result is the value (#770 item 3)', withEngine(async (t, bridge) => {
    const samples = ['PASS', 'FAIL'].map((v, i) => sample(`s${i}`, [
        'Self test:',
        `I2C Bus Initialization ........ ${v}`,
        `Fan Controller Check .......... ${i ? 'PASS' : 'FAIL'}`,
        'Power Supply Check ............ PASS',
    ]));
    const { tpl, r } = await run(bridge, samples);
    assert.ok(!/\{\{ bus_initialization/.test(tpl), tpl);
    r.samples.forEach(s => assert.ok(!scalars(s.output).some(x => x.value === 'I2C'), JSON.stringify(s.output)));
    if (r.gate1.passed) {
        assert.deepEqual(r.samples.map(s => scalars(s.output).find(x => x.field === 'i2c_bus_initialization')?.value), ['PASS', 'FAIL'], tpl);
    }
}));

test('a dot-leader line led by a value of letters and digits that varies stays a row: "Gi1/0/1 Status ...." and "I2C"/"I3C" (#770 item 3 guard)', withEngine(async (t, bridge) => {
    for (const [a, b] of [['Gi1/0/1', 'Gi1/0/2'], ['I2C', 'I3C']]) {
        const samples = [sample('s', [
            `${a} Status ........ up`,
            `${b} Status ........ down`,
        ])];
        const { tpl, r } = await run(bridge, samples);
        const names = scalars(r.samples[0].output).map(x => x.field);
        assert.ok(!names.some(n => n.startsWith(a.toLowerCase().replace(/\W/g, '_'))), `${tpl}\n${names}`);
        if (r.gate1.passed) {
            const vals = scalars(r.samples[0].output).map(x => x.value);
            assert.ok(vals.includes(a) && vals.includes(b), `${tpl}\n${vals}`);
        }
    }
}));

// ------------------------------------- #770 item 4: names from values

test('a protocol name the same on every line ("IPv6 access list …") is text, no value named "access" (#770 item 4)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'IPv6 access list EDGE-IN',
        '    permit tcp any any eq 22 sequence 10',
        'IPv6 access list EDGE-OUT',
        '    permit udp any any eq 53 sequence 10',
    ]), sample('b', [
        'IPv6 access list CORE-IN',
        '    permit tcp any any eq 443 sequence 20',
    ])];
    const { tpl, r } = await run(bridge, samples);
    assert.ok(!/\{\{ access \b|\{\{ access \|/.test(tpl), tpl);
    r.samples.forEach(s => assert.ok(!scalars(s.output).some(x => x.value === 'IPv6'), JSON.stringify(s.output)));
    const names = r.samples.flatMap(s => scalars(s.output).filter(x => /^(?:EDGE|CORE)-/.test(x.value)).map(x => x.value));
    assert.deepEqual(names.sort(), ['CORE-IN', 'EDGE-IN', 'EDGE-OUT'], tpl);
}));

test('a protocol name that varies ("IPv4" and "IPv6 access list") is still a value (#770 item 4 guard)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'IPv6 access list EDGE-IN',
        '    permit tcp any any eq 22 sequence 10',
        'IPv4 access list EDGE-OUT',
        '    permit udp any any eq 53 sequence 10',
    ])];
    const { tpl, r } = await run(bridge, samples);
    if (r.gate1.passed) {
        const vals = scalars(r.samples[0].output).map(x => x.value);
        assert.ok(vals.includes('IPv4') && vals.includes('IPv6'), `${tpl}\n${vals}`);
    }
}));

test('a prefix list\'s name is a value, never a field name: "ip prefix-list EDGE: 2 entries" (#770 item 4)', withEngine(async (t, bridge) => {
    for (const texts of [
        [['ip prefix-list EDGE: 2 entries', '   seq 5 deny 192.0.2.0/24', '   seq 10 permit 198.51.100.0/24']],
        [['ip prefix-list EDGE: 2 entries', '   seq 5 deny 192.0.2.0/24', '   seq 10 permit 198.51.100.0/24 le 32'],
            ['ip prefix-list CORE: 1 entries', '   seq 5 permit 203.0.113.0/24']],
    ]) {
        const samples = texts.map((x, i) => sample(`s${i}`, x));
        const { tpl, r } = await run(bridge, samples);
        assert.ok(!/edge|core/i.test(tpl.match(/\{\{ \w+|<group name="[^"]+"/g).join(' ')), tpl);
        r.samples.forEach(s => assert.ok(!scalars(s.output).some(x => /:$/.test(x.value)), JSON.stringify(s.output)));
        if (texts.length > 1 && r.gate1.passed) {
            const vals = r.samples.flatMap(s => scalars(s.output).map(x => x.value));
            assert.ok(vals.includes('EDGE') && vals.includes('CORE'), `${tpl}\n${vals}`);
        }
    }
}));

test('a label with a list word but no name after it stays a label: "Access list count: 4" (#770 item 4 guard)', withEngine(async (t, bridge) => {
    const samples = ['4', '7'].map((v, i) => sample(`s${i}`, [`Access list count: ${v}`, `Prefix list count: ${i + 2}`]));
    const { tpl, r } = await run(bridge, samples);
    assert.equal(r.gate1.passed, true, tpl);
    assert.deepEqual(r.samples.map(s => scalars(s.output).find(x => x.field === 'access_list_count')?.value), ['4', '7'], tpl);
}));

// ---------------------------------------------- review 1 of #774 (#763)

test('no near-synonyms: a shared word with another content word apart, a side said another way, a word that only starts like another (#774 review)', () => {
    for (const [a, b] of [
        ['RxPkts', 'RxBytes'], ['PfxRcd', 'PfxSnt'], ['Native Vlan', 'Voice Vlan'], ['Hello Timer', 'Dead Timer'],
        ['Accepted Prefixes', 'Rejected Prefixes'], ['CRC Errors', 'Frame Errors'], ['Partner Port', 'Port'], ['Upstream Port', 'Port'],
        ['State', 'Statistics'], ['Mode', 'Model'], ['Mac', 'Machine'], ['Cnt', 'Content'], ['RingNo', 'BridgeNo'], ['VLAN', 'VLAN-ID'],
    ]) {
        assert.equal(nearSynonyms(a, b), false, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), false, `${b} / ${a}`);
    }
    // (Still near-synonyms: one family, a lone "No" left, a real
    // abbreviation. "RingNo" and "BridgeNo" share only "No": two columns
    // since #775; a lone "ID" is another column since #796.)
    for (const [a, b] of [['Main IP', 'Primary IP'], ['Main', 'Primary'], ['VLAN', 'VLAN No'], ['Cnt', 'Count']]) {
        assert.equal(nearSynonyms(a, b), true, `${a} / ${b}`);
    }
});

for (const [ca, cb, va, vb] of [
    ['RxPkts ', 'RxBytes', ['1200', '3400'], ['98000', '76000']],
    ['PfxRcd ', 'PfxSnt ', ['12', '40'], ['7', '9']],
    ['Native Vlan', 'Voice Vlan ', ['10', '20'], ['110', '120']],
    ['Hello Timer', 'Dead Timer ', ['10', '5'], ['40', '20']],
    ['Accepted Prefixes', 'Rejected Prefixes', ['12', '40'], ['3', '1']],
    ['CRC Errors', 'Frame Errors', ['4', '0'], ['9', '2']],
    ['Partner Port ', 'Port         ', ['Gi0/9', 'Gi0/8'], ['Gi0/3', 'Gi0/4']],
    ['Upstream Port', 'Port         ', ['Gi0/9', 'Gi0/8'], ['Gi0/3', 'Gi0/4']],
    ['State     ', 'Statistics', ['1', '2'], ['30', '40']],
    ['Mode ', 'Model', ['1', '2'], ['30', '40']],
    ['Cnt    ', 'Content', ['1', '2'], ['30', '40']],
]) {
    test(`a one-cell rename at the same widths to no near-synonym splits, end to end: ${ca.trim()} against ${cb.trim()} (#774 review)`, withEngine(async (t, bridge) => {
        const w = Math.max(ca.length, cb.length) + 2;
        const na = ca.trim().toLowerCase().replace(/\W+/g, '_');
        const nb = cb.trim().toLowerCase().replace(/\W+/g, '_');
        const row = (p, v) => `${p.padEnd(10)}${'up'.padEnd(8)}${v.padEnd(w)}`.trimEnd();
        const samples = [
            sample('a', [`${'Name'.padEnd(10)}${'Link'.padEnd(8)}${ca.padEnd(w)}`.trimEnd(), row('edge-a', va[0]), row('edge-b', va[1])]),
            sample('b', [`${'Name'.padEnd(10)}${'Link'.padEnd(8)}${cb.padEnd(w)}`.trimEnd(), row('edge-c', vb[0]), row('edge-d', vb[1])]),
        ];
        const { tpl, r } = await run(bridge, samples);
        const num = v => (/^\d+$/.test(v) ? Number(v) : v);
        noSilentWrong(r, [
            va.map((v, i) => ({ name: `edge-${'ab'[i]}`, link: 'up', [na]: num(v) })),
            vb.map((v, i) => ({ name: `edge-${'cd'[i]}`, link: 'up', [nb]: num(v) })),
        ], 'name', tpl);
    }));
}

test('Main IP and Primary IP are one family at the same widths: one column, every address under main_ip (#774 review guard)', withEngine(async (t, bridge) => {
    const samples = [
        sample('a', ['Name      Main IP       Link', 'edge-a    192.0.2.1     up', 'edge-b    192.0.2.2     down']),
        sample('b', ['Name      Primary IP    Link', 'edge-c    198.51.100.1  up', 'edge-d    198.51.100.2  down']),
    ];
    const { tpl, r } = await run(bridge, samples);
    assert.equal(r.gate1.passed, true, tpl);
    assert.deepEqual(r.samples.flatMap(s => records(s.output, 'name').map(x => x.main_ip)), ['192.0.2.1', '192.0.2.2', '198.51.100.1', '198.51.100.2'], tpl);
}));

test('a first "|" row of lower-case words over rows is a row, never a header that drops it (#774 review)', withEngine(async (t, bridge) => {
    for (const lines of [
        ['| default    | via | blackhole |', '| 192.0.2.0  | 24  | Gi0/1     |', '| 198.51.100.0 | 25 | Gi0/2   |'],
        ['| mgmt  | enabled | auto |', '| eth0  | 1000    | full |', '| eth1  | 100     | half |'],
        ['| alice | admin | never |', '| bob   | ops   | 2026-01-05 |', '| carol | dev   | 2026-02-11 |'],
    ]) {
        const { tpl, r } = await run(bridge, [sample('a', lines)]);
        const first = lines[0].split('|')[1].trim();
        const names = [...tpl.matchAll(/\{\{ (\w+)/g)].map(m => m[1]);
        assert.ok(!names.includes(first), tpl);
        if (r.gate1.passed) assert.ok(scalars(r.samples[0].output).some(x => x.value === first), `${tpl}\n${JSON.stringify(r.samples[0].output)}`);
    }
}));

test('two unframed "|" tables split by a frame line: each header heads its own rows (#774 review)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        '| Port   | Speed | Status |',
        '| Gi0/1  | 1000  | up     |',
        '| Gi0/2  | 100   | down   |',
        '+--------+-------+--------+',
        '| Vlan   | Name  | Ports  |',
        '| 10     | users | Gi0/1  |',
        '| 20     | voice | Gi0/2  |',
    ])];
    const { tpl, r } = await run(bridge, samples);
    const out = r.samples[0].output;
    // (No vlan row read as a port: port "10", speed "users".)
    for (const rec of records(out, 'port')) assert.ok(/^Gi/.test(rec.port), `${tpl}\n${JSON.stringify(out)}`);
    if (r.gate1.passed) assert.deepEqual(records(out, 'vlan').map(x => String(x.vlan)), ['10', '20'], `${tpl}\n${JSON.stringify(out)}`);
}));
