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
    // The row is either unmatched or read with every cell in its place.
    const recs = Object.values(Array.isArray(s.output) ? s.output[0] || {} : s.output || {}).find(Array.isArray) || [];
    const row = recs.find(x => x.port_name === 5);
    if (row) {
        assert.deepEqual([row.port_type, row.link, row.link_duration, row.mode, row.auto_neg, row.link_2], ['10G', 'Up', '1d 0h0m1s', 'Full', 'On', 'Ena'], JSON.stringify(row));
    } else {
        assert.ok(s.unmatchedLines.includes(7), JSON.stringify(s.unmatchedLines));
    }
    assert.ok(!JSON.stringify(s.output).includes('|'), JSON.stringify(s.output));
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


// ------------------------------------------------ review of #683

/** recsOf is the records of the first list at any depth under key (or the first list) in a sample's output. */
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

test('a "|" table inside a section stays in the section\'s records (B1)', withEngine(async (t, bridge) => {
    const samples = [sample('cards', [
        'Card 3',
        '  State: active',
        '  +------+--------+',
        '  | Lane | Signal |',
        '  +------+--------+',
        '  | 3/1  | good   |',
        '  | 3/2  | lost   |',
        '  +------+--------+',
        '  Fan: 2200',
        'Card 4',
        '  State: standby',
        '  +------+--------+',
        '  | Lane | Signal |',
        '  +------+--------+',
        '  | 4/1  | good   |',
        '  +------+--------+',
        '  Fan: 2400',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    const cards = listAt(r.samples[0].output, 'card');
    assert.ok(cards && cards.length === 2, JSON.stringify(r.samples[0].output) + '\n' + tpl);
    assert.deepEqual(cards.map(c => [c.card, c.fan, (listAt(c, 'lanes') || []).map(x => x.lane)]), [[3, 2200, ['3/1', '3/2']], [4, 2400, ['4/1']]], tpl);
}));

test('a "|" row with a "|" inside a cell is left unmatched; a wider row of the header\'s cell count is a row (B2)', withEngine(async (t, bridge) => {
    const samples = [sample('links', [
        '+------+-----------+------+',
        '| Lane | Note      | Link |',
        '+------+-----------+------+',
        '| 7/1  | west      | Up   |',
        '| 7/2  | x|y       | Down |',
        '| 7/3  | far east side | Up   |',
        '| 7/4  | north     | Up   |',
        '+------+-----------+------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const s = r.samples[0];
    assert.ok(s.unmatchedLines.includes(5), JSON.stringify(s.unmatchedLines) + '\n' + tpl);
    const recs = listAt(s.output, 'lanes');
    assert.deepEqual(recs.map(x => [x.lane, x.note, x.link]), [['7/1', 'west', 'Up'], ['7/3', 'far east side', 'Up'], ['7/4', 'north', 'Up']], tpl);
    assert.equal((tpl.match(/<group name=/g) || []).length, 1, tpl);
}));

test('a header row spanning the columns, with a digit, is a header, not a record (S1)', withEngine(async (t, bridge) => {
    const samples = [sample('ring', [
        '+----+----+------------+------+',
        '|Ring| Primary Node    | Hop2 |',
        '|Mode|Prio|   NodeId   |Count |',
        '+----+----+------------+------+',
        '|FAST|4000|0200AABBCC01|    3 |',
        '|SLOW|2000|0200AABBCC02|    5 |',
        '+----+----+------------+------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    const recs = listAt(r.samples[0].output, Object.keys(r.samples[0].output[0])[0]);
    assert.equal(recs.length, 2, JSON.stringify(r.samples[0].output));
    assert.ok(!JSON.stringify(r.samples[0].output).includes('Primary'), JSON.stringify(r.samples[0].output));
}));

test('frame lines between every row: no data row is a header (S2)', withEngine(async (t, bridge) => {
    const labels = [sample('shelf', [
        '+-------------+--+',
        '|Shelf id     | 7|',
        '+-------------+--+',
        '|Shelf state  |Ok|',
        '+-------------+--+',
    ])];
    let tpl = gc.heuristicTemplate(labels);
    let r = await check(bridge, labels, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    assert.deepEqual(listAt(r.samples[0].output, 'info'), [{ shelf_id: 7, shelf_state: 'Ok' }], tpl);
    const rows = [sample('users', [
        '+-------+-------+--------+',
        '| erin  | admin | local  |',
        '+-------+-------+--------+',
        '| frank | user  | radius |',
        '+-------+-------+--------+',
        '| grace | user  | local  |',
        '+-------+-------+--------+',
    ])];
    tpl = gc.heuristicTemplate(rows);
    r = await check(bridge, rows, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    const recs = listAt(r.samples[0].output, Object.keys(r.samples[0].output[0])[0]);
    assert.deepEqual(recs.map(x => Object.values(x).sort().join(' ')), ['admin erin local', 'frank radius user', 'grace local user'], tpl);
}));

test('a two-column list under its own header is a list, with no value written as literal text (S3)', withEngine(async (t, bridge) => {
    const samples = [sample('roles', [
        '+-------+-------+',
        '| Login | Group |',
        '+-------+-------+',
        '| erin  | ops   |',
        '| frank | audit |',
        '+-------+-------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    assert.doesNotMatch(body(tpl), /erin|frank/, tpl);
    assert.deepEqual(listAt(r.samples[0].output, 'logins'), [{ login: 'erin', group: 'ops' }, { login: 'frank', group: 'audit' }], tpl);
}));

test('a port bitmap under a ruler of port numbers keeps its positions (S5)', withEngine(async (t, bridge) => {
    const samples = [sample('vlans', [
        '+----+--------+----------+',
        '|VLAN|        |         1|',
        '| ID | Name   |1234567890|',
        '+----+--------+----------+',
        '|  10|users   |  xx    x |',
        '|  20|voice   |x         |',
        '+----+--------+----------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    const recs = listAt(r.samples[0].output, 'vlan_ids');
    assert.deepEqual(recs.map(x => x.col3), ['  xx    x ', 'x         '], tpl);
}));

test('a "|" block whose rows continue the row above is left to the other passes (continuation rule)', () => {
    const tpl = gc.heuristicTemplate([sample('addrs', [
        '+------+------------+------+',
        '| Lane | Address    | Link |',
        '+------+------------+------+',
        '| 5/1  | 192.0.2.1  | Up   |',
        '|      | 192.0.2.2  |      |',
        '| 5/2  | 192.0.2.9  | Down |',
        '+------+------------+------+',
    ])]);
    // No "|" table line (pipeGroup's lines start with "|" and a capture).
    assert.doesNotMatch(tpl, /^\| \{\{/m, tpl);
});

test('section names: interfaces only for interface names; MACs and prefixes by kind (S4)', () => {
    const names = leads => groupNames(gc.heuristicTemplate([sample('s', leads.flatMap((l, i) => [l, `  uptime ${i + 2}d, flags S`]))]));
    for (const leads of [['IPv6', 'IPv4'], ['inet6', 'inet4'], ['EIGRP-IPv4', 'EIGRP-IPv6'], ['VLAN0001', 'VLAN0020'], ['RTX1200', 'RTX1210'], ['HA1', 'HA2'], ['SlotID2', 'SlotID3']]) {
        assert.ok(!names(leads).includes('interfaces'), leads.join(' ') + ': ' + names(leads));
    }
    assert.ok(names(['Te1/0/1', 'Te1/0/2']).includes('interfaces'));
    assert.ok(names(['0200.5e00.0101', '0200.5e00.0102']).includes('mac_addresses'), names(['0200.5e00.0101', '0200.5e00.0102']).join());
    assert.ok(names(['192.0.2.0/24', '198.51.100.0/24']).includes('prefixes'), names(['192.0.2.0/24', '198.51.100.0/24']).join());
});

test('a "|" block of "Label:value" cells is left to the other passes, in its section (B1)', withEngine(async (t, bridge) => {
    const samples = [sample('queues', [
        'Queue 1',
        '  Weight: 10',
        '    |Kind:gold    |Shaped:on |',
        '    |Burst-limit:-  |Drop:tail   |',
        'Queue 2',
        '  Weight: 20',
        '    |Kind:silver  |Shaped:off |',
        '    |Burst-limit:-  |Drop:red    |',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /^ *\| \{\{|^ *\|\{\{/m, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    // The section's records stay whole: each queue keeps its weight.
    const queues = listAt(r.samples[0].output, 'queue');
    assert.equal(queues.length, 2, JSON.stringify(r.samples[0].output));
    assert.ok(JSON.stringify(queues[1]).includes('20'), JSON.stringify(queues));
}));

// ------------------------------------------------ re-review of #683

test('two "|" tables of one width touching in a section: the second header heads its own rows, which stay unmatched (blocker 1, #813)', withEngine(async (t, bridge) => {
    // (#813: a template line sees no header above it, so on unseen input
    // "| psu3 | 0 |" under Probe was read as a lane while the probes went
    // missing. Both tables' rows are left unmatched, loud; the header is
    // still no row.)
    const samples = [sample('trays', [
        'Tray 5',
        '  Mode: fast',
        '  +------+------+',
        '  | Lane | Rate |',
        '  +------+------+',
        '  | 5/1  | 25G  |',
        '  | 5/2  | 10G  |',
        '  +------+------+',
        '  +-------+------+',
        '  | Probe | Read |',
        '  +-------+------+',
        '  | front | 31   |',
        '  | rear  | 38   |',
        '  +-------+------+',
        'Tray 6',
        '  Mode: slow',
        '  +------+------+',
        '  | Lane | Rate |',
        '  +------+------+',
        '  | 6/1  | 25G  |',
        '  +------+------+',
        '  +-------+------+',
        '  | Probe | Read |',
        '  +-------+------+',
        '  | front | 33   |',
        '  | rear  | 40   |',
        '  +-------+------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, failures(r) + '\n' + tpl);
    const out = JSON.stringify(r.samples[0].output);
    assert.ok(!/"Probe"|"Read"|"front"|"5\/1"/.test(out), out + '\n' + tpl);
    assert.ok(r.samples[0].unmatchedLines.includes(6) && r.samples[0].unmatchedLines.includes(12), JSON.stringify(r.samples[0].unmatchedLines));
}));

test('a header over a single row is a header, two or three columns (blocker 2)', withEngine(async (t, bridge) => {
    for (const [lines, want] of [
        [['+-------+-------+-------+', '| Login | Group | Shell |', '+-------+-------+-------+', '| dave  | ops   | ksh   |', '+-------+-------+-------+'], [{ login: 'dave', group: 'ops', shell: 'ksh' }]],
        [['+-------+-------+', '| Login | Group |', '+-------+-------+', '| dave  | ops   |', '+-------+-------+'], [{ login: 'dave', group: 'ops' }]],
    ]) {
        const samples = [sample('one', lines)];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
        assert.deepEqual(listAt(r.samples[0].output, 'logins'), want, JSON.stringify(r.samples[0].output) + '\n' + tpl);
    }
}));

test('three single rows each under the same frame: no row heads the others, and no value names a field (blocker 2)', withEngine(async (t, bridge) => {
    const samples = [sample('asset', [
        '+----------+----------+',
        '| Site     | Hall B   |',
        '+----------+----------+',
        '| Made     | 2019-W07 |',
        '+----------+----------+',
        '| Tag      | QX77     |',
        '+----------+----------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    // One-word cells are weak evidence of labels or a header: no value
    // becomes a field name; the first row is read as a row or left
    // unmatched.
    assert.doesNotMatch(body(tpl), /\{\{ (?:site|hall_b|made|tag)\b/, tpl);
    const out = JSON.stringify(r.samples[0].output);
    assert.ok(out.includes('"2019-W07"') && out.includes('"QX77"'), out);
}));

test('a header with a bare number among its words is neither a header nor a record: left unmatched (blocker 2)', withEngine(async (t, bridge) => {
    const samples = [sample('yr', [
        '+------+-------+------+',
        '| Lane | Rate  | 2030 |',
        '+------+-------+------+',
        '| 9/1  | 25G   | 4    |',
        '| 9/2  | 10G   | 6    |',
        '+------+-------+------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.ok(r.samples[0].unmatchedLines.includes(2), JSON.stringify(r.samples[0].unmatchedLines) + '\n' + tpl);
    assert.ok(!JSON.stringify(r.samples[0].output).includes('Rate'), JSON.stringify(r.samples[0].output));
}));

test('MACs, IPv6 addresses and times in cells are values, not Label:value pairs (should-fix 1)', withEngine(async (t, bridge) => {
    for (const [col, vals] of [['MAC', ['0a:bc:de:00:11:22', '0a:bc:de:00:11:33']], ['Address', ['fe80::7', '2001:db8::9']], ['Since', ['10:20:30', '04:05:06']]]) {
        const samples = [sample('t', [
            '+------+-------------------+-------+',
            `| Lane | ${col.padEnd(17)} | Note  |`,
            '+------+-------------------+-------+',
            `| 4/1  | ${vals[0].padEnd(17)} | east  |`,
            `| 4/2  | ${vals[1].padEnd(17)} | west  |`,
            '+------+-------------------+-------+',
        ])];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
        const recs = listAt(r.samples[0].output, 'lanes');
        assert.deepEqual(recs && recs.map(x => [x.lane, x[col.toLowerCase()], x.note]), [['4/1', vals[0], 'east'], ['4/2', vals[1], 'west']], JSON.stringify(r.samples[0].output) + '\n' + tpl);
    }
}));

test('header cells with digits head numeric rows (should-fix 2)', withEngine(async (t, bridge) => {
    const samples = [sample('q', [
        '+------+---------+---------+',
        '| Lane | Q3 Miss | Q4 Miss |',
        '+------+---------+---------+',
        '| 8/1  | 0       | 14      |',
        '| 8/2  | 5       | 0       |',
        '+------+---------+---------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    assert.deepEqual(listAt(r.samples[0].output, 'lanes'), [{ lane: '8/1', q3_miss: 0, q4_miss: 14 }, { lane: '8/2', q3_miss: 5, q4_miss: 0 }], tpl);
}));

test('section names: Eth-Trunk, MEth and 25GE interfaces are interfaces (nit)', () => {
    const names = leads => groupNames(gc.heuristicTemplate([sample('s', leads.flatMap((l, i) => [l, `  uptime ${i + 2}d, flags S`]))]));
    for (const leads of [['Eth-Trunk1', 'Eth-Trunk2'], ['MEth0/0/0', 'MEth0/0/1'], ['25GE1/0/1', '25GE1/0/2']]) {
        assert.ok(names(leads).includes('interfaces'), leads.join(' ') + ': ' + names(leads));
    }
});

// ------------------------------------------------ re-review 3 of #683: strong evidence only

/** valueNames: a sample's output keys that are one of the given values (data in a name). */
const valueNames = (out, vals) => {
    const keys = new Set();
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') Object.entries(x).forEach(([k, v]) => {
            keys.add(k);
            walk(v);
        });
    };
    walk(out);
    return vals.filter(v => keys.has(v));
};

test('a one-row segment between frames inside a table is a row, not a new header (B1)', withEngine(async (t, bridge) => {
    const samples = [sample('parts', [
        '+--------+--------+',
        '| Part   | Size   |',
        '+--------+--------+',
        '| ram    | 256MiB |',
        '| swap   | 64MiB  |',
        '+--------+--------+',
        '| flash  | 512MiB |',
        '+--------+--------+',
        '| boot   | 100MiB |',
        '| data   | 412MiB |',
        '+--------+--------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    assert.deepEqual(listAt(r.samples[0].output, 'parts').map(x => x.part), ['ram', 'swap', 'flash', 'boot', 'data'], tpl);
}));

test('a second one-row table: after a table break it is a table; with no break both lines stay unmatched (B3)', withEngine(async (t, bridge) => {
    // (After the break "| Fan | Rpm |" heads its own row, never a row.
    // Lane|Rate and Fan|Rpm are of one width, so their rows are left
    // unmatched, loud, #813: on unseen input "| f3 | 0 |" was read as a
    // lane.)
    const head = ['+------+------+', '| Lane | Rate |', '+------+------+', '| 5/1  | 25G  |', '| 5/2  | 10G  |'];
    let samples = [sample('broken', head.concat(['+------+------+', '+------+------+', '| Fan  | Rpm  |', '+------+------+', '| f-a  | 4000 |', '+------+------+']))];
    let tpl = gc.heuristicTemplate(samples);
    let r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, failures(r) + '\n' + tpl);
    assert.ok(!/"Fan"|"Rpm"|"f-a"|"5\/1"/.test(JSON.stringify(r.samples[0].output)), JSON.stringify(r.samples[0].output) + '\n' + tpl);
    assert.deepEqual(r.samples[0].unmatchedLines.filter(i => [4, 5, 10].includes(i)), [4, 5, 10], JSON.stringify(r.samples[0].unmatchedLines));
    samples = [sample('flat', head.concat(['+------+------+', '| Fan  | Rpm  |', '+------+------+', '| f-a  | 4000 |', '+------+------+']))];
    tpl = gc.heuristicTemplate(samples);
    r = await check(bridge, samples, tpl);
    const out = JSON.stringify(r.samples[0].output);
    assert.ok(!/"Fan"|"Rpm"|"f-a"/.test(out), out + '\n' + tpl);
    assert.ok(r.samples[0].unmatchedLines.includes(7), JSON.stringify(r.samples[0].unmatchedLines));
}));

test('framed data rows with no header evidence are plain rows: no value names a field (B2, S1)', withEngine(async (t, bridge) => {
    for (const [lines, vals] of [
        [['+-------+-------+-------+', '| gwen  | ops   | ksh   |', '+-------+-------+-------+', '| hank  | dev   | bash  |', '+-------+-------+-------+'], ['gwen', 'ops', 'ksh']],
        [['+-------+-------+--------+', '| gwen  | admin | local  |', '+-------+-------+--------+', '| hank  | user  | 2      |', '+-------+-------+--------+'], ['gwen', 'admin', 'local']],
        [['+------+-------+------+', '| ge0  | admin | 1G   |', '+------+-------+------+', '| ge1  | 7     | 10G  |', '| ge2  | 9     | 1G   |', '+------+-------+------+'], ['ge0', 'admin', '1g', 'n_1g']],
    ]) {
        const samples = [sample('rows', lines)];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        assert.deepEqual(valueNames(r.samples[0].output, vals), [], JSON.stringify(r.samples[0].output) + '\n' + tpl);
        assert.ok(JSON.stringify(r.samples[0].output).includes(`"${vals[0]}"`) || r.samples[0].unmatchedLines.includes(2), JSON.stringify(r.samples[0].output));
    }
}));

test('a two-column header with a frame under every row is a list header, not labels (N2)', withEngine(async (t, bridge) => {
    const samples = [sample('who', [
        '+-------+-------+',
        '| Login | Group |',
        '+-------+-------+',
        '| ivan  | ops   |',
        '+-------+-------+',
        '| judy  | audit |',
        '+-------+-------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    assert.deepEqual(listAt(r.samples[0].output, 'logins'), [{ login: 'ivan', group: 'ops' }, { login: 'judy', group: 'audit' }], tpl);
}));

test('Label:value cells with a-f labels, or beside a typed value, are left to the other passes (S2, N1)', () => {
    for (const lines of [
        ['Peer 4', '  Hold: 9', '    |BFD:up    |ECA:on   |', '    |CDE:-     |ADD:none |', 'Peer 5', '  Hold: 8', '    |BFD:down  |ECA:off  |', '    |CDE:-     |ADD:all  |'],
        ['+--------------+-------------------+', '| Kind:gold    | 0a:bc:de:00:11:22 |', '| Kind:iron    | 0a:bc:de:00:11:33 |', '+--------------+-------------------+'],
    ]) {
        const tpl = gc.heuristicTemplate([sample('lv', lines)]);
        // (No "|" table line: those capture with \x7c in the pattern.)
        assert.doesNotMatch(tpl, /x7c|kind_gold/, tpl);
    }
});

// ------------------------------------------------ re-review 4 of #683

test('a header cell that is a value of its column, or of its kind, heads nothing (item 1)', withEngine(async (t, bridge) => {
    for (const [lines, vals] of [
        [['+------+------+', '| Oob  | on   |', '+------+------+', '| ge0  | off  |', '| ge1  | on   |', '+------+------+'], ['on', 'oob']],
        [['+------+------+', '| Oob  | on   |', '+------+------+', '| ge0  | off  |', '+------+------+', '| ge1  | on   |', '+------+------+'], ['on', 'oob']],
        [['+------+------+', '| Oob  | on   |', '| Lp   | on   |', '+------+------+', '| ge0  | off  |', '| ge1  | on   |', '+------+------+'], ['oob_lp', 'on_on']],
        [['+----+-------+------+', '| -- | gamma | on   |', '+----+-------+------+', '| 1  | delta | off  |', '| 2  | eps   | on   |', '+----+-------+------+'], ['gamma', 'on']],
        [['+------+------+', '| Oob  | 1G   |', '+------+------+', '| ge0  | 100  |', '| ge1  | 10G  |', '+------+------+'], ['n_1g', 'oob']],
    ]) {
        const samples = [sample('h', lines)];
        const tpl = gc.heuristicTemplate(samples);
        const r = await check(bridge, samples, tpl);
        assert.deepEqual(valueNames(r.samples[0].output, vals), [], JSON.stringify(r.samples[0].output) + '\n' + tpl);
    }
}));

test('two-column rows whose values are all of one typed kind are no label table (item 2)', withEngine(async (t, bridge) => {
    const samples = [sample('sites', [
        '+------------------+-------------+',
        '| North Campus     | 192.0.2.10  |',
        '| South Depot      | 192.0.2.20  |',
        '| East Annex       | 192.0.2.30  |',
        '+------------------+-------------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.deepEqual(valueNames(r.samples[0].output, ['north_campus', 'south_depot', 'east_annex']), [], JSON.stringify(r.samples[0].output) + '\n' + tpl);
    assert.ok(JSON.stringify(r.samples[0].output).includes('"North Campus"'), JSON.stringify(r.samples[0].output));
}));

test('same-width tables that read each other\'s rows leave them unmatched, not read as one table (item 3)', withEngine(async (t, bridge) => {
    const samples = [sample('three', [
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
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const out = JSON.stringify(r.samples[0].output);
    assert.ok(!/"lane":"(?:front|rear|f1|f2)"/.test(out), out + '\n' + tpl);
    assert.equal(r.gate1.passed, false, out);
}));

test('a header row with an empty first cell takes it from the spanning row above (item 4)', withEngine(async (t, bridge) => {
    const samples = [sample('span', [
        '+------+------------------+',
        '| Lane |      Signal      |',
        '|      +--------+---------+',
        '|      | Level  | Rate    |',
        '+------+--------+---------+',
        '| 3/1  | good   | 1000    |',
        '| 3/2  | weak   | 100     |',
        '+------+--------+---------+',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, failures(r) + '\n' + tpl);
    assert.deepEqual(listAt(r.samples[0].output, 'lanes'), [{ lane: '3/1', signal_level: 'good', signal_rate: 1000 }, { lane: '3/2', signal_level: 'weak', signal_rate: 100 }], tpl);
}));
