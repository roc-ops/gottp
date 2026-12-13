package call

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/internal/variable"
)

// testdata/python.json is recorded from Python TTP 0.10.1 (get_attributes)
// and difflib.get_close_matches by testdata/gen_python.py:
//
//	/tmp/gottp-venv/bin/python -I testdata/gen_python.py testdata/python.json
type pythonFixture struct {
	Candidates []string              `json:"candidates"`
	Guess      map[string][]string   `json:"guess"`
	Calls      map[string]pythonCall `json:"calls"`
}

type pythonCall struct {
	Name   string                 `json:"name"`
	Args   []interface{}          `json:"args"`
	Kwargs map[string]interface{} `json:"kwargs"`
	Strs   []string               `json:"strs"`
}

func loadFixture(t *testing.T) pythonFixture {
	t.Helper()
	b, err := os.ReadFile("testdata/python.json")
	if err != nil {
		t.Fatal(err)
	}
	var f pythonFixture
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// jsonRound normalizes a value the way the fixture was decoded.
func jsonRound(t *testing.T, v interface{}) interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGuessMatchesDifflib(t *testing.T) {
	f := loadFixture(t)
	for word, want := range f.Guess {
		got := Guess(word, f.Candidates)
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Guess(%q) = %q, difflib gives %q", word, got, want)
		}
	}
}

func TestParseMatchesTTP(t *testing.T) {
	f := loadFixture(t)
	for text, want := range f.Calls {
		c, err := Parse(text)
		if err != nil {
			t.Errorf("Parse(%q): %v", text, err)
			continue
		}
		if c.Name != want.Name {
			t.Errorf("Parse(%q).Name = %q, TTP %q", text, c.Name, want.Name)
		}
		args := jsonRound(t, c.Args)
		if args == nil {
			args = []interface{}{}
		}
		if !reflect.DeepEqual(args, jsonRound(t, want.Args)) {
			t.Errorf("Parse(%q).Args = %v, TTP %v", text, args, want.Args)
		}
		kw := map[string]interface{}{}
		for _, k := range c.Kwargs {
			kw[k.Key] = k.Value
		}
		if !reflect.DeepEqual(jsonRound(t, kw), jsonRound(t, want.Kwargs)) {
			t.Errorf("Parse(%q).Kwargs = %v, TTP %v", text, kw, want.Kwargs)
		}
		strs := c.Strs
		if strs == nil {
			strs = []string{}
		}
		if !reflect.DeepEqual(strs, want.Strs) {
			t.Errorf("Parse(%q).Strs = %q, TTP str() gives %q", text, strs, want.Strs)
		}
	}
}

// TestParseNames: what TTP's call expression makes of text that isn't a
// well-formed call. A piece broken off by a "|" in quotes is a name.
func TestParseNames(t *testing.T) {
	for text, name := range map[string]string{
		`re("UP`:      `re("UP`,
		`DOWN")`:      `DOWN")`,
		`sformat("a`:  `sformat("a`,
		`{}")`:        `{}")`,
		`upper `:      `upper`,
		`x (1)`:       `x`,
		`_start_`:     `_start_`,
		`to_int()`:    `to_int`,
		`f(  )`:       `f`,
		"f(\"x\" )":   "f",
		`DOWN)")`:     `DOWN)")`,
		`re("(?:UP`:   `re("(?:UP`,
		`ORPHRASE`:    `ORPHRASE`,
		`foo(bar`:     `foo(bar`,
		`contains(a)`: `contains`,
	} {
		c, err := Parse(text)
		if err != nil {
			t.Errorf("Parse(%q): %v", text, err)
			continue
		}
		if c.Name != name {
			t.Errorf("Parse(%q).Name = %q, want %q", text, c.Name, name)
		}
	}
}

// TestParseErrors: calls Python TTP can't read (SystemExit).
func TestParseErrors(t *testing.T) {
	for _, text := range []string{
		`f("x)`,
		`f((x)`,
		`f(x))`,
		`a(b)(c)`,
		`f(a=1, 2)`,
		`f(a=1, a=2)`,
		`f(,)`,
		`foo bar`,
		`f([1, 2)`,
		"f(\"a\nb\")",
		`f(` + strings.Repeat("[", 500) + strings.Repeat("]", 500) + `)`,
		// expressions Python evaluates and fails on, not bare words
		`set(...-...)`, `f(None + 1)`, `f(-x)`, `f(~x)`, `f(0 / x)`, `f(x - 1_0)`, `f(1.5//0.0)`, `f(1 # comment)`, `f(1 < None)`,
	} {
		if c, err := Parse(text); err == nil {
			t.Errorf("Parse(%q) = %+v, want an error", text, c)
		}
	}
}

// TestParseRawArgs: a bare word that Python TTP fails to evaluate is
// passed as its raw text, with a note suggesting quotes.
func TestParseRawArgs(t *testing.T) {
	for _, tc := range []struct {
		text, arg string
		suggest   string
	}{
		{`f(Gig Eth)`, `Gig Eth`, `f("Gig Eth")`},
		{`f(-VM-)`, `-VM-`, `f("-VM-")`},
		{`f(1.1.1.1)`, `1.1.1.1`, `f("1.1.1.1")`},
		{`set(auto-decision)`, `auto-decision`, `set("auto-decision")`},
		{`containsall(af-marker)`, `af-marker`, `containsall("af-marker")`},
		{`set(k=a\b-c)`, `a\b-c`, `set(k="a\\b-c")`},
		{`f(a#b)`, `a#b`, `f("a#b")`},
	} {
		c, err := Parse(tc.text)
		if err != nil {
			t.Errorf("Parse(%q): %v", tc.text, err)
			continue
		}
		var got interface{}
		if len(c.Args) == 1 {
			got = c.Args[0]
		} else if len(c.Kwargs) == 1 {
			got = c.Kwargs[0].Value
		}
		if got != tc.arg || len(c.Notes) != 1 || len(c.BareWords) != 1 || c.BareWords[0] != tc.arg {
			t.Errorf("Parse(%q): arg %#v, notes %q, bare words %q; want %q and one note", tc.text, got, c.Notes, c.BareWords, tc.arg)
			continue
		}
		if note := c.Notes[0]; !strings.Contains(note, "e.g. "+tc.suggest+",") {
			t.Errorf("Parse(%q): note %q, want suggestion %s", tc.text, note, tc.suggest)
		}
	}
}

// TestParseSetDisplayArg: an argument that is a set display, such as an
// unquoted format string (sformat({x}-{x}, y)), keeps its text with a note,
// as before #272: Python TTP passes a set, which its functions fail on.
func TestParseSetDisplayArg(t *testing.T) {
	for _, text := range []string{`sformat({x}, y)`, `sformat({x}-{x}, y)`, `sformat({x} {x}, y)`, `f({1, 2})`} {
		c, err := Parse(text)
		if err != nil {
			t.Errorf("Parse(%q): %v", text, err)
			continue
		}
		if len(c.Notes) != 1 || !strings.Contains(c.Notes[0], "is a Python set display") || len(c.BareWords) != 1 {
			t.Errorf("Parse(%q): notes %q, bare words %q", text, c.Notes, c.BareWords)
		}
	}
}

// TestParseExpressionArgs: an argument that is a Python expression is
// evaluated as Python TTP's eval evaluates it (#272); one Python fails on
// and one gottp doesn't evaluate fail, saying which.
func TestParseExpressionArgs(t *testing.T) {
	for text, want := range map[string]interface{}{
		`f(*x)`:            "x",
		`set(1+2)`:         3,
		`f("a"+"b")`:       "ab",
		`f(f"{x}")`:        "x",
		`f(1e400)`:         math.Inf(1),
		`f(g if 1 else g)`: "g",
		`f(2**3 - 1)`:      7,
		`f('ab'[::-1])`:    "ba",
	} {
		c, err := Parse(text)
		if err != nil {
			t.Errorf("Parse(%q): %v", text, err)
			continue
		}
		if len(c.Args) != 1 || c.Args[0] != want || len(c.Notes) != 0 {
			t.Errorf("Parse(%q): args %#v, notes %q; want %#v", text, c.Args, c.Notes, want)
		}
	}
	for text, want := range map[string]string{
		`f(**x)`:                "TypeError: _get_args_kwargs() argument after ** must be a mapping, not str",
		`f({"a" 1})`:            "is not valid Python (SyntaxError",
		`f("\N{EN DASH}")`:      `gottp doesn't evaluate: a \N{...} escape`,
		`f([{1, 2}])`:           "gottp doesn't evaluate: a set display",
		`f([x for x in y])`:     "gottp doesn't evaluate: a comprehension",
		`f(lambda: 1)`:          "gottp doesn't evaluate: a lambda",
		`f(re)`:                 "gottp doesn't evaluate: the name re",
		`f(1/0)`:                "fails with ZeroDivisionError: division by zero, and exits",
		`f(1 in 2)`:             "TypeError: argument of type 'int' is not iterable",
		`f(a;b)`:                "is not valid Python",
		`f(x.upper)`:            "gottp doesn't evaluate: the method object",
		`f('a'*10**7)`:          "too large",
		`f(2**100000)`:          "too large",
		`f(1, **{'k': 1}, k=2)`: "got multiple values for keyword argument 'k'",
		`f(**{'k': 1}, 2)`:      "positional argument follows keyword argument unpacking",
	} {
		_, err := Parse(text)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q): error %v, want one with %q", text, err, want)
		}
	}
}

// TestParseUnicodeNames: bare names are Python identifiers, so they may
// start with any letter (#157 review).
func TestParseUnicodeNames(t *testing.T) {
	for text, want := range map[string]interface{}{
		`contains(Москва)`: "Москва",
		`contains(abcé)`:   "abcé",
		`sformat(é)`:       "é",
		`f(_x١)`:           "_x١",
		`f(ПРАВДА)`:        "ПРАВДА",
		`f(name_é=True)`:   true,
	} {
		c, err := Parse(text)
		if err != nil {
			t.Errorf("Parse(%q): %v", text, err)
			continue
		}
		var got interface{}
		if len(c.Args) == 1 {
			got = c.Args[0]
		} else if len(c.Kwargs) == 1 {
			got = c.Kwargs[0].Value
		}
		if got != want || len(c.Notes) != 0 {
			t.Errorf("Parse(%q): %#v, notes %q; want %#v", text, got, c.Notes, want)
		}
	}
	// Errors name the character, not its first byte.
	if _, err := Parse(`f(é))`); err == nil || !strings.Contains(err.Error(), `')'`) {
		t.Errorf("Parse(f(é))): %v", err)
	}
	if _, _, err := variable.PythonValueAt("é", 0, false); err == nil || !strings.Contains(err.Error(), `"é"`) {
		t.Errorf("PythonValueAt(é): %v, want the character in the error", err)
	}
}

// TestParseFinishesQuickly guards the parser against unbounded work (#144):
// pathological input must fail or parse in well under a second.
func TestParseFinishesQuickly(t *testing.T) {
	inputs := []string{
		`macro(\"m\",\"n\")`,
		`f(` + strings.Repeat(`"\`, 5000) + `)`,
		`f(` + strings.Repeat(`(`, 100000) + `)`,
		strings.Repeat(`f(`, 50000) + strings.Repeat(`)`, 50000),
		`f(` + strings.Repeat(`a, `, 50000) + `)`,
		strings.Repeat("x", 100000) + "(",
	}
	for _, in := range inputs {
		done := make(chan struct{})
		go func() {
			_, _ = Parse(in)
			_, _ = ParseChain(in + "|" + in)
			_ = QuotedPipes(in + "|" + in)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("Parse(%.40q...) did not return within 2s", in)
		}
	}
}

func TestSplitIsQuoteBlind(t *testing.T) {
	got := Split(` re("UP|DOWN") | upper ||`)
	want := []string{`re("UP`, `DOWN")`, `upper`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Split = %q, want %q", got, want)
	}
}

func TestQuotedPipes(t *testing.T) {
	got := QuotedPipes(`to_int | re("UP|DOWN") | sformat('a|b|{}') | upper`)
	want := []Broken{
		{Call: `re("UP|DOWN")`, Parts: []string{`re("UP`, `DOWN")`}},
		{Call: `sformat('a|b|{}')`, Parts: []string{`sformat('a`, `b`, `{}')`}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("QuotedPipes = %+v, want %+v", got, want)
	}
	if got := QuotedPipes(`re("a\"|b") | upper`); len(got) != 1 {
		t.Errorf("escaped quote: QuotedPipes = %+v, want one", got)
	}
	if got := QuotedPipes(`upper | lower`); got != nil {
		t.Errorf("QuotedPipes = %+v, want none", got)
	}
}

func TestResolvedStrs(t *testing.T) {
	c, err := Parse(`contains(v, "w", 3)`)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.ResolvedStrs(nil); &got[0] != &c.Strs[0] {
		t.Error("ResolvedStrs(nil) should return Strs itself")
	}
	got := c.ResolvedStrs(map[string]interface{}{"w": 7, "3": "no"})
	if want := []string{"v", "7", "3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ResolvedStrs = %q, want %q", got, want)
	}
	if c.Strs[1] != "w" {
		t.Error("ResolvedStrs changed Strs")
	}
}

func TestLookupOrder(t *testing.T) {
	builtin := func(name string) (string, bool) { return "builtin", name == "f" }
	if got, _ := Lookup("f", map[string]string{"f": "parse"}, map[string]string{"f": "compile"}, builtin); got != "parse" {
		t.Errorf("got %q, want the per-parse override", got)
	}
	if got, _ := Lookup("f", nil, map[string]string{"f": "compile"}, builtin); got != "compile" {
		t.Errorf("got %q, want the compile-time override", got)
	}
	if got, _ := Lookup("f", nil, nil, builtin); got != "builtin" {
		t.Errorf("got %q, want the built-in", got)
	}
	if _, ok := Lookup("g", nil, nil, builtin); ok {
		t.Error("unknown name found")
	}
}

func TestUnknownWarning(t *testing.T) {
	w := UnknownWarning(`match variable "v"`, "match variable", "to_itn", []string{"to_int", "upper"})
	if !strings.Contains(w, `"to_itn"`) || !strings.Contains(w, "to_int") || strings.Contains(w, "upper") {
		t.Errorf("warning %q", w)
	}
}

// An f-string without replacement fields is its text and a bytes literal
// is an error, as TTP's eval reads them (#217).
func TestParseFStringAndBytes(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{`re(f"\d+")`, `\d+`},
		{`re(rf"\d+")`, `\d+`},
		{`re(Fr"\d+")`, `\d+`},
		{`f(f"a{{b}}")`, `a{b}`},
		{`f(f"a" "b" f'c')`, `abc`},
		{`f(f"a\tb")`, "a\tb"},
	} {
		c, err := Parse(tc.text)
		if err != nil {
			t.Errorf("Parse(%q): %v", tc.text, err)
			continue
		}
		if len(c.Args) != 1 || c.Args[0] != tc.want || len(c.Notes) != 0 {
			t.Errorf("Parse(%q) = %#v (notes %v), want %q", tc.text, c.Args, c.Notes, tc.want)
		}
	}
	for _, text := range []string{`f(b"x")`, `f(rb"x")`, `f(x=B"x")`, `f([b"x"])`} {
		if _, err := Parse(text); err == nil || !strings.Contains(err.Error(), "bytes literal") {
			t.Errorf("Parse(%q) error = %v, want a bytes literal error", text, err)
		}
	}
}

// WithArgs keeps tuple marks and makes literal arguments unresolvable.
func TestWithArgs(t *testing.T) {
	c, err := Parse(`f((1, 2), "v")`)
	if err != nil {
		t.Fatal(err)
	}
	n := c.WithArgs([]interface{}{c.Args[0], "v", "w"}, nil, []bool{false, false, true})
	if !n.IsTuple(0) || n.IsTuple(1) {
		t.Errorf("tuple marks = %v, %v", n.IsTuple(0), n.IsTuple(1))
	}
	got := n.ResolvedStrs(map[string]interface{}{"v": "V", "w": "W"})
	if got[1] != "V" || got[2] != "w" {
		t.Errorf("ResolvedStrs = %q", got)
	}
}

// TestArgsText: the text between a call's parentheses, as written.
func TestArgsText(t *testing.T) {
	for in, want := range map[string]string{
		`upper`:              "",
		`upper()`:            "",
		`column("A")`:        `"A"`,
		`  column( "A" )  `:  `"A"`,
		`name (x)`:           "x",
		`f(g(1), (2, 3))`:    "g(1), (2, 3)",
		`column("a)b")`:      `"a)b"`,
		`column(header="x")`: `header="x"`,
		`column(("Status"))`: `("Status")`,
	} {
		if got := ArgsText(in); got != want {
			t.Errorf("ArgsText(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestNameArg: whether positional argument i is a bare name, which Parse
// reads as its own text (#863).
func TestNameArg(t *testing.T) {
	cases := []struct {
		in   string
		i    int
		want bool
	}{
		{`column(H)`, 0, true},
		{`column( H )`, 0, true},
		{`column("H")`, 0, false},
		{`column(("H"))`, 0, false},
		{`column((H))`, 0, true},
		{`column(r"H")`, 0, false},
		{`column(1)`, 0, false},
		{`f(a="x", )`, 0, false},
		{`f("x", H)`, 1, true},
		{`f(k=1)`, 0, false},
		{`f(True)`, 0, false},
		{`f(H)`, 1, false},
		{`f`, 0, false},
	}
	for _, c := range cases {
		cl, err := Parse(c.in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.in, err)
		}
		if got := cl.NameArg(c.i); got != c.want {
			t.Errorf("NameArg(%q, %d) = %v, want %v", c.in, c.i, got, c.want)
		}
	}
}
