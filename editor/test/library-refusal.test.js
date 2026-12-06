// Tests for library mode's side of a library arranged by command (#662):
// the refusal dialog (LibraryMode.offerRefusal) shows the engine's words
// and per-version reasons and offers only the engine's option, saving
// again only on the person's choice (a command-wide one asks once more);
// the tree (renderTree) and the parser pane's line (renderParserInfo) say
// which software versions use each template and revision, and a sample's
// metadata. The real library-mode.js runs in a vm context on a minimal
// fake DOM. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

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
        if (k.startsWith('data-')) this.dataset[k.slice(5)] = v;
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

const steps = require('../js/library-steps.js');

function setup() {
    const confirms = [];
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
    ctx.confirm = (q) => {
        confirms.push(q);
        return ctx.confirmAnswer;
    };
    vm.createContext(ctx);
    vm.runInContext(fs.readFileSync(path.join(__dirname, '..', 'js', 'library-mode.js'), 'utf8'), ctx, { filename: 'library-mode.js' });
    const lib = Object.create(ctx.LibraryMode.prototype);
    const dialogs = [];
    const saves = [];
    Object.assign(lib, {
        app: { showModal() {}, closeModal() {}, showNotification() {} },
        session: { save: async cs => { saves.push(cs); return { id: saves.length }; } },
        ui: { tree: new FakeNode('ul'), parserInfo: new FakeNode('div'), save: { classList: { toggle() {} } } },
        checks: new Map(),
        drafts: new Map(),
        current: null,
        sample: null,
        stepDialog: async (title, body, buttons) => {
            dialogs.push({ title, body, buttons });
            return lib.pick === undefined ? null : lib.pick;
        },
    });
    return { ctx, lib, dialogs, saves, confirms };
}

const VIEW_CS = { reason: 'edit example-os/1-0/show-arp: template.ttp', files: [{ path: 'example-os/1-0/show-arp/template.ttp', data: new Uint8Array([1]) }], reads: [] };

function sharedRefusal() {
    return new steps.WriteRefusal('example-os/commands/show-arp/templates/1.ttp is shared, and the change may not reach example-os/1-1/show-arp (fails: lab-1), …',
        { kind: 'shared-change', changed: ['example-os/commands/show-arp/templates/1.ttp'], failing: [{ parser: 'example-os/1-1/show-arp', reason: 'fails', samples: ['lab-1'] }], warnings: ['a new warning'] },
        VIEW_CS);
}

test('the refusal dialog shows the engine\'s words and each version\'s reason, and offers only the new number', async () => {
    const { lib, dialogs, saves } = setup();
    lib.pick = null; // Cancel
    assert.equal(await lib.offerRefusal(sharedRefusal()), null);
    assert.equal(saves.length, 0, 'a cancelled refusal saved');
    const d = dialogs[0];
    assert.match(d.title, /Shared template/);
    const text = d.body.text();
    assert.match(text, /may not reach example-os\/1-1\/show-arp \(fails: lab-1\)/);
    assert.match(text, /1-1: fails \(lab-1\)/);
    // The engine's message carries its warnings; the dialog doesn't list them twice.
    assert.doesNotMatch(text, /a new warning/);
    assert.deepEqual(d.buttons.map(b => [b.text, b.value]), [['Save as a new template for 1-0 only', 'new-number'], ['Cancel', null]]);

    lib.pick = 'new-number';
    const r = await lib.offerRefusal(sharedRefusal());
    assert.equal(r.choice.id, 'new-number');
    assert.equal(saves.length, 1);
    assert.deepEqual(saves[0].writeOptions, { new_number: true });
    assert.deepEqual(saves[0].files, VIEW_CS.files, 'the same change set, saved again');
});

test('a command-wide refusal asks once more before it saves; no on the second question saves nothing', async () => {
    const { ctx, lib, dialogs, saves, confirms } = setup();
    const err = new steps.WriteRefusal('removing or weakening the sensitive tags …', { kind: 'command-wide', command: 'example-os/commands/show-arp', versions: ['example-os/1-1/show-arp', 'example-os/2-0/show-arp'] }, VIEW_CS);
    // The versions as the tree shows them (N2).
    lib.versionName = id => ({ 'example-os/1-0/show-arp': '1.0', 'example-os/1-1/show-arp': '1.1', 'example-os/2-0/show-arp': '2.0' })[id];
    lib.pick = 'command-wide';
    ctx.confirmAnswer = false;
    assert.equal(await lib.offerRefusal(err), null);
    assert.equal(saves.length, 0);
    assert.match(confirms[0], /Apply this change to 1\.1, 2\.0 too \(example-os\/commands\/show-arp\)/);
    assert.deepEqual(dialogs[0].buttons.map(b => [b.text, b.value]), [['Apply to 1.1, 2.0 too', 'command-wide'], ['Cancel', null]]);
    ctx.confirmAnswer = true;
    const r = await lib.offerRefusal(err);
    assert.equal(r.choice.id, 'command-wide');
    // Exactly the versions the engine named (B1).
    assert.deepEqual(saves[0].writeOptions, { command_wide: ['example-os/1-1/show-arp', 'example-os/2-0/show-arp'] });
});

test('the tree names the versions using each template and revision; the parser pane says what is shared and the sample\'s metadata', () => {
    const { lib } = setup();
    lib.loaded = {
        platforms: [{ path: 'example-os', platform: 'Example-OS' }],
        parsers: [
            { parser: { path: 'example-os/1-0/show-arp', platform: 'Example-OS', software_version: '1.0', command: 'show arp' }, samples: [{ name: 'lab-1' }] },
            { parser: { path: 'example-os/1-1/show-arp', platform: 'Example-OS', software_version: '1.1', command: 'show arp' }, samples: [{ name: 'lab-1' }] },
        ],
        commands: [{
            platform: 'example-os', dir: 'example-os/commands/show-arp', command_stem: 'show-arp', command: 'show arp',
            templates: [{ number: 1, ref: 'example-os/commands/show-arp/templates/1', path: 'example-os/commands/show-arp/templates/1.ttp', generator: 'human', users: ['example-os/1-0/show-arp', 'example-os/1-1/show-arp'] }],
            revisions: [{ number: 1, path: 'example-os/commands/show-arp/schema/1.yang', users: ['example-os/1-0/show-arp', 'example-os/1-1/show-arp'] }],
            versions: [
                { folder: '1-0', software_version: '1.0', parser: 'example-os/1-0/show-arp', template: 1, schema: 1, samples: [{ name: 'lab-1', software_version: '1.0', version_source: 'asserted', hardware: 'EX-9000-48' }] },
                { folder: '1-1', software_version: '1.1', parser: 'example-os/1-1/show-arp', template: 1, schema: 1, samples: [{ name: 'lab-1', software_version: '1.1', version_source: 'evidence', version_evidence: 'evidence/1-1/lab-1-version.txt' }] },
            ],
        }],
        version_lists: [
            { platform: 'example-os', folder: '1-0', path: 'example-os/versions/1-0.yaml', software_version: '1.0', commands: { 'show-arp': { template: 1, schema: 1 } } },
            { platform: 'example-os', folder: '1-1', path: 'example-os/versions/1-1.yaml', software_version: '1.1', based_on: '1.0', commands: { 'show-arp': { template: 1, schema: 1 } } },
        ],
    };
    lib.renderTree();
    const text = lib.ui.tree.text();
    assert.match(text, /Template 1\s+used by 1\.0, 1\.1/);
    assert.match(text, /Revision 1\s+· draft · used by 1\.0, 1\.1/);
    assert.match(text, /Version lists/);
    assert.match(text, /show-arp: template 1, revision 1 · based on 1\.0/);
    const parsers = lib.ui.tree.all().filter(n => n.attrs['data-path']);
    assert.deepEqual(parsers.map(n => n.attrs['data-path']), ['example-os/1-0/show-arp', 'example-os/1-1/show-arp']);
    assert.ok(lib.ui.tree.all().some(n => n.textContent === 'Approve…'), 'approve by template is offered');

    lib.current = lib.loaded.parsers[1];
    lib.sample = 'lab-1';
    lib.renderParserInfo();
    const info = lib.ui.parserInfo.text();
    assert.match(info, /1\.1 uses template 1\s+, shared with 1\.0: a change must hold for them too, or is saved as a new template for this version/);
    assert.match(info, /schema revision 1 \(draft\)\s+, shared with 1\.0/);
    assert.match(info, /Sample lab-1: software version 1\.1 \(from version evidence \(evidence\/1-1\/lab-1-version\.txt\)\) · hardware: not recorded/);
    assert.ok(lib.ui.parserInfo.all().some(n => n.textContent === 'Edit hardware…'));
});

test('a step\'s refusal is answered while the step still holds the editor busy, so no rescan reloads the library under it (#662 review B2)', async () => {
    const { lib, saves } = setup();
    lib.refreshAfterSave = async () => {};
    lib.notify = () => {};
    lib.busy = false;
    let busyWhileAsked = null;
    lib.stepDialog = async () => {
        // The person reads for a while: the step must still be busy when
        // they answer.
        await new Promise(r => setTimeout(r, 5));
        busyWhileAsked = lib.busy;
        return 'new-number';
    };
    // A step as library mode writes them: busy, then stepFailed in its catch.
    const step = async () => {
        lib.busy = true;
        try {
            throw sharedRefusal();
        } catch (err) {
            await lib.stepFailed('Accepting', err);
        } finally {
            lib.busy = false;
        }
    };
    await step();
    assert.equal(busyWhileAsked, true);
    assert.equal(saves.length, 1);
});

test('the Generate panel\'s save offers the engine\'s new number when its template is shared (#662 review S2)', async () => {
    const { ctx, lib, saves, dialogs } = setup();
    lib.isOpen = () => true;
    lib.stepContext = async () => ({});
    lib.notify = () => {};
    let refreshed = null;
    lib.afterWrite = async (files, p) => { refreshed = p; };
    const real = ctx.LibrarySteps.saveGenerated;
    ctx.LibrarySteps.saveGenerated = async () => { throw sharedRefusal(); };
    try {
        lib.pick = null;
        assert.deepEqual(JSON.parse(JSON.stringify(await lib.saveGenerated({}))), { status: 'cancelled' });
        assert.equal(saves.length, 0);
        lib.pick = 'new-number';
        const r = await lib.saveGenerated({});
        assert.equal(r.status, 'saved');
        assert.equal(r.result.path, 'example-os/1-0/show-arp');
        assert.deepEqual(saves[0].writeOptions, { new_number: true });
        assert.equal(refreshed, 'example-os/1-0/show-arp');
        assert.match(dialogs[1].title, /Shared template/);
    } finally {
        ctx.LibrarySteps.saveGenerated = real;
    }
});
