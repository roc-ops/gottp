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
