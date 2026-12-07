package library_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// S1: a model-made template saved over a bound parser keeps its binding;
// a schema for a bound version is refused up front.
func TestSaveGeneratedBound(t *testing.T) {
	f := stdLibrary(t, true)
	req := &library.GeneratedParser{
		Platform: "Example OS", SoftwareVersion: "1.0", Command: "show interfaces",
		Template:   stdTemplate + "\n",
		Provenance: library.GeneratedProvenance{ModelID: "example-model"},
		Created:    generatedAt,
	}
	res, err := library.SaveGenerated(f, req)
	if err != nil {
		t.Fatalf("a template-only save on a bound parser: %v", err)
	}
	out := overlayOf(f, res.Files)
	if l := string(out["example-os/versions/1-0.yaml"].Data); !strings.Contains(l, "binding: 1") {
		t.Errorf("the save moved the binding:\n%s", l)
	}
	p, err := loadView(out, "example-os/1-0/show-interfaces")
	if err != nil || !p.Bound() {
		t.Fatalf("the saved parser isn't bound: %v", err)
	}
	schema := "module x { }\n"
	req.Schema = &schema
	if _, err := library.SaveGenerated(f, req); err == nil || !strings.Contains(err.Error(), "bound to a standard YANG model") {
		t.Errorf("want a schema for a bound version refused, got %v", err)
	}
}

// S2: a hand edit to bindings.yaml after approval fails the check, naming
// the binding and saying it changed since approval.
func TestBindingChangedSinceApproval(t *testing.T) {
	f := stdLibrary(t, false)
	res, err := library.Approve(f, mustID(t, "example-os/1-0/show-interfaces/samples/edge-1"), library.ApproveOptions{GottpVersion: "v0.3.0", Accepted: stampAt})
	if err != nil || !res.Passed {
		t.Fatalf("approve: %v %+v", err, res)
	}
	for _, file := range res.Files {
		f[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	if tr, _ := library.Test(f, nil); !tr.Passed {
		t.Fatalf("want a pass after approval: %s", failureRules(tr.Parsers[0]))
	}
	// Add the deviation module to binding 1 by hand.
	f["yang/"+exDev] = &fstest.MapFile{Data: stdModule(t, exDev)}
	cdir := "example-os/commands/show-interfaces"
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + bindingYAML("1", stdPin(t, exTypes, exInterfaces, exDev)))}
	tr, err := library.Test(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := failureRules(tr.Parsers[0])
	if tr.Passed || !strings.Contains(got, parser.RuleBindingChanged) || !strings.Contains(got, "binding 1") || !strings.Contains(got, "changed since") {
		t.Fatalf("want %s naming binding 1, got:\n%s", parser.RuleBindingChanged, got)
	}
}

// S3, S4: the bundle carries each pinned module's sha256, and a previous
// bundle.yaml whose included entry is neither module+revision nor a
// binding, or both, is refused.
func TestStandardBundleSHA256AndShape(t *testing.T) {
	f := stdLibrary(t, true)
	opts := library.BundleOptions{Platforms: []string{"example-os"}, GottpVersion: "v0.3.0", Now: stampAt}
	res, err := library.ExportBundle(f, opts)
	if err != nil || !res.Passed {
		t.Fatalf("export: %v %+v", err, res)
	}
	checkResultJSON(t, res)
	want := map[string]string{}
	for _, m := range stdPin(t, exTypes, exInterfaces) {
		want[m.Name] = m.SHA256
	}
	bp := res.Platforms[0]
	for _, b := range bp.Included[0].Binding {
		if b.SHA256 != want[b.Name] {
			t.Errorf("included binding %s: sha256 %q, want %q", b.Name, b.SHA256, want[b.Name])
		}
	}
	for _, m := range bp.Versions[0].Modules {
		if m.SHA256 != want[m.Name] {
			t.Errorf("version module %s: sha256 %q, want %q", m.Name, m.SHA256, want[m.Name])
		}
	}
	prev := fstest.MapFS{}
	var manifest string
	for _, file := range res.Files {
		prev[file.Path] = &fstest.MapFile{Data: file.Data}
		if strings.HasSuffix(file.Path, "bundle.yaml") {
			manifest = string(file.Data)
		}
	}
	for _, s := range want {
		if !strings.Contains(manifest, s) {
			t.Errorf("bundle.yaml lacks sha256 %s:\n%s", s, manifest)
		}
	}
	// A re-export reads it back.
	opts.Previous = prev
	if res2, err := library.ExportBundle(f, opts); err != nil || !res2.Passed {
		t.Fatalf("re-export over the bundle: %v %+v", err, res2)
	}
	bindingBlock := regexp.MustCompile(`(?s)  - binding:\n.*?\n    parser:`)
	if !bindingBlock.MatchString(manifest) {
		t.Fatalf("no included binding entry:\n%s", manifest)
	}
	for name, m := range map[string]string{
		"both":    strings.Replace(manifest, "  - binding:\n", "  - module: example-os-x\n    revision: \"2026-12-02\"\n    binding:\n", 1),
		"neither": bindingBlock.ReplaceAllString(manifest, "  - parser:"),
	} {
		bad := fstest.MapFS{}
		for k, v := range prev {
			bad[k] = v
		}
		bad["example-os/bundle.yaml"] = &fstest.MapFile{Data: []byte(m)}
		opts.Previous = bad
		if _, err := library.ExportBundle(f, opts); err == nil || !strings.Contains(err.Error(), "module and revision, or a binding") {
			t.Errorf("%s: want the included entry refused, got %v", name, err)
		}
	}
}

const (
	exSystem = "ex-system@2024-04-01.yang"
	exClock  = "ex-system-clock@2024-04-01.yang"
)

// addClock adds command show clock, bound to ex-system (whose clock comes
// from submodule ex-system-clock) for 1.0, by Bind from a module folder.
func addClock(t *testing.T, f fstest.MapFS) {
	t.Helper()
	cdir := "example-os/commands/show-clock"
	f[cdir+"/command.yaml"] = &fstest.MapFile{Data: []byte("command: show clock\ncommand_stem: show-clock\nsamples:\n  1-0:\n    edge-1:\n      software_version: \"1.0\"\n      version_source: asserted\n")}
	f[cdir+"/templates.yaml"] = &fstest.MapFile{Data: []byte(templatesYAML)}
	f[cdir+"/templates/1.ttp"] = &fstest.MapFile{Data: []byte("<group name=\"clock*\" yang=\"ex-system:system/clock\">\nTime zone {{ timezone }} offset {{ utc-offset | to_int }}\n</group>\n")}
	f[cdir+"/samples/1-0/edge-1.txt"] = &fstest.MapFile{Data: []byte("Time zone UTC offset 0\n")}
	replaceIn(f, "example-os/versions/1-0.yaml", "commands:\n", "commands:\n  show-clock:\n    template: 1\n")
	dir := fstest.MapFS{exSystem: {Data: stdModule(t, exSystem)}, exClock: {Data: stdModule(t, exClock)}}
	res, err := library.Bind(f, mustID(t, "example-os/1-0/show-clock"), library.BindOptions{Modules: []string{"ex-system"}, Dir: dir, Store: true})
	if err != nil {
		t.Fatalf("bind show clock: %v", err)
	}
	if !parser.SameBinding(res.Modules, stdPin(t, exSystem, exClock)) {
		t.Fatalf("want the include's submodule in the closure: %+v", res.Modules)
	}
	for _, file := range res.Files {
		f[file.Path] = &fstest.MapFile{Data: file.Data}
	}
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range lib.Parsers {
		if p.Dir == "example-os/1-0/show-clock" {
			out, err := p.Parse("edge-1", []byte("Time zone UTC offset 0\n"), nil)
			if err != nil || !out.Passed {
				t.Fatalf("parse show clock: %v %+v", err, out)
			}
			f[cdir+"/expected/1-0/edge-1.json"] = &fstest.MapFile{Data: out.Output}
		}
	}
}

// N5 and submodules: the RFC 8525 list puts an imported-only module under
// import-only-module, a deviation module in its target's deviation list,
// and a submodule under its module.
func TestStandardBundleRFC8525(t *testing.T) {
	f := stdLibrary(t, true)
	f["yang/"+exDev] = &fstest.MapFile{Data: stdModule(t, exDev)}
	f["example-os/commands/show-interfaces/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + bindingYAML("1", stdPin(t, exTypes, exInterfaces, exDev)))}
	addClock(t, f)
	res, err := library.ExportBundle(f, library.BundleOptions{Platforms: []string{"example-os"}, GottpVersion: "v0.3.0", Now: stampAt})
	if err != nil || !res.Passed {
		t.Fatalf("export: %v %+v", err, res)
	}
	var list []byte
	for _, file := range res.Files {
		if strings.HasSuffix(file.Path, "versions/1-0.json") {
			list = file.Data
		}
	}
	var doc struct {
		Set struct {
			Data struct {
				YL struct {
					ModuleSet []struct {
						Module []struct {
							Name      string
							Deviation []string
							Submodule []struct{ Name, Revision string }
						}
						ImportOnly []struct{ Name string } `json:"import-only-module"`
					} `json:"module-set"`
				} `json:"ietf-yang-library:yang-library"`
			} `json:"content-data"`
		} `json:"ietf-yang-instance-data:instance-data-set"`
	}
	if err := json.Unmarshal(list, &doc); err != nil {
		t.Fatal(err)
	}
	set := doc.Set.Data.YL.ModuleSet[0]
	byName := map[string]int{}
	for i, m := range set.Module {
		byName[m.Name] = i
	}
	if len(set.ImportOnly) != 1 || set.ImportOnly[0].Name != "ex-types" {
		t.Errorf("want ex-types import-only:\n%s", list)
	}
	if _, ok := byName["ex-types"]; ok {
		t.Errorf("ex-types listed as implemented:\n%s", list)
	}
	if i, ok := byName["ex-interfaces"]; !ok || strings.Join(set.Module[i].Deviation, ",") != "ex-interfaces-dev" {
		t.Errorf("want ex-interfaces deviated by ex-interfaces-dev:\n%s", list)
	}
	if _, ok := byName["ex-interfaces-dev"]; !ok {
		t.Errorf("the deviation module isn't implemented:\n%s", list)
	}
	if i, ok := byName["ex-system"]; !ok || len(set.Module[i].Submodule) != 1 || set.Module[i].Submodule[0].Name != "ex-system-clock" {
		t.Errorf("want ex-system-clock under ex-system:\n%s", list)
	}
	if _, ok := byName["ex-system-clock"]; ok {
		t.Errorf("a submodule listed as a module:\n%s", list)
	}
}

// N2: bind refuses a module the library already pins (in a bindings.yaml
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

// N4, N6: sample add starts a new software version from a bound one: its
// tests read the supplied module folders, and a note names the deviation
// modules the new version inherits, to check they apply to it.
func TestAddSampleBoundVersion(t *testing.T) {
	f := stdLibrary(t, true)
	f["example-os/commands/show-interfaces/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + bindingYAML("1", stdPin(t, exTypes, exInterfaces, exDev)))}
	delete(f, "yang/"+exTypes)
	delete(f, "yang/"+exInterfaces)
	dir := fstest.MapFS{exTypes: {Data: stdModule(t, exTypes)}, exInterfaces: {Data: stdModule(t, exInterfaces)}, exDev: {Data: stdModule(t, exDev)}}
	req := &parser.AddSampleRequest{Name: "edge-2", Text: []byte(stdSample), SoftwareVersion: "2.0", VersionSource: parser.VersionAsserted}
	res, err := library.AddSample(f, mustID(t, "example-os/1-0/show-interfaces"), req, library.AddSampleOptions{YANGDirs: []fs.FS{dir}})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Tests {
		if s.Status == parser.StatusFail {
			t.Errorf("%s fails: its tests didn't read the supplied modules", s.Parser)
		}
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), "ex-interfaces-dev@2024-03-01") {
		t.Errorf("want a note naming the inherited deviation module: %q", res.Notes)
	}
	var list string
	for _, file := range res.Files {
		if file.Path == "example-os/versions/2-0.yaml" {
			list = string(file.Data)
		}
	}
	if !strings.Contains(list, "binding: 1") {
		t.Errorf("want 2.0 to inherit binding 1:\n%s", list)
	}
}

// addBoundCommand adds show-interfaces, bound to ex-interfaces (binding
// 1), to software version 1.0's list of f, with an approved sample. The
// modules are in no folder of the library.
func addBoundCommand(t *testing.T, f fstest.MapFS) fstest.MapFS {
	t.Helper()
	cdir := "example-os/commands/show-interfaces"
	f[cdir+"/command.yaml"] = &fstest.MapFile{Data: []byte("command: show interfaces\ncommand_stem: show-interfaces\nsamples:\n  1-0:\n    edge-1:\n      software_version: \"1.0\"\n      version_source: asserted\n")}
	f[cdir+"/templates.yaml"] = &fstest.MapFile{Data: []byte(templatesYAML)}
	f[cdir+"/templates/1.ttp"] = &fstest.MapFile{Data: []byte(stdTemplate)}
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + bindingYAML("1", stdPin(t, exTypes, exInterfaces)))}
	f[cdir+"/samples/1-0/edge-1.txt"] = &fstest.MapFile{Data: []byte(stdSample)}
	replaceIn(f, "example-os/versions/1-0.yaml", "commands:\n", "commands:\n  show-interfaces:\n    binding: 1\n    template: 1\n")
	dir := fstest.MapFS{exTypes: {Data: stdModule(t, exTypes)}, exInterfaces: {Data: stdModule(t, exInterfaces)}}
	lib, err := library.Load(f)
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	lib.SupplyModules(dir)
	for _, p := range lib.Parsers {
		if p.Dir == "example-os/1-0/show-interfaces" {
			out, err := p.Parse("edge-1", []byte(stdSample), nil)
			if err != nil || !out.Passed {
				t.Fatalf("parse: %v %+v", err, out)
			}
			f[cdir+"/expected/1-0/edge-1.json"] = &fstest.MapFile{Data: out.Output}
		}
	}
	return dir
}

// N4: rename-modules on a library with a bound command refuses without
// its modules, rather than claim its results are the same; with them
// (--yang-dir) it renames and finds no difference, leaving the bound
// command as it was.
func TestRenameModulesWithBoundCommand(t *testing.T) {
	f := perVersionLibrary(t)
	dir := addBoundCommand(t, f)
	_, err := library.RenameModules(f, &library.RenameOptions{GottpVersion: "v0.5.0"})
	var re *library.RenameRefusedError
	if !errors.As(err, &re) || !strings.Contains(re.Error(), "example-os/1-0/show-interfaces") || !strings.Contains(re.Error(), "--yang-dir") {
		t.Fatalf("want a refusal naming the bound version and --yang-dir, got %v", err)
	}
	res, err := library.RenameModules(f, &library.RenameOptions{GottpVersion: "v0.5.0", YANGDirs: []fs.FS{dir}})
	if err != nil {
		t.Fatalf("with the modules: %v", err)
	}
	if len(res.Differences) > 0 {
		t.Fatalf("differences: %q", res.Differences)
	}
	for _, file := range res.Files {
		if strings.Contains(file.Path, "show-interfaces") {
			t.Errorf("the rename wrote the bound command's %s", file.Path)
		}
	}
	g := applyRename(f, res)
	tr, err := library.Test(g, &library.TestOptions{YANGDirs: []fs.FS{dir}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range tr.Parsers {
		if c.Parser.Path == "example-os/1-0/show-interfaces" && !c.Passed {
			t.Errorf("the bound parser fails after the rename: %s", failureRules(c))
		}
	}
}

// approveAll approves every sample of the library's parsers and writes the
// files into f.
func approveAll(t *testing.T, f fstest.MapFS, ids ...string) {
	t.Helper()
	for _, id := range ids {
		res, err := library.Approve(f, mustID(t, id), library.ApproveOptions{GottpVersion: "v0.3.0", Accepted: stampAt})
		if err != nil || !res.Passed {
			t.Fatalf("approve %s: %v %+v", id, err, res)
		}
		for _, file := range res.Files {
			f[file.Path] = &fstest.MapFile{Data: file.Data}
		}
	}
}

// twoBindings is stdLibrary with 2.0 on binding 2 (with the deviation
// module) and 1.0 on binding 1, both approved.
func twoBindings(t *testing.T) (fstest.MapFS, string, string) {
	t.Helper()
	f := stdLibrary(t, false)
	cdir := "example-os/commands/show-interfaces"
	f["yang/"+exDev] = &fstest.MapFile{Data: stdModule(t, exDev)}
	one, two := bindingYAML("1", stdPin(t, exTypes, exInterfaces)), bindingYAML("2", stdPin(t, exTypes, exInterfaces, exDev))
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + one + two)}
	f["example-os/versions/2-0.yaml"] = &fstest.MapFile{Data: []byte("software_version: \"2.0\"\ncommands:\n  show-interfaces:\n    binding: 2\n    template: 1\n")}
	replaceIn(f, cdir+"/command.yaml", "samples:\n", "samples:\n  2-0:\n    edge-1:\n      software_version: \"2.0\"\n      version_source: asserted\n")
	f[cdir+"/samples/2-0/edge-1.txt"] = &fstest.MapFile{Data: []byte(stdSample)}
	approveAll(t, f, "example-os/1-0/show-interfaces/samples/edge-1", "example-os/2-0/show-interfaces/samples/edge-1")
	if tr, _ := library.Test(f, nil); !tr.Passed {
		t.Fatalf("want a pass after approval")
	}
	if !strings.Contains(string(f[cdir+"/command.yaml"].Data), "binding: 1") {
		t.Fatalf("approved_with doesn't record the binding number:\n%s", f[cdir+"/command.yaml"].Data)
	}
	return f, one, two
}

func wantBindingChanged(t *testing.T, f fstest.MapFS, parserID string, n string) {
	t.Helper()
	tr, err := library.Test(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range tr.Parsers {
		if c.Parser.Path == parserID {
			got := failureRules(c)
			if !strings.Contains(got, parser.RuleBindingChanged) || !strings.Contains(got, "binding "+n+" ") {
				t.Errorf("%s: want %s naming binding %s, got:\n%s", parserID, parser.RuleBindingChanged, n, got)
			}
			return
		}
	}
	t.Fatalf("no result for %s", parserID)
}

// S2: binding 1 edited in place, its old content kept as a new binding 3:
// 1.0, still on binding 1, fails.
func TestBindingChangedKeptCopy(t *testing.T) {
	f, one, two := twoBindings(t)
	cdir := "example-os/commands/show-interfaces"
	edited := bindingYAML("1", stdPin(t, exTypes, exInterfaces, exDev))
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + edited + two + strings.Replace(one, "  1:", "  3:", 1))}
	wantBindingChanged(t, f, "example-os/1-0/show-interfaces", "1")
}

// S2: bindings 1 and 2 swapped while 1.0 and 2.0 use them: both fail.
func TestBindingChangedSwap(t *testing.T) {
	f, one, two := twoBindings(t)
	cdir := "example-os/commands/show-interfaces"
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + strings.Replace(one, "  1:", "  2:", 1) + strings.Replace(two, "  2:", "  1:", 1))}
	wantBindingChanged(t, f, "example-os/1-0/show-interfaces", "1")
	wantBindingChanged(t, f, "example-os/2-0/show-interfaces", "2")
}

// S2: a version repointed to another binding (schema bind) isn't a change
// of the binding it was approved against.
func TestBindingRepointIsNotChanged(t *testing.T) {
	f, _, _ := twoBindings(t)
	replaceIn(f, "example-os/versions/1-0.yaml", "binding: 1", "binding: 2")
	tr, err := library.Test(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range tr.Parsers {
		if strings.Contains(failureRules(c), parser.RuleBindingChanged) {
			t.Errorf("%s: a repoint is not binding-changed:\n%s", c.Parser.Path, failureRules(c))
		}
	}
}

// S2: an approval from before the binding number was recorded keeps the
// earlier rule: caught only when its digest is no binding or revision the
// command has now.
func TestBindingChangedLegacyApproval(t *testing.T) {
	f, one, two := twoBindings(t)
	cdir := "example-os/commands/show-interfaces"
	cmd := regexp.MustCompile(`\n\s+binding: [0-9]+`).ReplaceAllString(string(f[cdir+"/command.yaml"].Data), "")
	f[cdir+"/command.yaml"] = &fstest.MapFile{Data: []byte(cmd)}
	// The swap: each old digest is still a binding of the command.
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + strings.Replace(one, "  1:", "  2:", 1) + strings.Replace(two, "  2:", "  1:", 1))}
	tr, err := library.Test(f, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range tr.Parsers {
		if strings.Contains(failureRules(c), parser.RuleBindingChanged) {
			t.Errorf("%s: an unnumbered approval whose digest the command still has isn't caught:\n%s", c.Parser.Path, failureRules(c))
		}
	}
	// A digest the command no longer has is.
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + bindingYAML("1", stdPin(t, exInterfaces, exTypes, exDev)) + two)}
	wantBindingChanged(t, f, "example-os/1-0/show-interfaces", "1")
}

// Item 2: one sha256 per name@revision across the library: two bindings,
// or a binding and yang/, that disagree are a load error naming both, and
// a bundle export refuses such a library.
func TestOneSHA256PerModuleRevision(t *testing.T) {
	f := stdLibrary(t, true)
	cdir := "example-os/commands/show-interfaces"
	other := stdPin(t, exTypes, exInterfaces)
	other[0].SHA256 = strings.Repeat("a", 64) // ex-types
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + bindingYAML("1", stdPin(t, exTypes, exInterfaces)) + bindingYAML("2", other))}
	_, err := library.Load(f)
	if err == nil || !strings.Contains(err.Error(), "ex-types@2024-01-10") || !strings.Contains(err.Error(), strings.Repeat("a", 64)) || !strings.Contains(err.Error(), stdPin(t, exTypes)[0].SHA256) {
		t.Fatalf("want a load error naming both pins of ex-types@2024-01-10, got %v", err)
	}
	if _, err := library.ExportBundle(f, library.BundleOptions{Platforms: []string{"example-os"}, GottpVersion: "v0.3.0", Now: stampAt}); err == nil || !strings.Contains(err.Error(), "ex-types@2024-01-10") {
		t.Errorf("want the bundle export refused, got %v", err)
	}
	// A pin against the library's own yang/ copy.
	f = stdLibrary(t, true)
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + bindingYAML("1", other))}
	_, err = library.Load(f)
	if err == nil || !strings.Contains(err.Error(), "yang/ex-types@2024-01-10.yang") {
		t.Fatalf("want a load error naming yang/'s copy, got %v", err)
	}
}

// Item 4: two bindings of one command with identical modules are a load
// warning.
func TestDuplicateBindingsWarn(t *testing.T) {
	f := stdLibrary(t, true)
	cdir := "example-os/commands/show-interfaces"
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + bindingYAML("1", stdPin(t, exTypes, exInterfaces)) + bindingYAML("2", stdPin(t, exInterfaces, exTypes)))}
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range lib.Warnings {
		if w.Path == cdir+"/bindings.yaml" && strings.Contains(w.Message, "bindings 1 and 2") {
			return
		}
	}
	t.Errorf("want a warning that bindings 1 and 2 are identical: %+v", lib.Warnings)
}

// Item 3: rename-modules checks that bound versions' modules can be read
// only for the selected platforms, and only when it has something to
// write or remove.
func TestRenameModulesBoundScope(t *testing.T) {
	// Nothing to rename: no refusal, though the modules aren't there.
	f := stdLibrary(t, true)
	delete(f, "yang/"+exTypes)
	delete(f, "yang/"+exInterfaces)
	if _, err := library.RenameModules(f, &library.RenameOptions{GottpVersion: "v0.5.0"}); err != nil {
		t.Errorf("nothing to rename, but refused: %v", err)
	}
	// A bound command on another platform than the one renamed.
	f = perVersionLibrary(t)
	cdir := "other-os/commands/show-interfaces"
	f["other-os/platform.yaml"] = &fstest.MapFile{Data: []byte("platform: Other OS\n")}
	f["other-os/versions/1-0.yaml"] = &fstest.MapFile{Data: []byte("software_version: \"1.0\"\ncommands:\n  show-interfaces:\n    binding: 1\n    template: 1\n")}
	f[cdir+"/command.yaml"] = &fstest.MapFile{Data: []byte("command: show interfaces\ncommand_stem: show-interfaces\nsamples:\n  1-0:\n    edge-1:\n      software_version: \"1.0\"\n      version_source: asserted\n")}
	f[cdir+"/templates.yaml"] = &fstest.MapFile{Data: []byte(templatesYAML)}
	f[cdir+"/templates/1.ttp"] = &fstest.MapFile{Data: []byte(stdTemplate)}
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + bindingYAML("1", stdPin(t, exTypes, exInterfaces)))}
	f[cdir+"/samples/1-0/edge-1.txt"] = &fstest.MapFile{Data: []byte(stdSample)}
	if _, err := library.Load(f); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	if _, err := library.RenameModules(f, &library.RenameOptions{GottpVersion: "v0.5.0", Platforms: []string{"example-os"}}); err != nil {
		t.Errorf("the bound command is on another platform, but refused: %v", err)
	}
	if _, err := library.RenameModules(f, &library.RenameOptions{GottpVersion: "v0.5.0"}); err == nil || !strings.Contains(err.Error(), "other-os/1-0/show-interfaces") {
		t.Errorf("every platform selected: want the bound version refused, got %v", err)
	}
}
