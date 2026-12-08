package test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/yang"
)

// countsModule has a list with min-elements 2 and max-elements 3, and
// another list without limits.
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
  container ports {
    list port {
      key name;
      leaf name { type string; }
    }
  }
}`

// parseCounts parses inputs with tmpl and returns the validation result
// of the group key.
func parseCounts(t *testing.T, tmpl string, inputs gottp.Inputs, key string) *yang.ValidationResult {
	t.Helper()
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{
		YANGModules: &gottp.YANGModules{Modules: map[string]string{"t-counts": countsModule}}})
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
	in := func(names ...string) gottp.Inputs { return gottp.Inputs{"in": ifLines(names...)} }
	for _, tc := range []struct {
		name, tmpl string
		inputs     gottp.Inputs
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
		// Another group whose yang= names the list, saving at the same
		// place: its records are entries too.
		{"other mapped group", g + `
<group name="ifs" yang="t-counts:ifs/intf">
port {{ name }}
</group>`, gottp.Inputs{"in": "interface a\ninterface b\nport c\nport d\n"},
			[]string{": List 'intf' has 4 entries in the results at 'ifs' of input 'in', more than its max-elements 3"}},
		// Both save only at 'ifs', which holds the whole list.
		{"other mapped group, too few", g + `
<group name="ifs" yang="t-counts:ifs/intf">
port {{ name }}
</group>`, gottp.Inputs{"in": "port c\n"},
			[]string{": List 'intf' has 1 entry in the results at 'ifs' of input 'in', fewer than its min-elements 2"}},
		// per_input: each input's results are their own instance.
		{"per_input", g, gottp.Inputs{"in1": ifLines("a", "b"), "in2": ifLines("c", "d")}, nil},
		// per_template: the inputs' records go to one instance.
		{"per_template", `<template results="per_template">` + "\n" + g + "\n</template>",
			gottp.Inputs{"in1": ifLines("a", "b"), "in2": ifLines("c", "d")},
			[]string{": List 'intf' has 4 entries in the results at 'ifs', more than its max-elements 3"}},
		// A dynamic segment before the last: a place can't hold more
		// entries than the list.
		{"per device", `<group name="{{ dev }}.ifs" yang="t-counts:ifs/intf">
interface {{ name }} {{ dev }}
</group>`, gottp.Inputs{"in": "interface a r1\ninterface b r1\ninterface c r2\ninterface d r2\ninterface e r2\ninterface f r2\n"},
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
</group>`, gottp.Inputs{"in": "interface a\ninterface b\ninterface c\ninterface d\nport x\n"}, "ifs")
	// The itemized "x" is no record where the list's entries are: an
	// error since #734 (gate 2 checks every value the bound schema
	// governs, whichever group saved it).
	wantErrors(t, vr, ": 'ifs[4]' in the output of input 'in' is \"x\", not a record, where YANG has an entry of the list 'intf' there, saved by group 'ifs' (unbound)")
	want := ": The group saved 4 records for list 'intf' at 'ifs' of input 'in', more than its max-elements 3; not an error, as its entries there can't be counted: the results there hold values that are not records (an itemized value, or a macro's result that isn't a dict)"
	if got := warningLines(vr); len(got) != 1 || got[0] != want {
		t.Errorf("warnings %q\nwant %q", got, want)
	}

	// A path ending in a dynamic segment gives each record a place of its
	// own: the list instance is the dict around them, whose entries are
	// counted as the list's (#732), named by its key in the output, not the
	// records per place.
	vr = parseCounts(t, `<group name="ifs.{{ name }}" yang="t-counts:ifs/intf">
interface {{ name }}
</group>`, gottp.Inputs{"in": ifLines("a", "b", "c", "d")}, "ifs.{{ name }}")
	wantErrors(t, vr, "ifs: Field 'ifs' has 4 entries, more than max-elements 3")
	if got := warningLines(vr); len(got) != 0 {
		t.Errorf("dynamic last segment: warnings %q", got)
	}
}

// countWarnings returns vr's warnings about entry counts.
func countWarnings(vr *yang.ValidationResult) []string {
	var out []string
	for _, w := range warningLines(vr) {
		if strings.Contains(w, "elements") {
			out = append(out, w)
		}
	}
	return out
}

// #343 review: yang= says each record is an entry of the list, not that
// the results' paths mirror the YANG tree. Where a place may not hold the
// whole list instance, or may hold records that aren't its entries, a
// count beyond the limits is a warning that says why, never an error.
func TestYANGEntryCountsNoFalseErrors(t *testing.T) {
	for _, tc := range []struct {
		name, tmpl, input, key string
		warnings               []string
	}{
		// One list split across places by a dynamic segment: yangson
		// accepts the three entries (TestYANGEntryCountsYangson).
		{"dynamic split", `<group name="{{ dev }}.ifs" yang="t-counts:ifs/intf">
interface {{ name }} {{ dev }}
</group>`, "interface a eth\ninterface b eth\ninterface lo0 lo\n", "{{ dev }}.ifs",
			[]string{": List 'intf' has 1 entry in the results at 'lo.ifs' of input 'in', fewer than its min-elements 2; not an error, as the place may not hold the whole list: group '{{ dev }}.ifs' has a dynamic or null segment in its path, so the list's entries can be split across several places"}},
		// One list split across two static paths.
		{"static split", `<group name="ifs.phys" yang="t-counts:ifs/intf">
interface {{ name }} eth
</group>
<group name="ifs.log" yang="t-counts:ifs/intf">
interface {{ name }} lo
</group>`, "interface a eth\ninterface b eth\ninterface lo0 lo\n", "ifs.log",
			[]string{": List 'intf' has 1 entry in the results at 'ifs.log' of input 'in', fewer than its min-elements 2; not an error, as the place may not hold the whole list: group 'ifs.log' saves entries of this list at 'ifs.log' too"}},
		// A child group whose yang= names the list too.
		{"child group", `<group name="ifs" yang="t-counts:ifs/intf">
interface {{ name }}
</group>
<group name="devs">
device {{ dev }}
 <group name="ifs" yang="t-counts:ifs/intf">
 port {{ name }}
 </group>
</group>`, "interface a\ndevice r1\n port b\n", "ifs",
			[]string{": List 'intf' has 1 entry in the results at 'ifs' of input 'in', fewer than its min-elements 2; not an error, as the place may not hold the whole list: group 'ifs', a child group, saves entries of this list in its parent's records"}},
		// Anonymous groups' records all go to "_anonymous_".
		{"anonymous", `<group yang="t-counts:ifs/intf">
interface {{ name }}
</group>
<group>
port {{ p }}
</group>`, "interface a\ninterface b\nport x\nport y\n", "",
			nil},
		{"anonymous, too many", `<group yang="t-counts:ifs/intf">
interface {{ name }}
</group>`, "interface a\ninterface b\ninterface c\ninterface d\n", "",
			[]string{": The group saved 4 records for list 'intf' at '_anonymous_' of input 'in', more than its max-elements 3; not an error, as its entries there can't be counted: it has no name, so its records are saved under '_anonymous_' with every other anonymous group's"}},
		// A group without yang= saves at the same place: its records
		// may not be entries of the list.
		{"unmapped group, too many", `<group name="ifs" yang="t-counts:ifs/intf">
interface {{ name }}
</group>
<group name="ifs">
port {{ name }}
</group>`, "interface a\ninterface b\nport c\nport d\n", "ifs",
			[]string{": List 'intf' has 4 entries in the results at 'ifs' of input 'in', more than its max-elements 3; not an error, as group 'ifs', whose records may not be entries of this list, saves records there too"}},
		// A group whose yang= names another list.
		{"other list's group", `<group name="ifs" yang="t-counts:ifs/intf">
interface {{ name }}
</group>
<group name="ifs" yang="t-counts:ports/port">
port {{ name }}
</group>`, "interface a\ninterface b\nport c\nport d\n", "ifs",
			[]string{": List 'intf' has 4 entries in the results at 'ifs' of input 'in', more than its max-elements 3; not an error, as group 'ifs', whose records may not be entries of this list, saves records there too"}},
		// A default= record when nothing matched isn't an entry parsed
		// from the input.
		{"default placeholder", `<group name="ifs" yang="t-counts:ifs/intf" default="none">
interface {{ name }}
</group>`, "nothing\n", "ifs",
			[]string{": List 'intf' has 1 entry in the results at 'ifs' of input 'in', fewer than its min-elements 2; not an error, as the records there matched no input: a group's default= record"}},
		{"default placeholder, tree", `<group name="ifs" yang="t-counts:ifs/intf" default="none">
interface {{ name }}
 <group name="d">
 dev {{ dev }}
 </group>
</group>`, "nothing\n", "ifs",
			[]string{": List 'intf' has 1 entry in the results at 'ifs' of input 'in', fewer than its min-elements 2; not an error, as the records there matched no input: a group's default= record"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vr := parseCounts(t, tc.tmpl, gottp.Inputs{"in": tc.input}, tc.key)
			wantErrors(t, vr)
			if got := countWarnings(vr); strings.Join(got, "\n") != strings.Join(tc.warnings, "\n") {
				t.Errorf("warnings:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.warnings, "\n  "))
			}
		})
	}
}

// #343 review: yangson, given every entry the split templates parse as
// one instance of the list, accepts it, so gottp must not report an
// error for them; and it rejects the instances gottp errors on.
func TestYANGEntryCountsYangson(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "t-counts.yang"), []byte(countsModule), 0o644); err != nil {
		t.Fatal(err)
	}
	input := "interface a eth\ninterface b eth\ninterface lo0 lo\n"
	cases := []struct {
		name, tmpl, input string
		wantValid         bool
	}{
		{"dynamic split", `<group name="{{ dev }}.ifs" yang="t-counts:ifs/intf">
interface {{ name }} {{ dev }}
</group>`, input, true},
		{"static split", `<group name="ifs.phys" yang="t-counts:ifs/intf">
interface {{ name }} {{ dev | equal("eth") }}
</group>
<group name="ifs.log" yang="t-counts:ifs/intf">
interface {{ name }} {{ dev | equal("lo") }}
</group>`, input, true},
		{"too few", `<group name="ifs" yang="t-counts:ifs/intf">
interface {{ name }} {{ dev }}
</group>`, "interface a eth\n", false},
		{"too many", `<group name="ifs" yang="t-counts:ifs/intf">
interface {{ name }} {{ dev }}
</group>`, input + "interface c eth\n", false},
	}
	var docs []interface{}
	for _, tc := range cases {
		ct, err := gottp.CompileTemplate(tc.tmpl)
		if err != nil {
			t.Fatal(err)
		}
		res, err := ct.ParseWithValidation(gottp.Inputs{"in": tc.input}, nil, &gottp.ParseOptions{
			YANGModules: &gottp.YANGModules{Modules: map[string]string{"t-counts": countsModule}}})
		if err != nil {
			t.Fatal(err)
		}
		valid := true
		for _, vr := range res.ValidationResults {
			valid = valid && vr.Valid
		}
		if valid != tc.wantValid {
			t.Errorf("%s: gottp Valid=%v, want %v", tc.name, valid, tc.wantValid)
		}
		var entries []interface{}
		collectEntries(res.Data, &entries)
		docs = append(docs, map[string]interface{}{"t-counts:ifs": map[string]interface{}{"intf": entries}})
	}
	in, _ := json.Marshal(docs)
	cmd := exec.Command(py, "-I", filepath.Join("..", "internal", "yang", "testdata", "yangson_oracle.py"), dir, "t-counts")
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("yangson oracle: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i, tc := range cases {
		if valid := lines[i] == "valid"; valid != tc.wantValid {
			t.Errorf("%s: yangson says %s, want valid=%v", tc.name, lines[i], tc.wantValid)
		}
	}
}

// collectEntries appends every record (a dict with a "name") in v to out,
// as an entry of t-counts' list.
func collectEntries(v interface{}, out *[]interface{}) {
	switch x := v.(type) {
	case map[string]interface{}:
		if name, ok := x["name"]; ok {
			e := map[string]interface{}{"name": name}
			if d, ok := x["dev"]; ok {
				e["dev"] = d
			}
			*out = append(*out, e)
			return
		}
		for _, c := range x {
			collectEntries(c, out)
		}
	case []interface{}:
		for _, c := range x {
			collectEntries(c, out)
		}
	}
}
