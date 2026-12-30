// Tests for #971 and #972, both known limits (moved to Later). #971: an
// unseen row of a shape the samples don't show is not read by lines of its
// own: a line pinned with column() would also read a partial row of a
// second table after a blank line or under its own header, which the
// template leaves unmatched (ADR 0007's header scope). #972: a row flagged
// with a one-character mark before its first cell is not read into its
// table. Owner decision (2026-12-17, "Drop unseen flag rows"): a flag line
// that read unseen flagged rows would also read lines the template leaves
// unmatched (an aligned footer, a second table's flagged row after a blank
// line), loud -> silent, and positions alone can't tell them apart. The
// reads are todo tests; the review repros (r982a, r982b, r982c) are guard
// tests: those lines stay unmatched. Run from the repo root:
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

// --- #971: unseen rows of shapes the samples don't show (known limits) ---

const R1 = [
    lines('Name    Status          Vlan', 'xe20         3          disabled', '1/21         7          enabled'),
    lines('Name    Status          Vlan', '0/22         7          enabled', '1/23         1          disabled'),
];
const R2 = lines('MTU             Interface     Status   Type', 'xe-0/0/22       no-shut       8        65851', 'xxxxxxe23       tx-only       4        76');
const R4 = lines('Flaps         Status    Type', 'Te1/0/25      full      access', 'xGi0/26       half      access');

test('#971: a full table gets no lines of row shapes its samples don\'t show (no column() pins)', () => {
    for (const texts of [R1, [R2], [R4]]) {
        const tpl = gc.heuristicTemplate(named(texts));
        assert.doesNotMatch(tpl, /column\(/, tpl);
    }
});

// The review of PR #982 (r982a): lines of unseen row shapes pinned with
// column() read a second table's partial rows after a blank line, and
// under a header of their own, as rows of the first table, where base
// leaves them unmatched (loud). They stay unmatched.
test('#971: a second table\'s partial rows after the table stay unmatched, never read under the first table\'s names', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named([R4]));
    assert.ok(r.gate1.passed, fail);
    for (const [unseen, un] of [
        [lines('Flaps         Status    Type', 'Te1/0/27      full      access', '', 'o6/24         4', 'xxe25                   67'), [4, 5]],
        [lines('Flaps         Status    Type', 'Te1/0/27      full      access', '', 'Port          Count', 'o6/24         4', 'Po2           9'), [4, 5, 6]],
    ]) {
        const { recs, unmatched } = await parse(bridge, tpl, unseen);
        assert.deepEqual(unmatched, un, fail);
        assert.deepEqual(recs.filter(x => x.flaps).map(x => x.flaps), ['Te1/0/27'], fail);
    }
}));

test('#971 repro 1 known limit: an unseen row with its last or middle cell empty reads right', { todo: 'positions can\'t scope a line for it to its own table (ADR 0007); #973' }, withEngine(async (t, bridge) => {
    const { tpl, fail } = await check(bridge, named(R1));
    const { recs, unmatched } = await parse(bridge, tpl, lines('Name    Status          Vlan', '0/24         7          enabled', '0/29         1', '0/31                    enabled'));
    assert.deepEqual(unmatched, [], fail);
    assert.deepEqual(byKey(recs, 'name', '0/29'), [{ name: '0/29', status: 1 }], fail);
    assert.deepEqual(byKey(recs, 'name', '0/31'), [{ name: '0/31', vlan: 'enabled' }], fail);
}));

test('#971 repro 2 known limit: an unseen row with a middle cell empty reads right', { todo: 'positions can\'t scope a line for it to its own table (ADR 0007); #973' }, withEngine(async (t, bridge) => {
    const { tpl, fail } = await check(bridge, named([R2]));
    const { recs } = await parse(bridge, tpl, lines('MTU             Interface     Status   Type', 'xxxxGi0/31      rx-only                158'));
    assert.deepEqual(byKey(recs, 'mtu', 'xxxxGi0/31'), [{ mtu: 'xxxxGi0/31', interface: 'rx-only', type: 158 }], fail);
}));

const R3 = lines(
    'Cost            Type            Duplex            MTU   Speed',
    'Po6/1            511                 2             44      58',
    'e1/2            4054                 6           3479       7',
    '',
    'e31                     876             disabled           8     549',
    'Po6/32                  7881            disabled           9     1'
);

test('#971 repro 3 known limit: an unseen row of a headerless second table with a cell empty reads right or fails gate 1', { todo: 'no header line to check its values by position (#973)' }, withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named([R3]));
    const unseen = lines('Cost            Type            Duplex            MTU   Speed', 'Po6/1            511                 2             44      58', '', 'Po6/40                  403                             8761     6');
    const { recs } = await parse(bridge, tpl, unseen);
    assert.ok(!r.gate1.passed || recs.some(x => Object.values(x).includes('Po6/40')), fail);
}));

test('#971 repro 4 known limit: a headerless second table only the unseen text has is never read under the first table\'s columns', { todo: 'a full row of it is laid out like a row of the table, by position (#973)' }, withEngine(async (t, bridge) => {
    const { tpl, fail } = await check(bridge, named([R4]));
    const unseen = lines('Flaps         Status    Type', 'Te1/0/25      full      access', '', 'xxe25           tun                  67');
    const { recs } = await parse(bridge, tpl, unseen);
    assert.deepEqual(byKey(recs, 'flaps', 'xxe25'), [], fail);
}));

// --- #972: rows flagged with a one-character mark (known limit) ---

const TODO972 = 'owner decision 2026-12-17 "Drop unseen flag rows": a flag line would also read lines left unmatched (aligned footer, a second table\'s flagged row), loud -> silent (#972, Later)';

const MACS = lines(
    '   Vlan    Mac Address       Type        Ports',
    '*   10    0000.0c07.ac0a    dynamic     Gi1/0/1',
    '    20    0000.0c07.ac0b    static      Gi1/0/2',
    '    30    0000.0c07.ac0c    dynamic     Gi1/0/3'
);

test('#972 known limit: a "*"-flagged row is a record of its table, the flag an optional field', { todo: TODO972 }, withEngine(async (t, bridge) => {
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

test('#972 known limit: an unseen flagged row in a place the samples don\'t show reads right', { todo: TODO972 }, withEngine(async (t, bridge) => {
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

test('#972 known limit: flagged rows across two samples read as one table, unseen flagged rows right', { todo: TODO972 }, withEngine(async (t, bridge) => {
    const samples = named([PORTS, lines('  Port      Status    Vlan', '  Gi0/4     up        10', '* Gi0/5     down      20')]);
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

const macsWith = m => lines(
    '   Vlan    Mac Address       Type        Ports',
    m + '   10    0000.0c07.ac0a    dynamic     Gi1/0/1',
    '    20    0000.0c07.ac0b    static      Gi1/0/2',
    '    30    0000.0c07.ac0c    dynamic     Gi1/0/3'
);
const portsWith = m => lines('  Port      Status    Vlan', '  Gi0/1     up        10', m + ' Gi0/2     down      20', '  Gi0/3     up        30');

test('#972 known limit: a row flagged with any one character ("*", ">", "S", "D", "1", "|", "x") is a record of its table', { todo: TODO972 }, withEngine(async (t, bridge) => {
    for (const m of ['*', '>', 'S', 'D', '1', '|', 'x']) {
        for (const [text, key, want] of [
            [macsWith(m), 'vlan', [[10, 'Gi1/0/1', m], [20, 'Gi1/0/2', ''], [30, 'Gi1/0/3', '']]],
            [portsWith(m), 'port', [['Gi0/1', 10, ''], ['Gi0/2', 20, m], ['Gi0/3', 30, '']]],
        ]) {
            const { tpl, r, fail } = await check(bridge, named([text]));
            assert.ok(r.gate1.passed, fail);
            const { recs, unmatched } = await parse(bridge, tpl, text);
            assert.deepEqual(unmatched, [], fail);
            const rows = recs.filter(x => x[key] !== undefined);
            const got = rows.map(x => key === 'vlan' ? [x.vlan, x.ports, x.flag || ''] : [x.port, x.vlan, x.flag || '']);
            assert.deepEqual(got, want, fail);
        }
    }
}));

// Guards: lines below a flagged table, or with a one-character word at
// the mark's column, that the template leaves unmatched stay unmatched,
// never read as flagged rows of the table (reviews r982b and r982c of
// PR #982; the reason for the owner decision above).
const W1 = lines('  Port      Status    Mode', '  Gi0/1     up        access', '* Gi0/2     down      trunk', '  Gi0/3     up        access');
const W2 = lines('  Port      Status    Mode', '* Gi0/4     up        trunk', '  Gi0/5     down      access');
const V1 = lines('   Vlan   Port      State', '   10     Gi1/0/1   up', '*  20     Gi1/0/2   down', '   30     Gi1/0/3   up');
const V2 = lines('   Vlan   Port      State', '*  40     Gi1/0/4   up', '   50     Gi1/0/5   down');
const WH = '  Port      Status    Mode';
for (const [name, texts, unseen, line, word] of [
    ['a flagged footer after a blank line', [W1, W2], lines(WH, '  Gi0/7     up        access', '', '* 2 entries flagged'), 4, 'entries'],
    ['a flagged footer set in the table\'s columns after a blank line (footAligned)', [W1, W2], lines(WH, '  Gi0/7     up        access', '', '* 2         ports     flagged'), 4, 'ports'],
    ['a flagged footer set in the table\'s columns (footAligned2)', [W1, W2], lines(WH, '  Gi0/7     up        access', '* 2         ports     flagged'), 3, 'ports'],
    ['a second table\'s flagged row after a blank line (tbl2flag)', [W1, W2], lines(WH, '  Gi0/7     up        access', '', '* Po1       bundled   lacp', '  Po2       down      lacp'), 4, 'Po1'],
    ['a second table\'s flagged row under a header of its own (tbl2hdr)', [W1, W2], lines(WH, '  Gi0/7     up        access', '', '  Name      Speed     Duplex', '* Gi0/9     1000      full', '  Gi0/10    100       half'), 5, 'Gi0/9'],
    ['a flagged row with a value under another column (dot1q under Mode)', [W1, W2], lines(WH, '  Gi0/7     up        access', 'D Gi0/8               dot1q tunnel'), 3, 'Gi0/8'],
    ['a flagged row with a value under another column (Gi1/0/6 under State)', [V1, V2], lines('   Vlan   Port      State', '   10     Gi1/0/1   up', '>  60               Gi1/0/6 down'), 3, 'Gi1/0/6'],
    ['a flagged short line after a blank line (fuzz seed 91, id 145)', ['  Type        Peer\n  Po5/24      2755\n| Te2/18      1590\n', '  Type        Peer\n  Eth2/37     auto\n  xe-4/20     847\n| Gi6/46      2737\n| Po8/6       1060\n'], '  Type        Peer\n  Po3/11      574\n  xe-6/40     no-shut\n  Eth2/4      3892\n  Te3/25      enabled\n  xe-4/28     201\n\n| 71 disabled\n', 8, 'disabled'],
]) {
    test(`#972 guard: ${name} stays unmatched`, withEngine(async (t, bridge) => {
        const { tpl, fail } = await check(bridge, named(texts));
        assert.doesNotMatch(tpl, /\{\{ flag/, fail);
        const { recs, unmatched } = await parse(bridge, tpl, unseen);
        assert.ok(unmatched.includes(line), `line ${line} read: ${JSON.stringify(recs)}\n${fail}`);
        assert.ok(!recs.some(x => Object.values(x).includes(word)), JSON.stringify(recs) + '\n' + fail);
    }));
}

// A pinned table whose lines read rows of disjoint word counts is one
// group, its records in input order (#875).
test('#971: a pinned table kept one group (#875) keeps its records in input order', withEngine(async (t, bridge) => {
    const text = lines('NAME  RX-PKTS  TX-PKTS', 'gxaa       50', 'gxab       51       7', 'gxae       53');
    const { tpl, r, fail } = await check(bridge, named([text]));
    assert.ok(r.gate1.passed, fail);
    const { recs, unmatched } = await parse(bridge, tpl, text);
    assert.deepEqual(unmatched, [], fail);
    assert.deepEqual(recs.filter(x => x.name).map(x => x.name), ['gxaa', 'gxab', 'gxae'], fail);
}));

// A tabbed table: an unseen row's tab moves the values after it by the
// width of the text before it (#925, fuzz of #971).
test('#971: a tabbed table gets no column() lines; a row its tab shifts is never read under the wrong column', withEngine(async (t, bridge) => {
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
