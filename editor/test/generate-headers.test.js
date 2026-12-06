// Tests for the Generate heuristic's table headers stacked over several
// lines and its statement field names (#508). Run from the repo root:
//   node --test editor/test/*.test.js
// Fixtures use documentation IPs and locally administered MACs.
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

/** vars is the variable names of a template line, in order. */
const vars = line => [...line.matchAll(/\{\{ (\w+)/g)].map(m => m[1]).filter(n => n !== '_start_' && n !== 'ignore');
/** dataLines is the template lines outside the void group with a variable. */
function dataLines(tpl) {
    const body = tpl.replace(/<group void="">\n[\s\S]*?\n<\/group>\n/, '');
    return body.split('\n').filter(l => /\{\{/.test(l));
}
/** tableName is the first data group's name. */
const tableName = tpl => tpl.match(/^<group name="([^"*]+)\*?">$/m)[1];
/** voidLines is the void group's lines. */
function voidLines(tpl) {
    const m = tpl.match(/<group void="">\n([\s\S]*?)\n<\/group>/);
    return m ? m[1].split('\n') : [];
}

// The issue's sample, with made-up values.
const CM = [
    'MAC Address    IP Address      US             DS           MAC         Prim RxPwr  Timing Num  BPI',
    '                               Intf           Intf         Status      Sid  (dBmv) Offset CPEs Enb',
    '0211.2233.4401 192.0.2.104     13/0.0w*       0/0/18*      online(pt)  236  0.0    2307   0    yes',
    '0211.2233.4402 192.0.2.101     13/0.3/0*      0/0/15*      online(pt)  235  0.0    2717   0    yes',
    'online cm 3 ; offline cm 0 ; ranging cm 0',
    '',
].join('\n');
const CM_COLUMNS = ['mac_address', 'ip_address', 'us_intf', 'ds_intf', 'mac_status', 'prim_sid', 'rxpwr_dbmv', 'timing_offset', 'num_cpes', 'bpi_enb'];

test('a two-line stacked header names each column from the words over it on both lines (#508)', () => {
    const tpl = gc.heuristicTemplate(CM);
    const rows = dataLines(tpl).filter(l => /MAC \}\}/.test(l));
    assert.equal(rows.length, 1, tpl);
    assert.deepEqual(vars(rows[0]), CM_COLUMNS, tpl);
    // The table group is named from the header (the one-line rule), not "rows".
    assert.match(tpl, /^<group name="mac_address\*">$/m, tpl);
    assert.doesNotMatch(tpl, /name="rows\*?"|name="mac\*"/, tpl);
    // Both header lines are void lines as written, with their indent.
    const v = voidLines(tpl);
    assert.ok(v.includes('MAC Address IP Address US DS MAC Prim RxPwr Timing Num BPI {{ _start_ }}'), tpl);
    assert.ok(v.includes(' '.repeat(31) + 'Intf Intf Status Sid (dBmv) Offset CPEs Enb {{ _start_ }}'), tpl);
});

test('a statement number is named from the words before it in its own segment (#508)', () => {
    const tpl = gc.heuristicTemplate(CM);
    const line = dataLines(tpl).find(l => /^online cm/.test(l));
    assert.ok(line, tpl);
    assert.deepEqual(vars(line), ['online_cm', 'offline_cm', 'ranging_cm'], tpl);
    // Segments split on ",", "|" and the previous number too.
    const t2 = gc.heuristicTemplate('rx good 10, rx bad 2 | tx drops 0\n');
    assert.deepEqual(vars(dataLines(t2)[0]), ['rx_good', 'rx_bad', 'tx_drops'], t2);
    const t3 = gc.heuristicTemplate('slots used 4 free 12\n');
    assert.deepEqual(vars(dataLines(t3)[0]), ['slots_used', 'free'], t3);
    // A word after a number that ends its segment is its unit; with no
    // words before the number, the words after it name it (#516: "0 input
    // errors, 0 CRC" → input_errors, "12 no buffer" → no_buffer), but for
    // an ACL rule's sequence number ("10 permit …", generate-values).
    const t4 = gc.heuristicTemplate('MTU 1500 bytes, DLY 10 usec\n  12 no buffer\n  3 input errors, 4 CRC\n');
    assert.deepEqual(dataLines(t4).map(vars), [['mtu_bytes', 'dly_usec'], ['no_buffer'], ['input_errors', 'crc']], t4);
});

test('the stacked-header sample passes gate 1 and parses into named columns (#508)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(CM);
    const r = await gc.checkCandidate(bridge, { samples: [CM] }, tpl, { generator: 'heuristic' });
    assert.ok(r.gate1.passed, `${tpl}\n${JSON.stringify(r.gate1.failures, null, 1)}`);
    assert.equal(r.unmatched, 0);
    const out = r.samples[0].output[0];
    assert.deepEqual(out.info, { online_cm: 3, offline_cm: 0, ranging_cm: 0 });
    assert.equal(out.mac_address.length, 2);
    assert.deepEqual(out.mac_address[0], {
        mac_address: '0211.2233.4401', ip_address: '192.0.2.104', us_intf: '13/0.0w*', ds_intf: '0/0/18*', mac_status: 'online(pt)',
        prim_sid: 236, rxpwr_dbmv: 0, timing_offset: 2307, num_cpes: 0, bpi_enb: 'yes',
    });
}));

// Stacked headers of three and four lines, with separators.
const DEEP = {
    two: {
        text: [
            'Port   Admin  Oper   Rx        Tx',
            '       State  State  Packets   Packets',
            'Gi1    up     up     1200      3400',
            'Gi2    down   down   0         0',
        ],
        cols: ['port', 'admin_state', 'oper_state', 'rx_packets', 'tx_packets'],
    },
    three: {
        text: [
            '              Input             Output',
            'Port   Vlan   Unicast  Errors   Unicast  Errors',
            '              Pkts     Pkts     Pkts     Pkts',
            'Gi1    10     100      0        200      1',
            'Gi2    20     300      2        400      0',
        ],
        cols: ['port', 'vlan', 'input_unicast_pkts', 'errors_pkts', 'output_unicast_pkts', 'errors_pkts_2'],
    },
    four: {
        text: [
            '       Link',
            'Slot   Peer       Last     Hold',
            '       Address    Change   Time',
            '                  (sec)    (sec)',
            '1      192.0.2.1  30       180',
            '2      192.0.2.2  45       90',
        ],
        cols: ['slot', 'link_peer_address', 'last_change_sec', 'hold_time_sec'],
    },
    // A separator under the header, and one between stacked lines.
    separators: {
        text: [
            'Port   Rx        Tx',
            '-----  --------  --------',
            '       Packets   Packets',
            '=====  ========  ========',
            'Gi1    1200      3400',
            'Gi2    0         0',
        ],
        cols: ['port', 'rx_packets', 'tx_packets'],
    },
};

test('stacked headers of two, three and four lines, and separators under and between them (#508)', withEngine(async (t, bridge) => {
    for (const [name, c] of Object.entries(DEEP)) {
        const text = c.text.join('\n') + '\n';
        const tpl = gc.heuristicTemplate(text);
        const rows = dataLines(tpl);
        assert.equal(rows.length, 1, `${name}:\n${tpl}`);
        assert.deepEqual(vars(rows[0]), c.cols, `${name}:\n${tpl}`);
        const r = await gc.checkCandidate(bridge, { samples: [text] }, tpl, { generator: 'heuristic' });
        assert.ok(r.gate1.passed, `${name}:\n${tpl}\n${JSON.stringify(r.gate1.failures, null, 1)}`);
        assert.equal(r.samples[0].output[0][tableName(tpl)].length, c.text.filter(l => /\d/.test(l)).length, `${name}:\n${tpl}`);
    }
}));

test('header words wider than or offset from their column go to the column they overlap most (#508)', () => {
    // "Description" runs into the next column; "Speed" and "(Mbps)" sit to the right of their values.
    const text = [
        'Port  Description Vlan  Speed',
        'Name  Text        Id     (Mbps)',
        'Gi1   uplink    100   1000',
        'Gi2   core      20    100',
    ].join('\n') + '\n';
    const tpl = gc.heuristicTemplate(text);
    assert.deepEqual(vars(dataLines(tpl)[0]), ['port_name', 'description_text', 'vlan_id', 'speed_mbps'], tpl);
});

test('a header word with no data under it is dropped; data with no header word falls back to col<i> (#508)', () => {
    const text = [
        '         Rx       Unused        Tx',
        '         Pkts     Column        Pkts',
        'Gi1      100                    200',
        'Gi2      300                    400',
    ].join('\n') + '\n';
    const tpl = gc.heuristicTemplate(text);
    assert.deepEqual(vars(dataLines(tpl)[0]), ['col1', 'rx_pkts', 'tx_pkts'], tpl);
});

test('stacked header names: duplicates get _2 and reserved names are fixed (#508)', () => {
    // A header word can't start with a digit (a line with one is data, not a
    // header); snake() still prefixes "n_" to such a name.
    const text = [
        '       In     In',
        'Port   Rate   Rate   Start',
        'Gi1    10     30     1',
        'Gi2    20     50     2',
    ].join('\n') + '\n';
    const tpl = gc.heuristicTemplate(text);
    assert.deepEqual(vars(dataLines(tpl)[0]), ['port', 'in_rate', 'in_rate_2', 'start_value'], tpl);
});

test('a stacked header repeated by paged output is one table (#508)', withEngine(async (t, bridge) => {
    const head = DEEP.two.text.slice(0, 2);
    const text = [...head, DEEP.two.text[2], '', ...head, DEEP.two.text[3], ''].join('\n');
    const tpl = gc.heuristicTemplate(text);
    assert.equal(gc.countGroups(tpl), 2, tpl); // the void group and the table
    assert.equal(voidLines(tpl).length, 2, tpl);
    const r = await gc.checkCandidate(bridge, { samples: [text] }, tpl, { generator: 'heuristic' });
    assert.ok(r.gate1.passed, `${tpl}\n${JSON.stringify(r.gate1.failures, null, 1)}`);
    assert.equal(r.samples[0].output[0][tableName(tpl)].length, 2, tpl);
}));

test('label value lines and banners above a table are not swallowed as a stacked header (#508)', () => {
    // A banner over the header: its words straddle columns.
    const banner = gc.heuristicTemplate(['Interface overview', 'Port  Vlan  State', 'Gi1   10    up', 'Gi2   20    down'].join('\n') + '\n');
    assert.deepEqual(vars(dataLines(banner)[0]), ['port', 'vlan', 'state'], banner);
    // A one-word title at the rows' indent.
    const title = gc.heuristicTemplate(['Ports', 'Port   Vlan', 'Gi1    10', 'Gi2    20'].join('\n') + '\n');
    assert.deepEqual(vars(dataLines(title)[0]), ['port', 'vlan'], title);
    // A heading less indented than the rows is a section, as before.
    const section = gc.heuristicTemplate(['Global settings', '  Mode   Speed', '  auto   1000', '  fixed  100'].join('\n') + '\n');
    assert.doesNotMatch(section, /global_settings_mode|settings_mode/, section);
    // label value lines with no digit above a table.
    const kv = gc.heuristicTemplate(['Hostname    lab-sw', 'Location    rack-a', 'Port  Vlan  State', 'Gi1   10    up', 'Gi2   20    down'].join('\n') + '\n');
    assert.doesNotMatch(kv, /\{\{ (?:hostname|location|lab_sw|rack_a)_/, kv);
    // Stacked text lines with no table rows after them are no table.
    assert.doesNotMatch(gc.heuristicTemplate('MAC Address    IP Address\n               Intf\n'), /mac_address/);
});

// ---------------------------------------------------------------- round 1
// Regressions the ntc-templates corpus scan found in the first version.

/** gate1 checks text with the real engine and returns the check. */
async function gate1(bridge, samples, tpl) {
    return gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
}
const failures = r => JSON.stringify(r.gate1.failures, null, 1);

test('rows under a stacked header that do not line up stay one table (#508 round 1)', withEngine(async (t, bridge) => {
    // The first row lines up with the header; the rows after it don't, but
    // every row has the same shape. Cutting them into a second table made
    // both tables match every row (double-match).
    const text = ['Port Rx    Tx', 'Name Pkts  Pkts', 'Gi1  100   2000', 'Gi22  3 4', 'Gi3 50000   6', ''].join('\n');
    const tpl = gc.heuristicTemplate(text);
    assert.equal(dataLines(tpl).length, 1, tpl);
    assert.doesNotMatch(tpl, /name="rows/, tpl);
    const r = await gate1(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    assert.equal(r.samples[0].output[0][tableName(tpl)].length, 3, tpl);
    // Single-spaced throughout: the bottom header line doesn't line up with
    // the first row, so it is no stacked header; one table still.
    const single = ['Port Rx Tx', 'Name Pkts Pkts', 'Gi1 100 2000', 'Gi22 3 4', 'Gi3 50000 6', ''].join('\n');
    const ts = gc.heuristicTemplate(single);
    assert.equal(dataLines(ts).length, 1, ts);
    const rs = await gate1(bridge, [single], ts);
    assert.ok(rs.gate1.passed, `${ts}\n${failures(rs)}`);
    // Rows of another shape in the middle don't cut the table either, when
    // rows of the first shape follow them.
    const mixed = ['Port   Rx      Tx', 'Name   Pkts    Pkts', 'Gi1    100     2000', 'Gi2    -       -', 'Gi3    50000   6', ''].join('\n');
    const t2 = gc.heuristicTemplate(mixed);
    assert.equal(dataLines(t2).length, 1, t2);
    const r2 = await gate1(bridge, [mixed], t2);
    assert.ok(r2.gate1.passed, `${t2}\n${failures(r2)}`);
}));

test('a summary line under a stacked header is not a row, and does not loosen the first column (#508 round 1)', withEngine(async (t, bridge) => {
    const text = [
        'Port   Rx      Tx',
        'Name   Pkts    Pkts',
        'Gi1    100     200',
        'Gi2    300     400',
        'Total  400     600',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(text);
    const row = dataLines(tpl).find(l => /port_name/.test(l));
    assert.ok(row, tpl);
    // The port column keeps the type of its values (a digit in each).
    assert.match(row, /\{\{ port_name \| re\("\\\\S\*\\\\d\\\\S\*"\) \}\}/, tpl);
    const r = await gate1(bridge, [text], tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${failures(r)}`);
    assert.equal(r.samples[0].output[0][tableName(tpl)].length, 2, tpl);
}));

// ntc-templates excerpts (public test data).
const ALIAS = [
    ' Chas/',
    ' Slot/     Admin     Link        WTR      WTS       Alias',
    ' Port      Status   Status      (sec)    (msec)',
    '--------+----------+---------+----------+----------+-----------------------',
    ' 1/1/1     enable     up      0          0          "This is an example"',
    ' 2/1/10    enable     down    0          0          "This_is_an_example"',
    ' 2/1/11    enable     down    0          0          "This"',
    '',
].join('\n');
const STP_ROOT = [
    '                                        Root  Hello Max Fwd',
    'Vlan                   Root ID          Cost  Time  Age Dly  Root Port',
    '---------------- -------------------- ------- ----- --- ---  ----------------',
    'VLAN0001             1 1211.a111.1111       0    2   20  10  This bridge is root',
    'VLAN0002            10 1211.a111.1112       3    2   20  10    port-channel10',
    'VLAN0003          1111 1211.a111.1113       1    2   20  10     port-channel1',
    '',
].join('\n');
const RSVP = [
    '                          Active  Subscr- Static      Available   Reserved    Highwater',
    'Interface          State  resv    iption  BW          BW          BW          mark',
    'ae0.0                  Up      10    95%  400Gbps     380Gbps     200kbps     251kbps',
    'ae2.0                  Up      86    95%  200Gbps     189.999Gbps 1.49104Mbps 6.91527Mbps',
    'ae4.0                  Up       0    95%  100Gbps     95Gbps      0bps        0bps',
    '',
].join('\n');

test('a column with no header word over it is not merged into its neighbour (#508 round 1)', withEngine(async (t, bridge) => {
    for (const [name, text, want] of [
        // "WTR (sec)" sits right of its values: it names that column, not "Link".
        ['alias', ALIAS, ['slot_port', 'admin_status', 'link_status', 'wtr_sec', 'wts_msec', 'alias']],
        // The bridge priority has no header word: a column of its own.
        ['stp', STP_ROOT, null],
        // "Active resv" sits right of its values.
        ['rsvp', RSVP, null],
    ]) {
        const tpl = gc.heuristicTemplate(text);
        const row = dataLines(tpl)[0];
        if (want) assert.deepEqual(vars(row), want, `${name}:\n${tpl}`);
        const r = await gate1(bridge, [text], tpl);
        assert.ok(r.gate1.passed, `${name}:\n${tpl}\n${failures(r)}`);
        assert.equal(r.unmatched, 0, `${name}:\n${tpl}`);
    }
    // A line above an indented stacked header doesn't make it a section's body.
    const lead = ['RSVP interface: 3 active', RSVP].join('\n');
    const tl = gc.heuristicTemplate(lead);
    assert.ok(vars(dataLines(tl).find(l => /\{\{ interface \|/.test(l)) || '').includes('active_resv'), tl);
    const rl = await gate1(bridge, [lead], tl);
    assert.ok(rl.gate1.passed, `lead:\n${tl}\n${failures(rl)}`);
    // The rsvp column under "Active resv" is named from it, and "State" keeps its own.
    const rsvp = vars(dataLines(gc.heuristicTemplate(RSVP))[0]);
    assert.ok(rsvp.includes('active_resv') && rsvp.includes('state'), rsvp.join(' '));
    // stp: the priority column falls back to col<i>; "Vlan" keeps the VLAN names.
    const stp = vars(dataLines(gc.heuristicTemplate(STP_ROOT))[0]);
    assert.equal(stp[0], 'vlan', stp.join(' '));
    assert.equal(stp[1], 'col2', stp.join(' '));
}));

test('a data column with no header word to the right of named ones is col<i>, not merged (#508 round 1)', () => {
    const text = [
        'Port   Rx      Tx',
        'Name   Pkts    Pkts',
        'Gi1    100     200     up',
        'Gi2    300     400     down',
        '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(text);
    assert.deepEqual(vars(dataLines(tpl)[0]), ['port_name', 'rx_pkts', 'tx_pkts', 'col4'], tpl);
    // One space between two words in a row: one cell, merged as before.
    const one = [
        'Port   Rx      Description',
        'Name   Pkts    Text',
        'Gi1    100     uplink-a core',
        'Gi2    300     uplink-b edge',
        '',
    ].join('\n');
    const t2 = gc.heuristicTemplate(one);
    assert.deepEqual(vars(dataLines(t2)[0]), ['port_name', 'rx_pkts', 'description_text'], t2);
});

test('value lines above a table are not a stacked header (#508 round 1)', () => {
    // A label and a value that differs between samples.
    const mode = v => [`Mode   ${v}`, 'Port   Rx     Tx', 'Gi1    100    200', 'Gi2    300    400', ''].join('\n');
    const m = gc.heuristicTemplate([mode('auto'), mode('fixed')]);
    assert.doesNotMatch(m, /mode_port|auto_rx/, m);
    // label: value lines with no digit over rows that have one (eltex show system).
    const eltex = [
        'Main Power Supply Status [AC]:            OK',
        'Redundant Power Supply Status [DC]:       OK',
        'Fan 1 Status:                             OK',
        'Fan 2 Status:                             OK',
        '',
    ].join('\n');
    const e = gc.heuristicTemplate(eltex);
    assert.doesNotMatch(e, /main_redundant|power_supply_power/, e);
    // Dot-leader lines whose value differs between samples (cisco_wlc_ssh cleanair config).
    const leader = v => [
        `        Bluetooth Link........................... ${v}`,
        `        Microwave Oven........................... ${v}`,
        `        802.11 FH................................ ${v}`,
        `        Bluetooth Discovery...................... ${v}`,
        '',
    ].join('\n');
    const c = gc.heuristicTemplate([leader('Enabled'), leader('Disabled')]);
    assert.doesNotMatch(c, /bluetooth_microwave|link_oven/, c);
    // A ";;;" comment line under a header (mikrotik_routeros ip address print).
    const comment = [
        '#   ADDRESS            NETWORK         INTERFACE',
        ';;; INET Uplink',
        '0   192.0.2.26/30      192.0.2.24      vlan11',
        '1   192.0.2.30/30      192.0.2.28      vlan12',
        '',
    ].join('\n');
    const k = gc.heuristicTemplate(comment);
    assert.doesNotMatch(k, /address_inet|network_uplink/, k);
    // The bottom header line lines up with the first row, as a one-line
    // header must: here it doesn't, so the line above it isn't stacked on it.
    const loose = ['Mode   Speed', 'Some other text', 'Gi1    1000    up', 'Gi2    100     down', ''].join('\n');
    const l = gc.heuristicTemplate(loose);
    assert.doesNotMatch(l, /mode_some|speed_other/, l);
});
