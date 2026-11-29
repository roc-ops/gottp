package gottp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestIncludeMissingFileIsAnError checks that an include= naming no file
// fails the compile (Python TTP loads the path's own text as the data, and
// fails).
func TestIncludeMissingFileIsAnError(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tmpl := range []string{
		`<vars load="yaml" include="nope.yaml"/>`,
		`<lookup name="L" load="csv" include="nope.csv"/>`,
	} {
		_, err := CompileTemplate(tmpl + "\n<group name=\"g\">\na {{ a }}\n</group>")
		if err == nil || !strings.Contains(err.Error(), "nope.") {
			t.Errorf("%s: err = %v, want an error naming the path", tmpl, err)
		}
	}
}

// TestIncludeDirectory checks that include= naming a directory reads every
// file in it, in name order (TTP's load_files).
func TestIncludeDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir("lk", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"a.yaml": "Gi1: one\nGi2: a\n", "b.yaml": "Gi2: b\n"} {
		if err := os.WriteFile(filepath.Join("lk", name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ct, err := CompileTemplate(`<lookup name="L" load="yaml" include="lk"/>
<group name="g">
interface {{ n | lookup("L", add_field="f") }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(Inputs{"Default_Input": "interface Gi1\ninterface Gi2\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res)
	if want := `[{"g":[{"f":"one","n":"Gi1"},{"f":"b","n":"Gi2"}]}]`; string(b) != want {
		t.Errorf("got %s, want %s", b, want)
	}
}

// TestPythonBodyGottpCantReadWarns checks that a python <vars> or <lookup>
// body gottp can't read is a warning, not silently empty.
func TestPythonBodyGottpCantReadWarns(t *testing.T) {
	for _, c := range []struct{ tmpl, warning string }{
		{"<vars>\n{\"a\": 1 + 2}\n</vars>", "<vars> tag not loaded"},
		{"<lookup name=\"L\">\n[1, 2]\n</lookup>", "<lookup> L not loaded"},
		{"<vars>\na = 1\nimport os\n</vars>", `<vars> line "import os" is not a name = value line`},
		{"<lookup name=\"L\">\na = 1\nb = c\n</lookup>", "<lookup> b = c is not a Python literal"},
	} {
		ct, err := CompileTemplate(c.tmpl + "\n<group name=\"g\">\na {{ a }}\n</group>")
		if err != nil {
			t.Fatalf("%s: %v", c.tmpl, err)
		}
		if w := strings.Join(ct.GetWarnings(), "\n"); !strings.Contains(w, c.warning) {
			t.Errorf("%s: warnings %q, want one with %q", c.tmpl, w, c.warning)
		}
	}
}
