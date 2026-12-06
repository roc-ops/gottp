/**
 * Named inputs: the Input pane's tabs, one per input of the parse.
 *
 * The pure helpers check and change the inputs map ({name: text}, in tab
 * order) and say how the engine orders the inputs in its output. The
 * InputTabs class draws the tabs and gives each input its own Monaco model;
 * in library mode the tabs are the open parser's samples instead.
 *
 * Loaded as a plain script in the editor (window.EditorInputs) and as a
 * CommonJS module by editor/test/inputs.test.js.
 */
(function (root) {
    'use strict';

    const DEFAULT_INPUT = 'Default_Input';

    /**
     * The error text for an input name, or null when the name is good.
     * current is the input being renamed (it may keep its name).
     */
    function validateInputName(name, existing, current) {
        const n = typeof name === 'string' ? name : '';
        if (n.trim() === '') {
            return 'Name is empty';
        }
        if (n.trim() !== n) {
            return 'Name has leading or trailing spaces';
        }
        // gottp splits input= on commas; a quote or angle bracket would
        // break the template attribute that names the input.
        if (/[,"<>]/.test(n)) {
            return 'Name can\'t contain , " < or >';
        }
        // A plain object (the inputs map) can't hold it as its own key.
        if (n === '__proto__') {
            return 'Name can\'t be __proto__';
        }
        if (n !== current && (existing || []).includes(n)) {
            return `An input named ${n} already exists`;
        }
        return null;
    }

    /** The smallest unused input_<n>, n ≥ 2. */
    function nextInputName(existing) {
        const have = new Set(existing || []);
        let n = 2;
        while (have.has(`input_${n}`)) {
            n++;
        }
        return `input_${n}`;
    }

    /** A new map with to in from's place, the order kept. */
    function renameInput(inputs, from, to) {
        const out = {};
        for (const [k, v] of Object.entries(inputs)) {
            out[k === from ? to : k] = v;
        }
        return out;
    }

    /** A copy of name, right after it, named <name>_copy, <name>_copy2, … */
    function duplicateInput(inputs, name) {
        let copy = `${name}_copy`;
        for (let i = 2; Object.prototype.hasOwnProperty.call(inputs, copy); i++) {
            copy = `${name}_copy${i}`;
        }
        const out = {};
        for (const [k, v] of Object.entries(inputs)) {
            out[k] = v;
            if (k === name) {
                out[copy] = v;
            }
        }
        return { inputs: out, name: copy };
    }

    /** A new map without name. The last input can't be deleted. */
    function deleteInput(inputs, name) {
        if (Object.keys(inputs).length <= 1) {
            throw new Error('The last input can\'t be deleted');
        }
        const out = {};
        for (const [k, v] of Object.entries(inputs)) {
            if (k !== name) {
                out[k] = v;
            }
        }
        return out;
    }

    /**
     * A saved inputs map, repaired: string texts under non-empty names, in
     * order, null as ''. Never empty, and never throws.
     */
    function normalizeSavedInputs(raw) {
        const out = {};
        if (raw && typeof raw === 'object' && !Array.isArray(raw)) {
            for (const [k, v] of Object.entries(raw)) {
                if (k === '') {
                    continue;
                }
                if (typeof v === 'string') {
                    out[k] = v;
                } else if (v === null) {
                    out[k] = '';
                }
            }
        }
        if (Object.keys(out).length === 0) {
            out[DEFAULT_INPUT] = '';
        }
        return out;
    }

    /** Whether any input="…" (or '…') attribute of the template lists name. */
    function templateMentionsInput(template, name) {
        const re = /\binput\s*=\s*(?:"([^"]*)"|'([^']*)')/g;
        let m;
        while ((m = re.exec(String(template || ''))) !== null) {
            const list = m[1] !== undefined ? m[1] : m[2];
            if (list.split(',').some(s => s.trim() === name)) {
                return true;
            }
        }
        return false;
    }

    /**
     * The input whose result is item itemIndex of the output's outer array:
     * with no child templates, the output holds one item per input, in the
     * engine's order (engineInputOrder). null when that doesn't hold.
     */
    function inputAtOutputItem(inputNames, itemIndex, itemCount, hasChildTemplates) {
        if (hasChildTemplates || !Array.isArray(inputNames) || itemCount !== inputNames.length) {
            return null;
        }
        if (!Number.isInteger(itemIndex) || itemIndex < 0 || itemIndex >= inputNames.length) {
            return null;
        }
        return inputNames[itemIndex];
    }

    /**
     * Whether the output line has a key or value (not a bracket, comma,
     * colon or blank) at the 1-based column: hovering there follows the
     * value to its input's tab.
     */
    function onOutputValue(lineText, column) {
        const ch = String(lineText || '').charAt(column - 1);
        return ch !== '' && !/[\s[\]{},:]/.test(ch);
    }

    /** Compares two names as Go's sort.Strings does: by code point (UTF-8 bytes). */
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

    /**
     * The order the engine parses the inputs in, which is the order of the
     * output's outer items (internal/compiled/orchestrator.go, mapDatums
     * and collectDatums): the template's <input> tags first (a load="text"
     * tag with data gives a datum even when not passed), then the names in
     * the top-level groups' input=, group by group, then the other passed
     * names sorted. compiled is the compiled template (or its JSON text);
     * without one the names come back sorted.
     */
    function engineInputOrder(compiled, names) {
        let c = compiled;
        if (typeof c === 'string') {
            try {
                c = JSON.parse(c);
            } catch (err) {
                c = null;
            }
        }
        const passed = new Set(names || []);
        const order = [];
        const seen = new Set();
        const add = (n) => {
            if (!seen.has(n)) {
                seen.add(n);
                order.push(n);
            }
        };
        if (c && typeof c === 'object') {
            for (const t of Array.isArray(c.Inputs) ? c.Inputs : []) {
                if (t && typeof t.Name === 'string' && (passed.has(t.Name) || (t.Load === 'text' && t.Data))) {
                    add(t.Name);
                }
            }
            for (const g of Array.isArray(c.Groups) ? c.Groups : []) {
                if (!g || g.IsNested || typeof g.Input !== 'string') {
                    continue;
                }
                for (const n of g.Input.split(',')) {
                    const name = n.trim();
                    if (name && passed.has(name)) {
                        add(name);
                    }
                }
            }
        }
        for (const n of Array.from(passed).sort(compareNames)) {
            add(n);
        }
        return order;
    }

    // ---- The tabs (browser only) ------------------------------------------

    /**
     * InputTabs draws the Input pane's tabs and switches the input editor
     * between them.
     *
     * Scratch pad: one tab per input, each with its own Monaco model (its
     * view state is kept across switches), plus "+" and a ⋯ menu per tab
     * (rename, duplicate, load from file, delete).
     *
     * Library mode (showSamples): the tabs are the open parser's samples,
     * shown in one shared model (the library's code sets its text); the
     * scratch models are left as they were until showScratch. "+" shows in
     * sample mode only when onAddSample is set (Part 5b's "Add sample"), and
     * samples have no ⋯ menu.
     *
     * A multi-input parser (showCaptures): a sample-set picker (a select)
     * comes first, then one tab per capture of the open set, one per
     * declared input, in the same shared model; "+" adds a sample set. The
     * active key is then the shown capture's input name, so the parse,
     * the source map's decorations and click-to-source are the capture's.
     *
     * opts: {container, editor, onChange(inputs), onSwitch(name),
     * notify(msg, type), template(): string, confirm(msg): boolean,
     * beforeSwitch()}. onChange gets the whole map after a tab action.
     */
    class InputTabs {
        constructor(opts) {
            this.container = opts.container;
            this.editor = opts.editor;
            this.onChange = opts.onChange || (() => {});
            this.onSwitch = opts.onSwitch || (() => {});
            this.beforeSwitch = opts.beforeSwitch || (() => {});
            this.notify = opts.notify || (() => {});
            this.template = opts.template || (() => '');
            this.confirm = opts.confirm || (msg => window.confirm(msg));
            this.prompt = opts.prompt || ((msg, v) => window.prompt(msg, v));
            this.models = new Map(); // name -> {model, view}
            this.active = null;
            this.counts = {};
            this.sampleMode = false;
            this.samples = [];
            this.selectedSample = null;
            this.onSelectSample = null;
            this.libraryModel = null;
            // A multi-input parser's captures (showCaptures), or null.
            this.captures = null;
            this.selectedCapture = null;
            this.onSelectCapture = null;
            // The hook Part 5b sets to add a sample from "+" in library mode.
            this.onAddSample = null;
            this.menu = null;
            this.fileInput = null;
            this.closeMenuOnClick = (e) => {
                if (this.menu && !this.menu.contains(e.target)) {
                    this.closeMenu();
                }
            };
            this.closeMenuOnKey = (e) => {
                if (e.key === 'Escape') {
                    this.closeMenu();
                }
            };
            this.setInputs({ [DEFAULT_INPUT]: '' });
        }

        names() {
            return Array.from(this.models.keys());
        }

        /** setInputs replaces every scratch input (and leaves sample mode). */
        setInputs(inputs, active) {
            this.closeMenu();
            const map = normalizeSavedInputs(inputs);
            const old = this.models;
            this.models = new Map();
            for (const [name, text] of Object.entries(map)) {
                this.models.set(name, { model: monaco.editor.createModel(text, 'plaintext'), view: null });
            }
            this.counts = {};
            this.sampleMode = false;
            this.active = Object.prototype.hasOwnProperty.call(map, active) ? active : Object.keys(map)[0];
            this.editor.setModel(this.models.get(this.active).model);
            for (const m of old.values()) {
                m.model.dispose();
            }
            this.render();
        }

        /**
         * The selected tab's name: the input's, in library mode the
         * sample's, and for a multi-input parser the shown capture's input.
         */
        activeName() {
            if (this.isCaptureMode()) {
                return this.selectedCapture;
            }
            return this.sampleMode ? this.selectedSample : this.active;
        }

        /** The key of state.inputs the editor's text goes in. */
        activeKey() {
            if (this.isCaptureMode()) {
                return this.selectedCapture;
            }
            return this.sampleMode ? DEFAULT_INPUT : this.active;
        }

        isSampleMode() {
            return this.sampleMode;
        }

        /** isCaptureMode: the tabs are a multi-input parser's captures. */
        isCaptureMode() {
            return this.sampleMode && this.captures !== null;
        }

        /**
         * hasTab is whether name is a tab that select(name) shows: a
         * scratch input, or a capture of the open sample set.
         */
        hasTab(name) {
            if (this.isCaptureMode()) {
                return this.captures.some(c => c.name === name);
            }
            return !this.sampleMode && this.models.has(name);
        }

        /** select shows the named tab: an input, or in library mode a sample (or a capture). */
        select(name) {
            if (this.isCaptureMode()) {
                if (name !== this.selectedCapture && this.onSelectCapture && this.hasTab(name)) {
                    this.onSelectCapture(name);
                }
                return;
            }
            if (this.sampleMode) {
                if (name !== this.selectedSample && this.onSelectSample && this.samples.some(s => s.name === name)) {
                    this.onSelectSample(name);
                }
                return;
            }
            if (name === this.active || !this.models.has(name)) {
                return;
            }
            this.beforeSwitch();
            const cur = this.models.get(this.active);
            if (cur) {
                cur.view = this.editor.saveViewState();
            }
            this.active = name;
            const next = this.models.get(name);
            this.editor.setModel(next.model);
            if (next.view) {
                this.editor.restoreViewState(next.view);
            }
            this.render();
            this.onSwitch(name);
        }

        /** The scratch inputs' texts, in tab order. */
        values() {
            const out = {};
            for (const [name, m] of this.models) {
                out[name] = m.model.getValue();
            }
            return out;
        }

        /** The scratch input's model (for decorations), or null. */
        modelOf(name) {
            if (this.isCaptureMode()) {
                return name === this.selectedCapture ? this.libraryModel : null;
            }
            if (this.sampleMode) {
                return name === DEFAULT_INPUT ? this.libraryModel : null;
            }
            const m = this.models.get(name);
            return m ? m.model : null;
        }

        /** setCounts shows each tab's unmatched-line count (0 hides it). */
        setCounts(counts) {
            this.counts = counts || {};
            this.render();
        }

        /**
         * showSamples makes the tabs the open parser's samples. samples are
         * {name, mark}; selected is the shown sample; onSelect(name) is
         * library mode's selectSample.
         */
        showSamples(samples, selected, onSelect) {
            this.enterSampleMode();
            this.captures = null;
            this.selectedCapture = null;
            this.onSelectCapture = null;
            this.samples = Array.isArray(samples) ? samples.slice() : [];
            this.selectedSample = selected;
            this.onSelectSample = onSelect || null;
            this.render();
        }

        /**
         * showCaptures makes the tabs a multi-input parser's open sample
         * set: sets ({name, mark}) fill the set picker, selectedSet is the
         * open set and onSelectSet(name) opens another; captures ({name,
         * mark}, one per declared input) are the tabs, selectedCapture the
         * shown one and onSelectCapture(name) shows another.
         */
        showCaptures(sets, selectedSet, onSelectSet, captures, selectedCapture, onSelectCapture) {
            this.enterSampleMode();
            this.samples = Array.isArray(sets) ? sets.slice() : [];
            this.selectedSample = selectedSet;
            this.onSelectSample = onSelectSet || null;
            this.captures = Array.isArray(captures) ? captures.slice() : [];
            this.selectedCapture = selectedCapture;
            this.onSelectCapture = onSelectCapture || null;
            this.render();
        }

        /** setCaptureMarks replaces the capture tabs' marks ({input: mark}). */
        setCaptureMarks(marks) {
            if (!this.isCaptureMode()) {
                return;
            }
            this.captures = this.captures.map(c => ({ name: c.name, mark: (marks && marks[c.name]) || '' }));
            this.render();
        }

        markCapture(name) {
            this.selectedCapture = name;
            this.render();
        }

        /** enterSampleMode puts the shared library model in the editor, once. */
        enterSampleMode() {
            if (!this.sampleMode) {
                this.closeMenu();
                const cur = this.models.get(this.active);
                if (cur) {
                    cur.view = this.editor.saveViewState();
                }
                if (!this.libraryModel || this.libraryModel.isDisposed()) {
                    this.libraryModel = monaco.editor.createModel('', 'plaintext');
                }
                this.beforeSwitch();
                this.editor.setModel(this.libraryModel);
                this.sampleMode = true;
                this.counts = {};
            }
        }

        markSelected(name) {
            this.selectedSample = name;
            this.render();
        }

        /**
         * showScratch leaves sample mode: the scratch models come back with
         * their text and tab. With inputs that differ from them (or none
         * kept), the tabs are rebuilt from inputs.
         */
        showScratch(inputs) {
            const wasSamples = this.sampleMode;
            this.sampleMode = false;
            this.samples = [];
            this.selectedSample = null;
            this.onSelectSample = null;
            this.captures = null;
            this.selectedCapture = null;
            this.onSelectCapture = null;
            this.counts = {};
            if (inputs && !sameInputs(this.values(), normalizeSavedInputs(inputs))) {
                this.setInputs(inputs, this.active);
                return;
            }
            if (wasSamples) {
                const cur = this.models.get(this.active);
                this.editor.setModel(cur.model);
                if (cur.view) {
                    this.editor.restoreViewState(cur.view);
                }
            }
            this.render();
        }

        // ---- Tab actions --------------------------------------------------

        changed() {
            this.render();
            this.onChange(this.values());
        }

        /** rebuild applies a new map to the models, keeping the ones whose name stays. */
        rebuild(map, active, renamed) {
            const old = this.models;
            const keep = new Set();
            this.models = new Map();
            for (const [name, text] of Object.entries(map)) {
                const from = renamed && renamed[1] === name ? renamed[0] : name;
                const m = old.get(from);
                if (m && !keep.has(from)) {
                    keep.add(from);
                    this.models.set(name, m);
                } else {
                    this.models.set(name, { model: monaco.editor.createModel(text, 'plaintext'), view: null });
                }
            }
            const prev = this.active;
            this.active = this.models.has(active) ? active : Object.keys(map)[0];
            if (renamed) {
                const n = this.counts[renamed[0]];
                delete this.counts[renamed[0]];
                if (n) {
                    this.counts[renamed[1]] = n;
                }
            }
            const switching = old.get(prev) !== this.models.get(this.active);
            if (switching) {
                this.beforeSwitch();
                const cur = old.get(prev);
                if (cur) {
                    cur.view = this.editor.saveViewState();
                }
                this.editor.setModel(this.models.get(this.active).model);
            }
            for (const [name, m] of old) {
                if (!keep.has(name)) {
                    m.model.dispose();
                }
            }
            if (switching) {
                this.onSwitch(this.active);
            }
        }

        add() {
            if (this.sampleMode) {
                if (typeof this.onAddSample === 'function') {
                    this.onAddSample();
                }
                return;
            }
            const name = nextInputName(this.names());
            this.rebuild(Object.assign(this.values(), { [name]: '' }), name);
            this.changed();
            this.select(name);
        }

        rename(name) {
            const to = this.prompt(`Rename input "${name}" to:`, name);
            if (to === null || to === undefined || to === name) {
                return;
            }
            const err = validateInputName(to, this.names(), name);
            if (err) {
                this.notify(err, 'error');
                return;
            }
            this.rebuild(renameInput(this.values(), name, to), this.active === name ? to : this.active, [name, to]);
            this.changed();
            if (templateMentionsInput(this.template(), name)) {
                this.notify(`The template still routes input="${name}"; update it to ${to}`, 'warning');
            }
        }

        duplicate(name) {
            const d = duplicateInput(this.values(), name);
            this.rebuild(d.inputs, this.active);
            this.changed();
            this.select(d.name);
        }

        loadFromFile(name) {
            if (!this.fileInput) {
                this.fileInput = document.createElement('input');
                this.fileInput.type = 'file';
                this.fileInput.hidden = true;
                document.body.append(this.fileInput);
            }
            const input = this.fileInput;
            input.value = '';
            input.onchange = () => {
                const file = input.files && input.files[0];
                if (!file) {
                    return;
                }
                const reader = new FileReader();
                reader.onload = () => {
                    const m = this.models.get(name);
                    if (!m || this.sampleMode) {
                        return;
                    }
                    const text = String(reader.result);
                    // An edit, so undo works and onDidChangeModelContent
                    // runs for the shown input.
                    m.model.pushEditOperations([], [{ range: m.model.getFullModelRange(), text }], () => null);
                    if (name !== this.active) {
                        this.changed();
                    }
                    this.notify(`Loaded ${file.name} into ${name}`, 'success');
                };
                reader.onerror = () => this.notify(`Couldn't read ${file.name}`, 'error');
                reader.readAsText(file);
            };
            input.click();
        }

        remove(name) {
            if (this.models.size <= 1) {
                this.notify('The last input can\'t be deleted', 'warning');
                return;
            }
            const m = this.models.get(name);
            if (m && m.model.getValue() !== '' && !this.confirm(`Delete input "${name}" and its text?`)) {
                return;
            }
            const names = this.names();
            const i = names.indexOf(name);
            const active = this.active === name ? names[i + 1 < names.length ? i + 1 : i - 1] : this.active;
            delete this.counts[name];
            this.rebuild(deleteInput(this.values(), name), active);
            this.changed();
        }

        // ---- Drawing ------------------------------------------------------

        render() {
            const c = this.container;
            if (!c) {
                return;
            }
            const tabs = [];
            if (this.isCaptureMode()) {
                tabs.push(this.setPicker());
                for (const cap of this.captures) {
                    tabs.push(this.tab(cap.name, `${cap.mark ? cap.mark + ' ' : ''}${cap.name}`, cap.name === this.selectedCapture, false));
                }
            } else if (this.sampleMode) {
                for (const s of this.samples) {
                    tabs.push(this.tab(s.name, `${s.mark ? s.mark + ' ' : ''}${s.name}`, s.name === this.selectedSample, false));
                }
            } else {
                for (const name of this.models.keys()) {
                    tabs.push(this.tab(name, name, name === this.active, true));
                }
            }
            if (!this.sampleMode || typeof this.onAddSample === 'function') {
                const plus = document.createElement('button');
                plus.type = 'button';
                plus.className = 'input-tab-add';
                plus.textContent = '+';
                plus.title = this.isCaptureMode() ? 'Add sample set' : this.sampleMode ? 'Add sample' : 'New input';
                plus.setAttribute('aria-label', plus.title);
                plus.addEventListener('click', () => this.add());
                tabs.push(plus);
            }
            c.replaceChildren(...tabs);
            c.classList.toggle('sample-tabs', this.sampleMode);
            c.classList.toggle('capture-tabs', this.isCaptureMode());
            const sel = c.querySelector('.input-tab.active');
            if (sel && typeof sel.scrollIntoView === 'function') {
                sel.scrollIntoView({ block: 'nearest', inline: 'nearest' });
            }
        }

        tab(name, label, active, withMenu) {
            const wrap = document.createElement('div');
            wrap.className = 'input-tab' + (active ? ' active' : '');
            wrap.dataset.name = name;
            const b = document.createElement('button');
            b.type = 'button';
            b.className = 'input-tab-label';
            b.setAttribute('role', 'tab');
            b.setAttribute('aria-selected', active ? 'true' : 'false');
            b.title = this.isCaptureMode() ? `Capture of input ${name} in sample set ${this.selectedSample}` : this.sampleMode ? `Sample ${name}` : `Input ${name}`;
            const text = document.createElement('span');
            text.textContent = label;
            b.append(text);
            const n = this.counts[name];
            if (n > 0) {
                const count = document.createElement('span');
                count.className = 'tab-count';
                count.textContent = String(n);
                count.title = `${n} unmatched line${n === 1 ? '' : 's'}`;
                b.append(count);
            }
            b.addEventListener('click', () => this.select(name));
            wrap.append(b);
            if (withMenu) {
                const menu = document.createElement('button');
                menu.type = 'button';
                menu.className = 'tab-menu';
                menu.textContent = '⋯';
                menu.title = `Actions for ${name}`;
                menu.setAttribute('aria-label', `Input actions for ${name}`);
                menu.setAttribute('aria-haspopup', 'menu');
                menu.addEventListener('click', (e) => {
                    e.stopPropagation();
                    this.openMenu(name, menu);
                });
                wrap.append(menu);
            }
            return wrap;
        }

        /**
         * setPicker is the sample-set picker of a multi-input parser: a
         * select of its sets, each with its check mark, the open one
         * selected. Choosing one opens it.
         */
        setPicker() {
            const sel = document.createElement('select');
            sel.className = 'input-set-picker format-select';
            sel.title = 'Sample set: its captures are the tabs';
            sel.setAttribute('aria-label', 'Sample set');
            if (this.samples.length === 0) {
                const o = document.createElement('option');
                o.value = '';
                o.textContent = 'no sample sets';
                sel.append(o);
                sel.disabled = true;
            }
            for (const s of this.samples) {
                const o = document.createElement('option');
                o.value = s.name;
                o.textContent = `${s.mark ? s.mark + ' ' : ''}${s.name}`;
                if (s.name === this.selectedSample) {
                    o.selected = true;
                }
                sel.append(o);
            }
            sel.value = this.selectedSample === null ? '' : this.selectedSample;
            sel.addEventListener('change', () => {
                const name = sel.value;
                if (name !== this.selectedSample && this.onSelectSample && this.samples.some(s => s.name === name)) {
                    this.onSelectSample(name);
                }
            });
            return sel;
        }

        openMenu(name, anchor) {
            const wasOpen = this.menu && this.menu.dataset.name === name;
            this.closeMenu();
            if (wasOpen) {
                return;
            }
            const m = document.createElement('div');
            m.className = 'input-tab-menu';
            m.setAttribute('role', 'menu');
            m.dataset.name = name;
            const item = (text, fn, disabled, title) => {
                const b = document.createElement('button');
                b.type = 'button';
                b.setAttribute('role', 'menuitem');
                b.textContent = text;
                b.disabled = !!disabled;
                if (title) {
                    b.title = title;
                }
                b.addEventListener('click', () => {
                    this.closeMenu();
                    fn();
                });
                m.append(b);
            };
            const last = this.models.size <= 1;
            item('Rename…', () => this.rename(name));
            item('Duplicate', () => this.duplicate(name));
            item('Load from file…', () => this.loadFromFile(name));
            item('Delete', () => this.remove(name), last, last ? 'The last input can\'t be deleted' : '');
            document.body.append(m);
            const r = anchor.getBoundingClientRect();
            const w = m.offsetWidth;
            m.style.left = `${Math.max(4, Math.min(r.left, window.innerWidth - w - 4))}px`;
            m.style.top = `${r.bottom + 2}px`;
            this.menu = m;
            const first = m.querySelector('button:not([disabled])');
            if (first) {
                first.focus();
            }
            // The click that opened the menu is past its mousedown, so
            // these can listen at once.
            document.addEventListener('mousedown', this.closeMenuOnClick, true);
            document.addEventListener('keydown', this.closeMenuOnKey, true);
        }

        closeMenu() {
            if (this.menu) {
                this.menu.remove();
                this.menu = null;
            }
            document.removeEventListener('mousedown', this.closeMenuOnClick, true);
            document.removeEventListener('keydown', this.closeMenuOnKey, true);
        }
    }

    function sameInputs(a, b) {
        const ka = Object.keys(a);
        const kb = Object.keys(b);
        return ka.length === kb.length && ka.every((k, i) => k === kb[i] && a[k] === b[k]);
    }

    const api = {
        InputTabs,
        DEFAULT_INPUT,
        validateInputName,
        nextInputName,
        renameInput,
        duplicateInput,
        deleteInput,
        normalizeSavedInputs,
        templateMentionsInput,
        inputAtOutputItem,
        onOutputValue,
        compareNames,
        engineInputOrder,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorInputs = api;
    }
})(typeof window !== 'undefined' ? window : this);
