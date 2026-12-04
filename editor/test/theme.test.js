// Tests for editor/js/theme.js: the System / Light / Dark setting and the
// Monaco themes (#573). Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const T = require('../js/theme.js');
const hc = require('../js/highlight-colors.js');
const pc = require('./palette-check.js');

test('System is the default; unknown preferences are System', () => {
    assert.deepEqual(T.THEME_PREFERENCES, ['system', 'light', 'dark']);
    assert.equal(T.normalizePreference(undefined), 'system');
    assert.equal(T.normalizePreference('blue'), 'system');
    assert.equal(T.normalizePreference('light'), 'light');
});

test('resolveTheme follows the browser only for System', () => {
    assert.equal(T.resolveTheme('system', true), 'light');
    assert.equal(T.resolveTheme('system', false), 'dark');
    assert.equal(T.resolveTheme('light', false), 'light');
    assert.equal(T.resolveTheme('dark', true), 'dark');
    assert.equal(T.resolveTheme('nonsense', true), 'light');
});

test('readStoredPreference reads the saved options\' theme', () => {
    assert.equal(T.readStoredPreference(null), 'system');
    assert.equal(T.readStoredPreference('{bad'), 'system');
    assert.equal(T.readStoredPreference('[]'), 'system');
    assert.equal(T.readStoredPreference('{"v":4,"theme":"light"}'), 'light');
    assert.equal(T.readStoredPreference('{"v":3,"sourceMapsEnabled":true}'), 'system');
});

test('applyDocumentTheme marks the page and the browser chrome', () => {
    const meta = { content: '', setAttribute(k, v) { this[k] = v; } };
    const doc = { documentElement: { dataset: {}, style: {} }, querySelector: () => meta };
    assert.equal(T.applyDocumentTheme(doc, 'light'), 'light');
    assert.equal(doc.documentElement.dataset.theme, 'light');
    assert.equal(doc.documentElement.style.colorScheme, 'light');
    assert.equal(meta.content, T.META_THEME_COLORS.light);
    assert.equal(T.applyDocumentTheme(doc, 'other'), 'dark');
});

test('watchSystemTheme calls back on a scheme change and stops', () => {
    const listeners = new Set();
    const win = { matchMedia: () => ({ matches: false, addEventListener: (e, f) => listeners.add(f), removeEventListener: (e, f) => listeners.delete(f) }) };
    let calls = 0;
    const stop = T.watchSystemTheme(win, () => calls++);
    listeners.forEach(f => f());
    assert.equal(calls, 1);
    stop();
    assert.equal(listeners.size, 0);
    assert.equal(T.prefersLight({ matchMedia: () => ({ matches: true }) }), true);
    assert.equal(T.prefersLight({}), false);
});

test('Monaco themes are defined from vs and vs-dark, with the highlight palette\'s background and text', () => {
    const defined = {};
    T.defineMonacoThemes({ editor: { defineTheme: (n, d) => { defined[n] = d; } } });
    assert.deepEqual(Object.keys(defined).sort(), ['gottp-dark', 'gottp-light']);
    assert.equal(defined['gottp-dark'].base, 'vs-dark');
    assert.equal(defined['gottp-light'].base, 'vs');
    assert.equal(T.monacoThemeName('light'), 'gottp-light');
    assert.equal(T.monacoThemeName('dark'), 'gottp-dark');
    for (const theme of hc.THEME_NAMES) {
        const def = defined[T.monacoThemeName(theme)];
        assert.equal(def.colors['editor.background'], hc.THEMES[theme].background);
        assert.equal(def.colors['editor.foreground'], hc.THEMES[theme].foreground);
    }
});

test('each theme\'s TTP syntax colours keep 4.5:1 on its background', () => {
    for (const theme of hc.THEME_NAMES) {
        const bg = pc.rgb01(hc.THEMES[theme].background);
        for (const rule of T.MONACO_THEMES[theme].rules) {
            const c = pc.contrast(pc.rgb01(`#${rule.foreground}`), bg);
            assert.ok(c >= 4.5, `${theme} ${rule.token} #${rule.foreground}: ${c.toFixed(2)}:1`);
        }
    }
});

test('each theme\'s bracket pair colours keep 4.5:1 on its background', () => {
    // Monaco 0.45's own bracket colours (editorBracketHighlight.*) for vs-dark
    // and vs; a theme's colors override them. (foreground4-6 are transparent.)
    const base = {
        dark: { foreground1: '#ffd700', foreground2: '#da70d6', foreground3: '#179fff', 'unexpectedBracket.foreground': ['#ff1212', 0.8] },
        light: { foreground1: '#0431fa', foreground2: '#319331', foreground3: '#7b3814', 'unexpectedBracket.foreground': ['#ff1212', 0.8] },
    };
    for (const theme of hc.THEME_NAMES) {
        const bg = pc.rgb01(hc.THEMES[theme].background);
        for (const [k, d] of Object.entries(base[theme])) {
            const own = T.MONACO_THEMES[theme].colors[`editorBracketHighlight.${k}`];
            const c = own ? pc.rgb01(own) : Array.isArray(d) ? pc.over(pc.rgb01(d[0]), d[1], bg) : pc.rgb01(d);
            const r = pc.contrast(c, bg);
            assert.ok(r >= 4.5, `${theme} editorBracketHighlight.${k} ${own || d}: ${r.toFixed(2)}:1`);
        }
    }
});
