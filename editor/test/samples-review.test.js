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

test('B1: with "same software version" ticked, the version is the person\'s assertion; unticked, no extra sample is made', () => {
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

// ---- S1: samples an older page dropped are offered back, per input ----------------

const ROUTES = { samples: [{ name: 'r1', text: 'A\n' }, { name: 'r2', text: 'B\n' }], active: 1 };

test('S1: the backup keeps every sample\'s full text, the shown one too', () => {
    const b = plain(S.nextBackup(null, { routes: ROUTES, v: S.singleSet('v\n') }, 's1'));
    assert.equal(b.stamp, 's1');
    assert.deepEqual(Object.keys(b.inputs), ['routes'], 'only inputs with several samples');
    assert.deepEqual(b.inputs.routes.samples, ROUTES.samples);
    assert.deepEqual(b.pending, {});
});

test('S1: an input whose shown text an older page changed is still offered, and Restore keeps the new text as the shown sample', () => {
    const backup = plain(S.nextBackup(null, { routes: ROUTES }, 's1'));
    // The older page typed a line and saved: no inputSamples, no stamp.
    const state = { inputs: { routes: 'B\nplus a line\n' } };
    const offers = S.sampleOffers(state, backup);
    assert.deepEqual(offers.map(o => [o.from, o.into, o.changed, o.renamed]), [['routes', 'routes', true, false]]);
    const sets = S.applyOffers(S.setsFromSaved(state.inputs), offers);
    assert.deepEqual(plain(sets.routes), { samples: [{ name: 'r1', text: 'A\n' }, { name: 'r2', text: 'B\n' }, { name: 'sample-1', text: 'B\nplus a line\n' }], active: 2 });
    // Unchanged text: it is r2 again, shown.
    const same = S.applyOffers(S.setsFromSaved({ routes: 'B\n' }), S.sampleOffers({ inputs: { routes: 'B\n' } }, backup));
    assert.deepEqual(plain(same.routes), plain(ROUTES));
});

test('S1: an input an older page renamed is offered into a new input of its old name', () => {
    const backup = plain(S.nextBackup(null, { routes: ROUTES }, 's1'));
    const state = { inputs: { r_table: 'B\n' } };
    const offers = S.sampleOffers(state, backup);
    assert.deepEqual(offers.map(o => [o.from, o.into, o.renamed]), [['routes', 'routes', true]]);
    const sets = S.applyOffers(S.setsFromSaved(state.inputs), offers);
    assert.deepEqual(Object.keys(sets), ['r_table', 'routes']);
    assert.deepEqual(plain(sets.routes), plain(ROUTES));
    assert.deepEqual(plain(sets.r_table), plain(S.singleSet('B\n')));
});

test('S1: offers are per input: another input\'s samples in the saved state don\'t hide one', () => {
    const backup = plain(S.nextBackup(null, { routes: ROUTES }, 's1'));
    const v = { samples: [{ name: 'a', text: 'v1\n' }, { name: 'b', text: 'v2\n' }], active: 0 };
    const saved = S.savedFromSets({ routes: S.singleSet('B\n'), v });
    const offers = S.sampleOffers(Object.assign({ samplesStamp: 's2' }, saved), backup);
    assert.deepEqual(offers.map(o => o.from), ['routes']);
});

test('S1: no offer when this page wrote the state last (same stamp), or when the state holds the input\'s samples again', () => {
    const backup = plain(S.nextBackup(null, { routes: ROUTES }, 's1'));
    // This page itself left routes with one sample: its choice, no offer.
    assert.deepEqual(S.sampleOffers({ inputs: { routes: 'B\n' }, samplesStamp: 's1' }, backup), []);
    assert.deepEqual(S.sampleOffers(Object.assign({}, S.savedFromSets({ routes: ROUTES })), backup), []);
    for (const bad of [null, undefined, 'x', {}, { inputs: 5 }, { inputs: { routes: { samples: 'x' } } }]) {
        assert.deepEqual(S.sampleOffers({ inputs: { routes: 'B\n' } }, bad), []);
    }
});

test('S1: an offer not yet answered stays in the backup (pending) across saves; it goes once the live state holds those samples', () => {
    const backup = plain(S.nextBackup(null, { routes: ROUTES }, 's1'));
    const offers = S.sampleOffers({ inputs: { routes: 'B x\n' } }, backup);
    // The page saves (one char typed): routes has one sample now.
    let next = plain(S.nextBackup(Object.assign({}, backup, { pending: S.pendingOf(offers) }), { routes: S.singleSet('B xy\n') }, 's2'));
    assert.deepEqual(Object.keys(next.inputs), []);
    assert.deepEqual(Object.keys(next.pending), ['routes'], 'the pending offer is kept');
    assert.deepEqual(next.pending.routes.samples, ROUTES.samples);
    // Reload: the pending entry is offered whatever the stamp.
    assert.deepEqual(S.sampleOffers({ inputs: { routes: 'B xy\n' }, samplesStamp: 's2' }, next).map(o => o.from), ['routes']);
    // Another input gaining samples doesn't touch it.
    next = plain(S.nextBackup(next, { routes: S.singleSet('B xy\n'), v: { samples: [{ name: 'a', text: '1' }, { name: 'b', text: '2' }], active: 0 } }, 's3'));
    assert.deepEqual([Object.keys(next.inputs), Object.keys(next.pending)], [['v'], ['routes']]);
    // Restored: routes has its samples live again, so the pending entry goes.
    next = plain(S.nextBackup(next, { routes: ROUTES }, 's4'));
    assert.deepEqual([Object.keys(next.inputs), Object.keys(next.pending)], [['routes'], []]);
});

// ---- Nit 3: a broken set's empty slots ---------------------------------------------

test('a broken saved set doesn\'t become extra empty samples; nothing with text is dropped', () => {
    const r = S.setsFromSaved({ a: 'SHOWN' }, { a: { samples: [{ name: 'x', text: null }, { name: 'y', text: 'Y' }, { name: 'z', text: null }, { name: 'w', text: '' }], active: 9 } });
    assert.deepEqual(plain(r.a), { samples: [{ name: 'y', text: 'Y' }, { name: 'sample-1', text: 'SHOWN' }], active: 1 });
    const one = S.setsFromSaved({ a: 'SHOWN' }, { a: { samples: [{ name: 'x', text: null }, { name: 'y', text: null }], active: -1 } });
    assert.deepEqual(plain(one.a), { samples: [{ name: 'sample-1', text: 'SHOWN' }], active: 0 });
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
