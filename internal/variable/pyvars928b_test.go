package variable

import (
	"strings"
	"testing"
	"time"
)

// pyVarsReview928b are the bodies review r928b of PR #928 found gottp
// reading differently from Python TTP 0.10.1 with no finding, or failing
// where Python TTP loads them (#904). want, unread and syntax are as in
// pyVarsReview928a; an empty, non-nil unread needs a finding (and no
// error) naming nothing in particular.
var pyVarsReview928b = []struct {
	name   string
	body   string
	want   string
	unread []string
	syntax string
}{
	// 2: a surrogate escape makes a str a Go string can't hold.
	{"surrogate \\u", "x = \"\\ud800\"\n", "", []string{"x"}, ""},
	{"surrogate \\u upper", "x = \"\\uDFFF\"\n", "", []string{"x"}, ""},
	{"surrogate \\U", "x = \"\\U0000d800\"\n", "", []string{"x"}, ""},
	{"surrogate in a list", "x = [\"\\udc00\"]\n", "", []string{"x"}, ""},
	{"surrogate dict key", "x = {\"\\ud800\": 1}\n", "", []string{"x"}, ""},
	{"surrogate pair", "x = \"\\ud83d\\ude00\"\n", "", []string{"x"}, ""},
	{"surrogate pair in +", "x = \"a\" + \"\\ud83d\\ude00\"\n", "", []string{"x"}, ""},
	{"surrogate u prefix", "x = u\"\\udfff\"\n", "", []string{"x"}, ""},
	{"surrogate f-string", "x = f\"\\ud800\"\n", "", []string{"x"}, ""},
	{"surrogate docstring", "\"\\ud800\"\nx = 1\n", "", []string{"__doc__"}, ""},
	{"raw \\u is text", "x = r\"\\ud800\"\n", `{"x":"\\ud800"}`, nil, ""},
	{"escaped backslash u", "x = \"\\\\ud800\"\n", `{"x":"\\ud800"}`, nil, ""},
	{"\\u below surrogates", "x = \"\\ud7ff\\ue000\"\n", "{\"x\":\"\ud7ff\ue000\"}", nil, ""},
	// Nit: \N{...} decodes when gottp knows the name.
	{"\\N known", "x = \"\\N{BULLET}\"\n", `{"x":"•"}`, nil, ""},
	{"\\N any case", "x = \"\\N{latin small letter a}b\"\n", `{"x":"ab"}`, nil, ""},
	{"\\N unknown", "x = \"\\N{NO SUCH CHARACTER NAME}\"\n", "", []string{"x"}, ""},
	// 3: Python reads a name as its NFKC form.
	{"NFKC ligature", "ﬁ = 1\nx = fi\n", `{"fi":1,"x":1}`, nil, ""},
	{"NFKC letterlike", "ℌ = 1\nx = H\n", `{"H":1,"x":1}`, nil, ""},
	{"NFKC fullwidth", "ｋ = \"upper\"\nx = k\n", `{"k":"upper","x":"upper"}`, nil, ""},
	{"NFKC +=", "k = 1\nｋ += 1\n", `{"k":2}`, nil, ""},
	{"NFKC ordinal", "ª = 1\n", `{"a":1}`, nil, ""},
	{"NFKC keyword text is a name", "ｉｆ = 1\n", `{"if":1}`, nil, ""},
	// 4: bodies Python compiles that gottp can't check are findings.
	{"except*", "k = \"u\"\ntry:\n    pass\nexcept* E:\n    pass\n", "", []string{}, ""},
	{"async comprehension", "k = \"u\"\ndef f(): (x async for x in y)\n", "", []string{"f"}, ""},
	{"f-string field comment", "k = \"upper\"\nx = f\"\"\"{k # c\n}\"\"\"\n", "", []string{"x"}, ""},
	{"rf backslash field", "k = \"upper\"\nx = rf\"\\{k}\"\n", "", []string{"x"}, ""},
	{"0o17or", "k = 0o17or 1\n", `{"k":15}`, nil, ""},
	{"0b1and", "k = 0b1and 2\n", `{"k":2}`, nil, ""},
	{"def in an if", "if 1 == 1:\n    def f(): pass\n", "", []string{"f"}, ""},
	{"class in an if", "if 1 == 1:\n    class C: pass\n", "", []string{"C"}, ""},
	{"async def", "async def g(): pass\n", "", []string{"g"}, ""},
	{"type", "type T = int\n", "", []string{"T"}, ""},
	{"match capture", "x = 1\nmatch x:\n    case k:\n        pass\n", "", []string{"k"}, ""},
	// 6: Python's limits on nesting.
	{"99 indents", pyNestedIfs(99), `{"x":1}`, nil, ""},
	{"100 indents", pyNestedIfs(100), "", nil, "too many levels of indentation"},
	{"999 nots", "x = " + strings.Repeat("not ", 999) + "1\n", `{"x":false}`, nil, ""},
	{"5967 nots", "x = " + strings.Repeat("not ", 5967) + "1\n", "", []string{"x"}, ""},
	{"5967 minuses", "x = " + strings.Repeat("-", 5967) + "1\n", "", []string{"x"}, ""},
	{"2984 **", "x = " + strings.Repeat("1 ** ", 2984) + "1\n", "", []string{"x"}, ""},
	{"9997 +", "x = " + strings.Repeat("1 + ", 9997) + "1\n", "", []string{"x"}, ""},
}

// pyNestedIfs is n nested if 1: blocks around x = 1.
func pyNestedIfs(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString(strings.Repeat(" ", i) + "if 1:\n")
	}
	b.WriteString(strings.Repeat(" ", n) + "x = 1\n")
	return b.String()
}

// TestPythonVarsReview928b checks review r928b's bodies.
func TestPythonVarsReview928b(t *testing.T) {
	for _, c := range pyVarsReview928b {
		t.Run(c.name, func(t *testing.T) {
			checkPyVarsCase(t, c.body, c.want, c.unread, c.syntax)
		})
	}
}

// TestPythonVarsReview928bDifferential checks the review bodies' want
// and syntax against Python TTP 0.10.1 (with GOTTP_PYTHON).
func TestPythonVarsReview928bDifferential(t *testing.T) {
	var bodies []string
	for _, c := range pyVarsReview928b {
		bodies = append(bodies, c.body)
	}
	py := pythonTTPVars(t, bodies)
	for i, c := range pyVarsReview928b {
		switch {
		case c.syntax != "":
			if py[i] != "" && py[i] != "{}" {
				t.Errorf("%s: Python TTP loads %s, the case says it can't compile the body", c.name, py[i])
			}
		case c.unread == nil:
			if py[i] != c.want {
				t.Errorf("%s: Python TTP loads %s, the case says %s", c.name, py[i], c.want)
			}
		}
		if v, d := pyVarsVerdict(c.body, py[i]); v == "silent" {
			t.Errorf("%s: silent: %s", c.name, d)
		}
	}
}

// TestPythonVarsAugmentedLinear: += on a list extends it in place, so a
// body of many += lines loads in time linear in it (review r928b: 100k
// took 14 s).
func TestPythonVarsAugmentedLinear(t *testing.T) {
	// Compare two sizes rather than a wall-clock bound: CI's -race run is
	// several times slower, but stays linear. Five times the lines should
	// take about five times as long; quadratic += would take 25 times.
	run := func(n int) time.Duration {
		var b strings.Builder
		b.WriteString("x = []\ny = x\n")
		for i := 0; i < n; i++ {
			b.WriteString("x += [1]\n")
		}
		start := time.Now()
		got, err := NewLoader().Load(b.String(), "python")
		d := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		if m := len(got["y"].([]interface{})); m != n {
			t.Fatalf("len(y) = %d, want %d", m, n)
		}
		return d
	}
	small := run(20000)
	large := run(100000)
	if small < 10*time.Millisecond {
		small = 10 * time.Millisecond
	}
	if large > 12*small {
		t.Errorf("100000 += lines took %v, 20000 took %v: more than 12 times as long, want near-linear", large, small)
	}
}
