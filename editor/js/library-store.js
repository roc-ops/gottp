/**
 * Parser library storage for the editor.
 *
 * The editor opens and saves a parser library only through one store
 * interface. Two stores implement it:
 *
 *   - FolderStore: a library folder on disk, through the File System Access
 *     API (Chromium). Saves go straight to disk, so the person's own git
 *     sees every change.
 *   - WorkingCopyStore: the working copy of a library imported from a zip,
 *     kept in IndexedDB so it survives a reload.
 *
 * A store's interface (a git-backed store would be a third implementation,
 * and nothing else would change):
 *
 *   kind                       'folder' | 'zip'
 *   label                      what the toolbar shows
 *   listFiles()                → Promise<string[]>: the library's files,
 *                                library-relative, sorted; dotfiles and dot
 *                                folders (such as .git) are left out
 *   readFile(path)             → Promise<Uint8Array|null> (null: no file)
 *   writeChangeSet(changeSet)  → Promise: writes one change set's files
 *                                (data null deletes), and records the change
 *                                set; called only by LibrarySession, after
 *                                its checks
 *   history()                  → Promise<ChangeSetRecord[]>: the change sets
 *                                saved through the store, oldest first
 *   status()                   → Promise<{kind, label, changedSinceExport?}>
 *
 * LibrarySession is the one way the editor reads and saves. It records each
 * file's content hash (SHA-256) when it reads the library. Every save is
 * one named change set ({reason, files: [{path, data}]}), and before
 * writing it re-reads each file the change set touches and refuses with a
 * ConflictError when any changed since it was read: no last write wins.
 * rescan() compares the store with the recorded hashes, for the tab-focus
 * refresh. Only library files are ever written: no editor state, caches or
 * test results go into the library.
 *
 * Runs in the browser (as window.LibraryStore) and under Node's test runner.
 */
(function (root) {
    'use strict';

    class StoreError extends Error {
        constructor(message) {
            super(message);
            this.name = 'StoreError';
        }
    }

    /** A save refused because files changed since the editor read them. */
    class ConflictError extends StoreError {
        constructor(paths) {
            super(`changed since the library was read, so nothing was saved: ${paths.join(', ')}`);
            this.name = 'ConflictError';
            this.paths = paths;
        }
    }

    /**
     * isLibraryPath reports whether path names a library file a store may
     * write: slash-separated and library-relative, with no empty, "." or
     * ".." segment, no backslash, and no dot segment (dotfiles and dot
     * folders are the person's own, such as .git, and never the editor's).
     */
    function isLibraryPath(path) {
        if (typeof path !== 'string' || path === '' || path.includes('\\') || path.startsWith('/')) {
            return false;
        }
        return path.split('/').every(seg => seg !== '' && seg !== '.' && seg !== '..' && !seg.startsWith('.'));
    }

    function toBytes(data) {
        if (data instanceof Uint8Array) {
            return data;
        }
        if (typeof data === 'string') {
            return new TextEncoder().encode(data);
        }
        if (data instanceof ArrayBuffer) {
            return new Uint8Array(data);
        }
        throw new StoreError('file data must be a Uint8Array or a string');
    }

    function subtle() {
        const c = (typeof globalThis !== 'undefined' && globalThis.crypto) || null;
        if (!c || !c.subtle) {
            throw new StoreError('Web Crypto (crypto.subtle) is not available');
        }
        return c.subtle;
    }

    /** hashBytes returns the SHA-256 of bytes, as lowercase hex. */
    async function hashBytes(bytes) {
        const digest = await subtle().digest('SHA-256', toBytes(bytes));
        return Array.from(new Uint8Array(digest), b => b.toString(16).padStart(2, '0')).join('');
    }

    /** hashAll hashes every file of a Map<path, Uint8Array>. */
    async function hashAll(files) {
        const out = new Map();
        for (const [p, data] of files) {
            out.set(p, await hashBytes(data));
        }
        return out;
    }

    /**
     * normalizeChangeSet checks a change set and returns it with its files
     * sorted by path and their data as bytes. A change set has a reason
     * (what the save was: "edit template", "approved sample edge-1") and at
     * least one file; every path is a library path, at most once.
     */
    function normalizeChangeSet(changeSet) {
        if (!changeSet || typeof changeSet.reason !== 'string' || changeSet.reason.trim() === '') {
            throw new StoreError('a change set needs a reason');
        }
        const files = Array.isArray(changeSet.files) ? changeSet.files : [];
        if (files.length === 0) {
            throw new StoreError('a change set needs at least one file');
        }
        const seen = new Set();
        const out = [];
        for (const f of files) {
            if (!isLibraryPath(f.path)) {
                throw new StoreError(`not a library file, so it can't be saved: ${JSON.stringify(f.path)}`);
            }
            if (seen.has(f.path)) {
                throw new StoreError(`a change set names ${f.path} twice`);
            }
            seen.add(f.path);
            out.push({ path: f.path, data: f.data === null ? null : toBytes(f.data) });
        }
        out.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
        return { reason: changeSet.reason.trim(), files: out };
    }

    function record(changeSet, at) {
        return {
            reason: changeSet.reason,
            paths: changeSet.files.map(f => f.path),
            deleted: changeSet.files.filter(f => f.data === null).map(f => f.path),
            at: at,
        };
    }

    function sortPaths(paths) {
        return paths.slice().sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
    }

    // ---- Folder store (File System Access API) --------------------------

    function isNotFound(err) {
        return err && (err.name === 'NotFoundError' || err.name === 'TypeMismatchError');
    }

    /** FolderStore keeps a library in a folder on disk. */
    class FolderStore {
        /**
         * @param {FileSystemDirectoryHandle} dir the library root
         * @param {{now?: () => string}} [options]
         */
        constructor(dir, options = {}) {
            this.kind = 'folder';
            this.dir = dir;
            this.label = `Folder: ${dir.name}`;
            this.now = options.now || (() => new Date().toISOString());
            // Change sets saved in this session. The folder holds only the
            // library; the person's git keeps its history.
            this.log = [];
        }

        async listFiles() {
            const out = [];
            const walk = async (dir, prefix) => {
                for await (const [name, handle] of dir.entries()) {
                    if (name.startsWith('.')) {
                        continue;
                    }
                    const p = prefix ? `${prefix}/${name}` : name;
                    if (handle.kind === 'directory') {
                        await walk(handle, p);
                    } else {
                        out.push(p);
                    }
                }
            };
            await walk(this.dir, '');
            return sortPaths(out);
        }

        async parentOf(path, create) {
            const segs = path.split('/');
            let dir = this.dir;
            for (const seg of segs.slice(0, -1)) {
                dir = await dir.getDirectoryHandle(seg, { create });
            }
            return { dir, name: segs[segs.length - 1] };
        }

        async readFile(path) {
            if (!isLibraryPath(path)) {
                throw new StoreError(`not a library file: ${JSON.stringify(path)}`);
            }
            try {
                const { dir, name } = await this.parentOf(path, false);
                const fh = await dir.getFileHandle(name);
                const file = await fh.getFile();
                return new Uint8Array(await file.arrayBuffer());
            } catch (err) {
                if (isNotFound(err)) {
                    return null;
                }
                throw err;
            }
        }

        async writeChangeSet(changeSet) {
            for (const f of changeSet.files) {
                if (f.data === null) {
                    try {
                        const { dir, name } = await this.parentOf(f.path, false);
                        await dir.removeEntry(name);
                    } catch (err) {
                        if (!isNotFound(err)) {
                            throw err;
                        }
                    }
                    continue;
                }
                const { dir, name } = await this.parentOf(f.path, true);
                const fh = await dir.getFileHandle(name, { create: true });
                // A writable writes to a swap file that replaces the file
                // on close, so each file is written whole or not at all.
                const w = await fh.createWritable();
                try {
                    await w.write(f.data);
                    await w.close();
                } catch (err) {
                    if (typeof w.abort === 'function') {
                        await w.abort().catch(() => {});
                    }
                    throw err;
                }
            }
            this.log.push(record(changeSet, this.now()));
        }

        async history() {
            return this.log.map(r => ({ ...r, paths: r.paths.slice(), deleted: r.deleted.slice() }));
        }

        async status() {
            return { kind: this.kind, label: this.label };
        }
    }

    // ---- Working copy store (IndexedDB) ---------------------------------

    const FILES = 'files';
    const META = 'meta';
    const STATE = 'state';

    function request(r) {
        return new Promise((resolve, reject) => {
            r.onsuccess = () => resolve(r.result);
            r.onerror = () => reject(r.error);
        });
    }

    function done(tx) {
        return new Promise((resolve, reject) => {
            tx.oncomplete = () => resolve();
            tx.onerror = () => reject(tx.error);
            tx.onabort = () => reject(tx.error || new StoreError('the working copy transaction was aborted'));
        });
    }

    /**
     * WorkingCopyStore keeps the working copy of a library opened from a
     * zip in IndexedDB. Its "files" object store holds the library's files
     * and nothing else; the working copy's own state (where it came from,
     * the change sets saved, the hashes at the last export) is kept apart in
     * "meta", so it is never part of the library.
     */
    class WorkingCopyStore {
        /**
         * @param {IDBFactory} idb indexedDB
         * @param {{dbName?: string, now?: () => string}} [options]
         */
        static async open(idb, options = {}) {
            const name = options.dbName || 'gottp-library-working-copy';
            const r = idb.open(name, 1);
            r.onupgradeneeded = () => {
                const db = r.result;
                if (!db.objectStoreNames.contains(FILES)) {
                    db.createObjectStore(FILES);
                }
                if (!db.objectStoreNames.contains(META)) {
                    db.createObjectStore(META);
                }
            };
            const db = await request(r);
            return new WorkingCopyStore(db, options);
        }

        constructor(db, options = {}) {
            this.kind = 'zip';
            this.db = db;
            this.now = options.now || (() => new Date().toISOString());
            this.label = 'Working copy';
        }

        async state() {
            const tx = this.db.transaction([META], 'readonly');
            const s = await request(tx.objectStore(META).get(STATE));
            return s || null;
        }

        /** hasLibrary reports whether a working copy is kept. */
        async hasLibrary() {
            return (await this.state()) !== null;
        }

        /**
         * replaceAll makes files (a Map<path, Uint8Array> the engine loaded
         * from a zip) the whole working copy, in one transaction. The files
         * are the zip's, so they are what was last exported: the working
         * copy is unchanged since then.
         */
        async replaceAll(files, source = {}) {
            for (const p of files.keys()) {
                if (!isLibraryPath(p)) {
                    throw new StoreError(`not a library file: ${JSON.stringify(p)}`);
                }
            }
            const hashes = await hashAll(files);
            const tx = this.db.transaction([FILES, META], 'readwrite');
            const fs = tx.objectStore(FILES);
            fs.clear();
            for (const [p, data] of files) {
                fs.put(toBytes(data).slice(), p);
            }
            tx.objectStore(META).put({
                source: source.name || '',
                importedAt: this.now(),
                changeSets: [],
                exportedHashes: Object.fromEntries(hashes),
            }, STATE);
            await done(tx);
        }

        /** clear drops the working copy. */
        async clear() {
            const tx = this.db.transaction([FILES, META], 'readwrite');
            tx.objectStore(FILES).clear();
            tx.objectStore(META).delete(STATE);
            await done(tx);
        }

        async listFiles() {
            const tx = this.db.transaction([FILES], 'readonly');
            const keys = await request(tx.objectStore(FILES).getAllKeys());
            return sortPaths(keys.map(String));
        }

        async readFile(path) {
            if (!isLibraryPath(path)) {
                throw new StoreError(`not a library file: ${JSON.stringify(path)}`);
            }
            const tx = this.db.transaction([FILES], 'readonly');
            const data = await request(tx.objectStore(FILES).get(path));
            return data === undefined ? null : new Uint8Array(data);
        }

        async readAll() {
            const out = new Map();
            for (const p of await this.listFiles()) {
                out.set(p, await this.readFile(p));
            }
            return out;
        }

        async writeChangeSet(changeSet) {
            const state = await this.state();
            if (!state) {
                throw new StoreError('no working copy is open');
            }
            // One transaction: the whole change set and its record, or none.
            const tx = this.db.transaction([FILES, META], 'readwrite');
            const fs = tx.objectStore(FILES);
            for (const f of changeSet.files) {
                if (f.data === null) {
                    fs.delete(f.path);
                } else {
                    fs.put(f.data.slice(), f.path);
                }
            }
            state.changeSets = (state.changeSets || []).concat([record(changeSet, this.now())]);
            tx.objectStore(META).put(state, STATE);
            await done(tx);
        }

        async history() {
            const s = await this.state();
            return s ? s.changeSets.slice() : [];
        }

        /**
         * markExported records the working copy as just exported, so it is
         * unchanged since the last export. The zip export (with the sample
         * guard) calls it once the zip is written.
         */
        async markExported() {
            const state = await this.state();
            if (!state) {
                throw new StoreError('no working copy is open');
            }
            const hashes = await hashAll(await this.readAll());
            state.exportedHashes = Object.fromEntries(hashes);
            const tx = this.db.transaction([META], 'readwrite');
            tx.objectStore(META).put(state, STATE);
            await done(tx);
        }

        /**
         * changedSinceExport reports whether the working copy's files differ
         * from those at the last export (or the import): a file added,
         * removed or changed. Saving a file back to its exported bytes
         * makes it unchanged again.
         */
        async changedSinceExport() {
            const state = await this.state();
            if (!state) {
                return false;
            }
            if (!state.exportedHashes) {
                return true;
            }
            const now = await hashAll(await this.readAll());
            const then = state.exportedHashes;
            const thenPaths = Object.keys(then);
            if (thenPaths.length !== now.size) {
                return true;
            }
            return thenPaths.some(p => now.get(p) !== then[p]);
        }

        async status() {
            const state = await this.state();
            return {
                kind: this.kind,
                label: state && state.source ? `${this.label}: ${state.source}` : this.label,
                changedSinceExport: await this.changedSinceExport(),
            };
        }
    }

    // ---- Session ----------------------------------------------------------

    /**
     * LibrarySession is the one way the editor reads and saves an open
     * library, over any store.
     */
    class LibrarySession {
        constructor(store) {
            this.store = store;
            this.hashes = new Map(); // path → SHA-256 when last read or saved
        }

        /** open reads every library file and records its hash. */
        async open() {
            const files = await this.readAll();
            this.hashes = await hashAll(files);
            return files;
        }

        async readAll() {
            const files = new Map();
            for (const p of await this.store.listFiles()) {
                const data = await this.store.readFile(p);
                if (data !== null) {
                    files.set(p, data);
                }
            }
            return files;
        }

        /**
         * conflicts re-reads the given paths and returns those whose content
         * differs from what was read: changed, removed, or created since.
         */
        async conflicts(paths) {
            const out = [];
            for (const p of paths) {
                const data = await this.store.readFile(p);
                const now = data === null ? null : await hashBytes(data);
                const then = this.hashes.has(p) ? this.hashes.get(p) : null;
                if (now !== then) {
                    out.push(p);
                }
            }
            return out;
        }

        /**
         * save writes one named change set: {reason, files: [{path, data}]}
         * (data null deletes the file). It refuses with a ConflictError,
         * writing nothing, when any file it touches changed since it was
         * read, and with a StoreError for anything but library files.
         * Returns the change set's record.
         */
        async save(changeSet) {
            const cs = normalizeChangeSet(changeSet);
            const conflicts = await this.conflicts(cs.files.map(f => f.path));
            if (conflicts.length > 0) {
                throw new ConflictError(conflicts);
            }
            await this.store.writeChangeSet(cs);
            for (const f of cs.files) {
                if (f.data === null) {
                    this.hashes.delete(f.path);
                } else {
                    this.hashes.set(f.path, await hashBytes(f.data));
                }
            }
            const history = await this.store.history();
            return history[history.length - 1];
        }

        /**
         * rescan compares the store with what was read, for the refresh on
         * tab focus: {changed, added, removed}, each a sorted path list. It
         * records nothing; reload() takes the new contents.
         */
        async rescan() {
            const now = new Map();
            for (const p of await this.store.listFiles()) {
                const data = await this.store.readFile(p);
                if (data !== null) {
                    now.set(p, await hashBytes(data));
                }
            }
            const changed = [];
            const added = [];
            const removed = [];
            for (const [p, h] of now) {
                if (!this.hashes.has(p)) {
                    added.push(p);
                } else if (this.hashes.get(p) !== h) {
                    changed.push(p);
                }
            }
            for (const p of this.hashes.keys()) {
                if (!now.has(p)) {
                    removed.push(p);
                }
            }
            return { changed: sortPaths(changed), added: sortPaths(added), removed: sortPaths(removed) };
        }

        /**
         * reload re-reads the whole library and records the new hashes,
         * except for the paths in keep: files the person has unsaved edits
         * of keep the hash they had when read, so saving them over a change
         * made since is still refused.
         */
        async reload(keep = []) {
            const files = await this.readAll();
            const hashes = await hashAll(files);
            for (const p of keep) {
                if (this.hashes.has(p)) {
                    hashes.set(p, this.hashes.get(p));
                } else {
                    hashes.delete(p);
                }
            }
            this.hashes = hashes;
            return files;
        }
    }

    const api = {
        StoreError,
        ConflictError,
        isLibraryPath,
        hashBytes,
        normalizeChangeSet,
        FolderStore,
        WorkingCopyStore,
        LibrarySession,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.LibraryStore = api;
    }
})(typeof window !== 'undefined' ? window : this);
