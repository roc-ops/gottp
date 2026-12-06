package library_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// TestInferSchemaInALibrary infers a parser's schema with its platform's
// namespace base, writes the files into the library, and reloads it: the
// library still loads and the parser passes gate 2.
func TestInferSchemaInALibrary(t *testing.T) {
	f := goodLibrary()
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	p := lib.Parsers[0]
	res, err := p.InferSchema(parser.InferOptions{NamespaceBase: lib.NamespaceBase(p), Revision: "2026-12-02"})
	if err != nil {
		t.Fatalf("InferSchema: %v", err)
	}
	if res.Namespace != "urn:example:os:example-os:1-2-3-a:show-interfaces-brief" {
		t.Errorf("namespace = %q", res.Namespace)
	}
	for _, file := range res.Files {
		if !strings.HasPrefix(file.Path, p.Dir+"/") {
			t.Errorf("file %s is not in the parser folder", file.Path)
		}
		f[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	lib, err = library.Load(f)
	if err != nil {
		t.Fatalf("library with the inferred files doesn't load: %v", err)
	}
	g2, err := lib.Parsers[0].Gate2()
	if err != nil || !g2.Passed {
		t.Fatalf("gate 2: %v %+v", err, g2)
	}
}
