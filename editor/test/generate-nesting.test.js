// Tests for the Generate heuristic's records and nesting: several
// "label: value" pairs on one line and records separated by blank lines
// (#517); labels right-aligned on their colon and tables under a "Label:"
// line (#515).
// Run from the repo root:
//   node --test editor/test/*.test.js
// The samples are excerpts of ntc-templates test data (Apache 2.0), with
// documentation IPs.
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

/** check runs gate 1 and the parse with the real engine. */
async function check(bridge, samples, tpl) {
    const list = (Array.isArray(samples) ? samples : [samples]).map((s, i) => (typeof s === 'string' ? { name: `s${i + 1}`, text: s } : s));
    const r = await gc.checkCandidate(bridge, { samples: list }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    assert.ok(r.gate1.passed, `${tpl}\n${r.gate1.failures.map(f => `${f.rule}: ${f.message} @ ${f.template_text || ''} ${JSON.stringify(f.lines || [])}`).join('\n')}`);
    return r;
}

/** recordsAt is the list at path (group names) in a sample's output. */
function recordsAt(output, ...names) {
    let v = Array.isArray(output) ? output[0] : output;
    for (const n of names) {
        v = Array.isArray(v) ? v.flatMap(x => (x[n] === undefined ? [] : [x[n]])) : v[n];
        v = Array.isArray(v) ? v.flat() : v;
    }
    return Array.isArray(v) ? v : v === undefined ? [] : [v];
}

// ------------------------------------------------------------- #517

// cisco_ios show inventory: two "label: value" pairs on the first line of
// each block, three on the second, quoted values with spaces, an empty
// value ("PID:      ,"), blocks separated by blank lines.
const INVENTORY = `NAME: "3640 chassis", DESCR: "3640 chassis"
PID:                   , VID: 0xFF, SN: FF1045C5

NAME: "One port Fastethernet TX", DESCR: "One port Fastethernet TX"
PID: NM-1FE-TX=        , VID: 1.0, SN: 7720321

NAME: "Slot 2", DESCR: "40G Ethernet Expansion Module"
PID: NM-2FE2W=         , VID: V01, SN: 7720322
`;

// cisco_nxos show inventory: two spaces after each comma, a space before
// some commas.
const INVENTORY_NXOS = `NAME: "Chassis",  DESCR: "Nexus9000 C9396PX Chassis"
PID: N9K-C9396PX         ,  VID: V02 ,  SN: SAL1819S6LU

NAME: "Slot 1",  DESCR: "1/10G SFP+ Ethernet Module"
PID: N9K-C9396PX         ,  VID: V02 ,  SN: SAL1819S6LU
`;

test('several "label: value" pairs on one line give a field per pair named from its label (#517)', () => {
    const tpl = gc.heuristicTemplate(INVENTORY);
    const names = vars(tpl);
    ['name', 'descr', 'pid', 'vid', 'sn'].forEach(n => assert.ok(names.includes(n), `${n} missing:\n${tpl}`));
    // One field per label, no field named from a value, no colN.
    names.forEach(n => assert.doesNotMatch(n, /^col\d+$|_\d+$|chassis|fastethernet/, `${n}:\n${tpl}`));
    // Each pair keeps its label literal; the quotes are literal text around
    // the capture, not part of it.
    assert.match(lineOf(tpl, 'name'), /^NAME: "\{\{ name [^}]*\}\}", DESCR: "\{\{ descr [^}]*\}\}"$/, tpl);
    assert.match(lineOf(tpl, 'pid'), /^PID: \{\{ pid [^}]*\}\} , VID: \{\{ vid [^}]*\}\}, SN: \{\{ sn [^}]*\}\}$/, tpl);
});

test('blocks separated by blank lines are one list group started by their first label (#517)', () => {
    const tpl = gc.heuristicTemplate(INVENTORY);
    const groups = groupNames(tpl);
    assert.equal(groups.length, 1, tpl);
    assert.match(tpl, new RegExp(`<group name="${groups[0]}\\*">`), tpl);
    // The group starts at the first label's line: its first line (TTP's
    // start), and no other line holds _start_.
    const body = tpl.split('\n').filter(l => l && !l.startsWith('<'));
    assert.match(body[0], /^NAME: /, tpl);
    body.filter(l => l.includes('_start_')).forEach(l => assert.match(l, /^NAME: /, tpl));
    // cisco_xr show inventory: a timestamp line before the blocks keeps its
    // own group; every line of a block is in the blocks' group.
    const xr = 'Tue Jan 16 13:30:53.501 AEST\n\n' + INVENTORY;
    const t2 = gc.heuristicTemplate(xr);
    const blocks = t2.match(/<group name="names\*">\n([\s\S]*?)<\/group>/);
    assert.ok(blocks, t2);
    assert.match(blocks[1], /^NAME: /m, t2);
    assert.match(blocks[1], /^PID: /m, t2);
});

test('multi-pair records pass gate 1 and give one record per block, quoted values whole (#517)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(INVENTORY);
    const r = await check(bridge, INVENTORY, tpl);
    const [g] = groupNames(tpl);
    const recs = recordsAt(r.samples[0].output, g);
    assert.equal(recs.length, 3, JSON.stringify(r.samples[0].output));
    assert.deepEqual(recs.map(x => x.name), ['3640 chassis', 'One port Fastethernet TX', 'Slot 2']);
    assert.deepEqual(recs.map(x => x.descr), ['3640 chassis', 'One port Fastethernet TX', '40G Ethernet Expansion Module']);
    assert.deepEqual(recs.map(x => x.pid || ''), ['', 'NM-1FE-TX=', 'NM-2FE2W=']);
    assert.deepEqual(recs.map(x => String(x.vid)), ['0xFF', '1.0', 'V01']);
    assert.deepEqual(recs.map(x => String(x.sn)), ['FF1045C5', '7720321', '7720322']);
}));

test('multi-pair lines with other spacing around the commas pass gate 1, alone and with another sample (#517)', withEngine(async (t, bridge) => {
    const nx = gc.heuristicTemplate(INVENTORY_NXOS);
    const r = await check(bridge, INVENTORY_NXOS, nx);
    const recs = recordsAt(r.samples[0].output, groupNames(nx)[0]);
    assert.deepEqual(recs.map(x => x.descr), ['Nexus9000 C9396PX Chassis', '1/10G SFP+ Ethernet Module']);
    assert.deepEqual(recs.map(x => x.vid), ['V02', 'V02']);
    const both = [{ name: 'ios', text: INVENTORY }, { name: 'nxos', text: INVENTORY_NXOS }];
    const tpl = gc.heuristicTemplate(both);
    const r2 = await check(bridge, both, tpl);
    r2.samples.forEach(s => recordsAt(s.output, groupNames(tpl)[0]).forEach(x => {
        assert.ok(x.name && !x.name.includes('"'), JSON.stringify(x));
        assert.ok(x.sn, JSON.stringify(x));
    }));
}));

// cisco_ios show snmp group: pairs set apart by runs of spaces, a colon
// glued to its value ("security model:v3"), a label with a space before
// its colon ("readview :"), and a line with one pair or two.
const SNMP_GROUP = `groupname: GROUP1                           security model:v3 priv
contextname: <no context specified>         storage-type: nonvolatile
readview : g1readview                       writeview: <no writeview specified>
notifyview: g1notifyview
row status: active      access-list: snmp-acl-name

groupname: ILMI                             security model:v1
contextname: <no context specified>         storage-type: permanent
readview : *ilmi                            writeview: *ilmi
notifyview: <no notifyview specified>
row status: active
`;

test('pairs set apart by spaces, with a glued colon or a space before it, are one field each (#517)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(SNMP_GROUP);
    const names = vars(tpl);
    ['groupname', 'security_model', 'contextname', 'storage_type', 'readview', 'writeview', 'notifyview', 'row_status', 'access_list']
        .forEach(n => assert.ok(names.includes(n), `${n} missing:\n${tpl}`));
    // "row status" with or without "access-list" is the same field.
    assert.ok(!names.includes('row_status_2'), tpl);
    const r = await check(bridge, SNMP_GROUP, tpl);
    const recs = recordsAt(r.samples[0].output, groupNames(tpl)[0]);
    assert.equal(recs.length, 2, JSON.stringify(r.samples[0].output));
    assert.deepEqual(recs.map(x => x.groupname), ['GROUP1', 'ILMI']);
    assert.deepEqual(recs.map(x => x.security_model), ['v3 priv', 'v1']);
    assert.deepEqual(recs.map(x => x.contextname), ['<no context specified>', '<no context specified>']);
    assert.deepEqual(recs.map(x => x.writeview), ['<no writeview specified>', '*ilmi']);
    assert.deepEqual(recs.map(x => x.access_list), ['snmp-acl-name', undefined]);
}));

test('a value holding something like a label that is no label keeps the line as one pair (#517)', () => {
    // "OM3:" has a digit, so it is no label: the line isn't read as pairs
    // with a value that swallows it.
    const text = '        Length SMF: 0KM, OM3: 100M, OM2: 30M, Copper: 0M\n        Vendor Name: CISCO\n';
    const tpl = gc.heuristicTemplate(text);
    assert.ok(!vars(tpl).includes('copper'), tpl);
    // A MAC after a run of spaces is a value, not an "aa:" label (eltex).
    const mac = gc.heuristicTemplate('System MAC Address:                       aa:bb:cc:dd:ff:00\nSystem Name:                              sw1\n');
    assert.match(mac, /System MAC Address: \{\{ system_mac_address \| MAC \}\}/, mac);
});

test('a pair value with numbers and units is typed, and an empty value before a lone space and comma is read (#517)', withEngine(async (t, bridge) => {
    // cisco_asa show vpn-sessiondb detail l2l; oneaccess voip calls.
    const asa = `   Rekey Int (T): 86400 Seconds          Rekey Left(T): 63814 Seconds
   Rekey Int (T): 28800 Seconds          Rekey Left(T): 10903 Seconds
`;
    const tpl = gc.heuristicTemplate(asa);
    assert.match(tpl, /Rekey Int \(T\): \{\{ rekey_int_t \| DIGIT \| to_int \}\} Seconds Rekey Left\(T\): \{\{ rekey_left_t \| DIGIT \| to_int \}\} Seconds/, tpl);
    await check(bridge, asa, tpl);
    const voip = `     calling : 93761462, called : 32472700
     calling : , called : 32472989
`;
    const r = await check(bridge, voip, gc.heuristicTemplate(voip));
    assert.match(JSON.stringify(r.samples[0].output), /32472989/);
}));

test('a value that holds the separator keeps the line one label: value (#517)', () => {
    // cisco_nxos show bgp … detail: "not best reason:" after a value with commas.
    const text = `  Path type: external, path is valid, not best reason: Local Preference, no labeled nexthop
  Path type: internal, path is valid, is best path, no labeled nexthop, in rib
`;
    const tpl = gc.heuristicTemplate(text);
    assert.ok(!vars(tpl).includes('not_best_reason'), tpl);
});

// ------------------------------------------------------------- #515

// cisco_ios show tacacs: labels right-aligned on their colon under a
// heading line, two servers.
const TACACS = `Tacacs+ Server -  public  :
            Server address: 192.0.2.140
               Server port: 49
              Socket opens:     138084
             Socket closes:     137992
             Socket aborts:          0
             Socket errors:          0
           Socket Timeouts:         59
   Failed Connect Attempts:         52
        Total Packets Sent:     147753
        Total Packets Recv:     147693


Tacacs+ Server -  public  :
            Server address: 198.51.100.140
               Server port: 49
              Socket opens:       2027
             Socket closes:       2027
             Socket aborts:          0
             Socket errors:          0
           Socket Timeouts:          0
   Failed Connect Attempts:          2
        Total Packets Sent:       2053
        Total Packets Recv:       2053
`;

const TACACS_FIELDS = ['server_address', 'server_port', 'socket_opens', 'socket_closes', 'socket_aborts', 'socket_errors', 'socket_timeouts',
    'failed_connect_attempts', 'total_packets_sent', 'total_packets_recv'];

test('labels right-aligned on their colon are one block at one level, not nested groups (#515)', () => {
    const tpl = gc.heuristicTemplate(TACACS);
    const names = vars(tpl);
    TACACS_FIELDS.forEach(n => assert.equal(names.filter(x => x === n).length, 1, `${n} once:\n${tpl}`));
    // The block is one group (named from its heading line or its first
    // label), not a group cut wherever the label length changes.
    const groups = groupNames(tpl);
    assert.equal(groups.length, 1, tpl);
    ['failed_connect_attempts', 'total_packets_recv'].forEach(g => assert.ok(!groups.includes(g), tpl));
});

test('right-aligned labels pass gate 1 and give every field in each record (#515)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(TACACS);
    const r = await check(bridge, TACACS, tpl);
    const recs = recordsAt(r.samples[0].output, groupNames(tpl)[0]);
    assert.equal(recs.length, 2, JSON.stringify(r.samples[0].output));
    recs.forEach(x => TACACS_FIELDS.forEach(n => assert.ok(x[n] !== undefined, `${n} in ${JSON.stringify(x)}`)));
    assert.deepEqual(recs.map(x => x.server_address), ['192.0.2.140', '198.51.100.140']);
    assert.deepEqual(recs.map(x => x.total_packets_recv), [147693, 2053]);
}));

test('a line set deeper under a label line, with its colon elsewhere, is still nested (#515)', withEngine(async (t, bridge) => {
    // Real hierarchy: each "Neighbor" has child lines indented under it.
    const text = `Neighbor: 192.0.2.1
    State: up
    Uptime: 10
Neighbor: 192.0.2.2
    State: down
    Uptime: 20
`;
    const tpl = gc.heuristicTemplate(text);
    assert.match(tpl, /<group name="neighbor\*">/, tpl);
    const r = await check(bridge, text, tpl);
    const recs = recordsAt(r.samples[0].output, 'neighbor');
    assert.deepEqual(recs.map(x => x.state), ['up', 'down']);
}));

test('two label lines whose colons line up by chance under a heading stay nested (#515)', () => {
    // cisco_ios show dhcp lease: "Temp default-gateway addr:" and its first
    // child line share a colon column; the next child doesn't.
    const text = `Temp default-gateway addr: 192.0.2.129
   Next timer fires after: 00:37:36
   Retry count: 1   Client-ID: cisco-0001
Temp default-gateway addr: 192.0.2.130
   Next timer fires after: 00:12:36
   Retry count: 2   Client-ID: cisco-0002
`;
    const tpl = gc.heuristicTemplate(text);
    assert.match(tpl, /<group name="temp_default_gateway_addr\*">\nTemp default-gateway addr:/, tpl);
});

test('a "Label:" line whose value is one run of words is no table header (#515)', () => {
    const text = `  Description: from boo to donkey
  BGP state = Established, up for 1w2d
  Description: from foo to baz
  BGP state = Idle, up for 2w2d
`;
    const tpl = gc.heuristicTemplate(text);
    assert.match(tpl, /^  Description: .*\{\{ description/m, tpl);
    assert.doesNotMatch(tpl, /Description:.*_start_/, tpl);
});

// juniper_junos show lacp interfaces: a "Label:" line whose value is a
// row of column names over the rows below it.
const LACP = `Aggregated interface: ae33
    LACP state:       Role   Exp   Def  Dist  Col  Syn  Aggr  Timeout  Activity
      xe-0/0/0:0     Actor    No    No   Yes  Yes  Yes   Yes     Fast    Active
      xe-0/0/0:0   Partner    No    No   Yes  Yes  Yes   Yes     Slow    Active
    LACP protocol:        Receive State  Transmit State          Mux State
      xe-0/0/0:0                Current   Slow periodic Collecting distributing

Aggregated interface: ae111
    LACP state:       Role   Exp   Def  Dist  Col  Syn  Aggr  Timeout  Activity
      et-0/0/32      Actor    No    No   Yes  Yes  Yes   Yes     Fast    Active
      et-0/0/32    Partner    No    No   Yes  Yes  Yes   Yes     Fast    Active
      et-0/0/33      Actor    No    No   Yes  Yes  Yes   Yes     Fast    Active
      et-0/0/33    Partner    No    No   Yes  Yes  Yes   Yes     Fast    Active
    LACP protocol:        Receive State  Transmit State          Mux State
      et-0/0/32                 Current   Fast periodic Collecting distributing
      et-0/0/33                 Current   Fast periodic Collecting distributing
`;

test('a "Label:" line whose value is a row of column names is a table header (#515)', () => {
    const tpl = gc.heuristicTemplate(LACP);
    const names = vars(tpl);
    ['role', 'exp', 'def', 'dist', 'col', 'syn', 'aggr', 'timeout', 'activity'].forEach(n => assert.ok(names.includes(n), `${n} missing:\n${tpl}`));
    ['receive_state', 'transmit_state', 'mux_state'].forEach(n => assert.ok(names.includes(n), `${n} missing:\n${tpl}`));
    // The header isn't captured as a value, and no column is colN.
    assert.ok(!names.includes('lacp_state') || !/LACP state: \{\{/.test(tpl), tpl);
    names.forEach(n => assert.doesNotMatch(n, /^col\d+$/, tpl));
});

test('a table under a "Label:" line is nested in its section and passes gate 1 (#515)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate(LACP);
    const r = await check(bridge, LACP, tpl);
    const out = r.samples[0].output;
    const top = groupNames(tpl)[0];
    const secs = recordsAt(out, top);
    assert.equal(secs.length, 2, JSON.stringify(out));
    // The state rows of each section are under it: 2 and 4.
    const stateRows = s => Object.values(s).map(v => (Array.isArray(v) ? v : [v])).find(v => v[0] && v[0].role !== undefined) || [];
    assert.deepEqual(secs.map(s => stateRows(s).length), [2, 4], JSON.stringify(out));
    const rows = JSON.stringify(out);
    assert.match(rows, /"role":"Partner"/, rows);
    assert.match(rows, /"transmit_state":"Slow periodic"/, rows);
}));

// ------------------------------------------------- review round 1 (#546)

test('right-aligned labels repeated under each parent stay nested under it (#515)', withEngine(async (t, bridge) => {
    // The same labels in one colon column under each "VRF:": the run of
    // aligned labels ends where a label comes again, so each "Peer:" is a
    // section holding its own "AS :".
    const text = `VRF: red
  Peer: 192.0.2.1
   AS : 65001
  Peer: 192.0.2.2
   AS : 65002
  Peer: 192.0.2.3
   AS : 65003
VRF: blue
  Peer: 192.0.2.9
   AS : 65009
`;
    const tpl = gc.heuristicTemplate(text);
    assert.equal(vars(tpl).filter(n => n === 'as').length, 1, tpl);
    const r = await check(bridge, text, tpl);
    const vrfs = recordsAt(r.samples[0].output, 'vrf');
    assert.deepEqual(vrfs.map(v => v.vrf), ['red', 'blue'], JSON.stringify(r.samples[0].output));
    assert.match(JSON.stringify(vrfs[0]), /65003/);
    assert.doesNotMatch(JSON.stringify(vrfs[0]), /65009/);
    assert.match(JSON.stringify(vrfs[1]), /65009/);
}));

test('aligned "Group:" and "Name:" lines repeated per group keep each name under its group (#515)', withEngine(async (t, bridge) => {
    const text = `     Group: A
      Name: x
     Group: B
      Name: y
      Name: z
`;
    const tpl = gc.heuristicTemplate(text);
    assert.match(tpl, /Group: \{\{ group \}\}\n<group/, tpl);
    const r = await check(bridge, text, tpl);
    const groups = recordsAt(r.samples[0].output, groupNames(tpl)[0]);
    assert.equal(groups.length, 2, JSON.stringify(r.samples[0].output));
    assert.doesNotMatch(JSON.stringify(groups[0]), /"z"/, JSON.stringify(groups));
    assert.match(JSON.stringify(groups[1]), /"y".*"z"|"z".*"y"/, JSON.stringify(groups));
}));

test('a right-aligned label continued on consecutive lines stays in its block (#515)', () => {
    // ruckus_fastiron show vlan: "Tagged Ports:" on several lines in a row
    // is one list, not a new parent; "Untagged Ports:" isn't a section.
    const text = `PORT-VLAN 1, Name [None], Priority level0, Off
 Untagged Ports: None
   Tagged Ports: (U1/M1)   1   2   3
   Tagged Ports: (U1/M2)   5   6
 Mac-Vlan Ports: None
     Monitoring: Disabled

PORT-VLAN 9, Name Desk, Priority level0, Off
 Untagged Ports: (U1/M1)  13  14
 Untagged Ports: (U1/M1)  25  26
   Tagged Ports: (U1/M2)   1
 Mac-Vlan Ports: None
     Monitoring: Disabled
`;
    const tpl = gc.heuristicTemplate(text);
    assert.equal(tpl.split('\n').filter(l => l.includes('Untagged Ports:')).length, 1, tpl);
    assert.equal(tpl.split('\n').filter(l => l.includes('Tagged Ports:') && !l.includes('Untagged')).length, 1, tpl);
    // No group nested under "Untagged Ports:" (the port lists' spacing is
    // another limit: gate 1 fails on it before and after this change).
    assert.match(tpl, /Untagged Ports: \{\{ untagged_ports [^\n]*\n<\/group>/, tpl);
});

test('an "Interface:" line and its right-aligned labels repeated per interface are one record each (#515)', withEngine(async (t, bridge) => {
    const text = `Interface: Gi0/1
    Speed: 1000
    Mode : full
    MTU  : 1500
Interface: Gi0/2
    Speed: 100
    Mode : half
    MTU  : 9000
`;
    const tpl = gc.heuristicTemplate(text);
    assert.equal(groupNames(tpl).length, 1, tpl);
    const r = await check(bridge, text, tpl);
    const recs = recordsAt(r.samples[0].output, groupNames(tpl)[0]);
    assert.deepEqual(recs.map(x => [x.interface, x.speed, x.mode, x.mtu]), [['Gi0/1', 1000, 'full', 1500], ['Gi0/2', 100, 'half', 9000]], JSON.stringify(recs));
}));

test('a "Label:value" glued after two spaces with colons in its value keeps the line readable (#517)', withEngine(async (t, bridge) => {
    // "Mac:" is no label (its value holds colons), so "Port:"'s value would
    // run over two spaces into it: the line is no pair line.
    for (const text of ['Port: Gi1  Mac:de:ad:be:ef:00:01  Vlan:10\nPort: Gi2  Mac:de:ad:be:ef:00:02  Vlan:20\n',
        'Status: up  Uptime:12:34:56  Load:5\nStatus: down  Uptime:01:02:03  Load:7\n']) {
        const tpl = gc.heuristicTemplate(text);
        const r = await check(bridge, text, tpl);
        const out = JSON.stringify(r.samples[0].output);
        assert.match(out, /de:ad:be:ef:00:02|01:02:03/, `${tpl}\n${out}`);
    }
}));

test('a label twice on one line gives two fields (#517)', withEngine(async (t, bridge) => {
    const text = 'Port: Gi1, Speed: 1000, Port: Gi2, Speed: 100\nPort: Gi3, Speed: 10, Port: Gi4, Speed: 1000\n';
    const tpl = gc.heuristicTemplate(text);
    assert.deepEqual(vars(tpl), ['port', 'speed', 'port_2', 'speed_2'], tpl);
    const r = await check(bridge, text, tpl);
    const recs = recordsAt(r.samples[0].output, groupNames(tpl)[0]);
    assert.deepEqual(recs.map(x => [x.port, x.port_2]), [['Gi1', 'Gi2'], ['Gi3', 'Gi4']], JSON.stringify(recs));
}));

test('a "Label:" line holding pairs with values is no table header (#515)', () => {
    const text = `Port: Gi1
  Mode: access   State: up
        vlan10   192.0.2.1
        vlan20   192.0.2.2
Port: Gi2
  Mode: access   State: up
        vlan30   192.0.2.3
`;
    const tpl = gc.heuristicTemplate(text);
    assert.match(tpl, /Mode: \{\{ mode \}\} State: \{\{ state \}\}/, tpl);
    assert.doesNotMatch(tpl, /_start_/, tpl);
});

test('a "Label:" line whose value differs between blocks is no table header (#515)', () => {
    const text = `Policy: allow-web
  Members:   Alpha Team   Beta Team
             host-a       192.0.2.1     web
             host-b       192.0.2.2     db
Policy: deny-all
  Members:   Gamma Team   Delta Team
             host-c       192.0.2.3     web
`;
    const tpl = gc.heuristicTemplate(text);
    assert.doesNotMatch(tpl, /Members: .*_start_/, tpl);
    assert.ok(!vars(tpl).includes('beta_team') && !vars(tpl).includes('members_alpha_team'), tpl);
});

test('a "Label:" value in one cell is no table header, in two cells it is (#515)', () => {
    const one = `Port: Gi1
  Members: Alpha Team Beta
           vlan10     192.0.2.1
           vlan20     192.0.2.2
Port: Gi2
  Members: Alpha Team Beta
           vlan30     192.0.2.3
`;
    const tpl = gc.heuristicTemplate(one);
    assert.match(tpl, /Members: \{\{ members/, tpl);
    const two = one.replace(/Alpha Team Beta/g, 'Alpha Team   Beta').replace(/vlan(\d0)     /g, 'vlan$1       ');
    const tpl2 = gc.heuristicTemplate(two);
    assert.match(tpl2, /Members: Alpha Team Beta \{\{ _start_ \}\}/, tpl2);
});

test('a "Label:" line is no table header when a row holds a header word in its place (#515)', () => {
    const text = `Port: Gi1
  Members:   Alpha   Beta     Gamma
             vlan10  Beta     192.0.2.1
             vlan20  web      192.0.2.2
Port: Gi2
  Members:   Alpha   Beta     Gamma
             vlan30  db       192.0.2.3
`;
    const tpl = gc.heuristicTemplate(text);
    assert.match(tpl, /Members: \{\{ members/, tpl);
});

test('a quoted value empty in every line keeps its quotes (#517)', withEngine(async (t, bridge) => {
    const text = `NAME: "Fan 1", DESCR: ""
PID: B-2 , VID: V02 , SN: X2

NAME: "Fan 2", DESCR: ""
PID: B-3 , VID: V02 , SN: X3
`;
    const tpl = gc.heuristicTemplate(text);
    assert.match(tpl, /DESCR: ""|DESCR: "\{\{ descr/, tpl);
    const r = await check(bridge, text, tpl);
    const recs = recordsAt(r.samples[0].output, groupNames(tpl)[0]);
    assert.deepEqual(recs.map(x => x.name), ['Fan 1', 'Fan 2'], JSON.stringify(recs));
}));

test('a label inside a quoted value is no label (#517)', withEngine(async (t, bridge) => {
    const text = `NAME: "Slot 1, DESCR: fake", DESCR: "Real module"
PID: A-1 , VID: V01 , SN: X1
NAME: "Chassis", DESCR: ""
PID: B-2 , VID: V02 , SN: X2
`;
    const tpl = gc.heuristicTemplate(text);
    // One "DESCR:" per line, quoted: no unquoted form reads "fake", as well.
    assert.deepEqual([...new Set(vars(tpl))].sort(), ['descr', 'name', 'pid', 'sn', 'vid'], tpl);
    const r = await check(bridge, text, tpl);
    const recs = recordsAt(r.samples[0].output, groupNames(tpl)[0]);
    assert.deepEqual(recs.map(x => [x.name, x.descr]), [['Slot 1, DESCR: fake', 'Real module'], ['Chassis', '']], JSON.stringify(recs));
}));

test('a quoted form read by the unquoted form of its label is one template line (#517)', withEngine(async (t, bridge) => {
    // arista_eos show interfaces: "Description: x" and "Description: \"x\"".
    const text = `Description: uplink to core
Description: "Test interface Et1"
Description: spare
`;
    const tpl = gc.heuristicTemplate(text);
    assert.equal(tpl.split('\n').filter(l => l.startsWith('Description:')).length, 1, tpl);
    await check(bridge, text, tpl);
}));

test('a rest-of-line value that would read a longer form of its line is single-spaced words (#517)', withEngine(async (t, bridge) => {
    const text = `Name: alpha beta
Name: gamma delta  Status: up
Name: epsilon zeta
Name: eta theta  Status: down
`;
    const tpl = gc.heuristicTemplate(text);
    const r = await check(bridge, text, tpl);
    const recs = recordsAt(r.samples[0].output, groupNames(tpl)[0]);
    assert.deepEqual(recs.map(x => [x.name, x.status]), [['alpha beta', undefined], ['gamma delta', 'up'], ['epsilon zeta', undefined], ['eta theta', 'down']], JSON.stringify(recs));
}));

test('a glued "label:value" is a pair only after two spaces, not after a hex label or before another colon (#517)', () => {
    // edgecore "Disabled, scale:8M": after ", " the glued word is part of the value.
    const scale = gc.heuristicTemplate('Policer: Disabled, scale:8M\nPolicer: Enabled, scale:16M\n');
    assert.ok(!vars(scale).includes('scale'), scale);
    // A hex word before a colon ("ab:12") is a value, not a label.
    const hex = gc.heuristicTemplate('Gateway:  ab:12  Age: 5\nGateway:  cd:34  Age: 7\n');
    assert.ok(!vars(hex).includes('ab') && vars(hex).includes('gateway'), hex);
    // A glued value holding another colon ("slot:disk0:/x") is a value.
    const boot = gc.heuristicTemplate('Boot:  slot:disk0:/image.bin  Mode: auto\nBoot:  slot:disk1:/other.bin  Mode: manual\n');
    assert.ok(!vars(boot).includes('slot') && vars(boot).includes('boot'), boot);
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

/** deep is n blocks of nested lines, each level indented two more and right-aligned label lines at the bottom. */
function deep(n) {
    const out = [];
    for (let i = 0; i < n; i++) {
        out.push(`Block ${i}:`);
        for (let d = 1; d <= 12; d++) out.push(`${' '.repeat(2 * d)}Level ${d} item ${i}`);
        out.push(`            Server address: 192.0.2.${i % 250}`);
        out.push(`               Server port: ${i}`);
        out.push(`   Failed Connect Attempts: ${i * 3}`);
        out.push(`NAME: "slot ${i}", DESCR: "card ${i}"`);
        out.push(`PID: X-${i}   , VID: V0${i % 9}, SN: S${i}`);
        out.push('');
    }
    return out.join('\n') + '\n';
}

test('deeply nested and multi-pair input builds in bounded time (#515, #517)', async () => {
    const small = await bestMs(deep(500), 20000);
    const large = await bestMs(deep(2000), 20000);
    assert.ok(large < 6000, `2,000 blocks took ${large} ms`);
    // 4x the input: linear is ~4x, quadratic 16x; 10x leaves room for a noisy runner.
    assert.ok(large < 10 * Math.max(small, 50), `2,000 blocks took ${large} ms, 500 took ${small} ms`);
});
