package gottp

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/yang"
)

// countsModule has a list with min-elements 2 and max-elements 3.
const countsModule = `module t-counts {
  namespace "urn:t:counts";
  prefix c;
  container ifs {
    list intf {
      key name;
      min-elements 2;
      max-elements 3;
      leaf name { type string; }
      leaf dev { type string; }
    }
  }
}`

// parseCounts parses inputs with tmpl and returns the validation result
// of the group key.
func parseCounts(t *testing.T, tmpl string, inputs Inputs, key string) *yang.ValidationResult {
	t.Helper()
	ct, err := CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &ParseOptions{
		YANGModules: &YANGModules{Modules: map[string]string{"t-counts": countsModule}}})
	if err != nil {
		t.Fatal(err)
	}
	vr := res.ValidationResults[key]
	if vr == nil {
		t.Fatalf("no validation result for %q", key)
	}
	return vr
}

func ifLines(names ...string) string {
	var b strings.Builder
	for _, n := range names {
		b.WriteString("interface " + n + "\n")
	}
	return b.String()
}

// #343: the min-elements and max-elements of the list a yang= path names
// are checked against the entries of each list instance in the final
// results: an error where the count is certain.
func TestYANGEntryCountsPerInstance(t *testing.T) {
	const g = `<group name="ifs" yang="t-counts:ifs/intf">
interface {{ name }}
</group>`
	in := func(names ...string) Inputs { return Inputs{"in": ifLines(names...)} }
	for _, tc := range []struct {
		name, tmpl string
		inputs     Inputs
		errs       []string
	}{
		{"within limits", g, in("a", "b", "c"), nil},
		{"too many", g, in("a", "b", "c", "d"),
			[]string{": List 'intf' has 4 entries in the results at 'ifs' of input 'in', more than its max-elements 3"}},
		{"too few", g, in("a"),
			[]string{": List 'intf' has 1 entry in the results at 'ifs' of input 'in', fewer than its min-elements 2"}},
		// A filtered record isn't in the results.
		{"filtered", "<group name=\"ifs\" yang=\"t-counts:ifs/intf\" contains=\"name\">\ninterface {{ name | exclude(\"x\") }}\n</group>",
			in("a", "b", "c", "x1"), nil},
		// "**" merges every record into one dict: one entry.
		{"merged", `<group name="ifs**" yang="t-counts:ifs/intf">
interface {{ name }}
</group>`, in("a", "b", "c", "d"),
			[]string{": List 'intf' has 1 entry in the results at 'ifs' of input 'in', fewer than its min-elements 2"}},
		// Another group's records at the same place are entries too.
		{"other group", g + `
<group name="ifs">
port {{ name }}
</group>`, Inputs{"in": "interface a\ninterface b\nport c\nport d\n"},
			[]string{": List 'intf' has 4 entries in the results at 'ifs' of input 'in', more than its max-elements 3"}},
		// per_input: each input's results are their own instance.
		{"per_input", g, Inputs{"in1": ifLines("a", "b"), "in2": ifLines("c", "d")}, nil},
		// per_template: the inputs' records go to one instance.
		{"per_template", `<template results="per_template">` + "\n" + g + "\n</template>",
			Inputs{"in1": ifLines("a", "b"), "in2": ifLines("c", "d")},
			[]string{": List 'intf' has 4 entries in the results at 'ifs', more than its max-elements 3"}},
		// A dynamic segment before the last: one instance per device.
		{"per device", `<group name="{{ dev }}.ifs" yang="t-counts:ifs/intf">
interface {{ name }} {{ dev }}
</group>`, Inputs{"in": "interface a r1\ninterface b r1\ninterface c r2\ninterface d r2\ninterface e r2\ninterface f r2\n"},
			[]string{": List 'intf' has 4 entries in the results at 'r2.ifs' of input 'in', more than its max-elements 3"}},
		// A group with children is counted too.
		{"tree", `<group name="ifs" yang="t-counts:ifs/intf">
interface {{ name }}
 <group name="d">
 dev {{ dev }}
 </group>
</group>`, in("a", "b", "c", "d"),
			[]string{": List 'intf' has 4 entries in the results at 'ifs' of input 'in', more than its max-elements 3"}},
		// A group with its own output: its results before the output.
		{"group output", `<group name="ifs" yang="t-counts:ifs/intf" output="o">
interface {{ name }}
</group>
<output name="o" format="json"/>`, in("a", "b", "c", "d"),
			[]string{": List 'intf' has 4 entries in the results at 'ifs' of input 'in', more than its max-elements 3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := "ifs"
			if strings.Contains(tc.tmpl, "{{ dev }}.ifs") {
				key = "{{ dev }}.ifs"
			} else if strings.Contains(tc.tmpl, `"ifs**"`) {
				key = "ifs**"
			}
			vr := parseCounts(t, tc.tmpl, tc.inputs, key)
			wantErrors(t, vr, tc.errs...)
			for _, w := range warningLines(vr) {
				if strings.Contains(w, "elements") {
					t.Errorf("count warning %q", w)
				}
			}
		})
	}
}

// #343: where the entries of a list instance can't be counted, the count
// stays a warning that says why, never an error.
func TestYANGEntryCountsUncertain(t *testing.T) {
	// The other group's itemized values share the list with the records.
	vr := parseCounts(t, `<group name="ifs" yang="t-counts:ifs/intf">
interface {{ name }}
</group>
<group name="ifs" itemize="name">
port {{ name }}
</group>`, Inputs{"in": "interface a\ninterface b\ninterface c\ninterface d\nport x\n"}, "ifs")
	wantErrors(t, vr)
	want := ": The group saved 4 records for list 'intf' at 'ifs' of input 'in', more than its max-elements 3; not an error, as its entries there can't be counted: the results there hold values that are not records (an itemized value, or a macro's result that isn't a dict)"
	if got := warningLines(vr); len(got) != 1 || got[0] != want {
		t.Errorf("warnings %q\nwant %q", got, want)
	}

	// A path ending in a dynamic segment gives each record a place of its
	// own: the list instance is the dict around them, not counted.
	vr = parseCounts(t, `<group name="ifs.{{ name }}" yang="t-counts:ifs/intf">
interface {{ name }}
</group>`, Inputs{"in": ifLines("a", "b", "c", "d")}, "ifs.{{ name }}")
	wantErrors(t, vr)
	if got := warningLines(vr); len(got) != 0 {
		t.Errorf("dynamic last segment: warnings %q", got)
	}
}
