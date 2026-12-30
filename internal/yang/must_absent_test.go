package yang

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// #931: a must that reads an optional leaf the record doesn't hold, in the
// same record, is decided: the path is an empty node-set (XPath 1.0, RFC
// 7950 7.5.3). A path that leaves the record, a mandatory leaf, a leaf with
// a default and a record that holds only some of its data stay undecided.
// The module is testdata/t-must-absent.yang.

func mustAbsentValidator(t *testing.T) *Validator {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", "t-must-absent.yang"))
	if err != nil {
		t.Fatal(err)
	}
	return newTestValidator(t, "t-must-absent", string(src))
}

type absentCase struct {
	name, list string
	rec        map[string]interface{}
	// errs are substrings of the errors expected (none: valid).
	errs []string
	// undecided are substrings of the musts expected to be undecided.
	undecided []string
}

func node(v float64) map[string]interface{} { return map[string]interface{}{"node": v} }

var absentCases = []absentCase{
	// Acceptance 1.
	{name: "neither leaf", list: "modems", rec: map[string]interface{}{"mac": "m", "us": map[string]interface{}{}, "ds": map[string]interface{}{}}},
	{name: "neither container", list: "modems", rec: map[string]interface{}{"mac": "m"}},
	{name: "both equal", list: "modems", rec: map[string]interface{}{"mac": "m", "us": node(1), "ds": node(1)}},
	{name: "both differ", list: "modems", rec: map[string]interface{}{"mac": "m", "us": node(1), "ds": node(2)},
		errs: []string{"ds node differs from us node"}},
	{name: "only ds", list: "modems", rec: map[string]interface{}{"mac": "m", "ds": node(2)},
		errs: []string{"ds node differs from us node"}},
	{name: "only ds, us container empty", list: "modems", rec: map[string]interface{}{"mac": "m", "us": map[string]interface{}{}, "ds": node(2)},
		errs: []string{"ds node differs from us node"}},
	{name: "only us", list: "modems", rec: map[string]interface{}{"mac": "m", "us": node(2)}},
	// Acceptance 2.
	{name: "boolean, neither", list: "both", rec: map[string]interface{}{"k": "a"}},
	{name: "boolean, both", list: "both", rec: map[string]interface{}{"k": "a", "us": node(1), "ds": node(2)}},
	{name: "boolean, only us", list: "both", rec: map[string]interface{}{"k": "a", "us": node(1)},
		errs: []string{"both present or both absent"}},
	{name: "boolean, only ds", list: "both", rec: map[string]interface{}{"k": "a", "ds": node(1)},
		errs: []string{"both present or both absent"}},
	// count().
	{name: "count, neither", list: "counted", rec: map[string]interface{}{"k": "a"}},
	{name: "count, both", list: "counted", rec: map[string]interface{}{"k": "a", "us": node(1), "ds": node(1)}},
	{name: "count, only ds", list: "counted", rec: map[string]interface{}{"k": "a", "ds": node(1)},
		errs: []string{`fails must "count(us/node) = count(ds/node)"`}},
	// Comparisons with an empty node-set are false.
	{name: "comparisons over an absent leaf", list: "cmp", rec: map[string]interface{}{"k": "a"}},
	{name: "comparisons over a present leaf", list: "cmp", rec: map[string]interface{}{"k": "a", "a": 3.0},
		errs: []string{`fails must "not(a < 5)"`, `fails must "not(a = 5) and not(a != 5)"`}},
	// String functions read an empty node-set as "".
	{name: "string functions over an absent leaf", list: "strs", rec: map[string]interface{}{"k": "a"}},
	{name: "string functions over a present leaf", list: "strs", rec: map[string]interface{}{"k": "a", "s": "xy"},
		errs: []string{`fails must "string(s) = ''"`, `fails must "string-length(s) = 0"`, `fails must "not(contains(s, 'x'))"`, `fails must "concat(s, 'a') = 'a'"`, `fails must "not(starts-with(s, 'x'))"`}},
	// A must on a leaf, reading a sibling.
	{name: "leaf must, sibling absent", list: "onleaf", rec: map[string]interface{}{"k": "a", "a": 1.0}},
	{name: "leaf must, sibling differs", list: "onleaf", rec: map[string]interface{}{"k": "a", "a": 1.0, "b": 2.0},
		errs: []string{"b differs from a"}},
	// A mandatory leaf that is absent: missing, and the must undecided,
	// as before.
	{name: "mandatory leaf absent", list: "mand", rec: map[string]interface{}{"k": "a"},
		errs: []string{"req"}, undecided: []string{`"not(req) or req = 1"`}},
	{name: "mandatory leaf present", list: "mand", rec: map[string]interface{}{"k": "a", "req": 1.0}},
	{name: "key absent", list: "keyed", rec: map[string]interface{}{},
		undecided: []string{`"not(k) or k = 'a'"`}},
	// A leaf with a default: yangson evaluates with it, gottp doesn't
	// supply it.
	{name: "leaf with a default absent", list: "dflt", rec: map[string]interface{}{"k": "a"},
		undecided: []string{`"not(d) or d = 3"`}},
	// Acceptance 3: a path that leaves the record.
	{name: "paths that leave the record", list: "leaves", rec: map[string]interface{}{"k": "a", "a": 1.0},
		undecided: []string{`"not(../above) or ../above = a"`, `"not(/ma:top/above) or /ma:top/above = a"`}},
	// An absent container that holds a mandatory leaf, or has a when.
	{name: "absent container with a mandatory leaf", list: "held", rec: map[string]interface{}{"k": "a"}, errs: []string{"c/y' is missing"},
		undecided: []string{`"not(c/x) or c/x = 1"`}},
	{name: "present container with a mandatory leaf", list: "held", rec: map[string]interface{}{"k": "a", "c": map[string]interface{}{"y": 1.0}}},
	{name: "absent container with a when", list: "whenc", rec: map[string]interface{}{"k": "a", "on": true},
		undecided: []string{`"not(c/x) or c/x = 1"`}},
	// Nested non-presence containers of optional leaves.
	{name: "absent nested containers", list: "deep", rec: map[string]interface{}{"k": "a"}},
	{name: "absent inner container", list: "deep", rec: map[string]interface{}{"k": "a", "c": map[string]interface{}{}}},
	{name: "nested leaf differs", list: "deep", rec: map[string]interface{}{"k": "a", "c": map[string]interface{}{"d": map[string]interface{}{"x": 2.0}}},
		errs: []string{`fails must "not(c/d/x) or c/d/x = 1"`}},
	// A leaf-list is not an optional leaf: it stays undecided.
	{name: "absent leaf-list", list: "ll", rec: map[string]interface{}{"k": "a"},
		undecided: []string{`"not(tags) or tags = 'a'"`}},
	// A list in a list.
	{name: "inner entries, leaves absent", list: "outer", rec: map[string]interface{}{"k": "a",
		"inner": []interface{}{map[string]interface{}{"i": "x"}, map[string]interface{}{"i": "y"}}}},
	{name: "inner entry with v, o absent", list: "outer", rec: map[string]interface{}{"k": "a",
		"inner": []interface{}{map[string]interface{}{"i": "x"}, map[string]interface{}{"i": "y", "v": 1.0}}},
		errs: []string{"v differs from o", `fails must "count(inner[v]) = 0 or o"`}},
	{name: "inner entry with v equal to o", list: "outer", rec: map[string]interface{}{"k": "a", "o": 1.0,
		"inner": []interface{}{map[string]interface{}{"i": "x"}, map[string]interface{}{"i": "y", "v": 1.0}}}},
}

func TestMustAbsentOptionalLeaf(t *testing.T) {
	v := mustAbsentValidator(t)
	for _, c := range absentCases {
		t.Run(c.name, func(t *testing.T) {
			r := v.Validate(c.rec, "t-must-absent:top/"+c.list, c.list)
			checkAbsentResult(t, r, c.errs, c.undecided)
		})
	}
}

// checkAbsentResult checks r has errors matching errs and undecided-must
// warnings matching undecided, and no others.
func checkAbsentResult(t *testing.T, r *ValidationResult, errs, undecided []string) {
	t.Helper()
	matched := make([]bool, len(r.Errors))
	for _, want := range errs {
		found := false
		for i, e := range r.Errors {
			if strings.Contains(e.Field+": "+e.Message, want) {
				matched[i], found = true, true
			}
		}
		if !found {
			t.Errorf("no error containing %q; errors: %s", want, formatErrors(r))
		}
	}
	for i, e := range r.Errors {
		if !matched[i] {
			t.Errorf("unexpected error: %s: %s", e.Field, e.Message)
		}
	}
	wmatched := make([]bool, len(r.Warnings))
	for _, want := range undecided {
		found := false
		for i, w := range r.Warnings {
			if strings.Contains(w.Message, "has must "+want+", which gottp can't decide here") {
				wmatched[i], found = true, true
			}
		}
		if !found {
			t.Errorf("no undecided warning for must %s; warnings: %s", want, formatWarnings(r))
		}
	}
	for i, w := range r.Warnings {
		if !wmatched[i] && strings.Contains(w.Message, "can't decide") {
			t.Errorf("unexpected undecided warning: %s", w.Message)
		}
	}
}

// A record that holds only some of its data (ValidateRecords' incomplete)
// may lack a leaf that exists after all: the must stays undecided.
func TestMustAbsentIncompleteRecord(t *testing.T) {
	v := mustAbsentValidator(t)
	rec := map[string]interface{}{"mac": "m", "ds": node(2)}
	r := v.ValidateRecords(rec, "t-must-absent:top/modems", "modems", nil, func(int) bool { return true }, false)
	checkAbsentResult(t, r, nil, []string{`"not(ds/node) or ds/node = us/node"`})
}

// TestMustAbsentYangsonOracle checks the decided cases' verdicts against
// yangson's for the instance {"t-must-absent:top": {list: [record]}}. Set
// GOTTP_YANGSON_PYTHON to a Python with yangson (1.6.7) installed.
func TestMustAbsentYangsonOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	var docs []interface{}
	for _, c := range absentCases {
		docs = append(docs, map[string]interface{}{"t-must-absent:top": map[string]interface{}{c.list: []interface{}{c.rec}}})
	}
	in, err := json.Marshal(docs)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(py, "-I", filepath.Join("testdata", "yangson_oracle.py"), "testdata", "t-must-absent")
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("yangson oracle: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(absentCases) {
		t.Fatalf("yangson gave %d verdicts for %d cases:\n%s", len(lines), len(absentCases), out)
	}
	for i, c := range absentCases {
		if yangsonTimedOut(lines[i]) {
			t.Errorf("%s: no yangson verdict: %s", c.name, lines[i])
			continue
		}
		if len(c.undecided) > 0 {
			continue // gottp claims no verdict
		}
		if got, want := lines[i] == "valid", len(c.errs) == 0; got != want {
			t.Errorf("%s: yangson says %s, the case expects valid=%v", c.name, lines[i], want)
		}
	}
}
