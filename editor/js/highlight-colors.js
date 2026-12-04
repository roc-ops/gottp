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
 * group match in the input (sourceMapGroupRanges): a record's lines and its
 * descendants', from the first to the last, unmatched lines between them
 * included, broken around other groups' records that overlap it. A record
 * is the matches that share a ResultPath (in one child template). To keep
 * the ranges readable:
 *   - Sibling records (under one parent record) alternate between the colour
 *     at its opacity and at half of it (source-map-group-highlight-alt), and
 *     each record's first line has a thin top edge in the colour
 *     (source-map-group-highlight-start), each later piece of a broken
 *     record a dashed one (source-map-group-highlight-cont), so where one
 *     piece ends and the next begins shows even between groups.
 *   - Nested groups stack: a child record's range lies inside its parent's,
 *     so its lines carry both tints and read darker the deeper they are.
 * Group ranges are drawn under match and variable highlights (Monaco paints
 * whole-line decorations before the others on a line), and the hover over
 * all of them (DECORATION_Z).
 *
 * Loaded as a plain script in the editor (globals) and as a CommonJS module
 * by editor/test/highlight-colors.test.js.
 */
(function (root) {
    'use strict';

    /**
     * Each editor theme's colours the highlights are drawn over and tuned
     * for (#573): the editor's background (the gutter's too), its default
     * text, and the output's JSON key colour (Monaco's string.key.json:
     * #9cdcfe in vs-dark, #a31515 in vs; #0451a5 is vs's string values), on
     * which the output's Group Name Highlight is drawn. js/theme.js gives
     * Monaco the same background and text. monacoHoverTint is the tint
     * Monaco draws under a hovered decoration with a hover message (its
     * editor.hoverHighlightBackground: #264f7840 in vs-dark, #add6ff26 in
     * vs, which the gottp themes keep), under every highlight: a hovered
     * output group name is that tint, the group name and the hover.
     */
    const THEMES = Object.freeze({
        dark: Object.freeze({
            background: '#1e1e1e', foreground: '#d4d4d4', outputKey: '#9cdcfe',
            monacoHoverTint: Object.freeze({ color: '#264f78', opacity: 64 / 255 * 100 }),
        }),
        light: Object.freeze({
            background: '#ffffff', foreground: '#1f1f1f', outputKey: '#a31515',
            monacoHoverTint: Object.freeze({ color: '#add6ff', opacity: 38 / 255 * 100 }),
        }),
    });
    const THEME_NAMES = Object.freeze(['dark', 'light']);

    /** The dark theme's background and text (the swatches' defaults). */
    const EDITOR_BACKGROUND = THEMES.dark.background;
    const EDITOR_FOREGROUND = THEMES.dark.foreground;

    /** theme when it is a theme's name, else "dark". */
    function themeName(theme) {
        return THEME_NAMES.includes(theme) ? theme : 'dark';
    }

    const entry = (color, opacity) => Object.freeze({ color, opacity });

    /**
     * Each theme's highlight palette (#573): the colours (and opacities,
     * 0-100) an editor starts with in that theme. Chosen so that, over the
     * theme's background, every highlight and every stack of them (group
     * bands nested three deep, under a match, a variable and the hover)
     * keeps the theme's text at 4.5:1 or more, the line markers are 3:1 or
     * more against the gutter, and each highlight differs from the others
     * and from what it is stacked on, also under deuteranopia, protanopia
     * and tritanopia simulation. editor/test/palette.test.js checks this;
     * `node editor/test/palette-check.js` prints the numbers.
     *   - Line markers: teal for matched, red for unmatched (not green and
     *     red, which deuteranopia merges).
     *   - Group bands violet, matches amber, variables blue, the hover a
     *     neutral grey with an outline; the output's group names amber, as
     *     the matches they lead to, and their key text keeps 4.5:1 hovered
     *     too (Monaco's hover tint, the group name and the hover: in light,
     *     a paler amber and a lighter hover than the input's stacks need).
     * Dark tints are deep colours at a high opacity, so a stack darkens
     * rather than lightens under the light text.
     */
    const DEFAULT_PALETTES = Object.freeze({
        dark: Object.freeze({
            // Input highlights
            matchedGutter: entry('#4ec9b0', 90),
            unmatchedGutter: entry('#f14c4c', 90),
            groupHighlight: entry('#8a5cc9', 45),
            matchHighlight: entry('#7a4e00', 60),
            variableHighlight: entry('#0b4f9e', 45),
            hoverHighlight: entry('#6a6a6a', 40),
            // Output highlights
            outputGroupHighlight: entry('#7a4e00', 60),
        }),
        light: Object.freeze({
            matchedGutter: entry('#1b7c83', 90),
            unmatchedGutter: entry('#d1242f', 90),
            groupHighlight: entry('#6639ba', 40),
            matchHighlight: entry('#e3b341', 60),
            variableHighlight: entry('#54aeff', 35),
            hoverHighlight: entry('#6e7781', 30),
            outputGroupHighlight: entry('#f2cc60', 30),
        }),
    });

    /** The dark theme's palette: the controls' keys, in order. */
    const DEFAULT_SOURCE_MAP_COLORS = DEFAULT_PALETTES.dark;

    /**
     * The defaults before #573 (OPTIONS_VERSION 3), which every save wrote
     * whether or not the person changed them: a saved colour equal to one
     * of these is the old default, not a choice, and gives the new palette.
     */
    const V3_DEFAULTS = Object.freeze({
        matchedGutter: entry('#89d185', 90),
        unmatchedGutter: entry('#f48771', 90),
        groupHighlight: entry('#c586c0', 14),
        matchHighlight: entry('#ffa500', 15),
        variableHighlight: entry('#007acc', 20),
        hoverHighlight: entry('#007acc', 25),
        outputGroupHighlight: entry('#ffa500', 15),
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
        groupHighlight: ['source-map-group-highlight', 'source-map-group-highlight-alt', 'source-map-group-highlight-start', 'source-map-group-highlight-cont'],
        matchHighlight: ['source-map-match-highlight'],
        variableHighlight: ['source-map-variable-highlight'],
        hoverHighlight: ['source-map-hover-highlight'],
        outputGroupHighlight: ['source-map-clickable-key'],
    });

    /**
     * The zIndex each control's decorations are given (monaco-config.js
     * decorationZ), so they are drawn group band < match < variable <
     * hover. Monaco draws a line's decorations in order of zIndex, then of
     * class name (whole-line ones first): with none, the hover
     * (source-map-hover-highlight) sorted before, so under, the match and
     * variable highlights. The output's group-name keys are under its
     * hover too. All are under Monaco's find matches (zIndex 10, the
     * current one 13), so what Ctrl/⌘F finds shows on any highlight, and
     * over Monaco's decorations without one, such as its hover tint
     * (hoverHighlight). editor/test/palette-check.js stacks layers in this
     * order.
     */
    const DECORATION_Z = Object.freeze({
        groupHighlight: 1,
        matchHighlight: 2,
        outputGroupHighlight: 2,
        variableHighlight: 3,
        hoverHighlight: 4,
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

    /** The controls drawn as a bar in the gutter rather than a text background. */
    const GUTTER_CONTROLS = Object.freeze(['matchedGutter', 'unmatchedGutter']);

    /**
     * How a control's swatch previews its colour: the editor's background
     * with the colour at its opacity over it (overlay), the result
     * (blended) and the sample text's colour. kind is "gutter" for the line
     * markers (the overlay is a bar at the swatch's left edge, as in the
     * editor's gutter) and "fill" for the rest (the overlay fills it).
     * bg and fg are the current theme's background and text (THEMES).
     */
    function swatchStyle(entry, bg = EDITOR_BACKGROUND, key = '', fg = EDITOR_FOREGROUND) {
        const rgb = hexToRgb(entry && entry.color);
        return {
            kind: GUTTER_CONTROLS.includes(key) ? 'gutter' : 'fill',
            background: bg,
            overlay: rgb ? rgba(rgb, alpha(entry.opacity)) : 'transparent',
            blended: rgb ? blendOver(entry.color, entry.opacity, bg) : bg,
            foreground: fg,
        };
    }

    /** A swatch's text for screen readers: the colour it is drawn as. */
    function swatchDescription(name, entry, bg = EDITOR_BACKGROUND) {
        const blended = blendOver(entry && entry.color, entry && entry.opacity, bg) || bg;
        return `${name} preview: drawn as ${blended} on the editor background`;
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
.monaco-editor .source-map-group-highlight-start { box-shadow: inset 0 1px 0 ${rgba(rgb, alpha(o, 4))} !important; }
.monaco-editor .source-map-group-highlight-cont { background: repeating-linear-gradient(90deg, ${rgba(rgb, alpha(o, 4))} 0 4px, transparent 4px 8px) top left / 100% 1px no-repeat !important; }`;
            case 'matchHighlight':
                return `.monaco-editor .source-map-match-highlight { ${bg(1)} }`;
            case 'variableHighlight':
                return `.monaco-editor .source-map-variable-highlight { ${bg(1)} border-bottom: 1px solid ${rgba(rgb, alpha(o, 2))} !important; }`;
            case 'hoverHighlight':
                // An outline as well, so the hover shows on any stack.
                return `.monaco-editor .source-map-hover-highlight { ${bg(1)} box-shadow: inset 0 0 0 1px ${rgba(rgb, alpha(o, 2.5))} !important; }`;
            case 'outputGroupHighlight':
                // No :hover rule: the pointer is over the text, never the
                // decoration; the hover highlight shows the hovered key.
                return `.monaco-editor .source-map-clickable-key { ${bg(1)} border-bottom: 1px dashed ${rgba(rgb, alpha(o, 2))} !important; }`;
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
     * current with saved's well-formed colours (#rrggbb, a numeric opacity,
     * clamped to 0–100) for the known keys. With migrateOldGroupDefault
     * (the default: saved options from before OPTIONS_VERSION 3, and config
     * and workspace files without an optionsVersion), a saved Group Highlight
     * equal to its pre-#569 default (orange at 15%, which was drawn on match
     * highlights and never on groups) gives the new default, so group ranges
     * and matches don't share a colour. Options and files saved at version 3
     * or later pass false: orange at 15% is then a choice, and kept.
     */
    function mergeSourceMapColors(current, saved, { migrateOldGroupDefault = true } = {}) {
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
                if (migrateOldGroupDefault && key === 'groupHighlight' && sameColor(v, OLD_GROUP_HIGHLIGHT)) {
                    const d = DEFAULT_SOURCE_MAP_COLORS.groupHighlight;
                    out[key] = { color: d.color, opacity: d.opacity };
                    continue;
                }
                out[key] = { color: v.color, opacity: Math.min(100, Math.max(0, v.opacity)) };
            }
        }
        return out;
    }

    /**
     * saved's well-formed colours for the known keys ({color: "#rrggbb",
     * opacity clamped to 0-100}), and only those; {} for anything else.
     */
    function sanitizeColors(saved) {
        const out = {};
        if (!saved || typeof saved !== 'object' || Array.isArray(saved)) {
            return out;
        }
        for (const key of Object.keys(DEFAULT_SOURCE_MAP_COLORS)) {
            const v = saved[key];
            if (v && typeof v === 'object' && hexToRgb(v.color) && typeof v.opacity === 'number' && Number.isFinite(v.opacity)) {
                out[key] = { color: v.color, opacity: Math.min(100, Math.max(0, v.opacity)) };
            }
        }
        return out;
    }

    /**
     * The colours drawn in theme: its palette (DEFAULT_PALETTES) with the
     * person's custom colours for that theme (custom[theme], as
     * customColorsFromSaved gives) over it. Another theme's custom colours
     * never apply.
     */
    function effectiveColors(custom, theme) {
        const t = themeName(theme);
        return mergeSourceMapColors(DEFAULT_PALETTES[t], custom && custom[t], { migrateOldGroupDefault: false });
    }

    /**
     * The custom colours in a set saved before #573 (sourceMapColors at
     * OPTIONS_VERSION version, 0 for none): the dark theme's, the only one
     * there was. A colour equal to its old default (V3_DEFAULTS; for
     * groupHighlight before version 3, also orange at 15%, see
     * mergeSourceMapColors) is no choice, so the new palette replaces it.
     */
    function migrateLegacyColors(saved, version) {
        const out = {};
        const colors = sanitizeColors(saved);
        for (const [key, v] of Object.entries(colors)) {
            if (sameColor(v, V3_DEFAULTS[key])) {
                continue;
            }
            if (version < 3 && key === 'groupHighlight' && sameColor(v, OLD_GROUP_HIGHLIGHT)) {
                continue;
            }
            out[key] = v;
        }
        return out;
    }

    /**
     * The custom colours, by theme, in saved options or a config or
     * workspace file written at OPTIONS_VERSION version: from
     * sourceMapColorsByTheme ({dark, light}) at version 4 or later (or no
     * version, when the source has it), else
     * from the old sourceMapColors, which become the dark theme's
     * (migrateLegacyColors). Only the themes the source carries are in the
     * result, so a caller can keep its other themes' colours; null when it
     * carries none.
     * @returns {{dark?: object, light?: object}|null}
     */
    function customColorsFromSaved(source, version) {
        if (!source || typeof source !== 'object') {
            return null;
        }
        const v = typeof version === 'number' && Number.isFinite(version) ? version : 0;
        const byTheme = source.sourceMapColorsByTheme;
        // A file with no optionsVersion that carries sourceMapColorsByTheme
        // (written by hand, or by a tool that left the version out) is read
        // as v4: only v4 writes per-theme colours.
        if ((v >= 4 || v === 0) && byTheme && typeof byTheme === 'object' && !Array.isArray(byTheme)) {
            const out = {};
            for (const t of THEME_NAMES) {
                if (byTheme[t] && typeof byTheme[t] === 'object' && !Array.isArray(byTheme[t])) {
                    out[t] = sanitizeColors(byTheme[t]);
                }
            }
            return Object.keys(out).length ? out : null;
        }
        if (source.sourceMapColors && typeof source.sourceMapColors === 'object' && !Array.isArray(source.sourceMapColors)) {
            return { dark: migrateLegacyColors(source.sourceMapColors, v) };
        }
        return null;
    }

    /**
     * The whole-line segments Group Highlight draws over an input
     * (InputSourceMap), 1-based and clipped to lineCount. A record is the
     * matches that share a ResultPath (or the group name when they have
     * none) in one child template.
     *   - A record's range runs from its first line to its last, over its
     *     own lines and its descendants' (records whose ResultPath starts
     *     with its path and "." or "["), unmatched lines between included.
     *   - Other records of the same template that are neither its
     *     descendants nor its ancestors break it, both ways: a line matched
     *     by a record (or its descendants) belongs only to that record and
     *     its ancestors. An unmatched line belongs to the innermost range
     *     it lies in and that record's ancestors; so does a line of one
     *     record (with its ancestors) when that innermost range is one of
     *     its descendants', so a parent's line between a child's lines
     *     doesn't break the child, and goes to only one of its children
     *     when their ranges interleave. The innermost range is the one
     *     starting last; of two starting on one line, the shorter, then the
     *     deeper; of unrelated records with one span, the one matched first
     *     in the input (by line, then the line's order of matches). A line
     *     matched by one record (or none) so carries at most one band per
     *     level of nesting.
     *     What a record keeps is drawn as separate segments of it.
     *   - alt alternates between the records under one parent record (the
     *     nearest ancestor present; top-level records share one), in order
     *     of their first line. A record's segments share its alt; first is
     *     true only on its first segment (groupRangeClasses gives the rest
     *     an edge of their own).
     * In order of start line, an enclosing segment before those inside it.
     * Time is about n log n in the lines drawn, however records interleave.
     * @returns {Array<{startLine: number, endLine: number, groupName: string, resultPath: string, alt: boolean, first: boolean}>}
     */
    function sourceMapGroupRanges(inputSourceMap, lineCount) {
        if (!inputSourceMap || !Array.isArray(inputSourceMap.Lines)) {
            return [];
        }
        const byKey = new Map();
        let seq = 0;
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
                seq++;
                const groupName = match.GroupName || '';
                const resultPath = match.ResultPath || '';
                const tpl = `${match.TemplateIndex || 0}\u0000${match.Template || ''}`;
                const key = `${tpl}\u0000${resultPath || `\u0000${groupName}`}`;
                let r = byKey.get(key);
                if (!r) {
                    r = { tpl, groupName, resultPath, lines: new Set(), firstLine: line, firstSeq: seq };
                    byKey.set(key, r);
                } else if (line < r.firstLine) {
                    r.firstLine = line;
                    r.firstSeq = seq;
                }
                // A record past the model still counts as an ancestor.
                if (line <= lineCount) {
                    r.lines.add(line);
                }
            }
        });
        // Records only break each other within one child template: each
        // child template parses the whole input on its own, so its records
        // and another's overlap freely.
        const byTpl = new Map();
        for (const r of byKey.values()) {
            if (!byTpl.has(r.tpl)) {
                byTpl.set(r.tpl, []);
            }
            byTpl.get(r.tpl).push(r);
        }
        const out = [];
        for (const records of byTpl.values()) {
            templateRanges(records, out);
        }
        return out.sort((a, b) => a.startLine - b.startLine || b.endLine - a.endLine);
    }

    /** sourceMapGroupRanges for the records of one child template, into out. */
    function templateRanges(records, out) {
        // Ancestors: the records at the path's prefixes ending before a
        // "." or "[", nearest first.
        const byPath = new Map();
        for (const r of records) {
            if (r.resultPath) {
                byPath.set(r.resultPath, r);
            }
        }
        const ancestorsOf = r => {
            if (!r.ancestors) {
                r.ancestors = [];
                const p = r.resultPath;
                for (let i = p.length - 1; i > 0; i--) {
                    const a = (p[i] === '.' || p[i] === '[') && byPath.get(p.slice(0, i));
                    if (a && a !== r) {
                        r.ancestors = [a, ...ancestorsOf(a)];
                        break;
                    }
                }
            }
            return r.ancestors;
        };
        for (const r of records) {
            ancestorsOf(r);
            r.own = [...r.lines].sort((a, b) => a - b);
            r.all = new Set(r.lines);
            r.children = [];
        }
        // Each record's lines with its descendants', its span, and the tree
        // (tin/tout: a is r's ancestor or r when a.tin <= r.tin <= a.tout).
        const roots = [];
        for (const r of records) {
            for (const a of r.ancestors) {
                r.lines.forEach(l => a.all.add(l));
            }
            (r.ancestors.length ? r.ancestors[0].children : roots).push(r);
        }
        let clock = 0;
        const stack = roots.map(r => [r, false]);
        while (stack.length) {
            const [r, done] = stack.pop();
            if (done) {
                r.tout = clock++;
                continue;
            }
            r.tin = clock++;
            stack.push([r, true]);
            r.children.forEach(c => stack.push([c, false]));
        }
        const ancOrSelf = (a, r) => a.tin <= r.tin && r.tin <= a.tout;
        for (const r of records) {
            let lo = Infinity;
            let hi = -Infinity;
            r.all.forEach(l => {
                lo = Math.min(lo, l);
                hi = Math.max(hi, l);
            });
            r.start = lo;
            r.end = hi;
            r.parentKey = r.ancestors.length ? r.ancestors[0].resultPath : '';
        }
        const live = records.filter(r => r.start <= r.end)
            // Enclosing first; of unrelated records with one span, the one
            // matched first last, so it is the innermost.
            .sort((a, b) => a.start - b.start || b.end - a.end || a.ancestors.length - b.ancestors.length
                || b.firstLine - a.firstLine || b.firstSeq - a.firstSeq);
        if (live.length === 0) {
            return;
        }
        const seen = new Map();
        for (const r of live) {
            const n = seen.get(r.parentKey) || 0;
            seen.set(r.parentKey, n + 1);
            r.alt = n % 2 === 1;
            r.keep = [...r.all];
        }
        // A matched line's owner: the deepest record matching it when those
        // that do lie on one chain of ancestors, else MULTI (unrelated
        // records share it: it is only theirs and their ancestors').
        const MULTI = {};
        const owner = new Map();
        for (const r of live) {
            for (const l of r.own) {
                const o = owner.get(l);
                if (o === undefined || (o !== MULTI && ancOrSelf(o, r))) {
                    owner.set(l, r);
                } else if (o !== MULTI && !ancOrSelf(r, o)) {
                    owner.set(l, MULTI);
                }
            }
        }
        // An unmatched line goes to the innermost range it lies in, w, and
        // w's ancestors; a line owned by one record, o, does too when w is
        // o's descendant (o and its ancestors have it already). live is in
        // start order, enclosing first, so the latest-started open range is
        // on top of the stack.
        const open = [];
        let next = 0;
        let maxEnd = 0;
        live.forEach(r => { maxEnd = Math.max(maxEnd, r.end); });
        for (let l = live[0].start; l <= maxEnd; l++) {
            while (next < live.length && live[next].start <= l) {
                open.push(live[next++]);
            }
            while (open.length && open[open.length - 1].end < l) {
                open.pop();
            }
            if (open.length === 0) {
                continue;
            }
            const w = open[open.length - 1];
            const o = owner.get(l);
            if (o === undefined) {
                w.keep.push(l);
                w.ancestors.forEach(a => a.keep.push(l));
            } else if (o !== MULTI && o !== w && ancOrSelf(o, w)) {
                w.keep.push(l);
                for (const a of w.ancestors) {
                    if (a === o) {
                        break;
                    }
                    a.keep.push(l);
                }
            }
        }
        for (const r of live) {
            const lines = r.keep.sort((a, b) => a - b);
            let first = true;
            let segStart = lines[0];
            for (let i = 1; i <= lines.length; i++) {
                if (i < lines.length && lines[i] <= lines[i - 1] + 1) {
                    continue; // same run (or a line kept twice)
                }
                out.push({ startLine: segStart, endLine: lines[i - 1], groupName: r.groupName, resultPath: r.resultPath, alt: r.alt, first });
                first = false;
                segStart = lines[i];
            }
        }
    }

    /**
     * The classes a group range (sourceMapGroupRanges) is drawn with: its
     * band (the record's shade) and its first line's edge, solid on a
     * record's first segment and dashed on the rest, so every piece shows
     * where it starts even next to a record of the same shade.
     */
    function groupRangeClasses(range) {
        return {
            band: range.alt ? 'source-map-group-highlight-alt' : 'source-map-group-highlight',
            edge: range.first ? 'source-map-group-highlight-start' : 'source-map-group-highlight-cont',
        };
    }

    const api = {
        THEMES,
        THEME_NAMES,
        themeName,
        EDITOR_BACKGROUND,
        EDITOR_FOREGROUND,
        DEFAULT_PALETTES,
        DEFAULT_SOURCE_MAP_COLORS,
        V3_DEFAULTS,
        CONTROL_CLASSES,
        DECORATION_Z,
        hexToRgb,
        blendOver,
        swatchStyle,
        swatchDescription,
        sourceMapColorRules,
        applySourceMapColorRules,
        mergeSourceMapColors,
        sanitizeColors,
        effectiveColors,
        migrateLegacyColors,
        customColorsFromSaved,
        sourceMapGroupRanges,
        groupRangeClasses,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.HighlightColors = api;
    }
})(typeof window !== 'undefined' ? window : this);
