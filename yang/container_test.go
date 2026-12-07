package yang_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/yang"
)

// sysModule has containers (no lists) holding typed leaves, for #682:
// values under a container are checked like values under a list entry,
// and a list where the schema has a container is an error.
const sysModule = `module example-sys {
  yang-version 1.1;
  namespace "urn:example:sys";
  prefix sys;
  revision 2026-12-01;
  container system {
    leaf name { type string; }
    leaf mtu { type int16; }
    container limits { leaf mtu { type int16; } }
  }
}
`

func sysContext(t *testing.T) *yang.Context {
	t.Helper()
	c, err := yang.NewContext(fstest.MapFS{"example-sys@2026-12-01.yang": {Data: []byte(sysModule)}}, []yang.Module{{Name: "example-sys", Revision: "2026-12-01"}}, nil)
	if err != nil {
		t.Fatalf("NewContext: %v", err)
	}
	return c
}

// TestContainerValuesAreChecked: a wrong value under a container fails,
// naming its path, at the top level and nested; a list where the schema
// has a container fails too (#682).
func TestContainerValuesAreChecked(t *testing.T) {
	c := sysContext(t)
	for _, tc := range []struct {
		name, doc, path, msg string
	}{
		{"range", `{"example-sys:system": {"mtu": 99999}}`, "/example-sys:system/mtu", "out of range"},
		{"type", `{"example-sys:system": {"mtu": "abc"}}`, "/example-sys:system/mtu", "int16"},
		{"nested range", `{"example-sys:system": {"limits": {"mtu": 99999}}}`, "/example-sys:system/limits/mtu", "out of range"},
		{"nested type", `{"example-sys:system": {"limits": {"mtu": "abc"}}}`, "/example-sys:system/limits/mtu", "int16"},
		{"list for container", `{"example-sys:system": [{"mtu": 1}, {"mtu": 2}]}`, "/example-sys:system", "container"},
		{"nested list for container", `{"example-sys:system": {"limits": [{"mtu": 1}, {"mtu": 2}]}}`, "/example-sys:system/limits", "container"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := validate(t, c, tc.doc)
			if res.Valid {
				t.Fatalf("%s: valid, want an error at %s", tc.doc, tc.path)
			}
			for _, e := range res.Errors {
				if e.Path == tc.path && e.Rule == yang.RuleYANGError && strings.Contains(e.Message, tc.msg) {
					return
				}
			}
			t.Fatalf("%s: want a %s error at %s mentioning %q, got %+v", tc.doc, yang.RuleYANGError, tc.path, tc.msg, res.Errors)
		})
	}
	if res := validate(t, c, `{"example-sys:system": {"name": "r1", "mtu": 1500, "limits": {"mtu": 9000}}}`); !res.Valid {
		t.Fatalf("a valid document fails: %+v", res.Errors)
	}
}
