// The colour checks for the source-map highlight palettes (#573), shared by
// editor/test/palette.test.js and, run directly, the report of their
// numbers:
//   node editor/test/palette-check.js            (markdown tables)
// Text contrast is WCAG 2's; colours are compared in OKLab (a difference
// of about 0.02 is just noticeable), as seen and as the Machado et al.
// (2009) full-severity simulations of protanopia, deuteranopia and
// tritanopia show them.
'use strict';
const hc = require('../js/highlight-colors.js');
const editorTheme = require('../js/theme.js');

const rgb01 = hex => {
    const c = hc.hexToRgb(hex);
    return [c.r / 255, c.g / 255, c.b / 255];
};
const toHex = c => '#' + c.map(v => Math.round(Math.min(1, Math.max(0, v)) * 255).toString(16).padStart(2, '0')).join('');
const lin = v => (v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4));
const delin = v => (v <= 0.0031308 ? v * 12.92 : 1.055 * Math.pow(v, 1 / 2.4) - 0.055);

/** WCAG relative luminance of an sRGB colour (channels 0-1). */
function luminance(c) {
    const [r, g, b] = c.map(lin);
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

/** WCAG contrast ratio of two colours. */
function contrast(a, b) {
    const x = luminance(a);
    const y = luminance(b);
    return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

/** c at alpha a painted over bg, as the browser rounds it (8 bits). */
function over(c, a, bg) {
    return c.map((v, i) => Math.round((v * a + bg[i] * (1 - a)) * 255) / 255);
}

const MACHADO = {
    protanopia: [[0.152286, 1.052583, -0.204868], [0.114503, 0.786281, 0.099216], [-0.003882, -0.048116, 1.051998]],
    deuteranopia: [[0.367322, 0.860646, -0.227968], [0.280085, 0.672501, 0.047413], [-0.011820, 0.042940, 0.968881]],
    tritanopia: [[1.255528, -0.076749, -0.178779], [-0.078411, 0.930809, 0.147602], [0.004733, 0.691367, 0.303900]],
};
const VISIONS = ['normal', 'protanopia', 'deuteranopia', 'tritanopia'];

/** c as a person with the vision sees it. */
function simulate(c, vision) {
    const m = MACHADO[vision];
    if (!m) {
        return c;
    }
    const l = c.map(lin);
    return m.map(r => delin(Math.min(1, Math.max(0, r[0] * l[0] + r[1] * l[1] + r[2] * l[2]))));
}

function oklab(c) {
    const [r, g, b] = c.map(lin);
    const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
    const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
    const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
    return [
        0.2104542553 * l + 0.7936177850 * m - 0.0040720468 * s,
        1.9779984951 * l - 2.4285922050 * m + 0.4505937099 * s,
        0.0259040371 * l + 0.7827717662 * m - 0.8086757660 * s,
    ];
}

/** The OKLab distance between two colours as the vision sees them. */
function difference(a, b, vision = 'normal') {
    const x = oklab(simulate(a, vision));
    const y = oklab(simulate(b, vision));
    return Math.hypot(x[0] - y[0], x[1] - y[1], x[2] - y[2]);
}

/**
 * The input's highlights and stacks. A layer is a control and the factor
 * its opacity is drawn at (highlight-colors.js ruleCSS: the alternate group
 * band is at half). Layers are drawn in the editor's order, by
 * HighlightColors.DECORATION_Z (group band < match < variable < hover), not
 * in the order listed; bands nest, a child record's band (listed after)
 * on its parent's.
 */
const MONACO_HOVER = 'monacoHoverTint';
const STACKS = {
    'background': [],
    'group band': [['groupHighlight', 1]],
    'group band (alt)': [['groupHighlight', 0.5]],
    'match': [['matchHighlight', 1]],
    'variable': [['variableHighlight', 1]],
    'hover': [['hoverHighlight', 1]],
    'band + match': [['groupHighlight', 1], ['matchHighlight', 1]],
    'alt band + match': [['groupHighlight', 0.5], ['matchHighlight', 1]],
    'match + variable': [['matchHighlight', 1], ['variableHighlight', 1]],
    'band + match + variable': [['groupHighlight', 1], ['matchHighlight', 1], ['variableHighlight', 1]],
    'alt band + match + variable': [['groupHighlight', 0.5], ['matchHighlight', 1], ['variableHighlight', 1]],
    'band in band': [['groupHighlight', 1], ['groupHighlight', 1]],
    'alt band in band': [['groupHighlight', 1], ['groupHighlight', 0.5]],
    '3 bands + match + variable': [['groupHighlight', 1], ['groupHighlight', 1], ['groupHighlight', 1], ['matchHighlight', 1], ['variableHighlight', 1]],
    'band + hover': [['groupHighlight', 1], ['hoverHighlight', 1]],
    'match + hover': [['matchHighlight', 1], ['hoverHighlight', 1]],
    'band + match + hover': [['groupHighlight', 1], ['matchHighlight', 1], ['hoverHighlight', 1]],
    'band + match + variable + hover': [['groupHighlight', 1], ['matchHighlight', 1], ['variableHighlight', 1], ['hoverHighlight', 1]],
    '3 bands + match + variable + hover': [['groupHighlight', 1], ['groupHighlight', 1], ['groupHighlight', 1], ['matchHighlight', 1], ['variableHighlight', 1], ['hoverHighlight', 1]],
    // The pointer on an input match or variable (they have hover messages).
    'Monaco hover + 3 bands + match + variable': [[MONACO_HOVER, 1], ['groupHighlight', 1], ['groupHighlight', 1], ['groupHighlight', 1], ['matchHighlight', 1], ['variableHighlight', 1]],
};

/**
 * The output's group-name key (THEMES outputKey text) as drawn: alone,
 * and with the pointer on it (Monaco's hover tint, the group name and the
 * hover highlight).
 */
const OUTPUT_STACKS = {
    'group name': [['outputGroupHighlight', 1]],
    'group name (hovered)': [[MONACO_HOVER, 1], ['outputGroupHighlight', 1], ['hoverHighlight', 1]],
};

/**
 * The pairs that must look different: each highlight from the background
 * and the others, the two band shades, and each stack from the one it is
 * drawn on (a layer added must show).
 */
const DISTINCT = [
    ['background', 'group band'], ['background', 'group band (alt)'], ['group band', 'group band (alt)'],
    ['background', 'match'], ['background', 'variable'], ['background', 'hover'],
    ['group band', 'match'], ['group band (alt)', 'match'], ['group band', 'variable'], ['group band', 'hover'],
    ['match', 'variable'], ['match', 'hover'], ['variable', 'hover'],
    ['group band', 'band + match'], ['group band (alt)', 'alt band + match'], ['match', 'band + match'],
    ['band + match', 'band + match + variable'], ['match', 'match + variable'],
    ['group band', 'band in band'], ['group band', 'alt band in band'],
    ['group band', 'band + hover'], ['match', 'match + hover'], ['band + match', 'band + match + hover'],
    ['band + match + variable', 'band + match + variable + hover'],
];

/**
 * The colour layers draw over theme's background with colors (a palette),
 * painted in order of z (a control's zIndex; Array sort is stable, so
 * layers of one control keep their order).
 */
function stackColor(layers, colors, theme, z = hc.DECORATION_Z) {
    const t = hc.THEMES[theme];
    const bg = rgb01(t.background);
    // Monaco's hover tint has no zIndex: drawn under every highlight.
    const entry = key => (key === MONACO_HOVER ? t.monacoHoverTint : colors[key]);
    const zOf = key => (key === MONACO_HOVER ? 0 : z[key]);
    return [...layers]
        .sort((a, b) => zOf(a[0]) - zOf(b[0]))
        .reduce((acc, [key, f]) => over(rgb01(entry(key).color), Math.min(1, entry(key).opacity / 100 * f), acc), bg);
}

/** Every stack's colour (stackColor), by name. */
function stackColors(colors, theme, z = hc.DECORATION_Z) {
    const out = {};
    for (const [name, layers] of Object.entries(STACKS)) {
        out[name] = stackColor(layers, colors, theme, z);
    }
    return out;
}

/**
 * The palette's numbers in theme: each stack's colour and its text
 * contrast; each line marker's contrast against the gutter; the output's
 * group-name highlight, alone and hovered (OUTPUT_STACKS), under the JSON
 * key colour; each DISTINCT pair's difference per vision, the output's
 * (group name from background, hovered from not), and the line
 * markers'. z is the drawing order (stackColor).
 */
function check(colors, theme, { z = hc.DECORATION_Z } = {}) {
    const t = hc.THEMES[theme];
    const bg = rgb01(t.background);
    const fg = rgb01(t.foreground);
    const stacks = stackColors(colors, theme, z);
    const text = Object.entries(stacks).map(([name, c]) => ({ name, color: toHex(c), contrast: contrast(fg, c) }));
    const marker = key => over(rgb01(colors[key].color), colors[key].opacity / 100, bg);
    const gutter = ['matchedGutter', 'unmatchedGutter'].map(key => ({ key, color: toHex(marker(key)), contrast: contrast(marker(key), bg) }));
    const output = Object.entries(OUTPUT_STACKS).map(([name, layers]) => {
        const c = stackColor(layers, colors, theme, z);
        return { name, color: toHex(c), contrast: contrast(rgb01(t.outputKey), c) };
    });
    const pairs = DISTINCT.map(([a, b]) => {
        const d = {};
        VISIONS.forEach(v => { d[v] = difference(stacks[a], stacks[b], v); });
        return { a, b, ...d };
    });
    // The group name must show on the background, and the hover on it.
    const outputPairs = [['background', bg, output[0]], ['group name', rgb01(output[0].color), output[1]]].map(([a, ca, x]) => {
        const d = {};
        VISIONS.forEach(v => { d[v] = difference(ca, rgb01(x.color), v); });
        return { a: `output ${a}`, b: `output ${x.name}`, ...d };
    });
    const markers = {};
    VISIONS.forEach(v => { markers[v] = difference(marker('matchedGutter'), marker('unmatchedGutter'), v); });
    return { text, gutter, output, pairs, outputPairs, markers };
}

/**
 * Monaco 0.45's own find-match colours (editor.findMatchBackground, the
 * current match; editor.findMatchHighlightBackground, the others) in vs
 * and vs-dark, before the gottp themes set them (#573 fix round 3).
 */
const MONACO_FIND_DEFAULTS = Object.freeze({
    light: Object.freeze({ current: '#a8ac94', other: '#ea5c0055' }),
    dark: Object.freeze({ current: '#515c6a', other: '#ea5c0055' }),
});

/** The theme's find-match colours (js/theme.js MONACO_THEMES). */
function findColors(theme) {
    const c = editorTheme.MONACO_THEMES[theme].colors;
    return { current: c['editor.findMatchBackground'], other: c['editor.findMatchHighlightBackground'] };
}

/**
 * The text colours that can sit on a find match in theme, by name: the
 * editor's text (the input), the TTP tokens (the template) and the JSON
 * tokens (the output), the bracket-pair colours. The gottp Monaco theme's
 * own colours (js/theme.js) where it sets them, else Monaco's vs/vs-dark.
 */
const MONACO_BASE_TEXT = Object.freeze({
    light: Object.freeze({
        'JSON string': '#0451a5', 'JSON number': '#098658', 'JSON keyword': '#0000ff',
        'bracket 1': '#0431fa', 'bracket 2': '#319331', 'bracket 3': '#7b3814', 'unexpected bracket': '#ff1212cc',
    }),
    dark: Object.freeze({
        'JSON string': '#ce9178', 'JSON number': '#b5cea8', 'JSON keyword': '#569cd6',
        'bracket 1': '#ffd700', 'bracket 2': '#da70d6', 'bracket 3': '#179fff', 'unexpected bracket': '#ff1212cc',
    }),
});
function findText(theme) {
    const def = editorTheme.MONACO_THEMES[theme];
    const t = hc.THEMES[theme];
    const out = { 'editor text': t.foreground, 'output key': t.outputKey, ...MONACO_BASE_TEXT[theme] };
    for (const r of def.rules) {
        const name = r.token === 'number.json' ? 'JSON number' : r.token;
        out[name] = '#' + r.foreground;
    }
    const brackets = { foreground1: 'bracket 1', foreground2: 'bracket 2', foreground3: 'bracket 3', 'unexpectedBracket.foreground': 'unexpected bracket' };
    for (const [k, name] of Object.entries(brackets)) {
        const own = def.colors[`editorBracketHighlight.${k}`];
        if (own) {
            out[name] = own;
        }
    }
    return out;
}

/** "#rrggbb" or "#rrggbbaa" as an sRGB colour and its alpha. */
function parseColor(hex) {
    const m = /^#([0-9a-f]{6})([0-9a-f]{2})?$/i.exec(hex);
    return { c: rgb01('#' + m[1]), a: m[2] ? parseInt(m[2], 16) / 255 : 1 };
}

/**
 * The find matches' numbers in theme with the palette colors: each match
 * (the current one, the others) as drawn on every input and output stack
 * and the background; its lowest text contrast (every findText colour, a
 * translucent one over the match); and its smallest difference, per
 * vision, from any stack (a match sits next to any of them). And the
 * current match's difference from the others drawn on the same stack.
 * find is {current, other} (findColors by default).
 */
function checkFind(colors, theme, { colors: find = findColors(theme), z = hc.DECORATION_Z } = {}) {
    const stacks = { ...stackColors(colors, theme, z) };
    for (const [name, layers] of Object.entries(OUTPUT_STACKS)) {
        stacks[`output ${name}`] = stackColor(layers, colors, theme, z);
    }
    const text = findText(theme);
    const drawnOn = (hex) => {
        const f = parseColor(hex);
        const out = {};
        for (const [name, s] of Object.entries(stacks)) {
            out[name] = over(f.c, f.a, s);
        }
        return out;
    };
    const matches = [['current find match', find.current], ['other find matches', find.other]].map(([name, hex]) => {
        const drawn = drawnOn(hex);
        // An opaque match looks the same on every stack: say "on" only
        // for a translucent one.
        const opaque = parseColor(hex).a === 1;
        const on_ = on => (opaque ? '' : ` on ${on}`);
        let contrastMin = Infinity;
        let worstText = '';
        let worstOn = '';
        for (const [on, d] of Object.entries(drawn)) {
            for (const [tn, th] of Object.entries(text)) {
                const tc = parseColor(th);
                const r = contrast(over(tc.c, tc.a, d), d);
                if (r < contrastMin) {
                    contrastMin = r;
                    worstText = `${tn} ${th}${on_(on)}`;
                    worstOn = on;
                }
            }
        }
        const nearest = {};
        const nearestStack = {};
        for (const v of VISIONS) {
            nearest[v] = Infinity;
            for (const [on, d] of Object.entries(drawn)) {
                for (const [sn, s] of Object.entries(stacks)) {
                    const x = difference(d, s, v);
                    if (x < nearest[v]) {
                        nearest[v] = x;
                        nearestStack[v] = opaque || sn === on ? sn : `${sn} (match on ${on})`;
                    }
                }
            }
        }
        return { name, color: hex, drawnOnWorst: toHex(drawn[worstOn]), contrast: contrastMin, worstText, nearest, nearestStack };
    });
    const cur = drawnOn(find.current);
    const oth = drawnOn(find.other);
    const currentVsOther = {};
    for (const v of VISIONS) {
        currentVsOther[v] = Math.min(...Object.keys(stacks).map(n => difference(cur[n], oth[n], v)));
    }
    return { matches, currentVsOther };
}

/** check's numbers as markdown, for the PR and the docs. */
function report(colors, theme) {
    const r = check(colors, theme);
    const t = hc.THEMES[theme];
    const lines = [`### ${theme} (background ${t.background}, text ${t.foreground})`, ''];
    lines.push('| Highlight or stack | Drawn as | Text contrast |', '|---|---|---|');
    r.text.forEach(x => lines.push(`| ${x.name} | \`${x.color}\` | ${x.contrast.toFixed(2)}:1 |`));
    r.output.forEach(x => lines.push(`| output ${x.name} (key text ${t.outputKey}) | \`${x.color}\` | ${x.contrast.toFixed(2)}:1 |`));
    lines.push('', '| Line marker | Drawn as | Contrast with gutter |', '|---|---|---|');
    r.gutter.forEach(x => lines.push(`| ${x.key} | \`${x.color}\` | ${x.contrast.toFixed(2)}:1 |`));
    lines.push('', '| Must differ (OKLab ΔE) | normal | protanopia | deuteranopia | tritanopia |', '|---|---|---|---|---|');
    [...r.pairs, ...r.outputPairs].forEach(p => lines.push(`| ${p.a} / ${p.b} | ${VISIONS.map(v => p[v].toFixed(3)).join(' | ')} |`));
    lines.push(`| matched / unmatched marker | ${VISIONS.map(v => r.markers[v].toFixed(3)).join(' | ')} |`);
    const f = checkFind(colors, theme);
    lines.push('', '| Find match (Ctrl/⌘F) | Colour | Lowest text contrast |', '|---|---|---|');
    f.matches.forEach(m => lines.push(`| ${m.name} | \`${m.color}\` | ${m.contrast.toFixed(2)}:1 (${m.worstText}) |`));
    lines.push('', '| Find match must differ (OKLab ΔE) | normal | protanopia | deuteranopia | tritanopia |', '|---|---|---|---|---|');
    f.matches.forEach(m => lines.push(`| ${m.name} / nearest stack (${m.nearestStack.normal}) | ${VISIONS.map(v => m.nearest[v].toFixed(3)).join(' | ')} |`));
    lines.push(`| current / other find match | ${VISIONS.map(v => f.currentVsOther[v].toFixed(3)).join(' | ')} |`);
    return lines.join('\n');
}

module.exports = { rgb01, toHex, contrast, over, simulate, difference, VISIONS, STACKS, OUTPUT_STACKS, MONACO_HOVER, DISTINCT, stackColor, stackColors, check, report, MONACO_FIND_DEFAULTS, findColors, findText, checkFind };

if (require.main === module) {
    for (const theme of hc.THEME_NAMES) {
        console.log(report(hc.DEFAULT_PALETTES[theme], theme));
        console.log('');
    }
}
