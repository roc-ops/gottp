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

// #750 review 1: a bound "_anonymous_" group's count is not lost. The
// check after the save of "_anonymous_" is a governed place, whose copy
// of the count is dropped as one already reported: the records' copy
// stays.
func TestGate2CountAnonymous(t *testing.T) {
	anon := `<group yang="` + lcSys + `">
host {{ name }}
</group>
`
	res := gate2(t, fixture{template: anon, schema: lcSchema, samples: map[string]string{"a": "host r1\n"}})
	wantCount(t, res, "Field 'mport' has 0 entries, fewer than min-elements 2")
	child := `<group yang="` + lcSys + `">
host {{ name }}
<group name="mport*">
  port {{ id | to_int }}
</group>
</group>
`
	res = gate2(t, fixture{template: child, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n"}})
	wantCount(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
	res = gate2(t, fixture{template: child, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: child, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n  port 3\n  port 4\n"}})
	wantCount(t, res, "Field 'mport' has 4 entries, more than max-elements 3")
	// Next to a named bound system: each node's count.
	both := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
` + strings.Replace(anon, "host", "hx", 1)
	res = gate2(t, fixture{template: both, schema: lcSchema, samples: map[string]string{"a": "host r1\nhx r2\n"}})
	n := 0
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "Field 'mport' has 0 entries") {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("want the count of system and of the anonymous group, got:\n%s", describe(res.Failures))
	}
	wantCount(t, res, "Field 'mport' has 0 entries")
}

// groupMsgs is res's failures from group mentioning msg.
func groupMsgs(res *parser.Gate2Result, group, msg string) []parser.Failure {
	var out []parser.Failure
	for _, f := range groupFailures(res, group) {
		if strings.Contains(f.Message, msg) {
			out = append(out, f)
		}
	}
	return out
}

// #750 review 2: literal-key groups sharing a list: the count is reported
// once, and a finding about an entry is filed under the group whose
// segment keys it, never another.
func TestGate2LiteralKeysSharedBlame(t *testing.T) {
	for _, prefix := range []string{"system", "x"} {
		t.Run(prefix, func(t *testing.T) {
			tmpl := `<group name="` + prefix + `.nport.1" yang="` + lcSys + `/nport">
alpha {{ rx | to_int }}
</group>
<group name="` + prefix + `.nport.2" yang="` + lcSys + `/nport">
beta {{ id | to_int }} {{ rx | to_int }}
</group>
`
			res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "alpha 5\nbeta 2 6\nbeta 2 7\n"}})
			msg := "Field 'nport' entry '2' has an array"
			if len(groupMsgs(res, prefix+".nport.2", msg)) != 1 || len(groupMsgs(res, prefix+".nport.1", msg)) != 0 {
				t.Fatalf("want the shape of entry 2 under group %s.nport.2 alone, got:\n%s", prefix, describe(res.Failures))
			}
			rep := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
<group name="` + prefix + `.nport.9" yang="` + lcSys + `/nport">
a {{ rx | to_int }}
</group>
<group name="` + prefix + `.nport.03" yang="` + lcSys + `/nport">
b {{ rx | to_int }}
</group>
<group name="` + prefix + `.nport.3" yang="` + lcSys + `/nport">
c {{ rx | to_int }}
</group>
`
			res = gate2(t, fixture{template: rep, schema: lcSchema, samples: map[string]string{"a": "host r1\na 5\nb 6\nc 7\n"}})
			msg = "repeats the key (id) of an earlier entry"
			if len(groupMsgs(res, prefix+".nport.3", msg)) != 1 || len(groupMsgs(res, prefix+".nport.9", msg)) != 0 || len(groupMsgs(res, prefix+".nport.03", msg)) != 0 {
				t.Fatalf("want the repeated key under group %s.nport.3 alone, got:\n%s", prefix, describe(res.Failures))
			}
			// The count of the shared map: once.
			cnt := `<group name="` + prefix + `.mport.1" yang="` + lcSys + `/mport">
a {{ rx | to_int }}
</group>
<group name="` + prefix + `.mport.2" yang="` + lcSys + `/mport">
b {{ rx | to_int }}
</group>
<group name="` + prefix + `.mport.3" yang="` + lcSys + `/mport">
c {{ rx | to_int }}
</group>
<group name="` + prefix + `.mport.4" yang="` + lcSys + `/mport">
d {{ rx | to_int }}
</group>
`
			res = gate2(t, fixture{template: cnt, schema: lcSchema, samples: map[string]string{"a": "a 5\nb 6\nc 7\nd 8\n"}})
			n := 0
			for _, f := range res.Failures {
				if strings.Contains(f.Message, "4 entries, more than max-elements 3") {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("want the count once, got:\n%s", describe(res.Failures))
			}
		})
	}
}

// #750 review 3: a merged record's key disagreement names the group that
// saved the record, as the same disagreement without a merge does.
func TestGate2MergedKeyNamesSaver(t *testing.T) {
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
	dyn := `<group name="/system.limits.lim.{{ x }}">
  idx {{ x }} id {{ id | to_int }} v {{ v | to_int }}
</group>`
	note := "; at 'system.limits.lim.1' in the output of input 'Default_Input', saved by group '/system.limits.lim.{{ x }}' (unbound)"
	for _, tc := range []struct {
		name, tmpl, sample string
		lines              []int
		ids                []string
	}{
		{"one", bound + top(dyn), "id 1 v 5\nb 5\n  idx 1 id 2 v 7\n", []int{3}, []string{"2"}},
		{"several", bound + top(dyn), "id 1 v 5\nb 5\n  idx 1 id 2 v 7\n  idx 1 id 3 v 8\n", []int{3, 4}, []string{"2", "3"}},
		{"unbound first", top(dyn) + bound, "b 5\n  idx 1 id 2 v 7\nid 1 v 5\n", []int{2}, []string{"2"}},
		{"key on its own line", bound + top(`<group name="/system.limits.lim.{{ x }}">
  idx {{ x }} v {{ v | to_int }}
  kid {{ id | to_int }}
</group>`), "id 1 v 5\nb 5\n  idx 1 v 7\n  kid 2\n", []int{4}, []string{"2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.tmpl, schema: lcSchema, samples: map[string]string{"a": tc.sample}})
			for i, id := range tc.ids {
				wantGroupFindingAt(t, res, "system.limits.lim.{{ id }}", "id", "List key 'id' is '"+id+"', but the path segment '1' keys this entry in the output"+note, tc.lines[i])
			}
		})
	}
}

// #750 review 4: a literal unbound key at a bound list's key is that
// list's entry: checked (its values too), with no can't-be-checked
// warning.
func TestGate2UnboundLiteralKeyChecked(t *testing.T) {
	tmpl := func(key string) string {
		return `<group name="system.limits.lim.{{ id }}" yang="` + lcSys + `/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="top" yang="` + lcSys + `/limits">
b {{ b | to_int }}
<group name="/system.limits.lim.` + key + `">
  idx {{ id | to_int }} v {{ v | to_int }}
</group>
</group>
`
	}
	noUnchecked := func(res *parser.Gate2Result) {
		t.Helper()
		for _, f := range res.Failures {
			if strings.Contains(f.Message, "can't be checked") {
				t.Fatalf("want no can't-be-checked warning, got:\n%s", describe(res.Failures))
			}
		}
	}
	res := gate2(t, fixture{template: tmpl("1"), schema: lcSchema, samples: map[string]string{"a": "id 1 v 5\nb 5\n  idx 2 v 7\n"}})
	noUnchecked(res)
	wantFindingMsg(t, res, "List key 'id' is '2', but the path segment '1' keys this entry")
	res = gate2(t, fixture{template: tmpl("7"), schema: lcSchema, samples: map[string]string{"a": "id 1 v 5\nb 5\n  idx 7 v 9\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: tmpl("7"), schema: lcSchema, samples: map[string]string{"a": "id 1 v 5\nb 5\n  idx 7 v 99999\n"}})
	noUnchecked(res)
	wantGroupFindingAt(t, res, "system.limits.lim.{{ id }}", "v", "Field 'v' value is out of range", 3)
}

// #750 round 2, item 2: a group named "_" bound to system merges into the
// output itself: its lists are counted there, after every group has
// saved, never as the records held them. Item 4: system._ reports each
// count once.
func TestGate2CountNullPath(t *testing.T) {
	child := `<group name="_" yang="` + lcSys + `">
host {{ name }}
<group name="mport*">
  port {{ id | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: child, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n"}})
	wantCount(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "0 entries") {
			t.Fatalf("want no false 0-entries count, got:\n%s", describe(res.Failures))
		}
	}
	res = gate2(t, fixture{template: child, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n"}})
	wantGate2Pass(t, res)
	top := `<group name="_" yang="` + lcSys + `">
host {{ name }}
</group>
<group name="mport*" yang="` + lcSys + `/mport">
port {{ id | to_int }}
</group>
`
	res = gate2(t, fixture{template: top, schema: lcSchema, samples: map[string]string{"a": "host r1\nport 1\nport 2\n"}})
	wantGate2Pass(t, res)
	res = gate2(t, fixture{template: top, schema: lcSchema, samples: map[string]string{"a": "host r1\n"}})
	wantCount(t, res, "Field 'mport' has 0 entries, fewer than min-elements 2")
	sys := `<group name="system._" yang="` + lcSys + `">
host {{ name }}
</group>
`
	res = gate2(t, fixture{template: sys, schema: lcSchema, samples: map[string]string{"a": "host r1\n"}})
	n := 0
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "Field 'mport' has 0 entries") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want the count once, got:\n%s", describe(res.Failures))
	}
}

// #750 round 3, item 1: only a single '_' merges its records into the
// results map, which is then counted. "_._" and "_._._" put them under a
// '_' key there: the shape is reported, and the results map isn't
// counted as the node. "_.system" is judged as before.
func TestGate2CountNullPathNested(t *testing.T) {
	mk := func(path string) string {
		return `<group name="` + path + `" yang="` + lcSys + `">
host {{ name }}
<group name="mport*">
  port {{ id | to_int }}
</group>
</group>
`
	}
	for _, path := range []string{"_._", "_._._"} {
		t.Run(path, func(t *testing.T) {
			for _, in := range []string{"host r1\n  port 1\n  port 2\n", "host r1\n  port 1\n"} {
				res := gate2(t, fixture{template: mk(path), schema: lcSchema, samples: map[string]string{"a": in}})
				wantFindingMsg(t, res, "The records of group '"+path+"' are not at the top of the output")
				for _, f := range res.Failures {
					if strings.Contains(f.Message, "0 entries") {
						t.Fatalf("want no count of the results map, got:\n%s", describe(res.Failures))
					}
				}
			}
		})
	}
	res := gate2(t, fixture{template: mk("_.system"), schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n"}})
	wantGate2Pass(t, res)
}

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

// PR #776 review: the entry-count group's issues in other forms, through
// gate 2.

// Review 1: entry 9's shape is filed under system.mport.9* only, the
// group that saved it.
func TestGate2StarKeyEntryOnlyUnderSaver(t *testing.T) {
	tmpl := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
<group name="system.mport.{{ id }}" yang="` + lcSys + `/mport">
port {{ id | to_int }} a
</group>
<group name="system.mport.9*" yang="` + lcSys + `/mport">
port {{ id | to_int }} b
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\nport 1 a\nport 9 b\n"}})
	n := 0
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "entry '9' has an array") {
			n++
			if !strings.Contains(f.Message, "group 'system.mport.9*'") {
				t.Fatalf("want entry 9's shape under system.mport.9* only, got:\n%s", describe(res.Failures))
			}
		}
	}
	if n != 1 {
		t.Fatalf("want entry 9's shape once, got:\n%s", describe(res.Failures))
	}
	wantNoCount(t, res)
	// Review 5: four objects beside the array are certainly too many.
	res = gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\nport 1 a\nport 2 a\nport 3 a\nport 4 a\nport 9 b\n"}})
	wantCount(t, res, "Field 'mport' has at least 4 entries, more than max-elements 3")
}

// Review 3: unbound mport.1* / mport.2* children of a bound system.
func TestGate2StarKeyUnboundChildren(t *testing.T) {
	tmpl := `<group name="system" yang="` + lcSys + `">
host {{ name }}
<group name="mport.1*">
  port {{ id | to_int }} a
</group>
<group name="mport.2*">
  port {{ id | to_int }} b
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1 a\n  port 2 b\n"}})
	wantNoCount(t, res)
	wantFindingMsg(t, res, "Field 'mport' entry '1' has an array, expected an object")
	wantFindingMsg(t, res, "saved by group 'mport.2*' (unbound)")
}

// Reviews 2 and 4: '_' paths with a bound child pass on valid input, and
// keep only the true count otherwise.
func TestGate2CountNullBoundChild(t *testing.T) {
	for _, path := range []string{"system._", "system._._", "system._._._"} {
		t.Run(path, func(t *testing.T) {
			tmpl := `<group name="` + path + `" yang="` + lcSys + `">
host {{ name }}
<group name="mport*" yang="` + lcSys + `/mport">
  port {{ id | to_int }}
</group>
</group>
`
			res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n"}})
			wantNoCount(t, res)
			res = gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n"}})
			wantOneCountError(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
			res = gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n  port 3\n  port 4\n"}})
			wantOneCountError(t, res, "Field 'mport' has 4 entries, more than max-elements 3")
		})
	}
}

// PR #776 final review, through gate 2. (An unbound top group, final
// review 3, is rejected by gate 2 before it parses: test/
// TestYANGStarKeyUnboundTop776 covers it.)

func TestGate2StarKeysFinal(t *testing.T) {
	sys := `<group name="system" yang="` + lcSys + `">
host {{ name }}
`
	dyn := `<group name="system.mport.{{ id }}" yang="` + lcSys + `/mport">
port {{ id | to_int }} a
</group>
`
	t.Run("two star groups", func(t *testing.T) {
		tmpl := sys + "</group>\n" + dyn + `<group name="system.mport.9*" yang="` + lcSys + `/mport">
port {{ id | to_int }} b
</group>
<group name="system.mport.8*" yang="` + lcSys + `/mport">
port {{ id | to_int }} c
</group>
`
		res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\nport 1 a\nport 8 c\nport 9 b\n"}})
		for _, f := range res.Failures {
			if strings.Contains(f.Message, "has an array") && strings.Contains(f.Message, "group 'system.mport.{{ id }}'") {
				t.Fatalf("want no entry finding under system.mport.{{ id }}, got:\n%s", describe(res.Failures))
			}
		}
		wantNoCount(t, res)
	})
	t.Run("unbound child beside a bound sibling", func(t *testing.T) {
		tmpl := sys + `<group name="mport.1*">
  port {{ id | to_int }} a
</group>
<group name="mport.{{ id }}" yang="` + lcSys + `/mport">
  port {{ id | to_int }} b
</group>
</group>
`
		res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host r1\n  port 1 a\n  port 2 b\n"}})
		if len(groupMsgs(res, "system", "entry '1' has an array")) != 1 || len(groupMsgs(res, "mport.{{ id }}", "entry '1' has an array")) != 0 {
			t.Fatalf("want entry 1's shape under system only, got:\n%s", describe(res.Failures))
		}
		wantNoCount(t, res)
	})
}

func TestGate2CountNullEmptyStart(t *testing.T) {
	tmpl := `<group name="system._._._" yang="` + lcSys + `">
host {{ _start_ }}
  name {{ name }}
<group name="mport*" yang="` + lcSys + `/mport">
  port {{ id | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host\n  port 1\n  port 2\n"}})
	wantNoCount(t, res)
	res = gate2(t, fixture{template: tmpl, schema: lcSchema, samples: map[string]string{"a": "host\n  port 1\n"}})
	wantOneCountError(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
}

// #777: the count follow-ups of #776 through gate 2. lc777Schema is
// lcSchema with a container pair holding a list with two keys.

const lc777Schema = `module example-os-1-2-3-a-show-interfaces-brief {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container system {
    config false;
    leaf name { type string; }
    list mport { key id; min-elements 2; max-elements 3; leaf id { type uint8; } leaf rx { type int16; } }
  }
  container other { config false; leaf name { type string; } }
  container pair {
    config false;
    leaf name { type string; }
    list two { key "a c"; min-elements 2; max-elements 3;
      leaf a { type uint8; } leaf c { type string { pattern '[a-z].*'; } } leaf rx { type int16; } }
  }
}
`

const (
	lcPair  = shapeMod + ":pair"
	lcOther = shapeMod + ":other"
)

// Item 1: unbound two.1.x* children of a bound pair, and a top
// pair.two.1.x* beside a bound pair.two.{{ a }}.{{ c }}.
func TestGate2TwoKeyStar777(t *testing.T) {
	children := `<group name="pair" yang="` + lcPair + `">
host {{ name }}
<group name="two.1.x*">
  port {{ rx | to_int }} a
</group>
<group name="two.1.y*">
  port {{ rx | to_int }} b
</group>
</group>
`
	res := gate2(t, fixture{template: children, schema: lc777Schema, samples: map[string]string{"a": "host r1\n  port 1 a\n  port 2 b\n"}})
	wantNoCount(t, res)
	wantFindingMsg(t, res, "Field 'two' entry '1.x' has an array, expected an object")
	wantFindingMsg(t, res, "saved by group 'two.1.y*' (unbound)")
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "is missing") || strings.Contains(f.Message, "Field '1' not defined") {
			t.Fatalf("want the map read as two's entries, got:\n%s", describe(res.Failures))
		}
	}
	// An absolute child of a bound group passes gate 2's binding rule,
	// and is placed as a top group is.
	beside := `<group name="pair" yang="` + lcPair + `">
host {{ name }}
</group>
<group name="other" yang="` + lcOther + `">
sys {{ name }}
<group name="/pair.two.1.x*">
b {{ rx | to_int }}
</group>
</group>
<group name="pair.two.{{ a }}.{{ c }}" yang="` + lcPair + `/two">
d {{ a | to_int }} {{ c }} {{ rx | to_int }}
</group>
`
	res = gate2(t, fixture{template: beside, schema: lc777Schema, samples: map[string]string{"a": "host r1\nsys s1\nb 5\nd 2 y 5\n"}})
	wantNoCount(t, res)
	wantFindingMsg(t, res, "saved by group '/pair.two.1.x*' (unbound)")
	res = gate2(t, fixture{template: beside, schema: lc777Schema, samples: map[string]string{"a": "host r1\nsys s1\nb 5\nd 2 y 5\nd 3 y 5\nd 4 y 5\nd 5 y 5\n"}})
	wantCount(t, res, "Field 'two' has at least 4 entries, more than max-elements 3")
}

// Item 2: an unbound /system.mport.9* beside a bound system holding a
// bound mport.{{ id }}, and /system.mport.1 / .2 below a bound system
// (absolute children of a bound other, placed as top groups are).
func TestGate2UnboundStarElsewhere777(t *testing.T) {
	children := `<group name="system" yang="` + lcSys + `">
host {{ name }}
<group name="mport.{{ id }}" yang="` + lcSys + `/mport">
d {{ id | to_int }} {{ rx | to_int }}
</group>
</group>
<group name="other" yang="` + lcOther + `">
pair {{ name }}
<group name="/system.mport.9*">
b {{ id | to_int }} {{ rx | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: children, schema: lc777Schema, samples: map[string]string{"a": "host r1\nd 1 5\npair p1\nb 9 5\n"}})
	wantNoCount(t, res)
	wantFindingMsg(t, res, "Field 'mport' entry '9' has an array, expected an object; saved by group '/system.mport.9*' (unbound)")
	res = gate2(t, fixture{template: children, schema: lc777Schema, samples: map[string]string{"a": "host r1\nd 1 5\nd 2 5\nd 3 5\nd 4 5\npair p1\nb 9 5\n"}})
	wantCount(t, res, "Field 'mport' has at least 4 entries, more than max-elements 3")
	below := `<group name="system" yang="` + lcSys + `">
host {{ name }}
</group>
<group name="other" yang="` + lcOther + `">
pair {{ name }}
<group name="/system.mport.1">
b {{ id | to_int }} {{ rx | to_int }}
</group>
<group name="/system.mport.2">
c {{ id | to_int }} {{ rx | to_int }}
</group>
</group>
`
	res = gate2(t, fixture{template: below, schema: lc777Schema, samples: map[string]string{"a": "host r1\npair p1\nb 1 5\nc 2 5\n"}})
	if !res.Passed {
		t.Fatalf("want valid output to pass, got:\n%s", describe(res.Failures))
	}
	res = gate2(t, fixture{template: below, schema: lc777Schema, samples: map[string]string{"a": "host r1\npair p1\nb 1 5\n"}})
	wantOneCountError(t, res, "Field 'mport' has 1 entry, fewer than min-elements 2")
}

// Items 3 and 4: a key repeated across two groups' records merged under
// '_', and the '_' keys of system._._._ told once.
func TestGate2NullRecords777(t *testing.T) {
	two := `<group name="system._._" yang="` + lcSys + `">
host {{ name }}
<group name="mport*">
  port {{ id | to_int }}
</group>
</group>
<group name="system._._" yang="` + lcSys + `">
hx {{ _start_ }}
<group name="mport*">
  pp {{ id | to_int }}
</group>
</group>
`
	res := gate2(t, fixture{template: two, schema: lc777Schema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\nhx\n  pp 1\n"}})
	n := 0
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "repeats the key (id)") {
			n++
			if f.Validation == nil || f.Validation.Line != 5 || !strings.Contains(f.Message, "saved by group 'mport*' (unbound) of group 'system._._'") {
				t.Fatalf("want the repeat at line 5, naming its group, got:\n%s", describe(res.Failures))
			}
		}
	}
	if n != 1 {
		t.Fatalf("want the repeated key once, got:\n%s", describe(res.Failures))
	}
	nested := `<group name="system._._._" yang="` + lcSys + `">
host {{ name }}
<group name="mport*">
  port {{ id | to_int }}
</group>
</group>
`
	res = gate2(t, fixture{template: nested, schema: lc777Schema, samples: map[string]string{"a": "host r1\n  port 1\n  port 2\n"}})
	n = 0
	for _, f := range res.Failures {
		if strings.Contains(f.Message, "Field '_' not defined") {
			n++
			if f.Validation != nil && f.Validation.Line != 0 {
				t.Fatalf("want the '_' keys at no line, got:\n%s", describe(res.Failures))
			}
		}
	}
	if n != 1 {
		t.Fatalf("want the '_' keys told once, got:\n%s", describe(res.Failures))
	}
}
