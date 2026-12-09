// Tests for label lines and sections that passed gate 1 with wrong values:
// an ACL rule's action word naming its values (#601 item 8), a dot-leader
// label holding a word with a digit read as a table row (#601 item 8), and
// a blank line inside a section ending the section (#687).
// Run from the repo root:
//   node --test editor/test/*.test.js
// The inputs are invented, with documentation IPs.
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

const list = samples => samples.map((s, i) => ({ name: `s${i + 1}`, text: s }));

/** run builds the template from samples and checks it with the real engine. */
async function run(bridge, samples) {
    const tpl = gc.heuristicTemplate(list(samples));
    const r = await gc.checkCandidate(bridge, { samples: list(samples) }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    return { tpl, r, outs: r.samples.map(s => s.output) };
}

/** passed asserts gate 1 passed. */
function passed(tpl, r) {
    assert.ok(r.gate1.passed, `${tpl}\n${r.gate1.failures.map(f => `${f.rule}: ${f.message}`).join('\n')}`);
}

/** vars is the variable names of a template, in order. */
const vars = tpl => [...tpl.matchAll(/\{\{ (\w+)/g)].map(m => m[1]).filter(n => n !== '_start_' && n !== 'ignore');

/** records is every object of an output that holds a scalar, with its path. */
function records(v, p = '', out = []) {
    if (Array.isArray(v)) v.forEach(x => records(x, p, out));
    else if (v && typeof v === 'object') {
        const sc = {};
        for (const [k, x] of Object.entries(v)) {
            if (x !== null && typeof x === 'object') records(x, `${p}/${k}`, out);
            else sc[k] = x;
        }
        if (Object.keys(sc).length) out.push({ path: p, rec: sc });
    }
    return out;
}

/** values is every scalar of an output, as strings. */
function values(v, out = []) {
    if (Array.isArray(v)) v.forEach(x => values(x, out));
    else if (v && typeof v === 'object') Object.values(v).forEach(x => values(x, out));
    else if (v !== null && v !== undefined) out.push(String(v));
    return out;
}

// ---------------------------------------------------------------- #601.8 ACL

const ACL_1 = `Standard IP access list 10
    10 permit 192.0.2.1 (16 matches)
    20 deny   198.51.100.0, wildcard bits 0.0.0.255 (4 matches)
    30 permit any
Extended IP access list 101
    10 permit tcp any host 192.0.2.5 eq 22 (120 matches)
    20 deny ip any any (7 matches)
`;
const ACL_2 = `Standard IP access list 20
    10 permit 203.0.113.9 (3 matches)
    20 deny   any (11 matches)
Extended IP access list 102
    10 permit udp any host 192.0.2.7 eq 53 (51 matches)
    20 permit tcp 198.51.100.0 0.0.0.255 any eq 443 (9 matches)
    30 deny ip any any
`;

const ACTION_NAME = /^(?:permit|deny|tcp|udp|ip|any)(?:_\d+)?$|^(?:permit|deny)_/;

test('an ACL rule\'s action and protocol name none of its values (#601 item 8)', withEngine(async (t, bridge) => {
    const { tpl, r, outs } = await run(bridge, [ACL_1, ACL_2]);
    passed(tpl, r);
    assert.deepEqual(vars(tpl).filter(n => ACTION_NAME.test(n)), [], tpl);
    // The rule's number before its action is its sequence number.
    assert.match(tpl, /\{\{ sequence(?:_\d+)? \| DIGIT \| to_int \}\} deny \{\{ \w+ \| IP \}\}, wildcard bits/, tpl);
    // Values stay where they were: the deny rule of list 10 is rule 20, its
    // address and wildcard.
    const l10 = records(outs[0]).find(x => x.rec.ip_access_list === 10);
    assert.ok(l10, JSON.stringify(outs[0]));
    const seqName = tpl.match(/\{\{ (sequence(?:_\d+)?) \| DIGIT \| to_int \}\} deny \{\{ (\w+) \| IP \}\}/);
    assert.equal(l10.rec[seqName[1]], 20, JSON.stringify(l10));
    assert.equal(l10.rec[seqName[2]], '198.51.100.0', JSON.stringify(l10));
    assert.equal(l10.rec.wildcard_bits, '0.0.0.255', JSON.stringify(l10));
}));

test('a rule\'s number after its action, before "any" or "host", is its sequence number (#601 item 8)', () => {
    const a = `  permit 10 any log
  deny 20 host 192.0.2.1
`;
    const b = `  permit 5 any log
  deny 15 host 198.51.100.7
`;
    const tpl = gc.heuristicTemplate(list([a, b]));
    assert.deepEqual(vars(tpl).filter(n => ACTION_NAME.test(n)), [], tpl);
    assert.match(tpl, /permit \{\{ sequence(?:_\d+)? \| DIGIT[^\n]*any log/, tpl);
    assert.match(tpl, /deny \{\{ sequence(?:_\d+)? \| DIGIT[^\n]*host \{\{ host \| IP \}\}/, tpl);
});

test('a prefix-list rule after "seq": its prefix is named for its kind, not from seq or its action (#601 item 8)', withEngine(async (t, bridge) => {
    const a = `ip prefix-list EDGE: 2 entries
   seq 5 deny 192.0.2.0/24
   seq 10 permit 198.51.100.0/24 le 32
`;
    const b = `ip prefix-list CORE: 2 entries
   seq 5 permit 203.0.113.0/24
   seq 15 deny 192.0.2.0/25 ge 26 le 30
`;
    const { tpl, outs } = await run(bridge, [a, b]);
    assert.deepEqual(vars(tpl).filter(n => ACTION_NAME.test(n)), [], tpl);
    // (Since #770 item 4 the list's name is a value, so both samples' rules
    // are one list of rule lines of other lengths: each is read whole as
    // "rule", "5 deny 192.0.2.0/24", never a prefix named from seq or the
    // action.)
    assert.deepEqual(vars(tpl).filter(n => /^seq_|edge|core/.test(n)), [], tpl);
    const rec = records(outs[0]).find(x => x.rec.seq === 5 || /^5 /.test(x.rec.rule || ''));
    assert.ok(rec && (rec.rec.prefix === '192.0.2.0/24' || rec.rec.rule === '5 deny 192.0.2.0/24'), JSON.stringify(outs[0]));
}));

test('an "access-list … extended permit" rule: no value named from its list type, action or lead (#601 item 8)', () => {
    const s = `access-list test; 4 elements; name hash: 0x1a2b3c4d
access-list test line 1 extended permit ah host 192.0.2.1 interface outside log informational interval 300 inactive (hitcnt=0) (inactive) 0x11aa22bb
access-list test line 2 extended deny tcp any any (hitcnt=12) 0x22bb33cc
access-list test line 3 extended deny udp any any (hitcnt=4) 0x33cc44dd
access-list test line 4 extended permit icmp any any time-exceeded log informational interval 300 (hitcnt=0) 0x44dd55ee
`;
    const tpl = gc.heuristicTemplate(list([s]));
    assert.deepEqual(vars(tpl).filter(n => /extended|permit|deny|^access_list(?:_\d+)?$/.test(n)), [], tpl);
    assert.match(tpl, /extended permit ah host \{\{ host \| IP \}\}/, tpl);
});

test('rules led by their action, of different lengths: the words after it are the rule, not "permit" or "deny" (#601 item 8)', withEngine(async (t, bridge) => {
    const s = `IPv6 access list EDGE
    permit tcp any any eq bgp sequence 10
    deny ipv6 any any log sequence 20
IPv6 access list CORE
    permit tcp host 2001:db8::1 any sequence 10
    permit udp any any eq 53 sequence 20
    deny ipv6 any any sequence 30
`;
    const { tpl, r, outs } = await run(bridge, [s]);
    passed(tpl, r);
    assert.deepEqual(vars(tpl).filter(n => ACTION_NAME.test(n)), [], tpl);
    assert.ok(values(outs[0]).includes('udp any any eq 53 sequence 20'), JSON.stringify(outs[0]));
}));

// Look-alike: "permit" as a real label word (no rule): the line keeps the
// name it had.
test('a label line with "permit" in a label still names its value (guard, #601 item 8)', () => {
    const a = `Policy summary
  Packets permitted: 120
  Packets denied: 4
  Default action: permit
`;
    const b = `Policy summary
  Packets permitted: 77
  Packets denied: 9
  Default action: deny
`;
    const tpl = gc.heuristicTemplate(list([a, b]));
    assert.ok(vars(tpl).includes('packets_permitted'), tpl);
    assert.ok(vars(tpl).includes('packets_denied'), tpl);
    assert.ok(vars(tpl).includes('default_action'), tpl);
});

// Look-alike: an action word that isn't the line's first word ("Default
// deny 7 sessions") is no rule: the line keeps its name.
test('an action word after a label word is no ACL rule (guard, #601 item 8)', withEngine(async (t, bridge) => {
    const a = `Filter FW-EDGE
  Rules: 12
  Default deny 7 sessions
`;
    const b = `Filter FW-CORE
  Rules: 30
  Default deny 2 sessions
`;
    const { tpl, r, outs } = await run(bridge, [a, b]);
    passed(tpl, r);
    assert.ok(vars(tpl).includes('default_deny_sessions'), tpl);
    assert.equal(records(outs[0]).find(x => 'default_deny_sessions' in x.rec).rec.default_deny_sessions, 7, JSON.stringify(outs[0]));
}));

// ------------------------------------------------------- #601.8 dot leaders

const NET_1 = `RF-Network Name............................. lab-net
Web Mode.................................... Enable
Secure Web Mode............................. Enable
State of 802.11b Network.................... Enabled
State of 802.11a Network.................... Disabled
Number of WLANs............................. 4
Mgmt Address................................ 192.0.2.10
`;
const NET_2 = `RF-Network Name............................. core-net
Web Mode.................................... Disable
Secure Web Mode............................. Enable
State of 802.11b Network.................... Disabled
State of 802.11a Network.................... Enabled
Number of WLANs............................. 12
Mgmt Address................................ 198.51.100.20
`;

test('a dot-leader label holding a word with a digit is a label, not a row (#601 item 8)', withEngine(async (t, bridge) => {
    const { tpl, r, outs } = await run(bridge, [NET_1, NET_2]);
    passed(tpl, r);
    // No value holds a dot leader.
    for (const o of outs) assert.ok(!values(o).some(v => /\.{4}/.test(v)), JSON.stringify(o));
    const info = records(outs[0]).find(x => 'state_of_802_11b_network' in x.rec);
    assert.ok(info, `${tpl}\n${JSON.stringify(outs[0])}`);
    assert.equal(info.rec.state_of_802_11b_network, 'Enabled');
    assert.equal(info.rec.state_of_802_11a_network, 'Disabled');
    const info2 = records(outs[1]).find(x => 'state_of_802_11b_network' in x.rec);
    assert.equal(info2.rec.state_of_802_11b_network, 'Disabled');
}));

test('one sample: the digit-bearing label line fails gate 1 rather than reading its leader as a value (#601 item 8)', withEngine(async (t, bridge) => {
    const { tpl, r, outs } = await run(bridge, [NET_1]);
    for (const o of outs) assert.ok(!values(o).some(v => /\.{4}/.test(v)), JSON.stringify(o));
    // Its labels are literal text seen once: gate 1 can't tell them from
    // values, so it fails (a missing field, never a wrong one).
    assert.ok(!r.gate1.passed || !/802/.test(tpl), tpl);
}));

// A dot-leader label with a word of digits alone ("Slot 1 Temp....",
// "DUMMY Test 1 ....") is a label too: read as a row, base passed gate 1
// with the leader in a value ("Temperature........"). Its digit word is
// literal text, so gate 1 fails: a missing field, never a wrong one.
test('a dot-leader label with a word of digits alone fails gate 1 rather than reading its leader as a value (#601 item 8)', withEngine(async (t, bridge) => {
    const a = `Slot 1 Temperature........ 41
Slot 2 Temperature........ 45
`;
    const b = `Slot 1 Temperature........ 38
Slot 2 Temperature........ 50
`;
    const { tpl, r, outs } = await run(bridge, [a, b]);
    for (const o of outs) assert.ok(!values(o).some(v => /\.{4}/.test(v)), JSON.stringify(o));
    assert.ok(!r.gate1.passed, tpl);
}));

// Look-alike: a first word with a digit ("Gi1/0/1 Status....") is a value
// leading the line, not a label word: the line is read as before.
test('a dot-leader line led by a word with a digit is no label (guard, #601 item 8)', () => {
    const s = `Gi1/0/1 Status........ up
Gi1/0/2 Status........ down
`;
    const tpl = gc.heuristicTemplate(list([s]));
    assert.ok(!/gi1_0_1_status|Gi1\/0\/1 Status/.test(tpl), tpl);
});

// ---------------------------------------------------------------- #687

const SLOTS = `Slot 1
  Status: ok
  Model: XR-100

  Temp: 41
  Fan: 3200
Slot 2
  Status: failed
  Model: XR-200

  Temp: 55
  Fan: 4100
`;

test('a blank line inside a section, the next line deeper, keeps it in the section (#687)', withEngine(async (t, bridge) => {
    const { tpl, r, outs } = await run(bridge, [SLOTS]);
    passed(tpl, r);
    const recs = records(outs[0]);
    const s1 = recs.find(x => x.rec.slot === 1);
    const s2 = recs.find(x => x.rec.slot === 2);
    assert.ok(s1 && s2, JSON.stringify(outs[0]));
    assert.equal(s1.rec.temp, 41, JSON.stringify(outs[0]));
    assert.equal(s1.rec.fan, 3200, JSON.stringify(outs[0]));
    assert.equal(s2.rec.temp, 55, JSON.stringify(outs[0]));
    assert.equal(s2.rec.fan, 4100, JSON.stringify(outs[0]));
}));

const FRAMED = `Slot 1
  Status: ok

  +------+-------+
  | Port | Speed |
  +------+-------+
  | 1    | 10G   |
  | 2    | 25G   |
  +------+-------+
Slot 2
  Status: failed

  +------+-------+
  | Port | Speed |
  +------+-------+
  | 1    | 40G   |
  +------+-------+
`;

test('a "|" table after a blank line in a section is the section\'s (#687)', withEngine(async (t, bridge) => {
    const { tpl, r, outs } = await run(bridge, [FRAMED]);
    passed(tpl, r);
    const out = outs[0];
    const slots = JSON.stringify(out);
    // Each slot holds its own ports: 10G and 25G under slot 1, 40G under 2.
    const top = Array.isArray(out) ? out[0] : out;
    const list2 = top.slot;
    assert.ok(Array.isArray(list2) && list2.length === 2, slots);
    const speeds = s => values(Object.values(s).filter(v => v && typeof v === 'object'));
    assert.deepEqual(speeds(list2[0]).filter(v => /G$/.test(v)), ['10G', '25G'], slots);
    assert.deepEqual(speeds(list2[1]).filter(v => /G$/.test(v)), ['40G'], slots);
}));

// Look-alike: sections at the line start, a blank line between them: the
// blank ends each one, as before.
test('a blank line before a line at the section\'s indent still ends it (guard, #687)', withEngine(async (t, bridge) => {
    const s = `Slot 1
  Status: ok
  Temp: 41

Slot 2
  Status: failed
  Temp: 55

Chassis totals
  Slots: 2
`;
    const { tpl, r, outs } = await run(bridge, [s]);
    passed(tpl, r);
    const recs = records(outs[0]);
    assert.equal(recs.find(x => x.rec.slot === 1).rec.temp, 41, JSON.stringify(outs[0]));
    assert.equal(recs.find(x => x.rec.slot === 2).rec.temp, 55, JSON.stringify(outs[0]));
    // The totals are no slot's.
    assert.ok(!recs.some(x => x.rec.slot !== undefined && x.rec.slots !== undefined), JSON.stringify(outs[0]));
}));

// Two levels, blank lines between the inner sections in every outer one:
// a blank line ends an inner section (the next one is at its indent) but
// not the outer one (the next line is deeper than the outer start, and so
// in every outer section).
test('two levels: a blank line ends the inner section only (#687)', withEngine(async (t, bridge) => {
    const s = `Module 1
  Port 1
    Speed: 10G
    State: up

  Port 2
    Speed: 25G
    State: down
Module 2
  Port 1
    Speed: 40G
    State: up

  Port 2
    Speed: 100G
    State: up
`;
    const { tpl, r, outs } = await run(bridge, [s]);
    passed(tpl, r);
    const top = Array.isArray(outs[0]) ? outs[0][0] : outs[0];
    const mods = Object.values(top).find(Array.isArray);
    assert.ok(mods && mods.length === 2, JSON.stringify(outs[0]));
    assert.deepEqual(values(mods[0]).filter(v => /G$/.test(v)), ['10G', '25G'], JSON.stringify(outs[0]));
    assert.deepEqual(values(mods[1]).filter(v => /G$/.test(v)), ['40G', '100G'], JSON.stringify(outs[0]));
}));

// Look-alike: the next section's start after a blank line, set deeper than
// the first start (a start like it): the blank line ends the first one.
test('a blank line before a start like the section\'s own ends it (guard, #687)', () => {
    const s = `Slot 1
  Status: ok

  Slot 2 Status: failed
`;
    const tpl = gc.heuristicTemplate(list([s]));
    // "Slot 2 …" is no line of slot 1's section.
    assert.ok(!/^Slot[^\n]*\n  Status:[^\n]*\n  Slot /m.test(tpl), tpl);
});

// A label line that heads lines under it in one section and stands alone
// in another ("Power Via MDI (PoE) .... [not advertised]") is one more
// start of that sub-section: read as a line of its own too, both matched
// it (a double match once the blank line no longer cut the section).
const NEIGHBORS = `Local port1.0.1:
  Chassis ID ................ 0000.5e00.5301
  System Name ............... edge-a
  Power Via MDI (PoE) ....... [not advertised]
  Link Aggregation .......... [not advertised]
  Maximum Frame Size ........ 1522
Local port1.0.2:
  Chassis ID ................ 0000.5e00.5302
  System Name ............... edge-b
  Power Via MDI (PoE) ....... Not Supported
       Port Class ........... PSE
       Power Class .......... 2
  Link Aggregation .......... Supported, Enabled
       Aggregated Port-ID ... 4
  Maximum Frame Size ........ 9216
Local port1.0.3:
  Chassis ID ................ 0000.5e00.5303
  System Name ............... edge-c
  Power Via MDI (PoE) ....... [not advertised]
  Link Aggregation .......... [not advertised]
  Maximum Frame Size ........ 1522
`;

test('a label line with lines under it in one section and none in another is one sub-section, its value whole (#687)', withEngine(async (t, bridge) => {
    const { tpl, r, outs } = await run(bridge, [NEIGHBORS]);
    passed(tpl, r);
    const vals = values(outs[0]);
    for (const v of ['[not advertised]', 'Not Supported', 'Supported, Enabled', 'PSE']) assert.ok(vals.includes(v), `${v}\n${tpl}\n${JSON.stringify(outs[0])}`);
    assert.ok(!vals.includes('[not') && !vals.includes('Not'), JSON.stringify(outs[0]));
    const port2 = records(outs[0]).find(x => x.rec.system_name === 'edge-b');
    assert.ok(port2, JSON.stringify(outs[0]));
}));

// ------------------------------------------------- review of #764: guards

// Look-alike (review A): a decoration-framed header after a blank line,
// set one space in ("********** UNIT-1 **********" over "Category:"
// blocks), is the next block's header, never a line of the section before.
test('a decoration-framed header after a blank line never joins the section before (guard, #687)', withEngine(async (t, bridge) => {
    const s = `********** UNIT-0 **********
Category: err-0
                     Drop count A          1
                     Drop count B         22

 ********** UNIT-1 **********
Category: err-1
                     Drop count A          5
                     Drop count B          7

 ********** UNIT-2 **********
Category: err-2
                     Drop count A          0
                     Drop count B          3
`;
    const { tpl, outs } = await run(bridge, [s]);
    for (const x of records(outs[0])) {
        const err = Object.values(x.rec).map(String).find(v => /^err-\d$/.test(v));
        const unit = Object.values(x.rec).map(String).find(v => /^UNIT-\d$/.test(v));
        if (err && unit) assert.equal(unit.slice(-1), err.slice(-1), `${tpl}\n${JSON.stringify(outs[0])}`);
    }
}));

// Look-alike (review B): footer lines after the last section, indented,
// past a blank line, are no lines of the last section.
const FOOTERS = [
    ['Total slots: 2', 'Failed slots: 1'],
    ['Legend: * = primary', 'Total: 2'],
    ['Note: values in C', 'Generated: by poller'],
];
for (const [a, b] of FOOTERS) {
    test(`footer lines past a blank line don't join the last section: "${a}" (guard, #687)`, withEngine(async (t, bridge) => {
        const s = `Slot 1
  Status: ok
  Temp: 41
Slot 2
  Status: failed
  Temp: 55

  ${a}
  ${b}
`;
        const { tpl, outs } = await run(bridge, [s]);
        const slot2 = records(outs[0]).find(x => x.rec.slot === 2);
        assert.ok(slot2, `${tpl}\n${JSON.stringify(outs[0])}`);
        assert.deepEqual(Object.keys(slot2.rec).sort(), ['slot', 'status', 'temp'], `${tpl}\n${JSON.stringify(outs[0])}`);
    }));
}

test('an indented summary block past a blank line doesn\'t join the last section (guard, #687)', withEngine(async (t, bridge) => {
    const s = `Slot 1
  Status: ok
  Temp: 41
Slot 2
  Status: failed
  Temp: 55

  Summary
    Status: degraded
    Temp: 48
`;
    const { tpl, outs } = await run(bridge, [s]);
    const slot2 = records(outs[0]).find(x => x.rec.slot === 2);
    assert.ok(slot2, `${tpl}\n${JSON.stringify(outs[0])}`);
    assert.deepEqual(Object.keys(slot2.rec).sort(), ['slot', 'status', 'temp'], `${tpl}\n${JSON.stringify(outs[0])}`);
}));

// Look-alike (review C): a section's label lines, a blank line, then a
// headed table of one row: base read the rows as a table, right; they stay
// a table, not literal text.
test('a headed one-row table after a blank line in each section is still read as a table (guard, #687)', withEngine(async (t, bridge) => {
    const s = `Legend: Mac Address: * = Duplicate Static

Port:  1/11
 Operation Mode   :                ENABLED,
 Violation        :               RESTRICT,

 MAC Address        VLAN   TYPE
-------------------+------+------------
 00:00:5e:00:53:0a    10   STATIC

Port:  1/12
 Operation Mode   :                ENABLED,
 Violation        :               RESTRICT,

 MAC Address        VLAN   TYPE
-------------------+------+------------
 00:00:5e:00:53:0b    20   STATIC
`;
    const { tpl, outs } = await run(bridge, [s]);
    assert.ok(!/00:00:5e:00:53:0a/.test(tpl), tpl);
    const vals = values(outs[0]);
    for (const v of ['00:00:5e:00:53:0a', '00:00:5e:00:53:0b', 'STATIC']) assert.ok(vals.includes(v), `${v}\n${tpl}\n${JSON.stringify(outs[0])}`);
    assert.ok(!vars(tpl).includes('static'), tpl);
}));

// Look-alike (review D): dot-leader rows whose last label word is a value
// that changes from line to line ("Neighbor 192.0.2.1 ........ Up"): base
// read them as rows, right, and passed; they stay rows.
const DOT_ROWS = [
    ['Neighbor 192.0.2.1 ........ Up', 'Neighbor 192.0.2.2 ........ Down', 'Neighbor 192.0.2.3 ........ Up'],
    ['Port Gi0/1.100 .... forwarding', 'Port Gi0/1.200 .... blocking', 'Port Gi0/2.300 .... forwarding'],
    ['Software v1.2.3 .... installed', 'Software v1.2.4 .... staged', 'Software v2.0.1 .... installed'],
    ['Rx Power 1 .... -2.1', 'Rx Power 2 .... -3.4', 'Rx Power 3 .... -1.7'],
];
for (const rows of DOT_ROWS) {
    test(`dot-leader rows whose last label word varies are rows, as before: "${rows[0]}" (guard, #601 item 8)`, withEngine(async (t, bridge) => {
        const s = rows.join('\n') + '\n';
        const { tpl, r, outs } = await run(bridge, [s]);
        passed(tpl, r);
        const vals = values(outs[0]);
        for (const row of rows) {
            const last = row.split(/\s+/).pop();
            const key = row.split(/\s+/)[row.split(/\s+/).length - 3];
            assert.ok(vals.includes(key), `${key}\n${tpl}\n${JSON.stringify(outs[0])}`);
            assert.ok(vals.includes(last) || vals.includes(Number(last).toString()), `${last}\n${tpl}\n${JSON.stringify(outs[0])}`);
        }
    }));
}

// Look-alike (review E): lower-case "permit"/"deny" leading label lines
// are labels: each keeps its own name.
test('"permit packets:" label lines keep their names, not "rule" (guard, #601 item 8)', () => {
    const a = `Filter stats
  permit packets: 4000
  permit bytes: 512000
  deny packets: 12
  deny bytes: 9100
`;
    const b = `Filter stats
  permit packets: 300 total
  permit bytes: 40000 total
  deny packets: 0 total
  deny bytes: 0 total
`;
    const tpl = gc.heuristicTemplate(list([a, b]));
    assert.ok(!vars(tpl).some(n => /^rule/.test(n)), tpl);
    for (const n of ['permit_packets', 'permit_bytes', 'deny_packets', 'deny_bytes']) assert.ok(vars(tpl).includes(n), `${n}\n${tpl}`);
});

// Look-alike (review F): "Evaluate", "Reflect", "Dynamic" leading a
// sentence are no ACL action: the line keeps its name.
test('a capitalised action-like word leading a sentence is no ACL rule (guard, #601 item 8)', () => {
    const a = `Evaluate interval 5 seconds
Reflect timeout 300 seconds
Dynamic limit 1000 entries
`;
    const b = `Evaluate interval 10 seconds
Reflect timeout 60 seconds
Dynamic limit 200 entries
`;
    const tpl = gc.heuristicTemplate(list([a, b]));
    const names = vars(tpl);
    assert.ok(names.some(n => /evaluate/.test(n)) && names.some(n => /reflect/.test(n)) && names.some(n => /dynamic/.test(n)), `${names}\n${tpl}`);
});

// Look-alike: one section with a blank line in it, no other section of its
// start to show the layout: base's reading stays (the blank line ends it:
// a footer and a section's own lines look alike here).
test('a lone section past a blank line keeps base\'s reading (guard, #687)', () => {
    const s = `Slot 1
  Status: ok

  Temp: 41
`;
    const tpl = gc.heuristicTemplate(list([s]));
    const slot = tpl.slice(tpl.indexOf('<group name="slot'), tpl.indexOf('</group>', tpl.indexOf('<group name="slot')));
    assert.ok(slot && !/Temp/.test(slot), tpl);
});

test('a captured protocol after the action: still an ACL rule (#601 item 8)', () => {
    const a = `ip access-list extended EDGE
 deny tcp any any
 permit udp host 192.0.2.1 any
`;
    const b = `ip access-list extended CORE
 deny udp any any
 permit tcp host 192.0.2.9 any
`;
    const tpl = gc.heuristicTemplate(list([a, b]));
    assert.deepEqual(vars(tpl).filter(n => /^(?:permit|deny)/.test(n)), [], tpl);
});

// ------------------------------------------- review 2 of #764: guards

// Look-alike (review 2, 1): one section in each sample, a footer after a
// blank line: two samples are no evidence the section goes on (it would
// take the footer into the last section of a sample with two).
test('a footer after a lone section in each sample doesn\'t join it (guard, #687)', withEngine(async (t, bridge) => {
    const a = `Module 1
  Status: ok
  Temp: 41

  Total 3 alarms
`;
    const b = `Module 4
  Status: failed
  Temp: 58

  Total 1 alarms
`;
    const tpl = gc.heuristicTemplate(list([a, b]));
    const mod = tpl.slice(tpl.indexOf('<group name="module'), tpl.indexOf('</group>', tpl.indexOf('<group name="module')));
    assert.ok(mod && !/Total/.test(mod), tpl);
    const c = `Module 1
  Status: ok
  Temp: 41
Module 2
  Status: failed
  Temp: 55

  Total 2 alarms
`;
    const r = await gc.checkCandidate(bridge, { samples: list([c]) }, tpl, { generator: 'heuristic' });
    const m2 = records(r.samples[0].output).find(x => x.rec.module === 2);
    assert.ok(!m2 || !Object.keys(m2.rec).some(k => /total/.test(k)), JSON.stringify(r.samples[0].output));
}));

// Look-alike (review 2, 2): a number after an action word that is a
// counter, not a rule's sequence number, keeps base's name.
test('counter lines after an action word are no rules: "Permit 4000 Deny 12" (guard, #601 item 8)', () => {
    for (const [a, b] of [[`Permit 4000 Deny 12\n`, `Permit 300 Deny 0\n`], [`permit 4000 hits, deny 12 hits\n`, `permit 300 hits, deny 0 hits\n`]]) {
        const tpl = gc.heuristicTemplate(list([a, b]));
        assert.ok(!vars(tpl).some(n => /^sequence|^rule/.test(n)), tpl);
        assert.ok(vars(tpl).some(n => /permit/.test(n)), tpl);
    }
});

// Look-alike (review 2, 3): dot-leader rows whose varying digit word is in
// the middle of the label, or whose digit word is an address: base read
// them as rows, right, and passed.
const MID_ROWS = [
    ['Port 1 Status ........ up', 'Port 2 Status ........ down', 'Port 3 Status ........ up'],
    ['Fan Tray 1 Status .... ok', 'Fan Tray 2 Status .... failed', 'Fan Tray 3 Status .... ok'],
];
for (const rows of MID_ROWS) {
    test(`dot-leader rows with a varying number inside the label are rows, as before: "${rows[0]}" (guard, #601 item 8)`, withEngine(async (t, bridge) => {
        const { tpl, r, outs } = await run(bridge, [rows.join('\n') + '\n']);
        passed(tpl, r);
        const vals = values(outs[0]);
        for (const row of rows) assert.ok(vals.includes(row.split(/\s+/).pop()), `${row}\n${tpl}\n${JSON.stringify(outs[0])}`);
        assert.ok(!vars(tpl).some(n => /_1_status/.test(n)), tpl);
    }));
}

test('a lone dot-leader line whose label holds an address is no label (guard, #601 item 8)', () => {
    for (const s of [['Neighbor 192.0.2.1 ........ Up\n'], ['Neighbor 192.0.2.1 ........ Up\n', 'Neighbor 192.0.2.1 ........ Up\n']]) {
        const tpl = gc.heuristicTemplate(list(s));
        assert.ok(!/neighbor_192/.test(tpl), tpl);
    }
});
