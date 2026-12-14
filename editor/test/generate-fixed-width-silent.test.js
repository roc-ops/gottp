// Tests for the fixed-width leftovers of #901 and #913 (#917, #919):
// each silent wrong value they left is a correct read or a loud result
// (an unmatched line, a gate 1 failure, a row in doubt), and valid tables
// get no new finding. Where structure can't tell a wrong read from a
// valid one, the current reading is pinned as a known limit. Run from the
// repo root:
//   node --test editor/test/*.test.js
// The inputs are invented (documentation IPs, made-up names).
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
            if (Object.values(x).every(v => v === null || typeof v !== 'object')) out.push(x);
            else Object.values(x).forEach(walk);
        }
    };
    walk(data);
    return out;
}

/** parse runs template tpl over text: its records, and the numbers of the lines no group read. */
async function parse(bridge, tpl, text) {
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    const read = new Set();
    Object.values((p.sourceMap && p.sourceMap.Inputs) || {}).forEach(inp => (inp.Lines || []).forEach(L => {
        if ((L.Matches || []).length) read.add(L.LineNumber + 1);
    }));
    const unmatched = [];
    text.split('\n').forEach((l, i) => l.trim() && !read.has(i + 1) && unmatched.push(i + 1));
    return { recs: records(p.data), unmatched };
}


const IF_HEAD = 'Interface        Vlan   Status   Description';

// --- #917 item 1: a one-word row in the middle of a table ---

test('#917 item 1: a one-word row in the middle of a table is a record of its own, and an unseen one is read, never eaten in silence', withEngine(async (t, bridge) => {
    // Before, "Gi2/0/16" was a void line of its own text: the sample's
    // row had no record, and TTP's "\d+" in that literal ate the unseen
    // "Gi1/0/18" with no record and no unmatched line.
    const samples = named([
        lines(IF_HEAD, 'Gi3/0/28         808    trunk    down', 'Gi1/0/24         745    core     trunk', 'Gi2/0/16', 'Gi1/0/0          172    edge     core'),
        lines(IF_HEAD, 'Gi3/0/30         716    cam      edge', 'Gi1/0/47         447    lab      spare', 'Gi1/0/30         779    spare    core'),
    ]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    assert.doesNotMatch(tpl, /^Gi2\/0\/16/m, fail);
    const own = records(r.samples[0].output);
    assert.ok(own.some(x => Object.values(x).includes('Gi2/0/16')), `the sample's one-word row has a record\n${JSON.stringify(own)}\n${fail}`);
    assert.deepEqual(own.find(x => x.interface === 'Gi1/0/24'), { interface: 'Gi1/0/24', vlan: 745, status: 'core', description: 'trunk' }, fail);
    const unseen = lines(IF_HEAD, 'et20', 'Gi1/0/18', 'gx25             470    up       up', 'Po19             112    core     core');
    const { recs, unmatched } = await parse(bridge, tpl, unseen);
    for (const [n, w] of [[2, 'et20'], [3, 'Gi1/0/18']]) {
        const held = recs.filter(x => Object.values(x).includes(w));
        assert.ok(held.length > 0 || unmatched.includes(n), `${w}: read or unmatched, never lost in silence\n${JSON.stringify(recs)}\n${fail}`);
        held.forEach(x => assert.deepEqual(Object.values(x), [w], `${w} is a record of its own word only\n${fail}`));
    }
    assert.deepEqual(recs.find(x => x.interface === 'gx25'), { interface: 'gx25', vlan: 470, status: 'up', description: 'up' }, fail);
}));

// --- #917 item 4: names of letters only in a table with one-word rows ---

const ALPHA = [
    ['a lead one-word row over rows named mgmt and tun',
        lines(IF_HEAD, 'Gi3/0/43', 'mgmt             886    down     up', 'Po9              623    cam      uplink', 'et9              804    spare    edge', 'tun              823    core     spare'),
        [{ interface: 'mgmt', vlan: 886, status: 'down', description: 'up' }, { interface: 'tun', vlan: 823, status: 'core', description: 'spare' }, { interface: 'Po9', vlan: 623, status: 'cam', description: 'uplink' }]],
    ['a mid one-word row between rows named mgmt and tun',
        lines(IF_HEAD, 'mgmt             10     up       core', 'Gi1/0/9', 'Gi1/0/2          20     down     edge', 'tun              30     up       lab'),
        [{ interface: 'mgmt', vlan: 10, status: 'up', description: 'core' }, { interface: 'Gi1/0/2', vlan: 20, status: 'down', description: 'edge' }, { interface: 'tun', vlan: 30, status: 'up', description: 'lab' }]],
];
for (const [what, text, want] of ALPHA) {
    test(`#917 item 4: ${what}: every row is read by the header's columns, by position, whatever its letters`, withEngine(async (t, bridge) => {
        const samples = named([text]);
        const { r, fail } = await check(bridge, samples);
        assert.equal(r.gate1.passed, true, fail);
        const own = records(r.samples[0].output);
        for (const w of want) assert.deepEqual(own.find(x => x.interface === w.interface), w, `${JSON.stringify(own)}\n${fail}`);
    }));
}

test('#917 item 4: a one-word row of letters only ("lo") between rows is a record of its own, not a void line', withEngine(async (t, bridge) => {
    const samples = named([lines(IF_HEAD, 'Gi1/0/1          10     up       core', 'lo', 'Gi1/0/2          20     down     edge', 'Gi1/0/3          30     up       lab')]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    assert.doesNotMatch(tpl, /^lo\b/m, fail);
    const own = records(r.samples[0].output);
    assert.ok(own.some(x => Object.values(x).includes('lo')), `${JSON.stringify(own)}\n${fail}`);
    assert.equal(own.filter(x => x.interface).length, 3, fail);
}));

// --- #917 item 3: a forced cut proves no column start ---

test('#917 item 3: a two-word cell off its column\'s start stays in doubt when another row touches one space before the column', withEngine(async (t, bridge) => {
    // "fault lab", "lab" one space before PEER, is cut by its word count
    // alone; before, its start made "down core b" a cell of Peer, and p2
    // passed with state=admin.
    for (const extra of [['p3      fault lab'], ['p3      down   lab x', 'p4      fault lab']]) {
        const samples = named([lines('NAME    STATE  PEER', 'p1      up     core a', 'p2      admin down core b', ...extra)]);
        const { r, fail } = await check(bridge, samples);
        assert.equal(r.gate1.passed, false, fail);
        assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), fail);
        assert.ok(r.gate1.failures.some(f => f.lines.includes(3)), fail);
    }
}));

test('#917 item 3: two-word cells standing apart at their column\'s start still pass', withEngine(async (t, bridge) => {
    const samples = named([lines('NAME    STATE  PEER', 'p1      up     core a', 'p2      down   core b', 'p3      fault  lab')]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(records(r.samples[0].output).find(x => x.name === 'p2'), { name: 'p2', state: 'down', peer: 'core b' }, fail);
}));

// --- #919 item 2: a header with a digit in a word ---

const PORT1 = 'Port  Port1  State';
for (const [what, rows] of [
    ['over rows of placeholders', ['-     -      -', '-     -      -', '-     -      -']],
    ['over one row of placeholders', ['-     -      -']],
]) {
    test(`#919 item 2: a header line with a digit in a word, ${what}, is never read as a record in silence`, withEngine(async (t, bridge) => {
        // Before, it was {port: "Port1"} with gate 1 passing.
        const samples = named([lines(PORT1, ...rows)]);
        const { r, fail } = await check(bridge, samples);
        assert.equal(r.gate1.passed, false, fail);
        assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), fail);
        assert.ok(r.gate1.failures.some(f => f.lines.includes(1)), fail);
    }));
}

test('#919 item 2, known limit: a header line with a digit in a word over rows read as data is read as a record of its own', withEngine(async (t, bridge) => {
    // "Port  Port1  State" over "Gi1  12  up": the first row of a table
    // printed sideways ("Ports  5  23" over "Port Names  none  none"), a
    // row over its table's rows, a "Name:  Management" line over
    // "Status:  Active" have the same structure (a line read with values,
    // each word starting where a word starts in the data lines under it)
    // and are valid: position can't tell them apart, so this is left as
    // it was. If this changes, the limit is gone: make it a test of the fix.
    const samples = named([lines(PORT1, 'Gi1   12     up', 'Gi2   13     down')]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(records(r.samples[0].output).some(x => x.port === 'Port1'), fail);
}));

test('#919 item 2: a header with a digit in a word that one group reads with a row under it fails gate 1, by the row over placeholders', withEngine(async (t, bridge) => {
    // "Port  Port1  State" over "-", "Gi1  12  up", "-": the header and
    // the row are one record of the info group, so the header itself is
    // not put in doubt (a record's "label : value" lines, their words in
    // one column, have that structure and are valid); the row, its words
    // where the placeholders under it start, is, and gate 1 fails.
    const samples = named([lines(PORT1, '-     -      -', 'Gi1   12     up', '-     -      -')]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), fail);
}));

test('#919 item 2: a digit-free header over rows of placeholders is as before, a void line', withEngine(async (t, bridge) => {
    const samples = named([lines('Port  Vlan  State', '-     -      -', '-     -      -')]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
}));

test('#919 item 2: a line of values over rows its columns don\'t line up with passes as before', withEngine(async (t, bridge) => {
    const samples = named([lines('Unit 1 ready', 'Port   Vlan   State', 'Gi1    12     up', 'Gi2    13     down')]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
}));

// --- #919 item 3: every line ends "\r\r\n" ---

const MLT_HEAD = 'Id  Name             Members        Bpdu   Mode     Status    Type';
const MLT_ROWS = [MLT_HEAD,
    '1   Trunk #1         1/1-1/2        All    Basic    Enabled   Trunk',
    '2   Trunk #2         NONE           All    Basic    Disabled',
    '3   Trunk #3         NONE           All    Basic    Disabled',
    '4   Core Link        2/1-2/4        All    Basic    Enabled   Trunk'];

test('#919 item 3: with every line ending "\\r\\r\\n", the MLT shape fails gate 1 as it does with "\\n"', withEngine(async (t, bridge) => {
    // Before, each "\r\r\n" was a line break and a blank line: no table,
    // and rows 3 and 4 read as one record with gate 1 passing.
    const samples = named([MLT_ROWS.join('\r\r\n') + '\r\r\n']);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.deepEqual(r.gate1.failures.map(f => [f.rule, f.lines]), [['position-doubt', [3, 4]]], fail);
}));

test('#919 item 3: a table with every line ending "\\r\\r\\n" is read by its header, as with "\\n"', withEngine(async (t, bridge) => {
    const rows = ['Port      Vlan    Speed', 'gi1       10      1000', 'gi2       20      100', 'gi3       30      10'];
    const samples = named([rows.join('\r\r\n') + '\r\r\n']);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(records(r.samples[0].output), [{ port: 'gi1', vlan: 10, speed: 1000 }, { port: 'gi2', vlan: 20, speed: 100 }, { port: 'gi3', vlan: 30, speed: 10 }], fail);
}));

test('#919 item 3: a title ending "\\r\\r\\n" over the MLT shape keeps its doubt lines (#694)', withEngine(async (t, bridge) => {
    const samples = named(['Trunks\r\r\n' + MLT_ROWS.join('\n') + '\n']);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.deepEqual(r.gate1.failures.map(f => [f.rule, f.lines]), [['position-doubt', [4, 5]]], fail);
}));

// --- #919 item 1: known limit ---

const BGP_HEAD = '    Network          Next Hop            Metric LocPrf Weight Path';
const BGP_IOS_GLUED = lines(BGP_HEAD,
    ' *> 198.51.100.0/26  0.0.0.0                  0         32768 i',
    ' *>i198.51.100.64/26 192.0.2.2                0    100      0 i',
    ' *bi203.0.113.0/26   192.0.2.3                0    100      0 10 10 i',
    ' *>                  192.0.2.4                              0 10 10 i',
    ' *> 203.0.113.64/26  0.0.0.0                  0         32768 i');

test('#919 item 1, known limit: an unpinned table with an empty column between columns of numbers reads an unseen row by word order', withEngine(async (t, bridge) => {
    // The table can't be pinned (Path is a cell of several words, ADR
    // 0007), and one line skips LocPrf between Metric and Weight. An
    // unseen row with LocPrf empty but read by the line with LocPrf puts
    // Weight's value under locprf. The structure, an unpinned table with
    // an empty middle column, is that of valid tables (a port table with
    // no Name, an inventory with no Version) that read right: only the
    // kinds of the values tell them apart, so this is left as it is.
    // If this changes, the limit is gone: make it a test of the fix.
    const samples = named([BGP_IOS_GLUED]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    const { recs } = await parse(bridge, tpl, lines(BGP_HEAD, ' *> 198.51.100.0/26  0.0.0.0                  0         32768 i', ' *>i203.0.113.0/26   192.0.2.194              0         0 10 i'));
    const row = recs.find(x => x.next_hop === '192.0.2.194');
    assert.deepEqual([row.locprf, row.weight], [0, 10], fail);
}));

// --- #917 item 2: known limit ---

const SPEED_HEAD = 'Peer  MTU  Configured Speed  LINK-UPS';

test('#917 item 2, known limit: an unpinned table whose end column no sample fills reads an unseen end value under the column before it', withEngine(async (t, bridge) => {
    // Configured Speed is a name of two words its values sit under only
    // in part, so the table can't be pinned (ADR 0007), and no sample
    // fills LINK-UPS. An unseen row with Configured Speed empty and a
    // LINK-UPS value is read by word order: the value goes to speed.
    // Rejecting this shape would fail the many valid tables whose last
    // column is often empty (#875 item 4), and only the kinds of the
    // values tell the two apart, so it is left as it is.
    // If this changes, the limit is gone: make it a test of the fix.
    const samples = named([
        lines(SPEED_HEAD, 'zzdc0 on', 'ethq1 err              9304', 'tenn2 err               579', 'tedr3 up              67033', 'pogk4 up             835282'),
        lines(SPEED_HEAD, 'poxa5 up', 'e0at6 err              1133', 'gxer7 off              4611'),
        lines(SPEED_HEAD, 'e0av8 up', 'e0ad9 on              82039', 'e0a10 off            838763'),
    ]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    assert.doesNotMatch(tpl, /column\(/, fail);
    const { recs, unmatched } = await parse(bridge, tpl, lines(SPEED_HEAD, 'e0a15 err                          77'));
    assert.deepEqual(unmatched, [], fail);
    const row = recs.find(x => x.peer === 'e0a15');
    assert.equal(row.speed ?? row.configured_speed, 77, fail);
}));

// --- #917 item 1, review r938a: one-word rows are a list group of their own ---

/** valuesOf runs tpl over text: the value records, the info records and the unmatched lines. */
async function valuesOf(bridge, tpl, text) {
    const { recs, unmatched } = await parse(bridge, tpl, text);
    return { values: recs.filter(x => 'value' in x).map(x => x.value), recs, unmatched };
}

const TAG_HEAD = ['Tag Name                   Description', '------------------------------------------'];

test('#917 item 1: two unseen one-word rows under label:value lines are each a value record, never one folded into the info record', withEngine(async (t, bridge) => {
    const samples = named([lines('Number of Tags: 4', '', ...TAG_HEAD,
        'TG_One                     TG_One', 'TG_Two', 'TG_Three                   TG_Three', 'other-tag                  other tag')]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    assert.match(tpl, /<group name="records\*">\n\{\{ value /, fail);
    const { values, recs, unmatched } = await valuesOf(bridge, tpl, lines('Number of Tags: 5', '', ...TAG_HEAD,
        'TG_Ten                     TG_Ten', 'TG_Eleven', 'TG_Twelve', 'TG_Thirteen                TG_Thirteen'));
    assert.deepEqual(unmatched, [], fail);
    assert.deepEqual(values, ['TG_Eleven', 'TG_Twelve'], fail);
    assert.equal(recs.find(x => 'number_of_tags' in x).number_of_tags, 5, fail);
}));

test('#917 item 1: a mid one-word row after Device:/Uptime: lines reads every unseen one-word row', withEngine(async (t, bridge) => {
    const samples = named([
        lines('Device: sw1', 'Uptime: 5d', '', IF_HEAD, 'Gi1/0/1          10     up       core', 'Gi1/0/2', 'Gi1/0/3          30     up       lab'),
        lines('Device: sw2', 'Uptime: 7d', '', IF_HEAD, 'Gi1/0/1          10     up       core', 'Gi1/0/3          30     up       lab'),
    ]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    const { values, recs, unmatched } = await valuesOf(bridge, tpl, lines('Device: sw3', 'Uptime: 1d', '', IF_HEAD,
        'Gi1/0/1          10     up       core', 'Po7', 'Po8', 'Gi1/0/3          30     up       lab'));
    assert.deepEqual(unmatched, [], fail);
    assert.deepEqual(values, ['Po7', 'Po8'], fail);
    assert.equal(recs.find(x => 'device' in x).device, 'sw3', fail);
}));

test('#917 item 1: with no label lines, a lead one-word row and a mid one read every unseen one-word row', withEngine(async (t, bridge) => {
    // A guard, not a pin: these pass on 305fed53 too. Without label lines
    // over the table each one-word row is a record already; the label-line
    // cases of review r938b are pinned below.
    for (const texts of [
        [lines(IF_HEAD, 'Gi1/0/9', 'Gi1/0/1          10     up       core', 'Gi1/0/3          30     up       lab')],
        [lines(IF_HEAD, 'Gi1/0/1          10     up       core', 'Gi1/0/2', 'Gi1/0/3          30     up       lab')],
        [lines(IF_HEAD, 'Gi1/0/9', 'Gi1/0/1          10     up       core', 'Gi1/0/3          30     up       lab'),
            lines(IF_HEAD, 'Gi1/0/1          10     up       core', 'Gi1/0/3          30     up       lab')],
    ]) {
        const samples = named(texts);
        const { tpl, r, fail } = await check(bridge, samples);
        assert.equal(r.gate1.passed, true, fail);
        const { values, unmatched } = await valuesOf(bridge, tpl, lines(IF_HEAD, 'Po3', 'Gi1/0/1          10     up       core', 'Po4', 'Po5', 'Gi1/0/3          30     up       lab'));
        assert.deepEqual(unmatched, [], fail);
        assert.deepEqual(values, ['Po3', 'Po4', 'Po5'], fail);
    }
}));

// --- #917 item 1, review r938b: a lead one-word row in one sample but not every one ---

const ifRow = (n, v, st, d) => n.padEnd(17) + String(v).padEnd(7) + st.padEnd(9) + d;

test('#917 item 1: a lead one-word row under a label line in one sample of two reads two unseen lead rows', withEngine(async (t, bridge) => {
    const samples = named([
        lines('Device: sw1', IF_HEAD, 'Gi1/0/9', ifRow('Gi1/0/1', 10, 'up', 'core'), ifRow('Gi1/0/3', 30, 'up', 'lab')),
        lines('Device: sw2', IF_HEAD, ifRow('Gi1/0/1', 10, 'up', 'core')),
    ]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    const { values, recs, unmatched } = await valuesOf(bridge, tpl, lines('Device: sw3', IF_HEAD, 'Po7', 'Po8', ifRow('Gi1/0/1', 10, 'up', 'core')));
    assert.deepEqual(unmatched, [], fail);
    assert.deepEqual(values, ['Po7', 'Po8'], fail);
    assert.equal(recs.find(x => 'device' in x).device, 'sw3', fail);
}));

test('#917 item 1: a lead one-word row in the first of two sections reads two unseen lead rows and one in the other section', withEngine(async (t, bridge) => {
    const samples = named([lines('Switch 1', IF_HEAD, 'Gi1/0/9', ifRow('Gi1/0/1', 10, 'up', 'core'), ifRow('Gi1/0/3', 30, 'up', 'lab'), '',
        'Switch 2', IF_HEAD, ifRow('Gi2/0/1', 10, 'up', 'core'), ifRow('Gi2/0/3', 30, 'up', 'lab'))]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    const { values, unmatched } = await valuesOf(bridge, tpl, lines('Switch 1', IF_HEAD, 'Gi1/0/9', 'Gi1/0/8', ifRow('Gi1/0/1', 10, 'up', 'core'), '',
        'Switch 2', IF_HEAD, 'Po2', ifRow('Gi2/0/1', 10, 'up', 'core')));
    assert.deepEqual(unmatched, [], fail);
    assert.deepEqual(values.slice().sort(), ['Gi1/0/8', 'Gi1/0/9', 'Po2'], fail);
}));

test('#917 item 1: a one-word row with the same text as the next row\'s first cell is a record by its place, and an unseen one is read', withEngine(async (t, bridge) => {
    // (By its place, as any one-word row between rows: the text it shares
    // with a row next to it is no evidence, so at worst a duplicate value.)
    const samples = named([lines('Number of ports: 31', '', IF_HEAD, ifRow('te62', 35, 'spare', 'core'), 'Po36', ifRow('Po36', 264, 'edge', 'lab'), ifRow('gx22', 449, 'edge', 'down'))]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    const { values, recs, unmatched } = await valuesOf(bridge, tpl, lines('Number of ports: 46', '', IF_HEAD, ifRow('Gi2/0/23', 340, 'core', 'lab'),
        ifRow('Po30', 183, 'trunk', 'spare'), 'Po29', 'Po3', ifRow('Po23', 396, 'edge', 'core')));
    assert.deepEqual(unmatched, [], fail);
    assert.deepEqual(values, ['Po29', 'Po3'], fail);
    assert.equal(recs.find(x => 'number_of_ports' in x).number_of_ports, 46, fail);
}));
