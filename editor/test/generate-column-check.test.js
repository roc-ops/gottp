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

test('#815.2: a column filled in all rows but one is pinned; an unseen row with only the other column is unmatched, never read wrong', withEngine(async (t, bridge) => {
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
    // The issue's rows: TX-PKTS alone, and "-" in either column. No line
    // of the template reads them, so they stay unmatched (loud).
    for (const row of ['gx0            8        down', 'gx1            -        down', 'gx2   -                 up']) {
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
    assert.deepEqual(records(data, 'names'), [{ name: 'gx0', rx_pkts: 5, tx_pkts: '7', state: 'up' }]);
    assert.deepEqual(unmatched, [3]);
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
    assert.doesNotMatch(gc.heuristicTemplate([{ name: 'a', text: lines(HDR, 'eth0  12       7        up') }], { explain: true }), /column\(\)/);
});

test('a table with no rows in doubt is unchanged, byte for byte', () => {
    const tpl = gc.heuristicTemplate([{ name: 'a', text: lines(HDR, 'eth0  12       7        up', 'eth1  40       9        down') }]);
    assert.equal(tpl, [
        '<group void="">',
        'NAME RX-PKTS TX-PKTS STATE {{ _start_ }}',
        '</group>',
        '<group name="names*">',
        String.raw`{{ name | re("\\S*\\d\\S*") }} {{ rx_pkts | DIGIT | to_int }} {{ tx_pkts | DIGIT | to_int }} {{ state }}`,
        '</group>',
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
