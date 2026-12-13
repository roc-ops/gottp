// A "|" table whose header cells are numbers (slot headers, #810): the row
// at the top of a framed table, over a jointed rule, is the header by where
// it stands, even when its cells are numbers. Structure decides, never the
// text of a cell (#809's lesson): when a rule like the one under that row
// also runs between the rows below it, header and data can't be told apart,
// and the block is left unmatched (gate 1 fails loudly).
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const fs = require('node:fs');
const { execFileSync } = require('node:child_process');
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

/** records flattens an output into its records (objects of scalar values). */
function records(x, out = []) {
    if (Array.isArray(x)) x.forEach(y => records(y, out));
    else if (x && typeof x === 'object') {
        const own = Object.fromEntries(Object.entries(x).filter(([, v]) => v === null || typeof v !== 'object').map(([k, v]) => [k, String(v)]));
        if (Object.keys(own).length) out.push(own);
        Object.values(x).forEach(v => v && typeof v === 'object' && records(v, out));
    }
    return out;
}

/** values is every scalar value of an output. */
const values = x => records(x).flatMap(r => Object.values(r).map(String));

/**
 * expectHeader: gate 1 passes and the output's records are exactly want
 * (each an object of column name → value), or gate 1 fails. Never a header
 * cell read as a value.
 */
async function expectHeader(bridge, samples, want, headerCells) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const outs = r.samples.map(s => s.output);
    const msg = JSON.stringify(outs) + '\n' + tpl;
    const vals = values(outs);
    headerCells.forEach(h => assert.ok(!vals.includes(h), `header cell ${h} read as a value\n${msg}`));
    assert.equal(r.gate1.passed, true, msg);
    assert.deepEqual(records(outs), want, msg);
    return { tpl, r };
}

/** expectLoud: gate 1 fails, and no header cell is read as a value. */
async function expectLoud(bridge, samples, headerCells) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const outs = r.samples.map(s => s.output);
    const msg = JSON.stringify(outs) + '\n' + tpl;
    assert.equal(r.gate1.passed, false, msg);
    const vals = values(outs);
    headerCells.forEach(h => assert.ok(!vals.includes(h), `header cell ${h} read as a value\n${msg}`));
}

// ------------------------------------------------ the #810 shape and variants

test('a framed table whose header row is all numbers reads its rows under them (#810)', withEngine(async (t, bridge) => {
    const samples = [sample('slots', [
        '+------+------+------+',
        '| 1    | 2    | 3    |',
        '+------+------+------+',
        '| up   | up   | down |',
        '+------+------+------+',
    ])];
    await expectHeader(bridge, samples, [{ n_1: 'up', n_2: 'up', n_3: 'down' }], ['1', '2', '3']);
}));

test('a numeric header over several rows with no rule between them (#810)', withEngine(async (t, bridge) => {
    const samples = [sample('slots', [
        '+------+------+------+',
        '| 1    | 2    | 3    |',
        '+------+------+------+',
        '| up   | up   | down |',
        '| down | up   | up   |',
        '| up   | down | up   |',
        '+------+------+------+',
    ])];
    await expectHeader(bridge, samples, [
        { n_1: 'up', n_2: 'up', n_3: 'down' },
        { n_1: 'down', n_2: 'up', n_3: 'up' },
        { n_1: 'up', n_2: 'down', n_3: 'up' },
    ], ['1', '2', '3']);
}));

test('a numeric header over a "+===+" rule, rows ruled with "+---+" (#810)', withEngine(async (t, bridge) => {
    const samples = [sample('slots', [
        '+------+------+',
        '| 1    | 2    |',
        '+======+======+',
        '| up   | down |',
        '+------+------+',
        '| down | up   |',
        '+------+------+',
    ])];
    await expectHeader(bridge, samples, [{ n_1: 'up', n_2: 'down' }, { n_1: 'down', n_2: 'up' }], ['1', '2']);
}));

test('a numeric header over a markdown "|---|" rule (#810)', withEngine(async (t, bridge) => {
    const samples = [sample('slots', [
        '| 1    | 2    | 3    |',
        '|------|------|------|',
        '| up   | up   | down |',
        '| down | up   | up   |',
    ])];
    await expectHeader(bridge, samples, [
        { n_1: 'up', n_2: 'up', n_3: 'down' },
        { n_1: 'down', n_2: 'up', n_3: 'up' },
    ], ['1', '2', '3']);
}));

test('an indented framed table with a numeric header (#810)', withEngine(async (t, bridge) => {
    const samples = [sample('slots', [
        'Slot map:',
        '  +------+------+------+',
        '  | 1    | 2    | 3    |',
        '  +------+------+------+',
        '  | up   | up   | down |',
        '  | down | up   | up   |',
        '  +------+------+------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const msg = JSON.stringify(r.samples[0].output) + '\n' + tpl;
    assert.equal(r.gate1.passed, true, msg);
    const recs = records(r.samples[0].output).filter(x => 'n_1' in x);
    assert.deepEqual(recs, [{ n_1: 'up', n_2: 'up', n_3: 'down' }, { n_1: 'down', n_2: 'up', n_3: 'up' }], msg);
    assert.ok(!values(r.samples[0].output).includes('3'), msg);
}));

test('a header of a word and numbers, "| Slot | 1 | 2 |" (#810)', withEngine(async (t, bridge) => {
    const samples = [sample('slots', [
        '+------+------+------+',
        '| Slot | 1    | 2    |',
        '+------+------+------+',
        '| fan  | up   | down |',
        '| psu  | up   | up   |',
        '+------+------+------+',
    ])];
    await expectHeader(bridge, samples, [
        { slot: 'fan', n_1: 'up', n_2: 'down' },
        { slot: 'psu', n_1: 'up', n_2: 'up' },
    ], ['Slot', '1', '2']);
}));

test('a numeric header with an empty corner cell (#810)', withEngine(async (t, bridge) => {
    const samples = [sample('slots', [
        '+------+------+------+',
        '|      | 1    | 2    |',
        '+------+------+------+',
        '| fan  | up   | down |',
        '| psu  | up   | up   |',
        '+------+------+------+',
    ])];
    await expectHeader(bridge, samples, [
        { col1: 'fan', n_1: 'up', n_2: 'down' },
        { col1: 'psu', n_1: 'up', n_2: 'up' },
    ], ['1', '2']);
}));

test('a numeric header template reads another sample of the table under the same header (#810)', withEngine(async (t, bridge) => {
    const samples = [
        sample('a', ['+------+------+', '| 1    | 2    |', '+------+------+', '| up   | down |', '+------+------+']),
        sample('b', ['+------+------+', '| 1    | 2    |', '+------+------+', '| down | down |', '| up   | up   |', '+------+------+']),
    ];
    await expectHeader(bridge, samples, [
        { n_1: 'up', n_2: 'down' },
        { n_1: 'down', n_2: 'down' },
        { n_1: 'up', n_2: 'up' },
    ], ['1', '2']);
}));

// ------------------------------------------------ ambiguous: stay loud

test('a numeric first row in a table ruled between every row is no header, and the block is loud (#810)', withEngine(async (t, bridge) => {
    // The rule under the first row is the rule between every row: the
    // first row may be a header or the first data row. Loud.
    const samples = [sample('ruled', [
        '+------+------+',
        '| 1    | 2    |',
        '+------+------+',
        '| up   | down |',
        '+------+------+',
        '| down | up   |',
        '+------+------+',
    ])];
    await expectLoud(bridge, samples, ['1', '2']);
}));

test('a numeric first row over groups of rows ruled as it is, is loud (#810)', withEngine(async (t, bridge) => {
    const samples = [sample('grouped', [
        '+------+------+',
        '| 1    | 2    |',
        '+------+------+',
        '| up   | down |',
        '| up   | up   |',
        '+------+------+',
        '| down | up   |',
        '+------+------+',
    ])];
    await expectLoud(bridge, samples, ['1', '2']);
}));

test('an all-number table ruled between every row is loud, never a header (#810)', withEngine(async (t, bridge) => {
    const samples = [sample('nums', [
        '+------+------+',
        '| 1    | 10   |',
        '+------+------+',
        '| 2    | 20   |',
        '+------+------+',
        '| 3    | 30   |',
        '+------+------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const msg = JSON.stringify(r.samples[0].output) + '\n' + tpl;
    assert.doesNotMatch(tpl, /n_1|n_10/, msg);
    assert.equal(r.gate1.passed, false, msg);
}));

// ------------------------------------------------ look-alikes: unchanged

test('a numeric first data row under a word header stays data (#810 look-alike)', withEngine(async (t, bridge) => {
    const samples = [sample('cards', [
        '+------+------+',
        '| Slot | Card |',
        '+------+------+',
        '| 1    | 2    |',
        '+------+------+',
        '| 3    | 4    |',
        '+------+------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const msg = JSON.stringify(r.samples[0].output) + '\n' + tpl;
    assert.equal(r.gate1.passed, true, msg);
    assert.deepEqual(records(r.samples[0].output), [{ slot: '1', card: '2' }, { slot: '3', card: '4' }], msg);
}));

test('a numeric first data row under a word header, rows unruled, stays data (#810 look-alike)', withEngine(async (t, bridge) => {
    const samples = [sample('cards', [
        '+------+------+',
        '| Slot | Card |',
        '+------+------+',
        '| 1    | 2    |',
        '| 3    | 4    |',
        '+------+------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const msg = JSON.stringify(r.samples[0].output) + '\n' + tpl;
    assert.equal(r.gate1.passed, true, msg);
    assert.deepEqual(records(r.samples[0].output), [{ slot: '1', card: '2' }, { slot: '3', card: '4' }], msg);
}));

test('a numeric row with no rule under it is read as base reads it (#810 look-alike)', withEngine(async (t, bridge) => {
    // No jointed rule under the first row: not the header position, so the
    // generator's output is the one it gave before #810.
    const samples = [sample('plain', [
        '+------+------+',
        '| 1    | 10   |',
        '| 2    | 20   |',
        '+------+------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /n_1\b|n_10\b/, tpl);
}));

// ------------------------------------------------ the header row kept off the rows

test('a numeric header over numeric rows is loud: no capture can keep the header row off the rows (#810)', withEngine(async (t, bridge) => {
    // A template line sees no frames: "| 1 | 2 |" would be read as a row
    // by any line that reads "| 5 | 7 |".
    const samples = [sample('counts', [
        '+------+------+',
        '| 1    | 2    |',
        '+------+------+',
        '| 5    | 7    |',
        '| 6    | 8    |',
        '+------+------+',
    ])];
    await expectLoud(bridge, samples, ['1', '2']);
}));

test('a row whose value is its column\'s header number is never dropped silently (#810)', withEngine(async (t, bridge) => {
    // The column that keeps the header row off reads every word but "1";
    // a row with "1" there is left unmatched (loud), never lost.
    const samples = [sample('slots', [
        '+------+------+',
        '| 1    | 2    |',
        '+------+------+',
        '| up   | down |',
        '| 1    | up   |',
        '+------+------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const out = r.samples[0].output;
    const msg = JSON.stringify(out) + '\n' + tpl;
    if (r.gate1.passed) assert.deepEqual(records(out), [{ n_1: 'up', n_2: 'down' }, { n_1: '1', n_2: 'up' }], msg);
}));

test('an unseen sample\'s row holding the header number is unmatched, not lost (#810)', withEngine(async (t, bridge) => {
    const seen = [sample('a', ['+------+------+', '| 1    | 2    |', '+------+------+', '| up   | down |', '| down | up   |', '+------+------+'])];
    const tpl = gc.heuristicTemplate(seen);
    const unseen = [sample('b', ['+------+------+', '| 1    | 2    |', '+------+------+', '| up   | down |', '| 1    | up   |', '+------+------+'])];
    const r = await check(bridge, unseen, tpl);
    const msg = JSON.stringify(r.samples[0].output) + '\n' + tpl;
    assert.equal(r.gate1.passed, false, msg);
    assert.ok(!records(r.samples[0].output).some(x => x.n_1 === '1' && x.n_2 === '2'), msg);
}));

test('under "| Slot | 1 | 2 |", a row with "1" in a number column is read (#810)', withEngine(async (t, bridge) => {
    // The header row is kept off by its word "Slot", so a value "1" under
    // the "1" column is a value like any other.
    const samples = [sample('slots', [
        '+------+------+------+',
        '| Slot | 1    | 2    |',
        '+------+------+------+',
        '| fan  | 1    | up   |',
        '| psu  | up   | 2    |',
        '+------+------+------+',
    ])];
    await expectHeader(bridge, samples, [
        { slot: 'fan', n_1: '1', n_2: 'up' },
        { slot: 'psu', n_1: 'up', n_2: '2' },
    ], ['Slot']);
}));

// ------------------------------------------------ rows the void header line would read (#819 review)

// TTP reads a digit in a line's text as any number, so the void header
// line "| 1 | 2 |" reads every row of numbers in that layout. Such a row in
// any sample makes the block loud: never ignored while gate 1 passes.
const SWALLOWED = {
    'a row of numbers with the header number in the guarded cell': ['+------+------+', '| 1    | 2    |', '+------+------+', '| up   | dn   |', '| 1    | 5    |', '+------+------+'],
    'a data row equal to the header': ['+------+------+------+', '| 1    | 2    | 3    |', '+------+------+------+', '| up   | up   | down |', '| 1    | 2    | 3    |', '+------+------+------+'],
    'a row of other numbers': ['+------+------+', '| 1    | 2    |', '+------+------+', '| up   | dn   |', '| 4    | 5    |', '+------+------+'],
};
for (const [name, lines] of Object.entries(SWALLOWED)) {
    test(`a numbered header over ${name} is loud, no row ignored (#810, #819 review)`, withEngine(async (t, bridge) => {
        await expectLoud(bridge, [sample('s', lines)], []);
    }));
}

test('a numbered header over rows of numbers in another sample is loud (#810, #819 review)', withEngine(async (t, bridge) => {
    const samples = [
        sample('a', ['+------+------+', '| 1    | 2    |', '+------+------+', '| up   | dn   |', '+------+------+']),
        sample('b', ['+------+------+', '| 1    | 2    |', '+------+------+', '| dn   | up   |', '| 1    | 7    |', '+------+------+']),
    ];
    await expectLoud(bridge, samples, []);
}));

test('a header with a negative number is a numbered header, "-1" named minus_1 (#810, #819 review, #825 item 1)', withEngine(async (t, bridge) => {
    // ("-1" and "1" would both be n_1, #819 review: "-1" is minus_1.)
    const samples = [sample('temps', ['+------+------+------+', '| -1   | 0    | 1    |', '+------+------+------+', '| lo   | ok   | hi   |', '| ok   | ok   | hi   |', '+------+------+------+'])];
    const { tpl } = await expectHeader(bridge, samples, [{ minus_1: 'lo', n_0: 'ok', n_1: 'hi' }, { minus_1: 'ok', n_0: 'ok', n_1: 'hi' }], ['-1', '0', '1']);
    assert.doesNotMatch(tpl, /\bn_1_2\b|NOT_/, tpl);
}));

// ------------------------------------------------ unseen rows the void header line read (#820)

// TTP reads a digit in a template line's text as any number, so a void
// "| 1 | 2 |" header line read "| 1 | 5 |" on input the template wasn't
// made from: the row was dropped while gate 1 passed. The header line is
// now exact ({{ _start_ | _exact_ }}): it reads only its own text, and such
// a row is left unmatched (loud). Every sample is invented.
const SEEN_820 = {
    pair: ['+------+------+', '| 1    | 2    |', '+------+------+', '| up   | dn   |', '| dn   | up   |', '+------+------+'],
    triple: ['+------+------+------+', '| 1    | 2    | 3    |', '+------+------+------+', '| up   | up   | down |', '| down | up   | up   |', '+------+------+------+'],
    slot: ['+------+------+------+', '| Slot | 1    | 2    |', '+------+------+------+', '| fan  | up   | down |', '| psu  | up   | up   |', '+------+------+------+'],
};
const UNSEEN_820 = {
    '"| 1 | 5 |" under "| 1 | 2 |"': ['pair', ['+------+------+', '| 1    | 2    |', '+------+------+', '| up   | dn   |', '| 1    | 5    |', '+------+------+']],
    'a lone row "| 1 | 5 | 6 |" under "| 1 | 2 | 3 |"': ['triple', ['+------+------+------+', '| 1    | 2    | 3    |', '+------+------+------+', '| 1    | 5    | 6    |', '+------+------+------+']],
    '"| 1 | 3 | 2 |" under "| 1 | 2 | 3 |"': ['triple', ['+------+------+------+', '| 1    | 2    | 3    |', '+------+------+------+', '| up   | up   | down |', '| 1    | 3    | 2    |', '+------+------+------+']],
    '"| Slot | 6 | 7 |" under "| Slot | 1 | 2 |"': ['slot', ['+------+------+------+', '| Slot | 1    | 2    |', '+------+------+------+', '| fan  | up   | down |', '| Slot | 6    | 7    |', '+------+------+------+']],
    // (A row of other numbers: base failed it as a double match; with
    // the header line exact, the number column, which reads no number,
    // keeps it loud.)
    '"| 4 | 5 |" under "| 1 | 2 |"': ['pair', ['+------+------+', '| 1    | 2    |', '+------+------+', '| up   | dn   |', '| 4    | 5    |', '+------+------+']],
    'a header of other numbers, "| 4 | 5 |"': ['pair', ['+------+------+', '| 4    | 5    |', '+------+------+', '| up   | dn   |', '+------+------+']],
};

/** unseen820 is the template made from the seen table and the unseen sample. */
const unseen820 = name => {
    const [seen, lines] = UNSEEN_820[name];
    return { tpl: gc.heuristicTemplate([sample('seen', SEEN_820[seen])]), text: lines.join('\n') + '\n' };
};

for (const name of Object.keys(UNSEEN_820)) {
    test(`unseen input with ${name} is loud, never dropped while gate 1 passes (#820)`, withEngine(async (t, bridge) => {
        const { tpl, text } = unseen820(name);
        const r = await check(bridge, [{ name: 'unseen', text }], tpl);
        assert.equal(r.gate1.passed, false, JSON.stringify(r.samples[0].output) + '\n' + tpl);
    }));
}

test('the void line of a numbered header reads only its own text (#820)', withEngine(async (t, bridge) => {
    for (const seen of Object.keys(SEEN_820)) {
        const tpl = gc.heuristicTemplate([sample('seen', SEEN_820[seen])]);
        const head = SEEN_820[seen][1].replace(/ +/g, ' ');
        assert.ok(tpl.split('\n').includes(`${head} {{ _start_ | _exact_ }}`), tpl);
        // The seen sample still passes with its rows read.
        const r = await check(bridge, [sample('seen', SEEN_820[seen])], tpl);
        assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    }
}));

test('Python TTP 0.10.1 reads the exact numbered header line as gottp does (#820)', withEngine(async (t, bridge) => {
    const py = process.env.GOTTP_PYTHON;
    if (!py || !fs.existsSync(py)) {
        t.skip('GOTTP_PYTHON is not set to a Python with ttp');
        return;
    }
    const script = 'import sys,json\nfrom ttp import ttp\nd=json.load(sys.stdin)\np=ttp(data=d["text"],template=d["tpl"])\np.parse()\nprint(json.dumps(p.result()[0]))';
    const cases = [
        ...Object.keys(UNSEEN_820).map(unseen820),
        ...Object.values(SEEN_820).map(lines => ({ tpl: gc.heuristicTemplate([sample('seen', lines)]), text: lines.join('\n') + '\n' })),
    ];
    for (const { tpl, text } of cases) {
        const r = await check(bridge, [{ name: 's', text }], tpl);
        const want = r.samples[0].output;
        const got = JSON.parse(execFileSync(py, ['-I', '-c', script], { input: JSON.stringify({ tpl, text }) }).toString());
        assert.deepEqual(got, want, `${tpl}\n${text}`);
    }
}));
