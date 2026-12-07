// Tests for a code column read as one table (#605), and for the anchoring
// pass leaving out a second group's copy of a table's rows: show ip route's
// routes, led by a code of the legend's keys of any width ("C", "S*",
// "O IA", "O*E2"), are one list group, its next hops a child group, its
// summary lines void. Run from the repo root:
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

/** check runs the heuristic's template through gate 1 and the parse. */
async function check(bridge, samples) {
    const tpl = gc.heuristicTemplate(samples);
    const r = await gc.checkCandidate(bridge, { samples }, tpl, { generator: 'heuristic' });
    return { tpl, r, fail: JSON.stringify(r.gate1.failures) + '\n' + tpl };
}

const LEGEND = `Codes: L - local, C - connected, S - static, R - RIP, M - mobile, B - BGP
       D - EIGRP, EX - EIGRP external, O - OSPF, IA - OSPF inter area
       N1 - OSPF NSSA external type 1, N2 - OSPF NSSA external type 2
       E1 - OSPF external type 1, E2 - OSPF external type 2
       i - IS-IS, su - IS-IS summary, L1 - IS-IS level-1, L2 - IS-IS level-2
       ia - IS-IS inter area, * - candidate default, U - per-user static route
       o - ODR, P - periodic downloaded static route, H - NHRP, l - LISP
       a - application route
       + - replicated route, % - next hop override
`;

const ROUTES_1 = `S*    0.0.0.0/0 [1/0] via 192.0.2.1
      198.51.100.0/24 is variably subnetted, 2 subnets, 2 masks
C        198.51.100.0/28 is directly connected, GigabitEthernet0/0
L        198.51.100.1/32 is directly connected, GigabitEthernet0/0
      203.0.113.0/24 is variably subnetted, 2 subnets, 2 masks
C        203.0.113.0/28 is directly connected, Vlan100
L        203.0.113.1/32 is directly connected, Vlan100
      192.0.2.0/24 is variably subnetted, 2 subnets, 2 masks
C        192.0.2.0/28 is directly connected, GigabitEthernet0/1
L        192.0.2.2/32 is directly connected, GigabitEthernet0/1
`;

const ROUTES_2 = `O*E2  0.0.0.0/0 [110/1] via 198.51.100.1, 00:08:09, GigabitEthernet0/0
      192.0.2.0/32 is subnetted, 1 subnets
O E1     192.0.2.1 [110/201] via 198.51.100.1, 00:08:09, GigabitEthernet0/0
      203.0.113.0/24 is variably subnetted, 13 subnets, 5 masks
C        203.0.113.0/27 is directly connected, Vlan200
L        203.0.113.1/32 is directly connected, Vlan200
C        203.0.113.32/28 is directly connected, Vlan210
L        203.0.113.33/32 is directly connected, Vlan210
O IA     203.0.113.64/26 [110/2] via 198.51.100.1, 00:08:09, GigabitEthernet0/0
C        198.51.100.0/30 is directly connected, GigabitEthernet0/0
L        198.51.100.2/32 is directly connected, GigabitEthernet0/0
`;

// Next hops of one route on lines of their own (ECMP).
const ROUTES_3 = `O*E2  0.0.0.0/0 [110/1] via 203.0.113.1, 00:08:09, GigabitEthernet0/0
      192.0.2.0/32 is subnetted, 1 subnets
O E1     192.0.2.1 [110/201] via 203.0.113.1, 00:08:09, GigabitEthernet0/0
      198.51.100.0/24 is variably subnetted, 13 subnets, 5 masks
C        198.51.100.0/27 is directly connected, Vlan200
L        198.51.100.1/32 is directly connected, Vlan200
C        203.0.113.0/30 is directly connected, GigabitEthernet0/0
L        203.0.113.2/32 is directly connected, GigabitEthernet0/0
O        203.0.113.4/30
           [110/2] via 203.0.113.25, 00:08:09, GigabitEthernet0/1
           [110/2] via 203.0.113.1, 00:08:09, GigabitEthernet0/0
C        203.0.113.24/30 is directly connected, GigabitEthernet0/1
L        203.0.113.26/32 is directly connected, GigabitEthernet0/1
O        203.0.113.255/32
           [110/2] via 203.0.113.1, 00:08:09, GigabitEthernet0/0
`;

const ROUTES_4 = `O IA  192.0.2.0/24 [110/65] via 198.51.100.2, 00:00:18, Serial2/1/0
O*E2  0.0.0.0/0 [110/1] via 198.51.100.2, 00:00:18, Serial2/1/0
`;

const FOUR = [
    { name: 'r1', text: `${LEGEND}\nGateway of last resort is 192.0.2.1 to network 0.0.0.0\n\n${ROUTES_1}` },
    { name: 'r2', text: `${LEGEND}\nGateway of last resort is 198.51.100.1 to network 0.0.0.0\n\n${ROUTES_2}` },
    { name: 'r3', text: `${LEGEND}\nGateway of last resort is 203.0.113.1 to network 0.0.0.0\n\n${ROUTES_3}` },
    { name: 'r4', text: `Gateway of last resort is not set\n\n      192.0.2.0/24 is variably subnetted, 6 subnets, 2 masks\n${ROUTES_4}` },
];

/** groupOf is the text of the group named name in tpl (its children too), or ''. */
function groupOf(tpl, name) {
    const at = tpl.indexOf(`<group name="${name}">`);
    if (at < 0) return '';
    let depth = 0;
    const lines = tpl.slice(at).split('\n');
    const out = [];
    for (const l of lines) {
        out.push(l);
        if (/^<group/.test(l)) depth++;
        if (l === '</group>' && --depth === 0) break;
    }
    return out.join('\n');
}

// ------------------------------------------------ anchoring (#521, #605)

test('a second group\'s copy of a table\'s rows is left out: no double match (#605)', withEngine(async (t, bridge) => {
    // A key=value table with a flag column: the rows' line is made twice,
    // under the one-key legend's line and in a group of its own, and both
    // read every row (the same kind of line, which no shape tells apart).
    const text = 'Flags: R - router \n' +
        ' 0   address=2001:db8::5 interface=lan1 mac-address=02:00:5e:00:00:05 status="noarp" \n\n' +
        ' 1   address=2001:db8::1 interface=lan1 mac-address=02:00:5e:00:00:01 status="noarp" \n\n' +
        ' 2 R address=fe80::1 interface=lan1 mac-address=02:00:5e:00:00:45 status="stale" \n\n' +
        ' 3   address=2001:db8::351c interface=bridge-lan status="failed"\n';
    const { tpl, r, fail } = await check(bridge, [{ name: 'n', text }]);
    assert.ok(r.gate1.passed, fail);
    // One line reads the rows with a MAC: the copy went.
    assert.equal(tpl.split('\n').filter(l => /mac-address=\{\{ mac_address \| MAC \}\}/.test(l) && !/flags/.test(l)).length, 1, fail);
    // Every row is still a record.
    assert.equal(JSON.stringify(r.samples[0].output).match(/"address":/g).length, 4, fail);
}));

test('copies stay when the double matches can\'t all go: nothing is left out for nothing (#605)', () => {
    // No legend, so no code column: the "L" rows are read by a generic row
    // line and by a group's first line, whose group has a summary line
    // too, and the summary lines by three groups' second lines. A copy
    // that opens its group's records, or reads its lines inside one,
    // stays; with double matches left, every copy left out goes back.
    const samples = [
        { name: 'n1', text: `Gateway of last resort is 192.0.2.1 to network 0.0.0.0\n\n${ROUTES_1}` },
        { name: 'n2', text: `Gateway of last resort is 198.51.100.1 to network 0.0.0.0\n\n${ROUTES_2}` },
    ];
    const tpl = gc.heuristicTemplate(samples);
    assert.match(tpl, /^L \{\{ l \| PREFIX \}\} is directly connected, /m);
    assert.match(tpl, /^\{\{ col1 \}\} \{\{ prefix \| PREFIX \}\} is \{\{ col4 \}\} \{\{ col5 \}\}, /m);
    assert.equal((tpl.match(/is variably subnetted/g) || []).length, 3);
});

const VLANS = " VLAN ID: 1\n VLAN type: Static\n Route interface: Not configured\n Description: VLAN 0001\n Name: VLAN 0001\n Tagged ports:   None\n Untagged ports: \n    Bridge-Aggregation1           Bridge-Aggregation2           \n    Bridge-Aggregation3           Bridge-Aggregation4           \n    Ten-GigabitEthernet1/0/1      \n    Ten-GigabitEthernet1/0/2      \n\n VLAN ID: 100\n VLAN type: Static\n Route interface: Configured\n IPv4 address: 192.0.2.1\n IPv4 subnet mask: 255.255.255.0\n Description: User VLAN\n Name: VLAN_100\n Tagged ports:   \n    Bridge-Aggregation5           Bridge-Aggregation6           \n    Ten-GigabitEthernet1/0/1      \n    Ten-GigabitEthernet1/0/3      \n Untagged ports: None\n\n VLAN ID: 101\n VLAN type: Static\n Route interface: Configured\n IPv4 address: 198.51.100.1\n IPv4 subnet mask: 255.255.255.0\n Description: VLAN 101\n Name: VLAN_101\n Tagged ports:   \n    Bridge-Aggregation7           Bridge-Aggregation8           \n    Ten-GigabitEthernet2/0/35     \n    Ten-GigabitEthernet2/0/37     \n Untagged ports:\n    Ten-GigabitEthernet1/0/46     \n";

const SHARING = "Load Sharing Monitor\nConfig    Current    Agg       Ld Share    Ld Share  Agg   Link    Link Up\nMaster    Master     Control   Algorithm   Group     Mbr   State   Transitions\n==============================================================================\n     2               LACP      L3_L4       2          -      R        0\n                               L3_L4       3          -      R        4\n                               L3_L4       5          -      R        9\n                               L3_L4       6          -      R        0\n    21               LACP      L3_L4       21         -      R        3\n                               L3_L4       24         -      R        8\n    41     41        LACP      L2          41         Y      A        5\n                               L2          43         Y      A        1\n    47               LACP      L3_L4       47         -      R        0\n                               L3_L4       48         -      R        2\n==============================================================================\nLink State: A-Active, D-Disabled, R-Ready, NP-Port not present, L-Loopback\nNumber of load sharing trunks: 4\n";

// Multicast groups from MCAST-TEST-NET (233.252.0.0/24).
const MROUTES = "IP Multicast Routing Table\nFlags: D - Dense, S - Sparse, B - Bidir Group, s - SSM Group, C - Connected,\n       L - Local, P - Pruned, R - RP-bit set, F - Register flag,\n       T - SPT-bit set, J - Join SPT, M - MSDP created entry,\n       X - Proxy Join Timer Running, A - Candidate for MSDP Advertisement,\n       U - URD, I - Received Source Specific Host Report,\n       Z - Multicast Tunnel, z - MDT-data group sender,\n       Y - Joined MDT-data group, y - Sending to MDT-data group\n       V - RD & Vector, v - Vector\nOutgoing interface flags: H - Hardware switched, A - Assert winner\n Timers: Uptime/Expires\n Interface state: Interface, Next-Hop or VCD, State/Mode\n(*, 233.252.0.1), 00:00:58/00:02:02, RP 192.0.2.1, flags: SJC\n  Incoming interface: FastEthernet0/1, RPF nbr 192.0.2.1\n  Outgoing interface list:\n    Vlan1, Forward/Sparse, 00:00:58/00:02:02\n(*, 233.252.0.2), 00:01:02/00:01:57, RP 192.0.2.1, flags: SJC\n  Incoming interface: FastEthernet0/1, RPF nbr 192.0.2.1\n  Outgoing interface list:\n    Vlan1, Forward/Sparse, 00:01:03/00:01:57\n(*, 233.252.0.3), 00:00:58/00:02:57, RP 192.0.2.1, flags: SJC\n  Incoming interface: FastEthernet0/1, RPF nbr 192.0.2.1\n  Outgoing interface list:\n    Vlan1, Forward/Sparse, 00:00:58/00:02:57\n    Vlan2, Forward/Sparse, 00:00:58/00:02:57\n(*, 233.252.0.4), 00:00:04/stopped, RP 192.0.2.1, flags: SPF\n  Incoming interface: FastEthernet0/1, RPF nbr 192.0.2.1\n  Outgoing interface list: Null\n(198.51.100.44, 233.252.0.5), 00:00:07/00:02:58, flags: FT\n  Incoming interface: Vlan1, RPF nbr 0.0.0.0, Registering\n  Outgoing interface list:\n    FastEthernet0/1, Forward/Dense, 00:00:07/00:00:00\n(*, 233.252.0.6), 3d:14h/00:02:25, RP 192.0.2.1, flags: SJPCL\n  Incoming interface: FastEthernet0/1, RPF nbr 192.0.2.1\n  Outgoing interface list: Null\n";

/**
 * holders is every record (an object) in out whose own values (not its
 * child records') include value: where a value landed.
 */
function holders(out, value) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) return x.forEach(walk);
        if (!x || typeof x !== 'object') return;
        if (Object.values(x).some(v => v === value)) found.push(x);
        Object.values(x).forEach(v => v && typeof v === 'object' && walk(v));
    };
    walk(out);
    return found;
}

/** within: the records of out holding a key with value key=v, with the records under them. */
function within(out, key, v) {
    const found = [];
    const walk = x => {
        if (Array.isArray(x)) return x.forEach(walk);
        if (!x || typeof x !== 'object') return;
        if (x[key] === v) found.push(x);
        Object.values(x).forEach(y => y && typeof y === 'object' && walk(y));
    };
    walk(out);
    return found;
}

// A copy is left out only for a line beside it (#605 review): under the
// same group, or both top level. A child group's line under another
// parent reads the lines into whichever record of that parent is open.
// Each case passes gate 1 only with every value in its own record.

test('no copy is left out for a child line of another parent: ports stay in their VLAN\'s tagged or untagged record (#605)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, [{ name: 'v', text: VLANS }]);
    if (!r.gate1.passed) return;
    const out = r.samples[0].output;
    const untagged = JSON.stringify(out[0].untagged || []);
    assert.doesNotMatch(untagged, /Bridge-Aggregation5/, fail);
}));

test('no copy is left out for a child line of another parent: member ports stay under their trunk (#605)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, [{ name: 's', text: SHARING }]);
    if (!r.gate1.passed) return;
    const out = r.samples[0].output;
    // Member 24 is trunk 21's: no record of trunk 2 holds it.
    within(out, 'lacp', 2).forEach(rec => assert.ok(!JSON.stringify(rec).includes('"col2":24'), fail));
}));

test('no copy is left out for a child line of another parent: an outgoing interface stays under its route (#605)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, [{ name: 'm', text: MROUTES }]);
    if (!r.gate1.passed) return;
    const out = r.samples[0].output;
    // "FastEthernet0/1, Forward/Dense" is (198.51.100.44, 233.252.0.5)'s.
    const owner = within(out, 'name', '233.252.0.4');
    owner.forEach(rec => assert.doesNotMatch(JSON.stringify(rec), /Forward\/Dense/, fail));
    assert.ok(holders(out, 'Forward/Dense, 00:00:07/00:00:00').length <= 1, fail);
}));

// --------------------------------------------------- code columns (#605)

test('a code column of any width is one list group, its code one capture reading the legend (#605)', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, FOUR);
    assert.ok(r.gate1.passed, fail);
    const routes = groupOf(tpl, 'routes*');
    assert.ok(routes, fail);
    // One data group of routes beside the gateway's and the summaries':
    // no group per code.
    const top = [...tpl.matchAll(/^<group name="([^"]+)">/gm)].map(m => m[1]);
    assert.deepEqual(top.filter(n => n !== 'nexthops*').sort(), ['info', 'routes*', 'summaries*'], fail);
    // A line per route shape, each led by the one code capture.
    const lines = routes.split('\n').filter(l => /^\{\{ protocol \|/.test(l));
    assert.ok(lines.length >= 3, fail);
    assert.ok(lines.every(l => l.startsWith('{{ protocol | re("') && /\| lookup\("codes", add_field="protocol_meaning"\) \| _start_ \}\}/.test(l)), fail);
    assert.match(routes, /\{\{ prefix \| [^}]*\}\} \[\{\{ distance \| DIGIT \| to_int \}\}\/\{\{ metric \| DIGIT \| to_int \}\}\] via \{\{ nexthop \| IP \}\}, \{\{ uptime \| [^}]*\}\}, \{\{ interface \| [^}]*\}\}/, fail);
    assert.match(routes, /\{\{ prefix \| PREFIX \}\} is directly connected, \{\{ interface \| [^}]*\}\}/, fail);
    // The summary lines are a flat list of their own (#605 review), never
    // a route's fields: the network's mask reaches the output.
    assert.doesNotMatch(routes, /subnetted/, fail);
    assert.match(groupOf(tpl, 'summaries*'), /^ {6}\{\{ network \| IP \| _start_ \}\}\/\{\{ prefix_length \| DIGIT \| to_int \}\} is subnetted, \{\{ subnets \| DIGIT \| to_int \}\} subnets$/m, fail);
    // The gateway's line is a group of its own, one record.
    assert.match(groupOf(tpl, 'info'), /^<group name="info">\nGateway of last resort is \{\{ gateway_last_resort \| IP(?: \| _start_)? \}\} to network \{\{ network \| IP \}\}\nGateway of last resort is \{\{ gateway_last_resort \| re\("[^"]*"\)(?: \| _start_)? \}\}\n<\/group>$/, fail);

    const out = r.samples.map(s => s.output[0]);
    // "O E1 192.0.2.1" (no mask of its own) under "192.0.2.0/32 is
    // subnetted, 1 subnets": the /32 is in the output.
    assert.deepEqual(out[2].summaries, [{ network: '192.0.2.0', prefix_length: 32, subnets: 1 }, { network: '198.51.100.0', prefix_length: 24, subnets: 13, masks: 5 }], fail);
    assert.ok(out[2].routes.some(x => x.prefix === '192.0.2.1' && x.protocol === 'O E1'), fail);
    const r2 = out[1].routes;
    assert.deepEqual(r2.map(x => x.protocol), ['O*E2', 'O E1', 'C', 'L', 'C', 'L', 'O IA', 'C', 'L'], fail);
    const ia = r2.find(x => x.protocol === 'O IA');
    assert.deepEqual(ia, { protocol: 'O IA', prefix: '203.0.113.64/26', distance: 110, metric: 2, nexthop: '198.51.100.1', uptime: '00:08:09', interface: 'GigabitEthernet0/0' }, fail);
    const c = r2.find(x => x.protocol === 'C');
    assert.deepEqual(c, { protocol: 'C', protocol_meaning: 'connected', prefix: '203.0.113.0/27', interface: 'Vlan200' }, fail);
    // A code made of two keys is no key: lookup() passes it through.
    assert.equal(r2[0].protocol_meaning, undefined, fail);
    // Sample 4, with no legend: its two routes.
    assert.deepEqual(out[3].routes.map(x => [x.protocol, x.prefix, x.metric]), [['O IA', '192.0.2.0/24', 65], ['O*E2', '0.0.0.0/0', 1]], fail);
    // The gateway's line: an address and a network, or words.
    assert.deepEqual(out[0].info, { gateway_last_resort: '192.0.2.1', network: '0.0.0.0' }, fail);
    assert.deepEqual(out[3].info, { gateway_last_resort: 'not set' }, fail);
}));

test('next hops on lines of their own are a child list group of their route (#605)', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, FOUR);
    assert.ok(r.gate1.passed, fail);
    assert.match(groupOf(tpl, 'routes*'), /<group name="nexthops\*">\n {11}\[\{\{ distance \| DIGIT \| to_int \| _start_ \}\}\/\{\{ metric \| DIGIT \| to_int \}\}\] via \{\{ nexthop \| IP \}\}, /, fail);
    const routes = r.samples[2].output[0].routes;
    const ecmp = routes.find(x => x.prefix === '203.0.113.4/30');
    assert.deepEqual(ecmp, {
        protocol: 'O', protocol_meaning: 'OSPF', prefix: '203.0.113.4/30',
        nexthops: [
            { distance: 110, metric: 2, nexthop: '203.0.113.25', uptime: '00:08:09', interface: 'GigabitEthernet0/1' },
            { distance: 110, metric: 2, nexthop: '203.0.113.1', uptime: '00:08:09', interface: 'GigabitEthernet0/0' },
        ],
    }, fail);
    // One record per route: the next hops make none of their own.
    assert.equal(routes.length, 10, fail);
    const last = routes[routes.length - 1];
    assert.deepEqual(last.nexthops, [{ distance: 110, metric: 2, nexthop: '203.0.113.1', uptime: '00:08:09', interface: 'GigabitEthernet0/0' }], fail);
}));

test('a sample of route lines alone, with no legend, gateway or summary line, is matched (#605)', withEngine(async (t, bridge) => {
    const samples = FOUR.slice(0, 3).concat([{ name: 'r4', text: ROUTES_4 }]);
    const { r, fail } = await check(bridge, samples);
    assert.ok(r.gate1.passed, fail);
    assert.equal(r.samples[3].output[0].routes.length, 2, fail);
}));

test('a code column needs the legend\'s keys: words that are no keys lead no code column (#605)', () => {
    // "Up" and "Dn" are no keys of this legend: rows of a table as before.
    const text = 'Codes: R - running, S - stopped\n\nUp   192.0.2.1   eth0\nDn   192.0.2.2   eth1\n';
    const tpl = gc.heuristicTemplate([{ name: 'x', text }]);
    assert.doesNotMatch(tpl, /\{\{ code \|/);
    // Keys run together ("R*" is R and *) and two keys a space apart lead one.
    const coded = 'Codes: R - running, S - stopped, * - default, X - extra\n\nR*   192.0.2.1   eth0\nS X  192.0.2.2   eth1\nS    192.0.2.3   eth2\n';
    const t2 = gc.heuristicTemplate([{ name: 'y', text: coded }]);
    assert.match(t2, /<group name="routes\*">\n\{\{ protocol \| re\("\[\*RSX\]\{1,4\}\(\?: \+\[\*RSX\]\{1,3\}\)\?"\) \| lookup\("codes", add_field="protocol_meaning"\) \| _start_ \}\} \{\{ prefix \| IP \}\} \{\{ interface \| [^}]*\}\}\n<\/group>/);
});

const MASKED = "Codes: L - local, C - connected, S - static, R - RIP, M - mobile, B - BGP\n       D - EIGRP, EX - EIGRP external, O - OSPF, IA - OSPF inter area\n       E1 - OSPF external type 1, E2 - OSPF external type 2, V - VPN\n       * - candidate default, U - per-user static route\n\nGateway of last resort is 192.0.2.2 to network 0.0.0.0\n\nS*       0.0.0.0 0.0.0.0 [1/0] via 192.0.2.2, outside\nO E1     198.51.100.0 255.255.255.0 [110/21] via 203.0.113.1, 3w1d, inside\nC        203.0.113.0 255.255.255.0 is directly connected, inside\nL        203.0.113.108 255.255.255.255 is directly connected, inside\nC        192.0.2.0 255.255.255.0 is directly connected, outside\nL        192.0.2.108 255.255.255.255 is directly connected, outside\nC        198.51.100.128 255.255.255.128 is directly connected, routing\nS        Server1 255.255.255.255 [1/0] via 192.0.2.12, outside\nS        198.51.100.82 255.255.255.255 [1/0] via 192.0.2.46, outside\nS        SERVER 255.255.255.255 [1/0] via 192.0.2.12, outside\nS        server 255.255.255.255 [1/0] via 203.0.113.9, inside\n";

const COMMENTED = "Codes: C - Connected, S - Static, R - RIP, B - BGP (D - Default),\n       O - OSPF IntraArea (IA - InterArea, E - External, N - NSSA)\n       A - Aggregate, K - Kernel Remnant, H - Hidden, P - Suppressed\n\nS         0.0.0.0/0           via 192.0.2.1, eth1-02.122, cost 0, age 4238351\n                                  default\nS         198.51.100.0/24     via 192.0.2.254, eth1-01.100, cost 0, age 4238351\n                                  Comment-static-Route-1\nC         192.0.2.0/24        is directly connected, eth1.111\n                                  Comment-Network-1\nC         203.0.113.0/24      is directly connected, eth1.112\n";

test('one field name is one column on every line: the destination is prefix, a name or an address, and the interface is interface (#605 review)', withEngine(async (t, bridge) => {
    const { r, fail } = await check(bridge, [{ name: 'a', text: MASKED }]);
    assert.ok(r.gate1.passed, fail);
    const routes = r.samples[0].output[0].routes;
    // One record per row: no two lines read one row.
    assert.equal(routes.length, 11, fail);
    assert.ok(routes.every(x => x.prefix !== undefined), fail);
    assert.equal(routes.find(x => x.protocol === 'S*').prefix, '0.0.0.0', fail);
    assert.ok(routes.some(x => x.prefix === 'Server1'), fail);
    // A host name with no digit is a destination too (#605 review 2), never
    // a field of the gateway's record.
    assert.deepEqual(routes.filter(x => /^server$/i.test(x.prefix)).map(x => x.nexthop), ['192.0.2.12', '203.0.113.9'], fail);
    assert.doesNotMatch(JSON.stringify(r.samples[0].output[0].info), /server/i, fail);
    assert.deepEqual([...new Set(routes.map(x => x.interface))].sort(), ['inside', 'outside', 'routing'], fail);
    // No field holds both a destination and an interface.
    Object.keys(routes[0]).forEach(k => {
        const vs = routes.map(x => x[k]).filter(v => v !== undefined);
        assert.ok(!(vs.includes('outside') && vs.includes('203.0.113.0')), `${k}: ${vs}\n${fail}`);
    });
}));

test('a value is not named from a word that labels the next value, and a comment under a route is no next hop (#605 review)', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, [{ name: 'c', text: COMMENTED }]);
    assert.ok(r.gate1.passed, fail);
    const routes = r.samples[0].output[0].routes;
    assert.equal(routes.length, 4, fail);
    // "eth1-02.122, cost 0": cost is 0, not the interface before it.
    assert.deepEqual(routes.filter(x => x.cost !== undefined).map(x => x.cost), [0, 0], fail);
    assert.ok(!routes.some(x => x.nexthops), fail);
    assert.doesNotMatch(tpl, /nexthops/, fail);
    // The comments under a route are its own (#605 review 2): a child list
    // group, not next hops, nor records of their own.
    assert.deepEqual(routes.map(x => (x.comments || []).map(c => c.comment)), [['default'], ['Comment-static-Route-1'], ['Comment-Network-1'], []], fail);
}));

// Aggregators over their member ports, in three forms (#605 review 2).
const CHANNELS = ["% Static Aggregator: sa71\n% Member: sa7\n   port2.4.1\n   port2.4.2\n   port2.4.3\n   port2.4.4\n% Static Aggregator: sa72\n% Member: sa8\n   port2.4.5\n   port2.4.6\n", "LAG Maximum        : 8\nLAG Static  Maximum: 8\nLAG Dynamic Maximum: 8\nLAG Static  Count  : 1\nLAG Dynamic Count  : 1\nLAG Total   Count  : 2\nStatic Aggregator: sa7\nMember:\n port3.0.23\n port3.0.24\nStatic Aggregator: sa8\nMember:\n port3.0.25\n port3.0.26", "% LAG Maximum        : 128\n% LAG Static  Maximum: 96\n% LAG Dynamic Maximum: 32\n% LAG Static  Count  : 2\n% LAG Dynamic Count  : 0\n% LAG Total   Count  : 2\n% Static Aggregator: sa7\n% Member:\n   port3.0.17\n   port3.0.18\n% Static Aggregator: sa8\n% Member:\n   port3.0.13\n   port3.0.14"];

// Addresses with a flag column and comment lines (#605 review 2).
const ADDRESSES = ["Flags: X - disabled, I - invalid, D - dynamic\n #   ADDRESS            NETWORK         INTERFACE\n 0   192.0.2.6/30         192.0.2.4         ether1\n 1   ;;; test ip1\n     198.51.100.5/27     198.51.100.0     eth2_vlan1\n 2 D 203.0.113.53/24    203.0.113.0     lte1\n 3 X ;;; test ip2\n     198.51.100.99/27    198.51.100.0     eth2_vlan2\n", "Flags: X - disabled, I - invalid, D - dynamic\n #   ADDRESS            NETWORK         INTERFACE\n 0   192.0.2.6/30         192.0.2.4         ether1\n 1   ;;; test ip1\n     198.51.100.5/27     198.51.100.0     eth2_vlan1\n 2 D 203.0.113.53/24    203.0.113.0     lte1\n 3 X ;;; test ip2\n     198.51.100.99/27    198.51.100.0     eth2_vlan2\n", "Flags: X - disabled, I - invalid, D - dynamic\n #   ADDRESS            NETWORK         INTERFACE\n 0   192.0.2.245/30    192.0.2.244    ether4_CiscoPhone3\n 1   198.51.100.245/30    198.51.100.244    ether5_KFCcisco\n 2   203.0.113.245/30    203.0.113.244    ether2_BOX\n 3 XI 192.0.2.232/27    192.0.2.224    bridge70\n", "Flags: D - DYNAMIC\nColumns: ADDRESS, NETWORK, INTERFACE\n#   ADDRESS            NETWORK         INTERFACE                  \n;;; INET Uplink\n0   198.51.100.58/30        198.51.100.56        vlan11@vlan975@sfp-sfpplus1\n;;; MGMT Uplink\n1   203.0.113.170/30  203.0.113.168  vlan10@vlan975@sfp-sfpplus1\n;;; MGMT Loopback\n2   192.0.2.154/32   192.0.2.154   Lo0                        \n;;; Cust\n3   198.51.100.81/30        198.51.100.80        vlan4050@sfp-sfpplus11     \n;;; MGMT Link\n4   198.51.100.49/30      198.51.100.48      vlan1@bond1                \n;;; INET Link\n5   198.51.100.153/30       198.51.100.152       vlan2@bond1                \n;;; INET Loopback\n6   198.51.100.33/32         198.51.100.33         Lo1                        \n;;; INET Uplink\n7   198.51.100.62/30        198.51.100.60        vlan12@vlan975@sfp-sfpplus1\n;;; INET\n8   198.51.100.98/25        198.51.100.32         vlan111@sfp-sfpplus1       \n9 D 203.0.113.123/32   192.0.2.56    pppoe-out1  \n", "Columns: ADDRESS, NETWORK, INTERFACE\n# ADDRESS           NETWORK        INTERFACE\n0 198.51.100.15/27   198.51.100.0   vlan906  \n1 192.0.2.15/27   192.0.2.0   vlan991  \n;;; MGMT Loopback\n2 192.0.2.199/32   192.0.2.199   Lo0      \n;;; INET Loopback\n3 198.51.100.33/32        198.51.100.33        Lo1      \n;;; INET\n4 198.51.100.114/30       198.51.100.112       vlan203  \n;;; INET\n5 198.51.100.118/30       198.51.100.116       vlan204\n", "Flags: X - DISABLED, I - INVALID, D - DYNAMIC\nColumns: ADDRESS, NETWORK, INTERFACE\n #   ADDRESS            NETWORK         INTERFACE\n;;; Tech Access\n 0   203.0.113.65/24    203.0.113.64    sfp-sfpplus10\n;;; BACKHAUL DISABLED\n 2 X 198.51.100.33/29   198.51.100.32   vlan4009@bond1\n;;; FIBRE BACKHAUL\n 3 X 198.51.100.33/30  198.51.100.32  sfp-sfpplus2\n;;; BACKHAUL DISABLED\n 4 I 198.51.100.33/29   198.51.100.32   vlan4011@bond1\n 5 D 198.51.100.33/32   198.51.100.33    pppoe-out1\n"];

const V6ROUTES = "IPv6 Routing Table - default - 5 entries\nCodes: C - Connected, L - Local, S - Static, U - Per-user Static route\n       B - BGP, R - RIP, O - OSPF Intra, OI - OSPF Inter, OE1 - OSPF ext 1\n       OE2 - OSPF ext 2, ND - ND Default, NDp - ND Prefix, l - LISP\n\nS   ::/0 [1/0]\n     via 2001:DB8::1, Vlan1\nC   2001:DB8::/64 [0/0]\n     via Vlan1, directly connected\nL   2001:DB8::2/128 [0/0]\n     via Vlan1, receive\nS   2001:DB8:100::/48 [1/0]\n     via Null0, directly connected\nL   FF00::/8 [0/0]\n     via Null0, receive\n";

test('a top-level list keeps no child copy whose parent opens several records: ports stay under their aggregator (#605 review 2)', withEngine(async (t, bridge) => {
    const samples = CHANNELS.map((text, i) => ({ name: `c${i}`, text }));
    const { r, fail } = await check(bridge, samples);
    if (!r.gate1.passed) return;
    // port2.4.1-4 are sa7's, port2.4.5-6 sa8's: in their aggregator's record.
    const out = r.samples[0].output;
    within(out, 'member', 'sa7').forEach(rec => assert.match(JSON.stringify(rec), /port2\.4\.4/, fail));
    within(out, 'member', 'sa8').forEach(rec => assert.doesNotMatch(JSON.stringify(rec), /port2\.4\.4/, fail));
    assert.ok(holders(out, 'port2.4.4').every(rec => !Object.prototype.hasOwnProperty.call(rec, 'member')), fail);
    assert.ok(within(out, 'member', 'sa7').length > 0, fail);
}));

test('a copy left out keeps every value: no line reading "2 D" as one cell replaces "2" and "D" (#605 review 2)', withEngine(async (t, bridge) => {
    const samples = ADDRESSES.map((text, i) => ({ name: `a${i}`, text }));
    const { r, fail } = await check(bridge, samples);
    if (!r.gate1.passed) return;
    r.samples.forEach(s => assert.equal(holders(s.output, '2 D').length, 0, fail));
}));

test('a next hop with no address, led by the word of one with an address, is a next hop of its route (#605 review 2)', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, [{ name: 'v6', text: V6ROUTES }]);
    assert.ok(r.gate1.passed, fail);
    assert.doesNotMatch(tpl, /summaries/, fail);
    const routes = r.samples[0].output[0].routes;
    assert.deepEqual(routes.map(x => (x.nexthops || []).length), [1, 1, 1, 1, 1], fail);
    assert.deepEqual(routes[4].nexthops, [{ interface: 'Null0' }], fail);
}));

// Neighbours in three column orders; the last sample's rows are two
// neighbours, one with no system name ("-") (#605 review 3).
const NEIGHBOURS = ["Chassis ID : * -- -- Nearest nontpmr bridge neighbor\n             # -- -- Nearest customer bridge neighbor\n             Default -- -- Nearest bridge neighbor\nSystem Name          Local Interface Chassis ID      Port ID\nDS-TEST-001          XGE1/0/1        02aa-fa00-0001  Ten-GigabitEthernet1/0/30  \nDS-TEST-002          XGE1/0/17       02bb-3800-0002  Ten-GigabitEthernet1/0/29  \nDS-TEST-003          XGE1/0/19       02aa-fa00-0003  Ten-GigabitEthernet1/0/54  \nDS-TEST-004          XGE1/0/21       02aa-fa00-0004  Ten-GigabitEthernet1/0/32  \n", "Chassis ID : * -- -- Nearest nontpmr bridge neighbor\n             # -- -- Nearest customer bridge neighbor\n             Default -- -- Nearest bridge neighbor\nLocal Interface Chassis ID      Port ID                    System Name          \nXGE1/0/0/1      02aa-fa00-0033  Ten-GigabitEthernet1/0/47  CORE07\nXGE1/0/0/2      02aa-fa00-0033  Ten-GigabitEthernet2/0/47  CORE07\n", "System Name          Local Interface Chassis ID      Port ID\nPHONE00000000A0.exam GE1/0/24        192.0.2.3        02BBCCDDEEFF:P1\nple.com\nCORE07             XGE1/0/29       02aa-fa00-0033  Ten-GigabitEthernet1/0/17\n-                    GE2/0/45        PHONE00000000A0 Port 1\n"];

test('a copy is left out only for a line whose record holds no other row: two neighbours never share a record (#605 review 3)', withEngine(async (t, bridge) => {
    const samples = NEIGHBOURS.map((text, i) => ({ name: `n${i}`, text }));
    const { r, fail } = await check(bridge, samples);
    if (!r.gate1.passed) return;
    // CORE07's row and the "-" row (GE2/0/45) are two neighbours: no record
    // holds values of both.
    const out = r.samples[2].output;
    holders(out, 'XGE1/0/29').forEach(rec => assert.ok(!Object.values(rec).includes('GE2/0/45'), fail));
}));

test('captures glued into one word are written with no space and matched as one word (#605)', () => {
    const { simMatch } = gc._internal;
    const tl = {
        indent: '', parts: [
            { name: 'distance', type: 'int', prefix: '[', suffix: '/' },
            { name: 'metric', type: 'int', suffix: ']', glue: true },
            { lit: 'via' },
            { name: 'nexthop', type: 'ip' },
        ],
    };
    assert.deepEqual(simMatch(tl, '[110/2] via 192.0.2.1'), ['110', '2', '192.0.2.1']);
    assert.equal(simMatch(tl, '[110/x] via 192.0.2.1'), null);
    assert.equal(simMatch(tl, '[110 /2] via 192.0.2.1'), null);
});

test('a statement\'s words value takes words each with a letter: a name with a digit, never a number or an address (#605 review)', () => {
    const { simMatch } = gc._internal;
    const tl = { indent: '', parts: [{ lit: 'if-match' }, { name: 'if_match', type: 'cell', letters: true }] };
    assert.deepEqual(simMatch(tl, 'if-match ip address prefix-list PL_10'), ['ip address prefix-list PL_10']);
    assert.equal(simMatch(tl, 'if-match cost 10'), null);
    const gw = { indent: '', parts: [{ lit: 'Gateway' }, { lit: 'is' }, { name: 'gateway', type: 'cell', letters: true }] };
    assert.deepEqual(simMatch(gw, 'Gateway is not set'), ['not set']);
    assert.equal(simMatch(gw, 'Gateway is 192.0.2.1 to network 0.0.0.0'), null);
});
