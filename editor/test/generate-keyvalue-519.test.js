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
