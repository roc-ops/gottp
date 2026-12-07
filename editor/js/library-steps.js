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

    /** The sample-set helpers (js/samples.js). */
    const Samples = (typeof module !== 'undefined' && module.exports) ? require('./samples.js') : root.EditorSamples;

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
        // A parser of a library arranged by command (ADR 0005): its
        // command's folder and its version list, and its folder of the
        // library's view.
        const [plat, version, stem] = String(dir).split('/');
        return [...ctx.files.keys()].filter(p => p.startsWith(dir + '/') ||
            (stem !== undefined && (p.startsWith(`${plat}/commands/${stem}/`) || p === `${plat}/versions/${version}.yaml`)));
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
     * ofParser reports whether a step writing parser id
     * (<platform>/<software_version>/<command_stem>) may write path: a file
     * of its command's folder, <platform>/commands/<command_stem>/, or a
     * version list of its platform, <platform>/versions/<v>.yaml, as the
     * library is arranged by command (ADR 0005); or a file of its folder of
     * the library's view.
     */
    function ofParser(path, id) {
        const [plat, , stem] = String(id).split('/');
        const parts = path.split('/');
        return path.startsWith(id + '/') || path.startsWith(`${plat}/commands/${stem}/`) ||
            (parts.length === 3 && parts[0] === plat && parts[1] === 'versions' && parts[2].endsWith('.yaml'));
    }

    /** isLayoutDoc: a library file a step may replace (command.yaml, templates.yaml, a version list). */
    function isLayoutDoc(path) {
        const parts = path.split('/');
        return /(^|\/)(command|templates|schema)\.yaml$/.test(path) || (parts.length === 3 && parts[1] === 'versions');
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
        const bad = out.filter(f => neverWritten(f.path) || !ofParser(f.path, r.path));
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
        const o = { name, text, expect_empty: !!form.expectEmpty };
        if (form.sourceName) {
            o.source_name = String(form.sourceName);
        }
        // Hardware is information only; the version list a new software
        // version starts from is the engine's nearest unless named
        // (gottp sample add --based-on). Both are given as typed.
        if (form.hardware) {
            o.hardware = String(form.hardware);
        }
        if (form.basedOn) {
            o.based_on = String(form.basedOn);
        }
        const err = versionOptions(o, form);
        return err ? { error: err } : { options: o };
    }

    /**
     * versionOptions sets o's software_version, version_source and
     * evidence from a form's version, how and evidence, as gottp sample
     * add does from --version, --evidence and --asserted: no version is
     * unknown, a version says how it is known, and evidence goes only with
     * 'evidence'. It returns why it can't, or ''.
     */
    function versionOptions(o, form) {
        const version = form.version || '';
        const hasEvidence = form.evidence !== undefined && form.evidence !== null;
        if (version === '' || version === 'unknown') {
            if (hasEvidence || form.how === 'asserted' || form.how === 'evidence') {
                return 'Evidence and "asserted" say how a software version is known: give the version too, or choose unknown.';
            }
            o.software_version = 'unknown';
            o.version_source = 'unknown';
            return '';
        }
        o.software_version = version;
        if (form.how === 'evidence') {
            if (!hasEvidence) {
                return `Load the version evidence file (such as show version output) that confirms ${version}, or say the version is asserted.`;
            }
            o.version_source = 'evidence';
            o.evidence = String(form.evidence);
        } else if (form.how === 'asserted') {
            if (hasEvidence) {
                return 'Give version evidence or say the version is asserted, not both.';
            }
            o.version_source = 'asserted';
        } else {
            return `Say how software version ${version} is known: from an evidence file (confirmed) or asserted (a person says so).`;
        }
        return '';
    }

    /** compareNames orders names as Go's sort.Strings does (by code point). */
    function compareNames(a, b) {
        const x = Array.from(a, c => c.codePointAt(0));
        const y = Array.from(b, c => c.codePointAt(0));
        for (let i = 0; i < x.length && i < y.length; i++) {
            if (x[i] !== y[i]) {
                return x[i] - y[i];
            }
        }
        return x.length - y.length;
    }

    /**
     * inputNamesOf is a multi-input parser's declared input names (its
     * entry's inputs: name → command), sorted as the engine sorts them.
     */
    function inputNamesOf(entry) {
        return Object.keys((entry && entry.inputs) || {}).sort(compareNames);
    }

    /**
     * setOptions builds the engine's options for one new sample set of a
     * multi-input parser from the Add sample form ({name, captures: {input:
     * text}, expectEmpty: [input], how, versionInput, version, evidence};
     * how is 'input' (the set's own capture of versionInput shows the
     * version), 'evidence', 'asserted' or 'unknown'), as gottp sample add
     * --name --input... builds them: every declared input (inputNames) has
     * a capture, an empty one only when listed under expect empty, and the
     * version is the parser's when it comes from a capture. Nothing is
     * trimmed: each capture goes to the engine as typed or loaded, byte
     * for byte. {options} or {error}.
     */
    function setOptions(form, existing, inputNames) {
        const name = form.name || '';
        const bad = checkSampleName(name, existing);
        if (bad) {
            return { error: bad.replace(/^A sample needs/, 'A sample set needs').replace(/a sample /, 'a sample set ') };
        }
        const names = inputNames || [];
        const empty = [...new Set(form.expectEmpty || [])].sort(compareNames);
        for (const e of empty) {
            if (!names.includes(e)) {
                return { error: `"${e}" is not one of the parser's inputs (${names.join(', ')}).` };
            }
        }
        const captures = form.captures || {};
        const inputs = {};
        for (const n of names) {
            const v = captures[n];
            const text = v === undefined || v === null ? '' : String(v);
            if (text.includes('\u0000')) {
                return { error: `The ${n} capture holds a NUL byte.` };
            }
            if (!empty.includes(n) && isBlank(text)) {
                return { error: `The ${n} capture is empty: paste or load it, or tick "expect empty" for ${n} when its command legitimately prints nothing to record.` };
            }
            inputs[n] = text;
        }
        const o = { name, inputs, expect_empty_inputs: empty };
        if (form.how === 'input') {
            const vi = form.versionInput || '';
            if (!names.includes(vi)) {
                return { error: 'Choose the input whose capture shows the software version.' };
            }
            if (isBlank(inputs[vi])) {
                return { error: `The ${vi} capture is empty, so it can't show the software version.` };
            }
            if (form.evidence !== undefined && form.evidence !== null) {
                return { error: `The version comes from the ${vi} capture: give no evidence file too.` };
            }
            o.software_version = form.version && form.version !== 'unknown' ? form.version : '';
            o.version_source = 'input';
            o.version_input = vi;
            return { options: o };
        }
        const err = versionOptions(o, form);
        return err ? { error: err } : { options: o };
    }

    /**
     * addSetRequest is the engine's options for Add sample on a
     * multi-input parser: {options: {parser, ...setOptions}} or {error}.
     */
    function addSetRequest(parserDir, form, existing, inputNames) {
        if (!parserDir) {
            return { error: 'Open a parser to add a sample set to.' };
        }
        const r = setOptions(form, existing, inputNames);
        return r.error ? r : { options: Object.assign({ parser: parserDir }, r.options) };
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
        if (form.kind === 'multi') {
            return multiParserRequest(form);
        }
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
     * multiParserRequest is newParserRequest for a multi-input parser
     * ({kind: 'multi', platform, version, name, template, inputs: [{name,
     * command, text, expectEmpty}], sample: {name, how, versionInput,
     * evidence}}): the parser's name in place of a command, and its
     * Inputs rows (input name → full command), each with its capture of
     * the optional first sample set. It refuses what gottp parser new
     * refuses before it writes: fewer than two inputs, a bad or repeated
     * input name, two inputs with one command once cleaned, and a name
     * that cleans to one of its own commands' cleaned forms. The engine
     * still decides (and checks the names with the sample guard). The
     * first set is used when it has a name or any capture, and its version
     * is the parser's. {options} or {error}.
     */
    function multiParserRequest(form) {
        const o = {
            platform: form.platform || '',
            software_version: form.version || '',
            name: form.name || '',
            inputs: {},
            template: form.template || '',
        };
        for (const [k, what] of [['platform', 'the platform'], ['software_version', 'the software version (or unknown)'], ['name', 'a name that says what it joins (such as interfaces with version)']]) {
            if (o[k] === '') {
                return { error: `A new parser needs ${what}.` };
            }
        }
        const rows = form.inputs || [];
        if (rows.length < MIN_INPUTS) {
            return { error: `A multi-input parser reads at least ${MIN_INPUTS} commands: give each an Inputs row (input name → full command).` };
        }
        const byCommand = new Map(); // cleaned command → input
        for (let i = 0; i < rows.length; i++) {
            const n = rows[i].name || '';
            const c = rows[i].command || '';
            if (n === '') {
                return { error: `Inputs row ${i + 1} needs an input name.` };
            }
            if (!SAMPLE_NAME_RE.test(n)) {
                return { error: `Input name "${n}" must start with a lowercase letter or digit and hold only lowercase letters, digits, '.', '_' and '-' (it names the capture files samples/<set>/${n}.txt and the template's input=).` };
            }
            if (Object.prototype.hasOwnProperty.call(o.inputs, n)) {
                return { error: `Input ${n} is given twice.` };
            }
            if (c === '') {
                return { error: `Input ${n} needs its full command (no alias).` };
            }
            const cc = cleanName(c);
            if (cc === '') {
                return { error: `Input ${n}'s command "${c}" has no letter or digit.` };
            }
            if (byCommand.has(cc)) {
                return { error: `Inputs ${byCommand.get(cc)} and ${n} have one command once cleaned (${cc}): each input is a different command.` };
            }
            byCommand.set(cc, n);
            o.inputs[n] = c;
        }
        const stem = cleanName(o.name);
        if (stem === '') {
            return { error: 'The parser\'s name has no letter or digit: its folder is named after it.' };
        }
        if (byCommand.has(stem)) {
            const n = byCommand.get(stem);
            return { error: `The name "${o.name}" cleans to ${stem}, the cleaned form of input ${n}'s command "${o.inputs[n]}": choose a name that says what the parser joins, so it can't be taken for a single-command parser of that command.` };
        }
        if (isBlank(o.template)) {
            return { error: 'A new parser needs a template.' };
        }
        const s = form.sample || {};
        const used = (s.name || '') !== '' || rows.some(r => (r.text || '') !== '' || r.expectEmpty);
        if (used) {
            const captures = {};
            for (const r of rows) {
                captures[r.name] = r.text || '';
            }
            const r = setOptions({
                name: s.name || '', captures, expectEmpty: rows.filter(x => x.expectEmpty).map(x => x.name),
                how: s.how, versionInput: s.versionInput, version: s.how === 'unknown' ? '' : o.software_version, evidence: s.evidence,
            }, [], Object.keys(o.inputs).sort(compareNames));
            if (r.error) {
                return { error: `First sample set: ${r.error}` };
            }
            o.sample = r.options;
        }
        return { options: o };
    }

    /** The fewest inputs a multi-input parser declares (parser.MinInputs). */
    const MIN_INPUTS = 2;

    /**
     * proposeInputName is an input name for a scratch pad tab: the tab's
     * name lowercased, every run of characters the input name rule doesn't
     * allow one '-', and no leading '.', '_' or '-'. Empty when nothing is
     * left.
     */
    function proposeInputName(tab) {
        return String(tab || '').toLowerCase().replace(/[^a-z0-9._-]+/g, '-').replace(/^[^a-z0-9]+/, '').slice(0, MAX_SAMPLE_NAME_BYTES);
    }

    /**
     * renameTemplateInputs rewrites the names in the template's input="…"
     * (or '…') attributes by renames ([[from, to]]), each comma-separated
     * name matched whole; nothing else in the template changes (an
     * attribute such as data-input= or myinput= isn't input=).
     */
    function renameTemplateInputs(template, renames) {
        const map = new Map(renames || []);
        if (map.size === 0) {
            return String(template || '');
        }
        return String(template || '').replace(/(?<=\s)input(\s*=\s*)(?:"([^"]*)"|'([^']*)')/g, (m, eq, dq, sq) => {
            const list = dq !== undefined ? dq : sq;
            const q = dq !== undefined ? '"' : "'";
            const out = list.split(',').map(part => {
                const name = part.trim();
                return map.has(name) ? part.replace(name, map.get(name)) : part;
            }).join(',');
            return `input${eq}${q}${out}${q}`;
        });
    }

    /**
     * scratchProposal is what "Save scratch pad as parser" proposes from
     * the scratch pad ({template, inputs: {tab: text}}): with one tab, a
     * single-command parser whose first sample is the tab's text ({kind:
     * 'single', template, text}); with more, a multi-input parser with one
     * input per tab ({kind: 'multi', template, inputs: [{tab, name,
     * command: '', text}], renamed: [[tab, name]]}). An input is named
     * after its tab (proposeInputName; a repeat gets -2, -3, …), and its
     * command is left for the person; the first sample set is the tabs'
     * texts. A tab whose name changes is renamed in the template's input=
     * too, so the template still routes each capture.
     *
     * With one tab of several samples (#585, scratch.inputSamples as a
     * workspace keeps them), the single-command proposal also has name
     * (the first sample's, under the sample name rule) and more: [{from,
     * name, text}], the other samples, which "Save scratch pad as parser"
     * adds with Add sample once the parser exists. With several tabs, each
     * input's shown sample goes in the first sample set.
     */
    function scratchProposal(scratch) {
        const tabs = Object.entries((scratch && scratch.inputs) || {});
        const template = String((scratch && scratch.template) || '');
        if (tabs.length <= 1) {
            const set = tabs.length ? Samples.setsFromSaved({ [tabs[0][0]]: tabs[0][1] }, scratch.inputSamples)[tabs[0][0]] : null;
            if (!set || set.samples.length <= 1) {
                return { kind: 'single', template, text: tabs.length ? String(tabs[0][1] || '') : '' };
            }
            // An input with several samples (#585): each becomes a library
            // sample, the first through New parser's first sample, the
            // others through Add sample, in the input's order, blank ones
            // left out. Names follow the sample name rule.
            const used = new Set();
            const samples = set.samples.filter(x => String(x.text || '').trim() !== '').map(x => {
                const base = proposeInputName(x.name) || 'sample';
                let name = base;
                for (let i = 2; used.has(name); i++) {
                    const suffix = `-${i}`;
                    name = base.slice(0, MAX_SAMPLE_NAME_BYTES - suffix.length) + suffix;
                }
                used.add(name);
                return { from: x.name, name, text: x.text };
            });
            if (samples.length <= 1) {
                return { kind: 'single', template, text: samples.length ? samples[0].text : '' };
            }
            return { kind: 'single', template, text: samples[0].text, name: samples[0].name, more: samples.slice(1) };
        }
        const used = new Set();
        const inputs = tabs.map(([tab, text]) => {
            const base = proposeInputName(tab) || 'input';
            let name = base;
            for (let i = 2; used.has(name); i++) {
                // The suffix fits the limit: the base gives way to it.
                const suffix = `-${i}`;
                name = base.slice(0, MAX_SAMPLE_NAME_BYTES - suffix.length) + suffix;
            }
            used.add(name);
            return { tab, name, command: '', text: String(text || '') };
        });
        const renamed = inputs.filter(i => i.name !== i.tab).map(i => [i.tab, i.name]);
        return { kind: 'multi', template: renameTemplateInputs(template, renamed), inputs, renamed };
    }

    /**
     * extraSampleForm is the Add sample form for one of a scratch input's
     * other samples (#585), added after New parser made the parser from
     * its first sample (first: that sample's form; m: {name, text}). Its
     * provenance is only what the person stated for it (#585 review B1):
     * never the first sample's evidence, hardware, source file or based-on,
     * since the captures may be of other devices. Only when the person
     * ticked "all samples are from the same device and software version"
     * (sameVersion) does it carry the first sample's software version, as
     * the person's assertion (or unknown when the first's is unknown);
     * otherwise there is no form (null): the sample isn't added, and the
     * person adds it with Add sample, saying how its version is known.
     */
    function extraSampleForm(first, m, sameVersion) {
        if (!sameVersion) {
            return null;
        }
        const f = first || {};
        const version = f.version && f.version !== 'unknown' ? String(f.version) : '';
        return { name: m.name, text: m.text, expectEmpty: false, version, how: version ? 'asserted' : 'unknown' };
    }

    /**
     * outsideWrites lists the paths of a step's files that are not where it
     * may write: inside dir/ (and, for a new platform, its platform.yaml),
     * never an approved output or guard.yaml. The engine already keeps
     * them there; this is the editor's own check before anything is saved.
     */
    function outsideWrites(paths, dir, also) {
        return paths.filter(p => !(ofParser(p, dir) || (also || []).includes(p)) || neverWritten(p) || p.split('/').some(x => x === '..' || x === '.' || x === ''));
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
        // The sample, its version evidence and the layout files naming it
        // (command.yaml, a version list), in its command's folder: a
        // sample of another software version goes to that version's
        // parser of the command. Only a layout file may exist already.
        const [plat, , stem] = dir.split('/');
        const sameCommand = String(r.parser).split('/')[0] === plat && String(r.parser).split('/')[2] === stem;
        const sv = String(r.parser).split('/')[1];
        const cdir = `${plat}/commands/${stem}`;
        const name = options.name;
        const sampleRels = options.inputs ? Object.keys(options.inputs).map(i => `${name}/${i}.txt`) : [`${name}.txt`];
        const may = [`${dir}/manifest.yaml`, `${dir}/evidence/${name}-version.txt`, ...sampleRels.map(r => `${dir}/samples/${r}`),
            `${cdir}/command.yaml`, `${plat}/versions/${sv}.yaml`, `${cdir}/evidence/${sv}/${name}-version.txt`, ...sampleRels.map(r => `${cdir}/samples/${sv}/${r}`)];
        const paths = out.map(f => f.path);
        const bad = outsideWrites(paths, dir).concat(paths.filter(p => !may.includes(p) || (ctx.files.has(p) && !isLayoutDoc(p) && p !== may[0])));
        if (bad.length > 0 || !sameCommand || r.sample !== options.name) {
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
        const existing = out.filter(f => ctx.files.has(f.path) && !isLayoutDoc(f.path)).map(f => f.path);
        if (bad.length > 0 || existing.length > 0) {
            return { status: 'error', error: `refusing to write ${bad.concat(existing).join(', ')}: a new parser writes only new files inside ${r.parser}`, problems: [] };
        }
        const reads = ['library.yaml'].concat(r.new_platform ? [] : [platformFile]);
        const record = await ctx.session.save({ reason: `new parser ${r.parser}`, files: out, reads });
        return { status: 'created', result: r, files: out, record };
    }

    // ---- Writing a library arranged by command (ADR 0005, #662) ----------

    /**
     * WriteRefusal is a write the engine refused with an option of its own
     * (the shared-change rule's new number, or a command-wide confirmation):
     * message is the engine's words, refusal its typed result ({kind:
     * 'shared-change', changed, failing, warnings} or {kind: 'command-wide',
     * command, versions}), and changeSet the change set as the editor made
     * it, to save again with the person's answer (answerRefusal).
     */
    class WriteRefusal extends Error {
        constructor(message, refusal, changeSet) {
            super(message);
            this.name = 'WriteRefusal';
            this.refusal = refusal;
            this.changeSet = changeSet;
        }
    }

    const REFUSAL_KINDS = new Set(['shared-change', 'command-wide']);

    // The change sets answerRefusal made: the only ones whose writeOptions
    // toReal passes to the engine. A change set any other caller hands
    // the session with writeOptions is refused, so the engine's options
    // come only from answering a refusal (with its confirmation).
    const answered = new WeakSet();

    /**
     * isViewPath reports whether p is in a parser folder of the library's
     * view: "<platform>/<software_version>/<command_stem>/<file>", the
     * second part not one of the platform's own folders.
     */
    function isViewPath(p) {
        const parts = p.split('/');
        return parts.length >= 4 && parts[1] !== 'commands' && parts[1] !== 'versions' && !parts[1].startsWith('.');
    }

    /**
     * toReal maps a change set's files written to parser folders of the
     * library's view to the library's own files (engineWriteback, over
     * real, the library's own files: Map<path, Uint8Array>). The change
     * set's writeOptions ({new_number, command_wide}) go to the engine as
     * they are: only answerRefusal sets them. A refusal the engine answers
     * with an option throws a WriteRefusal; any other refusal an Error with
     * the engine's words.
     */
    async function toReal(engine, real, changeSet) {
        if (changeSet.writeOptions && !answered.has(changeSet)) {
            throw new Error('write options (a new number, a command-wide confirmation) come only from answering the engine\'s refusal; nothing was saved');
        }
        const files = changeSet.files || [];
        const view = files.filter(f => isViewPath(f.path) && f.data !== null);
        const viewReads = (changeSet.reads || []).filter(isViewPath);
        const plain = Object.assign({}, changeSet);
        delete plain.writeOptions;
        if (view.length === 0 && viewReads.length === 0) {
            return plain;
        }
        const changes = {};
        for (const f of view) {
            changes[f.path] = typeof f.data === 'string' ? new TextEncoder().encode(f.data) : f.data;
        }
        const res = await engine.engineWriteback(filesObject(real), changes, viewReads, changeSet.writeOptions || {});
        if (res.error) {
            if (res.result && REFUSAL_KINDS.has(res.result.kind)) {
                throw new WriteRefusal(res.error, res.result, changeSet);
            }
            throw new Error(res.error);
        }
        const out = files.filter(f => !isViewPath(f.path));
        for (const [path, data] of Object.entries(res.files || {})) {
            if (!out.some(f => f.path === path)) {
                out.push({ path, data });
            }
        }
        const written = new Set(out.map(f => f.path));
        // What the engine decided over: each written command's folder and
        // the platform's version lists (who shares what), so the save is
        // refused as a conflict when any of it changed since it was read.
        const decided = [];
        for (const key of new Set(view.map(f => {
            const [plat, , stem] = f.path.split('/');
            return `${plat}/${stem}`;
        }))) {
            const [plat, stem] = key.split('/');
            for (const p of real.keys()) {
                if (p.startsWith(`${plat}/commands/${stem}/`) || (p.startsWith(`${plat}/versions/`) && p.endsWith('.yaml'))) {
                    decided.push(p);
                }
            }
        }
        const reads = (changeSet.reads || []).filter(p => !isViewPath(p))
            .concat(((res.result && res.result.reads) || []), decided)
            .filter(p => !written.has(p));
        return Object.assign(plain, { files: out, reads: [...new Set(reads)].sort() });
    }

    /** versionsOf are the parsers (view ids) a change set writes through, sorted. */
    function versionsOf(changeSet) {
        const out = new Set();
        for (const f of (changeSet && changeSet.files) || []) {
            if (isViewPath(f.path)) {
                out.add(f.path.split('/').slice(0, 3).join('/'));
            }
        }
        return [...out].sort(compareNames);
    }

    /**
     * refusalView is what the editor shows of a WriteRefusal and what it
     * offers: {title, message (the engine's words, its warnings included),
     * items ([{parser, name, reason, samples, text}]: each version and
     * why), choices ([{id, label, options, confirm}])}. The choices are the
     * engine's own options and nothing else: a new number for the
     * shared-change rule; for a change to what every version shares, a
     * command-wide confirmation for exactly the versions the engine named
     * (with a second question, confirm). nameOf(parser id) is the software
     * version as the tree shows it (by default the id's folder).
     */
    function refusalView(err, nameOf) {
        const name = id => (nameOf && nameOf(id)) || String(id).split('/')[1] || id;
        const r = err.refusal || {};
        const names = versionsOf(err.changeSet).map(name);
        const only = names.length ? `${names.join(', ')} only` : 'the versions you changed only';
        if (r.kind === 'shared-change') {
            const changed = r.changed || [];
            const what = changed.some(p => /\/schema\/\d+\.yang$/.test(p)) && !changed.some(p => /\/templates\/\d+\.ttp$/.test(p))
                ? 'schema revision' : (changed.some(p => /\/schema\/\d+\.yang$/.test(p)) ? 'template and schema revision' : 'template');
            return {
                title: `Shared ${what}: the change can't reach every version that uses it`,
                message: err.message,
                changed,
                items: (r.failing || []).map(f => ({
                    parser: f.parser,
                    name: name(f.parser),
                    reason: f.reason,
                    samples: f.samples || [],
                    text: `${name(f.parser)}: ${f.reason}${f.samples && f.samples.length ? ` (${f.samples.join(', ')})` : ''}`,
                })),
                choices: [{
                    id: 'new-number',
                    label: `Save as a new ${what} for ${only}`,
                    options: { new_number: true },
                    confirm: '',
                }],
            };
        }
        if (r.kind === 'command-wide') {
            const others = (r.versions || []).slice();
            const shown = others.map(name);
            return {
                title: `This change applies to other software versions of ${r.command}`,
                message: err.message,
                changed: [],
                items: others.map(p => ({ parser: p, name: name(p), reason: 'shares it', samples: [], text: name(p) })),
                choices: [{
                    id: 'command-wide',
                    label: `Apply to ${shown.join(', ')} too`,
                    options: { command_wide: others },
                    confirm: `Apply this change to ${shown.join(', ')} too (${r.command})? It changes what ${shown.length === 1 ? 'that software version uses' : 'those software versions use'}, not only the version you edited. If anything else would be reached when it saves, it is refused again.`,
                }],
            };
        }
        return { title: 'Not saved', message: err.message, changed: [], items: [], choices: [] };
    }

    /**
     * answerRefusal saves a refused change set again with the person's
     * answer: one of refusalView(err).choices. confirm(question) is
     * required, and is asked whenever the choice has a second question (a
     * command-wide change): no answer, nothing saved. It is the only way a
     * change set gets the engine's options (toReal refuses them on any
     * other), so they are only ever the person's choice. Returns the
     * change set's record, or null when the second question is declined;
     * a new refusal (the reach changed since) throws again.
     */
    async function answerRefusal(ctx, err, choice, confirm) {
        if (!(err instanceof WriteRefusal) || !choice) {
            throw new Error('nothing to answer');
        }
        if (typeof confirm !== 'function') {
            throw new Error('answering a refusal needs the person\'s confirmation');
        }
        const offered = refusalView(err).choices.find(c => c.id === choice.id);
        if (!offered) {
            throw new Error(`the engine didn't offer ${choice.id} for this refusal`);
        }
        if (offered.confirm && !(await confirm(choice.confirm || offered.confirm))) {
            return null;
        }
        const cs = Object.assign({}, err.changeSet, { writeOptions: offered.options });
        answered.add(cs);
        return ctx.session.save(cs);
    }

    /**
     * approveTemplate is approve by template (gottp approve
     * <platform>/commands/<stem>/templates/<n>): every software version
     * that uses it approved in one step. opts.confirm(result) is shown the
     * dry run (the versions, their new outputs and the skipped ones) and
     * must say yes; the approval then writes the same files. Statuses:
     * failed (the gates), cancelled, approved.
     */
    async function approveTemplate(ctx, ref, opts) {
        const accepted = opts.accepted || nowSeconds(opts.now);
        const files = filesObject(ctx.files);
        const dry = await ctx.engine.engineApproveTemplate(files, { template: ref, accepted, dry_run: true });
        if (dry.error) {
            return engineError(dry);
        }
        if (!dry.result.passed) {
            return { status: 'failed', result: dry.result };
        }
        if (!(await opts.confirm(dry.result))) {
            return { status: 'cancelled', result: dry.result };
        }
        const real = await ctx.engine.engineApproveTemplate(files, { template: ref, accepted, dry_run: false });
        if (real.error) {
            return engineError(real);
        }
        const out = written(real.files);
        const shown = (dry.result.changes || []).filter(c => c.status !== 'unchanged').map(c => c.path).sort();
        if (JSON.stringify(out.map(f => f.path).sort()) !== JSON.stringify(shown)) {
            return { status: 'error', error: `the approval would write ${out.map(f => f.path).join(', ')}, not the files the dry run showed (${shown.join(', ')}); nothing was written`, problems: [] };
        }
        const cdir = ref.split('/templates/')[0];
        const record = await ctx.session.save({ reason: `approve ${ref}`, files: out, reads: filesUnder(ctx, cdir).concat(versionListsOf(ctx, ref.split('/')[0])) });
        return { status: 'approved', result: real.result, files: out, record };
    }

    function versionListsOf(ctx, platform) {
        return [...ctx.files.keys()].filter(p => p.startsWith(`${platform}/versions/`)).sort();
    }

    /**
     * setHardware sets one sample's hardware (information only) through
     * the engine (engineSampleHardware → the parser's manifest of the
     * view), saved as one change set; the write goes to command.yaml.
     * Statuses: error, unchanged, saved.
     */
    async function setHardware(ctx, parser, sample, hardware) {
        const res = await ctx.engine.engineSampleHardware(filesObject(ctx.files), { parser, sample, hardware });
        if (res.error) {
            return engineError(res);
        }
        const out = written(res.files);
        if (out.length !== 1 || out[0].path !== `${parser}/manifest.yaml`) {
            return { status: 'error', error: `refusing to write ${out.map(f => f.path).join(', ')}: a sample's hardware is in its parser's manifest`, problems: [] };
        }
        const before = ctx.files.get(out[0].path);
        if (before && bytesEqual(before, out[0].data)) {
            return { status: 'unchanged' };
        }
        const record = await ctx.session.save({ reason: `hardware of sample ${sample} of ${parser}`, files: out, reads: [out[0].path] });
        return { status: 'saved', files: out, record };
    }

    function bytesEqual(a, b) {
        if (a.length !== b.length) {
            return false;
        }
        for (let i = 0; i < a.length; i++) {
            if (a[i] !== b[i]) {
                return false;
            }
        }
        return true;
    }

    // The revision label answers (confirmations and raises, #674) that
    // answerLabels made, each with the export it answers ({platforms,
    // record}) and whether an export that writes has used it: the only
    // ones exportBundle passes to the engine. Any other extra naming them
    // is refused, so they come only from the export dialog's own flow,
    // only for revisions a dry run listed, and only for that export.
    const labelAnswers = new WeakMap();
    // The bundle results exportBundle itself returned, each with a frozen
    // copy of what it listed when it returned it ({incompatible, all}:
    // the "<module>@<date>" keys) and the export it was for: the only
    // ones answerLabels answers, against that copy, so a change to the
    // result afterwards changes nothing it accepts.
    const bundleResults = new WeakMap();

    /** exportOf is the export opts are for: its platforms (sorted) and record flag. */
    function exportOf(opts) {
        return JSON.stringify([[...(opts.platforms || [])].sort(), !!opts.record]);
    }

    /** LABEL_OPTIONS are the engine's label options only a person gives. */
    const LABEL_OPTIONS = ['confirm_incompatible', 'raise'];

    /** RAISE_CLASSES are the classes a person may ask a revision to be raised to. */
    const RAISE_CLASSES = ['compatible', 'incompatible'];

    /** labelKey is a revision label's "<module>@<date>", as the engine's options name it. */
    function labelKey(l) {
        return `${l.module}@${l.date}`;
    }

    /** labelsOf are a bundle export result's revision labels (bundle.labels). */
    function labelsOf(result) {
        return (result && result.bundle && result.bundle.labels) || [];
    }

    /**
     * unconfirmedLabels are the result's incompatible revisions no person
     * has confirmed (library.BundleResult.Unconfirmed): while there are
     * any, the export writes nothing.
     */
    function unconfirmedLabels(result) {
        return labelsOf(result).filter(l => l.incompatible && !l.confirmed);
    }

    /**
     * labelsSignature is what a person reviewed of the result's labels:
     * each revision, its label and class, whether it is raised and
     * confirmed, and the changes that decided it. Two results with the
     * same signature ask the person the same thing.
     */
    function labelsSignature(result) {
        return JSON.stringify(labelsOf(result).map(l => [l.platform, labelKey(l), l.revisions, l.label, l.class, l.step_from || '', l.based_on || '',
            !!l.incompatible, !!l.raised, !!l.confirmed, (l.changes || []).map(c => [c.against || '', c.class, c.path, c.message])]));
    }

    /**
     * carryPicks are the person's picks (answerLabels' {confirm, raise})
     * that still hold after the labels changed from before to after: a
     * key ("<module>@<date>") names a revision by the date the export
     * gives it, so after a later day it may name another revision. A
     * confirmation is kept only when after lists its key for the same
     * revision (platform and numbers) as before; a raise is dropped when
     * after lists its key for another revision, and kept when after
     * doesn't list it (the dialog shows it as naming none, to withdraw).
     */
    function carryPicks(before, after, picks) {
        const ids = result => new Map(labelsOf(result).map(l => [labelKey(l), JSON.stringify([l.platform, l.revisions || []])]));
        const was = ids(before);
        const now = ids(after);
        const incompatible = new Set(labelsOf(after).filter(l => l.incompatible).map(labelKey));
        const same = k => was.has(k) && now.get(k) === was.get(k);
        const raise = {};
        for (const [k, c] of Object.entries((picks && picks.raise) || {})) {
            if (!now.has(k) || same(k)) {
                raise[k] = c;
            }
        }
        return { confirm: ((picks && picks.confirm) || []).filter(k => same(k) && incompatible.has(k)), raise };
    }

    /**
     * answerLabels is the person's answer to a dry run's revision labels:
     * the export options {confirm_incompatible, raise} for exportBundle.
     * result is a dry run exportBundle returned; picks are {confirm:
     * [key], raise: {key: class}}, each key "<module>@<date>". A
     * confirmation must name an incompatible revision the result lists; a
     * raise a revision it lists, or one prior (the answer the result was
     * checked with) raised already, so a raise the engine refused can be
     * withdrawn. The engine decides the rest (a raise never lowers). It is
     * the only way exportBundle takes these options.
     */
    function answerLabels(result, picks, prior) {
        const listed = bundleResults.get(result);
        if (!listed) {
            throw new Error('revision labels are answered only from a dry run of this export');
        }
        if (prior && (!labelAnswers.has(prior) || labelAnswers.get(prior).export !== listed.export)) {
            throw new Error('not an answer to a dry run of this export');
        }
        const priorRaise = (prior && prior.raise) || {};
        const confirm = [];
        for (const k of new Set((picks && picks.confirm) || [])) {
            if (!listed.incompatible.includes(k)) {
                throw new Error(`${k} isn't an incompatible revision this export lists, so there is nothing to confirm`);
            }
            confirm.push(k);
        }
        const raise = {};
        for (const [k, c] of Object.entries((picks && picks.raise) || {})) {
            if (!c) {
                continue;
            }
            if (!RAISE_CLASSES.includes(c)) {
                throw new Error(`${k}: a class is raised to compatible or incompatible, not ${c}`);
            }
            if (!listed.all.includes(k) && !(k in priorRaise)) {
                throw new Error(`${k} isn't a revision this export labels`);
            }
            raise[k] = c;
        }
        const out = {};
        if (confirm.length) {
            out.confirm_incompatible = confirm.sort();
        }
        if (Object.keys(raise).length) {
            out.raise = raise;
        }
        Object.freeze(out.confirm_incompatible || []);
        Object.freeze(out.raise || {});
        Object.freeze(out);
        labelAnswers.set(out, { export: listed.export, written: false });
        return out;
    }

    /**
     * exportBundle is the schema bundle export (gottp export bundle): the
     * bundle zip, and with opts.record (the person's opt-in) the
     * publication records, written into schema.yaml as one change set read
     * from every library file the export read, so it lands only on the
     * library as exported. A record is never overwritten (the engine
     * refuses). opts.extra is the person's answer to the revision labels
     * (answerLabels; any other is refused, and so is one made for other
     * platforms or record flag, or one an export that writes used
     * already). opts.reviewed, when given, is the labelsSignature the
     * person reviewed: an export that writes whose labels differ from it
     * records and hands over nothing (an export that writes with an
     * answer must give it). Statuses: error (with result:
     * the engine's bundle result, guard findings, problems and labels,
     * when it has one), dry-run, exported (data, fileName, recorded,
     * record).
     */
    async function exportBundle(ctx, opts) {
        const options = { platforms: opts.platforms, record: !!opts.record, dry_run: !!opts.dryRun };
        if (opts.now) {
            options.now = opts.now;
        }
        const extra = opts.extra || {};
        if (Object.keys(extra).length > 0) {
            const bound = labelAnswers.get(extra);
            if (!bound) {
                return { status: 'error', error: 'confirmations and raises of revision labels come only from the person\'s answer in the export dialog; nothing was exported', problems: [] };
            }
            if (bound.export !== exportOf(opts)) {
                return { status: 'error', error: 'this answer to the revision labels was given for an export of other platforms or another record choice; nothing was exported', problems: [] };
            }
            if (!options.dry_run) {
                if (bound.written) {
                    return { status: 'error', error: 'this answer to the revision labels was used for an export already; check the bundle again to answer anew. Nothing was exported', problems: [] };
                }
                if (typeof opts.reviewed !== 'string') {
                    return { status: 'error', error: 'an export with confirmed or raised revision labels needs the labels the person reviewed; nothing was exported', problems: [] };
                }
                bound.written = true;
            }
            for (const o of LABEL_OPTIONS) {
                if (extra[o] !== undefined) {
                    options[o] = extra[o];
                }
            }
        }
        const res = await ctx.engine.engineExportBundle(filesObject(ctx.files), options);
        if (res.result && typeof res.result === 'object') {
            const labels = labelsOf(res.result);
            bundleResults.set(res.result, {
                export: exportOf(opts),
                incompatible: Object.freeze(labels.filter(l => l.incompatible).map(labelKey)),
                all: Object.freeze(labels.map(labelKey)),
            });
        }
        if (res.error) {
            return Object.assign(engineError(res), { result: res.result });
        }
        if (options.dry_run) {
            return { status: 'dry-run', result: res.result };
        }
        if (typeof opts.reviewed === 'string' && labelsSignature(res.result) !== opts.reviewed) {
            return { status: 'error', error: 'the export\'s revision labels differ from those the person reviewed, so nothing was recorded or handed over: check the bundle again', problems: [], result: res.result };
        }
        const out = written(res.files);
        let record = null;
        if (out.length > 0) {
            if (!options.record || out.some(f => !/^[^/]+\/commands\/[^/]+\/schema\.yaml$/.test(f.path))) {
                return { status: 'error', error: `refusing to write ${out.map(f => f.path).join(', ')}: an export records only into a command's schema.yaml, and only when asked`, problems: [] };
            }
            const reads = [...ctx.files.keys()].filter(p => !isViewPath(p)).sort();
            record = await ctx.session.save({ reason: `record publications of ${opts.platforms.join(', ')}`, files: out, reads });
        }
        return { status: 'exported', result: res.result, data: res.data, fileName: res.result.file_name, recorded: out.map(f => f.path), record };
    }

    const api = {
        WriteRefusal,
        isViewPath,
        toReal,
        versionsOf,
        refusalView,
        answerRefusal,
        approveTemplate,
        setHardware,
        exportBundle,
        answerLabels,
        carryPicks,
        labelKey,
        labelsSignature,
        unconfirmedLabels,
        LABEL_OPTIONS,
        RAISE_CLASSES,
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
        setOptions,
        addSetRequest,
        multiParserRequest,
        inputNamesOf,
        compareNames,
        proposeInputName,
        renameTemplateInputs,
        scratchProposal,
        extraSampleForm,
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
