// Tests for editor/js/shell.js. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const S = require('../js/shell.js');

test('panelMode floats at 1200 px and below', () => {
    assert.equal(S.panelMode(1200), 'float');
    assert.equal(S.panelMode(1201), 'push');
    assert.equal(S.panelMode(1000), 'float');
});
test('clampPanelWidth keeps the panel between 220 px and the lesser of 560 px and 45% of the viewport', () => {
    assert.equal(S.clampPanelWidth(100, 1600), 220);
    assert.equal(S.clampPanelWidth(900, 1600), 560);
    assert.equal(S.clampPanelWidth(500, 1000), 450);
    assert.equal(S.clampPanelWidth(300, 300), 220);
});
test('clampPanelWidth treats a non-finite width as the default', () => {
    assert.equal(S.clampPanelWidth(NaN, 1600), 300);
    assert.equal(S.clampPanelWidth(undefined, 1600), 300);
});
test('breadcrumbOf', () => {
    assert.deepEqual(S.breadcrumbOf(null), ['Scratch pad']);
    assert.deepEqual(S.breadcrumbOf({ library: 'example-parsers', platform: 'Example OS', version: '1.2(3)A', command: 'show arp', sample: 'core-1' }),
        ['example-parsers', 'Example OS 1.2(3)A', 'show arp', 'core-1']);
    assert.deepEqual(S.breadcrumbOf({ library: '', platform: 'Example OS', version: '1.2(3)A', command: '', sample: null }),
        ['(unnamed library)', 'Example OS 1.2(3)A']);
    assert.deepEqual(S.breadcrumbOf({ library: 'lib', platform: null, version: null, command: null, sample: null }), ['lib']);
});
test('filterCommands ranks prefix matches first and needs every word', () => {
    const cmds = [{ id: 'a', title: 'Save workspace…' }, { id: 'b', title: 'Load workspace…' }, { id: 'c', title: 'Save parser' }];
    assert.deepEqual(S.filterCommands(cmds, 'save').map(c => c.id), ['a', 'c']);
    assert.deepEqual(S.filterCommands(cmds, 'work').map(c => c.id), ['a', 'b']);
    assert.deepEqual(S.filterCommands(cmds, 'WORK load').map(c => c.id), ['b']);
    assert.deepEqual(S.filterCommands(cmds, '').map(c => c.id), ['a', 'b', 'c']);
    assert.deepEqual(S.filterCommands(cmds, '  ').map(c => c.id), ['a', 'b', 'c']);
    assert.deepEqual(S.filterCommands(cmds, 'parser save').map(c => c.id), ['c']);
    assert.deepEqual(S.filterCommands([{ id: 'x', title: 'Reset layout' }, { id: 'y', title: 'Layout reset' }], 'layout').map(c => c.id), ['y', 'x']);
});
test('readEditorOptions: source maps default on; old stored false is ignored once', () => {
    assert.equal(S.readEditorOptions(null).sourceMapsEnabled, true);
    assert.equal(S.readEditorOptions('{bad').sourceMapsEnabled, true);
    assert.equal(S.readEditorOptions('{"sourceMapsEnabled":false}').sourceMapsEnabled, true);
    assert.equal(S.readEditorOptions('{"v":2,"sourceMapsEnabled":false}').sourceMapsEnabled, false);
    assert.deepEqual(S.readEditorOptions('{"v":2,"sourceMapsEnabled":true,"sourceMapColors":{"a":{"color":"#007acc","opacity":20}}}').sourceMapColors, { a: { color: '#007acc', opacity: 20 } });
    assert.equal(S.readEditorOptions('null').sourceMapsEnabled, true);
    assert.equal(S.readEditorOptions('{"v":2,"sourceMapColors":[1]}').sourceMapColors, undefined);
    assert.equal(S.OPTIONS_VERSION, 4);
    // v2 options still keep their source-map choice, and say which version they are.
    assert.equal(S.readEditorOptions('{"v":3,"sourceMapsEnabled":false}').sourceMapsEnabled, false);
    assert.equal(S.readEditorOptions('{"v":2,"sourceMapsEnabled":false}').version, 2);
    assert.equal(S.readEditorOptions('{"v":3}').version, 3);
    assert.equal(S.readEditorOptions('{"sourceMapsEnabled":false}').version, 0);
    assert.equal(S.readEditorOptions(null).version, 0);
});
test('readEditorOptions keeps only well-formed colours', () => {
    const o = S.readEditorOptions('{"v":2,"sourceMapColors":{"matchedGutter":null,"groupHighlight":{"color":"#ffa500","opacity":15},"x":{"color":"red","opacity":1},"y":{"color":"#00ff00","opacity":"9"}}}');
    assert.deepEqual(o.sourceMapColors, { groupHighlight: { color: '#ffa500', opacity: 15 } });
    assert.equal(S.readEditorOptions('{"v":2,"sourceMapColors":{"matchedGutter":7}}').sourceMapColors, undefined);
});

test('fileOptionsVersion reads a config or workspace file\'s options version (#571)', () => {
    assert.equal(S.fileOptionsVersion({ optionsVersion: 3, version: '1.0' }), 3);
    assert.equal(S.fileOptionsVersion({ version: '1.0' }), 0);
    assert.equal(S.fileOptionsVersion({ optionsVersion: '3' }), 0);
    assert.equal(S.fileOptionsVersion(null), 0);
});

test('readEditorOptions reads the theme and the per-theme colours (v4, #573)', () => {
    assert.equal(S.readEditorOptions(null).theme, 'system');
    assert.equal(S.readEditorOptions('{"v":4,"theme":"light"}').theme, 'light');
    assert.equal(S.readEditorOptions('{"v":4,"theme":"neon"}').theme, 'system');
    const o = S.readEditorOptions('{"v":4,"sourceMapColorsByTheme":{"dark":{"a":{"color":"#000000","opacity":1}},"light":{}}}');
    assert.deepEqual(o.sourceMapColorsByTheme, { dark: { a: { color: '#000000', opacity: 1 } }, light: {} });
    assert.equal(S.readEditorOptions('{"v":4,"sourceMapColorsByTheme":[1]}').sourceMapColorsByTheme, undefined);
    // A v3 save keeps its sourceMapColors for the migration to dark.
    assert.deepEqual(S.readEditorOptions('{"v":3,"sourceMapColors":{"a":{"color":"#000000","opacity":1}}}').sourceMapColors, { a: { color: '#000000', opacity: 1 } });
});

test('readEditorOptions reads "Explain generated templates" (#562): on unless saved off', () => {
    assert.equal(S.readEditorOptions(null).explainTemplates, true);
    assert.equal(S.readEditorOptions('{bad').explainTemplates, true);
    // Saves from before #562 never wrote it: on, at any version.
    assert.equal(S.readEditorOptions('{"v":4,"theme":"light"}').explainTemplates, true);
    assert.equal(S.readEditorOptions('{"v":4,"explainTemplates":false}').explainTemplates, false);
    assert.equal(S.readEditorOptions('{"v":4,"explainTemplates":true}').explainTemplates, true);
    assert.equal(S.readEditorOptions('{"v":4,"explainTemplates":"no"}').explainTemplates, true);
    // No version bump: the key is new, so no older save holds a stale value.
    assert.equal(S.OPTIONS_VERSION, 4);
});

test('readEditorOptions: the dismissed same-command hints (#567), strings only, none by default', () => {
    assert.deepEqual(S.readEditorOptions(null).dismissedInputHints, []);
    assert.deepEqual(S.readEditorOptions('{"v":4}').dismissedInputHints, []);
    assert.deepEqual(S.readEditorOptions('{"v":4,"dismissedInputHints":"x"}').dismissedInputHints, []);
    assert.deepEqual(S.readEditorOptions('{"v":4,"dismissedInputHints":["[\\"a\\",\\"b\\"]",3,null]}').dismissedInputHints, ['["a","b"]']);
});

test('readEditorOptions reads Browser agents (WebMCP, #609): off unless saved on', () => {
    assert.equal(S.readEditorOptions(null).webmcp, false);
    assert.equal(S.readEditorOptions('{bad').webmcp, false);
    assert.equal(S.readEditorOptions('{"v":4,"theme":"light"}').webmcp, false);
    assert.equal(S.readEditorOptions('{"v":4,"webmcp":"yes"}').webmcp, false);
    assert.equal(S.readEditorOptions('{"v":4,"webmcp":true}').webmcp, true);
    assert.equal(S.readEditorOptions('{"v":4,"webmcp":false}').webmcp, false);
});
