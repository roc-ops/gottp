// Tests for #846: an unseen row is never read with a wrong value while the
// samples pass gate 1, when a header column hides from the template's
// names. Three shapes: (A) a header column no sample fills, its name left
// out (#796), so an unseen value there is read under a neighbour's name;
// (B) a header name of several words where the samples fill only part
// ("tx_pkts_state", "rx_pkts_tx_pkts", "mtu_tx_pkts"); (C) a sample's first
// row taken as a second header line, so the table has no column() check.
// Each is either pinned by position (an unseen row off its column stays
// unmatched) or fails gate 1 on the samples. Decided by header and word
// positions only. Everything runs through the real wasm engine.
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: made-up names and numbers.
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

const lines = (...ls) => ls.join('\n') + '\n';
const check = (bridge, samples, tpl) => gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });

/** parse reads text with tpl: every record of every group, and the lines no line matched (1-based). */
async function parse(bridge, tpl, text) {
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    const blank = text.split('\n').map(l => l.trim() === '');
    const unmatched = p.sourceMap.Inputs.Default_Input.Lines
        .filter(L => !blank[L.LineNumber] && !(L.Matches || []).length).map(L => L.LineNumber + 1);
    const recs = [];
    const walk = v => {
        if (Array.isArray(v)) v.forEach(walk);
        else if (v && typeof v === 'object') {
            if (Object.values(v).every(x => typeof x !== 'object' || x === null)) recs.push(v);
            else Object.values(v).forEach(walk);
        }
    };
    walk(p.data);
    return { recs, unmatched };
}

/**
 * assertLoud holds the outcomes the owner accepts for an unseen row the
 * template can't read right: gate 1 fails on the samples, or the row is
 * left unmatched with no record of its name.
 */
async function assertLoud(bridge, samples, hdr, row) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    if (!r.gate1.passed) return;
    const { recs, unmatched } = await parse(bridge, tpl, lines(hdr, row));
    const name = row.trim().split(/\s+/)[0];
    assert.deepEqual(unmatched, [2], `${row}\n${tpl}\n${JSON.stringify(recs)}`);
    assert.deepEqual(recs.filter(x => Object.values(x).includes(name)), [], `${row}\n${tpl}`);
}

test('#846 A: a header column no sample fills is checked by position; an unseen value under it is never read as its neighbour', withEngine(async (t, bridge) => {
    const hdr = 'NAME  RX-PKTS TX-PKTS  STATE';
    const samples = [{ name: 's', text: lines(hdr, 'gxaa       50          down', 'gxab       51          up') }];
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\("RX-PKTS"\)/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { recs, unmatched } = await parse(bridge, tpl, lines(hdr, 'gxac          45       down'));
    assert.deepEqual(unmatched, [2], tpl + '\n' + JSON.stringify(recs));
    assert.ok(!recs.some(x => x.rx_pkts === 45), JSON.stringify(recs));
    // The samples' own rows still read as before.
    const own = await parse(bridge, tpl, lines(hdr, 'gxad       52          up'));
    assert.deepEqual(own.unmatched, []);
    assert.ok(own.recs.some(x => x.name === 'gxad' && x.rx_pkts === 52), JSON.stringify(own.recs));
}));

test('#846 A: a column no sample fills between two of a line\'s columns, a lower-case name too', withEngine(async (t, bridge) => {
    const hdr = 'NAME      Native-Vlan Voice-Vlan  STATE';
    const samples = [{ name: 's', text: lines(hdr, 'edge-a                      110  up', 'edge-b                      120  up') }];
    await assertLoud(bridge, samples, hdr, 'edge-c           30              up');
}));

test('#846 B (#847 review shape 1): a header cell "TX-PKTS STATE" filled under STATE only; an unseen row\'s MTU is never read as RX-PKTS', withEngine(async (t, bridge) => {
    const hdr = 'NAME  RX-PKTS  MTU  TX-PKTS STATE';
    const samples = [{ name: 's', text: lines(hdr, 'gxaa  50       12           up') }];
    await assertLoud(bridge, samples, hdr, 'poah           20   43      up');
}));

test('#846 B item 1: "rx_pkts_tx_pkts" filled under TX-PKTS only; an unseen RX-PKTS value is never read as TX-PKTS', withEngine(async (t, bridge) => {
    const hdr = 'NAME     RX-PKTS TX-PKTS STATE';
    const samples = [
        { name: 's0', text: lines(hdr, 'e0a1848          12953   up', 'e0b1849          12960   down') },
        { name: 's1', text: lines(hdr, 'e1a1850          12967   up', 'e1b1851                  down') },
    ];
    await assertLoud(bridge, samples, hdr, 'gx0u1852 12974           up');
}));

test('#846 B item 1: an unseen row with RX-PKTS only and a sample row "TX-PKTS STATE" read as one name', withEngine(async (t, bridge) => {
    const hdr = 'NAME     RX-PKTS TX-PKTS STATE';
    const samples = [{ name: 's', text: lines(hdr, 'ethgb    16              up', 'ethhb    5               down', 'ethib    4               up') }];
    await assertLoud(bridge, samples, hdr, 'ethmp            16      up');
}));

test('#846 B item 2: a merged multi-word "mtu_tx_pkts" fails gate 1; an unseen MTU is never read as RX-PKTS', withEngine(async (t, bridge) => {
    const hdr = 'NAME  RX-PKTS  MTU TX-PKTS  STATE';
    const samples = [
        { name: 's0', text: lines(hdr, 'e0a9416 65922  9000         up', 'e0b9417 65929  1500         down') },
        { name: 's1', text: lines(hdr, 'e1a9418 65936  5250 65943   up', 'e1b9419 65943  9000         down') },
    ];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, tpl);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), JSON.stringify(r.gate1.failures));
}));

test('#846 C (#847 review shape 2): a sample row taken as a second header line fails gate 1', withEngine(async (t, bridge) => {
    const hdr = 'NAME     RX-PKTS TX-PKTS STATE';
    const samples = [{ name: 's', text: lines(hdr, 'ethaa                    up', 'ethba    16              down', 'ethca                    up', 'ethda    8               down') }];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, tpl);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), JSON.stringify(r.gate1.failures));
}));

test('#875 item 3: a header name of plain words filled under its last word only is pinned (gate 1 passes)', withEngine(async (t, bridge) => {
    const hdr = 'Fan   Status  Configured Speed  Actual Speed';
    const samples = [{ name: 's', text: lines(hdr, '1/1   Ok                    50%           52%', '1/2   Ok                    50%           49%') }];
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\(/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
}));

test('#846: a table whose every column is filled keeps its line without a column() check; only lines for unseen row shapes are pinned (#971)', () => {
    const hdr = 'NAME  RX-PKTS TX-PKTS  STATE';
    const tpl = gc.heuristicTemplate([{ name: 's', text: lines(hdr, 'gxaa       50      7   down', 'gxab       51      8   up') }]);
    const data = tpl.split('\n').filter(l => l.startsWith('{{ name'));
    assert.doesNotMatch(data[0], /column\(/, tpl);
    assert.ok(data.length > 1 && data.slice(1).every(l => /column\(/.test(l)), tpl);
});

test('#846: a title line with a joined name over indented rows of many words passes gate 1 as on base (not a merged column)', withEngine(async (t, bridge) => {
    const samples = [{ name: 's', text: lines(
        'Extended IP access list edge-acl',
        '    10 permit udp object-group SRC_GROUP object-group DST_GROUP eq domain',
        '    20 permit tcp object-group SRC_GROUP eq snmp object-group DST_GROUP',
        '    30 permit tcp object-group SRC_GROUP object-group DST_GROUP',
        '    40 permit udp object-group SRC_GROUP host 192.0.2.3 eq domain',
        '    50 permit udp host 192.0.2.3 object-group DST_GROUP eq domain',
        '    60 permit tcp 192.0.2.0 0.0.0.255 eq snmp object-group DST_GROUP',
        '    70 permit tcp object-group SRC_GROUP host 192.0.2.3',
        '    80 permit SERVICE_GROUP object-group SRC_GROUP object-group DST_GROUP',
        '    90 permit SERVICE_GROUP host 192.0.2.3 object-group DST_GROUP') }];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.ok(!r.gate1.failures.some(f => f.rule === 'position-doubt'), JSON.stringify(r.gate1.failures) + '\n' + tpl);
}));

/**
 * assertPinned holds the outcome for a table a column() pin can read
 * safely: gate 1 passes, the unseen row is unmatched (no record of its
 * name), and a row like the samples' still reads.
 */
async function assertPinned(bridge, samples, hdr, row, ownRow) {
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\(/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { recs, unmatched } = await parse(bridge, tpl, lines(hdr, row));
    const name = row.trim().split(/\s+/)[0];
    assert.deepEqual(unmatched, [2], `${row}\n${tpl}\n${JSON.stringify(recs)}`);
    assert.deepEqual(recs.filter(x => Object.values(x).includes(name)), [], `${row}\n${tpl}`);
    const own = await parse(bridge, tpl, lines(hdr, ownRow));
    const ownName = ownRow.trim().split(/\s+/)[0];
    assert.deepEqual(own.unmatched, [], `${ownRow}\n${tpl}`);
    assert.ok(own.recs.some(x => Object.values(x).includes(ownName)), JSON.stringify(own.recs));
}

test('#846 A at the end: a joined header column after the last filled one is pinned; an unseen value under it is never read as its neighbour', withEngine(async (t, bridge) => {
    const hdr = 'NAME  RX-PKTS  TX-PKTS';
    const samples = [{ name: 's', text: lines(hdr, 'gxaa       50', 'gxab       51') }];
    await assertPinned(bridge, samples, hdr, 'gxac                45', 'gxad       52');
}));

test('#846 B mirror: a header cell "OUT-ERR DROP-PKTS" filled under OUT-ERR only; an unseen DROP-PKTS value is never read as Configured Speed', withEngine(async (t, bridge) => {
    const hdr = 'Fan     OUT-ERR DROP-PKTS  Configured Speed   STATE';
    const samples = [{ name: 's', text: lines(hdr, 'e0aup0    39323            7', 'zzcn1         8            6', 'e0alu2      686            50893') }];
    await assertLoud(bridge, samples, hdr, 'zzpj6     85257    314267');
}));

test('#846 B mirror: a header cell "Speed RX-PKTS" filled under Speed only; an unseen RX-PKTS value is never read as Status', withEngine(async (t, bridge) => {
    const hdr = 'Unit      Speed RX-PKTS Status';
    const samples = [{ name: 's', text: lines(hdr, 'poxa0     off               78', 'ethkf1    up                16') }];
    await assertLoud(bridge, samples, hdr, 'tezi6     err     13781');
}));

test('#846: a last column often empty but filled in some sample stays as it was (no pin, gate 1 passes)', withEngine(async (t, bridge) => {
    const hdr = 'NAME  RX-PKTS  TX-PKTS';
    const samples = [{ name: 's', text: lines(hdr, 'gxaa       50', 'gxab       51       7', 'gxae       53') }];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
}));
