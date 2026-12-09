package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/yang"
)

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
