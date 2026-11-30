package yang

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ysDepthCase is a module m that nests deep in one way, with an instance
// as deep as its schema.
type ysDepthCase struct {
	name, module, data string
	// gottpOK: gottp decides (at or below its limits); otherwise it
	// fails with an UnsupportedError.
	gottpOK bool
}

func ysDepthModule(body string) string {
	return "module m {\n namespace \"urn:m\";\n prefix m;\n" + body + "}\n"
}

// nested containers c<n-1> { ... c0 { leaf x } }, and the instance.
func ysDepthNest(n int) (string, string) {
	s := "leaf x { type string; }\n"
	data := `{"x": "a"}`
	for i := 0; i < n; i++ {
		s = fmt.Sprintf("container c%d {\n%s}\n", i, s)
		if i < n-1 {
			data = fmt.Sprintf(`{"c%d": %s}`, i, data)
		}
	}
	return ysDepthModule(s), fmt.Sprintf(`{"m:c%d": %s}`, n-1, data)
}

// n containers, each in its own grouping: the statements nest three deep,
// the schema n.
func ysDepthUses(n int) (string, string) {
	var b strings.Builder
	b.WriteString("container c0 { uses g1; }\n")
	data := `{"x": "a"}`
	for i := 1; i < n; i++ {
		fmt.Fprintf(&b, "grouping g%d { container c%d { uses g%d; } }\n", i, i, i+1)
	}
	fmt.Fprintf(&b, "grouping g%d { leaf x { type string; } }\n", n)
	for i := n - 1; i >= 1; i-- {
		data = fmt.Sprintf(`{"c%d": %s}`, i, data)
	}
	return ysDepthModule(b.String()), fmt.Sprintf(`{"m:c0": %s}`, data)
}

// an argument of n '+'-joined strings, or a double-quoted string of n
// escapes.
func ysDepthArg(arg string) (string, string) {
	return ysDepthModule(" description " + arg + ";\n leaf x { type string; }\n"), `{"m:x": "a"}`
}

func ysDepthAnydata(n int) (string, string) {
	v := `"a"`
	for i := 0; i < n; i++ {
		v = `{"k": ` + v + `}`
	}
	return ysDepthModule(" anydata a;\n"), `{"m:a": ` + v + `}`
}

func ysDepthCases() []ysDepthCase {
	var cases []ysDepthCase
	add := func(name string, ok bool, mod, data string) {
		cases = append(cases, ysDepthCase{name, mod, data, ok})
	}
	plus := func(n int) string { return strings.TrimSuffix(strings.Repeat(`"a" + `, n), " + ") }
	esc := func(n int) string { return `"` + strings.Repeat(`\n`, n) + `"` }
	// module, n containers, leaf and type: n+3 levels of statements.
	m, d := ysDepthNest(ysMaxNesting - 3)
	add("nesting at the limit", true, m, d)
	m, d = ysDepthNest(ysMaxNesting - 2)
	add("nesting past the limit", false, m, d)
	// n containers and the leaf: n+1 schema levels below the root.
	m, d = ysDepthUses(ysMaxNesting - 1)
	add("schema at the limit", true, m, d)
	m, d = ysDepthUses(ysMaxNesting)
	add("schema past the limit", false, m, d)
	// module, its substatements and description take three parser frames.
	m, d = ysDepthArg(plus(ysMaxParseFrames - 3))
	add("'+' joins at the limit", true, m, d)
	m, d = ysDepthArg(plus(ysMaxParseFrames - 2))
	add("'+' joins past the limit", false, m, d)
	m, d = ysDepthArg(esc(ysMaxParseFrames - 4))
	add("escapes at the limit", true, m, d)
	m, d = ysDepthArg(esc(ysMaxParseFrames - 3))
	add("escapes past the limit", false, m, d)
	m, d = ysDepthArg(plus(300) + ` + ` + esc(ysMaxParseFrames-300-4))
	add("joins and escapes at the limit", true, m, d)
	m, d = ysDepthArg(plus(300) + ` + ` + esc(ysMaxParseFrames-300-3))
	add("joins and escapes past the limit", false, m, d)
	m, d = ysDepthAnydata(ysMaxNesting)
	add("anydata at the limit", true, m, d)
	m, d = ysDepthAnydata(ysMaxNesting + 1)
	add("anydata past the limit", false, m, d)
	// Where yangson raises RecursionError.
	m, d = ysDepthNest(500)
	add("deep nesting", false, m, d)
	m, d = ysDepthArg(plus(1200))
	add("many '+' joins", false, m, d)
	m, d = ysDepthArg(esc(1200))
	add("many escapes", false, m, d)
	return cases
}

func writeDepthCase(t *testing.T, c ysDepthCase) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "m.yang"), []byte(c.module), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "library.json"), []byte(ysLib("m", "")), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestYangsonDepth: gottp decides an instance of a module nested up to its
// limits (ysMaxNesting, ysMaxParseFrames) and fails with an
// UnsupportedError past them, where yangson may raise RecursionError.
func TestYangsonDepth(t *testing.T) {
	for _, c := range ysDepthCases() {
		dir := writeDepthCase(t, c)
		m, err := LoadYangsonModel(osFS{}, ysLib("m", ""), dir)
		got := ""
		if err == nil {
			got, _ = ysRun(t, m, ysTestCase{data: c.data})
		} else {
			got = err.Error()
		}
		var ue *UnsupportedError
		unsup := errors.As(err, &ue) || strings.HasPrefix(got, "gottp can't decide what yangson does here: ")
		switch {
		case c.gottpOK && got != "valid":
			t.Errorf("%s: %s, want valid", c.name, got)
		case !c.gottpOK && (!unsup || !strings.Contains(got, "RecursionError")):
			t.Errorf("%s: %s, want an UnsupportedError naming RecursionError", c.name, got)
		}
	}
}

// TestYangsonDepthOracle checks the limits against yangson
// (GOTTP_YANGSON_PYTHON): with 200 more frames on Python's stack than a
// direct call has (Python TTP's own take about 20), yangson loads every
// model gottp decides, and gives the same verdict.
func TestYangsonDepthOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	const script = `
import json, sys
from yangson import DataModel

def at_depth(n, f):
    return f() if n == 0 else at_depth(n - 1, f)

for c in json.load(sys.stdin):
    def run():
        dm = DataModel(open(c["dir"] + "/library.json").read(), [c["dir"]])
        inst = dm.from_raw(json.loads(c["data"]))
        inst.validate()
        return "valid"
    try:
        out = at_depth(c["extra"], run)
    except RecursionError:
        out = "RecursionError"
    except Exception as e:
        out = type(e).__name__ + ": " + str(e)
    print(json.dumps(out))
`
	cases := ysDepthCases()
	var reqs []map[string]interface{}
	for _, c := range cases {
		extra := 200
		if !c.gottpOK {
			extra = 0
		}
		reqs = append(reqs, map[string]interface{}{"dir": writeDepthCase(t, c), "data": c.data, "extra": extra})
	}
	in, _ := json.Marshal(reqs)
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("%d results for %d cases:\n%s", len(lines), len(cases), out)
	}
	for i, c := range cases {
		var got string
		if err := json.Unmarshal([]byte(lines[i]), &got); err != nil {
			t.Fatal(err)
		}
		switch {
		case c.gottpOK && got != "valid":
			t.Errorf("%s: yangson %s, gottp valid", c.name, got)
		case strings.HasPrefix(c.name, "deep") || strings.HasPrefix(c.name, "many"):
			if got != "RecursionError" {
				t.Errorf("%s: yangson %s, want RecursionError", c.name, got)
			}
		}
	}
}
