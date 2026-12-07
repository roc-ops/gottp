package guard_test

import (
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// A standard module in the library's yang/ folder (#633) is read as YANG,
// like a parser's schema.yang: a list's key statement is syntax, not a
// secret, while a value in its text is still found. Elsewhere the same
// text is plain.
func TestLibraryYANGFolderReadAsYANG(t *testing.T) {
	module := "module ex {\n  namespace \"urn:example:ex\";\n  prefix ex;\n  revision 2024-01-10 { description \"Lab server 10.20.30.40.\"; }\n  container c {\n    list l {\n      key \"name\";\n      leaf name { type string; }\n    }\n  }\n}\n"
	kinds := func(fsys fstest.MapFS, file string) map[string]bool {
		t.Helper()
		res, err := guard.Scan(fsys, nil)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, f := range res.Findings {
			if f.File == file {
				out[f.Kind] = true
			}
		}
		return out
	}
	got := kinds(fstest.MapFS{"yang/ex@2024-01-10.yang": {Data: []byte(module)}}, "yang/ex@2024-01-10.yang")
	if got["secret"] {
		t.Errorf("a key statement in yang/ was flagged as a secret: %v", got)
	}
	if !got["ipv4"] {
		t.Errorf("the address in the module's description wasn't found: %v", got)
	}
	if got := kinds(fstest.MapFS{"notes/ex@2024-01-10.yang": {Data: []byte(module)}}, "notes/ex@2024-01-10.yang"); !got["secret"] {
		t.Errorf("outside yang/, the same text should be read as plain text: %v", got)
	}
}
