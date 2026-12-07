// Tests for Add sample and New parser (editor/js/library-steps.js and the
// forms in editor/js/library-dialogs.js): the request building and
// validation with no engine, and the steps over the real engine (the
// built gottp.wasm, loaded by ./engine.js) and fakes of IndexedDB and
// the File System Access API. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const ls = require('../js/library-store.js');
const steps = require('../js/library-steps.js');
const dialogs = require('../js/library-dialogs.js');
const { FakeDirectoryHandle, FakeIndexedDB } = require('./fakes.js');
const { engine } = require('./engine.js');

const enc = s => new TextEncoder().encode(s);
const dec = b => new TextDecoder().decode(b);

const ID = '0b7d3c1e-5a2f-4e8d-9c6b-3f1a2e4d5c6b';
const P = 'other-os/9-0/show-arp';
const AT = '2026-12-03T10:00:00Z';
const MAC = '02:00:5e:10:00:30';
const SAMPLE = `192.0.2.30 ${MAC} Gi0/3\r\n198.51.100.31 02:00:5e:10:00:31 Gi0/4\r\n`;

// An invented library: documentation-range addresses, and locally
// administered MACs (which the sample guard flags).
const LIBRARY = {
    'library.yaml': `format_version: 1\nid: ${ID}\nname: example-parsers\n`,
    'other-os/platform.yaml': 'platform: Other-OS\n',
    'other-os/versions/9-0.yaml': 'software_version: "9.0"\ncommands:\n  show-arp:\n    template: 1\n',
    'other-os/commands/show-arp/command.yaml': 'command: show arp\ncommand_stem: show-arp\nsamples:\n  9-0:\n    dist-1:\n      software_version: "9.0"\n      version_source: asserted\n',
    'other-os/commands/show-arp/templates.yaml': 'templates:\n  1:\n    provenance:\n      generator: human\n',
    'other-os/commands/show-arp/templates/1.ttp': '<group name="arp*">\n{{ ip | IP }} {{ mac | MAC }} {{ interface | re("Gi\\\\S+") }}\n</group>\n',
    'other-os/commands/show-arp/samples/9-0/dist-1.txt': '192.0.2.10 02:00:5e:10:00:01 Gi0/0\n',
    'other-os/commands/show-arp/expected/9-0/dist-1.json': '[{"arp": [{"interface": "Gi0/0", "ip": "192.0.2.10", "mac": "02:00:5e:10:00:01"}]}]\n',
};

// PC is P's command folder in the library.
const PC = 'other-os/commands/show-arp';

function libraryMap(extra = {}) {
    return new Map(Object.entries(Object.assign({}, LIBRARY, extra)).map(([p, s]) => [p, enc(s)]));
}

async function workingCopy(idb, files = libraryMap()) {
    const wc = await ls.WorkingCopyStore.open(idb, { dbName: 'wc-samples' });
    await wc.replaceAll(files, { name: 'example.zip' });
    return wc;
}

async function context(store, eng) {
    const session = new ls.LibrarySession(store);
    const files = await session.open();
    return { session, engine: eng, keys: null, files, libraryId: ID };
}

async function refreshed(ctx) {
    ctx.files = await ctx.session.readAll();
    return ctx;
}

// ---- Validation and request building (no engine) --------------------------

test('cleanName is parser.CleanName', () => {
    assert.equal(steps.cleanName('Show IP  ARP'), 'show-ip-arp');
    assert.equal(steps.cleanName('1.2(3)A'), '1-2-3-a');
    assert.equal(steps.cleanName('--x--'), 'x');
    assert.equal(steps.cleanName('../..'), '');
    assert.equal(steps.cleanName('Ünïcode'), 'n-code');
});

test('sample names follow the manifest rule, and a clash is refused', () => {
    assert.equal(steps.checkSampleName('lab-1', ['dist-1']), '');
    assert.equal(steps.checkSampleName('lab_1.a', []), '');
    for (const bad of ['', '..', '.hidden', 'a/b', '../../x', '/etc/passwd', 'Lab', 'lab 1', 'lab\u202e1', 'läb', '-x', 'a\\b']) {
        assert.notEqual(steps.checkSampleName(bad, []), '', `accepted ${JSON.stringify(bad)}`);
    }
    assert.match(steps.checkSampleName('lab.txt', []), /ends in \.txt/);
    assert.match(steps.checkSampleName('dist-1', ['dist-1']), /already has a sample dist-1/);
    assert.match(steps.checkSampleName('a'.repeat(201), []), /too long/);
    assert.equal(steps.checkSampleName('a'.repeat(200), []), '');
});

test('a sample name is suggested from the file name, as gottp sample add does', () => {
    assert.equal(steps.suggestSampleName('Lab 1.txt'), 'lab-1');
    assert.equal(steps.suggestSampleName('C:\\out\\edge-2.log'), 'edge-2');
    assert.equal(steps.suggestSampleName('dir/archive.tar.gz'), 'archive-tar');
    assert.equal(steps.suggestSampleName('.profile'), 'profile');
    assert.equal(steps.suggestSampleName('...txt'), '');
});

test('a loaded file is the engine\'s text exactly: CRLF and a BOM kept, bad UTF-8 and NUL refused', () => {
    assert.deepEqual(steps.decodeText(enc('a\r\nb\r\n')), { text: 'a\r\nb\r\n' });
    const bom = steps.decodeText(new Uint8Array([0xef, 0xbb, 0xbf, 0x61]));
    assert.equal(bom.text, '\ufeffa');
    assert.deepEqual(enc(bom.text), new Uint8Array([0xef, 0xbb, 0xbf, 0x61]));
    assert.match(steps.decodeText(new Uint8Array([0x61, 0xff]), 'the sample x.txt').error, /the sample x\.txt is not valid UTF-8/);
    assert.match(steps.decodeText(new Uint8Array([0x61, 0x00])).error, /NUL/);
});

test('Add sample request: how the version is known, as gottp sample add asks', () => {
    const base = { name: 'lab-3', text: SAMPLE, expectEmpty: false };
    const req = (form) => steps.addSampleRequest(P, Object.assign({}, base, form), ['dist-1']);
    assert.deepEqual(req({ version: '9.0', how: 'asserted' }).options, {
        parser: P, name: 'lab-3', text: SAMPLE, expect_empty: false, software_version: '9.0', version_source: 'asserted',
    });
    assert.deepEqual(req({ version: '9.0', how: 'evidence', evidence: 'Other-OS 9.0\n' }).options, {
        parser: P, name: 'lab-3', text: SAMPLE, expect_empty: false, software_version: '9.0', version_source: 'evidence', evidence: 'Other-OS 9.0\n',
    });
    // Nothing is trimmed: the engine gets what was typed, as the gottp
    // command gets its flags, and decides.
    assert.equal(req({ version: ' 9.0 ', how: 'asserted' }).options.software_version, ' 9.0 ');
    assert.match(req({ name: ' lab-3', how: 'unknown' }).error, /must start with/);
    // The loaded file's name goes along, for the engine's check of it.
    assert.equal(req({ how: 'unknown', sourceName: '10.20.30.40.txt' }).options.source_name, '10.20.30.40.txt');
    assert.equal('source_name' in req({ how: 'unknown', sourceName: '' }).options, false);
    for (const unknown of [{ version: '', how: 'unknown' }, { version: 'unknown', how: 'unknown' }, { version: '', how: '' }]) {
        const o = req(unknown).options;
        assert.equal(o.software_version, 'unknown');
        assert.equal(o.version_source, 'unknown');
        assert.equal('evidence' in o, false);
    }
    // A known version needs a choice; evidence needs its file; not both.
    assert.match(req({ version: '9.0', how: '' }).error, /Say how software version 9\.0 is known/);
    assert.match(req({ version: '9.0', how: 'evidence' }).error, /Load the version evidence/);
    assert.match(req({ version: '9.0', how: 'asserted', evidence: 'x' }).error, /not both/);
    assert.match(req({ version: '', how: 'asserted' }).error, /give the version too/);
    assert.match(req({ version: '', how: 'unknown', evidence: 'x' }).error, /give the version too/);
    // Name, clash, empty text, expect-empty, NUL, no parser.
    assert.match(req({ name: '../x', how: 'unknown' }).error, /must start with/);
    assert.match(req({ name: 'dist-1', how: 'unknown' }).error, /already has a sample/);
    assert.match(req({ text: ' \n', how: 'unknown' }).error, /The sample is empty/);
    assert.match(req({ text: '\u00a0\u3000\t', how: 'unknown' }).error, /The sample is empty/);
    // A byte order mark isn't white space to the engine (Go's
    // unicode.IsSpace), so a BOM-only sample goes to it, unlike JS trim().
    assert.equal(req({ text: '\ufeff', how: 'unknown' }).options.text, '\ufeff');
    assert.equal(steps.isBlank('\ufeff\n'), false);
    assert.equal(steps.isBlank(' \r\n\u0085'), true);
    assert.equal(req({ text: '', how: 'unknown', expectEmpty: true }).options.expect_empty, true);
    assert.match(req({ text: 'a\u0000b', how: 'unknown' }).error, /NUL/);
    assert.match(steps.addSampleRequest('', base, []).error, /Open a parser/);
});

test('New parser request: identity and template required; the first sample optional', () => {
    const form = { platform: 'Other-OS', version: '9.1', command: 'show clock', template: '<group>\n{{ x }}\n</group>\n', sample: { name: '', text: '', how: '' } };
    assert.deepEqual(steps.newParserRequest(form).options, { platform: 'Other-OS', software_version: '9.1', command: 'show clock', template: form.template });
    for (const [k, msg] of [['platform', /platform/], ['version', /software version/], ['command', /command/], ['template', /template/]]) {
        assert.match(steps.newParserRequest(Object.assign({}, form, { [k]: '' })).error, msg);
    }
    assert.match(steps.newParserRequest(Object.assign({}, form, { template: ' \n' })).error, /template/);
    // Nothing is trimmed: the engine decides on white space, as for gottp
    // parser new's flags.
    assert.deepEqual(steps.newParserRequest(Object.assign({}, form, { platform: ' Other-OS ', command: ' ' })).options, { platform: ' Other-OS ', software_version: '9.1', command: ' ', template: form.template });
    const withSample = steps.newParserRequest(Object.assign({}, form, { sample: { name: 'lab-1', text: SAMPLE, version: '9.1', how: 'asserted' } }));
    assert.deepEqual(withSample.options.sample, { name: 'lab-1', text: SAMPLE, expect_empty: false, software_version: '9.1', version_source: 'asserted' });
    assert.match(steps.newParserRequest(Object.assign({}, form, { sample: { name: 'Lab', text: SAMPLE, how: 'unknown' } })).error, /^First sample: /);
    assert.match(steps.newParserRequest(Object.assign({}, form, { sample: { name: '', text: SAMPLE, how: 'unknown' } })).error, /^First sample: A sample needs a name/);
});

test('outsideWrites: only inside the parser folder, never approved output or guard.yaml', () => {
    const ok = [`${P}/manifest.yaml`, `${P}/samples/lab-3.txt`, `${P}/evidence/lab-3-version.txt`];
    assert.deepEqual(steps.outsideWrites(ok, P), []);
    const bad = [`${P}/expected/lab-3.json`, `${P}/guard.yaml`, 'guard.yaml', 'other-os/platform.yaml', `${P}/../x`, `${P}x/manifest.yaml`, `${P}//a`];
    assert.deepEqual(steps.outsideWrites(bad, P), bad);
    assert.deepEqual(steps.outsideWrites(['other-os/platform.yaml'], P, ['other-os/platform.yaml']), []);
});

// ---- The steps over the real engine ----------------------------------------

test('Add sample: writes the sample, evidence and manifest in the parser folder as one change set, unapproved, with the guard\'s findings', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const dir = new FakeDirectoryHandle('lib');
    for (const [p, s] of Object.entries(LIBRARY)) {
        await dir.put(p, s);
    }
    dir.writes.length = 0;
    const ctx = await context(new ls.FolderStore(dir), bridge);
    const req = steps.addSampleRequest(P, { name: 'lab-3', text: SAMPLE, version: '9.0', how: 'evidence', evidence: 'Other-OS version 9.0\n' }, ['dist-1']);
    const r = await steps.addSample(ctx, req.options);
    assert.equal(r.status, 'added', JSON.stringify(r));
    assert.deepEqual(dir.writes.sort(), [`${PC}/command.yaml`, `${PC}/evidence/9-0/lab-3-version.txt`, `${PC}/samples/9-0/lab-3.txt`]);
    // Byte for byte, CRLF kept.
    assert.equal(await dir.get(`${PC}/samples/9-0/lab-3.txt`), SAMPLE);
    const manifest = await dir.get(`${PC}/command.yaml`);
    assert.match(manifest, /lab-3:\n\s+software_version: "9\.0"\n\s+version_source: evidence\n\s+version_evidence: evidence\/lab-3-version\.txt/);
    assert.match(await dir.get(`${PC}/templates.yaml`), /generator: human/);
    assert.equal(r.record.reason, `add sample lab-3 to ${P}`);
    // The guard ran over the new files and found the MACs, masked.
    assert.ok(r.result.guard.findings.length >= 2);
    for (const f of r.result.guard.findings) {
        assert.ok(f.file.startsWith(`${PC}/`));
        assert.equal(f.preview.includes(MAC), false);
    }
    // Unapproved: no approved output, the sample shows as unapproved.
    await assert.rejects(dir.get(`${PC}/expected/9-0/lab-3.json`), /no file/);
    await refreshed(ctx);
    const test1 = await bridge.engineTest(Object.fromEntries(ctx.files), { paths: [P] });
    const s = test1.result.parsers[0].samples.find(x => x.sample === 'lab-3');
    assert.equal(s.status, 'unapproved');

    // The engine's refusals come through as they are, writing nothing.
    dir.writes.length = 0;
    const again = await steps.addSample(ctx, req.options);
    assert.equal(again.status, 'error');
    assert.match(again.error, /already has a sample lab-3/);
    const flagged = await steps.addSample(ctx, Object.assign({}, req.options, { name: '10.20.30.40' }));
    assert.equal(flagged.status, 'error');
    assert.match(flagged.error, /looks like/);
    assert.deepEqual(dir.writes, []);
});

test('Add sample: refused when the parser changed on disk since it was read', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const dir = new FakeDirectoryHandle('lib');
    for (const [p, s] of Object.entries(LIBRARY)) {
        await dir.put(p, s);
    }
    const ctx = await context(new ls.FolderStore(dir), bridge);
    await dir.put(`${PC}/templates/1.ttp`, '<group name="other">\n{{ x }}\n</group>\n');
    dir.writes.length = 0;
    const req = steps.addSampleRequest(P, { name: 'lab-3', text: SAMPLE, how: 'unknown' }, []);
    await assert.rejects(steps.addSample(ctx, req.options), err => err instanceof ls.ConflictError);
    assert.deepEqual(dir.writes, []);
});

test('Add sample: a model-made parser no person approved stays unapproved', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const wc = await workingCopy(new FakeIndexedDB());
    const ctx = await context(wc, bridge);
    const gen = await steps.saveGenerated(ctx, {
        platform: 'Other-OS', software_version: '9.0', command: 'show ip arp',
        template: '<group name="arp*">\n{{ ip }} {{ mac }} {{ interface }}\n</group>\n',
        provenance: { model_id: 'example-model' },
        samples: [{ name: 'lab-1', text: '192.0.2.7 02:00:5e:10:00:07 Gi0/7\n' }],
        created: AT,
    });
    assert.equal(gen.status, 'saved', JSON.stringify(gen));
    const dirPath = gen.result.path;
    await refreshed(ctx);
    const tmplFile = 'other-os/commands/show-ip-arp/templates.yaml';
    const before = dec(ctx.files.get(tmplFile));
    const r = await steps.addSample(ctx, steps.addSampleRequest(dirPath, { name: 'lab-2', text: SAMPLE, version: '9.0', how: 'asserted' }, ['lab-1']).options);
    assert.equal(r.status, 'added', JSON.stringify(r));
    await refreshed(ctx);
    const after = dec(ctx.files.get(tmplFile));
    assert.equal(after, before);
    assert.match(after, /generator: model/);
    assert.doesNotMatch(after, /accepted|gottp_version/);
    const res = await bridge.engineTest(Object.fromEntries(ctx.files), { paths: [dirPath] });
    const p = res.result.parsers[0];
    assert.equal(p.unapproved, true);
    assert.equal(p.passed, false);
});

test('Add sample: an engine answer writing outside the parser folder, or any other file in it, is refused, writing nothing', async () => {
    const wc = await workingCopy(new FakeIndexedDB(), libraryMap({ [`${P}/samples/lab-3.txt`]: 'old\n', [`${P}/evidence/lab-3-version.txt`]: 'old\n' }));
    const ctx = await context(wc, null);
    // Outside the folder; approved output or guard.yaml; another file in
    // the folder (an existing one, or a new one); another sample's name.
    for (const bad of [`${P}/expected/lab-3.json`, `${P}/guard.yaml`, 'other-os/9-0/show-version/manifest.yaml', 'library.yaml',
        `${P}/template.ttp`, `${P}/samples/dist-1.txt`, `${P}/notes.txt`, `${P}/samples/lab-4.txt`]) {
        ctx.engine = {
            engineAddSample: async () => ({ result: { parser: P, sample: 'lab-3', guard: { findings: [] } }, error: '', problems: [], files: { [`${P}/samples/lab-3.txt`]: enc('x\n'), [bad]: enc('{}') } }),
        };
        const r = await steps.addSample(ctx, { parser: P, name: 'lab-3' });
        assert.equal(r.status, 'error', bad);
        assert.match(r.error, /refusing to write/);
    }
    // The sample's own paths, when they exist already (only the manifest
    // may be replaced).
    for (const existing of [`${P}/samples/lab-3.txt`, `${P}/evidence/lab-3-version.txt`]) {
        ctx.engine = {
            engineAddSample: async () => ({ result: { parser: P, sample: 'lab-3', guard: { findings: [] } }, error: '', problems: [], files: { [`${P}/manifest.yaml`]: enc('m'), [existing]: enc('x\n') } }),
        };
        const r = await steps.addSample(ctx, { parser: P, name: 'lab-3' });
        assert.equal(r.status, 'error', existing);
        assert.match(r.error, new RegExp(`refusing to write ${existing}`));
    }
    // A sample other than the one asked for.
    ctx.engine = {
        engineAddSample: async () => ({ result: { parser: P, sample: 'lab-4', guard: { findings: [] } }, error: '', problems: [], files: { [`${P}/manifest.yaml`]: enc('m'), [`${P}/samples/lab-4.txt`]: enc('x\n') } }),
    };
    assert.equal((await steps.addSample(ctx, { parser: P, name: 'lab-3' })).status, 'error');
    assert.deepEqual(await wc.history(), []);
});

test('Add sample and New parser: a file named like an address or a dotted host name is refused, though its cleaned name isn\'t', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const dir = new FakeDirectoryHandle('lib');
    for (const [p, s] of Object.entries(LIBRARY)) {
        await dir.put(p, s);
    }
    dir.writes.length = 0;
    const ctx = await context(new ls.FolderStore(dir), bridge);
    for (const [file, kind] of [['10.20.30.40.txt', 'ipv4'], ['core-rtr1.corp-lab.zz.txt', 'hostname']]) {
        // The form suggests the cleaned name and sends the file's own.
        const { el, nodes } = fakeEl();
        const view = dialogs.addSampleView(el, { parser: P, loadText: async (f) => ({ text: f.text }), suggestName: steps.suggestSampleName });
        const input = byId(nodes, 'lib-add-sample-file');
        input.files = [{ name: file, text: SAMPLE }];
        await input.listeners.change();
        const form = view.read();
        assert.equal(form.name, steps.suggestSampleName(file));
        assert.equal(form.sourceName, file);
        const req = steps.addSampleRequest(P, Object.assign(form, { how: 'unknown' }), ['dist-1']);
        assert.equal(req.error, undefined);
        const r = await steps.addSample(ctx, req.options);
        assert.equal(r.status, 'error', file);
        assert.match(r.error, new RegExp(`^the sample file's name looks like an? ${kind} .*names must not identify a device or a network; type another name$`));
        assert.equal(r.error.includes(file.replace(/\.txt$/, '')), false, 'shows the name unmasked');
        // Typing over the loaded text keeps the file's name, so the check
        // still runs; a name the person typed instead is theirs.
        const text = byId(nodes, 'lib-add-sample-text');
        text.value = 'typed 192.0.2.1\n';
        text.listeners.input();
        assert.equal(view.read().sourceName, file);
        // New parser's first sample: the same.
        const np = steps.newParserRequest({
            platform: 'Other-OS', version: '9.1', command: 'show ip arp',
            template: '<group name="arp*">\n{{ ip }} {{ mac }} {{ interface }}\n</group>\n',
            sample: Object.assign({}, form, { how: 'unknown' }),
        });
        assert.equal(np.options.sample.source_name, file);
        const r2 = await steps.newParser(ctx, np.options);
        assert.equal(r2.status, 'error', file);
        assert.match(r2.error, /^the sample file's name looks like/);
    }
    const typed = await steps.addSample(ctx, steps.addSampleRequest(P, { name: 'lab-5', text: SAMPLE, how: 'unknown', sourceName: '10.20.30.40.txt' }, ['dist-1']).options);
    assert.equal(typed.status, 'added', JSON.stringify(typed));
    // Its software version is unknown: unknown's parser of the command.
    assert.deepEqual(dir.writes.sort(), [`${PC}/command.yaml`, `${PC}/samples/unknown/lab-5.txt`, 'other-os/versions/unknown.yaml']);
});

test('New parser: writes only new files (and platform.yaml for a new platform), generator human, with an optional first sample', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const dir = new FakeDirectoryHandle('lib');
    for (const [p, s] of Object.entries(LIBRARY)) {
        await dir.put(p, s);
    }
    dir.writes.length = 0;
    const ctx = await context(new ls.FolderStore(dir), bridge);
    const tmpl = '<group name="clock">\n{{ time }}\n</group>\n';
    const r = await steps.newParser(ctx, steps.newParserRequest({ platform: 'Other-OS', version: '9.1', command: 'show clock', template: tmpl }).options, { now: () => new Date(AT) });
    assert.equal(r.status, 'created', JSON.stringify(r));
    assert.equal(r.result.parser, 'other-os/9-1/show-clock');
    assert.deepEqual(dir.writes.sort(), ['other-os/commands/show-clock/command.yaml', 'other-os/commands/show-clock/templates.yaml', 'other-os/commands/show-clock/templates/1.ttp', 'other-os/versions/9-1.yaml']);
    const m = await dir.get('other-os/commands/show-clock/templates.yaml');
    assert.match(m, /generator: human/);
    assert.match(m, /created: "?2026-12-03T10:00:00Z"?/);
    assert.equal(await dir.get('other-os/commands/show-clock/templates/1.ttp'), tmpl);

    // A new platform gets its platform.yaml; a first sample is written in
    // the same change set, unapproved.
    dir.writes.length = 0;
    await refreshed(ctx);
    const req = steps.newParserRequest({
        platform: 'Third OS', version: '2.0', command: 'show ip arp',
        template: '<group name="arp*">\n{{ ip }} {{ mac }} {{ interface }}\n</group>\n',
        sample: { name: 'lab-1', text: SAMPLE, version: '2.0', how: 'asserted' },
    });
    const r2 = await steps.newParser(ctx, req.options);
    assert.equal(r2.status, 'created', JSON.stringify(r2));
    assert.equal(r2.result.new_platform, true);
    assert.equal(r2.result.sample, 'lab-1');
    assert.deepEqual(dir.writes.sort(), ['third-os/commands/show-ip-arp/command.yaml', 'third-os/commands/show-ip-arp/samples/2-0/lab-1.txt', 'third-os/commands/show-ip-arp/templates.yaml', 'third-os/commands/show-ip-arp/templates/1.ttp', 'third-os/platform.yaml', 'third-os/versions/2-0.yaml']);
    assert.ok(r2.result.guard.findings.length > 0);
    assert.equal(await dir.get('third-os/commands/show-ip-arp/samples/2-0/lab-1.txt'), SAMPLE);

    // The engine's refusals come through as they are.
    dir.writes.length = 0;
    await refreshed(ctx);
    const exists = await steps.newParser(ctx, steps.newParserRequest({ platform: 'Other-OS', version: '9.0', command: 'Show  ARP', template: tmpl }).options);
    assert.equal(exists.status, 'error');
    assert.match(exists.error, /exists already/);
    const spelled = await steps.newParser(ctx, steps.newParserRequest({ platform: 'other os', version: '9.2', command: 'show clock', template: tmpl }).options);
    assert.match(spelled.error, /doesn't match/);
    const badTemplate = await steps.newParser(ctx, steps.newParserRequest({ platform: 'Other-OS', version: '9.2', command: 'show clock', template: '<vars include="vars.yaml"/>\n<group>\n{{ a }}\n</group>\n' }).options);
    assert.match(badTemplate.error, /compile/);
    assert.deepEqual(dir.writes, []);
});

test('Add sample and New parser: the manifest is written last, and a write failing at any point leaves the library as it was (#536)', async (t) => {
    const { bridge, skip } = await engine();
    if (skip) {
        t.skip(skip);
        return;
    }
    const fresh = async () => {
        const dir = new FakeDirectoryHandle('lib');
        for (const [p, s] of Object.entries(LIBRARY)) {
            await dir.put(p, s);
        }
        dir.writes.length = 0;
        return dir;
    };
    const runs = {
        'Add sample': ctx => steps.addSample(ctx, steps.addSampleRequest(P, { name: 'lab-3', text: SAMPLE, version: '9.0', how: 'evidence', evidence: 'Other-OS version 9.0\n' }, ['dist-1']).options),
        'New parser': ctx => steps.newParser(ctx, steps.newParserRequest({
            platform: 'Third OS', version: '2.0', command: 'show ip arp',
            template: '<group name="arp*">\n{{ ip }} {{ mac }} {{ interface }}\n</group>\n',
            sample: { name: 'lab-1', text: SAMPLE, version: '2.0', how: 'asserted' },
        }).options, { now: () => new Date(AT) }),
    };
    for (const [name, run] of Object.entries(runs)) {
        const ok = await fresh();
        const r = await run(await context(new ls.FolderStore(ok), bridge));
        assert.ok(['added', 'created'].includes(r.status), `${name}: ${JSON.stringify(r)}`);
        const order = ok.writes.slice();
        assert.ok(order.length >= 3, `${name}: ${order}`);
        assert.match(order[order.length - 1], /\/(manifest|command|templates)\.yaml$|\/versions\/[^/]+\.yaml$/, `${name}: a file naming the others (the manifest, command.yaml, templates.yaml, a version list) is written last: ${order}`);
        for (const failing of order) {
            const dir = await fresh();
            const before = dir.snapshot();
            dir.failures.close.add(failing);
            await assert.rejects(run(await context(new ls.FolderStore(dir), bridge)), err => err instanceof ls.WriteFailedError, `${name}, ${failing}`);
            assert.deepEqual(dir.snapshot(), before, `${name}, ${failing}: the library is as it was`);
            const files = dir.snapshot().files;
            const loaded = await bridge.engineTest(files, {});
            assert.ok(!loaded.error && loaded.result.parsers.length > 0, `${name}, ${failing}: the library loads: ${loaded.error}`);
        }
    }
});

test('New parser: an engine answer replacing a file or writing elsewhere is refused, writing nothing', async () => {
    const wc = await workingCopy(new FakeIndexedDB());
    const ctx = await context(wc, null);
    const NP = 'other-os/9-1/show-clock';
    for (const [bad, newPlatform] of [[`${P}/manifest.yaml`, false], ['other-os/platform.yaml', false], [`${NP}/expected/x.json`, false], ['library.yaml', true]]) {
        ctx.engine = {
            engineNewParser: async () => ({ result: { parser: NP, new_platform: newPlatform, guard: { findings: [] } }, error: '', problems: [], files: { [`${NP}/template.ttp`]: enc('t'), [bad]: enc('x') } }),
        };
        const r = await steps.newParser(ctx, { platform: 'Other-OS' });
        assert.equal(r.status, 'error', bad);
        assert.match(r.error, /refusing to write/);
    }
    assert.deepEqual(await wc.history(), []);
});

// ---- The forms --------------------------------------------------------------

/** A fake element factory (as in library-dialogs.test.js): no innerHTML. */
function fakeEl() {
    const nodes = [];
    const el = (tag, attrs = {}, ...children) => {
        const n = {
            tag, attrs: {}, children: [], listeners: {}, textContent: '', hidden: false, value: '', checked: false,
            append(...cs) {
                for (const c of cs) {
                    if (c !== null && c !== undefined) {
                        this.children.push(c);
                    }
                }
            },
            addEventListener(ev, fn) {
                this.listeners[ev] = fn;
            },
        };
        for (const [k, v] of Object.entries(attrs)) {
            if (k === 'text') {
                n.textContent = v;
                if (tag === 'textarea') {
                    n.value = v;
                }
            } else if (k === 'value' || k === 'checked' || k === 'hidden') {
                n[k] = v;
                n.attrs[k] = v;
            } else if (k.startsWith('on')) {
                n.listeners[k.slice(2)] = v;
            } else {
                n.attrs[k] = v;
            }
        }
        n.append(...children);
        if (tag === 'select' && n.children.length > 0) {
            n.value = n.children[0].value;
        }
        nodes.push(n);
        return n;
    };
    return { el, nodes };
}

const byId = (nodes, id) => nodes.find(n => n.attrs.id === id);

test('Add sample form: a loaded file is kept byte for byte, its name suggested; typing replaces it', async () => {
    const { el, nodes } = fakeEl();
    const view = dialogs.addSampleView(el, {
        parser: P, version: '9.0',
        loadText: async (f) => ({ text: f.text }),
        suggestName: steps.suggestSampleName,
    });
    const name = byId(nodes, 'lib-add-sample-name');
    const text = byId(nodes, 'lib-add-sample-text');
    const file = byId(nodes, 'lib-add-sample-file');
    const how = byId(nodes, 'lib-add-sample-how');
    // A known version starts with no choice of how it is known.
    assert.equal(byId(nodes, 'lib-add-sample-version').value, '9.0');
    assert.equal(how.value, '');
    file.files = [{ name: 'Lab 3.txt', text: SAMPLE }];
    await file.listeners.change();
    let form = view.read();
    assert.equal(form.text, SAMPLE);
    assert.equal(form.name, 'lab-3');
    assert.equal(form.fileName, 'Lab 3.txt');
    // A name the person typed is kept when another file is loaded.
    name.value = 'mine';
    file.files = [{ name: 'other.txt', text: 'x\n' }];
    await file.listeners.change();
    assert.equal(view.read().name, 'mine');
    // Typing replaces the loaded text with the text area's.
    text.value = 'typed\n';
    text.listeners.input();
    form = view.read();
    assert.equal(form.text, 'typed\n');
    assert.equal(form.fileName, '');
    // Unknown hides the version and sends none; evidence shows its file.
    how.value = 'unknown';
    how.listeners.change();
    assert.equal(view.read().version, '');
    how.value = 'evidence';
    how.listeners.change();
    const ev = byId(nodes, 'lib-add-sample-evidence');
    ev.files = [{ name: 'version.txt', text: 'Other-OS 9.0\n' }];
    await ev.listeners.change();
    form = view.read();
    assert.equal(form.evidence, 'Other-OS 9.0\n');
    assert.equal(form.version, '9.0');
    assert.equal(steps.addSampleRequest(P, form, []).options.version_source, 'evidence');
});

test('Add sample form: a file that isn\'t text is refused, and hostile strings stay text', async () => {
    const { el, nodes } = fakeEl();
    const notes = [];
    const EVIL = '<img src=x onerror="alert(1)">';
    const view = dialogs.addSampleView(el, { parser: EVIL, loadText: async () => ({ error: 'the sample file x is not valid UTF-8' }), notify: m => notes.push(m) });
    const file = byId(nodes, 'lib-add-sample-file');
    file.files = [{ name: 'x' }];
    file.value = 'x';
    await file.listeners.change();
    assert.deepEqual(notes, ['the sample file x is not valid UTF-8']);
    assert.equal(file.value, '');
    assert.equal(view.read().text, '');
    for (const n of nodes) {
        assert.equal(Object.prototype.hasOwnProperty.call(n, 'innerHTML'), false);
        for (const k of Object.keys(n.attrs)) {
            assert.equal(/^on/i.test(k), false);
        }
    }
    assert.ok(nodes.some(n => n.textContent.includes(EVIL)));
});

test('New parser form: reads the identity, template and first sample; the sample\'s version starts as the parser\'s', () => {
    const { el, nodes } = fakeEl();
    const view = dialogs.newParserView(el, { platforms: ['Other-OS', 'Example OS'] });
    assert.deepEqual(nodes.filter(n => n.tag === 'option' && n.attrs.value && !['asserted', 'evidence', 'unknown', 'input'].includes(n.attrs.value)).map(n => n.attrs.value), ['Other-OS', 'Example OS']);
    byId(nodes, 'lib-new-parser-platform').value = 'Other-OS';
    const version = byId(nodes, 'lib-new-parser-version');
    // The first sample starts with no version, so "how known" is unknown.
    const how = byId(nodes, 'lib-new-parser-sample-how');
    assert.equal(how.value, 'unknown');
    version.value = '9.1';
    version.listeners.change();
    byId(nodes, 'lib-new-parser-command').value = 'show clock';
    byId(nodes, 'lib-new-parser-template').value = '<group>\n{{ x }}\n</group>\n';
    const form = view.read();
    assert.equal(form.platform, 'Other-OS');
    assert.equal(form.sample.name, '');
    assert.equal(byId(nodes, 'lib-new-parser-sample-version').value, '9.1');
    // The filled-in version shows, and "how known" is the person's choice
    // again, so the version isn't dropped.
    assert.equal(how.value, '');
    assert.equal(nodes.find(n => n.children.includes(byId(nodes, 'lib-new-parser-sample-version'))).hidden, false);
    assert.equal(form.sample.version, '9.1');
    assert.match(steps.newParserRequest(Object.assign({}, form, { sample: Object.assign({}, form.sample, { name: 'lab-1', text: SAMPLE }) })).error, /First sample: Say how software version 9\.1 is known/);
    assert.deepEqual(steps.newParserRequest(form).options, { platform: 'Other-OS', software_version: '9.1', command: 'show clock', template: '<group>\n{{ x }}\n</group>\n' });
});

test('New parser form from a scratch input of several samples (#585 review B1): the name is filled in, and "same device and software version" starts unticked', () => {
    const { el, nodes } = fakeEl();
    const start = { kind: 'single', template: 'T', text: 'a\n', name: 'r1', more: [{ from: 'r2', name: 'r2', text: 'b\n' }] };
    const view = dialogs.newParserView(el, { platforms: [], start, template: 'T' });
    assert.equal(byId(nodes, 'lib-new-parser-sample-name').value, 'r1');
    const box = byId(nodes, 'lib-new-parser-same-version');
    assert.ok(box, 'the box is there');
    assert.equal(!!box.checked, false, 'unticked by default');
    assert.equal(view.read().sameVersion, false);
    box.checked = true;
    assert.equal(view.read().sameVersion, true);
    // With no other samples there is no box.
    const one = fakeEl();
    dialogs.newParserView(one.el, { platforms: [], start: { kind: 'single', template: 'T', text: 'a\n' } });
    assert.equal(one.nodes.some(n => n.attrs && n.attrs.id === 'lib-new-parser-same-version'), false);
});

test('New parser form: a loaded template is kept byte for byte; typing replaces it', async () => {
    const { el, nodes } = fakeEl();
    const view = dialogs.newParserView(el, { loadText: async (f) => ({ text: f.text }) });
    const TMPL = '<group name="x">\r\n{{ x }}\r\n</group>\r\n';
    const file = byId(nodes, 'lib-new-parser-template-file');
    const template = byId(nodes, 'lib-new-parser-template');
    file.files = [{ name: 'x.ttp', text: TMPL }];
    await file.listeners.change();
    // A real text area would give the CRLF back as LF.
    template.value = TMPL.replace(/\r\n/g, '\n');
    assert.equal(view.read().template, TMPL);
    template.value = 'typed\n';
    template.listeners.input();
    assert.equal(view.read().template, 'typed\n');
});
