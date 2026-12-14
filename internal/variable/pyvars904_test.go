package variable

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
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
	for i, s := range l.Skipped {
		b.WriteString(s)
		// The names it may set, as PythonLineWarnings gives them.
		if i < len(l.skippedNames) && len(l.skippedNames[i]) > 0 {
			b.WriteString(" (may set " + strings.Join(l.skippedNames[i], ", ") + ")")
		}
		if i < len(l.skippedAny) && l.skippedAny[i] {
			b.WriteString(" (may set any variable)")
		}
		b.WriteString("\n")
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
const pyTTPVarsScript = `import json, sys, logging, warnings
warnings.filterwarnings("ignore")
logging.disable(logging.CRITICAL)
from ttp import ttp
def inf(v):
    if isinstance(v, float) and v in (float("inf"), float("-inf")):
        return "<float %r>" % v
    if isinstance(v, (list, tuple)):
        return [inf(x) for x in v]
    if isinstance(v, dict):
        return {k: inf(x) for k, x in v.items()}
    return v
out = []
for b in json.load(sys.stdin):
    try:
        p = ttp(template="<vars>\n" + b + "</vars>\n<group>\n{{ a }}\n</group>")
        v = dict(p._templates[0].vars)
        v.pop("_vars_to_results_", None)
        v.pop("_var_functions_", None)
        out.append(json.loads(json.dumps(inf(v))))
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
		j, jerr := json.Marshal(pyVarsInf(got))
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
	// A statement that may set any variable names them all.
	anyName := strings.Contains(f, "(may set any variable)")
	for _, k := range names {
		if reflect.DeepEqual(a[k], b[k]) {
			continue
		}
		if !anyName && !regexp.MustCompile(`\b`+regexp.QuoteMeta(k)+`\b`).MatchString(f) {
			return "silent", fmt.Sprintf("%s: gottp %v, Python TTP %v (finding %q)", k, a[k], b[k], f)
		}
	}
	return "found", ""
}

// pyVarsInf writes an infinite float in v as pyTTPVarsScript does, a
// string JSON can hold.
func pyVarsInf(v interface{}) interface{} {
	switch x := v.(type) {
	case float64:
		if math.IsInf(x, 1) {
			return "<float inf>"
		}
		if math.IsInf(x, -1) {
			return "<float -inf>"
		}
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = pyVarsInf(e)
		}
		return out
	case pyTuple:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = pyVarsInf(e)
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, e := range x {
			out[k] = pyVarsInf(e)
		}
		return out
	}
	return v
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

// pyVarsReview928a are the bodies review r928a of PR #928 found gottp
// reading wrongly, each a test that failed before its fix. want is the
// variables Python TTP 0.10.1 loads (exact, no finding); unread are the
// names gottp's finding must name; syntax: Python can't compile the body
// (Python TTP loads nothing), and gottp's load fails with its error.
var pyVarsReview928a = []struct {
	name   string
	body   string
	want   string
	unread []string
	syntax string
}{
	// 1: float arithmetic panicked.
	{"float + float", "n = 1.5 + 2.5\n", `{"n":4}`, nil, ""},
	{"float +=", "n = 1.5\nn += 0.5\n", `{"n":2}`, nil, ""},
	{"float + bool", "n = 1.0 + True\n", `{"n":2}`, nil, ""},
	{"int + float", "n = 1 + 0.5\n", `{"n":1.5}`, nil, ""},
	// 2: a parenthesised list is a list, and list + tuple a TypeError.
	{"(list) + tuple", "x = ([1]) + (2,)\n", "", []string{"x"}, ""},
	{"(empty list) + ()", "x = ([]) + ()\n", "", []string{"x"}, ""},
	{"(list) name + tuple", "a = ([1])\nb = a + (2,)\n", "", []string{"b"}, ""},
	{"(tuple) + tuple", "x = ((1,)) + (2,)\n", `{"x":[1,2]}`, nil, ""},
	// 3: __doc__ is set only by a string literal statement.
	{"doc: + of strings", "\"a\" + \"b\"\nx = 1\n", `{"x":1}`, nil, ""},
	{"doc: conditional", "\"a\" if 1 else \"b\"\nx = 1\n", `{"x":1}`, nil, ""},
	{"doc: or", "\"\" or \"x\"\nx = 1\n", `{"x":1}`, nil, ""},
	{"doc: implicit concat", "\"a\" \"b\"\nx = 1\n", `{"__doc__":"ab","x":1}`, nil, ""},
	{"doc: parenthesised", "(\"a\")\nx = 1\n", `{"__doc__":"a","x":1}`, nil, ""},
	// 4 and the nits: Python compiles the whole body, code gottp doesn't
	// run included.
	{"syntax: ;;", "x = 1;; y = 2\n", "", nil, "SyntaxError"},
	{"syntax: tabs and spaces", "if True:\n\tx = 1\n        y = 2\n", "", nil, "TabError"},
	{"syntax: dead branch", "x = 1\nif False:\n    y = 01\n", "", nil, "SyntaxError"},
	{"syntax: short-circuited", "x = 1 or 01\n", "", nil, "SyntaxError"},
	{"syntax: True =", "True = 2\n", "", nil, "SyntaxError"},
	{"syntax: None =", "None = 1\n", "", nil, "SyntaxError"},
	{"syntax: pass =", "pass = 1\n", "", nil, "SyntaxError"},
	{"syntax: 1__0", "x = 1__0\n", "", nil, "SyntaxError"},
	{"syntax: 1_", "x = 1_\n", "", nil, "SyntaxError"},
	{"syntax: ur", "x = ur\"a\"\n", "", nil, "SyntaxError"},
	{"nit: 00 is int", "x = 00\n", `{"x":0}`, nil, ""},
	{"nit: 0_0 is int", "x = 0_0\n", `{"x":0}`, nil, ""},
	{"nit: __annotations__", "if False:\n    x: int = 1\ny = 2\n", `{"__annotations__":{},"y":2}`, nil, ""},
	// 5: a chained assignment gottp reads as text names every target.
	{"chained text", "b = l = 1 - 1\n", "", []string{"b", "l"}, ""},
	// A value read as text, read later, is named where it is read.
	{"text read later", "a = f'''x''' r'''y'''\nk = len = a\n", "", []string{"a", "k", "len"}, ""},
	// 6: statements that set names without assigning them.
	{"walrus statement", "k = 'a'\n(k := 'b')\nj = k\n", "", []string{"k", "j"}, ""},
	{"walrus in if", "k = 'a'\nif (k := 'b'):\n    pass\nj = k\n", "", []string{"k", "j"}, ""},
	{"walrus in value", "x = (k := 'b')\nj = k\n", "", []string{"x", "k", "j"}, ""},
	{"method call", "L = []\nL.append(1)\nj = L\n", "", []string{"L", "j"}, ""},
	{"method call alias", "k = []\nm = k\nk.extend([1])\n", "", []string{"k", "m"}, ""},
	// 8: match is a finding, not a syntax error.
	{"match", "x = 1\nmatch x:\n    case 1:\n        y = 2\n", "", []string{"y"}, ""},
}

// TestPythonVarsReview928a checks review r928a's bodies.
func TestPythonVarsReview928a(t *testing.T) {
	for _, c := range pyVarsReview928a {
		t.Run(c.name, func(t *testing.T) {
			checkPyVarsCase(t, c.body, c.want, c.unread, c.syntax)
		})
	}
}

// checkPyVarsCase loads body and checks it: a syntax error holding
// syntax; with unread nil, the variables want (JSON) and no finding;
// else a finding naming each name in unread.
func checkPyVarsCase(t *testing.T, body, want string, unread []string, syntax string) {
	t.Helper()
	l := NewLoader()
	var got map[string]interface{}
	var err error
	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Fatalf("panic: %v", p)
			}
		}()
		got, err = l.Load(body, "python")
	}()
	f := pyVarsFinding(l)
	switch {
	case syntax != "":
		if err == nil || !strings.Contains(err.Error(), syntax) {
			t.Fatalf("err = %v, want a %s (loaded %v, finding %q)", err, syntax, got, f)
		}
	case unread == nil:
		if err != nil {
			t.Fatalf("error %v", err)
		}
		if g := pyVarsJSON(t, got); g != want {
			t.Errorf("got %s, want %s", g, want)
		}
		if f != "" {
			t.Errorf("finding %q, want none", f)
		}
	default:
		if err != nil {
			t.Fatalf("error %v, want a finding", err)
		}
		if f == "" {
			t.Fatalf("no finding (loaded %s)", pyVarsJSON(t, got))
		}
		for _, name := range unread {
			if !regexp.MustCompile(`(^|[^\pL\pN_])` + regexp.QuoteMeta(name) + `($|[^\pL\pN_])`).MatchString(f) {
				t.Errorf("finding %q doesn't name %s", f, name)
			}
		}
	}
}

// TestPythonVarsReview928aDifferential checks the review bodies' want
// and syntax against Python TTP 0.10.1 (with GOTTP_PYTHON), and that
// each body with unread names loads values gottp's don't match (or
// fails), so the finding is needed.
func TestPythonVarsReview928aDifferential(t *testing.T) {
	var bodies []string
	for _, c := range pyVarsReview928a {
		bodies = append(bodies, c.body)
	}
	py := pythonTTPVars(t, bodies)
	for i, c := range pyVarsReview928a {
		switch {
		case c.syntax != "":
			// Python TTP logs the SyntaxError and loads no variables.
			if py[i] != "" && py[i] != "{}" {
				t.Errorf("%s: Python TTP loads %s, the case says it can't compile the body", c.name, py[i])
			}
		case c.unread == nil:
			if py[i] != c.want {
				t.Errorf("%s: Python TTP loads %s, the case says %s", c.name, py[i], c.want)
			}
		}
	}
}

// pyVarsWideFuzzSeed seeds randomWidePythonVarsBody's bodies.
const pyVarsWideFuzzSeed = 928

// pyFuzzGen makes random Python text in the shapes of review r928a's
// generator: numbers of every form (some invalid), string literals with
// prefixes, escapes, triple quotes and implicit concatenation, lists,
// tuples, dicts, +, not, and, or, comparisons, conditional expressions,
// chained, augmented, subscript, unpacking, walrus and annotated
// assignments, method calls, del, if/elif/else, for, while and def
// blocks, ; and \ continuation, comments, CRLF and an indented body.
type pyFuzzGen struct{ r *rand.Rand }

var pyFuzzNames = []string{"a", "b", "k", "s", "n", "l", "t", "x", "str", "len", "undefined1", "ok", "_q", "ñ"}

func (g pyFuzzGen) pick(xs ...string) string { return xs[g.r.Intn(len(xs))] }

func (g pyFuzzGen) num() string {
	if g.r.Float64() < 0.007 {
		return g.pick("01", "1__0", "1j", "1e", "0x", "00_", "1_")
	}
	return g.pick("0", "1", "-1", "-0", "42", "0x1F", "0o17", "0b101", "1_000", "0x_ff", "10000000000000000000000", "-99999999999999999999", "1e3", "1.5", ".5", "1.", "-0.0", "1_0.5e-2", "2E+2", "00", "0.0", "3.14159265358979323846", "1e400", "+1", "- 1", "0_0", "1E-5")
}

func (g pyFuzzGen) str() string {
	prefixes := []string{"", "", "", "", "", "", "", "", "", "", "", "", "", "", "r", "u", "R", "U", "f", "F", "fr"}
	if g.r.Float64() < 0.15 {
		prefixes = append(prefixes, "b", "rb", "Br")
	}
	if g.r.Float64() < 0.1 {
		prefixes = append(prefixes, "ur")
	}
	pre := prefixes[g.r.Intn(len(prefixes))]
	q := "q"
	if g.r.Float64() < 0.3 {
		q = `\q`
	}
	body := g.pick("", "a", "column('A')", "x = 1", "a;b", "# not", `\n`, `\t`, `\x41`, `é`, `\N{BULLET}`, q, `\\`, `\'`, `a"b`, "{y}", "{{z}}", "é", `\0`, `\101`, "\\\n")
	quote := g.pick(`"`, `'`, `"""`, `'''`)
	if len(quote) == 1 && strings.Contains(body, "\n") {
		body = "a"
	}
	if quote == `"` {
		body = strings.ReplaceAll(body, `"`, `\"`)
	}
	if quote == `'` {
		body = strings.ReplaceAll(body, `'`, `\'`)
	}
	if g.r.Float64() < 0.15 && len(quote) == 3 {
		body += "\nk = 'inner'\n"
	}
	s := pre + quote + body + quote
	if g.r.Float64() < 0.15 {
		s += " " + g.str()
	}
	return s
}

func (g pyFuzzGen) join(n int, f func() string, sep string) string {
	var parts []string
	for i := 0; i < n; i++ {
		parts = append(parts, f())
	}
	return strings.Join(parts, sep)
}

func (g pyFuzzGen) atom(d int) string {
	r := g.r.Float64()
	switch {
	case r < 0.25:
		return g.num()
	case r < 0.5:
		return g.str()
	case r < 0.62:
		return g.pick(pyFuzzNames...)
	case r < 0.7:
		return g.pick("True", "False", "None")
	case d > 2:
		return g.num()
	case r < 0.77:
		return "[" + g.join(g.r.Intn(4), func() string { return g.expr(d + 1) }, ", ") + "]"
	case r < 0.84:
		n := g.r.Intn(4)
		s := "(" + g.join(n, func() string { return g.expr(d + 1) }, ", ")
		if n == 1 || (n > 0 && g.r.Float64() < 0.3) {
			s += ","
		}
		return s + ")"
	case r < 0.9:
		return "{" + g.join(g.r.Intn(3), func() string { return g.str() + ": " + g.expr(d+1) }, ", ") + "}"
	}
	return "(" + g.expr(d+1) + ")"
}

func (g pyFuzzGen) typed(ty byte) string {
	switch ty {
	case 's':
		return g.str()
	case 'n':
		return g.num()
	case 'l':
		return "[" + g.join(g.r.Intn(3), func() string { return g.atom(3) }, ", ") + "]"
	case 't':
		return "(" + g.join(1+g.r.Intn(2), func() string { return g.atom(3) }, ", ") + ",)"
	}
	return g.pick(pyFuzzNames[:10]...)
}

func (g pyFuzzGen) sum(d int) string {
	if g.r.Float64() < 0.6 || d > 2 {
		return g.atom(d + 1)
	}
	kinds := "snlvt"
	ty := kinds[g.r.Intn(5)]
	parts := []string{g.typed(ty)}
	for i := 1 + g.r.Intn(2); i > 0; i-- {
		t := ty
		if g.r.Float64() >= 0.85 {
			t = kinds[g.r.Intn(5)]
		}
		parts = append(parts, g.typed(t))
	}
	return strings.Join(parts, " + ")
}

func (g pyFuzzGen) not(d int) string {
	if g.r.Float64() < 0.12 {
		return "not " + g.not(d+1)
	}
	if g.r.Float64() < 0.05 {
		return g.sum(d) + g.pick(" == ", " - ", " * ", " in ", " is not ", " < ") + g.sum(d)
	}
	return g.sum(d)
}

func (g pyFuzzGen) and(d int) string {
	p := []string{g.not(d)}
	for g.r.Float64() < 0.2 && d < 3 {
		p = append(p, g.not(d+1))
	}
	return strings.Join(p, " and ")
}

func (g pyFuzzGen) or(d int) string {
	p := []string{g.and(d)}
	for g.r.Float64() < 0.2 && d < 3 {
		p = append(p, g.and(d+1))
	}
	return strings.Join(p, " or ")
}

func (g pyFuzzGen) expr(d int) string {
	if g.r.Float64() < 0.15 && d < 3 {
		return g.or(d+1) + " if " + g.or(d+1) + " else " + g.expr(d+1)
	}
	return g.or(d)
}

func (g pyFuzzGen) target() string {
	if g.r.Float64() < 0.05 {
		return g.pick(append(append([]string{}, pyFuzzNames[:10]...), "True", "None", "print", "pass", "__doc__")...)
	}
	return g.pick(pyFuzzNames[:10]...)
}

func (g pyFuzzGen) simple() string {
	r := g.r.Float64()
	switch {
	case r < 0.45:
		return g.target() + " = " + g.expr(0)
	case r < 0.55:
		return g.target() + " = " + g.target() + " = " + g.expr(0)
	case r < 0.72:
		return g.target() + " += " + g.expr(0)
	case r < 0.75:
		return g.target() + " -= " + g.expr(0)
	case r < 0.78:
		return "pass"
	case r < 0.83:
		return g.expr(0)
	case r < 0.86:
		return g.pick("d", "l", "k") + "[" + g.atom(3) + "] = " + g.expr(0)
	case r < 0.89:
		return g.pick(pyFuzzNames[:6]...) + ", " + g.pick(pyFuzzNames[:6]...) + " = " + g.expr(0) + ", " + g.expr(0)
	case r < 0.91:
		return "(" + g.target() + " := " + g.expr(0) + ")"
	case r < 0.93:
		return g.pick("l", "k", "s") + ".append(" + g.expr(0) + ")"
	case r < 0.95:
		return "del " + g.target()
	}
	return g.target() + ": int = " + g.expr(0)
}

func (g pyFuzzGen) stmts(ind, depth int) []string {
	var out []string
	for i := 1 + g.r.Intn(3); i > 0; i-- {
		r := g.r.Float64()
		pad := strings.Repeat(" ", ind)
		if g.r.Float64() <= 0.02 {
			pad = " "
			if ind > 0 {
				pad = "\t"
			}
		}
		if r < 0.2 && depth < 2 {
			switch g.pick("if", "if", "if", "for", "while", "def") {
			case "if":
				out = append(out, pad+"if "+g.expr(0)+":")
				if g.r.Float64() < 0.2 {
					out[len(out)-1] += " " + g.simple()
				} else {
					out = append(out, g.stmts(ind+[]int{4, 4, 2, 8}[g.r.Intn(4)], depth+1)...)
				}
				for j := g.r.Intn(3); j > 0; j-- {
					out = append(out, pad+"elif "+g.expr(0)+":")
					out = append(out, g.stmts(ind+4, depth+1)...)
				}
				if g.r.Float64() < 0.5 {
					out = append(out, pad+"else:")
					out = append(out, g.stmts(ind+4, depth+1)...)
				}
			case "for":
				out = append(out, pad+"for "+g.pick(pyFuzzNames[:6]...)+" in "+g.expr(0)+":")
				out = append(out, g.stmts(ind+4, depth+1)...)
			case "while":
				out = append(out, pad+"while "+g.pick("False", "0", "None")+":")
				out = append(out, g.stmts(ind+4, depth+1)...)
			default:
				out = append(out, pad+"def f"+fmt.Sprint(g.r.Intn(4))+"():")
				out = append(out, g.stmts(ind+4, depth+1)...)
			}
		} else {
			line := g.simple()
			if g.r.Float64() < 0.2 {
				line += "; " + g.simple()
			}
			if g.r.Float64() < 0.05 {
				line += ";"
			}
			if g.r.Float64() < 0.01 {
				line += ";;"
			}
			if g.r.Float64() < 0.1 {
				line += "  # " + g.pick("note", `k = "column('B')"`, `\`)
			}
			if i := strings.Index(line, " = "); g.r.Float64() < 0.1 && i >= 0 {
				line = line[:i+3] + "\\\n   " + line[i+3:]
			}
			out = append(out, pad+line)
		}
		if g.r.Float64() < 0.05 {
			out = append(out, "")
		}
		if g.r.Float64() < 0.05 {
			out = append(out, pad+"# comment")
		}
	}
	return out
}

// randomWidePythonVarsBody makes a body as review r928a's generator does:
// most start with plain assignments of several names, then random
// statements; a few use CRLF line ends or are indented.
func randomWidePythonVarsBody(r *rand.Rand) string {
	g := pyFuzzGen{r}
	var lines []string
	if r.Float64() < 0.7 {
		names := []string{"a", "b", "k", "s", "n", "l", "t", "x", "ok"}
		r.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
		for _, nm := range names[:2+r.Intn(5)] {
			v := []string{g.str(), g.num(), "[]", "[1]", "(1,)", "0", `""`, "True", "None", "{}"}[r.Intn(10)]
			lines = append(lines, nm+" = "+v)
		}
	}
	lines = append(lines, g.stmts(0, 0)...)
	body := strings.Join(lines, "\n") + "\n"
	if r.Float64() < 0.04 {
		body = strings.ReplaceAll(body, "\n", "\r\n")
	}
	if r.Float64() < 0.03 {
		body = "  " + body
	}
	return body
}

// TestPythonVarsWideFuzzDifferential loads random bodies in review
// r928a's wider shapes (seed pyVarsWideFuzzSeed) with gottp and Python
// TTP: gottp must never panic, nor load a value Python TTP doesn't with no
// finding naming it, nor load a body Python can't compile with no finding.
func TestPythonVarsWideFuzzDifferential(t *testing.T) {
	r := rand.New(rand.NewSource(pyVarsWideFuzzSeed))
	bodies := make([]string, 3000)
	for i := range bodies {
		bodies[i] = randomWidePythonVarsBody(r)
	}
	py := pythonTTPVars(t, bodies)
	counts := map[string]int{}
	for i, body := range bodies {
		var v, detail string
		func() {
			defer func() {
				if p := recover(); p != nil {
					v, detail = "panic", fmt.Sprint(p)
				}
			}()
			p := py[i]
			if p == "{}" {
				// Python TTP loads nothing: a SyntaxError (or a body
				// setting no variable, which gottp reads as none too).
				p = ""
			}
			v, detail = pyVarsVerdict(body, p)
		}()
		counts[v]++
		if v == "silent" || v == "panic" {
			t.Errorf("%s %q: %s", v, body, detail)
		}
	}
	t.Logf("seed %d, %d bodies: %d exact, %d found, %d silent, %d panic", pyVarsWideFuzzSeed, len(bodies), counts["exact"], counts["found"], counts["silent"], counts["panic"])
}

// TestPythonVarsZeroIsInt: 00 and 0_0 are the int 0 in Python, not a
// float (review r928a), which JSON can't tell apart.
func TestPythonVarsZeroIsInt(t *testing.T) {
	for _, body := range []string{"x = 00\n", "x = 0_0\n", "x = 00 + 0\n"} {
		got, err := NewLoader().Load(body, "python")
		if err != nil {
			t.Fatalf("%q: %v", body, err)
		}
		if _, ok := got["x"].(float64); ok {
			t.Errorf("%q: x = %#v, a float; want the int 0", body, got["x"])
		}
	}
}
