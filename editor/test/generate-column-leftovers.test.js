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
/** firsts lists each record's first cell: its table's first column, or the value of a one-word line read as base reads it. */
const firsts = (recs, key) => recs.map(x => x[key] ?? x.value).sort();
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
    // The leading one-word rows are read as base reads them (a record of
    // their own, "value"), never voided and never as a row of the table.
    for (const [i, nm] of [[0, 'gxki0'], [1, 'gxhr4']]) {
        const mine = await parse(bridge, tpl, samples[i].text);
        assert.deepEqual(mine.unmatched, [], tpl);
        assert.ok(mine.recs.some(x => x.value === nm), nm + ' ' + JSON.stringify(mine.recs) + '\n' + tpl);
        assert.ok(!mine.recs.some(x => x.name === nm), nm + ' ' + JSON.stringify(mine.recs) + '\n' + tpl);
    }
}));

// Review r901a M1: a table whose samples start with a one-word row. Each
// such row, seen or unseen, first or last, is read as base reads a one-word
// line (a "value" record of its own) or left unmatched; never consumed
// silently.
// Before: the leading rows became void literal lines ("Gi1/0/1 {{ _start_ }}")
// that also matched "Gi2/0/5" with no record and no unmatched line.
test('#875 review M1: leading one-word rows are read as value records; an unseen one-word row, first or last, is read or loud, never silently consumed', withEngine(async (t, bridge) => {
    const H = 'Interface        Vlan   Speed   Description';
    const samples = named([
        lines(H, 'Gi1/0/1', 'Gi1/0/2          10     1000    uplink', 'Gi1/0/3          20     100     printer'),
        lines(H, 'Gi1/0/9', 'Gi1/0/10         30     10      cam'),
    ]);
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /^Gi1\/0\/\d+ \{\{ _start_ \}\}$/m, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const unseen = [
        lines(H, 'Gi2/0/5', 'Gi2/0/6          40     1000    lab'),
        lines(H, 'Gi1/0/1', 'Gi1/0/2          10     1000    uplink'),
        lines(H, 'Gi1/0/4          10     1000    uplink', 'Gi1/0/5'),
        samples[0].text,
        samples[1].text,
    ];
    for (const text of unseen) {
        const { recs, unmatched } = await parse(bridge, tpl, text);
        text.trimEnd().split('\n').slice(1).forEach((l, i) => {
            const first = l.trim().split(/\s+/)[0];
            const read = recs.some(x => Object.values(x).map(String).includes(first));
            assert.ok(read || unmatched.includes(i + 2), `${first} lost silently\n${tpl}\n${JSON.stringify(recs)} ${JSON.stringify(unmatched)}`);
        });
    }
    const { recs } = await parse(bridge, tpl, samples[0].text);
    assert.ok(recs.some(x => x.value === 'Gi1/0/1'), JSON.stringify(recs));
    assert.ok(!recs.some(x => x.interface === 'Gi1/0/1'), JSON.stringify(recs));
}));

test('#875 review M1: in a table that starts with one-word rows, one-word rows further down and at its end are value records too; the table is pinned, so a value under the hidden OUT-ERR stays unmatched', withEngine(async (t, bridge) => {
    const hdr = 'NAME     Oper Mode    OUT-ERR';
    const samples = named([
        lines(hdr, 'e0aep0', 'gxnf1    60198', 'poev2'),
        lines(hdr, 'e0auy3', 'powj4    11', 'tems5', 'poax6    6770'),
    ]);
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\("Oper Mode"\)/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    for (const [i, names] of [[0, ['e0aep0', 'gxnf1', 'poev2']], [1, ['e0auy3', 'powj4', 'tems5', 'poax6']]]) {
        const { recs, unmatched } = await parse(bridge, tpl, samples[i].text);
        assert.deepEqual(unmatched, [], tpl);
        assert.deepEqual(firsts(recs, 'name'), [...names].sort(), JSON.stringify(recs) + '\n' + tpl);
    }
    // Before: "zzrl9  …  47" under OUT-ERR read oper_mode=47.
    const { recs, unmatched } = await parse(bridge, tpl, lines(hdr, 'zqab7', 'e0agx8   551864', 'zzrl9                 47', 'tems9', 'zz1'));
    assert.deepEqual(unmatched, [4], JSON.stringify(recs) + '\n' + tpl);
    assert.deepEqual(firsts(recs, 'name'), ['e0agx8', 'tems9', 'zqab7', 'zz1'], JSON.stringify(recs));
}));

test('#875 review M1: a run of one-word rows between full rows of a table that starts with one is read as value records; the table is pinned, so a value under Slot is never read as Admin State', withEngine(async (t, bridge) => {
    const hdr = 'Unit  Admin State  Voice-Vlan Slot';
    const samples = named([
        lines(hdr, 'e0az0', 'gxao1 74           254', 'gxdm2', 'gxme3', 'tekq4 82911'),
        lines(hdr, 'tece5', 'pori6', 'zzuw7 88'),
    ]);
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\("Admin State"\)/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    for (const [i, names] of [[0, ['e0az0', 'gxao1', 'gxdm2', 'gxme3', 'tekq4']], [1, ['tece5', 'pori6', 'zzuw7']]]) {
        const { recs, unmatched } = await parse(bridge, tpl, samples[i].text);
        assert.deepEqual(unmatched, [], tpl);
        assert.deepEqual(firsts(recs, 'unit'), [...names].sort(), JSON.stringify(recs) + '\n' + tpl);
    }
    // Before: admin_state=28.
    const { recs, unmatched } = await parse(bridge, tpl, lines(hdr, 'gxst9                           28'));
    assert.deepEqual(unmatched, [2], JSON.stringify(recs) + '\n' + tpl);
}));

test('#875 review M1: a sample of one-word rows only, under the header\'s first cell, reads as base reads it (value records); an unseen value under Errors alone stays unmatched', withEngine(async (t, bridge) => {
    const hdr = 'Unit     Errors   Status';
    const samples = named([
        lines(hdr, 'e0aa1', 'gxbb2    41       ok', 'pocc3    7        down'),
        lines(hdr, 'zzdd4', 'teee5    903      ok'),
        lines(hdr, 'e0atf7', 'poov8'),
    ]);
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /\bcol\d\b/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    for (const [i, names] of [[0, ['e0aa1', 'gxbb2', 'pocc3']], [1, ['zzdd4', 'teee5']], [2, ['e0atf7', 'poov8']]]) {
        const { recs, unmatched } = await parse(bridge, tpl, samples[i].text);
        assert.deepEqual(unmatched, [], tpl);
        assert.deepEqual(firsts(recs, 'unit'), [...names].sort(), JSON.stringify(recs) + '\n' + tpl);
    }
    const { unmatched } = await parse(bridge, tpl, lines(hdr, 'gxen10            5'));
    assert.deepEqual(unmatched, [2], tpl);
}));

test('#875 review M1: a table of one-word samples and full rows stays pinned; its one-word rows read as value records; a value under the hidden admin_state is never read as TX-PKTS', withEngine(async (t, bridge) => {
    const hdr = 'Peer     TX-PKTS  admin_state';
    const samples = named([
        lines(hdr, 'zzxz0', 'zzin1', 'povw2', 'e0abj3', 'zzcl4'),
        lines(hdr, 'pozd5    tx-only', 'tefq6    tx-only', 'ethkc7'),
        lines(hdr, 'gxna8', 'ethqi9'),
    ]);
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\("TX-PKTS"\)/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const own = await parse(bridge, tpl, samples[1].text);
    assert.deepEqual(own.unmatched, [], tpl);
    assert.deepEqual(firsts(own.recs, 'peer'), ['ethkc7', 'pozd5', 'tefq6'], JSON.stringify(own.recs));
    // Before: tx_pkts=err.
    const { recs, unmatched } = await parse(bridge, tpl, lines(hdr, 'e0ala11           err'));
    assert.deepEqual(unmatched, [2], JSON.stringify(recs) + '\n' + tpl);
}));

test('#875 review M1: a leading one-word row ending one column before the next header ("zzpr3" under "Fan   RX-BYTES") still leaves the table recognised (header names)', withEngine(async (t, bridge) => {
    const hdr = 'Fan   RX-BYTES  TX-BYTES';
    const samples = named([
        lines(hdr, 'zzpr3', 'e0ab1 4410      77', 'gxcd2 9         60122'),
        lines(hdr, 'poqq4', 'tevv5 81        3'),
    ]);
    const tpl = gc.heuristicTemplate(samples);
    // Before: col1..col3.
    assert.doesNotMatch(tpl, /\bcol\d\b/, tpl);
    assert.match(tpl, /\{\{ fan[ |}][\s\S]*\{\{ rx_bytes[ |}]/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { recs, unmatched } = await parse(bridge, tpl, samples[0].text);
    assert.deepEqual(unmatched, []);
    assert.deepEqual(firsts(recs, 'fan'), ['e0ab1', 'gxcd2', 'zzpr3'], JSON.stringify(recs));
}));

test('#875 review M1: a one-word row in the middle of a table reads as before (base): "gi1/0/2" alone among Port Vlan Speed rows', withEngine(async (t, bridge) => {
    const samples = named([lines('Port    Vlan  Speed', 'gi1/0/1 10    1000', 'gi1/0/2', 'gi1/0/3 20    100', 'gi1/0/4 30    10')]);
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { recs, unmatched } = await parse(bridge, tpl, samples[0].text);
    assert.deepEqual(unmatched, []);
    for (const p of ['gi1/0/1', 'gi1/0/2', 'gi1/0/3', 'gi1/0/4']) {
        assert.ok(recs.some(x => Object.values(x).includes(p)), p + ' ' + JSON.stringify(recs) + '\n' + tpl);
    }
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

// Review r901a M2: a column whose other two-word cells stand apart
// ("core a" two spaces after the state) does not let a touching run skip
// the position proof. "admin down core b" has "down" a space before
// PEER's cells and header: whether state is "admin" or "admin down" is a
// guess, so gate 1 fails. Before, it passed with state="admin",
// peer="down core b".
test('#816 review M2: a two-word cell off its column\'s start fails gate 1 even where other two-word cells of the column stand apart', withEngine(async (t, bridge) => {
    const samples = named([lines('NAME    STATE  PEER', 'p1      up     core a', 'p2      admin down core b', 'p3      down   lab x')]);
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const { recs } = await parse(bridge, tpl, samples[0].text);
    assert.equal(r.gate1.passed, false, tpl + '\n' + JSON.stringify(recs));
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), JSON.stringify(r.gate1.failures));
}));

// Review r901b: a one-word row of a table that starts with one is read by a
// line outside the table (base's value line), never by a line of the
// table's first cell alone. That line read every one-word line of the
// input with a digit as a row of the table: a title, a prompt, a footer, a
// row of another table.
const OUTSIDE = [
    ['a title only the unseen input has', [lines('Port      Vlan    Speed', 'gi1', 'gi2       10      1000', 'gi3       20      100')],
        lines('sw2', 'Port      Vlan    Speed', 'gi7', 'gi8       40      1000'), ['sw2']],
    ['a prompt after the table', [lines('Port      Vlan    Speed', 'gi1', 'gi2       10      1000', 'gi3       20      100', 'sw1#')],
        lines('Port      Vlan    Speed', 'gi7', 'gi8       40      1000', 'sw2#'), ['sw1#', 'sw2#']],
    ['a footer after a blank line', [lines('Port      Vlan    Speed', 'gi1', 'gi2       10      1000', 'gi3       20      100')],
        lines('Port      Vlan    Speed', 'gi7', 'gi8       40      1000', '', 'Total5'), ['Total5']],
    ['a title over each sample', [lines('Unit1', 'Port      Vlan    Speed', 'gi1', 'gi2       10      1000'), lines('Unit2', 'Port      Vlan    Speed', 'gi4       10      1000', 'gi5')],
        lines('Unit3', 'Port      Vlan    Speed', 'gi7', 'gi8       40      1000'), ['Unit1', 'Unit2', 'Unit3']],
    ['a one-word row of a second table', [lines('Port      Vlan    Speed', 'gi1', 'gi2       10      1000', 'gi3       20      100', '', 'Vlan   Ports', '10     gi2', '20', '30     gi3')],
        lines('Port      Vlan    Speed', 'gi7', 'gi8       40      1000', '', 'Vlan   Ports', '40     gi8', '50'), ['20', '50']],
    ['an uptime block after the table', [lines('Port      Vlan    Speed', 'gi1', 'gi2       10      1000')],
        lines('Port      Vlan    Speed', 'gi8       40      1000', '', 'Uptime', '5d3h'), ['5d3h']],
];
for (const [what, texts, unseen, outside] of OUTSIDE) {
    test(`#875 review r901b: ${what} is never read as a row of a table that starts with a one-word row`, withEngine(async (t, bridge) => {
        const samples = named(texts);
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
        for (const text of [...texts, unseen]) {
            const { recs, unmatched } = await parse(bridge, tpl, text);
            const ls = text.split('\n');
            for (const o of outside) {
                const at = ls.indexOf(o) + 1;
                if (!at) continue;
                assert.ok(!recs.some(x => x.port === o), `${o} read as a port\n${tpl}\n${JSON.stringify(recs)}`);
                assert.ok(recs.some(x => Object.values(x).map(String).includes(o)) || unmatched.includes(at),
                    `${o} lost silently\n${tpl}\n${JSON.stringify(recs)} ${JSON.stringify(unmatched)}`);
            }
        }
    }));
}

test('#875 review r901b: ports with no description, over a second table of one-word rows ("Ch  Description" over Pq1…Pq8), are never read as that table\'s rows', withEngine(async (t, bridge) => {
    const text = lines(
        'Port      Description',
        '-------   -----------',
        'ze1       lab-a',
        'ze2       printer',
        'ze3',
        'ze4',
        'ze5       camera',
        'ze6',
        'ze7       socket_4/2',
        'ze8       ap',
        'ze9       socket_1/7',
        'ze10      uplink',
        '',
        'Ch        Description',
        '-------   -----------',
        ...[1, 2, 3, 4, 5, 6, 7, 8].map(i => 'Pq' + i),
    );
    const samples = named([text]);
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { recs, unmatched } = await parse(bridge, tpl, text);
    assert.deepEqual(unmatched, [], tpl);
    for (const p of ['ze3', 'ze4', 'ze6']) {
        assert.ok(!recs.some(x => x.ch === p), `${p} read as a Ch\n${tpl}\n${JSON.stringify(recs)}`);
        assert.ok(recs.some(x => Object.values(x).includes(p)), `${p} lost\n${tpl}\n${JSON.stringify(recs)}`);
    }
}));
