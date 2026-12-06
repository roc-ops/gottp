package cli_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
)

// #612: a dotted host name and a bare MAC on a sample line no template line
// matches are values the pattern layer finds, so gottp reduce leaves them to
// the anonymizer, which gives them fakes of their shape: a dotted name
// keeping its top-level domain, and 12 bare hex digits. Neither original is
// printed.
func TestReduceAnonymizesTextHostNamesAndBareMACs(t *testing.T) {
	isolateConfig(t)
	root, samples := parseLibrary(t)
	file := reduceSample(t, samples, map[int]string{7: "peer core1.acme-cable.net chassis 3c22fb102030"})
	r := run(t, root, "reduce", parseParser, file)
	if r.code != 0 {
		t.Fatalf("reduce: %+v", r)
	}
	if strings.Contains(r.stdout+r.stderr, "core1") || strings.Contains(r.stdout+r.stderr, "acme-cable") || strings.Contains(r.stdout+r.stderr, "3c22fb102030") {
		t.Fatalf("an original is printed: %+v", r)
	}
	if !regexp.MustCompile(`^[a-z]+ [a-z]+[0-9]\.[a-z]+-[a-z]+\.net [a-z]+ [0-9a-f]{12}\n$`).MatchString(r.stdout) {
		t.Fatalf("the reduced line doesn't keep the shapes: %q", r.stdout)
	}
}

// Under gottp mcp --anonymize, a dotted host name and a bare MAC a sample
// holds in variables the guard doesn't know by name are replaced, by fakes
// of their shape, in every reply.
func TestMCPAnonymizeTextHostNamesAndBareMACs(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{
		hostsDir + "/template.ttp":       "<group name=\"peers*\">\npeer {{ peer | re(\"\\\\S+\") }} chassis {{ chassis | re(\"[0-9a-f]{12}\") }}\n</group>\n",
		hostsDir + "/samples/edge-1.txt": "peer core1.acme-cable.net chassis 3c22fb102030\n",
	})
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
	for _, c := range []toolCall{
		{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}},
		{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}},
	} {
		r := call(t, cs, c.tool, c.args)
		if r.isError {
			t.Fatalf("%s: %s", c.tool, r.text)
		}
		for _, orig := range []string{"core1", "acme-cable", "3c22fb102030"} {
			if strings.Contains(r.text, orig) {
				t.Errorf("%s holds %q:\n%s", c.tool, orig, r.text)
			}
		}
		if !regexp.MustCompile(`[a-z]+[0-9]\.[a-z]+-[a-z]+\.net`).MatchString(r.text) || !regexp.MustCompile(`[^0-9a-f][0-9a-f]{12}[^0-9a-f]`).MatchString(r.text) {
			t.Errorf("%s doesn't hold fakes of the shapes:\n%s", c.tool, r.text)
		}
	}
}
