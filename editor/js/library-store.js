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
 * A store's interface (a git-backed store would be a third implementation in
 * its own file, and nothing else would change):
 *
 *   kind                       a short name of the store ('folder', 'zip')
 *   listFiles()                → Promise<string[]>: the library's files,
 *                                library-relative, sorted; dotfiles and dot
 *                                folders (such as .git) are left out
 *   readFile(path)             → Promise<Uint8Array|null> (null: no file)
 *   writeChangeSet(changeSet, expected)
 *                              → Promise: writes one change set's files
 *                                (data null deletes) and records the change
 *                                set. expected (Map<path, sha256|null>, null:
 *                                no file) is what the session read: when any
 *                                file the change set touches no longer
 *                                matches, the store throws ConflictError and
 *                                writes nothing. A store that can't write the
 *                                change set whole puts back what it wrote
 *                                and throws WriteFailedError; when it can't
 *                                put everything back, it throws
 *                                PartialWriteError, naming what it left
 *                                changed. Called only by LibrarySession,
 *                                after its own checks.
 *   history()                  → Promise<ChangeSetRecord[]>: the change sets
 *                                saved through the store, oldest first
 *   status()                   → Promise<{kind, label, title?, detail?}>:
 *                                the toolbar badge's text (label, then
 *                                detail) and tooltip (title)
 *   ensureWritable()           optional → Promise: asks for write access
 *                                before a save; throws StoreError when it
 *                                isn't granted
 *   origin()                   → Promise<{kind, name, copy?, zip?}>: which
 *                                library this is, for the anonymizer key
 *                                store: a folder by name, or one working
 *                                copy (copy: its own random id, made anew
 *                                on every import; zip: imported from a zip)
 *
 * checkExpected() is the conflict check for a store that has no atomic
 * compare-and-write: it re-reads and hashes the files just before the write.
 *
 * LibrarySession is the one way the editor reads and saves. It records each
 * file's content hash (SHA-256) when it reads the library. Every save is
 * one named change set ({reason, files: [{path, data}]}), and the store
 * refuses it with a ConflictError when any file it touches changed since
 * it was read: no last write wins.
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
     * A folder save refused because the gottp command holds the library's
     * write lock (.gottp.lock at the library's top). holder is what the lock
     * file says ({command, pid, host, since}), or null when it can't be read.
     */
    class LockedError extends StoreError {
        constructor(holder) {
            const who = holder
                ? `${holder.command || 'a gottp command'} (process ${holder.pid} on ${holder.host}, since ${holder.since || 'unknown'})`
                : 'a gottp command';
            super(`nothing was saved: the library is being written by ${who}, which holds its write lock ${LOCK_FILE}. ` +
                `Save again when it has finished. If no gottp command is writing the library, the lock is stale: remove ${LOCK_FILE} from the library folder (gottp info shows who held it).`);
            this.name = 'LockedError';
            this.holder = holder;
        }
    }

    /** The gottp command's library write lock, at the library's top. */
    const LOCK_FILE = '.gottp.lock';

    /**
     * parseLock reads a lock file's "key: value" lines, as the gottp command
     * does; null when it doesn't name a process and host.
     */
    function parseLock(text) {
        const h = {};
        for (const line of text.split('\n')) {
            const i = line.indexOf(':');
            if (i < 0 || line.startsWith('#')) {
                continue;
            }
            const k = line.slice(0, i).trim();
            if (['command', 'pid', 'host', 'since'].includes(k)) {
                h[k] = line.slice(i + 1).trim();
            }
        }
        return h.pid && /^[0-9]+$/.test(h.pid) && Number(h.pid) > 0 && h.host ? h : null;
    }

    /**
     * A save that failed part way and was put back: a file of the change
     * set couldn't be written, so the files written before it were restored
     * (new ones removed, replaced ones given their bytes back) and the
     * library is as it was. failed is [{path, message}]: what failed, and
     * why.
     */
    class WriteFailedError extends StoreError {
        constructor(failed) {
            super(`nothing was saved: ${failed.map(f => `${f.path} (${f.message})`).join(', ')} couldn't be written, so the files written before it were put back`);
            this.name = 'WriteFailedError';
            this.failed = failed;
        }
    }

    /**
     * A save that failed part way and couldn't be put back whole: written
     * lists the paths left holding the change set's content, failed the
     * paths not written with why: [{path, message}]. With unrestored
     * ({path, message} for each of written), the store tried to put written
     * back and couldn't.
     */
    class PartialWriteError extends StoreError {
        constructor(written, failed, unrestored = []) {
            const what = written.length ? `saved ${written.join(', ')}` : 'nothing was saved';
            const why = unrestored.length
                ? `; the save failed and ${unrestored.map(f => `${f.path} (${f.message})`).join(', ')} couldn't be put back`
                : '';
            super(`${what}; not saved: ${failed.map(f => `${f.path} (${f.message})`).join(', ')}${why}`);
            this.name = 'PartialWriteError';
            this.written = written;
            this.failed = failed;
            this.unrestored = unrestored;
        }
    }

    /** The parser manifest's file name: written last in a change set. */
    const MANIFEST = 'manifest.yaml';

    function isManifest(path) {
        if (path === MANIFEST || path.endsWith('/' + MANIFEST)) {
            return true;
        }
        // A library arranged by command (ADR 0005): the files that name
        // the others, written after them.
        const parts = path.split('/');
        return /(^|\/)(command|templates|schema)\.yaml$/.test(path) || (parts.length === 3 && parts[1] === 'versions' && parts[2].endsWith('.yaml'));
    }

    function sameBytes(a, b) {
        if (a === null || b === null) {
            return a === b;
        }
        if (a.length !== b.length) {
            return false;
        }
        for (let i = 0; i < a.length; i++) {
            if (a[i] !== b[i]) {
                return false;
            }
        }
        return true;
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
     * writeRank orders a change set's files for writing, as the gottp
     * command does: the files written first, then any manifest.yaml (a
     * manifest never names a file that isn't there yet, and its stamp never
     * changes before the files it vouches for), then the deletes (after
     * the manifest that stops naming them).
     */
    function writeRank(f) {
        if (f.data === null) {
            return 2;
        }
        return isManifest(f.path) ? 1 : 0;
    }

    /**
     * normalizeChangeSet checks a change set and returns it with its files
     * in write order (writeRank, then by path) and their data as bytes. A
     * change set has a reason
     * (what the save was: "edit template", "approved sample edge-1") and at
     * least one file; every path is a library path, at most once. Its
     * optional reads list files the change was made from without writing
     * them; a save checks them as it checks the files it writes.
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
        out.sort((a, b) => writeRank(a) - writeRank(b) || (a.path < b.path ? -1 : a.path > b.path ? 1 : 0));
        // reads are files the change was made from but doesn't write (an
        // approval's template and samples): the save is refused when one of
        // them changed since it was read, too.
        const reads = [];
        for (const p of Array.isArray(changeSet.reads) ? changeSet.reads : []) {
            if (!isLibraryPath(p)) {
                throw new StoreError(`not a library file: ${JSON.stringify(p)}`);
            }
            if (!seen.has(p) && !reads.includes(p)) {
                reads.push(p);
            }
        }
        return { reason: changeSet.reason.trim(), files: out, reads: sortPaths(reads) };
    }

    /**
     * checkExpected re-reads each path of expected (Map<path, sha256|null>)
     * from store and returns the paths whose content no longer matches:
     * changed, removed, or created since. For stores with no atomic
     * compare-and-write; the caller writes right after.
     */
    async function checkExpected(store, expected) {
        const out = [];
        for (const [p, then] of expected) {
            const data = await store.readFile(p);
            const now = data === null ? null : await hashBytes(data);
            if (now !== then) {
                out.push(p);
            }
        }
        return out;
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

    function messageOf(err) {
        return (err && err.message) || String(err);
    }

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
            // Change sets saved in this session, in memory only. The folder
            // holds only the library; the person's git keeps its history.
            this.log = [];
            // Saves through this store run one after another.
            this.queue = Promise.resolve();
        }

        /** ensureWritable asks for write access to the folder. */
        async ensureWritable() {
            if (typeof this.dir.requestPermission !== 'function') {
                return;
            }
            const perm = await this.dir.requestPermission({ mode: 'readwrite' });
            if (perm !== 'granted') {
                throw new StoreError('no permission to write to the folder, so nothing was saved');
            }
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

        /**
         * parentOf returns path's folder handle and file name. With create,
         * it makes missing folders and adds the path of each it made to
         * made (outermost first), so a failed save can remove them again.
         */
        async parentOf(path, create, made) {
            const segs = path.split('/');
            let dir = this.dir;
            for (let i = 0; i < segs.length - 1; i++) {
                const seg = segs[i];
                if (!create) {
                    dir = await dir.getDirectoryHandle(seg);
                    continue;
                }
                try {
                    dir = await dir.getDirectoryHandle(seg);
                } catch (err) {
                    if (!isNotFound(err) || err.name === 'TypeMismatchError') {
                        throw err;
                    }
                    dir = await dir.getDirectoryHandle(seg, { create: true });
                    if (made) {
                        made.push(segs.slice(0, i + 1).join('/'));
                    }
                }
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

        /**
         * writeChangeSet writes each file atomically (a writable writes a swap
         * file that replaces the file on close), as the gottp command does,
         * in the change set's order: manifest.yaml after the files it names.
         * The change set as a whole is not atomic, so each file's bytes are
         * read before it is written, and a failure part way through puts the
         * files already written back (a new file and the folders made for it
         * removed, a replaced or deleted one given its bytes back) and throws
         * WriteFailedError: the library on disk is as it was. If a file
         * can't be put back, it throws PartialWriteError naming what was
         * left changed.
         *
         * The conflict check re-reads the files just before writing. The
         * File System Access API has no lock or compare-and-write, so a
         * program writing the same file in the moment between that re-read
         * and the write (the gottp command, git, another tab) still goes
         * unnoticed: a small gap no folder store can close. Saves through
         * this store are queued, so the editor itself never races itself.
         *
         * The gottp command's write lock (.gottp.lock at the library's top)
         * is checked first: while it is there the save is refused with a
         * LockedError naming who holds it, and nothing is written. The editor
         * checks the lock but can't take it: the File System Access API has
         * no exclusive create (and no hard link), so two writers could both
         * create the file and each believe it held the lock. A gottp command
         * that starts while the editor saves isn't kept out.
         */
        writeChangeSet(changeSet, expected) {
            const run = this.queue.then(() => this.writeNow(changeSet, expected));
            this.queue = run.catch(() => {});
            return run;
        }

        async writeNow(changeSet, expected) {
            await this.checkLock();
            if (expected) {
                const conflicts = await checkExpected(this, expected);
                if (conflicts.length > 0) {
                    throw new ConflictError(conflicts);
                }
            }
            // What each file held before (null: no file), and the folders
            // made for it, in write order: the failing file is last.
            const applied = [];
            for (const f of changeSet.files) {
                const step = { path: f.path, before: null, made: [], written: false };
                try {
                    step.before = await this.readFile(f.path);
                    applied.push(step);
                    await this.writeOne(f, step.made);
                    step.written = true;
                } catch (err) {
                    const failed = [{ path: f.path, message: messageOf(err) }];
                    const unrestored = await this.putBack(applied);
                    if (unrestored.length === 0) {
                        throw new WriteFailedError(failed);
                    }
                    const left = applied.filter(a => a.written && unrestored.some(u => u.path === a.path)).map(a => a.path);
                    if (left.length > 0) {
                        const done = { ...changeSet, files: changeSet.files.filter(x => left.includes(x.path)) };
                        this.log.push(record(done, this.now()));
                    }
                    throw new PartialWriteError(left, failed, unrestored);
                }
            }
            this.log.push(record(changeSet, this.now()));
        }

        /**
         * putBack undoes the writes of a failed change set, last first: each
         * file whose bytes changed gets its old bytes back (or is removed,
         * when it is new), and folders made for new files are removed when
         * empty. Returns what it couldn't put back: [{path, message}].
         */
        async putBack(applied) {
            const out = [];
            for (const a of applied.slice().reverse()) {
                try {
                    const now = await this.readFile(a.path);
                    if (!sameBytes(now, a.before)) {
                        await this.writeOne({ path: a.path, data: a.before });
                    }
                } catch (err) {
                    out.push({ path: a.path, message: messageOf(err) });
                    continue;
                }
                for (const d of a.made.slice().reverse()) {
                    try {
                        const { dir, name } = await this.parentOf(d, false);
                        await dir.removeEntry(name);
                    } catch (_) {
                        // Not empty (another new file is in it) or gone: an
                        // empty folder left behind doesn't change the library.
                    }
                }
            }
            return out;
        }

        /** checkLock throws LockedError while the gottp command's write lock is there. */
        async checkLock() {
            let fh;
            try {
                fh = await this.dir.getFileHandle(LOCK_FILE);
            } catch (err) {
                if (isNotFound(err)) {
                    return;
                }
                throw err;
            }
            let holder = null;
            try {
                holder = parseLock(new TextDecoder().decode(await (await fh.getFile()).arrayBuffer()));
            } catch (_) {
                // Unreadable: still held, by a process the editor can't name.
            }
            throw new LockedError(holder);
        }

        async writeOne(f, made) {
            if (f.data === null) {
                try {
                    const { dir, name } = await this.parentOf(f.path, false);
                    await dir.removeEntry(name);
                } catch (err) {
                    if (!isNotFound(err)) {
                        throw err;
                    }
                }
                return;
            }
            const { dir, name } = await this.parentOf(f.path, true, made);
            const fh = await dir.getFileHandle(name, { create: true });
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

        async history() {
            return this.log.map(r => ({ ...r, paths: r.paths.slice(), deleted: r.deleted.slice() }));
        }

        /** origin is this folder, as the anonymizer key store records it (by name). */
        async origin() {
            return { kind: 'folder', name: this.dir.name };
        }

        async status() {
            return { kind: this.kind, label: this.label, title: 'Folder mode: saves go straight to disk' };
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
    /** newCopyID is a fresh random id for a working copy. */
    function newCopyID() {
        const c = typeof crypto !== 'undefined' ? crypto : (typeof globalThis !== 'undefined' ? globalThis.crypto : undefined);
        if (c && typeof c.randomUUID === 'function') {
            return c.randomUUID();
        }
        const b = new Uint8Array(16);
        c.getRandomValues(b);
        return [...b].map(x => x.toString(16).padStart(2, '0')).join('');
    }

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
            const hashes = Object.fromEntries(await hashAll(files));
            const tx = this.db.transaction([FILES, META], 'readwrite');
            const fs = tx.objectStore(FILES);
            fs.clear();
            for (const [p, data] of files) {
                fs.put(toBytes(data).slice(), p);
            }
            tx.objectStore(META).put({
                source: source.name || '',
                // Which working copy this is, for the anonymizer key store:
                // a new id on every import, and whether it came from a zip.
                copy: newCopyID(),
                zip: source.zip === true,
                importedAt: this.now(),
                exportedAt: null,
                changeSets: [],
                // The hash of every file, kept with the files in the same
                // transactions, so a save compares and writes atomically.
                hashes: hashes,
                exportedHashes: { ...hashes },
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

        /**
         * writeChangeSet compares and writes in one readwrite transaction:
         * it reads the working copy's file hashes, refuses with a
         * ConflictError (aborting, so nothing is written) when any file of
         * expected no longer matches, and otherwise writes the files, their
         * hashes and the change set's record. IndexedDB runs readwrite
         * transactions over the same stores one after another, so two tabs
         * saving the same file can't both pass the check.
         */
        async writeChangeSet(changeSet, expected) {
            // Hashing is asynchronous and can't run inside the transaction
            // (it would commit), so the new hashes are worked out first.
            const newHashes = new Map();
            for (const f of changeSet.files) {
                newHashes.set(f.path, f.data === null ? null : await hashBytes(f.data));
            }
            const tx = this.db.transaction([FILES, META], 'readwrite');
            const finished = done(tx);
            finished.catch(() => {}); // awaited below unless refused (aborted)
            // Everything runs in the request's callback, while the
            // transaction is active: no await between the check and the write.
            const refusal = await new Promise((resolve, reject) => {
                const refuse = (err) => {
                    tx.abort();
                    resolve(err);
                };
                const r = tx.objectStore(META).get(STATE);
                r.onerror = () => reject(r.error);
                r.onsuccess = () => {
                    const state = r.result;
                    if (!state) {
                        refuse(new StoreError('no working copy is open'));
                        return;
                    }
                    const hashes = state.hashes || {};
                    const conflicts = [];
                    for (const [p, then] of expected || []) {
                        const now = Object.prototype.hasOwnProperty.call(hashes, p) ? hashes[p] : null;
                        if (now !== then) {
                            conflicts.push(p);
                        }
                    }
                    if (conflicts.length > 0) {
                        refuse(new ConflictError(conflicts));
                        return;
                    }
                    const fs = tx.objectStore(FILES);
                    for (const f of changeSet.files) {
                        if (f.data === null) {
                            fs.delete(f.path);
                            delete hashes[f.path];
                        } else {
                            fs.put(f.data.slice(), f.path);
                            hashes[f.path] = newHashes.get(f.path);
                        }
                    }
                    state.hashes = hashes;
                    state.changeSets = (state.changeSets || []).concat([record(changeSet, this.now())]);
                    tx.objectStore(META).put(state, STATE);
                    resolve(null);
                };
            });
            if (refusal) {
                throw refusal;
            }
            await finished;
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
            state.exportedHashes = { ...state.hashes };
            state.exportedAt = this.now();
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
            const now = state.hashes || {};
            const then = state.exportedHashes;
            const thenPaths = Object.keys(then);
            if (thenPaths.length !== Object.keys(now).length) {
                return true;
            }
            return thenPaths.some(p => now[p] !== then[p]);
        }

        /** origin is this working copy, as the anonymizer key store records it. */
        async origin() {
            const state = await this.state();
            return { kind: 'working-copy', name: (state && state.source) || '', copy: (state && state.copy) || '', zip: !!(state && state.zip) };
        }

        async status() {
            const state = await this.state();
            const changed = await this.changedSinceExport();
            // Until the first export, the working copy is compared with the
            // zip it was imported from.
            const since = state && state.exportedAt ? 'last export' : 'import';
            return {
                kind: this.kind,
                label: state && state.source ? `${this.label}: ${state.source}` : this.label,
                title: 'Zip mode: the working copy is kept in this browser until you export it',
                detail: `${changed ? 'changed' : 'unchanged'} since ${since}`,
                changedSinceExport: changed,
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
            // toReal, when set, maps a change set's files written to the
            // parser folders of the library's view to the library's own
            // files (the engine's Writeback); written are the files the
            // last save wrote, as the library holds them.
            this.toReal = null;
            this.written = null;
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

        /** expected is what the session read of paths: Map<path, sha256|null>. */
        expected(paths) {
            return new Map(paths.map(p => [p, this.hashes.has(p) ? this.hashes.get(p) : null]));
        }

        /**
         * conflicts re-reads the given paths and returns those whose content
         * differs from what was read: changed, removed, or created since.
         */
        async conflicts(paths) {
            return checkExpected(this.store, this.expected(paths));
        }

        async recordSaved(files) {
            for (const f of files) {
                if (f.data === null) {
                    this.hashes.delete(f.path);
                } else {
                    this.hashes.set(f.path, await hashBytes(f.data));
                }
            }
        }

        /**
         * recordOnDisk records paths as they are on disk now: a file a
         * failed save left changed though it was never written whole (a new
         * file made and not removed again, #541), so the next save of it
         * isn't taken for a conflict. A path that can't be read keeps what
         * was recorded.
         */
        async recordOnDisk(paths) {
            for (const p of paths) {
                let data;
                try {
                    data = await this.store.readFile(p);
                } catch (_) {
                    continue;
                }
                if (data === null) {
                    this.hashes.delete(p);
                } else {
                    this.hashes.set(p, await hashBytes(data));
                }
            }
        }

        /**
         * save writes one named change set: {reason, files: [{path, data}],
         * reads?: [path]} (data null deletes the file). The store refuses it
         * with a ConflictError, writing nothing, when any file it touches or
         * reads changed since it was read; a StoreError refuses anything but library
         * files. A WriteFailedError says the save failed and was put back:
         * nothing is recorded. A PartialWriteError says which files were
         * left written: the session records those as saved, and any other
         * file it couldn't put back as it is on disk, so the next save of
         * them isn't taken for a conflict. Returns the change set's record.
         */
        async save(changeSet) {
            if (this.toReal) {
                changeSet = await this.toReal(changeSet);
            }
            const cs = normalizeChangeSet(changeSet);
            try {
                await this.store.writeChangeSet(cs, this.expected(cs.files.map(f => f.path).concat(cs.reads)));
            } catch (err) {
                if (err instanceof PartialWriteError) {
                    this.written = cs.files.filter(f => err.written.includes(f.path));
                    await this.recordSaved(cs.files.filter(f => err.written.includes(f.path)));
                    await this.recordOnDisk(err.unrestored.map(u => u.path).filter(p => !err.written.includes(p)));
                }
                throw err;
            }
            this.written = cs.files;
            await this.recordSaved(cs.files);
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

    /** badgeOf is the toolbar badge for a store's status(): {text, title}. */
    function badgeOf(status) {
        return {
            text: status.detail ? `${status.label} · ${status.detail}` : status.label,
            title: status.title || '',
        };
    }

    const api = {
        StoreError,
        ConflictError,
        PartialWriteError,
        WriteFailedError,
        LockedError,
        LOCK_FILE,
        checkExpected,
        badgeOf,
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
