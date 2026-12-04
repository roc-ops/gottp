// The default highlight palettes meet #573's contrast and distinctness
// requirements in both themes (editor/test/palette-check.js has the maths;
// `node editor/test/palette-check.js` prints the tables). Run from the
// repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const hc = require('../js/highlight-colors.js');
const pc = require('./palette-check.js');

/** The smallest difference a DISTINCT pair may have (OKLab). */
const MIN_DIFFERENCE = 0.035;
/** And the two line markers. */
const MIN_MARKER_DIFFERENCE = 0.1;

test('contrast and simulation helpers agree with known values', () => {
    assert.equal(pc.contrast(pc.rgb01('#000000'), pc.rgb01('#ffffff')).toFixed(1), '21.0');
    assert.equal(pc.contrast(pc.rgb01('#767676'), pc.rgb01('#ffffff')).toFixed(2), '4.54');
    // Red and green, far apart as seen, come close under deuteranopia.
    const red = pc.rgb01('#d00000');
    const green = pc.rgb01('#00a000');
    assert.ok(pc.difference(red, green) > 0.3);
    assert.ok(pc.difference(red, green, 'deuteranopia') < pc.difference(red, green) / 2);
});

for (const theme of hc.THEME_NAMES) {
    const colors = hc.DEFAULT_PALETTES[theme];
    const r = pc.check(colors, theme);

    test(`${theme}: text keeps 4.5:1 over every highlight and stack`, () => {
        for (const x of [...r.text, ...r.output]) {
            assert.ok(x.contrast >= 4.5, `${x.name} (${x.color}): ${x.contrast.toFixed(2)}:1`);
        }
    });

    test(`${theme}: line markers keep 3:1 against the gutter`, () => {
        for (const x of r.gutter) {
            assert.ok(x.contrast >= 3, `${x.key} (${x.color}): ${x.contrast.toFixed(2)}:1`);
        }
    });

    test(`${theme}: highlights and stacks stay distinct, also under colour-blindness simulation`, () => {
        for (const p of [...r.pairs, ...r.outputPairs]) {
            for (const v of pc.VISIONS) {
                assert.ok(p[v] >= MIN_DIFFERENCE, `${p.a} / ${p.b} under ${v}: ${p[v].toFixed(3)}`);
            }
        }
        for (const v of pc.VISIONS) {
            assert.ok(r.markers[v] >= MIN_MARKER_DIFFERENCE, `line markers under ${v}: ${r.markers[v].toFixed(3)}`);
        }
    });
}

test('the old dark defaults fail the checks the new palette passes', () => {
    // #573's starting point: orange, blue and purple at 14-25% read muddy
    // and their deepest stack loses text contrast.
    const r = pc.check(hc.V3_DEFAULTS, 'dark');
    assert.ok(r.text.some(x => x.contrast < 4.5));
});

test('stacks are drawn in DECORATION_Z order, whatever order they are listed in', () => {
    const colors = hc.DEFAULT_PALETTES.dark;
    const a = pc.stackColor([['hoverHighlight', 1], ['matchHighlight', 1]], colors, 'dark');
    const b = pc.stackColor([['matchHighlight', 1], ['hoverHighlight', 1]], colors, 'dark');
    assert.deepEqual(a, b);
    // The hover is on top: drawn last, over the match.
    const bg = pc.rgb01(hc.THEMES.dark.background);
    const layer = (key, under) => pc.over(pc.rgb01(colors[key].color), colors[key].opacity / 100, under);
    assert.deepEqual(a, layer('hoverHighlight', layer('matchHighlight', bg)));
});

test('with the hover drawn under the match (no zIndex), dark stacks lose it', () => {
    // #575 review: Monaco's class-name order put the hover under match and
    // variable; the hover then barely shows on a stack.
    const z = { ...hc.DECORATION_Z, hoverHighlight: 0 };
    const r = pc.check(hc.DEFAULT_PALETTES.dark, 'dark', { z });
    const worst = Math.min(...r.pairs.filter(p => p.b.endsWith('+ hover')).flatMap(p => pc.VISIONS.map(v => p[v])));
    assert.ok(worst < MIN_DIFFERENCE, `worst hover difference ${worst.toFixed(3)}`);
});

test('a hovered output group name is checked as drawn: Monaco\'s hover tint, the group name, the hover', () => {
    // #575 re-check: the pointer is over the text, so a :hover rule on the
    // key never applies; Monaco tints the hovered key (its
    // editor.hoverHighlightBackground, no zIndex: drawn first) and the
    // editor draws the hover highlight over the group name.
    assert.deepEqual(hc.THEMES.dark.monacoHoverTint, { color: '#264f78', opacity: 64 / 255 * 100 });
    assert.deepEqual(hc.THEMES.light.monacoHoverTint, { color: '#add6ff', opacity: 38 / 255 * 100 });
    for (const theme of hc.THEME_NAMES) {
        const colors = hc.DEFAULT_PALETTES[theme];
        const r = pc.check(colors, theme);
        const hovered = r.output.find(x => x.name === 'group name (hovered)');
        assert.ok(hovered, `${theme}: no hovered group name`);
        const t = hc.THEMES[theme];
        let c = pc.rgb01(t.background);
        for (const e of [t.monacoHoverTint, colors.outputGroupHighlight, colors.hoverHighlight]) {
            c = pc.over(pc.rgb01(e.color), e.opacity / 100, c);
        }
        assert.equal(hovered.color, pc.toHex(c));
        assert.equal(hovered.contrast, pc.contrast(pc.rgb01(t.outputKey), c));
    }
});

test('the output group name has no :hover rule (it never applies)', () => {
    for (const theme of hc.THEME_NAMES) {
        const rule = hc.sourceMapColorRules(hc.DEFAULT_PALETTES[theme]).find(x => x.key === 'outputGroupHighlight');
        assert.ok(rule && !rule.css.includes(':hover'), rule && rule.css);
    }
});
