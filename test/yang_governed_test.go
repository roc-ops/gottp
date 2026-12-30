package test

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

// #734: gate 2 checks every place in the output the bound schema governs,
// whichever group saved there: the output at a bound group's path, as the
// node its yang= names, whether or not a bound group saved there.

const govBound = `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
</group>
`

// Case 1: a place only unbound groups saved to.
func TestYANGGovernedUnboundPlace(t *testing.T) {
	unbound := govBound + `<group name="system.limits">
bx {{ b | to_int }}
</group>`
	t.Run("the bound group saved nothing", func(t *testing.T) {
		wantAfter(t, unbound, "bx 99999\n",
			"E system.limits b "+afterOut+"; at 'system.limits' in the output of input 'Default_Input', saved by group 'system.limits' (unbound) @Default_Input:1")
	})
	t.Run("valid", func(t *testing.T) {
		wantAfter(t, unbound, "bx 7\n")
	})
	parent := govBound + `<group name="system">
name {{ name }}
<group name="limits">
bx {{ b | to_int }}
</group>
</group>`
	t.Run("an unbound parent turns the place's parent into a list", func(t *testing.T) {
		// {"system": [{"limits": {"b": 5}}, {"limits": {"b": 99999}, "name": "r1"}]}
		wantAfter(t, parent, "b 5\nname r1\nbx 99999\n",
			"E system.limits b "+afterOut+"; at 'system[1].limits' in the output of input 'Default_Input', saved by group 'limits' (unbound) @Default_Input:3",
			"W system.limits  "+govShape+" @:0")
	})
	t.Run("the same shape with valid values: only the shape", func(t *testing.T) {
		wantAfter(t, parent, "b 5\nname r1\nbx 7\n", "W system.limits  "+govShape+" @:0")
	})
	t.Run("valid: the parent stays one dict", func(t *testing.T) {
		wantAfter(t, govBound+`<group name="system">
name {{ name }}
<group name="limits">
bx {{ b | to_int }}
</group>
</group>`, "name r1\nbx 7\n")
	})
}

const govShape = "'system' in the output of input 'Default_Input' is a list of 2 entries, where the YANG node 'system' is a container; the bound node 'limits' is checked in each entry; saved there by group 'system' (unbound)"

// Case 2: a '_' in the middle of a path. The bound group's own place
// isn't noted (#721), so a value an unbound group wrote there later was
// silent.
func TestYANGGovernedMidNullPath(t *testing.T) {
	mid := `<group name="system._.limits" yang="am:system/limits">
b {{ b | to_int }}
</group>
<group name="system.limits._">
bx {{ b | to_int }}
</group>`
	t.Run("an unbound group changes a value", func(t *testing.T) {
		// {"system": {"_": {"limits": {}}, "limits": {"b": 99999}}}
		wantAfter(t, mid, "b 5\nbx 99999\n",
			"E system._.limits b "+afterOut+"; at 'system.limits' in the output of input 'Default_Input', saved by group 'system.limits._' (unbound) @Default_Input:2")
	})
	t.Run("valid", func(t *testing.T) {
		wantAfter(t, mid, "b 5\nbx 7\n")
	})
	t.Run("the bound group's own bad value: once", func(t *testing.T) {
		wantAfter(t, mid, "b 99999\n", "E system._.limits b "+afterOut+" in item 0 @Default_Input:1")
	})
}

// Case 3: "_anonymous_" places.
func TestYANGGovernedAnonymous(t *testing.T) {
	tpl := `<group yang="am:system/limits">
b {{ b | to_int }}
</group>
<group>
bx {{ b | to_int }}
</group>`
	t.Run("another anonymous group's record", func(t *testing.T) {
		wantAfter(t, tpl, "b 5\nbx 99999\n",
			"E  b "+afterOut+"; at '_anonymous_' in the output of input 'Default_Input', saved by an unnamed group (unbound) @Default_Input:2")
	})
	t.Run("valid", func(t *testing.T) {
		wantAfter(t, tpl, "b 5\nbx 7\n")
	})
}

// Case 4: a second input (per_input) with no bound save.
func TestYANGGovernedSecondInput(t *testing.T) {
	tpl := govBound + `<group name="system.limits">
bx {{ b | to_int }}
</group>`
	t.Run("the second input", func(t *testing.T) {
		wantAfterIn(t, tpl, gottp.Inputs{"In1": "b 5\n", "In2": "bx 99999\n"},
			"E system.limits b "+afterOut+"; at 'system.limits' in the output of input 'In2', saved by group 'system.limits' (unbound) @In2:1")
	})
	t.Run("valid", func(t *testing.T) {
		wantAfterIn(t, tpl, gottp.Inputs{"In1": "b 5\n", "In2": "bx 7\n"})
	})
	t.Run("a stray '_' key an unbound group left there", func(t *testing.T) {
		// {"system": {"limits": {"_": {}, "b": 7}}}: the key is in the
		// output, where the schema has no '_'.
		wantAfterIn(t, govBound+`<group name="system.limits._">
bx {{ b | to_int }}
</group>`, gottp.Inputs{"In1": "b 5\n", "In2": "bx 7\n"},
			"W system.limits _ Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group 'system.limits._', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema; at 'system.limits' in the output of input 'In2' @:0")
	})
}

// The walk to the governed places is linear in the output: an unbound
// parent's N records, each with a child at the bound path.
func TestYANGGovernedScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	ct, err := gottp.CompileTemplate(govBound + `<group name="system">
name {{ name }}
<group name="limits">
bx {{ b | to_int }}
</group>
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
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"am": afterMod}}}
	measure := func(rows, runs int) time.Duration {
		var sb strings.Builder
		sb.WriteString("b 5\n")
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, "name r%d\nbx 99999\n", i)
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
				if n := len(res.ValidationResults["system.limits"].Errors); n != rows {
					t.Fatalf("want %d findings, got %d", rows, n)
				}
			}
		}
		return best
	}
	ratio, small, large := bestScalingRatio(t, maxSlowdown, func() (time.Duration, time.Duration) {
		l := measure(largeRows, 2)
		return measure(smallRows, 3), l
	})
	t.Logf("%d rows: %v; %d rows: %v; ratio %.1fx (linear would be %dx)", smallRows, small, largeRows, large, ratio, largeRows/smallRows)
	if ratio > maxSlowdown {
		t.Errorf("governed places scaling regressed: %dx more records cost %.1fx more time (limit %.0fx)", largeRows/smallRows, ratio, maxSlowdown)
	}
	if large > maxLarge {
		t.Errorf("%d records took %v, more than %v", largeRows, large, maxLarge)
	}
}

// #742 review: a record a group bound to another node saved is that
// group's, at a governed place; an unbound record where the node can't
// be told gets one warning.
func TestYANGGovernedOtherNodes(t *testing.T) {
	anon := `<group yang="am:system/limits">
b {{ b | to_int }}
</group>
<group yang="am:system/wide">
c {{ c }}
</group>`
	t.Run("anonymous groups bound to two nodes: valid", func(t *testing.T) {
		wantAfter(t, anon, "b 5\nc hello\n")
	})
	t.Run("anonymous groups bound to two nodes: each its own", func(t *testing.T) {
		wantAfter(t, anon, "b 99999\nc hello\n", "E  b "+afterOut+" in item 0 @Default_Input:1")
	})
	t.Run("an unbound anonymous record beside them", func(t *testing.T) {
		wantAfter(t, anon+`<group>
bx {{ b | to_int }}
</group>`, "b 5\nc hello\nbx 7\n",
			"W   '_anonymous_' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by an unnamed group (unbound), is: 'am:system/limits' (the node of an unnamed group) or 'am:system/wide' (the node of an unnamed group); bind the group that saved it, or give it a path of its own @:0")
	})
	dyn := `<group name="system.{{ name }}" yang="am:system/limits">
n {{ name }} b {{ b | to_int }}
</group>
<group name="system.wide"%s>
c {{ c }}
</group>`
	t.Run("a dynamic key another bound group's path names: valid", func(t *testing.T) {
		wantAfter(t, fmt.Sprintf(dyn, ` yang="am:system/wide"`), "n x b 5\nc hello\n")
	})
	t.Run("a dynamic key an unbound group's path names", func(t *testing.T) {
		// A key the dynamic group didn't save is judged by the schema
		// under its parent: 'wide' as am:system/wide, valid (#749).
		wantAfter(t, fmt.Sprintf(dyn, ""), "n x b 5\nc hello\n")
	})
}

// #742 re-review F1: a governed place at a dynamic list-key segment is an
// entry keyed by the key the path holds, as the bound group's own checks
// read its records: the key is checked as the key leaf (its type too),
// not reported missing.
func TestYANGGovernedDynamicListKey(t *testing.T) {
	tpl := `<group name="system.limits.lim.{{ id }}" yang="am:system/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="system.limits.lim.{{ id }}">
idx {{ id | to_int }} v {{ v | to_int }}
</group>`
	const at = "; at 'system.limits.lim.%s' in the output of input 'Default_Input', saved by group 'system.limits.lim.{{ id }}' (unbound)"
	t.Run("valid, beside a bound entry", func(t *testing.T) {
		wantAfter(t, tpl, "id 1 v 5\nidx 2 v 7\n")
	})
	t.Run("valid, the unbound group's alone", func(t *testing.T) {
		wantAfter(t, tpl, "idx 2 v 7\n")
	})
	t.Run("a bad value", func(t *testing.T) {
		wantAfter(t, tpl, "idx 2 v 99999\n", "E system.limits.lim.{{ id }} v Field 'v' value is out of range"+fmt.Sprintf(at, "2")+" @Default_Input:1")
	})
	t.Run("a bad key", func(t *testing.T) {
		wantAfter(t, tpl, "idx 999 v 7\n", "E system.limits.lim.{{ id }} id Field 'id' value is out of range"+fmt.Sprintf(at, "999")+" @Default_Input:1")
	})
}

// #742 re-review F2: a dynamic segment's key that a path of a group bound
// to another node only goes through is not that group's place: its
// checks cover what is below, not the value there.
func TestYANGGovernedDynamicPassThrough(t *testing.T) {
	tpl := `<group name="system.{{ name }}" yang="am:system/limits">
n {{ name }} b {{ b | to_int }}
</group>
<group name="system.wide.lim*" yang="am:system/wide/lim">
v {{ v | to_int }}
</group>
<group name="system.{{ k }}">
k {{ k }} bx {{ b | to_int }}
</group>`
	t.Run("the key another bound path goes through", func(t *testing.T) {
		// The keys the dynamic group didn't save are judged by the
		// schema under 'system' (#749): 'wide' as am:system/wide, which
		// has no 'b'; 'y', which 'system' doesn't define.
		wantAfter(t, tpl, "n x b 5\nk wide bx 99999\nk y bx 99999\n",
			"W system.{{ name }} b Field 'b' not defined in YANG schema; at 'system.wide' in the output of input 'Default_Input', saved by group 'system.{{ k }}' (unbound) @Default_Input:2",
			"W system.{{ name }} y Field 'y' not defined in YANG schema; at 'system.y' in the output of input 'Default_Input', saved by group 'system.{{ k }}' (unbound) @:0")
	})
	t.Run("a key the parent doesn't define, without it", func(t *testing.T) {
		wantAfter(t, tpl, "n x b 5\nk y bx 7\n",
			"W system.{{ name }} y Field 'y' not defined in YANG schema; at 'system.y' in the output of input 'Default_Input', saved by group 'system.{{ k }}' (unbound) @:0")
	})
	t.Run("valid", func(t *testing.T) {
		wantAfter(t, tpl, "n x b 5\nk limits bx 7\n")
	})
}

// #742 re-review F3: a dict no group saved (a deeper path made it on its
// way) is "the value there", not a record.
func TestYANGGovernedUnsavedValueWording(t *testing.T) {
	wantAfter(t, `<group name="system.{{ name }}" yang="am:system/limits">
n {{ name }} b {{ b | to_int }}
</group>
<group name="system.wide.x">
c {{ c }}
</group>`, "n x b 5\nc hello\n",
		"W system.{{ name }} x Field 'x' not defined in YANG schema; at 'system.wide' in the output of input 'Default_Input' @:0")
	// 'wide', a key the dynamic group didn't save, is judged as
	// am:system/wide (#749); the wording of "the value there" is pinned
	// by the '_anonymous_' rows.
}

// #742 round 3, A: a bound group's path through a dynamic segment's key
// names the node there (its aligned node): with no unbound group there,
// the key is that group's (checked below it), or, when it names the
// dynamic group's own node, checked as it.
func TestYANGGovernedBoundPassThrough(t *testing.T) {
	limits := `<group name="system.{{ name }}" yang="am:system/limits">
n {{ name }} b {{ b | to_int }}
</group>
`
	t.Run("another node's path through it: valid", func(t *testing.T) {
		tpl := limits + `<group name="system.wide.lim*" yang="am:system/wide/lim">
v {{ v | to_int }}
</group>`
		wantAfter(t, tpl, "n x b 5\nv 3\n")
		wantAfter(t, tpl, "v 3\n")
	})
	same := limits + `<group name="system.limits.lim*" yang="am:system/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>`
	t.Run("the same node's path through it: valid", func(t *testing.T) {
		wantAfter(t, same, "n x b 5\nid 1 v 3\n")
		wantAfter(t, same, "id 1 v 3\n")
	})
	t.Run("an unbound group's path there too: judged by the schema", func(t *testing.T) {
		// 'limits', which the dynamic group didn't save here, is judged
		// by the schema under 'system': am:system/limits (#749).
		wantAfter(t, same+`
<group name="system.limits._">
bx {{ b | to_int }}
</group>`, "id 1 v 3\nbx 99999\n",
			"E system.{{ name }} b Field 'b' value is out of range; at 'system.limits' in the output of input 'Default_Input', saved by group 'system.limits._' (unbound) @Default_Input:2")
	})
}

// #742 round 3, B and D: at a dynamic list-key segment the key the path
// holds is checked as the key leaf, and an entry that holds the key leaf
// with another value is reported; the same value read as the leaf's type
// ("03" and 3) agrees.
func TestYANGGovernedHeldListKey(t *testing.T) {
	tpl := `<group name="system.limits.lim.{{ id }}" yang="am:system/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="system.limits.lim.{{ x }}">
idx {{ x }} id {{ id | to_int }} v {{ v | to_int }}
</group>`
	const by = " in the output of input 'Default_Input', saved by group 'system.limits.lim.{{ x }}' (unbound)"
	t.Run("agrees", func(t *testing.T) {
		wantAfter(t, tpl, "id 1 v 5\nidx 3 id 3 v 7\n")
	})
	t.Run("agrees as the leaf's type", func(t *testing.T) {
		wantAfter(t, tpl, "id 1 v 5\nidx 03 id 3 v 7\n")
	})
	t.Run("disagrees", func(t *testing.T) {
		wantAfter(t, tpl, "id 1 v 5\nidx 2 id 3 v 7\n",
			"E system.limits.lim.{{ id }} id List key 'id' is '3', but the path segment '2' keys this entry in the output; at 'system.limits.lim.2'"+by+" @Default_Input:2")
	})
	t.Run("an out-of-range key: the key's finding, at its line", func(t *testing.T) {
		// The key isn't a valid id: reported as such, not also as a
		// disagreement with the id the entry holds.
		wantAfter(t, tpl, "id 1 v 5\nidx 300 id 3 v 7\n",
			"E system.limits.lim.{{ id }} id Field 'id' value is out of range; at 'system.limits.lim.300'"+by+" @Default_Input:2")
	})
}

// #742 round 4, F1: an entry that holds its key leaf is checked with the
// value it holds (its type and range), the path key on its own.
func TestYANGGovernedHeldKeyType(t *testing.T) {
	tpl := `<group name="system.limits.lim.{{ id }}" yang="am:system/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="system.limits.lim.{{ x }}">
idx {{ x }} id {{ id }} v {{ v | to_int }}
</group>`
	const by = "; at 'system.limits.lim.%s' in the output of input 'Default_Input', saved by group 'system.limits.lim.{{ x }}' (unbound) @Default_Input:2"
	for _, tc := range []struct{ name, x, id string }{{"a string", "3", "3"}, {"a string, key 03", "03", "3"}, {"a string with a sign", "3", "+3"}} {
		t.Run(tc.name, func(t *testing.T) {
			wantAfter(t, tpl, "id 1 v 5\nidx "+tc.x+" id "+tc.id+" v 7\n",
				"E system.limits.lim.{{ id }} id Field 'id' has invalid type string, expected uint8"+fmt.Sprintf(by, tc.x))
		})
	}
	t.Run("an int held where the key leaf is a string", func(t *testing.T) {
		wantAfter(t, `<group name="system.sk.e.{{ s }}" yang="am:system/sk/e">
s {{ s }} v {{ v | to_int }}
</group>
<group name="system.sk.e.{{ x }}">
x {{ x }} s {{ s | to_int }}
</group>`, "s a v 1\nx 3 s 3\n",
			"E system.sk.e.{{ s }} s Field 's' has invalid type int64, expected string; at 'system.sk.e.3' in the output of input 'Default_Input', saved by group 'system.sk.e.{{ x }}' (unbound) @Default_Input:2")
	})
}

// #742 round 4, F2: a dict that holds more than the bound paths through
// it put there is checked, or, where its node can't be told, reported:
// never left to a bound group that checks only what is below it.
func TestYANGGovernedPassThroughExtraKeys(t *testing.T) {
	base := `<group name="system.{{ name }}" yang="am:system/limits">
n {{ name }} b {{ b | to_int }}
</group>
<group name="system.wide.lim*" yang="am:system/wide/lim">
v {{ v | to_int }}
</group>
`
	// 'wide', a key the dynamic group didn't save, is judged as
	// am:system/wide (#749): its leaf 'c' holds a record.
	const cRec = "E system.{{ name }} c Field 'c' has invalid type map[string]interface {}, expected string; at 'system.wide' in the output of input 'Default_Input'"
	dyn := base + `<group name="system.{{ k }}.c">
k {{ k }} cc {{ c }}
</group>`
	t.Run("an unbound dynamic path's key there", func(t *testing.T) {
		wantAfter(t, dyn, "n x b 5\nv 3\nk wide cc hello\n", cRec+", saved by group 'system.{{ k }}.c' (unbound) @:0")
	})
	t.Run("the same without the bound entries", func(t *testing.T) {
		wantAfter(t, dyn, "n x b 5\nk wide cc hello\n", cRec+" @:0")
	})
	t.Run("an unbound path with a dynamic first segment", func(t *testing.T) {
		wantAfter(t, base+`<group name="{{ t }}.wide.c">
t {{ t }} cc {{ c }}
</group>`, "n x b 5\nv 3\nt system cc hello\n", cRec+", saved by group '{{ t }}.wide.c' (unbound) @:0")
	})
}

// #742 round 4, F3: an unbound path through the key that saved nothing
// in this output makes nothing uncertain.
func TestYANGGovernedUnmatchedUnboundPath(t *testing.T) {
	wantAfter(t, `<group name="system.{{ name }}" yang="am:system/limits">
n {{ name }} b {{ b | to_int }}
</group>
<group name="system.wide.lim*" yang="am:system/wide/lim">
v {{ v | to_int }}
</group>
<group name="system.wide.foo">
foo {{ foo }}
</group>`, "n x b 5\nv 3\n")
}

// #742 round 5, G1: a literal key an unbound child's path makes under a
// bound group is the list entry #740 reads it as: the same node as a
// dynamic group's at that list, no "can't be checked".
func TestYANGGovernedLiteralKeyUnderBound(t *testing.T) {
	tpl := `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
<group name="lim.7">
w {{ v | to_int }}%s
</group>
</group>
<group name="system.limits.lim.{{ id }}" yang="am:system/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>`
	t.Run("valid", func(t *testing.T) {
		wantAfter(t, fmt.Sprintf(tpl, ""), "b 5\nw 3\nid 1 v 5\n")
	})
	t.Run("the same key held", func(t *testing.T) {
		wantAfter(t, fmt.Sprintf(tpl, " id {{ id | to_int }}"), "b 5\nw 3 id 7\nid 1 v 5\n")
	})
	t.Run("another key held: the disagreement, no can't-be-checked", func(t *testing.T) {
		const diff = "List key 'id' is '8', but the path segment '7' keys this entry in the output"
		// #740's own finding; the bound parent's check after the save
		// saw that entry, so the governed pass adds no copy of it.
		wantAfter(t, fmt.Sprintf(tpl, " id {{ id | to_int }}"), "b 5\nw 3 id 8\nid 1 v 5\n",
			"E system.limits id "+diff+" @Default_Input:2")
	})
}

// #742 round 5, G2: a bound path's '_' segment merges (no level of its
// own) and may leave a '_' key: neither makes the node uncertain.
func TestYANGGovernedPassThroughNullSegment(t *testing.T) {
	t.Run("the same node", func(t *testing.T) {
		wantAfter(t, `<group name="system.{{ name }}" yang="am:system/limits">
n {{ name }} b {{ b | to_int }}
</group>
<group name="system.limits._.lim*" yang="am:system/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>`, "id 1 v 3\n")
	})
	t.Run("another node", func(t *testing.T) {
		wantAfter(t, `<group name="system.{{ name }}" yang="am:system/limits">
n {{ name }} b {{ b | to_int }}
</group>
<group name="system.wide._.lim*" yang="am:system/wide/lim">
v {{ v | to_int }}
</group>`, "n x b 5\nv 3\n")
	})
}

// #742 round 5, G3: a value that isn't a record where the bound node is
// a container or a list (its instances and entries are records) is
// reported, never skipped.
func TestYANGGovernedNotARecord(t *testing.T) {
	scalar := `<group name="system.limits" yang="am:system/limits">
b {{ b | to_int }}
</group>
<group name="system">
lx {{ limits }}
</group>`
	const unboundSystem = ", saved by group 'system' (unbound) @:0"
	t.Run("a scalar at a container place", func(t *testing.T) {
		wantAfter(t, scalar, "lx foo\n",
			"E system.limits  'system.limits' in the output of input 'Default_Input' is \"foo\", not a record, where YANG has an instance of the container 'limits' there"+unboundSystem)
	})
	t.Run("in an entry of a list above: the shape and the value", func(t *testing.T) {
		wantAfter(t, scalar, "b 5\nlx foo\n",
			"E system.limits  'system[1].limits' in the output of input 'Default_Input' is \"foo\", not a record, where YANG has an instance of the container 'limits' there"+unboundSystem,
			"W system.limits  'system' in the output of input 'Default_Input' is a list of 2 entries, where the YANG node 'system' is a container; the bound node 'limits' is checked in each entry; saved there by group 'system' (unbound) @:0")
	})
	t.Run("valid: a record there", func(t *testing.T) {
		wantAfter(t, scalar, "b 5\n")
	})
	keyed := `<group name="system.limits.lim.{{ id }}" yang="am:system/limits/lim">
id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="system.limits.lim%s">
yv {{ v | to_int }}
</group>`
	const lim = " not a record, where YANG has an entry of the list 'lim' there, saved by group 'system.limits.lim%s' (unbound) @:0"
	t.Run("a scalar in a keyed map", func(t *testing.T) {
		wantAfter(t, fmt.Sprintf(keyed, ""), "yv 99999\n",
			"E system.limits.lim.{{ id }}  'system.limits.lim.v' in the output of input 'Default_Input' is 99999,"+fmt.Sprintf(lim, ""))
	})
	t.Run("a list where keyed entries are expected", func(t *testing.T) {
		wantAfter(t, fmt.Sprintf(keyed, "*"), "yv 99999\nyv 5\n",
			"E system.limits.lim.{{ id }}  'system.limits.lim[0].v' in the output of input 'Default_Input' is 99999,"+fmt.Sprintf(lim, "*"),
			"E system.limits.lim.{{ id }}  'system.limits.lim[1].v' in the output of input 'Default_Input' is 5,"+fmt.Sprintf(lim, "*"))
	})
	t.Run("valid: keyed records", func(t *testing.T) {
		wantAfter(t, fmt.Sprintf(keyed, ""), "id 1 v 5\n")
	})
	t.Run("a key leaf the path makes", func(t *testing.T) {
		wantAfter(t, `<group name="system.wide.lim.{{ v }}" yang="am:system/wide/lim">
v {{ v | to_int }} id {{ id }}
</group>
<group name="system.wide.lim">
vx {{ v | to_int }}
</group>`, "vx 99999\n",
			"E system.wide.lim.{{ v }}  'system.wide.lim.v' in the output of input 'Default_Input' is 99999, not a record, where YANG has an entry of the list 'lim' there, saved by group 'system.wide.lim' (unbound) @:0")
	})
	t.Run("itemized values of the bound group itself", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits.lim*" yang="am:system/limits/lim" itemize="v">
v {{ v | to_int }}
</group>`, "v 5\n",
			// The output holds the itemized value where the list's entry
			// is, not the record the group's own check ran on (#958).
			"E system.limits.lim*  'system.limits.lim[0]' in the output of input 'Default_Input' is 5, not a record, where YANG has an entry of the list 'lim' there, saved by group 'system.limits.lim*' @:0",
			"W system.limits.lim* id List key 'id' is missing in item 0; YANG requires it in instance data @Default_Input:1")
	})
}

// pqMod is the deciding review's schema (#742 round 9): a keyed list
// intf with a container stats, a container lim, wide, a choice's
// container and a deeper one.
const pqMod = `module pq { yang-version 1.1; namespace "urn:pq"; prefix pq;
  container sys { config false;
    leaf name { type string; }
    list intf { key name; leaf name { type string; } leaf mtu { type uint16; } leaf-list addr { type string; }
      container stats { leaf in { type uint32; } }
      list sub { key id; leaf id { type uint8; } } }
    container lim { leaf b { type int16; } }
    container wide { leaf c { type string; } }
    choice mode { case a { container ch { leaf cv { type string; } } } }
    container inner { container deep { leaf dv { type string; } } } } }`

// govFindings is the findings of tpl over inputs against afterMod, as
// wantAfterIn formats them.
func govFindings(t *testing.T, tpl string, inputs gottp.Inputs) []string {
	t.Helper()
	return govFindingsIn(t, tpl, inputs, map[string]string{"am": afterMod})
}

// govFindingsIn is govFindings against mods.
func govFindingsIn(t *testing.T, tpl string, inputs gottp.Inputs, mods map[string]string) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: mods}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for k, vr := range res.ValidationResults {
		for _, e := range vr.Errors {
			got = append(got, fmt.Sprintf("E %s %s %s @%s:%d", k, e.Field, e.Message, e.Input, e.Line))
		}
		for _, e := range vr.Warnings {
			got = append(got, fmt.Sprintf("W %s %s %s @%s:%d", k, e.Field, e.Message, e.Input, e.Line))
		}
	}
	sort.Strings(got)
	return got
}

// #742 round 6: every shape rounds 1-6 found, its findings and its valid
// controls in one table, so a change to the governed pass that breaks
// one shows. Each want is a part of exactly one finding, and the
// findings are exactly as many: a valid control wants none.
func TestYANGGovernedShapes(t *testing.T) {
	const (
		bound    = "<group name=\"system.limits\" yang=\"am:system/limits\">\nb {{ b | to_int }}\n</group>\n"
		dynLim   = "<group name=\"system.{{ name }}\" yang=\"am:system/limits\">\nn {{ name }} b {{ b | to_int }}\n</group>\n"
		keyedLim = "<group name=\"system.limits.lim.{{ id }}\" yang=\"am:system/limits/lim\">\nid {{ id | to_int }} v {{ v | to_int }}\n</group>\n"
		wideLim  = "<group name=\"system.wide.lim*\" yang=\"am:system/wide/lim\">\nv {{ v | to_int }}\n</group>\n"
		limsLim  = "<group name=\"system.limits.lim*\" yang=\"am:system/limits/lim\">\nid {{ id | to_int }} v {{ v | to_int }}\n</group>\n"
		anon     = "<group yang=\"am:system/limits\">\nb {{ b | to_int }}\n</group>\n<group yang=\"am:system/wide\">\nc {{ c }}\n</group>\n"
		parent   = "<group name=\"system\">\nname {{ name }}\n<group name=\"limits\">\nbx {{ b | to_int }}\n</group>\n</group>"
	)
	for _, tc := range []struct {
		round, name, tpl string
		in               interface{} // a string (Default_Input) or gottp.Inputs
		want             []string
	}{
		// Round 1: the four #734 cases.
		{"1", "unbound-only place", bound + "<group name=\"system.limits\">\nbx {{ b | to_int }}\n</group>", "bx 99999\n", []string{afterOut + "; at 'system.limits'"}},
		{"1", "unbound-only place: valid", bound + "<group name=\"system.limits\">\nbx {{ b | to_int }}\n</group>", "bx 7\n", nil},
		{"1", "parent turned list", bound + parent, "b 5\nname r1\nbx 99999\n", []string{afterOut + "; at 'system[1].limits'", "'system' in the output of input 'Default_Input' is a list of 2 entries"}},
		{"1", "parent stays a dict: valid", bound + parent, "name r1\nbx 7\n", nil},
		{"1", "'_' mid-path", "<group name=\"system._.limits\" yang=\"am:system/limits\">\nb {{ b | to_int }}\n</group>\n<group name=\"system.limits._\">\nbx {{ b | to_int }}\n</group>", "b 5\nbx 99999\n", []string{afterOut + "; at 'system.limits'"}},
		{"1", "'_' mid-path: valid", "<group name=\"system._.limits\" yang=\"am:system/limits\">\nb {{ b | to_int }}\n</group>\n<group name=\"system.limits._\">\nbx {{ b | to_int }}\n</group>", "b 5\nbx 7\n", nil},
		{"1", "_anonymous_", "<group yang=\"am:system/limits\">\nb {{ b | to_int }}\n</group>\n<group>\nbx {{ b | to_int }}\n</group>", "b 5\nbx 99999\n", []string{afterOut + "; at '_anonymous_'"}},
		{"1", "_anonymous_: valid", "<group yang=\"am:system/limits\">\nb {{ b | to_int }}\n</group>\n<group>\nbx {{ b | to_int }}\n</group>", "b 5\nbx 7\n", nil},
		{"1", "second input", bound + "<group name=\"system.limits\">\nbx {{ b | to_int }}\n</group>", gottp.Inputs{"In1": "b 5\n", "In2": "bx 99999\n"}, []string{"of input 'In2'"}},
		{"1", "second input: valid", bound + "<group name=\"system.limits\">\nbx {{ b | to_int }}\n</group>", gottp.Inputs{"In1": "b 5\n", "In2": "bx 7\n"}, nil},
		// Round 1 review: other nodes' records, ambiguous unbound ones.
		{"1r", "anonymous groups bound to two nodes: valid", anon, "b 5\nc hello\n", nil},
		{"1r", "an unbound anonymous record beside them", anon + "<group>\nbx {{ b | to_int }}\n</group>", "b 5\nc hello\nbx 7\n", []string{"'_anonymous_' in the output of input 'Default_Input' can't be checked"}},
		{"1r", "dynamic key a bound static path saves at: valid", dynLim + "<group name=\"system.wide\" yang=\"am:system/wide\">\nc {{ c }}\n</group>", "n x b 5\nc hello\n", nil},
		{"1r", "dynamic key an unbound static path saves at", dynLim + "<group name=\"system.wide\">\nc {{ c }}\n</group>", "n x b 5\nc hello\n", nil}, // 'wide' judged as am:system/wide: valid (#749)
		// Round 2: dynamic list keys, pass-through, wording.
		{"2", "dynamic list key: valid", keyedLim + "<group name=\"system.limits.lim.{{ id }}\">\nidx {{ id | to_int }} v {{ v | to_int }}\n</group>", "id 1 v 5\nidx 2 v 7\n", nil},
		{"2", "dynamic list key: a bad key", keyedLim + "<group name=\"system.limits.lim.{{ id }}\">\nidx {{ id | to_int }} v {{ v | to_int }}\n</group>", "idx 999 v 7\n", []string{"Field 'id' value is out of range; at 'system.limits.lim.999'"}},
		{"2", "a record under a bound pass-through of another node", dynLim + wideLim + "<group name=\"system.{{ k }}\">\nk {{ k }} bx {{ b | to_int }}\n</group>", "n x b 5\nk wide bx 99999\nk y bx 99999\n", []string{"Field 'b' not defined in YANG schema; at 'system.wide'", "Field 'y' not defined in YANG schema; at 'system.y'"}}, // judged by the schema under system (#749)
		{"2", "a value no group saved", dynLim + "<group name=\"system.wide.x\">\nc {{ c }}\n</group>", "n x b 5\nc hello\n", []string{"Field 'x' not defined in YANG schema; at 'system.wide'"}},                                                                                                                                          // judged as am:system/wide (#749)
		// Round 3: bound pass-throughs name their node; held keys.
		{"3", "bound pass-through, another node: valid", dynLim + wideLim, "n x b 5\nv 3\n", nil},
		{"3", "bound pass-through, the same node: valid", dynLim + limsLim, "n x b 5\nid 1 v 3\n", nil},
		{"3", "held key agrees", keyedLim + "<group name=\"system.limits.lim.{{ x }}\">\nidx {{ x }} id {{ id | to_int }} v {{ v | to_int }}\n</group>", "id 1 v 5\nidx 03 id 3 v 7\n", nil},
		{"3", "held key disagrees", keyedLim + "<group name=\"system.limits.lim.{{ x }}\">\nidx {{ x }} id {{ id | to_int }} v {{ v | to_int }}\n</group>", "id 1 v 5\nidx 2 id 3 v 7\n", []string{"List key 'id' is '3', but the path segment '2' keys this entry"}},
		// Round 4: held key types, extra keys, unbound paths that saved nothing.
		{"4", "held key of the wrong type", keyedLim + "<group name=\"system.limits.lim.{{ x }}\">\nidx {{ x }} id {{ id }} v {{ v | to_int }}\n</group>", "id 1 v 5\nidx 3 id 3 v 7\n", []string{"Field 'id' has invalid type string, expected uint8"}},
		{"4", "extra keys beside a bound pass-through", dynLim + wideLim + "<group name=\"system.{{ k }}.c\">\nk {{ k }} cc {{ c }}\n</group>", "n x b 5\nv 3\nk wide cc hello\n", []string{"Field 'c' has invalid type map[string]interface {}, expected string; at 'system.wide'"}}, // judged as am:system/wide (#749)
		{"4", "an unbound path that saved nothing: valid", dynLim + wideLim + "<group name=\"system.wide.foo\">\nfoo {{ foo }}\n</group>", "n x b 5\nv 3\n", nil},
		// Round 5: literal keys, '_' in bound paths, values that aren't records.
		{"5", "literal key under a bound group: valid", "<group name=\"system.limits\" yang=\"am:system/limits\">\nb {{ b | to_int }}\n<group name=\"lim.7\">\nw {{ v | to_int }}\n</group>\n</group>\n" + keyedLim, "b 5\nw 3\nid 1 v 5\n", nil},
		{"5", "'_' in a bound pass-through: valid", dynLim + "<group name=\"system.limits._.lim*\" yang=\"am:system/limits/lim\">\nid {{ id | to_int }} v {{ v | to_int }}\n</group>", "id 1 v 3\n", nil},
		{"5", "a scalar at a container place", bound + "<group name=\"system\">\nlx {{ limits }}\n</group>", "lx foo\n", []string{"'system.limits' in the output of input 'Default_Input' is \"foo\", not a record"}},
		{"5", "a scalar in a keyed map", keyedLim + "<group name=\"system.limits.lim\">\nyv {{ v | to_int }}\n</group>", "yv 99999\n", []string{"'system.limits.lim.v' in the output of input 'Default_Input' is 99999, not a record"}},
		// Round 6: the invariant.
		{"6", "a dynamic key naming a leaf of the parent: valid", "<group name=\"system\">\nhost {{ name }}\n<group name=\"{{ lname }}\" yang=\"am:system/limits\">\nn {{ lname }} b {{ b | to_int }}\n</group>\n</group>", "host r1\nn limits b 5\n", nil},
		{"6", "a dynamic key naming a leaf: checked as the leaf", "<group name=\"system\">\nhost {{ name | to_int }}\n<group name=\"{{ lname }}\" yang=\"am:system/limits\">\nn {{ lname }} b {{ b | to_int }}\n</group>\n</group>", "host 7\nn limits b 5\n", []string{"Field 'name' has invalid type int64, expected string; at 'system.name'"}},                                                                                                                                                                                                                                                                                                                                  // judged by the schema under system (#749)
		{"6", "'_' dicts beside a bound path's", dynLim + "<group name=\"system.limits._.lim*\" yang=\"am:system/limits/lim\">\nid {{ id | to_int }} v {{ v | to_int }}\n</group>\n<group name=\"system.limits._\">\n<group name=\"_\">\nxb {{ b | to_int }}\n</group>\n</group>", "id 1 v 3\nxb 99999\n", []string{"Field 'b' value is out of range; at 'system.limits'"}},                                                                                                                                                                                                                                                                                                         // its '_' dicts judged as am:system/limits (#749)
		{"6", "an unbound itemize beside a bound one", "<group name=\"system.limits.lim*\" itemize=\"x\">\nx {{ x }}\n</group>\n<group name=\"system.limits.lim*\" yang=\"am:system/limits/lim\" itemize=\"v\">\nv {{ v | to_int }}\n</group>", "x foo\nv 5\n", []string{"'system.limits.lim[0]' in the output of input 'Default_Input' is \"foo\", not a record, where YANG has an entry of the list 'lim' there, saved by group 'system.limits.lim*' (unbound)", "'system.limits.lim[1]' in the output of input 'Default_Input' is 5, not a record, where YANG has an entry of the list 'lim' there, saved by group 'system.limits.lim*'", "List key 'id' is missing in item 0"}}, // the bound one's too (#958)
		{"6", "the same, the bound one first", "<group name=\"system.limits.lim*\" yang=\"am:system/limits/lim\" itemize=\"v\">\nv {{ v | to_int }}\n</group>\n<group name=\"system.limits.lim*\" itemize=\"x\">\nx {{ x }}\n</group>", "v 5\nx foo\n", []string{"'system.limits.lim[1]' in the output of input 'Default_Input' is \"foo\", not a record", "'system.limits.lim[0]' in the output of input 'Default_Input' is 5, not a record", "List key 'id' is missing in item 0"}},
		{"6", "a scalar above the place", bound + "<group name=\"_\">\nsy {{ system }}\n</group>", "sy foo\n", []string{"'system' in the output of input 'Default_Input' is \"foo\", not a record, where YANG has the container 'system' there"}},
		{"6", "a list of scalars above the place", bound + "<group name=\"_\">\nsy {{ system | to_list }}\n</group>", "sy foo\n", []string{"'system[0]' in the output of input 'Default_Input' is \"foo\", not a record"}},
		{"6", "a scalar at a keyed list's map", keyedLim + "<group name=\"system.limits\">\nlim {{ lim }}\n</group>", "lim foo\n", []string{"'system.limits.lim' in the output of input 'Default_Input' is \"foo\", not a record, where YANG has the list 'lim' there; its entries can't be in it"}},
		{"6", "the same under a literal key", "<group name=\"system.limits.lim.7\" yang=\"am:system/limits/lim\">\nv {{ v | to_int }}\n</group>\n<group name=\"system.limits\">\nlim {{ lim }}\n</group>", "lim foo\n", []string{"'system.limits.lim' in the output of input 'Default_Input' is \"foo\", not a record"}},
		// Round 7: skeleton keys only where a bound path goes on; broken
		// yang= claims; a proof counts only as each candidate node.
		{"7", "a scalar key the walk never enters", "<group name=\"system\" yang=\"am:system\">\nnm {{ name }}\n</group>\n<group name=\"system.{{ k }}.lim*\" yang=\"am:system/limits/lim\">\nk {{ k }} id {{ id | to_int }} v {{ v | to_int }}\n</group>\n<group name=\"system._\">\nhost {{ name | to_int }}\n</group>", "k limits id 1 v 3\nhost 7\n", []string{"Field 'name' has invalid type int64, expected string; at 'system'"}},
		{"7", "a scalar key the schema doesn't define", "<group name=\"system\" yang=\"am:system\">\nnm {{ name }}\n</group>\n<group name=\"system.{{ k }}.lim*\" yang=\"am:system/limits/lim\">\nk {{ k }} id {{ id | to_int }} v {{ v | to_int }}\n</group>\n<group name=\"system._\">\nhost {{ zzz | to_int }}\n</group>", "k limits id 1 v 3\nhost 7\n", []string{"Field 'zzz' not defined in YANG schema; at 'system'"}},
		{"7", "a scalar key: valid", "<group name=\"system\" yang=\"am:system\">\nnm {{ name }}\n</group>\n<group name=\"system.{{ k }}.lim*\" yang=\"am:system/limits/lim\">\nk {{ k }} id {{ id | to_int }} v {{ v | to_int }}\n</group>\n<group name=\"system._\">\nhost {{ name }}\n</group>", "k limits id 1 v 3\nhost r1\n", nil},
		{"7", "a static path whose yang= names no node", dynLim + "<group name=\"system.wide\" yang=\"am:system/nope\">\nby {{ c }}\n</group>\n<group name=\"system.wide\">\nbx {{ b | to_int }}\n</group>", "n x b 5\nbx 99999\n", []string{"YANG path not found", "Field 'b' not defined in YANG schema; at 'system.wide'"}}, // 'wide' judged as am:system/wide (#749)
		{"7", "a value proven only as another candidate", "<group name=\"system.limits\" yang=\"am:system/limits\">\nb {{ b | to_int }}\n</group>\n<group name=\"system.limits._\" yang=\"am:system/wide\">\nc {{ c }}\n</group>", "c hello\n", []string{"'system.limits' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the value there is: 'am:system/limits' (the node of group 'system.limits') or 'am:system/wide' (the node of group 'system.limits._')", "Field '_' not defined in YANG schema: it comes from the '_' segment"}},
		{"7", "two groups each checked as their node: no warning", "<group name=\"system.limits\" yang=\"am:system/limits\">\nb {{ b | to_int }}\n</group>\n<group name=\"system.limits._\" yang=\"am:system/wide\">\nc {{ c }}\n</group>", "b 5\nc hello\n", []string{"Field 'b' not defined in YANG schema", "Field 'c' not defined in YANG schema"}},
		// Round 8: claims only at the place; a child path's node under its
		// bound parent; leaf-list items; keys the parent doesn't define.
		{"8", "a path ending above the place: valid", "<group name=\"system.limits\">\nb {{ b | to_int }}\n</group>\n<group name=\"system.{{ k }}.inner\" yang=\"am:system/limits/inner\">\nk {{ k }} ib {{ b | to_int }}\n</group>", "b 5\nk limits ib 6\n", nil},
		{"8", "a path ending above the place: the record's own finding", "<group name=\"system.limits\">\nb {{ b | to_int }}\n</group>\n<group name=\"system.{{ k }}.inner\" yang=\"am:system/limits/inner\">\nk {{ k }} ib {{ b | to_int }}\n</group>", "b 5\nk limits ib 99999\n", []string{"Field 'b' value is out of range in item 0"}},
		{"8", "an unbound child under a bound parent: valid", "<group name=\"system.{{ k }}\" yang=\"am:system/limits\">\nk {{ k }} b {{ b | to_int }}\n</group>\n<group name=\"system\" yang=\"am:system\">\nnm {{ name }}\n<group name=\"limits\">\nlb {{ b | to_int }}\n</group>\n</group>", "nm r1\nlb 4\n", nil},
		{"8", "an unbound child under a bound parent: the parent's finding", "<group name=\"system.{{ k }}\" yang=\"am:system/limits\">\nk {{ k }} b {{ b | to_int }}\n</group>\n<group name=\"system\" yang=\"am:system\">\nnm {{ name }}\n<group name=\"limits\">\nlb {{ b | to_int }}\n</group>\n</group>", "nm r1\nlb 99999\n", []string{"E system b Field 'b' value is out of range in item 0"}},
		{"8", "an unbound child the schema has no node for", "<group name=\"system.{{ k }}\" yang=\"am:system/limits\">\nk {{ k }} b {{ b | to_int }}\n</group>\n<group name=\"system\" yang=\"am:system\">\nnm {{ name }}\n<group name=\"nope\">\nlb {{ b | to_int }}\n</group>\n</group>", "nm r1\nlb 4\n", []string{"Field 'nope' not defined in YANG schema"}}, // the bound parent's check after the save saw 'nope' (#749)
		{"8", "an unbound itemize into a bound leaf-list: valid", "<group name=\"system.tags*\" yang=\"am:system\" itemize=\"tags\">\ntag {{ tags }}\n</group>\n<group name=\"system.tags*\" itemize=\"tags\">\nutag {{ tags }}\n</group>", "tag t1\nutag t2\n", nil},
		{"8", "an unbound itemize into a bound leaf-list: the item's type", "<group name=\"system.tags*\" yang=\"am:system\" itemize=\"tags\">\ntag {{ tags }}\n</group>\n<group name=\"system.tags*\" itemize=\"tags\">\nutag {{ tags | to_int }}\n</group>", "tag t1\nutag 2\n", []string{"Field 'tags' leaf-list element has invalid type int64, expected string; at 'system.tags[1]'"}},
		{"8", "a scalar at a key the parent doesn't define", "<group name=\"system\">\nhost {{ host }}\n<group name=\"{{ k }}\" yang=\"am:system/limits\">\nk {{ k }} b {{ b | to_int }}\n</group>\n</group>", "host h\nk limits b 5\n", []string{"Field 'host' not defined in YANG schema; at 'system.host'"}}, // judged by the schema under system (#749)
		// Round 9: the deciding review's repros, all valid: the siblings
		// of a dynamic key bound to a container are judged by the schema
		// under their parent (#749; wrong values on each sibling kind in
		// yang_governed_dyncontainer_test.go).
		{"9", "y03 a dynamic container under a keyed list's entry", "<group name=\"sys\" yang=\"pq:sys\">\nhostname {{ name }}\n<group name=\"intf.{{ name }}\" yang=\"pq:sys/intf\">\ninterface {{ name }}\n mtu {{ mtu | to_int }}\n<group name=\"{{ kind }}\" yang=\"pq:sys/intf/stats\">\n counters {{ kind }} {{ in | to_int }}\n</group>\n</group>\n</group>", "hostname r1\ninterface e0\n mtu 1500\n counters stats 4\n", nil},
		{"9", "y04 the same under list entries", "<group name=\"sys\" yang=\"pq:sys\">\nhostname {{ name }}\n<group name=\"intf*\" yang=\"pq:sys/intf\">\ninterface {{ name }}\n mtu {{ mtu | to_int }}\n<group name=\"{{ kind }}\" yang=\"pq:sys/intf/stats\">\n counters {{ kind }} {{ in | to_int }}\n</group>\n</group>\n</group>", "hostname r1\ninterface e0\n mtu 1500\n counters stats 4\n", nil},
		{"9", "x12 itemized leaf-list items beside it", "<group name=\"sys\" yang=\"pq:sys\">\nhostname {{ name }}\n<group name=\"intf.{{ name }}\" yang=\"pq:sys/intf\">\ninterface {{ name }}\n<group name=\"addr*\" itemize=\"addr\">\n addr {{ addr }}\n</group>\n<group name=\"{{ kind }}\" yang=\"pq:sys/intf/stats\">\n counters {{ kind }} {{ in | to_int }}\n</group>\n</group>\n</group>", "hostname r1\ninterface e0\n addr 192.0.2.1\n counters stats 4\n", nil},
		{"9", "x11 a sibling list beside it", "<group name=\"sys\" yang=\"pq:sys\">\nhostname {{ name }}\n<group name=\"intf.{{ name }}\" yang=\"pq:sys/intf\">\ninterface {{ name }}\n<group name=\"sub*\" yang=\"pq:sys/intf/sub\">\n sub {{ id | to_int }}\n</group>\n<group name=\"{{ kind }}\" yang=\"pq:sys/intf/stats\">\n counters {{ kind }} {{ in | to_int }}\n</group>\n</group>\n</group>", "hostname r1\ninterface e0\n sub 1\n counters stats 4\n", nil},
		{"9", "y01 '_' then a dynamic container key", "<group name=\"sys\" yang=\"pq:sys\">\nhostname {{ name }}\n<group name=\"_.{{ k }}\" yang=\"pq:sys/lim\">\nblk {{ k }} {{ b | to_int }}\n</group>\n</group>", "hostname r1\nblk lim 5\n", nil},
		{"9", "w02 an unbound sibling of a dynamic container key", "<group name=\"sys\" yang=\"pq:sys\">\nhostname {{ name }}\n<group name=\"{{ k }}\" yang=\"pq:sys/lim\">\nblk {{ k }} {{ b | to_int }}\n</group>\n<group name=\"wide\">\nwc {{ c }}\n</group>\n</group>", "hostname r1\nblk lim 5\nwc hello\n", nil},
		{"9", "w01 the same under a keyed list's entry", "<group name=\"sys\" yang=\"pq:sys\">\nhostname {{ name }}\n<group name=\"intf.{{ name }}\" yang=\"pq:sys/intf\">\ninterface {{ name }}\n<group name=\"{{ kind }}\" yang=\"pq:sys/intf/stats\">\n counters {{ kind }} {{ in | to_int }}\n</group>\n<group name=\"sub*\">\n sub {{ id | to_int }}\n</group>\n</group>\n</group>", "hostname r1\ninterface e0\n counters stats 4\n sub 1\n", nil},
		{"9", "x01 a choice's container beside it", "<group name=\"sys\" yang=\"pq:sys\">\nhostname {{ name }}\n<group name=\"{{ k }}\" yang=\"pq:sys/lim\">\nblk {{ k }} {{ b | to_int }}\n</group>\n<group name=\"ch\">\ncv {{ cv }}\n</group>\n</group>", "hostname r1\nblk lim 5\ncv x\n", nil},
		{"9", "x02 a deeper container beside it", "<group name=\"sys\" yang=\"pq:sys\">\nhostname {{ name }}\n<group name=\"{{ k }}\" yang=\"pq:sys/lim\">\nblk {{ k }} {{ b | to_int }}\n</group>\n<group name=\"inner.deep\">\ndv {{ dv }}\n</group>\n</group>", "hostname r1\nblk lim 5\ndv x\n", nil},
		{"9", "y05 an unbound sibling under list entries", "<group name=\"sys\" yang=\"pq:sys\">\nhostname {{ name }}\n<group name=\"intf*\" yang=\"pq:sys/intf\">\ninterface {{ name }}\n<group name=\"{{ kind }}\" yang=\"pq:sys/intf/stats\">\n counters {{ kind }} {{ in | to_int }}\n</group>\n<group name=\"sub*\">\n sub {{ id | to_int }}\n</group>\n</group>\n</group>", "hostname r1\ninterface e0\n counters stats 4\n sub 1\n", nil},
		// Dynamic keys of keyed lists keep the governed check: another
		// group's static path at a key.
		// The literal key is the list's entry its path keys (#750 review
		// 4): checked as it, not "can't be checked".
		{"9", "keyed list: an unbound static path at a key", keyedLim + "<group name=\"system.limits.lim.7\">\nw {{ v | to_int }}\n</group>", "id 1 v 5\nw 99999\n", []string{"Field 'v' value is out of range; at 'system.limits.lim.7' in the output of input 'Default_Input', saved by group 'system.limits.lim.7' (unbound) @Default_Input:2"}},
		{"9", "keyed list: a bound static path at a key: valid", keyedLim + "<group name=\"system.limits.lim.7\" yang=\"am:system/limits/lim\">\nw {{ v | to_int }}\n</group>", "id 1 v 5\nw 3\n", nil},
	} {
		t.Run(tc.round+" "+tc.name, func(t *testing.T) {
			inputs, ok := tc.in.(gottp.Inputs)
			if !ok {
				inputs = one(tc.in.(string))
			}
			got := govFindings(t, tc.tpl, inputs)
			if strings.Contains(tc.tpl, "\"pq:") {
				got = govFindingsIn(t, tc.tpl, inputs, map[string]string{"pq": pqMod})
			}
			bad := len(got) != len(tc.want)
			for _, w := range tc.want {
				n := 0
				for _, g := range got {
					if strings.Contains(g, w) {
						n++
					}
				}
				bad = bad || n != 1
			}
			if bad {
				t.Errorf("findings:\n  %s\nwant one each of:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}

// #742 round 7, F1: the governed pass stays linear with itemize lists:
// the six-group shape of the review (a bound itemize list beside bound
// and unbound groups), N rows each.
func TestYANGGovernedItemizeScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	const pm = `module pm { yang-version 1.1; namespace "urn:pm7"; prefix pm;
  container top { config false;
    leaf name { type string; }
    leaf-list tags { type string; }
    container a { leaf x { type int8; } list l { key id; leaf id { type uint32; } leaf v { type int16; } } } } }`
	ct, err := gottp.CompileTemplate(`<group name="top" yang="pm:top">
nm {{ name }}
</group>
<group name="top.{{ k }}" yang="pm:top/a">
k {{ k }} x {{ x | to_int }}
</group>
<group name="top.a.l*" yang="pm:top/a/l">
id {{ id | to_int }} v {{ v | to_int }}
</group>
<group name="top.tags*" yang="pm:top" itemize="tags">
tg {{ tags }}
</group>
<group name="top.a.l*">
uid {{ id | to_int }} uv {{ v | to_int }}
</group>
<group name="top._">
host {{ host }}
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
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"pm": pm}}}
	measure := func(rows, runs int) time.Duration {
		var sb strings.Builder
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, "k k%d x 3\nid %d v 2\ntg t%d\nuid %d uv 999\nhost h\n", i, i, i, i)
		}
		in := gottp.Inputs{"Default_Input": sb.String()}
		best := time.Duration(1<<62 - 1)
		for i := 0; i < runs; i++ {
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
	ratio, small, large := bestScalingRatio(t, maxSlowdown, func() (time.Duration, time.Duration) {
		l := measure(largeRows, 1)
		return measure(smallRows, 2), l
	})
	t.Logf("%d rows: %v; %d rows: %v; ratio %.1fx (linear would be %dx)", smallRows, small, largeRows, large, ratio, largeRows/smallRows)
	if ratio > maxSlowdown {
		t.Errorf("governed itemize scaling regressed: %dx more rows cost %.1fx more time (limit %.0fx)", largeRows/smallRows, ratio, maxSlowdown)
	}
	if large > maxLarge {
		t.Errorf("%d rows took %v, more than %v", largeRows, large, maxLarge)
	}
}
