// Tests for the Generate heuristic's tables: fixed-width columns sliced at
// the header's cell positions, with spaces inside values and empty cells
// (#513), and tables with no header or of key=value rows (#519). Run from
// the repo root:
//   node --test editor/test/*.test.js
// Excerpts from ntc-templates (public, Apache 2.0) have their addresses
// swapped for documentation IPs and locally administered MACs.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { Worker } = require('node:worker_threads');
const path = require('node:path');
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

/** vars is the variable names of a template line, in order. */
const vars = line => [...line.matchAll(/\{\{ (\w+)/g)].map(m => m[1]).filter(n => n !== '_start_' && n !== 'ignore');
/** body is the template without its void group. */
const body = tpl => tpl.replace(/<group void="">\n[\s\S]*?\n<\/group>\n/, '');
/** dataLines is the template lines outside the void group with a variable. */
const dataLines = tpl => body(tpl).split('\n').filter(l => /\{\{/.test(l));
/** groupNames is the data groups' names, in order. */
const groupNames = tpl => [...body(tpl).matchAll(/^<group name="([^"*]+)\*?">$/gm)].map(m => m[1]);
/** literals is the literal words of a data line (text outside its variables). */
// (A variable ends at the first " }}": its re() may hold "{1}".)
const literals = line => line.replace(/\{\{.*?\}\}/g, ' ').split(/\s+/).filter(Boolean);

async function check(bridge, samples, tpl) {
    return gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
}
const failures = r => JSON.stringify(r.gate1.failures.slice(0, 6), null, 1);

/** records is the list of records under the first key of a sample's output. */
function records(r, i = 0) {
    const out = r.samples[i].output;
    const top = Array.isArray(out) ? out[0] : out;
    const lists = Object.values(top || {}).filter(Array.isArray);
    assert.equal(lists.length, 1, JSON.stringify(top));
    return lists[0];
}

// ntc-templates' cisco_ios show interfaces status (first sample, cut down):
// values with spaces, an empty Name, a name that fills its column so one
// space is left before the status, and a name that pushes the status right.
const IF_STATUS = [
    'Port      Name               Status       Vlan       Duplex  Speed Type',
    'Gi1/0/1                      notconnect   1            auto   auto 10/100/1000BaseTX',
    'Gi1/0/2   AccessPoint        connected    8          a-full a-1000 10/100/1000BaseTX',
    'Gi1/0/3   John\'s Office      notconnect   1            auto   auto 10/100/1000BaseTX',
    'Gi1/0/6   Spaced Example     connected    8          a-full  a-100 10/100/1000BaseTX',
    'Gi1/0/7   Trunk Example      suspended    trunk      a-full a-1000 1000BaseSX SFP',
    'Gi1/0/8   SFP Not Present    notconnect   1            auto   auto Not Present',
    'Gi1/0/10  Management         notconnect   routed       auto   auto 10/100BaseTX',
    'Gi1/0/13  Half Duplex 2950-S notconnect   16         a-half   auto 10/100BaseTX',
    'Gi1/0/16  Multi Space to the err-disabled 16         a-half   auto 10/100BaseTX',
    '',
].join('\n');
const IF_COLUMNS = ['port', 'name', 'status', 'vlan', 'duplex', 'speed', 'type'];

test('a one-line header slices its rows at the header cells: one group, one line per Type word count, no colN (#513)', () => {
    const tpl = gc.heuristicTemplate(IF_STATUS);
    assert.deepEqual(groupNames(tpl), ['ports'], tpl);
    // Name and Type both touch a neighbour ("Half Duplex 2950-S
    // notconnect", "auto 10/100BaseTX"): Name takes any word count, Type
    // has a line per word count (one or two), so a line reads a row one
    // way only (#513).
    const lines = dataLines(tpl);
    assert.equal(lines.length, 2, tpl);
    lines.forEach(l => {
        assert.deepEqual(vars(l), IF_COLUMNS, tpl);
        // No data value is written as a literal, and no name is a value or colN.
        assert.deepEqual(literals(l), [], tpl);
    });
    assert.doesNotMatch(tpl, /\{\{ col\d|rows_\d|ORPHRASE/, tpl);
});

test('values with spaces are one value and an empty cell leaves its field empty (#513)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(IF_STATUS);
    const r = await check(bridge, [IF_STATUS], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    assert.equal(r.unmatched, 0, tpl);
    const recs = records(r);
    assert.equal(recs.length, 9, JSON.stringify(recs, null, 1));
    const by = Object.fromEntries(recs.map(x => [x.port, x]));
    // The empty Name leaves name empty; the status stays the status.
    assert.ok(!by['Gi1/0/1'].name, JSON.stringify(by['Gi1/0/1']));
    assert.equal(by['Gi1/0/1'].status, 'notconnect');
    assert.equal(String(by['Gi1/0/1'].vlan), '1');
    assert.equal(by['Gi1/0/3'].name, 'John\'s Office');
    assert.equal(by['Gi1/0/7'].name, 'Trunk Example');
    assert.equal(by['Gi1/0/7'].type, '1000BaseSX SFP');
    assert.equal(by['Gi1/0/8'].name, 'SFP Not Present');
    assert.equal(by['Gi1/0/8'].type, 'Not Present');
    assert.equal(by['Gi1/0/8'].speed, 'auto');
    // A name filling its column, one space before the status.
    assert.equal(by['Gi1/0/13'].name, 'Half Duplex 2950-S');
    assert.equal(by['Gi1/0/13'].status, 'notconnect');
    // A name pushing the status one space to the right (overflow).
    assert.equal(by['Gi1/0/16'].name, 'Multi Space to the');
    assert.equal(by['Gi1/0/16'].status, 'err-disabled');
    assert.equal(String(by['Gi1/0/16'].vlan), '16');
}));

// A header cell of two words over one column ("MAC Address"), a header
// cell whose second word is a column of its own ("Speed Type"), a value
// wider than its header (right-aligned "a-1000" under "Speed"), and empty
// cells in the middle and at the end of a row.
const MIXED = [
    'Interface   MAC Address      Vlan  Desc            Speed Type',
    'Gi1/0/1     0211.2233.4401   10    uplink to core a-1000 copper',
    'Gi1/0/2     0211.2233.4402         spare            auto copper',
    'Gi1/0/3     0211.2233.4403   30                    a-100',
    'Gi1/0/4     0211.2233.4404   40    lab bench        auto fiber',
    '',
].join('\n');

test('header cells split only where the rows split them; empty cells are empty, not shifted (#513)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(MIXED);
    assert.deepEqual(groupNames(tpl), ['interfaces'], tpl);
    const lines = dataLines(tpl);
    lines.forEach(l => assert.deepEqual(literals(l), [], tpl));
    assert.deepEqual([...new Set(lines.flatMap(vars))], ['interface', 'mac_address', 'vlan', 'desc', 'speed', 'type'], tpl);
    const r = await check(bridge, [MIXED], tpl);
    // Vlan and Desc are sparse partners (#815 review): each is filled in a
    // row where the other is empty, so lines of one partner read an unseen
    // row of the other. "Gi1/0/5  0211.2233.4405   50     auto copper"
    // (Vlan 50, no Desc) gave desc="50" on generate-core/41. Gate 1 fails
    // on position doubts; the rows are still read by their own columns.
    assert.equal(r.gate1.passed, false, tpl);
    assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), `${tpl}\n${failures(r)}`);
    assert.equal(r.unmatched, 0, tpl);
    const recs = records(r);
    assert.equal(recs.length, 4, JSON.stringify(recs));
    assert.equal(recs[0].desc, 'uplink to core');
    assert.equal(recs[0].speed, 'a-1000');
    assert.equal(recs[1].desc, 'spare');
    assert.ok(!recs[1].vlan, JSON.stringify(recs[1]));
    assert.equal(recs[1].speed, 'auto');
    assert.ok(!recs[2].desc, JSON.stringify(recs[2]));
    assert.ok(!recs[2].type, JSON.stringify(recs[2]));
    assert.equal(recs[2].speed, 'a-100');
    assert.equal(String(recs[2].vlan), '30');
    assert.equal(recs[3].desc, 'lab bench');
    assert.equal(recs[3].type, 'fiber');
}));

// An optional cell tried first with a value takes the next column's, and
// a line with optional cells also reads rows of a narrower shape. Neither
// may shift values without gate 1 saying so (#513 review).

/** noSilentShift: gate 1 reports a double match, or every record holds its row's values. */
function noSilentShift(r, tpl, want, i = 0) {
    if (!r.gate1.passed) {
        assert.ok(r.gate1.failures.some(f => f.rule === 'double-match'), `${tpl}\n${failures(r)}`);
        return false;
    }
    const recs = records(r, i);
    const by = Object.fromEntries(recs.map(x => [x.port, x]));
    Object.entries(want).forEach(([port, fields]) => {
        const got = by[port] || {};
        Object.entries(fields).forEach(([k, v]) => assert.equal(String(got[k] ?? ''), v, `${port}.${k} in ${JSON.stringify(got)}\n${tpl}`));
    });
    return true;
}

// An empty Name before a column that a wider row's line leaves empty too
// ("name=notconnect, status=1"), a row with no Type read by the line with
// one ("duplex=8, type=a-1000"), and a name pushing its row right.
const SHIFT = [
    'Port      Name               Status       Vlan       Duplex  Speed Type',
    'Gi1/0/1                      notconnect   1            auto   auto 10/100/1000BaseTX',
    'Gi1/0/2   AccessPoint        connected    8          a-full a-1000',
    'Gi1/0/3   John\'s Office      notconnect                 auto   auto 10/100/1000BaseTX',
    'Gi1/0/7   Trunk Example      suspended    trunk      a-full a-1000 1000BaseSX SFP',
    'Gi1/0/8   A Very Long Description Here notconnect 1   auto   auto Not Present',
    '',
].join('\n');

test('an empty cell never shifts values while gate 1 passes (#513)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(SHIFT);
    const r = await check(bridge, [SHIFT], tpl);
    noSilentShift(r, tpl, {
        'Gi1/0/1': { name: '', status: 'notconnect', vlan: '1', type: '10/100/1000BaseTX' },
        'Gi1/0/2': { name: 'AccessPoint', status: 'connected', vlan: '8', duplex: 'a-full', speed: 'a-1000', type: '' },
        'Gi1/0/3': { name: 'John\'s Office', status: 'notconnect', vlan: '', duplex: 'auto' },
        'Gi1/0/7': { name: 'Trunk Example', vlan: 'trunk', type: '1000BaseSX SFP' },
    });
}));

// Rows with and without a Type, names with spaces.
const NO_TYPE = [
    'Port      Name               Status       Vlan       Duplex  Speed Type',
    'Gi1/0/2   AccessPoint        connected    8          a-full a-1000 10/100/1000BaseTX',
    'Gi1/0/3   John\'s Office      notconnect   1            auto   auto',
    'Gi1/0/7   Trunk Example      suspended    trunk      a-full a-1000 1000BaseSX SFP',
    '',
].join('\n');

test('a row with no last cell is read by its own line, not the wider one (#513)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(NO_TYPE);
    const r = await check(bridge, [NO_TYPE], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    assert.ok(noSilentShift(r, tpl, {
        'Gi1/0/2': { name: 'AccessPoint', status: 'connected', type: '10/100/1000BaseTX' },
        'Gi1/0/3': { name: 'John\'s Office', status: 'notconnect', vlan: '1', duplex: 'auto', speed: 'auto', type: '' },
        'Gi1/0/7': { name: 'Trunk Example', status: 'suspended', type: '1000BaseSX SFP' },
    }));
}));

test('a template built from one sample reads another without shifting (#513)', withEngine(async (t, bridge) => {
    const other = [
        'Port      Name               Status       Vlan       Duplex  Speed Type',
        'Gi2/0/1   Floor 3 West       connected    20         a-full a-1000 10/100/1000BaseTX',
        'Gi2/0/2   Lab Bench Two      notconnect   1            auto   auto',
        'Gi2/0/3   AP                 connected    8          a-full a-1000 1000BaseSX SFP',
        'Gi2/0/4   Printer Room       disabled     30           auto   auto',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(NO_TYPE);
    const r = await check(bridge, [other], tpl);
    assert.ok(noSilentShift(r, tpl, {
        'Gi2/0/1': { name: 'Floor 3 West', status: 'connected', vlan: '20', type: '10/100/1000BaseTX' },
        'Gi2/0/2': { name: 'Lab Bench Two', status: 'notconnect', vlan: '1', duplex: 'auto', type: '' },
        'Gi2/0/3': { name: 'AP', type: '1000BaseSX SFP' },
        'Gi2/0/4': { name: 'Printer Room', status: 'disabled', vlan: '30', type: '' },
    }), `gate 1 failed:\n${tpl}\n${failures(r)}`);
}));

// A status code column with no header word, left of the first header
// column (ntc-templates' arista_eos and cisco_ios show ip bgp, cut down,
// addresses swapped).
const BGP_ARISTA = [
    '       Network             Next Hop         Metric  LocPref Weight Path',
    ' * >   198.51.100.0/26     -                1       0       -       i',
    ' * >   198.51.100.64/26    -                1       0       -       i',
    ' * #   203.0.113.0/26      192.0.2.20       0       100     0       104 i',
    ' * #   203.0.113.64/26     192.0.2.20       0       100     0       104 i',
    '',
].join('\n');
const BGP_IOS = [
    '     Network          Next Hop            Metric LocPrf Weight Path',
    ' *>  198.51.100.0/26  0.0.0.0                  0         32768 i',
    ' *>  198.51.100.64/26 0.0.0.0                  0         32768 i',
    ' *>i 203.0.113.0/26   192.0.2.194              0    100  50000 65005 65026 i',
    ' * i                  192.0.2.195              0    100  40000 65005 65026 i',
    ' *>i 203.0.113.64/26  192.0.2.194              0    100  50000 65005 i',
    '',
].join('\n');

// The codes one space before the header's first column, some glued to
// the network (cisco_ios's first sample).
const BGP_IOS_GLUED = [
    '    Network          Next Hop            Metric LocPrf Weight Path',
    ' *> 198.51.100.0/26  0.0.0.0                  0         32768 i',
    ' *>i198.51.100.64/26 192.0.2.2                0    100      0 i',
    ' *bi203.0.113.0/26   192.0.2.3                0    100      0 10 10 i',
    ' *>                  192.0.2.4                              0 10 10 i',
    ' *> 203.0.113.64/26  0.0.0.0                  0         32768 i',
    '',
].join('\n');

test('a status column with no header word is a column of its own (#513)', withEngine(async (t, bridge) => {
    const nets = s => s.split('\n').map(l => (l.match(/\d+\.\d+\.\d+\.\d+\/\d+/) || [])[0]).filter(Boolean);
    const cases = [
        [BGP_ARISTA, ['* >', '* >', '* #', '* #'], nets(BGP_ARISTA)],
        [BGP_IOS, ['*>', '*>', '*>i', '* i', '*>i'], nets(BGP_IOS)],
        // A code glued to its network stays glued: there is no space to split at.
        [BGP_IOS_GLUED, ['*>', '', '', '*>', '*>'], ['198.51.100.0/26', '*>i198.51.100.64/26', '*bi203.0.113.0/26', '203.0.113.64/26']],
    ];
    for (const [sample, codes, want] of cases) {
        const tpl = gc.heuristicTemplate(sample);
        const r = await check(bridge, [sample], tpl);
        if (sample === BGP_IOS) {
            // Network and LocPrf are sparse partners (#815 review): an
            // unseen sample opening with " *>i 203.0.113.0/26
            // 192.0.2.194  0  100  50000 65005 i" gave col1="*>i
            // 203.0.113.0/26" and no network on generate-core/41. Gate 1
            // fails on position doubts; the rows are still read as below.
            assert.equal(r.gate1.passed, false, tpl);
            assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), `${tpl}\n${failures(r)}`);
        } else assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
        const recs = records(r);
        assert.equal(recs.length, codes.length, JSON.stringify(recs, null, 1));
        assert.deepEqual(recs.map(x => x.network || '').filter(Boolean), want, tpl);
        // The codes are a column of their own, in no other field.
        const code = Object.keys(recs[0]).find(k => recs.every((x, i) => String(x[k] ?? '') === codes[i]));
        assert.ok(code, `no field holds the status codes:\n${tpl}\n${JSON.stringify(recs, null, 1)}`);
    }
}));

// The same table in two samples, the second with different column widths.
test('a header table in two samples with different widths is one group (#513, #520)', withEngine(async (t, bridge) => {
    const other = [
        'Port          Name               Status    Vlan      Duplex  Speed   Type',
        'Eth1/1        uplink core a      connected 111       full    1000    SFP-1000BAS',
        'Eth1/2                           connected trunk     full    10G     10Gbase-SR',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate([IF_STATUS, other]);
    assert.deepEqual(groupNames(tpl), ['ports'], tpl);
    assert.doesNotMatch(tpl, /\{\{ col\d|rows/, tpl);
    const r = await check(bridge, [IF_STATUS, other], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    assert.equal(r.unmatched, 0, tpl);
    assert.equal(records(r, 1).length, 2);
    assert.equal(records(r, 1)[0].name, 'uplink core a');
}));

// ---------------------------------------------------- #519 key=value rows

// ntc-templates' mikrotik_routeros interface print terse (cut down).
const TERSE = [
    ' 0 D   name=ether1 default-name=ether1 type=ether mtu=1500 mac-address=02:34:56:78:90:AA last-link-up-time=aug/16/1970 13:05:43 link-downs=0',
    ' 1 DR  name=ether2_UniFi2 default-name=ether2 type=ether mtu=1500 mac-address=02:34:56:78:90:AB last-link-down-time=aug/17/1970 13:33:01 last-link-up-time=aug/17/1970 13:23:11 link-downs=3',
    ' 2     name=ether3 UniFi1 default-name=ether3 type=ether mtu=1500 mac-address=02:34:56:78:90:AC link-downs=0',
    ' 3  R  name=bridge-VLAN1 type=bridge mtu=auto mac-address=02:34:56:78:90:AD last-link-up-time=aug/16/1970 13:05:35 link-downs=0',
    ' 4  X  name=bridge-VLAN2 type=bridge mac-address=02:34:56:78:90:AE link-downs=0',
    '',
].join('\n');

test('key=value rows are one group with key-named fields (#519)', () => {
    const tpl = gc.heuristicTemplate(TERSE);
    assert.equal(groupNames(tpl).length, 1, tpl);
    assert.doesNotMatch(tpl, /\{\{ col\d|rows_\d|info|value_\d/, tpl);
    const names = new Set(dataLines(tpl).flatMap(vars));
    for (const n of ['index', 'flags', 'name', 'default_name', 'type', 'mtu', 'mac_address', 'last_link_up_time', 'last_link_down_time', 'link_downs']) {
        assert.ok(names.has(n), `${n} missing:\n${tpl}`);
    }
    // The key is literal text glued to its value's capture.
    assert.match(tpl, / name=\{\{ name /, tpl);
    assert.match(tpl, / mac-address=\{\{ mac_address \| MAC /, tpl);
});

test('key=value rows parse into one record per row, values with spaces whole (#519)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(TERSE);
    const r = await check(bridge, [TERSE], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    assert.equal(r.unmatched, 0, tpl);
    const recs = records(r);
    assert.equal(recs.length, 5, JSON.stringify(recs, null, 1));
    assert.equal(recs[0].name, 'ether1');
    assert.equal(recs[0].flags, 'D');
    assert.equal(recs[0].last_link_up_time, 'aug/16/1970 13:05:43');
    assert.equal(recs[1].flags, 'DR');
    assert.equal(recs[1].last_link_down_time, 'aug/17/1970 13:33:01');
    assert.equal(recs[2].name, 'ether3 UniFi1');
    assert.ok(!recs[2].flags, JSON.stringify(recs[2]));
    assert.equal(recs[2].default_name, 'ether3');
    assert.equal(recs[3].mtu, 'auto');
    assert.equal(recs[4].mac_address, '02:34:56:78:90:AE');
    assert.equal(String(recs[4].index), '4');
}));

test('a key a row repeats keeps every value, as <name>_2 (#519)', withEngine(async (t, bridge) => {
    const rows = [
        ' 0  R name=wg1 comment=office allowed-address=192.0.2.0/24 tag=a',
        ' 1    name=wg2 comment=lab allowed-address=192.0.2.8/29 tag=b tag=c',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(rows);
    assert.match(tpl, / tag=\{\{ tag_2 /, tpl);
    const r = await check(bridge, [rows], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.equal(recs[1].tag, 'b', JSON.stringify(recs));
    assert.equal(recs[1].tag_2, 'c', JSON.stringify(recs));
}));

// ---------------------------------------------- #519 header-less tables

test('header-less rows are named by value type and the words around them, not colN (#519)', withEngine(async (t, bridge) => {
    // watchguard show arp (addresses swapped).
    const arp = [
        '? (192.0.2.6) at 02:01:02:03:04:c8 [ether]  on vlan1',
        '? (192.0.2.10) at 02:01:02:03:04:90 [ether]  on vlan2',
        '? (198.51.100.1) at 02:01:02:03:04:6a [ether]  on vlan3',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(arp);
    assert.doesNotMatch(tpl, /\{\{ col\d/, tpl);
    const line = dataLines(tpl)[0];
    assert.deepEqual(literals(line).filter(w => /^[a-z]+$/.test(w)), ['at', 'on'], tpl);
    const names = vars(line);
    assert.ok(names.includes('ip') && names.includes('mac') && names.includes('interface'), tpl);
    const r = await check(bridge, [arp], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.equal(recs.length, 3);
    assert.equal(recs[2].mac, '02:01:02:03:04:6a');
    assert.equal(recs[2].interface, 'vlan3');

    // One word per column, single-spaced: a short value's next word
    // ("up") starts under another row's longer value.
    const brief = 'Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.2 down\n';
    const t3 = gc.heuristicTemplate(brief);
    const r3 = await check(bridge, [brief], t3);
    assert.ok(r3.gate1.passed, `${t3}\n${failures(r3)}`);
    assert.deepEqual(records(r3).map(x => x.ip), ['192.0.2.1', '198.51.100.2'], t3);

    // Typed columns with no words around them.
    const rows = [
        '192.0.2.1    0211.2233.4401  Gi1/0/1   10',
        '192.0.2.2    0211.2233.4402  Gi1/0/2   20',
        '198.51.100.7 0211.2233.4403  Te1/1/1   30',
        '',
    ].join('\n');
    const t2 = gc.heuristicTemplate(rows);
    const v2 = vars(dataLines(t2)[0]);
    assert.deepEqual(v2.slice(0, 3), ['ip', 'mac', 'interface'], t2);
}));

test('a key=value row\'s flags never take the keys after them (#519)', withEngine(async (t, bridge) => {
    // A row with a comment= key, and a line of rows without one: flags
    // that may hold "=" let that line read the comment as flags.
    const rows = [
        ' 0  RS comment=uplink to core name=ether1 type=ether mtu=1500 link-downs=0',
        ' 1   S name=ether2 type=ether mtu=1500 link-downs=0',
        ' 2  R  comment=lab name=ether3 type=ether mtu=1500 link-downs=1',
        ' 3     name=ether4 type=ether mtu=1500 link-downs=0',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(rows);
    const r = await check(bridge, [rows], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    const recs = records(r);
    assert.equal(recs.length, 4, JSON.stringify(recs));
    assert.equal(recs[0].flags, 'RS', `${tpl}\n${JSON.stringify(recs[0])}`);
    assert.equal(recs[0].comment, 'uplink to core', JSON.stringify(recs[0]));
    assert.ok(recs.every(x => !String(x.flags || '').includes('=')), JSON.stringify(recs));

    // Words before the first key that hold "=" themselves keep it.
    const odd = 'mtd[readflash]:device=area-a tclen=1 tcoffset=659455\nmtd[readflash]:device=area-b tclen=372 tcoffset=0\n';
    const t2 = gc.heuristicTemplate(odd);
    const r2 = await check(bridge, [odd], t2);
    assert.ok(r2.gate1.passed, `${t2}\n${failures(r2)}`);
    assert.equal(r2.unmatched, 0, t2);
}));

test('a header-less column\'s brackets and commas glued to every value are literal text (#519)', withEngine(async (t, bridge) => {
    const arp = [
        '? (192.0.2.6) at 02:01:02:03:04:c8 [ether]  on vlan1',
        '? (192.0.2.10) at 02:01:02:03:04:90 [ether]  on vlan2',
        '? (198.51.100.1) at 02:01:02:03:04:6a [ether]  on vlan3',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(arp);
    assert.match(tpl, /\? \(\{\{ ip \| IP \}\}\) at/, tpl);
    const r = await check(bridge, [arp], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    assert.deepEqual(records(r).map(x => x.ip), ['192.0.2.6', '192.0.2.10', '198.51.100.1'], tpl);

    // Comma-separated values (cisco_nxos show ip route's next hops).
    const via = [
        '192.0.2.0/24, ubest/mbest: 2/0',
        '    *via 192.0.2.1, Eth1/1, [110/3], 5d18h, ospf-10, intra',
        '    *via 192.0.2.5, Eth1/2, [110/3], 5d18h, ospf-10, intra',
        '198.51.100.0/24, ubest/mbest: 1/0',
        '    *via 192.0.2.9, Eth1/3, [110/4], 5d18h, ospf-10, intra',
        '',
    ].join('\n');
    const t2 = gc.heuristicTemplate(via);
    const r2 = await check(bridge, [via], t2);
    assert.ok(r2.gate1.passed, `${t2}\n${failures(r2)}`);
    const out = JSON.stringify(r2.samples[0].output);
    assert.doesNotMatch(out, /,"[,}]/, `${t2}\n${out}`);
    assert.match(out, /"ip":"192\.0\.2\.1"/, `${t2}\n${out}`);
    assert.match(out, /"interface":"Eth1\/1"/, `${t2}\n${out}`);
    // "ospf-10" is no interface name: a word, a hyphen and a number.
    assert.doesNotMatch(out, /"interface(_\d)?":"ospf-10"/, `${t2}\n${out}`);
}));

test('header-less IPv6 addresses, prefixes and durations are named by kind, never from a value (#519)', () => {
    const rows = [
        '2001:db8::1  2001:db8:1::/64  5d18h     Gi0/1   ospf-10',
        '2001:db8::2  2001:db8:2::/64  00:05:45  Gi0/2   ospf-20',
        'fe80::1      2001:db8:3::/48  3w4d      Gi0/3   ospf-10',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(rows);
    const v = vars(dataLines(tpl)[0]);
    assert.deepEqual(v.slice(0, 4), ['ip', 'prefix', 'age', 'interface'], tpl);
    // "ospf-10" is a process, no interface name; nor is the field named "ospf".
    assert.ok(!/interface_2|ospf/.test(v[4]), tpl);
});

test('a title between separator lines is no header for the rows under it (#519)', withEngine(async (t, bridge) => {
    // watchguard show arp: "-- ARP Table" names no column.
    const arp = [
        '--',
        '-- ARP Table',
        '--',
        '? (192.0.2.6) at 02:01:02:03:04:c8 [ether]  on vlan1',
        '? (192.0.2.10) at 02:01:02:03:04:90 [ether]  on vlan2',
        '? (198.51.100.1) at 02:01:02:03:04:6a [ether]  on vlan3',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(arp);
    const names = new Set(dataLines(tpl).flatMap(vars));
    assert.ok(names.has('ip') && names.has('mac') && names.has('interface'), tpl);
    assert.ok(!names.has('arp') && !names.has('table'), tpl);
    const r = await check(bridge, [arp], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    assert.equal(records(r)[2].interface, 'vlan3', tpl);
}));

// ---------------------------------------------------------------- timing

function timed(samples, ms) {
    return new Promise((resolve, reject) => {
        const w = new Worker(`
            const { parentPort, workerData } = require('node:worker_threads');
            const gc = require(workerData.core);
            const t0 = Date.now();
            const tpl = gc.heuristicTemplate(workerData.samples);
            parentPort.postMessage({ tpl, ms: Date.now() - t0 });`,
        { eval: true, workerData: { core: path.join(__dirname, '..', 'js', 'generate-core.js'), samples } });
        const timer = setTimeout(() => {
            w.terminate();
            resolve({ timeout: true });
        }, ms);
        w.once('message', m => {
            clearTimeout(timer);
            w.terminate();
            resolve(m);
        });
        w.once('error', err => {
            clearTimeout(timer);
            reject(err);
        });
    });
}

/** wideTable is a header of cols columns over n rows, about half their cells empty, some with spaces. */
function wideTable(cols, n, seed) {
    let s = seed;
    const rand = () => ((s = (s * 1103515245 + 12345) % 2147483648) / 2147483648);
    const w = 12;
    const head = Array.from({ length: cols }, (_, k) => `Col${String.fromCharCode(65 + (k % 26))}${k >= 26 ? 'x' : ''}`.padEnd(w)).join('').trimEnd();
    const rows = Array.from({ length: n }, (_, i) => Array.from({ length: cols }, (_, k) => {
        if (k === 0) return `Gi1/0/${i}`.padEnd(w);
        if (rand() < 0.5) return ''.padEnd(w);
        return (rand() < 0.2 ? 'a b' : String(Math.floor(rand() * 1000))).padEnd(w);
    }).join('').trimEnd());
    return [head, ...rows].join('\n') + '\n';
}

// How long the 2,000 rows may take (#583 treatment, #576 review): about
// 1 s on a laptop, several times that on a slow, shared CI runner. 30 s
// still catches a hang; the ratio to 500 rows below catches a blow-up.
// GOTTP_HEURISTIC_LARGE_MS sets a tighter bound for local runs, e.g.
//   GOTTP_HEURISTIC_LARGE_MS=5000 node --test editor/test/generate-tables.test.js
const WIDE_MS = Number(process.env.GOTTP_HEURISTIC_LARGE_MS) > 0 ? Number(process.env.GOTTP_HEURISTIC_LARGE_MS) : 30000;

test('a wide table with many empty cells builds in bounded time (#513)', async () => {
    const limit = Math.max(60000, 2 * WIDE_MS);
    const small = await timed(wideTable(40, 500, 513), limit);
    const large = await timed(wideTable(40, 2000, 513), limit);
    assert.ok(!small.timeout && !large.timeout, `heuristicTemplate did not return within ${limit / 1000} s`);
    assert.ok(large.ms < WIDE_MS, `2,000 rows took ${large.ms} ms`);
    assert.ok(large.ms < Math.max(6 * small.ms, 400), `2,000 rows took ${large.ms} ms, 500 rows ${small.ms} ms`);
    assert.match(large.tpl, /<group /);
});
