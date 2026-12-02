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
    await store.markExported();
    assert.equal(await store.changedSinceExport(), false);
    await s.save({ reason: 'remove', files: [{ path: `${P}/samples/core-2.txt`, data: null }] });
    assert.equal(await store.changedSinceExport(), true);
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
