package test

import (
	"strings"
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

// #732 re-review A: with per_input results (the default), each input's
// results are their own output. A group binding the same list that saved
// only in another input's results saves nothing elsewhere in this one:
// too few is an error there, not a warning naming it.
func TestYANGOwnDynMapCountPerInput(t *testing.T) {
	tmpl := `<group name="ifs.intf.{{ name }}" yang="t-counts:ifs/intf">
interface {{ name }}
</group>
<group name="ifs.intf.{{ name }}" yang="t-counts:ifs/intf">
more {{ name }}
</group>`
	for _, tc := range []struct {
		name   string
		inputs gottp.Inputs
	}{
		{"one each", gottp.Inputs{"a": "interface x\n", "b": "more y\n"}},
		{"two in b", gottp.Inputs{"a": "interface x\n", "b": "more y\nmore z\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vr := parseCounts(t, tmpl, tc.inputs, "ifs.intf.{{ name }}")
			for _, w := range warningLines(vr) {
				if strings.Contains(w, "elements") {
					t.Errorf("want no count warning, got %q", w)
				}
			}
			found := false
			for _, e := range errorLines(vr) {
				// Two inputs: the count names its input (#750 round 2).
				if strings.HasPrefix(e, "intf: Field 'intf' has 1 entry, fewer than min-elements 2 in the output of input '") {
					found = true
				}
			}
			if !found {
				t.Errorf("want the too-few error, got errors %q", errorLines(vr))
			}
		})
	}
}

// dportModule has a list dev with a list dport (min-elements 2,
// max-elements 3) in each entry.
const dportModule = `module t-dport {
  namespace "urn:t:dport";
  prefix d;
  list dev {
    key name;
    leaf name { type string; }
    list dport {
      key id;
      min-elements 2;
      max-elements 3;
      leaf id { type uint8; }
    }
  }
}`

// #732 re-review C: a count has no line, so its results key names the
// record the map is in: a bound child's map in the second parent record
// is reported under the child's key for that record ("[1]").
func TestYANGOwnDynMapCountKey(t *testing.T) {
	ct, err := gottp.CompileTemplate(`<group name="dev.{{ name }}" yang="t-dport:dev">
dev {{ name }}
<group name="dport.{{ id }}" yang="t-dport:dev/dport">
 port {{ id | to_int }}
</group>
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(gottp.Inputs{"in": "dev a\n port 1\n port 2\n port 3\n port 4\ndev b\n port 5\n"}, nil, &gottp.ParseOptions{
		YANGModules: &gottp.YANGModules{Modules: map[string]string{"t-dport": dportModule}}})
	if err != nil {
		t.Fatal(err)
	}
	has := func(key, msg string) bool {
		vr := res.ValidationResults[key]
		if vr == nil {
			return false
		}
		for _, e := range errorLines(vr) {
			if strings.Contains(e, msg) {
				return true
			}
		}
		return false
	}
	if !has("dport.{{ id }}[0]", "4 entries, more than max-elements 3") || has("dport.{{ id }}[0]", "min-elements") {
		t.Errorf("[0]: want the max error alone, got %q", errorLines(res.ValidationResults["dport.{{ id }}[0]"]))
	}
	if r := res.ValidationResults["dport.{{ id }}[1]"]; r == nil || !has("dport.{{ id }}[1]", "1 entry, fewer than min-elements 2") {
		var got []string
		if r != nil {
			got = errorLines(r)
		}
		t.Errorf("[1]: want the min error, got %q", got)
	}
}
