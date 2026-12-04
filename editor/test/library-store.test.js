// Tests for editor/js/library-store.js, over fakes of the File System
// Access API and IndexedDB. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const ls = require('../js/library-store.js');
const { FakeDirectoryHandle, FakeIndexedDB } = require('./fakes.js');

const enc = s => new TextEncoder().encode(s);
const dec = b => new TextDecoder().decode(b);

const P = 'example-os/1-2-3-a/show-arp';
// An invented library: documentation-range addresses only.
const LIBRARY = {
    'library.yaml': 'format_version: 1\nid: 0b7d3c1e-5a2f-4e8d-9c6b-3f1a2e4d5c6b\nname: example-parsers\n',
    'example-os/platform.yaml': 'platform: Example OS\n',
    [`${P}/manifest.yaml`]: 'format_version: 1\nplatform: Example OS\n',
    [`${P}/template.ttp`]: '<group name="arp*">\n{{ ip | IP }} {{ mac | MAC }}\n</group>\n',
    [`${P}/samples/core-1.txt`]: '192.0.2.10 02:00:5e:10:00:01\n',
    [`${P}/expected/core-1.json`]: '[{"arp": [{"ip": "192.0.2.10", "mac": "02:00:5e:10:00:01"}]}]\n',
    'README.md': '# example-parsers\n',
};

async function folderLibrary() {
    const dir = new FakeDirectoryHandle('example-parsers');
    for (const [p, s] of Object.entries(LIBRARY)) {
        await dir.put(p, s);
    }
    // The person's own files: never read as library files, never written.
    await dir.put('.git/HEAD', 'ref: refs/heads/main\n');
    await dir.put('.gitignore', '*.zip\n');
    dir.writes.length = 0;
    return dir;
}

const fixedNow = () => '2026-12-02T10:00:00.000Z';

function libraryMap() {
    return new Map(Object.entries(LIBRARY).map(([p, s]) => [p, enc(s)]));
}

async function workingCopy(idb = new FakeIndexedDB(), dbName = 'wc-test') {
    return ls.WorkingCopyStore.open(idb, { dbName, now: fixedNow });
}

// Both stores, through the one interface.
const stores = {
    folder: async () => {
        const dir = await folderLibrary();
        return { store: new ls.FolderStore(dir, { now: fixedNow }), touch: (p, s) => dir.put(p, s), dir };
    },
    zip: async () => {
        const store = await workingCopy();
        await store.replaceAll(libraryMap(), { name: 'example-parsers-0123456789ab.zip' });
        // Another tab editing the same working copy.
        const touch = async (p, s) => {
            await store.writeChangeSet({ reason: 'other tab', files: [{ path: p, data: enc(s) }] });
        };
        return { store, touch };
    },
};

test('isLibraryPath allows library files only', () => {
    for (const p of ['library.yaml', `${P}/template.ttp`, 'README.md', 'a/b-c_d.e']) {
        assert.equal(ls.isLibraryPath(p), true, p);
    }
    for (const p of ['', '/library.yaml', '../x', 'a/../b', 'a//b', './a', '.git/config', 'a/.editor-state.json', '.gottp', 'a\\b', 'a/', null]) {
        assert.equal(ls.isLibraryPath(p), false, String(p));
    }
});

for (const [kind, make] of Object.entries(stores)) {
    test(`${kind}: open reads the library files and nothing else`, async () => {
        const { store } = await make();
        assert.equal(store.kind, kind);
        const files = await new ls.LibrarySession(store).open();
        assert.deepEqual([...files.keys()], Object.keys(LIBRARY).sort());
        assert.equal(dec(files.get(`${P}/template.ttp`)), LIBRARY[`${P}/template.ttp`]);
    });

    test(`${kind}: a save is one named change set`, async () => {
        const { store } = await make();
        const s = new ls.LibrarySession(store);
        await s.open();
        const rec = await s.save({
            reason: `edit template of ${P}`,
            files: [
                { path: `${P}/template.ttp`, data: '<group name="arp*">\n{{ ip | IP }} {{ mac | MAC }} {{ intf | WORD }}\n</group>\n' },
                { path: `${P}/samples/core-1.txt`, data: enc('192.0.2.10 02:00:5e:10:00:01 Gi0/0\n') },
            ],
        });
        assert.deepEqual(rec, {
            reason: `edit template of ${P}`,
            paths: [`${P}/samples/core-1.txt`, `${P}/template.ttp`],
            deleted: [],
            at: '2026-12-02T10:00:00.000Z',
        });
        const history = await store.history();
        assert.deepEqual(history[history.length - 1], rec);
        assert.match(dec(await store.readFile(`${P}/template.ttp`)), /intf/);
        // The saved state is the new baseline: saving again doesn't conflict.
        await s.save({ reason: 'again', files: [{ path: `${P}/template.ttp`, data: 'x\n' }] });
        assert.equal(dec(await store.readFile(`${P}/template.ttp`)), 'x\n');
    });

    test(`${kind}: save refuses a file changed since it was read and writes nothing`, async () => {
        const { store, touch } = await make();
        const s = new ls.LibrarySession(store);
        await s.open();
        await touch(`${P}/template.ttp`, 'changed by the gottp command\n');
        const before = (await store.history()).length;
        await assert.rejects(
            s.save({
                reason: 'edit',
                files: [
                    { path: `${P}/manifest.yaml`, data: 'mine\n' },
                    { path: `${P}/template.ttp`, data: 'mine\n' },
                ],
            }),
            err => err instanceof ls.ConflictError && err.paths.length === 1 && err.paths[0] === `${P}/template.ttp`,
        );
        assert.equal(dec(await store.readFile(`${P}/template.ttp`)), 'changed by the gottp command\n');
        assert.equal(dec(await store.readFile(`${P}/manifest.yaml`)), LIBRARY[`${P}/manifest.yaml`], 'no file of a refused change set is written');
        assert.equal((await store.history()).length, before);
        // Reloading takes the new contents; the save then goes through.
        const files = await s.reload();
        assert.equal(dec(files.get(`${P}/template.ttp`)), 'changed by the gottp command\n');
        await s.save({ reason: 'edit', files: [{ path: `${P}/template.ttp`, data: 'mine\n' }] });
        assert.equal(dec(await store.readFile(`${P}/template.ttp`)), 'mine\n');
    });

    test(`${kind}: save refuses a file created or removed since it was read`, async () => {
        const { store, touch } = await make();
        const s = new ls.LibrarySession(store);
        await s.open();
        await touch(`${P}/samples/core-2.txt`, 'someone else\n');
        await assert.rejects(
            s.save({ reason: 'add sample', files: [{ path: `${P}/samples/core-2.txt`, data: 'mine\n' }] }),
            ls.ConflictError,
        );
        await s.save({ reason: 'remove sample', files: [{ path: `${P}/samples/core-1.txt`, data: null }] });
        assert.equal(await store.readFile(`${P}/samples/core-1.txt`), null);
        assert.deepEqual((await store.history()).at(-1).deleted, [`${P}/samples/core-1.txt`]);
    });

    test(`${kind}: rescan reports what changed since it was read`, async () => {
        const { store, touch } = await make();
        const s = new ls.LibrarySession(store);
        await s.open();
        assert.deepEqual(await s.rescan(), { changed: [], added: [], removed: [] });
        await touch(`${P}/template.ttp`, 'edited elsewhere\n');
        await touch(`${P}/samples/core-2.txt`, 'new\n');
        assert.deepEqual(await s.rescan(), { changed: [`${P}/template.ttp`], added: [`${P}/samples/core-2.txt`], removed: [] });
        // rescan records nothing: a save of the changed file still conflicts.
        await assert.rejects(s.save({ reason: 'edit', files: [{ path: `${P}/template.ttp`, data: 'x' }] }), ls.ConflictError);
    });

    test(`${kind}: a reload keeps the read hashes of files with unsaved edits`, async () => {
        const { store, touch } = await make();
        const s = new ls.LibrarySession(store);
        await s.open();
        await touch(`${P}/template.ttp`, 'edited elsewhere\n');
        await touch(`${P}/manifest.yaml`, 'edited elsewhere\n');
        // The person has unsaved edits of the template, not of the manifest.
        const files = await s.reload([`${P}/template.ttp`]);
        assert.equal(dec(files.get(`${P}/template.ttp`)), 'edited elsewhere\n');
        await assert.rejects(s.save({ reason: 'edit', files: [{ path: `${P}/template.ttp`, data: 'mine\n' }] }), ls.ConflictError);
        await s.save({ reason: 'edit', files: [{ path: `${P}/manifest.yaml`, data: 'mine\n' }] });
        assert.deepEqual(await s.rescan(), { changed: [`${P}/template.ttp`], added: [], removed: [] });
    });

    test(`${kind}: only library files are ever written`, async () => {
        const { store } = await make();
        const s = new ls.LibrarySession(store);
        await s.open();
        for (const path of ['.gottp/editor-state.json', `${P}/.cache`, '../outside.txt', '/abs.txt', `${P}/../../x`]) {
            await assert.rejects(s.save({ reason: 'bad', files: [{ path, data: 'x' }] }), ls.StoreError, path);
        }
        await assert.rejects(s.save({ reason: '  ', files: [{ path: `${P}/template.ttp`, data: 'x' }] }), /reason/);
        await assert.rejects(s.save({ reason: 'empty', files: [] }), /at least one file/);
        await assert.rejects(s.save({ reason: 'dup', files: [{ path: 'library.yaml', data: 'a' }, { path: 'library.yaml', data: 'b' }] }), /twice/);
        await s.save({ reason: 'edit', files: [{ path: `${P}/template.ttp`, data: 'x' }] });
        const listed = await store.listFiles();
        assert.deepEqual(listed, Object.keys(LIBRARY).sort());
        assert.ok(listed.every(ls.isLibraryPath));
    });
}

test('folder: writes touch only the change set\'s files, and keep the person\'s dotfiles', async () => {
    const dir = await folderLibrary();
    const s = new ls.LibrarySession(new ls.FolderStore(dir, { now: fixedNow }));
    await s.open();
    await s.rescan();
    assert.deepEqual(dir.writes, [], 'opening and rescanning write nothing');
    await s.save({ reason: 'edit', files: [{ path: `${P}/template.ttp`, data: 'x\n' }, { path: `${P}/samples/core-9.txt`, data: 'y\n' }] });
    assert.deepEqual(dir.writes, [`${P}/samples/core-9.txt`, `${P}/template.ttp`]);
    assert.deepEqual(dir.allFiles(), [...Object.keys(LIBRARY), '.git/HEAD', '.gitignore', `${P}/samples/core-9.txt`].sort());
    assert.equal(await dir.get('.git/HEAD'), 'ref: refs/heads/main\n');
    assert.equal(await dir.get(`${P}/template.ttp`), 'x\n', 'the exact bytes given, nothing added');
});

test('zip: the working copy survives a reload', async () => {
    const idb = new FakeIndexedDB();
    const first = await workingCopy(idb);
    assert.equal(await first.hasLibrary(), false);
    await first.replaceAll(libraryMap(), { name: 'example-parsers-0123456789ab.zip' });
    const s1 = new ls.LibrarySession(first);
    await s1.open();
    await s1.save({ reason: `edit template of ${P}`, files: [{ path: `${P}/template.ttp`, data: 'saved before reload\n' }] });

    // A reload: a new store over the same browser storage.
    const second = await workingCopy(idb);
    assert.equal(await second.hasLibrary(), true);
    const files = await new ls.LibrarySession(second).open();
    assert.equal(dec(files.get(`${P}/template.ttp`)), 'saved before reload\n');
    assert.deepEqual((await second.history()).map(r => r.reason), [`edit template of ${P}`]);
    const st = await second.status();
    assert.equal(st.kind, 'zip');
    assert.equal(st.label, 'Working copy: example-parsers-0123456789ab.zip');

    // The files store holds the library's files only; the working copy's
    // own state is kept apart.
    assert.deepEqual(idb.keys('wc-test', 'files'), Object.keys(LIBRARY).sort());
    assert.deepEqual(idb.keys('wc-test', 'meta'), ['state']);

    await second.clear();
    assert.equal(await (await workingCopy(idb)).hasLibrary(), false);
});

test('zip: "changed since last export"', async () => {
    const store = await workingCopy();
    await store.replaceAll(libraryMap(), { name: 'example.zip' });
    assert.equal(await store.changedSinceExport(), false, 'a fresh import is the zip it came from');
    assert.equal((await store.status()).changedSinceExport, false);
    // Until the first export, the badge compares with the import.
    assert.deepEqual(ls.badgeOf(await store.status()), {
        text: 'Working copy: example.zip · unchanged since import',
        title: 'Zip mode: the working copy is kept in this browser until you export it',
    });

    const s = new ls.LibrarySession(store);
    await s.open();
    await s.save({ reason: 'edit', files: [{ path: `${P}/template.ttp`, data: 'x\n' }] });
    assert.equal(await store.changedSinceExport(), true);
    assert.equal((await store.status()).changedSinceExport, true);

    // Back to the exported bytes: unchanged again.
    await s.save({ reason: 'undo', files: [{ path: `${P}/template.ttp`, data: LIBRARY[`${P}/template.ttp`] }] });
    assert.equal(await store.changedSinceExport(), false);

    // A new file, then an export.
    await s.save({ reason: 'add', files: [{ path: `${P}/samples/core-2.txt`, data: 'y\n' }] });
    assert.equal(await store.changedSinceExport(), true);
    assert.equal((await store.status()).detail, 'changed since import');
    await store.markExported();
    assert.equal(await store.changedSinceExport(), false);
    assert.equal((await store.status()).detail, 'unchanged since last export');
    await s.save({ reason: 'remove', files: [{ path: `${P}/samples/core-2.txt`, data: null }] });
    assert.equal(await store.changedSinceExport(), true);
    assert.equal((await store.status()).detail, 'changed since last export');
});

test('zip: a working copy only takes library files', async () => {
    const store = await workingCopy();
    const bad = libraryMap();
    bad.set('.editor/state.json', enc('{}'));
    await assert.rejects(store.replaceAll(bad), ls.StoreError);
    assert.equal(await store.hasLibrary(), false, 'nothing was imported');
    await assert.rejects(store.writeChangeSet(ls.normalizeChangeSet({ reason: 'x', files: [{ path: 'library.yaml', data: 'x' }] })), /no working copy/);
});

test('hashBytes is SHA-256', async () => {
    assert.equal(await ls.hashBytes(enc('')), 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855');
    assert.equal(await ls.hashBytes('abc'), 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
});

// Two tabs on one working copy save the same file at the same time: each
// session read the same bytes, and their steps interleave (both hash, both
// open their transaction). IndexedDB runs the two readwrite transactions
// one after the other, and the check is inside each, so exactly one wins.
test('zip: two sessions saving the same file at once: one saves, one conflicts', async () => {
    const idb = new FakeIndexedDB();
    const first = await workingCopy(idb);
    await first.replaceAll(libraryMap(), { name: 'example.zip' });
    const second = await workingCopy(idb);
    const a = new ls.LibrarySession(first);
    const b = new ls.LibrarySession(second);
    await a.open();
    await b.open();
    const path = `${P}/template.ttp`;
    const results = await Promise.allSettled([
        a.save({ reason: 'tab a', files: [{ path, data: 'from a\n' }] }),
        b.save({ reason: 'tab b', files: [{ path, data: 'from b\n' }] }),
    ]);
    const ok = results.filter(r => r.status === 'fulfilled');
    const refused = results.filter(r => r.status === 'rejected');
    assert.equal(ok.length, 1, 'exactly one save goes through');
    assert.equal(refused.length, 1);
    assert.ok(refused[0].reason instanceof ls.ConflictError, String(refused[0].reason));
    assert.deepEqual(refused[0].reason.paths, [path]);
    const winner = ok[0].value.reason === 'tab a' ? 'from a\n' : 'from b\n';
    assert.equal(dec(await first.readFile(path)), winner);
    assert.deepEqual((await first.history()).map(r => r.reason), [ok[0].value.reason]);
});

test('fake IndexedDB runs overlapping readwrite transactions one after another', async () => {
    const store = await workingCopy();
    await store.replaceAll(libraryMap(), { name: 'example.zip' });
    const order = [];
    const t1 = store.db.transaction(['files'], 'readwrite');
    const t2 = store.db.transaction(['files'], 'readwrite');
    const r1 = t1.objectStore('files').get('library.yaml');
    r1.onsuccess = () => {
        order.push('t1 read');
        t1.objectStore('files').put(enc('one'), 'library.yaml');
    };
    const r2 = t2.objectStore('files').get('library.yaml');
    r2.onsuccess = () => order.push(`t2 read ${dec(r2.result)}`);
    await Promise.all([new Promise(r => { t1.oncomplete = r; }), new Promise(r => { t2.oncomplete = r; })]);
    assert.deepEqual(order, ['t1 read', 't2 read one'], 't2 starts after t1 commits and sees its write');
});

// An Add sample change set (#536): the manifest (replaced), and a new
// sample and its version evidence in a folder that doesn't exist yet.
function addSampleChangeSet() {
    return {
        reason: 'add sample edge-2',
        files: [
            { path: `${P}/manifest.yaml`, data: 'format_version: 1\nplatform: Example OS\nsamples: [edge-2]\n' },
            { path: `${P}/samples/edge-2.txt`, data: '198.51.100.7 02:00:5e:10:00:02\n' },
            { path: `${P}/evidence/edge-2-version.txt`, data: 'Example OS 1.2.3a\n' },
        ],
        reads: [`${P}/template.ttp`],
    };
}

test('folder: a change set writes every other file first and manifest.yaml last (#536)', async () => {
    const dir = await folderLibrary();
    const s = new ls.LibrarySession(new ls.FolderStore(dir, { now: fixedNow }));
    await s.open();
    const record = await s.save({
        reason: 'two parsers',
        files: [
            { path: 'example-os/1-2-3-a/show-version/manifest.yaml', data: 'format_version: 1\n' },
            { path: 'example-os/1-2-3-a/show-version/template.ttp', data: 'x\n' },
            ...addSampleChangeSet().files,
            { path: 'example-os/platform.yaml', data: 'platform: Example OS\n# edited\n' },
        ],
    });
    assert.deepEqual(dir.writes, [
        `${P}/evidence/edge-2-version.txt`,
        `${P}/samples/edge-2.txt`,
        'example-os/1-2-3-a/show-version/template.ttp',
        'example-os/platform.yaml',
        `${P}/manifest.yaml`,
        'example-os/1-2-3-a/show-version/manifest.yaml',
    ]);
    assert.deepEqual(record.paths, dir.writes, 'the record lists the files in the order written');
    // normalizeChangeSet gives every store the same order.
    assert.deepEqual(ls.normalizeChangeSet(addSampleChangeSet()).files.map(f => f.path), [
        `${P}/evidence/edge-2-version.txt`, `${P}/samples/edge-2.txt`, `${P}/manifest.yaml`,
    ]);
});

test('folder: a write that fails at any point of a change set puts the library back as it was (#536)', async () => {
    const order = ls.normalizeChangeSet(addSampleChangeSet()).files.map(f => f.path);
    for (const hook of ['createWritable', 'close']) {
        for (const failing of order) {
            const what = `${hook} of ${failing}`;
            const dir = await folderLibrary();
            const before = dir.snapshot();
            const store = new ls.FolderStore(dir, { now: fixedNow });
            const s = new ls.LibrarySession(store);
            await s.open();
            dir.failures[hook].add(failing);
            const err = await s.save(addSampleChangeSet()).then(() => null, e => e);
            assert.ok(err instanceof ls.WriteFailedError, `${what}: ${err}`);
            assert.ok(!(err instanceof ls.PartialWriteError), what);
            assert.deepEqual(err.failed.map(f => f.path), [failing], what);
            assert.match(err.message, /^nothing was saved: /, what);
            assert.ok(err.message.includes(failing), what);
            assert.deepEqual(dir.snapshot(), before, `${what}: the library on disk is as it was`);
            assert.deepEqual(await store.history(), [], `${what}: no change set recorded`);
            // Nothing was recorded as saved: the same save works once the
            // disk does, with no conflict.
            dir.failures[hook].clear();
            await s.save(addSampleChangeSet());
            assert.equal(await dir.get(`${P}/samples/edge-2.txt`), '198.51.100.7 02:00:5e:10:00:02\n', what);
        }
    }
});

test('folder: a failed save restores the bytes of each file it had replaced (#536)', async () => {
    const dir = await folderLibrary();
    const before = dir.snapshot();
    const s = new ls.LibrarySession(new ls.FolderStore(dir, { now: fixedNow }));
    await s.open();
    // A Save of the template and a sample, then the manifest fails.
    dir.failures.close.add(`${P}/manifest.yaml`);
    const err = await s.save({
        reason: 'edit',
        files: [
            { path: `${P}/manifest.yaml`, data: 'mine\n' },
            { path: `${P}/template.ttp`, data: 'mine\n' },
            { path: `${P}/samples/core-1.txt`, data: 'mine\n' },
        ],
    }).then(() => null, e => e);
    assert.ok(err instanceof ls.WriteFailedError, String(err));
    assert.deepEqual(dir.snapshot(), before);
    assert.equal(await dir.get(`${P}/template.ttp`), LIBRARY[`${P}/template.ttp`]);
});

test('folder: a failed save that can\'t be put back says which files it left changed (#536)', async () => {
    const dir = await folderLibrary();
    const s = new ls.LibrarySession(new ls.FolderStore(dir, { now: fixedNow }));
    await s.open();
    dir.failures.close.add(`${P}/manifest.yaml`);
    dir.failures.removeEntry.add(`${P}/samples/edge-2.txt`);
    const err = await s.save(addSampleChangeSet()).then(() => null, e => e);
    assert.ok(err instanceof ls.PartialWriteError, String(err));
    // The evidence was removed again; the sample couldn't be.
    assert.deepEqual(err.written, [`${P}/samples/edge-2.txt`]);
    assert.deepEqual(err.failed.map(f => f.path), [`${P}/manifest.yaml`]);
    assert.match(err.message, /couldn't be put back/);
    assert.equal(await dir.get(`${P}/manifest.yaml`), LIBRARY[`${P}/manifest.yaml`], 'the manifest never names the sample');
    assert.ok(!dir.allFiles().includes(`${P}/evidence/edge-2-version.txt`));
    assert.ok(!dir.snapshot().dirs.includes(`${P}/evidence`), 'the folder made for it is gone too');
    // The file left behind is recorded as saved: saving it again is no conflict.
    dir.failures.close.clear();
    dir.failures.removeEntry.clear();
    await s.save(addSampleChangeSet());
    assert.match(await dir.get(`${P}/manifest.yaml`), /edge-2/);
    assert.deepEqual((await s.store.history()).map(r => r.paths), [
        [`${P}/samples/edge-2.txt`],
        ls.normalizeChangeSet(addSampleChangeSet()).files.map(f => f.path),
    ]);
});

test('folder: a new file whose write and removal both fail is recorded as it is on disk: the next save is no conflict (#541)', async () => {
    const dir = await folderLibrary();
    const s = new ls.LibrarySession(new ls.FolderStore(dir, { now: fixedNow }));
    await s.open();
    // The sample's file is made, its write fails, and it can't be removed:
    // it stays (empty) though it was never written.
    dir.failures.close.add(`${P}/samples/edge-2.txt`);
    dir.failures.removeEntry.add(`${P}/samples/edge-2.txt`);
    const err = await s.save(addSampleChangeSet()).then(() => null, e => e);
    assert.ok(err instanceof ls.PartialWriteError, String(err));
    assert.deepEqual(err.written, []);
    assert.deepEqual(err.unrestored.map(u => u.path), [`${P}/samples/edge-2.txt`]);
    assert.ok(dir.allFiles().includes(`${P}/samples/edge-2.txt`), 'the file is still there');
    dir.failures.close.clear();
    dir.failures.removeEntry.clear();
    await s.save(addSampleChangeSet());
    assert.equal(await dir.get(`${P}/samples/edge-2.txt`), '198.51.100.7 02:00:5e:10:00:02\n');
});

test('folder: a failed save puts back a leading BOM byte for byte (#541)', async () => {
    const dir = await folderLibrary();
    const bom = new Uint8Array([0xef, 0xbb, 0xbf, ...new TextEncoder().encode(LIBRARY[`${P}/template.ttp`])]);
    await dir.put(`${P}/template.ttp`, bom);
    const before = dir.snapshot();
    const s = new ls.LibrarySession(new ls.FolderStore(dir, { now: fixedNow }));
    await s.open();
    dir.failures.close.add(`${P}/manifest.yaml`);
    const err = await s.save({
        reason: 'edit',
        files: [
            { path: `${P}/manifest.yaml`, data: 'mine\n' },
            { path: `${P}/template.ttp`, data: LIBRARY[`${P}/template.ttp`] }, // the same text, no BOM
        ],
    }).then(() => null, e => e);
    assert.ok(err instanceof ls.WriteFailedError, String(err));
    assert.deepEqual(dir.snapshot(), before, 'the BOM is back');
});

test('fakes: snapshot compares raw bytes, so a dropped BOM shows', async () => {
    const a = new FakeDirectoryHandle('a');
    const b = new FakeDirectoryHandle('b');
    await a.put('x.txt', new Uint8Array([0xef, 0xbb, 0xbf, 0x78]));
    await b.put('x.txt', 'x');
    assert.notDeepEqual(a.snapshot(), b.snapshot());
});

test('folder: a failed delete puts the deleted files back (#536)', async () => {
    const dir = await folderLibrary();
    const before = dir.snapshot();
    const s = new ls.LibrarySession(new ls.FolderStore(dir, { now: fixedNow }));
    await s.open();
    // The manifest is written first, then the deletes: the second fails.
    dir.failures.removeEntry.add(`${P}/samples/core-1.txt`);
    const err = await s.save({
        reason: 'drop a sample',
        files: [
            { path: `${P}/manifest.yaml`, data: 'mine\n' },
            { path: `${P}/samples/core-1.txt`, data: null },
            { path: `${P}/expected/core-1.json`, data: null },
        ],
    }).then(() => null, e => e);
    assert.ok(err instanceof ls.WriteFailedError, String(err));
    assert.deepEqual(err.failed.map(f => f.path), [`${P}/samples/core-1.txt`]);
    assert.deepEqual(dir.snapshot(), before);
});

test('folder: ensureWritable asks for write access', async () => {
    const dir = await folderLibrary();
    const store = new ls.FolderStore(dir);
    await store.ensureWritable(); // no permission API: nothing to ask
    dir.requestPermission = async () => 'denied';
    await assert.rejects(store.ensureWritable(), /no permission/);
    dir.requestPermission = async () => 'granted';
    await store.ensureWritable();
    assert.deepEqual(ls.badgeOf(await store.status()), { text: 'Folder: example-parsers', title: 'Folder mode: saves go straight to disk' });
});

/**
 * MemoryStore is a minimal third store, written against the store interface
 * alone: the session, the badge and saving need nothing else from it.
 */
class MemoryStore {
    constructor(files) {
        this.kind = 'memory';
        this.files = new Map([...files].map(([p, b]) => [p, b.slice()]));
        this.log = [];
    }

    async listFiles() {
        return [...this.files.keys()].sort();
    }

    async readFile(path) {
        return this.files.has(path) ? this.files.get(path).slice() : null;
    }

    async writeChangeSet(cs, expected) {
        const conflicts = expected ? await ls.checkExpected(this, expected) : [];
        if (conflicts.length) {
            throw new ls.ConflictError(conflicts);
        }
        for (const f of cs.files) {
            if (f.data === null) {
                this.files.delete(f.path);
            } else {
                this.files.set(f.path, f.data.slice());
            }
        }
        this.log.push({ reason: cs.reason, paths: cs.files.map(f => f.path), deleted: [], at: fixedNow() });
    }

    async history() {
        return this.log.slice();
    }

    async status() {
        return { kind: this.kind, label: 'Memory: test', detail: `${this.log.length} saves` };
    }
}

test('a third store needs only the store interface', async () => {
    const store = new MemoryStore(libraryMap());
    const s = new ls.LibrarySession(store);
    const files = await s.open();
    assert.deepEqual([...files.keys()], Object.keys(LIBRARY).sort());
    const rec = await s.save({ reason: 'edit', files: [{ path: `${P}/template.ttp`, data: 'x\n' }] });
    assert.equal(rec.reason, 'edit');
    store.files.set(`${P}/template.ttp`, enc('elsewhere\n'));
    await assert.rejects(s.save({ reason: 'edit', files: [{ path: `${P}/template.ttp`, data: 'y\n' }] }), ls.ConflictError);
    assert.deepEqual(await s.rescan(), { changed: [`${P}/template.ttp`], added: [], removed: [] });
    assert.deepEqual(ls.badgeOf(await store.status()), { text: 'Memory: test · 1 saves', title: '' });
});

// The gottp command's library write lock (.gottp.lock at the library's
// top): a folder save is refused while it is there, naming who holds it,
// and writes nothing. The editor checks the lock but can't take it.
test('folder: a save is refused while the gottp command holds the write lock', async () => {
    const dir = await folderLibrary();
    const store = new ls.FolderStore(dir, { now: fixedNow });
    const s = new ls.LibrarySession(store);
    await s.open();
    await dir.put('.gottp.lock', '# gottp holds this library\'s write lock while a command writes the library.\ncommand: gottp approve\npid: 4242\nhost: build-02.example.net\nsince: 2026-12-03T09:00:00Z\ntoken: 0123\n');
    dir.writes.length = 0;
    const before = (await store.history()).length;
    await assert.rejects(
        s.save({ reason: 'edit', files: [{ path: `${P}/template.ttp`, data: 'mine\n' }] }),
        err => err instanceof ls.LockedError && err instanceof ls.StoreError &&
            /gottp approve \(process 4242 on build-02\.example\.net, since 2026-12-03T09:00:00Z\)/.test(err.message) &&
            /\.gottp\.lock/.test(err.message) && /nothing was saved/.test(err.message),
    );
    assert.deepEqual(dir.writes, []);
    assert.equal((await store.history()).length, before);
    assert.equal(dec(await store.readFile(`${P}/template.ttp`)), LIBRARY[`${P}/template.ttp`]);
    // A lock the editor can't read still refuses, without naming anyone.
    await dir.put('.gottp.lock', '');
    await assert.rejects(
        s.save({ reason: 'edit', files: [{ path: `${P}/template.ttp`, data: 'mine\n' }] }),
        err => err instanceof ls.LockedError && /\.gottp\.lock/.test(err.message) && !/process/.test(err.message),
    );
    // Once it is gone, the save goes through.
    await dir.removeEntry('.gottp.lock');
    await s.save({ reason: 'edit', files: [{ path: `${P}/template.ttp`, data: 'mine\n' }] });
    assert.equal(dec(await store.readFile(`${P}/template.ttp`)), 'mine\n');
});
