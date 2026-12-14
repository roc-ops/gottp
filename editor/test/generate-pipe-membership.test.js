// Same-width "|" tables in the Generate heuristic (#813): an unseen row is
// never read into a table it doesn't sit under, and a header is never read
// as a row. A template line sees no column widths and no header above it,
// so two tables of one indent and cell count can't be told apart by any
// line Generate writes; their rows are left unmatched (gate 1 fails,
// loud) rather than read by the kind of their values (#809). Which table
// a row belongs to, and which row is a header, is decided by structure
// only: blank lines, rules and frames, header positions and widths.
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

/** withEngine runs fn with the real engine, or skips the test with the reason. */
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
// One table in a style: md (header, "|---|" rule, rows, blank line),
// framed ("+---+" around header and rows) or eq ("+===+" under the header).
function table(style, ind, head, rows) {
    const n = head.length;
    if (style === 'md') return [row(ind, head), rule(ind, n, '-', '|'), ...rows.map(r => row(ind, r)), ''];
    const top = rule(ind, n, '-', '+');
    return [top, row(ind, head), rule(ind, n, style === 'eq' ? '=' : '-', '+'), ...rows.map(r => row(ind, r)), top];
}
const draw = (style, ind, tables, extra) => tables.flatMap(([h, rows], k) => table(style, ind, h, extra && extra[0] === k ? rows.concat([extra[1]]) : rows));

// Records of out (nested lists and dicts) as [path, record] pairs.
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

// judge: the unseen row is in no record of another table's path (WRONG),
// and no header row is read as a record. A row left out (unmatched) is
// loud on that input; a row read in its own table is right.
function wrongs(out, tables, k, unseenRow) {
    const bad = [];
    const recs = records(out);
    const own = new Set(recs.filter(([, r]) => tables[k][1].some(R => has(r, R))).map(([p]) => p));
    recs.forEach(([p, r]) => {
        if (unseenRow.length && has(r, unseenRow) && !own.has(p)) bad.push('row ' + unseenRow.join('|') + ' read at ' + p);
        tables.forEach(([h]) => {
            if (has(r, h)) bad.push('header ' + h.join('|') + ' read as a row at ' + p);
        });
    });
    return bad;
}

const CASES = [
    ['1 Sensor|Temp + Fan|Status', '', [[['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]], [['Fan', 'Status'], [['fan1', 'ok'], ['fan2', 'failed']]]], [[1, ['fan3', '12']], [0, ['cpu0', 'n/a']]]],
    ['1 User|Idle + Line|Host', '', [[['User', 'Idle'], [['ivan', '00:01'], ['judy', '01:10']]], [['Line', 'Host'], [['vty0', 'web'], ['vty1', 'db']]]], [[1, ['vty2', '00:02']], [0, ['mallory', '-']]]],
    ['1 indented Probe|Read + Psu|State', '  ', [[['Probe', 'Read'], [['front', '31'], ['rear', '38']]], [['Psu', 'State'], [['psu1', 'ok'], ['psu2', 'ok']]]], [[1, ['psu3', '0']]]],
    ['1 three tables', '', [[['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]], [['Fan', 'Status'], [['fan1', 'ok'], ['fan2', 'failed']]], [['Lane', 'Rate'], [['7/1', '25G'], ['7/2', '10G']]]], [[1, ['fan3', '40']], [2, ['7/3', '25']], [2, ['7/3', 'down']]]],
    ['2 Sensor|Temp over Fan|Speed', '', [[['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]], [['Fan', 'Speed'], [['f1', '4000'], ['f2', '4100']]]], [[0, ['cpu0', '55']], [1, ['f3', '4200']]]],
    ['3 Intf|Addr + Vlan|Ports', '', [[['Intf', 'Addr'], [['ge1', '192.0.2.1'], ['ge2', '192.0.2.2']]], [['Vlan', 'Ports'], [['10', '3'], ['20', '5']]]], [[0, ['ge3', '0']], [1, ['30', '7']]]],
    ['4 Port|Speed|Desc + Slot|Temp|Desc', '', [[['Port', 'Speed', 'Desc'], [['1/1', '10G', 'up'], ['1/2', '1G', 'core']]], [['Slot', 'Temp', 'Desc'], [['1', '31', 'lc'], ['2', '33', 'sup']]]], [[0, ['1/3', '25G', 'x']], [1, ['3', '35', 'lc']]]],
];

for (const style of ['md', 'framed', 'eq']) {
    for (const [name, ind, tables, extras] of CASES) {
        test(`#813 ${name} (${style}): no unseen row read under another table's header, no header read as a row`, withEngine(async (t, bridge) => {
            const samples = [sample('s', draw(style, ind, tables, null))];
            const tpl = gc.heuristicTemplate(samples);
            const r = await check(bridge, samples, tpl);
            const out = r.samples[0].output;
            const own = wrongs(out, tables, 0, []);
            assert.deepEqual(own, [], JSON.stringify(out) + '\n' + tpl);
            if (r.gate1.passed) {
                for (const [k, extra] of extras) {
                    const u = [sample('u', draw(style, ind, tables, [k, extra]))];
                    const ru = await check(bridge, u, tpl);
                    assert.deepEqual(wrongs(ru.samples[0].output, tables, k, extra), [], JSON.stringify(ru.samples[0].output) + '\n' + tpl);
                }
            }
        }));
    }
}

test('#813/#920 same-width tables with different headers: scoped by their proven headers, never read by value kind', withEngine(async (t, bridge) => {
    // Markdown tables, a blank line between: base read "| fan3 | 12 |"
    // into sensors as well as fans with gate 1 passing. #912 left them
    // unmatched; #920 scopes each table's group with _start_ on its own
    // "|---|"-ruled header and _end_ on the other's, so "fan3 | 12" is
    // read under fans only.
    const tables = CASES[0][2];
    const samples = [sample('s', draw('md', '', tables, null))];
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /\| Fan \| Status \| \{\{ _end_ \}\}/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1) + '\n' + tpl);
    const u = [sample('u', draw('md', '', tables, [1, ['fan3', '12']]))];
    const ru = await check(bridge, u, tpl);
    assert.deepEqual(wrongs(ru.samples[0].output, tables, 1, ['fan3', '12']), [], JSON.stringify(ru.samples[0].output) + '\n' + tpl);
}));

test('#813 item 4: both framed headers sharing a header word head their tables', withEngine(async (t, bridge) => {
    // "Desc" heads column 3 of both tables; it is no value of either.
    const tables = CASES[6][2];
    const samples = [sample('s', draw('framed', '', tables, null))];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const out = JSON.stringify(r.samples[0].output);
    assert.doesNotMatch(out, /"Port"|"Slot"|"Desc"/, out + '\n' + tpl);
    assert.doesNotMatch(tpl, /\| *\{\{[^}]*\}\} *\| *\{\{[^}]*\}\} *\| *\{\{[^}]*\}\} *\|/, 'no row line: rows stay unmatched\n' + tpl);
}));

test('#813 one table per width still reads its rows (no change)', withEngine(async (t, bridge) => {
    // Tables of different cell counts are told apart by their lines.
    const lines = draw('md', '', [[['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]]], null)
        .concat(draw('md', '', [[['Fan', 'Status', 'Rpm'], [['fan1', 'ok', '4000'], ['fan2', 'failed', '0']]]], null));
    const samples = [sample('s', lines)];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1) + '\n' + tpl);
    const out = JSON.stringify(r.samples[0].output);
    assert.match(out, /"outlet"/);
    assert.match(out, /"fan2"/);
}));

test('#813 the same header twice is one table: its rows are read', withEngine(async (t, bridge) => {
    const tables = [[['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]], [['Sensor', 'Temp'], [['cpu0', '55'], ['cpu1', '57']]]];
    const samples = [sample('s', draw('md', '', tables, null))];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1) + '\n' + tpl);
    assert.match(JSON.stringify(r.samples[0].output), /"cpu1"/);
}));

test('#813 item 5 (leftover): a one-table template reads a same-width table it never saw; the unseen header line is unmatched', withEngine(async (t, bridge) => {
    // A template knows only the tables in its samples. The second table's
    // header has no digit, which the first column's capture needs, so on
    // this input gate 1 fails (loud). Tying rows to an unseen header needs
    // the engine, a follow-up.
    const samples = [sample('s', draw('md', '', [[['Port', 'Media'], [['1/1', 'copper'], ['1/2', 'fiber']]]], null))];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, tpl);
    const u = [sample('u', draw('md', '', [[['Port', 'Media'], [['1/1', 'copper']]], [['Name', 'Type'], [['lo0', 'virt']]]], null))];
    const ru = await check(bridge, u, tpl);
    assert.equal(ru.gate1.passed, false, JSON.stringify(ru.samples[0].output));
}));

test('#813 item 6: a "|---|" header rule with jointless rules between rows reads every row', withEngine(async (t, bridge) => {
    const samples = [sample('s', [
        '| Port   | Media  |',
        '|--------|--------|',
        '| 1/1    | copper |',
        '|-----------------|',
        '| 1/2    | fiber  |',
        '|-----------------|',
        '| 1/3    | copper |',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1) + '\n' + tpl);
    assert.deepEqual(r.samples[0].output, [{ ports: [{ port: '1/1', media: 'copper' }, { port: '1/2', media: 'fiber' }, { port: '1/3', media: 'copper' }] }]);
}));

for (const style of ['md', 'framed', 'eq']) {
    test(`#813 a header-only second table (${style}): its header is no row, and its unseen rows are read by no other table`, withEngine(async (t, bridge) => {
        // The second table has a header and no rows. Its header shares
        // "Read" with the first's (no value of either), and rows under it
        // on unseen input would be read by the first table's line.
        const tables = [[['Line', 'Desc', 'Read'], [['front', 'down', '99']]], [['Port', 'State', 'Read'], []]];
        const lines = draw(style, '', tables, null);
        const samples = [sample('s', lines)];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        assert.deepEqual(wrongs(r.samples[0].output, tables, 0, []), [], JSON.stringify(r.samples[0].output) + '\n' + tpl);
        if (r.gate1.passed) {
            const u = [sample('u', draw(style, '', tables, [1, ['1/1', 'up', '-']]))];
            const ru = await check(bridge, u, tpl);
            assert.deepEqual(wrongs(ru.samples[0].output, tables, 1, ['1/1', 'up', '-']), [], JSON.stringify(ru.samples[0].output) + '\n' + tpl);
        }
    }));
}

test('#813 a header-only table of another width changes nothing', withEngine(async (t, bridge) => {
    const lines = draw('md', '', [[['Sensor', 'Temp'], [['inlet', '31'], ['outlet', '38']]], [['Fan', 'Status', 'Rpm'], []]], null);
    const samples = [sample('s', lines)];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.match(JSON.stringify(r.samples[0].output), /"outlet"/, tpl);
}));

// Every-row framed tables with a table break (review r912a M1, M3, M4):
// a row standing after the break is placed (it stands where a header
// would), but it may also be a plain data row. Placing must never drop
// a valid sample row silently: each sample row is read, or gate 1 fails.
const rowW = (w, cs) => '|' + cs.map(c => ' ' + String(c).padEnd(w - 1)).join('|') + '|';
const ruleW = (w, n, ch) => '+' + Array(n).fill(ch.repeat(w)).join('+') + '+';
const everyFramed = (w, ch, rows) => [ruleW(w, rows[0].length, ch), ...rows.flatMap(r => [rowW(w, r), ruleW(w, r.length, ch)])];
const MROWS = {
    M1: [[['Mgmt', 'up'], ['eth0', 'down']], [['eth1', 'up'], ['eth2', 'down']]],
    M4: [[['Mgmt', 'auto', 'up'], ['eth0', '1G', 'down']], [['eth1', '10G', 'up'], ['eth2', '1G', 'down']]],
};
const mLines = {
    M1: (w, ch) => [...everyFramed(w, ch, MROWS.M1[0]), ...everyFramed(w, ch, MROWS.M1[1])],
    M4: (w, ch) => [...everyFramed(w, ch, MROWS.M4[0]), ...everyFramed(w, ch, MROWS.M4[1])],
    M3: (w, ch) => [ruleW(w, 2, ch), rowW(w, ['Mgmt', 'up']), ruleW(w, 2, ch), rowW(w, ['eth0', 'down']), rowW(w, ['eth3', 'down']), ruleW(w, 2, ch),
        ruleW(w, 2, ch), rowW(w, ['eth1', 'up']), ruleW(w, 2, ch), rowW(w, ['eth2', 'down']), ruleW(w, 2, ch)],
};
const mRows = { M1: MROWS.M1.flat(), M4: MROWS.M4.flat(), M3: [['Mgmt', 'up'], ['eth0', 'down'], ['eth3', 'down'], ['eth1', 'up'], ['eth2', 'down']] };
for (const name of ['M1', 'M3', 'M4']) {
    for (const [w, ch] of [[6, '-'], [9, '-'], [6, '=']]) {
        test(`#813 r912a ${name} (width ${w}, "${ch}" rules): a first row placed after a table break never drops a sample row silently`, withEngine(async (t, bridge) => {
            const samples = [sample('s', mLines[name](w, ch))];
            const tpl = gc.heuristicTemplate(samples);
            const r = await check(bridge, samples, tpl);
            if (!r.gate1.passed) return;
            const recs = records(r.samples[0].output).map(([, x]) => x);
            const missing = mRows[name].filter(R => !recs.some(x => has(x, R)));
            assert.deepEqual(missing, [], JSON.stringify(r.samples[0].output) + '\n' + tpl);
        }));
    }
}

// A header-only framed table after a framed one, two samples (r912a H1):
// sample 2's header-only table must count as one too, or "User|Type" is
// read as a row with gate 1 passing.
for (const w of [7, 10]) {
    for (const eq of [false, true]) {
        for (const first of ['Mgmt', 'fan1']) {
            for (const two of [true, false]) {
                // One sample with first row "Mgmt": over a "+===+" rule,
                // which nothing else in the table is drawn with, "Fan|Count"
                // may be a header or rows over a totals rule: the block is
                // loud (#918 item 1, r937a). Over a plain "+---+" rule it stands
                // as "| Mgmt | up |" on top of a page does (r912a M3d, #918
                // item 2): structure can't tell the two apart, and reading
                // it as a header would drop M3d's first row silently. A
                // known limit (#918 item 2), kept as todo.
                const todo = !two && first === 'Mgmt' && !eq ? 'known limit (#918 item 2): over a plain "+---+" rule a header stands as a row on top of a page does' : false;
                test(`#813 r912a H1 (width ${w}, ${eq ? '"="' : '"-"'} header rule, first row ${first}, ${two ? 2 : 1} samples): a header-only table's header is never read as a row`, { todo }, withEngine(async (t, bridge) => {
                    const tb = (h, rows) => [ruleW(w, 2, '-'), rowW(w, h), ruleW(w, 2, eq ? '=' : '-'), ...rows.map(R => rowW(w, R)), ...(rows.length ? [ruleW(w, 2, '-')] : [])];
                    const s1 = [...tb(['Fan', 'Count'], [[first, '00:07:13'], ['psu3', 'ok'], ['rear', 'auto']]), ...tb(['User', 'Type'], [])];
                    const s2 = [...tb(['Fan', 'Count'], [['fan2', '00:07:13'], ['ge4', 'ok'], ['lo1', 'auto']]), ...tb(['User', 'Type'], [])];
                    const samples = two ? [sample('s1', s1), sample('s2', s2)] : [sample('s1', s1)];
                    const tables = [[['Fan', 'Count'], [[first, '00:07:13']]], [['User', 'Type'], []]];
                    const tpl = gc.heuristicTemplate(samples);
                    const r = await check(bridge, samples, tpl);
                    r.samples.forEach(s => assert.deepEqual(wrongs(s.output, tables, 0, []), [], JSON.stringify(s.output) + '\n' + tpl));
                    if (r.gate1.passed) {
                        const u = [sample('u', [...tb(['Fan', 'Count'], [['fan2', '1']]), ...tb(['User', 'Type'], [['bob', 'admin']])])];
                        const ru = await check(bridge, u, tpl);
                        assert.deepEqual(wrongs(ru.samples[0].output, tables, 1, ['bob', 'admin']), [], JSON.stringify(ru.samples[0].output) + '\n' + tpl);
                    }
                }));
            }
        }
    }
}

// A repeated first row in an every-row framed table (review r912b M2):
// "| Mgmt | up |" on top of every page, one rule throughout, sharing no
// value with other rows. Structure can't tell it from a repeated header,
// so it must not be dropped as one: every row read, or gate 1 fails.
// A repeat proves a header only where the rule under it differs from
// the frames between rows (R2 below).
const join2 = (lines, crlf) => lines.join(crlf ? '\r\n' : '\n') + (crlf ? '\r\n' : '\n');
const W2 = 8;
const pageW = (rows, ch, n) => [ruleW(W2, n, ch), ...rows.flatMap(r => [rowW(W2, r), ruleW(W2, n, ch)])];
const POOLD = [i => 'eth' + i, i => ['down', 'err'][i % 2], i => ['1G', '10G'][i % 2], () => 'half'];
const MGMT = ['Mgmt', 'up', 'auto', 'full'];
// Judge: no table row missing, no header read as a row.
function missOrWrong(out, rowsWanted, head) {
    const recs = records(out).map(([, x]) => x);
    const bad = rowsWanted.filter(R => !recs.some(x => has(x, R))).map(R => 'MISS ' + R.join('|'));
    if (head && recs.some(x => has(x, head))) bad.push('WRONG header ' + head.join('|'));
    return bad;
}
for (const P of [2, 3, 4]) {
    for (const n of [2, 3, 4]) {
        test(`#813 r912b M2d (${P} pages, ${n} cells): a row on top of every page, one rule throughout, is never dropped silently`, withEngine(async (t, bridge) => {
            for (const ch of ['-', '=']) {
                for (const crlf of [0, 1]) {
                    for (const ns of [1, 2]) {
                        const mk = off => { let i = off; return Array.from({ length: P }, () => [MGMT.slice(0, n), POOLD.slice(0, n).map(f => f(i++)), POOLD.slice(0, n).map(f => f(i++))]); };
                        const sp = [mk(0), mk(20)].slice(0, ns);
                        const samples = sp.map((pages, k) => ({ name: 's' + k, text: join2(pages.flatMap(r => pageW(r, ch, n)), crlf) }));
                        const tpl = gc.heuristicTemplate(samples);
                        const r = await check(bridge, samples, tpl);
                        if (!r.gate1.passed) continue;
                        r.samples.forEach((s, k) => assert.deepEqual(missOrWrong(s.output, sp[k].flat(), null), [], `${ch} crlf${crlf} s${ns}\n` + JSON.stringify(s.output) + '\n' + tpl));
                    }
                }
            }
        }));
    }
}

// A real repeated header framed by the same rule as its rows can't be
// told from M2d: loud. Over a different rule ("+===+", R2), over grouped
// rows (R3), in markdown (R5) or on one page (R4), it still reads.
const RH = ['Port', 'State', 'Speed'];
const pg3 = (h, rows, hr) => [ruleW(W2, 3, '-'), rowW(W2, h), ruleW(W2, 3, hr), ...rows.flatMap(r => [rowW(W2, r), ruleW(W2, 3, '-')])];
test('#813 r912b: a repeated header framed by the same rule as every row is loud', withEngine(async (t, bridge) => {
    const samples = [sample('s', [...pg3(RH, [['1/1', 'down', '1G'], ['1/2', 'err', '10G']], '-'), ...pg3(RH, [['2/1', 'down', '1G'], ['2/2', 'err', '1G']], '-')])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, JSON.stringify(r.samples[0].output) + '\n' + tpl);
}));
const RCASES = [
    ['R2 repeated header over "+===+", every row framed', [...pg3(RH, [['1/1', 'down', '1G'], ['1/2', 'err', '10G']], '='), ...pg3(RH, [['2/1', 'down', '1G']], '=')], [['1/1', 'down', '1G'], ['1/2', 'err', '10G'], ['2/1', 'down', '1G']]],
    ['R3 repeated header framed, rows grouped', [ruleW(W2, 3, '-'), rowW(W2, RH), ruleW(W2, 3, '-'), rowW(W2, ['1/1', 'down', '1G']), rowW(W2, ['1/2', 'err', '10G']), ruleW(W2, 3, '-'),
        ruleW(W2, 3, '-'), rowW(W2, RH), ruleW(W2, 3, '-'), rowW(W2, ['2/1', 'down', '1G']), rowW(W2, ['2/2', 'down', '1G']), ruleW(W2, 3, '-')], [['1/1', 'down', '1G'], ['1/2', 'err', '10G'], ['2/1', 'down', '1G'], ['2/2', 'down', '1G']]],
    ['R4 every-row framed, one page', pg3(RH, [['1/1', 'down', '1G'], ['1/2', 'err', '10G']], '-'), [['1/1', 'down', '1G'], ['1/2', 'err', '10G']]],
    ['R5 markdown repeated header', [rowW(W2, RH), '|' + Array(3).fill('-'.repeat(W2)).join('|') + '|', rowW(W2, ['1/1', 'down', '1G']), '', rowW(W2, RH), '|' + Array(3).fill('-'.repeat(W2)).join('|') + '|', rowW(W2, ['2/1', 'err', '1G'])], [['1/1', 'down', '1G'], ['2/1', 'err', '1G']]],
];
for (const [name, lines, want] of RCASES) {
    test(`#813 r912b ${name}: reads every row, header not a row`, withEngine(async (t, bridge) => {
        const samples = [sample('s', lines)];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
        assert.deepEqual(missOrWrong(r.samples[0].output, want, RH), [], JSON.stringify(r.samples[0].output) + '\n' + tpl);
    }));
}
