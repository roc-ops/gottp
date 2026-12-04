package pyre

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// inlineCases are regexes with whether each compiles, written inside a
// larger pattern, in gottp (goOK) and in Python 3.12's re (py).
var inlineCases = []struct {
	re       string
	goOK, py bool
}{
	{`up|down|administratively down`, true, true},
	{`[A-Za-z]+`, true, true},
	{`\d+(?:\.\d+)?`, true, true},
	{`(?i:up|down)`, true, true},
	// A named group compiles when its name isn't the line's, but
	// CheckInline refuses every one (namedInline).
	{`(?P<state>up)`, true, true},
	{`(?P<code>up)`, true, false}, // the line's own group name
	{`(?P<v>up)`, true, false},
	{`a\Z`, true, true},
	// Go-only syntax pyre keeps: Python rejects it.
	{`\pL+`, true, false},
	{`\p{Lu}`, true, false},
	{`[\p{L}]+`, true, false},
	{`a\z`, true, false},
	{`(?<state>up)`, true, false},
	{`(?i)up|down`, true, false}, // global flags, not at the start of the line's regex
	{`x(?i)up`, true, false},
	// Python-only syntax RE2 can't run.
	{`(?=up)\w+`, false, true},
	{`(a)\1`, false, true},
	{`a*+`, false, true},
	{`(?>a)`, false, true},
	{`(?<=a)b`, false, true},
	// Neither.
	{`[z-a]`, false, false},
	{`a**`, false, false},
	{`(up`, false, false},
	{`\q`, false, false},
}

// namedInline reports whether re has a (?P<name>...) group, which
// CheckInline refuses even where Python compiles it.
func namedInline(re string) bool { return strings.Contains(re, "(?P<") }

func TestCheckInline(t *testing.T) {
	for _, c := range inlineCases {
		err := CheckInline(c.re)
		if want := c.goOK && c.py && !namedInline(c.re); (err == nil) != want {
			t.Errorf("CheckInline(%q) = %v, want ok %v", c.re, err, want)
		}
		if _, err := Compile(c.re); (err == nil) != c.goOK {
			t.Errorf("Compile(%q) = %v, want ok %v", c.re, err, c.goOK)
		}
	}
}

// TestCheckInlinePython checks the py column against Python's re, compiling
// each regex as TTP places a re() regex: inside its line's regex.
func TestCheckInlinePython(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set")
	}
	res := make([]string, len(inlineCases))
	for i, c := range inlineCases {
		res[i] = c.re
	}
	arg, _ := json.Marshal(res)
	out, err := exec.Command(py, "-c", `
import json, re, sys, warnings
warnings.simplefilter("ignore")
ok = []
for r in json.loads(sys.argv[1]):
    try:
        re.compile(r"\n?(?P<code>\S+)\s+(?P<v>" + r + r")[\t ]*(?=\n)")
        ok.append(True)
    except re.error:
        ok.append(False)
print(json.dumps(ok))
`, string(arg)).Output()
	if err != nil {
		t.Fatal(err)
	}
	var ok []bool
	if err := json.Unmarshal(out, &ok); err != nil {
		t.Fatal(err)
	}
	for i, c := range inlineCases {
		if ok[i] != c.py {
			t.Errorf("Python compiles %q inside a line's regex: %v, the table says %v", c.re, ok[i], c.py)
		}
	}
}
