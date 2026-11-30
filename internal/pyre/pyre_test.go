package pyre

import (
	"encoding/json"
	"os"
	"os/exec"
	"regexp/syntax"
	"strings"
	"testing"
	"unicode/utf8"
)

// diffPatterns are patterns Python and Go both accept; the differential test
// runs each on every diffInput.
var diffPatterns = []string{
	`\d+`, `\D+`, `\s+`, `\S+`, `\w+`, `\W+`,
	`[\d]+`, `[^\d]+`, `[\D]+`, `[^\D]+`, `[\s,]+`, `[^\s]+`, `[\S]+`, `[^\S]+`,
	`[\w.-]+`, `[^\w]+`, `[\W\d]+`, `[^\W\d]+`, `[\d\s]+`, `[^\d\s]+`,
	`(?a)\d+`, `(?a)\w+`, `(?a)\s+`, `(?a)[^\s]+`, `(?a:\w+)\W`, `(?u)\w+`,
	`(?x) \d + # digits`, `(?x)[ ]\w`, `(?x) a \  b`, `(?i)caf\w`, `(?i:É)\w`,
	`\w+\Z`, `\A\w`, `x{,2}y`, `x{2,}`, `x{1}`, `a{`, `a{x}`, `{`, `a{,}`, `a{}`,
	`(?#comment)\d`, `(?P<n>\w)\w`, `[[:alpha:]]+`, `[]a]+`, `[^]a]+`, `[a-]+`, `[-a]+`,
	`\x41\u00e9\U0001F600`, `[\x41-\x43]+`, `\101`, `[\101]`, `\0`, `\012`, `[\0]`,
	`\.\-\/\ \#\é`, `[\.\]\[\\]+`, `\t\n\v\f\r\a`, `[\t\n\v\f\r\a\b]`,
	`^\S+ \S+$`, `(\S+)\s+(\S+)`, `(?:\S+ {1})+?\S+`, `\S+|(?:\S+ {1})+?\S+`,
	`\bx\w*`, `(?s).+`, `(?m)^\w`, `.+`, `\d{1,3}`, `a|b|\d`, `[a-z]+?\d`,
	`\x1c\s`, `\s\x85`, `[\x80-\xff]+`, `(?i)k`, `[^a]`, `(?i)[^a]`, `\u212a`,
	`\N{LATIN CAPITAL LETTER E WITH ACUTE}T`, `[\N{latin small letter e with acute}a]+`, `\N{FULL STOP}`,
	`\N{CJK UNIFIED IDEOGRAPH-65E5}\w`, `(?i)\N{LATIN SMALL LETTER SHARP S}`,
}

var diffInputs = []string{
	"", "abc 123", "id ١٢٣ a", "id café e", "id ab\u00a0cd c", "x\x1cy\u0085z",
	"a\u2003b\u3000c", "ÉTÉ été", "\u212a k K", "Ⅷ ²³ ½", "日本語 テキスト", "a_b-c.d",
	"tab\there\nnew", "\U0001F600 Ae", "xxy xy y", "a{x} a{ {", "[a]]-", "ab\x00\n",
	"\x01\x7f\u0085\u00a0", "ǅ ǆ", "ß SS", "Straße", "x\u200by", "١٢٣٤٥٦٧٨٩٠ 1",
}

type pyMatch struct {
	Span   []int     `json:"span"`
	Groups []*string `json:"groups"`
}

// TestDifferentialPython runs diffPatterns on diffInputs in Python 3.12's re
// (GOTTP_PYTHON) and in pyre, and compares each first match and its groups.
func TestDifferentialPython(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set: the differential test needs Python 3.12")
	}
	in, _ := json.Marshal(map[string]interface{}{"patterns": diffPatterns, "inputs": diffInputs})
	script := `
import json, re, sys, warnings
warnings.simplefilter("ignore")
d = json.load(sys.stdin)
out = []
for p in d["patterns"]:
    row = []
    rx = re.compile(p)
    for s in d["inputs"]:
        m = rx.search(s)
        if m is None:
            row.append(None)
            continue
        b = lambda i: len(s[:i].encode("utf-8"))
        row.append({"span": [b(m.start()), b(m.end())], "groups": list(m.groups())})
    out.append(row)
json.dump(out, sys.stdout)
`
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = strings.NewReader(string(in))
	outb, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	var want [][]*pyMatch
	if err := json.Unmarshal(outb, &want); err != nil {
		t.Fatal(err)
	}
	for i, p := range diffPatterns {
		re, err := Compile(p)
		if err != nil {
			t.Errorf("Compile(%q): %v", p, err)
			continue
		}
		for j, s := range diffInputs {
			loc := re.FindStringSubmatchIndex(s)
			w := want[i][j]
			if (loc == nil) != (w == nil) {
				t.Errorf("%q on %q: match %v, Python %v", p, s, loc, w)
				continue
			}
			if loc == nil {
				continue
			}
			if loc[0] != w.Span[0] || loc[1] != w.Span[1] {
				t.Errorf("%q on %q: span %v, Python %v", p, s, loc[:2], w.Span)
				continue
			}
			for g, pg := range w.Groups {
				lo, hi := loc[2+2*g], loc[3+2*g]
				if (lo < 0) != (pg == nil) || (pg != nil && s[lo:hi] != *pg) {
					t.Errorf("%q on %q: group %d differs from Python's %v", p, s, g+1, pg)
				}
			}
		}
	}
}

// TestTablesMatchPython checks every code point of the class tables against
// Python's re (GOTTP_PYTHON).
func TestTablesMatchPython(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set")
	}
	script := `
import re, sys
for p in (r"\d", r"\s", r"\w"):
    rx = re.compile(p)
    sys.stdout.write("".join("1" if (not 0xD800 <= i <= 0xDFFF and rx.fullmatch(chr(i))) else "0" for i in range(0x110000)) + "\n")
`
	out, err := exec.Command(py, "-I", "-c", script).Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for k, tab := range [][]rune{digitTable, spaceTable, wordTable} {
		for i := 0; i < utf8.MaxRune+1; i++ {
			if got, want := inTable(tab, rune(i)), lines[k][i] == '1'; got != want {
				t.Fatalf("table %d: code point %U: %v, Python %v", k, i, got, want)
			}
		}
	}
}

func TestUnsupportedConstructs(t *testing.T) {
	for _, tc := range []struct{ pattern, construct string }{
		{`x(?=1)`, "lookahead (?=...)"},
		{`x(?!1)`, "negative lookahead (?!...)"},
		{`(?<=x)1`, "lookbehind (?<=...)"},
		{`(?<!x)1`, "negative lookbehind (?<!...)"},
		{`(a)\1`, `backreference \1`},
		{`(?P<n>a)(?P=n)`, "backreference (?P=n)"},
		{`(a)?(?(1)b|c)`, "conditional group"},
		{`(?>a)b`, "atomic group (?>...)"},
		{`a*+`, "possessive quantifier *+"},
		{`a{1,2}+`, "possessive quantifier {1,2}+"},
		{`\N{LATIN CAPITAL LETTER GHA}`, `named character escape \N{LATIN CAPITAL LETTER GHA}: gottp doesn't know`},
		{`[\N{HANGUL SYLLABLE GA}]`, `named character escape \N{HANGUL SYLLABLE GA}`},
	} {
		_, err := Compile(tc.pattern)
		e, ok := err.(*Error)
		if !ok || !e.Unsupported || !strings.Contains(e.Msg, tc.construct) {
			t.Errorf("Compile(%q) = %v, want an unsupported %s error", tc.pattern, err, tc.construct)
		}
	}
}

// TestEmptyFirstLoop pins the repetitions that fail the compile because
// Python ends them at an empty iteration where Go's RE2 tries the next
// choice, so they find other matches (#337), and realistic ones that find
// the same matches and compile.
func TestEmptyFirstLoop(t *testing.T) {
	for _, p := range []string{`(?:|a)+`, `(\s*|-)+`, `(?:a??)+`, `(?:a*?b?)+`, `(?:a*|b)+`,
		`(?:a|b?|c)*`, `(?:b|(?:|a))+`, `(?:x?(?:|a))+`, `(?:|a){2,3}`, `x(?:a{0,2}?)*`} {
		_, err := Compile(p)
		e, ok := err.(*Error)
		if !ok || !e.Unsupported || !strings.Contains(e.Msg, "repeated group") {
			t.Errorf("Compile(%q) = %v, want an unsupported repeated group error", p, err)
		}
	}
	for _, p := range []string{`(\d*\.?)+`, `(?:[\w-]*\s?)+`, `(a|)+`, `(?:a|\s*)+`, `(?:(?:|a)b)+`,
		`(?:|a)?`, `(?:|a){1}`, `(?:.*?,)*`, `(\S+?\s*)+`, `(?:a|b)*?`,
		// A lazy or empty-first choice inside an alternative that can't
		// match empty, and RE2's prefix factoring of ab|abc|, don't end an
		// iteration empty: their spans are Python's.
		`(?:ab|abc|)+`, `(?:a|ab|)+`, `(?:x.*?y|)+`, `(?:.*?\n|)*`, `(?:\s*?\d+|,?)+`,
		`(?:-\s*?\d|)+`, `(?:a??b|c?)+`, `(?:(?:Te|TenGig)\d|\s?)+`, `(?:Gi|Gig|)+`} {
		if _, err := Compile(p); err != nil {
			t.Errorf("Compile(%q) = %v, want it to compile", p, err)
		}
	}
}

// A replacement can't name a group that can match empty inside a repeated
// group that can match empty: Python's capture is that of a last, empty,
// iteration, Go's the one before (#337). Other groups replace as in
// Python 3.12 (results checked with re.sub).
func TestEmptyLoopCaptureReplacement(t *testing.T) {
	for _, tc := range []struct{ pattern, repl, s string }{
		{`(a|)+`, `<\1>`, "a"},
		{`(\d*\.?)+`, `<\1>`, "1.2"},
		{`((a)|b?)+`, `<\1>`, "ab"},
		{`(a?)+`, `<\g<1>>`, "aa"},
		{`(?P<x>a|)*`, `<\g<x>>`, "a"},
		{`(a|){2,}`, `<\1>`, "a"},
	} {
		re, err := Compile(tc.pattern)
		if err != nil {
			t.Fatalf("Compile(%q): %v", tc.pattern, err)
		}
		_, err = re.Sub(tc.repl, tc.s, 0)
		e, ok := err.(*Error)
		if !ok || !e.Unsupported || !strings.Contains(e.Msg, "#337") {
			t.Errorf("Sub(%q, %q) on %q: err = %v, want an unsupported #337 error", tc.pattern, tc.repl, tc.s, err)
		}
		if err := re.CheckReplacement(tc.repl); err == nil {
			t.Errorf("CheckReplacement(%q) for %q = nil, want an error", tc.repl, tc.pattern)
		}
	}
	for _, tc := range []struct{ pattern, repl, s, want string }{
		{`(a|)+`, `<\g<0>>`, "a", "<a><>"},
		{`((a)|b?)+`, `<\2>`, "ab", "<a><>"},
		{`(?:(a)|)+`, `<\1>`, "a", "<a><>"},
		{`(a|b)+`, `<\1>`, "ab", "<b>"},
		{`(a|)`, `<\1>`, "a", "<a><>"},
		// A bounded or lazy repetition captures what Python's does (the
		// results are Python's re.sub).
		{`(a|){1,3}`, `<\1>`, "a", "<><>"},
		{`(a|){1,3}`, `<\1>`, "aaaa", "<a><><>"},
		{`(a|){2}`, `<\1>`, "a", "<><>"},
		{`(\d*\.?){1,4}`, `<\1>`, "1.2", "<><>"},
		{`(a?)+?`, `<\1>`, "aa", "<a><a><>"},
		{`(a|)*?b`, `<\1>`, "aab", "<a>"},
	} {
		re, err := Compile(tc.pattern)
		if err != nil {
			t.Fatalf("Compile(%q): %v", tc.pattern, err)
		}
		got, err := re.Sub(tc.repl, tc.s, 0)
		if err != nil || got != tc.want {
			t.Errorf("Sub(%q, %q) on %q = %q, %v; want %q", tc.pattern, tc.repl, tc.s, got, err, tc.want)
		}
	}
}

// CompileMatchOnly accepts what Compile rejects for #337: whether there is
// a match doesn't depend on which one the engine picks.
func TestCompileMatchOnly(t *testing.T) {
	re, err := CompileMatchOnly(`(?:\S*?\s*)*`)
	if err != nil {
		t.Fatal(err)
	}
	if !re.Search("a b") {
		t.Error("Search = false, want true")
	}
}

func TestPythonErrors(t *testing.T) {
	for _, tc := range []struct{ pattern, msg string }{
		{`\e`, `bad escape \e`},
		{`[\A]`, `bad escape \A`},
		{`\x4`, `incomplete escape \x4`},
		{`\1`, "invalid group reference 1"},
		{`(a\1)`, "cannot refer to an open group"},
		{`(abc`, "missing ), unterminated subpattern"},
		{`abc)`, "unbalanced parenthesis"},
		{`[abc`, "unterminated character set"},
		{`[z-a]`, "bad character range z-a"},
		{`[\d-z]`, `bad character range \d-z`},
		{`a{3,1}`, "min repeat greater than max repeat"},
		{`a(?x)b`, "global flags not at the start of the expression"},
		{`(?L)a`, "cannot use 'L' flag with a str pattern"},
		{`(?au)a`, "flags 'a', 'u' and 'L' are incompatible"},
		{`(?-a:a)`, "cannot turn off flags"},
		{`(?<n>a)(?P<n>b)`, "redefinition of group name"},
		{`[\777]`, "outside of range 0-0o377"},
		{`\b*`, "nothing to repeat"},
		{`x$+`, "nothing to repeat"},
		{`^*`, "nothing to repeat"},
		{`\A?`, "nothing to repeat"},
		{`\B{2}`, "nothing to repeat"},
		{`(?x)\Z *`, "nothing to repeat"},
		{`\N`, "missing {"},
		{`\N{}`, "missing character name"},
		{`\N{`, "missing character name"},
		{`[\N{EM DASH]`, "missing }, unterminated name"},
	} {
		_, err := Compile(tc.pattern)
		e, ok := err.(*Error)
		if !ok || e.Unsupported || !strings.Contains(e.Msg, tc.msg) {
			t.Errorf("Compile(%q) = %v, want %q", tc.pattern, err, tc.msg)
		}
	}
}

// TestGoExtensions pins the Go syntax gottp keeps where Python rejects it.
func TestGoExtensions(t *testing.T) {
	for _, tc := range []struct{ pattern, in string }{
		{`a(?i)B`, "ab"},
		{`(?i)b`, "B"},
		{`\p{L}+`, "é"},
		{`[\p{Greek}]`, "α"},
		{`a\z`, "a"},
		{`(?<n>a)`, "a"},
	} {
		re, err := Compile(tc.pattern)
		if err != nil {
			t.Errorf("Compile(%q): %v", tc.pattern, err)
			continue
		}
		if !re.MatchString(tc.in) {
			t.Errorf("%q doesn't match %q", tc.pattern, tc.in)
		}
	}
}

// TestASCIIUnchanged checks that the ASCII regexp of the patterns gottp's
// built-in patterns use is what gottp compiled before the translation.
func TestASCIIUnchanged(t *testing.T) {
	for _, p := range []string{`\d+`, `^(\S+)[ \t]+(\d+)[\t ]*$`, `(?:[0-9]{1,3}\.){3}[0-9]{1,3}`, `\w+`, `[^\W]`} {
		a, _, err := Translate(p)
		if err != nil {
			t.Fatal(err)
		}
		// Python's \s has \v and \x1c-\x1f, which Go's lacks.
		want := strings.NewReplacer(`\S`, `[^\t-\r\x1c-\x20]`, `\s`, `[\t-\r\x1c-\x20]`).Replace(p)
		if got, w := parsed(t, a), parsed(t, want); got != w {
			t.Errorf("Translate(%q) ASCII = %q (%s), want %s", p, a, got, w)
		}
	}
}

func parsed(t *testing.T, expr string) string {
	re, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		t.Fatal(err)
	}
	return re.Simplify().String()
}

// TestWordBoundaryUnicode: Python's \b takes non-ASCII letters for word
// characters (#215), and (?a)\b doesn't.
func TestWordBoundaryUnicode(t *testing.T) {
	for _, tc := range []struct{ pat, in, want string }{
		{`\b\w+\b`, "été x", "été"},
		{`(?a)\b\w+\b`, "été x", "t"},
		{`(?a:\b\w+\b)`, "été x", "t"},
		{`\b\w+\b(?a:\b)`, "étéx", "étéx"},
	} {
		if got := MustCompile(tc.pat).FindString(tc.in); got != tc.want {
			t.Errorf("%s on %q = %q, want %q", tc.pat, tc.in, got, tc.want)
		}
	}
}

func TestSub(t *testing.T) {
	for _, tc := range []struct {
		pattern, repl, in string
		count             int
		want              string
	}{
		{`(a)`, `[\1]`, "xab", 1, "x[a]b"},
		{`(a)`, `[\g<1>]`, "xaba", 0, "x[a]b[a]"},
		{`(?P<n>a)`, `<\g<n>>`, "a", 0, "<a>"},
		{`x`, `$0`, "xx", 1, "$0x"},
		{`x`, `\n`, "x", 1, "\n"},
		{`x`, `\d`, "x", 1, ""}, // error
		{`x`, `\-`, "x", 1, `\-`},
		{`(a)|b`, `[\1]`, "b", 1, "[]"},
		{`\d`, `#`, "١2", 0, "##"},
		{`x`, `\101`, "x", 1, "A"},
		// Names Go can't hold (#151 review); Python 3.12 gives the same.
		{`(?P<é>x)`, `\g<é>\g<é>`, "axb", 0, "axxb"},
		{`(?P<a>x)(?P<日本>y)`, `\g<日本>\g<a>`, "xy", 0, "yx"},
		{`(?<é>x)`, `[\g<é>]`, "x", 0, "[x]"},
	} {
		re := MustCompile(tc.pattern)
		got, err := re.Sub(tc.repl, tc.in, tc.count)
		if tc.repl == `\d` {
			if err == nil {
				t.Errorf("Sub(%q, %q): want a bad escape error", tc.pattern, tc.repl)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("Sub(%q, %q, %q, %d) = %q, %v; want %q", tc.pattern, tc.repl, tc.in, tc.count, got, err, tc.want)
		}
	}
}

func TestSubUnknownName(t *testing.T) {
	re := MustCompile(`(?P<é>x)`)
	if _, err := re.Sub(`\g<ü>`, "x", 0); err == nil || !strings.Contains(err.Error(), `unknown group name "ü"`) {
		t.Errorf("Sub with \\g<ü> = %v, want unknown group name", err)
	}
}

// searchPatterns add to diffPatterns patterns whose $ Python also matches
// before a final newline; searchInputs end in one.
var (
	searchPatterns = []string{
		`b$`, `^b$`, `\w$`, `\s$`, `(?m)b$`, `(?m:b$)`, `(?-m:b$)`, `(?s:b.$)`, `b\Z`, `b$|c`,
		`(?:b$)`, `[b]$`, `\n$`, `$`, `^$`, `b\n$`, `é$`, `\d$`, `a(?m)b$`,
	}
	searchInputs = []string{"ab\n", "ab\n\n", "ab", "b\nc\n", "\n", "é\n", "١\n", "ab \n", "ab\r\n", "b\nb"}
)

// TestSearchPython compares Search with Python's re.search on every pattern
// and input of the differential test and of searchPatterns.
func TestSearchPython(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set")
	}
	patterns := append(append([]string{}, diffPatterns...), searchPatterns...)
	inputs := append(append([]string{}, diffInputs...), searchInputs...)
	in, _ := json.Marshal(map[string]interface{}{"patterns": patterns, "inputs": inputs})
	script := `
import json, re, sys, warnings
warnings.simplefilter("ignore")
d = json.load(sys.stdin)
json.dump([[re.search(p.replace("a(?m)", "(?m)a"), s) is not None for s in d["inputs"]] for p in d["patterns"]], sys.stdout)
`
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = strings.NewReader(string(in))
	outb, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	var want [][]bool
	if err := json.Unmarshal(outb, &want); err != nil {
		t.Fatal(err)
	}
	for i, p := range patterns {
		re, err := Compile(p)
		if err != nil {
			t.Errorf("Compile(%q): %v", p, err)
			continue
		}
		for j, s := range inputs {
			if got := re.Search(s); got != want[i][j] {
				t.Errorf("Search(%q, %q) = %v, Python %v", p, s, got, want[i][j])
			}
		}
	}
}

func TestMarshalText(t *testing.T) {
	re := MustCompile(`\d+`)
	b, _ := re.MarshalText()
	var back Regexp
	if err := back.UnmarshalText(b); err != nil {
		t.Fatal(err)
	}
	if back.String() != `\d+` || !back.MatchString("١") {
		t.Errorf("round trip lost the regex: %q", back.String())
	}
}

func TestIsASCII(t *testing.T) {
	for _, s := range []string{"", "a", "abcdefgh", "abcdefghi", "abcdefg\xc3\xa9", "\xc3\xa9", strings.Repeat("a", 17) + "é"} {
		want := true
		for i := 0; i < len(s); i++ {
			if s[i] >= 0x80 {
				want = false
			}
		}
		if isASCII(s) != want {
			t.Errorf("isASCII(%q) = %v", s, !want)
		}
	}
}
