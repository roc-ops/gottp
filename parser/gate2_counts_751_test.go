package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// #751, #752, #755: gate 2 reports one count per list per output, with
// one severity, and never a wrong one.

// countFailures is res's failures about an entry count.
func countFailures(res *parser.Gate2Result) []parser.Failure {
	var out []parser.Failure
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "-elements") {
			out = append(out, f)
		}
	}
	return out
}

// wantOneCountError wants exactly one count failure, a yang-error with
// msg, at no line.
func wantOneCountError(t *testing.T, res *parser.Gate2Result, msg string) {
	t.Helper()
	wantCount(t, res, msg)
	if c := countFailures(res); len(c) != 1 {
		t.Fatalf("want one count, got:\n%s", describe(res.Failures))
	}
}

// #751: the count of system's mport, made after every group saved,
// is the one count; #343's per-results count and a bound child's
// record-count warning defer to it.
func TestGate2CountOneSeverity(t *testing.T) {
	sys := `<group name="system" yang="` + lcSys + `">
host {{ name }}
`
	for _, tc := range []struct {
		name, tmpl    string
		few, ok, many string
	}{
		{"child and a later top group", sys + `<group name="mport*">
  port {{ id | to_int }}
</group>
</group>
<group name="system.mport*" yang="` + lcSys + `/mport">
more {{ id | to_int }}
</group>
`, "", "host r1\n  port 1\nmore 2\n", "host r1\n  port 1\nmore 2\nmore 3\nmore 4\n"},
		{"bound child", sys + `<group name="mport*" yang="` + lcSys + `/mport">
  port {{ id | to_int }}
</group>
</group>
`, "host r1\n  port 1\n", "host r1\n  port 1\n  port 2\n", "host r1\n  port 1\n  port 2\n  port 3\n  port 4\n"},
		{"top list", sys + `</group>
<group name="system.mport*" yang="` + lcSys + `/mport">
port {{ id | to_int }}
</group>
`, "host r1\nport 1\n", "host r1\nport 1\nport 2\n", "host r1\nport 1\nport 2\nport 3\nport 4\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.few != "" {
				res := gate2(t, fixture{template: tc.tmpl, schema: lcSchema, samples: map[string]string{"a": tc.few}})
				wantOneCountError(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
			}
			res := gate2(t, fixture{template: tc.tmpl, schema: lcSchema, samples: map[string]string{"a": tc.ok}})
			wantGate2Pass(t, res)
			res = gate2(t, fixture{template: tc.tmpl, schema: lcSchema, samples: map[string]string{"a": tc.many}})
			wantOneCountError(t, res, "Field 'mport' has 4 entries, more than max-elements 3")
		})
	}
}

// #752: system.mport.1* and system.mport.2* save {"1":[…],"2":[…]} at
// mport: each entry's shape is reported under its group, with no count.
func TestGate2CountStarKeys(t *testing.T) {
	tmpl := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
<group name="system.mport.1*" yang="` + lcSys + `/mport">
port {{ id | to_int }} a
</group>
<group name="system.mport.2*" yang="` + lcSys + `/mport">
port {{ id | to_int }} b
</group>
`
	for _, in := range []string{"host r1\nport 1 a\nport 2 b\n", "host r1\nport 1 a\n"} {
		res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": in}})
		wantNoCount(t, res)
		if len(groupMsgs(res, "system.mport.1*", "Field 'mport' entry '1' has an array, expected an object")) != 1 {
			t.Fatalf("want entry 1's shape under system.mport.1*, got:\n%s", describe(res.Failures))
		}
		for _, f := range res.Failures {
			if strings.Contains(f.Message, "List key 'id' is missing") || strings.Contains(f.Message, "Field '1' not defined") {
				t.Fatalf("want the map read as mport's entries, got:\n%s", describe(res.Failures))
			}
		}
	}
	// Control: without '*' the keys are entries, counted.
	plain := strings.ReplaceAll(strings.ReplaceAll(tmpl, ".1*", ".1"), ".2*", ".2")
	res := gate2(t, fixture{template: plain, schema: lcSchema, samples: map[string]string{"a": "host r1\nport 1 a\nport 2 b\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: plain, schema: lcSchema, samples: map[string]string{"a": "host r1\nport 1 a\n"}})
	wantOneCountError(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
}

// #755: system._._ counts its records where they are, under system's '_'
// key, beside its shape warning: no false 0 entries.
func TestGate2CountNestedNullBelowNode(t *testing.T) {
	tmpl := `<group name="system._._" yang="` + lcSys + `">
host {{ name }}
<group name="mport*">
  port {{ id | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n"}})
	wantFindingMsg(t, res, "The records of group 'system._._' are not at 'system' in the output")
	wantNoCount(t, res)
	res = gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n"}})
	wantOneCountError(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
	res = gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n  port 3\n  port 4\n"}})
	wantOneCountError(t, res, "Field 'mport' has 4 entries, more than max-elements 3")
}
