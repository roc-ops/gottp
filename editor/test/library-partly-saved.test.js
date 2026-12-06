// Tests for library mode's "partly saved" dialog (LibraryMode's
// partlySaved, editor/js/library-mode.js): a save that failed part way and
// couldn't be put back whole lists the files it left changed, and calls
// "Saved" only the files the parser's manifest names (#541). The real
// library-mode.js and library-store.js run in a vm context on a minimal
// fake DOM. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const P = 'example-os/1-2-3-a/show-arp';

class FakeNode {
    constructor(tag) {
        this.tagName = String(tag).toUpperCase();
        this.children = [];
        this.attrs = {};
        this.listeners = {};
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
    /** text is the node's text with its children's, as a person reads it. */
    text() {
        return [this.textContent, ...this.children.map(c => (c instanceof FakeNode ? c.text() : String(c)))].join(' ');
    }
}

function setup() {
    const body = new FakeNode('div');
    const ls = require('../js/library-store.js');
    const ctx = {
        console,
        TextEncoder,
        TextDecoder,
        document: {
            createElement: tag => new FakeNode(tag),
            createTextNode: text => text,
            getElementById: id => (id === 'library-conflict-body' ? body : null),
        },
        LibraryStore: ls,
        LibraryDialogs: require('../js/library-dialogs.js'),
        LibraryTree: require('../js/library-tree.js'),
    };
    ctx.window = ctx;
    vm.createContext(ctx);
    vm.runInContext(fs.readFileSync(path.join(__dirname, '..', 'js', 'library-mode.js'), 'utf8'), ctx, { filename: 'library-mode.js' });
    const enc = s => new TextEncoder().encode(s);
    const lib = Object.create(ctx.LibraryMode.prototype);
    const modals = [];
    Object.assign(lib, {
        files: new Map([
            [`${P}/manifest.yaml`, enc('format_version: 1\n')],
            [`${P}/template.ttp`, enc('old\n')],
        ]),
        app: { showModal: id => modals.push(id), closeModal() {}, showNotification() {} },
        refreshAfterSave: async () => {},
    });
    return { ls, lib, body, modals, enc };
}

/** section is the list under the paragraph whose text matches heading, as text. */
function section(body, heading) {
    const i = body.children.findIndex(c => c instanceof FakeNode && c.tagName === 'P' && heading.test(c.textContent));
    if (i < 0) return null;
    const list = body.children[i + 1];
    return list instanceof FakeNode && list.tagName === 'UL' ? list.text() : '';
}

test('partly saved: files left changed are listed as such; a new file the manifest doesn\'t name is never "Saved" (#541)', async () => {
    const { ls, lib, body, modals, enc } = setup();
    const files = [
        { path: `${P}/template.ttp`, data: enc('mine\n') },
        { path: `${P}/samples/edge-2.txt`, data: enc('198.51.100.7\n') },
        { path: `${P}/manifest.yaml`, data: enc('format_version: 1\nsamples: [edge-2]\n') },
    ];
    const err = new ls.PartialWriteError(
        [`${P}/template.ttp`, `${P}/samples/edge-2.txt`],
        [{ path: `${P}/manifest.yaml`, message: 'disk full' }],
        [{ path: `${P}/template.ttp`, message: 'locked' }, { path: `${P}/samples/edge-2.txt`, message: 'read-only' }],
    );
    await lib.partlySaved(P, files, err);
    assert.deepEqual(modals, ['library-conflict-modal']);
    const left = section(body, /left changed; couldn't be put back/i);
    assert.ok(left, body.text());
    assert.match(left, /template\.ttp.*locked/);
    assert.match(left, /samples\/edge-2\.txt.*read-only/);
    const saved = section(body, /^Saved/);
    assert.ok(saved, body.text());
    assert.match(saved, /template\.ttp/, 'the template the manifest already names is saved');
    assert.doesNotMatch(saved, /edge-2/, 'the new sample the manifest doesn\'t name isn\'t called saved');
    const notSaved = section(body, /^Not saved/);
    assert.match(notSaved, /manifest\.yaml.*disk full/);
    assert.match(notSaved, /edge-2/);
});

test('partly saved: a stray file left by a failed write (never written) is listed as left changed, and nothing is "Saved" (#541)', async () => {
    const { ls, lib, body, enc } = setup();
    const files = [
        { path: `${P}/samples/edge-2.txt`, data: enc('198.51.100.7\n') },
        { path: `${P}/manifest.yaml`, data: enc('format_version: 1\n') },
    ];
    const err = new ls.PartialWriteError([], [{ path: `${P}/samples/edge-2.txt`, message: 'disk full' }], [{ path: `${P}/samples/edge-2.txt`, message: 'read-only' }]);
    await lib.partlySaved(P, files, err);
    assert.match(section(body, /left changed; couldn't be put back/i), /edge-2\.txt.*read-only/);
    assert.equal(section(body, /^Saved/), null);
    assert.match(body.text(), /Nothing was saved/);
});
