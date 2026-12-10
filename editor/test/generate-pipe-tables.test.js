// Tests for "|" table edge cases in the Generate heuristic (#686, #689):
// a frame with no inner joints between rows of one table is no table
// break, and same-width tables whose lines would read each other's rows
// are told apart by the kinds of their columns where every table's line
// rejects every other table's rows.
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
const failures = r => JSON.stringify(r.gate1.failures.slice(0, 6), null, 1);

/** listAt is the first list (or record) under key at any depth of a sample's output. */
function listAt(out, key) {
    let found = null;
    const walk = x => {
        if (found) return;
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            Object.entries(x).forEach(([k, v]) => {
                if (!found && k === key) found = Array.isArray(v) ? v : [v];
                else walk(v);
            });
        }
    };
    walk(out);
    return found;
}

// ------------------------------------------------ #686 jointless frames

test('a frame with no joints between rows of one table is no table break: the row after it is a row (#686)', withEngine(async (t, bridge) => {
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
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    assert.deepEqual(listAt(r.samples[0].output, 'ports'), [
        { port: '1/1', media: 'copper' },
        { port: 'Mgmt', media: 'fiber' },
        { port: '1/2', media: 'copper' },
    ], tpl);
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

test('two real tables split by a jointless frame of another width are two tables (#686 look-alike)', withEngine(async (t, bridge) => {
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
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    assert.deepEqual(listAt(r.samples[0].output, 'ports'), [{ port: '1/1', media: 'copper' }, { port: '1/2', media: 'fiber' }], tpl);
    assert.deepEqual(listAt(r.samples[0].output, 'fans'), [{ fan: 'f1', speed: 4000 }, { fan: 'f2', speed: 4100 }], tpl);
}));

// ------------------------------------------------ #689 same-width tables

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

const ENV = [
    '+--------+------+',
    '| Sensor | Temp |',
    '+--------+------+',
    '| inlet  | 31   |',
    '| outlet | 38   |',
    '+--------+------+',
    '+------+--------+',
    '| Fan  | Status |',
    '+------+--------+',
    '| fan1 | ok     |',
    '| fan2 | failed |',
    '+------+--------+',
];

test('same-width tables told apart by a column of disjoint kinds each read their own rows (#689)', withEngine(async (t, bridge) => {
    // Temp holds numbers, Status words: each line rejects the other's rows.
    const samples = [sample('env', ENV)];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    const out = r.samples[0].output;
    assert.deepEqual(listAt(out, 'sensors'), [{ sensor: 'inlet', temp: 31 }, { sensor: 'outlet', temp: 38 }], tpl);
    assert.deepEqual(listAt(out, 'fans'), [{ fan: 'fan1', status: 'ok' }, { fan: 'fan2', status: 'failed' }], tpl);
    // An unseen sensor named with a digit is still a sensor, never a fan.
    const later = sample('later', ENV.slice(0, 5).concat(['| cpu0   | 55   |'], ENV.slice(5)));
    const r2 = await check(bridge, [later], tpl);
    const out2 = JSON.stringify(r2.samples[0].output);
    assert.doesNotMatch(out2, /"fan":"cpu0"/, out2 + '\n' + tpl);
    assert.ok(out2.includes('"sensor":"cpu0"') || r2.samples[0].unmatchedLines.includes(6), out2);
}));

test('same-width tables told apart only by a digit in a name stay unmatched, so a later row never lands in the other table (#689, #809 review)', withEngine(async (t, bridge) => {
    const cases = [
        // Sensor names vs fan names with a digit, both over numbers.
        {
            lines: ['+--------+------+', '| Sensor | Temp |', '+--------+------+', '| inlet  | 31   |', '| outlet | 38   |', '+--------+------+',
                '+------+-------+', '| Fan  | Speed |', '+------+-------+', '| fan1 | 4000  |', '| fan2 | 4100  |', '+------+-------+'],
            unseen: [[4, '| cpu0   | 55   |', /"fan":"cpu0"/], [10, '| rear | 4100  |', /"sensor":"rear"/]],
        },
        // The tray: Probe and Fan differ only by a digit in the name.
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

test('an unseen row of another kind under typed columns is an unmatched line, never dropped (#689)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([sample('env', ENV)]);
    // "n/a" is no temperature and "12" no status: no table's line reads it.
    const unseen = sample('unseen', ENV.slice(0, 5).concat(['| rear   | n/a  |'], ENV.slice(5)));
    const r = await check(bridge, [unseen], tpl);
    assert.equal(r.gate1.passed, false, tpl);
    assert.ok(r.samples[0].unmatchedLines.includes(6), JSON.stringify(r.samples[0].unmatchedLines) + '\n' + tpl);
    assert.doesNotMatch(JSON.stringify(r.samples[0].output), /"n\/a"|"rear"/, tpl);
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
