// Tests for the editor's multi-input pieces with no engine (#477 slice
// 7): the Add sample set and New parser requests and their validation
// (library-steps.js), the scratch pad's "Save as parser" proposal, the
// Input pane's capture tabs and set picker (inputs.js InputTabs on a fake
// DOM and Monaco), and a capture's failures and guard findings in
// Problems (problems.js). Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const steps = require('../js/library-steps.js');
const dialogs = require('../js/library-dialogs.js');
const problems = require('../js/problems.js');
const inputs = require('../js/inputs.js');

const NAMES = ['interfaces', 'version'];
const IFACES = 'Gi0/0 192.0.2.1 up\r\n';
const VERSION = 'Example OS Software, Version 1.2(3)A\n';

function setForm(over = {}) {
    return Object.assign({ name: 'edge-3', captures: { interfaces: IFACES, version: VERSION }, expectEmpty: [], how: 'unknown', versionInput: '', version: '', evidence: null }, over);
}

test('setOptions: a set is every declared input\'s capture as given, byte for byte', () => {
    assert.deepEqual(steps.setOptions(setForm(), [], NAMES).options, {
        name: 'edge-3', inputs: { interfaces: IFACES, version: VERSION }, expect_empty_inputs: [], software_version: 'unknown', version_source: 'unknown',
    });
    // The version from a capture: the parser's version, no evidence file.
    assert.deepEqual(steps.setOptions(setForm({ how: 'input', versionInput: 'version', version: '1.2(3)A' }), [], NAMES).options, {
        name: 'edge-3', inputs: { interfaces: IFACES, version: VERSION }, expect_empty_inputs: [], software_version: '1.2(3)A', version_source: 'input', version_input: 'version',
    });
    // An empty capture listed under expect empty.
    const r = steps.setOptions(setForm({ captures: { interfaces: '', version: VERSION }, expectEmpty: ['interfaces'] }), [], NAMES);
    assert.deepEqual(r.options.inputs, { interfaces: '', version: VERSION });
    assert.deepEqual(r.options.expect_empty_inputs, ['interfaces']);
    // Evidence and asserted, as for a single sample.
    assert.equal(steps.setOptions(setForm({ how: 'asserted', version: '1.2(3)A' }), [], NAMES).options.version_source, 'asserted');
    assert.equal(steps.setOptions(setForm({ how: 'evidence', version: '1.2(3)A', evidence: VERSION }), [], NAMES).options.evidence, VERSION);
    assert.deepEqual(steps.addSetRequest('p/v/x', setForm(), [], NAMES).options.parser, 'p/v/x');
});

test('setOptions refuses what gottp sample add --input refuses', () => {
    const cases = [
        [setForm({ name: '' }), /A sample set needs a name/],
        [setForm({ name: 'Edge 3' }), /must start with a lowercase letter/],
        [setForm({ name: 'edge-1' }), /already has a sample set edge-1/, ['edge-1']],
        [setForm({ captures: { interfaces: '  \n', version: VERSION } }), /The interfaces capture is empty: .*expect empty/],
        [setForm({ captures: { version: VERSION } }), /The interfaces capture is empty/],
        [setForm({ captures: { interfaces: 'a\u0000b', version: VERSION } }), /The interfaces capture holds a NUL byte/],
        [setForm({ expectEmpty: ['nope'] }), /"nope" is not one of the parser's inputs \(interfaces, version\)/],
        [setForm({ how: 'input', versionInput: '' }), /Choose the input whose capture shows the software version/],
        [setForm({ how: 'input', versionInput: 'interfaces', captures: { interfaces: '', version: VERSION }, expectEmpty: ['interfaces'] }), /The interfaces capture is empty, so it can't show the software version/],
        [setForm({ how: 'input', versionInput: 'version', evidence: 'x' }), /give no evidence file too/],
        [setForm({ how: 'asserted' }), /give the version too/],
        [setForm({ how: '', version: '9.0' }), /Say how software version 9\.0 is known/],
    ];
    for (const [form, want, existing] of cases) {
        const r = steps.setOptions(form, existing || [], NAMES);
        assert.match(r.error || '', want, JSON.stringify(form));
        assert.equal(r.options, undefined);
    }
    assert.match(steps.addSetRequest('', setForm(), [], NAMES).error, /Open a parser/);
});

function multiForm(over = {}) {
    return Object.assign({
        kind: 'multi', platform: 'Example OS', version: '1.2(3)A', name: 'interfaces with version',
        template: '<group name="i*" input="interfaces">\n{{ name }}\n</group>\n',
        inputs: [{ name: 'interfaces', command: 'show interfaces brief', text: '', expectEmpty: false }, { name: 'version', command: 'show version', text: '', expectEmpty: false }],
        sample: { name: '', how: 'unknown', versionInput: '', evidence: null },
    }, over);
}

test('New parser (multi-input): the name and Inputs rows, and a first set from the rows\' captures', () => {
    assert.deepEqual(steps.newParserRequest(multiForm()).options, {
        platform: 'Example OS', software_version: '1.2(3)A', name: 'interfaces with version',
        inputs: { interfaces: 'show interfaces brief', version: 'show version' }, template: '<group name="i*" input="interfaces">\n{{ name }}\n</group>\n',
    });
    const f = multiForm({ sample: { name: 'lab-1', how: 'input', versionInput: 'version', evidence: null } });
    f.inputs[0].text = IFACES;
    f.inputs[1].text = VERSION;
    assert.deepEqual(steps.newParserRequest(f).options.sample, {
        name: 'lab-1', inputs: { interfaces: IFACES, version: VERSION }, expect_empty_inputs: [], software_version: '1.2(3)A', version_source: 'input', version_input: 'version',
    });
    // A single-command form is unchanged.
    assert.deepEqual(steps.newParserRequest({ platform: 'P', version: '1', command: 'show x', template: 'x\n' }).options, { platform: 'P', software_version: '1', command: 'show x', template: 'x\n' });
});

test('New parser (multi-input) refuses what gottp parser new refuses', () => {
    const rows = (...r) => r.map(([name, command]) => ({ name, command, text: '', expectEmpty: false }));
    const cases = [
        [{ name: '' }, /needs a name that says what it joins/],
        [{ inputs: rows(['interfaces', 'show interfaces brief']) }, /at least 2 commands/],
        [{ inputs: rows(['', 'show a'], ['b', 'show b']) }, /Inputs row 1 needs an input name/],
        [{ inputs: rows(['Interfaces', 'show a'], ['b', 'show b']) }, /Input name "Interfaces" must start with a lowercase letter/],
        [{ inputs: rows(['a', 'show a'], ['a', 'show b']) }, /Input a is given twice/],
        [{ inputs: rows(['a', ''], ['b', 'show b']) }, /Input a needs its full command/],
        [{ inputs: rows(['a', 'Show  Version'], ['b', 'show version']) }, /Inputs a and b have one command once cleaned \(show-version\)/],
        [{ name: 'Show Version' }, /cleans to show-version, the cleaned form of input version's command "show version"/],
        [{ name: '!!' }, /no letter or digit/],
        [{ template: ' \n' }, /needs a template/],
        [{ sample: { name: 'lab-1', how: 'unknown' } }, /First sample set: The interfaces capture is empty/],
    ];
    for (const [over, want] of cases) {
        const r = steps.newParserRequest(multiForm(over));
        assert.match(r.error || '', want, JSON.stringify(over));
    }
});

test('scratchProposal: one tab is a single-command parser; several are inputs named from the tabs, the template renamed to match', () => {
    assert.deepEqual(steps.scratchProposal({ template: 'T', inputs: { Default_Input: 'x\n' } }), { kind: 'single', template: 'T', text: 'x\n' });
    const p = steps.scratchProposal({
        template: '<group name="a" input="Default_Input">\n{{ x }}\n</group>\n<group name="b" input=\'input_2, other\'>\n{{ y }}\n</group>\n<group name="c" input="Default_Input2">\n{{ z }}\n</group>\n',
        inputs: { Default_Input: 'one\n', input_2: 'two\n', 'My Tab': 'three\n', 'my-tab': 'four\n' },
    });
    assert.equal(p.kind, 'multi');
    assert.deepEqual(p.inputs.map(i => [i.tab, i.name, i.command, i.text]), [
        ['Default_Input', 'default_input', '', 'one\n'], ['input_2', 'input_2', '', 'two\n'], ['My Tab', 'my-tab', '', 'three\n'], ['my-tab', 'my-tab-2', '', 'four\n'],
    ]);
    assert.deepEqual(p.renamed, [['Default_Input', 'default_input'], ['My Tab', 'my-tab'], ['my-tab', 'my-tab-2']]);
    // Whole names only: Default_Input2 isn't Default_Input.
    assert.match(p.template, /input="default_input"/);
    assert.match(p.template, /input='input_2, other'/);
    assert.match(p.template, /input="Default_Input2"/);
    assert.equal(steps.proposeInputName('__Show Version!'), 'show-version-');
    assert.equal(steps.proposeInputName('...'), '');
});

test('renameTemplateInputs rewrites only input= attributes, never data-input= or another name ending in input; a suffixed proposed name fits the limit', () => {
    const t = '<group name="a" data-input="My Tab" input="My Tab">\n{{ x }}\n</group>\n<group name="b" myinput="My Tab">\n{{ y }}\n</group>\n';
    const out = steps.renameTemplateInputs(t, [['My Tab', 'my-tab']]);
    assert.match(out, / data-input="My Tab" input="my-tab"/);
    assert.match(out, /myinput="My Tab"/);
    // A tab name at the limit, twice: the -2 name still fits it.
    const long = 'a'.repeat(250);
    const p = steps.scratchProposal({ template: '', inputs: { [long]: 'one\n', [long.toUpperCase()]: 'two\n' } });
    for (const i of p.inputs) {
        assert.ok(new TextEncoder().encode(i.name).length <= 200, `${i.name.length} bytes`);
    }
    assert.notEqual(p.inputs[0].name, p.inputs[1].name);
    assert.match(p.inputs[1].name, /-2$/);
});

test('the capture of a multi-input parser can be anonymized from a guard finding, and its failures name it in Problems', () => {
    const cap = { file: 'p/v/x/samples/edge-1/interfaces.txt', line: 1, column: 7, kind: 'ipv4', preview: '192.0.x.x' };
    assert.equal(dialogs.canAnonymize(cap), true);
    assert.equal(dialogs.anonymizePath(cap), cap.file);
    assert.equal(dialogs.canAnonymize({ file: 'p/v/x/samples/edge-1/deeper/interfaces.txt', line: 1 }), false);
    const rows = problems.collectProblems({ guard: { findings: [cap], input: 'interfaces' } });
    assert.deepEqual(rows[0].actions, ['accept', 'anonymize']);
    // A library failure seen in one capture names that capture; one with
    // no input keeps the open sample's name (a single-command parser).
    const lib = problems.collectProblems({ library: { failures: [{ rule: 'unmatched-line', message: 'm', input: 'version', lines: [3] }, { rule: 'compile', message: 'c', template_line: 2 }], warnings: [], input: 'edge-1' } });
    assert.equal(lib.find(p => p.message.startsWith('unmatched-line')).input, 'version');
    assert.equal(lib.find(p => p.message.startsWith('unmatched-line')).line, 3);
    assert.equal(lib.find(p => p.message.startsWith('compile')).line, undefined);
    assert.equal(lib.find(p => p.message.startsWith('compile')).templateLine, 2);
    const single = problems.collectProblems({ library: { failures: [{ rule: 'unmatched-line', message: 'm', lines: [2] }], warnings: [], input: 'core-1' } });
    assert.equal(single[0].input, 'core-1');
});

// ---- InputTabs on a fake DOM ------------------------------------------------

class Node {
    constructor(tag) {
        this.tagName = tag.toUpperCase();
        this.children = [];
        this.listeners = {};
        this.attrs = {};
        this.dataset = {};
        this.className = '';
        this.textContent = '';
        this.value = '';
        const cls = new Set();
        this.classList = { toggle: (c, on) => (on ? cls.add(c) : cls.delete(c)), contains: c => cls.has(c) };
    }
    setAttribute(k, v) {
        this.attrs[k] = v;
    }
    addEventListener(t, fn) {
        this.listeners[t] = fn;
    }
    append(...k) {
        this.children.push(...k);
    }
    replaceChildren(...k) {
        this.children = k;
    }
    querySelector() {
        return null;
    }
    all() {
        return [this, ...this.children.flatMap(c => c.all())];
    }
}

function tabsEnv() {
    global.document = { createElement: t => new Node(t), body: new Node('body'), addEventListener() {}, removeEventListener() {} };
    let n = 0;
    const model = text => ({ id: ++n, text, getValue() { return this.text; }, dispose() {}, isDisposed: () => false });
    global.monaco = { editor: { createModel: model } };
    const editor = { model: null, setModel(m) { this.model = m; }, saveViewState: () => null, restoreViewState() {} };
    const container = new Node('div');
    const tabs = new inputs.InputTabs({ container, editor });
    return { tabs, container, editor };
}

test('InputTabs capture mode: a set picker, then one tab per capture; the active key is the shown capture', (t) => {
    t.after(() => {
        delete global.document;
        delete global.monaco;
    });
    const { tabs, container, editor } = tabsEnv();
    tabs.setInputs({ a: 'x', b: 'y' });
    const scratchModel = editor.model;
    const picked = [];
    const shown = [];
    tabs.onAddSample = () => picked.push('+');
    tabs.showCaptures([{ name: 'edge-1', mark: '✓' }, { name: 'edge-2', mark: '○' }], 'edge-1', s => picked.push(s),
        [{ name: 'interfaces', mark: '' }, { name: 'version', mark: '' }], 'interfaces', c => shown.push(c));
    assert.equal(tabs.isSampleMode(), true);
    assert.equal(tabs.isCaptureMode(), true);
    assert.notEqual(editor.model, scratchModel, 'the shared library model is shown');
    assert.equal(tabs.activeKey(), 'interfaces');
    assert.equal(tabs.activeName(), 'interfaces');
    assert.equal(tabs.modelOf('interfaces'), editor.model);
    assert.equal(tabs.modelOf('version'), null);
    assert.equal(tabs.hasTab('version'), true);
    assert.equal(tabs.hasTab('a'), false);
    const kids = container.children;
    assert.equal(kids[0].tagName, 'SELECT');
    assert.deepEqual(kids[0].children.map(o => o.textContent), ['✓ edge-1', '○ edge-2']);
    assert.equal(kids[0].value, 'edge-1');
    assert.deepEqual(kids.filter(k => k.className.split(' ')[0] === 'input-tab').map(k => k.dataset.name), ['interfaces', 'version']);
    assert.ok(container.classList.contains('capture-tabs'));
    const plus = kids.at(-1);
    assert.equal(plus.title, 'Add sample set');
    plus.listeners.click();
    // The picker opens a set; a tab shows a capture.
    kids[0].value = 'edge-2';
    kids[0].listeners.change();
    tabs.select('version');
    tabs.select('interfaces'); // already shown: nothing
    tabs.select('nope');
    assert.deepEqual(picked, ['+', 'edge-2']);
    assert.deepEqual(shown, ['version']);
    tabs.markCapture('version');
    tabs.setCaptureMarks({ interfaces: '✗', version: '✓' });
    const labels = container.children.filter(k => k.className.split(' ')[0] === 'input-tab').map(k => k.children[0].children[0].textContent);
    assert.deepEqual(labels, ['✗ interfaces', '✓ version']);
    assert.equal(tabs.activeKey(), 'version');
    // A single-command parser's samples: no picker, no captures.
    tabs.showSamples([{ name: 'core-1', mark: '' }], 'core-1', () => {});
    assert.equal(tabs.isCaptureMode(), false);
    assert.equal(tabs.activeKey(), inputs.DEFAULT_INPUT);
    assert.equal(container.children[0].tagName, 'DIV');
    // Back to the scratch pad: its inputs and model.
    tabs.showCaptures([], null, null, [{ name: 'a', mark: '' }], 'a', null);
    tabs.showScratch();
    assert.equal(tabs.isCaptureMode(), false);
    assert.equal(editor.model, scratchModel);
    assert.equal(tabs.hasTab('a'), true);
});
