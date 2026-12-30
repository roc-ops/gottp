// Tests for the Generate heuristic's key=value rows (#984): rows that read
// silently wrong on generate-core/60. A key= token counts as layout, not
// cell text (the per-token test eqOf uses to find key=value tables):
//   1. a one-pair row in the same contiguous run, at the same indent, joins
//      the key=value table (rows of one pair each are a table of their own);
//   2. key=value rows take no header line: their keys name them;
//   3. a value holding "=" doesn't run over the next key= of its row;
//   4. digit-free key=value rows are rows, not void lines;
//   5. a key with a character EQ_KEY doesn't allow ("k1:x=") is a known
//      limit (todo).
// Run from the repo root:
//   node --test editor/test/*.test.js
// Rows are made up in the shape of mikrotik_routeros print terse and export
// verbose (ntc-templates, public, Apache 2.0), with documentation-range
// addresses.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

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
const check = (bridge, samples, tpl) => gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
const failures = r => JSON.stringify(r.gate1.failures.slice(0, 6), null, 1);
// The sample's records: the one list of its output (the test fails when
// the rows are split over two lists, or read by no list).
function records(r, i = 0) {
    const out = r.samples[i].output;
    const top = Array.isArray(out) ? out[0] : out;
    const lists = Object.values(top || {}).filter(Array.isArray);
    assert.equal(lists.length, 1, JSON.stringify(top));
    assert.equal(Object.keys(top).length, 1, JSON.stringify(top));
    return lists[0];
}
const lines = rows => rows.join('\n') + '\n';
// The template with the readings of #984 on (heuristicCandidate keeps it
// only where generate-core/60's passes gate 1; heuristicTemplate alone
// reads as 60).
const kvTemplate = (samples, opts = {}) => gc.heuristicTemplate(samples, Object.assign({ keyValue: true }, opts));
const pick = (rec, keys) => Object.fromEntries(keys.filter(k => k in rec).map(k => [k, String(rec[k])]));

test('#984.1 a one-pair row among rows of several pairs joins the key=value table', withEngine(async (t, bridge) => {
    const text = lines([
        ' 0 name=ether1 vlan-id=10 mtu=1500',
        ' 1 vlan-id=373',
        ' 2 name=ether3 vlan-id=20 mtu=1500',
        ' 3 name=ether4 vlan-id=30 mtu=9000',
    ]);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.equal(recs.length, 4, `${tpl}\n${JSON.stringify(recs)}`);
    assert.deepEqual(pick(recs[1], ['index', 'vlan_id', 'value', 'value_2']), { index: '1', vlan_id: '373' }, tpl);
    assert.deepEqual(pick(recs[3], ['index', 'name', 'vlan_id', 'mtu']), { index: '3', name: 'ether4', vlan_id: '30', mtu: '9000' }, tpl);
    // An unseen one-pair row is read too.
    const r2 = await check(bridge, [' 7 vlan-id=88\n'], tpl);
    const u = records(r2);
    assert.deepEqual(pick(u[0], ['index', 'vlan_id']), { index: '7', vlan_id: '88' }, tpl);
}));

test('#984.1 rows of one pair each are a key=value table, the key naming the field', withEngine(async (t, bridge) => {
    const text = lines([' 0 vlan-id=10', ' 1 vlan-id=373', ' 2 vlan-id=20']);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.deepEqual(recs.map(x => pick(x, ['index', 'vlan_id', 'col1', 'col2'])), [
        { index: '0', vlan_id: '10' }, { index: '1', vlan_id: '373' }, { index: '2', vlan_id: '20' },
    ], tpl);
}));

test('#984.1 guard: a one-pair row after a blank line, or at another indent, does not join the table', () => {
    const rows = [
        ' 0 name=ether1 vlan-id=10 mtu=1500',
        ' 1 name=ether2 vlan-id=20 mtu=1500',
    ];
    const plain = kvTemplate(lines(rows));
    // After a blank line: the table's template is unchanged by it (the
    // row is read as before, by a line of its own outside the table).
    const blank = kvTemplate(lines(rows.concat(['', ' 2 vlan-id=373'])));
    const entries = tpl => tpl.match(/<group name="entries\*">\n[\s\S]*?\n<\/group>/)[0];
    assert.equal(entries(blank), entries(plain), blank);
    // At another indent: likewise.
    const deeper = kvTemplate(lines(rows.concat(['     2 vlan-id=373'])));
    assert.equal(entries(deeper), entries(plain), deeper);
});

test('#984.2 a line over key=value rows is no header: the keys name the fields', withEngine(async (t, bridge) => {
    const text = lines([
        '/ip address',
        'add address=192.0.2.1/30 disabled=no interface=ether2 network=192.0.2.0',
        'add address=192.0.2.5/30 disabled=no interface=ether3 network=192.0.2.4',
    ]);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.equal(recs.length, 2, `${tpl}\n${JSON.stringify(recs)}`);
    assert.deepEqual(pick(recs[1], ['address', 'disabled', 'interface', 'network', 'ip']),
        { address: '192.0.2.5/30', disabled: 'no', interface: 'ether3', network: '192.0.2.4' }, tpl);
}));

test('#984.2 guard: a header over rows with two words before the first key= keeps its columns', withEngine(async (t, bridge) => {
    // (Read as key=value rows, "eth0 up" would be one flags field.)
    const text = lines([
        'Interface  Status  Options',
        'eth0       up      mtu=1500 vlan=10',
        'eth1       down    mtu=9000 vlan=20',
    ]);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.deepEqual(pick(recs[1], ['interface', 'status']), { interface: 'eth1', status: 'down' }, tpl);
}));

test('#984.2 guard: a header with a word over each word of every row keeps its columns', withEngine(async (t, bridge) => {
    // By positions a header over its columns: the cells holding "=" are
    // values of the Value column, not key=value rows.
    const text = lines([
        'Name   Value',
        'mtu    x=1',
        'vlan   y=2',
    ]);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    assert.deepEqual(records(r).map(x => pick(x, ['name', 'value'])), [
        { name: 'mtu', value: 'x=1' }, { name: 'vlan', value: 'y=2' },
    ], tpl);
    // A one-word header over rows of one pair: a column, its rows not joined
    // into a key=value table (gate 1 passes, every row read as before).
    const col = lines(['Setting', 'mtu=1500', 'vlan-id=10', 'address=192.0.2.1/30']);
    const tpl2 = kvTemplate(col);
    assert.doesNotMatch(tpl2, /^mtu=\{\{/m, tpl2);
    const r2 = await check(bridge, [col], tpl2);
    assert.ok(r2.gate1.passed, `${tpl2}\n${failures(r2)}`);
}));

test('#984.1 a joined one-pair row with no word before its key=, its key literal text, whose value is several words, fails gate 1 by its catch-all line, not a void line', withEngine(async (t, bridge) => {
    // generate-core/60 put 'descr=a b' in a void group: the row was
    // dropped and gate 1 passed. Joined, it is a row of the table; no reading
    // of its words is sound by positions, so gate 1 fails it (catch-all).
    for (const text of [
        lines(['descr=a b', 'descr=c d']),
    ]) {
        const tpl = kvTemplate(text);
        const r = await check(bridge, [text], tpl);
        assert.ok(!r.gate1.passed, tpl);
        assert.ok(r.gate1.failures.some(f => f.rule === 'catch-all'), `${tpl}\n${failures(r)}`);
        assert.doesNotMatch(tpl, /<group void="">\ndescr=/, tpl);
    }
}));

test('#984.1 known limit: a one-pair row whose value is several words, among rows where that key holds one word, is read as on generate-core/60', {
    todo: 'joined, the row would retype descr on the rows it does not touch (int to a run of words, review r985b): a join must leave those rows as they read without it, so the build is the one of generate-core/60, which drops the row to a void line',
}, withEngine(async (t, bridge) => {
    const text = lines(['disabled=ether1 descr=100', 'descr=lab rack', 'disabled=1500 descr=100']);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(!r.gate1.passed, tpl);
    assert.doesNotMatch(tpl, /<group void="">\ndescr=/, tpl);
}));

test('#984 a quoted key=value value is read like any other word run', withEngine(async (t, bridge) => {
    // No quote test: quotes are cell text. Where the reading would lose a
    // gate 1 failure generate-core/60 has, heuristicCandidate drops it.
    const text = lines([' descr="lab rack" vlan-id=ether2', ' descr=10ms', ' descr="x y" vlan-id=192.0.2.7', ' descr=wlan1 vlan-id=ether2', ' descr=9000']);
    const samples = [{ name: 's0', text }];
    const r = await gc.heuristicCandidate(bridge, { samples }, samples);
    assert.ok(r.gate1.passed, `${r.template}\n${failures(r)}`);
    assert.equal(records(r).length, 5, r.template);
}));

test('#984.1 a joined one-pair row of one typed word keeps its key as literal text', withEngine(async (t, bridge) => {
    // The table's line for a lone descr= reads a run of words (catch-all), so
    // its rows are read by exact lines; the key stays glued to the value's
    // capture: the value is the word after "descr=", and a line of one word
    // that is not "descr=…" is no row of it.
    const text = lines([
        ' descr=lab rack vlan-id=ether2',
        ' descr=10ms',
        ' descr=x y vlan-id=192.0.2.7',
        ' descr=wlan1 vlan-id=ether2',
        ' descr=9000',
    ]);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.equal(recs.length, 5, `${tpl}\n${JSON.stringify(recs)}`);
    assert.deepEqual(pick(recs[1], ['descr', 'vlan_id']), { descr: '10ms' }, tpl);
    assert.deepEqual(pick(recs[4], ['descr', 'vlan_id']), { descr: '9000' }, tpl);
    const r2 = await check(bridge, [' descr=77\n mtu=1500\n'], tpl);
    const u = JSON.stringify(r2.samples[0].output);
    assert.match(u, /"descr":"77"/, `${tpl}\n${u}`);
    assert.doesNotMatch(u, /mtu=1500/, `${tpl}\n${u}`);
}));

test('#984.3 known limit: a value holding "=" does not run over the next key= of its row', {
    todo: 'no case may go from right to loud (owner rule, #968; reaffirmed 2026-12-17 on #972): a value that stops ' +
        'before a key= word fails an unseen row whose value holds a word of that shape (\'descr="see x=1"\'), which ' +
        'generate-core/60 read right, and positions and key= tokens cannot tell such a value word from a pair. Read as ' +
        'on generate-core/60: where a line of fewer keys matches the row too, TTP may run the value over the next pair',
}, withEngine(async (t, bridge) => {
    const text = lines([
        '  0 as4-capability=down comment="a = b" type=yes',
        '  1 comment="a = b" type=yes as4-capability=down',
        '  2 as4-capability=down comment=lab',
    ]);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.deepEqual(recs.map(x => pick(x, ['index', 'as4_capability', 'comment', 'type'])), [
        { index: '0', as4_capability: 'down', comment: '"a = b"', type: 'yes' },
        { index: '1', as4_capability: 'down', comment: '"a = b"', type: 'yes' },
        { index: '2', as4_capability: 'down', comment: 'lab' },
    ], tpl);
    // Unseen: a row of the long key set, its comment holding "=".
    const r2 = await check(bridge, ['  5 as4-capability=up comment="x = y z" type=no\n'], tpl);
    assert.deepEqual(pick(records(r2)[0], ['comment', 'type']), { comment: '"x = y z"', type: 'no' }, tpl);
}));

test('#984.3 known limit: a value holding a key= word ("see x=1") is one value', {
    todo: 'read as on generate-core/60: by the key= token test "x=1" is a pair, so in the samples the row reads ' +
        'with a field x. Positions and key= tokens cannot tell a pair from such a value word; reading it as one ' +
        'value would need the quotes (cell text)',
}, withEngine(async (t, bridge) => {
    const text = lines([
        ' 0 disabled=yes l2mtu=core descr="see x=1" vlan-id=sfp1',
        ' 1 disabled=wlan1 descr="c = d = e" vlan-id=9000',
        ' 2 l2mtu=auto descr=192.0.2.7 vlan-id=198.51.100.9/24',
    ]);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.deepEqual(pick(records(r)[0], ['descr', 'x']), { descr: '"see x=1"' }, tpl);
    const unseen = lines([
        '0 comment=1500 speed=10ms',
        '1 comment="x=y z" type=static speed=100',
        '2 comment="c = d = e" type=wlan speed=no',
    ]);
    const tpl2 = kvTemplate(unseen);
    const r2 = await check(bridge, ['5 comment="see x=1" type=up speed=half\n'], tpl2);
    assert.ok(r2.gate1.passed, `${tpl2}\n${failures(r2)}`);
    assert.deepEqual(pick(records(r2)[0], ['comment', 'type']), { comment: '"see x=1"', type: 'up' }, tpl2);
}));

test('#984.3 guard: an unseen value holding a key= word ("see x=1") still reads, as on generate-core/60', withEngine(async (t, bridge) => {
    const text = lines([
        '  name=192.0.2.7 type=edge descr=wlan1',
        '  name=yes type=ether1 descr="p, q = 7"',
        '  name=1500 type=sfp1',
        '  type=ether2 descr=sfp1',
        '  name=192.0.2.7 descr=""',
        '  type=9000 descr=100',
        '',
        '  uptime=17',
    ]);
    const tpl = kvTemplate(text);
    const r = await check(bridge, ['  name=sfp1 type=1500 descr="see x=1"\n'], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    assert.deepEqual(pick(records(r)[0], ['name', 'type', 'descr', 'x']), { name: 'sfp1', type: '1500', descr: '"see x=1"' }, tpl);
}));

test('#984.1 guard: one-pair rows do not join a row whose only pairs are keys no other row has', withEngine(async (t, bridge) => {
    // ('comment="see x=1"' is by key= tokens two pairs, comment and x: the
    // rows of l2mtu and owner are no rows of its table. generate-core/60
    // failed gate 1 here; it still does, not reading comment as '"see'.)
    const text = lines([
        ' l2mtu=1500',
        ' comment="see x=1"',
        ' l2mtu=sfp1',
        ' owner=100',
        '     uptime=5d',
    ]);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(!r.gate1.passed, `${tpl}\n${JSON.stringify(r.samples[0].output)}`);
}));

test('#984.1 guard: a lone key=value line with no digit keeps the input as generate-core/60 read it', withEngine(async (t, bridge) => {
    // ("total=ok" at another indent: generate-core/60 failed gate 1 on
    // this input; joining the one-pair rows would leave "total=ok" to the
    // void group with gate 1 passing, loud to silent.)
    const text = lines(['  0 rx-rate=no name=up speed=down', '  1 rx-rate=up', '  2 rx-rate=yes name=static speed=full', '  3 speed=auto', '  4 speed=down', '      total=ok']);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(!r.gate1.passed, `${tpl}\n${JSON.stringify(r.samples[0].output)}`);
}));

test('#984 guard: a key=value value holding "=", or a key of a row on no other row, keeps the input as generate-core/60 read it', withEngine(async (t, bridge) => {
    // (generate-core/60 failed gate 1 on each: refusing the header, or
    // joining the rows of one pair, left a value run over the next pair,
    // comment="half rx-rate=up", or descr="see x=1" read as descr '"see',
    // with gate 1 passing.)
    for (const text of [
        lines(['/ip address', '0 vlan-id=half comment=half rx-rate=up', '1 vlan-id=edge comment="c = d = e"', '2 vlan-id=auto comment="p, q = 7"', '    total=5d']),
        lines(['R comment=up', 'D comment=10ms mode=wlan1 descr="lab rack" owner=10ms', 'X descr="see x=1"', 'R descr="lab rack"', 'D descr=ether1']),
    ]) {
        const tpl = kvTemplate(text);
        const r = await check(bridge, [text], tpl);
        assert.ok(!r.gate1.passed, `${tpl}\n${JSON.stringify(r.samples[0].output)}`);
    }
}));

test('#984.4 digit-free key=value rows are rows, not void lines', withEngine(async (t, bridge) => {
    const text = lines([
        'type=yes disabled=yes',
        'type=up disabled=yes',
        'type=down disabled=no',
        'type=no disabled=no',
        'type=ether disabled=no',
        'type=auto disabled=yes',
    ]);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.equal(recs.length, 6, `${tpl}\n${JSON.stringify(recs)}`);
    assert.deepEqual(pick(recs[4], ['type', 'disabled']), { type: 'ether', disabled: 'no' }, tpl);
    // An unseen row is read, not dropped.
    const r2 = await check(bridge, ['type=wlan disabled=no\n'], tpl);
    assert.deepEqual(pick(records(r2)[0], ['type', 'disabled']), { type: 'wlan', disabled: 'no' }, tpl);
}));

test('#984.5 known limit: a key with a character EQ_KEY does not allow ("k1:x=") is a pair', {
    todo: 'positions and key= tokens cannot tell "k1:x=up" (a pair) from a value word holding "=" ("see http://x?a=1"): ' +
        'read as on generate-core/60, the word joins the value before it',
}, withEngine(async (t, bridge) => {
    const text = lines([
        ' 0 name=ether1 k1:x=up mtu=1500',
        ' 1 name=ether2 k1:x=down mtu=1500',
        ' 2 name=ether3 k1:x=up mtu=9000',
    ]);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    const recs = records(r);
    assert.equal(String(recs[0].name), 'ether1', tpl);
}));

// Round 2 (review r985a).

test('#984.1 guard: a one-pair row with a word before its key= that is no index does not join (the index/flags reading stays)', withEngine(async (t, bridge) => {
    // (Joining " R vlan-id=373" would read every row's "0 X" as flags
    // "0 X", not index 0 and flags "X": right to silent-wrong on rows the
    // join never touched.)
    for (const last of [' R vlan-id=373', ' * vlan-id=99', ' ;;; uplink vlan-id=99']) {
        const text = lines([' 0 X name=ether1 vlan-id=10 mtu=1500', ' 1   name=ether2 vlan-id=20 mtu=1500', ' 2 X name=ether3 vlan-id=30 mtu=1500', last]);
        const tpl = kvTemplate(text);
        const r = await check(bridge, [text], tpl);
        const top = [].concat(r.samples[0].output)[0] || {};
        const recs = Object.values(top).find(Array.isArray) || [];
        const first = recs.find(x => x.name === 'ether1');
        assert.ok(first, `${tpl}\n${JSON.stringify(top)}`);
        assert.deepEqual(pick(first, ['index', 'flags']), { index: '0', flags: 'X' }, `${last}\n${tpl}`);
    }
}));

test('#984.2 guard: a header keeps its columns the same way whatever the kind of the word before key= ("1 eth0" as "A eth0")', withEngine(async (t, bridge) => {
    // (Two words before the first key=, counted whatever their kind: both
    // keep the header, as generate-core/60 read them.)
    for (const [a, b] of [['1', '2'], ['A', 'B']]) {
        const text = lines(['Port  Name   Options', `${a}     eth0   mtu=1500 vlan=10`, `${b}     eth1   mtu=9000 vlan=20`]);
        const tpl = kvTemplate(text);
        const r = await check(bridge, [text], tpl);
        assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
        const recs = records(r);
        assert.deepEqual(recs.map(x => pick(x, ['port', 'name', 'flags'])), [{ port: a, name: 'eth0' }, { port: b, name: 'eth1' }], tpl);
    }
}));

test('#984 guard: a one-pair row that joins no table, or a value a pair split cuts at a quote, keeps the input loud as generate-core/60 read it', withEngine(async (t, bridge) => {
    // (generate-core/60 failed gate 1 by a double-match; refusing the
    // header left "speed=10ms" to an info value, or read comment as
    // '"see' and x as '1"', with gate 1 passing.)
    for (const text of [
        lines(['Interface settings', 'disabled=9000 proto=down', 'proto=edge speed=198.51.100.9/24', 'speed=10ms', 'proto=wlan speed=core', 'disabled=wlan comment=198.51.100.9/24 speed=ether1']),
        lines(['Current values', '  name=9000 type=100 vlan-id=wlan1', '  name=ether1', '  name=edge type=192.0.2.7 vlan-id=198.51.100.9/24 comment="see x=1"', '  name=9000 type=ether2 vlan-id=down', '  name=down type=ether1 comment="see x=1"', '      total=2']),
    ]) {
        const tpl = kvTemplate(text);
        const r = await check(bridge, [text], tpl);
        assert.ok(!r.gate1.passed, `${tpl}\n${JSON.stringify(r.samples[0].output)}`);
    }
}));

test('#984 a lone key=value line is no table: its keys name no fields, as generate-core/60 read it', () => {
    // (Lead decision 2026-12-17: a run of one key=value line, whatever its
    // pairs, is not a table; a run of two or more lines at one indent is.)
    const text = lines(['Id Name   Mode', '1  uplink B', '2  trunk  A', '', 'MODE Legend:', 'B=Basic, A=Advance, Man=ManLag, Dyn=DynLag']);
    const tpl = kvTemplate(text);
    assert.doesNotMatch(tpl, /B=\{\{|entries/, tpl);
});

test('#984.1 one-pair lines after a blank line, two or more at one indent, are still a table of their own', withEngine(async (t, bridge) => {
    const text = lines([' 0 name=ether1 vlan-id=10 mtu=1500', ' 1 vlan-id=373', ' 2 name=ether3 vlan-id=20 mtu=1500', '', 'total=ok', 'state=done']);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.deepEqual(recs.slice(-2).map(x => pick(x, ['total', 'state'])), [{ total: 'ok' }, { state: 'done' }], tpl);
}));

// Round 3 (review r985b).

// recordsOf: each sample's records with an index or flags (the key=value
// rows), as read through gate 1.
const kvRecords = r => r.samples.map(s => {
    const top = [].concat(s.output)[0] || {};
    return Object.values(top).filter(Array.isArray).flat().filter(x => x && typeof x === 'object' && ('index' in x || 'flags' in x));
});

test('#984.1 guard: a join in another sample or run leaves the index of rows it does not touch', withEngine(async (t, bridge) => {
    // (Joining " * vlan-id=40" in s1, or " R vlan-id=40" in a second run
    // of s1, would read every index of the group as flags: right to
    // silent-wrong on rows the join never touched, r985b a3b and a2b.)
    for (const samples of [
        [lines([' 0 name=ether1 vlan-id=10 mtu=1500', ' 1 name=ether2 vlan-id=20 mtu=1500']), lines([' * vlan-id=40', ' * vlan-id=50'])],
        [lines([' 0 name=ether1 vlan-id=10 mtu=1500', ' 1 name=ether2 vlan-id=20 mtu=1500', ' 2 vlan-id=30', ' 3 mtu=9000']),
            lines([' 0 name=ether5 vlan-id=11 mtu=1500', ' 1 name=ether6 vlan-id=21 mtu=1500', '', ' R vlan-id=40', ' D vlan-id=50'])],
    ]) {
        const tpl = kvTemplate(samples);
        const r = await check(bridge, samples, tpl);
        assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
        const ethers = kvRecords(r).flat().filter(x => /^ether/.test(x.name));
        assert.equal(ethers.length, samples.length === 2 && samples[1].includes('ether5') ? 4 : 2, tpl);
        ethers.forEach(x => assert.ok(!('flags' in x) && typeof x.index === 'number', `${JSON.stringify(x)}\n${tpl}`));
    }
}));

test('#984.1 guard: one-pair rows in two samples, an index in one and flags in the other, stay loud as generate-core/60 read them', withEngine(async (t, bridge) => {
    // (Joined, "1" would read as flags and vlan_id as text, gate 1
    // passing, r985b b4.)
    const samples = [lines([' 1 vlan-id=10', ' 2 vlan-id=20']), lines([' * vlan-id=up', ' * vlan-id=down'])];
    const tpl = kvTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.ok(!r.gate1.passed, `${tpl}\n${JSON.stringify(r.samples.map(s => s.output))}`);
}));

test('#984.1 guard: a join leaves the types of the rows it does not touch', withEngine(async (t, bridge) => {
    // (Joining " 100: vlan-id=30" and " 7. mtu=9000" would type index as
    // text on every row, r985b a8.)
    const text = lines([' 0 name=ether1 vlan-id=10 mtu=1500', ' 10 name=ether2 vlan-id=20 mtu=1500', ' 100: vlan-id=30', ' 7. mtu=9000']);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const ethers = kvRecords(r)[0].filter(x => /^ether/.test(x.name));
    assert.deepEqual(ethers.map(x => [x.index, x.vlan_id, x.mtu]), [[0, 10, 1500], [10, 20, 1500]], tpl);
}));

test('#984 guard: a quote in any key=value value, escaped or doubled, keeps the input loud as generate-core/60 read it', withEngine(async (t, bridge) => {
    // (Read, comment is '"5\\"' and x is '1\\""', gate 1 passing, r985b g1e,
    // g1d. generate-core/60's template fails gate 1 on these samples, so
    // heuristicCandidate gives that template, with no quote test of its own.)
    for (const comment of ['"5\\" x=1\\""', '""see x=1""']) {
        const text = lines(['Current values', '  name=9000 type=100 vlan-id=wlan1', '  name=ether1',
            `  name=edge type=192.0.2.7 vlan-id=198.51.100.9/24 comment=${comment}`, '  name=9000 type=ether2 vlan-id=down', `  name=down type=ether1 comment=${comment}`]);
        const samples = [{ name: 's0', text }];
        const r = await gc.heuristicCandidate(bridge, { samples }, samples);
        assert.equal(r.gate1.passed, false, `${comment}\n${r.template}`);
        assert.equal(r.keyValue, 'off');
        assert.equal(r.template, gc.heuristicTemplate(samples));
    }
}));

test('#984.1 guard: a joined row leaves rows with fewer words before their first key= in another run unmatched by its line', withEngine(async (t, bridge) => {
    // (Joined, " 4. speed=192.0.2.7" made a line "{{ index }} speed=" that
    // read " interface=sfp1 speed=static" of the next run with index
    // "interface=sfp1"; fuzz984m.)
    const text = lines([' 2 interface=edge speed=down', ' 3. interface=100 speed=40', ' 4. speed=192.0.2.7', ' 5: interface=wlan speed=100', '',
        ' interface=sfp1 speed=static', ' interface=40 speed=no', ' interface=ether1 speed=edge']);
    const tpl = kvTemplate(text);
    const r = await check(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const top = [].concat(r.samples[0].output)[0] || {};
    const plain = Object.values(top).filter(Array.isArray).flat().filter(x => ['sfp1', '40', 'ether1'].includes(String(x.interface)));
    assert.equal(plain.length, 3, `${tpl}\n${JSON.stringify(r.samples[0].output)}`);
    plain.forEach(x => assert.ok(!('index' in x), `${JSON.stringify(x)}\n${tpl}`));
}));

// ---- Round 4 (review r985c): the readings never take away a gate 1
// failure generate-core/60's template has (heuristicCandidate), and a
// header line is taken or refused once for every sample and run.
const g1Rows = value => lines([
    'Current values',
    '  name=9000 type=100 vlan-id=wlan1',
    '  name=ether1',
    `  name=edge type=192.0.2.7 vlan-id=198.51.100.9/24 comment=${value}`,
    '  name=9000 type=ether2 vlan-id=down',
    `  name=down type=ether1 comment=${value}`,
]);
for (const [label, value] of [['g1p, parentheses', '(see x=1)'], ['g1b, brackets', '[see x=1]'], ['g1n, no marks at all', 'see x=1']]) {
    test(`#984 guard: a value holding a key= word (${label}) stays loud as generate-core/60 read it`, withEngine(async (t, bridge) => {
        const samples = [{ name: 's0', text: g1Rows(value) }];
        const r = await gc.heuristicCandidate(bridge, { samples }, samples);
        assert.equal(r.gate1.passed, false, r.template);
        assert.equal(r.keyValue, 'off');
        assert.equal(r.template, gc.heuristicTemplate(samples));
    }));
}

const e2Runs = [
    lines(['/ip address', '1 X vlan-id=100 mtu=edge mode=9000', '2 R vlan-id=yes mtu=1500 mode=down']),
    lines(['/ip address', '3 vlan-id=no mtu=no mode=40', '4 vlan-id=core mtu=1400 mode=100']),
];
for (const [label, samples] of [
    ['e2, two samples', [{ name: 's0', text: e2Runs[0] }, { name: 's1', text: e2Runs[1] }]],
    ['e3, two runs of one sample', [{ name: 's0', text: e2Runs[0] + '\n' + e2Runs[1] }]],
]) {
    test(`#984.2 guard: rows under one header line that would take it in one place and refuse it in another read as generate-core/60 (${label})`, withEngine(async (t, bridge) => {
        assert.equal(kvTemplate(samples), gc.heuristicTemplate(samples));
        const r = await gc.heuristicCandidate(bridge, { samples }, samples);
        assert.equal(r.gate1.passed, false, r.template);
    }));
}

test('#984 heuristicCandidate keeps the readings where generate-core/60 passes gate 1', withEngine(async (t, bridge) => {
    const samples = [{ name: 's0', text: lines([' 0 name=ether1 vlan-id=10 mtu=1500', ' 1 vlan-id=373', ' 2 name=ether3 vlan-id=20 mtu=1500']) }];
    const r = await gc.heuristicCandidate(bridge, { samples }, samples);
    assert.equal(r.keyValue, 'kept');
    assert.equal(r.gate1.passed, true, failures(r));
    assert.equal(r.template, kvTemplate(samples));
    assert.deepEqual(records(r).map(x => pick(x, ['index', 'vlan_id'])), [{ index: '0', vlan_id: '10' }, { index: '1', vlan_id: '373' }, { index: '2', vlan_id: '20' }]);
}));

// ---- Round 5 (review r985d): a key= token never lands in a captured
// value, and the readings are kept only where both templates pass gate 1.
const keyInValue = r => r.samples.some(s => JSON.stringify(s.output).match(/":"[A-Za-z][\w./-]*=/));
for (const [label, rows, unseen] of [
    ['rl3, a typed last word', ['  descr=lab rack 7', '  descr=core room 9'], null],
    ['v2, an unseen row of another key', ['  descr=lab rack 7', '  descr=core room 9', '  descr=x y 3'], ['  mtu=a b 5', '  descr=one two 4']],
    ['the Reqid shape, a word after the value', ['Reqid=40b30053  -1407954565:1812', 'Reqid=50c41164  -2518065676:2923'], ['Foo=1  -1:2']],
]) {
    test(`#984.1 guard: a joined one-pair row whose value is not its last single word keeps key= out of every value (${label})`, withEngine(async (t, bridge) => {
        const samples = [{ name: 's0', text: lines(rows) }];
        // The line with the readings stays loud (catch-all): no capture
        // takes the key= token.
        const tpl = kvTemplate(samples);
        const rr = await check(bridge, [lines(rows)], tpl);
        assert.ok(!keyInValue(rr) || !rr.gate1.passed, `${tpl}\n${JSON.stringify(rr.samples[0].output)}`);
        const r = await gc.heuristicCandidate(bridge, { samples }, samples);
        assert.equal(r.template, gc.heuristicTemplate(samples), r.template);
        assert.notEqual(r.keyValue, 'kept');
        if (unseen) {
            const plain = await check(bridge, [lines(unseen)], gc.heuristicTemplate(samples));
            const u = await check(bridge, [lines(unseen)], r.template);
            assert.equal(u.gate1.passed, plain.gate1.passed, r.template);
        }
    }));
}

test('#984 guard: where the readings fail gate 1 and generate-core/60 passes, the candidate is 60\'s byte for byte (rl9)', withEngine(async (t, bridge) => {
    // (60 drops both rows to the void group, silently; the reading is
    // right but fails catch-all: right→loud is possible by the same
    // path, so 60's is kept, giving up this wrong→loud gain.)
    for (const rows of [['  descr="lab rack"', '  descr="core room"'], ['descr=a b', 'descr=c d']]) {
        const samples = [{ name: 's0', text: lines(rows) }];
        const read = await check(bridge, [lines(rows)], kvTemplate(samples));
        assert.equal(read.gate1.passed, false, kvTemplate(samples));
        const r = await gc.heuristicCandidate(bridge, { samples }, samples);
        assert.equal(r.gate1.passed, true, failures(r));
        assert.equal(r.keyValue, 'off');
        assert.equal(r.template, gc.heuristicTemplate(samples));
    }
}));

test('#984 the rows in doubt of each build are kept apart: a /60 build of the same samples, or an evicted cache, leaves a kept template its own', withEngine(async (t, bridge) => {
    const samples = [{ name: 's0', text: lines([' 0 name=ether1 vlan-id=10 mtu=1500', ' 1 vlan-id=373', ' 2 name=ether3 vlan-id=20 mtu=1500']) }];
    const r = await gc.heuristicCandidate(bridge, { samples }, samples);
    assert.equal(r.keyValue, 'kept');
    const want = JSON.stringify(gc.positionDoubts(samples, { keyValue: true }));
    // A webmcp-style draft (60's build of the same samples) between.
    gc.heuristicTemplate(samples);
    assert.equal(JSON.stringify(gc.positionDoubts(samples, { keyValue: true })), want);
    const again = await gc.checkCandidate(bridge, { samples }, r.template, { generator: 'heuristic', keyValue: true });
    assert.equal(JSON.stringify(again.gate1), JSON.stringify(r.gate1));
    // Evicted: more than the cache holds of other samples.
    for (let i = 0; i < 20; i++) gc.heuristicTemplate([{ name: 's0', text: lines([` ${i} name=x${i} mtu=1500`, ` ${i + 1} name=y mtu=9000`]) }]);
    assert.equal(JSON.stringify(gc.positionDoubts(samples, { keyValue: true })), want);
    const late = await gc.checkCandidate(bridge, { samples }, r.template, { generator: 'heuristic', keyValue: true });
    assert.equal(JSON.stringify(late.gate1), JSON.stringify(r.gate1));
}));

// Review r985d M1, the S>S+ cases of fuzz984u's w mode that the join guard
// does not reach: key=value rows under a header line the readings drop,
// read as word columns (interface=core as a value). heuristicCandidate
// keeps 60's template where the readings' output on the samples holds any
// of the samples' key= words in a captured value, even where 60's holds
// more (the second: 60 reads the flagged rows unsplit, the readings split
// them right but read "4: D type=5d 3h interface=a b" as word columns and
// lose the index of the rest).
const keyWordCount = (r, samples) => {
    const keys = new Set();
    samples.forEach(s => s.text.split(/\s+/).forEach(w => { const m = /^([A-Za-z][\w./-]*)=/.exec(w); if (m) keys.add(m[1]); }));
    let n = 0;
    const walk = v => {
        if (typeof v === 'string') v.split(/\s+/).forEach(w => { const m = /^([A-Za-z][\w./-]*)=/.exec(w); if (m && keys.has(m[1])) n++; });
        else if (v && typeof v === 'object') Object.values(v).forEach(walk);
    };
    r.samples.forEach(s => walk(s.output));
    return n;
};
for (const [label, rows] of [
    ['a header over rows with word-run values', ['/ip address', ' interface=198.51.100.9/24 name=static address=up', ' interface=core 9 name=sfp1 address=no', '', ' interface=auto address=lab rack 7', ' interface=yes name=sfp1 address=10ms', ' interface=40 name=core 9', ' interface=core address=10 pps']],
    // Keys with "/" (review r985e M1: the post-check counted no "in/out=" word).
    ['s3, keys with "/"', ['/ip address', ' in/out=198.51.100.9/24 n/m=static a/b=up', ' in/out=core 9 n/m=sfp1 a/b=no', '', ' in/out=auto a/b=lab rack 7', ' in/out=yes n/m=sfp1 a/b=10ms', ' in/out=40 n/m=core 9', ' in/out=core a/b=10 pps']],
    ['fuzz984kf seed 232, keys with "/"', ['/ip address', ' n/m=10ms d/c=5d 3h a/b=a b', ' n/m=core 9 d/c=40', ' n/m=192.0.2.7 d/c=100 a/b=edge', '', ' n/m=lab rack 7 d/c=core 9 a/b=core 9', ' n/m=core 9 d/c=core a/b=static']],
    ['a header over flagged and indexed runs', ['/ip address', 'D mtu=40 status=static vlan-id=no', 'R mtu=edge 2 up name=40 status=5d 3h vlan-id=no', 'R mtu=10 pps name=sfp1 vlan-id=wlan', '', '2 X type=lab rack 7 interface=yes mode=sfp1', '3: X type=10ms interface=10ms descr=core 9 mode=auto', '4: D type=5d 3h interface=a b', '5 X type=core 9 interface=ether1 descr=no mode=edge']],
]) {
    test(`#984 guard: where the readings capture a key= word of the samples in a value, the candidate is generate-core/60's (${label})`, withEngine(async (t, bridge) => {
        const samples = [{ name: 's0', text: lines(rows) }];
        const read = await check(bridge, [lines(rows)], kvTemplate(samples));
        assert.ok(read.gate1.passed && keyWordCount(read, samples) > 0, `${kvTemplate(samples)}\n${JSON.stringify(read.samples[0].output)}`);
        const r = await gc.heuristicCandidate(bridge, { samples }, samples);
        assert.equal(r.template, gc.heuristicTemplate(samples));
        // 'off' (the key= word check); 'same' for the header over flagged
        // and indexed runs, whose build is already 60's (mixed index kinds
        // in the group, kvClash) before that check, and for the two whose
        // readings leave key=value rows 60 reads to the void group (review
        // r985k M2: 60's build is taken in heuristicOnce).
        assert.equal(r.keyValue, /flagged and indexed|word-run values|^s3/.test(label) ? 'same' : 'off');
    }));
}

// ---- Round 6 (review r985e).
const plain = samples => gc.heuristicTemplate(samples);
test('#984 guard: an unseen row of a key with "/" stays as generate-core/60 reads it (fuzz984kf seed 232)', withEngine(async (t, bridge) => {
    const samples = [{ name: 's0', text: lines(['/ip address', ' n/m=9000', ' n/m=down', ' vlan/id=198.51.100.9/24', ' vlan/id=ether2 n/m=40', '', ' vlan/id=5d 3h n/m=core 9', ' vlan/id=10 pps n/m=10 pps', ' n/m=198.51.100.9/24', ' vlan/id=yes']) }];
    const r = await gc.heuristicCandidate(bridge, { samples }, samples);
    assert.equal(r.template, plain(samples), r.template);
    assert.notEqual(r.keyValue, 'kept');
    const unseen = lines([' 692 vlan/id=edge 2 up', ' vlan/id=5d 3h', ' n/m=core']);
    const a = await check(bridge, [unseen], plain(samples));
    const b = await check(bridge, [unseen], r.template);
    assert.equal(b.gate1.passed, a.gate1.passed);
    assert.equal(JSON.stringify(b.samples[0].output), JSON.stringify(a.samples[0].output));
}));

// Review r985e S1: a one-pair row with a word before its key= ("eth0
// state=up 1500") would be joined with its value running to the end of
// the line; by positions nothing tells whether "1500" belongs to the
// value, and an unseen "eth2 state=up 1500 extra" would read silently.
// The build is generate-core/60's, byte for byte.
for (const [label, rows, unseen] of [
    ['f1', ['x descr=lab rack 7', 'y descr=core room 9'], ['z mtu=a b 5', 'w descr=one two 4']],
    ['f2', ['x descr=a b', 'y descr=c d'], ['z descr=e f']],
    ['f3', ['ge1 speed=10 full', 'ge2 speed=100 half', 'ge3 speed=1000 full'], ['ge4 speed=10']],
    ['f4', ['a mode=1 up', 'b mode=2 down'], null],
    ['f5', ['R descr=lab rack 7', 'R descr=core room 9'], null],
    ['f6', ['eth0 state=up 1500', 'eth1 state=down 9000'], ['eth2 state=up 1500 extra']],
    ['f7', ['Reqid=40b30053  -1407954565:1812', 'Reqid=50c41164  -2518065676:2923'], null],
    ['f8', ['x Reqid=40b30053  -1407954565:1812', 'y Reqid=50c41164  -2518065676:2923'], null],
    // An index is a word before the key too.
    ['an index before the key (v3)', [' 1 descr=lab rack 7', ' 2 descr=core room 9'], [' 3 descr=a b 5 extra']],
    ['an index before the key, among rows of several pairs (c11)', [' 0 name=ether1 vlan-id=10 comment=lab rack', ' 1 comment=core link', ' 2 name=ether3 vlan-id=20 comment=edge'], [' 4 comment=up 1500']],
    ['t5', ['a mode=1 up', 'b mode=2 down', 'c mode=3 up'], ['d mode=4 up extra', 'e mode=5', 'f state=6 up']],
]) {
    test(`#984.1 guard: one-pair rows with a word before key= whose value would run to the end of the line are read as generate-core/60 reads them (${label})`, withEngine(async (t, bridge) => {
        const samples = [{ name: 's0', text: lines(rows) }];
        const r = await gc.heuristicCandidate(bridge, { samples }, samples);
        assert.equal(r.template, plain(samples), r.template);
        if (unseen) {
            const a = await check(bridge, [lines(unseen)], plain(samples));
            const b = await check(bridge, [lines(unseen)], r.template);
            assert.equal(b.gate1.passed, a.gate1.passed);
            assert.equal(JSON.stringify(b.samples[0].output), JSON.stringify(a.samples[0].output));
        }
    }));
}

test('#984 heuristicCandidate reads a string sample, or a list of strings, as it reads {name, text} ones (review r985e S2)', withEngine(async (t, bridge) => {
    for (const rows of [
        ['/ip address', ' interface=198.51.100.9/24 name=static address=up', ' interface=core 9 name=sfp1 address=no', '', ' interface=auto address=lab rack 7', ' interface=yes name=sfp1 address=10ms', ' interface=40 name=core 9', ' interface=core address=10 pps'],
        [' 0 name=ether1 vlan-id=10 mtu=1500', ' 1 vlan-id=373', ' 2 name=ether3 vlan-id=20 mtu=1500'],
    ]) {
        const text = lines(rows);
        const objs = [{ name: 's0', text }];
        const a = await gc.heuristicCandidate(bridge, { samples: objs }, objs);
        const b = await gc.heuristicCandidate(bridge, { samples: objs }, text);
        const c = await gc.heuristicCandidate(bridge, { samples: objs }, [text]);
        assert.equal(b.keyValue, a.keyValue);
        assert.equal(b.template, a.template);
        assert.equal(c.keyValue, a.keyValue);
        assert.equal(c.template, a.template);
    }
}));

// ---- Round 7 (review r985f): a key gate 1 won't take as literal text
// ("port_1", "ge-0/0/1") is captured as <name>_key, a typed capture that
// anchors the line, so gate 1's catch-all rule never fails a joined row of
// such a key whose value runs to the end of the line. Those rows read as
// generate-core/60 reads them, with no word before the key too.
for (const [label, rows, unseen] of [
    ['n6', ['port_1=lab rack', 'port_1=core link'], ['port_1=core link 7']],
    ['n7', ['port_1=up 1500', 'port_1=down 9000'], ['port_1=up 1500 x']],
    ['n11', [' rx_1=up 1500', ' rx_1=down 9000', ' rx_1=up 1400'], [' rx_1=up 1500 extra']],
    ['n12', ['ge-0/0/1=up 1500', 'ge-0/0/1=down 9000'], ['ge-0/0/1=up 1500 extra']],
    ['n13', ['slot/1=up 1500', 'slot/1=down 9000'], ['slot/1=up 1500 extra']],
    ['n14', ['Reqid_1=40b30053  -1407954565:1812', 'Reqid_1=50c41164  -2518065676:2923'], ['Reqid_1=50c41164  -2518065676:2923  9']],
]) {
    test(`#984.1 guard: one-pair rows of a key captured as <name>_key whose value would run to the end of the line are read as generate-core/60 reads them (${label})`, withEngine(async (t, bridge) => {
        const samples = [{ name: 's0', text: lines(rows) }];
        const r = await gc.heuristicCandidate(bridge, { samples }, samples);
        assert.equal(r.template, plain(samples), r.template);
        const a = await check(bridge, [lines(unseen)], plain(samples));
        const b = await check(bridge, [lines(unseen)], r.template);
        assert.equal(b.gate1.passed, a.gate1.passed);
        assert.equal(JSON.stringify(b.samples[0].output), JSON.stringify(a.samples[0].output));
    }));
}

// ---- Round 8 (review r985g): a joined one-pair row's words before the
// key are flags; on its line the flags capture takes as many words as the
// rows of that line hold there, no more. An unseen row with one more word
// before the key stays unmatched (loud), as on generate-core/60: by
// positions the extra word may be a flag or a column of its own.
for (const [label, rows, unseen] of [
    ['q2', ['1 eth0 state=up', '2 eth1 state=down'], ['3 eth0 x state=up']],
    ['q16', ['/interface', ' 0 R name=ether1 mtu=1500', ' 1 X name=ether2 mtu=9000', ' 2 R name=ether3', ' 3 X name=ether5'], ['/interface', ' 4 R lab name=ether4']],
    ['q17', ['eth0 port_1=up', 'eth1 port_1=down'], ['eth2 10G port_1=up']],
]) {
    test(`#984.1 guard: an unseen row with one more word before the key than a joined one-pair line holds stays loud, as on generate-core/60 (${label})`, withEngine(async (t, bridge) => {
        const samples = [{ name: 's0', text: lines(rows) }];
        const r = await gc.heuristicCandidate(bridge, { samples }, samples);
        assert.equal(r.gate1.passed, true, failures(r));
        const a = await check(bridge, [lines(unseen)], plain(samples));
        const b = await check(bridge, [lines(unseen)], r.template);
        assert.equal(a.gate1.passed, false, plain(samples));
        assert.equal(b.gate1.passed, false, `${r.template}\n${JSON.stringify(b.samples[0].output)}`);
    }));
}

// ---- Round 9 (review r985h): where the joined one-pair rows of a line hold
// different word counts before the key (1 and 2), positions can't tell a
// flag word from a column of its own, so the build is generate-core/60's:
// an unseen row with one more word before the key stays loud.
for (const [label, samples, unseen] of [
    ['m1', [['I XS mtu=ok ', 'D X mtu=down ', 'X R mtu=down ', '', 'eth0 mtu=198.51.100.9/24 ', 'eth1 mtu=9000 ', 'eth2 mtu=auto ', 'eth3 mtu=1500 ']], ['eth4 7 mtu=wlan ']],
    ['m2', [['/interface', '  I a/b=yes', '  XS a/b=40', '', '  XS X a/b=no', '  XS R a/b=no'], ['/interface', '  a/b=static', '  a/b=edge', '  a/b=ether1']], ['/interface', '  D 10G a/b=no']],
    ['m3', [['/interface', ' 3 D D q.len=edge', ' 4 I I q.len=ether2', ' 5 XS D q.len=core', '', ' 3 XS q.len=no', ' 4 D q.len=core a.b=static', ' 5 * a.b=1500', ' 6 I q.len=up']], ['/interface', ' 3 R q.len=no', ' 4 X x1 q.len=100']],
]) {
    test(`#984.1 guard: joined one-pair rows with different word counts before the key are read as generate-core/60 reads them, and an unseen row with one more word stays loud (${label})`, withEngine(async (t, bridge) => {
        const S = samples.map((rows, i) => ({ name: 's' + i, text: lines(rows) }));
        const r = await gc.heuristicCandidate(bridge, { samples: S }, S);
        assert.equal(r.template, plain(S));
        const a = await check(bridge, [lines(unseen)], plain(S));
        const b = await check(bridge, [lines(unseen)], r.template);
        assert.equal(a.gate1.passed, false, plain(S));
        assert.equal(b.gate1.passed, false, `${r.template}\n${JSON.stringify(b.samples[0].output)}`);
    }));
}

// ---- Round 10 (review r985i): the one-count rule holds per key and indent
// across the whole build, not per line. One-pair rows of the same key at
// the same indent that land in different lines or groups (a heading takes
// one run, a blank line or another sample starts the next) with different
// word counts before the key: positions can't tell an unseen row's extra
// word from a flag, so the build is generate-core/60's.
for (const [label, samples, unseen] of [
    ['n1', [['/ip address', ' * D a/b=static', ' X D a/b=sfp1', ' R I a/b=1500', '', ' X a/b=ok', ' * a/b=ok']], ['/ip address', ' I lab a/b=static']],
    ['n3', [['/ip address', ' * D a/b=static', ' X D a/b=sfp1', ' R I a/b=1500', '', ' X a/b=ok', ' * a/b=ok']], ['/ip address', ' X D a/b=sfp1', '', ' I lab a/b=static']],
    ['n5', [['/ip address', ' * D a/b=static', ' X D a/b=sfp1'], [' X a/b=ok', ' * a/b=ok']], ['/ip address', ' I lab a/b=static']],
    ['v402b', [['/ip address', ' * D a/b=static ', ' X D a/b=sfp1 ', ' R I a/b=1500 ', '', ' X a/b=ok ', ' * a/b=ok ']], ['/ip address', ' I a/b=static ', ' I lab a/b=198.51.100.9/24 ']],
]) {
    test(`#984.1 guard: one-pair rows of one key at one indent with different word counts before the key in different lines or samples are read as generate-core/60 reads them (${label})`, withEngine(async (t, bridge) => {
        const S = samples.map((rows, i) => ({ name: 's' + i, text: lines(rows) }));
        const r = await gc.heuristicCandidate(bridge, { samples: S }, S);
        assert.equal(r.template, plain(S));
        const a = await check(bridge, [lines(unseen)], plain(S));
        const b = await check(bridge, [lines(unseen)], r.template);
        assert.equal(b.gate1.passed, a.gate1.passed);
        assert.deepEqual(b.samples[0].output, a.samples[0].output);
    }));
}

// Indent is a position: one-pair rows of one key at two indents, each
// with one count (two words at indent 1, one at indent 2; review r985i
// n9), keep their reading. An unseen row at indent 1 with two words fits
// the only count seen there (n9, read as flags, as every one-count line
// is), and one at indent 2 with two words has one more than that indent
// holds, so it stays loud, as on generate-core/60 (n9b).
test('#984.1 guard: one-pair rows of one key at two indents keep one count each; an unseen row with one more word than its indent holds stays loud (n9b)', withEngine(async (t, bridge) => {
    const S = [{ name: 's0', text: lines(['/ip address', ' * D a/b=static', ' X D a/b=sfp1', ' R I a/b=1500', '', '  X a/b=ok', '  * a/b=ok']) }];
    const r = await gc.heuristicCandidate(bridge, { samples: S }, S);
    assert.equal(r.gate1.passed, true, failures(r));
    const b = await check(bridge, [lines(['/ip address', '  I lab a/b=static'])], r.template);
    assert.equal(b.gate1.passed, false, `${r.template}\n${JSON.stringify(b.samples[0].output)}`);
}));

// Rows the readings bring into a key=value group (here "  XS name=up
// descr=static", digit-free rows generate-core/60 leaves to the void group)
// leave the index reading of the group's other rows: where the words
// before the first key= are an index on some rows and not on others, the
// build is generate-core/60's, whether or not a row of one pair joined
// (fuzz984u seed 414: "  2: I vlan-id=100 ..." read as flags "2: I", one
// more wrong value than 60's).
test('#984 guard: rows the readings add to a key=value group leave the index of its other rows (fuzz984u seed 414)', withEngine(async (t, bridge) => {
    const S = [{ name: 's0', text: lines(['section 0', '  /interface', '  2: I vlan-id=100 type=sfp1 status=wlan', '  3 I vlan-id=198.51.100.9/24 type=ether1 status=static comment=no',
        '  4. I vlan-id=198.51.100.9/24 type=edge status=1500 comment=ether1', '', '  2. vlan-id=ether2 type=no status=up comment=up', '  3 vlan-id=ether1 type=1500 comment=ether1',
        '  4 vlan-id=core type=yes status=edge comment=ether2', '', '/interface', 'mtu=up status=198.51.100.9/24 mode=up disabled=sfp1', 'disabled=auto',
        'mtu=wlan status=up mode=auto disabled=no', '', 'section 2', '  /ip address', '  XS name=up descr=static', '  I speed=no name=static descr=auto']) }];
    const r = await gc.heuristicCandidate(bridge, { samples: S }, S);
    assert.equal(r.template, plain(S));
}));

// ---- Round 11 (review r985j): a join of one-pair rows and a line of
// multi-pair rows with open flags in one build. The join reads (or
// widens the type of) an unseen row 60 leaves unmatched, so the input
// passes gate 1 where 60 is loud, while the open flags read another
// unseen row's extra word before the keys as a flag, as 60 does: loud to
// silent. Where both are in the build, it is 60's (kvOpen, kvJoin).
for (const [label, samples, unseen] of [
    ['l414, kmp seed 414', [['eth0 dn n/m=edge rx/tx=yes', 'eth1 up n/m=no', 'eth2 dn n/m=9000 rx/tx=no', 'eth3 up n/m=static', '', 'R XS n/m=198.51.100.9/24', 'D I n/m=ok', 'I * rx/tx=yes']],
        ['XS XS lab n/m=1500 rx/tx=no', 'D * n/m=100 rx/tx=9000', 'XS n/m=down rx/tx=down']],
    ['l424, ktp seed 424: the join widens state to untyped', [['/ip address', ' 1  state=down name=edge type=ether1', ' 2\tcomment=198.51.100.9/24 state=down name=up', ' 3 comment=40', ' 4 state=edge type=198.51.100.9/24', '',
        ' 1  D comment=static\tstate=40\tname=9000  type=1500', ' 2  D comment=static\tstate=sfp1  name=198.51.100.9/24 type=no', ' 3\tR  state=40\tname=no  type=ok']],
        ['/ip address', ' 0 R A\tcomment=sfp1\tstate=edge name=static\ttype=sfp1']],
    ['f1, kip seed 434', [[' eth0 X d/c=up a/b=ether1', ' eth1 X d/c=9000', ' eth2 X d/c=wlan a/b=no', ' eth3 dn d/c=ok a/b=192.0.2.7']],
        [' eth4 dn A d/c=no a/b=ether2', ' eth5 X d/c=ether2', ' eth6 dn d/c=yes a/b=yes', ' eth7 dn d/c=down']],
    ['r2, kmp seed 441', [['0 * D a/b=wlan rx/tx=down d/c=no', '1 D I a/b=1500', '2 R * a/b=9000', '3 I X a/b=198.51.100.9/24 rx/tx=100 d/c=up'], ['1 D a/b=192.0.2.7 rx/tx=wlan', '2 R a/b=40 rx/tx=100']],
        ['3 X D a/b=edge', '4 X * 7 a/b=192.0.2.7 rx/tx=static d/c=40', '5 D D a/b=ok rx/tx=9000 d/c=ether2']],
    ['r5, kx seed 444', [['Interfaces:', ' eth0 a.b=down if.x=100 st.up=static', ' eth1 a.b=10ms if.x=9000 st.up=down', ' eth2 a.b=100 if.x=198.51.100.9/24 st.up=yes', '', ' eth3 a.b=static', ' eth4 a.b=192.0.2.7']],
        ['Interfaces:', ' eth5 7 a.b=ether1 if.x=sfp1 st.up=40', ' eth6 a.b=1500', ' eth7 a.b=up']],
    ['h5b, review r985h', [[' 0 R name=a mtu=1500', ' 1 X name=b mtu=9000', ' 2 R name=c', ' 3 X name=d']], [' 4 name=e mtu=1500']],
]) {
    test(`#984.1 guard: a join of one-pair rows and a line of multi-pair rows with open flags in one build read as generate-core/60 reads them (${label})`, withEngine(async (t, bridge) => {
        const S = samples.map((rows, i) => ({ name: 's' + i, text: lines(rows) }));
        const r = await gc.heuristicCandidate(bridge, { samples: S }, S);
        assert.equal(r.template, plain(S));
        const a = await check(bridge, [lines(unseen)], plain(S));
        const b = await check(bridge, [lines(unseen)], r.template);
        assert.equal(b.gate1.passed, a.gate1.passed);
        assert.deepEqual(b.samples[0].output, a.samples[0].output);
    }));
}

// ---- Round 11, raw leftovers of the round-11 sweep (loud on
// generate-core/60, silent on 56c98577). A joined row with words before
// its key, whose key ends another row's keys, is 60's (u463: an unseen
// "vlan-id=10ms" read as the index of "{{ index }} status=");
// one key's one-pair rows with different word counts before it at two
// indents are 60's (ki462: "  eth2 10G n/m=no" read as flags "eth2 10G").
test('#984.1 guard: a key=value row with no index stays unmatched where 60 leaves it so, not read with its key= word as the index (fuzz984u seed 463)', withEngine(async (t, bridge) => {
    const S = [{ name: 's0', text: lines(['0: XS disabled=9000', '1 R disabled=yes', '2: XS descr=core', '', 'Interfaces:', '1 vlan-id=no status=198.51.100.9/24', '2 status=no', '3. vlan-id=9000 status=up', '4. vlan-id=wlan', '',
        '0 vlan-id=10ms status=wlan', '1. vlan-id=198.51.100.9/24 status=yes', '2. vlan-id=core status=yes', '3 status=core']) }];
    const r = await gc.heuristicCandidate(bridge, { samples: S }, S);
    const unseen = lines(['vlan-id=10ms status=ether1', '44 vlan-id=40 status=ether1']);
    const a = await check(bridge, [unseen], plain(S));
    assert.equal(a.gate1.passed, false);
    assert.equal(r.template, plain(S));
    const b = await check(bridge, [unseen], r.template);
    assert.equal(b.gate1.passed, false);
}));

test('#984.1 guard: one key\'s one-pair rows with different word counts before it at two indents read as generate-core/60 (fuzz984ki seed 462)', withEngine(async (t, bridge) => {
    const S = [{ name: 's0', text: lines(['  D D n/m=core ', '  * D n/m=100 ', '  * * n/m=edge ']) }, { name: 's1', text: lines([' eth0 n/m=core ', ' eth1 n/m=198.51.100.9/24 ']) }];
    const r = await gc.heuristicCandidate(bridge, { samples: S }, S);
    assert.equal(r.template, plain(S));
    const unseen = lines(['  eth2 10G n/m=no ']);
    const a = await check(bridge, [unseen], plain(S));
    const b = await check(bridge, [unseen], r.template);
    assert.equal(b.gate1.passed, a.gate1.passed);
    assert.deepEqual(b.samples[0].output, a.samples[0].output);
}));

// ---- Round 12 (review r985k). M1: a joined line whose index is not typed
// an integer ("3." with "4.") takes an unseen row's first key= word as its
// index wherever the joined key sits in another row's keys, where 60
// leaves the row loud; such a build is 60's. M2: the readings must not
// leave to the void group a key=value row 60's build reads.
for (const [label, rows, unseen] of [
    ['d1m, review r985k', ['1 vlan-id=no status=198.51.100.9/24 mtu=1500', '2 status=no', '3. vlan-id=9000 status=up mtu=9000', '4. status=core', '5 vlan-id=core status=yes mtu=40'],
        ['vlan-id=10ms status=ether1', '6 vlan-id=40 status=ether1 mtu=1500']],
    ['d2, review r985k', ['Interfaces:', '1 status=no vlan-id=198.51.100.9/24', '2 status=no', '3. status=up vlan-id=9000', '4. status=wlan', '', '0 status=wlan vlan-id=10ms', '1. status=yes vlan-id=198.51.100.9/24', '3 status=core'],
        ['mtu=10ms status=ether1', '44 status=ether1 vlan-id=40']],
    ['p1, review r985k', ['1 vlan-id=no status=198.51.100.9/24 mtu=1500', '2 status=no', '3. vlan-id=9000 status=up mtu=9000', '4. status=core', '5 vlan-id=core status=yes mtu=40'],
        ['7. status=edge', 'name=x1 vlan-id=10ms status=up mtu=1500']],
]) {
    test(`#984.1 guard: joined rows with an index not typed an integer read as generate-core/60, an unseen key= word not taken as the index (${label})`, withEngine(async (t, bridge) => {
        const S = [{ name: 's0', text: lines(rows) }];
        const r = await gc.heuristicCandidate(bridge, { samples: S }, S);
        const a = await check(bridge, [lines(unseen)], plain(S));
        assert.equal(a.gate1.passed, false);
        assert.equal(r.template, plain(S));
        const b = await check(bridge, [lines(unseen)], r.template);
        assert.equal(b.gate1.passed, false);
        assert.deepEqual(b.samples[0].output, a.samples[0].output);
    }));
}

for (const [label, rows] of [
    ['s1b, review r985k', ['/ip address', ' rx/tx=10 pps status=1500', ' status=198.51.100.9/24', ' rx/tx=no status=down', ' rx/tx=ether1 status=ok', ' rx/tx=static status=a b']],
    ['fuzz984kf seed 472', ['/ip address', ' rx/tx=10 pps status=1500', ' status=198.51.100.9/24', ' rx/tx=no status=down', '', ' rx/tx=ether1 status=ok', ' rx/tx=static status=a b']],
]) {
    test(`#984.1 guard: key=value rows generate-core/60 reads are not left to the void group by the readings (${label})`, withEngine(async (t, bridge) => {
        const S = [{ name: 's0', text: lines(rows) }];
        const r = await gc.heuristicCandidate(bridge, { samples: S }, S);
        assert.equal(r.template, plain(S));
        const a = await check(bridge, [lines(rows)], plain(S));
        const b = await check(bridge, [lines(rows)], r.template);
        assert.ok(JSON.stringify(a.samples[0].output).includes('ether1'));
        assert.deepEqual(b.samples[0].output, a.samples[0].output);
    }));
}
