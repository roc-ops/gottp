/**
 * Problems: what the Output pane's Problems tab lists, and where each one is
 * in the output.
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
            const anonymizable = !f.report && f.line > 0 && /\/(samples\/[^/]+\.txt|expected\/[^/]+\.json|evidence\/[^/]+\.txt)$/.test(f.file);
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
     * Every problem, sorted errors, then warnings, then infos, in source
     * order within each.
     * @param {{validationResults?: object, sourceMap?: object, inputs?: object, compileError?: string|null,
     *   macroMarkers?: Array<{line: number, message: string}>,
     *   library?: {failures: object[], warnings: object[], input: string|null}|null,
     *   compare?: object|null, guard?: {findings: object[], input: string|null}|null}} src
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
                        input: lib.input || undefined,
                        line: line > 0 ? line : undefined,
                        templateLine: f.template_line || undefined,
                    }));
                }
            }
        }
        all.push(...diffProblems(s.compare));
        all.push(...guardProblems(s.guard));
        for (const [input, lines] of Object.entries(unmatchedLines(s.sourceMap, s.inputs))) {
            for (const line of lines) {
                all.push({ severity: 'info', kind: 'unmatched', message: 'No group matched this line', input, line });
            }
        }
        return all
            .map((p, i) => ({ p, i }))
            .sort((a, b) => (SEVERITY_ORDER[a.p.severity] - SEVERITY_ORDER[b.p.severity]) || (a.i - b.i))
            .map(x => x.p);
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

    /** A row's location label: "<input> <line>:<column>", "template line <n>" or "output". */
    function problemLocation(p) {
        if (p.input && p.line) {
            return `${p.input} ${p.line}${p.column ? ':' + p.column : ''}`;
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

    const api = {
        collectProblems,
        unmatchedLines,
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
