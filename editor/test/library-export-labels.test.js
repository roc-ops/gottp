// Tests for the schema bundle export dialog's revision labels (#674, ADR
// 0006): LibraryMode.exportBundleDialog lists each revision label exactly
// as the engine reports it, the person ticks each incompatible revision to
// confirm it and may raise a class (the engine refuses a lowering, shown
// as it words it), a change of choices checks again, and the dry run runs
// once more before writing so a stale dialog never confirms a revision the
// person didn't see. Only the dialog's own flow sets the engine's options
// (LibrarySteps.answerLabels): a hand-made one, as WebMCP or a page script
// would pass, is refused. The real library-mode.js runs in a vm context on
// a minimal fake DOM, over the real LibrarySteps and a scripted engine.
// Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const steps = require('../js/library-steps.js');

class FakeNode {
    constructor(tag) {
        this.tagName = String(tag).toUpperCase();
        this.children = [];
        this.attrs = {};
        this.listeners = {};
        this.dataset = {};
        this.className = '';
        this.textContent = '';
    }
    setAttribute(k, v) {
        this.attrs[k] = v;
    }
    addEventListener(type, fn) {
        this.listeners[type] = fn;
    }
    append(...kids) {
        this.children.push(...kids);
    }
    replaceChildren(...kids) {
        this.children = kids;
    }
    all() {
        return [this, ...this.children.filter(c => c instanceof FakeNode).flatMap(c => c.all())];
    }
    text() {
        return [this.textContent, ...this.children.map(c => (c instanceof FakeNode ? c.text() : String(c)))].join(' ');
    }
}

const ARP = 'example-os-show-arp';
const VER = 'example-os-show-version';

/**
 * fakeEngine answers engineExportBundle as the bridge does, for two
 * revisions: show-arp's revision 2, an incompatible change, and
 * show-version's revision 3, a patch. New revisions are dated by
 * engine.day (the export day). It applies confirmations and raises as
 * library.ExportBundle does: a raise never lowers, and a raise to
 * incompatible confirms the revision, one classified incompatible
 * already too (#677).
 */
function fakeEngine() {
    const engine = { day: '2026-12-06', calls: [], version: '0.4.0' };
    engine.engineExportBundle = async (files, o) => {
        engine.calls.push(JSON.parse(JSON.stringify(o)));
        const confirm = new Set(o.confirm_incompatible || []);
        const raise = o.raise || {};
        const problems = [];
        const labels = [];
        const arp = `${ARP}@${engine.day}`;
        if (raise[arp] === 'compatible') {
            problems.push({ path: 'example-os/commands/show-arp/schema.yaml', message: `${arp}: the classifier finds a incompatible change, and a person may raise a class but never lower one (asked for compatible)` });
        } else {
            labels.push({ platform: 'example-os', module: ARP, date: engine.day, revisions: [2], label: '2.0.0', class: 'incompatible', based_on: '1.0.0', incompatible: true,
                // Already incompatible: a raise to incompatible raises
                // nothing, but confirms it (#677).
                raised: false, confirmed: confirm.has(arp) || raise[arp] === 'incompatible',
                changes: [{ against: '1.0.0', class: 'incompatible', path: '/show-arp/entry/flags', message: 'a new mandatory leaf' }] });
        }
        const ver = `${VER}@${engine.day}`;
        const v = { platform: 'example-os', module: VER, date: engine.day, revisions: [3], label: '1.0.1', class: 'patch', step_from: '1.0.0', based_on: '1.0.0', incompatible: false,
            changes: [{ against: '1.0.0', class: 'patch', path: 'module', message: 'only a description changed' }] };
        if (raise[ver] === 'compatible') {
            Object.assign(v, { label: '1.1.0', class: 'compatible', raised: true });
        } else if (raise[ver] === 'incompatible') {
            Object.assign(v, { label: '2.0.0', class: 'incompatible', raised: true, incompatible: true, confirmed: true });
            delete v.step_from;
        }
        labels.push(v);
        const unconfirmed = labels.filter(l => l.incompatible && !l.confirmed);
        const passed = problems.length === 0 && unconfirmed.length === 0;
        const bundle = {
            kind: 'bundle', passed, gottp_version: engine.version, problems, warnings: [], proof: [], publications: [], labels,
            platforms: passed ? [{ platform: 'Example-OS', dir: 'example-os', modules: labels.map(l => ({ name: l.module, revisions: [{ date: l.date, label: l.label, incompatible: l.incompatible, software_versions: ['1.0'] }] })), skipped: [] }] : [],
        };
        const result = { kind: 'bundle-export', bundle, recorded: [] };
        if (!passed) {
            let error = 'the bundle can\'t be built or proved, so nothing was exported or recorded';
            if (unconfirmed.length && problems.length === 0) {
                error += `; revisions that are an incompatible change no one has confirmed: ${unconfirmed.map(l => `${l.module}@${l.date}`).join(', ')}`;
            }
            return { error, result };
        }
        if (o.dry_run) {
            return { error: '', result };
        }
        result.file_name = 'bundle-example-os.zip';
        return { error: '', result, files: {}, data: new Uint8Array([80, 75]) };
    };
    return engine;
}

function setup(engine = fakeEngine(), env = {}) {
    const ctx = {
        console,
        TextEncoder,
        TextDecoder,
        document: {
            createElement: tag => new FakeNode(tag),
            createTextNode: text => text,
            getElementById: () => null,
        },
        LibraryStore: require('../js/library-store.js'),
        LibraryDialogs: require('../js/library-dialogs.js'),
        LibraryTree: require('../js/library-tree.js'),
        LibrarySteps: steps,
    };
    ctx.window = ctx;
    vm.createContext(ctx);
    vm.runInContext(fs.readFileSync(path.join(__dirname, '..', 'js', 'library-mode.js'), 'utf8'), ctx, { filename: 'library-mode.js' });
    const lib = Object.create(ctx.LibraryMode.prototype);
    const dialogs = [];
    const failures = [];
    const notes = [];
    const downloads = [];
    // answers[i](dialog) gives the i-th dialog's button value, after
    // working its controls.
    const answers = [];
    Object.assign(lib, {
        app: { showModal() {}, closeModal() {}, showNotification() {} },
        store: {},
        loaded: { platforms: [{ path: 'example-os', platform: 'Example-OS' }] },
        busy: false,
        current: null,
        isOpen: () => true,
        confirmUnsavedExport: () => true,
        stepContext: async () => ({ engine, files: env.files || new Map(), session: env.session || { save: async () => { throw new Error('nothing is recorded in these tests'); } } }),
        notify: (msg, kind) => notes.push({ msg, kind }),
        download: (data, name) => downloads.push(name),
        refreshAfterSave: async () => {},
        stepFailed: async (what, err) => {
            if (!env.catchFailures) throw err;
            failures.push(err);
        },
        stepDialog: async (title, body, buttons) => {
            const d = { title, body, buttons, busy: lib.busy, text: body.text() };
            dialogs.push(d);
            if (title === 'Export schema bundle') {
                // The platform ticked (the fake DOM keeps checked as an
                // attribute only), record off: Check….
                body.all().find(n => n.tagName === 'INPUT' && n.attrs.checked === '').checked = true;
                return true;
            }
            const next = answers.shift();
            return next ? next(d) : false;
        },
    });
    if (env.clock) {
        lib.exportTime = () => new Date(env.clock.now);
    }
    return { lib, engine, dialogs, notes, downloads, answers, failures };
}

/** controls are a dialog's confirmation boxes and raise choices, by revision. */
function controls(d) {
    const nodes = d.body.all();
    const out = { boxes: {}, raises: {} };
    for (const n of nodes) {
        if (n.tagName === 'LI') {
            const code = n.children.find(c => c instanceof FakeNode && c.tagName === 'CODE');
            if (!code) {
                continue;
            }
            for (const m of n.all()) {
                if (m.tagName === 'INPUT' && m.attrs.type === 'checkbox') {
                    out.boxes[code.textContent] = m;
                }
                if (m.tagName === 'SELECT') {
                    out.raises[code.textContent] = m;
                }
            }
        }
    }
    return out;
}

const buttons = d => JSON.parse(JSON.stringify(d.buttons.map(b => [b.text, b.value, !!b.disabled])));
const D = '2026-12-06';
const D2 = '2026-12-07';

test('each incompatible revision is shown as the engine reports it and exported only once the person ticks it', async () => {
    const { lib, engine, dialogs, downloads, answers } = setup();
    answers.push(
        (d) => { controls(d).boxes[`${ARP}@${D}`].checked = true; return 'check'; },
        () => 'export',
        () => false, // the result's Close
    );
    await lib.exportBundleDialog();
    // The first check: the unconfirmed revision, its label, how it was
    // reached and the change that decided it; and the patch beside it.
    const first = dialogs[1];
    assert.equal(first.title, 'Schema bundle: not exported yet');
    assert.match(first.text, /revisions that are an incompatible change no one has confirmed: example-os-show-arp@2026-12-06/);
    assert.match(first.text, /example-os-show-arp@2026-12-06\s+2\.0\.0\s+· the next major, based on 1\.0\.0: an incompatible change \(NOT CONFIRMED\)/);
    assert.match(first.text, /\/show-arp\/entry\/flags\s+incompatible \(against 1\.0\.0\): a new mandatory leaf/);
    assert.match(first.text, /example-os-show-version@2026-12-06\s+1\.0\.1\s+· a patch step on 1\.0\.0, based on 1\.0\.0/);
    assert.match(first.text, /only a description changed/);
    assert.deepEqual(buttons(first), [['Check again', 'check', false], ['Cancel', false, false]]);
    assert.deepEqual(Object.keys(controls(first).boxes), [`${ARP}@${D}`], 'a box for the incompatible revision only');
    assert.deepEqual(Object.keys(controls(first).raises).sort(), [`${ARP}@${D}`, `${VER}@${D}`]);
    // Ticked: checked again with the confirmation, then exported.
    const second = dialogs[2];
    assert.equal(second.title, 'Schema bundle');
    assert.match(second.text, /2\.0\.0\s+· the next major, based on 1\.0\.0: an incompatible change \(confirmed\)/);
    assert.deepEqual(buttons(second)[0], ['Export', 'export', false]);
    assert.deepEqual(engine.calls.map(c => [c.dry_run, c.confirm_incompatible || []]), [
        [true, []], [true, [`${ARP}@${D}`]],
        [true, [`${ARP}@${D}`]], // the check before writing
        [false, [`${ARP}@${D}`]],
    ]);
    assert.equal(engine.calls[3].now, engine.calls[2].now, 'the export runs at the time it was checked');
    assert.deepEqual(downloads, ['bundle-example-os.zip']);
    // The result shows the labels.
    const done = dialogs[3];
    assert.equal(done.title, 'Schema bundle exported');
    assert.match(done.text, /example-os-show-arp@2026-12-06\s+· 2\.0\.0 \(incompatible\)/);
    assert.match(done.text, /Revision labels/);
    assert.match(done.text, /example-os-show-version@2026-12-06\s+1\.0\.1/);
    assert.ok(dialogs.slice(1).every(d => d.busy), 'busy is held while every dialog is open');
    assert.equal(lib.busy, false);
});

test('unticked, nothing is exported; cancelling exports nothing', async () => {
    const { lib, engine, downloads, answers } = setup();
    answers.push(() => 'check', () => false);
    await lib.exportBundleDialog();
    assert.deepEqual(engine.calls.map(c => c.dry_run), [true, true]);
    assert.equal(engine.calls[1].confirm_incompatible, undefined);
    assert.deepEqual(downloads, []);
});

test('a raise goes to the engine; a lowering is refused as the engine words it, and can be withdrawn', async () => {
    const { lib, engine, dialogs, downloads, answers } = setup();
    answers.push(
        // Raise the patch to compatible, and (wrongly) the major to compatible.
        (d) => { const c = controls(d); c.raises[`${VER}@${D}`].value = 'compatible'; c.raises[`${ARP}@${D}`].value = 'compatible'; return 'check'; },
        // The engine refused the lowering: the revision is gone from its
        // labels, and the raise stays to be withdrawn.
        (d) => { controls(d).raises[`${ARP}@${D}`].value = ''; return 'check'; },
        // A raise to incompatible confirms each: the patch, raised, and
        // the major, incompatible already, with no box ticked (#677).
        (d) => { const c = controls(d); c.raises[`${VER}@${D}`].value = 'incompatible'; c.raises[`${ARP}@${D}`].value = 'incompatible'; return 'check'; },
        () => 'export',
        () => false,
    );
    await lib.exportBundleDialog();
    assert.deepEqual(engine.calls[1].raise, { [`${ARP}@${D}`]: 'compatible', [`${VER}@${D}`]: 'compatible' });
    const refused = dialogs[2];
    assert.match(refused.text, /a person may raise a class but never lower one \(asked for compatible\)/);
    assert.match(refused.text, /example-os-show-arp@2026-12-06\s+· you asked to raise it to compatible, and the engine refused/);
    assert.match(refused.text, /example-os-show-version@2026-12-06\s+1\.1\.0\s+· a minor step on 1\.0\.0, based on 1\.0\.0: a compatible change \(raised by a person\)/);
    assert.deepEqual(engine.calls[2].raise, { [`${VER}@${D}`]: 'compatible' });
    const both = { [`${ARP}@${D}`]: 'incompatible', [`${VER}@${D}`]: 'incompatible' };
    assert.deepEqual(engine.calls[3].raise, both);
    assert.equal(engine.calls[3].confirm_incompatible, undefined);
    const raisedView = dialogs[4];
    assert.match(raisedView.text, /example-os-show-version@2026-12-06\s+2\.0\.0\s+· the next major, based on 1\.0\.0: an incompatible change \(raised by a person, confirmed\)/);
    assert.match(raisedView.text, /example-os-show-arp@2026-12-06\s+2\.0\.0\s+· the next major, based on 1\.0\.0: an incompatible change \(confirmed\)/);
    // Confirmed by the raise, not by a box: no unticked box beside
    // "(confirmed)", but a line that says what confirmed it.
    assert.equal(controls(raisedView).boxes[`${ARP}@${D}`], undefined);
    assert.equal(controls(raisedView).boxes[`${VER}@${D}`], undefined);
    assert.match(raisedView.text, /Confirmed by your raise to incompatible/);
    assert.match(raisedView.text, /a raise to incompatible confirms the revision, whether or not the classifier already calls it incompatible; ticking its box confirms it too/);
    assert.deepEqual(engine.calls.slice(4).map(c => [c.dry_run, c.raise, c.confirm_incompatible]), [
        [true, both, undefined],
        [false, both, undefined],
    ]);
    assert.deepEqual(downloads, ['bundle-example-os.zip']);
});

test('a choice changed in the passed dialog checks again before anything is exported', async () => {
    const { lib, engine, dialogs, downloads, answers } = setup();
    answers.push(
        (d) => { controls(d).boxes[`${ARP}@${D}`].checked = true; return 'check'; },
        // Export pressed with a new raise: checked again, not exported.
        (d) => { controls(d).raises[`${VER}@${D}`].value = 'compatible'; return 'export'; },
        () => false,
    );
    await lib.exportBundleDialog();
    assert.deepEqual(engine.calls.map(c => c.dry_run), [true, true, true]);
    assert.match(dialogs[3].text, /Your choices changed since the check/);
    assert.deepEqual(downloads, []);
});

test('a stale dialog never confirms a revision the person did not see: the day changed, so the dialog shows again', async () => {
    const { lib, engine, dialogs, downloads, answers } = setup();
    answers.push(
        (d) => { controls(d).boxes[`${ARP}@${D}`].checked = true; return 'check'; },
        // The person reads past midnight: the export dates the new
        // revisions by the next day.
        () => { engine.day = D2; return 'export'; },
        (d) => {
            // Shown again, checked with the choices that still name the
            // same revision (none): unconfirmed under its new date.
            assert.equal(controls(d).boxes[`${ARP}@${D2}`].checked, false);
            controls(d).boxes[`${ARP}@${D2}`].checked = true;
            return 'check';
        },
        () => 'export',
        () => false,
    );
    await lib.exportBundleDialog();
    const again = dialogs[3];
    assert.match(again.text, /The revisions changed since you reviewed them/);
    assert.match(again.text, /example-os-show-arp@2026-12-07\s+2\.0\.0\s+· the next major, based on 1\.0\.0: an incompatible change \(NOT CONFIRMED\)/);
    assert.deepEqual(engine.calls.map(c => [c.dry_run, c.confirm_incompatible || []]), [
        [true, []],
        [true, [`${ARP}@${D}`]],
        [true, [`${ARP}@${D}`]], // before writing: stale, so nothing written
        [true, []], // checked again, the stale confirmation dropped
        [true, [`${ARP}@${D2}`]],
        [true, [`${ARP}@${D2}`]],
        [false, [`${ARP}@${D2}`]],
    ]);
    assert.deepEqual(downloads, ['bundle-example-os.zip']);
    assert.ok(dialogs.slice(1).every(d => d.busy));
});

test('a development build checks but never exports', async () => {
    const { lib, engine, dialogs, answers } = setup();
    engine.version = '(devel)';
    answers.push((d) => { controls(d).boxes[`${ARP}@${D}`].checked = true; return 'check'; }, () => false);
    await lib.exportBundleDialog();
    assert.deepEqual(buttons(dialogs[2])[0], ['Export', 'export', true]);
    assert.match(dialogs[2].text, /development build/);
});

test('only the dialog\'s own answer confirms or raises: a hand-made one, as WebMCP or a page script would pass, is refused', async () => {
    const engine = fakeEngine();
    const ctx = { engine, files: new Map(), session: {} };
    const base = { platforms: ['example-os'], dryRun: true, now: '2026-12-06T12:00:00Z' };
    for (const extra of [
        { confirm_incompatible: [`${ARP}@${D}`] },
        { raise: { [`${ARP}@${D}`]: 'incompatible' } },
        { record: true },
    ]) {
        const r = await steps.exportBundle(ctx, Object.assign({}, base, { extra }));
        assert.equal(r.status, 'error');
        assert.match(r.error, /only from the person's answer in the export dialog/);
    }
    assert.equal(engine.calls.length, 0, 'the engine never saw a hand-made answer');

    const dry = await steps.exportBundle(ctx, base);
    assert.equal(dry.status, 'error');
    const answer = steps.answerLabels(dry.result, { confirm: [`${ARP}@${D}`], raise: {} });
    // A copy of an answer, or a change to one, isn't the person's answer.
    const copy = Object.assign({}, answer);
    assert.equal((await steps.exportBundle(ctx, Object.assign({}, base, { extra: copy }))).status, 'error');
    assert.throws(() => { answer.confirm_incompatible.push(`${VER}@${D}`); });
    assert.throws(() => { answer.raise = {}; });
    // An answer is only to a dry run of this export, and names only what it lists.
    assert.throws(() => steps.answerLabels(JSON.parse(JSON.stringify(dry.result)), { confirm: [`${ARP}@${D}`] }), /only from a dry run/);
    assert.throws(() => steps.answerLabels(dry.result, { confirm: [`${ARP}@2026-12-07`] }), /isn't an incompatible revision this export lists/);
    assert.throws(() => steps.answerLabels(dry.result, { confirm: [`${VER}@${D}`] }), /isn't an incompatible revision/);
    assert.throws(() => steps.answerLabels(dry.result, { raise: { [`${ARP}@2026-12-07`]: 'incompatible' } }), /isn't a revision this export labels/);
    assert.throws(() => steps.answerLabels(dry.result, { raise: { [`${VER}@${D}`]: 'patch' } }), /compatible or incompatible/);
    assert.throws(() => steps.answerLabels(dry.result, {}, { raise: { x: 'compatible' } }), /not an answer/);
    const ok = await steps.exportBundle(ctx, Object.assign({}, base, { extra: answer }));
    assert.equal(ok.status, 'dry-run', ok.error);
    assert.deepEqual(engine.calls[1].confirm_incompatible, [`${ARP}@${D}`]);
});

test('an answer holds only what the dry run listed when it returned: a result changed afterwards confirms nothing more (#676 review S1)', async () => {
    const engine = fakeEngine();
    const ctx = { engine, files: new Map(), session: {} };
    const base = { platforms: ['example-os'], dryRun: true, now: '2026-12-06T12:00:00Z' };
    const dry = await steps.exportBundle(ctx, base);
    // A page script adds a revision, and marks the patch incompatible.
    dry.result.bundle.labels.push({ platform: 'example-os', module: 'm', date: '2027-01-01', incompatible: true, label: '2.0.0', class: 'incompatible', changes: [] });
    dry.result.bundle.labels.find(l => l.module === VER).incompatible = true;
    assert.throws(() => steps.answerLabels(dry.result, { confirm: ['m@2027-01-01'] }), /isn't an incompatible revision this export lists/);
    assert.throws(() => steps.answerLabels(dry.result, { confirm: [`${VER}@${D}`] }), /isn't an incompatible revision this export lists/);
    assert.throws(() => steps.answerLabels(dry.result, { raise: { 'm@2027-01-01': 'incompatible' } }), /isn't a revision this export labels/);
    assert.equal(engine.calls.length, 1, 'the engine never saw the added revision');
    // What it listed still answers.
    assert.deepEqual(steps.answerLabels(dry.result, { confirm: [`${ARP}@${D}`] }).confirm_incompatible, [`${ARP}@${D}`]);
});

test('an answer is for one export: other platforms, another record choice, a second write, or no reviewed labels are refused (#676 review S1, N1)', async () => {
    const engine = fakeEngine();
    const ctx = { engine, files: new Map(), session: { save: async () => ({ id: 1 }) } };
    const now = '2026-12-06T12:00:00Z';
    const base = { platforms: ['example-os'], record: false, now };
    const dry = await steps.exportBundle(ctx, Object.assign({ dryRun: true }, base));
    const answer = steps.answerLabels(dry.result, { confirm: [`${ARP}@${D}`] });
    const calls = engine.calls.length;
    for (const other of [{ platforms: ['example-os', 'other-os'] }, { platforms: ['other-os'] }, { record: true }]) {
        const r = await steps.exportBundle(ctx, Object.assign({}, base, other, { dryRun: true, extra: answer }));
        assert.equal(r.status, 'error');
        assert.match(r.error, /given for an export of other platforms or another record choice/);
    }
    // An answer to another export's result can't carry over as prior.
    const dryRec = await steps.exportBundle(ctx, Object.assign({}, base, { record: true, dryRun: true }));
    assert.throws(() => steps.answerLabels(dryRec.result, { confirm: [] }, answer), /not an answer to a dry run of this export/);
    const checked = await steps.exportBundle(ctx, Object.assign({ dryRun: true, extra: answer }, base));
    assert.equal(checked.status, 'dry-run');
    const reviewed = steps.labelsSignature(checked.result);
    // An export that writes needs the labels the person reviewed.
    const blind = await steps.exportBundle(ctx, Object.assign({ extra: answer }, base));
    assert.equal(blind.status, 'error');
    assert.match(blind.error, /needs the labels the person reviewed/);
    const before = engine.calls.length;
    const first = await steps.exportBundle(ctx, Object.assign({ extra: answer, reviewed }, base));
    assert.equal(first.status, 'exported', first.error);
    const second = await steps.exportBundle(ctx, Object.assign({ extra: answer, reviewed }, base));
    assert.equal(second.status, 'error');
    assert.match(second.error, /used for an export already/);
    assert.equal(engine.calls.length, before + 1, 'the refused exports never reached the engine');
    assert.ok(engine.calls.length > calls);
});

test('an export whose labels differ from those reviewed records and hands over nothing (#676 review N1)', async () => {
    const engine = fakeEngine();
    let saved = 0;
    const ctx = { engine, files: new Map(), session: { save: async () => { saved++; return {}; } } };
    const base = { platforms: ['example-os'], record: true, now: '2026-12-06T12:00:00Z' };
    const dry = await steps.exportBundle(ctx, Object.assign({ dryRun: true }, base));
    const answer = steps.answerLabels(dry.result, { confirm: [`${ARP}@${D}`] });
    const checked = await steps.exportBundle(ctx, Object.assign({ dryRun: true, extra: answer }, base));
    const reviewed = steps.labelsSignature(checked.result);
    // The engine's export labels the patch differently from the check.
    const real = engine.engineExportBundle;
    engine.engineExportBundle = async (files, o) => {
        const r = await real(files, o);
        r.result.bundle.labels.find(l => l.module === VER).changes.push({ against: '1.0.0', class: 'patch', path: 'module', message: 'another change' });
        r.files = { 'example-os/commands/show-arp/schema.yaml': new TextEncoder().encode('revisions: {}\n') };
        return r;
    };
    const r = await steps.exportBundle(ctx, Object.assign({ extra: answer, reviewed }, base));
    assert.equal(r.status, 'error');
    assert.match(r.error, /differ from those the person reviewed/);
    assert.equal(r.data, undefined);
    assert.equal(saved, 0);
});

test('a raise and a confirmation can be offered on any revision: the engine says what is no raise (#676 review N2, N3)', () => {
    const fake = tag => new FakeNode(tag);
    const el = (tag, attrs = {}, ...kids) => {
        const e = fake(tag);
        for (const [k, v] of Object.entries(attrs)) {
            if (k === 'text') e.textContent = v; else if (k === 'class') e.className = v; else if (v !== undefined && v !== null && v !== false) e.setAttribute(k, v === true ? '' : v);
        }
        e.append(...kids.filter(k => k !== null && k !== undefined));
        return e;
    };
    const Dialogs = require('../js/library-dialogs.js');
    const view = Dialogs.revisionLabelsView(el, [
        { platform: 'example-os', module: ARP, date: D, revisions: [1], label: '1.0.0', class: 'first', incompatible: false, changes: [] },
        { platform: 'example-os', module: VER, date: D, revisions: [2], label: '1.2.0', class: 'sideways', based_on: '1.1.0', incompatible: false, changes: [] },
    ], { answer: { confirm: [], raise: {} } });
    const text = view.node.text();
    assert.match(text, /example-os-show-arp@2026-12-06\s+1\.0\.0\s+· the module's first revision/);
    assert.match(text, /example-os-show-version@2026-12-06\s+1\.2\.0\s+· class sideways, based on 1\.1\.0/);
    assert.equal(view.node.all().filter(n => n.tagName === 'SELECT').length, 2, 'a raise choice on the first revision too');
});

test('with record on, a library changed on disk while the dialog is open is a conflict: nothing recorded, nothing handed over', async () => {
    const ls = require('../js/library-store.js');
    const { FakeDirectoryHandle } = require('./fakes.js');
    const enc = x => new TextEncoder().encode(x);
    const dir = new FakeDirectoryHandle('lib');
    await dir.put('library.yaml', enc('id: 00000000-0000-4000-8000-000000000000\nname: lib\n'));
    await dir.put('example-os/commands/show-arp/schema.yaml', enc('revisions: {}\n'));
    const store = new ls.FolderStore(dir, { now: () => '2026-12-06T10:00:00.000Z' });
    const session = new ls.LibrarySession(store);
    await session.open();
    const files = await session.readAll();
    const engine = fakeEngine();
    const real = engine.engineExportBundle;
    engine.engineExportBundle = async (f, o) => {
        const r = await real(f, o);
        if (!o.dry_run && !r.error) r.files = { 'example-os/commands/show-arp/schema.yaml': enc('revisions:\n  2: {date: "2026-12-06"}\n') };
        return r;
    };
    const { lib, dialogs, downloads, answers, failures } = setup(engine, { files, session, catchFailures: true });
    // Record on.
    const formStep = lib.stepDialog;
    lib.stepDialog = async (title, body, buttons) => {
        if (title === 'Export schema bundle') {
            for (const n of body.all().filter(n => n.tagName === 'INPUT')) n.checked = true;
            dialogs.push({ title, body, buttons, busy: lib.busy, text: body.text() });
            return true;
        }
        return formStep(title, body, buttons);
    };
    answers.push(
        (d) => { controls(d).boxes[`${ARP}@${D}`].checked = true; return 'check'; },
        async () => {
            // Someone edits the library while the person reads.
            await dir.put('library.yaml', enc('id: 00000000-0000-4000-8000-000000000000\nname: changed\n'));
            return 'export';
        },
    );
    await lib.exportBundleDialog();
    assert.equal(engine.calls.at(-1).dry_run, false, 'the export ran');
    assert.equal(engine.calls.at(-1).record, true);
    assert.equal(failures.length, 1);
    assert.equal(failures[0].name, 'ConflictError', String(failures[0]));
    assert.deepEqual(downloads, [], 'nothing handed over');
    assert.equal(await dir.get('example-os/commands/show-arp/schema.yaml'), 'revisions: {}\n', 'nothing recorded');
    assert.equal(lib.busy, false);
});

// ---- Over the real engine -----------------------------------------------------

const { engine: realEngine } = require('./engine.js');

/** fixtureFiles is the shared library fixture's files. */
function fixtureFiles() {
    const root = path.join(__dirname, '../../library/testdata/shared-library');
    const out = new Map();
    const walk = (d, rel) => {
        for (const e of fs.readdirSync(d, { withFileTypes: true })) {
            const p = rel ? `${rel}/${e.name}` : e.name;
            if (e.isDirectory()) walk(path.join(d, e.name), p); else out.set(p, new Uint8Array(fs.readFileSync(path.join(d, e.name))));
        }
    };
    walk(root, '');
    return out;
}

/**
 * versioned is the real engine as a build with a version would answer an
 * export that writes: the test engine is a development build, which only
 * checks, so the export is its dry run handed back with a zip. Every
 * label, class and refusal is the real engine's.
 */
function versioned(bridge) {
    const calls = [];
    return {
        calls,
        engineExportBundle: async (files, o) => {
            calls.push(JSON.parse(JSON.stringify(o)));
            const r = await bridge.engineExportBundle(files, Object.assign({}, o, { dry_run: true }));
            if (r.result && r.result.bundle) r.result.bundle.gottp_version = '0.0.0-test';
            if (o.dry_run || r.error) return r;
            r.result.file_name = 'bundle-example-os.zip';
            return Object.assign(r, { files: {}, data: new Uint8Array([80, 75]) });
        },
    };
}

function withEngine(fn) {
    return async t => {
        const { bridge, skip } = await realEngine();
        if (!bridge) return t.skip(skip);
        return fn(t, bridge);
    };
}

test('over the real engine: confirmed one day, exported the next, where the old date names another revision: nothing carries over', withEngine(async (t, bridge) => {
    // The fixture's show-arp has two revisions, dated on consecutive days
    // from the export day: the first (1.0.0) and an incompatible one. A
    // day later, the incompatible one's old date names the first.
    const clock = { now: '2026-12-06T12:00:00Z' };
    const engine = versioned(bridge);
    const { lib, dialogs, downloads, answers } = setup(engine, { files: fixtureFiles(), clock });
    let key1 = null;
    let key2 = null;
    answers.push(
        (d) => {
            const boxes = Object.keys(controls(d).boxes);
            assert.equal(boxes.length, 1);
            key1 = boxes[0];
            controls(d).boxes[key1].checked = true;
            return 'check';
        },
        (d) => { assert.match(d.text, /\(confirmed\)/); clock.now = '2026-12-07T12:00:00Z'; return 'export'; },
        (d) => {
            assert.match(d.text, /The revisions changed since you reviewed them/);
            const boxes = controls(d).boxes;
            assert.deepEqual(Object.keys(boxes).length, 1);
            key2 = Object.keys(boxes)[0];
            assert.notEqual(key2, key1);
            assert.equal(boxes[key2].checked, false, 'no confirmation carried to another revision');
            assert.match(d.text, /NOT CONFIRMED/);
            // The old key now names the first revision, which no one confirmed.
            assert.match(d.text, new RegExp(`${key1}\\s+1\\.0\\.0\\s+· the module's first revision`));
            boxes[key2].checked = true;
            return 'check';
        },
        () => 'export',
        () => false,
    );
    await lib.exportBundleDialog();
    // The check after the day changed ran without the stale confirmation.
    const staleAt = engine.calls.findIndex(c => c.now.startsWith('2026-12-07'));
    assert.deepEqual(engine.calls[staleAt].confirm_incompatible, [key1], 'the check before writing, with what the person had seen');
    assert.equal(engine.calls[staleAt + 1].confirm_incompatible, undefined, 'then checked again with nothing carried over');
    const writes = engine.calls.filter(c => !c.dry_run);
    assert.equal(writes.length, 1);
    assert.deepEqual(writes[0].confirm_incompatible, [key2]);
    assert.match(writes[0].now, /^2026-12-07/);
    assert.deepEqual(downloads, ['bundle-example-os.zip']);
    assert.match(dialogs.at(-1).title, /Schema bundle exported/);
    assert.match(dialogs.at(-1).text, new RegExp(key2));
}));

test('over the real engine: a raise on a date the export no longer gives names no revision; it is shown so and can be withdrawn', withEngine(async (t, bridge) => {
    const clock = { now: '2026-12-06T12:00:00Z' };
    const engine = versioned(bridge);
    const { lib, downloads, answers } = setup(engine, { files: fixtureFiles(), clock });
    let old = null;
    let fresh = null;
    answers.push(
        // Confirmed, and raised to incompatible (which it is already: no
        // raise, the engine says nothing).
        (d) => { old = Object.keys(controls(d).boxes)[0]; controls(d).boxes[old].checked = true; controls(d).raises[old].value = 'incompatible'; return 'check'; },
        // Two days later, the old date names no revision.
        (d) => { assert.match(d.text, /\(confirmed\)/); clock.now = '2026-12-08T12:00:00Z'; return 'export'; },
        (d) => {
            fresh = Object.keys(controls(d).boxes)[0];
            assert.notEqual(fresh, old);
            assert.equal(controls(d).boxes[fresh].checked, false);
            const listed = Object.keys(controls(d).raises).filter(k => k !== old).sort();
            assert.equal(listed.length, 2);
            // The engine's own refusal of the stale raise, and the
            // dialog's reading of it.
            assert.match(d.text, new RegExp(`a raise names ${old}, and the export labels no revision of that name`));
            assert.match(d.text, new RegExp(`${old}\\s+· you asked to raise it to incompatible: the raise names no revision this export lists \\(it lists ${listed.join(', ')}\\)`));
            controls(d).raises[old].value = '';
            controls(d).boxes[fresh].checked = true;
            return 'check';
        },
        () => 'export',
        () => false,
    );
    await lib.exportBundleDialog();
    const writes = engine.calls.filter(c => !c.dry_run);
    assert.equal(writes.length, 1);
    assert.equal(writes[0].raise, undefined);
    assert.deepEqual(writes[0].confirm_incompatible, [fresh]);
    assert.deepEqual(downloads, ['bundle-example-os.zip']);
}));
