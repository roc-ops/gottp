/**
 * Built-in TTP Template Examples
 */

const TTP_EXAMPLES = {
    cisco_interfaces: {
        name: 'Cisco Interface Configuration',
        description: 'Parse Cisco interface configurations with IP addresses and descriptions; a void group ignores the "!" separator lines',
        data: `interface Loopback0
 ip address 192.0.2.1/32
 description Router-id-loopback
!
interface Vlan778
 ip address 198.51.100.129/28
 description CPE_Access_Vlan
!
interface GigabitEthernet0/0/0
 ip address 198.51.100.1/24
 description Uplink to Core
!
interface GigabitEthernet0/0/1
 ip address 203.0.113.1/24
 description Access Port
!`,
        template: `<group name="interfaces">
interface {{ interface }}
 ip address {{ ip | IP }}/{{ mask | to_int }}
 description {{ description | ORPHRASE }}
</group>

<group void="">
!{{ _start_ }}
</group>`
    },

    routing_table: {
        name: 'Routing Table',
        description: 'Parse a routing table: the gateway of last resort, the subnetted summaries and every route _start_ begins a new route on either kind of route line, and a void group ignores the "Codes" legend',
        data: `Codes: L - local, C - connected, S - static, R - RIP, M - mobile, B - BGP
       D - EIGRP, EX - EIGRP external, O - OSPF, IA - OSPF inter area
       N1 - OSPF NSSA external type 1, N2 - OSPF NSSA external type 2
       E1 - OSPF external type 1, E2 - OSPF external type 2
       i - IS-IS, su - IS-IS summary, L1 - IS-IS level-1, L2 - IS-IS level-2
       ia - IS-IS inter area, * - candidate default, U - per-user static route
       o - ODR, P - periodic downloaded static route, H - NHRP, l - LISP
       a - application route
       + - replicated route, % - next hop override

Gateway of last resort is 203.0.113.1 to network 0.0.0.0

S*    0.0.0.0/0 [1/0] via 203.0.113.1
      192.0.2.0/24 is variably subnetted, 2 subnets, 2 masks
C        192.0.2.0/26 is directly connected, GigabitEthernet0/0
L        192.0.2.1/32 is directly connected, GigabitEthernet0/0
      198.51.100.0/24 is variably subnetted, 2 subnets, 2 masks
C        198.51.100.0/25 is directly connected, Vlan100
L        198.51.100.1/32 is directly connected, Vlan100
      203.0.113.0/24 is variably subnetted, 2 subnets, 2 masks
C        203.0.113.0/30 is directly connected, GigabitEthernet0/1
L        203.0.113.2/32 is directly connected, GigabitEthernet0/1`,
        template: `<group void="">
Codes: L - local, C - connected, S - static, R - RIP, M - mobile, B - BGP {{ _start_ }}
       D - EIGRP, EX - EIGRP external, O - OSPF, IA - OSPF inter area {{ _start_ }}
       N1 - OSPF NSSA external type 1, N2 - OSPF NSSA external type 2 {{ _start_ }}
       E1 - OSPF external type 1, E2 - OSPF external type 2 {{ _start_ }}
       i - IS-IS, su - IS-IS summary, L1 - IS-IS level-1, L2 - IS-IS level-2 {{ _start_ }}
       ia - IS-IS inter area, * - candidate default, U - per-user static route {{ _start_ }}
       o - ODR, P - periodic downloaded static route, H - NHRP, l - LISP {{ _start_ }}
       a - application route {{ _start_ }}
       + - replicated route, % - next hop override {{ _start_ }}
</group>

<group name="gateway_of_last_resort">
Gateway of last resort is {{ next_hop }} to network {{ network }}
</group>

<group name="subnetted">
      {{ network }} is variably subnetted, {{ subnets | to_int }} subnets, {{ masks | to_int }} masks
</group>

<group name="routes">
{{ code | _start_ }} {{ network }} [{{ distance | to_int }}/{{ metric | to_int }}] via {{ next_hop }}
{{ code | _start_ }} {{ network }} is directly connected, {{ interface }}
</group>`
    },

    system_logs: {
        name: 'System Log Parsing',
        description: 'Parse system log entries with timestamps and severity levels; ORPHRASE captures the rest of the line as the message',
        data: `2024-01-15 10:23:45 INFO System startup completed
2024-01-15 10:24:12 WARNING High CPU usage detected: 85%
2024-01-15 10:25:30 ERROR Database connection failed
2024-01-15 10:26:45 INFO Backup completed successfully
2024-01-15 10:27:20 ERROR Disk space low: 5% remaining
2024-01-15 10:28:10 INFO User login: admin@example.com`,
        template: `<group name="log_entries">
{{ date }} {{ time }} {{ level }} {{ message | ORPHRASE }}
</group>`
    },

    network_inventory: {
        name: 'Network Device Inventory',
        description: 'Extract device information from show commands, with counts and sizes as numbers',
        data: `Hostname: router-01.example.com
Model: Cisco IOS XE Software, Version 16.09.04
Serial Number: FTX12345678
Uptime: 45 days, 12 hours, 30 minutes
Memory: 2048 MB total, 512 MB used
CPU: 2 cores, 15% utilization
Interfaces: 24 GigabitEthernet, 4 TenGigabitEthernet`,
        template: `<group name="device_info">
Hostname: {{ hostname }}
Model: {{ model | ORPHRASE }}, Version {{ version }}
Serial Number: {{ serial_number }}
Uptime: {{ uptime | ORPHRASE }}
Memory: {{ memory_total_mb | to_int }} MB total, {{ memory_used_mb | to_int }} MB used
CPU: {{ cpu_cores | to_int }} cores, {{ cpu_utilization | to_int }}% utilization
Interfaces: {{ gigabit_ethernet | to_int }} GigabitEthernet, {{ ten_gigabit_ethernet | to_int }} TenGigabitEthernet
</group>`
    },

    bgp_neighbors: {
        name: 'BGP Neighbors',
        description: 'Parse BGP neighbor details, capabilities, queues and message statistics; a child group with a dynamic path keys each statistic by its name, and a void group ignores the section headings',
        data: `BGP neighbor is 192.0.2.2, remote AS 64501, external link
  BGP version 4, remote router ID 192.0.2.2
  BGP state = Established, up for 2d 5h
  Last read 00:00:05, last write 00:00:03, hold time is 180, keepalive interval is 60 seconds
  Neighbor capabilities:
    Route refresh: advertised and received(new)
    Address family IPv4 Unicast: advertised and received
  Message statistics:
    InQ depth is 0
    OutQ depth is 0
                         Sent       Rcvd
    Opens:                  1          1
    Notifications:          0          0
    Updates:               15         12
    Keepalives:          3456       3458
    Route Refresh:          0          0
    Total:               3472       3471`,
        template: `<group name="bgp_neighbors">
BGP neighbor is {{ neighbor_ip }}, remote AS {{ remote_as | to_int }}, {{ link_type }} link
  BGP version {{ bgp_version | to_int }}, remote router ID {{ router_id }}
  BGP state = {{ state }}, up for {{ uptime | ORPHRASE }}
  Last read {{ last_read }}, last write {{ last_write }}, hold time is {{ hold_time | to_int }}, keepalive interval is {{ keepalive_interval | to_int }} seconds
    Route refresh: {{ route_refresh | ORPHRASE }}
    Address family {{ address_family | ORPHRASE }}: {{ address_family_state | ORPHRASE }}
    InQ depth is {{ inq_depth | to_int }}
    OutQ depth is {{ outq_depth | to_int }}
  <group name="message_statistics.{{ message }}">
    {{ message | ORPHRASE }}: {{ sent | DIGIT | to_int }} {{ received | DIGIT | to_int }}
  </group>
</group>

<group void="">
  Neighbor capabilities: {{ _start_ }}
  Message statistics: {{ _start_ }}
                         Sent       Rcvd {{ _start_ }}
</group>`
    },

    simple_key_value: {
        name: 'Simple Key-Value Pairs',
        description: 'Parse simple key-value configuration pairs',
        data: `name: router-01
location: datacenter-1
role: core
vendor: cisco
model: ASR9000
version: 7.3.2`,
        template: `<group name="config">
{{ key }}: {{ value | ORPHRASE }}
</group>`
    },

    cable_modem: {
        name: 'Cable Modem Status',
        description: 'Parse a cable modem status table (variable whitespace between columns; the * in the group path makes it a list); a void group ignores the column headers',
        data: `MAC Address    IP Address      US             DS           MAC         Prim RxPwr  Timing Num  BPI RPHY MAC

                               Intf           Intf         Status      Sid  (dBmv) Offset CPEs Enb Node Dom

0000.5e00.5301 0.0.0.0         7:0/1.2/0      7:0/0/30     offline     0    0.0    0      0    no  7    7

0000.5e00.5302 198.51.100.20   31:0/0.0/0*    31:0/0/24*   online      6277 19.7   1656   1    no  31   31

0000.5e00.5303 198.51.100.232  60:0/1.3/0*    60:0/0/21*   online      5224 20.0   1678   1    no  60   60`,
        template: `<group name="show.cable.modem*">
{{ mac_address }} {{ ip_address }} {{ us_intf }} {{ ds_intf }} {{ status }} {{ prim_sid | to_int }} {{ rx_power_dbmv | to_float }} {{ timing_offset | to_int }} {{ num_cpes | to_int }} {{ bpi_enabled }} {{ rphy_node | to_int }} {{ mac_domain | to_int }}
</group>

<group void="">
MAC Address    IP Address      US             DS           MAC         Prim RxPwr  Timing Num  BPI RPHY MAC {{ _start_ }}
                               Intf           Intf         Status      Sid  (dBmv) Offset CPEs Enb Node Dom {{ _start_ }}
</group>`
    },

    // Several named inputs (one tab each): a group's input="…" says which
    // input it parses. inputs replaces data's single Default_Input.
    multi_input: {
        name: 'Multiple inputs',
        description: 'Route groups to named inputs with input=',
        data: `hostname edge-1.example.net
`,
        inputs: {
            system: `hostname edge-1.example.net
`,
            arp: `Internet  198.51.100.7  0  0050.56a3.0001  ARPA  Gi0/1
Internet  198.51.100.8  4  0050.56a3.0002  ARPA  Gi0/2
`
        },
        template: `<group name="device" input="system">
hostname {{ hostname }}
</group>
<group name="arp*" input="arp">
Internet  {{ ip }}  {{ age }}  {{ mac }}  ARPA  {{ interface }}
</group>`
    }
};

/**
 * Get all example names
 */
function getExampleNames() {
    return Object.keys(TTP_EXAMPLES);
}

/**
 * Get example by name
 */
function getExample(name) {
    return TTP_EXAMPLES[name] || null;
}

/**
 * Get all examples
 */
function getAllExamples() {
    return TTP_EXAMPLES;
}

