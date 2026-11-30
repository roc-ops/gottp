package yang

import (
	"encoding/json"
	"errors"
	"math/rand"
	"os"
	"os/exec"
	"strings"
	"testing"
	"unicode"
)

// pyDecimalResult is parsePyDecimal's outcome as the oracle writes it:
// the quantized value's str(), INVALID or NAN (unsupported).
func pyDecimalResult(s string, fd int) string {
	v, err := parsePyDecimal(s, fd)
	switch {
	case err != nil:
		return "NAN"
	case v == nil:
		return "INVALID"
	}
	return decimalStr(v.(ysDecimal))
}

// pyDecimalCases are decimal.Decimal(s).quantize(Decimal(10)**-2) as
// CPython 3.12 gives it (TestPyDecimalOracle checks them).
var pyDecimalCases = []struct{ in, want string }{
	{"1_", "1.00"}, {"_1", "1.00"}, {"1__0", "10.00"}, {"1._0", "1.00"},
	{"1.0_", "1.00"}, {"1e_1", "10.00"}, {"٣", "3.00"}, {"١٢.٥", "12.50"},
	{"１２", "12.00"}, {"1e٣", "1000.00"}, {"𝟙𝟚", "12.00"}, {"_ 1", "INVALID"},
	{"1 _", "INVALID"}, {" _1", "1.00"}, {"+_1", "1.00"}, {"_+1", "1.00"},
	{"\u00a01\u3000", "1.00"}, {"\u20281\u0085", "1.00"}, {"\x1c1\x1f", "1.00"},
	{"1\u200b", "INVALID"}, {"1\ufeff", "INVALID"}, {"1\x00", "INVALID"},
	{"- 1", "INVALID"}, {".", "INVALID"}, {".5", "0.50"}, {"1.", "1.00"},
	{"1.e5", "100000.00"}, {".e5", "INVALID"}, {"e5", "INVALID"}, {"1e", "INVALID"},
	{"1e+", "INVALID"}, {"1E-1", "0.10"}, {"1e+_5", "100000.00"}, {"1e5.", "INVALID"},
	{"1.2.3", "INVALID"}, {"１.５ｅ１", "INVALID"}, {"Infinity", "INVALID"},
	{"-inf", "INVALID"}, {"i_nf", "INVALID"}, {"infinit", "INVALID"},
	{"sNaN", "INVALID"}, {"snan12", "INVALID"}, {"NaN", "NAN"}, {"-nan", "NAN"},
	{"nan12", "NAN"}, {"n_an", "NAN"}, {"NaN-1", "INVALID"}, {"", "INVALID"},
	{"1.005", "1.00"}, {"1.015", "1.02"}, {"-0", "-0.00"}, {"-.001", "-0.00"},
}

func TestPyDecimal(t *testing.T) {
	for _, c := range pyDecimalCases {
		if got := pyDecimalResult(c.in, 2); got != c.want {
			t.Errorf("%q: got %s, want %s", c.in, got, c.want)
		}
	}
}

// pyDecimalFuzz is a deterministic set of strings made of the characters
// decimal.Decimal treats specially.
func pyDecimalFuzz(n int) []string {
	parts := []string{"0", "1", "5", "9", "_", "__", ".", "e", "E", "+", "-", " ",
		"\u00a0", "\u3000", "\u2028", "\u0085", "\x1c", "\u200b", "٣", "١", "０", "９",
		"𝟙", "߀", "inf", "Infinity", "nan", "sNaN", "x", "\t", "00", "e-5", "e+30"}
	r := rand.New(rand.NewSource(276))
	out := make([]string, n)
	for i := range out {
		var b strings.Builder
		for k := r.Intn(6) + 1; k > 0; k-- {
			b.WriteString(parts[r.Intn(len(parts))])
		}
		out[i] = b.String()
	}
	return out
}

// TestPyDecimalOracle checks parsePyDecimal against CPython's decimal
// (GOTTP_YANGSON_PYTHON): pyDecimalCases and a few thousand generated
// strings, at 0, 2 and 18 fraction digits. A NaN, which gottp reports as
// unsupported, must be a NaN for Python too.
func TestPyDecimalOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	ins := pyDecimalFuzz(5000)
	for _, c := range pyDecimalCases {
		ins = append(ins, c.in)
	}
	type req struct {
		S  string
		FD int
	}
	var reqs []req
	for _, s := range ins {
		for _, fd := range []int{0, 2, 18} {
			reqs = append(reqs, req{s, fd})
		}
	}
	in, _ := json.Marshal(reqs)
	const script = `
import decimal, json, sys
for r in json.load(sys.stdin):
    try:
        v = decimal.Decimal(r["S"])
        out = "NAN" if v.is_nan() and not v.is_snan() else str(v.quantize(decimal.Decimal(10) ** -r["FD"]))
    except decimal.InvalidOperation:
        out = "INVALID"
    print(json.dumps(out))
`
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(reqs) {
		t.Fatalf("%d results for %d cases", len(lines), len(reqs))
	}
	for i, r := range reqs {
		var want string
		if err := json.Unmarshal([]byte(lines[i]), &want); err != nil {
			t.Fatal(err)
		}
		if got := pyDecimalResult(r.S, r.FD); got != want {
			t.Errorf("%q (fraction-digits %d): got %s, Python %s", r.S, r.FD, got, want)
		}
	}
}

// TestYangsonUnicodeVersion: validate_yangson runs only with the Unicode
// tables its port of Python's Unicode handling was checked against. When
// Go's tables change, run the oracle tests (TestPyUnicodeTables,
// TestYangsonPatternsOracle, TestPyDecimalOracle) with a Python of the same
// Unicode version, then update ysUnicodeVersion.
func TestYangsonUnicodeVersion(t *testing.T) {
	if unicode.Version != ysUnicodeVersion {
		t.Errorf("Go's unicode.Version is %s; validate_yangson was checked against %s and refuses to run", unicode.Version, ysUnicodeVersion)
	}
	if err := checkUnicodeVersion(ysUnicodeVersion); err != nil {
		t.Errorf("checkUnicodeVersion(%s): %v", ysUnicodeVersion, err)
	}
	err := checkUnicodeVersion("15.1.0")
	var ue *UnsupportedError
	if !errors.As(err, &ue) || !strings.Contains(err.Error(), "Unicode 15.1.0 tables") {
		t.Errorf("checkUnicodeVersion(15.1.0): %v, want an UnsupportedError", err)
	}
}

// TestPyUnicodeTables checks isPySpace (str.isspace) and pyDecimalDigit
// (unicodedata.decimal) against Python (GOTTP_YANGSON_PYTHON) for every
// code point, and that Python's Unicode version is ysUnicodeVersion.
func TestPyUnicodeTables(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	const script = `
import json, sys, unicodedata
space = [c for c in range(0x110000) if chr(c).isspace()]
dec = {c: unicodedata.decimal(chr(c)) for c in range(0x110000) if unicodedata.decimal(chr(c), None) is not None}
json.dump({"version": unicodedata.unidata_version, "space": space, "decimal": dec}, sys.stdout)
`
	out, err := exec.Command(py, "-I", "-c", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Version string
		Space   []rune
		Decimal map[rune]int
	}
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatal(err)
	}
	if r.Version != ysUnicodeVersion {
		t.Fatalf("Python's Unicode is %s, want %s", r.Version, ysUnicodeVersion)
	}
	space := map[rune]bool{}
	for _, c := range r.Space {
		space[c] = true
	}
	for c := rune(0); c <= unicode.MaxRune; c++ {
		if isPySpace(c) != space[c] {
			t.Errorf("U+%04X: isPySpace %v, Python %v", c, isPySpace(c), space[c])
		}
		d, ok := pyDecimalDigit(c)
		want, wok := r.Decimal[c]
		if ok != wok || d != want {
			t.Errorf("U+%04X: pyDecimalDigit %d %v, Python %d %v", c, d, ok, want, wok)
		}
	}
}
