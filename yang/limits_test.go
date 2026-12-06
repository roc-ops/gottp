package yang_test

import (
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/yang"
)

// limitsModule and limitsAug exercise the known limits of #635 the package
// doc lists.
const limitsModule = `module lim {
  yang-version 1.1;
  namespace "urn:example:lim";
  prefix l;
  revision 2026-12-01;
  identity base-t;
  identity eth { base base-t; }
  identity other { base base-t; }
  container top {
    list item {
      key name;
      leaf name { type leafref { path "../config/name"; } }
      container config {
        leaf name { type string; }
        leaf kind { type identityref { base base-t; } }
        leaf speed { when "../kind = 'l:eth'"; type uint32; }
      }
      container state { config false; leaf oper { type string; mandatory true; } }
    }
    leaf ref { type leafref { path "/l:top/l:item/l:name"; } }
    container m { presence "p"; leaf must-have { type string; mandatory true; } }
  }
}
`

const limitsAug = `module lim-aug {
  yang-version 1.1;
  namespace "urn:example:lim-aug";
  prefix la;
  import lim { prefix l; }
  revision 2026-12-01;
  augment "/l:top" { container extra { leaf n { type uint8; } } }
}
`

// TestKnownLimits pins what the package doc's "Known limits" says, gap by
// gap (#635). When one of these fails because a gap was fixed, update the
// package doc and docs/PARSER_LIBRARY.md with it.
func TestKnownLimits(t *testing.T) {
	c, err := yang.NewContext(fstest.MapFS{
		"lim@2026-12-01.yang":     {Data: []byte(limitsModule)},
		"lim-aug@2026-12-01.yang": {Data: []byte(limitsAug)},
	}, []yang.Module{{Name: "lim", Revision: "2026-12-01"}, {Name: "lim-aug", Revision: "2026-12-01"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		doc   string
		valid bool
		path  string // with !valid, the path of the (only) error
	}{
		// Still a limit: a dangling leafref is accepted.
		{"G7 leafref not checked", `{"lim:top": {"ref": "nope", "item": [{"name": "a", "config": {"name": "b"}, "state": {"oper": "up"}}]}}`, true, ""},
		// Still a limit: config-only data fails on a mandatory state leaf.
		{"G9 no config/state choice", `{"lim:top": {"item": [{"name": "a", "config": {"name": "a"}}]}}`, false, "/lim:top/item/state/oper"},
		// Fixed (#634): an identityref when compared with a prefixed
		// literal compares the identities, so a false one rejects the node
		// under it and a true one accepts it.
		{"G3 identityref when false", `{"lim:top": {"item": [{"name": "a", "config": {"name": "a", "kind": "lim:other", "speed": 1}, "state": {"oper": "up"}}]}}`, false, "/lim:top/item/config/speed"},
		{"G3 identityref when true", `{"lim:top": {"item": [{"name": "a", "config": {"name": "a", "kind": "lim:eth", "speed": 1}, "state": {"oper": "up"}}]}}`, true, ""},
		// Covered: the missing node's path is the error's Path.
		{"G10 missing field path", `{"lim:top": {"m": {}}}`, false, "/lim:top/m/must-have"},
		// Covered: a module-qualified member's subtree is validated.
		{"G5 qualified member invalid", `{"lim:top": {"lim-aug:extra": {"n": 999}}}`, false, "/lim:top/extra/n"},
		{"G5 qualified member valid", `{"lim:top": {"lim-aug:extra": {"n": 9}}}`, true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := validate(t, c, tc.doc)
			if res.Valid != tc.valid {
				t.Fatalf("valid = %v, want %v: %+v", res.Valid, tc.valid, res.Errors)
			}
			if !tc.valid && (len(res.Errors) != 1 || res.Errors[0].Path != tc.path) {
				t.Fatalf("want one error at %s, got %+v", tc.path, res.Errors)
			}
		})
	}
}
