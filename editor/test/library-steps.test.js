// Tests for editor/js/key-store.js and editor/js/library-steps.js: the
// browser key store, and the person steps and ways out over the real engine
// (the built gottp.wasm, loaded by ./engine.js) and fakes of IndexedDB
// and the File System Access API. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const ls = require('../js/library-store.js');
const { KeyStore, MissingKeyError, KeyReuseRefused, sameOrigin } = require('../js/key-store.js');
const steps = require('../js/library-steps.js');
const { FakeDirectoryHandle, FakeIndexedDB } = require('./fakes.js');
const { engine } = require('./engine.js');

const enc = s => new TextEncoder().encode(s);
const dec = b => new TextDecoder().decode(b);

const ID = '0b7d3c1e-5a2f-4e8d-9c6b-3f1a2e4d5c6b';
const P = 'other-os/9-0/show-arp';
const ARP = 'example-os/1-2-3-a/show-interfaces-brief';
const KEY = '000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f';
const BY = 'Test Person';
const AT = '2026-12-03T10:00:00Z';
const MAC1 = '02:00:5e:10:00:01';

// An invented library: documentation-range addresses, and locally
// administered MACs (which the guard flags, so the export is blocked).
const LIBRARY = {
    'library.yaml': `format_version: 1\nid: ${ID}\nname: example-parsers\n`,
    'other-os/platform.yaml': 'platform: Other-OS\n',
    'other-os/versions/9-0.yaml': 'software_version: "9.0"\ncommands:\n  show-arp:\n    template: 1\n',
    'other-os/commands/show-arp/command.yaml': 'command: show arp\ncommand_stem: show-arp\nsamples:\n  9-0:\n    dist-1:\n      software_version: "9.0"\n      version_source: asserted\n',
    'other-os/commands/show-arp/templates.yaml': 'templates:\n  1:\n    provenance:\n      generator: human\n',
    'other-os/commands/show-arp/templates/1.ttp': '<group name="arp*">\n{{ ip | IP }} {{ mac | MAC }} {{ interface | re("Gi\\\\S+") }}\n</group>\n',
    'other-os/commands/show-arp/samples/9-0/dist-1.txt': `192.0.2.10 ${MAC1} Gi0/0\n198.51.100.20 02:00:5e:10:00:02 Gi0/1\n`,
    'other-os/commands/show-arp/expected/9-0/dist-1.json': `[{"arp": [{"interface": "Gi0/0", "ip": "192.0.2.10", "mac": "${MAC1}"}, {"interface": "Gi0/1", "ip": "198.51.100.20", "mac": "02:00:5e:10:00:02"}]}]\n`,
    'example-os/platform.yaml': 'platform: Example OS\n',
    'example-os/versions/1-2-3-a.yaml': 'software_version: 1.2(3)A\ncommands:\n  show-interfaces-brief:\n    template: 1\n',
    'example-os/commands/show-interfaces-brief/command.yaml': 'command: show interfaces brief\ncommand_stem: show-interfaces-brief\nsamples:\n  1-2-3-a:\n    edge-1:\n      software_version: 1.2(3)A\n      version_source: asserted\n',
    'example-os/commands/show-interfaces-brief/templates.yaml': 'templates:\n  1:\n    provenance:\n      generator: human\n',
    'example-os/commands/show-interfaces-brief/templates/1.ttp': '<group name="interfaces*">\n{{ name }} {{ ip | IP }} {{ status }}\n</group>\n',
    'example-os/commands/show-interfaces-brief/samples/1-2-3-a/edge-1.txt': 'Gi0/0 192.0.2.1 up\n',
};

// The library files of P (its command folder, by software version).
const PC = 'other-os/commands/show-arp';
const P_SAMPLE = `${PC}/samples/9-0/dist-1.txt`;
const P_EXPECTED = `${PC}/expected/9-0/dist-1.json`;

function libraryMap(extra = {}) {
    return new Map(Object.entries(Object.assign({}, LIBRARY, extra)).map(([p, s]) => [p, enc(s)]));
}

async function workingCopy(idb, files = libraryMap()) {
    const wc = await ls.WorkingCopyStore.open(idb, { dbName: 'wc-test' });
    await wc.replaceAll(files, { name: 'example.zip' });
    return wc;
}

/** context opens a session over store, as the editor's library mode does. */
async function context(store, eng, keys) {
    const session = new ls.LibrarySession(store);
    const files = await session.open();
    return { session, engine: eng, keys, files, libraryId: ID };
}

async function refreshed(ctx) {
    ctx.files = await ctx.session.readAll();
    return ctx;
}

function bytesHold(bytes, text) {
    return Buffer.from(bytes).includes(Buffer.from(text));
}

// ---- The key store ------------------------------------------------------

test('key store: a missing key fails loudly', async () => {
    const keys = await KeyStore.open(new FakeIndexedDB());
    assert.equal(await keys.getKey(ID), null);
    await assert.rejects(keys.requireKey(ID), err => err instanceof MissingKeyError && /no anonymizer key/.test(err.message));
});

test('key store: keeps a key, never replaces a different one', async () => {
    const keys = await KeyStore.open(new FakeIndexedDB());
    await keys.setKey(ID, KEY);
    assert.equal(await keys.requireKey(ID), KEY);
    await keys.setKey(ID, KEY); // the same key again is fine
    await assert.rejects(keys.setKey(ID, 'f'.repeat(64)), /different anonymizer key/);
    assert.equal(await keys.requireKey(ID), KEY);
    await assert.rejects(keys.setKey(ID, 'not a key'), /not an anonymizer key/);
    await assert.rejects(keys.getKey(''), /no id/);
});

test('key store: keys and originals live in their own database, never in the working copy', async () => {
    const idb = new FakeIndexedDB();
    const wc = await workingCopy(idb);
    const keys = await KeyStore.open(idb);
    await keys.setKey(ID, KEY);
    await keys.addRun(ID, { at: AT, what: 'test', mapping: [{ kind: 'mac', original: MAC1, fake: '02:aa:bb:cc:dd:ee' }], originals: { [P_SAMPLE]: enc(LIBRARY[P_SAMPLE]) } });
    // The working copy's database holds only library files and its state.
    assert.deepEqual(idb.keys('wc-test', 'files'), Object.keys(LIBRARY).sort());
    assert.deepEqual(idb.keys('wc-test', 'meta'), ['state']);
    for (const p of await wc.listFiles()) {
        assert.equal(bytesHold(await wc.readFile(p), KEY), false, `${p} holds the key`);
    }
    assert.deepEqual(idb.keys('gottp-anonymizer-keys', 'keys'), [ID]);
    const runs = await keys.runs(ID);
    assert.equal(runs.length, 1);
    assert.equal(runs[0].mapping[0].original, MAC1);
    assert.equal(dec(runs[0].originals[P_SAMPLE]), LIBRARY[P_SAMPLE]);
});

// ---- The steps over the real engine --------------------------------------

test('zip export: blocked, anonymized on the way out, the key and mapping stay out of the zip and the working copy', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const idb = new FakeIndexedDB();
    const wc = await workingCopy(idb);
    const keys = await KeyStore.open(idb);
    const ctx = await context(wc, bridge, keys);

    const blocked = await steps.exportZip(ctx);
    assert.equal(blocked.status, 'blocked');
    assert.ok(blocked.result.guard.findings.length > 0);
    for (const f of blocked.result.guard.findings) {
        assert.equal(f.preview.includes(MAC1), false, 'a preview holds the value');
    }

    // Anonymizing needs the key: a missing key fails loudly.
    await assert.rejects(steps.exportZip(ctx, { anonymize: true, by: BY, at: AT }), MissingKeyError);

    await keys.setKey(ID, KEY, await wc.origin());
    const out = await steps.exportZip(ctx, { anonymize: true, by: BY, at: AT });
    assert.equal(out.status, 'exported', JSON.stringify(out));
    assert.equal(out.result.anonymized, true);
    assert.equal(bytesHold(out.data, KEY), false, 'the zip holds the key');
    assert.equal(bytesHold(out.data, MAC1), false, 'the zip holds a real value');

    // The zip reads back through the engine, with the digest it names.
    const imp = await bridge.engineImportZip(out.data);
    assert.equal(imp.error, '');
    assert.equal(imp.result.digest, out.result.digest);
    for (const [p, b] of Object.entries(imp.files)) {
        assert.equal(bytesHold(b, KEY), false, `${p} holds the key`);
        assert.equal(bytesHold(b, MAC1), false, `${p} holds a real value`);
    }

    // The mapping went to the key store; the working copy is as it was
    // (an anonymized copy left), and not marked exported.
    const runs = await keys.runs(ID);
    assert.equal(runs.length, 1);
    assert.ok(runs[0].mapping.some(m => m.original === MAC1));
    for (const p of await wc.listFiles()) {
        assert.equal(bytesHold(await wc.readFile(p), KEY), false);
    }
    assert.equal(dec(await wc.readFile(P_SAMPLE)), LIBRARY[P_SAMPLE]);
    assert.deepEqual(idb.keys('wc-test', 'files'), Object.keys(LIBRARY).sort());
});

test('guard accept: each finding accepted, the export passes verbatim and marks the working copy exported', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const idb = new FakeIndexedDB();
    const wc = await workingCopy(idb);
    const ctx = await context(wc, bridge, await KeyStore.open(idb));
    for (const value of [MAC1, '02:00:5e:10:00:02']) {
        const sc = await steps.scan(ctx);
        const f = sc.result.findings.find(x => x.kind === 'mac');
        const r = await steps.accept(ctx, f, { value, reason: 'Invented for tests.', by: BY, at: AT, scope: 'library' });
        assert.equal(r.status, 'accepted', JSON.stringify(r));
        assert.deepEqual(r.files.map(x => x.path), ['guard.yaml']);
        await refreshed(ctx);
    }
    assert.equal((await steps.scan(ctx)).status, 'passed');
    const hist = await wc.history();
    assert.match(hist[hist.length - 1].reason, /^guard accept mac in /);
    await wc.replaceAll(ctx.files, { name: 'x.zip' }); // as if imported
    await ctx.session.save({ reason: 'edit', files: [{ path: 'README.md', data: enc('# x\n') }] });
    await refreshed(ctx);
    assert.equal(await wc.changedSinceExport(), true);
    const out = await steps.exportZip(ctx);
    assert.equal(out.status, 'exported');
    assert.equal(out.result.anonymized, false);
    assert.equal(await wc.changedSinceExport(), false);
    assert.match(out.fileName, /^example-parsers-[0-9a-f]{12}\.zip$/);
});

test('approve: the diff is shown first; cancelling or a development build writes nothing', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const dir = new FakeDirectoryHandle('lib');
    for (const [p, s] of Object.entries(LIBRARY)) {
        await dir.put(p, s);
    }
    dir.writes.length = 0;
    const ctx = await context(new ls.FolderStore(dir), bridge, null);
    let shown = null;
    const cancelled = await steps.approve(ctx, `${ARP}/samples/edge-1`, { accepted: AT, confirm: async (r) => { shown = r; return false; } });
    assert.equal(cancelled.status, 'cancelled');
    assert.equal(shown.kind, 'approve');
    assert.ok(shown.changes.some(c => c.path === 'example-os/commands/show-interfaces-brief/expected/1-2-3-a/edge-1.json' && c.status === 'new'));
    assert.deepEqual(dir.writes, []);

    // A gottp.wasm built without GOTTP_VERSION is a development build: it
    // shows the diff, and refuses to approve, as the gottp command does.
    const devel = await steps.approve(ctx, `${ARP}/samples/edge-1`, { accepted: AT, confirm: async () => true });
    assert.equal(devel.status, 'error');
    assert.match(devel.error, /development build/);
    assert.deepEqual(dir.writes, []);
});

test('approve: with a versioned engine, writes the files the diff showed as one change set, refusing if the parser changed', async (t) => {
    // A fake engine stands in for a release build: the bridge tests check
    // that the real one returns the engine's files.
    const idb = new FakeIndexedDB();
    const wc = await workingCopy(idb);
    const ctx = await context(wc, null, null);
    const approved = `[{"interfaces": []}]\n`;
    const result = { kind: 'approve', passed: true, changes: [{ path: `${ARP}/expected/edge-1.json`, status: 'new', data: approved }, { path: `${ARP}/manifest.yaml`, status: 'changed', data: 'm' }] };
    const calls = [];
    ctx.engine = {
        engineApprove: async (_files, o) => {
            calls.push(o);
            return o.dry_run
                ? { result, error: '', problems: [], files: null }
                : { result, error: '', problems: [], files: { [`${ARP}/expected/edge-1.json`]: enc(approved), [`${ARP}/manifest.yaml`]: enc('m') } };
        },
    };
    const r = await steps.approve(ctx, `${ARP}/samples/edge-1`, { accepted: AT, confirm: async () => true });
    assert.equal(r.status, 'approved');
    assert.deepEqual(calls.map(c => [c.dry_run, c.accepted]), [[true, AT], [false, AT]]);
    assert.equal(dec(await wc.readFile(`${ARP}/expected/edge-1.json`)), approved);
    const hist = await wc.history();
    assert.equal(hist[hist.length - 1].reason, `approve sample edge-1 of ${ARP}`);

    // The template changed since it was read: the approval is refused.
    const ctx2 = await context(wc, ctx.engine, null);
    const other = new ls.LibrarySession(wc);
    await other.open();
    await other.save({ reason: 'edit elsewhere', files: [{ path: 'example-os/commands/show-interfaces-brief/templates/1.ttp', data: enc('changed\n') }] });
    await assert.rejects(steps.approve(ctx2, ARP, { accepted: AT, confirm: async () => true }), ls.ConflictError);
});

test('anonymize in place: the originals and mapping go to the key store, the library gets the fakes', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const idb = new FakeIndexedDB();
    const wc = await workingCopy(idb);
    const keys = await KeyStore.open(idb);
    const ctx = await context(wc, bridge, keys);
    await assert.rejects(steps.anonymizeInPlace(ctx, [P], { by: BY, at: AT }), MissingKeyError);
    await keys.setKey(ID, KEY, await wc.origin());
    const r = await steps.anonymizeInPlace(ctx, [P], { by: BY, at: AT });
    assert.equal(r.status, 'anonymized', JSON.stringify(r));
    await refreshed(ctx);
    assert.equal(bytesHold(ctx.files.get(P_SAMPLE), MAC1), false);
    for (const [p, b] of ctx.files) {
        assert.equal(bytesHold(b, KEY), false, `${p} holds the key`);
    }
    const runs = await keys.runs(ID);
    assert.equal(runs.length, 1);
    assert.equal(dec(runs[0].originals[P_SAMPLE]), LIBRARY[P_SAMPLE]);
    assert.equal((await steps.scan(ctx, [P])).status, 'passed');
    // Never twice: the engine refuses a named, already-anonymized parser.
    const again = await steps.anonymizeInPlace(ctx, [P], { by: BY, at: AT });
    assert.equal(again.status, 'refused');
});

test('keys: new, export and import go through the engine, as gottp anonymize key does', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const keys = await KeyStore.open(new FakeIndexedDB());
    const ctx = { engine: bridge, keys, libraryId: ID };
    await assert.rejects(steps.exportKey(ctx), MissingKeyError);
    const k = await steps.newKey(ctx);
    assert.match(k, /^[0-9a-f]{64}$/);
    await assert.rejects(steps.newKey(ctx), /never replaced/);
    const file = await steps.exportKey(ctx);
    assert.equal(dec(file), `${k}\n`);

    const other = { engine: bridge, keys: await KeyStore.open(new FakeIndexedDB()), libraryId: ID };
    assert.equal(await steps.importKey(other, file), k);
    await assert.rejects(steps.importKey(other, enc('not a key\n')), /not an anonymizer key/);
    await assert.rejects(steps.importKey(other, enc(`${'f'.repeat(64)}\n`)), /different anonymizer key/);
});

test('new library: the engine writes library.yaml with a fresh id', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const a = await steps.newLibraryFiles(bridge, { name: 'lab parsers' });
    const b = await steps.newLibraryFiles(bridge, { name: 'lab parsers' });
    assert.equal(a.status, 'ok');
    assert.deepEqual([...a.files.keys()], ['library.yaml']);
    assert.match(dec(a.files.get('library.yaml')), /^format_version: 1\nid: [0-9a-f-]{36}\nname: lab parsers\n/);
    assert.notEqual(a.result.id, b.result.id);
    assert.equal((await steps.newLibraryFiles(bridge, { name: '' })).status, 'error');
});

// ---- The Generate panel's save -------------------------------------------

function generated(extra = {}) {
    return Object.assign({
        platform: 'Other-OS',
        software_version: '9.0',
        command: 'show ip arp',
        template: '<group name="arp">\n{{ ip }} {{ mac }}\n</group>\n',
        schema: null,
        provenance: { model_id: 'example-model', model_version: '1', generator_version: 'prompt-1' },
        samples: [{ name: 'lab-1', text: '192.0.2.1 02:00:00:aa:bb:cc\n' }],
        created: AT,
    }, extra);
}

test('Generate save: writes template, manifest and samples at the derived path, never expected/', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const dir = new FakeDirectoryHandle('lib');
    for (const [p, s] of Object.entries(LIBRARY)) {
        await dir.put(p, s);
    }
    dir.writes.length = 0;
    const ctx = await context(new ls.FolderStore(dir), bridge, null);
    let shownPath = null;
    const r = await steps.saveGenerated(ctx, generated(), { showPath: p => { shownPath = p; }, confirmReplace: async () => { throw new Error('asked to replace a new parser'); } });
    assert.equal(r.status, 'saved', JSON.stringify(r));
    assert.equal(shownPath, 'other-os/9-0/show-ip-arp');
    assert.deepEqual(dir.writes.sort(), ['command.yaml', 'samples/9-0/lab-1.txt', 'templates.yaml', 'templates/1.ttp'].map(f => `other-os/commands/show-ip-arp/${f}`).concat(['other-os/versions/9-0.yaml']));
    assert.equal(dir.writes.some(p => p.includes('/expected/')), false);
    const manifest = (await dir.get('other-os/commands/show-ip-arp/templates.yaml'));
    assert.match(manifest, /generator: model/);
    assert.match(manifest, /model_id: example-model/);
    assert.doesNotMatch(manifest, /gottp_version|accepted/);

    // Replacing asks first: no, and nothing is written.
    dir.writes.length = 0;
    await refreshed(ctx);
    let asked = null;
    const no = await steps.saveGenerated(ctx, generated({ command: 'show arp', samples: [{ name: 'lab-2', text: '192.0.2.7 02:00:00:aa:bb:dd Gi0/7\n' }] }), { confirmReplace: async (res) => { asked = res; return false; } });
    assert.equal(no.status, 'cancelled');
    assert.equal(asked.replaces, true);
    assert.equal(asked.previous.generator, 'human');
    assert.deepEqual(dir.writes, []);

    // Yes: the earlier provenance is recorded, and still no expected/.
    const yes = await steps.saveGenerated(ctx, generated({ command: 'show arp', samples: [{ name: 'lab-2', text: '192.0.2.7 02:00:00:aa:bb:dd Gi0/7\n' }] }), { confirmReplace: async () => true });
    assert.equal(yes.status, 'saved');
    assert.deepEqual(dir.writes.sort(), [`${PC}/command.yaml`, `${PC}/samples/9-0/lab-2.txt`, `${PC}/templates.yaml`, `${PC}/templates/1.ttp`]);
    const m2 = (await dir.get(`${PC}/templates.yaml`));
    assert.match(m2, /previous:\n\s+generator: human/);
    assert.equal((await dir.get(P_EXPECTED)), LIBRARY[P_EXPECTED]);
});

test('Generate save: refuses an engine answer holding expected/ or guard.yaml, writing nothing', async () => {
    const idb = new FakeIndexedDB();
    const wc = await workingCopy(idb);
    const ctx = await context(wc, null, null);
    for (const bad of [`${P}/expected/lab-1.json`, `${P}/guard.yaml`, 'other-os/9-0/elsewhere/template.ttp']) {
        ctx.engine = {
            engineSaveGenerated: async () => ({ result: { path: P, replaces: false }, error: '', problems: [], files: { [`${P}/template.ttp`]: enc('t'), [bad]: enc('{}') } }),
        };
        const r = await steps.saveGenerated(ctx, generated(), {});
        assert.equal(r.status, 'error');
        assert.match(r.error, /refusing to write/);
    }
    assert.deepEqual(await wc.history(), []);
});

// ---- Failure-report export: the block dialog's Accept --------------------

test('failure-report export: blocked, each finding accepted in its library file from the dialog, then exported', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const dialogs = require('../js/library-dialogs.js');
    // A stale approved output, so show-arp fails and has a failure report
    // carrying its MACs.
    const stale = LIBRARY[P_EXPECTED].replace('"Gi0/1"', '"Gi0/9"');
    const idb = new FakeIndexedDB();
    const wc = await workingCopy(idb, libraryMap({ [P_EXPECTED]: stale }));
    const ctx = await context(wc, bridge, await KeyStore.open(idb));
    // Each round, as a person would: the dialog's first finding, accepted
    // (a file acceptance covers the value in that file's part of the
    // report only).
    const rounds = [{ value: MAC1, scope: 'file' }, { value: '02:00:5e:10:00:02', scope: 'parser' }, { value: MAC1, scope: 'parser' }];
    for (const round of rounds) {
        const r = await steps.exportReports(ctx);
        assert.equal(r.status, 'blocked', JSON.stringify(r.result));
        const findings = r.result.guard.findings;
        assert.ok(findings.length > 0);
        for (const f of findings) {
            assert.ok(f.file.startsWith(`${PC}/`), `finding mapped to ${f.file}`);
            assert.ok(ctx.files.has(f.file), `${f.file} isn't a library file`);
            assert.equal(f.report.file, 'failure-reports.json');
        }
        // The dialog offers Accept and Leave only.
        const nodes = [];
        const el = (tag, attrs = {}, ...children) => {
            const n = { tag, attrs, value: attrs.value || '', checked: !!attrs.checked, children: children.filter(c => c !== null && c !== undefined), append(...cs) { this.children.push(...cs.filter(c => c !== null && c !== undefined)); }, addEventListener() {} };
            if (tag === 'select' && n.children.length > 0) {
                n.value = n.children[0].value;
            }
            nodes.push(n);
            return n;
        };
        const view = dialogs.blockView(el, r.result.guard, { what: 'the failure-report export', by: BY, anonymize: false });
        const choices = nodes.filter(n => n.tag === 'select' && n.children.some(o => o.value === 'leave'));
        for (const c of choices) {
            assert.deepEqual(c.children.map(o => o.value), ['leave', 'accept']);
        }
        assert.equal(nodes.some(n => n.attrs.name === 'lib-anon-mode'), false, 'a way to anonymize is offered');
        choices[0].value = 'accept';
        const inputs = nodes.filter(n => n.tag === 'input' && n.attrs.type === 'text');
        inputs[0].value = round.value;
        inputs[1].value = 'Invented for tests.';
        const scope = nodes.filter(n => n.tag === 'select' && n.children.some(o => o.value === 'file'))[0];
        scope.value = round.scope;
        const plan = view.read();
        assert.equal(plan.error, undefined, plan.error);
        assert.deepEqual(plan.anonymize, []);
        for (const a of plan.accepts) {
            const acc = await steps.accept(ctx, a.finding, { value: a.value, reason: a.reason, scope: a.scope, by: plan.by, at: AT });
            assert.equal(acc.status, 'accepted', JSON.stringify(acc));
            assert.deepEqual(acc.files.map(x => x.path), [`${PC}/guard.yaml`]);
            if (a.scope === 'file') {
                assert.match(dec(acc.files[0].data), new RegExp(`scope: ${a.finding.file.slice(PC.length + 1)}`));
            }
        }
        await refreshed(ctx);
    }
    const out = await steps.exportReports(ctx);
    assert.equal(out.status, 'exported', JSON.stringify(out.result));
    assert.equal(out.fileName, 'failure-reports.json');
    assert.ok(out.result.reports > 0);
});

// ---- Key reuse, anonymize reads, originals, way-out options ----------------

test('key store: a key records the library it is for; a bare key from before has none', async () => {
    const idb = new FakeIndexedDB();
    const keys = await KeyStore.open(idb);
    const folder = { kind: 'folder', name: 'lib' };
    await keys.setKey(ID, KEY, folder);
    assert.deepEqual(await keys.getEntry(ID), { key: KEY, origin: folder });
    assert.equal(sameOrigin(folder, { kind: 'folder', name: 'lib' }), true);
    assert.equal(sameOrigin(folder, { kind: 'folder', name: 'other' }), false);
    assert.equal(sameOrigin({ kind: 'working-copy', copy: 'a', zip: true }, { kind: 'working-copy', copy: 'b', zip: true }), false);
    assert.equal(sameOrigin(null, folder), false);
    const wc = { kind: 'working-copy', name: 'x.zip', copy: 'c1', zip: true };
    await keys.setOrigin(ID, wc);
    assert.deepEqual((await keys.getEntry(ID)).origin, wc);
    // A key kept as bare hex (before origins) reads back with no origin.
    const tx = keys.db.transaction(['keys'], 'readwrite');
    tx.objectStore('keys').put(KEY, 'legacy-id');
    await new Promise(r => { tx.oncomplete = r; });
    assert.deepEqual(await keys.getEntry('legacy-id'), { key: KEY, origin: null });
    assert.equal(await keys.getKey('legacy-id'), KEY);
});

test('key reuse: a key made for another library with the same id is used only after the person says yes', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const idb = new FakeIndexedDB();
    const wc = await workingCopy(idb);
    const keys = await KeyStore.open(idb);
    let ctx = await context(wc, bridge, keys);
    await steps.newKey(ctx);
    const mine = await wc.origin();
    assert.equal(sameOrigin((await keys.getEntry(ID)).origin, mine), true);
    // The same library: no question.
    let asked = 0;
    const ask = (answer) => async (info) => {
        asked++;
        assert.equal(info.id, ID);
        return answer;
    };
    const ok = await steps.exportZip(ctx, { anonymize: true, by: BY, at: AT, confirmKeyReuse: ask(true) });
    assert.equal(ok.status, 'exported');
    assert.equal(asked, 0);

    // Another zip with the same id (a crafted one, say) replaces the
    // working copy: anonymizing asks first, and no yes writes nothing.
    await wc.replaceAll(libraryMap(), { name: 'crafted.zip', zip: true });
    ctx = await context(wc, bridge, keys);
    const before = idb.keys('wc-test', 'files').length;
    await assert.rejects(steps.exportZip(ctx, { anonymize: true, by: BY, at: AT }), KeyReuseRefused);
    await assert.rejects(steps.exportZip(ctx, { anonymize: true, by: BY, at: AT, confirmKeyReuse: ask(false) }), KeyReuseRefused);
    await assert.rejects(steps.anonymizeInPlace(ctx, [P], { by: BY, at: AT, confirmKeyReuse: ask(false) }), KeyReuseRefused);
    await assert.rejects(steps.exportReports(ctx, { anonymize: true, by: BY, at: AT, confirmKeyReuse: ask(false) }), KeyReuseRefused);
    assert.equal(asked, 3);
    assert.equal(idb.keys('wc-test', 'files').length, before);
    assert.equal((await keys.runs(ID)).length, 1, 'a refused key reuse kept a run');
    // A yes uses the key and records this working copy as its library.
    const yes = await steps.exportZip(ctx, { anonymize: true, by: BY, at: AT, confirmKeyReuse: ask(true) });
    assert.equal(yes.status, 'exported');
    assert.equal(sameOrigin((await keys.getEntry(ID)).origin, await wc.origin()), true);
    assert.equal(sameOrigin(mine, await wc.origin()), false);
});

test('anonymize in place: refused when a file of the parser changed since it was read', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const idb = new FakeIndexedDB();
    const wc = await workingCopy(idb);
    const keys = await KeyStore.open(idb);
    await keys.setKey(ID, KEY, await wc.origin());
    const ctx = await context(wc, bridge, keys);
    // template.ttp changes on disk after the editor read it: the self-check
    // proved the old template, so nothing is written.
    const other = new ls.LibrarySession(wc);
    await other.open();
    const tmpl = LIBRARY[`${PC}/templates/1.ttp`].replace('{{ interface', '{{ port');
    await other.save({ reason: 'edit elsewhere', files: [{ path: `${PC}/templates/1.ttp`, data: enc(tmpl) }] });
    await assert.rejects(steps.anonymizeInPlace(ctx, [`${P}/samples/dist-1.txt`], { by: BY, at: AT }), ls.ConflictError);
    assert.equal(dec(await wc.readFile(P_SAMPLE)), LIBRARY[P_SAMPLE]);
});

test('originals: exported to a file of the person\'s own, or discarded for good', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const idb = new FakeIndexedDB();
    const wc = await workingCopy(idb);
    const keys = await KeyStore.open(idb);
    await keys.setKey(ID, KEY, await wc.origin());
    const ctx = await context(wc, bridge, keys);
    const r = await steps.anonymizeInPlace(ctx, [P], { by: BY, at: AT });
    assert.equal(r.status, 'anonymized', JSON.stringify(r));
    const out = await steps.exportOriginals(ctx);
    assert.equal(out.runs, 1);
    assert.equal(out.fileName, `anonymizer-originals-${ID}.json`);
    const doc = JSON.parse(dec(out.data));
    assert.equal(doc.kind, 'anonymizer-originals');
    assert.equal(doc.library_id, ID);
    assert.equal(Buffer.from(doc.runs[0].originals[P_SAMPLE], 'base64').toString(), LIBRARY[P_SAMPLE]);
    assert.ok(doc.runs[0].mapping.some(m => m.original === MAC1));
    assert.equal(bytesHold(out.data, KEY), false, 'the originals file holds the key');
    // Discarded, they are gone; the key stays.
    assert.equal(await steps.discardOriginals(ctx), 1);
    assert.deepEqual(await keys.runs(ID), []);
    assert.deepEqual(idb.keys('gottp-anonymizer-keys', 'runs'), []);
    assert.equal(await keys.getKey(ID), KEY);
    assert.equal((await steps.exportOriginals(ctx)).runs, 0);
});

test('way out: anonymizing on the way out, once chosen, stays chosen for the next run', () => {
    const plan = (extra) => Object.assign({ by: BY, mode: 'export', accepts: [], anonymize: [] }, extra);
    let o = steps.wayOutOptions({}, plan({ accepts: [{}] }));
    assert.deepEqual(o, {});
    o = steps.wayOutOptions(o, plan({ anonymize: [{}] }));
    assert.deepEqual(o, { anonymize: true, by: BY });
    // The next dialog only accepts: the re-run still anonymizes.
    o = steps.wayOutOptions(o, plan({ accepts: [{}], by: 'Other Person' }));
    assert.deepEqual(o, { anonymize: true, by: 'Other Person' });
    // In place doesn't start anonymizing on the way out.
    assert.deepEqual(steps.wayOutOptions({}, plan({ anonymize: [{}], mode: 'in-place' })), {});
});

test('Sample guard… with no export: the scan findings go to the dialog, and its plan to applyBlockChoices unchanged', async (t) => {
    const { bridge, skip } = await engine();
    if (!bridge) {
        t.skip(skip);
        return;
    }
    const ctx = await context(await workingCopy(new FakeIndexedDB()), bridge, null);
    let seen = null;
    const applied = [];
    const r = await steps.guardChoices(ctx, {
        choose: (guard) => {
            seen = guard;
            return { by: BY, mode: 'in-place', accepts: [], anonymize: [guard.findings[0]] };
        },
        apply: async (plan) => {
            applied.push(plan);
            return true;
        },
    });
    assert.equal(r.status, 'applied');
    assert.ok(seen.findings.length > 0);
    assert.ok(seen.findings.every(f => f.file.startsWith(`${PC}/`)), JSON.stringify(seen.findings));
    assert.equal(applied.length, 1);
    assert.equal(applied[0].mode, 'in-place');
    assert.deepEqual(applied[0].anonymize, [seen.findings[0]]);
    assert.equal(r.wayOut, null);

    // Only the paths asked for are scanned.
    const only = await steps.guardChoices(ctx, { paths: [`${P}/samples/dist-1.txt`], choose: (g) => {
        assert.ok(g.findings.every(f => f.file === `${P}/samples/dist-1.txt`), JSON.stringify(g.findings));
        return null;
    }, apply: async () => assert.fail('a cancelled dialog applied') });
    assert.equal(only.status, 'cancelled');

    // Anonymizing on the way out is kept for the next export.
    const out = await steps.guardChoices(ctx, { choose: (g) => ({ by: BY, mode: 'export', accepts: [], anonymize: [g.findings[0]] }), apply: async () => true });
    assert.deepEqual(out.wayOut, { anonymize: true, by: BY });

    // Nothing to choose: the dialog doesn't open.
    const clean = await steps.guardChoices(ctx, { paths: [`${ARP}/samples/edge-1.txt`], choose: () => assert.fail('opened with no finding'), apply: async () => assert.fail('applied') });
    assert.equal(clean.status, 'passed');
});
