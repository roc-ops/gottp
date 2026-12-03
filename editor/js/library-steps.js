/**
 * The person steps, the sample guard and the ways out of the editor, with no
 * DOM: approve, guard accept, anonymize, zip export, failure-report export,
 * new library, add sample, new parser and the Generate panel's save.
 *
 * Every decision is the engine's, through the WebAssembly bridge
 * (wasmBridge.engine*: the same engine calls as the gottp command). These
 * functions only run them in order, ask the person where a step needs it
 * (the callbacks the UI passes), and write what the engine returned through
 * the store interface (LibrarySession.save: one named change set, with the
 * hash checks). Anonymizer keys, originals and reverse mappings go only to
 * the key store (KeyStore), never into the library or a zip.
 *
 * A context is {session, engine, keys, files, libraryId, origin?}: the open
 * library's session, the engine (wasmBridge, or a fake in tests), the key
 * store, the library's files as read (Map<path, Uint8Array>), its id, and
 * which library it is for the key store (origin; by default the session's
 * store's origin()).
 *
 * Each step returns {status, ...}: 'error' (with error and problems) when
 * the engine couldn't run it; otherwise a status naming what happened.
 *
 * Runs in the browser (as window.LibrarySteps) and under Node's test runner.
 */
(function (root) {
    'use strict';

    function filesObject(map) {
        const o = {};
        for (const [p, b] of map) {
            o[p] = b;
        }
        return o;
    }

    /** written turns the engine's files (path → bytes) into a change set's files, sorted. */
    function written(files) {
        return Object.keys(files || {}).sort().map(p => ({ path: p, data: files[p] }));
    }

    function engineError(res) {
        return { status: 'error', error: res.error, problems: res.problems || [] };
    }

    function nowSeconds(now) {
        return (now ? now() : new Date()).toISOString().replace(/\.\d{3}Z$/, 'Z');
    }

    /** filesUnder lists the library's files under dir/. */
    function filesUnder(ctx, dir) {
        return [...ctx.files.keys()].filter(p => p.startsWith(dir + '/'));
    }

    /** originOf is which library the context is, for the key store. */
    async function originOf(ctx) {
        if (ctx.origin !== undefined) {
            return ctx.origin;
        }
        const store = ctx.session && ctx.session.store;
        return store && typeof store.origin === 'function' ? store.origin() : null;
    }

    function keyStoreAPI() {
        if (typeof module !== 'undefined' && module.exports) {
            return require('./key-store.js');
        }
        return root.KeyStore;
    }

    /**
     * libraryKey is the library's anonymizer key, to anonymize with. The key
     * is looked up by the id in library.yaml, which a zip (or any copy) can
     * claim: when the key was made, imported or last confirmed for another
     * library (or has no record of one), the person is asked first, through
     * opts.confirmKeyReuse({id, keyFor, here}) (keyFor and here are origins;
     * see KeyStore.describeOrigin), and a yes records this library as the
     * key's. With no yes it throws KeyReuseRefused, and nothing is
     * anonymized. A missing key throws MissingKeyError.
     */
    async function libraryKey(ctx, opts = {}) {
        const ks = keyStoreAPI();
        const key = await ctx.keys.requireKey(ctx.libraryId);
        const entry = await ctx.keys.getEntry(ctx.libraryId);
        const here = await originOf(ctx);
        if (ks.sameOrigin(entry.origin, here)) {
            return key;
        }
        const ok = typeof opts.confirmKeyReuse === 'function' && (await opts.confirmKeyReuse({ id: ctx.libraryId, keyFor: entry.origin, here })) === true;
        if (!ok) {
            throw new ks.KeyReuseRefused(ctx.libraryId);
        }
        await ctx.keys.setOrigin(ctx.libraryId, here);
        return key;
    }

    /**
     * readsOf is what an anonymization reads: every file of each parser a
     * selection path touches (a sample, evidence or approved output names
     * its parser), or, with no path, the whole library.
     */
    function readsOf(ctx, paths) {
        if (!paths || paths.length === 0) {
            return [...ctx.files.keys()];
        }
        const dirs = new Set(paths.map(p => {
            const m = p.match(/^(.*?)\/(samples|expected|evidence)\//);
            return m ? m[1] : p.replace(/\/+$/, '');
        }));
        const out = new Set();
        for (const d of dirs) {
            for (const f of filesUnder(ctx, d)) {
                out.add(f);
            }
            if (ctx.files.has(d)) {
                out.add(d);
            }
        }
        return [...out].sort();
    }

    /** parserDirOf is the parser folder of an approve id (<parser>[/samples/<name>]). */
    function parserDirOf(id) {
        const i = id.indexOf('/samples/');
        return i >= 0 ? id.slice(0, i) : id;
    }

    // ---- Approve ----------------------------------------------------------

    /**
     * approve approves a parser's samples, or one sample, as `gottp
     * approve` does: the engine's gates, then its diff against the current
     * approved outputs and manifest, shown to the person through confirm
     * (which resolves true only on an explicit confirm), then the approved
     * outputs and the stamped manifest, written as one change set. The
     * approval is made from the files as read: the save is refused when the
     * parser's files changed since. Statuses: failed (the gates; nothing
     * written), unchanged (nothing to approve), cancelled, approved.
     */
    async function approve(ctx, id, opts) {
        const accepted = opts.accepted || nowSeconds(opts.now);
        const files = filesObject(ctx.files);
        const dry = await ctx.engine.engineApprove(files, { id, accepted, dry_run: true });
        if (dry.error) {
            return engineError(dry);
        }
        const result = dry.result;
        if (!result.passed) {
            return { status: 'failed', result };
        }
        if (result.changes.every(c => c.status === 'unchanged')) {
            return { status: 'unchanged', result };
        }
        if (!(await opts.confirm(result))) {
            return { status: 'cancelled', result };
        }
        const real = await ctx.engine.engineApprove(files, { id, accepted, dry_run: false });
        if (real.error) {
            return engineError(real);
        }
        const out = written(real.files);
        // The files are those the diff showed: the same approval, made from
        // the same files at the same moment.
        const shown = result.changes.filter(c => c.status !== 'unchanged').map(c => c.path).sort();
        if (JSON.stringify(out.map(f => f.path)) !== JSON.stringify(shown)) {
            return { status: 'error', error: `the approval would write ${out.map(f => f.path).join(', ')}, not the files the diff showed (${shown.join(', ')}); nothing was written`, problems: [] };
        }
        const dir = parserDirOf(id);
        const record = await ctx.session.save({
            reason: id === dir ? `approve ${dir}` : `approve sample ${id.slice(dir.length + '/samples/'.length)} of ${dir}`,
            files: out,
            reads: filesUnder(ctx, dir),
        });
        return { status: 'approved', result: real.result, files: out, record };
    }

    // ---- Guard ------------------------------------------------------------

    /** scan runs the sample guard over the files (paths selects; none: everything). */
    async function scan(ctx, paths, files) {
        const res = await ctx.engine.engineGuard(filesObject(files || ctx.files), { paths: paths || [] });
        if (res.error) {
            return engineError(res);
        }
        return { status: res.result.passed ? 'passed' : 'blocked', result: res.result };
    }

    /**
     * accept records a person's acceptance of a finding in guard.yaml, as
     * `gottp guard accept` does: the person gives the literal value (the
     * editor shows only the engine's masked preview), the reason, the scope
     * and who they are.
     */
    async function accept(ctx, finding, opts) {
        const res = await ctx.engine.engineGuardAccept(filesObject(ctx.files), {
            file: finding.file,
            value: opts.value,
            kind: finding.kind,
            reason: opts.reason,
            by: opts.by,
            at: opts.at || nowSeconds(opts.now),
            scope: opts.scope || 'file',
        });
        if (res.error) {
            return engineError(res);
        }
        const out = written(res.files);
        const record = await ctx.session.save({ reason: `guard accept ${finding.kind} in ${finding.file}`, files: out });
        return { status: 'accepted', files: out, record };
    }

    // ---- Anonymize --------------------------------------------------------

    /**
     * anonymizeInPlace anonymizes the selected samples in the library, as
     * `gottp anonymize --in-place` does, with the library's key from the key
     * store (libraryKey: a missing key throws MissingKeyError, as it never
     * makes one; a key made for another library needs the person's yes).
     * The engine self-checks every anonymization; a refusal writes nothing.
     * The originals and the reverse mapping go to the key store first, then
     * the files are written as one change set, made from the files as read:
     * the save is refused when any file of a parser it touches changed
     * since (a template changed on disk would change what the self-check
     * proved).
     */
    async function anonymizeInPlace(ctx, paths, opts) {
        const key = await libraryKey(ctx, opts);
        const at = opts.at || nowSeconds(opts.now);
        const res = await ctx.engine.engineAnonymize(filesObject(ctx.files), { paths: paths || [], key, by: opts.by, at });
        if (res.error) {
            return engineError(res);
        }
        if (res.result.refused) {
            return { status: 'refused', result: res.result };
        }
        const out = written(res.files);
        await ctx.keys.addRun(ctx.libraryId, { at, what: 'anonymize in place', mapping: res.secrets.mapping, originals: res.secrets.originals });
        const record = await ctx.session.save({ reason: `anonymize ${(paths && paths.length) ? paths.join(', ') : 'the library'}`, files: out, reads: readsOf(ctx, paths) });
        return { status: 'anonymized', result: res.result, files: out, record };
    }

    // ---- Ways out ---------------------------------------------------------

    /**
     * exportZip builds the library's zip through the engine, which runs the
     * sample guard over it with no way around it. On a block it returns
     * status blocked with the guard's findings (for the block dialog). With
     * anonymize, the library's key from the key store answers a block with a
     * self-checked anonymized copy, as `gottp zip export --anonymize` does;
     * its reverse mapping goes to the key store. A verbatim export marks the
     * working copy exported. Statuses: blocked, exported (data: the zip).
     */
    async function exportZip(ctx, opts = {}) {
        const o = {};
        if (opts.anonymize) {
            o.key = await libraryKey(ctx, opts);
            o.by = opts.by;
            o.at = opts.at || nowSeconds(opts.now);
        }
        const res = await ctx.engine.engineZipExport(filesObject(ctx.files), o);
        if (res.error) {
            return engineError(res);
        }
        const r = res.result;
        if (!r.passed) {
            return { status: 'blocked', result: r };
        }
        if (r.anonymized && res.secrets) {
            await ctx.keys.addRun(ctx.libraryId, { at: o.at, what: `zip export ${r.file_name}`, mapping: res.secrets.mapping, originals: {} });
        }
        if (!r.anonymized && typeof ctx.session.store.markExported === 'function') {
            await ctx.session.store.markExported();
        }
        return { status: 'exported', result: r, data: res.data, fileName: r.file_name };
    }

    /**
     * reportFindings maps a blocked failure-report export's findings to the
     * library files their values come from (the engine's result.sources,
     * through each finding's JSON Pointer): a finding in the exported file
     * can't be accepted there, as that file isn't in the library. Each
     * mapped finding names its source as file, and where it is in the
     * reports file as report: {file, line, column, pointer}.
     */
    function reportFindings(guardResult, sources) {
        const findings = (guardResult.findings || []).map((f, i) => {
            const src = sources && sources[i];
            if (!src || src === f.file) {
                return f;
            }
            return Object.assign({}, f, { file: src, report: { file: f.file, line: f.line, column: f.column, pointer: f.pointer || '' } });
        });
        return Object.assign({}, guardResult, { findings });
    }

    /**
     * exportReports exports the failure reports of a test run through the
     * sample guard, as `gottp test --reports` does. With anonymize, a block
     * is answered with the reports of a self-checked anonymized copy. A
     * block's findings are mapped to the library files they come from
     * (reportFindings), so each can be accepted there. Statuses: blocked,
     * exported (data: the reports file).
     */
    async function exportReports(ctx, opts = {}) {
        const o = { paths: opts.paths || [] };
        if (opts.anonymize) {
            o.key = await libraryKey(ctx, opts);
            o.by = opts.by;
            o.at = opts.at || nowSeconds(opts.now);
        }
        const res = await ctx.engine.engineExportReports(filesObject(ctx.files), o);
        if (res.error) {
            return engineError(res);
        }
        const r = res.result;
        if (!r.passed) {
            if (r.guard) {
                r.guard = reportFindings(r.guard, r.sources);
            }
            return { status: 'blocked', result: r };
        }
        if (r.anonymized && res.secrets) {
            await ctx.keys.addRun(ctx.libraryId, { at: o.at, what: 'failure-report export', mapping: res.secrets.mapping, originals: {} });
        }
        return { status: 'exported', result: r, data: res.data, fileName: r.file_name };
    }

    // ---- Keys ---------------------------------------------------------------

    /** newKey makes and keeps a key for a library that has none. */
    async function newKey(ctx) {
        if ((await ctx.keys.getKey(ctx.libraryId)) !== null) {
            throw new Error(`library ${ctx.libraryId} already has an anonymizer key in this browser; it is never replaced`);
        }
        const res = await ctx.engine.engineNewKey();
        if (res.error) {
            throw new Error(res.error);
        }
        await ctx.keys.setKey(ctx.libraryId, res.result.key, await originOf(ctx));
        return res.result.key;
    }

    /**
     * importKey reads a key file through the engine and keeps its key, for
     * this library: importing it is the person saying it is this library's.
     */
    async function importKey(ctx, bytes) {
        const res = await ctx.engine.engineReadKey(bytes);
        if (res.error) {
            throw new Error(res.error);
        }
        await ctx.keys.setKey(ctx.libraryId, res.result.key, await originOf(ctx));
        return res.result.key;
    }

    /** exportKey is the key file of the library's key (a missing key throws). */
    async function exportKey(ctx) {
        const key = await ctx.keys.requireKey(ctx.libraryId);
        const res = await ctx.engine.engineKeyFile(key);
        if (res.error) {
            throw new Error(res.error);
        }
        return res.data;
    }

    // ---- Originals ------------------------------------------------------------

    function base64(bytes) {
        if (typeof Buffer !== 'undefined') {
            return Buffer.from(bytes).toString('base64');
        }
        let bin = '';
        for (let i = 0; i < bytes.length; i += 0x8000) {
            bin += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
        }
        return btoa(bin);
    }

    /**
     * exportOriginals is the originals and reverse mappings this browser
     * keeps for the library, as one JSON file for the person to keep (they
     * hold real values: never put it in the library): {kind:
     * "anonymizer-originals", library_id, runs: [{name, at, what, mapping,
     * originals: {path: base64}}]}. Returns {data, fileName, runs}.
     */
    async function exportOriginals(ctx) {
        const runs = await ctx.keys.runs(ctx.libraryId);
        const doc = {
            kind: 'anonymizer-originals',
            format_version: 1,
            library_id: ctx.libraryId,
            runs: runs.map(r => ({
                name: r.name,
                at: r.at,
                what: r.what || '',
                mapping: r.mapping || [],
                originals: Object.fromEntries(Object.keys(r.originals || {}).sort().map(p => [p, base64(r.originals[p])])),
            })),
        };
        const data = new TextEncoder().encode(JSON.stringify(doc, null, 2) + '\n');
        return { data, fileName: `anonymizer-originals-${ctx.libraryId}.json`, runs: runs.length };
    }

    /** discardOriginals drops the originals and reverse mappings kept for the library, for good. */
    async function discardOriginals(ctx) {
        return ctx.keys.discardRuns(ctx.libraryId);
    }

    // ---- Ways out: the block dialog's next run -------------------------------

    /**
     * wayOutOptions are the options of the export run after a block
     * dialog's plan: anonymizing on the way out, once chosen, stays chosen
     * for every run after it (a later dialog that only accepts keeps it),
     * with the person's name from the latest plan.
     */
    function wayOutOptions(prev, plan) {
        const o = Object.assign({}, prev || {});
        if ((plan.anonymize.length > 0 && plan.mode === 'export') || o.anonymize) {
            o.anonymize = true;
            o.by = plan.by || o.by;
        }
        return o;
    }

    /**
     * guardChoices is the editor's way to the block dialog without an
     * export (a Problems row, or "Sample guard…"): it scans the files
     * (paths selects; none: everything), lets the person choose
     * (opts.choose(guardResult) gives the dialog's plan, or null to
     * cancel), and hands the plan to opts.apply, which is library mode's
     * applyBlockChoices, so the person's name, the key checks, the
     * self-check and refusals are the export path's. A plan anonymizing on
     * the way out gives wayOut, the options for the next export
     * (wayOutOptions). Statuses: error, passed (no finding: nothing to
     * choose), cancelled, applied, not-applied.
     */
    async function guardChoices(ctx, opts) {
        const r = await scan(ctx, opts.paths, opts.files);
        if (r.status === 'error') {
            return r;
        }
        if (r.status === 'passed' || (r.result.findings || []).length === 0) {
            return { status: 'passed', result: r.result };
        }
        const plan = await opts.choose(r.result);
        if (!plan) {
            return { status: 'cancelled', result: r.result };
        }
        const ok = await opts.apply(plan);
        const wayOut = plan.mode === 'export' && plan.anonymize.length > 0 ? wayOutOptions({}, plan) : null;
        return { status: ok ? 'applied' : 'not-applied', result: r.result, plan, wayOut };
    }

    // ---- New library --------------------------------------------------------

    /**
     * newLibraryFiles is a new library's files, from the engine (library.yaml
     * with a fresh id): Map<path, bytes>, and the engine's result.
     */
    async function newLibraryFiles(engine, opts) {
        const res = await engine.engineInit({ name: opts.name, description: opts.description || '' });
        if (res.error) {
            return engineError(res);
        }
        return { status: 'ok', result: res.result, files: new Map(written(res.files).map(f => [f.path, f.data])) };
    }

    // ---- Generate panel save ------------------------------------------------

    /** neverWritten is what a Generate save must never write. */
    function neverWritten(path) {
        return /(^|\/)expected\//.test(path) || /(^|\/)guard\.yaml$/.test(path);
    }

    /**
     * saveGenerated is the Generate panel's Save: it takes the panel's
     * platform, software version, command, template, schema, provenance
     * ({generator, model_id, model_version, generator_version, allowlist_version, reference_doc: {name, hash}}) and the samples used
     * ([{name, text, expect_empty}]), asks the engine for the derived parser
     * folder and the files (template, schema, manifest and samples: the
     * same file set as MCP save_parser plus the samples, never an approved
     * output), shows the path through opts.showPath, asks before replacing a
     * parser (opts.confirmReplace(result): the engine records the earlier
     * provenance), and writes the files as one change set. Statuses:
     * cancelled, unchanged, saved.
     */
    async function saveGenerated(ctx, req, opts = {}) {
        const res = await ctx.engine.engineSaveGenerated(filesObject(ctx.files), {
            platform: req.platform,
            software_version: req.software_version,
            command: req.command,
            template: req.template,
            schema: req.schema === undefined ? null : req.schema,
            provenance: req.provenance || {},
            samples: (req.samples || []).map(s => ({ name: s.name, text: s.text, expect_empty: !!s.expect_empty })),
            created: req.created || nowSeconds(opts.now),
        });
        if (res.error) {
            return engineError(res);
        }
        const r = res.result;
        const out = written(res.files);
        const bad = out.filter(f => neverWritten(f.path) || !f.path.startsWith(r.path + '/'));
        if (bad.length > 0) {
            return { status: 'error', error: `refusing to write ${bad.map(f => f.path).join(', ')}: a generated parser is saved without approved output or guard acceptances`, problems: [] };
        }
        if (opts.showPath) {
            opts.showPath(r.path, r);
        }
        if (r.replaces && !(opts.confirmReplace && (await opts.confirmReplace(r)))) {
            return { status: 'cancelled', result: r };
        }
        if (out.length === 0) {
            return { status: 'unchanged', result: r };
        }
        const record = await ctx.session.save({ reason: `generated ${r.path}`, files: out, reads: r.replaces ? filesUnder(ctx, r.path) : [] });
        return { status: 'saved', result: r, files: out, record };
    }

    // ---- Add sample and new parser --------------------------------------

    /** The manifest's sample-name rule (parser.CheckNewSampleName). */
    const SAMPLE_NAME_RE = /^[a-z0-9][a-z0-9._-]*$/;
    const MAX_SAMPLE_NAME_BYTES = 200;

    /**
     * cleanName is parser.CleanName: lowercase ASCII letters and digits,
     * every run of anything else one '-', none at either end. It names
     * folders from identities, and suggests a sample name from a file's.
     */
    function cleanName(s) {
        let out = '';
        let dash = false;
        for (const ch of String(s).toLowerCase()) {
            if ((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')) {
                if (dash && out.length > 0) {
                    out += '-';
                }
                dash = false;
                out += ch;
            } else {
                dash = true;
            }
        }
        return out;
    }

    /**
     * checkSampleName says why name can't be a new sample's name, or ''.
     * It is the manifest's rule, as the engine checks it (which still
     * decides, and also refuses a name the sample guard flags); existing
     * are the parser's sample names, so a clash is told at once.
     */
    function checkSampleName(name, existing) {
        if (!name) {
            return 'A sample needs a name.';
        }
        if (!SAMPLE_NAME_RE.test(name)) {
            return `Sample name "${name}" must start with a lowercase letter or digit and hold only lowercase letters, digits, '.', '_' and '-'.`;
        }
        if (name.endsWith('.txt')) {
            return `Sample name "${name}" ends in .txt: give the name without it.`;
        }
        if (new TextEncoder().encode(name).length > MAX_SAMPLE_NAME_BYTES) {
            return `Sample name is too long (at most ${MAX_SAMPLE_NAME_BYTES} bytes).`;
        }
        if ((existing || []).includes(name)) {
            return `The parser already has a sample ${name}.`;
        }
        return '';
    }

    /**
     * suggestSampleName is a sample name from a file's name, as gottp
     * sample add makes one: the name without its extension, cleaned.
     * Empty when nothing is left.
     */
    function suggestSampleName(fileName) {
        let base = String(fileName || '').split(/[\\/]/).pop();
        const dot = base.lastIndexOf('.');
        if (dot > 0) {
            base = base.slice(0, dot);
        }
        return cleanName(base);
    }

    /**
     * isBlank is whether text is only white space as the engine counts it
     * (Go's unicode.IsSpace, which bytes.TrimSpace uses): unlike JS trim(),
     * a byte order mark is not white space, so a sample holding only a BOM
     * is not empty to the engine either.
     */
    function isBlank(text) {
        return /^[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]*$/.test(text);
    }

    /**
     * decodeText reads a file's bytes as the text the engine gets, exactly:
     * UTF-8, a byte order mark kept, and no NUL. {text} or {error}.
     */
    function decodeText(bytes, what = 'the file') {
        let text;
        try {
            text = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(bytes);
        } catch (err) {
            return { error: `${what} is not valid UTF-8` };
        }
        if (text.includes('\u0000')) {
            return { error: `${what} holds a NUL byte` };
        }
        return { text };
    }

    /**
     * sampleOptions builds the engine's options for one new sample from the
     * Add sample form ({name, text, version, how, evidence, expectEmpty,
     * sourceName}; how is 'evidence', 'asserted' or 'unknown'; sourceName
     * is the name of the file the sample was last loaded from), as gottp
     * sample add builds them from its flags: no version is unknown, a
     * version says how it is known, and evidence goes only with 'evidence'.
     * Nothing is trimmed: what the person typed goes to the engine as
     * typed, as the gottp command's flags do. The file's name goes too
     * (source_name): when the sample's name is that file's name cleaned,
     * the engine checks the file's own name with the sample guard first, as
     * gottp sample add does. {options} or {error}; existing are the
     * parser's sample names.
     */
    function sampleOptions(form, existing) {
        const name = form.name || '';
        const bad = checkSampleName(name, existing);
        if (bad) {
            return { error: bad };
        }
        const text = form.text === undefined || form.text === null ? '' : String(form.text);
        if (!form.expectEmpty && isBlank(text)) {
            return { error: 'The sample is empty: paste or load its text, or tick "expect empty" when the command legitimately prints nothing.' };
        }
        if (text.includes('\u0000')) {
            return { error: 'The sample holds a NUL byte.' };
        }
        const version = form.version || '';
        const hasEvidence = form.evidence !== undefined && form.evidence !== null;
        const o = { name, text, expect_empty: !!form.expectEmpty };
        if (form.sourceName) {
            o.source_name = String(form.sourceName);
        }
        if (version === '' || version === 'unknown') {
            if (hasEvidence || form.how === 'asserted' || form.how === 'evidence') {
                return { error: 'Evidence and "asserted" say how a software version is known: give the version too, or choose unknown.' };
            }
            o.software_version = 'unknown';
            o.version_source = 'unknown';
            return { options: o };
        }
        o.software_version = version;
        if (form.how === 'evidence') {
            if (!hasEvidence) {
                return { error: `Load the version evidence file (such as show version output) that confirms ${version}, or say the version is asserted.` };
            }
            o.version_source = 'evidence';
            o.evidence = String(form.evidence);
        } else if (form.how === 'asserted') {
            if (hasEvidence) {
                return { error: 'Give version evidence or say the version is asserted, not both.' };
            }
            o.version_source = 'asserted';
        } else {
            return { error: `Say how software version ${version} is known: from an evidence file (confirmed) or asserted (a person says so).` };
        }
        return { options: o };
    }

    /**
     * addSampleRequest is the engine's options for Add sample: {options:
     * {parser, ...sampleOptions}} or {error}.
     */
    function addSampleRequest(parserDir, form, existing) {
        if (!parserDir) {
            return { error: 'Open a parser to add a sample to.' };
        }
        const r = sampleOptions(form, existing);
        return r.error ? r : { options: Object.assign({ parser: parserDir }, r.options) };
    }

    /**
     * newParserRequest is the engine's options for New parser from its
     * form ({platform, version, command, template, sample?}: sample is the
     * optional first sample's form, used when it has a name or text).
     * {options} or {error}. The engine decides the rest (folder names,
     * clashes, the platform's spelling, the template compiling). Nothing
     * is trimmed, as for gottp parser new's flags.
     */
    function newParserRequest(form) {
        const o = {
            platform: form.platform || '',
            software_version: form.version || '',
            command: form.command || '',
            template: form.template || '',
        };
        for (const [k, what] of [['platform', 'the platform'], ['software_version', 'the software version (or unknown)'], ['command', 'the command']]) {
            if (o[k] === '') {
                return { error: `A new parser needs ${what}.` };
            }
        }
        if (isBlank(o.template)) {
            return { error: 'A new parser needs a template.' };
        }
        const s = form.sample;
        if (s && ((s.name || '') !== '' || (s.text || '') !== '' || s.expectEmpty)) {
            const r = sampleOptions(s, []);
            if (r.error) {
                return { error: `First sample: ${r.error}` };
            }
            o.sample = r.options;
        }
        return { options: o };
    }

    /**
     * outsideWrites lists the paths of a step's files that are not where it
     * may write: inside dir/ (and, for a new platform, its platform.yaml),
     * never an approved output or guard.yaml. The engine already keeps
     * them there; this is the editor's own check before anything is saved.
     */
    function outsideWrites(paths, dir, also) {
        return paths.filter(p => !(p.startsWith(dir + '/') || (also || []).includes(p)) || neverWritten(p) || p.split('/').some(x => x === '..' || x === '.' || x === ''));
    }

    /**
     * addSample is Add sample, as `gottp sample add`: the engine checks the
     * request (the name rule, a clash, the guard on the name, how the
     * version is known) and returns the new sample, its version evidence
     * and the manifest with the new, unapproved entry, all inside the
     * parser's folder. The editor writes only the sample, its evidence and
     * the manifest (no other path, and no file but the manifest that
     * exists already); they are written as one change set, made from the
     * parser's files as read (refused when any changed since). The result
     * carries the sample guard's findings in the new files. Adding a
     * sample approves nothing and changes no provenance. Statuses: error,
     * added.
     */
    async function addSample(ctx, options) {
        const res = await ctx.engine.engineAddSample(filesObject(ctx.files), options);
        if (res.error) {
            return engineError(res);
        }
        const r = res.result;
        const out = written(res.files);
        const dir = options.parser;
        const may = [`${dir}/manifest.yaml`, `${dir}/samples/${options.name}.txt`, `${dir}/evidence/${options.name}-version.txt`];
        const paths = out.map(f => f.path);
        const bad = outsideWrites(paths, dir).concat(paths.filter(p => !may.includes(p) || (p !== may[0] && ctx.files.has(p))));
        if (bad.length > 0 || r.parser !== dir || r.sample !== options.name) {
            return { status: 'error', error: `refusing to write ${[...new Set(bad)].join(', ') || r.parser}: adding a sample writes only its sample, its version evidence and the manifest, inside ${dir}`, problems: [] };
        }
        const record = await ctx.session.save({ reason: `add sample ${r.sample} to ${r.parser}`, files: out, reads: filesUnder(ctx, r.parser) });
        return { status: 'added', result: r, files: out, record };
    }

    /**
     * newParser is New parser, as `gottp parser new`: the engine derives
     * the folder from the identity, refuses a parser that exists (under any
     * spelling), a platform spelled otherwise and a template that doesn't
     * compile, and returns manifest.yaml (generator human) and
     * template.ttp, platform.yaml for a new platform, and, with a first
     * sample, the sample (unapproved) and its evidence. They are all new
     * files, written as one change set (refused when any exists by then).
     * Statuses: error, created.
     */
    async function newParser(ctx, options, opts = {}) {
        const o = Object.assign({}, options);
        if (!o.created) {
            o.created = nowSeconds(opts.now);
        }
        const res = await ctx.engine.engineNewParser(filesObject(ctx.files), o);
        if (res.error) {
            return engineError(res);
        }
        const r = res.result;
        const out = written(res.files);
        const platformFile = r.parser.split('/')[0] + '/platform.yaml';
        const bad = outsideWrites(out.map(f => f.path), r.parser, r.new_platform ? [platformFile] : []);
        const existing = out.filter(f => ctx.files.has(f.path)).map(f => f.path);
        if (bad.length > 0 || existing.length > 0) {
            return { status: 'error', error: `refusing to write ${bad.concat(existing).join(', ')}: a new parser writes only new files inside ${r.parser}`, problems: [] };
        }
        const reads = ['library.yaml'].concat(r.new_platform ? [] : [platformFile]);
        const record = await ctx.session.save({ reason: `new parser ${r.parser}`, files: out, reads });
        return { status: 'created', result: r, files: out, record };
    }

    const api = {
        approve,
        scan,
        accept,
        anonymizeInPlace,
        exportZip,
        exportReports,
        reportFindings,
        newKey,
        importKey,
        exportKey,
        exportOriginals,
        discardOriginals,
        libraryKey,
        wayOutOptions,
        guardChoices,
        newLibraryFiles,
        saveGenerated,
        parserDirOf,
        cleanName,
        isBlank,
        checkSampleName,
        suggestSampleName,
        decodeText,
        sampleOptions,
        addSampleRequest,
        newParserRequest,
        outsideWrites,
        addSample,
        newParser,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.LibrarySteps = api;
    }
})(typeof window !== 'undefined' ? window : this);
