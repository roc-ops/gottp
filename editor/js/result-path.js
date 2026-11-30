/**
 * ResultPath helpers for source-map navigation.
 *
 * A source map's ResultPath joins result keys with ".". A ".", "*", "[" or
 * "\" inside a key is escaped with "\" (gottp's escapePathKey), so a key such
 * as "Gi0/0.10" or "1.1.1.1" is one segment: "interfaces.Gi0/0\.10", and the
 * key "Gi[1]" is "Gi\[1]". A segment may end in an unescaped array index
 * ("smms[0]"), and a GroupName used as a path may end in unescaped "*"
 * formatters ("rts*"). The empty ResultPath is the root of the results (a top
 * group "_" merges its record there).
 *
 * Loaded as a plain script in the editor (globals) and as a CommonJS module
 * by editor/test/result-path.test.js.
 */
(function (root) {
    'use strict';

    /**
     * Parse a ResultPath into its segments: each segment's key, unescaped,
     * and its array index, or null. Only an unescaped trailing "[n]" is an
     * index, so "Gi\\[1]" is the key "Gi[1]" and "Gi[1]" is item 1 of "Gi".
     * A key's trailing unescaped "*"s (path formatters) are dropped; escaped
     * ones are kept. "" (the root) gives [].
     * @param {string} path
     * @returns {Array<{key: string, index: number|null}>}
     */
    function parseResultPath(path) {
        if (!path) {
            return [];
        }
        const segments = [];
        // chars holds the segment's characters, each with whether it was
        // escaped.
        let chars = [];
        const end = () => {
            let index = null;
            let n = chars.length;
            // An unescaped "[digits]" at the end is an array index.
            if (n >= 3 && chars[n - 1].c === ']' && !chars[n - 1].esc) {
                let j = n - 2;
                while (j >= 0 && !chars[j].esc && chars[j].c >= '0' && chars[j].c <= '9') {
                    j--;
                }
                if (j >= 0 && j < n - 2 && chars[j].c === '[' && !chars[j].esc) {
                    index = parseInt(chars.slice(j + 1, n - 1).map(x => x.c).join(''), 10);
                    n = j;
                }
            }
            // Trailing unescaped "*"s are path formatters.
            while (n > 0 && chars[n - 1].c === '*' && !chars[n - 1].esc) {
                n--;
            }
            segments.push({ key: chars.slice(0, n).map(x => x.c).join(''), index });
            chars = [];
        };
        for (let i = 0; i < path.length; i++) {
            const c = path[i];
            if (c === '\\' && i + 1 < path.length) {
                chars.push({ c: path[++i], esc: true });
            } else if (c === '.') {
                end();
            } else {
                chars.push({ c, esc: false });
            }
        }
        end();
        return segments;
    }

    /**
     * Split a ResultPath into its segments, unescaped, each with its array
     * index as "[n]" ("smms[0]"). A segment's trailing unescaped "*"s (path
     * formatters) are dropped. "" (the root) gives []. A key with a literal
     * "[n]" can't be told apart from an index here: use parseResultPath or
     * resultPathSegments for that.
     * @param {string} path
     * @returns {string[]}
     */
    function splitResultPath(path) {
        return parseResultPath(path).map(s => s.index === null ? s.key : s.key + '[' + s.index + ']');
    }

    /**
     * Escape one result key for a ResultPath, as gottp does.
     * @param {string} key
     * @returns {string}
     */
    function escapeResultPathKey(key) {
        return String(key).replace(/[.*\\[]/g, '\\$&');
    }

    /**
     * Join result keys into a ResultPath. A key may be given with an array
     * index as {key, index}, which gives "key[index]" (an index of null
     * gives the key alone).
     * @param {Array<string|{key: string, index: number|null}>} keys
     * @returns {string}
     */
    function joinResultPath(keys) {
        return keys.map(k => (typeof k === 'object' && k !== null)
            ? escapeResultPathKey(k.key) + (k.index === null || k.index === undefined ? '' : '[' + k.index + ']')
            : escapeResultPathKey(k)).join('.');
    }

    /**
     * The segments of a ResultPath in canonical form: each key escaped,
     * followed by its index, formatters dropped. Two paths name the same
     * place when their segments are equal.
     * @param {string} path
     * @returns {string[]}
     */
    function resultPathSegments(path) {
        return parseResultPath(path).map(s => joinResultPath([s]));
    }

    /**
     * The canonical form of a ResultPath: formatters dropped, keys escaped.
     * @param {string} path
     * @returns {string}
     */
    function normalizeResultPath(path) {
        return resultPathSegments(path).join('.');
    }

    /**
     * Split a segment's array index from its key: "smms[0]" gives
     * {key: "smms", index: 0}; "smms" gives {key: "smms", index: null}.
     * @param {string} segment - an unescaped segment
     */
    function segmentKeyAndIndex(segment) {
        const m = /^(.*)\[(\d+)\]$/s.exec(segment);
        return m ? { key: m[1], index: parseInt(m[2], 10) } : { key: segment, index: null };
    }

    // The last text scanJSONKeys scanned, its entries, and the entries by
    // line (keys only) and by path.
    let scanCache = { text: null, entries: null, byLine: null, byPath: null };

    /**
     * Scan pretty-printed (or any) JSON text for the position of every
     * object key and of every object in an array, each with its ResultPath.
     * Arrays around the outermost object (a list of inputs' results) are
     * entered without adding to the path; tpl is the index of the entry's
     * item in the outermost array (for a template with child templates, the
     * child template's results), or null when the text isn't an array.
     * Lines and columns are 1-based; endCol is the column just past the
     * key's closing quote.
     * @param {string} text
     * @returns {Array<{path: string, kind: 'key'|'item', line: number, col: number, endCol: number, tpl: number|null}>}
     */
    function scanJSONKeys(text) {
        return scanJSONIndex(text).entries;
    }

    /**
     * scanJSONKeys' entries, with the key entries by line and every entry
     * by path, for lookups that don't walk all of them (#184).
     * @param {string} text
     */
    function scanJSONIndex(text) {
        if (scanCache.text === text) {
            return scanCache;
        }
        const entries = [];
        const stack = [];
        let line = 1;
        let col = 1;
        // pathOfValue is the path (escaped segments) of the value starting
        // now in the innermost container.
        // outerIndex is the index of the item of the outermost array the
        // scan is in, or null when the text's value isn't an array.
        const outerIndex = () => (stack.length > 1 && stack[0].type === 'arr') ? stack[0].idx : null;
        const pathOfValue = () => {
            const top = stack[stack.length - 1];
            if (!top) {
                return [];
            }
            if (top.type === 'obj') {
                return top.path.concat([escapeResultPathKey(top.key)]);
            }
            if (top.path.length === 0) {
                return [];
            }
            const p = top.path.slice();
            p[p.length - 1] += '[' + top.idx + ']';
            return p;
        };
        for (let i = 0; i < text.length; i++) {
            const c = text[i];
            if (c === '\n') {
                line++;
                col = 1;
                continue;
            }
            const top = stack[stack.length - 1];
            if (c === '"') {
                let j = i + 1;
                while (j < text.length && text[j] !== '"') {
                    j += text[j] === '\\' ? 2 : 1;
                }
                const token = text.slice(i, j + 1);
                if (top && top.type === 'obj' && top.expectKey) {
                    let key;
                    try {
                        key = JSON.parse(token);
                    } catch (e) {
                        key = token.slice(1, -1);
                    }
                    top.key = key;
                    top.expectKey = false;
                    entries.push({
                        path: top.path.concat([escapeResultPathKey(key)]).join('.'),
                        kind: 'key', line, col, endCol: col + token.length, tpl: outerIndex(),
                    });
                }
                col += j + 1 - i;
                i = j;
                continue;
            }
            if (c === '{' || c === '[') {
                const path = pathOfValue();
                if (c === '{' && top && top.type === 'arr' && top.path.length > 0) {
                    entries.push({ path: path.join('.'), kind: 'item', line, col, endCol: col + 1, tpl: outerIndex() });
                }
                stack.push(c === '{' ? { type: 'obj', path, expectKey: true, key: null } : { type: 'arr', path, idx: 0 });
            } else if (c === '}' || c === ']') {
                stack.pop();
            } else if (c === ',' && top) {
                if (top.type === 'obj') {
                    top.expectKey = true;
                } else {
                    top.idx++;
                }
            }
            col++;
        }
        const byLine = new Map();
        const byPath = new Map();
        for (const e of entries) {
            if (e.kind === 'key') {
                if (!byLine.has(e.line)) {
                    byLine.set(e.line, []);
                }
                byLine.get(e.line).push(e);
            }
            if (!byPath.has(e.path)) {
                byPath.set(e.path, []);
            }
            byPath.get(e.path).push(e);
        }
        scanCache = { text, entries, byLine, byPath };
        return scanCache;
    }

    /**
     * Where a ResultPath is in JSON text: its key, or the object of an
     * indexed segment ("smms[0]"). "" (the root) is line 1. With matchOrder,
     * a path naming an array goes to that item of it. With tpl, only the
     * tpl-th item of the outermost array is searched: a child template's
     * results, for a match whose Template is that child (#301). Returns null
     * when the path isn't in the text.
     * @param {string} text
     * @param {string} path
     * @param {number|null} [matchOrder]
     * @param {number|null} [tpl]
     */
    function locateResultPath(text, path, matchOrder = null, tpl = null) {
        const target = normalizeResultPath(path);
        if (target === '') {
            if (tpl !== null && tpl !== undefined) {
                const first = scanJSONKeys(text).find(e => e.tpl === tpl);
                if (first) {
                    return { path: '', kind: 'root', line: first.line, col: 1, endCol: 1, tpl };
                }
            }
            return { path: '', kind: 'root', line: 1, col: 1, endCol: 1 };
        }
        const { byPath } = scanJSONIndex(text);
        const first = p => {
            const all = byPath.get(p) || [];
            if (tpl === null || tpl === undefined) {
                return all[0] || null;
            }
            return all.find(e => e.tpl === tpl) || null;
        };
        if (matchOrder !== null && matchOrder !== undefined) {
            const item = first(target + '[' + matchOrder + ']');
            if (item) {
                return item;
            }
        }
        return first(target);
    }

    /**
     * The scanJSONKeys entry of the JSON key at line/column of text, or
     * null.
     * @param {string} text
     * @param {number} line - 1-based
     * @param {number} column - 1-based
     */
    function resultEntryAt(text, line, column) {
        const keys = scanJSONIndex(text).byLine.get(line) || [];
        return keys.find(e => column >= e.col && column <= e.endCol) || null;
    }

    /**
     * The ResultPath of the JSON key at line/column of text, or null.
     * @param {string} text
     * @param {number} line - 1-based
     * @param {number} column - 1-based
     */
    function resultPathAt(text, line, column) {
        const hit = resultEntryAt(text, line, column);
        return hit ? hit.path : null;
    }

    /**
     * The index of a source map match's child template in the results, for
     * a template with child templates: the position of match.Template in
     * templateNames (CompiledTemplate.TemplateNames). null when there are no
     * child templates or the name isn't one of them. Of two children with
     * one name, the first is taken.
     * @param {{Template?: string}} match
     * @param {string[]|null|undefined} templateNames
     * @returns {number|null}
     */
    function templateIndexOf(match, templateNames) {
        if (!Array.isArray(templateNames) || !match || typeof match.Template !== 'string' || match.Template === '') {
            return null;
        }
        const i = templateNames.indexOf(match.Template);
        return i >= 0 ? i : null;
    }

    /**
     * Escape text for a Monaco hover's markdown, so a result key such as
     * "[x](http://...)" or "*bold*" shows as written (#184).
     * @param {string} text
     * @returns {string}
     */
    function escapeMarkdown(text) {
        return String(text).replace(/[\\`*_{}\[\]()#+\-.!|<>~]/g, '\\$&');
    }

    /**
     * The ResultPath of key below the record at path ("" is the root).
     * @param {string} path
     * @param {string} key
     */
    function childResultPath(path, key) {
        return path ? path + '.' + escapeResultPathKey(key) : escapeResultPathKey(key);
    }

    const api = {
        parseResultPath,
        resultPathSegments,
        resultEntryAt,
        scanJSONIndex,
        templateIndexOf,
        escapeMarkdown,
        splitResultPath,
        escapeResultPathKey,
        joinResultPath,
        normalizeResultPath,
        segmentKeyAndIndex,
        childResultPath,
        scanJSONKeys,
        locateResultPath,
        resultPathAt,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        Object.assign(root, api);
    }
})(typeof window !== 'undefined' ? window : this);
