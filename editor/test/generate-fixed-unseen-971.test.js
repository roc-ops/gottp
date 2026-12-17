// Tests for #971 and #972: on space-only input, an unseen row of a shape
// the samples don't show (an empty last or middle cell) reads right, and a
// row flagged with a one-character mark ("*") before its first cell stays
// a record of its table, the mark an optional field. Run from the repo
// root:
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

/** parse runs template tpl over text: its records and the 1-based numbers of the non-blank lines no template line read. */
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

/** byKey is the records of recs whose field key is k, without empty fields. */
const byKey = (recs, key, k) => recs.filter(x => x[key] === k).map(x => Object.fromEntries(Object.entries(x).filter(([, v]) => v !== '' && v !== null)));

// --- #971: unseen rows of shapes the samples don't show ---

const R1 = [
    lines('Name    Status          Vlan', 'xe20         3          disabled', '1/21         7          enabled'),
    lines('Name    Status          Vlan', '0/22         7          enabled', '1/23         1          disabled'),
];

test('#971 repro 1: an unseen row with its last cell empty reads right', withEngine(async (t, bridge) => {
    const samples = named(R1);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const unseen = lines('Name    Status          Vlan', '0/24         7          enabled', '0/29         1');
    const { recs, unmatched } = await parse(bridge, tpl, unseen);
    assert.deepEqual(unmatched, [], fail);
    assert.deepEqual(byKey(recs, 'name', '0/24'), [{ name: '0/24', status: 7, vlan: 'enabled' }], fail);
    assert.deepEqual(byKey(recs, 'name', '0/29'), [{ name: '0/29', status: 1 }], fail);
    // The samples' own rows read as before.
    for (const s of R1) assert.deepEqual((await parse(bridge, tpl, s)).unmatched, [], fail);
}));

test('#971 repro 1: an unseen row with its middle cell empty reads right; a line of its first cell alone (a prompt, a count) is left unmatched, never a record', withEngine(async (t, bridge) => {
    const samples = named(R1);
    const { tpl, fail } = await check(bridge, samples);
    // (A row with only its first cell is lost, as on base: by position it
    // is a prompt such as "sw1#" or a count, #973.)
    const unseen = lines('Name    Status          Vlan', '0/30', '0/31                    enabled', '0/32         9          disabled', 'sw1#');
    const { recs, unmatched } = await parse(bridge, tpl, unseen);
    assert.deepEqual(unmatched, [2, 5], fail);
    assert.deepEqual(byKey(recs, 'name', '0/30'), [], fail);
    assert.deepEqual(byKey(recs, 'name', 'sw1#'), [], fail);
    assert.deepEqual(byKey(recs, 'name', '0/31'), [{ name: '0/31', vlan: 'enabled' }], fail);
    assert.deepEqual(byKey(recs, 'name', '0/32'), [{ name: '0/32', status: 9, vlan: 'disabled' }], fail);
}));

test('#971: an unseen row whose value sits under no header cell is left unread, never read under a neighbour', withEngine(async (t, bridge) => {
    const samples = named(R1);
    const { tpl, fail } = await check(bridge, samples);
    // "5" stands in the gap between Status and Vlan.
    const unseen = lines('Name    Status          Vlan', '0/33                 5');
    const { recs, unmatched } = await parse(bridge, tpl, unseen);
    assert.deepEqual(byKey(recs, 'name', '0/33'), [], fail);
    assert.deepEqual(unmatched, [2], fail);
}));

const R2 = lines('MTU             Interface     Status   Type', 'xe-0/0/22       no-shut       8        65851', 'xxxxxxe23       tx-only       4        76');

test('#971 repro 2: an unseen row with a middle cell empty reads right', withEngine(async (t, bridge) => {
    const samples = named([R2]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const unseen = lines('MTU             Interface     Status   Type', 'xe-0/0/22       no-shut       8        65851', 'xxxxGi0/31      rx-only                158');
    const { recs, unmatched } = await parse(bridge, tpl, unseen);
    assert.deepEqual(unmatched, [], fail);
    assert.deepEqual(byKey(recs, 'mtu', 'xxxxGi0/31'), [{ mtu: 'xxxxGi0/31', interface: 'rx-only', type: 158 }], fail);
    assert.deepEqual(byKey(recs, 'mtu', 'xe-0/0/22'), [{ mtu: 'xe-0/0/22', interface: 'no-shut', status: 8, type: 65851 }], fail);
}));

// A headerless second table: no header line, so no column() check can
// place an unseen row's values by position. Those shapes are #973's
// (positions alone can't be checked by the engine there); the tests keep
// what Generate does now: the row is never read under the wrong column.
const R3 = lines(
    'Cost            Type            Duplex            MTU   Speed',
    'Po6/1            511                 2             44      58',
    'e1/2            4054                 6           3479       7',
    '',
    'e31                     876             disabled           8     549',
    'Po6/32                  7881            disabled           9     1'
);

test('#971 repro 3: an unseen row of a headerless second table with a cell empty is never read under the wrong column', withEngine(async (t, bridge) => {
    const samples = named([R3]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const unseen = lines(
        'Cost            Type            Duplex            MTU   Speed',
        'Po6/1            511                 2             44      58',
        '',
        'e31                     876             disabled           8     549',
        'Po6/40                  403                             8761     6'
    );
    const { recs, unmatched } = await parse(bridge, tpl, unseen);
    assert.ok(recs.every(x => !Object.values(x).includes('Po6/40')), fail);
    assert.deepEqual(unmatched, [5], fail);
}));

test('#971 repro 3 known limit: an unseen row of a headerless second table with a cell empty reads right or fails gate 1', { todo: 'no header line to check its values by position (#973)' }, withEngine(async (t, bridge) => {
    const samples = named([R3]);
    const { tpl, r, fail } = await check(bridge, samples);
    const unseen = lines('Cost            Type            Duplex            MTU   Speed', 'Po6/1            511                 2             44      58', '', 'Po6/40                  403                             8761     6');
    const { recs } = await parse(bridge, tpl, unseen);
    assert.ok(!r.gate1.passed || recs.some(x => Object.values(x).includes('Po6/40')), fail);
}));

const R4 = lines('Flaps         Status    Type', 'Te1/0/25      full      access', 'xGi0/26       half      access');

test('#971 repro 4: the table alone reads right; an unseen row with a value under no header is left unread', withEngine(async (t, bridge) => {
    const samples = named([R4]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const unseen = lines('Flaps         Status    Type', 'Te1/0/25      full      access', 'xGi0/26       half      access', '', 'o6/24                                 4');
    const { recs, unmatched } = await parse(bridge, tpl, unseen);
    assert.deepEqual(byKey(recs, 'flaps', 'Te1/0/25'), [{ flaps: 'Te1/0/25', status: 'full', type: 'access' }], fail);
    assert.ok(recs.every(x => !Object.values(x).includes('o6/24')), fail);
    assert.deepEqual(unmatched, [5], fail);
}));

test('#971 repro 4 known limit: a headerless second table only the unseen text has is never read under the first table\'s columns', { todo: 'a full row of it is laid out like a row of the table, by position (#973)' }, withEngine(async (t, bridge) => {
    const samples = named([R4]);
    const { tpl, fail } = await check(bridge, samples);
    const unseen = lines('Flaps         Status    Type', 'Te1/0/25      full      access', '', 'xxe25           tun                  67');
    const { recs } = await parse(bridge, tpl, unseen);
    assert.deepEqual(byKey(recs, 'flaps', 'xxe25'), [], fail);
}));

// A table that already shows rows with empty cells (pinned with column()
// on base): unseen rows of the shapes it doesn't show read right too.
const SPARSE = lines('Port      Status    Speed     Vlan', 'Gi0/1     up        1000      10', 'Gi0/5     up        100', 'Gi0/3     up        10        30');

test('#971: a pinned table reads unseen rows of the shapes its samples don\'t show', withEngine(async (t, bridge) => {
    const samples = named([SPARSE]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const unseen = lines('Port      Status    Speed     Vlan', 'Gi0/7     up        1000      10', 'Gi0/8               10        30', 'Gi0/9     up', 'Gi0/10              10', 'Gi0/11    up                  40', 'Gi0/12    up        1000');
    const { recs, unmatched } = await parse(bridge, tpl, unseen);
    assert.deepEqual(unmatched, [], fail);
    assert.deepEqual(byKey(recs, 'port', 'Gi0/8'), [{ port: 'Gi0/8', speed: 10, vlan: 30 }], fail);
    assert.deepEqual(byKey(recs, 'port', 'Gi0/9'), [{ port: 'Gi0/9', status: 'up' }], fail);
    assert.deepEqual(byKey(recs, 'port', 'Gi0/10'), [{ port: 'Gi0/10', speed: 10 }], fail);
    assert.deepEqual(byKey(recs, 'port', 'Gi0/11'), [{ port: 'Gi0/11', status: 'up', vlan: 40 }], fail);
    assert.deepEqual(byKey(recs, 'port', 'Gi0/12'), [{ port: 'Gi0/12', status: 'up', speed: 1000 }], fail);
}));

// --- #972: rows flagged with a one-character mark ---

const MACS = lines(
    '   Vlan    Mac Address       Type        Ports',
    '*   10    0000.0c07.ac0a    dynamic     Gi1/0/1',
    '    20    0000.0c07.ac0b    static      Gi1/0/2',
    '    30    0000.0c07.ac0c    dynamic     Gi1/0/3'
);

test('#972: a "*"-flagged row is a record of its table, the flag an optional field', withEngine(async (t, bridge) => {
    const samples = named([MACS]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const { recs, unmatched } = await parse(bridge, tpl, MACS);
    assert.deepEqual(unmatched, [], fail);
    const rows = recs.filter(x => x.vlan !== undefined);
    assert.deepEqual(rows.map(x => [x.vlan, x.mac_address, x.type, x.ports, x.flag || '']), [
        [10, '0000.0c07.ac0a', 'dynamic', 'Gi1/0/1', '*'],
        [20, '0000.0c07.ac0b', 'static', 'Gi1/0/2', ''],
        [30, '0000.0c07.ac0c', 'dynamic', 'Gi1/0/3', ''],
    ], fail);
}));

test('#972: an unseen flagged row in a place the samples don\'t show reads right', withEngine(async (t, bridge) => {
    const samples = named([MACS]);
    const { tpl, fail } = await check(bridge, samples);
    const unseen = lines(
        '   Vlan    Mac Address       Type        Ports',
        '    40    0000.0c07.ac0d    dynamic     Gi1/0/4',
        '*   50    0000.0c07.ac0e    static      Gi1/0/5',
        '    60    0000.0c07.ac0f    dynamic     Gi1/0/6',
        '*   70    0000.0c07.ac10    static      Gi1/0/7'
    );
    const { recs, unmatched } = await parse(bridge, tpl, unseen);
    assert.deepEqual(unmatched, [], fail);
    const rows = recs.filter(x => x.vlan !== undefined);
    assert.deepEqual(rows.map(x => [x.vlan, x.ports, x.flag || '']).sort((a, b) => a[0] - b[0]), [
        [40, 'Gi1/0/4', ''],
        [50, 'Gi1/0/5', '*'],
        [60, 'Gi1/0/6', ''],
        [70, 'Gi1/0/7', '*'],
    ], fail);
}));

const PORTS = lines('  Port      Status    Vlan', '  Gi0/1     up        10', '* Gi0/2     down      20', '  Gi0/3     up        30');

test('#972: a flagged row in the middle of the samples; unseen flagged rows elsewhere read right', withEngine(async (t, bridge) => {
    const samples = named([PORTS]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const unseen = lines('  Port      Status    Vlan', '* Gi0/7     up        10', '  Gi0/8     down      20', '* Gi0/9     up        30');
    const { recs, unmatched } = await parse(bridge, tpl, unseen);
    assert.deepEqual(unmatched, [], fail);
    const rows = recs.filter(x => x.port !== undefined);
    assert.deepEqual(rows.map(x => [x.port, x.status, x.vlan, x.flag || '']).sort(), [
        ['Gi0/7', 'up', 10, '*'],
        ['Gi0/8', 'down', 20, ''],
        ['Gi0/9', 'up', 30, '*'],
    ], fail);
}));

test('#972: flagged rows across two samples read as one table', withEngine(async (t, bridge) => {
    const samples = named([PORTS, lines('  Port      Status    Vlan', '  Gi0/4     up        10', '* Gi0/5     down      20')]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    const unseen = lines('  Port      Status    Vlan', '  Gi0/7     up        10', '* Gi0/8     down      20', '  Gi0/9     up        30');
    const { recs, unmatched } = await parse(bridge, tpl, unseen);
    assert.deepEqual(unmatched, [], fail);
    const rows = recs.filter(x => x.port !== undefined);
    assert.deepEqual(rows.map(x => [x.port, x.status, x.vlan, x.flag || '']).sort(), [
        ['Gi0/7', 'up', 10, ''],
        ['Gi0/8', 'down', 20, '*'],
        ['Gi0/9', 'up', 30, ''],
    ], fail);
}));

// A table whose template as before fails gate 1 (two of its lines read one
// sample row) isn't given the flag reading: it reads its samples as before,
// marks and all, and stays loud, rather than passing gate 1 on a reading
// that loses unseen rows (fuzz, #972).
test('#972: a flagged table whose template as before is loud stays loud, read as before', withEngine(async (t, bridge) => {
    const samples = named([
        lines(
            '  Neighbor     Port      Duplex    Vlan    Status',
            '* Gi8/3        access    rx-only   connected 1048',
            '  Eth5/4       380       half      up      270'
        ),
        lines(
            '  Neighbor     Port      Duplex    Vlan    Status',
            '  Te1/28       3679      auto      lag     3957',
            '  Po4/42       notconnect down     fwd     3122',
            '  Te0/24       260       trunk     trunk   disabled',
            '* Eth3/29      1920      disabled  access  blk'
        ),
    ]);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.ok(!r.gate1.passed, fail);
    assert.doesNotMatch(tpl, /\{\{ flag/, fail);
}));

// A pinned table whose lines read rows of disjoint word counts is one
// group, its records in input order (#875). The lines of unseen row shapes
// are groups of their own after it, so the samples' records keep their
// order; only rows of a shape the samples don't show come after the rest.
test('#971: a pinned table kept one group (#875) keeps its records in input order', withEngine(async (t, bridge) => {
    const text = lines('NAME  RX-PKTS  TX-PKTS', 'gxaa       50', 'gxab       51       7', 'gxae       53');
    const { tpl, r, fail } = await check(bridge, named([text]));
    assert.ok(r.gate1.passed, fail);
    let { recs, unmatched } = await parse(bridge, tpl, text);
    assert.deepEqual(unmatched, [], fail);
    assert.deepEqual(recs.filter(x => x.name).map(x => x.name), ['gxaa', 'gxab', 'gxae'], fail);
    const ports = lines('Port      Status    Speed     Vlan', 'Gi0/1     up        1000      10', 'Gi0/5     up        100', 'Gi0/3     up        10        30');
    const c2 = await check(bridge, named([ports]));
    assert.ok(c2.r.gate1.passed, c2.fail);
    ({ recs, unmatched } = await parse(bridge, c2.tpl, ports));
    assert.deepEqual(unmatched, [], c2.fail);
    assert.deepEqual(recs.filter(x => x.port).map(x => x.port), ['Gi0/1', 'Gi0/5', 'Gi0/3'], c2.fail);
    // An unseen row of a shape the samples don't show (Vlan without
    // Speed) is read, after the rows of the shapes they show.
    const unseen = lines('Port      Status    Speed     Vlan', 'Gi0/7     up                  70', 'Gi0/8     up        100', 'Gi0/9     up        10        90');
    ({ recs, unmatched } = await parse(bridge, c2.tpl, unseen));
    assert.deepEqual(unmatched, [], c2.fail);
    assert.deepEqual(recs.filter(x => x.port).map(x => [x.port, x.speed, x.vlan]), [['Gi0/8', 100, undefined], ['Gi0/9', 10, 90], ['Gi0/7', undefined, 70]], c2.fail);
}));

// A sample with a tab gets no lines of unseen row shapes, also where
// Generate reads its tabs at 8-column stops (#925): an unseen row's tab
// moves the values after it by the width of the text before it, so a value
// can sit under the next header (fuzz, #971).
test('#971: a tabbed table gets no lines of unseen shapes; a row its tab shifts is never read under the wrong column', withEngine(async (t, bridge) => {
    const hdr = ['Port\tCost    Type\tSpeed', '  ------------------------------'];
    const samples = named([
        lines(...hdr, '  Gi0/1\t153     32\tauto', '  Gi0/2\t857     797\ttrunk', '  Gi0/3\t577     784\tauto'),
        lines(...hdr, '  Gi0/5\t302     337\tauto', '  Gi0/6\t669     536\ttrunk'),
    ]);
    const { tpl, fail } = await check(bridge, samples);
    assert.doesNotMatch(tpl, /column\(/, fail);
    const { recs } = await parse(bridge, tpl, lines(...hdr, '  Gi0/10\t697     987\tauto', '  Gi0/11\t214     493\t', '  Gi0/12\t106     648\tauto'));
    const r11 = recs.filter(x => x.port === 'Gi0/11');
    assert.ok(r11.every(x => x.cost === 214 && x.type === 493), fail + '\n' + JSON.stringify(r11));
}));
