package guard_test

import (
	"testing"

	"github.com/roc-ops/gottp/guard"
)

// Interface names as devices of several vendors print them are interface
// names (InterfaceShaped); host names shaped like one are not, so the
// exemption never hides a host name (#490).
func TestInterfaceNamesByVendor(t *testing.T) {
	interfaces := map[string][]string{
		"Cisco IOS / IOS XE": {
			"GigabitEthernet0/0/1", "Gi1/0/24", "Gig1/0/24", "FastEthernet0/1", "Fa0/1",
			"TenGigabitEthernet1/1/1", "Te1/1/1", "TwentyFiveGigE1/0/1", "Twe1/0/1",
			"FortyGigabitEthernet1/1/1", "Fo1/1/1", "HundredGigE1/0/49", "Hu1/0/49",
			"AppGigabitEthernet1/0/1", "Port-channel10", "Po10", "Vlan100", "Vl100",
			"Loopback0", "Lo0", "Tunnel100", "Tu100", "Serial0/0/0", "Se0/0/0",
			"Serial0/0/0:0", "GigabitEthernet0/0.100", "BVI1", "Dialer1", "Virtual-Template1",
		},
		"Cisco IOS XR": {
			"GigabitEthernet0/0/0/0", "Gi0/0/0/0", "TenGigE0/0/0/0", "Te0/0/0/0",
			"TwentyFiveGigE0/0/0/24", "FortyGigE0/0/0/0", "HundredGigE0/0/0/0", "Hu0/0/0/0",
			"FourHundredGigE0/0/0/0", "FH0/0/0/0", "Bundle-Ether100", "BE100", "Bundle-Ether100.200",
			"MgmtEth0/RSP0/CPU0/0", "MgmtEth0/RP0/CPU0/0", "Loopback0", "BVI100", "tunnel-ip1",
		},
		"Cisco NX-OS": {
			"Ethernet1/1", "Eth1/1", "Ethernet1/1.100", "Ethernet101/1/1", "mgmt0", "nve1",
			"port-channel10", "Vlan10", "loopback0", "Tunnel1",
		},
		"Juniper Junos": {
			"ge-0/0/0", "ge-0/0/0.0", "xe-0/0/1", "xe-0/0/1:0", "et-0/0/0", "et-1/0/0.100",
			"ae0", "ae0.100", "lo0", "lo0.0", "irb.100", "fxp0", "reth0", "reth0.10", "gr-0/0/0", "lt-0/0/0",
		},
		"Arista EOS": {
			"Ethernet1", "Ethernet49/1", "Et1", "Et49/1", "Port-Channel10", "Po10",
			"Management1", "Ma1", "Loopback0", "Vlan10", "Vxlan1", "Tunnel0",
		},
		"Nokia SR OS / SR Linux": {
			"lag-10", "lag-10:100", "esat-1/1/1", "ethernet-1/1", "ethernet-1/1.0", "mgmt0", "irb0",
		},
	}
	for vendor, names := range interfaces {
		for _, w := range names {
			if !guard.InterfaceShaped(w) {
				t.Errorf("%s: %s isn't interface-shaped", vendor, w)
			}
		}
	}
	for _, w := range []string{
		// Host names that start like an interface type.
		"core-rtr1", "edge-sw2", "edge_sw2", "NYCCORE01", "rtr01", "lab-sw5",
		"mgmt01", "mgmt-01", "mgmt-sw1", "lo01", "lo-1", "vlan-10", "vlan010", "se-1", "ma-1", "ge-1",
		"ge1-lab", "xe1-rtr", "po1-core", "et-1", "ae-1", "eth01", "gi-1", "te-1",
		"ethernet-sw1", "Loopback-rtr1", "tunnel-gw1", "lag-sw1", "esat-1", "fxp-1",
		"bundle-rtr1", "Serial-01", "vxlan-gw2", "irb-core1", "mgmteth1",
		// Words, not interfaces.
		"port-channel", "Ethernet", "Loopback", "lag", "irb",
	} {
		if guard.InterfaceShaped(w) {
			t.Errorf("%s is interface-shaped", w)
		}
	}
}
