/**
 * Problems: what the Output pane's Problems and Notes tabs list, and where
 * each one is in the output. blocks (KIND_BLOCKS) says which tab.
 *
 * collectProblems gathers YANG errors and warnings, compile errors, macro
 * warnings, unmatched input lines and, with a library open, the engine's
 * failures, the differences from the approved output and the sample guard's
 * findings, as one list of plain objects. outputRange and pointerRange find
 * a problem's value in the formatted JSON or YAML output, for the wavy
 * markers on Output.
 *
 * Every function here is pure. Loaded as a plain script in the editor
 * (window.EditorProblems) and as a CommonJS module by
 * editor/test/problems.test.js.
 */
(function (root) {
    'use strict';

    const RP = (typeof module !== 'undefined' && module.exports) ? require('./result-path.js') : root;

    const SEVERITY_ORDER = { error: 0, warning: 1, info: 2 };

    /**
     * problem builds a Problem, leaving off every key with no value (never
     * set to undefined).
     */
    function problem(fields) {
        const p = {};
        for (const [k, v] of Object.entries(fields)) {
            if (v !== undefined && v !== null && v !== '') {
                p[k] = v;
            }
        }
        return p;
    }

    /**
     * The 1-based lines of each input with no match, skipping blank lines
     * and lines past the input's text.
     * @param {object|null} sourceMap
     * @param {{[name: string]: string}} inputs
     * @returns {{[name: string]: number[]}}
     */
    function unmatchedLines(sourceMap, inputs) {
        const out = {};
        if (!sourceMap || !sourceMap.Inputs || !inputs) {
            return out;
        }
        for (const [name, m] of Object.entries(sourceMap.Inputs)) {
            if (typeof inputs[name] !== 'string' || !m || !Array.isArray(m.Lines)) {
                continue;
            }
            const text = inputs[name].split('\n');
            const lines = [];
            for (const l of m.Lines) {
                if (!l || l.Matched !== false) {
                    continue;
                }
                const i = l.LineNumber;
                if (!Number.isInteger(i) || i < 0 || i >= text.length || text[i].trim() === '') {
                    continue;
                }
                lines.push(i + 1);
            }
            if (lines.length > 0) {
                out[name] = lines;
            }
        }
        return out;
    }

    /**
     * The ResultPath of the value captured at an input's line and column,
     * through the source map: the match whose [StartCol, EndCol) holds the
     * column (else the line's first match), and, when the match captured
     * field, that field below it. tpl is the match's child template index
     * (templateIndexOf). null when the line or a match isn't there.
     */
    function resultPathAtInput(sourceMap, input, line, column, field) {
        const m = sourceMap && sourceMap.Inputs && sourceMap.Inputs[input];
        if (!m || !Array.isArray(m.Lines) || !Number.isInteger(line) || line < 1) {
            return null;
        }
        const l = m.Lines.find(x => x && x.LineNumber === line - 1) || m.Lines[line - 1];
        if (!l || l.LineNumber !== line - 1 || !Array.isArray(l.Matches) || l.Matches.length === 0) {
            return null;
        }
        const c = (column || 1) - 1;
        const match = l.Matches.find(x => c >= x.StartCol && c < x.EndCol) || l.Matches[0];
        let path = RP.normalizeResultPath(RP.matchResultPath(match));
        if (field && match.Variables && Object.prototype.hasOwnProperty.call(match.Variables, field)) {
            path = RP.childResultPath(path, field);
        }
        return { path, tpl: RP.templateIndexOf(match, sourceMap.TemplateNames) };
    }

    /**
     * The lines gate 1's unmatched-line rule fails in the shown sample, as
     * "<input>\n<line>" keys of the editor's inputs (#886): such a line is
     * a problem, the library row, and not also an unmatched-line note. A
     * multi-input parser's failure names its capture (Failure.input, the
     * input's name); a single-command parser's names none, and is the one
     * input's when the editor has exactly one. Only failures count: a
     * line gate 1 didn't fail (or doesn't name) stays a note.
     */
    function gate1Unmatched(library, inputs) {
        const out = new Set();
        const names = Object.keys(inputs || {});
        for (const f of (library && library.failures) || []) {
            if (!f || f.rule !== 'unmatched-line' || !Array.isArray(f.lines)) {
                continue;
            }
            const input = f.input || (names.length === 1 ? names[0] : null);
            if (!input) {
                continue;
            }
            for (const line of f.lines) {
                out.add(`${input}\n${line}`);
            }
        }
        return out;
    }

    /**
     * unmatchedSplit is, for each input of the main parse, how many of its
     * lines no group matched (an input tab's count, and its red gutter
     * marks) and how many of those gate 1 fails as unmatched-line, which
     * Problems lists instead of Notes (#886, #906): {input: {lines,
     * inProblems}}. src is collectProblems's.
     */
    function unmatchedSplit(src) {
        const s = src || {};
        const failed = gate1Unmatched(s.library, s.inputs);
        const out = {};
        for (const [input, lines] of Object.entries(unmatchedLines(s.sourceMap, s.inputs))) {
            out[input] = { lines: lines.length, inProblems: lines.filter(l => failed.has(`${input}\n${l}`)).length };
        }
        return out;
    }

    /**
     * unmatchedTitle is an unmatched-line count's tooltip (#906): n lines,
     * inProblems of them listed in Problems as gate 1 failures, the rest
     * in Notes.
     */
    function unmatchedTitle(n, inProblems) {
        const k = Math.min(Math.max(inProblems || 0, 0), n);
        const lines = `${n} unmatched line${n === 1 ? '' : 's'}`;
        const gate = `gate 1 fails ${k === 1 ? 'it' : 'them'}`;
        if (k === 0) {
            return `${lines}, listed in Notes`;
        }
        if (k === n) {
            return `${lines}, listed in Problems (${gate})`;
        }
        return `${lines}: ${k} listed in Problems (${gate}), ${n - k} in Notes`;
    }

    /**
     * The differences of a compare result as Problems (warnings): one per
     * difference, at its JSON Pointer. The output may be right and the
     * approval stale, so none is an error.
     */
    function diffProblems(compare) {
        const out = [];
        for (const f of (compare && compare.failures) || []) {
            for (const d of f.differences || []) {
                const at = d.path || '/';
                const p = problem({
                    severity: 'warning', kind: 'diff',
                    message: `differs from approved at ${at}`,
                    detail: diffDetail(d),
                    diffKind: d.kind,
                });
                // "" (the whole output) is a pointer too.
                p.pointer = d.path || '';
                out.push(p);
            }
        }
        return out;
    }

    /** The hover text of a difference: the approved and the output value. */
    function diffDetail(d) {
        const show = v => v === undefined ? '—' : JSON.stringify(v);
        return `differs from approved: approved ${show(d.expected)}, output ${show(d.actual)}`;
    }

    /**
     * The sample guard's findings in the open sample as Problems: infos
     * (they block exports, not editing), each with the actions a person
     * can take from its row. Anonymize is offered only where the
     * anonymizer rewrites the finding's file.
     */
    function guardProblems(guard) {
        const out = [];
        for (const f of (guard && guard.findings) || []) {
            // A multi-input parser's capture (samples/<set>/<input>.txt)
            // too: the anonymizer takes its whole set.
            const anonymizable = !f.report && f.line > 0 && /\/(samples\/[^/]+(\/[^/]+)?\.txt|expected\/[^/]+\.json|evidence\/[^/]+\.txt)$/.test(f.file);
            out.push(problem({
                severity: 'info', kind: 'guard',
                message: `Sample guard: ${f.kind} ${f.preview}`,
                input: guard.input || undefined,
                line: f.line > 0 ? f.line : undefined,
                column: f.line > 0 && f.column > 0 ? f.column : undefined,
                file: f.file,
                finding: f,
                actions: anonymizable ? ['accept', 'anonymize'] : ['accept'],
            }));
        }
        return out;
    }

    /**
     * sampleRunProblems are the problems of an input's other samples
     * (#585): each was parsed on its own (sampleRuns: [{input, sample,
     * inputs, sourceMap, validationResults, error}]), and only its own
     * input's rows count (the other inputs were their shown samples, which
     * the main parse lists). Each row names its sample.
     */
    function sampleRunProblems(runs) {
        const out = [];
        for (const r of runs || []) {
            if (!r || !r.input) {
                continue;
            }
            if (r.error) {
                out.push(problem({ severity: 'error', kind: 'sample', message: `Sample ${r.input}/${r.sample} didn't parse: ${r.error}`, input: r.input, sample: r.sample }));
                continue;
            }
            for (const [group, v] of Object.entries(r.validationResults || {})) {
                for (const [list, severity] of [[v && v.Errors, 'error'], [v && v.Warnings, 'warning']]) {
                    for (const e of list || []) {
                        if (!(e.Line > 0) || e.Input !== r.input) {
                            continue;
                        }
                        out.push(problem({
                            severity, kind: 'yang', message: e.Message || e.message || 'Validation failed', group,
                            field: e.Field || undefined, input: r.input, sample: r.sample, line: e.Line,
                            column: e.Column > 0 ? e.Column : undefined,
                        }));
                    }
                }
            }
            const own = {};
            if (r.inputs && Object.prototype.hasOwnProperty.call(r.inputs, r.input)) {
                own[r.input] = r.inputs[r.input];
            }
            for (const line of unmatchedLines(r.sourceMap, own)[r.input] || []) {
                out.push({ severity: 'info', kind: 'unmatched', message: 'No group matched this line', input: r.input, sample: r.sample, line });
            }
        }
        return out;
    }

    /**
     * Every problem, sorted errors, then warnings, then infos, in source
     * order within each.
     * @param {{validationResults?: object, sourceMap?: object, inputs?: object, compileError?: string|null,
     *   macroMarkers?: Array<{line: number, message: string}>,
     *   library?: {failures: object[], warnings: object[], input: string|null}|null,
     *   generate?: Array<{gate, rule, message, input, line, templateLine}>|null,
     *   compare?: object|null, guard?: {findings: object[], input: string|null}|null,
     *   libraryNote?: string|null, sampleRuns?: object[]|null, shownSamples?: {[input]: string}|null,
     *   inputLabels?: {[input]: string}|null}} src
     *
     * inputLabels names an input as the Input pane does (#905): a
     * single-command library parser's one input is the editor's
     * Default_Input, shown as its sample (e.g. core-1), the name the
     * library's own rows give it. A row on such an input keeps its input
     * (its jump) and gets inputLabel, which problemLocation shows.
     */
    function collectProblems(src) {
        const s = src || {};
        const all = [];
        if (s.compileError) {
            const m = /line (\d+)/i.exec(s.compileError);
            all.push(problem({ severity: 'error', kind: 'compile', message: s.compileError, templateLine: m ? parseInt(m[1], 10) : undefined }));
        }
        for (const [group, r] of Object.entries(s.validationResults || {})) {
            if (!r) {
                continue;
            }
            for (const [list, severity] of [[r.Errors, 'error'], [r.Warnings, 'warning']]) {
                for (const e of list || []) {
                    const located = e.Line > 0;
                    all.push(problem({
                        severity, kind: 'yang', message: e.Message || e.message || 'Validation failed', group,
                        field: e.Field || undefined,
                        input: located ? e.Input : undefined,
                        line: located ? e.Line : undefined,
                        column: located && e.Column > 0 ? e.Column : undefined,
                    }));
                }
            }
        }
        for (const m of s.macroMarkers || []) {
            all.push(problem({ severity: 'warning', kind: 'macro', message: m.message, templateLine: m.line }));
        }
        if (s.library) {
            const lib = s.library;
            for (const [list, severity] of [[lib.failures, 'error'], [lib.warnings, 'warning']]) {
                for (const f of list || []) {
                    const line = (f.lines && f.lines.length) ? f.lines[0] : (f.validation ? f.validation.line : undefined);
                    all.push(problem({
                        severity, kind: 'library', message: `${f.rule}: ${f.message}`,
                        // A multi-input parser's failure names its capture.
                        input: f.input || lib.input || undefined,
                        line: line > 0 ? line : undefined,
                        templateLine: f.template_line || undefined,
                    }));
                }
            }
        }
        if (s.libraryNote) {
            // The library verdict's schema note (#494): the template binds
            // yang= paths with no schema. An info row with no place.
            all.push({ severity: 'info', kind: 'library-note', message: s.libraryNote });
        }
        for (const r of s.generate || []) {
            all.push(problem({
                severity: 'error', kind: 'generate', message: `Generate: gate ${r.gate} ${r.rule}: ${r.message}`,
                input: r.line > 0 ? r.input || undefined : undefined,
                sample: r.line > 0 ? r.inputSample || undefined : undefined,
                line: r.line > 0 ? r.line : undefined,
                templateLine: r.templateLine || undefined,
                row: r,
            }));
        }
        all.push(...diffProblems(s.compare));
        all.push(...guardProblems(s.guard));
        // A line gate 1 fails as unmatched is that problem's row only (#886).
        const failed = gate1Unmatched(s.library, s.inputs);
        for (const [input, lines] of Object.entries(unmatchedLines(s.sourceMap, s.inputs))) {
            for (const line of lines) {
                if (failed.has(`${input}\n${line}`)) {
                    continue;
                }
                all.push({ severity: 'info', kind: 'unmatched', message: 'No group matched this line', input, line });
            }
        }
        all.push(...sampleRunProblems(s.sampleRuns));
        // An input with several samples (#585): the main parse's rows on
        // it are of its shown sample.
        const shown = s.shownSamples || {};
        for (const p of all) {
            if (p.input && p.sample === undefined && Object.prototype.hasOwnProperty.call(shown, p.input) && p.kind !== 'generate') {
                p.sample = shown[p.input];
            }
        }
        const labels = s.inputLabels || {};
        for (const p of all) {
            if (p.input && p.sample === undefined && Object.prototype.hasOwnProperty.call(labels, p.input) && labels[p.input]) {
                p.inputLabel = labels[p.input];
            }
        }
        return all
            .map((p, i) => ({ p, i }))
            .sort((a, b) => (SEVERITY_ORDER[a.p.severity] - SEVERITY_ORDER[b.p.severity]) || (a.i - b.i))
            .map(x => x.p);
    }

    /**
     * The Output pane lists each row in one of two tabs (#867), by one
     * rule: whether it blocks the parser (fails a gate, or blocks Save and
     * approve), never by its colour.
     *
     * - Problems (blocks):
     *   - compile: the template doesn't compile.
     *   - sample: another sample of the input didn't parse.
     *   - library, error: the engine's failures (gate 1, gate 2, engine).
     *   - yang, error or warning: both fail gate 2.
     *   - diff: a difference from the approved output blocks approval.
     *   - generate: the Generate panel's candidate failed a gate.
     * - Notes (passed, worth a look):
     *   - library, warning: gate 1's warnings (Gate1Result.Warnings, e.g.
     *     an allowlist breach of a human-made or human-edited template;
     *     a model-made one's breach is a failure, so a problem).
     *   - macro: a compile warning about a macro, which fails no gate.
     *   - guard: the sample guard's findings (they block exports only).
     *   - unmatched: lines no group matched. With a library open, a line
     *     gate 1's unmatched-line rule fails is that failure's row, a
     *     problem, and not also a note (#886).
     *   - library-note: the verdict's schema note (no gate 2 runs).
     *
     * KIND_BLOCKS is the rule's table: true or false for the whole kind,
     * or by severity. A kind not in it blocks, so a new kind is never
     * hidden among the notes.
     */
    const KIND_BLOCKS = Object.freeze({
        compile: true,
        sample: true,
        library: Object.freeze({ error: true, warning: false }),
        yang: true,
        diff: true,
        generate: true,
        macro: false,
        guard: false,
        unmatched: false,
        'library-note': false,
    });

    /** blocks says whether a problem goes in the Problems tab (true) or in Notes (false): KIND_BLOCKS. */
    function blocks(p) {
        const rule = p ? KIND_BLOCKS[p.kind] : undefined;
        if (typeof rule === 'boolean') {
            return rule;
        }
        if (rule && typeof rule[p.severity] === 'boolean') {
            return rule[p.severity];
        }
        return true;
    }

    /** splitProblems splits collectProblems' rows by blocks, each tab in their order. */
    function splitProblems(all) {
        const out = { problems: [], notes: [] };
        for (const p of all || []) {
            (blocks(p) ? out.problems : out.notes).push(p);
        }
        return out;
    }

    /** The number of problems of each severity. */
    function problemCounts(problems) {
        const c = { errors: 0, warnings: 0, infos: 0 };
        for (const p of problems || []) {
            if (p.severity === 'error') {
                c.errors++;
            } else if (p.severity === 'warning') {
                c.warnings++;
            } else {
                c.infos++;
            }
        }
        return c;
    }

    /**
     * A row's location label: "<input> <line>:<column>" (the input as the
     * Input pane names it, #905), "template line <n>" or "output".
     */
    function problemLocation(p) {
        if (p.input && p.line) {
            return `${p.inputLabel || p.input}${p.sample ? '/' + p.sample : ''} ${p.line}${p.column ? ':' + p.column : ''}`;
        }
        if (p.templateLine) {
            return `template line ${p.templateLine}`;
        }
        if (p.kind === 'diff' && typeof p.pointer === 'string') {
            return `output ${p.pointer || '/'}`;
        }
        return 'output';
    }

    /**
     * The 1-based template line of the <group> tag named group (the same
     * search as the template's YANG markers), or null.
     */
    function templateGroupLine(templateText, group) {
        if (!templateText || !group) {
            return null;
        }
        const re = new RegExp(`<group[^>]*name=["']${String(group).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}["'][^>]*>`, 'i');
        const m = re.exec(templateText);
        if (!m) {
            return null;
        }
        return templateText.slice(0, m.index).split('\n').length;
    }

    // ---- Locating a value in the output --------------------------------

    /** A range on one line: 1-based columns, endColumn just past the end. */
    function lineRange(line, startColumn, endColumn, exact) {
        return { line, startColumn, endColumn: Math.max(endColumn, startColumn + 1), exact };
    }

    /** The whole of a line's text, without its indent or a trailing ",". */
    function wholeLine(lines, line, exact) {
        const t = lines[line - 1] || '';
        const start = t.length - t.trimStart().length;
        const body = t.trimEnd().replace(/,$/, '');
        return lineRange(line, start + 1, body.length + 1, exact);
    }

    /**
     * The range of a JSON key's value on its line (a scanJSONIndex key
     * entry): from just after ": " to the end of the value, without a
     * trailing ",". A container value ("{" or "[") marks its key and the
     * bracket.
     */
    function jsonValueRange(lines, entry) {
        const t = lines[entry.line - 1] || '';
        if (entry.kind !== 'key') {
            return wholeLine(lines, entry.line, true);
        }
        const after = t.slice(entry.endCol - 1);
        const m = /^\s*:\s*/.exec(after);
        if (!m) {
            return wholeLine(lines, entry.line, true);
        }
        const start = entry.endCol + m[0].length;
        const value = t.slice(start - 1).trimEnd().replace(/,$/, '');
        if (value === '{' || value === '[') {
            return lineRange(entry.line, entry.col, start + 1, true);
        }
        return lineRange(entry.line, start, start + value.length, true);
    }

    // The last text scanJSONPointers scanned, and its map.
    let pointerCache = { text: null, map: null };

    /** decodeJSONString reads a JSON string token, or returns its body when it isn't valid. */
    function decodeJSONString(token) {
        try {
            return JSON.parse(token);
        } catch (e) {
            return token.slice(1, -1);
        }
    }

    /**
     * Every value of JSON text by its JSON Pointer (RFC 6901): where its
     * marker goes. A scalar is marked from its first to its last
     * character; a container, from its key (when it has one) to its
     * opening bracket. Lines and columns are 1-based.
     * @param {string} text
     * @returns {Map<string, {line: number, startColumn: number, endColumn: number}>}
     */
    function scanJSONPointers(text) {
        if (pointerCache.text === text) {
            return pointerCache.map;
        }
        const map = new Map();
        const stack = [];
        let line = 1;
        let col = 1;
        let lastKey = null; // {line, col} of the key whose value comes next
        const pointerOfValue = () => {
            const top = stack[stack.length - 1];
            if (!top) {
                return '';
            }
            const token = top.type === 'obj' ? String(top.key) : String(top.idx);
            return top.pointer + '/' + token.replace(/~/g, '~0').replace(/\//g, '~1');
        };
        for (let i = 0; i < text.length; i++) {
            const c = text[i];
            if (c === '\n') {
                line++;
                col = 1;
                continue;
            }
            const top = stack[stack.length - 1];
            if (c === ' ' || c === '\t' || c === '\r' || c === ':') {
                col++;
                continue;
            }
            if (c === ',') {
                if (top && top.type === 'obj') {
                    top.expectKey = true;
                } else if (top) {
                    top.idx++;
                }
                col++;
                continue;
            }
            if (c === '}' || c === ']') {
                stack.pop();
                col++;
                continue;
            }
            if (c === '"' && top && top.type === 'obj' && top.expectKey) {
                let j = i + 1;
                while (j < text.length && text[j] !== '"') {
                    j += text[j] === '\\' ? 2 : 1;
                }
                top.key = decodeJSONString(text.slice(i, j + 1));
                top.expectKey = false;
                lastKey = { line, col };
                col += j + 1 - i;
                i = j;
                continue;
            }
            // A value starts here.
            const pointer = pointerOfValue();
            const key = top && top.type === 'obj' && lastKey && lastKey.line === line ? lastKey : null;
            lastKey = null;
            if (c === '{' || c === '[') {
                if (!map.has(pointer)) {
                    map.set(pointer, { line, startColumn: key ? key.col : col, endColumn: col + 1 });
                }
                stack.push(c === '{' ? { type: 'obj', pointer, expectKey: true, key: null } : { type: 'arr', pointer, idx: 0 });
                col++;
                continue;
            }
            let j = i;
            if (c === '"') {
                j = i + 1;
                while (j < text.length && text[j] !== '"') {
                    j += text[j] === '\\' ? 2 : 1;
                }
                j++;
            } else {
                while (j < text.length && !/[,\]}\s]/.test(text[j])) {
                    j++;
                }
            }
            if (!map.has(pointer)) {
                map.set(pointer, { line, startColumn: col, endColumn: col + (j - i) });
            }
            col += j - i;
            i = j - 1;
        }
        pointerCache = { text, map };
        return map;
    }

    /** The reference tokens of a JSON Pointer, unescaped. "" (the whole document) gives []. */
    function pointerTokens(pointer) {
        if (!pointer) {
            return [];
        }
        return String(pointer).replace(/^\//, '').split('/').map(t => t.replace(/~1/g, '/').replace(/~0/g, '~'));
    }

    /** The parent of a JSON Pointer ("" for a top-level value and for the root). */
    function parentPointer(pointer) {
        const i = String(pointer || '').lastIndexOf('/');
        return i <= 0 ? '' : pointer.slice(0, i);
    }

    // ---- YAML ------------------------------------------------------------
    //
    // The output's YAML is block style (the engine's formatYAML): mappings
    // of "key: value" and sequences of "- item", a sequence under a key at
    // the key's indent or deeper. A node is found by where it starts:
    // {line, col} (both 0-based here), and the key that leads to it.

    function firstCol(t) {
        return t.length - t.trimStart().length;
    }

    function isDash(t, c) {
        return t[c] === '-' && (c + 1 === t.length || t[c + 1] === ' ');
    }

    /** What starts at col of line t: 'seq', 'map', 'empty' or 'scalar'. */
    function yamlNodeKind(t, c) {
        const rest = t.slice(c);
        if (rest.trim() === '') {
            return 'empty';
        }
        if (isDash(t, c)) {
            return 'seq';
        }
        const k = RP.yamlKeyOfLine(rest);
        if (k && firstCol(rest) === 0) {
            return 'map';
        }
        return 'scalar';
    }

    /** The next line after i that isn't blank, or -1. */
    function nextContent(lines, i) {
        for (let j = i + 1; j < lines.length; j++) {
            if (lines[j].trim() !== '') {
                return j;
            }
        }
        return -1;
    }

    /** Where the content after a "- " at (line, col) starts. */
    function itemContent(lines, line, col) {
        const t = lines[line];
        const rest = t.slice(col + 1);
        if (rest.trim() !== '') {
            return { line, col: col + 1 + firstCol(rest) };
        }
        const n = nextContent(lines, line);
        return n >= 0 && firstCol(lines[n]) > col ? { line: n, col: firstCol(lines[n]) } : { line, col: t.length };
    }

    /** The items of the sequence at node: where each "- " is. */
    function yamlItems(lines, node) {
        const items = [{ line: node.line, col: node.col }];
        for (let j = node.line + 1; j < lines.length; j++) {
            const t = lines[j];
            if (t.trim() === '') {
                continue;
            }
            const fc = firstCol(t);
            if (fc < node.col || (fc === node.col && !isDash(t, fc))) {
                break;
            }
            if (fc === node.col) {
                items.push({ line: j, col: fc });
            }
        }
        return items;
    }

    /**
     * The value of key in the mapping at node: where the value starts and
     * the key's place, or null. A key line ends the mapping when it's to
     * the left of it; a "- " at the mapping's own indent is a key's
     * sequence, not the end.
     */
    function yamlMapValue(lines, node, key) {
        for (let j = node.line; j < lines.length; j++) {
            const t = lines[j];
            if (t.trim() === '') {
                continue;
            }
            const fc = j === node.line ? node.col : firstCol(t);
            if (j > node.line && (fc < node.col)) {
                return null;
            }
            if (fc !== node.col || isDash(t, fc)) {
                continue;
            }
            const k = RP.yamlKeyOfLine(t.slice(fc));
            if (!k || k.key !== key) {
                continue;
            }
            const end = fc + k.end;
            const keyAt = { line: j, col: fc, end };
            const rest = t.slice(end);
            if (rest.trim() !== '') {
                return { line: j, col: end + firstCol(rest), key: keyAt };
            }
            const n = nextContent(lines, j);
            if (n >= 0) {
                const nfc = firstCol(lines[n]);
                if (nfc > fc || (nfc === fc && isDash(lines[n], nfc))) {
                    return { line: n, col: nfc, key: keyAt };
                }
            }
            return { line: j, col: t.length, key: keyAt, empty: true };
        }
        return null;
    }

    /** One step down from node: a key of a mapping, or an index of a sequence. */
    function yamlStep(lines, node, step) {
        const t = lines[node.line];
        const kind = node.empty ? 'empty' : yamlNodeKind(t, node.col);
        if (kind === 'seq' && step.index !== undefined) {
            const item = yamlItems(lines, node)[step.index];
            return item ? Object.assign(itemContent(lines, item.line, item.col), { dash: item }) : null;
        }
        if (kind === 'map' && step.key !== undefined) {
            return yamlMapValue(lines, node, step.key);
        }
        return null;
    }

    /** The marker range of a YAML node found by yamlStep. */
    function yamlRange(lines, node) {
        const t = lines[node.line] || '';
        const kind = node.empty ? 'empty' : yamlNodeKind(t, node.col);
        if (kind === 'scalar') {
            return lineRange(node.line + 1, node.col + 1, t.trimEnd().length + 1, true);
        }
        if (node.key) {
            return lineRange(node.key.line + 1, node.key.col + 1, node.key.end + 1, true);
        }
        if (node.dash) {
            const d = lines[node.dash.line];
            return lineRange(node.dash.line + 1, node.dash.col + 1, d.trimEnd().length + 1, true);
        }
        return wholeLine(lines, node.line + 1, true);
    }

    /** The YAML document's root node, or null when the text is blank. */
    function yamlRoot(lines) {
        const n = nextContent(lines, -1);
        return n < 0 ? null : { line: n, col: firstCol(lines[n]) };
    }

    /** Walk steps from node; null when one isn't there. */
    function yamlWalk(lines, node, steps) {
        let at = node;
        for (const step of steps) {
            at = at && yamlStep(lines, at, step);
            if (!at) {
                return null;
            }
        }
        return at;
    }

    /** A ResultPath as steps: each key, then each of its indices. */
    function resultPathSteps(path) {
        const steps = [];
        for (const seg of RP.parseResultPath(path)) {
            steps.push({ key: seg.key });
            for (const i of seg.indices) {
                steps.push({ index: i });
            }
        }
        return steps;
    }

    /** The items of the outermost YAML sequence (one per input), or null when the root isn't one. */
    function yamlOuterItems(lines) {
        const root = yamlRoot(lines);
        if (!root || yamlNodeKind(lines[root.line], root.col) !== 'seq') {
            return null;
        }
        return yamlItems(lines, root).map(item => Object.assign(itemContent(lines, item.line, item.col), { dash: item }));
    }

    /**
     * Where a ResultPath's value is in YAML output, as a marker range
     * ({line, col, endCol}, 1-based), or null. As in JSON, the outermost
     * sequence (the inputs' results) is entered without adding to the
     * path: with tpl, only its tpl-th item is searched, else the first
     * item that has the path.
     * @param {string} text
     * @param {string} path
     * @param {number|null} [tpl]
     */
    function locateYAMLPath(text, path, tpl = null) {
        const r = yamlPathRange(text, path, tpl);
        return r ? { line: r.line, col: r.startColumn, endCol: r.endColumn } : null;
    }

    function yamlPathRange(text, path, tpl) {
        const lines = String(text || '').split('\n');
        const steps = resultPathSteps(path);
        const outer = yamlOuterItems(lines);
        const starts = outer ? (tpl !== null && tpl !== undefined ? [outer[tpl]].filter(Boolean) : outer) : [yamlRoot(lines)].filter(Boolean);
        for (const start of starts) {
            if (steps.length === 0) {
                return yamlRange(lines, start);
            }
            const hit = yamlWalk(lines, start, steps);
            if (hit) {
                return yamlRange(lines, hit);
            }
        }
        return null;
    }

    /**
     * Where the value at a JSON Pointer is in the formatted output (JSON or
     * YAML), as a marker range, or null when it isn't there. "" is the
     * whole output: its first line. Table and CSV give null.
     * @param {string} text
     * @param {'json'|'yaml'|'table'|'csv'} format
     * @param {string} pointer
     */
    function pointerRange(text, format, pointer) {
        const lines = String(text || '').split('\n');
        if (format === 'json') {
            if (!pointer) {
                return wholeLine(lines, 1, true);
            }
            const hit = scanJSONPointers(String(text || '')).get(pointer);
            return hit ? lineRange(hit.line, hit.startColumn, hit.endColumn, true) : null;
        }
        if (format === 'yaml') {
            const root = yamlRoot(lines);
            if (!root) {
                return null;
            }
            if (!pointer) {
                return wholeLine(lines, root.line + 1, true);
            }
            let at = root;
            for (const token of pointerTokens(pointer)) {
                const kind = at.empty ? 'empty' : yamlNodeKind(lines[at.line], at.col);
                const step = kind === 'seq' && /^\d+$/.test(token) ? { index: parseInt(token, 10) } : { key: token };
                at = yamlStep(lines, at, step);
                if (!at) {
                    return null;
                }
            }
            return yamlRange(lines, at);
        }
        return null;
    }

    /**
     * Where a difference from the approved output goes in the output: its
     * value, or for a missing value (only in the approved output) its
     * parent object or array. null when it isn't there or the format has
     * no markers.
     */
    function diffRange(p, text, format) {
        const pointer = p.diffKind === 'missing' ? parentPointer(p.pointer) : p.pointer;
        return pointerRange(text, format, pointer || '');
    }

    /**
     * Where a problem's value is in the formatted output, for its marker:
     * through its input location, the source map and the ResultPath of the
     * value captured there (exact), else the first output line of its
     * group, else line 1 (not exact). Table and CSV give null.
     * @param {object} p - a Problem
     * @param {string} text - the formatted output
     * @param {'json'|'yaml'|'table'|'csv'} format
     * @param {{sourceMap?: object|null, inputNames?: string[], inputOrder?: string[]}} ctx
     * @returns {{line: number, startColumn: number, endColumn: number, exact: boolean}|null}
     */
    function outputRange(p, text, format, ctx) {
        if (format !== 'json' && format !== 'yaml') {
            return null;
        }
        const c = ctx || {};
        const body = String(text || '');
        const lines = body.split('\n');
        // One outer item per input, in the order the engine parses them:
        // ctx.inputOrder (EditorInputs.engineInputOrder) when given, else
        // sorted by name (the engine's order when no group has input=).
        const inputNames = Array.isArray(c.inputOrder) ? c.inputOrder.slice()
            : Array.isArray(c.inputNames) ? c.inputNames.slice().sort() : [];
        const r = p.input && p.line ? resultPathAtInput(c.sourceMap, p.input, p.line, p.column, p.field) : null;
        // Which item of the outermost array holds the value: the match's
        // child template, or, with no child templates, the input's place
        // among the inputs (one item per input, in parse order).
        let tpl = r ? r.tpl : null;
        if (tpl === null && p.input && !(c.sourceMap && Array.isArray(c.sourceMap.TemplateNames))) {
            const items = format === 'json' ? RP.scanJSONIndex(body).itemStarts.length : (yamlOuterItems(lines) || []).length;
            const i = inputNames.indexOf(p.input);
            if (items === inputNames.length && i >= 0) {
                tpl = i;
            }
        }
        if (r) {
            if (format === 'json') {
                const hit = RP.locateResultPath(body, r.path, null, tpl);
                if (hit && hit.kind !== 'root') {
                    return jsonValueRange(lines, hit);
                }
            } else {
                const hit = yamlPathRange(body, r.path, tpl);
                if (hit) {
                    return hit;
                }
            }
        }
        if (p.group) {
            const group = RP.normalizeResultPath(p.group);
            if (format === 'json') {
                const hit = group && (RP.locateResultPath(body, group, null, tpl) || RP.locateResultPath(body, group));
                if (hit) {
                    return wholeLine(lines, hit.line, false);
                }
            } else if (group) {
                const hit = yamlPathRange(body, group, tpl) || yamlPathRange(body, group, null);
                if (hit) {
                    return wholeLine(lines, hit.line, false);
                }
            }
        }
        return wholeLine(lines, 1, false);
    }

    /**
     * exportWarningText is a Python TTP export warning as the editor lists
     * it: "line N: message", or the message alone for a warning with no
     * line (0: one the export can't place in the template text).
     */
    function exportWarningText(w) {
        return w.line > 0 ? `line ${w.line}: ${w.message}` : w.message;
    }

    const api = {
        exportWarningText,
        outputRange,
        locateYAMLPath,
        pointerRange,
        diffRange,
        parentPointer,
        pointerTokens,
        scanJSONPointers,
        collectProblems,
        KIND_BLOCKS,
        blocks,
        splitProblems,
        unmatchedLines,
        unmatchedSplit,
        unmatchedTitle,
        problemCounts,
        problemLocation,
        resultPathAtInput,
        templateGroupLine,
        diffProblems,
        guardProblems,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorProblems = api;
    }
})(typeof window !== 'undefined' ? window : this);
