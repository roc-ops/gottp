/**
 * The editor's anonymizer key store.
 *
 * A library's anonymizer key, and the originals and reverse mappings of its
 * anonymizations, hold real values or let anyone recover them. They are kept
 * in the browser, by library id, in an IndexedDB database of their own
 * (gottp-anonymizer-keys), apart from the working copy's database: never in
 * the working copy, never in a library folder, never in a zip. The gottp
 * command keeps the same things in the user config folder.
 *
 * The key moves between machines (or to and from the gottp command) only
 * through an explicit export and import of a key file: 64 lowercase hex
 * digits and a newline, as `gottp anonymize key export` writes it. The
 * engine checks a key file (wasmBridge.engineReadKey); this store only keeps
 * what the engine read.
 *
 *   getKey(id)               → Promise<string|null>: the key, as hex
 *   getEntry(id)             → Promise<{key, origin}|null>: the key and the
 *                              library it was made, imported or last
 *                              confirmed for (origin: a store's origin(), or
 *                              null for a key kept before origins were)
 *   requireKey(id)           → Promise<string>: the key; throws MissingKeyError
 *   setKey(id, hex, origin)  → Promise: keeps a new key, for the library
 *                              origin names; refuses to replace a different
 *                              one (as `gottp anonymize key import` refuses).
 *                              The same key again records origin.
 *   setOrigin(id, origin)    → Promise: records the library a kept key is
 *                              now confirmed for
 *   addRun(id, run)          → Promise<string>: keeps one anonymization's
 *                              {at, mapping, originals: {path: Uint8Array}};
 *                              returns its name
 *   runs(id)                 → Promise<Array>: the runs kept, oldest first
 *   discardRuns(id)          → Promise<number>: drops every run kept (the
 *                              originals and reverse mappings) for good
 *
 * The key is looked up by the library id, which is only what library.yaml
 * says: a zip, or a copy of a library, can carry any id. sameOrigin tells
 * whether the library open now is the one a key was made for; when it
 * isn't, the editor asks the person before anonymizing with the key
 * (LibrarySteps), since anonymizing a library someone else made with it
 * would show them the fakes the key gives values they chose.
 *
 * Runs in the browser (as window.KeyStore) and under Node's test runner.
 */
(function (root) {
    'use strict';

    const KEYS = 'keys';
    const RUNS = 'runs';
    const HEX_KEY = /^[0-9a-f]{64}$/;

    class KeyStoreError extends Error {
        constructor(message) {
            super(message);
            this.name = 'KeyStoreError';
        }
    }

    /** No key for a library: anonymizing fails loudly rather than making one. */
    class MissingKeyError extends KeyStoreError {
        constructor(id) {
            super(`no anonymizer key for library ${id} in this browser: create one (Library → Anonymizer key… → New key) or import the key file the gottp command or another browser exported (Import key file…). A new key gives other fakes than the library's earlier anonymizations.`);
            this.name = 'MissingKeyError';
            this.id = id;
        }
    }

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
            tx.onabort = () => reject(tx.error || new KeyStoreError('transaction aborted'));
        });
    }

    /** entryOf reads a kept key: {key, origin}, or the bare hex kept before origins were. */
    function entryOf(v) {
        if (v === undefined || v === null) {
            return null;
        }
        if (typeof v === 'string') {
            return { key: v, origin: null };
        }
        return { key: v.key, origin: v.origin || null };
    }

    /**
     * sameOrigin says whether two origins name the same library: the same
     * folder (by name: the browser shows no folder's full path), or the
     * very same working copy (its id, new on every import). A missing
     * origin is never the same.
     */
    function sameOrigin(a, b) {
        if (!a || !b || a.kind !== b.kind) {
            return false;
        }
        if (a.kind === 'folder') {
            return typeof a.name === 'string' && a.name !== '' && a.name === b.name;
        }
        if (a.kind === 'working-copy') {
            return typeof a.copy === 'string' && a.copy !== '' && a.copy === b.copy;
        }
        return false;
    }

    /** describeOrigin names an origin for the person. */
    function describeOrigin(o) {
        if (!o) {
            return 'a library this browser has no record of (the key was kept before the editor recorded which library a key is for)';
        }
        if (o.kind === 'folder') {
            return `the folder "${o.name}"`;
        }
        if (o.kind === 'working-copy') {
            return o.zip ? `a working copy imported from the zip "${o.name}"` : `the working copy "${o.name}"`;
        }
        return 'another library';
    }

    function cloneOrigin(o) {
        return o ? JSON.parse(JSON.stringify(o)) : null;
    }

    function needID(id) {
        if (typeof id !== 'string' || id === '') {
            throw new KeyStoreError('the library has no id, so it has no anonymizer key');
        }
    }

    class KeyStore {
        /**
         * @param {IDBFactory} idb indexedDB
         * @param {{dbName?: string}} [options]
         */
        static async open(idb, options = {}) {
            const name = options.dbName || 'gottp-anonymizer-keys';
            const r = idb.open(name, 1);
            r.onupgradeneeded = () => {
                const db = r.result;
                if (!db.objectStoreNames.contains(KEYS)) {
                    db.createObjectStore(KEYS);
                }
                if (!db.objectStoreNames.contains(RUNS)) {
                    db.createObjectStore(RUNS);
                }
            };
            return new KeyStore(await request(r));
        }

        constructor(db) {
            this.db = db;
        }

        async getKey(id) {
            const e = await this.getEntry(id);
            return e ? e.key : null;
        }

        async getEntry(id) {
            needID(id);
            const tx = this.db.transaction([KEYS], 'readonly');
            return entryOf(await request(tx.objectStore(KEYS).get(id)));
        }

        async requireKey(id) {
            const k = await this.getKey(id);
            if (k === null) {
                throw new MissingKeyError(id);
            }
            return k;
        }

        /**
         * setKey keeps a library's key (hex, as the engine read it). It
         * never replaces a different key: fakes made with it would stop
         * matching. The same key again is fine.
         */
        async setKey(id, hex, origin = null) {
            needID(id);
            if (typeof hex !== 'string' || !HEX_KEY.test(hex)) {
                throw new KeyStoreError('not an anonymizer key (64 lowercase hex digits)');
            }
            const tx = this.db.transaction([KEYS], 'readwrite');
            const finished = done(tx);
            finished.catch(() => {});
            const refusal = await new Promise((resolve, reject) => {
                const r = tx.objectStore(KEYS).get(id);
                r.onerror = () => reject(r.error);
                r.onsuccess = () => {
                    const have = entryOf(r.result);
                    if (have !== null && have.key !== hex) {
                        tx.abort();
                        resolve(new KeyStoreError(`library ${id} already has a different anonymizer key in this browser; it is never replaced, since fakes made with it would stop matching`));
                        return;
                    }
                    tx.objectStore(KEYS).put({ key: hex, origin: cloneOrigin(origin) || (have && have.origin) || null }, id);
                    resolve(null);
                };
            });
            if (refusal) {
                throw refusal;
            }
            await finished;
        }

        /** setOrigin records the library a kept key is now confirmed for. */
        async setOrigin(id, origin) {
            const e = await this.getEntry(id);
            if (e === null) {
                throw new MissingKeyError(id);
            }
            const tx = this.db.transaction([KEYS], 'readwrite');
            tx.objectStore(KEYS).put({ key: e.key, origin: cloneOrigin(origin) }, id);
            await done(tx);
        }

        /**
         * addRun keeps one anonymization's reverse mapping and originals:
         * {at, mapping: [{kind, original, fake}], originals: {path: bytes}}.
         * originals is empty for an export, which leaves the library as it
         * is.
         */
        async addRun(id, run) {
            needID(id);
            const existing = (await this.runKeys(id)).length;
            const name = `${id}/${run.at}/${String(existing + 1).padStart(4, '0')}`;
            const originals = {};
            for (const [p, b] of Object.entries(run.originals || {})) {
                originals[p] = b.slice();
            }
            const tx = this.db.transaction([RUNS], 'readwrite');
            tx.objectStore(RUNS).put({ library: id, at: run.at, what: run.what || '', mapping: run.mapping || [], originals }, name);
            await done(tx);
            return name;
        }

        async runKeys(id) {
            const tx = this.db.transaction([RUNS], 'readonly');
            const keys = (await request(tx.objectStore(RUNS).getAllKeys())).map(String);
            return keys.filter(k => k.startsWith(`${id}/`)).sort();
        }

        /** discardRuns drops every run kept for the library: its originals and reverse mappings, for good. */
        async discardRuns(id) {
            needID(id);
            const names = await this.runKeys(id);
            const tx = this.db.transaction([RUNS], 'readwrite');
            for (const k of names) {
                tx.objectStore(RUNS).delete(k);
            }
            await done(tx);
            return names.length;
        }

        async runs(id) {
            needID(id);
            const out = [];
            for (const k of await this.runKeys(id)) {
                const tx = this.db.transaction([RUNS], 'readonly');
                out.push(Object.assign({ name: k }, await request(tx.objectStore(RUNS).get(k))));
            }
            return out;
        }
    }

    /** The person didn't confirm anonymizing this library with a key made for another. */
    class KeyReuseRefused extends KeyStoreError {
        constructor(id) {
            super(`not anonymized: library ${id}'s anonymizer key was made for another library, and using it here wasn't confirmed. Nothing was written or exported.`);
            this.name = 'KeyReuseRefused';
            this.id = id;
        }
    }

    const api = { KeyStore, KeyStoreError, MissingKeyError, KeyReuseRefused, sameOrigin, describeOrigin };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.KeyStore = api;
    }
})(typeof window !== 'undefined' ? window : this);
