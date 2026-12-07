// Tests for the Generate heuristic: fixed-width tables read by column
// position (#513, #600.3). Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: documentation IPs and made-up names.
//
// The heuristic reads each sample's rows by position, under that sample's
// own header, and writes template lines that read a row one way only. A
// value is never moved into another column: a row whose reading would be
// a guess is left unmatched, never read shifted.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const gc = require('../js/generate-core.js');
const { engine } = require('./engine.js');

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

/** records is every object in a parse's output that has the key field. */
function records(out, key) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if (key in x) found.push(x);
            Object.values(x).forEach(v => typeof v === 'object' && walk(v));
        }
    };
    walk(out);
    return found;
}

/**
 * noShift asserts that every record of each sample's output is a row of
 * truth (by its key value) and that each of its values is that row's
 * value: no value moved into another column, no empty cell filled (an
 * empty cell may be missing or ""). It
 * returns the keys of the records seen, per sample.
 */
function noShift(r, truth, key, tpl) {
    return r.samples.map(s => {
        const seen = [];
        records(s.output, key).forEach(rec => {
            const want = truth[rec[key]];
            assert.ok(want, `a record for an unknown ${key} ${JSON.stringify(rec)}\n${tpl}`);
            Object.entries(rec).forEach(([f, v]) => {
                // (An empty cell may come back as "": it is still empty.)
                if (want[f] === undefined && v === '') return;
                assert.equal(String(v), String(want[f]), `${key} ${rec[key]}: ${f}=${JSON.stringify(v)}, want ${JSON.stringify(want[f])}\n${tpl}`);
            });
            seen.push(rec[key]);
        });
        return seen;
    });
}

/**
 * neverSilent asserts that no wrong value is silent: every record that
 * isn't its row of truth (noShift's check) comes from a sample line gate
 * 1 reports (a double match or an unmatched line), found by the record's
 * key at the start of the line. samples are the samples r was run on.
 */
function neverSilent(r, samples, truth, key, tpl) {
    r.samples.forEach((s, i) => {
        const lines = samples[i].text.split('\n');
        const failed = new Set(r.gate1.failures.filter(f => f.sample === s.sample).flatMap(f => f.lines || []));
        records(s.output, key).forEach(rec => {
            const want = truth[rec[key]];
            const right = want && Object.entries(rec).every(([f, v]) => (want[f] === undefined && v === '') || String(v) === String(want[f]));
            if (right) return;
            const at = lines.findIndex(l => l.trim().split(/\s+/)[0] === String(rec[key])) + 1;
            assert.ok(at > 0 && failed.has(at), `a silent wrong record ${JSON.stringify(rec)} (line ${at})\n${failures(r)}\n${tpl}`);
        });
    });
}

async function run(bridge, samples, tpl) {
    return gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
}
const failures = r => JSON.stringify(r.gate1.failures.slice(0, 6), null, 1);

// Rows with an empty cell, cells of several words, two right-aligned
// columns and a last column one space after them (a terminal's layout).
const PORTS = [
    'Port      Name               Status       Vlan       Duplex  Speed Type',
    'Gi0/1     Lab Bench Two      connected    10         a-full a-1000 10/100/1000BaseTX',
    'Gi0/2                        notconnect   1            auto   auto Not Present',
    'Gi0/3     Front Desk         connected    trunk      a-full  a-100 1000BaseSX SFP',
    'Gi0/4     printer            disabled     20           auto   auto 10/100BaseTX',
    'Gi0/5     Lab Bench Three    connected    10         a-full a-1000 10/100/1000BaseTX',
    'Gi0/6                        notconnect   1            auto   auto Not Present',
];
const PORT_TRUTH = {
    'Gi0/1': { port: 'Gi0/1', name: 'Lab Bench Two', status: 'connected', vlan: '10', duplex: 'a-full', speed: 'a-1000', type: '10/100/1000BaseTX' },
    'Gi0/2': { port: 'Gi0/2', status: 'notconnect', vlan: '1', duplex: 'auto', speed: 'auto', type: 'Not Present' },
    'Gi0/3': { port: 'Gi0/3', name: 'Front Desk', status: 'connected', vlan: 'trunk', duplex: 'a-full', speed: 'a-100', type: '1000BaseSX SFP' },
    'Gi0/4': { port: 'Gi0/4', name: 'printer', status: 'disabled', vlan: '20', duplex: 'auto', speed: 'auto', type: '10/100BaseTX' },
    'Gi0/5': { port: 'Gi0/5', name: 'Lab Bench Three', status: 'connected', vlan: '10', duplex: 'a-full', speed: 'a-1000', type: '10/100/1000BaseTX' },
    'Gi0/6': { port: 'Gi0/6', status: 'notconnect', vlan: '1', duplex: 'auto', speed: 'auto', type: 'Not Present' },
    // (Sample B's rows.)
    'Eth1/1': { port: 'Eth1/1', name: 'core uplink', status: 'connected', vlan: 'trunk', duplex: 'full', speed: '10G', type: '10Gbase-SR' },
    'Eth1/2': { port: 'Eth1/2', status: 'disabled', vlan: '1', duplex: 'auto', speed: 'auto', type: 'Not Present' },
    'Eth1/3': { port: 'Eth1/3', name: 'storage', status: 'connected', vlan: '30', duplex: 'full', speed: '10G', type: '10Gbase-SR' },
};

test('a fixed-width table with empty cells, cells of several words and touching right-aligned columns is read value by value (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', PORTS)];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    const [seen] = noShift(r, PORT_TRUTH, 'port', tpl);
    assert.deepEqual(seen.sort(), ['Gi0/1', 'Gi0/2', 'Gi0/3', 'Gi0/4', 'Gi0/5', 'Gi0/6'], tpl);
}));

test('an empty cell is left empty, never filled from the next column (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name               Status       Vlan',
        'Gi0/1     uplink-a           connected    10',
        'Gi0/2                        notconnect   1',
        'Gi0/3     core-b             connected    20',
        'Gi0/4                        disabled     30',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    const truth = {
        'Gi0/1': { port: 'Gi0/1', name: 'uplink-a', status: 'connected', vlan: 10 },
        'Gi0/2': { port: 'Gi0/2', status: 'notconnect', vlan: 1 },
        'Gi0/3': { port: 'Gi0/3', name: 'core-b', status: 'connected', vlan: 20 },
        'Gi0/4': { port: 'Gi0/4', status: 'disabled', vlan: 30 },
    };
    assert.equal(noShift(r, truth, 'port', tpl)[0].length, 4, tpl);
}));

test('two cells of several words in one row, two or more spaces apart, are each one value (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Item             Version  Part number  Description',
        'Chassis                   A-1000       Edge Router',
        'Power Supply 0   REV 04   B-2000       AC Power Entry',
        'Fan Tray         REV 01   C-3000       Fan Tray',
        'Line Card 2      REV 12   D-4000       Line Card Eight Port',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    const truth = {
        Chassis: { item: 'Chassis', part_number: 'A-1000', description: 'Edge Router' },
        'Power Supply 0': { item: 'Power Supply 0', version: 'REV 04', part_number: 'B-2000', description: 'AC Power Entry' },
        'Fan Tray': { item: 'Fan Tray', version: 'REV 01', part_number: 'C-3000', description: 'Fan Tray' },
        'Line Card 2': { item: 'Line Card 2', version: 'REV 12', part_number: 'D-4000', description: 'Line Card Eight Port' },
    };
    assert.equal(noShift(r, truth, 'item', tpl)[0].length, 4, tpl);
}));

test('a template line reads a row one way only: of the cells that touch another, one takes a varying word count (#513)', () => {
    const tpl = gc.heuristicTemplate([sample('a', PORTS)]);
    // Speed and Type touch (one space apart); Type varies in word count,
    // so it is the one free cell, and no line also leaves Name free next
    // to a touching cell... every data line has at most one capture of a
    // free word count among the touching columns.
    const lines = tpl.split('\n').filter(l => /\{\{ port /.test(l));
    assert.ok(lines.length > 0, tpl);
    lines.forEach(l => {
        const free = (l.match(/\{\{ (duplex|speed|type) \| re\("[^"]*\)\*"\)/g) || []).length;
        assert.ok(free <= 1, l);
    });
});

test('a value that overflowed into the next column, one space from it, is never read shifted (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Interface VNI      Group             State',
        '--------- -------- ----------------- -----',
        'tun1      1006     group-a           Up',
        'tun1      1105     group-b           Up',
        'tun1      20301 n/a                  Up',
        'tun1      20302 n/a                  Down',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    // By position "20301 n/a" is under VNI with nothing under Group: which
    // column "n/a" is from is a guess. Neither reading ("vni=20301 n/a"
    // or "vni=20301, group=n/a") may pass in silence: the row is left
    // unmatched or reported by gate 1.
    const recs = records(r.samples[0].output, 'interface');
    const failed = new Set(r.gate1.failures.flatMap(f => f.lines || []));
    recs.forEach(rec => {
        if (!String(rec.vni).startsWith('2030')) return;
        const at = samples[0].text.split('\n').findIndex(l => l.includes(String(rec.vni).split(' ')[0])) + 1;
        assert.ok(failed.has(at), `${JSON.stringify(rec)} read in silence\n${failures(r)}\n${tpl}`);
    });
}));

test('a value that runs far past its column into the next ones is never read shifted (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name          Status      Vlan',
        'Gi0/1     uplink-a      connected   10',
        'Gi0/2     core link to the branch office notconnect 1',
        'Gi0/3     uplink-b      connected   20',
        'Gi0/4     uplink-c      disabled    30',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const truth = {
        'Gi0/1': { port: 'Gi0/1', name: 'uplink-a', status: 'connected', vlan: 10 },
        'Gi0/2': { port: 'Gi0/2', name: 'core link to the branch office', status: 'notconnect', vlan: 1 },
        'Gi0/3': { port: 'Gi0/3', name: 'uplink-b', status: 'connected', vlan: 20 },
        'Gi0/4': { port: 'Gi0/4', name: 'uplink-c', status: 'disabled', vlan: 30 },
    };
    const [seen] = noShift(r, truth, 'port', tpl);
    assert.ok(['Gi0/1', 'Gi0/3', 'Gi0/4'].every(p => seen.includes(p)), tpl);
}));

test('right-aligned numbers under right-aligned headers are read by column (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Interface        Packets In   Packets Out   Errors',
        'eth0                   1200          3400        0',
        'eth1                     15             7       12',
        'backup link 2        987654        123456        3',
        'eth3                      0             0',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const truth = {
        eth0: { interface: 'eth0', packets_in: 1200, packets_out: 3400, errors: 0 },
        eth1: { interface: 'eth1', packets_in: 15, packets_out: 7, errors: 12 },
        'backup link 2': { interface: 'backup link 2', packets_in: 987654, packets_out: 123456, errors: 3 },
        eth3: { interface: 'eth3', packets_in: 0, packets_out: 0 },
    };
    const [seen] = noShift(r, truth, 'interface', tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    assert.equal(seen.length, 4, tpl);
}));

test('a centred header over left-aligned cells names its column (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        '  Host       State      Owner',
        'web-01      up         ops team',
        'web-02      down',
        'db-01       up         data team',
        'db-02       degraded   ops team',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const truth = {
        'web-01': { host: 'web-01', state: 'up', owner: 'ops team' },
        'web-02': { host: 'web-02', state: 'down' },
        'db-01': { host: 'db-01', state: 'up', owner: 'data team' },
        'db-02': { host: 'db-02', state: 'degraded', owner: 'ops team' },
    };
    const [seen] = noShift(r, truth, 'host', tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    assert.equal(seen.length, 4, tpl);
}));

test('tab-indented rows are read by column like space-indented ones (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        '\tPort      Name             Status',
        '\tGi0/1     Lab Bench        up',
        '\tGi0/2                      down',
        '\tGi0/3     printer          up',
        '\tGi0/4     Front Desk Two   down',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const truth = {
        'Gi0/1': { port: 'Gi0/1', name: 'Lab Bench', status: 'up' },
        'Gi0/2': { port: 'Gi0/2', status: 'down' },
        'Gi0/3': { port: 'Gi0/3', name: 'printer', status: 'up' },
        'Gi0/4': { port: 'Gi0/4', name: 'Front Desk Two', status: 'down' },
    };
    const [seen] = noShift(r, truth, 'port', tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    assert.equal(seen.length, 4, tpl);
}));

const PORTS_B = [
    'Port          Name                    Status     Vlan    Duplex  Speed   Type',
    'Eth1/1        core uplink             connected  trunk   full    10G     10Gbase-SR',
    'Eth1/2                                disabled   1       auto    auto    Not Present',
    'Eth1/3        storage                 connected  30      full    10G     10Gbase-SR',
];

test('two samples with different column widths are each read by their own header (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', PORTS), sample('b', PORTS_B)];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const [a, b] = noShift(r, PORT_TRUTH, 'port', tpl);
    assert.equal(a.length, 6, tpl);
    assert.equal(b.length, 3, tpl);
}));

test('a template made from one sample never misreads a sample with other column widths (#513)', withEngine(async (t, bridge) => {
    // Columns are per sample: B's rows are read as they stand, or left
    // unmatched, never shifted.
    const tpl = gc.heuristicTemplate([sample('a', PORTS)]);
    const r = await run(bridge, [sample('b', PORTS_B)], tpl);
    noShift(r, PORT_TRUTH, 'port', tpl);
}));

test('a row of an unseen sample with an empty cell is not read a column off: a column with no digit takes no number (#513)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([sample('a', [
        'Port      Name        Status       Vlan   Duplex  Speed Type',
        'Gi0/1     uplink-a    connected    10     a-full a-1000 10/100BaseTX',
        'Gi0/2     lab bench   connected    20     a-full a-1000 Not Present',
        'Gi0/3     printer     notconnect   1        auto   auto 1000BaseSX SFP',
        'Gi0/4     front desk  connected    trunk  a-full  a-100 10/100BaseTX',
        'Gi0/5                 notconnect   1        auto   auto 10/100BaseTX',
    ])]);
    const r = await run(bridge, [sample('b', [
        'Port      Name        Status       Vlan   Duplex  Speed Type',
        'Gi0/8                 notconnect   1        auto   auto Not Present',
    ])], tpl);
    noShift(r, { 'Gi0/8': { port: 'Gi0/8', status: 'notconnect', vlan: '1', duplex: 'auto', speed: 'auto', type: 'Not Present' } }, 'port', tpl);
}));

test('a row whose value sits under no column is not read a column off to pass gate 1 (#513)', withEngine(async (t, bridge) => {
    // "FULL/  -" holds two spaces: the "-" sits under no header word.
    // Reading it as the next column's value pushed every later value one
    // column right (dead_time "-", address "0:00:07").
    const samples = [sample('a', [
        'Neighbor ID     Pri   State           Dead Time   Address         Interface',
        '192.0.2.9         0   FULL/  -        0:00:07    198.51.100.9    outside',
        '192.0.2.3         1   FULL/DR         0:00:30    198.51.100.3    transit',
        '192.0.2.18        1   FULL/BDR        0:00:07    198.51.100.18   inside',
        '192.0.2.19        1   FULL/DROTHER    0:00:07    198.51.100.19   inside',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const truth = {
        '192.0.2.9': { neighbor_id: '192.0.2.9', pri: 0, state: 'FULL/  -', dead_time: '0:00:07', address: '198.51.100.9', interface: 'outside' },
        '192.0.2.3': { neighbor_id: '192.0.2.3', pri: 1, state: 'FULL/DR', dead_time: '0:00:30', address: '198.51.100.3', interface: 'transit' },
        '192.0.2.18': { neighbor_id: '192.0.2.18', pri: 1, state: 'FULL/BDR', dead_time: '0:00:07', address: '198.51.100.18', interface: 'inside' },
        '192.0.2.19': { neighbor_id: '192.0.2.19', pri: 1, state: 'FULL/DROTHER', dead_time: '0:00:07', address: '198.51.100.19', interface: 'inside' },
    };
    const [seen] = noShift(r, truth, 'neighbor_id', tpl);
    assert.ok(['192.0.2.3', '192.0.2.18', '192.0.2.19'].every(k => seen.includes(k)), tpl);
}));

test('a cell that runs up to the next one, one space before it, keeps its words: the touching cell is pinned to its word count (#513)', withEngine(async (t, bridge) => {
    // "Routing Engine 0 REV 07": Item fills its column, one space before
    // Version. With both free, the line gave Item "Routing Engine 0 REV"
    // and Version "07".
    const samples = [sample('a', [
        'Item             Version  Part number  Serial number     Description',
        'Chassis                                AB1234            Edge Box',
        'Midplane         REV 08   711-000001   CD5678            Edge Box',
        'Power Supply 0   REV 05   740-000002   EF0001            AC Power Entry Module',
        'Routing Engine 0 REV 07   750-000003   GH0002            Routing Engine',
        'Fan Tray 1       REV 01   760-000004   IJ0003            Fan Tray',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    const truth = {
        Chassis: { item: 'Chassis', serial_number: 'AB1234', description: 'Edge Box' },
        Midplane: { item: 'Midplane', version: 'REV 08', part_number: '711-000001', serial_number: 'CD5678', description: 'Edge Box' },
        'Power Supply 0': { item: 'Power Supply 0', version: 'REV 05', part_number: '740-000002', serial_number: 'EF0001', description: 'AC Power Entry Module' },
        'Routing Engine 0': { item: 'Routing Engine 0', version: 'REV 07', part_number: '750-000003', serial_number: 'GH0002', description: 'Routing Engine' },
        'Fan Tray 1': { item: 'Fan Tray 1', version: 'REV 01', part_number: '760-000004', serial_number: 'IJ0003', description: 'Fan Tray' },
    };
    assert.equal(noShift(r, truth, 'item', tpl)[0].length, 5, tpl);
}));

// ------------------------------------------------ review of #690

test('a row whose position reading is a guess is never read otherwise in silence: "spare 20" beside an empty Vlan (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port    Description  Vlan  Status',
        'Gi0/1   uplink       10    up',
        'Gi0/2   printer      20    up',
        'Gi0/3   spare 20           down',
        'Gi0/4   camera             down',
        'Gi0/5   camera       30    up',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    neverSilent(r, samples, {
        'Gi0/1': { port: 'Gi0/1', description: 'uplink', vlan: 10, status: 'up' },
        'Gi0/2': { port: 'Gi0/2', description: 'printer', vlan: 20, status: 'up' },
        'Gi0/3': { port: 'Gi0/3', description: 'spare 20', status: 'down' },
        'Gi0/4': { port: 'Gi0/4', description: 'camera', status: 'down' },
        'Gi0/5': { port: 'Gi0/5', description: 'camera', vlan: 30, status: 'up' },
    }, 'port', tpl);
}));

test('cells two spaces apart inside one column make no column type for the other rows (#513)', withEngine(async (t, bridge) => {
    // "Line Card  rev2" sits under Description with a gap: a guess. The
    // other rows' cells are one-spaced words; Description must not take
    // any spaces (wide) because of it, nor read "Line" / "Card".
    const samples = [sample('a', [
        'Slot  Description                 Status   Ports',
        '1     Line Card  rev2             ok       48',
        '2     Fan                         ok       0',
        '3     Power Supply  AC            failed   0',
        '4     Supervisor                  ok       2',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    neverSilent(r, samples, {
        1: { slot: 1, description: 'Line Card  rev2', status: 'ok', ports: 48 },
        2: { slot: 2, description: 'Fan', status: 'ok', ports: 0 },
        3: { slot: 3, description: 'Power Supply  AC', status: 'failed', ports: 0 },
        4: { slot: 4, description: 'Supervisor', status: 'ok', ports: 2 },
    }, 'slot', tpl);
}));

test('a row moved by the overflow rule, with no column set in doubt, is checked on every column (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Neighbor ID     Pri   State           Peer        Role         Interface',
        '192.0.2.9         0   FULL/  -        east        backup       outside link',
        '192.0.2.3         1   FULL/DR         west        primary      transit',
        '192.0.2.18        1   FULL/BDR        north       backup       inside lan',
        '192.0.2.19        1   FULL/DROTHER    south       primary      inside lan',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    neverSilent(r, samples, {
        '192.0.2.9': { neighbor_id: '192.0.2.9', pri: 0, state: 'FULL/  -', peer: 'east', role: 'backup', interface: 'outside link' },
        '192.0.2.3': { neighbor_id: '192.0.2.3', pri: 1, state: 'FULL/DR', peer: 'west', role: 'primary', interface: 'transit' },
        '192.0.2.18': { neighbor_id: '192.0.2.18', pri: 1, state: 'FULL/BDR', peer: 'north', role: 'backup', interface: 'inside lan' },
        '192.0.2.19': { neighbor_id: '192.0.2.19', pri: 1, state: 'FULL/DROTHER', peer: 'south', role: 'primary', interface: 'inside lan' },
    }, 'neighbor_id', tpl);
}));

test('as many chunks as columns are read in order only when each sits over its own column (#513)', withEngine(async (t, bridge) => {
    // "spare  unit" is two chunks under Name; Status is empty. Read in
    // order, "unit" was the status.
    const samples = [sample('a', [
        'Port      Name               Status       Vlan',
        'Gi0/1     uplink-a           connected    10',
        'Gi0/2     lab bench          connected    20',
        'Gi0/3                        notconnect   1',
        'Gi0/4     spare  unit                     1',
        'Gi0/5     printer            connected    30',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    neverSilent(r, samples, {
        'Gi0/1': { port: 'Gi0/1', name: 'uplink-a', status: 'connected', vlan: 10 },
        'Gi0/2': { port: 'Gi0/2', name: 'lab bench', status: 'connected', vlan: 20 },
        'Gi0/3': { port: 'Gi0/3', status: 'notconnect', vlan: 1 },
        'Gi0/4': { port: 'Gi0/4', name: 'spare  unit', vlan: 1 },
        'Gi0/5': { port: 'Gi0/5', name: 'printer', status: 'connected', vlan: 30 },
    }, 'port', tpl);
}));

test('rows of one word count whose cells hold spaces are read by position too: "spare 20" is no description and Vlan (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port    Description  Vlan  Status',
        'Gi0/1   uplink       10    up',
        'Gi0/2   printer      20    up',
        'Gi0/3   spare 20           down',
        'Gi0/4   camera       30    up',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    neverSilent(r, samples, {
        'Gi0/1': { port: 'Gi0/1', description: 'uplink', vlan: 10, status: 'up' },
        'Gi0/2': { port: 'Gi0/2', description: 'printer', vlan: 20, status: 'up' },
        'Gi0/3': { port: 'Gi0/3', description: 'spare 20', status: 'down' },
        'Gi0/4': { port: 'Gi0/4', description: 'camera', vlan: 30, status: 'up' },
    }, 'port', tpl);
}));

const FOUR = {
    'Gi0/1': { port: 'Gi0/1', name: 'uplink-a', status: 'connected', vlan: 10 },
    'Gi0/2': { port: 'Gi0/2', name: 'lab bench', status: 'connected', vlan: 20 },
    'Gi0/3': { port: 'Gi0/3', status: 'notconnect', vlan: 1 },
    'Gi0/4': { port: 'Gi0/4', name: 'front desk', status: 'disabled', vlan: 30 },
};

test('a footer line under a fixed-width table is no row of it (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name               Status       Vlan',
        'Gi0/1     uplink-a           connected    10',
        'Gi0/2     lab bench          connected    20',
        'Gi0/3                        notconnect   1',
        'Gi0/4     front desk         disabled     30',
        '',
        'Total ports: 4  Up ports: 3',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    assert.equal(noShift(r, FOUR, 'port', tpl)[0].length, 4, tpl);
}));

test('tabs between the columns are read at their tab stops (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port\tName\t\tStatus\tVlan',
        'Gi0/1\tuplink-a\tup\t10',
        'Gi0/2\tlab bench\tup\t20',
        'Gi0/3\t\t\tdown\t1',
        'Gi0/4\tfront desk two\tdown\t30',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    const truth = {
        'Gi0/1': { port: 'Gi0/1', name: 'uplink-a', status: 'up', vlan: 10 },
        'Gi0/2': { port: 'Gi0/2', name: 'lab bench', status: 'up', vlan: 20 },
        'Gi0/3': { port: 'Gi0/3', status: 'down', vlan: 1 },
        'Gi0/4': { port: 'Gi0/4', name: 'front desk two', status: 'down', vlan: 30 },
    };
    assert.equal(noShift(r, truth, 'port', tpl)[0].length, 4, tpl);
}));

test('two fixed-width tables in one sample: neither reads the other\'s rows with its names (#513)', { todo: 'follow-up: the second table is read with the first table\'s names (pre-existing)' }, withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name               Status       Vlan',
        'Gi0/1     uplink-a           connected    10',
        'Gi0/2     lab bench          connected    20',
        'Gi0/3                        notconnect   1',
        '',
        'Port      Speed   Duplex  Type',
        'Gi0/1     1000    full    copper link',
        'Gi0/2     100     half    SFP',
        'Gi0/3     auto    auto    Not Present',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    records(r.samples[0].output, 'port').forEach(rec => {
        assert.ok(!('speed' in rec && 'name' in rec), JSON.stringify(rec));
        assert.ok(!['1000', '100', 'auto'].includes(String(rec.name)), `${JSON.stringify(rec)}\n${tpl}`);
    });
}));

test('rows holding "|" tokens keep the old reading: no cell is pinned to a word count (#513)', () => {
    const tpl = gc.heuristicTemplate([sample('a', [
        'Port      Name               Status       Vlan',
        'Gi0/1     a | b              connected    10',
        'Gi0/2     lab bench          connected    20',
        'Gi0/3     front desk         disabled     30',
        'Gi0/4     printer            connected    40',
    ])]);
    // (The same rows without "|" pin Name, which touches nothing, never;
    // here no capture may carry a fixed word count.)
    assert.doesNotMatch(tpl, /\(\?: \\\\S\+\)\{\d+\}/, tpl);
});

test('narrowing a loose line for unseen rows never makes it read its own header (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Name     Kind      Note',
        'alpha    gold      first one',
        'beta               second',
        'gamma    silver    third one',
        'delta    gold      fourth',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    assert.ok(!records(r.samples[0].output, 'name').some(rec => rec.name === 'Name'), tpl);
}));

// ------------------------------------------------ re-review of #690

/** reported asserts that each listed line of sample i is a gate 1 failure's (unmatched, double match or position-doubt). */
function reported(r, i, lines, tpl) {
    const name = r.samples[i].sample;
    const failed = new Set(r.gate1.failures.filter(f => f.sample === name).flatMap(f => f.lines || []));
    lines.forEach(n => assert.ok(failed.has(n), `line ${n} of ${name} read in silence\n${failures(r)}\n${tpl}`));
}

test('a sample whose every row is in doubt is never read in silence (#513)', withEngine(async (t, bridge) => {
    const b = sample('b', [
        'Port    Description       Vlan  Status',
        '------  ----------------  ----  ------',
        'Gi0/3   spare  x                down',
        'Gi0/5   desk  yy                down',
    ]);
    const one = [b];
    let tpl = gc.heuristicTemplate(one);
    reported(await run(bridge, one, tpl), 0, [3, 4], tpl);
    const two = [sample('a', [
        'Port    Description       Vlan  Status',
        '------  ----------------  ----  ------',
        'Gi0/1   uplink            10    up',
        'Gi0/2   printer           20    up',
    ]), b];
    tpl = gc.heuristicTemplate(two);
    reported(await run(bridge, two, tpl), 1, [3, 4], tpl);
}));

test('out of simulation budget, a row in doubt is still never read in silence (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name               Status       Vlan',
        'Gi0/1     uplink-a           connected    10',
        'Gi0/2     lab bench          connected    20',
        'Gi0/3                        notconnect   1',
        'Gi0/4     spare  unit                     1',
        'Gi0/5     printer            connected    30',
    ])];
    const tpl = gc.heuristicTemplate(samples, { simBudget: 1 });
    reported(await run(bridge, samples, tpl), 0, [5], tpl);
}));

test('a sample of one row shape is read by position too, and its columns keep its own header\'s names (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name               Status       Vlan',
        'Gi0/1     uplink-a           connected    10',
        'Gi0/2     lab bench          connected    20',
        'Gi0/3                        notconnect   1',
    ]), sample('b', [
        'Port      Name               Status       Vlan',
        'Gi0/4     spare  unit                     1',
        'Gi0/5     desk  two                       1',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    // ("unit" and "two" stand under Name: never a status.)
    reported(r, 1, [2, 3], tpl);
}));

test('a column with no header word inside a headed column\'s span puts its rows in doubt (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name               Status       Vlan',
        'Gi0/4     spare  unit                     1',
        'Gi0/5     desk  two                       1',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    reported(await run(bridge, samples, tpl), 0, [2, 3], tpl);
}));

test('a row off its columns is read in order when each value fits its column\'s kind and by position one would not (#513)', withEngine(async (t, bridge) => {
    // "DYNAMIC" stands under Ports, whose values are interface names; in
    // order it is the Type.
    const samples = [sample('a', [
        'Vlan    mac Address       Type        Ports      Moves   Last Move',
        '----    -----------       ----        -----      -----   ---------',
        '   3    0200.5e00.0301    STATIC      Et7',
        '   4    0200.5e00.0302    STATIC      Et8',
        '   5    0200.5e00.0303    STATIC      Et9',
        '  55        0200.5e00.0355      DYNAMIC        Et32        1    0:08:16 ago',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    const rec = records(r.samples[0].output, 'vlan').find(x => String(x.vlan) === '55');
    assert.ok(rec && rec.type === 'DYNAMIC' && rec.ports === 'Et32', JSON.stringify(rec) + '\n' + tpl);
}));

test('a sample whose every row is offset the same way past its ruler is read in order (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Idx      Server Address        Port    State   Tout   MgmtTout',
        '---  ----------------------   ------  -------  -----  --------',
        '1    192.0.2.24                     49      Enabled  5      5',
        '2    192.0.2.25                     49      Enabled  5      5',
        '3    192.0.2.124                    49      Enabled  5      5',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    assert.ok(r.gate1.passed, failures(r) + '\n' + tpl);
    const recs = records(r.samples[0].output, 'idx');
    assert.equal(recs.length, 3, tpl);
    recs.forEach(x => assert.equal(x.state, 'Enabled', JSON.stringify(x) + '\n' + tpl));
}));

// ------------------------------------------------ round 3 re-review of #690

test('one value split by two spaces under one column is no rightward offset: "admin  down" is no name and status (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name               Status       Vlan',
        'Gi0/1     uplink1            connected    10',
        'Gi0/2     srv2               connected    20',
        'Gi0/3     printer3           notconnect   1',
    ]), sample('b', [
        'Port      Name               Status       Vlan',
        'Gi0/7                        admin  down  10',
    ])];
    let tpl = gc.heuristicTemplate(samples);
    reported(await run(bridge, samples, tpl), 1, [2], tpl);
    const users = [sample('a', [
        'User       Host              Login Time      Idle',
        'alice      198.51.100.7      Dec 07 10:01    5',
        'bob        198.51.100.8      Dec 06 09:12    7',
    ]), sample('b', [
        'User       Host              Login Time      Idle',
        'admin                        Dec  7 10:01    5',
    ])];
    tpl = gc.heuristicTemplate(users);
    reported(await run(bridge, users, tpl), 1, [2], tpl);
}));

test('a word beside its neighbour under one column sits wrong only by its coarse kind: "unit" under "uplink1" (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name               Status       Vlan',
        'Gi0/1     uplink1            connected    10',
        'Gi0/2     srv2               connected    20',
        'Gi0/3     printer3           notconnect   1',
        'Gi0/4     spare  unit                     1',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    reported(await run(bridge, samples, tpl), 0, [5], tpl);
}));

test('a one-word cell running past the next column\'s start, that column empty, puts its row in doubt (#513)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Device ID           Local Intf     Hold-time  Capability      Port ID',
        'edge-a              Gi1/0/7        120        B               Gi0/1',
        'edge-b              Gi1/0/8        120        R               Gi0/2',
        'long_name_switch-01Gi0/2           120        R               Gi0/3',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    reported(await run(bridge, samples, tpl), 0, [4], tpl);
}));
