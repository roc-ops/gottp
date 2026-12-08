// Tests for header tables that passed gate 1 with wrong values (#557 1c/P1
// and P2, #600 items 4 and 6): each case gives the right fields with the
// right values, or leaves the doubtful part out; never a value under
// another column's name. Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: documentation IPs and made-up names.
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

/** run generates a template from train and parses check with it. */
async function run(bridge, train, check = train) {
    const tpl = gc.heuristicTemplate(train);
    const r = await gc.checkCandidate(bridge, { samples: check }, tpl, { generator: 'heuristic' });
    const out = name => (r.samples.find(s => s.sample === name) || {}).output;
    return { tpl, r, out, why: `${JSON.stringify(r.gate1.failures)}\n${tpl}` };
}

/** records is every object holding only scalars in a parse's output, in order. */
function records(output) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if (Object.values(x).some(v => v === null || typeof v !== 'object')) found.push(x);
            Object.values(x).forEach(v => v && typeof v === 'object' && walk(v));
        }
    };
    walk(output);
    return found;
}

/** fieldOf is the name of the field holding value v in record rec. */
const fieldOf = (rec, v) => Object.keys(rec).find(k => String(rec[k]) === v);

// ------------------------------- a second header with no blank line (#557 1c/P1)

const TWO_A = sample('two_a', [
    'Port      State     Speed',
    'Gi0/1     up        1000',
    'Gi0/2     down      100',
    'Vlan      Ports',
    '10        Gi0/1',
    '20        Gi0/2',
]);
const TWO_B = sample('two_b', [
    'Port      State     Speed',
    'Gi0/3     up        1000',
    'Gi0/4     up        10',
    'Gi0/5     down      100',
    'Vlan      Ports',
    '30        Gi0/3',
    '40        Gi0/4',
]);

test('a second header right under a table\'s rows heads its own rows (#557 1c/P1)', withEngine(async (t, bridge) => {
    for (const train of [[TWO_A, TWO_B], [TWO_A]]) {
        const { r, out, why } = await run(bridge, train);
        assert.ok(r.gate1.passed, why);
        for (const s of train) {
            const recs = records(out(s.name));
            // The header is no record, and no VLAN row is read as a port.
            assert.ok(!recs.some(x => Object.values(x).includes('Vlan') || Object.values(x).includes('Ports')), `${s.name} header read as a row:\n${why}`);
            const vlans = recs.filter(x => !('speed' in x));
            assert.equal(vlans.length, s.text.trim().split('\n').filter(l => /^\d0\s/.test(l)).length, `${s.name}: VLAN rows\n${why}`);
            for (const x of vlans) {
                assert.ok(/^[1-4]0$/.test(String(x.vlan)) && /^Gi0\/\d$/.test(x.ports), `${s.name}: ${JSON.stringify(x)}\n${why}`);
                assert.ok(!('port' in x) && !('state' in x), `${s.name}: a VLAN row under the port table's names ${JSON.stringify(x)}\n${why}`);
            }
            // The port rows keep their names.
            const ports = recs.filter(x => 'speed' in x);
            assert.equal(ports.length, s.text.trim().split('\n').filter(l => /^Gi\S+\s+(?:up|down)/.test(l)).length, why);
            assert.ok(ports.every(x => /^Gi0\/\d$/.test(x.port) && /^(?:up|down)$/.test(x.state)), why);
        }
    }
}));

test('a digit-free row of the same kind stays a row, though its word count differs (#557 1c guard)', withEngine(async (t, bridge) => {
    // "Bob  Guest" has fewer words, and so has the row after it: the
    // first words are names like the rows above, so it heads no table.
    const s = sample('names', ['Name      Role      Site', 'alice     admin     hq1', 'erin      user      lab2', 'Bob       Guest', 'carol     owner']);
    const { r, out, why } = await run(bridge, [s]);
    assert.ok(r.gate1.passed, why);
    const recs = records(out('names'));
    assert.ok(recs.some(x => x.name === 'Bob'), why);
    assert.ok(recs.some(x => x.name === 'carol'), why);
}));

// --------------------------- a header-less word table's first row (#557 P2)

const WORDS_A = sample('words_a', ['alpha    enabled   trunk', 'beta     disabled  access', 'gamma    enabled   access']);
const WORDS_B = sample('words_b', ['delta    disabled  trunk', 'epsilon  enabled   access']);

test('the first row of a header-less word table is a row, not a header (#557 P2)', withEngine(async (t, bridge) => {
    for (const train of [[WORDS_A, WORDS_B], [WORDS_A]]) {
        const { tpl, r, out, why } = await run(bridge, train);
        assert.ok(r.gate1.passed, why);
        // No field is named after a value of the first row.
        for (const w of ['alpha', 'enabled', 'trunk', 'delta', 'disabled']) assert.ok(!new RegExp(`\\{\\{ ${w}\\b`).test(tpl), `${w} names a field:\n${tpl}`);
        for (const s of train) {
            const recs = records(out(s.name));
            const lines = s.text.trim().split('\n');
            assert.equal(recs.length, lines.length, `${s.name}: every line is a record\n${why}`);
            // Each column keeps one name in every record.
            const first = lines[0].split(/\s+/);
            const names = first.map(v => fieldOf(recs[0], v));
            assert.ok(names.every(Boolean), `${s.name}: ${JSON.stringify(recs[0])}`);
            recs.forEach((x, k) => lines[k].split(/\s+/).forEach((v, m) => assert.equal(String(x[names[m]]), v, `${s.name} row ${k}\n${why}`)));
        }
    }
}));

test('a header repeated among its rows, and a header over unlike values, stay headers (#557 P2 guard)', withEngine(async (t, bridge) => {
    const s = sample('rep', ['Port      Status    Mode', 'Uplink    Active    Trunk', 'Backup    Standby   Access', 'Port      Status    Mode', 'Spare     Active    Trunk']);
    const { r, out, why } = await run(bridge, [s]);
    assert.ok(r.gate1.passed, why);
    const got = JSON.stringify(out('rep'));
    assert.ok(!got.includes('"Port"') && !got.includes('"Status"'), `header read as a row:\n${why}\n${got}`);
    assert.equal(records(out('rep')).filter(x => Object.values(x).includes('Trunk')).length, 2, why);
}));

// ------------------- two tables whose headers share a first word (#600 item 6)

const IFS_A = sample('ifs_a', [
    'Interface  Status  Protocol',
    'Gi0/1      up      up',
    'Gi0/2      down    down',
    '',
    'Interface  Address       Mask',
    'Gi0/1      192.0.2.1     255.255.255.0',
    'Gi0/2      192.0.2.5     255.255.255.252',
]);
const IFS_B = sample('ifs_b', [
    'Interface  Status  Protocol',
    'Gi0/3      up      up',
    '',
    'Interface  Address       Mask',
    'Gi0/3      198.51.100.1  255.255.255.0',
]);

test('two tables whose headers share a first word and word count are two tables (#600 item 6)', withEngine(async (t, bridge) => {
    for (const train of [[IFS_A, IFS_B], [IFS_A]]) {
        const { r, out, why } = await run(bridge, train);
        assert.ok(r.gate1.passed, why);
        for (const s of train) {
            const recs = records(out(s.name));
            const addrs = recs.filter(x => Object.values(x).some(v => /^(?:192|198)\./.test(String(v))));
            assert.equal(addrs.length, s.text.split('\n').filter(l => /\d+\.\d+\.\d+\.\d+/.test(l)).length, why);
            // An address is never under the status table's names, nor a state under the address's.
            const namesOf = test => new Set(recs.flatMap(x => Object.keys(x).filter(k => test(String(x[k])))));
            const ipNames = namesOf(v => /^(?:192|198|255)\./.test(v));
            const stNames = namesOf(v => v === 'up' || v === 'down');
            assert.equal(ipNames.size, 2, why);
            assert.ok(![...ipNames].some(n => stNames.has(n)), `one name holds states and addresses:\n${why}`);
        }
    }
}));

test('a header with a renamed column in another sample stays one table (#600 item 6 guard)', withEngine(async (t, bridge) => {
    const b = sample('ifs_v2', [
        'Interface  State   Protocol',
        'Gi0/7      up      up',
        '',
        'Interface  Address       Mask',
        'Gi0/7      203.0.113.1   255.255.255.0',
    ]);
    const c = sample('ifs_v3', ['Interface  State   Protocol', 'Gi0/8      down    down']);
    const { r, tpl, why } = await run(bridge, [IFS_A, b, c]);
    assert.ok(r.gate1.passed, why);
    // "Interface State Protocol" joins "Interface Status Protocol": one
    // group of up/down rows, not two.
    assert.equal((tpl.match(/\{\{ protocol\b/g) || []).length, 1, tpl);
}));

// ------------------------------ a mark glued to a row's first value (#600 item 4)

const MARK_A = sample('mark_a', ['Port       Status     Vlan', '*Gi0/1     up         10', ' Gi0/2     down       20', ' Gi0/3     up         30']);
const MARK_B = sample('mark_b', ['Port       Status     Vlan', ' Gi0/4     up         10', '*Gi0/5     down       20']);

test('a mark glued before a row\'s first value is a flag of its own, not part of the value (#600 item 4)', withEngine(async (t, bridge) => {
    const unseen = sample('mark_u', ['Port       Status     Vlan', ' Gi0/6     up         10', ' Gi0/7     up         10', '*Gi0/8     down       20']);
    const { r, out, why } = await run(bridge, [MARK_A, MARK_B], [MARK_A, MARK_B, unseen]);
    assert.ok(r.gate1.passed, why);
    for (const s of [MARK_A, MARK_B, unseen]) {
        const recs = records(out(s.name));
        const lines = s.text.trim().split('\n').slice(1);
        assert.equal(recs.length, lines.length, `${s.name}\n${why}`);
        recs.forEach((x, k) => {
            const want = lines[k].trim().split(/\s+/)[0];
            assert.equal(x.port, want.replace(/^\*/, ''), `${s.name}: ${JSON.stringify(x)}\n${why}`);
            assert.equal(x.flag, want.startsWith('*') ? '*' : undefined, `${s.name}: ${JSON.stringify(x)}\n${why}`);
        });
    }
}));

test('a mark in every row of a column stays part of the value (#600 item 4 guard)', withEngine(async (t, bridge) => {
    const s = sample('hash', ['Queue      Drops      State', '#q1        10         up', '#q2        20         down', '#q3        0          up']);
    const { r, out, why } = await run(bridge, [s]);
    assert.ok(r.gate1.passed, why);
    const recs = records(out('hash'));
    assert.deepEqual(recs.map(x => x.queue), ['#q1', '#q2', '#q3'], why);
    assert.ok(recs.every(x => !('flag' in x)), why);
}));
