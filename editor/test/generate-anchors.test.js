// Tests for the Generate heuristic's lines with no anchor (#530): a
// line made only of untyped captures, with no literal word to anchor it,
// matches nearly any line of its word count. Each such line is anchored by
// the label words its lines share, typed from its values, or left to the
// void group when it holds no value. Also the two commands that dropped
// repeated values (dropped-match): a child group named like a variable of
// its parent, and a line set one space out of its block.
// Run from the repo root:
//   node --test editor/test/*.test.js
// The samples are excerpts of ntc-templates test data (Apache 2.0), with
// documentation addresses and invented host names.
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

/** run checks a template with the real engine: the result and its gate 1 rules. */
async function run(bridge, samples, tpl) {
    const list = (Array.isArray(samples) ? samples : [samples]).map((s, i) => (typeof s === 'string' ? { name: `s${i + 1}`, text: s } : s));
    tpl = tpl || gc.heuristicTemplate(list);
    const r = await gc.checkCandidate(bridge, { samples: list }, tpl, { generator: 'heuristic' });
    assert.equal(r.error, '', tpl);
    const rules = new Set(r.gate1.failures.map(f => f.rule));
    const why = `${tpl}\n${r.gate1.failures.map(f => `${f.rule}: ${f.message} @ ${f.template_text || ''} ${JSON.stringify(f.lines || [])}`).join('\n')}`;
    return { tpl, r, rules, why };
}

const unxml = s => s.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
// A re() that takes any word or words is no type: it matches any line's
// words as well as the capture with no pattern does.
const GENERIC = [/^\\S\+$/, /^\\S\*$/, /^\\S\+\(\?: \\S\+\)[*{]/, /^\\S\+\(\?: \+\\S\+\)\*$/, /^\\S\+\(\?: \+\[\^\\s=\]\+\)\*$/, /^\[\^\\x22\]\*$/, /^\[\^\\s,;\]\+\(\?: \[\^\\s,;\]\+\)\*$/];
function untypedVar(v) {
    if (/\|\s*(DIGIT|IP|PREFIX|MAC)\b/.test(v)) return false;
    const m = v.match(/re\("((?:[^"\\]|\\.)*)"\)/);
    if (!m) return true;
    let re = m[1].replace(/\\\\/g, '\\');
    const o = re.match(/^\(\?:(.*)\)\?$/);
    if (o) re = o[1];
    return GENERIC.some(g => g.test(re));
}
/**
 * untypedLines is every data line of tpl made only of untyped captures
 * with no literal word of two letters in a row and no digit (#530).
 */
function untypedLines(tpl) {
    const out = [];
    let inVoid = false;
    tpl.split('\n').forEach(l => {
        if (/^<group void/.test(l)) return void (inVoid = true);
        if (/^\s*<\/?group/.test(l)) return void (inVoid = false);
        if (inVoid) return;
        const vars = (l.match(/\{\{[^}]*\}\}/g) || []).filter(v => !/^\{\{\s*_start_\s*\}\}$/.test(v));
        if (!vars.length) return;
        const lit = unxml(l.replace(/\{\{[^}]*\}\}/g, ' '));
        const anchor = lit.split(/\s+/).some(w => /[A-Za-z]{2}/.test(w) && !/\d/.test(w));
        if (!anchor && vars.every(untypedVar)) out.push(l);
    });
    return out;
}

// Shapes that take nearly any word: a capture with one is weakly typed.
const WEAK = new Set(['[^\\s:]+', '\\S*[A-Za-z]\\S*', '[^\\s\\d]+']);
function weakVar(v) {
    if (/\|\s*(DIGIT|IP|PREFIX|MAC)\b/.test(v)) return false;
    const m = v.match(/re\("((?:[^"\\]|\\.)*)"\)/);
    return !!m && WEAK.has(m[1].replace(/\\\\/g, '\\'));
}
/**
 * weakLines is every data line of tpl with no anchor word and no strongly
 * typed capture, with two or more untyped captures beside weak ones
 * (#530): a weak shape types such a line no more than none.
 */
function weakLines(tpl) {
    const out = [];
    let inVoid = false;
    tpl.split('\n').forEach(l => {
        if (/^<group void/.test(l)) return void (inVoid = true);
        if (/^\s*<\/?group/.test(l)) return void (inVoid = false);
        if (inVoid) return;
        const vars = (l.match(/\{\{[^}]*\}\}/g) || []).filter(v => !/^\{\{\s*_start_\s*\}\}$/.test(v));
        if (!vars.length) return;
        const lit = unxml(l.replace(/\{\{[^}]*\}\}/g, ' '));
        const anchor = lit.split(/\s+/).some(w => /[A-Za-z]{2}/.test(w) && !/\d/.test(w));
        if (!anchor && vars.every(v => untypedVar(v) || weakVar(v)) && vars.filter(untypedVar).length >= 2) out.push(l);
    });
    return out;
}

/** fieldsOf is every field name in an output holding value v. */
function fieldsOf(output, v) {
    const out = new Set();
    const walk = x => {
        if (Array.isArray(x)) x.forEach(walk);
        else if (x && typeof x === 'object') {
            Object.entries(x).forEach(([k, y]) => {
                if (y !== null && typeof y === 'object') walk(y);
                else if (String(y).trim() === v) out.add(k);
                if (Array.isArray(y) && y.some(z => typeof z !== 'object' && String(z).trim() === v)) out.add(k);
            });
        }
    };
    walk(output);
    return out;
}

/** groupsAndVars is each data group's name with its own lines' variable names, and its children. */
function groupTree(tpl) {
    const root = { name: '', vars: new Set(), children: [] };
    const stack = [root];
    tpl.split('\n').forEach(l => {
        const open = l.match(/^<group (?:name="([^"*]+)\*?"|void="")>/);
        if (open) {
            const g = { name: open[1] || '', vars: new Set(), children: [] };
            stack[stack.length - 1].children.push(g);
            stack.push(g);
            return;
        }
        if (/^<\/group>/.test(l)) return void stack.pop();
        [...l.matchAll(/\{\{ (\w+)/g)].forEach(m => stack[stack.length - 1].vars.add(m[1]));
    });
    return root;
}

const CIENA_LLDP = [
    "+--------------------------------------------------------------------------------------------------------------+",
    "|                                                LLDP Neighbors                                                |",
    "+--------------------------------------------------------------------------------------------------------------+",
    "| Remote Addr: 192.0.2.1                                                                                       |",
    "| Remote Addr: 198.51.100.39                                                                                   |",
    "| Remote Addr: 2001:db8::fed1:cd1                                                                              |",
    "| Remote Addr: 2001:db8::fed1:cdf                                                                              |",
    "| System Name: lab-sw1                                                                                         |",
    "| System Desc: Ciena 3916 Service Delivery Switch                                                              |",
    "+-------------+------------------------------------------------------------------------------------------------+",
    "|Local        |                                              Remote                                            |",
    "+-------------+--------------------------------+---------------------------------------------------------------+",
    "|Port         |Port                            |Info                                                           |",
    "+-------------+--------------------------------+---------------------------------------------------------------+",
    "|5            |6                               |  Chassis Id: 9C7A03A10D60                                     |",
    "|             |                                |   Mgmt Addr: 192.0.2.2                                        |",
    "|             |                                |              198.51.100.40                                    |",
    "|             |                                |              2001:db8::fed1:d61                               |",
    "|             |                                |              2001:db8::fed1:d6f                               |",
    "|             |                                | System Name: lab-sw2                                          |",
    "|             |                                | System Desc: Ciena 3916 Service Delivery Switch               |",
    "|             |                                | SyncE Suppt: Not Supported                                    |",
    "|             |                                | SyncE Confg: Not Configured                                   |",
    "+-------------+--------------------------------+---------------------------------------------------------------+",
    "|6            |3                               |  Chassis Id: 9C7A03B86040                                     |",
    "|             |                                |   Mgmt Addr: 192.0.2.250                                      |",
    "|             |                                |              203.0.113.1                                      |",
    "|             |                                |              2001:db8::fec8:6040                              |",
    "|             |                                |              2001:db8::fec8:6041                              |",
    "|             |                                | System Name: lab-sw3                                          |",
    "|             |                                | System Desc: Ciena 5142 Service Aggregation Switch            |",
    "|             |                                | SyncE Suppt: Input and Output                                 |",
    "|             |                                | SyncE Confg: Not Configured                                   |",
    "+-------------+--------------------------------+---------------------------------------------------------------+",
].join("\n") + "\n";

// An invented table of words only, with a header over dashes: the rows
// hold values (names, modes, states) and no digit.
const WORD_TABLE = `VRF       Mode      State
--------  --------  -------
red       Regular   active
blue      Regular   down
green     Static    active
`;

// aruba_os show ap database's flags legend (cut down) under a table: the
// legend is the same text in every sample and holds no value.
const LEGEND = `Name       Group     AP Type  IP Address     Status
----       -----     -------  ----------     ------
ap-east-1  building  635      192.0.2.11     Up
ap-east-2  building  515      192.0.2.12     Down

Flags: 1 = 802.1x authenticated AP use EAP-PEAP;   1+ = 802.1x use EST
       B = Built-in AP;                            C = Cellular RAP;       D = Dirty or no config
       M = Mesh node
       N = Duplicate name;       P = PPPoe AP;     R = Remote AP
`;

// -------------------------------------------------------------- #530

test('no line is made only of untyped captures with no anchor word (#530)', () => {
    [CIENA_LLDP, WORD_TABLE, LEGEND].forEach(text => {
        const tpl = gc.heuristicTemplate([text]);
        assert.deepEqual(untypedLines(tpl), [], tpl);
    });
});

test('ciena lldp: the "| Remote Addr: … |" lines are anchored by their label, one field (#530)', withEngine(async (t, bridge) => {
    const { tpl, r } = await run(bridge, CIENA_LLDP);
    assert.deepEqual(untypedLines(tpl), [], tpl);
    const line = tpl.split('\n').find(l => /Remote Addr: \{\{/.test(l));
    assert.ok(line, tpl);
    const out = r.samples[0].output;
    // Every remote address is read, into one field that holds nothing else.
    const addrs = ['192.0.2.1', '198.51.100.39', '2001:db8::fed1:cd1', '2001:db8::fed1:cdf'];
    const fields = addrs.map(a => [...fieldsOf(out, a)]);
    fields.forEach((f, i) => assert.equal(f.length, 1, `${addrs[i]}: ${JSON.stringify(f)}\n${tpl}`));
    assert.ok(fields.every(f => f[0] === fields[0][0]), JSON.stringify(fields));
    assert.equal(fieldsOf(out, 'lab-sw1').has(fields[0][0]), false, tpl);
}));

test('a table of words only is typed from its values and keeps them (#530)', withEngine(async (t, bridge) => {
    const { tpl, r, why } = await run(bridge, WORD_TABLE);
    assert.deepEqual(untypedLines(tpl), [], tpl);
    assert.ok(r.gate1.passed, why);
    const out = r.samples[0].output;
    ['red', 'blue', 'green'].forEach(v => assert.deepEqual([...fieldsOf(out, v)], ['vrf'], tpl));
    ['Regular', 'Static'].forEach(v => assert.deepEqual([...fieldsOf(out, v)], ['mode'], tpl));
    ['active', 'down'].forEach(v => assert.deepEqual([...fieldsOf(out, v)], ['state'], tpl));
}));

test('a constant legend line with no anchor word goes to the void group (#530)', withEngine(async (t, bridge) => {
    const { tpl, r, why } = await run(bridge, LEGEND);
    assert.deepEqual(untypedLines(tpl), [], tpl);
    assert.doesNotMatch(tpl, /^\s*[A-Z] = \{\{/m, tpl);
    assert.ok(!r.gate1.failures.some(f => f.rule === 'double-match' || f.rule === 'catch-all'), why);
    assert.deepEqual([...fieldsOf(r.samples[0].output, 'ap-east-2')].length, 1, tpl);
}));

// ------------------------------------------- #530 dropped-match

const OSPF_DETAIL = [
    "Neighbor 192.0.2.5, interface address 198.51.100.28",
    "    In the area 0 via interface GigabitEthernet1/0/0",
    "    Neighbor priority is 1, State is FULL, 6 state changes",
    "    DR is 198.51.100.28 BDR is 198.51.100.30",
    "    Options is 0x42",
    "    LLS Options is 0x1 (LR), last OOB-Resync 00:03:08 ago",
    "    Dead timer due in 00:00:36",
    "    Neighbor is up for 00:09:46",
    "   Index 1/1, retransmission queue length 0, number of retransmission 1",
    "    First 0x0(0)/0x0(0) Next 0x0(0)/0x0(0)",
    "    Last retransmission scan length is 1, maximum is 1",
    "    Last retransmission scan time is 0 msec, maximum is 0 msec",
    "",
    "Neighbor 203.0.113.2, interface address 203.0.113.2",
    "    In the area 0 via interface FastEthernet0/0",
    "    Neighbor priority is 1, State is FULL, 6 state changes",
    "    DR is 203.0.113.1 BDR is 203.0.113.2",
    "    Options is 0x52",
    "    Dead timer due in 00:00:39",
    "    Neighbor is up for 00:03:15",
    "    Index 1/1, retransmission queue length 0, number of retransmission 1",
    "    First 0x0(0)/0x0(0) Next 0x0(0)/0x0(0)",
    "    Last retransmission scan length is 1, maximum is 1",
    "    Last retransmission scan time is 0 msec, maximum is 0 msec",
].join("\n") + "\n";
const EXOS_PORTS = [
    "Port:\t1",
    "\tDescription String: \"AggregateLink\"",
    "\tVirtual-router:\tVR-Default",
    "\tType:\t\tNONE",
    "\tRandom Early drop:\tUnsupported",
    "\tAdmin state:\tDisabled with  10G full-duplex",
    "\tLink State:\tReady (local fault)",
    "\tLink Ups:       0        Last: Mon Apr 12 12:30:24 2021",
    "\tLink Downs:     1        Last: Thu Jun 23 12:41:45 2022",
    "",
    "\tVLAN cfg:",
    "\t\t Name: Default, Internal Tag = 1, MAC-limit = No-limit, Virtual router:   VR-Default",
    "\t\t Name: VLAN2222, 802.1Q Tag = 2222, MAC-limit = No-limit, Virtual router:   VR-Default",
    "\t\t       Port-specific VLAN ID: 2222",
    "\t\t Name: VLAN1801, 802.1Q Tag = 1801, MAC-limit = No-limit, Virtual router:   VR-Default",
    "\t\t       Port-specific VLAN ID: 1801",
    "Port:\t2",
    "\tVirtual-router:\tVR-Default",
    "\tType:\t\tNONE",
    "\tRandom Early drop:\tUnsupported",
    "\tAdmin state:\tDisabled with  10G full-duplex",
    "\tLink State:\tReady (local fault)",
    "\tLink Ups:       1        Last: Mon Jun 13 19:21:19 2022",
    "\tLink Downs:     2        Last: Thu Jun 23 12:41:37 2022",
    "",
    "\tVLAN cfg:",
    "\t\t Name: Default, Internal Tag = 1, MAC-limit = No-limit, Virtual router:   VR-Default",
    "\t\t Name: VLAN2222, 802.1Q Tag = 2222, MAC-limit = No-limit, Virtual router:   VR-Default",
    "\t\t       Port-specific VLAN ID: 2222",
    "\t\t Name: VLAN1802, 802.1Q Tag = 1802, MAC-limit = No-limit, Virtual router:   VR-Default",
    "\t\t       Port-specific VLAN ID: 1802",
].join("\n") + "\n";


test('ospf neighbor detail: a line one space out of its block keeps both "Last …" values (#530)', withEngine(async (t, bridge) => {
    const { tpl, r, rules, why } = await run(bridge, OSPF_DETAIL);
    assert.ok(!rules.has('dropped-match'), why);
    assert.doesNotMatch(tpl, /Last \{\{ \w+ \| ORPHRASE/, tpl);
    // Both neighbors' "scan time is 0 msec" and "scan length is 1" are read.
    const out = JSON.stringify(r.samples[0].output);
    const recs = r.samples[0].output.flatMap(x => Object.values(x)).flat().filter(x => x && typeof x === 'object' && 'neighbor' in x);
    assert.equal(recs.length, 2, out);
    recs.forEach(rec => {
        // Two sentences, two values each: four fields, not one phrase.
        const keys = Object.keys(rec).filter(k => /scan_length|scan_time|maximum/.test(k));
        assert.equal(keys.length, 4, `${JSON.stringify(rec)}\n${tpl}`);
    });
}));

test('exos ports: a child group is never named like a variable of its parent (#530)', withEngine(async (t, bridge) => {
    const { tpl, r, rules, why } = await run(bridge, EXOS_PORTS);
    assert.ok(!rules.has('dropped-match'), why);
    const walk = g => g.children.forEach(c => {
        assert.ok(!c.name || !g.vars.has(c.name), `group ${c.name} is also a variable of its parent\n${tpl}`);
        walk(c);
    });
    walk(groupTree(tpl));
    const out = r.samples[0].output;
    ['VLAN2222', 'VLAN1801', 'VLAN1802'].forEach(v => assert.ok(fieldsOf(out, v).size > 0 || JSON.stringify(out).includes(v), `${v}\n${tpl}`));
}));

// ------------------------------------------------- #530 guards

test('a table column the same in every row is still a field, not literal text (#530)', withEngine(async (t, bridge) => {
    // dell_force10 show ip interface brief, cut down: Status is "up" in
    // every row, but it is a value.
    const text = `Interface                     IP-Address      OK  Method Status                Protocol
TenGigabitEthernet 0/1        unassigned      NO  None   up                    down
TenGigabitEthernet 0/2        unassigned      NO  None   up                    down
TenGigabitEthernet 0/3        unassigned      YES None   up                    up
`;
    const { tpl, r, why } = await run(bridge, text);
    assert.ok(r.gate1.passed, why);
    assert.deepEqual(untypedLines(tpl), [], tpl);
    assert.deepEqual([...fieldsOf(r.samples[0].output, 'up')].sort(), ['protocol', 'status'], tpl);
}));

test('lines led by one word that differ per section stay one list, not one line per wording (#530)', () => {
    // hp_comware display route-policy, cut down: "if-match" lines are a
    // list whose items differ between sections.
    const text = `Route-policy: ACTIVE_OUT
  Permit : 10
         if-match ip address prefix-list pl_customer_only

Route-policy: TEST_POLICY
  Permit : 10
         if-match cost 10
         if-match ip address prefix-list pl_customer_only
`;
    const tpl = gc.heuristicTemplate([text]);
    assert.doesNotMatch(tpl, /if-match cost \{\{/, tpl);
});

test('lines of one length that differ in a value are not split into a line per value (#530)', () => {
    // cisco_asa show failover, cut down: one line per interface in each
    // unit's block; the interface name is a value.
    const text = `This host: Primary - Active
                  fwname Interface inside (192.0.2.1): Normal (Monitored)
                  slot 1: IPS5516 hw/sw rev (N/A/7.1(4)E4) status (Up/Up)
                  fwname Interface outside (198.51.100.1): Normal (Not-Monitored)
Other host: Secondary - Standby Ready
                  fwname Interface inside (192.0.2.2): Normal (Monitored)
                  slot 1: IPS5516 hw/sw rev (N/A/7.1(4)E4) status (Up/Up)
                  fwname Interface outside (198.51.100.2): Normal (Not-Monitored)
`;
    const tpl = gc.heuristicTemplate([text]);
    assert.doesNotMatch(tpl, /Interface inside/, tpl);
    assert.doesNotMatch(tpl, /Interface outside/, tpl);
});

// ------------------------------------------- #530 round 1 (review)

// aruba_os show ip interface brief: Admin and Protocol read "up" in every
// row of the sample the template is built from; the check text has down
// rows.
const WLC_3 = [
    "Interface Name................................... my-interface",
    "MAC Address...................................... 00:00:5e:00:53:90",
    "IP Address....................................... 198.51.100.8",
    "IP Netmask....................................... 255.255.254.0",
    "IP Gateway....................................... 198.51.100.1",
    "External NAT IP State............................ Disabled",
    "External NAT IP Address.......................... 0.0.0.0",
    "Link Local IPv6 Address.......................... 2001:db8::5e:5343/64",
    "STATE ........................................... NONE",
    "IPv6 Address..................................... ::/128",
    "STATE ........................................... NONE",
    "IPv6 Gateway..................................... ::",
    "IPv6 Gateway Mac Address......................... 00:00:00:00:00:00",
    "STATE ........................................... NONE",
    "VLAN............................................. 300",
    "Quarantine-vlan.................................. 0",
    "NAS-Identifier................................... none",
    "Active Physical Port............................. LAG (13)",
    "Primary Physical Port............................ LAG (13)",
    "Backup Physical Port............................. Unconfigured",
    "DHCP Proxy Mode.................................. Global",
    "Primary DHCP Server.............................. Unconfigured",
    "Secondary DHCP Server............................ Unconfigured",
    "DHCP Option 82................................... Disabled",
    "DHCP Option 82 bridge mode insertion............. Disabled",
    "DHCP Option 6 Opendns Override................... Disabled",
    "IPv4 ACL......................................... Unconfigured",
    "URL ACL.......................................... Unconfigured",
    "mDNS Profile Name................................ Unconfigured",
    "AP Manager....................................... No",
    "Guest Interface.................................. No",
    "3G VLAN.......................................... Disabled",
    "L2 Multicast..................................... Enabled",
].join("\n") + "\n";
const WLC_4 = [
    "Interface Name................................... management",
    "MAC Address...................................... 00:00:5e:00:53:2b",
    "IP Address....................................... 192.0.2.194",
    "IP Netmask....................................... 255.255.255.240",
    "IP Gateway....................................... 192.0.2.193",
    "External NAT IP State............................ Disabled",
    "External NAT IP Address.......................... 0.0.0.0",
    "Link Local IPv6 Address.......................... 2001:db8::5e:5343/64",
    "STATE ........................................... REACHABLE",
    "Primary IPv6 Address............................. ::/128",
    "STATE ........................................... NONE",
    "Primary IPv6 Gateway............................. ::",
    "Primary IPv6 Gateway Mac Address................. 00:00:00:00:00:00",
    "STATE ........................................... INCOMPLETE",
    "VLAN............................................. 65        ",
    "Quarantine-vlan.................................. 0",
    "Active Physical Port............................. LAG (8)",
    "Primary Physical Port............................ LAG (8)",
    "Backup Physical Port............................. Unconfigured",
    "DHCP Proxy Mode.................................. Global",
    "Primary DHCP Server.............................. 192.0.2.34",
    "Secondary DHCP Server............................ 192.0.2.34",
    "DHCP Option 82................................... Disabled",
    "DHCP Option 82 bridge",
    "DHCP Option 6 Opendns Override................... Disabled",
    "IPv4 ACL......................................... Unconfigured",
    "URL ACL.......................................... Unconfigured",
    "IPv6 ACL......................................... Unconfigured",
    "mDNS Profile Name................................ Unconfigured",
    "AP Manager....................................... Yes",
    "Guest Interface.................................. No",
    "L2 Multicast..................................... Enabled",
].join("\n") + "\n";
const ARUBA = [
    "Interface                   IP Address / IP Netmask        Admin   Protocol",
    "vlan 93                    203.0.113.4 / 255.255.255.192   up      up  ",
    "vlan 1                      unassigned / unassigned        up      up  ",
    "vlan 69                    203.0.113.9 / 255.255.255.192   up      up  ",
    "vlan 999                 203.0.113.196 / 255.255.255.240   up      up  ",
    "loopback                    unassigned / unassigned        up      up  ",
].join("\n") + "\n";
const ARUBA_DOWN = [
    "Interface                   IP Address / IP Netmask        Admin   Protocol",
    "vlan 93                    203.0.113.4 / 255.255.255.192   up      up  ",
    "vlan 1                      unassigned / unassigned        up      up  ",
    "vlan 70                    192.0.2.9 / 255.255.255.192     up      down",
    "vlan 71                    192.0.2.10 / 255.255.255.192    down    down",
    "vlan 69                    203.0.113.9 / 255.255.255.192   up      up  ",
    "vlan 999                 203.0.113.196 / 255.255.255.240   up      up  ",
    "loopback                    unassigned / unassigned        up      up  ",
].join("\n") + "\n";
const NVFIS = [
    "bridge-settings wan-br",
    " ip-info interface    wan-br",
    " ip-info ipv4_address 192.0.2.10",
    " ip-info netmask      255.255.255.0",
    " ip-info mtu          9216",
    " stats rx_packets 31866",
    " stats rx_bytes 1465956",
    " vlan tag untagged",
    " dhcp disabled",
    " dhcp-ipv6 disabled",
    " slaac-ipv6 disabled",
    " dpdk-enabled false",
    "bridge-settings lan-br",
    " ip-info interface lan-br",
    " ip-info ipv4_address 198.51.100.44",
    " ip-info netmask 255.255.255.240",
    " ip-info mtu          1500",
    " stats rx_packets 1866",
    " stats rx_bytes 65956",
    " vlan tag untagged",
    " dhcp disabled",
    " dhcp-ipv6 disabled",
    " slaac-ipv6 disabled",
    " dpdk-enabled false",
].join("\n") + "\n";
const PING = [
    "  SEQ HOST                                     SIZE TTL TIME  STATUS",
    "    0 192.0.2.88                                              timeout",
    "    1 192.0.2.88                                              timeout",
    "    2 192.0.2.88                                              timeout",
    "    3 192.0.2.88                                              timeout",
    "    sent=4 received=0 packet-loss=100%",
].join("\n") + "\n";

/** dataLiterals is every literal word on tpl's data lines (outside the void group). */
function dataLiterals(tpl) {
    const out = [];
    let inVoid = false;
    tpl.split('\n').forEach(l => {
        if (/^<group void/.test(l)) return void (inVoid = true);
        if (/^\s*<\/?group/.test(l)) return void (inVoid = false);
        if (inVoid || !/\{\{/.test(l)) return;
        out.push(...unxml(l.replace(/\{\{[^}]*\}\}/g, ' ')).split(/\s+/).filter(Boolean));
    });
    return out;
}

test('a table column the same in every row stays a field: a down row is still read (#530)', withEngine(async (t, bridge) => {
    const tpl = gc.heuristicTemplate([{ name: 'build', text: ARUBA }]);
    assert.ok(!dataLiterals(tpl).includes('up'), tpl);
    const { r, why } = await run(bridge, [{ name: 'check', text: ARUBA_DOWN }], tpl);
    assert.ok(r.gate1.passed, why);
    const recs = JSON.stringify(r.samples[0].output);
    // Every row is read, the down ones too, with both states.
    ['vlan 70', 'vlan 71', '192.0.2.10', 'loopback'].forEach(v => assert.ok(recs.includes(`"${v}"`), `${v}\n${tpl}\n${recs}`));
    assert.ok(fieldsOf(r.samples[0].output, 'down').size >= 2, `${tpl}\n${recs}`);
}));

test('a state the same in every line is never literal text: "disabled", "timeout" (#530)', () => {
    // cisco_nvfis show bridge-settings and mikrotik_routeros ping, cut
    // down: every "dhcp" line reads "disabled" and every reply "timeout"
    // here, but another device reads "enabled" or a time.
    const STATES = /^(?:up|down|disabled|enabled|timeout|true|false|DISABLED)$/;
    [NVFIS, PING].forEach(text => {
        const tpl = gc.heuristicTemplate([text]);
        assert.deepEqual(dataLiterals(tpl).filter(w => STATES.test(w)), [], tpl);
    });
});

test('an exclude() never drops a line that only its own line reads (#530)', withEngine(async (t, bridge) => {
    // cisco_wlc_ssh show interface detailed, two samples: the "URL ACL"
    // line was typed from its value "Unconfigured", then excluded it.
    // (Since #518 a dot-leader line is a label/value line: the value is
    // read into url_acl.)
    const { tpl, r } = await run(bridge, [WLC_3, WLC_4]);
    r.samples.forEach(s => {
        const out = JSON.stringify(s.output);
        assert.match(out, /"URL ACL\.+"|"url_acl":"Unconfigured"/, `${s.sample}\n${tpl}\n${out}`);
    });
}));

test('a child group renamed off a parent variable takes a plain name, not a double suffix (#530)', () => {
    // cisco_wlc_ssh show 802.11a cleanair config, cut down: the section
    // "    Interference Device Types:" is a child of a group that captures
    // interference_2.
    const text = [
        "Clean Air Solution............................... Disabled",
        "Air Quality Settings:",
        "    Air Quality Reporting........................ Enabled",
        "    Air Quality Reporting Period (min)........... 15",
        "    Air Quality Alarms........................... Enabled",
        "      Air Quality Alarm Threshold................ 35",
        "      Unclassified Interference.................. Disabled",
        "      Unclassified Severity Threshold............ 20",
        "Interference Device Settings:",
        "    Interference Device Reporting................ Enabled",
        "    Interference Device Types:",
        "        TDD Transmitter.......................... Enabled",
        "        Jammer................................... Enabled",
        "        Continuous Transmitter................... Enabled",
        "        DECT-like Phone.......................... Enabled",
        "        Video Camera............................. Enabled",
        "        WiFi Inverted............................ Enabled",
        "        WiFi Invalid Channel..................... Enabled",
        "        SuperAG.................................. Enabled",
        "        Canopy................................... Enabled",
        "        WiMax Mobile............................. Enabled",
        "        WiMax Fixed.............................. Enabled",
        "    Interference Device Alarms................... Enabled",
        "    Interference Device Types Triggering Alarms:",
        "        TDD Transmitter.......................... Disabled",
        "        Jammer................................... Enabled",
        "        Continuous Transmitter................... Disabled",
        "        DECT-like Phone.......................... Disabled",
        "        Video Camera............................. Disabled",
        "        WiFi Inverted............................ Enabled",
        "        WiFi Invalid Channel..................... Enabled",
        "        SuperAG.................................. Disabled",
        "        Canopy................................... Disabled",
        "        WiMax Mobile............................. Disabled",
        "        WiMax Fixed.............................. Disabled",
    ].join("\n") + "\n";
    const tpl = gc.heuristicTemplate([text]);
    assert.doesNotMatch(tpl, /<group name="\w+_\d+_\d+\*?">/, tpl);
});

test('a weak shape beside two or more untyped captures does not type a line: it is typed from its values (#530)', () => {
    // ciena_saos chassis show temperature: "| Current | Low | High |" was
    // {{ col1 }} {{ temperature | re("\\S*[A-Za-z]\\S*") }} {{ col3 }} ….
    const text = [
        "+- TEMPERATURE THRESHOLD -+",
        "| Low        | High       |",
        "+------------+------------+",
        "| -40 C      | 65  C      |",
        "+------------+------------+",
        "",
        "+--- TEMPERATURE STATUS --+",
        "| Current | Low   | High  |",
        "+---------+-------+-------+",
        "| 19  C   | 17  C | 20  C |",
        "+---------+-------+-------+",
    ].join("\n") + "\n";
    const tpl = gc.heuristicTemplate([text]);
    assert.deepEqual(weakLines(tpl), [], tpl);
});

test('a line two or more spaces left of its block still opens a section (#530)', () => {
    // huawei_vrp display vlan, cut down: "             TG:…" sits three
    // spaces left of the "                XGE…" lines around it, and the
    // lines after it are its own.
    const text = [
        "",
        "VID  Type    Ports",
        "--------------------------------------------------------------------------------",
        "1    common  UT:XGE0/0/1(D)     XGE0/0/2(D)     XGE0/0/3(D)     XGE0/0/4(D)",
        "                XGE0/0/5(D)     XGE0/0/6(D)",
        "             TG:40GE0/0/1(D)    40GE0/0/2(D)    40GE0/0/3(D)    40GE0/0/4(D)",
        "                40GE0/0/5(D)    40GE0/0/6(D)",
        "10   common  UT:XGE0/0/7(D)     XGE0/0/8(D)     XGE0/0/9(D)     XGE0/0/10(D)",
        "                XGE0/0/11(D)    XGE0/0/12(D)",
        "20   common  TG:40GE0/0/1(D)    40GE0/0/2(D)    40GE0/0/3(D)    40GE0/0/4(D)",
        "                40GE0/0/5(D)    40GE0/0/6(D)",
        "30   common  UT:XGE0/0/13(D)    XGE0/0/14(D)   XGE0/0/15(D)    XGE0/0/16(D)",
        "                XGE0/0/17(D)    XGE0/0/18(D)",
        "             TG:40GE0/0/1(D)    40GE0/0/2(D)    40GE0/0/3(D)    40GE0/0/4(D)",
        "                40GE0/0/5(D)    40GE0/0/6(D)",
    ].join("\n") + "\n";
    const tpl = gc.heuristicTemplate([text]);
    const lines = tpl.split('\n');
    const tg = lines.findIndex(l => /^ {13}\{\{/.test(l));
    assert.ok(tg > 0, tpl);
    assert.match(lines[tg - 1], /^<group /, tpl);
});
