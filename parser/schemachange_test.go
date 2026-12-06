package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// ccBase is the earlier revision every case changes.
const ccBase = `module example-os-show-arp {
  yang-version 1.1;
  namespace "urn:example:example-os:show-arp";
  prefix example-os-show-arp;
  description "ARP entries.";

  typedef mac {
    type string {
      length "17";
      pattern '[0-9a-f:]+';
    }
  }

  container show-arp {
    description "The table.";
    list entry {
      key "address";
      leaf address {
        type string {
          length "1..45";
        }
      }
      leaf mac {
        type mac;
      }
      leaf age {
        type uint16 {
          range "0..240";
        }
        units "minutes";
      }
      leaf state {
        type enumeration {
          enum reachable;
          enum stale;
        }
      }
      leaf vlan {
        type union {
          type uint16;
          type string;
        }
      }
      leaf interface {
        type string;
        default "none";
      }
      leaf flags {
        type string;
      }
    }
    container summary {
      leaf total {
        type uint32;
      }
    }
  }
}
`

// ccEdit applies replacements to ccBase, each of which must apply.
func ccEdit(t *testing.T, pairs ...string) string {
	t.Helper()
	s := ccBase
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(s, pairs[i]) {
			t.Fatalf("edit %q doesn't apply", pairs[i])
		}
		s = strings.Replace(s, pairs[i], pairs[i+1], 1)
	}
	return s
}

func TestClassifySchemaChange(t *testing.T) {
	cases := []struct {
		name  string
		edits []string
		class string
		// want is a path and a word the deciding change's message
		// holds; empty for none.
		path, word string
	}{
		{name: "no change", class: parser.ChangePatch},
		{name: "module description only", edits: []string{`description "ARP entries.";`, `description "The ARP table entries.";`}, class: parser.ChangePatch, path: "module", word: "description"},
		{name: "node description only", edits: []string{`description "The table.";`, `description "The whole table.";`}, class: parser.ChangePatch, path: "/show-arp", word: "description"},
		{name: "reference added", edits: []string{`description "The table.";`, "description \"The table.\";\n    reference \"RFC 826\";"}, class: parser.ChangePatch, path: "/show-arp", word: "reference"},

		// Removed and moved nodes.
		{name: "leaf removed", edits: []string{"      leaf flags {\n        type string;\n      }\n", ""}, class: parser.ChangeIncompatible, path: "/show-arp/entry/flags", word: "removed"},
		{name: "container removed", edits: []string{"    container summary {\n      leaf total {\n        type uint32;\n      }\n    }\n", ""}, class: parser.ChangeIncompatible, path: "/show-arp/summary", word: "removed"},
		{name: "leaf moved", edits: []string{"      leaf flags {\n        type string;\n      }\n", "", "      leaf total {", "      leaf flags {\n        type string;\n      }\n      leaf total {"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/flags", word: "now at /show-arp/summary/flags"},
		{name: "leaf renamed", edits: []string{"leaf flags {", "leaf flag-set {"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/flags", word: "removed"},

		// Narrowed types.
		{name: "range narrowed", edits: []string{`range "0..240";`, `range "0..120";`}, class: parser.ChangeIncompatible, path: "/show-arp/entry/age", word: "narrowed"},
		{name: "range widened", edits: []string{`range "0..240";`, `range "0..1440";`}, class: parser.ChangeCompatible, path: "/show-arp/entry/age", word: "widened"},
		{name: "range removed widens", edits: []string{"type uint16 {\n          range \"0..240\";\n        }", "type uint16;"}, class: parser.ChangeCompatible, path: "/show-arp/entry/age", word: "widened"},
		{name: "range added", edits: []string{"leaf total {\n        type uint32;", "leaf total {\n        type uint32 {\n          range \"0..100\";\n        }"}, class: parser.ChangeIncompatible, path: "/show-arp/summary/total", word: "range"},
		{name: "length narrowed", edits: []string{`length "1..45";`, `length "1..15";`}, class: parser.ChangeIncompatible, path: "/show-arp/entry/address", word: "length"},
		{name: "length widened", edits: []string{`length "1..45";`, `length "0..64";`}, class: parser.ChangeCompatible, path: "/show-arp/entry/address", word: "widened"},
		{name: "pattern added", edits: []string{"leaf flags {\n        type string;", "leaf flags {\n        type string {\n          pattern '[A-Z]+';\n        }"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/flags", word: "pattern"},
		{name: "pattern changed", edits: []string{`pattern '[0-9a-f:]+';`, `pattern '[0-9A-F:]+';`}, class: parser.ChangeIncompatible, path: "/show-arp/entry/mac", word: "pattern"},
		{name: "pattern removed", edits: []string{"      pattern '[0-9a-f:]+';\n", ""}, class: parser.ChangeCompatible, path: "/show-arp/entry/mac", word: "removed"},
		{name: "enum removed", edits: []string{"          enum stale;\n", ""}, class: parser.ChangeIncompatible, path: "/show-arp/entry/state", word: `"stale" was removed`},
		{name: "enum added", edits: []string{"          enum stale;\n", "          enum stale;\n          enum incomplete;\n"}, class: parser.ChangeCompatible, path: "/show-arp/entry/state", word: "added"},
		{name: "enum renumbered", edits: []string{"          enum reachable;\n", "          enum permanent;\n          enum reachable;\n"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/state", word: "changed from 0 to 1"},
		{name: "union member added", edits: []string{"          type uint16;\n          type string;\n", "          type uint16;\n          type boolean;\n          type string;\n"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/vlan", word: "added"},
		{name: "union member removed", edits: []string{"        type union {\n          type uint16;\n          type string;\n        }", "        type union {\n          type uint16;\n        }"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/vlan", word: "removed from its union"},
		{name: "typedef narrowed", edits: []string{`length "17";`, `length "12";`}, class: parser.ChangeIncompatible, path: "/show-arp/entry/mac", word: "length"},
		{name: "inline type to equal typedef", edits: []string{"leaf flags {\n        type string;", "leaf flags {\n        type flagset;", "  typedef mac {", "  typedef flagset {\n    type string;\n  }\n\n  typedef mac {"}, class: parser.ChangeCompatible, path: "typedef flagset", word: "new typedef"},

		// Type changes.
		{name: "int widened to another type", edits: []string{"leaf total {\n        type uint32;", "leaf total {\n        type uint64;"}, class: parser.ChangeIncompatible, path: "/show-arp/summary/total", word: "base type"},
		{name: "string to int", edits: []string{"leaf flags {\n        type string;", "leaf flags {\n        type int32;"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/flags", word: "string to int32"},

		// Newly mandatory, must and when.
		{name: "leaf made mandatory", edits: []string{"leaf flags {\n        type string;", "leaf flags {\n        type string;\n        mandatory true;"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/flags", word: "mandatory"},
		{name: "new mandatory leaf", edits: []string{"      leaf flags {", "      leaf proto {\n        type string;\n        mandatory true;\n      }\n      leaf flags {"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/proto", word: "mandatory"},
		{name: "new container with a mandatory leaf", edits: []string{"    container summary {", "    container extra {\n      leaf a {\n        type string;\n        mandatory true;\n      }\n    }\n    container summary {"}, class: parser.ChangeIncompatible, path: "/show-arp/extra", word: "mandatory"},
		{name: "new presence container with a mandatory leaf", edits: []string{"    container summary {", "    container extra {\n      presence \"set\";\n      leaf a {\n        type string;\n        mandatory true;\n      }\n    }\n    container summary {"}, class: parser.ChangeCompatible, path: "/show-arp/extra", word: "optional"},
		{name: "new list with min-elements", edits: []string{"    container summary {", "    leaf-list tag {\n      type string;\n      min-elements 1;\n    }\n    container summary {"}, class: parser.ChangeIncompatible, path: "/show-arp/tag", word: "mandatory"},
		{name: "key leaf made mandatory", edits: []string{"leaf address {", "leaf address {\n        mandatory true;"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/address", word: "mandatory"},
		{name: "must added", edits: []string{"leaf flags {\n        type string;", "leaf flags {\n        type string;\n        must \"string-length(.) > 0\";"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/flags", word: "must"},
		{name: "when added", edits: []string{"leaf flags {\n        type string;", "leaf flags {\n        type string;\n        when \"../state = 'stale'\";"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/flags", word: "when"},

		// Keys, kinds, defaults, units.
		{name: "list key changed", edits: []string{`key "address";`, `key "mac";`}, class: parser.ChangeIncompatible, path: "/show-arp/entry", word: "key changed"},
		{name: "list key extended", edits: []string{`key "address";`, `key "address mac";`}, class: parser.ChangeIncompatible, path: "/show-arp/entry", word: "key changed"},
		{name: "container to list", edits: []string{"    container summary {\n      leaf total {", "    list summary {\n      key \"total\";\n      leaf total {"}, class: parser.ChangeIncompatible, path: "/show-arp/summary", word: "container became a list"},
		{name: "leaf to leaf-list", edits: []string{"leaf flags {", "leaf-list flags {"}, class: parser.ChangeIncompatible, path: "/show-arp/entry/flags", word: "leaf became a leaf-list"},
		{name: "default changed", edits: []string{`default "none";`, `default "unknown";`}, class: parser.ChangeIncompatible, path: "/show-arp/entry/interface", word: "default changed"},
		{name: "default removed", edits: []string{"        default \"none\";\n", ""}, class: parser.ChangeIncompatible, path: "/show-arp/entry/interface", word: "default"},
		{name: "default added", edits: []string{"leaf flags {\n        type string;", "leaf flags {\n        type string;\n        default \"-\";"}, class: parser.ChangeCompatible, path: "/show-arp/entry/flags", word: "default"},
		{name: "units changed", edits: []string{`units "minutes";`, `units "seconds";`}, class: parser.ChangeIncompatible, path: "/show-arp/entry/age", word: "units"},
		{name: "units added", edits: []string{"leaf total {\n        type uint32;", "leaf total {\n        type uint32;\n        units \"entries\";"}, class: parser.ChangeCompatible, path: "/show-arp/summary/total", word: "units"},

		// Compatible additions.
		{name: "optional leaf added", edits: []string{"      leaf flags {", "      leaf proto {\n        type string;\n      }\n      leaf flags {"}, class: parser.ChangeCompatible, path: "/show-arp/entry/proto", word: "optional"},
		{name: "optional container added", edits: []string{"    container summary {", "    container extra {\n      leaf a {\n        type string;\n      }\n    }\n    container summary {"}, class: parser.ChangeCompatible, path: "/show-arp/extra", word: "optional"},

		// Status, namespace, unclassified.
		{name: "status deprecated", edits: []string{"leaf flags {\n        type string;", "leaf flags {\n        type string;\n        status deprecated;"}, class: parser.ChangeCompatible, path: "/show-arp/entry/flags", word: "deprecated"},
		{name: "namespace changed", edits: []string{`namespace "urn:example:example-os:show-arp";`, `namespace "urn:example:other";`}, class: parser.ChangeIncompatible, path: "module", word: "namespace"},
		{name: "ordered-by changed", edits: []string{`key "address";`, "key \"address\";\n      ordered-by user;"}, class: parser.ChangeIncompatible, path: "/show-arp/entry", word: "ordered-by"},
		{name: "config changed", edits: []string{"    container summary {", "    container summary {\n      config false;"}, class: parser.ChangeIncompatible, path: "/show-arp/summary", word: "config"},
		{name: "presence added", edits: []string{"    container summary {", "    container summary {\n      presence \"set\";"}, class: parser.ChangeIncompatible, path: "/show-arp/summary", word: "presence"},
		{name: "unique added", edits: []string{`key "address";`, "key \"address\";\n      unique \"mac\";"}, class: parser.ChangeIncompatible, path: "/show-arp/entry", word: "unique"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parser.ClassifySchemaChange([]byte(ccBase), []byte(ccEdit(t, tc.edits...)))
			if err != nil {
				t.Fatal(err)
			}
			if got.Class != tc.class {
				t.Fatalf("class %s, want %s; changes: %+v", got.Class, tc.class, got.Changes)
			}
			if tc.path == "" {
				if len(got.Changes) != 0 {
					t.Fatalf("changes %+v, want none", got.Changes)
				}
				return
			}
			for _, ch := range got.Changes {
				if ch.Path == tc.path && ch.Class == tc.class && strings.Contains(ch.Message, tc.word) {
					return
				}
			}
			t.Fatalf("no %s change at %s mentioning %q: %+v", tc.class, tc.path, tc.word, got.Changes)
		})
	}
}

// The reverse of an incompatible change can be compatible: a mandatory
// relaxed, a must or when removed, a list's min-elements lowered.
func TestClassifySchemaChangeRelaxed(t *testing.T) {
	strict := ccEdit(t, "leaf flags {\n        type string;", "leaf flags {\n        type string;\n        mandatory true;\n        must \"string-length(.) > 0\";\n        when \"../state = 'stale'\";")
	got, err := parser.ClassifySchemaChange([]byte(strict), []byte(ccBase))
	if err != nil {
		t.Fatal(err)
	}
	if got.Class != parser.ChangeCompatible || len(got.Changes) != 3 {
		t.Fatalf("got %s with %+v, want compatible with 3 changes", got.Class, got.Changes)
	}
}

// The class is the most severe change's: a description change and a
// removed leaf together are incompatible, and both are listed.
func TestClassifySchemaChangeListsEveryChange(t *testing.T) {
	got, err := parser.ClassifySchemaChange([]byte(ccBase), []byte(ccEdit(t,
		`description "The table.";`, `description "Changed.";`,
		"      leaf flags {\n        type string;\n      }\n", "",
		"    container summary {", "    container extra {\n      leaf a {\n        type string;\n      }\n    }\n    container summary {",
	)))
	if err != nil {
		t.Fatal(err)
	}
	if got.Class != parser.ChangeIncompatible || len(got.Changes) != 3 {
		t.Fatalf("got %s with %+v, want incompatible with 3 changes", got.Class, got.Changes)
	}
	classes := map[string]bool{}
	for _, c := range got.Changes {
		classes[c.Class] = true
	}
	if !classes[parser.ChangePatch] || !classes[parser.ChangeCompatible] || !classes[parser.ChangeIncompatible] {
		t.Fatalf("want one change of each class: %+v", got.Changes)
	}
}

// What the classifier can't classify is incompatible: a refine on a uses,
// say, which it can't apply.
func TestClassifySchemaChangeUnclassifiedIsIncompatible(t *testing.T) {
	const withUses = `module m {
  yang-version 1.1;
  namespace "urn:example:m";
  prefix m;
  grouping g {
    leaf a {
      type string;
    }
  }
  container c {
    uses g;
  }
}
`
	refined := strings.Replace(withUses, "    uses g;\n", "    uses g {\n      refine a {\n        mandatory true;\n      }\n    }\n", 1)
	got, err := parser.ClassifySchemaChange([]byte(withUses), []byte(refined))
	if err != nil {
		t.Fatal(err)
	}
	if got.Class != parser.ChangeIncompatible {
		t.Fatalf("class %s, want incompatible: %+v", got.Class, got.Changes)
	}
	// An extension statement the classifier doesn't know.
	other := strings.Replace(withUses, "  container c {\n", "  container c {\n    m:note \"x\";\n", 1)
	other = strings.Replace(other, "  grouping g {", "  extension note {\n    argument text;\n  }\n  grouping g {", 1)
	base := strings.Replace(withUses, "  grouping g {", "  extension note {\n    argument text;\n  }\n  grouping g {", 1)
	got, err = parser.ClassifySchemaChange([]byte(base), []byte(other))
	if err != nil {
		t.Fatal(err)
	}
	if got.Class != parser.ChangeIncompatible {
		t.Fatalf("an extension statement added: class %s, want incompatible: %+v", got.Class, got.Changes)
	}
	// A grouping's leaf removed is incompatible (another module may use
	// the grouping) even where the data tree doesn't change.
	if _, err := parser.ClassifySchemaChange([]byte("not yang"), []byte(withUses)); err == nil {
		t.Fatal("no error for text that isn't YANG")
	}
}

// ccModule wraps body in a module.
func ccModule(body string) string {
	return "module m {\n  yang-version 1.1;\n  namespace \"urn:example:m\";\n  prefix m;\n  feature f;\n  extension note {\n    argument text;\n  }\n" + body + "}\n"
}

// Review of #672: changes the classifier missed, each of which must be
// incompatible.
func TestClassifySchemaChangeHoles(t *testing.T) {
	cases := []struct{ name, old, new string }{
		// B1: what goyang drops inside a type.
		{"pattern modifier added",
			"  leaf a {\n    type string {\n      pattern '[a-z]+';\n    }\n  }\n",
			"  leaf a {\n    type string {\n      pattern '[a-z]+' {\n        modifier invert-match;\n      }\n    }\n  }\n"},
		{"if-feature on an enum",
			"  leaf a {\n    type enumeration {\n      enum x;\n      enum y;\n    }\n  }\n",
			"  leaf a {\n    type enumeration {\n      enum x;\n      enum y {\n        if-feature f;\n      }\n    }\n  }\n"},
		{"if-feature on an enum in a union member",
			"  leaf a {\n    type union {\n      type int8;\n      type enumeration {\n        enum x;\n      }\n    }\n  }\n",
			"  leaf a {\n    type union {\n      type int8;\n      type enumeration {\n        enum x {\n          if-feature f;\n        }\n      }\n    }\n  }\n"},
		{"if-feature on a bit",
			"  leaf a {\n    type bits {\n      bit x;\n    }\n  }\n",
			"  leaf a {\n    type bits {\n      bit x {\n        if-feature f;\n      }\n    }\n  }\n"},
		{"an enum's status obsolete back to current",
			"  leaf a {\n    type enumeration {\n      enum x {\n        status obsolete;\n      }\n    }\n  }\n",
			"  leaf a {\n    type enumeration {\n      enum x;\n    }\n  }\n"},
		{"an extension inside a type",
			"  leaf a {\n    type string {\n      m:note \"one\";\n    }\n  }\n",
			"  leaf a {\n    type string {\n      m:note \"two\";\n    }\n  }\n"},
		{"a pattern modifier in a typedef",
			"  typedef t {\n    type string {\n      pattern '[a-z]+';\n    }\n  }\n  leaf a {\n    type t;\n  }\n",
			"  typedef t {\n    type string {\n      pattern '[a-z]+' {\n        modifier invert-match;\n      }\n    }\n  }\n  leaf a {\n    type t;\n  }\n"},
		// B2: a grouping's notifications, actions and extensions.
		{"a grouping's notification",
			"  grouping g {\n    leaf a {\n      type string;\n    }\n    notification n {\n      leaf x {\n        type string;\n      }\n    }\n  }\n",
			"  grouping g {\n    leaf a {\n      type string;\n    }\n    notification n {\n      leaf x {\n        type int32;\n      }\n    }\n  }\n"},
		{"a grouping's action",
			"  grouping g {\n    leaf a {\n      type string;\n    }\n    action go {\n      input {\n        leaf x {\n          type string;\n        }\n      }\n    }\n  }\n",
			"  grouping g {\n    leaf a {\n      type string;\n    }\n    action go {\n      input {\n        leaf x {\n          type int32;\n        }\n      }\n    }\n  }\n"},
		{"a grouping's extension statement",
			"  grouping g {\n    m:note \"one\";\n    leaf a {\n      type string;\n    }\n  }\n",
			"  grouping g {\n    m:note \"two\";\n    leaf a {\n      type string;\n    }\n  }\n"},
		// B3: a nested typedef only a notification uses.
		{"a nested typedef a notification uses",
			"  container c {\n    typedef t {\n      type int8;\n    }\n    notification n {\n      leaf x {\n        type t;\n      }\n    }\n  }\n",
			"  container c {\n    typedef t {\n      type string;\n    }\n    notification n {\n      leaf x {\n        type t;\n      }\n    }\n  }\n"},
		// B4: a new node that brings in a mandatory node.
		{"a new container with a refine to mandatory",
			"  grouping g {\n    leaf x {\n      type string;\n    }\n  }\n  container top {\n    leaf a {\n      type string;\n    }\n  }\n",
			"  grouping g {\n    leaf x {\n      type string;\n    }\n  }\n  container top {\n    leaf a {\n      type string;\n    }\n    container c {\n      uses g {\n        refine x {\n          mandatory true;\n        }\n      }\n    }\n  }\n"},
		{"a new container with a refine to min-elements",
			"  grouping g {\n    leaf-list l {\n      type string;\n    }\n  }\n  container top {\n    leaf a {\n      type string;\n    }\n  }\n",
			"  grouping g {\n    leaf-list l {\n      type string;\n    }\n  }\n  container top {\n    leaf a {\n      type string;\n    }\n    container c {\n      uses g {\n        refine l {\n          min-elements 1;\n        }\n      }\n    }\n  }\n"},
		{"a new container whose uses augments in a mandatory leaf",
			"  grouping g {\n    container in {\n      leaf x {\n        type string;\n      }\n    }\n  }\n  container top {\n    leaf a {\n      type string;\n    }\n  }\n",
			"  grouping g {\n    container in {\n      leaf x {\n        type string;\n      }\n    }\n  }\n  container top {\n    leaf a {\n      type string;\n    }\n    container c {\n      uses g {\n        augment in {\n          leaf y {\n            type string;\n            mandatory true;\n          }\n        }\n      }\n    }\n  }\n"},
		{"a new refined container in a used grouping",
			"  grouping h {\n    leaf x {\n      type string;\n    }\n  }\n  grouping g {\n    leaf a {\n      type string;\n    }\n  }\n  container top {\n    uses g;\n  }\n",
			"  grouping h {\n    leaf x {\n      type string;\n    }\n  }\n  grouping g {\n    leaf a {\n      type string;\n    }\n    container c {\n      uses h {\n        refine x {\n          mandatory true;\n        }\n      }\n    }\n  }\n  container top {\n    uses g;\n  }\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parser.ClassifySchemaChange([]byte(ccModule(tc.old)), []byte(ccModule(tc.new)))
			if err != nil {
				t.Fatal(err)
			}
			if got.Class != parser.ChangeIncompatible {
				t.Fatalf("class %s, want incompatible: %+v", got.Class, got.Changes)
			}
		})
	}
	// Under a new presence container, a refined uses is optional.
	old := ccModule("  grouping g {\n    leaf x {\n      type string;\n    }\n  }\n  container top {\n    leaf a {\n      type string;\n    }\n  }\n")
	pres := ccModule("  grouping g {\n    leaf x {\n      type string;\n    }\n  }\n  container top {\n    leaf a {\n      type string;\n    }\n    container c {\n      presence \"on\";\n      uses g {\n        refine x {\n          mandatory true;\n        }\n      }\n    }\n  }\n")
	got, err := parser.ClassifySchemaChange([]byte(old), []byte(pres))
	if err != nil {
		t.Fatal(err)
	}
	if got.Class != parser.ChangeCompatible {
		t.Fatalf("under a new presence container: %s %+v", got.Class, got.Changes)
	}
	// And what may differ inside a type: an error-message, a description.
	a := ccModule("  leaf a {\n    type string {\n      length \"1..8\" {\n        error-message \"too long\";\n      }\n    }\n  }\n")
	b := ccModule("  leaf a {\n    type string {\n      length \"1..8\" {\n        error-message \"at most 8\";\n        description \"Short.\";\n      }\n    }\n  }\n")
	if got, err := parser.ClassifySchemaChange([]byte(a), []byte(b)); err != nil || got.Class != parser.ChangePatch {
		t.Fatalf("an error-message changed: %v %+v", err, got)
	}
}
