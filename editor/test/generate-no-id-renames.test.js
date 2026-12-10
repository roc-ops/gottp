// Tests for the Generate heuristic (#775): header cells that share only
// "No" or "ID" ("Seq No" and "Ack No", "Area ID" and "Router ID") are two
// columns, never one renamed by place; "Prts" is no abbreviation of
// "Parts" (one letter short); and a framed "|" table's row group led by a
// row of capitalised words ("| Mgmt | Auto | Down |") stays rows.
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

/**
 * noSilentWrong: when gate 1 passes, each record of sample i is one row of
 * truths[i] (an empty value may stand for a missing one).
 */
function noSilentWrong(r, truths, key, tpl) {
    if (!r.gate1.passed) return;
    r.samples.forEach((s, i) => {
        records(s.output, key).forEach(rec => {
            const fits = truths[i].some(want => Object.entries(rec).every(([f, v]) => (want[f] === undefined && v === '') || String(v) === String(want[f])));
            assert.ok(fits, `gate 1 passes with a record part of no row (sample ${i}): ${JSON.stringify(rec)}\n${tpl}`);
        });
    });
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

// --------------------------------------------- #775: only No/ID shared

const SPLIT = [
    ['Seq No', 'Ack No', ['1001', '1002'], ['5001', '5002']],
    ['Area ID', 'Router ID', ['0', '1'], ['7', '9']],
    ['Vlan ID', 'Port ID', ['10', '20'], ['3', '4']],
    ['Slot No', 'Port No', ['1', '2'], ['14', '15']],
    ['VlanNo', 'PortNo', ['10', '20'], ['3', '4']],
    ['Prts ', 'Parts', ['6', '8'], ['31', '42']],
];

test('no near-synonyms: cells sharing only "No" or "ID", or one letter short of a word (#775)', () => {
    for (const [a, b] of [...SPLIT.map(x => [x[0].trim(), x[1].trim()]), ['RingNo', 'BridgeNo'], ['Seq #', 'Ack #'], ['Prt', 'Port']]) {
        assert.equal(nearSynonyms(a, b), false, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), false, `${b} / ${a}`);
    }
});

test('still near-synonyms: a lone "No" apart, an "ID" for a "No", one family, a real abbreviation (#775, #796 guard)', () => {
    for (const [a, b] of [
        ['Main IP', 'Primary IP'], ['VLAN', 'VLAN #'], ['Vlan', 'Vlan No'], ['Port #', 'Port No'], ['Vlan ID', 'VLAN No'],
        ['Proto', 'Protocol'], ['Dplx', 'Duplex'], ['State', 'Status'], ['Pkts', 'Packets'], ['Cnt', 'Count'], ['Rcvd', 'Received'],
    ]) {
        assert.equal(nearSynonyms(a, b), true, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), true, `${b} / ${a}`);
    }
});

for (const [ca, cb, va, vb] of SPLIT) {
    test(`a one-cell rename at the same widths sharing only No/ID, or one letter short, never passes with wrong values: ${ca.trim()} against ${cb.trim()} (#775)`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, twoSamples(ca, cb, va, vb));
        noSilentWrong(r, [
            va.map((v, i) => ({ name: `edge-${'ab'[i]}`, link: 'up', [fieldOf(ca)]: num(v) })),
            vb.map((v, i) => ({ name: `edge-${'cd'[i]}`, link: 'up', [fieldOf(cb)]: num(v) })),
        ], 'name', tpl);
    }));
}

for (const [ca, cb, va, vb] of [
    ['VLAN   ', 'VLAN No', ['10', '20'], ['30', '40']],
    ['Proto   ', 'Protocol', ['tcp', 'udp'], ['udp', 'tcp']],
    ['Dplx  ', 'Duplex', ['full', 'half'], ['half', 'full']],
    ['State ', 'Status', ['open', 'shut'], ['shut', 'open']],
    ['Main IP   ', 'Primary IP', ['192.0.2.1', '192.0.2.2'], ['198.51.100.1', '198.51.100.2']],
]) {
    test(`a one-cell rename at the same widths between near-synonyms is still one column: ${ca.trim()} and ${cb.trim()} (#775 guard)`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, twoSamples(ca, cb, va, vb));
        assert.equal(r.gate1.passed, true, `${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 400)}`);
        const all = r.samples.flatMap(s => records(s.output, 'name'));
        assert.deepEqual(all.map(x => String(x[fieldOf(ca)])), [...va, ...vb], tpl);
    }));
}

// ------------------------------- #775: a framed table's capitalised row

const F = '+-------+-------+--------+';
const FRAMED = [
    F,
    '| Port  | Speed | Status |',
    F,
    '| Gi0/1 | 1000  | up     |',
    '| Gi0/2 | 100   | up     |',
    F,
    '| Mgmt  | Auto  | Down   |',
    '| Gi0/3 | 10    | down   |',
    F,
];

test('a framed "|" table\'s row group led by a row of capitalised words stays rows of the framed header (#775)', withEngine(async (t, bridge) => {
    for (const samples of [
        [sample('a', FRAMED)],
        [sample('a', FRAMED), sample('b', [F, '| Port  | Speed | Status |', F, '| Gi0/5 | 1000  | up     |', '| Gi0/6 | 100   | down   |', F])],
    ]) {
        const { tpl, r } = await run(bridge, samples);
        assert.equal(r.gate1.passed, true, `${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 400)}`);
        assert.deepEqual(records(r.samples[0].output, 'port').map(x => [x.port, String(x.speed), x.status]), [
            ['Gi0/1', '1000', 'up'], ['Gi0/2', '100', 'up'], ['Mgmt', 'Auto', 'Down'], ['Gi0/3', '10', 'down'],
        ], tpl);
    }
}));

test('two unframed "|" tables split by a frame line still read each header over its own rows (#775 guard, #774 review)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        '| Port   | Speed | Status |',
        '| Gi0/1  | 1000  | up     |',
        '| Gi0/2  | 100   | down   |',
        '+--------+-------+--------+',
        '| Vlan   | Name  | Ports  |',
        '| 10     | users | Gi0/1  |',
        '| 20     | voice | Gi0/2  |',
    ])];
    const { tpl, r } = await run(bridge, samples);
    const out = r.samples[0].output;
    for (const rec of records(out, 'port')) assert.ok(/^Gi/.test(rec.port), `${tpl}\n${JSON.stringify(out)}`);
    if (r.gate1.passed) assert.deepEqual(records(out, 'vlan').map(x => String(x.vlan)), ['10', '20'], `${tpl}\n${JSON.stringify(out)}`);
}));

// (#783 review: a second table's unframed header after a frame line, under
// a framed first table of its cell count, is no row of the first: none of
// its cells is a value of its column there. Gate 1 may fail; it never
// passes with "Name" read as a port, or a vlan row's "10" as a speed.)
const G = '+--------+-------+--------+';
const SECOND = ['| Name   | Vlan  | Mode   |', '| eth1   | 10    | access |', '| eth2   | 20    | trunk  |', G];
const FIRST = ['| Port   | Speed | Status |', G, '| Gi0/1  | 1000  | up     |', '| Gi0/2  | 100   | down   |', G];
test('a second table\'s header after a frame under a framed first table never passes as the first table\'s row (#775, #783 review)', withEngine(async (t, bridge) => {
    for (const samples of [
        [sample('a', [G, ...FIRST, ...SECOND])],
        [sample('a', [...FIRST, ...SECOND])],
        [sample('a', [G, ...FIRST, ...SECOND]), sample('b', [G, '| Port   | Speed | Status |', G, '| Gi0/5  | 10    | up     |', G, '| Name   | Vlan  | Mode   |', '| eth5   | 30    | access |', G])],
    ]) {
        const { tpl, r } = await run(bridge, samples);
        if (!r.gate1.passed) continue;
        r.samples.forEach(s => {
            for (const rec of records(s.output, 'port')) assert.ok(/^Gi/.test(rec.port), `${tpl}\n${JSON.stringify(s.output)}`);
        });
    }
}));

test('no near-synonyms: a two-letter consonant skeleton names no word ("Rt" may be Root, Rate or Route, #783 review)', () => {
    for (const [a, b] of [['Rt', 'Root'], ['Rt', 'Rate'], ['Rt', 'Route']]) {
        assert.equal(nearSynonyms(a, b), false, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), false, `${b} / ${a}`);
    }
});
