// Header rows Generate's heuristic must never read as data, and values it
// must never read under the wrong name (#825, #878): "|" headers of numbers
// that aren't bare ("1G", "1/1"), negative or stacked; the guard column
// against a negative row; a two-column key/value block left as rows; a
// mark glued to a value that isn't the first; and a table built without checking
// (the simulation budget ran out) whose lines read each other's rows.
// Each case has an unseen sample: its rows are read right, or left
// unmatched (loud), never read with a wrong value.
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented.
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
const check = (bridge, samples, tpl) => gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });

/** records flattens an output into its records (objects of scalar values, as strings). */
function records(x, out = []) {
    if (Array.isArray(x)) x.forEach(y => records(y, out));
    else if (x && typeof x === 'object') {
        const own = Object.fromEntries(Object.entries(x).filter(([, v]) => v === null || typeof v !== 'object').map(([k, v]) => [k, String(v)]));
        if (Object.keys(own).length) out.push(own);
        Object.values(x).forEach(v => v && typeof v === 'object' && records(v, out));
    }
    return out;
}

/** parse reads text with tpl: its records, and the non-blank lines no line matched (1-based). */
async function parse(bridge, tpl, text) {
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    const blank = text.split('\n').map(l => l.trim() === '');
    const unmatched = p.sourceMap.Inputs.Default_Input.Lines
        .filter(L => !blank[L.LineNumber] && !(L.Matches || []).length).map(L => L.LineNumber + 1);
    return { data: p.data, recs: records(p.data), unmatched };
}

const sorted = rs => rs.map(r => JSON.stringify(Object.keys(r).sort().map(k => [k, r[k]]))).sort();

/**
 * expectRead: gate 1 passes on the samples and their records are exactly
 * want (each an object of name → value); no header cell is a value.
 */
async function expectRead(bridge, samples, want, headerCells) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const outs = r.samples.map(s => s.output);
    const msg = JSON.stringify(outs) + '\n' + tpl;
    const vals = records(outs).flatMap(x => Object.values(x));
    headerCells.forEach(h => assert.ok(!vals.includes(h), `header cell ${h} read as a value\n${msg}`));
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + msg);
    assert.deepEqual(sorted(records(outs)), sorted(want), msg);
    return tpl;
}

/**
 * expectUnseen: tpl reads text's rows (want, by line: the 1-based line
 * number → its record) each exactly right, or leaves its line unmatched;
 * nothing else is a record, and no header cell is a value.
 */
async function expectUnseen(bridge, tpl, lines, want, headerCells = []) {
    const { recs, unmatched } = await parse(bridge, tpl, lines.join('\n') + '\n');
    const msg = JSON.stringify(recs) + ' unmatched ' + JSON.stringify(unmatched) + '\n' + tpl;
    const vals = recs.flatMap(x => Object.values(x));
    headerCells.forEach(h => assert.ok(!vals.includes(h), `header cell ${h} read as a value\n${msg}`));
    const wanted = new Set(Object.values(want).map(r => sorted([r])[0]));
    recs.forEach(r => assert.ok(wanted.has(sorted([r])[0]), `record ${JSON.stringify(r)} is no row's\n${msg}`));
    const got = new Set(recs.map(r => sorted([r])[0]));
    Object.entries(want).forEach(([n, r]) => assert.ok(got.has(sorted([r])[0]) || unmatched.includes(Number(n)), `line ${n} neither read right nor unmatched\n${msg}`));
    return { recs, unmatched };
}

const F = (n, w = 7) => '+' + Array(n).fill('-'.repeat(w)).join('+') + '+';
const R = cells => '| ' + cells.map(c => String(c).padEnd(6)).join('| ') + '|';

// ------------------------------------------------ #825 item 1: numbered headers rule 819 didn't cover

for (const [what, head, names] of [
    ['speeds ("1G")', ['1G', '10G'], ['n_1g', 'n_10g']],
    ['slots ("1/1")', ['1/1', '1/2'], ['n_1_1', 'n_1_2']],
]) {
    test(`#825.1: a framed header of ${what} is the header, never a row`, withEngine(async (t, bridge) => {
        const samples = [sample('s', [F(2), R(head), F(2), R(['up', 'dn']), R(['dn', 'up']), F(2)])];
        const rec = (a, b) => ({ [names[0]]: a, [names[1]]: b });
        const tpl = await expectRead(bridge, samples, [rec('up', 'dn'), rec('dn', 'up')], head);
        await expectUnseen(bridge, tpl, [F(2), R(head), F(2), R(['dn', 'dn']), R(['up', 'up']), F(2)], { 4: rec('dn', 'dn'), 5: rec('up', 'up') }, head);
    }));
}

test('#825.1: a framed header of negative numbers is the header; "-1" names another column than "1"', withEngine(async (t, bridge) => {
    const head = ['-1', '-2'];
    const samples = [sample('s', [F(2), R(head), F(2), R(['up', 'dn']), R(['dn', 'up']), F(2)])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const recs = records(r.samples.map(s => s.output));
    const msg = JSON.stringify(recs) + '\n' + tpl;
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + msg);
    assert.equal(recs.length, 2, msg);
    recs.forEach(x => assert.deepEqual(Object.values(x).sort(), ['dn', 'up'], msg));
    const keys = Object.keys(recs[0]);
    // (Not n_1 / n_2, the names "| 1 | 2 |" gives.)
    keys.forEach(k => assert.ok(!['n_1', 'n_2'].includes(k), msg));
    const [a, b] = keys;
    // A row of negative numbers, a reprinted header or not, is left unmatched.
    await expectUnseen(bridge, tpl, [F(2), R(head), F(2), R(['up', 'dn']), R(['-3', '-4']), R(['-1', '-2']), F(2)], { 4: { [a]: 'up', [b]: 'dn' } }, head);
}));

test('#825.1: a stacked header of numbers is the header, both rows', withEngine(async (t, bridge) => {
    const top = ['1', '2'];
    const second = ['3', '4'];
    const samples = [sample('s', [F(2), R(top), R(second), F(2), R(['up', 'dn']), R(['dn', 'up']), F(2)])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const recs = records(r.samples.map(s => s.output));
    const msg = JSON.stringify(recs) + '\n' + tpl;
    const vals = recs.flatMap(x => Object.values(x));
    ['1', '2', '3', '4'].forEach(h => assert.ok(!vals.includes(h), `header cell ${h} read as a value\n${msg}`));
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + msg);
    assert.equal(recs.length, 2, msg);
    const [a, b] = Object.keys(recs[0]);
    await expectUnseen(bridge, tpl, [F(2), R(top), R(second), F(2), R(['dn', 'dn']), R(['5', '6']), F(2)], { 5: { [a]: 'dn', [b]: 'dn' } }, ['1', '2', '3', '4']);
}));

// ------------------------------------------------ #825 item 2: the guard column and a leading "-"

test('#825.2: under "| 1 | 2 |", a row "| -3 | -4 |" is left unmatched, never read as data', withEngine(async (t, bridge) => {
    const head = ['1', '2'];
    const samples = [sample('s', [F(2), R(head), F(2), R(['up', 'dn']), R(['dn', 'up']), F(2)])];
    const tpl = await expectRead(bridge, samples, [{ n_1: 'up', n_2: 'dn' }, { n_1: 'dn', n_2: 'up' }], head);
    const { unmatched } = await expectUnseen(bridge, tpl, [F(2), R(head), F(2), R(['up', 'up']), R(['-3', '-4']), R(['+5', '6']), F(2)], { 4: { n_1: 'up', n_2: 'up' } }, head);
    assert.ok(unmatched.includes(5) && unmatched.includes(6), JSON.stringify(unmatched) + '\n' + tpl);
}));

test('#825.2: the guard column reads a lone "-" placeholder, as before; only a signed number is left unmatched', withEngine(async (t, bridge) => {
    const head = ['1', '2', '3'];
    const rec = (a, b, c) => ({ n_1: a, n_2: b, n_3: c });
    const samples = [sample('s', [F(3), R(head), F(3), R(['up', '-', 'dn']), R(['-', 'dn', 'up']), R(['dn', 'up', '-']), F(3)])];
    const tpl = await expectRead(bridge, samples, [rec('up', '-', 'dn'), rec('-', 'dn', 'up'), rec('dn', 'up', '-')], head);
    await expectUnseen(bridge, tpl, [F(3), R(head), F(3), R(['up', 'up', '-']), R(['-', 'dn', '-']), F(3)], { 4: rec('up', 'up', '-'), 5: rec('-', 'dn', '-') }, head);
}));

test('#825.2: a "-" placeholder under a guard column seen only with words is read; "-3" is left unmatched', withEngine(async (t, bridge) => {
    const head = ['1', '2', '3'];
    const rec = (a, b, c) => ({ n_1: a, n_2: b, n_3: c });
    const samples = [sample('s', [F(3), R(head), F(3), R(['up', '5', 'dn']), R(['dn', '6', 'up']), F(3)])];
    const tpl = await expectRead(bridge, samples, [rec('up', '5', 'dn'), rec('dn', '6', 'up')], head);
    const { recs, unmatched } = await expectUnseen(bridge, tpl, [F(3), R(head), F(3), R(['-', '7', '-']), R(['up', '8', 'dn']), R(['-3', '9', '-4']), F(3)],
        { 4: rec('-', '7', '-'), 5: rec('up', '8', 'dn'), 6: rec('-3', '9', '-4') }, head);
    assert.ok(recs.some(x => x.n_2 === '7'), JSON.stringify(recs) + '\n' + tpl);
    assert.ok(unmatched.includes(6), JSON.stringify(unmatched) + '\n' + tpl);
}));

test('#825.2 (kept): under "| -1 | 0 |", words of only digits and dots (1.2.3, an IPv4 address) are left unmatched; "N/A" and "+x" are read', withEngine(async (t, bridge) => {
    const head = ['-1', '0'];
    const rec = (a, b) => ({ minus_1: a, n_0: b });
    const samples = [sample('s', [F(2), R(head), F(2), R(['up', '5']), R(['dn', '6']), F(2)])];
    const tpl = await expectRead(bridge, samples, [rec('up', '5'), rec('dn', '6')], head);
    const { recs, unmatched } = await expectUnseen(bridge, tpl, [F(2), R(head), F(2), R(['N/A', '7']), R(['+x', '8']), R(['1.2.3', '9']), R(['10.0.0.1', '3']), F(2)],
        { 4: rec('N/A', '7'), 5: rec('+x', '8'), 6: rec('1.2.3', '9'), 7: rec('10.0.0.1', '3') }, head);
    assert.ok(recs.some(x => x.n_0 === '7') && recs.some(x => x.n_0 === '8'), JSON.stringify(recs) + '\n' + tpl);
    assert.ok(unmatched.includes(6) && unmatched.includes(7), JSON.stringify(unmatched) + '\n' + tpl);
}));

// ------------------------------------------------ #825 item 3: kept as documented

test('#825.3 (kept): an unseen row the same as the numbered header is ignored as a reprinted header', withEngine(async (t, bridge) => {
    const head = ['1', '2', '3'];
    const samples = [sample('s', [F(3), R(head), F(3), R(['up', 'dn', 'up']), R(['dn', 'up', 'up']), F(3)])];
    const tpl = gc.heuristicTemplate(samples);
    const { recs } = await parse(bridge, tpl, [F(3), R(head), F(3), R(['up', 'dn', 'up']), R(head), F(3)].join('\n') + '\n');
    // (A template line can't tell it from a reprinted header: never read
    // as a row of 1, 2, 3.)
    assert.deepEqual(recs, [{ n_1: 'up', n_2: 'dn', n_3: 'up' }], tpl);
}));

// ------------------------------------------------ #878 item 3: a two-column unframed "|" header

test('#825.1 (kept): a framed row with a unit and an empty cell over a rule is a row, never a numbered header', withEngine(async (t, bridge) => {
    // (A row like "| Memory Total | 2G | |" between frames, over a
    // "|---|" rule, reads as before: a header of numbers has no empty
    // cell.)
    const samples = [sample('s', [
        '==========================================',
        '| Memory report       | Total | Free  |',
        '==========================================',
        '| Memory Total        | 2G    |       |',
        '|---------------------|-------|-------|',
        '| Shared Pool         | 31M   | 27M   |',
        '| Core Pool           | 2M    | 1M    |',
        '==========================================',
    ])];
    await expectRead(bridge, samples, [
        { col1: 'Memory Total', col2: '2G' },
        { col1: 'Shared Pool', col2: '31M', col3: '27M' },
        { col1: 'Core Pool', col2: '2M', col3: '1M' },
    ], ['Memory report', 'Total', 'Free']);
}));

// (A two-column unframed "|" header can't be told by position from a
// key/value block's first row, review of #899: each stays rows, as
// before; #878 item 3 is left for a follow-up.)
for (const [what, rows, unseen] of [
    ['"| Hostname | Core |"', [['Hostname', 'Core'], ['uptime', '5d'], ['version', '15.2']], [['Hostname', 'Edge'], ['uptime', '9d'], ['version', '16.1']]],
    ['"| Status | Up |"', [['Status', 'Up'], ['mtu', '1500'], ['duplex', 'full'], ['speed', '1000']], [['Status', 'Down'], ['mtu', '9000'], ['duplex', 'half'], ['speed', '100']]],
]) {
    test(`#878.3 (kept): a two-column key/value block whose first row is ${what} reads every row, its first too`, withEngine(async (t, bridge) => {
        const line = cs => '| ' + cs.join(' | ') + ' |';
        const rec = ([a, b]) => ({ col1: a, col2: b });
        const samples = [sample('s', rows.map(line))];
        const tpl = await expectRead(bridge, samples, rows.map(rec), []);
        await expectUnseen(bridge, tpl, unseen.map(line), Object.fromEntries(unseen.map((r, k) => [k + 1, rec(r)])));
    }));
}

test('#878.3 (kept): a two-column key/value block of capitalised keys never reads its first row as a header', withEngine(async (t, bridge) => {
    const line = cs => '| ' + cs.join(' | ') + ' |';
    const samples = [sample('s', [['Vendor', 'Cisco'], ['OS', 'IOS-XE'], ['HW', 'C9300'], ['SN', 'FOC1234X']].map(line))];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const recs = records(r.samples.map(s => s.output));
    // (Never "vendor" = "OS" and the like: the first row is no header.)
    assert.ok(!recs.some(x => Object.keys(x).some(k => /vendor|cisco/i.test(k))), JSON.stringify(recs) + '\n' + tpl);
    const { recs: un } = await parse(bridge, tpl, [['Vendor', 'Arista'], ['OS', 'EOS']].map(line).join('\n') + '\n');
    assert.ok(!un.some(x => Object.keys(x).some(k => /vendor|arista/i.test(k))), JSON.stringify(un) + '\n' + tpl);
}));

test('#878.3 (kept): a two-column block whose first row is a row like the rest stays rows', withEngine(async (t, bridge) => {
    const samples = [sample('s', ['| Alpha | 10 |', '| Beta  | 20 |', '| Gamma | 30 |'])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const recs = records(r.samples.map(s => s.output));
    assert.equal(r.gate1.passed, true, tpl);
    assert.ok(recs.flatMap(x => Object.values(x)).includes('Alpha'), JSON.stringify(recs) + '\n' + tpl);
}));

// ------------------------------------------------ #878 item 1: a mark glued to a value that isn't the first

// (A mark glued to a later value stays on it, as before, review of #899:
// a line with no mark reads the marked row too, TTP reading any run of
// spaces as one gap, so a flag field gave each marked row twice. Left
// for a follow-up.)
for (const [what, lines, want, unseen, unseenWant] of [
    ['under a header, in a middle column',
        ['Port     Status   Vlan', 'Gi0/1   *up       10', 'Gi0/2    down     20', 'Gi0/3    up       30'],
        [['Gi0/1', '*up', '10'], ['Gi0/2', 'down', '20'], ['Gi0/3', 'up', '30']],
        ['Port     Status   Vlan', 'Gi0/4   *down     40', 'Gi0/5    up       50'], { 2: ['Gi0/4', '*down', '40'], 3: ['Gi0/5', 'up', '50'] }],
    ['in the last column, under numbers',
        ['Duplex   Speed', '-63     *uplink', '-86      spare', '-87      lab_core', '-8      *srv', '-97      lab_core'],
        [['-63', '*uplink'], ['-86', 'spare'], ['-87', 'lab_core'], ['-8', '*srv'], ['-97', 'lab_core']],
        ['Duplex   Speed', '-11     *core', '-12      x'], { 2: ['-11', '*core'], 3: ['-12', 'x'] }],
    ['in a right-aligned column, where its header starts',
        ['Port   Ref  Vlan', 'Gi0/1  #12  10', 'Gi0/2   34  20', 'Gi0/3   56  30'],
        [['Gi0/1', '#12', '10'], ['Gi0/2', '34', '20'], ['Gi0/3', '56', '30']],
        ['Port   Ref  Vlan', 'Gi0/4  #78  40', 'Gi0/5  123  50'], { 2: ['Gi0/4', '#78', '40'], 3: ['Gi0/5', '123', '50'] }],
]) {
    test(`#878.1 (kept): a mark glued to a later value ${what} stays on the value, each row read once`, withEngine(async (t, bridge) => {
        const names = lines[0].trim().split(/\s+/).map(h => h.toLowerCase());
        const rec = vs => Object.fromEntries(vs.map((v, k) => [names[k], v]));
        const tpl = await expectRead(bridge, [sample('s', lines)], want.map(rec), []);
        await expectUnseen(bridge, tpl, unseen, Object.fromEntries(Object.entries(unseenWant).map(([n, vs]) => [n, rec(vs)])));
    }));
}

test('#878.1 (kept): a sparse table with a mark glued to a later value passes gate 1 and reads as before', withEngine(async (t, bridge) => {
    const H = 'Port     Status   Vlan  Desc';
    const samples = [sample('s', [H, 'Gi0/1    *up      10    uplink', 'Gi0/2     down    20    srv', 'Gi0/3             30    spare', 'Gi0/4     up            lab'])];
    const tpl = await expectRead(bridge, samples, [
        { port: 'Gi0/1', status: '*up', vlan: '10', desc: 'uplink' },
        { port: 'Gi0/2', status: 'down', vlan: '20', desc: 'srv' },
        { port: 'Gi0/3', vlan: '30', desc: 'spare' },
        { port: 'Gi0/4', status: 'up', desc: 'lab' },
    ], []);
    await expectUnseen(bridge, tpl, [H, 'Gi0/5    *up            core', 'Gi0/6             60    x', 'Gi0/8   *down     80    y'], {
        2: { port: 'Gi0/5', status: '*up', desc: 'core' },
        3: { port: 'Gi0/6', vlan: '60', desc: 'x' },
        4: { port: 'Gi0/8', status: '*down', vlan: '80', desc: 'y' },
    });
}));

test('#878.1: a mark glued to the first value of a header-less table is its own field', withEngine(async (t, bridge) => {
    const samples = [sample('s', ['*Gi0/1  up    10', ' Gi0/2  down  20', ' Gi0/3  up    30'])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const recs = records(r.samples.map(s => s.output));
    const msg = JSON.stringify(recs) + '\n' + tpl;
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + msg);
    const vals = recs.flatMap(x => Object.values(x));
    assert.ok(!vals.includes('*Gi0/1') && vals.includes('Gi0/1') && vals.includes('*'), msg);
    const k1 = Object.keys(recs[0]).find(k => recs.some(x => x[k] === 'Gi0/1'));
    const flag = Object.keys(recs.find(x => Object.values(x).includes('*'))).find(k => recs.some(x => x[k] === '*'));
    const kOf = v => Object.keys(recs[0]).find(k => recs.some(x => x[k] === v));
    const [ks, kv] = [kOf('up'), kOf('10')];
    await expectUnseen(bridge, tpl, ['*Gi0/4  down  40', ' Gi0/5  up    50'], {
        1: { [k1]: 'Gi0/4', [flag]: '*', [ks]: 'down', [kv]: '40' },
        2: { [k1]: 'Gi0/5', [ks]: 'up', [kv]: '50' },
    });
}));

test('#878.1 (kept): a mark where its column starts, as plain rows start, is the cell\'s own text', withEngine(async (t, bridge) => {
    // (Positions only: "*up" starts where "down" and "up" do, so the
    // mark is part of the cell, never told apart by its text.)
    const samples = [sample('s', ['Port     Status   Vlan', 'Gi0/1    *up      10', 'Gi0/2    down     20', 'Gi0/3    up       30'])];
    await expectRead(bridge, samples, [
        { port: 'Gi0/1', status: '*up', vlan: '10' },
        { port: 'Gi0/2', status: 'down', vlan: '20' },
        { port: 'Gi0/3', status: 'up', vlan: '30' },
    ], ['Port', 'Status', 'Vlan']);
}));

test('#878.1 (kept): in a header-less table a mark glued to a later value is the cell\'s own text', withEngine(async (t, bridge) => {
    // (No header places the column, "cmp r0, #0": the mark stays on
    // its value, as before.)
    const samples = [sample('s', ['Gi0/1    up      *10', 'Gi0/2    down     20', 'Gi0/3    up       30'])];
    await expectRead(bridge, samples, [
        { interface: 'Gi0/1', col2: 'up', col3: '*10' },
        { interface: 'Gi0/2', col2: 'down', col3: '20' },
        { interface: 'Gi0/3', col2: 'up', col3: '30' },
    ], []);
}));

test('#878.1 (kept): a mark before the first value under a header stays its own field (#754)', withEngine(async (t, bridge) => {
    const samples = [sample('s', ['  Port     Status   Vlan', ' *Gi0/1    up       10', '  Gi0/2    down     20'])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    const recs = records(r.samples.map(s => s.output));
    assert.equal(r.gate1.passed, true, tpl);
    assert.deepEqual(recs.map(x => x.port).sort(), ['Gi0/1', 'Gi0/2'], JSON.stringify(recs) + '\n' + tpl);
}));

// ------------------------------------------------ #878 item 2: lines that read each other's rows, kept together

test('#878.2: a sparse table built without checking (budget out) whose lines read each other\'s rows fails gate 1', withEngine(async (t, bridge) => {
    const HDR = 'NAME  RX-PKTS  TX-PKTS  STATE';
    const samples = [sample('a', [HDR, 'eth0  12                up', 'eth1           9        down', 'eth2  13                up', 'eth3           11       down'])];
    for (const simBudget of [0, 225]) {
        const tpl = gc.heuristicTemplate(samples, { simBudget, explain: true });
        assert.match(tpl, /built without checking/, tpl);
        const r = await check(bridge, samples, tpl);
        const recs = records(r.samples.map(s => s.output));
        const wrong = recs.some(x => (x.name === 'eth0' && x.tx_pkts !== undefined) || (x.name === 'eth1' && x.rx_pkts !== undefined));
        // (Its lines read "eth0 12" as tx_pkts: never with gate 1 passing.)
        if (wrong) assert.equal(r.gate1.passed, false, JSON.stringify(recs) + '\n' + tpl);
        assert.ok(r.gate1.passed === false || !wrong, tpl);
    }
    // With the budget, it is pinned and reads right, as before.
    await expectRead(bridge, samples, [
        { name: 'eth0', rx_pkts: '12', state: 'up' },
        { name: 'eth1', tx_pkts: '9', state: 'down' },
        { name: 'eth2', rx_pkts: '13', state: 'up' },
        { name: 'eth3', tx_pkts: '11', state: 'down' },
    ], ['NAME']);
}));
