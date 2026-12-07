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
    assert.deepEqual(offers.map(o => [o.from, o.changed, o.renamed]), [['routes', true, false]]);
    // Restore adds the backed-up samples after the live one, which stays shown (round 3, B2).
    const sets = S.applyOffers(S.setsFromSaved(state.inputs), offers);
    assert.deepEqual(plain(sets.routes), { samples: [{ name: 'sample-1', text: 'B\nplus a line\n' }, { name: 'r1', text: 'A\n' }, { name: 'r2', text: 'B\n' }], active: 0 });
    // Unchanged text: only the missing sample is added.
    const same = S.applyOffers(S.setsFromSaved({ routes: 'B\n' }), S.sampleOffers({ inputs: { routes: 'B\n' } }, backup));
    assert.deepEqual(plain(same.routes), { samples: [{ name: 'sample-1', text: 'B\n' }, { name: 'r1', text: 'A\n' }], active: 0 });
});

test('S1: an input an older page renamed is offered into a new input of its old name', () => {
    const backup = plain(S.nextBackup(null, { routes: ROUTES }, 's1'));
    const state = { inputs: { r_table: 'B\n' } };
    const offers = S.sampleOffers(state, backup);
    assert.deepEqual(offers.map(o => [o.from, o.renamed]), [['routes', true]]);
    assert.deepEqual(plain(S.offerTargets(S.setsFromSaved(state.inputs), offers)), [{ from: 'routes', into: 'routes', merge: false }]);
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

// ---- Round 3 (S1 backup) ------------------------------------------------------------

const R3 = { samples: [{ name: 'a', text: 'A\n' }, { name: 'b', text: 'B\n' }, { name: 'c', text: 'C\n' }], active: 0 };

test('R3 B1: a pending offer stays while the live set doesn\'t hold every backed-up text, whatever its sample count', () => {
    const backup = plain(S.nextBackup(null, { r1: R3 }, 's1'));
    const offers = S.sampleOffers({ inputs: { r1: 'A edited\n' } }, backup);
    let b = Object.assign({}, backup, { pending: S.pendingOf(offers) });
    // Add sample on r1: two samples live, but not b and c.
    const live = { r1: { samples: [{ name: 'sample-1', text: 'A edited\n' }, { name: 'sample-2', text: '' }], active: 0 } };
    b = plain(S.nextBackup(b, live, 's2'));
    assert.deepEqual(Object.keys(b.pending), ['r1'], 'still pending');
    // Once every backed-up text is live again (in any input), it goes.
    const restored = { r1: { samples: R3.samples.concat([{ name: 'x', text: 'A edited\n' }]), active: 3 } };
    assert.deepEqual(Object.keys(plain(S.nextBackup(b, restored, 's3')).pending), []);
});

test('R3 B2/N3: Restore adds the backed-up samples to the live set, keeping every live sample, the shown one and empty ones', () => {
    const backup = plain(S.nextBackup(null, { r1: { samples: R3.samples.concat([{ name: 'e', text: '' }]), active: 0 } }, 's1'));
    const offers = S.sampleOffers({ inputs: { r1: 'A edited\n' } }, backup);
    const live = { r1: { samples: [{ name: 'sample-1', text: 'A edited\n' }, { name: 'mine', text: 'M\n' }], active: 1 } };
    const out = plain(S.applyOffers(live, offers));
    assert.deepEqual(out.r1.samples.map(x => x.text), ['A edited\n', 'M\n', 'A\n', 'B\n', 'C\n', '']);
    assert.equal(out.r1.samples[out.r1.active].name, 'mine', 'the shown sample stays shown');
    // Names don't clash.
    assert.equal(new Set(out.r1.samples.map(x => x.name)).size, out.r1.samples.length);
    // A text already live isn't added twice.
    const again = plain(S.applyOffers(out, offers));
    assert.equal(again.r1.samples.length, out.r1.samples.length);
});

test('R3 B3: an offer for a renamed or deleted input never merges into an unrelated input that now has its name; the bar says where it goes', () => {
    const backup = plain(S.nextBackup(null, { r1: R3 }, 's1'));
    // The older page renamed r1: offered as renamed.
    const offers = S.sampleOffers({ inputs: { routes: 'A\n' } }, backup);
    assert.equal(offers[0].renamed, true);
    // Meanwhile the person made a new, unrelated r1.
    const live = { routes: S.singleSet('A\n'), r1: S.singleSet('unrelated\n') };
    const t = S.offerTargets(live, offers);
    assert.deepEqual(plain(t), [{ from: 'r1', into: 'r1-restored', merge: false }]);
    const out = plain(S.applyOffers(live, offers));
    assert.deepEqual(Object.keys(out), ['routes', 'r1', 'r1-restored']);
    assert.deepEqual(out.r1, plain(S.singleSet('unrelated\n')));
    assert.deepEqual(out['r1-restored'].samples.map(x => x.text), ['A\n', 'B\n', 'C\n']);
    // The flag is kept with the pending entry, so a reload doesn't relabel it "edited there".
    const b2 = Object.assign({}, backup, { pending: S.pendingOf(offers) });
    const again = S.sampleOffers({ inputs: { routes: 'A\n', r1: 'unrelated\n' }, samplesStamp: 'x' }, b2);
    assert.deepEqual(again.map(o => [o.from, o.renamed]), [['r1', true]]);
    // Name free: it comes back under its own name.
    assert.deepEqual(plain(S.offerTargets({ routes: S.singleSet('A\n') }, offers)), [{ from: 'r1', into: 'r1', merge: false }]);
    // An input still there (edited) merges into itself.
    const edited = S.sampleOffers({ inputs: { r1: 'A x\n' } }, backup);
    assert.deepEqual(plain(S.offerTargets({ r1: S.singleSet('A x\n') }, edited)), [{ from: 'r1', into: 'r1', merge: true }]);
});

test('R3 N2: the pending backup is measured, so the page can say when it is over budget', () => {
    const big = { r1: { samples: [{ name: 'a', text: 'x'.repeat(50) }, { name: 'b', text: 'y'.repeat(50) }], active: 0 } };
    const backup = plain(S.nextBackup(null, big, 's1'));
    const pending = S.pendingOf(S.sampleOffers({ inputs: { r1: 'z' } }, backup));
    assert.equal(S.pendingChars(pending), 100);
    assert.equal(S.pendingChars({}), 0);
});

// ---- Round 4 --------------------------------------------------------------------------

/** r4Sim saves and loads as app.js does (state first, then the backup; a load writes its offers as pending). */
function r4Sim() {
    const sim = { backup: null, state: null, n: 0 };
    sim.newSave = (sets) => {
        const stamp = `st${++sim.n}`;
        sim.state = Object.assign({}, S.savedFromSets(sets), { samplesStamp: stamp });
        sim.backup = plain(S.nextBackup(sim.backup, sets, stamp));
    };
    sim.olderSave = (inputs) => { sim.state = { inputs }; };
    sim.load = () => {
        const offers = S.sampleOffers(sim.state, sim.backup);
        if (offers.length) {
            sim.backup = plain(Object.assign({}, sim.backup, { pending: Object.assign({}, sim.backup.pending || {}, S.pendingOf(offers)) }));
        }
        return { offers, sets: S.setsFromSaved(sim.state.inputs, sim.state.inputSamples) };
    };
    return sim;
}
const set = (texts, active = 0) => ({ samples: texts.map((t, i) => ({ name: `s${i + 1}`, text: t })), active });

test('R4 B1: a pending entry and a newer backed-up set of the same input are merged by text, never one replacing the other', () => {
    const sim = r4Sim();
    sim.newSave({ r1: set(['A', 'B']) });
    sim.olderSave({ r1: "A'" });
    assert.deepEqual(sim.load().offers.map(o => o.samples.map(x => x.text)), [['A', 'B']]);
    // Unanswered; the person adds C (live A', C); an older page saves again, keeping C.
    sim.newSave({ r1: set(["A'", 'C'], 1) });
    sim.olderSave({ r1: 'C' });
    const { offers, sets } = sim.load();
    assert.deepEqual(offers.map(o => [o.from, o.samples.map(x => x.text)]), [['r1', ['A', 'B', "A'", 'C']]]);
    // Every name in the merged offer is distinct.
    assert.equal(new Set(offers[0].samples.map(x => x.name)).size, offers[0].samples.length);
    // Restore: C stays shown; A, B and A' come back.
    const out = plain(S.applyOffers(sets, offers));
    assert.deepEqual(out.r1.samples.map(x => x.text), ['C', 'A', 'B', "A'"]);
    assert.equal(out.r1.samples[out.r1.active].text, 'C');
});

test('R4 B1 (invariant): over any sequence of saves, every non-empty text ever backed up and not answered is live or offered', () => {
    // A small deterministic generator (no Math.random: the same run every time).
    let seed = 7;
    // mulberry32: 32-bit integer steps, so every bit is used (a float LCG
    // loses its low bits and would repeat the same few moves).
    const rnd = (n) => {
        seed = (seed + 0x6D2B79F5) | 0;
        let x = Math.imul(seed ^ (seed >>> 15), 1 | seed);
        x = (x + Math.imul(x ^ (x >>> 7), 61 | x)) ^ x;
        return ((x ^ (x >>> 14)) >>> 0) % n;
    };
    for (let run = 0; run < 200; run++) {
        const sim = r4Sim();
        const seen = new Set();
        let live = { r1: set(['t0', 't1']), r2: set(['u0', 'u1']) };
        let k = 2;
        sim.newSave(live);
        for (let step = 0; step < 12; step++) {
            const op = rnd(5);
            const names = Object.keys(live);
            const name = names[rnd(names.length)];
            if (op === 0) { // new page adds a sample
                live[name].samples.push({ name: `n${k}`, text: `t${k}` });
                k++;
                sim.newSave(live);
            } else if (op === 1) { // older page edits an input's shown text
                const ins = Object.fromEntries(Object.entries(live).map(([n, s]) => [n, s.samples[s.active].text]));
                ins[name] = `t${k++}`;
                sim.olderSave(ins);
                live = sim.load().sets;
            } else if (op === 2) { // older page renames an input
                const ins = {};
                for (const [n, s] of Object.entries(live)) ins[n === name ? `${n}x` : n] = s.samples[s.active].text;
                sim.olderSave(ins);
                live = sim.load().sets;
            } else if (op === 3) { // new page saves as it is
                sim.newSave(live);
            } else { // reload
                live = sim.load().sets;
            }
            for (const e of Object.values((sim.backup && sim.backup.inputs) || {})) e.samples.forEach(x => x.text && seen.add(x.text));
            const reach = new Set();
            for (const s of Object.values(live)) s.samples.forEach(x => reach.add(x.text));
            const offers = S.sampleOffers(sim.state, sim.backup);
            offers.forEach(o => o.samples.forEach(x => reach.add(x.text)));
            for (const e of Object.values((sim.backup && sim.backup.pending) || {})) e.samples.forEach(x => reach.add(x.text));
            for (const t of seen) {
                assert.ok(reach.has(t), `run ${run} step ${step}: ${t} is neither live nor offered`);
            }
        }
    }
});

test('R4 N1: an offer made while its input existed doesn\'t merge into an unrelated input that took the name since', () => {
    const sim = r4Sim();
    sim.newSave({ r1: set(['A', 'B']) });
    sim.olderSave({ r1: "A'" });
    const { offers } = sim.load();
    assert.equal(offers[0].renamed, false);
    // The person deletes r1 and makes an unrelated r1.
    const unrelated = { r1: S.singleSet('Z') };
    assert.deepEqual(plain(S.offerTargets(unrelated, offers)), [{ from: 'r1', into: 'r1-restored', merge: false }]);
    // The same input, still showing what it showed when offered: merged.
    assert.deepEqual(plain(S.offerTargets({ r1: S.singleSet("A'") }, offers)), [{ from: 'r1', into: 'r1', merge: true }]);
    // Stored with the pending entry, so it holds after a reload.
    assert.equal(sim.backup.pending.r1.live, S.hashText("A'"));
});

// ---- Round 5 ------------------------------------------------------------------------

test('R5: answering an offer removes only the texts it held from the pending entry, not texts merged into it since', () => {
    const pending = { r1: { samples: [{ name: 'a', text: '0' }, { name: 'b', text: '1' }, { name: 'c', text: '4' }], active: 0, shown: 'h', renamed: false } };
    const answered = [{ from: 'r1', samples: [{ name: 'a', text: '0' }, { name: 'b', text: '1' }] }];
    const left = plain(S.answerPending(pending, answered));
    assert.deepEqual(left.r1.samples.map(x => x.text), ['4']);
    // All its texts answered: the entry goes.
    assert.deepEqual(plain(S.answerPending(pending, [{ from: 'r1', samples: pending.r1.samples }])), {});
    // Other entries stay as they are.
    const two = Object.assign({ r2: { samples: [{ name: 'x', text: 'X' }, { name: 'y', text: 'Y' }], active: 0 } }, pending);
    assert.deepEqual(Object.keys(plain(S.answerPending(two, answered))), ['r2', 'r1']);
});
