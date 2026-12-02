package parser_test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/parser"
)

const fullManifest = `format_version: 1
platform: Example OS
software_version: 1.2(3)A
command: show bgp summary
command_stem: show-bgp-summary
provenance:
  generator: hybrid
  model_id: example-model
  model_version: "2026-11"
  generator_version: prompt-7
  gottp_version: v0.3.0
  created: 2026-12-01T10:00:00Z
  accepted: "2026-12-01T11:30:00.5+01:00"
  human_edited: false
  reference_doc:
    name: Example OS command reference
    hash: sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
  previous:
    generator: model
    model_id: example-model
    previous:
      generator: heuristic
samples:
  core-1:
    software_version: 1.2(3)A
    version_source: asserted
    anonymized: true
    anonymizer_rules_version: 1
  core-2.v2:
    software_version: 1.2(4)B
    version_source: asserted
sensitive:
  neighbors.peer_as: asn
  hostname: none
`

// The published JSON Schema must accept exactly what ParseManifest accepts,
// over shared good and bad fixtures.
func TestManifestSchemaAgreesWithDecoder(t *testing.T) {
	schema, err := jsonschema.Compile(parser.ManifestSchema())
	if err != nil {
		t.Fatalf("compile schema: %v", err)
	}
	minimal := strings.Split(goodManifest, "samples:")[0]
	good := map[string]string{
		"good":    goodManifest,
		"full":    fullManifest,
		"minimal": minimal,
	}
	r := func(doc, old, new string) string {
		if !strings.Contains(doc, old) {
			t.Fatalf("fixture edit %q doesn't apply", old)
		}
		return strings.Replace(doc, old, new, 1)
	}
	bad := map[string]string{
		"unknown top field":          goodManifest + "comand: x\n",
		"unknown provenance field":   r(goodManifest, "  human_edited: true\n", "  human_edited: true\n  modle_id: x\n"),
		"unknown sample field":       r(goodManifest, "    version_source: unknown\n", "    version_source: unknown\n    note: x\n"),
		"number for string":          r(goodManifest, "software_version: 1.2(3)A\ncommand", "software_version: 15.2\ncommand"),
		"format_version 2":           r(goodManifest, "format_version: 1", "format_version: 2"),
		"format_version string":      r(goodManifest, "format_version: 1", "format_version: '1'"),
		"missing format_version":     r(goodManifest, "format_version: 1\n", ""),
		"missing platform":           r(goodManifest, "platform: Example OS\n", ""),
		"empty platform":             r(goodManifest, "platform: Example OS", "platform: ''"),
		"platform no alnum":          r(goodManifest, "platform: Example OS", "platform: '***'"),
		"missing command":            r(goodManifest, "command: show interfaces brief\n", ""),
		"missing command_stem":       r(goodManifest, "command_stem: show-interfaces-brief\n", ""),
		"unclean command_stem":       r(goodManifest, "command_stem: show-interfaces-brief", "command_stem: Show_Int"),
		"double dash stem":           r(goodManifest, "command_stem: show-interfaces-brief", "command_stem: show--int"),
		"missing provenance":         r(minimal, "provenance:\n  generator: human\n  gottp_version: v0.3.0\n  created: 2026-12-01T10:00:00Z\n  human_edited: true\n", ""),
		"missing generator":          r(goodManifest, "  generator: human\n", ""),
		"bad generator":              r(goodManifest, "generator: human", "generator: robot"),
		"bad timestamp":              r(goodManifest, "created: 2026-12-01T10:00:00Z", "created: yesterday"),
		"impossible timestamp":       r(goodManifest, "created: 2026-12-01T10:00:00Z", "created: 2026-13-45T99:00:00Z"),
		"uppercase sample name":      r(goodManifest, "  edge-2:\n", "  Edge-2:\n"),
		"date only":                  r(goodManifest, "created: 2026-12-01T10:00:00Z", "created: 2026-12-01"),
		"human_edited string":        r(goodManifest, "human_edited: true", "human_edited: 'true'"),
		"bad reference hash":         r(fullManifest, "hash: sha256:0123", "hash: md5:0123"),
		"reference without name":     r(fullManifest, "    name: Example OS command reference\n", ""),
		"bad previous":               r(fullManifest, "      generator: heuristic", "      generator: robot"),
		"bad version_source":         r(goodManifest, "version_source: unknown", "version_source: guessed"),
		"missing version_source":     r(goodManifest, "    version_source: unknown\n", ""),
		"evidence without file":      r(goodManifest, "    version_evidence: evidence/edge-1.txt\n", ""),
		"file without evidence":      r(fullManifest, "    version_source: asserted\n    anonymized", "    version_source: asserted\n    version_evidence: evidence/v.txt\n    anonymized"),
		"evidence outside evidence/": r(goodManifest, "version_evidence: evidence/edge-1.txt", "version_evidence: samples/edge-1.txt"),
		"unknown with version":       r(goodManifest, "    software_version: unknown\n", "    software_version: 1.2(3)A\n"),
		"anonymized no rules":        r(fullManifest, "    anonymizer_rules_version: 1\n", ""),
		"rules not anonymized":       r(fullManifest, "    anonymized: true\n", ""),
		"rules version zero":         r(fullManifest, "anonymizer_rules_version: 1", "anonymizer_rules_version: 0"),
		"bad sample name":            r(goodManifest, "  edge-2:\n", "  -edge-2:\n"),
		"bad sensitive kind":         r(goodManifest, "interfaces.description: description", "interfaces.description: secretish"),
		"sensitive path with space":  r(goodManifest, "interfaces.description: description", "'interfaces description': description"),
		"samples is a list":          minimal + "samples:\n  - edge-1\n",
	}
	for name, doc := range good {
		if _, err := parser.ParseManifest([]byte(doc)); err != nil {
			t.Errorf("good %q: decoder rejects: %v", name, err)
		}
		if err := validateYAML(schema, doc); err != nil {
			t.Errorf("good %q: schema rejects: %v", name, err)
		}
	}
	for name, doc := range bad {
		if _, err := parser.ParseManifest([]byte(doc)); err == nil {
			t.Errorf("bad %q: decoder accepts", name)
		}
		if err := validateYAML(schema, doc); err == nil {
			t.Errorf("bad %q: schema accepts", name)
		}
	}
}

func validateYAML(s *jsonschema.Schema, doc string) error {
	v, err := jsonschema.FromYAML([]byte(doc))
	if err != nil {
		return err
	}
	return s.Validate(v)
}
