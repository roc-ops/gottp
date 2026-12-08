package test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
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
		_, err := gottp.CompileTemplate(tmpl + "\n<group name=\"g\">\na {{ a }}\n</group>")
		if err == nil || !strings.Contains(err.Error(), "nope.") {
			t.Errorf("%s: err = %v, want an error naming the path", tmpl, err)
		}
	}
}

// TestIncludeDirectory checks that include= naming a directory reads every
// file in it, symlinks to files included, in name order (TTP's load_files).
func TestIncludeDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir("lk", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"a.yaml": "Gi1: one\nGi2: a\n", "target.yaml": "Gi2: b\n"} {
		dir := "lk"
		if name == "target.yaml" {
			dir = "."
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A symlink to a file is a file, as os.path.isfile follows it.
	if err := os.Symlink(filepath.Join(dir, "target.yaml"), filepath.Join("lk", "b.yaml")); err != nil {
		t.Fatal(err)
	}
	ct, err := gottp.CompileTemplate(`<lookup name="L" load="yaml" include="lk"/>
<group name="g">
interface {{ n | lookup("L", add_field="f") }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\ninterface Gi2\n"}, nil, nil)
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
		ct, err := gottp.CompileTemplate(c.tmpl + "\n<group name=\"g\">\na {{ a }}\n</group>")
		if err != nil {
			t.Fatalf("%s: %v", c.tmpl, err)
		}
		if w := strings.Join(ct.GetWarnings(), "\n"); !strings.Contains(w, c.warning) {
			t.Errorf("%s: warnings %q, want one with %q", c.tmpl, w, c.warning)
		}
		// A body that is not loaded gets that one warning, not one per line.
		if w := strings.Join(ct.GetWarnings(), "\n"); strings.Contains(c.warning, "not loaded") && strings.Contains(w, "not a name = value line") {
			t.Errorf("%s: warnings %q, want no per-line warning", c.tmpl, w)
		}
	}
}

// lookupEditTemplate is a lookup whose result a macro edits.
const lookupEditTemplate = `<lookup name="t" load="csv">
k,v
Gi1,one
</lookup>
<group name="i" macro="m">
interface {{ n | lookup("t", add_field="x") }}
</group>`

// lookupEditReplaceTemplate is a lookup whose replacing result a macro edits.
const lookupEditReplaceTemplate = `<lookup name="t" load="csv">
k,v
Gi1,one
</lookup>
<group name="i" macro="m">
interface {{ n | lookup("t") }}
</group>`

// editLookupMacro appends "!" to the field v of the dict under key.
func editLookupMacro(key string) gottp.MacroFunc {
	return func(d map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
		if row, ok := d[key].(map[string]interface{}); ok {
			if s, ok := row["v"].(string); ok {
				row["v"] = s + "!"
			}
		}
		return d, true, nil
	}
}

// TestLookupResultIsACopy checks that a macro editing a lookup's result
// doesn't edit the compiled lookup table, which every Parse shares. Within
// a parse the two records hold one copy, as in TTP both hold the table's
// dict, so the macro's edits of both show in both ("one!!", #293).
func TestLookupResultIsACopy(t *testing.T) {
	for _, tc := range []struct{ tmpl, key, want string }{
		{lookupEditTemplate, "x", `[{"i":[{"n":"Gi1","x":{"v":"one!!"}},{"n":"Gi1","x":{"v":"one!!"}}]}]`},
		{lookupEditReplaceTemplate, "n", `[{"i":[{"n":{"v":"one!!"}},{"n":{"v":"one!!"}}]}]`},
	} {
		ct, err := gottp.CompileTemplateWithOptions(tc.tmpl, &gottp.CompileOptions{Functions: &gottp.Functions{Macro: map[string]gottp.MacroFunc{"m": editLookupMacro(tc.key)}}})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\ninterface Gi1\n"}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := json.Marshal(res)
			if string(got) != tc.want {
				t.Errorf("parse %d: got %s, want %s", i, got, tc.want)
			}
		}
	}
}

// TestLookupConcurrentParsesEditResults runs Parses at once whose macro
// edits the lookup's result; run with -race.
func TestLookupConcurrentParsesEditResults(t *testing.T) {
	ct, err := gottp.CompileTemplateWithOptions(lookupEditTemplate, &gottp.CompileOptions{Functions: &gottp.Functions{Macro: map[string]gottp.MacroFunc{"m": editLookupMacro("x")}}})
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"i":[{"n":"Gi1","x":{"v":"one!!"}},{"n":"Gi1","x":{"v":"one!!"}}]}]`
	errs := make(chan string, 16)
	done := make(chan struct{})
	for g := 0; g < 8; g++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for i := 0; i < 20; i++ {
				res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\ninterface Gi1\n"}, nil, nil)
				if err != nil {
					errs <- err.Error()
					return
				}
				if got, _ := json.Marshal(res); string(got) != want {
					errs <- string(got)
					return
				}
			}
		}()
	}
	for g := 0; g < 8; g++ {
		<-done
	}
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// A <vars> or <lookup> value with a bytes literal fails the compile
// (#242): Python TTP loads bytes, which gottp has no value for. An ini
// interpolation error fails it too: Python TTP's load_ini doesn't catch it
// (#307). A configparser read error is a warning, and what was read before
// it stays, as TTP logs it.
func TestVarsBytesAndINIErrors(t *testing.T) {
	g := "<group name=\"g\">\ni {{ n }}\n</group>"
	for _, tt := range []struct{ tpl, want string }{
		{"<vars>\nb = b\"x\"\n</vars>\n" + g, "a bytes literal"},
		{"<vars name=\"v\">\nd = {\"a\": rb'x'}\n</vars>\n" + g, "a bytes literal"},
		{"<lookup name=\"l\">\nk = b\"x\"\n</lookup>\n" + g, "a bytes literal"},
		{"<vars load=\"ini\">\n[a]\nx = %(nope)s\n</vars>\n" + g, "InterpolationMissingOptionError"},
		{"<lookup name=\"l\" load=\"ini\">\n[a]\nx = 5%\n</lookup>\n" + g, "InterpolationSyntaxError"},
		// TTP raises it for an <output> or <input> body too.
		{"<output load=\"ini\">\n[x]\na = 5%\n</output>\n" + g, "InterpolationSyntaxError"},
		{"<input load=\"ini\">\n[x]\na = %(nope)s\n</input>\n" + g, "InterpolationMissingOptionError"},
		// PyYAML loads !!binary as bytes.
		{"<vars load=\"yaml\">\nB: !!binary aGVsbG8=\n</vars>\n" + g, "!!binary"},
		{"<lookup name=\"l\" load=\"yaml\">\na: !!binary aGVsbG8=\n</lookup>\n" + g, "!!binary"},
		{"<vars>\nx = \"a\" b\"b\"\n</vars>\n" + g, "cannot mix bytes and nonbytes literals"},
	} {
		if _, err := gottp.CompileTemplate(tt.tpl); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: error = %v, want one containing %q", tt.tpl, err, tt.want)
		}
	}
	ct, err := gottp.CompileTemplate("<vars name=\"v\" load=\"ini\">\n[a]\nx = 1\nx = 2\n</vars>\n" + g)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range ct.GetWarnings() {
		found = found || strings.Contains(w, "DuplicateOptionError")
	}
	if !found {
		t.Errorf("no DuplicateOptionError warning: %q", ct.GetWarnings())
	}
}

// A template saved by a gottp before v0.3 (no ConfigParserINI) holds what
// the old ini loader gave. Loading one fails when its ini data shows that
// configparser reads it differently, and warns about any other ini tag
// (#307); one saved now loads as it was saved.
func TestLoadOldINITemplate(t *testing.T) {
	g := "<group name=\"g\">\ni {{ n }}\n</group>"
	old := func(t *testing.T, tpl string) []byte {
		t.Helper()
		ct, err := gottp.CompileTemplate(tpl)
		if err != nil {
			t.Fatal(err)
		}
		data, err := gottp.SaveCompiledTemplate(ct, "json")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(data, []byte(`"ConfigParserINI": true`)) {
			t.Fatalf("saved template has no ConfigParserINI: %s", data)
		}
		return bytes.Replace(data, []byte(`"ConfigParserINI": true,`), nil, -1)
	}
	for _, tt := range []struct{ tpl, want string }{
		{"<lookup name=\"l\" load=\"ini\">\n[DEFAULT]\nd = 1\n[a]\nx = 1\n</lookup>\n" + g, "[DEFAULT]"},
		{"<lookup name=\"l\" load=\"ini\">\n[a]\nx = 100%%\n</lookup>\n" + g, "configparser interpolates"},
		{"<vars name=\"v\" load=\"ini\">\n[a]\nx = 100%%\n</vars>\n" + g, "<vars name=\"v\""},
	} {
		if _, err := gottp.LoadCompiledTemplate(old(t, tt.tpl), "json"); err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "recompile") {
			t.Errorf("%q: error = %v, want one containing %q", tt.tpl, err, tt.want)
		}
	}
	tpl := "<lookup name=\"l\" load=\"ini\">\n[a]\nx = 1\n</lookup>\n" + g
	ct, err := gottp.LoadCompiledTemplate(old(t, tpl), "json")
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(ct.GetWarnings(), "\n"); !strings.Contains(w, "<lookup name=\"l\" load=\"ini\">") || !strings.Contains(w, "recompile") {
		t.Errorf("no old-ini warning: %q", w)
	}
	// Saved now: no warning.
	cur, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	data, err := gottp.SaveCompiledTemplate(cur, "json")
	if err != nil {
		t.Fatal(err)
	}
	ct, err = gottp.LoadCompiledTemplate(data, "json")
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(ct.GetWarnings(), "\n"); strings.Contains(w, "recompile") {
		t.Errorf("warning on a current template: %q", w)
	}
}
