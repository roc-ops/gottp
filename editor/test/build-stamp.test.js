// Tests for the editor's cache-busting build stamp: index.html loads every
// local script and stylesheet with the same ?v=<stamp>, the deploy
// (.github/workflows/pages.yml) replaces it with the commit, and
// wasm-bridge.js passes its own stamp on to wasm_exec.js and gottp.wasm.
// Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const EDITOR = path.join(__dirname, '..');
const html = fs.readFileSync(path.join(EDITOR, 'index.html'), 'utf8');

/** The class of js/wasm-bridge.js, without its browser start-up code. */
function bridgeClass() {
    const src = fs.readFileSync(path.join(EDITOR, 'js/wasm-bridge.js'), 'utf8');
    const cls = src.slice(0, src.indexOf('const wasmBridge = new GottpWasmBridge();'));
    return new Function(`${cls}\nreturn GottpWasmBridge;`)();
}

test('every local script and stylesheet carries the same build stamp', () => {
    const urls = [];
    for (const m of html.matchAll(/<script\b[^>]*\bsrc="([^"]+)"/g)) {
        urls.push(m[1]);
    }
    for (const m of html.matchAll(/<link\b[^>]*\brel="stylesheet"[^>]*\bhref="([^"]+)"/g)) {
        urls.push(m[1]);
    }
    const local = urls.filter(u => !/^https?:\/\//.test(u));
    assert.ok(local.length >= 10, local.join(' '));
    const stamps = new Set();
    for (const u of local) {
        const m = /^([^?]+)\?v=([A-Za-z0-9]+)$/.exec(u);
        assert.ok(m, `${u} has no build stamp`);
        assert.ok(fs.existsSync(path.join(EDITOR, m[1])), `${m[1]} doesn't exist`);
        stamps.add(m[2]);
    }
    assert.deepEqual([...stamps], ['dev']);
    // The CDN's files are pinned by version instead.
    for (const u of urls.filter(u => /^https?:\/\//.test(u))) {
        assert.match(u, /@\d+\.\d+\.\d+\//, `${u} isn't pinned to a version`);
    }
});

test('the deploy stamps the URLs with the commit', () => {
    const yml = fs.readFileSync(path.join(EDITOR, '..', '.github/workflows/pages.yml'), 'utf8');
    const step = yml.slice(yml.indexOf("Stamp the editor's URLs with the commit"));
    assert.match(step, /sed -i "s\/\?v=dev\\"\/\?v=\$\{stamp\}\\"\/g" index\.html/);
    assert.ok(yml.indexOf('Stamp the editor') < yml.indexOf('upload-pages-artifact'), 'stamped before the upload');
    // What the step does, on this index.html: every stamp replaced.
    const stamped = html.replace(/\?v=dev"/g, '?v=0123456789ab"');
    assert.equal(/\?v=dev"/.test(stamped), false);
    assert.equal((stamped.match(/\?v=0123456789ab"/g) || []).length, (html.match(/\?v=dev"/g) || []).length);
});

test('wasm-bridge passes its own stamp on to wasm_exec.js and gottp.wasm', () => {
    const B = bridgeClass();
    assert.equal(B.buildStamp('https://example.invalid/editor/js/wasm-bridge.js?v=0123456789ab'), '0123456789ab');
    assert.equal(B.buildStamp('js/wasm-bridge.js?x=1&v=dev#a'), 'dev');
    assert.equal(B.buildStamp('js/wasm-bridge.js'), '');
    assert.equal(B.buildStamp(undefined), '');
    assert.equal(B.stamped('gottp.wasm', '0123456789ab'), 'gottp.wasm?v=0123456789ab');
    assert.equal(B.stamped('a.js?x=1', 'dev'), 'a.js?x=1&v=dev');
    assert.equal(B.stamped('gottp.wasm', ''), 'gottp.wasm');
    assert.equal(B.stamped('gottp.wasm', 'a b'), 'gottp.wasm?v=a%20b');
    const src = fs.readFileSync(path.join(EDITOR, 'js/wasm-bridge.js'), 'utf8');
    assert.match(src, /loadScript\(GottpWasmBridge\.stamped\('wasm_exec\.js', this\.build\)\)/);
    assert.match(src, /fetch\(GottpWasmBridge\.stamped\('gottp\.wasm', this\.build\)\)/);
});
