package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/yang"
)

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
