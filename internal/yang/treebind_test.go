package yang

import (
	"os"
	"path/filepath"
	"testing"
)

func bindSources(t *testing.T, names ...string) []Source {
	t.Helper()
	var srcs []Source
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join("testdata", "tree", "bind", n+".yang"))
		if err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, Source{Name: n, Content: string(b)})
	}
	return srcs
}

// TestResolveBindings: yang= paths resolve as a template's check resolves
// them (FindSchemaByPath, #883 re-check D and E): a prefix is each loaded
// module's own, never a viewer's import alias; a path gottp refuses
// (ambiguous, not found, ending on a choice) binds nothing.
func TestResolveBindings(t *testing.T) {
	// ex-pc imports ex-pd as "pa", but ex-pe's own prefix is pa.
	got, errs, err := ResolveBindings(bindSources(t, "ex-pc", "ex-pd", "ex-pe"), []string{"pa:dev/extra", "pa:dev.id", "pd:dev/extra", "dev/id", "ex-pd:dev/extra", "pa:nope"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"pa:dev/extra":    "ex-pe:dev/extra",
		"pa:dev.id":       "ex-pe:dev/id",
		"pd:dev/extra":    "ex-pd:dev/extra",
		"ex-pd:dev/extra": "ex-pd:dev/extra",
	}
	if len(got) != len(want) {
		t.Errorf("bindings = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s binds %q, want %q", k, got[k], v)
		}
	}
	if errs["dev/id"] == "" || errs["pa:nope"] == "" {
		t.Errorf("errors = %v, want dev/id (in two modules) and pa:nope", errs)
	}

	// Two modules with prefix ex: both forms are refused.
	got, errs, err = ResolveBindings(bindSources(t, "ex-pa", "ex-pb"), []string{"ex:system/name", "system/name", "ex-pa:system/name"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["ex-pa:system/name"] != "ex-pa:system/name" {
		t.Errorf("bindings = %v, want only ex-pa:system/name", got)
	}
	if errs["ex:system/name"] == "" || errs["system/name"] == "" {
		t.Errorf("errors = %v", errs)
	}
}
