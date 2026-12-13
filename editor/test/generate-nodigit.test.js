// Tests for the Generate heuristic's data lines with no digit (#518):
// such a line is data when it has the shape of another data line (a
// dot-leader "label.... value" line, a table row) or when its words vary
// between samples or records; its varying words are captured, and a
// field or group is never named after one of them.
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

/** vars is the variable names of a template, in order. */
const vars = tpl => [...tpl.matchAll(/\{\{ (\w+)/g)].map(m => m[1]).filter(n => n !== '_start_' && n !== 'ignore');
/** groupNames is the data groups' names, without "*". */
const groupNames = tpl => [...tpl.matchAll(/<group name="([^"*]+)\*?">/g)].map(m => m[1]);
/** voidLines is the void group's lines. */
const voidLines = tpl => ((tpl.match(/<group void="">\n([\s\S]*?)<\/group>/) || [])[1] || '').split('\n').filter(Boolean);
/** named: some name is n, or n with a _<number> suffix. */
const named = (names, n) => names.some(x => x === n || new RegExp(`^${n}_\\d+$`).test(x));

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

// ------------------------------------------------------- dot leaders

// A controller's system summary: labels padded with a dot leader up to
// the value column. Digit-free values ("EDGE-CTL-1", "Unknown", "Power on
// reset") are values of their label, never names or void lines.
const SYSINFO = [
    `Manufacturer's Name.............................. Example Networks Inc.
Product Name..................................... Edge Controller
Product Version.................................. 8.10.1.0
System Name...................................... EDGE-CTL-1
System Location.................................. Lab Rack Four
IP Address....................................... 192.0.2.5
Last Reset....................................... Power on reset
Memory Current Usage............................. Unknown
CPU Current Usage................................ Unknown
`,
    `Manufacturer's Name.............................. Example Networks Inc.
Product Name..................................... Edge Controller
Product Version.................................. 8.5.2.0
System Name...................................... CORE-CTL
System Location.................................. Closet
IP Address....................................... 198.51.100.7
Last Reset....................................... Software reset
Memory Current Usage............................. 41
CPU Current Usage................................ 7
`,
];

test('dot-leader lines are label/value lines: digit-free values are captured, never names (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(SYSINFO);
    const names = vars(tpl).concat(groupNames(tpl));
    ['edge_ctl_1', 'core_ctl', 'unknown', 'power_on_reset', 'software_reset', 'lab_rack_four', 'closet'].forEach(n => assert.ok(!named(names, n), `${n} is a name:\n${tpl}`));
    ['system_name', 'system_location', 'last_reset', 'memory_current_usage', 'product_version'].forEach(n => assert.ok(names.includes(n), `${n} missing:\n${tpl}`));
    assert.ok(!voidLines(tpl).some(l => /System Name|Last Reset|Memory Current/.test(l)), tpl);
    const r = await check(bridge, SYSINFO, tpl);
    const one = (s, k) => records(r.samples[s].output, k).map(x => x[k]);
    assert.deepEqual(one(0, 'system_name'), ['EDGE-CTL-1'], tpl);
    assert.deepEqual(one(1, 'system_name'), ['CORE-CTL'], tpl);
    assert.deepEqual(one(0, 'last_reset'), ['Power on reset'], tpl);
    assert.deepEqual(one(0, 'system_location'), ['Lab Rack Four'], tpl);
    assert.deepEqual(one(0, 'memory_current_usage').map(String), ['Unknown'], tpl);
}));

// ---------------------------------------------------- table rows

// A row with no digit among rows that have one, each row followed by
// deeper lines of its own: the row is a row, not a header over the
// lines below it, and its status words are values ("Up", "Network").
const ROUTER_IFS = [
    `Interface-Name                   Adm       Opr(v4/v6)  Mode    Port/SapId
   IP-Address                                                  PfxState
-------------------------------------------------------------------------------
core-uplink-1                    Up        Down/Up     IES     lag-21:300
   2001:db8:10::2/64                                           PREFERRED
   fe80::1/64                                                  PREFERRED
system                           Up        Up/Up       Network system
   192.0.2.64/32                                               n/a
   2001:db8::1a0/128                                           PREFERRED
to-edge-02                       Up        Up/Up       Network 1/1/c4/1:2415
   198.51.100.121/31                                           n/a
-------------------------------------------------------------------------------
`,
];

test('a digit-free row among rows with deeper lines is a row, its status words values (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(ROUTER_IFS);
    const names = vars(tpl).concat(groupNames(tpl));
    ['up', 'network', 'system', 'system_up_up_up', 'network_system'].forEach(n => assert.ok(!named(names, n), `${n} is a name:\n${tpl}`));
    assert.ok(!voidLines(tpl).some(l => l.startsWith('system')), tpl);
    const r = await check(bridge, ROUTER_IFS, tpl);
    // The system row is a record of its own, its first word a value.
    const out = JSON.stringify(r.samples[0].output);
    assert.ok(out.includes('"system"') && out.includes('"Network"'), `${out}\n${tpl}`);
}));

// --------------------------------------------- sentences that vary

// Interface status sentences whose first words are values ("Full-duplex,"
// "Auto-duplex,") and whose word count differs: they are data, not table
// headers over the line below them, and no field is named after a value.
const DUPLEX = [
    `Port1 is up, line protocol is up
  Hardware is Fast Ethernet, address is 0000.5e00.5301
  Full-duplex, 100Mb/s, media type is RJ45
  output flow-control is off, input flow-control is off
  ARP type: ARPA, ARP Timeout 04:00:00
Port2 is down, line protocol is down
  Hardware is Fast Ethernet, address is 0000.5e00.5302
  Auto-duplex, Auto-speed, media type is unknown
  output flow-control is off, input flow-control is off
  ARP type: ARPA, ARP Timeout 04:00:00
`,
    `Port3 is up, line protocol is up
  Hardware is Fast Ethernet, address is 0000.5e00.5303
  Half-duplex, 10Mb/s, media type is RJ45
  output flow-control is unsupported, input flow-control is unsupported
  ARP type: ARPA, ARP Timeout 04:00:00
`,
];

test('a varying sentence led by a value is data, not a header, and names no field (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(DUPLEX);
    const names = vars(tpl).concat(groupNames(tpl));
    ['auto_duplex', 'full_duplex', 'half_duplex', 'auto_speed', 'unknown', 'off', 'unsupported', 'rj45'].forEach(n => assert.ok(!named(names, n), `${n} is a name:\n${tpl}`));
    assert.ok(!voidLines(tpl).some(l => /duplex|flow-control/.test(l)), tpl);
    const r = await check(bridge, DUPLEX, tpl);
    const out = JSON.stringify(r.samples.map(s => s.output));
    // The words before the shared words, each ending in ",", are a value
    // each, named for what the words end in (review 2 of #518).
    ['Auto-duplex', 'Auto-speed', 'unknown', 'Half-duplex', '10Mb/s', 'unsupported'].forEach(v => assert.ok(out.includes(`"${v}"`), `${v} not captured: ${out}\n${tpl}`));
    assert.ok(/^ {2}\{\{ duplex \}\}, \{\{ speed \}\}, media type is/m.test(tpl), tpl);
}));

// --------------------------------------------------- constant lines

test('a digit-free sentence the same in every sample and record stays in the void group (#518)', () => {
    const samples = [
        'Building configuration, please wait\nhostname edge-1\ninterface Gi0/1\n',
        'Building configuration, please wait\nhostname core-2\ninterface Gi0/2\n',
    ];
    const tpl = gc.heuristicTemplate(samples);
    assert.ok(voidLines(tpl).some(l => l.startsWith('Building configuration, please wait')), tpl);
});

// ------------------------------------- statements with a word value

// A statement whose value has no digit in one interface ("Line speed
// unknown") and a number in another: it is that statement, not a header
// over the line below it; and "type is" with a word value or a number is
// one line whose shared words stay literal.
const SPEEDS = [
    `Port 0/1 is up
  Line speed 1000000 kbps
  Mean rate 5/7 bits/s
  type is 10Gbase-SR
Port 0/2 is down
  Line speed unknown
  Mean rate 0/0 bits/s
  type is Fabric Extender Transceiver
`,
];

test('a statement whose value has no digit is that statement, its shared words literal (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(SPEEDS);
    const names = vars(tpl).concat(groupNames(tpl));
    ['unknown', 'line_speed_unknown', 'fabric_extender_transceiver'].forEach(n => assert.ok(!named(names, n), `${n} is a name:\n${tpl}`));
    assert.ok(!voidLines(tpl).some(l => /Line speed|type is/.test(l)), tpl);
    assert.ok(/^ {2}type is \{\{ type /m.test(tpl), tpl);
    const r = await check(bridge, SPEEDS, tpl);
    const out = JSON.stringify(r.samples[0].output);
    ['unknown', 'Fabric Extender Transceiver', '10Gbase-SR'].forEach(v => assert.ok(out.includes(`"${v}"`), `${v}: ${out}\n${tpl}`));
}));

// ----------------------------------- sections of several kinds

// Interfaces of several kinds are one list of sections (their kind is a
// value, not a group name). Two lines led by one word come in one order,
// the second missing in some sections: they are two lines, not a list of
// one line read as a phrase.
const KINDS = [
    `Gigabit 0/0 is up, line protocol is up
  Mean input rate 504776 bits/s (over 4 seconds)
  Mean load 0.050 percent (over 4 seconds)
Loopback 1 is up, line protocol is up
  Mean input rate 0 bits/s (over 4 seconds)
Gigabit 0/1 is down, line protocol is down
  Mean input rate 12 bits/s (over 4 seconds)
  Mean load 0.001 percent (over 4 seconds)
`,
];

test('sections of several kinds are one group; lines that only drop at the end stay two lines (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(KINDS);
    const names = vars(tpl).concat(groupNames(tpl));
    ['gigabit', 'loopback'].forEach(n => assert.ok(!named(names, n), `${n} is a name:\n${tpl}`));
    assert.ok(!/Mean \{\{ \w+ \| ORPHRASE/.test(tpl), tpl);
    const r = await check(bridge, KINDS, tpl);
    const out = JSON.stringify(r.samples[0].output);
    // (The load is read as a number: 0.050 is 0.05.)
    ['504776', '0.05', '0.001'].forEach(v => assert.ok(new RegExp(`:"?${v.replace('.', '\\.')}"?[,}]`).test(out), `${v}: ${out}\n${tpl}`));
}));

// ------------------------------------------------ line families (review)

// Two feature lines that differ only in their label phrase ("Spanning
// tree", "Storm control"), each in its own sample: they are two lines,
// each feature's state its own field, never one family whose field holds
// both features' states.
const FEATURES = [
    `Port1/0/1 is up
  Spanning tree is enabled on this port
  MTU 1500 bytes
Port1/0/4 is up
  Spanning tree is disabled on this port
  MTU 1500 bytes
`,
    `Port1/0/2 is down
  Storm control is disabled on this port
  MTU 9000 bytes
Port1/0/5 is down
  Storm control is enabled on this port
  MTU 9000 bytes
`,
];

test('lines that differ only in their label phrase are two lines, not a family (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(FEATURES);
    const names = vars(tpl).concat(groupNames(tpl));
    ['value', 'this_port', 'link', 'not', 'identifier'].forEach(n => assert.ok(!named(names, n), `${n} is a name:\n${tpl}`));
    assert.ok(/^ {2}Spanning tree is \{\{ \w+ \}\} on this port$/m.test(tpl), tpl);
    assert.ok(/^ {2}Storm control is \{\{ \w+ \}\} on this port$/m.test(tpl), tpl);
    const r = await check(bridge, FEATURES, tpl);
    const out = JSON.stringify(r.samples.map(s => s.output));
    ['Spanning', 'Storm', 'tree', 'control'].forEach(v => assert.ok(!out.includes(`"${v}"`), `${v} captured: ${out}\n${tpl}`));
}));

// Section titles of a link-state database that differ in their first
// words ("Router", "Summary Network"): the titles are the same in every
// sample, so they stay literal, and their words are never values.
const LSDB = [
    `Router Link States (Area 7)

Link ID         ADV Router      Age  Seq#
192.0.2.1       192.0.2.1       120  0x80000002
192.0.2.2       192.0.2.2       340  0x80000005

Network Link States (Area 7)

Link ID         ADV Router      Age  Seq#
198.51.100.9    192.0.2.2       118  0x80000001

Summary Network Link States (Area 7)

Link ID         ADV Router      Age  Seq#
203.0.113.0     192.0.2.1       612  0x80000003
`,
    `Router Link States (Area 9)

Link ID         ADV Router      Age  Seq#
192.0.2.7       192.0.2.7       20   0x80000001

Summary Network Link States (Area 9)

Link ID         ADV Router      Age  Seq#
203.0.113.64    192.0.2.7       31   0x80000004
`,
];

test('constant titles that differ in their first words stay literal (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(LSDB);
    const names = vars(tpl).concat(groupNames(tpl));
    ['value', 'link_states', 'link'].forEach(n => assert.ok(!named(names, n), `${n} is a name:\n${tpl}`));
    assert.ok(/^Summary Network Link States \(Area/m.test(tpl), tpl);
    assert.ok(/^Router Link States \(Area/m.test(tpl), tpl);
    const r = await check(bridge, LSDB, tpl);
    const out = JSON.stringify(r.samples.map(s => s.output));
    ['Router', 'Summary', 'Network', 'Summary Network'].forEach(v => assert.ok(!out.includes(`"${v}"`), `${v} captured: ${out}\n${tpl}`));
}));

// Two status sentences, the same in every sample, that differ in their
// first words: literal text (void lines), not data with "not" as a field.
const SNTP = [
    `server           source       stratum
192.0.2.10       Loopback 1   5

broadcast client mode is not enabled
SNTP Authentication is not enabled
`,
    `server           source       stratum
198.51.100.4     Loopback 2   3

 broadcast client mode is not enabled
 SNTP Authentication is not enabled
`,
];

test('constant sentences that differ in their first words are never a family (#518)', () => {
    const tpl = gc.heuristicTemplate(SNTP);
    const names = vars(tpl).concat(groupNames(tpl));
    ['value', 'not', 'identifier', 'enabled'].forEach(n => assert.ok(!named(names, n), `${n} is a name:\n${tpl}`));
    assert.ok(/^ ?broadcast client mode is not enabled/m.test(tpl), tpl);
    assert.ok(/^ ?SNTP Authentication is not enabled/m.test(tpl), tpl);
});

// -------------------------------- headers and comma tails (review)

// A table header led by the word of another sample's header, its
// columns two spaces or more apart: never a statement whose value is the
// rest of the header.
const POWER = [
    `Module   Available     Used     Remaining
          (Watts)     (Watts)    (Watts)
------   ---------   --------   ---------
1           740.0      330.0       410.0
Interface Admin  Oper       Power   Device              Class Max
                            (Watts)
--------- ------ ---------- ------- ------------------- ----- ----
Gi1/0/1   auto   on         30.0    EXAMPLE-AP-1        4     30.0
Gi1/0/2   auto   off        0.0     n/a                 n/a   30.0
`,
    `Available:370.0(w)  Used:55.6(w)  Remaining:314.4(w)

Interface Admin  Oper            Power(Watts)     Device              Class
                            From PS    To Device
--------- ------ ---------- ---------- ---------- ------------------- -----

Gi2/1     auto   off        0.0        0.0        n/a                 n/a
Gi2/5     auto   on         16.2       15.4       Lab Phone           4
`,
    `Interface Admin  Priority     Oper      Power(Watts)    Device             Class Police ActConsumption
                 (enabled )            From PS To PD
---------------- ---------- ---------- ------- ------- ------------------- ----- ------ --------------

Totals:             0 pd(s) on             0.0     0.0
`,
];

test('a header is never read as a statement with a two-space value (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(POWER);
    assert.ok(!/^Interface Admin (Oper )?\{\{/m.test(tpl), tpl);
    const r = await gc.checkCandidate(bridge, { samples: POWER.map((text, i) => ({ name: `s${i + 1}`, text })) }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    const out = JSON.stringify(r.samples.map(s => s.output));
    assert.ok(!/"[^"]*(Oper|Device|Priority)[^"]*"/.test(out), `${out}\n${tpl}`);
}));

// A status sentence with a tail after a "," on some lines: the tail is no
// part of the status word's value.
const ADMIN = [
    `Ethernet1/1 is up
admin state is up, Dedicated Interface
  MTU 1500 bytes, BW 10000000 Kbit
Ethernet1/2 is down
admin state is down, Dedicated Interface
  MTU 9216 bytes, BW 10000000 Kbit
`,
    `Ethernet1/3 is up
admin state is up,
  MTU 1500 bytes, BW 1000000 Kbit
Vlan10 is up
admin state is up
  MTU 1500 bytes, BW 1000000 Kbit
`,
];

test('a status word followed by a comma tail is not captured with the tail (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(ADMIN);
    const r = await gc.checkCandidate(bridge, { samples: ADMIN.map((text, i) => ({ name: `s${i + 1}`, text })) }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    const out = JSON.stringify(r.samples.map(s => s.output));
    assert.ok(!/"[^"]*, Dedicated Interface"/.test(out), `${out}\n${tpl}`);
}));

// ------------------------------------------- truncated cells (review)

// A cell cut short with "..." is a value, not a dot-leader label: a dot
// leader has four dots or more.
const TRUNC = [
    `Name              Group    AP Type  IP-Address
----              -----    -------  ----------
lobby-ap-north... default  315      192.0.2.5
conference        default  315      192.0.2.6
warehouse-east... campus   325      192.0.2.7
`,
];

test('a cell cut short with three dots is a value, not a dot-leader label (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(TRUNC);
    const names = vars(tpl).concat(groupNames(tpl));
    ['lobby_ap_north', 'warehouse_east', 'conference_default'].forEach(n => assert.ok(!named(names, n), `${n} is a name:\n${tpl}`));
    const r = await check(bridge, TRUNC, tpl);
    const out = JSON.stringify(r.samples[0].output);
    ['lobby-ap-north...', 'warehouse-east...', 'conference'].forEach(v => assert.ok(out.includes(`"${v}"`), `${v}: ${out}\n${tpl}`));
}));

// ------------------------------------- statement value names (review)

// "Line speed" with a number and unit in one interface and a word in
// another: the value is named from its whole label, never from "line"
// alone (which another line's value has), and the number stays a number.
const LINESPEED = [
    `Gigabit 0/0 is up, line protocol is up
  Line speed 1000000 kbps
  MTU 1500 bytes
Gigabit 0/1 is down, line protocol is down
  Line speed unknown
  MTU 1500 bytes
`,
];

test('a statement value is named from its whole label; a number with a constant unit stays a number (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(LINESPEED);
    const names = vars(tpl).concat(groupNames(tpl));
    assert.ok(!names.some(n => /^line_value/.test(n)), tpl);
    assert.ok(/^ {2}Line speed \{\{ line_speed_kbps \| DIGIT \| to_int \}\} kbps$/m.test(tpl), tpl);
    assert.ok(/^ {2}Line speed \{\{ line_speed \}\}$/m.test(tpl), tpl);
    const r = await check(bridge, LINESPEED, tpl);
    const out = JSON.stringify(r.samples[0].output);
    assert.ok(out.includes('"line_speed_kbps":1000000') && out.includes('"line_speed":"unknown"'), `${out}\n${tpl}`);
}));

test('a constant statement beside lines of its label with a clause after them is named from the label (#518)', () => {
    const tpl = gc.heuristicTemplate([`Gigabit 0/0 is up, line protocol is up
  Line speed 1000000 kbps
Gigabit 0/1 is down, line protocol is down
  Line speed unknown
Gigabit 0/2 is up, line protocol is up
  Line speed 100000 kbps, bandwidth limit 5000 kbps
`]);
    const names = vars(tpl).concat(groupNames(tpl));
    assert.ok(!names.some(n => /^line_value/.test(n)), tpl);
    assert.ok(/^ {2}Line speed \{\{ line_speed \}\}$/m.test(tpl), tpl);
});

// Lists whose first lines differ in their first word, each with entries
// under it, two in one sample: the word is a value (the list's type), in
// one family named from the label after it.
const ACLS = [
    `Standard IP access list mgmt
    10 permit 192.0.2.1
    20 permit 192.0.2.9
Extended IP access list edge-in
    10 permit tcp any host 192.0.2.5 eq www
    20 deny ip any any
`,
    `Extended IP access list core-out
    10 permit tcp any host 198.51.100.5 eq 22
Standard IP access list ops
    10 permit 198.51.100.7
`,
];

test('records whose first lines differ in their first word, two in one sample, are one family (#518)', () => {
    const tpl = gc.heuristicTemplate(ACLS);
    // The start is the list's type, the value after the label its name
    // (review 2 of #518).
    assert.ok(/^\{\{ ip_access_list_type \}\} IP access list \{\{ ip_access_list \}\}$/m.test(tpl), tpl);
    assert.ok(!/^(Standard|Extended) IP access list/m.test(tpl), tpl);
});

test('a constant status line with a clause after its comma keeps the clause literal (#518)', withEngine(async (t, bridge) => {
    const text = `Ethernet1/1 is up
admin state is up, Dedicated Interface
  MTU 1500 bytes
Ethernet1/2 is up
admin state is up,
  MTU 9216 bytes
`;
    const tpl = gc.heuristicTemplate(text);
    const r = await gc.checkCandidate(bridge, { samples: [{ name: 's1', text }] }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    assert.ok(!/"[^"]*, Dedicated Interface"/.test(JSON.stringify(r.samples[0].output)), `${JSON.stringify(r.samples[0].output)}\n${tpl}`);
}));

// ------------------------------------------------ review round 2 (#518)

/** captured: the values of every sample's output, as JSON. */
const outJSON = r => JSON.stringify(r.samples.map(s => s.output));

// Two records whose label phrase differs ("Group name is" and "IP
// redundancy name is", "Active router is" and "Standby router is") at
// different places in their records: labels, never one value.
const STANDBY = `Vlan10 - Group 10
  State is Active
  Virtual IP address is 192.0.2.1
  Authentication text, string "alpha"
  Active router is 192.0.2.3, priority 110 (expires in 9.5 sec)
  Priority 110 (configured 110)
  Group name is "grp-vl10-1" (default)
Vlan20 - Group 2
  State is Standby
  Virtual IP address is 198.51.100.1
  Standby router is 198.51.100.4, priority 90 (expires in 8.1 sec)
  Priority 90 (configured 90)
  IP redundancy name is "grp-vl20-2" (default)
`;

test('label phrases that differ between records at different places are two lines (#518 review 2)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(STANDBY);
    assert.ok(/^ {2}Group name is \{\{ \w+/m.test(tpl), tpl);
    assert.ok(/^ {2}IP redundancy name is \{\{ \w+/m.test(tpl), tpl);
    assert.ok(/^ {2}Active router is \{\{ \w+/m.test(tpl), tpl);
    assert.ok(/^ {2}Standby router is \{\{ \w+/m.test(tpl), tpl);
    const r = await check(bridge, STANDBY, tpl);
    // ("Active" and "Standby" are the state's values.)
    assert.ok(!/"(?!state")\w+":"(Group|IP redundancy|Active|Standby)"/.test(outJSON(r)), `${outJSON(r)}\n${tpl}`);
}));

// Lines of two sub-blocks of one record ("Input:", "Output:") that differ
// in their label word, a number after it: two lines, the label literal.
const COUNTERS = `Te0/0/0/1 is up
  Input:
     Received 15 broadcast packets, 7 multicast packets
  Output:
     Output 3 broadcast packets, 2 multicast packets
Te0/0/0/2 is up
  Input:
     Received 9 broadcast packets, 1 multicast packets
  Output:
     Output 4 broadcast packets, 6 multicast packets
`;

test('a label word before a number is no value start, in sub-blocks of one record (#518 review 2)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(COUNTERS);
    assert.ok(/^ +Received \{\{ \w+ \| DIGIT \| to_int \}\} broadcast packets/m.test(tpl), tpl);
    assert.ok(/^ +Output \{\{ \w+ \| DIGIT \| to_int \}\} broadcast packets/m.test(tpl), tpl);
    const r = await check(bridge, COUNTERS, tpl);
    assert.ok(!/"(Received|Output) \d+"/.test(outJSON(r)), `${outJSON(r)}\n${tpl}`);
}));

// The Spanning tree / Storm control pair with a label word after the
// phrase in place of "is": still two lines, the phrases never a value.
const FEATURE_WORD = [
    `Port1/0/1 is up
  Spanning tree feature enabled on this port
Port1/0/2 is up
  Storm control feature disabled on this port
Port1/0/3 is up
  Spanning tree feature disabled on this port
`,
    `Port1/0/4 is down
  Storm control feature enabled on this port
Port1/0/5 is down
  Spanning tree feature enabled on this port
`,
];

test('a label phrase before a label word is no value start (#518 review 2)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(FEATURE_WORD);
    assert.ok(/^ {2}Spanning tree feature \{\{ \w+ \}\} on this port$/m.test(tpl), tpl);
    assert.ok(/^ {2}Storm control feature \{\{ \w+ \}\} on this port$/m.test(tpl), tpl);
    const r = await check(bridge, FEATURE_WORD, tpl);
    ['Spanning tree', 'Storm control', 'Spanning', 'Storm'].forEach(v => assert.ok(!outJSON(r).includes(`"${v}"`), `${v} captured: ${outJSON(r)}\n${tpl}`));
}));

// Titles indented under the last row of the table before them, each over a
// table of its own: no records of a value, so the titles stay literal.
const LSDB_INDENTED = `        OSPF Router with ID(192.0.2.1) (Process ID 1)

                 Router Link States (Area 0.0.0.2)

Link ID         ADV Router      Age         Seq#
192.0.2.1       192.0.2.1       00:29:08    0x80000031
192.0.2.2       192.0.2.2       00:29:09    0x80000066

                 Net Link States (Area 0.0.0.2)

Link ID         ADV Router      Age         Seq#
198.51.100.1    192.0.2.1       00:29:08    0x80000001

                 Summary Net Link States (Area 0.0.0.2)

Link ID         ADV Router      Age         Seq#
203.0.113.0     192.0.2.1       00:13:20    0x80000028
203.0.113.64    192.0.2.2       00:09:16    0x80000054
`;

test('titles over tables are never value starts (#518 review 2)', () => {
    const tpl = gc.heuristicTemplate(LSDB_INDENTED);
    assert.ok(/^ +Router Link States \(Area/m.test(tpl), tpl);
    assert.ok(/^ +Summary Net Link States \(Area/m.test(tpl), tpl);
    assert.ok(!/\{\{ link_states/.test(tpl), tpl);
});

// Session records whose first line ("Session state is …") is missing in
// one record: most of the record's values would repeat, so they are no
// repeating line. No lists merge two records; gate 1 fails honestly.
const SESSIONS = `NeighAddr          LD/RD    RH/RS   State   Int
192.0.2.2          1/4      Up      Up      Gi0/1
Session state is UP and using echo function with 50 ms interval.
Session Host: Software
OurAddr: 192.0.2.1
Local Diag: 0, Demand mode: 0, Poll bit: 0
MinTxInt: 50000, MinRxInt: 50000, Multiplier: 3
Received MinRxInt: 50000, Received Multiplier: 3
Rx Count: 1201, Rx Interval (ms) min/max/avg: 1/56/45
Tx Count: 1305, Tx Interval (ms) min/max/avg: 1/80/46
Uptime: 00:37:27
NeighAddr          LD/RD    RH/RS   State   Int
198.51.100.2       2/7      Up      Up      Gi0/2
Session Host: Hardware
OurAddr: 198.51.100.1
Local Diag: 0, Demand mode: 0, Poll bit: 0
MinTxInt: 999000, MinRxInt: 999000, Multiplier: 3
Received MinRxInt: 999000, Received Multiplier: 3
Rx Count: 85, Rx Interval (ms) min/max/avg: 1/996/868
Tx Count: 86, Tx Interval (ms) min/max/avg: 1/996/859
Uptime: 00:01:13
NeighAddr          LD/RD    RH/RS   State   Int
203.0.113.2        3/9      Up      Up      Gi0/3
Session state is UP and not using echo function.
Session Host: Software
OurAddr: 203.0.113.1
Local Diag: 0, Demand mode: 0, Poll bit: 0
MinTxInt: 1000000, MinRxInt: 1000000, Multiplier: 3
Received MinRxInt: 1000000, Received Multiplier: 3
Rx Count: 4428, Rx Interval (ms) min/max/avg: 1/1676/880
Tx Count: 4435, Tx Interval (ms) min/max/avg: 1/1296/876
Uptime: 01:02:56
`;

test('a record missing its start line is no repeating line: no lists, gate 1 fails (#518 review 2)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(SESSIONS);
    assert.ok(!/joinmatches/.test(tpl), tpl);
    const r = await gc.checkCandidate(bridge, { samples: [{ name: 's1', text: SESSIONS }] }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    assert.ok(!r.gate1.passed, tpl);
    assert.ok(r.gate1.failures.some(f => f.rule === 'dropped-match'), JSON.stringify(r.gate1.failures));
}));

/** strings is every string value in a parse output, depth first. */
function strings(v, out = []) {
    if (Array.isArray(v)) v.forEach(x => strings(x, out));
    else if (v && typeof v === 'object') Object.values(v).forEach(x => strings(x, out));
    else if (typeof v === 'string') out.push(v);
    return out;
}
// A value that holds the next "label: value" pair (the review's detector).
const SWALLOWED = /\S\s{2,}[A-Za-z][\w /()-]{0,30}?\s?:\s*\S|\b[A-Za-z]+:\s+\d/;

// "label: value" lines whose value is followed, two spaces or more on, by
// more "label : value" pairs, or by a label glued to ":" after one space:
// a value never holds the next pair.
const PORTS = `voice-port pri
\tport : 0   lp :  0   sense : PRI         if-state : noShutdown
\tport : 1   lp :  1   sense : PRI         if-state : Shutdown
\tport : 2
Pool Total:  9196386 Used:  2367520 Free:  6828865
 io Pool Total:    629512 Used:    629429 Free:        83
`;

test('a label: value never swallows the next pair on its line (#518 review 2)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(PORTS);
    const r = await gc.checkCandidate(bridge, { samples: [{ name: 's1', text: PORTS }] }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    const bad = strings(r.samples[0].output).filter(v => SWALLOWED.test(v));
    assert.deepEqual(bad, [], `${tpl}`);
    assert.ok(/Used: \{\{ \w+ \| DIGIT/.test(tpl), tpl);
}));

// A legend after a label ("Type: S-Static   D-Dynamic"): its entries are
// no value of one field.
const ARP_LEGEND = [
    `  Type: S-Static   D-Dynamic   O-Openflow   R-Rule   M-Multiport
IP address      MAC address    VLAN     Interface    Aging Type
192.0.2.1       0001-0002-0003 10       GE1/0/1      18    D
192.0.2.2       0001-0002-0004 10       GE1/0/2      19    D
`,
    `  Type: S-Static   D-Dynamic   M-Multiport   I-Invalid
IP address      MAC address    VLAN     Interface    Aging Type
198.51.100.7    0001-0002-0009 20       GE1/0/7      N/A   S
`,
];

test('a legend after a label is no value (#518 review 2)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(ARP_LEGEND);
    const r = await gc.checkCandidate(bridge, { samples: ARP_LEGEND.map((text, i) => ({ name: `s${i}`, text })) }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    const bad = r.samples.flatMap(s => strings(s.output)).filter(v => /S-Static|D-Dynamic/.test(v));
    assert.deepEqual(bad, [], tpl);
}));

// Two sentences behind one lead word, of one length, in every sample: two
// lines, never one line of captured words.
const BGP_SUMMARY = [
    `BGP router identifier 192.0.2.1, local AS number 65001
BGP table version is 9, main routing table version 9
BGP activity 24/0 prefixes, 25/0 paths, scan interval 60 secs

Neighbor        V           AS MsgRcvd MsgSent   TblVer  InQ OutQ Up/Down  State/PfxRcd
192.0.2.2       4        65002     100     101        9    0    0 01:00:00        5
`,
    `BGP router identifier 198.51.100.1, local AS number 65010
BGP table version is 790, main routing table version 790
BGP activity 30/2 prefixes, 31/2 paths, scan interval 60 secs

Neighbor        V           AS MsgRcvd MsgSent   TblVer  InQ OutQ Up/Down  State/PfxRcd
198.51.100.2    4        65011     200     201      790    0    0 2d01h           7
`,
];

test('two sentences behind one lead word are two lines (#518 review 2)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(BGP_SUMMARY);
    assert.ok(/^BGP table version is \{\{ \w+/m.test(tpl), tpl);
    assert.ok(/^BGP activity \{\{ \w+/m.test(tpl), tpl);
    assert.ok(!/^BGP \{\{/m.test(tpl), tpl);
    const r = await check(bridge, BGP_SUMMARY, tpl);
    assert.ok(!/"(table|activity)"/.test(outJSON(r)), outJSON(r));
}));

// Header lines of two lengths that read alike: one template line.
test('two statement lines that read alike are one line (#518 review 2)', () => {
    // (Columns padded as a device pads them; trailing blanks kept.)
    const tpl = gc.heuristicTemplate([
        "server                                  source                                  stratum  version   last     receive\n198.51.100.147                           Loopback 1                              \n203.0.113.19                            Loopback 1                                 5       1      00:00:39   synced\n\nbroadcast client mode is not enabled\nSNTP Authentication is not enabled\n",
        "server               source               stratum    version    last     receive         learn-from       interface           vrf    failed-auth-pkts\n198.51.100.147        Loopback 1           -          -                    -                -              -               Default       0         \n198.51.100.19         Loopback 1           5          4         00:00:20   synced           -              -               Default       0         \n  \n broadcast client mode is not enabled\n SNTP Authentication is not enabled\n",
    ]);
    const lines = tpl.split('\n').filter(l => /\{\{/.test(l) && !/_start_/.test(l));
    assert.equal(new Set(lines).size, lines.length, tpl);
});

// A table's header over dashes, beside another table's shorter header
// with the same first words: a header, never a statement.
const SWITCHPORT = [
    "Port : gi1/0/1\nPort Mode: Access\nGvrp Status: disabled\nIngress Filtering: true\nAcceptable Frame Type: all\nIngress UnTagged VLAN ( NATIVE ): 1\nProtected: Disabled\n\nPort is member in:\n\nVlan               Name               Egress rule Port Membership Type\n---- -------------------------------- ----------- --------------------\n101              users101                Tagged           Static\n102              users102                Tagged           Static\n\n\nForbidden VLANS:\nVlan               Name\n---- --------------------------------\n\n\nClassification rules:\n\nProtocol based VLANs:\n  Group ID   Vlan ID\n------------ -------\n\n\nMac based VLANs:\n  Group ID   Vlan ID\n------------ -------\n\n\nSubnet based VLANs:\n  Group ID   Vlan ID\n------------ -------\n",
    "Added by: D-Default, S-Static, G-GVRP, R-Radius Assigned VLAN, T-Guest VLAN, V-Voice VLAN\nPort : gi1/0/1\nPort Mode: Trunk\nGvrp Status: disabled\nIngress Filtering: true\nAcceptable Frame Type: admitAll\nIngress UnTagged VLAN ( NATIVE ): 4094\nProtected: Disabled\n\nPort is member in:\n\nVlan               Name               Egress rule     Added by\n---- -------------------------------- ----------- ----------------\n130             apps_os                 Tagged           S\n4094               NULL                Untagged          S\n\n\nForbidden VLANS:\nVlan               Name\n---- --------------------------------\n\n\nClassification rules:\n\nProtocol based VLANs:\n  Group ID   Vlan ID\n------------ -------\n\n\nMac based VLANs:\n  Group ID   Vlan ID\n------------ -------\n",
];

test('a line over dashes is a header, not a statement (#518 review 2)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(SWITCHPORT);
    assert.ok(!/^Vlan Name[^\n]*\{\{ (?!_start_)/m.test(tpl), tpl);
    // Its rows are read under its columns (pinned by header position
    // since #875: "Port Membership Type" is filled under one word only).
    assert.ok(/\{\{ egress_rule[^}]*\}\} \{\{ port_membership_type[^}]*\}\}/.test(tpl), tpl);
    const r = await gc.checkCandidate(bridge, { samples: SWITCHPORT.map((text, i) => ({ name: `s${i}`, text })) }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    assert.ok(!r.samples.flatMap(s => strings(s.output)).some(v => /Egress|Membership/.test(v)), `${outJSON(r)}\n${tpl}`);
}));

// "from {{ a }} to {{ b }}": b is named from "to", never from "from".
test('a value is never named from a word before another value (#518 review 2)', () => {
    const tpl = gc.heuristicTemplate(`5 in use, 5 most used
NAT from any:192.0.2.9, 192.0.2.10/31, 192.0.2.12/30,
192.0.2.16/28, 192.0.2.32/29,
192.0.2.44/31 to any:0.0.0.0
flags idle 277:05:26 timeout 0:00:00
NAT from inside:192.0.2.150 to outside:203.0.113.252 flags s idle 0:01:37 timeout 0:00:00
`);
    assert.ok(/ to \{\{ to\b/.test(tpl), tpl);
    assert.ok(!/ to \{\{ from\b/.test(tpl), tpl);
});

// Dot leaders of one to three dots after a longer label, and a section's
// "Label:" line with nothing after it: labels, never values.
const LLDP_DETAIL = [
    `Local port1.0.1:
  Chassis ID ....................... 0001.0002.0003
  System Capabilities - Supported .. Bridge, Router
  Port & Protocol VLAN - Supported . Yes
  Inventory Management:
       Serial Number ............... A1
       Model Name .................. X1
`,
    `Local port1.0.2:
  Chassis ID ....................... 0001.0002.0004
  System Capabilities - Supported .. Bridge
  Port & Protocol VLAN - Supported . No
  Inventory Management:
       Serial Number ............... B2
       Model Name .................. Y2
`,
];

test('short dot leaders and a section label line are labels (#518 review 2)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(LLDP_DETAIL);
    assert.ok(/^ {2}Inventory Management:/m.test(tpl), tpl);
    const r = await check(bridge, LLDP_DETAIL, tpl);
    const bad = r.samples.flatMap(s => strings(s.output)).filter(v => /Supported|Management:|Capabilities|Protocol VLAN/.test(v));
    assert.deepEqual(bad, [], `${outJSON(r)}\n${tpl}`);
    ['Bridge, Router', 'Yes', 'No'].forEach(v => assert.ok(outJSON(r).includes(`"${v}"`), `${v}: ${outJSON(r)}\n${tpl}`));
}));

// A value after a second "label:" on a label line is named from that
// label, never from the line's first label.
test('a value after another label is named from that label (#518 review 2)', () => {
    const tpl = gc.heuristicTemplate(`Community name: alpha
storage-type: read-only active
Community name: beta
storage-type: nonvolatile active access-list: 33
Community name: gamma
storage-type: nonvolatile active
`);
    assert.ok(/access-list: \{\{ (?!storage_type )\w*access_list\b/.test(tpl), tpl);
});

// Labels with a digit in them, each followed after a gap by a second
// "label : value": the first value never runs into the second label.
const TOTALS = `Total IPv4 Rem Rts  : 12          Total IPv4 Rem Act Rts  : 10
Total IPv6 Rem Rts  : 4           Total IPv6 Rem Act Rts  : 3
Total FlowIpv4 Rem Rts  : 0           Total FlowIpv4 Rem Act Rts  : 0
`;

test('a label value never runs into a second label after a gap (#518 review 2)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(TOTALS);
    const r = await gc.checkCandidate(bridge, { samples: [{ name: 's1', text: TOTALS }] }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    assert.deepEqual(strings(r.samples[0].output).filter(v => SWALLOWED.test(v)), [], tpl);
}));

// A legend of "KEY indicates meaning" entries after a label is no value.
const NOTES_LEGEND = [
    `  Notes: IPoE indicates IPv4-IPoE,  * indicates transparent attribute of
  ONT   PORT  VLAN
  0     1     10
`,
    `  Notes: * indicates transparent attribute of the vlan
  ONT   PORT  VLAN
  1     2     20
`,
];

test('a legend of "KEY indicates" entries is no value (#518 review 2)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(NOTES_LEGEND);
    const r = await gc.checkCandidate(bridge, { samples: NOTES_LEGEND.map((text, i) => ({ name: `s${i}`, text })) }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    assert.ok(!r.gate1.passed || !r.samples.flatMap(s => strings(s.output)).some(v => /indicates/.test(v)), `${outJSON(r)}\n${tpl}`);
}));
