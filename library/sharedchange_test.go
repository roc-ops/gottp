package library_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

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

// An edit that breaks 1.1 is refused, naming 1.1 and its failing sample;
// with KeepFailing, only 1.1 moves, to a new template holding the old
// text, and 1.0 keeps template 1 with the change.
func TestSharedChangeThatBreaksAVersion(t *testing.T) {
	f := sharedFS(t)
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
	for _, s := range []string{shared11 + " (lab-1)", "--keep-failing", "keep_failing"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("the message doesn't say %q: %v", s, err)
		}
	}

	real, err := library.Writeback(f, files, library.WritebackOptions{KeepFailing: true})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, r := range real {
		paths = append(paths, r.Path)
	}
	if want := []string{sharedCmd + "/templates.yaml", sharedCmd + "/templates/1.ttp", sharedCmd + "/templates/3.ttp", "example-os/versions/1-1.yaml"}; !reflect.DeepEqual(sorted(paths), want) {
		t.Fatalf("writes %v, want %v", sorted(paths), want)
	}
	apply(f, real)
	if string(f[sharedCmd+"/templates/1.ttp"].Data) != edited || string(f[sharedCmd+"/templates/3.ttp"].Data) != old {
		t.Errorf("template 1:\n%s\ntemplate 3:\n%s", f[sharedCmd+"/templates/1.ttp"].Data, f[sharedCmd+"/templates/3.ttp"].Data)
	}
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if got := realOf(t, lib, shared10+"/template.ttp"); got != sharedCmd+"/templates/1.ttp" {
		t.Errorf("1.0 moved to %s", got)
	}
	if got := realOf(t, lib, shared11+"/template.ttp"); got != sharedCmd+"/templates/3.ttp" {
		t.Errorf("1.1 is on %s", got)
	}
	// 1.1 keeps its provenance (its approval) on its new number.
	tc, _ := library.ParseTemplatesConfig(f[sharedCmd+"/templates.yaml"].Data)
	if tc.Templates[3].Provenance != tc.Templates[1].Provenance || tc.Templates[3].Schema != 1 {
		t.Errorf("templates.yaml:\n%s", f[sharedCmd+"/templates.yaml"].Data)
	}
	if got := statuses(runTests(t, f, nil)); !got[shared10] || !got[shared11] || !got[shared20] {
		t.Errorf("after: %v", got)
	}
}

// The same for a shared draft revision: one that 1.1's output doesn't
// validate against is refused, and kept off 1.1 with KeepFailing.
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
	real, err := library.Writeback(f, files, library.WritebackOptions{KeepFailing: true})
	if err != nil {
		t.Fatal(err)
	}
	apply(f, real)
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	if got := realOf(t, lib, shared10+"/schema.yang"); got != sharedCmd+"/schema/1.yang" {
		t.Errorf("1.0 is on %s", got)
	}
	if got := realOf(t, lib, shared11+"/schema.yang"); got != sharedCmd+"/schema/3.yang" || string(f[sharedCmd+"/schema/3.yang"].Data) != old {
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
