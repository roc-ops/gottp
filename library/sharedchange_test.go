package library_test

import (
	"errors"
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
	want := []library.SharedFailure{{Parser: shared11, Samples: []string{"lab-1"}}}
	if !reflect.DeepEqual(se.Failing, want) || !reflect.DeepEqual(se.Changed, []string{sharedCmd + "/templates/1.ttp"}) {
		t.Errorf("failing %v, changed %v", se.Failing, se.Changed)
	}
	for _, s := range []string{shared11 + " (lab-1)", "--new-number", "new_number"} {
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

// A version that failed before the change isn't held against it: only a
// sample that didn't fail and now does counts.
func TestSharedChangeIgnoresAnAlreadyFailingVersion(t *testing.T) {
	f := sharedFS(t)
	replaceIn(f, sharedCmd+"/expected/1-1/lab-1.json", "Gi0/2", "Gi9/9")
	edited := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", `{{ interface | re("Gi0/[01]") }}`, 1)
	if _, err := library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(edited)}}); err != nil {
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

// An approval that comes with a change of the text never approves the
// versions it reaches: that write gets its own template.
func TestSharedChangeNeverSpreadsAnApproval(t *testing.T) {
	f := sharedFS(t)
	edited := strings.Replace(string(f[sharedCmd+"/templates/1.ttp"].Data), "{{ interface }}", "{{ interface | WORD }}", 1)
	approved, err := parser.StampManifest(viewFile(f, shared10+"/manifest.yaml"), "", "2026-12-08T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	real, err := library.Writeback(f, []parser.File{{Path: shared10 + "/template.ttp", Data: []byte(edited)}, {Path: shared10 + "/manifest.yaml", Data: approved}})
	if err != nil {
		t.Fatal(err)
	}
	apply(f, real)
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if got := realOf(t, lib, shared10+"/template.ttp"); got != sharedCmd+"/templates/3.ttp" {
		t.Errorf("1.0 is on %s", got)
	}
	if got := realOf(t, lib, shared11+"/template.ttp"); got != sharedCmd+"/templates/1.ttp" || strings.Contains(string(f[sharedCmd+"/templates/1.ttp"].Data), "WORD") {
		t.Errorf("1.1 is on %s", got)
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
