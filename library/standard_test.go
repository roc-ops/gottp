package library_test

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// The standard model of these tests is the invented, OpenConfig-style
// module set of parser/testdata/standard (see parser/standard_test.go).
const (
	exTypes      = "ex-types@2024-01-10.yang"
	exInterfaces = "ex-interfaces@2024-02-01.yang"
	exDev        = "ex-interfaces-dev@2024-03-01.yang"
)

const stdTemplate = `<group name="interface*" yang="ex-interfaces:interfaces/interface">
Interface {{ name }}
<group name="config">
  config name {{ name }} mtu {{ mtu | to_int }}
</group>
<group name="state">
  state name {{ name }} {{ oper-status }} mtu {{ mtu | to_int }} address {{ address }}
<group name="counters">
  counters in {{ in-octets | to_int }} out {{ out-octets | to_int }}
</group>
</group>
</group>
`

const stdSample = `Interface eth0
  config name eth0 mtu 1500
  state name eth0 UP mtu 1500 address 192.0.2.1
  counters in 1234 out 5678
`

func stdModule(t *testing.T, file string) []byte {
	t.Helper()
	b, err := os.ReadFile("../parser/testdata/standard/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func stdPin(t *testing.T, files ...string) []parser.StandardModule {
	t.Helper()
	var out []parser.StandardModule
	for _, f := range files {
		name, rev, _ := strings.Cut(strings.TrimSuffix(f, ".yang"), "@")
		out = append(out, parser.StandardModule{Name: name, Revision: rev, SHA256: parser.ModuleSHA256(stdModule(t, f))})
	}
	return out
}

func bindingYAML(n string, b []parser.StandardModule) string {
	s := "  " + n + ":\n    modules:\n"
	for _, m := range parser.SortedBinding(b) {
		s += "      - name: " + m.Name + "\n        revision: " + m.Revision + "\n        sha256: " + m.SHA256 + "\n"
	}
	return s
}

// stdLibrary is a library with one command, show interfaces, bound to
// ex-interfaces (binding 1, its modules in yang/) for software version
// 1.0, which has one sample. With approved, the sample's output is
// approved.
func stdLibrary(t *testing.T, approved bool) fstest.MapFS {
	t.Helper()
	cdir := "example-os/commands/show-interfaces"
	f := fstest.MapFS{
		"library.yaml":                   {Data: []byte(libraryYAML)},
		"example-os/platform.yaml":       {Data: []byte("platform: Example OS\n")},
		"yang/" + exTypes:                {Data: stdModule(t, exTypes)},
		"yang/" + exInterfaces:           {Data: stdModule(t, exInterfaces)},
		"example-os/versions/1-0.yaml":   {Data: []byte("software_version: \"1.0\"\ncommands:\n  show-interfaces:\n    binding: 1\n    template: 1\n")},
		cdir + "/command.yaml":           {Data: []byte("command: show interfaces\ncommand_stem: show-interfaces\nsamples:\n  1-0:\n    edge-1:\n      software_version: \"1.0\"\n      version_source: asserted\n")},
		cdir + "/templates.yaml":         {Data: []byte(templatesYAML)},
		cdir + "/templates/1.ttp":        {Data: []byte(stdTemplate)},
		cdir + "/bindings.yaml":          {Data: []byte("bindings:\n" + bindingYAML("1", stdPin(t, exTypes, exInterfaces)))},
		cdir + "/samples/1-0/edge-1.txt": {Data: []byte(stdSample)},
	}
	if approved {
		lib, err := library.Load(f)
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		res, err := lib.Parsers[0].Parse("edge-1", []byte(stdSample), nil)
		if err != nil || !res.Passed {
			t.Fatalf("parse: %v %+v", err, res)
		}
		f[cdir+"/expected/1-0/edge-1.json"] = &fstest.MapFile{Data: res.Output}
	}
	return f
}

func wantProblem(t *testing.T, err error, path, text string) {
	t.Helper()
	var le *parser.LoadError
	if !errors.As(err, &le) {
		t.Fatalf("want a load error, got %v", err)
	}
	for _, p := range le.Problems {
		if p.Path == path && strings.Contains(p.Message, text) {
			return
		}
	}
	t.Fatalf("want a problem at %s saying %q, got %v", path, text, le)
}

func TestStandardLibraryPasses(t *testing.T) {
	f := stdLibrary(t, true)
	lib, err := library.Load(f)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	p := lib.Parsers[0]
	if !p.Bound() || len(p.Manifest.Binding) != 2 || p.Schema != nil {
		t.Fatalf("want the parser bound to 2 modules, with no schema: %+v", p.Manifest.Binding)
	}
	res, err := library.Test(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed {
		t.Fatalf("want the test run to pass: %+v %+v", res.Problems, res.Parsers)
	}
	s := res.Parsers[0].Samples[0]
	if s.Gate2 == nil || !s.Gate2.Passed || s.Compare == nil || !s.Compare.Passed {
		t.Fatalf("want gate 2 and the compare to run and pass: %+v", s)
	}
}

func TestStandardLibrarySuppliedModules(t *testing.T) {
	f := stdLibrary(t, true)
	delete(f, "yang/"+exTypes)
	delete(f, "yang/"+exInterfaces)
	res, err := library.Test(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed || !strings.Contains(failureRules(res.Parsers[0]), parser.RuleStandardModuleMissing) {
		t.Fatalf("want %s without the modules, got %s", parser.RuleStandardModuleMissing, failureRules(res.Parsers[0]))
	}
	supplied := fstest.MapFS{exTypes: {Data: stdModule(t, exTypes)}, exInterfaces: {Data: stdModule(t, exInterfaces)}}
	res, err = library.Test(f, &library.TestOptions{YANGDirs: []fs.FS{supplied}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed {
		t.Fatalf("want the run to pass with the modules supplied: %s", failureRules(res.Parsers[0]))
	}
	// The supplied folder is never part of the library: its digest is
	// the same with and without it, and a zip export doesn't hold it.
	d1, _ := library.Digest(f)
	if res.LibraryDigest != d1 {
		t.Errorf("the digest changed with a supplied folder")
	}
}

func failureRules(c parser.CheckResult) string {
	var out []string
	for _, f := range c.Failures {
		out = append(out, f.Rule+": "+f.Message)
	}
	for _, s := range c.Samples {
		for _, st := range []*parser.StepResult{&s.Gate1, s.Gate2, s.Compare} {
			if st == nil {
				continue
			}
			for _, f := range st.Failures {
				out = append(out, f.Rule+": "+f.Message)
			}
		}
	}
	return strings.Join(out, "\n")
}

func TestStandardLibrarySchemaAndBindingIsLoadError(t *testing.T) {
	f := stdLibrary(t, false)
	replaceIn(f, "example-os/versions/1-0.yaml", "    binding: 1\n", "    binding: 1\n    schema: 1\n")
	_, err := library.Load(f)
	wantProblem(t, err, "example-os/versions/1-0.yaml", "never both")
}

func TestStandardLibraryUnknownBinding(t *testing.T) {
	f := stdLibrary(t, false)
	replaceIn(f, "example-os/versions/1-0.yaml", "binding: 1", "binding: 2")
	_, err := library.Load(f)
	wantProblem(t, err, "example-os/versions/1-0.yaml", "binding 2 doesn't exist")
}

func TestStandardLibraryBadBindings(t *testing.T) {
	f := stdLibrary(t, false)
	replaceIn(f, "example-os/commands/show-interfaces/bindings.yaml", "revision: 2024-01-10", "revision: 2024-1-10")
	_, err := library.Load(f)
	wantProblem(t, err, "example-os/commands/show-interfaces/bindings.yaml", "revision")
}

func TestStandardLibraryYANGFolder(t *testing.T) {
	f := stdLibrary(t, false)
	f["yang/ex-types.yang"] = &fstest.MapFile{Data: []byte("module ex-types {}\n")}
	f["yang/sub/x@2024-01-01.yang"] = &fstest.MapFile{Data: []byte("module x {}\n")}
	_, err := library.Load(f)
	wantProblem(t, err, "yang/ex-types.yang", "<module>@<revision>.yang")
	wantProblem(t, err, "yang/sub", "<module>@<revision>.yang")

	// The digest covers yang/: a changed module is a new digest.
	f = stdLibrary(t, false)
	d1, err := library.Digest(f)
	if err != nil {
		t.Fatal(err)
	}
	f["yang/"+exTypes] = &fstest.MapFile{Data: append(stdModule(t, exTypes), '\n')}
	if d2, _ := library.Digest(f); d1 == d2 {
		t.Error("the library digest doesn't cover yang/")
	}

	// The guard scans yang/ like any other file.
	f = stdLibrary(t, false)
	f["yang/"+exTypes] = &fstest.MapFile{Data: []byte(strings.Replace(string(stdModule(t, exTypes)), "Initial revision.", "Initial revision. Lab server 10.20.30.40.", 1))}
	lib, _ := library.Load(f)
	if _, err := fs.ReadFile(lib.GuardView(), "yang/"+exTypes); err != nil {
		t.Fatalf("the guard view doesn't hold yang/%s: %v", exTypes, err)
	}
	rep, err := guard.Scan(lib.GuardView(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, fi := range rep.Findings {
		if fi.File == "yang/"+exTypes {
			found = true
		}
	}
	if !found {
		t.Errorf("want a guard finding in yang/%s: %+v", exTypes, rep.Findings)
	}
}

func TestStandardLibraryApproveKeepsBinding(t *testing.T) {
	f := stdLibrary(t, false)
	res, err := library.Approve(f, mustID(t, "example-os/1-0/show-interfaces/samples/edge-1"), library.ApproveOptions{GottpVersion: "v0.3.0", Accepted: stampAt})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed {
		t.Fatalf("want approve to pass: %+v", res)
	}
	for _, file := range res.Files {
		if strings.HasSuffix(file.Path, "bindings.yaml") {
			t.Errorf("approve wrote %s: a binding never changes on approve", file.Path)
		}
		if strings.HasSuffix(file.Path, "versions/1-0.yaml") {
			t.Errorf("approve rewrote the version list:\n%s", file.Data)
		}
	}
}

// TestStandardLibraryNewBindingNumber: a write that gives one software
// version another binding makes a new number; the other version, and
// binding 1, don't move.
func TestStandardLibraryNewBindingNumber(t *testing.T) {
	f := stdLibrary(t, true)
	cdir := "example-os/commands/show-interfaces"
	f["example-os/versions/2-0.yaml"] = &fstest.MapFile{Data: []byte("software_version: \"2.0\"\ncommands:\n  show-interfaces:\n    binding: 1\n    template: 1\n")}
	replaceIn(f, cdir+"/command.yaml", "samples:\n", "samples:\n  2-0:\n    edge-1:\n      software_version: \"2.0\"\n      version_source: asserted\n")
	f[cdir+"/samples/2-0/edge-1.txt"] = &fstest.MapFile{Data: []byte(stdSample)}
	f[cdir+"/expected/2-0/edge-1.json"] = f[cdir+"/expected/1-0/edge-1.json"]
	f["yang/"+exDev] = &fstest.MapFile{Data: stdModule(t, exDev)}
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	m, err := parser.ParseManifest(viewFile(f, "example-os/2-0/show-interfaces/manifest.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m.Binding = stdPin(t, exTypes, exInterfaces, exDev)
	_ = lib
	out, err := library.Writeback(f, []parser.File{{Path: "example-os/2-0/show-interfaces/manifest.yaml", Data: encodeYAML(m)}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, o := range out {
		got[o.Path] = string(o.Data)
	}
	b := got[cdir+"/bindings.yaml"]
	if b == "" || !strings.Contains(b, "  1:\n") || !strings.Contains(b, "  2:\n") || !strings.Contains(b, "ex-interfaces-dev") {
		t.Fatalf("want binding 2 added next to binding 1:\n%s", b)
	}
	before, _ := library.ParseBindingsConfig(f[cdir+"/bindings.yaml"].Data)
	after, _ := library.ParseBindingsConfig([]byte(b))
	if !parser.SameBinding(before.Bindings[1].Modules, after.Bindings[1].Modules) {
		t.Error("binding 1 changed: a binding number never changes once written")
	}
	if !strings.Contains(got["example-os/versions/2-0.yaml"], "binding: 2") {
		t.Errorf("want 2.0 repointed at binding 2:\n%s", got["example-os/versions/2-0.yaml"])
	}
	if _, moved := got["example-os/versions/1-0.yaml"]; moved {
		t.Errorf("1.0's list was written, though the write didn't name it:\n%s", got["example-os/versions/1-0.yaml"])
	}

	// A write that takes the same binding back reuses number 1.
	m.Binding = stdPin(t, exInterfaces, exTypes)
	out, err = library.Writeback(f, []parser.File{{Path: "example-os/2-0/show-interfaces/manifest.yaml", Data: encodeYAML(m)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range out {
		if strings.HasSuffix(o.Path, "bindings.yaml") {
			t.Errorf("an identical binding was written again:\n%s", o.Data)
		}
	}
}

func TestBind(t *testing.T) {
	f := stdLibrary(t, true)
	cdir := "example-os/commands/show-interfaces"
	// An unbound version 2.0 of the same template, and no bindings yet.
	delete(f, cdir+"/bindings.yaml")
	replaceIn(f, "example-os/versions/1-0.yaml", "    binding: 1\n", "")
	delete(f, "yang/"+exTypes)
	delete(f, "yang/"+exInterfaces)
	f["example-os/versions/2-0.yaml"] = &fstest.MapFile{Data: []byte("software_version: \"2.0\"\ncommands:\n  show-interfaces:\n    template: 1\n")}
	dir := fstest.MapFS{
		exTypes:      {Data: stdModule(t, exTypes)},
		exInterfaces: {Data: stdModule(t, exInterfaces)},
		exDev:        {Data: stdModule(t, exDev)},
		"README.md":  {Data: []byte("not a module\n")},
	}
	res, err := library.Bind(f, mustID(t, "example-os/1-0/show-interfaces"), library.BindOptions{Modules: []string{"ex-interfaces"}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if res.Binding != 1 || !res.New || !parser.SameBinding(res.Modules, stdPin(t, exTypes, exInterfaces)) {
		t.Fatalf("want new binding 1 of ex-interfaces and its import ex-types: %+v", res)
	}
	for _, file := range res.Files {
		if strings.HasPrefix(file.Path, "yang/") {
			t.Errorf("bind without Store wrote %s", file.Path)
		}
		if file.Path == "example-os/versions/2-0.yaml" {
			t.Errorf("bind moved 2.0, which it didn't name")
		}
		f[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	if !strings.Contains(string(f["example-os/versions/1-0.yaml"].Data), "binding: 1") {
		t.Fatalf("want 1.0 pointed at binding 1:\n%s", f["example-os/versions/1-0.yaml"].Data)
	}
	// Checked with the module folder supplied, it passes.
	tr, err := library.Test(f, &library.TestOptions{Paths: []string{"example-os/1-0"}, YANGDirs: []fs.FS{dir}})
	if err != nil || !tr.Passed {
		t.Fatalf("want 1.0 to pass bound: %v %s", err, failureRules(tr.Parsers[0]))
	}

	// The same modules for 2.0: the same number.
	res, err = library.Bind(f, mustID(t, "example-os/2-0/show-interfaces"), library.BindOptions{Modules: []string{"ex-interfaces@2024-02-01"}, Dir: dir, Store: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Binding != 1 || res.New {
		t.Fatalf("want binding 1 again: %+v", res)
	}
	stored := 0
	for _, file := range res.Files {
		if strings.HasPrefix(file.Path, "yang/") {
			stored++
		}
		f[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	if stored != 2 {
		t.Errorf("want Store to put 2 modules in yang/, got %d", stored)
	}

	// With the deviation module: a new number for 2.0 only.
	res, err = library.Bind(f, mustID(t, "example-os/2-0/show-interfaces"), library.BindOptions{Modules: []string{"ex-interfaces", "ex-interfaces-dev"}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if res.Binding != 2 || !res.New || len(res.Modules) != 3 {
		t.Fatalf("want new binding 2 of three modules: %+v", res)
	}
	for _, file := range res.Files {
		if file.Path == "example-os/versions/1-0.yaml" {
			t.Errorf("bind moved 1.0, which it didn't name")
		}
	}
}

func TestBindRefuses(t *testing.T) {
	f := stdLibrary(t, false)
	id := mustID(t, "example-os/1-0/show-interfaces")
	other := strings.Replace(string(stdModule(t, exTypes)), "revision 2024-01-10", "revision 2024-06-30", 1)
	for name, c := range map[string]struct {
		dir  fstest.MapFS
		mods []string
		want string
	}{
		"missing import": {fstest.MapFS{exInterfaces: {Data: stdModule(t, exInterfaces)}}, []string{"ex-interfaces"}, "holds no ex-types@"},
		"two revisions": {fstest.MapFS{exInterfaces: {Data: stdModule(t, exInterfaces)}, exTypes: {Data: stdModule(t, exTypes)}, "ex-types@2024-06-30.yang": {Data: []byte(other)}},
			[]string{"ex-interfaces"}, "name the one to pin"},
		"no such revision": {fstest.MapFS{exInterfaces: {Data: stdModule(t, exInterfaces)}}, []string{"ex-interfaces@2020-01-01"}, "holds only 2024-02-01"},
		"no module":        {fstest.MapFS{}, []string{"ex-interfaces"}, "holds no ex-interfaces@"},
	} {
		_, err := library.Bind(f, id, library.BindOptions{Modules: c.mods, Dir: c.dir})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an error saying %q, got %v", name, c.want, err)
		}
	}
	// Two revisions, one named: it binds.
	dir := fstest.MapFS{exInterfaces: {Data: stdModule(t, exInterfaces)}, exTypes: {Data: stdModule(t, exTypes)}, "ex-types@2024-06-30.yang": {Data: []byte(other)}}
	if _, err := library.Bind(f, id, library.BindOptions{Modules: []string{"ex-interfaces", "ex-types@2024-01-10"}, Dir: dir}); err != nil {
		t.Errorf("want a named revision to bind: %v", err)
	}
	// Store never replaces a library module.
	f["yang/"+exTypes] = &fstest.MapFile{Data: []byte(other)}
	dir = fstest.MapFS{exInterfaces: {Data: stdModule(t, exInterfaces)}, exTypes: {Data: stdModule(t, exTypes)}}
	if _, err := library.Bind(f, id, library.BindOptions{Modules: []string{"ex-interfaces"}, Dir: dir, Store: true}); err == nil || !strings.Contains(err.Error(), "one name@revision is one module") {
		t.Errorf("want Store to refuse to replace a library module, got %v", err)
	}
}

func TestStandardLibraryZipHoldsLibraryModulesOnly(t *testing.T) {
	f := stdLibrary(t, true)
	res, err := library.ExportZip(f, &library.ZipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := library.ReadZip(res.Zip, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Stat(r, "yang/"+exTypes); err != nil {
		t.Errorf("the zip lacks the library's own yang/%s: %v", exTypes, err)
	}
	// A supplied folder never reaches a zip: the zip is the library's file set.
	want, _ := library.FileSet(f)
	got, _ := library.FileSet(r)
	if strings.Join(want, "\n") != strings.Join(got, "\n") {
		t.Errorf("the zip's files differ from the library's:\nwant %v\ngot  %v", want, got)
	}
}

func TestStandardBundle(t *testing.T) {
	f := stdLibrary(t, true)
	opts := library.BundleOptions{Platforms: []string{"example-os"}, GottpVersion: "v0.3.0", Now: stampAt}
	res, err := library.ExportBundle(f, opts)
	if err != nil {
		t.Fatal(err)
	}
	checkResultJSON(t, res)
	if !res.Passed {
		t.Fatalf("want the export to pass: %+v %+v", res.Problems, res.Proof)
	}
	bp := res.Platforms[0]
	if len(bp.Modules) != 0 {
		t.Errorf("a bound command adds no module of ours: %+v", bp.Modules)
	}
	if len(bp.Included) != 1 || len(bp.Included[0].Binding) != 2 || bp.Included[0].Module != "" {
		t.Fatalf("want the bound parser included with its binding: %+v", bp.Included)
	}
	if len(bp.Versions) != 1 || len(bp.Versions[0].Modules) != 2 {
		t.Fatalf("want 1.0's version list to name the two pinned modules: %+v", bp.Versions)
	}
	var list []byte
	for _, file := range res.Files {
		if strings.HasSuffix(file.Path, ".yang") {
			t.Errorf("the bundle holds a module file %s: it never holds a standard module", file.Path)
		}
		if strings.HasSuffix(file.Path, "versions/1-0.json") {
			list = file.Data
		}
	}
	for _, want := range []string{`"name": "ex-interfaces"`, `"revision": "2024-02-01"`, `"namespace": "urn:example:ex-interfaces"`, `"name": "ex-types"`} {
		if !strings.Contains(string(list), want) {
			t.Errorf("the version list lacks %s:\n%s", want, list)
		}
	}

	// With the modules only in a supplied folder: the same bundle, and
	// none of the supplied files in it.
	delete(f, "yang/"+exTypes)
	delete(f, "yang/"+exInterfaces)
	if res, err := library.ExportBundle(f, opts); err != nil || res.Passed {
		t.Fatalf("want the export to stop without the modules: %v %+v", err, res.Problems)
	}
	opts.YANGDirs = []fs.FS{fstest.MapFS{exTypes: {Data: stdModule(t, exTypes)}, exInterfaces: {Data: stdModule(t, exInterfaces)}}}
	res2, err := library.ExportBundle(f, opts)
	if err != nil || !res2.Passed {
		t.Fatalf("want the export to pass with the modules supplied: %v %+v", err, res2)
	}
	if len(res2.Files) != len(res.Files) {
		t.Errorf("the supplied folder changed the bundle's files: %d, not %d", len(res2.Files), len(res.Files))
	}
}

// Bind refuses a module the library already pins (in a bindings.yaml
// or yang/) at the same name@revision with another sha256, and a file
// whose latest revision isn't the one its name says.
func TestBindRefusesConflicts(t *testing.T) {
	f := stdLibrary(t, false)
	id := mustID(t, "example-os/1-0/show-interfaces")
	edited := append(stdModule(t, exTypes), []byte("// local edit\n")...)
	dir := fstest.MapFS{exInterfaces: {Data: stdModule(t, exInterfaces)}, exTypes: {Data: edited}}
	_, err := library.Bind(f, id, library.BindOptions{Modules: []string{"ex-interfaces"}, Dir: dir})
	if err == nil || !strings.Contains(err.Error(), "ex-types@2024-01-10") || !strings.Contains(err.Error(), "bindings.yaml") {
		t.Errorf("want a sha256 conflict with bindings.yaml refused, got %v", err)
	}
	// Only in yang/ (no binding pins it).
	delete(f, "example-os/commands/show-interfaces/bindings.yaml")
	replaceIn(f, "example-os/versions/1-0.yaml", "    binding: 1\n", "")
	_, err = library.Bind(f, id, library.BindOptions{Modules: []string{"ex-interfaces"}, Dir: dir})
	if err == nil || !strings.Contains(err.Error(), "yang/ex-types@2024-01-10.yang") {
		t.Errorf("want a sha256 conflict with yang/ refused, got %v", err)
	}
	// A file named for one revision holding another.
	other := strings.Replace(string(stdModule(t, exTypes)), "revision 2024-01-10", "revision 2024-06-30", 1)
	dir = fstest.MapFS{exInterfaces: {Data: stdModule(t, exInterfaces)}, exTypes: {Data: []byte(other)}}
	delete(f, "yang/"+exTypes)
	_, err = library.Bind(f, id, library.BindOptions{Modules: []string{"ex-interfaces"}, Dir: dir})
	if err == nil || !strings.Contains(err.Error(), "latest revision is 2024-06-30") {
		t.Errorf("want a misnamed revision refused, got %v", err)
	}
}
