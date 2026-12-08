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
			"E system.limits b "+afterOut+"; at 'system.limits' in the output of input 'Default_Input', saved by group 'system.limits' @Default_Input:1")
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
			"E system.limits b "+afterOut+"; at 'system[1].limits' in the output of input 'Default_Input', saved by group 'limits' @Default_Input:3",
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

const govShape = "'system' in the output of input 'Default_Input' is a list of 2 entries, where the YANG node 'system' is a container; the bound node 'limits' is checked in each entry; saved there by group 'system'"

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
			"E system._.limits b "+afterOut+"; at 'system.limits' in the output of input 'Default_Input', saved by group 'system.limits._' @Default_Input:2")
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
			"E  b "+afterOut+"; at '_anonymous_' in the output of input 'Default_Input', saved by an unnamed group @Default_Input:2")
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
			"E system.limits b "+afterOut+"; at 'system.limits' in the output of input 'In2', saved by group 'system.limits' @In2:1")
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
