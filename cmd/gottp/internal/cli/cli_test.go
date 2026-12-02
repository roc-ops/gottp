package cli_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/library"
)

type result struct {
	code           int
	stdout, stderr string
}

// run runs the CLI in-process with dir as the working folder.
func run(t *testing.T, dir string, args ...string) result {
	t.Helper()
	var out, errb bytes.Buffer
	code := cli.Run(context.Background(), cli.Invocation{
		Args:   args,
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errb,
		Dir:    dir,
	})
	return result{code, out.String(), errb.String()}
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, data := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// listTree returns every path under root, sorted, without contents.
func listTree(t *testing.T, root string) []string {
	t.Helper()
	names := treeSnapshot(t, root)
	for i, n := range names {
		names[i], _, _ = strings.Cut(n, " sha256:")
	}
	return names
}

// treeSnapshot lists every path under root, sorted, each file with the
// SHA-256 of its contents, so a rewrite shows as a change.
func treeSnapshot(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		entry := filepath.ToSlash(rel)
		if !d.IsDir() {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			entry += fmt.Sprintf(" sha256:%x", sha256.Sum256(b))
		}
		out = append(out, entry)
		return nil
	})
	sort.Strings(out)
	return out
}

// newLibrary makes a library with `gottp init` and adds one platform and
// one parser to it.
func newLibrary(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "lib")
	if r := run(t, filepath.Dir(root), "init", "--name", "example-parsers", "lib"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	writeTree(t, root, map[string]string{
		"example-os/platform.yaml": "platform: Example OS\n",
		"example-os/1-2-3-a/show-interfaces-brief/manifest.yaml": `format_version: 1
platform: Example OS
software_version: 1.2(3)A
command: show interfaces brief
command_stem: show-interfaces-brief
provenance:
  generator: human
samples:
  edge-1:
    software_version: 1.2(3)A
    version_source: asserted
`,
		"example-os/1-2-3-a/show-interfaces-brief/template.ttp":       "{{ name }} {{ ip }} {{ status }}\n",
		"example-os/1-2-3-a/show-interfaces-brief/samples/edge-1.txt": "Gi0/0 192.0.2.1 up\nGi0/1 198.51.100.2 down\n",
	})
	return root
}

func TestInitWritesALibrary(t *testing.T) {
	parent := t.TempDir()
	r := run(t, parent, "init", "--name", "my parsers", "--description", "Invented", "new-lib")
	if r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	root := filepath.Join(parent, "new-lib")
	if got := listTree(t, root); strings.Join(got, " ") != ". library.yaml" {
		t.Fatalf("files written: %v", got)
	}
	lib, err := library.Load(os.DirFS(root))
	if err != nil {
		t.Fatalf("new library doesn't load: %v", err)
	}
	if lib.Config.Name != "my parsers" || lib.Config.Description != "Invented" {
		t.Fatalf("config: %+v", lib.Config)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(lib.Config.ID) {
		t.Fatalf("id %q is not a fresh UUID", lib.Config.ID)
	}
	if !strings.Contains(r.stdout, "library.yaml") {
		t.Fatalf("stdout doesn't name the file: %q", r.stdout)
	}
	// A second library gets its own id.
	run(t, parent, "init", "other")
	other, err := library.Load(os.DirFS(filepath.Join(parent, "other")))
	if err != nil {
		t.Fatal(err)
	}
	if other.Config.ID == lib.Config.ID {
		t.Fatal("two libraries share an id")
	}
	if other.Config.Name != "other" {
		t.Fatalf("default name = %q, want the folder name", other.Config.Name)
	}
}

func TestInitIntoCurrentFolderWithOnlyDotfiles(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{".git/HEAD": "ref: refs/heads/main\n"})
	if r := run(t, dir, "init"); r.code != 0 {
		t.Fatalf("init: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "library.yaml")); err != nil {
		t.Fatal(err)
	}
}

func TestInitRefusesNonEmptyFolder(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"notes.txt": "keep me\n"})
	r := run(t, dir, "init", "--name", "x")
	if r.code != 2 {
		t.Fatalf("exit %d, want 2: %+v", r.code, r)
	}
	if !strings.Contains(r.stderr, "not empty") {
		t.Fatalf("stderr: %q", r.stderr)
	}
	if got := listTree(t, dir); strings.Join(got, " ") != ". notes.txt" {
		t.Fatalf("init wrote files: %v", got)
	}
}

func TestInitNeverOverwritesALibrary(t *testing.T) {
	root := newLibrary(t)
	before, _ := os.ReadFile(filepath.Join(root, "library.yaml"))
	if r := run(t, root, "init"); r.code != 2 {
		t.Fatalf("exit %d, want 2", r.code)
	}
	after, _ := os.ReadFile(filepath.Join(root, "library.yaml"))
	if !bytes.Equal(before, after) {
		t.Fatal("library.yaml changed")
	}
}

func TestInitRefusesInsideALibrary(t *testing.T) {
	root := newLibrary(t)
	r := run(t, root, "init", "example-os/nested")
	if r.code != 2 || !strings.Contains(r.stderr, "inside the library") {
		t.Fatalf("want exit 2 for a library inside a library: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, "example-os", "nested")); !os.IsNotExist(err) {
		t.Fatal("init created the folder")
	}
}

func TestInitDryRunWritesNothing(t *testing.T) {
	parent := t.TempDir()
	r := run(t, parent, "init", "--dry-run", "--name", "x", "new-lib")
	if r.code != 0 {
		t.Fatalf("init --dry-run: %+v", r)
	}
	if got := listTree(t, parent); strings.Join(got, " ") != "." {
		t.Fatalf("dry run wrote: %v", got)
	}
	if !strings.Contains(r.stdout, "library.yaml") || !strings.Contains(r.stdout, "would write") {
		t.Fatalf("dry run doesn't list the files it would write: %q", r.stdout)
	}
	r = run(t, parent, "init", "--dry-run", "--format", "json", "--name", "x", "new-lib")
	var out struct {
		DryRun bool     `json:"dry_run"`
		Files  []string `json:"files"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil || !out.DryRun || len(out.Files) != 1 || out.Files[0] != "library.yaml" {
		t.Fatalf("json dry run: %q (%v)", r.stdout, err)
	}
	if got := listTree(t, parent); strings.Join(got, " ") != "." {
		t.Fatalf("dry run wrote: %v", got)
	}
}

func TestInfoFindsLibraryByWalkingUp(t *testing.T) {
	root := newLibrary(t)
	sub := filepath.Join(root, "example-os", "1-2-3-a", "show-interfaces-brief", "samples")
	r := run(t, sub, "info")
	if r.code != 0 {
		t.Fatalf("info: %+v", r)
	}
	digest, err := library.Digest(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"example-parsers", digest, "format_version", "example-os/1-2-3-a", "1.2(3)A"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("info text lacks %q:\n%s", want, r.stdout)
		}
	}

	r = run(t, sub, "info", "--format", "json")
	if r.code != 0 {
		t.Fatalf("info json: %+v", r)
	}
	want, err := library.ReadInfo(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	var got library.Info
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatalf("info json: %v\n%s", err, r.stdout)
	}
	gj, _ := json.Marshal(got)
	wj, _ := json.Marshal(want)
	if !bytes.Equal(gj, wj) {
		t.Fatalf("info json = %s\nwant %s", gj, wj)
	}
	if again := run(t, sub, "info", "--format", "json"); again.stdout != r.stdout {
		t.Fatal("info json differs between runs")
	}
}

func TestInfoWithLibraryFlag(t *testing.T) {
	root := newLibrary(t)
	elsewhere := t.TempDir()
	rel, err := filepath.Rel(elsewhere, root)
	if err != nil {
		t.Fatal(err)
	}
	if r := run(t, elsewhere, "info", "--library", rel); r.code != 0 {
		t.Fatalf("info --library relative: %+v", r)
	}
	if r := run(t, elsewhere, "info", "--library", root); r.code != 0 {
		t.Fatalf("info --library absolute: %+v", r)
	}
	r := run(t, elsewhere, "info", "--library", filepath.Join(root, "example-os"))
	if r.code != 2 || !strings.Contains(r.stderr, "library.yaml") {
		t.Fatalf("--library pointing below the root: %+v", r)
	}
}

func TestInfoWithoutLibrary(t *testing.T) {
	r := run(t, t.TempDir(), "info")
	if r.code != 2 || !strings.Contains(r.stderr, "no library.yaml") {
		t.Fatalf("want exit 2 and a hint: %+v", r)
	}
}

func TestInfoOnBrokenLibraryExits2(t *testing.T) {
	root := newLibrary(t)
	writeTree(t, root, map[string]string{"example-os/1-2-3-a/stray.txt": "x\n"})
	r := run(t, root, "info")
	if r.code != 2 {
		t.Fatalf("exit %d, want 2: %+v", r.code, r)
	}
	if !strings.Contains(r.stderr, "example-os/1-2-3-a/stray.txt: unexpected file") {
		t.Fatalf("stderr doesn't name the file: %q", r.stderr)
	}
	if r.stdout != "" {
		t.Fatalf("stdout on failure: %q", r.stdout)
	}
}

func TestInvocationErrorsExit2(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{},
		{"no-such-command"},
		{"info", "--format", "xml"},
		{"info", "--no-such-flag"},
		{"init", "a", "b"},
		{"version", "extra"},
	} {
		if r := run(t, dir, args...); r.code != 2 {
			t.Errorf("%v: exit %d, want 2 (%+v)", args, r.code, r)
		}
	}
}

func TestHelpExits0(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}, {"info", "-h"}} {
		r := run(t, t.TempDir(), args...)
		if r.code != 0 || !strings.Contains(r.stdout+r.stderr, "Usage") {
			t.Errorf("%v: %+v", args, r)
		}
	}
}

func TestVersion(t *testing.T) {
	r := run(t, t.TempDir(), "version")
	if r.code != 0 || !strings.HasPrefix(r.stdout, "gottp ") {
		t.Fatalf("version: %+v", r)
	}
	r = run(t, t.TempDir(), "version", "--format", "json")
	var v struct {
		Version string `json:"version"`
		Go      string `json:"go"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &v); err != nil || v.Version == "" || !strings.HasPrefix(v.Go, "go") {
		t.Fatalf("version json: %q (%v)", r.stdout, err)
	}
}

func removeFile(root, rel string) error {
	return os.Remove(filepath.Join(root, filepath.FromSlash(rel)))
}
