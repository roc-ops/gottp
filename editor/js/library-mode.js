/**
 * Library mode: the editor with a parser library open.
 *
 * One library is open at a time, from a folder (File System Access API) or
 * from a zip kept as a working copy in IndexedDB. It is read and saved only
 * through LibraryStore's store interface and LibrarySession. Every pass or
 * fail mark, digest and verdict shown here is the engine's, through the
 * WebAssembly bridge (wasmBridge.engine*): this file only displays them.
 *
 * With no library open, nothing here runs and the editor is the scratch pad
 * it always was: the scratch pad's template, input and YANG modules are put
 * aside while a library is open and put back when it closes.
 */
(function (root) {
    'use strict';

    const { FolderStore, WorkingCopyStore, LibrarySession, ConflictError, PartialWriteError, badgeOf } = root.LibraryStore;
    const Tree = root.LibraryTree;

    const OPEN_KEY = 'gottp-library-open'; // 'zip' while the working copy is open
    const NAME_KEY = 'gottp-person-name'; // who accepts and anonymizes, remembered for this browser
    const Dialogs = root.LibraryDialogs;
    const enc = s => new TextEncoder().encode(s);
    const dec = b => new TextDecoder().decode(b);

    /**
     * isMultiInput reports whether a parser entry is a multi-input
     * parser's (format_version 2, #477): its samples are sample sets, one
     * capture per declared input (the entry's inputs: name → command; each
     * sample's inputs: name → capture path), opened through the Input
     * pane's set picker and capture tabs.
     */
    function isMultiInput(entry) {
        return !!(entry && entry.multi_input);
    }

    /** compareNames orders names as Go's sort.Strings does (by code point). */
    function compareNames(a, b) {
        const x = Array.from(a, c => c.codePointAt(0));
        const y = Array.from(b, c => c.codePointAt(0));
        for (let i = 0; i < x.length && i < y.length; i++) {
            if (x[i] !== y[i]) {
                return x[i] - y[i];
            }
        }
        return x.length - y.length;
    }

    /** inputNamesOf is a multi-input parser's declared input names, sorted as the engine sorts them. */
    function inputNamesOf(entry) {
        return Object.keys((entry && entry.inputs) || {}).sort(compareNames);
    }

    /** markOf is a sample's (or set's) tab mark from its check result. */
    function markOf(sr) {
        return sr ? (sr.status === 'pass' ? '✓' : sr.status === 'unapproved' ? '○' : '✗') : '';
    }

    /**
     * captureMarks are the capture tabs' marks from a parse of the open set:
     * ✗ on each capture a failure names with Failure.input, ✓ on the
     * others when no failure is outside every capture, and none while one
     * is (a parser-level failure says nothing of a capture's own lines).
     * Only failures: a warning neither fails a capture nor clears its ✓.
     */
    function captureMarks(inputs, failures) {
        const bad = new Set(failures.filter(f => f.input).map(f => f.input));
        const unplaced = failures.some(f => !f.input);
        const out = {};
        for (const n of inputs) {
            out[n] = bad.has(n) ? '✗' : unplaced ? '' : '✓';
        }
        return out;
    }

    /** bindsYang: the template has a yang= attribute (a group bound to a schema path). */
    function bindsYang(template) {
        return /(?<=\s)yang\s*=/.test(template || '');
    }

    /**
     * rawTextProblem says why bytes can't be edited as text without changing
     * them (a text area holds a string, and saving encodes it as UTF-8 with
     * no BOM), or null when they can.
     */
    function rawTextProblem(bytes) {
        if (bytes.length >= 3 && bytes[0] === 0xef && bytes[1] === 0xbb && bytes[2] === 0xbf) {
            return 'it starts with a UTF-8 byte order mark';
        }
        try {
            new TextDecoder('utf-8', { fatal: true }).decode(bytes);
        } catch (err) {
            return "it isn't valid UTF-8";
        }
        return null;
    }

    // MODULE_FILE_RE is a standard module's file name: <module>@<revision>.yang.
    const MODULE_FILE_RE = /^[A-Za-z_][A-Za-z0-9_.-]*@[0-9]{4}-[0-9]{2}-[0-9]{2}\.yang$/;

    /** isLibraryModule reports whether p is a file of the library's yang/ folder. */
    function isLibraryModule(p) {
        return p.startsWith('yang/') && MODULE_FILE_RE.test(p.slice(5));
    }

    /** isBound reports whether a parser entry is bound to a standard YANG model (#633). */
    function isBound(entry) {
        return !!(entry && entry.binding && entry.binding.length);
    }

    function el(tag, attrs = {}, ...children) {
        const e = document.createElement(tag);
        for (const [k, v] of Object.entries(attrs)) {
            if (k === 'class') {
                e.className = v;
            } else if (k === 'text') {
                e.textContent = v;
            } else if (k.startsWith('on')) {
                e.addEventListener(k.slice(2), v);
            } else if (v !== undefined && v !== null && v !== false) {
                e.setAttribute(k, v === true ? '' : v);
            }
        }
        for (const c of children) {
            if (c !== null && c !== undefined) {
                e.append(c);
            }
        }
        return e;
    }

    function shortDigest(d) {
        return d ? d.replace(/^sha256:/, '').slice(0, 12) : '';
    }

    /**
     * isViewPath: a path of a parser's folder of the library's view,
     * <platform>/<software_version>/<command_stem>/<file>. A library is
     * arranged by command (ADR 0005); the engine puts each software
     * version's parser together in memory (engineView), and the editor
     * holds those folders beside the library's own files, to show and edit
     * a parser as one folder. Its edits are written to the library's own
     * files (engineWriteback).
     */
    function isViewPath(p) {
        const parts = p.split('/');
        return parts.length >= 4 && parts[1] !== 'commands' && parts[1] !== 'versions' && !parts[1].startsWith('.');
    }

    /** realOnly is a Map of the library's own files: files without the view. */
    function realOnly(files) {
        const out = new Map();
        for (const [p, b] of files) {
            if (!isViewPath(p)) {
                out.set(p, b);
            }
        }
        return out;
    }

    function filesObject(map) {
        const o = {};
        for (const [p, b] of map) {
            o[p] = b;
        }
        return o;
    }

    /** verdictOf reads a check result as `gottp test` prints it (LibraryDialogs.verdictOf). */
    const verdictOf = root.LibraryDialogs.verdictOf;

    const VERDICT_TEXT = {
        pass: 'passes',
        fail: 'fails',
        unapproved: 'has unapproved samples',
        'model-unapproved': 'unapproved: its template was generated (by a model or the heuristic generator) and no person has approved it (neither pass nor fail until approved)',
        unknown: 'not checked',
    };

    /** verdictKind is a verdict's colour in the status bar: pass, fail or unapproved. */
    function verdictKind(verdict) {
        return verdict === 'pass' || verdict === 'fail' ? verdict : 'unapproved';
    }

    /** A minimal line diff (LCS) for the conflict dialog. */
    function lineDiff(a, b) {
        const x = a.split('\n');
        const y = b.split('\n');
        if (x.length * y.length > 4e6) {
            return null;
        }
        const n = x.length;
        const m = y.length;
        const L = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
        for (let i = n - 1; i >= 0; i--) {
            for (let j = m - 1; j >= 0; j--) {
                L[i][j] = x[i] === y[j] ? L[i + 1][j + 1] + 1 : Math.max(L[i + 1][j], L[i][j + 1]);
            }
        }
        const out = [];
        let i = 0;
        let j = 0;
        while (i < n && j < m) {
            if (x[i] === y[j]) {
                out.push(['  ', x[i]]);
                i++;
                j++;
            } else if (L[i + 1][j] >= L[i][j + 1]) {
                out.push(['- ', x[i++]]);
            } else {
                out.push(['+ ', y[j++]]);
            }
        }
        while (i < n) {
            out.push(['- ', x[i++]]);
        }
        while (j < m) {
            out.push(['+ ', y[j++]]);
        }
        return out;
    }

    class LibraryMode {
        constructor(app) {
            this.app = app;
            this.session = null;
            this.store = null;
            this.files = null; // Map<path, Uint8Array>: the library as read or saved
            this.loaded = null; // the engine's load result
            this.problems = [];
            this.test = null; // the engine's test result
            this.checks = new Map(); // parser path → check result
            this.current = null; // the open parser's entry
            this.sample = null; // the open sample's name
            this.capture = null; // a multi-input parser's shown capture (input name)
            this.drafts = new Map(); // parser path → {template?, samples: {name: text}}
            this.applying = false; // true while the editor's panes are set from the library
            this.scratch = null; // the scratch pad, put aside
            this.verdictTimer = null;
            this.verdictSeq = 0;
            this.shownVerdict = null; // {path, kind, text}: the verdict on show, which a schema bind re-notes
            this.schemaNoteEl = null; // its note in the Library panel, if any
            this.busy = false;
            this.keys = null; // the anonymizer key store (KeyStore), opened on first use
            this.guardSeq = 0;
            this.setupDOM();
            // "+" on the sample tabs adds a sample to the open parser.
            if (this.app.inputTabs) {
                this.app.inputTabs.onAddSample = () => this.addSampleDialog();
            }
            this.restoreWorkingCopy();
        }

        isOpen() {
            return this.session !== null;
        }

        /** What the top bar's breadcrumb shows: library, platform, version, command and sample. */
        breadcrumbInfo() {
            const p = this.current && this.current.parser;
            return {
                library: (this.loaded && this.loaded.name) || null,
                platform: (p && p.platform) || null,
                version: (p && p.software_version) || null,
                command: (p && (p.command || p.name)) || null,
                sample: this.sample === undefined ? null : this.sample,
            };
        }

        /** show shows or hides a toolbar element and its menu item. */
        show(elem, on) {
            elem.hidden = !on;
            if (elem.parentElement && elem.parentElement.classList.contains('menu-item')) {
                elem.parentElement.hidden = !on;
            }
        }

        // ---- DOM --------------------------------------------------------

        setupDOM() {
            const $ = id => document.getElementById(id);
            this.ui = {
                badge: $('library-mode-badge'),
                save: $('library-save-button'),
                sidebar: $('library-sidebar'),
                name: $('library-name'),
                digest: $('library-digest'),
                summary: $('library-summary'),
                tree: $('library-tree'),
                problems: $('library-problems'),
                approvedPane: $('library-approved-pane'),
                verdict: $('library-verdict'),
                approved: $('library-approved'),
                parserTitle: $('library-parser-title'),
                parserInfo: $('library-parser-info'),
                exportBundle: $('library-export-bundle-btn'),
                zipInput: $('library-zip-input'),
                openFolder: $('library-open-folder-btn'),
                openWorkingCopy: $('library-open-working-copy-btn'),
                close: $('library-close-btn'),
                discard: $('library-discard-btn'),
                newLibrary: $('library-new-btn'),
                newParser: $('library-new-parser-btn'),
                addSample: $('library-add-sample-btn'),
                exportZip: $('library-export-zip-btn'),
                saveScratch: $('library-save-scratch-btn'),
                exportReports: $('library-export-reports-btn'),
                keyButton: $('library-key-btn'),
                guardButton: $('library-guard-btn'),
                keyInput: $('library-key-input'),
                approveSample: $('library-approve-sample-btn'),
                approveParser: $('library-approve-parser-btn'),
                guardLine: $('library-guard-line'),
                diff: $('library-diff'),
            };
            if (!('showDirectoryPicker' in window)) {
                this.ui.openFolder.classList.add('disabled');
                this.ui.openFolder.title = 'Opening a folder needs the File System Access API (Chromium browsers). Import a zip instead.';
            }
            this.ui.openFolder.addEventListener('click', e => {
                e.preventDefault();
                this.openFolder();
            });
            $('library-import-zip-btn').addEventListener('click', e => {
                e.preventDefault();
                this.ui.zipInput.value = '';
                this.ui.zipInput.click();
            });
            this.ui.zipInput.addEventListener('change', () => {
                const f = this.ui.zipInput.files && this.ui.zipInput.files[0];
                if (f) {
                    this.importZip(f);
                }
            });
            this.ui.openWorkingCopy.addEventListener('click', e => {
                e.preventDefault();
                this.openWorkingCopy();
            });
            this.ui.close.addEventListener('click', e => {
                e.preventDefault();
                this.close();
            });
            this.ui.discard.addEventListener('click', e => {
                e.preventDefault();
                this.discardWorkingCopy();
            });
            this.ui.save.addEventListener('click', () => this.saveCurrent());
            const menu = (elem, fn) => elem.addEventListener('click', e => {
                e.preventDefault();
                fn();
            });
            menu(this.ui.newLibrary, () => this.newLibrary());
            menu(this.ui.newParser, () => this.newParserDialog());
            menu(this.ui.addSample, () => this.addSampleDialog());
            menu(this.ui.exportZip, () => this.exportZip());
            if (this.ui.saveScratch) {
                menu(this.ui.saveScratch, () => this.saveScratchAsParser());
            }
            menu(this.ui.exportReports, () => this.exportReports());
            if (this.ui.exportBundle) {
                menu(this.ui.exportBundle, () => this.exportBundleDialog());
            }
            menu(this.ui.keyButton, () => this.keyDialog());
            menu(this.ui.guardButton, () => this.guardAction('all', null));
            this.ui.keyInput.addEventListener('change', () => {
                const f = this.ui.keyInput.files && this.ui.keyInput.files[0];
                if (f) {
                    this.importKeyFile(f);
                }
            });
            this.ui.approveSample.addEventListener('click', () => this.approveCurrent(false));
            this.ui.approveParser.addEventListener('click', () => this.approveCurrent(true));

            document.addEventListener('keydown', e => {
                const isMac = navigator.platform.toUpperCase().indexOf('MAC') >= 0;
                const mod = isMac ? e.metaKey : e.ctrlKey;
                if (mod && (e.key === 's' || e.key === 'S') && this.isOpen()) {
                    e.preventDefault();
                    this.saveCurrent();
                }
            });
            window.addEventListener('beforeunload', e => {
                if (this.isOpen() && this.unsavedParsers().length > 0) {
                    e.preventDefault();
                    e.returnValue = '';
                }
            });
            window.addEventListener('focus', () => this.rescan());
            document.addEventListener('visibilitychange', () => {
                if (document.visibilityState === 'visible') {
                    this.rescan();
                }
            });
            this.updateMenu();
        }

        async workingCopyStore() {
            if (!this.wcStore) {
                this.wcStore = await WorkingCopyStore.open(indexedDB);
            }
            return this.wcStore;
        }

        async updateMenu() {
            const open = this.isOpen();
            this.ui.close.style.display = open ? '' : 'none';
            for (const item of [this.ui.newParser, this.ui.addSample, this.ui.saveScratch, this.ui.exportZip, this.ui.exportReports, this.ui.exportBundle, this.ui.guardButton, this.ui.keyButton]) {
                if (item) {
                    item.style.display = open ? '' : 'none';
                }
            }
            let hasWC = false;
            try {
                hasWC = await (await this.workingCopyStore()).hasLibrary();
            } catch (err) {
                hasWC = false;
            }
            const wcOpen = open && this.store !== null && this.store === this.wcStore;
            this.ui.openWorkingCopy.style.display = hasWC && !wcOpen ? '' : 'none';
            this.ui.discard.style.display = hasWC ? '' : 'none';
        }

        notify(message, type = 'info') {
            this.app.showNotification(message, type);
        }

        // ---- Opening and closing ----------------------------------------

        confirmDropUnsaved(action) {
            const unsaved = this.unsavedParsers();
            if (unsaved.length === 0) {
                return true;
            }
            return window.confirm(`${unsaved.length} parser${unsaved.length > 1 ? 's have' : ' has'} unsaved changes (${unsaved.join(', ')}). ${action} anyway and lose them?`);
        }

        async openFolder() {
            if (!('showDirectoryPicker' in window)) {
                this.notify('Opening a folder needs the File System Access API (Chromium browsers). Import a zip instead.', 'warning');
                return;
            }
            if (!this.confirmDropUnsaved('Open another library')) {
                return;
            }
            let dir;
            try {
                dir = await window.showDirectoryPicker({ id: 'gottp-library', mode: 'readwrite' });
            } catch (err) {
                return; // cancelled
            }
            try {
                const store = new FolderStore(dir);
                if ((await store.readFile('library.yaml')) === null) {
                    this.notify(`${dir.name} holds no library.yaml at its root: choose a parser library's root folder`, 'error');
                    return;
                }
                await this.openStore(store);
            } catch (err) {
                this.notify(`Couldn't open ${dir.name}: ${err.message}`, 'error');
            }
        }

        /**
         * importZip imports a library zip into the working copy. The working
         * copy is replaced only once the engine has read the whole zip, in
         * one transaction; the open library is left only after that, so a
         * failed import leaves everything as it was and says why.
         */
        async importZip(file) {
            if (!this.confirmDropUnsaved('Import a zip')) {
                return;
            }
            let wc;
            try {
                wc = await this.workingCopyStore();
                if (await wc.hasLibrary()) {
                    const changed = await wc.changedSinceExport();
                    const note = changed ? ' It has changes since it was last exported.' : '';
                    if (!window.confirm(`Importing ${file.name} replaces the working copy kept in this browser.${note} Replace it?`)) {
                        return;
                    }
                }
                const bytes = new Uint8Array(await file.arrayBuffer());
                const res = await wasmBridge.engineImportZip(bytes);
                if (res.error || !res.files) {
                    this.showProblemsDialog(`Couldn't import ${file.name}: nothing was imported`, res.error, res.problems);
                    return;
                }
                await wc.replaceAll(new Map(Object.entries(res.files)), { name: file.name, zip: true });
                this.importedDigest = res.result.digest;
            } catch (err) {
                this.showProblemsDialog(`Couldn't import ${file.name}: nothing was imported, and the working copy is as it was`, err.message, []);
                return;
            }
            if (this.isOpen()) {
                this.leave();
            }
            try {
                if (await this.openStore(wc)) {
                    this.notify(`Imported ${file.name} (${shortDigest(this.importedDigest)}) into the working copy`, 'success');
                }
            } catch (err) {
                this.notify(`Imported ${file.name} into the working copy, but couldn't open it: ${err.message}. Try Library → Open working copy.`, 'error');
            }
            this.updateMenu();
        }

        async openWorkingCopy() {
            if (!this.confirmDropUnsaved('Open the working copy')) {
                return;
            }
            const wc = await this.workingCopyStore();
            if (!(await wc.hasLibrary())) {
                this.notify('No working copy is kept in this browser', 'warning');
                return;
            }
            await this.openStore(wc);
        }

        async restoreWorkingCopy() {
            let flag = null;
            try {
                flag = localStorage.getItem(OPEN_KEY);
            } catch (err) {
                flag = null;
            }
            if (flag !== 'zip') {
                return;
            }
            try {
                const wc = await this.workingCopyStore();
                if (await wc.hasLibrary()) {
                    await wasmBridge.init();
                    await this.openStore(wc);
                    return;
                }
            } catch (err) {
                console.error('Reopening the working copy failed:', err);
            }
            localStorage.removeItem(OPEN_KEY);
        }

        async discardWorkingCopy() {
            const wc = await this.workingCopyStore();
            const changed = await wc.changedSinceExport();
            const note = changed ? ' It has changes since it was last exported, which will be lost.' : '';
            if (!window.confirm(`Discard the working copy kept in this browser?${note}`)) {
                return;
            }
            if (this.isOpen() && this.store === wc) {
                this.leave();
            }
            await wc.clear();
            this.notify('Working copy discarded', 'info');
            this.updateMenu();
        }

        close() {
            if (!this.isOpen() || !this.confirmDropUnsaved('Close the library')) {
                return;
            }
            this.leave();
            this.updateMenu();
        }

        /** leave closes the open library and puts the scratch pad back. */
        leave() {
            this.session = null;
            this.store = null;
            this.files = null;
            this.loaded = null;
            this.test = null;
            this.checks = new Map();
            this.current = null;
            this.sample = null;
            this.capture = null;
            this.drafts = new Map();
            try {
                localStorage.removeItem(OPEN_KEY);
            } catch (err) {
                // storage unavailable: nothing to forget
            }
            document.body.classList.remove('library-open');
            this.ui.sidebar.hidden = true;
            this.ui.approvedPane.hidden = true;
            this.show(this.ui.badge, false);
            this.show(this.ui.save, false);
            this.clearMarkers();
            this.guardSeq++;
            this.setGuardMarks([], null);
            this.pendingWayOut = null;
            this.app.setLibraryProblems([], [], null);
            this.app.setLibraryCompare(null, null);
            this.shownVerdict = null;
            this.app.setLibraryVerdict(null);
            // The last parse was of the library's sample.
            this.app.clearParseProblems();
            if (typeof inputEditor !== 'undefined' && inputEditor) {
                inputEditor.updateOptions({ readOnly: false });
            }
            if (typeof templateEditor !== 'undefined' && templateEditor) {
                templateEditor.updateOptions({ readOnly: false });
            }
            this.restoreScratch();
            // With no scratch pad put aside, the tabs still leave the samples.
            if (this.app.inputTabs.isSampleMode()) {
                this.app.inputTabs.showScratch();
            }
            this.app.shell && this.app.shell.libraryChanged();
        }

        putScratchAside() {
            if (this.scratch) {
                return;
            }
            const s = this.app.state;
            // Each input's samples too (#585), as a workspace keeps them.
            const saved = typeof this.app.savedInputs === 'function' ? this.app.savedInputs() : { inputs: s.inputs };
            this.scratch = {
                template: s.template,
                inputs: { ...saved.inputs },
                inputSamples: saved.inputSamples,
                yangModules: { ...s.yangModules },
            };
        }

        restoreScratch() {
            if (!this.scratch) {
                return;
            }
            const sc = this.scratch;
            this.scratch = null;
            this.applying = true;
            try {
                templateEditor.setValue(sc.template);
                // The scratch pad's input tabs come back, text, samples and tab.
                this.app.inputTabs.showScratch(sc.inputs, sc.inputSamples);
            } finally {
                this.applying = false;
            }
            this.app.state.template = sc.template;
            this.app.state.inputs = this.app.inputTabs.values();
            this.app.state.yangModules = sc.yangModules;
            this.app.state.compiledTemplate = null;
            this.app.state.templateCacheKey = null;
            this.app.updateYANGModulesList();
            this.app.saveStateToStorage();
        }

        async openStore(store) {
            if (this.isOpen()) {
                this.leave();
            }
            this.putScratchAside();
            this.store = store;
            this.session = new LibrarySession(store);
            this.session.toReal = cs => this.realChangeSet(cs);
            try {
                this.files = await this.session.open();
            } catch (err) {
                this.session = null;
                this.store = null;
                this.restoreScratch();
                this.notify(`Couldn't read the library: ${err.message}`, 'error');
                return false;
            }
            try {
                localStorage.setItem(OPEN_KEY, store === this.wcStore ? 'zip' : '');
            } catch (err) {
                // storage unavailable: the working copy won't reopen on reload
            }
            document.body.classList.add('library-open');
            this.ui.sidebar.hidden = false;
            this.ui.approvedPane.hidden = false;
            this.show(this.ui.badge, true);
            this.show(this.ui.save, true);
            await this.refresh();
            const first = this.loaded && this.loaded.parsers[0];
            if (first) {
                this.selectParser(first.parser.path);
            } else {
                this.showEmptyParser();
            }
            this.updateMenu();
            return true;
        }

        /**
         * withView makes files the library's own files, with what the last
         * save wrote, and each parser's folder of the library's view
         * (engineView) beside them.
         */
        async withView() {
            if (this.session && !this.session.toReal) {
                this.session.toReal = cs => this.realChangeSet(cs);
            }
            const real = realOnly(this.files);
            const written = this.session && this.session.written;
            if (written) {
                for (const f of written) {
                    if (f.data === null) {
                        real.delete(f.path);
                    } else if (!isViewPath(f.path)) {
                        real.set(f.path, f.data);
                    }
                }
                this.session.written = null;
            }
            const view = await wasmBridge.engineView(filesObject(real));
            if (view.files) {
                for (const [p, b] of Object.entries(view.files)) {
                    real.set(p, b);
                }
            }
            this.files = real;
        }

        /**
         * realChangeSet maps a change set's files written to parser folders
         * of the library's view to the library's own files (engineWriteback):
         * what the session writes.
         */
        async realChangeSet(changeSet) {
            return root.LibrarySteps.toReal(wasmBridge, realOnly(this.files), changeSet);
        }

        /** refresh asks the engine for the tree, the digest and the test results. */
        async refresh() {
            await this.withView();
            const files = filesObject(this.files);
            const load = await wasmBridge.engineLoad(files);
            if (load.error) {
                this.loaded = null;
                this.problems = load.problems.length ? load.problems : [{ path: '.', message: load.error }];
            } else {
                this.loaded = load.result;
                this.problems = load.problems;
            }
            const test = await wasmBridge.engineTest(files, {});
            this.test = test.error ? null : test.result;
            this.checks = new Map();
            if (this.test) {
                for (const c of this.test.parsers) {
                    this.checks.set(c.parser.path, c);
                }
            }
            if (this.current && this.loaded) {
                this.current = this.loaded.parsers.find(p => p.parser.path === this.current.parser.path) || null;
            }
            await this.renderHeader();
            this.renderTree();
            this.renderProblems(test.error);
        }

        // ---- Rendering --------------------------------------------------

        async renderHeader() {
            const st = await this.store.status();
            const badge = badgeOf(st);
            this.ui.badge.textContent = badge.text;
            this.ui.badge.dataset.kind = st.kind;
            this.ui.badge.title = badge.title;
            const l = this.loaded;
            this.ui.name.textContent = l ? (l.name || '(unnamed library)') : '(library does not load)';
            this.ui.digest.textContent = l && l.digest ? shortDigest(l.digest) : '';
            this.ui.digest.title = l && l.digest ? `Library digest ${l.digest}` : '';
            const sum = this.test && this.test.summary;
            this.ui.summary.textContent = sum
                ? `${sum.parsers_passed}/${sum.parsers} parsers pass · ${sum.samples_unapproved} unapproved`
                : '';
            this.app.shell && this.app.shell.libraryChanged();
        }

        /**
         * renderTree draws the library arranged by command (ADR 0005):
         * platform → command → its templates and schema revisions, each
         * with the software versions that use it, its samples per software
         * version (each version's parser, marked by the test runner), and
         * the platform's version lists. The model is LibraryTree's, read
         * from the engine's load result.
         */
        renderTree() {
            const tree = this.ui.tree;
            tree.replaceChildren();
            if (!this.loaded) {
                return;
            }
            this.tree = Tree.build(this.loaded);
            const byPath = new Map(this.loaded.parsers.map(p => [p.parser.path, p]));
            const group = (title, cls, items) => el('li', { class: `lib-node lib-group ${cls}` },
                el('div', { class: 'lib-label lib-group-label', text: title }), el('ul', {}, ...items));
            for (const pl of this.tree) {
                const cmds = [];
                for (const c of pl.commands) {
                    const templates = c.templates.map(t => el('li', { class: 'lib-node lib-template', 'data-ref': t.ref },
                        el('div', { class: 'lib-label' },
                            el('button', {
                                class: 'lib-label lib-template-button',
                                text: `Template ${t.number}`,
                                title: `${t.path}: ${Tree.usersText(t.users)}${t.schema ? `; fills schema revision ${t.schema}` : ''}`,
                                onclick: () => this.openTemplate(t),
                            }),
                            el('span', { class: 'lib-muted lib-users', text: ` ${Tree.usersText(t.users)}` }),
                            t.users.length > 0 ? el('button', {
                                class: 'lib-mini-button',
                                text: 'Approve…',
                                title: `Approve template ${t.number} for every software version that uses it (${t.users.map(u => u.software_version).join(', ')})`,
                                onclick: () => this.approveTemplateDialog(t),
                            }) : null)));
                    const revisions = c.revisions.map(r => el('li', { class: 'lib-node lib-revision' },
                        el('div', {
                            class: 'lib-label',
                            title: `${r.path}: ${r.published ? `published ${r.published}; it never changes` : 'draft (no date until a bundle export records one)'}`,
                        },
                        el('button', {
                            class: 'lib-label lib-template-button',
                            text: `Revision ${r.number}`,
                            title: `View ${r.path}: its YANG tree and source`,
                            onclick: () => this.viewYANG(r.path),
                        }),
                        el('span', { class: 'lib-muted', text: ` ${r.published ? `· published ${r.published}` : '· draft'} · ${Tree.usersText(r.users)}` }))));
                    const versions = c.versions.map(v => {
                        const entry = v.parser && byPath.get(v.parser);
                        const head = entry ? this.parserNode(entry, `${v.software_version}`) : el('li', { class: 'lib-node lib-parser lib-broken' },
                            el('div', { class: 'lib-label', text: v.software_version, title: v.parser ? `${v.parser} doesn't load (see the problems above)` : `No version list names ${c.stem} for ${v.software_version}` }));
                        head.append(el('div', { class: 'lib-muted lib-pointer', text: v.template ? `template ${v.template}${v.schema ? ` · revision ${v.schema}` : ''} · ${v.samples.length} sample${v.samples.length === 1 ? '' : 's'}` : `${v.samples.length} sample${v.samples.length === 1 ? '' : 's'}` }));
                        return head;
                    });
                    const parts = [group('Templates', 'lib-templates', templates)];
                    if (revisions.length) {
                        parts.push(group('Schema revisions', 'lib-revisions', revisions));
                    }
                    parts.push(group('Software versions', 'lib-versions', versions));
                    cmds.push(el('li', { class: 'lib-node lib-command-node', 'data-dir': c.dir },
                        el('div', {
                            class: 'lib-label lib-command-title',
                            text: c.title,
                            title: c.multi ? `${c.dir} (reads ${Object.keys(c.inputs || {}).join(', ')})` : c.dir,
                        }),
                        el('ul', {}, ...parts)));
                }
                const lists = pl.lists.map(l => el('li', { class: 'lib-node lib-list' },
                    el('div', {
                        class: 'lib-label',
                        title: `${l.path}${l.based_on ? ` (started from ${l.based_on})` : ''}`,
                    },
                    el('span', { text: l.software_version }),
                    el('span', { class: 'lib-muted', text: ` ${l.commands.map(x => `${x.stem}: template ${x.template}${x.schema ? `, revision ${x.schema}` : ''}`).join('; ') || 'no commands'}${l.based_on ? ` · based on ${l.based_on}` : ''}` }))));
                tree.append(el('li', { class: 'lib-node lib-platform' },
                    el('div', { class: 'lib-label', text: pl.name, title: pl.dir }),
                    el('ul', {},
                        group('Commands', 'lib-commands', cmds),
                        group('Version lists', 'lib-lists', lists))));
            }
            // The library's yang/ folder: the standard modules it stores.
            const modules = this.files ? [...this.files.keys()].filter(isLibraryModule).sort() : [];
            if (modules.length) {
                tree.append(el('li', { class: 'lib-node lib-platform lib-yang-folder' },
                    el('div', { class: 'lib-label', text: 'yang/', title: 'The standard YANG modules the library stores' }),
                    el('ul', {}, ...modules.map(p => el('li', { class: 'lib-node lib-yang-module' },
                        el('button', {
                            class: 'lib-label lib-template-button',
                            text: p.slice(5),
                            title: `View ${p}: its YANG tree and source`,
                            onclick: () => this.viewYANG(p),
                        }))))));
            }
        }

        /**
         * openTemplate opens a template through a software version that
         * uses it (the open parser's, if it is one of them, else the
         * first): a template is edited and saved through a version, and
         * the parser pane names every version that uses it.
         */
        openTemplate(t) {
            if (t.users.length === 0) {
                this.notify(`Template ${t.number} isn't used by any software version, so it has no parser to open it in.`, 'info');
                return;
            }
            const cur = this.current && this.current.parser.path;
            const u = t.users.find(x => x.parser === cur) || t.users[0];
            if (u.parser !== cur) {
                this.selectParser(u.parser);
            }
        }

        parserNode(p, label) {
            const path = p.parser.path;
            const verdict = verdictOf(this.checks.get(path));
            const unsaved = this.isUnsaved(path);
            const li = el('li', {
                class: `lib-node lib-parser${this.current && this.current.parser.path === path ? ' active' : ''}`,
                'data-path': path,
                'data-label': label || '',
            },
            el('button', {
                class: 'lib-label lib-parser-button',
                title: `${path}: ${VERDICT_TEXT[verdict]}${unsaved ? ' (unsaved changes)' : ''}`,
                onclick: () => this.selectParser(path),
            },
            el('span', { class: `lib-dot lib-${verdict}`, 'aria-label': VERDICT_TEXT[verdict] }),
            el('span', { class: 'lib-command', text: label || p.parser.command || p.parser.name }),
            // A multi-input parser is listed once, by its name, with how
            // many commands it reads.
            isMultiInput(p) ? el('span', { class: 'lib-inputs-count lib-muted', text: ` (${inputNamesOf(p).length} inputs)`, title: inputNamesOf(p).map(n => `${n}: ${p.inputs[n]}`).join('\n') }) : null,
            unsaved ? el('span', { class: 'lib-unsaved', text: '●', 'aria-label': 'unsaved changes' }) : null));
            return li;
        }

        renderProblems(testError) {
            const box = this.ui.problems;
            box.replaceChildren();
            const items = this.problems.slice();
            if (this.test) {
                for (const p of this.test.problems) {
                    if (!items.some(q => q.path === p.path && q.message === p.message)) {
                        items.push(p);
                    }
                }
            }
            if (testError) {
                items.push({ path: '.', message: testError });
            }
            this.app.shell && this.app.shell.setRailBadge('library', items.length);
            if (items.length === 0) {
                box.hidden = true;
                return;
            }
            box.hidden = false;
            box.append(el('div', { class: 'lib-problems-title', text: `The library is broken (${items.length} problem${items.length > 1 ? 's' : ''})` }));
            const ul = el('ul');
            for (const p of items) {
                ul.append(el('li', {}, el('code', { text: p.path }), document.createTextNode(`: ${p.message}`)));
            }
            box.append(ul);
        }

        updateTreeMarks() {
            for (const li of this.ui.tree.querySelectorAll('.lib-parser')) {
                const path = li.dataset.path;
                const p = this.loaded && this.loaded.parsers.find(q => q.parser.path === path);
                if (p) {
                    // The tree's own lines under the parser (its pointers)
                    // stay; the mark and the label are drawn again.
                    const fresh = this.parserNode(p, li.dataset.label || '');
                    fresh.append(...[...li.children].slice(1));
                    li.replaceWith(fresh);
                }
            }
            this.ui.save.classList.toggle('unsaved', !!this.current && this.isUnsaved(this.current.parser.path));
            this.ui.save.disabled = !this.current || !this.isUnsaved(this.current.parser.path);
        }

        showEmptyParser() {
            this.current = null;
            this.ui.parserTitle.textContent = 'No parser';
            this.app.inputTabs.showSamples([], null, () => {}, '');
            this.ui.verdict.replaceChildren(el('div', { class: 'lib-muted', text: 'This library has no parsers yet.' }));
            this.ui.approved.textContent = '';
            this.ui.diff.replaceChildren();
            this.updateTreeMarks();
            this.app.shell && this.app.shell.libraryChanged();
        }

        // ---- Parsers and samples ----------------------------------------

        fileText(path) {
            const b = path && this.files.get(path);
            return b ? dec(b) : null;
        }

        draftOf(path) {
            if (!this.drafts.has(path)) {
                // captures: a multi-input parser's edited captures, by set
                // and input ({set: {input: text}}). schema: the schema
                // Infer schema bound for the parser ({module, schema}),
                // kept with the template's yang= edits until
                // saved or unbound, whatever parser is open meanwhile.
                this.drafts.set(path, { template: null, samples: {}, captures: {}, schema: null });
            }
            return this.drafts.get(path);
        }

        templateText(entry) {
            const d = this.drafts.get(entry.parser.path);
            return d && d.template !== null ? d.template : this.fileText(entry.template) || '';
        }

        sampleText(entry, name) {
            const d = this.drafts.get(entry.parser.path);
            if (d && Object.prototype.hasOwnProperty.call(d.samples, name)) {
                return d.samples[name];
            }
            const s = entry.samples.find(x => x.name === name);
            return s ? this.fileText(s.path) || '' : '';
        }

        /**
         * sampleBytes is what the engine parses for a sample: the edited
         * text when the person edited it, and otherwise the file's own
         * bytes, untouched (no decoding round trip).
         */
        sampleBytes(entry, name) {
            const d = this.drafts.get(entry.parser.path);
            if (d && Object.prototype.hasOwnProperty.call(d.samples, name)) {
                return enc(d.samples[name]);
            }
            const s = entry.samples.find(x => x.name === name);
            return (s && this.files.get(s.path)) || new Uint8Array(0);
        }

        /** sampleProblem says why the open sample can't be edited as text, or null. */
        sampleProblem(entry, name) {
            if (isMultiInput(entry)) {
                return null; // a set's captures each have their own (captureProblem)
            }
            const s = entry && name !== null ? entry.samples.find(x => x.name === name) : null;
            const b = s && this.files.get(s.path);
            return b ? rawTextProblem(b) : null;
        }

        // ---- A multi-input parser's sample sets ---------------------------

        /** capturePath is the file of a set's capture of input, or null. */
        capturePath(entry, set, input) {
            const s = entry && set !== null ? entry.samples.find(x => x.name === set) : null;
            return (s && s.inputs && s.inputs[input]) || null;
        }

        /** capturesDraft is the edited captures of a set, {input: text}, or null. */
        capturesDraft(entry, set) {
            const d = this.drafts.get(entry.parser.path);
            const c = d && d.captures && d.captures[set];
            return c || null;
        }

        /** captureText is a capture's text as edited, or as read. */
        captureText(entry, set, input) {
            const c = this.capturesDraft(entry, set);
            if (c && Object.prototype.hasOwnProperty.call(c, input)) {
                return c[input];
            }
            return this.fileText(this.capturePath(entry, set, input)) || '';
        }

        /**
         * captureBytes is what the engine parses for a capture: the edited
         * text when the person edited it, and otherwise the file's own
         * bytes, untouched.
         */
        captureBytes(entry, set, input) {
            const c = this.capturesDraft(entry, set);
            if (c && Object.prototype.hasOwnProperty.call(c, input)) {
                return enc(c[input]);
            }
            return this.files.get(this.capturePath(entry, set, input)) || new Uint8Array(0);
        }

        /** captureProblem says why a capture can't be edited as text, or null. */
        captureProblem(entry, set, input) {
            const b = this.files.get(this.capturePath(entry, set, input));
            return b ? rawTextProblem(b) : null;
        }

        /** setInputs is the open set's captures as text, {input: text}, in the engine's input order. */
        setInputs(entry, set) {
            const out = {};
            for (const n of inputNamesOf(entry)) {
                out[n] = set === null ? '' : this.captureText(entry, set, n);
            }
            return out;
        }

        /**
         * draftSchema is the schema the Generate panel's Infer schema bound
         * for the parser at path ({module, schema}), kept in its draft, or
         * null.
         */
        draftSchema(path) {
            const d = this.drafts.get(path);
            return (d && d.schema) || null;
        }

        /**
         * setDraftSchema keeps (or, with null, drops) the schema Infer
         * schema bound for the parser at path, as an unsaved edit of the
         * parser beside its template's (single-command and multi-input
         * alike, #536). The verdict checks the parser as edited, so it runs
         * again when the parser is open; the Generate panel calls this once
         * per bind or unbind, after it has put the yang= template in place.
         */
        setDraftSchema(path, bound) {
            if (bound) {
                this.draftOf(path).schema = { module: bound.module, schema: bound.schema };
            } else if (this.drafts.has(path)) {
                this.drafts.get(path).schema = null;
            }
            this.updateTreeMarks();
            if (this.isOpen() && this.current && this.current.parser.path === path) {
                clearTimeout(this.verdictTimer);
                this.runVerdict();
            }
        }

        /**
         * boundSchema is the schema Infer schema bound for a parser (its
         * draft's), when it differs from its schema.yang: saved with the
         * parser by Save parser, and checked by the verdict. null otherwise.
         */
        boundSchema(entry) {
            const bound = this.draftSchema(entry.parser.path);
            if (!bound || bound.schema === (this.fileText(entry.schema) || '')) {
                return null;
            }
            return bound.schema;
        }

        /**
         * multiChangeSet is changeSetOf for a multi-input parser: as files,
         * the template and a bound schema when they differ and each edited
         * capture; as reads, the unedited captures of each set with an
         * edited one. A set is saved as one change set, refused whole when
         * any of its captures changed on disk since it was read, and its
         * unedited captures aren't rewritten. Once the library is reloaded,
         * their new contents are what the save is made from.
         */
        multiChangeSet(entry, d) {
            const out = [];
            const reads = [];
            if (d.template !== null && d.template !== (this.fileText(entry.template) || '')) {
                out.push({ path: entry.template, data: enc(d.template) });
            }
            const schema = this.boundSchema(entry);
            if (schema !== null) {
                out.push({ path: `${entry.parser.path}/schema.yang`, data: enc(schema) });
            }
            const inputs = inputNamesOf(entry);
            for (const s of entry.samples) {
                const c = (d.captures || {})[s.name];
                if (!c || !s.inputs) {
                    continue;
                }
                const edited = n => Object.prototype.hasOwnProperty.call(c, n) && c[n] !== (this.fileText(s.inputs[n]) || '');
                if (!inputs.some(edited)) {
                    continue;
                }
                for (const n of inputs) {
                    if (edited(n)) {
                        out.push({ path: s.inputs[n], data: enc(c[n]) });
                    } else {
                        reads.push(s.inputs[n]);
                    }
                }
            }
            return { files: out, reads };
        }

        /**
         * changeSetOf is what Save writes for a parser: {files, reads}, its
         * edited files that differ from the library, and the files they were
         * made from that aren't written (a multi-input parser's unedited
         * captures of an edited set).
         */
        changeSetOf(path) {
            const entry = this.loaded && this.loaded.parsers.find(p => p.parser.path === path);
            const d = this.drafts.get(path);
            if (!entry || !d) {
                return { files: [], reads: [] };
            }
            if (isMultiInput(entry)) {
                return this.multiChangeSet(entry, d);
            }
            const out = [];
            if (d.template !== null && d.template !== (this.fileText(entry.template) || '')) {
                out.push({ path: entry.template, data: enc(d.template) });
            }
            const schema = this.boundSchema(entry);
            if (schema !== null) {
                out.push({ path: `${entry.parser.path}/schema.yang`, data: enc(schema) });
            }
            for (const s of entry.samples) {
                if (Object.prototype.hasOwnProperty.call(d.samples, s.name) && d.samples[s.name] !== (this.fileText(s.path) || '')) {
                    out.push({ path: s.path, data: enc(d.samples[s.name]) });
                }
            }
            return { files: out, reads: [] };
        }

        /** changedFiles lists a parser's edited files that differ from the library. */
        changedFiles(path) {
            return this.changeSetOf(path).files;
        }

        isUnsaved(path) {
            return this.changedFiles(path).length > 0;
        }

        unsavedParsers() {
            return [...this.drafts.keys()].filter(p => this.isUnsaved(p));
        }

        selectParser(path) {
            const entry = this.loaded && this.loaded.parsers.find(p => p.parser.path === path);
            if (!entry) {
                return;
            }
            this.current = entry;
            this.ui.parserTitle.textContent = path;
            this.ui.parserTitle.title = `${entry.parser.platform} · ${entry.parser.software_version} · ${entry.parser.command || entry.parser.name}`;
            const multi = isMultiInput(entry);
            if (multi) {
                this.ui.parserTitle.title += ` (reads ${inputNamesOf(entry).map(n => `${n}: ${entry.inputs[n]}`).join('; ')})`;
            }

            // The schema goes in the YANG modules dialog, as the only module.
            const yang = {};
            const schema = this.fileText(entry.schema);
            if (schema !== null) {
                // The engine's reading of the module name (comments are
                // comments to its YANG parser); a schema it can't read gets
                // the command stem, and gate 2 says what's wrong.
                yang[entry.schema_module || this.app.extractYANGModuleName(schema, entry.parser.command_stem)] = schema;
            }
            // A bound schema, unsaved, is its module.
            const drafted = this.draftSchema(path);
            if (drafted) {
                for (const k of Object.keys(yang)) {
                    delete yang[k];
                }
                yang[drafted.module] = drafted.schema;
            }
            this.app.state.yangModules = yang;
            this.app.updateYANGModulesList();

            // The Input pane's tabs are the samples, marked as the check
            // left them; for a multi-input parser, the set picker (marked
            // so) and the open set's captures (selectSample draws them).
            const keep = entry.samples.find(s => s.name === this.sample);
            const check = this.checks.get(path);
            const marks = entry.samples.map(s => ({ name: s.name, mark: markOf(check && check.samples.find(x => x.sample === s.name)) }));
            if (!multi) {
                // A single-command parser is one input, its command; its
                // samples (samples/<sv>/) are that input's samples (#585).
                this.app.inputTabs.showSamples(marks, keep ? keep.name : (entry.samples[0] ? entry.samples[0].name : null), name => this.selectSample(name), entry.parser.command || entry.parser.path);
            }

            this.applying = true;
            try {
                templateEditor.setValue(this.templateText(entry));
                templateEditor.updateOptions({ readOnly: false });
            } finally {
                this.applying = false;
            }
            this.app.state.template = this.templateText(entry);
            this.app.state.compiledTemplate = null;
            this.app.state.templateCacheKey = null;

            this.selectSample(keep ? keep.name : (entry.samples[0] ? entry.samples[0].name : null));
            this.renderParserInfo();
            this.updateTreeMarks();
            this.app.shell && this.app.shell.libraryChanged();
        }

        selectSample(name) {
            const entry = this.current;
            if (isMultiInput(entry)) {
                this.selectSet(name);
                return;
            }
            this.sample = name;
            this.app.inputTabs.markSelected(name);
            const text = name === null ? '' : this.sampleText(entry, name);
            // A sample that a text area can't hold byte for byte is shown,
            // and parsed from its own bytes, but not edited.
            const problem = this.sampleProblem(entry, name);
            this.applying = true;
            try {
                inputEditor.setValue(text);
                inputEditor.updateOptions({ readOnly: problem !== null });
            } finally {
                this.applying = false;
            }
            if (problem !== null) {
                this.notify(`Sample ${name} is shown read-only: ${problem}, so editing it here would change its bytes`, 'warning');
            }
            this.app.state.inputs = { Default_Input: text };
            this.renderParserInfo();
            this.showApproved();
            this.runVerdict();
            if (this.app.state.template.trim().length >= 3) {
                this.app.process();
            }
            this.app.shell && this.app.shell.libraryChanged();
        }

        /**
         * selectSet opens a multi-input parser's sample set: the set picker
         * shows it, the tabs become its captures (one per declared input,
         * the shown one kept when the set has it), and the parse, the
         * verdict and the approved output are the set's.
         */
        selectSet(name) {
            const entry = this.current;
            this.sample = name;
            const inputs = inputNamesOf(entry);
            if (!this.capture || !inputs.includes(this.capture)) {
                this.capture = inputs[0] || null;
            }
            const check = this.checks.get(entry.parser.path);
            this.app.inputTabs.showCaptures(
                entry.samples.map(s => ({ name: s.name, mark: markOf(check && check.samples.find(x => x.sample === s.name)) })),
                name, set => this.selectSample(set),
                inputs.map(n => ({ name: n, mark: '' })), this.capture, input => this.selectCapture(input));
            this.showCapture();
            // The parse is of the whole set: every capture under its
            // input's name, as the engine parses it.
            this.app.state.inputs = this.setInputs(entry, name);
            this.showApproved();
            this.runVerdict();
            if (this.app.state.template.trim().length >= 3) {
                this.app.process();
            }
            this.app.shell && this.app.shell.libraryChanged();
        }

        /** showCapture puts the open set's shown capture in the input editor. */
        showCapture() {
            const entry = this.current;
            const set = this.sample;
            const input = this.capture;
            const text = set === null || input === null ? '' : this.captureText(entry, set, input);
            const problem = set === null || input === null ? null : this.captureProblem(entry, set, input);
            this.applying = true;
            try {
                inputEditor.setValue(text);
                inputEditor.updateOptions({ readOnly: set === null || problem !== null });
            } finally {
                this.applying = false;
            }
            if (problem !== null) {
                this.notify(`The ${input} capture of sample set ${set} is shown read-only: ${problem}, so editing it here would change its bytes`, 'warning');
            }
        }

        /**
         * selectCapture shows another capture of the open set: its text,
         * its source-map decorations (the set's last parse covers every
         * capture), and its own failure and guard marks.
         */
        selectCapture(input) {
            const entry = this.current;
            if (!isMultiInput(entry) || !inputNamesOf(entry).includes(input)) {
                return;
            }
            this.capture = input;
            this.app.inputTabs.markCapture(input);
            this.showCapture();
            if (typeof this.app.refreshInputView === 'function') {
                this.app.refreshInputView();
            }
            this.runVerdict();
            this.app.shell && this.app.shell.libraryChanged();
        }

        showApproved() {
            const entry = this.current;
            const s = entry && entry.samples.find(x => x.name === this.sample);
            if (!s) {
                this.ui.approved.textContent = '';
                return;
            }
            if (!s.expected) {
                this.ui.approved.textContent = isMultiInput(entry)
                    ? `Unapproved: sample set ${s.name} has no approved output yet.`
                    : `Unapproved: ${s.path} has no approved output yet.`;
                this.ui.approved.classList.add('lib-muted');
                return;
            }
            this.ui.approved.classList.remove('lib-muted');
            const text = this.fileText(s.expected) || '';
            try {
                this.ui.approved.textContent = JSON.stringify(JSON.parse(text), null, 2);
            } catch (err) {
                this.ui.approved.textContent = text;
            }
        }

        // ---- Editing ----------------------------------------------------

        /** onEditorChange records an edit of the open parser's template or sample. */
        onEditorChange(which) {
            if (!this.isOpen() || this.applying || !this.current) {
                return;
            }
            const d = this.draftOf(this.current.parser.path);
            if (which === 'template') {
                d.template = templateEditor.getValue();
            } else if (isMultiInput(this.current)) {
                // The shown capture of the open set.
                if (this.sample !== null && this.capture !== null && this.captureProblem(this.current, this.sample, this.capture) === null) {
                    d.captures = d.captures || {};
                    d.captures[this.sample] = d.captures[this.sample] || {};
                    d.captures[this.sample][this.capture] = inputEditor.getValue();
                }
            } else if (this.sample !== null && this.sampleProblem(this.current, this.sample) === null) {
                d.samples[this.sample] = inputEditor.getValue();
            }
            this.updateTreeMarks();
            clearTimeout(this.verdictTimer);
            this.verdictTimer = setTimeout(() => this.runVerdict(), 400);
        }

        /**
         * parserFiles is the open parser's files with the person's edits:
         * what the engine checks, whether saved or not.
         */
        parserFiles(entry) {
            const prefix = entry.parser.path + '/';
            const out = {};
            for (const [p, b] of this.files) {
                // The library's standard YANG modules too: a parser bound
                // to a standard model (#633) reads its pinned modules there.
                if (p.startsWith(prefix) || isLibraryModule(p)) {
                    out[p] = b;
                }
            }
            for (const f of this.changedFiles(entry.parser.path)) {
                out[f.path] = f.data;
            }
            return out;
        }

        /** runVerdict asks the engine for gate 1 and gate 2 on the open sample. */
        async runVerdict() {
            const entry = this.current;
            if (!entry) {
                return;
            }
            const seq = ++this.verdictSeq;
            const box = this.ui.verdict;
            this.ui.diff.replaceChildren();
            const multi = isMultiInput(entry);
            const hasSchema = !!entry.schema || isBound(entry) || this.boundSchema(entry) !== null;
            if (this.sample === null) {
                this.guardSeq++;
                this.setGuardMarks([], null);
                // No sample: the engine's check of the parser as edited
                // (gate 1, the schema, and "no samples").
                const res = await wasmBridge.engineCheck(this.parserFiles(entry), entry.parser.path);
                if (seq !== this.verdictSeq) {
                    return;
                }
                if (res.error) {
                    this.renderEngineError(box, res);
                    return;
                }
                const c = res.result;
                box.replaceChildren(this.renderFailures(c.failures, c.warnings, verdictOf(c), hasSchema));
                this.ui.diff.replaceChildren(el('div', { class: 'lib-muted', text: 'No sample: nothing to compare.' }));
                this.setMarkers(c.failures, c.warnings);
                this.app.setLibraryCompare(null, null);
                this.showVerdict(entry, verdictKind(verdictOf(c)), this.verdictHead(verdictOf(c), hasSchema, undefined, c.warnings));
                return;
            }
            const s = entry.samples.find(x => x.name === this.sample);
            let res;
            if (multi) {
                // The open set's captures, as edited, as one parse.
                const set = {};
                for (const n of inputNamesOf(entry)) {
                    set[n] = this.captureBytes(entry, this.sample, n);
                }
                res = await wasmBridge.engineParseInputs(this.parserFiles(entry), entry.parser.path, this.sample, set, (s && s.expect_empty_inputs) || []);
            } else {
                const bytes = this.sampleBytes(entry, this.sample);
                res = await wasmBridge.engineParse(this.parserFiles(entry), entry.parser.path, this.sample, bytes, s ? s.expect_empty : false);
            }
            if (seq !== this.verdictSeq) {
                return; // a newer edit asked again
            }
            if (res.error) {
                this.renderEngineError(box, res);
                return;
            }
            const r = res.result;
            const failures = r.failures.concat(r.sample.gate1.failures, r.sample.gate2 ? r.sample.gate2.failures : []);
            box.replaceChildren(this.renderFailures(failures, r.warnings, r.passed ? 'pass' : 'fail', hasSchema, r));
            if (multi) {
                // Each capture tab marked from the set's failures.
                this.app.inputTabs.setCaptureMarks(captureMarks(inputNamesOf(entry), failures));
            }
            const problem = multi
                ? (this.capture === null ? null : this.captureProblem(entry, this.sample, this.capture))
                : this.sampleProblem(entry, this.sample);
            if (problem !== null) {
                box.prepend(el('div', { class: 'lib-warn-item', text: `Read-only: ${problem}. The engine parses the file's own bytes; edit it outside the editor.` }));
            }
            this.showVerdict(entry, r.passed ? 'pass' : 'fail', this.verdictHead(r.passed ? 'pass' : 'fail', hasSchema, r, r.warnings));
            // The compare is the engine's too: the saved state's check
            // result. It goes in the Output pane's Diff tab.
            const check = this.checks.get(entry.parser.path);
            const sr = check && check.samples.find(x => x.sample === this.sample);
            const diff = this.ui.diff;
            diff.replaceChildren();
            // Problems and Output's markers show its differences only
            // while it is current, as the Diff tab does.
            if (sr && sr.compare && !this.isUnsaved(entry.parser.path)) {
                diff.append(this.renderCompare(sr));
                this.app.setLibraryCompare(sr.compare, null);
            } else if (sr && sr.status === 'unapproved') {
                diff.append(el('div', { class: 'lib-muted', text: 'Unapproved: no approved output to compare with yet.' }));
                this.app.setLibraryCompare(null, null);
            } else if (this.isUnsaved(entry.parser.path)) {
                diff.append(el('div', { class: 'lib-muted', text: 'Unsaved changes: the compare with the approved output runs on Save.' }));
                this.app.setLibraryCompare(null, 'Unsaved changes: the compare with the approved output runs on Save.');
            } else {
                this.app.setLibraryCompare(null, null);
            }
            this.setMarkers(failures, r.warnings, multi ? this.capture : undefined);
            this.runGuardMarks();
        }

        /**
         * schemaNote is the verdict's schema note (#494): {short, text}, or
         * null. The verdict checks the parser as edited, a schema Infer
         * schema bound included (boundSchema), and Save parser saves it
         * with the template, for single-command and multi-input parsers
         * alike (#536). So there is nothing to note unless the template
         * binds yang= paths with no schema at all (none saved, none bound:
         * unbound since Infer schema).
         */
        schemaNote(entry) {
            return entry.schema || isBound(entry) || this.draftSchema(entry.parser.path) || !bindsYang(this.templateText(entry)) ? null : {
                short: 'no schema.yang',
                text: 'The template binds yang= paths, but the parser has no schema.yang and no schema is bound, so its verdict runs no gate 2. Infer schema in the Generate panel binds one (Save parser writes it with the template), or remove the yang= bindings.',
            };
        }

        /**
         * showVerdict shows the open parser's verdict, with its schema note,
         * in the Library panel and the status bar, and keeps it so that a
         * schema bind can re-note it without running it again.
         */
        showVerdict(entry, kind, text) {
            this.shownVerdict = { path: entry.parser.path, kind, text };
            this.app.setLibraryVerdict({ kind, text, note: this.placeSchemaNote(entry) });
        }

        /** placeSchemaNote puts the schema note (or none) at the top of the Library panel's verdict, and returns it. */
        placeSchemaNote(entry) {
            if (this.schemaNoteEl) {
                this.schemaNoteEl.remove();
                this.schemaNoteEl = null;
            }
            const note = this.schemaNote(entry);
            if (note) {
                this.schemaNoteEl = el('div', { class: 'lib-warn-item lib-schema-note', text: note.text });
                this.ui.verdict.prepend(this.schemaNoteEl);
            }
            return note;
        }

        /**
         * schemaBindingChanged: the Generate panel bound or unbound a
         * schema, or showed another parser's. Only the note and the
         * Problems row are redone here, never the engine run: a parser
         * switch runs the verdict once, and a bind or unbind runs it through
         * setDraftSchema.
         */
        schemaBindingChanged() {
            const entry = this.current;
            const v = this.shownVerdict;
            if (!this.isOpen() || !entry || !v || v.path !== entry.parser.path) {
                return;
            }
            this.app.setLibraryVerdict({ kind: v.kind, text: v.text, note: this.placeSchemaNote(entry) });
        }

        renderEngineError(box, res) {
            box.replaceChildren(el('div', { class: 'lib-verdict lib-fail', text: res.error }));
            this.ui.diff.replaceChildren();
            if (res.problems.length) {
                const ul = el('ul');
                for (const p of res.problems) {
                    ul.append(el('li', {}, el('code', { text: p.path }), document.createTextNode(`: ${p.message}`)));
                }
                box.append(ul);
            }
            this.clearMarkers();
            this.app.setLibraryProblems([{ rule: 'engine', message: res.error }, ...(res.problems || []).map(p => ({ rule: p.path, message: p.message }))], [], this.sample);
            this.app.setLibraryCompare(null, null);
            this.shownVerdict = null; // no note on an engine error
            this.schemaNoteEl = null;
            this.app.setLibraryVerdict({ kind: 'fail', text: `Engine error: ${res.error}` });
        }

        /**
         * verdictHead is the verdict's headline, in the Library panel and
         * the status bar. A pass with gate 1 warnings says how many notes
         * it has (#867): they passed, and the Notes tab and the panel's Notes
         * list them (#885).
         */
        verdictHead(verdict, hasSchema, parse, warnings) {
            // Gate 2 applies only to a parser with schema.yang.
            const passes = hasSchema ? 'Gate 1 and gate 2 pass' : 'Gate 1 passes (no schema.yang, so no gate 2)';
            const head = verdict === 'pass' ? passes : verdict === 'unapproved' ? 'Unapproved samples' : 'Fails';
            const n = verdict === 'pass' && Array.isArray(warnings) ? warnings.length : 0;
            return (parse ? `${head} on ${parse.sample.sample}` : head) + (n ? `, ${n} note${n === 1 ? '' : 's'}` : '');
        }

        /**
         * renderFailures is the Library panel's verdict: its headline, the
         * failures, then the notes, split by the Output pane's rule
         * (EditorProblems.blocks, #867, #885): gate 1's warnings passed, so
         * they are notes under a Notes heading, never WARN rows.
         */
        renderFailures(failures, warnings, verdict, hasSchema, parse) {
            const wrap = el('div');
            wrap.append(el('div', { class: `lib-verdict lib-${verdict}`, text: this.verdictHead(verdict, hasSchema, parse, warnings) }));
            const blocks = root.EditorProblems.blocks;
            const rows = { problems: [], notes: [] };
            for (const [list, severity] of [[failures, 'error'], [warnings, 'warning']]) {
                for (const f of list || []) {
                    const blocking = blocks({ kind: 'library', severity });
                    (blocking ? rows.problems : rows.notes).push(this.failureItem(f, blocking ? 'FAIL' : 'NOTE'));
                }
            }
            if (rows.problems.length) {
                wrap.append(el('ul', { class: 'lib-failures' }, ...rows.problems));
            }
            if (rows.notes.length) {
                wrap.append(el('div', { class: 'lib-notes-title', text: 'Notes' }), el('ul', { class: 'lib-failures lib-notes' }, ...rows.notes));
            }
            return wrap;
        }

        /** failureItem is one row of the verdict: level FAIL (a problem) or NOTE (passed, worth a look). */
        failureItem(f, level) {
            const where = [];
            if (f.input) {
                // A multi-input parser's failure seen in one capture.
                where.push(f.lines && f.lines.length ? `${f.input} line ${f.lines.join(', ')}` : `input ${f.input}`);
            } else if (f.lines && f.lines.length) {
                where.push(`sample line ${f.lines.join(', ')}`);
            }
            if (f.template_line) {
                where.push(`template line ${f.template_line}`);
            }
            return el('li', { class: `lib-${level === 'FAIL' ? 'fail' : 'note'}-item` },
                el('code', { text: f.rule }),
                document.createTextNode(` ${where.length ? `(${where.join('; ')}) ` : ''}${f.message}`));
        }

        renderCompare(sr) {
            const wrap = el('div', { class: 'lib-compare' });
            const passed = sr.compare.passed;
            wrap.append(el('div', { class: `lib-verdict lib-${passed ? 'pass' : 'fail'}`, text: passed ? 'Matches the approved output' : 'Differs from the approved output' }));
            for (const f of sr.compare.failures) {
                const ul = el('ul', { class: 'lib-failures' });
                ul.append(this.failureItem(f, 'FAIL'));
                for (const d of f.differences || []) {
                    ul.append(el('li', { class: 'lib-diff' },
                        el('code', { text: d.path || '/' }),
                        document.createTextNode(` ${d.kind}: approved ${d.expected === undefined ? '—' : JSON.stringify(d.expected)}, output ${d.actual === undefined ? '—' : JSON.stringify(d.actual)}`)));
                }
                wrap.append(ul);
            }
            return wrap;
        }

        /**
         * setMarkers marks the failures in the template and the input
         * editor. For a multi-input parser, input is the shown capture: only
         * the failures seen in it (Failure.input) mark the input editor.
         */
        setMarkers(failures, warnings, input) {
            const tm = templateEditor.getModel();
            const im = inputEditor.getModel();
            const tMarks = [];
            const iMarks = [];
            const add = (f, sev) => {
                if (f.template_line && f.template_line <= tm.getLineCount()) {
                    tMarks.push({ severity: sev, startLineNumber: f.template_line, endLineNumber: f.template_line, startColumn: 1, endColumn: tm.getLineMaxColumn(f.template_line), message: `${f.rule}: ${f.message}` });
                }
                if (input !== undefined && f.input !== input) {
                    return;
                }
                if (f.validation && f.validation.line && f.validation.line <= im.getLineCount()) {
                    const l = f.validation.line;
                    iMarks.push({ severity: sev, startLineNumber: l, endLineNumber: l, startColumn: 1, endColumn: im.getLineMaxColumn(l), message: `${f.rule}: ${f.message}` });
                }
                for (const l of f.lines || []) {
                    if (l <= im.getLineCount()) {
                        iMarks.push({ severity: sev, startLineNumber: l, endLineNumber: l, startColumn: 1, endColumn: im.getLineMaxColumn(l), message: `${f.rule}: ${f.message}` });
                    }
                }
            };
            for (const f of failures) {
                add(f, monaco.MarkerSeverity.Error);
            }
            for (const f of warnings || []) {
                add(f, monaco.MarkerSeverity.Warning);
            }
            monaco.editor.setModelMarkers(tm, 'gottp-engine', tMarks);
            monaco.editor.setModelMarkers(im, 'gottp-engine', iMarks);
            this.app.setLibraryProblems(failures, warnings || [], this.sample);
        }

        clearMarkers() {
            this.app.setLibraryProblems([], [], null);
            if (typeof monaco === 'undefined' || !templateEditor || !inputEditor) {
                return;
            }
            monaco.editor.setModelMarkers(templateEditor.getModel(), 'gottp-engine', []);
            monaco.editor.setModelMarkers(inputEditor.getModel(), 'gottp-engine', []);
        }

        // ---- Saving -----------------------------------------------------

        async saveCurrent() {
            if (!this.isOpen() || !this.current || this.busy) {
                return;
            }
            const path = this.current.parser.path;
            const { files, reads } = this.changeSetOf(path);
            if (files.length === 0) {
                this.notify('Nothing to save', 'info');
                return;
            }
            const names = files.map(f => f.path.slice(path.length + 1)).join(', ');
            const changeSet = { reason: `edit ${path}: ${names}`, files, reads };
            this.busy = true;
            try {
                let failed = null;
                let answered = null;
                try {
                    if (typeof this.store.ensureWritable === 'function') {
                        await this.store.ensureWritable();
                    }
                    await this.session.save(changeSet);
                } catch (err) {
                    failed = err;
                }
                // A refusal the engine answers with an option of its own
                // (a new number, a command-wide confirmation) is shown as
                // the engine words it, with that option; the person
                // chooses. Nothing is saved otherwise.
                while (failed instanceof root.LibrarySteps.WriteRefusal) {
                    try {
                        answered = await this.offerRefusal(failed);
                        failed = answered ? null : 'cancelled';
                    } catch (err) {
                        failed = err;
                    }
                }
                if (failed === 'cancelled') {
                    this.notify(`Not saved: ${path} keeps its unsaved edits.`, 'info');
                    return;
                }
                if (failed) {
                    const err = failed;
                    if (err instanceof ConflictError) {
                        this.showConflictDialog(err.paths, files);
                    } else if (err instanceof PartialWriteError) {
                        await this.partlySaved(path, files, err);
                    } else {
                        // A failed write put back (WriteFailedError) and a
                        // held lock say "nothing was saved" themselves.
                        this.notify(/nothing was saved/.test(err.message) ? `Save failed: ${err.message}` : `Save failed, nothing was saved: ${err.message}`, 'error');
                    }
                    return;
                }
                for (const f of files) {
                    this.files.set(f.path, f.data);
                }
                this.drafts.delete(path);
                this.notify(answered ? `Saved ${path} (${names}): ${answered.choice.label.toLowerCase()}` : `Saved ${path} (${names})`, 'success');
                await this.refreshAfterSave(path);
            } finally {
                this.busy = false;
            }
        }

        /**
         * refreshAfterSave re-runs the engine after a save. The save itself
         * is done: a failure here is reported as a refresh failure.
         */
        async refreshAfterSave(path) {
            try {
                await this.refresh();
                this.selectParserKeepingSample(path);
            } catch (err) {
                this.notify(`Saved, but couldn't refresh the tree and checks: ${err.message}. Focus the tab again to retry.`, 'warning');
            }
        }

        /**
         * partlySaved handles a save that failed part way and couldn't be
         * put back whole: the written files are the library's now (as on
         * disk), the others keep their unsaved edits, and the person is
         * shown what was left changed (each file the rollback couldn't put
         * back, with why), what is saved and what isn't. Only a file the
         * parser's manifest names counts as saved (#541): one the parser
         * already had, or any written file once its manifest was written.
         * A new file written before a manifest that failed is left on disk
         * but isn't part of the parser, so it is listed as not saved.
         */
        async partlySaved(path, files, err) {
            const manifestWritten = err.written.includes(`${path}/manifest.yaml`);
            const named = p => manifestWritten || this.files.has(p);
            const saved = err.written.filter(named);
            for (const f of files) {
                if (err.written.includes(f.path)) {
                    this.files.set(f.path, f.data);
                }
            }
            const notSaved = err.failed.concat(err.written.filter(p => !saved.includes(p) && !err.failed.some(f => f.path === p))
                .map(p => ({ path: p, message: 'written, but the manifest doesn\'t name it' })));
            const body = document.getElementById('library-conflict-body');
            const list = (paths) => el('ul', {}, ...paths.map(p => el('li', {}, el('code', { text: p.path || p }), p.message ? document.createTextNode(`: ${p.message}`) : null)));
            const unrestored = err.unrestored || [];
            body.replaceChildren(
                el('p', { class: 'lib-fail-text', text: `The save of ${path} was only partly done.` }),
                unrestored.length ? el('p', { text: 'Left changed; couldn\'t be put back (the save failed, and these files on disk no longer hold what they did):' }) : null,
                unrestored.length ? list(unrestored) : null,
                el('p', { text: saved.length ? 'Saved (the parser\'s manifest names these, so they are part of it now):' : 'Nothing was saved.' }),
                saved.length ? list(saved) : null,
                el('p', { text: 'Not saved (your edits of these are kept, so you can save again):' }),
                list(notSaved),
                el('div', { class: 'modal-actions' }, el('button', {
                    class: 'button-primary',
                    text: 'Close',
                    onclick: () => this.app.closeModal('library-conflict-modal'),
                })));
            this.app.showModal('library-conflict-modal');
            await this.refreshAfterSave(path);
        }

        selectParserKeepingSample(path) {
            const sample = this.sample;
            this.sample = sample;
            this.selectParser(path);
        }

        showConflictDialog(paths, mine) {
            const modal = document.getElementById('library-conflict-modal');
            const body = document.getElementById('library-conflict-body');
            body.replaceChildren(
                el('p', { text: 'These files changed on disk since the editor read them (another program, such as the gottp command or git, wrote them). Nothing was saved.' }),
                el('ul', {}, ...paths.map(p => el('li', {}, el('code', { text: p })))));
            const diffBox = el('div', { class: 'lib-conflict-diff' });
            const actions = el('div', { class: 'modal-actions' },
                el('button', {
                    class: 'button-primary',
                    text: 'Show diff',
                    onclick: async () => {
                        diffBox.replaceChildren();
                        for (const p of paths) {
                            const disk = await this.store.readFile(p);
                            const m = mine.find(f => f.path === p);
                            const ours = m ? dec(m.data) : '';
                            const theirs = disk === null ? '' : dec(disk);
                            diffBox.append(el('div', { class: 'lib-diff-title', text: `${p}: - on disk, + your edit` }));
                            const lines = lineDiff(theirs, ours);
                            const pre = el('pre', { class: 'lib-diff-pre' });
                            if (lines === null) {
                                pre.textContent = '(too large to diff here)';
                            } else {
                                for (const [tag, line] of lines) {
                                    pre.append(el('span', { class: tag === '- ' ? 'lib-del' : tag === '+ ' ? 'lib-add' : '', text: tag + line + '\n' }));
                                }
                            }
                            diffBox.append(pre);
                        }
                    },
                }),
                el('button', {
                    class: 'button-secondary',
                    text: 'Reload from disk (drop my edits of these files)',
                    onclick: async () => {
                        this.app.closeModal('library-conflict-modal');
                        await this.reloadDropping(paths);
                    },
                }),
                el('button', {
                    class: 'button-secondary',
                    text: 'Keep editing',
                    onclick: () => this.app.closeModal('library-conflict-modal'),
                }));
            body.append(actions, diffBox);
            this.app.showModal('library-conflict-modal');
        }

        /** reloadDropping re-reads the library, dropping the edits of paths. */
        async reloadDropping(paths) {
            for (const [ppath, d] of this.drafts) {
                const entry = this.loaded.parsers.find(p => p.parser.path === ppath);
                if (!entry) {
                    continue;
                }
                if (paths.includes(entry.template)) {
                    d.template = null;
                }
                if (paths.includes(`${entry.parser.path}/schema.yang`)) {
                    d.schema = null;
                }
                for (const s of entry.samples) {
                    if (s.path && paths.includes(s.path)) {
                        delete d.samples[s.name];
                    }
                    const c = d.captures && d.captures[s.name];
                    for (const [input, p] of Object.entries(s.inputs || {})) {
                        if (c && paths.includes(p)) {
                            delete c[input];
                        }
                    }
                }
            }
            await this.reload();
        }

        /**
         * reload re-reads the library from its store. Files the person has
         * unsaved edits of keep the hash they were read with, so saving them
         * over a change made since is still refused.
         */
        async reload() {
            const keep = [];
            for (const p of this.unsavedParsers()) {
                for (const f of this.changedFiles(p)) {
                    keep.push(f.path);
                }
            }
            this.files = await this.session.reload(keep);
            await this.refresh();
            if (this.current) {
                this.selectParserKeepingSample(this.current.parser.path);
            } else if (this.loaded && this.loaded.parsers[0]) {
                this.selectParser(this.loaded.parsers[0].parser.path);
            }
        }

        /** rescan runs on tab focus: it refreshes the tree when the library changed. */
        async rescan() {
            if (!this.isOpen() || this.busy || this.rescanning) {
                return;
            }
            this.rescanning = true;
            try {
                const ch = await this.session.rescan();
                const all = ch.changed.concat(ch.added, ch.removed);
                if (all.length === 0) {
                    await this.renderHeader();
                    return;
                }
                await this.reload();
                const shown = all.slice(0, 5).join(', ') + (all.length > 5 ? `, and ${all.length - 5} more` : '');
                this.notify(`The library changed since it was read: ${shown}. The tree and checks are refreshed.`, 'info');
            } catch (err) {
                this.notify(`Couldn't re-read the library: ${err.message}`, 'error');
            } finally {
                this.rescanning = false;
            }
        }

        // ---- Person steps, the guard and the ways out --------------------

        async keyStore() {
            if (!this.keys) {
                this.keys = await root.KeyStore.KeyStore.open(indexedDB);
            }
            return this.keys;
        }

        /** stepContext is what LibrarySteps runs over: the library as saved. */
        async stepContext() {
            return {
                session: this.session,
                engine: wasmBridge,
                keys: await this.keyStore(),
                files: this.files,
                libraryId: this.loaded ? this.loaded.id : '',
            };
        }

        personName() {
            try {
                return localStorage.getItem(NAME_KEY) || '';
            } catch (err) {
                return '';
            }
        }

        rememberName(name) {
            try {
                localStorage.setItem(NAME_KEY, name);
            } catch (err) {
                // storage unavailable: the name is asked for again next time
            }
        }

        /** download hands the person a file. */
        download(bytes, name, type) {
            const url = URL.createObjectURL(new Blob([bytes], { type }));
            const a = el('a', { href: url, download: name });
            document.body.append(a);
            a.click();
            a.remove();
            setTimeout(() => URL.revokeObjectURL(url), 10000);
        }

        /**
         * stepDialog shows the step dialog with body and buttons
         * ([{text, value, primary?, disabled?}]) and resolves to the value of
         * the button pressed, or null when it is closed.
         */
        stepDialog(title, body, buttons) {
            const modal = document.getElementById('library-step-modal');
            document.getElementById('library-step-title').textContent = title;
            const box = document.getElementById('library-step-body');
            return new Promise(resolve => {
                let settled = false;
                const finish = (v) => {
                    if (settled) {
                        return;
                    }
                    settled = true;
                    observer.disconnect();
                    this.app.closeModal('library-step-modal');
                    resolve(v);
                };
                const observer = new MutationObserver(() => {
                    if (!modal.classList.contains('active')) {
                        finish(null);
                    }
                });
                const actions = el('div', { class: 'modal-actions' }, ...buttons.map(b => el('button', {
                    class: b.primary ? 'button-primary' : 'button-secondary',
                    text: b.text,
                    disabled: !!b.disabled,
                    title: b.title || '',
                    onclick: async () => {
                        if (b.check) {
                            const err = b.check();
                            if (err) {
                                this.notify(err, 'warning');
                                return;
                            }
                        }
                        finish(b.value);
                    },
                })));
                box.replaceChildren(body, actions);
                this.app.showModal('library-step-modal');
                observer.observe(modal, { attributes: true, attributeFilter: ['class'] });
            });
        }

        /** written puts the files a step wrote into the editor's copy and refreshes. */
        async afterWrite(files, path) {
            for (const f of files) {
                this.files.set(f.path, f.data);
            }
            await this.refreshAfterSave(path || (this.current && this.current.parser.path));
        }

        /**
         * offerRefusal shows a write the engine refused with an option of
         * its own (LibrarySteps.refusalView): its words, each software
         * version it reaches and why, and only the engine's option (a new
         * number, or a command-wide confirmation, which asks once more).
         * With the person's choice it saves again (answerRefusal) and
         * resolves {record, choice}; null when they cancel. A new refusal
         * or a store error throws.
         */
        async offerRefusal(err) {
            const Steps = root.LibrarySteps;
            const v = Steps.refusalView(err, id => this.versionName(id));
            const newNumber = v.choices.some(c => c.id === 'new-number');
            const body = el('div', { class: 'lib-refusal' },
                el('p', { class: 'lib-fail-text', text: v.message }),
                v.items.length ? el('p', { text: newNumber ? 'The software versions the change reaches, and why it may not reach them:' : 'It would change them for these software versions too:' }) : null,
                v.items.length ? el('ul', {}, ...v.items.map(i => el('li', { title: i.parser, text: i.text }))) : null,
                newNumber ? el('p', { class: 'lib-muted', text: 'A new number leaves the shared one exactly as it is for every other software version: only the versions you changed are pointed at the new one. Nothing is saved until you choose.' }) : null);
            const pick = await this.stepDialog(v.title, body, v.choices.map(c => ({ text: c.label, value: c.id, primary: true }))
                .concat([{ text: 'Cancel', value: null }]));
            const choice = v.choices.find(c => c.id === pick);
            if (!choice) {
                return null;
            }
            const record = await Steps.answerRefusal({ session: this.session }, err, choice, q => window.confirm(q));
            return record ? { record, choice } : null;
        }

        /** versionName is the software version of a parser id as the tree shows it (its raw form). */
        versionName(id) {
            const info = this.tree && Tree.parserInfo(this.tree, id);
            return info ? info.version.software_version : String(id).split('/')[1] || id;
        }

        /** answerStepRefusal is offerRefusal for a person step's write (accept, approve, …). */
        async answerStepRefusal(what, err) {
            let failed = err;
            let answered = null;
            while (failed instanceof root.LibrarySteps.WriteRefusal) {
                try {
                    answered = await this.offerRefusal(failed);
                    failed = null;
                } catch (e) {
                    failed = e;
                }
            }
            if (failed) {
                await this.stepFailed(what, failed);
                return;
            }
            if (!answered) {
                this.notify(`${what}: not saved.`, 'info');
                return;
            }
            this.notify(`${what}: saved (${answered.choice.label.toLowerCase()}).`, 'success');
            await this.refreshAfterSave(this.current && this.current.parser.path);
        }

        /**
         * stepFailed shows why a step couldn't run or write; a refusal the
         * engine answers with an option opens the refusal dialog, and the
         * promise settles when the person has answered it.
         */
        async stepFailed(what, err) {
            if (err instanceof root.LibrarySteps.WriteRefusal) {
                // Awaited, inside the step, which keeps the editor busy:
                // no rescan or other step changes the library while the
                // person reads the refusal (#662 review B2).
                await this.answerStepRefusal(what, err);
                return;
            }
            if (err instanceof ConflictError) {
                this.showConflictDialog(err.paths, []);
            } else if (err instanceof root.KeyStore.MissingKeyError) {
                this.showProblemsDialog(`${what}: no anonymizer key`, err.message, []);
            } else if (err instanceof root.KeyStore.KeyReuseRefused) {
                this.notify(err.message, 'info');
            } else {
                this.showProblemsDialog(`${what} failed`, err.message || String(err), []);
            }
        }

        /**
         * confirmKeyReuse asks the person before anonymizing with a key made
         * for another library with this id (LibrarySteps.libraryKey).
         */
        confirmKeyReuse(info) {
            const { describeOrigin } = root.KeyStore;
            return Promise.resolve(window.confirm(`This browser's anonymizer key for library id ${info.id} was made, imported or last confirmed for ${describeOrigin(info.keyFor)}, but the library open now is ${describeOrigin(info.here)}.\n\nThe key is found by the id in library.yaml, and a zip (or any copy) can carry any id. Anonymizing a library someone else made with your key would show them the fakes your key gives values they chose, so they could recognise those values in what you publish.\n\nUse this key for this library? Only say yes if it is the same library (for example one you exported and imported again). Yes records this library as the key's.`));
        }

        /** approveCurrent approves the open sample (or the whole parser): diff, then confirm. */
        /**
         * renderParserInfo says, under the parser's title, which template
         * and schema revision the open software version uses and which
         * other versions share them (a change to a shared one must hold
         * for them too, or is saved as a new number), and the open
         * sample's metadata from command.yaml: its raw software version,
         * how it is known, and its hardware (information only), with
         * Edit hardware…. All of it is the engine's load result.
         */
        renderParserInfo() {
            const box = this.ui.parserInfo;
            if (!box) {
                return;
            }
            box.replaceChildren();
            const entry = this.current;
            const info = entry && this.tree && Tree.parserInfo(this.tree, entry.parser.path);
            if (!info) {
                return;
            }
            const me = entry.parser.path;
            const others = users => users.filter(u => u.parser !== me).map(u => u.software_version);
            const t = info.template;
            const r = info.revision;
            if (t) {
                const o = others(t.users);
                box.append(el('div', { class: 'lib-uses', title: t.path },
                    el('span', { text: `${info.version.software_version} uses template ${t.number}` }),
                    el('span', { class: o.length ? 'lib-shared' : '', text: o.length ? `, shared with ${o.join(', ')}: a change must hold for them too, or is saved as a new template for this version` : ' (this version\'s own)' })));
            }
            if (r) {
                const o = others(r.users);
                box.append(el('div', { class: 'lib-uses', title: r.path },
                    el('span', { text: `and schema revision ${r.number}${r.published ? ` (published ${r.published}: a change is the next number)` : ' (draft)'}` }),
                    el('span', { class: o.length ? 'lib-shared' : '', text: o.length ? `, shared with ${o.join(', ')}` : '' }),
                    el('button', {
                        class: 'lib-mini-button',
                        text: 'View schema',
                        title: `View ${r.path}: its YANG tree (the nodes this template binds marked) and source`,
                        onclick: () => this.viewYANG(r.path),
                    })));
            }
            if (isBound(entry)) {
                box.append(this.renderBinding(entry));
            }
            const s = this.sample !== null && this.sample !== undefined ? Tree.sampleInfo(this.tree, me, this.sample) : null;
            if (s) {
                box.append(el('div', { class: 'lib-sample-meta' },
                    el('span', { text: `Sample ${s.name}: software version ${s.software_version} (${Tree.versionSourceText(s)}) · hardware: ${s.hardware || 'not recorded'} ` }),
                    el('button', {
                        class: 'lib-mini-button',
                        text: 'Edit hardware…',
                        title: 'The device model the sample was captured on: free text, information only (it selects nothing and changes no check)',
                        onclick: () => this.editHardware(s),
                    })));
            }
        }

        /**
         * renderBinding shows the open parser's binding to a standard YANG
         * model (#633): the modules it pins, and the module folder loaded
         * into memory for its checks, with Load module folder… and Forget.
         * The editor shows a binding; it never makes or changes one (gottp
         * schema bind does).
         */
        renderBinding(entry) {
            const names = entry.binding.map(m => `${m.name}@${m.revision}`);
            const loaded = wasmBridge.moduleNames();
            const box = el('div', { class: 'lib-uses lib-binding', title: entry.binding.map(m => `${m.name}@${m.revision} sha256 ${m.sha256}`).join('\n') },
                el('span', { text: `Bound to a standard YANG model: ${names.join(', ')}. Gate 2 reads the pinned modules from the library's yang/ folder, then from a module folder loaded here` }),
                el('span', { class: 'lib-muted', text: loaded.length ? ` (${loaded.length} module file${loaded.length === 1 ? '' : 's'} loaded, in memory only: never saved) ` : ' (none loaded) ' }),
                el('button', {
                    class: 'lib-mini-button',
                    text: 'Load module folder…',
                    title: 'Load a folder of <module>@<revision>.yang files into memory for the checks: only a copy with the pinned sha256 is used, and nothing of it is saved to the library or exported',
                    onclick: () => this.loadModuleFolder(),
                }));
            for (const m of entry.binding) {
                box.append(el('button', {
                    class: 'lib-mini-button',
                    text: `View ${m.name}`,
                    title: `View ${m.name}@${m.revision}: its YANG tree (the nodes this template binds marked) and source`,
                    onclick: () => this.viewYANG(`yang/${m.name}@${m.revision}.yang`, `${m.name}@${m.revision}.yang`),
                }));
            }
            if (loaded.length) {
                box.append(el('button', {
                    class: 'lib-mini-button',
                    text: 'Forget',
                    title: 'Forget the loaded module folder',
                    onclick: () => this.setModules(null),
                }));
            }
            return box;
        }

        /**
         * viewYANG opens the YANG viewer (#870) on a library file (a schema
         * revision, a module of the yang/ folder) or, when the library
         * doesn't hold it, on moduleFile of the loaded module folder.
         */
        viewYANG(path, moduleFile) {
            let text = this.fileText(path);
            if (text === null && moduleFile && wasmBridge.modules && wasmBridge.modules[moduleFile]) {
                text = dec(wasmBridge.modules[moduleFile]);
            }
            if (text === null) {
                this.notify(`${moduleFile || path} isn't in the library${moduleFile ? ' nor in a loaded module folder: Load module folder… to view it' : ''}`, 'warning');
                return;
            }
            this.app.openYANGViewer(moduleFile || path, text);
        }

        /**
         * loadModuleFolder reads a folder the person picks into memory: its
         * <module>@<revision>.yang files, for the checks of parsers bound
         * to a standard model. Nothing of it is written anywhere.
         */
        loadModuleFolder() {
            const input = el('input', { type: 'file', multiple: true });
            input.webkitdirectory = true;
            input.addEventListener('change', async () => {
                const entries = [];
                for (const f of Array.from(input.files || [])) {
                    if (MODULE_FILE_RE.test(f.name)) {
                        entries.push({ path: f.webkitRelativePath || f.name, name: f.name, bytes: new Uint8Array(await f.arrayBuffer()) });
                    }
                }
                const folder = wasmBridge.constructor.moduleFolder(entries);
                if (folder.error) {
                    this.notify(`Nothing was loaded: ${folder.error}`, 'error');
                    return;
                }
                const out = folder.files;
                if (!Object.keys(out).length) {
                    this.notify('The folder holds no <module>@<revision>.yang file: nothing was loaded', 'warning');
                    return;
                }
                this.setModules(out);
            });
            input.click();
        }

        /** setModules holds (or, with null, forgets) a module folder for the checks, then checks again. */
        async setModules(files) {
            wasmBridge.setModules(files);
            const n = wasmBridge.moduleNames().length;
            this.notify(n ? `Loaded ${n} module file${n === 1 ? '' : 's'} into memory for the checks; nothing is saved` : 'Forgot the loaded module folder', 'info');
            await this.refresh();
            this.renderParserInfo();
            this.runVerdict();
        }

        /** editHardware sets the open sample's hardware (information only), through the engine. */
        async editHardware(s) {
            const entry = this.current;
            if (!this.isOpen() || !entry || this.busy) {
                return;
            }
            const input = el('input', { type: 'text', class: 'lib-input', value: s.hardware, placeholder: 'such as EX-48P; empty removes it', autocomplete: 'off', spellcheck: 'false' });
            const body = el('div', {},
                el('p', { text: `The hardware of sample ${s.name} (${s.software_version}): the device model it was captured on. It is information only: it selects no template, revision or version list, and changes no check.` }),
                el('label', { class: 'lib-field' }, el('span', { text: 'Hardware: ' }), input));
            const ok = await this.stepDialog(`Hardware of ${s.name}`, body, [{ text: 'Save', value: true, primary: true }, { text: 'Cancel', value: false }]);
            if (!ok) {
                return;
            }
            this.busy = true;
            try {
                if (typeof this.store.ensureWritable === 'function') {
                    await this.store.ensureWritable();
                }
                const r = await root.LibrarySteps.setHardware(await this.stepContext(), entry.parser.path, s.name, input.value);
                if (r.status === 'error') {
                    this.showProblemsDialog(`Couldn't set the hardware of ${s.name}; nothing was written`, r.error, r.problems);
                } else if (r.status === 'saved') {
                    this.notify(`Saved the hardware of ${s.name}`, 'success');
                    await this.afterWrite(r.files, entry.parser.path);
                }
            } catch (err) {
                await this.stepFailed(`Setting the hardware of ${s.name}`, err);
            } finally {
                this.busy = false;
            }
        }

        /**
         * approveTemplateDialog approves a template by number (gottp
         * approve <platform>/commands/<stem>/templates/<n>): every software
         * version that uses it, in one step. The dry run shows each
         * version, the new outputs a person must see, and the skipped
         * versions; only Approve writes.
         */
        async approveTemplateDialog(t) {
            if (!this.isOpen() || this.busy) {
                return;
            }
            const unsaved = this.unsavedParsers().filter(p => t.users.some(u => u.parser === p));
            if (unsaved.length) {
                this.notify(`Save ${unsaved.join(', ')} first: an approval is of the library as saved.`, 'warning');
                return;
            }
            this.busy = true;
            try {
                const ctx = await this.stepContext();
                const r = await root.LibrarySteps.approveTemplate(ctx, t.ref, {
                    confirm: (result) => this.stepDialog(`Approve template ${t.number}`, Dialogs.approveTemplateView(el, result, lineDiff), [
                        { text: 'Approve', value: true, primary: true, disabled: this.develBuild(result), title: this.develBuild(result) ? 'A development build of the editor has no gottp version to stamp' : '' },
                        { text: 'Cancel', value: false },
                    ]).then(v => v === true),
                });
                switch (r.status) {
                case 'error':
                    this.showProblemsDialog(`Couldn't approve template ${t.number}; nothing was written`, r.error, r.problems);
                    break;
                case 'failed':
                    this.stepDialog(`Approve template ${t.number}`, Dialogs.approveTemplateView(el, r.result, lineDiff), [{ text: 'Close', value: false, primary: true }]);
                    break;
                case 'cancelled':
                    this.notify('Approval cancelled; nothing was written.', 'info');
                    break;
                case 'approved':
                    this.notify(`Approved ${t.ref} for ${r.result.parsers.map(p => p.parser.path).join(', ')}`, 'success');
                    await this.afterWrite(r.files, this.current && this.current.parser.path);
                    break;
                }
            } catch (err) {
                await this.stepFailed(`Approving template ${t.number}`, err);
            } finally {
                this.busy = false;
            }
        }

        /**
         * develBuild reports whether an engine result says it came from a
         * development build, with no version: it then approves and exports
         * only as a dry run (the engine refuses the rest).
         */
        develBuild(result) {
            const r = result || {};
            const v = r.gottp_version || (r.bundle && r.bundle.gottp_version) || (r.parsers && r.parsers[0] && r.parsers[0].gottp_version) || '';
            return v === '(devel)';
        }

        /**
         * bundleExtraOptions are export options the bundle dialog adds to
         * the engine's request beyond platforms and the record opt-in: the
         * person's answer to the revision labels (#657, #674), as
         * LibrarySteps.answerLabels made it in this dialog's flow, or
         * nothing yet. LibrarySteps.exportBundle refuses any other.
         */
        bundleExtraOptions(answer) {
            return answer || {};
        }

        /** exportTime is the time an export dates new revisions by: now. */
        exportTime() {
            return new Date();
        }

        /**
         * exportBundleDialog is Export schema bundle… (gottp export bundle):
         * the platforms, and the opt-in to record the publication dates in
         * each command's schema.yaml (gottp export bundle --record). A dry
         * run first shows what the engine would export, date, label and
         * record, or its refusal as it words it. Each incompatible
         * revision is listed with the changes that decided it, for the
         * person to confirm (and any revision's class to raise); a change
         * of those choices checks again. Before writing, the dry run runs
         * once more: confirmations name a revision by its date, and a new
         * revision is dated by the day the export runs, so when the labels
         * changed since the person reviewed them, only the choices that
         * still name the same revision are kept (LibrarySteps.carryPicks)
         * and the dialog checks and shows them again. Then the export hands over the bundle zip and, when opted
         * in, writes the records as one change set. The step holds busy
         * throughout, so nothing reloads the library under the dialog.
         */
        async exportBundleDialog() {
            if (!this.isOpen() || this.busy || !this.loaded || !this.confirmUnsavedExport('The schema bundle')) {
                return;
            }
            const plats = this.loaded.platforms.map(p => p.path);
            if (plats.length === 0) {
                this.notify('The library has no platform to export.', 'warning');
                return;
            }
            const form = Dialogs.bundleExportView(el, { platforms: plats });
            const go = await this.stepDialog('Export schema bundle', form.node, [{ text: 'Check…', value: true, primary: true }, { text: 'Cancel', value: false }]);
            if (!go) {
                return;
            }
            const choice = form.read();
            if (choice.platforms.length === 0) {
                this.notify('Choose at least one platform.', 'warning');
                return;
            }
            this.busy = true;
            try {
                const Steps = root.LibrarySteps;
                const stamp = () => this.exportTime().toISOString().replace(/\.\d+Z$/, 'Z');
                const run = async (now, dryRun, answer, reviewed) => Steps.exportBundle(await this.stepContext(),
                    { platforms: choice.platforms, record: choice.record, now, dryRun, extra: this.bundleExtraOptions(answer), reviewed });
                const same = (x, y) => JSON.stringify([x.confirm.slice().sort(), Object.entries(x.raise).sort()]) === JSON.stringify([y.confirm.slice().sort(), Object.entries(y.raise).sort()]);
                // answer is what the shown dry run was checked with; picks
                // are the person's choices it was made from.
                let answer = null;
                let picks = { confirm: [], raise: {} };
                let note = '';
                let pending = null;
                for (;;) {
                    const dry = pending || await run(stamp(), true, answer);
                    pending = null;
                    const labels = (dry.result && dry.result.bundle && dry.result.bundle.labels) || [];
                    if (dry.status === 'error' && labels.length === 0 && Object.keys(picks.raise).length === 0) {
                        this.stepDialog('Schema bundle: not exported', Dialogs.bundleResultView(el, dry.result, { error: dry.error, problems: dry.problems, note }), [{ text: 'Close', value: false, primary: true }]);
                        return;
                    }
                    const review = Dialogs.revisionLabelsView(el, labels, { answer: picks });
                    const passed = dry.status === 'dry-run';
                    const devel = passed && this.develBuild(dry.result);
                    const notes = [note, devel ? 'This is a development build of the editor: it checks the bundle but exports only from an editor built with a version.' : ''].filter(Boolean).join(' ');
                    const body = passed
                        ? Dialogs.bundleResultView(el, dry.result, { record: choice.record, note: notes, labels: review.node })
                        : Dialogs.bundleResultView(el, dry.result, { error: dry.error, problems: dry.problems, note: notes, labels: review.node });
                    const buttons = passed
                        ? [{ text: choice.record ? 'Export and record' : 'Export', value: 'export', primary: true, disabled: devel }, { text: 'Check again', value: 'check' }, { text: 'Cancel', value: false }]
                        : [{ text: 'Check again', value: 'check', primary: true }, { text: 'Cancel', value: false }];
                    const pick = await this.stepDialog(passed ? 'Schema bundle' : 'Schema bundle: not exported yet', body, buttons);
                    if (pick !== 'export' && pick !== 'check') {
                        return;
                    }
                    const next = review.read();
                    if (pick === 'check' || !same(next, picks)) {
                        picks = next;
                        answer = Steps.answerLabels(dry.result, picks, answer);
                        note = pick === 'export' ? 'Your choices changed since the check, so the bundle was checked again with them: review it, then export.' : '';
                        continue;
                    }
                    // The labels as of now: a stale dialog never confirms
                    // a revision the person didn't see.
                    const now = stamp();
                    const again = await run(now, true, answer);
                    if (Steps.labelsSignature(again.result) !== Steps.labelsSignature(dry.result)) {
                        // A key may name another revision now: only the
                        // choices that still name the same one are kept,
                        // and the bundle is checked again with them.
                        picks = Steps.carryPicks(dry.result, again.result, picks);
                        answer = Steps.answerLabels(again.result, picks, answer);
                        note = 'The revisions changed since you reviewed them (a new revision is dated by the day the export runs, and a choice names that date), so nothing was exported: review them again.';
                        continue;
                    }
                    if (again.status !== 'dry-run') {
                        pending = again;
                        note = 'The check before exporting refused the bundle, so nothing was exported.';
                        continue;
                    }
                    if (choice.record && typeof this.store.ensureWritable === 'function') {
                        await this.store.ensureWritable();
                    }
                    // The labels reviewed go with it: the engine's labels
                    // for the export itself must be the same, or nothing
                    // is recorded or handed over.
                    const r = await run(now, false, answer, Steps.labelsSignature(dry.result));
                    if (r.status === 'error') {
                        this.stepDialog('Schema bundle: not exported', Dialogs.bundleResultView(el, r.result, { error: r.error, problems: r.problems }), [{ text: 'Close', value: false, primary: true }]);
                        return;
                    }
                    this.download(r.data, r.fileName || 'bundle.zip', 'application/zip');
                    this.notify(r.recorded.length ? `Exported the bundle and recorded its publications in ${r.recorded.join(', ')}` : 'Exported the bundle (no publication recorded)', 'success');
                    if (r.recorded.length) {
                        await this.refreshAfterSave(this.current && this.current.parser.path);
                    }
                    this.stepDialog('Schema bundle exported', Dialogs.bundleResultView(el, r.result, { record: choice.record }), [{ text: 'Close', value: false, primary: true }]);
                    return;
                }
            } catch (err) {
                await this.stepFailed('Exporting the schema bundle', err);
            } finally {
                this.busy = false;
            }
        }

        async approveCurrent(wholeParser) {
            const entry = this.current;
            if (!this.isOpen() || !entry || this.busy) {
                return;
            }
            if (this.isUnsaved(entry.parser.path)) {
                this.notify('Save the parser first: an approval is of the parser as saved, and approves its output.', 'warning');
                return;
            }
            if (!wholeParser && this.sample === null) {
                this.notify('This parser has no sample to approve.', 'warning');
                return;
            }
            const id = wholeParser ? entry.parser.path : `${entry.parser.path}/samples/${this.sample}`;
            this.busy = true;
            try {
                const ctx = await this.stepContext();
                const r = await root.LibrarySteps.approve(ctx, id, {
                    confirm: (result) => this.stepDialog(`Approve ${id}`, Dialogs.approveView(el, result, lineDiff), [
                        { text: 'Approve', value: true, primary: true, disabled: result.gottp_version === '(devel)', title: result.gottp_version === '(devel)' ? 'A development build of the editor has no gottp version to stamp' : '' },
                        { text: 'Cancel', value: false },
                    ]).then(v => v === true),
                });
                switch (r.status) {
                case 'error':
                    this.showProblemsDialog(`Couldn't approve ${id}; nothing was written`, r.error, r.problems);
                    break;
                case 'failed':
                    this.stepDialog(`Approve ${id}`, Dialogs.approveFailuresView(el, r.result), [{ text: 'Close', value: false, primary: true }]);
                    break;
                case 'unchanged':
                    this.notify(`Nothing to approve: the approved output${wholeParser ? 's are' : ' is'} already current.`, 'info');
                    break;
                case 'cancelled':
                    this.notify('Approval cancelled; nothing was written.', 'info');
                    break;
                case 'approved':
                    this.notify(`Approved ${id}: ${r.files.map(f => f.path.slice(entry.parser.path.length + 1)).join(', ')}${r.result.stamp_kept ? ` (the stamp is kept: ${r.result.stamp_kept})` : ''}`, 'success');
                    await this.afterWrite(r.files, entry.parser.path);
                    break;
                }
            } catch (err) {
                await this.stepFailed(`Approving ${id}`, err);
            } finally {
                this.busy = false;
            }
        }

        /**
         * runGuardMarks shows the sample guard's findings in the open
         * sample as passive marks (information markers and a line in the
         * parser pane): they block nothing. The guard runs over the library
         * with the sample as edited.
         */
        async runGuardMarks() {
            const entry = this.current;
            const s = entry && entry.samples.find(x => x.name === this.sample);
            if (!s || typeof monaco === 'undefined') {
                this.setGuardMarks([], null);
                return;
            }
            // A multi-input parser's marks are the shown capture's: the
            // guard parses the whole set, and its findings name the file.
            const multi = isMultiInput(entry);
            const capture = this.capture;
            const file = multi ? this.capturePath(entry, s.name, capture) : s.path;
            if (!file) {
                this.setGuardMarks([], null);
                return;
            }
            const seq = ++this.guardSeq;
            const files = new Map(this.files);
            for (const f of this.changedFiles(entry.parser.path)) {
                files.set(f.path, f.data);
            }
            let res;
            try {
                res = await root.LibrarySteps.scan(await this.stepContext(), [file], files);
            } catch (err) {
                res = { status: 'error', error: err.message };
            }
            if (seq !== this.guardSeq || this.current !== entry || this.sample !== s.name || (multi && this.capture !== capture)) {
                return;
            }
            this.setGuardMarks(res.status === 'error' ? [] : res.result.findings.filter(f => f.file === file), res, multi ? capture : this.sample);
        }

        setGuardMarks(findings, res, input) {
            if (typeof monaco !== 'undefined' && typeof inputEditor !== 'undefined' && inputEditor) {
                const im = inputEditor.getModel();
                const marks = [];
                for (const f of findings) {
                    if (f.line > 0 && f.line <= im.getLineCount()) {
                        const col = Math.min(f.column, im.getLineMaxColumn(f.line));
                        marks.push({
                            severity: monaco.MarkerSeverity.Info,
                            startLineNumber: f.line, endLineNumber: f.line, startColumn: col, endColumn: Math.min(col + f.preview.length, im.getLineMaxColumn(f.line)),
                            message: `Sample guard: ${f.kind} ${f.preview}. Exports are blocked until it is accepted or anonymized; editing isn't.`,
                        });
                    }
                }
                monaco.editor.setModelMarkers(im, 'gottp-guard', marks);
            }
            // The findings are Notes rows too, with Accept and Anonymize.
            this.app.setGuardProblems(findings, input === undefined ? this.sample : input);
            const what = input !== undefined && this.current && isMultiInput(this.current) ? 'this capture' : 'this sample';
            const line = this.ui.guardLine;
            if (!line) {
                return;
            }
            if (!res) {
                line.textContent = '';
            } else if (res.status === 'error') {
                line.textContent = `Sample guard: couldn't scan (${res.error})`;
            } else if (findings.length === 0) {
                line.textContent = `Sample guard: no finding in ${what}.`;
            } else {
                line.textContent = `Sample guard: ${findings.length} finding${findings.length === 1 ? '' : 's'} in ${what} (marked; exports are blocked until accepted or anonymized).`;
            }
        }

        /** confirmUnsavedExport warns that an export holds the library as saved. */
        confirmUnsavedExport(what) {
            const unsaved = this.unsavedParsers();
            return unsaved.length === 0 || window.confirm(`${unsaved.length} parser${unsaved.length > 1 ? 's have' : ' has'} unsaved changes (${unsaved.join(', ')}). ${what} holds the library as saved, without them. Go on?`);
        }

        async exportZip(opts = {}) {
            if (!this.isOpen() || this.busy || !this.confirmUnsavedExport('The zip')) {
                return;
            }
            // Anonymizing on the way out, chosen in "Sample guard…", is
            // this export's starting choice (as a block dialog's would be).
            await this.wayOut('zip', Object.assign({}, this.pendingWayOut || {}, opts));
        }

        async exportReports(opts = {}) {
            if (!this.isOpen() || this.busy || !this.confirmUnsavedExport('The failure reports export')) {
                return;
            }
            await this.wayOut('reports', opts);
        }

        /**
         * wayOut runs a zip or failure-report export through the engine. A
         * guard block opens the block dialog; its choices (accept, anonymize
         * in place, or anonymize on the way out) are applied through the
         * engine, then the export runs again.
         */
        async wayOut(kind, opts) {
            const what = kind === 'zip' ? 'the zip export' : 'the failure-report export';
            this.busy = true;
            try {
                for (;;) {
                    const ctx = await this.stepContext();
                    const run = kind === 'zip' ? root.LibrarySteps.exportZip : root.LibrarySteps.exportReports;
                    const r = await run(ctx, Object.assign({}, opts, { confirmKeyReuse: (info) => this.confirmKeyReuse(info) }));
                    if (r.status === 'error') {
                        this.showProblemsDialog(`Couldn't run ${what}; nothing was exported`, r.error, r.problems);
                        return;
                    }
                    if (r.status === 'exported') {
                        if (kind === 'zip') {
                            this.pendingWayOut = null;
                            this.download(r.data, r.fileName, 'application/zip');
                            this.notify(`Exported ${r.fileName}${r.result.anonymized ? ' (an anonymized copy; the reverse mapping is kept in this browser)' : ''}: digest ${r.result.digest}`, 'success');
                        } else {
                            this.download(r.data, r.fileName, 'application/json');
                            this.notify(`Exported ${r.result.reports} failure report${r.result.reports === 1 ? '' : 's'}${r.result.anonymized ? ' of an anonymized copy' : ''} as ${r.fileName}`, 'success');
                        }
                        await this.renderHeader();
                        return;
                    }
                    // Blocked.
                    if (r.result.anonymize && r.result.anonymize.refused) {
                        await this.stepDialog('Anonymize refused', Dialogs.anonymizeRefusedView(el, r.result.anonymize), [{ text: 'Close', value: false, primary: true }]);
                        return;
                    }
                    // The failure-report export offers Accept only: a report
                    // exists only for a failing sample, which the anonymizer
                    // refuses (it can't prove the copy), so Anonymize would
                    // be a dead end there.
                    const view = Dialogs.blockView(el, r.result.guard, { what: r.result.anonymized === false && opts.anonymize ? `${what}, even anonymized (the anonymizer rewrites only samples, version evidence and approved outputs)` : what, by: this.personName(), anonymize: kind === 'zip' });
                    const choice = await this.stepDialog('The sample guard blocks the export', view.node, [
                        { text: 'Apply and export again', value: 'apply', primary: true, check: () => view.read().error || '' },
                        { text: 'Cancel', value: null },
                    ]);
                    if (choice !== 'apply') {
                        this.notify('Export cancelled; nothing was exported.', 'info');
                        return;
                    }
                    const plan = view.read();
                    this.rememberName(plan.by);
                    if (!(await this.applyBlockChoices(plan))) {
                        return;
                    }
                    // Anonymizing on the way out, once chosen, stays chosen
                    // for the runs after it.
                    opts = root.LibrarySteps.wayOutOptions(opts, plan);
                }
            } catch (err) {
                await this.stepFailed(`Exporting (${what})`, err);
            } finally {
                this.busy = false;
            }
        }

        /** applyBlockChoices writes the acceptances and the in-place anonymization. */
        async applyBlockChoices(plan) {
            for (const a of plan.accepts) {
                const ctx = await this.stepContext();
                const r = await root.LibrarySteps.accept(ctx, a.finding, { value: a.value, reason: a.reason, scope: a.scope, by: plan.by });
                if (r.status === 'error') {
                    this.showProblemsDialog(`Couldn't accept the ${a.finding.kind} in ${Dialogs.where(a.finding)}`, r.error, r.problems);
                    return false;
                }
                for (const f of r.files) {
                    this.files.set(f.path, f.data);
                }
            }
            if (plan.anonymize.length > 0 && plan.mode === 'in-place') {
                const paths = [...new Set(plan.anonymize.map(Dialogs.anonymizePath))].sort();
                const r = await root.LibrarySteps.anonymizeInPlace(await this.stepContext(), paths, { by: plan.by, confirmKeyReuse: (info) => this.confirmKeyReuse(info) });
                if (r.status === 'error') {
                    this.showProblemsDialog('Couldn\'t anonymize; nothing was written', r.error, r.problems);
                    return false;
                }
                if (r.status === 'refused') {
                    await this.stepDialog('Anonymize refused', Dialogs.anonymizeRefusedView(el, r.result), [{ text: 'Close', value: false, primary: true }]);
                    return false;
                }
                for (const f of r.files) {
                    this.files.set(f.path, f.data);
                }
                this.notify(`Anonymized ${r.result.replaced} value${r.result.replaced === 1 ? '' : 's'} in place; the originals are kept in this browser`, 'success');
            }
            await this.refreshAfterSave(this.current && this.current.parser.path);
            return true;
        }

        /**
         * guardAction opens the guard's block dialog without an export: for
         * a Problems row's finding ('accept' or 'anonymize') or for every
         * finding in the library ('all', "Sample guard…"). The choices go
         * through applyBlockChoices, as the export's do. Accepting and
         * anonymizing write the saved library, so unsaved edits must be
         * saved or discarded first.
         */
        async guardAction(action, finding) {
            if (!this.isOpen() || this.busy) {
                return;
            }
            const unsaved = this.unsavedParsers();
            if (unsaved.length > 0) {
                this.notify(`Save or discard the unsaved changes first (${unsaved.join(', ')}): accepting and anonymizing work on the library as saved.`, 'warning');
                return;
            }
            this.busy = true;
            try {
                let stale = false;
                const r = await root.LibrarySteps.guardChoices(await this.stepContext(), {
                    choose: async (guard) => {
                        const g = Dialogs.guardDialogOptions(action, finding, guard.findings, { by: this.personName() });
                        if (!g || g.findings.length === 0) {
                            stale = true;
                            return null;
                        }
                        const view = Dialogs.blockView(el, Object.assign({}, guard, { findings: g.findings }), g.opts);
                        const title = action === 'accept' ? 'Accept a sample guard finding' : action === 'anonymize' ? 'Anonymize a sample' : 'Sample guard';
                        const choice = await this.stepDialog(title, view.node, [
                            { text: 'Apply', value: 'apply', primary: true, check: () => view.read().error || '' },
                            { text: 'Cancel', value: null },
                        ]);
                        if (choice !== 'apply') {
                            return null;
                        }
                        const plan = view.read();
                        this.rememberName(plan.by);
                        return plan;
                    },
                    apply: (plan) => this.applyBlockChoices(plan),
                });
                if (r.status === 'error') {
                    this.showProblemsDialog('Couldn\'t run the sample guard', r.error, r.problems);
                } else if (r.status === 'passed' || stale) {
                    this.notify(action === 'all' ? 'Sample guard: no finding in the library.' : 'That finding is no longer in the saved library (accepted or anonymized already?).', 'info');
                    this.runGuardMarks();
                } else if (r.status === 'applied') {
                    if (r.wayOut) {
                        this.pendingWayOut = r.wayOut;
                        this.notify('The next Export zip… anonymizes on the way out; the library is unchanged.', 'info');
                    } else if (r.plan.accepts.length > 0) {
                        this.notify(`Accepted ${r.plan.accepts.length} finding${r.plan.accepts.length === 1 ? '' : 's'} in guard.yaml`, 'success');
                    }
                }
            } catch (err) {
                await this.stepFailed('Sample guard', err);
            } finally {
                this.busy = false;
            }
        }

        /** keyDialog shows the library's anonymizer key state, with new, export and import. */
        async keyDialog() {
            if (!this.isOpen() || !this.loaded || !this.loaded.id) {
                this.notify('Open a library that loads (it needs an id) to manage its anonymizer key.', 'warning');
                return;
            }
            const ctx = await this.stepContext();
            const { sameOrigin, describeOrigin } = root.KeyStore;
            const entry = await ctx.keys.getEntry(ctx.libraryId);
            const have = entry !== null;
            const runs = have ? (await ctx.keys.runs(ctx.libraryId)).length : 0;
            const here = await ctx.session.store.origin();
            const body = el('div', {},
                el('p', { text: `Library ${this.loaded.name || ''} (id ${ctx.libraryId}).` }),
                el('p', { text: have ? `This browser has its anonymizer key, and keeps ${runs} anonymization${runs === 1 ? '' : 's'}' originals and reverse mappings.` : 'This browser has no anonymizer key for it. Anonymizing needs one: create one, or import the key file the gottp command (gottp anonymize key export) or another browser exported, so the fakes match earlier ones.' }),
                have ? el('p', { class: sameOrigin(entry.origin, here) ? 'lib-muted' : 'lib-fail-text', text: sameOrigin(entry.origin, here)
                    ? `The key was made for this library (${describeOrigin(here)}).`
                    : `The key was made, imported or last confirmed for ${describeOrigin(entry.origin)}, not this library (${describeOrigin(here)}): anonymizing asks first.` }) : null,
                el('p', { class: 'lib-muted', text: 'The key, originals and mappings stay in this browser, by library id: never in the library, its folder or a zip. Export originals… saves them to a file of your own (it holds real values: keep it out of the library); Discard originals drops them for good.' }));
            const choice = await this.stepDialog('Anonymizer key', body, [
                { text: 'New key', value: 'new', disabled: have },
                { text: 'Export key file…', value: 'export', disabled: !have },
                { text: 'Import key file…', value: 'import', disabled: have },
                { text: 'Export originals…', value: 'export-originals', disabled: runs === 0 },
                { text: 'Discard originals', value: 'discard-originals', disabled: runs === 0 },
                { text: 'Close', value: null, primary: true },
            ]);
            try {
                if (choice === 'new') {
                    if (!window.confirm('Create a new anonymizer key? Its fakes won\'t match those made with another key for this library (by the gottp command or another browser). Import that key instead if there is one.')) {
                        return;
                    }
                    await root.LibrarySteps.newKey(ctx);
                    this.notify('Created an anonymizer key for this library. Export it (key file) to use it elsewhere.', 'success');
                } else if (choice === 'export') {
                    const data = await root.LibrarySteps.exportKey(ctx);
                    this.download(data, `${(this.loaded.name || 'library').replace(/[^A-Za-z0-9._-]+/g, '-')}-${ctx.libraryId}.key`, 'application/octet-stream');
                    this.notify('Exported the key file: keep it private, and out of the library.', 'warning');
                } else if (choice === 'import') {
                    this.ui.keyInput.value = '';
                    this.ui.keyInput.click();
                } else if (choice === 'export-originals') {
                    const out = await root.LibrarySteps.exportOriginals(ctx);
                    this.download(out.data, out.fileName, 'application/json');
                    this.notify(`Exported ${out.runs} anonymization${out.runs === 1 ? '' : 's'}' originals and reverse mappings: they hold real values, so keep the file private and out of the library.`, 'warning');
                } else if (choice === 'discard-originals') {
                    if (!window.confirm(`Discard the originals and reverse mappings of ${runs} anonymization${runs === 1 ? '' : 's'} of this library from this browser? They can't be recovered afterwards (export them first to keep a copy). The key stays.`)) {
                        return;
                    }
                    const n = await root.LibrarySteps.discardOriginals(ctx);
                    this.notify(`Discarded the originals and reverse mappings of ${n} anonymization${n === 1 ? '' : 's'}.`, 'success');
                }
            } catch (err) {
                await this.stepFailed('Anonymizer key', err);
            }
        }

        async importKeyFile(file) {
            try {
                const ctx = await this.stepContext();
                await root.LibrarySteps.importKey(ctx, new Uint8Array(await file.arrayBuffer()));
                this.notify('Imported the anonymizer key for this library.', 'success');
            } catch (err) {
                await this.stepFailed('Importing the key file', err);
            }
        }

        /**
         * newLibrary asks for a name and writes library.yaml with a fresh id
         * (from the engine, as gottp init does) into an empty folder or a
         * new working copy, then opens it.
         */
        async newLibrary() {
            if (!this.confirmDropUnsaved('Create a new library')) {
                return;
            }
            const name = el('input', { type: 'text', class: 'lib-input', placeholder: 'library name' });
            const desc = el('input', { type: 'text', class: 'lib-input', placeholder: 'description (optional)' });
            const canFolder = 'showDirectoryPicker' in window;
            const inFolder = el('input', { type: 'radio', name: 'lib-new-where', value: 'folder', checked: canFolder, disabled: !canFolder });
            const inWC = el('input', { type: 'radio', name: 'lib-new-where', value: 'wc', checked: !canFolder });
            const body = el('div', {},
                el('label', { class: 'lib-field' }, el('span', { text: 'Name: ' }), name),
                el('label', { class: 'lib-field' }, el('span', { text: 'Description: ' }), desc),
                el('div', { class: 'lib-field' },
                    el('label', {}, inFolder, el('span', { text: ' in an empty folder on disk' + (canFolder ? '' : ' (needs a Chromium browser)') })),
                    el('label', {}, inWC, el('span', { text: ' as a new working copy in this browser (export it as a zip)' }))));
            const ok = await this.stepDialog('New library', body, [
                { text: 'Create', value: true, primary: true, check: () => (name.value.trim() ? '' : 'A library needs a name.') },
                { text: 'Cancel', value: null },
            ]);
            if (!ok) {
                return;
            }
            const res = await root.LibrarySteps.newLibraryFiles(wasmBridge, { name: name.value.trim(), description: desc.value.trim() });
            if (res.status === 'error') {
                this.showProblemsDialog('Couldn\'t create the library', res.error, res.problems);
                return;
            }
            try {
                if (inFolder.checked) {
                    let dir;
                    try {
                        dir = await window.showDirectoryPicker({ id: 'gottp-library', mode: 'readwrite' });
                    } catch (err) {
                        return; // cancelled
                    }
                    const store = new FolderStore(dir);
                    const present = await store.listFiles();
                    if (present.length > 0) {
                        this.notify(`${dir.name} isn't empty (it holds ${present.slice(0, 3).join(', ')}${present.length > 3 ? ', …' : ''}): choose an empty folder for a new library`, 'error');
                        return;
                    }
                    const session = new LibrarySession(store);
                    await session.open();
                    if (typeof store.ensureWritable === 'function') {
                        await store.ensureWritable();
                    }
                    await session.save({ reason: 'new library', files: [...res.files].map(([path, data]) => ({ path, data })) });
                    if (this.isOpen()) {
                        this.leave();
                    }
                    await this.openStore(store);
                } else {
                    const wc = await this.workingCopyStore();
                    if (await wc.hasLibrary()) {
                        const changed = await wc.changedSinceExport();
                        if (!window.confirm(`A new library replaces the working copy kept in this browser.${changed ? ' It has changes since it was last exported.' : ''} Replace it?`)) {
                            return;
                        }
                    }
                    if (this.isOpen()) {
                        this.leave();
                    }
                    await wc.replaceAll(res.files, { name: `${name.value.trim()} (new)` });
                    await this.openStore(wc);
                }
                this.notify(`Created library ${name.value.trim()} (id ${res.result.id})`, 'success');
            } catch (err) {
                await this.stepFailed('Creating the library', err);
            }
            this.updateMenu();
        }

        /** loadText reads a file the person chose as the exact text the engine gets ({text} or {error}). */
        async loadText(file, what) {
            try {
                return root.LibrarySteps.decodeText(new Uint8Array(await file.arrayBuffer()), `${what} ${file.name}`);
            } catch (err) {
                return { error: `Couldn't read ${file.name}: ${err.message}` };
            }
        }

        /**
         * stepForm shows a person step's form until the step is done or
         * cancelled: Apply checks the form (check(): why it can't be sent,
         * or ''), then runs the step (run(): the step's result); an engine
         * refusal is shown in the form, as the engine says it, and the form
         * stays open with what the person entered. Resolves to the step's
         * result, or null when cancelled.
         */
        async stepForm(title, view, applyText, check, run) {
            const errorBox = el('div', { class: 'lib-form-error', role: 'alert' });
            const body = el('div', {}, view.node, errorBox);
            for (;;) {
                const ok = await this.stepDialog(title, body, [
                    { text: applyText, value: true, primary: true, check },
                    { text: 'Cancel', value: null },
                ]);
                if (!ok) {
                    return null;
                }
                const r = await run();
                if (r.status !== 'error') {
                    return r;
                }
                const parts = [el('p', { class: 'lib-fail-text', text: `Nothing was written: ${r.error}` })];
                if ((r.problems || []).length) {
                    parts.push(el('ul', {}, ...r.problems.map(p => el('li', {}, el('code', { text: p.path }), el('span', { text: `: ${p.message}` })))));
                }
                errorBox.replaceChildren(...parts);
            }
        }

        /** guardNote says what the sample guard found in a step's new files. */
        guardNote(g) {
            const n = g && g.findings ? g.findings.length : 0;
            if (n === 0) {
                return '';
            }
            return ` The sample guard finds ${n} value${n === 1 ? '' : 's'} in the new files: accept or anonymize ${n === 1 ? 'it' : 'them'} (Notes) before the library leaves this machine.`;
        }

        /**
         * addSampleDialog is Add sample ("+" on the sample tabs, or Library →
         * Add sample…): the form, then LibrarySteps.addSample through the
         * engine, written to the library as one change set. The new sample
         * opens, unapproved, with the guard's marks.
         */
        async addSampleDialog() {
            if (!this.isOpen() || this.busy) {
                return;
            }
            const entry = this.current;
            if (!entry) {
                this.notify('Open a parser to add a sample to (or create one: Library → New parser…).', 'warning');
                return;
            }
            const Steps = root.LibrarySteps;
            const dir = entry.parser.path;
            const existing = entry.samples.map(s => s.name);
            if (isMultiInput(entry)) {
                await this.addSetDialog(entry, existing);
                return;
            }
            const view = Dialogs.addSampleView(el, {
                parser: dir,
                version: entry.parser.software_version,
                loadText: (f, what) => this.loadText(f, what),
                suggestName: Steps.suggestSampleName,
                notify: (m) => this.notify(m, 'warning'),
            });
            this.busy = true;
            try {
                const r = await this.stepForm(`Add sample to ${dir}`, view, 'Add sample',
                    () => Steps.addSampleRequest(dir, view.read(), existing).error || '',
                    async () => {
                        if (typeof this.store.ensureWritable === 'function') {
                            await this.store.ensureWritable();
                        }
                        return Steps.addSample(await this.stepContext(), Steps.addSampleRequest(dir, view.read(), existing).options);
                    });
                if (!r) {
                    return;
                }
                this.sample = r.result.sample;
                const base = r.result.based_on
                    ? ` ${r.result.parser} is a new software version's parser, its version list based on ${r.result.based_on} (pointers copied, no file).${(r.result.tests || []).length ? ` Its tests: ${r.result.tests.map(x => `${x.parser} ${x.status}`).join(', ')}.` : ''}`
                    : '';
                this.notify(`Added sample ${r.result.sample} to ${r.result.parser}, unapproved: approve it once its output is right.${base}${this.guardNote(r.result.guard)}`, r.result.guard && r.result.guard.findings.length ? 'warning' : 'success');
                await this.afterWrite(r.files, r.result.parser || dir);
            } catch (err) {
                await this.stepFailed('Adding the sample', err);
            } finally {
                this.busy = false;
            }
        }

        /**
         * addSetDialog is Add sample on a multi-input parser: one capture box
         * per declared input, the set's name, and how its version is known
         * (with "from the <input> capture"), then LibrarySteps.addSample
         * through the engine (gottp sample add --name --input...), written as
         * one change set. The new set opens, unapproved.
         */
        async addSetDialog(entry, existing) {
            const Steps = root.LibrarySteps;
            const dir = entry.parser.path;
            const inputNames = inputNamesOf(entry);
            const view = Dialogs.addSetView(el, {
                parser: dir,
                inputs: entry.inputs,
                inputNames,
                version: entry.parser.software_version,
                loadText: (f, what) => this.loadText(f, what),
                notify: (m) => this.notify(m, 'warning'),
            });
            this.busy = true;
            try {
                const r = await this.stepForm(`Add sample set to ${dir}`, view, 'Add sample set',
                    () => Steps.addSetRequest(dir, view.read(), existing, inputNames).error || '',
                    async () => {
                        if (typeof this.store.ensureWritable === 'function') {
                            await this.store.ensureWritable();
                        }
                        return Steps.addSample(await this.stepContext(), Steps.addSetRequest(dir, view.read(), existing, inputNames).options);
                    });
                if (!r) {
                    return;
                }
                this.sample = r.result.sample;
                this.notify(`Added sample set ${r.result.sample} to ${dir}, unapproved: approve it once its output is right.${this.guardNote(r.result.guard)}`, r.result.guard && r.result.guard.findings.length ? 'warning' : 'success');
                await this.afterWrite(r.files, dir);
            } catch (err) {
                await this.stepFailed('Adding the sample set', err);
            } finally {
                this.busy = false;
            }
        }

        /**
         * saveScratchAsParser is "Save scratch pad as parser…": New parser,
         * proposed from the scratch pad (put aside while the library is
         * open). With one input tab, a single-command parser whose first
         * sample is the tab's text; with more, a multi-input parser with one
         * input per tab (named after it; its command is asked for) and the
         * tabs' texts as its first sample set (LibrarySteps.scratchProposal).
         */
        async saveScratchAsParser() {
            if (!this.isOpen() || this.busy) {
                return;
            }
            const sc = this.scratch || Object.assign({ template: this.app.state.template }, typeof this.app.savedInputs === 'function' ? this.app.savedInputs() : { inputs: this.app.state.inputs });
            const proposal = root.LibrarySteps.scratchProposal(sc);
            if (!proposal.template.trim()) {
                this.notify('The scratch pad has no template to save: write one there first (close the library to go back to it).', 'warning');
                return;
            }
            await this.newParserDialog({ start: proposal, title: 'Save scratch pad as parser' });
        }

        /**
         * newParserDialog is New parser (Library → New parser…, or the
         * palette): the form, then LibrarySteps.newParser through the
         * engine, written as one change set of new files. The new parser
         * opens.
         */
        async newParserDialog(opts = {}) {
            if (!this.isOpen() || this.busy) {
                return;
            }
            const Steps = root.LibrarySteps;
            const view = Dialogs.newParserView(el, {
                start: opts.start || null,
                template: opts.start ? opts.start.template : undefined,
                platforms: this.loaded ? this.loaded.platforms.map(p => p.platform) : [],
                loadText: (f, what) => this.loadText(f, what),
                suggestName: Steps.suggestSampleName,
                notify: (m) => this.notify(m, 'warning'),
            });
            this.busy = true;
            try {
                const r = await this.stepForm(opts.title || 'New parser', view, 'Create parser',
                    () => Steps.newParserRequest(view.read()).error || '',
                    async () => {
                        if (typeof this.store.ensureWritable === 'function') {
                            await this.store.ensureWritable();
                        }
                        return Steps.newParser(await this.stepContext(), Steps.newParserRequest(view.read()).options);
                    });
                if (!r) {
                    return;
                }
                this.sample = r.result.sample || null;
                const set = r.result.parser && this.files && [...r.files].some(f => /\/samples\/[^/]+\/[^/]+\.txt$/.test(f.path));
                const sample = r.result.sample ? ` with sample${set ? ' set' : ''} ${r.result.sample} (unapproved)` : '; add samples with + on the sample tabs';
                this.notify(`Created parser ${r.result.parser}${sample}.${this.guardNote(r.result.guard)}`, r.result.guard && r.result.guard.findings.length ? 'warning' : 'success');
                await this.afterWrite(r.files, r.result.parser);
                const more = opts.start && opts.start.kind === 'single' && Array.isArray(opts.start.more) ? opts.start.more : [];
                if (more.length) {
                    const form = view.read();
                    if (r.result.sample) {
                        await this.addMoreSamples(r.result.parser, form.sample, r.result.sample, more, !!form.sameVersion);
                    } else {
                        this.notify(`The input's other samples (${more.map(m => m.name).join(', ')}) weren't added: the parser has no first sample. Add them with + on the sample tabs.`, 'warning');
                    }
                }
            } catch (err) {
                await this.stepFailed('Creating the parser', err);
            } finally {
                this.busy = false;
            }
        }

        /**
         * addMoreSamples adds a scratch input's other samples (#585) to a
         * parser New parser just made, one by one through Add sample
         * (LibrarySteps.addSample, as gottp sample add: the engine's name
         * rule and clash check, the sample guard's findings, one change
         * set each, refused when the parser changed since it was read),
         * each unapproved. Their provenance is only what the person stated
         * (LibrarySteps.extraSampleForm, #585 review B1): with "same
         * software version" ticked (sameVersion), the first sample's
         * version as the person's assertion, and never its evidence or
         * hardware; unticked, none is added, and the person is told to add
         * them with Add sample. One that fails is said, and the rest are
         * still tried.
         */
        async addMoreSamples(parser, first, firstName, more, sameVersion) {
            const Steps = root.LibrarySteps;
            if (!sameVersion) {
                this.notify(`The input's other sample${more.length === 1 ? '' : 's'} (${more.map(m => m.name).join(', ')}) ${more.length === 1 ? 'wasn\'t' : 'weren\'t'} added: you didn't say ${more.length === 1 ? 'it is' : 'they are'} from the same software version as ${firstName}. Add ${more.length === 1 ? 'it' : 'each'} with + on the sample tabs, saying how its version is known.`, 'warning');
                return { added: [], failed: [] };
            }
            const added = [];
            const failed = [];
            const findings = [];
            for (const m of more) {
                const entry = this.loaded && this.loaded.parsers ? this.loaded.parsers.find(p => p.parser.path === parser) : null;
                const existing = entry ? entry.samples.map(x => x.name) : [firstName].concat(added);
                const req = Steps.addSampleRequest(parser, Steps.extraSampleForm(first, m, true), existing);
                if (req.error) {
                    failed.push(`${m.name}: ${req.error}`);
                    continue;
                }
                try {
                    const r = await Steps.addSample(await this.stepContext(), req.options);
                    if (r.status !== 'added') {
                        failed.push(`${m.name}: ${r.error || r.status}`);
                        continue;
                    }
                    added.push(r.result.sample);
                    if (r.result.guard && r.result.guard.findings) {
                        findings.push(...r.result.guard.findings);
                    }
                    await this.afterWrite(r.files, r.result.parser || parser);
                } catch (err) {
                    failed.push(`${m.name}: ${err.message || err}`);
                }
            }
            if (added.length) {
                this.notify(`Added the input's other sample${added.length === 1 ? '' : 's'} ${added.join(', ')} to ${parser}, unapproved, ${first && first.version && first.version !== 'unknown' ? `software version ${first.version} asserted by you` : 'software version unknown'}.${this.guardNote(findings.length ? { findings } : null)}`, findings.length ? 'warning' : 'success');
            }
            if (failed.length) {
                this.notify(`Not added: ${failed.join('; ')}. Add ${failed.length === 1 ? 'it' : 'them'} with + on the sample tabs.`, 'error');
            }
            return { added, failed };
        }

        /**
         * saveGenerated is the save the Generate panel (js/generate-panel.js)
         * calls: it shows the derived
         * path, asks before replacing a parser, and writes the template,
         * schema, manifest and samples used, never approved output. req is
         * {platform, software_version, command, template, schema,
         * provenance: {generator, model_id, model_version, generator_version, allowlist_version, reference_doc}, samples:
         * [{name, text, expect_empty}]}. Resolves to the step's result.
         */
        async saveGenerated(req) {
            if (!this.isOpen()) {
                throw new Error('no library is open');
            }
            const ctx = await this.stepContext();
            const r = await this.answeringRefusals(() => root.LibrarySteps.saveGenerated(ctx, req, {
                showPath: (path) => this.notify(`Saving to ${path}`, 'info'),
                confirmReplace: (res) => {
                    const prev = res.previous || {};
                    const body = el('div', {},
                        el('p', { text: `A parser is at ${res.path} already. Replace its template${req.schema ? ', schema' : ''} and manifest provenance? Its samples, approved outputs and guard.yaml stay; the earlier provenance is recorded as provenance.previous.` }),
                        el('p', { class: 'lib-muted', text: `Earlier provenance: generator ${prev.generator || '?'}${prev.model_id ? `, model ${prev.model_id}` : ''}${prev.gottp_version ? `, stamped ${prev.gottp_version}` : ''}${prev.accepted ? `, accepted ${prev.accepted}` : ''}.` }));
                    return this.stepDialog('Replace a parser?', body, [
                        { text: 'Replace', value: true, primary: true },
                        { text: 'Cancel', value: false },
                    ]).then(v => v === true);
                },
            }));
            if (r.status === 'saved') {
                await this.afterWrite(r.files, r.result.path);
            }
            return r;
        }

        /**
         * answeringRefusals runs a step that saves (the Generate panel's
         * save): a refusal the engine answers with an option opens the
         * refusal dialog, with the editor busy until it is answered (a
         * generated template's provenance always differs, so a shared
         * template is always refused, and a new number is the offer). It
         * resolves the step's result, {status: 'saved', result: {path},
         * files: []} when saved through the dialog, or {status:
         * 'cancelled'}.
         */
        async answeringRefusals(step) {
            let failed;
            try {
                return await step();
            } catch (err) {
                failed = err;
            }
            const wasBusy = this.busy;
            this.busy = true;
            try {
                while (failed instanceof root.LibrarySteps.WriteRefusal) {
                    const dir = root.LibrarySteps.versionsOf(failed.changeSet)[0] || '';
                    let answered;
                    try {
                        answered = await this.offerRefusal(failed);
                    } catch (err) {
                        failed = err;
                        continue;
                    }
                    if (!answered) {
                        return { status: 'cancelled' };
                    }
                    return { status: 'saved', result: { path: dir }, files: [], answered };
                }
                throw failed;
            } finally {
                this.busy = wasBusy;
            }
        }

        showProblemsDialog(title, error, problems) {
            const body = document.getElementById('library-conflict-body');
            const items = (problems || []).map(p => el('li', {}, el('code', { text: p.path }), document.createTextNode(`: ${p.message}`)));
            body.replaceChildren(
                el('p', { class: 'lib-fail-text', text: title }),
                el('p', { text: error }),
                items.length ? el('ul', {}, ...items) : '',
                el('div', { class: 'modal-actions' }, el('button', {
                    class: 'button-primary',
                    text: 'Close',
                    onclick: () => this.app.closeModal('library-conflict-modal'),
                })));
            this.app.showModal('library-conflict-modal');
        }
    }

    root.LibraryMode = LibraryMode;
    root.libraryCaptureMarks = captureMarks;
    root.libraryLineDiff = lineDiff;
})(window);
