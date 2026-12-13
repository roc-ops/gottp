package library_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/roc-ops/gottp/library"
	gparser "github.com/roc-ops/gottp/parser"
)

// exampleLibrary is the editor's example library, a library of
// single-command (format_version 1) parsers.
const exampleLibrary = "../editor/testdata/example-library"

// The golden file was made by the gottp before multi-input parsers
// (format_version 2) existed; set GOTTP_UPDATE_GOLDEN=1 to rewrite it.
// One change since, on purpose: template allowlist version 3 (input=,
// #477 slice 2) is the latest, so a human-made parser that records no
// allowlist version is checked against it and its results say
// allowlist_version 3 (version 3 allows a single-command parser exactly
// what version 2 does), and now version 4 (#561), which adds only legend
// lookups and named regexes, which these templates don't use. And one
// more (#621): every failure carries a fingerprint, and every failure
// report a combined fingerprint and a template_digest. And (#624): every
// failing sample and its failure report carries a classification, unknown
// here, as the library predates the records that could prove more. And
// (#470): an empty (0-byte) sample parses to [] as in Python TTP, so the
// v1 edge library's core-2 sample has [] as its approved output in place
// of [{}]. And (#868): every check result carries warning_count and
// passed_with_warnings, and the test result its warning counts and
// passed_with_warnings, all 0 or false here.
const exampleGolden = "testdata/example-library.golden.json"

// v1EdgeLibrary is a library of single-command parsers with a sample
// marked expect_empty: true and a broken parser, so the golden file pins
// how they marshal and which problems they give.
const (
	v1EdgeLibrary = "testdata/v1-edge-library"
	v1EdgeGolden  = "testdata/v1-edge-library.golden.json"
)

// A library of single-command parsers loads, and tests, exactly as it did
// before multi-input parsers: the same parsers, manifests, samples, files
// and problems, and the same test result, byte for byte.
func TestExampleLibraryLoadsAsBefore(t *testing.T) {
	for _, c := range []struct{ root, golden string }{
		{exampleLibrary, exampleGolden},
		{v1EdgeLibrary, v1EdgeGolden},
	} {
		t.Run(filepath.Base(c.root), func(t *testing.T) {
			got := renderLibrary(t, c.root)
			if os.Getenv("GOTTP_UPDATE_GOLDEN") != "" {
				if err := os.WriteFile(c.golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(c.golden)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("the library loads or tests differently from before:\n%s", got)
			}
		})
	}
}

func renderLibrary(t *testing.T, root string) []byte {
	t.Helper()
	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	fsys := os.DirFS(abs)
	lib, err := library.Load(fsys)
	var le *gparser.LoadError
	if err != nil && !errors.As(err, &le) {
		t.Fatalf("load: %v", err)
	}
	hash := func(b []byte) string {
		if b == nil {
			return ""
		}
		h := sha256.Sum256(b)
		return hex.EncodeToString(h[:])
	}
	type sample struct {
		Name, Path, Text, Meta, ExpectedPath, Expected, EvidencePath, Evidence string
	}
	type parser struct {
		Dir, Manifest, ManifestData, Template, Schema string
		Samples                                       []sample
	}
	var out struct {
		Platforms []string
		Parsers   []parser
		Problems  []string `json:",omitempty"`
		Test      json.RawMessage
	}
	if le != nil {
		for _, p := range le.Problems {
			out.Problems = append(out.Problems, p.Path+": "+p.Message)
		}
	}
	for _, p := range lib.Platforms {
		out.Platforms = append(out.Platforms, p.Dir)
	}
	for _, p := range lib.Parsers {
		m, err := yaml.Marshal(p.Manifest)
		if err != nil {
			t.Fatal(err)
		}
		r := parser{Dir: p.Dir, Manifest: string(m), ManifestData: hash(p.ManifestData), Template: hash(p.Template), Schema: hash(p.Schema)}
		for _, s := range p.Samples {
			meta, err := yaml.Marshal(s.Meta)
			if err != nil {
				t.Fatal(err)
			}
			r.Samples = append(r.Samples, sample{s.Name, s.Path, hash(s.Text), string(meta), s.ExpectedPath, hash(s.Expected), s.VersionEvidencePath, hash(s.VersionEvidence)})
		}
		out.Parsers = append(out.Parsers, r)
	}
	res, err := library.Test(fsys, &library.TestOptions{GottpVersion: "v0.0.0-golden", Parallelism: 1})
	if err != nil {
		t.Fatal(err)
	}
	if out.Test, err = json.Marshal(res); err != nil {
		t.Fatal(err)
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}
