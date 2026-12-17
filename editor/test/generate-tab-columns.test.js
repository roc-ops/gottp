// Tests for #925 item 1: rows laid out with tabs. The engine's column()
// reads a tab as a move to the next 8-column stop, so Generate places a
// row's words at those stops too: a tabbed table reads as the same table
// laid out with spaces, and gate 1 does not call a cell off its column.
// The end of the file pins the fixed-width leftovers of #925 and #923
// that stay as they are (known limits). Run from the repo root:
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

const named = texts => texts.map((text, i) => ({ name: `s${i + 1}`, text }));

/** expand sets each tab to the next 8-column stop, as a terminal shows it. */
function expand(text) {
    return text.split('\n').map(l => {
        let out = '';
        for (const ch of l) out += ch === '\t' ? ' '.repeat(8 - (out.length % 8)) : ch;
        return out;
    }).join('\n');
}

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

async function parse(bridge, tpl, text) {
    const compiled = await bridge.compileTemplate(tpl);
    const p = await bridge.parseTemplate(compiled, JSON.stringify({ Default_Input: text }), null, null, null, true);
    return records(p.data);
}

/** lead sets each line's indent to spaces of its width (8-column stops), its other tabs as written. */
const lead = text => text.split('\n').map(l => {
    const ind = l.match(/^[ \t]*/)[0];
    return expand(ind) + l.slice(ind.length);
}).join('\n');

/**
 * asTwin asserts that samples (their build {tpl, r} from check) read as
 * the same samples laid out with spaces (#966): gate 1 passes, and every
 * sample's records are those of the same samples with each indent
 * written with spaces.
 */
async function asTwin(bridge, samples, { tpl, r }) {
    const fail = JSON.stringify(r.gate1.failures) + '\n' + tpl;
    assert.equal(r.gate1.passed, true, fail);
    const twin = samples.map(s => Object.assign({}, s, { text: lead(s.text) }));
    const t = await check(bridge, twin);
    assert.equal(t.r.gate1.passed, true, t.fail);
    for (const [i, s] of samples.entries()) assert.deepEqual(await parse(bridge, tpl, s.text), await parse(bridge, t.tpl, twin[i].text), `records of ${s.name}\n${fail}\n${t.tpl}`);
}

// Rows with a tab after the first word, under a header laid out with
// spaces. Each of these had a false position-doubt or double-match on
// valid output before #925.
const MID = {
    'sparse speed and duplex': [
        'Fan    CRC-ERR    Speed    Duplex\nethlo0\t          tx-only\npoip1\t          no-shut  95\ngxdn2\t          tx-only  298232\nzzkp3\t          no-shut  817576\npohv4\t          tx-only  597357\n',
        'Fan    CRC-ERR    Speed    Duplex\ngxup5\t          tx-only\ne0ans6\t          tx-only  6922\ne0aui7\t          rx-only  9\ngxid8\t          rx-only  39\n',
    ],
    'tab then one space': [
        'NAME     LINK-UPS  Vlan   IN-ERR\npoju0\t                  disabled\npozt1\t           63     full\ngxak2\t 19738     8793\ngxrn3\t           77\n',
        'NAME     LINK-UPS  Vlan   IN-ERR\nethfd4\t                  on\nethmh5\t 5         127    enabled\n',
        'NAME     LINK-UPS  Vlan   IN-ERR\ne0adp6\t                  down\nzzgq7\t 71        89170\n',
    ],
    'blank row cells': [
        'Fan    LINK-UPS  Errors      Speed\nethek0\t                     half\ntera1  13\ntegs2  965350                off\ngxst3  4347                  full\npocn4  42                    enabled\n',
        'Fan    LINK-UPS  Errors      Speed\ntelk5\t                     off\ntemg6  4                     half\nzzaf7  909432    off         on\n',
        'Fan    LINK-UPS  Errors      Speed\ngxbs8\t                     enabled\nether9 5823\ne0aw10 79516\npowu11 561       err         up\n',
    ],
    'rows whose one gap is a tab': [
        'NAME    Native-Vlan RX-PKTS    Oper Mode\nteyi0\t               8870\nzztf1\ton             2341    on\ngxca2\tup\n',
        'NAME    Native-Vlan RX-PKTS    Oper Mode\nethlb3\ton\nzzpd4\t                947\ngxwc5\t                197\npogv6\tauto             40\n',
    ],
    'port-channel rows': [
        'Port    F  Mtu  Address\nPo6/27\t-  44   192.0.2.204\nPo1     U  1500 192.0.2.1\nPo12/3\tD         192.0.2.17\n',
        'Port    F  Mtu  Address\nPo2     U  1500 198.51.100.9\nPo7/14\t-         198.51.100.40\n',
    ],
};

for (const [name, texts] of Object.entries(MID)) {
    test(`#925.1 ${name}: a tab inside a row reads as its 8-column stop`, withEngine(async (t, bridge) => {
        const tabbed = await check(bridge, named(texts));
        assert.equal(tabbed.r.gate1.passed, true, tabbed.fail);
        // The template is the one the same rows laid out with spaces get,
        // and it reads each tabbed sample as the spaced one. Only the
        // lines of row shapes the samples don't show (#971) are left out
        // of a tabbed table: an unseen row's tab can move its values to
        // another stop. They are groups of their own after the others.
        const spaced = await check(bridge, named(texts.map(expand)));
        assert.ok(spaced.tpl.startsWith(tabbed.tpl), `${tabbed.tpl}\n${spaced.tpl}`);
        const added = spaced.tpl.slice(tabbed.tpl.length);
        assert.ok(added === '' || added.startsWith('<group name="'), spaced.tpl);
        for (const text of texts) assert.deepEqual(await parse(bridge, tabbed.tpl, text), await parse(bridge, spaced.tpl, expand(text)));
    }));
}

test('#925.1 a cell after a tab is read under its header', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(MID['sparse speed and duplex']));
    assert.equal(r.gate1.passed, true, fail);
    const recs = await parse(bridge, tpl, MID['sparse speed and duplex'][0]);
    const poip1 = recs.find(x => Object.values(x).includes('poip1'));
    assert.ok(poip1, tpl);
    assert.equal(poip1.speed, 'no-shut', tpl);
    assert.equal(String(poip1.duplex), '95', tpl);
}));

// Rows indented with a tab under a header indented with eight spaces: the
// tab is the same eight columns, so the columns line up. Before #925 an
// unseen row's value under Speed was read as CRC-ERR (silent wrong).
const LEAD = [
    '        Unit   CRC-ERR      Speed\n\te0anz0                905\n\tethif1                 77\n\tpotn2                9214\n',
    '        Unit   CRC-ERR      Speed\n\ttegl3               54063\n\te0alt4                598\n\tgxwv5                 409\n\tethxf6                 68\n\tzzhx7               23485\n',
    '        Unit   CRC-ERR      Speed\n\te0ans8                235\n\tgxoq9                  35\n\tpotx10              26874\n\tteuc11                 59\n\tpoev12                888\n',
];

test('#925.1 tab-indented rows under a space-indented header are read by its columns', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(LEAD));
    assert.equal(r.gate1.passed, true, fail);
    // The rows keep their tab indent: the engine matches a template
    // line's indent as written.
    assert.match(tpl, /^\t\{\{ unit /m, tpl);
    const unseen = '        Unit   CRC-ERR      Speed\n\tzqa13                  80\n\tethp14       0      15114\n\tpokw18     22          76\n';
    const recs = await parse(bridge, tpl, unseen);
    for (const x of recs) {
        const u = Object.values(x).find(v => /^(zqa13|ethp14|pokw18)$/.test(String(v)));
        assert.ok(u, `a record of a row: ${JSON.stringify(x)}\n${tpl}`);
        // Each value sits under Speed (column 21); none is read as CRC-ERR.
        assert.ok(!('crc_err' in x) || x.crc_err === null, `${JSON.stringify(x)}\n${tpl}`);
        if ('speed' in x) assert.equal(String(x.speed), { zqa13: '80', ethp14: '15114', pokw18: '76' }[u], tpl);
    }
}));

test('#925.1 a tab in the indent alone, under a tab-indented header, is unchanged', withEngine(async (t, bridge) => {
    const texts = LEAD.map(s => s.replace(/^ {8}/, '\t'));
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
}));

// Rows indented alike but written differently, some "\t" and some eight
// spaces: the engine matches a template line's indent as written, so no
// one line reads them all. Generate does not count their tab indents
// (#925 review): the table fails gate 1, as before #925, and is not read
// with rows run together or lost.
const MIXED = [
    '        Duplex          Speed           Vlan    State\n\txxxxe15             6           973         7\n        ernet1/16          20           59          8\n',
    '        Duplex          Speed           Vlan    State\n\tPo6/17            967           6           9\n\ternet1/18          53           38          9\n        Te1/0/19            3           5           2\n\tGi0/20             11           4           4\n        xxPo6/21           40           488         5\n',
];

test('#925.1 rows indented with a tab and with spaces in one table stay loud', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, named(MIXED));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#925.1 rows indented with a tab in one sample and with spaces in another stay loud', withEngine(async (t, bridge) => {
    const texts = [LEAD[0], LEAD[1].replace(/^\t/gm, '        ')];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, false, fail);
}));

// Whether a tab indent counts is decided a table at a time, from the lines
// under its header in every sample (#963 review): a block indented with
// spaces elsewhere changes nothing, and a header, or lines under it,
// written another way somewhere keep the table as before #925 (loud).
test('#925.1 a block indented with spaces elsewhere does not change a tab-indented table', withEngine(async (t, bridge) => {
    const other = '\nSummary\n        alpha           1\n        beta            2\n';
    const H = '        Interface     State          Errors\n';
    const sample = H + '\tPo6/3         down\t     disabled\n\tPo6/4\t      up             disabled\n\tTe1/0/5       up             disabled\n' + other;
    const unseen = H + '\tPo6/6         down\t     enabled\n\tGi0/7         admin-down     enabled\n\tGi0/8         up             disabled\n' + other;
    const { tpl, r, fail } = await check(bridge, named([sample]));
    assert.equal(r.gate1.passed, true, fail);
    const want = { 'Po6/6': 'down', 'Gi0/7': 'admin-down', 'Gi0/8': 'up' };
    const recs = (await parse(bridge, tpl, unseen)).filter(x => x.interface in want);
    assert.equal(recs.length, 3, `${JSON.stringify(recs)}\n${tpl}`);
    for (const x of recs) assert.equal(x.state, want[x.interface], `${JSON.stringify(x)}\n${tpl}`);
}));

test('#925.1 a header indented with a tab in one sample and with spaces in others stays loud', withEngine(async (t, bridge) => {
    const texts = [
        '        Vlan            Duplex   RX-PKTS        Mode\n        xPo6/27              4   eth            admin-down\n        xxPo6/28             6   eth            admin-down\n',
        '\tVlan            Duplex   RX-PKTS        Mode\n        ernet1/29            3   eth            admin-down\n        Po6/30               7   eth            admin-down\n        Te1/0/31             9                  up\n        Gi0/32               5   lag            up\n',
        '        Vlan            Duplex   RX-PKTS        Mode\n        Gi0/33               4   tun            admin-down\n        Po6/34               9   tun            admin-down\n        xxxxxe35             6                  admin-down\n        ernet1/36            7   tun            up\n',
    ];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#925.1 headers indented with a tab over rows indented with spaces stay loud', withEngine(async (t, bridge) => {
    const H = '\tInterface  Speed        Mode            Port\n';
    const texts = [
        H + '        et1/36     92947        full            rx-only\n        Po6/37                  auto            tx-only\n        Po6/38                  half\n        Po6/39                  full\n        xe40       976          full            tx-only\n',
        H + '        et1/41\n        et1/42     174          auto\n',
        H + '        Po6/43                  auto            tx-only\n        et1/44\n        et1/45     7946         full\n        et1/46     67760        half            rx-only\n        0/0/47     2            half            tx-only\n        et1/48     3531         auto            tx-only\n',
    ];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#925.1 a header over tab-indented rows in one sample, written another way in others, stays loud', withEngine(async (t, bridge) => {
    const texts = [
        '\tPort         Speed  State\n\txe-0/0/40    16988  trunk\n\tTe1/0/41     53713  routed\n\txxGi0/42        86  routed\n        xe-0/0/43        2  trunk\n',
        '        Port         Speed  State\n\txxxPo6/44    53371  access\n\tTe1/0/45     95020  access\n\txxxxxxe46    67774  routed\n',
        '\tPort         Speed  State\n        xxxPo6/47      352  access\n        xPo6/48       3082  trunk\n\txxPo6/49     11287  routed\n\tTe1/0/50        11  trunk\n',
    ];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#925.1 tab-indented lines under the header that the table does not read stay loud', withEngine(async (t, bridge) => {
    const H = '        Speed                   Vlan            MTU\n';
    const texts = [
        H + '\txxxxxxxGi0/23           8               8631\n\txxxxxxxPo6/24\n\txxxxxxTe1/0/25                          6192\n',
        H + '\txxxxxTe1/0/26           65\n\txxxxxxxPo6/27\n\txxxxxTe1/0/28           8\n',
        H + '\txxxxxxGi0/29\n\txxxxxTe1/0/30                           7680\n',
    ];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#925.1 a paragraph indented with a tab and with spaces keeps its inner tabs and stays loud', withEngine(async (t, bridge) => {
    // The rows' paragraph mixes "\t" and eight spaces, so its tabs after a
    // first word are read as before #925 too, not at their stops; loud, as
    // the same rows written with spaces are.
    const text = '        Flaps                   Errors  Speed\n\n        xxxxxxxxe38\t\t 47734\tlag\n        xxxxxGi0/39                 46\n        xxxxxxxxxxe40               53\n\txxxxxGi0/41              31577\n\txxxxxTe1/0/42            52633\n';
    const { r, fail } = await check(bridge, named([text]));
    assert.equal(r.gate1.passed, false, fail);
    const twin = await check(bridge, named([lead(text)]));
    assert.equal(twin.r.gate1.passed, false, twin.fail);
}));

// #963 review r963c M1: the header written again, with a one-word line
// under one copy. The rows under that copy belong to no instance of the
// table, so its columns were never checked against them: they stay loud.
const REP_H = '        Speed           Vlan           Mode     Flaps           Interface\n';
const REP = {
    a: '\tTe1/0/37        up             710      3766                   17\n',
    b: '\txe-0/0/38       up                      3763                    8\n',
    c: '\txTe1/0/39       up                      4892                    1\n',
    d: '\tTe1/0/40        admin-down              861528                 66\n',
    e: '\tTe1/0/41        admin-down     1        57152                   8\n',
    f: '\txe-0/0/42       admin-down              429210                  1\n',
};
const REP_ONE = n => `\txxPo6/${n}\n`;

test('#925.1 a header written again with a one-word line under one copy stays loud', withEngine(async (t, bridge) => {
    const texts = [
        REP_H + REP.a + REP.b + REP.c + '\n' + REP_H + REP_ONE(49) + REP.d,
        REP_H + REP.e + REP_ONE(50) + '\n' + REP_H + REP.f,
    ];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, false, fail);
}));

test('#925.1 one sample with the header written again over a one-word line stays loud', withEngine(async (t, bridge) => {
    const text = REP_H + REP.a + REP.b + REP.c + '\n' + REP_H + REP_ONE(49) + REP.d + REP.e + REP.f;
    const { r, fail } = await check(bridge, named([text]));
    assert.equal(r.gate1.passed, false, fail);
}));

// Rows can go on past a blank line under the header. Those rows are
// read as another table with no columns of their own, by order: a row
// that leaves a middle cell empty ("e25  59  .  233086") reads its Vlan
// value as the Cost the other rows hold there. Loud before #966 only
// because the tab indent kept the rows apart; the same rows written with
// spaces passed gate 1 with that wrong value. strayDoubts (#966): a
// variable read under two of the header's columns puts its rows in
// doubt, so gate 1 fails both ways.
const PARA_H = '        Interface      Port     Cost    Vlan\n';

async function strayLoud(bridge, texts) {
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), fail);
    const twin = named(texts.map(lead));
    const t = await check(bridge, twin);
    assert.equal(t.r.gate1.passed, false, t.fail);
    assert.ok(t.r.gate1.failures.some(f => f.rule === 'position-doubt'), t.fail);
    return tpl;
}

test('#966 tab-indented rows past a blank line under the header, a middle cell empty: loud, as with spaces', withEngine(async (t, bridge) => {
    await strayLoud(bridge, [
        PARA_H + '\txTe1/0/23      4        half    27\n\tTe1/0/24       808      half    4401\n\n\txxxxxxe25      59               233086\n\txxe-0/0/26     236      auto\n\thernet1/27     714      full\n',
        PARA_H + '\txe-0/0/28      337      auto    353\n\n\txGi0/29        762      full    566\n',
        PARA_H + '\txTe1/0/30      325      full    131\n\n\txGi0/31        2        half\n\tTe1/0/32       5        full    383\n',
    ]);
}));

test('#966 rows past a blank line under the header, every cell under its own column: read as on base', withEngine(async (t, bridge) => {
    const rows = [
        ['        xTe1/0/23      4        half    27\n        Te1/0/24       808      half    4401\n', '        xxe-0/0/26     236      auto\n        hernet1/27     714      full\n'],
        ['        xe-0/0/28      337      auto    353\n', '        xGi0/29        762      full    566\n'],
        ['        xTe1/0/30      325      full    131\n', '        xGi0/31        2        half\n        Te1/0/32       5        full    383\n'],
    ];
    for (const gap of ['\n', '\nPage 2\n\n']) {
        const texts = rows.map(([a, b]) => PARA_H + a + gap + b);
        const { tpl, r, fail } = await check(bridge, named(texts));
        assert.equal(r.gate1.passed, true, fail);
        assert.equal(tpl, gc._internal.heuristicBefore(named(texts)), 'no tab: as on base');
        const vals = (await parse(bridge, tpl, texts[2])).map(x => Object.values(x).map(String).sort().join(' ')).sort();
        assert.ok(vals.includes(['2', 'half', 'xGi0/31'].sort().join(' ')), `${JSON.stringify(vals)}\n${tpl}`);
    }
}));

test('#925.1 rows past blank lines after a header copy over a one-word line are read as written, a sparse last row too', withEngine(async (t, bridge) => {
    const H = '        Status            Peer          RX-PKTS         Name\n';
    const texts = [
        H + '\txxxxxe-0/0/8      gold       \ttun            \t30\n\txxxxe-0/0/9\t  silver    \tlag\t\t1\n\n' + H + '\txxPo9/900\n\n\n\txxxxe-0/0/10      bronze\ttun\t\t3\n\txxxxxxPo6/11\t  silver    \teth\t\t698\n\txxxxxxxxe12\t  gold\t\t\t\t28\n',
        H + '\tethernet1/13\t  silver\tlag\t\t717\n\txxxxxxxxxe14\t  gold\t\tlag          \t32\n\n' + H + '\txxPo9/901\n\n\n\txxxxxxPo6/15      bronze   \teth\t\t89\n\txxxxxTe1/0/16     silver\teth\t\t83\n\txxxxxxPo6/17      silver\t\t\t54\n',
    ];
    const built = await check(bridge, named(texts));
    const { tpl, r, fail } = built;
    assert.equal(r.gate1.passed, true, `${fail}\n${tpl}`);
    await asBefore(bridge, named(texts), built);
    // The last row after the blank lines leaves a cell empty: it is a row
    // of the rows over it, never one record with the one-word line.
    for (const text of texts) {
        for (const x of await parse(bridge, tpl, text)) {
            const vals = Object.values(x).filter(v => v !== null && v !== '').map(String);
            if (vals.some(v => /^xxPo9\/90\d$/.test(v))) assert.equal(vals.length, 1, `${JSON.stringify(x)}\n${tpl}`);
        }
    }
    // The rows past the blank lines are no rows of the table, so the
    // tab indent is read as written and no value is read off by a column.
    const unseen = H + '\txxxxxxxxxxe18     gold         \teth\t\t23\n\tethernet1/19      bronze\teth        \t6\n\n' + H + '\txxPo9/902\n\n\n\tethernet1/21\t  gold\t\ttun      \t97\n';
    const want = { xxxxxxxxxxe18: ['gold', 'eth', '23'], 'ethernet1/19': ['bronze', 'eth', '6'], 'ethernet1/21': ['gold', 'tun', '97'] };
    const seen = new Set();
    for (const x of await parse(bridge, tpl, unseen)) {
        const vals = Object.values(x).filter(v => v !== null && v !== '').map(String);
        const key = vals.find(v => v in want);
        if (!key) continue;
        seen.add(key);
        assert.deepEqual(vals.filter(v => v !== key).sort(), [...want[key]].sort(), `${JSON.stringify(x)}\n${tpl}`);
    }
    assert.equal(seen.size, Object.keys(want).length, tpl);
}));

// #963 review r963e: when the tab reading is not sound for the samples
// (lastTabReading "off"), or nothing is read by it ("none"), Generate
// builds as before #925: the template, its doubts and gate 1 are those
// of generate-core/56.
const tabReading = () => gc._internal.lastTabReading();

/** plain copies a doubts list (Sets and Maps as arrays) so two can be compared. */
const plain = x => JSON.parse(JSON.stringify(x, (k, v) => (v instanceof Set || v instanceof Map ? [...v] : v)));

/** doubtsOf is the position doubts of the last build, with their pins, audits and audit heads. */
function doubtsOf(samples) {
    const d = gc.positionDoubts(samples);
    return plain({ lines: [...d], pins: d.pins, audits: d.audits, auditHeads: d.auditHeads });
}

/**
 * asBefore asserts that the tab reading was not kept for samples and that
 * their build ({tpl, r} from check) equals the build with the reading
 * forced off: the template, its position doubts, gate 1's failures and
 * every sample's records (#963 review r963f), so a fallback that leaks
 * any of the reading fails.
 */
async function asBefore(bridge, samples, { tpl, r }) {
    const fail = JSON.stringify(r.gate1.failures) + '\n' + tpl;
    assert.notEqual(tabReading(), 'on', fail);
    const doubts = doubtsOf(samples);
    const recs = [];
    for (const s of samples) recs.push(await parse(bridge, tpl, s.text));
    const off = gc._internal.heuristicBefore(samples);
    assert.equal(tpl, off, 'template');
    assert.deepEqual(doubts, doubtsOf(samples), 'position doubts');
    const rOff = await gc.checkCandidate(bridge, { samples }, off, { generator: 'heuristic' });
    assert.deepEqual(r.gate1.failures, rOff.gate1.failures, 'gate 1');
    for (const [i, s] of samples.entries()) assert.deepEqual(recs[i], await parse(bridge, off, s.text), `records of ${s.name}`);
}

test('#925.1 a second table whose header is as wide as the rows\x27 tab stays loud', withEngine(async (t, bridge) => {
    // A second table after a blank line: its header, indented with eight
    // spaces, is as wide as the first table's tab indent. Read one column
    // off before #925; loud since.
    const texts = [
        '        Errors  Mode    State  Port\n\t6/20    1417    lag    1\n\te21     68      eth    1\n\n        Name            State   Port     Duplex     Uptime\n\ternet1/13       86237   access   half          159\n\txe-0/0/14       258     access   half            8\n',
    ];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, false, fail);
    assert.ok(r.gate1.failures.some(f => f.rule === 'position-doubt'), fail);
}));

test('#925.1 headerless tab-indented rows with tabs between cells give the reading before #925', withEngine(async (t, bridge) => {
    const texts = [
        '\ti0/7         717           7         \ttx-only       22\n\tt1/8         817\t 989    \trx-only\t    8487\n\tt1/9                                  \ttx-only\t   14655\n\txxPo9/900\n\t0/10              \t1725\t\ttx-only      130\n\txxPo9/901\n\txxPo9/902\n',
        '\t0/11         87            6\t\trx-only       37\n\txxPo9/903\n\t0/12         6499\t\t\ttx-only\t       2\n\txe13                                               53756\n\te14          587          10\t\trx-only    98393\n\txxPo9/905\n\txxPo9/904\n',
    ];
    const built = await check(bridge, named(texts));
    const { r, fail } = built;
    await asBefore(bridge, named(texts), built);
    assert.equal(r.gate1.passed, false, fail);
}));

test('#925.1 headerless rows with tabs between cells and one-word lines between them pass gate 1', withEngine(async (t, bridge) => {
    // No header: nothing checks the columns the stops would give, so the
    // tabs are read as before #925.
    const texts = [
        'xxPo9/901\nxxPo9/900\nxxPo9/902\nxxxTe1/0/11              80119\t\t     1  \tbronze\nxxxxxxxxxxe12\t\t172044\t\t\t\tbronze\n',
        'xxxTe1/0/13               6474\t\t     7\t\tbronze\nxxxxxxxxxe14\t\t    61               4       \tgold\nxxPo9/905\nxxPo9/904\nxxxTe1/0/15                  9               3\t\tgold\nxxPo9/903\nxxxxxxPo6/16\t\t    14               9  \tgold\n',
        'xxxxxxe-0/0/17             182\t\t\t\tgold\nxxxxxxGi0/18                61               2\t\tsilver\nethernet1/19\t\t937255               1        \tbronze\nxxPo9/906\nxxPo9/907\nxxPo9/908\n',
    ];
    const built = await check(bridge, named(texts));
    const { r, fail } = built;
    await asBefore(bridge, named(texts), built);
    assert.equal(r.gate1.passed, true, fail);
}));

test('#925.1 a headerless run with tabs after its first word, a sparse row too, is read as before #925', withEngine(async (t, bridge) => {
    // Read at the stops, the sparse row (Po6/17, no third cell) was a
    // record of its own; the run has no header, so its tabs stay as
    // written and every row is read right.
    const texts = [
        'xxxxxe-0/0/8      gold\t\ttun\t\t30\nxxPo9/901\nxxPo9/900\nxxxxe-0/0/9       silver\tlag\t\t1\nxxxxe-0/0/10      bronze\ttun\t\t3\nxxxxxxPo6/11      silver\teth\t\t698\nxxPo9/902\nxxxxxxxxe12       gold\t\t\t\t28\n',
        'xxPo9/903\nethernet1/13      silver\tlag\t\t717\nxxPo9/904\nxxxxxxxxxe14      gold\t\tlag\t\t32\nxxPo9/905\nxxxxxxPo6/15      bronze\teth\t\t89\nxxxxxTe1/0/16     silver\teth\t\t83\nxxxxxxPo6/17      silver\t\t\t54\n',
    ];
    const built = await check(bridge, named(texts));
    const { tpl, r, fail } = built;
    await asBefore(bridge, named(texts), built);
    assert.equal(r.gate1.passed, true, fail);
    const rows = (await parse(bridge, tpl, texts[1])).filter(x => Object.values(x).map(String).includes('xxxxxxPo6/17'));
    assert.equal(rows.length, 1, tpl);
    assert.deepEqual(Object.values(rows[0]).filter(v => v !== null && v !== '').map(String).sort(), ['54', 'silver', 'xxxxxxPo6/17'], `${JSON.stringify(rows[0])}\n${tpl}`);
}));

test('#925.1 rows with a trailing tab and no tab to set at a stop are read as before #925', withEngine(async (t, bridge) => {
    // A tab at a line's end sets nothing at a stop: the build is the one
    // before #925, the template as generate-core/56 wrote it (loud).
    const H = '        Vlan        Interface           TX-PKTS\n';
    const texts = [
        H + '\txGi0/17     silver              access\n\trnet1/18 \t\n\tTe1/0/19    bronze              access\n\tGi0/20      gold\n\tTe1/0/21    silver\n',
        H + '\trnet1/22    gold\n\tGi0/23      gold                routed \t\n\txxGi0/24                        trunk \t\n\te-0/0/25                        trunk\n\tTe1/0/26 \t\n',
        H + '\tPo6/27      silver              routed\n\tTe1/0/28                        access\t\n\te-0/0/29    bronze\n\txPo6/30     gold\n',
    ];
    const built = await check(bridge, named(texts));
    const { tpl, r, fail } = built;
    await asBefore(bridge, named(texts), built);
    assert.equal(r.gate1.passed, false, fail);
    assert.equal(tpl, [
        '<group void="">', '        Vlan Interface TX-PKTS {{ _start_ }}', '</group>',
        '<group name="vlans*">', '\t{{ vlan | re("\\\\S*\\\\d\\\\S*") }} {{ tx_pkts }}', '</group>',
        '<group name="vlans_2*">', '\t{{ vlan | re("\\\\S*\\\\d\\\\S*") }} {{ interface }}', '</group>',
        '<group name="info">', '\t{{ value | re("\\\\S*\\\\d\\\\S*") }}', '\t{{ bronze_access | re("\\\\S*\\\\d\\\\S*") }} bronze access', '</group>', '',
    ].join('\n'));
}));

test('#966 tab-indented rows past a paragraph of another indent ("Page 2"), a middle cell empty: loud, as with spaces', withEngine(async (t, bridge) => {
    const texts = [
        '        Interface      Port     Cost    Vlan\n\txTe1/0/23      4        half    27\n\tTe1/0/24       808      half    4401\n\nPage 2\n\n\txxxxxxe25      59               233086\n\txxe-0/0/26     236      auto\n\thernet1/27     714      full\n',
        '        Interface      Port     Cost    Vlan\n\txe-0/0/28      337      auto    353\n\nPage 2\n\n\txGi0/29        762      full    566\n',
        '        Interface      Port     Cost    Vlan\n\txTe1/0/30      325      full    131\n\nPage 2\n\n\txGi0/31        2        half\n\tTe1/0/32       5        full    383\n',
    ];
    await strayLoud(bridge, texts);
}));

// Which lines decide it: every line of every sample, wherever it stands.
const PIN_H = '        Interface      Port     Cost    Vlan\n';
const PIN_ROWS = [
    '\txTe1/0/23      4        half    27\n\tTe1/0/24       808      half    4401\n\txe-0/0/25      59       full    233\n',
    '\txe-0/0/28      337      auto    353\n\txGi0/29        762      full    566\n',
];

test('#925.1 the tab reading holds with a line of no indent or a one-word tab-indented line after the table', withEngine(async (t, bridge) => {
    const texts = [PIN_H + PIN_ROWS[0] + '\nPage 2\n\n\txxPo9/900\n', PIN_H + PIN_ROWS[1] + '\nPage 2\n'];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(tabReading(), 'on', fail);
    assert.equal(r.gate1.passed, true, fail);
}));

test('#925.1 a tab-indented line of words before the header: read as the same input laid out with spaces', withEngine(async (t, bridge) => {
    const texts = ['\tsummary for 2 ports\n\n' + PIN_H + PIN_ROWS[0], PIN_H + PIN_ROWS[1]];
    await asTwin(bridge, named(texts), await check(bridge, named(texts)));
}));

test('#925.1 a tab-indented line of words in another sample turns the tab reading off', withEngine(async (t, bridge) => {
    const texts = [PIN_H + PIN_ROWS[0], PIN_H + PIN_ROWS[1] + '\n\n\n\tsee 2 more\n'];
    const built = await check(bridge, named(texts));
    const { fail } = built;
    await asBefore(bridge, named(texts), built);
}));

// #966 item 5 (#963 review r963f): a banner "Uptime<tab>3 days" over a
// table of tab-indented rows under a header indented with spaces. The
// banner turns the tab reading off for the whole input and the table is
// read wrong (port=up, status=10), as before #966. Rounds 4 to 10b of #966
// kept the reading a paragraph at a time; that made other inputs silent
// (review r968i), so the decision is for the whole input again (a known
// limit, below).
const BANNER_H = '        Port    Status  Vlan\n';
const BANNER_ROWS = '\tGi0/1   up      10\n\tGi0/2   down    20\n\tGi0/3   up      30\n';

test('#966.5 a tabbed banner at the margin over a tab-indented table: read as before #925', withEngine(async (t, bridge) => {
    const texts = ['Uptime\t3 days\n\n' + BANNER_H + BANNER_ROWS];
    await asBefore(bridge, named(texts), await check(bridge, named(texts)));
}));

test('#966.5 known limit: a tabbed banner at the margin over a tab-indented table is read wrong, as before #925', { todo: 'the tab reading is kept or dropped for the whole input (#963 review r963f, #966 review r968i)' }, withEngine(async (t, bridge) => {
    const texts = ['Uptime\t3 days\n\n' + BANNER_H + BANNER_ROWS];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    const rows = (await parse(bridge, tpl, texts[0])).filter(x => 'port' in x);
    assert.deepEqual(rows, [{ port: 'Gi0/1', status: 'up', vlan: 10 }, { port: 'Gi0/2', status: 'down', vlan: 20 }, { port: 'Gi0/3', status: 'up', vlan: 30 }], fail);
}));

test('#925.1 the same table with the banner laid out with spaces reads the same', withEngine(async (t, bridge) => {
    const texts = ['Uptime  3 days\n\n' + BANNER_H + BANNER_ROWS];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    const rows = (await parse(bridge, tpl, texts[0])).filter(x => Object.values(x).map(String).includes('Gi0/1'));
    assert.equal(rows.length, 1, tpl);
    assert.deepEqual(rows[0], { port: 'Gi0/1', status: 'up', vlan: 10 }, `${JSON.stringify(rows[0])}\n${tpl}`);
}));

// --- Known limits, left as they are (#925 items 2 and 6, #923 item 5) ---

// #925.1 leftover: tab-indented rows under a header indented with spaces
// are grouped by their indent as written, so the header and rows don't
// make one table and no column is pinned. Comparing indents by width
// (tried in #966) let a template line match a line of another block
// written with the header's indent, with gate 1 passing (#966 round 5).
test('#925.1 known limit: an unseen shifted row under a space-indented header with tab-indented rows', { todo: 'indents are compared as written, not by width' }, withEngine(async (t, bridge) => {
    const texts = [
        '        Peer   Duplex Native-Vlan Voice-Vlan\n\tethqk0\n\tgxiy1       0 903433\n\tpoff2  169670 6\n\tzzol3    2140 2\n\tpopw4     188 106544\n',
        '        Peer   Duplex Native-Vlan Voice-Vlan\n\tzzry5\n\tpopp6   88226 58281\n\tgxyn7     289 3\n\tzzui8       8 64456\n\tethbq9      1 94\n',
    ];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    const recs = await parse(bridge, tpl, '        Peer   Duplex Native-Vlan Voice-Vlan\n\tethw19        34123       2\n');
    for (const x of recs) assert.ok(!Object.values(x).includes(34123) || x.native_vlan === 34123, `${JSON.stringify(x)}\n${tpl}`);
}));

// #925.2 (#829 item 6): RX-PKTS at the left edge gives a group of junk
// names. Header positions are not used to find this table: fixing it
// means changing table detection.
test('#925.2 known limit: a table led by a numeric column is read under junk names', { todo: 'table detection does not find a table led by a numeric column' }, withEngine(async (t, bridge) => {
    const texts = [
        'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n12345    eth0   1500  678      up\n         eth1   9000           down\n55       eth2   1500  9        up\n',
        'RX-PKTS  NAME   MTU   TX-PKTS  STATE\n7        gi3    1500  12       up\n         gi4    9000  44       down\n',
    ];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.match(tpl, /rx_pkts/, tpl);
}));

// #925.2 (#829 item 8): a sparse first ID column. Gate 1 fails (loud),
// as on base.
test('#925.2 known limit: a sparse first ID column fails gate 1, it is not read silently wrong', withEngine(async (t, bridge) => {
    const texts = [
        'ID   NAME    MTU   STATE\n1    eth0    1500  up\n     eth1    9000  down\n3    eth2    1500  up\n',
        'ID   NAME    MTU   STATE\n     gi1     1500  up\n12   gi2     9000  down\n',
    ];
    const { r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, false, fail);
}));

// #925.6 (#831 item 2): a "#  # #" header names its columns col2/nr_nr/
// col4; the values are right (cosmetic).
test('#925.6 known limit: a "#  # #" header reads its values right under col names', withEngine(async (t, bridge) => {
    const texts = ['Port   #  # #\neth0   1  2 3\neth1   4  5 6\n', 'Port   #  # #\ngi1    7  8 9\n'];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.deepEqual(await parse(bridge, tpl, texts[1]), [{ port: 'gi1', col2: 7, nr_nr: 8, col4: 9 }], fail);
}));

// #923.5: one-word rows of a table that starts with one are "value"
// records outside the table, as on base; the table's rows are right.
test('#923.5 known limit: one-word rows above table rows are value records, the rows are read right', withEngine(async (t, bridge) => {
    const text = 'Name      Port   Mtu\nalpha\neth0      12     1500\neth1      13     9000\nbeta\neth2      14     1500\n';
    const { tpl, r, fail } = await check(bridge, named([text]));
    assert.equal(r.gate1.passed, true, fail);
    const recs = await parse(bridge, tpl, text);
    assert.deepEqual(recs.filter(x => 'value' in x), [{ value: 'alpha' }, { value: 'beta' }], fail);
    assert.deepEqual(recs.filter(x => 'name' in x).map(x => x.name), ['eth0', 'eth1', 'eth2'], fail);
}));

// #925 review leftover (as on base): a small table whose rows mix a tab
// indent and eight spaces is read with two rows run into one record
// ("name", "value" pairs) and gate 1 passes. The rows are grouped by
// their indent as written before any column is read; fixing it means
// comparing indents by width where lines are grouped, which (tried in
// #966) read lines of other blocks as rows (#966 round 5).
test('#925.1 known limit: a short table mixing tab and space indents runs rows together', { todo: 'indents are grouped as written, not by width' }, withEngine(async (t, bridge) => {
    const H = '        Port            Speed           Vlan    State\n';
    const texts = [
        H + '\tGi0/1               6           973         7\n        Gi0/2              20           59          8\n',
        H + '\tGi0/3             967           6           9\n        Gi0/4               3           5           2\n',
    ];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, `${fail}\n${tpl}`);
    const recs = await parse(bridge, tpl, texts[0]);
    assert.equal(recs.length, 2, `${JSON.stringify(recs)}\n${fail}`);
}));

// Indents of tabs alone ("\t", "\t\t") are read as written, as before.
test('#966 indents of tabs alone are read as written', withEngine(async (t, bridge) => {
    const texts = ['interface Gi0/1\n\tdescription uplink 1\n\tmtu 9000\n\t\tsub 1\ninterface Gi0/2\n\tdescription uplink 2\n\tmtu 1500\n\t\tsub 2\n'];
    const { tpl, r, fail } = await check(bridge, named(texts));
    assert.equal(r.gate1.passed, true, fail);
    assert.match(tpl, /^\tmtu \{\{/m, tpl);
}));

// #966 item 5: a tabbed banner the reading can't place, over a table it
// places. Rounds 4 to 10b of #966 kept the reading a paragraph at a time,
// the banner read as written and the table read right; that reading made
// other inputs silent (review r968i M1, M2), so it was taken out: the
// banner turns the reading off for the whole input, as before #966.
const MID_BANNER = ['Uptime\t3 days\n\n' + MID['sparse speed and duplex'][0], MID['sparse speed and duplex'][1]];

test('#966.5 a tabbed banner the reading can\x27t place turns the reading off for the table too, as before', withEngine(async (t, bridge) => {
    await asBefore(bridge, named(MID_BANNER), await check(bridge, named(MID_BANNER)));
}));

test('#966.5 known limit: a tabbed banner the reading can\x27t place leaves the reading on for the table', { todo: 'the tab reading is kept or dropped for the whole input (review r968i)' }, withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, named(MID_BANNER));
    assert.equal(tabReading(), 'on', fail);
    assert.equal(r.gate1.passed, true, fail);
    const bare = await check(bridge, named(MID['sparse speed and duplex']));
    const recs = (await parse(bridge, tpl, MID_BANNER[0])).filter(x => 'fan' in x);
    assert.deepEqual(recs, await parse(bridge, bare.tpl, MID['sparse speed and duplex'][0]), fail);
}));

// #966 item 5 (review r968f M2): one table indented with eight spaces in
// two samples and with a tab in the third, a tab inside its rows. Read a
// paragraph at a time (#966 rounds 4 to 10b), it was two groups, one per
// indent, gate 1 passed, and an unseen row (an empty Duplex cell with
// Errors) was lost. A line the reading can't place turns it off for the
// whole input, as on base: loud.
const MIXED_LEAD = [
    '        Cost          Duplex    Speed           Errors\n        xxxxxxe17     trunk\tno-shut     \t287\n        Te1/0/18      access\trx-only\n        xxGi0/19      access\trx-only\t\t307\n',
    '        Cost          Duplex    Speed           Errors\n        xxTe1/0/20        \trx-only\n        xxTe1/0/21    access\trx-only\t\t8\n        xTe1/0/22     trunk\ttx-only\n        xxe-0/0/23\t\tno-shut\n',
    '\tCost          Duplex    Speed           Errors\n\txxxxGi0/24    access   \tno-shut\t\t3\n\txxxxGi0/25    access   \trx-only\n\txxxxxxe26     trunk\ttx-only        \t24\n',
];

test('#966.5 one table indented with spaces in two samples and with a tab in a third stays loud', withEngine(async (t, bridge) => {
    const samples = named(MIXED_LEAD);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.equal(tabReading(), 'off', fail);
    assert.equal(tpl, gc._internal.heuristicBefore(samples), fail);
}));

// The same table with no indent at all in the first two samples and a
// tab in the third: a row with no indent is not tab-led either. It was
// two groups again, gate 1 passing, an unseen row lost (review r968g
// M2b); it falls back as above and stays loud, as on base.
const NONE_LEAD = [MIXED_LEAD[0].replace(/^ {8}/gm, ''), MIXED_LEAD[1].replace(/^ {8}/gm, ''), MIXED_LEAD[2]];

test('#966.5 one table with no indent in two samples and a tab in a third stays loud', withEngine(async (t, bridge) => {
    const samples = named(NONE_LEAD);
    const { tpl, r, fail } = await check(bridge, samples);
    assert.equal(r.gate1.passed, false, fail);
    assert.equal(tabReading(), 'off', fail);
    assert.equal(tpl, gc._internal.heuristicBefore(samples), fail);
}));
