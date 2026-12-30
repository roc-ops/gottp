// Tests for #1009: under a header with a rule line of dash runs, values
// with inner runs of spaces ("Thu Oct  6 17:00:07 2016", "Jan  2
// 02:33:03") that sit wholly under one run, with one header cell over
// it, are one value per run, never words cut apart into col2…colN with
// gate 1 passing. A header line with a digit in a word ("Vlan7") right
// over such a rule, its words paired with the runs, heads its rows as a
// digit-free one does. Rows of a right-aligned first column at other
// indents, a cell empty, stay rows of the table when each of their
// words sits inside a run. A header cell over one "=" run whose cells
// hold two chunks inside that run is not split into two columns: its
// rows fail gate 1. Layout only: no dates, no text cues. Run from the
// repo root:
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

/** check generates a template from one sample and runs gate 1 on it. */
async function check(bridge, text) {
    const samples = [{ name: 's1', text }];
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
            const vals = Object.values(x);
            if (vals.some(v => v === null || typeof v !== 'object')) out.push(x);
            vals.filter(v => v && typeof v === 'object').forEach(walk);
        }
    };
    walk(data);
    return out;
}

/** values is a record's values as text, sorted (its field names aside). */
const values = rec => Object.values(rec).filter(v => v !== null && typeof v !== 'object').map(String).sort();
const same = (got, want) => assert.deepEqual(got.map(values), want.map(w => w.map(String).sort()));

const ROWS = [
    'Gi0/19  Thu Oct  6 17:00:07 2016   spare-1   Apr 26 05:00:06',
    'Gi0/35  Fri Mar 27 06:23:21 2024   lab       Jan  2 02:33:03',
    'Gi0/25  Fri Oct  1 13:19:58 2011   Gi0/45    Nov 20 08:18:30',
];
const RULE = '------  ------------------------   -------   ---------------';
const WANT = [
    ['Gi0/19', 'Thu Oct  6 17:00:07 2016', 'spare-1', 'Apr 26 05:00:06'],
    ['Gi0/35', 'Fri Mar 27 06:23:21 2024', 'lab', 'Jan  2 02:33:03'],
    ['Gi0/25', 'Fri Oct  1 13:19:58 2011', 'Gi0/45', 'Nov 20 08:18:30'],
];

test('#1009: values with inner runs of spaces, each wholly under one dash run, read as one value per run', withEngine(async (t, bridge) => {
    // Before: up_down_state's pattern was one-space ("\S+(?: \S+)*"),
    // the second chunk ("6 17:00:07 2016") was pushed into Mode, and
    // gate 1 failed (double-match).
    const { r, fail } = await check(bridge, lines('Vlan    Up/Down State              Mode      Last Seen', RULE, ...ROWS));
    assert.equal(r.gate1.passed, true, fail);
    same(records(r.samples[0].output), WANT);
}));

test('#1009: the last column\'s value with an inner run of spaces ("Jan  2 02:33:03") is one value', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, lines('Vlan    Up/Down State              Mode      Last Seen', RULE, ...ROWS));
    assert.equal(r.gate1.passed, true, fail);
    const recs = records(r.samples[0].output);
    assert.ok(recs.some(x => Object.values(x).includes('Jan  2 02:33:03')), fail);
}));

test('#1009: a header with a digit in a word ("Vlan7") over a dash rule heads its rows, never col2…col10 with gate 1 passing', withEngine(async (t, bridge) => {
    // Before: "Vlan7" made the header a data line ("info"), and the rows
    // a headerless group of ten one-word captures, the dates cut apart,
    // with gate 1 passing: silent.
    const { tpl, r, fail } = await check(bridge, lines('Vlan    Up/Down State              Mode      Vlan7', RULE, ...ROWS));
    assert.doesNotMatch(tpl, /\bcol\d+\b/, fail);
    assert.equal(r.gate1.passed, true, fail);
    same(records(r.samples[0].output), WANT);
}));

test('#1009: a right-aligned first column at other indents, a cell empty, stays rows of the dash-ruled table', withEngine(async (t, bridge) => {
    // Before: the row with Prefix empty ended the table, and the rows
    // after it were read as a headerless group of one-word captures,
    // with gate 1 passing: silent.
    const text = lines(
        '    Peer Prefix                     Admin Oper        Uptime          Owner',
        '  ------ ------------------------   ---------------   --------------  --------------',
        '       5 Sun Feb 19 11:35:18 2012   Oct 28 10:31:01   192.0.2.208     192.0.2.165',
        '    5695                            Jun 12 04:21:57   192.0.2.237     203.0.113.230',
        '  765572 Sun Apr 27 22:27:58 2011   Jan 19 22:13:57   203.0.113.213   203.0.113.189',
        '      59 Tue Feb 22 23:32:12 2015   Sep 12 04:54:44   203.0.113.66    192.0.2.109',
        '   95029 Thu Feb 27 08:12:59 2014   Dec  4 14:54:02   192.0.2.225     198.51.100.240',
        '      17 Mon Jul  1 08:35:40 2010   Aug 21 13:24:00   198.51.100.195  198.51.100.139');
    const { tpl, r, fail } = await check(bridge, text);
    assert.doesNotMatch(tpl, /\bcol\d+\b/, fail);
    assert.equal(r.gate1.passed, true, fail);
    same(records(r.samples[0].output), [
        [5, 'Sun Feb 19 11:35:18 2012', 'Oct 28 10:31:01', '192.0.2.208', '192.0.2.165'],
        [5695, 'Jun 12 04:21:57', '192.0.2.237', '203.0.113.230'],
        [765572, 'Sun Apr 27 22:27:58 2011', 'Jan 19 22:13:57', '203.0.113.213', '203.0.113.189'],
        [59, 'Tue Feb 22 23:32:12 2015', 'Sep 12 04:54:44', '203.0.113.66', '192.0.2.109'],
        [95029, 'Thu Feb 27 08:12:59 2014', 'Dec  4 14:54:02', '192.0.2.225', '198.51.100.240'],
        [17, 'Mon Jul  1 08:35:40 2010', 'Aug 21 13:24:00', '198.51.100.195', '198.51.100.139'],
    ]);
}));

test('#1009 twin: a right-aligned table with its header and rule repeated further down never reads the repeated header as a row', withEngine(async (t, bridge) => {
    // The repeated header sits over its own rule: it is no row of the
    // table above it, though each of its words sits inside a run.
    const H = '  Count  Vlan          Next Hop     Speed           Descr      Up/Down State';
    const RR = '-------  -------------------------  --------------  --------   -------------';
    const { r, fail } = await check(bridge, lines(H, RR,
        '   3861  err disabled  admin down   198.51.100.27   id=74      spare-6',
        '     79  not present   not present  203.0.113.75    id=697     srv-21',
        '8199983  half duplex   admin down   198.51.100.251  cost=533   srv-642',
        '     96  admin down    no link      198.51.100.169  vrf=706    Gi0/17',
        H, RR,
        '   3861  err disabled  admin down   198.51.100.27   id=74      spare-6',
        '     79  not present   not present  203.0.113.75    id=697     srv-21'));
    if (r.gate1.passed) {
        const got = records(r.samples[0].output).map(values);
        assert.ok(!got.some(v => v.includes('Count') || v.includes('count')), fail);
        same(records(r.samples[0].output), [
            [3861, 'err disabled', 'admin down', '198.51.100.27', 'id=74', 'spare-6'],
            [79, 'not present', 'not present', '203.0.113.75', 'id=697', 'srv-21'],
            [8199983, 'half duplex', 'admin down', '198.51.100.251', 'cost=533', 'srv-642'],
            [96, 'admin down', 'no link', '198.51.100.169', 'vrf=706', 'Gi0/17'],
            [3861, 'err disabled', 'admin down', '198.51.100.27', 'id=74', 'spare-6'],
            [79, 'not present', 'not present', '203.0.113.75', 'id=697', 'srv-21'],
        ]);
    }
}));

test('#1009 twin: right-aligned rows ended by a row whose value pokes out of its run are not read with that row alone as a record: gate 1 fails', withEngine(async (t, bridge) => {
    // The rows at other indents stand only when they run to the
    // table's end; here a row the runs can't place ends them.
    const { r, fail } = await check(bridge, lines(
        '   Vlan   Port           Tx Bytes         Role',
        '-------   ------------   ---------------  -----',
        'srv-973   full duplex    May  3 17:34:48  93',
        'srv-533   err disabled   Nov  6 04:15:20  2',
        ' edge-8   half duplex    May 13 07:48:06  63789',
        '   core                                   2169',
        '  alpha accessgroupname1 Nov 13 04:03:46  19'));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#1009: a header cell over one "=" run, its cells two chunks inside the run ("up  12"), is not split into two columns: gate 1 fails', withEngine(async (t, bridge) => {
    // Before: "Last Change" was read as columns last and change ("up",
    // 12), with gate 1 passing: silent.
    const { r, fail } = await check(bridge, lines(
        ' Speed            Last Change   Port',
        ' ==============   ===========   ---------',
        ' 203.0.113.49     up  12        554582642',
        ' 198.51.100.83    lab  12       99064305',
        ' 203.0.113.231    standby  13   31585317',
        ' 198.51.100.170   none  73      980078734'));
    assert.equal(r.gate1.passed, false, fail);
}));

// ------------------------------------------------------------- twins

test('#1009 twin: one-space values under the same dash rule read as before', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, lines('Vlan    Up/Down State              Mode      Last Seen', RULE,
        'Gi0/19  Thu Oct 6 17:00:07 2016    spare-1   Apr 26 05:00:06',
        'Gi0/35  Fri Mar 27 06:23:21 2024   lab       Jan 2 02:33:03',
        'Gi0/25  Fri Oct 1 13:19:58 2011    Gi0/45    Nov 20 08:18:30'));
    assert.equal(r.gate1.passed, true, fail);
    same(records(r.samples[0].output), WANT.map(w => w.map(v => v.replace(/  /g, ' '))));
}));

test('#1009 twin: a value running past its dash run is not joined: gate 1 fails, as before', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, lines('Vlan    Up/Down State          Mode      Last Seen',
        '------  --------------------   -------   ---------------', ...ROWS));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#1009 twin: two header cells over one dash run ("Up/Down    State"): no join, gate 1 fails, as before', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, lines('Vlan    Up/Down    State           Mode      Last Seen', RULE, ...ROWS));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#1009 known limit: a digit header right after a row of the same layout heads its rows', { todo: 'a line after a data row may be a table\'s last row over a closing rule: positions alone can\'t tell it from a header (#1009)' }, withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, lines('Gi0/7   Sat Jan  4 01:02:03 2020   core-9    May  5 05:05:05',
        'Vlan    Up/Down State              Mode      Vlan7', RULE, ...ROWS));
    assert.ok(!r.gate1.passed || !/\bcol\d+\b/.test(tpl), fail);
}));

test('#1009 known limit: a digit header whose word runs across two dash runs heads its rows', { todo: 'a word over two runs pairs with neither: positions alone can\'t tell header from row (#1009)' }, withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, lines('Vlan    Up/Down State              Mode    Vlan7', RULE, ...ROWS));
    assert.ok(!r.gate1.passed || !/\bcol\d+\b/.test(tpl), fail);
}));

// ------------------------------------------------ review round 2 (#1015)

test('#1009 review: a header with two digit words ("Uptime7  State  Count4") over a dash rule reads one value per run, never word by word', withEngine(async (t, bridge) => {
    // Before: one anchor word left, so the table was read by word
    // positions: count4 "Jan", a col4, gate 1 passing.
    const { r, fail } = await check(bridge, lines(
        'Uptime7  State           Count4',
        '-------- --------------  ---------------',
        'down     192.0.2.19      Jan 28 14:45:29',
        'edge-8   192.0.2.25      Aug 16 01:06:46',
        'Gi0/48   198.51.100.145  Jul 17 04:28:14'));
    assert.equal(r.gate1.passed, true, fail);
    same(records(r.samples[0].output), [
        ['down', '192.0.2.19', 'Jan 28 14:45:29'],
        ['edge-8', '192.0.2.25', 'Aug 16 01:06:46'],
        ['Gi0/48', '198.51.100.145', 'Jul 17 04:28:14'],
    ]);
}));

const SPEED_ROWS = [
    '44662  full duplex    Nov 18 22:35:21   core',
    '854198 no link        May 13 07:33:55   eth44',
    '674    admin down     Dec 18 01:11:38   Gi0/48',
];
const SPEED_WANT = [
    ['44662', 'full duplex', 'Nov 18 22:35:21', 'core'],
    ['854198', 'no link', 'May 13 07:33:55', 'eth44'],
    ['674', 'admin down', 'Dec 18 01:11:38', 'Gi0/48'],
];

test('#1009 review: one header cell over one "~" run holding two columns (first chunks ending in other places, the next starting in one) is never joined: gate 1 fails', withEngine(async (t, bridge) => {
    // Before: speed_name "44662  full duplex", gate 1 passing: silent.
    const { r, fail } = await check(bridge, lines('Speed Name            Uptime            Admin',
        '~~~~~~~~~~~~~~~~~~~   ~~~~~~~~~~~~~~~   ~~~~~~~~~~', ...SPEED_ROWS));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#1009 review: such a run, its second header word where every row has a word start, is split there: two columns', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, lines('Speed2 Name           Uptime            Admin',
        '~~~~~~~~~~~~~~~~~~~   ~~~~~~~~~~~~~~~   ~~~~~~~~~~', ...SPEED_ROWS));
    assert.equal(r.gate1.passed, true, fail);
    same(records(r.samples[0].output), SPEED_WANT);
}));

test('#1009 review: the same run of "=" is never joined either: two columns, or gate 1 fails', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, lines('Speed Name            Uptime            Admin',
        '===================   ===============   ==========', ...SPEED_ROWS));
    if (r.gate1.passed) same(records(r.samples[0].output), SPEED_WANT);
    else assert.equal(r.gate1.passed, false, fail);
}));

test('#1009 review: rows with their first cell empty are not joined under the dash runs: gate 1 fails, as before', withEngine(async (t, bridge) => {
    // Before: count 9, last_change "Jun", last_change_2 "08:41:29"…:
    // silent.
    const { r, fail } = await check(bridge, lines(
        ' Index    Last Change        Count',
        ' -----    ---------------    ---------------',
        '          Jun  9 08:41:29    Feb 22 08:33:23',
        '          Oct 11 05:02:54    Nov  3 08:56:22'));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#1009 review: a row with its first cell empty among filled ones is not joined either: gate 1 fails, as before', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, lines(
        '         Type    Card Type        Admin Oper  Tx Bytes',
        '~~~~~~~~~~~~~    ~~~~~~~~~~~~~~~  ~~~~~~~~~~  ~~~~~~~~~~~~~~~',
        '                 Jan 18 22:41:18  access  49  Apr 14 17:37:04',
        '198.51.100.26    Jul 21 01:48:46  edge  45    Sep 11 10:34:57',
        '  192.0.2.249    Jun  9 04:35:36  edge  17    Sep  8 19:00:54'));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#1009 review: one "=" run under two header cells ("Port List  Oper Status"), a row overflowing, reads by the header words as before', withEngine(async (t, bridge) => {
    // Before: the run was taken for one column with two chunks in
    // doubt, and the overflowing row went unmatched: loud.
    const { r, fail } = await check(bridge, lines(
        '  Peer     Descr      Port List  Oper Status     Link Mode',
        '  =======  =======    ========================   =========',
        '  eth51    6700451    790650     192.0.2.3        58649080',
        '  corexxxxx 6          4686282    192.0.2.106     625348377',
        '  srv-982  4172       4          192.0.2.95      289696214'));
    assert.equal(r.gate1.passed, true, fail);
    same(records(r.samples[0].output), [
        ['eth51', '6700451', '790650', '192.0.2.3', '58649080'],
        ['corexxxxx', '6', '4686282', '192.0.2.106', '625348377'],
        ['srv-982', '4172', '4', '192.0.2.95', '289696214'],
    ]);
}));

const TX_ROWS = [
    '  11778   Oct  9 20:45:31                      vrf=310',
    ' 857233   Oct  8 03:39:45   Sep  8 06:06:53    cost=287',
    ' 554353   Sep 26 10:31:19   May  7 09:16:59    cost=939',
];
const TX_RULE = ' ------   -- ------------   ---------------    --------';
const TX_WANT = [
    ['11778', 'Oct  9 20:45:31', 'vrf=310'],
    ['857233', 'Oct  8 03:39:45', 'Sep  8 06:06:53', 'cost=287'],
    ['554353', 'Sep 26 10:31:19', 'May  7 09:16:59', 'cost=939'],
];

test('#1009 review: a header cell over two runs one space apart, every row\'s word running on over the space ("Tx Bytes" over "-- ------------"), its table repeated, is never read wrong: gate 1 fails, or one value per run', withEngine(async (t, bridge) => {
    // Before: the digit header was read as a row of words, the table as
    // records of col1…. Layout can't tell "Tx Bytes" from two header
    // cells one space apart ("Port Vlan" over "---- ----", below), so the
    // runs stay two columns and the date across them leaves gate 1
    // failing (round 2 joined the runs, which read "Port Vlan" wrong).
    const head = '  Type7   Tx Bytes          Last Change9       Name1';
    const { r, fail } = await check(bridge, lines(head, TX_RULE, ...TX_ROWS, head, TX_RULE, ...TX_ROWS.slice(0, 2)));
    if (r.gate1.passed) same(records(r.samples[0].output), [...TX_WANT, ...TX_WANT.slice(0, 2)]);
    else assert.ok(true, fail);
}));

test('#1009 review twin: the same table with no digit in its header is never read wrong either', withEngine(async (t, bridge) => {
    const head = '  Type    Tx Bytes          Last Change        Name ';
    const { r, fail } = await check(bridge, lines(head, TX_RULE, ...TX_ROWS, head, TX_RULE, ...TX_ROWS.slice(0, 2)));
    if (r.gate1.passed) same(records(r.samples[0].output), [...TX_WANT, ...TX_WANT.slice(0, 2)]);
    else assert.ok(true, fail);
}));

test('#1009 known limit: a header cell over two runs one space apart, its value running across the space, reads as one column', { todo: 'two header cells one space apart over two runs ("Port Vlan" over "---- ----") have the same layout: positions alone can\'t tell them apart (#1009 review r1015b)' }, withEngine(async (t, bridge) => {
    const head = '  Type    Tx Bytes          Last Change        Name ';
    const { r, fail } = await check(bridge, lines(head, TX_RULE, ...TX_ROWS));
    assert.equal(r.gate1.passed, true, fail);
    same(records(r.samples[0].output), TX_WANT);
}));

// Two narrow columns, their header words one space apart over runs one
// space apart, the first column's values one place wider than its run
// (#1009 review r1015b MF1). Each is read one value per run, as before.
const NARROW = [
    ['Port Vlan  Name', ['---- ----  -------', 'Gi0/1  10  alpha', 'Gi0/2  20  bravo', 'Gi0/3 300  core'],
        [['Gi0/1', '10', 'alpha'], ['Gi0/2', '20', 'bravo'], ['Gi0/3', '300', 'core']]],
    ['Admin Oper  Name', ['----- ----  -------', 'upxxxx   1  alpha', 'downxx   2  bravo'],
        [['upxxxx', '1', 'alpha'], ['downxx', '2', 'bravo']]],
    ['Intf Vlan  Status', ['~~~~ ~~~~  ~~~~~~~~~', 'Gi0/1  10  connected', 'Gi0/2 200  notconnect', 'Gi0/3   1  disabled'],
        [['Gi0/1', '10', 'connected'], ['Gi0/2', '200', 'notconnect'], ['Gi0/3', '1', 'disabled']]],
    [' Idx Port Vlan  Status', ['---- ---- ----  ---------', '   1 Gi0/1  10  connected', '   2 Gi0/2 200  notconnect', '  13 Gi0/3   1  disabled'],
        [['1', 'Gi0/1', '10', 'connected'], ['2', 'Gi0/2', '200', 'notconnect'], ['13', 'Gi0/3', '1', 'disabled']]],
    ['Port Vlan', ['---- ----', 'Gi0/1  10', 'Gi0/2  20'], [['Gi0/1', '10'], ['Gi0/2', '20']]],
    ['Port Speed', ['---- -----', 'Gi0/1 1000', 'Gi0/2  100', 'Gi0/3   10'], [['Gi0/1', '1000'], ['Gi0/2', '100'], ['Gi0/3', '10']]],
];
for (const [head, rest, want] of NARROW) {
    test(`#1009 review twin: two header cells one space apart over two runs one space apart ("${head.trim()}"), values one place past the first run, read one value per run under their own names`, withEngine(async (t, bridge) => {
        const { r, tpl, fail } = await check(bridge, lines(head, ...rest));
        assert.equal(r.gate1.passed, true, fail);
        same(records(r.samples[0].output), want);
        const names = head.trim().split(/ +/).map(w => w.toLowerCase());
        assert.ok(names.every(n => new RegExp(`\\{\\{\\s*${n}\\b`).test(tpl)), `each header word names its own column\n${tpl}`);
    }));
}

test('#1009 review: a right-aligned row indented more than the row before, over a banner of "=", stays the table\'s last row', withEngine(async (t, bridge) => {
    // Before (this round, first cut): the row was taken for a header
    // repeated over its rule and left out, silent.
    const { r, fail } = await check(bridge, lines(
        '   Port    Peer           Type   Last Change   Mode  Name',
        '-------    -------   ---------   -----------  -----  -------------',
        '      7    srv-769   658883281   half duplex      5  203.0.113.252',
        '  43706    core      490574048   admin down   86237  203.0.113.57',
        '9995035    eth83      66052674   not present   6046  192.0.2.218',
        '    485    Gi0/10    537374526   no link         58  203.0.113.229',
        '=============================='));
    assert.equal(r.gate1.passed, true, fail);
    same(records(r.samples[0].output), [
        ['7', 'srv-769', '658883281', 'half duplex', '5', '203.0.113.252'],
        ['43706', 'core', '490574048', 'admin down', '86237', '203.0.113.57'],
        ['9995035', 'eth83', '66052674', 'not present', '6046', '192.0.2.218'],
        ['485', 'Gi0/10', '537374526', 'no link', '58', '203.0.113.229'],
    ]);
}));

test('#1009 review: two words one space apart over one dash run, the first word\'s end varying and the next word\'s start fixed ("Index Role"), are never joined: gate 1 fails, as before', withEngine(async (t, bridge) => {
    // A right-aligned address and a date: two columns sharing one run.
    const { r, fail } = await check(bridge, lines(
        '          Index Role                       Port',
        ' ---------------------------------------   ----',
        '  198.51.100.11 Wed Oct 22 18:45:51 2021     32',
        ' 198.51.100.193 Mon Oct  3 17:24:30 2013     51',
        '  198.51.100.30 Mon Feb 12 14:24:13 2017   6500',
        '    192.0.2.133 Mon Jan 20 00:43:26 2014      7'));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#1009 review: two dash runs one space apart under one header cell are not merged on one row alone (the rows after a note line split there): gate 1 fails, as before', withEngine(async (t, bridge) => {
    // Before (this round, first cut): tx "no", bytes "link", silent.
    const { r, fail } = await check(bridge, lines(
        'Role    Tx Bytes   Peer',
        '-----   -- -----   --------------',
        '33538   upxxxxxxxx 198.51.100.128',
        'Note: entries below were learned on the standby unit.',
        '30691              203.0.113.177',
        '85      no link    198.51.100.198'));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#1009 review: a header repeated over its rule, indented more than the row before it, heads the rows under it too: one value per run', withEngine(async (t, bridge) => {
    // Before (this round, first cut): the copy read as a line of its
    // words and the rows under it split word by word, col2…col13, silent.
    const head = '        Prefix   Name                      Port     Rx Pkts                     Admin Oper';
    const rule = ' -------------   ------------------------  -------  ------------------------    ----------';
    const rows = [
        ' 198.51.100.85   Fri Sep  7 22:26:54 2023  srv-963  Tue Oct  9 21:30:17 2022    vrf=378',
        ' 198.51.100.27   Tue Dec  8 09:17:05 2018  Gi0/40   Thu Jan  7 20:33:37 2018    id=408',
    ];
    const want = [
        ['198.51.100.85', 'Fri Sep  7 22:26:54 2023', 'srv-963', 'Tue Oct  9 21:30:17 2022', 'vrf=378'],
        ['198.51.100.27', 'Tue Dec  8 09:17:05 2018', 'Gi0/40', 'Thu Jan  7 20:33:37 2018', 'id=408'],
    ];
    const { r, fail } = await check(bridge, lines(head, rule, ...rows, head, rule, ...rows));
    assert.equal(r.gate1.passed, true, fail);
    same(records(r.samples[0].output), [...want, ...want]);
}));

test('#1009 review: a row with its first cell empty, alone in its table, is not read in order with its first chunk as the empty cell: gate 1 fails, as before', withEngine(async (t, bridge) => {
    // Before (this round, first cut): type "Nov 13 05:26:03", vlan5
    // "down", silent.
    const { r, fail } = await check(bridge, lines(
        'Type     Vlan5            Index',
        '-------  ---------------  -----------',
        '         Nov 13 05:26:03  down  72',
        'access   Aug 18 05:43:37  bravo  13',
        'lab-8    trunkxxxxxxxxxxxxxx bravo  99',
        '         Jun  3 20:45:56  standby  28',
        'none     Sep 19 23:55:03  spare  82',
        'trunk-1  Jan  9 19:12:11  active  39'));
    assert.equal(r.gate1.passed, false, fail);
}));

// A table whose rows hold values joined under their runs ("spare  49"
// under Peer's run), beside another sample whose table leaves rows
// unread (#1009 review r1015b MF2). The joined value's line reads any
// two words with a gap between them, so it reads those rows too:
// "eth66   77  bravo   id=946" as vlan, peer "77  bravo", last change.
const F705_S1 = lines(
    'Index    Next Hop   Index6  Port       Speed',
    '~~~~~~~  ~~~~~~~~   ~~~~~~  ~~~~~~~    ~~~~~~~~',
    'srv-980         9   281654  Gi0/14     cost=493',
    'eth66                   77  bravo      id=946',
    'eth48               580588  eth4       id=420',
    'srv-282       946     3960  srv-17     vrf=464',
    'alpha-8             300369  srv-252    vrf=8',
    'bravo-1              39510  srv-645    vrf=519');
const F705_S2 = lines(
    'Vlan      Peer         Last Change',
    '~~~~~~~~  ~~~~~~~~~~   ~~~~~~~~~~~~',
    'Gi0/20    spare  49    half duplex',
    'srv-598   active  76   half duplex',
    'eth80     core  48     full duplex',
    'eth89     up  32       no link',
    'alpha-8   lab  74      err disabled',
    'access-6  down  58     full duplex');
const F705_WANT = [
    ['Gi0/20', 'spare  49', 'half duplex'], ['srv-598', 'active  76', 'half duplex'], ['eth80', 'core  48', 'full duplex'],
    ['eth89', 'up  32', 'no link'], ['alpha-8', 'lab  74', 'err disabled'], ['access-6', 'down  58', 'full duplex'],
];
for (const keyValue of [false, true]) {
    test(`#1009 review: a line of values joined under their runs never reads another sample's unread rows: gate 1 fails, or no such record (key=value ${keyValue ? 'on' : 'off'})`, withEngine(async (t, bridge) => {
        const samples = [{ name: 's1', text: F705_S1 }, { name: 's2', text: F705_S2 }];
        const tpl = gc.heuristicTemplate(samples, { keyValue });
        const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic', keyValue });
        if (!r.gate1.passed) return;
        const got = r.samples.flatMap(s => records(s.output)).flatMap(values);
        assert.ok(!got.some(v => /^\d+ {2,}\S+$/.test(v)), `a row of s1 read by s2's line\n${JSON.stringify(got)}\n${tpl}`);
    }));
}

test('#1009 review twin: that table alone reads one value per run (key=value on)', withEngine(async (t, bridge) => {
    const samples = [{ name: 's1', text: F705_S2 }];
    const tpl = gc.heuristicTemplate(samples, { keyValue: true });
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic', keyValue: true });
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    same(records(r.samples[0].output), F705_WANT);
}));
