package test

import (
	"fmt"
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
		wantAfter(t, fmt.Sprintf(dyn, ""), "n x b 5\nc hello\n",
			"W system.{{ name }}  'system.wide' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.wide' (unbound), is: 'am:system/limits' (the node of group 'system.{{ name }}') or the path of group 'system.wide' (unbound); bind the group that saved it, or give it a path of its own @:0")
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
		wantAfter(t, tpl, "n x b 5\nk wide bx 99999\nk y bx 99999\n",
			"E system.{{ name }} b "+afterOut+"; at 'system.y' in the output of input 'Default_Input', saved by group 'system.{{ k }}' (unbound) @Default_Input:3",
			"W system.{{ name }}  'system.wide' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the 1 record there, saved by group 'system.{{ k }}' (unbound), is: 'am:system/limits' (the node of group 'system.{{ name }}') or 'am:system/wide' (the node the path of group 'system.wide.lim*' names there); bind the group that saved it, or give it a path of its own @:0")
	})
	t.Run("valid without it", func(t *testing.T) {
		wantAfter(t, tpl, "n x b 5\nk y bx 7\n")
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
		"W system.{{ name }}  'system.wide' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the value there is: 'am:system/limits' (the node of group 'system.{{ name }}') or a path through it of group 'system.wide.x' (unbound); give the groups that save there paths of their own @:0")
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
	t.Run("an unbound group's path there too: the node can't be told", func(t *testing.T) {
		// The unbound path names no node: the value there is not
		// guessed to be limits (round 1), it is reported unchecked.
		wantAfter(t, same+`
<group name="system.limits._">
bx {{ b | to_int }}
</group>`, "id 1 v 3\nbx 99999\n",
			"W system.{{ name }}  'system.limits' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the value there is: 'am:system/limits' (the node of group 'system.{{ name }}') or the path of group 'system.limits._' (unbound); give the groups that save there paths of their own @:0")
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
	const warn = "W system.{{ name }}  'system.wide' in the output of input 'Default_Input' can't be checked: nothing tells which YANG node the value there is: 'am:system/limits' (the node of group 'system.{{ name }}') or 'am:system/wide' (the node the path of group 'system.wide.lim*' names there); give the groups that save there paths of their own @:0"
	dyn := base + `<group name="system.{{ k }}.c">
k {{ k }} cc {{ c }}
</group>`
	t.Run("an unbound dynamic path's key there", func(t *testing.T) {
		wantAfter(t, dyn, "n x b 5\nv 3\nk wide cc hello\n", warn)
	})
	t.Run("the same without the bound entries", func(t *testing.T) {
		wantAfter(t, dyn, "n x b 5\nk wide cc hello\n", warn)
	})
	t.Run("an unbound path with a dynamic first segment", func(t *testing.T) {
		wantAfter(t, base+`<group name="{{ t }}.wide.c">
t {{ t }} cc {{ c }}
</group>`, "n x b 5\nv 3\nt system cc hello\n", warn)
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
		wantAfter(t, fmt.Sprintf(tpl, " id {{ id | to_int }}"), "b 5\nw 3 id 8\nid 1 v 5\n",
			"E system.limits id "+diff+" @Default_Input:2",
			"E system.limits.lim.{{ id }} id "+diff+"; at 'system.limits.lim.7' in the output of input 'Default_Input', saved by group 'lim.7' (unbound) @Default_Input:2")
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
	t.Run("itemized values of the bound group itself: its own check's", func(t *testing.T) {
		wantAfter(t, `<group name="system.limits.lim*" yang="am:system/limits/lim" itemize="v">
v {{ v | to_int }}
</group>`, "v 5\n",
			// The group's own record check (as on base); nothing about
			// the itemized values being no records.
			"W system.limits.lim* id List key 'id' is missing in item 0; YANG requires it in instance data @Default_Input:1")
	})
}
