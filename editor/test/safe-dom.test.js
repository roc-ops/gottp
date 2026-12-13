// Tests for editor/js/safe-dom.js. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const sd = require('../js/safe-dom.js');

// A comment that a regex reading of schema.yang took for the module
// statement: its "name" closes an HTML attribute and adds a handler.
const PAYLOAD = '/*\nmodule a"onmouseover="document.title=\'XSS-FIRED\'"\n*/\n';
const SCHEMA = fs.readFileSync(path.join(__dirname, '../testdata/example-library/example-os/commands/show-interfaces-brief/schema/1.yang'), 'utf8');

test('escapeHtml escapes quotes too', () => {
    assert.equal(sd.escapeHtml(`<a href="x" title='y'>&</a>`), '&lt;a href=&quot;x&quot; title=&#39;y&#39;&gt;&amp;&lt;/a&gt;');
    assert.equal(sd.escapeHtml(null), '');
    assert.equal(sd.escapeHtml(42), '42');
});

test('extractYANGModuleName ignores comments', () => {
    assert.equal(sd.extractYANGModuleName(PAYLOAD + SCHEMA, 'fallback'), 'example-os-show-interfaces-brief');
    assert.equal(sd.extractYANGModuleName('// module evil"x {\nmodule good {\n}\n', 'f'), 'good');
    assert.equal(sd.extractYANGModuleName('/* a */ module /* b */ m1 { }', 'f'), 'm1');
    assert.equal(sd.extractYANGModuleName('submodule sub-1.x {\n}', 'f'), 'sub-1.x');
    assert.equal(sd.extractYANGModuleName('module "quoted_name" {\n}', 'f'), 'quoted_name');
    // "//" inside a string is text, not a comment.
    assert.equal(sd.stripYANGComments('description "see http://example.com"; // gone\n'), 'description "see http://example.com"; \n');
});

test('extractYANGModuleName takes only YANG identifiers', () => {
    for (const bad of [
        PAYLOAD.replace(/\/\*|\*\//g, ''), // the payload outside a comment
        'module a"b {\n}',
        "module a'b {\n}",
        'module 1abc {\n}',
        'module a<b {\n}',
        'module "a b" {\n}',
        'module {\n}',
        PAYLOAD,
    ]) {
        assert.equal(sd.extractYANGModuleName(bad, 'fallback'), 'fallback', bad);
    }
});

// A fake of the few DOM APIs renderRemovableList uses. It has no innerHTML
// and no setAttribute: the list may only set text and listeners.
class FakeNode {
    constructor(doc, tag) {
        this.ownerDocument = doc;
        this.tagName = tag.toUpperCase();
        this.children = [];
        this.className = '';
        this.textContent = '';
        this.listeners = {};
    }

    append(...nodes) {
        this.children.push(...nodes);
    }

    replaceChildren(...nodes) {
        this.children = nodes;
    }

    addEventListener(type, fn) {
        this.listeners[type] = fn;
    }

    all() {
        return [this, ...this.children.flatMap(c => c.all())];
    }
}

function fakeDocument() {
    const doc = { createElement: tag => new FakeNode(doc, tag) };
    return doc;
}

test('renderRemovableList shows a library module name as text only', () => {
    const doc = fakeDocument();
    const list = new FakeNode(doc, 'div');
    const evil = 'a"onmouseover="document.title=\'XSS-FIRED\'"';
    const removed = [];
    sd.renderRemovableList(list, [{ name: evil, detail: '10 bytes' }, { name: 'ok', detail: '2 bytes' }], n => removed.push(n), 'none');
    assert.equal(list.children.length, 2);
    const nodes = list.all();
    assert.ok(nodes.some(n => n.tagName === 'STRONG' && n.textContent === evil), 'the name is shown as text');
    for (const n of nodes) {
        assert.equal(Object.prototype.hasOwnProperty.call(n, 'innerHTML'), false);
        assert.equal(Object.keys(n.listeners).every(t => t === 'click'), true);
    }
    const buttons = nodes.filter(n => n.tagName === 'BUTTON');
    assert.equal(buttons.length, 2);
    buttons[0].listeners.click();
    assert.deepEqual(removed, [evil], 'Remove gets the exact name, no string is parsed');

    sd.renderRemovableList(list, [], () => {}, 'No YANG modules loaded');
    assert.equal(list.children.length, 1);
    assert.equal(list.children[0].textContent, 'No YANG modules loaded');
});

test('renderRemovableList adds a View button when given onView', () => {
    const doc = fakeDocument();
    const list = new FakeNode(doc, 'div');
    const viewed = [];
    const removed = [];
    sd.renderRemovableList(list, [{ name: 'ex-a', detail: '1 bytes' }], n => removed.push(n), 'none', n => viewed.push(n));
    const buttons = list.all().filter(n => n.tagName === 'BUTTON');
    assert.deepEqual(buttons.map(b => b.textContent), ['View', 'Remove']);
    buttons[0].listeners.click();
    assert.deepEqual(viewed, ['ex-a']);
    assert.deepEqual(removed, []);
});

test('app.js has no inline handlers and builds no list from strings', () => {
    const src = fs.readFileSync(path.join(__dirname, '../js/app.js'), 'utf8');
    assert.doesNotMatch(src, /onclick="/);
    // innerHTML is left only for fixed strings.
    for (const m of src.matchAll(/innerHTML\s*=\s*(.*)/g)) {
        assert.match(m[1], /^(''|'[^'$`]*');?$/, `innerHTML set from ${m[1]}`);
    }
});
