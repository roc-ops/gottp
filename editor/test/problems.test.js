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
