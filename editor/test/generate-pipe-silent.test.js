// Silent wrong values on "|" tables and marked rows in the Generate
// heuristic (#916, #918). Each case once gave a template that passed
// gate 1 and read a value into the wrong place. Each is now read right,
// left loud (an unmatched line, gate 1 fails), or, where structure can't
// tell the cases apart, pinned below as a known limit with the reason.
// Fixes are made by structure only (rules, frames, positions), never by
// cell text or value kinds.
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented.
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

const sample = (name, lines) => ({ name, text: lines.join('\n') + '\n' });

/**
 * run builds a template from samples (arrays of lines) and checks it on
 * them and on the unseen lines: { tpl, seen: gate 1 result and outputs,
 * unseen: the same for the unseen sample }.
 */
async function run(bridge, samples, unseen) {
    const ss = samples.map((l, i) => sample('s' + i, l));
    const tpl = gc.heuristicTemplate(ss);
    const seen = await gc.checkCandidate(bridge, { samples: ss }, tpl, { generator: 'heuristic' });
    const u = await gc.checkCandidate(bridge, { samples: [sample('u', unseen)] }, tpl, { generator: 'heuristic' });
    return { tpl, seen, unseen: { passed: u.gate1.passed, out: u.samples[0].output } };
}

// Records of out (nested lists and dicts) as [path, record] pairs.
function records(v, path = '', out = []) {
    if (Array.isArray(v)) v.forEach(x => records(x, path, out));
    else if (v && typeof v === 'object') {
        const leaves = Object.values(v).filter(x => typeof x !== 'object' || x === null);
        if (leaves.length) out.push([path, v]);
        Object.entries(v).forEach(([k, x]) => x && typeof x === 'object' && records(x, path + '/' + k, out));
    }
    return out;
}
const vals = rec => Object.values(rec).filter(x => typeof x !== 'object' || x === null).map(String);
const has = (rec, cells) => cells.every(x => vals(rec).includes(String(x)));

// --- #916 item 3: a marked row is a row, not a section -------------------

// A row whose first word carries a mark ("*", "!", ">", glued on) one
// column left of its unmarked neighbours: on base the marked row opened
// a section and the rows under it were read as its children, so a value
// ended up in the wrong record without a finding. Now each line is one
// record of one table (or gate 1 fails).
const mk = (m, a, b, c) => (m + a).padEnd(14) + b.padEnd(14) + c;
const MARKED = [
    {
        name: 'no header, "!" marks',
        samples: [[mk('!', 'eth481', 'auto', '1089'), mk(' ', 'te1/482', 'up', '21'), mk('!', 'te1/483', 'down', '199')]],
        seenRows: [['481', 'auto', '1089'], ['482', 'up', '21'], ['483', 'down', '199']],
        unseen: [mk('!', 'Gi0/484', 'up', '2753'), mk(' ', 'te1/485', 'up', '961'), mk(' ', 'eth486', 'down', '1995')],
        rows: [['484', 'up', '2753'], ['485', 'up', '961'], ['486', 'down', '1995']],
    },
    {
        name: 'header, first row ">" marked',
        samples: [[' Port          Status        Vlan', '>eth461        auto          2062', ' Gi0/462       auto          2199', '>Gi0/463       full          1644', '>eth464        down          3358']],
        seenRows: [['461', 'auto', '2062'], ['462', 'auto', '2199'], ['463', 'full', '1644'], ['464', 'down', '3358']],
        unseen: [' Port          Status        Vlan', '>eth465        down          199', ' eth466        up            3961', ' eth467        auto          547'],
        rows: [['465', 'down', '199'], ['466', 'up', '3961'], ['467', 'auto', '547']],
    },
    // #916 item 3 leftovers (r937a, mark878): a marked row over an
    // unmarked one whose first word is of another kind ("!eth604" over
    // " Gi0/605") was cut off from it, and the unmarked row was read as
    // more values of the marked row's record; under a header, the last
    // row ("eth848") was read into a group of its own.
    {
        name: 'no header, "!eth604" over " Gi0/605"',
        samples: [[mk('!', 'Gi0/603', 'full', '3712'), mk('!', 'eth604', 'down', '3983'), mk(' ', 'Gi0/605', 'down', '1864')]],
        seenRows: [['603', 'full', '3712'], ['604', 'down', '3983'], ['605', 'down', '1864']],
        unseen: [mk('!', 'eth606', 'auto', '1183'), mk(' ', 'te1/607', '192.0.2.237', '3169'), mk(' ', 'te1/608', '192.0.2.161', '893')],
        rows: [['606', 'auto', '1183'], ['607', '192.0.2.237', '3169'], ['608', '192.0.2.161', '893']],
    },
    {
        name: 'header, "*" marked first row, "eth848" last',
        samples: [[' Name          Mode          Speed         Vlan', '*Gi0/846       full          auto          1451', ' Gi0/847       down          192.0.2.235   1979', ' eth848        full          down          3694']],
        seenRows: [['846', 'auto', '1451'], ['847', '192.0.2.235', '1979'], ['848', 'down', '3694']],
        unseen: [' Name          Mode          Speed         Vlan', '*te1/849       192.0.2.69    up            295', ' Gi0/850       192.0.2.135   auto          429', ' te1/851       auto          full          3101'],
        rows: [['849', 'up', '295'], ['850', 'auto', '429'], ['851', 'full', '3101']],
    },
];

// Which rows (by index in rows) a record holds: the row's last two cells
// and the digits of its first.
function rowsIn(rec, rows) {
    const v = vals(rec).join(' ');
    return rows.map((r, k) => (v.includes(r[0]) && has(rec, r.slice(1)) ? k : -1)).filter(k => k >= 0);
}
// oneEach: every row is in exactly one record, alone, and all records sit
// at one path (one table).
function oneEach(out, rows, why) {
    const recs = records(out);
    const paths = new Set();
    rows.forEach((row, k) => {
        const at = recs.filter(([, rec]) => rowsIn(rec, rows).includes(k));
        assert.equal(at.length, 1, `row ${k} in ${at.length} records\n${why}\n${JSON.stringify(out)}`);
        assert.deepEqual(rowsIn(at[0][1], rows), [k], `row ${k} shares a record\n${why}\n${JSON.stringify(out)}`);
        paths.add(at[0][0]);
    });
    assert.equal(paths.size, 1, `rows read at ${[...paths].join(', ')}\n${why}`);
}

for (const c of MARKED) {
    test(`marked rows (#916 item 3): ${c.name}: each row one record, one table, or loud`, withEngine(async (t, bridge) => {
        const r = await run(bridge, c.samples, c.unseen);
        assert.equal(r.seen.gate1.passed, true, r.tpl);
        oneEach(r.seen.samples[0].output, c.seenRows, r.tpl);
        if (r.unseen.passed) oneEach(r.unseen.out, c.rows, r.tpl);
    }));
}

// --- #918 item 1 / #932 note (a): a header proven by its own rule --------

const W = 8;
const prow = cs => '|' + cs.map(c => ' ' + c.padEnd(W - 1)).join('|') + '|';
const prule = (n, ch, j) => j + Array(n).fill(ch.repeat(W)).join(j) + j;
function table(style, head, rows) {
    const n = head.length;
    if (style === 'md') return [prow(head), prule(n, '-', '|'), ...rows.map(prow), ''];
    const top = prule(n, '-', '+');
    return [top, prow(head), prule(n, style === 'eq' ? '=' : '-', '+'), ...rows.map(prow), top, ''];
}
// wrongs: a header read as a row, or a row read where another table's
// rows are.
function wrongs(out, tables) {
    const bad = [];
    const recs = records(out);
    tables.forEach(([h, rows], k) => {
        recs.forEach(([p, rec]) => {
            if (has(rec, h)) bad.push(`header ${h.join('|')} read as a row at ${p}`);
        });
        const own = new Set(recs.filter(([, rec]) => rows.some(R => has(rec, R))).map(([p]) => p));
        tables.forEach(([, others], j) => {
            if (j === k) return;
            recs.forEach(([p, rec]) => {
                if (own.has(p) && others.some(R => has(rec, R)) && !rows.some(R => has(rec, R))) bad.push(`row of table ${j} read with table ${k} at ${p}`);
            });
        });
    });
    return bad;
}

for (const style of ['md', 'eq']) {
    for (const [pos, cap] of [['first', 'Mgmt'], ['last', 'Total']]) {
        const P = (rows, v) => (pos === 'first' ? [[cap, v], ...rows] : [...rows, [cap, v]]);
        const fans = [['fan1', 'ok'], ['fan2', 'failed']];
        // A capitalized row under a header over its own rule: the same
        // lines may be rows over a totals rule ("| Mgmt | ok |" / "| Psu
        // | failed |" / "+===+" / "| Total | 2 |", r937a A4), so the
        // block is in doubt: loud, never the header read as a row (base)
        // nor rows dropped as a header.
        test(`ruled header (#918 item 1): ${style} table, "${cap}" row ${pos}: loud, or every row read and no header as a row`, withEngine(async (t, bridge) => {
            const seen = table(style, ['Fan', 'Status'], P(fans, '2'));
            const unseen = table(style, ['Fan', 'Status'], P([['fan3', 'ok']], '1'));
            const r = await run(bridge, [seen], unseen);
            if (r.seen.gate1.passed) {
                assert.deepEqual(wrongs(r.seen.samples[0].output, [[['Fan', 'Status'], fans]]), [], r.tpl);
                const recs = records(r.seen.samples[0].output);
                for (const R of [...fans, [cap, '2']]) assert.ok(recs.some(([, rec]) => has(rec, R)), `${R.join('|')} not read\n${r.tpl}`);
            }
            if (r.unseen.passed) {
                assert.deepEqual(wrongs(r.unseen.out, [[['Fan', 'Status'], [['fan3', 'ok']]]]), [], r.tpl);
                const recs = records(r.unseen.out);
                for (const R of [['fan3', 'ok'], [cap, '1']]) assert.ok(recs.some(([, rec]) => has(rec, R)), `${R.join('|')} not read\n${r.tpl}`);
            }
        }));
        test(`ruled header (#932 note a): two ${style} tables of one width, "${cap}" row ${pos} in both: never silent`, withEngine(async (t, bridge) => {
            const a = [['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]];
            const b = [['Fan', 'Status'], fans];
            const mk = (x, y, vx, vy) => [...table(style, x[0], P(x[1], vx)), ...table(style, y[0], P(y[1], vy))];
            const r = await run(bridge, [mk(a, b, '69', '2')], mk([a[0], [['cpu0', '40']]], [b[0], [['fan3', 'ok']]], '40', '1'));
            const tables = [[a[0], [...a[1], ['cpu0', '40']]], [b[0], [...b[1], ['fan3', 'ok']]]];
            if (r.seen.gate1.passed) assert.deepEqual(wrongs(r.seen.samples[0].output, tables), [], r.tpl);
            if (r.unseen.passed) assert.deepEqual(wrongs(r.unseen.out, tables), [], r.tpl);
        }));
    }
}

// Rows right over a rule used once, a totals row under it (r937a A4, A5,
// B6): no header there, the rows' words capitalized. A header can't be
// told from these by structure, so the block is loud or read right, and
// no row is dropped as a header line.
const TOTALS = [
    ['eq', ['+--------+--------+', '| Mgmt   | ok     |', '| Psu    | failed |', '+========+========+', '| Total  | 2      |', '+--------+--------+']],
    ['md', ['| Mgmt   | ok     |', '| Psu    | failed |', '|--------|--------|', '| Total  | 2      |', '']],
    ['eq one row', ['+--------+--------+', '| Mgmt   | ok     |', '+========+========+', '| Total  | 1      |', '+--------+--------+']],
];
for (const [name, lines] of TOTALS) {
    test(`rows over a totals rule (r937a): ${name}: loud, or every row read`, withEngine(async (t, bridge) => {
        const r = await run(bridge, [lines], lines);
        if (!r.seen.gate1.passed) return;
        const recs = records(r.seen.samples[0].output);
        for (const L of lines.filter(x => /^\| [A-Z]/.test(x))) {
            const cells = L.split('|').map(c => c.trim()).filter(Boolean);
            assert.ok(recs.some(([, rec]) => has(rec, cells)), `${cells.join('|')} dropped\n${r.tpl}`);
        }
    }));
}
test('rows over a totals rule (r937a B6): two samples, the rule once in one and twice in the other: no row dropped', withEngine(async (t, bridge) => {
    const s1 = ['+--------+--------+', '| Mgmt   | ok     |', '| Psu    | failed |', '+========+========+', '| Total  | 2      |', '+--------+--------+'];
    const s2 = ['+--------+--------+', '| Mgmt   | ok     |', '+========+========+', '| Psu    | failed |', '+========+========+', '| Total  | 2      |', '+--------+--------+'];
    const ss = [sample('a', s1), sample('b', s2)];
    const tpl = gc.heuristicTemplate(ss);
    const res = await gc.checkCandidate(bridge, { samples: ss }, tpl, { generator: 'heuristic' });
    if (!res.gate1.passed) return;
    res.samples.forEach(s => {
        const recs = records(s.output);
        for (const R of [['Mgmt', 'ok'], ['Psu', 'failed'], ['Total', '2']]) assert.ok(recs.some(([, rec]) => has(rec, R)), `${R.join('|')} dropped in ${s.name}\n${tpl}`);
    });
}));
// An in-doubt block is no table, but a same-width table under another
// header beside it, in the same sample or another, must not read its
// rows: both stay loud, as on base (r937b D1-D9).
{
    const T = '+--------+--------+', E = '+========+========+', M = '|--------|--------|';
    const r2 = (a, b) => '| ' + a.padEnd(7) + '| ' + b.padEnd(7) + '|';
    const H = [T, r2('Fan', 'Status'), E, r2('Mgmt', 'ok'), r2('Psu', 'failed'), T];
    const P = [T, r2('Port', 'State'), E, r2('rear', 'ok'), r2('side', 'failed'), T];
    const cases = [
        ['two samples, "+===+" both', [H, P]],
        ['two samples, other one markdown', [H, [r2('Port', 'State'), M, r2('rear', 'ok'), r2('side', 'failed')]]],
        ['two samples, other one "+---+"', [H, [T, r2('Port', 'State'), T, r2('rear', 'ok'), r2('side', 'failed'), T]]],
        ['one sample, in-doubt block first', [[...H, '', ...P]]],
        ['one sample, in-doubt block second', [[...P, '', ...H]]],
        ['totals row in doubt', [[T, r2('Fan', 'Count'), E, r2('Total', '740'), T], [T, r2('Port', 'State'), E, r2('rear', 'ok'), T]]],
    ];
    for (const [name, samples] of cases) {
        test(`in-doubt block beside a same-width table (r937b): ${name}: loud`, withEngine(async (t, bridge) => {
            const ss = samples.map((l, i) => sample('s' + i, l));
            const tpl = gc.heuristicTemplate(ss);
            const res = await gc.checkCandidate(bridge, { samples: ss }, tpl, { generator: 'heuristic' });
            assert.equal(res.gate1.passed, false, tpl);
        }));
    }
}

// A real two-line header over a markdown "|---|" rule, framed or not,
// reads right (r937b S1-S4): the rule does not make stacked lines rows.
{
    const r3 = (...c) => '| ' + c.map(x => x.padEnd(7)).join('| ') + '|';
    const M2 = '|--------|--------|', M3 = '|--------|--------|--------|', T3 = '+--------+--------+--------+';
    const cases = [
        ['two columns', [r3('Port', 'Admin'), r3('', 'Status'), M2, r3('eth0', 'up'), r3('eth1', 'down')], [['eth0', 'up'], ['eth1', 'down']]],
        ['three columns', [r3('Port', 'Admin', 'Oper'), r3('Name', 'Status', 'Status'), M3, r3('eth0', 'up', 'down'), r3('eth1', 'down', 'up')], [['eth0', 'up', 'down'], ['eth1', 'down', 'up']]],
        ['framed', [T3, r3('Port', 'Admin', 'Oper'), r3('Name', 'Status', 'Status'), M3, r3('eth0', 'up', 'down'), r3('eth1', 'down', 'up'), T3], [['eth0', 'up', 'down'], ['eth1', 'down', 'up']]],
        ['units line', [r3('Slot', 'Temp', 'Fan'), r3('', '(C)', '(rpm)'), M3, r3('1', '41', '3200'), r3('2', '44', '3300')], [['1', '41', '3200'], ['2', '44', '3300']]],
    ];
    for (const [name, lines, rows] of cases) {
        test(`stacked header over a markdown rule (r937b): ${name}: gate 1 passes, every row read, no header line a row`, withEngine(async (t, bridge) => {
            const ss = [sample('s0', lines)];
            const tpl = gc.heuristicTemplate(ss);
            const res = await gc.checkCandidate(bridge, { samples: ss }, tpl, { generator: 'heuristic' });
            assert.equal(res.gate1.passed, true, tpl);
            const recs = records(res.samples[0].output);
            for (const R of rows) assert.ok(recs.some(([, rec]) => has(rec, R)), `${R.join('|')} dropped\n${tpl}`);
            assert.ok(!recs.some(([, rec]) => has(rec, ['Port']) || has(rec, ['Slot'])), tpl);
        }));
    }
}

// --- #942: a markdown header and rule, a blank line, then rows ------------

// The rows sat in a block of their own, read as a title (dropped), and the
// header alone matched as a header-only table: {} with gate 1 passing.
// Rows of the header's "|" positions after the blank are its rows now.
const MB = [
    { name: 'two columns', head: ['Port', 'Status'], rows: [['eth0', 'up'], ['eth1', 'down']], unseen: [['eth5', 'up']] },
    { name: 'three columns', head: ['Port', 'Status', 'Speed'], rows: [['eth0', 'up', '1G'], ['eth1', 'down', '10G']], unseen: [['eth6', 'up', '1G']] },
];
// The same with frames: a top frame and a "+===+" or "+---+" rule over the
// header, a closing frame under the rows; and rows followed by a text line.
const MB_STYLES = {
    md: (h, rows) => [prow(h), prule(h.length, '-', '|'), '', ...rows.map(prow), ''],
    'md, two blank lines': (h, rows) => [prow(h), prule(h.length, '-', '|'), '', '', ...rows.map(prow), ''],
    'md, then a text line': (h, rows) => [prow(h), prule(h.length, '-', '|'), '', ...rows.map(prow), 'Total: ' + rows.length, ''],
    '"+===+", no frames': (h, rows) => [prow(h), prule(h.length, '=', '+'), '', ...rows.map(prow), ''],
    '"+===+" framed': (h, rows) => [prule(h.length, '-', '+'), prow(h), prule(h.length, '=', '+'), '', ...rows.map(prow), prule(h.length, '-', '+'), ''],
};
// One sample of the shape: only cell text would tell the header from a
// data row over its totals rule (below, #949 M2), so it is ambiguous:
// loud, never {} with gate 1 passing.
test('#942: header, rule, blank line, rows, one sample: loud', withEngine(async (t, bridge) => {
    for (const [style, draw] of Object.entries(MB_STYLES)) for (const c of MB) {
        const r = await run(bridge, [draw(c.head, c.rows)], draw(c.head, c.unseen));
        assert.equal(r.seen.gate1.passed, false, `${style}, ${c.name}\n${r.tpl}`);
    }
}));

// Two samples: the header repeated in both proves it (#949).
for (const [style, draw] of Object.entries(MB_STYLES)) {
    test(`#942: ${style} header, rule, blank line, rows, two samples: every row read`, withEngine(async (t, bridge) => {
        const lines = rows => draw(['Port', 'Status'], rows);
        const ss = [lines([['eth0', 'up'], ['eth1', 'down']]), lines([['eth2', 'up']])];
        const r = await run(bridge, ss, lines([['eth3', 'down']]));
        assert.equal(r.seen.gate1.passed, true, r.tpl);
        const recs = r.seen.samples.flatMap(x => records(x.output));
        for (const R of [['eth0', 'up'], ['eth1', 'down'], ['eth2', 'up']]) assert.ok(recs.some(([, rec]) => has(rec, R)), `${R.join('|')} dropped\n${r.tpl}`);
        assert.ok(!recs.some(([, rec]) => has(rec, ['Port'])), r.tpl);
        assert.equal(r.unseen.passed, true, r.tpl);
        assert.ok(records(r.unseen.out).some(([, rec]) => has(rec, ['eth3', 'down'])), r.tpl);
    }));
}

// A capitalized row after the blank line: right under the rule it would
// be in doubt (a total under a totals rule, r937a), but a total sits
// right under its rule, so the blank line proves the header.
test('#942: "+===+" header, blank line, a capitalized row, two samples: read under the header', withEngine(async (t, bridge) => {
    const lines = row => [prow(['Port', 'Status', 'Speed']), prule(3, '=', '+'), '', prow(row), ''];
    const r = await run(bridge, [lines(['Psu', 'down', '72']), lines(['Core', 'up', '58'])], lines(['Rear', 'idle', '9']));
    assert.equal(r.seen.gate1.passed, true, r.tpl);
    r.seen.samples.forEach((x, q) => assert.ok(records(x.output).some(([, rec]) => has(rec, [['Psu', 'down', '72'], ['Core', 'up', '58']][q])), r.tpl));
    assert.ok(!r.seen.samples.some(x => records(x.output).some(([, rec]) => has(rec, ['Port']))), r.tpl);
}));

test('#942: the same table without the blank line, two samples, gives the same template', () => {
    const draw = (gap, rows) => [prow(['Port', 'Status']), prule(2, '-', '|'), ...(gap ? [''] : []), ...rows.map(prow), ''];
    const A = [['eth0', 'up'], ['eth1', 'down']], B = [['eth2', 'up']];
    const tpl = gap => gc.heuristicTemplate([sample('a', draw(gap, A)), sample('b', draw(gap, B))]);
    assert.equal(tpl(true), tpl(false));
});

// --- #949: twins of the #942 shape that must not join ----------------------

// Two header-only tables of one width, a blank line between: the second
// one's own rule is no closing frame of rows (#949 M1). Read as base did:
// nothing, no header a row.
{
    const H1 = ['Port', 'Status', 'Speed'], H2 = ['Name', 'Mode', 'Vlan'];
    const forms = {
        md: [prow(H1), prule(3, '-', '|'), '', prow(H2), prule(3, '-', '|'), ''],
        '"+===+"': [prow(H1), prule(3, '=', '+'), '', prow(H2), prule(3, '=', '+'), ''],
        '"+===+" under a top frame': [prule(3, '-', '+'), prow(H1), prule(3, '=', '+'), '', prow(H2), prule(3, '=', '+'), ''],
    };
    for (const [name, lines] of Object.entries(forms)) {
        test(`#949 M1: two header-only tables of one width (${name}), a blank line between: no header read as a row`, withEngine(async (t, bridge) => {
            const r = await run(bridge, [lines], lines);
            assert.equal(r.seen.gate1.passed, true, r.tpl);
            const recs = records(r.seen.samples[0].output);
            assert.ok(!recs.some(([, rec]) => has(rec, ['Port']) || has(rec, ['Name'])), `${r.tpl}\n${JSON.stringify(r.seen.samples[0].output)}`);
        }));
    }
}

// A data row over its own totals rule, a blank line, then totals (#949
// M2, M3). With two samples the leading row differs, so it is no header:
// every row read, as base reads it.
{
    const T0 = prule(3, '-', '+'), EQ = prule(3, '=', '+'), MD = prule(3, '-', '|');
    const forms = {
        '"+===+" framed': (r0, tots) => [T0, prow(r0), EQ, '', ...tots.map(prow), T0, ''],
        '"+===+", no frames': (r0, tots) => [prow(r0), EQ, '', ...tots.map(prow), ''],
        md: (r0, tots) => [prow(r0), MD, '', ...tots.map(prow), ''],
        '"+===+" framed, two totals': (r0, tots) => [T0, prow(r0), EQ, '', ...tots.map(prow), prow(['Avg', '1', '4']), T0, ''],
    };
    for (const [name, draw] of Object.entries(forms)) {
        test(`#949 M3: a row over its totals rule, blank line, totals (${name}), two samples: every row read`, withEngine(async (t, bridge) => {
            const a = [['Mgmt', 'ok', '3'], [['Total', '2', '9']]], b = [['psu', 'up', '4'], [['Total', '1', '4']]];
            const ss = [draw(...a), draw(...b)];
            const r = await run(bridge, ss, draw(['Core', 'down', '7'], [['Total', '3', '7']]));
            assert.equal(r.seen.gate1.passed, true, r.tpl);
            [a, b].forEach(([r0, tots], q) => {
                const recs = records(r.seen.samples[q].output);
                for (const R of [r0, ...tots]) assert.ok(recs.some(([, rec]) => has(rec, R)), `${R.join('|')} dropped in sample ${q}\n${r.tpl}`);
            });
        }));
    }
    // The same data row leading every sample is repeated as a header is:
    // repetition is the only evidence, so it is taken as the header. Under
    // a markdown rule (or a framed "+===+" one) it is dropped with gate 1
    // passing (sweepT seed 1949: two samples of 2 and 3 rows); under an
    // unframed "+===+" rule the line is unmatched, loud, though base read
    // it right (a false finding, r949b).
    test('known limit (#949): the same data row over its totals rule in every sample, unframed "+===+": loud', withEngine(async (t, bridge) => {
        const draw = tot => [prow(['Mgmt', 'ok', '3']), prule(3, '=', '+'), '', prow(tot), ''];
        const r = await run(bridge, [draw(['Total', '2', '9']), draw(['Total', '3', '9'])], draw(['Total', '4', '9']));
        assert.equal(r.seen.gate1.passed, false, r.tpl);
    }));
    test('known limit (#949): the same data row over its totals rule in every sample, markdown rule: dropped with gate 1 passing', withEngine(async (t, bridge) => {
        const s1 = [prow(['Core', 'ok']), prule(2, '-', '|'), '', prow(['Total', '5']), ''];
        const s2 = [prow(['Core', 'ok']), prule(2, '-', '|'), '', prow(['Total', '5']), prow(['Avg', '1']), ''];
        const r = await run(bridge, [s1, s2], s1);
        assert.equal(r.seen.gate1.passed, true, r.tpl);
        assert.ok(!records(r.seen.samples[0].output).some(([, rec]) => has(rec, ['Core', 'ok'])), `now read; update the pin\n${r.tpl}`);
    }));
    // One sample: the same lines as #942's header, rule, blank line, a
    // row, so loud as that is. Base read most of these right: a known
    // false finding, chosen over reading either one wrong (#949 M2).
    test('known limit (#949 M2): a row over its totals rule, blank line, totals, one sample: loud', withEngine(async (t, bridge) => {
        for (const [name, draw] of Object.entries(forms)) {
            const lines = draw(['Mgmt', 'ok', '3'], [['Total', '2', '9']]);
            const r = await run(bridge, [lines], lines);
            assert.equal(r.seen.gate1.passed, false, `${name}\n${r.tpl}`);
        }
    }));
}

// --- Known limits: structure can't tell the cases apart --------------------
// Each pins today's result. A change that makes one loud or right should
// update the pin; one that turns a right read here into a finding is a
// regression elsewhere (the cases it can't be told from).

// #918 item 2 (r912a M1d, M3d): under a plain "+---+" rule that also
// frames the rows, a header line is drawn exactly as a capitalized row on
// top of a page is. Reading it as a header would drop that row silently,
// so it is read as a row.
test('known limit (#918 item 2): plain "+---+" table with a "Mgmt" row: header read as a row', withEngine(async (t, bridge) => {
    const seen = table('framed', ['Fan', 'Status'], [['Mgmt', '2'], ['fan1', 'ok'], ['fan2', 'failed']]);
    const unseen = table('framed', ['Fan', 'Status'], [['Mgmt', '1'], ['fan3', 'ok']]);
    const r = await run(bridge, [seen], unseen);
    assert.equal(r.seen.gate1.passed, true, r.tpl);
    assert.ok(records(r.seen.samples[0].output).some(([, rec]) => has(rec, ['Fan', 'Status'])), r.tpl);
}));

// #916 item 1: an unframed two-column "|" table without a rule. Nothing
// but the cell text sets the first line apart from the rows, so it is
// read as one more row.
test('known limit (#916 item 1): unframed two-column "|" table, no rule: header read as a row', withEngine(async (t, bridge) => {
    const r = await run(bridge, [['| Port | Speed |', '| eth0 | 1G    |', '| eth1 | 10G   |']], ['| Port | Speed |', '| eth7 | 1G    |']);
    assert.equal(r.seen.gate1.passed, true, r.tpl);
    assert.ok(records(r.seen.samples[0].output).some(([, rec]) => has(rec, ['Port', 'Speed'])), r.tpl);
}));

// #918 item 3: a one-row box under plain "+---+" frames, beside a headed
// table of the same width, is the same lines as a header-only table; an
// unseen row in that box is read under the other table's header.
// Treating the box as loud made valid header-only tables fail gate 1.
const N2_SEEN = ['+-------+-------+-------+', '| 1/3   | failed| 0     |', '+-------+-------+-------+', '',
    '+-------+-------+-------+', '| Name  | Addr  | Speed |', '+-------+-------+-------+', '| 7/40  | 6396  | n/a   |',
    '+-------+-------+-------+', '| eth5  | auto  | n/a   |', '+-------+-------+-------+', '| ge0   | 41    | 75G   |', '+-------+-------+-------+', ''];
const N2_UNSEEN = [...N2_SEEN.slice(0, 3), '| eth3  | 0     | 10G   |', '+-------+-------+-------+', ...N2_SEEN.slice(3)];
test('known limit (#918 item 3): one-row "+---+" box beside a same-width table: an unseen row in it is read as that table\'s', withEngine(async (t, bridge) => {
    const r = await run(bridge, [N2_SEEN], N2_UNSEEN);
    assert.equal(r.seen.gate1.passed, true, r.tpl);
    assert.equal(r.unseen.passed, true, r.tpl);
    assert.ok(records(r.unseen.out).some(([, rec]) => has(rec, ['eth3', '10G'])), r.tpl);
}));

// #918 item 4 and #932 note (b): a scoped group has no line of its own
// at the end of its table, so it stays open over an unseen table of the
// same width that follows; that table's rows are read into it. The
// unseen table's header line is unmatched, so the input is still loud.
test('known limit (#918 item 4): an unseen same-width table after a group: rows read into it, header line loud', withEngine(async (t, bridge) => {
    const fans = ['| Fan    | Status |', '|--------|--------|', '| fan1   | ok     |', '| fan2   | failed |', ''];
    const r = await run(bridge, [fans], [...fans, '| Psu    | State  |', '|--------|--------|', '| psu1   | ok     |', '']);
    assert.equal(r.seen.gate1.passed, true, r.tpl);
    assert.equal(r.unseen.passed, false, r.tpl);
}));

// r937a B3: two rows stacked over a markdown "|---|" rule are drawn
// exactly as a two-line header over one (r937b S1-S4, read right above),
// so they are read as a header and dropped. Only cell text sets them apart.
test('known limit (r937a B3): rows stacked over a markdown rule are read as a header', withEngine(async (t, bridge) => {
    const lines = ['| mgmt   | up     |', '| lo0    | down   |', '|--------|--------|', '| Total  | 2      |', ''];
    const r = await run(bridge, [lines], lines);
    assert.equal(r.seen.gate1.passed, true, r.tpl);
    const recs = records(r.seen.samples[0].output);
    assert.ok(recs.some(([, rec]) => has(rec, ['Total', '2'])), r.tpl);
    assert.ok(!recs.some(([, rec]) => has(rec, ['mgmt'])), r.tpl);
}));

// #943 (sweepA of #937): rows right over a header's own rule ("+===+" or
// "|---|") are drawn exactly as a header over that rule is. In one sample
// a lowercase header ("| name | state |") and its rows read right, and
// these are the same lines with the same positions, rules and spacing, so
// reading them as rows would drop a valid header's rows. Only the cell text
// sets them apart, and that is never used. With a second sample (the
// header repeats, the rows don't) or a capitalized row under the header
// whose shape clashes, the block is loud.
// #943 closes as this documented known limit (owner, 2026-12-15). The
// shape: one sample, lowercase rows of a table's cell count right over
// its "+===+" or "|---|" rule, rows under it. Why it can't be told apart:
// a lowercase header over its rule is the same lines, positions, rule
// and spacing; only the cells' text differs. What a user sees: gate 1
// passes, the rows over the rule are read as the header (their values
// are missing from the output and their text names the columns), and
// the rows under the rule are read.
const KW = 8;
const krow = cs => '|' + cs.map(c => ' ' + c.padEnd(KW - 1)).join('|') + '|';
const krule = (ch, j) => j + Array(2).fill(ch.repeat(KW)).join(j) + j;
const KT = krule('-', '+');
const KE = krule('=', '+');
const KNOWN_943 = [
    { name: 'headerless "+===+" table', lines: [KT, krow(['mgmt', 'ok']), krow(['psu', 'up']), KE, krow(['Total', '2']), KT], dropped: ['mgmt', 'ok'] },
    { name: 'headerless "|---|" table', lines: [krow(['mgmt', 'ok']), krule('-', '|'), krow(['Total', '2'])], dropped: ['mgmt', 'ok'] },
    { name: 'second page over its own "+===+" after a blank line', lines: [KT, krow(['Fan', 'Status']), KE, krow(['mgmt', 'ok']), KT, '', KT, krow(['psu', 'up']), KE, krow(['Total', '2']), KT], dropped: ['psu', 'up'] },
    { name: 'second table over its own "+===+" right after a frame', lines: [KT, krow(['Fan', 'Status']), KE, krow(['mgmt', 'ok']), KT, KT, krow(['psu', 'up']), KE, krow(['Total', '2']), KT], dropped: ['psu', 'up'] },
];
for (const c of KNOWN_943) {
    test(`known limit (#943): ${c.name}, lowercase rows over the rule, one sample: read as a header`, withEngine(async (t, bridge) => {
        const r = await run(bridge, [c.lines], c.lines);
        assert.equal(r.seen.gate1.passed, true, r.tpl);
        const recs = records(r.seen.samples[0].output);
        assert.ok(recs.some(([, rec]) => has(rec, ['Total', '2'])), r.tpl);
        assert.ok(!recs.some(([, rec]) => has(rec, c.dropped)), r.tpl);
    }));
}

// #942 under a plain "+---+" rule: a framed header box, a blank line, then
// rows and a closing frame. Under that rule a header is drawn as a row on
// top of a page is (#918 item 2): joining the rows to it made valid tables
// (a capitalized first row under the header) loud. Left as before: the
// header box is a header-only table, and rows of names and words only are
// read as a title, dropped; rows with numbers are read as rows. Unseen
// rows are unmatched (loud).
test('known limit (#942): plain "+---+" header box, blank line, rows: rows of words read as a title', withEngine(async (t, bridge) => {
    const T0 = prule(2, '-', '+');
    const lines = rows => [T0, prow(['Fan', 'State']), T0, '', ...rows.map(prow), T0, ''];
    const r = await run(bridge, [lines([['front', 'down'], ['rear', 'idle']])], lines([['mgmt', 'ok'], ['psu', 'up'], ['core', 'down']]));
    assert.equal(r.seen.gate1.passed, true, r.tpl);
    assert.ok(!records(r.seen.samples[0].output).some(([, rec]) => has(rec, ['front', 'down'])), r.tpl);
    assert.equal(r.unseen.passed, false, r.tpl);
}));

// --- #944 items 1 and 3: a header's place, its rule used again ------------

// A line at its block's start (or right under a frame) over a header's own
// rule ("+===+" or a markdown "|---|") with rows right under that rule
// stands where a header does. When the rule is used again further down
// (a second table drawn right under the first's closing frame, #944 item
// 1; a totals row between two such rules, item 3), the header is not
// proven, and the line was read as a plain row of a header-less table:
// tables of one width under different headers merged into one group with
// gate 1 passing. Such a block is now in doubt: loud, or read right.
// silentWrongs: gate 1 passes on samples whose tables are [header, rows]
// lists, and a header is read as a row or a row read with another table's.
async function silentWrongs(bridge, samples, tablesOf) {
    const ss = samples.map((l, i) => sample('s' + i, l));
    const tpl = gc.heuristicTemplate(ss);
    const res = await gc.checkCandidate(bridge, { samples: ss }, tpl, { generator: 'heuristic' });
    if (!res.gate1.passed) return { tpl, bad: [] };
    const bad = res.samples.flatMap((s, q) => {
        const recs = records(s.output);
        const missing = tablesOf[q].flatMap(([, rows]) => rows.filter(R => !recs.some(([, rec]) => has(rec, R))).map(R => `${R.join('|')} not read in s${q}`));
        return [...missing, ...wrongs(s.output, tablesOf[q])];
    });
    return { tpl, bad };
}
{
    const r3 = (...c) => '| ' + c.map(x => x.padEnd(7)).join('| ') + '|';
    const T3 = prule(3, '-', '+'), E3 = prule(3, '=', '+');
    const A = ['Port', 'Rate', 'Temp'], B = ['Lane', 'Rpm', 'Temp'];
    const ar = [['eth1', 'failed', '30'], ['eth0', 'up', '44']], br = [['top', '83', '85'], ['side', '24', '67']];
    const ar2 = [['te1/3', 'ok', '66']], br2 = [['rear', '46', '17'], ['psu', '0', '28']];
    // Item 1: "+===+" tables drawn back to back, one closing frame between
    // (no top frame, no blank line), headers sharing a word ("Temp").
    const glued = (top, a, b) => [...(top ? [T3] : []), r3(...A), E3, ...a.map(x => r3(...x)), T3, r3(...B), E3, ...b.map(x => r3(...x)), T3, ''];
    for (const top of [false, true]) {
        for (const ns of [1, 2]) {
            test(`#944 item 1: "+===+" tables back to back${top ? ' under a top frame' : ''}, headers sharing a word, ${ns} sample(s): never silent`, withEngine(async (t, bridge) => {
                const samples = [glued(top, ar, br), glued(top, ar2, br2)].slice(0, ns);
                const tablesOf = [[[A, ar], [B, br]], [[A, ar2], [B, br2]]];
                const { tpl, bad } = await silentWrongs(bridge, samples, tablesOf);
                assert.deepEqual(bad, [], tpl);
            }));
        }
    }
    // Item 3: a totals row between the header's rule and the same rule
    // again, the rows under that ("| Total | 69 |" between two "|---|"
    // rules), in two tables of one width.
    const r2 = (...c) => '| ' + c.map(x => x.padEnd(7)).join('| ') + '|';
    const STY = {
        md: (h, tot, rows) => [r2(...h), prule(2, '-', '|'), r2(...tot), prule(2, '-', '|'), ...rows.map(x => r2(...x)), ''],
        eq: (h, tot, rows) => [r2(...h), prule(2, '=', '+'), r2(...tot), prule(2, '=', '+'), ...rows.map(x => r2(...x)), prule(2, '-', '+'), ''],
        'eq framed': (h, tot, rows) => [prule(2, '-', '+'), r2(...h), prule(2, '=', '+'), r2(...tot), prule(2, '=', '+'), ...rows.map(x => r2(...x)), prule(2, '-', '+'), ''],
    };
    const P = ['Psu', 'Rate'], L = ['Lane', 'Mode'];
    const pr = [['top', 'idle'], ['psu', 'ok'], ['front', 'auto']], lr = [['te1/3', 'up']];
    // Rows, the rule again, then the total: one row over the rule is
    // "unsure" (a header or a row), left unmatched with its total, and the
    // other table's group read them (B3 "over", sweep944).
    const OVER = {
        'eq framed': (h, tot, rows) => [prule(2, '-', '+'), r2(...h), prule(2, '=', '+'), ...rows.map(x => r2(...x)), prule(2, '=', '+'), r2(...tot), prule(2, '-', '+'), ''],
        md: (h, tot, rows) => [r2(...h), prule(2, '-', '|'), ...rows.map(x => r2(...x)), prule(2, '-', '|'), r2(...tot), ''],
    };
    for (const [name, draw] of Object.entries(OVER)) {
        test(`#944 item 3: ${name} tables of one width, a one-row table's total under the rule again: never silent`, withEngine(async (t, bridge) => {
            const qr = [['eth0', 'idle'], ['Gi0/2', 'up']], lr1 = [['rear', 'failed']];
            const lines = [...draw(['Probe', 'Status'], ['Total', '89'], qr), ...draw(['Lane', 'Status'], ['Total', '57'], lr1)];
            const { tpl, bad } = await silentWrongs(bridge, [lines], [[[['Probe', 'Status'], [...qr, ['Total', '89']]], [['Lane', 'Status'], [...lr1, ['Total', '57']]]]]);
            assert.deepEqual(bad, [], tpl);
        }));
    }
    // The same with a numbered column under one header (sweep944
    // B3/eq/Cap): both headers were read as rows of one header-less group
    // with gate 1 passing when a total between two rules was taken for a
    // row (r955c vl). Such a total is a row only where its header is the
    // only header text of its width.
    for (const name of ['eq', 'eq framed']) {
        for (const ns of [1, 2]) {
            test(`#944 item 3: ${name} tables of one width, a total between two rules, one column numbered, ${ns} sample(s): never silent`, withEngine(async (t, bridge) => {
                const draw = STY[name];
                const C = ['Card', 'Temp'], S = ['Slot', 'Mode'];
                const cr = [['eth0', 'auto'], ['ge4', 'failed']], sr = [['rear', '55'], ['side', '78'], ['core', '71']];
                const cr2 = [['ge4', 'ok']], sr2 = [['front', '77'], ['core', '49']];
                const samples = [[...draw(C, ['Total', '9'], cr), ...draw(S, ['Total', '42'], sr)], [...draw(C, ['Total', '19'], cr2), ...draw(S, ['Total', '83'], sr2)]].slice(0, ns);
                const tablesOf = [[[C, [...cr, ['Total', '9']]], [S, [...sr, ['Total', '42']]]], [[C, [...cr2, ['Total', '19']]], [S, [...sr2, ['Total', '83']]]]];
                const { tpl, bad } = await silentWrongs(bridge, samples, tablesOf);
                assert.deepEqual(bad, [], tpl);
            }));
        }
    }
    for (const [name, draw] of Object.entries(STY)) {
        for (const tw of ['Total', 'Sum']) {
            test(`#944 item 3: ${name} tables of one width, "${tw}" row between two rules: never silent`, withEngine(async (t, bridge) => {
                const lines = [...draw(P, [tw, '69'], pr), ...draw(L, [tw, '92'], lr)];
                const { tpl, bad } = await silentWrongs(bridge, [lines], [[[P, [...pr, [tw, '69']]], [L, [...lr, [tw, '92']]]]]);
                assert.deepEqual(bad, [], tpl);
            }));
        }
    }
}

// --- #955: one header printed again (a page break) -----------------------

// Every table drawn under one header ("| Peer | AS |"), printed again after
// a frame as a page break does: a "+===+" table with a total, then framed
// tables under the same header, back to back. Base read these right; the
// first #944 fix made them loud (r955b false findings): a header with no
// rows of its own was a header-only table for the tables beside it, and a
// header's place over a rule used again was in doubt. The repeated header
// is read as a row of the table under it where that header is read as a
// header elsewhere and no other table of its width is beside it; else
// the block is loud (r955c: base read it as a row there, silently).
{
    const H = ['Peer', 'AS'], H2 = ['Port', 'Rate'];
    const r1 = [['host-a', 'alpha'], ['down', '-'], ['8533', 'up']], r2 = [['alpha', '5088'], ['host-a', 'failed']], r3 = [['2/5', 'ok'], ['host-b', 'ge3']];
    const GD = prule(2, '-', '+'), GE = prule(2, '=', '+'), MD = prule(2, '-', '|');
    const eqt = (h, rows, tot) => [GD, prow(h), GE, ...rows.map(prow), GE, prow(tot), GD];
    const fr = (h, rows, rule = GD) => [GD, prow(h), rule, ...rows.map(prow), GD];
    const md = (h, rows) => [prow(h), MD, ...rows.map(prow)];
    const T = ['Total', '187'];
    const t1 = eqt(H, r1, T);
    // readsRight: gate 1 passes, every row is read, no header is read as a
    // row, and no row is read with another table's (one table here).
    async function readsRight(bridge, samples, rowsOf, h = H) {
        const ss = samples.map((l, i) => sample('s' + i, l));
        const tpl = gc.heuristicTemplate(ss);
        const res = await gc.checkCandidate(bridge, { samples: ss }, tpl, { generator: 'heuristic' });
        assert.equal(res.gate1.passed, true, `gate 1 fails (a false finding)\n${tpl}`);
        res.samples.forEach((s, q) => assert.deepEqual(wrongs(s.output, [[h, rowsOf[q]]]).concat(rowsOf[q].filter(R => !records(s.output).some(([, rec]) => has(rec, R))).map(R => `${R.join('|')} not read`)), [], tpl));
    }
    const RIGHT = {
        'one "+===+" table with a total, then two framed ones back to back': [[[...t1, '', ...fr(H, r3), ...fr(H, r2).slice(1)]], [[...r1, T, ...r3, ...r2]]],
        'the same with "+===+" rules': [[[...t1, '', ...fr(H, r3, GE), ...fr(H, r2, GE).slice(1)]], [[...r1, T, ...r3, ...r2]]],
        'the framed ones first, the "+===+" table last': [[[...fr(H, r3), ...fr(H, r2).slice(1), '', ...t1]], [[...r3, ...r2, ...r1, T]]],
        'a "+===+" table, a markdown one, then a framed one': [[[...t1, '', ...md(H, r3), ...fr(H, r2)]], [[...r1, T, ...r3, ...r2]]],
        'a "+===+" table, a markdown one closed by a frame, then another "+===+" table': [[[...t1, '', ...md(H, r3), GD, ...eqt(H, r2, ['Total', '531']).slice(1)]], [[...r1, T, ...r3, ...r2, ['Total', '531']]]],
        'the "+===+" table in one sample, the page break in another': [[t1, [...fr(H, r3), ...fr(H, r2).slice(1)]], [[...r1, T], [...r3, ...r2]]],
        'the same, the page break under "+===+" rules': [[t1, [GD, prow(H), GE, ...r3.map(prow), GD, prow(H), GD, ...r2.map(prow), GD]], [[...r1, T], [...r3, ...r2]]],
        // A one-row "+===+" table with a total: its row is under its own
        // header's rule, a row's place, not a header's (r955c M2).
        'a one-row "+===+" table with a total, then two framed ones back to back': [[[...eqt(H, [r1[0]], T), '', ...fr(H, r3), ...fr(H, r2).slice(1)]], [[r1[0], T, ...r3, ...r2]]],
        'the one-row one with "+===+" rules': [[[...eqt(H, [r1[0]], T), '', ...fr(H, r3, GE), ...fr(H, r2, GE).slice(1)]], [[r1[0], T, ...r3, ...r2]]],
    };
    for (const [name, [samples, rowsOf]] of Object.entries(RIGHT)) {
        test(`#955: ${name}, one header throughout: reads right`, withEngine(async (t, bridge) => {
            await readsRight(bridge, samples, rowsOf);
        }));
    }
    // One table, each row boxed by frames, then a "+===+" table with a
    // total under the same header: a boxed row is no header's (r955c
    // fuzz "aligned"; v4 read it as a header-only table's: loud).
    test('#955: a table of boxed rows, then a "+===+" table with a total, one header: reads right', withEngine(async (t, bridge) => {
        const I = ['Intf', 'Addr', 'Mtu'], D3 = prule(3, '-', '+'), E3 = prule(3, '=', '+');
        const boxed = [['down', '192.0.2.164', 'Total'], ['1d2h', '1d2h', '1986'], ['-', 'host-a', 'alpha']];
        const rows = [['up', '192.0.2.79', '882'], ['up', 'ok', '1d2h'], ['Total', '192.0.2.144', 'Total'], ['4/5', 'down', 'failed']], tot = ['Total', '225', '455'];
        const lines = [D3, prow(I), D3, ...boxed.flatMap(R => [prow(R), D3]), '', D3, prow(I), E3, ...rows.map(prow), E3, prow(tot), D3];
        await readsRight(bridge, [lines], [[...boxed, ...rows, tot]], I);
    }));
    // Two page breaks of one header in one sample, no header read as one
    // table's anywhere: the reprinted header can't be told from a row of
    // a header-less table, and base read it as a row (r955c M1). Never
    // silent: loud (known limit: not read right).
    {
        const pg = (a, b, rule) => [GD, prow(H), rule, ...a.map(prow), GD, prow(H), rule, ...b.map(prow), GD];
        const ra = [['a0', 'va0'], ['a1', 'va1']], rb = [['b0', 'vb0'], ['b1', 'vb1']], rc = [['c0', 'vc0'], ['c1', 'vc1']], rd = [['d0', 'vd0'], ['d1', 'vd1']];
        for (const [name, samples, rowsOf] of [
            ['two page-broken tables, one sample', [[...pg(ra, rb, GE), '', ...pg(rc, rd, GE)]], [[...ra, ...rb, ...rc, ...rd]]],
            ['one page-broken table, one sample', [pg(ra, rb, GE)], [[...ra, ...rb]]],
            ['two page-broken tables in each of two samples', [[...pg(ra, rb, GE), '', ...pg(rc, rd, GE)], [...pg(rc, rb, GE), '', ...pg(ra, rd, GE)]], [[...ra, ...rb, ...rc, ...rd], [...rc, ...rb, ...ra, ...rd]]],
            ['markdown page breaks under a frame', [[prow(H), MD, ...ra.map(prow), GD, prow(H), MD, ...rb.map(prow), GD, prow(H), MD, ...rc.map(prow), GD]], [[...ra, ...rb, ...rc]]],
        ]) {
            test(`#955: ${name}, no header read elsewhere: never silent`, withEngine(async (t, bridge) => {
                const { tpl, bad } = await silentWrongs(bridge, samples, rowsOf.map(R => [[H, R]]));
                assert.deepEqual(bad, [], tpl);
            }));
        }
        // A page break beside a same-width table under another header
        // left unmatched (its rows under a blank line, or under no rule):
        // base dropped that table's rows with gate 1 passing. The page
        // break is read only with no other table of its width: loud.
        const H2r = [['te7', 'idle'], ['ge9', 'auto']];
        const page = [...t1, '', GD, prow(H), GE, ...r3.map(prow), GD, prow(H), GE, ...r2.map(prow), GD, ''];
        for (const [name, other] of [
            ['a blank line under its rule', [GD, prow(H2), GD, '', ...H2r.map(prow), GD]],
            ['no rule under its header', [GD, prow(H2), ...H2r.map(prow), GD]],
        ]) {
            test(`#955: a page break beside a same-width table under another header, ${name}: never silent`, withEngine(async (t, bridge) => {
                const { tpl, bad } = await silentWrongs(bridge, [[...page, ...other]], [[[H, [...r1, T, ...r3, ...r2]], [H2, H2r]]]);
                assert.deepEqual(bad, [], tpl);
            }));
        }
    }
    // A table under another header beside the "+===+" table with a total:
    // base read the total table's rows into the other table's group
    // ("ports": port "host-a", rate "alpha"), a silent wrong value; never
    // silent now (loud). Paths are compared across samples too.
    for (const [name, samples, tablesOf] of [
        ['a blank line between', [[...t1, '', ...fr(H2, r3)]], [[[H, [...r1, T]], [H2, r3]]]],
        ['two samples', [t1, fr(H2, r3)], [[[H, [...r1, T]]], [[H2, r3]]]],
    ]) {
        test(`#955: a "+===+" table with a total and a same-width table under another header, ${name}: never silent`, withEngine(async (t, bridge) => {
            const { tpl, bad } = await silentWrongs(bridge, samples, tablesOf);
            assert.deepEqual(bad, [], tpl);
            const ss = samples.map((l, i) => sample('s' + i, l));
            const res = await gc.checkCandidate(bridge, { samples: ss }, tpl, { generator: 'heuristic' });
            if (!res.gate1.passed) return;
            const pathsOf = h => new Set(res.samples.flatMap((s, q) => {
                const rows = tablesOf[q].filter(([x]) => x === h).flatMap(([, R]) => R);
                return records(s.output).filter(([, rec]) => rows.some(R => has(rec, R))).map(([p]) => p);
            }));
            const a = pathsOf(H), b = pathsOf(H2);
            assert.deepEqual([...a].filter(p => b.has(p)), [], `rows of both tables read at one path\n${tpl}`);
        }));
    }
    // Known limit: the page break in both of two samples, the tables in
    // another order. A data row in every sample, over a frame ("| host-a
    // | failed |", the last row of one table), is repeated as a header
    // is, #942's evidence: it is taken as a header and dropped with gate
    // 1 passing, as on base (the #949 limit's kind). The first #944 fix
    // made it loud only by making one-header page breaks loud too (r955b
    // false findings); telling the row from a header would take its text.
    for (const rule of [GD, GE]) {
        test(`known limit (#955): a page break in both of two samples, the rows reordered${rule === GE ? ', "+===+" rules' : ''}: as on base`, withEngine(async (t, bridge) => {
            const s1 = [...t1, '', ...fr(H, r3, rule), ...fr(H, r2, rule).slice(1)];
            const s2 = [...t1, '', ...fr(H, r2, rule), ...fr(H, r3, rule).slice(1)];
            const ss = [s1, s2].map((l, i) => sample('s' + i, l));
            const tpl = gc.heuristicTemplate(ss);
            const res = await gc.checkCandidate(bridge, { samples: ss }, tpl, { generator: 'heuristic' });
            const all = [...r1, T, ...r2, ...r3];
            const missed = res.gate1.passed && res.samples.some(s => all.some(R => !records(s.output).some(([, rec]) => has(rec, R))));
            assert.ok(!res.gate1.passed || missed, `now read right; update the pin\n${tpl}`);
        }));
    }
}
