// The editor's File > Export Python TTP template… (#837) runs the engine's
// ExportTTP through the wasm bridge: the template comes back with every
// gottp-only column() check and yang= binding removed, and a warning for
// each; a template with nothing to remove comes back byte-identical.
// Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { engine } = require('./engine.js');

/** withEngine runs fn with the real engine, or skips the test with the reason. */
function withEngine(fn) {
    return async t => {
        const { bridge, skip } = await engine();
        if (!bridge) {
            t.skip(skip);
            return;
        }
        await fn(t, bridge);
    };
}

test('the export removes column() and yang= with a warning for each', withEngine(async (t, bridge) => {
    const tmpl = [
        '<group name="ports" yang="example-ports:/ports/port">',
        '{{ port | column("Port") }} {{ state | column("Status") | upper }}',
        '</group>',
        '',
    ].join('\n');
    const res = await bridge.exportTTP(tmpl);
    assert.equal(res.template, [
        '<group name="ports">',
        '{{ port }} {{ state | upper }}',
        '</group>',
        '',
    ].join('\n'));
    assert.deepEqual(res.warnings.map(w => [w.line, w.kind, w.name, w.values]), [
        [1, 'yang', 'ports', ['example-ports:/ports/port']],
        [2, 'column', 'port', ['Port']],
        [2, 'column', 'state', ['Status']],
    ]);
    for (const w of res.warnings) {
        assert.ok(w.message, 'each warning carries its message');
    }
}));

test('a template with nothing to remove comes back byte-identical, with no warning', withEngine(async (t, bridge) => {
    const tmpl = '<group name="x">\r\n{{ column }} {{ y | upper }}\r\n</group>';
    const res = await bridge.exportTTP(tmpl);
    assert.equal(res.template, tmpl);
    assert.deepEqual(res.warnings, []);
}));

test('a template that does not compile is an error, not an export', withEngine(async (t, bridge) => {
    await assert.rejects(bridge.exportTTP('<group name="x">\n{{ y | column("A") }}\n'), Error);
}));

test('a template with side effects is exported without running them; an <extend> and the returner are kept with a warning', withEngine(async (t, bridge) => {
    const tmpl = [
        '<extend template="base.ttp"/>',
        '<group name="t">',
        '{{ a | column("A") }} {{ b }}',
        '</group>',
        '<output returner="terminal"/>',
        '',
    ].join('\n');
    const res = await bridge.exportTTP(tmpl);
    assert.equal(res.template, tmpl.replace(' | column("A")', ''));
    assert.deepEqual(res.warnings.map(w => [w.line, w.kind]), [
        [1, 'extend'],
        [1, 'reads-file'],
        [3, 'column'],
        [5, 'returner'],
    ]);
}));

test('a column() with no valid header argument gets its own warning', withEngine(async (t, bridge) => {
    const res = await bridge.exportTTP('<group name="t">\n{{ a | column(1) }} {{ b }}\n</group>\n');
    assert.equal(res.template, '<group name="t">\n{{ a }} {{ b }}\n</group>\n');
    assert.deepEqual(res.warnings.map(w => [w.line, w.kind, w.name]), [[2, 'column-invalid', 'a']]);
}));
