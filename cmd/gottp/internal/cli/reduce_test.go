package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/parser"
)

// reduceSample is a sample of parseLibrary's parser with one unmatched line
// among good ones.
func reduceSample(t *testing.T, dir string, special map[int]string) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < 12; i++ {
		if s, ok := special[i]; ok {
			b.WriteString(s + "\n")
			continue
		}
		fmt.Fprintf(&b, "Gi0/%d 192.0.2.%d up\n", i, i+1)
	}
	p := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

var totalRe = regexp.MustCompile(`^Total: \d\d interfaces\n$`)

func TestReducePrintsTheReducedSample(t *testing.T) {
	root, samples := parseLibrary(t)
	file := reduceSample(t, samples, map[int]string{7: "Total: 12 interfaces"})
	before := treeSnapshot(t, root)
	r := run(t, root, "reduce", parseParser, file)
	// "Total" and "interfaces" are vocabulary words; the number, on a line
	// no template line matches, is a fake of its shape.
	if r.code != 0 || !totalRe.MatchString(r.stdout) {
		t.Fatalf("reduce: %+v", r)
	}
	if !strings.Contains(r.stderr, "unmatched-line") || !strings.Contains(r.stderr, "fp1:") || !strings.Contains(r.stderr, "1 of 12 lines") {
		t.Fatalf("stderr: %s", r.stderr)
	}
	if !reflect.DeepEqual(before, treeSnapshot(t, root)) {
		t.Fatal("reduce wrote to the library")
	}

	r = run(t, root, "reduce", "--format", "json", parseParser, file)
	if r.code != 0 {
		t.Fatalf("reduce --format json: %+v", r)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	s, err := jsonschema.Compile(parser.ResultSchema())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(doc); err != nil {
		t.Fatalf("doesn't fit the result schema: %v\n%s", err, r.stdout)
	}
	if doc["kind"] != "reduce" || !totalRe.MatchString(fmt.Sprint(doc["input"])) || doc["lines_before"] != float64(12) || doc["library_id"] == nil {
		t.Fatalf("result: %s", r.stdout)
	}
}

func TestReduceGate2AndFingerprint(t *testing.T) {
	root, samples := parseLibrary(t)
	file := reduceSample(t, samples, map[int]string{3: "Total: 12 interfaces", 9: "Gi0/9 192.0.2.10 testing"})
	r := run(t, root, "reduce", parseParser, file)
	if r.code != 1 || !strings.Contains(r.stderr, "more than one failure") || !strings.Contains(r.stderr, "fp1:") {
		t.Fatalf("two failures, no fingerprint: %+v", r)
	}
	r = run(t, root, "parse", "--format", "json", parseParser, file)
	var pr parser.ParseResult
	if err := json.Unmarshal([]byte(r.stdout), &pr); err != nil || pr.Sample.Gate2 == nil || len(pr.Sample.Gate2.Failures) == 0 {
		t.Fatalf("parse: %v %s", err, r.stdout)
	}
	fp := pr.Sample.Gate2.Failures[0].Fingerprint
	r = run(t, root, "reduce", "--fingerprint", fp, parseParser, file)
	if r.code != 0 || r.stdout != "Gi0/9 192.0.2.10 testing\n" || !strings.Contains(r.stderr, fp) {
		t.Fatalf("reduce --fingerprint: %+v", r)
	}
}

func TestReduceBudgetFlag(t *testing.T) {
	root, samples := parseLibrary(t)
	file := reduceSample(t, samples, map[int]string{7: "Total: 12 interfaces"})
	r := run(t, root, "reduce", "--budget", "1", parseParser, file)
	if r.code != 0 || strings.Count(r.stdout, "\n") != 12 || !strings.Contains(r.stderr, "budget of 1 parses ran out") {
		t.Fatalf("reduce --budget 1: %+v", r)
	}
	if r := run(t, root, "reduce", "--budget", "0", parseParser, file); r.code != 2 {
		t.Fatalf("--budget 0: %+v", r)
	}
}

func TestReduceGuardBlock(t *testing.T) {
	root, samples := parseLibrary(t)
	tmpl := filepath.Join(root, parseParser, "template.ttp")
	data, err := os.ReadFile(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmpl, append([]byte("<!-- from 10.20.30.40 -->\n"), data...), 0o644); err != nil {
		t.Fatal(err)
	}
	file := reduceSample(t, samples, map[int]string{7: "Total: 12 interfaces"})
	r := run(t, root, "reduce", parseParser, file)
	if r.code != 3 || r.stdout != "" || strings.Contains(r.stderr, "10.20.30.40") {
		t.Fatalf("want a guard block, nothing printed: %+v", r)
	}
}

func TestReduceMultiInput(t *testing.T) {
	root := filepath.Join(t.TempDir(), "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	dir := "example-os/1-2-3-a/interfaces-with-version/"
	writeTree(t, root, map[string]string{
		"example-os/platform.yaml": "platform: Example OS\n",
		dir + "manifest.yaml":      "format_version: 2\nplatform: Example OS\nsoftware_version: 1.2(3)A\nname: interfaces with version\ncommand_stem: interfaces-with-version\ninputs:\n  interfaces: show interfaces brief\n  version: show version\nprovenance:\n  generator: human\n",
		dir + "template.ttp":       "<group name=\"interfaces*\" input=\"interfaces\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n<group name=\"ver\" input=\"version\">\nExample OS Software, Version {{ version }}\n{{ hostname }} uptime is {{ uptime | ORPHRASE }}\n</group>\n",
	})
	caps := t.TempDir()
	writeTree(t, caps, map[string]string{
		"if.txt":  "Gi0/0 192.0.2.1 up\ntruncated\nGi0/1 192.0.2.2 up\n",
		"ver.txt": "Example OS Software, Version 1.2(3)A\nlab-rtr-alpha uptime is 3 days\n",
	})
	r := run(t, root, "reduce", "example-os/1-2-3-a/interfaces-with-version", "--input", "interfaces="+filepath.Join(caps, "if.txt"), "--input", "version="+filepath.Join(caps, "ver.txt"))
	if r.code != 0 || !regexp.MustCompile(`^--- input interfaces\n[a-z]{9}\n--- input version\n$`).MatchString(r.stdout) || strings.Contains(r.stdout, "truncated") || !strings.Contains(r.stderr, "doesn't need input version") {
		t.Fatalf("reduce: %+v", r)
	}
}
