// Tests for one list group per table (#520) and the remaining fixed-width
// table cases (#513): a run of rows is one group whatever its rows' shapes
// or right-aligned first column, with one record per row and no line two
// groups match. Run from the repo root:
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

/** check runs the heuristic's template through gate 1 and the parse. */
async function check(bridge, samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { tpl, r, fail: JSON.stringify(r.gate1.failures) + '\n' + tpl };
}

/** dataGroups is the names of a template's data groups. */
const dataGroups = tpl => [...tpl.matchAll(/<group name="([^"]+)">/g)].map(m => m[1]);

// ---------------------------------------------- #520 one group per run

test('a right-aligned first column is one table, not one group per indent (#520)', withEngine(async (t, bridge) => {
    const samples = [
        { name: 'top-1', text: '    1 root      20  0  6512 S  0.0 systemd\n   12 root      20  0     0 S  0.0 kthreadd\n  145 daemon    20  0  2048 R  1.5 cron\n 1023 www-data  20  0  8192 S  0.3 nginx\n    7 root      20  0     0 S  0.0 rcu_sched\n' },
        { name: 'top-2', text: '  301 root      20  0  4096 S  0.1 sshd\n    9 root      20  0     0 S  0.0 watchdog\n' },
    ];
    const { tpl, r, fail } = await check(bridge, samples);
    assert.deepEqual(dataGroups(tpl), ['rows*'], tpl);
    assert.ok(r.gate1.passed, fail);
    const rows = r.samples.map(s => s.output[0].rows);
    assert.deepEqual(rows.map(x => x.length), [5, 2], fail);
    assert.deepEqual(rows[0].map(x => String(x.col1)), ['1', '12', '145', '1023', '7']);
    assert.deepEqual(rows[1].map(x => x.col8), ['sshd', 'watchdog']);
}));

test('one run of rows whose cell counts differ is one list group, one record per row (#520)', withEngine(async (t, bridge) => {
    const samples = [{ name: 'links', text: 'eth0   up    1500  198.51.100.1\neth1   up    1500  198.51.100.2\neth2   down  1500\neth3   down  9000\neth4   up    1500  198.51.100.4\n' }];
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(dataGroups(tpl).length, 1, tpl);
    assert.ok(r.gate1.passed, fail);
    const out = r.samples[0].output[0];
    const rows = out[Object.keys(out)[0]];
    assert.equal(rows.length, 5, fail);
    assert.deepEqual(rows.map(x => x.ip || ''), ['198.51.100.1', '198.51.100.2', '', '', '198.51.100.4'], fail);
    assert.deepEqual(rows.map(x => String(x.col3)), ['1500', '1500', '1500', '9000', '1500'], fail);
}));

test('rows of one run in two samples stay one group when the shapes come in another order (#520)', withEngine(async (t, bridge) => {
    const samples = [
        { name: 'a', text: 'vlan10   active   Gi1/0/1 Gi1/0/2\nvlan20   active   Gi1/0/3 Gi1/0/4\nvlan30   suspend\nvlan40   suspend\n' },
        { name: 'b', text: 'vlan50   suspend\nvlan60   suspend\nvlan70   active   Gi2/0/1 Gi2/0/2\nvlan80   active   Gi2/0/5 Gi2/0/6\n' },
    ];
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(dataGroups(tpl).length, 1, tpl);
    assert.ok(r.gate1.passed, fail);
    assert.deepEqual(r.samples.map(s => Object.values(s.output[0])[0].length), [4, 4], fail);
}));

// ------------------------------------------------- #513 remaining cases

test('a word that crosses into the next rule column by as much as it sits in its own goes to the next (#513)', withEngine(async (t, bridge) => {
    const text = [
        ' Name             Address          VRF        Label',
        '---------------  ---------------  ---------  ----------',
        'edge-a           192.0.2.10       default    0x11664',
        'edge-b           192.0.2.11       blue-a 0x1853b',
        'edge-c           192.0.2.12       default    0x1cf76',
        'edge-d           192.0.2.13       red-bb 0xa98d',
        '',
    ].join('\n');
    const { tpl, r, fail } = await check(bridge, [{ name: 'bind', text }]);
    assert.equal(dataGroups(tpl).length, 1, tpl);
    assert.ok(r.gate1.passed, fail);
    const rows = Object.values(r.samples[0].output[0])[0];
    assert.deepEqual(rows.map(x => x.vrf), ['default', 'blue-a', 'default', 'red-bb'], fail);
    assert.deepEqual(rows.map(x => x.label), ['0x11664', '0x1853b', '0x1cf76', '0xa98d'], fail);
}));

test('a header seen over its rows in one sample is a header in another, over other lines first (#513)', withEngine(async (t, bridge) => {
    const samples = [
        { name: 'one', text: 'Port      Name               Status       Vlan\nGi1/0/1   uplink             connected    1\nGi1/0/2   Spare Port         notconnect   20\nGi1/0/3                      notconnect   30\n' },
        { name: 'two', text: '\nPort          Name               Status       Vlan\n--------------------------------------------------\nfc2/1 is up    Port mode is NP\nfc2/2 is up    Port mode is NP\nGi2/0/1       core link          connected    10\nGi2/0/2       backup             notconnect   20\n' },
    ];
    const { tpl, r, fail } = await check(bridge, samples);
    // The header is no data line in either sample.
    assert.doesNotMatch(tpl, /^Port \{\{/m, tpl);
    // One group for the header's rows in both samples; the lines between
    // the header and its rows are a group of their own.
    assert.deepEqual(dataGroups(tpl), ['ports*', 'rows*'], tpl);
    assert.ok(r.gate1.passed, fail);
    assert.deepEqual(r.samples[1].output[0].ports.map(x => x.name), ['core link', 'backup'], fail);
    assert.equal(r.samples[1].output[0].rows.length, 2, fail);
}));

test('a tab inside a row lines its next word up at the next 8-column stop (#513)', withEngine(async (t, bridge) => {
    const text = [
        '--------------------------------------------------',
        'Port          Name               Status    Vlan',
        '--------------------------------------------------',
        'mgmt0         --                 connected routed',
        'Eth1/1        core one           connected trunk',
        'Eth1/2        edge-uplink-2\t connected 10',
        'Eth1/3        --                 disabled  1',
        '',
    ].join('\n');
    const { tpl, r, fail } = await check(bridge, [{ name: 'tabs', text }]);
    assert.equal(dataGroups(tpl).length, 1, tpl);
    assert.ok(r.gate1.passed, fail);
    const rows = Object.values(r.samples[0].output[0])[0];
    assert.deepEqual(rows.map(x => x.name), ['--', 'core one', 'edge-uplink-2', '--'], fail);
    assert.deepEqual(rows.map(x => x.status), ['connected', 'connected', 'connected', 'disabled'], fail);
    assert.deepEqual(rows.map(x => String(x.vlan)), ['routed', 'trunk', '10', '1'], fail);
}));

test('a row of its own shape inside a run joins it, and a trailing phrase of any length is one cell (#520)', withEngine(async (t, bridge) => {
    const text = [
        '   1      0     22  0.00%   0 Chunk Manager',
        '   2     81  27515  0.00%   0 Load Meter',
        '   3      0      1  0.00%   0 Timers',
        '  14   4176  92069  0.12%   0 ARP Input',
        '  15      0      5  0.00%   0 IP Input Queue',
        '',
    ].join('\n');
    const { tpl, r, fail } = await check(bridge, [{ name: 'cpu', text }]);
    assert.deepEqual(dataGroups(tpl), ['rows*'], tpl);
    assert.ok(r.gate1.passed, fail);
    const rows = r.samples[0].output[0].rows;
    assert.equal(rows.length, 5, fail);
    const last = Object.keys(rows[0]).sort((a, b) => Number(a.slice(3)) - Number(b.slice(3))).pop();
    assert.deepEqual(rows.map(x => x[last]), ['Chunk Manager', 'Load Meter', 'Timers', 'ARP Input', 'IP Input Queue'], fail);
    assert.deepEqual(rows.map(x => String(x.col5)), ['0', '0', '0', '0', '0'], fail);
}));

test('a column keeps one name on every line of a run whose rows have a cell fewer (#520)', withEngine(async (t, bridge) => {
    const text = 'eth0   up    1500  198.51.100.1  full\neth1   up    1500  198.51.100.2  full\neth2   down  1500                half\neth3   down  9000                half\n';
    const { tpl, r, fail } = await check(bridge, [{ name: 'duplex', text }]);
    assert.equal(dataGroups(tpl).length, 1, tpl);
    assert.ok(r.gate1.passed, fail);
    const rows = Object.values(r.samples[0].output[0])[0];
    assert.equal(rows.length, 4, fail);
    // One field holds every row's last cell.
    const key = Object.keys(rows[0]).find(k => rows[0][k] === 'full');
    assert.ok(key, fail);
    assert.deepEqual(rows.map(x => x[key]), ['full', 'full', 'half', 'half'], fail);
}));

test('rows indented under a header\'s first cell are rows of its table, one record each (#513)', withEngine(async (t, bridge) => {
    const text = [
        'Hardware inventory:',
        'Item             Version  Part number  Serial number     Description',
        'Chassis                                AB0000000001      Edge Chassis',
        'FPC 0            REV 07   650-000001   AB0000000002      Line Card',
        '  CPU                     BUILTIN      BUILTIN           FPC CPU',
        '  PIC 0                   BUILTIN      BUILTIN           8x10G',
        '    Xcvr 0       REV 01   740-000001   AB0000000003      SFP+-10G-SR',
        '    Xcvr 1       REV 01   740-000001   AB0000000004      SFP+-10G-SR',
        'Power Supply 0   REV 04   740-000002   AB0000000005      PSU 650W AC',
        '',
    ].join('\n');
    const { tpl, r, fail } = await check(bridge, [{ name: 'inventory', text }]);
    assert.equal(dataGroups(tpl).length, 1, tpl);
    assert.ok(r.gate1.passed, fail);
    const rows = Object.values(r.samples[0].output[0])[0];
    assert.deepEqual(rows.map(x => x.item), ['Chassis', 'FPC 0', 'CPU', 'PIC 0', 'Xcvr 0', 'Xcvr 1', 'Power Supply 0'], fail);
    assert.deepEqual(rows.map(x => x.serial_number), ['AB0000000001', 'AB0000000002', 'BUILTIN', 'BUILTIN', 'AB0000000003', 'AB0000000004', 'AB0000000005'], fail);
}));

test('a table cell whose values hold no digit is narrowed to words with no digit when that drops another group\'s line (#520)', () => {
    const { resolveDoubles, lineInfo } = gc._internal;
    const own = lineInfo('Gi1/0/1  link not connected', 's', 0);
    const other = lineInfo('Gi1/0/2  port 5 down', 's', 1);
    own.kind = other.kind = 'data';
    const reason = { name: 'reason', type: 'cell' };
    const a = { name: 'a', list: true, children: [], lines: [{ indent: '', parts: [{ name: 'port', type: 'word' }, reason], src: [own] }] };
    const b = { name: 'b', list: true, children: [], lines: [{ indent: '', parts: [{ name: 'p', type: 'word' }, { lit: 'port' }, { name: 'n', type: 'int' }, { lit: 'down' }], src: [other] }] };
    resolveDoubles([a, b], [[own, other]]);
    assert.equal(reason.noDigit, true);
});

// ------------------------------------- review round 1: typed alignment

/** fieldsOf maps each field name to its values over a list of records. */
function fieldsOf(rows) {
    const m = new Map();
    rows.forEach(x => Object.entries(x).forEach(([k, v]) => m.set(k, (m.get(k) || []).concat([String(v)]))));
    return m;
}

/** listRows is every record of every list group of a sample's output. */
const listRows = out => out.flatMap(o => Object.values(o).flatMap(v => (Array.isArray(v) ? v : [v])));

test('a shape\'s column lines up only with a column of its type: a number never shares a name with a word (#520)', withEngine(async (t, bridge) => {
    const text = 'p1  10  alpha  500\np2  20  gamma  700\np3  beta  600\np4  delta  800\np5  30  omega  900\n';
    const { r, fail } = await check(bridge, [{ name: 'typed', text }]);
    assert.ok(r.gate1.passed, fail);
    const rows = listRows(r.samples[0].output);
    assert.equal(rows.length, 5, fail);
    fieldsOf(rows).forEach((vals, k) => {
        const nums = vals.filter(v => /^\d+$/.test(v));
        assert.ok(nums.length === 0 || nums.length === vals.length, `${k} holds numbers and words: ${vals}\n${fail}`);
    });
    // The words stay one column, the last numbers another.
    const word = [...fieldsOf(rows)].find(([, v]) => v.includes('alpha'));
    assert.deepEqual(word[1], ['alpha', 'gamma', 'beta', 'delta', 'omega'], fail);
}));

test('a shape with no typed match among the others is a group of its own (#520)', withEngine(async (t, bridge) => {
    const text = [
        'ge1/1  copper  --    --    --   down  (nc)          --   access  (12)',
        'ge1/2  copper  --    --    --   down  (nc)          --   access  (12)',
        'ge1/3  copper  --    --    --   down  (adm)         --   access  (40)',
        'ge1/4  copper  full  1000  on   up    12,03:00:01   off  trunk',
        'ge1/5  copper  full  100   on   up    40,11:20:31   on   trunk',
        '',
    ].join('\n');
    const { tpl, r, fail } = await check(bridge, [{ name: 'own', text }]);
    assert.equal(dataGroups(tpl).length, 2, tpl);
    assert.ok(r.gate1.passed, fail);
    assert.equal(listRows(r.samples[0].output).length, 5, fail);
    // No name of a group holds a speed in one row and a "--" in another,
    // or an uptime in one row and "(nc)" in another.
    r.samples[0].output.flatMap(o => Object.values(o)).forEach(rows => fieldsOf([].concat(rows)).forEach((vals, k) => {
        assert.ok(!(vals.includes('1000') && vals.includes('--')), `${k}: ${vals}\n${fail}`);
        assert.ok(!(vals.includes('12,03:00:01') && vals.includes('(nc)')), `${k}: ${vals}\n${fail}`);
    }));
}));

test('a column has one name on every line of the group, picked over every shape\'s values (#520)', withEngine(async (t, bridge) => {
    const text = [
        '203.0.113.0/28    192.0.2.1   198.51.100.9   3222 65401i',
        '203.0.113.16/28   192.0.2.1   198.51.100.9   3222 65401?',
        '203.0.113.32/28   192.0.2.1   198.51.100.9   3222?',
        '203.0.113.48/28   192.0.2.1   Local          3222?',
        '203.0.113.64/28   192.0.2.1   198.51.100.9   3222?',
        '',
    ].join('\n');
    const { tpl, r, fail } = await check(bridge, [{ name: 'adv', text }]);
    assert.equal(dataGroups(tpl).length, 1, tpl);
    assert.ok(r.gate1.passed, fail);
    const rows = listRows(r.samples[0].output);
    assert.equal(rows.length, 5, fail);
    const from = Object.keys(rows[0]).find(k => rows[0][k] === '198.51.100.9');
    assert.deepEqual(rows.map(x => x[from]), ['198.51.100.9', '198.51.100.9', '198.51.100.9', 'Local', '198.51.100.9'], fail);
}));

test('a trailing word of a wider shape takes a name of its own, not the number column it ends under (#520)', withEngine(async (t, bridge) => {
    const text = [
        '192.0.2.8 4 64508 0 0 0 0 0 03:20:10 Idle',
        '192.0.2.9 4 64509 0 0 0 0 0 01:51:38 Idle',
        '192.0.2.1     4  64500  1200  1300  50  0  0  3w0d        558720',
        '192.0.2.2     4  64501  1210  1310  50  0  0  1y10w           12',
        '192.0.2.3     4  64502   220   230  50  0  0  03:20:10      Idle',
        '192.0.2.4     4  64503  1220  1320  50  0  0  1y10w     Idle (Admin)',
        '192.0.2.5     4  64504  1230  1330  50  0  0  22w0d           0',
        '',
    ].join('\n');
    const { r, fail } = await check(bridge, [{ name: 'peers', text }]);
    assert.ok(r.gate1.passed, fail);
    const rows = listRows(r.samples[0].output);
    assert.equal(rows.length, 7, fail);
    const f = fieldsOf(rows);
    const neighbor = [...f].find(([, v]) => v.includes('192.0.2.1'));
    assert.equal(neighbor[1].length, 7, `one name for the first column\n${fail}`);
    f.forEach((vals, k) => assert.ok(!(vals.includes('(Admin)') && vals.includes('558720')), `${k}: ${vals}\n${fail}`));
}));

test('a counter line of two values and their labels stays a line of named fields, not a row of the counter table beside it (#520)', withEngine(async (t, bridge) => {
    const text = [
        'Interface 1/1/1 is up',
        ' Admin state is up',
        ' Rx',
        '      1204411 total packets            221930477 total bytes',
        '            0   unicast packets',
        '       900120   multicast packets',
        '       304291   broadcast packets',
        '            0 errors                           0 dropped',
        '            0 CRC/FCS',
        ' Tx',
        '            0 total packets                    0 total bytes',
        '            0   unicast packets',
        '            0   multicast packets',
        '            0   broadcast packets',
        '            0 errors                          14 dropped',
        '            0 collision',
        '',
        'Interface 1/1/2 is down',
        ' Admin state is up',
        ' Rx',
        '            0 total packets                    0 total bytes',
        '            0   unicast packets',
        '            0   multicast packets',
        '            0   broadcast packets',
        '            0 errors                           3 dropped',
        '            0 CRC/FCS',
        ' Tx',
        '            0 total packets                    0 total bytes',
        '            0   unicast packets',
        '            0   multicast packets',
        '            0   broadcast packets',
        '            0 errors                          14 dropped',
        '            0 collision',
        '',
    ].join('\n');
    const { tpl, fail } = await check(bridge, [{ name: 'counters', text }]);
    // Each "N errors   N dropped" line keeps its labels as literal text
    // (errors, errors_dropped), in every block it is read in.
    const lines = tpl.split('\n').filter(l => /\}\} errors \{\{/.test(l));
    assert.ok(lines.length >= 2, fail);
    assert.ok(lines.every(l => /\{\{ errors \|/.test(l) && /\{\{ errors_dropped \|/.test(l)), fail);
    assert.doesNotMatch(tpl, /\{\{ col1 \| DIGIT \| to_int \}\} \{\{ col2 \}\} \{\{ col3 \| DIGIT \| to_int \}\} \{\{ col4 \}\}/, fail);
}));

// Known risk, left for a follow-up (#520 review round 1, item 4): one
// group's lines of two shapes can both match a row of an unseen sample.
// TTP reads a sample's first row by the group's last line that matches it
// and later rows by the first, so which line reads such a row depends on
// the row the sample opens with. tableGroup orders lines for the samples
// it was given (orderLines) and sets apart lines no order can fix; it
// can't see a sample that opens with another shape. This test pins the
// engine rule the risk comes from, with a group of the form tableGroup
// writes (a cell line and a wider line).
test('known risk: a row two lines of a group match is read by the line the sample\'s first row decides (#520 follow-up)', withEngine(async (t, bridge) => {
    const tpl = [
        '<group name="rows*">',
        '{{ name | _start_ }} {{ state }} {{ reason | re("\\\\S+(?: \\\\S+)*") }}',
        '{{ name | _start_ }} {{ state }} {{ reason }} {{ code }}',
        '</group>',
    ].join('\n');
    const read = async text => {
        const r = await gc.checkCandidate(bridge, { samples: [{ name: 's', text }] }, tpl, { generator: 'heuristic' });
        return r.samples[0].output[0].rows.find(x => x.name === 'x1');
    };
    // The same row, "x1  up  link 7", first in one sample and second in
    // another: two readings. (When this is fixed, both are one.)
    const first = await read('x1  up  link 7\nx2  up  qq\n');
    const later = await read('x0  up  qq\nx1  up  link 7\n');
    assert.deepEqual(first, { name: 'x1', state: 'up', reason: 'link', code: '7' });
    assert.deepEqual(later, { name: 'x1', state: 'up', reason: 'link 7' });
}));

test('a statement line of a run\'s shape joins a run of two or more rows in its list, not only the run beside it (#520)', withEngine(async (t, bridge) => {
    const text = [
        'Interface    State  VLAN members        Tag   Tagging  Blocking ',
        '',
        'ae7.0        up      mainset                   untagged unblocked',
        'xe-1/0/2.0   up      blue310            310    untagged blocked by RNG (ringgrpa)',
        'xe-1/0/3.0   up      mainset                            blocked by LPD      ',
        'xe-1/0/4.0   down    mainset                            FDB limit exceeded',
        'xe-1/0/5.0   down    mainset                            FDB move limit exceeded',
        'xe-1/0/6.0   down    mainset                            Flood guard in force',
        'xe-1/0/7.0   down    mainset                            unblocked',
        'xe-1/0/13.0  up      mainset                   untagged unblocked',
        'xe-1/0/14.0  up      blue110             110   tagged   unblocked',
        '                     blue220             220   tagged   unblocked',
        'xe-1/0/15.0  up      blue110             110   tagged   blocked by LPD',
        '                     blue220             220   tagged   blocked by LPD',
        'xe-1/0/16.0  down    mainset                   untagged unblocked',
        'xe-1/0/17.0  down    blue110             110   tagged   Disabled by edge-control',
        '                     blue220             220   tagged   Disabled by edge-control',
        '',
    ].join('\n');
    const { r, fail } = await check(bridge, [{ name: 'members', text }]);
    assert.ok(r.gate1.passed, fail);
}));

/** setOf builds one alignSets set from rows of single-space words, each its own column. */
function setOf(lines) {
    const { lineInfo } = gc._internal;
    const rows = lines.map((raw, i) => {
        const line = lineInfo(raw, 's', i);
        const cells = {};
        line.tokens.forEach((t, k) => (cells[`col${k + 1}`] = [t.text]));
        return { line, cells };
    });
    return [{ names: Object.keys(rows[0].cells), rows }];
}

test('alignSets: an interface name never lines up with an uptime, nor a pair of columns more than four characters apart (#520)', () => {
    const { alignSets } = gc._internal;
    // "7w0d," stands where "Serial0/0" does; "Null0" is further right.
    const routes = alignSets([
        setOf(['C  192.0.2.16/28  is  up,  Serial0/0', 'C  192.0.2.32/28  is  up,  Serial0/1']),
        setOf(['O  192.0.2.48/28  is  up,  7w0d,      Null0']),
    ]);
    routes.forEach(cl => {
        const vals = new Map();
        cl.forEach(set => set.forEach(c => c.rows.forEach(r => Object.entries(r.cells).forEach(([n, v]) => vals.set(n, (vals.get(n) || []).concat(v))))));
        vals.forEach((v, n) => assert.ok(!(v.includes('7w0d,') && v.includes('Serial0/0')), `${n}: ${v}`));
    });
    // Every column of each set lines up in order, but "blue" stands five
    // characters right of "red": no match.
    const counters = alignSets([
        setOf(['a1  red       10', 'a2  red       11']),
        setOf(['b1       blue  20']),
    ]);
    assert.equal(counters.length, 2);
});

test('an interface name never lines up with an uptime, nor a label word with a cell further off (#520)', withEngine(async (t, bridge) => {
    const routes = [
        'C        192.0.2.0/24 is directly connected, Serial0/0',
        'C        192.0.2.64/26 is directly connected, Serial0/1',
        'S        198.51.100.0/24 is directly connected, Null0',
        'O        203.0.113.0/25 is a summary, 7w0d, Null0',
        '',
    ].join('\n');
    const counters = [
        '\t\tOutgoing calls\t\t\t\t0',
        '\t\t\tPhysical Interface down\t\t\t0',
        '\t\t\tCause Class 0 (normal event)\t\t0',
        '\t\t\tCause Class 1 (normal event)\t\t0',
        '',
    ].join('\n');
    for (const [name, text, apart] of [['routes', routes, ['7w0d,', 'Serial0/0']], ['counters', counters, ['down', '(normal']]]) {
        const { r, fail } = await check(bridge, [{ name, text }]);
        r.samples[0].output.flatMap(o => Object.values(o)).forEach(rows => fieldsOf([].concat(rows)).forEach((vals, k) => {
            assert.ok(!(vals.includes(apart[0]) && vals.includes(apart[1])), `${name} ${k}: ${vals}\n${fail}`);
        }));
    }
}));

test('a row whose one cell in three or fewer leads with another kind of value still joins its run (#520)', withEngine(async (t, bridge) => {
    const text = [
        'Legends: WTR - Wait Before Up',
        '         #   - WTR Timer is Running & Port is in wait-to-restore state',
        '         *   - Held Down',
        '',
        'Slot/    Admin     Link    Faults      Recovery   Recovery      WTR            Alias',
        'Port     Status   Status                 Time       Max        (sec)',
        '------+----------+---------+----------+----------+----------+----------+-----------------------------------------',
        ' *1/1    enable      up        none           240         10          0 "edge-a"',
        '  1/2    enable      down      none           240         10          0 ""',
        '  1/11   enable      down      none           240         10       # 10 ""',
        '  1/17   disable     down      none           240         10          0 ""',
        '  1/23   disable     down      none           240         10          0 ""',
        '  1/25   enable      up        none           240         10          0 ""',
        '  1/26   enable      down      none           240         10          0 ""',
        '  1/28   enable      down      none             0          0          0 ""',
        '',
    ].join('\n');
    const { r, fail } = await check(bridge, [{ name: 'wtr', text }]);
    assert.ok(r.gate1.passed, fail);
}));
