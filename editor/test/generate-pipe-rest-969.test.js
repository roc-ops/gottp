// #969: what PR #967 and PR #968 left of "|" tables.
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

// ------------------------------------------------ item 4

// Two rows of a header-less table, a blank line, and two more rows of
// its indent and cell count were read as a stacked header over its rows
// after blank lines (r967a MUST-FIX 2): the stack became void lines, and
// as TTP reads a digit in a line's text as any number those void lines
// dropped the rows after the blank too, nothing read and gate 1 passing.
// Such a stack heads nothing when no table reads the rows after it, so
// its rows are left unmatched as those rows are (loud).
for (const [what, lines] of [
    ['N3, two identical blocks', ['| Gi0/1 | up |', '| Gi0/2 | up |', '', '| Gi0/1 | up |', '| Gi0/2 | up |']],
    ['D7, two blocks of other rows', ['| Gi0/1  | up     |', '| Gi0/2  | down   |', '', '| Gi0/3  | up     |', '| Gi0/4  | down   |']],
]) {
    test(`#969 item 4 (${what}): rows split by a blank line are not read as a stacked header over nothing (loud)`, withEngine(async (t, bridge) => {
        const { r, msg } = await generate(bridge, [lines]);
        assert.equal(r.gate1.passed, false, msg);
        assert.ok(r.gate1.failures.some(f => f.rule === 'unmatched-line'), msg);
    }));
}

// A stack whose rows after the blank lines a table reads still heads
// them (b6, r967a MUST-FIX 2), and so does a stack over a table's own
// header and rule (D8): both read every row, as before.
for (const [what, lines, want] of [
    ['b6', ['| Local  | Remote |', '| Port   | Port   |', '', '| 10 | 20 |', '| 11 | 21 |'], [['10', '20'], ['11', '21']]],
    ['D8, a stack over a header and rule', ['| Port   | Status |', '| Speed  | Duplex |', '', '| Vlan   | Name   |', '|--------|--------|', '| 10     | users  |', '| 20     | voice  |'], [['10', 'users'], ['20', 'voice']]],
]) {
    test(`#969 item 4 (${what}): a stack over rows a table reads still reads every row`, withEngine(async (t, bridge) => {
        const { r, recs, msg } = await generate(bridge, [lines]);
        assert.equal(r.gate1.passed, true, msg);
        const got = recs.map(x => Object.values(x).sort()).filter(v => v.length === 2);
        assert.deepEqual(got, want.map(v => v.slice().sort()), msg);
    }));
}

// A word stack over a lone row is read as before (the row is read on its
// own), and so is one over rows that a table of its indent and cell
// count reads in another sample (fuzz969 kind B).
test('#969 item 4: a stack over a lone row still heads it', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [['| Area  | Local | State |', '| Local | Area  | Peer  |', '', '| 1000 | 16 | 16 |']]);
    assert.equal(r.gate1.passed, true, msg);
    assert.ok(recs.some(x => Object.values(x).join('|') === '1000|16|16'), msg);
}));

test('#969 item 4: a stack over rows read by a table of another sample still heads them', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [
        ['| State  | Peer  |', '| Status | Local |', '| Speed  | Role  |', '', '| half  | Gi0/1 |', '| half  | rtr-a |', '| Gi0/3 | Gi0/3 |'],
        ['| Area | Vlan  |', '| Peer | Speed |', '| Type | Mode  |', '', '| rtr-a | 1000 |', '| 1000  | ok   |'],
    ]);
    assert.equal(r.gate1.passed, true, msg);
    assert.deepEqual(recs.map(x => Object.values(x).join('|')), ['half|Gi0/1', 'half|rtr-a', 'Gi0/3|Gi0/3', 'rtr-a|1000', '1000|ok'], msg);
}));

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

// ------------------------------------------------ item 7

// A box of two or more "|" rows after a blank line, drawn at the very
// frame and "|" positions of a table above it in its sample, was read as
// a title box: void lines, and the table line got exclude()s against
// them, so the box's rows (and, a digit in a void line's text reading as
// any number, rows like them) were dropped with gate 1 passing (genb
// s11/b-0035, s22/b-0301). Its rows may be that table's page going on,
// but its first row may as well be another table's header with no rule
// under it (#955): its rows are in doubt, so gate 1 fails (loud).
for (const [what, lines] of [
    ['genb s22/b-0301', ['+-------+-------+-------+-------+', '| 0.5   | 1.5   | 2.5   | 3.5   |', '|=======|=======|=======|=======|', '| rtr-c | ok    | n/a   | down  |', '+-------+-------+-------+-------+', '', '+-------+-------+-------+-------+', '| n/a   | Te0/4 | Te0/9 | up    |', '| ok    | up    | up    | rtr-c |', '+-------+-------+-------+-------+']],
    ['genb s11/b-0035', ['+-------+-------+', '| +0.5  | -1.5  |', '|-------+------|-|', '| up    | rtr-c |', '| n/a   | n/a   |', '| up    | eth1  |', '+-------+-------+', '', '+-------+-------+', '| Te0/0 | ok    |', '| n/a   | ok    |', '+-------+-------+']],
    ['a page under a header box', ['+------+-------+', '| Port | State |', '+------+-------+', '| Gi1  | up    |', '| Gi2  | down  |', '+------+-------+', '', '+------+-------+', '| Gi3  | up    |', '| Gi4  | down  |', '+------+-------+']],
]) {
    test(`#969 item 7 (${what}): a box in a table's frame after a blank line is in doubt (loud)`, withEngine(async (t, bridge) => {
        const { r, msg } = await generate(bridge, [lines]);
        assert.equal(r.gate1.passed, false, msg);
        assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), msg);
    }));
}

// A title box with no table of its frame above it stays a title box.
test('#969 item 7: a two-row title box over a table is still a title', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [['+-----------+---------+', '| Device    | Inventory |', '| Generated | Nightly |', '+-----------+---------+', '', '| Port | State |', '|------|-------|', '| Gi1  | up    |', '| Gi2  | down  |']]);
    assert.equal(r.gate1.passed, true, msg);
    assert.deepEqual(recs.filter(x => 'port' in x).map(x => x.port + '|' + x.state), ['Gi1|up', 'Gi2|down'], msg);
}));

// Known limit: a box of a wider frame after a blank line below a table
// is read as a title (or footer) box, its rows dropped with gate 1
// passing. A footer box such as "| Generated | Nightly |" stands at the
// same positions: which frame a page is drawn in is all that tells a page
// from a box, so a box of another frame stays a box (quiet, owner
// decision 2026-12-17).
test('known limit (#969 item 7): a box of another frame after a table reads as a title box', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [['+------+-------+', '| Port | State |', '+------+-------+', '| Gi1  | up    |', '| Gi2  | down  |', '+------+-------+', '', '+---------+---------+', '| Te0/1   | up      |', '| Te0/2   | down    |', '+---------+---------+']]);
    assert.equal(r.gate1.passed, true, msg);
    assert.deepEqual(recs.filter(x => 'port' in x).map(x => x.port + '|' + x.state), ['Gi1|up', 'Gi2|down'], msg);
}));
