package parser_test

import (
	"strings"
	"testing"
)

// #747: gate 2's findings about values the template made (set(), let, a
// default), not captured from the sample, have no line and say so; a
// value captured from a line keeps it.

const tv747Note = "(value set by the template, not captured by this record's lines)"

func TestGate2TemplateValueHasNoLine(t *testing.T) {
	for _, tc := range []struct {
		name, tmpl, sample, group, field, msg string
	}{
		{"set() out of range", `<group name="system.nport*" yang="` + pvSys + `/nport">
n {{ id | to_int }}
 {{ mtu | set(99999) }}
</group>
`, "n 1\n", "system.nport*", "mtu", "out of range"},
		{"let", `<group name="system.nport*" yang="` + pvSys + `/nport">
n {{ id | to_int | let("mtu", 99999) }}
</group>
`, "n 1\n", "system.nport*", "mtu", "out of range"},
		{"default()", `<group name="system.nport*" yang="` + pvSys + `/nport">
n {{ id | to_int }}
m {{ mtu | default(99999) }}
</group>
`, "n 1\n", "system.nport*", "mtu", "out of range"},
		{"a key set() disagreeing with a literal segment", `<group name="system.port.p1" yang="` + pvSys + `/port">
x {{ name }}
 {{ id | set("p2") }}
</group>
`, "x n1\n", "system.port.p1", "id", "path segment 'p1'"},
		{"a key pattern", `<group name="system.pt*" yang="` + pvSys + `/pt">
x {{ mtu | to_int }}
 {{ id | set("9z") }}
</group>
`, "x 1\n", "system.pt*", "id", "pattern"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := gate2(t, fixture{template: tc.tmpl, schema: litSchema, samples: map[string]string{"a": tc.sample}})
			wantOnlyFindingAt(t, res, tc.group, tc.field, tc.msg, 0)
			for _, f := range res.Failures {
				if v := f.Validation; v != nil && v.Field == tc.field && !strings.Contains(f.Message, tv747Note) {
					t.Errorf("want the template note, got %q", f.Message)
				}
			}
		})
	}
	t.Run("a repeated key", func(t *testing.T) {
		res := gate2(t, fixture{template: `<group name="system.port*" yang="` + pvSys + `/port">
x {{ name }}
 {{ id | set("p1") }}
</group>
`, schema: litSchema, samples: map[string]string{"a": "x n1\nx n2\n"}})
		var n int
		for _, f := range res.Failures {
			if strings.Contains(f.Message, "repeat the key") {
				n++
				if f.Validation == nil || f.Validation.Line != 0 || !strings.Contains(f.Message, tv747Note) {
					t.Errorf("want the repeated key at no line with the template note, got:\n%s", describe(res.Failures))
				}
			}
		}
		if n != 1 {
			t.Errorf("want one repeated-key finding, got:\n%s", describe(res.Failures))
		}
	})
}

// A default() value whose line matched was captured: it keeps the line.
func TestGate2TemplateValueCapturedKeepsLine(t *testing.T) {
	res := gate2(t, fixture{template: `<group name="system.nport*" yang="` + pvSys + `/nport">
n {{ id | to_int }}
m {{ mtu | to_int | default(5) }}
</group>
`, schema: litSchema, samples: map[string]string{"a": "n 1\nm 99999\n"}})
	wantOnlyFindingAt(t, res, "system.nport*", "mtu", "out of range", 2)
	if strings.Contains(res.Failures[0].Message, tv747Note) {
		t.Errorf("a captured value has no template note: %q", res.Failures[0].Message)
	}
}

// #747 review: a path key set by the template has no line, and a captured
// value a group macro renamed has no line and no note.
func TestGate2TemplateValuePathKeyAndRename(t *testing.T) {
	t.Run("a path key set()", func(t *testing.T) {
		res := gate2(t, fixture{template: `<group name="system.nport.{{ id }}" yang="` + pvSys + `/nport">
x {{ mtu | to_int }}
 {{ id | set(999) }}
</group>
`, schema: litSchema, samples: map[string]string{"a": "x 1\n"}})
		wantOnlyFindingAt(t, res, "system.nport.{{ id }}", "id", "out of range", 0)
		if !strings.Contains(res.Failures[0].Message, tv747Note) {
			t.Errorf("want the template note, got %q", res.Failures[0].Message)
		}
	})
	t.Run("a macro renames a capture", func(t *testing.T) {
		res := gate2(t, fixture{template: `<macro>
def m(d):
    d["mtu"] = d.pop("q")
    return d
</macro>
<group name="system.nport*" yang="` + pvSys + `/nport" macro="m">
n {{ id | to_int }}
q {{ q | to_int }}
</group>
`, schema: litSchema, samples: map[string]string{"a": "n 1\nq 99999\n"}})
		wantOnlyFindingAt(t, res, "system.nport*", "mtu", "out of range", 0)
		if strings.Contains(res.Failures[0].Message, tv747Note) {
			t.Errorf("a renamed capture has no template note: %q", res.Failures[0].Message)
		}
	})
}
