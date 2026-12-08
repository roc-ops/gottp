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
     * test run found the template generated and not yet approved by a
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
        // A generated template's captured values the guard would miss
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
                el('p', { class: 'lib-fail-text', text: 'Warning: this template was generated (a model or the heuristic generator chose its variable names), and these variables capture values that look like ones the sample guard flags, but have neither a name the guard knows nor a sensitive: tag, so the guard and the anonymizer won\'t find their values. Add a tag to manifest.yaml (sensitive:), or approve anyway.' }),
                ul));
        }
        changesInto(el, wrap, result.changes, lineDiff);
        return wrap;
    }

    /** changesInto appends each change's diff (new, changed or unchanged) to wrap. */
    function changesInto(el, wrap, changes, lineDiff) {
        for (const c of changes || []) {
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
    }

    /**
     * approveTemplateView is approve by template (#662): the engine's
     * ApproveTemplate result. Each software version it approves; the new
     * approved outputs, which a person must see (they vouch for them);
     * the versions it skips, and why; then the diff of every file it
     * writes. A result that didn't pass lists each version's failures.
     */
    function approveTemplateView(el, result, lineDiff) {
        const wrap = el('div', { class: 'lib-approve' });
        const parsers = result.parsers || [];
        if (!result.passed) {
            wrap.append(el('p', { class: 'lib-fail-text', text: `${result.template} fails its gates for a software version that uses it, so nothing was approved.` }));
            for (const p of parsers.filter(x => !x.passed)) {
                wrap.append(approveFailuresView(el, p));
            }
            return wrap;
        }
        wrap.append(el('p', { text: `Approve ${result.template} for every software version that uses it: ${parsers.map(p => p.parser.path).join(', ') || 'none'}? The engine ran each version's gates on its own samples; this is what approving writes. Check the outputs are right: approving vouches for them.` }));
        if (parsers.some(p => p.gottp_version === '(devel)')) {
            wrap.append(el('p', { class: 'lib-fail-text', text: 'This editor is a development build: it has no gottp version to stamp, so approving will be refused. Use an editor built with a version (make -C editor wasm GOTTP_VERSION=<version>) or the gottp command.' }));
        }
        const fresh = result.new_outputs || [];
        if (fresh.length) {
            wrap.append(el('p', { class: 'lib-fail-text', text: 'New approved outputs (these samples have none yet; look at each below):' }),
                el('ul', {}, ...fresh.map(n => el('li', {}, el('code', { text: n.parser }), el('span', { text: `: ${n.samples.join(', ')}` })))));
        }
        const skipped = result.skipped || [];
        if (skipped.length) {
            wrap.append(el('p', { text: 'Skipped (not approved, not stamped; the approved versions move to a new template with the same text, and this one stays theirs):' }),
                el('ul', {}, ...skipped.map(n => el('li', {}, el('code', { text: n.parser }), el('span', { text: `: ${n.reason}` })))));
        }
        changesInto(el, wrap, result.changes, lineDiff);
        return wrap;
    }

    /**
     * bundleExportView is the schema bundle export's form: the platforms
     * (each ticked) and the opt-in to record the publication dates. {node,
     * read}: read() gives {platforms, record}.
     */
    function bundleExportView(el, opts) {
        const boxes = (opts.platforms || []).map(p => ({ p, box: el('input', { type: 'checkbox', checked: true }) }));
        const record = el('input', { type: 'checkbox', id: 'lib-bundle-record' });
        const node = el('div', { class: 'lib-bundle-form' },
            el('p', { text: 'The bundle holds each platform\'s schema modules, dated, and its RFC 8525 version lists, proved against the samples. It is built from the library as saved.' }),
            el('div', { class: 'lib-field' }, el('span', { text: 'Platforms: ' }), ...boxes.map(b => el('label', { class: 'lib-check' }, b.box, el('span', { text: ` ${b.p} ` })))),
            el('label', { class: 'lib-field' }, record, el('span', { text: ' Record the publication dates in each command\'s schema.yaml (gottp export bundle --record)' })),
            el('p', { class: 'lib-muted', text: 'Recording is opt-in and never overwrites a record: once recorded, a revision never changes (a change to it is a load error, and you make the next number), and later exports reuse its date.' }),
            // The revision labels (#657) are reviewed after the check: each
            // incompatible revision is confirmed there (#674).
            el('div', { class: 'lib-bundle-extra', id: 'lib-bundle-extra' },
                el('p', { class: 'lib-muted', text: 'Check… gives each new revision its label (MAJOR.MINOR.PATCH). An incompatible revision is exported only once you confirm it, after reviewing the changes that decided it.' })));
        const read = () => ({ platforms: boxes.filter(b => b.box.checked).map(b => b.p), record: !!record.checked });
        return { node, read };
    }

    /**
     * labelStep says how the engine reached a revision label: its class,
     * the revision the step was taken on and the one it was based on.
     */
    function labelStep(l) {
        const based = l.based_on ? `, based on ${l.based_on}` : '';
        switch (l.class) {
        case 'first':
            return 'the module\'s first revision';
        case 'patch':
            return `a patch step on ${l.step_from}${based}`;
        case 'compatible':
            return `a minor step on ${l.step_from}${based}: a compatible change`;
        case 'incompatible':
            return `the next major${based}: an incompatible change`;
        default:
            return `class ${l.class}${based}`;
        }
    }

    /**
     * revisionLabelsView is the revision labels an export gives (bundle
     * result's labels, ADR 0006), each exactly as the engine reports it:
     * the revision ("<module>@<date>"), its label, how it was reached, and
     * the changes that decided it, with the label each was found against.
     * With opts.answer ({confirm: [key], raise: {key: class}}: the
     * person's answers so far), each incompatible revision has a box to
     * confirm it, and each revision a choice to raise its class (the engine
     * refuses what isn't a raise); a raise the engine refused (its revision no longer
     * listed) stays to be withdrawn. Otherwise it is a plain list (the
     * export's result). {node, read}: read() gives {confirm, raise}.
     */
    function revisionLabelsView(el, labels, opts = {}) {
        const answer = opts.answer || null;
        const confirmed = new Set((answer && answer.confirm) || []);
        const raised = Object.assign({}, (answer && answer.raise) || {});
        const boxes = [];
        const selects = [];
        const node = el('div', { class: 'lib-bundle-labels' });
        const list = labels || [];
        if (list.length === 0 && Object.keys(raised).length === 0) {
            return { node, read: () => ({ confirm: [], raise: {} }) };
        }
        const unconfirmed = list.filter(l => l.incompatible && !l.confirmed);
        node.append(el('div', { class: 'lib-diff-title', text: 'Revision labels' }));
        if (answer && unconfirmed.length) {
            node.append(el('p', { class: 'lib-fail-text', text: `${unconfirmed.length === 1 ? 'One revision is' : `${unconfirmed.length} revisions are`} an incompatible change no one has confirmed. Review the changes of each, and tick it to confirm it: the export writes nothing until each is confirmed.` }));
        }
        const raiseChoice = (key, current) => {
            const sel = el('select', { class: 'format-select', 'aria-label': `Raise the class of ${key}` },
                el('option', { value: '', text: 'as classified', selected: !current }),
                ...['compatible', 'incompatible'].map(c => el('option', { value: c, text: `raise to ${c}`, selected: current === c })));
            sel.value = current || '';
            selects.push({ key, sel });
            return el('label', { class: 'lib-field' }, el('span', { text: 'Class: ' }), sel);
        };
        const ul = el('ul', { class: 'lib-labels' });
        for (const l of list) {
            const key = `${l.module}@${l.date}`;
            const flags = [];
            if (l.raised) {
                flags.push('raised by a person');
            }
            if (l.incompatible) {
                flags.push(l.confirmed ? 'confirmed' : 'NOT CONFIRMED');
            }
            const li = el('li', { class: l.incompatible && !l.confirmed ? 'lib-fail-item' : '' },
                el('code', { text: key }),
                el('strong', { text: ` ${l.label}` }),
                el('span', { text: ` · ${labelStep(l)}${flags.length ? ` (${flags.join(', ')})` : ''} · ${l.platform}, revision ${(l.revisions || []).join(', ')}` }));
            const changes = l.changes || [];
            if (changes.length) {
                li.append(el('ul', {}, ...changes.map(c => el('li', {},
                    el('code', { text: c.path }),
                    el('span', { text: ` ${c.class}${c.against ? ` (against ${c.against})` : ''}: ${c.message}` })))));
            }
            if (answer) {
                if (l.incompatible && l.confirmed && !confirmed.has(key) && raised[key] === 'incompatible') {
                    // Confirmed by the raise (#677): no unticked box beside
                    // "(confirmed)"; withdrawing the raise brings it back.
                    li.append(el('p', { class: 'lib-muted', text: `Confirmed by your raise to incompatible: withdraw the raise to confirm ${key} with its box instead.` }));
                } else if (l.incompatible) {
                    const box = el('input', { type: 'checkbox', checked: confirmed.has(key) });
                    box.checked = confirmed.has(key);
                    boxes.push({ key, box });
                    li.append(el('label', { class: 'lib-check' }, box, el('span', { text: ` I reviewed these changes: confirm ${key} as ${l.label}, an incompatible change` })));
                }
                // On a module's first revision too: the engine says
                // whether there is a class to raise.
                li.append(raiseChoice(key, raised[key]));
            }
            ul.append(li);
        }
        if (answer) {
            for (const key of Object.keys(raised).sort()) {
                if (!list.some(l => `${l.module}@${l.date}` === key)) {
                    // A module the export lists under another date now
                    // (an export dates a new revision by its day): the
                    // raise names no revision. Otherwise the engine
                    // refused the module's labels, for the raise.
                    const module = key.slice(0, key.lastIndexOf('@'));
                    const now = list.filter(l => l.module === module).map(l => `${l.module}@${l.date}`);
                    const why = now.length
                        ? `: the raise names no revision this export lists (it lists ${now.join(', ')})`
                        : ', and the engine refused (above)';
                    ul.append(el('li', { class: 'lib-fail-item' }, el('code', { text: key }),
                        el('span', { text: ` · you asked to raise it to ${raised[key]}${why}` }), raiseChoice(key, raised[key])));
                }
            }
        }
        node.append(ul);
        if (answer) {
            node.append(el('p', { class: 'lib-muted', text: 'A person may raise a class, never lower one; a raise to incompatible confirms the revision, whether or not the classifier already calls it incompatible; ticking its box confirms it too. Changing a choice checks the bundle again before anything is exported.' }));
        }
        const read = () => {
            const raise = {};
            for (const { key, sel } of selects) {
                if (sel.value) {
                    raise[key] = sel.value;
                }
            }
            return { confirm: boxes.filter(b => b.box.checked).map(b => b.key).sort(), raise };
        };
        return { node, read };
    }

    /**
     * bundleResultView is a bundle export's outcome as the engine gives it
     * (bridge BundleExportResult): what it would export and date, what it
     * would record, its skipped parsers and warnings; or its refusal
     * (opts.error, with the problems, failures and guard findings it
     * names), and the revision labels it gives (revisionLabelsView;
     * opts.labels, when given, is the node to show for them instead).
     * opts: {error, problems, record, note, labels}.
     */
    function bundleResultView(el, result, opts = {}) {
        const wrap = el('div', { class: 'lib-bundle-result' });
        const b = (result && result.bundle) || null;
        if (opts.error) {
            wrap.append(el('p', { class: 'lib-fail-text', text: opts.error }));
        }
        if (opts.note) {
            wrap.append(el('p', { class: 'lib-fail-text', text: opts.note }));
        }
        const probs = (opts.problems || []).concat((b && b.problems) || []);
        if (probs.length) {
            wrap.append(el('ul', { class: 'lib-failures' }, ...probs.map(p => el('li', { class: 'lib-fail-item' }, el('code', { text: p.path }), el('span', { text: `: ${p.message}` })))));
        }
        if (b && b.guard && (b.guard.findings || []).length) {
            wrap.append(el('p', { class: 'lib-fail-text', text: `The sample guard has ${b.guard.findings.length} finding${b.guard.findings.length === 1 ? '' : 's'} to resolve (Library → Sample guard…):` }),
                el('ul', {}, ...b.guard.findings.map(f => el('li', {}, el('code', { text: `${f.file}:${f.line}` }), el('span', { text: ` ${f.kind} ${f.preview || ''}` })))));
        }
        for (const p of (b && b.proof) || []) {
            if (!p.passed) {
                wrap.append(approveFailuresView(el, p));
            }
        }
        if (opts.labels) {
            wrap.append(opts.labels);
        } else if (b) {
            wrap.append(revisionLabelsView(el, b.labels).node);
        }
        if (!b || opts.error) {
            return wrap;
        }
        for (const pl of b.platforms || []) {
            wrap.append(el('div', { class: 'lib-diff-title', text: `${pl.platform} (${pl.dir})` }));
            const mods = [];
            for (const m of pl.modules || []) {
                for (const r of m.revisions || []) {
                    mods.push(el('li', {}, el('code', { text: `${m.name}@${r.date}` }), el('span', { text: `${r.label ? ` · ${r.label}${r.incompatible ? ' (incompatible)' : ''}` : ''} · ${(r.software_versions || []).join(', ')}` })));
                }
            }
            wrap.append(el('ul', {}, ...mods));
            if ((pl.skipped || []).length) {
                wrap.append(el('p', { class: 'lib-muted', text: 'Not in the bundle:' }), el('ul', {}, ...pl.skipped.map(s => el('li', {}, el('code', { text: s.parser }), el('span', { text: `: ${s.reason}` })))));
            }
        }
        const pubs = b.publications || [];
        if (opts.record) {
            wrap.append(el('p', { text: pubs.length ? 'Recorded in schema.yaml on export (never overwritten):' : 'Nothing new to record: every revision in the bundle has its record already.' }));
        } else if (pubs.length) {
            wrap.append(el('p', { class: 'lib-muted', text: 'Not recorded (record is off): these revisions stay drafts in the library, dated anew by each export until recorded:' }));
        }
        if (pubs.length) {
            wrap.append(el('ul', {}, ...pubs.map(p => el('li', {}, el('code', { text: `${p.module}@${p.date}` }), el('span', { text: ` · revision ${p.revision} of ${p.path}` })))));
        }
        for (const w of b.warnings || []) {
            wrap.append(el('p', { class: 'lib-muted', text: `warning: ${w.path}: ${w.message}` }));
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
        // A multi-input parser's capture (samples/<set>/<input>.txt) too:
        // selecting one capture anonymizes its whole set.
        return !f.report && f.line > 0 && /\/(samples\/[^/]+(\/[^/]+)?\.txt|expected\/[^/]+\.json|evidence\/[^/]+\.txt)$/.test(f.file);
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

    /**
     * sampleFields are the fields of one new sample (Add sample, and New
     * parser's optional first sample): name, the text (pasted, or loaded
     * from a file), the software version, how it is known (asserted, from
     * an evidence file, or unknown), the evidence file, the version a new
     * version's list is based on (optional), the hardware (optional,
     * information only), and expect empty.
     * opts: {idPrefix, version (the parser's, to start from), loadText(file,
     * what) → Promise<{text} | {error}>, suggestName(fileName) → string,
     * notify(msg)}. Returns {node, read, startVersion}: read() gives the
     * form, {name, text, version, how, evidence, expectEmpty, fileName,
     * sourceName, hardware, basedOn}, untrimmed; it decides nothing (LibrarySteps.sampleOptions
     * checks it, and the engine decides). sourceName is the name of the
     * file last loaded, kept when its text is replaced by typing, so the
     * engine can check the file's own name whenever the sample's name is
     * that name cleaned.
     *
     * A loaded file's text is kept as read, byte for byte (a text area
     * would turn its CRLF line ends into LF); typing in the text area
     * replaces it with what is typed.
     */
    function sampleFields(el, opts = {}) {
        const id = opts.idPrefix || 'lib-sample';
        const name = el('input', { type: 'text', class: 'lib-input', id: `${id}-name`, placeholder: 'a name such as lab-1 (lowercase letters, digits, . _ -); never a host name', autocomplete: 'off', spellcheck: 'false' });
        const text = el('textarea', { class: 'lib-input lib-textarea', id: `${id}-text`, rows: '8', placeholder: 'paste the command\'s output here, or load a file', spellcheck: 'false' });
        const file = el('input', { type: 'file', id: `${id}-file`, accept: '.txt,.log,text/plain' });
        const fileNote = el('span', { class: 'lib-muted', text: '' });
        const version = el('input', { type: 'text', class: 'lib-input', id: `${id}-version`, value: opts.version && opts.version !== 'unknown' ? opts.version : '', placeholder: 'software version, such as 9.0', autocomplete: 'off', spellcheck: 'false' });
        // No default for a known version: saying how it is known is the
        // person's choice, as gottp sample add asks for --evidence or
        // --asserted.
        const how = el('select', { class: 'format-select', id: `${id}-how`, 'aria-label': 'How the version is known' },
            el('option', { value: '', text: 'choose…' }),
            el('option', { value: 'asserted', text: 'asserted (a person says so)' }),
            el('option', { value: 'evidence', text: 'from an evidence file (confirmed)' }),
            el('option', { value: 'unknown', text: 'unknown (no version)' }));
        if (!opts.version || opts.version === 'unknown') {
            how.value = 'unknown';
        }
        const evidence = el('input', { type: 'file', id: `${id}-evidence`, accept: '.txt,.log,text/plain' });
        const evidenceNote = el('span', { class: 'lib-muted', text: '' });
        const evidenceBox = el('label', { class: 'lib-field', hidden: how.value !== 'evidence' }, el('span', { text: 'Version evidence (such as show version output): ' }), evidence, evidenceNote);
        const versionBox = el('label', { class: 'lib-field', hidden: how.value === 'unknown' }, el('span', { text: 'Software version: ' }), version);
        const expectEmpty = el('input', { type: 'checkbox', id: `${id}-expect-empty` });
        // Hardware is information only (it selects nothing); based on
        // names the software version a new version's list starts from,
        // in place of the engine's nearest (gottp sample add --based-on).
        const hardware = el('input', { type: 'text', class: 'lib-input', id: `${id}-hardware`, placeholder: 'optional, such as EX-48P (information only)', autocomplete: 'off', spellcheck: 'false' });
        const basedOn = el('input', { type: 'text', class: 'lib-input', id: `${id}-based-on`, placeholder: 'optional: the nearest software version, unless you name one', autocomplete: 'off', spellcheck: 'false' });
        const basedOnBox = el('label', { class: 'lib-field', hidden: how.value === 'unknown', title: 'Used only when this software version has no version list for the command yet: its list is started from this version\'s pointers (no file is copied), then tested' }, el('span', { text: 'New version based on: ' }), basedOn);
        let loaded = null; // {text, fileName}: the file as read
        let evidenceText = null;
        let suggested = '';
        let sourceName = ''; // the name of the sample file last loaded
        how.addEventListener('change', () => {
            evidenceBox.hidden = how.value !== 'evidence';
            versionBox.hidden = how.value === 'unknown';
            basedOnBox.hidden = how.value === 'unknown';
        });
        text.addEventListener('input', () => {
            loaded = null;
            fileNote.textContent = '';
        });
        const load = async (input, what) => {
            const f = input.files && input.files[0];
            if (!f || typeof opts.loadText !== 'function') {
                return null;
            }
            const r = await opts.loadText(f, what);
            if (r.error) {
                input.value = '';
                if (opts.notify) {
                    opts.notify(r.error);
                }
                return null;
            }
            return { text: r.text, fileName: f.name };
        };
        file.addEventListener('change', async () => {
            const r = await load(file, 'the sample file');
            if (!r) {
                return;
            }
            loaded = r;
            sourceName = r.fileName;
            text.value = r.text;
            fileNote.textContent = ` ${r.fileName}, kept byte for byte (typing here replaces it)`;
            if (typeof opts.suggestName === 'function' && (name.value === '' || name.value === suggested)) {
                suggested = opts.suggestName(r.fileName);
                name.value = suggested;
            }
        });
        evidence.addEventListener('change', async () => {
            const r = await load(evidence, 'the version evidence');
            evidenceText = r ? r.text : null;
            evidenceNote.textContent = r ? ` ${r.fileName}` : '';
        });
        const node = el('div', { class: 'lib-sample-fields' },
            el('label', { class: 'lib-field' }, el('span', { text: 'Name: ' }), name),
            el('div', { class: 'lib-field' }, el('span', { text: 'Sample: ' }), file, fileNote),
            text,
            el('label', { class: 'lib-field' }, el('span', { text: 'How the version is known: ' }), how),
            versionBox,
            evidenceBox,
            opts.noBasedOn ? null : basedOnBox,
            el('label', { class: 'lib-field' }, el('span', { text: 'Hardware: ' }), hardware),
            el('label', { class: 'lib-field' }, expectEmpty, el('span', { text: ' expect empty (the command legitimately prints nothing)' })));
        const read = () => ({
            name: name.value,
            text: loaded ? loaded.text : text.value,
            version: how.value === 'unknown' ? '' : version.value,
            how: how.value,
            evidence: how.value === 'evidence' ? evidenceText : null,
            expectEmpty: !!expectEmpty.checked,
            fileName: loaded ? loaded.fileName : '',
            sourceName,
            hardware: hardware.value,
            basedOn: how.value === 'unknown' || opts.noBasedOn ? '' : basedOn.value,
        });
        /**
         * startVersion fills in the version, when none is typed yet. A
         * known version has no "how known" yet (the person chooses, as
         * for Add sample), so "unknown" is reset to "choose…" and the
         * version shows, rather than the filled-in version being dropped.
         */
        const startVersion = (v) => {
            if (version.value === '' && v && v !== 'unknown') {
                version.value = v;
                if (how.value === 'unknown') {
                    how.value = '';
                    versionBox.hidden = false;
                    basedOnBox.hidden = false;
                    evidenceBox.hidden = true;
                }
            }
        };
        /** setText fills the sample's text, as if loaded (kept as given). */
        const setText = (t) => {
            loaded = { text: String(t), fileName: '' };
            text.value = String(t);
        };
        /** setName fills the sample's name (the person can change it). */
        const setName = (n) => {
            name.value = String(n);
        };
        return { node, read, startVersion, setText, setName };
    }

    /**
     * captureBox is one capture's text box: a file to load (kept byte for
     * byte, as sampleFields keeps a sample) or text to paste, and, unless
     * opts.noExpectEmpty, its "expect empty" tick. Returns {node, read,
     * set}: read() gives {text, expectEmpty, fileName}; set(text) fills it.
     */
    function captureBox(el, opts) {
        const id = opts.idPrefix;
        const text = el('textarea', { class: 'lib-input lib-textarea lib-capture-text', id: `${id}-text`, rows: '5', placeholder: opts.placeholder || 'paste the command\'s output here, or load a file', spellcheck: 'false' });
        const file = el('input', { type: 'file', id: `${id}-file`, accept: '.txt,.log,text/plain', 'aria-label': `Load the ${opts.input || ''} capture from a file` });
        const fileNote = el('span', { class: 'lib-muted', text: '' });
        const expectEmpty = el('input', { type: 'checkbox', id: `${id}-expect-empty` });
        let loaded = null;
        text.addEventListener('input', () => {
            loaded = null;
            fileNote.textContent = '';
        });
        file.addEventListener('change', async () => {
            const f = file.files && file.files[0];
            if (!f || typeof opts.loadText !== 'function') {
                return;
            }
            const r = await opts.loadText(f, `the ${opts.input} capture`);
            if (r.error) {
                file.value = '';
                if (opts.notify) {
                    opts.notify(r.error);
                }
                return;
            }
            loaded = { text: r.text, fileName: f.name };
            text.value = r.text;
            fileNote.textContent = ` ${f.name}, kept byte for byte (typing here replaces it)`;
        });
        const node = el('div', { class: 'lib-capture' },
            el('div', { class: 'lib-field' }, file, fileNote),
            text,
            opts.noExpectEmpty ? null : el('label', { class: 'lib-field' }, expectEmpty, el('span', { text: ` expect empty (${opts.input}'s command legitimately prints nothing to record)` })));
        const read = () => ({ text: loaded ? loaded.text : text.value, expectEmpty: !!expectEmpty.checked, fileName: loaded ? loaded.fileName : '' });
        const set = (t) => {
            loaded = { text: String(t), fileName: '' };
            text.value = String(t);
        };
        return { node, read, set, expectEmpty };
    }

    /**
     * versionHowSelect is the "how the version is known" choice of a
     * sample set: asserted, an evidence file, the set's own capture of one
     * of the parser's inputs ("from the <input> capture", value
     * input:<name>, version_source input), or unknown.
     */
    function versionHowSelect(el, id, inputNames) {
        return el('select', { class: 'format-select', id, 'aria-label': 'How the version is known' },
            el('option', { value: '', text: 'choose…' }),
            ...inputNames.map(n => el('option', { value: `input:${n}`, text: `from the ${n} capture (the set's own)` })),
            el('option', { value: 'asserted', text: 'asserted (a person says so)' }),
            el('option', { value: 'evidence', text: 'from an evidence file (confirmed)' }),
            el('option', { value: 'unknown', text: 'unknown (no version)' }));
    }

    /** howOf reads versionHowSelect's value as {how, versionInput}. */
    function howOf(value) {
        return value.startsWith('input:') ? { how: 'input', versionInput: value.slice('input:'.length) } : { how: value, versionInput: '' };
    }

    /**
     * setFields are a multi-input parser's sample set fields: its name, one
     * capture box per declared input (opts.inputs: input name → command,
     * shown in opts.inputNames' order), each with "expect empty", and how
     * the version is known, with a "from the <input> capture" choice per
     * input (the version is then the parser's, opts.version). Returns
     * {node, read}: read() gives setOptions' form ({name, captures,
     * expectEmpty, how, versionInput, version, evidence}).
     */
    function setFields(el, opts = {}) {
        const id = opts.idPrefix || 'lib-set';
        const names = opts.inputNames || Object.keys(opts.inputs || {}).sort();
        const name = el('input', { type: 'text', class: 'lib-input', id: `${id}-name`, placeholder: 'a set name such as edge-3 (lowercase letters, digits, . _ -); never a host name', autocomplete: 'off', spellcheck: 'false' });
        const boxes = {};
        const rows = names.map(n => {
            boxes[n] = captureBox(el, Object.assign({}, opts, { idPrefix: `${id}-input-${n}`, input: n, placeholder: `paste the output of ${(opts.inputs || {})[n] || n} here, or load a file` }));
            return el('fieldset', { class: 'lib-capture-field' },
                el('legend', {}, el('code', { text: n }), el('span', { class: 'lib-muted', text: ` ← ${(opts.inputs || {})[n] || ''}` })),
                boxes[n].node);
        });
        const how = versionHowSelect(el, `${id}-how`, names);
        const known = opts.version && opts.version !== 'unknown';
        // The version is a capture's when an input is named for it, such
        // as version; otherwise the person chooses, as for Add sample.
        const guess = names.find(n => /version/.test(n));
        how.value = !known ? 'unknown' : guess ? `input:${guess}` : '';
        const version = el('input', { type: 'text', class: 'lib-input', id: `${id}-version`, value: known ? opts.version : '', placeholder: 'software version, such as 9.0', autocomplete: 'off', spellcheck: 'false' });
        const versionBox = el('label', { class: 'lib-field' }, el('span', { text: 'Software version: ' }), version);
        const inputNote = el('p', { class: 'lib-muted', text: '' });
        const evidence = el('input', { type: 'file', id: `${id}-evidence`, accept: '.txt,.log,text/plain' });
        const evidenceNote = el('span', { class: 'lib-muted', text: '' });
        const evidenceBox = el('label', { class: 'lib-field' }, el('span', { text: 'Version evidence (such as show version output): ' }), evidence, evidenceNote);
        let evidenceText = null;
        const sync = () => {
            const h = howOf(how.value);
            evidenceBox.hidden = h.how !== 'evidence';
            versionBox.hidden = h.how === 'unknown' || h.how === 'input';
            inputNote.hidden = h.how !== 'input';
            inputNote.textContent = h.how === 'input' ? `The set's ${h.versionInput} capture is its version evidence (version_source input): its version is the parser's, ${opts.version || 'unknown'}.` : '';
        };
        how.addEventListener('change', sync);
        sync();
        evidence.addEventListener('change', async () => {
            const f = evidence.files && evidence.files[0];
            if (!f || typeof opts.loadText !== 'function') {
                return;
            }
            const r = await opts.loadText(f, 'the version evidence');
            evidenceText = r.error ? null : r.text;
            evidenceNote.textContent = r.error ? '' : ` ${f.name}`;
            if (r.error && opts.notify) {
                opts.notify(r.error);
            }
        });
        const node = el('div', { class: 'lib-sample-fields lib-set-fields' },
            el('label', { class: 'lib-field' }, el('span', { text: 'Set name: ' }), name),
            el('p', { class: 'lib-muted', text: `One capture per input, all from one device at one time (${names.length} input${names.length === 1 ? '' : 's'}).` }),
            ...rows,
            el('label', { class: 'lib-field' }, el('span', { text: 'How the version is known: ' }), how),
            inputNote,
            versionBox,
            evidenceBox);
        const read = () => {
            const h = howOf(how.value);
            const captures = {};
            const expectEmpty = [];
            for (const n of names) {
                const r = boxes[n].read();
                captures[n] = r.text;
                if (r.expectEmpty) {
                    expectEmpty.push(n);
                }
            }
            return {
                name: name.value,
                captures,
                expectEmpty,
                how: h.how,
                versionInput: h.versionInput,
                version: h.how === 'unknown' ? '' : h.how === 'input' ? (opts.version || '') : version.value,
                evidence: h.how === 'evidence' ? evidenceText : null,
            };
        };
        return { node, read };
    }

    /**
     * addSetView is Add sample on a multi-input parser (opts.parser):
     * setFields and what adding does. Returns {node, read}.
     */
    function addSetView(el, opts = {}) {
        const fields = setFields(el, Object.assign({ idPrefix: 'lib-add-set' }, opts));
        const node = el('div', { class: 'lib-add-sample' },
            el('p', { text: `Add a sample set to ${opts.parser || 'the parser'}: one capture of each input's command, from one device. It is saved to the library with its manifest entry, unapproved: approving its output is a separate step. The sample guard then marks any address, MAC or host name it finds, to accept or anonymize before the library leaves this machine.` }),
            fields.node);
        return { node, read: fields.read };
    }

    /**
     * addSampleView is the Add sample dialog for the parser at
     * opts.parser: sampleFields, and what adding does (the sample is
     * unapproved; the guard marks what it finds). Returns {node, read}.
     */
    function addSampleView(el, opts = {}) {
        const fields = sampleFields(el, Object.assign({ idPrefix: 'lib-add-sample' }, opts));
        const node = el('div', { class: 'lib-add-sample' },
            el('p', { text: `Add a sample to ${opts.parser || 'the parser'}. It is saved to the library with its manifest entry, unapproved: approving its output is a separate step. The sample guard then marks any address, MAC or host name it finds, to accept or anonymize before the library leaves this machine.` }),
            fields.node);
        return { node, read: fields.read };
    }

    /**
     * newParserView is the New parser dialog: platform, software version,
     * command and template (a human-made parser), and an optional first
     * sample (sampleFields). opts: {platforms (the library's platform
     * names, as their platform.yaml spell them), template (to start from),
     * loadText, suggestName, notify}. Returns {node, read}: read() gives
     * {platform, version, command, template, sample}.
     */
    function newParserView(el, opts = {}) {
        const listId = 'lib-new-parser-platforms';
        const platform = el('input', { type: 'text', class: 'lib-input', id: 'lib-new-parser-platform', list: listId, placeholder: 'platform, exactly as its platform.yaml says (a new one gets a platform.yaml)', autocomplete: 'off', spellcheck: 'false' });
        const datalist = el('datalist', { id: listId }, ...(opts.platforms || []).map(p => el('option', { value: p })));
        const version = el('input', { type: 'text', class: 'lib-input', id: 'lib-new-parser-version', placeholder: 'software version, or unknown', autocomplete: 'off', spellcheck: 'false' });
        const command = el('input', { type: 'text', class: 'lib-input', id: 'lib-new-parser-command', placeholder: 'the full command, such as show ip arp (no alias)', autocomplete: 'off', spellcheck: 'false' });
        const template = el('textarea', { class: 'lib-input lib-textarea', id: 'lib-new-parser-template', rows: '8', spellcheck: 'false', placeholder: 'the template (template.ttp)', text: opts.template || '' });
        const templateFile = el('input', { type: 'file', id: 'lib-new-parser-template-file', accept: '.ttp,.txt,text/plain' });
        if (opts.template) {
            template.value = opts.template;
        }
        // A loaded template is kept byte for byte, as gottp parser new
        // writes its --template file (the text area would turn CRLF into
        // LF); typing replaces it.
        let loadedTemplate = null;
        template.addEventListener('input', () => {
            loadedTemplate = null;
        });
        templateFile.addEventListener('change', async () => {
            const f = templateFile.files && templateFile.files[0];
            if (!f || typeof opts.loadText !== 'function') {
                return;
            }
            const r = await opts.loadText(f, 'the template file');
            if (r.error) {
                templateFile.value = '';
                if (opts.notify) {
                    opts.notify(r.error);
                }
                return;
            }
            loadedTemplate = r.text;
            template.value = r.text;
        });
        const sample = sampleFields(el, Object.assign({}, opts, { idPrefix: 'lib-new-parser-sample', version: '', noBasedOn: true }));
        // The first sample's version starts as the parser's.
        version.addEventListener('change', () => sample.startVersion(version.value));
        const start = opts.start || null;
        if (start && start.kind === 'single' && start.text) {
            sample.setText(start.text);
        }
        if (start && start.kind === 'single' && start.name) {
            sample.setName(start.name);
        }
        // The scratch input's other samples (#585), added after the parser
        // with Add sample, at the first sample's version.
        // They get no provenance the person didn't state (#585 review B1):
        // only with this box ticked do they take the first sample's
        // software version, as the person's assertion; never its evidence
        // or hardware. Unticked, they aren't added.
        const hasMore = !!(start && start.kind === 'single' && Array.isArray(start.more) && start.more.length);
        const sameVersion = hasMore ? el('input', { type: 'checkbox', id: 'lib-new-parser-same-version' }) : null;
        const moreNote = hasMore
            ? el('div', { class: 'lib-field', id: 'lib-new-parser-more' },
                el('p', { class: 'lib-muted', text: `The input has ${start.more.length} other sample${start.more.length === 1 ? '' : 's'} (${start.more.map(m => m.name).join(', ')}). Tick the box to add ${start.more.length === 1 ? 'it' : 'them'} after the parser, with Add sample, each unapproved, at the first sample's software version as your assertion (its evidence file and hardware are not copied). Leave it unticked to add none, then add each with + on the sample tabs, saying how its version is known.` }),
                el('label', {}, sameVersion, el('span', { text: ` All the input's samples are from the same software version as the first sample` })))
            : null;

        // What the parser reads: one command, or several (a multi-input
        // parser: a name and its Inputs rows, input name → full command).
        const multi = !!(start && start.kind === 'multi');
        const kindOne = el('input', { type: 'radio', name: 'lib-new-parser-kind', id: 'lib-new-parser-kind-one', value: 'single', checked: !multi });
        const kindMulti = el('input', { type: 'radio', name: 'lib-new-parser-kind', id: 'lib-new-parser-kind-multi', value: 'multi', checked: multi });
        const name = el('input', { type: 'text', class: 'lib-input', id: 'lib-new-parser-name', placeholder: 'what it joins, such as interfaces with version (its folder is the cleaned name)', autocomplete: 'off', spellcheck: 'false' });
        const rowsBox = el('div', { class: 'lib-input-rows', id: 'lib-new-parser-inputs' });
        const rows = []; // {node, name, command, capture}
        let rowSeq = 0;
        const removeRow = (r) => {
            const i = rows.indexOf(r);
            if (i >= 0) {
                rows.splice(i, 1);
                rowsBox.replaceChildren(...rows.map(x => x.node));
            }
        };
        const addRow = (init = {}) => {
            const n = ++rowSeq;
            const r = {};
            r.name = el('input', { type: 'text', class: 'lib-input lib-input-name', id: `lib-new-parser-input-${n}-name`, value: init.name || '', placeholder: 'input name, such as version', 'aria-label': `Input ${n} name`, autocomplete: 'off', spellcheck: 'false' });
            r.command = el('input', { type: 'text', class: 'lib-input lib-input-command', id: `lib-new-parser-input-${n}-command`, value: init.command || '', placeholder: 'the full command, such as show version (no alias)', 'aria-label': `Input ${n} command`, autocomplete: 'off', spellcheck: 'false' });
            r.capture = captureBox(el, Object.assign({}, opts, { idPrefix: `lib-new-parser-input-${n}`, input: init.name || `input ${n}`, placeholder: 'its capture for the first sample set (optional): paste, or load a file' }));
            if (init.text) {
                r.capture.set(init.text);
            }
            const remove = el('button', { type: 'button', class: 'button-secondary lib-input-remove', text: '×', title: 'Remove this input', 'aria-label': `Remove input ${n}`, onclick: () => removeRow(r) });
            r.node = el('fieldset', { class: 'lib-input-row' },
                el('div', { class: 'lib-field lib-input-pair' }, r.name, el('span', { class: 'lib-muted', text: ' → ' }), r.command, remove),
                el('details', { class: 'lib-first-capture', open: init.text ? true : undefined },
                    el('summary', { text: 'Capture for the first sample set' }),
                    r.capture.node));
            rows.push(r);
            rowsBox.append(r.node);
            return r;
        };
        const addInput = el('button', { type: 'button', class: 'button-secondary', id: 'lib-new-parser-add-input', text: '+ Add input', onclick: () => addRow() });
        for (const init of multi ? start.inputs : [{}, {}]) {
            addRow(init);
        }
        const setName = el('input', { type: 'text', class: 'lib-input', id: 'lib-new-parser-set-name', placeholder: 'the first sample set\'s name, such as lab-1; never a host name', autocomplete: 'off', spellcheck: 'false' });
        const setHow = el('select', { class: 'format-select', id: 'lib-new-parser-set-how', 'aria-label': 'How the first sample set\'s version is known' },
            el('option', { value: 'unknown', text: 'unknown (no version)' }),
            el('option', { value: 'input', text: 'from one of its captures (the version input below)' }),
            el('option', { value: 'asserted', text: 'asserted: the software version above (a person says so)' }),
            el('option', { value: 'evidence', text: 'from an evidence file (confirmed)' }));
        setHow.value = 'unknown';
        const setVersionInput = el('input', { type: 'text', class: 'lib-input', id: 'lib-new-parser-set-version-input', placeholder: 'the input whose capture shows the version, such as version', autocomplete: 'off', spellcheck: 'false' });
        const setVersionInputBox = el('label', { class: 'lib-field', hidden: true }, el('span', { text: 'Version input: ' }), setVersionInput);
        const setEvidence = el('input', { type: 'file', id: 'lib-new-parser-set-evidence', accept: '.txt,.log,text/plain' });
        const setEvidenceBox = el('label', { class: 'lib-field', hidden: true }, el('span', { text: 'Version evidence: ' }), setEvidence);
        let setEvidenceText = null;
        setHow.addEventListener('change', () => {
            setVersionInputBox.hidden = setHow.value !== 'input';
            setEvidenceBox.hidden = setHow.value !== 'evidence';
        });
        setEvidence.addEventListener('change', async () => {
            const f = setEvidence.files && setEvidence.files[0];
            if (!f || typeof opts.loadText !== 'function') {
                return;
            }
            const r = await opts.loadText(f, 'the version evidence');
            setEvidenceText = r.error ? null : r.text;
            if (r.error && opts.notify) {
                opts.notify(r.error);
            }
        });
        const renamedNote = multi && start.renamed && start.renamed.length
            ? el('p', { class: 'lib-muted', text: `Input names follow the sample name rule, so these scratch pad tabs were renamed, here and in the template's input=: ${start.renamed.map(([a, b]) => `${a} → ${b}`).join(', ')}.` })
            : null;
        const multiBox = el('div', { class: 'lib-multi-fields', hidden: !multi },
            el('label', { class: 'lib-field' }, el('span', { text: 'Name: ' }), name),
            el('div', { class: 'lib-field' }, el('span', { text: 'Inputs (input name → full command; at least two): ' })),
            renamedNote,
            rowsBox,
            el('div', { class: 'lib-field' }, addInput),
            el('details', { class: 'lib-first-sample', open: multi && start.inputs.some(i => i.text) ? true : undefined },
                el('summary', { text: 'First sample set (optional): the captures above' }),
                el('label', { class: 'lib-field' }, el('span', { text: 'Set name: ' }), setName),
                el('label', { class: 'lib-field' }, el('span', { text: 'How its version is known: ' }), setHow),
                setVersionInputBox,
                setEvidenceBox));
        const commandBox = el('label', { class: 'lib-field', hidden: multi }, el('span', { text: 'Command: ' }), command);
        const sampleBox = el('details', { class: 'lib-first-sample', hidden: multi, open: start && start.kind === 'single' && start.text ? true : undefined },
            el('summary', { text: 'First sample (optional)' }),
            sample.node,
            moreNote);
        const syncKind = () => {
            const m = kindMulti.checked;
            multiBox.hidden = !m;
            commandBox.hidden = m;
            sampleBox.hidden = m;
        };
        kindOne.addEventListener('change', syncKind);
        kindMulti.addEventListener('change', syncKind);
        const node = el('div', { class: 'lib-new-parser' },
            el('p', { text: 'Create a new, human-made parser (provenance generator human). Its folders are named from the platform, software version and command (or, for a parser that reads several commands, its name); the engine refuses a parser that exists already, under any spelling.' }),
            el('label', { class: 'lib-field' }, el('span', { text: 'Platform: ' }), platform),
            datalist,
            el('label', { class: 'lib-field' }, el('span', { text: 'Software version: ' }), version),
            el('div', { class: 'lib-field', role: 'radiogroup', 'aria-label': 'What the parser reads' },
                el('label', {}, kindOne, el('span', { text: ' one command' })),
                el('label', {}, kindMulti, el('span', { text: ' several commands from one device (a multi-input parser)' }))),
            commandBox,
            multiBox,
            el('div', { class: 'lib-field' }, el('span', { text: 'Template: ' }), templateFile),
            template,
            sampleBox);
        const read = () => {
            const base = {
                platform: platform.value,
                version: version.value,
                template: loadedTemplate !== null ? loadedTemplate : template.value,
            };
            if (!kindMulti.checked) {
                return Object.assign(base, { command: command.value, sample: sample.read(), sameVersion: !!(sameVersion && sameVersion.checked) });
            }
            return Object.assign(base, {
                kind: 'multi',
                name: name.value,
                inputs: rows.map(r => {
                    const c = r.capture.read();
                    return { name: r.name.value, command: r.command.value, text: c.text, expectEmpty: c.expectEmpty };
                }),
                sample: {
                    name: setName.value,
                    how: setHow.value,
                    versionInput: setHow.value === 'input' ? setVersionInput.value : '',
                    evidence: setHow.value === 'evidence' ? setEvidenceText : null,
                },
            });
        };
        return { node, read };
    }

    const api = { verdictOf, approveView, approveTemplateView, bundleExportView, bundleResultView, revisionLabelsView, labelStep, approveFailuresView, blockView, anonymizeRefusedView, failuresView, canAnonymize, anonymizePath, where, guardDialogOptions, sameFinding, sampleFields, addSampleView, newParserView, captureBox, setFields, addSetView, howOf };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.LibraryDialogs = api;
    }
})(typeof window !== 'undefined' ? window : this);
