package macro

import (
	"bytes"
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

// rx2Oracle builds regexp2's parser, the version this module links,
// with a counter of how deep scanCharSet recurses, and returns a
// function that has it parse patterns as goja has it (ECMAScript, plus
// Unicode for u) and returns each one's deepest. It skips the test
// where the module's source or the go command isn't there, except in CI
// (CI set, as GitHub Actions sets it), where it fails it: there the
// check must run (PR #997 round 9 N2).
func rx2Oracle(t *testing.T) func(pats []string, u []bool) []int {
	t.Helper()
	skip := t.Skipf
	if os.Getenv("CI") != "" {
		skip = t.Fatalf
	}
	gocmd, err := exec.LookPath("go")
	if err != nil {
		skip("no go command to build regexp2's parser with")
	}
	env := append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	cmd := exec.Command(gocmd, "list", "-m", "-f", "{{.Dir}}", "github.com/dlclark/regexp2")
	cmd.Env = env
	out, err := cmd.Output()
	dir := strings.TrimSpace(string(out))
	if err != nil || dir == "" {
		skip("regexp2's source isn't in the module cache: %v", err)
	}
	tmp := t.TempDir()
	syn := filepath.Join(tmp, "syntax")
	if err := os.Mkdir(syn, 0o755); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "syntax", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("regexp2's syntax package: %v", err)
	}
	for _, f := range files {
		name := filepath.Base(f)
		if name == "fuzz.go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if name == "parser.go" {
			b = rx2Patch(t, b,
				"type parser struct {\n",
				"type parser struct {\n\tdepth, maxDepth int\n")
			b = rx2Patch(t, b,
				"\tp.setPattern(re)\n",
				"\tdefer func() { MaxDepth = p.maxDepth }()\n\tp.setPattern(re)\n")
			b = rx2Patch(t, b,
				"func (p *parser) scanCharSet(caseInsensitive, scanOnly bool) (*CharSet, error) {\n",
				"var MaxDepth int\n\nfunc (p *parser) scanCharSet(caseInsensitive, scanOnly bool) (*CharSet, error) {\n"+
					"\tp.depth++\n\tif p.depth > p.maxDepth {\n\t\tp.maxDepth = p.depth\n\t}\n\tdefer func() { p.depth-- }()\n")
		}
		if err := os.WriteFile(filepath.Join(syn, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	main := `package main

import (
	"encoding/json"
	"os"
	"runtime/debug"

	"oracle/syntax"
)

type in struct {
	P string
	U bool
}

func depth(c in) (d int) {
	defer func() {
		if recover() != nil {
			d = -2
		}
	}()
	syntax.MaxDepth = 0
	op := syntax.RegexOptions(syntax.ECMAScript)
	if c.U {
		op |= syntax.Unicode
	}
	syntax.Parse(c.P, op)
	return syntax.MaxDepth
}

func main() {
	debug.SetMaxStack(1 << 30)
	var cases []in
	if err := json.NewDecoder(os.Stdin).Decode(&cases); err != nil {
		panic(err)
	}
	out := make([]int, len(cases))
	for i, c := range cases {
		out[i] = depth(c)
	}
	json.NewEncoder(os.Stdout).Encode(out)
}
`
	for name, body := range map[string]string{
		"go.mod":  "module oracle\n\ngo 1.21\n",
		"main.go": main,
	} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(tmp, "oracle")
	cmd = exec.Command(gocmd, "build", "-o", bin, ".")
	cmd.Dir, cmd.Env = tmp, env
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building regexp2's parser: %v\n%s", err, b)
	}
	return func(pats []string, u []bool) []int {
		type in struct {
			P string
			U bool
		}
		cases := make([]in, len(pats))
		for i := range pats {
			cases[i] = in{pats[i], u[i]}
		}
		b, err := json.Marshal(cases)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin)
		cmd.Stdin = bytes.NewReader(b)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("regexp2's parser: %v\n%s", err, stderr.Bytes())
		}
		var depths []int
		if err := json.Unmarshal(out, &depths); err != nil || len(depths) != len(pats) {
			t.Fatalf("regexp2's parser's output: %v (%d of %d)", err, len(depths), len(pats))
		}
		return depths
	}
}

func rx2Patch(t *testing.T, b []byte, old, new string) []byte {
	t.Helper()
	if bytes.Count(b, []byte(old)) != 1 {
		t.Fatalf("regexp2's parser.go has changed: %q isn't there once", old)
	}
	return bytes.Replace(b, []byte(old), []byte(new), 1)
}

// rx2Families are patterns of the shapes reviews probed (r997c,
// r997d), each as a prefix repeated n times, a middle, and a suffix
// repeated n times, with the u flag or not.
var rx2Families = []struct {
	pre, mid, suf string
	u             bool
}{
	{"[a-[", "", "]", false},
	{"[!-[", "", "]", false},
	{"[\\c[a-", "[c", "]", false},
	{"[-", "", "]", false},
	{"(", "[!-[a]", ")", false},
	{"[a-\\-[a-", "[c", "]", false},
	{"[[:b:]a-", "[c", "]", false},
	{"[!-[a]", "", "", false},
	{"[^-", "", "]", false},
	{"[[:^b:]a-", "[c", "]", false},
	{"[a-z][0-9]", "", "", false},
	{"[!-[]", "", "", false},
	{"[^!-[a]", "", "", false},
	{"[a-z0-9.-[_]", "", "", false},
	{"[\\u{1F600}a-", "[c", "]", true},
	{"[\\u{1F600}a-", "[c", "]", false},
	{"(?x)[a-", "[c", "]", false},
	{"(?=a)(?x)[a-", "[c", "]", false},
	{"[a-[", "c", "]]", false},
	{"[a-[^", "c", "]]", false},
	{"[a--[", "c", "]", false},
	{"[a-[[:b:]a-[", "c", "]]", false},
	{"[a-[\\c]a-[", "c", "]]", false},
	{"[a-[\\c[a-[", "c", "]]", false},
	{"[-[-[", "a", "]", false},
	{"[!--[][!--[]", "", "", false},
	{"[!--[^][!--[^]", "", "", false},
	{"[a-[", "", "", false},
	{"[a-[\\u{zz}", "c", "]]", true},
	{"(?<n>a)\\k<n>[a-[", "c", "]]", false},
	{"\\k<n>[a-[", "c", "]](?<n>a)", false},
	{"(?(?=a)[a-[", "c", "]]|b)", false},
	{"(?#[a-[)[a-[", "c", "]]", false},
	{"(?x)#[a-[\n[a-[", "c", "]]", false},
	{"[a-[\\pL", "c", "]]", false},
	{"[a-[\\p{Foo}", "c", "]]", false},
	{"a**[a-[", "c", "]]", false},
	{"[a-[", "c", "]]a{2,1}[a-[c]]", false},
	{"[z-a][a-[", "c", "]]", false},
	{"[a-\\d-[", "c", "]]", false},
	{"(?<3>a)\\k[a-[", "c", "]]", false},
	{"(?<3>a)\\k<3>[a-[", "c", "]]", false},
	{"[\\407-[", "c", "]]", false},
}

// TestRegexp2DepthDifferential checks regexp2Depth2 against regexp2's
// own parser, built with a depth counter: the probes' shapes, and
// random patterns built from the characters and pieces regexp2 reads
// specially. They must agree exactly, and the round-7 bound
// (regexp2Bound) must not be below either.
func TestRegexp2DepthDifferential(t *testing.T) {
	if testing.Short() {
		t.Skip("builds regexp2's parser")
	}
	oracle := rx2Oracle(t)
	var pats []string
	var us []bool
	for _, f := range rx2Families {
		for _, n := range []int{0, 1, 2, 3, 7, 1000, 20000} {
			pats = append(pats, strings.Repeat(f.pre, n)+f.mid+strings.Repeat(f.suf, n))
			us = append(us, f.u)
		}
	}
	for _, p := range []string{"[!-[a]", "[a-z0-9.-[_]", "[^!-[a]"} {
		pats = append(pats, strings.Repeat(p, 300000))
		us = append(us, false)
	}
	pieces := []string{
		"[", "]", "-", "^", "\\", ":", "a", "z", "0", "1", "7", "c", "u", "x", "k", "p", "P", "L", "d",
		"{", "}", "(", ")", "?", "<", ">", "=", "!", "|", "*", "+", ",", "#", " ", "\n", "'", "n", "é", "😀",
		"[:", ":]", "[:^", "\\c", "\\u{", "\\x{", "\\u00", "-[", "(?x)", "(?n)", "(?-x)", "(?x:", "(?<a>",
		"\\k<a>", "(?(", "(?#", "\\1", "\\-", "\\d", "\\p{L}", "{1}", "{2,1}", "(?(1)", "(?(a)",
		"(?<3>", "(?<2>a)", "\\k", "\\4", "\\40", "\\407", "\\0", "\\55",
	}
	rng := rand.New(rand.NewSource(997))
	for i := 0; i < 200000; i++ {
		var b strings.Builder
		for n := 1 + rng.Intn(40); n > 0; n-- {
			b.WriteString(pieces[rng.Intn(len(pieces))])
		}
		pats = append(pats, b.String())
		us = append(us, rng.Intn(4) == 0)
	}
	want := oracle(pats, us)
	bad := 0
	for i, p := range pats {
		got, _ := regexp2Depth2(p, us[i], math.MaxInt)
		if want[i] < 0 {
			t.Errorf("regexp2's parser panicked on %q (u %v)", rx2Short(p), us[i])
		}
		if got != want[i] {
			if bad++; bad <= 20 {
				t.Errorf("regexp2Depth2(%q, u %v) = %d, regexp2 reaches %d", rx2Short(p), us[i], got, want[i])
			}
		}
		if b, _ := regexp2Bound(p, math.MaxInt); b < want[i] {
			t.Errorf("round-7 bound %d below regexp2's %d on %q", b, want[i], rx2Short(p))
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d patterns differ", bad, len(pats))
	}
}

func rx2Short(p string) string {
	if len(p) > 120 {
		return p[:120] + "..."
	}
	return p
}

// TestRegexp2ConversionShortcuts (PR #997 round 9): rxToUtf16 and
// rxToUnicode, which skip goja's conversions where they would change
// nothing, give what goja's do, on random patterns of the characters
// those read: astral characters, \u escape pairs, lone surrogates,
// backslashes and bytes that aren't UTF-8.
func TestRegexp2ConversionShortcuts(t *testing.T) {
	pieces := []string{"a", "[", "\\", "u", "\\u", "\\ud83d", "\\ude00", "\\ud83d\\ude00", "\\uD83D\\uDE00", "\\\\ud83d\\ude00", "😀", "é", "\xf0", "\xf4\x8f\xbf\xbf", "\xff", "0", "d83d", "{"}
	rng := rand.New(rand.NewSource(9970))
	for i := 0; i < 50000; i++ {
		var b strings.Builder
		for n := rng.Intn(14); n >= 0; n-- {
			b.WriteString(pieces[rng.Intn(len(pieces))])
		}
		p := b.String()
		if got, want := rxToUtf16(p), gojaRegexpToUtf16(p); got != want {
			t.Fatalf("rxToUtf16(%q) = %q, goja's %q", p, got, want)
		}
		if got, want := rxToUnicode(p), gojaRegexpToUnicode(p); got != want {
			t.Fatalf("rxToUnicode(%q) = %q, goja's %q", p, got, want)
		}
	}
}

// TestRegexp2Conversions: what regexp2Exact reads is what goja hands
// regexp2: its conversions of a pattern, by the u flag.
func TestRegexp2Conversions(t *testing.T) {
	for _, tc := range []struct {
		p        string
		uni      rxUnicode
		most, at int
	}{
		// An astral character is a surrogate pair without u, one rune
		// with it: the byte of the [ moves by the conversion.
		{"😀[a-[b-[c]]]", rxNotUnicode, 3, -1},
		{"\\ud83d\\ude00[a-[b-[c]]]", rxUnicodeFlag, 3, -1},
		{"[a-[b-[c]]]", rxEitherUnicode, 3, -1},
		// \u{...} is an escape with u only; without it, \u then {.
		{"[a-\\u{41}-[b]]", rxUnicodeFlag, 2, -1},
		{"[a-\\u{41}-[b]]", rxNotUnicode, 2, -1},
	} {
		most, at := regexp2Exact(tc.p, tc.uni, math.MaxInt)
		if most != tc.most || at != tc.at {
			t.Errorf("regexp2Exact(%q, %v) = %d, %d, want %d, %d", tc.p, tc.uni, most, at, tc.most, tc.at)
		}
	}
	if got := gojaEscapeInvalidUtf16(goja.StringFromUTF16([]uint16{'[', 0xD800, ']'})); got != "[\\ud800]" {
		t.Errorf("gojaEscapeInvalidUtf16 = %q", got)
	}
	if got := gojaRegexpToUtf16("😀"); got != "\\ud83d\\ude00" {
		t.Errorf("gojaRegexpToUtf16 = %q", got)
	}
}
