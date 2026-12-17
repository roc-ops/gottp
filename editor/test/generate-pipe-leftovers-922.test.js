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

// A numbered header's column names (n_2, plus_1, minus_1_5): a template
// with none of them read no such header.
const NUMBERED = /\{\{ (?:n|plus|minus)_\d/;

/**
 * expectStrayLoud: a numbered header of a shape #922 newly takes, with a
 * stray row of its indent and cell count in some sample, is not taken:
 * the input reads as generate-core/55 read it (PR #961 round 7), loud with
 * base's double match. The stray row is in doubt too (#965 item 14): a
 * line that reads it but not each cell whole fails position-doubt.
 */
async function expectStrayLoud(bridge, samples) {
    const { tpl, r } = await expectLoud(bridge, samples, 'double-match');
    const msg = JSON.stringify(r.gate1.failures) + '\n' + tpl;
    assert.ok(!NUMBERED.test(tpl), msg);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), msg);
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

// Shortened area blocks (r961a S2): one or two rows under "Area has no
// authentication", so no two lines read each other's rows and the #916.2
// doubt has nothing to go on. Known limit, as at base: "Area has no
// authentication" heads its one or two SPF lines and "algorithm" is read
// under "has no authentication" with gate 1 passing. A rule on spacing
// alone (single-spaced header and rows put the rows in doubt) caught these
// but failed gate 1 on 134 of 2267 ntc samples that base passed, so it was
// not kept. #969 item 1: no other structural cue tells these from a
// one-row table under a single-spaced header ("Name Status" over "alpha
// up uplink to core"): the extra words sit under the header's last cell,
// as words of a last value do. Position-ambiguous, so quiet (owner
// decision 2026-12-17).
const TOP = [
    ' Number of areas attached to this router: 1',
    '    Area 0.0.0.0 (BACKBONE)',
    '        Number of interfaces in this area is 9(11)',
    '        Number of fully adjacent neighbors in this area is 2',
    '        Area has no authentication',
];
const LAST = '        SPF algorithm last executed 00:00:22.990 ago';
const RUNS = '        SPF algorithm executed 35480 times';
for (const [what, lines] of [
    ['the "last executed" line', [...TOP, LAST]],
    ['the "executed N times" line', [...TOP, RUNS]],
    ['both SPF lines', [...TOP, LAST, RUNS]],
]) {
    test(`known limit (#916.2, r961a S2): an area block ending after ${what} reads "algorithm" as a value, gate 1 passing`, withEngine(async (t, bridge) => {
        const samples = [sample('s', lines)];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        assert.equal(r.gate1.passed, true, tpl);
        assert.ok(records(r.samples.map(s => s.output)).some(x => Object.values(x).includes('algorithm')), tpl);
    }));
}

test('#916.2: two areas of the whole block fail gate 1 (position-doubt)', withEngine(async (t, bridge) => {
    await expectLoud(bridge, [sample('s', [...TOP, LAST, RUNS, '        Number of LSA 68. Checksum 0x2A7C1E', '    Area 0.0.0.1', '        Number of interfaces in this area is 3(4)', '        Number of fully adjacent neighbors in this area is 2', '        Area has no authentication', LAST, '        SPF algorithm executed 12 times', '        Number of LSA 7. Checksum 0x2A7C1E'])], 'position-doubt');
}));

test('#916.2: the area block with no "Area has no authentication" line, or ending at it, is read right', withEngine(async (t, bridge) => {
    await expectRead(bridge, [sample('s', TOP)], [{ attached_this_router: '1' }, { area: '0.0.0.0', interfaces_this_area: '9(11)', neighbors_this_area: '2' }], []);
    const noauth = [...TOP.slice(0, 4), LAST, RUNS];
    const tpl = gc.heuristicTemplate([sample('s', noauth)]);
    const r = await check(bridge, [sample('s', noauth)], tpl);
    assert.equal(r.gate1.passed, true, tpl);
    const vals = records(r.samples.map(s => s.output)).flatMap(x => Object.values(x));
    assert.ok(vals.includes('00:00:22.990') && vals.includes('35480') && !vals.includes('algorithm'), JSON.stringify(vals) + '\n' + tpl);
}));

// A header and rows two spaces apart are a table, as before.
test('#916.2: a header and rows with two-space gaps stay a table that gate 1 passes', withEngine(async (t, bridge) => {
    const lines = ['Name   Status  Count', 'alpha  up      3', 'beta   down    4'];
    await expectRead(bridge, [sample('s', lines)], [{ name: 'alpha', status: 'up', count: '3' }, { name: 'beta', status: 'down', count: '4' }], ['Name', 'Status']);
}));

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

// A rule lined up with the header's "|" heads it, "|---|" or "|===|".
const ALIGNED = (row, ch) => row.replace(/[^|]/g, ch);
for (const [what, ch] of [['"|---|"', '-'], ['"|===|"', '=']]) {
    test(`#922.2: a numbered header over a ${what} rule lined up with its "|" is the header`, withEngine(async (t, bridge) => {
        const head = ['1', '2', '3'];
        const rule = ALIGNED(R(head), ch);
        const samples = [sample('s', [R(head), rule, R(['up', 'dn', 'up']), R(['dn', 'up', 'up'])])];
        const rec = (a, b, c) => ({ n_1: a, n_2: b, n_3: c });
        const tpl = await expectRead(bridge, samples, [rec('up', 'dn', 'up'), rec('dn', 'up', 'up')], head);
        await expectUnseen(bridge, tpl, [R(head), rule, R(['dn', 'dn', 'dn']), R(['4', '5', '6'])], { 3: rec('dn', 'dn', 'dn') }, head);
    }));
}

// A rule whose "|" stand elsewhere than the row's (one per "|" of the
// row): the row heads, but it may as well be a first record over a rule
// drawn by hand, so its rows are in doubt and gate 1 fails (owner
// decision, PR #961). A real numbered-header table so drawn fails too.
for (const [what, rule] of [
    ['a "|---|" rule whose joints stand elsewhere', '|---|---|---|'],
    ['a "|:--|" rule of other widths', '|:-|:-:|-:|'],
    ['a "|===|" rule of other widths', '|========|========|========|'],
]) {
    test(`#922.2: a numbered header over ${what} heads, and its rows fail gate 1 (position-doubt)`, withEngine(async (t, bridge) => {
        const head = ['1', '2', '3'];
        const samples = [sample('s', [R(head), rule, R(['up', 'dn', 'up']), R(['dn', 'up', 'up'])])];
        const { tpl } = await expectLoud(bridge, samples, 'position-doubt');
        assert.match(tpl, /n_1/, tpl);
    }));
}

test('#922.2: a "|---|" rule with another count of joints is no header\'s rule: read as before', withEngine(async (t, bridge) => {
    const samples = [sample('s', [R(['1', '2', '3']), '|---|---|', R(['up', 'dn', 'up']), R(['dn', 'up', 'up'])])];
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /n_1/, tpl);
}));

// A "+" in a header cell is no joint: the header's joints are its "|"
// (r961a M1). "| +1 | 2 |" has three, so a rule of four is not its rule.
test('#922.2: a "+" cell is no joint: "| +1 | 2 |" over a rule of three columns is read as before', withEngine(async (t, bridge) => {
    const samples = [sample('s', ['| +1 | 2  |', '|----|----|----|', '| ab | cd |', '| ef | gh |'])];
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /plus_1|n_2/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.ok(records(r.samples.map(s => s.output)).some(x => Object.values(x).includes('+1')), tpl);
}));

// "+" and decimal headers (#922 item 1) over each rule #922 item 2 takes
// (r961a S1), the short "|=|=|" too: one joint per "|" of the row. Over a
// rule lined up with the row they read; over any other, gate 1 fails.
const RULES = n => [
    ['an unaligned "|---|" rule', '|' + '---|'.repeat(n)],
    ['a "|:-:|" rule', '|' + ':-:|'.repeat(n)],
    ['a "|-|" rule', '|' + '-|'.repeat(n)],
    ['a "|===|" rule', '|' + '========|'.repeat(n)],
    ['a short "|=|" rule', '|' + '=|'.repeat(n)],
];
for (const [head, names] of [
    [['+1', '2'], ['plus_1', 'n_2']],
    [['1', '+1'], ['n_1', 'plus_1']],
    [['0.5', '+2', '3'], ['n_0_5', 'plus_2', 'n_3']],
    [['+1', '2.5'], ['plus_1', 'n_2_5']],
]) {
    const words = [['up', 'dn', 'up'], ['dn', 'up', 'dn']].map(w => w.slice(0, head.length));
    for (const ch of ['-', '=']) {
        test(`#922.1+2: "${R(head).trim()}" over a lined-up "${ch}" rule is the header`, withEngine(async (t, bridge) => {
            const rule = ALIGNED(R(head), ch);
            const samples = [sample('s', [R(head), rule, R(words[0]), R(words[1])])];
            const rec = w => Object.fromEntries(names.map((k, i) => [k, w[i]]));
            const tpl = await expectRead(bridge, samples, words.map(rec), head);
            const un = ['dn', 'dn', 'dn'].slice(0, head.length);
            await expectUnseen(bridge, tpl, [R(head), rule, R(un)], { 3: rec(un) }, head);
        }));
    }
    for (const [what, rule] of RULES(head.length)) {
        test(`#922.1+2: "${R(head).trim()}" over ${what} heads, and its rows fail gate 1 (position-doubt)`, withEngine(async (t, bridge) => {
            const samples = [sample('s', [R(head), rule, R(words[0]), R(words[1])])];
            const { tpl } = await expectLoud(bridge, samples, 'position-doubt');
            assert.match(tpl, new RegExp(names[0]), tpl);
        }));
    }
}

// r961a's gen961 tables (seeds 961 and 31337) labelled header-less: a
// numbered first row over an unaligned rule, rows of words under it. Base
// read the row as a record; a header reading would be as silent. Both
// readings are possible, so gate 1 fails (pipe-0052, a header over its
// own "|===|"-ended rule with one row under it, by #943's one-row rule:
// unmatched-line).
for (const [what, lines] of [
    ['seed 961 pipe-0132', ['| -1         | 2    | 2.5        | 4G   |', '| +1         | +4.6 | +9.1       | -8.2 |', '|=====|=====|-|---|', '| up         | 1/1  | up         | +4.8 |', '| 192.0.2.40 | n/a  | 192.0.2.14 | up   |']],
    ['seed 961 pipe-0241', ['| -1         | -2 |', '| ok         | 90 |', '|---|------------|', '| 2.9        | up |', '| up         | 4G |', '| 192.0.2.51 | 9G |']],
    ['seed 961 pipe-0052', ['| 1G   | -1.5 | 2.5 | 4   |', '| +5.9 | ok   | up  | +1  |', '|------------|-|---|=====|', '| up   | 3G   | -7  | n/a |']],
    ['seed 31337 pipe-0242', ['| -0.5 | 2G    |', '|-|---|', '| up   | rtr-a |', '| eth5 | -9    |', '| ok   | 7.6   |']],
]) {
    test(`#922.2 (r961a ${what}): a numbered row over an unaligned rule fails gate 1`, withEngine(async (t, bridge) => {
        await expectLoud(bridge, [sample('s', lines)]);
    }));
}

// r961b: a shape #922 newly takes for a numbered header (a "|===|" rule,
// a "+1" or "-1.5" cell, a rule whose joints stand elsewhere) reads only
// its own rows. Where a row of its indent and cell count stands outside
// its block, no table reads it and it is no header (a stray row), the
// header is not taken and the input reads as generate-core/55 read it
// (PR #961 round 7). The stray row is in doubt too (#965 item 14): a line
// that reads it but not each of its cells whole fails position-doubt.
// MF1: rows after a blank line under such a table: stray rows, loud.
for (const [what, lines] of [
    ['m5, "|===|" rule', ["| 2          | 3    |", "|============|======|", "| Te0/0      | 4    |", "| ok         | down |", "", "| 192.0.2.39 | up   |"]],
    ['m1, "|===|" rule, three columns', ["| 1          | 2    | 3     |", "|============|======|=======|", "| Te0/0      | 4    | Te0/6 |", "| ok         | 7G   | down  |", "", "| 192.0.2.39 | +9.6 | down  |"]],
    ['m1p, "+1" header over "|---|"', ["| +1         | +2   | +3    |", "|------------|------|-------|", "| Te0/0      | 4    | Te0/6 |", "| ok         | 7G   | down  |", "", "| 192.0.2.39 | +9.6 | down  |"]],
]) {
    test(`#922 (r961b MF1, ${what}): a row after a blank line under the table: read as before, the stray row in doubt (double-match, position-doubt)`, withEngine(async (t, bridge) => {
        await expectStrayLoud(bridge, [sample('s', lines)]);
    }));
}

// MF2: a numbered header over rows of numbers, then a row after a blank
// line (a stray row): read as before, loud with base's double match (the
// stray row is read whole by its own line, so it raises no doubt).
test('#922 (r961b MF2): "| -1 | -2 |" over "|-|-|" and number rows, then a row after a blank: read as before (double-match)', withEngine(async (t, bridge) => {
    const { tpl } = await expectLoud(bridge, [sample('s', ["| -1 | -2   |", "|-|-|", "| -7 | +3.9 |", "| +6 | 57   |", "", "| +6 | 2G   |"])], 'double-match');
    assert.doesNotMatch(tpl, NUMBERED);
}));

// MF3: a numbered block left unmatched (its unaligned rule runs between
// its rows) stays loud when another sample's table line could read it.
for (const [what, texts] of [
    ['b-0075', [["| -1    | -2    |", "|-------|-------|", "| up    | Te0/8 |", "| eth9  | eth2  |", "| ok    | rtr-b |", "| Te0/9 | n/a   |", "", "| -1    | -2    |", "|-------|-------|", "| rtr-a | n/a   |"], ["| Port  | 10         |", "|-------|--|", "| Te0/2 | n/a        |", "| n/a   | 192.0.2.15 |", "|-------|--|", "| up    | up         |", "| Te0/9 | up         |"]]],
    ['r1 + r2', [["| -1    | -2    |", "|-------|-------|", "| up    | Te0/8 |", "| eth9  | eth2  |"], ["| Port  | 10         |", "|-------|--|", "| Te0/2 | n/a        |", "| n/a   | 192.0.2.15 |", "|-------|--|", "| up    | up         |"]]],
]) {
    test(`#922 (r961b MF3, ${what}): a loud numbered block is not read by another sample's line (position-doubt)`, withEngine(async (t, bridge) => {
        await expectLoud(bridge, texts.map((lines, i) => sample('s' + i, lines)), 'position-doubt');
    }));
}

// r961c: a stray row anywhere in the table's sample (not only right after
// blank lines under it): read as before, the stray row in doubt.
for (const [what, texts] of [
    ["v2, \"|===|\" table, blank, a prose line, then the row", [["| 2          | 3    |", "|============|======|", "| Te0/0      | 4    |", "| ok         | down |", "", "Neighbors", "| 192.0.2.39 | up   |"]]],
    ["v3, \"|===|\" table, a prose line with no blank, then the row", [["| 2          | 3    |", "|============|======|", "| Te0/0      | 4    |", "| ok         | down |", "Neighbors:", "| 192.0.2.39 | up   |"]]],
    ["w3, three \"|===|\" columns, a prose line, then the row", [["| 1          | 2    | 3     |", "|============|======|=======|", "| Te0/0      | 4    | Te0/6 |", "| ok         | 7G   | down  |", "", "Peer", "| 192.0.2.39 | +9.6 | down  |"]]],
    ["w4, \"+1\" header over \"|---|\", a \"-----\" line, then the row", [["| +1         | +2   |", "|------------|------|", "| Te0/0      | 4    |", "| ok         | down |", "-----", "| 192.0.2.39 | up   |"]]],
    ["y1, the row above a \"+1\" table", [["| 192.0.2.39 | up   |", "", "| +1         | +2   |", "|------------|------|", "| Te0/0      | 4    |", "| ok         | down |"]]],
    ["y2, the row several prose lines under a \"+1\" table", [["Ports", "| +1         | +2   |", "|------------|------|", "| Te0/0      | 4    |", "| ok         | down |", "", "uptime 5 days", "last reload never", "", "| 192.0.2.39 | up   |"]]],
    ["y3, the row, a prose line, then a \"|===|\" table", [["| 192.0.2.39 | up   |", "Ports", "| 1          | 2    |", "|============|======|", "| Te0/0      | 4    |", "| ok         | down |"]]],
    ["z2, a stacked \"| 1 | 2 |\" / \"| 3 | +4 |\" header, prose, then the row", [["| 1          | 2    |", "| 3          | +4   |", "|------------|------|", "| Te0/0      | 4    |", "| ok         | down |", "", "Neighbors", "| 192.0.2.39 | up   |"]]],
    ["z3, two \"+1\" samples, prose and the row in one", [["| +1         | +2   |", "|------------|------|", "| Te0/0      | 4    |", "| ok         | down |", "", "Neighbors", "| 192.0.2.39 | up   |"], ["| +1         | +2   |", "|------------|------|", "| Te0/1      | 5    |"]]],
]) {
    test(`#922 (r961c MF1, ${what}): a stray row of the table's width: read as before, in doubt (double-match, position-doubt)`, withEngine(async (t, bridge) => {
        await expectStrayLoud(bridge, texts.map((lines, i) => sample('s' + i, lines)));
    }));
}

// r961d: the same holds for a stray row in another sample.
for (const [what, texts] of [
    ["a1, \"|===|\" table in one sample, the row under a prose line in another", [["| 2          | 3    |", "|============|======|", "| Te0/0      | 4    |", "| ok         | down |"], ["Neighbors", "| 192.0.2.39 | up   |"]]],
    ["a1p, \"+1\" header over \"|---|\" in one sample, the row under a prose line in another", [["| +1         | +2   |", "|------------|------|", "| Te0/0      | 4    |", "| ok         | down |"], ["Neighbors", "| 192.0.2.39 | up   |"]]],
    ["a2, \"|===|\" table in one sample, a sample of only the row", [["| 2          | 3    |", "|============|======|", "| Te0/0      | 4    |", "| ok         | down |"], ["| 192.0.2.39 | up   |"]]],
    ["a11, \"|===|\" table in one sample, the row between \"+---+\" frames in another", [["| 2          | 3    |", "|============|======|", "| Te0/0      | 4    |", "| ok         | down |"], ["Neighbors", "+------------+------+", "| 192.0.2.39 | up   |", "+------------+------+"]]],
    ["b0, \"+1\" table in one sample, the row in another", [["| +1         | +2   |", "|------------|------|", "| Te0/0      | 4    |", "| ok         | down |"], ["Neighbors", "| 192.0.2.39 | up   |"]]],
    ["b1, \"+1\" table in two samples, the row in a third", [["| +1         | +2   |", "|------------|------|", "| Te0/0      | 4    |", "| ok         | down |"], ["| +1         | +2   |", "|------------|------|", "| Te0/0      | 4    |", "| ok         | down |"], ["Neighbors", "| 192.0.2.39 | up   |"]]],
]) {
    test(`#922 (r961d MF1, ${what}): a stray row of the table's width in another sample: read as before, in doubt (double-match, position-doubt)`, withEngine(async (t, bridge) => {
        await expectStrayLoud(bridge, texts.map((lines, i) => sample('s' + i, lines)));
    }));
}

// b5: two stray rows split by prose in another sample, each read whole by
// its own line: read as before, loud with base's double match, and no
// position-doubt (each row is read whole).
test('#922 (r961d MF1, b5, "|===|" table in one sample, two rows split by prose in another): read as before (double-match)', withEngine(async (t, bridge) => {
    const samples = [["| 2          | 3    |", "|============|======|", "| Te0/0      | 4    |", "| ok         | down |"], ["Neighbors", "| 192.0.2.39 | up   |", "", "Peers", "| 192.0.2.40 | down |"]].map((lines, i) => sample('s' + i, lines));
    const { tpl, r } = await expectLoud(bridge, samples, 'double-match');
    assert.doesNotMatch(tpl, NUMBERED);
    assert.ok(!r.gate1.failures.some(f => f.rule === 'position-doubt'), JSON.stringify(r.gate1.failures));
}));

// r961e MF1: a stray row in another sample read whole by that sample's own
// line ("| {{ value }} | {{ value_2 }} | {{ value_3 }} |") was failed by
// round 6 with position-doubt. The header is not taken, so each reads as
// generate-core/55 read it and gate 1 passes, as on base. Where one table
// of the input has a stray row and another (the "+1" one in R1) has none,
// neither is taken: the input reads exactly as on base.
const V1 = [
    ["  | +1    | +2 | +3   |", "  |-------|----|------|", "  | Te0/3 | up | down |"],
    ["Interfaces", "  | rtr-b | 44 | rtr-b |", "Neighbors", "  | n/a | eth5 | 198.51.100.50 |"],
];
const V3 = V1.map(ls => ls.map(L => L.replace(/^  /, '')));
const R1 = [
    ["+-------+------+------+------+", "| +0.5  | -1.5 | +2.5 | -3.5 |", "|=======|======|======|======|", "| Te0/6 | 948  | eth4 | 136  |", "| Te0/7 | up   | ok   | 69   |", "+-------+------+------+------+"],
    ["Neighbors", "| down | rtr-b | up | 978 |"],
    ["+-------+------------+---------------+------+", "| +0.5  | -1.5       | +2.5          | -3.5 |", "|=======|============|===============|======|", "| down  | 192.0.2.54 | up            | 83   |", "| rtr-b | down       | 198.51.100.63 | up   |", "+-------+------------+---------------+------+"],
    ["| +1    | +2 | +3    |", "|-------|----|-------|", "| rtr-b | up | Te0/2 |", "", "Neighbors", "| eth1 | ok | 192.0.2.10 | ok |"],
];
for (const [what, texts, rows] of [
    ['V1, an indented "+1" table in one sample, two rows of its width under prose lines in another', V1, [['Te0/3', 'up', 'down'], ['rtr-b', '44', 'rtr-b'], ['n/a', 'eth5', '198.51.100.50']]],
    ['V3, the same at indent 0', V3, [['Te0/3', 'up', 'down'], ['rtr-b', '44', 'rtr-b'], ['n/a', 'eth5', '198.51.100.50']]],
    ['R1, framed "+0.5" tables over "|===|" with strays, and a "+1" table with none (not taken either)', R1, [['Te0/6', '948', 'eth4', '136'], ['Te0/7', 'up', 'ok', '69'], ['down', 'rtr-b', 'up', '978'], ['down', '192.0.2.54', 'up', '83'], ['rtr-b', 'down', '198.51.100.63', 'up'], ['eth1', 'ok', '192.0.2.10', 'ok'], ['rtr-b', 'up', 'Te0/2']]],
]) {
    test(`#922 (r961e MF1, ${what}): rows read whole by their own line pass gate 1, as on base`, withEngine(async (t, bridge) => {
        const samples = texts.map((lines, i) => sample('s' + i, lines));
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        const recs = records(r.samples.map(s => s.output));
        const msg = JSON.stringify(r.gate1.failures) + '\n' + JSON.stringify(recs) + '\n' + tpl;
        assert.equal(r.gate1.passed, true, msg);
        const got = new Set(recs.map(x => Object.values(x).join('|')));
        rows.forEach(row => assert.ok(got.has(row.join('|')), `row ${row.join('|')} not read whole\n${msg}`));
        assert.doesNotMatch(tpl, NUMBERED, `no numbered header is taken\n${msg}`);
    }));
}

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

// r961b N2 (#965 item 12): under "| 1 | 2 | 3 |" over an aligned "|---|"
// rule, a row after a blank line was read by an info line, gate 1
// passing. The row is a stray row of the numbered table's indent and cell
// count, so a line that doesn't read its cells whole fails gate 1.
test('#965 item 12 (r961b N2): a row after a blank line under an aligned "|---|" numbered table fails gate 1 (position-doubt)', withEngine(async (t, bridge) => {
    await expectLoud(bridge, [sample('s', ["| 1          | 2    | 3     |", "|------------|------|-------|", "| Te0/0      | 4    | Te0/6 |", "| ok         | 7G   | down  |", "", "| 192.0.2.39 | +9.6 | down  |"])], 'position-doubt');
}));
