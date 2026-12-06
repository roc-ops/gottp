// Tests for the Generate heuristic's values: timestamps, dates and
// durations as one value each (#514), numbers with units and counter
// sentences "N label, N label" (#516), and data lines with no digit (#518).
// Run from the repo root:
//   node --test editor/test/*.test.js
// The samples are excerpts of ntc-templates test data (Apache 2.0), with
// invented host names.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { Worker } = require('node:worker_threads');
const path = require('node:path');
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

/** vars is the variable names of a template, in order. */
const vars = tpl => [...tpl.matchAll(/\{\{ (\w+)/g)].map(m => m[1]).filter(n => n !== '_start_' && n !== 'ignore');
/** groupNames is the data groups' names, without "*". */
const groupNames = tpl => [...tpl.matchAll(/<group name="([^"*]+)\*?">/g)].map(m => m[1]);
/** lineOf is the template line holding {{ name, or undefined. */
const lineOf = (tpl, name) => tpl.split('\n').find(l => l.includes(`{{ ${name} `));
/** literalText is a template's text outside {{ }}, tags and entities. */
const literalText = tpl => tpl.replace(/\{\{.*?\}\}/g, ' ').replace(/<[^>]*>/g, ' ');
/** voidLines is the void group's lines. */
const voidLines = tpl => ((tpl.match(/<group void="">\n([\s\S]*?)<\/group>/) || [])[1] || '').split('\n').filter(Boolean);

/** check runs gate 1 and the parse with the real engine. */
async function check(bridge, samples, tpl) {
    const list = (Array.isArray(samples) ? samples : [samples]).map((s, i) => (typeof s === 'string' ? { name: `s${i + 1}`, text: s } : s));
    const r = await gc.checkCandidate(bridge, { samples: list }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${r.gate1.failures.map(f => `${f.rule}: ${f.message} @ ${f.template_text || ''} ${JSON.stringify(f.lines || [])}`).join('\n')}`);
    return r;
}

/** records is every object in a sample's output that has key, depth first. */
function records(output, key) {
    const out = [];
    const walk = v => {
        if (Array.isArray(v)) v.forEach(walk);
        else if (v && typeof v === 'object') {
            if (Object.prototype.hasOwnProperty.call(v, key)) out.push(v);
            Object.values(v).forEach(x => x && typeof x === 'object' && walk(x));
        }
    };
    walk(output);
    return out;
}

// ------------------------------------------------------------- #514

// juniper_junos show system uptime: ISO date-times with a timezone, a
// compact duration and time in brackets, "154 days, 19:16" in the uptime
// line. (ntc right-aligns the uptime line's hour, " 8:48AM" over
// "12:29PM"; a line whose indent changes is another line to the heuristic,
// so both are written at one indent here.)
const UPTIME = `Current time: 2021-08-31 08:48:11 MSK
Time Source:  NTP CLOCK
System booted: 2021-03-29 13:32:05 MSK (22w0d 19:16 ago)
Protocols started: 2021-03-29 13:37:11 MSK (22w0d 19:11 ago)
08:48AM  up 154 days, 19:16, 2 users, load averages: 0.04, 0.04, 0.01
Current time: 2021-08-31 12:29:34 MSK
Time Source:  NTP CLOCK
System booted: 2021-02-26 18:30:12 MSK (26w3d 17:59 ago)
Protocols started: 2021-02-26 18:34:06 MSK (26w3d 17:55 ago)
12:29PM  up 185 days, 17:59, 1 user, load averages: 0.11, 0.05, 0.01
`;

test('a date-time with its timezone is one field named from its label, never a literal or a name (#514)', () => {
    const tpl = gc.heuristicTemplate(UPTIME);
    const names = vars(tpl);
    assert.ok(names.includes('current_time'), tpl);
    assert.ok(names.includes('system_booted'), tpl);
    assert.ok(!names.some(n => /msk|current_time_2|^may$|^tue$/.test(n)), tpl);
    assert.ok(!/\bMSK\b/.test(literalText(tpl)), `MSK is literal:\n${tpl}`);
    // One capture holds the whole date-time.
    const ct = lineOf(tpl, 'current_time');
    assert.equal((ct.match(/\{\{/g) || []).length, 1, ct);
});

test('date-times, durations and uptime read whole through the engine (#514)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(UPTIME);
    const r = await check(bridge, UPTIME, tpl);
    const recs = records(r.samples[0].output, 'current_time');
    assert.deepEqual(recs.map(x => x.current_time), ['2021-08-31 08:48:11 MSK', '2021-08-31 12:29:34 MSK'], tpl);
    const booted = records(r.samples[0].output, 'system_booted').map(x => x.system_booted);
    assert.deepEqual(booted, ['2021-03-29 13:32:05 MSK', '2021-02-26 18:30:12 MSK'], tpl);
    // "(22w0d 19:16 ago)": one value, without the bracket.
    const all = JSON.stringify(r.samples[0].output);
    assert.ok(all.includes('"22w0d 19:16"') && all.includes('"26w3d 17:55"'), all);
    assert.ok(all.includes('"154 days, 19:16"') && all.includes('"185 days, 17:59"'), all);
}));

// cisco_ios show version: uptime durations of different lengths, and
// "Compiled <weekday> <date> <time> by <name>".
const VERSIONS = [
    `Cisco IOS Software, Version 12.2(54)SG1, RELEASE SOFTWARE (fc1)
Compiled Thu 27-Jan-11 12:07 by prod_rel_team
city-sw-4 uptime is 28 weeks, 1 day, 7 hours, 54 minutes
System returned to ROM by power-on
`,
    `Cisco IOS Software, Version 15.0(2)SE4, RELEASE SOFTWARE (fc1)
Compiled Wed 26-Jun-13 02:49 by prod_rel_team
rtr-01 uptime is 1 week, 3 days, 16 hours, 11 minutes
System returned to ROM by reload
`,
    `Cisco IOS Software, Version 16.3.1, RELEASE SOFTWARE (fc3)
Compiled Fri 05-Aug-16 11:11 by mcpre
router-1 uptime is 2 years, 31 weeks, 6 days, 9 hours, 55 minutes
System returned to ROM by power-on
`,
];

test('a weekday and date-time, and an uptime of any length, are one value each (#514)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(VERSIONS);
    const lit = literalText(tpl);
    ['Thu', 'Wed', 'Fri', 'Jan', 'Jun', 'weeks', 'hours'].forEach(w => assert.ok(!new RegExp(`\\b${w}\\b`).test(lit), `${w} is literal:\n${tpl}`));
    assert.ok(vars(tpl).includes('compiled'), tpl);
    const r = await check(bridge, VERSIONS, tpl);
    const all = r.samples.map(s => JSON.stringify(s.output)).join('\n');
    ['Thu 27-Jan-11 12:07', 'Fri 05-Aug-16 11:11', '28 weeks, 1 day, 7 hours, 54 minutes', '1 week, 3 days, 16 hours, 11 minutes', '2 years, 31 weeks, 6 days, 9 hours, 55 minutes']
        .forEach(v => assert.ok(all.includes(`"${v}"`), `${v} missing:\n${all}\n${tpl}`));
}));

// cisco_ios show clock and show ip route's first line: a time then a
// date, and a weekday and month that change between samples.
const CLOCKS = ['*18:57:38.347 UTC Mon Oct 19 2015\n', '.09:02:11.004 UTC Tue May 3 2016\n'];
const ROUTE_TIMES = [
    'Tue May 22 22:32:30.765 UTC\n\nGateway of last resort is not set\n\n      192.0.2.0/24 is variably subnetted, 2 subnets, 2 masks\n',
    'Mon Jan  2 16:12:20.544 UTC\n\nGateway of last resort is not set\n\n      198.51.100.0/24 is variably subnetted, 2 subnets, 2 masks\n',
];

test('weekdays and months are no group name and no literal; the clock reads whole (#514)', withEngine(async (t, bridge) => {
    for (const samples of [CLOCKS, ROUTE_TIMES]) {
        const tpl = gc.heuristicTemplate(samples);
        const lit = literalText(tpl);
        ['Mon', 'Tue', 'May', 'Jan', 'Oct', 'UTC'].forEach(w => assert.ok(!new RegExp(`\\b${w}\\b`).test(lit), `${w} is literal:\n${tpl}`));
        assert.ok(!groupNames(tpl).some(n => /^(mon|tue|may|jan)/.test(n)), tpl);
        const r = await check(bridge, samples, tpl);
        const out = r.samples.map(s => JSON.stringify(s.output)).join('\n');
        if (samples === CLOCKS) ['*18:57:38.347 UTC Mon Oct 19 2015', '.09:02:11.004 UTC Tue May 3 2016'].forEach(v => assert.ok(out.includes(`"${v}"`), `${v}:\n${out}\n${tpl}`));
        else ['Tue May 22 22:32:30.765 UTC', 'Mon Jan  2 16:12:20.544 UTC'].forEach(v => assert.ok(out.includes(JSON.stringify(v)), `${v}:\n${out}\n${tpl}`));
    }
}));

// alcatel_aos show chassis: a month-name date with a comma after it, the
// month in capitals in one sample.
const CHASSIS = [
    'Chassis 1\n  Model Name:                    OS6450-P24,\n  Manufacture Date:              JAN  1 2000,\n  Admin Status:                  POWER ON,\n',
    'Chassis 1\n  Model Name:                    OS6860E-48,\n  Manufacture Date:              Mar 14 2017,\n  Admin Status:                  POWER ON,\n',
];

test('a month-name date in a label: value line is one value (#514)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(CHASSIS);
    assert.ok(!/\bJAN\b|\bMar\b/.test(literalText(tpl)), tpl);
    const r = await check(bridge, CHASSIS, tpl);
    const out = r.samples.map(s => JSON.stringify(s.output)).join('\n');
    assert.ok(out.includes('"JAN  1 2000"') && out.includes('"Mar 14 2017"'), `${out}\n${tpl}`);
}));

test('a duration in padded records is one value, not a field per unit (#514; #539 kept other values whole)', () => {
    const text = ['Name      : port1', 'Uptime    : 0 d, 0 h, 11 m, 54 s', 'Speed     : 100 Mbps', '', 'Name      : port2', 'Uptime    : 3 d, 4 h, 1 m, 2 s', 'Speed     : 10 Mbps', ''].join('\n');
    const tpl = gc.heuristicTemplate(text);
    const up = lineOf(tpl, 'uptime');
    assert.ok(up, tpl);
    assert.equal((up.match(/\{\{/g) || []).length, 1, up);
});

test('a duration and a clock two or more spaces apart are two values (#514)', () => {
    // cisco_xr show pim neighbor: Uptime and Expires are two columns; a
    // first draft read "4w2d      00:01:41" as one duration.
    const { valueTokens, tokensOf } = gc._internal;
    const spans = l => valueTokens(l, tokensOf(l)).filter(t => t.span).map(t => t.text);
    assert.deepEqual(spans('192.0.2.129          FortyGigE0/2/1/1       4w2d      00:01:41 1      B P'), []);
    assert.deepEqual(spans('192.0.2.254   64496  0  1 9w2d 5:23:37 Establ'), ['9w2d 5:23:37']);
    assert.deepEqual(spans('Mon Jan  2 16:12:20.544 UTC'), ['Mon Jan  2 16:12:20.544 UTC']);
    assert.deepEqual(spans('up 1 day,  2 hours'), []);
});

test('only a timezone joins a date-time, not any capitalised word after it (#514)', () => {
    const { valueTokens, tokensOf } = gc._internal;
    const spans = l => valueTokens(l, tokensOf(l)).filter(t => t.span).map(t => t.text);
    // Words after a date-time that are no timezone stay words.
    assert.deepEqual(spans('Dec  4 07:09:20 CORE link up'), ['Dec  4 07:09:20']);
    assert.deepEqual(spans('2026-12-04 07:08:17 ACK'), ['2026-12-04 07:08:17']);
    assert.deepEqual(spans('12/04/2026 07:08:17 DOWN'), ['12/04/2026 07:08:17']);
    assert.deepEqual(spans('18   online  2000-01-01 00:00:00 2000-01-01 00:00:00 ONT is reset'), ['2000-01-01 00:00:00', '2000-01-01 00:00:00']);
    assert.deepEqual(spans('Last change 2026-12-04 07:08:17 LAST'), ['2026-12-04 07:08:17']);
    // Timezones do (cisco_xr ping prints "Fri Dec 22 17:30:39.512 BRA").
    for (const z of ['UTC', 'GMT', 'Z', 'EST', 'EDT', 'PDT', 'MSK', 'CEST', 'JST', 'AEST', 'NZDT', 'BRA', 'BRT', '+05:30']) {
        assert.deepEqual(spans(`at 2026-12-04 07:08:17 ${z} now`), [`2026-12-04 07:08:17 ${z}`], z);
    }
    // A zone after the year when the clock is first (cisco_ios show ip
    // bgp summary).
    assert.deepEqual(spans('452 networks peaked at 17:06:38 Apr 5 2025 UTC (4d12h ago)'), ['17:06:38 Apr 5 2025 UTC']);
    // A comma after the day: "Dec 4, 2026 07:08:17".
    assert.deepEqual(spans('Last reset Dec 4, 2026 07:08:17 by user'), ['Dec 4, 2026 07:08:17']);
    // …but not a count after a date ("May 3, 1000 packets").
    assert.deepEqual(spans('since May 3, 1000 packets'), []);
});

// ------------------------------------------------------------- #516

// cisco_ios show interfaces: counter sentences, two interfaces.
const IFACES = `GigabitEthernet0/0 is up, line protocol is up
  MTU 1500 bytes, BW 1000000 Kbit/sec, DLY 10 usec,
     reliability 255/255, txload 1/255, rxload 1/255
  Encapsulation ARPA, loopback not set
  5 minute input rate 0 bits/sec, 0 packets/sec
  5 minute output rate 2000 bits/sec, 3 packets/sec
     324 packets input, 48614 bytes, 0 no buffer
     Received 0 broadcasts (7 multicasts)
     0 input errors, 0 CRC, 0 frame, 0 overrun, 0 ignored
GigabitEthernet0/1 is up, line protocol is up
  MTU 1514 bytes, BW 100000 Kbit/sec, DLY 100 usec,
     reliability 255/255, txload 2/255, rxload 3/255
  Encapsulation LOOPBACK, loopback not set
  5 minute input rate 4000 bits/sec, 5 packets/sec
  5 minute output rate 6000 bits/sec, 7 packets/sec
     99 packets input, 1234 bytes, 0 no buffer
     Received 8 broadcasts (9 multicasts)
     1 input errors, 2 CRC, 3 frame, 4 overrun, 5 ignored
`;

test('each counter in a sentence is named from its own segment and unit (#516)', () => {
    const tpl = gc.heuristicTemplate(IFACES);
    const names = new Set(vars(tpl));
    ['mtu_bytes', 'bw_kbit_sec', 'dly_usec', 'reliability', 'txload', 'rxload', 'load_interval', 'input_rate_bits_sec', 'input_rate_packets_sec',
        'output_rate_bits_sec', 'output_rate_packets_sec', 'packets_input', 'bytes', 'no_buffer', 'received_broadcasts', 'multicasts',
        'input_errors', 'crc', 'frame', 'overrun', 'ignored'].forEach(n => assert.ok(names.has(n), `${n} missing:\n${tpl}`));
    // Units are literal anchors, never names on their own.
    ['usec', 'bits_sec', 'packets_sec', 'kbit_sec', 'input', 'rate', 'rate_2', 'bw_2', 'value'].forEach(n => assert.ok(!names.has(n), `${n} is a name:\n${tpl}`));
});

test('counter sentences read into the right fields through the engine (#516)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(IFACES);
    const r = await check(bridge, IFACES, tpl);
    const out = r.samples[0].output;
    const pick = k => records(out, k).map(x => x[k]);
    assert.deepEqual(pick('bw_kbit_sec'), [1000000, 100000], tpl);
    assert.deepEqual(pick('dly_usec'), [10, 100], tpl);
    assert.deepEqual(pick('input_rate_packets_sec'), [0, 5], tpl);
    assert.deepEqual(pick('output_rate_bits_sec'), [2000, 6000], tpl);
    assert.deepEqual(pick('multicasts'), [7, 9], tpl);
    assert.deepEqual(pick('ignored'), [0, 5], tpl);
    assert.deepEqual(pick('txload'), ['1/255', '2/255'], tpl);
}));

test('a unit that differs between records is captured and named from its number (#516)', withEngine(async (t, bridge) => {
    const text = [
        'Gi0/0 is up', '  MTU 1500 bytes, BW 1000000 Kbit/sec, DLY 10 usec,', '  5 minute input rate 0 bits/sec, 0 packets/sec',
        'Gi0/1 is up', '  MTU 1500 bytes, BW 10000 Kbit, DLY 1000 usec,', '  30 second input rate 2000 bits/sec, 4 packets/sec', '',
    ].join('\n');
    const tpl = gc.heuristicTemplate(text);
    const names = vars(tpl);
    ['bw', 'bw_unit', 'load_interval', 'load_interval_unit', 'input_rate_bits_sec', 'input_rate_packets_sec'].forEach(n => assert.ok(names.includes(n), `${n} missing:\n${tpl}`));
    const r = await check(bridge, text, tpl);
    const out = r.samples[0].output;
    assert.deepEqual(records(out, 'bw_unit').map(x => [x.bw, x.bw_unit]), [[1000000, 'Kbit/sec'], [10000, 'Kbit']], tpl);
    assert.deepEqual(records(out, 'load_interval').map(x => [x.load_interval, x.load_interval_unit, x.input_rate_bits_sec]), [[5, 'minute', 0], [30, 'second', 2000]], tpl);
}));

test('long counter sentences build in bounded time (#516)', async () => {
    const sentence = n => Array.from({ length: n }, (_, k) => `${k} counter${String.fromCharCode(97 + (k % 26))} errors`).join(', ');
    const text = k => Array.from({ length: k }, (_, i) => `Port ${i} is up\n  ${sentence(120)}\n  Uptime is 1 day, 2 hours, ${i % 60} minutes\n  Last change Tue May 22 22:32:30.765 UTC`).join('\n') + '\n';
    const small = await bestMs(text(50), 30000);
    const large = await bestMs(text(200), 30000);
    assert.ok(large < 6000, `200 blocks took ${large} ms`);
    // 4x the input: linear is ~4x, quadratic 16x; 10x leaves room for a noisy runner.
    assert.ok(large < 10 * Math.max(small, 100), `200 blocks took ${large} ms, 50 took ${small} ms`);
});

test('a bracket or comma glued to a value is literal, but a bracket paired inside the value stays in it (#516)', withEngine(async (t, bridge) => {
    // dell_force10 show version: "9.9(0.0)" lost its ")" to the glued-
    // bracket rule in a first draft.
    const text = 'Port A\n  Software 9.9(0.0) on Gi0/1(up), uptime (12 days)\n  Speed 10\nPort B\n  Software 9.8(1.0) on Gi0/2(dn), uptime (13 days)\n  Speed 10\n';
    const tpl = gc.heuristicTemplate(text);
    const r = await check(bridge, text, tpl);
    const out = JSON.stringify(r.samples[0].output);
    ['"9.9(0.0)"', '"9.8(1.0)"', '"Gi0/1(up)"', '"Gi0/2(dn)"'].forEach(v => assert.ok(out.includes(v), `${v}:\n${out}\n${tpl}`));
    assert.ok(out.includes(':12') && out.includes(':13'), out);
}));

test('a lone number before words is no counter: its name is not the words after it (#516)', () => {
    // cisco_nxos show access-lists: sequence numbers.
    const acl = ['IP access list copp-acl', '        10 permit tcp any neq finger any ack psh rst fin', '        20 permit eigrp any any',
        '        30 deny ip any any log', 'IP access list mgmt', '        10 permit ip 192.0.2.0/24 any', ''].join('\n');
    const tpl = gc.heuristicTemplate(acl);
    const names = vars(tpl);
    ['permit_tcp_any', 'permit_eigrp_any', 'deny_any_log', 'deny_ip_any'].forEach(n => assert.ok(!names.some(x => x.startsWith(n)), `${n} is a name:\n${tpl}`));
    // A counter sentence still names each value from the words after it.
    const ctr = gc.heuristicTemplate('Gi0/1 is up\n  5 input errors, 0 CRC\n  12 packets dropped;\nGi0/2 is up\n  7 input errors, 1 CRC\n  14 packets dropped;\n');
    ['input_errors', 'crc', 'packets_dropped'].forEach(n => assert.ok(vars(ctr).includes(n), `${n} missing:\n${ctr}`));
});

test('pps units with a scale are units; a label-less date-time is named timestamp (#516, #514)', () => {
    const tpl = gc.heuristicTemplate('Port 1\n  input rate 0 kpps, 0 Mpps\nPort 2\n  input rate 5 kpps, 6 Mpps\n');
    assert.ok(vars(tpl).includes('input_rate_mpps'), tpl);
    assert.ok(!vars(tpl).includes('mpps'), tpl);
    const ts = gc.heuristicTemplate(ROUTE_TIMES);
    assert.ok(vars(ts).includes('timestamp') && !vars(ts).includes('value'), ts);
});

// ------------------------------------------------------------- #518

test('a digit-free line that varies between records is data: the varying word is captured (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(IFACES);
    assert.ok(!voidLines(tpl).some(l => l.includes('Encapsulation')), tpl);
    const enc = lineOf(tpl, 'encapsulation');
    assert.ok(enc && /Encapsulation \{\{ encapsulation [^}]*\}\}, loopback not set/.test(enc), `${enc}\n${tpl}`);
    const r = await check(bridge, IFACES, tpl);
    assert.deepEqual(records(r.samples[0].output, 'encapsulation').map(x => x.encapsulation), ['ARPA', 'LOOPBACK'], tpl);
}));

test('a digit-free line the same everywhere stays in the void group (#518)', () => {
    const text = ['Interface status report', 'Port Gi0/1 speed 1000', 'Port Gi0/2 speed 100', 'Interface status report', 'Port Gi0/3 speed 10', ''].join('\n');
    const tpl = gc.heuristicTemplate(text);
    assert.ok(voidLines(tpl).some(l => l.startsWith('Interface status report')), tpl);
});

// Two headers in one sample led by one word ("VLAN Name …" and "VLAN
// Type …", cisco_ios show vlan; huawei_smartax display ont info's
// "Port-type Port-ID …" headers): each sits over a dashed separator, so
// each keeps its header role. A first draft read them as one varying
// "VLAN {{ vlan | ORPHRASE }}" line and the rows as col1….
const TWO_HEADERS = [
    `VLAN Name                             Status    Ports
---- -------------------------------- --------- -------------------------------
1    default                          active    Gi0/1, Gi0/2
10   users                            active    Gi0/3

VLAN Type  SAID       MTU   Parent RingNo
---- ----- ---------- ----- ------ ------
1    enet  100001     1500  -      -
10   enet  100010     1500  -      -

VLAN Type  SAID       MTU   Parent BridgeNo
---- ----- ---------- ----- ------ --------
1002 fddi  101002     1500  -      -
`,
    `VLAN Name                             Status    Ports
---- -------------------------------- --------- -------------------------------
1    default                          active    Gi0/4
20   voice                            active    Gi0/5

VLAN Type  SAID       MTU   Parent RingNo
---- ----- ---------- ----- ------ ------
1    enet  100001     1500  -      -
20   enet  100020     1500  -      -
`,
];
const PORT_HEADERS = `  Port-type Port-ID  DownstreamMode  MismatchPolicy
  -----------------------------------------------------------------------------
  ETH             1  operation       discard
  ETH             2  operation       discard
  -----------------------------------------------------------------------------
  Port-type Port-ID Dscp-mapping-table-index Classification-profile-id
  -----------------------------------------------------------------------------
  ETH       1       0                        -
  ETH       2       0                        -
  -----------------------------------------------------------------------------
`;

test('a line over a dashed separator keeps its header role though another header shares its first word (#518)', withEngine(async (t, bridge) => {
    for (const samples of [TWO_HEADERS, [PORT_HEADERS]]) {
        const tpl = gc.heuristicTemplate(samples);
        const names = vars(tpl);
        assert.ok(!names.some(n => /^col\d+$/.test(n)), tpl);
        assert.ok(samples === TWO_HEADERS ? ['type', 'said', 'mtu'].every(n => names.includes(n)) : names.includes('downstreammode'), tpl);
        assert.ok(!/ORPHRASE/.test(tpl), tpl);
        await check(bridge, samples, tpl);
    }
}));

// Status words in a varying line: a field is named from its label, never
// from a value ("Up", "Full", "connected").
const STATUS = [
    `Port 1/1/1
  Link state Up, duplex Full, media connected
  Speed 1000
Port 1/1/2
  Link state Down, duplex Half, media notconnect
  Speed 100
`,
    `Port 2/1/1
  Link state Up, duplex Full, media connected
  Speed 10000
`,
];

test('status words are captured and never names (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(STATUS);
    const names = vars(tpl);
    ['up', 'down', 'full', 'half', 'connected', 'notconnect'].forEach(n => assert.ok(!names.some(x => x === n || x.startsWith(`${n}_`)), `${n} is a name:\n${tpl}`));
    ['link_state', 'duplex', 'media'].forEach(n => assert.ok(names.includes(n), `${n} missing:\n${tpl}`));
    const r = await check(bridge, STATUS, tpl);
    assert.deepEqual(records(r.samples[0].output, 'link_state').map(x => x.link_state), ['Up', 'Down'], tpl);
    assert.deepEqual(records(r.samples[0].output, 'duplex').map(x => x.duplex), ['Full', 'Half'], tpl);
}));

// ------------------------------------------------------------- round 2

// Two tables in one sample led by one word, with no dashed separator
// ("Port Name Status Vlan" / "Port Name Speed Duplex"): each line heads
// aligned rows, so each keeps its header role. Round 1 read them as one
// varying "Port Name {{ port_name }} {{ name }}" line and the rows as
// col2….
const NO_DASH_HEADERS = [
    `Port      Name     Status     Vlan
Gi0/1     uplink   connected  10
Gi0/2     server   notconnect 20

Port      Name     Speed      Duplex
Gi0/1     uplink   1000       full
Gi0/2     server   auto       auto
`,
    `Port      Name     Status     Vlan
Gi0/3     users    connected  30

Port      Name     Speed      Duplex
Gi0/3     users    100        half
`,
];

test('a line over aligned rows keeps its header role though another header shares its first word (#518)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(NO_DASH_HEADERS);
    const names = vars(tpl);
    assert.ok(!names.some(n => /^col\d+$/.test(n)), tpl);
    ['port', 'name', 'status', 'vlan'].forEach(n => assert.ok(names.includes(n), `${n} missing:\n${tpl}`));
    assert.ok(!names.includes('port_name'), tpl);
    assert.ok(voidLines(tpl).some(l => l.startsWith('Port Name Status Vlan')) && voidLines(tpl).some(l => l.startsWith('Port Name Speed Duplex')), tpl);
    // (Both tables' rows read into one group, as on base: their columns
    // start in the same places. Telling them apart is table work.)
    const r = await check(bridge, NO_DASH_HEADERS, tpl);
    assert.deepEqual(records(r.samples[0].output, 'port').map(x => x.port), ['Gi0/1', 'Gi0/2', 'Gi0/1', 'Gi0/2'], tpl);
}));

test('a lone number is named from the words after it, but for an ACL action or a sequence-numbered list (#516)', () => {
    const { counterNames } = gc._internal;
    const parts = (...ws) => ws.map(w => (w === '#' ? { type: 'int' } : w === '(#' ? { type: 'int', prefix: '(' } : { lit: w }));
    const name = (ps, opts) => counterNames(ps, opts).get(ps.findIndex(p => p.lit === undefined));
    // cisco_ios show interfaces, show ip interface; oneaccess show
    // interfaces; cisco_nxos show interface.
    assert.equal(name(parts('#', 'unknown', 'protocol', 'drops')), 'protocol_drops');
    assert.equal(name(parts('#', 'unknown', 'protocols')), 'protocols');
    assert.equal(name(parts('#', 'suppressed', 'verification', 'drops')), 'suppressed_verification_drops');
    assert.equal(name(parts('#', 'carrier', 'transitions')), 'carrier_transitions');
    assert.equal(name(parts('full-duplex,', '#', 'Mb/s')), 'mb_s');
    // A number in brackets before a plural or a unit: oneaccess "deny any
    // any (N matches)", fortinet "(updated N seconds ago)".
    assert.equal(name(parts('deny', 'any', 'any', '(#', 'matches)')), 'matches');
    assert.equal(name(parts('(updated', '#', 'seconds', 'ago):')), 'seconds_ago');
    // …but a unit alone in brackets keeps its label (cisco_ios "(max data
    // segment is N bytes)", fortinet "RX N (N Bytes)", cisco_nxos
    // "Load-Interval #2: 5 minute (300 seconds)").
    assert.equal(name(parts('Datagrams', '(max', 'data', 'segment', 'is', '#', 'bytes):')), 'max_data_segment_bytes');
    const rx = parts('RX', '#', '(#', 'Bytes)');
    assert.deepEqual([...counterNames(rx).values()], ['rx', 'rx_bytes']);
    const standby = parts('priority', '#', '(expires', 'in', '#', 'sec)');
    assert.deepEqual([...counterNames(standby).values()], ['priority', 'expires_sec']);
    // An ACL's sequence number before its action: no name from the rule.
    for (const w of ['permit', 'deny', 'remark', 'evaluate', 'dynamic']) assert.equal(name(parts('#', w, 'tcp', 'any', 'any')), '', w);
    const acl = parts('#', 'deny', 'any', 'any', '(#', 'matches)');
    assert.deepEqual([...counterNames(acl).values()], ['', 'matches']);
    // A sequence-numbered list ("10 match …", "20 set …").
    assert.equal(name(parts('#', 'match', 'community', 'blue'), { seq: true }), '');
    assert.equal(name(parts('#', 'match', 'community', 'blue')), 'match_community_blue');
});

test('a sequence-numbered list is lines led by rising multiples of five at one indent (#516)', () => {
    const { markSequence, lineInfo } = gc._internal;
    const marks = text => {
        const lines = text.split('\n').map((raw, i) => lineInfo(raw, 's1', i));
        markSequence(lines);
        return lines.map(L => !!L.seqNo);
    };
    assert.deepEqual(marks('route-map BLUE\n  10 match community blue\n  20 set local-preference 200\n  30 match tag red'), [false, true, true, true]);
    // Counters are no list: not rising, not multiples of five, or alone.
    assert.deepEqual(marks('  135 unknown protocol drops\n  2 input errors, 0 CRC'), [false, false]);
    assert.deepEqual(marks('  30 second input rate 0 bits/sec\n  30 second output rate 0 bits/sec'), [false, false]);
    assert.deepEqual(marks('  10 packets input\n  5 packets output'), [false, false]);
    assert.deepEqual(marks('  10 match community blue\n    20 set local-preference 200'), [false, false]);
});

test('only listed timezones join a date-time; a zone after the year and UTC+8 do (#514)', withEngine(async (t, bridge) => {
    const { valueTokens, tokensOf } = gc._internal;
    const spans = l => valueTokens(l, tokensOf(l)).filter(t => t.span).map(t => t.text);
    for (const w of ['RST', 'DST', 'MCAST', 'TRUST', 'FIRST', 'ADST']) assert.deepEqual(spans(`at 2026-12-04 07:08:17 ${w} now`), ['2026-12-04 07:08:17'], w);
    for (const z of ['CAT', 'EAT', 'WAT', 'MSD', 'AEST', 'NZDT', 'CDT', 'UTC+8', 'GMT-05:00']) assert.deepEqual(spans(`at 2026-12-04 07:08:17 ${z} now`), [`2026-12-04 07:08:17 ${z}`], z);
    assert.deepEqual(spans('Thu Dec 4 07:09:20 2026 CDT'), ['Thu Dec 4 07:09:20 2026 CDT']);
    assert.deepEqual(spans('Thu Dec 4 07:09:20 CDT 2026'), ['Thu Dec 4 07:09:20 CDT 2026']);
    // An offset zone reads through the engine (avaya_ers show sys-info);
    // its pattern holds no "|", which would split the capture's functions.
    const ntp = ['sysNtpTime:            2015-10-21 20:26:44 GMT+00:00\nsysUpTime:  5 days\n', 'sysNtpTime:            2016-07-03 23:45:16 UTC+8\nsysUpTime:  7 days\n'];
    const tpl = gc.heuristicTemplate(ntp);
    const r = await check(bridge, ntp, tpl);
    assert.deepEqual(r.samples.map(x => records(x.output, 'sysntptime')[0].sysntptime), ['2015-10-21 20:26:44 GMT+00:00', '2016-07-03 23:45:16 UTC+8'], tpl);
}));

test('a label-less compact duration is named duration (#514)', () => {
    const tpl = gc.heuristicTemplate(['Port 1\n  3d04h\nPort 2\n  1d02h\n']);
    assert.ok(vars(tpl).includes('duration') && !vars(tpl).includes('value'), tpl);
});

// ---------------------------------------------------------------- timing

/**
 * bestMs is the fastest of runs buildMs timings of text (#614): a shared CI
 * runner's noise only ever adds time, so the minimum is the closest to the
 * real cost, and a ratio of minimums doesn't trip on one slow run.
 */
async function bestMs(text, limitMs, runs = 3) {
    let best = Infinity;
    for (let i = 0; i < runs; i++) best = Math.min(best, await buildMs(text, limitMs));
    return best;
}

/** buildMs builds text's template in a worker and returns how long it took, or rejects after limitMs. */
function buildMs(text, limitMs) {
    return new Promise((resolve, reject) => {
        const w = new Worker(`
            const { parentPort, workerData } = require('node:worker_threads');
            const gc = require(workerData.core);
            const t0 = Date.now();
            gc.heuristicTemplate(workerData.text);
            parentPort.postMessage(Date.now() - t0);`, { eval: true, workerData: { core: path.join(__dirname, '..', 'js', 'generate-core.js'), text } });
        const timer = setTimeout(() => {
            w.terminate();
            reject(new Error(`no template after ${limitMs} ms`));
        }, limitMs);
        w.once('message', ms => {
            clearTimeout(timer);
            w.terminate();
            resolve(ms);
        });
        w.once('error', err => {
            clearTimeout(timer);
            reject(err);
        });
    });
}
