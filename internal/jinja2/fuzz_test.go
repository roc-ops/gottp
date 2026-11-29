package jinja2

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestFuzzAgainstJinja2 renders testdata/fuzz.json (gen_fuzz.py, with a
// fixed seed): random templates rendered by Jinja2 3.1.6. Where Jinja2
// raises, gottp must fail; where it renders, gottp must render the same
// text or fail as unsupported.
func TestFuzzAgainstJinja2(t *testing.T) {
	data, err := os.ReadFile("testdata/fuzz.json")
	if err != nil {
		t.Fatal(err)
	}
	checkRows(t, "fuzz.json", data)
}

// TestFuzzLiveJinja2 renders a fresh set of gen_fuzz.py's templates with
// the Jinja2 of GOTTP_PYTHON (which must be 3.1.6), from the seed in
// GOTTP_JINJA2_FUZZ_SEED (gen_fuzz.py's own seed by default), and checks
// gottp as TestFuzzAgainstJinja2 does. It skips without GOTTP_PYTHON or
// where that Python has no Jinja2 3.1.6.
func TestFuzzLiveJinja2(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON isn't set")
	}
	if out, err := exec.Command(py, "-I", "-c", "import jinja2; print(jinja2.__version__)").Output(); err != nil || strings.TrimSpace(string(out)) != "3.1.6" {
		t.Skipf("%s has no Jinja2 3.1.6", py)
	}
	args := []string{"-I", "testdata/gen_fuzz.py", "--n", "500", "--out", "-"}
	if seed := os.Getenv("GOTTP_JINJA2_FUZZ_SEED"); seed != "" {
		args = append(args, "--seed", seed)
	}
	data, err := exec.Command(py, args...).Output()
	if err != nil {
		t.Fatalf("gen_fuzz.py: %v", err)
	}
	checkRows(t, "gen_fuzz.py", data)
}

// checkRows checks rows of [template, expected, error] (matrix.json's
// form) against gottp.
func checkRows(t *testing.T, name string, data []byte) {
	t.Helper()
	ctx := loadContext(t)
	var rows [][3]*string
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	fails, unsupported := 0, 0
	for _, row := range rows {
		tpl, want, jerr := *row[0], row[1], *row[2]
		got, err := render(tpl, ctx)
		var je *Error
		switch {
		case jerr != "" && err == nil:
			t.Errorf("%q: Jinja2 raises %s; gottp rendered %q", tpl, jerr, got)
			fails++
		case jerr != "":
		case errors.As(err, &je) && je.Kind == "unsupported":
			unsupported++
		case err != nil:
			t.Errorf("%q: want %q, got error %v", tpl, *want, err)
			fails++
		case got != *want:
			t.Errorf("%q:\nwant %q\n got %q", tpl, *want, got)
			fails++
		}
	}
	t.Logf("%s: %d cases, %d unsupported in gottp", name, len(rows), unsupported)
	if fails > 0 {
		t.Errorf("%d of %d %s cases differ", fails, len(rows), name)
	}
}
