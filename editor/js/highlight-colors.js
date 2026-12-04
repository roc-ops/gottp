/**
 * Source-map highlight colours (Settings → Debug → Input/Output Highlights)
 * and the input's group-range highlight (#569).
 *
 * Each colour control (a key of sourceMapColors) owns the CSS classes in
 * CONTROL_CLASSES and writes them in a <style> element of its own,
 * "source-map-<key>-style", so a control never changes, or removes, another
 * control's rule.
 *
 * Group Highlight draws a whole-line background over the line range of each
 * group match in the input: the lines from a record's first matched line to
 * its last, unmatched lines between them included. A record is the matches
 * that share a ResultPath (in one child template). To keep the ranges
 * readable:
 *   - Neighbouring records of the same group alternate between the colour at
 *     its opacity and at half of it (source-map-group-highlight-alt), and
 *     each record's first line has a thin top edge in the colour
 *     (source-map-group-highlight-start), so where one record ends and the
 *     next begins shows even between groups.
 *   - Nested groups stack: a child record's range lies inside its parent's,
 *     so its lines carry both tints and read darker the deeper they are.
 * Group ranges are drawn under match and variable highlights (Monaco paints
 * whole-line decorations before the others on a line).
 *
 * Loaded as a plain script in the editor (globals) and as a CommonJS module
 * by editor/test/highlight-colors.test.js.
 */
(function (root) {
    'use strict';

    /** The background of the editor's theme (vs-dark), which swatches blend over. */
    const EDITOR_BACKGROUND = '#1e1e1e';
    /** The theme's default text colour, for the swatches' sample text. */
    const EDITOR_FOREGROUND = '#d4d4d4';

    /** The colours (and opacities, 0–100) a new editor starts with. */
    const DEFAULT_SOURCE_MAP_COLORS = Object.freeze({
        // Input highlights
        matchedGutter: Object.freeze({ color: '#89d185', opacity: 90 }),
        unmatchedGutter: Object.freeze({ color: '#f48771', opacity: 90 }),
        groupHighlight: Object.freeze({ color: '#c586c0', opacity: 14 }),
        matchHighlight: Object.freeze({ color: '#ffa500', opacity: 15 }),
        variableHighlight: Object.freeze({ color: '#007acc', opacity: 20 }),
        hoverHighlight: Object.freeze({ color: '#007acc', opacity: 25 }),
        // Output highlights
        outputGroupHighlight: Object.freeze({ color: '#ffa500', opacity: 15 }),
    });

    /**
     * groupHighlight's value before #569, which every save wrote and which
     * was drawn on match highlights, never on groups.
     */
    const OLD_GROUP_HIGHLIGHT = { color: '#ffa500', opacity: 15 };

    /** The classes each control styles, and only it. */
    const CONTROL_CLASSES = Object.freeze({
        matchedGutter: ['source-map-matched-gutter'],
        unmatchedGutter: ['source-map-unmatched-gutter'],
        groupHighlight: ['source-map-group-highlight', 'source-map-group-highlight-alt', 'source-map-group-highlight-start'],
        matchHighlight: ['source-map-match-highlight'],
        variableHighlight: ['source-map-variable-highlight'],
        hoverHighlight: ['source-map-hover-highlight'],
        outputGroupHighlight: ['source-map-clickable-key'],
    });

    /** "#rrggbb" as {r, g, b}, or null. */
    function hexToRgb(hex) {
        const m = /^#?([a-f\d]{2})([a-f\d]{2})([a-f\d]{2})$/i.exec(String(hex || ''));
        return m ? { r: parseInt(m[1], 16), g: parseInt(m[2], 16), b: parseInt(m[3], 16) } : null;
    }

    /** An opacity percentage as an alpha in [0, 1]. */
    function alpha(opacity, factor = 1) {
        const o = Number(opacity);
        const a = (Number.isFinite(o) ? o : 0) / 100 * factor;
        return Math.round(Math.min(1, Math.max(0, a)) * 1000) / 1000;
    }

    function rgba(rgb, a) {
        return `rgba(${rgb.r}, ${rgb.g}, ${rgb.b}, ${a})`;
    }

    /**
     * The colour drawn when hex at opacity (0–100) is painted over bg:
     * "#rrggbb", or null when either isn't a colour.
     */
    function blendOver(hex, opacity, bg = EDITOR_BACKGROUND) {
        const c = hexToRgb(hex);
        const b = hexToRgb(bg);
        if (!c || !b) {
            return null;
        }
        const a = alpha(opacity);
        const ch = k => Math.round(c[k] * a + b[k] * (1 - a)).toString(16).padStart(2, '0');
        return `#${ch('r')}${ch('g')}${ch('b')}`;
    }

    /**
     * How a control's swatch previews its colour: the editor's background
     * with the colour at its opacity over it (overlay), the result
     * (blended) and the sample text's colour.
     */
    function swatchStyle(entry, bg = EDITOR_BACKGROUND) {
        const rgb = hexToRgb(entry && entry.color);
        return {
            background: bg,
            overlay: rgb ? rgba(rgb, alpha(entry.opacity)) : 'transparent',
            blended: rgb ? blendOver(entry.color, entry.opacity, bg) : bg,
            foreground: EDITOR_FOREGROUND,
        };
    }

    /** The CSS for one control, or null when its colour isn't #rrggbb. */
    function ruleCSS(key, entry) {
        const rgb = hexToRgb(entry && entry.color);
        if (!rgb) {
            return null;
        }
        const o = entry.opacity;
        const bg = f => `background-color: ${rgba(rgb, alpha(o, f))} !important;`;
        switch (key) {
            case 'matchedGutter':
            case 'unmatchedGutter': {
                const cls = CONTROL_CLASSES[key][0];
                return `.monaco-editor .monaco-glyph-margin .${cls},
.monaco-editor .${cls},
.monaco-editor [class*="${cls}"] { ${bg(1)} }`;
            }
            case 'groupHighlight':
                return `.monaco-editor .source-map-group-highlight { ${bg(1)} }
.monaco-editor .source-map-group-highlight-alt { ${bg(0.5)} }
.monaco-editor .source-map-group-highlight-start { box-shadow: inset 0 1px 0 ${rgba(rgb, alpha(o, 4))} !important; }`;
            case 'matchHighlight':
                return `.monaco-editor .source-map-match-highlight { ${bg(1)} }`;
            case 'variableHighlight':
                return `.monaco-editor .source-map-variable-highlight { ${bg(1)} border-bottom: 1px solid ${rgba(rgb, alpha(o, 2))} !important; }`;
            case 'hoverHighlight':
                return `.monaco-editor .source-map-hover-highlight { ${bg(1)} }`;
            case 'outputGroupHighlight':
                return `.monaco-editor .source-map-clickable-key { ${bg(1)} border-bottom: 1px dashed ${rgba(rgb, alpha(o, 2))} !important; }
.monaco-editor .source-map-clickable-key:hover { ${bg(1.5)} border-bottom: 2px solid ${rgba(rgb, alpha(o, 2.8))} !important; }`;
            default:
                return null;
        }
    }

    /** The <style> element id of a control's rule. */
    function styleId(key) {
        return `source-map-${key}-style`;
    }

    /**
     * The CSS rules for colors: one {key, id, css} per control whose colour
     * is #rrggbb, in CONTROL_CLASSES order.
     */
    function sourceMapColorRules(colors) {
        const out = [];
        for (const key of Object.keys(CONTROL_CLASSES)) {
            const css = ruleCSS(key, colors && colors[key]);
            if (css) {
                out.push({ key, id: styleId(key), css });
            }
        }
        return out;
    }

    /**
     * Writes colors' rules into doc's head, each in its own <style>,
     * replacing the one it wrote before. A control whose colour isn't
     * #rrggbb keeps the rule it had.
     */
    function applySourceMapColorRules(doc, colors) {
        for (const rule of sourceMapColorRules(colors)) {
            let el = doc.getElementById(rule.id);
            if (!el) {
                el = doc.createElement('style');
                el.id = rule.id;
                doc.head.appendChild(el);
            }
            el.textContent = rule.css;
        }
    }

    function sameColor(a, b) {
        return !!a && !!b && String(a.color).toLowerCase() === b.color.toLowerCase() && a.opacity === b.opacity;
    }

    /**
     * current with saved's well-formed colours (#rrggbb, a numeric
     * opacity) for the known keys. A saved Group
     * Highlight equal to its pre-#569 default (orange at 15%, which was drawn
     * on match highlights and never on groups) gives the new default, so
     * group ranges and matches don't share a colour.
     */
    function mergeSourceMapColors(current, saved) {
        const out = {};
        for (const key of Object.keys(DEFAULT_SOURCE_MAP_COLORS)) {
            const c = (current && current[key]) || DEFAULT_SOURCE_MAP_COLORS[key];
            out[key] = { color: c.color, opacity: c.opacity };
        }
        if (saved && typeof saved === 'object') {
            for (const key of Object.keys(DEFAULT_SOURCE_MAP_COLORS)) {
                const v = saved[key];
                if (!v || typeof v !== 'object' || !hexToRgb(v.color) || typeof v.opacity !== 'number' || !Number.isFinite(v.opacity)) {
                    continue; // not a colour the controls can show
                }
                if (key === 'groupHighlight' && sameColor(v, OLD_GROUP_HIGHLIGHT)) {
                    const d = DEFAULT_SOURCE_MAP_COLORS.groupHighlight;
                    out[key] = { color: d.color, opacity: d.opacity };
                    continue;
                }
                out[key] = { color: v.color, opacity: v.opacity };
            }
        }
        return out;
    }

    /**
     * The whole-line ranges Group Highlight draws over an input
     * (InputSourceMap): one per group match (the matches that share a
     * ResultPath, or the group name when it has none, in one child
     * template), from its first matched line to its last, 1-based, clipped
     * to lineCount. In order of start line, an enclosing range before the
     * ranges inside it. alt is true for every other range of the same group,
     * in line order.
     * @returns {Array<{startLine: number, endLine: number, groupName: string, resultPath: string, alt: boolean}>}
     */
    function sourceMapGroupRanges(inputSourceMap, lineCount) {
        if (!inputSourceMap || !Array.isArray(inputSourceMap.Lines)) {
            return [];
        }
        const byKey = new Map();
        inputSourceMap.Lines.forEach((lm, i) => {
            if (!lm || !Array.isArray(lm.Matches)) {
                return;
            }
            const line = (typeof lm.LineNumber === 'number' ? lm.LineNumber : i) + 1;
            if (line < 1) {
                return;
            }
            for (const match of lm.Matches) {
                if (!match) {
                    continue;
                }
                const groupName = match.GroupName || '';
                const resultPath = match.ResultPath || '';
                const tpl = `${match.TemplateIndex || 0}\u0000${match.Template || ''}`;
                const key = `${tpl}\u0000${resultPath || `\u0000${groupName}`}`;
                const r = byKey.get(key);
                if (r) {
                    r.startLine = Math.min(r.startLine, line);
                    r.endLine = Math.max(r.endLine, line);
                } else {
                    byKey.set(key, { startLine: line, endLine: line, groupName, resultPath, family: `${tpl}\u0000${groupName}` });
                }
            }
        });
        const ranges = [...byKey.values()]
            .filter(r => r.startLine <= lineCount)
            .map(r => ({ ...r, endLine: Math.min(r.endLine, lineCount) }))
            .sort((a, b) => a.startLine - b.startLine || b.endLine - a.endLine);
        const seen = new Map();
        return ranges.map(r => {
            const n = seen.get(r.family) || 0;
            seen.set(r.family, n + 1);
            return { startLine: r.startLine, endLine: r.endLine, groupName: r.groupName, resultPath: r.resultPath, alt: n % 2 === 1 };
        });
    }

    const api = {
        EDITOR_BACKGROUND,
        EDITOR_FOREGROUND,
        DEFAULT_SOURCE_MAP_COLORS,
        CONTROL_CLASSES,
        hexToRgb,
        blendOver,
        swatchStyle,
        sourceMapColorRules,
        applySourceMapColorRules,
        mergeSourceMapColors,
        sourceMapGroupRanges,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.HighlightColors = api;
    }
})(typeof window !== 'undefined' ? window : this);
