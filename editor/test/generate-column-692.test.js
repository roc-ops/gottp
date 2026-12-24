// Tests for #692 (the column model for fixed-width tables). A rule line of
// "=" runs under a header ("====  ========") marks the header's columns as
// a rule of "-" or "~" runs does: each run is one column, split only on
// the evidence a "-" run is split on. Before, the "=" rule was no column
// rule there, so "Time Stamp" over "Tue Jun  7 14:42:19 2016" was cut in
// two and gate 1 failed where the "-" twin passed. A rule mixing "=" and
// "-" runs stays no column rule (#1002). By positions alone.
//
// The rest of #692 is a documented limit (docs/PARSER_LIBRARY.md): the
// todo tests below pin the right reading, and each has a twin that pins
// what the heuristic does now (loud: gate 1 fails), so a change can't make
// it silent. Run from the repo root:
//   node --test editor/test/*.test.js
// The inputs are invented (made-up names, documentation-range addresses).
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
    assert.equal(r.error, '', tpl);
    return { tpl, r, fail: JSON.stringify(r.gate1.failures) + '\n' + tpl };
}

/** records is every record of a parse result's list groups, in order. */
function records(data) {
    const out = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            const vals = Object.values(x);
            if (vals.some(v => v === null || typeof v !== 'object')) out.push(x);
            vals.filter(v => v && typeof v === 'object').forEach(walk);
        }
    };
    walk(data);
    return out;
}

/** restyle turns each run of "-" in the rule line (line 1) into a run of ch. */
const restyle = (ls, ch) => ls.map((l, i) => (i === 1 ? l.replace(/-/g, ch) : l));

const COMMITS = [
    'SNo. Label/ID    User      Line                Client      Time Stamp',
    '---- --------    ----      ----                ------      ----------',
    '1    1000000093  alice     vty0:node0_RP0_CPU  CLI         Tue Jun  7 14:42:19 2016',
    '2    1000000092  bob       vty0:node0_RP0_CPU  CLI         Tue Jun  7 14:40:05 2016',
    '3    1000000091  bob       vty1:node0_RP0_CPU  Rollback    Fri Jun  3 14:33:27 2016',
    '4    1000000090  carol     vty0:node0_RP0_CPU  CLI         Wed May 25 13:43:18 2016',
    '10   1000000084  alice     vty0:node0_RP0_CPU  CLI         Wed May 11 13:32:10 2016',
];

for (const ch of ['-', '~', '=']) {
    test(`#692: a commit list under a rule of "${ch}" runs reads "Time Stamp" whole and passes gate 1`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([lines(...restyle(COMMITS, ch))]));
        assert.equal(r.gate1.passed, true, fail);
        const recs = records(r.samples[0].output);
        assert.equal(recs.length, 5, fail);
        assert.ok(recs.some(x => Object.values(x).includes('Fri Jun  3 14:33:27 2016') && Object.values(x).includes('Rollback')), fail);
    }));
}

test('#692: the "=" rule reads a commit list as its "-" twin does, record for record', withEngine(async (t, bridge) => {
    const dash = await check(bridge, named([lines(...COMMITS)]));
    const eq = await check(bridge, named([lines(...restyle(COMMITS, '='))]));
    assert.deepEqual(eq.r.samples[0].output, dash.r.samples[0].output, eq.fail);
}));

// A run under two header words with evidence of two columns is split, on
// an "=" rule as on a "-" rule (#753's "Admin Oper" over "~~~~~~~~~~").
const PORTS = [
    'Port      Admin Oper   Speed',
    '--------  ----------   -----',
    'Gi0/1     up    down   1000',
    'Gi0/2     down  up     100',
    'Gi0/3     up    up     10',
    'Gi0/4     down  down   1000',
];
test('#692: a run under "Admin Oper" with values of two columns is split under an "=" rule as under a "-" rule', withEngine(async (t, bridge) => {
    const dash = await check(bridge, named([lines(...PORTS)]));
    const eq = await check(bridge, named([lines(...restyle(PORTS, '='))]));
    assert.equal(dash.r.gate1.passed, true, dash.fail);
    assert.equal(eq.r.gate1.passed, true, eq.fail);
    assert.deepEqual(eq.r.samples[0].output, dash.r.samples[0].output, eq.fail);
    assert.ok(records(eq.r.samples[0].output).some(x => Object.values(x).includes('down') && Object.values(x).includes('Gi0/1')), eq.fail);
}));

test('#692: a rule of "=" runs and "-" runs mixed is still no column rule: "Time Stamp" is cut and gate 1 fails, as before', withEngine(async (t, bridge) => {
    // A mixed rule is not one rule's columns (#1002): the header is read
    // by its own cells, as on generate-core/65.
    const ls = COMMITS.map((l, i) => (i === 1 ? '==== --------    ====      ----                ======      ----------' : l));
    const { r, fail } = await check(bridge, named([lines(...ls)]));
    assert.equal(r.gate1.passed, false, fail);
}));

// An "=" rule whose runs don't pair one to one with the header's cells
// (words one space apart) marks no columns: the table keeps its
// generate-core/65 reading (review r1008a). A rule with a run short
// ("Role" under none) once gave "Role" to the nearest run and merged two
// columns ("4564     633" in one field); a run under two cells merged them.
// Two header words one space apart over one "=" run, rows with more
// values under the run than words, all starting where the run does: one
// column with values of several words ("IKE Peer" over "Sun Nov 24
// 18:48:35 2025") or two narrow columns, the second's values of several
// words ("Slot Port" over "Gi0/ up 3 days"). Positions can't tell them
// apart (#973), so the "=" rule keeps the header's cut: the dates table
// reads "Sun" and "Nov 24 18:48:35 2025" apart, gate 1 passing, byte for
// byte as on generate-core/66 (silent there too; #692 review r1008b).
const IKE_DATES = [
        'Owner  IKE Peer                  Role      Card Type                 Rx Pkts',
        '=====  ========================  =======   ========================  =======',
        '54981  Sun Nov 24 18:48:35 2025  eth32     Mon Aug 20 21:23:26 2014    31456',
        '    7  Sat Oct 24 12:19:31 2014  Gi0/1     Wed Mar 26 02:20:27 2024        8',
        '   96  Wed Dec 26 04:49:15 2026  standby   Tue Jun 13 12:33:17 2023   632729',
];
test('#692 limit: right-aligned counts under "Rx Pkts" leave its "=" run one column: "IKE Peer" keeps its dates whole', { todo: '"IKE Peer" over dates shares its positions with "Slot Port" over "Gi0/ up 3 days" (#973, docs/PARSER_LIBRARY.md)' }, withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...IKE_DATES)]));
    assert.equal(r.gate1.passed, true, fail);
    const recs = records(r.samples[0].output);
    assert.equal(recs.length, 3, fail);
    assert.ok(recs.some(x => Object.values(x).includes('Sun Nov 24 18:48:35 2025') && Object.values(x).includes(31456)), fail);
}));
test('#692 limit twin: "IKE Peer" over dates under an "=" rule reads "Sun" and "Nov 24 18:48:35 2025" apart, gate 1 passing (silent, as on generate-core/66)', withEngine(async (t, bridge) => {
    // Pins today's reading, so a change to it shows here.
    const { r, fail } = await check(bridge, named([lines(...IKE_DATES)]));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(records(r.samples[0].output).some(x => Object.values(x).includes('Sun') && Object.values(x).includes('Nov 24 18:48:35 2025')), fail);
}));


test('#692: an "=" rule with a header cell under no run marks no columns: Mode and Role stay two fields', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(
        'Type              Count       Card Type  Mode    Role',
        '==============    =========   =========  ======',
        '198.51.100.168    345341563   spare-7    4564     633',
        '192.0.2.60        153309616   core-5     490273    62',
        '203.0.113.32      119184945   eth17      74        64',
    )]));
    assert.equal(r.gate1.passed, true, fail);
    const recs = records(r.samples[0].output);
    assert.equal(recs.length, 3, fail);
    assert.ok(recs.some(x => Object.values(x).includes(4564) && Object.values(x).includes(633)), fail);
    assert.ok(!recs.some(x => Object.values(x).some(v => typeof v === 'string' && /4564\s+633/.test(v))), fail);
}));

test('#692: an "=" rule one run short of the header reads as before: "Card Type" whole, gate 1 passes', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(
        'Port     Vlan   Mode     Card Type',
        '=======  =====  =======',
        'Gi0/1    10     access   48-port GE',
        'Gi0/2    20     trunk    24-port XE',
        'Gi0/3    30     access   48-port GE',
    )]));
    assert.equal(r.gate1.passed, true, fail);
    const recs = records(r.samples[0].output);
    assert.equal(recs.length, 3, fail);
    assert.ok(recs.some(x => Object.values(x).includes('24-port XE') && Object.values(x).includes('trunk')), fail);
}));

test('#692: an "=" run under two header cells marks no columns: Vlan and Mode stay two fields', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(
        'Port     Vlan   Mode     State',
        '=======  ==============  =======',
        'Gi0/1    10     access   up',
        'Gi0/2    20     trunk    down',
        'Gi0/3    30     access   up',
    )]));
    assert.equal(r.gate1.passed, true, fail);
    const recs = records(r.samples[0].output);
    assert.equal(recs.length, 3, fail);
    assert.ok(recs.some(x => Object.values(x).includes(20) && Object.values(x).includes('trunk') && Object.values(x).includes('down')), fail);
}));

// A row pushed left out of the table by a wide number: the table's rows
// end before their block does, and the row is read as a section of its
// own. Under a "-" rule that is a silent wrong reading today (a documented
// limit, below); under an "=" rule the runs mark no columns there, so the
// table keeps its generate-core/65 reading, which fails gate 1.
const PUSHED = [
    ' Speed  Type Last Change Port    Vlan',
    '------ ----- ----------- ------- ------',
    '  6772  1208 241441312   bravo   none',
    '  4121 180491249 6333    lab     trunk',
    '373776613  3201 7946     lab     up',
    '  9474  5566 7679        bravo   lab',
    '  2457  2527 5186        none    bravo',
    '  8277  9458 5413        trunk   edge',
    '  6979 10006 7748        down    alpha',
    '  6308   715 827218538   active  bravo',
];

test('#692: an "=" rule over rows that end before their block (a row pushed out) marks no columns: gate 1 fails, as before', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...restyle(PUSHED, '='))]));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#692 limit: a row pushed left out of a table under a "-" rule is read as one of its rows', { todo: 'a row at another indent may be a row or a line of its own (#973, docs/PARSER_LIBRARY.md)' }, withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...PUSHED)]));
    assert.ok(records(r.samples[0].output).some(x => Object.values(x).includes(373776613) && Object.values(x).includes('up')), fail);
}));
test('#692 limit twin: a row pushed left out of a table under a "-" rule is read as a line of its own, gate 1 passing (silent, as on generate-core/65)', withEngine(async (t, bridge) => {
    // Pins today's silent reading, so a change to it shows here.
    const { r, fail } = await check(bridge, named([lines(...PUSHED)]));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(!records(r.samples[0].output).some(x => Object.values(x).includes(373776613) && Object.values(x).includes('up')), fail);
}));

// ---- Documented limits (#692). Each todo test pins the right reading;
// its twin pins today's loud one. ----

// Numbers that touch: a right-aligned column wider than its header pushes
// the values after it right, into the next header's span ("TblVer" over
// "123456789" runs into "InQ"). Which column a pushed value is in can't be
// told from positions when the push differs row to row.
const BGP = [
    'Neighbor        V           AS MsgRcvd MsgSent   TblVer  InQ OutQ Up/Down  State/PfxRcd',
    '192.0.2.1       4        65000 2746767 2396274 512185206    0    0 3w0d       558720',
    '192.0.2.2       4        65001 2855873 2409742 512185206    0    0 3w0d       558720',
    '192.0.2.3       4        65002  695143  689871 512185203    0    0 1y10w           0',
    '192.0.2.5       4        65004 26552304 14931352 512185206    0    0 19w5d      558720',
    '192.0.2.7       4        65006 12245684 9181569 512185203    0    0 1y10w          82',
];
test('#692 limit: values pushed right by a touching number are read in their columns', { todo: 'positions alone cannot place a value pushed by a varying amount (docs/PARSER_LIBRARY.md)' }, withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...BGP)]));
    assert.equal(r.gate1.passed, true, fail);
}));
test('#692 limit twin: values pushed right by a touching number fail gate 1 (loud, not silent)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...BGP)]));
    assert.equal(r.gate1.passed, false, fail);
}));
test('#692 limit twin: the same table with no value wider than its header passes, InQ read', withEngine(async (t, bridge) => {
    // The same rows with TblVer no wider than its header's span.
    const ls = [BGP[0], ...[['1', '65000', '2746767 2396274', '3w0d       558720'], ['2', '65001', '2855873 2409742', '3w0d       558720'],
        ['3', '65002', ' 695143  689871', '1y10w           0'], ['5', '65004', '2655230 1493135', '19w5d      558720'],
        ['7', '65006', '1224568 9181569', '1y10w          82']].map(([h, as, msgs, tail]) => `192.0.2.${h}       4        ${as} ${msgs}  5121852    0    0 ${tail}`)];
    const { r, fail } = await check(bridge, named([lines(...ls)]));
    assert.equal(r.gate1.passed, true, fail);
    const recs = records(r.samples[0].output);
    assert.equal(recs.length, 5, fail);
    assert.ok(recs.every(x => x.inq === 0 && x.outq === 0), fail);
}));

// A header cell that spans two columns: "OutQ Up/Down", one space apart,
// over values that start a column left of the header ("05:48:47" under
// the space before "Up/Down"), reads as one cell, so rows whose values
// fill both columns don't match. The same layout can be one column of two words
// ("Last Change" over "Jan  5"), so positions don't tell (#973).
const PEERS = [
    'Neighbor        V         AS MsgRcvd MsgSent   TblVer  InQ OutQ Up/Down  State/PfxRcd',
    '192.0.2.84     4      65302   43173   43182        0    0    0 09w3d01h Active',
    '192.0.2.95     4      65302  107081  107168       12    0    0 05:48:47        1',
    '198.51.100.17   4       4224       0       0        0    0    0    never Idle',
    '198.51.100.21   4       4224       0       0        0    0    0    never Idle',
];
test('#692 limit: "OutQ Up/Down" one space apart is read as two columns', { todo: 'a header cell of words one space apart may be one column or two (#973, docs/PARSER_LIBRARY.md)' }, withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...PEERS)]));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(records(r.samples[0].output).some(x => Object.values(x).includes('never') && Object.values(x).includes('Idle')), fail);
}));
test('#692 limit twin: a table under "OutQ Up/Down" with values that start left of their headers fails gate 1 (loud, not silent)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...PEERS)]));
    assert.equal(r.gate1.passed, false, fail);
}));

// A row whose first cell overflows its header pushes every later value
// right by the same amount ("1 192.0.2.25" under "IKE Peer", each later
// value 4 places right of its header). The pushed values overlap other
// headers, so positions alone can't tell a constant push from values in
// the columns they overlap (#973).
const IKE = [
    'IKE Peer      Type  Dir   Rky  State      Encrypt Hash  Auth    Lifetime',
    '1 192.0.2.25      User  Resp  No   AM_Active  aes     SHA   preshrd 86400',
    'IKE Peer      Type  Dir   Rky  State      Encrypt Hash  Auth    Lifetime',
    '2 192.0.2.26      User  Resp  No   MM_Active  aes256  SHA   preshrd 28800',
];
test('#692 limit: values pushed right by a constant amount are read in their columns', { todo: 'a constant push is not told from position alone (#973, docs/PARSER_LIBRARY.md)' }, withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...IKE)]));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(records(r.samples[0].output).some(x => Object.values(x).includes('MM_Active') && Object.values(x).includes(28800)), fail);
}));
test('#692 limit twin: values pushed right by a constant amount fail gate 1 (loud, not silent)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...IKE)]));
    assert.equal(r.gate1.passed, false, fail);
}));

// Header lines stacked over a "-+-" rule (#974): the "+"-split runs pin no
// column of the rows yet, so the rows read as col1… (their values right),
// and the header line over the rule is read as one record of its words,
// with gate 1 passing: silent, as a second header line over no rule is.
// The same table under a one-line header reads right.
const STACKED = [
    '                       DETECTED           CONFIGURED',
    'Slot/ AutoNego  Speed Duplex Hybrid  Speed   Duplex Hybrid  Trap',
    'Port           (Mbps)         Type   (Mbps)         Mode   LinkUpDown',
    '-----+--------+------+------+------+--------+------+------+------',
    ' 1/1   Enable   1000   Full    NA      Auto   Auto    NA      -',
    ' 1/2   Enable    -      -      -       Auto   Auto    NA      -',
    ' 1/3   Enable   100    Half    NA      100    Half    NA      -',
    ' 1/4   Disable   -      -      -       Auto   Auto    NA      -',
];
test('#692 limit: header lines stacked over a "-+-" rule are no record', { todo: 'stacked header lines are a known limit (#974, docs/PARSER_LIBRARY.md)' }, withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...STACKED)]));
    assert.ok(!records(r.samples[0].output).some(x => Object.values(x).includes('LinkUpDown')), fail);
}));
test('#692 limit twin: the same stacked header over a rule of "-" runs (no "+") reads its last header line as a record, gate 1 passing (silent, as on generate-core/65)', withEngine(async (t, bridge) => {
    // Pins today's silent reading of the "-" twin, so a change to it shows here.
    const ls = STACKED.map((l, i) => (i === 3 ? l.replace(/\+/g, ' ') : l));
    const { r, fail } = await check(bridge, named([lines(...ls)]));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(records(r.samples[0].output).some(x => Object.values(x).includes('LinkUpDown')), fail);
}));
test('#692 limit twin: the same table under a one-line header and its "-+-" rule reads each row whole', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(STACKED[1], ...STACKED.slice(3))]));
    assert.equal(r.gate1.passed, true, fail);
    const recs = records(r.samples[0].output);
    assert.equal(recs.length, 4, fail);
    assert.ok(recs.some(x => Object.values(x).includes('1/3') && Object.values(x).includes('Half') && Object.values(x).includes('100')), fail);
}));

// Two header words one space apart over one "=" run, where the rows start
// a word under the second and none runs a word across the space after the
// first ("Role Owner" over "=================" over "813563102 access"):
// two columns or one, layout can't say, and the header cell's own split
// reads them as two. The "=" rule keeps that reading, as generate-core/66
// does (#692 review r1015a, s104-1873): never "813563102 access" as one
// value, gate 1 passing.
const ROLE_OWNER = [
    'State        Role Owner    Peer          Peer6    Role4',
    '======= =================  ========    =======    =========',
    '6627    100837591          vrf=606         105    877159820',
    '4156532 813563102 access   id=816       533192    990007963',
    '481     742587618 access   cost=430    5652184    613032263',
    '793     309440438 srv-582  cost=604          1    468977468',
];
test('#692: two header words over one "=" run, rows starting a word under the second, read as two columns (or loud), not one', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...ROLE_OWNER)]));
    if (!r.gate1.passed) return;
    const recs = records(r.samples[0].output);
    assert.ok(!recs.some(x => Object.values(x).some(v => /^\d+ \S+$/.test(String(v)))), fail);
    assert.ok(recs.some(x => Object.values(x).includes(813563102) && Object.values(x).includes('access')), fail);
}));
test('#692 limit twin: the same rows under a "-" rule read "813563102 access" as one value, as on generate-core/66 (a #1009 known limit)', withEngine(async (t, bridge) => {
    // Pins today's reading of the "-" twin, so a change to it shows here.
    const { r, fail } = await check(bridge, named([lines(...ROLE_OWNER.map((l, i) => (i === 1 ? l.replace(/=/g, '-') : l)))]));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(records(r.samples[0].output).some(x => Object.values(x).includes('813563102 access')), fail);
}));

// Two header words one space apart over one "=" run, each row a value
// under each word one space apart and nothing more ("Name Peer" over
// "596024227 Gi0/15"), or rows whose values under the first word start at
// different places ("Vlan" over "8701" and "   3", the dates under "Next
// Hop3"): the rows bear out the header cell's cut, so the "=" rule keeps
// it, as generate-core/66 does (#692 review r1015a, fuzz s301-1496 and
// s301-329).
const NAME_PEER = [
    ' Count   Port List                      Name Peer',
    ' ======= ========================  ================',
    ' 5       Sun Jan 15 05:28:41 2014  596024227 Gi0/15',
    ' 1778989 Mon May 14 14:32:52 2012  740298983 eth80',
    ' 84      Sat Apr 15 15:19:04 2014  685662602 alpha',
    ' 37      Thu Jul 19 09:53:43 2012  656557854 Gi0/36',
];
test('#692: two header words over one "=" run, each row one value under each, read as two columns (or loud), not one', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...NAME_PEER)]));
    if (!r.gate1.passed) return;
    const recs = records(r.samples[0].output);
    assert.ok(!recs.some(x => Object.values(x).some(v => /^\d+ \S+$/.test(String(v)))), fail);
    assert.ok(recs.some(x => Object.values(x).includes(596024227) && Object.values(x).includes('Gi0/15')), fail);
}));
const VLAN_HOP = [
    'Admin Oper   Count        Type2    Vlan Next Hop3                 Vlan9',
    '==========   ============ ======== =============================  ===============',
    'srv-517      err disabled cost=380 8701 Fri Aug 23 11:47:47 2024  Sep 24 23:35:31',
    'srv-605                   vrf=375     3 Mon Jun 28 12:41:34 2012',
];
test('#692: values under the first of two header words over one "=" run, starting at different places, are a column of their own (or loud)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...VLAN_HOP)]));
    if (!r.gate1.passed) return;
    const recs = records(r.samples[0].output);
    assert.ok(!recs.some(x => Object.values(x).some(v => /^\d+ \w{3} \w{3}/.test(String(v)))), fail);
    assert.ok(recs.some(x => Object.values(x).includes(8701) || Object.values(x).includes('8701')), fail);
}));

// A sentence among a table's rows parts them into two runs of rows under
// one header and one "=" rule. The rule pairs with the header over all of
// them or none: rows before the sentence that refuse the pairing ("half
// duplex" under "Port List", a cell under each word) keep the rows after
// it from the "=" reading too, so no part of the table reads by the "="
// runs while the rest is cut by the header's cells (#692, fuzz s501-1033).
const PROSE_EQ = [
    'Mode             Admin Oper        Uptime           Port List       Count        Name',
    '==============   ===============   ==============   ============    =========    ============',
    '198.51.100.117   Feb 25 17:27:02   192.0.2.250      admin down      47636905',
    '192.0.2.6        Nov 24 09:10:37   198.51.100.235   half duplex     805259172    192.0.2.118',
    '203.0.113.253    Jul 11 11:50:16   203.0.113.12     full duplex     688516887    203.0.113.95',
    'Note: entries below were learned on the standby unit.',
    '192.0.2.156      Jul  3 16:32:07   203.0.113.204    err disabled    273828373',
    '198.51.100.245   Nov 15 00:30:25   198.51.100.140   full duplex     382746452    192.0.2.51',
];
test('#692: rows after a sentence among the rows take no "=" reading the rows before it refuse (gate 1 fails, or every "Port List" is whole)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...PROSE_EQ)]));
    if (!r.gate1.passed) return;
    const recs = records(r.samples[0].output);
    for (const v of ['half duplex', 'full duplex', 'err disabled']) assert.ok(recs.some(x => Object.values(x).includes(v)), `${v}: ${fail}`);
}));

// ---- Review r1008b (#692 round 4). ----

/** readsAll is true when every truth row's values are all in one record. */
function readsAll(recs, truth) {
    return truth.every(row => recs.some(x => {
        const vs = Object.values(x).map(v => String(v));
        return row.every(v => vs.includes(String(v)));
    }));
}

// Two narrow columns one space apart under one "=" run, the second's
// values of several words ("Slot Port" over "Gi0/ up 3 days"): never one
// merged value, gate 1 passing (#692 review r1008b M1). Generate-core/66
// reads each row right.
const SLOT_PORT = [
    'Next Hop           Slot Port         Peer',
    '=================  ================  ==============',
    '198.51.100.254/22  Gi0/ up 3 days    198.51.100.136',
    '192.0.2.198/25     Te1/ half duplex  192.0.2.235',
    '192.0.2.195/27     eth1 not present  198.51.100.134',
    '203.0.113.70/13    eth2 no link      198.51.100.27',
];
test('#692: "Slot Port" over one "=" run reads "Gi0/" and "up 3 days" apart (or loud), not "Gi0/ up 3 days"', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...SLOT_PORT)]));
    if (!r.gate1.passed) return;
    const recs = records(r.samples[0].output);
    assert.ok(readsAll(recs, [['198.51.100.254/22', 'Gi0/', 'up 3 days', '198.51.100.136'], ['192.0.2.195/27', 'eth1', 'not present', '198.51.100.134']]), fail);
}));
const TYPE_NAME = [
    '=== Neighbor Summary ===',
    'Proto     Type Name',
    '========  =================',
    'srv-981   Gi0/ not present',
    'Te1/0/5   srv- not present',
    'srv-347   Gi0/ up 3 days',
];
test('#692: "Type Name" over one "=" run under a title reads "Gi0/" and "not present" apart (or loud), not one value', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...TYPE_NAME)]));
    if (!r.gate1.passed) return;
    const recs = records(r.samples[0].output);
    assert.ok(readsAll(recs, [['srv-981', 'Gi0/', 'not present'], ['srv-347', 'Gi0/', 'up 3 days']]), fail);
}));

// Two "=" tables back to back, no blank line between: the second's rule
// doesn't close the first table (a separator of two runs or more is a
// rule), so the first keeps the reading it has on generate-core/66 and
// both read right (#692 review r1008b M2, fuzz s909-1186, s914-410,
// s914-450).
const BACK_TO_BACK = {
    s909_1186: {
        text: [
            ' Mode            Name      Prefix',
            ' ==============  ======    =======',
            ' 203.0.113.139   8         srv-897',
            ' 198.51.100.194  5094      down',
            ' 192.0.2.253     59        srv-782',
            ' 203.0.113.195   196766    srv-733',
            ' 198.51.100.184  1         eth80',
            ' IKE Peer  Name              Name6             Last Change   Area',
            ' ========  ==============    ==============    ===========   ========',
            ' eth23     203.0.113.54      192.0.2.173       Te1/0/16      31d8h',
            ' Te1/0/15  198.51.100.234    198.51.100.126    eth1          31d14h',
            ' eth81     203.0.113.211     192.0.2.129       Te1/0/8       50d9h',
            ' eth39     203.0.113.164     203.0.113.36      eth82         8w0d',
            ' eth21     192.0.2.78        192.0.2.22        standby       21:43:08',
        ],
        truth: [['203.0.113.139', '8', 'srv-897'], ['198.51.100.184', '1', 'eth80'], ['eth23', '203.0.113.54', '192.0.2.173', 'Te1/0/16', '31d8h'], ['eth21', '192.0.2.78', '192.0.2.22', 'standby', '21:43:08']],
    },
    s914_410: {
        text: [
            '   Index  Proto  Port',
            '  ======  =====  =============',
            '  813391  21954  203.0.113.93',
            '  825746  9119   192.0.2.156',
            '       9  34     203.0.113.27',
            '     154  9084   198.51.100.88',
            '  Cost                Neighbor ID  Speed     State              IKE Peer  State2',
            '  ================    ===========  ======    ================   ========  ======',
            '  203.0.113.88/24     6w1d         339       192.0.2.124/30     7w3d      778590',
            '  192.0.2.23/9        1w5d         73        203.0.113.160/15   6w4d      23178',
            '  203.0.113.23/15     80d19h       511       192.0.2.135/14     98d22h    2',
            '  198.51.100.51/23    4:21:05      761696    198.51.100.16/22   3:41:24   701',
            '  192.0.2.159/27      16:28:13     967       198.51.100.75/25   20:06:30  373348',
        ],
        truth: [['813391', '21954', '203.0.113.93'], ['9', '34', '203.0.113.27'], ['203.0.113.88/24', '6w1d', '339', '192.0.2.124/30', '7w3d', '778590'], ['192.0.2.159/27', '16:28:13', '967', '198.51.100.75/25', '20:06:30', '373348']],
    },
    s914_450: {
        text: [
            'Last Change     State   Owner',
            '==============  ===== =======',
            '198.51.100.56   826   srv-689',
            '198.51.100.129  75167 Te1/0/3',
            '203.0.113.218   5        eth6',
            '192.0.2.108     6540    eth16',
            'State      Slot5 Index     Slot',
            '========   ===== =======   ================',
            'srv-955    Gi0/6 Gi0/48    192.0.2.176/20',
            'Te1/0/23   eth96 Gi0/40    203.0.113.101/26',
            'Te1/0/19   Te1/0 Te1/0/2   192.0.2.148/21',
        ],
        truth: [['198.51.100.56', '826', 'srv-689'], ['203.0.113.218', '5', 'eth6'], ['srv-955', 'Gi0/6', 'Gi0/48', '192.0.2.176/20'], ['Te1/0/19', 'Te1/0', 'Te1/0/2', '192.0.2.148/21']],
    },
};
for (const [name, c] of Object.entries(BACK_TO_BACK)) {
    test(`#692: two "=" tables back to back with no blank line both read right, as on generate-core/66 (${name})`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([lines(...c.text)]));
        assert.equal(r.gate1.passed, true, fail);
        assert.ok(readsAll(records(r.samples[0].output), c.truth), fail);
    }));
}

// eqClosed: an "=" table whose rows stop at a line of their own (a
// "*** output truncated ***" marker among them) marks no columns, so the
// rows after the marker aren't lost behind a passing gate 1 (#692 review
// r1008b, mutation s912-384).
test('#692: an "=" table broken by a marker line reads every row (or loud), never a row lost', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(
        ' Prefix     Area             Mode               Peer',
        ' =======    ===============  =================  ======',
        ' srv-700    Aug  3 07:57:41  198.51.100.219/30  Gi0/14',
        '*** output truncated ***',
        ' eth42      Apr  6 05:49:36  192.0.2.234/17     edge',
    )]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), [['srv-700', 'Aug  3 07:57:41', '198.51.100.219/30', 'Gi0/14'], ['eth42', 'Apr  6 05:49:36', '192.0.2.234/17', 'edge']]), fail);
}));

// The two-runs check: two header words one space apart under two "="
// runs ("Index Unit" over "===== ====") are two columns only where every
// row has a value under each run, two or more spaces apart. Here no row
// has one under "Unit", so the rule marks no columns and the table keeps
// its generate-core/66 reading, right (#692 review r1008b, mutation
// s903-765: without the check the doubt fires and gate 1 fails).
test('#692: "Index Unit" over two "=" runs with no value under "Unit" reads as on generate-core/66, every row right', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([
        lines(
            'In Octets   Index Unit   Neighbor ID Role',
            '=========   ===== ====   =========== =======',
            'Gi0/48      srv-1        half duplex Te1/0/6',
            'eth92       Gi0/3        not present eth57',
        ),
        lines(
            'Flags    Name         Role Owner',
            '=====    =========    ==== ==========',
            '   96    549497944    dn',
            '98931    49143645          admin down',
        ),
    ]));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(readsAll(records(r.samples[0].output), [['Gi0/48', 'srv-1', 'half duplex', 'Te1/0/6'], ['eth92', 'Gi0/3', 'not present', 'eth57']]), fail);
    assert.ok(readsAll(records(r.samples[1].output), [['96', '549497944', 'dn'], ['98931', '49143645', 'admin down']]), fail);
}));

// Two "=" tables under one header, the second of short rows (fuzz case
// s911-140, #692 round 4). Judged one table at a time, the first table
// (right-aligned counts under "Card Type") refused the "=" reading and the
// second (short rows ending at "Remote AS Number") took it; read in one
// group, the short rows' line read the first row and "Wed Apr 14 08:04:26
// 2018    198.51.100.153       49338" became one value, gate 1 passing.
// Now the tables under one header over one "=" rule, in any sample, take
// the "=" reading together or not at all, so here the header refuses it
// and reads as on generate-core/66 (loud). The "-" and "~" twins read
// every row right.
const TWO_EQ_SHORT_FULL = rule => [
    '  Hop      Cost       Type             Remote AS Number            Port             Card Type',
    `  ${rule('=======')}  ${rule('========')}   ${rule('==============')}   ${rule('========================')}    ${rule('==============')}   ${rule('=========')}`,
    '  Gi0/35   srv-689    192.0.2.91       Wed Apr 14 08:04:26 2018    198.51.100.153       49338',
    '  Gi0/43   srv-757    192.0.2.128      Wed Feb 11 08:22:29 2014    198.51.100.91            2',
    '  up       srv-375    198.51.100.101   Wed Mar 11 12:23:09 2016    192.0.2.188            253',
    '  eth84    Gi0/30     198.51.100.94    Sun Sep 10 10:35:37 2017    198.51.100.144         713',
    '  srv-314  down       203.0.113.192    Fri Apr 16 21:47:15 2017    198.51.100.43         1844',
    '  access   Te1/0/17   198.51.100.29    Sun Apr 24 06:46:01 2010    203.0.113.135          698',
];
const TWO_EQ_SHORT_SHORT = rule => [
    '  Hop      Cost       Type             Remote AS Number            Port             Card Type',
    `  ${rule('=======')}  ${rule('========')}   ${rule('==============')}   ${rule('========================')}    ${rule('==============')}   ${rule('=========')}`,
    '  srv-745  9          414403439',
    '  eth54    9          558951577        Wed Jun  4 13:06:39 2015',
];
const TWO_EQ_SHORT = rule => lines(...TWO_EQ_SHORT_FULL(rule), '', ...TWO_EQ_SHORT_SHORT(rule));
const TWO_EQ_SHORT_TRUTH_FULL = [
    ['Gi0/35', 'srv-689', '192.0.2.91', 'Wed Apr 14 08:04:26 2018', '198.51.100.153', '49338'],
    ['Gi0/43', 'srv-757', '192.0.2.128', 'Wed Feb 11 08:22:29 2014', '198.51.100.91', '2'],
];
const TWO_EQ_SHORT_TRUTH_SHORT = [
    ['srv-745', '9', '414403439'],
    ['eth54', '9', '558951577', 'Wed Jun  4 13:06:39 2015'],
];
const TWO_EQ_SHORT_TRUTH = TWO_EQ_SHORT_TRUTH_FULL.concat(TWO_EQ_SHORT_TRUTH_SHORT);

test('#692: two "=" tables under one header, the second of short rows, read every row of the first (or loud)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([TWO_EQ_SHORT(s => s)]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), TWO_EQ_SHORT_TRUTH), fail);
}));

test('#692: the same two "=" tables in two samples read every row of the first (or loud)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(...TWO_EQ_SHORT_FULL(s => s)), lines(...TWO_EQ_SHORT_SHORT(s => s))]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), TWO_EQ_SHORT_TRUTH_FULL), fail);
    assert.ok(readsAll(records(r.samples[1].output), TWO_EQ_SHORT_TRUTH_SHORT), fail);
}));

for (const ch of ['-', '~']) {
    test(`#692 twin: the same two tables under "${ch}" rules read every row, gate 1 passing`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([TWO_EQ_SHORT(s => s.replace(/=/g, ch))]));
        assert.equal(r.gate1.passed, true, fail);
        assert.ok(readsAll(records(r.samples[0].output), TWO_EQ_SHORT_TRUTH), fail);
    }));
}

// The same class where nothing else refuses the "=" reading (fuzz case
// s1013-806, #692 round 5; s911-140 above is also refused by the guard on
// values past the last run). The first table's rows pair with the "="
// runs, the second table's one short row alone does not: read apart, the
// first took the "=" reading and the second the header's cells, "Sep  8
// 03:56:23" cut into "last" and "state_change", gate 1 passing. Taken
// together they keep the generate-core/66 reading (loud); the "-" and "~"
// twins read every row right.
const TWO_EQ_ONE_SHORT = rule => lines(
    'State     Last State Change    Mode       Vlan       Mode5',
    `${rule('=======')}   ${rule('=================')}    ${rule('=======')}    ${rule('====')} ${rule('===========')}`,
    'spare     Aug 11 12:17:34      none       Te1/ not present',
    'srv-603   Jun 26 12:09:33      Te1/0/5    eth6  admin down',
    '',
    'State     Last State Change    Mode       Vlan       Mode5',
    `${rule('=======')}   ${rule('=================')}    ${rule('=======')}    ${rule('====')} ${rule('===========')}`,
    'Gi0/33    Sep  8 03:56:23',
);
const TWO_EQ_ONE_SHORT_TRUTH = [
    ['spare', 'Aug 11 12:17:34', 'none', 'Te1/', 'not present'],
    ['srv-603', 'Jun 26 12:09:33', 'Te1/0/5', 'eth6', 'admin down'],
    ['Gi0/33', 'Sep  8 03:56:23'],
];

test('#692: a second "=" table under one header whose one short row does not pair keeps the first table off the "=" reading (or loud)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([TWO_EQ_ONE_SHORT(s => s)]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), TWO_EQ_ONE_SHORT_TRUTH), fail);
}));

for (const ch of ['-', '~']) {
    test(`#692 twin: the table with one short row under "${ch}" rules reads every row, gate 1 passing`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([TWO_EQ_ONE_SHORT(s => s.replace(/=/g, ch))]));
        assert.equal(r.gate1.passed, true, fail);
        assert.ok(readsAll(records(r.samples[0].output), TWO_EQ_ONE_SHORT_TRUTH), fail);
    }));
}

// Values past an "=" rule's last run (fuzz case s1001-465, #692 round 5).
// generate-core/66 reads the header's cells and a column of its own past
// them, right; read as a "-" rule's columns, the last run's column took
// "498849048   755" as one value, gate 1 passing (as the "-" and "~"
// twins still do on /66: a value past the rule's last run is read into
// it). So an "=" rule marks no columns where a row has a value past its
// last run, two or more spaces after the value before it.
const PAST_LAST = rule => lines(
    'Descr              Port         Mode    Card Type   Oper Status',
    `${rule('==============')}   ${rule('======')}    ${rule('=========')}    ${rule('=========')}   ${rule('===========')}`,
    '198.51.100.149   150298                 20:23:09      128030307',
    '192.0.2.235       22925    732524813    8w5d          400255258',
    '192.0.2.243         850    407682040    26d10h        583290891',
    '',
    'Descr              Port         Mode    Card Type   Oper Status',
    `${rule('==============')}   ${rule('======')}    ${rule('=========')}    ${rule('=========')}   ${rule('===========')}`,
    '192.0.2.44       147250    967214756    15:37:56      498849048   755',
    '198.51.100.99    244267    983866516    7w1d          299365361   Gi0/27',
);
const PAST_LAST_TRUTH = [
    ['198.51.100.149', '150298', '20:23:09', '128030307'],
    ['192.0.2.235', '22925', '732524813', '8w5d', '400255258'],
    ['192.0.2.44', '147250', '967214756', '15:37:56', '498849048', '755'],
    ['198.51.100.99', '244267', '983866516', '7w1d', '299365361', 'Gi0/27'],
];

test('#692: values past an "=" rule\'s last run are read apart from its column (or loud), as on generate-core/66', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([PAST_LAST(s => s)]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), PAST_LAST_TRUTH), fail);
}));

test('#692 limit: values past a "-" rule\'s last run are read apart from its column', { todo: 'a value past a "-" rule\'s last run is read into it (#692 round 5, docs/PARSER_LIBRARY.md)' }, withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([PAST_LAST(s => s.replace(/=/g, '-'))]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), PAST_LAST_TRUTH), fail);
}));

test('#692 limit twin: the same tables under a "-" rule read "498849048   755" as one value, gate 1 passing (silent, as on generate-core/66)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([PAST_LAST(s => s.replace(/=/g, '-'))]));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(records(r.samples[0].output).some(x => Object.values(x).includes('498849048   755')), fail);
}));

// The same past the last run's end from inside it (fuzz case s1002-52):
// "508" starts under "Remote AS Number" two spaces after "full duplex"
// and ends past its run; generate-core/66 reads it apart, right.
test('#692: a value from inside an "=" rule\'s last run past its end is read apart (or loud), as on generate-core/66', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(
        '  Name        Area   Flags               Remote AS Number',
        '  =======   ======   =================   ================',
        '  srv-675    53573   198.51.100.136/25   full duplex   508',
        '',
        '  Name        Area   Flags               Remote AS Number',
        '  =======   ======   =================   ================',
        '  eth50     865187   192.0.2.163/19      admin down',
        '  trunk      70622   198.51.100.223/12   err disabled',
        '  eth56       6881   203.0.113.148/20    half duplex',
    )]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), [['srv-675', '53573', '198.51.100.136/25', 'full duplex', '508'], ['eth50', '865187', '192.0.2.163/19', 'admin down'], ['eth56', '6881', '203.0.113.148/20', 'half duplex']]), fail);
}));

// The same where the value's first word is inside the run and its last
// past the end (fuzz case s1006-683): "admin down" two spaces after "82"
// under "Oper Status"; generate-core/66 reads it apart, right.
test('#692: a value of several words from inside an "=" rule\'s last run past its end is read apart (or loud), as on generate-core/66', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(
        'Slot     Last Flap Time  Proto               Oper Status',
        '=======  ==============  =================   ===========',
        'eth97    admin down      203.0.113.101/23    82  admin down',
        '',
        'Slot     Last Flap Time  Proto               Oper Status',
        '=======  ==============  =================   ===========',
        'edge     err disabled    198.51.100.154/13   21',
        'Te1/0/3  admin down      198.51.100.73/13    70',
        'eth55    admin down      192.0.2.205/30      dn',
    )]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), [['eth97', 'admin down', '203.0.113.101/23', '82', 'admin down'], ['edge', 'err disabled', '198.51.100.154/13', '21'], ['eth55', 'admin down', '192.0.2.205/30', 'dn']]), fail);
}));

// The same where another row's one word lies over the gap (fuzz case
// s1004-258): "198.51.100.154/25" over the gap in "192.0.2.90/28  full
// duplex" is no padding inside one value, so "full duplex" is read apart
// (or loud), as on generate-core/66.
test('#692: a value past an "=" rule\'s last run beside a wide word in another row is read apart (or loud), as on generate-core/66', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(
        ' Hop             Count    Time Stamp         Uptime  Age',
        ' =============   =======  =================  ======  =================',
        ' 192.0.2.96      Gi0/21   198.51.100.112/24       5  198.51.100.18/31',
        ' 203.0.113.104   eth51    203.0.113.199/16    47584  198.51.100.154/25',
        ' 192.0.2.174     eth74    198.51.100.75/19           192.0.2.68/13',
        '',
        ' Hop             Count    Time Stamp         Uptime  Age',
        ' =============   =======  =================  ======  =================',
        ' 198.51.100.4    active   198.51.100.189/14      10  192.0.2.90/28  full duplex',
        ' 192.0.2.107     srv-246  198.51.100.37/22    49579  198.51.100.38/20    half duplex',
    )]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), [['192.0.2.96', 'Gi0/21', '198.51.100.112/24', '5', '198.51.100.18/31'], ['198.51.100.4', 'active', '198.51.100.189/14', '10', '192.0.2.90/28', 'full duplex'], ['192.0.2.107', 'srv-246', '198.51.100.37/22', '49579', '198.51.100.38/20', 'half duplex']]), fail);
}));

// The same with both values under the last run (fuzz cases s1018-972 and
// s1024-599): "no link  21" under "Remote AS Number" and "36  eth3" under
// "Last Flap Time" are two values, read apart (or loud), as on
// generate-core/66.
test('#692: two values two spaces apart under an "=" rule\'s last run are read apart (or loud), as on generate-core/66', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([
        lines(
            'Peer           Admin Oper    Remote AS Number',
            '====           ==========    ================',
            '203.0.113.68   err disabled  not present',
            '192.0.2.184    full duplex   half duplex',
            '',
            'Peer           Admin Oper    Remote AS Number',
            '====           ==========    ================',
            '192.0.2.2      no link       no link  21',
        ),
        lines(
            ' Role                Speed    Last Flap Time',
            ' ================    =====    ==============',
            ' 203.0.113.138/27    5        36  eth3',
            '',
            ' Role                Speed    Last Flap Time',
            ' ================    =====    ==============',
            ' 203.0.113.245/18    4671',
            ' 198.51.100.98/18    9511',
        ),
    ]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), [['203.0.113.68', 'err disabled', 'not present'], ['192.0.2.2', 'no link', 'no link', '21']]), fail);
    assert.ok(readsAll(records(r.samples[1].output), [['203.0.113.138/27', '5', '36', 'eth3'], ['203.0.113.245/18', '4671']]), fail);
}));

// ---- Review r1008c (#692 round 6). ----

// A header and its "=" rule indented past the rows (r1008c M1, p/b.txt):
// "core" lies under no run, so the "=" runs pair with no row value and
// mark no columns. Generate-core/66 reads each of these right, so must
// /67, gate 1 passing (no digit header: no lucky right). Fuzz cases
// s1105-241, s1102-1491 and s1112-226 (fzr indentRows) put such a table
// after one whose rows sit under the runs.
const RIGHT_OF_ROWS = [
    ['p/b', [lines(
        '      Mtu     Slot    Drops',
        '      =====   ====    ======',
        '    core    8       9',
    )], [[['core', '8', '9']]]],
    ['p/d', [lines(
        ' Age            State     Port',
        ' ============== ====== ========',
        '203.0.113.23   8      4978406',
        '198.51.100.30  S       649405',
        '198.51.100.42  E        41363',
    )], [[['203.0.113.23', '8', '4978406'], ['198.51.100.30', 'S', '649405'], ['198.51.100.42', 'E', '41363']]]],
    ['p/e', [lines(
        ' Mtu       Prefix  Out Errs  Area  State           Flags',
        ' ========= ======= ========= ===== =============== ==========',
        'Te1/0/7       ok  4410        dn  198.51.100.156  1',
        'Gi0/7         55  2735170     41  198.51.100.11   A',
    )], [[['Te1/0/7', 'ok', '4410', 'dn', '198.51.100.156', '1'], ['Gi0/7', '55', '2735170', '41', '198.51.100.11', 'A']]]],
    ['s1105-241', [lines(
        '    Mtu     Slot    Drops',
        '    =====   ====    ======',
        '      spare   8565    14328',
        '      eth76   15      1860',
        '      eth49   9589    873588',
        '',
        '      Mtu     Slot    Drops',
        '      =====   ====    ======',
        '    core    8       9',
    )], [[['spare', '8565', '14328'], ['eth76', '15', '1860'], ['eth49', '9589', '873588'], ['core', '8', '9']]]],
    ['s1102-1491', [lines(
        'Summary of entries',
        '',
        '    Hop      Prefix    Admin State',
        '    ======   ======    ===========',
        '    Gi0/6    6         5691813747',
        '    Gi0/44   2         8385197142',
        '    trunk    14        3390109163',
        '',
        '      Hop      Prefix    Admin State',
        '      ======   ======    ===========',
        '    Gi0/26   5         3181038130',
    )], [[['Gi0/6', '6', '5691813747'], ['Gi0/44', '2', '8385197142'], ['trunk', '14', '3390109163'], ['Gi0/26', '5', '3181038130']]]],
    ['s1112-226', [lines(
        '    Uptime       Unit  Name    Port',
        '    ========= ======== ======= ================',
        '    Gi0/3     1609595  281667  8188055340',
        '    eth38     9802623  3875',
        '    Te1/0/23   566329  898363  4355559258',
        '    Gi0/24    6691139  299623',
        '    trunk           8  34      8996226297',
        '',
        '     Uptime       Unit  Name    Port',
        '     ========= ======== ======= ================',
        '    Gi0/46     140117  4       8854655042',
        '    srv-991        60  447452',
    ), lines(
        '    Uptime       Unit  Name    Port',
        '    ========= ======== ======= ================',
        '   active         50  94528',
        '   eth87         946  75',
        '   Te1/0/11   695513  623     3191404457',
    )], [
        [['Gi0/3', '1609595', '281667', '8188055340'], ['eth38', '9802623', '3875'], ['Te1/0/23', '566329', '898363', '4355559258'], ['Gi0/24', '6691139', '299623'], ['trunk', '8', '34', '8996226297'], ['Gi0/46', '140117', '4', '8854655042'], ['srv-991', '60', '447452']],
        [['active', '50', '94528'], ['eth87', '946', '75'], ['Te1/0/11', '695513', '623', '3191404457']],
    ]],
];
for (const [name, texts, truth] of RIGHT_OF_ROWS) {
    test(`#692: an "=" table whose header and rule sit right of its rows reads every row, gate 1 passing, as on generate-core/66 (${name})`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named(texts));
        assert.equal(r.gate1.passed, true, fail);
        truth.forEach((rows, i) => assert.ok(readsAll(records(r.samples[i].output), rows), fail));
    }));
}

// One header over two "=" rules of other run lengths (r1008c M2, p/h.txt,
// fuzz case s1101-567). The first table's rows pair with its runs, the
// second's ("no link" under "In Octets") do not: judged apart, the first
// took the "=" reading and the second the header's cells, and read in
// one group "admin down", "not present" and "no link" were cut in two,
// gate 1 passing. Generate-core/66 is loud; the "-" and "~" twins read
// every row right. The tables under one header (its words at one place,
// whatever its indent or rule) take the "=" reading together or not at
// all.
const ONE_HEADER_TWO_RULES = rule => lines(
    'Next Hop  In Q Depth  Tx Bytes      Drops       In Octets',
    `${rule('=========')} ${rule('===========')} ${rule('=============')} ${rule('===========')} ${rule('=================')}`,
    'Te1/0/3   1738732830  Apr 28 05:54  9917071097  not present',
    'Te1/0/20  6903822087  Sep  2 22:11  540259675   admin down',
    'eth60     2207852944  Jun 19 18:06  9784018066  not present',
    '',
    'Next Hop  In Q Depth  Tx Bytes      Drops       In Octets',
    `${rule('========')}  ${rule('==========')}  ${rule('============')}  ${rule('==========')}  ${rule('===========')}`,
    'srv-829   7389079686  Nov 21 21:51  1174244381  no link',
    'standby   1245284740  Aug 22 01:59  5083047134  no link',
);
const ONE_HEADER_TWO_RULES_TRUTH = [
    ['Te1/0/3', '1738732830', 'Apr 28 05:54', '9917071097', 'not present'],
    ['Te1/0/20', '6903822087', 'Sep  2 22:11', '540259675', 'admin down'],
    ['eth60', '2207852944', 'Jun 19 18:06', '9784018066', 'not present'],
    ['srv-829', '7389079686', 'Nov 21 21:51', '1174244381', 'no link'],
    ['standby', '1245284740', 'Aug 22 01:59', '5083047134', 'no link'],
];

test('#692: one header over two "=" rules of other run lengths reads every row (or loud), s1101-567', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([ONE_HEADER_TWO_RULES(s => s)]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), ONE_HEADER_TWO_RULES_TRUTH), fail);
}));

test('#692: the same two tables in two samples read every row (or loud)', withEngine(async (t, bridge) => {
    const [a, b] = ONE_HEADER_TWO_RULES(s => s).split('\n\n');
    const { r, fail } = await check(bridge, named([a + '\n', b]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), ONE_HEADER_TWO_RULES_TRUTH.slice(0, 3)), fail);
    assert.ok(readsAll(records(r.samples[1].output), ONE_HEADER_TWO_RULES_TRUTH.slice(3)), fail);
}));

for (const ch of ['-', '~']) {
    test(`#692 twin: one header over two "${ch}" rules of other run lengths reads every row, gate 1 passing`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([ONE_HEADER_TWO_RULES(s => s.replace(/=/g, ch))]));
        assert.equal(r.gate1.passed, true, fail);
        assert.ok(readsAll(records(r.samples[0].output), ONE_HEADER_TWO_RULES_TRUTH), fail);
    }));
}

// The same header at two indents (r1008c S1, fuzz case s1111-172): the
// tables are judged together, each over all their rows shifted by the
// headers' indent difference, so they never part into an "=" reading
// and a header-cell one in one group.
test('#692: one header at two indents over "=" rules reads every row (or loud), s1111-172', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([lines(
        '  Proto   Total Rx Bytes    Last State Change   Total Rx Bytes2    Remote AS Number  Admin State',
        '  ======= ================= =================== ================== ================= ================',
        '    717   Sep 24 19:25      198.51.100.193      2575430175               7294184122   6090632488',
        '      5   Jun 11 12:35      198.51.100.237      5052677854               1272081796   4567813161',
        '      1   Jun  9 04:20      203.0.113.57        371447200                5716284387   5711953338',
        '',
        '   Proto   Total Rx Bytes    Last State Change   Total Rx Bytes2    Remote AS Number  Admin State',
        '   ======= ================= =================== ================== ================= ================',
        '  66325   Sep 28 16:39      192.0.2.37          5512599895                509355949   3302664382',
    )]));
    if (!r.gate1.passed) return;
    assert.ok(readsAll(records(r.samples[0].output), [
        ['717', 'Sep 24 19:25', '198.51.100.193', '2575430175', '7294184122', '6090632488'],
        ['5', 'Jun 11 12:35', '198.51.100.237', '5052677854', '1272081796', '4567813161'],
        ['1', 'Jun  9 04:20', '203.0.113.57', '371447200', '5716284387', '5711953338'],
        ['66325', 'Sep 28 16:39', '192.0.2.37', '5512599895', '509355949', '3302664382'],
    ]), fail);
}));

// ---- Review r1008d (#692 round 7). ----

// A padded date in the column the header and rule moved over (r1008d M1,
// p/m3.txt, fuzz cases s115-467, s105-193, s114-617 and s114-952: header
// and rule 3 right of the rows). "Jun" lies under no run; it took in
// "1 04:35" across the padding, as "Sep 10 07:34" runs one value over that
// gap, and the value so built reached the run, so the header took the "="
// reading and gate 1 failed. A value built that way must start under a
// run too. Generate-core/66 reads each right, gate 1 passing; no header
// word has a digit, so it is no lucky right (the "-" twins are loud on
// both).
const PADDED_RIGHT_OF_ROWS = [
    ['p/m3', lines(
        '   Port       Next Hop',
        '   ========   =====================',
        'srv-434    Jun  1 04:35',
        'srv-799    Sep 10 07:34',
    ), [
        ['srv-434', 'Jun  1 04:35'],
        ['srv-799', 'Sep 10 07:34'],
    ]],
    ['s115-467', lines(
        '   Port       Next Hop',
        '   ========   =====================',
        'srv-434    Jun  1 04:35',
        'srv-799    Sep 10 07:34',
        'srv-723    Feb 26 16:04',
        'Gi0/14     Feb 11 23:19',
        'Te1/0/16   May  2 17:34',
    ), [
        ['srv-434', 'Jun  1 04:35'],
        ['srv-799', 'Sep 10 07:34'],
        ['srv-723', 'Feb 26 16:04'],
        ['Gi0/14', 'Feb 11 23:19'],
        ['Te1/0/16', 'May  2 17:34'],
    ]],
    ['s105-193', lines(
        '          Vlan    Oper Status      Errs      Uptime',
        '       =======    =============    =======   ======',
        '    8036548    203.0.113.18     62d10h    Jul  1 04:15',
        '      93313    203.0.113.238    16d10h    Apr 27 16:00',
        '     281797    192.0.2.170      74d4h     May 21 19:05',
        '    7768174    203.0.113.74     4:42:46   Feb  7 19:35',
        '    3619831    192.0.2.139      39d4h     Apr 12 04:06',
    ), [
        ['8036548', '203.0.113.18', '62d10h', 'Jul  1 04:15'],
        ['93313', '203.0.113.238', '16d10h', 'Apr 27 16:00'],
        ['281797', '192.0.2.170', '74d4h', 'May 21 19:05'],
        ['7768174', '203.0.113.74', '4:42:46', 'Feb  7 19:35'],
        ['3619831', '192.0.2.139', '39d4h', 'Apr 12 04:06'],
    ]],
    ['s114-617', lines(
        '   Card Type        Local Addr',
        '   ==============   ==========',
        '198.51.100.193   Jan  1 22:15',
        '198.51.100.66    Mar 17 05:52',
        '198.51.100.59    Nov 21 18:34',
    ), [
        ['198.51.100.193', 'Jan  1 22:15'],
        ['198.51.100.66', 'Mar 17 05:52'],
        ['198.51.100.59', 'Nov 21 18:34'],
    ]],
    ['s114-952', lines(
        '   Slot             Index',
        '   ==============   ==============',
        '192.0.2.177      Jun  9',
        '198.51.100.113   Jul 23 02:52',
        '203.0.113.79     to core sw two',
        '192.0.2.135      Aug 18 11:39',
        '192.0.2.234      Jan  8 08:00',
    ), [
        ['192.0.2.177', 'Jun  9'],
        ['198.51.100.113', 'Jul 23 02:52'],
        ['203.0.113.79', 'to core sw two'],
        ['192.0.2.135', 'Aug 18 11:39'],
        ['192.0.2.234', 'Jan  8 08:00'],
    ]],
];
for (const [name, text, truth] of PADDED_RIGHT_OF_ROWS) {
    test(`#692: an "=" table whose header and rule sit right of its rows, a padded date in the moved column, reads every row, gate 1 passing, as on generate-core/66 (${name})`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([text]));
        assert.equal(r.gate1.passed, true, fail);
        assert.ok(readsAll(records(r.samples[0].output), truth), fail);
    }));
}

// The other side of that join (r1008d S1): a padded date whose first piece
// starts under its run and whose rest lies past it ("Sat Jun" under
// "Up Since", "7 14:42" past the run's end), the next row's "Fri May 23
// 09:11" running one value across the padding. The pieces are one value
// under the run, so the "=" rule marks the columns and every row reads
// right, as its "-" and "~" twins do. Generate-core/66 cuts "Up Since" in
// two and fails gate 1; so would a check that took each piece alone.
const UP_SINCE = rule => lines(
    'Port      Peer           Up Since',
    `${rule('========')}  ${rule('=============')}  ${rule('========')}`,
    'Gi0/1     192.0.2.10     Sat Jun  7 14:42',
    'Gi0/2     192.0.2.11     Fri May 23 09:11',
    'Te1/0/3   198.51.100.7   Mon Jun  2 01:05',
);
const UP_SINCE_TRUTH = [
    ['Gi0/1', '192.0.2.10', 'Sat Jun  7 14:42'],
    ['Gi0/2', '192.0.2.11', 'Fri May 23 09:11'],
    ['Te1/0/3', '198.51.100.7', 'Mon Jun  2 01:05'],
];
for (const ch of ['=', '-', '~']) {
    test(`#692: a padded date starting under its "${ch}" run and running past it reads whole, gate 1 passing`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([UP_SINCE(s => s.replace(/=/g, ch))]));
        assert.equal(r.gate1.passed, true, fail);
        assert.ok(readsAll(records(r.samples[0].output), UP_SINCE_TRUTH), fail);
    }));
}

// A header indented with a tab groups only with the same line (r1008d S2).
// The tab-indented table pairs with its "=" runs and reads right; the
// same words at four spaces sit right of their rows ("Gi0/8" under no
// run) and keep the generate-core/66 reading, also right. Grouped as if
// the tab were one space, the second table's rows would veto the first's
// "=" reading and cut "Up Since" in two, failing gate 1.
test('#692: a header indented with a tab takes the "=" reading apart from the same words indented with spaces', withEngine(async (t, bridge) => {
    const tabbed = UP_SINCE(s => s).split('\n').filter(Boolean).map(l => '\t' + l).join('\n') + '\n';
    const { r, fail } = await check(bridge, named([tabbed, lines(
        '    Port      Peer           Up Since',
        '    ========  =============  ========',
        ' Gi0/8     192.0.2.20     never',
        ' Gi0/9     192.0.2.21     never',
    )]));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(readsAll(records(r.samples[0].output), UP_SINCE_TRUTH), fail);
    assert.ok(readsAll(records(r.samples[1].output), [['Gi0/8', '192.0.2.20', 'never'], ['Gi0/9', '192.0.2.21', 'never']]), fail);
}));

// ---- Review r1008e (#692 round 8). ----

// A header and rule 2 to 4 columns right of their rows, a padded or
// multi-word value starting before its run and running into it (r1008e
// M1, p/m1.txt and fuzz cases s5006-942, s5012-31, s5020-740, s5028-206,
// s5038-850 and s5040-509). "18 days" starts two columns before the
// "Owner" run and overlaps it, so the value built across the padding,
// "18 days  6:31", passed as starting under a run; but the "=" reading
// cuts at the run's start, the row fell in doubt and gate 1 failed. A
// value built across padding, or of more than one word, must start inside
// a run. Generate-core/66 reads each right, gate 1 passing. "Mtu7" in
// s5038-850 has a digit, so that one may be a lucky right; it is kept as
// a test all the same.
const STARTS_BEFORE_RUN = [
    ['p/m1', [lines(
        '      Port     Owner',
        '      =======  ===============',
        '    eth5     18 days  6:31',
        '    srv-424  155 days 18:49',
    )], [
        ['eth5', '18 days  6:31'],
        ['srv-424', '155 days 18:49'],
    ]],
    ['s5006-942', [lines(
        '          Last Change       Admin State',
        '          =============     ==============',
        '      198.51.100.147    May 18 2024 17:41',
        '      198.51.100.136    Feb 10 2023 15:06',
        '      198.51.100.64     Wed Feb 15 11:47:08 2016',
        '      192.0.2.67        Oct 22 12:11',
        '      203.0.113.242     Fri Jul  7 19:22:56 2017',
    )], [
        ['198.51.100.147', 'May 18 2024 17:41'],
        ['198.51.100.136', 'Feb 10 2023 15:06'],
        ['198.51.100.64', 'Wed Feb 15 11:47:08 2016'],
        ['192.0.2.67', 'Oct 22 12:11'],
        ['203.0.113.242', 'Fri Jul  7 19:22:56 2017'],
    ]],
    ['s5012-31', [lines(
        '      Drops    Owner',
        '      =======  ===============',
        '    down     19:45:50',
        '    eth5     18 days  6:31',
        '    srv-424  155 days 18:49',
        '    srv-640  391 days 23:09',
        '    srv-577  6w5d',
    )], [
        ['down', '19:45:50'],
        ['eth5', '18 days  6:31'],
        ['srv-424', '155 days 18:49'],
        ['srv-640', '391 days 23:09'],
        ['srv-577', '6w5d'],
    ]],
    ['s5020-740', [lines(
        '      Link Mode       Index             Drops',
        '    ================ ================= ===============',
        '    192.0.2.254     learned via peer  167 days 17:16',
        '    203.0.113.178   a b               94 days  0:03',
        '    198.51.100.21   full duplex       8w2d',
        '    198.51.100.224  a b               122 days 18:31',
    )], [
        ['192.0.2.254', 'learned via peer', '167 days 17:16'],
        ['203.0.113.178', 'a b', '94 days  0:03'],
        ['198.51.100.21', 'full duplex', '8w2d'],
        ['198.51.100.224', 'a b', '122 days 18:31'],
    ]],
    // No padding here: "a b c d e" is one value of several words, starting
    // one column before the "Hop" run.
    ['s5028-206', [lines(
        '      Descr      Hop         Local Boot Time    Cost                Status',
        '      ========= ===========  ================  ==================   =======',
        '    Te1/0/18   Te1/0/19    a b                not present            233',
        '    eth50      trunk       full duplex        admin down',
        '    Te1/0/17   Te1/0/13    not present        learned via peer    930873',
        '    Gi0/36     a b c d e   not present        not present',
    )], [
        ['Te1/0/18', 'Te1/0/19', 'a b', 'not present', '233'],
        ['eth50', 'trunk', 'full duplex', 'admin down'],
        ['Te1/0/17', 'Te1/0/13', 'not present', 'learned via peer', '930873'],
        ['Gi0/36', 'a b c d e', 'not present', 'not present'],
    ]],
    ['s5038-850', [lines(
        '         Mtu      Mtu7     Up Time',
        '         =====    =====    ==========',
        '      Gi0/41   4:39:50  Feb 15  2011',
        '      Te1/0/7  2w1d     Oct 23 2016 11:52',
        '      Te1/0/6  52 days  May 12  2012',
        '      eth93    8w2d     Fri Dec 23 22:53:42 2023',
    )], [
        ['Gi0/41', '4:39:50', 'Feb 15  2011'],
        ['Te1/0/7', '2w1d', 'Oct 23 2016 11:52'],
        ['Te1/0/6', '52 days', 'May 12  2012'],
        ['eth93', '8w2d', 'Fri Dec 23 22:53:42 2023'],
    ]],
    ['s5040-509', [lines(
        '       Area      Tx Bytes',
        '       =======   ========',
        '    Te1/0/20  60d 13h 16m',
        '    alpha     56 days  7:06',
        '    Te1/0/7   96 days',
    ), lines(
        '       Area      Tx Bytes',
        '       =======   ========',
        '    srv-297   10:34:39',
        '    mgmt      5 days',
        '    srv-16    1:48:24',
    )], [
        ['Te1/0/20', '60d 13h 16m'],
        ['alpha', '56 days  7:06'],
        ['Te1/0/7', '96 days'],
        ['srv-297', '10:34:39'],
        ['mgmt', '5 days'],
        ['srv-16', '1:48:24'],
    ]],
];
for (const [name, texts, truth] of STARTS_BEFORE_RUN) {
    test(`#692: an "=" table whose header and rule sit right of its rows, a padded or multi-word value starting before its run, reads every row, gate 1 passing, as on generate-core/66 (${name})`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named(texts));
        assert.equal(r.gate1.passed, true, fail);
        assert.ok(readsAll(r.samples.flatMap(s => records(s.output)), truth), fail);
    }));
}

// ---- Review r1008f (#692 round 9). ----

// The other side of r1008e's check (r1008f S1): a one-word value that is
// not joined across padding need only overlap its run, not start inside
// it. "1234567" right-aligned under "Count" starts one column before its
// run, and "core-sw-01" under "Owner" overflows one column left of its
// run; each still pairs, so the "=" rule marks the columns and "Time
// Stamp" over its padded dates reads whole, as under "-" and "~".
// Generate-core/66 cuts "Time Stamp" in two and fails gate 1 on the "="
// form; so would a check that every value start inside a run.
const ONE_WORD_LEFT_OF_RUN = [
    ['right-aligned count', rule => lines(
        'Commit   Count    Time Stamp',
        `${rule('======')}   ${rule('======')}   ${rule('========================')}`,
        'a1b2c3       12   Tue Jun  7 14:42:19 2016',
        'e5f6a7  1234567   Wed May 25 13:43:18 2016',
        'c9d0e1      345   Mon Jun  6 09:01:55 2016',
    ), [
        ['a1b2c3', '12', 'Tue Jun  7 14:42:19 2016'],
        ['e5f6a7', '1234567', 'Wed May 25 13:43:18 2016'],
        ['c9d0e1', '345', 'Mon Jun  6 09:01:55 2016'],
    ]],
    ['value overflowing left', rule => lines(
        'Port      Owner         Time Stamp',
        `${rule('======')}    ${rule('==========')}    ${rule('========================')}`,
        'eth5      srv-424       Tue Jun  7 14:42:19 2016',
        'Gi0/1    core-sw-01     Wed May 25 13:43:18 2016',
        'eth22     gw-1          Mon Jun  6 09:01:55 2016',
    ), [
        ['eth5', 'srv-424', 'Tue Jun  7 14:42:19 2016'],
        ['Gi0/1', 'core-sw-01', 'Wed May 25 13:43:18 2016'],
        ['eth22', 'gw-1', 'Mon Jun  6 09:01:55 2016'],
    ]],
];
for (const [name, text, truth] of ONE_WORD_LEFT_OF_RUN) {
    for (const ch of ['=', '-', '~']) {
        test(`#692: a one-word value starting left of its "${ch}" run still pairs, padded dates read whole, gate 1 passing (${name})`, withEngine(async (t, bridge) => {
            const { r, fail } = await check(bridge, named([text(s => s.replace(/=/g, ch))]));
            assert.equal(r.gate1.passed, true, fail);
            assert.ok(readsAll(records(r.samples[0].output), truth), fail);
        }));
    }
}
