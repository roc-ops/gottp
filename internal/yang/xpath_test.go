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
	{"derived-from(../c, 'xp:eth')", triFalse},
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

	// yangson's "or" and "and" give the deciding operand's value: known
	// only as a truth value unless that operand is a boolean.
	{"(../s or ../u) = true()", triUnknown},
	{"(../s and ../u) = true()", triUnknown},
	{"(../s or ../u) + 1 = 2", triUnknown},
	{"string(../s or ../u) = 'true'", triUnknown},
	{"concat(../s or ../u, '') = 'true'", triUnknown},
	{"-(../s or ../u) = -1", triUnknown},
	{"count(../ll[../s or 1]) = 2", triTrue},
	{"count(../ll[false() or 1]) = 1", triUnknown},
	{"(../s or ../u)", triTrue},
	{"boolean(../s or ../u)", triTrue},
	{"not(../s and ../u)", triFalse},
	{"(false() or true()) = true()", triTrue},
	{"(../s = 'abc' or ../u) = true()", triTrue},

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
	{"../d = 1.5", triTrue},
	// An identityref compared with a prefixed literal compares the
	// identities (#634 G3), where yangson compares the strings
	// "t-xp:fast" and "xp:fast".
	{"../t = 'xp:fast'", triTrue},
	{"../t != 'xp:fast'", triFalse},
	{"../t = 'xp:eth'", triFalse},
	{"../t = 'zz:fast'", triUnknown},
	{"../u = 'z'", triUnknown},
	{"../dflt = 'x'", triUnknown},
	{"../np/v = 'x'", triUnknown},
	{"../s = 'x' or ../d = 1.5", triTrue},
	{"not(../d = 1.5)", triFalse},
	{"../nosuch = 'x'", triUnknown},
	{"../../x = 'y'", triUnknown},
	{"/xp:top/xp:r", triUnknown},
	{"../sub[k = 'x']", triTrue},
	{"../i + 1 = 6", triTrue},
	{"../s | ../e", triTrue},
	{"re-match(../s, 'a.*')", triTrue},
	{"../*", triUnknown},
	{"parent::*/s = 'abc'", triTrue},

	// #359: decided where XPath 1.0 and yangson agree, unknown where not.
	{"../i * 2 = 10", triTrue},
	{"../i div 2 = 2.5", triTrue},
	{"../i mod 3 = 2", triTrue},
	{"-../i = -5", triTrue},
	{"../i div 0 > 1000", triTrue},
	{"(0 - 5) mod 3 = -2", triUnknown},
	{"5 mod -3 = 2", triUnknown},
	{"number(../s) + 1 = 1", triFalse},
	{"../sub[k = 'x']/k = 'x'", triTrue},
	{"../sub[2]/k = 'y'", triUnknown},
	{"../sub[k = current()/../s]", triFalse},
	{"count(../sub[k != 'x']) = 1", triTrue},
	{"../ll[. = 'b']", triTrue},
	{"count(../s | ../e) = 2", triTrue},
	{"count(../s | ../s) = 1", triTrue},
	{"count(../*) > 3", triUnknown},
	{"count(ancestor::*) = 1", triUnknown},
	{"../sub[1]/following-sibling::xp:sub/xp:k = 'y'", triUnknown},
	{"count(../sub[2]/preceding-sibling::xp:sub) = 1", triUnknown},
	{"count(descendant-or-self::node()) = 1", triUnknown},
	{"self::node()", triTrue},
	{"count(../c/descendant::*) = 1", triUnknown},
	{"parent::*/xp:s = 'abc'", triTrue},
	{"concat(../s, 'd') = 'abcd'", triTrue},
	{"substring(../s, 2) = 'bc'", triTrue},
	{"substring(../s, 0, 2) = 'a'", triTrue},
	{"substring(../s, -3, 2) = 'a'", triUnknown},
	{"substring(../s, 1.5, 2.5) = 'bc'", triTrue},
	{"substring-before(../s, 'b') = 'a'", triTrue},
	{"substring-after(../s, 'b') = 'c'", triTrue},
	{"translate(../s, 'ab', 'A') = 'Ac'", triTrue},
	{"translate('aa', 'aa', 'bc') = 'cc'", triUnknown},
	{"normalize-space('  a  b ') = 'a b'", triTrue},
	{"sum(../i) = 5", triTrue},
	{"floor(1.5) = 1", triTrue},
	{"ceiling(1.2) = 2", triTrue},
	{"round(2.5) = 3", triTrue},
	{"round(-2.5) = -2", triTrue},
	{"number('1e3') = 1000", triUnknown},
	{"boolean(number('x'))", triFalse},
	{"local-name(../c) = 'c'", triTrue},
	{"name(../c) = 'c'", triUnknown},
	{"enum-value(../e) = 0", triTrue},
	{"enum-value(../s) = 1", triFalse},
	{"bit-is-set(../s, 'b')", triUnknown},
	{"re-match(../s, '[a-c]+')", triTrue},
	{"re-match(../s, 'b')", triFalse},
	{"derived-from(../s, 'xp:base')", triFalse},
	{"../d > 1.4", triTrue},
	{"string(../d) = '1.5'", triTrue},
	{"../ll = ../sub/k", triFalse},
	{"(../s or ../i) = 'abc'", triUnknown},
	{"position() = 1", triTrue},
	{"last() = 1", triTrue},
	{"/xp:top", triUnknown},
	{"//xp:s", triUnknown},
	{"count(../sub/k[. = 'x']) = 1", triTrue},
	{"../sub[k = 'x'] and ../sub[k = 'y']", triTrue},
	{"string(../sub/k) = 'x'", triTrue},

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

// xpathYangsonDepartures are the cases gottp decides otherwise than
// yangson on purpose: an identityref compared with a prefixed literal
// (#634 G3, see xctx.identityCompare).
var xpathYangsonDepartures = map[string]bool{
	"../t = 'xp:fast'":  true,
	"../t != 'xp:fast'": true,
}

// The true and false cases agree with yangson, except the departures: a
// leaf present under a false when is invalid.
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
		if xpathYangsonDepartures[c.expr] {
			if yv := lines[j] == "valid"; yv == (c.want == triTrue) {
				t.Errorf("%s: yangson says %s, as gottp does, but it is listed as a departure", c.expr, lines[j])
			}
			continue
		}
		if yv := lines[j] == "valid"; yv != (c.want == triTrue) {
			t.Errorf("%s: yangson says %s, gottp %v", c.expr, lines[j], c.want)
		}
	}
}

// runYangson runs the oracle on docs against module in dir, returning its
// verdicts.
func runYangson(t *testing.T, py, dir, module string, docs []interface{}) []string {
	t.Helper()
	return runYangsonFeatures(t, py, dir, module, "", docs)
}

// runYangsonFeatures is runYangson with the module implementing features
// (comma-separated).
func runYangsonFeatures(t *testing.T, py, dir, module, features string, docs []interface{}) []string {
	t.Helper()
	in, err := json.Marshal(docs)
	if err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs(filepath.Join("testdata", "yangson_oracle.py"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(py, "-I", script, dir, module, features)
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("yangson oracle: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(docs) {
		t.Fatalf("yangson gave %d verdicts for %d documents:\n%s", len(lines), len(docs), out)
	}
	for i, l := range lines {
		if yangsonTimedOut(l) {
			// No verdict, never an agreement.
			t.Errorf("document %d: no yangson verdict: %s", i, l)
		}
	}
	return lines
}

// xpathParseCases are expressions and whether yangson's XPathParser
// parses them (as a when's argument); gottp's parser, a port of it, must
// agree (TestParseXPathOracle checks the verdicts against yangson).
var xpathParseCases = []struct {
	expr string
	ok   bool
}{
	{"../a = 'x'", true}, {"not(../a)", true}, {"count(../a/b) > 1 and ../c != 'y'", true},
	{"derived-from-or-self(../type, 'ianaift:ethernetCsmacd')", true}, {"current()/../a", true},
	{"../ys:config/ys:type = 'x'", true}, {"../a-b.c = 1.5", true},
	{"/a", true}, {"../a[1]", true}, {"a and", false}, {"../a//b", true}, {"count(*)", true},
	{"x div 2", true}, {"3 mod 2", true}, {"-1", true}, {"--1", true}, {"current()//a", true},
	{"ys:top", true}, {"child::a", true}, {"attribute::a", true}, {"following::a", false},
	{"node()", true}, {"text()", false}, {"f(1)", false}, {"local_name(.)", true},
	{"concat(1)", false}, {"string( )", true}, {"ys:b", true}, {"ys: b", false}, {"ys :b", false},
	{"1.", false}, {"..5", false}, {"a[1][2]/b", true}, {"(a)[1]/b", true}, {"a|b|c", true},
	{"a!=b", true}, {"a! =b", false}, {"$x", false}, {"@a", false}, {"a=", false},
	{"1 or2", true}, {"a or b", true}, {"../a | ../b", true}, {"../a + 1", true}, {"../*", true},
	{"re-match(../a, 'x')", true}, {"count()", false}, {"!../a", false}, {"", false}, {"'x", false},
	{"(../a", false}, {"../@a", false}, {"substring('abc', 1, 2)", true}, {"translate('a', 'b')", false},
	{"translate('a', 'b', 'c')", true}, {"concat('a', 'b', 'c')", true}, {"ancestor-or-self::*", true},
	{"preceding-sibling::x[1]", true}, {"self::node()", true}, {"position() = last()", true},
	{"enum-value(.) = 1", true}, {"bit-is-set(., 'x')", true}, {"deref(.)/../a", true},
	{"id('x')", false}, {"lang('en')", false}, {"sum(../a) div count(../a)", true},
	{"name()", true}, {"floor(1.5) + ceiling(1.5) + round(1.5)", true}, {"normalize-space()", true},
	{"boolean(.) and true() or false()", true}, {"number() = 1", true}, {"string-length() > 0", true},
	{"/", true}, {"//a", true}, {"a /b", true}, {"a/ b", true}, {"1+-1", true}, {"a[b = 'c'][2]", true},
}

func TestParseXPath(t *testing.T) {
	for _, c := range xpathParseCases {
		_, err := parseXPath(c.expr)
		if (err == nil) != c.ok {
			t.Errorf("%q: parse error %v, want ok %v", c.expr, err, c.ok)
		}
	}
}

func TestParseXPathOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	var exprs []string
	for _, c := range xpathParseCases {
		exprs = append(exprs, c.expr)
	}
	in, _ := json.Marshal(exprs)
	cmd := exec.Command(py, "-I", filepath.Join("testdata", "xpath_parse_oracle.py"))
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(exprs) {
		t.Fatalf("yangson gave %d verdicts for %d expressions:\n%s", len(lines), len(exprs), out)
	}
	for i, c := range xpathParseCases {
		if (lines[i] == "ok") != c.ok {
			t.Errorf("%q: yangson says %s, the case %v", c.expr, lines[i], c.ok)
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

// #631 G3: a when comparing an identityref with a literal written with the
// importing module's prefix ('ift:eth'), as OpenConfig's augments do.
// yangson compares strings, so the when is never true; with RFC7950 the
// identities are compared.
func TestYangsonIdentityrefWhen(t *testing.T) {
	dir := gapDir(t, map[string]string{
		"ids.yang": `module ids {
  yang-version 1.1; namespace "urn:example:ids"; prefix ift;
  identity iftype; identity eth { base iftype; } identity lo { base iftype; }
}`,
		"m.yang": `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  import ids { prefix ift; }
  container top {
    leaf type { type identityref { base ift:iftype; } }
    container eth { when "../type = 'ift:eth'"; leaf speed { type uint32; } }
    container noeth { when "../type != 'ift:eth'"; leaf x { type string; } }
    container named { when "../type = 'ids:eth'"; leaf x { type string; } }
  }
}`,
	})
	eth := `{"m:top": {"type": "ids:eth", "eth": {"speed": 10}}}`
	lo := `{"m:top": {"type": "ids:lo", "eth": {"speed": 10}}}`
	// yangson's verdicts (validate_yangson keeps them).
	for _, c := range []struct{ doc, want string }{
		{eth, "yangson.exceptions.SchemaError: {/m:top} member-not-allowed: eth"},
		{lo, "yangson.exceptions.SchemaError: {/m:top} member-not-allowed: eth"},
	} {
		if got := gapValidate(t, dir, c.doc, YangsonOptions{}); got != c.want {
			t.Errorf("yangson %s: got %s, want %s", c.doc, got, c.want)
		}
	}
	for _, c := range []struct{ doc, want string }{
		{eth, "valid"},
		{lo, "yangson.exceptions.SchemaError: {/m:top} member-not-allowed: eth"},
		{`{"m:top": {"type": "ids:lo", "noeth": {"x": "a"}}}`, "valid"},
		{`{"m:top": {"type": "ids:eth", "noeth": {"x": "a"}}}`, "yangson.exceptions.SchemaError: {/m:top} member-not-allowed: noeth"},
		// 'ids:eth' names no declared prefix: the strings are compared,
		// as before, and the RFC 7951 value matches.
		{`{"m:top": {"type": "ids:eth", "named": {"x": "a"}}}`, "valid"},
	} {
		if got := gapValidate(t, dir, c.doc, rfc7950); got != c.want {
			t.Errorf("RFC 7950 %s: got %s, want %s", c.doc, got, c.want)
		}
	}
}

// #631 G3 over a record (a yang= group, gate 2): the when is decided.
func TestValidatorIdentityrefWhen(t *testing.T) {
	ms := NewModuleSet()
	for name, body := range map[string]string{
		"ids": `module ids {
  yang-version 1.1; namespace "urn:example:ids"; prefix ift;
  identity iftype; identity eth { base iftype; } identity lo { base iftype; }
}`,
		"m": `module m {
  yang-version 1.1; namespace "urn:example:m"; prefix m;
  import ids { prefix ift; }
  container top {
    leaf type { type identityref { base ift:iftype; } }
    container eth { when "../type = 'ift:eth'"; leaf speed { type uint32; } }
  }
}`,
	} {
		if err := ms.AddModule(name, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatal(err)
	}
	rec := func(ty string) []map[string]interface{} {
		return []map[string]interface{}{{"type": ty, "eth": map[string]interface{}{"speed": int64(10)}}}
	}
	for _, c := range []struct {
		ty   string
		fail bool
	}{{"ids:eth", false}, {"ids:lo", true}} {
		res := NewValidator(ms).Validate(rec(c.ty), "m:top", "g")
		var msgs []string
		for _, e := range append(res.Errors, res.Warnings...) {
			msgs = append(msgs, e.Error())
		}
		failed := false
		for _, m := range msgs {
			if strings.Contains(m, "eth") {
				failed = true
			}
		}
		if failed != c.fail {
			t.Errorf("type %s: errors %q, want a when failure: %v", c.ty, msgs, c.fail)
		}
	}
}
