// Same-width "|" tables under different headers, scoped by their headers
// (#920): where structure proves each header (it stands at its block's
// start or after a frame line, a header's own rule right under it, a
// markdown "|---|" or a "+===+" one, its rows right under the rule, and
// no other frame of the table of that rule), each table's group starts
// on its own header and ends on the others', so an unseen row is read
// under the header it sits under. Where structure doesn't prove a header
// (a plain "+---+" rule, which frames a row on top of a page as it does
// a header; an every-row framed table), the rows stay unmatched (loud,
// #813).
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
const check = (bridge, samples, tpl) => gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });

const W = 8;
const row = (ind, cs) => ind + '|' + cs.map(c => ' ' + c.padEnd(W - 1)).join('|') + '|';
const rule = (ind, n, ch, j) => ind + j + Array(n).fill(ch.repeat(W)).join(j) + j;
// One table in a style, a blank line after it. (Framed tables drawn
// right under one another are not scoped: the first table's rows over the
// second's frame stand as a header does, and are left unmatched, as
// before.)
function table(style, ind, head, rows) {
    const n = head.length;
    if (style === 'md') return [row(ind, head), rule(ind, n, '-', '|'), ...rows.map(r => row(ind, r)), ''];
    const top = rule(ind, n, '-', '+');
    return [top, row(ind, head), rule(ind, n, style === 'eq' ? '=' : '-', '+'), ...rows.map(r => row(ind, r)), top, ''];
}
const draw = (style, ind, tables, extra) => tables.flatMap(([h, rows], k) => table(style, ind, h, extra && extra[0] === k ? rows.concat([extra[1]]) : rows));

function records(v, path = '', out = []) {
    if (Array.isArray(v)) v.forEach(x => records(x, path, out));
    else if (v && typeof v === 'object') {
        const leaves = Object.values(v).filter(x => typeof x !== 'object' || x === null);
        if (leaves.length) out.push([path, v]);
        Object.entries(v).forEach(([k, x]) => x && typeof x === 'object' && records(x, path + '/' + k, out));
    }
    return out;
}
const has = (rec, vals) => vals.every(x => Object.values(rec).map(String).includes(String(x)));
// The path of each table's records in out, by its sample rows.
const pathOf = (out, rows) => new Set(records(out).filter(([, r]) => rows.some(R => has(r, R))).map(([p]) => p));

// judge: every sample row read, each table's rows at a path of their own,
// no header read as a row, and the unseen row (when given) read at its
// own table's path only.
function judge(out, tables, k, unseen) {
    const bad = [];
    const recs = records(out);
    const paths = tables.map(([, rows]) => pathOf(out, rows));
    tables.forEach(([h, rows], t) => {
        rows.forEach(R => {
            if (!recs.some(([, r]) => has(r, R))) bad.push('MISS ' + R.join('|'));
        });
        if (paths[t].size !== 1) bad.push('table ' + h.join('|') + ' at ' + [...paths[t]].join(','));
        recs.forEach(([p, r]) => {
            if (has(r, h)) bad.push('header ' + h.join('|') + ' read as a row at ' + p);
        });
    });
    if (unseen) {
        const at = recs.filter(([, r]) => has(r, unseen)).map(([p]) => p);
        if (at.length === 0) bad.push('unseen ' + unseen.join('|') + ' not read');
        at.filter(p => !paths[k].has(p)).forEach(p => bad.push('unseen ' + unseen.join('|') + ' read at ' + p));
    }
    return bad;
}

const SCOPED = [
    ['Sensor|Temp + Fan|Status', '', [[['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]], [['Fan', 'Status'], [['fan1', 'ok'], ['fan2', 'failed']]]], [[1, ['fan3', 'ok']], [0, ['cpu0', '40']]]],
    ['indented Probe|Read + Psu|State', '  ', [[['Probe', 'Read'], [['front', '31'], ['rear', '38']]], [['Psu', 'State'], [['psu1', 'ok'], ['psu2', 'failed']]]], [[1, ['psu3', 'ok']], [0, ['side', '33']]]],
    ['Port|Speed|Desc + Slot|Temp|Desc', '', [[['Port', 'Speed', 'Desc'], [['1/1', '10G', 'up'], ['1/2', '1G', 'core']]], [['Slot', 'Temp', 'Desc'], [['1', '31', 'lc'], ['2', '33', 'sup']]]], [[0, ['1/3', '25G', 'up']], [1, ['3', '35', 'lc']]]],
];

// Three tables whose row patterns overlap: the fans rows also match the
// lanes rows. Each table is scoped, but on a lanes row the fans group's
// row line matches too (dropped, the group is closed), which gate 1 counts
// as a double match: the template is loud, never wrong. Gate 1 doesn't
// track which groups an _end_ closed on earlier lines (left for later).
const THREE = [[['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]], [['Fan', 'Status'], [['fan1', 'ok'], ['fan2', 'failed']]], [['Lane', 'Rate'], [['7/1', '25G'], ['7/2', '10G']]]];
for (const style of ['md', 'eq']) {
    test(`#920 three tables with overlapping rows (${style}): scoped, and right or loud`, withEngine(async (t, bridge) => {
        const samples = [sample('s', draw(style, '', THREE, null))];
        const tpl = gc.heuristicTemplate(samples);
        assert.match(tpl, /\| Lane \| Rate \| \{\{ _start_ \}\}/, tpl);
        const r = await check(bridge, samples, tpl);
        if (r.gate1.passed) {
            assert.deepEqual(judge(r.samples[0].output, THREE, 0, null), [], tpl);
            for (const [k, extra] of [[1, ['fan3', 'ok']], [2, ['7/3', '25G']], [0, ['cpu0', '40']]]) {
                const ru = await check(bridge, [sample('u', draw(style, '', THREE, [k, extra]))], tpl);
                if (ru.gate1.passed) assert.deepEqual(judge(ru.samples[0].output, THREE, k, extra), [], tpl);
            }
        } else {
            assert.ok(r.gate1.failures.every(f => f.rule === 'double-match'), JSON.stringify(r.gate1.failures));
        }
    }));
}

for (const style of ['md', 'eq']) {
    for (const [name, ind, tables, extras] of SCOPED) {
        test(`#920 ${name} (${style}): each table read under its own header, gate 1 passes, unseen rows read under theirs`, withEngine(async (t, bridge) => {
            const samples = [sample('s', draw(style, ind, tables, null))];
            const tpl = gc.heuristicTemplate(samples);
            const r = await check(bridge, samples, tpl);
            assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
            assert.deepEqual(judge(r.samples[0].output, tables, 0, null), [], JSON.stringify(r.samples[0].output) + '\n' + tpl);
            for (const [k, extra] of extras) {
                const u = [sample('u', draw(style, ind, tables, [k, extra]))];
                const ru = await check(bridge, u, tpl);
                assert.deepEqual(judge(ru.samples[0].output, tables, k, extra), [], JSON.stringify(ru.samples[0].output) + '\n' + tpl);
            }
            // Tables in another order: each still read under its own header.
            const rev = tables.slice().reverse();
            const ur = [sample('r', draw(style, ind, rev, null))];
            const rr = await check(bridge, ur, tpl);
            assert.deepEqual(judge(rr.samples[0].output, rev, 0, null), [], JSON.stringify(rr.samples[0].output) + '\n' + tpl);
        }));
    }
}

// Where structure can't prove a header, #813's loud result stays: no row
// line reads a table that sits beside a same-width table under another
// header.

for (const [name, ind, tables] of SCOPED) {
    test(`#920 ${name} under a plain "+---+" rule stays loud (a row on top of a page stands as a header does)`, withEngine(async (t, bridge) => {
        const samples = [sample('s', draw('framed', ind, tables, null))];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        assert.equal(r.gate1.passed, false, tpl);
        assert.doesNotMatch(tpl, /_end_/, tpl);
    }));
}

// r912a M3d: a row over a rule, over rows, then a page of rows each
// framed, every rule "+===+": the first row stands as a header over
// "+===+" does, but the table's other frames are of that rule too.
test('#920 a row over "+===+" whose table frames are "+===+" too stays loud', withEngine(async (t, bridge) => {
    const eq = rule('', 2, '=', '+');
    const lines = [eq, row('', ['Mgmt', 'up']), eq, row('', ['eth0', 'down']), row('', ['eth3', 'down']), eq, '',
        rule('', 2, '-', '+'), row('', ['Fan', 'Status']), eq, row('', ['fan1', 'ok']), row('', ['fan2', 'failed']), rule('', 2, '-', '+'), ''];
    const samples = [sample('s', lines)];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.doesNotMatch(tpl, /_end_/, tpl);
    if (r.gate1.passed) {
        const recs = records(r.samples[0].output).map(([, x]) => x);
        assert.ok(recs.some(x => has(x, ['Mgmt', 'up'])), JSON.stringify(r.samples[0].output) + '\n' + tpl);
    }
}));

test('#920 every-row framed tables stay loud (one rule under the header and between rows)', withEngine(async (t, bridge) => {
    const ef = (h, rows) => [rule('', 2, '-', '+'), ...[h, ...rows].flatMap(R => [row('', R), rule('', 2, '-', '+')])];
    const tables = [[['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]], [['Fan', 'Status'], [['fan1', 'ok'], ['fan2', 'failed']]]];
    const lines = [...ef(...tables[0]), ...ef(...tables[1])];
    const samples = [sample('s', lines)];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, tpl);
}));

test('#920 a scoped table beside a header-only one of its width stays loud', withEngine(async (t, bridge) => {
    const tables = [[['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]], [['Fan', 'Status'], [['fan1', 'ok'], ['fan2', 'failed']]], [['User', 'Type'], []]];
    const samples = [sample('s', draw('md', '', tables, null))];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, tpl);
}));

test('#920 the template scopes with a "_" parent: _start_ on its own header, _end_ on the others\'', withEngine(async (t, bridge) => {
    const tables = SCOPED[0][2];
    const samples = [sample('s', draw('md', '', tables, null))];
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /<group name="_">\n\| Sensor \| Temp \| \{\{ _start_ \}\}\n\| Fan \| Status \| \{\{ _end_ \}\}\n<group name="sensors\*">/, tpl);
    assert.match(tpl, /<group name="_">\n\| Fan \| Status \| \{\{ _start_ \}\}\n\| Sensor \| Temp \| \{\{ _end_ \}\}\n<group name="fans\*">/, tpl);
    // (A header is the scoping group's, no longer the void group's: void
    // and a data group's _start_ on one line is a fake header.)
    const voids = /<group void="">\n([\s\S]*?)<\/group>/.exec(tpl);
    assert.ok(!voids || !/Sensor|Fan/.test(voids[1]), tpl);
}));
