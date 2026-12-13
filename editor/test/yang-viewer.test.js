// Tests for editor/js/yang-viewer.js, the YANG viewer (#870). Run from the
// repo root:
//   node --test editor/test/*.test.js
// The modules and goldens are internal/yang's tree fixtures: each golden is
// what `pyang -f tree` printed for the module.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const yv = require('../js/yang-viewer.js');
const { engine } = require('./engine.js');

const TREE = path.join(__dirname, '..', '..', 'internal', 'yang', 'testdata', 'tree');
const read = (n) => fs.readFileSync(path.join(TREE, n), 'utf8');
const MAIN = read('ex-tree@2025-02-01.yang');
const MODULES = {
    'ex-tree-sub@2025-02-01.yang': read('ex-tree-sub@2025-02-01.yang'),
    'ex-tree-types@2025-01-01.yang': read('ex-tree-types@2025-01-01.yang'),
};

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

// The tree a node row shows is pyang's line: flags, name, type, keys and
// features, the columns' padding aside.
function rowLines(tree) {
    const out = [];
    for (const sec of yv.sections(tree)) {
        out.push(sec.title);
        const walk = (nodes) => {
            for (const n of nodes) {
                const t = yv.nodeText(n);
                out.push([t.flags + (n.kind === 'case' ? '' : ' ') + t.name, t.type, t.keys, t.features].filter(Boolean).join(' '));
                walk(n.children || []);
            }
        };
        walk(sec.nodes);
    }
    return out;
}

function goldenLines(text) {
    return text.split('\n').filter(l => l.trim()).map(l => l.replace(/^[\s|]*/, '').replace(/\s+/g, ' ').trim());
}

test('the viewer shows the engine tree, line for line as pyang -f tree', withEngine(async (t, bridge) => {
    const r = await bridge.yangTree(MAIN, MODULES);
    assert.equal(r.text, read('ex-tree.tree'));
    assert.deepEqual(rowLines(r.tree), goldenLines(read('ex-tree.tree')));
    // Modules of the repo's tests, each with the modules of its folder.
    const repo = path.join(__dirname, '..', '..');
    for (const [file, golden] of [
        ['test/ttpsuite/testdata/pytest/yang_modules/ietf-ip@2018-02-22.yang', 'ietf-ip.tree'],
        ['parser/testdata/standard/ex-system@2024-04-01.yang', 'ex-system.tree'],
        ['test/testdata/yang/t-ifs.yang', 't-ifs.tree'],
    ]) {
        const dir = path.dirname(path.join(repo, file));
        const mods = {};
        for (const n of fs.readdirSync(dir).filter(n => n.endsWith('.yang'))) {
            mods[n] = fs.readFileSync(path.join(dir, n), 'utf8');
        }
        const ri = await bridge.yangTree(fs.readFileSync(path.join(repo, file), 'utf8'), mods);
        assert.equal(ri.text, read(golden), file);
        assert.deepEqual(rowLines(ri.tree), goldenLines(read(golden)), file);
    }
}));

test('a missing import is the engine error, naming it', withEngine(async (t, bridge) => {
    await assert.rejects(bridge.yangTree(MAIN, { 'ex-tree-sub@2025-02-01.yang': MODULES['ex-tree-sub@2025-02-01.yang'] }), /ex-tree-types/);
}));

test('the engine resolves the viewer\'s yang= paths as the check does', withEngine(async (t, bridge) => {
    const bind = path.join(__dirname, '..', '..', 'internal', 'yang', 'testdata', 'tree', 'bind');
    const mods = {};
    for (const n of ['ex-pd', 'ex-pe']) {
        mods[n] = fs.readFileSync(path.join(bind, `${n}.yang`), 'utf8');
    }
    const r = await bridge.yangBindings(['pd:dev/id', 'pa:dev.extra', 'dev/id'], mods);
    assert.deepEqual(r.bindings, { 'pd:dev/id': 'ex-pd:dev/id', 'pa:dev.extra': 'ex-pe:dev/extra' });
    assert.ok(r.errors['dev/id'], 'a path in two modules binds nothing');
    // The tree says which text each module came from.
    const tr = await bridge.yangTree(MAIN, MODULES);
    assert.equal(tr.sources['ex-tree-types'], MODULES['ex-tree-types@2025-01-01.yang']);
}));

const LEAF = (o) => Object.assign({ kind: 'leaf', config: 'rw', type: 'string' }, o);

test('nodeText follows RFC 8340', () => {
    assert.deepEqual(yv.nodeText(LEAF({ name: 'a' })), { flags: '+--rw', name: 'a?', type: 'string', keys: '', features: '' });
    assert.equal(yv.nodeText(LEAF({ name: 'a', mandatory: true })).name, 'a');
    assert.equal(yv.nodeText(LEAF({ name: 'a', key: true })).name, 'a');
    assert.equal(yv.nodeText(LEAF({ name: 'a', status: 'deprecated' })).flags, 'x--rw');
    assert.equal(yv.nodeText(LEAF({ name: 'a', status: 'obsolete' })).flags, 'o--rw');
    assert.equal(yv.nodeText(LEAF({ name: 'a', prefix: 'p' })).name, 'p:a?');
    assert.equal(yv.nodeText({ kind: 'leaf-list', config: 'ro', name: 'l', type: 'string' }).name, 'l*');
    assert.deepEqual(yv.nodeText({ kind: 'list', config: 'rw', name: 's', keys: ['a', 'b'], if_features: ['f', 'g'] }),
        { flags: '+--rw', name: 's*', type: '', keys: '[a b]', features: '{f,g}?' });
    assert.equal(yv.nodeText({ kind: 'container', config: 'rw', name: 'c', presence: 'x' }).name, 'c!');
    assert.equal(yv.nodeText({ kind: 'choice', config: 'rw', name: 'ch' }).name, '(ch)?');
    assert.equal(yv.nodeText({ kind: 'choice', config: 'rw', name: 'ch', mandatory: true }).name, '(ch)');
    assert.deepEqual(yv.nodeText({ kind: 'case', name: 'k' }), { flags: '+--:', name: '(k)', type: '', keys: '', features: '' });
});

const TREE_FIXTURE = {
    keyword: 'module',
    module: 'm',
    data: [{
        name: 'system', kind: 'container', config: 'rw', binding: 'm:system', line: 3, children: [
            { name: 'hostname', kind: 'leaf', config: 'rw', type: 'string', binding: 'm:system/hostname', line: 4, mandatory: true, description: 'The name.' },
            { name: 'server', kind: 'list', config: 'rw', keys: ['name'], binding: 'm:system/server', line: 6, children: [
                { name: 'name', kind: 'leaf', config: 'rw', type: 'string', key: true, binding: 'm:system/server/name', line: 7 },
                { name: 'weight', kind: 'leaf', config: 'rw', type: 'int32', range: '0..100', units: 'percent', default: ['1'], binding: 'm:system/server/weight', line: 8 },
            ] },
        ],
    }],
    augments: [{ target: '/o:x', nodes: [{ name: 'extra', prefix: 'm', kind: 'leaf', config: 'rw', type: 'string', line: 12 }] }],
    rpcs: [{ name: 'reset', kind: 'rpc', config: '-x', line: 14 }],
};

test('rows and sections keep the tree order', () => {
    assert.deepEqual(yv.sections(TREE_FIXTURE).map(s => s.title), ['module: m', 'augment /o:x:', 'rpcs:']);
    const rows = yv.rows(TREE_FIXTURE);
    assert.deepEqual(rows.map(r => [r.node.name, r.depth, r.parent, r.section]), [
        ['system', 0, null, 0], ['hostname', 1, 0, 0], ['server', 1, 0, 0], ['name', 2, 2, 0], ['weight', 2, 2, 0],
        ['extra', 0, null, 1], ['reset', 0, null, 2],
    ]);
    assert.deepEqual(yv.sections({ keyword: 'submodule', module: 's', belongs_to: 'm' }).map(s => s.title), ['submodule: s (belongs-to m)']);
});

test('search keeps the matches and their ancestors', () => {
    const rows = yv.rows(TREE_FIXTURE);
    const all = yv.search(rows, '');
    assert.equal(all.shown.size, rows.length);
    assert.equal(all.match.size, 0);
    const w = yv.search(rows, 'WEIGHT');
    assert.deepEqual([...w.match], [4]);
    assert.deepEqual([...w.shown].sort(), [0, 2, 4]);
    assert.deepEqual([...yv.search(rows, 'int32').match], [4], 'a type matches');
    assert.deepEqual([...yv.search(rows, 'm:system/server/name').match], [3], 'a yang= path matches');
    assert.equal(yv.search(rows, 'nothing-here').shown.size, 0);
});

test('details list only what a node has', () => {
    const d = Object.fromEntries(yv.details(TREE_FIXTURE.data[0].children[1].children[1]));
    assert.equal(d.Range, '0..100');
    assert.equal(d.Units, 'percent');
    assert.equal(d.Default, '1');
    assert.equal(d['yang= path'], 'm:system/server/weight');
    assert.equal(d['Defined at'], 'line 8');
    assert.equal(d.Mandatory, undefined);
    assert.equal(Object.fromEntries(yv.details(TREE_FIXTURE.data[0].children[0])).Mandatory, 'yes');
    assert.equal(Object.fromEntries(yv.details({ kind: 'leaf', file: 'sub', line: 3 }))['Defined at'], 'sub line 3');
});

test('templateLinks finds the bound groups and their lines', () => {
    const tpl = '<group name="interface*" yang="ex:interfaces/interface">\n{{ name }}\n<group name=\'ip\' yang=\'ex:interfaces/interface/ip\'>\n</group>\n</group>\n<group name="other">\n</group>\n<group yang="ex:interfaces/interface" name="again">\n</group>\n';
    const links = yv.templateLinks(tpl);
    assert.deepEqual([...links.keys()], ['ex:interfaces/interface', 'ex:interfaces/interface/ip']);
    assert.deepEqual(links.get('ex:interfaces/interface'), [{ line: 1, name: 'interface*' }, { line: 8, name: 'again' }]);
    assert.deepEqual(links.get('ex:interfaces/interface/ip'), [{ line: 3, name: 'ip' }]);
    assert.equal(yv.templateLinks('<group name="x" myyang="a:b">').size, 0);
    assert.equal(yv.templateLinks(null).size, 0);
});

test('details show invert-match patterns, bits, defaults and inherited when', () => {
    const d = Object.fromEntries(yv.details({
        kind: 'leaf', config: 'rw', patterns: ['[a-z]+'], invert_match_patterns: ['x.*'], bits: ['up', 'down'],
        default: ['5', '7'], when: ['../on'], inherited_when: ['../mode = "a"'],
    }));
    assert.equal(d.Pattern, '[a-z]+');
    assert.equal(d['Pattern (invert-match: must not match)'], 'x.*');
    assert.equal(d.Bits, 'up\ndown');
    assert.equal(d.Default, '5\n7');
    assert.equal(d.When, '../on');
    assert.equal(d['Inherited when'], '../mode = "a"');
    assert.equal(d.Config, 'configuration (rw)');
});

test('details mark a default and units taken from the type', () => {
    const d = Object.fromEntries(yv.details({ kind: 'leaf', config: 'rw', default: ['abc'], default_from_type: true, units: 'percent', units_from_type: true }));
    assert.equal(d['Default (from its type)'], 'abc');
    assert.equal(d['Units (from its type)'], 'percent');
    assert.equal(d.Default, undefined);
    const own = Object.fromEntries(yv.details({ kind: 'leaf', config: 'rw', default: ['5'], units: 'per-cent' }));
    assert.equal(own.Default, '5');
    assert.equal(own.Units, 'per-cent');
});

test('a keyless list keeps pyang\'s [] and the stylesheet turns off its ligature', () => {
    assert.equal(yv.nodeText({ kind: 'list', config: 'ro', name: 'entries' }).keys, '[]');
    const css = fs.readFileSync(path.join(__dirname, '..', 'css', 'main.css'), 'utf8');
    assert.match(css, /\.yv-keys \{[^}]*font-variant-ligatures: none/);
});

test('details never call a notification\'s node configuration', () => {
    // An augment-added notification's nodes print rw (as pyang does);
    // nested ones print no flags.
    assert.equal(Object.fromEntries(yv.details({ kind: 'leaf', config: 'rw' }, true)).Config, 'notification content (rw)');
    assert.equal(Object.fromEntries(yv.details({ kind: 'leaf' }, true)).Config, 'notification content');
    assert.equal(Object.fromEntries(yv.details({ kind: 'notification', config: '-n' }, true)).Config, 'notification (-n)');
});

test('templateLinks reads a <group> tag split over lines', () => {
    const tpl = 'x\n<group\n  name="ifs*"\n  yang="ex:interfaces/interface">\n</group>\n';
    const links = yv.templateLinks(tpl);
    assert.deepEqual([...links.entries()], [['ex:interfaces/interface', [{ line: 2, name: 'ifs*' }]]]);
});

// A tree with a choice, an augment into it from the module, and a second
// module, for the viewer's links.
const BIND_TREE = {
    keyword: 'module',
    module: 'm',
    data: [{
        name: 'top', kind: 'container', config: 'rw', binding: 'm:top', children: [
            { name: 'l', kind: 'leaf', config: 'rw', binding: 'm:top/l' },
            { name: 'ch', kind: 'choice', config: 'rw', children: [
                { name: 'ca', kind: 'case', children: [
                    { name: 'a', kind: 'leaf', config: 'rw', binding: 'm:top/a' },
                ] },
            ] },
            { name: 'ifs', kind: 'list', config: 'rw', binding: 'm:top/ifs', children: [
                { name: 'name', kind: 'leaf', config: 'rw', binding: 'm:top/ifs/name' },
            ] },
        ],
    }],
    augments: [{ target: '/op:other', nodes: [
        { name: 'x', prefix: 'mp', kind: 'leaf', config: 'rw', binding: 'o:other/x' },
    ] }, { target: '/op:top', nodes: [
        { name: 'l', prefix: 'mp', kind: 'leaf', config: 'rw', binding: 'o:top/l' },
    ] }],
};

test('bindLinks marks only what the engine resolved', () => {
    const links = new Map([
        ['m:top/l', [{ line: 9, name: 'b' }]],
        ['mp:top.l', [{ line: 2, name: 'a' }]],
        ['top/l', [{ line: 4, name: 'amb' }]],
        ['zz:top', [{ line: 5, name: 'z' }]],
    ]);
    // The engine's answer: top/l is ambiguous and zz unknown, so neither
    // is in it.
    const resolved = { 'm:top/l': 'm:top/l', 'mp:top.l': 'm:top/l' };
    const out = yv.bindLinks(links, resolved);
    assert.deepEqual([...out.keys()], ['m:top/l']);
    assert.deepEqual(out.get('m:top/l'), [{ line: 2, name: 'a' }, { line: 9, name: 'b' }], 'forms of one path join');
    assert.equal(yv.bindLinks(links, null).size, 0, 'no engine answer, no links');
    assert.equal(yv.bindLinks(links, { 'top/l': '' }).size, 0, 'an empty binding links nothing');
    assert.equal(yv.bindLinks(new Map([['constructor', [{ line: 1, name: 'c' }]]]), {}).size, 0, 'no prototype keys');
});

test('highlight keeps the text and marks keywords, strings and comments', () => {
    const src = 'module m { // c\n  leaf a {\n    type string;\n    description "a // not a comment\n  over lines";\n  }\n  /* block\n  */ ex:ext x;\n}\n';
    const lines = yv.highlight(src);
    assert.equal(lines.map(l => l.map(t => t.text).join('')).join('\n'), src);
    const of = (cls) => lines.flat().filter(t => t.cls === cls).map(t => t.text);
    assert.deepEqual(of('kw'), ['module', 'leaf', 'type', 'description', 'ex:ext']);
    assert.deepEqual(of('str'), ['"a // not a comment', '  over lines"']);
    assert.deepEqual(of('cmt'), ['// c', '/* block', '  */']);
});

// ---- A fake of the DOM APIs render uses: no innerHTML at all. ---------

class FakeClassList {
    constructor(node) {
        this.node = node;
    }
    get set() {
        return new Set(this.node.className.split(/\s+/).filter(Boolean));
    }
    add(c) {
        const s = this.set;
        s.add(c);
        this.node.className = [...s].join(' ');
    }
    remove(c) {
        const s = this.set;
        s.delete(c);
        this.node.className = [...s].join(' ');
    }
    toggle(c, on) {
        if (on === undefined ? !this.contains(c) : on) {
            this.add(c);
        } else {
            this.remove(c);
        }
    }
    contains(c) {
        return this.set.has(c);
    }
}

class FakeNode {
    constructor(doc, tag, text) {
        this.ownerDocument = doc;
        this.tagName = tag;
        this.children = [];
        this.className = '';
        this.classList = new FakeClassList(this);
        this.attrs = {};
        this.dataset = {};
        this.style = {};
        this.listeners = {};
        this.hidden = false;
        this.value = '';
        this.ownText = text === undefined ? '' : text;
        this.scrolled = 0;
    }
    get textContent() {
        return this.ownText + this.children.map(c => c.textContent).join('');
    }
    set textContent(v) {
        this.children = [];
        this.ownText = String(v);
    }
    setAttribute(k, v) {
        this.attrs[k] = String(v);
    }
    getAttribute(k) {
        return this.attrs[k];
    }
    append(...cs) {
        this.children.push(...cs);
    }
    replaceChildren(...cs) {
        this.ownText = '';
        this.children = cs;
    }
    addEventListener(ev, fn) {
        (this.listeners[ev] = this.listeners[ev] || []).push(fn);
    }
    fire(ev) {
        (this.listeners[ev] || []).forEach(fn => fn({ stopPropagation() {} }));
    }
    scrollIntoView() {
        this.scrolled++;
    }
    all(pred) {
        const out = [];
        const walk = (n) => {
            if (pred(n)) {
                out.push(n);
            }
            (n.children || []).forEach(walk);
        };
        walk(this);
        return out;
    }
}

function fakeDoc() {
    const doc = {
        createElement: (tag) => new FakeNode(doc, tag),
        createTextNode: (text) => new FakeNode(doc, '#text', text),
    };
    return doc;
}

function mount(opts) {
    const container = new FakeNode(fakeDoc(), 'div');
    const v = yv.render(container, opts);
    const q = (cls) => container.all(n => n.classList.contains(cls));
    return { container, v, q };
}

test('render: a collapsible tree, details, and a source line per node', () => {
    const src = 'module m {\n  namespace "urn:m";\n  container system {\n    leaf hostname {\n      type string;\n    }\n  }\n}\n';
    const links = yv.templateLinks('<group name="sys" yang="m:system">\n</group>\n');
    const followed = [];
    const { v, q } = mount({ tree: TREE_FIXTURE, text: 'module: m\n', sources: { m: src }, links, bindings: { 'm:system': 'm:system' }, onLink: l => followed.push(l) });
    const names = () => q('yv-row').map(r => r.children[2].textContent);
    assert.deepEqual(names(), ['system', 'hostname', 'server*', 'name', 'weight?', 'm:extra?', 'reset']);
    assert.deepEqual(q('yv-section').map(s => s.textContent), ['module: m', 'augment /o:x:', 'rpcs:']);

    // Collapse server: its children go; expand: back.
    const server = q('yv-row').find(r => r.dataset.id === '2');
    server.children[0].fire('click');
    assert.deepEqual(names(), ['system', 'hostname', 'server*', 'm:extra?', 'reset']);
    q('yv-row').find(r => r.dataset.id === '2').children[0].fire('click');
    assert.equal(names().length, 7);

    // A bound node is marked; its details link to the group.
    assert.deepEqual(q('yv-is-bound').map(r => r.dataset.id), ['0']);
    q('yv-row').find(r => r.dataset.id === '0').fire('click');
    const link = q('yv-link');
    assert.equal(link.length, 1);
    assert.match(link[0].textContent, /group sys, template line 1/);
    link[0].fire('click');
    assert.deepEqual(followed, [{ line: 1, name: 'sys' }]);

    // Details show the node's properties.
    v.select(4);
    const props = q('yv-props')[0];
    assert.match(props.textContent, /Range0\.\.100/);
    assert.match(props.textContent, /Unitspercent/);

    // Show in source: the Source tab, the node's line marked and scrolled to.
    v.select(1);
    q('yv-goto')[0].fire('click');
    const current = q('yv-current');
    assert.equal(current.length, 1);
    assert.equal(current[0].children[0].textContent, '4');
    assert.equal(current[0].scrolled, 1);
    assert.equal(q('yv-source-pane')[0].hidden, false);
    assert.equal(q('yv-tree-pane')[0].hidden, true);
    // The source is highlighted, as text.
    assert.ok(q('yv-kw').some(k => k.textContent === 'container'));
    assert.ok(q('yv-str').some(k => k.textContent === '"urn:m"'));
});

test('render: search shows matches with their ancestors, opening collapsed ones', () => {
    const { v, q } = mount({ tree: TREE_FIXTURE, text: '', sources: {} });
    v.toggle(0); // collapse system
    assert.equal(q('yv-row').length, 3);
    v.search('weight');
    assert.deepEqual(q('yv-row').map(r => r.dataset.id), ['0', '2', '4']);
    assert.deepEqual(q('yv-match').map(r => r.dataset.id), ['4']);
    assert.equal(q('yv-count')[0].textContent, '1 match');
    v.search('no-such-node');
    assert.match(q('yv-tree')[0].textContent, /No node matches/);
    v.search('');
    assert.equal(q('yv-row').length, 7);
});

test('render: a node of a submodule whose text is not loaded says so', () => {
    const tree = { keyword: 'module', module: 'm', data: [{ name: 'v', kind: 'leaf', config: 'rw', type: 'string', file: 'm-sub', line: 3 }] };
    const { v, q } = mount({ tree, text: '', sources: { m: 'module m {\n}\n' } });
    v.goToSource(tree.data[0]);
    assert.match(q('yv-source-head')[0].textContent, /m-sub: its text isn't loaded/);
    assert.equal(q('yv-line').length, 0);
});

test('render: a module with no nodes says so', () => {
    const { q } = mount({ tree: { keyword: 'module', module: 'types' }, text: '', sources: {} });
    assert.match(q('yv-tree')[0].textContent, /no schema nodes/);
});

test('render never builds HTML from module text', () => {
    const src = fs.readFileSync(path.join(__dirname, '..', 'js', 'yang-viewer.js'), 'utf8');
    assert.doesNotMatch(src, /innerHTML|insertAdjacentHTML|outerHTML/);
});

test('render: marks the nodes the engine bound, over lines', () => {
    const links = yv.templateLinks('<group name="t"\n yang="mp:top">\n<group name="n" yang="m:top.ifs.name">\n</group>\n<group name="x" yang="top/l">\n</group>\n</group>\n');
    const bindings = { 'mp:top': 'm:top', 'm:top.ifs.name': 'm:top/ifs/name' };
    const { v, q } = mount({ tree: BIND_TREE, text: '', sources: {}, links, bindings });
    assert.deepEqual(q('yv-is-bound').map(r => r.children[2].textContent), ['top', 'name?']);
    v.select(Number(q('yv-is-bound')[1].dataset.id));
    assert.match(q('yv-link')[0].textContent, /group n, template line 3/);
});
