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
    // One capture carries both words.
    assert.match(tpl, /\{\{ \w+ \| [^}]*exclude\("[A-Za-z]+"\) \| exclude\("[A-Za-z]+"\)[^}]*\}\}/, tpl);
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
