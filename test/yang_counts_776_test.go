package test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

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
