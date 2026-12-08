package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/library"
)

// #660: the command line writes the layout arranged by command directly.

const sharedLib = "../../../../library/testdata/shared-library"

func sharedCopy(t *testing.T) string {
	t.Helper()
	return copyLibrary(t, sharedLib)
}

// export bundle --record writes each published draft's record into
// schema.yaml; a second export reuses the dates and records nothing new.
func TestExportBundleRecord(t *testing.T) {
	released(t, "v0.5.0")
	root := sharedCopy(t)
	out := filepath.Join(t.TempDir(), "bundles")
	// Revision 2 adds a mandatory leaf to revision 1: an incompatible
	// change, which stops the export until a person confirms that
	// revision. The proof still runs.
	r := runIn(t, root, "", "export", "bundle", "--out", out, "--record", "example-os")
	flag := regexp.MustCompile(`--confirm-incompatible (example-os-show-arp@[0-9-]+)`).FindStringSubmatch(r.stderr)
	if r.code != 1 || flag == nil || !strings.Contains(r.stdout, "NOT CONFIRMED") || !strings.Contains(r.stdout, "ok   example-os/2-0/show-arp") {
		t.Fatalf("unconfirmed: %+v", r)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("an unconfirmed export wrote %s: %v", out, err)
	}
	// #677: --raise to incompatible of the revision the classifier calls
	// incompatible already confirms it (a dry run, so nothing is written).
	r = runIn(t, root, "", "export", "bundle", "--out", out, "--dry-run", "--raise", flag[1]+"=incompatible", "example-os")
	if r.code != 0 || !strings.Contains(r.stdout, "2.0.0: an incompatible change, confirmed") || strings.Contains(r.stdout, "raised by a person") {
		t.Fatalf("raised to incompatible, incompatible already: %+v", r)
	}
	// The module alone confirms nothing.
	r = runIn(t, root, "", "export", "bundle", "--out", out, "--record", "--confirm-incompatible", "example-os-show-arp", "example-os")
	if r.code == 0 {
		t.Fatalf("a module-only confirmation: %+v", r)
	}
	r = runIn(t, root, "", "export", "bundle", "--out", out, "--record", "--confirm-incompatible", flag[1], "--confirm-incompatible", "example-os-show-nothing@2026-01-01", "example-os")
	if r.code != 0 || !strings.Contains(r.stderr, "warning: --confirm-incompatible example-os-show-nothing@2026-01-01: the export labels no incompatible revision of that name") || !strings.Contains(r.stdout, "2.0.0: an incompatible change, confirmed") {
		t.Fatalf("export: %+v", r)
	}
	rec := readFile(t, filepath.Join(root, "example-os/commands/show-arp/schema.yaml"))
	rc, err := library.ParseRevisionsConfig([]byte(rec))
	if err != nil || len(rc.Revisions) != 2 || rc.Revisions[1].Label != "1.0.0" || rc.Revisions[2].Label != "2.0.0" || !rc.Revisions[2].Incompatible {
		t.Fatalf("schema.yaml:\n%s\n%v", rec, err)
	}
	if !strings.Contains(r.stdout, "recorded revision 1 of example-os-show-arp") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
	if r := run(t, root, "test"); r.code != 0 {
		t.Fatalf("the recorded library should load and pass: %+v", r)
	}
	// Exported again to a new folder: the recorded dates, nothing new.
	out2 := filepath.Join(t.TempDir(), "bundles")
	r = runIn(t, root, "", "export", "bundle", "--out", out2, "--record", "--format", "json", "example-os")
	// The labels are recorded: no confirmation is asked again.
	if r.code != 0 {
		t.Fatalf("second export: %+v", r)
	}
	var res library.BundleResult
	if err := json.Unmarshal([]byte(r.stdout), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Publications) != 0 || readFile(t, filepath.Join(root, "example-os/commands/show-arp/schema.yaml")) != rec {
		t.Errorf("recorded again: %v", res.Publications)
	}
	for _, m := range res.Platforms[0].Modules {
		for _, rv := range m.Revisions {
			if !strings.Contains(rec, "date: \""+rv.Date+"\"") && !strings.Contains(rec, "date: "+rv.Date) {
				t.Errorf("revision dated %s, not a recorded date:\n%s", rv.Date, rec)
			}
		}
	}
	// Without --record the library isn't touched, and the output says so.
	plain := sharedCopy(t)
	r = runExport(t, plain, "--out", filepath.Join(t.TempDir(), "b"), "--confirm-incompatible", flag[1], "example-os")
	if r.code != 0 || !strings.Contains(r.stdout, "pass --record to record them") {
		t.Errorf("without --record: %+v", r)
	}
}

// sample add --based-on picks the version list a new one starts from.
func TestSampleAddBasedOn(t *testing.T) {
	root := sharedCopy(t)
	sample := sampleFile(t, "lab-9.txt", "192.0.2.20 00:00:5e:00:53:09 Gi0/9\n")
	r := run(t, root, "sample", "add", "--version", "1.5", "--asserted", "example-os/1-0/show-arp", sample)
	if r.code != 0 || !strings.Contains(r.stdout, "version list of example-os/1-5 based on 1.1") || !strings.Contains(r.stdout, "UNAPPROVED example-os/1-5/show-arp") {
		t.Fatalf("nearest: %+v", r)
	}
	r = run(t, root, "sample", "add", "--version", "1.6", "--asserted", "--based-on", "2.0", "--name", "lab-8", "example-os/1-0/show-arp", sample)
	if r.code != 0 || !strings.Contains(r.stdout, "based on 2.0") {
		t.Fatalf("--based-on: %+v", r)
	}
	if got := readFile(t, filepath.Join(root, "example-os/versions/1-6.yaml")); !strings.Contains(got, "schema: 2\n    template: 2\n") {
		t.Errorf("1-6.yaml:\n%s", got)
	}
}

// approve <platform>/commands/<stem>/templates/<n> approves every version
// that uses the template.
func TestApproveATemplate(t *testing.T) {
	released(t, "v0.6.0")
	root := sharedCopy(t)
	r := runIn(t, root, "", "approve", "--yes", "example-os/commands/show-arp/templates/1")
	if r.code != 0 || !strings.Contains(r.stdout, "template example-os/commands/show-arp/templates/1.ttp is used by example-os/1-0/show-arp, example-os/1-1/show-arp") {
		t.Fatalf("approve: %+v", r)
	}
	if got := readFile(t, filepath.Join(root, "example-os/commands/show-arp/templates.yaml")); !strings.Contains(got, "gottp_version: v0.6.0") || strings.Contains(got, "  3:") {
		t.Errorf("templates.yaml:\n%s", got)
	}
	if r := run(t, root, "approve", "example-os/commands/show-arp/templates/9"); r.code == 0 || !strings.Contains(r.stderr, "no version list names") {
		t.Errorf("template 9: %+v", r)
	}
	// S1: new outputs are never approved unattended; answered, they are,
	// and the prompt lists them.
	g := sharedCopy(t)
	os.Remove(filepath.Join(g, "example-os/commands/show-arp/expected/1-1/lab-1.json"))
	if r := runIn(t, g, "", "approve", "--yes", "example-os/commands/show-arp/templates/1"); r.code != 2 || !strings.Contains(r.stderr, "new outputs (example-os/1-1/show-arp: lab-1)") {
		t.Errorf("--yes with a new output: %+v", r)
	}
	if r := runIn(t, g, "", "approve", "--format", "json", "--yes", "example-os/commands/show-arp/templates/1"); r.code != 2 {
		t.Errorf("json with a new output: %+v", r)
	}
	r = runIn(t, g, "yes\n", "approve", "example-os/commands/show-arp/templates/1")
	if r.code != 0 || !strings.Contains(r.stderr, "with the new outputs of example-os/1-1/show-arp: lab-1") {
		t.Errorf("answered: %+v", r)
	}
	// A changed approved output is refused, pointing to the parser.
	h := sharedCopy(t)
	p := filepath.Join(h, "example-os/commands/show-arp/expected/1-1/lab-1.json")
	os.WriteFile(p, []byte(strings.Replace(readFile(t, p), "Gi0/2", "Gi9/9", 1)), 0o644)
	if r := runIn(t, h, "", "approve", "--yes", "example-os/commands/show-arp/templates/1"); r.code != 2 || !strings.Contains(r.stderr, "gottp approve example-os/1-1/show-arp") {
		t.Errorf("a changed output: %+v", r)
	}
}

// schema infer on a shared template is held to the shared-change rule.
func TestSchemaInferNewNumber(t *testing.T) {
	root := sharedCopy(t)
	// 1.1's sample has a second line 1.0's lacks: a schema inferred from
	// 1.0 alone that 1.1 still validates against goes in place; this
	// checks only that the flag is accepted and the rule runs.
	r := run(t, root, "schema", "infer", "--replace", "--new-number", "--revision", "2026-12-01", "example-os/1-0/show-arp")
	if r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if r := run(t, root, "test"); r.code != 0 {
		t.Errorf("after: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, "example-os/commands/show-arp")); err != nil {
		t.Fatal(err)
	}
}

// MCP save_parser: a change to a template 1.0 and 1.1 share that breaks
// 1.1 is refused, naming 1.1; new_number saves it as a new template for
// 1.0 only, and template 1 stays as it was for 1.1. template_number
// addresses the template itself.
func TestMCPSaveParserSharedChange(t *testing.T) {
	root := sharedCopy(t)
	old := readFile(t, filepath.Join(root, "example-os/commands/show-arp/templates/1.ttp"))
	breaks11 := strings.Replace(old, "{{ interface }}", `{{ interface | re("Gi0/[01]") }}`, 1)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	args := map[string]any{"platform": "Example OS", "software_version": "1.0", "command": "show arp", "template": breaks11}
	r := call(t, cs, "save_parser", args)
	if !r.isError || !strings.Contains(r.text, "may not reach example-os/1-1/show-arp (fails; provenance change)") || !strings.Contains(r.text, "new_number") {
		t.Fatalf("refusal: %+v", r)
	}
	if readFile(t, filepath.Join(root, "example-os/commands/show-arp/templates/1.ttp")) != old {
		t.Fatal("refused, but written")
	}
	args["new_number"] = true
	if r := call(t, cs, "save_parser", args); r.isError || r.data["saved"] != true {
		t.Fatalf("new_number: %+v", r)
	}
	lib, err := library.Load(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	if got := lib.RealPath("example-os/1-1/show-arp/template.ttp"); got != "example-os/commands/show-arp/templates/1.ttp" || readFile(t, filepath.Join(root, got)) != old {
		t.Errorf("1.1 is on %s", got)
	}
	if got := lib.RealPath("example-os/1-0/show-arp/template.ttp"); got != "example-os/commands/show-arp/templates/3.ttp" || readFile(t, filepath.Join(root, got)) != breaks11 {
		t.Errorf("1.0 is on %s", got)
	}

	// Addressed by number: template 2, used by 2.0 only.
	two := readFile(t, filepath.Join(root, "example-os/commands/show-arp/templates/2.ttp"))
	r = call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "command": "show arp", "template_number": 2, "template": strings.Replace(two, "{{ interface }}", "{{ interface | WORD }}", 1)})
	if r.isError || r.data["path"] != "example-os/2-0/show-arp" {
		t.Fatalf("template_number: %+v", r)
	}
	if r := call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "software_version": "1.0", "command": "show arp", "template_number": 2, "template": two}); !r.isError || !strings.Contains(r.text, "doesn't use template 2") {
		t.Errorf("a version that doesn't use it: %+v", r)
	}
	// A template more than one version uses needs software_version.
	g := sharedCopy(t)
	gs := connect(t, cli.MCPConfig{Library: g, AllowWrite: true})
	if r := call(t, gs, "save_parser", map[string]any{"platform": "Example OS", "command": "show arp", "template_number": 1, "template": old}); !r.isError || !strings.Contains(r.text, "give software_version") {
		t.Errorf("template 1, two users: %+v", r)
	}
	if r := call(t, cs, "save_parser", map[string]any{"platform": "Example OS", "command": "show arp", "template": two}); !r.isError || !strings.Contains(r.text, "give software_version, or template_number") {
		t.Errorf("neither: %+v", r)
	}
}
