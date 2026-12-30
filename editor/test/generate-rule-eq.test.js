// Tests for #1002 (#1000 item 1): a header's rule line of "=" runs
// ("====  ========") or of dash runs joined by "+" ("----+--------") marks
// its columns as a rule of dash runs split by spaces does (#770 item 5):
// each run is one column, a "+" sits between two. A row read apart from
// those columns (a two-word name read as fixed text or as two values, a
// column frozen) is put in doubt, so gate 1 fails; rows read in their
// columns pass as before. By positions alone. Run from the repo root:
//   node --test editor/test/*.test.js
// The inputs are invented (made-up names, documentation-range addresses).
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
            const vals = Object.values(x);
            if (vals.some(v => v === null || typeof v !== 'object')) out.push(x);
            vals.filter(v => v && typeof v === 'object').forEach(walk);
        }
    };
    walk(data);
    return out;
}

/**
 * STYLES turns a rule line of dash runs split by spaces into the other
 * forms: "=" runs split by the same spaces, and dash runs joined by "+"
 * (the first space of each gap a "+", the rest dashes).
 */
const STYLES = {
    '= runs': r => r.replace(/-/g, '='),
    '-+- rule': r => r.replace(/ +/g, (gap, at) => (at === 0 ? gap : '+' + '-'.repeat(gap.length - 1))).replace(/^( *)\+/, '$1'),
};
const isDashRule = l => /^ *-+(?: +-+)+ *$/.test(l);
const restyle = (ls, style) => ls.map(l => (isDashRule(l) ? STYLES[style](l) : l));

const HEAD = [
    'Id   Name                 Type     Protocol         PID     Active IVL/SVL Mgmt',
    '---- -------------------- -------- ---------------- ------- ------ ------- ----',
];

/** vlans is a VLAN table's lines: rows [id, name, mgmt, ports], each with a "\tPort Members:" line under it when members is set. */
function vlans(rows, members = true) {
    const out = [...HEAD];
    rows.forEach(([id, name, mgmt, ports]) => {
        out.push(`${String(id).padEnd(5)}${name.padEnd(21)}Port     None             0x0000  Yes    IVL     ${mgmt}`);
        if (members) out.push(`\tPort Members: ${ports}`);
    });
    out.push(`Total VLANs: ${rows.length}`);
    return out;
}

const ONE_WORD = [[1, 'Default', 'No', 'NONE'], [20, 'Lab_Users', 'No', '5-10,47'], [40, 'Voice', 'Yes', '14,48']];
const TWO_WORDS = [[1, 'VLAN #1', 'No', 'NONE'], [2, 'Dead_VLAN', 'No', '17-42'], [17, 'Network_Services', 'No', '5-10,47'],
    [27, 'Lab_Mgmt', 'Yes', '1,11,13'], [300, 'Trusted Wifi', 'No', '3-4,47'], [301, 'Untrusted Wifi', 'No', '11,13'],
    [477, 'VM Environment', 'No', '2,15'], [999, 'Native_VLAN', 'No', 'NONE']];

test('#1002: the rule forms keep the dash rule\'s positions', () => {
    const r = HEAD[1];
    for (const style of Object.keys(STYLES)) {
        const x = STYLES[style](r);
        assert.equal(x.length, r.length, style);
        assert.ok(!isDashRule(x), style);
    }
    assert.equal(STYLES['-+- rule']('----  ------'), '----+-------');
});

for (const style of Object.keys(STYLES)) {
    test(`#1002: a row with a two-word name read as fixed text, under a ${style}, fails gate 1`, withEngine(async (t, bridge) => {
        // Before: "{{ guest }} Guest Access Port None … No": the name and
        // Mgmt values lost, the Id named "guest", gate 1 passing.
        const ls = restyle(vlans([ONE_WORD[0], ONE_WORD[1], [30, 'Guest Access', 'No', '3-4,11-13'], ONE_WORD[2]]), style);
        const { r, fail } = await check(bridge, named([lines(...ls)]));
        assert.equal(r.gate1.passed, false, fail);
        assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), fail);
        assert.ok(r.gate1.failures.some(f => f.lines.includes(7)), fail);
    }));

    test(`#1002: rows whose two-word names are read as two values in one column, under a ${style}, fail gate 1`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([lines(...restyle(vlans(TWO_WORDS), style))]));
        assert.equal(r.gate1.passed, false, fail);
        assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), fail);
        assert.ok(r.gate1.failures.some(f => f.lines.includes(11)), fail);
    }));

    test(`#1002: rows whose columns of one value each are read as fixed text, under a ${style}, fail gate 1`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([lines(...restyle(vlans(ONE_WORD), style))]));
        assert.equal(r.gate1.passed, false, fail);
        assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), fail);
    }));

    test(`#1002: rows read in their columns, with lines under them, under a ${style}, pass as before`, withEngine(async (t, bridge) => {
        const ls = restyle(['Id   Address          PID     Count', '---- ---------------- ------- -----',
            '1    192.0.2.1        0x0000  10', '\tPort Members: NONE',
            '20   192.0.2.20       0x0800  7', '\tPort Members: 5-10,47',
            '40   198.51.100.4     0x86dd  0', '\tPort Members: 14,48'], style);
        const { r, fail } = await check(bridge, named([lines(...ls)]));
        assert.equal(r.gate1.passed, true, fail);
        const recs = records(r.samples[0].output);
        assert.ok(recs.some(x => Object.values(x).includes('192.0.2.20') && Object.values(x).includes('0x0800') && Object.values(x).includes(7)), fail);
    }));

    test(`#1002: the same table with no lines under its rows, under a ${style}, is read by its header, two-word name whole`, withEngine(async (t, bridge) => {
        const ls = restyle(vlans([ONE_WORD[0], [30, 'Guest Access', 'No'], ONE_WORD[2]], false), style);
        const { r, fail } = await check(bridge, named([lines(...ls)]));
        assert.equal(r.gate1.passed, true, fail);
        assert.ok(records(r.samples[0].output).some(x => Object.values(x).includes('Guest Access') && Object.values(x).includes(30)), fail);
    }));

    test(`#1002: a header cell of two words over one run of a ${style}, two values under it, is as before`, withEngine(async (t, bridge) => {
        const ls = restyle(['Port State   Speed', '----------   -----', 'Gi1 up       1000', '\tdesc: uplink',
            'Gi2 down     100', '\tdesc: spare', 'Gi3 up       10', '\tdesc: lab'], style);
        const { r, fail } = await check(bridge, named([lines(...ls)]));
        assert.equal(r.gate1.passed, true, fail);
    }));

    test(`#1002: two tables stacked, each under a ${style}, each read in its own columns, pass`, withEngine(async (t, bridge) => {
        const ls = restyle(['Port          Status', '------------  ------', 'Gi1/1         up', 'Gi1/2         down', 'Gi1/3         up',
            'Vlan Name     State', '---- -------  -----', '10   users    active', '20   voice    active', '30   lab      suspend'], style);
        const { r, fail } = await check(bridge, named([lines(...ls)]));
        assert.equal(r.gate1.passed, true, fail);
        assert.ok(records(r.samples[0].output).some(x => Object.values(x).includes('users') && Object.values(x).includes(10)), fail);
    }));

    test(`#1002: rows split in one column after a separator ${style} fail gate 1; in their columns they pass`, withEngine(async (t, bridge) => {
        const UPTIME = restyle(['Peer        Uptime               State', '----------  -------------------  -----', '192.0.2.1   12:01:02             up', '192.0.2.2   13:01:02             up'], style);
        const bad = await check(bridge, named([lines(...UPTIME, UPTIME[1], '192.0.2.3   1087 days, 21:24:36  down', '192.0.2.4   87 days, 01:24:36    down')]));
        assert.equal(bad.r.gate1.passed, false, bad.fail);
        assert.ok(bad.r.gate1.failures.some(f => f.rule === 'position-doubt'), bad.fail);
        const good = await check(bridge, named([lines(...UPTIME, UPTIME[1], '192.0.2.3   11:24:36             down', '192.0.2.4   01:24:36             down')]));
        assert.equal(good.r.gate1.passed, true, good.fail);
    }));
}

test('#1002: a rule mixing "=" and "-" runs, or with "+" at an end, is no column rule (as before)', () => {
    // Each would be a guess at the columns: no doubt, as before.
    const rows = vlans([ONE_WORD[0], ONE_WORD[1], [30, 'Guest Access', 'No', '3-4,11-13'], ONE_WORD[2]]).slice(2);
    const mixed = HEAD[1].replace(/-+/g, (run, at) => (at % 2 ? run.replace(/-/g, '=') : run));
    for (const rule of [mixed, '+' + HEAD[1].slice(1).replace(/ /g, '+'), HEAD[1].replace(/ /g, '+') + '+']) {
        assert.equal(gc.positionDoubts(named([lines(HEAD[0], rule, ...rows)])).length, 0, rule);
    }
});

// (#1003 review r1003a: under a rule of dash runs split by spaces, a line
// of "=" runs, or of runs joined by "+", is one of the table's lines, as
// on generate-core/63: it doesn't end the rows, and the rows below it stay
// checked.)
const SEP_TABLE = sep => [
    'Id   Name                 Mode     Mgmt',
    '---- -------------------- -------- ----',
    '1    Default              access   No',
    '\tPort Members: NONE',
    sep,
    '20   Lab_Users            trunk    Yes',
    '\tPort Members: 5-10,47',
    '30   Guest Access         access   No',
    '\tPort Members: 3-4',
    '40   Voice                trunk    Yes',
    '\tPort Members: 14,48',
    '50   Printers             access   No',
    '\tPort Members: 22',
];
for (const [what, sep] of [
    ['"=" runs of the same spans', '==== ==================== ======== ===='],
    ['fewer "=" runs', '==== ===================='],
    ['runs joined by "+", of other spans', '----+--------------------+-------------'],
]) {
    test(`#1003: under a dash rule, a line of ${what} doesn't end the rows: "Guest Access" read as fixed text below it fails gate 1`, withEngine(async (t, bridge) => {
        const { r, fail } = await check(bridge, named([lines(...SEP_TABLE(sep))]));
        assert.equal(r.gate1.passed, false, fail);
        assert.ok(r.gate1.failures.every(f => f.rule === 'position-doubt'), fail);
        assert.ok(r.gate1.failures.some(f => f.lines.includes(8)), fail);
    }));
}
