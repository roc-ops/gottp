// Leftovers of #932 and #813 for same-width "|" tables (#944, #924): the
// shapes that stay loud, and the known limits, each pinned with its twin.
// Each twin is laid out with the same positions, spacing, rules and blank
// lines, and differs only in cell text, which Generate never uses to decide
// a header or a table's rows. So a reading that made one twin right would
// read the other wrong, silently: those shapes stay loud (or, where both
// read the same and no value is lost, as they are).
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented.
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

const sample = (name, lines) => ({ name, text: lines.join('\n') + '\n' });
const run = async (bridge, lines) => {
    const samples = [sample('s', lines)];
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { tpl, r, out: r.samples[0].output };
};
function records(v, out = []) {
    if (Array.isArray(v)) v.forEach(x => records(x, out));
    else if (v && typeof v === 'object') {
        const leaves = Object.values(v).filter(x => typeof x !== 'object' || x === null);
        if (leaves.length) out.push(v);
        Object.values(v).forEach(x => x && typeof x === 'object' && records(x, out));
    }
    return out;
}
const has = (rec, vals) => vals.every(x => Object.values(rec).map(String).includes(String(x)));

// --- #944 item 4: three scoped tables whose row lines overlap: loud -------
//
// Each table is scoped (its group starts on its own header and ends on the
// others'), but one table's row line also matches another's rows, so on a
// lanes row the fans group's row line matches too and TTP drops it (that
// table is closed): gate 1 counts the dropped match as a double match.
// Exempting such a dropped match was tried (gottp and Python TTP agree on
// the samples, each row under its own header) and taken out: with rows that
// read each other's rows, an unseen same-width table between the known ones
// (#944 item 2) is read into whichever scoped group is open, so inputs loud
// before got a passing template that reads that table's rows wrong, with
// nothing to show it (sweep944 B2 "between": 6 of 62 loud inputs, seed 944).
// No line of the template sees the unseen table's header, so no structural
// rule tells those inputs apart: they stay loud.
const W = 8;
const row = cs => '|' + cs.map(c => ' ' + c.padEnd(W - 1)).join('|') + '|';
const rule = (n, ch, j) => j + Array(n).fill(ch.repeat(W)).join(j) + j;
function table(style, head, rows) {
    const n = head.length;
    if (style === 'md') return [row(head), rule(n, '-', '|'), ...rows.map(row), ''];
    const top = rule(n, '-', '+');
    return [top, row(head), rule(n, '=', '+'), ...rows.map(row), top, ''];
}
const THREE = [[['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]], [['Fan', 'Status'], [['fan1', 'ok'], ['fan2', 'failed']]], [['Lane', 'Rate'], [['7/1', '25G'], ['7/2', '10G']]]];
for (const style of ['md', 'eq']) {
    test(`#944 item 4 (${style}): three scoped tables whose rows overlap stay loud (double-match)`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, THREE.flatMap(x => table(style, ...x)));
        assert.match(tpl, /\| Lane \| Rate \| \{\{ _start_ \}\}/, tpl);
        assert.equal(r.gate1.passed, false, tpl);
        assert.ok(r.gate1.failures.every(f => f.rule === 'double-match'), JSON.stringify(r.gate1.failures));
    }));
    // With the table whose rows the others' row lines read first, no closed
    // group has started where its rows are (gottp records a dropped match
    // only for a group that started), gate 1 passes, as on base, and each
    // row is read under its own header.
    test(`#944 item 4 (${style}): the same tables, lanes first, read each row under its own header where gate 1 passes`, withEngine(async (t, bridge) => {
        const ord = [THREE[2], THREE[0], THREE[1]];
        const { tpl, r, out } = await run(bridge, ord.flatMap(x => table(style, ...x)));
        if (!r.gate1.passed) return;
        const keys = Object.keys(out[0] || {});
        for (const [h, rows] of ord) {
            const homes = keys.filter(k => records(out[0][k]).some(x => rows.some(R => has(x, R))));
            assert.equal(homes.length, 1, h + ' ' + JSON.stringify(out) + '\n' + tpl);
            for (const R of rows) assert.ok(records(out[0][homes[0]]).some(x => has(x, R)), R + ' ' + JSON.stringify(out));
            assert.ok(!records(out).some(x => has(x, h)), JSON.stringify(out));
        }
    }));
}

// --- #944 item 5: scoped tables nested in a section: loud ---------------
//
// Only top-level groups are wrapped in a scoping "_" group. Wrapping a
// nested one isn't sound: Python TTP doesn't scope a "_" group (or a named
// wrapper) nested in a section group (the second table's rows are read
// into the first, and the second table's header is never matched), so
// gottp and Python TTP would disagree. The rows stay unmatched.
test('#944 item 5: same-width tables nested in a section stay loud, no row read under another header', withEngine(async (t, bridge) => {
    const ind = l => (l ? '  ' + l : l);
    const sec = (name, sensors, fans) => [name, ...table('md', ['Sensor', 'Temp'], sensors).map(ind), ...table('md', ['Fan', 'Status'], fans).map(ind)];
    const lines = [...sec('Chassis 1:', [['inlet', '31'], ['outlet', '38']], [['fan1', 'ok'], ['fan2', 'failed']]), ...sec('Chassis 2:', [['inlet', '33']], [['fan1', 'ok']])];
    const { tpl, r, out } = await run(bridge, lines);
    assert.equal(r.gate1.passed, false, tpl);
    const recs = records(out);
    assert.ok(!recs.some(x => has(x, ['fan1', 'ok']) && ('sensor' in x || 'temp' in x)), JSON.stringify(out));
}));

// --- #924 items 1 to 3: a block of one row framed alone ------------------
const F = '+------+------+', E = '+======+======+';
const PORT = ['+------+------+', '| Port | Speed|', '+------+------+', '| 1/1  | 10G  |', '+------+------+', ''];
const PORT_EQ = ['+------+------+', '| Port | Speed|', E, '| 1/1  | 10G  |', '| 1/2  | 1G   |', F];

// Item 1 (S5): a header-only table framed by "+---+" after a blank line
// is laid out exactly as a one-row framed table (twin: "| 1/9 | 1G |").
// Both read as one table's rows; the header-only table has no values, and
// nothing is lost: "Vlan | Name" isn't a row of the first table.
test('#924 item 1 (S5, known limit): a header-only "+---+" table after a blank line holds no value', withEngine(async (t, bridge) => {
    const { tpl, r, out } = await run(bridge, [...PORT, F, '| Vlan | Name |', F]);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const recs = records(out);
    assert.ok(recs.some(x => has(x, ['1/1', '10G'])), JSON.stringify(out));
    assert.ok(!recs.some(x => has(x, ['Vlan', 'Name'])), JSON.stringify(out));
}));
test('#924 item 1 twin (S5): a one-row "+---+" block after a blank line is read as a row', withEngine(async (t, bridge) => {
    const { tpl, r, out } = await run(bridge, [...PORT, F, '| 1/9  | 1G   |', F]);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const recs = records(out);
    for (const R of [['1/1', '10G'], ['1/9', '1G']]) assert.ok(recs.some(x => has(x, R)), R + ' ' + JSON.stringify(out));
}));

// Item 2 (C4): a row framed alone right under a "+===+" table's closing
// frame is a continuation row after a break, or a header-only table of the
// table's width (twin): both read as a row would put "Vlan | Name" in the
// ports. Loud.
for (const [name, line] of [['C4, continuation row', '| 1/3  | 25G  |'], ['C4 twin, header-only table', '| Vlan | Name |']]) {
    test(`#924 item 2 (${name}): a row framed alone under a "+===+" table stays loud`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, [...PORT_EQ, F, line, F]);
        assert.equal(r.gate1.passed, false, tpl);
    }));
}

// Item 3 (C5b): a lone row over "+===+" after a framed table is a total
// row, or a header-only table (twin). Loud.
for (const [name, line] of [['C5b, total row', '| Total| 1    |'], ['C5b twin, header-only table', '| Vlan | Name |']]) {
    test(`#924 item 3 (${name}): a lone row over "+===+" beside a table stays loud`, withEngine(async (t, bridge) => {
        const { tpl, r } = await run(bridge, [...PORT, line, E]);
        assert.equal(r.gate1.passed, false, tpl);
    }));
}

// --- Every-row framed tables with a row right under each header ----------
//
// Three tables of one width, every row between plain "+---+" rules, each
// with one row framed right under its header: a header over a plain rule
// stands as a row on top of a page does (#918 item 2), so the headers are
// read as rows of one header-less table with gate 1 passing. Base reads
// them so too (sweep944 B3/plf). A known limit: by positions, rules and
// spacing the headers are the rows of #813 r912b M2d, which must be read.
test('#918 item 2 known limit (#944 sweep B3/plf): every-row framed tables, a row under each header: every row read', withEngine(async (t, bridge) => {
    const ef = (h, rows) => ['+----------+----------+', ...[h, ...rows].flatMap(R => ['| ' + R.map(c => c.padEnd(9)).join('| ') + '|', '+----------+----------+']), ''];
    const tables = [[['Vlan', 'Desc'], [['Sum', '22'], ['eth1', 'down']]], [['Intf', 'Mode'], [['Sum', '37'], ['side', 'failed']]], [['Peer', 'Desc'], [['Sum', '80'], ['mgmt', '36'], ['rear', '53']]]];
    const { tpl, r, out } = await run(bridge, tables.flatMap(([h, rows]) => ef(h, rows)));
    if (!r.gate1.passed) return; // loud is fine
    const recs = records(out);
    for (const [, rows] of tables) for (const R of rows) assert.ok(recs.some(x => has(x, R)), R + ' ' + JSON.stringify(out) + '\n' + tpl);
}));
test('#918 item 2 known limit (#944 sweep B3/plf): the headers of every-row framed tables are read as rows', { todo: 'known limit (#918 item 2): over a plain "+---+" rule a header stands as a row on top of a page does' }, withEngine(async (t, bridge) => {
    const ef = (h, rows) => ['+----------+----------+', ...[h, ...rows].flatMap(R => ['| ' + R.map(c => c.padEnd(9)).join('| ') + '|', '+----------+----------+']), ''];
    const tables = [[['Vlan', 'Desc'], [['Sum', '22'], ['eth1', 'down']]], [['Intf', 'Mode'], [['Sum', '37'], ['side', 'failed']]]];
    const { r, out } = await run(bridge, tables.flatMap(([h, rows]) => ef(h, rows)));
    if (!r.gate1.passed) return;
    assert.ok(!records(out).some(x => has(x, ['Vlan', 'Desc'])), JSON.stringify(out));
}));
