package yang_test

import (
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/yang"
)

// limitsModule and limitsAug exercise the gaps of #635, which are fixed,
// and the limits the package doc's "Known limits" lists.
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
    leaf mode { type string; }
    leaf fast { when "/l:top/l:mode = 'fast'"; type uint8; }
    leaf level { type string; default "low"; }
    leaf boost { when "../level = 'high'"; type uint8; }
    leaf lo { type uint8; }
    leaf hi { type uint8; must ". >= ../lo" { error-message "hi is below lo"; } }
    leaf cap { type uint8; must "../level = 'low'"; }
    container opts { leaf on { type boolean; } }
    leaf opt-n { when "../opts/on = 'true'"; type uint8; }
    leaf ratio { type union { type decimal64 { fraction-digits 2; } type enumeration { enum auto; } } }
  }
}
`

const limitsAug = `module lim-aug {
  yang-version 1.1;
  namespace "urn:example:lim-aug";
  prefix la;
  import lim { prefix l; }
  revision 2026-12-01;
  augment "/l:top" {
    container extra { leaf n { type uint8; } leaf c64 { type uint64; } }
    leaf peer { type string; must "/la:peers/la:peer[la:name = current()]"; }
  }
  container peers { list peer { key name; leaf name { type string; } } }
}
`

// TestKnownLimits pins what the package doc's "Known limits" says, and
// the gaps of #635 it once listed, gap by gap. When a limit case fails
// because it was fixed, update the package doc and docs/PARSER_LIBRARY.md
// with it.
func TestKnownLimits(t *testing.T) {
	c, err := yang.NewContext(fstest.MapFS{
		"lim@2026-12-01.yang":     {Data: []byte(limitsModule)},
		"lim-aug@2026-12-01.yang": {Data: []byte(limitsAug)},
	}, []yang.Module{{Name: "lim", Revision: "2026-12-01"}, {Name: "lim-aug", Revision: "2026-12-01"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const item = `{"name": "a", "config": {"name": "a"}, "state": {"oper": "up"}}`
	cases := []struct {
		name    string
		doc     string
		content yang.Content
		valid   bool
		path    string // with !valid, the path of the (only) error
		rule    string // with !valid, its rule when set
	}{
		// Still a limit: a when or must that reads a leaf the document
		// doesn't hold but whose default applies is undecided (gottp
		// doesn't supply defaults), and a warning says it isn't
		// checked: never a pass (#652).
		{"when reading a defaulted leaf", `{"lim:top": {"boost": 1}}`, yang.Operational, false, "/lim:top/boost", "yang-warning"},
		{"must reading a defaulted leaf", `{"lim:top": {"cap": 1}}`, yang.Operational, false, "/lim:top/cap", "yang-warning"},

		// Fixed (#652): a when is decided over the whole document: an
		// absolute path, and a node the document doesn't hold (absent).
		{"when with an absolute path, false", `{"lim:top": {"mode": "slow", "fast": 1, "item": [` + item + `]}}`, yang.Operational, false, "/lim:top/fast", "yang-error"},
		{"when with an absolute path, true", `{"lim:top": {"mode": "fast", "fast": 1, "item": [` + item + `]}}`, yang.Operational, true, "", ""},
		{"when reading an absent leaf", `{"lim:top": {"item": [{"name": "a", "config": {"name": "a", "speed": 1}, "state": {"oper": "up"}}]}}`, yang.Operational, false, "/lim:top/item/config/speed", "yang-error"},
		{"when reading through an absent container", `{"lim:top": {"opt-n": 1}}`, yang.Operational, false, "/lim:top/opt-n", "yang-error"},
		{"when reading through a present container", `{"lim:top": {"opts": {"on": true}, "opt-n": 1}}`, yang.Operational, true, "", ""},
		{"when reading a default that is overridden", `{"lim:top": {"level": "high", "boost": 1}}`, yang.Operational, true, "", ""},
		// Fixed (#652): must statements are checked.
		{"must true", `{"lim:top": {"lo": 1, "hi": 2}}`, yang.Operational, true, "", ""},
		{"must false", `{"lim:top": {"lo": 3, "hi": 2}}`, yang.Operational, false, "/lim:top/hi", "yang-error"},
		{"must reading an absent leaf", `{"lim:top": {"hi": 2}}`, yang.Operational, false, "/lim:top/hi", "yang-error"},
		{"must across modules, true", `{"lim:top": {"lim-aug:peer": "p1"}, "lim-aug:peers": {"peer": [{"name": "p1"}]}}`, yang.Operational, true, "", ""},
		{"must across modules, false", `{"lim:top": {"lim-aug:peer": "p2"}, "lim-aug:peers": {"peer": [{"name": "p1"}]}}`, yang.Operational, false, "/lim:top/peer", "yang-error"},
		{"must across modules, module absent", `{"lim:top": {"lim-aug:peer": "p1"}}`, yang.Operational, false, "/lim:top/peer", "yang-error"},
		// Fixed (#652): a union's decimal64 member holds a value to its
		// fraction-digits.
		{"union decimal64 member within fraction-digits", `{"lim:top": {"ratio": "1.25"}}`, yang.Operational, true, "", ""},
		{"union decimal64 member over fraction-digits", `{"lim:top": {"ratio": "1.255"}}`, yang.Operational, false, "/lim:top/ratio", "yang-error"},
		{"union's other member", `{"lim:top": {"ratio": "auto"}}`, yang.Operational, true, "", ""},

		// Fixed (G7): a leafref must point at a node with its value.
		{"G7 dangling leafref", `{"lim:top": {"ref": "nope", "item": [` + item + `]}}`, yang.Operational, false, "/lim:top/ref", ""},
		{"G7 leafref key mismatch", `{"lim:top": {"item": [{"name": "a", "config": {"name": "b"}, "state": {"oper": "up"}}]}}`, yang.Operational, false, "/lim:top/item/name", ""},
		{"G7 leafref resolves", `{"lim:top": {"ref": "a", "item": [` + item + `]}}`, yang.Operational, true, "", ""},
		// Fixed (G9): config-only data is valid as configuration, and
		// fails as operational data on the mandatory state leaf.
		{"G9 config-only as config", `{"lim:top": {"item": [{"name": "a", "config": {"name": "a"}}]}}`, yang.Config, true, "", ""},
		{"G9 config-only as operational", `{"lim:top": {"item": [{"name": "a", "config": {"name": "a"}}]}}`, yang.Operational, false, "/lim:top/item/state/oper", ""},
		{"G9 state in config", `{"lim:top": {"item": [` + item + `]}}`, yang.Config, false, "/lim:top/item/state", ""},
		// Fixed (#634): an identityref when compared with a prefixed
		// literal compares the identities.
		{"G3 identityref when false", `{"lim:top": {"item": [{"name": "a", "config": {"name": "a", "kind": "lim:other", "speed": 1}, "state": {"oper": "up"}}]}}`, yang.Operational, false, "/lim:top/item/config/speed", ""},
		{"G3 identityref when true", `{"lim:top": {"item": [{"name": "a", "config": {"name": "a", "kind": "lim:eth", "speed": 1}, "state": {"oper": "up"}}]}}`, yang.Operational, true, "", ""},
		// Fixed (G10): the message names the missing node's path too.
		{"G10 missing field path", `{"lim:top": {"m": {}}}`, yang.Operational, false, "/lim:top/m/must-have", ""},
		// Fixed (G4, G5) in the validator: a module-qualified member's
		// subtree is validated, and a 64-bit value is a string.
		{"G5 qualified member invalid", `{"lim:top": {"lim-aug:extra": {"n": 999}}}`, yang.Operational, false, "/lim:top/extra/n", ""},
		{"G5 qualified member valid", `{"lim:top": {"lim-aug:extra": {"n": 9, "c64": "18446744073709551615"}}}`, yang.Operational, true, "", ""},
		{"G4 uint64 out of range", `{"lim:top": {"lim-aug:extra": {"c64": "18446744073709551616"}}}`, yang.Operational, false, "/lim:top/extra/c64", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := c.ValidateWith([]byte(tc.doc), yang.Options{Content: tc.content})
			if err != nil {
				t.Fatal(err)
			}
			if res.Valid != tc.valid {
				t.Fatalf("valid = %v, want %v: %+v", res.Valid, tc.valid, res.Errors)
			}
			if !tc.valid && (len(res.Errors) != 1 || res.Errors[0].Path != tc.path || tc.rule != "" && res.Errors[0].Rule != tc.rule) {
				t.Fatalf("want one error at %s, got %+v", tc.path, res.Errors)
			}
		})
	}
}
