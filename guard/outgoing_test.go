package guard_test

import (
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
