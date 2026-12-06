// Tests for the Generate heuristic's reading of indentation (#515):
// indentation that only pads a label right-aligned on its colon is not
// nesting, while a child line set under a parent line still nests.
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

/** vars is the variable names of a template, in order. */
const vars = tpl => [...tpl.matchAll(/\{\{ (\w+)/g)].map(m => m[1]).filter(n => n !== '_start_' && n !== 'ignore');
/** groupNames is the data groups' names, without "*". */
const groupNames = tpl => [...tpl.matchAll(/<group name="([^"*]+)\*?">/g)].map(m => m[1]);
/** nested: a group opens inside another one. */
const nested = tpl => {
    let depth = 0;
    for (const l of tpl.split('\n')) {
        if (/^<group/.test(l)) {
            if (depth > 0) return true;
            depth++;
        } else if (/^<\/group>/.test(l)) depth--;
    }
    return false;
};

/** check runs gate 1 and the parse with the real engine. */
async function check(bridge, samples, tpl) {
    const list = (Array.isArray(samples) ? samples : [samples]).map((s, i) => (typeof s === 'string' ? { name: `s${i + 1}`, text: s } : s));
    const r = await gc.checkCandidate(bridge, { samples: list }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${r.gate1.failures.map(f => `${f.rule}: ${f.message} @ ${f.template_text || ''} ${JSON.stringify(f.lines || [])}`).join('\n')}`);
    return r;
}

/** values is every scalar of an output, as strings. */
function values(v, out = []) {
    if (Array.isArray(v)) v.forEach(x => values(x, out));
    else if (v && typeof v === 'object') Object.values(v).forEach(x => values(x, out));
    else if (v !== null && v !== undefined) out.push(String(v));
    return out;
}

// Two label lines right-aligned on two colon columns: a two-column block,
// not a section over its second line.
const POOLS = `Main Pool Total:  919638648 Used:  236752096 Free:  682886552
 Aux Pool Total:    6295128 Used:    6294296 Free:        832

 PID  Holding  Process
   1   178205  Init
   2    27061  Watcher
`;

test('two labels right-aligned on two colon columns are one level, not a section (#515)', () => {
    // (The value, single words and double spaces, is typed apart from
    // this: not a nesting matter.)
    const tpl = gc.heuristicTemplate(POOLS);
    assert.ok(!nested(tpl), tpl);
    assert.ok(!groupNames(tpl).some(g => /^main_pool_total/.test(g)), tpl);
    assert.match(tpl, /<group name="info">\nMain Pool Total: [^\n]*\n Aux Pool Total: [^\n]*\n<\/group>/, tpl);
});

// A label right-aligned on the colon of the line above it, its value in
// the column every other value of the block starts in.
const SWITCHPORT = `Information of Eth 1/1
 Broadcast Threshold:    Enabled, 64 Kbits/second
 LACP Status:            Disabled
 Ingress Rate Limit:     Disabled, 1000 Kbits per second
  Egress Rate Limit:     Disabled, 1000 Kbits per second
 VLAN Membership Mode:   Trunk
 Native VLAN:            226

Information of Eth 1/2
 Broadcast Threshold:    Disabled
 LACP Status:            Enabled
 Ingress Rate Limit:     Disabled, 2000 Kbits per second
  Egress Rate Limit:     Disabled, 3000 Kbits per second
 VLAN Membership Mode:   Access
 Native VLAN:            1
`;

test('a label padded to the colon above it, its value in the block\'s value column, is no section (#515)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(SWITCHPORT);
    assert.ok(!groupNames(tpl).some(g => /^ingress_rate_limit/.test(g)), tpl);
    assert.ok(!/Ingress Rate Limit:[^\n]*\n<group/.test(tpl), tpl);
    const r = await check(bridge, SWITCHPORT, tpl);
    const vals = values(r.samples[0].output);
    ['1000', '2000', '3000', '226'].forEach(v => assert.ok(vals.includes(v), `${v} in ${JSON.stringify(r.samples[0].output)}`));
}));

// Two columns of right-aligned labels: the right column runs on below
// the left one, its labels right-aligned on the right column's colon.
const TWO_COLUMNS = `  IP Mgmt - Pkts Rx : 39,808,402     Packet - Total : 6750
            Pkts Tx : 4,524,902      Buffers  Free  : 5086
                                             Lowest : 3416
                                             Missed : 0
`;

test('labels right-aligned on a right-hand colon column are one block, not nested groups (#515)', () => {
    const tpl = gc.heuristicTemplate(TWO_COLUMNS);
    assert.ok(!nested(tpl), tpl);
    ['lowest', 'missed'].forEach(n => assert.ok(vars(tpl).some(v => v === n || v.endsWith('_' + n)), `${n} in\n${tpl}`));
});

// ------------------------------------------------------ real hierarchy

test('a child line whose colon lines up with its parent\'s by chance, once per parent, stays nested (#515)', withEngine(async (t, bridge) => {
    const text = `Interface: Gi1
  Address: 192.0.2.1
Interface: Gi2
  Address: 192.0.2.2
`;
    const tpl = gc.heuristicTemplate(text);
    assert.match(tpl, /<group name="interface\*">\nInterface:/, tpl);
    const r = await check(bridge, text, tpl);
    assert.match(JSON.stringify(r.samples[0].output), /"interface":"Gi1"[^}]*"address":"192\.0\.2\.1"|"address":"192\.0\.2\.1"[^}]*"interface":"Gi1"/, JSON.stringify(r.samples[0].output));
}));

test('an indented child section under a label line still nests, with its own children (#515)', withEngine(async (t, bridge) => {
    const text = `Neighbor: 192.0.2.1
  State: up
  Timers:
    Hold time: 90
    Keepalive: 30
Neighbor: 192.0.2.2
  State: down
  Timers:
    Hold time: 180
    Keepalive: 60
`;
    const tpl = gc.heuristicTemplate(text);
    assert.match(tpl, /<group name="neighbor\*">/, tpl);
    const r = await check(bridge, text, tpl);
    const out = JSON.stringify(r.samples[0].output);
    // Each neighbor holds its own timers.
    const recs = r.samples[0].output[0].neighbor;
    assert.equal(recs.length, 2, out);
    assert.match(JSON.stringify(recs[0]), /90/, out);
    assert.doesNotMatch(JSON.stringify(recs[0]), /180/, out);
    assert.match(JSON.stringify(recs[1]), /180/, out);
}));

test('aligned labels under a heading line with no value stay under it (#515)', () => {
    const text = `MAC address information:
    Operational address: 0000.5e00.5301
    Burnt-in address: 0000.5e00.5302
Autonegotiation enabled:
    Speed: 100G
    Duplex: full
`;
    const tpl = gc.heuristicTemplate(text);
    // Each heading starts the group holding its own lines.
    assert.match(tpl, /<group name="mac[^"]*">\nMAC [^\n]*\n {4}Operational address:[^\n]*\n {4}Burnt-in address:[^\n]*\n<\/group>/, tpl);
    assert.match(tpl, /<group name="autonegotiation[^"]*">\nAutonegotiation [^\n]*\n {4}Speed:[^\n]*\n {4}Duplex:[^\n]*\n<\/group>/, tpl);
});

test('child lines repeated under each parent line stay a list nested in the parent (#515)', withEngine(async (t, bridge) => {
    const text = `VRF: red
  Peer: 192.0.2.1
    State: up
  Peer: 192.0.2.2
    State: down
VRF: blue
  Peer: 192.0.2.9
    State: idle
`;
    const tpl = gc.heuristicTemplate(text);
    assert.ok(nested(tpl), tpl);
    const r = await check(bridge, text, tpl);
    const out = r.samples[0].output[0];
    const vrfs = out[groupNames(tpl)[0]];
    assert.equal(vrfs.length, 2, JSON.stringify(out));
    assert.match(JSON.stringify(vrfs[0]), /192\.0\.2\.2.*down|down.*192\.0\.2\.2/, JSON.stringify(out));
    assert.doesNotMatch(JSON.stringify(vrfs[0]), /192\.0\.2\.9/, JSON.stringify(out));
    assert.match(JSON.stringify(vrfs[1]), /idle/, JSON.stringify(out));
}));
