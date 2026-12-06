package library_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// #660: a change to a shared template or draft revision must pass gate 1,
// gate 2 and the compare for every software version that uses it.

func realOf(t *testing.T, lib *library.Library, view string) string {
	t.Helper()
	return lib.RealPath(view)
}

// An edit of template 1 (shared by 1.0 and 1.1) that passes for both is
// made in place: neither moves.
func TestSharedChangeThatPassesIsMadeInPlace(t *testing.T) {
	f := sharedFS(t)
	edited := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", "{{ interface | WORD }}", 1)
	real, err := library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(edited)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(real) != 1 || real[0].Path != sharedCmd+"/templates/1.ttp" || string(real[0].Data) != edited {
		t.Fatalf("writes %v", real)
	}
	apply(f, real)
	if got := statuses(runTests(t, f, nil)); !got[shared10] || !got[shared11] || !got[shared20] {
		t.Errorf("after: %v", got)
	}
}

// An edit that breaks 1.1 is refused, naming 1.1 and its failing sample.
// With NewNumber, the change is saved as a new template for the version
// written (1.0) alone; template 1 keeps its text for every other version,
// even one the change would still pass for (1.2, with no samples).
func TestSharedChangeThatBreaksAVersion(t *testing.T) {
	f := sharedFS(t)
	f["example-os/versions/1-2.yaml"] = &fstest.MapFile{Data: []byte("commands:\n  show-arp:\n    schema: 1\n    template: 1\nsoftware_version: \"1.2\"\n")}
	old := string(f[sharedCmd+"/templates/1.ttp"].Data)
	edited := strings.Replace(old, "{{ interface }}", `{{ interface | re("Gi0/[01]") }}`, 1)
	files := []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(edited)}}
	_, err := library.Writeback(f, files)
	var se *library.SharedChangeError
	if !errors.As(err, &se) {
		t.Fatalf("err = %v, want a *SharedChangeError", err)
	}
	want := []library.SharedFailure{{Parser: shared11, Reason: library.SharedFails, Samples: []string{"lab-1"}}, {Parser: "example-os/1-2/show-arp", Reason: library.SharedNoSamples, Samples: []string{}}}
	if !reflect.DeepEqual(se.Failing, want) || !reflect.DeepEqual(se.Changed, []string{sharedCmd + "/templates/1.ttp"}) {
		t.Errorf("failing %v, changed %v", se.Failing, se.Changed)
	}
	for _, s := range []string{shared11 + " (fails: lab-1)", "example-os/1-2/show-arp (no samples)", "--new-number", "new_number"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("the message doesn't say %q: %v", s, err)
		}
	}

	real, err := library.Writeback(f, files, library.WritebackOptions{NewNumber: true})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, r := range real {
		paths = append(paths, r.Path)
	}
	if want := []string{sharedCmd + "/templates.yaml", sharedCmd + "/templates/3.ttp", "example-os/versions/1-0.yaml"}; !reflect.DeepEqual(sorted(paths), want) {
		t.Fatalf("writes %v, want %v", sorted(paths), want)
	}
	apply(f, real)
	if string(f[sharedCmd+"/templates/1.ttp"].Data) != old || string(f[sharedCmd+"/templates/3.ttp"].Data) != edited {
		t.Errorf("template 1:\n%s\ntemplate 3:\n%s", f[sharedCmd+"/templates/1.ttp"].Data, f[sharedCmd+"/templates/3.ttp"].Data)
	}
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	for v, want := range map[string]string{shared10: "3", shared11: "1", "example-os/1-2/show-arp": "1"} {
		if got := realOf(t, lib, v+"/template.ttp"); got != sharedCmd+"/templates/"+want+".ttp" {
			t.Errorf("%s is on %s, want template %s", v, got, want)
		}
	}
	// 1.0 keeps its provenance on its new number.
	tc, _ := library.ParseTemplatesConfig(f[sharedCmd+"/templates.yaml"].Data)
	if tc.Templates[3].Provenance != tc.Templates[1].Provenance || tc.Templates[3].Schema != 1 {
		t.Errorf("templates.yaml:\n%s", f[sharedCmd+"/templates.yaml"].Data)
	}
	if got := statuses(runTests(t, f, nil)); !got[shared11] || !got[shared20] {
		t.Errorf("after: %v", got)
	}
}

// The same for a shared draft revision: one that 1.1's output doesn't
// validate against is refused; with NewNumber it is 1.0's own, and 1.1
// keeps revision 1 as it was.
func TestSharedRevisionChangeThatBreaksAVersion(t *testing.T) {
	f := sharedFS(t)
	old := string(f[sharedCmd+"/schema/1.yang"].Data)
	edited := strings.Replace(old, "      leaf interface {\n        type string;", "      leaf interface {\n        type string {\n          pattern 'Gi0/[01]';\n        }", 1)
	if edited == old {
		t.Fatal("no schema edit")
	}
	files := []parser.File{{Path: shared10 + "/schema.yang", Data: []byte(edited)}}
	_, err := library.Writeback(f, files)
	var se *library.SharedChangeError
	if !errors.As(err, &se) || !reflect.DeepEqual(se.FailingParsers(), []string{shared11}) || !reflect.DeepEqual(se.Changed, []string{sharedCmd + "/schema/1.yang"}) {
		t.Fatalf("err = %v", err)
	}
	real, err := library.Writeback(f, files, library.WritebackOptions{NewNumber: true})
	if err != nil {
		t.Fatal(err)
	}
	apply(f, real)
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if got := realOf(t, lib, shared10+"/schema.yang"); got != sharedCmd+"/schema/3.yang" || string(f[got].Data) != edited {
		t.Errorf("1.0 is on %s", got)
	}
	if got := realOf(t, lib, shared11+"/schema.yang"); got != sharedCmd+"/schema/1.yang" || string(f[got].Data) != old {
		t.Errorf("1.1 is on %s", got)
	}
	if got := statuses(runTests(t, f, nil)); !got[shared10] || !got[shared11] || !got[shared20] {
		t.Errorf("after: %v", got)
	}
}

// A version that failed before the change isn't held against it when its
// output doesn't change; when the change alters the output of its failing
// (so unvouched) sample, it is refused.
func TestSharedChangeAndAnAlreadyFailingVersion(t *testing.T) {
	f := sharedFS(t)
	replaceIn(f, sharedCmd+"/expected/1-1/lab-1.json", "Gi0/2", "Gi9/9")
	same := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", "{{ interface | WORD }}", 1)
	if _, err := library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(same)}}); err != nil {
		t.Errorf("output unchanged: %v", err)
	}
	// A change that alters the failing sample's output is refused.
	upper := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", "{{ interface | upper }}", 1)
	_, err := library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(upper)}})
	var se *library.SharedChangeError
	if !errors.As(err, &se) || !reflect.DeepEqual(se.Failing, []library.SharedFailure{{Parser: shared11, Reason: library.SharedOutputChanged, Samples: []string{"lab-1"}}}) {
		t.Errorf("output changed: %v", err)
	}
	// One that newly fails another check (gate 1) of it is refused as
	// failing, though the sample failed already.
	other := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", `{{ interface | re("Gi0/[01]") }}`, 1)
	_, err = library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(other)}})
	if !errors.As(err, &se) || se.Failing[0].Reason != library.SharedFails {
		t.Errorf("newly failing gate 1: %v", err)
	}
}

// A revision change that newly fails gate 2 on a sample whose compare
// fails already is refused as failing.
func TestSharedRevisionNewlyFailsGate2OnAFailingSample(t *testing.T) {
	f := sharedFS(t)
	replaceIn(f, sharedCmd+"/expected/1-1/lab-1.json", "Gi0/2", "Gi9/9")
	edited := strings.Replace(string(f[sharedCmd+"/schema/1.yang"].Data), "      leaf interface {\n        type string;", "      leaf interface {\n        type string {\n          pattern 'Gi0/[01]';\n        }", 1)
	_, err := library.Writeback(f, []parser.File{{Path: shared10 + "/schema.yang", Data: []byte(edited)}})
	var se *library.SharedChangeError
	if !errors.As(err, &se) || !reflect.DeepEqual(se.Failing, []library.SharedFailure{{Parser: shared11, Reason: library.SharedFails, Samples: []string{"lab-1"}}}) {
		t.Errorf("err = %v", err)
	}
}

// A library whose parsers don't load is never written: a sample file
// missing, or version evidence named but missing.
func TestWritebackRefusesALibraryThatDoesntLoad(t *testing.T) {
	upper := func(f fstest.MapFS) []parser.File {
		return []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", "{{ interface | upper }}", 1))}}
	}
	f := sharedFS(t)
	delete(f, sharedCmd+"/samples/1-1/lab-1.txt")
	if _, err := library.Writeback(f, upper(f)); err == nil || !strings.Contains(err.Error(), "the library doesn't load") {
		t.Errorf("a missing sample: %v", err)
	}
	g := sharedFS(t)
	replaceIn(g, sharedCmd+"/command.yaml", "      software_version: \"1.1\"\n      version_source: asserted\n", "      software_version: \"1.1\"\n      version_source: evidence\n      version_evidence: evidence/lab-1.txt\n")
	if _, err := library.Writeback(g, upper(g)); err == nil || !strings.Contains(err.Error(), "the library doesn't load") {
		t.Errorf("missing evidence: %v", err)
	}
}

// --new-number is a new number, asked for: only the version written moves,
// though the change would hold for every other one.
func TestNewNumberIsUnconditional(t *testing.T) {
	f := sharedFS(t)
	word := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", "{{ interface | WORD }}", 1)
	real, err := library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(word)}}, library.WritebackOptions{NewNumber: true})
	if err != nil {
		t.Fatal(err)
	}
	apply(f, real)
	lib, _ := library.Load(f)
	if got := realOf(t, lib, shared10+"/template.ttp"); got != sharedCmd+"/templates/3.ttp" {
		t.Errorf("1.0 is on %s", got)
	}
	if strings.Contains(string(f[sharedCmd+"/templates/1.ttp"].Data), "WORD") {
		t.Error("template 1 changed")
	}
}

// A stamp in the same write updates template 1's entry for every version
// that uses it (gottp_version alone): not a change of theirs to refuse.
func TestNewNumberWithARestamp(t *testing.T) {
	f := sharedFS(t)
	f["example-os/versions/1-2.yaml"] = &fstest.MapFile{Data: []byte("commands:\n  show-arp:\n    schema: 1\n    template: 1\nsoftware_version: \"1.2\"\n")}
	word := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", "{{ interface | WORD }}", 1)
	stamped := strings.Replace(string(viewFile(f, shared11+"/manifest.yaml")), "gottp_version: v0.5.0", "gottp_version: v0.6.0", 1)
	_, err := library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(word)}, {Path: shared11 + "/manifest.yaml", Data: []byte(stamped)}}, library.WritebackOptions{NewNumber: true})
	if err != nil {
		t.Errorf("err = %v", err)
	}
}

// A multi-input parser shares a template like any other: a change that
// breaks the other version's sample set is refused.
func TestSharedChangeOfAMultiInputTemplate(t *testing.T) {
	f := dirFS(t, "../testdata/multi-input-library")
	const cmd = "example-os/commands/interfaces-with-version"
	f["example-os/versions/1-2-4-a.yaml"] = &fstest.MapFile{Data: []byte("commands:\n  interfaces-with-version:\n    template: 1\nsoftware_version: 1.2(4)A\n")}
	for _, in := range []string{"interfaces", "version"} {
		f[cmd+"/samples/1-2-4-a/edge-3/"+in+".txt"] = f[cmd+"/samples/1-2-3-a/edge-1/"+in+".txt"]
	}
	f[cmd+"/expected/1-2-4-a/edge-3.json"] = f[cmd+"/expected/1-2-3-a/edge-1.json"]
	replaceIn(f, cmd+"/command.yaml", "samples:\n", "samples:\n  1-2-4-a:\n    edge-3:\n      software_version: 1.2(4)A\n      version_source: asserted\n")
	if _, err := library.Load(f); err != nil {
		t.Fatal(err)
	}
	upper := strings.Replace(string(f[cmd+"/templates/1.ttp"].Data), "{{ status }}", "{{ status | upper }}", 1)
	_, err := library.Writeback(f, []parser.File{{Path: "example-os/1-2-3-a/interfaces-with-version/template.ttp", Data: []byte(upper)}})
	var se *library.SharedChangeError
	if !errors.As(err, &se) || !reflect.DeepEqual(se.FailingParsers(), []string{"example-os/1-2-4-a/interfaces-with-version"}) || se.Failing[0].Reason != library.SharedFails {
		t.Errorf("err = %v", err)
	}
}

// B1: a sample with no approved output whose output changes (Gi0/2 to
// GI0/2) is refused, never changed silently.
func TestSharedChangeOfAnUnapprovedOutput(t *testing.T) {
	f := sharedFS(t)
	delete(f, sharedCmd+"/expected/1-1/lab-1.json")
	upper := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", "{{ interface | upper }}", 1)
	files := []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(upper)}}
	_, err := library.Writeback(f, files)
	var se *library.SharedChangeError
	if !errors.As(err, &se) || !reflect.DeepEqual(se.Failing, []library.SharedFailure{{Parser: shared11, Reason: library.SharedOutputChanged, Samples: []string{"lab-1"}}}) || !strings.Contains(err.Error(), "output changed on unapproved sample: lab-1") {
		t.Fatalf("err = %v", err)
	}
	// With 1.1's approved output in place, the same change fails its
	// compare instead.
	g := sharedFS(t)
	_, err = library.Writeback(g, files)
	if !errors.As(err, &se) || se.Failing[0].Reason != library.SharedFails {
		t.Errorf("approved: %v", err)
	}
}

// B2: a version with no samples of the command (a whole-list copy) can't
// show a change passes: refused, even when every other version passes.
func TestSharedChangeReachingAVersionWithNoSamples(t *testing.T) {
	f := sharedFS(t)
	f["example-os/versions/1-2.yaml"] = &fstest.MapFile{Data: []byte("commands:\n  show-arp:\n    schema: 1\n    template: 1\nsoftware_version: \"1.2\"\n")}
	word := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", "{{ interface | WORD }}", 1)
	_, err := library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(word)}})
	var se *library.SharedChangeError
	if !errors.As(err, &se) || !reflect.DeepEqual(se.Failing, []library.SharedFailure{{Parser: "example-os/1-2/show-arp", Reason: library.SharedNoSamples, Samples: []string{}}}) {
		t.Errorf("err = %v", err)
	}
}

// Every version that uses it written with the same change: theirs, with
// no check of anyone else.
func TestSharedChangeForEveryUserIsTheirs(t *testing.T) {
	f := sharedFS(t)
	edited := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", `{{ interface | re("Gi0/[01]") }}`, 1)
	real, err := library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(edited)}, {Path: shared11 + "/template.ttp", Data: []byte(edited)}})
	if err != nil || len(real) != 1 || real[0].Path != sharedCmd+"/templates/1.ttp" {
		t.Errorf("%v %v", real, err)
	}
}

// B3: a change that comes with other provenance (an approval, a model's
// generator) never reaches another version: refused as a provenance
// change; with NewNumber, the writing version gets its own template.
func TestSharedChangeWithOtherProvenance(t *testing.T) {
	f := sharedFS(t)
	edited := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", "{{ interface | WORD }}", 1)
	approved, err := parser.StampManifest(viewFile(f, shared10+"/manifest.yaml"), "", "2026-12-08T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	model := strings.Replace(string(viewFile(f, shared10+"/manifest.yaml")), "generator: human", fmt.Sprintf("generator: model\n  model_id: example-model\n  allowlist_version: %d", parser.LatestAllowlistVersion()), 1)
	for name, m := range map[string][]byte{"approved": approved, "model": []byte(model)} {
		files := []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(edited)}, {Path: shared10 + "/manifest.yaml", Data: m}}
		_, err := library.Writeback(f, files)
		var se *library.SharedChangeError
		if !errors.As(err, &se) || !reflect.DeepEqual(se.Failing, []library.SharedFailure{{Parser: shared11, Reason: library.SharedProvenance, Samples: []string{}}}) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		g := sharedFS(t)
		real, err := library.Writeback(g, files, library.WritebackOptions{NewNumber: true})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		apply(g, real)
		lib, err := library.Load(g)
		if err != nil {
			t.Fatal(err)
		}
		if got := realOf(t, lib, shared10+"/template.ttp"); got != sharedCmd+"/templates/3.ttp" {
			t.Errorf("%s: 1.0 is on %s", name, got)
		}
		if got := realOf(t, lib, shared11+"/template.ttp"); got != sharedCmd+"/templates/1.ttp" || strings.Contains(string(g[sharedCmd+"/templates/1.ttp"].Data), "WORD") {
			t.Errorf("%s: 1.1 is on %s", name, got)
		}
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// A save addressed to template 1 (platform + command + number) is held to
// the rule for every version that uses it.
func TestWriteTemplate(t *testing.T) {
	f := sharedFS(t)
	ref, err := library.ParseTemplateRef(sharedCmd + "/templates/1.ttp")
	if err != nil || ref != (library.TemplateRef{Platform: "example-os", CommandStem: "show-arp", Number: 1}) {
		t.Fatalf("%+v %v", ref, err)
	}
	lib, _ := library.Load(f)
	if got := lib.Users(ref); !reflect.DeepEqual(got, []string{shared10, shared11}) {
		t.Errorf("users %v", got)
	}
	old := string(f[sharedCmd+"/templates/1.ttp"].Data)
	ok := strings.Replace(old, "{{ interface }}", "{{ interface | WORD }}", 1)
	real, err := library.WriteTemplate(f, ref, []byte(ok), nil)
	if err != nil || len(real) != 1 || real[0].Path != sharedCmd+"/templates/1.ttp" {
		t.Fatalf("%v %v", real, err)
	}
	// Breaking 1.0, the version it is written through, is refused too.
	breaks10 := strings.Replace(old, "{{ interface }}", `{{ interface | re("Gi0/2") }}`, 1)
	_, err = library.WriteTemplate(f, ref, []byte(breaks10), nil)
	var se *library.SharedChangeError
	if !errors.As(err, &se) || !reflect.DeepEqual(se.FailingParsers(), []string{shared10}) {
		t.Fatalf("err = %v", err)
	}
	// A new number is for the versions that want a change: refused here.
	if _, err := library.WriteTemplate(f, ref, []byte(breaks10), nil, library.WritebackOptions{NewNumber: true}); err == nil || !strings.Contains(err.Error(), "save it through the software versions that want it") {
		t.Errorf("new number: %v", err)
	}
	for _, bad := range []string{"example-os/1-0/show-arp", sharedCmd + "/templates/0", sharedCmd + "/templates/x.ttp", "example-os/commands/Show/templates/1"} {
		if _, err := library.ParseTemplateRef(bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

// Approving template 1 approves every version that uses it, in place.
func TestApproveTemplate(t *testing.T) {
	f := sharedFS(t)
	replaceIn(f, sharedCmd+"/templates.yaml", "      accepted: \"2026-12-06T10:00:00Z\"\n    schema: 1\n", "    schema: 1\n")
	ref, _ := library.ParseTemplateRef(sharedCmd + "/templates/1")
	res, err := library.ApproveTemplate(f, ref, library.ApproveOptions{GottpVersion: "v0.6.0", Accepted: mustTime("2026-12-08T09:00:00Z")})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed || len(res.Parsers) != 2 {
		t.Fatalf("%+v", res)
	}
	apply(f, res.Files)
	tc, _ := library.ParseTemplatesConfig(f[sharedCmd+"/templates.yaml"].Data)
	if tc.Templates[1].Provenance.Accepted != "2026-12-08T09:00:00Z" || len(tc.Templates) != 2 {
		t.Errorf("templates.yaml:\n%s", f[sharedCmd+"/templates.yaml"].Data)
	}
}

// S1: approving a template never changes an approved output (1.1's,
// regressed to Gi9/9), and reports outputs that are new.
func TestApproveTemplateNeverChangesAnApprovedOutput(t *testing.T) {
	f := sharedFS(t)
	replaceIn(f, sharedCmd+"/expected/1-1/lab-1.json", "Gi0/2", "Gi9/9")
	ref, _ := library.ParseTemplateRef(sharedCmd + "/templates/1")
	_, err := library.ApproveTemplate(f, ref, library.ApproveOptions{GottpVersion: "v0.6.0", Accepted: mustTime("2026-12-08T09:00:00Z")})
	if err == nil || !strings.Contains(err.Error(), "would change "+shared11+"'s approved output of lab-1") || !strings.Contains(err.Error(), "gottp approve "+shared11) {
		t.Errorf("a changed output: %v", err)
	}
	g := sharedFS(t)
	delete(g, sharedCmd+"/expected/1-1/lab-1.json")
	res, err := library.ApproveTemplate(g, ref, library.ApproveOptions{GottpVersion: "v0.6.0", Accepted: mustTime("2026-12-08T09:00:00Z")})
	if err != nil {
		t.Fatal(err)
	}
	if want := []library.ApproveNewOutputs{{Parser: shared11, Samples: []string{"lab-1"}}}; !reflect.DeepEqual(res.NewOutputs, want) {
		t.Errorf("new outputs %v", res.NewOutputs)
	}
}

// S2: a version with no samples is skipped, not stamped.
func TestApproveTemplateSkipsAVersionWithNoSamples(t *testing.T) {
	f := sharedFS(t)
	f["example-os/versions/1-2.yaml"] = &fstest.MapFile{Data: []byte("commands:\n  show-arp:\n    schema: 1\n    template: 1\nsoftware_version: \"1.2\"\n")}
	ref, _ := library.ParseTemplateRef(sharedCmd + "/templates/1")
	res, err := library.ApproveTemplate(f, ref, library.ApproveOptions{GottpVersion: "v0.6.0", Accepted: mustTime("2026-12-08T09:00:00Z")})
	if err != nil {
		t.Fatal(err)
	}
	if want := []library.ApproveSkipped{{Parser: "example-os/1-2/show-arp", Reason: library.SkipNoSamples}}; !res.Passed || len(res.Parsers) != 2 || !reflect.DeepEqual(res.Skipped, want) {
		t.Fatalf("%+v", res)
	}
	apply(f, res.Files)
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	tc, _ := library.ParseTemplatesConfig(f[sharedCmd+"/templates.yaml"].Data)
	if got := lib.Users(ref); !reflect.DeepEqual(got, []string{"example-os/1-2/show-arp"}) {
		t.Errorf("template 1 is used by %v afterwards, want only the skipped 1.2", got)
	}
	tmpl, _, _ := lib.Pointer("example-os/1-2/show-arp")
	if tc.Templates[tmpl].Provenance.GottpVersion == "v0.6.0" {
		t.Errorf("1.2 was stamped:\n%s", f[sharedCmd+"/templates.yaml"].Data)
	}
}

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// stamp and init write the layout arranged by command: a stamp updates
// templates.yaml, never a view path; init writes library.yaml alone.
func TestStampAndInitWriteTheLayout(t *testing.T) {
	f := sharedFS(t)
	res, err := library.Stamp(f, &library.StampOptions{GottpVersion: "v0.7.0"})
	if err != nil || res.Refused {
		t.Fatalf("%+v %v", res, err)
	}
	var paths []string
	for _, x := range res.Files {
		paths = append(paths, x.Path)
	}
	if want := []string{sharedCmd + "/templates.yaml"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("stamp writes %v, want %v", paths, want)
	}
	files, err := library.Init(library.InitOptions{Name: "x", ID: "0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10"})
	if err != nil || len(files) != 1 || files[0].Path != library.LibraryFile {
		t.Errorf("init: %v %v", files, err)
	}
}
