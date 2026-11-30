package variable

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
)

// pySyntaxBodies are python <vars> bodies, each with whether Python's
// compile raises SyntaxError (true) or not; PythonSyntaxCheck must find
// each error marked "found" and must never report one Python compiles.
var pySyntaxBodies = []struct {
	body  string
	err   bool // Python raises SyntaxError
	found bool // PythonSyntaxCheck reports it
}{
	{"\nx = 1\n", false, false},
	{"\nx = 1\npass\n", false, false},
	{"\nx = 1\nx += 1\n", false, false},
	{"\ns = \"\"\"a\nb\"\"\"\n", false, false},
	{"\ns = '''a\n  b\n'''\ny = 2\n", false, false},
	{"\nx = 1\nif x:\n    y = 2\n", false, false},
	{"\nx = 1\nif x:\n    y = 2\nelse:\n    y = 3\n", false, false},
	{"\ndef f():\n    return 1\nx = 1\n", false, false},
	{"\nx = 1\nfor i in [1]:\n    z = 3\n", false, false},
	{"\nx = [1,\n 2]\n", false, false},
	{"\nx = {\n  'a': 1,\n    'b': (2,\n 3)}\n", false, false},
	{"\nx = 1 # c :\n", false, false},
	{"\nx = 1; y = 2\n", false, false},
	{"\nx = 'a:'\n", false, false},
	{"\nx = 1 + \\\n  2\n", false, false},
	{"\nx = r'\\''\ny = b'\\x00'\nz = rb\"a\\\"\"\n", false, false},
	{"\nx = 1\nif x: y = 2\n", false, false},
	{"\nx = 1\nif x:\n    # comment\n\n    y = 2\n", false, false},
	{"\nx = {'k': lambda: 1}\n", false, false},
	{"\nx = [a for a in 'ab' if a]\n", false, false},
	{"\nif True:\n    if True:\n        x = 1\n    y = 2\nz = 3\n", false, false},
	{"\nx = 'é:'\nñ = 1\n", false, false},
	{"\n\tx = 1\n", true, false},
	{"\nx = )\n", true, true},
	{"\nx = (]\n", true, true},
	{"\nx = (\n", true, true},
	{"\nx = 'a\n", true, true},
	{"\nx = '''a\n", true, true},
	{"\nx = 1\n  y = 2\n", true, true},
	{"\n    x = 1\n    y = 2\n", true, true},
	{"\nx = 1\nif x:\ny = 2\n", true, true},
	{"\nx = 1\nif x:\n", true, true},
	{"\nif True:\n    x = 1\n  y = 2\n", true, true},
	{"\nx = 1 \\ 2\n", true, true},
	{"\nx = 1 +\n", true, false},
	{"\nx = = 1\n", true, false},
}

func TestPythonSyntaxCheck(t *testing.T) {
	for _, c := range pySyntaxBodies {
		err := PythonSyntaxCheck(c.body)
		if (err != nil) != c.found {
			t.Errorf("%q: error %v, want found=%v", c.body, err, c.found)
		}
		if c.found && !c.err {
			t.Errorf("%q: a case can't be found without being a SyntaxError", c.body)
		}
	}
}

// TestPythonSyntaxCheckDifferential checks the cases' err against
// Python's compile (with GOTTP_PYTHON).
func TestPythonSyntaxCheckDifferential(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set")
	}
	script := `import json, sys
out = []
for b in json.load(sys.stdin):
    try:
        compile(b, "<string>", "exec")
        out.append(False)
    except SyntaxError:
        out.append(True)
print(json.dumps(out))
`
	var bodies []string
	for _, c := range pySyntaxBodies {
		bodies = append(bodies, c.body)
	}
	in, _ := json.Marshal(bodies)
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = bytes.NewReader(in)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var want []bool
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatal(err)
	}
	for i, c := range pySyntaxBodies {
		if want[i] != c.err {
			t.Errorf("%q: Python's compile raises: %v, the case says %v", c.body, want[i], c.err)
		}
	}
}
