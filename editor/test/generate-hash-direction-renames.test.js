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

// (A header's field name: "#" is "No", and a leading "#" is "Num", #804.)
const fieldOf = c => c.replace(/^\s*#/, ' num ').replace(/#/g, ' no ').trim().toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '');
const num = v => (/^\d+$/.test(v) ? Number(v) : v);

// (Each pair's values are numbers in both, so only the names can keep
// the columns apart.)
const SPLIT = [
    // 1: "X #" (or "X#") is "X No", another column than "X".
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
    ['Port #', 'Port No', ['12', '40'], ['7', '9']],
    ['Seq #', 'Seq Num', ['12', '40'], ['7', '9']],
    ['# Ent', 'Num Ent', ['1', '2'], ['3', '4']],
    ['Up Kbps', 'Up (kbps)', ['120', '400'], ['7000', '9000']],
    ['Proto', 'Protocol', ['6', '17'], ['1', '6']],
    ['Cnt', 'Count', ['120', '400'], ['7000', '9000']],
    ['Rx Pkts', 'Rx Packets', ['1200', '3400'], ['5600', '7800']],
    ['Len', 'Length', ['24', '30'], ['8', '16']],
    ['Rate', 'Rate (kbps)', ['120', '400'], ['7000', '9000']],
]) {
    test(`a one-cell rename to a near-synonym is still one column: ${ca} and ${cb} (#804 guard)`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, twoSamples(ca, cb, va, vb));
        assert.equal(r.gate1.passed, true, `${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 400)}`);
        const all = r.samples.flatMap(s => records(s.output, 'name'));
        assert.deepEqual(all.map(x => String(x[fieldOf(ca)])), [...va, ...vb], tpl);
    }));
}

test('a header of "#" words keeps the number in its field name: Port # reads as port_no (#804)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Name      Port #   Vlan',
        'edge-a    12       10',
        'edge-b    40       20',
    ])];
    const { tpl, r } = await run(bridge, samples);
    assert.equal(r.gate1.passed, true, tpl);
    assert.deepEqual(records(r.samples[0].output, 'name').map(x => [x.name, x.port_no, x.vlan]), [['edge-a', 12, 10], ['edge-b', 40, 20]], tpl);
}));

test('a leading "#" names a number with "num", not a negation: # Ent reads as num_ent, #Owned as num_owned (#804)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Name      # Ent   #Owned   Vlan',
        'edge-a    1       12       10',
        'edge-b    2       40       20',
    ])];
    const { tpl, r } = await run(bridge, samples);
    assert.equal(r.gate1.passed, true, tpl);
    assert.deepEqual(records(r.samples[0].output, 'name').map(x => [x.name, x.num_ent, x.num_owned, x.vlan]), [['edge-a', 1, 12, 10], ['edge-b', 2, 40, 20]], tpl);
}));
