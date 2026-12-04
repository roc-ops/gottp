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
        for (const p of r.pairs) {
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
