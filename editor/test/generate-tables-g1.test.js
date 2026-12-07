// Tests for the Generate heuristic, group 1 follow-ups (tables): #513,
// #519, #594/#600 and #560. Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: documentation IPs, locally administered MACs
// and made-up names.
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
/** body is the template without its void group. */
const body = tpl => tpl.replace(/<group void="">\n[\s\S]*?\n<\/group>\n/, '');
/** groupNames is the data groups' names, in order. */
const groupNames = tpl => [...body(tpl).matchAll(/<group name="([^"*]+)\*?">/g)].map(m => m[1]);

async function check(bridge, samples, tpl) {
    return gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
}
const failures = r => JSON.stringify(r.gate1.failures.slice(0, 6), null, 1);

// ------------------------------------------------ section names (#560.4)

test('a section led by an interface name is a group named interfaces, not sections (#560)', () => {
    const tpl = gc.heuristicTemplate([sample('a', [
        'Ethernet1 is up, line protocol is up (connected)',
        '  Hardware is Ethernet, address is 0200.5e00.0101',
        '  MTU 9214 bytes, BW 10000000 kbit',
        'Ethernet2 is down, line protocol is down (notconnect)',
        '  Hardware is Ethernet, address is 0200.5e00.0102',
        '  MTU 1500 bytes, BW 1000000 kbit',
    ])]);
    assert.deepEqual(groupNames(tpl).filter(n => /^sections/.test(n)), [], tpl);
    assert.ok(groupNames(tpl).includes('interfaces'), tpl);
});

test('a section led by an address is named addresses; one led by a plain value keeps sections (#560)', () => {
    const tpl = gc.heuristicTemplate([sample('a', [
        '192.0.2.1',
        '  uptime 5d, flags S',
        '192.0.2.7',
        '  uptime 2h, flags SR',
    ])]);
    assert.ok(groupNames(tpl).includes('addresses'), tpl);
    const plain = gc.heuristicTemplate([sample('b', [
        '17 x',
        '  uptime 5d, flags S',
        '23 y',
        '  uptime 2h, flags SR',
    ])]);
    assert.ok(!groupNames(plain).includes('addresses') && !groupNames(plain).includes('interfaces'), plain);
});

module.exports = { withEngine, sample, body, groupNames, check, failures };

// ------------------------------------------------ "|" tables (#513, #600.4)

const PIPE_PORTS = [
    '+------------------------------------------------------+',
    '| Port Table      |  Operational Status   |   Admin    |',
    '|--------+--------+----+------------+-----+------+-----|',
    '| Port   | Port   |    |   Link     |     | Auto |     |',
    '| Name   | Type   |Link|  Duration  |Mode | Neg  |Link |',
    '|--------+--------+----+------------+-----+------+-----|',
    '| 1      |10/100G | Up |  12d 3h4m5s|Full | On   |Ena  |',
    '| 2      | Gig    |Down| 0d 0h 0m 0s|     |      |Dis  |',
    '| 3      |10/100G | Up |  4d 1h2m3s |Full | Off  |Ena  |',
    '| 4      | Gig    |Down| 0d 0h 0m 0s|     |      |Dis  |',
    '+--------+--------+----+------------+-----+------+-----+',
];

test('a table drawn with "|" borders reads each cell between its borders, glued or padded (#600.4)', withEngine(async (t, bridge) => {
    const samples = [sample('ports', PIPE_PORTS)];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    const out = r.samples[0].output;
    const recs = Object.values(Array.isArray(out) ? out[0] : out).find(Array.isArray);
    assert.ok(recs, JSON.stringify(out));
    assert.deepEqual(recs.map(x => [x.port_name, x.port_type, x.link, x.link_duration, x.mode, x.auto_neg, x.link_2]), [
        [1, '10/100G', 'Up', '12d 3h4m5s', 'Full', 'On', 'Ena'],
        [2, 'Gig', 'Down', '0d 0h 0m 0s', undefined, undefined, 'Dis'],
        [3, '10/100G', 'Up', '4d 1h2m3s', 'Full', 'Off', 'Ena'],
        [4, 'Gig', 'Down', '0d 0h 0m 0s', undefined, undefined, 'Dis'],
    ], tpl);
    // No value holds a border.
    assert.ok(!JSON.stringify(out).includes('|'), JSON.stringify(out));
}));

test('a "|" row whose cells sit otherwise is left unmatched, never read a column off (#600.4)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([sample('ports', PIPE_PORTS)]);
    // An unseen row: its type pushed right up to the border.
    const unseen = sample('unseen', PIPE_PORTS.slice(0, 6).concat(['| 5      |    10G | Up |  1d 0h0m1s |Full | On   |Ena  |']));
    const r = await check(bridge, [unseen], tpl);
    const s = r.samples[0];
    const out = JSON.stringify(s.output);
    assert.ok(!/"10G"/.test(out) || /"port_type":"10G"/.test(out), out);
    assert.ok(!out.includes('|'), out);
}));

test('a two-column "|" table of labels reads each label as literal text and its value named from it (#600.4)', withEngine(async (t, bridge) => {
    const samples = [sample('global', [
        '+------- SWITCH GLOBAL SETTINGS -------+',
        '| Parameter          | Value           |',
        '+--------------------+-----------------+',
        '| Inner Tag State    | Disabled        |',
        '| Default Profile    | gold-2          |',
        '| Frame Size Limit   | 9216            |',
        '+--------------------+-----------------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    const out = r.samples[0].output;
    const top = Array.isArray(out) ? out[0] : out;
    const rec = Object.values(top).find(v => v && typeof v === 'object');
    assert.deepEqual(rec, { inner_tag_state: 'Disabled', default_profile: 'gold-2', frame_size_limit: 9216 }, tpl);
}));

test('a two-column "|" table of values with digits is a list, not labels (#600.4)', withEngine(async (t, bridge) => {
    const samples = [sample('users', [
        '+------------- REMOTE USERS -------------+',
        '| Username            | Key State        |',
        '+---------------------+------------------+',
        '| user7               | installed        |',
        '| user12              | pending          |',
        '+---------------------+------------------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    const out = r.samples[0].output;
    const recs = Object.values(Array.isArray(out) ? out[0] : out).find(Array.isArray);
    assert.deepEqual(recs, [{ username: 'user7', key_state: 'installed' }, { username: 'user12', key_state: 'pending' }], tpl);
}));

