package library_test

import (
	"bytes"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// #703: a guard acceptance scoped to the command's templates.yaml is
// shown in each version's view as manifest.yaml (as command.yaml's are).
// Written back, it stays scoped to templates.yaml: unchanged, it
// round-trips; changed or removed, it goes through the same rules as any
// shared acceptance (#702), and it is never re-scoped to command.yaml.

// templatesScopedFS is the shared library with an acceptance of
// templates.yaml, and one of a version's sample beside it.
func templatesScopedFS(t *testing.T, accs ...guard.Acceptance) fstest.MapFS {
	t.Helper()
	f := taggedFS(t)
	if len(accs) == 0 {
		// In the order gottp writes them (sorted by scope).
		accs = []guard.Acceptance{acceptance("samples/1-0/lab-1.txt", "Gi0/5"), acceptance("templates.yaml", "Gi0/0")}
	}
	f[sharedCmd+"/guard.yaml"] = encodeGuard(t, accs...)
	return f
}

// viewGuard is version dir's guard.yaml as the view holds it, unchanged.
func viewGuard(f fstest.MapFS, dir string) parser.File {
	return parser.File{Path: dir + "/guard.yaml", Data: viewFile(f, dir+"/guard.yaml")}
}

// sameGuardBytes checks that a write left the command's guard.yaml
// byte for byte as the library has it (or didn't write it).
func sameGuardBytes(t *testing.T, name string, f fstest.MapFS, real []parser.File) {
	t.Helper()
	for _, r := range real {
		if r.Path == sharedCmd+"/guard.yaml" && !bytes.Equal(r.Data, f[r.Path].Data) {
			t.Errorf("%s: guard.yaml changed:\n%s\nwas:\n%s", name, r.Data, f[r.Path].Data)
		}
	}
}

func TestWritebackTemplatesScopeRoundTrips(t *testing.T) {
	f := templatesScopedFS(t)
	if v := string(viewFile(f, shared10+"/guard.yaml")); !strings.Contains(v, "scope: manifest.yaml") {
		t.Fatalf("the view doesn't show templates.yaml's acceptance as manifest.yaml:\n%s", v)
	}
	for name, write := range map[string][]parser.File{
		"1.0 alone":     {viewGuard(f, shared10)},
		"2.0 alone":     {viewGuard(f, shared20)},
		"1.0 and 1.1":   {viewGuard(f, shared10), viewGuard(f, shared11)},
		"every version": {viewGuard(f, shared10), viewGuard(f, shared11), viewGuard(f, shared20)},
	} {
		real, err := library.Writeback(f, write)
		if err != nil {
			t.Errorf("%s, unchanged: %v", name, err)
			continue
		}
		sameGuardBytes(t, name, f, real)
	}

	// Through the library API's other entry: a version's whole view
	// folder written back as it is (an editor save).
	lib, _ := library.Load(f)
	var all []parser.File
	for _, p := range []string{"manifest.yaml", "template.ttp", "guard.yaml"} {
		data, err := readView(lib, shared10+"/"+p)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, parser.File{Path: shared10 + "/" + p, Data: data})
	}
	real, err := library.Writeback(f, all)
	if err != nil {
		t.Fatalf("1.0's folder, unchanged: %v", err)
	}
	sameGuardBytes(t, "1.0's folder", f, real)

	// command.yaml and templates.yaml both accepting the same value,
	// differently: the view shows one; written back unchanged, both stay.
	cy := acceptance("command.yaml", "Gi0/0")
	cy.Reason = "the command's own example"
	g := templatesScopedFS(t, cy, acceptance("templates.yaml", "Gi0/0"))
	real, err = library.Writeback(g, []parser.File{viewGuard(g, shared10)})
	if err != nil {
		t.Fatalf("both, unchanged: %v", err)
	}
	sameGuardBytes(t, "both", g, real)
}

func TestWritebackTemplatesScopeChange(t *testing.T) {
	f := templatesScopedFS(t)
	changed := acceptance("manifest.yaml", "Gi0/0")
	changed.Reason = "a documentation port name"
	own := acceptance("samples/lab-1.txt", "Gi0/5")

	// One version alone reaches the others: a CommandWideError.
	_, err := library.Writeback(f, []parser.File{guardFile(t, shared10, changed, own)})
	var cw *library.CommandWideError
	if !errors.As(err, &cw) || strings.Join(cw.Versions, " ") != shared11+" "+shared20 || !strings.Contains(err.Error(), "on templates.yaml") {
		t.Fatalf("changed by 1.0 alone: %v", err)
	}
	real, err := library.Writeback(f, []parser.File{guardFile(t, shared10, changed, own)}, library.WritebackOptions{CommandWide: cw.Versions})
	if err != nil {
		t.Fatal(err)
	}
	checkTemplatesScope(t, "changed, confirmed", real, changed.Reason)

	// Every version alike: written, still on templates.yaml.
	real, err = library.Writeback(f, []parser.File{guardFile(t, shared10, changed, own), guardFile(t, shared11, changed), guardFile(t, shared20, changed)})
	if err != nil {
		t.Fatal(err)
	}
	checkTemplatesScope(t, "changed by every version", real, changed.Reason)

	// Two versions differing is refused, naming both.
	_, err = library.Writeback(f, []parser.File{guardFile(t, shared10, changed, own), viewGuard(f, shared11)})
	if err == nil || !strings.Contains(err.Error(), shared10) || !strings.Contains(err.Error(), shared11) || !strings.Contains(err.Error(), "templates.yaml") {
		t.Errorf("changed by 1.0, kept by 1.1: %v", err)
	}
}

func TestWritebackTemplatesScopeRemoval(t *testing.T) {
	f := templatesScopedFS(t)
	own := acceptance("samples/lab-1.txt", "Gi0/5")
	_, err := library.Writeback(f, []parser.File{guardFile(t, shared10, own)})
	var cw *library.CommandWideError
	if !errors.As(err, &cw) || strings.Join(cw.Versions, " ") != shared11+" "+shared20 {
		t.Fatalf("removed by 1.0 alone: %v", err)
	}
	real, err := library.Writeback(f, []parser.File{guardFile(t, shared10, own)}, library.WritebackOptions{CommandWide: cw.Versions})
	if err != nil {
		t.Fatal(err)
	}
	if got := guardOf(t, real); len(got) != 1 || got["samples/1-0/lab-1.txt Gi0/5"].Value == "" {
		t.Errorf("removed, confirmed: %v", got)
	}
	// Removed by 1.0, kept by 1.1: refused.
	_, err = library.Writeback(f, []parser.File{guardFile(t, shared10, own), viewGuard(f, shared11)})
	if err == nil || !strings.Contains(err.Error(), shared10) || !strings.Contains(err.Error(), shared11) {
		t.Errorf("removed by 1.0, kept by 1.1: %v", err)
	}
	// Removed by every version: written.
	real, err = library.Writeback(f, []parser.File{guardFile(t, shared10, own), guardFile(t, shared11), guardFile(t, shared20)})
	if err != nil {
		t.Fatal(err)
	}
	if got := guardOf(t, real); len(got) != 1 {
		t.Errorf("removed by every version: %v", got)
	}
}

func TestWritebackTemplatesScopeMultiVersion(t *testing.T) {
	f := templatesScopedFS(t)
	changed := acceptance("manifest.yaml", "Gi0/0")
	changed.Reason = "a documentation port name"
	// 1.0 and 1.1 change it alike; 2.0 uses it and isn't written.
	_, err := library.Writeback(f, []parser.File{guardFile(t, shared10, changed), guardFile(t, shared11, changed)})
	var cw *library.CommandWideError
	if !errors.As(err, &cw) || strings.Join(cw.Versions, " ") != shared20 {
		t.Fatalf("changed by 1.0 and 1.1: %v", err)
	}
	real, err := library.Writeback(f, []parser.File{guardFile(t, shared10, changed), guardFile(t, shared11, changed)}, library.WritebackOptions{CommandWide: cw.Versions})
	if err != nil {
		t.Fatal(err)
	}
	checkTemplatesScope(t, "changed by 1.0 and 1.1, confirmed", real, changed.Reason)

	// A new acceptance of manifest.yaml with another value still goes to
	// command.yaml, beside the kept templates.yaml one.
	nv := acceptance("manifest.yaml", "Gi0/7")
	real, err = library.Writeback(f, []parser.File{
		guardFile(t, shared10, acceptance("manifest.yaml", "Gi0/0"), nv),
		guardFile(t, shared11, acceptance("manifest.yaml", "Gi0/0"), nv),
		guardFile(t, shared20, acceptance("manifest.yaml", "Gi0/0"), nv),
	})
	if err != nil {
		t.Fatal(err)
	}
	got := guardOf(t, real)
	if _, ok := got["templates.yaml Gi0/0"]; !ok {
		t.Errorf("templates.yaml's lost: %v", got)
	}
	if _, ok := got["command.yaml Gi0/7"]; !ok {
		t.Errorf("the new one isn't on command.yaml: %v", got)
	}
	if _, ok := got["command.yaml Gi0/0"]; ok {
		t.Errorf("templates.yaml's re-scoped to command.yaml: %v", got)
	}
}

// checkTemplatesScope checks that the written guard.yaml holds the
// templates.yaml acceptance with reason, and none on command.yaml.
func checkTemplatesScope(t *testing.T, name string, real []parser.File, reason string) {
	t.Helper()
	got := guardOf(t, real)
	if got["templates.yaml Gi0/0"].Reason != reason {
		t.Errorf("%s: templates.yaml's = %+v, want reason %q (all: %v)", name, got["templates.yaml Gi0/0"], reason, got)
	}
	for k := range got {
		if strings.HasPrefix(k, "command.yaml ") {
			t.Errorf("%s: re-scoped to command.yaml: %v", name, got)
		}
	}
}

func readView(lib *library.Library, p string) ([]byte, error) {
	return fs.ReadFile(lib.View(), p)
}

// #707 review: two entries of one version's guard.yaml landing on the
// same acceptance (a parser-scope one expanded onto templates.yaml, and
// templates.yaml's own shown as manifest.yaml) with different decisions
// are refused, naming both, instead of one being dropped.
func TestWritebackRefusesTwoEntriesForOneAcceptance(t *testing.T) {
	// "v0.5.0" is in templates.yaml (gottp_version), so a parser-scope
	// acceptance of it reaches templates.yaml.
	tv := acceptance("templates.yaml", "v0.5.0")
	f := templatesScopedFS(t, tv)
	ps := acceptance(guard.ScopeParser, "v0.5.0")
	ps.Reason = "a version string, not a host"
	shown := acceptance("manifest.yaml", "v0.5.0")
	for name, write := range map[string]parser.File{
		"parser first":   guardFile(t, shared10, ps, shown),
		"manifest first": guardFile(t, shared10, shown, ps),
	} {
		_, err := library.Writeback(f, []parser.File{write}, library.WritebackOptions{CommandWide: []string{shared11, shared20}})
		if err == nil || !strings.Contains(err.Error(), "templates.yaml") || !strings.Contains(err.Error(), ps.Reason) || !strings.Contains(err.Error(), tv.Reason) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The same decision twice is one acceptance, not a conflict.
	same := ps
	same.Reason = tv.Reason
	if _, err := library.Writeback(f, []parser.File{guardFile(t, shared10, same, shown)}, library.WritebackOptions{CommandWide: []string{shared11, shared20}}); err != nil {
		t.Errorf("alike: %v", err)
	}
}
