// Tests for the Generate heuristic (#792, #793): across samples, a
// header cell that adds a word to another ("Prefix" and "Prefix Len",
// "Mask" and "Mask-Len") is another column unless the two are
// near-synonyms; a consonant short form renames by place only when it is
// on a known list ("Dplx", "Pkts", "Cnt"; not "Mdl" for "Module", "Rts"
// for "Rates"); and a word of two readings is in no side-word family
// ("Pri", "Rem", "Cur", "Next"). Gate 1 fails rather than pass with one
// column's values under the other's name.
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
    // #792: a cell and the same word plus another.
    ['Prefix    ', 'Prefix Len', ['24', '30'], ['120', '8']],
    ['Prefix    ', 'Prefix-Len', ['24', '30'], ['120', '8']],
    ['Prefix    ', 'Prefix_Len', ['24', '30'], ['120', '8']],
    ['Prefix      ', 'Prefix-Count', ['24', '30'], ['120', '8']],
    ['Mask    ', 'Mask-Len', ['24', '30'], ['120', '8']],
    ['Mtu    ', 'Mtu-Len', ['1500', '9000'], ['120', '8']],
    ['Size    ', 'Size-Len', ['64', '128'], ['120', '8']],
    // #793: a consonant form on no list.
    ['Mdl     ', 'Module', ['C9300-48P', 'C9300-24T'], ['C9300-NM-8X', 'C9300-NM-2Q']],
    ['Rts    ', 'Rates', ['12', '40'], ['7', '9']],
    ['Dly    ', 'Daily', ['10', '20'], ['3', '5']],
    ['Rtrs     ', 'Retries', ['2', '4'], ['7', '9']],
    ['Cntr    ', 'Center', ['12', '40'], ['7', '9']],
    ['Lns    ', 'Lanes', ['4', '8'], ['1', '2']],
    ['Port    ', 'Parity', ['1', '2'], ['3', '4']],
    // #793: a side word of two readings.
    ['Pri      ', 'Main', ['100', '110'], ['1', '2']],
    ['Rem        ', 'Upstream', ['12', '40'], ['7', '9']],
    ['Cur       ', 'Current', ['12', '40'], ['7', '9']],
    ['Next    ', 'New', ['12', '40'], ['7', '9']],
];

test('no near-synonyms: a cell and the same word plus another, a consonant form on no list, a side word of two readings (#792, #793)', () => {
    for (const [a, b] of [
        ...SPLIT.map(x => [x[0].trim(), x[1].trim()]),
        ['Mdl', 'Model'], ['Rts', 'Routes'], ['Rtr', 'Router'], ['Rtr', 'Retry'], ['Vrf', 'Verify'], ['Dupl', 'Deploy'], ['Cert', 'Create'],
        ['Pri', 'Primary'], ['Pri', 'Priority'], ['Rem', 'Remote'], ['Next', 'Next Hop'],
    ]) {
        assert.equal(nearSynonyms(a, b), false, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), false, `${b} / ${a}`);
    }
});

test('still near-synonyms: a known consonant form and its plural, a known short form, a side family (#793 guard)', () => {
    for (const [a, b] of [
        ['Dplx', 'Duplex'], ['Pkts', 'Packets'], ['Pkt', 'Packet'], ['Rcvd', 'Received'], ['Cnt', 'Count'], ['Pwr', 'Power'], ['Msg', 'Message'],
        ['Msgs', 'Messages'], ['Tmr', 'Timer'], ['Grp', 'Group'], ['Grps', 'Groups'], ['Tbl', 'Table'], ['Hlo', 'Hello'], ['Srvc', 'Service'],
        ['Proto', 'Protocol'], ['State', 'Status'], ['Addr', 'Address'], ['VLAN', 'VLAN No'], ['Main IP', 'Primary IP'],
        ['Intf', 'Interface'], ['Desc', 'Description'], ['Rx Pkts', 'Rx Packets'],
    ]) {
        assert.equal(nearSynonyms(a, b), true, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), true, `${b} / ${a}`);
    }
});

for (const [ca, cb, va, vb] of SPLIT) {
    test(`a one-cell rename at the same widths that adds a word, by a consonant form on no list or a side word of two readings never passes with wrong values: ${ca.trim()} against ${cb.trim()} (#792, #793)`, withEngine(async (t, bridge) => {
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
    ['Proto   ', 'Protocol', ['tcp', 'udp'], ['udp', 'tcp']],
    ['Dplx  ', 'Duplex', ['full', 'half'], ['half', 'full']],
    ['Cnt  ', 'Count', ['12', '40'], ['7', '9']],
    ['State ', 'Status', ['open', 'shut'], ['shut', 'open']],
    ['Pkts   ', 'Packets', ['1200', '3400'], ['5600', '7800']],
    ['Rcvd    ', 'Received', ['1200', '3400'], ['5600', '7800']],
    ['Addr    ', 'Address', ['192.0.2.1', '192.0.2.2'], ['198.51.100.1', '198.51.100.2']],
    ['VLAN   ', 'VLAN No', ['10', '20'], ['30', '40']],
    ['Main IP   ', 'Primary IP', ['192.0.2.1', '192.0.2.2'], ['198.51.100.1', '198.51.100.2']],
    ['Intf      ', 'Interface', ['Gi0/1', 'Gi0/2'], ['Gi1/1', 'Gi1/2']],
    ['Desc        ', 'Description', ['uplink', 'core'], ['spare', 'edge']],
    ['Tmr    ', 'Timer', ['30', '60'], ['90', '120']],
    ['Msg      ', 'Message', ['hello', 'bye'], ['ping', 'pong']],
]) {
    test(`a one-cell rename at the same widths to a known short form or rename is still one column: ${ca.trim()} and ${cb.trim()} (#792, #793 guard)`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, twoSamples(ca, cb, va, vb));
        assert.equal(r.gate1.passed, true, `${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 400)}`);
        const all = r.samples.flatMap(s => records(s.output, 'name'));
        assert.deepEqual(all.map(x => String(x[fieldOf(ca)])), [...va, ...vb], tpl);
    }));
}

test('a header that adds only a unit still reads its rows with less said: "age" for "Age (min)" (#792 guard)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Address         Age (min)  Interface',
        '192.0.2.1       4          Vlan1',
        '192.0.2.2       12         Vlan2',
    ]), sample('b', [
        'Address         Age        Interface',
        '198.51.100.1    30         Vlan3',
        '198.51.100.2    45         Vlan4',
    ])];
    const { tpl, r } = await run(bridge, samples);
    assert.equal(r.gate1.passed, true, `${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 400)}`);
    const ages = r.samples.flatMap(s => records(s.output, 'address')).map(x => String(x.age === undefined ? x.age_min : x.age));
    assert.deepEqual(ages.sort(), ['12', '30', '4', '45'], tpl);
}));
