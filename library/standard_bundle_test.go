package library_test

// The bundle of a library bound to standard YANG models: pinned modules'
// sha256 and the RFC 8525 module list (#633).

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// The bundle carries each pinned module's sha256, and a previous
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

// The RFC 8525 list puts an imported-only module under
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

// One sha256 per name@revision across the library: two bindings,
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
