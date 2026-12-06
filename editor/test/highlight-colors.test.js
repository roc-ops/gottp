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

// Review round 2 (#571).

/** A source map of lines, each [groupName, resultPath] or null (unmatched). */
function mapOf(lines) {
    return {
        Lines: lines.map((x, i) => ({
            LineNumber: i,
            Matched: !!x,
            Matches: x ? [].concat(Array.isArray(x[0]) ? x : [x]).map(([g, p]) => m(g, p)) : [],
        })),
    };
}

/** Each record's drawn lines, as "path: a-b c-d". */
function piecesOf(ranges) {
    const by = new Map();
    for (const r of ranges) {
        by.set(r.resultPath, [...(by.get(r.resultPath) || []), `${r.startLine}-${r.endLine}`]);
    }
    return Object.fromEntries([...by].map(([k, v]) => [k, v.join(' ')]));
}

/**
 * Two groups that share ResultPaths (interfaces.{{ name }}**): blocks of
 * three config lines per interface, "!", then one status line each.
 */
function interleavedMap(n) {
    const lines = [];
    for (let k = 0; k < n; k++) {
        const p = `interfaces.Gi${k}`;
        lines.push(['interfaces.{{ name }}**', p], ['interfaces.{{ name }}**', p], ['interfaces.{{ name }}**', p]);
    }
    lines.push(null);
    for (let k = 0; k < n; k++) {
        lines.push(['interfaces.{{ name }}**#2', `interfaces.Gi${k}`]);
    }
    return mapOf(lines);
}

function timed(fn) {
    const t0 = process.hrtime.bigint();
    const out = fn();
    return { out, ms: Number(process.hrtime.bigint() - t0) / 1e6 };
}

test('records interleaved across the input break in about n log n time', () => {
    const sm = interleavedMap(1250); // 5,001 lines
    const { out, ms } = timed(() => hc.sourceMapGroupRanges(sm, 5001));
    console.log(`interleaved 5,001 lines: ${ms.toFixed(1)} ms`);
    assert.ok(ms < 500, `took ${ms} ms`);
    // Each interface: its block, and its status line.
    const p = piecesOf(out);
    assert.equal(p['interfaces.Gi0'], '1-3 3752-3752');
    // "!" lies in every range; it goes to the innermost (the last started).
    assert.equal(p['interfaces.Gi1249'], '3748-3751 5001-5001');
    assert.equal(out.length, 2500);
});

test('ordinary nesting and deep chains stay fast', () => {
    // 1,000 interfaces of 5 lines: name, description, three addresses.
    const lines = [];
    for (let i = 0; i < 1000; i++) {
        lines.push(['interfaces*', `interfaces[${i}]`], ['interfaces*', `interfaces[${i}]`]);
        for (let j = 0; j < 3; j++) {
            lines.push(['ipv4*', `interfaces[${i}].ipv4[${j}]`]);
        }
    }
    let { out, ms } = timed(() => hc.sourceMapGroupRanges(mapOf(lines), 5000));
    console.log(`nesting 5,000 lines: ${ms.toFixed(1)} ms`);
    // Generous: these grow with lines x depth, and CI runners are slow.
    assert.ok(ms < 1000, `took ${ms} ms`);
    assert.equal(out.length, 4000);
    // 50 chains 100 deep, each level one line, the top's last line after them.
    const deep = [];
    for (let c = 0; c < 50; c++) {
        let p = `c[${c}]`;
        for (let d = 0; d < 99; d++) {
            deep.push([`l${d}`, p]);
            p += `.l${d}[0]`;
        }
        deep.push(['leaf', p]);
    }
    ({ out, ms } = timed(() => hc.sourceMapGroupRanges(mapOf(deep), 5000)));
    console.log(`deep chains 5,000 lines: ${ms.toFixed(1)} ms`);
    assert.ok(ms < 1000, `took ${ms} ms`);
    assert.equal(out.length, 5000);
    // Each level runs from its line to the leaf's.
    assert.deepEqual(out.slice(0, 2).map(r => [r.startLine, r.endLine]), [[1, 100], [2, 100]]);
});

test('records starting on the same line cut each other', () => {
    // 1 interface Gi1   a, b
    // 2 x
    // 3 speed 100       b
    // 4 mtu 9000        a
    const sm = mapOf([[['a', 'a'], ['b', 'b']], null, ['b', 'b'], ['a', 'a']]);
    const p = piecesOf(hc.sourceMapGroupRanges(sm, 4));
    // Line 3 is b's alone; the unmatched line 2 goes to the inner range (b).
    assert.equal(p.a, '1-1 4-4');
    assert.equal(p.b, '1-3');
});

test('interleaved records cut each other both ways', () => {
    // A: lines 1, 5; B: lines 3, 8.
    const sm = mapOf([['a', 'a'], null, ['b', 'b'], null, ['a', 'a'], null, null, ['b', 'b']]);
    const p = piecesOf(hc.sourceMapGroupRanges(sm, 8));
    assert.equal(p.a, '1-2 5-5');
    assert.equal(p.b, '3-4 6-8');
});

test('a parent\'s own line inside a child\'s range does not break it', () => {
    const sm = mapOf([['v*', 'v[0]'], ['m*', 'v[0].m[0]'], ['v*', 'v[0]'], ['m*', 'v[0].m[0]']]);
    assert.deepEqual(piecesOf(hc.sourceMapGroupRanges(sm, 4)), { 'v[0]': '1-4', 'v[0].m[0]': '2-4' });
});

test('a continuation piece has an edge of its own', () => {
    // 1 system name r1     sys
    // 2 vlan 10            vlans[0]
    // 3 vlan 20            vlans[1]
    // 4 system contact ops sys: same shade as vlans[1]
    const sm = mapOf([['sys', 'sys'], ['vlans*', 'vlans[0]'], ['vlans*', 'vlans[1]'], ['sys', 'sys']]);
    const r = hc.sourceMapGroupRanges(sm, 4);
    const last = r.find(x => x.startLine === 4);
    assert.equal(last.first, false);
    assert.equal(last.alt, r.find(x => x.startLine === 3).alt);
    const cls = r.map(x => hc.groupRangeClasses(x));
    assert.deepEqual(cls[0], { band: 'source-map-group-highlight', edge: 'source-map-group-highlight-start' });
    assert.equal(hc.groupRangeClasses(last).edge, 'source-map-group-highlight-cont');
    // The continuation edge is drawn (dashed), in the Group Highlight rule.
    const css = hc.sourceMapColorRules(defaults()).find(x => x.key === 'groupHighlight').css;
    assert.match(css, /\.source-map-group-highlight-cont \{[^}]*repeating-linear-gradient/);
});

// Review round 3 (#571).

/**
 * gottp's source map for a group "device" (hostname, "! end" lines with
 * joinmatches) holding two "interfaces.{{ name }}**" groups: config blocks
 * of interface, description and "! end N", then one status line each.
 */
function deviceMap(n) {
    const dev = ['device', 'device'];
    const lines = [dev];
    for (let k = 0; k < n; k++) {
        const p = ['interfaces.{{ name }}**', `device.interfaces.Gi${k}`];
        lines.push(p, p, dev);
    }
    for (let k = 0; k < n; k++) {
        lines.push(['interfaces.{{ name }}**', `device.interfaces.Gi${k}`]);
    }
    return mapOf(lines);
}

/** How many ranges cover each line, 1-based (index 0 unused). */
function bandsPerLine(ranges, lineCount) {
    const d = new Array(lineCount + 2).fill(0);
    for (const r of ranges) {
        d[r.startLine]++;
        d[r.endLine + 1]--;
    }
    const out = [0];
    let c = 0;
    for (let l = 1; l <= lineCount; l++) {
        c += d[l];
        out.push(c);
    }
    return out;
}

for (const n of [5, 1250]) {
    test(`a parent's lines among interleaved children carry one child's band (N=${n})`, () => {
        const lineCount = 1 + 4 * n;
        const { out, ms } = timed(() => hc.sourceMapGroupRanges(deviceMap(n), lineCount));
        console.log(`device N=${n}, ${lineCount} lines: ${out.length} segments, ${ms.toFixed(1)} ms`);
        // depth 2 (device, an interface): at most device and one interface.
        const bands = bandsPerLine(out, lineCount);
        const worst = Math.max(...bands);
        assert.ok(worst <= 2, `a line carries ${worst} bands`);
        // device: one piece; each interface: its block, its status line
        // (and "! end" goes with the block it closes).
        assert.ok(out.length <= 1 + 2 * n + 2, `${out.length} segments`);
        const p = piecesOf(out);
        assert.equal(p['device.interfaces.Gi0'], `2-4 ${3 * n + 2}-${3 * n + 2}`);
        assert.ok(ms < 1000, `took ${ms} ms`);
    });
}

test('a parent\'s line inside two interleaved children goes to the inner one', () => {
    // 1 P, 2 P.a, 3 P.b, 4 P, 5 P.b, 6 P.a, 7 P
    const sm = mapOf([['p', 'p'], ['a', 'p.a'], ['b', 'p.b'], ['p', 'p'], ['b', 'p.b'], ['a', 'p.a'], ['p', 'p']]);
    const r = hc.sourceMapGroupRanges(sm, 7);
    assert.deepEqual(piecesOf(r), { p: '1-7', 'p.a': '2-2 6-6', 'p.b': '3-5' });
    assert.equal(bandsPerLine(r, 7)[4], 2);
});

test('of unrelated records with one span, the first in the source map is the inner one', () => {
    // a and b both match lines 1 and 3; the unmatched line 2 goes to the
    // record whose match comes first, whichever order the records are in.
    const ab = mapOf([[['a', 'a'], ['b', 'b']], null, [['a', 'a'], ['b', 'b']]]);
    const ba = mapOf([[['b', 'b'], ['a', 'a']], null, [['b', 'b'], ['a', 'a']]]);
    assert.deepEqual(piecesOf(hc.sourceMapGroupRanges(ab, 3)), { a: '1-3', b: '1-1 3-3' });
    assert.deepEqual(piecesOf(hc.sourceMapGroupRanges(ba, 3)), { b: '1-3', a: '1-1 3-3' });
    // Order in the Lines array doesn't matter: by line number.
    const rev = { Lines: [...ab.Lines].reverse() };
    rev.Lines[0] = { ...rev.Lines[0], Matches: [...rev.Lines[0].Matches].reverse() };
    assert.deepEqual(piecesOf(hc.sourceMapGroupRanges(rev, 3)), { a: '1-3', b: '1-1 3-3' });
});

// Per-theme palettes and custom colours (#573).

test('each theme has a full palette; the dark one is DEFAULT_SOURCE_MAP_COLORS', () => {
    assert.deepEqual(hc.THEME_NAMES, ['dark', 'light']);
    for (const theme of hc.THEME_NAMES) {
        assert.deepEqual(Object.keys(hc.DEFAULT_PALETTES[theme]), Object.keys(hc.CONTROL_CLASSES));
    }
    assert.equal(hc.DEFAULT_SOURCE_MAP_COLORS, hc.DEFAULT_PALETTES.dark);
    assert.notDeepEqual(hc.DEFAULT_PALETTES.light, hc.DEFAULT_PALETTES.dark);
});

test('effectiveColors picks the theme\'s palette and only its custom colours', () => {
    const custom = { dark: { matchHighlight: { color: '#123456', opacity: 30 } }, light: {} };
    assert.deepEqual(hc.effectiveColors(custom, 'dark').matchHighlight, { color: '#123456', opacity: 30 });
    // Dark-tuned colours don't follow into light.
    assert.deepEqual(hc.effectiveColors(custom, 'light'), JSON.parse(JSON.stringify(hc.DEFAULT_PALETTES.light)));
    assert.deepEqual(hc.effectiveColors(null, 'light'), JSON.parse(JSON.stringify(hc.DEFAULT_PALETTES.light)));
    assert.deepEqual(hc.effectiveColors({}, 'nonsense'), JSON.parse(JSON.stringify(hc.DEFAULT_PALETTES.dark)));
    // At v4 an orange 15% group is a choice.
    const orange = { light: { groupHighlight: { color: '#ffa500', opacity: 15 } } };
    assert.deepEqual(hc.effectiveColors(orange, 'light').groupHighlight, { color: '#ffa500', opacity: 15 });
});

test('migrateLegacyColors keeps changed colours as the dark theme\'s and drops old defaults', () => {
    const saved = JSON.parse(JSON.stringify(hc.V3_DEFAULTS)); // what every v3 save wrote
    saved.matchHighlight = { color: '#ff0000', opacity: 33 }; // the one the person changed
    assert.deepEqual(hc.migrateLegacyColors(saved, 3), { matchHighlight: { color: '#ff0000', opacity: 33 } });
    // Before v3, orange 15% Group Highlight is the pre-#569 default too.
    assert.deepEqual(hc.migrateLegacyColors({ groupHighlight: { color: '#ffa500', opacity: 15 } }, 2), {});
    assert.deepEqual(hc.migrateLegacyColors({ groupHighlight: { color: '#ffa500', opacity: 15 } }, 3),
        { groupHighlight: { color: '#ffa500', opacity: 15 } });
    assert.deepEqual(hc.migrateLegacyColors({ hoverHighlight: { color: 'blue', opacity: 1 }, x: { color: '#000000', opacity: 1 } }, 3), {});
});

test('customColorsFromSaved reads per-theme colours at v4 and migrates older sets to dark', () => {
    const v4 = {
        sourceMapColorsByTheme: {
            dark: { matchHighlight: { color: '#111111', opacity: 10 } },
            light: { matchHighlight: { color: '#eeeeee', opacity: 120 }, bad: 1 },
        },
        sourceMapColors: { matchHighlight: { color: '#ff0000', opacity: 1 } }, // ignored at v4
    };
    assert.deepEqual(hc.customColorsFromSaved(v4, 4), {
        dark: { matchHighlight: { color: '#111111', opacity: 10 } },
        light: { matchHighlight: { color: '#eeeeee', opacity: 100 } },
    });
    assert.deepEqual(hc.customColorsFromSaved({ sourceMapColorsByTheme: { light: {} } }, 4), { light: {} });
    // A v3 file: its changed colours are the dark theme's; light is untouched.
    assert.deepEqual(hc.customColorsFromSaved({ sourceMapColors: { variableHighlight: { color: '#00ff00', opacity: 20 } } }, 3),
        { dark: { variableHighlight: { color: '#00ff00', opacity: 20 } } });
    // A file from before #571 (no optionsVersion).
    assert.deepEqual(hc.customColorsFromSaved({ sourceMapColors: { groupHighlight: { color: '#ffa500', opacity: 15 } } }, 0), { dark: {} });
    assert.equal(hc.customColorsFromSaved({}, 4), null);
    assert.equal(hc.customColorsFromSaved(null, 4), null);
    assert.equal(hc.customColorsFromSaved({ sourceMapColorsByTheme: [] }, 4), null);
});

test('swatches blend over the theme they preview', () => {
    const t = hc.THEMES.light;
    const s = hc.swatchStyle({ color: '#000000', opacity: 50 }, t.background, 'matchHighlight', t.foreground);
    assert.equal(s.background, '#ffffff');
    assert.equal(s.blended, '#808080');
    assert.equal(s.foreground, t.foreground);
    assert.match(hc.swatchDescription('Match', { color: '#000000', opacity: 50 }, t.background), /#808080/);
});

test('the hover highlight has an outline, so it shows on any stack', () => {
    const rule = hc.sourceMapColorRules({ hoverHighlight: { color: '#6a6a6a', opacity: 40 } })[0];
    assert.match(rule.css, /box-shadow: inset 0 0 0 1px rgba\(106, 106, 106, 1\)/);
});

test('a file with sourceMapColorsByTheme but no optionsVersion is read as v4', () => {
    const file = { sourceMapColorsByTheme: { light: { matchHighlight: { color: '#123456', opacity: 30 } } } };
    assert.deepEqual(hc.customColorsFromSaved(file, 0), { light: { matchHighlight: { color: '#123456', opacity: 30 } } });
    assert.deepEqual(hc.customColorsFromSaved(file, undefined), { light: { matchHighlight: { color: '#123456', opacity: 30 } } });
    // With an older version stated, the old sourceMapColors still rule.
    assert.equal(hc.customColorsFromSaved(file, 3), null);
});

test('the light theme\'s output key colour is Monaco vs\'s JSON key colour', () => {
    // vs draws JSON keys (string.key.json) #a31515 and string values
    // (string.value.json) #0451a5; the group-name highlight is under keys.
    assert.equal(hc.THEMES.light.outputKey, '#a31515');
    assert.equal(hc.THEMES.dark.outputKey, '#9cdcfe');
});

test('decoration layers draw group < match < variable < hover', () => {
    const z = hc.DECORATION_Z;
    assert.ok(z.groupHighlight < z.matchHighlight, 'group under match');
    assert.ok(z.matchHighlight < z.variableHighlight, 'match under variable');
    assert.ok(z.variableHighlight < z.hoverHighlight, 'variable under hover');
    assert.ok(z.outputGroupHighlight < z.hoverHighlight, 'output group name under hover');
});

test('decoration layers are drawn under Monaco\'s find matches', () => {
    // Monaco 0.45.0 (editor/index.html loads it from the CDN) gives its
    // find matches zIndex 10 (findMatch) and the current one 13
    // (currentFindMatch), in vs/editor/contrib/find/browser/findDecorations:
    // a highlight at those or above hides what Ctrl/⌘F found. Pinned here,
    // so a Monaco upgrade rechecks them.
    const html = require('node:fs').readFileSync(require('node:path').join(__dirname, '../index.html'), 'utf8');
    assert.match(html, /monaco-editor@0\.45\.0\//, 'Monaco version changed: recheck its find-match zIndex values');
    const MONACO_FIND_MATCH_Z = 10;
    const MONACO_CURRENT_FIND_MATCH_Z = 13;
    for (const [key, z] of Object.entries(hc.DECORATION_Z)) {
        assert.ok(z > 0, `${key} (${z}) is above Monaco's own decorations without a zIndex`);
        assert.ok(z < MONACO_FIND_MATCH_Z && z < MONACO_CURRENT_FIND_MATCH_Z, `${key} (${z}) is not under Monaco's find matches`);
    }
});

test('every source-map decoration in monaco-config.js sets its zIndex from DECORATION_Z', () => {
    // Monaco sorts a line's decorations by zIndex, then class name: without
    // a zIndex, source-map-hover-highlight sorts before (under) the match
    // and variable highlights.
    const src = require('node:fs').readFileSync(require('node:path').join(__dirname, '../js/monaco-config.js'), 'utf8');
    const lines = src.split('\n');
    const owners = {
        'source-map-hover-highlight': 'hoverHighlight',
        'source-map-match-highlight': 'matchHighlight',
        'source-map-variable-highlight': 'variableHighlight',
        'source-map-clickable-key': 'outputGroupHighlight',
        'cls.band': 'groupHighlight',
        'cls.edge': 'groupHighlight',
    };
    let seen = 0;
    lines.forEach((line, i) => {
        const m = /^\s*className: '?([a-z.-]+)'?,/.exec(line);
        if (!m || !(m[1] in owners)) {
            return;
        }
        seen++;
        // The zIndex is in the same options object: within the next lines,
        // before it closes.
        const block = [];
        for (let j = i - 4; j < i + 8 && j < lines.length; j++) {
            block.push(lines[j]);
        }
        const want = `zIndex: decorationZ('${owners[m[1]]}')`;
        assert.ok(block.some(l => l.includes(want)), `monaco-config.js:${i + 1} ${m[1]} lacks ${want}`);
    });
    assert.ok(seen >= 7, `found ${seen} source-map decorations`);
});
