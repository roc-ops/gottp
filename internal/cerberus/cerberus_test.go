package cerberus

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/internal/variable"
)

// goldenCase is one case of testdata/golden.json (gen_golden.py).
type goldenCase struct {
	Schema       string                 `json:"schema"`
	Doc          string                 `json:"doc"`
	AllowUnknown string                 `json:"allow_unknown"`
	Result       map[string]interface{} `json:"result"`
}

func literal(t *testing.T, s string) interface{} {
	t.Helper()
	v, ok := variable.PythonLiteral(s)
	if !ok {
		t.Fatalf("gottp can't read the literal %s", s)
	}
	return v
}

// outcome is what gottp gives for a case, in the form gen_golden.py
// records Cerberus's.
// A case whose schema Prepare rejects with an OrderError, or whose
// document Validate rejects with a RenameOrderError, is nil: gottp fails
// it on purpose.
func outcome(t *testing.T, c goldenCase) map[string]interface{} {
	schema, order, ok := variable.PythonLiteralOrder(c.Schema)
	if !ok {
		t.Fatalf("gottp can't read the literal %s", c.Schema)
	}
	var res Result
	s, err := Prepare(schema, literal(t, c.AllowUnknown), order)
	if err == nil {
		res, err = s.Validate(literal(t, c.Doc))
	}
	if err != nil {
		switch e := err.(type) {
		case *OrderError, *RenameOrderError:
			return nil
		case *RegexError:
			// Python's re.error, raised once a string reaches the rule;
			// gottp fails the schema up front.
			return map[string]interface{}{"regexError": e.Error()}
		}
		pe := err.(*PyError)
		kind := pe.Type
		if kind == "re.error" {
			kind = "error"
		}
		if pe.Errors != nil {
			return map[string]interface{}{"exc": kind, "errors": pe.Errors}
		}
		return map[string]interface{}{"exc": kind, "msg": pe.Msg}
	}
	return map[string]interface{}{"valid": res.Valid, "errors": res.Errors}
}

// normalize makes a result comparable: JSON round-trip, and messages
// listing the items of a Python set (missing members, forbidden values,
// unsupported types), whose order is the set's hash order, sorted. Only
// Cerberus's own exception messages are compared.
func normalize(v interface{}) interface{} {
	b, _ := json.Marshal(v)
	var out interface{}
	_ = json.Unmarshal(b, &out)
	return sortSetMessages(out)
}

func sortSetMessages(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		for k, e := range x {
			x[k] = sortSetMessages(e)
		}
	case []interface{}:
		for i, e := range x {
			x[i] = sortSetMessages(e)
		}
	case string:
		for _, p := range []struct{ prefix, open, close string }{
			{"missing members {", "{", "}"},
			{"unallowed values [", "[", "]"},
			{"Unsupported types: ", "", ""},
		} {
			if strings.HasPrefix(x, p.prefix) && strings.HasSuffix(x, p.close) {
				body := x[len(p.prefix) : len(x)-len(p.close)]
				items := strings.Split(body, ", ")
				sort.Strings(items)
				return p.prefix + strings.Join(items, ", ") + p.close
			}
		}
	}
	return v
}

func compareCase(t *testing.T, name string, c goldenCase) bool {
	t.Helper()
	o := outcome(t, c)
	if o == nil {
		return true
	}
	got := normalize(o)
	want := normalize(c.Result)
	g, w := got.(map[string]interface{}), want.(map[string]interface{})
	if msg, isRegex := g["regexError"].(string); isRegex && strings.Contains(msg, "is not a valid Python regex") {
		// A pattern Python rejects too: Cerberus raises re.error once a
		// string reaches the rule (or fails before, or never gets there);
		// gottp fails the schema up front.
		return true
	}
	if _, isExc := w["exc"]; isExc {
		if _, ok := w["msg"]; ok {
			// Python's own exceptions: the class, and Cerberus's messages.
			switch w["exc"] {
			case "TypeError", "AttributeError", "KeyError", "IndexError", "error", "RuntimeError":
				delete(w, "msg")
				delete(g, "msg")
			}
		}
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s: schema %s\n  document %s\n  allow_unknown %s\n  gottp    %v\n  Cerberus %v", name, c.Schema, c.Doc, c.AllowUnknown, js(g), js(w))
		return false
	}
	return true
}

func js(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestGolden replays testdata/golden.json: Cerberus 1.3.8's verdicts and
// errors for TTP's documented schemas and 2000 random ones.
func TestGolden(t *testing.T) {
	data, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []goldenCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	fails := 0
	for i, c := range cases {
		if !compareCase(t, fmt.Sprintf("case %d", i), c) {
			fails++
			if fails > 30 {
				t.Fatal("too many differences")
			}
		}
	}
}

// TestFuzzAgainstCerberus generates cases from a random seed with
// gen_golden.py in GOTTP_PYTHON (which must have Cerberus 1.3.8) and checks
// gottp against them. GOTTP_CERBERUS_SEED fixes the seed and
// GOTTP_CERBERUS_COUNT the number of cases.
func TestFuzzAgainstCerberus(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON isn't set")
	}
	if err := exec.Command(py, "-I", "-c", "import cerberus").Run(); err != nil {
		t.Skipf("GOTTP_PYTHON (%s) has no cerberus", py)
	}
	seed := time.Now().UnixNano() % 1_000_000_007
	if s := os.Getenv("GOTTP_CERBERUS_SEED"); s != "" {
		fmt.Sscan(s, &seed)
	}
	count := "1000"
	if s := os.Getenv("GOTTP_CERBERUS_COUNT"); s != "" {
		count = s
	}
	t.Logf("seed %d (GOTTP_CERBERUS_SEED=%d reproduces it)", seed, seed)
	out, err := exec.Command(py, "-I", "testdata/gen_golden.py", "--seed", fmt.Sprint(seed), "--count", count, "--out", "-").Output()
	if err != nil {
		t.Fatalf("gen_golden.py: %v", err)
	}
	var cases []goldenCase
	if err := json.Unmarshal(out, &cases); err != nil {
		t.Fatal(err)
	}
	fails := 0
	for i, c := range cases {
		if !compareCase(t, fmt.Sprintf("seed %d case %d", seed, i), c) {
			fails++
			if fails > 20 {
				t.Fatal("too many differences")
			}
		}
	}
}
