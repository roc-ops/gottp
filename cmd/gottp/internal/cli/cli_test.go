package cli_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
	"gopkg.in/yaml.v3"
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

// In a library (root holds library.yaml), a file given at a parser
// folder's path, "<platform>/<software_version>/<command_stem>/...", is a
// file of the library's view: it is placed in the library's own layout
// (library.Writeback), as gottp's steps write a parser.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	var view []parser.File
	direct := map[string]string{}
	for p, data := range files {
		parts := strings.SplitN(p, "/", 4)
		if len(parts) == 4 && parts[1] != library.CommandsDir && parts[1] != library.VersionsDir && !strings.HasPrefix(parts[0], ".") {
			view = append(view, parser.File{Path: p, Data: []byte(data)})
			continue
		}
		direct[p] = data
	}
	writeFlat(t, root, direct)
	if len(view) == 0 {
		return
	}
	if _, err := os.Stat(filepath.Join(root, library.LibraryFile)); err != nil {
		flat := map[string]string{}
		for _, f := range view {
			flat[f.Path] = string(f.Data)
		}
		writeFlat(t, root, flat)
		return
	}
	sort.Slice(view, func(i, j int) bool { return view[i].Path < view[j].Path })
	groups := map[string][]parser.File{}
	var dirs []string
	for _, f := range view {
		parts := strings.SplitN(f.Path, "/", 4)
		d := strings.Join(parts[:3], "/")
		if groups[d] == nil {
			dirs = append(dirs, d)
		}
		groups[d] = append(groups[d], f)
	}
	for _, d := range dirs {
		real, err := library.Writeback(os.DirFS(root), groups[d], library.WritebackOptions{InMemory: true})
		if err != nil {
			// A test's deliberately broken manifest: placed as it is,
			// so the library refuses it with the same problem.
			placeBroken(t, root, groups[d])
			continue
		}
		flat := map[string]string{}
		for _, f := range real {
			flat[f.Path] = string(f.Data)
		}
		writeFlat(t, root, flat)
	}
}

// writeFlat writes files under root at the paths given.
func writeFlat(t *testing.T, root string, files map[string]string) {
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
	sub := realFile(t, root, "example-os", "1-2-3-a", "show-interfaces-brief", "samples")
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
	writeTree(t, root, map[string]string{"example-os/commands/show-interfaces-brief/stray.txt": "x\n"})
	r := run(t, root, "info")
	if r.code != 2 {
		t.Fatalf("exit %d, want 2: %+v", r.code, r)
	}
	if !strings.Contains(r.stderr, "example-os/commands/show-interfaces-brief/stray.txt: unexpected file") {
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

// removeFile removes a file of the library at root, given at its own
// path or as a file of its view (a parser's sample, say).
func removeFile(root, rel string) error {
	lib, _ := library.Load(os.DirFS(root))
	return os.Remove(filepath.Join(root, filepath.FromSlash(lib.RealPath(rel))))
}

// viewPath joins a path of the library's view (a parser id and the parts
// of a file in its parser folder).
func viewPath(parts ...string) string {
	return path.Clean(filepath.ToSlash(filepath.Join(parts...)))
}

// realFile is the file on disk a path of the library at root's view
// (library.Library.View) comes from: a parser's sample, approved output,
// template and so on, in the library's own layout.
func realFile(t *testing.T, root string, parts ...string) string {
	t.Helper()
	lib, _ := library.Load(os.DirFS(root))
	return filepath.Join(root, filepath.FromSlash(lib.RealPath(viewPath(parts...))))
}

// viewRead reads a file of the library at root's view: a parser folder's
// file as the library puts it together (its manifest.yaml from
// command.yaml and templates.yaml, say).
func viewRead(t *testing.T, root string, parts ...string) string {
	t.Helper()
	lib, _ := library.Load(os.DirFS(root))
	b, err := fs.ReadFile(lib.View(), viewPath(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// viewParser loads a parser of the library at root as put together in
// its view.
func viewParser(root, dir string) (*parser.Parser, error) {
	lib, _ := library.Load(os.DirFS(root))
	return parser.Load(lib.View(), dir)
}

// replaceInView edits a file of the library at root's view (a parser's
// manifest.yaml, say) and writes it back in the library's own layout.
func replaceInView(t *testing.T, root, p, old, new string) {
	t.Helper()
	s := viewRead(t, root, p)
	if !strings.Contains(s, old) {
		t.Fatalf("%s doesn't hold %q:\n%s", p, old, s)
	}
	writeTree(t, root, map[string]string{p: strings.Replace(s, old, new, 1)})
}

// appendView adds text to the end of a file of the library at root's view.
func appendView(t *testing.T, root, p, text string) {
	t.Helper()
	writeTree(t, root, map[string]string{p: viewRead(t, root, p) + text})
}

// removeParser takes the parser id out of the library at root: its
// command leaves its software version's list, and when no list names the
// command any more, its folder goes too.
func removeParser(t *testing.T, root, id string) {
	t.Helper()
	parts := strings.Split(id, "/")
	list := filepath.Join(root, parts[0], library.VersionsDir, parts[1]+".yaml")
	data, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	vl, err := library.ParseVersionList(data)
	if err != nil {
		t.Fatal(err)
	}
	delete(vl.Commands, parts[2])
	out, err := yaml.Marshal(vl)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, out, 0o644); err != nil {
		t.Fatal(err)
	}
	lists, _ := filepath.Glob(filepath.Join(root, parts[0], library.VersionsDir, "*.yaml"))
	for _, l := range lists {
		data, _ := os.ReadFile(l)
		if v, err := library.ParseVersionList(data); err == nil {
			if _, ok := v.Commands[parts[2]]; ok {
				return
			}
		}
	}
	if err := os.RemoveAll(filepath.Join(root, parts[0], library.CommandsDir, parts[2])); err != nil {
		t.Fatal(err)
	}
}

// writeViewFile writes a file of the library at root's view (a parser's
// template.ttp, say) into the library's own layout; nil data removes a
// parser's schema.yang.
func writeViewFile(root, p string, data []byte, _ ...os.FileMode) error {
	real, err := library.Writeback(os.DirFS(root), []parser.File{{Path: p, Data: data}}, library.WritebackOptions{InMemory: true})
	if err != nil {
		return err
	}
	for _, f := range real {
		full := filepath.Join(root, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, f.Data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// placeBroken places parser files whose manifest doesn't validate in the
// library's own layout, key by key and without checking: the command's
// fields go to command.yaml, the samples' entries (as written, bad keys
// and all) under the software version folder, provenance to templates.yaml
// (template 1), and the version list names the command. A test that
// writes a broken manifest gets a library that refuses it the same way.
func placeBroken(t *testing.T, root string, view []parser.File) {
	t.Helper()
	flat := map[string]string{}
	for _, f := range view {
		parts := strings.SplitN(f.Path, "/", 4)
		plat, ver, stem, rel := parts[0], parts[1], parts[2], parts[3]
		cdir := plat + "/" + library.CommandsDir + "/" + stem
		switch {
		case rel == parser.ManifestFile:
			var doc yaml.Node
			if err := yaml.Unmarshal(f.Data, &doc); err != nil || len(doc.Content) != 1 {
				t.Fatalf("placing %s: %v", f.Path, err)
			}
			cmd := &yaml.Node{Kind: yaml.MappingNode}
			tmpl := &yaml.Node{Kind: yaml.MappingNode}
			m := doc.Content[0]
			for i := 0; i+1 < len(m.Content); i += 2 {
				k, v := m.Content[i], m.Content[i+1]
				switch k.Value {
				case "format_version", "platform", "software_version":
				case "provenance":
					tmpl.Content = append(tmpl.Content, k, v)
				case "samples":
					cmd.Content = append(cmd.Content, k, &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: ver}, v}})
				default:
					cmd.Content = append(cmd.Content, k, v)
				}
			}
			c, _ := yaml.Marshal(cmd)
			tm, _ := yaml.Marshal(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: "templates"}, {Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!int", Value: "1"}, tmpl}}}})
			flat[cdir+"/"+library.CommandFile] = string(c)
			flat[cdir+"/"+library.TemplatesFile] = string(tm)
			list := filepath.Join(root, plat, library.VersionsDir, ver+".yaml")
			b, err := os.ReadFile(list)
			if err != nil {
				sv := ver
				for i := 0; i+1 < len(m.Content); i += 2 {
					if m.Content[i].Value == "software_version" {
						sv = m.Content[i+1].Value
					}
				}
				b, _ = yaml.Marshal(map[string]any{"software_version": sv, "commands": map[string]any{}})
				b = []byte(strings.Replace(string(b), "commands: {}\n", "commands:\n", 1))
			}
			if vl, err := library.ParseVersionList(b); err != nil || vl.Commands[stem].Template == 0 {
				flat[plat+"/"+library.VersionsDir+"/"+ver+".yaml"] = strings.Replace(string(b), "commands:\n", "commands:\n  "+stem+":\n    template: 1\n", 1)
			}
		case rel == parser.TemplateFile:
			flat[cdir+"/templates/1.ttp"] = string(f.Data)
		default:
			first, rest, _ := strings.Cut(rel, "/")
			flat[cdir+"/"+first+"/"+ver+"/"+rest] = string(f.Data)
		}
	}
	writeFlat(t, root, flat)
}
