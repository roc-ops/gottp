// Leftovers of #825 and #878 (#922) and #916 item 2: "|" headers of signed
// or decimal numbers ("+1", "-1.5"), numbered headers over a "|---|" rule
// whose joints stand elsewhere or over a "|===|" rule, and lines of a prose
// block that each read another line's rows. Each case is read right or
// left loud (gate 1 fails), never read with a wrong value. Known limits
// are pinned as they read today.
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

/** parse reads text with tpl: its records, and the non-blank lines no line matched (1-based). */
async function parse(bridge, tpl, text) {
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    const blank = text.split('\n').map(l => l.trim() === '');
    const unmatched = p.sourceMap.Inputs.Default_Input.Lines
        .filter(L => !blank[L.LineNumber] && !(L.Matches || []).length).map(L => L.LineNumber + 1);
    return { recs: records(p.data), unmatched };
}

const sorted = rs => rs.map(r => JSON.stringify(Object.keys(r).sort().map(k => [k, r[k]]))).sort();

/**
 * expectRead: gate 1 passes on the samples and their records are exactly
 * want (each an object of name → value); no header cell is a value.
 */
async function expectRead(bridge, samples, want, headerCells) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const outs = r.samples.map(s => s.output);
    const msg = JSON.stringify(outs) + '\n' + tpl;
    const vals = records(outs).flatMap(x => Object.values(x));
    headerCells.forEach(h => assert.ok(!vals.includes(h), `header cell ${h} read as a value\n${msg}`));
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + msg);
    assert.deepEqual(sorted(records(outs)), sorted(want), msg);
    return tpl;
}

/**
 * expectUnseen: tpl reads text's rows (want, by line: the 1-based line
 * number → its record) each exactly right, or leaves its line unmatched;
 * nothing else is a record, and no header cell is a value.
 */
async function expectUnseen(bridge, tpl, lines, want, headerCells = []) {
    const { recs, unmatched } = await parse(bridge, tpl, lines.join('\n') + '\n');
    const msg = JSON.stringify(recs) + ' unmatched ' + JSON.stringify(unmatched) + '\n' + tpl;
    const vals = recs.flatMap(x => Object.values(x));
    headerCells.forEach(h => assert.ok(!vals.includes(h), `header cell ${h} read as a value\n${msg}`));
    const wanted = new Set(Object.values(want).map(r => sorted([r])[0]));
    recs.forEach(r => assert.ok(wanted.has(sorted([r])[0]), `record ${JSON.stringify(r)} is no row's\n${msg}`));
    const got = new Set(recs.map(r => sorted([r])[0]));
    Object.entries(want).forEach(([n, r]) => assert.ok(got.has(sorted([r])[0]) || unmatched.includes(Number(n)), `line ${n} neither read right nor unmatched\n${msg}`));
    return { recs, unmatched };
}

/** expectLoud: gate 1 fails on the samples (with rule, when given). */
async function expectLoud(bridge, samples, rule) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const msg = JSON.stringify(r.gate1.failures) + '\n' + JSON.stringify(r.samples.map(s => s.output)) + '\n' + tpl;
    assert.equal(r.gate1.passed, false, msg);
    if (rule) assert.ok(r.gate1.failures.some(f => f.rule === rule), msg);
    return { tpl, r };
}

const F = (n, w = 7) => '+' + Array(n).fill('-'.repeat(w)).join('+') + '+';
const R = cells => '| ' + cells.map(c => String(c).padEnd(6)).join('| ') + '|';

// ------------------------------------------------ #916 item 2: prose lines that read each other's rows

// A prose block under "Area has no authentication": the lines of a first
// cell of two words and of three each read the other's rows off its
// columns ("SPF algorithm | executed 1712 times"). Base read "algorithm"
// under a column of its own with gate 1 passing.
const AREA = [
    '    Area 0.0.0.0 (BACKBONE)',
    '        Number of interfaces in this area is 4(6)',
    '        Number of fully adjacent neighbors in this area is 3',
    '        Area has no authentication',
    '        SPF algorithm last executed 00:00:41.250 ago',
    '        SPF algorithm executed 1712 times',
    '        Number of LSA 42. Checksum 0x3C4D5E',
];

test('#916.2: prose lines whose every template line reads another\'s rows fail gate 1 (position-doubt)', withEngine(async (t, bridge) => {
    await expectLoud(bridge, [sample('s', AREA)], 'position-doubt');
}));

test('#916.2: the template is the one base gave; only gate 1 changes', () => {
    // (No template text changes: the doubt is gate 1's.)
    const tpl = gc.heuristicTemplate([sample('s', AREA)]);
    assert.match(tpl, /area_has_no_authentication/);
});

// ------------------------------------------------ #922 item 1: "+1" and "-1.5" numbered headers

for (const [what, head, names] of [
    ['plus signs ("+1")', ['+1', '+2'], ['plus_1', 'plus_2']],
    ['signed decimals ("-1.5")', ['-1.5', '-2.5'], ['minus_1_5', 'minus_2_5']],
    ['a signed decimal and a decimal ("-1.5", "1.5")', ['-1.5', '1.5'], ['minus_1_5', 'n_1_5']],
]) {
    test(`#922.1: a framed header of ${what} is the header, never a row`, withEngine(async (t, bridge) => {
        const samples = [sample('s', [F(2), R(head), F(2), R(['up', 'dn']), R(['dn', 'up']), F(2)])];
        const rec = (a, b) => ({ [names[0]]: a, [names[1]]: b });
        const tpl = await expectRead(bridge, samples, [rec('up', 'dn'), rec('dn', 'up')], head);
        // A reprinted header, or a row of signed numbers, is left unmatched.
        await expectUnseen(bridge, tpl, [F(2), R(head), F(2), R(['dn', 'dn']), R(['+3', '-4.5']), R(['up', 'up']), F(2)], { 4: rec('dn', 'dn'), 6: rec('up', 'up') }, head);
    }));
}

test('#922.1: a "+1" header over rows of numbers is loud, as "-1" is: no capture keeps the header off', withEngine(async (t, bridge) => {
    await expectLoud(bridge, [sample('s', [F(2), R(['+1', '+2']), F(2), R(['10', '20']), R(['11', '21']), F(2)])]);
}));

// ------------------------------------------------ #922 item 2: rules under a numbered header

for (const [what, rule] of [
    ['a "|---|" rule whose joints stand elsewhere', '|---|---|---|'],
    ['an aligned "|:--|" rule of other widths', '|:-|:-:|-:|'],
    ['a "|===|" rule', '|========|========|========|'],
]) {
    test(`#922.2: a numbered header over ${what} is the header`, withEngine(async (t, bridge) => {
        const head = ['1', '2', '3'];
        const samples = [sample('s', [R(head), rule, R(['up', 'dn', 'up']), R(['dn', 'up', 'up'])])];
        const rec = (a, b, c) => ({ n_1: a, n_2: b, n_3: c });
        const tpl = await expectRead(bridge, samples, [rec('up', 'dn', 'up'), rec('dn', 'up', 'up')], head);
        await expectUnseen(bridge, tpl, [R(head), rule, R(['dn', 'dn', 'dn']), R(['4', '5', '6'])], { 3: rec('dn', 'dn', 'dn') }, head);
    }));
}

test('#922.2: a "|---|" rule with another count of joints is no header\'s rule: read as before', withEngine(async (t, bridge) => {
    const samples = [sample('s', [R(['1', '2', '3']), '|---|---|', R(['up', 'dn', 'up']), R(['dn', 'up', 'up'])])];
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /n_1/, tpl);
}));

// ------------------------------------------------ known limits

// #922 item 3: an unframed "|" row of numbers with no rule under it. Only
// its cell text sets it apart from the rows, so it is read as a row.
test('known limit (#922 item 3): unframed "| -1 | 0 | 1 |" with no rule: read as a row', withEngine(async (t, bridge) => {
    const samples = [sample('s', ['| -1   | 0    | 1    |', '| up   | down | up   |', '| down | up   | up   |'])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, tpl);
    assert.ok(records(r.samples.map(s => s.output)).some(x => Object.values(x).includes('-1')), tpl);
}));

// #922 items 5, 8, 9, 10, 12: loud today (gate 1 fails), and left so.
// Reading them needs a cell's text or a guard no capture gives: a header
// whose every column holds numbers in the rows can't be kept off them
// (item 6's shape, pinned in generate-pipe-number-header.test.js), and
// rows with no header in one sample can't be told from another table's
// without reading what the cells hold.
for (const [what, samples] of [
    ['#922 item 5: a sparse table with a mark on a first value', [['Port     Status   Vlan  Desc', '*Gi0/1   up       10    uplink', ' Gi0/2   down     20    srv', ' Gi0/3            30    spare', ' Gi0/4   up             lab']]],
    ['#922 item 8: a numbered header with a repeated cell over rows of numbers', [[F(4), R(['1', '1/2', '1', '1/4']), F(4), R(['10', '20', '30', '40']), R(['11', '21', '31', '41']), F(4)]]],
    ['#922 item 9: a headed and a header-less sample of one numbered table', [[F(2), R(['1', '2']), F(2), R(['up', '20']), R(['down', '21']), F(2)], [R(['dn', '22']), R(['up', '23'])]]],
    ['#922 item 10: an unframed table under a headed numbered one', [[F(2), R(['1', '2']), F(2), R(['up', '20']), R(['down', '21']), F(2), '', R(['dn', '22']), R(['up', '23'])]]],
    ['#922 item 12: a stacked header of bare numbers and "2G", "1/5" over rows of numbers', [[F(3), R(['1', '2G', '3']), R(['4', '1/5', '6']), F(3), R(['10', '20', '30']), R(['11', '21', '31']), F(3)]]],
]) {
    test(`known limit (${what}): loud`, withEngine(async (t, bridge) => {
        await expectLoud(bridge, samples.map((lines, i) => sample('s' + i, lines)));
    }));
}

// #922 item 13: a mark no sample showed on a header-less table's first
// value (">" where samples show "*") is left unmatched: the flag field
// reads only the marks seen. Base read it with the mark in the value.
test('known limit (#922 item 13): a header-less table\'s unseen mark is left unmatched', withEngine(async (t, bridge) => {
    const samples = [sample('s', ['*Gi0/1  up    10', ' Gi0/2  down  20', ' Gi0/3  up    30'])];
    const tpl = gc.heuristicTemplate(samples);
    const { recs, unmatched } = await parse(bridge, tpl, ['>Gi0/9  up    90', ' Gi0/5  up    50'].join('\n') + '\n');
    const msg = JSON.stringify(recs) + ' unmatched ' + JSON.stringify(unmatched) + '\n' + tpl;
    assert.deepEqual(unmatched, [1], msg);
    assert.ok(!recs.some(x => Object.values(x).some(v => /Gi0\/9/.test(v))), msg);
}));
