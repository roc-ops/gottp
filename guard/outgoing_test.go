package guard_test

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// CheckFiles scopes a finding in an outgoing file to the library files it
// was made from: an acceptance of one of them, or of their parser, covers
// it; another parser's doesn't.
func TestCheckFilesScopesToSources(t *testing.T) {
	const value = "10.20.30.40"
	accept := func(scope string) []byte {
		return []byte("format_version: 1\naccepted:\n  - value: " + value + "\n    kind: ipv4\n    scope: " + scope +
			"\n    reason: lab address\n    accepted_by: Example Person\n    accepted_at: 2026-12-01T10:00:00Z\n")
	}
	lib := fstest.MapFS{
		"library.yaml":             {Data: []byte("format_version: 1\n")},
		"p/1/a/manifest.yaml":      {Data: []byte("x\n")},
		"p/1/a/guard.yaml":         {Data: accept("schema.yang")},
		"p/1/b/manifest.yaml":      {Data: []byte("x\n")},
		"p/1/b/guard.yaml":         {Data: accept("parser")},
		"p/1/c/manifest.yaml":      {Data: []byte("x\n")},
		".git/objects/ignored.txt": {Data: []byte(value)},
	}
	text := []byte("container x {\n  description \"edge " + value + "\";\n}\n")
	for name, tc := range map[string]struct {
		sources []string
		passed  bool
	}{
		"the file accepted":        {[]string{"p/1/a/schema.yang"}, true},
		"another file of a":        {[]string{"p/1/a/template.ttp"}, false},
		"parser b accepts it all":  {[]string{"p/1/b/template.ttp"}, true},
		"parser c accepts nothing": {[]string{"p/1/c/schema.yang"}, false},
		"no source":                {nil, false},
	} {
		res, err := guard.CheckFiles(lib, []guard.Outgoing{{Path: "out/x.yang", Data: text, Sources: tc.sources}})
		if tc.passed != (err == nil) || res.Passed != tc.passed {
			t.Errorf("%s: passed %v (%v), want %v", name, res.Passed, err, tc.passed)
		}
		if !tc.passed {
			if b, ok := guard.IsBlocked(err); !ok || len(b.Findings) != 1 || b.Findings[0].File != "out/x.yang" || b.Findings[0].Line != 2 {
				t.Errorf("%s: findings %+v", name, b)
			}
		}
	}

	// A library-scope acceptance covers every outgoing file.
	lib["guard.yaml"] = &fstest.MapFile{Data: accept("library")}
	if res, err := guard.CheckFiles(lib, []guard.Outgoing{{Path: "out/x.yang", Data: text}}); err != nil || res.Accepted != 1 {
		t.Errorf("library acceptance: %v %+v", err, res)
	}

	// A template's variables are not secrets; a schema's key is not a
	// secret line.
	clean := []guard.Outgoing{
		{Path: "t.ttp", Data: []byte("password {{ password }}\n")},
		{Path: "s.yang", Data: []byte("list l {\n  key name;\n}\n")},
	}
	if res, err := guard.CheckFiles(lib, clean); err != nil {
		t.Errorf("clean files blocked: %+v", res.Findings)
	}

	// Sources in two parsers are refused.
	if _, err := guard.CheckFiles(lib, []guard.Outgoing{{Path: "x", Data: text, Sources: []string{"p/1/a/x", "p/1/b/x"}}}); err == nil {
		t.Error("sources in two parsers should be refused")
	}
}

// A file made from identical files of several parsers (a shared schema
// bundle revision) is given once per parser: its finding is reported once
// and accepted only when every parser's acceptances cover it.
func TestCheckFilesSharedFile(t *testing.T) {
	const value = "10.20.30.40"
	accept := []byte("format_version: 1\naccepted:\n  - value: " + value + "\n    kind: ipv4\n    scope: parser\n" +
		"    reason: lab address\n    accepted_by: Example Person\n    accepted_at: 2026-12-01T10:00:00Z\n")
	lib := fstest.MapFS{
		"library.yaml":        {Data: []byte("format_version: 1\n")},
		"p/1/a/manifest.yaml": {Data: []byte("x\n")},
		"p/1/a/guard.yaml":    {Data: accept},
		"p/2/a/manifest.yaml": {Data: []byte("x\n")},
	}
	text := []byte("container x {\n  description \"edge " + value + "\";\n}\n")
	shared := func() []guard.Outgoing {
		return []guard.Outgoing{
			{Path: "out/m@2026-12-01.yang", Data: text, Sources: []string{"p/1/a/schema.yang"}},
			{Path: "out/m@2026-12-01.yang", Data: text, Sources: []string{"p/2/a/schema.yang"}},
		}
	}
	res, err := guard.CheckFiles(lib, shared())
	b, ok := guard.IsBlocked(err)
	if !ok || len(b.Findings) != 1 || res.Files != 1 {
		t.Fatalf("one parser's acceptance should not cover the shared file: %v %+v", err, res)
	}
	lib["p/2/a/guard.yaml"] = &fstest.MapFile{Data: accept}
	if res, err := guard.CheckFiles(lib, shared()); err != nil || res.Accepted != 1 || res.Files != 1 {
		t.Errorf("both parsers accept it: %v %+v", err, res)
	}
	// The same path with other data is refused.
	two := shared()
	two[1].Data = []byte("other\n")
	if _, err := guard.CheckFiles(lib, two); err == nil {
		t.Error("one path with two contents should be refused")
	}
}

// A YANG file name, <module>@<revision>.yang (RFC 7950 5.2), is not an
// email; an address with a date-like domain of another kind still is.
func TestCheckFilesYANGFileNameIsNoEmail(t *testing.T) {
	lib := fstest.MapFS{"library.yaml": {Data: []byte("format_version: 1\n")}}
	files := []guard.Outgoing{{Path: "b/yang/example-os-show-arp@2026-11-15.yang", Data: []byte("module example-os-show-arp {\n}\n")},
		{Path: "b/bundle.yaml", Data: []byte("file: yang/example-os-show-arp@2026-11-15.yang\n")}}
	if res, err := guard.CheckFiles(lib, files); err != nil {
		t.Errorf("a YANG file name flagged: %+v", res.Findings)
	}
	if _, err := guard.CheckFiles(lib, []guard.Outgoing{{Path: "x.txt", Data: []byte("ops@2026-11-15.kilo-corp.com\n")}}); err == nil {
		t.Error("an email should still be found")
	}
}

// #526 in a schema bundle (CheckFiles): an outgoing file made from a
// parser's files is checked for the values its samples hold, and the
// parser's acceptances cover a copy.
func TestCheckFilesFindsSampleValues(t *testing.T) {
	fs := sensitiveLib("", nil)
	out := []guard.Outgoing{
		{Path: "bundle/x/template.ttp", Data: []byte("<doc>\nfrom kilo-core-5\n</doc>\n"), Sources: []string{pdir + "/template.ttp"}},
		{Path: "bundle/x/schema.json", Data: []byte(`{"description": "seen on Kilo-Core-5"}`), Sources: []string{pdir + "/schema.yang"}},
	}
	res, err := guard.CheckFiles(fs, out)
	var b *guard.Blocked
	if !errors.As(err, &b) || len(res.Findings) != 2 {
		t.Fatalf("not blocked: %v %v", err, summary(res))
	}
	for _, f := range res.Findings {
		if f.Kind != guard.KindHostname || f.Layer != guard.LayerField {
			t.Errorf("finding %v", summary(res))
		}
	}
	if res.Findings[0].File != "bundle/x/schema.json" || res.Findings[0].Pointer != "/description" {
		t.Errorf("json finding %v", summary(res))
	}
	if res.Findings[1].File != "bundle/x/template.ttp" || res.Findings[1].Line != 2 || res.Findings[1].Column != 6 {
		t.Errorf("template finding %v", summary(res))
	}
	// A file with no source, or one whose parser's samples hold no such
	// value, passes.
	if _, err := guard.CheckFiles(fs, []guard.Outgoing{{Path: "README.md", Data: []byte("kilo-core-5\n")}}); err != nil {
		t.Errorf("no source: %v", err)
	}
	fs[pdir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("kilo-core-5", guard.KindHostname, "parser")))}
	if _, err := guard.CheckFiles(fs, out); err != nil {
		t.Errorf("accepted: %v", err)
	}
}
