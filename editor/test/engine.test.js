// engine.js: gottp.wasm is a build product (not committed, #425), so a
// checkout without it must say how to build it, not fail on a bare ENOENT.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { missingWasm } = require('./engine.js');

const absent = path.join(__dirname, 'no-such-dir', 'gottp.wasm');

test('a missing gottp.wasm skips the engine tests with how to build it', () => {
    const r = missingWasm(absent, {});
    assert.equal(r.bridge, null);
    assert.match(r.skip, /gottp\.wasm is not built/);
    assert.match(r.skip, /make -C editor wasm/);
});

test('a missing gottp.wasm fails in CI instead of skipping', () => {
    assert.throws(() => missingWasm(absent, { CI: 'true' }), /gottp\.wasm is not built.*make -C editor wasm/s);
});

test('a built gottp.wasm is not missing', () => {
    assert.equal(missingWasm(__filename, { CI: 'true' }), null);
});
