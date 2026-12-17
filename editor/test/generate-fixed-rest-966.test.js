// Tests for the fixed-width leftovers of #966 and #923: a rule whose dash
// runs meet at "+" is read as before, the shapes the reviews of #968 found
// read right or loud as on base (#923 item 1, not done); a second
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
//
// Generate doesn't read a "+" rule's runs as columns (#966 round 10b):
// the reading was kept only where every column was pinned with column(),
// which reads a value by its header word's cell, not the rule's run, and
// no input tested kept it, so it was taken out. Each test below is a
// shape a review of #968 found the reading got wrong: each reads right or
// stays loud, as on base. The notes keep what the reading did.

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

test('#923.1 show module under a "+" rule: Card Type, Model and Serial No. read right, as before', withEngine(async (t, bridge) => {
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

// Header words centred over the "+" runs ("Mod" over "-----", values at
// the run's start): read by the header alone, "Mod" and "Ports" sit over
// no value of their own, and the table was read twice and loud (#923
// item 1, review r968d). The rule gives each its column, but the engine's
// column() check reads a value by its header word's cell, not the rule's
// run, and "1" sits left of "Mod": the table can't be pinned, so it stays
// loud, as before (review r968h M1). The right reading is kept as a known
// limit.
const CENTRED_ROW = (a, b, c, d) => (a.padEnd(6) + b.padEnd(8) + c.padEnd(21) + d).replace(/\s+$/, '') + '\n';
const CENTRED_HEAD = '  Mod   Ports       Card Type          Model\n-----+-------+--------------------+---------\n';
const CENTRED = [
    CENTRED_HEAD + CENTRED_ROW('1', '48', 'Gig Ethernet x48', 'WS-X6748') + CENTRED_ROW('2', '16', 'Ten Gig Module', 'WS-X6816') + CENTRED_ROW('3', '2', 'Supervisor Engine', 'WS-SUP720'),
    CENTRED_HEAD + CENTRED_ROW('4', '24', 'Fiber Module', 'WS-X6724'),
];

test('#923.1 header words centred over a "+" rule\'s runs: loud, as before', withEngine(async (t, bridge) => {
    const samples = named(CENTRED);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
}));

test('#923.1 known limit: header words centred over a "+" rule\'s runs, each run a column, read right', { todo: 'column() reads by the header word\'s cell, not the rule\'s run (review r968h M1)' }, withEngine(async (t, bridge) => {
    const samples = named(CENTRED);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const unseen = CENTRED_HEAD + CENTRED_ROW('5', '8', 'Service Module', 'WS-SVC2') + CENTRED_ROW('6', '48', 'Gig Ethernet x48', 'WS-X6748');
    const recs = await parse(bridge, tpl, unseen);
    assert.deepEqual(recs.map(x => [x.mod, x.ports, x.card_type, x.model]), [
        [5, 8, 'Service Module', 'WS-SVC2'],
        [6, 48, 'Gig Ethernet x48', 'WS-X6748'],
    ], fail);
}));

// A "+"-ruled table with a line of its block read outside its group: the
// "*  777" row is fixed text of a group of its own and the "  2000" row,
// one space less indented, a row under it. The rule names the last column
// "ports", which the header alone can't (a doubt, loud), but those two
// rows stay misread: the template is read without the "+" reading, as
// before, and stays loud (review r968d M1).
const MAC_PLUS = lines(
    '  vlan   mac address     type    learn     age              ports',
    '------+----------------+--------+-----+----------+--------------------------',
    '   666  0200.0000.0001   dynamic  Yes       1200   Te1/30',
    '   666  0200.0000.0002   dynamic  Yes          0   Po3',
    '*  777  0000.0200.0003    static  No           -   Router',
    '   664  0200.0000.0004   dynamic  Yes        180   Po6',
    '  2000  0200.0000.0005   dynamic  Yes        300   Te3/20',
);

test('#923.1 a "+"-ruled table with a line of its block read by another group: loud, as before', withEngine(async (t, bridge) => {
    const samples = named([MAC_PLUS]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), fail);
}));

// The table's rows go on past a blank line (or a line of spaces, or a
// repeated header): the block the "+" reading must be read by the
// table's group in runs to the sample's end, not to the blank line, and
// every part of it under a "+" rule (the header printed again too) must
// be read by the one group. The rows past it, read by another group, kept
// the "+" build with gate 1 passing while they were misread (review r968e
// M1).
const MAC_ROWS = MAC_PLUS.split('\n');
const [MAC_R1, MAC_R2, MAC_ST, MAC_R4, MAC_R5] = [2, 3, 4, 5, 6].map(i => MAC_ROWS[i]);
const MAC_HEAD = MAC_ROWS.slice(0, 2);
const NOSTAR_HEAD = [
    '   vlan  mac address       ports     cost   age               learn',
    '--------+-----------------+---------+------+-------+-----------------',
];
const BLANK_SPLIT = {
    'a blank line': [lines(...MAC_HEAD, MAC_R1, MAC_R2, MAC_R4, '', MAC_ST, MAC_R5)],
    'a line of spaces': [lines(...MAC_HEAD, MAC_R1, MAC_R2, MAC_R4, '   ', MAC_ST, MAC_R5)],
    'a blank line and the header again': [lines(...MAC_HEAD, MAC_R1, MAC_R2, MAC_R4, '', ...MAC_HEAD, MAC_ST, MAC_R5, '   665  0200.0000.0006   dynamic  Yes         60   Gi0/7')],
    'a blank line, no flag': [
        lines(...NOSTAR_HEAD, '    793  0200.0000.00a3    Te1/21    41948  91849   No', '    341  0200.0000.00a4    Te1/28    36661  31486   Yes', '', '   1728  0200.0000.00a5    Gi0/14    80577  68596   No'),
        lines(...NOSTAR_HEAD, '     86  0200.0000.00a6    Po24      51700  84794   Yes', '    634  0200.0000.00a7    Po40      61626  93574   Yes', '    401  0200.0000.00a8    Te1/40    75299  47893   No', '', '    928  0200.0000.00a9    Te1/27    57618  43169   Yes'),
    ],
    'the header printed again (both its rows one group)': [lines(
        '   vlan   mac address     speed                      type',
        '---------+---------------+--------+-------------------------',
        '    209   0200.0000.00a2  auto     static',
        '    330   0200.0000.00a3  auto     dynamic',
        '',
        '   vlan   mac address     speed                      type',
        '---------+---------------+--------+-------------------------',
        '*    95   0200.0000.00a4  auto     static',
        '   3495   0200.0000.00a5  full     dynamic',
        '',
    )],
};

for (const [what, texts] of Object.entries(BLANK_SPLIT)) {
    test(`#923.1 a "+"-ruled table's rows past ${what}, read by another group: loud, as before`, withEngine(async (t, bridge) => {
        const samples = named(texts);
        const { tpl, r, fail } = await check(bridge, samples);
        assert.equal(r.gate1.passed, false, fail);
        assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), fail);
    }));
}

// Round 8 kept the "+" reading only where every sample was the table alone:
// its header first, the "+" rule under it, then rows each read by the
// table's one group. A sample without the header, rows above it, a
// dash-only rule under a row, the header printed again over a rule one
// character wider, a second "+" table of the same positions: each kept
// the "+" build with gate 1 passing while rows were run together into
// one record (review r968f M1). They are read without it, loud, as
// before.
const MAC_H2 = [
    '   id   hw address      kind    sec       ttl              iface',
    '-----+-----------------+--------+-----+----------+--------------------------',
];
const NOT_ALONE = {
    'a second sample of rows without the header': [
        lines(...MAC_HEAD, MAC_R1, MAC_R2, MAC_R4),
        lines(MAC_ST, MAC_R5),
    ],
    'rows above the header': [lines(MAC_ST, MAC_R5, '', ...MAC_HEAD, MAC_R1, MAC_R2, MAC_R4)],
    'a dash-only rule under a row': [lines(...MAC_HEAD, MAC_R1, MAC_R2, MAC_R4, '', MAC_ST, MAC_HEAD[1].replace(/\+/g, '-'), MAC_R5)],
    'the header printed again over a rule one character wider': [lines(...MAC_HEAD, MAC_R1, MAC_R2, '', MAC_HEAD[0], MAC_HEAD[1] + '-', MAC_ST, MAC_R5)],
    'a second "+" table of the same positions': [lines(
        ...MAC_HEAD, MAC_R1, MAC_R2, MAC_R4, '',
        ...MAC_H2,
        '   10  0200.0000.00a1   remote   No       7200   Te1/1',
        '   11  0200.0000.00a2   remote   No        720   Te1/2',
    )],
};

for (const [what, texts] of Object.entries(NOT_ALONE)) {
    test(`#923.1 a "+"-ruled table with ${what}: loud, as before`, withEngine(async (t, bridge) => {
        const samples = named(texts);
        const { tpl, r, fail } = await check(bridge, samples);
        assert.equal(r.gate1.passed, false, fail);
    }));
}

// A "+" table alone whose sample rows leave a cell empty: the build
// without the "+" reading pins its columns (column()) and is loud; the
// "+" reading dropped the pins and passed gate 1, and an unseen row that
// leaves another cell empty was read with its values one column over
// (review r968g M1). A "+" table whose samples leave any cell empty is
// read without the "+" reading: loud, as before.
const MAC_SKIP_TYPE = '   667  0200.0000.0007            Yes        120   Po7';
const MAC_SKIP_LEARN = '   668  0200.0000.0008   dynamic             120   Po8';
const EMPTY_CELL = {
    'a row with no learn value (an unseen row with no type value)': [[lines(...MAC_HEAD, MAC_R1, MAC_SKIP_LEARN, MAC_R4)], lines(...MAC_HEAD, MAC_R1, MAC_SKIP_TYPE), 'type', '0200.0000.0007'],
    'a row with no type value (an unseen row with no learn value)': [[lines(...MAC_HEAD, MAC_R1, MAC_SKIP_TYPE, MAC_R4)], lines(...MAC_HEAD, MAC_R1, MAC_SKIP_LEARN), 'learn', '0200.0000.0008'],
};

for (const [what, [texts, unseen, empty, mac]] of Object.entries(EMPTY_CELL)) {
    test(`#923.1 a "+"-ruled table alone with ${what}: loud, as before`, withEngine(async (t, bridge) => {
        const samples = named(texts);
        const { tpl, r, fail } = await check(bridge, samples);
        assert.equal(r.gate1.passed, false, fail);
        // (Nor is the unseen row read with a value in its empty cell.)
        const recs = await parse(bridge, tpl, unseen);
        assert.ok(!recs.some(x => x.mac_address === mac && x[empty]), fail + '\n' + JSON.stringify(recs));
    }));
}

// Every sample row full, and an unseen row that leaves a cell empty with
// a later cell of more than one word (review r968h M1). Read by its "+"
// rule without column() pins, the row line read cells by word order:
// "158 ... full      spare lab" gave state "spare", description "lab",
// gate 1 passing. Round 10 kept the "+" reading only where every column
// of the table was pinned (the engine's column() check, by the header's
// cells); these can't be (a header word over no value of its own, or
// values in doubt), so they are read as before, and stay loud.
const DESC_HEAD = lines(
    '   vlan   mac address       speed   state                     description',
    '---------+-----------------+-------+--------+-------------------------------',
).replace(/\n$/, '');
const DESC39 = lines(DESC_HEAD,
    '    617   0200.0000.000b    full    up       spare printer',
    '    870   0200.0000.000c    auto    down     printer lab to',
    '   3771   0200.0000.000d    auto    up       old printer spare',
    '   3372   0200.0000.000e    auto    down     to uplink lab',
);
const PORTS_HEAD = lines(
    '  port        in errors   admin state   mode       description',
    '----------+-------------+-------------+----------+---------------------------',
).replace(/\n$/, '');
const PORTS = lines(PORTS_HEAD,
    '  Gi0/1            1200   up            trunk      uplink to core',
    '  Gi0/2               0   down          access     spare port',
    '  Gi0/3              17   up            access     printer in lab two',
);
const UW_HEAD = lines(
    '   vlan  mac address      mode                   state',
    '--------+----------------+---------+----------------------',
).replace(/\n$/, '');
const UW6 = [
    lines(UW_HEAD, '    752  0200.0000.008d   access    up', '    741  0200.0000.008e   access    up', '   3791  0200.0000.008f   access    down', '    641  0200.0000.0090   trunk     up', '   2980  0200.0000.0091   access    up'),
    lines(UW_HEAD, '    915  0200.0000.0092   access    up', '    363  0200.0000.0093   trunk     down', '    662  0200.0000.0094   access    up', '    866  0200.0000.0095   trunk     up', '    143  0200.0000.0096   trunk     up'),
    lines(UW_HEAD, '    668  0200.0000.0097   trunk     up', '    962  0200.0000.0098   trunk     up', '    515  0200.0000.0099   trunk     up', '    699  0200.0000.009a   access    up'),
];
// (The reviewer's unseen rows for these, r968h a/c4, c6, c8: round 9
// read them one column over with gate 1 passing. The template now fails
// gate 1 on the samples, so no reading of them is offered.)
const MULTI_WORD = {
    'desc39 (a state or speed left empty, a description of two words)': [DESC39],
    'desc_nomode / desc_nostate (a mode or admin state left empty, a description of three words)': [PORTS],
    'uw6 (a mode left empty, a state of two words)': UW6,
};

for (const [what, texts] of Object.entries(MULTI_WORD)) {
    test(`#923.1 a "+"-ruled table, samples full, unseen ${what}: loud, as before`, withEngine(async (t, bridge) => {
        const samples = named(texts);
        const { tpl, r, fail } = await check(bridge, samples);
        assert.equal(r.gate1.passed, false, fail);
    }));
}

// A "+"-ruled table alone, every sample row full, read with gate 1
// passing: round 10's pinned "+" build only added column() pins to the
// row lines (one group per pinned line), and lost an unseen row whose
// age, one digit shorter than the samples', sits under the header's gap
// and not its word "age". Read as before, that row is read (r968h M1
// follow-up, plus10 ue+uw+two+cen #1).
const AGE_HEAD = lines(
    '   vlan      mac address      learn      type        flaps          age',
    '----------+-----------------+---------+-----------+------------+-------------',
).replace(/\n$/, '');
const AGE = [lines(AGE_HEAD,
    '     50    0200.0000.0089    Yes       dynamic     53713              75055',
    '    308    0200.0000.008a    No        dynamic     70175              59796',
    '     59    0200.0000.008b    No        dynamic     17954              18932',
    '    400    0200.0000.008c    No        dynamic     2884               26844',
)];
const AGE_UNSEEN = lines(AGE_HEAD,
    '    971    0200.0000.0095    Yes       dynamic     53210              55899',
    '    324    0200.0000.0098    Yes       dynamic     54314               6286',
);

test('#923.1 a "+"-ruled table read with gate 1 passing: an unseen narrower value is read, as before', withEngine(async (t, bridge) => {
    const samples = named(AGE);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    assert.doesNotMatch(tpl, /column\(/, fail);
    const recs = await parse(bridge, tpl, AGE_UNSEEN);
    assert.deepEqual(recs.find(x => x.vlan === 324), { vlan: 324, mac_address: '0200.0000.0098', learn: 'Yes', type: 'dynamic', flaps: 54314, age: 6286 }, fail);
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

// (Known limit since #966 round 12: a header of two lines is not read as
// one. Taking it made unseen rows with an empty or wider cell silent where
// base was loud, and shifted tab-led rows a column, review r968j.)
test('#923.6 known limit: NX-OS interface brief: "Interface ... Ch #" is the header\'s second line, not a row', { todo: 'a header of two lines is read as on base; no positions-only rule keeps it sound (review r968j)' }, withEngine(async (t, bridge) => {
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

// --- #966 round 3 (review r968b) ---

// A table whose header is indented with eight spaces and its rows with a
// tab (a header copy among the rows): read right as written. Read by
// indent width, each line was written both ways, the rows on two
// template lines whose values were typed by their characters, so a new
// row ("e24", "Gi0/32") was lost and integers became strings.
const WIDTH_CASES = {
    'a two-digit interface column': {
        samples: [
            '        Interface  Errors       Peer            Cost\n\t6/14           92\t975006             7\n\t1/15           62\t42\t\t  81\n        Interface  Errors       Peer            Cost\n\t0/16         3500    \t277787\t\t  78\n',
            '        Interface  Errors       Peer            Cost\n\t6/17\t      209      \t821                7\n\t0/18       948602\t391\t\t   4\n        Interface  Errors       Peer            Cost\n\t1/19        64341      \t38\t\t   6\n\t0/20\t\t3\t923033            57\n',
        ],
        unseen: '        Interface  Errors       Peer            Cost\n\t1/21\t\t5\t3                  4\n\t6/22\t     5054\t277203\t\t  54\n        Interface  Errors       Peer            Cost\n\t0/23         1884   \t182187\t\t  98\n\te24        834677   \t165                9\n\t0/25          845\t65746              6\n\t0/26\t    28776   \t634513\t\t  53\n',
        rows: 6,
    },
    'a mode column of lower-case names': {
        samples: [
            '        Mode            Cost    Vlan\n\t-0/0/26\t\t886\t  67\n\tnet1/27\t\t279       56\n        Mode            Cost    Vlan\n\txxxxe28\t\t2\t   8\n\txxe29\t\t26        55\n',
        ],
        unseen: '        Mode            Cost    Vlan\n\te1/0/30\t\t4\t   2\n\t-0/0/31      \t268        5\n        Mode            Cost    Vlan\n\tGi0/32\t\t829        2\n\txxe33         \t2          2\n\tnet1/34\t\t4          9\n\tnet1/35\t\t3          7\n',
        rows: 6,
    },
    'a duplex column of names led by "xxxx"': {
        samples: [
            '        Duplex          Name     Errors   MTU    Flaps\n\txxxxGi0/30\t  97\t 3        4         34\n\txxxxxe-0/0/31    856\t 2392     72\t     3\n        Duplex          Name     Errors   MTU    Flaps\n\txxxxTe1/0/32\t   3     7        7          9\n\txxxxPo6/33       293     695930   62         3\n',
            '        Duplex          Name     Errors   MTU    Flaps\n\txxxxxxxxxe34      57     412      60        94\n\txxxxxxPo6/35\t 978     99798    1          5\n',
        ],
        unseen: '        Duplex          Name     Errors   MTU    Flaps\n\txxxxxxxxe36       51\t 77623\t  8          3\n\txxxxTe1/0/37      69     608      5          3\n        Duplex          Name     Errors   MTU    Flaps\n\txxxxxxPo6/38\t 184     8        136\t    75\n\txxxTe1/0/39\t 807\t 16310    7          9\n\txxxxxxxGi0/40      1     12933    7         99\n\txxxxPo6/41         1     739\t  811       68\n',
        rows: 6,
    },
};

for (const [name, c] of Object.entries(WIDTH_CASES)) {
    test(`#966 round 3: a space-indented header over tab-indented rows, ${name}: read as written, every new row read, integers kept`, withEngine(async (t, bridge) => {
        const samples = named(c.samples);
        const { tpl, r, fail } = await check(bridge, samples);
        assert.ok(r.gate1.passed, fail);
        assert.equal(tpl, gc._internal.heuristicBefore(samples), 'the build as written');
        const recs = await parse(bridge, tpl, c.unseen);
        assert.equal(recs.length, c.rows, fail);
        assert.ok(recs.every(x => Object.values(x).filter(v => typeof v === 'number').length >= 2), `integers stay integers\n${JSON.stringify(recs)}\n${fail}`);
    }));
}

// The same shape whose rows mix a tab and eight spaces: the build as
// written reads the rows of each indent apart, loud, as before #966.
// Indents are never grouped by width (#966 round 5): read so, a template
// line matched a row under either indent, and a line of another block
// written with the header's indent was read as a row with gate 1 passing.
const W_HEAD = '        Port    Status  Speed   Vlan';
const W_FULL = lines(W_HEAD, '\tGi0/1   up      1000    10', '\tGi0/2   down    100     20', '        Gi0/3   up      10      30');

test('#966 round 5: a space-indented header over rows indented with a tab and with eight spaces: loud, as before', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([W_FULL]));
    assert.equal(r.gate1.passed, false, fail);
}));

// Rows all full in the samples, some indented with a tab, some with eight
// spaces, under a header indented with eight spaces. Read by width, gate
// 1 passed and a new row with its last cell empty ("0/29  1") was read by
// no template line. Read as written it is loud, and stays loud on every
// re-check, whatever other samples were checked in between (#966 round 5:
// the doubts a re-check reads are rebuilt from the samples when the cache
// of 8 has let them go).
const LEAD_ROW = [
    '        Name    Status          Vlan\n\txe20         3          disabled\n\t1/21         7          enabled\n',
    '        Name    Status          Vlan\n\t0/22         7          enabled\n        1/23         1          disabled\n',
];
test('#966 round 5: full rows of mixed indents: loud, and loud again on a re-check after the doubt cache let them go', withEngine(async (t, bridge) => {
    const samples = named(LEAD_ROW);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    // (Nine other sample sets through positionDoubts: more than the cache holds.)
    for (let i = 0; i < 9; i++) gc.positionDoubts(named([LEAD_ROW[i % 2].slice(0, LEAD_ROW[i % 2].length - 1 - i)]));
    const again = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    assert.equal(again.gate1.passed, false, JSON.stringify(again.gate1.failures));
    assert.deepEqual(again.gate1.failures.map(f => f.rule), r.gate1.failures.map(f => f.rule), fail);
}));

// A second block after a tab-indented table under a header indented with
// eight spaces, its lines indented with eight spaces (review r968c M2).
// Read by width, the rows' template line matched an eight-space line too:
// an unseen "slot3  bad  6  3" was read as a port, and a headed second
// table's rows were read into the ports, gate 1 passing. Read as written
// (#966 round 5), as before.
const S8_H = '        Port    Status  Speed   Vlan\n';
const S8_P = S8_H + '\tGi0/1   up      1000    10\n\tGi0/2   down    100     20\n';
const S8_U = S8_H + '\tGi0/7   up      10      30\n';

test('#966 round 5: an unseen eight-space line after a blank, under a tab-indented table, is not read as a row', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named([S8_P]));
    assert.equal(r.gate1.passed, true, fail);
    const recs = await parse(bridge, tpl, S8_U + '\n        slot3   bad     6       3\n');
    assert.deepEqual(recs.map(x => x.port), ['Gi0/7'], `${JSON.stringify(recs)}\n${fail}`);
}));

for (const [name, samples] of Object.entries({
    'one sample': [S8_P + '\n        Slot    State   Cpu     Mem\n        slot1   ok      4       2\n'],
    'two samples': [S8_P + '\n        Slot    State   Cpu     Mem\n        slot1   ok      4       2\n', S8_H + '\tGi0/3   up      10      30\n\n        Slot    State   Cpu     Mem\n        slot2   ok      4       2\n        slot5   ok      4       2\n'],
})) {
    test(`#966 round 5: a headed second table indented with eight spaces after a tab-indented table (${name}): its rows are its own`, withEngine(async (t, bridge) => {
        const { tpl, r, fail } = await check(bridge, named(samples));
        assert.equal(r.gate1.passed, true, fail);
        const recs = await parse(bridge, tpl, S8_U + '\n        Slot    State   Cpu     Mem\n        slot3   bad     6       3\n        slot4   ok      1       1\n');
        const slots = recs.filter(x => Object.values(x).some(v => /^slot\d$/.test(v)));
        assert.deepEqual(slots, [{ slot: 'slot3', state: 'bad', cpu: 6, mem: 3 }, { slot: 'slot4', state: 'ok', cpu: 1, mem: 1 }], `${JSON.stringify(recs)}\n${fail}`);
    }));
}

// A row of words (no digit) right under a header, a rule under it: a row,
// not the header's second line (it has a cell under each header word).
const WORD_ROW = lines(
    'Interface    Status      Speed       Errors',
    'mgmt         admin-dn    auto        none',
    '---------    ------      -----       ------',
    'Gi0/1            up       1000            0',
    'Gi0/2          down        100           12',
    'Gi0/3            up         10            7',
);
const WORD_ROW_NEW = lines(
    'Interface    Status      Speed       Errors',
    'oob          up          full        crc',
    '---------    ------      -----       ------',
    'Gi0/9            up       1000            4',
);

test('#966 round 3: a row of words with a rule under it is a row, not a second header line', withEngine(async (t, bridge) => {
    const samples = named([WORD_ROW]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    assert.ok(!/interface_mgmt|status_admin/.test(tpl), fail);
    const recs = await parse(bridge, tpl, WORD_ROW);
    assert.ok(recs.some(x => Object.values(x).includes('mgmt') && Object.values(x).includes('admin-dn')), `mgmt is a record\n${fail}`);
    const more = await parse(bridge, tpl, WORD_ROW_NEW);
    assert.ok(more.some(x => Object.values(x).includes('oob')), `oob is a record\n${JSON.stringify(more)}\n${fail}`);
}));

// A "+" rule whose run lies under two header words ("Status   Speed"),
// each row filling one of them: read by the header, as before.
const PLUS_TWO = lines(
    'Port      Status   Speed    Vlan',
    '---------+----------------+------',
    'Gi0/1     up                10',
    'Gi0/2              100      20',
    'Gi0/3     down              30',
);

test('#966 round 3: a "+" rule run under two header words is read by the header', withEngine(async (t, bridge) => {
    const samples = named([PLUS_TWO]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    assert.ok(!/status_speed/.test(tpl), fail);
    assert.match(tpl, /column\("Status"\)/, fail);
    assert.match(tpl, /column\("Speed"\)/, fail);
}));

// NX-OS: a one-row table whose header's second line is one word
// ("Interface") over a rule: the row's values are read, under the header.
// (Known limit since #966 round 12: the one-word second line is read as
// on base, review r968j.)
const BRIEF_PO = lines(
    '--------------------------------------------------------------------------------',
    'Ethernet      VLAN   Type Mode   Status  Reason                   Speed     Port',
    'Interface                                                                   Ch #',
    '--------------------------------------------------------------------------------',
    'Eth1/1        401     eth  access down    Link not connected         auto(D) --',
    'Eth1/2        401     eth  access up      none                       1000(D) --',
    'Eth1/3        402     eth  trunk  up      none                       1000(D) 10',
    '',
    '--------------------------------------------------------------------------------',
    'Port-channel VLAN    Type Mode   Status  Reason                    Speed   Protocol',
    'Interface',
    '--------------------------------------------------------------------------------',
    'Po100        --      eth  routed down    No operational members      auto(I)  lacp',
    '',
);

test('#966 round 3 known limit: NX-OS one-row port-channel table under a two-line header: its values are read', { todo: 'a one-word second header line is read as on base; no positions-only rule keeps it sound (review r968j)' }, withEngine(async (t, bridge) => {
    const samples = named([BRIEF_PO]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const recs = await parse(bridge, tpl, BRIEF_PO);
    const po = recs.find(x => Object.values(x).includes('Po100'));
    assert.ok(po, fail);
    const vals = Object.values(po);
    for (const v of ['routed', 'down', 'No operational members', 'auto(I)', 'lacp']) assert.ok(vals.includes(v), `${v} read\n${JSON.stringify(po)}\n${fail}`);
}));

// --- #966 round 11 (review r968i) ---
//
// The tab reading was kept a paragraph at a time in rounds 4-10b: a
// tabbed line it couldn't place had its paragraph read as written, and
// the other paragraphs kept the reading. Two shapes went silent that way,
// so the reading is again kept or dropped for the whole input, as on
// base. Each test asserts right or loud: gate 1 fails, or every unseen
// row named reads as written.

/**
 * rightOrLoud asserts that samples give a template that fails gate 1, or
 * reads each record of want (its fields by header name) from unseen as
 * written: the record holding its first value holds every field of it.
 */
async function rightOrLoud(bridge, texts, unseen, want) {
    const samples = named(texts);
    const { tpl, r, fail } = await check(bridge, samples);
    if (!r.gate1.passed) return 'loud';
    const recs = await parse(bridge, tpl, unseen);
    for (const row of want) {
        const key = Object.values(row)[0];
        const rec = recs.find(x => Object.values(x).map(String).includes(key));
        assert.ok(rec, `${key} read\n${JSON.stringify(recs)}\n${fail}`);
        const got = Object.fromEntries(Object.entries(rec).filter(([, v]) => v !== '').map(([k, v]) => [k, String(v)]));
        assert.deepEqual(got, row, `${key}\n${fail}`);
    }
    return 'right';
}

// M1: rows led by a tab and a space ("\t ") under a header at the margin,
// a banner "<tab>Uptime<tab>3 days" above in a paragraph of its own. The
// banner turns the reading off for the whole input, as on base, and the
// table reads right. Kept for the table's paragraph alone, the tab indent
// was read by its width and every value went one column to the right
// (vlan="n12"), with gate 1 passing.
const R11_H = 'Name    Vlan    Errors  Status\n';
const r11Rows = (lead, rs) => rs.map(r => lead + r[0].padEnd(8) + r[1].padEnd(8) + r[2].padEnd(8) + r[3]).join('\n') + '\n';
const R11_A = [['n3', '631', 'up', '737'], ['n4', '858', 'down', '789']];
const R11_B = [['n7', '295', 'full', '100'], ['n8', '278', 'trunk', '926']];
const R11_U = [['n12', '441', 'access', '295'], ['n13', '88', 'trunk', '817']];
const R11_UW = R11_U.map(([name, vlan, errors, status]) => ({ name, vlan, errors, status }));

for (const [name, lead] of [['tab and a space', '\t '], ['tab and two spaces', '\t  ']]) {
    test(`#966 round 11: rows led by a ${name} under a header at the margin, a tabbed banner above: right or loud`, withEngine(async (t, bridge) => {
        const texts = ['\tUptime\t3 days\n\n' + R11_H + r11Rows(lead, R11_A), '\tUptime\t5 days\n\n' + R11_H + r11Rows(lead, R11_B)];
        const unseen = '\tUptime\t9 days\n\n' + R11_H + r11Rows(lead, R11_U);
        assert.equal(await rightOrLoud(bridge, texts, unseen, R11_UW), 'right');
    }));
}

// M2: two paragraphs, one read the same wrong way on base and with the
// reading (a header indented with a tab over rows at the margin; rows
// indented with two spaces under a header indented with eight), base loud
// through a double-match the reading of the other paragraph removed. The
// reading is kept for the whole input or not at all: loud, as on base.
const R11_N21 = {
    samples: [
        '\tPort\tSpeed   Vlan\tMode\nGi0/1\ttrunk   auto\ttrunk\nGi0/2\tauto    access\taccess\nGi0/3\tauto    full\taccess\n\nName\tSpeed\tType\tStatus\tVlan\nn4\tdown\tfull\taccess\tdown\nn5\taccess\ttrunk\ttrunk\tdown\nn6\tfull\tup\tauto\tauto\nn7\tdown\tauto\tauto\tfull\n',
        '\tPort\tSpeed   Vlan\tMode\nGi0/8\tfull    full\taccess\nGi0/9\tauto    up\tfull\nGi0/10\tup      trunk\tauto\nGi0/11\tfull    full\taccess\n\nName\tSpeed\tType\tStatus\tVlan\nn12\taccess\ttrunk\tfull\tfull\nn13\tdown\taccess\tup\tup\nn14\taccess\ttrunk\tdown\taccess\nn15\taccess\tup\tdown\ttrunk\n',
    ],
    unseen: '\tPort\tSpeed   Vlan\tMode\nGi0/16\tauto    trunk\tauto\nGi0/17\tup      auto\tauto\nGi0/18\taccess  access\tfull\n\nName\tSpeed\tType\tStatus\tVlan\nn19\tdown\ttrunk\tup\ttrunk\nn20\tup\taccess\ttrunk\ttrunk\n',
    want: [{ port: 'Gi0/16', speed: 'auto', vlan: 'trunk', mode: 'auto' }, { name: 'n19', speed: 'down', type: 'trunk', status: 'up', vlan: 'trunk' }],
};
const R11_N23 = {
    samples: [
        'Uptime\t3 days\n\n        Port\tType\tCost\tSpeed\tErrors\n        Gi0/1\tup\t954\tfull\t449\n        Gi0/2\tfull\t10\ttrunk\t811\n\n        Name\tSpeed   Mode\tStatus  Vlan\n  n3\t117     787\tfull    837\n  n4\t172     424\tfull    649\n  n5\t426     591\taccess  881\n',
        'Uptime\t3 days\n\n        Port\tType\tCost\tSpeed\tErrors\n        Gi0/6\ttrunk\t417\tup\t584\n        Gi0/7\tauto\t206\ttrunk\t941\n        Gi0/8\tauto\t718\tauto\t862\n        Gi0/9\tfull\t442\tdown\t471\n\n        Name\tSpeed   Mode\tStatus  Vlan\n  n10\t357     770\tup      32\n  n11\t834     762\tauto    244\n  n12\t991     920\tdown    824\n  n13\t570     562\taccess  914\n',
        'Uptime\t3 days\n\n        Port\tType\tCost\tSpeed\tErrors\n        Gi0/14\tup\t900\tauto\t381\n        Gi0/15\tfull\t76\tfull\t598\n        Gi0/16\tdown\t595\tup\t715\n\n        Name\tSpeed   Mode\tStatus  Vlan\n  n17\t661     819\tup      168\n  n18\t165     754\tauto    467\n  n19\t219     551\ttrunk   696\n',
    ],
    unseen: 'Uptime\t3 days\n\n        Port\tType\tCost\tSpeed\tErrors\n        Gi0/20\ttrunk\t601\tfull\t152\n        Gi0/21\tup\t208\tup\t308\n\n        Name\tSpeed   Mode\tStatus  Vlan\n  n22\t183     507\taccess  821\n  n23\t229     760\tfull    597\n  n24\t91      481\tauto    599\n',
    want: [{ port: 'Gi0/20', type: 'trunk', cost: '601', speed: 'full', errors: '152' }, { name: 'n22', speed: '183', mode: '507', status: 'access', vlan: '821' }],
};

for (const [name, c] of [['a tab-indented header over rows at the margin', R11_N21], ['rows indented with two spaces under a header indented with eight', R11_N23]]) {
    test(`#966 round 11: ${name}, beside a table the tab reading places: right or loud`, withEngine(async (t, bridge) => {
        await rightOrLoud(bridge, c.samples, c.unseen, c.want);
    }));
}

// --- #966 round 12 (review r968j) ---
//
// The two-line header (a top line that lines up with the rows over a
// bottom line set in columns) and the one-word second header line are
// taken out. M1: over rows led by a tab under a header at the margin,
// they named the columns from the header's positions and every value
// went one column right. M2: where they let gate 1 pass on samples base
// failed, an unseen row with an empty middle cell or a wider cell was
// read wrong with gate 1 passing (loud to silent). No positions-only
// rule makes either sound, so the template is base's again. Each test
// asserts right or loud.

/**
 * readRight asserts that samples give a template that fails gate 1, or
 * that reads each row of rows (its cells, first the key) from unseen in
 * place: a field named after a header word (names) holds that column's
 * cell, any other field one of the row's cells, and every non-empty cell
 * is read.
 */
async function readRight(bridge, texts, unseen, names, rows) {
    const { tpl, r, fail } = await check(bridge, named(texts));
    if (!r.gate1.passed) return 'loud';
    const recs = await parse(bridge, tpl, unseen);
    for (const cells of rows) {
        const rec = recs.find(x => Object.values(x).map(String).includes(cells[0]));
        assert.ok(rec, `${cells[0]} read\n${JSON.stringify(recs)}\n${fail}`);
        const got = Object.entries(rec).filter(([, v]) => v !== '').map(([k, v]) => [k, String(v)]);
        for (const [k, v] of got) {
            const at = names.indexOf(k);
            assert.ok(at >= 0 ? v === cells[at] : cells.includes(v), `${k}=${v} in ${JSON.stringify(cells)}\n${JSON.stringify(rec)}\n${fail}`);
        }
        for (const c of cells.filter(Boolean)) assert.ok(got.some(([, v]) => v === c), `${c} read\n${JSON.stringify(rec)}\n${fail}`);
    }
    return 'right';
}

// M1 (review r968j c/m1.js one_tab): a header at the margin, a one-word
// second line, a rule, rows led by a tab.
const R12_HDR = 'VLAN      Reason Cost    Mode\nInterface\n---------------------------------\n';
const r12Rows = rs => rs.map(c => '\t' + c[0].padEnd(10) + c[1].padEnd(7) + c[2].padEnd(8) + c[3]).join('\n') + '\n';
const R12_S = [['Eth1/1', 'trunk', '134', 'full'], ['Eth1/2', 'access', '4030', 'auto'], ['Eth1/3', 'auto', '1135', 'down'], ['Eth1/4', 'up', '1091', 'auto']];
const R12_U = [['Eth1/5', 'access', '723', 'up'], ['Eth1/6', 'up', '2529', 'up'], ['Eth1/7', 'full', '3480', 'down']];

test('#966 round 12: a one-word second header line over rows led by a tab: right or loud', withEngine(async (t, bridge) => {
    const got = await readRight(bridge, [R12_HDR + r12Rows(R12_S)], R12_HDR + r12Rows(R12_U), ['vlan', 'reason', 'cost', 'mode'], R12_U);
    assert.equal(got, 'right');
}));

// M2 (review r968j c/ctl.js t5_229): a two-line header; an unseen row
// with an empty middle cell and a cell wider than the samples show.
const R12_TWO = '----------------------------------------------------------\nEthernet  Speed    Port                 Status    VLAN\n   Admin  Name\n----------------------------------------------------------\n';
const R12_TWO_S = [
    R12_TWO + 'Eth1/1    1647     admin down           eth       1827\nEth1/2    2521     admin down           up        2370\nEth1/3    4061     up                   up        2186\nEth1/4    1650     up                   access    22\n',
    R12_TWO + 'Eth1/5    1355     none                 auto      37\nEth1/6    2507     up                   eth       1380\n',
];
const R12_TWO_U = R12_TWO + 'Eth1/7    1123     admin down           full      3862\nEth1/8    3161     Link not connected             2140\nEth1/9    2913     up                   down      1925\n';

test('#966 round 12: a two-line header, an unseen row with an empty middle cell: right or loud', withEngine(async (t, bridge) => {
    await readRight(bridge, R12_TWO_S, R12_TWO_U, ['ethernet', 'speed', 'port', 'status', 'vlan'],
        [['Eth1/7', '1123', 'admin down', 'full', '3862'], ['Eth1/8', '3161', 'Link not connected', '', '2140'], ['Eth1/9', '2913', 'up', 'down', '1925']]);
}));

// --- #966 round 13 (review r968k) ---
//
// Valid output read right on base must not be put in doubt (right ->
// loud): a CLI prompt or a one-word count right after a table's last row
// (M2), and a block of words one space apart after a table, its own
// lines read in order (M1). Positions only: no text of a prompt is
// looked at.

const R13_H = 'Port      Vlan  Status   Errors\n';
const r13Row = (p, v, s, e) => (p.padEnd(10) + v.padEnd(6) + s.padEnd(9) + e).replace(/\s+$/, '');
const r13T = rs => R13_H + rs.map(x => r13Row(...x)).join('\n') + '\n';
const R13_A = [['Gi0/1', '10', 'up', '0'], ['Gi0/2', '20', 'down', '5'], ['Gi0/3', '30', 'up', '2']];
const R13_B = [['Gi0/4', '11', 'up', '1'], ['Gi0/5', '21', 'down', '7']];
const R13_CMTS = (h, a) => `${h}#show cable modem summary\nInterface     Total  Active  Offline\nCable${a}/0/0    120    110     10\nCable${a}/0/1    98     90      8\n${h}#\n`;

const R13_PROMPTS = {
    'an IOS prompt': [`sw1#show interfaces status\n${r13T(R13_A)}sw1#\n`, `sw2#show interfaces status\n${r13T(R13_B)}sw2#\n`],
    'a prompt with no newline after it': [`sw1#show interfaces status\n${r13T(R13_A)}sw1#`, `sw2#show interfaces status\n${r13T(R13_B)}sw2#`],
    'a prompt, one sample': [`sw1# show interfaces status\n${r13T(R13_A)}sw1#\n`],
    'a user-mode prompt, a blank line after the command': [`sw1>show interfaces status\n\n${r13T(R13_A)}sw1>\n`, `sw2>show interfaces status\n\n${r13T(R13_B)}sw2>\n`],
    'a prompt, CRLF line ends': [`sw1#show interfaces status\n${r13T(R13_A)}sw1#\n`.replace(/\n/g, '\r\n'), `sw2#show interfaces status\n${r13T(R13_B)}sw2#\n`.replace(/\n/g, '\r\n')],
    'an IOS-XR prompt': [`RP/0/RSP0/CPU0:rtr1#show int brief\n${r13T(R13_A)}RP/0/RSP0/CPU0:rtr1#\n`, `RP/0/RSP0/CPU0:rtr2#show int brief\n${r13T(R13_B)}RP/0/RSP0/CPU0:rtr2#\n`],
    'a config-mode prompt': [`sw1(config)#show x\n${r13T(R13_A)}sw1(config)#\n`, `sw2(config)#show x\n${r13T(R13_B)}sw2(config)#\n`],
    'a Junos prompt': [`admin@sw1> show interfaces terse\n${r13T(R13_A)}\n{master:0}\nadmin@sw1>\n`, `admin@sw2> show interfaces terse\n${r13T(R13_B)}\n{master:0}\nadmin@sw2>\n`],
    'a CMTS prompt': [R13_CMTS('cmts1', 3), R13_CMTS('cmts2', 4)],
    'a one-word count footer': [`${r13T(R13_A)}3\n\nUptime: 3 days\n`, `${r13T(R13_B)}2\n\nUptime: 9 days\n`],
};

for (const [name, texts] of Object.entries(R13_PROMPTS)) {
    test(`#966 round 13: ${name} right after the last row: no doubt, gate 1 passes, the rows read right`, withEngine(async (t, bridge) => {
        const samples = named(texts);
        const { tpl, r, fail } = await check(bridge, samples);
        assert.equal(gc.positionDoubts(samples).length, 0, fail);
        assert.ok(r.gate1.passed, fail);
        const recs = await parse(bridge, tpl, texts[0]);
        const first = name === 'a CMTS prompt' ? ['Cable3/0/0', '120', '110', '10'] : R13_A[0];
        assert.ok(recs.some(x => first.every(c => Object.values(x).map(String).includes(c))), `${JSON.stringify(recs)}\n${fail}`);
    }));
}

const R13_BLOCKS = {
    'a block after a four-column table': [r13T(R13_A) + '\nGi0/1 abcdefg upxx\nGi0/10 abcd uppp\n'],
    'a block after a "Mode Flaps Vlan Cost" table': ['Mode    Flaps    Vlan    Cost\nGi0/44  fwd      fwd     871\nGi0/46  up       half    disabled\nGi0/13  3405     1782    down\n\nEth3/73 enabled 23192\nEth3/14 disabled 9397\nEth2/77 up 77438\n'],
    'a block after an interface status table': ['Port   Name   Status   Vlan  Duplex  Speed\nEth1/1  --     connected 1     full    10G\nEth1/2  --     connected 1     full    10G\nEth1/3  --     notconnec 1     auto    auto\n\nEth1/1 up 1234567\nEth1/22 down 12\nEth1/3 up 99\n'],
};

for (const [name, texts] of Object.entries(R13_BLOCKS)) {
    test(`#966 round 13: ${name}, its words one space apart: no doubt, each line read in order`, withEngine(async (t, bridge) => {
        const samples = named(texts);
        const { tpl, r, fail } = await check(bridge, samples);
        assert.equal(gc.positionDoubts(samples).length, 0, fail);
        assert.ok(r.gate1.passed, fail);
        const recs = await parse(bridge, tpl, texts[0]);
        const block = texts[0].split('\n\n')[1].split('\n').filter(Boolean).map(l => l.split(' '));
        const key = ws => JSON.stringify([...ws].sort());
        for (const words of block) assert.ok(recs.some(x => key(Object.values(x).map(String).filter(Boolean)) === key(words)), `${words}\n${JSON.stringify(recs)}\n${fail}`);
    }));
}

// --- #966 round 14 (review r968l) ---
// A second table with no header, its columns sized to its own content, so
// they sit at different places in each sample (or each paragraph), or its
// values two or more spaces apart lined up with nothing: every cell full,
// read in order, right on base. The stray doubt counts a variable's columns
// per block (one paragraph of one sample), against the table's own rows.
const R14_BLOCKS = {
    'a second table sized per sample (r968l m4)': ["Mode    Speed    MTU    Errors\nGi0/1   auto     1500   0\nGi0/2   1000     9216   3\n\nCable5/3  71023  half\nCable6/4  97415  full\n","Mode    Speed    MTU    Errors\nGi0/3   auto     1500   1\nGi0/4   100      9000   0\n\nPo1/1/85     x807514      31060\nEth9/5/56    x313131      3180\n"],
    'a second table sized per paragraph (r968l m5)': ["Mode    Speed    MTU    Errors\nGi0/1   auto     1500   0\nGi0/2   1000     9216   3\n\nCable5/3  71023  half\nCable6/4  97415  full\n\nPo1/1/85     x807514      31060\nEth9/5/56    x313131      3180\n"],
    'a second table sized per sample, four lines (awz auto3_17)': ["Speed    Port    Cost    Flaps    Errors    Vlan\nGi0/1    4047    1380    enabled  full      fwd\nGi0/6    lag     fwd     full     1041      915\n\nPo5/4/21       83842      x646044\nEth1/8         89164      down\nCable6/8/57    x454316    access\nTe8/3/61       x275670    auto\n","Speed    Port    Cost    Flaps    Errors    Vlan\nGi0/15   3145    2871    trunk    connected  up\nGi0/11   1029    3898    2768     connected  fwd\nGi0/31   disabled  530     2048     fwd       full\n\nTe4/8/7  enabled    connected\nGi1/7    10348      lag\n"],
    'a Page 2 block two to five spaces apart (awz rag2_37)': ["Type    Cost    Mode    Vlan    Port    Errors\nGi0/34  2272    fwd     1879    fwd     3507\nGi0/34  blk     663     up      down    up\nGi0/1   3461    access  auto    half    down\n\nPage 2\nCable4/6    54723    72573\nTe6/9  11230  84797\nGi1/0   fwd   x973601\nTe7/6  full  trunk\n","Type    Cost    Mode    Vlan    Port    Errors\nGi0/32  321     2754    fwd     3143    3312\nGi0/5   half    enabled  half    full    594\nGi0/15  1133    down    blk     741     trunk\n\nPage 2\nCable6/7    73203    auto\nCable9/3   disabled   x406130\nCable4/3     x150191     x513639\nGi2/7   x734886   58393\n"],
};

for (const [name, texts] of Object.entries(R14_BLOCKS)) {
    test(`#966 round 14: ${name}: no doubt, gate 1 passes, each block line read in order`, withEngine(async (t, bridge) => {
        const samples = named(texts);
        const { tpl, r, fail } = await check(bridge, samples);
        assert.equal(gc.positionDoubts(samples).length, 0, fail);
        assert.ok(r.gate1.passed, fail);
        const key = ws => JSON.stringify([...ws].sort());
        for (const text of texts) {
            const recs = await parse(bridge, tpl, text);
            const block = text.split('\n\n').slice(1).join('\n').split('\n').filter(l => l.trim() && l !== 'Page 2').map(l => l.trim().split(/\s+/));
            for (const words of block) assert.ok(recs.some(x => key(Object.values(x).map(String).filter(Boolean)) === key(words)), `${words}\n${JSON.stringify(recs)}\n${fail}`);
        }
    }));
}

// --- #966 round 15 (review r968m) ---
// A tab-separated block with no header under a table: a cell that ends at or
// past a tab stop (Te1/0/48, eight characters) pushes the next field one tab
// stop right, so its later values sit under the next columns of the header.
// The raw text has one tab between the fields (an empty cell would be two),
// so the row is three fields, read in order, right on base. Those values are
// left out of the stray doubt's column count.
const R15_TT = 'Mode\tSpeed\tMTU\tErrors\nGi0/1\tauto\t1500\t0\nGi0/2\t1000\t9216\t3\n';
const R15_TS = 'Mode    Speed   MTU     Errors\nGi0/1   auto    1500    0\nGi0/2   1000    9216    3\n';
const R15_BL = '\nPo1\tLACP\tup\nTe1/0/48\tLACP\tup\nPo2\tPAgP\tdown\n';
const R15_BLOCKS = {
    'an all-tab block with an eight-character cell (r968m tab_all)': [R15_TT + R15_BL],
    'the same in two samples (r968m tab_2s)': [R15_TT + R15_BL, R15_TT.replace(/Gi0/g, 'Gi1') + '\nPo7\tLACP\tup\nPo8\tPAgP\tdown\n'],
    'a space-laid table over the tab block (r968m sp_tbl_tab_blk)': [R15_TS + R15_BL],
    'a four-cell tab block (r968m tab4)': [R15_TT + '\nPo1\tLACP\tup\t1\nTe1/0/48\tLACP\tup\t2\nPo2\tPAgP\tdown\t3\n'],
    'a tab block of two-cell rows (r968m awt209)': ['State\tMTU\tDescription\nGi0/45\tdown\t2406\nGi0/14\t3040\t3767\nGi0/20\tdown\t591\n\nTe3/0xxx\tx17316\nPo2/4xxx\t16519\nCable4/5\tauto\nPo5/2\tenabled\n'],
};

for (const [name, texts] of Object.entries(R15_BLOCKS)) {
    test(`#966 round 15: ${name}: no doubt, gate 1 passes, each block line read in order`, withEngine(async (t, bridge) => {
        const samples = named(texts);
        const { tpl, r, fail } = await check(bridge, samples);
        assert.equal(gc.positionDoubts(samples).length, 0, fail);
        assert.ok(r.gate1.passed, fail);
        const key = ws => JSON.stringify([...ws].sort());
        for (const text of texts) {
            const recs = await parse(bridge, tpl, text);
            const block = text.split('\n\n').slice(1).join('\n').split('\n').filter(l => l.trim()).map(l => l.trim().split(/\s+/));
            for (const words of block) assert.ok(recs.some(x => key(Object.values(x).map(String).filter(Boolean)) === key(words)), `${words}\n${JSON.stringify(recs)}\n${fail}`);
        }
    }));
}

// --- #966 round 16 (owner: ambiguous stays quiet) ---
// A value that ends less than two columns short of the next column's header
// start leaves no room for the two-space gap that sets cells apart, so a value
// after it that skips a column is laid out exactly like a row with an empty
// cell. By positions alone the two can't be told apart: those values are left
// out of the stray doubt's count, and these rows read as on base (the twin
// with a real empty cell is given up, owner 2026-12-17).
const R16_T1 = 'Mode    Speed    MTU    Errors\nGi0/1   auto     1500   0\nGi0/2   1000     9216   3\n';
const R16_PUSH_HDR = 'Description    Flaps    Port\n';
const R16_BLOCKS = {
    'a space block whose name ends at the next column (r968m exp)': {
        texts: [R15_TS + '\nPo1     LACP    up\nTe1/0/48        LACP    up\nPo2     PAgP    down\n'],
        rows: [['Po1', 'LACP', 'up'], ['Te1/0/48', 'LACP', 'up'], ['Po2', 'PAgP', 'down']],
    },
    'a block snapped to the table\'s columns across a Page 2 line (r968m pg)': {
        texts: [R16_T1 + '\nPo1     LACP     up\nPo2     PAgP     down\nPage 2\nPo11/1/1         LACP   up\nPo12/1/1         PAgP   down\n'],
        rows: [['Po1', 'LACP', 'up'], ['Po2', 'PAgP', 'down'], ['Po11/1/1', 'LACP', 'up'], ['Po12/1/1', 'PAgP', 'down']],
    },
    'a snapped block with one row pushed a column (r968m ovf)': {
        texts: [R16_T1 + '\nPo1     LACP     up\nPo11/1/1         LACP   up\nPo2     PAgP     down\n'],
        rows: [['Po1', 'LACP', 'up'], ['Po11/1/1', 'LACP', 'up'], ['Po2', 'PAgP', 'down']],
    },
    'a pushed cell in a two-cell block (awm push 33 id 60)': {
        texts: [
            R16_PUSH_HDR + 'Gi0/18         fwd      431\nGi0/31         1871     3137\nGi0/8          3970     2621\n\nTe8/8/27xxxx   6562\nGi7/2     x490566\nCable6/8  x659798\nCable7/5  1907\n',
            R16_PUSH_HDR + 'Gi0/8          access   1966\nGi0/45         2763     14\n\nGi1/3/38       64659\nCable4/2/70    disabled\nGi7/5xxxxxxxxxx         down\nCable1/8       connected\n',
            R16_PUSH_HDR + 'Gi0/16         2138     3046\nGi0/35         2390     3206\n\nEth8/8         35704\nCable6/4       auto\nEth7/0xxxxxx   notconnect\nCable5/2/41    x989203\n',
        ],
        rows: null,
    },
    'two content-sized blocks split by a Page line in one paragraph (awm ppage 45 id 0)': {
        texts: [
            'Speed  Port  State\nGi0/25  1074  265\nGi0/12  full  trunk\n\nTe5/6/15   x339530\nCable4/7   down\nGi4/9      58522\nPage 5\nPo1/5     x377081\nEth4/7    x327508\n',
            'Speed  Port  State\nGi0/16  trunk  blk\nGi0/41  3610  trunk\nGi0/24  1301  blk\nGi0/32  3464  648\n\nPo2/4     89600\nCable9/2  x979126\nGi5/7     up\nPage 6\nPo5/8         blk\nCable3/0/26   down\nEth5/4/85     x479533\n',
            'Speed  Port  State\nGi0/34  1862  access\nGi0/48  lag   full\nGi0/1  4009  1559\nGi0/46  2842  connected\n\nPo2/9       notconnect\nPo2/0/42    trunk\nPage 4\nPo5/3  notconnect\nTe6/9  x608821\n',
        ],
        rows: 'nopage',
    },
};

for (const [name, { texts, rows }] of Object.entries(R16_BLOCKS)) {
    test(`#966 round 16: ${name}: read as base, no doubt, gate 1 passes`, withEngine(async (t, bridge) => {
        const samples = named(texts);
        const { tpl, r, fail } = await check(bridge, samples);
        assert.equal(gc.positionDoubts(samples).length, 0, fail);
        assert.ok(r.gate1.passed, fail);
        const key = ws => JSON.stringify([...ws].sort());
        for (const text of texts) {
            const recs = await parse(bridge, tpl, text);
            const want = Array.isArray(rows) ? rows : text.split('\n\n').slice(1).join('\n').split('\n').filter(l => l.trim()).filter(l => !/^Page \d+$/.test(l.trim())).map(l => l.trim().split(/\s+/));
            for (const words of want) assert.ok(recs.some(x => key(Object.values(x).map(String).filter(Boolean)) === key(words)), `${words}\n${JSON.stringify(recs)}\n${fail}`);
        }
    }));
}
