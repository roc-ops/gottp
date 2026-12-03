/**
 * The contents of the editor's person-step dialogs: the approval diff, the
 * guard's block dialog, and the summaries of an anonymization or a
 * refusal. Each builder takes the element factory `el(tag, attrs,
 * ...children)` (library-mode.js passes its DOM one) and the engine's
 * result, and returns the element to show.
 *
 * Every string from a library file, the engine or a finding (paths, kinds,
 * previews, messages, approved output) is put in the DOM as text or an
 * attribute value only: `el` sets textContent and attributes, and listeners
 * with addEventListener; nothing here builds HTML from a string. Previews
 * are the engine's masked previews: a finding's value is never shown.
 *
 * Runs in the browser (as window.LibraryDialogs) and under Node's test
 * runner, with a fake `el`.
 */
(function (root) {
    'use strict';

    /**
     * verdictOf reads a check result as `gottp test` prints it: pass, fail,
     * unapproved (a sample has no approved output), model-unapproved (the
     * test run found the template model-made and not yet approved by a
     * person: neither pass nor fail), or unknown (no result).
     */
    function verdictOf(check) {
        if (!check) {
            return 'unknown';
        }
        if (check.unapproved) {
            return 'model-unapproved';
        }
        const failed = check.failures.length > 0 || check.samples.some(s => s.status === 'fail');
        if (failed) {
            return 'fail';
        }
        return check.passed ? 'pass' : 'unapproved';
    }

    /**
     * where is a finding's place: file, line, column and JSON Pointer. A
     * finding of a failure-report export (mapped by LibrarySteps to the
     * library file its value comes from) shows that file, then where it is
     * in the reports file.
     */
    function where(f) {
        if (f.report) {
            return `${f.file} (in ${f.report.file}:${f.report.line}:${f.report.column}${f.report.pointer ? ` ${f.report.pointer}` : ''})`;
        }
        if (!f.line) {
            return `${f.file} (name)`;
        }
        return `${f.file}:${f.line}:${f.column}${f.pointer ? ` ${f.pointer}` : ''}`;
    }

    /**
     * approveView is the approval's diff: each approved output and the
     * manifest, new (every line added) or changed (a line diff of the file
     * there now and the new one), and the stamp it writes, with approve's
     * capture warnings above the diff. lineDiff is the
     * editor's line diff ([[tag, line]]: '- ', '+ ' or '  ').
     */
    function approveView(el, result, lineDiff) {
        const wrap = el('div', { class: 'lib-approve' });
        const what = result.sample ? `sample ${result.sample} of ${result.parser.path}` : `every sample of ${result.parser.path}`;
        wrap.append(el('p', { text: `Approve ${what}? The engine ran the gates; this is what approving writes. Check the output is right: approving vouches for it.` }));
        const stamp = result.stamp_kept
            ? `The stamp stays as it is: ${result.stamp_kept}.`
            : `The manifest is stamped gottp_version ${result.gottp_version}, accepted ${result.accepted}.`;
        wrap.append(el('p', { class: 'lib-muted', text: stamp }));
        if (result.gottp_version === '(devel)') {
            wrap.append(el('p', { class: 'lib-fail-text', text: 'This editor is a development build: it has no gottp version to stamp, so approving will be refused. Use an editor built with a version (make -C editor wasm GOTTP_VERSION=<version>) or the gottp command.' }));
        }
        // A model-made template's captured values the guard would miss
        // (capture_warnings): by variable and kind, never a value. They
        // don't block: the person can add a sensitive: tag, or approve
        // anyway.
        const warnings = result.capture_warnings || [];
        if (warnings.length > 0) {
            const ul = el('ul', { class: 'lib-failures' });
            for (const w of warnings) {
                ul.append(el('li', { class: 'lib-fail-item' }, el('code', { text: w.variable }), el('span', { text: ` captures values that look like ${/^[aeiou]/.test(w.kind) ? 'an' : 'a'} ${w.kind}` })));
            }
            wrap.append(el('div', { class: 'lib-approve-warnings' },
                el('p', { class: 'lib-fail-text', text: 'Warning: a model made this template, and these variables capture values that look like ones the sample guard flags, but have neither a name the guard knows nor a sensitive: tag, so the guard and the anonymizer won\'t find their values. Add a tag to manifest.yaml (sensitive:), or approve anyway.' }),
                ul));
        }
        for (const c of result.changes) {
            if (c.status === 'unchanged') {
                wrap.append(el('div', { class: 'lib-diff-title', text: `${c.path}: unchanged` }));
                continue;
            }
            wrap.append(el('div', { class: 'lib-diff-title', text: `${c.path}: ${c.status === 'new' ? 'new' : 'changed'}` }));
            const pre = el('pre', { class: 'lib-diff-pre' });
            const lines = lineDiff(c.status === 'new' ? '' : (c.previous || ''), c.data || '');
            if (lines === null) {
                pre.append(el('span', { text: '(too large to diff here)\n' }));
            } else {
                for (const [tag, line] of lines) {
                    if (c.status === 'new' && tag === '- ') {
                        continue;
                    }
                    pre.append(el('span', { class: tag === '- ' ? 'lib-del' : tag === '+ ' ? 'lib-add' : '', text: tag + line + '\n' }));
                }
            }
            wrap.append(pre);
        }
        return wrap;
    }

    /** failuresView lists an engine result's failures (the gates' or an anonymization's). */
    function failuresView(el, title, failures) {
        const ul = el('ul', { class: 'lib-failures' });
        for (const f of failures || []) {
            const head = f.rule || f.check || 'failure';
            const at = f.path || f.sample || '';
            ul.append(el('li', { class: 'lib-fail-item' }, el('code', { text: head }), el('span', { text: ` ${at ? at + ': ' : ''}${f.message}` })));
        }
        return el('div', {}, el('p', { class: 'lib-fail-text', text: title }), ul);
    }

    /** approveFailures is why an approval was refused: the gates' failures. */
    function approveFailuresView(el, result) {
        const all = (result.failures || []).slice();
        for (const s of result.samples || []) {
            for (const g of [s.gate1, s.gate2]) {
                if (g) {
                    for (const f of g.failures || []) {
                        all.push(Object.assign({ sample: s.sample }, f));
                    }
                }
            }
        }
        return failuresView(el, `${result.parser.path} fails its gates, so nothing was approved.`, all);
    }

    /** canAnonymize says whether the anonymizer rewrites a finding's file. */
    function canAnonymize(f) {
        return !f.report && f.line > 0 && /\/(samples\/[^/]+\.txt|expected\/[^/]+\.json|evidence\/[^/]+\.txt)$/.test(f.file);
    }

    /**
     * anonymizePath is the selection that anonymizes a finding's file: its
     * sample (for an approved output, the sample it is of), or, for version
     * evidence, its parser.
     */
    function anonymizePath(f) {
        let m = f.file.match(/^(.*)\/expected\/([^/]+)\.json$/);
        if (m) {
            return `${m[1]}/samples/${m[2]}.txt`;
        }
        m = f.file.match(/^(.*)\/evidence\/[^/]+\.txt$/);
        if (m) {
            return m[1];
        }
        return f.file;
    }

    /**
     * blockView is the guard's block dialog: each finding (where, kind,
     * layer, masked preview) with its choice, Leave (it keeps blocking),
     * Accept (the person types the value, a reason and a scope) or
     * Anonymize; the person's name; and how to anonymize (on the way out,
     * or in place). With opts.anonymize false (the failure-report export),
     * it offers Accept only: no Anonymize and no way to anonymize. It
     * returns {node, read}: read() gives the choices as {by, mode, accepts:
     * [{finding, value, reason, scope}], anonymize: [finding]}, or {error}
     * when something needed is missing.
     */
    function blockView(el, guardResult, opts = {}) {
        const findings = guardResult.findings || [];
        const offerAnonymize = opts.anonymize !== false;
        const rows = [];
        const wrap = el('div', { class: 'lib-block' });
        const intro = opts.intro || `The sample guard blocks ${opts.what || 'the export'}: ${findings.length} finding${findings.length === 1 ? '' : 's'} no guard.yaml accepts (${guardResult.accepted || 0} accepted). Nothing was exported.`;
        wrap.append(el('p', { text: `${intro} For each finding, ${offerAnonymize ? 'accept it as safe to publish, anonymize it, or leave it' : 'accept it as safe to publish (in the library file it comes from) or leave it'}; or cancel.` }));
        for (const p of guardResult.problems || []) {
            wrap.append(el('p', { class: 'lib-fail-text' }, el('code', { text: p.path }), el('span', { text: `: ${p.message}` })));
        }
        const table = el('div', { class: 'lib-block-findings' });
        findings.forEach((f, i) => {
            const choice = el('select', { class: 'format-select', 'aria-label': `What to do with finding ${i + 1}` },
                el('option', { value: 'leave', text: 'Leave (blocks)' }),
                el('option', { value: 'accept', text: 'Accept…' }),
                offerAnonymize && canAnonymize(f) ? el('option', { value: 'anonymize', text: 'Anonymize' }) : null);
            const value = el('input', { type: 'text', class: 'lib-input', placeholder: `the exact ${f.kind} value (shown masked as ${f.preview})`, autocomplete: 'off', spellcheck: 'false' });
            const reason = el('input', { type: 'text', class: 'lib-input', placeholder: 'why it is safe to publish' });
            const scope = el('select', { class: 'format-select' },
                el('option', { value: 'file', text: 'this file' }),
                /\/(samples|expected|evidence)\//.test(f.file) || f.file.split('/').length > 3 ? el('option', { value: 'parser', text: 'this parser' }) : null,
                el('option', { value: 'library', text: 'the whole library' }));
            // opts.preset[i] is the choice the row starts on (the editor's
            // Problems row actions), when the row offers it.
            const preset = opts.preset && opts.preset[i];
            const offered = ['leave', 'accept'].concat(offerAnonymize && canAnonymize(f) ? ['anonymize'] : []);
            if (offered.includes(preset)) {
                choice.value = preset;
            }
            const acceptBox = el('div', { class: 'lib-accept-fields', hidden: choice.value !== 'accept' }, value, reason, scope);
            choice.addEventListener('change', () => {
                acceptBox.hidden = choice.value !== 'accept';
            });
            const detail = [f.layer, f.variable, f.rule].filter(Boolean).join(' ');
            table.append(el('div', { class: 'lib-block-row' },
                el('div', {}, el('code', { text: where(f) }), el('span', { text: ` ${f.kind} ` }), el('code', { class: 'lib-preview', text: f.preview }), el('span', { class: 'lib-muted', text: detail ? ` (${detail})` : '' })),
                choice,
                acceptBox));
            rows.push({ finding: f, choice, value, reason, scope });
        });
        wrap.append(table);
        const by = el('input', { type: 'text', class: 'lib-input', value: opts.by || '', placeholder: 'your name (recorded in guard.yaml, which is published with the library)' });
        wrap.append(el('label', { class: 'lib-field' }, el('span', { text: offerAnonymize ? 'Who accepts or anonymizes: ' : 'Who accepts: ' }), by));
        let inPlace = null;
        if (offerAnonymize) {
            const startInPlace = opts.mode === 'in-place';
            const way = el('input', { type: 'radio', name: 'lib-anon-mode', value: 'export', checked: !startInPlace });
            inPlace = el('input', { type: 'radio', name: 'lib-anon-mode', value: 'in-place', checked: startInPlace });
            wrap.append(el('div', { class: 'lib-field' },
                el('span', { text: 'Anonymize: ' }),
                el('label', {}, way, el('span', { text: opts.wayOutText || ' on the way out (the export holds a self-checked anonymized copy; the library is unchanged)' })),
                el('label', {}, inPlace, el('span', { text: ' in place (the samples are rewritten, self-checked; the originals stay in this browser)' }))));
        }
        const read = () => {
            const out = { by: by.value.trim(), mode: inPlace && inPlace.checked ? 'in-place' : 'export', accepts: [], anonymize: [] };
            for (const r of rows) {
                if (r.choice.value === 'accept') {
                    if (r.value.value === '' || r.reason.value.trim() === '') {
                        return { error: `Accepting the ${r.finding.kind} in ${where(r.finding)} needs its exact value and a reason.` };
                    }
                    out.accepts.push({ finding: r.finding, value: r.value.value, reason: r.reason.value.trim(), scope: r.scope.value });
                } else if (r.choice.value === 'anonymize') {
                    out.anonymize.push(r.finding);
                }
            }
            if ((out.accepts.length > 0 || out.anonymize.length > 0) && out.by === '') {
                return { error: 'Who are you? Accepting and anonymizing record a person\'s name.' };
            }
            if (out.accepts.length === 0 && out.anonymize.length === 0) {
                return { error: offerAnonymize ? 'Choose Accept or Anonymize for at least one finding, or Cancel.' : 'Choose Accept for at least one finding, or Cancel.' };
            }
            return out;
        };
        return { node: wrap, read };
    }

    /** sameFinding says whether two findings are the same place and kind. */
    function sameFinding(a, b) {
        return !!a && !!b && a.file === b.file && a.line === b.line && a.column === b.column && a.kind === b.kind;
    }

    /**
     * guardDialogOptions are the block dialog's findings and options for
     * the editor's ways in without an export, from a fresh scan's
     * findings:
     * - 'accept' (a Problems row's Accept…): that finding alone, Accept
     *   preset, no Anonymize;
     * - 'anonymize' (a row's Anonymize…): every finding the anonymizer
     *   rewrites with that finding's sample, that finding preset to
     *   Anonymize, in place;
     * - 'all' ("Sample guard…"): every finding, Accept and Anonymize, in
     *   place unless the person picks on the way out (the next export).
     * null when the row's finding isn't among them any more.
     */
    function guardDialogOptions(action, finding, findings, opts = {}) {
        const all = findings || [];
        const by = opts.by || '';
        if (action === 'all') {
            return {
                findings: all,
                opts: {
                    by, mode: 'in-place',
                    intro: `The sample guard finds ${all.length} value${all.length === 1 ? '' : 's'} no guard.yaml accepts in the saved library. Exports are blocked until each is accepted or anonymized.`,
                    wayOutText: ' on the way out (the next Export zip… holds a self-checked anonymized copy; the library is unchanged)',
                },
            };
        }
        const hit = all.find(f => sameFinding(f, finding));
        if (!hit) {
            return null;
        }
        if (action === 'accept') {
            return {
                findings: [hit],
                opts: { by, anonymize: false, preset: ['accept'], intro: `Accept this ${hit.kind} as safe to publish: it is recorded in guard.yaml with your name.` },
            };
        }
        const sample = anonymizePath(hit);
        const same = all.filter(f => canAnonymize(f) && anonymizePath(f) === sample);
        return {
            findings: same,
            opts: {
                by, mode: 'in-place',
                preset: same.map(f => (f === hit ? 'anonymize' : 'leave')),
                intro: `Anonymize ${sample}: the sample (and its approved output) are rewritten with fakes in place, self-checked; the originals stay in this browser.`,
            },
        };
    }

    /** anonymizeRefusedView is an anonymizer's refusal: its failures, masked by the engine. */
    function anonymizeRefusedView(el, result) {
        return failuresView(el, 'The anonymizer refused, so nothing was written or exported. Its self-check must prove every anonymized sample still parses to its approved output, and a sample failing now can\'t be proved.', result.failures);
    }

    const api = { verdictOf, approveView, approveFailuresView, blockView, anonymizeRefusedView, failuresView, canAnonymize, anonymizePath, where, guardDialogOptions, sameFinding };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.LibraryDialogs = api;
    }
})(typeof window !== 'undefined' ? window : this);
