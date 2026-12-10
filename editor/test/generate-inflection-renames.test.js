// Tests for the Generate heuristic (#786): a header cell renamed by place
// across samples only to a known short form of it ("Proto", "Addr",
// "Intf", "State" for "Status") or its consonants ("Dplx", "Pkts"). Two
// words that only share a stem ("State" and "Stats", "Policy" and
// "Police"), two forms of one word ("Prefix" and "Prefixes", "Drop" and
// "Dropped") and a cut-short word on no list ("Stat" and "Static", "Int"
// and "Internal", "Prefix" and "Prefixlen") are two columns: gate 1 fails
// rather than pass with one column's values under the other's name.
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

// ------------------------------------------ #786: values in one kind

// (Each pair's values are of one kind, so only the names can keep the
// columns apart.)
const SPLIT = [
    ['State', 'Stats', ['active', 'idle'], ['enabled', 'disabled']],
    ['Policy', 'Police', ['gold', 'silver'], ['drop', 'pass']],
    ['Prefix  ', 'Prefixes', ['24', '30'], ['120', '8']],
    ['Connect  ', 'Connected', ['yes', 'no'], ['no', 'yes']],
    ['Rt  ', 'Root', ['100', '200'], ['1', '2']],
    // (Review of #790: a last letter doubled before the ending, a
    // cut-short word on no list, a word with another word after it.)
    ['Drop   ', 'Dropped', ['900', '12'], ['3', '40']],
    ['Rx Drop   ', 'Rx Dropped', ['900', '12'], ['3', '40']],
    ['Permit   ', 'Permitted', ['yes', 'no'], ['no', 'yes']],
    ['Run    ', 'Running', ['yes', 'no'], ['no', 'yes']],
    ['Stat  ', 'Static', ['yes', 'no'], ['no', 'yes']],
    ['Mem    ', 'Members', ['4', '8'], ['12', '2']],
    ['Int     ', 'Internal', ['yes', 'no'], ['no', 'yes']],
    ['Prefix   ', 'Prefixlen', ['24', '30'], ['120', '8']],
    ['Hold    ', 'Holddown', ['180', '90'], ['30', '15']],
    // (Final review of #790: a short form of two readings is no short
    // form: "Stat" may be "Static", "Int" "Interval" or "Internal".)
    ['Stat  ', 'Status', ['yes', 'no'], ['up', 'down']],
    ['Int      ', 'Interface', ['10', '30'], ['3', '7']],
];

test('no near-synonyms: a shared stem, two forms of one word, a cut-short word on no list, a two-letter consonant form (#786)', () => {
    for (const [a, b] of [
        ...SPLIT.map(x => [x[0].trim(), x[1].trim()]),
        ['Count', 'Counter'], ['Pass', 'Passed'], ['Match', 'Matches'], ['Route', 'Routing'], ['Neighbor State', 'Neighbor Stats'],
        ['Rt', 'Rate'], ['Rt', 'Route'],
        ['Stop', 'Stopped'], ['Plan', 'Planned'], ['Ship', 'Shipping'], ['Conn', 'Connected'], ['Stat', 'Statistics'], ['Act', 'Active'],
        ['Over', 'Overrun'], ['Int', 'Interval'], ['Pref', 'Prefix'], ['Mod', 'Module'], ['Temp', 'Temperature'],
    ]) {
        assert.equal(nearSynonyms(a, b), false, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), false, `${b} / ${a}`);
    }
});

test('still near-synonyms: a known short form, a consonant form, a known rename, a lone "No", one family (#786 guard)', () => {
    for (const [a, b] of [
        ['Proto', 'Protocol'], ['Dplx', 'Duplex'], ['Cnt', 'Count'], ['State', 'Status'], ['Pkts', 'Packets'], ['Rcvd', 'Received'],
        ['VLAN', 'VLAN No'], ['Main IP', 'Primary IP'], ['Addr', 'Address'], ['Port State', 'Port Status'],
        ['Intf', 'Interface'], ['Iface', 'Interface'], ['Descr', 'Description'], ['Prio', 'Priority'], ['Ver', 'Version'], ['Prot', 'Protocol'],
        ['Encap', 'Encapsulation'], ['Pwr', 'Power'], ['Msg', 'Message'], ['Avg', 'Average'], ['Dest', 'Destination'],
    ]) {
        assert.equal(nearSynonyms(a, b), true, `${a} / ${b}`);
        assert.equal(nearSynonyms(b, a), true, `${b} / ${a}`);
    }
});

for (const [ca, cb, va, vb] of SPLIT) {
    test(`a one-cell rename at the same widths by a shared stem, another form of the word or a cut-short word on no list never passes with wrong values: ${ca.trim()} against ${cb.trim()} (#786)`, withEngine(async (t, bridge) => {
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
    ['VLAN   ', 'VLAN No', ['10', '20'], ['30', '40']],
    ['Main IP   ', 'Primary IP', ['192.0.2.1', '192.0.2.2'], ['198.51.100.1', '198.51.100.2']],
]) {
    test(`a one-cell rename at the same widths to an abbreviation or known rename is still one column: ${ca.trim()} and ${cb.trim()} (#786 guard)`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, twoSamples(ca, cb, va, vb));
        assert.equal(r.gate1.passed, true, `${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 400)}`);
        const all = r.samples.flatMap(s => records(s.output, 'name'));
        assert.deepEqual(all.map(x => String(x[fieldOf(ca)])), [...va, ...vb], tpl);
    }));
}
