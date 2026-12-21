package macro

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"reflect"
	"strconv"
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

// jsMergeForks are statements that end inside a function, and that goja
// reads as a block and a regular expression; a reading of the / as a
// division closes the function's brackets, resets the level around
// them at the ;, and opens brackets of its own. The first only matches
// its brackets' kinds in the function jsMergeSrc opens with "[": the
// division reading closes } and ], then opens three [. The second, the
// reviewer's (r997i), closes a [ with a ), as goja never does.
var jsMergeForks = []struct{ open, fork, close string }{
	{"[function(){ ", "{}\n/}];[[[[]/g; ", " }]"},
	{"(()=>{ ", "{}\n/[))) ;(((((]/g; ", " })"},
	{"function(){ ", "if(q){}\n/};[[[[]/; ", " }"},
}

// jsMergeChains are the chains goja nests one level a link for, each
// as text and the units jsShadowNest counts a link.
var jsMergeChains = map[string]string{
	"not": "!", "minus": "- ", "typeof": "typeof ", "void": "void ",
	"new": "new ", "arrow": "a=>", "assign": "q=", "tern": "q?q:",
}

// jsMergeSrc is a chain of b links of unit, then k functions that each
// end in fork, a chain of c links inside the innermost, and pre before
// it all (PR #997 round 13, r997i M3): goja's AST is as tall as both
// chains, and a merge of its reading with the division reading's must
// keep the first chain's height through the ; that ends the fork.
func jsMergeSrc(pre, unit string, b, c, k int, f int) string {
	rep := strings.Repeat
	fk := jsMergeForks[f]
	var s strings.Builder
	s.WriteString(pre + "var q=1, a; var x = (")
	for range k {
		s.WriteString(rep(unit, b) + fk.open + fk.fork)
	}
	s.WriteString(rep(unit, c) + "q")
	for range k {
		s.WriteString(fk.close)
	}
	s.WriteString(");")
	return s.String()
}

// TestJSShadowHeightMerges (PR #997 round 13, r997i M3): where a
// reading goja takes merges with one that opened more brackets, and a ;
// then resets the innermost level, jsShadowNest still counts at least
// goja's AST height.
func TestJSShadowHeightMerges(t *testing.T) {
	for _, pre := range []string{"", "var a = {}; var y = a.if\n++\n/ 1; "} {
		for name, unit := range jsMergeChains {
			for f := range jsMergeForks {
				for _, k := range []int{1, 2, 3} {
					src := jsMergeSrc(pre, unit, 300, 300, k, f)
					if ok, _, _ := checkHeightLikeGoja(t, src); !ok {
						t.Errorf("%s: goja rejects %.80q", name, src)
					}
				}
			}
		}
	}
	rep := strings.Repeat
	for _, src := range []string{
		"var q=1; var x = " + rep("!", 1000) + "function(){ if(q){}\n/[)));((((]/; " + rep("!", 1000) + "q };",
		"var q=1; var x = " + rep("!", 1000) + "function(){ if(q){}\n/};[[[[]/; " + rep("!", 1000) + "q };",
		"var q=1; var x = [" + rep("!", 1000) + "function(){ {}\n/}];[[[[]/g; " + rep("!", 1000) + "q }];",
	} {
		if ok, _, _ := checkHeightLikeGoja(t, src); !ok {
			t.Errorf("goja rejects %.80q", src)
		}
	}
}

// jsStatementForms are statements without semicolons where a } and a
// line break come before a regular expression (PR #997 round 13, r997i
// M1): goja's AST over any number of them is as tall as one.
var jsStatementForms = map[string]string{
	"semiless_if_re":        "function f (s) {\n  if (s) {\n    g(s)\n  }\n  /[(]/.test(s) && g(s)\n  return 0\n}\n",
	"semiless_block_re_cls": "if (s) {\n  g(s)\n}\n/[([{]/g.exec(s)\n",
	"semiless_block_re_nl":  "if (s) {\n  g(s)\n}\n/a/\n",
	"obj_then_re_stmt":      "{ g(s) }\n/[(]/\ng(s)\n",
	"switch_case_re":        "switch (s) { case 1: {} }\n/[(]/.test(s) ? g(1) : g(2)\n",
	"block_re_sq":           "if (s) {\n  g(s)\n}\n/[[]/.test(s)\n",
}

// TestJSShadowNestStatementHeight (PR #997 round 13, r997i M1): a long
// run of such statements counts as about one statement does, and
// jsSourceCheck takes it at 120 KB, and the reviewer's 805 KB.
func TestJSShadowNestStatementHeight(t *testing.T) {
	for name, form := range jsStatementForms {
		var b strings.Builder
		b.WriteString("var s = '', g = function(){}\n")
		for b.Len() < 120000 {
			b.WriteString(form)
		}
		src := b.String()
		if _, ok := gojaHeight(src); !ok {
			t.Errorf("%s: goja rejects it", name)
		}
		if s := shadowNest(src, nil, int64(JSSourceNest)); s.peak > 40 {
			t.Errorf("%s: jsShadowNest counts %d over %d bytes of statements each a few levels tall", name, s.peak, len(src))
		}
		if err := jsSourceCheck(src); err != nil {
			t.Errorf("%s: jsSourceCheck = %v", name, err)
		}
	}
	src := "var s = '', g = function(){}\n" + strings.Repeat(jsStatementForms["semiless_block_re_cls"], 805000/34)
	if err := jsSourceCheck(src); err != nil {
		t.Errorf("%d bytes of semiless_block_re_cls: jsSourceCheck = %v", len(src), err)
	}
}

// jsTernaryTable is a lookup of n arms, x===i?"vi": each.
func jsTernaryTable(n int) string {
	var b strings.Builder
	b.WriteString("var f = function(x){ return ")
	for i := range n {
		fmt.Fprintf(&b, "x===%d?\"v%d\":", i, i)
	}
	b.WriteString("null };")
	return b.String()
}

// TestJSShadowNestTernary (PR #997 round 13, r997i M2): a ternary arm
// counts its six tokens (=== is one), so a lookup of 25,000 arms, goja
// height about 25,000, passes.
func TestJSShadowNestTernary(t *testing.T) {
	if ok, count, height := checkHeightLikeGoja(t, jsTernaryTable(100)); !ok || count > 6*100+20 {
		t.Errorf("100 arms: goja parsed %v, height %d, jsShadowNest counts %d, want at most 6 an arm", ok, height, count)
	}
	if err := jsSourceCheck(jsTernaryTable(25000)); err != nil {
		t.Errorf("25,000 arms: jsSourceCheck = %v", err)
	}
}

// jsMixFrags are fragments jsMix strings together: misread prefixes,
// } and a / that goja reads as a block and a regular expression, with
// brackets that a division reading closes and opens, and the chains
// that may be on either side (the reviewer's r997i mix generator, and
// forks whose brackets' kinds match).
var jsMixFrags = []string{
	"{}\n/[))) ;(((((]/g; ", "{}\n/[)]/; ", "{}/[(]/g\n", "if(1){}\n/(/.x;", "(()=>{ ", " })", "(", ")", "[", "]",
	"!", "-", "typeof ", "void ", "a=>", "q=", "q?q:", "new ", ";", "\n", "q", "q+", "`${", "}`", "/[(((]/",
	"a.if\n++\n/ 1;", "x\n/q/g;", "{", "}", "#p", "class C{#p=1; m(){return this.#p}}", ",", "/*]*/", "//\n",
	"{}\n/};[[[[]/; ", "{}\n/}];[[]/g; ", "if(q){}\n/[[]/; ", "{}\n/}/g; ", "[function(){ ", " }]", "function(){ ",
	"/[(]///\nx/", "/a/*\n*/q",
	"(q)\n/q/g;", "if(q)\n/[(]/.x;", "q(q)/*\n*/ /q/g;", "while(0)/[)]/.x;", "(q)//\n/(((q)));", "if(q)/((a))/g;",
}

// jsMix is a program of jsMixFrags.
func jsMix(r *rand.Rand) string {
	var b strings.Builder
	b.WriteString("var q=1, a={}, x, C; ")
	if r.Intn(3) == 0 {
		b.WriteString(jsMisreads[r.Intn(len(jsMisreads))])
	}
	for range 2 + r.Intn(16) {
		f := jsMixFrags[r.Intn(len(jsMixFrags))]
		n := 1
		if r.Intn(3) == 0 {
			n = 1 + r.Intn(12)
		}
		b.WriteString(strings.Repeat(f, n))
	}
	return b.String()
}

// TestJSShadowHeightLikeGojaMixed (PR #997 round 13): over programs
// jsMix writes, which mix forks with resets, jsShadowNest counts at
// least goja's AST height. Set JSMIX_SEED and JSMIX_N to sweep.
func TestJSShadowHeightLikeGojaMixed(t *testing.T) {
	seed, runs := int64(1313), 20000
	if testing.Short() || raceEnabled {
		runs = 1000
	}
	if v := os.Getenv("JSMIX_SEED"); v != "" {
		seed, _ = strconv.ParseInt(v, 10, 64)
	}
	if v := os.Getenv("JSMIX_N"); v != "" {
		runs, _ = strconv.Atoi(v)
	}
	r := rand.New(rand.NewSource(seed))
	var parsed int
	for range runs {
		src := jsMix(r)
		if r.Intn(8) == 0 {
			src = "#!" + jsGenHashbang[r.Intn(len(jsGenHashbang))] + "\n" + src
		}
		if ok, _, _ := checkHeightLikeGoja(t, src); ok {
			parsed++
		}
		if t.Failed() {
			return
		}
	}
	t.Logf("%d of %d parsed", parsed, runs)
}

// jsDeepForks is a valid program that nests d function calls and then
// reads n statements that each fork readings goja never makes (a / that
// may start a regular expression), with more calls among them.
func jsDeepForks(d, n int) string {
	units := []string{
		"var b=((v-g)*(y-h)+(m-y)*(v-f))/x,T=((f-p)*(y-h))/x;",
		"x=(a)/(b)\n",
		"if(h>0)s=Math.floor(s/h)*h;else s=Math.ceil(s*h)/h;",
		"h=Math.atan((u-s)/(l-a)),l<a?h+=1:u<s&&(h+=2);",
		"a[l]=i[l]/s;",
		"y=a*Math.tan((H-Math.acos((y+p-v)/(2*x*b)))/2);",
	}
	var b strings.Builder
	b.WriteString("var s;")
	for range d {
		b.WriteString("o(function(){")
	}
	for i := range n {
		b.WriteString(units[i%len(units)])
		if i%7 == 0 {
			b.WriteString("o(function(){" + units[(i/7)%len(units)] + "});")
		}
	}
	b.WriteString(strings.Repeat("})", d))
	return b.String()
}

// TestJSShadowNestDeepForks: readings that read apart through more
// levels than the merge zips must not count each other's history twice.
// With a bound near the program's depth, each such merge summed floors
// both lists held copies of, and the count doubled merge on merge: this
// 45 KB program (goja height 295) counted past the limit.
func TestJSShadowNestDeepForks(t *testing.T) {
	src := jsDeepForks(70, 1000)
	if _, ok := gojaHeight(src); !ok {
		t.Fatal("goja rejects the program")
	}
	if p := shadowNest(src, nil, int64(JSSourceNest)).peak; p > 20000 {
		t.Fatalf("peak %d, want at most 20000", p)
	}
}

// TestJSShadowHeightZipFallback runs the merge past shZipSteps on every
// deep merge, and checks the count still never falls below goja's
// height and goja's reading stays alive: the levels a merge keeps in
// place of those it doesn't zip close as those would (wild).
func TestJSShadowHeightZipFallback(t *testing.T) {
	old := shZipSteps
	defer func() { shZipSteps = old }()
	runs := 3000
	if testing.Short() || raceEnabled {
		runs = 300
	}
	for _, steps := range []int{1, 2, 4} {
		shZipSteps = steps
		r := rand.New(rand.NewSource(int64(1315 + steps)))
		for range runs {
			g := &jsGen{r: r}
			g.program()
			checkHeightLikeGoja(t, g.String())
			checkHeightLikeGoja(t, jsMix(r))
			if t.Failed() {
				t.Fatalf("shZipSteps %d", steps)
			}
		}
		for _, src := range []string{jsDeepForks(3, 40), jsDeepForks(10, 60)} {
			checkHeightLikeGoja(t, src)
		}
		if t.Failed() {
			t.Fatalf("shZipSteps %d", steps)
		}
	}
}

// shOps runs n random steps of the depth model on r, each one a step
// goja's own reading could take: open a bracket, close the innermost
// with a closer of its kind, read tokens, reset, or read a regular
// expression literal.
func shOps(s *shScan, r *shReading, rnd *rand.Rand, n int) []func(*shReading) bool {
	kinds := []uint8{shKParen, shKBrack, shKBrace}
	var ops []func(*shReading) bool
	for range n {
		var op func(*shReading) bool
		switch c := rnd.Intn(10); {
		case c < 3:
			k, ctl := kinds[rnd.Intn(3)], rnd.Intn(4) == 0
			op = func(x *shReading) bool { s.push(x, ctl, k); return true }
		case c < 5 && r.dep > 0:
			want := r.lv.kind
			op = func(x *shReading) bool { _, ok := s.pop(x, want); return ok }
		case c < 7:
			k := int64(1 + rnd.Intn(4))
			op = func(x *shReading) bool { s.addTok(x, k); return true }
		case c < 9:
			op = func(x *shReading) bool { x.reset(); return true }
		default:
			d := int64(rnd.Intn(5))
			op = func(x *shReading) bool { s.closeRe(x, d); return true }
		}
		op(r)
		ops = append(ops, op)
	}
	return ops
}

// TestJSShadowZipMergeHolds: two readings that grew apart from one,
// merged with the zip bounded at a few levels, then read on the same
// way: the merged reading closes every bracket either does, and counts
// at least what either does, at every step and when the source ends.
func TestJSShadowZipMergeHolds(t *testing.T) {
	old := shZipSteps
	defer func() { shZipSteps = old }()
	runs := 20000
	if testing.Short() || raceEnabled {
		runs = 2000
	}
	rnd := rand.New(rand.NewSource(1316))
	for run := range runs {
		shZipSteps = 1 + rnd.Intn(4)
		s := &shScan{limit: math.MaxInt64}
		var base shReading
		shOps(s, &base, rnd, rnd.Intn(30))
		a, b := base, base
		shOps(s, &a, rnd, rnd.Intn(60))
		shOps(s, &b, rnd, rnd.Intn(60))
		m := a
		m.merge(&b)
		for side, x := range []shReading{a, b} {
			mm := m
			tail := shOps(s, &x, rnd, rnd.Intn(80))
			// Replay the tail on the merged reading, against x afresh.
			x2 := []shReading{a, b}[side]
			cur := func(r *shReading) int64 { return 1 + r.p + r.lv.ex + r.lv.tok + r.lv.maxOp }
			for i, op := range tail {
				if mv, xv := cur(&mm), cur(&x2); mv < xv {
					t.Fatalf("run %d side %d step %d: merged counts %d, the reading %d (zip %d)", run, side, i, mv, xv, shZipSteps)
				}
				op(&x2)
				if !op(&mm) {
					t.Fatalf("run %d side %d step %d: the merged reading fails a close the reading makes", run, side, i)
				}
			}
			if mf, xf := mm.fold(), x2.fold(); mf < xf {
				t.Fatalf("run %d side %d: merged folds to %d, the reading %d", run, side, mf, xf)
			}
		}
	}
}
