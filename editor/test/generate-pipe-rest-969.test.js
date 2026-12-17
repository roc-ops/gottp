// #969: what PR #967 and PR #968 left of "|" tables, pinned as
// known limits (no template change).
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
const check = (bridge, samples, tpl) => gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });

/** records flattens an output into its records (objects of scalar values, as strings). */
function records(x, out = []) {
    if (Array.isArray(x)) x.forEach(y => records(y, out));
    else if (x && typeof x === 'object') {
        const own = Object.fromEntries(Object.entries(x).filter(([, v]) => v === null || typeof v !== 'object').map(([k, v]) => [k, String(v)]));
        if (Object.keys(own).length) out.push(own);
        Object.values(x).forEach(v => v && typeof v === 'object' && records(v, out));
    }
    return out;
}

/** generate builds the heuristic template for texts (one sample each) and checks it. */
async function generate(bridge, texts) {
    const samples = texts.map((lines, i) => sample('s' + i, lines));
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const recs = records(r.samples.map(s => s.output));
    return { tpl, r, recs, msg: JSON.stringify(r.gate1.failures) + '\n' + JSON.stringify(recs) + '\n' + tpl };
}


// ------------------------------------------------ item 4 (known limit)

// Rows of a "|" table with no header, a blank line, and more rows of
// their indent and cell count are read as a stacked header over the rows
// after the blank line (r967a MUST-FIX 2). Its void lines drop those
// rows too (TTP reads a digit in a line's text as any number), so nothing
// is read and gate 1 passes. Its twins read right as base reads them:
// a stacked header printed twice with no rows (nothing to read), and a
// banner printed twice ("| Report | run a1 |" / "| Status | ok |"). They
// stand at the same positions, blank lines and line repeats as the
// rows: only cell text tells them apart, so all stay quiet (owner
// decision 2026-12-17; making the rows loud failed the twins, r976a M2).
const SILENT4 = {
    'N3, two identical blocks of rows': ['| Gi0/1 | up |', '| Gi0/2 | up |', '', '| Gi0/1 | up |', '| Gi0/2 | up |'],
    'D7, two blocks of other rows': ['| Gi0/1  | up     |', '| Gi0/2  | down   |', '', '| Gi0/3  | up     |', '| Gi0/4  | down   |'],
};
for (const [what, lines] of Object.entries(SILENT4)) {
    test(`known limit (#969 item 4, ${what}): rows split by a blank line are read as a stacked header, nothing read`, withEngine(async (t, bridge) => {
        const { r, recs, msg } = await generate(bridge, [lines]);
        assert.equal(r.gate1.passed, true, msg);
        assert.equal(recs.length, 0, msg);
    }));
}
const RIGHT4 = {
    'a stacked header printed twice, no rows (r976a M1)': ['| Port | Status |', '| Name | Speed  |', '', '| Port | Status |', '| Name | Speed  |'],
    'a banner printed twice (r976a N4)': ['| Report | run a1 |', '| Status | ok     |', '', '| Report | run a2 |', '| Status | ok     |'],
};
for (const [what, lines] of Object.entries(RIGHT4)) {
    test(`#969 item 4 twin (${what}): quiet, as on base`, withEngine(async (t, bridge) => {
        const { r, msg } = await generate(bridge, [lines]);
        assert.equal(r.gate1.passed, true, msg);
    }));
}

// A stack whose rows after the blank lines a table reads heads them (b6,
// r967a MUST-FIX 2), and so does a stack over a table's own header and
// rule (D8): both read every row.
for (const [what, lines, want] of [
    ['b6', ['| Local  | Remote |', '| Port   | Port   |', '', '| 10 | 20 |', '| 11 | 21 |'], [['10', '20'], ['11', '21']]],
    ['D8, a stack over a header and rule', ['| Port   | Status |', '| Speed  | Duplex |', '', '| Vlan   | Name   |', '|--------|--------|', '| 10     | users  |', '| 20     | voice  |'], [['10', 'users'], ['20', 'voice']]],
]) {
    test(`#969 item 4 (${what}): a stack over rows a table reads reads every row`, withEngine(async (t, bridge) => {
        const { r, recs, msg } = await generate(bridge, [lines]);
        assert.equal(r.gate1.passed, true, msg);
        const got = recs.map(x => Object.values(x).sort()).filter(v => v.length === 2);
        assert.deepEqual(got, want.map(v => v.slice().sort()), msg);
    }));
}

// ------------------------------------------------ item 2 (known limit)

// genb s11/b-0870: a numbered "| 0.5 | 1.5 |" over an aligned
// "|----+----|" rule, in an input that takes the input-wide fallback,
// reads that row as a row, and "| up | n/a |" alone after a blank line is
// dropped as a title (item 5), gate 1 passing. Its "|----|----|" twin is
// loud. Reading the "+" rule as its twin there too (pipeTables' last read
// without noPlus) made b-0870 loud but turned seven right genb inputs
// loud (s11/b-0373, b-0619, b-0932; s22: four): the same numbers over
// the same rule are a header in b-0870 and a first record in b-0373, and
// only the cells' text tells them apart. Position-ambiguous, so quiet
// (owner decision 2026-12-17).
const B0870 = [
    ['| 0.5        | 1.5 |', '|------------+-----|', '| ok         | up  |', '', '| n/a        | n/a |', '| n/a        | n/a |', '| 192.0.2.37 | up  |'],
    ['| 0.5   | 1.5   |', '|=======|=======|', '| rtr-a | up    |', '| down  | Te0/3 |', '', '| up    | n/a   |'],
    ['  | 1     | 2     |', '  +-----|--+-------+', '  | rtr-b | up    |'],
];
const B0373 = [
    ['| Slot | 1    | 2   | 3    |', '|:----:|::|::|::|', '| 68   | +3.5 | 1/5 | 1    |', '', '| 9.8  | 9.2  | 1.7 | +4.2 |', '| +9.1 | +6   | 91  | 3G   |', '| -1.4 | 0.9  | 48  | 48   |'],
    ['| +1   | +2  | +3   | +4   |', ' |---------|--------|---------|---------|', '| +9   | 4.7 | -5.7 | +3.2 |', '| +4.3 | 9G  | 1/3  | +8   |', '', '| +6.6 | -3  | 1/3  | -9.8 |'],
    ['| 0.5  | 1.5 | 2.5        | 3.5 |', '|------+-----+------------+-----|   ', '| n/a  | 10  | 192.0.2.69 | 6.8 |', '', '| down | +9  | Te0/0      | -6  |'],
];
test('known limit (#969 item 2, genb s11/b-0870): a numbered header over a "|----+----|" rule in a fallback input reads as a row, gate 1 passing', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, B0870);
    assert.equal(r.gate1.passed, true, msg);
    const got = recs.map(x => Object.values(x).join('|'));
    assert.ok(got.includes('0.5|1.5') && !got.includes('up|n/a'), msg);
}));

test('#969 item 2 twin (b-0870 with "|----|----|"): loud', withEngine(async (t, bridge) => {
    const plain = B0870.map(ls => ls.map(l => l.replace('|------------+-----|', '|------------|-----|')));
    const { r, msg } = await generate(bridge, plain);
    assert.equal(r.gate1.passed, false, msg);
}));

test('#969 item 2 (genb s11/b-0373): the same numbers over the same rule as a first record read right', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, B0373);
    assert.equal(r.gate1.passed, true, msg);
    const got = recs.map(x => Object.values(x).join('|'));
    ['0.5|1.5|2.5|3.5', 'n/a|10|192.0.2.69|6.8', 'down|+9|Te0/0|-6', '+1|+2|+3|+4', '+6.6|-3|1/3|-9.8'].forEach(w => assert.ok(got.includes(w), w + '\n' + msg));
}));

// ------------------------------------------------ item 6 (known limit)

// "| eth0 up | 7 |" after a blank line under a table of its cell count
// reads "eth0" as a value and "up" as text beside it (readWhole lets a
// word beside a value stay as text, so "| Total: 2 |" footers read), gate
// 1 passing. One value with a word beside it and two words of one value
// are the same positions: quiet (owner decision 2026-12-17).
test('known limit (#969 item 6, A7): a two-word cell is read as a value and a word', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [['| 2          | 3    |', '|============|======|', '| Te0/0      | 4    |', '| ok         | down |', '', '| eth0 up | 7 |']]);
    assert.equal(r.gate1.passed, true, msg);
    assert.ok(recs.some(x => x.value === 'eth0' && x.value_2 === '7'), msg);
}));


// ------------------------------------------------ item 7 (known limit)

// A box of two or more "|" rows after a blank line, drawn at the very
// frame and "|" positions of a table above it, is read as a title box:
// void lines, the table line excluding them. When the box holds a page of
// that table its rows are dropped, gate 1 passing (genb s22/b-0301); when
// it holds a legend or notes, that is the right read (r976a M1). The two
// stand at the same positions, so both stay as base reads them (owner
// decision 2026-12-17).
test('known limit (#969 item 7, genb s22/b-0301): a page boxed in its table\'s frame after a blank line is dropped', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [['+-------+-------+-------+-------+', '| 0.5   | 1.5   | 2.5   | 3.5   |', '|=======|=======|=======|=======|', '| rtr-c | ok    | n/a   | down  |', '+-------+-------+-------+-------+', '', '+-------+-------+-------+-------+', '| n/a   | Te0/4 | Te0/9 | up    |', '| ok    | up    | up    | rtr-c |', '+-------+-------+-------+-------+']]);
    assert.equal(r.gate1.passed, true, msg);
    const got = recs.map(x => Object.values(x).join('|'));
    assert.ok(got.includes('rtr-c|ok|n/a|down') && !got.includes('n/a|Te0/4|Te0/9|up'), msg);
}));

test('#969 item 7 twin (r976a L1): a legend boxed in the table\'s frame is a title box, every row read', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [['+--------+--------+', '| Port   | State  |', '+--------+--------+', '| Gi1    | up     |', '| Gi2    | down   |', '+--------+--------+', '', '+--------+--------+', '| Legend | Values |', '| up     | active |', '+--------+--------+']]);
    assert.equal(r.gate1.passed, true, msg);
    assert.deepEqual(recs.filter(x => 'port' in x).map(x => x.port + '|' + x.state), ['Gi1|up', 'Gi2|down'], msg);
}));

// Known limits of the same kind: boxes with no table above them read as
// title boxes (r976a O3: header-less pages; O7: a header with no rule
// under it, printed again), and a box in a wider frame than the table
// above (a footer box stands there too): their rows are dropped, gate 1
// passing.
for (const [what, lines] of [
    ['O3, header-less boxed pages', ['+--------+--------+', '| Gi1    | up     |', '| Gi2    | down   |', '+--------+--------+', '', '+--------+--------+', '| Gi3    | up     |', '| Gi4    | down   |', '+--------+--------+']],
    ['O7, a header with no rule, boxed twice', ['+--------+--------+', '| Port   | State  |', '| Gi1    | up     |', '| Gi2    | down   |', '+--------+--------+', '', '+--------+--------+', '| Port   | State  |', '| Gi3    | up     |', '+--------+--------+']],
]) {
    test(`known limit (#969 item 7, ${what}): read as title boxes, nothing read`, withEngine(async (t, bridge) => {
        const { r, recs, msg } = await generate(bridge, [lines]);
        assert.equal(r.gate1.passed, true, msg);
        assert.equal(recs.length, 0, msg);
    }));
}

test('known limit (#969 item 7): a box of another frame after a table reads as a title box', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [['+------+-------+', '| Port | State |', '+------+-------+', '| Gi1  | up    |', '| Gi2  | down  |', '+------+-------+', '', '+---------+---------+', '| Te0/1   | up      |', '| Te0/2   | down    |', '+---------+---------+']]);
    assert.equal(r.gate1.passed, true, msg);
    assert.deepEqual(recs.filter(x => 'port' in x).map(x => x.port + '|' + x.state), ['Gi1|up', 'Gi2|down'], msg);
}));
