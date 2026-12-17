// Tests for the Generate heuristic (#801): two sparse columns of a header
// table, "RX-PKTS" filled in some rows and "TX-PKTS" in others, gave two
// lines of one shape that read each other's rows, and gate 1 passed with a
// value under the other column's name. A template line can't see where a
// column starts, so such rows are left in doubt: gate 1 fails loudly
// rather than pass with a wrong name. Value kinds never decide which
// column a value is under (#809: "-", "n/a" and "0" take any kind).
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: made-up names and numbers.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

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

// Header layouts: two spaces between names, and one space before the last
// two (STATE then joins TX-PKTS as one header cell).
const TWO = [['NAME', 0], ['RX-PKTS', 6], ['TX-PKTS', 15], ['STATE', 24]];
const ONE = [['NAME', 0], ['RX-PKTS', 9], ['TX-PKTS', 17], ['STATE', 25]];
const THREE = [['NAME', 0], ['RX-PKTS', 6], ['TX-PKTS', 15], ['DROPS', 24], ['STATE', 31]];

const header = cols => cols.reduce((s, [n, at]) => s.padEnd(at) + n, '');

/**
 * row is a table row: vals[k] under column k (null: empty), each value
 * left-aligned under its header word, or right-aligned to its end for the
 * middle columns when align is 'r'.
 */
function row(cols, vals, align = 'l') {
    let s = '';
    vals.forEach((v, k) => {
        if (v === null) return;
        const [n, at] = cols[k];
        const start = align === 'r' && k > 0 && k < cols.length - 1 ? at + n.length - v.length : at;
        s = s.padEnd(Math.max(start, s.length + (s.length ? 1 : 0))) + v;
    });
    return s;
}

const fieldOf = n => n.toLowerCase().replace(/\W+/g, '_');

/**
 * table is a sample of cols over rows ([name, {column: value}, state]),
 * and the truth of each row: its name, state and filled columns.
 */
function table(name, cols, rows, align = 'l') {
    const truth = [];
    const lines = [header(cols)];
    rows.forEach(([nm, filled, st]) => {
        const vals = cols.map(([n], k) => (k === 0 ? nm : k === cols.length - 1 ? st : filled[n] === undefined ? null : filled[n]));
        lines.push(row(cols, vals, align));
        const t = { name: nm, state: st };
        Object.entries(filled).forEach(([n, v]) => (t[fieldOf(n)] = v));
        truth.push(t);
    });
    return { sample: { name, text: lines.join('\n') + '\n' }, truth };
}

/** records is every object of an output with a name field. */
function records(out) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if ('name' in x) found.push(x);
            Object.values(x).forEach(v => typeof v === 'object' && walk(v));
        }
    };
    walk(out);
    return found;
}

const COLS = ['rx_pkts', 'tx_pkts', 'drops', 'mtu', 'state'];

/**
 * wrongValues is each value of a parse put under one of the table's own
 * column names (rx_pkts, tx_pkts, drops, mtu, state) that the row doesn't hold
 * there. (A joined name, "rx_pkts_tx_pkts", is vague, not wrong.)
 */
function wrongValues(r, truth) {
    const wrong = [];
    r.samples.forEach(s => records(s.output).forEach(o => {
        const t = truth.find(x => x.name === o.name);
        if (!t) {
            wrong.push({ unknown: o });
            return;
        }
        Object.entries(o).forEach(([k, v]) => {
            if (v === '' || v === null || !COLS.includes(k)) return;
            if (String(t[k]) !== String(v)) wrong.push({ name: o.name, field: k, got: v, want: t[k] });
        });
    }));
    return wrong;
}

async function run(bridge, tables) {
    const samples = tables.map(x => x.sample);
    const truth = tables.flatMap(x => x.truth);
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    const fail = `${samples.map(s => s.text).join('\n')}\n${tpl}\n${JSON.stringify(r.gate1.failures)}\n${r.samples.map(s => JSON.stringify(s.output)).join('\n')}`;
    return { tpl, r, truth, fail };
}

/** loud asserts gate 1 fails, and that it fails on position doubts. */
function loud(r, fail) {
    assert.equal(r.gate1.passed, false, `gate 1 must fail, not pass with a value under the other column's name\n${fail}`);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), fail);
}

/**
 * right asserts gate 1 passes and every row reads right: each of the
 * truth's rows is read, with each of its values under its own name and no
 * value under another (#838: Generate's column() check on the columns it
 * can't tell apart by word order).
 */
function right(r, truth, fail) {
    assert.equal(r.gate1.passed, true, `gate 1 must pass: column() reads every row by position\n${fail}`);
    assert.deepEqual(wrongValues(r, truth), [], fail);
    const got = r.samples.flatMap(s => records(s.output));
    truth.forEach(t => {
        const o = got.find(x => x.name === t.name);
        assert.ok(o, `row ${t.name} must be read\n${fail}`);
        Object.entries(t).forEach(([k, v]) => assert.equal(String(o[k]), String(v), `${t.name}.${k}\n${fail}`));
    });
}

const rxOnly = (cols, align = 'l', vals = ['12', '40']) => table('rx', cols, [['eth0', { 'RX-PKTS': vals[0] }, 'up'], ['eth1', { 'RX-PKTS': vals[1] }, 'down']], align);
const txOnly = (cols, align = 'l', vals = ['7', '9']) => table('tx', cols, [['eth2', { 'TX-PKTS': vals[0] }, 'up'], ['eth3', { 'TX-PKTS': vals[1] }, 'down']], align);

test('two spaces apart: RX-only rows in one sample, TX-only in the other, read right with column() (#801, #838)', withEngine(async (t, bridge) => {
    // (generate-core/43 failed gate 1 on position doubts here.)
    for (const align of ['l', 'r']) {
        const { tpl, r, truth, fail } = await run(bridge, [rxOnly(TWO, align), txOnly(TWO, align)]);
        right(r, truth, fail);
        assert.match(tpl, /column\("RX-PKTS"\)/, fail);
    }
}));

test('one space before STATE: a TX value is never read as rx_pkts (#801 comment)', withEngine(async (t, bridge) => {
    // (The header cell "RX-PKTS TX-PKTS STATE" names the columns of each
    // sample after the header words over its values: the TX sample's are
    // no rename of the RX sample's.)
    const { r, fail } = await run(bridge, [rxOnly(ONE), txOnly(ONE)]);
    loud(r, fail);
    // Right-aligned values sit under both RX-PKTS and TX-PKTS in neither
    // sample: one vague name, never a wrong one.
    const right = await run(bridge, [rxOnly(ONE, 'r'), txOnly(ONE, 'r')]);
    if (right.r.gate1.passed) assert.deepEqual(wrongValues(right.r, right.truth), [], right.fail);
}));

test('one sample mixing RX-only and TX-only rows reads right with column() (#801, #838)', withEngine(async (t, bridge) => {
    const mixed = table('mixed', TWO, [
        ['eth0', { 'RX-PKTS': '12' }, 'up'],
        ['eth2', { 'TX-PKTS': '7' }, 'up'],
        ['eth1', { 'RX-PKTS': '40' }, 'down'],
        ['eth3', { 'TX-PKTS': '9' }, 'down'],
    ]);
    const { r, truth, fail } = await run(bridge, [mixed]);
    right(r, truth, fail);
}));

test('three sparse columns, one filled per row, read right with column() (#801, #838)', withEngine(async (t, bridge) => {
    const three = table('three', THREE, [
        ['eth0', { 'RX-PKTS': '12' }, 'up'],
        ['eth1', { 'TX-PKTS': '7' }, 'down'],
        ['eth2', { DROPS: '3' }, 'up'],
        ['eth3', { 'RX-PKTS': '40' }, 'up'],
        ['eth4', { 'TX-PKTS': '9' }, 'down'],
        ['eth5', { DROPS: '5' }, 'up'],
    ]);
    const { r, truth, fail } = await run(bridge, [three]);
    right(r, truth, fail);
}));

test('rows with both columns filled beside RX-only and TX-only rows: no TX value passes as rx_pkts (#801)', withEngine(async (t, bridge) => {
    const some = table('some', TWO, [
        ['eth0', { 'RX-PKTS': '12', 'TX-PKTS': '5' }, 'up'],
        ['eth1', { 'RX-PKTS': '40' }, 'down'],
        ['eth2', { 'TX-PKTS': '7' }, 'up'],
        ['eth3', { 'RX-PKTS': '33', 'TX-PKTS': '8' }, 'down'],
    ]);
    const { r, truth, fail } = await run(bridge, [some]);
    if (r.gate1.passed) assert.deepEqual(wrongValues(r, truth), [], fail);
    else loud(r, fail);
}));

test('unseen widths, placeholders and alignments: gate 1 never passes with a value under the other column\'s name (#801)', withEngine(async (t, bridge) => {
    // 1 digit, wider than the header, and placeholders, in either sample.
    const VALS = [['7', '9'], ['1234567890', '987654321'], ['-', '-'], ['n/a', 'n/a'], ['0', '0'], ['-', '5']];
    for (const cols of [TWO, ONE]) {
        for (const align of ['l', 'r']) {
            for (const va of VALS) {
                for (const vb of VALS) {
                    const { r, truth, fail } = await run(bridge, [rxOnly(cols, align, va), txOnly(cols, align, vb)]);
                    if (r.gate1.passed) assert.deepEqual(wrongValues(r, truth), [], fail);
                }
            }
        }
    }
}));

// Look-alike guards: tables these rules leave as they were.

test('a dense table, every column filled, passes with each value under its own name (#801 guard)', withEngine(async (t, bridge) => {
    for (const cols of [TWO, ONE]) {
        const a = table('a', cols, [['eth0', { 'RX-PKTS': '12', 'TX-PKTS': '5' }, 'up'], ['eth1', { 'RX-PKTS': '40', 'TX-PKTS': '6' }, 'down']]);
        const b = table('b', cols, [['eth2', { 'RX-PKTS': '1', 'TX-PKTS': '7' }, 'up'], ['eth3', { 'RX-PKTS': '2', 'TX-PKTS': '9' }, 'down']]);
        const { r, truth, fail } = await run(bridge, [a, b]);
        assert.equal(r.gate1.passed, true, fail);
        assert.deepEqual(wrongValues(r, truth), [], fail);
        assert.equal(records(r.samples[1].output).find(x => x.name === 'eth3').tx_pkts, 9, fail);
    }
}));

test('one sparse column passes with each value under its own name (#801 guard)', withEngine(async (t, bridge) => {
    const a = table('a', TWO, [['eth0', { 'RX-PKTS': '12', 'TX-PKTS': '5' }, 'up'], ['eth1', { 'RX-PKTS': '40' }, 'down']]);
    const b = table('b', TWO, [['eth2', { 'RX-PKTS': '1', 'TX-PKTS': '7' }, 'up'], ['eth3', { 'RX-PKTS': '2' }, 'down']]);
    const { r, truth, fail } = await run(bridge, [a, b]);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(wrongValues(r, truth), [], fail);
}));

test('two sparse columns of different value kinds read right by position, never by kinds (#815, #838; a #801 guard before)', withEngine(async (t, bridge) => {
    // On generate-core/41 one line with both cells optional read these
    // rows right by their kinds alone, and an unseen "-" under RX-PKTS as
    // tx_pkts (#814's leftover, a case of #815 item 2); generate-core/43
    // failed gate 1 on position doubts.
    const a = table('a', TWO, [['eth0', { 'RX-PKTS': '12' }, 'up'], ['eth1', { 'RX-PKTS': '40' }, 'down']]);
    const b = table('b', TWO, [['eth2', { 'TX-PKTS': 'auto' }, 'up'], ['eth3', { 'TX-PKTS': 'fixed' }, 'down']]);
    const { tpl, r, truth, fail } = await run(bridge, [a, b]);
    right(r, truth, fail);
    const H = header(TWO);
    assert.deepEqual(await unseenRead(bridge, tpl, `${H}\n${row(TWO, ['eth7', '-', null, 'up'])}\n${row(TWO, ['eth8', null, 'auto', 'up'])}\n`, [{ name: 'eth7', rx_pkts: '-', state: 'up' }, { name: 'eth8', tx_pkts: 'auto', state: 'up' }]), [], fail);
}));

// Review of #814: the one-space fixes must leave dense tables alone, and
// a value wider than its header must not move a neighbour into STATE.

/** placed is a row of values at fixed columns ([text, start] pairs). */
const placed = cells => cells.reduce((s, [v, at]) => s.padEnd(Math.max(at, s.length + (s.length ? 1 : 0))) + v, '');

test('a dense one-space table reads as on base whatever its samples\' alignment (#814 review)', withEngine(async (t, bridge) => {
    const H = header(ONE);
    // The review's repro: left-aligned in one sample, right-aligned in the other.
    const starts = {
        l: v => [9, 17],
        r: v => [16 - v.length, 24 - v.length],
        // (Right-aligned one column past the header words.)
        p: v => [17 - v.length, 25 - v.length],
        c: v => [9 + Math.floor((7 - v.length) / 2), 17 + Math.floor((7 - v.length) / 2)],
    };
    for (const a0 of Object.keys(starts)) {
        for (const a1 of Object.keys(starts)) {
            for (const [v, n] of [['3', 1], ['3', 2], ['45', 1], ['45', 2], ['-', 1]]) {
                const rows = (names, al) => names.slice(0, n).map(([nm, st]) => {
                    const [rx, tx] = starts[al](v);
                    return placed([[nm, 0], [v, rx], [v, tx], [st, 25]]);
                });
                const s0 = { sample: { name: 's0', text: [H, ...rows([['a0', 'up'], ['a1', 'down']], a0)].join('\n') + '\n' }, truth: [] };
                const s1 = { sample: { name: 's1', text: [H, ...rows([['b0', 'up'], ['b1', 'down']], a1)].join('\n') + '\n' }, truth: [] };
                if (a0 === 'l' && a1 === 'p' && v === '3' && n === 1) {
                    // (The review's repro, as written.)
                    assert.equal(s0.sample.text, 'NAME     RX-PKTS TX-PKTS STATE\na0       3       3       up\n');
                    assert.equal(s1.sample.text, 'NAME     RX-PKTS TX-PKTS STATE\nb0              3       3 up\n');
                }
                ['a0', 'a1', 'b0', 'b1'].forEach(nm => [s0, s1][nm[0] === 'a' ? 0 : 1].truth.push({ name: nm, rx_pkts: v, tx_pkts: v, state: nm[1] === '0' ? 'up' : 'down' }));
                const { tpl, r, truth, fail } = await run(bridge, [s0, s1]);
                assert.equal(r.gate1.passed, true, fail);
                assert.deepEqual(wrongValues(r, truth), [], fail);
                // (One line of the first sample's names: a shifted sample
                // takes them, as on base. A vague "rx_pkts_tx_pkts" or
                // "col3" when the shifted sample comes first is base's too.)
                // (The lines after it, pinned with column(), read unseen
                // row shapes the samples don't show, #971.)
                assert.equal(tpl.split('\n').filter(l => l.startsWith('{{ name') && !l.includes('column(')).length, 1, `one data line, as on base\n${fail}`);
            }
        }
    }
}));

test('a value wider than its header never moves the next row\'s TX value into STATE (#814 review)', withEngine(async (t, bridge) => {
    const H = header(ONE);
    // "1234567890" runs across RX-PKTS and TX-PKTS, so they read as one
    // column; "33  8 down" then holds two values in it.
    const wide = table('wide', ONE, [], 'l');
    wide.sample.text = [H, placed([['b2', 0], ['1234567890', 9], ['up', 25]]), placed([['b3', 0], ['33', 14], ['8', 23], ['down', 25]])].join('\n') + '\n';
    wide.truth = [{ name: 'b2', state: 'up' }, { name: 'b3', rx_pkts: '33', tx_pkts: '8', state: 'down' }];
    const one = await run(bridge, [wide]);
    if (one.r.gate1.passed) assert.deepEqual(wrongValues(one.r, one.truth), [], one.fail);
    assert.equal(one.r.gate1.passed, false, one.fail);
    // With rows of both columns, RX-only and TX-only, in two samples.
    const a = table('a', ONE, [], 'l');
    a.sample.text = [H, placed([['b0', 0], ['12', 14], ['5', 23], ['up', 25]]), placed([['b1', 0], ['40', 9], ['down', 25]])].join('\n') + '\n';
    a.truth = [{ name: 'b0', rx_pkts: '12', tx_pkts: '5', state: 'up' }, { name: 'b1', rx_pkts: '40', state: 'down' }];
    const b = table('b', ONE, [], 'l');
    b.sample.text = [H, placed([['b2', 0], ['1234567890', 9], ['up', 25]]), placed([['b3', 0], ['33', 14], ['8', 23], ['down', 25]])].join('\n') + '\n';
    b.truth = [{ name: 'b2', tx_pkts: '1234567890', state: 'up' }, { name: 'b3', rx_pkts: '33', tx_pkts: '8', state: 'down' }];
    const two = await run(bridge, [a, b]);
    if (two.r.gate1.passed) assert.deepEqual(wrongValues(two.r, two.truth), [], two.fail);
    assert.equal(two.r.gate1.passed, false, two.fail);
}));

// #815: sparse columns that aren't adjacent ("RX-PKTS  MTU  TX-PKTS"),
// whose lines read each other's rows a column off, and optional cells
// that read an unseen row of a sparse partner column as the column they
// saw. Gate 1 must never pass with a value under another column's name.

const MID2 = [['NAME', 0], ['RX-PKTS', 6], ['MTU', 15], ['TX-PKTS', 21], ['STATE', 30]];
const MID1 = [['NAME', 0], ['RX-PKTS', 9], ['MTU', 17], ['TX-PKTS', 21], ['STATE', 29]];

/**
 * safe asserts gate 1 fails, or passes with every value under its own name
 * (a joined name, "mtu_tx_pkts", is vague, not wrong).
 */
function safe(r, truth, fail) {
    if (r.gate1.passed) assert.deepEqual(wrongValues(r, truth), [], fail);
}

test('non-adjacent sparse columns: RX-only and TX-only rows with MTU between read right with column() (#815 item 1, #838)', withEngine(async (t, bridge) => {
    // The issue's repro: s0 rows fill RX-PKTS and MTU, s1 rows MTU and TX-PKTS.
    for (const cols of [MID2, MID1]) {
        for (const align of ['l', 'r']) {
            const a = table('rx', cols, [['e0a', { 'RX-PKTS': '12', MTU: '1500' }, 'up'], ['e0b', { 'RX-PKTS': '40', MTU: '9000' }, 'down']], align);
            const b = table('tx', cols, [['e1a', { MTU: '1500', 'TX-PKTS': '7' }, 'up'], ['e1b', { MTU: '9000', 'TX-PKTS': '9' }, 'down']], align);
            const { r, truth, fail } = await run(bridge, [a, b]);
            // MID1 sets MTU and TX-PKTS one space apart: the heuristic reads
            // them as one column (mtu_tx_pkts), so there is no header to pin
            // and the rows stay in doubt, failing gate 1 (#838).
            if (cols === MID2) right(r, truth, fail);
            else loud(r, fail);
        }
    }
}));

test('non-adjacent sparse columns in one mixed sample read right with column() (#815 item 1, #838)', withEngine(async (t, bridge) => {
    for (const cols of [MID2, MID1]) {
        const mixed = table('mixed', cols, [
            ['e0a', { 'RX-PKTS': '12', MTU: '1500' }, 'up'],
            ['e1a', { MTU: '1500', 'TX-PKTS': '7' }, 'up'],
            ['e0b', { 'RX-PKTS': '40', MTU: '9000' }, 'down'],
            ['e1b', { MTU: '9000', 'TX-PKTS': '9' }, 'down'],
        ]);
        const { r, truth, fail } = await run(bridge, [mixed]);
        // (One space apart, "MTU TX-PKTS" is one header cell: its rows
        // read as one joined cell, "1500 7", a vague name.)
        if (cols === MID2) right(r, truth, fail);
        else safe(r, truth, fail);
    }
}));

test('non-adjacent sparse columns beside rows with both filled: no value passes under the other column (#815 item 1)', withEngine(async (t, bridge) => {
    for (const cols of [MID2, MID1]) {
        const some = table('some', cols, [
            ['e0a', { 'RX-PKTS': '12', MTU: '1500', 'TX-PKTS': '5' }, 'up'],
            ['e0b', { 'RX-PKTS': '40', MTU: '9000' }, 'down'],
            ['e1a', { MTU: '1500', 'TX-PKTS': '7' }, 'up'],
            ['e1b', { 'RX-PKTS': '33', MTU: '9000', 'TX-PKTS': '8' }, 'down'],
        ]);
        const { r, truth, fail } = await run(bridge, [some]);
        safe(r, truth, fail);
    }
}));

test('all but one of three columns filled in each row: no value passes under another column (#815 item 1)', withEngine(async (t, bridge) => {
    for (const cols of [MID2, MID1]) {
        const abo = table('abo', cols, [
            ['e0a', { MTU: '1500', 'TX-PKTS': '5' }, 'up'],
            ['e0b', { 'RX-PKTS': '40', 'TX-PKTS': '6' }, 'down'],
            ['e0c', { 'RX-PKTS': '33', MTU: '9000' }, 'up'],
            ['e0d', { MTU: '1400', 'TX-PKTS': '8' }, 'down'],
        ]);
        const { r, truth, fail } = await run(bridge, [abo]);
        safe(r, truth, fail);
    }
}));

test('non-adjacent sparse columns, unseen widths and alignments: never a value under the other column\'s name (#815 item 1)', withEngine(async (t, bridge) => {
    // (Values as wide as their header word at most: a wider one runs under
    // MTU and pushes the MTU value under TX-PKTS, where it then is.)
    const VALS = [['7', '9'], ['1234567', '987654'], ['-', '-'], ['0', '0'], ['-', '5']];
    for (const cols of [MID2, MID1]) {
        for (const align of ['l', 'r']) {
            for (const va of VALS) {
                for (const vb of VALS) {
                    const a = table('rx', cols, [['e0a', { 'RX-PKTS': va[0], MTU: '1500' }, 'up'], ['e0b', { 'RX-PKTS': va[1], MTU: '9000' }, 'down']], align);
                    const b = table('tx', cols, [['e1a', { MTU: '1500', 'TX-PKTS': vb[0] }, 'up'], ['e1b', { MTU: '9000', 'TX-PKTS': vb[1] }, 'down']], align);
                    const { r, truth, fail } = await run(bridge, [a, b]);
                    safe(r, truth, fail);
                }
            }
        }
    }
}));

/**
 * unseenRows parses rows of a sample the template never saw, each row
 * opening the sample and closing it (TTP keeps another line of two that
 * match a sample's first row), and returns the values read under a
 * column the row has nothing under.
 */
async function unseenWrong(bridge, tpl, cols, rows, align = 'l') {
    const wrong = [];
    for (const [nm, filled, st] of rows) {
        const filler = table('f', cols, [['zz0', { 'RX-PKTS': '1', 'TX-PKTS': '2' }, 'up']], align);
        const one = table('u', cols, [[nm, filled, st]], align);
        const H = header(cols);
        const line = one.sample.text.split('\n')[1];
        const fill = filler.sample.text.split('\n')[1];
        for (const text of [[H, line, fill], [H, fill, line]]) {
            const samples = [{ name: 'unseen', text: text.join('\n') + '\n' }];
            const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
            const truth = one.truth.concat([{ name: 'zz0', rx_pkts: '1', tx_pkts: '2', state: 'up' }]);
            const w = wrongValues(r, truth);
            if (w.length) wrong.push({ text: text.join('\n'), w });
        }
    }
    return wrong;
}

test('an optional cell never reads an unseen row of its sparse partner as the column it saw (#815 item 2)', withEngine(async (t, bridge) => {
    // Rows with both, RX-only and TX-only: RX-PKTS can be empty, so the
    // samples prove TX-PKTS has a sparse partner.
    const VALS = ['7', '42', '1234567890', '-'];
    for (const cols of [TWO, ONE]) {
        for (const v of VALS) {
            const s = table('s', cols, [
                ['eth0', { 'RX-PKTS': '12', 'TX-PKTS': '5' }, 'up'],
                ['eth1', { 'RX-PKTS': '40' }, 'down'],
                ['eth2', { 'RX-PKTS': '33', 'TX-PKTS': '8' }, 'up'],
                ['eth3', { 'TX-PKTS': v }, 'down'],
            ]);
            const { tpl, r, truth, fail } = await run(bridge, [s]);
            safe(r, truth, fail);
            if (!r.gate1.passed) continue;
            const wrong = await unseenWrong(bridge, tpl, cols, [['gx0', { 'TX-PKTS': '8' }, 'down'], ['gx1', { 'TX-PKTS': '-' }, 'up'], ['gx2', { 'TX-PKTS': v }, 'up']]);
            assert.deepEqual(wrong, [], fail);
        }
    }
}));

test('an optional cell beside a sparse partner seen in another sample stays loud or right (#815 item 2)', withEngine(async (t, bridge) => {
    const VALS = ['7', '1234567890', '-'];
    for (const cols of [TWO, ONE]) {
        for (const v of VALS) {
            const a = table('a', cols, [['eth0', { 'RX-PKTS': '12', 'TX-PKTS': '5' }, 'up'], ['eth1', { 'RX-PKTS': v }, 'down']]);
            const b = table('b', cols, [['eth2', { 'RX-PKTS': '33', 'TX-PKTS': '8' }, 'up'], ['eth3', { 'TX-PKTS': v }, 'down']]);
            const { tpl, r, truth, fail } = await run(bridge, [a, b]);
            safe(r, truth, fail);
            if (!r.gate1.passed) continue;
            const wrong = await unseenWrong(bridge, tpl, cols, [['gx0', { 'TX-PKTS': '8' }, 'down'], ['gx1', { 'TX-PKTS': '-' }, 'up']]);
            assert.deepEqual(wrong, [], fail);
        }
    }
}));

// Look-alike guards for #815: tables these rules leave as they were.

test('a dense table with a column between, every column filled, passes as on base (#815 guard)', withEngine(async (t, bridge) => {
    for (const cols of [MID2, MID1]) {
        const a = table('a', cols, [['e0a', { 'RX-PKTS': '12', MTU: '1500', 'TX-PKTS': '5' }, 'up'], ['e0b', { 'RX-PKTS': '40', MTU: '9000', 'TX-PKTS': '6' }, 'down']]);
        const b = table('b', cols, [['e1a', { 'RX-PKTS': '1', MTU: '1500', 'TX-PKTS': '7' }, 'up'], ['e1b', { 'RX-PKTS': '2', MTU: '9000', 'TX-PKTS': '9' }, 'down']]);
        const { r, truth, fail } = await run(bridge, [a, b]);
        assert.equal(r.gate1.passed, true, fail);
        assert.deepEqual(wrongValues(r, truth), [], fail);
    }
}));

test('one sparse column with a column between passes as on base (#815 guard)', withEngine(async (t, bridge) => {
    // (MID1, "MTU TX-PKTS" one space apart, is #846 item 2: one name,
    // mtu_tx_pkts, reads both columns ("1500 5"), and an unseen row with
    // RX-PKTS empty reads its MTU as rx_pkts. It fails gate 1 since
    // generate-core/46, below.)
    const cols = MID2;
    const a = table('a', cols, [['e0a', { 'RX-PKTS': '12', MTU: '1500', 'TX-PKTS': '5' }, 'up'], ['e0b', { 'RX-PKTS': '40', MTU: '9000' }, 'down']]);
    const b = table('b', cols, [['e1a', { 'RX-PKTS': '1', MTU: '1500', 'TX-PKTS': '7' }, 'up'], ['e1b', { 'RX-PKTS': '2', MTU: '9000' }, 'down']]);
    const { r, truth, fail } = await run(bridge, [a, b]);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(wrongValues(r, truth), [], fail);
}));

test('one sparse column one space from the column before it, read as one name with it, fails gate 1 (#846 item 2)', withEngine(async (t, bridge) => {
    const cols = MID1;
    const a = table('a', cols, [['e0a', { 'RX-PKTS': '12', MTU: '1500', 'TX-PKTS': '5' }, 'up'], ['e0b', { 'RX-PKTS': '40', MTU: '9000' }, 'down']]);
    const b = table('b', cols, [['e1a', { 'RX-PKTS': '1', MTU: '1500', 'TX-PKTS': '7' }, 'up'], ['e1b', { 'RX-PKTS': '2', MTU: '9000' }, 'down']]);
    const { r, fail } = await run(bridge, [a, b]);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), fail);
}));

test('a header word with nothing under it reads as on base (#815 guard)', withEngine(async (t, bridge) => {
    // MTU is never filled: its word joins a neighbour's name, a vague name, never a wrong one.
    for (const cols of [MID2, MID1]) {
        const a = table('a', cols, [['e0a', { 'RX-PKTS': '12', 'TX-PKTS': '5' }, 'up'], ['e0b', { 'RX-PKTS': '40', 'TX-PKTS': '6' }, 'down']]);
        const b = table('b', cols, [['e1a', { 'RX-PKTS': '1', 'TX-PKTS': '7' }, 'up'], ['e1b', { 'RX-PKTS': '2', 'TX-PKTS': '9' }, 'down']]);
        const { r, truth, fail } = await run(bridge, [a, b]);
        assert.equal(r.gate1.passed, true, fail);
        assert.deepEqual(wrongValues(r, truth), [], fail);
    }
}));

// Review of #815 (round 1): lines split by sparse partners are told apart
// by value kinds only, so an unseen row of another partner shape must
// never pass under the wrong name.

/** unseenRead parses an unseen sample with tpl and returns the values put under another column (wrongValues). */
async function unseenRead(bridge, tpl, text, truth) {
    const r = await gc.checkCandidate(bridge, { samples: [{ name: 'unseen', text }] }, tpl, { generator: 'heuristic' });
    return wrongValues(r, truth);
}

test('placeholders in non-adjacent partners: an unseen RX row is never read as mtu and tx_pkts (#815 review N1)', withEngine(async (t, bridge) => {
    const H = header(MID2);
    // (The review's input, as written.)
    const a = { sample: { name: 'a', text: [H, 'e3431       - 1500            up', 'e3432     n/a 9000            down'].join('\n') + '\n' }, truth: [{ name: 'e3431', rx_pkts: '-', mtu: '1500', state: 'up' }, { name: 'e3432', rx_pkts: 'n/a', mtu: '9000', state: 'down' }] };
    const b = { sample: { name: 'b', text: [H, 'e3433         1500         -  up', 'e3434         9000         -  down'].join('\n') + '\n' }, truth: [{ name: 'e3433', mtu: '1500', tx_pkts: '-', state: 'up' }, { name: 'e3434', mtu: '9000', tx_pkts: '-', state: 'down' }] };
    const { tpl, r, truth, fail } = await run(bridge, [a, b]);
    safe(r, truth, fail);
    if (!r.gate1.passed) return;
    assert.deepEqual(await unseenRead(bridge, tpl, `${H}\ne3437       7 1500            up\n`, [{ name: 'e3437', rx_pkts: '7', mtu: '1500', state: 'up' }]), [], fail);
}));

test('a partner shape no sample shows is never read under another partner\'s name (#815 review)', withEngine(async (t, bridge) => {
    const H = header(MID2);
    const s = { sample: { name: 's', text: [H, 'e0a       0 1234567         down', 'e0b                      -  down'].join('\n') + '\n' }, truth: [{ name: 'e0a', rx_pkts: '0', mtu: '1234567', state: 'down' }, { name: 'e0b', tx_pkts: '-', state: 'down' }] };
    const { tpl, r, truth, fail } = await run(bridge, [s]);
    safe(r, truth, fail);
    if (!r.gate1.passed) return;
    assert.deepEqual(await unseenRead(bridge, tpl, `${H}\ne3a      42                 down\n`, [{ name: 'e3a', rx_pkts: '42', state: 'down' }]), [], fail);
}));

test('a partner in the last column, a filled column between: unseen rows read as on base (#815 review round 2, N3)', withEngine(async (t, bridge) => {
    const H = 'NAME  RX-PKTS  MTU   TX-PKTS';
    // (The review's inputs, as written.)
    const one = { sample: { name: 's1', text: [H, 'e0          - 1500         7', 'e1          - 9000', 'e2            9000         7', 'e3        n/a 1500        42'].join('\n') + '\n' }, truth: [
        { name: 'e0', rx_pkts: '-', mtu: '1500', tx_pkts: '7' }, { name: 'e1', rx_pkts: '-', mtu: '9000' }, { name: 'e2', mtu: '9000', tx_pkts: '7' }, { name: 'e3', rx_pkts: 'n/a', mtu: '1500', tx_pkts: '42' }] };
    const r1 = await run(bridge, [one]);
    safe(r1.r, r1.truth, r1.fail);
    if (r1.r.gate1.passed) {
        const truth = [{ name: 'e0', rx_pkts: '-', mtu: '1500', tx_pkts: '7' }, { name: 'e7', rx_pkts: '123456789012', mtu: '9000' }];
        assert.deepEqual(await unseenRead(bridge, r1.tpl, `${H}\ne0          - 1500         7\ne7 123456789012 9000\n`, truth), [], r1.fail);
    }
    const two = { sample: { name: 's2', text: [H, 'e0          - 1500       n/a', 'e1          - 9000', 'e2            9000       n/a', 'e3          - 9000        42'].join('\n') + '\n' }, truth: [
        { name: 'e0', rx_pkts: '-', mtu: '1500', tx_pkts: 'n/a' }, { name: 'e1', rx_pkts: '-', mtu: '9000' }, { name: 'e2', mtu: '9000', tx_pkts: 'n/a' }, { name: 'e3', rx_pkts: '-', mtu: '9000', tx_pkts: '42' }] };
    const r2 = await run(bridge, [two]);
    safe(r2.r, r2.truth, r2.fail);
    if (r2.r.gate1.passed) assert.deepEqual(await unseenRead(bridge, r2.tpl, `${H}\ne8    7        9000\n`, [{ name: 'e8', rx_pkts: '7', mtu: '9000' }]), [], r2.fail);
}));
