package test

import (
	"testing"

	"github.com/roc-ops/gottp"
)

// #732 review F4: a bound group's own dynamic map is counted as the output
// holds it, entries an unbound group added there included, in a flat
// parse (a group without children) and a tree parse alike.
func TestYANGOwnDynMapCountUnboundAdds(t *testing.T) {
	for _, tc := range []struct{ name, tmpl string }{
		{"flat", `<group name="ifs.intf.{{ name }}" yang="t-counts:ifs/intf">
interface {{ name }}
</group>
<group name="ifs.intf.{{ name }}">
port {{ name }}
</group>`},
		{"tree", `<group name="ifs.intf.{{ name }}" yang="t-counts:ifs/intf">
interface {{ name }}
<group name="_">
 dev {{ dev }}
</group>
</group>
<group name="ifs.intf.{{ name }}">
port {{ name }}
</group>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vr := parseCounts(t, tc.tmpl, gottp.Inputs{"in": "interface a\n dev x\ninterface b\nport c\nport d\n"}, "ifs.intf.{{ name }}")
			wantErrors(t, vr, "intf: Field 'intf' has 4 entries, more than max-elements 3")
			vr = parseCounts(t, tc.tmpl, gottp.Inputs{"in": "interface a\n dev x\nport c\n"}, "ifs.intf.{{ name }}")
			wantErrors(t, vr)
		})
	}
}
