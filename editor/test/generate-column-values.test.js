// Tests for the Generate heuristic: fixed-width tables whose template
// passed gate 1 with values under the wrong names (#693, #694, #692).
// Run from the repo root:
//   node --test editor/test/*.test.js
// Every sample is invented: documentation IPs and made-up names.
//
// A missing field is acceptable; a wrong value is not. Each test reads
// the samples with the template made from them and asserts every record
// is part of one row of truth: no value under another column's name.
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

/** records is every object in a parse's output that has the key field. */
function records(out, key) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            // (A group named like its key column holds records, not a value.)
            if (key in x && (x[key] === null || typeof x[key] !== 'object')) found.push(x);
            Object.values(x).forEach(v => typeof v === 'object' && walk(v));
        }
    };
    walk(out);
    return found;
}

/**
 * partOfTruth asserts that each record of every sample is part of one row
 * of truth (an empty value may stand for a missing one) and returns, per
 * sample, the rows of truth (their indexes) some record was part of.
 */
function partOfTruth(r, truth, key, tpl) {
    return r.samples.map(s => {
        const seen = new Set();
        records(s.output, key).forEach(rec => {
            const fits = truth.map((want, k) => ({ want, k })).filter(({ want }) => Object.entries(rec).every(([f, v]) => (want[f] === undefined && v === '') || String(v) === String(want[f])));
            assert.ok(fits.length > 0, `a record part of no row: ${JSON.stringify(rec)}\n${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 600)}`);
            fits.forEach(({ k }) => seen.add(k));
        });
        return seen;
    });
}

async function run(bridge, samples, tpl) {
    return gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
}

test('two samples whose headers hold the same words in other places: each column keeps its own name (#693)', withEngine(async (t, bridge) => {
    // The same widths, Speed and Duplex swapped: renaming B's columns by
    // the place their cells start read B's duplex as speed.
    const samples = [sample('a', [
        'Port      Speed   Duplex  Vlan',
        'Gi0/1     1000    full    10',
        'Gi0/2     100     half    20',
        'Gi0/3     1000    full    30',
    ]), sample('b', [
        'Port      Duplex  Speed   Vlan',
        'Gi0/4     full    1000    40',
        'Gi0/5     half    100     50',
        'Gi0/6     full    10      60',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const truth = [
        { port: 'Gi0/1', speed: '1000', duplex: 'full', vlan: 10 },
        { port: 'Gi0/2', speed: '100', duplex: 'half', vlan: 20 },
        { port: 'Gi0/3', speed: '1000', duplex: 'full', vlan: 30 },
        { port: 'Gi0/4', speed: '1000', duplex: 'full', vlan: 40 },
        { port: 'Gi0/5', speed: '100', duplex: 'half', vlan: 50 },
        { port: 'Gi0/6', speed: '10', duplex: 'full', vlan: 60 },
    ];
    partOfTruth(r, truth, 'port', tpl);
    assert.equal(r.gate1.passed, true, tpl);
    // (The words name the columns: both samples' rows are read whole.)
    r.samples.forEach(s => records(s.output, 'port').forEach(rec => assert.ok('speed' in rec && 'duplex' in rec, JSON.stringify(rec))));
}));

test('a header of other words over a column renamed by place still takes its own name: only the same words in other places map by word (#693)', withEngine(async (t, bridge) => {
    // B renames "Cnt" "Count" in the same place: still one column.
    // ("Vlan" and "VLAN-ID" or "VLAN No" are two columns since #796.)
    const samples = [sample('a', [
        'Port      Speed   Duplex  Cnt',
        'Gi0/1     1000    full    10',
        'Gi0/2     100     half    20',
    ]), sample('b', [
        'Port      Speed   Duplex  Count',
        'Gi0/4     1000    full    40',
        'Gi0/5     100     half    50',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, tpl);
    const all = r.samples.flatMap(s => records(s.output, 'port'));
    assert.equal(all.length, 4, tpl);
    all.forEach(rec => assert.ok('cnt' in rec, JSON.stringify(rec)));
}));

test('two fixed-width tables in one sample under headers of the same first word and width: no row is read with the other table\'s names (#694)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name               Status       Vlan',
        'Gi0/1     uplink-a           connected    10',
        'Gi0/2     lab bench          connected    20',
        'Gi0/3                        notconnect   1',
        '',
        'Port      Speed   Duplex  Type',
        'Gi0/1     1000    full    copper link',
        'Gi0/2     100     half    SFP',
        'Gi0/3     auto    auto    Not Present',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const truth = [
        { port: 'Gi0/1', name: 'uplink-a', status: 'connected', vlan: 10 },
        { port: 'Gi0/2', name: 'lab bench', status: 'connected', vlan: 20 },
        { port: 'Gi0/3', status: 'notconnect', vlan: 1 },
        { port: 'Gi0/1', speed: '1000', duplex: 'full', type: 'copper link' },
        { port: 'Gi0/2', speed: '100', duplex: 'half', type: 'SFP' },
        { port: 'Gi0/3', speed: 'auto', duplex: 'auto', type: 'Not Present' },
    ];
    const [seen] = partOfTruth(r, truth, 'port', tpl);
    // (Some rows of each table are read.)
    assert.ok([0, 1, 2].some(k => seen.has(k)) && [3, 4, 5].some(k => seen.has(k)), `${[...seen]}\n${tpl}`);
}));

test('a "~~~~" rule run under a two-word header is one column: "Time Stamp" is one value (#692)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'SNo. Label/ID    User      Line                Client      Time Stamp',
        '~~~~ ~~~~~~~~    ~~~~      ~~~~                ~~~~~~      ~~~~~~~~~~',
        '1    1000000021  alice     vty0:node0_RSP0_CP  CLI         Tue Jun  7 14:42:19 2016',
        '2    1000000020  bob       vty1:node0_RSP0_CP  CLI         Mon Jun  6 09:15:02 2016',
        '3    1000000019  carol     con0_RSP0_CP        Rollback    Fri May 27 18:01:44 2016',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const truth = [
        { sno: 1, label_id: 1000000021, user: 'alice', line_value: 'vty0:node0_RSP0_CP', client: 'CLI', time_stamp: 'Tue Jun  7 14:42:19 2016' },
        { sno: 2, label_id: 1000000020, user: 'bob', line_value: 'vty1:node0_RSP0_CP', client: 'CLI', time_stamp: 'Mon Jun  6 09:15:02 2016' },
        { sno: 3, label_id: 1000000019, user: 'carol', line_value: 'con0_RSP0_CP', client: 'Rollback', time_stamp: 'Fri May 27 18:01:44 2016' },
    ];
    const [seen] = partOfTruth(r, truth, 'sno', tpl);
    assert.equal(seen.size, 3, tpl);
    assert.equal(r.gate1.passed, true, `${JSON.stringify(r.gate1.failures).slice(0, 600)}\n${tpl}`);
}));

// ---------------------------------------------------- review of #753

/**
 * noSilentWrong: a template that passes gate 1 reads every record as part
 * of one row of truth (per sample: truths[i] for sample i). A wrong value
 * is acceptable only when gate 1 fails.
 */
function noSilentWrong(r, truths, key, tpl) {
    if (!r.gate1.passed) return null;
    return r.samples.map((s, i) => {
        const truth = truths[i];
        const seen = new Set();
        records(s.output, key).forEach(rec => {
            const fits = truth.map((want, k) => ({ want, k })).filter(({ want }) => Object.entries(rec).every(([f, v]) => (want[f] === undefined && v === '') || String(v) === String(want[f])));
            assert.ok(fits.length > 0, `gate 1 passes with a record part of no row (sample ${i}): ${JSON.stringify(rec)}\n${tpl}`);
            fits.forEach(({ k }) => seen.add(k));
        });
        return seen;
    });
}

test('two samples whose word-only columns are swapped, same widths: no silent wrong value (#693 review)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name      Descr     Vlan',
        'Gi0/1     alpha     uplink    10',
        'Gi0/2     beta      printer   20',
        'Gi0/3     gamma     desk      30',
    ]), sample('b', [
        'Port      Descr     Name      Vlan',
        'Gi0/4     camera    delta     40',
        'Gi0/5     phone     omega     50',
        'Gi0/6     kiosk     sigma     60',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    noSilentWrong(r, [[
        { port: 'Gi0/1', name: 'alpha', descr: 'uplink', vlan: 10 },
        { port: 'Gi0/2', name: 'beta', descr: 'printer', vlan: 20 },
        { port: 'Gi0/3', name: 'gamma', descr: 'desk', vlan: 30 },
    ], [
        { port: 'Gi0/4', name: 'delta', descr: 'camera', vlan: 40 },
        { port: 'Gi0/5', name: 'omega', descr: 'phone', vlan: 50 },
        { port: 'Gi0/6', name: 'sigma', descr: 'kiosk', vlan: 60 },
    ]], 'port', tpl);
}));

test('two samples whose word-only columns are swapped, other widths: no silent wrong value (#693 review)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name      Descr     Vlan',
        'Gi0/1     alpha     uplink    10',
        'Gi0/2     beta      printer   20',
        'Gi0/3     gamma     desk      30',
    ]), sample('b', [
        'Port    Descr       Name        Vlan',
        'Gi0/4   camera      delta       40',
        'Gi0/5   phone       omega       50',
        'Gi0/6   kiosk       sigma       60',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    noSilentWrong(r, [[
        { port: 'Gi0/1', name: 'alpha', descr: 'uplink', vlan: 10 },
        { port: 'Gi0/2', name: 'beta', descr: 'printer', vlan: 20 },
        { port: 'Gi0/3', name: 'gamma', descr: 'desk', vlan: 30 },
    ], [
        { port: 'Gi0/4', name: 'delta', descr: 'camera', vlan: 40 },
        { port: 'Gi0/5', name: 'omega', descr: 'phone', vlan: 50 },
        { port: 'Gi0/6', name: 'sigma', descr: 'kiosk', vlan: 60 },
    ]], 'port', tpl);
}));

test('an abbreviated header word in another place is the same column moved: "Dplx Spd" against "Speed Duplex" (#693 review)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Dplx    Spd     Vlan',
        'Gi0/1     full    1000    10',
        'Gi0/2     half    100     20',
        'Gi0/3     full    1000    30',
    ]), sample('b', [
        'Port      Speed   Duplex  Vlan',
        'Gi0/4     1000    full    40',
        'Gi0/5     100     half    50',
        'Gi0/6     10      full    60',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const seen = noSilentWrong(r, [[
        { port: 'Gi0/1', dplx: 'full', spd: 1000, vlan: 10 },
        { port: 'Gi0/2', dplx: 'half', spd: 100, vlan: 20 },
        { port: 'Gi0/3', dplx: 'full', spd: 1000, vlan: 30 },
    ], [
        { port: 'Gi0/4', speed: 1000, duplex: 'full', vlan: 40 },
        { port: 'Gi0/5', speed: 100, duplex: 'half', vlan: 50 },
        { port: 'Gi0/6', speed: 10, duplex: 'full', vlan: 60 },
    ]], 'port', tpl);
    // (The types tell these columns apart: both samples are read whole.)
    assert.ok(seen && seen.every(s => s.size === 3), `${JSON.stringify(r.gate1.failures).slice(0, 400)}\n${tpl}`);
}));

test('two word-only tables in one sample under headers of the same first word and width: no silent wrong value (#694 review)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Port      Name      Status    Vlan',
        'Gi0/1     uplink    up        10',
        'Gi0/2     printer   down      20',
        'Gi0/3     desk      up        30',
        '',
        'Port      Duplex    Mode      Vlan',
        'Gi0/1     full      access    10',
        'Gi0/2     half      trunk     20',
        'Gi0/3     full      access    30',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    noSilentWrong(r, [[
        { port: 'Gi0/1', name: 'uplink', status: 'up', vlan: 10 },
        { port: 'Gi0/2', name: 'printer', status: 'down', vlan: 20 },
        { port: 'Gi0/3', name: 'desk', status: 'up', vlan: 30 },
        { port: 'Gi0/1', duplex: 'full', mode: 'access', vlan: 10 },
        { port: 'Gi0/2', duplex: 'half', mode: 'trunk', vlan: 20 },
        { port: 'Gi0/3', duplex: 'full', mode: 'access', vlan: 30 },
    ]], 'port', tpl);
}));

test('two samples whose headers differ in a numeric column\'s name: the rows of one are never read with the other\'s names (#753 review, link-aggregation)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Remote:',
        '  Actor            Priority Index    Oper-Key  Flag',
        '  XGE1/0/1         32768    47       9         {ACDEF}',
        '  XGE1/0/2         32768    252      9         {ACDEF}',
    ]), sample('b', [
        'Remote:',
        '  Actor            Partner Priority Oper-Key  Flag',
        '  GE0/0/0          21      32768    7         {ACDEF}',
        '  GE0/0/1          23      32768    7         {ACDEF}',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    noSilentWrong(r, [[
        { actor: 'XGE1/0/1', priority: 32768, index: 47, oper_key: 9, flag: '{ACDEF}' },
        { actor: 'XGE1/0/2', priority: 32768, index: 252, oper_key: 9, flag: '{ACDEF}' },
    ], [
        { actor: 'GE0/0/0', partner: 21, priority: 32768, oper_key: 7, flag: '{ACDEF}' },
        { actor: 'GE0/0/1', partner: 23, priority: 32768, oper_key: 7, flag: '{ACDEF}' },
    ]], 'actor', tpl);
}));

test('two samples whose headers differ only in a unit: no value under the other unit (#753 review, show ip arp)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Address         Age (min)  Hardware Addr   Interface',
        '192.0.2.1             0    0011.2233.4401  Vlan101',
        '192.0.2.2            12    0011.2233.4402  Vlan102',
        '192.0.2.3             4    0011.2233.4403  Vlan103',
    ]), sample('b', [
        'Address         Age (sec)       Hardware Addr   Interface',
        '198.51.100.1    0               0011.2233.5501  Vlan1',
        '198.51.100.2    75              0011.2233.5502  Vlan2',
        '198.51.100.3    160             0011.2233.5503  Vlan3',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    noSilentWrong(r, [[
        { address: '192.0.2.1', age_min: 0, hardware_addr: '0011.2233.4401', interface: 'Vlan101' },
        { address: '192.0.2.2', age_min: 12, hardware_addr: '0011.2233.4402', interface: 'Vlan102' },
        { address: '192.0.2.3', age_min: 4, hardware_addr: '0011.2233.4403', interface: 'Vlan103' },
    ], [
        { address: '198.51.100.1', age_sec: 0, hardware_addr: '0011.2233.5501', interface: 'Vlan1' },
        { address: '198.51.100.2', age_sec: 75, hardware_addr: '0011.2233.5502', interface: 'Vlan2' },
        { address: '198.51.100.3', age_sec: 160, hardware_addr: '0011.2233.5503', interface: 'Vlan3' },
    ]], 'address', tpl);
}));

test('a rule run under two header words whose values start under each word is two columns (#753 review)', withEngine(async (t, bridge) => {
    for (const rule of ['~', '-']) {
        const samples = [sample('a', [
            'Port      Admin Oper   Vlan',
            `${rule.repeat(4)}      ${rule.repeat(10)}   ${rule.repeat(4)}`,
            'Gi0/1     up    up     10',
            'Gi0/2     down  down   20',
            'Gi0/3     up    down   30',
        ])];
        const tpl = gc.heuristicTemplate(samples);
        const r = await run(bridge, samples, tpl);
        const [seen] = partOfTruth(r, [
            { port: 'Gi0/1', admin: 'up', oper: 'up', vlan: 10 },
            { port: 'Gi0/2', admin: 'down', oper: 'down', vlan: 20 },
            { port: 'Gi0/3', admin: 'up', oper: 'down', vlan: 30 },
        ], 'port', tpl);
        assert.equal(seen.size, 3, tpl);
        assert.equal(r.gate1.passed, true, `${rule}: ${JSON.stringify(r.gate1.failures).slice(0, 400)}\n${tpl}`);
    }
}));

test('a header with one cell renamed at other widths is another table: no value under the other header\'s name (#753 review 2b, display interface brief)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'Interface            Link Protocol Main IP         Description',
        'Vlan10               UP   UP       192.0.2.1       uplink one',
        'Vlan20               DOWN DOWN     192.0.2.2',
    ]), sample('b', [
        'Interface            Link Protocol Primary IP        Description',
        'Vlan30               UP   UP       198.51.100.1      lab',
        'Vlan40               UP   UP       198.51.100.2      desk two',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    noSilentWrong(r, [[
        { interface: 'Vlan10', link: 'UP', protocol: 'UP', main_ip: '192.0.2.1', description: 'uplink one' },
        { interface: 'Vlan20', link: 'DOWN', protocol: 'DOWN', main_ip: '192.0.2.2' },
    ], [
        { interface: 'Vlan30', link: 'UP', protocol: 'UP', primary_ip: '198.51.100.1', description: 'lab' },
        { interface: 'Vlan40', link: 'UP', protocol: 'UP', primary_ip: '198.51.100.2', description: 'desk two' },
    ]], 'interface', tpl);
}));

test('a group a table split adds takes the last suffix: the next table keeps its name (#753 review)', () => {
    // (Swapped columns across samples: a group each. "Port Flag Count" is
    // ports_2 with no split, and stays so.)
    const tpl = gc.heuristicTemplate([sample('a', [
        'Port      Speed   Duplex  Vlan',
        'Gi0/1     1000    full    10',
        'Gi0/2     100     half    20',
        '',
        'Port   Flag Count',
        'Gi0/1  A    3',
        'Gi0/2  B    7',
    ]), sample('b', [
        'Port      Duplex  Speed   Vlan',
        'Gi0/4     full    1000    40',
        'Gi0/5     half    100     50',
        '',
        'Port   Flag Count',
        'Gi0/4  C    5',
    ])]);
    assert.match(tpl, /<group name="ports_2\*">\n\{\{ port[^\n]*\}\} \{\{ flag/, tpl);
    assert.match(tpl, /<group name="ports_3\*">\n\{\{ port[^\n]*\}\} \{\{ duplex/, tpl);
});

test('a rule run under two header words stays one column when a value runs on one space apart: "DSE Location" over "[0 ,0 ,0 ]" (#753 review)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        'AP Name       Slots  DSE Location',
        '------------  -----  --------------',
        'lab-ap-1      3       [0 ,0 ,0 ]',
        'lab-ap-2      2       [1 ,2 ,0 ]',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const [seen] = partOfTruth(r, [
        { ap_name: 'lab-ap-1', slots: 3, dse_location: '[0 ,0 ,0 ]' },
        { ap_name: 'lab-ap-2', slots: 2, dse_location: '[1 ,2 ,0 ]' },
    ], 'ap_name', tpl);
    assert.equal(seen.size, 2, tpl);
}));

test('a rule run under a multi-word header over a right-aligned value stays one column, named from every word (#753 review, show dmvpn)', () => {
    const tpl = gc.heuristicTemplate([sample('a', [
        ' # Ent  Peer NBMA Addr Peer Tunnel Add State  UpDn Tm Attrb',
        ' ----- --------------- --------------- ----- -------- -----',
        '     1 192.0.2.3            198.51.100.1    UP 03:19:46     S',
        '     1 192.0.2.170          198.51.100.2  NHRP    48w0d     S',
    ])]);
    assert.match(tpl, /\{\{ peer_tunnel_add\b/, tpl);
});

// ------------------------------------------------- review 2 of #753

test('a rule run over a date column is one column: the day\'s padding is no column edge (#753 review 2)', withEngine(async (t, bridge) => {
    for (const rule of ['-', '~']) {
        for (const [head, vals] of [
            ['Last Change', ['Jan  5 10:00:01', 'Feb  6 11:00:02']],
            ['Last Seen  ', ['Jan  5 10:00:01', 'Feb 16 11:00:02']],
            ['User Name  ', ['Bob  Smith', 'Ann  Lee']],
            ['Card Type        ', ['ASR  9K Line Card', 'ASR  9K RSP']],
        ]) {
            const w = Math.max(head.trim().length, ...vals.map(v => v.length));
            const samples = [sample('a', [
                `Port   Status  ${head.trim()}`,
                `${rule.repeat(6)} ${rule.repeat(7)} ${rule.repeat(w)}`,
                `Gi0/1  up      ${vals[0]}`,
                `Gi0/2  down    ${vals[1]}`,
            ])];
            const tpl = gc.heuristicTemplate(samples);
            const r = await run(bridge, samples, tpl);
            const name = head.trim().toLowerCase().replace(/ /g, '_');
            const seen = noSilentWrong(r, [[
                { port: 'Gi0/1', status: 'up', [name]: vals[0] },
                { port: 'Gi0/2', status: 'down', [name]: vals[1] },
            ]], 'port', tpl);
            assert.ok(seen && seen[0].size === 2, `${rule} ${head}: ${JSON.stringify(r.gate1.failures).slice(0, 300)}\n${tpl}`);
        }
    }
}));

test('a rule run over a date column, two samples: one column in both (#753 review 2)', withEngine(async (t, bridge) => {
    const samples = ['a', 'b'].map((n, i) => sample(n, [
        'Port   Status  Last Change',
        '------ ------- ----------------',
        `Gi0/${i * 2 + 1}  up      Jan  5 10:00:0${i}`,
        `Gi0/${i * 2 + 2}  down    Feb  6 11:00:0${i}`,
    ]));
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    const seen = noSilentWrong(r, [[
        { port: 'Gi0/1', status: 'up', last_change: 'Jan  5 10:00:00' },
        { port: 'Gi0/2', status: 'down', last_change: 'Feb  6 11:00:00' },
    ], [
        { port: 'Gi0/3', status: 'up', last_change: 'Jan  5 10:00:01' },
        { port: 'Gi0/4', status: 'down', last_change: 'Feb  6 11:00:01' },
    ]], 'port', tpl);
    assert.ok(seen && seen.every(x => x.size === 2), tpl);
}));

for (const [label, a, b, rowsA, rowsB] of [
    // A different column by place, values of another kind.
    ['Status against Speed', ['Port      Vlan    Status', 'up', 'down'], ['Port      Vlan    Speed', '1000', '100'], 'status', 'speed'],
    // Word against word at other widths (at the same widths, a rename
    // as on base: the known risk, #753 review 2b).
    ['Proto against Media, other widths', ['Port      Vlan    Proto', 'tcp', 'udp'], ['Port      Vlan      Media', 'sfp', 'rj45'], 'proto', 'media'],
]) {
    test(`a one-cell rename by place of another column is no rename: ${label} (#753 review 2a)`, withEngine(async (t, bridge) => {
        const pad = h => ' '.repeat(h.lastIndexOf(' ') + 1 - 'Gi0/1     10'.length);
        const samples = [sample('a', [
            a[0], `Gi0/1     10${pad(a[0])}${a[1]}`, `Gi0/2     20${pad(a[0])}${a[2]}`,
        ]), sample('b', [
            b[0], `Gi0/3     30${pad(b[0])}${b[1]}`, `Gi0/4     40${pad(b[0])}${b[2]}`,
        ])];
        const tpl = gc.heuristicTemplate(samples);
        const r = await run(bridge, samples, tpl);
        noSilentWrong(r, [[
            { port: 'Gi0/1', vlan: 10, [rowsA]: a[1] }, { port: 'Gi0/2', vlan: 20, [rowsA]: a[2] },
        ], [
            { port: 'Gi0/3', vlan: 30, [rowsB]: /^\d+$/.test(b[1]) ? Number(b[1]) : b[1] }, { port: 'Gi0/4', vlan: 40, [rowsB]: /^\d+$/.test(b[2]) ? Number(b[2]) : b[2] },
        ]], 'port', tpl);
    }));
}

test('a unit in a header cell never renames: Mins against Secs, Age(min) against Age(sec), Age (min) against Age (#753 review 2c, 3)', withEngine(async (t, bridge) => {
    for (const [ha, hb, na, nb] of [
        ['Age Mins', 'Age Secs', 'age_mins', 'age_secs'],
        ['Age(min)', 'Age(sec)', 'age_min', 'age_sec'],
        ['Age (min)', 'Age      ', 'age_min', 'age'],
    ]) {
        const samples = [sample('a', [
            `Address         ${ha.padEnd(10)} Interface`,
            '192.0.2.1       4          Vlan1',
            '192.0.2.2       12         Vlan2',
        ]), sample('b', [
            `Address         ${hb.trim().padEnd(10)} Interface`,
            '198.51.100.1    30         Vlan3',
            '198.51.100.2    45         Vlan4',
        ])];
        const tpl = gc.heuristicTemplate(samples);
        const r = await run(bridge, samples, tpl);
        // (Read with less said is no wrong value: "age" for an "Age (min)"
        // row, review 2 item 3; "age_min" for an "Age" row is.)
        const less = nb === 'age' ? [{ address: '192.0.2.1', age: 4, interface: 'Vlan1' }, { address: '192.0.2.2', age: 12, interface: 'Vlan2' }] : [];
        noSilentWrong(r, [[
            { address: '192.0.2.1', [na]: 4, interface: 'Vlan1' }, { address: '192.0.2.2', [na]: 12, interface: 'Vlan2' }, ...less,
        ], [
            { address: '198.51.100.1', [nb]: 30, interface: 'Vlan3' }, { address: '198.51.100.2', [nb]: 45, interface: 'Vlan4' },
        ]], 'address', tpl);
    }
}));

// (Since #792, a name of more words is less said only when the words
// added are a unit or the names are near-synonyms: "poe_priority" is no
// lesser reading of "poe_voltage_poe_priority". Since #796 the joined
// name "POE-VOLTAGE", with no data under it, is a header column of its
// own, so the column keeps "POE-PRIORITY" and gate 1 passes again.)
test('a second header with an extra empty column never reads its rows with a wrong value (#753 review 2, #792, #796, poe print)', withEngine(async (t, bridge) => {
    const samples = [sample('a', [
        ' # NAME                                                                                 POE-OUT   POE-PRIORITY POWER-CYCLE-PING-ENABLED POWER-CYCLE-INTERVAL',
        ' 0 port2                                                                                auto-on             10 no                       none',
        ' 1 port3                                                                                auto-on             12 no                       none',
        ' 2 port4                                                                                auto-on             10 no                       none',
        ' 3 port5                                                                                auto-on             11 no                       none',
    ]), sample('b', [
        ' # NAME                                                                           POE-OUT   POE-VOLTAGE POE-PRIORITY POWER-CYCLE-PING-ENABLED POWER-CYCLE-INTERVAL',
        ' 0 port2                                                                          auto-on                         10 no                       none',
        ' 1 port3                                                                          auto-on                         12 no                       none',
        ' 2 port4                                                                          auto-on                         10 no                       none',
    ])];
    const tpl = gc.heuristicTemplate(samples);
    const r = await run(bridge, samples, tpl);
    assert.equal(r.gate1.passed, true, `${tpl}\n${JSON.stringify(r.gate1.failures).slice(0, 400)}`);
    // (Each record is its own row's, matched by name, whatever group it
    // is under: every field there, the priority under either name, the
    // "#" under the one name left.)
    const truth = [
        [['port2', 0, 10], ['port3', 1, 12], ['port4', 2, 10], ['port5', 3, 11]],
        [['port2', 0, 10], ['port3', 1, 12], ['port4', 2, 10]],
    ];
    r.samples.forEach((s, i) => {
        const seen = new Set();
        records(s.output, 'name').forEach(rec => {
            const row = truth[i].find(([n]) => n === rec.name);
            assert.ok(row, `sample ${i}: a record of no row: ${JSON.stringify(rec)}\n${tpl}`);
            const [, index, prio] = row;
            const pk = 'poe_priority' in rec ? 'poe_priority' : 'poe_voltage_poe_priority';
            const rest = Object.keys(rec).filter(k => !['name', 'poe_out', pk, 'power_cycle_ping_enabled', 'power_cycle_interval'].includes(k));
            assert.equal(rest.length, 1, `sample ${i}: ${JSON.stringify(rec)}\n${tpl}`);
            assert.deepEqual(
                [rec.poe_out, rec[pk], rec.power_cycle_ping_enabled, rec.power_cycle_interval, rec[rest[0]]].map(String),
                ['auto-on', prio, 'no', 'none', index].map(String),
                `sample ${i}: ${JSON.stringify(rec)}\n${tpl}`);
            seen.add(rec.name);
        });
        assert.equal(seen.size, truth[i].length, `sample ${i}: rows missing\n${tpl}`);
    });
}));

// ------------------------------------------------- review 3 of #753

for (const [label, ha, hb, rowsA, rowsB, truthA, truthB] of [
    ['Input Drops then Output Drops', 'Port      Input     Drops', 'Port      Output    Drops',
        ['Gi0/1     1200      12', 'Gi0/2     4000      40'], ['Gi0/1     700       7', 'Gi0/2     300       3'],
        [{ port: 'Gi0/1', input: 1200, drops: 12 }, { port: 'Gi0/2', input: 4000, drops: 40 }],
        [{ port: 'Gi0/1', output: 700, drops: 7 }, { port: 'Gi0/2', output: 300, drops: 3 }]],
    ['InOctets InPkts then OutOctets InPkts', 'Port      InOctets   InPkts', 'Port      OutOctets  InPkts',
        ['Gi0/1     1200       12', 'Gi0/2     4000       40'], ['Gi0/1     700        7', 'Gi0/2     300        3'],
        [{ port: 'Gi0/1', inoctets: 1200, inpkts: 12 }, { port: 'Gi0/2', inoctets: 4000, inpkts: 40 }],
        [{ port: 'Gi0/1', outoctets: 700, inpkts: 7 }, { port: 'Gi0/2', outoctets: 300, inpkts: 3 }]],
    ['Device Remote Port then Device Port', 'Device    Remote Port', 'Device    Port',
        ['edge-a    Gi0/1', 'edge-b    Gi0/2'], ['edge-c    Gi1/1', 'edge-d    Gi1/2'],
        [{ device: 'edge-a', remote_port: 'Gi0/1' }, { device: 'edge-b', remote_port: 'Gi0/2' }],
        [{ device: 'edge-c', port: 'Gi1/1' }, { device: 'edge-d', port: 'Gi1/2' }]],
]) {
    test(`two tables in one sample are never renamed by place: ${label} (#753 review 3)`, withEngine(async (t, bridge) => {
        const samples = [sample('a', [ha, ...rowsA, '', hb, ...rowsB])];
        const tpl = gc.heuristicTemplate(samples);
        const r = await run(bridge, samples, tpl);
        const key = Object.keys(truthA[0])[0];
        noSilentWrong(r, [truthA.concat(truthB)], key, tpl);
    }));
}

test('a table family whose first group is left with no line gives its name to the one left (#753 review 3)', () => {
    // ("Age" reads the "Age (min)" rows with less said, anchorLines: the
    // "Age (min)" group goes.)
    const tpl = gc.heuristicTemplate([sample('a', [
        'Address         Age (min)  Interface',
        '192.0.2.1       4          Vlan1',
        '192.0.2.2       12         Vlan2',
    ]), sample('b', [
        'Address         Age        Interface',
        '198.51.100.1    30         Vlan3',
        '198.51.100.2    45         Vlan4',
    ])]);
    const names = [...tpl.matchAll(/<group name="([^"*]+)\*?">/g)].map(m => m[1]);
    assert.ok(names.includes('address'), tpl);
});
