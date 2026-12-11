// Regression pins for "|" table edge cases in the Generate heuristic
// (#686, #689): every test here holds on the generator as it is, and pins
// the loud behaviour (gate 1 fails, rows unmatched) where the evidence is
// ambiguous. Two recoveries were tried in #809 and dropped:
// - #686, a frame with no inner joints between rows: the row after it may
//   be a row ("| Mgmt | fiber |") or the header of a second table drawn
//   with jointless rules ("| Name | Type |"), line for line the same
//   layout, and no shape of its text tells them apart;
// - #689, same-width tables whose lines read each other's rows: typing
//   their columns by value kind reads an unseen placeholder ("-", "n/a",
//   "0") or bare number into the other table.
// Telling them apart needs each table's rows tied to its own header
// (#813). Until then a wrong value must never come out where base is
// loud.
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

// ------------------------------------------------ #686 jointless frames

test('a frame with no joints between rows of one table stays a table break: the block is loud, not guessed (#686)', withEngine(async (t, bridge) => {
    // (#686: "| Mgmt | fiber |" after the jointless frame may be a row or
    // the header of a second table, N1 below; the layout is the same, so
    // the block is left unmatched. A fix needs rows tied to their header,
    // #813.)
    const samples = [sample('media', [
        '+------+--------+',
        '| Port | Media  |',
        '+------+--------+',
        '| 1/1  | copper |',
        '+---------------+',
        '| Mgmt | fiber  |',
        '+---------------+',
        '| 1/2  | copper |',
        '+------+--------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const out = JSON.stringify(r.samples[0].output);
    assert.equal(r.gate1.passed, false, out + '\n' + tpl);
    assert.doesNotMatch(out, /"port":"(?:Mgmt|1\/2)"|"mgmt"|"fiber"/, out + '\n' + tpl);
}));

test('a header-looking row after a jointless frame, with a jointed rule under it, still starts a table (#686 look-alike)', withEngine(async (t, bridge) => {
    // Same width and cell count, both tables read each other's rows: the
    // block stays unmatched (loud), and no value names a field.
    const samples = [sample('two', [
        '+------+--------+',
        '| Port | Media  |',
        '+------+--------+',
        '| 1/1  | copper |',
        '+---------------+',
        '| Mgmt | fiber  |',
        '+------+--------+',
        '| 1/2  | copper |',
        '+------+--------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, JSON.stringify(r.samples[0].output) + '\n' + tpl);
    assert.doesNotMatch(JSON.stringify(r.samples[0].output), /"mgmt"|"fiber"/, tpl);
}));

test('a second table drawn with jointless rules is no run of rows of the first (#686 look-alike, #809 review)', withEngine(async (t, bridge) => {
    // The jointless run ends on no jointed frame at the table's columns:
    // "| Name | Type |" is no port, and lo0/lo1 are no ports.
    const samples = [sample('loops', [
        '+------+--------+',
        '| Port | Media  |',
        '+------+--------+',
        '| 1/1  | copper |',
        '+---------------+',
        '| Name | Type   |',
        '+---------------+',
        '| lo0  | virt   |',
        '| lo1  | virt   |',
        '+---------------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const out = JSON.stringify(r.samples[0].output);
    assert.doesNotMatch(out, /"port":"(?:Name|lo0|lo1)"/, out + '\n' + tpl);
    assert.equal(r.gate1.passed, false, out + '\n' + tpl);
}));

// A second table drawn with jointless rules whose header is shaped as the
// first table's (each cell led by a capital), right after a jointless
// frame: never read as a row of the first table (#809 review, N1).
const N1 = {
    two: ['+------+--------+', '| Port | Media  |', '+------+--------+', '| 1/1  | copper |', '+---------------+', '| Name | Type   |', '+---------------+', '| lo0  | virt   |', '| lo1  | virt   |', '+------+--------+'],
    twoFirst: ['+------+--------+', '| Port | Media  |', '+------+--------+', '| 1/1  | copper |', '| 1/2  | fiber  |', '+---------------+', '| Name | Type   |', '+---------------+', '| lo0  | virt   |', '| lo1  | virt   |', '+------+--------+'],
    prose: ['+------+--------+', '| Port | Media  |', '+------+--------+', '| 1/1  | copper |', '+---------------+', '| Name | Type   |', '+---------------+', '| lo0  | virt   |', '| lo1  | virt   |', '+------+--------+', 'Total entries: 3'],
    single: ['+------+--------+', '| Port | Media  |', '+------+--------+', '| 1/1  | copper |', '+---------------+', '| Name | Type   |', '+---------------+', '| lo0  | virt   |', '+------+--------+'],
};
for (const [name, lines] of Object.entries(N1)) {
    test(`a header-shaped row between jointless rules is no row of the table above (#686, #809 review N1: ${name})`, withEngine(async (t, bridge) => {
        const samples = [sample(name, lines)];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        const out = JSON.stringify(r.samples[0].output);
        assert.doesNotMatch(out, /"port":"(?:Name|lo0|lo1)"|"media":"Type"/, out + '\n' + tpl);
        assert.ok(r.gate1.passed === false || /"name":"lo0"/.test(out), out + '\n' + tpl);
    }));
}

// Header shapes no text cue tells from a row (#809 review round 4): each
// between jointless rules over a row of the second table is no row of the
// first, and the block is loud.
const HEADER_SHAPES = [
    ['name', 'type'], ['Name', 'type'], ['ID', '%'], ['ID', 'pct'], ['name', ''], ['ifName', 'Type'], ['iface', 'Type'], ['Name', 'Type', 'mtu'],
];
for (const h of HEADER_SHAPES) {
    test(`a header-shaped row between jointless rules is never read as a row: | ${h.join(' | ')} | (#686, #809 review)`, withEngine(async (t, bridge) => {
        const three = h.length === 3;
        const w = three ? [6, 8, 6] : [8, 8];
        const row = cs => '|' + cs.map((c, q) => ' ' + c.padEnd(w[q] - 1)).join('|') + '|';
        const joint = '+' + w.map(n => '-'.repeat(n)).join('+') + '+';
        const flat = '+' + '-'.repeat(w.reduce((a, b) => a + b, 0) + w.length - 1) + '+';
        const lines = [joint, row(three ? ['Port', 'Media', 'Mtu'] : ['Port', 'Media']), joint, row(three ? ['1/1', 'copper', '9000'] : ['1/1', 'copper']),
            flat, row(h), flat, row(three ? ['lo0', 'virt', '1500'] : ['lo0', 'virt']), joint];
        const samples = [sample('shape', lines)];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        const out = JSON.stringify(r.samples[0].output);
        const lit = v => v.replace(/[.*+?^${}()|[\]\\/%]/g, '\\$&');
        assert.doesNotMatch(out, new RegExp(`"port":"${lit(h[0])}"|"port":"lo0"`), out + '\n' + tpl);
        assert.equal(r.gate1.passed, false, out + '\n' + tpl);
    }));
}

test('a row whose cells are each led by a capital between jointless rules keeps the break: left unmatched (#686, #809 review)', withEngine(async (t, bridge) => {
    // "| Mgmt | Fiber |" is shaped as "| Name | Type |": unmatched, not read.
    const samples = [sample('caps', ['+------+--------+', '| Port | Media  |', '+------+--------+', '| 1/1  | copper |', '+---------------+', '| Mgmt | Fiber  |', '+---------------+', '| 1/2  | copper |', '+------+--------+'])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const out = JSON.stringify(r.samples[0].output);
    assert.doesNotMatch(out, /"mgmt"|"fiber"|"port":"Mgmt"/, out + '\n' + tpl);
    assert.equal(r.gate1.passed, false, out + '\n' + tpl);
}));

test('a jointless frame in a table whose own header rule has no joints is still a break (#686 look-alike)', withEngine(async (t, bridge) => {
    // No column layout to tell a row separator from a table border: the
    // "Fan | Speed" row stays a header, never a port.
    const samples = [sample('flat', [
        '+---------------+',
        '| Port | Media  |',
        '+---------------+',
        '| 1/1  | copper |',
        '| 1/2  | fiber  |',
        '+---------------+',
        '| Fan  | Speed  |',
        '+---------------+',
        '| f1   | 4000   |',
        '| f2   | 4100   |',
        '+---------------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.doesNotMatch(JSON.stringify(r.samples[0].output), /"Fan"|"Speed"|"port":"f1"/, JSON.stringify(r.samples[0].output) + '\n' + tpl);
}));

test('two real tables split by a jointless frame of another width are not read as one table (#686 look-alike)', withEngine(async (t, bridge) => {
    // The frame is a break; the two tables, of one cell count, read each
    // other's rows, so they stay unmatched (#689): never fans as ports.
    const samples = [sample('wide', [
        '+------+--------+',
        '| Port | Media  |',
        '+------+--------+',
        '| 1/1  | copper |',
        '| 1/2  | fiber  |',
        '+-------------------+',
        '| Fan    | Speed    |',
        '+--------+----------+',
        '| f1     | 4000     |',
        '| f2     | 4100     |',
        '+--------+----------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const out = JSON.stringify(r.samples[0].output);
    assert.doesNotMatch(out, /"port":"(?:Fan|f1|f2)"|"media":"(?:Speed|4000)"/, out + '\n' + tpl);
    assert.equal(r.gate1.passed, false, out + '\n' + tpl);
}));

// ------------------------------------------------ #689 same-width tables

/** table draws a "|" table: a header row and rows, each in a frame. */
function table(indent, head, rows) {
    const w = head.map((h, q) => Math.max(h.length, ...rows.map(r => r[q].length)) + 2);
    const rule = indent + '+' + w.map(n => '-'.repeat(n)).join('+') + '+';
    const row = r => indent + '|' + r.map((c, q) => ' ' + c.padEnd(w[q] - 1)).join('|') + '|';
    return [rule, row(head), rule, ...rows.map(row), rule];
}

// Same-width tables that only value kinds could tell apart (#809 review):
// a placeholder ("-", "n/a", "never", "0", "4k") or a bare number takes
// the other table's kind, so an unseen row would land in the other
// table. They stay unmatched, as before: with the unseen row the sample
// fails gate 1 and the row is in no other table.
const MISROUTES = [
    { name: 'lane-fan', tables: [['Lane', 'Rate', [['7/1', '25G'], ['7/2', '10G']]], ['Fan', 'Speed', [['f1', '4000'], ['f2', '4100']]]],
        unseen: [[0, ['7/3', '25'], /"fan":"7\/3"/], [1, ['f3', '4k'], /"lane":"f3"/]] },
    { name: 'intf-peer', tables: [['Intf', 'Addr', [['ge1', '192.0.2.1'], ['ge2', '192.0.2.2']]], ['Peer', 'State', [['p1', 'up'], ['p2', 'down']]]],
        unseen: [[0, ['ge3', '-'], /"peer":"ge3"/], [0, ['ge3', 'n/a'], /"peer":"ge3"/], [0, ['ge3', 'unassigned'], /"peer":"ge3"/]] },
    { name: 'peer-link', tables: [['Peer', 'Last', [['p1', '12:01:02'], ['p2', '08:15:00']]], ['Link', 'State', [['l1', 'up'], ['l2', 'down']]]],
        unseen: [[0, ['p3', 'never'], /"link":"p3"/]] },
    { name: 'sensor-fan-lane', tables: [['Sensor', 'Temp', [['inlet', '31'], ['outlet', '38']]], ['Fan', 'Status', [['fan1', 'ok'], ['fan2', 'failed']]], ['Lane', 'Rate', [['7/1', '25G'], ['7/2', '10G']]]],
        unseen: [[1, ['fan3', '40'], /"sensor":"fan3"/], [2, ['7/3', '25'], /"sensor":"7\/3"/], [2, ['7/3', 'down'], /"fan":"7\/3"/]] },
    { name: 'probe-psu', indent: '  ', tables: [['Probe', 'Read', [['front', '31'], ['rear', '38']]], ['Psu', 'State', [['psu1', 'ok'], ['psu2', 'ok']]]],
        unseen: [[1, ['psu3', '0'], /"probe":"psu3"/]] },
    { name: 'sensor-fan', tables: [['Sensor', 'Temp', [['inlet', '31'], ['outlet', '38']]], ['Fan', 'Status', [['fan1', 'ok'], ['fan2', 'failed']]]],
        unseen: [[1, ['fan3', '12'], /"sensor":"fan3"/]] },
];

for (const c of MISROUTES) {
    test(`same-width tables told apart only by value kinds: an unseen row never lands in the other table (#689, #809 review: ${c.name})`, withEngine(async (t, bridge) => {
        const draw = extra => c.tables.flatMap(([h1, h2, rows], k) => table(c.indent || '', [h1, h2], extra && extra[0] === k ? rows.concat([extra[1]]) : rows));
        const samples = [sample(c.name, draw(null))];
        const tpl = gc.heuristicTemplate(samples);
        for (const [k, row, wrong] of c.unseen) {
            const later = sample('later', draw([k, row]));
            const r = await check(bridge, [later], tpl);
            const out = JSON.stringify(r.samples[0].output);
            assert.doesNotMatch(out, wrong, out + '\n' + tpl);
            const own = new RegExp(`"${c.tables[k][0].toLowerCase()}":"${row[0].replace('/', '\\/')}"`);
            assert.ok(r.gate1.passed === false || own.test(out), `${row}: ${out}\n${tpl}`);
        }
    }));
}

const TRAY = [
    'Tray 7',
    '  +------+------+',
    '  | Lane | Rate |',
    '  +------+------+',
    '  | 7/1  | 25G  |',
    '  | 7/2  | 10G  |',
    '  +------+------+',
    '  +-------+------+',
    '  | Probe | Read |',
    '  +-------+------+',
    '  | front | 31   |',
    '  | rear  | 38   |',
    '  +-------+------+',
    '  +------+-------+',
    '  | Fan  | Speed |',
    '  +------+-------+',
    '  | f1   | 4000  |',
    '  | f2   | 4100  |',
    '  +------+-------+',
];

test('same-width tables told apart only by a digit in a name stay unmatched, so a later row never lands in the other table (#689, #809 review)', withEngine(async (t, bridge) => {
    // (Sensor | Temp over Fan | Speed, "inlet | 31" rows, is left out:
    // there the sensor rows head the fan header as a stray header, the
    // fan table alone is read and an unseen "cpu0 | 55" is a fan. That is
    // so on base too, and that template already fails gate 1 on its own
    // sample: a follow-up.)
    const cases = [
        {
            lines: TRAY,
            unseen: [[12, '  | inlet2 | 33   |', /"fan":"inlet2"/], [18, '  | psu  | 4100  |', /"probe":"psu"/]],
        },
    ];
    for (const { lines, unseen } of cases) {
        const samples = [sample('same', lines)];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        assert.equal(r.gate1.passed, false, JSON.stringify(r.samples[0].output) + '\n' + tpl);
        for (const [at, row, wrong] of unseen) {
            const later = sample('later', lines.slice(0, at).concat([row], lines.slice(at)));
            const r2 = await check(bridge, [later], tpl);
            assert.doesNotMatch(JSON.stringify(r2.samples[0].output), wrong, JSON.stringify(r2.samples[0].output) + '\n' + tpl);
        }
    }
}));

test('same-width tables whose columns share a value kind stay unmatched (#689 look-alike)', withEngine(async (t, bridge) => {
    for (const lines of [
        // Both tables: a slot path, then a number with a unit.
        ['+------+------+', '| Lane | Rate |', '+------+------+', '| 7/1  | 25G  |', '| 7/2  | 10G  |', '+------+------+',
            '+------+-------+', '| Fan  | Speed |', '+------+-------+', '| f1   | 4G   |', '| f2   | 5G   |', '+------+-------+'],
        // Both tables: words with no digit.
        ['+-------+-------+', '| Login | Group |', '+-------+-------+', '| ivan  | ops   |', '| judy  | audit |', '+-------+-------+',
            '+------+-------+', '| Host | Site  |', '+------+-------+', '| web  | north |', '| db   | south |', '+------+-------+'],
    ]) {
        const samples = [sample('same', lines)];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        const out = JSON.stringify(r.samples[0].output);
        assert.equal(r.gate1.passed, false, out + '\n' + tpl);
        assert.doesNotMatch(out, /"(?:lane|login|host|fan)":"(?:f1|f2|7\/1|web|db|ivan|judy)"/, out + '\n' + tpl);
    }
}));

test('a table no other table clashes with keeps its loose captures (#689)', () => {
    const tpl = gc.heuristicTemplate([sample('one', [
        '+------+--------+',
        '| Port | Media  |',
        '+------+--------+',
        '| 1/1  | copper |',
        '| 1/2  | fiber  |',
        '+------+--------+',
    ])]);
    assert.doesNotMatch(tpl, /x7c\\\\d\]/, tpl);
});
