// Known limits from the v0.5.6 re-measure of #557, #560, #590, #593, #597,
// #600, #601 and #770 (generate-core/61). Each todo test is a shape that
// still reads silently wrong, where positions and spacing alone can't tell
// the wrong reading from a right one; each is paired with its valid twin,
// a shape that only differs in what the text says (or in a second sample
// or a rule line), which the template must keep reading the same way. The
// twins are guard tests: a rule that fixed the todo by cell text would
// break them. Run from the repo root:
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

/** run generates a template from samples and parses them with it. */
async function run(bridge, samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    const out = name => (r.samples.find(s => s.sample === name) || {}).output;
    return { tpl, r, out, why: `${JSON.stringify(r.gate1.failures)}\n${tpl}` };
}

/** records is every object holding only scalars in a parse's output, in order. */
function records(data) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if (Object.values(x).every(v => v === null || typeof v !== 'object')) found.push(x);
            else Object.values(x).forEach(walk);
        }
    };
    walk(data);
    return found;
}

const has = (recs, v) => recs.some(x => Object.values(x).some(y => String(y) === v));

// --------- a second header right under a table's rows, one sample (#557 1c)

// "Vlan  Ports" sits under "Port  State" with its words in the same
// columns, and so do the rows after it. With a second sample (the header
// recurring over other rows) or a rule line under it, the header heads its
// own rows (generate-header-values.test.js). With one sample and no rule,
// it reads as one more row of the first table, like "Gi0/1  up" does: a
// row of words of the same columns. Its words being capitalised can't
// decide it (a capitalised data row is a row there), and a lowercase
// header ("vlan  ports") is a row of the same kind as "Gi0/1  up".

const ONE_TABLE = ['Port      State', 'Gi0/1     up', 'Gi0/2     down'];

test('a second header right under a table\'s rows heads its own rows in one sample (#557 1c, known limit)', { todo: 'one sample, no rule line: the header reads as a row of the first table (#557 1c)' }, withEngine(async (t, bridge) => {
    for (const header of ['Vlan      Ports', 'vlan      ports']) {
        const samples = named([lines(...ONE_TABLE, header, '10        Gi0/1', '20        Gi0/2')]);
        const { r, out, why } = await run(bridge, samples);
        assert.ok(r.gate1.passed, why);
        const recs = records(out('s1'));
        assert.ok(!has(recs, header.split(/\s+/)[0]), `header read as a row:\n${why}`);
        assert.ok(!recs.some(x => String(x.port) === '10'), `a VLAN row read as a port:\n${why}`);
    }
}));

test('a row of the same columns right under a table\'s rows stays a row of it (#557 1c twin)', withEngine(async (t, bridge) => {
    // The twin of the todo above: "Po1  Active" is a row, as "Vlan  Ports"
    // is a header, and both sit in the same columns.
    const samples = named([lines(...ONE_TABLE, 'Po1       Active', 'Gi0/3     up', 'Gi0/4     down')]);
    const { r, out, why } = await run(bridge, samples);
    assert.ok(r.gate1.passed, why);
    const recs = records(out('s1'));
    for (const p of ['Gi0/1', 'Gi0/2', 'Po1', 'Gi0/3', 'Gi0/4']) {
        assert.ok(recs.some(x => x.port === p), `row ${p} lost:\n${why}`);
    }
    assert.equal(recs.find(x => x.port === 'Po1').state, 'Active', why);
}));

// ---------------- a header-less word table's first row (#557 P2)

// "alpha  beta  gamma" opens a table of words with no header. It is read
// as the header, so its values are lost and the columns are named from
// them. A header whose words are values of their own columns ("Role  Read
// Write" over "Admin  Read  Write") is the same shape, and it must stay a
// header (generate-header-values.test.js, review 3 of #754).

test('a header-less word table\'s first row is a row (#557 P2, known limit)', { todo: 'position-identical to a header: the first row reads as the header and its values are lost (#557 P2)' }, withEngine(async (t, bridge) => {
    const samples = named([lines('alpha  beta   gamma', 'delta  eps    zeta', 'eta    theta  iota')]);
    const { r, out, why } = await run(bridge, samples);
    assert.ok(r.gate1.passed, why);
    assert.ok(has(records(out('s1')), 'alpha'), `first row lost:\n${why}`);
}));

test('a word table\'s header over word rows stays a header (#557 P2 twin)', withEngine(async (t, bridge) => {
    const samples = named([lines('Role   Read   Write', 'Admin  yes    yes', 'Guest  yes    no')]);
    const { r, out, why } = await run(bridge, samples);
    assert.ok(r.gate1.passed, why);
    const recs = records(out('s1'));
    assert.ok(!has(recs, 'Role') && !has(recs, 'Read'), `header read as a row:\n${why}`);
    assert.ok(has(recs, 'Admin') && has(recs, 'Guest'), why);
}));

// ------------- punctuation glued to a value in a quoted header line (#601 2)

// paloalto `test security-policy-match` (invented here): the rule's closing
// quote stays on `index` ("1\"") and `;` on the values under it. The `;`
// and the quote are glued to the value with no space, as a ";" inside a
// value would be ("a;b"); splitting them off by their text would decide a
// cell's extent from its text. The values are read with them.

const POLICY = [
    lines('"Allow web-To-Proxy; index: 1" {', '        source 192.0.2.10;', '        destination 198.51.100.5;', '}', '',
        '"Allow dns-To-Resolver; index: 2" {', '        source 192.0.2.11;', '        destination 198.51.100.53;', '}'),
];

test('a quoted rule\'s closing quote is not part of its index (#601 2, known limit)', { todo: 'a closing quote glued to the last value stays on it ("1\\"") (#601 2)' }, withEngine(async (t, bridge) => {
    const { r, out, why } = await run(bridge, named(POLICY));
    assert.ok(r.gate1.passed, why);
    const recs = records(out('s1'));
    assert.ok(recs.some(x => String(x.index) === '1'), `index read with its quote:\n${why}`);
}));

test('a quoted rule\'s values keep their own text (#601 2 twin)', withEngine(async (t, bridge) => {
    // The twin: the addresses are read whole and right.
    const { r, out, why } = await run(bridge, named(POLICY));
    assert.ok(r.gate1.passed, why);
    const recs = records(out('s1'));
    for (const ip of ['192.0.2.10', '198.51.100.5', '192.0.2.11', '198.51.100.53']) assert.ok(has(recs, ip), `${ip}:\n${why}`);
}));

// ------------- a list value that goes on onto the next line (#770 8)

// allied `show lldp neighbors detail` (invented here): `Protocol IDs`
// holds a list that goes on onto the next line. Where another record's
// value is a phrase (`[not advertised]`), the label's value is a phrase,
// and the first line's part of the list is read with the comma that ends
// it. A comma at the end of a phrase is text of the phrase as far as
// positions go ("a, b," is a valid phrase).

const LLDP = lines(
    ' Local port1.0.1:',
    '  Neighbor ID ...................... sw-edge-1',
    '  Protocol IDs ..................... [not advertised]',
    '  Port VLAN ID ..................... 1',
    '',
    ' Local port1.0.2:',
    '  Neighbor ID ...................... sw-edge-2',
    '  Protocol IDs ..................... 9000, 888e01, 86dd,',
    '                                     aaaa03, 88cc',
    '  Port VLAN ID ..................... 10',
);

test('a list value going on onto the next line keeps no trailing comma (#770 8, known limit)', { todo: 'the first line\'s part of the list keeps its trailing comma (#770 8)' }, withEngine(async (t, bridge) => {
    const { r, out, why } = await run(bridge, named([LLDP]));
    assert.ok(r.gate1.passed, why);
    const got = JSON.stringify(out('s1'));
    assert.ok(!/,"/.test(got.replace(/","/g, '')), `a value ends in a comma:\n${why}\n${got}`);
}));

test('a label\'s values around a list going onto the next line stay right (#770 8 twin)', withEngine(async (t, bridge) => {
    const { r, out, why } = await run(bridge, named([LLDP]));
    assert.ok(r.gate1.passed, why);
    // (The port records hold the protocol list, so they are no scalar-only
    // records: look the values up in the whole output.)
    const got = JSON.stringify(out('s1'));
    for (const v of ['"sw-edge-1"', '"sw-edge-2"', '"[not advertised]"', '"aaaa03"', '"88cc"']) assert.ok(got.includes(v), `${v}:\n${why}\n${got}`);
}));
