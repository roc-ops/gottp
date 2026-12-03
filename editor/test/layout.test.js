// Tests for editor/js/layout.js. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const L = require('../js/layout.js');

const mem = (init = {}) => { const m = new Map(Object.entries(init)); return { getItem: k => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)), m }; };
const throwing = { getItem() { throw new Error('denied'); }, setItem() { throw new Error('quota'); } };

test('normalizeLayout falls back to defaults on garbage', () => {
    for (const raw of [null, undefined, 42, 'x', [], { panes: 'no' }, { panes: { input: { size: -1, collapsed: 'yes' } } }]) {
        assert.deepEqual(L.normalizeLayout(raw), L.defaultLayout());
    }
});
test('normalizeLayout keeps valid values and drops unknown panes', () => {
    const got = L.normalizeLayout({ v: 1, panes: { input: { size: 2.5, collapsed: true }, bogus: { size: 9 } } });
    assert.equal(got.panes.input.size, 2.5);
    assert.equal(got.panes.input.collapsed, true);
    assert.equal(got.panes.bogus, undefined);
    assert.equal(got.panes.output.size, 1);
});
test('loadLayout survives throwing storage and bad JSON', () => {
    assert.deepEqual(L.loadLayout(throwing), L.defaultLayout());
    assert.deepEqual(L.loadLayout(mem({ 'gottp-layout': '{not json' })), L.defaultLayout());
    assert.equal(L.saveLayout(throwing, L.defaultLayout()), false);
    const s = mem();
    assert.equal(L.saveLayout(s, L.defaultLayout()), true);
    assert.deepEqual(L.loadLayout(s), L.defaultLayout());
});
test('dragDivider moves only the two neighbours and clamps to the minimum', () => {
    assert.deepEqual(L.dragDivider([400, 400, 400], 0, 1, 100), [500, 300, 400]);
    assert.deepEqual(L.dragDivider([400, 400, 400], 0, 1, 1000), [640, 160, 400]);
    assert.deepEqual(L.dragDivider([400, 400, 400], 0, 1, -1000), [160, 640, 400]);
    assert.deepEqual(L.dragDivider([200, 100], 0, 1, 50), [200, 100]); // too narrow to move
});
test('resetPair splits the two evenly', () => {
    assert.deepEqual(L.resetPair([3, 1, 2], 0, 1), [2, 2, 2]);
});
test('gridColumns: minmax for expanded, strip for collapsed, dividers between', () => {
    assert.equal(L.gridColumns([{ size: 1, collapsed: false }, { size: 2, collapsed: true }, { size: 1.5, collapsed: false }]),
        'minmax(160px, 1fr) 6px 28px 6px minmax(160px, 1.5fr)');
});
test('canCollapse refuses to collapse the last expanded pane', () => {
    const l = L.normalizeLayout({ panes: { input: { collapsed: true }, template: { collapsed: true } } });
    assert.equal(L.canCollapse(l, 'output', ['input', 'template', 'output']), false);
    assert.equal(L.canCollapse(l, 'input', ['input', 'template', 'output']), true);
});
test('gridColumns scales expanded weights that sum below 1 so the panes fill the area', () => {
    // CSS grid divides free space by max(sum of fr, 1): weights summing
    // below 1 would leave a blank band.
    assert.equal(L.gridColumns([{ size: 0.8, collapsed: false }, { size: 1, collapsed: true }]),
        'minmax(160px, 1fr) 6px 28px');
    assert.equal(L.gridColumns([{ size: 0.01, collapsed: false }, { size: 0.03, collapsed: false }]),
        'minmax(160px, 0.5fr) 6px minmax(160px, 1.5fr)');
});
test('normalizeLayout: panel must be a known id; old parser pane dropped', () => {
    assert.equal(L.normalizeLayout({ panel: 'context' }).panel, 'context');
    assert.equal(L.normalizeLayout({ panel: 'nope' }).panel, null);
    assert.equal(L.normalizeLayout({ panel: 42 }).panel, null);
    assert.equal(L.normalizeLayout({ panelWidth: 'wide' }).panelWidth, 300);
    assert.equal(L.normalizeLayout({ panelWidth: Infinity }).panelWidth, 300);
    assert.equal(L.normalizeLayout({ panelWidth: 420 }).panelWidth, 420);
    assert.equal(L.normalizeLayout({ panes: { parser: { size: 2 } } }).panes.parser, undefined);
    assert.deepEqual(L.PANE_IDS, ['input', 'template', 'output']);
    assert.deepEqual(L.PANEL_IDS, ['library', 'generate', 'context', 'settings']);
    assert.equal(L.defaultLayout().panel, null);
    assert.equal(L.defaultLayout().panelWidth, 300);
});
