// Tests for the editor over a library arranged by command (ADR 0005, #662):
// the Library panel's tree (editor/js/library-tree.js), the save paths
// (editor/js/library-steps.js: toReal, the engine's refusals and its own
// options, answered only by the person), a sample's hardware, approve by
// template, the schema bundle export with its record opt-in, and Add
// sample based on the nearest version. They run the real engine (the
// built gottp.wasm, ./engine.js) over the shared-library fixture, in both
// stores (folder and zip working copy, through the fakes). Run from the
// repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const ls = require('../js/library-store.js');
const steps = require('../js/library-steps.js');
const Tree = require('../js/library-tree.js');
const { FakeDirectoryHandle, FakeIndexedDB } = require('./fakes.js');
const { engine } = require('./engine.js');

const enc = s => new TextEncoder().encode(s);
const dec = b => new TextDecoder().decode(b);

const FIXTURE = path.join(__dirname, '../../library/testdata/shared-library');
const CMD = 'example-os/commands/show-arp';
const V10 = 'example-os/1-0/show-arp';
const V11 = 'example-os/1-1/show-arp';
const V20 = 'example-os/2-0/show-arp';

/** fixture is the shared library's files: three versions, 1.0 and 1.1 sharing template 1 and revision 1. */
function fixture() {
    const out = new Map();
    const walk = (dir, rel) => {
        for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
            const p = rel ? `${rel}/${e.name}` : e.name;
            if (e.isDirectory()) {
                walk(path.join(dir, e.name), p);
            } else {
                out.set(p, new Uint8Array(fs.readFileSync(path.join(dir, e.name))));
            }
        }
    };
    walk(FIXTURE, '');
    return out;
}

const stores = {
    folder: async (files) => {
        const dir = new FakeDirectoryHandle('shared-library');
        for (const [p, b] of files) {
            await dir.put(p, b);
        }
        return new ls.FolderStore(dir, { now: () => '2026-12-06T10:00:00.000Z' });
    },
    zip: async (files) => {
        const wc = await ls.WorkingCopyStore.open(new FakeIndexedDB(), { dbName: 'wc-layout', now: () => '2026-12-06T10:00:00.000Z' });
        await wc.replaceAll(files, { name: 'shared-library.zip' });
        return wc;
    },
};

/**
 * open opens the library as library mode does: the session maps view
 * writes to the library's own files through the engine (steps.toReal), and
 * ctx.files holds the library's files and the engine's view beside them.
 */
async function open(kind, bridge, files = fixture()) {
    const store = await stores[kind](files);
    const session = new ls.LibrarySession(store);
    const ctx = { session, engine: bridge, keys: null, files: null, libraryId: '' };
    session.toReal = cs => steps.toReal(bridge, realOnly(ctx.files), cs);
    await session.open(); // records each file's hash, as library mode does
    await reread(ctx);
    return ctx;
}

function realOnly(files) {
    return new Map([...files].filter(([p]) => !steps.isViewPath(p)));
}

/** reread reads the store again and puts the engine's view beside it. */
async function reread(ctx) {
    const real = await ctx.session.readAll();
    const o = {};
    for (const [p, b] of real) o[p] = b;
    const view = await ctx.engine.engineView(o);
    assert.equal(view.error, '');
    for (const [p, b] of Object.entries(view.files)) real.set(p, b);
    ctx.files = real;
    return ctx;
}

function filesObject(map) {
    const o = {};
    for (const [p, b] of map) o[p] = b;
    return o;
}

function withEngine(fn) {
    return async t => {
        const { bridge, skip } = await engine();
        if (!bridge) return t.skip(skip);
        return fn(t, bridge);
    };
}

// ---- The tree ----------------------------------------------------------------

test('the tree is platform → command → templates, revisions and versions, with who uses what, and the version lists', withEngine(async (t, bridge) => {
    const load = await bridge.engineLoad(filesObject(fixture()));
    assert.equal(load.error, '');
    const tree = Tree.build(load.result);
    assert.equal(tree.length, 1);
    const [pl] = tree;
    assert.equal(pl.dir, 'example-os');
    assert.equal(pl.commands.length, 1);
    const c = pl.commands[0];
    assert.equal(c.title, 'show arp');
    assert.deepEqual(c.templates.map(x => [x.number, x.ref, x.users.map(u => u.software_version)]), [
        [1, `${CMD}/templates/1`, ['1.0', '1.1']],
        [2, `${CMD}/templates/2`, ['2.0']],
    ]);
    assert.deepEqual(c.revisions.map(r => [r.number, r.published, r.users.map(u => u.software_version)]), [[1, '', ['1.0', '1.1']], [2, '', ['2.0']]]);
    assert.deepEqual(c.versions.map(v => [v.folder, v.software_version, v.parser, v.template, v.schema, v.samples.map(s => s.name)]), [
        ['1-0', '1.0', V10, 1, 1, ['lab-1']],
        ['1-1', '1.1', V11, 1, 1, ['lab-1']],
        ['2-0', '2.0', V20, 2, 2, ['lab-1']],
    ]);
    assert.deepEqual(pl.lists.map(l => [l.folder, l.software_version, l.commands]), [
        ['1-0', '1.0', [{ stem: 'show-arp', template: 1, schema: 1 }]],
        ['1-1', '1.1', [{ stem: 'show-arp', template: 1, schema: 1 }]],
        ['2-0', '2.0', [{ stem: 'show-arp', template: 2, schema: 2 }]],
    ]);
    assert.equal(Tree.usersText(c.templates[0].users), 'used by 1.0, 1.1');
    // A parser's template and revision, with every version using them.
    const info = Tree.parserInfo(tree, V11);
    assert.equal(info.template.number, 1);
    assert.deepEqual(info.template.users.map(u => u.parser), [V10, V11]);
    assert.equal(info.revision.number, 1);
    // A sample's metadata: raw version, how it is known, hardware.
    const s = Tree.sampleInfo(tree, V20, 'lab-1');
    assert.deepEqual([s.software_version, s.version_source, s.hardware], ['2.0', 'asserted', 'EX-9000-48']);
    assert.equal(Tree.versionSourceText(s), 'asserted by a person');
    assert.equal(Tree.parserInfo(tree, 'example-os/9-9/show-arp'), null);
}));

test('the tree in folder and zip mode alike, from the example library too', withEngine(async (t, bridge) => {
    for (const kind of Object.keys(stores)) {
        const ctx = await open(kind, bridge);
        const load = await bridge.engineLoad(filesObject(ctx.files));
        assert.equal(load.error, '', kind);
        assert.deepEqual(Tree.build(load.result)[0].commands[0].templates.map(x => x.users.length), [2, 1], kind);
    }
    const example = path.join(__dirname, '../testdata/example-library');
    const files = new Map();
    const walk = (dir, rel) => {
        for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
            const p = rel ? `${rel}/${e.name}` : e.name;
            if (e.isDirectory()) walk(path.join(dir, e.name), p);
            else files.set(p, new Uint8Array(fs.readFileSync(path.join(dir, e.name))));
        }
    };
    walk(example, '');
    const load = await bridge.engineLoad(filesObject(files));
    assert.equal(load.error, '');
    const tree = Tree.build(load.result);
    assert.deepEqual(tree.map(p => p.dir), ['example-os', 'other-os']);
    // other-os's unknown version list may point at a known version's
    // template (ADR 0005); every parser the engine loaded is in the tree.
    const ids = tree.flatMap(p => p.commands.flatMap(c => c.versions.filter(v => v.loaded).map(v => v.parser))).sort();
    assert.deepEqual(ids, load.result.parsers.map(p => p.parser.path).sort());
}));

// ---- Saving ------------------------------------------------------------------

for (const kind of Object.keys(stores)) {
    test(`${kind}: a save round-trips byte-identically`, withEngine(async (t, bridge) => {
        const before = fixture();
        const ctx = await open(kind, bridge, before);
        // An edit and its undo leave every file as it was.
        const tmpl = `${V20}/template.ttp`;
        const original = ctx.files.get(tmpl);
        await ctx.session.save({ reason: 'edit', files: [{ path: tmpl, data: enc(`${dec(original)}\n`) }], reads: [tmpl] });
        await reread(ctx);
        assert.notDeepEqual(ctx.files.get(`${CMD}/templates/2.ttp`), before.get(`${CMD}/templates/2.ttp`));
        await ctx.session.save({ reason: 'undo', files: [{ path: tmpl, data: original }], reads: [tmpl] });
        const after = await ctx.session.readAll();
        assert.deepEqual([...after.keys()].sort(), [...before.keys()].sort());
        for (const [p, b] of before) {
            assert.deepEqual(after.get(p), b, `${p} changed`);
        }
    }));

    test(`${kind}: a shared-template edit that breaks another version is refused with the engine's reasons; the new-number save repoints only this version`, withEngine(async (t, bridge) => {
        const ctx = await open(kind, bridge);
        const before = await ctx.session.readAll();
        const tmpl = `${V10}/template.ttp`;
        const upper = dec(ctx.files.get(tmpl)).replace('{{ interface }}', '{{ interface | upper }}');
        const cs = { reason: `edit ${V10}: template.ttp`, files: [{ path: tmpl, data: enc(upper) }], reads: [tmpl] };
        let refused = null;
        try {
            await ctx.session.save(cs);
        } catch (err) {
            refused = err;
        }
        assert.ok(refused instanceof steps.WriteRefusal, String(refused));
        // Nothing was written.
        const still = await ctx.session.readAll();
        for (const [p, b] of before) assert.deepEqual(still.get(p), b, `${p} written by a refused save`);
        // The engine's reasons, as it words them, per version.
        const v = steps.refusalView(refused);
        assert.match(v.message, /example-os\/1-1\/show-arp/);
        assert.deepEqual(v.items.map(i => i.parser), [V11]);
        assert.ok(v.items[0].reason.length > 0);
        assert.deepEqual(v.changed, [`${CMD}/templates/1.ttp`]);
        // Its option, and only it.
        assert.deepEqual(v.choices.map(c => [c.id, c.label, c.options]), [['new-number', 'Save as a new template for 1-0 only', { new_number: true }]]);
        // An option the engine didn't offer is refused.
        await assert.rejects(steps.answerRefusal(ctx, refused, { id: 'command-wide', options: { command_wide: [V11] } }, async () => true), /didn't offer/);
        // No confirmation callback, no save (#662 review S3).
        await assert.rejects(steps.answerRefusal(ctx, refused, v.choices[0]), /needs the person's confirmation/);
        await steps.answerRefusal(ctx, refused, v.choices[0], async () => true);
        // What the engine decided over is read: the command folder and
        // the version lists (#662 review S1) — the history records the
        // save's reads as the change set's.
        const after = await ctx.session.readAll();
        assert.equal(dec(after.get(`${CMD}/templates/3.ttp`)), upper);
        assert.deepEqual(after.get(`${CMD}/templates/1.ttp`), before.get(`${CMD}/templates/1.ttp`), 'template 1 changed');
        assert.match(dec(after.get('example-os/versions/1-0.yaml')), /template: 3/);
        assert.deepEqual(after.get('example-os/versions/1-1.yaml'), before.get('example-os/versions/1-1.yaml'), '1-1 was repointed');
        assert.deepEqual(after.get('example-os/versions/2-0.yaml'), before.get('example-os/versions/2-0.yaml'));
        // 1.1 still checks as it did.
        const test11 = await bridge.engineTest(filesObject(after), { paths: [V11] });
        assert.equal(test11.result.parsers[0].passed, true);
    }));
}

test('a shared-template edit that holds for every version lands in place, with no question', withEngine(async (t, bridge) => {
    const ctx = await open('zip', bridge);
    const tmpl = `${V10}/template.ttp`;
    const edited = `${dec(ctx.files.get(tmpl))}<!-- a note -->\n`;
    await ctx.session.save({ reason: 'note', files: [{ path: tmpl, data: enc(edited) }], reads: [tmpl] });
    const after = await ctx.session.readAll();
    assert.equal(dec(after.get(`${CMD}/templates/1.ttp`)), edited);
    assert.equal(after.has(`${CMD}/templates/3.ttp`), false);
}));

test('a weakened sensitive tag is a command-wide refusal: only a confirmed answer lands it', withEngine(async (t, bridge) => {
    const files = fixture();
    files.set(`${CMD}/command.yaml`, enc(`${dec(files.get(`${CMD}/command.yaml`))}sensitive:\n  entries.interface: hostname\n`));
    const ctx = await open('folder', bridge, files);
    const m = `${V10}/manifest.yaml`;
    const weak = dec(ctx.files.get(m)).replace('entries.interface: hostname', 'entries.interface: none');
    let refused = null;
    try {
        await ctx.session.save({ reason: 'tags', files: [{ path: m, data: enc(weak) }], reads: [m] });
    } catch (err) {
        refused = err;
    }
    assert.ok(refused instanceof steps.WriteRefusal, String(refused));
    const v = steps.refusalView(refused);
    assert.deepEqual(v.items.map(i => i.parser), [V11, V20]);
    assert.equal(v.choices.length, 1);
    assert.equal(v.choices[0].id, 'command-wide');
    // It asks once more, naming the versions it reaches, and confirms
    // exactly those (#662 review B1).
    assert.match(v.choices[0].confirm, /1-1, 2-0 too/);
    assert.deepEqual(v.choices[0].options, { command_wide: [V11, V20] });
    assert.deepEqual(steps.refusalView(refused, id => ({ [V11]: '1.1', [V20]: '2.0' })[id]).choices[0].label, 'Apply to 1.1, 2.0 too');
    await assert.rejects(steps.answerRefusal(ctx, refused, { id: 'new-number', options: { new_number: true } }, async () => true), /didn't offer/);
    // No to the second question: nothing saved.
    assert.equal(await steps.answerRefusal(ctx, refused, v.choices[0], async () => false), null);
    assert.doesNotMatch(dec((await ctx.session.readAll()).get(`${CMD}/command.yaml`)), /entries\.interface: none/);
    const asked = [];
    await steps.answerRefusal(ctx, refused, v.choices[0], async q => { asked.push(q); return true; });
    assert.equal(asked.length, 1);
    const after = await ctx.session.readAll();
    assert.match(dec(after.get(`${CMD}/command.yaml`)), /entries\.interface: none/);
}));

test('toReal passes no write option unless the change set carries the person\'s answer', withEngine(async (t, bridge) => {
    const seen = [];
    const spy = Object.create(bridge);
    spy.engineWriteback = (files, changes, reads, options) => {
        seen.push(options);
        return bridge.engineWriteback(files, changes, reads, options);
    };
    const ctx = await open('zip', bridge);
    const tmpl = `${V20}/template.ttp`;
    await steps.toReal(spy, realOnly(ctx.files), { reason: 'x', files: [{ path: tmpl, data: enc(`${dec(ctx.files.get(tmpl))}\n`) }], reads: [] });
    assert.deepEqual(seen, [{}]);
    // A plain caller can't set the engine's options: only answering a
    // refusal can (#662 review S3).
    await assert.rejects(steps.toReal(spy, realOnly(ctx.files), { reason: 'x', files: [{ path: tmpl, data: enc(`${dec(ctx.files.get(tmpl))}\n`) }], reads: [], writeOptions: { new_number: true } }), /come only from answering/);
    await assert.rejects(ctx.session.save({ reason: 'x', files: [{ path: tmpl, data: enc('x\n') }], reads: [], writeOptions: { command_wide: [V10, V11] } }), /come only from answering/);
    assert.equal(seen.length, 1);
    // The reads are what the engine decided over: the command folder and
    // the version lists (#662 review S1).
    const out = await steps.toReal(spy, realOnly(ctx.files), { reason: 'x', files: [{ path: tmpl, data: enc(`${dec(ctx.files.get(tmpl))}\n`) }], reads: [] });
    for (const p of [`${CMD}/command.yaml`, `${CMD}/templates.yaml`, `${CMD}/samples/1-0/lab-1.txt`, 'example-os/versions/1-0.yaml', 'example-os/versions/1-1.yaml']) {
        assert.ok(out.reads.includes(p), `${p} not read`);
    }
    assert.ok(!out.reads.includes('library.yaml'));
}));

test('a command-wide refusal across several checks names every version, and a confirmation of fewer is refused again (#662 review B1)', withEngine(async (t, bridge) => {
    const files = fixture();
    files.set(`${CMD}/notes.md`, enc('# show arp\n\nThe uplink is Gi0/1.\n'));
    const ctx = await open('zip', bridge, files);
    const acc = (value, scope) => enc(`format_version: 1\naccepted:\n  - value: ${value}\n    kind: hostname\n    scope: ${scope}\n    reason: lab interface name\n    accepted_by: Test Person\n    accepted_at: "2026-12-06T10:00:00Z"\n`);
    const cs = { reason: 'accept', files: [{ path: `${V10}/guard.yaml`, data: acc('Gi0/0', 'template.ttp') }, { path: `${V20}/guard.yaml`, data: acc('Gi0/1', 'notes.md') }], reads: [] };
    let refused = null;
    try {
        await ctx.session.save(cs);
    } catch (err) {
        refused = err;
    }
    assert.ok(refused instanceof steps.WriteRefusal, String(refused));
    assert.deepEqual(refused.refusal.versions, [V10, V11]);
    assert.match(refused.message, /templates\/1\.ttp/);
    assert.match(refused.message, /notes\.md/);
    const v = steps.refusalView(refused);
    assert.deepEqual(v.choices[0].options, { command_wide: [V10, V11] });
    await steps.answerRefusal(ctx, refused, v.choices[0], async () => true);
    const after = await ctx.session.readAll();
    assert.match(dec(after.get(`${CMD}/guard.yaml`)), /notes\.md/);
}));

test('a stale refusal: the reach grew while the dialog was open, so the confirmation is refused again and names the new version (#662 review B2)', withEngine(async (t, bridge) => {
    const files = fixture();
    files.set(`${CMD}/command.yaml`, enc(`${dec(files.get(`${CMD}/command.yaml`))}sensitive:\n  entries.interface: hostname\n`));
    const ctx = await open('folder', bridge, files);
    const m = `${V10}/manifest.yaml`;
    const weak = dec(ctx.files.get(m)).replace('entries.interface: hostname', 'entries.interface: none');
    let refused = null;
    try {
        await ctx.session.save({ reason: 'tags', files: [{ path: m, data: enc(weak) }], reads: [m] });
    } catch (err) {
        refused = err;
    }
    assert.deepEqual(refused.refusal.versions, [V11, V20]);
    // Meanwhile 3.0 is started from 1.1's list: it points at the command too.
    const add = await steps.addSample(ctx, steps.addSampleRequest(V10, { name: 'lab-3', text: '192.0.2.30 00:00:5e:00:53:09 Gi0/9\n', version: '3.0', how: 'asserted' }, ['lab-1']).options);
    assert.equal(add.status, 'added', add.error);
    await reread(ctx);
    // The old answer, confirmed: the engine sees 3.0 too and refuses.
    let again = null;
    try {
        await steps.answerRefusal(ctx, refused, steps.refusalView(refused).choices[0], async () => true);
    } catch (err) {
        again = err;
    }
    assert.ok(again instanceof steps.WriteRefusal, String(again));
    assert.ok(again.refusal.versions.includes('example-os/3-0/show-arp'), JSON.stringify(again.refusal));
    assert.doesNotMatch(dec((await ctx.session.readAll()).get(`${CMD}/command.yaml`)), /entries\.interface: none/);
}));

// ---- Hardware, approve by template, bundle export, add sample --------------

test('a sample\'s hardware is set through the engine, written to command.yaml, and changes no check', withEngine(async (t, bridge) => {
    const ctx = await open('folder', bridge);
    const before = await ctx.session.readAll();
    const r = await steps.setHardware(ctx, V11, 'lab-1', 'EX-9100-24');
    assert.equal(r.status, 'saved', r.error);
    const after = await ctx.session.readAll();
    const changed = [...after.keys()].filter(p => !before.has(p) || dec(before.get(p)) !== dec(after.get(p)));
    assert.deepEqual(changed, [`${CMD}/command.yaml`]);
    const load = await bridge.engineLoad(filesObject(after));
    const tree = Tree.build(load.result);
    assert.equal(Tree.sampleInfo(tree, V11, 'lab-1').hardware, 'EX-9100-24');
    assert.equal(Tree.sampleInfo(tree, V10, 'lab-1').hardware, 'EX-9000-48');
    const t1 = await bridge.engineTest(filesObject(before), {});
    const t2 = await bridge.engineTest(filesObject(after), {});
    assert.deepEqual(t2.result.summary, t1.result.summary);
    await reread(ctx);
    assert.equal((await steps.setHardware(ctx, V11, 'lab-1', 'EX-9100-24')).status, 'unchanged');
    assert.equal((await steps.setHardware(ctx, V11, 'nope', 'X')).status, 'error');
}));

test('approve by template: the dry run names every version that uses it; a development build refuses the write', withEngine(async (t, bridge) => {
    const ctx = await open('zip', bridge);
    let shown = null;
    const r = await steps.approveTemplate(ctx, `${CMD}/templates/1`, { accepted: '2026-12-06T10:00:00Z', confirm: async (res) => { shown = res; return true; } });
    assert.ok(shown);
    assert.equal(shown.passed, true);
    assert.deepEqual(shown.parsers.map(p => p.parser.path), [V10, V11]);
    // The test engine is a development build: it shows, never stamps.
    assert.equal(r.status, 'error');
    assert.match(r.error, /development build/);
    const cancelled = await steps.approveTemplate(ctx, `${CMD}/templates/1`, { accepted: '2026-12-06T10:00:00Z', confirm: async () => false });
    assert.equal(cancelled.status, 'cancelled');
}));

test('the schema bundle export: a dry run shows what it would date; record is opt-in, and a development build exports nothing', withEngine(async (t, bridge) => {
    const ctx = await open('folder', bridge);
    const before = await ctx.session.readAll();
    // #657: revision 2 is an incompatible change, which a person confirms
    // (bundle.labels lists it) before anything is exported.
    const unconfirmed = await steps.exportBundle(ctx, { platforms: ['example-os'], record: true, dryRun: true, now: '2026-12-06T12:00:00Z' });
    assert.equal(unconfirmed.status, 'error');
    assert.match(unconfirmed.error, /an incompatible change no one has confirmed/);
    const confirm = steps.unconfirmedLabels(unconfirmed.result).map(steps.labelKey);
    assert.equal(confirm.length, 1);
    // A hand-made confirmation is refused before the engine sees it
    // (#674): only the person's answer to a dry run confirms.
    const forged = await steps.exportBundle(ctx, { platforms: ['example-os'], record: true, dryRun: true, now: '2026-12-06T12:00:00Z', extra: { confirm_incompatible: confirm } });
    assert.equal(forged.status, 'error');
    assert.match(forged.error, /only from the person's answer in the export dialog/);
    // The engine refuses a lowering, in its words.
    const lower = await steps.exportBundle(ctx, { platforms: ['example-os'], record: true, dryRun: true, now: '2026-12-06T12:00:00Z', extra: steps.answerLabels(unconfirmed.result, { confirm: [], raise: { [confirm[0]]: 'compatible' } }) });
    assert.equal(lower.status, 'error');
    assert.ok((lower.result.bundle.problems || []).some(p => /may raise a class but never lower one/.test(p.message)), JSON.stringify(lower.result.bundle.problems));
    const extra = steps.answerLabels(unconfirmed.result, { confirm, raise: {} });
    // A confirmation names the date the export gives: a day later, the
    // revision is dated anew and unconfirmed again.
    const nextDay = await steps.exportBundle(ctx, { platforms: ['example-os'], record: true, dryRun: true, now: '2026-12-07T12:00:00Z', extra });
    assert.equal(nextDay.status, 'error');
    assert.notDeepEqual(steps.unconfirmedLabels(nextDay.result).map(steps.labelKey), confirm);
    const dry = await steps.exportBundle(ctx, { platforms: ['example-os'], record: true, dryRun: true, now: '2026-12-06T12:00:00Z', extra });
    assert.equal(dry.status, 'dry-run', dry.error);
    assert.equal(dry.result.bundle.passed, true);
    assert.equal(dry.result.bundle.publications.length, 2);
    const real = await steps.exportBundle(ctx, { platforms: ['example-os'], record: true, now: '2026-12-06T12:00:00Z', extra, reviewed: steps.labelsSignature(dry.result) });
    assert.equal(real.status, 'error');
    assert.match(real.error, /development build/);
    const after = await ctx.session.readAll();
    assert.equal(after.size, before.size);
    assert.equal(after.has(`${CMD}/schema.yaml`), false);
    // The engine's refusal, as it words it: a platform it hasn't.
    const bad = await steps.exportBundle(ctx, { platforms: ['no-such-os'], dryRun: true });
    assert.equal(bad.status, 'error');
    assert.ok(bad.error.length > 0);
}));

test('exportBundle writes only a command\'s schema.yaml, and only when record is on', async () => {
    const saved = [];
    const ctx = {
        files: new Map([['library.yaml', enc('x')]]),
        session: { save: async cs => { saved.push(cs); return { id: 1 }; } },
        engine: {
            engineExportBundle: async (files, o) => ({ error: '', result: { kind: 'bundle-export', file_name: 'b.zip', bundle: {}, recorded: [] }, files: o.record ? { [`${CMD}/schema.yaml`]: enc('revisions: {}\n') } : { 'library.yaml': enc('y') }, data: enc('zip') }),
        },
    };
    const off = await steps.exportBundle(ctx, { platforms: ['example-os'], record: false });
    assert.equal(off.status, 'error', 'a file without the opt-in');
    const on = await steps.exportBundle(ctx, { platforms: ['example-os'], record: true });
    assert.equal(on.status, 'exported');
    assert.deepEqual(saved.map(s => s.files.map(f => f.path)), [[`${CMD}/schema.yaml`]]);
    assert.deepEqual(saved[0].reads, ['library.yaml'], 'it reads the whole library, so it lands only on the library as exported');
});

test('Add sample for a new software version: based on the nearest version, or the one named; hardware recorded', withEngine(async (t, bridge) => {
    const ctx = await open('zip', bridge);
    const form = { name: 'lab-2', text: '192.0.2.20 00:00:5e:00:53:04 Gi0/4\n', version: '1.5', how: 'asserted', hardware: 'EX-9000-24' };
    const req = steps.addSampleRequest(V10, form, ['lab-1']);
    assert.equal(req.error, undefined);
    assert.equal(req.options.hardware, 'EX-9000-24');
    assert.equal('based_on' in req.options, false);
    const r = await steps.addSample(ctx, req.options);
    assert.equal(r.status, 'added', r.error);
    assert.equal(r.result.based_on, '1.1');
    assert.equal(r.result.parser, 'example-os/1-5/show-arp');
    assert.ok(r.result.tests.length > 0);
    const after = await ctx.session.readAll();
    assert.match(dec(after.get('example-os/versions/1-5.yaml')), /based_on: "?1\.1"?/);
    assert.match(dec(after.get(`${CMD}/command.yaml`)), /hardware: EX-9000-24/);

    const ctx2 = await open('zip', bridge);
    const named = steps.addSampleRequest(V10, Object.assign({}, form, { basedOn: '2.0' }), ['lab-1']);
    assert.equal(named.options.based_on, '2.0');
    const r2 = await steps.addSample(ctx2, named.options);
    assert.equal(r2.status, 'added', r2.error);
    assert.equal(r2.result.based_on, '2.0');
}));
