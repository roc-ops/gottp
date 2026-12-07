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
    for (const bad of ['a,b', 'a"b', '<x>', 'a>b', 'a/b']) {
        assert.equal(I.validateInputName(bad, ex), 'Name can\'t contain , " < > or /');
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

// ---- Task 4.2: routing on the real engine --------------------------------

const P = require('../js/problems.js');
const { engine } = require('./engine.js');

test('real engine: named inputs route with input=, and a YANG marker lands on its own input\'s record', async (t) => {
    const { bridge, skip } = await engine();
    if (!bridge) {
        t.skip(skip);
        return;
    }
    const template = [
        '<group name="device" input="system">',
        'hostname {{ hostname }}',
        '</group>',
        '<group name="arp*" input="arp">',
        'Internet  {{ ip }}  {{ age }}  {{ mac }}  ARPA  {{ interface }}',
        '</group>',
        '<group name="interface*" yang="m:interfaces/interface">',
        '{{ name | re("Gi\\\\S+") }} {{ ip | IP }} {{ status | WORD }}',
        '</group>',
    ].join('\n');
    const schema = 'module m { namespace "urn:example:m"; prefix m; container interfaces { list interface { key name; '
        + 'leaf name { type string; } leaf ip { type string; } leaf status { type enumeration { enum up; enum down; } } } } }';
    const ins = {
        system: 'hostname edge-1.example.net\n',
        arp: 'Internet  198.51.100.7  0  0050.56a3.0001  ARPA  Gi0/1\n',
        Default_Input: 'Gi0/1 192.0.2.1 up\nGi0/2 192.0.2.2 testing\n',
        empty: 'nothing here\n',
        other: 'Gi0/9 203.0.113.9 sideways\n',
    };
    const compiled = await bridge.compileTemplate(template);
    const cj = compiled.compiledJSON || compiled;
    const res = await bridge.parseTemplate(cj, JSON.stringify(ins), null,
        JSON.stringify({ Modules: { m: schema } }), compiled.cacheKey || template, true, null);

    // One item per input, in the engine's order: input= names, then the rest sorted.
    const order = I.engineInputOrder(cj, Object.keys(ins));
    assert.deepEqual(order, ['system', 'arp', 'Default_Input', 'empty', 'other']);
    assert.ok(Array.isArray(res.data) && res.data.length === 5, JSON.stringify(res.data));
    assert.equal(res.data[order.indexOf('system')].device.hostname, 'edge-1.example.net');
    assert.equal(res.data[order.indexOf('arp')].arp[0].ip, '198.51.100.7');
    assert.deepEqual(res.data[order.indexOf('empty')], {});
    assert.equal(res.data[order.indexOf('other')].interface[0].status, 'sideways');
    assert.deepEqual(Object.keys(res.sourceMap.Inputs).sort(), Object.keys(ins).sort());

    const yang = P.collectProblems({ validationResults: res.validationResults, sourceMap: res.sourceMap, inputs: ins })
        .filter(p => p.kind === 'yang');
    assert.deepEqual(yang.map(p => [p.input, p.line, p.column]).sort(), [['Default_Input', 2, 17], ['other', 1, 19]]);

    const json = await bridge.formatJSON(JSON.stringify(res.data));
    const at = (r) => json.split('\n')[r.line - 1].slice(r.startColumn - 1, r.endColumn - 1);
    const ctx = { sourceMap: res.sourceMap, inputNames: Object.keys(ins), inputOrder: order };
    assert.equal(at(P.outputRange(yang.find(p => p.input === 'other'), json, 'json', ctx)), '"sideways"');
    assert.equal(at(P.outputRange(yang.find(p => p.input === 'Default_Input'), json, 'json', ctx)), '"testing"');

    // Output item -> input, for the hover across tabs.
    const items = require('../js/result-path.js').scanJSONIndex(json).itemStarts.length;
    assert.equal(I.inputAtOutputItem(order, 4, items, !!res.sourceMap.TemplateNames), 'other');
});

test('real engine: the Multiple inputs example gives device and both arp records', async (t) => {
    const { bridge, skip } = await engine();
    if (!bridge) {
        t.skip(skip);
        return;
    }
    const fs = require('node:fs');
    const path = require('node:path');
    const src = fs.readFileSync(path.join(__dirname, '../js/examples.js'), 'utf8');
    const ex = new Function(`${src}\nreturn TTP_EXAMPLES;`)().multi_input;
    assert.deepEqual(Object.keys(ex.inputs), ['system', 'arp']);
    const c = await bridge.compileTemplate(ex.template);
    const res = await bridge.parseTemplate(c.compiledJSON || c, JSON.stringify(ex.inputs), null, null, c.cacheKey || ex.template, true, null);
    assert.deepEqual(res.data.map(Object.keys), [['device'], ['arp']]);
    assert.equal(res.data[0].device.hostname, 'edge-1.example.net');
    assert.deepEqual(res.data[1].arp.map(r => r.ip), ['198.51.100.7', '198.51.100.8']);
});

// ---- Final review fixes ----------------------------------------------------

test('validateInputName refuses __proto__, which a plain object can\'t hold as a key', () => {
    assert.equal(I.validateInputName('__proto__', ['Default_Input']), 'Name can\'t be __proto__');
    assert.notEqual(I.validateInputName('proto', ['Default_Input']), 'Name can\'t be __proto__');
});

test('onOutputValue: only a key or value under the pointer, not brackets or blanks', () => {
    const line = '    "ip": "198.51.100.8",';
    assert.equal(I.onOutputValue(line, line.indexOf('198') + 1), true);
    assert.equal(I.onOutputValue(line, line.indexOf('"ip"') + 2), true);
    assert.equal(I.onOutputValue(line, 1), false); // indent
    assert.equal(I.onOutputValue(line, line.indexOf(':') + 1), false);
    assert.equal(I.onOutputValue(line, line.length + 1), false); // past the end
    assert.equal(I.onOutputValue('  },', 3), false);
    assert.equal(I.onOutputValue('  [', 3), false);
    assert.equal(I.onOutputValue('', 1), false);
    assert.equal(I.onOutputValue('      "age": 4,', 14), true);
});
