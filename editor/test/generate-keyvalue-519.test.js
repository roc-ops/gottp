// Tests for the Generate heuristic's key=value rows (#519 follow-up): a key
// with a digit ("l2mtu=") is literal text on a line that matches two or
// more sample lines, the line written _exact_ so TTP reads its digits as
// written; a line that matches one sample line keeps the key captured as
// <name>_key. Run from the repo root:
//   node --test editor/test/*.test.js
// Rows are made up in the shape of mikrotik_routeros interface print terse
// (ntc-templates, public, Apache 2.0), with locally administered MACs.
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
function records(r, i = 0) {
    const out = r.samples[i].output;
    const top = Array.isArray(out) ? out[0] : out;
    const lists = Object.values(top || {}).filter(Array.isArray);
    assert.equal(lists.length, 1, JSON.stringify(top));
    return lists[0];
}
const dataLines = tpl => tpl.replace(/<group void="">\n[\s\S]*?\n<\/group>\n/, '').split('\n').filter(l => /\{\{/.test(l));

const ROWS = [
    ' 0 R  name=ether1 type=ether mtu=1500 l2mtu=1598 max-l2mtu=9216 mac-address=02:34:56:78:90:AA',
    ' 1 R  name=ether2 type=ether mtu=1500 l2mtu=1598 max-l2mtu=9216 mac-address=02:34:56:78:90:AB',
    ' 2 R  name=ether3 type=ether mtu=9000 l2mtu=9092 max-l2mtu=9216 mac-address=02:34:56:78:90:AC',
    ' 3 R  name=wlan1 type=wlan mtu=1500 mac-address=02:34:56:78:90:AD',
    '',
].join('\n');

test('a key with a digit on a line that matches 2+ rows is literal text, the line _exact_ (#519)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(ROWS);
    const line = dataLines(tpl).find(l => l.includes('l2mtu='));
    assert.ok(line, tpl);
    assert.match(line, / l2mtu=\{\{ l2mtu /, tpl);
    assert.match(line, / max-l2mtu=\{\{ max_l2mtu /, tpl);
    assert.match(line, /\| _exact_/, tpl);
    assert.doesNotMatch(tpl, /_key\b/, tpl);
    const r = await check(bridge, [ROWS], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.equal(recs.length, 4, JSON.stringify(recs));
    assert.equal(String(recs[2].l2mtu), '9092');
    assert.equal(String(recs[2].max_l2mtu), '9216');
    assert.ok(recs.every(x => !Object.keys(x).some(k => k.endsWith('_key'))), JSON.stringify(recs));
    // The line without the digit keys has no digits outside its captures,
    // so it is not made _exact_.
    assert.doesNotMatch(dataLines(tpl).find(l => !l.includes('l2mtu')), /_exact_/, tpl);

    // An unseen row whose key differs only in its digits ("l3mtu=") is
    // not read as l2mtu: the _exact_ line doesn't match it.
    const unseen = ' 4 R  name=ether5 type=ether mtu=1500 l3mtu=1598 max-l2mtu=9216 mac-address=02:34:56:78:90:AE\n';
    const r2 = await check(bridge, [unseen], tpl);
    const recs2 = JSON.stringify(r2.samples[0].output);
    assert.doesNotMatch(recs2, /"l2mtu"/, recs2);
}));

test('a key with a digit on a line that matches one row stays captured as <name>_key (#519)', withEngine(async (t, bridge) => {
    const rows = [
        ' 0 R  name=ether1 type=ether mtu=1500 l2mtu=1598 mac-address=02:34:56:78:90:AA',
        ' 1 R  name=wlan1 type=wlan mtu=1500 mac-address=02:34:56:78:90:AD',
        ' 2 R  name=wlan2 type=wlan mtu=1500 mac-address=02:34:56:78:90:AE',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(rows);
    assert.match(tpl, /\{\{ l2mtu_key \| re\("l2mtu"\) \}\}=/, tpl);
    assert.doesNotMatch(tpl, /_exact_/, tpl);
    const r = await check(bridge, [rows], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
}));

test('a key with a digit is literal only where every line holding it matches 2+ rows, so its field is the same in every record (#519)', withEngine(async (t, bridge) => {
    // l2mtu= sits on two lines: one matching two rows, one matching one.
    const rows = [
        ' 0 R  name=ether1 type=ether mtu=1500 l2mtu=1598 mac-address=02:34:56:78:90:AA',
        ' 1 R  name=ether2 type=ether mtu=1500 l2mtu=1598 mac-address=02:34:56:78:90:AB',
        ' 2 R  name=ether3 type=ether l2mtu=1598 mac-address=02:34:56:78:90:AC',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(rows);
    const lines = dataLines(tpl).filter(l => l.includes('l2mtu'));
    assert.equal(lines.length, 2, tpl);
    lines.forEach(l => assert.match(l, /\{\{ l2mtu_key \| re\("l2mtu"\) \}\}=/, tpl));
    const r = await check(bridge, [rows], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
}));

// Review r983a: a key gate 1 would not accept as literal text (a word with
// a digit but no letter, or a MAC-shaped word) stays captured, so gate 1
// passes and the records are those of generate-core/59.
const kvRows = key => [0, 1, 2].map(i => ` ${i} name=ether${i + 1} ${key}=${['up', 'down', 'up'][i]} mtu=${[1500, 1500, 9000][i]}`).join('\n') + '\n';
for (const key of ['port_1', 'tx_queue_0_packets', 'slot/1', 'ge-0/0/1', 'fa16.3e00.0001']) {
    test(`a key=value key gate 1 won't take as literal ("${key}=") stays a <name>_key capture (#519, r983a)`, withEngine(async (t, bridge) => {
        assert.equal(gc.literalKeyText(key), false);
        const rows = kvRows(key);
        const tpl = gc.heuristicTemplate(rows);
        assert.match(tpl, /_key \| re\(/, tpl);
        assert.doesNotMatch(tpl, /_exact_/, tpl);
        const r = await check(bridge, [rows], tpl);
        assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
        const recs = records(r);
        assert.equal(recs.length, 3, JSON.stringify(recs));
        const field = Object.keys(recs[0]).find(k => !k.endsWith('_key') && recs.map(x => String(x[k])).join() === 'up,down,up');
        assert.ok(field, JSON.stringify(recs));
        assert.deepEqual(recs.map(x => String(x.mtu)), ['1500', '1500', '9000']);
        assert.ok(recs.every(x => Object.values(x).map(String).includes(key)), JSON.stringify(recs));
    }));
}

test('a key=value key whose every digit word has a letter ("tx_queue0_packets=") still goes literal (#519, r983a)', withEngine(async (t, bridge) => {
    assert.equal(gc.literalKeyText('tx_queue0_packets'), true);
    const rows = kvRows('tx_queue0_packets');
    const tpl = gc.heuristicTemplate(rows);
    assert.match(tpl, / tx_queue0_packets=\{\{/, tpl);
    assert.match(tpl, /\| _exact_/, tpl);
    assert.doesNotMatch(tpl, /_key\b/, tpl);
    const r = await check(bridge, [rows], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    assert.deepEqual(records(r).map(x => String(x.tx_queue0_packets)), ['up', 'down', 'up']);
}));

// literalKeyText mirrors gate 1's literalWordFree (parser/gate1.go): for
// each key, a hand-written template with the key as literal text passes
// gate 1 exactly when literalKeyText says it may be literal.
test('literalKeyText agrees with gate 1 on which keys may be literal text (#519, r983a)', withEngine(async (t, bridge) => {
    const keys = ['l2mtu', 'max-l2mtu', 'tx_queue0_packets', 'rx-q0.drops', '802.1p', 'v6.0', 'ipv4', '1g-speed', 'a1b2c3',
        'port_1', 'tx_queue_0_packets', 'slot/1', 'ge-0/0/1', 'fa16.3e00.0001', 'a1b2.c3d4.e5f6', '0x1f', '0X1F', '1.5', 'x/2/y', 'q_0x1'];
    for (const key of keys) {
        const rows = kvRows(key);
        const tpl = `<group name="rows*">\n {{ idx | DIGIT | _exact_ }} name={{ name }} ${key}={{ state }} mtu={{ mtu | DIGIT }}\n</group>\n`;
        const r = await check(bridge, [rows], tpl);
        const digitFail = r.gate1.failures.some(f => f.rule === 'uncaptured-digits');
        assert.equal(!digitFail, gc.literalKeyText(key), `${key}: ${failures(r)}`);
        assert.ok(!r.gate1.failures.some(f => f.rule !== 'uncaptured-digits'), `${key}: ${failures(r)}`);
    }
}));
