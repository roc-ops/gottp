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
