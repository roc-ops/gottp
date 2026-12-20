// Tests for #770 item 5: a table whose rows each have deeper lines under
// them ("\tPort Members: …") is read as sections, not by its header, so a
// row's values can be read apart from its header's columns. Under a
// header with a rule line ("----  ------------"), each dash run is one
// column: a row read with two values side by side in one run under a
// one-word header cell ("Guest Access" under "Name"), or with a word of a
// column as fixed text where another line of its group reads that
// column as a value, or with a column as fixed text only where another
// full row of its group is too (a column frozen), is put in doubt, so
// gate 1 fails. Tables read by
// their header, and rows read in their columns, are as before. Run from
// the repo root:
//   node --test editor/test/*.test.js
// The inputs are invented (made-up names).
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

const lines = (...ls) => ls.join('\n') + '\n';
const named = texts => texts.map((text, i) => ({ name: `s${i + 1}`, text }));

/** check generates a template from samples and runs gate 1 on them. */
async function check(bridge, samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { tpl, r, fail: JSON.stringify(r.gate1.failures) + '\n' + tpl };
}

/** records is every record of a parse result's list groups, in order. */
function records(data) {
    const out = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            const vals = Object.values(x);
            if (vals.some(v => v === null || typeof v !== 'object')) out.push(x);
            vals.filter(v => v && typeof v === 'object').forEach(walk);
        }
    };
    walk(data);
    return out;
}

const HEAD = [
    'Id   Name                 Type     Protocol         PID     Active IVL/SVL Mgmt',
    '---- -------------------- -------- ---------------- ------- ------ ------- ----',
];

/** vlans is a VLAN table: rows [id, name, mgmt], each with a "\tPort Members:" line under it when members is set. */
function vlans(rows, members = true, footer = true) {
    const out = [...HEAD];
    rows.forEach(([id, name, mgmt, ports]) => {
        out.push(`${String(id).padEnd(5)}${name.padEnd(21)}Port     None             0x0000  Yes    IVL     ${mgmt}`);
        if (members) out.push(`\tPort Members: ${ports}`);
    });
    if (footer) out.push(`Total VLANs: ${rows.length}`);
    return lines(...out);
}

const ONE_WORD = [[1, 'Default', 'No', 'NONE'], [20, 'Lab_Users', 'No', '5-10,47'], [40, 'Voice', 'Yes', '14,48']];

test('#770 5: a row with a two-word name read as fixed text, under a header with a rule line, fails gate 1', withEngine(async (t, bridge) => {
    // Before: the row's line was "{{ guest }} Guest Access Port None …
    // No": its name and Mgmt values were lost and its Id named "guest",
    // with gate 1 passing.
    const samples = named([vlans([ONE_WORD[0], ONE_WORD[1], [30, 'Guest Access', 'No', '3-4,11-13'], ONE_WORD[2]])]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), fail);
    assert.ok(r.gate1.failures.some(f => f.lines.includes(7)), fail);
}));

test('#770 5: rows whose two-word names are read as two values in one column fail gate 1', withEngine(async (t, bridge) => {
    // Before: "Trusted Wifi" read as name_2 "Trusted" and port "Wifi",
    // with gate 1 passing.
    const rows = [[1, 'VLAN #1', 'No', 'NONE'], [2, 'Dead_VLAN', 'No', '17-42'], [17, 'Network_Services', 'No', '5-10,47'],
        [27, 'Lab_Mgmt', 'Yes', '1,11,13'], [300, 'Trusted Wifi', 'No', '3-4,47'], [301, 'Untrusted Wifi', 'No', '11,13'],
        [477, 'VM Environment', 'No', '2,15'], [999, 'Native_VLAN', 'No', 'NONE']];
    const samples = named([vlans(rows)]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), fail);
    // ("Trusted Wifi" is on line 11.)
    assert.ok(r.gate1.failures.some(f => f.lines.includes(11)), fail);
}));

test('#770 5: rows whose columns of one value each are read as fixed text fail gate 1', withEngine(async (t, bridge) => {
    // Before: "{{ name | DIGIT }} {{ port }} Port None {{ port_2 }} Yes
    // IVL {{ ivl }}": the Type, Protocol, Active and IVL/SVL values were
    // lost (the same table with no lines under its rows reads each), and
    // gate 1 passed.
    const samples = named([vlans(ONE_WORD)]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), fail);
}));

test('#770 5: rows read in their columns, with lines under them, pass as before', withEngine(async (t, bridge) => {
    // Each cell is read as a value, in its column (its names are
    // "name", "name_2", …: naming only, a known limit).
    const samples = named([lines(
        'Id   Address          PID     Count',
        '---- ---------------- ------- -----',
        '1    192.0.2.1        0x0000  10',
        '\tPort Members: NONE',
        '20   192.0.2.20       0x0800  7',
        '\tPort Members: 5-10,47',
        '40   198.51.100.4     0x86dd  0',
        '\tPort Members: 14,48',
    )]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    const recs = records(r.samples[0].output);
    assert.ok(recs.some(x => Object.values(x).includes('192.0.2.20') && Object.values(x).includes('0x0800') && Object.values(x).includes(7)), fail);
}));

test('#770 5: rows each read by a line of their own, names as fixed text, fail gate 1', withEngine(async (t, bridge) => {
    // Before: "{{ guest }} guest No {{ guest_no }}" and "{{ trusted }}
    // Trusted Wifi No {{ trusted_wifi_no }}": the names and Mode values
    // lost, gate 1 passing.
    const samples = named([lines(
        'Id      Name                    Mode      PID',
        '------  ----------------------  --------  ------',
        '798     guest                   No        0x2040',
        '\tPort Members: 1/4,2/1',
        '2500    Trusted Wifi            No        0x65aa',
        '\tPort Members: 1/2,2/1',
        '1006    edge7                   No        0xa62a',
        'Total VLANs: 3',
    )]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), fail);
}));

test('#770 5: the same table with no lines under its rows is read by its header, two-word name whole', withEngine(async (t, bridge) => {
    const samples = named([vlans([ONE_WORD[0], [30, 'Guest Access', 'No'], ONE_WORD[2]], false)]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(records(r.samples[0].output).some(x => x.name === 'Guest Access' && x.id === 30), fail);
}));

test('#770 5: a footer line under the table, in its columns, is no row of it', withEngine(async (t, bridge) => {
    // "Tot  3" sits in the Id and Name columns, read by a line of its
    // own group, one such line: it is not in doubt. (The rows above it
    // are, their columns of one value read as fixed text.)
    const text = vlans(ONE_WORD, true, false) + 'Tot  3\n';
    const { r, fail } = await check(bridge, named([text]));
    assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt' && !f.lines.includes(9)), fail);
    const more = lines(
        'Id   Address          PID     Count',
        '---- ---------------- ------- -----',
        '1    192.0.2.1        0x0000  10',
        '\tPort Members: NONE',
        '20   192.0.2.20       0x0800  7',
        '\tPort Members: 5-10,47',
        'Tot  2',
    );
    const two = await check(bridge, named([more]));
    assert.equal(two.r.gate1.passed, true, two.fail);
}));

test('#770 5: a header cell of two words over one dash run, two values under it, is as before', withEngine(async (t, bridge) => {
    // "Port State" over one dash run: one column or two that share a
    // rule, by positions alone; left as it was.
    const samples = named([lines(
        'Port State   Speed',
        '----------   -----',
        'Gi1 up       1000',
        '\tdesc: uplink',
        'Gi2 down     100',
        '\tdesc: spare',
        'Gi3 up       10',
        '\tdesc: lab',
    )]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
}));

// #999 review M1: a second table right under the first, with no blank
// line between (or a title or a footer between), has its own header and
// rule: its rows are never measured against the first table's runs.
const SECOND = ['Vlan Name  State', '---- ----- ------', '10   users active', '20   voice active'];
const stacked = {
    'no line between': ['Description                    Status', '-----------------------------  ------', 'uplink                         up', 'spare                          down', ...SECOND],
    'a title between': ['Interface                  Status', '-------------------------  ------', 'GigabitEthernet1/0/1       up', 'GigabitEthernet1/0/2       down', 'VLANs:', ...SECOND],
    'a footer between': ['Interface                  Status', '-------------------------  ------', 'GigabitEthernet1/0/1       up', 'GigabitEthernet1/0/2       down', 'Total: 2', ...SECOND],
    'other widths': ['Port          Status', '------------  ------', 'Gi1/1         up', 'Gi1/2         down', 'Gi1/3         up', 'Vlan Name     State', '---- -------  -----', '10   users    active', '20   voice    active', '30   lab      suspend'],
};
for (const [form, ls] of Object.entries(stacked)) {
    test(`#770 5: two tables stacked, ${form}, each read in its own columns, pass`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([lines(...ls)]));
        assert.equal(r.gate1.passed, true, fail);
        const recs = records(r.samples[0].output);
        assert.ok(recs.some(x => Object.values(x).includes('users') && Object.values(x).includes(10)), fail);
    }));
}

// #999 review M2: a stray line built from one row reads it as fixed text,
// but another line of its group reads that row in its columns and so
// reads it right; the row is not in doubt.
test('#770 5: a row another line of its group reads in its columns is not in doubt', withEngine(async (t, bridge) => {
    for (const child of ['\t', '  ']) {
        const ls = ['Mode     Id     Peer  Zone', '-------- ------ ----- -------',
            '2771     camera users edge', child + 'desc: dmz',
            '2853     backup guest dmz', child + 'Members: edge',
            '138      dmz    mgmt  lab', child + 'desc: NONE',
            '1335     backup mgmt  backup', child + 'Port Members: 1/1,2/5',
            '2604     edge   guest backup', child + 'Port Members: dmz'];
        const { r, fail } = await check(bridge, named([lines(...ls)]));
        assert.equal(r.gate1.passed, true, fail);
        const recs = records(r.samples[0].output);
        assert.ok(recs.some(x => Object.values(x).includes(2771) && Object.values(x).includes('camera')), fail);
    }
}));

// #999 review S4: a row with an empty cell read into the group of a
// "Total: 3" footer: gate 1 fails, and the doubt can land on the footer's
// line (the line read as fixed text where another line captures), not
// the row's.
test('#770 5: a row with an empty cell beside a footer fails gate 1', withEngine(async (t, bridge) => {
    const samples = named([lines('switch# show table', 'Port       Name', '---------  --------------', 'Gi1/1      uplink', 'Gi1/2      lab', 'Gi1/3', 'Total: 3')]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), fail);
}));

// #999 review r999b S2: paged output repeats the header, or a separator
// rule splits the rows, inside one table. A rule line of the same dash
// runs (and a header line of the same word spans right above it) keeps
// the rows going in the same columns: "1087 days, 21:24:36" read as three
// values under "Uptime" fails gate 1 below either.
const UPTIME = ['Peer        Uptime               State', '----------  -------------------  -----', '192.0.2.1   12:01:02             up', '192.0.2.2   13:01:02             up'];
const LATER = ['192.0.2.3   1087 days, 21:24:36  down', '192.0.2.4   87 days, 01:24:36    down'];
const between = {
    'the header repeated': UPTIME.slice(0, 2),
    'a separator rule': UPTIME.slice(1, 2),
};
for (const [form, ls] of Object.entries(between)) {
    test(`#770 5: rows split in one column after ${form} fail gate 1`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([lines(...UPTIME, ...ls, ...LATER)]));
        assert.equal(r.gate1.passed, false, fail);
        assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), fail);
    }));
    test(`#770 5: rows in their columns after ${form} pass`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([lines(...UPTIME, ...ls, '192.0.2.3   11:24:36             down', '192.0.2.4   01:24:36             down')]));
        assert.equal(r.gate1.passed, true, fail);
    }));
}

test('#770 5: a second table of the same rule runs under other header words passes', withEngine(async (t, bridge) => {
    const ls = ['Vlan  Name      State', '----  --------  ------', '10    users     active', '20    voice     active',
        'Port  Mode      Speed', '----  --------  ------', 'Gi1   access    1000', 'Gi2   trunk     100'];
    const { r, fail } = await check(bridge, named([lines(...ls)]));
    assert.equal(r.gate1.passed, true, fail);
}));

// #999 review r999b S1: two lines of a group match a row, one reading it
// in its columns and one not; which the engine takes depends on the
// lines' order and the rows around. Gate 1 decides on the line the
// engine's source map says read the row: here the one that keeps "alpha"
// (the Owner value) as fixed text, so it fails.
test('#770 5: a row the engine reads with the line off its columns fails gate 1, though another line reads it right', withEngine(async (t, bridge) => {
    const samples = named([
        lines('   Count  Mode     Port    Last Seen Name     Cost', '   ------ -------- ------- --------- -------- -------',
            '   3222   0x6d6b   down    edge      Gi4/23   dmz', '   \tMembers: dmz',
            '   2453   0x0bea   down    backup    Gi3/21   core', '   \tPort Members: 1/8,2/4',
            '   1897   0x77bd   testing alpha     Gi2/15   alpha', '   \tPort Members: NONE'),
        lines('   Proto  Name        Peer Addr  Speed    Mgmt   Owner', '   -----  ----------  ---------  -------  -----  -----',
            '   2392   0x9e5e      printer    No       bravo  alpha', '   \tMembers: 1/2,2/1',
            '   3714   0x9438      camera     Yes      voice  lab', '   \tMembers: NONE',
            '   2790   0x09f1      edge       Yes      spare  dmz', '   \tdesc: alpha',
            '   1749   0x20ef      edge       Yes      mgmt   edge', '   \tMembers: voice'),
    ]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt' && f.sample === 's2' && f.lines.includes(3)), fail);
}));
