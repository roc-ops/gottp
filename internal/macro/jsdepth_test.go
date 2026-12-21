package macro

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"
)

// gojaHeight is the height of goja's AST of src, and whether goja
// parsed it without an error: the most nodes on a path from the
// program's root, each a node of goja's ast package (what its parser
// builds a call at a time, and its compiler walks a call at a time),
// and under each regular expression literal the depth regexp2 parses
// it to (regexpDepth). It is goja's recursion depth over src, in the
// nodes jsShadowNest's count bounds.
func gojaHeight(src string) (int64, bool) {
	prg, err := parser.ParseFile(nil, "", src, 0)
	if err != nil {
		return 0, false
	}
	nodeT := reflect.TypeOf((*ast.Node)(nil)).Elem()
	memo := map[uintptr]int64{}
	var height func(v reflect.Value) int64
	height = func(v reflect.Value) int64 {
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() {
				return 0
			}
			if h, ok := memo[v.Pointer()]; ok {
				return h
			}
			var h int64
			if re, ok := v.Interface().(*ast.RegExpLiteral); ok {
				d, _ := regexpDepth(re.Pattern, math.MaxInt)
				h = 1 + int64(d)
			} else {
				h = height(v.Elem())
				if v.Type().Implements(nodeT) {
					h++
				}
			}
			memo[v.Pointer()] = h
			return h
		case reflect.Interface:
			if v.IsNil() {
				return 0
			}
			return height(v.Elem())
		case reflect.Struct:
			var h int64
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					h = max(h, height(v.Field(i)))
				}
			}
			return h
		case reflect.Slice, reflect.Array:
			var h int64
			for i := 0; i < v.Len(); i++ {
				h = max(h, height(v.Index(i)))
			}
			return h
		}
		return 0
	}
	// The program itself isn't a level goja's compiler recurses into.
	return height(reflect.ValueOf(prg)) - 1, true
}

// checkHeightLikeGoja fails t where jsShadowNest, over a source goja
// parses, ends with no reading alive, or counts less than goja's AST is
// tall (gojaHeight): every kind of nesting goja recurses on, not only
// brackets and regular expressions (PR #997 round 12). It reports
// whether goja parsed src, and the count and the height.
func checkHeightLikeGoja(t *testing.T, src string) (parsed bool, count, height int64) {
	t.Helper()
	height, ok := gojaHeight(src)
	if !ok {
		return false, 0, 0
	}
	s := shadowNest(src, nil, 0)
	switch {
	case s.dead:
		t.Errorf("jsShadowNest reads no way past byte %d of a source goja parses:\n%q", s.at, src)
	case s.alive == [shTK + 2]uint32{}:
		t.Errorf("jsShadowNest ends with no reading alive in a source goja parses:\n%q", src)
	case s.peak < height:
		t.Errorf("jsShadowNest counts %d, goja's AST is %d tall, in:\n%q", s.peak, height, src)
	}
	return true, s.peak, height
}

// TestJSShadowHeightLikeGojaGenerated (PR #997 round 12): over programs
// jsGen writes, jsShadowNest counts at least goja's AST height, and
// ends with a reading alive.
func TestJSShadowHeightLikeGojaGenerated(t *testing.T) {
	runs := 20000
	if testing.Short() || raceEnabled {
		runs = 1000
	}
	r := rand.New(rand.NewSource(9712))
	var parsed int
	var over float64
	for range runs {
		g := &jsGen{r: r}
		g.program()
		ok, count, height := checkHeightLikeGoja(t, g.String())
		if ok {
			parsed++
			over += float64(count) / float64(max(height, 1))
		}
		if t.Failed() {
			return
		}
	}
	t.Logf("%d of %d parsed; jsShadowNest counts %.2f times goja's height on average", parsed, runs, over/float64(max(parsed, 1)))
}

// jsMisreads are sources after which jsSourceNestScan reads a / other
// than goja does (and so reads what follows as a regular expression's
// text), and a control: what follows them nests in goja as it would
// anywhere.
var jsMisreads = []string{
	"",
	"var a = {}; var x = a.if\n++\n/ 1; ",
	"var a = {}; var x = a.in\n--\n/ 1; ",
	"var static = 5; var x = static\n--\n/ 1; ",
	"var let = 5; var x = let\n++\n/ 1; ",
	"var async = 1; var x = async//c\n--\n/ 1; ",
	"#!\\x\nvar a = {}; var x = a.if\n++\n/ 1; ",
	"#!/usr/bin/env node -- it's a macro\nvar a = {}; var x = a.if\n++\n/ 1; ",
}

// jsChains are the shapes goja's parser or compiler recurses on a level
// at a time other than brackets and regular expressions, n deep, each
// a statement that ends with a / goja reads as a division (where a
// misread lexer closes the regular expression it read).
func jsChains(n int) map[string]string {
	rep := strings.Repeat
	labels := new(strings.Builder)
	for i := range n {
		fmt.Fprintf(labels, "l%d:", i)
	}
	return map[string]string{
		"binary":         "var y = " + rep("q+", n) + "q /2;",
		"binary lines":   "var y = " + rep("q+\n", n) + "q /2;",
		"if":             rep("if(q)", n) + "y = q /2;",
		"if lines":       rep("if (q)\n", n) + "y = q /2;",
		"else if":        "if(q) y=1;" + rep(" else if(q) y=1;", n) + " y = q /2;",
		"while":          rep("while(q)", n) + "y = q /2;",
		"do while":       rep("do ", n) + "y=1;" + rep(" while(q);", n) + " y = q /2;",
		"labels":         labels.String() + "y = q /2;",
		"not":            "var y = " + rep("!", n) + "q /2;",
		"minus":          "var y = " + rep("- ", n) + "q /2;",
		"typeof":         "var y = " + rep("typeof ", n) + "q /2;",
		"new":            "var y = " + rep("new ", n) + "q /2;",
		"arrow":          "var y = " + rep("a=>", n) + "q /2;",
		"ternary":        "var y = " + rep("q?q:", n) + "q /2;",
		"assignment":     "var y = " + rep("q=", n) + "q /2;",
		"member":         "var y = q" + rep(".b", n) + " /2;",
		"member lines":   "var y = q" + rep("\n.b", n) + " /2;",
		"call":           "var y = q" + rep("()", n) + " /2;",
		"index":          "var y = q" + rep("[0]", n) + " /2;",
		"comma nest":     "var y = (" + rep("q+", n/2) + "q,0)+" + rep("q+", n/2) + "q /2;",
		"bracket nest":   "var y = [" + rep("q+", n/2) + "q]+" + rep("q+", n/2) + "q /2;",
		"parens in sums": "var y = " + rep("q+(", n/2) + "q" + rep(")", n/2) + " /2;",
	}
}

// TestJSShadowNestChains (PR #997 round 12): jsShadowNest counts every
// shape goja's parser or compiler recurses on, after each misread form
// as in a source with none, so one nested past the limit fails; where
// it nests little, it passes.
func TestJSShadowNestChains(t *testing.T) {
	saved := JSSourceNest
	defer func() { JSSourceNest = saved }()
	for _, pre := range jsMisreads {
		for name, chain := range jsChains(5) {
			src := pre + "var q = 1, y = 0; " + chain
			if _, _, height := checkHeightLikeGoja(t, src); height == 0 {
				t.Errorf("%s: goja rejects %q", name, src)
			}
			if at := jsShadowNest(src, nil); at >= 0 {
				t.Errorf("%s: jsShadowNest fails %q at %d", name, src, at)
			}
		}
		JSSourceNest = 1000
		for name, chain := range jsChains(1200) {
			src := pre + "var q = 1, y = 0; " + chain
			if _, err := parser.ParseFile(nil, "", src, 0); err != nil {
				t.Errorf("%s: goja rejects %.80q: %v", name, src, err)
			}
			if at := jsShadowNest(src, nil); at < 0 {
				t.Errorf("%s: jsShadowNest passes %.80q", name, src)
			}
			if at := jsSourceNest(src); at < 0 {
				t.Errorf("%s: jsSourceNest passes %.80q", name, src)
			}
		}
		JSSourceNest = saved
	}
}

// TestJSShadowNestHashbang (PR #997 round 12, M1): goja reads a #! at
// the very start of a source as a comment's start, so a \, quote or }
// on that line hides nothing from jsShadowNest; a #! anywhere else is
// no comment.
func TestJSShadowNestHashbang(t *testing.T) {
	saved := JSSourceNest
	defer func() { JSSourceNest = saved }()
	for _, line := range []string{"#!\\x", "#!'", "#!\"", "#!`", "#!}", "#!/usr/bin/env node", "#!"} {
		for _, lt := range []string{"\n", "\r\n", "\u2028"} {
			src := line + lt + "var a = {}; var x = a.if\n++\n/ 1; /DEEP/y;"
			JSSourceNest = saved
			if ok, _, _ := checkDepthLikeGoja(t, strings.Replace(src, "DEEP", jsDeep(3), 1)); !ok {
				t.Errorf("goja rejects %q", src)
			}
			JSSourceNest = 1000
			deep := strings.Replace(src, "DEEP", jsDeep(1000), 1)
			if s := shadowNest(deep, nil, int64(JSSourceNest)); s.at < 0 || s.dead {
				t.Errorf("jsShadowNest = %d (dead %v) on %.80q", s.at, s.dead, deep)
			}
		}
	}
	JSSourceNest = saved
	if _, err := parser.ParseFile(nil, "", " #!x\n1", 0); err == nil {
		t.Error("goja reads #! past the first byte as a comment")
	}
}

// TestJSSourceCheckDead (PR #997 round 12, M1): where jsShadowNest
// reads no way past a byte (goja can't parse the source either), the
// source is refused loudly, never passed uncounted.
func TestJSSourceCheckDead(t *testing.T) {
	saved := JSSourceNest
	defer func() { JSSourceNest = saved }()
	JSSourceNest = 1000
	pad := strings.Repeat(" ", JSSourceNest)
	for _, src := range []string{
		"var x = 1;" + pad + "\\x;",
		"var x = 1;" + pad + "}",
		"var x = /a/1;" + pad,
		"#!\\x" + pad + "\nvar x = 1; \\x",
		"var x = 1;" + pad + "#{",
		"var x = 1;" + pad + "@a",
	} {
		if _, err := parser.ParseFile(nil, "", src, 0); err == nil {
			t.Fatalf("goja parses %.40q", src)
		}
		err := jsSourceCheck(src)
		if err == nil || !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "JSSourceNest") {
			t.Errorf("jsSourceCheck(%.40q) = %v, want a loud refusal", src, err)
		}
	}
	for _, src := range []string{
		"#!\\x\nvar x = 1;" + pad,
		"var x = 1;" + pad,
		"class A { #x = 1; #\\u0079 = 2; m(o) { return this.#x + (#x in o) } }" + pad,
	} {
		if _, err := parser.ParseFile(nil, "", src, 0); err != nil {
			t.Fatalf("goja rejects %.40q: %v", src, err)
		}
		if err := jsSourceCheck(src); err != nil {
			t.Errorf("jsSourceCheck(%.40q) = %v", src, err)
		}
	}
}

// jsCommaHeights are programs the sweeps found counted short when a
// comma was read as a plain reset: a sequence's node owns no other
// token, and a label (or an if) owns the sequence, so every item after
// the comma sits under them.
var jsCommaHeights = []string{
	"- g\r,$",
	"async ,\nstatic ",
	"#!\\x\n~ 1\r,//c'\na",
	"get\r\n: null\r\n, _$ -\ntrue//c\n\n",
	"l :async\n,\na\r\n?.\ndefault \n",
	"l: m: n: a, -b.c.d",
	"if (a) b, -c.d.e",
	"a ?. return\n,a//c\n. in;",
}

// TestJSShadowHeightCommas (PR #997 round 12): on each of
// jsCommaHeights, jsShadowNest counts at least goja's AST height.
func TestJSShadowHeightCommas(t *testing.T) {
	for _, src := range jsCommaHeights {
		if ok, _, _ := checkHeightLikeGoja(t, src); !ok {
			t.Errorf("goja rejects %q", src)
		}
	}
}

// TestJSShadowHeightQuirks (PR #997 round 12): on each of jsQuirks too,
// jsShadowNest counts at least goja's AST height and ends with a
// reading alive.
func TestJSShadowHeightQuirks(t *testing.T) {
	for _, q := range jsQuirks {
		src := strings.Replace(q, "DEEP", jsDeep(3), 1)
		if ok, _, _ := checkHeightLikeGoja(t, src); !ok {
			t.Errorf("goja rejects %q", src)
		}
	}
}
