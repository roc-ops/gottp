package test

import (
	"testing"

	"github.com/roc-ops/gottp"
)

// #682: ParseWithValidation checks the values under a container like
// those of a list entry. Two matches of the state group under one port
// make state, a container in t-ifs.yang, a list: that is an error, and
// each entry's values are still checked.
func TestYANGContainerHoldingAList(t *testing.T) {
	tpl := `<group name="ports*" yang="t-ifs:ports/port">
port {{ name }}
 <group name="state">
 oper {{ oper }} mtu {{ mtu | to_int }}
 </group>
</group>`
	vrs := parseIfs(t, tpl, gottp.Inputs{"Default_Input": "port P1\n oper up mtu 1500\n oper down mtu 99999\n"}, false)
	wantErrors(t, vrs["ports*"],
		"state: Field 'state' is a container, which holds one instance, but its value is a list of 2 entries in item 0",
		"mtu: Field 'mtu' value is out of range in item 1")

	vrs = parseIfs(t, tpl, gottp.Inputs{"Default_Input": "port P1\n oper up mtu 1500\n"}, false)
	wantErrors(t, vrs["ports*"])
}
