// Tests for the Generate heuristic (#796), the rename leftovers of #795:
// a side-word family holds only words of one reading ("Upstream" is
// often a cable channel, "Loc" a location; "Prev" and "Old", "End" and
// "Last", "Hi" and "Upper", "To" and "Dst" are no one family); a count
// unit ("Bytes", "Packets") after a direction word ("Rx", "Tx") names
// another column; "X ID" is its own column ("Port" and "Port ID");
// "Len" is "Length"; and a header word with no data under it, written
// as one joined name ("POE-VOLTAGE POE-PRIORITY"), is a column of its own.
// Gate 1 fails rather than pass with one column's values under the
// other's name.
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: documentation IPs and made-up names.
//
// A missing field is acceptable; a wrong value is not. Where gate 1
// passes, every record must be part of one row of truth.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

const { nearSynonyms } = gc._internal;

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

const fieldOf = c => c.trim().toLowerCase().replace(/\W+/g, '_');
const num = v => (/^\d+$/.test(v) ? Number(v) : v);

// (Each pair's values are of one kind, so only the names can keep the
// columns apart.)
const SPLIT = [
    // 1: side words of two readings, and pairs that are no one family.
    ['Upstream  ', 'Peer', ['120', '121'], ['7', '9']],
    ['Loc     ', 'Local', ['12', '40'], ['7', '9']],
    ['Prev    ', 'Old', ['12', '40'], ['7', '9']],
    ['End     ', 'Last', ['12', '40'], ['7', '9']],
    ['Hi      ', 'Upper', ['12', '40'], ['7', '9']],
    ['To      ', 'Dst', ['12', '40'], ['7', '9']],
    // 2: a count unit after a direction word.
    ['Rx      ', 'Rx Bytes', ['120', '400'], ['7000', '9000']],
    ['Tx      ', 'Tx Bytes', ['120', '400'], ['7000', '9000']],
    ['In      ', 'In Bytes', ['120', '400'], ['7000', '9000']],
    ['Output   ', 'Output Packets', ['120', '400'], ['7000', '9000']],
    // 3: "X ID" is its own column.
    ['Port    ', 'Port ID', ['12', '40'], ['7', '9']],
    ['Local Port  ', 'Local Port Id', ['12', '40'], ['7', '9']],
    ['VLAN    ', 'VLAN-ID', ['10', '20'], ['30', '40']],
];

test('no near-synonyms: side words of two readings or of no one family, a count unit after a direction word, X and X ID (#796)', () => {
    for (const [a, b] of [
        ...SPLIT.map(x => [x[0].trim(), x[1].trim()]),
        ['Upstream', 'Remote'], ['Loc', 'Location'], ['Previous', 'Old'], ['End', 'Last'], ['Hi', 'Upper'], ['To', 'Destination'],
        ['Rx Port', 'Rx Port ID'], ['Area', 'Area ID'],
    ]) {
        assert.equal(nearSynonyms(a, b), false, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), false, `${b} / ${a}`);
    }
});

test('still near-synonyms: Len and Length, one-reading side families (#796 guard)', () => {
    for (const [a, b] of [
        ['Len', 'Length'], ['Prefix Len', 'Prefix Length'], ['Rmt Addr', 'Remote Address'], ['Prev Hop', 'Previous Hop'],
        ['Rx Pkts', 'Rx Packets'], ['Main IP', 'Primary IP'], ['Port #', 'Port No'], ['Vlan ID', 'VLAN No'], ['Vlan', 'Vlan No'],
    ]) {
        assert.equal(nearSynonyms(a, b), true, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), true, `${b} / ${a}`);
    }
});

for (const [ca, cb, va, vb] of SPLIT) {
    test(`a one-cell rename at the same widths never passes with wrong values: ${ca.trim()} against ${cb.trim()} (#796)`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, twoSamples(ca, cb, va, vb));
        if (!r.gate1.passed) return;
        // (Gate 1 may pass only with each sample's values under its own
        // header's name.)
        [[ca, va], [cb, vb]].forEach(([c, vs], i) => {
            const got = records(r.samples[i].output, 'name').map(x => [x.name, x.link, x[fieldOf(c)]]);
            const want = vs.map((v, k) => [`edge-${i ? 'cd'[k] : 'ab'[k]}`, 'up', num(v)]);
            assert.deepEqual(got.map(x => x.map(String)), want.map(x => x.map(String)), `sample ${i}\n${tpl}\n${JSON.stringify(r.samples[i].output)}`);
        });
    }));
}

for (const [ca, cb, va, vb] of [
    ['Prefix Len   ', 'Prefix Length', ['24', '30'], ['8', '16']],
    ['Len     ', 'Length', ['24', '30'], ['8', '16']],
    ['Rmt     ', 'Remote', ['12', '40'], ['7', '9']],
    ['Rx Pkts     ', 'Rx Packets', ['1200', '3400'], ['5600', '7800']],
]) {
    test(`a one-cell rename at the same widths to a known short form is still one column: ${ca.trim()} and ${cb.trim()} (#796 guard)`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, twoSamples(ca, cb, va, vb));
        assert.equal(r.gate1.passed, true, `${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 400)}`);
        const all = r.samples.flatMap(s => records(s.output, 'name'));
        assert.deepEqual(all.map(x => String(x[fieldOf(ca)])), [...va, ...vb], tpl);
    }));
}

// 5: a header word with no data under it.

test('a joined header name with no data under it, one space before the next, is a column of its own: poe print reads right (#796)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        ' # NAME                                    POE-OUT   POE-PRIORITY POWER-CYCLE-PING-ENABLED',
        ' 0 lab-p2                                  auto-on             10 no',
        ' 1 lab-p3                                  auto-on             12 no',
        ' 2 lab-p4                                  auto-on             11 yes',
    ]), sample('b', [
        ' # NAME                              POE-OUT   POE-VOLTAGE POE-PRIORITY POWER-CYCLE-PING-ENABLED',
        ' 0 lab-p7                            auto-on                         13 no',
        ' 1 lab-p8                            auto-on                         14 yes',
    ])];
    const { tpl, r } = await run(bridge, samples);
    assert.equal(r.gate1.passed, true, `${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 600)}`);
    const got = r.samples.map(s => records(s.output, 'name').map(x => [x.name, x.poe_out, x.poe_priority, x.power_cycle_ping_enabled].map(String)));
    assert.deepEqual(got, [
        [['lab-p2', 'auto-on', '10', 'no'], ['lab-p3', 'auto-on', '12', 'no'], ['lab-p4', 'auto-on', '11', 'yes']],
        [['lab-p7', 'auto-on', '13', 'no'], ['lab-p8', 'auto-on', '14', 'yes']],
    ], tpl);
}));

// (A plain word with no data under it stays in its cell: "Native Vlan"
// over right-aligned numbers is one column, never "vlan".)
for (const [label, rowsB] of [
    ['right-aligned', ['Gi0/1              110  edge-c', 'Gi0/2              120  edge-d']],
    ['left-aligned', ['Gi0/1     110         edge-c', 'Gi0/2     120         edge-d']],
    ['under Vlan', ['Gi0/1            110    edge-c', 'Gi0/2            120    edge-d']],
]) {
    test(`a plain header word with no data under it is no column of its own: vlan never reads a Native Vlan row, ${label} (#796 guard)`, withEngine(async (t, bridge) => {
        const samples = [sample('a', [
            'Port      Vlan         Name',
            'Gi0/1     10           edge-a',
            'Gi0/2     20           edge-b',
        ]), sample('b', ['Port      Native Vlan  Name', ...rowsB])];
        const { tpl, r } = await run(bridge, samples);
        if (!r.gate1.passed) return;
        const vlans = r.samples[1].output ? records(r.samples[1].output, 'name').map(x => x.vlan).filter(v => v !== undefined) : [];
        assert.deepEqual(vlans, [], `vlan read a Native Vlan row\n${tpl}\n${JSON.stringify(r.samples[1].output)}`);
    }));
}
