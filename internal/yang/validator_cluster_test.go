package yang

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The cases of #51, #123, #170, #171 and #185, against
// testdata/t-cluster.yang. Each case is a record of the list
// t-cluster:top/item, the complete base record changed by edit. valid is
// both gottp's verdict and yangson 1.6.7's for the instance
// {"t-cluster:top": {"item": [record]}} with no features implemented,
// unless yangsonInvalid says why yangson rejects it where gottp doesn't
// (TestYangsonOracle checks the verdicts against yangson).
type clusterCase struct {
	name string
	edit func(r map[string]interface{})
	// errs are the errors gottp reports, as "field: message substring".
	errs []string
	// strictErrs are the errors with StrictListKeys, when they differ
	// from errs: warns become errors.
	strictErrs []string
	// warns are the warnings gottp reports, as errs.
	warns          []string
	yangsonInvalid string
	// gottpOnly says why the record is not RFC 7951 JSON, which yangson
	// can't read, when it isn't.
	gottpOnly string
}

func clusterBase() map[string]interface{} {
	return map[string]interface{}{
		"id":  1.0,
		"np":  map[string]interface{}{"m": "a", "deep": map[string]interface{}{"d": "b"}},
		"gp":  map[string]interface{}{"m": "c"},
		"ap":  map[string]interface{}{"m": "d"},
		"st":  map[string]interface{}{"m": "e"},
		"sub": []interface{}{map[string]interface{}{"k": "s"}},
	}
}

func set(kv ...interface{}) func(map[string]interface{}) {
	return func(r map[string]interface{}) {
		for i := 0; i < len(kv); i += 2 {
			if kv[i+1] == nil {
				delete(r, kv[i].(string))
			} else {
				r[kv[i].(string)] = kv[i+1]
			}
		}
	}
}

var clusterCases = []clusterCase{
	{name: "complete record", edit: set()},

	// #170: a non-presence container exists whenever its parent does
	// (RFC 7950 7.5.1), so its mandatory nodes apply when it is absent.
	{name: "absent np container", edit: set("np", nil),
		errs: []string{"d: Required field 'd' is missing", "m: Required field 'm' is missing"}},
	{name: "absent np container inside a present one", edit: set("np", map[string]interface{}{"m": "a"}),
		errs: []string{"d: Required field 'd' is missing"}},
	{name: "np container from a grouping", edit: set("gp", nil),
		errs: []string{"m: Required field 'm' is missing"}},
	{name: "np container from an augment", edit: set("ap", nil),
		errs: []string{"m: Required field 'm' is missing"}},
	{name: "config false np container", edit: set("st", nil),
		errs: []string{"m: Required field 'm' is missing"}},
	{name: "absent presence container", edit: set("pres", nil)},
	{name: "present presence container", edit: set("pres", map[string]interface{}{}),
		errs: []string{"m: Required field 'm' is missing"}},
	{name: "container with a false when", edit: set("name", "q")},
	{name: "container with a true when", edit: set("name", "x"),
		yangsonInvalid: "gottp doesn't evaluate when: w and wm are required when name is 'x'"},
	{name: "container under if-feature", edit: set()},
	{name: "uses with when", edit: set("name", "q")},
	{name: "augment with when", edit: set("name", "q")},
	{name: "nested uses with if-feature", edit: set()},
	{name: "active case's np container", edit: set("a1", "v"),
		errs: []string{"m: Required field 'm' is missing"}},
	{name: "inactive case's np container", edit: set("b1", "v")},

	// #171: keys (RFC 7950 7.8.2), min-elements and max-elements (7.7.5-6).
	// A missing key is a warning unless StrictListKeys is set.
	{name: "missing key", edit: set("id", nil),
		warns:          []string{"id: List key 'id' is missing in item 0; YANG requires it in instance data"},
		strictErrs:     []string{"id: List key 'id' is missing in item 0"},
		yangsonInvalid: "a missing list key is a warning unless StrictListKeys is set"},
	{name: "nested entry missing its key", edit: set("sub", []interface{}{map[string]interface{}{}}),
		warns:          []string{"k: List key 'k' is missing in item 0; YANG requires it in instance data"},
		strictErrs:     []string{"k: List key 'k' is missing in item 0"},
		yangsonInvalid: "a missing list key is a warning unless StrictListKeys is set"},
	{name: "list under min-elements, absent", edit: set("sub", nil),
		errs: []string{"sub: Field 'sub' has 0 entries, fewer than min-elements 1"}},
	{name: "list under min-elements, empty", edit: set("sub", []interface{}{}),
		errs: []string{"sub: Field 'sub' has 0 entries, fewer than min-elements 1"}},
	{name: "list over max-elements", edit: set("sub", []interface{}{
		map[string]interface{}{"k": "a"}, map[string]interface{}{"k": "b"}, map[string]interface{}{"k": "c"}}),
		errs: []string{"sub: Field 'sub' has 3 entries, more than max-elements 2"}},
	{name: "list entry as a single record", edit: set("sub", map[string]interface{}{"k": "a"}),
		gottpOnly: "a child group with one record saves it as a map, not a one-entry list"},
	{name: "leaf-list over max-elements", edit: set("tags", []interface{}{"a", "b", "c"}),
		errs: []string{"tags: Field 'tags' has 3 entries, more than max-elements 2"}},
	{name: "leaf-list at max-elements", edit: set("tags", []interface{}{"a", "b"})},
	{name: "keyless config false list", edit: set("cnt", []interface{}{map[string]interface{}{"v": "a"}, map[string]interface{}{"v": "a"}})},

	// #123: a union member's restrictions decide whether the value is of
	// that member type (RFC 7950 9.12).
	{name: "union uint8 member in range", edit: set("u", 5.0)},
	{name: "union uint8 member out of range", edit: set("u", 50.0),
		errs: []string{"u: Field 'u' has invalid value 50 in item 0, expected a value of one of the union member types"}},
	{name: "union string member in length", edit: set("u", "ab")},
	{name: "union string member over length", edit: set("u", "abcdef"),
		errs: []string{"u: Field 'u' has invalid value \"abcdef\" in item 0"}},

	// Refines (RFC 7950 7.13.2) change the properties of the grouping's
	// nodes a uses adds: presence, mandatory, if-feature, min-elements
	// and max-elements, also of a node under the one the path starts at.
	{name: "refined presence container, absent", edit: set("gc", nil)},
	{name: "refined presence container, present", edit: set("gc", map[string]interface{}{}),
		errs: []string{"m: Required field 'm' is missing"}},
	{name: "refined mandatory false, container absent", edit: set("r2", nil)},
	{name: "refined mandatory false, container empty", edit: set("r2", map[string]interface{}{"rc": map[string]interface{}{}})},
	{name: "refined if-feature", edit: set("r3", nil)},
	{name: "refined max-elements", edit: set("q1", map[string]interface{}{"ll": []interface{}{"a", "b", "c", "d", "e"}})},
	{name: "over refined max-elements", edit: set("q1", map[string]interface{}{"ll": []interface{}{"a", "b", "c", "d", "e", "f"}}),
		errs: []string{"ll: Field 'll' has 6 entries, more than max-elements 5"}},
	{name: "refined min-elements 0", edit: set("q1", map[string]interface{}{})},
	{name: "under refined min-elements", edit: set("q4", map[string]interface{}{"ll": []interface{}{"a"}}),
		errs: []string{"ll: Field 'll' has 1 entry, fewer than min-elements 2"}},
	{name: "refined presence on a descendant, outer absent", edit: set("q2", nil)},
	{name: "refined presence on a descendant, outer present", edit: set("q2", map[string]interface{}{"outer": map[string]interface{}{}})},
	{name: "refined presence on a descendant, inner present", edit: set("q2", map[string]interface{}{"outer": map[string]interface{}{"inner": map[string]interface{}{}}}),
		errs: []string{"m: Required field 'm' is missing"}},
	{name: "refined mandatory false on a descendant", edit: set("q3", map[string]interface{}{"outer": map[string]interface{}{"inner": map[string]interface{}{}}})},
	{name: "outer refine overrides the inner one", edit: set("r4", map[string]interface{}{}),
		errs: []string{"gm: Required field 'gm' is missing"}},
	{name: "refine inside a grouping", edit: set("r5", map[string]interface{}{})},
	{name: "refined choice mandatory false", edit: set("r6", map[string]interface{}{})},
	{name: "refined if-feature on a list with min-elements", edit: set("r7", nil)},
	{name: "refined leaf under a shorthand case", edit: set("r8", map[string]interface{}{"s": map[string]interface{}{}})},
}

func clusterValidator(t *testing.T) *Validator {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", "t-cluster.yang"))
	if err != nil {
		t.Fatal(err)
	}
	return newTestValidator(t, "t-cluster", string(src))
}

func clusterRecord(c clusterCase) map[string]interface{} {
	r := clusterBase()
	c.edit(r)
	return r
}

func TestClusterCases(t *testing.T) {
	for _, strict := range []bool{false, true} {
		v := clusterValidator(t)
		v.StrictListKeys = strict
		for _, c := range clusterCases {
			t.Run(fmt.Sprintf("%s/strict=%v", c.name, strict), func(t *testing.T) {
				res := v.Validate([]map[string]interface{}{clusterRecord(c)}, "t-cluster:top/item", "g")
				wantErrs, wantWarns := c.errs, c.warns
				if strict && c.strictErrs != nil {
					wantErrs, wantWarns = c.strictErrs, nil
				}
				if res.Valid != (len(wantErrs) == 0) {
					t.Errorf("Valid = %v, errors %q", res.Valid, describe(res.Errors))
				}
				checkLines(t, "errors", describe(res.Errors), wantErrs)
				checkLines(t, "warnings", describe(res.Warnings), wantWarns)
			})
		}
	}
}

// describe gives errs as "field: message".
func describe(errs []*ValidationError) []string {
	var out []string
	for _, e := range errs {
		out = append(out, e.Field+": "+e.Message)
	}
	return out
}

// checkLines checks that each of got contains the matching want.
func checkLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %s %q, want %q", what, got, want)
	}
	for i, w := range want {
		if !strings.Contains(got[i], w) {
			t.Errorf("%s %d = %q, want it to contain %q", what, i, got[i], w)
		}
	}
}

// A missing list key is one warning per list and key, counting the
// entries, also across results MergeResults merges.
func TestListKeyWarningAggregated(t *testing.T) {
	v := clusterValidator(t)
	var records []map[string]interface{}
	for i := 0; i < 1000; i++ {
		r := clusterBase()
		r["id"] = float64(i % 256)
		if i >= 3 {
			delete(r, "id")
		}
		records = append(records, r)
	}
	res := v.Validate(records, "t-cluster:top/item", "g")
	if !res.Valid {
		t.Fatalf("Valid = false: %q", describe(res.Errors))
	}
	want := []string{"id: List key 'id' is missing in 997 of 1000 items (first: item 3); YANG requires it in instance data"}
	if got := describe(res.Warnings); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	// A second input whose records have their keys adds to the count.
	ok := v.Validate([]map[string]interface{}{clusterBase(), clusterBase()}, "t-cluster:top/item", "g")
	merged := MergeResults(ok, res)
	want = []string{"id: List key 'id' is missing in 997 of 1002 items (first: item 3); YANG requires it in instance data"}
	if got := describe(merged.Warnings); !reflect.DeepEqual(got, want) {
		t.Errorf("merged: got %q, want %q", got, want)
	}
	merged = MergeResults(merged, res)
	want = []string{"id: List key 'id' is missing in 1994 of 2002 items (first: item 3); YANG requires it in instance data"}
	if got := describe(merged.Warnings); !reflect.DeepEqual(got, want) {
		t.Errorf("merged twice: got %q, want %q", got, want)
	}
	// Merging doesn't change the results merged.
	if got := describe(res.Warnings)[0]; !strings.Contains(got, "997 of 1000") {
		t.Errorf("MergeResults changed its argument: %q", got)
	}

	// With StrictListKeys, each entry is an error.
	v = clusterValidator(t)
	v.StrictListKeys = true
	res = v.Validate(records, "t-cluster:top/item", "g")
	if res.Valid || len(res.Errors) != 997 || len(res.Warnings) != 0 {
		t.Errorf("strict: Valid=%v, %d errors, %d warnings", res.Valid, len(res.Errors), len(res.Warnings))
	}
}

// #170: the errors for an absent container name its path.
func TestAbsentContainerErrorPaths(t *testing.T) {
	v := clusterValidator(t)
	r := clusterBase()
	delete(r, "np")
	res := v.Validate(r, "t-cluster:top/item", "g")
	var got []string
	for _, e := range res.Errors {
		got = append(got, e.Path+" "+e.Field)
	}
	want := []string{"t-cluster:top/item/np/deep d", "t-cluster:top/item/np m"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// #170: a mandatory leaf with a when is not required (RFC 7950 7.21.5);
// gottp doesn't evaluate the condition.
func TestMandatoryLeafWithWhenNotRequired(t *testing.T) {
	v := clusterValidator(t)
	r := clusterBase()
	r["name"] = "x"
	assertValid(t, v.Validate(r, "t-cluster:top/item", "g"))
}

// TestYangsonOracle checks the cases' verdicts against yangson. Set
// GOTTP_YANGSON_PYTHON to a Python with yangson (1.6.7) installed.
func TestYangsonOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	var docs []interface{}
	for _, c := range clusterCases {
		docs = append(docs, map[string]interface{}{"t-cluster:top": map[string]interface{}{"item": []interface{}{clusterRecord(c)}}})
	}
	in, err := json.Marshal(docs)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(py, "-I", filepath.Join("testdata", "yangson_oracle.py"), "testdata", "t-cluster")
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("yangson oracle: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(clusterCases) {
		t.Fatalf("yangson gave %d verdicts for %d cases:\n%s", len(lines), len(clusterCases), out)
	}
	for i, c := range clusterCases {
		if c.gottpOnly != "" {
			continue
		}
		yangsonValid := lines[i] == "valid"
		want := len(c.errs) == 0 && c.yangsonInvalid == ""
		if yangsonValid != want {
			t.Errorf("%s: yangson says %s, the case expects valid=%v", c.name, lines[i], want)
		}
	}
}

// #185: a record's errors and warnings come in the same order on every
// run, sorted by field.
func TestValidationOrderIsStable(t *testing.T) {
	v := clusterValidator(t)
	r := clusterBase()
	for i := 0; i < 20; i++ {
		r[fmt.Sprintf("extra%02d", i)] = "x"
	}
	r["u"] = 50.0
	r["tags"] = []interface{}{"a", "b", "c"}
	first := v.Validate(r, "t-cluster:top/item", "g")
	if len(first.Warnings) != 20 {
		t.Fatalf("want 20 warnings, got %d", len(first.Warnings))
	}
	for i, w := range first.Warnings {
		if want := fmt.Sprintf("extra%02d", i); w.Field != want {
			t.Fatalf("warning %d is on %q, want %q", i, w.Field, want)
		}
	}
	for run := 0; run < 50; run++ {
		again := v.Validate(r, "t-cluster:top/item", "g")
		if !reflect.DeepEqual(again, first) {
			t.Fatalf("run %d: result differs:\n%s\nvs\n%s", run, formatErrors(again)+formatWarnings(again), formatErrors(first)+formatWarnings(first))
		}
	}
}

// #51: ValidateWithLocator positions each error at its field, or at its
// record when the field has no position (a missing field, a node under a
// container).
func TestValidateWithLocator(t *testing.T) {
	v := clusterValidator(t)
	r0, r1 := clusterBase(), clusterBase()
	r1["u"] = 50.0
	delete(r1, "np")
	loc := func(item int, field string) (Position, bool) {
		switch field {
		case "":
			return Position{Input: "in", Line: 10 * (item + 1), Column: 1}, true
		case "u":
			return Position{Input: "in", Line: 10*(item+1) + 1, Column: 7}, true
		}
		return Position{}, false
	}
	res := v.ValidateWithLocator([]map[string]interface{}{r0, r1}, "t-cluster:top/item", "g", loc)
	var got []string
	for _, e := range res.Errors {
		got = append(got, fmt.Sprintf("%s/%s %s:%d:%d", e.Path, e.Field, e.Input, e.Line, e.Column))
	}
	want := []string{
		"t-cluster:top/item/np/deep/d in:20:1",
		"t-cluster:top/item/np/m in:20:1",
		"t-cluster:top/item/u in:21:7",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	// Without a locator the positions stay 0.
	for _, e := range v.Validate([]map[string]interface{}{r1}, "t-cluster:top/item", "g").Errors {
		if e.Line != 0 || e.Column != 0 || e.Input != "" {
			t.Errorf("error %q has a position without a locator", e.Error())
		}
	}
}

// Many records against a list with absent non-presence containers: the
// requirements under them are derived once per schema node.
func BenchmarkValidateManyRecords(b *testing.B) {
	src, err := os.ReadFile(filepath.Join("testdata", "t-cluster.yang"))
	if err != nil {
		b.Fatal(err)
	}
	ms := NewModuleSet()
	if err := ms.AddModule("t-cluster", string(src)); err != nil {
		b.Fatal(err)
	}
	if err := ms.ProcessAllModules(); err != nil {
		b.Fatal(err)
	}
	v := NewValidator(ms)
	records := make([]map[string]interface{}, 20000)
	for i := range records {
		r := clusterBase()
		r["id"] = float64(i % 256)
		r["name"] = "n"
		r["tags"] = []interface{}{"a"}
		records[i] = r
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if res := v.Validate(records, "t-cluster:top/item", "g"); !res.Valid {
			b.Fatal(formatErrors(res))
		}
	}
}
