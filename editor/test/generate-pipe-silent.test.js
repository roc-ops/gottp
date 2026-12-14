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
