// Review fixes for editor sample sets (#585, PR #700 review): no provenance
// the person didn't state for an extra sample (B1), samples an older page
// dropped offered back (S1), no text lost on a corrupt saved set (S2),
// unambiguous input/sample names (N1), and Generate's go-to saying a
// deleted sample is gone (N2). Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const S = require('../js/samples.js');
const I = require('../js/inputs.js');
const steps = require('../js/library-steps.js');
const gp = require('../js/generate-panel.js');
const webmcp = require('../js/webmcp.js');

const plain = v => JSON.parse(JSON.stringify(v));

// ---- B1: an extra sample's provenance is only what the person stated ----------

const FIRST = {
    name: 'r1', text: 'R1#show ip route\n', version: '9.0', how: 'evidence', evidence: 'R1 show version text\n',
    hardware: 'EX-1000', sourceName: 'r1.txt', basedOn: '8-0', expectEmpty: false,
};

test('B1: an extra sample never gets the first sample\'s evidence, hardware, source file or based-on', () => {
    const f = steps.extraSampleForm(FIRST, { name: 'r2', text: 'R2#show ip route\n' }, true);
    for (const k of ['evidence', 'hardware', 'sourceName', 'basedOn']) {
        assert.equal(f[k], undefined, k);
    }
    assert.equal(f.name, 'r2');
    assert.equal(f.text, 'R2#show ip route\n');
});

test('B1: with "same device and software version" ticked, the version is the person\'s assertion; unticked, no extra sample is made', () => {
    const f = steps.extraSampleForm(FIRST, { name: 'r2', text: 'x\n' }, true);
    assert.deepEqual([f.version, f.how], ['9.0', 'asserted']);
    // An unknown first version stays unknown: no claim at all.
    const u = steps.extraSampleForm(Object.assign({}, FIRST, { version: '', how: 'unknown', evidence: undefined }), { name: 'r2', text: 'x\n' }, true);
    assert.deepEqual([u.version, u.how], ['', 'unknown']);
    // Not ticked: nothing is written for it.
    assert.equal(steps.extraSampleForm(FIRST, { name: 'r2', text: 'x\n' }, false), null);
    // The request it gives is a valid Add sample request with only those fields.
    const req = steps.addSampleRequest('other-os/9-0/show-ip-route', f, ['r1']);
    assert.equal(req.error, undefined, req.error);
    assert.deepEqual(Object.keys(req.options).sort(), ['expect_empty', 'name', 'parser', 'software_version', 'text', 'version_source']);
    assert.equal(req.options.version_source, 'asserted');
});

// ---- S2: a corrupt saved set loses no text -------------------------------------

test('S2: an out-of-range active keeps every stored text; the shown text goes in the null slot, or its own sample', () => {
    const one = S.setsFromSaved({ a: 'SHOWN' }, { a: { samples: [{ name: 'x', text: 'X-TEXT' }, { name: 'y', text: null }], active: 5 } });
    assert.deepEqual(plain(one.a), { samples: [{ name: 'x', text: 'X-TEXT' }, { name: 'y', text: 'SHOWN' }], active: 1 });
    // No null slot: the shown text is added as its own sample.
    const two = S.setsFromSaved({ a: 'SHOWN' }, { a: { samples: [{ name: 'x', text: 'X' }, { name: 'y', text: 'Y' }], active: -1 } });
    assert.deepEqual(plain(two.a), { samples: [{ name: 'x', text: 'X' }, { name: 'y', text: 'Y' }, { name: 'sample-1', text: 'SHOWN' }], active: 2 });
    // …unless a stored sample already holds it.
    const three = S.setsFromSaved({ a: 'Y' }, { a: { samples: [{ name: 'x', text: 'X' }, { name: 'y', text: 'Y' }], active: 'z' } });
    assert.deepEqual(plain(three.a), { samples: [{ name: 'x', text: 'X' }, { name: 'y', text: 'Y' }], active: 1 });
    // A valid active whose stored text differs from inputs: both kept, inputs' shown.
    const four = S.setsFromSaved({ a: 'NEW' }, { a: { samples: [{ name: 'x', text: 'OLD' }, { name: 'y', text: 'Y' }], active: 0 } });
    assert.deepEqual(plain(four.a), { samples: [{ name: 'x', text: 'OLD' }, { name: 'y', text: 'Y' }, { name: 'sample-1', text: 'NEW' }], active: 2 });
    // The normal case is unchanged.
    const ok = S.setsFromSaved({ a: 'B' }, { a: { samples: [{ name: 'x', text: 'A' }, { name: 'y', text: null }], active: 1 } });
    assert.deepEqual(plain(ok.a), { samples: [{ name: 'x', text: 'A' }, { name: 'y', text: 'B' }], active: 1 });
});

// ---- S1: samples an older page dropped are offered back -------------------------

test('S1: the backup of an input\'s samples is offered back only when gottp_state lost them and the shown text still matches', () => {
    const sets = { routes: { samples: [{ name: 'r1', text: 'A\n' }, { name: 'r2', text: 'B\n' }], active: 1 }, v: S.singleSet('v\n') };
    const backup = plain(S.samplesBackup(sets));
    assert.deepEqual(Object.keys(backup.inputs), ['routes'], 'only inputs with several samples');
    // An older page saved inputs only: routes still shows B → offered.
    assert.deepEqual(plain(S.restorableSamples({ routes: 'B\n', v: 'v\n' }, undefined, backup)), plain(S.savedFromSets(sets).inputSamples));
    // Its shown text changed since: not offered.
    assert.equal(S.restorableSamples({ routes: 'B edited\n', v: 'v\n' }, undefined, backup), null);
    // The input is gone: not offered.
    assert.equal(S.restorableSamples({ other: 'B\n' }, undefined, backup), null);
    // gottp_state still has inputSamples: nothing to restore.
    assert.equal(S.restorableSamples({ routes: 'B\n' }, { routes: {} }, backup), null);
    for (const bad of [null, undefined, 'x', {}, { inputs: 5 }]) {
        assert.equal(S.restorableSamples({ routes: 'B\n' }, undefined, bad), null);
    }
    // No input with several samples: no backup.
    assert.equal(S.samplesBackup({ v: S.singleSet('v\n') }), null);
});

// ---- N1: input/sample names are unambiguous ------------------------------------

test('N1: a new or renamed input name can\'t contain /; a saved one with / still loads', () => {
    assert.equal(I.validateInputName('a/b', []), 'Name can\'t contain , " < > or /');
    assert.deepEqual(I.normalizeSavedInputs({ 'a/b': 'x' }), { 'a/b': 'x' });
    assert.equal(S.validateSampleName('b/c', []), 'Name can\'t contain /');
});

test('N1: read_input refuses a name two inputs share rather than pick one', async () => {
    const page = {
        context: () => ({ mode: 'scratch' }),
        inputs: () => [{ name: 'a/b', text: 'one\n' }, { name: 'a/b', text: 'two\n', input: 'a', sample: 'b' }],
        guardFiles: () => null,
        template: () => '',
        engine: { engineGuard: async () => ({ result: { findings: [], passed: true } }) },
    };
    const tools = Object.fromEntries(webmcp.buildTools(page, new webmcp.Guard(page)).map(t => [t.name, t]));
    const r = await tools.read_input.execute({ name: 'a/b' });
    assert.match(r.error, /ambiguous/i);
    assert.equal(r.text, undefined);
});

// ---- N2: Generate's go-to on a deleted sample ------------------------------------

test('N2: a Generate row on a sample deleted since says so, rather than showing the line in another sample', () => {
    const tabs = { hasTab: n => n === 'routes', hasSample: (i, smp) => i === 'routes' && smp === 'r1' };
    assert.deepEqual(gp.rowTarget({ input: 'routes', inputSample: 'r1', line: 2 }, tabs), { input: 'routes', sample: 'r1', line: 2 });
    const gone = gp.rowTarget({ input: 'routes', inputSample: 'r2', line: 2 }, tabs);
    assert.match(gone.error, /Sample "routes\/r2" no longer exists/);
    assert.match(gp.rowTarget({ input: 'nope', line: 2 }, tabs).error, /Input "nope" no longer exists/);
    assert.deepEqual(gp.rowTarget({ input: 'routes', line: 3 }, tabs), { input: 'routes', sample: undefined, line: 3 });
});
