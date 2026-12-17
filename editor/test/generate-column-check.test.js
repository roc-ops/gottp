// Tests for Generate's column() pins (#838, ADR 0007): where two lines of
// one shape can't be told apart by word order (#801, #815), Generate adds
// the gottp-only column("HDR") check, so each value is read only under its
// own header cell. Rows no line can read stay unmatched: a value is never
// read under another column's name. Templates without such columns are
// unchanged, byte for byte. Everything runs through the real wasm engine.
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: made-up names and numbers.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { execFileSync } = require('node:child_process');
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

const lines = (...ls) => ls.join('\n') + '\n';
const check = (bridge, samples, tpl) => gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });

/** parse reads text with tpl: the records of each group, and the lines no line matched (1-based). */
async function parse(bridge, tpl, text) {
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    const blank = text.split('\n').map(l => l.trim() === '');
    const unmatched = p.sourceMap.Inputs.Default_Input.Lines
        .filter(L => !blank[L.LineNumber] && !(L.Matches || []).length).map(L => L.LineNumber + 1);
    return { data: p.data, unmatched };
}

/** records is every record of group g in a parse result, sorted by name. */
function records(data, g, key = 'name') {
    const out = [];
    const walk = v => {
        if (Array.isArray(v)) v.forEach(walk);
        else if (v && typeof v === 'object') {
            if (Array.isArray(v[g])) out.push(...v[g]);
            else if (v[g] && typeof v[g] === 'object') out.push(v[g]);
        }
    };
    walk(data);
    return out.sort((a, b) => String(a[key]).localeCompare(String(b[key])));
}

const HDR = 'NAME  RX-PKTS  TX-PKTS  STATE';

test('#815.2: a column filled in all rows but one is pinned; an unseen row with only the other column is read by its columns, never read wrong', withEngine(async (t, bridge) => {
    const samples = [{ name: 's', text: lines(HDR, 'eth0  12       7        up', 'eth1  40       9        down', 'eth2  41                up') }];
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\("RX-PKTS"\)/, tpl);
    assert.match(tpl, /column\("TX-PKTS"\)/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    // TX-PKTS is an optional cell (a string, empty where blank), as before.
    assert.deepEqual(records(r.samples[0].output, 'names'), [
        { name: 'eth0', rx_pkts: 12, tx_pkts: '7', state: 'up' },
        { name: 'eth1', rx_pkts: 40, tx_pkts: '9', state: 'down' },
        { name: 'eth2', rx_pkts: 41, tx_pkts: '', state: 'up' },
    ]);
    // The issue's rows: TX-PKTS alone is read by the line of its columns
    // (#971), "-" in either column by none, so it stays unmatched.
    {
        const { data, unmatched } = await parse(bridge, tpl, lines(HDR, 'gx0            8        down'));
        assert.deepEqual(records(data, 'names'), [{ name: 'gx0', tx_pkts: '8', state: 'down' }], tpl);
        assert.deepEqual(unmatched, []);
    }
    for (const row of ['gx1            -        down', 'gx2   -                 up']) {
        const { data, unmatched } = await parse(bridge, tpl, lines(HDR, row));
        assert.deepEqual(records(data, 'names'), [], `${row}\n${JSON.stringify(data)}`);
        assert.deepEqual(unmatched, [2], row);
    }
}));

test('#815.2 as filed (STATE one column to the left): the sample fails gate 1 visibly', withEngine(async (t, bridge) => {
    const samples = [{ name: 's', text: lines(HDR, 'e0    12       7   up', 'e1    40       9   down', 'e2    41           up') }];
    const tpl = gc.heuristicTemplate(samples);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, tpl);
}));

test('ADR limit: a header word that is also a data cell is not pinned; the rows fail position-doubt as before', withEngine(async (t, bridge) => {
    const samples = [
        { name: 'a', text: lines('NAME  RX  TX  STATE', 'e0    12      up', 'e1    TX      down') },
        { name: 'b', text: lines('NAME  RX  TX  STATE', 'e2        7   up', 'e3        9   down') },
    ];
    const tpl = gc.heuristicTemplate(samples);
    assert.equal(tpl, [
        '<group void="">',
        'NAME RX TX STATE {{ _start_ }}',
        '</group>',
        '<group name="names*">',
        String.raw`{{ name | re("\\S*\\d\\S*") | _start_ }} {{ rx }} {{ state | re("[^\\s\\d]+") }}`,
        String.raw`{{ name | re("\\S*\\d\\S*") | _start_ }} {{ tx | DIGIT | to_int }} {{ state | re("[^\\s\\d]+") }}`,
        '</group>',
        '',
    ].join('\n'));
    const r = await check(bridge, samples, tpl);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), JSON.stringify(r.gate1.failures));
}));

test('a header repeated after a page break: each block is read under its own header', withEngine(async (t, bridge) => {
    const samples = [{ name: 'a', text: lines(HDR, 'eth0  12                up', 'eth1  40                down', '', HDR, 'eth2           7        up', 'eth3           9        down') }];
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\("TX-PKTS"\)/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    assert.deepEqual(records(r.samples[0].output, 'names'), [
        { name: 'eth0', rx_pkts: 12, state: 'up' },
        { name: 'eth1', rx_pkts: 40, state: 'down' },
        { name: 'eth2', tx_pkts: 7, state: 'up' },
        { name: 'eth3', tx_pkts: 9, state: 'down' },
    ]);
    const { data, unmatched } = await parse(bridge, tpl, lines(HDR, 'gx0   5                 up', '', HDR, 'gx1            6        down'));
    assert.deepEqual(records(data, 'names'), [
        { name: 'gx0', rx_pkts: 5, state: 'up' },
        { name: 'gx1', tx_pkts: 6, state: 'down' },
    ]);
    assert.deepEqual(unmatched, []);
}));

test('two tables with different headers in one sample: each is pinned to its own header', withEngine(async (t, bridge) => {
    const samples = [{ name: 'a', text: lines(HDR, 'eth0  12                up', 'eth1           9        down', '', 'SLOT  TEMP  FAN', 's0    41    ', 's1          ok') }];
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\("FAN"\)/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    const { data } = await parse(bridge, tpl, lines(HDR, 'gx0            8        down', '', 'SLOT  TEMP  FAN', 'q0          bad', 'q1    40'));
    assert.deepEqual(records(data, 'names'), [{ name: 'gx0', tx_pkts: 8, state: 'down' }]);
    assert.deepEqual(records(data, 'slots', 'slot'), [{ slot: 'q0', fan: 'bad' }, { slot: 'q1', temp: 40 }]);
}));

test('two tables of one shape under different headers in two samples: not pinned, gate 1 fails visibly', withEngine(async (t, bridge) => {
    const samples = [
        { name: 'a', text: lines(HDR, 'eth0  12                up', 'eth1           9        down') },
        { name: 'b', text: lines('PORT  IN-ERR  OUT-ERR  MODE', 'p0    1                fast', 'p1            2        slow') },
    ];
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /column\(/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), JSON.stringify(r.gate1.failures));
}));

test('tabs: a pinned template reads tab-separated rows by their expanded columns', withEngine(async (t, bridge) => {
    const samples = [{ name: 's', text: lines(HDR, 'eth0  12       7        up', 'eth1  40       9        down', 'eth2  41                up') }];
    const tpl = gc.heuristicTemplate(samples);
    // Tabs expand to stops of 8: "gx0\t5\t\tup" puts 5 at 8 (RX-PKTS) and
    // up at 24 (STATE); "gx1\t\t8\tdown" puts 8 at 16 (TX-PKTS).
    const { data, unmatched } = await parse(bridge, tpl, lines(HDR, 'gx0\t5\t7\tup', 'gx1\t\t8\tdown'));
    assert.deepEqual(records(data, 'names'), [{ name: 'gx0', rx_pkts: 5, tx_pkts: '7', state: 'up' }, { name: 'gx1', tx_pkts: '8', state: 'down' }]);
    assert.deepEqual(unmatched, []);
    // A tab-separated sample is left as it was: no column() in it.
    const tabbed = [{ name: 'a', text: lines('NAME\tRX-PKTS\tTX-PKTS\tSTATE', 'eth0\t12\t\tup', 'eth1\t\t9\tdown') }];
    assert.doesNotMatch(gc.heuristicTemplate(tabbed), /column\(/);
}));

test('a right-aligned numeric column is pinned and read under its header', withEngine(async (t, bridge) => {
    const H = 'NAME   RX-PKTS  TX-PKTS  STATE';
    const samples = [
        { name: 'a', text: lines(H, 'eth0        12           up', 'eth1               9     down') },
        { name: 'b', text: lines(H, 'eth2      1234           up', 'eth3            5678     down') },
    ];
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /column\("RX-PKTS"\)/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
    assert.deepEqual(records(r.samples[0].output, 'names'), [
        { name: 'eth0', rx_pkts: 12, state: 'up' },
        { name: 'eth1', tx_pkts: 9, state: 'down' },
    ]);
    const { data } = await parse(bridge, tpl, lines(H, 'gx0                 8     down', 'gx1          7           up'));
    assert.deepEqual(records(data, 'names'), [
        { name: 'gx0', tx_pkts: 8, state: 'down' },
        { name: 'gx1', rx_pkts: 7, state: 'up' },
    ]);
}));

test('the <doc> notes name the pinned fields', () => {
    const samples = [{ name: 'a', text: lines(HDR, 'eth0  12                up', 'eth1           9        down') }];
    const tpl = gc.heuristicTemplate(samples, { explain: true });
    assert.match(tpl, /- name, tx_pkts, state, rx_pkts: column\(\) reads each only under its own header cell/, tpl);
    // (A full table's own line stays unpinned; its lines for the row
    // shapes the samples don't show are pinned, #971.)
    assert.match(gc.heuristicTemplate([{ name: 'a', text: lines(HDR, 'eth0  12       7        up') }], { explain: true }), /- lines of 6 row shapes the samples don't show \(name, rx_pkts; name, tx_pkts; name, rx_pkts, tx_pkts; name, state; and 2 more\): a row with empty cells is read by the line of its filled columns/);
});

test('a table with no rows in doubt keeps its line, byte for byte; a line per row shape its samples don\'t show follows it (#971)', () => {
    const tpl = gc.heuristicTemplate([{ name: 'a', text: lines(HDR, 'eth0  12       7        up', 'eth1  40       9        down') }]);
    assert.equal(tpl, [
        '<group void="">',
        'NAME RX-PKTS TX-PKTS STATE {{ _start_ }}',
        '</group>',
        '<group name="names*">',
        String.raw`{{ name | re("\\S*\\d\\S*") }} {{ rx_pkts | DIGIT | to_int }} {{ tx_pkts | DIGIT | to_int }} {{ state }}`,
        '</group>',
        ...[
            ['NAME', 'RX-PKTS'],
            ['NAME', 'TX-PKTS'],
            ['NAME', 'RX-PKTS', 'TX-PKTS'],
            ['NAME', 'STATE'],
            ['NAME', 'RX-PKTS', 'STATE'],
            ['NAME', 'TX-PKTS', 'STATE'],
        ].flatMap(cols => ['<group name="names*">', cols.map(c => ({
            NAME: String.raw`{{ name | re("\\S*\\d\\S*") | column("NAME") }}`,
            'RX-PKTS': '{{ rx_pkts | DIGIT | to_int | column("RX-PKTS") }}',
            'TX-PKTS': '{{ tx_pkts | DIGIT | to_int | column("TX-PKTS") }}',
            STATE: '{{ state | column("STATE") }}',
        })[c]).join(' '), '</group>']),
        '',
    ].join('\n'));
});

test('a pinned template exports to Python TTP with a column warning per variable, and Python TTP reads it', withEngine(async (t, bridge) => {
    const text = lines(HDR, 'eth0  12                up', 'eth1  40                down', '', HDR, 'eth2           7        up', 'eth3           9        down');
    const tpl = gc.heuristicTemplate([{ name: 'a', text }]);
    const pinned = [...tpl.matchAll(/\{\{ (\w+) [^}]*column\("/g)].map(m => m[1]);
    assert.ok(pinned.length > 0, tpl);
    const res = await bridge.exportTTP(tpl);
    assert.doesNotMatch(res.template, /column\(/, res.template);
    const warned = res.warnings.filter(w => w.kind === 'column').map(w => w.name);
    assert.deepEqual([...new Set(warned)].sort(), [...new Set(pinned)].sort(), JSON.stringify(res.warnings));
    const py = process.env.GOTTP_PYTHON;
    if (!py || !fs.existsSync(py)) {
        t.skip('GOTTP_PYTHON is not set to a Python with ttp');
        return;
    }
    const script = 'import sys,json\nfrom ttp import ttp\nd=json.load(sys.stdin)\np=ttp(data=d["text"],template=d["tpl"])\np.parse()\nprint(json.dumps(p.result()[0]))';
    const got = JSON.parse(execFileSync(py, ['-I', '-c', script], { input: JSON.stringify({ tpl: res.template, text }) }).toString());
    const want = (await parse(bridge, res.template, text)).data;
    assert.deepEqual(got, want, res.template);
    // Without column() each split line reads every row, so the rows come
    // back twice, once under the wrong name: what the warning tells.
    assert.deepEqual([...new Set(records(got, 'names').map(r => r.name))], ['eth0', 'eth1', 'eth2', 'eth3']);
}));

test('the export warns once that same-named split groups read each other\'s rows in Python TTP', withEngine(async (t, bridge) => {
    const text = lines('NAME  RX  TX  STATE', 'e0    12      up', 'e1        7   down');
    const tpl = gc.heuristicTemplate([{ name: 'a', text }]);
    assert.equal((tpl.match(/<group name="names\*">/g) || []).length, 2, tpl);
    const res = await bridge.exportTTP(tpl);
    const groups = res.warnings.filter(w => w.kind === 'column-groups');
    assert.equal(groups.length, 1, JSON.stringify(res.warnings));
    assert.deepEqual(groups[0].values, ['names*']);
    assert.match(groups[0].message, /Python TTP .* will return such rows more than once, with values under another column's name/);
    // A pinned table of one group (no split) gets none.
    const one = await bridge.exportTTP('<group name="r*">\n{{ a | _start_ | column("A") }}\n</group>\n');
    assert.deepEqual(one.warnings.filter(w => w.kind === 'column-groups'), []);
    const py = process.env.GOTTP_PYTHON;
    if (!py || !fs.existsSync(py)) {
        t.skip('GOTTP_PYTHON is not set to a Python with ttp');
        return;
    }
    const script = 'import sys,json\nfrom ttp import ttp\nd=json.load(sys.stdin)\np=ttp(data=d["text"],template=d["tpl"])\np.parse()\nprint(json.dumps(p.result()[0]))';
    const got = JSON.parse(execFileSync(py, ['-I', '-c', script], { input: JSON.stringify({ tpl: res.template, text }) }).toString());
    // What the warning says: e0's row comes back twice, once as tx.
    assert.ok(records(got, 'names').some(r => r.name === 'e0' && r.tx === 12), JSON.stringify(got));
}));

test('a table of | cells is never pinned, however its | marks are read', withEngine(async (t, bridge) => {
    const frame = '+------+------------+------+';
    const samples = [{ name: 'addrs', text: lines(frame, '| Lane | Address    | Link |', frame, '| 5/1  | 192.0.2.1  | Up   |', '|      | 192.0.2.2  |      |', '| 5/2  | 192.0.2.9  | Down |', frame) }];
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /column\(/, tpl);
    // An unseen row with a wider address is read, as before #838.
    const { data, unmatched } = await parse(bridge, tpl, lines(frame, '| Lane | Address    | Link |', frame, '| 5/4  | 192.0.2.250    | Up |', frame));
    assert.deepEqual(unmatched, [], JSON.stringify(data));
    assert.ok(JSON.stringify(data).includes('"192.0.2.250"'), JSON.stringify(data));
}));

test('a table the simulation budget runs out on is not pinned: its rows fail position-doubt', withEngine(async (t, bridge) => {
    const samples = [{ name: 'a', text: lines(HDR, 'eth0  12                up', 'eth1           9        down', 'eth2  13                up', 'eth3           11       down') }];
    assert.match(gc.heuristicTemplate(samples), /column\(/);
    // The largest budget that builds with simulation but leaves the
    // table unpinned (pinning runs within the budget, #523).
    let tpl = null;
    for (let b = 50; b <= 5000 && !tpl; b += 5) {
        const x = gc.heuristicTemplate(samples, { simBudget: b, explain: true });
        if (!/built without checking/.test(x) && !/column\(/.test(x) && /\{\{ state \| re/.test(x)) tpl = x;
    }
    assert.ok(tpl, 'no budget leaves the table unpinned after simulation');
    const r = await check(bridge, samples, tpl);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), JSON.stringify(r.gate1.failures) + '\n' + tpl);
}));

test('a pinned table split into groups counts as one group for ranking', () => {
    const tpl = gc.heuristicTemplate([{ name: 'a', text: lines(HDR, 'eth0  12                up', 'eth1           9        down') }]);
    assert.equal((tpl.match(/<group[\s>]/g) || []).length, 3, tpl);
    assert.equal(gc.countGroups(tpl), 2);
    // Sibling groups of one name not one right after the other still count.
    assert.equal(gc.countGroups('<group name="a">\n</group>\n<group name="b">\n</group>\n<group name="a">\n</group>\n'), 3);
});

/**
 * scales checks Generate on make(4n) takes not much more than four times
 * make(n) (quadratic work takes sixteen), and not much more than a dense
 * table of 4n rows (no pins) built in the same run: robust on a slow
 * runner, timed best of two, tried up to three times.
 */
function scales(make, n) {
    const time = text => {
        let best = Infinity;
        for (let i = 0; i < 2; i++) {
            const t0 = process.hrtime.bigint();
            gc.heuristicTemplate([{ name: 'a', text }]);
            best = Math.min(best, Number(process.hrtime.bigint() - t0) / 1e6);
        }
        return best;
    };
    const dense = k => lines('NAME    RX-PKTS  TX-PKTS  STATE', ...Array.from({ length: k }, (_, i) => `e${i}`.padEnd(8) + String(i % 89).padEnd(9) + String(i % 7).padEnd(9) + 'up'));
    let why = '';
    for (let tries = 0; tries < 3; tries++) {
        const small = time(make(n));
        const big = time(make(4 * n));
        const base = time(dense(4 * n));
        assert.ok(big < 30000, `${4 * n}: ${Math.round(big)} ms`);
        if (big < 10 * Math.max(small, 100) && big < 10 * Math.max(base, 100)) return;
        why = `${n}: ${Math.round(small)} ms, ${4 * n}: ${Math.round(big)} ms, dense ${4 * n}: ${Math.round(base)} ms`;
    }
    assert.fail(why);
}

const sparseRows = (k, head = 'NAME    RX-PKTS  TX-PKTS  STATE', odd = null) => lines(head, ...Array.from({ length: k }, (_, i) => (odd && i === 1 ? odd
    : i % 2 ? `e${i}`.padEnd(8) + ' '.repeat(9) + String(i % 97).padEnd(9) + 'up' : `e${i}`.padEnd(8) + String(i % 89).padEnd(9) + ' '.repeat(9) + 'down')));

test('a pinned table builds in near-linear time (#838, beside #509)', () => {
    assert.match(gc.heuristicTemplate([{ name: 'a', text: sparseRows(20) }]), /column\(/);
    scales(k => sparseRows(k), 1000);
});

test('a table left unpinned by the ADR limit builds in near-linear time (#838)', () => {
    const adr = k => sparseRows(k, 'NAME    RX       TX       STATE', 'e1      TX                down');
    assert.doesNotMatch(gc.heuristicTemplate([{ name: 'a', text: adr(20) }]), /column\(/);
    scales(adr, 1000);
});

// ADR 0007 as amended 2026-12-12: a value passes column("HDR") only when it
// touches no other header cell. The reviewer's reproducers of #847: wider
// unseen values that ran under a neighbouring header's text passed the old
// rule (as much or more under their own header) and were read as both rx
// and tx, or as tx_pkts. Now both rows are unmatched (loud).
for (const [hdr, rows, unseen, tx] of [
    ['NAME  RX  TX  STATE', ['e0    5       up', 'e1        7   down', 'e3    4   8   up'], 'e2    123456  up', 'tx'],
    ['NAME  RX  TX-PKTS  STATE', ['e0    5            up', 'e1        7        down', 'e3    4   8        up'], 'e2    12345678     up', 'tx_pkts'],
]) {
    test(`a wider unseen value touching a neighbouring header is unmatched, never read under a wrong name (${hdr})`, withEngine(async (t, bridge) => {
        const samples = [{ name: 's', text: lines(hdr, ...rows) }];
        const tpl = gc.heuristicTemplate(samples);
        assert.match(tpl, /column\("RX"\)/, tpl);
        const r = await check(bridge, samples, tpl);
        assert.equal(r.gate1.passed, true, JSON.stringify(r.gate1.failures) + '\n' + tpl);
        assert.deepEqual(records(r.samples[0].output, 'names'), [
            { name: 'e0', rx: 5, state: 'up' },
            { name: 'e1', [tx]: 7, state: 'down' },
            { name: 'e3', rx: 4, [tx]: 8, state: 'up' },
        ]);
        const { data, unmatched } = await parse(bridge, tpl, lines(hdr, unseen));
        assert.deepEqual(records(data, 'names'), [], JSON.stringify(data));
        assert.deepEqual(unmatched, [2]);
    }));
}

test('a table whose sample value touches a neighbouring header is not pinned: it stays in doubt (gate 1 fails)', withEngine(async (t, bridge) => {
    // 1234567890 runs from under TX-PKTS into STATE's text: the engine's
    // rule would fail it, so Generate doesn't pin rather than pin a line
    // that fails its own sample.
    const samples = [{ name: 's', text: lines(HDR, 'eth0  7                 up', 'eth1  9                 down', 'eth2           1234567890 up') }];
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /column\(/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, tpl);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), JSON.stringify(r.gate1.failures));
}));

test('a name column whose sample values run under the next header is audited by the header Generate derives for it: gate 1 fails, no silent unseen row', withEngine(async (t, bridge) => {
    // e0a1200 runs from under NAME into RX-PKTS's text. Under the strict
    // rule Generate can't pin the table (its own samples would fail), and
    // base's template reads the unseen TX-only row's "-" as rx_pkts with
    // gate 1 passing. The audit now uses the header pinFamily derived for
    // name (NAME), so those rows fail position-doubt.
    const samples = [
        { name: 's0', text: lines(HDR, 'e0a1200  1203           up', 'e0b1201     -           down') },
        { name: 's1', text: lines(HDR, 'e1a1202  1205        -  up', 'e1b1203     -     1207  down') },
    ];
    const tpl = gc.heuristicTemplate(samples);
    assert.doesNotMatch(tpl, /column\(/, tpl);
    const r = await check(bridge, samples, tpl);
    assert.equal(r.gate1.passed, false, tpl);
    assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), JSON.stringify(r.gate1.failures));
}));
