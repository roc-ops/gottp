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
    ['Auto-duplex', 'Auto-speed', 'unknown', 'Half-duplex', 'unsupported'].forEach(v => assert.ok(out.includes(`"${v}"`), `${v} not captured: ${out}\n${tpl}`));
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
