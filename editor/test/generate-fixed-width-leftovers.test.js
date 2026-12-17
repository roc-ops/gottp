// Tests for the fixed-width leftovers of #826 and #830 (#829, #831, #694):
// a row one line of a group reads a column off is in doubt even when no
// line of the group reads the other's rows back, since TTP's choice
// between them depends on where the row stands (#829 item 4); a lone
// "\r" moves no row in doubt onto another line (#694); and the items
// already read right, or already loud, stay so. Run from the repo root:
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

/**
 * unseenRight asserts the owner's rule on an unseen sample: each record
 * that holds key's value want[key] is exactly that row of want, read by
 * the header's columns; a row no line reads is left out (loud).
 */
function unseenRight(recs, want, key, fail) {
    for (const w of want) {
        const got = recs.filter(x => String(x[key]) === String(w[key]));
        got.forEach(g => assert.deepEqual(g, w, `${w[key]} read by the header's columns\n${fail}`));
    }
    recs.forEach(x => assert.ok(want.some(w => String(w[key]) === String(x[key])), `no record of another row's values: ${JSON.stringify(x)}\n${fail}`));
}

// --- #829 item 4: one-way off-column readings ---

const MLT_HEAD = 'Id  Name             Members        Bpdu   Mode     Status    Type';
const MLT = lines(MLT_HEAD,
    '1   Trunk #1         1/1-1/2        All    Basic    Enabled   Trunk',
    '2   Trunk #2         NONE           All    Basic    Disabled',
    '3   Trunk #3         NONE           All    Basic    Disabled',
    '4   Core Link        2/1-2/4        All    Basic    Enabled   Trunk');

test('a row the wider line of its group reads a column off is in doubt: TTP gives it that line where it opens a sample (#829 item 4)', withEngine(async (t, bridge) => {
    // "2  Trunk #2  NONE  All  Basic  Disabled" has no Type. The line
    // with a Type reads it too, a column off (name=Trunk, members=#2,
    // ..., type=Disabled); the line without one never reads the rows
    // with a Type. TTP keeps the first of a group's lines that match a
    // row inside an open record but the last before the sample's first
    // record, so whichever order the lines take, a row in one place or
    // the other is read off its columns: an unseen sample that opens
    // with it. Gate 1 fails rather than pass the template.
    const samples = named([MLT]);
    const { tpl, r, fail } = await check(bridge, samples);
    const unseen = lines(MLT_HEAD,
        '5   Trunk #5         NONE           All    Basic    Disabled',
        '1   Trunk #1         1/1-1/2        All    Basic    Enabled   Trunk');
    const { recs } = await parse(bridge, tpl, unseen);
    const five = recs.find(x => x.id === 5);
    const right = { id: 5, name: 'Trunk #5', members: 'NONE', bpdu: 'All', mode: 'Basic', status: 'Disabled' };
    if (r.gate1.passed) assert.deepEqual(five, right, `gate 1 passed, so the unseen row is read by its columns\n${fail}`);
    assert.equal(r.gate1.passed, false, fail);
    assert.deepEqual(r.gate1.failures.map(f => [f.rule, f.lines]), [['position-doubt', [3, 4]]], fail);
    // The samples' own rows are read right all the same.
    const seen = records(r.samples[0].output);
    assert.deepEqual(seen.find(x => x.id === 2), { id: 2, name: 'Trunk #2', members: 'NONE', bpdu: 'All', mode: 'Basic', status: 'Disabled' }, fail);
    assert.deepEqual(seen.find(x => x.id === 4), { id: 4, name: 'Core Link', members: '2/1-2/4', bpdu: 'All', mode: 'Basic', status: 'Enabled', type: 'Trunk' }, fail);
}));

const BGP = lines(
    ' BGP table version is 22, local router ID is 192.0.2.1',
    ' Status codes: s suppressed, d damped, h history, * valid, > best, i - internal,',
    '               r RIB-failure, S Stale, m multipath, b backup-path, x best-external',
    ' Origin codes: i - IGP, e - EGP, ? - incomplete',
    '',
    '    Network          Next Hop            Metric LocPrf Weight Path',
    ' *> 192.0.2.1/32     0.0.0.0                  0         32768 i',
    ' *>i192.0.2.2/32     198.51.100.2             0    100      0 i',
    ' *bi192.0.2.9/32     203.0.113.3              0    100      0 10 10 i',
    ' *>                  203.0.113.2                            0 10 10 i',
    ' * i198.51.100.0/24  198.51.100.2             0    100      0 i',
    ' *>                  0.0.0.0                  0         32768 i',
    ' *> 203.0.113.0      0.0.0.0                  0         32768 i',
    ' *>i203.0.113.128    198.51.100.2             0    100      0 i',
    ' *bi198.51.100.192   203.0.113.3              0    100      0 10 10 i',
    ' *>                  203.0.113.2                            0 10 10 i',
    ' *bi198.51.100.208   203.0.113.3              0    100      0 10 10 i',
    ' *>                  203.0.113.2                            0 10 10 i');

test('a row another group\'s line reads a column off is in doubt even when its own line is set apart: that line needn\'t match an unseen row (#829 item 4)', withEngine(async (t, bridge) => {
    // The rows with no Network and no Metric (" *>  203.0.113.2  0 10
    // 10 i") get a line of their own in a group set apart, which reads
    // the samples' rows; an unseen one of one AS ("0 65001 i") isn't
    // read by it, and the table's line reads it a column off as
    // metric=0, weight=65001, path=i, gate 1 passing (r913a M1).
    const samples = named([BGP]);
    const { tpl, r, fail } = await check(bridge, samples);
    if (r.gate1.passed) {
        const H = '    Network          Next Hop            Metric LocPrf Weight Path';
        const { recs } = await parse(bridge, tpl, lines(H, ' *>                  198.51.100.2                           0 65001 i'));
        const got = recs.filter(x => x.next_hop === '198.51.100.2');
        assert.deepEqual(got, [{ col1: '*>', next_hop: '198.51.100.2', weight: 0, path: '65001 i' }], fail);
    }
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), fail);
}));

// An invented route table of the edgerouter shape: a row with no "*>"
// mark (" C       192.0.2.0/24 is directly connected, switch0.1") that
// the marked lines read a column off where it opens a sample.
const ROUTES = lines(
    'Codes: K - kernel, C - connected, S - static, R - RIP, B - BGP',
    '       O - OSPF, IA - OSPF inter area',
    '       > - selected route, * - FIB route, p - stale info',
    '',
    'IP Route Table for VRF "default"',
    'S    *> 0.0.0.0/0 [50/0] via 203.0.113.45, eth9',
    'C    *> 203.0.113.44/30 is directly connected, eth9',
    'B    *> 203.0.113.48/30 [20/0] via 203.0.113.45, eth9, 1d05h38m',
    'C    *> 127.0.0.0/8 is directly connected, lo',
    'B    *> 198.51.100.0/24 [20/0] via 203.0.113.45, eth9, 01:16:38',
    'C    *> 192.0.2.0/24 is directly connected, switch0.1',
    'C       192.0.2.0/24 is directly connected, switch0.1',
    'B    *> 203.0.113.32/30 [20/0] via 203.0.113.45, eth9, 03w0d00h');

test('a route row with no mark that a marked line reads off where it opens a sample is no silent pass (#829 item 4, r913a M1)', withEngine(async (t, bridge) => {
    const samples = named([ROUTES]);
    const { tpl, r, fail } = await check(bridge, samples);
    // (Where it opens a sample, the line with no mark's column reads it
    // with the route inside the rest of the line, where the sample
    // reads it as its own value: the route is lost.)
    if (r.gate1.passed) {
        const bare = 'C       192.0.2.0/24 is directly connected, switch0.1';
        const inSample = records(r.samples[0].output).filter(x => Object.values(x).includes('192.0.2.0/24'));
        const { recs } = await parse(bridge, tpl, lines(bare, 'B    *> 203.0.113.32/30 [20/0] via 203.0.113.45, eth9, 03w0d00h'));
        assert.deepEqual(recs.slice(0, 1), inSample, fail);
    }
}));

// --- #694: a lone "\r" ---

test('a row in doubt after a lone "\\r" is checked on the engine\'s line that holds it (#694)', withEngine(async (t, bridge) => {
    // Generate ends a line at a lone "\r"; the engine, only at "\n". A
    // title "Trunks\r\r\n" is two lines here (one blank) and one there,
    // so each row after it is one line further down here: by Generate's
    // numbers, gate 1 looked a line past each row in doubt, and passed.
    const samples = named(['Trunks\r\r\n' + MLT]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.deepEqual(r.gate1.failures.map(f => [f.rule, f.lines]), [['position-doubt', [4, 5]]], fail);
}));

// --- Items already read right or loud (pins) ---

test('#829 item 1: a sparse partner at a table\'s end reads unseen rows by their columns or not at all', withEngine(async (t, bridge) => {
    const H = 'NAME   RX-PKTS  MTU   TX-PKTS';
    const samples = named([lines(H, 'e3431  -        1500', 'e3432  n/a      9000'), lines(H, 'e3433           1500  -', 'e3434           9000  -')]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    const { recs } = await parse(bridge, tpl, lines(H, 'e3437  7        1500', 'e3438           1500  7', 'e3439  7               8', 'e3440  7        1500  8'));
    unseenRight(recs, [
        { name: 'e3437', rx_pkts: '7', mtu: 1500 },
        { name: 'e3438', mtu: 1500, tx_pkts: '7' },
    ], 'name', fail);
}));

test('#829 item 2: one sparse column beside filled ones reads an unseen row of the other column by its columns or not at all', withEngine(async (t, bridge) => {
    const H = 'NAME  RX-PKTS  TX-PKTS  STATE';
    const samples = named([lines(H, 'eth0  12       5        up', 'eth1  40                down', 'eth2  33       8        up')]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    const { recs, unmatched } = await parse(bridge, tpl, lines(H, 'eth8  4        7        up', 'eth9           7        up'));
    // (The empty-cell row is read by its line of the filled columns, #971.)
    unseenRight(recs, [{ name: 'eth8', rx_pkts: 4, tx_pkts: '7', state: 'up' }, { name: 'eth9', tx_pkts: '7', state: 'up' }], 'name', fail);
    assert.deepEqual(unmatched, [], fail);
}));

test('#829 item 3: one-space header cells read an unseen row off its header words not at all', withEngine(async (t, bridge) => {
    const H = 'NAME  RX-PKTS MTU TX-PKTS STATE';
    const samples = named([lines(H, 'e0a   12      1500 7      up', 'e0b   40      9000 9      down')]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    for (const row of ['e0c   7 1500        up', 'e0d         1500 7    up']) {
        const { recs, unmatched } = await parse(bridge, tpl, lines(H, row));
        assert.deepEqual(recs.filter(x => x.name), [], `${row}\n${fail}`);
        assert.deepEqual(unmatched, [2], `${row}\n${fail}`);
    }
}));

test('#829 item 7: a dense one-space table reads a value wider than its header under its own column', withEngine(async (t, bridge) => {
    const H = 'NAME RX MTU TX STATE';
    const samples = named([lines(H, 'e0a  12 1500 7 up', 'e0b  40 9000 9 down')]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    const { recs } = await parse(bridge, tpl, lines(H, 'e0c  1 1234567 7 up'));
    assert.deepEqual(recs, [{ name: 'e0c', rx: 1, mtu: 1234567, tx: 7, state: 'up' }], fail);
}));

test('#829 owner note: a ports table with an empty Name and Config-mode reads an unseen row by its header columns', withEngine(async (t, bridge) => {
    const H = '  Port     Name       Status  Config-mode   Speed    Type       Tagged Untagged';
    const R = '  -------- ---------- ------- ------------- -------- ---------- ------ --------';
    const samples = named([lines(H, R,
        '  A1                  Up      Auto          1000FDx  100/1000T  No     1',
        '  A2       Server-2   Up      Auto          1000FDx  100/1000T  No     1',
        '  A3                  Down    Auto          1000FDx  100/1000T  No     1',
        '  A4       Camera-4   Up                    100FDx   100/1000T  No     20',
        '  A5                  Up                    1000FDx  100/1000T  Multi  10')]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    const { recs } = await parse(bridge, tpl, lines(H, R,
        '  A22                 Up      Auto          1000FDx  100/1000T  No     1',
        '  A21      Printer-1  Up                    1000FDx  100/1000T  No     10'));
    unseenRight(recs, [
        { port: 'A22', status: 'Up', config_mode: 'Auto', speed: '1000FDx', type: '100/1000T', tagged: 'No', untagged: 1 },
        { port: 'A21', name: 'Printer-1', status: 'Up', speed: '1000FDx', type: '100/1000T', tagged: 'No', untagged: 10 },
    ], 'port', fail);
    assert.equal(recs.length, 2, fail);
}));

test('#694: key=value summary lines under a table are no table rows: gate 1 fails, not pass with them read as a row', withEngine(async (t, bridge) => {
    const ping = lines(
        '  SEQ HOST                                     SIZE TTL TIME  STATUS',
        '    0 192.0.2.8                                  56  64 15ms',
        '    1 192.0.2.8                                  56  64 14ms',
        '    sent=2 received=2 packet-loss=0% min-rtt=14ms avg-rtt=14ms max-rtt=15ms');
    const { r, fail } = await check(bridge, named([ping]));
    assert.equal(r.gate1.passed, false, fail);
    assert.deepEqual(r.gate1.failures.map(f => [f.rule, f.lines]), [['unmatched-line', [4]]], fail);
}));

test('#831 item 2: a right-aligned "Port #" column whose samples use different gaps reads its rows, and no header line as data', withEngine(async (t, bridge) => {
    const samples = named([
        lines('Port    Port #', 'eth0        12', 'eth1         3'),
        lines('Port  Port #', 'eth2      45', 'eth3       6')]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(r.samples.map(s => records(s.output)), [
        [{ port: 'eth0', port_nr: 12 }, { port: 'eth1', port_nr: 3 }],
        [{ port: 'eth2', port_nr: 45 }, { port: 'eth3', port_nr: 6 }]], fail);
    const { recs, unmatched } = await parse(bridge, tpl, lines('Port      Port #', 'eth9           7'));
    assert.deepEqual(recs, [{ port: 'eth9', port_nr: 7 }], fail);
    assert.deepEqual(unmatched, [], fail);
}));

test('#831 item 4: identical one-space header lines whose samples place the words differently fail gate 1', withEngine(async (t, bridge) => {
    const samples = named([
        lines('Ab Cd Ef', 'x1    y1 z1', 'x2    y2 z2'),
        lines('Ab Cd Ef', 'p1 q1    r1', 'p2 q2    r2')]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
}));

test('#694 f3: a column headed "Out packets" on one line in one sample and on two in another reads its values under one name', withEngine(async (t, bridge) => {
    const samples = named([
        lines('Port   In       Out', '               packets', 'gx0    12       34', 'gx1    56       78'),
        lines('Port   In       Out packets', 'gx2    9        10')]);
    const { r, fail } = await check(bridge, samples);
    assert.deepEqual(r.samples.map(s => records(s.output)), [
        [{ in: 12, out_packets: 34, port: 'gx0' }, { in: 56, out_packets: 78, port: 'gx1' }],
        [{ in: 9, out_packets: 10, port: 'gx2' }]], fail);
}));

test('#694: an unheaded column of single values between headed columns is no silent pass', withEngine(async (t, bridge) => {
    const samples = named([lines('Port   Speed      Mode', 'gx0    100    -   full', 'gx1    1000   -   half', 'gx2    10     -   auto')]);
    const { r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
}));
