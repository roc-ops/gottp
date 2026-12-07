package yang

import (
	"strings"
	"testing"
)

// #716: two modules both define system/limits/b. An unprefixed path that
// resolves in more than one module names no one node: it is refused,
// naming the modules (sorted), so the person adds a prefix. On base the
// lookup returned the first module a Go map walk found.
func TestFindSchemaByPathUnprefixedAmbiguous(t *testing.T) {
	ms := NewModuleSet()
	for name, content := range map[string]string{
		"m2": `module m2 { namespace "urn:m2"; prefix m2; container system { container limits { leaf b { type string; } } } }`,
		"m1": `module m1 { namespace "urn:m1"; prefix m1; container system { container limits { leaf b { type int16; } } } }`,
		"m3": `module m3 { namespace "urn:m3"; prefix m3; container other { leaf c { type string; } } }`,
	} {
		if err := ms.AddModule(name, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatal(err)
	}
	const want = "path 'system/limits/b' resolves in more than one module (m1, m2): add a module prefix, such as 'm1:system/limits/b'"
	for _, p := range []string{"system/limits/b", "system/limits"} {
		e, err := ms.FindSchemaByPath(p)
		if err == nil {
			t.Fatalf("%s: resolved to %s, want an ambiguity error", p, e.Path())
		}
		if p == "system/limits/b" && err.Error() != want {
			t.Fatalf("%s: got %q, want %q", p, err, want)
		}
	}
	// One module only: resolves as before.
	if e, err := ms.FindSchemaByPath("other/c"); err != nil || e.Path() != "/m3/other/c" {
		t.Fatalf("other/c: %v %v", e, err)
	}
	// Prefixed: resolves in the module named.
	for _, m := range []string{"m1", "m2"} {
		if e, err := ms.FindSchemaByPath(m + ":system/limits/b"); err != nil || e.Path() != "/"+m+"/system/limits/b" {
			t.Fatalf("%s: %v %v", m, e, err)
		}
	}
	// Not found anywhere: the same error each time.
	_, first := ms.FindSchemaByPath("system/nope")
	if first == nil || !strings.Contains(first.Error(), "not found in any module") {
		t.Fatalf("system/nope: %v", first)
	}
}

// A module with a revision is in goyang's set under its name and its
// name@revision: that is one module, not two.
func TestFindSchemaByPathUnprefixedRevisionedModule(t *testing.T) {
	ms := NewModuleSet()
	if err := ms.AddModule("m1", `module m1 { namespace "urn:m1"; prefix m1; revision 2024-01-01; container system { leaf b { type int16; } } }`); err != nil {
		t.Fatal(err)
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatal(err)
	}
	if e, err := ms.FindSchemaByPath("system/b"); err != nil || e.Path() != "/m1/system/b" {
		t.Fatalf("system/b: %v %v", e, err)
	}
}

// A path ending on a choice in one module and resolving in another names
// the one data node: it resolves there, whatever the map order.
func TestFindSchemaByPathUnprefixedChoiceAndNode(t *testing.T) {
	ms := NewModuleSet()
	for name, content := range map[string]string{
		"a": `module a { namespace "urn:a"; prefix a; container c { choice x { leaf l { type string; } } } }`,
		"b": `module b { namespace "urn:b"; prefix b; container c { container x { leaf l { type string; } } } }`,
	} {
		if err := ms.AddModule(name, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if e, err := ms.FindSchemaByPath("c/x"); err != nil || e.Path() != "/b/c/x" {
			t.Fatalf("c/x: %v %v", e, err)
		}
	}
}

// Two revisions of one module are two modules a path can resolve in: the
// error names each by name@revision, not "m, m".
func TestFindSchemaByPathUnprefixedTwoRevisions(t *testing.T) {
	ms := NewModuleSet()
	for name, content := range map[string]string{
		"m@2020-01-01": `module m { namespace "urn:m"; prefix m; revision 2020-01-01; container system { leaf b { type int16; } } }`,
		"m@2021-01-01": `module m { namespace "urn:m"; prefix m; revision 2021-01-01; revision 2020-01-01; container system { leaf b { type string; } } }`,
	} {
		if err := ms.AddModule(name, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatal(err)
	}
	const want = "path 'system/b' resolves in more than one module (m@2020-01-01, m@2021-01-01): add a module prefix, such as 'm@2020-01-01:system/b'"
	for i := 0; i < 20; i++ {
		e, err := ms.FindSchemaByPath("system/b")
		if err == nil || err.Error() != want {
			t.Fatalf("system/b: got %v %v, want %q", e, err, want)
		}
	}
	// The prefix the error suggests resolves, in that revision.
	for rev, typ := range map[string]string{"2020-01-01": "int16", "2021-01-01": "string"} {
		e, err := ms.FindSchemaByPath("m@" + rev + ":system/b")
		if err != nil || e.Type == nil || e.Type.Name != typ {
			t.Fatalf("m@%s:system/b: %v %v, want type %s", rev, e, err, typ)
		}
	}
}
