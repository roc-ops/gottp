/**
 * Named inputs: the Input pane's tabs, one per input of the parse.
 *
 * The pure helpers check and change the inputs map ({name: text}, in tab
 * order; the tabs keep {name: sample set} the same way) and say how the
 * engine orders the inputs in its output. The InputTabs class draws the
 * tabs and the sample strip, and gives each sample of each input its own
 * Monaco model (#585, js/samples.js); in library mode the input is the
 * open parser's command and the strip its samples instead.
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
        // break the template attribute that names the input. A / would
        // make input/sample, how a sample of an input is named (#585),
        // ambiguous; a saved name with one still loads.
        if (/[,"<>/]/.test(n)) {
            return 'Name can\'t contain , " < > or /';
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

    /** The sample-set helpers (js/samples.js): window.EditorSamples, or required under Node. */
    const Samples = (typeof module !== 'undefined' && module.exports) ? require('./samples.js') : root.EditorSamples;
    const Problems = (typeof module !== 'undefined' && module.exports) ? require('./problems.js') : root.EditorProblems;

    /**
     * InputTabs draws the Input pane's tabs and switches the input editor
     * between them.
     *
     * Scratch pad: one tab per input, plus "+" and a ⋯ menu per tab
     * (rename, duplicate, add sample, load from file, delete). Each input
     * holds a sample set (#585, js/samples.js): one or more samples,
     * captures of its command, each with its own Monaco model (its view
     * state kept across switches). The sample strip under the tabs
     * (sampleContainer) shows the shown input's samples when it has more
     * than one: a tab per sample, with a ⋯ menu (rename, move left or
     * right, load from file, delete), and "+" to add one.
     *
     * Library mode (showSamples): a single-command parser is one input, its
     * command, and its samples are that input's samples: the input row
     * shows the command, and the sample strip the samples, in one shared
     * model (the library's code sets its text); the scratch models are left
     * as they were until showScratch. "+" in the strip shows only when
     * onAddSample is set (Part 5b's "Add sample"), and library samples have
     * no ⋯ menu (renaming or deleting a library sample is a library step).
     *
     * A multi-input parser (showCaptures): a sample-set picker (a select)
     * comes first, then one tab per capture of the open set, one per
     * declared input, in the same shared model; "+" adds a sample set. The
     * active key is then the shown capture's input name, so the parse,
     * the source map's decorations and click-to-source are the capture's.
     *
     * opts: {container, sampleContainer, editor, onChange(inputs),
     * onSwitch(name), onSampleSwitch(input, sample), notify(msg, type),
     * template(): string, confirm(msg): boolean, beforeSwitch()}. onChange
     * gets the whole map (each input's shown text) after a tab or sample
     * action; onSampleSwitch runs when another sample of an input is shown.
     */
    class InputTabs {
        constructor(opts) {
            this.container = opts.container;
            this.sampleContainer = opts.sampleContainer || null;
            this.editor = opts.editor;
            this.onChange = opts.onChange || (() => {});
            this.onSwitch = opts.onSwitch || (() => {});
            this.onSampleSwitch = opts.onSampleSwitch || (() => {});
            this.beforeSwitch = opts.beforeSwitch || (() => {});
            this.notify = opts.notify || (() => {});
            this.template = opts.template || (() => '');
            this.confirm = opts.confirm || (msg => window.confirm(msg));
            this.prompt = opts.prompt || ((msg, v) => window.prompt(msg, v));
            // name -> {samples: [{name, model, view}], active}
            this.models = new Map();
            this.active = null;
            this.counts = {};
            this.sampleCounts = {}; // {input: {sample: unmatched lines}}
            this.sampleMode = false;
            this.samples = [];
            this.selectedSample = null;
            this.onSelectSample = null;
            this.libraryModel = null;
            // The library single-command parser's input: its command.
            this.libraryInput = '';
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

        /** entryOf makes an input's entry from its sample set: a model per sample. */
        static entryOf(set) {
            const c = Samples.cleanSet(set);
            return {
                samples: c.samples.map(s => ({ name: s.name, model: monaco.editor.createModel(s.text, 'plaintext'), view: null })),
                active: c.active,
            };
        }

        /** shownOf is an entry's shown sample: {name, model, view}. */
        static shownOf(entry) {
            return entry.samples[entry.active];
        }

        static disposeEntry(entry) {
            for (const s of entry.samples) {
                s.model.dispose();
            }
        }

        /**
         * setInputs replaces every scratch input (and leaves sample mode).
         * inputs is {name: shown text}; inputSamples, as a saved workspace
         * has it (EditorSamples.savedFromSets), each input's other samples.
         */
        setInputs(inputs, active, inputSamples) {
            this.closeMenu();
            const sets = Samples.setsFromSaved(normalizeSavedInputs(inputs), inputSamples);
            this.setSets(sets, active);
        }

        /** setSets replaces every scratch input with sets ({input: sample set}). */
        setSets(sets, active) {
            this.closeMenu();
            const map = Object.keys(sets || {}).length ? sets : { [DEFAULT_INPUT]: Samples.singleSet('') };
            const old = this.models;
            this.models = new Map();
            for (const [name, set] of Object.entries(map)) {
                this.models.set(name, InputTabs.entryOf(set));
            }
            this.counts = {};
            this.sampleCounts = {};
            this.sampleMode = false;
            this.active = Object.prototype.hasOwnProperty.call(map, active) ? active : Object.keys(map)[0];
            this.editor.setModel(InputTabs.shownOf(this.models.get(this.active)).model);
            for (const m of old.values()) {
                InputTabs.disposeEntry(m);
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

        /** The shown scratch input's shown sample's name, or null in library mode. */
        activeSample() {
            if (this.sampleMode) {
                return null;
            }
            const e = this.models.get(this.active);
            return e ? InputTabs.shownOf(e).name : null;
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

        /** hasSample is whether the scratch input has a sample of that name. */
        hasSample(input, sample) {
            const e = !this.sampleMode && this.models.get(input);
            return !!e && e.samples.some(s => s.name === sample);
        }

        /** sampleCount is how many samples the scratch input has (0 when it isn't one). */
        sampleCount(input) {
            const e = this.models.get(input);
            return e ? e.samples.length : 0;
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
                InputTabs.shownOf(cur).view = this.editor.saveViewState();
            }
            this.active = name;
            const next = InputTabs.shownOf(this.models.get(name));
            this.editor.setModel(next.model);
            if (next.view) {
                this.editor.restoreViewState(next.view);
            }
            this.render();
            this.onSwitch(name);
        }

        /**
         * selectSample shows another sample of a scratch input (the shown
         * input unless input is given, which is then shown too).
         */
        selectSample(sample, input) {
            if (this.sampleMode) {
                return;
            }
            const name = input === undefined ? this.active : input;
            const e = this.models.get(name);
            const i = e ? e.samples.findIndex(s => s.name === sample) : -1;
            if (i < 0) {
                return;
            }
            if (name !== this.active) {
                // Set the input's sample first, so select shows it.
                e.active = i;
                this.select(name);
                this.onSampleSwitch(name, sample);
                return;
            }
            if (i === e.active) {
                return;
            }
            this.beforeSwitch();
            InputTabs.shownOf(e).view = this.editor.saveViewState();
            e.active = i;
            const next = InputTabs.shownOf(e);
            this.editor.setModel(next.model);
            if (next.view) {
                this.editor.restoreViewState(next.view);
            }
            this.render();
            this.onSampleSwitch(name, sample);
        }

        /** The scratch inputs' shown texts, in tab order. */
        values() {
            const out = {};
            for (const [name, e] of this.models) {
                out[name] = InputTabs.shownOf(e).model.getValue();
            }
            return out;
        }

        /** The scratch inputs' sample sets ({input: {samples: [{name, text}], active}}), in tab order. */
        sampleSets() {
            const out = {};
            for (const [name, e] of this.models) {
                out[name] = { samples: e.samples.map(s => ({ name: s.name, text: s.model.getValue() })), active: e.active };
            }
            return out;
        }

        /**
         * The model of a scratch input's shown sample (or of the named
         * sample), for decorations; in library mode the shared model of
         * the shown sample or capture. null when there is none.
         */
        modelOf(name, sample) {
            if (this.isCaptureMode()) {
                return name === this.selectedCapture ? this.libraryModel : null;
            }
            if (this.sampleMode) {
                return name === DEFAULT_INPUT ? this.libraryModel : null;
            }
            const e = this.models.get(name);
            if (!e) {
                return null;
            }
            if (sample === undefined || sample === null) {
                return InputTabs.shownOf(e).model;
            }
            const s = e.samples.find(x => x.name === sample);
            return s ? s.model : null;
        }

        /**
         * setCounts shows each tab's unmatched-line count (0 hides it):
         * counts is {input: n} for the shown samples; sampleCounts, {input:
         * {sample: n}}, each sample's own, on the sample strip;
         * inProblems, {input: k}, how many of an input's counted lines
         * Problems lists as gate 1 failures, not Notes, which its tooltip
         * says (#906).
         */
        setCounts(counts, sampleCounts, inProblems) {
            this.counts = counts || {};
            this.sampleCounts = sampleCounts || {};
            this.countsInProblems = inProblems || {};
            this.render();
        }

        /**
         * setCountsInProblems updates only how many of each count Problems
         * lists (setCounts's inProblems), as a newer library verdict
         * says; the same numbers render nothing.
         */
        setCountsInProblems(inProblems) {
            const next = inProblems || {};
            if (JSON.stringify(next) === JSON.stringify(this.countsInProblems || {})) {
                return;
            }
            this.countsInProblems = next;
            this.render();
        }

        /**
         * showSamples makes the tabs the open parser's samples. samples are
         * {name, mark}; selected is the shown sample; onSelect(name) is
         * library mode's selectSample; input names the parser's one input
         * (its command) on the input row.
         */
        showSamples(samples, selected, onSelect, input) {
            this.enterSampleMode();
            this.captures = null;
            this.selectedCapture = null;
            this.onSelectCapture = null;
            this.samples = Array.isArray(samples) ? samples.slice() : [];
            this.selectedSample = selected;
            this.onSelectSample = onSelect || null;
            if (input !== undefined) {
                this.libraryInput = input || '';
            }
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
                    InputTabs.shownOf(cur).view = this.editor.saveViewState();
                }
                if (!this.libraryModel || this.libraryModel.isDisposed()) {
                    this.libraryModel = monaco.editor.createModel('', 'plaintext');
                }
                this.beforeSwitch();
                this.editor.setModel(this.libraryModel);
                this.sampleMode = true;
                this.counts = {};
                this.sampleCounts = {};
            }
        }

        markSelected(name) {
            this.selectedSample = name;
            this.render();
        }

        /**
         * showScratch leaves sample mode: the scratch models come back with
         * their text and tab. With inputs (and inputSamples) that differ
         * from them, the tabs are rebuilt from those.
         */
        showScratch(inputs, inputSamples) {
            const wasSamples = this.sampleMode;
            this.sampleMode = false;
            this.samples = [];
            this.selectedSample = null;
            this.onSelectSample = null;
            this.captures = null;
            this.selectedCapture = null;
            this.onSelectCapture = null;
            this.libraryInput = '';
            this.counts = {};
            this.sampleCounts = {};
            if (inputs) {
                const want = Samples.setsFromSaved(normalizeSavedInputs(inputs), inputSamples);
                if (!sameSets(this.sampleSets(), want)) {
                    this.setSets(want, this.active);
                    return;
                }
            }
            if (wasSamples) {
                const cur = InputTabs.shownOf(this.models.get(this.active));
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

        /**
         * rebuild applies a new map of sample sets ({input: set}) to the
         * models, keeping the entries whose name stays (renamed: [from,
         * to] keeps from's entry under to).
         */
        rebuild(map, active, renamed) {
            const old = this.models;
            const keep = new Set();
            this.models = new Map();
            for (const [name, set] of Object.entries(map)) {
                const from = renamed && renamed[1] === name ? renamed[0] : name;
                const m = old.get(from);
                if (m && !keep.has(from)) {
                    keep.add(from);
                    this.models.set(name, m);
                } else {
                    this.models.set(name, InputTabs.entryOf(set));
                }
            }
            const prev = this.active;
            this.active = this.models.has(active) ? active : Object.keys(map)[0];
            if (renamed) {
                for (const counts of [this.counts, this.sampleCounts]) {
                    const n = counts[renamed[0]];
                    delete counts[renamed[0]];
                    if (n) {
                        counts[renamed[1]] = n;
                    }
                }
            }
            const prevShown = old.get(prev) ? InputTabs.shownOf(old.get(prev)) : null;
            const nowShown = InputTabs.shownOf(this.models.get(this.active));
            const switching = prevShown !== nowShown;
            if (switching) {
                this.beforeSwitch();
                if (prevShown) {
                    prevShown.view = this.editor.saveViewState();
                }
                this.editor.setModel(nowShown.model);
            }
            for (const [name, m] of old) {
                if (!keep.has(name)) {
                    InputTabs.disposeEntry(m);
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
            this.rebuild(Object.assign(this.sampleSets(), { [name]: Samples.singleSet('') }), name);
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
            this.rebuild(renameInput(this.sampleSets(), name, to), this.active === name ? to : this.active, [name, to]);
            this.changed();
            if (templateMentionsInput(this.template(), name)) {
                this.notify(`The template still routes input="${name}"; update it to ${to}`, 'warning');
            }
        }

        /** duplicate copies an input, every sample of it, right after it. */
        duplicate(name) {
            const d = duplicateInput(this.sampleSets(), name);
            this.rebuild(d.inputs, this.active);
            this.changed();
            this.select(d.name);
        }

        /**
         * loadFromFile reads a file into an input's shown sample (or the
         * named sample), as an edit, so undo works.
         */
        loadFromFile(name, sample) {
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
                    const e = this.models.get(name);
                    const s = e && (sample === undefined ? InputTabs.shownOf(e) : e.samples.find(x => x.name === sample));
                    if (!s || this.sampleMode) {
                        return;
                    }
                    const text = String(reader.result);
                    // An edit, so undo works and onDidChangeModelContent
                    // runs for the shown sample.
                    s.model.pushEditOperations([], [{ range: s.model.getFullModelRange(), text }], () => null);
                    if (name !== this.active || s !== InputTabs.shownOf(e)) {
                        this.changed();
                    }
                    this.notify(`Loaded ${file.name} into ${Samples.sampleLabel(name, s.name, e.samples.length)}`, 'success');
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
            if (m && m.samples.some(s => s.model.getValue() !== '')) {
                const what = m.samples.length > 1 ? `its ${m.samples.length} samples` : 'its text';
                if (!this.confirm(`Delete input "${name}" and ${what}?`)) {
                    return;
                }
            }
            const names = this.names();
            const i = names.indexOf(name);
            const active = this.active === name ? names[i + 1 < names.length ? i + 1 : i - 1] : this.active;
            delete this.counts[name];
            delete this.sampleCounts[name];
            this.rebuild(deleteInput(this.sampleSets(), name), active);
            this.changed();
        }

        // ---- Sample actions (scratch pad) ---------------------------------

        /** applySet replaces a scratch input's samples with set, keeping the models of the samples that stay. */
        applySet(name, set, opts = {}) {
            const e = this.models.get(name);
            const c = Samples.cleanSet(set);
            const prevShown = InputTabs.shownOf(e);
            const byModel = new Map(e.samples.map(s => [s.name, s]));
            const keep = new Set();
            const samples = c.samples.map((s, i) => {
                const from = opts.renamed && opts.renamed[1] === s.name ? opts.renamed[0] : s.name;
                const old = byModel.get(from);
                if (old && !keep.has(from) && !(opts.fresh && opts.fresh.includes(i))) {
                    keep.add(from);
                    return { name: s.name, model: old.model, view: old.view };
                }
                return { name: s.name, model: monaco.editor.createModel(s.text, 'plaintext'), view: null };
            });
            e.samples = samples;
            e.active = c.active;
            const shown = InputTabs.shownOf(e);
            const switching = name === this.active && shown.model !== prevShown.model;
            if (switching) {
                this.beforeSwitch();
                prevShown.view = this.editor.saveViewState();
                this.editor.setModel(shown.model);
                if (shown.view) {
                    this.editor.restoreViewState(shown.view);
                }
            }
            for (const [n, s] of byModel) {
                if (!keep.has(n)) {
                    s.model.dispose();
                }
            }
            if (opts.renamed && this.sampleCounts[name]) {
                const n = this.sampleCounts[name][opts.renamed[0]];
                delete this.sampleCounts[name][opts.renamed[0]];
                if (n) {
                    this.sampleCounts[name][opts.renamed[1]] = n;
                }
            }
            this.changed();
            if (switching) {
                this.onSampleSwitch(name, shown.name);
            }
        }

        setOf(name) {
            return this.sampleSets()[name];
        }

        /** addSample adds an empty sample to a scratch input (the shown one by default) and shows it. */
        addSample(name) {
            const input = name === undefined ? this.active : name;
            if (this.sampleMode || !this.models.has(input)) {
                return;
            }
            if (input !== this.active) {
                this.select(input);
            }
            const r = Samples.addSample(this.setOf(input), '');
            this.applySet(input, r.set, { fresh: [r.set.samples.length - 1] });
            return r.name;
        }

        renameSample(sample, name) {
            const input = name === undefined ? this.active : name;
            const set = this.setOf(input);
            const i = set ? Samples.indexOfSample(set, sample) : -1;
            if (i < 0) {
                return;
            }
            const to = this.prompt(`Rename sample "${sample}" of ${input} to:`, sample);
            if (to === null || to === undefined || to === sample) {
                return;
            }
            let next;
            try {
                next = Samples.renameSample(set, i, to);
            } catch (err) {
                this.notify(err.message, 'error');
                return;
            }
            this.applySet(input, next, { renamed: [sample, to] });
        }

        removeSample(sample, name) {
            const input = name === undefined ? this.active : name;
            const set = this.setOf(input);
            const i = set ? Samples.indexOfSample(set, sample) : -1;
            if (i < 0) {
                return;
            }
            if (set.samples.length <= 1) {
                this.notify('The last sample of an input can\'t be deleted', 'warning');
                return;
            }
            if (set.samples[i].text !== '' && !this.confirm(`Delete sample "${sample}" of ${input} and its text?`)) {
                return;
            }
            if (this.sampleCounts[input]) {
                delete this.sampleCounts[input][sample];
            }
            this.applySet(input, Samples.removeSample(set, i));
        }

        /** moveSampleBy moves a sample left (-1) or right (+1) in its input's order. */
        moveSampleBy(sample, delta, name) {
            const input = name === undefined ? this.active : name;
            const set = this.setOf(input);
            const i = set ? Samples.indexOfSample(set, sample) : -1;
            if (i < 0) {
                return;
            }
            this.applySet(input, Samples.moveSample(set, i, i + delta));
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
                // A single-command parser is one input: its command.
                tabs.push(this.tab(DEFAULT_INPUT, this.libraryInput || 'Samples', true, false, { inert: true }));
            } else {
                for (const [name, e] of this.models) {
                    tabs.push(this.tab(name, name, name === this.active, true, { samples: e.samples.length }));
                }
            }
            if (!this.sampleMode || (this.isCaptureMode() && typeof this.onAddSample === 'function')) {
                const plus = document.createElement('button');
                plus.type = 'button';
                plus.className = 'input-tab-add';
                plus.textContent = '+';
                plus.title = this.isCaptureMode() ? 'Add sample set' : 'New input';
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
            this.renderSamples();
        }

        /**
         * renderSamples draws the sample strip: the shown scratch input's
         * samples when it has more than one, or a single-command parser's
         * samples. Hidden otherwise.
         */
        renderSamples() {
            const c = this.sampleContainer;
            if (!c) {
                return;
            }
            const kids = [];
            let label = '';
            if (this.isCaptureMode()) {
                // A multi-input parser's sample sets are in the set picker.
            } else if (this.sampleMode) {
                label = 'Samples';
                for (const s of this.samples) {
                    kids.push(this.sampleTab(s.name, `${s.mark ? s.mark + ' ' : ''}${s.name}`, s.name === this.selectedSample, false, null));
                }
                if (typeof this.onAddSample === 'function') {
                    kids.push(this.samplePlus('Add sample', () => this.add()));
                }
            } else {
                const e = this.models.get(this.active);
                if (e && e.samples.length > 1) {
                    label = `Samples of ${this.active}`;
                    const counts = this.sampleCounts[this.active] || {};
                    e.samples.forEach((s, i) => {
                        kids.push(this.sampleTab(s.name, s.name, i === e.active, true, counts[s.name]));
                    });
                    kids.push(this.samplePlus(`Add a sample to ${this.active}`, () => this.addSample()));
                }
            }
            if (kids.length === 0 && !this.sampleMode) {
                c.replaceChildren();
                c.hidden = true;
                return;
            }
            const head = document.createElement('span');
            head.className = 'input-samples-label';
            head.textContent = label;
            c.replaceChildren(head, ...kids);
            c.hidden = kids.length === 0 && this.isCaptureMode();
            if (typeof c.setAttribute === 'function') {
                c.setAttribute('aria-label', label || 'Samples');
            }
            const sel = typeof c.querySelector === 'function' ? c.querySelector('.input-tab.active') : null;
            if (sel && typeof sel.scrollIntoView === 'function') {
                sel.scrollIntoView({ block: 'nearest', inline: 'nearest' });
            }
        }

        samplePlus(title, fn) {
            const plus = document.createElement('button');
            plus.type = 'button';
            plus.className = 'input-tab-add';
            plus.textContent = '+';
            plus.title = title;
            plus.setAttribute('aria-label', title);
            plus.addEventListener('click', fn);
            return plus;
        }

        /** sampleTab is one tab of the sample strip. */
        sampleTab(name, label, active, withMenu, count) {
            const wrap = document.createElement('div');
            wrap.className = 'input-tab sample-tab' + (active ? ' active' : '');
            wrap.dataset.sample = name;
            const b = document.createElement('button');
            b.type = 'button';
            b.className = 'input-tab-label';
            b.setAttribute('role', 'tab');
            b.setAttribute('aria-selected', active ? 'true' : 'false');
            b.title = this.sampleMode ? `Sample ${name}` : `Sample ${name} of input ${this.active}`;
            const text = document.createElement('span');
            text.textContent = label;
            b.append(text);
            if (count > 0) {
                const n = document.createElement('span');
                n.className = 'tab-count';
                n.textContent = String(count);
                // Another sample's lines are its own parse's notes (#585).
                n.title = Problems.unmatchedTitle(count, 0);
                b.append(n);
            }
            b.addEventListener('click', () => (this.sampleMode ? this.select(name) : this.selectSample(name)));
            wrap.append(b);
            if (withMenu) {
                const menu = document.createElement('button');
                menu.type = 'button';
                menu.className = 'tab-menu';
                menu.textContent = '⋯';
                menu.title = `Actions for sample ${name}`;
                menu.setAttribute('aria-label', `Sample actions for ${name}`);
                menu.setAttribute('aria-haspopup', 'menu');
                menu.addEventListener('click', (e) => {
                    e.stopPropagation();
                    this.openSampleMenu(name, menu);
                });
                wrap.append(menu);
            }
            return wrap;
        }

        tab(name, label, active, withMenu, extra = {}) {
            const wrap = document.createElement('div');
            wrap.className = 'input-tab' + (active ? ' active' : '') + (extra.inert ? ' inert' : '');
            wrap.dataset.name = name;
            const b = document.createElement('button');
            b.type = 'button';
            b.className = 'input-tab-label';
            b.setAttribute('role', 'tab');
            b.setAttribute('aria-selected', active ? 'true' : 'false');
            const samples = extra.samples || 0;
            b.title = this.isCaptureMode() ? `Capture of input ${name} in sample set ${this.selectedSample}`
                : this.sampleMode ? `The parser's input: ${label}. Its samples are below`
                    : `Input ${name}${samples > 1 ? `: ${samples} samples` : ''}`;
            const text = document.createElement('span');
            text.textContent = label;
            b.append(text);
            if (samples > 1) {
                const k = document.createElement('span');
                k.className = 'tab-samples';
                k.textContent = `×${samples}`;
                k.title = `${samples} samples`;
                b.append(k);
            }
            const n = this.counts[name];
            if (n > 0) {
                const count = document.createElement('span');
                count.className = 'tab-count';
                count.textContent = String(n);
                count.title = Problems.unmatchedTitle(n, (this.countsInProblems || {})[name] || 0);
                b.append(count);
            }
            if (!extra.inert) {
                b.addEventListener('click', () => this.select(name));
            }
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

        /** menuItems are an input's ⋯ menu: [text, fn, disabled, title]. */
        menuItems(name) {
            const last = this.models.size <= 1;
            return [
                ['Rename…', () => this.rename(name)],
                ['Duplicate', () => this.duplicate(name)],
                ['Add sample', () => this.addSample(name), false, 'Another capture of this input\'s command, parsed on its own'],
                ['Load from file…', () => this.loadFromFile(name)],
                ['Delete', () => this.remove(name), last, last ? 'The last input can\'t be deleted' : ''],
            ];
        }

        /** sampleMenuItems are a sample's ⋯ menu, in the shown input. */
        sampleMenuItems(sample) {
            const set = this.setOf(this.active);
            const i = Samples.indexOfSample(set, sample);
            const n = set.samples.length;
            return [
                ['Rename…', () => this.renameSample(sample)],
                ['Move left', () => this.moveSampleBy(sample, -1), i <= 0],
                ['Move right', () => this.moveSampleBy(sample, 1), i >= n - 1],
                ['Load from file…', () => this.loadFromFile(this.active, sample)],
                ['Delete', () => this.removeSample(sample), n <= 1, n <= 1 ? 'The last sample can\'t be deleted' : ''],
            ];
        }

        openMenu(name, anchor) {
            this.openMenuOf(`input:${name}`, this.menuItems(name), anchor);
        }

        openSampleMenu(sample, anchor) {
            this.openMenuOf(`sample:${this.active}/${sample}`, this.sampleMenuItems(sample), anchor);
        }

        openMenuOf(key, items, anchor) {
            const wasOpen = this.menu && this.menu.dataset.name === key;
            this.closeMenu();
            if (wasOpen) {
                return;
            }
            const m = document.createElement('div');
            m.className = 'input-tab-menu';
            m.setAttribute('role', 'menu');
            m.dataset.name = key;
            for (const [text, fn, disabled, title] of items) {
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
            }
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

    /** sameSets: two {input: set} maps with the same inputs, samples, texts and shown samples, in order. */
    function sameSets(a, b) {
        const ka = Object.keys(a);
        const kb = Object.keys(b);
        return ka.length === kb.length && ka.every((k, i) => k === kb[i] && a[k].active === b[k].active
            && a[k].samples.length === b[k].samples.length
            && a[k].samples.every((s, j) => s.name === b[k].samples[j].name && s.text === b[k].samples[j].text));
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
