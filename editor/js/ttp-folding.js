/**
 * TTP tag folding and group symbols for the Template pane (#615).
 *
 * Monaco's indentation folding means nothing in a TTP template: group
 * bodies sit flush with their tags, an indented sample line folds under
 * the line above it, and leading whitespace is part of what a template
 * line matches, so re-indenting isn't the fix. This module folds by the
 * template's tags instead, and lists its groups for go-to-symbol.
 *
 * - foldingRanges(text): Monaco FoldingRange shapes ({start, end, kind?},
 *   1-based lines). A paired tag folds from its opening tag's first line
 *   to the line before its closing tag, so the closing tag stays visible.
 *   A multi-line <!-- … --> folds with kind "comment"; <!-- #region … -->
 *   to <!-- #endregion --> folds with kind "region", through the
 *   #endregion line (as Monaco and VS Code fold #region markers).
 * - groupSymbols(text): a tree of {name, detail, path, range,
 *   selectionRange, children}, one node per closed <group> (or <g>,
 *   <grp>); path is the
 *   group's results path (interfaces.ipv4), with the * and ** path
 *   formatters dropped. Ranges are Monaco IRange shapes.
 * - scanTemplate(text): both at once, from one pass.
 * - enterBetweenTags(before, after): what Enter does between an opening
 *   tag and its closing tag on one line, or null.
 *
 * The scan is one pass, linear in the text's length (the folding provider
 * runs on every edit):
 * - Self-closing tags, tags inside <!-- … --> and inside {{ … }}, and tags
 *   opened and closed on one line don't fold.
 * - The bodies of macro, doc, input, lookup, vars and output (and the
 *   short names variables, v, i, in, o, out) are text (Python, CSV, prose,
 *   sample input): tags inside them are ignored.
 * - Unbalanced text still folds: a stray closing tag is ignored, an
 *   unclosed opening tag is dropped, and a closing tag pops to the nearest
 *   open tag of its name, dropping the ones above it. An unclosed <!-- or
 *   {{ is text, so typing one doesn't unfold everything after it.
 * - An opening tag may span lines, up to MAX_TAG_CHARS characters; a quote
 *   inside it ends on its own line.
 * - CRLF and lone CR line endings count as one line break.
 *
 * Pure, with no Monaco dependency. Loaded as a plain script in the editor
 * (window.TtpFolding) and as a CommonJS module by
 * editor/test/ttp-folding.test.js.
 */
(function (root) {
    'use strict';

    // Tags whose bodies are text, not template: tags inside them aren't tags.
    // gottp's dataBodyTags (macro, doc, input, vars, variables, lookup), the
    // short names of input, vars and output, and output.
    const RAW_TAGS = new Set(['macro', 'doc', 'input', 'i', 'in', 'lookup', 'vars', 'variables', 'v', 'output', 'o', 'out']);

    // <group> and its short names (gottp's groupTagNames: <g>, <grp>).
    const GROUP_TAGS = new Set(['group', 'g', 'grp']);

    // The longest opening or closing tag the scan reads; past it, "<" is text.
    const MAX_TAG_CHARS = 2048;

    const LT = 60, GT = 62, SLASH = 47, LF = 10, CR = 13, LBRACE = 123, RBRACE = 125;
    const DQUOTE = 34, SQUOTE = 39;

    function isNameStart(c) {
        return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || c === 95;
    }

    function isNameChar(c) {
        return isNameStart(c) || (c >= 48 && c <= 57) || c === 45 || c === 46 || c === 58;
    }

    function isSpace(c) {
        return c === 32 || c === 9 || c === LF || c === CR || c === 12;
    }

    /**
     * parseTag reads a tag at text[p] === "<": {closing, name, selfClosing,
     * end (offset after ">"), attrs (the text between name and ">")}, or
     * null when it isn't one.
     */
    function parseTag(text, p) {
        const n = text.length;
        let i = p + 1;
        const closing = text.charCodeAt(i) === SLASH;
        if (closing) i++;
        if (!isNameStart(text.charCodeAt(i))) return null;
        const nameStart = i;
        while (i < n && isNameChar(text.charCodeAt(i))) i++;
        const name = text.slice(nameStart, i);
        const after = text.charCodeAt(i);
        if (!(isSpace(after) || after === GT || after === SLASH)) return null;
        const attrStart = i;
        const limit = Math.min(n, p + MAX_TAG_CHARS);
        let lastNonSpace = -1;
        while (i < limit) {
            const c = text.charCodeAt(i);
            if (c === GT) {
                return {
                    closing,
                    name,
                    selfClosing: !closing && lastNonSpace === SLASH,
                    end: i + 1,
                    attrs: text.slice(attrStart, i),
                };
            }
            if (c === LT) return null;
            if (c === DQUOTE || c === SQUOTE) {
                // A quoted attribute value ends on its own line.
                let j = i + 1;
                while (j < limit) {
                    const q = text.charCodeAt(j);
                    if (q === c || q === LF || q === CR) break;
                    j++;
                }
                if (j >= limit || text.charCodeAt(j) !== c) return null;
                lastNonSpace = c;
                i = j + 1;
                continue;
            }
            if (!isSpace(c)) lastNonSpace = c;
            i++;
        }
        return null;
    }

    /** attributes parses name="value" and name='value' pairs. */
    function attributes(s) {
        const out = {};
        const re = /([^\s=/"']+)\s*=\s*(?:"([^"]*)"|'([^']*)')/g;
        let m;
        while ((m = re.exec(s)) !== null) {
            out[m[1]] = m[2] !== undefined ? m[2] : m[3];
        }
        return out;
    }

    /**
     * groupPath joins a group's name attribute onto its parent's path,
     * without the * and ** path formatters (rows* → rows).
     */
    function groupPath(parentPath, name) {
        const own = String(name || '').split('.').map(s => s.trim().replace(/\*+$/, '')).filter(Boolean).join('.');
        if (!own) return parentPath;
        return parentPath ? parentPath + '.' + own : own;
    }

    /**
     * scanTemplate scans text once: {folds, symbols}. See the file comment.
     */
    function scanTemplate(text) {
        text = String(text == null ? '' : text);
        const n = text.length;
        const folds = [];
        const roots = [];
        const stack = [];   // open tags: {name, line, group (symbol or null), path}
        const regions = []; // #region start lines
        const openCount = new Map(); // tag name → open entries on the stack
        const countOpen = (name, d) => openCount.set(name, (openCount.get(name) || 0) + d);

        let pos = 0;
        let line = 1;
        let lineStart = 0;
        // Search caches that keep the scan linear: past these offsets the
        // thing searched for isn't there.
        let commentMiss = Infinity;  // no "-->" at or after this offset
        let braceMiss = -1;          // no "}}" before this offset's line end
        const rawMiss = new Map();   // raw tag name → no closing tag at or after

        function advanceTo(target) {
            while (pos < target) {
                const c = text.charCodeAt(pos);
                pos++;
                if (c === LF || (c === CR && text.charCodeAt(pos) !== LF)) {
                    line++;
                    lineStart = pos;
                }
            }
        }

        function column(offset) {
            return offset - lineStart + 1;
        }

        // The group symbol list a closed group (or a dropped group's
        // children) belongs to: its entry's nearest open group below it
        // (outer, kept on the entry when it was pushed, so no walk past
        // unclosed non-group tags), else roots.
        function container(entry) {
            return entry.outer ? entry.outer.group.children : roots;
        }

        // drop removes stack entries from index up without folding them; a
        // dropped group's closed children move to the group around it.
        function drop(index) {
            for (let i = stack.length - 1; i >= index; i--) {
                const e = stack[i];
                countOpen(e.name, -1);
                if (e.group && e.group.children.length) {
                    container(e).push(...e.group.children);
                }
            }
            stack.length = index;
        }

        // findRawClose finds the closing tag of a raw tag from offset from:
        // {start, end} or null.
        function findRawClose(name, from) {
            const miss = rawMiss.get(name);
            if (miss !== undefined && from >= miss) return null;
            const needle = '</' + name;
            let k = text.indexOf(needle, from);
            while (k >= 0) {
                let j = k + needle.length;
                while (j < n && isSpace(text.charCodeAt(j))) j++;
                if (text.charCodeAt(j) === GT) return { start: k, end: j + 1 };
                k = text.indexOf(needle, k + needle.length);
            }
            rawMiss.set(name, from);
            return null;
        }

        while (pos < n) {
            const c = text.charCodeAt(pos);
            if (c === LF || c === CR) {
                advanceTo(pos + 1);
                continue;
            }
            if (c === LBRACE && text.charCodeAt(pos + 1) === LBRACE) {
                // {{ … }} on this line: skip it whole. An unclosed {{ is text.
                let j = pos + 2;
                if (j >= braceMiss) {
                    while (j < n) {
                        const d = text.charCodeAt(j);
                        if (d === LF || d === CR) break;
                        if (d === RBRACE && text.charCodeAt(j + 1) === RBRACE) break;
                        j++;
                    }
                    if (j < n && text.charCodeAt(j) === RBRACE) {
                        pos = j + 2;
                        continue;
                    }
                    braceMiss = j;
                }
                pos += 2;
                continue;
            }
            if (c !== LT) {
                pos++;
                continue;
            }
            if (text.startsWith('<!--', pos)) {
                const close = pos + 4 >= commentMiss ? -1 : text.indexOf('-->', pos + 4);
                if (close < 0) {
                    // An unclosed comment (being typed) is text.
                    commentMiss = Math.min(commentMiss, pos + 4);
                    pos += 4;
                    continue;
                }
                const body = text.slice(pos + 4, close);
                const startLine = line;
                advanceTo(close + 3);
                const endLine = line;
                if (startLine === endLine && /^\s*#region\b/.test(body)) {
                    regions.push(startLine);
                } else if (startLine === endLine && /^\s*#endregion\b/.test(body)) {
                    if (regions.length) {
                        const start = regions.pop();
                        if (endLine > start) folds.push({ start, end: endLine, kind: 'region' });
                    }
                } else if (endLine > startLine) {
                    folds.push({ start: startLine, end: endLine, kind: 'comment' });
                }
                continue;
            }
            const tag = parseTag(text, pos);
            if (!tag) {
                pos++;
                continue;
            }
            const tagLine = line;
            const tagColumn = column(pos);
            if (tag.selfClosing) {
                advanceTo(tag.end);
                continue;
            }
            if (!tag.closing) {
                advanceTo(tag.end);
                if (RAW_TAGS.has(tag.name)) {
                    const close = findRawClose(tag.name, pos);
                    if (close) {
                        advanceTo(close.start);
                        if (line - 1 > tagLine) folds.push({ start: tagLine, end: line - 1 });
                        advanceTo(close.end);
                    }
                    // An unclosed raw tag is dropped; what follows it is scanned.
                    continue;
                }
                const top = stack.length ? stack[stack.length - 1] : null;
                // outer: the nearest open group entry below this one.
                const outer = top ? (top.group ? top : top.outer) : null;
                const entry = { name: tag.name, line: tagLine, group: null, outer };
                if (GROUP_TAGS.has(tag.name)) {
                    const parentPath = outer ? outer.group.path : '';
                    const attrs = attributes(tag.attrs);
                    const raw = attrs.name || '';
                    const path = groupPath(parentPath, raw);
                    entry.group = {
                        name: raw || '<group>',
                        detail: path,
                        path,
                        range: { startLineNumber: tagLine, startColumn: tagColumn, endLineNumber: tagLine, endColumn: tagColumn },
                        selectionRange: { startLineNumber: tagLine, startColumn: tagColumn, endLineNumber: line, endColumn: column(pos) },
                        children: [],
                    };
                }
                stack.push(entry);
                countOpen(entry.name, 1);
                continue;
            }
            // A closing tag: pop to the nearest open tag of its name. The
            // count skips the walk for a stray one, so stray closing tags
            // under deep unclosed ones stay linear; the entries a walk
            // passes are popped.
            let match = -1;
            for (let i = openCount.get(tag.name) ? stack.length - 1 : -1; i >= 0; i--) {
                if (stack[i].name === tag.name) {
                    match = i;
                    break;
                }
            }
            advanceTo(tag.end);
            if (match < 0) continue; // a stray closing tag
            drop(match + 1);
            const open = stack.pop();
            countOpen(open.name, -1);
            if (tagLine - 1 > open.line) folds.push({ start: open.line, end: tagLine - 1 });
            if (open.group) {
                open.group.range.endLineNumber = line;
                open.group.range.endColumn = column(pos);
                container(open).push(open.group);
            }
        }
        drop(0);

        folds.sort((a, b) => a.start - b.start || b.end - a.end);
        return { folds, symbols: roots };
    }

    /** foldingRanges is scanTemplate's folds: [{start, end, kind?}]. */
    function foldingRanges(text) {
        return scanTemplate(text).folds;
    }

    /** groupSymbols is scanTemplate's group symbol tree. */
    function groupSymbols(text) {
        return scanTemplate(text).symbols;
    }

    /**
     * enterBetweenTags: when the text before the cursor ends with an opening
     * tag and the text after it starts with that tag's closing tag
     * (<group name="x">|</group>), Enter puts the cursor on a new line
     * between them and the closing tag on the line after, both at the
     * opening line's indentation: sample lines aren't indented. Returns
     * {indent, removeAfter} (the whitespace before the closing tag to
     * replace), or null.
     */
    function enterBetweenTags(before, after) {
        before = String(before || '');
        after = String(after || '');
        const open = /<([A-Za-z_][\w.:-]*)(?:\s[^<>]*)?>\s*$/.exec(before);
        if (!open || /\/\s*>\s*$/.test(before)) return null;
        const close = /^(\s*)<\/([A-Za-z_][\w.:-]*)\s*>/.exec(after);
        if (!close || close[2] !== open[1]) return null;
        return { indent: /^[ \t]*/.exec(before)[0], removeAfter: close[1].length };
    }

    const api = {
        RAW_TAGS,
        GROUP_TAGS,
        MAX_TAG_CHARS,
        scanTemplate,
        foldingRanges,
        groupSymbols,
        enterBetweenTags,
        groupPath,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.TtpFolding = api;
    }
})(typeof window !== 'undefined' ? window : this);
