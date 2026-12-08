// Tests for header tables that passed gate 1 with wrong values (#557 1c/P1,
// #600 items 4 and 6; #557 P2 guards): each case gives the right fields with the
// right values, or leaves the doubtful part out; never a value under
// another column's name. Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: documentation IPs and made-up names.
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

/** run generates a template from train and parses check with it. */
async function run(bridge, train, check = train) {
    const tpl = gc.heuristicTemplate(train);
    const r = await gc.checkCandidate(bridge, { samples: check }, tpl, { generator: 'heuristic' });
    const out = name => (r.samples.find(s => s.sample === name) || {}).output;
    return { tpl, r, out, why: `${JSON.stringify(r.gate1.failures)}\n${tpl}` };
}

/** records is every object holding only scalars in a parse's output, in order. */
function records(output) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if (Object.values(x).some(v => v === null || typeof v !== 'object')) found.push(x);
            Object.values(x).forEach(v => v && typeof v === 'object' && walk(v));
        }
    };
    walk(output);
    return found;
}

/** fieldOf is the name of the field holding value v in record rec. */
const fieldOf = (rec, v) => Object.keys(rec).find(k => String(rec[k]) === v);

// ------------------------------- a second header with no blank line (#557 1c/P1)

const TWO_A = sample('two_a', [
    'Port      State     Speed',
    'Gi0/1     up        1000',
    'Gi0/2     down      100',
    'Vlan      Ports',
    '10        Gi0/1',
    '20        Gi0/2',
]);
const TWO_B = sample('two_b', [
    'Port      State     Speed',
    'Gi0/3     up        1000',
    'Gi0/4     up        10',
    'Gi0/5     down      100',
    'Vlan      Ports',
    '30        Gi0/3',
    '40        Gi0/4',
]);

test('a second header right under a table\'s rows heads its own rows (#557 1c/P1)', withEngine(async (t, bridge) => {
    // (Two samples: the header recurs with other rows after it. One
    // sample: a rule line under it. With neither, a header whose words sit
    // under the first's is not told from a data row, and base's reading
    // is kept: review 2 of #754.)
    const ruled = sample('two_rule', ['Port      State     Speed', 'Gi0/1     up        1000', 'Gi0/2     down      100', 'Vlan      Ports', '----      -----', '10        Gi0/1', '20        Gi0/2']);
    for (const train of [[TWO_A, TWO_B], [ruled]]) {
        const { r, out, why } = await run(bridge, train);
        assert.ok(r.gate1.passed, why);
        for (const s of train) {
            const recs = records(out(s.name));
            // The header is no record, and no VLAN row is read as a port.
            assert.ok(!recs.some(x => Object.values(x).includes('Vlan') || Object.values(x).includes('Ports')), `${s.name} header read as a row:\n${why}`);
            const vlans = recs.filter(x => !('speed' in x));
            assert.equal(vlans.length, s.text.trim().split('\n').filter(l => /^\d0\s/.test(l)).length, `${s.name}: VLAN rows\n${why}`);
            for (const x of vlans) {
                assert.ok(/^[1-4]0$/.test(String(x.vlan)) && /^Gi0\/\d$/.test(x.ports), `${s.name}: ${JSON.stringify(x)}\n${why}`);
                assert.ok(!('port' in x) && !('state' in x), `${s.name}: a VLAN row under the port table's names ${JSON.stringify(x)}\n${why}`);
            }
            // The port rows keep their names.
            const ports = recs.filter(x => 'speed' in x);
            assert.equal(ports.length, s.text.trim().split('\n').filter(l => /^Gi\S+\s+(?:up|down)/.test(l)).length, why);
            assert.ok(ports.every(x => /^Gi0\/\d$/.test(x.port) && /^(?:up|down)$/.test(x.state)), why);
        }
    }
}));

test('a digit-free row of the same kind stays a row, though its word count differs (#557 1c guard)', withEngine(async (t, bridge) => {
    // "Bob  Guest" has fewer words, and so has the row after it: the
    // first words are names like the rows above, so it heads no table.
    const s = sample('names', ['Name      Role      Site', 'alice     admin     hq1', 'erin      user      lab2', 'Bob       Guest', 'carol     owner']);
    const { r, out, why } = await run(bridge, [s]);
    assert.ok(r.gate1.passed, why);
    const recs = records(out('names'));
    assert.ok(recs.some(x => x.name === 'Bob'), why);
    assert.ok(recs.some(x => x.name === 'carol'), why);
}));

// --------------------------- a header-less word table's first row (#557 P2)

// The P2 change (firstRow) was taken out (review 3 of #754): a header
// whose words are values of their own columns ("Role  Read  Write" over
// "Admin  Read  Write") can't be told from a header-less table's first
// row. These guard base's reading: the line is a header.

test('a header repeated among its rows, and a header over unlike values, stay headers (#557 P2 guard)', withEngine(async (t, bridge) => {
    const s = sample('rep', ['Port      Status    Mode', 'Uplink    Active    Trunk', 'Backup    Standby   Access', 'Port      Status    Mode', 'Spare     Active    Trunk']);
    const { r, out, why } = await run(bridge, [s]);
    assert.ok(r.gate1.passed, why);
    const got = JSON.stringify(out('rep'));
    assert.ok(!got.includes('"Port"') && !got.includes('"Status"'), `header read as a row:\n${why}\n${got}`);
    assert.equal(records(out('rep')).filter(x => Object.values(x).includes('Trunk')).length, 2, why);
}));

// ------------------- two tables whose headers share a first word (#600 item 6)

const IFS_A = sample('ifs_a', [
    'Interface  Status  Protocol',
    'Gi0/1      up      up',
    'Gi0/2      down    down',
    '',
    'Interface  Address       Mask',
    'Gi0/1      192.0.2.1     255.255.255.0',
    'Gi0/2      192.0.2.5     255.255.255.252',
]);
const IFS_B = sample('ifs_b', [
    'Interface  Status  Protocol',
    'Gi0/3      up      up',
    '',
    'Interface  Address       Mask',
    'Gi0/3      198.51.100.1  255.255.255.0',
]);

test('two tables whose headers share a first word and word count are two tables (#600 item 6)', withEngine(async (t, bridge) => {
    for (const train of [[IFS_A, IFS_B], [IFS_A]]) {
        const { r, out, why } = await run(bridge, train);
        assert.ok(r.gate1.passed, why);
        for (const s of train) {
            const recs = records(out(s.name));
            const addrs = recs.filter(x => Object.values(x).some(v => /^(?:192|198)\./.test(String(v))));
            assert.equal(addrs.length, s.text.split('\n').filter(l => /\d+\.\d+\.\d+\.\d+/.test(l)).length, why);
            // An address is never under the status table's names, nor a state under the address's.
            const namesOf = test => new Set(recs.flatMap(x => Object.keys(x).filter(k => test(String(x[k])))));
            const ipNames = namesOf(v => /^(?:192|198|255)\./.test(v));
            const stNames = namesOf(v => v === 'up' || v === 'down');
            assert.equal(ipNames.size, 2, why);
            assert.ok(![...ipNames].some(n => stNames.has(n)), `one name holds states and addresses:\n${why}`);
        }
    }
}));

test('a header with a renamed column in another sample stays one table (#600 item 6 guard)', withEngine(async (t, bridge) => {
    const b = sample('ifs_v2', [
        'Interface  State   Protocol',
        'Gi0/7      up      up',
        '',
        'Interface  Address       Mask',
        'Gi0/7      203.0.113.1   255.255.255.0',
    ]);
    const c = sample('ifs_v3', ['Interface  State   Protocol', 'Gi0/8      down    down']);
    const { r, tpl, why } = await run(bridge, [IFS_A, b, c]);
    assert.ok(r.gate1.passed, why);
    // "Interface State Protocol" joins "Interface Status Protocol": one
    // group of up/down rows, not two.
    assert.equal((tpl.match(/\{\{ protocol\b/g) || []).length, 1, tpl);
}));

// ------------------------------ a mark glued to a row's first value (#600 item 4)

const MARK_A = sample('mark_a', ['Port       Status     Vlan', '*Gi0/1     up         10', ' Gi0/2     down       20', ' Gi0/3     up         30']);
const MARK_B = sample('mark_b', ['Port       Status     Vlan', ' Gi0/4     up         10', '*Gi0/5     down       20']);

test('a mark glued before a row\'s first value is a flag of its own, not part of the value (#600 item 4)', withEngine(async (t, bridge) => {
    const unseen = sample('mark_u', ['Port       Status     Vlan', ' Gi0/6     up         10', ' Gi0/7     up         10', '*Gi0/8     down       20']);
    const { r, out, why } = await run(bridge, [MARK_A, MARK_B], [MARK_A, MARK_B, unseen]);
    assert.ok(r.gate1.passed, why);
    for (const s of [MARK_A, MARK_B, unseen]) {
        const recs = records(out(s.name));
        const lines = s.text.trim().split('\n').slice(1);
        assert.equal(recs.length, lines.length, `${s.name}\n${why}`);
        recs.forEach((x, k) => {
            const want = lines[k].trim().split(/\s+/)[0];
            assert.equal(x.port, want.replace(/^\*/, ''), `${s.name}: ${JSON.stringify(x)}\n${why}`);
            assert.equal(x.flag, want.startsWith('*') ? '*' : undefined, `${s.name}: ${JSON.stringify(x)}\n${why}`);
        });
    }
}));

test('a mark in every row of a column stays part of the value (#600 item 4 guard)', withEngine(async (t, bridge) => {
    const s = sample('hash', ['Queue      Drops      State', '#q1        10         up', '#q2        20         down', '#q3        0          up']);
    const { r, out, why } = await run(bridge, [s]);
    assert.ok(r.gate1.passed, why);
    const recs = records(out('hash'));
    assert.deepEqual(recs.map(x => x.queue), ['#q1', '#q2', '#q3'], why);
    assert.ok(recs.every(x => !('flag' in x)), why);
}));

// ------------------------------------------------- review of #754

/**
 * tableRight: every data line of samples is one record, each column under
 * one field name in every record (named from the header: no field is
 * named after a value of the rows), and no header word is read as a value.
 */
async function tableRight(bridge, train) {
    const { tpl, r, out, why } = await run(bridge, train);
    assert.ok(r.gate1.passed, why);
    let names = null;
    for (const s of train) {
        const lines = s.text.trim().split('\n');
        const head = lines[0].trim().split(/\s+/);
        const recs = records(out(s.name));
        assert.equal(recs.length, lines.length - 1, `${s.name}: every row is a record\n${why}\n${JSON.stringify(out(s.name))}`);
        const wants = lines.slice(1).map(l => l.trim().split(/\s+/));
        // Each column's field: the one holding its values in every record.
        if (!names && recs.length === wants.length) {
            const keys = [...new Set(recs.flatMap(x => Object.keys(x)))];
            names = wants[0].map((v, m) => keys.find(f => recs.every((x, k) => m >= wants[k].length || String(x[f]) === wants[k][m])));
        }
        recs.forEach((x, k) => {
            const want = wants[k];
            assert.ok(names.every(Boolean), `${s.name}: ${JSON.stringify(x)}\n${why}`);
            // (A row with blank last cells holds no value there.)
            names.forEach((n, m) => assert.equal(m < want.length ? String(x[n]) : x[n] || undefined, want[m], `${s.name} row ${k}: ${JSON.stringify(x)}\n${why}`));
        });
        // Field names come from the header, not from a row.
        const rowWords = new Set(lines.slice(1).flatMap(l => l.trim().split(/\s+/)).map(w => w.toLowerCase()));
        names.forEach((n, m) => assert.ok(n.startsWith(head[m].toLowerCase()) || !rowWords.has(n), `${s.name}: field ${n} named from a value\n${tpl}`));
    }
}

test('a capitalised data row whose first word is of another kind heads no table (#557 1c guard, review of #754)', withEngine(async (t, bridge) => {
    const ifs = sample('ifs', ['Interface     Status    Protocol', 'Gi0/1         up        up', 'Gi0/2         down      down', 'Loopback      Up        Up', 'Tunnel        Down      Down']);
    await tableRight(bridge, [ifs]);
    const users = sample('users', ['Line      User      Host', '10        alice     h1', '11        bob       h2', 'Console   Admin     Local', 'Vty       Guest     Remote']);
    await tableRight(bridge, [users]);
    const a = sample('ifs_1', ['Interface     Status    Protocol', 'Gi0/1         up        up', 'Loopback      Up        Up', 'Tunnel        Down      Down']);
    const b = sample('ifs_2', ['Interface     Status    Protocol', 'Gi0/4         down      down', 'Gi0/5         up        up', 'Loopback      Up        Up', 'Tunnel        Down      Down']);
    await tableRight(bridge, [a, b]);
}));

test('a header whose word is a value of its column in one row stays a header (#557 P2 guard, review of #754)', withEngine(async (t, bridge) => {
    const cases = [
        [[['Name      Type      Status', 'eth0      Type      up', 'eth1      vlan      down', 'eth2      vlan      up']], ['name', 'type', 'status']],
        [[['Port      Mode      Status', 'gi1       access    Status', 'gi2       trunk     up', 'gi3       access    down']], ['port', 'mode', 'status']],
        [[['Name      up        down', 'x1        up        down', 'x2        10        20', 'x3        30        40']], ['name', 'up', 'down']],
        [[['interface   status    vlan', 'gi1         active    10', 'gi2         status    20', 'gi3         active    30']], ['interface', 'status', 'vlan']],
        [[['Peer      State     Uptime', 'p1        Estab     1h', 'p2        Idle      2h'], ['Peer      State     Uptime', 'p3        State     3h', 'p4        Estab     4h']], ['peer', 'state', 'uptime']],
    ];
    for (const [texts] of cases) await tableRight(bridge, texts.map((ls, k) => sample(`h${k}`, ls)));
}));

test('two kinds of mark glued before rows\' first values are one flag field (#600 item 4, review of #754)', withEngine(async (t, bridge) => {
    for (const [lines, key] of [
        [['Switch    Role      Priority', '*1        Active    15', '+2        Standby   10', ' 3        Member    5'], 'switch'],
        [['Port       Status     Vlan', '*Gi0/1     up         10', '>Gi0/2     down       20', ' Gi0/3     up         30'], 'port'],
    ]) {
        const s = sample('marks', lines);
        const { r, out, why } = await run(bridge, [s]);
        assert.ok(r.gate1.passed, why);
        const recs = records(out('marks'));
        assert.equal(recs.length, 3, why);
        recs.forEach((x, k) => {
            const w = lines[k + 1].trim().split(/\s+/)[0];
            const m = /^[*+>]/.test(w) ? w[0] : undefined;
            assert.equal(String(x[key]), m ? w.slice(1) : w, `${JSON.stringify(x)}\n${why}`);
            assert.equal(x.flag, m, `${JSON.stringify(x)}\n${why}`);
        });
    }
}));

test('a sign before a number is no mark (#600 item 4 guard, review of #754)', withEngine(async (t, bridge) => {
    const s = sample('signed', ['Offset    Site      State', '+10       east      up', ' 10       west      up', ' 20       north     down']);
    const { r, out, why } = await run(bridge, [s]);
    assert.ok(r.gate1.passed, why);
    const recs = records(out('signed'));
    assert.equal(recs.length, 3, why);
    assert.ok(recs.every(x => !('flag' in x)), why);
    assert.equal(String(recs[0].offset).replace(/^\+/, ''), '10', why);
}));

// ------------------------------------------------- review 2 of #754

test('data rows with a blank last cell head no table (#557 1c guard, review 2 of #754)', withEngine(async (t, bridge) => {
    const ifs = sample('blank', ['Interface     Status    Protocol', 'Gi0/1         up        up', 'Gi0/2         down      down', 'Loopback      Up', 'Tunnel        Down']);
    await tableRight(bridge, [ifs]);
    const b = sample('blank_2', ['Interface     Status    Protocol', 'Gi0/7         up        up', 'Null          Up', 'Vlan          Down']);
    await tableRight(bridge, [ifs, b]);
}));

test('a digit-free data row in every sample, with other rows after it, heads no table (#557 1c guard, review 2 of #754)', withEngine(async (t, bridge) => {
    const a = sample('rec_1', ['Interface     Status    Protocol', 'Gi0/1         up        up', 'Loopback      Up        Up', 'Tunnel        Down      Down']);
    const b = sample('rec_2', ['Interface     Status    Protocol', 'Gi0/4         down      down', 'Loopback      Up        Up', 'Null          Down      Down']);
    await tableRight(bridge, [a, b]);
}));

test('a header over title-case values, one of them its own word, stays a header (#557 P2 guard, review 2 of #754)', withEngine(async (t, bridge) => {
    const cases = [
        [['Unit      Role      State', 'Primary   Active    Ready', 'Second    Role      Ready', 'Third     Standby   Init']],
        [['Name      Type      Status', 'Eth       Type      Up', 'Vlan      Phys      Down']],
        [['Port      Mode      Status', 'Uplink    Mode      Active', 'Downlink  Trunk     Standby']],
        [['name      type      status', 'eth       type      up', 'vlan      phys      down']],
        [['Peer      State     Uptime', 'Core      Estab     Long', 'Edge      Idle      Brief'], ['Peer      State     Uptime', 'Hub       State     Short', 'Spoke     Estab     Long']],
    ];
    for (const texts of cases) await tableRight(bridge, texts.map((ls, k) => sample(`t${k}`, ls)));
    // A sample of the header alone, and one with a row holding a header word.
    const { r, out, why } = await run(bridge, [sample('only', ['Name      Type      State']), sample('one', ['Name      Type      State', 'Edge      Type      Down', 'Core      Phys      Up'])]);
    assert.ok(r.gate1.passed, why);
    const got = JSON.stringify(out('one'));
    assert.ok(!got.includes('"Name"') && !got.includes('"State"'), `header read as a row:\n${why}\n${got}`);
    assert.equal(records(out('one')).length, 2, why);
}));

// ------------------------------------------------- review 3 of #754

test('a header whose words are values of their own columns stays a header (#557 P2 guard, review 3 of #754)', withEngine(async (t, bridge) => {
    const cases = [
        [['Role      Read      Write     Delete', 'Admin     Read      Write     Delete', 'Operator  Read      Write     None', 'Guest     Read      None      None']],
        [['Role      Read      Write', 'Admin     Read      Write', 'Operator  Read      None', 'Guest     Read      None']],
        [['Role      Read      Write     Delete', 'Admin     Read      Write     Delete', 'Guest     Read      None      None'], ['Role      Read      Write     Delete', 'Operator  Read      Write     None', 'Auditor   Read      None      None']],
        [['Feature   Enabled   Licensed', 'Bgp       Enabled   Licensed', 'Ospf      Disabled  Licensed']],
        [['Service   Enabled   Running', 'Ssh       Enabled   Running', 'Telnet    Disabled  Stopped']],
        [['Port      Mode      Status', 'Uplink    Mode      Status', 'Spare     Access    Down']],
        [['Name      State     Mode', 'Eth       State     Mode', 'Wan       Up        Auto']],
        [['name      read      write', 'admin     read      write', 'guest     read      none']],
    ];
    for (const texts of cases) await tableRight(bridge, texts.map((ls, k) => sample(`r${k}`, ls)));
}));
