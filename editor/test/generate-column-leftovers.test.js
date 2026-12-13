// Tests for #875 (the fixed-width column leftovers of #846/#874) and #816
// (a multi-word cell spanning two header words). An unseen row is never
// read with a wrong value while the samples pass gate 1: the template pins
// the row's columns by position (column(), so an unseen row off its column
// stays unmatched), or gate 1 fails on the samples. Column membership is
// decided by header positions and spacing only. Everything runs through
// the real wasm engine.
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
const named = texts => texts.map((text, i) => ({ name: 's' + i, text }));
const check = (bridge, samples, tpl) => gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });

/** parse reads text with tpl: every flat record, and the lines no line matched (1-based). */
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

/** pad lays cells out under a header as the #838 sweep does: each cell at its header's start, pushed right past an overflow. */
const pad = (cols, cells) => {
    let s = '';
    for (const [h, at] of cols) {
        const v = cells[h];
        if (v == null) continue;
        s = s.padEnd(s.length && at <= s.length ? s.length + 1 : at) + v;
    }
    return s.replace(/\s+$/, '');
};
const table = (cols, rows) => lines(cols.reduce((s, [n, at]) => s.padEnd(at) + n, ''), ...rows.map(r => pad(cols, r)));

// #816: the #838 sweep's multi-word layouts. A cell of two single-spaced
// words ("admin down") under one header word, running under the next
// header word (tight) or not (wide, last). By position the two words can't
// be told apart from two cells, so gate 1 fails on the samples; before, the
// template passed and read "primary pool 6" as state="primary",
// count="pool 6".
const MULTI = {
    wide: [['NAME', 0], ['DESCR', 6], ['STATE', 20], ['COUNT', 28]],
    tight: [['NAME', 0], ['DESCR', 6], ['STATE', 13], ['COUNT', 20]],
    last: [['NAME', 0], ['COUNT', 6], ['STATE', 13], ['DESCR', 20]],
};
for (const [lname, cols] of Object.entries(MULTI)) {
    test(`#816 multi/${lname}: a two-word cell no header position proves fails gate 1; an unseen "primary pool" is never read under COUNT`, withEngine(async (t, bridge) => {
        const samples = named([table(cols, [
            { NAME: 'p0x1', DESCR: 'idle', STATE: 'up', COUNT: '1' },
            { NAME: 'p0x2', DESCR: 'ok', STATE: 'admin down', COUNT: '2' },
            { NAME: 'p0x3', DESCR: 'idle', STATE: 'down', COUNT: '3' },
        ])]);
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        const { recs } = await parse(bridge, tpl, table(cols, [{ NAME: 'p9x1', DESCR: 'ok', STATE: 'primary pool', COUNT: '6' }]));
        assert.equal(r.gate1.passed, false, tpl + '\n' + JSON.stringify(recs));
        assert.ok(r.gate1.failures.some(f => f.rule === 'unmatched-line'), JSON.stringify(r.gate1.failures));
    }));
}

test('#816: a two-word cell whose dash rule fixes its column ("1000Base SFP" under Type) still passes and reads whole', withEngine(async (t, bridge) => {
    const hdr = ['Interface Name               Status   PVID Pri Speed/Duplex  Type         Trunk',
        '--------- ------------------ -------- ---- --- ------------- ------------ -----'];
    const samples = named([lines(...hdr,
        'Eth 1/ 1  lab-sw-a           Down        1   0 Auto          100TX        None',
        'Eth 1/ 2                     Up        730   0 Auto-100full  100TX        None',
        'Eth 1/25                     Up          1   0 Auto-1000full 1000Base SFP None',
        'Eth 1/26  core-b             Down        1   0 Auto          1000Base SFP None')]);
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { recs, unmatched } = await parse(bridge, tpl, lines(...hdr,
        'Eth 1/27  edge-c             Up          9   0 Auto-1000full 1000Base SFP None'));
    assert.deepEqual(unmatched, []);
    assert.ok(recs.some(x => x.name === 'edge-c' && x.type === '1000Base SFP' && x.speed_duplex === 'Auto-1000full'), JSON.stringify(recs));
}));

test('#875 item 1: a name running under the next header (ONERT) fails gate 1; before, "gx0u6580 46070" read 46070 as TX-PKTS', withEngine(async (t, bridge) => {
    const samples = named([
        lines('NAME  RX-PKTS TX-PKTS  STATE', 'e0a6576       46049    up', 'e0b6577       46056    down'),
        lines('NAME  RX-PKTS TX-PKTS  STATE', 'e1a6578 46056 46063    up', 'e1b6579 46063 46070    down'),
    ]);
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, tpl);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), JSON.stringify(r.gate1.failures));
}));

test('#875 item 2: a table whose samples start with a one-word row is still recognised and pinned; an unseen row under a hidden header is never read under its neighbour', withEngine(async (t, bridge) => {
    const hdr = 'NAME     Admin State  Errors  Duplex';
    const samples = named([
        lines(hdr, 'gxki0', 'e0afc1   8                    4850', 'pops2    70020                26763', 'tevr3    3559                 275'),
        lines(hdr, 'gxhr4', 'zzaa5    1321                 335', 'e0ahj6   6015                 7', 'e0alo7   57                   297301'),
    ]);
    const tpl = gc.heuristicTemplate(samples);
    // Before: the variables were col1..col3 and the row "ethdd13  53  9" read 9 under Duplex.
    assert.doesNotMatch(tpl, /\bcol\d\b/, tpl);
    assert.match(tpl, /column\("Duplex"\)/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { recs, unmatched } = await parse(bridge, tpl, lines(hdr, 'ethdd13  53                9'));
    assert.deepEqual(unmatched, [2], tpl + '\n' + JSON.stringify(recs));
    // The samples' own rows still read.
    const own = await parse(bridge, tpl, lines(hdr, 'zzab9    44                   812'));
    assert.deepEqual(own.unmatched, []);
    assert.ok(own.recs.some(x => x.name === 'zzab9' && x.duplex === 812), JSON.stringify(own.recs));
}));

test('#875 item 3: an end column under a plain-word name no sample fills (Speed) is pinned; an unseen value there is never read as Flaps', withEngine(async (t, bridge) => {
    const hdr = 'Unit    Flaps  Speed';
    const samples = named([
        lines(hdr, 'poor0   on', 'texu1   off'),
        lines(hdr, 'poza2   half', 'e0amx3  half', 'poew4   off'),
        lines(hdr, 'gxfs7   on', 'e0ajs8  half', 'ethvu9  auto'),
    ]);
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\("Flaps"\)/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { recs, unmatched } = await parse(bridge, tpl, lines(hdr, 'e0azm13        half'));
    assert.deepEqual(unmatched, [2], tpl + '\n' + JSON.stringify(recs));
    assert.ok(!recs.some(x => x.flaps === 'half'), JSON.stringify(recs));
}));

test('#875 item 3: "Configured Speed" filled under its last word only is pinned (gate 1 passes)', withEngine(async (t, bridge) => {
    const hdr = 'Port     Status   Configured Speed  Duplex';
    const samples = named([lines(hdr, 'te1      up                 1000   full', 'te2      down                100   half')]);
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\(/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { recs, unmatched } = await parse(bridge, tpl, lines(hdr, 'te3      up       10           1000 full'));
    assert.deepEqual(unmatched, [2], tpl + '\n' + JSON.stringify(recs));
}));

test('#875 item 5: a pinned table whose lines read rows of different word counts keeps its records in input order', withEngine(async (t, bridge) => {
    const text = lines('NAME     RX-PKTS   DROP-PKTS      Voice-Vlan',
        'pobb0                  54168      err',
        'ethlg1                441577      off',
        'zzri2                  74284',
        'poae3                 121190      off',
        'tegb4                    340');
    const samples = named([text]);
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\(/, tpl);
    assert.equal((tpl.match(/<group name="names\*"/g) || []).length, 1, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { recs } = await parse(bridge, tpl, text);
    assert.deepEqual(recs.map(x => x.name), ['pobb0', 'ethlg1', 'zzri2', 'poae3', 'tegb4'], tpl);
}));

test('#875: one-word rows inside a table (no description) read as before: every row is read and gate 1 passes', withEngine(async (t, bridge) => {
    const samples = named([lines('Port      Description', '-------   -----------',
        'fa1       lab-a', 'fa2       printer', 'fa3', 'fa4', 'fa5       camera', 'fa6', 'fa7       uplink')]);
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { recs, unmatched } = await parse(bridge, tpl, samples[0].text);
    assert.deepEqual(unmatched, []);
    const seen = recs.map(x => x.port || x.value).sort();
    assert.deepEqual(seen, ['fa1', 'fa2', 'fa3', 'fa4', 'fa5', 'fa6', 'fa7'].sort(), JSON.stringify(recs));
}));
