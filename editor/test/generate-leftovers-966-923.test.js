// Pins for the leftovers of #966 and #923 that stay as they are (known
// limits of the column model, generate-core/67), each with a twin that
// reads right. #966 item 6 (#925 item 2), a row with an empty first cell,
// and the lines laid out like one are in generate-empty-lead-966.test.js.
// Run from the
// repo root:
//   node --test editor/test/*.test.js
// The inputs are invented (made-up names; the #923 rows come from the
// #874 sweep's random tables).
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

const named = texts => texts.map((text, i) => ({ name: `s${i + 1}`, text }));

async function check(bridge, samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { tpl, r, fail: JSON.stringify(r.gate1.failures) + '\n' + tpl };
}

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

async function parse(bridge, tpl, text) {
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    return records(p.data);
}

/** misread: a record of recs holds value v under a field other than field (v read into another column). */
const misread = (recs, v, field) => recs.some(x => Object.entries(x).some(([k, w]) => String(w) === String(v) && k !== field));

// --- #923 item 3: an unseen row read one column off (S-filled) ---
// The samples never show a row with RX-PKTS empty and a Tx Rate value
// empty together. The template's lines carry no column() pins, so an
// unseen row with RX-PKTS empty reads its OUT-ERR value as rx_pkts and its
// POE-VOLTAGE value as out_err, gate 1 passing. An unseen row of a shape
// the samples don't show is #971: by positions alone a pinned line would
// also read lines the template leaves out (#971, #973).
const S3 = [
    'Unit     RX-PKTS OUT-ERR      Tx Rate    POE-VOLTAGE  Voice-Vlan\ngxwr0    auto    94              auto            977\ngxih1    up      567152          half         555596\ntefp2    enabled 4\n',
    'Unit     RX-PKTS OUT-ERR      Tx Rate    POE-VOLTAGE  Voice-Vlan\ngxof3    full    75540        enabled          32294\npobu4    off     37                               35\ngxqc5    auto    5                                10\npobb6    on      693709                          726\n',
];
const S3_ROW = 'Unit     RX-PKTS OUT-ERR      Tx Rate    POE-VOLTAGE  Voice-Vlan\nzzec9            9851                         171438\n';

test('#923.3 known limit: an unseen row with an empty cell the samples never leave empty is read a column off', { todo: 'an unseen row shape is read by the lines the samples give (#971, #973)' }, withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(S3));
    assert.equal(r.gate1.passed, true, fail);
    const recs = await parse(bridge, tpl, S3_ROW);
    assert.ok(!misread(recs, 9851, 'out_err') && !misread(recs, 171438, 'poe_voltage'), `${JSON.stringify(recs)}\n${fail}`);
}));

test('#923.3 twin: with that row shape in a sample, the unseen row is read under its columns', withEngine(async (t, bridge) => {
    const texts = [S3[0], S3[1] + 'zzaa7            61                           88\n'];
    const { tpl, fail } = await check(bridge, named(texts));
    const recs = await parse(bridge, tpl, S3_ROW);
    assert.ok(!misread(recs, 9851, 'out_err') && !misread(recs, 171438, 'poe_voltage'), `${JSON.stringify(recs)}\n${fail}`);
    assert.ok(recs.some(x => x.out_err === 9851 && x.poe_voltage === 171438), `${JSON.stringify(recs)}\n${fail}`);
}));

// --- #923 item 4: a value under a column empty in every sample (3-hidden-plain) ---
// Duplex is empty in every sample, so the template has no field for it,
// and an unseen value under Duplex, with Last Flap empty, is read as
// last_flap. Gate 1 passes. Same class as #923.3 (#971, #973).
const H4 = [
    'Port  LINK-UPS   Last Flap     Duplex\ntefg0 rx-only    37\ntewy1\ngxdc2\ngxfg3 rx-only    72207\nethj4 tx-only    191964\n',
    'Port  LINK-UPS   Last Flap     Duplex\ne0aw5 tx-only\ne0ag6\ne0ar7 no-shut    76\n',
];
const H4_ROW = 'Port  LINK-UPS   Last Flap     Duplex\nzzat9 rx-only                  455677\n';

test('#923.4 known limit: an unseen value under a column every sample leaves empty is read under another column', { todo: 'a column no sample fills has no field (#971, #973)' }, withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(H4));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(!misread(await parse(bridge, tpl, H4_ROW), 455677, 'duplex'), fail);
}));

test('#923.4 twin: the same rows without the one-word rows leave that value out, never under Last Flap', withEngine(async (t, bridge) => {
    const texts = [
        'Port   LINK-UPS   Last Flap     Duplex\ntefg0  rx-only    37\ngxfg3  rx-only    72207\ne0aw5  tx-only\n',
        'Port   LINK-UPS   Last Flap     Duplex\nethj4  tx-only    191964\ne0ar7  no-shut    76\n',
    ];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.ok(!misread(await parse(bridge, tpl, 'Port   LINK-UPS   Last Flap     Duplex\nzzat9  rx-only                  455677\n'), 455677, 'duplex'), fail);
}));

// --- #966 item 4: rows whose only gaps are tabs ---
// Cells that each end before the next tab stop the header's cell sits at
// read right, with or without a "Router  sw1" banner of two spaces.
const T4 = 'Port\tStatus\tVlan\nGi0/1\tup\t10\nGi0/2\tdown\t20\nGi0/10\tup\t300\n';

for (const [name, pre] of [['alone', ''], ['under a banner with a two-space gap', 'Router  sw1\n\n']]) {
    test(`#966.4 a table whose only gaps are tabs, ${name}, reads right`, withEngine(async (t, bridge) => {
        const { tpl, r, fail } = await check(bridge, named([pre + T4]));
        assert.equal(r.gate1.passed, true, fail);
        assert.deepEqual((await parse(bridge, tpl, pre + 'Port\tStatus\tVlan\nGi0/7\tdown\t7\n')).filter(x => 'port' in x), [{ port: 'Gi0/7', status: 'down', vlan: 7 }], fail);
    }));
}

// A cell wider than a tab stop pushes the row's next cells to later stops
// than the header's: tab-separated cells are read at their stops, so the
// columns don't line up and gate 1 fails (loud), as on base. Reading tabs
// as cell separators is a new reading, not taken here.
const T4W = 'Port\tStatus\tVlan\nGigabitEthernet0/1\tup\t10\nGi0/2\tdown\t20\nTe1/0/10\tup\t300\n';

test('#966.4 known limit: tab-separated cells wider than a tab stop fail gate 1, as on base', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named([T4W]));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#966.4 known limit: tab-separated cells wider than a tab stop are read as cells', { todo: 'tabs are read at their stops, not as cell separators' }, withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named([T4W]));
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(await parse(bridge, tpl, T4W), [{ port: 'GigabitEthernet0/1', status: 'up', vlan: 10 }, { port: 'Gi0/2', status: 'down', vlan: 20 }, { port: 'Te1/0/10', status: 'up', vlan: 300 }], fail);
}));

// --- #966 items 1 and 2: twins of the mixed-indent known limits ---
// (The todo tests are in generate-tab-columns.test.js: "#925.1 known
// limit: a short table mixing tab and space indents runs rows together"
// and "… an unseen shifted row under a space-indented header with
// tab-indented rows".) The same tables with every indent written with
// eight spaces read right.
test('#966.1 twin: the short table with every indent of eight spaces reads one record per row', withEngine(async (t, bridge) => {
    const H = '        Port            Speed           Vlan    State\n';
    const texts = [
        H + '        Gi0/1               6           973         7\n        Gi0/2              20           59          8\n',
        H + '        Gi0/3             967           6           9\n        Gi0/4               3           5           2\n',
    ];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual((await parse(bridge, tpl, texts[0])).map(x => x.port), ['Gi0/1', 'Gi0/2'], fail);
}));

// --- #966 item 7 (#925 item 5): tunnel rows split by their word counts ---
// An NX-OS "show interface status" tunnel table: the Reason and Reason
// description cells hold one to four words, and the rows whose counts no
// other row shares (Link not connected, tunnel link is not connected) go
// to a second group, interfaces_2. Each value is read under its own
// column, so the split is in the record's path only (gate 1 passes); the
// ntc sample of that command is loud for other lines (a double match).
// One group for every row needs the cells' widths read from the header,
// which positions alone don't settle for cells of words one space apart
// (#923). Fixture invented.
const TUN = [
    '\n-------------------------------------------------------------------------------\nInterface     Name               Status    Reason            Reason description\n-------------------------------------------------------------------------------\n' +
    'Tunnel13      Lab Tun13          connected none               none\nTunnel40      Lab Tun40          down      admin down         Administratively down\n' +
    'Tunnel41      Lab Tun41          down      sourceNotConfigure tunnel source is not configured\nTunnel43      Lab Tun43          down      Link not connected tunnel link is not connected\n',
    '\n-------------------------------------------------------------------------------\nInterface     Name               Status    Reason            Reason description\n-------------------------------------------------------------------------------\n' +
    'Tunnel7       Core Tun7          connected none               none\nTunnel8       Core Tun8          down      admin down         Administratively down\n',
];
const TUN43 = { interface: 'Tunnel43', name: 'Lab Tun43', status: 'down', reason: 'Link not connected', reason_description: 'tunnel link is not connected' };

test('#966.7 known limit: tunnel rows of other word counts are read right, in a second group', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(TUN));
    assert.equal(r.gate1.passed, true, fail);
    const out = r.samples[0].output[0];
    assert.deepEqual(out.interfaces.map(x => x.interface), ['Tunnel13', 'Tunnel40', 'Tunnel41'], fail);
    assert.deepEqual(out.interfaces_2, [TUN43], fail);
    assert.deepEqual((await parse(bridge, tpl, TUN[0])).find(x => x.interface === 'Tunnel43'), TUN43, fail);
}));

test('#966.7 known limit: every tunnel row is read in one group', { todo: 'cells of words one space apart are read by the rows\' word counts (#923, #973)' }, withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(TUN));
    assert.equal(r.gate1.passed, true, fail);
    assert.equal(r.samples[0].output[0].interfaces.length, 4, fail);
}));

test('#966.7 twin: tunnel rows whose reasons share their word counts read in one group', withEngine(async (t, bridge) => {
    const texts = [TUN[1], TUN[1].replace(/Tun7/g, 'Tun9').replace(/Tunnel7/g, 'Tunnel9').replace(/Tun8/g, 'Tun6').replace(/Tunnel8/g, 'Tunnel6')];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(Object.keys(r.samples[0].output[0]), ['interfaces'], fail);
    assert.deepEqual(r.samples[1].output[0].interfaces.map(x => x.reason), ['none', 'admin down'], fail);
}));
