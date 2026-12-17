// #977: the loud and naming leftovers of #969 after PR #976, and the
// input-wide fallback of #965 item 14 re-derived on generate-core/59.
// Each is pinned as it reads today (no template change): no rule from
// positions, spacing, rule shapes, blank lines and which lines stand in
// which samples reads any of them right without failing a valid twin or
// reading an unseen row wrong.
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
    const per = r.samples.map(s => records(s.output));
    const recs = per.flat();
    return { tpl, r, per, recs, msg: JSON.stringify(r.gate1.failures) + '\n' + JSON.stringify(per) + '\n' + tpl };
}

/** values is each record's values, sorted, one string per record, sorted. */
const values = recs => recs.map(x => Object.values(x).sort().join(' ')).sort();
const rules = r => [...new Set((r.gate1.failures || []).map(f => f.rule))].sort();

// ------------------------------------------------ item 2 (loud, kept)

// A numbered header whose every cell reads as a number ("| 1G | 2G |")
// over rows of numbers has no column whose capture can keep the header
// row off the table's line (numberedGuard, #810): a template line sees no
// frames, so the header would be read as a record. It is left unmatched
// (loud), with its dashplus rule ("|------+------|") as with its plain
// twin ("|------|------|"). Only cell text could set the header apart.
const NUM_OVER_NUM = rule => ['  | 1G   | 2G   |', rule, '  | +7   | 3.5  |', '  | -2   | 9G   |'];
for (const [what, rule] of [
    ['dashplus rule', '  |------+------|'],
    ['plain twin', '  |------|------|'],
]) {
    test(`#977 item 2 (genb s33/b-0015, ${what}): a numbered header of numbers over rows of numbers stays loud`, withEngine(async (t, bridge) => {
        const { r, recs, msg } = await generate(bridge, [NUM_OVER_NUM(rule)]);
        assert.equal(r.gate1.passed, false, msg);
        assert.deepEqual(rules(r), ['unmatched-line'], msg);
        assert.equal(recs.length, 0, msg);
    }));
}

// A numbered header ("| Slot | 1 | 2 | 3 |") in one sample and a table of
// the same indent and cell count under no header it can be scoped by in
// another (#813): a template line can't tell their rows apart, so both
// are left unmatched. A numbered header is never scoped (scopeProven): its
// row would be read by the other table's line. Loud with the dashplus rule
// as with the plain twin.
const SLOTS = rule => [
    '| Slot  | 1    | 2          | 3    |',
    rule,
    '| rtr-b | +7   | n/a        | -1.2 |',
    '| ok    | +9   | 192.0.2.39 | 2    |',
    '',
    '| Slot  | 1    | 2          | 3    |',
    rule,
    '| down  | -5.8 | rtr-c      | +5   |',
];
const SIGNED = ['| +0.5 | -1.5 | +2.5 | -3.5 |', '|=||=|=|=|', '| 0.7  | -4   | 5G   | +7   |', '| +9.3 | 67   | +0.2 | 6G   |'];
for (const [what, rule] of [
    ['dashplus rule', '|-------+------+------------+------|'],
    ['plain twin', '|-------|------|------------|------|'],
]) {
    test(`#977 item 2 (genb s11/b-0388, ${what}): a numbered table beside a same-width table of another sample stays loud`, withEngine(async (t, bridge) => {
        const { r, msg } = await generate(bridge, [SLOTS(rule), SIGNED]);
        assert.equal(r.gate1.passed, false, msg);
        assert.ok(r.gate1.failures.some(f => f.rule === 'unmatched-line'), msg);
    }));
}

// ------------------------------------------------ item 3 (loud, kept)

// Bare all-word rows with no header and no frame (#965 item 11): a title,
// a header over one row and two rows of a table stand at the same
// positions, so they are left unmatched (empty template), not guessed.
test('#977 item 3 (#965 item 11): a bare all-word table stays loud with an empty template', withEngine(async (t, bridge) => {
    const { tpl, r, recs, msg } = await generate(bridge, [['| alice | admin |', '| bob   | user  |']]);
    assert.equal(r.gate1.passed, false, msg);
    assert.deepEqual(rules(r), ['unmatched-line'], msg);
    assert.equal(recs.length, 0, msg);
    assert.ok(!/\{\{/.test(tpl.replace(/^#.*$/gm, '')), msg);
}));

// ------------------------------------------------ item 4 (loud, kept)

// An OSPF status block (#916.2): its SPF lines read each other's rows,
// so gate 1 fails position-doubt (#961). Two more defects ride on it
// and stay as they are: the quoted process name is cut at its space, so
// its value keeps the closing quote ("0\""), and the repeated prose lines
// share one "_more" joinmatches list that isn't kept in step across them
// (markRepeats, #965 item 15). Neither changes the outcome: the input is
// loud through the SPF lines whatever they read.
const OSPF = [
    ' Routing Process "ospf 0" with ID 192.0.2.1',
    ' Process is not up',
    ' Process bound to VRF default',
    ' Conforms to RFC2328, and RFC1583Compatibility flag is disabled',
    ' Supports only single TOS(TOS0) routes',
    ' Supports opaque LSA',
    ' Do not support Restarting',
    ' SPF schedule delay 5 secs, Hold time between two SPFs 10 secs',
    ' Refresh timer 10 secs',
    ' Number of incomming current DD exchange neighbors 0/5',
    ' Number of outgoing current DD exchange neighbors 0/5',
    ' Number of external LSA 312. Checksum 0xA1B2C3',
    ' Number of opaque AS LSA 0. Checksum 0x000000',
    ' Number of non-default external LSA 310',
    ' External LSA database is unlimited.',
    ' Number of LSA originated 1',
    ' Number of LSA received 48211',
    ' Number of areas attached to this router: 1',
    '    Area 0.0.0.0 (BACKBONE)',
    '        Number of interfaces in this area is 4(6)',
    '        Number of fully adjacent neighbors in this area is 3',
    '        Area has no authentication',
    '        SPF algorithm last executed 00:00:41.250 ago',
    '        SPF algorithm executed 1712 times',
    '        Number of LSA 42. Checksum 0x3C4D5E',
];
test('#977 item 4 (#916.2, #965 items 15 and 16): an OSPF status block stays loud (position-doubt)', withEngine(async (t, bridge) => {
    const { tpl, r, msg } = await generate(bridge, [OSPF]);
    assert.equal(r.gate1.passed, false, msg);
    assert.deepEqual(rules(r), ['position-doubt'], msg);
    // (Pinned as they are: the quote kept in the value, the shared list.)
    assert.match(tpl, /Routing Process "ospf \{\{ routing_process \| re\("\\\\S\*\\\\d\\\\S\*"\) \}\} with ID/, msg);
    assert.match(tpl, /_more \| joinmatches \| to_list \}\}[^\n]*\n[^\n]*_more \| joinmatches \| to_list \}\}/, msg);
}));

// ------------------------------------------------ item 5 (kept)

// A group's name follows the order its table first appears across the
// samples (col1s, col1s_2, col1s_3), as every group's order does. Put the
// samples in another order and the same table's group is named otherwise;
// what is read and gate 1's verdict are the same. Naming groups in an
// order of their own would rename the groups of every input with more
// than one table and read nothing new.
const B0809 = [
    [
        '+-------+-----+-------+------+',
        '| 0.5   | 1.5 | 2.5   | 3.5  |',
        '|-------+-----+-------+--|',
        '| Te0/2 | 1/5 | n/a   | +2   |',
        '| Te0/6 | 1/6 | ok    | +6.4 |',
        '| up    | 71  | Te0/7 | 1/6  |',
        '+-------+-----+-------+------+',
        '',
        '+-------+-----+-------+------+',
        '| n/a   | 9G  | eth3  | -2.2 |',
        '| rtr-a | 1/4 | up    | 3G   |',
        '+-------+-----+-------+------+',
    ],
    ['  +------+------+------+------+', '  | +0.5 | -1.5 | +2.5 | -3.5 |', '  |------|------|------|--|', '  | 1.6  | 7.8  | 1/3  | 21   |', '  | +9   | 4.5  | -5.4 | -8.6 |', '  +------+------+------+------+'],
    ['| Port  | 10    |', '|=|=|', '| eth4  | eth9  |', '', '| n/a   | eth7  |', '| rtr-c | up    |', '| eth4  | Te0/2 |'],
];
test('#977 item 5 (genb s22/b-0809): group names follow sample order; values and gate 1 do not', withEngine(async (t, bridge) => {
    const a = await generate(bridge, B0809);
    const b = await generate(bridge, [B0809[2], B0809[0], B0809[1]]);
    assert.equal(a.r.gate1.passed, false, a.msg);
    assert.equal(b.r.gate1.passed, false, b.msg);
    assert.deepEqual(values(a.recs), values(b.recs));
    const groups = r => r.samples.flatMap(s => s.output.flatMap(Object.keys)).sort();
    assert.deepEqual(groups(a.r), ['col1s', 'col1s_2', 'col1s_3'], a.msg);
    assert.deepEqual(groups(b.r), ['col1s', 'col1s_2', 'col1s_3'], b.msg);
    // (The two-column table: col1s_3 when it comes last, col1s when first.)
    assert.ok(Object.keys(a.r.samples[2].output[0]).includes('col1s_3'), a.msg);
    assert.ok(Object.keys(b.r.samples[0].output[0]).includes('col1s'), b.msg);
}));

// ------------------------------------------------ item 6 (known limits)

// #965 item 14's fallback re-derived on generate-core/59 (#977 item 6):
// every input whose fallback reading passes gate 1 with a value lost or
// misnamed is one of these shapes (or #969 item 7's box after a blank
// line), each read as generate-core/55 read it and each position-ambiguous
// (owner decision 2026-12-17: quiet). Putting the fallback's strays in
// doubt would fail their twins too: the legend twin below takes the
// fallback with its row as the stray, at the same positions.

// A. A lone "|" row after a blank line and a label, under a table of a
// numbered header (the fallback's stray), is read as a title and dropped.
// A legend row stands there the same way and is a title (#969 item 5).
const FRESH = [['  | +0.5 | -1.5 |', '  |======|======|', '  | up   | 267  |']];
const lone = (label, row) => ['  | 2  | 3  | 4     |', '  |----|----|-------|', '  | up | up | rtr-b |', '', label, row];
test('known limit (#977 item 6 A, gene e2/e-0003): a lone row after a label is dropped as a title', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [...FRESH, lone('Interfaces', '  | ok | ok |')]);
    assert.equal(r.gate1.passed, true, msg);
    assert.ok(!values(recs).includes('ok ok'), msg);
}));
test('#977 item 6 A twin: a legend row there is a title, quiet as well', withEngine(async (t, bridge) => {
    const { r, msg } = await generate(bridge, [...FRESH, lone('Legend', '  | up | down |')]);
    assert.equal(r.gate1.passed, true, msg);
}));

// B. A numbered header over a rule not at its indent (" |------|") is
// not proven by its rule: it is read as a "label | value" line, its
// number read as a value and its word kept as text. Only the kinds of
// its cells tell it from a key/value line over rows.
test('known limit (#977 item 6 B, genb s22/b-0065): a header over a rule off its indent reads as a label line', withEngine(async (t, bridge) => {
    const { tpl, r, msg } = await generate(bridge, [['| Port | 10  |', ' |---------|--------|', '| +4   | 38  |', '| +4.7 | 7G  |', '| 8G   | 1/7 |', '| 20   | 3G  |']]);
    assert.equal(r.gate1.passed, true, msg);
    assert.match(tpl, /^\| Port \| \{\{ port /m, msg);
}));

// A-variant. A lone "|" row of another indent is read by an info line
// that keeps a word cell as text ("down"): a lone row stands as a title
// or a label line does (#969 item 5).
test('known limit (#977 item 6, gene e1/e-0029): a lone row of another indent keeps a word cell as text', withEngine(async (t, bridge) => {
    const { tpl, r, msg } = await generate(bridge, [
        ['| +0.5  | -1.5 | +2.5  |', '|=======|======|=======|', '| ok    | 571  | down  |', '| rtr-c | 829  | rtr-a |'],
        ['Interfaces', '  | 192.0.2.2 | down | Te0/7 |'],
    ]);
    assert.equal(r.gate1.passed, true, msg);
    assert.match(tpl, /\| down \| \{\{/, msg);
}));

// C. A header over "|===|" in one sample and a table with no header and a
// rule under its first rows in another: rows over a rule are a header in
// one and rows in the other, at the same positions. The header is read as
// a row; no value is lost (a duplicate record, not a miss).
test('known limit (#977 item 6 C, r961a pipe-0177): a header beside a header-less table with a mid rule is read as a row', withEngine(async (t, bridge) => {
    const { r, per, msg } = await generate(bridge, [
        ['| Host0     | Type1 |', '|===========|=======|', '| rtr-a     | down  |', '| 192.0.2.6 | +5    |'],
        ['| -0.5 | 2G   |', '| +0.7 | +6.5 |', '|------|------|', '| 87   | 32   |', '| +4   | -4.8 |'],
    ]);
    assert.equal(r.gate1.passed, true, msg);
    assert.deepEqual(values(per[0]), ['+5 192.0.2.6', 'Host0 Type1', 'down rtr-a'], msg);
    assert.equal(per[1].length, 4, msg);
}));
