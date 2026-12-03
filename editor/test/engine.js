// Loads editor/gottp.wasm (built, not committed: make -C editor wasm) under
// Node, with the editor's own engine calls (the GottpWasmBridge class of js/wasm-bridge.js), so Node
// tests run the real engine: the same calls the editor makes. It needs Go's
// wasm_exec.js, from the toolchain the wasm is built with (the Makefile's
// GOTOOLCHAIN); when that can't be found, engine() resolves null and the
// tests that need it are skipped with the reason. A missing gottp.wasm is
// skipped the same way, saying how to build it, except in CI (CI set), where
// it fails: CI builds the wasm before the tests, so a missing one is a bug.
'use strict';
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');

const EDITOR = path.join(__dirname, '..');

function goroot() {
    const mk = fs.readFileSync(path.join(EDITOR, 'Makefile'), 'utf8');
    const m = mk.match(/^export GOTOOLCHAIN := (\S+)/m);
    const env = Object.assign({}, process.env, m ? { GOTOOLCHAIN: m[1] } : {});
    return execFileSync('go', ['env', 'GOROOT'], { env, encoding: 'utf8' }).trim();
}

const WASM = path.join(EDITOR, 'gottp.wasm');

/**
 * missingWasm returns null when the wasm at file exists; otherwise the skip
 * result saying how to build it, or, with CI set in env, it throws.
 */
function missingWasm(file, env) {
    if (fs.existsSync(file)) {
        return null;
    }
    const msg = `editor/gottp.wasm is not built (it is not committed): run \`make -C editor wasm\` from the repository root (${file})`;
    if (env.CI) {
        throw new Error(msg);
    }
    return { bridge: null, skip: msg };
}

let loading = null;

/** engine resolves to {bridge, skip}: the editor's bridge over the real engine, or why not. */
function engine() {
    if (!loading) {
        loading = (async () => {
            const missing = missingWasm(WASM, process.env);
            if (missing) {
                return missing;
            }
            let execJS = null;
            try {
                const root = goroot();
                execJS = [path.join(root, 'lib/wasm/wasm_exec.js'), path.join(root, 'misc/wasm/wasm_exec.js')].find(p => fs.existsSync(p));
            } catch (err) {
                return { bridge: null, skip: `no Go toolchain to take wasm_exec.js from: ${err.message}` };
            }
            if (!execJS) {
                return { bridge: null, skip: 'no wasm_exec.js in the Go toolchain' };
            }
            require(execJS);
            const go = new globalThis.Go();
            const bytes = fs.readFileSync(WASM);
            const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
            go.run(instance);
            for (let i = 0; i < 200 && !globalThis.gottp; i++) {
                await new Promise(r => setTimeout(r, 10));
            }
            if (!globalThis.gottp) {
                return { bridge: null, skip: 'gottp.wasm did not start' };
            }
            // The editor's own GottpWasmBridge class, without its browser
            // start-up code (the lines after the class).
            const src = fs.readFileSync(path.join(EDITOR, 'js/wasm-bridge.js'), 'utf8');
            const cls = src.slice(0, src.indexOf('const wasmBridge = new GottpWasmBridge();'));
            const GottpWasmBridge = new Function(`${cls}\nreturn GottpWasmBridge;`)();
            const bridge = new GottpWasmBridge();
            bridge.gottp = globalThis.gottp;
            bridge.initialized = true;
            return { bridge, skip: false };
        })();
    }
    return loading;
}

module.exports = { engine, missingWasm };
