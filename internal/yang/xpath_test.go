package yang

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// xpathCases are when expressions on a leaf of a record of t-xp:top/r
// (xpathRecord), and what gottp evaluates them to. TestWhenXPathOracle
// checks the true and false ones against yangson.
var xpathCases = []struct {
	expr string
	want tri
}{
	{"../s = 'abc'", triTrue},
	{"../s = 'x'", triFalse},
	{"../s != 'x'", triTrue},
	{`../s = "abc"`, triTrue},
	{"(../s = 'abc')", triTrue},
	{"../xp:s = 'abc'", triTrue},
	{"../e = 'up'", triTrue},
	{"../e = 'down'", triFalse},
	{"../b = 'true'", triTrue},
	{"../i > 3", triTrue},
	{"../i = 5", triTrue},
	{"../i < 5", triFalse},
	{"../i >= '5'", triTrue},
	{"number(../i) = 5", triTrue},
	{"derived-from(../t, 'xp:eth')", triTrue},
	{"derived-from(../t, 'eth')", triTrue},
	{"derived-from(../t, 'xp:fast')", triFalse},
	{"derived-from-or-self(../t, 'xp:fast')", triTrue},
	{"derived-from(../t, 'xp:other')", triFalse},
	{"derived-from(../c, 'xp:eth')", triUnknown},
	{"count(../ll) = 2", triTrue},
	{"../ll = 'b'", triTrue},
	{"../ll = 'c'", triFalse},
	{"boolean(../ll)", triTrue},
	{"../c/v = 'q'", triTrue},
	{"../c", triTrue},
	{"count(../sub) = 2", triTrue},
	{"../sub/k = 'y'", triTrue},
	{"../sub/k = 'z'", triFalse},
	{"../s = ../c/v", triFalse},
	{"../c/v != ../s", triTrue},
	{"contains(../s, 'b')", triTrue},
	{"starts-with(../s, 'b')", triFalse},
	{"string-length(../s) = 3", triTrue},
	{"current()/../s = 'abc'", triTrue},
	{"true()", triTrue},
	{"false()", triFalse},
	{"../s = 'abc' or ../d = 1.5", triTrue},
	{"../s = 'x' and ../d = 1.5", triFalse},

	// Comparisons where XPath 1.0 and yangson agree.
	{"../i = 5.0", triTrue},
	{"../i != 5", triFalse},
	{"../i > '4'", triTrue},
	{"../i > ../ns", triTrue},
	{"../s = 1", triFalse},
	{"../s != 1", triTrue},
	{"../ns = '1'", triTrue},
	{"../ns > 0", triTrue},
	{"../ns < 1", triFalse},
	{"number(../ns) = 1", triTrue},
	{"../s = ../ns", triFalse},
	{"../ll != 'a'", triTrue},
	{"1 = 1", triTrue},
	{"'a' = 'a'", triTrue},
	{"'a' != 'a'", triFalse},
	{"true() = true()", triTrue},
	{"1 < 2", triTrue},
	{"true() > 0", triTrue},
	{"string(0.5) = '0.5'", triTrue},
	{"string(1) = '1'", triTrue},
	{"count(.) = 1", triTrue},
	{"boolean(.)", triTrue},

	// Unknown: the JSON value is not the canonical string, the record
	// doesn't hold the node (which may still exist, or have a default), the
	// path leaves the record or names no schema node, or the expression is
	// outside the subset.
	{"../p", triUnknown},
	{"not(../p)", triUnknown},
	{"../absent-leaf = 'x'", triUnknown},
	{"not(../absent-leaf)", triUnknown},
	{"count(../absent-leaf) = 0", triUnknown},
	{"../d = 1.5", triUnknown},
	{"../t = 'xp:fast'", triUnknown},
	{"../u = 'z'", triUnknown},
	{"../dflt = 'x'", triUnknown},
	{"../np/v = 'x'", triUnknown},
	{"../s = 'x' or ../d = 1.5", triUnknown},
	{"not(../d = 1.5)", triUnknown},
	{"../nosuch = 'x'", triUnknown},
	{"../../x = 'y'", triUnknown},
	{"/xp:top/xp:r", triUnknown},
	{"../sub[k = 'x']", triUnknown},
	{"../i + 1 = 6", triUnknown},
	{"../s | ../e", triUnknown},
	{"re-match(../s, 'a.*')", triUnknown},
	{"../*", triUnknown},
	{"parent::*/s = 'abc'", triUnknown},

	// Unknown: XPath 1.0 and yangson disagree. yangson compares a
	// node-set with a boolean or number node by node, a string never
	// equals a number, strings convert as Python's float() does, and its
	// dummy node's string is not "".
	{"../b = true()", triUnknown},
	{"../b != true()", triUnknown},
	{"../bf = false()", triUnknown},
	{"../s = true()", triUnknown},
	{"../absent-leaf = false()", triUnknown},
	{"../b = 1", triUnknown},
	{"../ns = 1", triUnknown},
	{"../ns != 1", triUnknown},
	{"../u3 = 3", triUnknown},
	{`"0.5" = .5`, triUnknown},
	{"'1' = 1.0", triUnknown},
	{`"3" = 3`, triUnknown},
	{"true() = 2", triUnknown},
	{"'10' < '9'", triUnknown},
	{"../inf > 1", triUnknown},
	{"../inf = 1", triUnknown},
	{"number('Infinity') > 1", triUnknown},
	{"number(../inf) > 1", triUnknown},
	{"../b > 0", triUnknown},
	{"not(number('x'))", triUnknown},
	{"string(0.00001) = '0.00001'", triUnknown},
	{". = ''", triUnknown},
	{". != ''", triUnknown},
	{"string(.) = ''", triUnknown},
}

func xpathModule() string {
	var b strings.Builder
	b.WriteString(`module t-xp {
  yang-version 1.1;
  namespace "urn:t:t-xp";
  prefix xp;
  identity base;
  identity eth { base base; }
  identity fast { base eth; }
  identity other { base base; }
  container top {
    list r {
      key id;
      leaf id { type uint8; }
      leaf s { type string; }
      leaf absent-leaf { type string; }
      leaf e { type enumeration { enum up; enum down; } }
      leaf b { type boolean; }
      leaf bf { type boolean; }
      leaf ns { type string; }
      leaf inf { type string; }
      leaf u3 { type union { type uint8; type string; } }
      leaf i { type int32; }
      leaf d { type decimal64 { fraction-digits 2; } }
      leaf t { type identityref { base base; } }
      leaf dflt { type string; default "x"; }
      leaf-list ll { type string; }
      container c { leaf v { type string; } }
      container np { leaf v { type string; } }
      container p { presence "p"; leaf v { type string; } }
      list sub { key k; leaf k { type string; } }
      leaf u { type union { type string; type uint8; } }
`)
	for i, c := range xpathCases {
		q := `"`
		if strings.Contains(c.expr, `"`) {
			q = "'"
		}
		fmt.Fprintf(&b, "      leaf w%d { when %s%s%s; type empty; }\n", i, q, c.expr, q)
	}
	b.WriteString("    }\n  }\n}\n")
	return b.String()
}

func xpathRecord() map[string]interface{} {
	return map[string]interface{}{
		"id": 1.0, "s": "abc", "e": "up", "b": true, "i": 5.0, "d": "1.50",
		"t": "t-xp:fast", "ll": []interface{}{"a", "b"},
		"c":   map[string]interface{}{"v": "q"},
		"sub": []interface{}{map[string]interface{}{"k": "x"}, map[string]interface{}{"k": "y"}},
		"u":   "z", "bf": false, "ns": "1", "inf": "Infinity", "u3": "3",
	}
}

func TestWhenXPath(t *testing.T) {
	v := newTestValidator(t, "t-xp", xpathModule())
	entry, err := v.moduleSet.FindSchemaByPath("t-xp:top/r")
	if err != nil {
		t.Fatal(err)
	}
	info := v.info(entry)
	w := &walker{v: v, res: &ValidationResult{}}
	node := &xnode{value: xpathRecord(), entry: entry}
	for i, c := range xpathCases {
		name := fmt.Sprintf("w%d", i)
		got := w.condState(info.conds[name], name, entry.Dir[name], node, scope{item: -1})
		if got != c.want {
			t.Errorf("%s: got %v, want %v", c.expr, got, c.want)
		}
	}
}

// The true and false cases agree with yangson: a leaf present under a
// false when is invalid.
func TestWhenXPathOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "t-xp.yang"), []byte(xpathModule()), 0o644); err != nil {
		t.Fatal(err)
	}
	var docs []interface{}
	var idx []int
	for i, c := range xpathCases {
		if c.want == triUnknown {
			continue
		}
		r := xpathRecord()
		r[fmt.Sprintf("w%d", i)] = []interface{}{nil}
		docs = append(docs, map[string]interface{}{"t-xp:top": map[string]interface{}{"r": []interface{}{r}}})
		idx = append(idx, i)
	}
	lines := runYangson(t, py, dir, "t-xp", docs)
	for j, i := range idx {
		c := xpathCases[i]
		if yv := lines[j] == "valid"; yv != (c.want == triTrue) {
			t.Errorf("%s: yangson says %s, gottp %v", c.expr, lines[j], c.want)
		}
	}
}

// runYangson runs the oracle on docs against module in dir, returning its
// verdicts.
func runYangson(t *testing.T, py, dir, module string, docs []interface{}) []string {
	t.Helper()
	in, err := json.Marshal(docs)
	if err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs(filepath.Join("testdata", "yangson_oracle.py"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(py, "-I", script, dir, module)
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("yangson oracle: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(docs) {
		t.Fatalf("yangson gave %d verdicts for %d documents:\n%s", len(lines), len(docs), out)
	}
	return lines
}

func TestParseXPathSubset(t *testing.T) {
	for _, s := range []string{
		"../a = 'x'", "not(../a)", "count(../a/b) > 1 and ../c != 'y'",
		"derived-from-or-self(../type, 'ianaift:ethernetCsmacd')", "current()/../a",
		"../oc-if:config/oc-if:type = 'x'", "../a-b.c = 1.5",
	} {
		if _, err := parseXPath(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{
		"/a", "../a[1]", "../a | ../b", "../a + 1", "-1", "../*", "../@a", "$v",
		"child::a", "text()", "../a = ", "(../a", "'x", "re-match(../a, 'x')", "count()",
		"../a//b", "!../a", "",
	} {
		if _, err := parseXPath(s); err == nil {
			t.Errorf("%q: parsed, want unsupported", s)
		}
	}
}

func TestParseFeatureExpr(t *testing.T) {
	fs := map[string]bool{"t-cluster:f": true}
	v := clusterValidator(t)
	entry, err := v.moduleSet.FindSchemaByPath("t-cluster:top/item")
	if err != nil {
		t.Fatal(err)
	}
	node := entry.Node
	for expr, want := range map[string]tri{
		"f": triTrue, "tc:f": triTrue, "not f": triFalse, "f and not f": triFalse,
		"f or nope": triTrue, "(not f) or (f)": triTrue, "nope": triFalse, "zz:f": triUnknown,
	} {
		e, err := parseFeatureExpr(expr)
		if err != nil {
			t.Errorf("%q: %v", expr, err)
			continue
		}
		if got := e.eval(node, fs); got != want {
			t.Errorf("%q: got %v, want %v", expr, got, want)
		}
	}
	for _, bad := range []string{"", "f and", "(f", "not", "f f"} {
		if _, err := parseFeatureExpr(bad); err == nil {
			t.Errorf("%q: parsed", bad)
		}
	}
}

const siblingWhenModule = `module t-sib {
  yang-version 1.1;
  namespace "urn:t:t-sib";
  prefix s;
  container top {
    list l {
      key k;
      leaf k { type string; }
      leaf x { when "count(../../l) > 0"; type string; }
      leaf y { when "../../l/k = 'k5'"; type string; }
      leaf z { when "../k = 'k1'"; type string; mandatory true; }
    }
  }
}`

func siblingRecord(n int) map[string]interface{} {
	l := make([]interface{}, n)
	for i := range l {
		e := map[string]interface{}{"k": fmt.Sprintf("k%d", i), "x": "a", "y": "b"}
		if i == 1 {
			e["z"] = "c" // required where k is k1
		}
		l[i] = e
	}
	return map[string]interface{}{"l": l}
}

// A when that reaches the sibling entries of a long list is unknown, so
// validation stays linear: beyond maxWhenNodes nodes, a path is unknown.
// Short lists are evaluated as usual.
func TestWhenSiblingListCap(t *testing.T) {
	v := newTestValidator(t, "t-sib", siblingWhenModule)
	assertValid(t, v.Validate(siblingRecord(maxWhenNodes+1), "t-sib:top", "g"))
	// k5 is among the first entries: y is allowed in every entry. With
	// fewer than 6 entries y's when is false.
	assertValid(t, v.Validate(siblingRecord(10), "t-sib:top", "g"))
	res := v.Validate(siblingRecord(3), "t-sib:top", "g")
	if len(res.Errors) != 3 || !strings.Contains(res.Errors[0].Message, "'y'") {
		t.Errorf("3 entries: want y not allowed in each, got %q", describe(res.Errors))
	}
}

// BenchmarkWhenSiblingList validates a list of 8000 entries, each with
// whens that reach every entry of the list.
func BenchmarkWhenSiblingList(b *testing.B) {
	v := newTestValidator(b, "t-sib", siblingWhenModule)
	rec := siblingRecord(8000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if res := v.Validate(rec, "t-sib:top", "g"); !res.Valid {
			b.Fatal(describe(res.Errors))
		}
	}
}
