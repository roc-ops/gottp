package cli_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

const sIfaces = "example-os/1-2-3-a/show-interfaces-brief"

// sCmd is sIfaces' command folder, and sUnknown the parser of the
// software version unknown of that command.
const (
	sCmd     = "example-os/commands/show-interfaces-brief"
	sUnknown = "example-os/unknown/show-interfaces-brief"
)

// sampleFile writes a file outside the library and returns its path.
func sampleFile(t *testing.T, name, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func loadParser(t *testing.T, root, dir string) *parser.Parser {
	t.Helper()
	lib, err := library.Load(os.DirFS(root))
	if err != nil {
		t.Fatalf("library doesn't load: %v", err)
	}
	for _, p := range lib.Parsers {
		if p.Dir == dir {
			return p
		}
	}
	t.Fatalf("no parser %s", dir)
	return nil
}

func TestSampleAddWritesTheSample(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "Lab_Edge 2.TXT", "Gi0/2 203.0.113.9 up\n")
	r := run(t, root, "sample", "add", sIfaces, f)
	if r.code != 0 {
		t.Fatalf("sample add: %+v", r)
	}
	// With no --version the sample's software version is unknown: it goes
	// to unknown's parser of the command (ADR 0005).
	p := loadParser(t, root, sUnknown)
	if len(p.Samples) != 1 || p.Samples[0].Name != "lab-edge-2" {
		t.Fatalf("samples = %+v", p.Samples)
	}
	s := p.Samples[0]
	if string(s.Text) != "Gi0/2 203.0.113.9 up\n" || s.Meta.SoftwareVersion != "unknown" || s.Meta.VersionSource != "unknown" || s.Expected != nil {
		t.Errorf("sample = %+v", s)
	}
	if !strings.Contains(r.stdout, "wrote "+filepath.Join(root, sCmd, "samples", "unknown", "lab-edge-2.txt")) {
		t.Errorf("stdout should list the written sample:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "The sample guard passes") {
		t.Errorf("stdout should show the guard's verdict:\n%s", r.stdout)
	}
	for _, n := range listTree(t, root) {
		if strings.Contains(n, ".gottp-") {
			t.Errorf("temporary file left behind: %s", n)
		}
	}
}

// The evidence file is named after the sample, never after the file the
// person gave (which may carry a device's host name).
func TestSampleAddWithEvidence(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge-2.txt", "Gi0/2 203.0.113.9 up\n")
	ev := sampleFile(t, "core-rtr7.example-campus.txt", "Example OS Software, Version 1.2(3)A\n")
	r := run(t, root, "sample", "add", sIfaces, f, "--version", "1.2(3)A", "--evidence", ev)
	if r.code != 0 {
		t.Fatalf("sample add: %+v", r)
	}
	s := loadParser(t, root, sIfaces).Samples[1]
	if s.Meta.VersionSource != "evidence" || s.Meta.VersionEvidence != "evidence/edge-2-version.txt" || string(s.VersionEvidence) != "Example OS Software, Version 1.2(3)A\n" {
		t.Errorf("sample = %+v", s)
	}
	for _, n := range listTree(t, root) {
		if strings.Contains(n, "core-rtr7") {
			t.Errorf("the evidence file's own name reached the library: %s", n)
		}
	}
}

func TestSampleAddAsserted(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "x.txt", "Gi0/2 203.0.113.9 up\n")
	if r := run(t, root, "sample", "add", "--name", "edge-9", "--version", "1.2(4)B", "--asserted", sIfaces, f); r.code != 0 {
		t.Fatalf("sample add: %+v", r)
	}
	s := loadParser(t, root, "example-os/1-2-4-b/show-interfaces-brief").Samples[0]
	if s.Name != "edge-9" || s.Meta.SoftwareVersion != "1.2(4)B" || s.Meta.VersionSource != "asserted" {
		t.Errorf("sample = %+v", s)
	}
}

func TestSampleAddExpectEmpty(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "none.txt", "")
	if r := run(t, root, "sample", "add", sIfaces, f, "--expect-empty"); r.code != 0 {
		t.Fatalf("sample add: %+v", r)
	}
	if s := loadParser(t, root, sUnknown).Samples[0]; !s.Meta.ExpectEmpty.All || len(s.Text) != 0 {
		t.Errorf("sample = %+v", s)
	}
}

// After writing, the guard runs over the new files: findings are listed
// masked, and the command still succeeds (a raw sample may be written).
func TestSampleAddShowsGuardFindingsMasked(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge-2.txt", "Gi0/2 203.0.113.9 up\nsnmp password: Zq7-invented-pw\nmac 02:00:5e:10:00:07\n")
	r := run(t, root, "sample", "add", sIfaces, f)
	if r.code != 0 {
		t.Fatalf("sample add must still exit 0: %+v", r)
	}
	if !strings.Contains(r.stdout, "BLOCK "+sCmd+"/samples/unknown/edge-2.txt") || !strings.Contains(r.stdout, "gottp guard accept") {
		t.Errorf("stdout should list the findings and how to accept them:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout+r.stderr, "Zq7-invented-pw") || strings.Contains(r.stdout+r.stderr, "02:00:5e:10:00:07") {
		t.Errorf("a finding was shown unmasked:\n%s", r.stdout)
	}
	if _, err := os.Stat(filepath.Join(root, sCmd, "samples", "unknown", "edge-2.txt")); err != nil {
		t.Errorf("the sample must be written: %v", err)
	}
}

func TestSampleAddDryRunWritesNothing(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge-2.txt", "Gi0/2 203.0.113.9 up\nsnmp password: Zq7-invented-pw\n")
	before := treeSnapshot(t, root)
	r := run(t, root, "sample", "add", "--dry-run", sIfaces, f)
	if r.code != 0 {
		t.Fatalf("dry run: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("--dry-run wrote:\n%v\n%v", before, after)
	}
	if !strings.Contains(r.stdout, "would write "+filepath.Join(root, sCmd, "samples", "unknown", "edge-2.txt")) || !strings.Contains(r.stdout, "BLOCK ") {
		t.Errorf("dry run should list the files and the guard's findings:\n%s", r.stdout)
	}
}

func TestSampleAddJSON(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge-2.txt", "Gi0/2 203.0.113.9 up\n")
	r := run(t, root, "sample", "add", "--format", "json", sIfaces, f)
	if r.code != 0 {
		t.Fatalf("sample add: %+v", r)
	}
	var out struct {
		Kind          string   `json:"kind"`
		FormatVersion int      `json:"format_version"`
		LibraryID     string   `json:"library_id"`
		DryRun        bool     `json:"dry_run"`
		Files         []string `json:"files"`
		Parser        string   `json:"parser"`
		Sample        string   `json:"sample"`
		Guard         struct {
			Kind     string `json:"kind"`
			Findings []any  `json:"findings"`
		} `json:"guard"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	want := []string{sCmd + "/command.yaml", sCmd + "/samples/unknown/edge-2.txt", "example-os/versions/unknown.yaml"}
	if out.Kind != "sample-add" || out.FormatVersion != 1 || out.LibraryID == "" || out.DryRun || !reflect.DeepEqual(out.Files, want) || out.Sample != "edge-2" || out.Parser != sUnknown || out.Guard.Kind != "guard" {
		t.Errorf("json = %+v\n%s", out, r.stdout)
	}
}

// Every refusal writes nothing and exits 2.
func TestSampleAddRefusalsWriteNothing(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge-2.txt", "Gi0/2 203.0.113.9 up\n")
	empty := sampleFile(t, "empty.txt", "")
	bad := sampleFile(t, "bad.txt", "Gi0/2 \xff up\n")
	ev := sampleFile(t, "ev.txt", "Version 1.2(3)A\n")
	cases := map[string][]string{
		"clash":                 {sIfaces, f, "--name", "edge-1", "--version", "1.2(3)A", "--asserted"},
		"bad name":              {sIfaces, f, "--name", "../escape"},
		"uppercase name":        {sIfaces, f, "--name", "Edge"},
		"name from an odd file": {sIfaces, sampleFile(t, "___.txt", "x 192.0.2.1 up\n")},
		"asserted, no version":  {sIfaces, f, "--asserted"},
		"evidence, no version":  {sIfaces, f, "--evidence", ev},
		"version alone":         {sIfaces, f, "--version", "1.2(3)A"},
		"evidence and asserted": {sIfaces, f, "--version", "1.2(3)A", "--evidence", ev, "--asserted"},
		"empty":                 {sIfaces, empty},
		"not utf-8":             {sIfaces, bad},
		"no such file":          {sIfaces, filepath.Join(t.TempDir(), "missing.txt")},
		"no such evidence":      {sIfaces, f, "--version", "1.2(3)A", "--evidence", filepath.Join(t.TempDir(), "missing.txt")},
		"no such parser":        {"example-os/1-2-3-a/show-nothing", f},
		"a sample id":           {sIfaces + "/samples/edge-1", f},
		"an escaping id":        {"../x/y", f},
		"no file":               {sIfaces},
		"too many":              {sIfaces, f, f},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			before := treeSnapshot(t, root)
			r := run(t, root, append([]string{"sample", "add"}, args...)...)
			if r.code != 2 {
				t.Errorf("exit %d, want 2: %+v", r.code, r)
			}
			if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
				t.Errorf("a refusal wrote:\n%v\n%v", before, after)
			}
		})
	}
}

func TestSampleAddOnABrokenLibrary(t *testing.T) {
	root := newLibrary(t)
	writeTree(t, root, map[string]string{"example-os/1-2-3-a/show-interfaces-brief/stray.txt": "x\n"})
	f := sampleFile(t, "edge-2.txt", "Gi0/2 203.0.113.9 up\n")
	before := treeSnapshot(t, root)
	r := run(t, root, "sample", "add", sIfaces, f)
	if r.code != 2 || !strings.Contains(r.stderr, "stray.txt") {
		t.Errorf("want exit 2 naming the problem: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("wrote into a broken library")
	}
}

const sTemplate = "<group name=\"routes*\">\n{{ prefix | PREFIX }} via {{ next_hop | IP }}\n</group>\n"

func TestParserNew(t *testing.T) {
	root := newLibrary(t)
	tf := sampleFile(t, "t.ttp", sTemplate)
	r := run(t, root, "parser", "new", "--platform", "Invented OS", "--version", "9.0", "--command", "show ip route", "--template", tf)
	if r.code != 0 {
		t.Fatalf("parser new: %+v", r)
	}
	p := loadParser(t, root, "invented-os/9-0/show-ip-route")
	if p.Manifest.Provenance.Generator != "human" || p.Manifest.Provenance.Created == "" || string(p.Template) != sTemplate {
		t.Errorf("parser = %+v", p.Manifest)
	}
	for _, want := range []string{"invented-os/platform.yaml", "invented-os/commands/show-ip-route/command.yaml", "invented-os/commands/show-ip-route/templates.yaml", "invented-os/commands/show-ip-route/templates/1.ttp", "invented-os/versions/9-0.yaml"} {
		if !strings.Contains(r.stdout, "wrote "+filepath.Join(root, filepath.FromSlash(want))) {
			t.Errorf("stdout should list %s:\n%s", want, r.stdout)
		}
	}
	// A second parser on the now existing platform.
	r = run(t, root, "parser", "new", "--platform", "Invented OS", "--version", "9.0", "--command", "show arp", "--template", tf)
	if r.code != 0 || strings.Contains(r.stdout, "platform.yaml") {
		t.Errorf("parser new on an existing platform: %+v", r)
	}
}

func TestParserNewDryRunAndJSON(t *testing.T) {
	root := newLibrary(t)
	tf := sampleFile(t, "t.ttp", sTemplate)
	before := treeSnapshot(t, root)
	r := run(t, root, "parser", "new", "--dry-run", "--format", "json", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ip route", "--template", tf)
	if r.code != 0 {
		t.Fatalf("parser new: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("--dry-run wrote")
	}
	var out struct {
		Kind        string   `json:"kind"`
		DryRun      bool     `json:"dry_run"`
		Files       []string `json:"files"`
		Parser      string   `json:"parser"`
		NewPlatform bool     `json:"new_platform"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	dir := "example-os/1-2-3-a/show-ip-route"
	if out.Kind != "parser-new" || !out.DryRun || out.Parser != dir || out.NewPlatform || !reflect.DeepEqual(out.Files, []string{"example-os/commands/show-ip-route/command.yaml", "example-os/commands/show-ip-route/templates.yaml", "example-os/commands/show-ip-route/templates/1.ttp", "example-os/versions/1-2-3-a.yaml"}) {
		t.Errorf("json = %+v", out)
	}
}

func TestParserNewRefusalsWriteNothing(t *testing.T) {
	root := newLibrary(t)
	tf := sampleFile(t, "t.ttp", sTemplate)
	cases := map[string][]string{
		"existing":          {"--platform", "Example OS", "--version", "1.2(3)A", "--command", "show interfaces brief", "--template", tf},
		"platform mismatch": {"--platform", "EXAMPLE OS", "--version", "1.2(3)A", "--command", "show ip route", "--template", tf},
		"no platform":       {"--version", "1.2(3)A", "--command", "show ip route", "--template", tf},
		"no version":        {"--platform", "Example OS", "--command", "show ip route", "--template", tf},
		"no command":        {"--platform", "Example OS", "--version", "1.2(3)A", "--template", tf},
		"no template":       {"--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ip route"},
		"missing template":  {"--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ip route", "--template", filepath.Join(t.TempDir(), "none.ttp")},
		"bad template":      {"--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ip route", "--template", sampleFile(t, "b.ttp", "<vars include=\"v.yaml\"/>\n<group>\n{{ a }}\n</group>\n")},
		"no folder name":    {"--platform", "Example OS", "--version", "...", "--command", "show ip route", "--template", tf},
		"positional":        {"--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ip route", "--template", tf, "extra"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			before := treeSnapshot(t, root)
			r := run(t, root, append([]string{"parser", "new"}, args...)...)
			if r.code != 2 {
				t.Errorf("exit %d, want 2: %+v", r.code, r)
			}
			if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
				t.Errorf("a refusal wrote:\n%v\n%v", before, after)
			}
		})
	}
}

func TestSampleAddAndParserNewArePersonSteps(t *testing.T) {
	r := run(t, t.TempDir(), "help")
	for _, c := range []string{"sample", "parser"} {
		if !strings.Contains(r.stdout, "  "+c+" ") {
			t.Errorf("help must list %s:\n%s", c, r.stdout)
		}
	}
	for _, s := range []string{"sample add", "parser new"} {
		if !library.IsPersonStep(s) {
			t.Errorf("%s must be a person step", s)
		}
	}
	if r := run(t, t.TempDir(), "sample", "remove"); r.code != 2 {
		t.Errorf("unknown subcommand: %+v", r)
	}
}

// A write that fails part way leaves the library as it was: the new files
// and the folders made for them are removed, and the manifest is never
// written before them.
func TestSampleAddRollsBackAFailedWrite(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge-2.txt", "Gi0/2 203.0.113.9 up\n")
	ev := sampleFile(t, "ev.txt", "Version 1.2(3)A\n")
	before := treeSnapshot(t, root)
	defer cli.SetRenameFile(func(_, _ string) error { return errors.New("disk full") })()
	r := run(t, root, "sample", "add", sIfaces, f, "--version", "1.2(3)A", "--evidence", ev)
	if r.code != 2 || !strings.Contains(r.stderr, "disk full") || !strings.Contains(r.stderr, "nothing was written") {
		t.Errorf("want exit 2 saying nothing was written: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("a failed write left files:\n%v\n%v", before, after)
	}
}

func TestParserNewRollsBackAFailedWrite(t *testing.T) {
	root := newLibrary(t)
	tf := sampleFile(t, "t.ttp", sTemplate)
	before := treeSnapshot(t, root)
	defer cli.SetLinkFile(func(oldpath, newpath string) error {
		if filepath.Base(newpath) == "command.yaml" {
			return errors.New("disk full")
		}
		return os.Link(oldpath, newpath)
	})()
	// Where links fail, createFiles falls back to a rename: fail that too.
	defer cli.SetRenameFile(func(oldpath, newpath string) error {
		if filepath.Base(newpath) == "command.yaml" {
			return errors.New("disk full")
		}
		return os.Rename(oldpath, newpath)
	})()
	r := run(t, root, "parser", "new", "--platform", "Invented OS", "--version", "9.0", "--command", "show ip route", "--template", tf)
	if r.code != 2 || !strings.Contains(r.stderr, "disk full") {
		t.Errorf("want exit 2: %+v", r)
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("a failed write left files or folders:\n%v\n%v", before, after)
	}
}

// A name the sample guard flags (an address, a dotted host name) is
// refused before anything is written or printed: names are shown
// unmasked in paths and messages, so they must not identify a device.
func TestSampleAddRefusesANameTheGuardFlags(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge-2.txt", "Gi0/2 203.0.113.9 up\n")
	cases := map[string][]string{
		"10.20.30.40":           {sIfaces, f, "--name", "10.20.30.40"},
		"core-rtr1.corp-lab.zz": {sIfaces, sampleFile(t, "core-rtr1.corp-lab.zz.txt", "Gi0/2 203.0.113.9 up\n")},
	}
	for raw, args := range cases {
		t.Run(raw, func(t *testing.T) {
			before := treeSnapshot(t, root)
			for _, format := range []string{"text", "json"} {
				r := run(t, root, append([]string{"sample", "add", "--format", format}, args...)...)
				if r.code != 2 || !strings.Contains(r.stderr, "--name") {
					t.Errorf("want exit 2 asking for --name: %+v", r)
				}
				if strings.Contains(r.stdout+r.stderr, raw) || strings.Contains(r.stdout+r.stderr, parser.CleanName(raw)) {
					t.Errorf("the name was shown unmasked: %+v", r)
				}
			}
			if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
				t.Errorf("a refusal wrote")
			}
		})
	}
}

// The guard covers the changed manifest too. A version is new text in it
// and in a new version list, and is a version there (#862): the address
// rules skip it. An address in another field of command.yaml is flagged.
func TestSampleAddGuardsTheManifest(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge-2.txt", "Gi0/2 203.0.113.9 up\n")
	r := run(t, root, "sample", "add", sIfaces, f, "--version", "10.66.77.88", "--asserted")
	if r.code != 0 || !strings.Contains(r.stdout, "The sample guard passes these files: no finding") || strings.Contains(r.stdout, "10.66.77.88") {
		t.Errorf("want the version passed: %+v", r)
	}
	mpath := filepath.Join(root, sCmd, "command.yaml")
	m, err := os.ReadFile(mpath)
	if err != nil {
		t.Fatal(err)
	}
	const entry = "      software_version: 10.66.77.88\n"
	if !strings.Contains(string(m), entry) {
		t.Fatalf("no sample entry %q in:\n%s", entry, m)
	}
	m = []byte(strings.Replace(string(m), entry, entry+"      hardware: 10.66.77.99\n", 1))
	if err := os.WriteFile(mpath, m, 0o644); err != nil {
		t.Fatal(err)
	}
	r = run(t, root, "guard")
	if r.code != 3 || !strings.Contains(r.stdout, "BLOCK example-os/commands/show-interfaces-brief/command.yaml:") || strings.Count(r.stdout, "BLOCK ") != 1 || strings.Contains(r.stdout, "10.66.77.") {
		t.Errorf("want the other field flagged, masked: %+v", r)
	}
}

// Another writer changing the manifest while sample add writes: the sample
// add is refused and rolled back, and the other writer's manifest stays.
func TestSampleAddRefusesAManifestChangedWhileWriting(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge-2.txt", "Gi0/2 203.0.113.9 up\n")
	mpath := filepath.Join(root, sCmd, "command.yaml")
	other, err := os.ReadFile(mpath)
	if err != nil {
		t.Fatal(err)
	}
	other = append(other, []byte("# another writer\n")...)
	defer cli.SetLinkFile(func(oldpath, newpath string) error {
		if err := os.WriteFile(mpath, other, 0o644); err != nil {
			return err
		}
		return os.Link(oldpath, newpath)
	})()
	r := run(t, root, "sample", "add", sIfaces, f)
	if r.code != 2 || !strings.Contains(r.stderr, "changed") {
		t.Errorf("want a refusal: %+v", r)
	}
	if got, _ := os.ReadFile(mpath); string(got) != string(other) {
		t.Errorf("the other writer's manifest was overwritten:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(root, sCmd, "samples", "unknown", "edge-2.txt")); err == nil {
		t.Errorf("the new sample was left behind")
	}
}

// parser new shows the guard's findings in the new files, masked.
func TestParserNewShowsGuardFindings(t *testing.T) {
	root := newLibrary(t)
	tf := sampleFile(t, "t.ttp", "<group name=\"peers*\">\npeer 10.99.88.77 {{ state }}\n</group>\n")
	r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show peers", "--template", tf)
	if r.code != 0 || !strings.Contains(r.stdout, "BLOCK example-os/commands/show-peers/templates/1.ttp") || strings.Contains(r.stdout, "10.99.88.77") {
		t.Errorf("want the template's finding, masked: %+v", r)
	}
	r = run(t, root, "parser", "new", "--format", "json", "--dry-run", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show peers 2", "--template", tf)
	var out struct {
		Guard struct {
			Findings []any `json:"findings"`
		} `json:"guard"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || len(out.Guard.Findings) == 0 || strings.Contains(r.stdout, "10.99.88.77") {
		t.Errorf("json should carry the masked guard result: %v %+v", err, r)
	}
}

// An identity the guard flags would name folders after a device or an
// address: refused, without showing it.
func TestParserNewRefusesAnIdentityTheGuardFlags(t *testing.T) {
	root := newLibrary(t)
	tf := sampleFile(t, "t.ttp", sTemplate)
	before := treeSnapshot(t, root)
	r := run(t, root, "parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ip 10.44.55.66", "--template", tf)
	if r.code != 2 || strings.Contains(r.stdout+r.stderr, "10.44.55.66") || strings.Contains(r.stdout+r.stderr, "10-44-55-66") {
		t.Errorf("want exit 2, masked: %+v", r)
	}
	// A / or \ never skips the guard: each element is scanned.
	for _, c := range []struct{ flag, v, raw string }{
		{"--command", "show x/./rtr1.corp-lab.zz", "rtr1.corp-lab.zz"},
		{"--version", "/rtr1.corp-lab.zz", "rtr1.corp-lab.zz"},
		{"--platform", "/10.1.2.3", "10.1.2.3"},
		{"--command", "ping //10.1.2.3", "10.1.2.3"},
		{"--command", "copy a/../10.1.2.3", "10.1.2.3"},
		{"--command", `copy a\10.1.2.3`, "10.1.2.3"},
	} {
		args := map[string]string{"--platform": "Example OS", "--version": "1.2(3)A", "--command": "show ip route"}
		args[c.flag] = c.v
		r := run(t, root, "parser", "new", "--dry-run", "--platform", args["--platform"], "--version", args["--version"], "--command", args["--command"], "--template", tf)
		if r.code != 2 || !strings.Contains(r.stderr, "names must not identify") || strings.Contains(r.stdout+r.stderr, c.raw) {
			t.Errorf("%s %q: want exit 2, masked: %+v", c.flag, c.v, r)
		}
	}
	if after := treeSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("a refusal wrote")
	}
}

// --name x.txt is told it ends in .txt, before the guard runs.
func TestSampleAddChecksTheNameBeforeTheGuard(t *testing.T) {
	root := newLibrary(t)
	f := sampleFile(t, "edge.txt", "x\n")
	r := run(t, root, "sample", "add", "--name", "x.txt", sIfaces, f)
	if r.code != 2 || !strings.Contains(r.stderr, "ends in .txt") {
		t.Errorf("want the name rule: %+v", r)
	}
}

// A file changed between the engine's read and the write refuses the
// write: the files to write were checked against what the engine read.
func TestPersonStepsRefuseALibraryChangedBeforeTheWrite(t *testing.T) {
	for _, c := range []struct {
		name string
		args func(t *testing.T) []string
	}{
		{"sample add", func(t *testing.T) []string {
			return []string{"sample", "add", "--name", "edge-9", sIfaces, sampleFile(t, "edge.txt", "x\n")}
		}},
		{"parser new", func(t *testing.T) []string {
			return []string{"parser", "new", "--platform", "Example OS", "--version", "1.2(3)A", "--command", "show ip route", "--template", sampleFile(t, "t.ttp", sTemplate)}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := newLibrary(t)
			args := c.args(t)
			var mid []string
			sawLock := false
			defer cli.SetBeforeWrite(func() {
				p := filepath.Join(root, "example-os", "platform.yaml")
				b, err := os.ReadFile(p)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, append(b, "# another writer\n"...), 0o644); err != nil {
					t.Fatal(err)
				}
				// The write lock is held here, and only here.
				for _, e := range treeSnapshot(t, root) {
					if strings.HasPrefix(e, parser.LockFile+" ") {
						sawLock = true
					} else {
						mid = append(mid, e)
					}
				}
			})()
			r := run(t, root, args...)
			if r.code != 2 || !strings.Contains(r.stderr, "changed while gottp "+c.name) {
				t.Errorf("want a refusal: %+v", r)
			}
			if mid == nil {
				t.Fatal("the hook didn't run")
			}
			if !sawLock {
				t.Error("the library's write lock wasn't held while it wrote")
			}
			if after := treeSnapshot(t, root); !reflect.DeepEqual(mid, after) {
				t.Errorf("a refusal wrote:\n%v\n%v", mid, after)
			}
		})
	}
}
