// Tests for editor/css/main.css's theme variables (#573). Run from the repo
// root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const pc = require('./palette-check.js');

const css = fs.readFileSync(path.join(__dirname, '../css/main.css'), 'utf8');

/** The custom properties a rule block whose selector matches sel defines. */
function themeVars(sel) {
    const out = {};
    const re = /([^{}]+)\{([^{}]*)\}/g;
    let m;
    while ((m = re.exec(css))) {
        const selectors = m[1].replace(/\/\*[\s\S]*?\*\//g, '').split(',').map(s => s.trim());
        if (!selectors.includes(sel)) {
            continue;
        }
        for (const d of m[2].replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) {
            out[d[1]] = d[2].trim();
        }
    }
    return out;
}

const dark = themeVars(':root[data-theme="dark"]');
// Light overrides dark's (:root) variables; what it doesn't set, it inherits.
const light = { ...themeVars(':root'), ...themeVars(':root[data-theme="light"]') };
const THEMES = { dark, light };

test('both theme blocks are found', () => {
    assert.ok(Object.keys(dark).length > 10);
    assert.ok(Object.keys(themeVars(':root[data-theme="light"]')).length > 10);
    assert.deepEqual(themeVars(':root'), dark, ':root and [data-theme="dark"] share one block');
});

test('no theme variable refers to itself, directly or through others', () => {
    for (const [theme, vars] of Object.entries(THEMES)) {
        const visit = (name, trail) => {
            assert.ok(!trail.includes(name), `${theme}: ${[...trail, name].join(' → ')} is a cycle (the property computes to nothing)`);
            for (const ref of (vars[name] || '').matchAll(/var\(\s*(--[\w-]+)/g)) {
                if (ref[1] in vars) {
                    visit(ref[1], [...trail, name]);
                }
            }
        };
        Object.keys(vars).forEach(v => visit(v, []));
    }
});

test('secondary and muted text keep 4.5:1 on every panel background', () => {
    for (const [theme, v] of Object.entries(THEMES)) {
        for (const fg of ['--text-primary', '--text-secondary', '--text-muted']) {
            for (const bg of ['--bg-primary', '--bg-secondary', '--bg-tertiary', '--bg-hover']) {
                const c = pc.contrast(pc.rgb01(v[fg]), pc.rgb01(v[bg]));
                assert.ok(c >= 4.5, `${theme} ${fg} ${v[fg]} on ${bg} ${v[bg]}: ${c.toFixed(2)}:1`);
            }
        }
        // The active tab's label and ⋯ menu are --text-primary on
        // --bg-active; secondary text there (none now) would need 3:1.
        for (const [fg, min] of [['--text-primary', 4.5], ['--text-secondary', 3]]) {
            const c = pc.contrast(pc.rgb01(v[fg]), pc.rgb01(v['--bg-active']));
            assert.ok(c >= min, `${theme} ${fg} on --bg-active: ${c.toFixed(2)}:1`);
        }
    }
});
