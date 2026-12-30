// Tests for #991: a column with a sample value that has a leading zero
// (`0800`, `05`; a lone `0` is no leading zero) is captured as text, with
// no `to_int`, so its values keep their zeros. Owner decision 2026-12-19.
// The pattern stays `DIGIT` (or `-?\d+`), so the line matches the same
// sample lines as before; only the conversion goes. Every other column
// keeps its capture. An unseen leading-zero value in a column typed an
// integer from samples with none is a known limit (todo). Run from the
// repo root:
//   node --test editor/test/*.test.js
// The inputs are invented (documentation IPs, made-up names).
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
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

const lines = (...ls) => ls.join('\n') + '\n';
const named = texts => texts.map((text, i) => ({ name: `s${i + 1}`, text }));

/** run generates a template from samples and parses check (default: the samples) with it. */
async function run(bridge, samples, check = samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples: check }, tpl, { generator: 'heuristic' });
    const out = name => (r.samples.find(s => s.sample === name) || {}).output;
    return { tpl, r, out, why: `${JSON.stringify(r.gate1.failures)}\n${tpl}` };
}

/** values is every scalar in a parse output, as [key, value] pairs. */
function values(data) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') Object.entries(x).forEach(([k, v]) => (v && typeof v === 'object' ? walk(v) : found.push([k, v])));
    };
    walk(data);
    return found;
}

const TABLE = lines(
    'Type    Name       Count',
    '0800    ipv4       120',
    '0806    arp        14',
    '8100    vlan       7',
);

test('a table column with a leading-zero value is text and keeps its zeros (#991)', withEngine(async (t, bridge) => {
    const { r, out, tpl, why } = await run(bridge, named([TABLE]));
    assert.ok(r.gate1.passed, why);
    const v = values(out('s1'));
    for (const x of ['0800', '0806', '8100']) assert.ok(v.some(([, y]) => y === x), `${x} lost its text:\n${why}\n${JSON.stringify(out('s1'))}`);
    // The column keeps DIGIT (the same lines match), with no to_int.
    assert.match(tpl, /\{\{ type \| DIGIT \}\}/, why);
    // The column with no leading zero stays an integer.
    assert.match(tpl, /\{\{ count \| DIGIT \| to_int \}\}/, why);
    assert.ok(v.some(([k, y]) => k === 'count' && y === 120), why);
}));

test('a label value with a leading zero in one record is text in every record (#991)', withEngine(async (t, bridge) => {
    const s = lines(
        'Interface ge1',
        '  VLAN id ........ 0010',
        '  MTU ............ 1500',
        '',
        'Interface ge2',
        '  VLAN id ........ 20',
        '  MTU ............ 9000',
    );
    const { r, out, tpl, why } = await run(bridge, named([s]));
    assert.ok(r.gate1.passed, why);
    const v = values(out('s1'));
    assert.ok(v.some(([, y]) => y === '0010'), `0010 lost its zeros:\n${why}`);
    assert.ok(v.some(([, y]) => y === '20'), `20 is text like 0010:\n${why}`);
    assert.ok(v.some(([, y]) => y === 1500) && v.some(([, y]) => y === 9000), `MTU stays an integer:\n${why}`);
    assert.doesNotMatch(tpl, /0010/, why);
}));

test('a lone 0 is no leading zero: the column stays an integer (#991)', withEngine(async (t, bridge) => {
    const s = lines('Port    Errors', 'ge1     0', 'ge2     12', 'ge3     0');
    const { r, out, tpl, why } = await run(bridge, named([s]));
    assert.ok(r.gate1.passed, why);
    assert.match(tpl, /DIGIT \| to_int/, why);
    assert.ok(values(out('s1')).some(([, y]) => y === 0), why);
}));

test('a leading zero in another sample makes the column text in all (#991)', withEngine(async (t, bridge) => {
    const a = lines('Port    Slot', 'ge1     10', 'ge2     11');
    const b = lines('Port    Slot', 'ge3     07', 'ge4     12');
    const { r, out, why } = await run(bridge, named([a, b]));
    assert.ok(r.gate1.passed, why);
    assert.ok(values(out('s1')).some(([, y]) => y === '10'), why);
    assert.ok(values(out('s2')).some(([, y]) => y === '07'), why);
}));

test('a template with no leading-zero value is unchanged (#991)', withEngine(async (t, bridge) => {
    const s = lines('Type    Name       Count', '800     ipv4       120', '806     arp        14');
    const { r, tpl, why } = await run(bridge, named([s]));
    assert.ok(r.gate1.passed, why);
    assert.doesNotMatch(tpl, /DIGIT \}\}/, why);
    assert.match(tpl, /\{\{ type \| DIGIT \| to_int \}\}/, why);
}));

test('an unseen leading-zero value in a column typed an integer keeps its zeros (#991, known limit)', { todo: 'the samples show no leading zero, so the column is an integer and an unseen 0800 reads as 800 (#991)' }, withEngine(async (t, bridge) => {
    const train = named([lines('Type    Name       Count', '800     ipv4       120', '806     arp        14')]);
    const check = [{ name: 'u', text: lines('Type    Name       Count', '0800    ipv4       120') }];
    const { out, why } = await run(bridge, train, check);
    assert.ok(values(out('u')).some(([, y]) => y === '0800'), `${why}\n${JSON.stringify(out('u'))}`);
}));

test('a leading zero among many template lines that differ after their first word is kept (#991 review)', () => {
    // 2000 rows, each its own template line ("Counter qaaa :…", "Counter
    // qaab :…"): every row is tried only on its own line, not on all of
    // them (keepZeros' index), and the one 05 is found.
    const name = i => 'q' + String.fromCharCode(97 + ((i / 676) | 0) % 26, 97 + ((i / 26) | 0) % 26, 97 + (i % 26));
    const rows = [];
    for (let i = 0; i < 2000; i++) {
        const c = [];
        for (let j = 0; j < 20; j++) c.push(`${i === 1000 && j === 5 ? '05' : j} pk`);
        rows.push(`Counter ${name(i)}     :${c.join(', ')}`);
    }
    const tpl = gc.heuristicTemplate([{ name: 's', text: rows.join('\n') + '\n' }]);
    const at = tpl.split('\n').find(l => l.startsWith(`Counter ${name(1000)} :`));
    assert.ok(at, tpl.slice(0, 400));
    assert.match(at, /\{\{ counter_qbmm_pk_6 \| DIGIT \}\}/, at);
    assert.match(at, /\{\{ counter_qbmm_pk_5 \| DIGIT \| to_int \}\}/, at);
    assert.equal((tpl.match(/DIGIT \}\}/g) || []).length, 1);
});
