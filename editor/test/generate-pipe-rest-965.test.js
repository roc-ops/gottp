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

// ------------------------------------------------ review r967a

const NUM = ['| 2          | 3    |', '|============|======|', '| Te0/0      | 4    |', '| ok         | down |'];

// MUST-FIX 1: a footer missing its leading or trailing "|" under a
// numbered table, read by its own line with each cell a value, passes as
// at generate-core/57. A row whose line keeps a cell as text ("| {{ value
// }} | up", p/f6, p/f7 above) is still in doubt.
for (const [what, foot] of [
    ['p/e1, no trailing "|"', ['| Total: 2   | errors: 0']],
    ['p/e2, no leading "|"', ['Total 2 | errors 0 |']],
    ['p/e4', ['Showing 2 of 2 | page 1 |']],
    ['p/d6, after a blank line', ['', 'Total: 2 | errors: 0 |']],
]) {
    test(`r967a MUST-FIX 1 (${what}): a footer read by its own line passes gate 1`, withEngine(async (t, bridge) => {
        const { r, recs, msg } = await generate(bridge, [[...NUM, ...foot]]);
        assert.equal(r.gate1.passed, true, msg);
        const got = new Set(recs.flatMap(x => Object.values(x)));
        ['Te0/0', 'down'].forEach(w => assert.ok(got.has(w), w + '\n' + msg));
    }));
}

// Owner decision (2026-12-15, review r967b S1): a footer whose value is a
// word only ("status: ok", "errors: n/a") keeps that word as text, so by
// position alone it is a stray row whose value would be lost ("| 192.0.2.39
// | up", p/f6): it fails gate 1 position-doubt on the footer line, by
// design, where generate-core/57 passed it. A documented cost.
const DASH = ['| 2          | 3    |', '|------------|------|', '| Te0/0      | 4    |', '| ok         | down |'];
for (const [what, lines] of [
    ['r967b A3, "status: ok", no trailing "|"', [...NUM, '| Total: 2   | status: ok']],
    ['r967b A15, "errors: n/a"', [...NUM, '| Total: 2   | errors: n/a']],
    ['r967b B1, under "|---|"', [...DASH, '| Total: 2   | status: ok']],
]) {
    test(`owner decision (${what}): a footer with a word-only value fails gate 1 position-doubt`, withEngine(async (t, bridge) => {
        const { r, msg } = await generate(bridge, [lines]);
        assert.equal(r.gate1.passed, false, msg);
        assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt' && f.sample === 's0' && f.lines.includes(5)), msg);
    }));
}

test('r967a MUST-FIX 1 twin (p/d7): a stray row cut by an info line in another sample still fails gate 1', withEngine(async (t, bridge) => {
    const { r, msg } = await generate(bridge, [NUM, ['| 2          | 3    |', '|============|======|', '| Te0/3      | 5    |', '| eth9 | down']]);
    assert.equal(r.gate1.passed, false, msg);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), msg);
}));

// MUST-FIX 2: a two-row word header, a blank line, then rows under the
// same "|" positions is a table (read as at generate-core/57), not a bare
// box (item 11).
for (const [what, texts, want] of [
    ['p/b6', [['| Local  | Remote |', '| Port   | Port   |', '', '| 10 | 20 |', '| 11 | 21 |']], ['10', '20', '11', '21']],
    ['p/c4, two samples', [['Port map', '', '| Local  | Remote |', '| Port   | Port   |', '', '| 10 | 20 |', '| 11 | 21 |'], ['Port map', '', '| Local  | Remote |', '| Port   | Port   |', '', '| 12 | 22 |']], ['10', '21', '12', '22']],
]) {
    test(`r967a MUST-FIX 2 (${what}): a stacked word header, a blank line, then rows reads every row`, withEngine(async (t, bridge) => {
        const { r, recs, msg } = await generate(bridge, texts);
        assert.equal(r.gate1.passed, true, msg);
        const got = new Set(recs.flatMap(x => Object.values(x)));
        want.forEach(w => assert.ok(got.has(w), w + '\n' + msg));
    }));
}

// Only a stack with nothing over it: rows under a header and a rule not
// at its "|" (here indented one more), then a blank line and a row, are
// rows; at generate-core/57 they were dropped silently (genb s55/b-0296).
test('r967a MUST-FIX 2 (genb s55/b-0296): rows under a rule, a blank line, then a row are not dropped as a header', withEngine(async (t, bridge) => {
    const { r, msg } = await generate(bridge, [['| Slot  | 1    | 2   |', ' |----------|---------|--------|', '| down  | +0.5 | ok  |', '| rtr-c | +7   | up  |', '', '| eth2  | -8   | n/a |', '']]);
    assert.equal(r.gate1.passed, false, msg);
    assert.ok(r.gate1.failures.some(f => f.rule === 'unmatched-line' && f.sample === 's0' && f.lines.includes(3)), msg);
    assert.ok(r.gate1.failures.some(f => f.rule === 'unmatched-line' && f.sample === 's0' && f.lines.includes(4)), msg);
}));

// Owner decision (2026-12-15): two word rows above other content, a box of
// data, are left unmatched (loud); generate-core/57 dropped them silently.
for (const [what, lines] of [
    ['p/c2, over a table', ['| Chassis | Summary |', '| Model | Router |', '', '| Slot | Card | State |', '|------|------|-------|', '| 1 | lc-a | ok |', '| 2 | lc-b | failed |']],
    ['p/c5, over info lines', ['| Device | Inventory |', '| Generated | Nightly |', '', 'hostname edge-1', 'uptime 5 days']],
]) {
    test(`r967a owner decision (${what}): a two-row word box is not dropped (loud)`, withEngine(async (t, bridge) => {
        const { r, msg } = await generate(bridge, [lines]);
        assert.equal(r.gate1.passed, false, msg);
        assert.ok(r.gate1.failures.some(f => f.rule === 'unmatched-line' && f.sample === 's0' && f.lines.includes(1)), msg);
    }));
}

// MUST-FIX 3 (W1942 G3/plf): a table between plain "+---+" frames reads
// its first row as a row (#918 item 2, a known limit); its line would
// read rows left after a blank line too, a header and rows apart from
// their table not told apart: those rows fail gate 1.
const PLF = ['+------------+------------+', '| Port       | Status     |', '+------------+------------+'];
const BOT = '+------------+------------+';
test('r967a MUST-FIX 3 (W1942 G3/plf): rows after a blank line under a plain "+---+" table fail gate 1', withEngine(async (t, bridge) => {
    const { r, msg } = await generate(bridge, [
        [...PLF, '| Front      | ok         |', '| Psu        | failed     |', BOT, '', '| Mgmt       | up         |', '| Core       | up         |', '| Psu        | up         |'],
        [...PLF, '| Core       | failed     |', BOT, '', '| Mgmt       | ok         |', '| Psu        | ok         |'],
    ]);
    assert.equal(r.gate1.passed, false, msg);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), msg);
}));

// Twins: under a header's own rule ("+===+", "|---|") the rows after the
// blank line are read under the header (#965 item 11's gain, W1942 G3/eqf
// and md), and the plain table alone reads as before (the #918 item 2
// limit, p/i1; #969 item 3: a first row between plain frames is a header
// or a first record by its text alone, so quiet, owner decision
// 2026-12-17).
test('r967a MUST-FIX 3 twin (W1942 G3/eqf): under a "+===+" rule the rows after a blank line are read', withEngine(async (t, bridge) => {
    const T = '+----------+----------+';
    const E = '+==========+==========+';
    const row = (a, b) => '| ' + a.padEnd(9) + '| ' + b.padEnd(9) + '|';
    const { r, recs, msg } = await generate(bridge, [
        [T, row('Port', 'Status'), E, row('eth0', 'failed'), row('xe5', 'up'), row('eth1', 'ok'), T, '', row('eth1', 'up'), row('Gi0/2', 'ok')],
        [T, row('Port', 'Status'), E, row('ge-0/0/4', 'up'), row('xe5', 'ok'), row('te1/3', 'up'), T, '', row('Gi0/2', 'up')],
    ]);
    assert.equal(r.gate1.passed, true, msg);
    const got = new Set(recs.map(x => Object.values(x).join('|')));
    ['eth0|failed', 'eth1|up', 'Gi0/2|ok', 'ge-0/0/4|up', 'Gi0/2|up'].forEach(w => assert.ok(got.has(w), w + '\n' + msg));
    assert.ok(!got.has('Port|Status'), msg);
}));

test('r967a MUST-FIX 3 twin (p/i1, known limit #918 item 2): a plain "+---+" table alone reads its header as a row', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [[...PLF, '| Front      | ok         |', '| Psu        | failed     |', BOT], [...PLF, '| Core       | failed     |', BOT]]);
    assert.equal(r.gate1.passed, true, msg);
    assert.ok(recs.some(x => Object.values(x).join('|') === 'Port|Status'), msg);
}));

// MUST-FIX 4: a "|----+----|" rule reads exactly as its "|----|----|"
// twin: same template, same gate 1 (genb s22 b-0765, b-0214).
const G0765 = [
    ['| 1     | 2     | 3          |', '+-------+-------+-------------+', '| Te0/2 | Te0/7 | 192.0.2.72 |', '| rtr-c | down  | n/a        |', '| up    | up    | 192.0.2.97 |', '| eth1  | up    | eth5       |', '', '| 1     | 2     | 3          |', '+-------+-------+-------------+', '| Te0/0 | down  | up         |'],
    ['| 0.5   | 1.5        | 2.5        |', '|-------+------------+------------|   ', '| rtr-b | Te0/9      | ok         |', '| rtr-b | 192.0.2.65 | rtr-c      |', '| Te0/2 | n/a        | rtr-b      |', '|-------+------------+------------|   ', '| n/a   | up         | n/a        |', '| Te0/3 | eth4       | 192.0.2.27 |', '| down  | up         | 192.0.2.99 |'],
];
const G0214 = [
    ['+------------+-----+-------+', '| +          | +1  | +2    |', '|---------- | --- | ----- |', '| rtr-b      | +1  | Te0/9 |', '| eth4       | +9  | up    |', '| ok         | 3.5 | rtr-a |', '+------------+-----+-------+', '', '+------------+-----+-------+', '| 192.0.2.27 | -1  | down  |', '| eth8       | 99  | up    |', '+------------+-----+-------+'],
    ['| +1  | +2   | +3   |', '|-----+------+------|', '| 2G  | -3.5 | -6   |', '| 1/6 | -9.9 | +8.9 |', '|-----+------+------|', '| +9  | 0.8  | -7   |'],
];
for (const [what, texts, pass] of [['b-0765', G0765, true], ['b-0214', G0214, false]]) {
    test(`r967a MUST-FIX 4 (${what}): a "|----+----|" rule reads as its "|----|----|" twin`, withEngine(async (t, bridge) => {
        const plain = texts.map(ls => ls.map(l => (/^\|[-+ ]+\|\s*$/.test(l) ? l.replace(/\+/g, '|') : l)));
        const a = await generate(bridge, texts);
        const b = await generate(bridge, plain);
        assert.equal(a.r.gate1.passed, pass, a.msg);
        assert.equal(b.r.gate1.passed, pass, b.msg);
        assert.deepEqual(a.r.gate1.failures, b.r.gate1.failures);
        assert.deepEqual(sorted(a.recs), sorted(b.recs));
    }));
}

// Known limit (r967a NIT, predates #965): one bare row of two or more
// cells, no frame above or under it, is read as a title and dropped, gate
// 1 passing (p/a1, a10, a11). A row of words alone is a line with no value
// to every line reader; leaving it unmatched there would also leave a
// "| Total: 2 | errors: 0 |" footer after a blank line unmatched, which
// reads right today.
// #969 item 5: by positions a lone row and a title or footer are the same
// line, so this stays quiet (owner decision 2026-12-17).
for (const [what, texts] of [
    ['p/a10, alone', [['| alice | admin |']]],
    ['p/a1, under a prose line', [['Users', '| alice | admin |']]],
    ['p/a11, two samples', [['Users', '| alice | admin |'], ['Users', '| bob | viewer |']]],
]) {
    test(`known limit (r967a NIT, ${what}): one bare "|" row is dropped as a title`, withEngine(async (t, bridge) => {
        const { r, recs, msg } = await generate(bridge, texts);
        assert.equal(r.gate1.passed, true, msg);
        assert.equal(recs.length, 0, msg);
    }));
}

test('known limit twin: a "| Total: 2 | errors: 0 |" footer after a blank line is read', withEngine(async (t, bridge) => {
    const { r, recs, msg } = await generate(bridge, [[...NUM, '', '| Total: 2 | errors: 0 |']]);
    assert.equal(r.gate1.passed, true, msg);
    assert.ok(recs.some(x => String(x.total) === '2' && String(x.errors) === '0'), msg);
}));
