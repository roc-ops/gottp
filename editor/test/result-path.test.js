// Tests for editor/js/result-path.js. Run from the repo root:
//   node --test editor/test/*.test.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const rp = require('../js/result-path.js');

// gottp's output and ResultPaths for keys with "." (#76, PR #179): a top
// "_" group (merged into the root), interfaces.{{ interface }} with a child
// ips*, and bgp.{{ peer }}.
const data = [{
    bgp: { '1.1.1.1': { asn: '65000' } },
    hostname: 'r1',
    interfaces: {
        'Gi0/0.10': { desc: 'up', ips: [{ ip: '1.1.1.1' }] },
        Gi1: { desc: 'down' },
    },
}];
const text = JSON.stringify(data, null, 2);
const lines = text.split('\n');
const lineOf = (needle, from = 0) => lines.findIndex((l, i) => i >= from && l.includes(needle)) + 1;
const colOf = (line, needle) => lines[line - 1].indexOf(needle) + 1;

test('splitResultPath unescapes and splits on unescaped dots only', () => {
    assert.deepEqual(rp.splitResultPath('interfaces.Gi0/0\\.10'), ['interfaces', 'Gi0/0.10']);
    assert.deepEqual(rp.splitResultPath('bgp.1\\.1\\.1\\.1'), ['bgp', '1.1.1.1']);
    assert.deepEqual(rp.splitResultPath('interfaces.Gi0/0\\.10.ips[0]'), ['interfaces', 'Gi0/0.10', 'ips[0]']);
    assert.deepEqual(rp.splitResultPath('saps.lag-4:1629\\.\\*'), ['saps', 'lag-4:1629.*']);
    assert.deepEqual(rp.splitResultPath('a\\\\.b'), ['a\\', 'b']);
    assert.deepEqual(rp.splitResultPath(''), []);
});

test('splitResultPath drops unescaped trailing formatters only', () => {
    assert.deepEqual(rp.splitResultPath('vrfs**.rts*'), ['vrfs', 'rts']);
    assert.deepEqual(rp.splitResultPath('x.a\\*'), ['x', 'a*']);
    assert.deepEqual(rp.splitResultPath('x.a\\**'), ['x', 'a*']);
});

test('joinResultPath escapes as gottp does, and round-trips', () => {
    assert.equal(rp.joinResultPath(['interfaces', 'Gi0/0.10']), 'interfaces.Gi0/0\\.10');
    assert.equal(rp.joinResultPath(['x', { key: '1.1.1.1', index: 2 }]), 'x.1\\.1\\.1\\.1[2]');
    for (const p of ['interfaces.Gi0/0\\.10.ips[0]', 'bgp.1\\.1\\.1\\.1', 'a\\\\.b\\*', '']) {
        assert.equal(rp.normalizeResultPath(p), p);
    }
    assert.equal(rp.childResultPath('', 'hostname'), 'hostname');
    assert.equal(rp.childResultPath('bgp.1\\.1\\.1\\.1', 'asn'), 'bgp.1\\.1\\.1\\.1.asn');
});

test('output to input: the key under the cursor gives the escaped ResultPath', () => {
    const gi = lineOf('"Gi0/0.10"');
    assert.equal(rp.resultPathAt(text, gi, colOf(gi, 'Gi0/0.10')), 'interfaces.Gi0/0\\.10');
    const desc = lineOf('"desc"', gi);
    assert.equal(rp.resultPathAt(text, desc, colOf(desc, 'desc')), 'interfaces.Gi0/0\\.10.desc');
    const ip = lineOf('"ip"');
    assert.equal(rp.resultPathAt(text, ip, colOf(ip, '"ip"') + 1), 'interfaces.Gi0/0\\.10.ips[0].ip');
    const peer = lineOf('"1.1.1.1"');
    assert.equal(rp.resultPathAt(text, peer, colOf(peer, '1.1.1.1')), 'bgp.1\\.1\\.1\\.1');
    const asn = lineOf('"asn"');
    assert.equal(rp.resultPathAt(text, asn, colOf(asn, 'asn')), 'bgp.1\\.1\\.1\\.1.asn');
    // A top "_" record's keys are at the root.
    const host = lineOf('"hostname"');
    assert.equal(rp.resultPathAt(text, host, colOf(host, 'hostname')), 'hostname');
    // Not on a key.
    assert.equal(rp.resultPathAt(text, host, lines[host - 1].length), null);
});

test('input to output: an escaped ResultPath finds its key', () => {
    const at = (p, order) => {
        const e = rp.locateResultPath(text, p, order);
        return e && [e.line, e.col];
    };
    const gi = lineOf('"Gi0/0.10"');
    assert.deepEqual(at('interfaces.Gi0/0\\.10'), [gi, colOf(gi, '"Gi0/0.10"')]);
    const desc = lineOf('"desc"', gi);
    assert.deepEqual(at('interfaces.Gi0/0\\.10.desc'), [desc, colOf(desc, '"desc"')]);
    const item = lineOf('{', lineOf('"ips"'));
    assert.deepEqual(at('interfaces.Gi0/0\\.10.ips[0]'), [item, colOf(item, '{')]);
    // The array key with a match order goes to that item.
    assert.deepEqual(at('interfaces.Gi0/0\\.10.ips', 0), [item, colOf(item, '{')]);
    const peer = lineOf('"1.1.1.1"');
    assert.deepEqual(at('bgp.1\\.1\\.1\\.1'), [peer, colOf(peer, '"1.1.1.1"')]);
    // The unescaped form is a different path: Gi0/0 -> 10, which isn't there.
    assert.equal(at('interfaces.Gi0/0.10'), null);
    assert.equal(at('bgp.1.1.1.1'), null);
    // "" is the root; its variables are root keys.
    assert.deepEqual(at(''), [1, 1]);
    const host = lineOf('"hostname"');
    assert.deepEqual(at(rp.childResultPath('', 'hostname')), [host, colOf(host, '"hostname"')]);
});

test('every key of the output round-trips through its ResultPath', () => {
    for (const e of rp.scanJSONKeys(text)) {
        const found = rp.locateResultPath(text, e.path);
        assert.ok(found, e.path);
        if (e.kind === 'key') {
            assert.equal(rp.resultPathAt(text, e.line, e.col + 1), e.path);
        }
    }
});

test('keys with quotes, backslashes and stars', () => {
    const t = JSON.stringify([{ 'a\\b': { 'x"y': 1, 'lag-4:1629.*': {} } }], null, 2);
    const paths = rp.scanJSONKeys(t).map(e => e.path);
    assert.deepEqual(paths, ['a\\\\b', 'a\\\\b.x"y', 'a\\\\b.lag-4:1629\\.\\*']);
    assert.ok(rp.locateResultPath(t, 'a\\\\b.lag-4:1629\\.\\*'));
});

// #184: a literal "[n]" in a key is escaped ("Gi\[1]"), so it isn't read as
// an array index; only an unescaped trailing "[n]" is one.
test('parseResultPath tells a key with "[n]" from an index', () => {
    assert.deepEqual(rp.parseResultPath('ports.Gi\\[1]'), [{ key: 'ports', index: null }, { key: 'Gi[1]', index: null }]);
    assert.deepEqual(rp.parseResultPath('ports.Gi[1]'), [{ key: 'ports', index: null }, { key: 'Gi', index: 1 }]);
    assert.deepEqual(rp.parseResultPath('a.Gi\\[1][2].rts*.x\\*'), [
        { key: 'a', index: null }, { key: 'Gi[1]', index: 2 }, { key: 'rts', index: null }, { key: 'x*', index: null },
    ]);
    assert.deepEqual(rp.parseResultPath('a[x]'), [{ key: 'a[x]', index: null }]);
    assert.deepEqual(rp.parseResultPath(''), []);
    assert.equal(rp.escapeResultPathKey('Gi[1]'), 'Gi\\[1]');
    for (const p of ['ports.Gi\\[1]', 'ports.Gi[1]', 'a.Gi\\[1][2]']) {
        assert.equal(rp.normalizeResultPath(p), p);
    }
    assert.deepEqual(rp.resultPathSegments('ports.Gi\\[1].v*'), ['ports', 'Gi\\[1]', 'v']);
    assert.equal(rp.joinResultPath([{ key: 'Gi[1]', index: null }, { key: 'x', index: 0 }]), 'Gi\\[1].x[0]');
});

test('a key with "[n]" and an array of that name are found apart', () => {
    const t = JSON.stringify([{ ports: { 'Gi[1]': { d: 'key' }, Gi: [{ d: 'item0' }, { d: 'item1' }] } }], null, 2);
    const tl = t.split('\n');
    const keyLine = tl.findIndex(l => l.includes('"Gi[1]"')) + 1;
    const key = rp.locateResultPath(t, 'ports.Gi\\[1]');
    assert.equal(key.kind, 'key');
    assert.equal(key.line, keyLine);
    const item = rp.locateResultPath(t, 'ports.Gi[1]');
    assert.equal(item.kind, 'item');
    assert.ok(tl[item.line].includes('item1'));
    assert.equal(rp.resultPathAt(t, keyLine, tl[keyLine - 1].indexOf('Gi') + 1), 'ports.Gi\\[1]');
});

// #184: lookups by line and path don't scan every entry: 60k keys take
// well under a second where the old linear lookups took over one.
test('resultPathAt and locateResultPath scale to big outputs', () => {
    const recs = [];
    for (let i = 0; i < 20000; i++) {
        recs.push({ name: 'r' + i, ip: '10.0.' + i, desc: 'x' });
    }
    const t = JSON.stringify([{ recs }], null, 2);
    const keys = rp.scanJSONKeys(t).filter(e => e.kind === 'key');
    const start = process.hrtime.bigint();
    let found = 0;
    for (const e of keys) {
        if (rp.resultPathAt(t, e.line, e.col + 1) === e.path) {
            found++;
        }
    }
    for (let i = 0; i < 20000; i += 7) {
        assert.ok(rp.locateResultPath(t, 'recs[' + i + '].ip'));
    }
    const ms = Number(process.hrtime.bigint() - start) / 1e6;
    assert.equal(found, 60001);
    assert.ok(ms < 1000, `took ${ms} ms`);
});

// #301: two child templates with a group of the same name give the same
// ResultPath; the match's Template picks the child's item of the results.
test('child templates: the template index picks the child', () => {
    const t = JSON.stringify([[{ a: { n: 't1' } }], [{ a: { n: 't2' } }]], null, 2);
    const tl = t.split('\n');
    const t2Line = tl.findIndex(l => l.includes('"t2"'));
    const names = ['t1', 't2'];
    const t1 = rp.locateResultPath(t, 'a.n', null, rp.templateIndexOf({ Template: 't1' }, names));
    const t2 = rp.locateResultPath(t, 'a.n', null, rp.templateIndexOf({ Template: 't2' }, names));
    assert.ok(tl[t1.line - 1].includes('"t1"'));
    assert.equal(t2.line, t2Line + 1);
    assert.equal(t2.tpl, 1);
    // Without a template the first is found, as before.
    assert.equal(rp.locateResultPath(t, 'a.n').line, t1.line);
    assert.equal(rp.templateIndexOf({ Template: 't3' }, names), null);
    assert.equal(rp.templateIndexOf({}, names), null);
    assert.equal(rp.templateIndexOf({ Template: 't1' }, null), null);
    // A template's root is its first key.
    const root2 = rp.locateResultPath(t, '', null, 1);
    assert.ok(root2.line > t1.line && root2.line <= t2.line);
    // An output that isn't a list of templates has no template index.
    assert.equal(rp.scanJSONKeys(JSON.stringify({ a: 1 })).every(e => e.tpl === null), true);
});

// #184: a key can't inject markdown into a hover.
test('escapeMarkdown escapes markdown in keys', () => {
    assert.equal(rp.escapeMarkdown('[x](http://e.com)'), '\\[x\\]\\(http://e\\.com\\)');
    assert.equal(rp.escapeMarkdown('*a* _b_ `c` <d>'), '\\*a\\* \\_b\\_ \\`c\\` \\<d\\>');
    assert.equal(rp.escapeMarkdown('Gi0/1'), 'Gi0/1');
});
