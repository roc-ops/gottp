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
    // The values before the first "," are one phrase, named for what
    // every first word ends in (review of #518).
    ['Auto-duplex, Auto-speed', 'unknown', 'Half-duplex, 10Mb/s', 'unsupported'].forEach(v => assert.ok(out.includes(`"${v}"`), `${v} not captured: ${out}\n${tpl}`));
    assert.ok(/^ {2}\{\{ duplex \| ORPHRASE \}\}, media type is/m.test(tpl), tpl);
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
    assert.ok(/^\{\{ ip_access_list \}\} IP access list \{\{ \w+ \}\}$/m.test(tpl), tpl);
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
