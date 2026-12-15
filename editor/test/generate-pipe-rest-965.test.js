// #965: what PR #961 left of "|" tables. Rows that stand outside a newly
// taken numbered header's block (stray rows) still make the input read as
// generate-core/55 read it, and each is now in doubt too (item 14): a
// template line that reads such a row passes gate 1 only when it reads
// each of the row's cells whole. A stray row missing its leading or its
// trailing "|" counts too (item 10), and so do the stray rows of a base
// numbered header (item 12). Rows with no frame under them are left
// unmatched rather than read as a title and dropped (item 11). An aligned
// "|----+----|" rule heads a numbered header (item 13).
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

const sorted = rs => rs.map(r => JSON.stringify(Object.keys(r).sort().map(k => [k, r[k]]))).sort();

/** generate builds the heuristic template for texts (one sample each) and checks it. */
async function generate(bridge, texts) {
    const samples = texts.map((lines, i) => sample('s' + i, lines));
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const recs = records(r.samples.map(s => s.output));
    return { tpl, r, recs, msg: JSON.stringify(r.gate1.failures) + '\n' + JSON.stringify(recs) + '\n' + tpl };
}

// ------------------------------------------------ item 10

// A stray row of the table's width in its own sample that lacks its
// leading or trailing "|" was read by a line of its own, its cells cut
// ("| {{ value }} | up"), with gate 1 passing. It is in doubt now.
for (const [what, lines] of [
    ['p/f6, no trailing "|"', ['| 2          | 3    |', '|============|======|', '| Te0/0      | 4    |', '| ok         | down |', '| 192.0.2.39 | up']],
    ['p/f7, no leading "|", after a blank line', ['| 2          | 3    |', '|============|======|', '| Te0/0      | 4    |', '| ok         | down |', '', '192.0.2.39 | up   |']],
]) {
    test(`#965 item 10 (${what}): a stray row missing a "|" fails gate 1 (position-doubt)`, withEngine(async (t, bridge) => {
        const { r, msg } = await generate(bridge, [lines]);
        assert.equal(r.gate1.passed, false, msg);
        assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), msg);
    }));
}

// ------------------------------------------------ item 11

// Two rows with no header and no frame under them were read as a title
// and dropped by literal "{{ _start_ }}" lines, gate 1 passing. They are
// left unmatched now (loud).
test('#965 item 11 (L0): two bare "|" rows under a prose line are not dropped as a title (loud)', withEngine(async (t, bridge) => {
    const { r, msg } = await generate(bridge, [['Summary', '| n/a | up    |', '| n/a | Te0/1 |']]);
    assert.equal(r.gate1.passed, false, msg);
    assert.ok(r.gate1.failures.some(f => f.rule === 'unmatched-line'), msg);
}));

// L1: the same rows as stray rows of a "|===|" numbered table's width in
// another sample: the input reads as generate-core/55 read it (the header
// not taken, PR #961 round 7) and the rows are read whole by the table's
// line, gate 1 passing. Base dropped them as a title.
test('#965 item 11 (L1): stray rows in another sample are read whole by the table\'s line', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [
        ['| 2          | 3    |', '|============|======|', '| Te0/0      | 4    |', '| ok         | down |'],
        ['Summary', '| n/a | up    |', '| n/a | Te0/1 |'],
    ]);
    assert.equal(r.gate1.passed, true, msg);
    const got = new Set(recs.map(x => Object.values(x).join('|')));
    ['Te0/0|4', 'ok|down', 'n/a|up', 'n/a|Te0/1'].forEach(w => assert.ok(got.has(w), w + '\n' + msg));
}));

// Twins that keep their reading: a title row over a framed table, and
// rows with a digit-led cell (#922 item 3's header-less table).
test('#965 item 11 twin: rows led by a number cell are still a header-less table', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [['| -1   | 0    | 1    |', '| up   | down | up   |', '| down | up   | up   |']]);
    assert.equal(r.gate1.passed, true, msg);
    assert.equal(recs.length, 3, msg);
}));

// ------------------------------------------------ item 12

// r961b m1d: under "| 1 | 2 | 3 |" over an aligned "|---|" rule (a base
// shape), a row after a blank line was read by an info line, gate 1
// passing. It is a stray row of the numbered table, in doubt.
test('#965 item 12 (m1d): a row after a blank line under a base numbered table fails gate 1 (position-doubt)', withEngine(async (t, bridge) => {
    const { r, msg } = await generate(bridge, [['| 1          | 2    | 3     |', '|------------|------|-------|', '| Te0/0      | 4    | Te0/6 |', '| ok         | 7G   | down  |', '', '| 192.0.2.39 | +9.6 | down  |']]);
    assert.equal(r.gate1.passed, false, msg);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), msg);
}));

// ------------------------------------------------ item 13

// r961b N1: "| +1 | +2 |" (or "| 1 | 2 |") over an aligned "|----+----|"
// rule with no top frame was read as a record. The rule's "+" joints stand
// at the row's "|", so the row heads.
for (const [what, head, names] of [
    ['"+1"', '| +1 | +2    |', ['plus_1', 'plus_2']],
    ['"1"', '| 1  | 2     |', ['n_1', 'n_2']],
]) {
    test(`#965 item 13 (${what} over "|----+-------|"): the numbered header is read as one`, withEngine(async (t, bridge) => {
        const { r, recs, msg } = await generate(bridge, [[head, '|----+-------|', '| up | rtr-a |', '| dn | rtr-b |']]);
        assert.equal(r.gate1.passed, true, msg);
        assert.deepEqual(sorted(recs), sorted([{ [names[0]]: 'up', [names[1]]: 'rtr-a' }, { [names[0]]: 'dn', [names[1]]: 'rtr-b' }]), msg);
    }));
}

// A rule whose "+" joints stand elsewhere is no such rule: read as before.
test('#965 item 13 twin: a "|--+---------|" rule with its joint off the row\'s "|" does not head', withEngine(async (t, bridge) => {
    const { tpl } = await generate(bridge, [['| +1 | +2    |', '|--+---------|', '| up | rtr-a |', '| dn | rtr-b |']]);
    assert.doesNotMatch(tpl, /\{\{ plus_1/, tpl);
}));

// genb s44/b-0865: a "|----+----|" header whose taking would send the
// input to the #961 fallback heads nothing; the other samples read as
// before (here a framed table whose rows are in doubt), not by the
// fallback, which read them with no doubt and passed with a wrong row.
test('#965 item 13 twin (b-0865): a "|----+----|" header that would send the input to the fallback is not taken', withEngine(async (t, bridge) => {
    const { r, msg } = await generate(bridge, [
        ['+------+------+------------+------+', '| Port | 10   | 20         | 30   |', '|=|=|=|=|', '| down | 1/8  | Te0/5      | 83   |', '| down | 7.6  | 192.0.2.6  | 1.2  |', '| down | 17   | up         | +2.2 |', '+------+------+------------+------+'],
        ['  | 1G   | 2G | 3G   | 4G    |', '  ||---------|-------|---------|----------|', '  | eth6 | ok | n/a  | n/a   |', '', '  | ok   | ok | eth2 | rtr-b |'],
        ['| -1 | -2   |', '|----+------|', '| +1 | 9.9  |', '', '| -1 | -2   |', '|----+------|', '| +6 | 9.4  |', '| -3 | -1.2 |'],
    ]);
    assert.equal(r.gate1.passed, false, msg);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), msg);
}));

// ------------------------------------------------ item 14

// A stray row is in doubt only for a line that doesn't read each of its
// cells whole: a hand-written line that splits a cell fails gate 1, one
// that reads every cell passes.
const M1D = ['| 1          | 2    | 3     |', '|------------|------|-------|', '| Te0/0      | 4    | Te0/6 |', '| ok         | 7G   | down  |', '', '| 192.0.2.39 | +9.6 | down  |'];
const TABLE = '<group void="">\n| 1 | 2 | 3 | {{ _start_ | _exact_ }}\n|------------|------|-------| {{ _start_ }}\n</group>\n<group name="n_1s*">\n| {{ n_1 | re("\\S*[A-Za-z]\\S*") }} | {{ n_2 }} | {{ n_3 }} |\n</group>\n';
test('#965 item 14: a line that reads every cell of a stray row whole passes gate 1', withEngine(async (t, bridge) => {
    const samples = [sample('s', M1D)];
    const tpl = TABLE + '<group name="peer">\n| {{ ip | IP }} | {{ rate }} | {{ state }} |\n</group>\n';
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures));
}));

test('#965 item 14: a line that cuts a stray row\'s cell fails gate 1 (position-doubt)', withEngine(async (t, bridge) => {
    const samples = [sample('s', M1D)];
    const tpl = TABLE + '<group name="peer">\n| {{ a | DIGIT }}.{{ b }} | {{ c }} | {{ d }} |\n</group>\n';
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, tpl);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt' && f.lines.includes(6)), JSON.stringify(r.gate1.failures));
}));
