// Tests for the Generate heuristic's lines of several "label : value"
// pairs (#601): each pair is its own field, its label literal text, its
// value read up to the gap before the next label; a line whose pairs
// differ between records is a template line per form, and no value holds
// the next label.
// Run from the repo root:
//   node --test editor/test/*.test.js
// All samples are invented, with documentation-range addresses.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

/** withEngine runs fn with the real engine, or skips the test with the reason. */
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

/** check runs gate 1 and the parse with the real engine. */
async function check(bridge, samples, tpl) {
    const list = (Array.isArray(samples) ? samples : [samples]).map((s, i) => (typeof s === 'string' ? { name: `s${i + 1}`, text: s } : s));
    const r = await gc.checkCandidate(bridge, { samples: list }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${r.gate1.failures.map(f => `${f.rule}: ${f.message} @ ${f.template_text || ''} ${JSON.stringify(f.lines || [])}`).join('\n')}`);
    return r;
}

/** records is every object in a sample's output that has key, depth first. */
function records(output, key) {
    const out = [];
    const walk = v => {
        if (Array.isArray(v)) v.forEach(walk);
        else if (v && typeof v === 'object') {
            if (Object.prototype.hasOwnProperty.call(v, key)) out.push(v);
            Object.values(v).forEach(x => x && typeof x === 'object' && walk(x));
        }
    };
    walk(output);
    return out;
}

/** values is every scalar of an output. */
function values(output) {
    const out = [];
    const walk = v => {
        if (Array.isArray(v)) v.forEach(walk);
        else if (v && typeof v === 'object') Object.values(v).forEach(walk);
        else if (v !== null && v !== undefined) out.push(String(v));
    };
    walk(output);
    return out;
}

// --------------------------------------------- padded pairs, two per line

// Remote-access sessions: padded labels, two pairs on most lines. A long
// user name pushes "Index" onto a line of its own, and one record's group
// names push "Tunnel Group" down too.
const SESSIONS = [
    `Session Type: Remote

Username     : alice                  Index        : 12
Assigned IP  : 192.0.2.21             Public IP    : 198.51.100.4
Bytes Tx     : 17186                  Bytes Rx     : 70945
Group Policy : POLICY-A               Tunnel Group : TUNNEL-A
Duration     : 2h:21m:21s
VLAN Mapping : N/A                    VLAN         : none

Username     : bob                    Index        : 13
Assigned IP  : 192.0.2.22             Public IP    : 198.51.100.5
Bytes Tx     : 1107                   Bytes Rx     : 494
Group Policy : POLICY-LONG-NAME-FOR-REMOTE-USERS
Tunnel Group : TUNNEL-LONG-NAME
Duration     : 0h:00m:15s
VLAN Mapping : N/A                    VLAN         : none
`,
    `Session Type: Remote

Username     : carol.with.a.very.long.name@example.com
Index        : 14
Assigned IP  : 192.0.2.23             Public IP    : 198.51.100.6
Bytes Tx     : 31450                  Bytes Rx     : 58022
Group Policy : POLICY-B               Tunnel Group : TUNNEL-B
Duration     : 4h:55m:35s
VLAN Mapping : N/A                    VLAN         : none
`,
];

test('padded pairs: each label is its own field, read up to the next label', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(SESSIONS.map((text, i) => ({ name: `s${i + 1}`, text })));
    const r = await check(bridge, SESSIONS, tpl);
    const recs = r.samples.flatMap(s => records(s.output, 'username'));
    assert.deepEqual(recs.map(x => x.username), ['alice', 'bob', 'carol.with.a.very.long.name@example.com'], tpl);
    assert.deepEqual(recs.map(x => String(x.index)), ['12', '13', '14'], tpl);
    assert.deepEqual(recs.map(x => x.public_ip), ['198.51.100.4', '198.51.100.5', '198.51.100.6'], tpl);
    assert.deepEqual(recs.map(x => x.group_policy), ['POLICY-A', 'POLICY-LONG-NAME-FOR-REMOTE-USERS', 'POLICY-B'], tpl);
    assert.deepEqual(recs.map(x => x.tunnel_group), ['TUNNEL-A', 'TUNNEL-LONG-NAME', 'TUNNEL-B'], tpl);
    assert.deepEqual(recs.map(x => x.vlan), ['none', 'none', 'none'], tpl);
    // No value holds a label of the next pair.
    for (const s of r.samples) for (const v of values(s.output)) assert.doesNotMatch(v, /\s{2,}\S.*:/, `${v}\n${tpl}`);
}));

// A neighbor table's entries: a second label glued to its colon
// ("CEVLAN:"), an empty first value before a second pair, and a second
// pair wrapped onto a line of its own in one entry.
const NEIGHBORS = `-----------------------------------------------------------------------------
IPv6 Address : 2001:db8::1
Link-layer   : 0a0b-0c0d-0e01                     State : STALE
Interface    : GE0/0/0                            Age   : 00h05m12s
VLAN         : 200                                CEVLAN: -
VPN name     :                                    Is Router: TRUE
Secure FLAG  : UN-SECURE

IPv6 Address : 2001:db8::2
Link-layer   : 0a0b-0c0d-0e02                     State : REACH
Interface    : GE0/0/1                            Age   : 00h03m02s
VLAN         : 100                                CEVLAN: 7
VPN name     : blue                               Is Router: FALSE
Secure FLAG  : SECURE

-----------------------------------------------------------------------------
Total: 2       Dynamic: 2       Static: 0
`;

test('padded pairs: a glued second label and an empty first value', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: NEIGHBORS }]);
    const r = await check(bridge, [NEIGHBORS], tpl);
    const recs = records(r.samples[0].output, 'ipv6_address');
    assert.equal(recs.length, 2, tpl);
    assert.deepEqual(recs.map(x => x.state), ['STALE', 'REACH'], tpl);
    assert.deepEqual(recs.map(x => x.age), ['00h05m12s', '00h03m02s'], tpl);
    assert.deepEqual(recs.map(x => String(x.cevlan)), ['-', '7'], tpl);
    assert.deepEqual(recs.map(x => x.is_router), ['TRUE', 'FALSE'], tpl);
    assert.deepEqual(recs.map(x => x.vlan === undefined ? undefined : String(x.vlan)), ['200', '100'], tpl);
    assert.equal(recs[1].vpn_name, 'blue', tpl);
    assert.ok(!recs[0].vpn_name, tpl);
}));

// A service summary where a long label fills the column up to its colon
// ("Propagate MacFlush:") before a second pair: one of the padded block,
// its second pair too.
const SERVICE = `===============================================================================
Service Basic Information
===============================================================================
Service Id        : 1099                Vpn Id            : 0
Service Type      : VPLS
Admin State       : Up                  Oper State        : Down
Snd Flush on Fail : Disabled            Host Conn Verify  : Disabled
Propagate MacFlush: Disabled            Per Svc Hashing   : Enabled
Allow IP Intf Bind: Disabled
Temp Flood Time   : Disabled            Temp Flood        : Inactive
===============================================================================
`;

test('padded pairs: a label glued to the colon column is one of the block', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: SERVICE }]);
    const r = await check(bridge, [SERVICE], tpl);
    const [rec] = records(r.samples[0].output, 'service_id');
    assert.ok(rec, tpl);
    assert.equal(rec.propagate_macflush, 'Disabled', tpl);
    assert.equal(rec.per_svc_hashing, 'Enabled', tpl);
    // A lone glued label (no second pair) reads as before, on its own.
    assert.equal(records(r.samples[0].output, 'allow_ip_intf_bind')[0].allow_ip_intf_bind, 'Disabled', tpl);
    assert.equal(rec.oper_state, 'Down', tpl);
}));

// A value that is a list of "name: (n)value" items ("Parent: (1)none
// Tunnel: (1)AES") is one value, kept whole (review 1 of #602): the item
// names are values that vary per record, never field names, and the list
// holds no label of a next pair. A plain value of the same label is its
// own line.
const CIPHERS = [
    `Username     : dave                   Index        : 21
Encryption   : Parent: (1)none  Tunnel: (1)AES-GCM-256  Datagram: (1)AES128
Hashing      : Parent: (1)none  Tunnel: (1)SHA384  Datagram: (1)SHA1

Username     : erin                   Index        : 22
Encryption   : RC4 AES128
Hashing      : SHA1
`,
];

test('padded pairs: a value made of "name: (n)value" items is one value', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: CIPHERS[0] }]);
    const r = await check(bridge, CIPHERS, tpl);
    const recs = records(r.samples[0].output, 'username');
    assert.equal(recs.length, 2, tpl);
    assert.equal(recs[0].encryption, 'Parent: (1)none  Tunnel: (1)AES-GCM-256  Datagram: (1)AES128', tpl);
    assert.equal(recs[0].hashing, 'Parent: (1)none  Tunnel: (1)SHA384  Datagram: (1)SHA1', tpl);
    assert.equal(recs[1].encryption, 'RC4 AES128', tpl);
    assert.equal(recs[1].hashing, 'SHA1', tpl);
    assert.doesNotMatch(tpl, /parent|tunnel|datagram/i, tpl);
}));

// Sessions of several protocols: each record's item names differ
// ("Parent", "Tunnel", "Datagram", "IKEv2", "IPsecOverNatT"). Each list is
// one value; gate 1 passes.
const IKE = `Username     : alice                  Index        : 11
Assigned IP  : 192.0.2.10             Public IP    : 198.51.100.7
Protocol     : Parent Tunnel Datagram
Encryption   : Parent: (1)none  Tunnel: (1)AES256  Datagram: (1)AES256
Hashing      : Parent: (1)none  Tunnel: (1)SHA1  Datagram: (1)SHA1

Username     : bob                    Index        : 12
Assigned IP  : 192.0.2.11             Public IP    : 198.51.100.8
Protocol     : IKEv2 IPsecOverNatT Parent
Encryption   : IKEv2: (1)AES256  IPsecOverNatT: (1)AES256  Parent: (1)none
Hashing      : IKEv2: (1)SHA256  IPsecOverNatT: (1)SHA1  Parent: (1)none

Username     : carol                  Index        : 13
Assigned IP  : 192.0.2.12             Public IP    : 198.51.100.9
Protocol     : Parent
Encryption   : Parent: (1)none
Hashing      : Parent: (1)none
`;

test('padded pairs: item lists whose names vary per record are one value each', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: IKE }]);
    const r = await check(bridge, [IKE], tpl);
    const recs = records(r.samples[0].output, 'username');
    assert.deepEqual(recs.map(x => x.encryption), [
        'Parent: (1)none  Tunnel: (1)AES256  Datagram: (1)AES256',
        'IKEv2: (1)AES256  IPsecOverNatT: (1)AES256  Parent: (1)none',
        'Parent: (1)none',
    ], tpl);
    assert.deepEqual(recs.map(x => x.hashing), [
        'Parent: (1)none  Tunnel: (1)SHA1  Datagram: (1)SHA1',
        'IKEv2: (1)SHA256  IPsecOverNatT: (1)SHA1  Parent: (1)none',
        'Parent: (1)none',
    ], tpl);
}));

// A padded block with a lone label glued to the colon column that holds a
// digit ("Assigned IPv6:"): one of the block, its value the record's, its
// label never a value (review 1 of #602).
const SESSION6 = `Session Type: Remote
Username     : frank                  Index        : 31
Assigned IP  : 192.0.2.31             Public IP    : 2001:db8:91::7
Assigned IPv6: 2001:db8:1234:1::5678
Protocol     : Parent Tunnel
Duration     : 4h:55m:35s

Username     : gina                   Index        : 32
Assigned IP  : 192.0.2.32             Public IP    : 198.51.100.32
Assigned IPv6: 2001:db8:1234:1::9
Protocol     : Parent
Duration     : 0h:01m:02s
`;

test('padded pairs: a glued label with a digit in the colon column is one of the block', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: SESSION6 }]);
    const r = await check(bridge, [SESSION6], tpl);
    const recs = records(r.samples[0].output, 'username');
    assert.equal(recs.length, 2, tpl);
    const key = Object.keys(recs[0]).find(k => String(recs[0][k]) === '2001:db8:1234:1::5678');
    assert.ok(key, tpl);
    assert.equal(recs[1][key], '2001:db8:1234:1::9', tpl);
    for (const v of values(r.samples[0].output)) assert.notEqual(v, 'IPv6:', tpl);
}));

// Seen once, its digit word is captured (gate 1 wants a digit word seen
// once captured) as a label field of its own, its colon after it.
test('padded pairs: one glued label with a digit keeps its colon and its value in the record', withEngine(async (t, bridge) => {
    const one = SESSION6.split('\n\n')[0] + '\n';
    const tpl = gc.heuristicTemplate([{ name: 's1', text: one }]);
    assert.doesNotMatch(tpl, /undefined/, tpl);
    const r = await check(bridge, [one], tpl);
    const [rec] = records(r.samples[0].output, 'username');
    assert.ok(Object.values(rec).includes('2001:db8:1234:1::5678'), tpl);
    for (const v of values(r.samples[0].output)) assert.notEqual(v, 'IPv6:', tpl);
}));

// Later pairs of one label after different lead labels ("State" after
// "Primary server" and after "Secondary server") are fields of their own,
// never one list (review 1 of #602).
const SERVERS = [
    `Interface GigabitEthernet0/1
  Primary server   : 192.0.2.1        State : up
  Secondary server : 192.0.2.2        State : down
  Timeout          : 30               Retries : 3
`,
    `Interface GigabitEthernet0/2
  Secondary server : 192.0.2.4        State : down
  Timeout          : 20               Retries : 5
`,
];

test('padded pairs: a later label keeps a field per lead label', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(SERVERS.map((text, i) => ({ name: `s${i + 1}`, text })));
    const r = await check(bridge, SERVERS, tpl);
    const a = records(r.samples[0].output, 'retries')[0];
    const b = records(r.samples[1].output, 'retries')[0];
    assert.doesNotMatch(tpl, /joinmatches/, tpl);
    assert.equal(a.primary_server_state, 'up', tpl);
    assert.equal(a.secondary_server_state, 'down', tpl);
    assert.equal(b.secondary_server_state, 'down', tpl);
    assert.equal(b.primary_server_state, undefined, tpl);
    assert.equal(String(b.retries), '5', tpl);
}));

// A label that leads a session's line ("Hashing : SHA1") and comes after
// another pair on the lines of the session's tunnels ("Encryption : AES
// Hashing : none", under "Tunnel:") is two fields: the tunnels' values
// never join the session's in one list (review 1 of #602).
const L2L = `Connection   : peer-a
Index        : 41                     IP Addr      : 192.0.2.41
Encryption   : AES256
Hashing      : SHA256
Bytes Tx     : 1200                   Bytes Rx     : 3400

Tunnel:
  Tunnel ID    : 41.1
  Encryption   : AES128               Hashing      : SHA1
  Bytes Tx     : 600                  Bytes Rx     : 1700

Connection   : peer-b
Index        : 42                     IP Addr      : 192.0.2.42
Encryption   : AES128
Hashing      : SHA1
Bytes Tx     : 900                    Bytes Rx     : 800

Tunnel:
  Tunnel ID    : 42.1
  Encryption   : AES256               Hashing      : SHA384
  Bytes Tx     : 450                  Bytes Rx     : 400
`;

test('padded pairs: a later label under a parent is no field of the label on its own line', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: L2L }]);
    const r = await gc.checkCandidate(bridge, { samples: [{ name: 's1', text: L2L }] }, tpl, { generator: 'heuristic' });
    const sessions = records(r.samples[0].output, 'connection');
    assert.ok(sessions.length >= 1, tpl);
    // Each session's hashing is its own value, never a list holding a
    // tunnel's.
    for (const x of sessions) assert.ok(!Array.isArray(x.hashing) && !Array.isArray(x.bytes_rx), `${JSON.stringify(x)}\n${tpl}`);
    for (const v of values(r.samples[0].output)) assert.ok(!['SHA1, SHA256'].includes(v), tpl);
    assert.deepEqual(sessions.map(x => x.hashing), ['SHA256', 'SHA1'], tpl);
}));

// A label with no value of its own before "name: value" items, however
// many spaces follow its colon: the items are fields under the label, and
// the same item name under two labels is two fields (review 1 of #602).
const COUNTERS = [
    `Interface GigabitEthernet0/1
  Input            :  Packets:  5      Bytes:  10
  Output           :  Packets:  3      Bytes:  7
  Errors           :  12
`,
    `Interface GigabitEthernet0/1
  Input            : Packets: 5      Bytes: 10
  Output           : Packets: 3      Bytes: 7
  Errors           : 12
`,
    `ARP Global Settings
Max Entries      :        4096             Pending Entries   :        256
Timeout          :    Configured:  10 minutes    Current:  30 minutes
Distributed mode :    Configured:  On            Current:  Off
Locktime         :        1000 milliseconds
`,
];

test('padded pairs: items after a label with no value, one field per label and item', withEngine(async (t, bridge) => {
    for (const [n, text] of COUNTERS.slice(0, 2).entries()) {
        const tpl = gc.heuristicTemplate([{ name: 's1', text }]);
        const r = await check(bridge, [text], tpl);
        const [rec] = records(r.samples[0].output, 'errors');
        assert.deepEqual([rec.input_packets, rec.input_bytes, rec.output_packets, rec.output_bytes].map(String), ['5', '10', '3', '7'], `sample ${n}
${tpl}`);
        assert.doesNotMatch(tpl, /joinmatches/, tpl);
    }
    const tpl = gc.heuristicTemplate([{ name: 's1', text: COUNTERS[2] }]);
    const r = await check(bridge, [COUNTERS[2]], tpl);
    const [rec] = records(r.samples[0].output, 'max_entries');
    assert.equal(rec.timeout_configured, '10 minutes', tpl);
    assert.equal(rec.timeout_current, '30 minutes', tpl);
    assert.equal(rec.distributed_mode_configured, 'On', tpl);
    assert.equal(rec.distributed_mode_current, 'Off', tpl);
    assert.doesNotMatch(tpl, /joinmatches/, tpl);
}));

// A second column of labels with a word before it after a gap ("Buffers
// Free") is no pair of the line: no value takes that word (review 1 of
// #602).
const SYSTEM = `
 Status and Counters - General System Information

  System Name        : edge-sw-01
  System Contact     : Net Ops
  System Location    : Lab Rack 4

  MAC Age Time (sec) : 300

  Software revision  : K.15.06.0017         Base MAC Addr      : 0a0b0c-0d0e0f
  ROM Version        : K.15.29              Serial Number      : SN0000TEST1
  Allow V1 Modules   : Yes

  Up Time            : 15 days              Memory   - Total   : 128,380,928
  CPU Util (%)       : 22                              Free    : 61,999,280

  IP Mgmt  - Pkts Rx : 39,808,402           Packet   - Total   : 6750
             Pkts Tx : 4,524,902            Buffers    Free    : 5086
                                                       Lowest  : 3416
                                                       Missed  : 0
`;

test('padded pairs: a value never holds a word of the next column', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: SYSTEM }]);
    const r = await gc.checkCandidate(bridge, { samples: [{ name: 's1', text: SYSTEM }] }, tpl, { generator: 'heuristic' });
    for (const v of values(r.samples[0].output)) assert.doesNotMatch(v, /\s{2,}/, `${v}\n${tpl}`);
    for (const v of values(r.samples[0].output)) assert.doesNotMatch(v, /Buffers/, `${v}\n${tpl}`);
}));

// Pairs set apart by "," after the first value ("Mdi : AUTO,  Clock :
// -"): the comma is literal text after the value, never part of it
// (review 1 of #602).
const PORTSTATE = `GigabitEthernet0/0/1 current state : UP
Speed : 1000,     Loopback: NONE
Duplex: FULL,     Negotiation: ENABLE
Mdi   : AUTO,     Clock   : -

GigabitEthernet0/0/2 current state : DOWN
Speed : 100,      Loopback: NONE
Duplex: HALF,     Negotiation: DISABLE
Mdi   : -,        Clock   : -
`;

test('padded pairs: a "," after a value before the next pair is literal', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: PORTSTATE }]);
    const r = await gc.checkCandidate(bridge, { samples: [{ name: 's1', text: PORTSTATE }] }, tpl, { generator: 'heuristic' });
    const recs = records(r.samples[0].output, 'mdi');
    assert.deepEqual(recs.map(x => x.mdi), ['AUTO', '-'], tpl);
    for (const v of values(r.samples[0].output)) assert.doesNotMatch(v, /^\S+,$/, `${v}\n${tpl}`);
}));

// ------------------------------------------------- review round 2 (#602)

// A label on its own line ("State : up") and after another pair in the
// same record ("Server : <ip>   State : reachable") is two fields: the
// record holds both. One field is shared only when the two forms never
// meet in one record (a wrapped line, as "Index" after a long user name).
const LINKS = `Interface    : eth0
State        : up
Server       : 192.0.2.1              State        : reachable
Speed        : 1000

Interface    : eth1
State        : down
Server       : 192.0.2.2              State        : unreachable
Speed        : 100
`;

test('padded pairs: a label on its own line and after a pair in one record is two fields', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: LINKS }]);
    const r = await check(bridge, [LINKS], tpl);
    assert.doesNotMatch(tpl, /joinmatches/, tpl);
    const recs = records(r.samples[0].output, 'speed');
    assert.equal(recs.length, 2, tpl);
    for (const x of recs) for (const v of Object.values(x)) assert.ok(!Array.isArray(v), `${JSON.stringify(x)}\n${tpl}`);
    const vals = recs.map(x => Object.values(x).map(String));
    assert.ok(vals[0].includes('up') && vals[0].includes('reachable') && vals[0].includes('192.0.2.1'), tpl);
    assert.ok(vals[1].includes('down') && vals[1].includes('unreachable'), tpl);
    // The wrapped case still shares one field (SESSIONS above: "index").
}));

// A field read as a numbered item list in training never takes the next
// pair on a line that holds a plain value and a second pair.
const SW_TRAIN = `Username     : alice                  Index        : 21
Protocol     : Parent Tunnel
Encryption   : Parent: (1)none  Tunnel: (1)AES-GCM-256
Hashing      : Parent: (1)none  Tunnel: (1)SHA384
Bytes Tx     : 100                    Bytes Rx     : 200

Username     : bob                    Index        : 22
Protocol     : Parent Tunnel
Encryption   : Parent: (1)none  Tunnel: (1)AES256
Hashing      : Parent: (1)none  Tunnel: (1)SHA1
Bytes Tx     : 300                    Bytes Rx     : 400
`;
const SW_TEST = `Username     : carol                  Index        : 23
Protocol     : IKEv2 IPsec
Encryption   : AES256                 Hashing      : SHA1
Bytes Tx     : 500                    Bytes Rx     : 600
`;

test('padded pairs: a numbered item list field never takes the next label', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: SW_TRAIN }]);
    await check(bridge, [SW_TRAIN], tpl);
    const r = await gc.checkCandidate(bridge, { samples: [{ name: 's2', text: SW_TEST }] }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    for (const v of values(r.samples[0].output)) assert.doesNotMatch(v, /Hashing|\s{2,}/, `${v}\n${tpl}`);
    // A plain value on new data is still read ("RC4 AES128").
    const plain = SW_TEST.replace('Encryption   : AES256                 Hashing      : SHA1', 'Encryption   : RC4 AES128\nHashing      : SHA1');
    const r2 = await gc.checkCandidate(bridge, { samples: [{ name: 's3', text: plain }] }, tpl, { generator: 'heuristic' });
    const [rec] = records(r2.samples[0].output, 'username');
    assert.equal(rec.encryption, 'RC4 AES128', tpl);
    assert.equal(rec.hashing, 'SHA1', tpl);
}));

// A value on a line of pairs never holds a label ("x Uplink :" before
// "Radio :", where "Uplink :" leads a line of its own too): the line is
// no line of pairs, and no value ends in a label.
const HARDWARE = [
    ` HARDWARE DESCRIPTION

  Device   : EDGE_150

 Local   : x Uplink : x Radio :      Usb :     

 Local   : GIGABIT ETHERNET + SWITCH ETHERNET / 4 ports
 Uplink  : VDSL/1 Pair
 Dsp     : 0
`,
    ` HARDWARE DESCRIPTION

  Device   : EDGE_103

 Local   : x Uplink :      Radio :      Usb :     

 Local   : GIGABIT ETHERNET + SWITCH ETHERNET / 4 ports
 Dsp     : 2
`,
];

test('padded pairs: a value never holds or ends in a label', withEngine(async (t, bridge) => {
    const samples = HARDWARE.map((text, i) => ({ name: `s${i + 1}`, text }));
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    for (const s of r.samples) for (const v of values(s.output)) assert.doesNotMatch(v, /(?:^|\s)[A-Za-z]\S* ?:(?:\s|$)/, `${v}\n${tpl}`);
}));

// ------------------------------------- lossless lists vs a missing start

// Server mappings under each interface: a whole sub-block (every line of
// it) comes twice under one interface. A record missing its start line
// looks just the same, so the sub-blocks are never lists paired by
// position (review 1 of #602): gate 1 fails on the dropped values instead.
const MAPPINGS = `  Mapping Information:
  Interface  : Dialer1
    Global IP/Port     : current-interface/8080
    Inside IP/Port     : 192.0.2.24/80
    Protocol : 6(tcp)
    VPN instance-name  : ----
    Acl number         : 2600
    Vrrp id            : ----
    Description : web

    Global IP/Port     : current-interface/8443
    Inside IP/Port     : 192.0.2.25/443
    Protocol : 17(udp)
    VPN instance-name  : ----
    Acl number         : 2601
    Vrrp id            : ----
    Description : tls

  Interface  : Vlanif300
    Global IP/Port     : current-interface/0
    Inside IP/Port     : 198.51.100.1/0
    Protocol : 6(tcp)
    VPN instance-name  : blue
    Acl number         : ----
    Vrrp id            : 7
    Description : any

  Total :    3
`;

// The same with one mapping missing its "Acl number" line: lists by
// position would put the next mapping's ACL in its slot.
const MAPPINGS_NOACL = MAPPINGS.replace('    Acl number         : 2600\n', '');

test('repeats: sub-blocks repeated under the start line are no lists paired by position', withEngine(async (t, bridge) => {
    for (const text of [MAPPINGS, MAPPINGS_NOACL]) {
        const tpl = gc.heuristicTemplate([{ name: 's1', text }]);
        const r = await gc.checkCandidate(bridge, { samples: [{ name: 's1', text }] }, tpl, { generator: 'heuristic' });
        assert.equal(r.error, '', tpl);
        assert.doesNotMatch(tpl, /joinmatches/, tpl);
        // Never a wrong value passing gate 1: either gate 1 fails, or each
        // mapping's ACL is its own.
        if (r.gate1.passed) {
            const recs = records(r.samples[0].output, 'interface');
            for (const rec of recs) for (const v of Object.values(rec)) assert.ok(!Array.isArray(v), tpl);
        }
    }
}));

// Interfaces whose sub-block of addresses comes once each; one record's
// name line is not matched by the template's start ("==[mgmt]" has no
// digit where the others do). Its block must not join the record before
// as lists while gate 1 passes (review 1 of #602).
const PORTS = `== [onboard]
        ==[dmz1]
                mode: static
                ip: 192.0.2.1 255.255.255.0
                ipv6: ::/0
                status: down
                speed: n/a
        ==[dmz2]
                mode: static
                ip: 192.0.2.65 255.255.255.0
                ipv6: ::/0
                status: down
                speed: n/a
        ==[mgmt]
                mode: static
                ip: 198.51.100.4 255.255.255.248
                ipv6: ::/0
                status: up
                speed: 1000Mbps (Duplex: full)
        ==[port1]
                mode: static
                ip: 198.51.100.17 255.255.255.240
                ipv6: ::/0
                status: up
                speed: 1000Mbps (Duplex: full)
        ==[port2]
                mode: static
                ip: 0.0.0.0 0.0.0.0
                ipv6: ::/0
                status: up
                speed: 1000Mbps (Duplex: full)
        ==[port3]
                mode: static
                ip: 203.0.113.1 255.255.255.0
                ipv6: ::/0
                status: up
                speed: 100Mbps (Duplex: half)
        ==[port4]
                mode: static
                ip: 0.0.0.0 0.0.0.0
                ipv6: ::/0
                status: down
                speed: n/a
`;

test('repeats: a record whose start line is not matched joins no record before it', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: PORTS }]);
    const r = await gc.checkCandidate(bridge, { samples: [{ name: 's1', text: PORTS }] }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    assert.doesNotMatch(tpl, /joinmatches/, tpl);
    const walk = v => (Array.isArray(v) ? v.forEach(walk) : v && typeof v === 'object' ? Object.values(v).forEach(x => (Array.isArray(x) && x.every(y => typeof y !== 'object') && x.length > 1 ? assert.fail(`list ${JSON.stringify(x)}\n${tpl}`) : walk(x))) : null);
    if (r.gate1.passed) walk(r.samples[0].output);
}));

// Alert records with an optional first line: a record with no
// "Interface:" line must not merge into the one before as lists. TTP
// starts a record at any start line, so no template reads both forms as
// one record each: gate 1 fails on the dropped value instead.
const ALERTS = `Interface: Gi1/1
Error Code: ALERT-5-BLOCK
Timestamp:  2020 04 28 19 12 03
Description:  This port is blocked by the loop guard.
Recommendation:  Check the cabling.


Error Code: ALERT-5-COLLISION
Timestamp:  2020 08 27 13 50 25
Description:  Lower performance on this link.
Recommendation:  Set the duplex to auto.


Interface: Gi1/3
Error Code: ALERT-4-VIOLATION
Timestamp:  2020 08 27 13 53 22
Description:  Access denied to a device on this port.
Recommendation:  Disconnect the device.


Error Code: ALERT-5-FCS
Timestamp:  2020 08 27 13 48 25
Description:  Detected a faulty cable.
Recommendation:  Check the cable.
`;

test('repeats: records missing their start line are no lists', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: ALERTS }]);
    assert.doesNotMatch(tpl, /joinmatches/, tpl);
}));

// A power summary: the record started by its timestamp holds one line
// twice ("Total of Power Group 3:" and "Total of Power Group 0:", one
// after each group's table). One line repeating is a list in step, not a
// record missing its start line (#601). (Card names and numbers invented.)
const POWER = `Tue Mar 03 09:15:22.101 EST
================================================================================
CHASSIS LEVEL POWER INFO: 3
================================================================================
   Total output power capacity (Group 3 + Group 0) :    5333W +    5333W
   Total output power required                     :    7164W
   Total power input                               :    0441W
   Total power output                              :    0715W

Power Group 3: 
================================================================================
   Power       Supply      --------Input-------   ----Output----    Status
   Module      Type        Volts A/B   Amps A/B   Volts     Amps    
================================================================================
   3/PM3       7kW-AC      81.3/81.3   4.4/ 4.8    07.0     72.3    Failed 
   3/PM0       7kW-AC      81.3/81.3   4.3/ 7.6    07.0     78.9    OK 

Total of Power Group 3:       595W/  ( 5.4/ 5.1)A     546W/ 87.9A

Power Group 0: 
================================================================================
   Power       Supply      --------Input-------   ----Output----    Status
   Module      Type        Volts A/B   Amps A/B   Volts     Amps    
================================================================================
   3/PM7       7kW-AC      81.3/81.3   7.2/ 7.6    07.0     74.9    OK 
   3/PM4       7kW-AC      81.3/81.3   4.0/ 4.4    07.0     75.1    OK 

Total of Power Group 0:       519W/  ( 8.9/ 5.7)A     532W/ 83.7A

================================================================================
   Location     Card Type            Power       Power       Status
                                     Allocated   Used
                                     Watts       Watts
================================================================================
   3/3          LCX6-45X033G           637         831       ON 
   3/0                 -                78           -       RESERVED 
   3/7                 -                78           -       RESERVED 
   3/4                 -                78           -       RESERVED 
   3/RP3        LCX6-RP                 63          42       ON 
   3/RP0        LCX6-RP                 63          79       ON 
   3/FC3        LCX6-8831-FC           071          96       ON 
   3/FC0        LCX6-8831-FC           071          63       ON 
   3/FC7        LCX6-8831-FC           071          99       ON 
   3/FC4        LCX6-8831-FC           071          99       ON 
   3/FC1        LCX6-8831-FC           071          92       ON 
   3/FC8        LCX6-8831-FC           071          99       ON 
   3/FT3        LCX6-8831-FAN          021          73       ON 
   3/FT0        LCX6-8831-FAN          021          06       ON 
   3/FT7        LCX6-8831-FAN          021          70       ON 
   3/SC3        LCX6-SC                 48          02       ON 
   3/SC0        LCX6-SC                 48          08       ON 
`;

test('repeats: one line repeating in a record is a list, not a missing start', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: POWER }]);
    await check(bridge, [POWER], tpl);
}));

// -------------------------------------------------- known wrong passes

// Address translations: "NAT from <a> to <b>" lines, each followed by its
// "flags idle <t> timeout <t>" line. The two are statements, not one
// header-less table: their words are literal, never col1/col2 values.
const XLATE = `5 in use, 5 most used
Flags: D - DNS, i - dynamic, r - portmap, s - static, I - identity, T - twice
NAT from any:192.0.2.2 to any:198.51.100.0/24
flags idle 277:05:26 timeout 0:00:00
NAT from any:192.0.2.0/24 to any:203.0.113.0/24
flags idle 277:05:26 timeout 0:00:00
NAT from any:192.0.2.9, 192.0.2.10/31, 192.0.2.12/30,
192.0.2.16/28, 192.0.2.32/29, 192.0.2.40/30,
192.0.2.44/31 to any:0.0.0.0
flags idle 277:05:26 timeout 0:00:00
NAT from any:192.0.2.0/24 to any:203.0.113.0/24
flags idle 277:05:14 timeout 0:00:00
`;

// The same, with one translation's flags on its own line ("flags s idle"
// after its addresses): six translations, five flags lines. Each line of
// flags is its own translation's, never a list in the heading's record
// paired by position (review 1 of #602).
const XLATE6 = `6 in use, 7 most used
Flags: D - DNS, i - dynamic, r - portmap, s - static, I - identity, T - twice
e - extended
NAT from any:192.0.2.2 to any:198.51.100.0/24
flags idle 12:05:26 timeout 0:00:00
NAT from any:192.0.2.0/24 to any:203.0.113.0/24
flags idle 13:05:26 timeout 0:00:00
NAT from any:192.0.2.9 to any:198.51.100.7
flags idle 14:05:26 timeout 0:00:00
NAT from any:192.0.2.40, 192.0.2.48/31, 192.0.2.52/30,
192.0.2.56/29, 192.0.2.64/30,
192.0.2.70/31 to any:0.0.0.0
flags idle 15:05:26 timeout 0:00:00
NAT from any:192.0.2.0/24 to any:203.0.113.0/24
flags idle 16:05:14 timeout 0:00:00
NAT from inside:192.0.2.150 to outside:203.0.113.252 flags s idle 0:01:37 timeout 0:00:00
`;

test('statements: a line after each record\'s start is that record\'s, not a list', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: XLATE6 }]);
    const r = await check(bridge, [XLATE6], tpl);
    assert.doesNotMatch(tpl, /joinmatches/, tpl);
    const recs = records(r.samples[0].output, 'nat_from');
    assert.equal(recs.length, 6, tpl);
    const idle = recs.map(x => Object.keys(x).filter(k => /idle/.test(k)).map(k => x[k]));
    assert.deepEqual(idle, [['12:05:26'], ['13:05:26'], ['14:05:26'], ['15:05:26'], ['16:05:14'], ['0:01:37']], tpl);
}));

test('statements: word-led single-spaced lines are no header-less table', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: XLATE }]);
    const r = await check(bridge, [XLATE], tpl);
    assert.doesNotMatch(tpl, /\{\{ col\d/, tpl);
    for (const v of values(r.samples[0].output)) assert.ok(!['NAT', 'from', 'to', 'flags', 'idle', 'timeout'].includes(v), `${v}\n${tpl}`);
    const recs = records(r.samples[0].output, 'nat_from');
    assert.deepEqual(recs.filter(x => x.to).map(x => x.to), ['any:198.51.100.0/24', 'any:203.0.113.0/24', 'any:203.0.113.0/24'], tpl);
}));

// Policy match results: a quoted rule name of one or more words, then
// "; index: <n>". The name is one value, never cut at a word of the
// longest one, and no field is named from it.
const POLICY = `"Allow 192.0.2.58-To-Resolver DNS; index: 1" {
        from Internal;
        source 192.0.2.58;
        to External;
        destination 198.51.100.8;
        action allow;
}

"Allow 192.0.2.58-To-198.51.100.1; index: 2" {
        from Internal;
        source 192.0.2.58;
        to External;
        destination 198.51.100.1;
        action allow;
}

"Allow Lab_Objects-To-203.0.113.10; index: 4" {
        from Internal;
        source 192.0.2.59;
        to External;
        destination 203.0.113.10;
        action allow;
}
`;

test('statements: a name of varying length before the same "label:" tail is one value', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: POLICY }]);
    const r = await check(bridge, [POLICY], tpl);
    assert.doesNotMatch(tpl, /\{\{ dns\b/i, tpl);
    const recs = records(r.samples[0].output, 'index');
    assert.equal(recs.length, 3, tpl);
    const nameKey = Object.keys(recs[0]).find(k => recs.every(x => typeof x[k] === 'string' && /-To-/.test(x[k])));
    assert.ok(nameKey, tpl);
    assert.deepEqual(recs.map(x => x[nameKey]), ['192.0.2.58-To-Resolver DNS', '192.0.2.58-To-198.51.100.1', 'Lab_Objects-To-203.0.113.10'], tpl);
}));
