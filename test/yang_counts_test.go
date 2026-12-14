package test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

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
	if len(lines) != len(cases) {
		t.Fatalf("yangson gave %d verdicts for %d cases:\n%s", len(lines), len(cases), out)
	}
	for i, tc := range cases {
		if strings.HasPrefix(lines[i], "timeout:") {
			// No verdict, never an agreement (yangson_oracle.py).
			t.Errorf("%s: no yangson verdict: %s", tc.name, lines[i])
			continue
		}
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

// #741: a bound container's list is counted once every group and input
// has saved, per results root: each input's results with per_input (the
// default), the one shared result with per_template.

const lc741Module = `module t-lc {
  namespace "urn:t:lc";
  prefix l;
  container system {
    leaf name { type string; }
    list mport { key id; min-elements 2; max-elements 3; leaf id { type uint8; } }
  }
}`

const lc741Groups = `<group name="system" yang="t-lc:system">
host {{ name }}
</group>
<group name="system.mport.{{ id }}" yang="t-lc:system/mport">
port {{ id | to_int }}
</group>`

// lc741Counts parses inputs with tmpl and returns every error and warning
// about an entry count, as "group: field: message", each at no line.
func lc741Counts(t *testing.T, tmpl string, inputs gottp.Inputs) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{
		EnableSourceMap: true,
		YANGModules:     &gottp.YANGModules{Modules: map[string]string{"t-lc": lc741Module}}})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for key, vr := range res.ValidationResults {
		for _, list := range [][]*yang.ValidationError{vr.Errors, vr.Warnings} {
			for _, e := range list {
				if !strings.Contains(e.Message, "-elements") {
					continue
				}
				if e.Line != 0 {
					t.Errorf("want no line on %q, got line %d", e.Message, e.Line)
				}
				out = append(out, key+": "+e.Field+": "+e.Message)
			}
		}
	}
	return out
}

func TestYANGCountAfterEveryGroupPerInput(t *testing.T) {
	// a holds two entries, valid; b one, too few in its own results.
	got := lc741Counts(t, lc741Groups, gottp.Inputs{"a": "host r1\nport 1\nport 2\n", "b": "host r2\nport 3\n"})
	if len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), "Field 'mport' has 1 entry, fewer than min-elements 2") {
		t.Errorf("want the too-few count of b, got %q", got)
	}
	for _, g := range got {
		if strings.Contains(g, "0 entries") || strings.Contains(g, "2 entries") {
			t.Errorf("want no count about a, got %q", got)
		}
	}
	got = lc741Counts(t, lc741Groups, gottp.Inputs{"a": "host r1\nport 1\nport 2\n", "b": "host r2\nport 3\nport 4\nport 5\nport 6\n"})
	if !strings.Contains(strings.Join(got, "\n"), "Field 'mport' has 4 entries, more than max-elements 3") {
		t.Errorf("want the too-many count of b, got %q", got)
	}
	got = lc741Counts(t, lc741Groups, gottp.Inputs{"a": "host r1\nport 1\nport 2\n", "b": "host r2\nport 3\nport 4\n"})
	if len(got) != 0 {
		t.Errorf("want no count finding, got %q", got)
	}
}

func TestYANGCountAfterEveryGroupPerTemplate(t *testing.T) {
	tmpl := `<template results="per_template">
` + lc741Groups + `
</template>`
	// One shared result: a's entry and b's make two.
	got := lc741Counts(t, tmpl, gottp.Inputs{"a": "host r1\nport 1\n", "b": "port 2\n"})
	if len(got) != 0 {
		t.Errorf("want no count finding, got %q", got)
	}
	got = lc741Counts(t, tmpl, gottp.Inputs{"a": "host r1\nport 1\n", "b": "port 2\nport 3\nport 4\n"})
	if !strings.Contains(strings.Join(got, "\n"), "Field 'mport' has 4 entries, more than max-elements 3") {
		t.Errorf("want the too-many count, got %q", got)
	}
	got = lc741Counts(t, tmpl, gottp.Inputs{"a": "host r1\n", "b": "port 2\n"})
	if !strings.Contains(strings.Join(got, "\n"), "Field 'mport' has 1 entry, fewer than min-elements 2") {
		t.Errorf("want the too-few count, got %q", got)
	}
}

// The counts are judged once (pruneCounts): its time grows linearly with
// the records, each of which lacks a list with min-elements.
func TestYANGCountPruneScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	const mod = `module t-lcs {
  namespace "urn:t:lcs";
  prefix s;
  container system {
    list lim { key id; leaf id { type string; } list sub { key n; min-elements 1; leaf n { type string; } } }
  }
}`
	ct, err := gottp.CompileTemplate(`<group name="system.lim*" yang="t-lcs:system/lim">
la {{ id }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	const (
		smallRows   = 2500
		largeRows   = smallRows * 8
		maxSlowdown = 18.0
		maxLarge    = 20 * time.Second
	)
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"t-lcs": mod}}}
	measure := func(rows, runs int) time.Duration {
		var sb strings.Builder
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, "la a%d\n", i)
		}
		in := gottp.Inputs{"Default_Input": sb.String()}
		best := time.Duration(1<<62 - 1)
		for i := 0; i < runs; i++ {
			start := time.Now()
			res, err := ct.ParseWithValidation(in, nil, opts)
			if err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d < best {
				best = d
			}
			if i == 0 && rows == smallRows {
				n := 0
				for _, vr := range res.ValidationResults {
					for _, e := range vr.Errors {
						if strings.Contains(e.Message, "min-elements") {
							n++
						}
					}
				}
				if n != rows {
					t.Fatalf("want one count per record (%d), got %d", rows, n)
				}
			}
		}
		return best
	}
	ratio, small, large := bestScalingRatio(t, maxSlowdown, func() (time.Duration, time.Duration) {
		l := measure(largeRows, 2)
		return measure(smallRows, 3), l
	})
	t.Logf("%d rows: %v; %d rows: %v; ratio %.1f", smallRows, small, largeRows, large, ratio)
	if large > maxLarge {
		t.Errorf("%d rows took %v", largeRows, large)
	}
	if ratio > maxSlowdown {
		t.Errorf("%dx the rows took %.1fx the time", largeRows/smallRows, ratio)
	}
}

// #750 round 2, item 3: with per_input, a count, which has no line, names
// the input whose output it is about.
func TestYANGCountNamesInput(t *testing.T) {
	got := lc741Counts(t, lc741Groups, gottp.Inputs{"In1": "host r1\nport 1\nport 2\n", "In2": "host r2\n"})
	if len(got) != 1 || !strings.Contains(got[0], "Field 'mport' has 0 entries, fewer than min-elements 2 in the output of input 'In2'") {
		t.Errorf("want the count of In2, naming it, got %q", got)
	}
	// per_template: one output, no input named.
	got = lc741Counts(t, `<template results="per_template">
`+lc741Groups+`
</template>`, gottp.Inputs{"In1": "host r1\n", "In2": "port 1\n"})
	if len(got) != 1 || strings.Contains(got[0], "of input") || !strings.Contains(got[0], "has 1 entry") {
		t.Errorf("want one count naming no input, got %q", got)
	}
}

// r2Module has limits/lim keyed by a uint8 and wide/lim keyed by a string.
const r2Module = `module m {
  namespace "urn:t:m";
  prefix m;
  container system {
    container limits { leaf b { type int16; } list lim { key id; leaf id { type uint8; } leaf v { type int16; } } }
    container wide { list lim { key id; leaf id { type string; } leaf v { type string; } } }
  }
}`

// #750 round 2, item 1: an unbound literal key is the bound list's entry
// only where the keys above it are the bound group's own: a path through
// another node is not judged as the bound node (no false error on valid
// output; base's can't-be-checked warning stays).
func TestYANGUnboundLiteralKeyOtherNode(t *testing.T) {
	mods := map[string]string{"m": r2Module}
	for _, tc := range []struct{ name, tpl, in string }{
		{"4d", `<group name="system.{{ k }}.lim.{{ id }}" yang="m:system/limits/lim">
k {{ k }} id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="system.wide.lim.abc">
w {{ v }}
</group>`, "k limits id 1 v 5\nw hello\n"},
		{"4p", `<group name="system.{{ k }}.lim.{{ id }}" yang="m:system/wide/lim">
k {{ k }} id {{ id }} v {{ v }}
</group>
<group name="system.limits.lim.7">
w {{ v | to_int }}
</group>`, "k wide id a v x\nw 5\n"},
		{"4p2", `<group name="system.{{ k }}.lim.{{ id }}" yang="m:system/wide/lim">
k {{ k }} id {{ id }} v {{ v }}
</group>
<group name="system.limits" yang="m:system/limits">
b {{ b | to_int }}
</group>
<group name="system.limits.lim.7">
w {{ v | to_int }}
</group>`, "k wide id a v x\nb 3\nw 5\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, g := range govFindingsIn(t, tc.tpl, gottp.Inputs{"Default_Input": tc.in}, mods) {
				if strings.HasPrefix(g, "E ") {
					t.Errorf("want no error on valid output, got %q", g)
				}
			}
		})
	}
}

// #750 round 3, item 2: a records' check count that names its item reads
// "in item 0 of the output of input 'X'".
func TestYANGCountNamesInputAfterItem(t *testing.T) {
	tmpl := `<group yang="t-lc:system">
host {{ name }}
</group>`
	got := lc741Counts(t, tmpl, gottp.Inputs{"In1": "host r1\n", "In2": "host r2\n"})
	want := "Field 'mport' has 0 entries, fewer than min-elements 2 in item 0 of the output of input 'In1'"
	if !strings.Contains(strings.Join(got, "\n"), want) {
		t.Errorf("want %q, got %q", want, got)
	}
}

// #750 round 4: "_" (merging into the results) and "_._" (nesting under
// a '_' key) bound to the same node are two places: each is judged as its
// records are in the output, in either order, per input.
func TestYANGCountNullMergeAndNest(t *testing.T) {
	mods := map[string]string{"t-lc": lc741Module}
	merge := `<group name="_" yang="t-lc:system">
host {{ name }}
</group>`
	nest := `<group name="_._" yang="t-lc:system">
host {{ name }}
<group name="mport*">
 port {{ id | to_int }}
</group>
</group>`
	has := func(got []string, prefix, msg string) bool {
		for _, g := range got {
			if strings.HasPrefix(g, prefix) && strings.Contains(g, msg) {
				return true
			}
		}
		return false
	}
	for _, tc := range []struct{ name, tpl string }{
		{"merge first", merge + "\n" + nest},
		{"nest first", nest + "\n" + merge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := govFindingsIn(t, tc.tpl, gottp.Inputs{"Default_Input": "host r1\n port 1\n port 2\n"}, mods)
			// {"_": {"mport": [2 entries], "name": "r1"}, "name": "r1"}
			if has(got, "E _._ ", "entries") || has(got, "E _._ ", "entry") {
				t.Errorf("want no count for _._ (2 entries under '_'), got %q", got)
			}
			if !has(got, "W _._ ", "The records of group '_._' are not at the top of the output") {
				t.Errorf("want _._'s shape warning, got %q", got)
			}
			// The after-save count of the results, which names no item.
			if !has(got, "E _ ", "Field 'mport' has 0 entries, fewer than min-elements 2 @") {
				t.Errorf("want _'s true count of the results (no mport), after the save, got %q", got)
			}
			got = govFindingsIn(t, tc.tpl, gottp.Inputs{"In1": "host r1\n port 1\n port 2\n", "In2": "host r2\n port 3\n"}, mods)
			if has(got, "E _._ ", "0 entries") {
				t.Errorf("want no false 0-entries count for _._, got %q", got)
			}
			if !has(got, "E _._ ", "Field 'mport' has 1 entry, fewer than min-elements 2") || !has(got, "E _._ ", "'In2'") {
				t.Errorf("want _._'s true 1-entry count of In2, got %q", got)
			}
		})
	}
}

// #750 round 4, item 2: "_._._" with several records at the top nests
// the earlier ones in a list inside the '_' list
// ({"_":[[{"_":{}},{r1}],{r2}]}). The check after the save counts the
// dict items of the '_' list only (nullHeldRecords); a record in the
// nested list keeps its records' check count, which is true.
func TestYANGCountNullNestedListRecords(t *testing.T) {
	tpl := `<group name="_._._" yang="t-lc:system">
host {{ name }}
<group name="mport*">
 port {{ id | to_int }}
</group>
</group>`
	got := govFindingsIn(t, tpl, gottp.Inputs{"Default_Input": "host r1\n port 1\nhost r2\n port 2\n port 3\n"}, map[string]string{"t-lc": lc741Module})
	n := 0
	for _, g := range got {
		if strings.Contains(g, "0 entries") {
			t.Errorf("want no false 0-entries count, got %q", got)
		}
		if strings.Contains(g, "Field 'mport' has 1 entry, fewer than min-elements 2") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("want r1's true 1-entry count once, got %q", got)
	}
}

// #750 round 5: two nesting groups ("_._", "_._._") bound to one node
// share the '_' key: each gets its shape warning, and each its own
// records' count, never another's, in either order.
func TestYANGCountNullTwoNestingGroups(t *testing.T) {
	g := func(n string) string {
		return `<group name="` + n + `" yang="t-lc:system">
host {{ name }}
<group name="mport*">
 port {{ id | to_int }}
</group>
</group>`
	}
	mods := map[string]string{"t-lc": lc741Module}
	for _, order := range [][2]string{{"_._", "_._._"}, {"_._._", "_._"}} {
		t.Run(order[0]+" first", func(t *testing.T) {
			tpl := g(order[0]) + "\n" + g(order[1])
			for _, tc := range []struct {
				in    string
				count string
			}{{"host r1\n port 1\n", "Field 'mport' has 1 entry, fewer than min-elements 2"}, {"host r1\n port 1\n port 2\n", ""}} {
				got := govFindingsIn(t, tpl, gottp.Inputs{"Default_Input": tc.in}, mods)
				for _, name := range order {
					shape, counts := 0, 0
					for _, f := range got {
						if strings.Contains(f, "The records of group '"+name+"' are not at the top of the output") {
							shape++
						}
						if strings.HasPrefix(f, "E "+name+" mport ") {
							counts++
							if tc.count == "" || !strings.Contains(f, tc.count) {
								t.Errorf("%q: want no count for %s but %q, got %q", tc.in, name, tc.count, got)
							}
						}
					}
					if shape != 1 {
						t.Errorf("%q: want one shape warning for %s, got %q", tc.in, name, got)
					}
					if tc.count != "" && counts != 1 {
						t.Errorf("%q: want one count for %s (its own record), got %q", tc.in, name, got)
					}
				}
			}
		})
	}
}

// #751, #752, #755: one count per list per results root, with one
// severity, and never a wrong count. The module is lc741Module: system
// holds list mport (key id, min-elements 2, max-elements 3).

// counts751 parses inputs with tmpl and returns every finding about an
// entry count, as "E|W key: message", failing on any count with a line.
func counts751(t *testing.T, tmpl string, inputs gottp.Inputs) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{
		EnableSourceMap: true,
		YANGModules:     &gottp.YANGModules{Modules: map[string]string{"t-lc": lc741Module}}})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for key, vr := range res.ValidationResults {
		for i, list := range [][]*yang.ValidationError{vr.Errors, vr.Warnings} {
			for _, e := range list {
				if !strings.Contains(e.Message, "-elements") {
					continue
				}
				if e.Line != 0 {
					t.Errorf("want no line on the count %q, got line %d", e.Message, e.Line)
				}
				sev := "E"
				if i == 1 {
					sev = "W"
				}
				out = append(out, sev+" "+key+": "+e.Message)
			}
		}
	}
	return out
}

// wantOneCount wants exactly one count finding, an error, containing msg.
func wantOneCount(t *testing.T, got []string, msg string) {
	t.Helper()
	if len(got) != 1 || !strings.HasPrefix(got[0], "E ") || !strings.Contains(got[0], msg) {
		t.Errorf("want one count, an error with %q, got %q", msg, got)
	}
}

func wantNoCounts(t *testing.T, got []string) {
	t.Helper()
	if len(got) != 0 {
		t.Errorf("want no count, got %q", got)
	}
}

// #751: the node's count of a list (the check after the save) owns it;
// #343's per-results count of the same list there, and a group's
// record-count warning about the records in it, defer to it.
func TestYANGCountOneSeverity751(t *testing.T) {
	childAndTop := `<group name="system" yang="t-lc:system">
host {{ name }}
<group name="mport*">
port {{ id | to_int }}
</group>
</group>
<group name="system.mport*" yang="t-lc:system/mport">
more {{ id | to_int }}
</group>`
	boundChild := `<group name="system" yang="t-lc:system">
host {{ name }}
<group name="mport*" yang="t-lc:system/mport">
port {{ id | to_int }}
</group>
</group>`
	topList := `<group name="system" yang="t-lc:system">
host {{ name }}
</group>
<group name="system.mport*" yang="t-lc:system/mport">
port {{ id | to_int }}
</group>`
	for _, tc := range []struct {
		name, tmpl    string
		few, ok, many string
	}{
		// A child saves the first entry; a later top group the rest.
		{"child and a later top group", childAndTop, "", "host r1\nport 1\nmore 2\n", "host r1\nport 1\nmore 2\nmore 3\nmore 4\n"},
		// The child itself is bound to the list.
		{"bound child", boundChild, "host r1\nport 1\n", "host r1\nport 1\nport 2\n", "host r1\nport 1\nport 2\nport 3\nport 4\n"},
		// The list is a top group's (#750's duplicate).
		{"top list", topList, "host r1\nport 1\n", "host r1\nport 1\nport 2\n", "host r1\nport 1\nport 2\nport 3\nport 4\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.few != "" {
				wantOneCount(t, counts751(t, tc.tmpl, gottp.Inputs{"Default_Input": tc.few}), "Field 'mport' has 1 entry, fewer than min-elements 2")
			}
			wantNoCounts(t, counts751(t, tc.tmpl, gottp.Inputs{"Default_Input": tc.ok}))
			wantOneCount(t, counts751(t, tc.tmpl, gottp.Inputs{"Default_Input": tc.many}), "Field 'mport' has 4 entries, more than max-elements 3")
		})
	}
	t.Run("per_input", func(t *testing.T) {
		got := counts751(t, childAndTop, gottp.Inputs{"a": "host r1\nport 1\nmore 2\nmore 3\nmore 4\n", "b": "host r2\nport 1\nmore 2\n"})
		wantOneCount(t, got, "Field 'mport' has 4 entries, more than max-elements 3 in the output of input 'a'")
		got = counts751(t, topList, gottp.Inputs{"a": "host r1\nport 1\nport 2\n", "b": "host r2\nport 3\n"})
		wantOneCount(t, got, "Field 'mport' has 1 entry, fewer than min-elements 2 in the output of input 'b'")
	})
	t.Run("per_template", func(t *testing.T) {
		tmpl := "<template results=\"per_template\">\n" + childAndTop + "\n</template>"
		wantOneCount(t, counts751(t, tmpl, gottp.Inputs{"a": "host r1\nport 1\n", "b": "more 2\nmore 3\nmore 4\n"}), "Field 'mport' has 4 entries, more than max-elements 3")
		wantNoCounts(t, counts751(t, tmpl, gottp.Inputs{"a": "host r1\nport 1\n", "b": "more 2\n"}))
		tmpl = "<template results=\"per_template\">\n" + topList + "\n</template>"
		wantOneCount(t, counts751(t, tmpl, gottp.Inputs{"a": "host r1\n", "b": "port 2\n"}), "Field 'mport' has 1 entry, fewer than min-elements 2")
	})
}

// #751 control: where no node's check counts the list (no group binds
// system), #343's per-results count is the count, as before.
func TestYANGCountPerResultsWithoutNode751(t *testing.T) {
	tmpl := `<group name="system.mport*" yang="t-lc:system/mport">
port {{ id | to_int }}
</group>`
	wantOneCount(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "port 1\n"}), "List 'mport' has 1 entry in the results at 'system.mport'")
	wantNoCounts(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "port 1\nport 2\n"}))
	wantOneCount(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "port 1\nport 2\nport 3\nport 4\n"}), "List 'mport' has 4 entries in the results at 'system.mport'")
}

// #752: groups whose paths end in the list's key followed by one '*'
// save a list of records at each key. The map's entries are lists: the
// shape is reported, under the group whose segment keys the entry, and
// no count, never a wrong one.
func TestYANGCountStarKeys752(t *testing.T) {
	sys := `<group name="system" yang="t-lc:system">
host {{ name }}
</group>
`
	lits := sys + `<group name="system.mport.1*" yang="t-lc:system/mport">
port {{ id | to_int }} a
</group>
<group name="system.mport.2*" yang="t-lc:system/mport">
port {{ id | to_int }} b
</group>`
	dyn := sys + `<group name="system.mport.{{ id }}*" yang="t-lc:system/mport">
port {{ id | to_int }} a
</group>`
	for _, tc := range []struct {
		name, tmpl string
		ins        []string
		entries    []string
	}{
		{"literal keys", lits, []string{"host r1\nport 1 a\nport 2 b\n", "host r1\nport 1 a\n"}, []string{"1", "2"}},
		{"dynamic key", dyn, []string{"host r1\nport 1 a\nport 2 a\n", "host r1\nport 1 a\n", "host r1\nport 1 a\nport 2 a\nport 3 a\nport 4 a\n"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, in := range tc.ins {
				wantNoCounts(t, counts751(t, tc.tmpl, gottp.Inputs{"Default_Input": in}))
				all := yangFindings751(t, tc.tmpl, in)
				for _, f := range all {
					if strings.Contains(f, "List key 'id' is missing") || strings.Contains(f, "Field '1' not defined") {
						t.Errorf("%q: want the map read as the list's entries, got %q", in, all)
					}
				}
				if !strings.Contains(strings.Join(all, "\n"), "Field 'mport' entry '1' has an array, expected an object") {
					t.Errorf("%q: want the shape of entry '1', got %q", in, all)
				}
			}
			// Each literal entry's shape is filed under the group whose
			// segment keys it.
			all := yangFindings751(t, tc.tmpl, tc.ins[0])
			for _, k := range tc.entries {
				want := "E system.mport." + k + "*: Field 'mport' entry '" + k + "' has an array"
				if !strings.Contains(strings.Join(all, "\n"), want) {
					t.Errorf("want %q, got %q", want, all)
				}
			}
		})
	}
	// Control: the same keys without '*' are entries, counted.
	noStar := strings.ReplaceAll(lits, ".1*", ".1")
	noStar = strings.ReplaceAll(noStar, ".2*", ".2")
	wantNoCounts(t, counts751(t, noStar, gottp.Inputs{"Default_Input": "host r1\nport 1 a\nport 2 b\n"}))
	wantOneCount(t, counts751(t, noStar, gottp.Inputs{"Default_Input": "host r1\nport 1 a\n"}), "Field 'mport' has 1 entry, fewer than min-elements 2")
}

// yangFindings751 is every finding of a parse of in, "E|W key: message".
func yangFindings751(t *testing.T, tmpl, in string) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": in}, nil, &gottp.ParseOptions{
		EnableSourceMap: true,
		YANGModules:     &gottp.YANGModules{Modules: map[string]string{"t-lc": lc741Module}}})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for key, vr := range res.ValidationResults {
		for _, e := range vr.Errors {
			out = append(out, "E "+key+": "+e.Message)
		}
		for _, e := range vr.Warnings {
			out = append(out, "W "+key+": "+e.Message)
		}
	}
	return out
}

// #755: a path ending in more than one '_' below a node ("system._._")
// puts its records under the node's '_' key: they are counted where they
// are, each record's dict once, and the node's value isn't counted.
func TestYANGCountNestedNullBelowNode755(t *testing.T) {
	g := func(path, kw string) string {
		return `<group name="` + path + `" yang="t-lc:system">
` + kw + ` {{ name }}
<group name="mport*">
 port {{ id | to_int }}
</group>
</group>
`
	}
	for _, path := range []string{"system._._", "system._._._"} {
		t.Run(path, func(t *testing.T) {
			tmpl := g(path, "host")
			wantNoCounts(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "host r1\n port 1\n port 2\n"}))
			wantOneCount(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "host r1\n port 1\n"}), "Field 'mport' has 1 entry, fewer than min-elements 2")
			wantOneCount(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "host r1\n port 1\n port 2\n port 3\n port 4\n"}), "Field 'mport' has 4 entries, more than max-elements 3")
			if path == "system._._" {
				if all := yangFindings751(t, tmpl, "host r1\n port 1\n port 2\n"); !strings.Contains(strings.Join(all, "\n"), "The records of group 'system._._' are not at 'system' in the output") {
					t.Errorf("want the shape warning, got %q", all)
				}
			}
		})
	}
	t.Run("several records", func(t *testing.T) {
		// r1 has one port (too few), r2 two: one count, r1's.
		got := counts751(t, g("system._._", "host"), gottp.Inputs{"Default_Input": "host r1\n port 1\nhost r2\n port 2\n port 3\n"})
		wantOneCount(t, got, "Field 'mport' has 1 entry, fewer than min-elements 2")
		got = counts751(t, g("system._._", "host"), gottp.Inputs{"Default_Input": "host r1\n port 1\n port 2\nhost r2\n port 3\n port 4\n"})
		wantNoCounts(t, got)
	})
	t.Run("per_input", func(t *testing.T) {
		got := counts751(t, g("system._._", "host"), gottp.Inputs{"a": "host r1\n port 1\n port 2\n", "b": "host r2\n port 3\n"})
		wantOneCount(t, got, "Field 'mport' has 1 entry, fewer than min-elements 2 in the output of input 'b'")
		wantNoCounts(t, counts751(t, g("system._._", "host"), gottp.Inputs{"a": "host r1\n port 1\n port 2\n", "b": "host r2\n port 3\n port 4\n"}))
	})
	t.Run("per_template", func(t *testing.T) {
		tmpl := "<template results=\"per_template\">\n" + g("system._._", "host") + "</template>"
		wantNoCounts(t, counts751(t, tmpl, gottp.Inputs{"a": "host r1\n port 1\n port 2\n", "b": "host r2\n port 3\n port 4\n"}))
		got := counts751(t, tmpl, gottp.Inputs{"a": "host r1\n port 1\n port 2\n", "b": "host r2\n port 3\n port 4\n port 5\n port 6\n"})
		wantOneCount(t, got, "Field 'mport' has 4 entries, more than max-elements 3")
	})
}

// #755 comment: a dict under '_' that holds several groups' records is
// counted, once, under a group that saved records into it; records in
// the nested list "_._._" builds are counted where they are.
func TestYANGCountNullSharedAndNested755(t *testing.T) {
	g := func(path, name, kw string) string {
		return `<group name="` + path + `" yang="t-lc:system">
` + kw + ` {{ name }}
<group name="mport*">
 ` + name + ` {{ id | to_int }}
</group>
</group>
`
	}
	// Two groups, one path: their records go into one dict.
	for _, top := range []string{"_._", "system._._"} {
		t.Run("shared dict "+top, func(t *testing.T) {
			tmpl := g(top, "port", "host") + g(top, "port", "hx")
			for _, f := range yangFindings751(t, tmpl, "host r1\n port 1\nhx r2\n port 2\n") {
				if strings.Contains(f, "0 entries") {
					t.Errorf("want no false 0-entries count, got %q", f)
				}
			}
			for _, f := range counts751(t, tmpl, gottp.Inputs{"Default_Input": "host r1\n port 1\nhx r2\n port 2\n"}) {
				if !strings.HasPrefix(f, "E "+top+": ") {
					t.Errorf("want each count under a group that saved the records, got %q", f)
				}
			}
		})
	}
	// "_._._" with three records: the first two sit in nested lists.
	got := counts751(t, g("_._._", "port", "host"), gottp.Inputs{"Default_Input": "host r1\n port 1\nhost r2\n port 2\nhost r3\n port 3\n port 4\n"})
	if len(got) != 2 {
		t.Errorf("want r1's and r2's true 1-entry counts, got %q", got)
	}
	for _, f := range got {
		if !strings.Contains(f, "Field 'mport' has 1 entry, fewer than min-elements 2") || strings.Contains(f, " in item ") {
			t.Errorf("want r1's and r2's 1-entry counts, judged where they are, got %q", got)
		}
	}
	wantNoCounts(t, counts751(t, g("_._._", "port", "host"), gottp.Inputs{"Default_Input": "host r1\n port 1\n port 2\nhost r2\n port 2\n port 3\nhost r3\n port 3\n port 4\n"}))
}

// The '_' records' dicts are found from the end of the list: the time of
// a "_._._" parse grows linearly with its records.
func TestYANGCountNestedNullScalesLinearly755(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	ct, err := gottp.CompileTemplate(`<group name="system._._" yang="t-lc:system">
host {{ name }}
<group name="mport*">
 port {{ id | to_int }}
</group>
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"t-lc": lc741Module}}}
	measure := func(rows int) time.Duration {
		var sb strings.Builder
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, "host r%d\n port 1\n port 2\n", i)
		}
		in := gottp.Inputs{"Default_Input": sb.String()}
		best := time.Duration(1<<62 - 1)
		for i := 0; i < 3; i++ {
			start := time.Now()
			if _, err := ct.ParseWithValidation(in, nil, opts); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d < best {
				best = d
			}
		}
		return best
	}
	small, large := measure(500), measure(4000)
	if ratio := float64(large) / float64(small); ratio > 18 {
		t.Errorf("8x the records took %.1fx the time (%v vs %v): not linear", ratio, large, small)
	}
}

// PR #776 review: the same issues (#751, #752, #755) in other forms. The
// module is lc741Module: system holds list mport (key id, min-elements 2,
// max-elements 3).

const sys776 = `<group name="system" yang="t-lc:system">
host {{ name }}
`

// grep776 is the findings of all that contain s.
func grep776(all []string, s string) []string {
	var out []string
	for _, f := range all {
		if strings.Contains(f, s) {
			out = append(out, f)
		}
	}
	return out
}

// Review 1: a finding about an entry of a shared map is filed only under
// a group that saved that entry: system.mport.{{ id }} saved entry 1, not
// entry 9.
func TestYANGStarKeyEntryOnlyUnderSaver776(t *testing.T) {
	tmpl := sys776 + `</group>
<group name="system.mport.{{ id }}" yang="t-lc:system/mport">
port {{ id | to_int }} a
</group>
<group name="system.mport.9*" yang="t-lc:system/mport">
port {{ id | to_int }} b
</group>`
	all := yangFindings751(t, tmpl, "host r1\nport 1 a\nport 9 b\n")
	shape := grep776(all, "Field 'mport' entry '9' has an array, expected an object")
	if len(shape) != 1 || !strings.HasPrefix(shape[0], "E system.mport.9*: ") {
		t.Errorf("want entry 9's shape once, under system.mport.9*, got %q", all)
	}
	wantNoCounts(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "host r1\nport 1 a\nport 9 b\n"}))
}

// Review 5: when the object entries alone exceed max-elements, more than
// max is certain beside an entry that isn't an object; fewer is never
// told.
func TestYANGStarKeyCertainMax776(t *testing.T) {
	tmpl := sys776 + `</group>
<group name="system.mport.{{ id }}" yang="t-lc:system/mport">
port {{ id | to_int }} a
</group>
<group name="system.mport.9*" yang="t-lc:system/mport">
port {{ id | to_int }} b
</group>`
	got := counts751(t, tmpl, gottp.Inputs{"Default_Input": "host r1\nport 1 a\nport 2 a\nport 3 a\nport 4 a\nport 9 b\n"})
	if len(got) == 0 {
		t.Fatalf("want the certain too-many count, got none")
	}
	for _, f := range got {
		if !strings.HasPrefix(f, "E ") || !strings.Contains(f, "Field 'mport' has at least 4 entries, more than max-elements 3") {
			t.Errorf("want only the certain too-many count, got %q", got)
		}
	}
	// Three objects and an array: within max as far as can be told, and
	// no count.
	wantNoCounts(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "host r1\nport 1 a\nport 2 a\nport 3 a\nport 9 b\n"}))
}

// Review 3: unbound children mport.1* and mport.2* under a bound system
// make the same map as the bound groups do: read as mport's entries, the
// shape reported at the child's line naming it, no count.
func TestYANGStarKeyUnboundChildren776(t *testing.T) {
	tmpl := sys776 + `<group name="mport.1*">
 port {{ id | to_int }} a
</group>
<group name="mport.2*">
 port {{ id | to_int }} b
</group>
</group>`
	for _, in := range []string{"host r1\n port 1 a\n port 2 b\n", "host r1\n port 1 a\n"} {
		wantNoCounts(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": in}))
		all := yangFindings751(t, tmpl, in)
		if len(grep776(all, "List key 'id' is missing"))+len(grep776(all, "Field '1' not defined")) > 0 {
			t.Errorf("%q: want the map read as mport's entries, got %q", in, all)
		}
		if len(grep776(all, "Field 'mport' entry '1' has an array, expected an object")) != 1 || len(grep776(all, "saved by group 'mport.1*' (unbound)")) != 1 {
			t.Errorf("%q: want entry 1's shape once, naming mport.1*, got %q", in, all)
		}
	}
	// Control: without '*' the entries are counted.
	plain := strings.ReplaceAll(strings.ReplaceAll(tmpl, ".1*", ".1"), ".2*", ".2")
	wantNoCounts(t, counts751(t, plain, gottp.Inputs{"Default_Input": "host r1\n port 1 a\n port 2 b\n"}))
	wantOneCount(t, counts751(t, plain, gottp.Inputs{"Default_Input": "host r1\n port 1 a\n"}), "Field 'mport' has 1 entry, fewer than min-elements 2")
}

// Reviews 2 and 4: '_' paths with a bound child. The dicts the '_'
// segments leave ({"_":{}}, {}) hold no records and aren't counted as
// system: no false 0 entries, valid input passes, and true counts stay.
func TestYANGCountNullBoundChild776(t *testing.T) {
	g := func(path string) string {
		return `<group name="` + path + `" yang="t-lc:system">
host {{ name }}
<group name="mport*" yang="t-lc:system/mport">
 port {{ id | to_int }}
</group>
</group>`
	}
	for _, path := range []string{"system._", "system._._", "system._._._"} {
		t.Run(path, func(t *testing.T) {
			tmpl := g(path)
			wantNoCounts(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "host r1\n port 1\n port 2\n"}))
			wantOneCount(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "host r1\n port 1\n"}), "Field 'mport' has 1 entry, fewer than min-elements 2")
			wantOneCount(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "host r1\n port 1\n port 2\n port 3\n port 4\n"}), "Field 'mport' has 4 entries, more than max-elements 3")
			per := "<template results=\"per_template\">\n" + tmpl + "\n</template>"
			wantNoCounts(t, counts751(t, per, gottp.Inputs{"a": "host r1\n port 1\n port 2\n"}))
			wantOneCount(t, counts751(t, per, gottp.Inputs{"a": "host r1\n port 1\n"}), "Field 'mport' has 1 entry, fewer than min-elements 2")
			got := counts751(t, tmpl, gottp.Inputs{"a": "host r1\n port 1\n port 2\n", "b": "host r2\n port 3\n"})
			wantOneCount(t, got, "Field 'mport' has 1 entry, fewer than min-elements 2 in the output of input 'b'")
		})
	}
}

// Review 6: two groups with one path ("system._._") share a results key;
// the '_' and shape warnings are said once there.
func TestYANGNullShapeOnce776(t *testing.T) {
	g := func(kw string) string {
		return `<group name="system._._" yang="t-lc:system">
` + kw + ` {{ name }}
<group name="mport*">
 port {{ id | to_int }}
</group>
</group>
`
	}
	all := yangFindings751(t, g("host")+g("hx"), "host r1\n port 1\n port 2\nhx r2\n port 3\n port 4\n")
	if n := len(grep776(all, "The records of group 'system._._' are not at 'system'")); n != 1 {
		t.Errorf("want the shape warning once, got %d: %q", n, all)
	}
	if n := len(grep776(all, "Field '_' not defined")); n != 1 {
		t.Errorf("want the '_' warning once, got %d: %q", n, all)
	}
}

// PR #776 final review. The module is lc741Module unless said otherwise.

// Final 1: with several '*' groups sharing the map, each entry's finding
// is filed only under the groups that saved that entry.
func TestYANGStarKeysSharedOnlyUnderSaver776(t *testing.T) {
	tmpl := sys776 + `</group>
<group name="system.mport.{{ id }}" yang="t-lc:system/mport">
port {{ id | to_int }} a
</group>
<group name="system.mport.9*" yang="t-lc:system/mport">
port {{ id | to_int }} b
</group>
<group name="system.mport.8*" yang="t-lc:system/mport">
port {{ id | to_int }} c
</group>`
	all := yangFindings751(t, tmpl, "host r1\nport 1 a\nport 2 a\nport 3 a\nport 4 a\nport 8 c\nport 9 b\n")
	for k, g := range map[string]string{"8": "system.mport.8*", "9": "system.mport.9*"} {
		got := grep776(all, "Field 'mport' entry '"+k+"' has an array")
		if len(got) != 1 || !strings.HasPrefix(got[0], "E "+g+": ") {
			t.Errorf("want entry %s's shape once, under %s, got %q", k, g, all)
		}
	}
	for _, f := range counts751(t, tmpl, gottp.Inputs{"Default_Input": "host r1\nport 1 a\nport 2 a\nport 3 a\nport 4 a\nport 8 c\nport 9 b\n"}) {
		if !strings.Contains(f, "has at least 4 entries, more than max-elements 3") {
			t.Errorf("want only the certain too-many count, got %q", f)
		}
	}
}

// Final 2: an unbound child's entry is filed under the bound node above
// it (system), never under a bound sibling; a count about the whole list
// may stay with the list's group.
func TestYANGStarKeyUnboundChildNotUnderSibling776(t *testing.T) {
	tmpl := sys776 + `<group name="mport.1*">
 port {{ id | to_int }} a
</group>
<group name="mport.{{ id }}" yang="t-lc:system/mport">
 port {{ id | to_int }} b
</group>
</group>`
	for _, in := range []string{"host r1\n port 1 a\n port 2 b\n port 3 b\n port 4 b\n", "host r1\n port 1 a\n port 2 b\n port 3 b\n port 4 b\n port 5 b\n"} {
		all := yangFindings751(t, tmpl, in)
		got := grep776(all, "Field 'mport' entry '1' has an array")
		if len(got) != 1 || !strings.HasPrefix(got[0], "E system: ") || !strings.Contains(got[0], "saved by group 'mport.1*' (unbound)") {
			t.Errorf("%q: want entry 1's shape once, under system, naming mport.1*, got %q", in, all)
		}
	}
}

// Final 3: an unbound top group system.mport.9* beside a bound
// system.mport.{{ id }}: its map is mport's entries, its entry's shape
// is reported, and no count or false field finding.
func TestYANGStarKeyUnboundTop776(t *testing.T) {
	tmpl := sys776 + `</group>
<group name="system.mport.{{ id }}" yang="t-lc:system/mport">
port {{ id | to_int }} a
</group>
<group name="system.mport.9*">
port {{ id | to_int }} b
</group>`
	in := "host r1\nport 1 a\nport 2 a\nport 9 b\n"
	wantNoCounts(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": in}))
	all := yangFindings751(t, tmpl, in)
	for _, bad := range []string{"not defined", "List key 'id' is missing"} {
		if len(grep776(all, bad)) > 0 {
			t.Errorf("want no %q, got %q", bad, all)
		}
	}
	if got := grep776(all, "Field 'mport' entry '9' has an array"); len(got) != 1 || !strings.Contains(got[0], "saved by group 'system.mport.9*' (unbound)") {
		t.Errorf("want entry 9's shape once, naming its group, got %q", all)
	}
	// Control: without the '*' group the bound map is counted.
	plain := sys776 + `</group>
<group name="system.mport.{{ id }}" yang="t-lc:system/mport">
port {{ id | to_int }} a
</group>`
	wantOneCount(t, counts751(t, plain, gottp.Inputs{"Default_Input": "host r1\nport 1 a\n"}), "Field 'mport' has 1 entry, fewer than min-elements 2")
}

// lcMand776 is lc741Module with a mandatory name.
const lcMand776 = `module t-lc {
  namespace "urn:t:lc";
  prefix l;
  container system {
    leaf name { type string; mandatory true; }
    list mport { key id; min-elements 2; max-elements 3; leaf id { type uint8; } }
  }
}`

// Final 4: system._._._ whose start line captures nothing: its record
// holds nothing when saved, and its children fill the dict under '_'
// later. They are counted there, once, and the missing name once.
func TestYANGCountNullEmptyStart776(t *testing.T) {
	tmpl := `<group name="system._._._" yang="t-lc:system">
host {{ _start_ }}
 name {{ name }}
<group name="mport*" yang="t-lc:system/mport">
 port {{ id | to_int }}
</group>
</group>`
	wantNoCounts(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "host\n port 1\n port 2\n"}))
	wantOneCount(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "host\n port 1\n"}), "Field 'mport' has 1 entry, fewer than min-elements 2")
	wantOneCount(t, counts751(t, tmpl, gottp.Inputs{"Default_Input": "host\n port 1\n port 2\n port 3\n port 4\n"}), "Field 'mport' has 4 entries, more than max-elements 3")
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": "host\n port 1\n port 2\n"}, nil, &gottp.ParseOptions{
		EnableSourceMap: true,
		YANGModules:     &gottp.YANGModules{Modules: map[string]string{"t-lc": lcMand776}}})
	if err != nil {
		t.Fatal(err)
	}
	var missing, counts []string
	for key, vr := range res.ValidationResults {
		for _, list := range [][]*yang.ValidationError{vr.Errors, vr.Warnings} {
			for _, e := range list {
				if strings.Contains(e.Message, "'name' is missing") {
					missing = append(missing, key+": "+e.Message)
				}
				if strings.Contains(e.Message, "-elements") {
					counts = append(counts, key+": "+e.Message)
				}
			}
		}
	}
	if len(missing) != 1 || len(counts) != 0 {
		t.Errorf("want the missing name once and no count, got %q, %q", missing, counts)
	}
}

// #777: gate 2 count follow-ups from #776.
//
//  1. A '*' key on a list with several keys (two.1.x*) is read as the
//     single-key form (mport.1*) is: the map is the list's keyed
//     entries, each a list of records, judged and counted as such.
//  2. An unbound '*' group (system.mport.9*) is read the same way under
//     bound children (a bound system holding a bound mport.{{ id }}) and
//     below a bound node; with a different prefix, where no bound group
//     places it, nothing is reported.
//  3. A key repeated across two groups whose records merge into one dict
//     under '_' is reported once, at the line that captured the second
//     key value, naming the group that saved it.
//  4. "system._._._" says its '_' keys once, at no line.
//
// The module c7 has system (list mport, key id) and pair (list two, keys
// a c), each list with min-elements 2 and max-elements 3.

const c777Mod = `module c7 { yang-version 1.1; namespace "urn:c7"; prefix c7;
  container system { leaf name { type string; }
    list mport { key id; min-elements 2; max-elements 3;
      leaf id { type uint8; } leaf v { type int16; } } }
  container pair { leaf name { type string; }
    list two { key "a c"; min-elements 2; max-elements 3;
      leaf a { type uint8; } leaf c { type string { pattern '[a-z].*'; } }
      leaf v { type int16; } } }
}`

func run777(t *testing.T, cases []klCase) {
	t.Helper()
	runLEMods(t, cases, map[string]string{"c7": c777Mod})
}

// perTemplate777 is tpl in a template with per_template results.
func perTemplate777(tpl string) string {
	return "<template results=\"per_template\">\n" + tpl + "\n</template>"
}

const (
	pair777 = "<group name=\"pair\" yang=\"c7:pair\">\nhost {{ name }}\n"
	sys777  = "<group name=\"system\" yang=\"c7:system\">\nhost {{ name }}\n"
)

// arrayFinding is #752's finding that entry k of list at results key key
// holds an array, saved by the unbound group g, at line ln (#777, #808).
func arrayFinding(key, list, k, g, item string, ln int) string {
	return "E " + key + " " + list + " Field '" + list + "' entry '" + k + "' has an array, expected an object" + item + "; saved by group '" + g + "' (unbound) @Default_Input:" + strconv.Itoa(ln)
}

// Item 1: unbound two-key '*' children under a bound pair, read as the
// single-key children under a bound system are (#776 review 3).
func TestYANGCountTwoKeyStarChildren777(t *testing.T) {
	two := pair777 + "<group name=\"two.1.x*\">\n b {{ v | to_int }}\n</group>\n<group name=\"two.1.y*\">\n c {{ v | to_int }}\n</group>\n</group>"
	one := sys777 + "<group name=\"mport.1*\">\n b {{ v | to_int }}\n</group>\n<group name=\"mport.2*\">\n c {{ v | to_int }}\n</group>\n</group>"
	dyn := pair777 + "<group name=\"two.{{ a }}.x*\">\n b {{ a }} {{ v | to_int }}\n</group>\n</group>"
	run777(t, []klCase{
		// The single-key form, as #776 left it.
		{"one key: two entries", one, "host r1\n b 5\n c 5\n", []string{
			arrayFinding("system", "mport", "1", "mport.1*", " in item 0", 2), arrayFinding("system", "mport", "2", "mport.2*", " in item 0", 3)}},
		{"one key: one entry", one, "host r1\n b 5\n", []string{arrayFinding("system", "mport", "1", "mport.1*", " in item 0", 2)}},
		// The issue: no false count, key-missing or '1' not defined.
		{"two keys: two entries", two, "host r1\n b 5\n c 5\n", []string{
			arrayFinding("pair", "two", "1.x", "two.1.x*", " in item 0", 2), arrayFinding("pair", "two", "1.y", "two.1.y*", " in item 0", 3)}},
		{"two keys: one entry", two, "host r1\n b 5\n", []string{arrayFinding("pair", "two", "1.x", "two.1.x*", " in item 0", 2)}},
		{"two keys: a variable first key", dyn, "host r1\n b 1 5\n", []string{arrayFinding("pair", "two", "1.x", "two.{{ a }}.x*", " in item 0", 2)}},
		// #808: the record is checked as the entry it is, its key 300
		// (captured at line 2) out of a's range.
		{"two keys: a bad variable first key", dyn, "host r1\n b 300 5\n", []string{
			arrayFinding("pair", "two", "300.x", "two.{{ a }}.x*", " in item 0", 2), "E pair a Field 'a' value is out of range in item 0 @Default_Input:2"}},
		{"two keys: per_template", perTemplate777(two), gottp.Inputs{"a": "host r1\n b 5\n c 5\n", "b": "none\n"}, []string{
			"E pair two Field 'two' entry '1.x' has an array, expected an object in item 0; saved by group 'two.1.x*' (unbound) @a:2",
			"E pair two Field 'two' entry '1.y' has an array, expected an object in item 0; saved by group 'two.1.y*' (unbound) @a:3"}},
		// Controls: without '*' the entries are objects, counted.
		{"two keys, no '*': valid", strings.ReplaceAll(strings.ReplaceAll(two, ".x*", ".x"), ".y*", ".y"), "host r1\n b 5\n c 5\n", nil},
		{"two keys, no '*': too few", strings.ReplaceAll(strings.ReplaceAll(two, ".x*", ".x"), ".y*", ".y"), "host r1\n b 5\n",
			[]string{"E pair two Field 'two' has 1 entry, fewer than min-elements 2 @:0"}},
		{"two keys, no '*': a bad value", strings.ReplaceAll(strings.ReplaceAll(two, ".x*", ".x"), ".y*", ".y"), "host r1\n b 5\n c 99999\n",
			[]string{"E pair v Field 'v' value is out of range in item 1 @Default_Input:3"}},
		// '**' merges into the entry: an object, counted.
		{"two keys, '**': too few", strings.ReplaceAll(strings.ReplaceAll(two, ".x*", ".x**"), ".y*", ".y**"), "host r1\n b 5\n",
			[]string{"E pair two Field 'two' has 1 entry, fewer than min-elements 2 @:0"}},
		{"two keys, '**': valid", strings.ReplaceAll(strings.ReplaceAll(two, ".x*", ".x**"), ".y*", ".y**"), "host r1\n b 5\n c 5\n", nil},
	})
}

// Item 1, beside a bound list group: a top unbound two.1.x* beside a
// bound pair.two.{{ a }}.{{ c }}, as mport.1* beside mport.{{ id }}.
func TestYANGCountTwoKeyStarBesideBound777(t *testing.T) {
	const (
		dynTwo  = "<group name=\"pair.two.{{ a }}.{{ c }}\" yang=\"c7:pair/two\">\nd {{ a | to_int }} {{ c }} {{ v | to_int }}\n</group>"
		dynPort = "<group name=\"system.mport.{{ id }}\" yang=\"c7:system/mport\">\nd {{ id | to_int }} {{ v | to_int }}\n</group>"
	)
	two := pair777 + "</group>\n<group name=\"pair.two.1.x*\">\nb {{ v | to_int }}\n</group>\n" + dynTwo
	one := sys777 + "</group>\n<group name=\"system.mport.1*\">\nb {{ v | to_int }}\n</group>\n" + dynPort
	twoLit := "<group name=\"pair.two.1.x\">\nb {{ v | to_int }}\n</group>\n" + dynTwo
	atLeast := func(key, list string) string {
		return "E " + key + " " + list + " Field '" + list + "' has at least 4 entries, more than max-elements 3 @:0"
	}
	run777(t, []klCase{
		{"one key: an object beside", one, "host r1\nb 5\nd 2 5\n", []string{arrayFinding("system", "mport", "1", "system.mport.1*", "", 2)}},
		{"one key: too many", one, "host r1\nb 5\nd 2 5\nd 3 5\nd 4 5\nd 5 5\n", []string{
			arrayFinding("system", "mport", "1", "system.mport.1*", "", 2), atLeast("system.mport.{{ id }}", "mport")}},
		// The issue: base gave a false 1-entry count and '1' not defined,
		// and no count of the five entries.
		{"two keys: an object beside", two, "host r1\nb 5\nd 2 y 5\n", []string{arrayFinding("pair", "two", "1.x", "pair.two.1.x*", "", 2)}},
		{"two keys: too many", two, "host r1\nb 5\nd 2 y 5\nd 3 y 5\nd 4 y 5\nd 5 y 5\n", []string{
			arrayFinding("pair", "two", "1.x", "pair.two.1.x*", "", 2), atLeast("pair.two.{{ a }}.{{ c }}", "two")}},
		{"two keys: a bad value beside", two, "host r1\nb 5\nd 2 y 99999\n", []string{
			arrayFinding("pair", "two", "1.x", "pair.two.1.x*", "", 2), "E pair.two.{{ a }}.{{ c }} v Field 'v' value is out of range in item 0 @Default_Input:3"}},
		{"two keys: per_input", two, gottp.Inputs{"a": "host r1\nb 5\nd 2 y 5\nd 3 y 5\nd 4 y 5\nd 5 y 5\n", "b": "host r2\nb 5\nd 2 y 5\n"}, []string{
			"E pair two Field 'two' entry '1.x' has an array, expected an object; saved by group 'pair.two.1.x*' (unbound) @a:2",
			"E pair two Field 'two' entry '1.x' has an array, expected an object; saved by group 'pair.two.1.x*' (unbound) @b:2",
			"E pair.two.{{ a }}.{{ c }} two Field 'two' has at least 4 entries, more than max-elements 3 in the output of input 'a' @:0"}},
		// The same without '*', and with no bound pair: base counted
		// nothing (the map held a key no path segment noted).
		{"two keys, a literal: valid", twoLit, "b 5\nd 2 y 5\n", nil},
		{"two keys, a literal: too many", twoLit, "b 5\nd 2 y 5\nd 3 y 5\nd 4 y 5\n",
			[]string{"E pair.two.{{ a }}.{{ c }} two Field 'two' has 4 entries, more than max-elements 3 @:0"}},
		{"two keys, a literal: too many, per_template", perTemplate777(twoLit), gottp.Inputs{"a": "b 5\nd 2 y 5\n", "b": "d 3 y 5\nd 4 y 5\n"},
			[]string{"E pair.two.{{ a }}.{{ c }} two Field 'two' has 4 entries, more than max-elements 3 @:0"}},
	})
}

// Item 2: an unbound '*' group under bound children, below a bound node,
// and with another prefix.
func TestYANGCountUnboundStarElsewhere777(t *testing.T) {
	const (
		star = "<group name=\"system.mport.9*\">\nb {{ id | to_int }} {{ v | to_int }}\n</group>"
		dyn  = "<group name=\"system.mport.{{ id }}\" yang=\"c7:system/mport\">\nd {{ id | to_int }} {{ v | to_int }}\n</group>"
	)
	children := sys777 + "<group name=\"mport.{{ id }}\" yang=\"c7:system/mport\">\nd {{ id | to_int }} {{ v | to_int }}\n</group>\n</group>\n" + star
	below := sys777 + "</group>\n<group name=\"system.mport.1*\">\nb {{ id | to_int }} {{ v | to_int }}\n</group>\n<group name=\"system.mport.2*\">\nc {{ id | to_int }} {{ v | to_int }}\n</group>"
	same := star + "\n" + dyn
	xPre := strings.ReplaceAll(same, "system.", "x.")
	other := star + "\n" + strings.ReplaceAll(dyn, "system.", "x.")
	nine := func(g string) string { return arrayFinding("system", "mport", "9", g, "", 2) }
	run777(t, []klCase{
		// Under bound children: base read the map as one entry (a false
		// 1-entry count, '9' and '1' not defined, id missing) and lost the
		// count.
		{"bound children: one object beside", children, "host r1\nb 9 5\nd 1 5\n", []string{
			"E mport.{{ id }}[0] mport Field 'mport' entry '9' has an array, expected an object; saved by group 'system.mport.9*' (unbound) @Default_Input:2"}},
		{"bound children: too many", children, "host r1\nb 9 5\nd 1 5\nd 2 5\nd 3 5\nd 4 5\n", []string{
			"E mport.{{ id }}[0] mport Field 'mport' entry '9' has an array, expected an object; saved by group 'system.mport.9*' (unbound) @Default_Input:2",
			"E mport.{{ id }}[0] mport Field 'mport' has at least 4 entries, more than max-elements 3 @:0"}},
		{"bound children: the array alone", children, "host r1\nb 9 5\n", []string{nine("system.mport.9*")}},
		{"bound children, no '*': valid", strings.Replace(children, "9*", "9", 1), "host r1\nb 9 5\nd 1 5\n", nil},
		{"bound children, no '*': too many", strings.Replace(children, "9*", "9", 1), "host r1\nb 9 5\nd 1 5\nd 2 5\nd 3 5\n",
			[]string{"E mport.{{ id }}[0] mport Field 'mport' has 4 entries, more than max-elements 3 @:0"}},
		{"bound children, no '*': a bad value", strings.Replace(children, "9*", "9", 1), "host r1\nb 9 99999\nd 1 5\n",
			[]string{"E system v Field 'v' value is out of range in item 1 @Default_Input:2"}},
		{"bound children: per_input", children, gottp.Inputs{"a": "host r1\nb 9 5\nd 1 5\nd 2 5\nd 3 5\nd 4 5\n", "b": "host r1\nd 1 5\nd 2 5\n"}, []string{
			"E mport.{{ id }}[0] mport Field 'mport' entry '9' has an array, expected an object; saved by group 'system.mport.9*' (unbound) @a:2",
			"E mport.{{ id }}[0] mport Field 'mport' has at least 4 entries, more than max-elements 3 in the output of input 'a' @:0"}},
		// Below a bound system, no list group bound: base gave a false
		// 1-entry count, '1' not defined and id missing.
		{"below a bound node", below, "host r1\nb 1 5\nc 2 5\n", []string{
			arrayFinding("system", "mport", "1", "system.mport.1*", "", 2), arrayFinding("system", "mport", "2", "system.mport.2*", "", 3)}},
		{"below a bound node, no '*': valid", strings.ReplaceAll(below, "*\"", "\""), "host r1\nb 1 5\nc 2 5\n", nil},
		{"below a bound node, no '*': too few", strings.ReplaceAll(below, "*\"", "\""), "host r1\nb 1 5\n",
			[]string{"E system mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0"}},
		{"below a bound node, no '*': a bad value", strings.ReplaceAll(below, "*\"", "\""), "host r1\nb 1 99999\nc 2 5\n",
			[]string{"E system v Field 'v' value is out of range in item 0 @Default_Input:2"}},
		{"below a bound node, per_template", perTemplate777(below), gottp.Inputs{"a": "host r1\nb 1 5\n", "b": "c 2 5\n"}, []string{
			"E system mport Field 'mport' entry '1' has an array, expected an object; saved by group 'system.mport.1*' (unbound) @a:2",
			"E system mport Field 'mport' entry '2' has an array, expected an object; saved by group 'system.mport.2*' (unbound) @b:1"}},
		// The same prefix, nothing bound above: base dropped entry 9's
		// array from the list group's check, as another group's.
		{"same prefix", same, "b 9 5\nd 1 5\n", []string{
			"E system.mport.{{ id }} mport Field 'mport' entry '9' has an array, expected an object; saved by group 'system.mport.9*' (unbound) @Default_Input:1"}},
		{"same prefix: too many", same, "b 9 5\nd 1 5\nd 2 5\nd 3 5\nd 4 5\n", []string{
			"E system.mport.{{ id }} mport Field 'mport' entry '9' has an array, expected an object; saved by group 'system.mport.9*' (unbound) @Default_Input:1",
			"E system.mport.{{ id }} mport Field 'mport' has at least 4 entries, more than max-elements 3 @:0"}},
		{"an x prefix", xPre, "b 9 5\nd 1 5\n", []string{
			"E x.mport.{{ id }} mport Field 'mport' entry '9' has an array, expected an object; saved by group 'x.mport.9*' (unbound) @Default_Input:1"}},
		// Another prefix: system.mport is not the x list's map, and no
		// bound group places it; nothing is said of it.
		{"another prefix", other, "b 9 5\nd 1 5\nd 2 5\n", nil},
		{"another prefix: the bound list's count", other, "b 9 5\nd 1 5\nd 2 5\nd 3 5\nd 4 5\n",
			[]string{"E x.mport.{{ id }} mport Field 'mport' has 4 entries, more than max-elements 3 @:0"}},
	})
}

// Item 3: two groups with one '_' path merge their records into one
// dict: a key repeated across them is reported once, at the line that
// captured the second key value, naming the group that saved it.
func TestYANGRepeatAcrossNullRecords777(t *testing.T) {
	g := func(path string) string {
		return "<group name=\"" + path + "\" yang=\"c7:system\">\nhost {{ name }}\n<group name=\"mport*\">\n port {{ id | to_int }}\n</group>\n</group>\n" +
			"<group name=\"" + path + "\" yang=\"c7:system\">\nhx {{ _start_ }}\n<group name=\"mport*\">\n pp {{ id | to_int }}\n</group>\n</group>"
	}
	rep := func(path, first string, ln int) string {
		return "W " + path + " mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: " + first + ", id=1); YANG requires them to differ; saved by group 'mport*' (unbound) of group '" + path + "' @Default_Input:" + strconv.Itoa(ln)
	}
	for _, path := range []string{"system._._", "_._"} {
		var shape []string
		if path == "system._._" {
			shape = []string{"W system._._  The records of group 'system._._' are not at 'system'", "W system._._ _ Field '_' not defined"}
		} else {
			shape = []string{"W _._  The records of group '_._' are not at the top of the output"}
		}
		with := func(more ...string) []string { return append(append([]string(nil), shape...), more...) }
		run777(t, []klCase{
			{path + ": the issue", g(path), "host r1\n port 1\n port 2\nhx\n pp 1\n", with(rep(path, "entry 2 repeats entry 0", 5))},
			{path + ": right after", g(path), "host r1\n port 1\nhx\n pp 1\n", with(rep(path, "entry 1 repeats entry 0", 4))},
			{path + ": valid", g(path), "host r1\n port 1\nhx\n pp 2\n", with()},
			{path + ": too many", g(path), "host r1\n port 1\n port 2\nhx\n pp 3\n pp 4\n",
				with("E " + path + " mport Field 'mport' has 4 entries, more than max-elements 3 @:0")},
			// One list, one finding, with every repeat it holds.
			{path + ": also within the first group", g(path), "host r1\n port 1\n port 1\nhx\n pp 1\n",
				with("W " + path + " mport List 'mport' has 2 entries that repeat the key (id) of an earlier entry of the same list (first: entry 1 repeats entry 0, id=1); YANG requires them to differ; saved by group 'mport*' (unbound) of group '" + path + "' @Default_Input:3")},
			// The shape warning once per input (their outputs differ),
			// told apart by the output it shows.
			{path + ": per_input", g(path), gottp.Inputs{"a": "host r1\n port 1\nhx\n pp 1\n", "b": "host r1\n port 1\nhx\n pp 2\n"},
				append([]string{`{"id":1},{"id":1}]`, `{"id":1},{"id":2}]`}, append(shape[1:],
					"W "+path+" mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry 1 repeats entry 0, id=1); YANG requires them to differ; saved by group 'mport*' (unbound) of group '"+path+"' @a:4")...)},
		})
	}
	// One group, as before: the records' check reports its own repeat,
	// once.
	one := "<group name=\"system._._\" yang=\"c7:system\">\nhost {{ name }}\n<group name=\"mport*\">\n port {{ id | to_int }}\n</group>\n</group>"
	run777(t, []klCase{
		{"one group", one, "host r1\n port 1\n port 1\n", []string{
			"W system._._  The records of group 'system._._' are not at 'system'", "W system._._ _ Field '_' not defined",
			"W system._._ mport List 'mport' has 1 entry that repeats the key (id) of an earlier entry of the same list (first: entry 1 repeats entry 0, id=1 in item 0); YANG requires them to differ @Default_Input:3"}},
	})
}

// Item 4: the '_' keys "system._._._" leaves are one fault, its path:
// told once, at no line (no line captured a '_' value).
func TestYANGNullKeysOnce777(t *testing.T) {
	tpl := "<group name=\"system._._._\" yang=\"c7:system\">\nhost {{ name }}\n<group name=\"mport*\">\n port {{ id | to_int }}\n</group>\n</group>"
	const w = "W system._._._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._._._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema @:0"
	run777(t, []klCase{
		{"the issue", tpl, "host r1\n port 1\n port 2\n", []string{w}},
		{"a count beside", tpl, "host r1\n port 1\n", []string{w, "E system._._._ mport Field 'mport' has 1 entry, fewer than min-elements 2 @:0"}},
		{"per_template", perTemplate777(tpl), gottp.Inputs{"a": "host r1\n port 1\n port 2\n", "b": "host r2\n port 3\n"}, []string{w}},
	})
	// Two groups' paths: two faults, one each.
	two := tpl + "\n" + strings.ReplaceAll(strings.ReplaceAll(tpl, "system._._._", "system._._._*"), "host", "hx")
	got := govFindingsIn(t, two, gottp.Inputs{"Default_Input": "host r1\n port 1\n port 2\nhx r2\n port 3\n"}, map[string]string{"c7": c777Mod})
	n := 0
	for _, f := range got {
		if strings.Contains(f, "Field '_' not defined") {
			n++
			if !strings.HasSuffix(f, "@:0") {
				t.Errorf("want each '_' finding at no line, got %q", f)
			}
		}
	}
	if n == 0 {
		t.Errorf("want the '_' findings, got %q", got)
	}
}

// Item 4 is folded only where a lineless copy of the same '_' fault
// exists: "system._" with per_input results tells its '_' key once per
// input, each at its line, as before (PR #805 review).
func TestYANGNullKeysPerInputKept777(t *testing.T) {
	tpl := "<group name=\"system._\" yang=\"c7:system\">\nhost {{ name }}\n<group name=\"mport*\">\n port {{ id | to_int }}\n</group>\n</group>"
	const w = "W system._ _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema"
	in := gottp.Inputs{"a": "host r1\n port 1\n port 2\n", "b": "host r1\n port 1\n port 2\n"}
	run777(t, []klCase{
		{"per_input: one copy per input", tpl, in, []string{w + " @a:1", w + " @b:1"}},
	})
}
