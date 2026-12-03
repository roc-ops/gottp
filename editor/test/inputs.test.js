// Tests for editor/js/inputs.js: named inputs (naming, rename, duplicate,
// delete, saved maps) and how the engine orders them. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const I = require('../js/inputs.js');

// ---- Task 4.1: helpers ---------------------------------------------------

test('validateInputName', () => {
    const ex = ['Default_Input', 'arp'];
    assert.equal(I.validateInputName('system', ex), null);
    assert.equal(I.validateInputName('   ', ex), 'Name is empty');
    assert.equal(I.validateInputName('', ex), 'Name is empty');
    assert.equal(I.validateInputName(' sys', ex), 'Name has leading or trailing spaces');
    for (const bad of ['a,b', 'a"b', '<x>', 'a>b']) {
        assert.equal(I.validateInputName(bad, ex), 'Name can\'t contain , " < or >');
    }
    assert.equal(I.validateInputName('arp', ex), 'An input named arp already exists');
    assert.equal(I.validateInputName('arp', ex, 'arp'), null);
    assert.equal(I.validateInputName('ARP', ex), null);
    assert.equal(I.validateInputName(null, ex), 'Name is empty');
});

test('nextInputName, renameInput keeps order, duplicateInput, deleteInput', () => {
    assert.equal(I.nextInputName(['Default_Input']), 'input_2');
    assert.equal(I.nextInputName(['Default_Input', 'input_2']), 'input_3');
    assert.equal(I.nextInputName(['input_3']), 'input_2');
    assert.deepEqual(Object.keys(I.renameInput({ a: '1', b: '2', c: '3' }, 'b', 'x')), ['a', 'x', 'c']);
    assert.equal(I.renameInput({ a: '1', b: '2' }, 'b', 'x').x, '2');
    const d = I.duplicateInput({ a: '1', a_copy: '', b: '2' }, 'a');
    assert.equal(d.name, 'a_copy2');
    assert.deepEqual(Object.keys(d.inputs), ['a', 'a_copy2', 'a_copy', 'b']);
    assert.equal(d.inputs.a_copy2, '1');
    assert.deepEqual(I.deleteInput({ a: '1', b: '2' }, 'a'), { b: '2' });
    assert.throws(() => I.deleteInput({ a: '1' }, 'a'), /last input/);
});

test('normalizeSavedInputs opens old saves unchanged and repairs garbage', () => {
    assert.deepEqual(I.normalizeSavedInputs({ Default_Input: 'x' }), { Default_Input: 'x' });
    assert.deepEqual(I.normalizeSavedInputs({ system: 'a', arp: 'b' }), { system: 'a', arp: 'b' });
    assert.deepEqual(Object.keys(I.normalizeSavedInputs({ system: 'a', arp: 'b' })), ['system', 'arp']);
    assert.deepEqual(I.normalizeSavedInputs({ Default_Input: null, '': 'z', n: 5 }), { Default_Input: '' });
    for (const raw of [undefined, null, 'x', [], {}, 42]) {
        assert.deepEqual(I.normalizeSavedInputs(raw), { Default_Input: '' });
    }
});

test('templateMentionsInput reads comma lists', () => {
    assert.equal(I.templateMentionsInput('<group name="a" input="system, arp">', 'arp'), true);
    assert.equal(I.templateMentionsInput("<group input='arpx'>", 'arp'), false);
    assert.equal(I.templateMentionsInput("<group input='arp'>", 'arp'), true);
    assert.equal(I.templateMentionsInput('<group name="arp">', 'arp'), false);
    assert.equal(I.templateMentionsInput('', 'arp'), false);
    assert.equal(I.templateMentionsInput(null, 'arp'), false);
});

test('inputAtOutputItem', () => {
    assert.equal(I.inputAtOutputItem(['a', 'b'], 1, 2, false), 'b');
    assert.equal(I.inputAtOutputItem(['a', 'b'], 1, 3, false), null);
    assert.equal(I.inputAtOutputItem(['a', 'b'], 1, 2, true), null);
    assert.equal(I.inputAtOutputItem(['a', 'b'], null, 2, false), null);
    assert.equal(I.inputAtOutputItem(['a', 'b'], 5, 2, false), null);
});

// The engine (internal/compiled/orchestrator.go, collectDatums) parses the
// <input> tags' names first, then the names in top-level groups' input=, in
// group order, then the other passed inputs sorted by name (Go byte order).
test('engineInputOrder follows collectDatums', () => {
    const compiled = {
        Inputs: [{ Name: 'tagged', Load: 'text', Data: '\nhostname x\n' }],
        Groups: [{ Name: 'device', Input: 'system, arp' }, { Name: 'x', Input: '' }, { Name: 'n', Input: 'missing', IsNested: true }],
    };
    assert.deepEqual(I.engineInputOrder(compiled, ['zeta', 'arp', 'Default_Input', 'system', 'alpha', 'tagged']),
        ['tagged', 'system', 'arp', 'Default_Input', 'alpha', 'zeta']);
    // A tag with load="text" data gives its own datum even when not passed.
    assert.deepEqual(I.engineInputOrder(compiled, ['b', 'a']), ['tagged', 'a', 'b']);
    // A group's input= name that isn't passed gives no datum.
    assert.deepEqual(I.engineInputOrder({ Groups: [{ Input: 'nope,b' }] }, ['a', 'b']), ['b', 'a']);
    // No compiled template (or garbage): sorted by name.
    for (const c of [null, undefined, 'x', {}, { Groups: 'no' }]) {
        assert.deepEqual(I.engineInputOrder(c, ['b', 'Default_Input', 'a']), ['Default_Input', 'a', 'b']);
    }
    // The compiled template as the engine's JSON text.
    assert.deepEqual(I.engineInputOrder(JSON.stringify({ Groups: [{ Input: 'b' }] }), ['a', 'b']), ['b', 'a']);
    assert.deepEqual(I.engineInputOrder('{bad json', ['b', 'a']), ['a', 'b']);
});

test('compareNames is Go\'s byte order', () => {
    assert.deepEqual(['b', 'B', 'a', '_', 'Z'].sort(I.compareNames), ['B', 'Z', '_', 'a', 'b']);
    // U+FF21 (3 UTF-8 bytes) sorts before U+1F600 (4 bytes, a surrogate pair in JS).
    assert.deepEqual(['\u{1F600}', 'Ａ'].sort(I.compareNames), ['Ａ', '\u{1F600}']);
});
