package variable

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// pyVarsShapes are python <vars> bodies in the shapes of #904. want is
// the variables Python TTP 0.10.1 loads (as JSON), which gottp must load
// with no finding; with unread, gottp can't follow the body and must say
// so (a finding naming each variable it can't read, in names), whatever
// it loads. TestPythonVarsShapesDifferential checks want against Python
// TTP.
var pyVarsShapes = []struct {
	name   string
	body   string
	want   string   // JSON of the variables (with !unread)
	unread []string // the names gottp's finding must name
}{
	// Assignments inside triple-quoted strings are text, not code.
	{"triple multi-line", "k = \"column('A')\"\ndoc = \"\"\"\nk = \"upper\"\n\"\"\"\n", `{"doc":"\nk = \"upper\"\n","k":"column('A')"}`, nil},
	{"triple single-quoted", "k = 'column(\"A\")'\ndoc = '''\nk = 'upper'\n'''\n", `{"doc":"\nk = 'upper'\n","k":"column(\"A\")"}`, nil},
	{"triple same line", "k = \"column('A')\"\ndoc = \"\"\"k = 'upper'\"\"\"\n", `{"doc":"k = 'upper'","k":"column('A')"}`, nil},
	{"triple opens on the line", "k = \"column('A')\"\ndoc = \"\"\"first\nk = 'upper'\nlast\"\"\"\n", `{"doc":"first\nk = 'upper'\nlast","k":"column('A')"}`, nil},
	{"triple then a statement", "doc = \"\"\"a\nk = 'upper'\"\"\"; k = \"column('A')\"\n", `{"doc":"a\nk = 'upper'","k":"column('A')"}`, nil},
	{"triple dict value", "k = \"column('A')\"\nd = {\"x\": \"\"\"\nk = 'upper'\n\"\"\"}\n", `{"d":{"x":"\nk = 'upper'\n"},"k":"column('A')"}`, nil},
	{"triple list value", "k = \"column('A')\"\nl = ['''\nk = \"upper\"\n''', 'b']\n", `{"k":"column('A')","l":["\nk = \"upper\"\n","b"]}`, nil},
	// A first statement that is a string is the docstring, __doc__.
	{"triple bare docstring", "\"\"\"\nk = 'upper'\n\"\"\"\nk = \"column('A')\"\n", `{"__doc__":"\nk = 'upper'\n","k":"column('A')"}`, nil},
	{"triple bare string later", "k = \"column('A')\"\n\"\"\"\nk = 'upper'\n\"\"\"\n", `{"k":"column('A')"}`, nil},
	{"triple with a hash", "doc = \"\"\"a # not a comment\nk = 1\"\"\"\n", `{"doc":"a # not a comment\nk = 1"}`, nil},
	{"triple raw", "doc = r\"\"\"\\d+\nk = 1\"\"\"\n", `{"doc":"\\d+\nk = 1"}`, nil},
	{"triple escaped newline", "doc = \"\"\"a\\\nb\"\"\"\n", `{"doc":"ab"}`, nil},
	// Dead and live if blocks.
	{"if False", "k = \"column('A')\"\nif False:\n    k = \"upper\"\n", `{"k":"column('A')"}`, nil},
	{"if True", "k = \"column('A')\"\nif True:\n    k = \"upper\"\n", `{"k":"upper"}`, nil},
	{"if 0", "k = 'a'\nif 0:\n    k = 'b'\n    j = 1\n", `{"k":"a"}`, nil},
	{"if empty string", "k = 'a'\nif '':\n    k = 'b'\n", `{"k":"a"}`, nil},
	{"if empty list", "k = 'a'\nif []:\n    k = 'b'\n", `{"k":"a"}`, nil},
	{"if None", "k = 'a'\nif None:\n    k = 'b'\n", `{"k":"a"}`, nil},
	{"if name", "on = 0\nk = 'a'\nif on:\n    k = 'b'\n", `{"k":"a","on":0}`, nil},
	{"if not", "k = 'a'\nif not False:\n    k = 'b'\n", `{"k":"b"}`, nil},
	{"if else", "if False:\n    k = 'a'\nelse:\n    k = 'b'\n", `{"k":"b"}`, nil},
	{"if elif else", "x = 0\nif x:\n    k = 'a'\nelif 'y':\n    k = 'b'\nelse:\n    k = 'c'\n", `{"k":"b","x":0}`, nil},
	{"if inline", "k = 'a'\nif False: k = 'b'\n", `{"k":"a"}`, nil},
	{"if inline two", "k = 'a'\nif True: k = 'b'; j = 2\n", `{"j":2,"k":"b"}`, nil},
	{"if nested", "if True:\n    if False:\n        k = 'a'\n    else:\n        k = 'b'\n    j = 1\nz = 3\n", `{"j":1,"k":"b","z":3}`, nil},
	{"if and or", "k = 'a'\nif 0 or 'x' and 1:\n    k = 'b'\n", `{"k":"b"}`, nil},
	{"if block comment", "k = 'a'\nif False:\n    # k = 'c'\n\n    k = 'b'\n", `{"k":"a"}`, nil},
	{"if pass", "k = 'a'\nif True:\n    pass\n", `{"k":"a"}`, nil},
	// +=
	{"+= str", "k = \"upper | \"\nk += \"column('A')\"\n", `{"k":"upper | column('A')"}`, nil},
	{"+= int", "n = 1\nn += 2\n", `{"n":3}`, nil},
	{"+= float", "n = 1\nn += 0.5\n", `{"n":1.5}`, nil},
	{"+= list", "l = ['a']\nl += ['b']\n", `{"l":["a","b"]}`, nil},
	{"+= list alias", "a = ['x']\nb = a\nb += ['y']\n", `{"a":["x","y"],"b":["x","y"]}`, nil},
	{"+= tuple", "t = (1,)\nt += (2,)\n", `{"t":[1,2]}`, nil},
	{"+= in if", "k = 'a'\nif True:\n    k += 'b'\n", `{"k":"ab"}`, nil},
	{"+ expr", "k = 'upper' + ' | ' + \"column('A')\"\n", `{"k":"upper | column('A')"}`, nil},
	{"+ names", "a = 'x'\nb = a + 'y'\n", `{"a":"x","b":"xy"}`, nil},
	{"+ ints", "n = 1 + 2\n", `{"n":3}`, nil},
	// ; on one line
	{"semicolon", "k = \"upper\"; k = \"column('A')\"\n", `{"k":"column('A')"}`, nil},
	{"semicolon trailing", "k = 'a';\n", `{"k":"a"}`, nil},
	{"semicolon in string", "k = 'a;b'; j = \";\"\n", `{"j":";","k":"a;b"}`, nil},
	// \ continuation
	{"continuation", "k = \"upper | \" \\\n    \"column('A')\"\n", `{"k":"upper | column('A')"}`, nil},
	{"continuation +", "k = \"upper | \" + \\\n    \"column('A')\"\n", `{"k":"upper | column('A')"}`, nil},
	{"continuation name", "k \\\n= 'a'\n", `{"k":"a"}`, nil},
	{"continuation then line", "k = 'a' \\\n  'b'\nj = 1\n", `{"j":1,"k":"ab"}`, nil},
	// Conditional expressions.
	{"conditional", "k = \"upper\" if False else \"column('A')\"\n", `{"k":"column('A')"}`, nil},
	{"conditional true", "k = \"upper\" if 1 else \"column('A')\"\n", `{"k":"upper"}`, nil},
	{"conditional name", "on = True\nk = 'a' if on else 'b'\n", `{"k":"a","on":true}`, nil},
	{"conditional chained", "k = 'a' if 0 else 'b' if '' else 'c'\n", `{"k":"c"}`, nil},
	{"conditional +", "k = 'a' + 'b' if False else 'c' + 'd'\n", `{"k":"cd"}`, nil},
	// Other exact shapes.
	{"chained =", "a = b = 'x'\n", `{"a":"x","b":"x"}`, nil},
	{"name", "a = 1\nb = a\n", `{"a":1,"b":1}`, nil},
	{"multi-line list", "l = [\n  'a',  # c\n  'b',\n]\nk = 1\n", `{"k":1,"l":["a","b"]}`, nil},
	{"redefined", "k = 'a'\nk = 'b'\n", `{"k":"b"}`, nil},
	// Python code gottp can't follow: a finding names each variable.
	{"for", "k = 1\nfor i in [1, 2]:\n    k += i\n", "", []string{"i", "k"}},
	{"while", "k = 1\nwhile False:\n    k = 2\n", "", []string{"k"}},
	{"def", "def f():\n    return 1\nk = 1\n", "", []string{"f"}},
	{"if unknown", "k = 'a'\nif k == 'a':\n    k = 'b'\n", "", []string{"k"}},
	{"if unknown else", "k = 'a'\nif k == 'a':\n    j = 1\nelse:\n    m = 2\n", "", []string{"j", "m"}},
	{"subscript", "d = {}\nd['k'] = 1\n", "", []string{"d"}},
	{"unpack", "a, b = 1, 2\n", "", []string{"a", "b"}},
	{"+= mixed", "k = 'a'\nk += 1\n", "", []string{"k"}},
	{"+= undefined", "k += 'a'\n", "", []string{"k"}},
	{"-=", "n = 3\nn -= 1\n", "", []string{"n"}},
	{"conditional unknown", "k = 'a' if x else 'b'\n", "", []string{"k"}},
	{"del", "k = 1\ndel k\n", "", []string{"k"}},
	{"derived", "k = 1\nk -= 1\nj = k\n", "", []string{"j", "k"}},
	{"annotation", "k: int = 1\n", "", []string{"k"}},
}

// pyVarsFinding is the text of every finding the loader made: its
// warnings, the lines it skipped and the values it kept as text.
func pyVarsFinding(l *Loader) string {
	var b strings.Builder
	for _, w := range l.Warnings {
		b.WriteString(w + "\n")
	}
	for _, s := range l.Skipped {
		b.WriteString(s + "\n")
	}
	for _, nl := range l.NotLiteral {
		b.WriteString(nl.Key + " = " + nl.Value + "\n")
	}
	return b.String()
}

func pyVarsJSON(t *testing.T, v map[string]interface{}) string {
	j, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(j)
}

// TestPythonVarsShapes checks #904's shapes: gottp loads the variables
// Python TTP loads, with no finding, or says which it can't read.
func TestPythonVarsShapes(t *testing.T) {
	for _, c := range pyVarsShapes {
		t.Run(c.name, func(t *testing.T) {
			l := NewLoader()
			got, err := l.Load(c.body, "python")
			if c.unread == nil {
				if err != nil {
					t.Fatalf("error %v", err)
				}
				if g := pyVarsJSON(t, got); g != c.want {
					t.Errorf("got %s, want %s", g, c.want)
				}
				if f := pyVarsFinding(l); f != "" {
					t.Errorf("finding %q, want none", f)
				}
				return
			}
			f := pyVarsFinding(l)
			if err != nil {
				f += err.Error()
			}
			for _, name := range c.unread {
				if !regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(f) {
					t.Errorf("finding %q doesn't name %s", f, name)
				}
			}
		})
	}
}

// pyTTPVarsScript loads each python <vars> body (a JSON list on stdin)
// with Python TTP and prints, for each, its variables, or null when
// Python TTP fails or loads none.
const pyTTPVarsScript = `import json, sys, logging
logging.disable(logging.CRITICAL)
from ttp import ttp
out = []
for b in json.load(sys.stdin):
    try:
        p = ttp(template="<vars>\n" + b + "</vars>\n<group>\n{{ a }}\n</group>")
        v = dict(p._templates[0].vars)
        v.pop("_vars_to_results_", None)
        v.pop("_var_functions_", None)
        out.append(json.loads(json.dumps(v)))
    except Exception:
        out.append(None)
print(json.dumps(out))
`

// pythonTTPVars runs pyTTPVarsScript on bodies with GOTTP_PYTHON, and
// returns each body's variables as JSON, "" when Python TTP fails.
func pythonTTPVars(t *testing.T, bodies []string) []string {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set")
	}
	in, _ := json.Marshal(bodies)
	cmd := exec.Command(py, "-I", "-c", pyTTPVarsScript)
	cmd.Stdin = bytes.NewReader(in)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	var res []json.RawMessage
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(res))
	for i, r := range res {
		if string(r) == "null" {
			continue
		}
		var m map[string]interface{}
		if err := json.Unmarshal(r, &m); err != nil {
			t.Fatal(err)
		}
		j, _ := json.Marshal(m)
		got[i] = string(j)
	}
	return got
}

// TestPythonVarsShapesDifferential checks each shape's want against
// Python TTP 0.10.1 (with GOTTP_PYTHON).
func TestPythonVarsShapesDifferential(t *testing.T) {
	var bodies []string
	for _, c := range pyVarsShapes {
		bodies = append(bodies, c.body)
	}
	py := pythonTTPVars(t, bodies)
	for i, c := range pyVarsShapes {
		if c.unread == nil && py[i] != c.want {
			t.Errorf("%s: Python TTP loads %s, the case says %s", c.name, py[i], c.want)
		}
	}
}

// pyVarsVerdict compares gottp's loading of body with Python TTP's (py,
// "" when it fails): "exact" when gottp loads the same variables with no
// finding, "found" when it makes a finding naming every variable whose
// value differs (or fails, or Python TTP fails and gottp makes one),
// "silent" otherwise: a wrong value no finding names.
func pyVarsVerdict(body, py string) (verdict, detail string) {
	l := NewLoader()
	got, err := l.Load(body, "python")
	f := pyVarsFinding(l)
	if err != nil {
		f += err.Error()
	}
	var g string
	if err == nil {
		j, jerr := json.Marshal(got)
		if jerr != nil {
			return "found", jerr.Error()
		}
		g = string(j)
	}
	if g == py && f == "" {
		return "exact", ""
	}
	if py == "" || err != nil {
		if f != "" {
			return "found", ""
		}
		return "silent", fmt.Sprintf("gottp %s, Python TTP fails", g)
	}
	var a, b map[string]interface{}
	_ = json.Unmarshal([]byte(g), &a)
	_ = json.Unmarshal([]byte(py), &b)
	var names []string
	for k := range a {
		names = append(names, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	for _, k := range names {
		if reflect.DeepEqual(a[k], b[k]) {
			continue
		}
		if !regexp.MustCompile(`\b` + regexp.QuoteMeta(k) + `\b`).MatchString(f) {
			return "silent", fmt.Sprintf("%s: gottp %v, Python TTP %v (finding %q)", k, a[k], b[k], f)
		}
	}
	return "found", ""
}

// pyVarsFuzzSeed seeds randomPythonVarsBody's bodies.
const pyVarsFuzzSeed = 904

// randomPythonVarsBody makes a python <vars> body mixing #904's shapes:
// plain and chained assignments, triple-quoted strings holding
// assignments, if blocks (dead, live, with else, inline), +=, ; and \
// continuation, conditional expressions, and some code gottp can't follow.
func randomPythonVarsBody(r *rand.Rand) string {
	names := []string{"k", "j", "m"}
	name := func() string { return names[r.Intn(len(names))] }
	str := func() string {
		return []string{`"upper"`, `"column('A')"`, `'a'`, `"b | c"`, `''`}[r.Intn(5)]
	}
	atom := func() string {
		switch r.Intn(6) {
		case 0:
			return name()
		case 1:
			return []string{"0", "1", "2"}[r.Intn(3)]
		case 2:
			return []string{"True", "False", "None"}[r.Intn(3)]
		default:
			return str()
		}
	}
	expr := func() string {
		switch r.Intn(6) {
		case 0:
			return atom() + " + " + atom()
		case 1:
			return atom() + " if " + atom() + " else " + atom()
		case 2:
			return str() + " \\\n    " + str()
		case 3:
			return `"""` + "\n" + name() + " = " + str() + "\n" + `"""`
		default:
			return atom()
		}
	}
	var simple func() string
	simple = func() string {
		switch r.Intn(9) {
		case 0:
			return name() + " += " + atom()
		case 1:
			return name() + " = " + name() + " = " + atom()
		case 2:
			return simple() + "; " + name() + " = " + expr()
		case 3:
			return "pass"
		case 4:
			return name() + " -= 1"
		default:
			return name() + " = " + expr()
		}
	}
	var b strings.Builder
	n := 2 + r.Intn(5)
	for i := 0; i < n; i++ {
		switch r.Intn(8) {
		case 0:
			cond := []string{"False", "True", "0", "1", "''", name(), "not " + atom(), name() + " == 'a'"}[r.Intn(8)]
			b.WriteString("if " + cond + ":\n    " + simple() + "\n")
			if r.Intn(2) == 0 {
				b.WriteString("    " + simple() + "\n")
			}
			if r.Intn(3) == 0 {
				b.WriteString("else:\n    " + simple() + "\n")
			}
		case 1:
			b.WriteString("if " + atom() + ": " + simple() + "\n")
		case 2:
			b.WriteString(`"""` + "\n" + name() + " = " + str() + "\n" + `"""` + "\n")
		default:
			b.WriteString(simple() + "\n")
		}
	}
	return b.String()
}

// TestPythonVarsFuzzDifferential loads random bodies (seed
// pyVarsFuzzSeed) with gottp and Python TTP: gottp must never load a
// value Python TTP doesn't with no finding naming it.
func TestPythonVarsFuzzDifferential(t *testing.T) {
	r := rand.New(rand.NewSource(pyVarsFuzzSeed))
	bodies := make([]string, 600)
	for i := range bodies {
		bodies[i] = randomPythonVarsBody(r)
	}
	py := pythonTTPVars(t, bodies)
	counts := map[string]int{}
	for i, body := range bodies {
		v, detail := pyVarsVerdict(body, py[i])
		counts[v]++
		if v == "silent" {
			t.Errorf("%q: %s", body, detail)
		}
	}
	t.Logf("seed %d, %d bodies: %d exact, %d found, %d silent", pyVarsFuzzSeed, len(bodies), counts["exact"], counts["found"], counts["silent"])
}
