package library_test

// A bound parser's bindings.yaml changed since approval, and bindings that
// repeat each other (#633).

import (
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// A hand edit to bindings.yaml after approval fails the check, naming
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

// Binding 1 edited in place, its old content kept as a new binding 3:
// 1.0, still on binding 1, fails.
func TestBindingChangedKeptCopy(t *testing.T) {
	f, one, two := twoBindings(t)
	cdir := "example-os/commands/show-interfaces"
	edited := bindingYAML("1", stdPin(t, exTypes, exInterfaces, exDev))
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + edited + two + strings.Replace(one, "  1:", "  3:", 1))}
	wantBindingChanged(t, f, "example-os/1-0/show-interfaces", "1")
}

// Bindings 1 and 2 swapped while 1.0 and 2.0 use them: both fail.
func TestBindingChangedSwap(t *testing.T) {
	f, one, two := twoBindings(t)
	cdir := "example-os/commands/show-interfaces"
	f[cdir+"/bindings.yaml"] = &fstest.MapFile{Data: []byte("bindings:\n" + strings.Replace(one, "  1:", "  2:", 1) + strings.Replace(two, "  2:", "  1:", 1))}
	wantBindingChanged(t, f, "example-os/1-0/show-interfaces", "1")
	wantBindingChanged(t, f, "example-os/2-0/show-interfaces", "2")
}

// A version repointed to another binding (schema bind) isn't a change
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

// An approval from before the binding number was recorded keeps the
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

// Two bindings of one command with identical modules are a load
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
