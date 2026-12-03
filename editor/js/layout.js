/**
 * Pane layout for the editor: the sizes of the panes in the pane area,
 * which ones are collapsed to a strip, and where that is remembered.
 *
 * Sizes are CSS grid fr weights, so pixel widths read from the page work as
 * weights too. Every pane keeps at least MIN_PANE_PX while expanded.
 *
 * Loaded as a plain script in the editor (window.EditorLayout) and as a
 * CommonJS module by editor/test/layout.test.js.
 */
(function (root) {
    'use strict';

    const LAYOUT_KEY = 'gottp-layout';
    const MIN_PANE_PX = 160;
    const DIVIDER_PX = 6;
    const STRIP_PX = 28;
    const PANE_IDS = ['input', 'template', 'parser', 'output'];

    function defaultLayout() {
        const panes = {};
        for (const id of PANE_IDS) {
            panes[id] = { size: id === 'parser' ? 0.8 : 1, collapsed: false };
        }
        return { v: 1, panes };
    }

    /** The defaults, overlaid with each known pane's valid stored values. Never throws. */
    function normalizeLayout(raw) {
        const layout = defaultLayout();
        const panes = raw && typeof raw === 'object' && !Array.isArray(raw) ? raw.panes : null;
        if (!panes || typeof panes !== 'object' || Array.isArray(panes)) {
            return layout;
        }
        for (const id of PANE_IDS) {
            const p = panes[id];
            if (!p || typeof p !== 'object') {
                continue;
            }
            if (typeof p.size === 'number' && Number.isFinite(p.size) && p.size > 0) {
                layout.panes[id].size = p.size;
            }
            if (typeof p.collapsed === 'boolean') {
                layout.panes[id].collapsed = p.collapsed;
            }
        }
        return layout;
    }

    function loadLayout(storage) {
        let raw = null;
        try {
            const text = storage.getItem(LAYOUT_KEY);
            raw = text == null ? null : JSON.parse(text);
        } catch (e) {
            raw = null;
        }
        return normalizeLayout(raw);
    }

    function saveLayout(storage, layout) {
        try {
            storage.setItem(LAYOUT_KEY, JSON.stringify(layout));
            return true;
        } catch (e) {
            return false;
        }
    }

    /**
     * Move the divider between widths[left] and widths[right] by delta px.
     * Only those two change, their sum is kept, and each stays >= minPx.
     */
    function dragDivider(widths, left, right, delta, minPx = MIN_PANE_PX) {
        const out = widths.slice();
        const a = widths[left];
        const b = widths[right];
        const sum = a + b;
        if (!(sum >= 2 * minPx)) {
            return out;
        }
        const na = Math.min(Math.max(a + delta, minPx), sum - minPx);
        out[left] = na;
        out[right] = sum - na;
        return out;
    }

    /** Both sizes become the mean of the two. */
    function resetPair(sizes, left, right) {
        const out = sizes.slice();
        const mean = (sizes[left] + sizes[right]) / 2;
        out[left] = mean;
        out[right] = mean;
        return out;
    }

    /** grid-template-columns for the visible panes, with a divider track between each pair. */
    function gridColumns(panes) {
        return panes
            .map(p => (p.collapsed ? `${STRIP_PX}px` : `minmax(${MIN_PANE_PX}px, ${p.size}fr)`))
            .join(` ${DIVIDER_PX}px `);
    }

    /** False when collapsing id would leave no expanded visible pane. */
    function canCollapse(layout, id, visibleIds) {
        return visibleIds.some(v => v !== id && layout.panes[v] && !layout.panes[v].collapsed);
    }

    const api = {
        LAYOUT_KEY,
        MIN_PANE_PX,
        DIVIDER_PX,
        STRIP_PX,
        PANE_IDS,
        defaultLayout,
        normalizeLayout,
        loadLayout,
        saveLayout,
        dragDivider,
        resetPair,
        gridColumns,
        canCollapse,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorLayout = api;
    }
})(typeof window !== 'undefined' ? window : this);
