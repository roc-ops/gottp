// In-memory fakes of the browser APIs the library stores use: the File
// System Access API (directory and file handles) and IndexedDB. They keep
// to the behaviour the stores rely on, and fail loudly where the real API
// would (a missing entry, a request on a finished transaction).
'use strict';

function domError(name, message) {
    const e = new Error(message);
    e.name = name;
    return e;
}

// ---- File System Access ------------------------------------------------

class FakeFileHandle {
    constructor(name, dir) {
        this.kind = 'file';
        this.name = name;
        this.dir = dir;
        this.data = new Uint8Array(0);
    }

    async getFile() {
        const data = this.data.slice();
        return { size: data.length, arrayBuffer: async () => data.buffer.slice(data.byteOffset, data.byteOffset + data.length) };
    }

    async createWritable() {
        const fail = this.dir.root().failures;
        if (fail.createWritable.has(this.path())) {
            throw domError('NoModificationAllowedError', `can't write ${this.path()}`);
        }
        const chunks = [];
        let closed = false;
        return {
            write: async (data) => {
                if (closed) {
                    throw domError('InvalidStateError', 'closed');
                }
                chunks.push(data instanceof Uint8Array ? data.slice() : new TextEncoder().encode(String(data)));
            },
            // As in Chromium, the file changes only when the writable closes.
            close: async () => {
                closed = true;
                if (fail.close.has(this.path())) {
                    throw domError('QuotaExceededError', `can't close ${this.path()}`);
                }
                const n = chunks.reduce((s, c) => s + c.length, 0);
                const out = new Uint8Array(n);
                let off = 0;
                for (const c of chunks) {
                    out.set(c, off);
                    off += c.length;
                }
                this.data = out;
                this.dir.root().writes.push(this.path());
            },
            abort: async () => {
                closed = true;
            },
        };
    }

    path() {
        const p = this.dir.path();
        return p ? `${p}/${this.name}` : this.name;
    }
}

class FakeDirectoryHandle {
    constructor(name, parent = null) {
        this.kind = 'directory';
        this.name = name;
        this.parent = parent;
        this.children = new Map();
        if (!parent) {
            this.writes = []; // every file written, in order (root only)
            // Failure hooks (root only): paths whose createWritable() or
            // writable close() throws, as a full disk or a locked file would,
            // and paths whose removeEntry() throws.
            this.failures = { createWritable: new Set(), close: new Set(), removeEntry: new Set() };
        }
    }

    root() {
        return this.parent ? this.parent.root() : this;
    }

    path() {
        if (!this.parent) {
            return '';
        }
        const p = this.parent.path();
        return p ? `${p}/${this.name}` : this.name;
    }

    async getDirectoryHandle(name, opts = {}) {
        const c = this.children.get(name);
        if (c) {
            if (c.kind !== 'directory') {
                throw domError('TypeMismatchError', `${name} is a file`);
            }
            return c;
        }
        if (!opts.create) {
            throw domError('NotFoundError', `no folder ${name}`);
        }
        const d = new FakeDirectoryHandle(name, this);
        this.children.set(name, d);
        return d;
    }

    async getFileHandle(name, opts = {}) {
        const c = this.children.get(name);
        if (c) {
            if (c.kind !== 'file') {
                throw domError('TypeMismatchError', `${name} is a folder`);
            }
            return c;
        }
        if (!opts.create) {
            throw domError('NotFoundError', `no file ${name}`);
        }
        const f = new FakeFileHandle(name, this);
        this.children.set(name, f);
        return f;
    }

    async removeEntry(name) {
        if (!this.children.has(name)) {
            throw domError('NotFoundError', `no entry ${name}`);
        }
        const p = this.path() ? `${this.path()}/${name}` : name;
        if (this.root().failures.removeEntry.has(p)) {
            throw domError('NoModificationAllowedError', `can't remove ${p}`);
        }
        const c = this.children.get(name);
        if (c.kind === 'directory' && c.children.size > 0) {
            throw domError('InvalidModificationError', `${p} is not empty`);
        }
        this.children.delete(name);
    }

    async *entries() {
        for (const [name, h] of [...this.children.entries()]) {
            yield [name, h];
        }
    }

    // Test helpers, as another program (the CLI, git) would touch the disk.

    async put(path, text) {
        const segs = path.split('/');
        let d = this;
        for (const s of segs.slice(0, -1)) {
            d = await d.getDirectoryHandle(s, { create: true });
        }
        const f = await d.getFileHandle(segs[segs.length - 1], { create: true });
        f.data = typeof text === 'string' ? new TextEncoder().encode(text) : text.slice();
    }

    async get(path) {
        const segs = path.split('/');
        let d = this;
        for (const s of segs.slice(0, -1)) {
            d = await d.getDirectoryHandle(s);
        }
        const f = await d.getFileHandle(segs[segs.length - 1]);
        return new TextDecoder().decode(f.data);
    }

    /** allFiles lists every file under the folder, dotfiles included. */
    allFiles() {
        const out = [];
        const walk = (d) => {
            for (const c of d.children.values()) {
                if (c.kind === 'directory') {
                    walk(c);
                } else {
                    out.push(c.path());
                }
            }
        };
        walk(this);
        return out.sort();
    }

    /**
     * snapshot is the whole tree, dotfiles included: every file's bytes by
     * path (raw, so a leading BOM counts), and every folder's path (an
     * empty folder left behind shows).
     */
    snapshot() {
        const files = {};
        const dirs = [];
        const walk = (d) => {
            for (const c of d.children.values()) {
                if (c.kind === 'directory') {
                    dirs.push(c.path());
                    walk(c);
                } else {
                    files[c.path()] = c.data.slice();
                }
            }
        };
        walk(this);
        return { files, dirs: dirs.sort() };
    }
}

// ---- IndexedDB -----------------------------------------------------------

class FakeRequest {
    constructor() {
        this.result = undefined;
        this.error = null;
        this.onsuccess = null;
        this.onerror = null;
    }
}

class FakeObjectStore {
    constructor(tx, name) {
        this.tx = tx;
        this.name = name;
    }

    data() {
        return this.tx.staged.get(this.name);
    }

    run(fn) {
        return this.tx.request(() => fn(this.data()));
    }

    get(key) {
        return this.run(m => (m.has(key) ? structuredClone(m.get(key)) : undefined));
    }

    getAllKeys() {
        return this.run(m => [...m.keys()].sort());
    }

    put(value, key) {
        this.tx.writable();
        return this.run(m => {
            m.set(key, structuredClone(value));
            return key;
        });
    }

    delete(key) {
        this.tx.writable();
        return this.run(m => {
            m.delete(key);
        });
    }

    clear() {
        this.tx.writable();
        return this.run(m => {
            m.clear();
        });
    }
}

/**
 * FakeTransaction runs as IndexedDB schedules transactions: it starts only
 * when no earlier unfinished transaction over an overlapping scope blocks
 * it (a readwrite one blocks, and is blocked by, any other), so overlapping
 * readwrite transactions run one after another, each seeing the last one's
 * commit. Requests made before it starts wait.
 */
class FakeTransaction {
    constructor(db, names, mode) {
        this.db = db;
        this.mode = mode;
        this.names = names;
        this.staged = null;
        this.started = false;
        this.waiting = []; // requests made before the transaction started
        this.pending = 0;
        this.finished = false;
        this.oncomplete = null;
        this.onerror = null;
        this.onabort = null;
        this.error = null;
        db.txs.push(this);
        setTimeout(() => db.schedule(), 0);
    }

    overlaps(other) {
        return (this.mode === 'readwrite' || other.mode === 'readwrite') && this.names.some(n => other.names.includes(n));
    }

    start() {
        this.started = true;
        this.staged = new Map(this.names.map(n => [n, new Map(this.db.data.get(n))]));
        for (const run of this.waiting.splice(0)) {
            run();
        }
        // A transaction with no request still completes.
        setTimeout(() => this.maybeCommit(), 0);
    }

    writable() {
        if (this.mode !== 'readwrite') {
            throw domError('ReadOnlyError', 'read-only transaction');
        }
    }

    objectStore(name) {
        if (!this.names.includes(name)) {
            throw domError('NotFoundError', `${name} isn't in this transaction`);
        }
        return new FakeObjectStore(this, name);
    }

    request(fn) {
        if (this.finished) {
            throw domError('TransactionInactiveError', 'the transaction has finished');
        }
        const r = new FakeRequest();
        this.pending++;
        const run = () => setTimeout(() => {
            if (this.finished) {
                this.pending--;
                return; // aborted
            }
            try {
                r.result = fn();
                if (r.onsuccess) {
                    r.onsuccess({ target: r });
                }
            } catch (err) {
                r.error = err;
                this.error = err;
                if (r.onerror) {
                    r.onerror({ target: r });
                }
            }
            this.pending--;
            setTimeout(() => this.maybeCommit(), 0);
        }, 0);
        if (this.started) {
            run();
        } else {
            this.waiting.push(run);
        }
        return r;
    }

    abort() {
        if (this.finished) {
            throw domError('InvalidStateError', 'the transaction has finished');
        }
        this.finished = true;
        this.aborted = true;
        this.end();
        setTimeout(() => {
            if (this.onabort) {
                this.onabort();
            }
        }, 0);
    }

    maybeCommit() {
        if (!this.started || this.finished || this.pending > 0) {
            return;
        }
        this.finished = true;
        if (this.error) {
            this.end();
            if (this.onabort) {
                this.onabort();
            }
            return;
        }
        if (this.mode === 'readwrite') {
            for (const [n, m] of this.staged) {
                this.db.data.set(n, m);
            }
        }
        this.end();
        if (this.oncomplete) {
            this.oncomplete();
        }
    }

    end() {
        this.db.txs = this.db.txs.filter(t => t !== this);
        setTimeout(() => this.db.schedule(), 0);
    }
}

class FakeDatabase {
    constructor(name, entry) {
        this.name = name;
        this.entry = entry; // shared across opens: {data, txs}
        const data = entry.data; // Map<storeName, Map<key, value>>
        this.data = data;
        const names = () => [...data.keys()];
        this.objectStoreNames = { contains: n => data.has(n), get length() { return names().length; } };
    }

    // Transactions are scheduled across every connection to the database.
    get txs() {
        return this.entry.txs;
    }

    set txs(v) {
        this.entry.txs = v;
    }

    schedule() {
        const txs = this.txs;
        for (let i = 0; i < txs.length; i++) {
            const t = txs[i];
            if (!t.started && !txs.slice(0, i).some(e => e.overlaps(t))) {
                t.start();
            }
        }
    }

    createObjectStore(name) {
        this.data.set(name, new Map());
        return {};
    }

    transaction(names, mode = 'readonly') {
        const list = Array.isArray(names) ? names : [names];
        for (const n of list) {
            if (!this.data.has(n)) {
                throw domError('NotFoundError', `no object store ${n}`);
            }
        }
        return new FakeTransaction(this, list, mode);
    }

    close() {}
}

/**
 * FakeIndexedDB is an IDBFactory whose databases outlive the stores that
 * open them, as a browser's do across a reload.
 */
class FakeIndexedDB {
    constructor() {
        this.dbs = new Map(); // name → {version, data}
    }

    open(name, version = 1) {
        const r = new FakeRequest();
        r.onupgradeneeded = null;
        setTimeout(() => {
            let entry = this.dbs.get(name);
            const upgrade = !entry || entry.version < version;
            if (!entry) {
                entry = { version, data: new Map(), txs: [] };
                this.dbs.set(name, entry);
            }
            r.result = new FakeDatabase(name, entry);
            if (upgrade) {
                entry.version = version;
                if (r.onupgradeneeded) {
                    r.onupgradeneeded({ target: r });
                }
            }
            if (r.onsuccess) {
                r.onsuccess({ target: r });
            }
        }, 0);
        return r;
    }

    /** keys lists a database store's keys (test helper). */
    keys(dbName, storeName) {
        const e = this.dbs.get(dbName);
        return e && e.data.has(storeName) ? [...e.data.get(storeName).keys()].sort() : [];
    }
}

module.exports = { FakeDirectoryHandle, FakeIndexedDB };
