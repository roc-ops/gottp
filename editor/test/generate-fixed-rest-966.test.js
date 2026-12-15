// Tests for the fixed-width leftovers of #966 and #923: a rule whose dash
// runs meet at "+" gives a header its columns (#923 item 1); a second
// header line that lines up with the rows' columns only where the first
// does too is part of the header, not a row (#923 item 6); and a row with
// empty cells that a group of one record reads, joined with lines that
// are no part of it, is in doubt (#966), with or without tabs. Run from
// the repo root:
//   node --test editor/test/*.test.js
// The inputs are invented (documentation IPs, made-up names).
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

const lines = (...ls) => ls.join('\n') + '\n';
const named = texts => texts.map((text, i) => ({ name: `s${i + 1}`, text }));

/** check generates a template from samples and runs gate 1 on them. */
async function check(bridge, samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { tpl, r, fail: JSON.stringify(r.gate1.failures) + '\n' + tpl };
}

/** records is every record of a parse result's list groups, in order. */
function records(data) {
    const out = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if (Object.values(x).every(v => v === null || typeof v !== 'object')) out.push(x);
            else Object.values(x).forEach(walk);
        }
    };
    walk(data);
    return out;
}

/** parse runs template tpl over text and returns its records. */
async function parse(bridge, tpl, text) {
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    return records(p.data);
}

// --- #923 item 1: a rule of dash runs joined by "+" ---

const MODULES = lines(
    'Chassis Type: C9410R',
    '',
    'Mod Ports Card Type                              Model          Serial No.',
    '---+-----+--------------------------------------+--------------+--------------',
    '  1   48  48-Port UPOE 10/100/1000 (RJ-45)       C9400-LC-48U   JAE00AAAAA1',
    '  2   48  48-Port UPOE 10/100/1000 (RJ-45)       C9400-LC-48U   JAE00AAAAA2',
    '  3   24  24-Port 10 Gigabit Ethernet (SFP+)     C9400-LC-24XS  JAE00AAAAA3',
    '  5   11  Supervisor 1 XL Module                 C9400-SUP-1XL  JAE00AAAAA4',
    '  7   48  48-Port UPOE w/ 24p mGig 24p RJ-45     C9400-LC-48UX  JAE00AAAAA5',
    ''
);

test('#923.1 show module: the "+" rule gives Card Type, Model and Serial No. their columns, read right', withEngine(async (t, bridge) => {
    const samples = named([MODULES]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    assert.match(tpl, /\{\{ card_type /, fail);
    const recs = (await parse(bridge, tpl, MODULES)).filter(x => x.mod !== undefined);
    assert.deepEqual(recs.map(x => [x.mod, x.ports, x.card_type, x.model, x.serial_no]), [
        [1, 48, '48-Port UPOE 10/100/1000 (RJ-45)', 'C9400-LC-48U', 'JAE00AAAAA1'],
        [2, 48, '48-Port UPOE 10/100/1000 (RJ-45)', 'C9400-LC-48U', 'JAE00AAAAA2'],
        [3, 24, '24-Port 10 Gigabit Ethernet (SFP+)', 'C9400-LC-24XS', 'JAE00AAAAA3'],
        [5, 11, 'Supervisor 1 XL Module', 'C9400-SUP-1XL', 'JAE00AAAAA4'],
        [7, 48, '48-Port UPOE w/ 24p mGig 24p RJ-45', 'C9400-LC-48UX', 'JAE00AAAAA5'],
    ], fail);
}));

// A run that holds a flag column the rule doesn't mark ("G    100" under
// "------------+" over "VLAN") is read by the header, as before.
const MACS = lines(
    'Legend:',
    '        * - primary entry, G - Gateway MAC, (R) - Routed MAC',
    '     VLAN       MAC Address       Type     age    Secure  NTFY     Ports',
    '------------+-----------------+----------+-------+------+------+------------------',
    'G    100      0200.5e00.0a01     static     -        F      F    sup-eth1(R)',
    '*    145        0200.5e00.0a02   static     -        F      F    Drop',
    '*    145        0200.5e00.0a03   static     -        F      F    Po10',
    ''
);

test('#923.1 a "+" rule over a flag column it does not mark: read by the header, as before', withEngine(async (t, bridge) => {
    const samples = named([MACS]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const recs = (await parse(bridge, tpl, MACS)).filter(x => x.mac_address !== undefined);
    assert.deepEqual(recs.map(x => [x.vlan, x.mac_address, x.ports]), [
        [100, '0200.5e00.0a01', 'sup-eth1(R)'],
        [145, '0200.5e00.0a02', 'Drop'],
        [145, '0200.5e00.0a03', 'Po10'],
    ], fail);
}));

// --- #923 item 6: NX-OS "interface brief", a header of two lines ---

const BRIEF = lines(
    '--------------------------------------------------------------------------------',
    'Ethernet      VLAN   Type Mode   Status  Reason                   Speed     Port',
    'Interface                                                                   Ch #',
    '--------------------------------------------------------------------------------',
    'Eth1/1        401     eth  access down    Link not connected         auto(D) --',
    'Eth1/2        401     eth  access up      none                       1000(D) --',
    'Eth1/3        402     eth  trunk  up      none                       1000(D) 10',
    'Eth1/4        401     eth  access down    Link not connected         auto(D) --',
    ''
);

test('#923.6 NX-OS interface brief: "Interface ... Ch #" is the header\'s second line, not a row', withEngine(async (t, bridge) => {
    const samples = named([BRIEF]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const recs = await parse(bridge, tpl, BRIEF);
    assert.ok(!recs.some(x => Object.values(x).includes('Interface')), `no record of the header line\n${fail}`);
    const rows = recs.filter(x => Object.values(x).some(v => /^Eth1\//.test(String(v))));
    assert.equal(rows.length, 4, fail);
    const eth3 = rows.find(x => Object.values(x).includes('Eth1/3'));
    assert.ok(Object.values(eth3).includes('trunk') && Object.values(eth3).includes('1000(D)'), fail);
    assert.ok(Object.values(eth3).map(String).includes('10'), fail);
}));

// --- #966: a row with empty cells read into a group of one record ---

const PAGE = lines(
    '        Peer          Cost       Name',
    '\txxTe1/0/35    enabled    bronze',
    '\txxTe1/0/36    disabled   gold',
    '',
    'Page 2',
    '',
    '\txxPo9/900',
    '\txxe-0/0/37    enabled    bronze',
    '\txxGi0/38      disabled   bronze',
    ''
);
const PAGE2 = PAGE.replace(/35/g, '45').replace(/36/g, '46').replace('9/900', '9/901').replace(/37/g, '47').replace(/38/g, '48');

/** loud asserts gate 1 fails on samples with a position-doubt. */
async function loud(bridge, texts) {
    for (const form of [texts, texts.map(x => x.replace(/^\t/gm, '        '))]) {
        const { r, fail } = await check(bridge, named(form));
        assert.equal(r.gate1.passed, false, fail);
        assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), fail);
    }
}

test('#966 a one-word row past a "Page 2" line, read with the page number into one record: loud, with tabs or spaces', withEngine(async (t, bridge) => {
    await loud(bridge, [PAGE, PAGE2]);
}));

// A row with its middle cell empty, under its header's columns among
// full rows, is a record of that table: read right, no doubt.
const GAP = lines(
    '        Name            Type    Count',
    '\tTe1/0/12        tun     13',
    '\tPo6/13                  4',
    '\tTe1/0/14        lag     85',
    '\tTe1/0/15        tun     9',
    ''
);
const GAP2 = GAP.replace('12 ', '22 ').replace('6/13 ', '6/23 ').replace('14 ', '24 ').replace('15 ', '25 ');

test('#966 a row with an empty middle cell among full rows of its table: read right, no doubt, with tabs or spaces', withEngine(async (t, bridge) => {
    for (const form of [[GAP, GAP2], [GAP, GAP2].map(x => x.replace(/^\t/gm, '        '))]) {
        const { tpl, r, fail } = await check(bridge, named(form));
        assert.ok(r.gate1.passed, fail);
        const recs = await parse(bridge, tpl, form[0]);
        assert.deepEqual(recs.map(x => [x.name, x.type, x.count]), [
            ['Te1/0/12', 'tun', 13], ['Po6/13', '', 4], ['Te1/0/14', 'lag', 85], ['Te1/0/15', 'tun', 9],
        ], fail);
    }
}));

// A footer after the table's last row, or a prompt, is no row: left as
// it was.
const FOOTER = lines(
    'Port      Status    Vlan',
    'Gi0/1     up        10',
    'Gi0/2     down      20',
    'Gi0/3     up        30',
    '',
    'Total5',
    ''
);

test('#966 a one-word footer after the table\'s last row is not put in doubt', () => {
    const samples = named([FOOTER, FOOTER.replace('Gi0/3', 'Gi0/4')]);
    assert.equal(gc.heuristicTemplate(samples), gc._internal.heuristicBefore(samples));
    assert.equal(gc.positionDoubts(samples).length, 0);
});

// Shapes the doubts of #966 must leave as they were (valid output, read
// right): a title between two tables of one layout, a header copy over
// the second; prose lines of words one space apart.
const TWO_TABLES = lines(
    'Primary Servers',
    '',
    'Idx  Type  Server Address    Port    State',
    '---  ----  ----------------  ------  --------',
    '3  * NM    192.0.2.24        1812    Enabled',
    '4  * NM    192.0.2.25        1812    Enabled',
    '',
    'Backup Servers',
    '',
    'Idx  Type  Server Address    Port    State',
    '---  ----  ----------------  ------  --------',
    '3  * N     192.0.2.26        1813    Enabled',
    '4  * N     192.0.2.27        1813    Disabled',
    ''
);

const PROSE = lines(
    'System uptime is 4 weeks',
    '',
    '4 Management Ethernet',
    '132 GigabitEthernet/IEEE 802.3 interface(s)',
    '72 TenGigE',
    '72 DWDM controller(s)',
    '72 WANPHY controller(s)',
    '503k bytes of non-volatile configuration memory.',
    ''
);

// A title in a paragraph of its own after a table's last row, under
// key-value lines a group of one record reads ("Accounting Servers" over
// the second table): no row of the table above (#966 round 2).
const TITLE_AFTER = lines(
    'Vendor Id Backward Compatibility................. Disabled',
    'Accounting Call Station Id Type.................. Mac Address',
    'Aggressive Failover.............................. Disabled',
    '',
    'Authentication Servers',
    '',
    'Idx  Type  Server Address    Port    State     Tout  MgmtTout  RFC3576  IPSec - state/Profile Name',
    '---  ----  ----------------  ------  --------  ----  --------  -------  ---------------------------',
    '3  * NM    192.0.2.24       1812    Enabled   5     5         Disabled  Disabled - /none',
    '4  * NM    192.0.2.25       1812    Enabled   5     5         Disabled  Disabled - /none',
    '',
    'Accounting Servers',
    '',
    'Idx  Type  Server Address    Port    State     Tout  MgmtTout  RFC3576  IPSec - state/Profile Name',
    '---  ----  ----------------  ------  --------  ----  --------  -------  ---------------------------',
    '3  * N     192.0.2.26       1813    Enabled   5     5         N/A       Disabled - /none',
    '4  * N     192.0.2.27       1813    Enabled   5     5         N/A       Disabled - /none',
    ''
);

for (const [name, text] of [['a title between two tables, a header copy over the second', TWO_TABLES], ['prose lines of words one space apart', PROSE], ['a title in a paragraph of its own after the last row', TITLE_AFTER]]) {
    test(`#966 ${name}: no doubt, gate 1 passes`, withEngine(async (t, bridge) => {
        const samples = named([text]);
        const { r, fail } = await check(bridge, samples);
        assert.equal(gc.positionDoubts(samples).length, 0, fail);
        assert.ok(r.gate1.passed, fail);
    }));
}
