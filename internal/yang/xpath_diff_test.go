package yang

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// xpathDiffCases are when expressions on an empty leaf of a record of
// t-zz:top/r (xpathDiffRecord). TestXPathDifferential checks that every one gottp
// decides over a record (a yang= group) is decided as yangson decides it,
// and TestXPathDifferentialYangson that validate_yangson's port gives
// yangson's verdict or says it can't decide. Both need
// GOTTP_YANGSON_PYTHON, a Python with yangson 1.6.7.
var xpathDiffCases = []string{
	// "or" and "and" give the deciding operand's value in yangson.
	"(../s or ../a)",
	"boolean(../s or ../a)",
	"not(../s and ../absent)",
	"(../s or ../a) and true()",
	"((../s or ../a) or ../i) = true()",
	"(true() or ../s) = true()",
	"(false() or ../s) = 'abc'",
	"(false() or ../b) = true()",
	"(../absent and ../s) = false()",
	"(../absent or ../i) = 5",
	"count(../ll[../absent or 1]) = 1",
	"count(../ll[../s or 1]) = 2",
	"count(../ll[../absent or ../s]) = 2",
	"count(../ll[../s and 2]) = 1",
	"string(../absent or ../s) = 'abc'",
	"(../s or ../a) = (../s or ../a)",
	"string(-0) = '0'",
	"string(-1 * 0) = '0'",
	"string(0 div -1) = '0'",
	"concat(round(-0.4), '') = '0'",
	"string(ceiling(-0.5)) = '0'",
	"string(1.0) = '1'",
	"string(100000000000000000000) = '100000000000000000000'",
	"string(1 div 3 * 0.00001) = '3.3333333333333333e-06'",
	"string(0.0001) = '0.0001'",
	"(../s or ../a) = true()",
	"(../s and ../a) = true()",
	"(../s or ../a) + 1 = 2",
	"string(../s or ../a) = 'true'",
	"concat(../s or ../a, '') = 'true'",
	"-(../s or ../a) = -1",
	"(../i or ../a) = 5",
	"(../i or ../a) = 1",
	"../i = ../d",
	"../i != ../d",
	"../d = ../i",
	"../u1 = ../u2",
	"../u1 != ../u2",
	"../i < ../ll",
	"../i > ../ll",
	"../ll > ../i",
	"../ll < ../i",
	"../i <= ../ll",
	"round(2.5) = 3",
	"round(-2.5) = -2",
	"round(0.5) = 1",
	"round(1.5) = 2",
	"substring('12345', 1.5, 2.6) = '234'",
	"substring('12345', 0, 3) = '12'",
	"substring('12345', -42, 1 div 0) = '12345'",
	"substring('12345', 2) = '2345'",
	"normalize-space('  a  b ') = 'a b'",
	"translate('bar','abc','ABC') = 'BAr'",
	"translate('aaa','aa','bc') = 'bbb'",
	"concat('a','b','c') = 'abc'",
	"string(1 div 0) = 'Infinity'",
	"string(0 div 0) = 'NaN'",
	"string(-1 div 0) = '-Infinity'",
	"string(0.1 + 0.2) = '0.30000000000000004'",
	"string(2 div 3) = '0.6666666666666666'",
	"string(floor(-0.5)) = '0'",
	"string(ceiling(-0.5)) = '0'",
	"number('  12  ') = 12",
	"re-match('abc', 'a.c')",
	"re-match('abc', 'b')",
	"count(../ll | ../ll) = 2",
	"../ll[. > 1] = 10",
	"local-name(../s) = 's'",
	"name(../s) = 's'",
	"../i mod 3 = 2",
	"-5 mod 3 = -2",
	"5 mod -3 = 2",
	"7 mod 3 = 1",
	"../s = 'abc' and string-length(../s) = 3",
	"sum(../ll) = 11",
	"sum(../s) = 0",
	"string(sum(../ll)) = '11'",
	"../e = 'up' and enum-value(../e) = 0",
	"bit-is-set(../bt, 'b1')",
	"bit-is-set(../bt, 'b2')",
	"../bt = 'b1 b2'",
	"../bt = 'b2 b1'",
	"../d = 10",
	"../d = '10.0'",
	"../d = '10'",
	"../d > 9.5",
	"string(../d) = '10.0'",
	"string(number(../d)) = '10'",
	"../i = '5'",
	"../i = ' 5'",
	"../s = ../s2",
	"../ls = 1",
	"../ls = '01'",
	"../ls > 0",
	"../ls = 1.0",
	"../b = true()",
	"../b = 'true'",
	"../b > 0",
	"../b = 1",
	"not(../b = 1)",
	"../s > 'a'",
	"'b' > 'a'",
	"true() = 1",
	"false() = 0",
	"true() = 'x'",
	"1 = '1'",
	"../ll = 1",
	"../ll = '1'",
	"../ll2 = 'x'",
	"starts-with(../d, '10')",
	"string-length(../d) = 4",
	"contains(../i, '5')",
	"string(../ll) = '1'",
	"../ll[1] = 1",
	"../ll[last()] = 10",
	"count(../ll[position() = 1]) = 1",
	"count(../sub[k = 'x']) = 1",
	"../sub[k = 'x']/k = 'x'",
	"../sub/k = 'y'",
	"count(../sub/k) = 2",
	"../sub[1]/k = 'x'",
	"count(../*) > 0",
	"count(../c/..) = 1",
	"../c/../s = 'abc'",
	"count(../c/following-sibling::*) > 0",
	"../c/following-sibling::s = 'abc'",
	"../c/preceding-sibling::s = 'abc'",
	"count(ancestor::*) > 0",
	"count(../ancestor-or-self::r) = 1",
	"current() = current()",
	"deref(../lr)/../s = 'abc'",
	"deref(../lr) = 'abc'",
	"derived-from-or-self(../t, 'xp:eth')",
	"../t = 'xp:fast'",
	"../t = 'fast'",
	"(1 = 1) = (2 = 2)",
	"(../s = 'abc') = true()",
	"(../s) = (../a)",
	"../s != ../a",
	"../i + ../d = 15",
	"../d * 2 = 20",
	"../u1 > 0",
	"number(../u1) = 9007199254740993",
	"../i div 0 = 1 div 0",
	"0 div 0 = 0 div 0",
	"0 div 0 != 0 div 0",
	"../s = 0 div 0",
	"../s != 0 div 0",
	"../i != 0 div 0",
	"../i = 0 div 0",
	"(0 div 0) < 1",
	"not(0 div 0 < 1)",
	"../ll != ../ll",
	"../ll = ../ll",
	"string(true()) = 'true'",
	"number(true()) = 1",
	"number(false()) = 0",
	"string(number('abc')) = 'NaN'",
	"string(-0.5) = '-0.5'",
	"string(0.00001) = '0.00001'",
	"string(123456789012345678) = '123456789012345678'",
	"boolean('false')",
	"boolean('')",
	"string(../c) = ''",
	"../c = ''",
	"../c != ''",
	"../c = ../c",
	"count(../c | ../s) = 2",
	"(../c | ../s) = 'abc'",
	"string(../s | ../a) = 'abc'",
	"string(../a | ../s) = 'abc'",
	"string-length(normalize-space(../ws)) = 3",
	"normalize-space(../ws) = 'a b'",
	"string(../*) = 'abc'",
	"../ll2[1] = 'y'",
	"string(../ll2) = 'y'",
	"../dflt = 'x'",
	"count(../dflt) = 1",
	"../np/v = 'd'",
	"not(../dflt)",
	"name(../t) = 't'",
	"../i10 = ../d",
	"../i10 = ../d10",
	"../d10 = 10",
	"../e = 0",
	"re-match(../s, '[0-9]+')",
	"re-match('12', '[0-9]+')",
	"string-length('é') = 1",
	"substring('12345', 1.5) = '2345'",
	"substring('12345', 2.5, 1) = '3'",
	"substring('12345', 3.5, 1) = '4'",
	"substring('12345', -0.5, 2) = '1'",
	"substring('12345', 0 div 0) = ''",
	"round(-0.5) = 0",
	"string(round(-0.5)) = '0'",
	"string(round(0 div 0)) = 'NaN'",
	"string(round(1 div 0)) = 'Infinity'",
	"round(3.5) = 4",
	"round(-1.5) = -1",
	"translate('abc', 'ab', '') = 'c'",
	"concat(1, 2) = '12'",
	"concat(0.5, '') = '0.5'",
	"contains(1.0, '1')",
	"string(1 = 1) = 'true'",
	"number('1e3') = 1000",
	"number('inf') > 0",
	"number(' 1 ') = 1",
	"number('+1') = 1",
	"number('1_0') = 10",
	"number('١') = 1",
	"../ls2 > 5",
	"../ls2 = 10",
	"../i > '1_0'",
	"../i < '١٠'",
	"../ls3 > 5",
	"../ls3 = 10",
	"string-length(../ws) = 5",
	"normalize-space('a\tb') = 'a b'",
	"starts-with(../i, 5)",
	"boolean(../absent)",
	"not(../absent)",
	"../absent = ''",
	"../absent != ''",
	"count(../sub[k = current()/../s]) = 0",
	"../sub[k = 'x'][1]/k = 'x'",
	"count(../sub[2]) = 1",
	"count(../sub[0.5]) = 0",
	"count(../sub[-1]) = 1",
	"count(../sub[1.9]) = 1",
	"../sub[last()]/k = 'y'",
	"count(../sub[position() > 1]) = 1",
	"count(following-sibling::*) > 0",
	"count(preceding-sibling::*) > 0",
	". = ''",
	"count(.) = 1",
	"local-name() = ''",
	"count(/xp:top) = 1",
	"/xp:top/xp:r/xp:s = 'abc'",
	"../../r/s = 'abc'",
	"count(../../r) = 1",
	"count(../..) = 1",
	"bit-is-set(../bt, 'b4')",
	"derived-from(../t, 'xp:base')",
	"derived-from(../s, 'xp:base')",
	"../c/v = ../np/v",
	"count(../np) = 1",
	"../np",
	"not(../np)",
	"count(../np/*) = 1",
	"../i = ../ll",
	"../ll = ../i10",
	"../ll >= ../ll",
	"sum(../ll) div count(../ll) = 5.5",
	"count(../ll[. = 10]) = 1",
	"../ll[. = 10] = ../i10",
	"../u1 = '9007199254740993'",
	"../u1 + 0 = 9007199254740992",
	"string(../b) = 'true'",
	"../b and true()",
	"../bf",
	"../bf = 'false'",
	"boolean(../bf)",
	"../bf = false()",
	"(../bf or ../s) = 'abc'",
	"(../i and ../s) = 'abc'",
	"(../absent or ../s) = 'abc'",
}

func xpathDiffModule(cases []string) string {
	var b strings.Builder
	b.WriteString(`module t-zz {
  yang-version 1.1;
  namespace "urn:t:t-zz";
  prefix xp;
  identity base;
  identity eth { base base; }
  identity fast { base eth; }
  container top {
    list r {
      key id;
      leaf id { type uint8; }
      leaf s { type string; }
      leaf s2 { type string; }
      leaf a { type string; }
      leaf ws { type string; }
      leaf ls { type string; }
      leaf e { type enumeration { enum up; enum down; } }
      leaf b { type boolean; }
      leaf i { type int32; }
      leaf d { type decimal64 { fraction-digits 1; } }
      leaf u1 { type uint64; }
      leaf u2 { type uint64; }
      leaf bt { type bits { bit b1; bit b2; bit b3; } }
      leaf t { type identityref { base base; } }
      leaf lr { type leafref { path "../s"; } }
      leaf-list ll { type int32; }
      leaf i10 { type int32; }
      leaf d10 { type decimal64 { fraction-digits 2; } }
      leaf dflt { type string; default "x"; }
      leaf ls2 { type string; }
      leaf ls3 { type string; }
      leaf absent { type string; }
      leaf bf { type boolean; }
      container np { leaf v { type string; default "d"; } }
      leaf-list ll2 { type string; }
      container c { leaf v { type string; } }
      list sub { key k; leaf k { type string; } }
`)
	for i, c := range cases {
		q := `"`
		if strings.Contains(c, `"`) {
			q = "'"
		}
		fmt.Fprintf(&b, "      leaf w%d { when %s%s%s; type empty; }\n", i, q, c, q)
	}
	b.WriteString("    }\n  }\n}\n")
	return b.String()
}

func xpathDiffRecord() map[string]interface{} {
	return map[string]interface{}{
		"id": 1.0, "i10": 10.0, "d10": "10.5", "ls2": "1_0", "ls3": "١٠", "bf": false, "s": "abc", "s2": "abd", "a": "x", "ws": " a b ", "ls": "01", "e": "up", "b": true, "i": 5.0, "d": "10.0",
		"u1": "9007199254740993", "u2": "9007199254740992", "bt": "b2 b1",
		"t": "t-zz:fast", "lr": "abc", "ll": []interface{}{1.0, 10.0}, "ll2": []interface{}{"y", "x"},
		"c":   map[string]interface{}{"v": "q"},
		"sub": []interface{}{map[string]interface{}{"k": "x"}, map[string]interface{}{"k": "y"}},
	}
}

// xpathRaiseCases are when expressions yangson may raise on, which makes
// it reject every instance, whether the leaf is there or not, as it
// evaluates the when of an absent node too. Each is tested in a module of
// its own: over a record gottp must leave such a when unknown.
var xpathRaiseCases = []string{
	"ceiling(1 div 0) = 1",
	"not(ceiling(1 div 0) = 1)",
	"string(ceiling(1 div 0)) = 'Infinity'",
	"floor(0 div 0) = 1",
	"not(floor(0 div 0) = 1)",
	"string(round(1 div 0)) = 'Infinity'",
	"re-match('a', '[')",
	"not(re-match('a', '['))",
	"count(../ll[1 div 0]) = 0",
	"count(../ll[0 div 0]) = 0",
	"count(../ll[-1 div 0]) = 0",
	"not(count('a') = 1)",
	"true() < 'x'",
	"not(true() < 'x')",
	"../s < 'b'",
	"../s < 1",
	"../b < 2",
	"../ll < 'x'",
	"../s < ../a",
	"'a' < 'b'",
	"1 < 'b'",
	"number('1e400') > 0",
	"substring('abc', 1 div 0) = ''",
	"substring('abc', 1, 0 div 0) = ''",
	"string-length(1 div 0) = 8",
	"enum-value(../s) = 0",
	"not(enum-value(../s) = 0)",
	"bit-is-set(../s, 'x')",
	"not(bit-is-set(../s, 'x'))",
	"derived-from(../s, 'xp:base')",
	"derived-from(../t, 'nope:x')",
	"not(derived-from(../t, 'nope:x'))",
	"deref(../s)",
	"not(deref(../s))",
	"round(1 div 0) = 1 div 0",
	"translate('a', 1 div 0, 'b') = 'a'",
	"(1 div 0) mod 2 = 0",
	"not((1 div 0) mod 2 = 0)",
	"sum(../s) = 0",
	"not(sum(../s) = 0)",
	"string(number(../t)) = 'NaN'",
}

func xpathDiffDoc(r map[string]interface{}) interface{} {
	return map[string]interface{}{"t-zz:top": map[string]interface{}{"r": []interface{}{r}}}
}

// xpathDiffRecordVerdicts evaluates each case of the module over the record
// as a yang= group does.
func xpathDiffRecordVerdicts(t *testing.T, cases []string) []tri {
	t.Helper()
	v := newTestValidator(t, "t-zz", xpathDiffModule(cases))
	entry, err := v.moduleSet.FindSchemaByPath("t-zz:top/r")
	if err != nil {
		t.Fatal(err)
	}
	info := v.info(entry)
	w := &walker{v: v, res: &ValidationResult{}}
	node := &xnode{value: xpathDiffRecord(), entry: entry}
	got := make([]tri, len(cases))
	for i := range cases {
		name := fmt.Sprintf("w%d", i)
		got[i] = w.condState(info.conds[name], name, entry.Dir[name], node, scope{item: -1})
	}
	return got
}

// xpathDiffDocs is the record without a when leaf, then with each case's.
func xpathDiffDocs(cases []string) []interface{} {
	docs := []interface{}{xpathDiffDoc(xpathDiffRecord())}
	for i := range cases {
		r := xpathDiffRecord()
		r[fmt.Sprintf("w%d", i)] = []interface{}{nil}
		docs = append(docs, xpathDiffDoc(r))
	}
	return docs
}

func xpathDiffDir(t *testing.T, cases []string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "t-zz.yang"), []byte(xpathDiffModule(cases)), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestXPathDifferential(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	got := xpathDiffRecordVerdicts(t, xpathDiffCases)
	lines := runYangson(t, py, xpathDiffDir(t, xpathDiffCases), "t-zz", xpathDiffDocs(xpathDiffCases))
	if lines[0] != "valid" {
		t.Fatalf("yangson rejects the record without a when leaf: %s", lines[0])
	}
	for i, c := range xpathDiffCases {
		ys := lines[i+1]
		if xpathYangsonDepartures[c] {
			if got[i] == triUnknown || (ys == "valid") == (got[i] == triTrue) {
				t.Errorf("when %q over a record: gottp %v, yangson %s, but it is listed as a departure", c, got[i], ys)
			}
			continue
		}
		if got[i] != triUnknown && (ys == "valid") != (got[i] == triTrue) {
			t.Errorf("when %q over a record: gottp %v, yangson %s", c, got[i], ys)
		}
	}
}

func TestXPathDifferentialRaise(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	for _, c := range xpathRaiseCases {
		cases := []string{c}
		got := xpathDiffRecordVerdicts(t, cases)[0]
		lines := runYangson(t, py, xpathDiffDir(t, cases), "t-zz", xpathDiffDocs(cases))
		switch {
		case lines[0] != "valid":
			if got != triUnknown {
				t.Errorf("when %q over a record: gottp %v, yangson rejects every instance: %s", c, got, lines[0])
			}
		case got != triUnknown && (lines[1] == "valid") != (got == triTrue):
			t.Errorf("when %q over a record: gottp %v, yangson %s", c, got, lines[1])
		}
		checkYangsonPort(t, py, cases, lines)
	}
}

func TestXPathDifferentialYangson(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	docs := xpathDiffDocs(xpathDiffCases)
	lines := runYangson(t, py, xpathDiffDir(t, xpathDiffCases), "t-zz", docs)
	checkYangsonPort(t, py, xpathDiffCases, lines)
}

// checkYangsonPort checks validate_yangson's verdicts on xpathDiffDocs(cases)
// against yangson's (lines): the same validity, or gottp can't decide.
func checkYangsonPort(t *testing.T, py string, cases []string, lines []string) {
	t.Helper()
	dir := xpathDiffDir(t, cases)
	lib := `{"ietf-yang-library:modules-state": {"module-set-id": "t", "module": [{"name": "t-zz", "revision": "", "namespace": "urn:t:t-zz", "conformance-type": "implement"}]}}`
	m, err := LoadYangsonModel(osFS{}, lib, dir)
	if err != nil {
		t.Fatal(err)
	}
	for i, d := range xpathDiffDocs(cases) {
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := ysRun(t, m, ysTestCase{data: string(b)})
		what := "without a when leaf"
		if i > 0 {
			what = fmt.Sprintf("with when %q", cases[i-1])
		}
		if strings.Contains(got, "gottp can't decide") {
			t.Logf("%s: gottp can't decide (yangson %s)", what, lines[i])
			continue
		}
		if (got == "valid") != (lines[i] == "valid") {
			t.Errorf("validate_yangson %s: gottp %s, yangson %s", what, got, lines[i])
		}
	}
}

// pyFloatStrCorpus is numbers whose string yangson's _eval_string makes:
// TestPyFloatStrOracle checks pyFloatStr against it, and toString (over a
// record) where it claims to know the string.
func pyFloatStrCorpus() []float64 {
	fs := []float64{
		0, math.Copysign(0, -1), 1, -1, 0.5, -0.5, 1.5, -2.5, 0.1, 0.2, 0.30000000000000004,
		1.0 / 3, 2.0 / 3, -2.0 / 3, 0.0001, -0.0001, 0.00012345, 0.00001, -0.00001, 1.5e-7,
		1e-300, 5e-324, -5e-324, 100.5, 4.35, 123456789.123, 1e15, 1e16, 1e17, 1e18, 1e19,
		1e21, 1e22, -1e22, 1e100, math.MaxFloat64, -math.MaxFloat64, 9007199254740993,
		12345678901234567890, 1<<53 + 2, 0.1 + 0.7, 1e15 + 0.3, 999999999999999.9,
		99999999999999.99, math.Inf(1), math.Inf(-1), math.NaN(),
	}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 3000; i++ {
		f := math.Ldexp(r.Float64(), r.Intn(140)-70)
		if r.Intn(2) == 0 {
			f = -f
		}
		switch r.Intn(4) {
		case 0:
			f = math.Round(f)
		case 1:
			f = math.Round(f*1000) / 1000
		}
		fs = append(fs, f)
	}
	return fs
}

func TestPyFloatStrOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	fs := pyFloatStrCorpus()
	var in strings.Builder
	for _, f := range fs {
		in.WriteString(strconv.FormatFloat(f, 'x', -1, 64))
		in.WriteByte('\n')
	}
	script := `
import sys
from yangson.xpathast import Expr
class V:
    def __init__(self, v): self.v = v
    def _eval(self, xctx): return self.v
for line in sys.stdin:
    print(Expr._eval_string(V(float.fromhex(line.strip())), None))
`
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = strings.NewReader(in.String())
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	want := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(want) != len(fs) {
		t.Fatalf("python gave %d strings for %d numbers", len(want), len(fs))
	}
	for i, f := range fs {
		if got := pyFloatStr(f); got != want[i] {
			t.Errorf("pyFloatStr(%v): got %q, yangson %q", f, got, want[i])
		}
		if got, ok := toString(numVal(f)); ok && got != want[i] {
			t.Errorf("toString(%v) over a record: got %q, yangson %q", f, got, want[i])
		}
	}
}

// pyFloatStr writes yangson's string of a float without Python at hand.
func TestPyFloatStr(t *testing.T) {
	for f, want := range map[float64]string{
		math.Copysign(0, -1): "0", 0: "0", -2: "-2", 1e21: "1000000000000000000000",
		0.5: "0.5", 0.00001: "1e-05", math.Inf(1): "Infinity", math.Inf(-1): "-Infinity",
	} {
		if got := pyFloatStr(f); got != want {
			t.Errorf("pyFloatStr(%v) = %q, want %q", f, got, want)
		}
	}
	if got := pyFloatStr(math.NaN()); got != "NaN" {
		t.Errorf("pyFloatStr(NaN) = %q", got)
	}
}
