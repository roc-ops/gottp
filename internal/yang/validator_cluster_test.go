package yang

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The cases of #51, #123, #170, #171 and #185, against
// testdata/t-cluster.yang, and of #343, #344 and #345. Each case is a record of the list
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
	warns []string
	// noFeatureErrs are the errors when the module supports no feature
	// (ModuleSet.SetFeatures with none, as the oracle implements it),
	// when they differ from errs.
	noFeatureErrs  []string
	yangsonInvalid string
	// extra are more records, each the base record changed by its edit,
	// validated with the first.
	extra []func(r map[string]interface{})
	// gottpOnly says why the record is not RFC 7951 JSON, which yangson
	// can't read, when it isn't.
	gottpOnly string
	// undecided are the fields that get the warning that their when
	// can't be decided (#652), when they differ from baseUndecided.
	undecided []string
}

// baseUndecided are the fields of the base record whose when gottp can't
// decide over a record (#652): each reads a node the record doesn't hold
// (or holds no value comparable yet), so whether the field is required
// isn't checked, and a warning says so.
var baseUndecided = []string{"aw", "big", "eth", "gw", "up", "w", "wm"}

// splitUndecided separates the undecided-when warnings (#652) from the
// others, giving their fields.
func splitUndecided(warns []string) (rest, fields []string) {
	for _, w := range warns {
		field, msg, _ := strings.Cut(w, ": ")
		if strings.Contains(msg, "which gottp can't decide here") && strings.Contains(msg, " when ") {
			fields = append(fields, field)
			continue
		}
		rest = append(rest, w)
	}
	sort.Strings(fields)
	return rest, fields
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
	// #652: must statements are checked, on each data node: a false one
	// is an error, with its error-message; one that reads a node the
	// record doesn't hold (other than an optional leaf, #931) is
	// undecided, and a warning says it isn't checked.
	{name: "must true", edit: set("mx", 5.0)},
	{name: "must false, with its error-message", edit: set("mx", 1.0),
		errs: []string{`mx: Field 'mx' fails must ". > 2": mx must exceed 2`}},
	{name: "must on a container, true", edit: set("mc", map[string]interface{}{"lo": 1.0, "hi": 2.0})},
	{name: "must on a container, false", edit: set("mc", map[string]interface{}{"lo": 3.0, "hi": 2.0}),
		errs: []string{`mc: Field 'mc' fails must "lo <= hi"`}},
	{name: "must on each leaf-list element", edit: set("mv", []interface{}{1.0, 0.0}),
		errs: []string{`mv: Field 'mv' leaf-list element [1] fails must ". != 0"`}},
	// #931: name is an optional leaf of the record, which holds all its
	// data: absent, an empty node-set, so the must is false.
	{name: "must reading an optional leaf the record lacks", edit: set("mn", "a"),
		errs: []string{`mn: Field 'mn' fails must "../name = 'q'"`}},
	{name: "must reading a present node, true", edit: set("mn", "a", "name", "q"), undecided: []string{"big", "eth", "up"}},
	{name: "must reading a present node, false", edit: set("mn", "a", "name", "r"), undecided: []string{"big", "eth", "up"},
		errs: []string{`mn: Field 'mn' fails must "../name = 'q'"`}},

	{name: "complete record", edit: set()},

	// #170: a non-presence container exists whenever its parent does
	// (RFC 7950 7.5.1), so its mandatory nodes apply when it is absent.
	{name: "absent np container", edit: set("np", nil),
		errs: []string{"d: Required field 'np/deep/d' is missing", "m: Required field 'np/m' is missing"}},
	{name: "absent np container inside a present one", edit: set("np", map[string]interface{}{"m": "a"}),
		errs: []string{"d: Required field 'np/deep/d' is missing"}},
	{name: "np container from a grouping", edit: set("gp", nil),
		errs: []string{"m: Required field 'gp/m' is missing"}},
	{name: "np container from an augment", edit: set("ap", nil),
		errs: []string{"m: Required field 'ap/m' is missing"}},
	{name: "config false np container", edit: set("st", nil),
		errs: []string{"m: Required field 'st/m' is missing"}},
	{name: "absent presence container", edit: set("pres", nil)},
	{name: "present presence container", edit: set("pres", map[string]interface{}{}),
		errs: []string{"m: Required field 'pres/m' is missing"}},
	{name: "container with a false when", undecided: []string{"big", "eth", "up"}, edit: set("name", "q")},
	{name: "container with a true when", undecided: []string{"big", "eth", "up"}, edit: set("name", "x"),
		errs: []string{"m: Required field 'w/m' is missing", "wm: Required field 'wm' is missing"}},
	{name: "container under if-feature", edit: set()},
	{name: "data under if-feature", edit: set("ff", map[string]interface{}{"m": "a"}),
		noFeatureErrs:  []string{`ff: Field 'ff' is present, but its condition (if-feature "f") is false in item 0`},
		yangsonInvalid: "an if-feature is not evaluated unless the features are set"},
	{name: "uses with when", undecided: []string{"big", "eth", "up"}, edit: set("name", "q")},
	{name: "augment with when", undecided: []string{"big", "eth", "up"}, edit: set("name", "q")},
	{name: "uses with a true when", undecided: []string{"big", "eth", "up"}, edit: set("name", "y"),
		errs: []string{"m: Required field 'gw/m' is missing"}},
	{name: "augment with a true when", undecided: []string{"big", "eth", "up"}, edit: set("name", "z"),
		errs: []string{"m: Required field 'aw/m' is missing"}},
	{name: "data under a false when", undecided: []string{"big", "eth", "up"}, edit: set("name", "q", "w", map[string]interface{}{"m": "a"}),
		errs: []string{`w: Field 'w' is present, but its condition (when "../name = 'x'") is false in item 0`}},
	{name: "data under a false when of an augment", undecided: []string{"big", "eth", "up"}, edit: set("name", "q", "aw", map[string]interface{}{"m": "a"}),
		errs: []string{`aw: Field 'aw' is present, but its condition (when "tc:name = 'z'") is false in item 0`}},
	{name: "data under a when on a leaf the record lacks", edit: set("aw", map[string]interface{}{"m": "a"}),
		yangsonInvalid: "a when on a node the record doesn't hold is unknown: another group may provide it"},
	{name: "data under a true when", undecided: []string{"big", "eth", "up"}, edit: set("name", "x", "w", map[string]interface{}{"m": "a"}, "wm", "v")},
	{name: "derived identity makes a when true", undecided: []string{"aw", "big", "gw", "up", "w", "wm"}, edit: set("type", "t-cluster:fast-eth"),
		errs: []string{"m: Required field 'eth/m' is missing"}},
	{name: "the identity itself, derived-from-or-self", undecided: []string{"aw", "big", "gw", "up", "w", "wm"}, edit: set("type", "t-cluster:eth", "eth", map[string]interface{}{"m": "a"})},
	{name: "unrelated identity makes a when false", undecided: []string{"aw", "big", "gw", "up", "w", "wm"}, edit: set("type", "t-cluster:lag")},
	{name: "data under a false identity when", undecided: []string{"aw", "big", "gw", "up", "w", "wm"}, edit: set("type", "t-cluster:lag", "eth", map[string]interface{}{"m": "a"}),
		errs: []string{`eth: Field 'eth' is present, but its condition (when "derived-from-or-self(../type, 'tc:eth')") is false in item 0`}},
	{name: "count and comparison true", undecided: []string{"aw", "eth", "gw", "up", "w", "wm"}, edit: set("n", 5.0, "tags", []interface{}{"a"}),
		errs: []string{"m: Required field 'big/m' is missing"}},
	{name: "count false", edit: set("n", 5.0)},
	{name: "comparison false", undecided: []string{"aw", "eth", "gw", "up", "w", "wm"}, edit: set("n", 3.0, "tags", []interface{}{"a"})},
	{name: "when with a predicate", edit: set("sub", []interface{}{map[string]interface{}{"k": "x"}}),
		errs: []string{"m: Required field 'pw/m' is missing"}},
	{name: "data under a when above the record", edit: set("up", map[string]interface{}{"m": "a"}),
		yangsonInvalid: "gottp doesn't evaluate a when on data above the record: up is not allowed"},
	{name: "case with a true when", undecided: []string{"big", "eth", "up"}, edit: set("name", "c", "wca1", "v")},
	{name: "case with a false when", undecided: []string{"big", "eth", "up"}, edit: set("name", "q", "wca1", "v"),
		errs: []string{`wca1: Field 'wca1' is present, but its condition (when "name = 'c'") is false in item 0`}},
	{name: "shorthand case with a true when", undecided: []string{"big", "eth", "up"}, edit: set("name", "s", "scl", "v")},
	{name: "shorthand case with a false when", undecided: []string{"big", "eth", "up"}, edit: set("name", "q", "scl", "v"),
		errs: []string{`scl: Field 'scl' is present, but its condition (when "../name = 's'") is false in item 0`}},
	{name: "climbing path reaches the dummy, !=", undecided: []string{"aw", "big", "c1", "eth", "gw", "up", "w", "wm"}, edit: set("dc", map[string]interface{}{"c1": "a"})},
	{name: "climbing path counts the dummy, true", edit: set("dc", map[string]interface{}{"dl": []interface{}{"a", "b"}})},
	{name: "climbing path counts the dummy, false", edit: set("dc", map[string]interface{}{"dm": []interface{}{"a", "b"}}),
		errs: []string{`dm: Field 'dm' is present, but its condition (when "count(../../dc/dm) = 2") is false in item 0`}},
	{name: "a list's when counts the dummy", edit: set("dc", map[string]interface{}{"dk": []interface{}{map[string]interface{}{"k": "a"}, map[string]interface{}{"k": "b"}}}),
		yangsonInvalid: "yangson also evaluates a list's when inside each of its entries, which RFC 7950 7.21.5 doesn't; gottp accepts the data"},
	{name: "climbing path reaches the dummy, =", undecided: []string{"aw", "big", "c2", "eth", "gw", "up", "w", "wm"}, edit: set("dc", map[string]interface{}{"c2": "a"}),
		yangsonInvalid: "the dummy node's string value is unknown: RFC 7950 gives it none, yangson one that is not 'a'"},
	{name: "nested uses with if-feature", edit: set()},
	{name: "active case's np container", edit: set("a1", "v"),
		errs: []string{"m: Required field 'ca/m' is missing"}},
	{name: "inactive case's np container", edit: set("b1", "v")},

	// #171: keys (RFC 7950 7.8.2), min-elements and max-elements (7.7.5-6).
	// A missing key is a warning unless StrictListKeys is set.
	{name: "missing key", edit: set("id", nil),
		warns:          []string{"id: List key 'id' is missing in item 0; YANG requires it in instance data"},
		strictErrs:     []string{"id: List key 'id' is missing in item 0"},
		yangsonInvalid: "a missing list key is a warning unless StrictListKeys is set"},
	{name: "nested entry missing its key", undecided: []string{"aw", "big", "eth", "gw", "pw", "up", "w", "wm"}, edit: set("sub", []interface{}{map[string]interface{}{}}),
		warns:          []string{"k: List key 'k' is missing in item 0; YANG requires it in instance data"},
		strictErrs:     []string{"k: List key 'k' is missing in item 0"},
		yangsonInvalid: "a missing list key is a warning unless StrictListKeys is set"},
	{name: "list under min-elements, absent", undecided: []string{"aw", "big", "eth", "gw", "pw", "up", "w", "wm"}, edit: set("sub", nil),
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
	// #344: keys (RFC 7950 7.8.2) and unique (7.8.3) differ between the
	// entries of a list instance. A repeat in a record's list is a warning
	// unless StrictListKeys is set; across records, always a warning.
	{name: "repeated key in a nested list", edit: set("sub", []interface{}{map[string]interface{}{"k": "a"}, map[string]interface{}{"k": "a"}}),
		warns:          []string{`sub: List 'sub' has 1 entry that repeats the key (k) of an earlier entry of the same list (first: entry 1 repeats entry 0, k="a" in item 0); YANG requires them to differ`},
		strictErrs:     []string{`sub: List 'sub' entry 1 repeats the key (k) of entry 0: k="a" in item 0`},
		yangsonInvalid: "a repeated key is a warning unless StrictListKeys is set"},
	{name: "union key values of different types", edit: set("lu", []interface{}{map[string]interface{}{"k": 1.0}, map[string]interface{}{"k": "1"}})},
	{name: "repeated union key", edit: set("lu", []interface{}{map[string]interface{}{"k": 1.0}, map[string]interface{}{"k": 1.0}}),
		warns:          []string{`lu: List 'lu' has 1 entry that repeats the key (k) of an earlier entry of the same list (first: entry 1 repeats entry 0, k=1 in item 0); YANG requires them to differ`},
		strictErrs:     []string{`lu: List 'lu' entry 1 repeats the key (k) of entry 0: k=1 in item 0`},
		yangsonInvalid: "a repeated key is a warning unless StrictListKeys is set"},
	{name: "unique values that join alike", edit: set("uq", []interface{}{
		map[string]interface{}{"k": "1", "a": "x\x00y", "b": map[string]interface{}{"c": "z"}},
		map[string]interface{}{"k": "2", "a": "x", "b": map[string]interface{}{"c": "y\x00z"}}})},
	{name: "repeated unique values", edit: set("uq", []interface{}{
		map[string]interface{}{"k": "1", "a": "x", "b": map[string]interface{}{"c": "y"}},
		map[string]interface{}{"k": "2", "a": "x", "b": map[string]interface{}{"c": "y"}}}),
		warns:          []string{`uq: List 'uq' has 1 entry that repeats the unique (a b/c) of an earlier entry of the same list (first: entry 1 repeats entry 0, a="x", b/c="y" in item 0); YANG requires them to differ`},
		strictErrs:     []string{`uq: List 'uq' entry 1 repeats the unique (a b/c) of entry 0: a="x", b/c="y" in item 0`},
		yangsonInvalid: "repeated unique values are a warning unless StrictListKeys is set"},
	{name: "unique values differ", edit: set("uq", []interface{}{
		map[string]interface{}{"k": "1", "a": "x", "b": map[string]interface{}{"c": "y"}},
		map[string]interface{}{"k": "2", "a": "x", "b": map[string]interface{}{"c": "z"}}})},
	{name: "unique leaf absent", edit: set("uq", []interface{}{
		map[string]interface{}{"k": "1", "a": "x"}, map[string]interface{}{"k": "2", "a": "x"}})},
	{name: "repeated key across records", edit: set(), extra: []func(map[string]interface{}){set("name", "other")},
		warns:          []string{`: 1 of 2 records repeat the key (id) of an earlier record (first: item 1 repeats item 0, id=1); if the records are entries of one list instance, YANG requires them to differ`},
		yangsonInvalid: "repeated keys across a group's records are a warning, as the records may not be one list instance"},
	{name: "distinct keys across records", edit: set(), extra: []func(map[string]interface{}){set("id", 2.0)}},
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
		errs: []string{"m: Required field 'gc/m' is missing"}},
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
		errs: []string{"m: Required field 'q2/outer/inner/m' is missing"}},
	{name: "refined mandatory false on a descendant", edit: set("q3", map[string]interface{}{"outer": map[string]interface{}{"inner": map[string]interface{}{}}})},
	{name: "outer refine overrides the inner one", edit: set("r4", map[string]interface{}{}),
		errs: []string{"gm: Required field 'r4/gm' is missing"}},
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

// clusterRecords is the case's records: the first and the extra ones.
func clusterRecords(c clusterCase) []map[string]interface{} {
	recs := []map[string]interface{}{clusterRecord(c)}
	for _, edit := range c.extra {
		r := clusterBase()
		edit(r)
		recs = append(recs, r)
	}
	return recs
}

func TestClusterCases(t *testing.T) {
	for _, mode := range []string{"default", "strict", "no features"} {
		v := clusterValidator(t)
		v.StrictListKeys = mode == "strict"
		if mode == "no features" {
			v.moduleSet.SetFeatures([]string{})
		}
		for _, c := range clusterCases {
			t.Run(fmt.Sprintf("%s/%s", c.name, mode), func(t *testing.T) {
				res := v.Validate(clusterRecords(c), "t-cluster:top/item", "g")
				wantErrs, wantWarns := c.errs, c.warns
				if mode == "strict" && c.strictErrs != nil {
					wantErrs, wantWarns = c.strictErrs, nil
				}
				if mode == "no features" && c.noFeatureErrs != nil {
					wantErrs = c.noFeatureErrs
				}
				if res.Valid != (len(wantErrs) == 0) {
					t.Errorf("Valid = %v, errors %q", res.Valid, describe(res.Errors))
				}
				checkLines(t, "errors", describe(res.Errors), wantErrs)
				warns, undecided := splitUndecided(describe(res.Warnings))
				checkLines(t, "warnings", warns, wantWarns)
				wantUndecided := c.undecided
				if wantUndecided == nil {
					wantUndecided = baseUndecided
				}
				if !reflect.DeepEqual(undecided, wantUndecided) && !(len(undecided) == 0 && len(wantUndecided) == 0) {
					t.Errorf("undecided whens on %q, want %q", undecided, wantUndecided)
				}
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
	if got, _ := splitUndecided(describe(res.Warnings)); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	// A second input whose records have their keys adds to the count.
	r2 := clusterBase()
	r2["id"] = 2.0
	ok := v.Validate([]map[string]interface{}{clusterBase(), r2}, "t-cluster:top/item", "g")
	merged := MergeResults(ok, res)
	want = []string{"id: List key 'id' is missing in 997 of 1002 items (first: item 3); YANG requires it in instance data"}
	if got, _ := splitUndecided(describe(merged.Warnings)); !reflect.DeepEqual(got, want) {
		t.Errorf("merged: got %q, want %q", got, want)
	}
	merged = MergeResults(merged, res)
	want = []string{"id: List key 'id' is missing in 1994 of 2002 items (first: item 3); YANG requires it in instance data"}
	if got, _ := splitUndecided(describe(merged.Warnings)); !reflect.DeepEqual(got, want) {
		t.Errorf("merged twice: got %q, want %q", got, want)
	}
	// Merging doesn't change the results merged.
	if got, _ := splitUndecided(describe(res.Warnings)); !strings.Contains(got[0], "997 of 1000") {
		t.Errorf("MergeResults changed its argument: %q", got)
	}

	// With StrictListKeys, each entry is an error.
	v = clusterValidator(t)
	v.StrictListKeys = true
	res = v.Validate(records, "t-cluster:top/item", "g")
	if warns, _ := splitUndecided(describe(res.Warnings)); res.Valid || len(res.Errors) != 997 || len(warns) != 0 {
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

// #345: a mandatory leaf with a when is required only while the when is
// true (RFC 7950 7.21.5): not when it is false, nor when gottp can't
// evaluate it.
func TestMandatoryLeafWithWhen(t *testing.T) {
	v := clusterValidator(t)
	r := clusterBase()
	r["name"] = "q"
	assertValid(t, v.Validate(r, "t-cluster:top/item", "g"))
	r["name"] = "x"
	if res := v.Validate(r, "t-cluster:top/item", "g"); res.Valid {
		t.Errorf("name 'x': want w and wm required, got valid")
	}
	// The record is incomplete: whether name is 'x' is not known.
	res := v.ValidateRecords([]map[string]interface{}{r}, "t-cluster:top/item", "g", nil, func(int) bool { return true }, false)
	assertValid(t, res)
}

// #345: with the supported features set, the nodes under a supported
// feature are required like any other, and none under an unsupported one.
func TestFeaturesSupported(t *testing.T) {
	v := clusterValidator(t)
	if unknown := v.moduleSet.SetFeatures([]string{"t-cluster:f"}); unknown != nil {
		t.Fatal(unknown)
	}
	// Conditional nodes under an absent non-presence container are not
	// required (absentRequirements), so r3 and r7 are present.
	r := clusterBase()
	r["r3"] = map[string]interface{}{}
	r["r7"] = map[string]interface{}{}
	res := v.Validate(r, "t-cluster:top/item", "g")
	want := []string{
		"m: Required field 'ff/m' is missing",    // ff
		"m: Required field 'gf/m' is missing",    // gf (uses g-feature { if-feature f; })
		"m: Required field 'r3/gc/m' is missing", // r3/gc (refine gc { if-feature f; })
		"ml: Field 'ml' has 0 entries, fewer than min-elements 1",
	}
	var paths []string
	for _, e := range res.Errors {
		paths = append(paths, e.Path)
	}
	checkLines(t, "errors", describe(res.Errors), want)
	if !reflect.DeepEqual(paths, []string{"t-cluster:top/item/ff", "t-cluster:top/item/gf", "t-cluster:top/item/r3/gc", "t-cluster:top/item/r7"}) {
		t.Errorf("paths %q", paths)
	}
	// A bare feature name names it in every module defining it.
	v = clusterValidator(t)
	if unknown := v.moduleSet.SetFeatures([]string{"f"}); unknown != nil {
		t.Fatal(unknown)
	}
	if res := v.Validate(r, "t-cluster:top/item", "g"); len(res.Errors) != 4 {
		t.Errorf("bare name: %q", describe(res.Errors))
	}
	// Names no module defines are ignored, with a warning: f is still
	// supported.
	v = clusterValidator(t)
	if unknown := v.moduleSet.SetFeatures([]string{"zz", "f", "t-cluster:nope"}); !reflect.DeepEqual(unknown, []string{"t-cluster:nope", "zz"}) {
		t.Errorf("unknown features %q", unknown)
	}
	res = v.Validate(r, "t-cluster:top/item", "g")
	if len(res.Errors) != 4 {
		t.Errorf("with unknown names: %q", describe(res.Errors))
	}
	warns, _ := splitUndecided(describe(res.Warnings))
	checkLines(t, "warnings", warns, []string{
		": YANGModules.Features names t-cluster:nope, zz, which no loaded YANG module defines; ignored"})
	if got, _ := splitUndecided(describe(MergeResults(res, v.Validate(r, "t-cluster:top/item", "g")).Warnings)); len(got) != 1 {
		t.Errorf("merged warnings %q", got)
	}
}

// yangsonHangs holds the cluster cases whose documents yangson 1.6.7
// doesn't finish validating (TestYangsonOracle).
var yangsonHangs = map[string]bool{
	"absent np container":             true,
	"np container from a grouping":    true,
	"config false np container":       true,
	"container with a true when":      true,
	"uses with a true when":           true,
	"active case's np container":      true,
	"list under min-elements, absent": true,
}

// yangsonTimedOut reports whether the oracle's verdict line is a timeout
// (yangson_oracle.py): no verdict, never an agreement.
func yangsonTimedOut(line string) bool {
	return strings.HasPrefix(line, "timeout:")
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
		var items []interface{}
		for _, r := range clusterRecords(c) {
			items = append(items, r)
		}
		docs = append(docs, map[string]interface{}{"t-cluster:top": map[string]interface{}{"item": items}})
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
		if yangsonTimedOut(lines[i]) {
			// yangson 1.6.7 doesn't finish on the seven documents
			// yangsonHangs names (absent np container, np container from
			// a grouping, config false np container, container with a true
			// when, uses with a true when, active case's np container,
			// list under min-elements, absent), each in a fresh process
			// too, on base as well; the oracle gives up on them. Any other
			// timeout is a lost verdict.
			if !yangsonHangs[c.name] {
				t.Errorf("%s: no yangson verdict: %s", c.name, lines[i])
			}
			continue
		}
		if c.gottpOnly != "" {
			continue
		}
		yangsonValid := lines[i] == "valid"
		errs := c.errs
		if c.noFeatureErrs != nil {
			errs = c.noFeatureErrs
		}
		want := len(errs) == 0 && c.yangsonInvalid == ""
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
	var extras []*ValidationError
	for _, w := range first.Warnings {
		if strings.HasPrefix(w.Field, "extra") {
			extras = append(extras, w)
		}
	}
	if len(extras) != 20 {
		t.Fatalf("want 20 warnings about extra fields, got %d", len(extras))
	}
	for i, w := range extras {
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

// #343: a group's records for a list with min-elements or max-elements
// are counted, but the count is a warning, as they may not be the entries
// of one list instance. A group without records is not checked.
func TestRecordCountWarning(t *testing.T) {
	v := clusterValidator(t)
	recs := func(n int) []map[string]interface{} {
		out := []map[string]interface{}{}
		for i := 0; i < n; i++ {
			out = append(out, map[string]interface{}{"id": float64(i)})
		}
		return out
	}
	for n, want := range map[int]string{
		0: "", 2: "", 3: "",
		1: "The group has 1 record for list 'lim', fewer than its min-elements 2; unless other groups or inputs add entries to the same list instance, YANG requires at least 2",
		4: "The group has 4 records for list 'lim', more than its max-elements 3; if they are entries of one list instance, YANG allows at most 3",
	} {
		res := v.Validate(recs(n), "t-cluster:lims/lim", "g")
		if !res.Valid {
			t.Errorf("%d records: Valid = false: %q", n, describe(res.Errors))
		}
		var got string
		if len(res.Warnings) > 0 {
			got = res.Warnings[0].Message
		}
		if len(res.Warnings) > 1 || got != want {
			t.Errorf("%d records: warnings %q, want %q", n, describe(res.Warnings), want)
		}
	}
	// A single record (a map) counts as one.
	if res := v.Validate(map[string]interface{}{"id": 1.0}, "t-cluster:lims/lim", "g"); len(res.Warnings) != 1 {
		t.Errorf("single record: %q", describe(res.Warnings))
	}
}

// #343: EntryLimits gives the limits of the list a yang= path names, for
// the runtime to count each list instance's entries in the results, and
// RecordOptions.Counted drops the records' count warning.
func TestEntryLimits(t *testing.T) {
	v := clusterValidator(t)
	lim, ok := v.EntryLimits("t-cluster:lims/lim")
	if !ok || lim != (EntryLimits{List: "lim", Key: "/t-cluster/lims/lim", Min: 2, Max: 3}) {
		t.Errorf("lims/lim: %+v, %v", lim, ok)
	}
	if _, ok := v.EntryLimits("t-cluster:lims"); ok {
		t.Error("a container has entry limits")
	}
	if _, ok := v.EntryLimits("t-cluster:nope"); ok {
		t.Error("a missing path has entry limits")
	}
	recs := []map[string]interface{}{{"id": 1.0}}
	if res := v.ValidateRecordsWith(recs, "t-cluster:lims/lim", "g", RecordOptions{Counted: true}); len(res.Warnings) != 0 {
		t.Errorf("Counted: warnings %q", describe(res.Warnings))
	}
}

// #343: yangson rejects an instance of lims/lim with fewer entries than
// min-elements or more than max-elements, as the runtime's count does.
func TestEntryCountsYangsonOracle(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	var docs []interface{}
	for n := 1; n <= 4; n++ {
		var entries []interface{}
		for i := 0; i < n; i++ {
			entries = append(entries, map[string]interface{}{"id": i})
		}
		docs = append(docs, map[string]interface{}{"t-cluster:lims": map[string]interface{}{"lim": entries}})
	}
	in, _ := json.Marshal(docs)
	cmd := exec.Command(py, "-I", filepath.Join("testdata", "yangson_oracle.py"), "testdata", "t-cluster")
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("yangson oracle: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 4 {
		t.Fatalf("yangson gave %d verdicts for 4 documents:\n%s", len(lines), out)
	}
	for n := 1; n <= 4; n++ {
		if yangsonTimedOut(lines[n-1]) {
			t.Errorf("%d entries: no yangson verdict: %s", n, lines[n-1])
			continue
		}
		if valid, want := lines[n-1] == "valid", n >= 2 && n <= 3; valid != want {
			t.Errorf("%d entries: yangson says %s, want valid=%v", n, lines[n-1], want)
		}
	}
}
