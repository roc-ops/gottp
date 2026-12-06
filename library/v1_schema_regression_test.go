package library_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"sort"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// v1SchemaGolden pins what the schema inferrer and the schema bundle export
// give for single-command (format_version 1) parsers. It was made by the
// gottp before the inferrer and bundles took multi-input parsers (#477
// slice 5); its bundle keys were rewritten once, on purpose, when the
// bundle moved to one module per command (#626, ADR 0004), and its
// approved manifests once more when approve began recording each
// sample's approved_with (#624), which changes the library digests in the
// bundles' history too. Set
// GOTTP_UPDATE_GOLDEN=1 to rewrite it.
const v1SchemaGolden = "testdata/v1-schema.golden.json"

// Schema inference and schema bundle export of single-command parsers give
// the same bytes as before multi-input parsers were inferred and bundled:
// every file InferSchema returns for each parser of the editor's example
// library and of bundleLibrary, and every file of their bundles.
func TestV1SchemaAndBundleAsBefore(t *testing.T) {
	out := map[string]map[string]string{}
	files := func(key string, fs []library.File) {
		m := map[string]string{}
		for _, f := range fs {
			m[f.Path] = string(f.Data)
		}
		out[key] = m
	}

	// The example library, read from disk: infer each parser it can.
	ex := fstest.MapFS{}
	src := os.DirFS(exampleLibrary)
	if err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(src, p)
		ex[p] = &fstest.MapFile{Data: data}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Load(ex)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range lib.Parsers {
		res, err := p.InferSchema(parser.InferOptions{NamespaceBase: lib.NamespaceBase(p), Revision: "2026-11-01"})
		if err != nil {
			out["infer "+p.Dir] = map[string]string{"error": err.Error()}
			continue
		}
		files("infer "+p.Dir, res.Files)
	}
	res, err := library.ExportBundle(ex, exportOpts("example-os", "other-os"))
	if err != nil {
		t.Fatal(err)
	}
	// Its hand-written schema doesn't fit a bundle: the problems are
	// pinned too.
	rj, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	out["bundle example-library result"] = map[string]string{"json": string(rj)}
	files("bundle example-library", res.Files)

	// bundleLibrary: its inferred files, then its bundles.
	f := bundleLibrary(t)
	all := map[string]string{}
	for p, file := range f {
		all[p] = string(file.Data)
	}
	out["bundleLibrary"] = all
	res = mustExport(t, f, exportOpts("example-os", "other-os"))
	files("bundle bundleLibrary", res.Files)
	sk, err := json.Marshal(res.Platforms)
	if err != nil {
		t.Fatal(err)
	}
	out["bundle bundleLibrary platforms"] = map[string]string{"json": string(sk)}

	keys := make([]string, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	got, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if os.Getenv("GOTTP_UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(v1SchemaGolden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(v1SchemaGolden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("single-command schema inference or bundle export changed (%d keys):\n%s", len(keys), got)
	}
}
