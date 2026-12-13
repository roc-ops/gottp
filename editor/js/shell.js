/**
 * The editor's shell around the panes: the slim top bar (File menu,
 * breadcrumb, command palette), the rail with one side panel at a time, and
 * the Output pane's tabs.
 *
 * The pure helpers at the top are tested by editor/test/shell.test.js. The
 * DOM classes below them are checked in a browser (the PR checklist).
 *
 * Loaded as a plain script in the editor (window.EditorShell) and as a
 * CommonJS module by the tests.
 */
(function (root) {
    'use strict';

    const FLOAT_BREAKPOINT_PX = 1200;
    const PANEL_MIN_PX = 220;
    const PANEL_MAX_PX = 560;
    const PANEL_DEFAULT_PX = 300;

    /** At FLOAT_BREAKPOINT_PX and below the panel floats over the panes; wider, it pushes them over. */
    function panelMode(viewportWidth) {
        return viewportWidth <= FLOAT_BREAKPOINT_PX ? 'float' : 'push';
    }

    /**
     * The panel width to use: within [PANEL_MIN_PX, min(PANEL_MAX_PX, 45% of
     * the viewport)], and PANEL_MIN_PX when that upper bound is smaller.
     */
    function clampPanelWidth(w, viewportWidth) {
        const want = typeof w === 'number' && Number.isFinite(w) ? w : PANEL_DEFAULT_PX;
        const max = Math.min(PANEL_MAX_PX, Math.floor(viewportWidth * 0.45));
        if (!(max >= PANEL_MIN_PX)) {
            return PANEL_MIN_PX;
        }
        return Math.round(Math.min(Math.max(want, PANEL_MIN_PX), max));
    }

    /**
     * The breadcrumb's segments: "Scratch pad" with no library, otherwise
     * library › platform version › command › sample, without empty parts.
     */
    function breadcrumbOf(info) {
        if (!info) {
            return ['Scratch pad'];
        }
        const text = v => (v === null || v === undefined ? '' : String(v).trim());
        const pv = [text(info.platform), text(info.version)].filter(Boolean).join(' ');
        return [text(info.library) || '(unnamed library)', pv, text(info.command), text(info.sample)].filter(Boolean);
    }

    /**
     * The version of the stored editor options (gottp-editor-options).
     * 2: sourceMapsEnabled is a choice the person made. 3: so is
     * sourceMapColors.groupHighlight (before it, every save wrote the old
     * default, orange at 15%; see HighlightColors.mergeSourceMapColors).
     * 4 (#573): theme, and the custom highlight colours per theme
     * (sourceMapColorsByTheme, {dark, light}); an older sourceMapColors
     * becomes the dark theme's (HighlightColors.customColorsFromSaved).
     * explainTemplates (#562, "Explain generated templates") came with no
     * new version: no save before it holds the key, so it is read
     * whenever it is a boolean, and is on otherwise. webmcp (#609, Browser
     * agents) came the same way, and is off unless saved true.
     */
    const OPTIONS_VERSION = 4;

    /** The colours a saved set (of one theme) holds that the editor can use. */
    function wellFormedColors(saved) {
        const colors = {};
        for (const [k, v] of Object.entries(saved)) {
            if (v && typeof v === 'object' && typeof v.color === 'string' && /^#[0-9a-f]{6}$/i.test(v.color)
                && typeof v.opacity === 'number' && Number.isFinite(v.opacity)) {
                colors[k] = { color: v.color, opacity: v.opacity };
            }
        }
        return colors;
    }

    const isObject = v => !!v && typeof v === 'object' && !Array.isArray(v);

    /**
     * The editor options stored in gottp-editor-options. Source maps are
     * on unless the stored options (version 2 or later) say otherwise:
     * before version 2, every state save wrote false, so an older value
     * isn't a choice the person made. sourceMapColors (before version 4)
     * and sourceMapColorsByTheme's dark and light are passed through with
     * their well-formed colours. theme is "system" (the default), "light"
     * or "dark". explainTemplates (the Generate heuristic's <doc> notes,
     * #562) is on unless saved off. webmcp (the WebMCP tools for browser
     * agents, #609) is off unless saved on: the agent can read the inputs.
     * version is the stored version (0 when there is none). dismissedInputHints is the same-command hints (#567)
     * this viewer dismissed, keyed by their inputs' names (input-hints.js
     * groupKey). Bad JSON gives the defaults.
     * @param {string|null} raw
     * @returns {{sourceMapsEnabled: boolean, version: number, theme: string, explainTemplates: boolean, webmcp: boolean, dismissedInputHints: string[], sourceMapColors?: object, sourceMapColorsByTheme?: object}}
     */
    function readEditorOptions(raw) {
        const out = { sourceMapsEnabled: true, version: 0, theme: 'system', explainTemplates: true, webmcp: false, dismissedInputHints: [] };
        let o = null;
        try {
            o = raw ? JSON.parse(raw) : null;
        } catch (e) {
            o = null;
        }
        if (!o || typeof o !== 'object' || Array.isArray(o)) {
            return out;
        }
        if (typeof o.v === 'number' && Number.isInteger(o.v) && o.v > 0) {
            out.version = o.v;
        }
        if (out.version >= 2 && typeof o.sourceMapsEnabled === 'boolean') {
            out.sourceMapsEnabled = o.sourceMapsEnabled;
        }
        if (o.theme === 'light' || o.theme === 'dark' || o.theme === 'system') {
            out.theme = o.theme;
        }
        if (typeof o.explainTemplates === 'boolean') {
            out.explainTemplates = o.explainTemplates;
        }
        // Browser agents (#609): only a saved true turns them on.
        out.webmcp = o.webmcp === true;
        // The same-command hints dismissed (#567): input-hints.js groupKey strings.
        if (Array.isArray(o.dismissedInputHints)) {
            out.dismissedInputHints = o.dismissedInputHints.filter(k => typeof k === 'string');
        }
        // Only well-formed colours: the editor reads .color and .opacity.
        if (isObject(o.sourceMapColors)) {
            const colors = wellFormedColors(o.sourceMapColors);
            if (Object.keys(colors).length > 0) {
                out.sourceMapColors = colors;
            }
        }
        if (isObject(o.sourceMapColorsByTheme)) {
            const byTheme = {};
            for (const t of ['dark', 'light']) {
                if (isObject(o.sourceMapColorsByTheme[t])) {
                    byTheme[t] = wellFormedColors(o.sourceMapColorsByTheme[t]);
                }
            }
            if (Object.keys(byTheme).length > 0) {
                out.sourceMapColorsByTheme = byTheme;
            }
        }
        return out;
    }

    /**
     * The commands whose title holds every whitespace-separated word of the
     * query (case-insensitive). Titles that start with the whole query come
     * first, then the rest, each group in registry order. An empty query
     * gives every command.
     */
    function filterCommands(commands, query) {
        const q = String(query || '').trim().toLowerCase();
        if (!q) {
            return commands.slice();
        }
        const words = q.split(/\s+/);
        const prefix = [];
        const rest = [];
        for (const c of commands) {
            const t = String(c.title).toLowerCase();
            if (!words.every(w => t.includes(w))) {
                continue;
            }
            (t.startsWith(q) ? prefix : rest).push(c);
        }
        return prefix.concat(rest);
    }


    // ---- DOM ----------------------------------------------------------

    function isMac() {
        return typeof navigator !== 'undefined' && /mac/i.test(navigator.platform || '');
    }

    /**
     * The command palette: a filtered list of the shell's commands. Rows are
     * built with textContent only.
     */
    class CommandPalette {
        constructor(shell) {
            this.shell = shell;
            this.root = document.getElementById('command-palette');
            this.input = document.getElementById('palette-input');
            this.list = document.getElementById('palette-list');
            this.items = [];
            this.selected = 0;
            this.returnFocus = null;
            this.input.addEventListener('input', () => this.render());
            this.input.addEventListener('keydown', e => this.onKey(e));
            // A click on the backdrop (outside the box) closes.
            this.root.addEventListener('pointerdown', e => {
                if (e.target === this.root) {
                    this.close();
                }
            });
        }

        isOpen() {
            return !this.root.hidden;
        }

        open() {
            if (!this.isOpen()) {
                this.returnFocus = document.activeElement;
            }
            this.root.hidden = false;
            this.input.value = '';
            this.render();
            this.input.focus();
        }

        close(restoreFocus = true) {
            if (!this.isOpen()) {
                return;
            }
            this.root.hidden = true;
            // Never leave focus in the hidden input: its key handler would
            // keep taking Esc and Enter.
            if (this.root.contains(document.activeElement)) {
                document.activeElement.blur();
            }
            const back = this.returnFocus;
            this.returnFocus = null;
            if (restoreFocus && back && typeof back.focus === 'function' && document.contains(back)) {
                back.focus();
            }
        }

        render() {
            const available = this.shell.commands().filter(c => !c.when || c.when());
            this.items = filterCommands(available, this.input.value);
            this.selected = 0;
            this.list.replaceChildren();
            if (this.items.length === 0) {
                const li = document.createElement('li');
                li.className = 'palette-empty';
                li.textContent = 'No matching command';
                this.list.append(li);
                return;
            }
            this.items.forEach((c, i) => {
                const li = document.createElement('li');
                li.className = 'palette-item';
                li.id = `palette-item-${i}`;
                li.setAttribute('role', 'option');
                li.textContent = c.title;
                li.addEventListener('pointerdown', e => e.preventDefault()); // keep focus in the input
                li.addEventListener('click', () => this.run(i));
                li.addEventListener('pointermove', () => this.select(i));
                this.list.append(li);
            });
            this.select(0);
        }

        select(i) {
            if (!this.items.length) {
                return;
            }
            this.selected = (i + this.items.length) % this.items.length;
            this.list.querySelectorAll('.palette-item').forEach((li, k) => {
                const on = k === this.selected;
                li.classList.toggle('selected', on);
                li.setAttribute('aria-selected', on ? 'true' : 'false');
                if (on) {
                    li.scrollIntoView({ block: 'nearest' });
                }
            });
            this.input.setAttribute('aria-activedescendant', `palette-item-${this.selected}`);
        }

        run(i) {
            const c = this.items[i];
            // The command may open a dialog or focus a panel: don't take
            // the focus back to where the palette was opened from.
            this.close(false);
            if (c) {
                try {
                    c.run();
                } catch (err) {
                    console.error(`Command ${c.id} failed:`, err);
                }
            }
        }

        onKey(e) {
            if (e.key === 'ArrowDown') {
                e.preventDefault();
                this.select(this.selected + 1);
            } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                this.select(this.selected - 1);
            } else if (e.key === 'Enter') {
                // Ctrl/Cmd+Enter too: it runs the command, not Process as well.
                e.preventDefault();
                e.stopPropagation();
                this.run(this.selected);
            } else if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                this.close();
            }
        }
    }

    /**
     * The Output pane's tabs: Result (the output editor), Problems and
     * Notes, and in library mode Approved and Diff. Library mode shows and hides the Approved and
     * Diff tabs through #library-approved-pane's hidden attribute; when they
     * go, Result is selected again.
     */
    class OutputTabs {
        /** onSelect, when given, runs with the tab after each select. */
        constructor(onSelect) {
            this.onSelect = typeof onSelect === 'function' ? onSelect : null;
            this.libraryTabs = document.getElementById('library-approved-pane');
            this.actions = document.querySelector('.output-library-actions');
            this.tabs = Array.from(document.querySelectorAll('.output-tab[data-tab]'));
            this.bodies = {
                result: document.getElementById('output-display'),
                approved: document.getElementById('output-approved'),
                diff: document.getElementById('output-diff'),
                problems: document.getElementById('output-problems'),
                notes: document.getElementById('output-notes'),
            };
            this.tab = 'result';
            for (const t of this.tabs) {
                t.addEventListener('click', () => this.select(t.dataset.tab));
            }
            this.observer = new MutationObserver(() => {
                if (this.libraryTabs.hidden && (this.tab === 'approved' || this.tab === 'diff')) {
                    this.select('result');
                } else {
                    this.select(this.tab);
                }
            });
            this.observer.observe(this.libraryTabs, { attributes: true, attributeFilter: ['hidden'] });
            this.select('result');
        }

        current() {
            return this.tab;
        }

        available(tab) {
            if (tab === 'result' || tab === 'problems' || tab === 'notes') {
                return true;
            }
            return (tab === 'approved' || tab === 'diff') && !this.libraryTabs.hidden;
        }

        select(tab) {
            const next = this.available(tab) ? tab : 'result';
            this.tab = next;
            for (const t of this.tabs) {
                const on = t.dataset.tab === next;
                t.setAttribute('aria-selected', on ? 'true' : 'false');
                t.classList.toggle('active', on);
                t.tabIndex = on ? 0 : -1;
            }
            for (const [id, body] of Object.entries(this.bodies)) {
                if (body) {
                    body.hidden = id !== next;
                }
            }
            // The approve buttons belong to the approved output and its compare.
            if (this.actions) {
                this.actions.hidden = !(next === 'approved' || next === 'diff');
            }
            if (next === 'result' && typeof outputEditor !== 'undefined' && outputEditor) {
                outputEditor.layout();
            }
            if (this.onSelect) {
                this.onSelect(next);
            }
        }
    }

    /**
     * The shell: top bar (File menu, breadcrumb, palette button), the rail
     * and its side panel, and the command registry the palette searches.
     */
    class Shell {
        constructor(app) {
            this.app = app;
            this.palette = new CommandPalette(this);
            this.breadcrumb = document.getElementById('breadcrumb');
            this.libraryWasOpen = false;
            this.extraCommands = [];
            document.getElementById('palette-button').addEventListener('click', () => this.openPalette());
            this.fillExampleSubmenu();
            this.updateBreadcrumb();
            this.setupPanels();
        }

        // ---- Rail and side panel ----------------------------------------

        /** The stored layout (shared with the pane layout, saved with it). */
        get state() {
            return this.app.layout.layout;
        }

        setupPanels() {
            this.workbench = document.getElementById('workbench');
            this.sidePanel = document.getElementById('side-panel');
            this.divider = document.getElementById('panel-divider');
            this.paneArea = document.getElementById('pane-area');
            this.railButtons = Array.from(document.querySelectorAll('.rail-button[data-panel]'));
            for (const btn of this.railButtons) {
                btn.addEventListener('click', () => this.togglePanel(btn.dataset.panel));
            }
            // Floating, the panel covers the panes: working in them closes it.
            this.paneArea.addEventListener('pointerdown', () => {
                if (this.mode === 'float' && this.openId()) {
                    this.openPanel(null);
                }
            }, true);
            window.addEventListener('resize', () => this.applyMode());
            this.bindPanelDivider();
            this.applyMode();
        }

        /** The open panel's id, or null. */
        openId() {
            return this.sidePanel.hidden ? null : this.state.panel;
        }

        /** Reopens the panel that was open last time. */
        restorePanel() {
            const id = this.state.panel;
            this.openPanel(id && this.panelSection(id) ? id : null, { save: false });
        }

        panelSection(id) {
            const sec = document.getElementById(`panel-${id}`);
            const btn = this.railButtons.find(b => b.dataset.panel === id);
            // A hidden rail button has no panel to open.
            return sec && btn && !btn.hidden ? sec : null;
        }

        /** Opens panel id (closing any other), or closes the panel with null. */
        openPanel(id, opts = {}) {
            const sec = id ? this.panelSection(id) : null;
            const open = sec ? id : null;
            for (const s of this.sidePanel.querySelectorAll(':scope > .panel')) {
                s.hidden = s !== sec;
            }
            for (const b of this.railButtons) {
                b.setAttribute('aria-pressed', b.dataset.panel === open ? 'true' : 'false');
                b.classList.toggle('active', b.dataset.panel === open);
            }
            this.sidePanel.hidden = !open;
            this.state.panel = open;
            this.applyWidth();
            if (opts.save !== false) {
                this.app.layout.save();
            }
            if (open && typeof this.app.onPanelOpen === 'function') {
                this.app.onPanelOpen(open);
            }
        }

        togglePanel(id) {
            this.openPanel(this.openId() === id ? null : id);
        }

        /** Opens a <details> section inside a panel and scrolls it into view. */
        openSection(panelId, sectionId) {
            if (this.openId() !== panelId) {
                this.openPanel(panelId);
            }
            const d = document.getElementById(sectionId);
            if (d) {
                d.open = true;
                d.scrollIntoView({ block: 'nearest' });
            }
        }

        setRailBadge(id, count) {
            const btn = this.railButtons.find(b => b.dataset.panel === id);
            const badge = btn && btn.querySelector('.rail-badge');
            if (!badge) {
                return;
            }
            const n = Number(count) || 0;
            badge.textContent = n > 99 ? '99+' : String(n);
            badge.hidden = n <= 0;
            btn.title = btn.title.replace(/ \(\d+ problems?\)$/, '') + (n > 0 ? ` (${n} problem${n > 1 ? 's' : ''})` : '');
        }

        applyMode() {
            this.mode = panelMode(window.innerWidth);
            this.workbench.dataset.panelMode = this.mode;
            this.applyWidth();
        }

        applyWidth() {
            const w = clampPanelWidth(this.state.panelWidth, window.innerWidth);
            this.workbench.style.setProperty('--panel-width', `${w}px`);
            return w;
        }

        bindPanelDivider() {
            const d = this.divider;
            let drag = null;
            d.addEventListener('pointerdown', e => {
                if (e.button !== 0) {
                    return;
                }
                e.preventDefault();
                d.setPointerCapture(e.pointerId);
                d.classList.add('dragging');
                document.body.classList.add('resizing');
                drag = { startX: e.clientX, startW: this.sidePanel.getBoundingClientRect().width };
            });
            d.addEventListener('pointermove', e => {
                if (drag) {
                    this.state.panelWidth = clampPanelWidth(drag.startW + e.clientX - drag.startX, window.innerWidth);
                    this.applyWidth();
                }
            });
            const end = () => {
                if (!drag) {
                    return;
                }
                drag = null;
                d.classList.remove('dragging');
                document.body.classList.remove('resizing');
                this.app.layout.save();
            };
            d.addEventListener('pointerup', end);
            d.addEventListener('pointercancel', end);
            d.addEventListener('lostpointercapture', end);
            d.addEventListener('keydown', e => {
                if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') {
                    return;
                }
                e.preventDefault();
                const now = this.sidePanel.getBoundingClientRect().width;
                this.state.panelWidth = clampPanelWidth(now + (e.key === 'ArrowLeft' ? -16 : 16), window.innerWidth);
                this.applyWidth();
                this.app.layout.save();
            });
            d.addEventListener('dblclick', () => {
                this.state.panelWidth = PANEL_DEFAULT_PX;
                this.applyWidth();
                this.app.layout.save();
            });
        }

        /** Every command, in registry order: {id, title, run(), when?()}. */
        commands() {
            const app = this.app;
            const $ = id => document.getElementById(id);
            const scratchInputs = () => !!app.inputTabs && !app.inputTabs.isSampleMode();
            const setFormat = f => () => {
                const sel = $('output-format');
                sel.value = f;
                sel.dispatchEvent(new Event('change'));
            };
            const list = [
                { id: 'file.saveWorkspace', title: 'Save workspace…', run: () => app.saveWorkspace() },
                { id: 'file.loadWorkspace', title: 'Load workspace…', run: () => app.loadWorkspace() },
                { id: 'file.manageWorkspaces', title: 'Manage workspaces…', run: () => app.showWorkspaceManageModal() },
                { id: 'file.loadExample', title: 'Load example…', run: () => app.showExampleModal() },
                { id: 'file.import', title: 'Import…', run: () => app.importConfig() },
                { id: 'file.export', title: 'Export…', run: () => app.exportConfig() },
                { id: 'file.exportTTP', title: 'Export Python TTP template…', run: () => app.exportTTP() },
                { id: 'file.clearAll', title: 'Clear all', run: () => app.clearAll() },
                { id: 'run.process', title: 'Process', run: () => app.process() },
                { id: 'run.toggleAuto', title: 'Toggle auto-process', run: () => $('auto-process').click() },
                { id: 'output.json', title: 'Output as JSON', run: setFormat('json') },
                { id: 'output.yaml', title: 'Output as YAML', run: setFormat('yaml') },
                { id: 'output.table', title: 'Output as Table', run: setFormat('table') },
                { id: 'output.csv', title: 'Output as CSV', run: setFormat('csv') },
                { id: 'output.download', title: 'Download output', run: () => app.download() },
                { id: 'output.problems', title: 'Show problems', run: () => app.showProblems('problems') },
                { id: 'output.notes', title: 'Show notes', run: () => app.showProblems('notes') },
                { id: 'layout.reset', title: 'Reset layout', run: () => this.resetLayout() },
                { id: 'pane.toggle.input', title: 'Toggle Input pane', run: () => app.layout.toggle('input') },
                { id: 'pane.toggle.template', title: 'Toggle Template pane', run: () => app.layout.toggle('template') },
                { id: 'pane.toggle.output', title: 'Toggle Output pane', run: () => app.layout.toggle('output') },
                // Input tabs: the scratch pad's, not library mode's samples.
                { id: 'inputs.new', title: 'New input', run: () => app.inputTabs.add(), when: scratchInputs },
                { id: 'inputs.rename', title: 'Rename input…', run: () => app.inputTabs.rename(app.inputTabs.activeName()), when: scratchInputs },
                { id: 'inputs.duplicate', title: 'Duplicate input', run: () => app.inputTabs.duplicate(app.inputTabs.activeName()), when: scratchInputs },
                { id: 'inputs.load', title: 'Load input from file…', run: () => app.inputTabs.loadFromFile(app.inputTabs.activeName()), when: scratchInputs },
                { id: 'inputs.delete', title: 'Delete input', run: () => app.inputTabs.remove(app.inputTabs.activeName()), when: () => scratchInputs() && app.inputTabs.names().length > 1 },
                // An input's samples (#585): captures of its command.
                { id: 'samples.add', title: 'Add sample to input', run: () => app.inputTabs.addSample(), when: scratchInputs },
                { id: 'samples.rename', title: 'Rename sample…', run: () => app.inputTabs.renameSample(app.inputTabs.activeSample()), when: () => scratchInputs() && app.inputTabs.sampleCount(app.inputTabs.activeName()) > 1 },
                { id: 'samples.delete', title: 'Delete sample', run: () => app.inputTabs.removeSample(app.inputTabs.activeSample()), when: () => scratchInputs() && app.inputTabs.sampleCount(app.inputTabs.activeName()) > 1 },
                { id: 'samples.undoMove', title: 'Undo move into samples', run: () => app.undoSampleMove(), when: () => scratchInputs() && !!app.sampleMove },
                { id: 'panel.library', title: 'Show Library panel', run: () => this.openPanel('library') },
                { id: 'panel.generate', title: 'Show Generate panel', run: () => this.openPanel('generate'), when: () => !!app.generate },
                { id: 'panel.context', title: 'Show Context panel', run: () => this.openPanel('context') },
                { id: 'panel.settings', title: 'Show Settings panel', run: () => app.showOptionsModal() },
                { id: 'panel.close', title: 'Close side panel', run: () => this.openPanel(null), when: () => !!this.openId() },
                { id: 'context.variables', title: 'Variables', run: () => app.showVariablesModal() },
                { id: 'context.lookups', title: 'Lookup tables', run: () => app.showLookupsModal() },
                { id: 'context.yang', title: 'YANG modules', run: () => app.showYANGModulesModal() },
            ];
            return list.concat(this.libraryCommands(), this.generateCommands(), this.extraCommands);
        }

        /**
         * Opens the palette, except over an open dialog: a dialog (a library
         * step above all) must finish or be closed before another command.
         */
        openPalette() {
            if (document.querySelector('.modal.active')) {
                return;
            }
            this.closeMenus();
            this.palette.open();
        }

        closePalette() {
            this.palette.close();
        }

        closeMenus() {
            document.querySelectorAll('.menu-item > .dropdown-menu').forEach(menu => {
                menu.style.display = 'none';
            });
        }

        /** Back to the default pane sizes and panel width; the open panel stays open. */
        resetLayout() {
            const open = this.openId();
            this.app.layout.reset();
            this.state.panel = open;
            this.applyWidth();
            this.app.layout.save();
        }

        fillExampleSubmenu() {
            const sub = document.getElementById('example-submenu');
            if (!sub || typeof getAllExamples !== 'function') {
                return;
            }
            sub.replaceChildren();
            const examples = getAllExamples();
            for (const key of Object.keys(examples)) {
                const a = document.createElement('a');
                a.href = '#';
                a.textContent = examples[key].name;
                a.title = examples[key].description || '';
                a.addEventListener('click', e => {
                    e.preventDefault();
                    this.closeMenus();
                    this.app.loadExample(key);
                });
                sub.append(a);
            }
        }

        updateBreadcrumb() {
            const lib = this.app.library;
            const info = lib && lib.isOpen() ? lib.breadcrumbInfo() : null;
            const parts = breadcrumbOf(info);
            this.breadcrumb.replaceChildren();
            parts.forEach((text, i) => {
                if (i > 0) {
                    const sep = document.createElement('span');
                    sep.className = 'breadcrumb-sep';
                    sep.setAttribute('aria-hidden', 'true');
                    sep.textContent = '›';
                    this.breadcrumb.append(sep);
                }
                const span = document.createElement('span');
                span.className = 'breadcrumb-part';
                span.textContent = text;
                this.breadcrumb.append(span);
            });
            this.breadcrumb.title = parts.join(' › ');
        }

        /**
         * Library mode calls this when what is open changes. A library that
         * has just opened shows the Library panel, unless another is open.
         */
        libraryChanged() {
            this.updateBreadcrumb();
            if (this.app.generate) {
                this.app.generate.contextChanged();
            }
            const open = !!(this.app.library && this.app.library.isOpen());
            if (open && !this.libraryWasOpen && !this.openId()) {
                this.openPanel('library');
            }
            if (!open) {
                this.setRailBadge('library', 0);
            }
            this.libraryWasOpen = open;
        }

        /**
         * Palette commands for the Generate panel's actions, while each can
         * run (the panel's own buttons decide: a disabled one is left out).
         */
        generateCommands() {
            const g = this.app.generate;
            if (!g || !g.ui) {
                return [];
            }
            const action = (id, title, btn, run) => ({
                id: `generate.${id}`,
                title: `Generate: ${title}`,
                when: () => !btn.hidden && !btn.disabled,
                run: () => {
                    this.openPanel('generate');
                    run();
                },
            });
            return [
                action('run', 'Generate a template', g.ui.generate, () => g.generate()),
                action('downloadModel', 'Download the model', g.ui.modelButton, () => g.downloadModel()),
                action('connectServer', 'Connect to the model server', g.ui.serverConnect, () => g.connectServer()),
                action('refine', 'Refine with feedback', g.ui.refine, () => g.ui.note.focus()),
                action('inferSchema', 'Infer and bind a schema', g.ui.infer, () => g.inferSchema()),
                action('unbindSchema', 'Unbind the schema', g.ui.unbind, () => g.unbindSchema()),
                action('save', 'Save the generated parser (unapproved)', g.ui.save, () => g.save()),
                action('copy', 'Copy the template', g.ui.copy, () => g.copyTemplate()),
                action('cancel', 'Cancel', g.ui.cancel, () => g.cancel()),
            ];
        }

        /** Palette commands for the Library panel's actions, while each is shown. */
        libraryCommands() {
            const out = [];
            for (const a of document.querySelectorAll('#panel-library .panel-actions a[id]')) {
                const name = a.id.replace(/^library-/, '').replace(/-btn$/, '').replace(/-(\w)/g, (m, c) => c.toUpperCase());
                out.push({
                    id: `library.${name}`,
                    title: `Library: ${a.textContent.trim()}`,
                    when: () => a.style.display !== 'none',
                    run: () => a.click(),
                });
            }
            const save = document.getElementById('library-save-button');
            out.push({
                id: 'library.save',
                title: 'Save parser',
                when: () => !!(this.app.library && this.app.library.isOpen()),
                run: () => save.click(),
            });
            return out;
        }

        /** The global keys the shell owns: Ctrl/Cmd+K and Esc. */
        onKeyDown(e) {
            const mod = isMac() ? e.metaKey : e.ctrlKey;
            if (mod && !e.altKey && !e.shiftKey && (e.key === 'k' || e.key === 'K')) {
                // Capture phase, so Monaco's own Ctrl/Cmd+K chords don't see it.
                e.preventDefault();
                e.stopPropagation();
                if (this.palette.isOpen()) {
                    this.closePalette();
                } else {
                    this.openPalette();
                }
                return;
            }
            if (e.key === 'Escape') {
                this.closeMenus();
                if (this.palette.isOpen()) {
                    e.preventDefault();
                    this.closePalette();
                }
            }
        }
    }

    /**
     * The options version a config or workspace file was written at (its
     * optionsVersion, OPTIONS_VERSION when it was saved), or 0 for a file
     * from before #571, which has none. (Its "version" is the file format's.)
     */
    function fileOptionsVersion(file) {
        const v = file && typeof file === 'object' ? file.optionsVersion : undefined;
        return typeof v === 'number' && Number.isInteger(v) && v > 0 ? v : 0;
    }

    const api = {
        FLOAT_BREAKPOINT_PX,
        PANEL_MIN_PX,
        PANEL_MAX_PX,
        PANEL_DEFAULT_PX,
        panelMode,
        clampPanelWidth,
        breadcrumbOf,
        filterCommands,
        OPTIONS_VERSION,
        readEditorOptions,
        fileOptionsVersion,
        CommandPalette: typeof document !== 'undefined' ? CommandPalette : undefined,
        Shell: typeof document !== 'undefined' ? Shell : undefined,
        OutputTabs: typeof document !== 'undefined' ? OutputTabs : undefined,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorShell = api;
    }
})(typeof window !== 'undefined' ? window : this);
