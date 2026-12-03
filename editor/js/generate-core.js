/**
 * Generation core for the Generate panel: everything that proposes a TTP
 * template for a parser's samples, with no DOM and no model calls.
 *
 * - heuristicTemplate(samples): a deterministic template built from every
 *   sample, written to the generated-template rules (groups only, inside
 *   the template allowlist; ignored lines in a void group of literal and
 *   separator lines with {{ _start_ }}; no catch-all capture; every
 *   digit-bearing token on a data line captured; exclude("<literal>") only
 *   to drop a fake header record; sample text never written where it reads
 *   as template syntax: "&", "<" and ">" as entities, and a word holding
 *   "{{" or "}}" captured, or ignore()d on a void line).
 * - checkCandidate(engine, source, template, opts): gate 1 (and gate 2 when
 *   a schema is given) from the engine itself (engineCheck and engineParse
 *   of js/wasm-bridge.js), never a re-implementation of the gates.
 * - rankCandidates(results): best candidate first.
 * - buildMessages, buildFeedback, extractTemplate: the model-facing text.
 *   The ModelRunner interface is documented below; js/generate-webllm.js
 *   implements it with WebLLM.
 * - buildProvenance, referenceDocHash: the provenance a generated parser
 *   records (docs/PARSER_LIBRARY.md, manifest.yaml).
 *
 * Loaded as a plain script in the editor (the global GenerateCore) and as a
 * CommonJS module by editor/test/generate-core.test.js.
 */
(function (root) {
    'use strict';

    /** The version of this generator (heuristic and prompt), for provenance. */
    // 2: sample text that reads as template syntax is never literal (#493).
    // 3: tag-like text is escaped literal text (#499).
    // 4: stacked table headers and statement names from their segment (#508).
    const GENERATOR_VERSION = 'generate-core/4';

    // ------------------------------------------------------------ samples

    const SAMPLE_NAME = /^[a-z0-9][a-z0-9._-]*$/;

    /**
     * normalizeSamples accepts a string, an array of strings, or an array of
     * {name, text, expect_empty} and returns [{name, text, expect_empty}]
     * with valid, distinct sample names (a lowercase letter or digit, then
     * lowercase letters, digits, ".", "_" or "-"). A name that isn't valid
     * is cleaned, and one left empty or already taken becomes sample-<n>.
     */
    function normalizeSamples(samples) {
        if (typeof samples === 'string') {
            samples = [samples];
        }
        const used = new Set();
        return (samples || []).map((s, i) => {
            const obj = typeof s === 'string' ? { text: s } : s || {};
            let name = String(obj.name || '').toLowerCase().replace(/[^a-z0-9._-]+/g, '-').replace(/^[^a-z0-9]+/, '');
            if (!SAMPLE_NAME.test(name) || used.has(name)) {
                let n = i + 1;
                while (used.has(`sample-${n}`)) {
                    n++;
                }
                name = `sample-${n}`;
            }
            used.add(name);
            return { name, text: String(obj.text || ''), expect_empty: !!obj.expect_empty };
        });
    }

    function splitLines(text) {
        const lines = text.replace(/\r\n?/g, '\n').split('\n');
        if (lines.length > 0 && lines[lines.length - 1] === '') {
            lines.pop();
        }
        return lines;
    }

    // ------------------------------------------------------------- tokens

    const IPV4 = /^(?:\d{1,3}\.){3}\d{1,3}$/;
    const PREFIX4 = /^(?:\d{1,3}\.){3}\d{1,3}\/\d{1,2}$/;
    const MAC = /^(?:[0-9a-f]{2}([:.-])(?:[0-9a-f]{2}\1){4}[0-9a-f]{2}|[0-9a-f]{4}([:.-])[0-9a-f]{4}\2[0-9a-f]{4})$/i;

    /** tokType is a token's value type: int, sint, float, ip, prefix, mac, digit (any other digit-bearing token) or word. */
    function tokType(t) {
        if (/^\d+$/.test(t)) return 'int';
        if (/^-\d+$/.test(t)) return 'sint';
        if (/^-?\d+\.\d+$/.test(t)) return 'float';
        if (IPV4.test(t)) return 'ip';
        if (PREFIX4.test(t)) return 'prefix';
        if (MAC.test(t)) return 'mac';
        if (/\d/.test(t)) return 'digit';
        return 'word';
    }

    /** colType merges the types of a column's values. */
    function colType(types) {
        const set = new Set(types);
        const only = (...ok) => [...set].every(t => ok.includes(t));
        if (set.size === 0) return 'word';
        if (only('int')) return 'int';
        if (only('int', 'sint')) return 'sint';
        if (only('int', 'sint', 'float') && set.has('float')) return 'float';
        if (only('ip')) return 'ip';
        if (only('prefix')) return 'prefix';
        if (only('mac')) return 'mac';
        if ([...set].every(t => t !== 'word')) return 'digit';
        return 'word';
    }

    // The capture each column type gets. Typed patterns keep a header line
    // from matching a data row; re() needs a digit for digit-bearing values.
    const CAPTURE = {
        int: ' | DIGIT | to_int',
        sint: ' | re("-?\\\\d+") | to_int',
        float: ' | re("-?\\\\d+(?:\\\\.\\\\d+)?") | to_float',
        ip: ' | IP',
        prefix: ' | PREFIX',
        mac: ' | MAC',
        digit: ' | re("\\\\S*\\\\d\\\\S*")',
        word: '',
        phrase: ' | ORPHRASE',
    };
    // The same patterns as JavaScript regexes, to predict which template
    // lines match which sample lines (only to place exclude(); the engine
    // decides).
    const SIM = {
        int: '\\d+',
        sint: '-?\\d+',
        float: '-?\\d+(?:\\.\\d+)?',
        ip: '(?:\\d{1,3}\\.){3}\\d{1,3}',
        prefix: '(?:\\d{1,3}\\.){3}\\d{1,3}/\\d{1,2}',
        mac: '(?:[0-9a-fA-F]{2}[:.-]){5}[0-9a-fA-F]{2}|(?:[0-9a-fA-F]{4}[:.-]){2}[0-9a-fA-F]{4}',
        digit: '\\S*\\d\\S*',
        word: '\\S+',
        phrase: '\\S+(?: \\S+)*',
    };

    const RESERVED = new Set(['ignore', 'start', 'end', 'line', 'exact', 'headers', 'set', 'record']);
    const STOPWORDS = new Set(['is', 'are', 'was', 'the', 'a', 'an', 'of', 'for', 'to', 'in', 'on', 'at', 'by', 'with', 'and', 'or', 'as', 'c']);

    /** snake makes a variable or group name: lowercase letters, digits and "_", starting with a letter. */
    function snake(s) {
        let n = String(s).toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '');
        if (!n) return '';
        if (/^\d/.test(n)) n = 'n_' + n;
        if (RESERVED.has(n)) n += '_value';
        return n;
    }

    function plural(n) {
        return n.endsWith('s') ? n : n + 's';
    }

    // Separator characters gate 1 accepts in ignore("<separator regex>"),
    // without "|", which TTP reads as the end of a function.
    const SEP_CHARS = '-=_~#:/*+.';
    const SEP_LINE = /^[\s\-=_~#:/*+.|]+$/;

    function isSeparatorLine(body) {
        return body.trim() !== '' && SEP_LINE.test(body) && /[-=_~#*+.]/.test(body);
    }

    /** sepRegex turns a separator token into a separator regex ("----" → "-+"), or null. */
    function sepRegex(tok) {
        if (![...tok].every(c => SEP_CHARS.includes(c))) return null;
        let out = '';
        for (let i = 0; i < tok.length;) {
            const c = tok[i];
            let j = i;
            while (j < tok.length && tok[j] === c) j++;
            out += ('*+.'.includes(c) ? '\\\\' + c : c) + '+';
            i = j;
        }
        return out;
    }

    // label : value, label = value: the label has no digit, and a space
    // follows the separator (so "cpu=12%" and "image:flash:/a-1.bin" are
    // values, not labels).
    const KV = /^(\s*)([A-Za-z][A-Za-z ()/_.,'-]*?)\s*([:=])\s+(\S.*)$/;

    function kvOf(body) {
        const m = body.match(KV);
        if (!m) return null;
        const label = m[2].trim();
        if (label.split(/\s+/).length > 6) return null;
        return { label, sep: m[3] };
    }

    /** isAnchor: a literal word that anchors a catch-all capture under gate 1 (two or more letters, no digit). */
    function isAnchor(word) {
        return (word.match(/[A-Za-z]/g) || []).length >= 2 && !/\d/.test(word);
    }

    function tokensOf(raw) {
        const out = [];
        const re = /\S+/g;
        let m;
        while ((m = re.exec(raw))) {
            out.push({ text: m[0], start: m.index, end: m.index + m[0].length });
        }
        return out;
    }

    /** lineInfo describes one sample line. */
    function lineInfo(raw, sample, index) {
        const indent = raw.match(/^\s*/)[0];
        const body = raw.slice(indent.length).replace(/\s+$/, '');
        const info = { raw: raw.replace(/\s+$/, ''), sample, index, indent, body, tokens: tokensOf(raw) };
        if (!body) info.kind = 'blank';
        else if (isSeparatorLine(body)) info.kind = 'sep';
        else {
            info.kv = kvOf(raw);
            info.hasDigit = /\d/.test(body);
            info.kind = info.hasDigit || info.kv ? 'data' : 'text';
        }
        return info;
    }

    // ---------------------------------------------------------- structure

    /**
     * structure splits one sample's lines (at one level) into items:
     * {kind: 'void'|'sep', line}, {kind: 'section', start, body: items},
     * {kind: 'table', header, rows} and {kind: 'stmt', line}.
     */
    function structure(lines, depth) {
        const items = [];
        let i = 0;
        while (i < lines.length) {
            const L = lines[i];
            if (L.kind === 'blank') {
                i++;
                continue;
            }
            if (L.kind === 'sep') {
                items.push({ kind: 'sep', line: L });
                i++;
                continue;
            }
            // A header stacked over two or more lines (promoteText found it):
            // every header line and separator is a void line, then the rows.
            const st = L.stack;
            if (st && depth < 3 && lines[i + st.span - 1] === st.lines[st.span - 1]) {
                const rows = stackRows(lines, i + st.span);
                if (rows.length > 0) {
                    st.lines.forEach(h => items.push({ kind: h.kind === 'sep' ? 'sep' : 'void', line: h }));
                    items.push({ kind: 'table', header: st.headers[0], headers: st.headers, rows });
                    i += st.span + rows.length;
                    continue;
                }
            }
            // A section: a line followed by more deeply indented lines (not
            // by an indented stacked header: its lines are a table's).
            const n = i + 1 < lines.length ? lines[i + 1] : null;
            if (depth < 3 && n && n.kind !== 'blank' && n.kind !== 'sep' && !n.stack && n.indent.length > L.indent.length && L.tokens.length >= 1 &&
                (L.kind === 'data' || (L.tokens.length >= 2 && !/\d/.test(n.tokens[0].text)))) {
                let j = i + 1;
                while (j < lines.length && lines[j].kind !== 'blank' && lines[j].indent.length > L.indent.length) j++;
                items.push({ kind: 'section', start: L, body: structure(lines.slice(i + 1, j), depth + 1) });
                i = j;
                continue;
            }
            if (L.kind === 'text') {
                // A header: text with two or more words, then (past separators)
                // rows of data that aren't label: value lines.
                let j = i + 1;
                while (j < lines.length && lines[j].kind === 'sep') j++;
                const rows = depth < 3 ? tableRows(lines, j) : [];
                if (L.tokens.length >= 2 && rows.length > 0) {
                    items.push({ kind: 'void', line: L });
                    for (let k = i + 1; k < j; k++) items.push({ kind: 'sep', line: lines[k] });
                    items.push({ kind: 'table', header: L, rows });
                    i = j + rows.length;
                    continue;
                }
                items.push({ kind: 'void', line: L });
                i++;
                continue;
            }
            // Rows with no header: two or more lines of one shape.
            // (A table is a group: below three levels of sections there is no room.)
            const rows = depth < 3 ? tableRows(lines, i) : [];
            if (rows.length >= 2 && !L.kv) {
                const sig = r => r.tokens.map(t => tokType(t.text)).join(',');
                let k = 1;
                while (k < rows.length && sig(rows[k]) === sig(rows[0])) k++;
                if (k >= 2) {
                    items.push({ kind: 'table', header: null, rows: rows.slice(0, k) });
                    i += k;
                    continue;
                }
            }
            items.push({ kind: 'stmt', line: L });
            i++;
        }
        return items;
    }

    /** tableRows is the run of table rows from index j: data lines, not label: value, at one indent, not starting a section. */
    function tableRows(lines, j) {
        const rows = [];
        while (j < lines.length) {
            const r = lines[j];
            if (r.kind !== 'data' || r.kv || r.tokens.length < 2) break;
            if (rows.length && r.indent.length !== rows[0].indent.length) break;
            const n = lines[j + 1];
            if (n && n.kind !== 'blank' && n.indent.length > r.indent.length) break;
            rows.push(r);
            j++;
        }
        return rows;
    }

    // ------------------------------------------------------ table columns

    /**
     * rowColumns is the columns of a table's rows: the spans where every row
     * has a space between them, or, when every row has the same number of
     * words but the gaps give another number of columns, the word positions
     * (byPosition).
     */
    function rowColumns(rows) {
        const width = Math.max(...rows.map(r => r.raw.length));
        let cols = [];
        let cur = null;
        for (let p = 0; p <= width; p++) {
            const filled = rows.some(r => p < r.raw.length && !/\s/.test(r.raw[p]));
            if (filled && !cur) cur = { start: p, end: p + 1 };
            else if (filled) cur.end = p + 1;
            else if (cur) {
                cols.push(cur);
                cur = null;
            }
        }
        // Every row with the same number of words, but the gaps give another
        // number of columns: the columns are the word positions.
        const n = rows[0].tokens.length;
        const byPosition = rows.every(r => r.tokens.length === n) && cols.length !== n;
        if (byPosition) {
            cols = Array.from({ length: n }, (_, k) => ({
                start: Math.min(...rows.map(r => r.tokens[k].start)),
                end: Math.max(...rows.map(r => r.tokens[k].end)),
            }));
        }
        return { cols, byPosition };
    }

    const overlap = (a, b) => Math.max(0, Math.min(a.end, b.end) - Math.max(a.start, b.start));
    const gap = (a, b) => Math.max(0, b.start - a.end, a.start - b.end);

    // The most header lines a stacked header may have.
    const MAX_STACK = 8;

    /**
     * findStack finds a table header stacked over two or more lines whose
     * top line is lines[i] (#508): lines with no digit that aren't label:
     * value lines (separator lines may come between and under them), then
     * table rows with a digit. The bottom header line has two or more words
     * and lines up with the first row, as a one-line header must (aligned).
     * Every line above it must sit over the rows' columns (stackLineFits),
     * so a banner or a label value line above a table stays a line of its
     * own. No header line holds a ":", a ";" or a ".." run (a label: value,
     * comment or dot leader line), and no line above the bottom one reads
     * differently where it occurs again (bodies: a value, which promoteText
     * makes data). Returns {lines, headers, span}, lines being the header and
     * separator lines in order, or null.
     */
    function findStack(lines, i, bodies) {
        if (lines[i].kind !== 'text') return null;
        let j = i;
        while (j < lines.length && j - i < MAX_STACK && (lines[j].kind === 'text' || lines[j].kind === 'sep')) j++;
        const headers = lines.slice(i, j).filter(l => l.kind === 'text');
        const bottom = headers[headers.length - 1];
        if (headers.length < 2 || bottom.tokens.length < 2) return null;
        if (!lines[j] || !lines[j].hasDigit) return null;
        if (headers.some(h => /[:;]|\.\./.test(h.body))) return null;
        if (bodies && headers.slice(0, -1).some(h => varies(h, bodies))) return null;
        const rows = stackRows(lines, j);
        if (rows.length === 0 || !aligned(bottom, rows[0])) return null;
        const { cols } = rowColumns(rows);
        const rowIndent = rows[0].indent.length;
        if (!headers.slice(0, -1).every(h => stackLineFits(h, cols, rowIndent))) return null;
        return { lines: lines.slice(i, j), headers, span: j - i };
    }

    // textKey is the key promoteText compares a text line's occurrences by.
    const textKey = L => `${L.indent}|${L.tokens[0].text}`;

    /** varies: L's lead word is an anchor and what follows it differs between its occurrences (promoteText makes it data). */
    function varies(L, bodies) {
        return L.tokens.length >= 2 && isAnchor(L.tokens[0].text) && (bodies.get(textKey(L)) || new Set()).size > 1;
    }

    /** textBodies is, per textKey, the bodies of every text line with it in every sample. */
    function textBodies(all) {
        const bodies = new Map();
        all.forEach(lines => lines.forEach(L => {
            if (L.kind !== 'text') return;
            if (!bodies.has(textKey(L))) bodies.set(textKey(L), new Set());
            bodies.get(textKey(L)).add(L.body);
        }));
        return bodies;
    }

    /**
     * stackRows is the table rows under a stacked header: tableRows, up to
     * the first row that ends the table by its structure: it holds a word
     * ending in ";", it has fewer than half the first row's words, or it
     * starts with a plain word where the first row starts with a value
     * ("Total 400 600"). So a summary line under the table ("online cm 3 ;
     * offline cm 0") stays a line of its own. A row with the same token
     * types as a row already taken is always a row, and the table never
     * ends where the lines left would repeat a shape (the table's, or one
     * among themselves): those lines would be a second table matching the
     * same rows.
     */
    function stackRows(lines, j) {
        const rows = tableRows(lines, j);
        if (rows.length === 0) return rows;
        const first = rows[0];
        const sig = r => r.tokens.map(t => tokType(t.text)).join(',');
        const sigs = new Set([sig(first)]);
        const ends = r => r.tokens.some(t => /;$/.test(t.text)) ||
            r.tokens.length * 2 < first.tokens.length ||
            (/\d/.test(first.tokens[0].text) && /^[A-Za-z][A-Za-z_-]*:?$/.test(r.tokens[0].text));
        let k = 1;
        for (; k < rows.length; k++) {
            const r = rows[k];
            if (sigs.has(sig(r))) continue;
            if (ends(r)) {
                const rest = rows.slice(k).map(sig);
                if (!rest.some((x, n) => sigs.has(x) || rest.indexOf(x) !== n)) break;
            }
            sigs.add(sig(r));
        }
        return rows.slice(0, k);
    }

    /**
     * stackLineFits: a header line above the bottom one sits over the rows'
     * columns. It is indented no less than the rows; at most one of its
     * words overlaps two or more columns (a word wider than its column),
     * and two or more overlap exactly one. A single word fits when it
     * overlaps one column and is indented further than the rows (a title at
     * the rows' indent is a banner).
     */
    function stackLineFits(h, cols, rowIndent) {
        if (h.indent.length < rowIndent) return false;
        const hits = h.tokens.map(t => cols.filter(c => overlap(t, c) > 0).length);
        const placed = hits.filter(n => n === 1).length;
        if (h.tokens.length === 1) return placed === 1 && h.indent.length > rowIndent;
        return placed >= 2 && hits.filter(n => n > 1).length <= 1;
    }

    // Header cells: words separated by one space belong together.
    function headerCells(line) {
        const cells = [];
        const re = /\S+(?: \S+)*/g;
        let m;
        while ((m = re.exec(line.raw))) {
            cells.push({ text: m[0], start: m.index, end: m.index + m[0].length, words: tokensOf(line.raw).filter(t => t.start >= m.index && t.end <= m.index + m[0].length) });
        }
        return cells;
    }

    /** nearest is the column of among nearest to span, as {c, d}. */
    function nearest(span, among) {
        return among.reduce((best, c) => {
            const d = gap(span, c);
            return !best || d < best.d ? { c, d } : best;
        }, null);
    }

    /**
     * stackColumns names a table's columns from a stacked header (see
     * tableColumns) and merges a column with no words into its left
     * neighbour where a row's cell spans both. Returns the columns, each
     * with its words in header line order.
     */
    function stackColumns(headers, rows, spans, byPosition) {
        const cols = spans.map(c => Object.assign({ words: [] }, c));
        const take = (c, text, line) => c.words.push({ text, line });
        // Words over columns first; then the words over none.
        const orphans = [];
        headers.forEach((h, line) => headerCells(h).forEach(cell => {
            const over = cols.filter(c => overlap(cell, c) > 0);
            if (over.length === 1) take(over[0], cell.words.map(w => w.text).join(' '), line);
            else if (over.length === 0) orphans.push({ span: cell, text: cell.words.map(w => w.text).join(' '), line });
            else {
                cell.words.forEach(w => {
                    const o = over.filter(c => overlap(w, c) > 0);
                    if (o.length) take(o.reduce((a, b) => (overlap(w, b) > overlap(w, a) ? b : a)), w.text, line);
                    else orphans.push({ span: w, text: w.text, line });
                });
            }
        }));
        // A column is free for a header line's orphan words when no word of
        // that line is over it (before any orphan is placed: the orphans of
        // several lines can name one column, "WTR" over "(sec)").
        const used = headers.map((h, line) => new Set(cols.filter(c => c.words.some(w => w.line === line))));
        orphans.forEach(o => {
            const left = cols.filter(c => c.end <= o.span.start).pop();
            const right = cols.find(c => c.start >= o.span.end);
            const free = [left, right].filter(c => c && !used[o.line].has(c));
            const near = free.length ? nearest(o.span, free) : null;
            const close = nearest(o.span, cols);
            const c = near ? near.c : close && close.d <= 1 ? close.c : null;
            if (c) take(c, o.text, o.line);
        });
        cols.forEach(c => c.words.sort((a, b) => a.line - b.line));
        if (byPosition) return cols.map(c => Object.assign(c, { words: c.words.map(w => w.text) }));
        // A column still with no words joins its left neighbour only when a
        // row's cell runs across them with a single space.
        const merged = [];
        cols.forEach(c => {
            const prev = merged[merged.length - 1];
            const oneSpace = prev && rows.some(r => {
                const inPrev = r.tokens.filter(t => t.start >= prev.start && t.start < prev.end);
                const inC = r.tokens.filter(t => t.start >= c.start && t.start < c.end);
                return inPrev.length && inC.length && inC[0].start - inPrev[inPrev.length - 1].end === 1;
            });
            if (c.words.length === 0 && oneSpace) prev.end = c.end;
            else merged.push(c);
        });
        return merged.map(c => Object.assign(c, { words: c.words.map(w => w.text) }));
    }

    /**
     * tableColumns splits a table's rows into columns where every row has a
     * space, names them from the header, and returns the columns and each
     * row's cells ({name: text}).
     *
     * header is one header line, or a stacked header's lines top to bottom
     * (#508). A column's name is the words over it on every header line, top
     * to bottom ("RxPwr" over "(dBmv)" is rxpwr_dbmv).
     *
     * One header line: a column with no header word over it is part of the
     * column to its left (a cell value with spaces).
     *
     * Stacked header (stackColumns): a word that overlaps several columns
     * belongs to the one it overlaps most. A word over no column belongs to
     * the nearer of the columns either side of it that no word of its own
     * line is over, at any distance ("WTR" right of its values); else to
     * the nearest column when it is at most one space away; else to none (a
     * header column with no data under it gives no variable). A column
     * still with no words is part of the column to its left only when some
     * row has a single space between them; else it is a column of its own,
     * col<i>.
     */
    function tableColumns(header, rows) {
        const spans = rowColumns(rows);
        const byPosition = spans.byPosition;
        let cols = spans.cols;
        const headers = !header ? [] : Array.isArray(header) ? header : [header];
        if (headers.length > 1) {
            cols = stackColumns(headers, rows, cols, byPosition);
        } else if (headers.length) {
            const cells = headerCells(headers[0]);
            const merged = [];
            cols.forEach(c => {
                if (!byPosition && merged.length && !cells.some(h => overlap(h, c) > 0)) {
                    merged[merged.length - 1].end = c.end;
                } else {
                    merged.push(Object.assign({ words: [] }, c));
                }
            });
            cols = merged;
            cells.forEach(h => {
                const over = cols.filter(c => overlap(h, c) > 0);
                const c = over.length <= 1 ? over[0] || nearest(h, cols).c : null;
                if (c) c.words.push(...h.words.map(w => w.text));
                else h.words.forEach(w => (cols.find(col => overlap(w, col) > 0) || nearest(w, over).c).words.push(w.text));
            });
        }
        const used = new Set();
        cols.forEach((c, i) => {
            let name = (c.words && snake(c.words.join(' '))) || `col${i + 1}`;
            const base = name;
            for (let k = 2; used.has(name); k++) name = `${base}_${k}`;
            used.add(name);
            c.name = name;
        });
        const cellRows = rows.map(r => {
            const cells = {};
            r.tokens.forEach((t, k) => {
                const c = byPosition ? cols[k] : cols.find(col => t.start >= col.start && t.start < col.end) || cols[cols.length - 1];
                (cells[c.name] = cells[c.name] || []).push(t.text);
            });
            return { line: r, cells };
        });
        return { names: cols.map(c => c.name), rows: cellRows };
    }

    // ------------------------------------------------------ template model

    /**
     * A template line is {indent, parts}, each part a literal {lit} or a
     * variable {name, type, start?, exclude?}.
     */
    function renderLine(tl) {
        const parts = tl.parts.map(p => {
            if (p.lit !== undefined) return xmlText(p.lit);
            let s = `{{ ${p.name}${CAPTURE[p.type]}`;
            if (p.exclude) s += ` | exclude("${p.exclude}")`;
            if (p.start) s += ' | _start_';
            return s + ' }}';
        });
        if (tl.startIndicator) parts.push('{{ _start_ }}');
        return tl.indent + parts.join(' ');
    }

    // Literal sample text in a template is XML text, so "&", "<" and ">"
    // are written as entities (a bare "<" would start a tag), which gottp
    // and Python TTP both read back as the text.
    const xmlText = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

    // Words that aren't written as literal template text (#493): those
    // holding "{{" or "}}", which TTP reads as a variable's bounds and which
    // can't be escaped. Such a word is captured on a data line and ignored
    // with a literal ignore("<regex>") on a void line (gate 1's
    // ignore-pattern rule allows a literal regex). Tag-like text ("<group>",
    // "</b>", "<br/>") is written as escaped literal text (xmlText): gottp
    // and Python TTP read &lt;b&gt; as text, not as a tag, and gottp's
    // unknown-tag warning skips it (#499).
    const UNSAFE = /\{\{|\}\}/;
    // ignoreLiteral is {{ ignore("<tok as a literal regex>") }}, or null
    // when tok can't be written in one: "|" splits the variable's
    // functions, and a word holding both quote characters can't be quoted.
    // A word with '"' is quoted with "'". gottp and Python TTP 0.10.1 both
    // match these literally.
    function ignoreLiteral(tok) {
        if (tok.includes('|')) return null;
        const q = tok.includes('"') ? "'" : '"';
        if (tok.includes(q)) return null;
        // Each metacharacter is escaped with a backslash, and every
        // backslash in the regex is written twice in the argument, as
        // sepRegex's are.
        const re = tok.replace(/[.*+?^${}()[\]<>\\]/g, '\\$&').replace(/\\/g, '\\\\');
        return `{{ ignore(${q}${xmlText(re)}${q}) }}`;
    }

    function simRegex(tl) {
        const esc = s => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
        const parts = tl.parts.map(p => (p.lit !== undefined ? esc(p.lit) : `(${SIM[p.type]})`));
        return new RegExp('^' + esc(tl.indent) + parts.join('[ \\t]+') + '[ \\t]*$');
    }

    /** Group: {name, list, lines: [templateLine], children: [Group], key}. */
    function newGroup(name, list) {
        return { name, list, lines: [], children: [] };
    }

    function uniqueName(group, want) {
        group.names = group.names || new Set();
        let name = want || 'value';
        const base = name;
        for (let k = 2; group.names.has(name); k++) name = `${base}_${k}`;
        group.names.add(name);
        return name;
    }

    // The most words a statement value's name takes from its segment.
    const SEGMENT_WORDS = 3;

    /**
     * stmtLines turns a cluster of statement lines (one key) into template
     * lines: words the same in every line stay literal, everything else is
     * captured, and digit-bearing tokens are always captured. Lines whose
     * word counts differ keep their lead literal and capture the rest as one
     * ORPHRASE (anchored by the lead).
     */
    function stmtLines(group, cluster) {
        const first = cluster.lines[0];
        const leadLen = cluster.leadLen;
        const leadName = snake(cluster.leadText) || '';
        const counts = new Set(cluster.lines.map(l => l.tokens.length));
        const out = [];
        const leadParts = first.tokens.slice(0, leadLen).map(t => ({ lit: t.text }));
        // A label: value line seen once can't tell fixed words from values:
        // its whole value is captured.
        if (cluster.kv && cluster.lines.length === 1 && first.tokens.length > leadLen) counts.add(-1);
        const anchored = first.tokens.slice(0, leadLen).some(t => isAnchor(t.text));
        if (counts.size > 1 && leadLen > 0 && anchored) {
            const rest = cluster.lines.map(l => l.tokens.slice(leadLen).map(t => t.text));
            if (rest.every(r => r.length > 0)) {
                const multi = rest.some(r => r.length > 1);
                const type = multi ? 'phrase' : colType(rest.map(r => tokType(r[0])));
                out.push({ indent: first.indent, parts: leadParts.concat([{ name: uniqueName(group, leadName), type }]) });
                return out;
            }
            // Some lines have nothing after the lead: split by count.
        }
        const byCount = new Map();
        cluster.lines.forEach(l => {
            const k = l.tokens.length;
            if (!byCount.has(k)) byCount.set(k, []);
            byCount.get(k).push(l);
        });
        // Lines of one key with different word counts are alternatives: a
        // value in the same role keeps the same name in each.
        const shared = new Map();
        byCount.forEach(ls => {
            const inLine = new Set();
            const n = ls[0].tokens.length;
            const parts = [];
            for (let p = 0; p < n; p++) {
                const vals = ls.map(l => l.tokens[p].text);
                const constant = vals.every(v => v === vals[0]);
                if (p < leadLen || (constant && !/\d/.test(vals[0]) && !UNSAFE.test(vals[0]))) {
                    parts.push({ lit: vals[0] });
                } else {
                    parts.push({ type: colType(vals.map(tokType)), vals });
                }
            }
            if (!parts.some(p => p.lit === undefined)) {
                // Nothing varies: capture what follows the lead.
                const from = Math.max(leadLen, 1);
                if (from >= n) return; // a lone word: leave it to the void group
                const rest = parts.splice(from);
                if (rest.length > 1 && !parts.some(q => isAnchor(q.lit))) {
                    // No word to anchor a phrase: capture each word.
                    rest.forEach((q, k) => parts.push({ type: colType(ls.map(l => tokType(l.tokens[from + k].text))), vals: [] }));
                } else {
                    const vals = ls.map(l => l.tokens.slice(from).map(t => t.text).join(' '));
                    parts.push({ type: rest.length > 1 ? 'phrase' : colType(vals.map(tokType)), vals });
                }
            }
            // Names: the label of a label: value line; the words before the
            // value in its own segment, with the unit word after a number
            // ("MTU 1500 bytes," → mtu_bytes); else the word after a number
            // ("5 minute", "12 no buffer"); else the nearest literal word
            // before; else the lead.
            const nvars = parts.filter(p => p.lit === undefined).length;
            parts.forEach((p, idx) => {
                if (p.lit !== undefined) return;
                const word = s => s && s.lit !== undefined && /^[A-Za-z][A-Za-z_-]*[,.:;]?$/.test(s.lit) ? snake(s.lit) : '';
                const next = word(parts[idx + 1]);
                // The segment: back to the previous value or a ";", "," or "|"
                // ("online cm 3 ; offline cm 0" → online_cm, offline_cm), at
                // most SEGMENT_WORDS words, stop words left out.
                const seg = [];
                for (let b = idx - 1; b >= 0 && seg.length < SEGMENT_WORDS; b--) {
                    const q = parts[b];
                    if (q.lit === undefined || /[;,|]$/.test(q.lit)) break;
                    const w = word(q);
                    if (w && !STOPWORDS.has(w) && w.length > 1) seg.unshift(w);
                }
                // A word after a number is its unit when it ends the segment
                // ("2 weeks,", "3 days" at the end); one followed by another
                // value labels that value ("used 4 free 12").
                const after = parts[idx + 2];
                const unit = next && ['int', 'sint', 'float'].includes(p.type) &&
                    (!after || /[;,|]$/.test(parts[idx + 1].lit) || (after.lit !== undefined && /^[;,|]/.test(after.lit))) ? next : '';
                let prev = '';
                for (let b = idx - 1; b >= 0; b--) {
                    const w = word(parts[b]);
                    if (w && !STOPWORDS.has(w) && w.length > 1) {
                        prev = w;
                        break;
                    }
                }
                let want;
                if (cluster.kv) want = nvars > 1 && next && p.type !== 'word' ? `${leadName}_${next}` : leadName;
                else if (seg.length || unit) want = seg.concat(unit ? [unit] : []).join('_');
                else if (next && ['int', 'sint', 'float'].includes(p.type)) want = next;
                else want = prev || leadName || (next && !STOPWORDS.has(next) ? next : '') || cluster.fallbackName || 'value';
                if (shared.has(want) && !inLine.has(shared.get(want))) {
                    p.name = shared.get(want);
                } else {
                    p.name = uniqueName(group, want);
                    if (!shared.has(want)) shared.set(want, p.name);
                }
                inLine.add(p.name);
                delete p.vals;
            });
            out.push({ indent: ls[0].indent, parts });
        });
        return out;
    }

    /** clusterKey groups statement lines that one template line should match. */
    function stmtKey(L) {
        if (L.kv) {
            const leadTokens = tokensOf(L.raw).findIndex(t => t.text.includes(L.kv.sep));
            const leadLen = leadTokens + 1;
            return { key: `kv|${L.indent}|${L.kv.label}|${L.kv.sep}`, leadLen, leadText: L.kv.label, kv: true };
        }
        const t0 = L.tokens[0].text;
        if (!/\d/.test(t0) && !UNSAFE.test(t0)) {
            return { key: `w|${L.indent}|${t0}`, leadLen: 1, leadText: t0.replace(/[,.:;]$/, '') };
        }
        return { key: `t|${L.indent}|${L.tokens.map(t => tokType(t.text)).join(',')}`, leadLen: 0, leadText: '' };
    }

    function addCluster(clusters, L, order) {
        const k = stmtKey(L);
        if (!clusters.has(k.key)) {
            clusters.set(k.key, Object.assign(k, { lines: [], order: order.n++ }));
        }
        clusters.get(k.key).lines.push(L);
        return k.key;
    }

    /**
     * build turns the structure of every sample into the template. ctx
     * collects the void lines (one void group at the top).
     */
    function buildHeuristic(samples) {
        const ctx = { voids: new Map(), voidLines: [], groupNames: new Set() };
        const all = samples.map(s => splitLines(s.text).map((raw, i) => lineInfo(raw, s.name, i)));
        promoteText(all);
        const perSample = all.map(lines => structure(lines, 0));
        const top = buildLevel(ctx, perSample.map(items => [items]), 1);
        return { ctx, groups: top };
    }

    /**
     * promoteText makes a line with no digit data, not a header or banner,
     * when its first word also leads a data line at the same indent, or when
     * what follows that word differs between its occurrences (a value, such
     * as " description uplink to core"). Lines that are the same everywhere
     * stay ignorable text.
     */
    function promoteText(all) {
        // Headers: two or more words, and the next line (past separators)
        // has two or more words starting or ending where the header's do.
        // The aligned lines under a header are rows, even with no digit.
        const headers = new Set();
        // Stacked headers first, before any line is promoted: their lines
        // stay text (void lines), and structure() reads them from the top
        // line's stack. A line promoteText would make data (its body
        // varies) is no stacked header line.
        const textAll = textBodies(all);
        all.forEach(lines => {
            for (let i = 0; i < lines.length; i++) {
                const st = findStack(lines, i, textAll);
                if (!st) continue;
                lines[i].stack = st;
                st.headers.forEach(h => headers.add(h));
                i += st.span - 1;
            }
        });
        all.forEach(lines => {
            for (let i = 0; i < lines.length; i++) {
                const H = lines[i];
                if (H.kind !== 'text' || H.tokens.length < 2 || headers.has(H)) continue;
                let j = i + 1;
                while (j < lines.length && lines[j].kind === 'sep') j++;
                const isRow = R => R && (R.kind === 'text' || R.kind === 'data') && !R.kv && R.tokens.length >= 2 && aligned(H, R);
                if (!isRow(lines[j])) continue;
                headers.add(H);
                for (; isRow(lines[j]); j++) lines[j].kind = 'data';
            }
        });
        const key = L => `${L.indent}|${L.tokens[0].text}`;
        const dataKeys = new Set();
        const bodies = new Map();
        all.forEach(lines => lines.forEach(L => {
            if (L.kind === 'data') dataKeys.add(key(L));
            if (L.kind === 'text') {
                if (!bodies.has(key(L))) bodies.set(key(L), new Set());
                bodies.get(key(L)).add(L.body);
            }
        }));
        all.forEach(lines => lines.forEach(L => {
            if (L.kind === 'text' && L.tokens.length >= 2 && !headers.has(L) && isAnchor(L.tokens[0].text) &&
                (dataKeys.has(key(L)) || bodies.get(key(L)).size > 1)) L.kind = 'data';
        }));
    }

    /** aligned: two or more of H's words start or end where one of R's words does. */
    function aligned(H, R) {
        const starts = new Set(R.tokens.map(t => t.start));
        const ends = new Set(R.tokens.map(t => t.end));
        return H.tokens.filter(t => starts.has(t.start) || ends.has(t.end)).length >= 2;
    }

    function groupName(ctx, want) {
        let name = snake(want) || 'records';
        const base = name;
        for (let k = 2; ctx.groupNames.has(name); k++) name = `${base}_${k}`;
        ctx.groupNames.add(name);
        return name;
    }

    function addVoid(ctx, L, sep) {
        let text;
        if (sep) {
            const parts = L.tokens.map(t => sepRegex(t.text));
            text = parts.every(Boolean) ? L.indent + parts.map(r => `{{ ignore("${r}") }}`).join(' ') : `${L.indent}${L.body} {{ _start_ }}`;
        } else {
            const parts = L.tokens.map(t => (UNSAFE.test(t.text) ? ignoreLiteral(t.text) : xmlText(t.text)));
            if (parts.some(p => p === null)) return;
            text = `${L.indent}${parts.join(' ')} {{ _start_ }}`;
        }
        if (!ctx.voids.has(text)) {
            ctx.voids.set(text, true);
        }
        ctx.voidLines.push(L);
    }

    /**
     * buildLevel builds the groups for one level. instances is, per sample,
     * a list of item lists: each list is one occurrence of the enclosing
     * section's body (or the whole sample at the top level).
     */
    function buildLevel(ctx, instances, depth, parent) {
        const groups = [];
        const sections = new Map();
        const tables = new Map();
        const stmts = new Map();
        const order = { n: 0 };
        const stmtRuns = []; // per instance: ordered cluster keys
        instances.forEach(list => list.forEach(items => {
            const run = [];
            items.forEach(it => {
                if (it.kind === 'void') addVoid(ctx, it.line, false);
                else if (it.kind === 'sep') addVoid(ctx, it.line, true);
                else if (it.kind === 'section') {
                    const k = stmtKey(it.start);
                    // Starts with a lead word group by it; others by the type of
                    // their first token, so "Gi0/0 is up, ..." and "Gi0/1 is
                    // administratively down, ..." share one group.
                    const key = k.leadLen > 0 ? k.key : `t|${it.start.indent}|${tokType(it.start.tokens[0].text)}`;
                    if (!sections.has(key)) sections.set(key, Object.assign(k, { order: order.n++, starts: [], bodies: [] }));
                    const sec = sections.get(key);
                    sec.starts.push(it.start);
                    sec.bodies.push(it.body);
                } else if (it.kind === 'table') {
                    // A stacked header's lines are void items already.
                    if (it.header && !it.headers) addVoid(ctx, it.header, false);
                    // A header's first word and word count (each line's, when
                    // stacked): a column renamed in another software version is
                    // still the same table.
                    const key = it.header ? 'h|' + (it.headers || [it.header]).map(h => `${h.indent}|${h.tokens[0].text}|${h.tokens.length}`).join('/') : 'r|' + it.rows[0].indent + '|' + it.rows[0].tokens.map(t => tokType(t.text)).join(',');
                    if (!tables.has(key)) tables.set(key, { order: order.n++, instances: [] });
                    tables.get(key).instances.push(it);
                } else if (it.kind === 'stmt') {
                    run.push(addCluster(stmts, it.line, order));
                }
            });
            stmtRuns.push(run);
        }));

        const ordered = [];
        sections.forEach(s => ordered.push({ order: s.order, build: () => sectionGroup(ctx, s, depth) }));
        tables.forEach(t => ordered.push({ order: t.order, build: () => tableGroup(ctx, t) }));

        if (stmts.size > 0) {
            if (parent) {
                // Inside a section: lines once per section are its own lines;
                // a line repeated in one section gets a list group of its own.
                const repeated = new Set();
                stmtRuns.forEach(run => {
                    const seen = new Set();
                    run.forEach(k => {
                        if (seen.has(k)) repeated.add(k);
                        seen.add(k);
                    });
                });
                stmts.forEach((c, key) => {
                    if (repeated.has(key) && depth <= 3) {
                        ordered.push({
                            order: c.order, build: () => {
                                const g = newGroup(groupName(ctx, plural(c.leadText || 'entry')), true);
                                g.lines = stmtLines(g, c);
                                return g;
                            },
                        });
                    } else {
                        parent.lines.push(...stmtLines(parent, c));
                    }
                });
            } else {
                ordered.push({ order: [...stmts.values()][0].order, build: () => stmtGroups(ctx, stmts, stmtRuns) });
            }
        }
        ordered.sort((a, b) => a.order - b.order).forEach(o => {
            const g = o.build();
            (Array.isArray(g) ? g : [g]).forEach(x => x && groups.push(x));
        });
        return groups;
    }

    /**
     * stmtGroups puts the top-level statement lines in groups. When every
     * sample's statements start with the same line and none repeats, they
     * are one group "info" started by that line. Otherwise each run of
     * statements starting with one line is a group of its own (a list
     * group when that line repeats in a sample).
     */
    function stmtGroups(ctx, stmts, runs) {
        const nonEmpty = runs.filter(r => r.length > 0);
        const firsts = new Set(nonEmpty.map(r => r[0]));
        const repeats = nonEmpty.some(r => new Set(r).size !== r.length);
        if (firsts.size === 1 && !repeats) {
            const g = newGroup(groupName(ctx, 'info'), false);
            const startKey = [...firsts][0];
            const keys = [...stmts.keys()].sort((a, b) => (a === startKey ? -1 : b === startKey ? 1 : stmts.get(a).order - stmts.get(b).order));
            keys.forEach(k => g.lines.push(...stmtLines(g, stmts.get(k))));
            markStarts(g, stmts.get(startKey));
            return [g];
        }
        // Split each run where a line repeats or a known start appears:
        // every distinct first line of a block starts its own group.
        const blocks = new Map(); // start key → {keys:Set, list}
        nonEmpty.forEach(run => {
            let cur = null;
            let seen = new Set();
            run.forEach(k => {
                if (!cur || seen.has(k) || (blocks.has(k) && cur.start !== k)) {
                    if (!blocks.has(k)) blocks.set(k, { start: k, keys: new Set([k]), list: false, count: 0 });
                    cur = blocks.get(k);
                    cur.count++;
                    seen = new Set();
                }
                cur.keys.add(k);
                seen.add(k);
            });
        });
        // A line in two blocks goes to the first block it was seen in.
        const owner = new Map();
        blocks.forEach(b => b.keys.forEach(k => {
            if (!owner.has(k) || k === b.start) owner.set(k, b.start);
        }));
        nonEmpty.forEach(run => {
            const n = new Map();
            run.forEach(k => n.set(k, (n.get(k) || 0) + 1));
            n.forEach((c, k) => {
                if (c > 1 && blocks.has(owner.get(k))) blocks.get(owner.get(k)).list = true;
            });
        });
        const out = [];
        blocks.forEach(b => {
            const c0 = stmts.get(b.start);
            const g = newGroup(groupName(ctx, b.list ? plural(c0.leadText || 'record') : c0.leadText || 'info'), b.list);
            const keys = [...b.keys].filter(k => owner.get(k) === b.start).sort((x, y) => (x === b.start ? -1 : y === b.start ? 1 : stmts.get(x).order - stmts.get(y).order));
            keys.forEach(k => g.lines.push(...stmtLines(g, stmts.get(k))));
            markStarts(g, c0);
            out.push(g);
        });
        return out;
    }

    /** markStarts marks every template line made from the start cluster as a start, when there is more than one. */
    function markStarts(g, cluster) {
        const startLines = g.lines.filter(l => l.parts.length && cluster.lines.some(L => simRegex(l).test(L.raw)));
        if (startLines.length > 1) startLines.forEach(markStart);
    }

    function markStart(tl) {
        const v = tl.parts.find(p => p.lit === undefined);
        if (v) v.start = true;
        else tl.startIndicator = true;
    }

    function sectionGroup(ctx, sec, depth) {
        const lead = sec.leadText ? plural(snake(sec.leadText)) : 'sections';
        const g = newGroup(groupName(ctx, sec.leadText ? snake(sec.leadText) : lead), true);
        const cluster = { lines: sec.starts, leadLen: sec.leadLen, leadText: sec.leadText, kv: sec.kv, fallbackName: 'name' };
        g.lines = stmtLines(g, cluster);
        if (g.lines.length === 0) {
            // A start with no value: capture its last word.
            const L = sec.starts[0];
            g.lines = [{ indent: L.indent, parts: L.tokens.slice(0, -1).map(t => (UNSAFE.test(t.text) ? { name: uniqueName(g, 'text'), type: 'word' } : { lit: t.text })).concat([{ name: uniqueName(g, snake(L.tokens[0].text) || 'name'), type: 'word' }]) }];
        }
        if (g.lines.length > 1) g.lines.forEach(markStart);
        const children = buildLevel(ctx, [sec.bodies], depth + 1, g);
        g.children.push(...children);
        return g;
    }

    function tableGroup(ctx, t) {
        const header = t.instances[0].header;
        const cols = t.instances.map(it => tableColumns(it.headers || it.header, it.rows));
        // The same number of columns as the first sample's: its names.
        cols.slice(1).forEach(c => {
            if (c.names.length !== cols[0].names.length) return;
            const to = new Map(c.names.map((n, k) => [n, cols[0].names[k]]));
            c.names = cols[0].names;
            c.rows.forEach(r => {
                r.cells = Object.fromEntries(Object.entries(r.cells).map(([n, v]) => [to.get(n), v]));
            });
        });
        const firstName = cols[0].names[0];
        const g = newGroup(groupName(ctx, header ? plural(firstName) : 'rows'), true);
        // Column types over every row of every sample.
        const values = new Map();
        cols.forEach(c => c.rows.forEach(r => Object.entries(r.cells).forEach(([n, toks]) => {
            if (!values.has(n)) values.set(n, []);
            values.get(n).push(toks);
        })));
        const types = new Map();
        values.forEach((vals, n) => {
            types.set(n, vals.some(v => v.length > 1) ? 'phrase' : colType(vals.map(v => tokType(v[0]))));
        });
        // One template line per shape (indent and the columns present).
        const shapes = new Map();
        cols.forEach(c => c.rows.forEach(r => {
            const present = Object.keys(r.cells);
            const order = c.names.filter(n => present.includes(n));
            const key = r.line.indent + '|' + order.join(',');
            if (!shapes.has(key)) shapes.set(key, { indent: r.line.indent, order });
        }));
        shapes.forEach(s => {
            g.lines.push({ indent: s.indent, parts: s.order.map(n => ({ name: uniqueNameOnce(g, n), type: types.get(n) })) });
        });
        if (g.lines.length > 1) g.lines.forEach(markStart);
        return g;
    }

    function uniqueNameOnce(g, n) {
        g.names = g.names || new Set();
        g.names.add(n);
        return n;
    }

    /**
     * placeExcludes adds exclude("<word>") to a data line that would also
     * match a line the void group ignores (the fake header record), on the
     * first variable that captures a plain word there.
     */
    function placeExcludes(ctx, groups) {
        const walk = gs => gs.forEach(g => {
            g.lines.forEach(tl => {
                const re = simRegex(tl);
                ctx.voidLines.forEach(L => {
                    const m = L.raw.match(re);
                    if (!m) return;
                    const vars = tl.parts.filter(p => p.lit === undefined);
                    // One exclude per header: skip a header an exclude already drops.
                    if (vars.some((p, i) => p.exclude && m[i + 1] && m[i + 1].includes(p.exclude))) return;
                    for (let i = 0; i < vars.length; i++) {
                        const v = m[i + 1];
                        if (v && !vars[i].exclude && /^[A-Za-z][A-Za-z0-9 _/-]*$/.test(v)) {
                            vars[i].exclude = v.split(' ')[0];
                            break;
                        }
                    }
                });
            });
            walk(g.children);
        });
        walk(groups);
    }

    function renderGroup(g, out) {
        if (g.lines.length === 0 && g.children.length === 0) return;
        out.push(`<group name="${g.name}${g.list ? '*' : ''}">`);
        g.lines.forEach(tl => out.push(renderLine(tl)));
        g.children.forEach(c => renderGroup(c, out));
        out.push('</group>');
    }

    /**
     * heuristicTemplate builds a template from every sample: a string, an
     * array of strings, or [{name, text}]. Headers, separators and banners
     * (lines with no digit that aren't label: value lines) are ignored by
     * one void group; tables, label: value blocks, statements and indented
     * sections become groups. No <template> wrapper: the engine returns
     * every top-level group without one.
     * @returns {string}
     */
    function heuristicTemplate(samples) {
        const list = normalizeSamples(samples);
        const { ctx, groups } = buildHeuristic(list);
        placeExcludes(ctx, groups);
        const out = [];
        if (ctx.voids.size > 0) {
            out.push('<group void="">', ...ctx.voids.keys(), '</group>');
        }
        groups.forEach(g => renderGroup(g, out));
        return out.join('\n') + (out.length ? '\n' : '');
    }

    // ------------------------------------------------- checking candidates

    /** Gate 1's rule ids (parser/gate1.go). Any other rule is gate 2's or the check's. */
    const GATE1_RULES = new Set(['compile', 'parse', 'unmatched-line', 'ignore-outside-void', 'ignore-pattern', 'catch-all',
        'uncaptured-digits', 'outside-group', 'double-match', 'dropped-match', 'allowlist', 'input-routing']);
    /** Gate 2's rule ids (parser/gate2.go), with the check's schema-missing. */
    const GATE2_RULES = new Set(['schema-module', 'schema-binding', 'yang-error', 'yang-warning', 'empty-output', 'expect-empty', 'input-group-name', 'input-output-shape', 'non-finite-number', 'schema-missing']);

    const SCRATCH = { platform: 'generate', dir: 'generate/unknown/candidate', command: 'candidate' };
    const SCRATCH_ID = '00000000-0000-4000-8000-000000000000';
    const enc = s => new TextEncoder().encode(s);
    const dec = b => (typeof b === 'string' ? b : new TextDecoder().decode(b));
    const yamlString = s => JSON.stringify(String(s));

    const latestAllowlist = new WeakMap();

    /**
     * latestAllowlistVersion asks the engine for its newest template
     * allowlist version: a check of a human-made parser is judged against
     * the latest, and the result says which.
     */
    async function latestAllowlistVersion(engine) {
        if (latestAllowlist.has(engine)) return latestAllowlist.get(engine);
        const files = scratchFiles({ samples: [{ name: 'probe', text: 'probe 1\n' }] }, '<group name="probe">\nprobe {{ n | DIGIT }}\n</group>\n', { generator: 'human' });
        const res = await engine.engineCheck(files, SCRATCH.dir);
        const v = res.result && res.result.allowlist_version;
        if (!v) throw new Error(`the engine gave no allowlist version: ${res.error || 'no result'}`);
        latestAllowlist.set(engine, v);
        return v;
    }

    /** scratchFiles is a one-parser library holding the candidate, its samples and schema. */
    function scratchFiles(src, template, prov) {
        const dir = src.dir || SCRATCH.dir;
        const files = Object.assign({}, src.libraryFiles || {
            'library.yaml': enc(`format_version: 1\nid: ${SCRATCH_ID}\nname: generate-scratch\n`),
            [`${SCRATCH.platform}/platform.yaml`]: enc(`platform: ${SCRATCH.platform}\n`),
        });
        const id = src.identity || { platform: SCRATCH.platform, software_version: 'unknown', command: SCRATCH.command };
        let m = `format_version: 1\nplatform: ${yamlString(id.platform)}\nsoftware_version: ${yamlString(id.software_version)}\n` +
            `command: ${yamlString(id.command)}\ncommand_stem: ${dir.split('/').pop()}\nprovenance:\n  generator: ${prov.generator}\n`;
        if (prov.allowlistVersion) m += `  allowlist_version: ${prov.allowlistVersion}\n`;
        m += 'samples:\n';
        src.samples.forEach(s => {
            m += `  ${s.name}:\n    software_version: unknown\n    version_source: unknown\n`;
            if (s.expect_empty) m += '    expect_empty: true\n';
            files[`${dir}/samples/${s.name}.txt`] = enc(s.text);
        });
        files[`${dir}/manifest.yaml`] = enc(m);
        files[`${dir}/template.ttp`] = enc(template);
        if (src.schema != null) files[`${dir}/schema.yang`] = enc(src.schema);
        return files;
    }

    /**
     * resolveSource turns a candidate source into {samples, schema, ...}:
     * either {samples, schema?} (pasted samples) or {files, parserDir}, a
     * parser of an open library (path → Uint8Array). For a library parser,
     * its samples (with expect_empty, through engine.engineLoad when the
     * engine has it), its schema, its identity and the library's own
     * library.yaml and platform.yaml are used; its manifest and template
     * are not, since the candidate is checked as a generated template.
     */
    async function resolveSource(engine, source) {
        if (source && source.files && source.parserDir) {
            const dir = source.parserDir.replace(/\/+$/, '');
            const files = source.files;
            const get = p => (files[p] === undefined ? undefined : dec(files[p]));
            let entry = null;
            if (engine.engineLoad) {
                const res = await engine.engineLoad(files);
                entry = res.result && (res.result.parsers || []).find(p => p.parser.path === dir);
            }
            let samples;
            if (entry) {
                samples = entry.samples.map(s => ({ name: s.name, text: get(s.path) || '', expect_empty: !!s.expect_empty }));
            } else {
                samples = Object.keys(files).filter(p => p.startsWith(`${dir}/samples/`) && p.endsWith('.txt'))
                    .sort().map(p => ({ name: p.slice(dir.length + 9, -4), text: get(p), expect_empty: false }));
            }
            const platformDir = dir.split('/')[0];
            const libraryFiles = {};
            ['library.yaml', `${platformDir}/platform.yaml`].forEach(p => {
                if (files[p] !== undefined) libraryFiles[p] = files[p];
            });
            const identity = entry ? { platform: entry.parser.platform, software_version: entry.parser.software_version, command: entry.parser.command } : null;
            return {
                samples, schema: source.schema !== undefined ? source.schema : get(`${dir}/schema.yang`),
                dir: identity ? dir : undefined, identity: identity || undefined, libraryFiles: identity ? libraryFiles : undefined,
            };
        }
        const samples = normalizeSamples(source && source.samples !== undefined ? source.samples : source);
        return { samples, schema: source && source.schema != null ? source.schema : undefined };
    }

    /** digitTokens counts the digit-bearing tokens in an output's values. */
    function digitTokens(v) {
        if (v === null || v === undefined) return 0;
        if (Array.isArray(v)) return v.reduce((n, x) => n + digitTokens(x), 0);
        if (typeof v === 'object') return Object.values(v).reduce((n, x) => n + digitTokens(x), 0);
        if (typeof v === 'number') return 1;
        return String(v).split(/\s+/).filter(t => /\d/.test(t)).length;
    }

    /** countGroups counts a template's <group> tags, void ones included. */
    function countGroups(template) {
        return (String(template).match(/<group[\s>]/g) || []).length;
    }

    /**
     * checkCandidate runs a candidate template through the engine: gate 1
     * over every sample (engineCheck, as a generated template, so leaving
     * the allowlist fails), gate 2 when a schema is given, and each
     * sample's output (engineParse). The verdict is the engine's.
     *
     * @param {{engineCheck: Function, engineParse: Function, engineLoad?: Function}} engine
     * @param {object} source {samples: [...], schema?} or {files, parserDir, schema?}
     * @param {string} template
     * @param {object} [opts] {generator: 'heuristic'|'model'|'hybrid' (default 'model'), allowlistVersion}
     * @returns {Promise<CandidateResult>} {template, generator, error, gate1: {passed, failures},
     *   gate2: {passed, failures}|null, failures, warnings, samples: [{sample, unmatched, unmatchedLines,
     *   gate1Passed, gate2Passed, output}], unmatched, capturedDigitTokens, groups, allowlistVersion}.
     *   A sample with no output (the template doesn't compile, or its parse
     *   failed) counts every non-blank line as unmatched. Sample names are
     *   normalizeSamples' for pasted samples.
     */
    async function checkCandidate(engine, source, template, opts = {}) {
        const generator = opts.generator || 'model';
        if (!GENERATORS.has(generator)) {
            throw new Error(`a candidate's generator is heuristic, model or hybrid, not ${JSON.stringify(generator)}: candidates are checked as generated templates`);
        }
        const base = { template, generator, error: '', gate1: { passed: false, failures: [] }, gate2: null, failures: [], warnings: [], samples: [], unmatched: 0, capturedDigitTokens: 0, groups: countGroups(template) };
        let src;
        try {
            src = await resolveSource(engine, source);
        } catch (err) {
            return Object.assign(base, { error: String(err && err.message || err) });
        }
        if (src.samples.length === 0) {
            return Object.assign(base, { error: 'no samples to check the template against' });
        }
        let allowlistVersion = opts.allowlistVersion;
        if (!allowlistVersion) {
            try {
                allowlistVersion = await latestAllowlistVersion(engine);
            } catch (err) {
                return Object.assign(base, { error: String(err.message || err) });
            }
        }
        base.allowlistVersion = allowlistVersion;
        const files = scratchFiles(src, template, { generator, allowlistVersion });
        const dir = src.dir || SCRATCH.dir;
        const res = await engine.engineCheck(files, dir);
        if (res.error || !res.result) {
            const problems = (res.problems || []).map(p => `${p.path}: ${p.message}`).join('; ');
            return Object.assign(base, { error: [res.error || 'the engine gave no result', problems].filter(Boolean).join(': ') });
        }
        const r = res.result;
        const parserLevel = r.failures || [];
        const g1 = parserLevel.filter(f => GATE1_RULES.has(f.rule));
        const g2 = parserLevel.filter(f => GATE2_RULES.has(f.rule));
        const other = parserLevel.filter(f => !GATE1_RULES.has(f.rule) && !GATE2_RULES.has(f.rule));
        let hasGate2 = src.schema != null || g2.length > 0;
        const perSample = [];
        for (const s of r.samples || []) {
            const s1 = (s.gate1 && s.gate1.failures) || [];
            const s2 = (s.gate2 && s.gate2.failures) || [];
            g1.push(...s1);
            g2.push(...s2);
            if (s.gate2) hasGate2 = true;
            const unmatchedLines = s1.filter(f => f.rule === 'unmatched-line').reduce((a, f) => a.concat(f.lines || []), []);
            perSample.push({
                sample: s.sample, unmatched: unmatchedLines.length, unmatchedLines,
                gate1Passed: null,
                gate2Passed: s.gate2 ? s2.length === 0 : null, output: null,
            });
        }
        // Each sample's output, from the engine's parse of it.
        const byName = new Map(src.samples.map(s => [s.name, s]));
        for (const ps of perSample) {
            const s = byName.get(ps.sample);
            if (!s) continue;
            const p = await engine.engineParse(files, dir, s.name, s.text, s.expect_empty);
            if (p.result && p.result.output !== undefined) {
                ps.output = p.result.output;
                base.capturedDigitTokens += digitTokens(p.result.output);
            }
        }
        const parserGate1 = parserLevel.filter(f => GATE1_RULES.has(f.rule)).length === 0;
        perSample.forEach(ps => {
            ps.gate1Passed = parserGate1 && !g1.some(f => f.sample === ps.sample);
            // No output (the template doesn't compile, or the parse failed):
            // nothing matched, so every non-blank line counts as unmatched.
            const s = byName.get(ps.sample);
            if (ps.output === null && s) {
                ps.unmatchedLines = splitLines(s.text).map((l, i) => (l.trim() ? i + 1 : 0)).filter(Boolean);
                ps.unmatched = ps.unmatchedLines.length;
            }
        });
        return Object.assign(base, {
            allowlistVersion: r.allowlist_version || allowlistVersion,
            gate1: { passed: g1.length === 0, failures: g1 },
            gate2: hasGate2 ? { passed: g2.length === 0, failures: g2 } : null,
            failures: g1.concat(g2, other),
            warnings: r.warnings || [],
            samples: perSample,
            unmatched: perSample.reduce((n, s) => n + s.unmatched, 0),
        });
    }

    /**
     * rankCandidates orders checked candidates best first: gate 1 passed;
     * then fewer unmatched lines; then more digit-bearing tokens captured;
     * then fewer groups. Ties keep the input order (heuristic, model,
     * hybrid). A candidate the engine couldn't check comes last.
     */
    function rankCandidates(results) {
        const key = r => [
            r.error ? 2 : r.gate1 && r.gate1.passed ? 0 : 1,
            r.error ? Infinity : r.unmatched || 0,
            -(r.capturedDigitTokens || 0),
            r.groups === undefined ? countGroups(r.template || '') : r.groups,
        ];
        return results.map((r, i) => ({ r, i, k: key(r) })).sort((a, b) => {
            for (let j = 0; j < a.k.length; j++) {
                if (a.k[j] !== b.k[j]) return a.k[j] < b.k[j] ? -1 : 1;
            }
            return a.i - b.i;
        }).map(x => x.r);
    }

    // ------------------------------------------------------------ prompts

    const SYSTEM = `You write TTP (Template Text Parser) templates that turn network device CLI output into structured data.

TEMPLATE RULES (a template that breaks one is rejected)
- Use only <group> tags (attributes name, void="" and method="table"). No <vars>, <macro>, <lookup>, <input>, <output>, <doc>. Every template line is inside a group.
- Copy a data line from the input: keep the fixed words, replace each changing value with {{ name }}. Leading spaces must match the input exactly; runs of spaces between words match any amount of space.
- {{ name }} matches one word. Patterns: DIGIT, WORD, IP, IPV6, PREFIX, PREFIXV6, MAC, ORPHRASE (one or more words), PHRASE, ROW, re("regex"). Types: to_int, to_float. Collecting: joinmatches, to_list.
- Every word holding a digit on a data line must be inside a {{ variable }}. Never write a number into the template as fixed text.
- A line may not capture only ORPHRASE/PHRASE/ROW: it needs a fixed word (two or more letters) or another variable. Never use _line_.
- Headers, separators and banners go in one group with void="": header and banner lines copied word for word ending in {{ _start_ }}; separator lines as {{ ignore("-+") }} for each run of dashes (or "=+").
- If a data line could also match a header line, add exclude("<a header word>") to the data line's first variable. Prefer typed patterns (DIGIT, IP, MAC, re("\\\\S*\\\\d\\\\S*")) that a header can't match.
- No other filters or rewriting (no replace, resub, set, contains, equal). No "|" inside re(): it ends the function.
- A repeating line goes in a list group: <group name="items*">. The group's first line starts each record. In an indented block, the first line is the start ("interface {{ name }}") and the indented lines follow it.
- Lowercase snake_case names. Don't invent fields that are not in the input.
- Output ONLY the template inside one \`\`\`ttp code block. No explanation.`;

    /** Few-shot examples: documentation IPs, invented hosts, allowlist-compliant templates that pass gate 1. */
    const FEWSHOT = [
        {
            input: `Port      Name               Status       Vlan  Duplex  Speed Type
--------  -----------------  -----------  ----  ------  ----- ---------
Gi1/0/1   uplink to core     connected    trunk   full   1000 10/100/1000BaseTX
Gi1/0/2   printer            notconnect   10      auto   auto 10/100/1000BaseTX
Gi1/0/3   ap-lobby           connected    20      full    100 10/100/1000BaseTX`,
            template: `<group void="">
Port Name Status Vlan Duplex Speed Type {{ _start_ }}
{{ ignore("-+") }} {{ ignore("-+") }} {{ ignore("-+") }} {{ ignore("-+") }} {{ ignore("-+") }} {{ ignore("-+") }} {{ ignore("-+") }}
</group>
<group name="ports*">
{{ port | re("\\\\S*\\\\d\\\\S*") }} {{ name | ORPHRASE }} {{ status }} {{ vlan }} {{ duplex }} {{ speed }} {{ type | re("\\\\S*\\\\d\\\\S*") }}
</group>`,
        },
        {
            input: `interface Loopback0
 description router id
 ip address 192.0.2.1 255.255.255.255
!
interface GigabitEthernet0/0/0
 description uplink to lab-core-01
 ip address 198.51.100.1 255.255.255.252
 mtu 9000
!
System uptime: 65 days
Total memory : 16384 MB`,
            template: `<group void="">
! {{ _start_ }}
</group>
<group name="interfaces*">
interface {{ interface }}
 description {{ description | ORPHRASE }}
 ip address {{ ip | IP }} {{ netmask | IP }}
 mtu {{ mtu | DIGIT | to_int }}
</group>
<group name="system">
System uptime: {{ uptime_days | DIGIT | to_int }} days
Total memory : {{ total_memory_mb | DIGIT | to_int }} MB
</group>`,
        },
    ];

    function fence(s, lang = '') {
        return '```' + lang + '\n' + s + '\n```';
    }

    function head(text, maxLines) {
        const lines = splitLines(text);
        return lines.length > maxLines ? lines.slice(0, maxLines).join('\n') + `\n... (${lines.length - maxLines} more lines)` : lines.join('\n');
    }

    /**
     * buildMessages is the chat prompt for a model: the system rules, the
     * few-shot examples, then the samples (each cut to its first
     * opts.maxLines lines, at most opts.maxSamples of them; gate 1 still
     * checks every sample in full).
     * opts: {command, referenceDoc (text), maxDocChars, draft (a template to
     * improve: the hybrid candidate), previous: {template, feedback} (a
     * refine round), fewShot (default true), maxLines (40), maxSamples (3)}.
     * @returns {Array<{role: string, content: string}>}
     */
    function buildMessages(samples, opts = {}) {
        const list = normalizeSamples(samples);
        const maxLines = opts.maxLines || 40;
        const maxSamples = opts.maxSamples || 3;
        const msgs = [{ role: 'system', content: SYSTEM }];
        if (opts.fewShot !== false) {
            FEWSHOT.forEach(ex => {
                msgs.push({ role: 'user', content: 'Write a TTP template for this CLI output:\n' + fence(ex.input) });
                msgs.push({ role: 'assistant', content: fence(ex.template, 'ttp') });
            });
        }
        let user = opts.command ? `CLI command: ${opts.command}\n` : '';
        if (opts.referenceDoc) {
            const max = opts.maxDocChars || 4000;
            const doc = String(opts.referenceDoc);
            user += 'Vendor documentation for this command (excerpt):\n' + fence(doc.length > max ? doc.slice(0, max) + '\n...' : doc) + '\n';
        }
        const shown = list.slice(0, maxSamples);
        if (shown.length <= 1) {
            user += 'Write a TTP template for this CLI output:\n' + fence(head(shown[0] ? shown[0].text : '', maxLines));
        } else {
            user += `Write one TTP template that parses each of these ${shown.length} outputs of the same command:\n` +
                shown.map((s, i) => `Output ${i + 1}:\n` + fence(head(s.text, maxLines))).join('\n');
        }
        if (opts.draft) {
            user += '\n\nStart from this draft template and improve it (keep what already works):\n' + fence(opts.draft, 'ttp');
        }
        if (opts.previous) {
            user += '\n\nYour previous template was:\n' + fence(opts.previous.template, 'ttp') +
                '\n\nProblems with it:\n' + opts.previous.feedback + '\n\nWrite a corrected, complete template.';
        }
        msgs.push({ role: 'user', content: user });
        return msgs;
    }

    const RULE_TEXT = {
        'compile': 'The template does not compile',
        'parse': 'Parsing failed',
        'unmatched-line': 'No template line matches this line (ignore headers with a void group)',
        'ignore-outside-void': 'ignore() is only allowed in a void group',
        'ignore-pattern': 'A void group line may hold only literal words, {{ _start_ }} and ignore("-+")-style separators',
        'catch-all': 'This line captures only ORPHRASE/PHRASE/ROW-like text with no fixed word to anchor it',
        'uncaptured-digits': 'A word with a digit is not inside a variable',
        'outside-group': 'This template line is outside any group',
        'double-match': 'This line is matched by two template lines (add exclude("<header word>") or a typed pattern)',
        'dropped-match': 'This line matched but its values never reach the output (a repeated line needs its own list group)',
        'allowlist': 'The template uses a feature generated templates may not use',
        'input-routing': 'Remove input=: this template reads one command\'s output, so no group routes to a named input',
    };

    /**
     * buildFeedback is the refine message for a model: the current gate 1
     * failures (rule, sample line text, template line) and the person's
     * note. opts: {samples ([{name, text}], to quote the failing lines),
     * maxItems (default 12)}. Returns "" when there's nothing to say.
     * @returns {string}
     */
    function buildFeedback(gate1Failures, userNote, opts = {}) {
        const failures = gate1Failures || [];
        const maxItems = opts.maxItems || 12;
        const texts = new Map(normalizeSamples(opts.samples || []).map(s => [s.name, splitLines(s.text)]));
        (opts.samples || []).forEach(s => {
            if (s && s.name && !texts.has(s.name)) texts.set(s.name, splitLines(String(s.text || '')));
        });
        const out = [];
        failures.slice(0, maxItems).forEach(f => {
            let line = `- ${RULE_TEXT[f.rule] || f.rule}: ${f.message}`;
            if (f.template_line) line += `\n    template line ${f.template_line}: ${f.template_text || ''}`;
            const lines = texts.get(f.sample);
            if (lines && f.lines && f.lines.length) {
                f.lines.slice(0, 3).forEach(n => {
                    if (lines[n - 1] !== undefined) line += `\n    ${f.sample} line ${n}: ${lines[n - 1]}`;
                });
            }
            out.push(line);
        });
        if (failures.length > maxItems) out.push(`- ... and ${failures.length - maxItems} more failures`);
        if (userNote && String(userNote).trim()) out.push('- The user says: ' + String(userNote).trim());
        return out.join('\n');
    }

    /**
     * extractTemplate takes a model's reply and returns the template: the
     * first fenced block holding a <group> (else the first fenced block),
     * with reasoning (<think>...</think>) dropped. An unterminated fence (the
     * model hit its token limit) still gives what it wrote.
     */
    function extractTemplate(text) {
        let t = String(text || '').replace(/<think>[\s\S]*?(<\/think>|$)/g, '');
        const fences = [...t.matchAll(/```[^\n`]*\n([\s\S]*?)```/g)].map(m => m[1]);
        if (fences.length) {
            t = fences.find(f => /<group[\s>]/.test(f)) || fences[0];
        } else {
            t = t.replace(/^[\s\S]*?```[^\n`]*\n/, '');
        }
        return t.replace(/\s+$/, '') + '\n';
    }

    /**
     * @typedef {object} ModelRunner
     * A model behind the Generate panel. js/generate-webllm.js has the
     * WebLLM one; tests use a fake.
     * @property {string} modelId
     * @property {string} [modelVersion]
     * @property {(progress?: (p: {progress: number, text: string}) => void) => Promise<void>} load
     *   Download (or open from cache) and start the model.
     * @property {(messages: Array<{role: string, content: string}>, opts?: {signal?: AbortSignal}) => Promise<string>} generate
     *   The model's reply. Rejects with an AbortError when signal aborts.
     * @property {() => Promise<void>} unload
     */

    /** isModelRunner reports whether r has the ModelRunner methods. */
    function isModelRunner(r) {
        return !!r && ['load', 'generate', 'unload'].every(m => typeof r[m] === 'function');
    }

    /**
     * modelCandidate asks a runner for a template: the prompt from
     * buildMessages(samples, opts), the reply, and the template extracted
     * from it. The runner must be loaded.
     * @returns {Promise<{template: string, reply: string, messages: Array}>}
     */
    async function modelCandidate(runner, samples, opts = {}) {
        if (!isModelRunner(runner)) throw new TypeError('not a ModelRunner');
        const messages = buildMessages(samples, opts);
        const reply = await runner.generate(messages, { signal: opts.signal });
        return { template: extractTemplate(reply), reply, messages };
    }

    // ---------------------------------------------------------- provenance

    const GENERATORS = new Set(['heuristic', 'model', 'hybrid']);

    /**
     * buildProvenance is a generated parser's provenance, with the fields
     * docs/PARSER_LIBRARY.md gives manifest.yaml: {generator, model_id,
     * model_version, generator_version, allowlist_version, reference_doc}.
     * opts: {generator ('heuristic', 'model' or 'hybrid'), runner (a
     * ModelRunner: its modelId and modelVersion), modelId, modelVersion,
     * generatorVersion (default GENERATOR_VERSION), allowlistVersion (from
     * the candidate's check), referenceDoc: {name, hash: 'sha256:<hex>'}}.
     * A heuristic candidate has no model fields. Empty fields are left out.
     *
     * The editor's save (LibrarySteps.saveGenerated → library.SaveGenerated)
     * records all of it, after checking it: the generator, the model's ids,
     * the allowlist version and the reference doc's name and hash.
     */
    function buildProvenance(opts = {}) {
        const generator = opts.generator || 'model';
        if (!GENERATORS.has(generator)) throw new Error(`generator must be heuristic, model or hybrid, not ${JSON.stringify(generator)}`);
        const p = { generator };
        if (generator !== 'heuristic') {
            const modelId = opts.modelId || (opts.runner && opts.runner.modelId);
            const modelVersion = opts.modelVersion || (opts.runner && opts.runner.modelVersion);
            if (modelId) p.model_id = modelId;
            if (modelVersion) p.model_version = modelVersion;
        }
        p.generator_version = opts.generatorVersion || GENERATOR_VERSION;
        if (opts.allowlistVersion) p.allowlist_version = opts.allowlistVersion;
        if (opts.referenceDoc) {
            const { name, hash } = opts.referenceDoc;
            if (!name || !/^sha256:[0-9a-f]{64}$/.test(hash || '')) throw new Error('reference_doc needs a name and a hash sha256:<64 hex digits> (referenceDocHash)');
            p.reference_doc = { name, hash };
        }
        return p;
    }

    /** referenceDocHash is "sha256:<hex>" of a reference doc's text (never its text). */
    async function referenceDocHash(text) {
        const subtle = (typeof crypto !== 'undefined' && crypto.subtle) || (typeof require === 'function' && require('node:crypto').webcrypto.subtle);
        const buf = await subtle.digest('SHA-256', typeof text === 'string' ? enc(text) : text);
        return 'sha256:' + [...new Uint8Array(buf)].map(b => b.toString(16).padStart(2, '0')).join('');
    }

    const api = {
        GENERATOR_VERSION,
        GATE1_RULES,
        GATE2_RULES,
        SYSTEM,
        FEWSHOT,
        normalizeSamples,
        heuristicTemplate,
        checkCandidate,
        latestAllowlistVersion,
        resolveSource,
        scratchFiles,
        SCRATCH,
        rankCandidates,
        countGroups,
        digitTokens,
        buildMessages,
        buildFeedback,
        extractTemplate,
        isModelRunner,
        modelCandidate,
        buildProvenance,
        referenceDocHash,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.GenerateCore = api;
    }
})(typeof window !== 'undefined' ? window : this);
