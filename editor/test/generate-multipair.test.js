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

// A value that is itself a list of "name: value" items ("Parent: (1)none
// Tunnel: (1)AES") is read item by item, each item a field named under
// the line's label, so no value holds the next item's label; a plain
// value of the same label is its own line.
const CIPHERS = [
    `Username     : dave                   Index        : 21
Encryption   : Parent: (1)none  Tunnel: (1)AES-GCM-256  Datagram: (1)AES128
Hashing      : Parent: (1)none  Tunnel: (1)SHA384  Datagram: (1)SHA1

Username     : erin                   Index        : 22
Encryption   : RC4 AES128
Hashing      : SHA1
`,
];

test('padded pairs: a value made of "name: value" items is read item by item', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: CIPHERS[0] }]);
    const r = await check(bridge, CIPHERS, tpl);
    const recs = records(r.samples[0].output, 'username');
    assert.equal(recs.length, 2, tpl);
    assert.equal(recs[0].encryption_parent, '(1)none', tpl);
    assert.equal(recs[0].encryption_tunnel, '(1)AES-GCM-256', tpl);
    assert.equal(recs[0].hashing_datagram, '(1)SHA1', tpl);
    assert.equal(recs[1].encryption, 'RC4 AES128', tpl);
    assert.equal(recs[1].hashing, 'SHA1', tpl);
    for (const v of values(r.samples[0].output)) assert.doesNotMatch(v, /\s{2,}\S.*:/, `${v}\n${tpl}`);
}));

// ------------------------------------- lossless lists vs a missing start

// Server mappings under each interface: a whole sub-block (every line of
// it) comes twice under one interface. Its values are lists, one entry per
// sub-block, all in step: no record's value is lost (#601).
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

test('repeats: a sub-block nested under the start line twice is lists in step', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: MAPPINGS }]);
    const r = await check(bridge, [MAPPINGS], tpl);
    const recs = records(r.samples[0].output, 'interface');
    assert.equal(recs.length, 2, tpl);
    const inside = Object.keys(recs[0]).find(k => /inside_ip_port$/.test(k));
    assert.ok(inside, tpl);
    assert.deepEqual([].concat(recs[0][inside]), ['192.0.2.24/80', '192.0.2.25/443'], tpl);
    assert.deepEqual([].concat(recs[1][inside]), ['198.51.100.1/0'], tpl);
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
