package yang

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

type ysPatternResult struct {
	Pattern string `json:"pattern"`
	Error   string `json:"error,omitempty"`
	Matches string `json:"matches,omitempty"`
}

// TestYangsonPatterns: validate_yangson's port compiles each pattern of
// yangson_patterns.json as yangson does (yangson_patterns_expected.json,
// which TestYangsonPatternsOracle checks): elementpath's RegexError is
// InvalidArgument, a pattern yangson compiles matches the same strings,
// and what gottp can't follow is one of its unsupported kinds, never a
// different verdict.
func TestYangsonPatterns(t *testing.T) {
	var req struct{ Patterns, Strings []string }
	b, err := os.ReadFile(filepath.Join("testdata", "yangson_patterns.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &req); err != nil {
		t.Fatal(err)
	}
	var want []ysPatternResult
	b, err = os.ReadFile(filepath.Join("testdata", "yangson_patterns_expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(req.Patterns) {
		t.Fatalf("%d patterns, %d results: run yangson_patterns_record.py", len(req.Patterns), len(want))
	}
	for i, w := range want {
		if w.Pattern != req.Patterns[i] {
			t.Fatalf("pattern %d: %q, recorded %q: run yangson_patterns_record.py", i, req.Patterns[i], w.Pattern)
		}
		cp := compileYangsonPattern(w.Pattern)
		switch {
		case strings.HasPrefix(w.Error, "yangson.exceptions.InvalidArgument: "):
			if cp.kind != ysPatternInvalid {
				t.Errorf("%q: kind %d (%s), yangson raises %s", w.Pattern, cp.kind, cp.why, w.Error)
			}
		case w.Error != "":
			if cp.kind != ysPatternLoadUnknown {
				t.Errorf("%q: kind %d (%s), yangson raises %s", w.Pattern, cp.kind, cp.why, w.Error)
			}
		case cp.kind == ysPatternInvalid:
			t.Errorf("%q: InvalidArgument (%s), yangson compiles it", w.Pattern, cp.why)
		case cp.kind != ysPatternOK:
			t.Logf("%q: unsupported (%s); yangson compiles it", w.Pattern, cp.why)
		default:
			var got strings.Builder
			for _, s := range req.Strings {
				if cp.re.MatchString(s) {
					got.WriteByte('1')
				} else {
					got.WriteByte('0')
				}
			}
			if got.String() != w.Matches {
				for j, s := range req.Strings {
					if got.String()[j] != w.Matches[j] {
						t.Errorf("%q on %q: match %c, yangson %c", w.Pattern, s, got.String()[j], w.Matches[j])
					}
				}
			}
		}
	}
}

// TestYangsonPatternsOracle checks yangson_patterns_expected.json against
// yangson, and that Go's Unicode tables are those of Python's re and of
// elementpath (GOTTP_YANGSON_PYTHON).
func TestYangsonPatternsOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	tmp := t.TempDir()
	for _, f := range []string{"yangson_patterns.json", "yangson_patterns_record.py"} {
		b, err := os.ReadFile(filepath.Join("testdata", f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command(py, "-I", filepath.Join(tmp, "yangson_patterns_record.py")).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got, _ := os.ReadFile(filepath.Join(tmp, "yangson_patterns_expected.json"))
	want, _ := os.ReadFile(filepath.Join("testdata", "yangson_patterns_expected.json"))
	if string(got) != string(want) {
		t.Errorf("yangson_patterns_expected.json is not what yangson gives: run yangson_patterns_record.py")
	}

	// Every code point's class: Python re's \w, \s, \d, and elementpath's
	// general category.
	script := `
import re, sys
from elementpath.regex.unicode_subsets import unicode_category
cats = ["Cc","Cf","Cn","Co","Cs","Ll","Lm","Lo","Lt","Lu","Mc","Me","Mn","Nd","Nl","No","Pc","Pd","Pe","Pf","Pi","Po","Ps","Sc","Sk","Sm","So","Zl","Zp","Zs"]
sets = [unicode_category(c) for c in cats]
w, s, d = re.compile(r"\w"), re.compile(r"\s"), re.compile(r"\d")
out = []
for c in range(sys.maxunicode + 1):
    ch = chr(c)
    cat = next(n for n, st in zip(cats, sets) if c in st)
    out.append(cat + ("w" if w.match(ch) else "-") + ("s" if s.match(ch) else "-") + ("d" if d.match(ch) else "-"))
sys.stdout.write("\n".join(out))
`
	out, err := exec.Command(py, "-I", "-c", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(out), "\n")
	if len(lines) != unicode.MaxRune+1 {
		t.Fatalf("%d lines", len(lines))
	}
	word := compileRE(t, pyReWord)
	space := compileRE(t, pyReSpace)
	digit := compileRE(t, pyReDigit)
	cats := map[string]cpSet{}
	bad := 0
	for c, line := range lines {
		if c >= 0xD800 && c <= 0xDFFF {
			continue
		}
		cat := line[:2]
		set, ok := cats[cat]
		if !ok {
			set = unicodeCategory(cat)
			cats[cat] = set
		}
		s := string(rune(c))
		got := ""
		if set.has(rune(c)) {
			got = cat
		}
		got += flag(word.MatchString(s), "w") + flag(space.MatchString(s), "s") + flag(digit.MatchString(s), "d")
		if got != line && bad < 20 {
			bad++
			t.Errorf("U+%04X: Go %q, Python %q", c, got, line)
		}
	}
}

func flag(b bool, s string) string {
	if b {
		return s
	}
	return "-"
}

func (s cpSet) has(r rune) bool {
	for _, x := range s {
		if r >= x.lo && r <= x.hi {
			return true
		}
	}
	return false
}

func compileRE(t *testing.T, class string) interface{ MatchString(string) bool } {
	t.Helper()
	return mustCompile(t, `\A`+class+`\z`)
}

func mustCompile(t *testing.T, expr string) interface{ MatchString(string) bool } {
	t.Helper()
	re, err := regexp.Compile(expr)
	if err != nil {
		t.Fatal(err)
	}
	return re
}

// #631 G2: an oc-ext:posix-pattern is an extension, which yangson ignores: the
// XSD pattern is checked. (testdata/yangson-review/p1 has the oracle's
// cases.)
func TestYangsonPosixPatternIgnored(t *testing.T) {
	dir := filepath.Join("testdata", "yangson-review", "p1")
	m := reviewModel(t, dir)
	for _, c := range []struct{ doc, want string }{
		{`{"p:top": {"mac": "00:00:5e:00:53:01"}}`, "valid"},
		{`{"p:top": {"mac": "00-00-5e-00-53-01"}}`, "yangson.exceptions.YangTypeError: {/p:top/mac} invalid-type: pattern '[0-9a-fA-F]{2}(:[0-9a-fA-F]{2}){5}': 00-00-5e-00-53-01"},
	} {
		got, _ := ysRun(t, m, ysTestCase{data: c.doc})
		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.doc, got, c.want)
		}
	}
}
