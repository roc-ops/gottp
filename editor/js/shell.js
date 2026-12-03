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
                e.preventDefault();
                this.run(this.selected);
            } else if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                this.close();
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
        }

        /** Every command, in registry order: {id, title, run(), when?()}. */
        commands() {
            const app = this.app;
            const $ = id => document.getElementById(id);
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
                { id: 'file.clearAll', title: 'Clear all', run: () => app.clearAll() },
                { id: 'run.process', title: 'Process', run: () => app.process() },
                { id: 'run.toggleAuto', title: 'Toggle auto-process', run: () => $('auto-process').click() },
                { id: 'output.json', title: 'Output as JSON', run: setFormat('json') },
                { id: 'output.yaml', title: 'Output as YAML', run: setFormat('yaml') },
                { id: 'output.table', title: 'Output as Table', run: setFormat('table') },
                { id: 'output.csv', title: 'Output as CSV', run: setFormat('csv') },
                { id: 'output.download', title: 'Download output', run: () => app.download() },
                { id: 'layout.reset', title: 'Reset layout', run: () => this.resetLayout() },
                { id: 'pane.toggle.input', title: 'Toggle Input pane', run: () => app.layout.toggle('input') },
                { id: 'pane.toggle.template', title: 'Toggle Template pane', run: () => app.layout.toggle('template') },
                { id: 'pane.toggle.output', title: 'Toggle Output pane', run: () => app.layout.toggle('output') },
                { id: 'inputs.manage', title: 'Inputs', run: () => app.showInputsModal() },
            ];
            return list.concat(this.extraCommands);
        }

        openPalette() {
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

        resetLayout() {
            this.app.layout.reset();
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

        /** Library mode calls this when what is open changes. */
        libraryChanged() {
            this.updateBreadcrumb();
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

    const api = {
        FLOAT_BREAKPOINT_PX,
        PANEL_MIN_PX,
        PANEL_MAX_PX,
        PANEL_DEFAULT_PX,
        panelMode,
        clampPanelWidth,
        breadcrumbOf,
        filterCommands,
        CommandPalette: typeof document !== 'undefined' ? CommandPalette : undefined,
        Shell: typeof document !== 'undefined' ? Shell : undefined,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorShell = api;
    }
})(typeof window !== 'undefined' ? window : this);
