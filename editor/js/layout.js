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
    const PANE_IDS = ['input', 'template', 'output'];
    // The side panels the rail opens, one at a time (js/shell.js).
    const PANEL_IDS = ['library', 'generate', 'context', 'settings'];
    const DEFAULT_PANEL_PX = 300;

    function defaultLayout() {
        const panes = {};
        for (const id of PANE_IDS) {
            panes[id] = { size: 1, collapsed: false };
        }
        return { v: 1, panes, panel: null, panelWidth: DEFAULT_PANEL_PX };
    }

    /**
     * The defaults, overlaid with each known pane's valid stored values and
     * the open panel and its width. Panes no longer in PANE_IDS (the old
     * library "parser" pane) are dropped. Never throws.
     */
    function normalizeLayout(raw) {
        const layout = defaultLayout();
        const obj = raw && typeof raw === 'object' && !Array.isArray(raw) ? raw : null;
        if (obj && PANEL_IDS.includes(obj.panel)) {
            layout.panel = obj.panel;
        }
        if (obj && typeof obj.panelWidth === 'number' && Number.isFinite(obj.panelWidth) && obj.panelWidth > 0) {
            layout.panelWidth = obj.panelWidth; // clamped to the viewport when applied
        }
        const panes = obj ? obj.panes : null;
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

    /**
     * grid-template-columns for the visible panes, with a divider track
     * between each pair. CSS grid shares free space by max(sum of fr, 1), so
     * expanded weights that sum below 1 (a hand-edited layout) are scaled to
     * a mean of 1 to fill the area.
     */
    function gridColumns(panes) {
        const open = panes.filter(p => !p.collapsed);
        const sum = open.reduce((a, p) => a + p.size, 0);
        const scale = sum > 0 && sum < 1 ? open.length / sum : 1;
        return panes
            .map(p => (p.collapsed ? `${STRIP_PX}px` : `minmax(${MIN_PANE_PX}px, ${+(p.size * scale).toFixed(6)}fr)`))
            .join(` ${DIVIDER_PX}px `);
    }

    /** False when collapsing id would leave no expanded visible pane. */
    function canCollapse(layout, id, visibleIds) {
        return visibleIds.some(v => v !== id && layout.panes[v] && !layout.panes[v].collapsed);
    }

    const KEY_STEP_PX = 16;

    function defaultStorage() {
        try {
            return root.localStorage;
        } catch (e) {
            return null;
        }
    }

    // Storage that does nothing, for when the page has none.
    const NO_STORAGE = { getItem() { return null; }, setItem() {} };

    /**
     * The pane area in the page: a CSS grid of its [data-pane] children with
     * a draggable divider between each visible pair. Sizes and collapsed
     * panes are remembered in storage under LAYOUT_KEY.
     */
    class PaneLayout {
        constructor(areaEl, storage = defaultStorage()) {
            this.area = areaEl;
            this.storage = storage || NO_STORAGE;
            this.layout = loadLayout(this.storage);
            this.drag = null;

            // Re-render if a pane is shown or hidden.
            this.observer = new MutationObserver(() => this.render());
            for (const pane of this.panes()) {
                this.observer.observe(pane, { attributes: true, attributeFilter: ['hidden'] });
            }
            this.area.addEventListener('click', e => this.onClick(e));
            this.render();
        }

        panes() {
            return Array.from(this.area.children).filter(el => el.dataset && el.dataset.pane);
        }

        visiblePanes() {
            return this.panes().filter(el => !el.hidden && this.layout.panes[el.dataset.pane]);
        }

        visibleIds() {
            return this.visiblePanes().map(el => el.dataset.pane);
        }

        render() {
            // Re-rendering replaces the dividers, so a drag in progress (the
            // pane shown or hidden mid-drag) would lose its pointer
            // capture without an end event: end it here.
            if (this.drag) {
                this.drag = null;
                document.body.classList.remove('resizing');
                this.save();
            }
            for (const d of this.area.querySelectorAll(':scope > .pane-divider')) {
                d.remove();
            }
            const visible = this.visiblePanes();
            // A stored layout can have every visible pane collapsed (a
            // hand-edited or older layout): keep the last one open.
            if (visible.length && visible.every(el => this.layout.panes[el.dataset.pane].collapsed)) {
                this.layout.panes[visible[visible.length - 1].dataset.pane].collapsed = false;
            }
            visible.forEach((pane, i) => {
                if (i > 0) {
                    const d = document.createElement('div');
                    d.className = 'pane-divider';
                    d.setAttribute('role', 'separator');
                    d.setAttribute('aria-orientation', 'vertical');
                    d.tabIndex = 0;
                    d.title = 'Drag to resize, double-click to even out';
                    d.dataset.index = String(i - 1);
                    this.bindDivider(d);
                    pane.before(d);
                }
            });
            for (const pane of this.panes()) {
                const p = this.layout.panes[pane.dataset.pane];
                pane.classList.toggle('collapsed', !!(p && p.collapsed));
            }
            this.area.style.gridTemplateColumns = gridColumns(visible.map(el => this.layout.panes[el.dataset.pane]));
        }

        save() {
            saveLayout(this.storage, this.layout);
        }

        // The nearest expanded visible panes on each side of divider i
        // (which sits between visible[i] and visible[i + 1]), or null.
        neighbours(i) {
            const visible = this.visiblePanes();
            const expanded = k => !this.layout.panes[visible[k].dataset.pane].collapsed;
            let l = i;
            while (l >= 0 && !expanded(l)) l--;
            let r = i + 1;
            while (r < visible.length && !expanded(r)) r++;
            if (l < 0 || r >= visible.length) {
                return null;
            }
            return { visible, l, r };
        }

        // Every expanded visible pane's size becomes its on-screen width
        // divided by the mean expanded width, so the weights match what is on
        // screen and stay on the same scale as the defaults (a hidden pane
        // keeps its weight). Returns the px widths and that scale.
        measure(visible) {
            const widths = visible.map(el => el.getBoundingClientRect().width);
            const expanded = visible.map(el => !this.layout.panes[el.dataset.pane].collapsed);
            const open = widths.filter((w, k) => expanded[k] && w > 0);
            const scale = open.length ? open.reduce((a, b) => a + b, 0) / open.length : 1;
            visible.forEach((el, k) => {
                if (expanded[k] && widths[k] > 0) {
                    this.layout.panes[el.dataset.pane].size = widths[k] / scale;
                }
            });
            return { widths, scale };
        }

        moveDivider(n, m, delta) {
            const next = dragDivider(m.widths, n.l, n.r, delta);
            this.layout.panes[n.visible[n.l].dataset.pane].size = next[n.l] / m.scale;
            this.layout.panes[n.visible[n.r].dataset.pane].size = next[n.r] / m.scale;
            this.area.style.gridTemplateColumns = gridColumns(n.visible.map(el => this.layout.panes[el.dataset.pane]));
        }

        bindDivider(d) {
            d.addEventListener('pointerdown', e => {
                if (e.button !== 0) {
                    return;
                }
                const n = this.neighbours(Number(d.dataset.index));
                if (!n) {
                    return;
                }
                e.preventDefault();
                d.setPointerCapture(e.pointerId);
                d.classList.add('dragging');
                document.body.classList.add('resizing');
                this.drag = { n, startX: e.clientX, m: this.measure(n.visible) };
            });
            d.addEventListener('pointermove', e => {
                if (this.drag) {
                    this.moveDivider(this.drag.n, this.drag.m, e.clientX - this.drag.startX);
                }
            });
            const end = () => {
                if (!this.drag) {
                    return;
                }
                this.drag = null;
                d.classList.remove('dragging');
                document.body.classList.remove('resizing');
                this.save();
            };
            d.addEventListener('pointerup', end);
            d.addEventListener('pointercancel', end);
            d.addEventListener('lostpointercapture', end);
            d.addEventListener('keydown', e => {
                if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') {
                    return;
                }
                const n = this.neighbours(Number(d.dataset.index));
                if (!n) {
                    return;
                }
                e.preventDefault();
                this.moveDivider(n, this.measure(n.visible), e.key === 'ArrowLeft' ? -KEY_STEP_PX : KEY_STEP_PX);
                this.save();
            });
            d.addEventListener('dblclick', () => {
                const n = this.neighbours(Number(d.dataset.index));
                if (!n) {
                    return;
                }
                const ids = [n.visible[n.l].dataset.pane, n.visible[n.r].dataset.pane];
                const [a, b] = resetPair(ids.map(id => this.layout.panes[id].size), 0, 1);
                this.layout.panes[ids[0]].size = a;
                this.layout.panes[ids[1]].size = b;
                this.render();
                this.save();
            });
        }

        onClick(e) {
            const collapse = e.target.closest('[data-collapse]');
            if (collapse && this.area.contains(collapse)) {
                if (!this.toggle(collapse.dataset.collapse)) {
                    collapse.title = "The last open pane can't collapse";
                }
                return;
            }
            const expand = e.target.closest('[data-expand]');
            if (expand && this.area.contains(expand)) {
                this.expand(expand.dataset.expand);
            }
        }

        /** Collapse an expanded pane or expand a collapsed one. False when refused. */
        toggle(id) {
            const p = this.layout.panes[id];
            if (!p) {
                return false;
            }
            if (p.collapsed) {
                this.expand(id);
                return true;
            }
            if (!canCollapse(this.layout, id, this.visibleIds())) {
                return false;
            }
            p.collapsed = true;
            this.render();
            this.save();
            return true;
        }

        expand(id) {
            const p = this.layout.panes[id];
            if (!p) {
                return;
            }
            p.collapsed = false;
            // With a pane open again, a refused collapse's hint no longer holds.
            for (const btn of this.area.querySelectorAll('[data-collapse]')) {
                btn.title = 'Collapse';
            }
            this.render();
            this.save();
        }

        /** Back to the default layout. */
        reset() {
            this.layout = defaultLayout();
            this.render();
            this.save();
        }
    }

    /**
     * The layers of a Monaco editor that Monaco scrolls itself, by moving
     * what is inside them: they are overflow:hidden and should never have
     * a native scroll position of their own.
     */
    const MONACO_SCROLL_LAYERS = '.overflow-guard, .monaco-scrollable-element.editor-scrollable';

    /**
     * pinNativeScroll keeps editorDom's MONACO_SCROLL_LAYERS at native
     * scroll 0 (#573). Monaco's text layer is 1,000,000px wide, so the
     * browser can scroll its overflow:hidden parent (a scrollIntoView, a
     * test driver bringing an element into view); Monaco doesn't notice,
     * and the text sits under the line numbers until reload. One capturing
     * listener on the editor's own node covers the layers Monaco rebuilds
     * when the editor's model changes (an input tab switch); anything else
     * that scrolls in the editor (a hover, the suggestions) is left alone.
     * Returns a function that stops it.
     */
    function pinNativeScroll(editorDom) {
        if (!editorDom || typeof editorDom.addEventListener !== 'function') {
            return () => {};
        }
        const onScroll = (e) => {
            const el = e && e.target;
            if (!el || typeof el.matches !== 'function' || !el.matches(MONACO_SCROLL_LAYERS)) {
                return;
            }
            if (el.scrollLeft !== 0) {
                el.scrollLeft = 0;
            }
            if (el.scrollTop !== 0) {
                el.scrollTop = 0;
            }
        };
        editorDom.addEventListener('scroll', onScroll, true);
        return () => editorDom.removeEventListener('scroll', onScroll, true);
    }

    const api = {
        LAYOUT_KEY,
        MONACO_SCROLL_LAYERS,
        pinNativeScroll,
        MIN_PANE_PX,
        DIVIDER_PX,
        STRIP_PX,
        PANE_IDS,
        PANEL_IDS,
        DEFAULT_PANEL_PX,
        defaultLayout,
        normalizeLayout,
        loadLayout,
        saveLayout,
        dragDivider,
        resetPair,
        gridColumns,
        canCollapse,
        PaneLayout,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorLayout = api;
    }
})(typeof window !== 'undefined' ? window : this);
