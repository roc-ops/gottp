// Tests for the Generate heuristic's last check of its own lines (#521):
// every data line and void line is simulated against every sample line,
// and a line that matches another group's sample line is narrowed, given
// an exclude() (chained on one capture, #590), or left out when another
// line reads its lines; a line with no anchor at all is typed from its
// values.
// Run from the repo root:
//   node --test editor/test/*.test.js
// The samples are invented, with documentation-range MAC addresses.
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

/** run checks the heuristic's template with the real engine. */
async function run(bridge, texts) {
    const samples = texts.map((text, i) => ({ name: `s${i + 1}`, text }));
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    const rules = new Set(r.gate1.failures.map(f => f.rule));
    const why = `${tpl}\n${r.gate1.failures.map(f => `${f.rule}: ${f.template_text || ''} ${JSON.stringify(f.lines || [])}`).join('\n')}`;
    return { tpl, r, rules, why, outputs: r.samples.map(s => s.output) };
}

/** leaves is every value of an output, as "path=value". */
function leaves(v, p = '', out = []) {
    if (Array.isArray(v)) v.forEach(x => leaves(x, p, out));
    else if (v && typeof v === 'object') Object.entries(v).forEach(([k, x]) => leaves(x, `${p}/${k}`, out));
    else out.push(`${p}=${v}`);
    return out;
}

const RESTART = `Restart Cause 1:
-------------------
The chassis restarted because of a fan fault

Restart Time:
------------
Restart happened on Sun Mar 10 09:15:22 2024 UTC.

Suggested Fix:
-------------------
Replace the fan tray soon.

Debug Details:
----------------------
Nothing to report.
`;

test('a capture drops two ignored lines with chained exclude()s, and no line is read twice (#590, #521)', withEngine(async (t, bridge) => {
    const { tpl, rules, why, outputs } = await run(bridge, [RESTART]);
    assert.ok(!rules.has('double-match'), why);
    assert.equal(rules.size, 0, why);
    // One capture carries both words: as whole words, a <vars> regex of
    // its words but those two (#688).
    assert.match(tpl, /\{\{ \w+ \| re\("NOT_[A-Z]+_OR_[A-Z]+"\)[^}]*\}\}/, tpl);
    assert.match(tpl, /<vars>\nNOT_[A-Z]+_OR_[A-Z]+ = "[^\n]+"\n<\/vars>/, tpl);
    // The sentence the line was made from is read once, and no ignored
    // line ("Suggested Fix:", "Debug Details:") becomes a record.
    const vals = leaves(outputs[0]);
    assert.ok(vals.some(v => v.endsWith('=happened on Sun Mar 10 09:15:22 2024 UTC.')), vals.join('\n'));
    assert.ok(!vals.some(v => /=(Fix:|Details:|Cause 1:|to report\.)$/.test(v)), vals.join('\n'));
}));

const VERSION_A = `x

Unit: 1

System Description............................. NetBox 24 300W, 2.1.4, Linux 4.9.1-0a1b2c3d, 0.0.0.0000000
Machine Type................................... NetBox 24 300W
Machine Model.................................. NB-24-300W
Serial Number.................................. 0A1B2C3D4E5F
Part Number.................................... 21-04411
Burned In MAC Address.......................... 00:00:5E:00:53:01
Software Version............................... 2.1.4
Hardware Revision.............................. 31
`;
const VERSION_B = `x

Unit: 1

System Description............................. NetBox 48-Port 500W, 2.0.9.1234567, Linux 4.9.1-9f8e7d6c, 0.0.0.0000000
Machine Type................................... NetBox 48-Port 500W
Machine Model.................................. NB-48-500W
Serial Number.................................. 9F8E7D6C5B4A
Burned In MAC Address.......................... 00:00:5E:00:53:02
Software Version............................... 2.0.9.1234567
`;

test('a digit-bearing capture is narrowed off another group\'s number line: "Hardware Revision … 31" stays its own (#521)', withEngine(async (t, bridge) => {
    const { tpl, rules, why, outputs } = await run(bridge, [VERSION_A, VERSION_B]);
    assert.equal(rules.size, 0, why);
    const vals = leaves(outputs[0]);
    assert.ok(vals.includes('/info/hardware_revision=31'), vals.join('\n'));
    // Read once: no row of the generic line reads it as well.
    assert.equal(vals.filter(v => v.endsWith('=31')).length, 1, vals.join('\n'));
    assert.ok(!vals.some(v => v.endsWith('=Hardware')), tpl);
}));

const VLANS_A = ` Counters - VLAN Table

  Largest VLAN count : 8
  Primary VLAN : BASE_VLAN

  802.1Q VLAN ID Name         Status       Voice
  -------------- ------------ ------------ -----
  1              BASE_VLAN    Port-based   No
  140            PhoneVlan    Port-based   Yes
`;
const VLANS_B = ` Counters - VLAN Table

  Largest VLAN count : 256
  Primary VLAN : BASE_VLAN

  VLAN ID Name                             Status       Voice
  ------- -------------------------------- ------------ -----
  1       BASE_VLAN                        Port-based   No
  12      lab                              Port-based   No
  31      office                           Port-based   No
  3000    edge                             Port-based   No
`;

test('a second copy of one table under another group is left out: each row is one record (#521)', withEngine(async (t, bridge) => {
    const { tpl, rules, why, outputs } = await run(bridge, [VLANS_A, VLANS_B]);
    assert.equal(rules.size, 0, why);
    // One group reads every row, with the header's names.
    const rows = outputs.map(o => Object.entries(o[0] || o).filter(([k]) => k !== 'info'));
    rows.forEach(r => assert.equal(r.length, 1, tpl));
    assert.deepEqual(outputs.map(o => leaves(o).filter(v => /\/vlan_id=/.test(v)).length), [2, 4], tpl);
    assert.ok(!/\{\{ col\d/.test(tpl), tpl);
}));

const SERVICES = `  ---------------------------------------------------------------------------
  Service name                                      Port           State
  ---------------------------------------------------------------------------
  rlogin                                            513            disable
  sshd2                                             22             enable
  snmp-v3                                           161            enable
  tftp-client                                       ----           ----
  ntp4                                              123            disable
  ---------------------------------------------------------------------------
`;

test('a line no literal word anchors and no capture types takes the class of its values\' characters (#521)', withEngine(async (t, bridge) => {
    const { tpl, rules, why, outputs } = await run(bridge, [SERVICES]);
    assert.equal(rules.size, 0, why);
    const row = tpl.split('\n').find(l => /\{\{ service_name/.test(l));
    assert.ok(row, tpl);
    // Every capture of the row is typed: "23" and "----" are [\d-]+.
    assert.equal((row.match(/\{\{/g) || []).length, (row.match(/re\("/g) || []).length, row);
    assert.match(row, /port \| re\("\[\\\\d-\]\+"\)/, row);
    const vals = leaves(outputs[0]);
    ['service_name=tftp-client', 'port=----', 'port=513', 'state=disable'].forEach(v => assert.ok(vals.some(x => x.endsWith(v)), `${v}\n${vals.join('\n')}`));
}));

test('charShape: the class of the characters, metacharacters escaped; none for any letters and digits (#521)', () => {
    const { charShape } = gc._internal;
    assert.equal(charShape(['23', '----']), '[\\d-]+');
    assert.equal(charShape(['ssh', 'ftp-client']), '[a-z-]+');
    assert.equal(charShape(['[a]', 'b^']), '[a-z\\[\\]\\^]+');
    assert.equal(charShape(['ab1', 'CD2']), null);
    assert.equal(charShape(['a|b']), null);
    for (const re of [charShape(['23', '----']), charShape(['[a]', 'b^'])]) assert.ok(new RegExp(`^${re}$`).test('-') || new RegExp(`^${re}$`).test('a'));
});

// Review round 1 of #592: an exclude() word must not be a value.

const STATES_A = `Vlan20 - Group 7
  State is Leader
  Virtual IP address is 192.0.2.1
  Advertisement interval is 3.000 sec
  Preemption enabled
  Priority is 100
  Leader Router is 192.0.2.2 (local), priority is 100

Vlan30 - Group 8
  State is Standby
  Virtual IP address is 198.51.100.1
  Advertisement interval is 3.000 sec
  Preemption enabled
  Priority is 90
  Leader Router is 198.51.100.3, priority is 120
`;
const STATES_B = `Port0/1 - Group 3 - Address-Family IPv4
  State is LEADER
  State duration 12 mins 4.500 secs
  Virtual IP address is 203.0.113.1
  Advertisement interval is 1000 msec
  Preemption enabled
  Priority is 110

Port0/2 - Group 4 - Address-Family IPv4
  State is STANDBY
  State duration 3 mins 1.250 secs
  Virtual IP address is 203.0.113.9
  Advertisement interval is 1000 msec
  Preemption enabled
  Priority is 100
`;

test('no exclude() is chained on a labelled value: "State is LEADER" and "State is STANDBY" are states, not headers (#592 review)', () => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: STATES_A }, { name: 's2', text: STATES_B }]);
    const line = tpl.split('\n').find(l => /^\s*State is \{\{/.test(l));
    assert.ok(line, tpl);
    // The engine's exclude() drops any value holding the word: a chain
    // of state words would drop the states of every other sample.
    assert.ok(!/exclude\("[^"]*"\) \| exclude\(/.test(line), line);
    assert.ok(!/exclude\("STANDBY"\)/.test(line), line);
});

const AGENTS_A = `Remote Agents on Local Port 2/1:

    Chassis 00:00:5e:00:53:01, Port 7:
      Remote ID                   = 4,
      System Name                 = edge-a,
      Remote port MAC/PHY AutoNeg = Supported Enabled Capability 0x6c01,
      Mau Type                    = 100BaseTXFD - Two-pair Category 3 UTP half duplex mode

Remote Agents on Local Port 2/2:

    Chassis 00:00:5e:00:53:02, Port 8:
      Remote ID                   = 5,
      System Name                 = edge-b,
      Remote port MAC/PHY AutoNeg = Supported Enabled Capability 0x6c02,
      Mau Type                    = 100BaseTXFD - Two-pair Category 3 UTP half duplex mode

Remote Agents on Local Port 2/3:

    Chassis 00:00:5e:00:53:04, Port Gi0/0/9:
      Remote ID                   = 6,
      System Name                 = core-d
Lumen Switching Platform Software
Copyright (C) 2020-2024 EXAMPLE NETWORKS Co., Ltd.,
      Remote port MAC/PHY AutoNeg = Supported Enabled Capability 0x6c03,
      Mau Type                    = 100BaseTXFD - Two-pair Category 3 UTP half duplex mode
`;
const AGENTS_B = `Remote Agents on Local Port 3/1:

    Chassis 00:00:5e:00:53:03, Port 9:
      Remote ID                   = 6,
      System Name                 = core-c,
      Remote port default vlan    = 12

Lumen Switching Platform Software
Copyright (C) 2020-2024 EXAMPLE NETWORKS Co., Ltd.
      Remote port default vlan    = 40,
      Remote port MAC/PHY AutoNeg = Not supported
`;

test('of two copies of a line, the general one is kept: "Mau Type = {{ mau_type | ORPHRASE }}", not the copy with the sample\'s words as literals (#592 review)', () => {
    const tpl = gc.heuristicTemplate([{ name: 's1', text: AGENTS_A }, { name: 's2', text: AGENTS_B }]);
    const mau = tpl.split('\n').filter(l => /^\s*Mau Type = /.test(l));
    assert.equal(mau.length, 1, tpl);
    // No word of one value is template text: a new sample's "1000BaseT"
    // line must still be read.
    assert.ok(!/Two-pair|duplex/.test(mau[0]), mau[0]);
    assert.match(mau[0], /\{\{ mau_type \| ORPHRASE \}\}$/, mau[0]);
});

test('narrowLine: a word count is the widest range that drops the other lines, not the count of these values\' words (#592 review)', () => {
    const { narrowLine } = gc._internal;
    const line = () => ({ indent: '  ', parts: [{ lit: 'Helper' }, { name: 'helper', type: 'phrase' }], src: [] });
    // Its own value has 4 words; the other group's lines have 1 and 6.
    let tl = line();
    assert.equal(narrowLine(tl, [['address is not set']], [['addresses'], ['addresses are 192.0.2.1 and 192.0.2.2 too']]), true);
    assert.deepEqual(tl.parts[1].words, [2, 5], JSON.stringify(tl.parts[1]));
    // Only a shorter line clashes: open above.
    tl = line();
    assert.equal(narrowLine(tl, [['address is not set']], [['addresses']]), true);
    assert.deepEqual(tl.parts[1].words, [2, Infinity], JSON.stringify(tl.parts[1]));
});

test('narrowLine: a line no literal word anchors is not fitted on both a shape and a word count (#592 review)', () => {
    const { narrowLine } = gc._internal;
    const tl = { indent: '  ', parts: [{ name: 'kind', type: 'word' }, { name: 'rest', type: 'cell' }], src: [] };
    // The shape [A-Z][a-z]+ alone keeps "Peer" off "ABC", and a count of
    // two words alone keeps it off the others; only both drop all three.
    const own = [['Peer', 'group member']];
    const rest = [['ABC', 'group member'], ['Peer', 'one'], ['Xyz', 'a b c']];
    assert.equal(narrowLine(tl, own, rest), false, JSON.stringify(tl.parts));
    assert.equal(tl.parts[0].type, 'word');
    assert.equal(tl.parts[1].type, 'cell');
    assert.equal(tl.parts[1].words, undefined);
});

test('no exclude() of a labelled value: "access-group EDGE_acl …" is a row, its name no header word (#592 review)', () => {
    const text = 'access-group EDGE_acl in interface edge\naccess-group lab1_acl in interface lab1\naccess-group lab2_acl in interface lab2\naccess-group lab3 in interface lab3\naccess-group WAN_acl in interface wan\n';
    const tpl = gc.heuristicTemplate([{ name: 's1', text }]);
    // The engine's exclude() drops any value holding the word: a new
    // sample's "EDGE_acl_v2" row would be dropped.
    assert.ok(!/exclude\("EDGE_acl"\)/.test(tpl), tpl);
});
