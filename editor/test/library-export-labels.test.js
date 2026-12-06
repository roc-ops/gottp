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
 * library.ExportBundle does: a raise never lowers, a raise to
 * incompatible confirms.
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

function setup() {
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
    const engine = fakeEngine();
    const dialogs = [];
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
        stepContext: async () => ({ engine, files: new Map(), session: { save: async () => { throw new Error('nothing is recorded in these tests'); } } }),
        notify: (msg, kind) => notes.push({ msg, kind }),
        download: (data, name) => downloads.push(name),
        refreshAfterSave: async () => {},
        stepFailed: async (what, err) => { throw err; },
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
    return { lib, engine, dialogs, notes, downloads, answers };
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
        // A raise to incompatible confirms it.
        (d) => { controls(d).raises[`${ARP}@${D}`].value = 'incompatible'; return 'check'; },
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
    assert.deepEqual(engine.calls[3].raise, { [`${ARP}@${D}`]: 'incompatible', [`${VER}@${D}`]: 'compatible' });
    assert.equal(engine.calls[3].confirm_incompatible, undefined);
    assert.match(dialogs[4].text, /2\.0\.0\s+· the next major, based on 1\.0\.0: an incompatible change \(confirmed\)/);
    assert.deepEqual(engine.calls.slice(4).map(c => [c.dry_run, c.raise]), [
        [true, { [`${ARP}@${D}`]: 'incompatible', [`${VER}@${D}`]: 'compatible' }],
        [false, { [`${ARP}@${D}`]: 'incompatible', [`${VER}@${D}`]: 'compatible' }],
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
            // Shown again, from the check before writing (not re-run):
            // the revision is unconfirmed under its new date.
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
