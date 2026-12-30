// Tests for editor/js/problems.js: collecting problems and locating them in
// the output. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const P = require('../js/problems.js');

// The engine's real shapes (checked against gottp.wasm): Column and Line
// are 1-based, and source-map LineNumber/StartCol are 0-based.
const inputs = { Default_Input: 'Gi0/1 192.0.2.1 up\nGi0/2 192.0.2.2 testing\nheader junk\n' };
const sm = { Inputs: { Default_Input: { Lines: [
    { LineNumber: 0, Matched: true, Matches: [{ StartCol: 0, EndCol: 18, GroupName: 'interface*', ResultPath: 'interface[0]', Variables: { name: { StartCol: 0, EndCol: 5 }, ip: { StartCol: 6, EndCol: 15 }, status: { StartCol: 16, EndCol: 18 } } }] },
    { LineNumber: 1, Matched: true, Matches: [{ StartCol: 0, EndCol: 23, GroupName: 'interface*', ResultPath: 'interface[1]', Variables: { name: { StartCol: 0, EndCol: 5 }, ip: { StartCol: 6, EndCol: 15 }, status: { StartCol: 16, EndCol: 23 } } }] },
    { LineNumber: 2, Matched: false, Matches: [] },
    { LineNumber: 3, Matched: false, Matches: [] },
] } } };
const vr = { 'interface*': { Valid: false, Errors: [{ GroupName: 'interface*', Path: 'm:interfaces/interface', Message: 'Field \'status\' has invalid value "testing" in item 1, expected one of up, down', Field: 'status', Input: 'Default_Input', Line: 2, Column: 17 }], Warnings: [] } };

// ---- Task 3.1: collecting ------------------------------------------------

test('unmatchedLines skips blank lines and lines past the text', () => {
    assert.deepEqual(P.unmatchedLines(sm, inputs), { Default_Input: [3] });
});
test('collectProblems: YANG error with its input location, sorted before infos', () => {
    const ps = P.collectProblems({ validationResults: vr, sourceMap: sm, inputs });
    assert.equal(ps.length, 2);
    assert.deepEqual(ps[0], { severity: 'error', kind: 'yang', message: vr['interface*'].Errors[0].Message, group: 'interface*', field: 'status', input: 'Default_Input', line: 2, column: 17 });
    assert.deepEqual(ps[1], { severity: 'info', kind: 'unmatched', message: 'No group matched this line', input: 'Default_Input', line: 3 });
});
test('collectProblems: no source map, so no location and no unmatched rows', () => {
    const v = structuredClone(vr); Object.assign(v['interface*'].Errors[0], { Input: undefined, Line: 0, Column: 0 });
    const ps = P.collectProblems({ validationResults: v, inputs });
    assert.equal(ps.length, 1);
    const [p] = ps;
    assert.equal(p.line, undefined); assert.equal(p.input, undefined);
    assert.equal('line' in p, false);
});
test('collectProblems: compile error, macro warning, library failures', () => {
    const ps = P.collectProblems({ compileError: 'unclosed group on line 4', macroMarkers: [{ line: 9, message: 'macro x failed' }],
        library: { failures: [{ rule: 'gate2', message: 'bad', lines: [5], template_line: 2 }], warnings: [{ rule: 'w', message: 'meh', template_line: 3 }], input: 'core-1' } });
    assert.deepEqual(ps.map(p => [p.severity, p.kind, p.templateLine, p.line, p.input]),
        [['error', 'compile', 4, undefined, undefined], ['error', 'library', 2, 5, 'core-1'], ['warning', 'macro', 9, undefined, undefined], ['warning', 'library', 3, undefined, 'core-1']]);
    assert.equal(ps[1].message, 'gate2: bad');
});
test('collectProblems: a library failure with only a validation line, and a compile error with no line', () => {
    const ps = P.collectProblems({ compileError: 'boom', library: { failures: [{ rule: 'gate2', message: 'x', validation: { line: 7 } }], warnings: [], input: 'edge-1' } });
    assert.deepEqual(ps[0], { severity: 'error', kind: 'compile', message: 'boom' });
    assert.equal(ps[1].line, 7);
});
test('resultPathAtInput picks the match at the column and appends the field', () => {
    assert.deepEqual(P.resultPathAtInput(sm, 'Default_Input', 2, 17, 'status'), { path: 'interface[1].status', tpl: null });
    assert.deepEqual(P.resultPathAtInput(sm, 'Default_Input', 2, 17, 'nope'), { path: 'interface[1]', tpl: null });
    assert.equal(P.resultPathAtInput(sm, 'Default_Input', 40, 1, 'status'), null);
    assert.equal(P.resultPathAtInput(sm, 'Other', 1, 1, 'status'), null);
    assert.equal(P.resultPathAtInput(null, 'Default_Input', 1, 1, 'status'), null);
});
test('collectProblems: the library schema note is an info row with no location (#494)', () => {
    const ps = P.collectProblems({ library: { failures: [{ rule: 'schema-binding', message: 'x' }], warnings: [], input: 'core-1' }, libraryNote: 'The verdict checks the saved schema.' });
    assert.deepEqual(ps.map(p => [p.severity, p.kind]), [['error', 'library'], ['info', 'library-note']]);
    assert.deepEqual(ps[1], { severity: 'info', kind: 'library-note', message: 'The verdict checks the saved schema.' });
    assert.equal(P.collectProblems({ libraryNote: null }).length, 0);
});
test('problemCounts', () => {
    assert.deepEqual(P.problemCounts([{ severity: 'error' }, { severity: 'info' }, { severity: 'info' }]), { errors: 1, warnings: 0, infos: 2 });
});
test('problemLocation labels a row by input, template line or output', () => {
    assert.equal(P.problemLocation({ input: 'Default_Input', line: 2, column: 17 }), 'Default_Input 2:17');
    assert.equal(P.problemLocation({ input: 'core-1', line: 5 }), 'core-1 5');
    assert.equal(P.problemLocation({ templateLine: 4 }), 'template line 4');
    assert.equal(P.problemLocation({ kind: 'yang' }), 'output');
});
test('templateGroupLine finds a group tag by its name', () => {
    const t = '<vars>\n</vars>\n<group name="interface*">\n{{ x }}\n</group>\n';
    assert.equal(P.templateGroupLine(t, 'interface*'), 3);
    assert.equal(P.templateGroupLine(t, 'missing'), null);
});

// ---- Addenda: differences from the approved output, guard findings ------

const compare = { passed: false, failures: [{ rule: 'compare', message: 'output differs', differences: [
    { path: '/0/arp/1/interface', kind: 'changed', expected: 'Gi0/9', actual: 'Gi0/1' },
    { path: '/0/arp/2', kind: 'missing', expected: { ip: '192.0.2.30' } },
    { path: '', kind: 'changed', expected: [], actual: {} },
] }] };
test('collectProblems: a compare result becomes warning rows, one per difference', () => {
    const ps = P.collectProblems({ compare });
    assert.deepEqual(ps.map(p => [p.severity, p.kind, p.message, p.pointer]), [
        ['warning', 'diff', 'differs from approved at /0/arp/1/interface', '/0/arp/1/interface'],
        ['warning', 'diff', 'differs from approved at /0/arp/2', '/0/arp/2'],
        ['warning', 'diff', 'differs from approved at /', ''],
    ]);
    assert.equal(ps[0].detail, 'differs from approved: approved "Gi0/9", output "Gi0/1"');
    assert.equal(ps[1].detail, 'differs from approved: approved {"ip":"192.0.2.30"}, output —');
    assert.equal(P.problemLocation(ps[2]), 'output /');
    assert.deepEqual(P.collectProblems({ compare: null }), []);
    assert.deepEqual(P.collectProblems({ compare: { passed: true, failures: [] } }), []);
});
test('collectProblems: guard findings become info rows with Accept and Anonymize', () => {
    const f = { file: 'other-os/9-0/show-arp/samples/dist-1.txt', line: 1, column: 12, kind: 'mac', preview: '02:…:01', layer: 'pattern' };
    const name = { file: 'other-os/9-0/show-arp/manifest.yaml', line: 0, column: 0, kind: 'hostname', preview: 'd…1' };
    const ps = P.collectProblems({ guard: { findings: [f, name], input: 'dist-1' } });
    assert.deepEqual(ps[0], { severity: 'info', kind: 'guard', message: 'Sample guard: mac 02:…:01', input: 'dist-1', line: 1, column: 12, file: f.file, finding: f, actions: ['accept', 'anonymize'] });
    assert.deepEqual(ps[1].actions, ['accept']);
    assert.equal(ps[1].line, undefined);
    assert.deepEqual(P.problemCounts(ps), { errors: 0, warnings: 0, infos: 2 });
});

// ---- Task 3.2: locating a problem's value in the output ------------------

const one = JSON.stringify([{ interface: [{ ip: '192.0.2.1', name: 'Gi0/1', status: 'up' }, { ip: '192.0.2.2', name: 'Gi0/2', status: 'testing' }] }], null, 2);
const at = (text, r) => text.split('\n')[r.line - 1].slice(r.startColumn - 1, r.endColumn - 1);
const prob = { severity: 'error', kind: 'yang', group: 'interface*', field: 'status', input: 'Default_Input', line: 2, column: 17 };
test('outputRange marks the invalid value in JSON', () => {
    const r = P.outputRange(prob, one, 'json', { sourceMap: sm, inputNames: ['Default_Input'] });
    assert.equal(at(one, r), '"testing"'); assert.equal(r.exact, true);
});
test('outputRange: inputOrdinal picks the right input when two share a path', () => {
    const sm2 = structuredClone(sm); sm2.Inputs.other = { Lines: [{ LineNumber: 0, Matched: true, Matches: [{ StartCol: 0, EndCol: 26, GroupName: 'interface*', ResultPath: 'interface[0]', Variables: { status: { StartCol: 18, EndCol: 26 } } }] }] };
    const two = JSON.stringify([{ interface: [{ status: 'up' }, { status: 'testing' }] }, { interface: [{ status: 'sideways' }] }], null, 2);
    const r = P.outputRange({ ...prob, input: 'other', line: 1, column: 19 }, two, 'json', { sourceMap: sm2, inputNames: ['Default_Input', 'other'] });
    assert.equal(at(two, r), '"sideways"');
});
test('outputRange falls back to the group line, then line 1', () => {
    const noLoc = { ...prob, input: undefined, line: undefined, column: undefined };
    const r = P.outputRange(noLoc, one, 'json', { sourceMap: null, inputNames: ['Default_Input'] });
    assert.equal(r.exact, false); assert.match(one.split('\n')[r.line - 1], /"interface"/);
    const r2 = P.outputRange({ ...noLoc, group: 'missing*' }, one, 'json', { sourceMap: null, inputNames: [] });
    assert.deepEqual([r2.line, r2.exact], [1, false]);
    const stale = P.outputRange({ ...prob, line: 99 }, one, 'json', { sourceMap: sm, inputNames: ['Default_Input'] });
    assert.equal(stale.exact, false);
    assert.doesNotThrow(() => P.outputRange({ kind: 'yang' }, '', 'json', {}));
});
test('outputRange: no markers for table and csv', () => {
    assert.equal(P.outputRange(prob, 'a,b', 'csv', { sourceMap: sm, inputNames: [] }), null);
    assert.equal(P.outputRange(prob, '', 'table', { sourceMap: sm, inputNames: [] }), null);
});
test('locateYAMLPath and outputRange in YAML', () => {
    const y = '- interface:\n  - ip: 192.0.2.1\n    name: Gi0/1\n    status: up\n  - ip: 192.0.2.2\n    name: Gi0/2\n    status: testing\n';
    assert.equal(P.locateYAMLPath(y, 'interface[1].status').line, 7);
    assert.equal(P.locateYAMLPath(y, 'interface[2].status'), null);
    assert.equal(P.locateYAMLPath(y, 'nope'), null);
    assert.equal(at(y, P.outputRange(prob, y, 'yaml', { sourceMap: sm, inputNames: ['Default_Input'] })), 'testing');
});
test('locateYAMLPath does not take a key from the next item', () => {
    const y = '- interface:\n  - ip: 192.0.2.1\n  - ip: 192.0.2.2\n    status: up\n';
    assert.equal(P.locateYAMLPath(y, 'interface[0].status'), null);
    assert.equal(P.locateYAMLPath(y, 'interface[1].status').line, 4);
});

// The "/"-pointer locator (JSON Pointer, RFC 6901) for differences.
const nested = JSON.stringify([{ 'a/b': { 'c~d': 1, 'e.f': [[10, 20], [30, { g: 'x' }]] }, list: [{ k: 'v' }, { k: 'w' }] }], null, 2);
// nestedYAML is the engine's formatYAML of the same data (checked against
// gottp.wasm: a sequence under a key is at the key's indent).
const nestedYAML = '- a/b:\n    c~d: 1\n    e.f:\n    - - 10\n      - 20\n    - - 30\n      - g: x\n  list:\n  - k: v\n  - k: w\n';
// The same with sequences indented under their key, as other YAML writers do.
const indentedYAML = '- a/b:\n    c~d: 1\n    e.f:\n      - - 10\n        - 20\n      - - 30\n        - g: x\n  list:\n    - k: v\n    - k: w\n';
test('pointerRange in JSON: keys with "/", "~" and ".", nested arrays, root, missing', () => {
    assert.equal(at(nested, P.pointerRange(nested, 'json', '/0/a~1b/c~0d')), '1');
    assert.equal(at(nested, P.pointerRange(nested, 'json', '/0/a~1b/e.f/1/0')), '30');
    assert.equal(at(nested, P.pointerRange(nested, 'json', '/0/a~1b/e.f/1/1/g')), '"x"');
    assert.equal(at(nested, P.pointerRange(nested, 'json', '/0/list/1/k')), '"w"');
    assert.equal(P.pointerRange(nested, 'json', '').line, 1);
    assert.equal(P.pointerRange(nested, 'json', '/0/list/2'), null);
    assert.equal(P.pointerRange(nested, 'json', '/0/nope'), null);
    assert.equal(P.pointerRange(nested, 'json', '/0/list/k'), null);
    assert.equal(P.pointerRange(nested, 'csv', '/0'), null);
    // A container value marks its key and opening bracket.
    assert.equal(at(nested, P.pointerRange(nested, 'json', '/0/list')), '"list": [');
});
test('pointerRange in YAML: the same pointers', () => {
    assert.equal(at(nestedYAML, P.pointerRange(nestedYAML, 'yaml', '/0/a~1b/c~0d')), '1');
    assert.equal(at(nestedYAML, P.pointerRange(nestedYAML, 'yaml', '/0/a~1b/e.f/1/0')), '30');
    assert.equal(at(nestedYAML, P.pointerRange(nestedYAML, 'yaml', '/0/a~1b/e.f/1/1/g')), 'x');
    assert.equal(at(nestedYAML, P.pointerRange(nestedYAML, 'yaml', '/0/list/1/k')), 'w');
    assert.equal(P.pointerRange(nestedYAML, 'yaml', '').line, 1);
    assert.equal(P.pointerRange(nestedYAML, 'yaml', '/0/list/2'), null);
    assert.equal(P.pointerRange(nestedYAML, 'yaml', '/1'), null);
    assert.equal(at(indentedYAML, P.pointerRange(indentedYAML, 'yaml', '/0/a~1b/e.f/1/1/g')), 'x');
    assert.equal(at(indentedYAML, P.pointerRange(indentedYAML, 'yaml', '/0/list/1/k')), 'w');
});
test('diffRange: a missing value marks its parent, an extra value itself', () => {
    const t = JSON.stringify([{ arp: [{ interface: 'Gi0/1' }] }], null, 2);
    const missing = P.diffRange({ kind: 'diff', pointer: '/0/arp/1', diffKind: 'missing' }, t, 'json');
    assert.equal(at(t, missing), '"arp": [');
    const changed = P.diffRange({ kind: 'diff', pointer: '/0/arp/0/interface', diffKind: 'changed' }, t, 'json');
    assert.equal(at(t, changed), '"Gi0/1"');
    assert.equal(P.diffRange({ kind: 'diff', pointer: '/0/zzz', diffKind: 'extra' }, t, 'json'), null);
    assert.equal(P.diffRange({ kind: 'diff', pointer: '/0/arp/0', diffKind: 'changed' }, t, 'table'), null);
});

// ---- Task 3.5: the real engine -------------------------------------------

const fs = require('node:fs');
const path = require('node:path');
const { engine } = require('./engine.js');

test('real engine: a YANG error lists at its input line and marks its value in JSON and YAML', async (t) => {
    const { bridge, skip } = await engine();
    if (!bridge) {
        t.skip(skip);
        return;
    }
    const dir = path.join(__dirname, '../testdata/example-library/example-os/commands/show-interfaces-brief');
    const template = fs.readFileSync(path.join(dir, 'templates/1.ttp'), 'utf8');
    const schema = fs.readFileSync(path.join(dir, 'schema/1.yang'), 'utf8');
    const compiled = await bridge.compileTemplate(template);
    const ins = { Default_Input: 'Gi0/1 192.0.2.1 up\nGi0/2 192.0.2.2 testing\n' };
    const res = await bridge.parseTemplate(compiled.compiledJSON || compiled, JSON.stringify(ins), null,
        JSON.stringify({ Modules: { 'example-os-show-interfaces-brief': schema } }), compiled.cacheKey || template, true, null);
    const ps = P.collectProblems({ validationResults: res.validationResults, sourceMap: res.sourceMap, inputs: ins });
    const yang = ps.filter(p => p.kind === 'yang');
    assert.equal(yang.length, 1, JSON.stringify(ps));
    assert.deepEqual([yang[0].severity, yang[0].input, yang[0].line, yang[0].column, yang[0].field], ['error', 'Default_Input', 2, 17, 'status']);
    const ctx = { sourceMap: res.sourceMap, inputNames: Object.keys(ins) };
    const json = await bridge.formatJSON(JSON.stringify(res.data));
    const r = P.outputRange(yang[0], json, 'json', ctx);
    assert.equal(at(json, r), '"testing"');
    assert.equal(r.exact, true);
    const yaml = await bridge.formatYAML(JSON.stringify(res.data));
    assert.equal(at(yaml, P.outputRange(yang[0], yaml, 'yaml', ctx)), 'testing');
    // The template's group line, for a row with nowhere else to go.
    assert.equal(P.templateGroupLine(template, yang[0].group), 1);
});

test('real engine: the example library\'s stale approval marks the differing value in the output', async (t) => {
    const { bridge, skip } = await engine();
    if (!bridge) {
        t.skip(skip);
        return;
    }
    const lib = path.join(__dirname, '../testdata/example-library');
    const files = {};
    const walk = (d) => {
        for (const e of fs.readdirSync(d, { withFileTypes: true })) {
            const p = path.join(d, e.name);
            if (e.isDirectory()) {
                walk(p);
            } else {
                files[path.relative(lib, p).split(path.sep).join('/')] = new Uint8Array(fs.readFileSync(p));
            }
        }
    };
    walk(lib);
    const res = await bridge.engineTest(files, {});
    assert.ok(!res.error, res.error);
    const parser = res.result.parsers.find(c => c.parser.path === 'example-os/1-2-3-a/show-arp');
    const sr = parser.samples.find(x => x.sample === 'core-1');
    const ps = P.collectProblems({ compare: sr.compare });
    assert.ok(ps.length > 0 && ps.every(p => p.kind === 'diff' && p.severity === 'warning'), JSON.stringify(ps));

    // The editor's own output of that sample: the scratch pad's parse.
    const dir = path.join(lib, 'example-os/commands/show-arp');
    const template = fs.readFileSync(path.join(dir, 'templates/1.ttp'), 'utf8');
    const compiled = await bridge.compileTemplate(template);
    const out = await bridge.parseTemplate(compiled.compiledJSON || compiled, JSON.stringify({ Default_Input: fs.readFileSync(path.join(dir, 'samples/1-2-3-a/core-1.txt'), 'utf8') }), null, null, compiled.cacheKey || template, true, null);
    for (const format of ['json', 'yaml']) {
        const text = format === 'json' ? await bridge.formatJSON(JSON.stringify(out.data)) : await bridge.formatYAML(JSON.stringify(out.data));
        const marked = ps.map(p => P.diffRange(p, text, format)).filter(Boolean).map(r => at(text, r));
        assert.ok(marked.some(m => m.includes('Gi0/1')), `${format}: ${JSON.stringify(marked)} of ${JSON.stringify(ps.map(p => p.pointer))}`);
    }
});

test('outputRange: input order is the engine\'s (sorted by name), not the order given', () => {
    const sm2 = { Inputs: {
        zeta: { Lines: [{ LineNumber: 0, Matched: true, Matches: [{ StartCol: 0, EndCol: 9, GroupName: 'interface*', ResultPath: 'interface[0]', Variables: { status: { StartCol: 0, EndCol: 9 } } }] }] },
        alpha: { Lines: [{ LineNumber: 0, Matched: true, Matches: [{ StartCol: 0, EndCol: 8, GroupName: 'interface*', ResultPath: 'interface[0]', Variables: { status: { StartCol: 0, EndCol: 8 } } }] }] },
    } };
    // The engine's output: alpha's item first, then zeta's.
    const two = JSON.stringify([{ interface: [{ status: 'sideways' }] }, { interface: [{ status: 'upsidedown' }] }], null, 2);
    const r = P.outputRange({ ...prob, input: 'alpha', line: 1, column: 1 }, two, 'json', { sourceMap: sm2, inputNames: ['zeta', 'alpha'] });
    assert.equal(at(two, r), '"sideways"');
});

test('collectProblems lists the Generate panel\'s failures as errors at their sample line', () => {
    const rows = [
        { gate: 1, rule: 'unmatched-line', message: 'no match', sample: 'edge-1', input: 'Edge 1', line: 3, templateLine: 0 },
        { gate: 1, rule: 'outside-group', message: 'outside', sample: '', input: '', line: 0, templateLine: 2 },
    ];
    const got = P.collectProblems({ generate: rows });
    assert.equal(got.length, 2);
    assert.deepEqual(got.map(p => [p.severity, p.kind, p.input, p.line, p.templateLine]), [['error', 'generate', 'Edge 1', 3, undefined], ['error', 'generate', undefined, undefined, 2]]);
    assert.match(got[0].message, /^Generate: gate 1 unmatched-line: no match$/);
    assert.equal(got[0].row, rows[0]);
    assert.equal(P.problemLocation(got[0]), 'Edge 1 3');
    assert.equal(P.problemLocation(got[1]), 'template line 2');
});

test('an export warning is listed with its line, and one with no line (0) without "line 0"', () => {
    assert.equal(P.exportWarningText({ line: 4, message: 'kept' }), 'line 4: kept');
    assert.equal(P.exportWarningText({ line: 0, message: 'the template text can\'t be read as XML' }), 'the template text can\'t be read as XML');
});
