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

// --------------------------------------------------- code columns (#605)

test('a code column of any width is one list group, its code one capture reading the legend (#605)', withEngine(async (t, bridge) => {
    const { tpl, r, fail } = await check(bridge, FOUR);
    assert.ok(r.gate1.passed, fail);
    const routes = groupOf(tpl, 'routes*');
    assert.ok(routes, fail);
    // One data group of routes beside the gateway's: no group per code.
    const top = [...tpl.matchAll(/^<group name="([^"]+)">/gm)].map(m => m[1]);
    assert.deepEqual(top.filter(n => n !== 'nexthops*').sort(), ['info', 'routes*'], fail);
    // A line per route shape, each led by the one code capture.
    const lines = routes.split('\n').filter(l => /^\{\{ protocol \|/.test(l));
    assert.ok(lines.length >= 3, fail);
    assert.ok(lines.every(l => l.startsWith('{{ protocol | re("') && /\| lookup\("codes", add_field="protocol_meaning"\) \| _start_ \}\}/.test(l)), fail);
    assert.match(routes, /\{\{ prefix \| [^}]*\}\} \[\{\{ distance \| DIGIT \| to_int \}\}\/\{\{ metric \| DIGIT \| to_int \}\}\] via \{\{ nexthop \| IP \}\}, \{\{ age \| [^}]*\}\}, \{\{ interface \| [^}]*\}\}/, fail);
    assert.match(routes, /\{\{ prefix \| PREFIX \}\} is directly connected, \{\{ interface \| [^}]*\}\}/, fail);
    // The summary lines are the void group's: no data line holds them.
    assert.doesNotMatch(tpl.replace(/<group void="">[\s\S]*?<\/group>/, ''), /subnetted/, fail);
    // The gateway's line is a group of its own, one record.
    assert.match(groupOf(tpl, 'info'), /^<group name="info">\nGateway of last resort is \{\{ gateway_last_resort \| IP(?: \| _start_)? \}\} to network \{\{ network \| IP \}\}\nGateway of last resort is \{\{ gateway_last_resort \| re\("[^"]*"\)(?: \| _start_)? \}\}\n<\/group>$/, fail);

    const out = r.samples.map(s => s.output[0]);
    const r2 = out[1].routes;
    assert.deepEqual(r2.map(x => x.protocol), ['O*E2', 'O E1', 'C', 'L', 'C', 'L', 'O IA', 'C', 'L'], fail);
    const ia = r2.find(x => x.protocol === 'O IA');
    assert.deepEqual(ia, { protocol: 'O IA', prefix: '203.0.113.64/26', distance: 110, metric: 2, nexthop: '198.51.100.1', age: '00:08:09', interface: 'GigabitEthernet0/0' }, fail);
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
            { distance: 110, metric: 2, nexthop: '203.0.113.25', age: '00:08:09', interface: 'GigabitEthernet0/1' },
            { distance: 110, metric: 2, nexthop: '203.0.113.1', age: '00:08:09', interface: 'GigabitEthernet0/0' },
        ],
    }, fail);
    // One record per route: the next hops make none of their own.
    assert.equal(routes.length, 10, fail);
    const last = routes[routes.length - 1];
    assert.deepEqual(last.nexthops, [{ distance: 110, metric: 2, nexthop: '203.0.113.1', age: '00:08:09', interface: 'GigabitEthernet0/0' }], fail);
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
