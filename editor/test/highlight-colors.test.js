// Tests for editor/js/highlight-colors.js: the source-map highlight
// settings' CSS wiring, swatch blending, saved-colour loading and the
// group-range decoration (#569). Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const hc = require('../js/highlight-colors.js');

const defaults = () => JSON.parse(JSON.stringify(hc.DEFAULT_SOURCE_MAP_COLORS));

/** The class names a CSS text's selectors name (".source-map-x"). */
function classesIn(css) {
    return new Set([...css.matchAll(/\.(source-map-[a-z-]+)/g)].map(m => m[1]));
}

test('each control owns exactly its classes, under a style id of its own', () => {
    const rules = hc.sourceMapColorRules(defaults());
    const ids = rules.map(r => r.id);
    assert.equal(new Set(ids).size, ids.length, `duplicate style ids: ${ids.join(' ')}`);
    const owner = new Map();
    for (const r of rules) {
        assert.ok(r.key in hc.DEFAULT_SOURCE_MAP_COLORS, r.key);
        for (const c of classesIn(r.css)) {
            assert.ok(hc.CONTROL_CLASSES[r.key].includes(c), `${r.key}'s rule styles ${c}`);
            assert.ok(!owner.has(c) || owner.get(c) === r.key, `${c} styled by ${owner.get(c)} and ${r.key}`);
            owner.set(c, r.key);
        }
    }
    // Every control has a rule, and every class it owns is styled.
    for (const [key, classes] of Object.entries(hc.CONTROL_CLASSES)) {
        for (const c of classes) {
            assert.equal(owner.get(c), key, `${c} not styled by ${key}`);
        }
    }
});

test('Match Highlight colours the match class; Group Highlight does not touch it', () => {
    const colors = defaults();
    colors.matchHighlight = { color: '#112233', opacity: 40 };
    colors.groupHighlight = { color: '#abcdef', opacity: 10 };
    const rules = hc.sourceMapColorRules(colors);
    const match = rules.find(r => r.key === 'matchHighlight');
    assert.match(match.css, /\.source-map-match-highlight\s*\{[^}]*rgba\(17, 34, 51, 0\.4\)/);
    const group = rules.find(r => r.key === 'groupHighlight');
    assert.ok(!group.css.includes('source-map-match-highlight'));
    assert.match(group.css, /\.source-map-group-highlight\s*\{[^}]*rgba\(171, 205, 239, 0\.1\)/);
    // The alternate shade is half the opacity.
    assert.match(group.css, /\.source-map-group-highlight-alt\s*\{[^}]*rgba\(171, 205, 239, 0\.05\)/);
});

test('Group Highlight has a default distinct from Match Highlight', () => {
    const d = hc.DEFAULT_SOURCE_MAP_COLORS;
    assert.notEqual(d.groupHighlight.color.toLowerCase(), d.matchHighlight.color.toLowerCase());
    assert.deepEqual(Object.keys(d).sort(), [
        'groupHighlight', 'hoverHighlight', 'matchHighlight', 'matchedGutter',
        'outputGroupHighlight', 'unmatchedGutter', 'variableHighlight',
    ]);
});

test('applySourceMapColorRules replaces only its own style elements', () => {
    const head = [];
    const doc = {
        head: { appendChild: el => { head.push(el); el.parentNode = doc.head; } },
        getElementById: id => head.find(e => e.id === id) || null,
        createElement: () => ({ id: '', textContent: '', remove() { head.splice(head.indexOf(this), 1); } }),
    };
    hc.applySourceMapColorRules(doc, defaults());
    const n = head.length;
    assert.equal(n, hc.sourceMapColorRules(defaults()).length);
    const colors = defaults();
    colors.matchHighlight = { color: '#010203', opacity: 50 };
    hc.applySourceMapColorRules(doc, colors);
    assert.equal(head.length, n);
    const match = head.find(e => e.id === 'source-map-matchHighlight-style');
    assert.match(match.textContent, /rgba\(1, 2, 3, 0\.5\)/);
    // A colour that isn't #rrggbb leaves its rule as it was.
    colors.matchHighlight = { color: 'orange', opacity: 50 };
    hc.applySourceMapColorRules(doc, colors);
    assert.match(head.find(e => e.id === 'source-map-matchHighlight-style').textContent, /rgba\(1, 2, 3, 0\.5\)/);
});

test('blendOver gives the colour drawn at an opacity over the editor background', () => {
    assert.equal(hc.EDITOR_BACKGROUND, '#1e1e1e');
    // The issue's example: orange at 15% over the dark editor is brown.
    assert.equal(hc.blendOver('#ffa500', 15, '#1e1e1e'), '#40321a');
    assert.equal(hc.blendOver('#ffa500', 0, '#1e1e1e'), '#1e1e1e');
    assert.equal(hc.blendOver('#ffa500', 100, '#1e1e1e'), '#ffa500');
    assert.equal(hc.blendOver('#ffffff', 50, '#000000'), '#808080');
    assert.equal(hc.blendOver('nope', 50, '#000000'), null);
});

test('swatchStyle previews the blend with sample text', () => {
    const s = hc.swatchStyle({ color: '#ffa500', opacity: 15 });
    assert.equal(s.background, hc.EDITOR_BACKGROUND);
    assert.equal(s.overlay, 'rgba(255, 165, 0, 0.15)');
    assert.equal(s.blended, '#40321a');
    assert.ok(s.foreground);
});

test('mergeSourceMapColors keeps the saved keys and their well-formed values', () => {
    const saved = {
        matchHighlight: { color: '#123456', opacity: 33 },
        groupHighlight: { color: '#00ff00', opacity: 12 },
        unknownKey: { color: '#000000', opacity: 1 },
        variableHighlight: { color: 'blue', opacity: 20 },
        hoverHighlight: { color: '#000000', opacity: '20' },
    };
    const m = hc.mergeSourceMapColors(defaults(), saved);
    assert.deepEqual(m.matchHighlight, { color: '#123456', opacity: 33 });
    assert.deepEqual(m.groupHighlight, { color: '#00ff00', opacity: 12 });
    assert.deepEqual(m.variableHighlight, hc.DEFAULT_SOURCE_MAP_COLORS.variableHighlight);
    assert.deepEqual(m.hoverHighlight, hc.DEFAULT_SOURCE_MAP_COLORS.hoverHighlight);
    assert.ok(!('unknownKey' in m));
});

test('mergeSourceMapColors moves the old, never-drawn Group Highlight default to the new one', () => {
    // Before #569 every save wrote groupHighlight #ffa500 at 15% (the old
    // default), which was drawn on match highlights, not on groups.
    const saved = { groupHighlight: { color: '#FFA500', opacity: 15 } };
    const m = hc.mergeSourceMapColors(defaults(), saved);
    assert.deepEqual(m.groupHighlight, hc.DEFAULT_SOURCE_MAP_COLORS.groupHighlight);
    assert.equal(hc.mergeSourceMapColors(defaults(), null).groupHighlight.color, hc.DEFAULT_SOURCE_MAP_COLORS.groupHighlight.color);
});

// A source map's lines for (0-indexed):
//   0 interface Gi0/1          interfaces[0]
//   1  description up          interfaces[0]
//   2  ip address a            interfaces[0].ipv4[0]
//   3  ip address b            interfaces[0].ipv4[1]
//   4  mtu 9000                interfaces[0]
//   5 interface Gi0/2          interfaces[1]
//   6  (unmatched)
//   7  mtu 1500                interfaces[1]
//   8 interface Gi0/3          interfaces[2]
const m = (group, path, extra = {}) => ({ GroupName: group, ResultPath: path, StartCol: 0, EndCol: 1, ...extra });
const sourceMap = {
    Lines: [
        { LineNumber: 0, Matched: true, Matches: [m('interfaces*', 'interfaces[0]')] },
        { LineNumber: 1, Matched: true, Matches: [m('interfaces*', 'interfaces[0]')] },
        { LineNumber: 2, Matched: true, Matches: [m('ipv4*', 'interfaces[0].ipv4[0]')] },
        { LineNumber: 3, Matched: true, Matches: [m('ipv4*', 'interfaces[0].ipv4[1]')] },
        { LineNumber: 4, Matched: true, Matches: [m('interfaces*', 'interfaces[0]')] },
        { LineNumber: 5, Matched: true, Matches: [m('interfaces*', 'interfaces[1]')] },
        { LineNumber: 6, Matched: false, Matches: [] },
        { LineNumber: 7, Matched: true, Matches: [m('interfaces*', 'interfaces[1]')] },
        { LineNumber: 8, Matched: true, Matches: [m('interfaces*', 'interfaces[2]')] },
    ],
};

test('sourceMapGroupRanges gives each group match its line range, 1-based', () => {
    const r = hc.sourceMapGroupRanges(sourceMap, 9).map(x => [x.resultPath, x.startLine, x.endLine, x.alt]);
    assert.deepEqual(r, [
        ['interfaces[0]', 1, 5, false],
        ['interfaces[0].ipv4[0]', 3, 3, false],
        ['interfaces[0].ipv4[1]', 4, 4, true],
        // The unmatched line inside the record is part of its range.
        ['interfaces[1]', 6, 8, true],
        ['interfaces[2]', 9, 9, false],
    ]);
});

test('sourceMapGroupRanges clips to the model and skips bad lines', () => {
    const r = hc.sourceMapGroupRanges(sourceMap, 4);
    assert.deepEqual(r.map(x => [x.resultPath, x.startLine, x.endLine]), [
        ['interfaces[0]', 1, 4],
        ['interfaces[0].ipv4[0]', 3, 3],
        ['interfaces[0].ipv4[1]', 4, 4],
    ]);
    assert.deepEqual(hc.sourceMapGroupRanges(null, 4), []);
    assert.deepEqual(hc.sourceMapGroupRanges({ Lines: [null, { LineNumber: 1 }] }, 4), []);
});

test('sourceMapGroupRanges keeps matches of different child templates apart', () => {
    const sm = {
        Lines: [
            { LineNumber: 0, Matched: true, Matches: [m('a', 'a', { Template: 't1' })] },
            { LineNumber: 1, Matched: true, Matches: [m('a', 'a', { Template: 't2', TemplateIndex: 1 })] },
        ],
    };
    const r = hc.sourceMapGroupRanges(sm, 2);
    assert.deepEqual(r.map(x => [x.startLine, x.endLine, x.alt]), [[1, 1, false], [2, 2, false]]);
});

test('sourceMapGroupRanges uses the group name when a match has no ResultPath', () => {
    const sm = {
        Lines: [
            { LineNumber: 0, Matched: true, Matches: [m('_', '')] },
            { LineNumber: 2, Matched: true, Matches: [m('_', '')] },
        ],
    };
    assert.deepEqual(hc.sourceMapGroupRanges(sm, 3).map(x => [x.startLine, x.endLine]), [[1, 3]]);
});

// Review round 1 (#571).

test('a parent range covers its descendants when the child lines come last', () => {
    // 3 interface Gi0/1          interfaces[0]
    // 4  description uplink      interfaces[0]
    // 5  ip address 192.0.2.1/24 interfaces[0].ipv4[0]
    const sm = {
        Lines: [
            { LineNumber: 3, Matched: true, Matches: [m('interfaces*', 'interfaces[0]')] },
            { LineNumber: 4, Matched: true, Matches: [m('interfaces*', 'interfaces[0]')] },
            { LineNumber: 5, Matched: true, Matches: [m('ipv4*', 'interfaces[0].ipv4[0]')] },
        ],
    };
    const r = hc.sourceMapGroupRanges(sm, 6).map(x => [x.resultPath, x.startLine, x.endLine, x.first]);
    assert.deepEqual(r, [
        ['interfaces[0]', 4, 6, true],
        ['interfaces[0].ipv4[0]', 6, 6, true],
    ]);
});

test('a group whose lines are not adjacent breaks around other groups\' records', () => {
    // 0 hostname r1                 system
    // 1 interface Gi0/1             interfaces[0]
    // 2  ip address 192.0.2.1/24    interfaces[0]
    // 3 (unmatched)
    // 4 interface Gi0/2             interfaces[1]
    // 5 ip domain name example.net  system
    const sm = {
        Lines: [
            { LineNumber: 0, Matched: true, Matches: [m('system', 'system')] },
            { LineNumber: 1, Matched: true, Matches: [m('interfaces*', 'interfaces[0]')] },
            { LineNumber: 2, Matched: true, Matches: [m('interfaces*', 'interfaces[0]')] },
            { LineNumber: 3, Matched: false, Matches: [] },
            { LineNumber: 4, Matched: true, Matches: [m('interfaces*', 'interfaces[1]')] },
            { LineNumber: 5, Matched: true, Matches: [m('system', 'system')] },
        ],
    };
    const r = hc.sourceMapGroupRanges(sm, 6).map(x => [x.resultPath, x.startLine, x.endLine, x.first, x.alt]);
    assert.deepEqual(r, [
        ['system', 1, 1, true, false],
        ['interfaces[0]', 2, 3, true, true],
        // The unmatched line between the interfaces belongs to no other
        // record, so it stays system's.
        ['system', 4, 4, false, false],
        ['interfaces[1]', 5, 5, true, false],
        ['system', 6, 6, false, false],
    ]);
    // The segments of one record share its shade.
    const shades = new Set(r.filter(x => x[0] === 'system').map(x => x[4]));
    assert.equal(shades.size, 1);
});

test('siblings alternate per parent record, restarting under each parent', () => {
    const sm = {
        Lines: [
            { LineNumber: 0, Matched: true, Matches: [m('vrfs*', 'vrfs[0]')] },
            { LineNumber: 1, Matched: true, Matches: [m('routes*', 'vrfs[0].routes[0]')] },
            { LineNumber: 2, Matched: true, Matches: [m('routes*', 'vrfs[0].routes[1]')] },
            { LineNumber: 3, Matched: true, Matches: [m('routes*', 'vrfs[0].routes[2]')] },
            { LineNumber: 4, Matched: true, Matches: [m('vrfs*', 'vrfs[1]')] },
            { LineNumber: 5, Matched: true, Matches: [m('routes*', 'vrfs[1].routes[0]')] },
            { LineNumber: 6, Matched: true, Matches: [m('routes*', 'vrfs[1].routes[1]')] },
        ],
    };
    const r = hc.sourceMapGroupRanges(sm, 7).map(x => [x.resultPath, x.alt]);
    assert.deepEqual(r, [
        ['vrfs[0]', false],
        ['vrfs[0].routes[0]', false],
        ['vrfs[0].routes[1]', true],
        ['vrfs[0].routes[2]', false],
        ['vrfs[1]', true],
        // Global counting would make this true (the fourth routes record).
        ['vrfs[1].routes[0]', false],
        ['vrfs[1].routes[1]', true],
    ]);
    // Each input's map counts from the start.
    assert.deepEqual(hc.sourceMapGroupRanges(sm, 7).map(x => x.alt), r.map(x => x[1]));
});

test('mergeSourceMapColors migrates the old group default only when asked', () => {
    const old = { groupHighlight: { color: '#ffa500', opacity: 15 } };
    assert.deepEqual(hc.mergeSourceMapColors(defaults(), old, { migrateOldGroupDefault: true }).groupHighlight,
        hc.DEFAULT_SOURCE_MAP_COLORS.groupHighlight);
    // Saved at v3 or later: orange 15% is a choice, kept across reloads.
    assert.deepEqual(hc.mergeSourceMapColors(defaults(), old, { migrateOldGroupDefault: false }).groupHighlight,
        { color: '#ffa500', opacity: 15 });
});

test('mergeSourceMapColors clamps opacity to 0-100', () => {
    const merged = hc.mergeSourceMapColors(defaults(), {
        matchHighlight: { color: '#123456', opacity: 250 },
        variableHighlight: { color: '#123456', opacity: -5 },
    });
    assert.equal(merged.matchHighlight.opacity, 100);
    assert.equal(merged.variableHighlight.opacity, 0);
});

test('swatchDescription gives the blended colour as text', () => {
    assert.equal(hc.swatchDescription('Match Highlight', { color: '#ffa500', opacity: 15 }),
        'Match Highlight preview: drawn as #40321a on the editor background');
});

test('gutter-marker controls preview a gutter bar', () => {
    assert.equal(hc.swatchStyle({ color: '#89d185', opacity: 90 }, undefined, 'matchedGutter').kind, 'gutter');
    assert.equal(hc.swatchStyle({ color: '#ffa500', opacity: 15 }, undefined, 'matchHighlight').kind, 'fill');
});
