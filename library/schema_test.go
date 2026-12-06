package library_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

func validateYAML(s *jsonschema.Schema, doc string) error {
	v, err := jsonschema.FromYAML([]byte(doc))
	if err != nil {
		return err
	}
	return s.Validate(v)
}

// The published JSON Schemas must accept exactly what the strict decoders
// accept, over shared good and bad fixtures.
func TestSchemasAgreeWithDecoders(t *testing.T) {
	r := func(doc, old, new string) string {
		if !strings.Contains(doc, old) {
			t.Fatalf("fixture edit %q doesn't apply", old)
		}
		return strings.Replace(doc, old, new, 1)
	}
	type set struct {
		schema    []byte
		decode    func([]byte) error
		good, bad map[string]string
	}
	const platformYAML = "platform: Example OS\ndisplay_name: Example OS (invented)\nschema:\n  namespace_base: urn:example:os\n"
	sets := map[string]set{
		"library.yaml": {
			schema: library.LibrarySchema(),
			decode: func(b []byte) error { _, err := library.ParseConfig(b); return err },
			good: map[string]string{
				"full":    libraryYAML,
				"minimal": "format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: x\n",
			},
			bad: map[string]string{
				"unknown field":        libraryYAML + "version: 2\n",
				"unknown schema field": r(libraryYAML, "  namespace_base:", "  namespace: x\n  namespace_base:"),
				"format_version 2":     r(libraryYAML, "format_version: 1", "format_version: 2"),
				"no format_version":    r(libraryYAML, "format_version: 1\n", ""),
				"no id":                r(libraryYAML, "id: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\n", ""),
				"bad id":               r(libraryYAML, "id: 5f0c6a8e", "id: 5f0c6a8"),
				"upper id":             r(libraryYAML, "id: 5f0c6a8e", "id: 5F0C6A8E"),
				"no name":              r(libraryYAML, "name: example-parsers\n", ""),
				"empty name":           r(libraryYAML, "name: example-parsers", "name: ''"),
				"number name":          r(libraryYAML, "name: example-parsers", "name: 42"),
				"null description":     r(libraryYAML, "description: Invented parsers for tests.", "description:"),
				"space in namespace":   r(libraryYAML, "urn:example:parsers", "urn:example parsers"),
				"empty namespace":      r(libraryYAML, "urn:example:parsers", "''"),
				"a list":               "- format_version: 1\n",
				"empty schema block":   "format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: x\nschema: {}\n",
			},
		},
		"platform.yaml": {
			schema: library.PlatformSchema(),
			decode: func(b []byte) error { _, err := library.ParsePlatformConfig(b); return err },
			good: map[string]string{
				"full":    platformYAML,
				"minimal": "platform: Example OS\n",
			},
			bad: map[string]string{
				"unknown field":      platformYAML + "vendor: x\n",
				"no platform":        "display_name: x\n",
				"platform no alnum":  "platform: '--'\n",
				"number platform":    "platform: 7\n",
				"unknown schema key": r(platformYAML, "  namespace_base:", "  prefix: x\n  namespace_base:"),
				"bad namespace":      r(platformYAML, "urn:example:os", "''"),
			},
		},
	}
	for file, s := range sets {
		schema, err := jsonschema.Compile(s.schema)
		if err != nil {
			t.Fatalf("%s: compile schema: %v", file, err)
		}
		for name, doc := range s.good {
			if err := s.decode([]byte(doc)); err != nil {
				t.Errorf("%s good %q: decoder rejects: %v", file, name, err)
			}
			if err := validateYAML(schema, doc); err != nil {
				t.Errorf("%s good %q: schema rejects: %v", file, name, err)
			}
		}
		for name, doc := range s.bad {
			if err := s.decode([]byte(doc)); err == nil {
				t.Errorf("%s bad %q: decoder accepts", file, name)
			}
			if err := validateYAML(schema, doc); err == nil {
				t.Errorf("%s bad %q: schema accepts", file, name)
			}
		}
	}
}

// Every YAML file of the good library fixture passes its schema.
func TestGoodLibraryFixturePassesSchemas(t *testing.T) {
	ls, _ := jsonschema.Compile(library.LibrarySchema())
	ps, _ := jsonschema.Compile(library.PlatformSchema())
	ms, _ := jsonschema.Compile(parser.ManifestSchema())
	for name, f := range goodLibrary() {
		var err error
		switch {
		case name == "library.yaml":
			err = validateYAML(ls, string(f.Data))
		case strings.HasSuffix(name, "/platform.yaml"):
			err = validateYAML(ps, string(f.Data))
		case strings.HasSuffix(name, "/manifest.yaml"):
			err = validateYAML(ms, string(f.Data))
		default:
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
