package test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/yang"
)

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
