package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// #741, #745, #746, #748: list counts and keys are judged on the output
// after every group has saved.

// lcSchema has a list with min-elements 2 and max-elements 3 (mport), a
// list keyed by a uint8 with no limits (nport), and a container limits
// holding a list lim.
const lcSchema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    list mport { key id; min-elements 2; max-elements 3; leaf id { type uint8; } leaf rx { type int16; } }
    list nport { key id; leaf id { type uint8; } leaf rx { type int16; } }
    container limits { leaf b { type int16; } list lim { key id; leaf id { type uint8; } leaf v { type int16; } } }
  }
}
`

const lcSys = shapeMod + ":system"

// wantCount wants a yang-error mentioning msg, and every finding about an
// entry count (min- or max-elements) at no line.
func wantCount(t *testing.T, res *parser.Gate2Result, msg string) {
	t.Helper()
	found := false
	for _, f := range res.Failures {
		if !strings.Contains(f.Message, "-elements") {
			continue
		}
		if f.Validation != nil && f.Validation.Line != 0 {
			t.Fatalf("want every count at no line, got:\n%s", describe(res.Failures))
		}
		if strings.Contains(f.Message, msg) && f.Rule == parser.RuleYANGError {
			found = true
		}
	}
	if !found {
		t.Fatalf("want a yang-error mentioning %q, got:\n%s", msg, describe(res.Failures))
	}
}

// wantNoCount wants no finding about an entry count.
func wantNoCount(t *testing.T, res *parser.Gate2Result) {
	t.Helper()
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "-elements") {
			t.Fatalf("want no count finding, got:\n%s", describe(res.Failures))
		}
	}
}

// #741: a bound container's lists are counted once every top group has
// saved into them, bound or unbound, a dynamic map or a list.
func TestGate2CountAfterLaterTopGroups(t *testing.T) {
	sys := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
`
	for _, tc := range []struct {
		name, tmpl, indent string
	}{
		{"dynamic map", sys + `<group name="system.mport.{{ id }}" yang="` + lcSys + `/mport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
`, ""},
		{"list", sys + `<group name="system.mport*" yang="` + lcSys + `/mport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
`, ""},
		{"unbound list", sys + `<group name="top" yang="` + lcSys + `/limits">
b {{ b | to_int }}
<group name="/system.mport*">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "  "},
		{"unbound dynamic map", sys + `<group name="top" yang="` + lcSys + `/limits">
b {{ b | to_int }}
<group name="/system.mport.{{ id }}">
  port {{ id | to_int }} rx {{ rx | to_int }}
</group>
</group>
`, "  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pre := "host r1\n"
			if tc.indent != "" {
				pre += "b 5\n"
			}
			sample := func(n int) string {
				var b strings.Builder
				b.WriteString(pre)
				for i := 1; i <= n; i++ {
					b.WriteString(tc.indent + "port " + string(rune('0'+i)) + " rx 5\n")
				}
				return b.String()
			}
			for _, n := range []int{2, 3} {
				res := gate2(t, fixture{template: tc.tmpl, schema: lcSchema, samples: map[string]string{"a": sample(n)}})
				wantGate2Pass(t, res)
			}
			res := gate2(t, fixture{template: tc.tmpl, schema: lcSchema, samples: map[string]string{"a": sample(1)}})
			wantCount(t, res, "has 1 entry, fewer than min-elements 2")
			res = gate2(t, fixture{template: tc.tmpl, schema: lcSchema, samples: map[string]string{"a": sample(4)}})
			wantCount(t, res, "has 4 entries, more than max-elements 3")
		})
	}
}

// #741 control: a bound container whose list no group saves still gets
// the too-few error, at no line.
func TestGate2CountNoEntries(t *testing.T) {
	tmpl := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n"}})
	wantCount(t, res, "Field 'mport' has 0 entries, fewer than min-elements 2")
}

// #741: a list under a container the bound record lacks, which a later
// top group saves, is counted on the output too.
func TestGate2CountUnderAbsentContainer(t *testing.T) {
	schema := strings.Replace(lcSchema, "container limits { leaf b { type int16; } list lim { key id;", "container limits { leaf b { type int16; } list lim { key id; min-elements 1;", 1)
	tmpl := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
<group name="system.limits.lim*" yang="` + lcSys + `/limits/lim">
lim {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="system.mport*" yang="` + lcSys + `/mport">
port {{ id | to_int }} rx {{ rx | to_int }}
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: schema, samples: map[string]string{"a": "host r1\nlim 1 v 5\nport 1 rx 5\nport 2 rx 5\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: tmpl, schema: schema, samples: map[string]string{"a": "host r1\nport 1 rx 5\nport 2 rx 5\n"}})
	wantCount(t, res, "Field 'lim' has 0 entries, fewer than min-elements 1")
}

// #745: literal-key groups sharing a list are counted together, as one
// map, once: no per-results warning, and no group names itself.
func TestGate2CountLiteralKeysShared(t *testing.T) {
	group := func(path, word string) string {
		return `<group name="` + path + `" yang="` + lcSys + `/mport">
` + word + ` {{ rx | to_int }}
</group>
`
	}
	for _, prefix := range []string{"system", "x"} {
		t.Run(prefix, func(t *testing.T) {
			two := group(prefix+".mport.1", "a") + group(prefix+".mport.2", "b")
			res := gate2(t, fixture{template: two, schema: lcSchema, samples: map[string]string{"a": "a 5\nb 6\n"}})
			wantGate2Pass(t, res)
			// One group saved: too few, an error at no line.
			res = gate2(t, fixture{template: two, schema: lcSchema, samples: map[string]string{"a": "a 5\n"}})
			wantCount(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
			for _, f := range res.Failures {
				if strings.Contains(f.Message, "in the results at") {
					t.Fatalf("want no per-results count, got:\n%s", describe(res.Failures))
				}
			}
			four := two + group(prefix+".mport.3", "c") + group(prefix+".mport.4", "d")
			res = gate2(t, fixture{template: four, schema: lcSchema, samples: map[string]string{"a": "a 5\nb 6\nc 7\nd 8\n"}})
			wantCount(t, res, "Field 'mport' has 4 entries, more than max-elements 3")
		})
	}
}

// #746: a literal last segment at the bound list keys the entry whatever
// the segments above it, as a dynamic one does; the count and repeated-key
// checks then apply to those shapes.
func TestGate2LiteralKeyUnderOtherPrefix(t *testing.T) {
	one := `<group name="x.nport.9" yang="` + lcSys + `/nport">
a {{ rx | to_int }}
</group>
`
	res := gate2(t, fixture{template: one, schema: lcSchema, samples: map[string]string{"a": "a 5\n"}})
	wantGate2Pass(t, res)
	// The key the segment gives is checked against the key leaf, at no
	// line.
	bad := strings.Replace(one, "x.nport.9", "x.nport.999", 1)
	res = gate2(t, fixture{template: bad, schema: lcSchema, samples: map[string]string{"a": "a 5\n"}})
	wantOnlyFindingAt(t, res, "x.nport.999", "id", "Field 'id' value is out of range", 0)
	// A record holding another key than the segment.
	diff := `<group name="x.nport.9" yang="` + lcSys + `/nport">
a {{ id | to_int }} {{ rx | to_int }}
</group>
`
	res = gate2(t, fixture{template: diff, schema: lcSchema, samples: map[string]string{"a": "a 8 5\n"}})
	wantGroupFindingAt(t, res, "x.nport.9", "id", "List key 'id' is '8', but the path segment '9' keys this entry in the output", 1)
	res = gate2(t, fixture{template: diff, schema: lcSchema, samples: map[string]string{"a": "a 9 5\n"}})
	wantGate2Pass(t, res)
	// Two segments that are the same key: the repeated key is reported.
	rep := `<group name="x.nport.03" yang="` + lcSys + `/nport">
a {{ rx | to_int }}
</group>
<group name="x.nport.3" yang="` + lcSys + `/nport">
b {{ rx | to_int }}
</group>
`
	res = gate2(t, fixture{template: rep, schema: lcSchema, samples: map[string]string{"a": "a 5\nb 6\n"}})
	wantFindingMsg(t, res, "repeats the key (id) of an earlier entry")
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "is missing") {
			t.Fatalf("want no missing-key finding, got:\n%s", describe(res.Failures))
		}
	}
}

// #748: an unbound record merged at a key a bound dynamic group saved
// makes a list there: the shape is reported, and each merged record's key
// against the path key, at the line that captured it.
func TestGate2MergedAtBoundDynamicKey(t *testing.T) {
	bound := `<group name="system.limits.lim.{{ id }}" yang="` + lcSys + `/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
`
	top := func(child string) string {
		return `<group name="top" yang="` + lcSys + `/limits">
b {{ b | to_int }}
` + child + `
</group>
`
	}
	for _, tc := range []struct {
		name, tmpl, bad, good string
		line                  int
	}{
		{"literal key", bound + top(`<group name="/system.limits.lim.1">
  idx {{ id | to_int }} v {{ v | to_int }}
</group>`), "id 1 v 5\nb 5\n  idx 2 v 7\n", "id 1 v 5\nb 5\n  idx 1 v 7\n", 3},
		{"dynamic key", bound + top(`<group name="/system.limits.lim.{{ x }}">
  idx {{ x }} id {{ id | to_int }} v {{ v | to_int }}
</group>`), "id 1 v 5\nb 5\n  idx 1 id 2 v 7\n", "id 1 v 5\nb 5\n  idx 1 id 1 v 7\n", 3},
		{"unbound first", top(`<group name="/system.limits.lim.1">
  idx {{ id | to_int }} v {{ v | to_int }}
</group>`) + bound, "b 5\n  idx 2 v 7\nid 1 v 5\n", "b 5\n  idx 1 v 7\nid 1 v 5\n", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.tmpl, schema: lcSchema, samples: map[string]string{"a": tc.bad}})
			wantFindingMsg(t, res, "Field 'lim' entry '1' has an array, expected an object")
			wantGroupFindingAt(t, res, "system.limits.lim.{{ id }}", "id", "List key 'id' is '2', but the path segment '1' keys this entry in the output", tc.line)
			// The same key: the shape alone.
			res = gate2(t, fixture{template: tc.tmpl, schema: lcSchema, samples: map[string]string{"a": tc.good}})
			wantFindingMsg(t, res, "Field 'lim' entry '1' has an array, expected an object")
			for _, f := range res.Failures {
				if strings.Contains(f.Message, "List key 'id' is") {
					t.Fatalf("want no key disagreement, got:\n%s", describe(res.Failures))
				}
			}
		})
	}
	// Control: an unbound record at a key of its own is an entry, valid.
	tmpl := bound + top(`<group name="/system.limits.lim.{{ x }}">
  idx {{ x }} v {{ v | to_int }}
</group>`)
	res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "id 1 v 5\nb 5\n  idx 2 v 7\n"}})
	wantGate2Pass(t, res)
	wantNoCount(t, res)
}
