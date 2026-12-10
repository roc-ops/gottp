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

const COLS = ['rx_pkts', 'tx_pkts', 'drops', 'state'];

/**
 * wrongValues is each value of a parse put under one of the table's own
 * column names (rx_pkts, tx_pkts, drops, state) that the row doesn't hold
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

const rxOnly = (cols, align = 'l', vals = ['12', '40']) => table('rx', cols, [['eth0', { 'RX-PKTS': vals[0] }, 'up'], ['eth1', { 'RX-PKTS': vals[1] }, 'down']], align);
const txOnly = (cols, align = 'l', vals = ['7', '9']) => table('tx', cols, [['eth2', { 'TX-PKTS': vals[0] }, 'up'], ['eth3', { 'TX-PKTS': vals[1] }, 'down']], align);

test('two spaces apart: RX-only rows in one sample, TX-only in the other, fail gate 1 (#801)', withEngine(async (t, bridge) => {
    for (const align of ['l', 'r']) {
        const { r, fail } = await run(bridge, [rxOnly(TWO, align), txOnly(TWO, align)]);
        loud(r, fail);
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

test('one sample mixing RX-only and TX-only rows fails gate 1 (#801)', withEngine(async (t, bridge) => {
    const mixed = table('mixed', TWO, [
        ['eth0', { 'RX-PKTS': '12' }, 'up'],
        ['eth2', { 'TX-PKTS': '7' }, 'up'],
        ['eth1', { 'RX-PKTS': '40' }, 'down'],
        ['eth3', { 'TX-PKTS': '9' }, 'down'],
    ]);
    const { r, fail } = await run(bridge, [mixed]);
    loud(r, fail);
}));

test('three sparse columns, one filled per row, fail gate 1 (#801)', withEngine(async (t, bridge) => {
    const three = table('three', THREE, [
        ['eth0', { 'RX-PKTS': '12' }, 'up'],
        ['eth1', { 'TX-PKTS': '7' }, 'down'],
        ['eth2', { DROPS: '3' }, 'up'],
        ['eth3', { 'RX-PKTS': '40' }, 'up'],
        ['eth4', { 'TX-PKTS': '9' }, 'down'],
        ['eth5', { DROPS: '5' }, 'up'],
    ]);
    const { r, fail } = await run(bridge, [three]);
    loud(r, fail);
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

test('two sparse columns of different value kinds, read by one line with optional cells, still pass (#801 guard)', withEngine(async (t, bridge) => {
    const a = table('a', TWO, [['eth0', { 'RX-PKTS': '12' }, 'up'], ['eth1', { 'RX-PKTS': '40' }, 'down']]);
    const b = table('b', TWO, [['eth2', { 'TX-PKTS': 'auto' }, 'up'], ['eth3', { 'TX-PKTS': 'fixed' }, 'down']]);
    const { r, truth, fail } = await run(bridge, [a, b]);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(wrongValues(r, truth), [], fail);
}));
