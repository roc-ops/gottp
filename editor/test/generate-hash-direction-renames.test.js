// Tests for the Generate heuristic (#804), rename leftovers of #800:
// "#" names a number in field names too ("Port #" is "port_no", as "Port
// No" is), so "Port #" and "Port" are two columns; and "Up" and "Down"
// are direction words for the unit rule, so "Up" and "Up Kbps" are two
// columns. Gate 1 fails rather than pass with one column's values under
// the other's name.
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: made-up names and numbers.
//
// A missing field is acceptable; a wrong value is not. Where gate 1
// passes, each sample's values must be under its own header's name.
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

const sample = (name, lines) => ({ name, text: lines.join('\n') + '\n' });

async function run(bridge, samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { tpl, r };
}

/** records is every object in a parse's output that has the key field. */
function records(out, key) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if (key in x && (x[key] === null || typeof x[key] !== 'object')) found.push(x);
            Object.values(x).forEach(v => typeof v === 'object' && walk(v));
        }
    };
    walk(out);
    return found;
}

/** twoSamples: "Name  Link  <col>" headers at the same widths, two rows each. */
function twoSamples(ca, cb, va, vb) {
    const w = Math.max(ca.length, cb.length) + 2;
    const row = (p, v) => `${p.padEnd(10)}${'up'.padEnd(8)}${v.padEnd(w)}`.trimEnd();
    return [
        sample('a', [`${'Name'.padEnd(10)}${'Link'.padEnd(8)}${ca.padEnd(w)}`.trimEnd(), row('edge-a', va[0]), row('edge-b', va[1])]),
        sample('b', [`${'Name'.padEnd(10)}${'Link'.padEnd(8)}${cb.padEnd(w)}`.trimEnd(), row('edge-c', vb[0]), row('edge-d', vb[1])]),
    ];
}

// (A header's field name: a "#" beside other words is "nr", #804.)
const fieldOf = c => c.replace(/#+/g, ' nr ').trim().toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '');
const num = v => (/^\d+$/.test(v) ? Number(v) : v);

// (Each pair's values are numbers in both, so only the names can keep
// the columns apart.)
const SPLIT = [
    // 1: "X #" (or "X#") names a number, another column than "X".
    ['Port #', 'Port', ['12', '40'], ['7', '9']],
    ['Port', 'Port #', ['12', '40'], ['7', '9']],
    ['Seq #', 'Seq', ['12', '40'], ['7', '9']],
    ['Seq', 'Seq #', ['12', '40'], ['7', '9']],
    ['Port#', 'Port', ['12', '40'], ['7', '9']],
    ['Slot #', 'Slot', ['1', '2'], ['3', '4']],
    ['Port #', 'Port ID', ['12', '40'], ['7', '9']],
    // A leading "#" ("number of") is another column too.
    ['# Ent', 'Ent', ['1', '2'], ['3', '4']],
    ['Ent', '# Ent', ['1', '2'], ['3', '4']],
    ['#Owned', 'Owned', ['12', '40'], ['7', '9']],
    // 2: a count or rate unit after "Up" or "Down" is another column.
    ['Up', 'Up Kbps', ['120', '400'], ['7000', '9000']],
    ['Up Kbps', 'Up', ['120', '400'], ['7000', '9000']],
    ['Down', 'Down (kbps)', ['120', '400'], ['7000', '9000']],
    ['Down (kbps)', 'Down', ['120', '400'], ['7000', '9000']],
    ['Up', 'Up Bytes', ['120', '400'], ['7000', '9000']],
    ['Down', 'Down Mbps', ['120', '400'], ['7000', '9000']],
];

for (const [ca, cb, va, vb] of SPLIT) {
    test(`a one-cell rename at the same widths never passes with wrong values: ${ca} against ${cb} (#804)`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, twoSamples(ca, cb, va, vb));
        if (!r.gate1.passed) return;
        [[ca, va], [cb, vb]].forEach(([c, vs], i) => {
            const got = records(r.samples[i].output, 'name').map(x => [x.name, x.link, x[fieldOf(c)]]);
            const want = vs.map((v, k) => [`edge-${i ? 'cd'[k] : 'ab'[k]}`, 'up', num(v)]);
            assert.deepEqual(got.map(x => x.map(String)), want.map(x => x.map(String)), `sample ${i}\n${tpl}\n${JSON.stringify(r.samples[i].output)}`);
        });
    }));
}

// Look-alikes that name one column keep one name and read right.
for (const [ca, cb, va, vb] of [
    ['Up Kbps', 'Up (kbps)', ['120', '400'], ['7000', '9000']],
    ['Proto', 'Protocol', ['6', '17'], ['1', '6']],
    ['Cnt', 'Count', ['120', '400'], ['7000', '9000']],
    ['Rx Pkts', 'Rx Packets', ['1200', '3400'], ['5600', '7800']],
    ['Len', 'Length', ['24', '30'], ['8', '16']],
    ['Rate', 'Rate (kbps)', ['120', '400'], ['7000', '9000']],
    ['Port #', 'Port#', ['12', '40'], ['7', '9']],
    // ("#" and "No" or "Num" are one column renamed at the same widths,
    // #800: the second sample's values under the first's name.)
    ['Port #', 'Port No', ['12', '40'], ['7', '9']],
    ['Port No', 'Port #', ['12', '40'], ['7', '9']],
    ['Seq #', 'Seq Num', ['12', '40'], ['7', '9']],
    ['# Ent', 'Num Ent', ['1', '2'], ['3', '4']],
]) {
    test(`a one-cell rename to a near-synonym is still one column: ${ca} and ${cb} (#804 guard)`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, twoSamples(ca, cb, va, vb));
        assert.equal(r.gate1.passed, true, `${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 400)}`);
        const all = r.samples.flatMap(s => records(s.output, 'name'));
        assert.deepEqual(all.map(x => String(x[fieldOf(ca)])), [...va, ...vb], tpl);
    }));
}

/**
 * table: a sample of a space-aligned table, or a "|" table, with a
 * "Name" column first; rows are [name, ...values], one per header cell.
 */
function table(id, cells, rows, pipe) {
    const all = [['Name', ...cells], ...rows];
    const w = all[0].map((_, k) => Math.max(...all.map(r => r[k].length)) + 3);
    if (!pipe) return { cells, rows, s: sample(id, all.map(r => r.map((x, k) => x.padEnd(w[k])).join('').trimEnd())) };
    // (A framed "|" table: a rule under the header makes it one.)
    const rule = `+${w.map(n => '-'.repeat(n - 1)).join('+')}+`;
    const line = r => `| ${r.map((x, k) => x.padEnd(w[k] - 3)).join(' | ')} |`;
    return { cells, rows, s: sample(id, [rule, line(all[0]), rule, ...rows.map(line), rule]) };
}

/** leaves is every [key, value] of a parse's output. */
function leaves(x, out = []) {
    if (Array.isArray(x)) x.forEach(y => leaves(y, out));
    else if (x && typeof x === 'object') Object.entries(x).forEach(([k, v]) => (v && typeof v === 'object' ? leaves(v, out) : out.push([k, v])));
    return out;
}

/**
 * rightOrLoud: gate 1 fails, or no value is under the name of a header
 * cell that does not hold it: every field named for one of the tables'
 * header cells holds that cell's value in its sample (a sample without
 * that cell has no such field).
 */
async function rightOrLoud(bridge, tables) {
    const samples = tables.map(x => x.s);
    const { tpl, r } = await run(bridge, samples);
    // (Each cell's name is its own, whatever its neighbours: no "_2".)
    tables.forEach(x => x.cells.forEach(c => assert.doesNotMatch(tpl, new RegExp(`\\{\\{ ${fieldOf(c)}_2 `), tpl)));
    if (!r.gate1.passed) return;
    const names = new Set(tables.flatMap(x => x.cells.map(fieldOf)));
    tables.forEach((x, i) => {
        const own = new Map();
        x.cells.forEach((c, k) => own.set(fieldOf(c), new Set(x.rows.map(row => String(num(row[k + 1]))))));
        leaves(r.samples[i].output).filter(([k]) => names.has(k)).forEach(([k, v]) => {
            assert.ok(own.has(k) && own.get(k).has(String(v)), `sample ${i}: ${k}=${v}\n${tpl}\n${JSON.stringify(r.samples[i].output)}`);
        });
    });
}

// review A: a "#" cell beside its "No" or "Num" look-alike in one header
// must keep the name it has alone, so no other sample's column passes
// under it.
for (const pipe of [false, true]) {
    const kind = pipe ? '| table' : 'space table';
    for (const [x, y] of [['Port #', 'Port No'], ['Port No', 'Port #'], ['# Ent', 'Num Ent'], ['Num Ent', '# Ent'], ['Seq #', 'Seq Num']]) {
        test(`a "#" cell beside its look-alike keeps its own name: [${x} ${y}] + [${y}], ${kind} (#804 review)`, withEngine(async (t, bridge) => {
            await rightOrLoud(bridge, [
                table('a', [x, y, 'Vlan'], [['edge-a', '12', '5', '10']], pipe),
                table('b', [y, 'Vlan'], [['edge-c', '7', '30']], pipe),
            ]);
            await rightOrLoud(bridge, [
                table('a', [x, y, 'Vlan'], [['edge-a', '12', '5', '10']], pipe),
                table('b', [x, 'Vlan'], [['edge-c', '7', '30']], pipe),
            ]);
        }));
    }
    test(`[Port # Port No] + [Port No] + [Port #] never passes with mixed columns, ${kind} (#804 review)`, withEngine(async (t, bridge) => {
        await rightOrLoud(bridge, [
            table('a', ['Port #', 'Port No', 'Vlan'], [['edge-a', '12', '5', '10']], pipe),
            table('b', ['Port No', 'Vlan'], [['edge-c', '7', '30']], pipe),
            table('c', ['Port #', 'Vlan'], [['edge-e', '8', '40']], pipe),
        ]);
    }));
}

test('a header of "#" words keeps the number in its field name: Port # reads as port_nr (#804)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Name      Port #   Vlan',
        'edge-a    12       10',
        'edge-b    40       20',
    ])];
    const { tpl, r } = await run(bridge, samples);
    assert.equal(r.gate1.passed, true, tpl);
    assert.deepEqual(records(r.samples[0].output, 'name').map(x => [x.name, x.port_nr, x.vlan]), [['edge-a', 12, 10], ['edge-b', 40, 20]], tpl);
}));

test('a leading "#" names a number too, not a negation: # Ent reads as nr_ent, #Owned as nr_owned (#804)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Name      # Ent   #Owned   Vlan',
        'edge-a    1       12       10',
        'edge-b    2       40       20',
    ])];
    const { tpl, r } = await run(bridge, samples);
    assert.equal(r.gate1.passed, true, tpl);
    assert.deepEqual(records(r.samples[0].output, 'name').map(x => [x.name, x.nr_ent, x.nr_owned, x.vlan]), [['edge-a', 1, 12, 10], ['edge-b', 2, 40, 20]], tpl);
}));

test('a "#" over no data names nothing: "Port # Vlan" over "12     10" keeps vlan, as on base (#804 review)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Name   Port # Vlan',
        'edge-a 12     10',
        'edge-b 40     20',
    ])];
    const { tpl, r } = await run(bridge, samples);
    assert.doesNotMatch(tpl, /nr_vlan|num_vlan|no_vlan/, tpl);
    if (r.gate1.passed) {
        assert.deepEqual(records(r.samples[0].output, 'name').map(x => [x.name, x.port, x.vlan]), [['edge-a', 12, 10], ['edge-b', 40, 20]], tpl);
    }
}));

test('Port ## and Port#No keep one number word (#804 review nit)', () => {
    const n = h => gc.heuristicTemplate([sample('a', [`Name      ${h.padEnd(10)}Vlan`, 'edge-a    12        10', 'edge-b    40        20'])]);
    assert.match(n('Port ##'), /\{\{ port_nr \|/);
    assert.match(n('Port#No'), /\{\{ port_nr_no \|/);
});
