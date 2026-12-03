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

    const api = {
        FLOAT_BREAKPOINT_PX,
        PANEL_MIN_PX,
        PANEL_MAX_PX,
        PANEL_DEFAULT_PX,
        panelMode,
        clampPanelWidth,
        breadcrumbOf,
        filterCommands,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorShell = api;
    }
})(typeof window !== 'undefined' ? window : this);
