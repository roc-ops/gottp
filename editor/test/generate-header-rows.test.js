// Tests for rows under a header (#594): each row is read by the header's
// columns or not at all, never a column off; a sentence among the rows is
// no row; a header whose indent moves with its first column's width is
// one table. Run from the repo root:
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

/** parse runs template tpl over samples: gate 1 and each sample's output. */
async function parse(bridge, samples, tpl) {
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { r, fail: JSON.stringify(r.gate1.failures) + '\n' + tpl };
}

/** rows is every record of an output's list groups, in order. */
function rows(output) {
    const out = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            if (Object.values(x).every(v => v === null || typeof v !== 'object')) out.push(x);
            else Object.values(x).forEach(walk);
        }
    };
    walk(output);
    return out;
}

const PORTS_A = [
    'Port      Name               Status       Vlan       Duplex  Speed Type',
    'Gi1/0/1                      notconnect   1            auto   auto 10/100/1000BaseTX',
    'Gi1/0/2   uplink-a           connected    8          a-full a-1000 10/100/1000BaseTX',
    'Gi1/0/3   lab bench one      notconnect   1            auto   auto 10/100/1000BaseTX',
    'Gi1/0/4   printer            connected    1          a-full  a-100 10/100/1000BaseTX',
    'Gi1/0/5   Spaced Example     connected    trunk      a-full a-1000 1000BaseSX SFP',
    'Gi1/0/6   camera             connected    20         a-full  a-100 10/100/1000BaseTX',
    'Po1       bundle             connected    trunk      a-full a-1000',
    '',
].join('\n');
const PORTS_B = [
    'Port         Name               Status       Vlan       Duplex  Speed Type',
    'Te1/0/1      Device 1           connected    123        a-full a-1000 10/100/1000BaseTX SFP',
    'Te1/0/2      Device 2           disabled     456          auto   auto 10/100/1000BaseTX SFP',
    'Te1/0/9                         monitoring   1            full    10G SFP-10GBase-SR',
    'Te1/0/17     Device 5           connected    345          full    10G SFP-10GBase-SR',
    'Te1/0/28     Device 6           notconnect   123          auto   auto 10/100/1000BaseTX SFP',
    '',
].join('\n');

// Each row as the header's columns read it.
const WANT = {
    'Gi1/0/1': { status: 'notconnect', vlan: '1', duplex: 'auto', speed: 'auto', type: '10/100/1000BaseTX' },
    'Gi1/0/3': { name: 'lab bench one', status: 'notconnect', vlan: '1', duplex: 'auto', speed: 'auto', type: '10/100/1000BaseTX' },
    'Po1': { name: 'bundle', status: 'connected', vlan: 'trunk', duplex: 'a-full', speed: 'a-1000' },
    'Te1/0/1': { name: 'Device 1', status: 'connected', vlan: '123', duplex: 'a-full', speed: 'a-1000', type: '10/100/1000BaseTX SFP' },
    'Te1/0/9': { status: 'monitoring', vlan: '1', duplex: 'full', speed: '10G', type: 'SFP-10GBase-SR' },
    'Te1/0/17': { name: 'Device 5', status: 'connected', vlan: '345', duplex: 'full', speed: '10G', type: 'SFP-10GBase-SR' },
};

/** checkPorts asserts each row of WANT that a record holds is read by the header's columns, never a column off. */
function checkPorts(recs, fail) {
    Object.entries(WANT).forEach(([port, want]) => {
        const got = recs.filter(x => x.port === port);
        assert.equal(got.length, 1, `one record for ${port}\n${fail}`);
        const { port: _, ...rest } = got[0];
        assert.deepEqual(rest, want, `${port} read by the header's columns\n${fail}`);
    });
}

test('a row with an empty cell under a header is read by its own columns, not one column off (#594)', withEngine(async (t, bridge) => {
    const samples = [{ name: 'ports-a', text: PORTS_A }, { name: 'ports-b', text: PORTS_B }];
    const tpl = gc.heuristicTemplate(samples);
    const { r, fail } = await parse(bridge, samples, tpl);
    checkPorts(r.samples.flatMap(s => rows(s.output)), fail);
    // "Po1  bundle  connected  trunk  a-full  a-1000" opens no sample, so
    // the samples read it right; the line with no Name reads it a column
    // off ("status=bundle, vlan=connected"), and wins it as an unseen
    // sample's first row (#829 item 4): its row stays in doubt, and
    // gate 1 fails.
    assert.equal(r.gate1.passed, false, fail);
    const doubt = r.gate1.failures.filter(f => f.rule === 'position-doubt');
    assert.ok(doubt.some(f => f.sample === 'ports-a' && f.lines.includes(8)), fail);
    assert.deepEqual([...new Set(r.gate1.failures.map(f => f.rule))], ['position-doubt'], fail);
}));

test('a row with an empty cell is read the same whether or not it opens a sample the template never saw (#594, #520 follow-up)', withEngine(async (t, bridge) => {
    // TTP keeps, of two lines of a group that match a row, the last when
    // the row opens the sample (no record open yet) and the first after.
    // So each row with an empty Name is moved to the top of an unseen
    // sample, and to its end: the kinds of its columns (no number in
    // Status) keep the line with a Name from reading it either way.
    // (Not every row: "Po1  bundle  connected  trunk  a-full  a-1000"
    // opening a sample is read by the line with no Name, a column off; so
    // gate 1 holds Po1's row in doubt, #829 item 4.)
    const tpl = gc.heuristicTemplate([{ name: 'ports-a', text: PORTS_A }, { name: 'ports-b', text: PORTS_B }]);
    const lines = (PORTS_A + PORTS_B).split('\n').filter(l => l.trim() && !l.startsWith('Port'));
    const header = PORTS_A.split('\n')[0];
    for (const row of lines) {
        const port = row.split(/\s+/)[0];
        if (!WANT[port] || 'name' in WANT[port]) continue;
        // (Rows of sample b sit under its own header's columns.)
        const head = PORTS_B.includes(row) ? PORTS_B.split('\n')[0] : header;
        const others = lines.filter(l => l !== row && (PORTS_B.includes(l) === PORTS_B.includes(row)));
        for (const text of [[head, row, ...others], [head, ...others, row]]) {
            const samples = [{ name: 'unseen', text: text.join('\n') + '\n' }];
            const { r, fail } = await parse(bridge, samples, tpl);
            const got = rows(r.samples[0].output).filter(x => x.port === port);
            assert.equal(got.length, 1, `one record for ${port}\n${text.join('\n')}\n${fail}`);
            const { port: _, ...rest } = got[0];
            assert.deepEqual(rest, WANT[port], `${port} where it stands\n${text.join('\n')}\n${fail}`);
        }
    }
}));

const BFD = [
    'IPv4 Sessions',
    'NeighAddr                              LD/RD         RH/RS     State     Int',
    '192.0.2.2                               3/8          Up        Up        Gi0/1.10',
    'Session state is UP and using echo function with 50 ms interval.',
    'Session Host: Software',
    'OurAddr: 192.0.2.1',
    '',
    'IPv4 Sessions',
    'NeighAddr                              LD/RD         RH/RS     State     Int',
    '192.0.2.12                              4/4          Up        Up        Gi0/1.12',
    'Session state is UP and using echo function with 999 ms interval.',
    'Session Host: Software',
    'OurAddr: 192.0.2.11',
    '',
].join('\n');

for (const [what, text] of [
    ['repeated header blocks', BFD],
    ['one header block', BFD.split('\n').slice(1, 4).join('\n') + '\n'],
    ['two rows', BFD.split('\n').slice(1, 3).concat('192.0.2.3                               4/9          Up        Up        Gi0/1.11', BFD.split('\n')[3]).join('\n') + '\n'],
]) {
    test(`a sentence under a table's rows is no row of it: ${what} (#594)`, withEngine(async (t, bridge) => {
        const samples = [{ name: 'bfd', text }];
        const tpl = gc.heuristicTemplate(samples);
        const { r, fail } = await parse(bridge, samples, tpl);
        assert.equal(r.gate1.passed, true, fail);
        const recs = rows(r.samples[0].output);
        const neigh = recs.filter(x => 'neighaddr' in x);
        assert.ok(neigh.length >= 1, fail);
        neigh.forEach(x => assert.match(String(x.neighaddr), /^192\.0\.2\.\d+$/, fail));
        assert.ok(recs.some(x => Object.values(x).includes(50)), `the sentence's value is read on its own line\n${fail}`);
    }));
}

test('a sentence is a row only when it lines up as one: a table\'s lowercase description stays a cell (#594)', withEngine(async (t, bridge) => {
    const text = [
        'Interface   Status  Protocol  Description',
        'Et1         up      up        link to core switch one',
        'Et2         down    down      spare port in rack two',
        'Et3         up      up        uplink',
        '',
    ].join('\n');
    const samples = [{ name: 'desc', text }];
    const tpl = gc.heuristicTemplate(samples);
    const { r, fail } = await parse(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, fail);
    const recs = rows(r.samples[0].output);
    assert.deepEqual(recs.map(x => x.description), ['link to core switch one', 'spare port in rack two', 'uplink'], fail);
}));

test('a header whose indent moves with its right-aligned first column is one table: a 5-digit PID row keeps its names (#594)', withEngine(async (t, bridge) => {
    const samples = [
        { name: 'top-1', text: ['  PID USER      PR  NI  VIRT  RES S  %CPU COMMAND', '    1 root      20   0  8608 5920 S   0.0 systemd', '    2 root      20   0     0    0 S   0.0 kthreadd', '  145 daemon    20   0  2048  512 S   0.0 crond', ''].join('\n') },
        { name: 'top-2', text: [' PID USER   PR NI  VIRT  RES S %CPU COMMAND', ' 3067 root   20  0 968336 5421 S  6.2 fapd', '29080 root   20  0 829692 2220 S  6.2 agentd', '  1 root   20  0  6512  5176 S  0.0 systemd', ''].join('\n') },
        { name: 'top-3', text: ['  PID USER      PR  NI    VIRT    RES S  %CPU COMMAND', '31753 opsuser   20   0    9956   5356 R   0.0 top', '    1 root      20   0   15096   8404 S   0.0 systemd', ''].join('\n') },
    ];
    const tpl = gc.heuristicTemplate(samples);
    const { r, fail } = await parse(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, fail);
    const groups = [...tpl.matchAll(/<group name="([^"]+)">/g)].map(m => m[1]);
    assert.deepEqual(groups, ['pids*'], fail);
    const recs = r.samples.flatMap(s => rows(s.output));
    assert.deepEqual(recs.find(x => x.pid === 3067), { pid: 3067, user: 'root', pr: 20, ni: 0, virt: 968336, res: 5421, s: 'S', cpu: 6.2, command: 'fapd' }, fail);
    assert.deepEqual(recs.find(x => x.pid === 31753), { pid: 31753, user: 'opsuser', pr: 20, ni: 0, virt: 9956, res: 5356, s: 'R', cpu: 0, command: 'top' }, fail);
}));

test('a row whose long first cell pushes its columns together stays a row of the table, not a sentence (#594 review)', withEngine(async (t, bridge) => {
    const text = [
        'Port         Type    Description',
        'Et1/1        copper  uplink',
        'Et1/2        fiber   spare',
        'Port-channel200 copper trunk to the edge router in hall two',
        'Et1/3        copper  camera',
        '',
    ].join('\n');
    const samples = [{ name: 'long-port', text }];
    const tpl = gc.heuristicTemplate(samples);
    const { r, fail } = await parse(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, fail);
    const recs = rows(r.samples[0].output);
    assert.deepEqual(recs.map(x => x.port), ['Et1/1', 'Et1/2', 'Port-channel200', 'Et1/3'], fail);
    assert.deepEqual(recs.find(x => x.port === 'Port-channel200'), { port: 'Port-channel200', type: 'copper', description: 'trunk to the edge router in hall two' }, fail);
}));

test('a line whose first cell looks like the column\'s others is not read as a sentence, though it reads as words (#594 review)', withEngine(async (t, bridge) => {
    // (Not read as a sentence, no field is named from its words. As on
    // the base, it is left out of the table's rows: a line of no digit
    // under a header is text; see the PR's follow-ups.)
    const text = [
        'Name         State   Note',
        'alpha        up      primary',
        'bravo        down    spare',
        'charlie-long-name up and waiting for the peer in hall two',
        'delta        up      backup',
        '',
    ].join('\n');
    const samples = [{ name: 'long-name', text }];
    const tpl = gc.heuristicTemplate(samples);
    const { r, fail } = await parse(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, fail);
    const recs = rows(r.samples[0].output);
    assert.deepEqual(recs.map(x => x.name), ['alpha', 'bravo', 'delta'], fail);
    recs.forEach(x => assert.deepEqual(Object.keys(x).sort(), ['name', 'note', 'state'], fail));
}));

test('two tables with the same first word and word count at different indents stay two tables when their words differ (#594 review)', withEngine(async (t, bridge) => {
    const text = [
        '  ID  Name    Count',
        '   7  north      30',
        ' 340  south      40',
        '',
        'Owners:',
        '    ID  Owner  Region',
        '    k9  dana   east',
        '    m4  erin   west',
        '',
    ].join('\n');
    const samples = [{ name: 'two-tables', text }];
    const tpl = gc.heuristicTemplate(samples);
    const { r, fail } = await parse(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, fail);
    const recs = rows(r.samples[0].output);
    assert.deepEqual(recs.find(x => x.id === 'k9'), { id: 'k9', owner: 'dana', region: 'east' }, fail);
    assert.ok(!recs.some(x => 'count' in x && !/^\d+$/.test(String(x.count))), `no owner row read as a count\n${fail}`);
}));
