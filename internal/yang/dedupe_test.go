package yang

import (
	"fmt"
	"sort"
	"testing"
)

// dedupeValidator validates against a module with a container system
// holding a container limits, whose leaf b is an int16.
func dedupeValidator(t *testing.T) *Validator {
	t.Helper()
	ms := NewModuleSet()
	if err := ms.AddModule("dd", `module dd { namespace "urn:dd"; prefix dd; container system { config false; container limits { leaf b { type int16; } } } }`); err != nil {
		t.Fatal(err)
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatal(err)
	}
	return NewValidator(ms)
}

func dedupeKeys(results map[string]*ValidationResult) []string {
	var out []string
	for k, r := range results {
		for _, e := range r.Errors {
			out = append(out, fmt.Sprintf("%s %s %s", k, e.Field, e.Message))
		}
	}
	sort.Strings(out)
	return out
}

// #714: two checks that are not copies (no RecordOptions.Secondary) of the
// same value at the same schema node: the nearest's finding is kept. A
// value that changed between the two checks is not the same value, so
// both findings are kept.
func TestDedupeResultsKeepsNearest(t *testing.T) {
	v := dedupeValidator(t)
	t.Run("same value", func(t *testing.T) {
		limits := map[string]interface{}{"b": int64(99999)}
		results := map[string]*ValidationResult{
			"system": v.ValidateRecordsWith(map[string]interface{}{"limits": limits}, "dd:system", "system", RecordOptions{}),
			"limits": v.ValidateRecordsWith(limits, "dd:system/limits", "limits", RecordOptions{}),
		}
		DedupeResults(results, nil)
		got := dedupeKeys(results)
		if len(got) != 1 || got[0] != "limits b Field 'b' value is out of range" || !results["system"].Valid {
			t.Errorf("got %q", got)
		}
	})
	t.Run("value changed between the checks", func(t *testing.T) {
		limits := map[string]interface{}{"b": int64(99999)}
		first := v.ValidateRecordsWith(limits, "dd:system/limits", "limits", RecordOptions{})
		limits["b"] = int64(-99999)
		results := map[string]*ValidationResult{
			"limits": first,
			"system": v.ValidateRecordsWith(map[string]interface{}{"limits": limits}, "dd:system", "system", RecordOptions{}),
		}
		DedupeResults(results, nil)
		if got := dedupeKeys(results); len(got) != 2 {
			t.Errorf("got %q, want both", got)
		}
	})
}

// #727 review F3: the nearest check's finding is kept even when it has no
// sample line and a farther one has: no line is better than another
// record's line.
func TestDedupeResultsNearestWithoutLine(t *testing.T) {
	v := dedupeValidator(t)
	limits := map[string]interface{}{"b": int64(99999)}
	at := func(int, string) (Position, bool) { return Position{Input: "In", Line: 5, Column: 1}, true }
	results := map[string]*ValidationResult{
		"system": v.ValidateRecordsWith(map[string]interface{}{"limits": limits}, "dd:system", "system", RecordOptions{Loc: at}),
		"limits": v.ValidateRecordsWith(limits, "dd:system/limits", "limits", RecordOptions{}),
	}
	DedupeResults(results, nil)
	got := dedupeKeys(results)
	if len(got) != 1 || got[0] != "limits b Field 'b' value is out of range" || results["limits"].Errors[0].Line != 0 {
		t.Errorf("got %q", got)
	}
}

// #727 review F4: only a scalar value is printed for the comparison; a
// finding about a list or a dict is never merged with another check's
// (a duplicate, never a miss).
func TestDedupeResultsCompositeValueKept(t *testing.T) {
	ms := NewModuleSet()
	if err := ms.AddModule("dc", `module dc { namespace "urn:dc"; prefix dc; container system { config false; container limits { container inner { leaf b { type int16; } } } } }`); err != nil {
		t.Fatal(err)
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatal(err)
	}
	v := NewValidator(ms)
	limits := map[string]interface{}{"inner": []interface{}{map[string]interface{}{"b": int64(1)}, map[string]interface{}{"b": int64(2)}}}
	results := map[string]*ValidationResult{
		"system": v.ValidateRecordsWith(map[string]interface{}{"limits": limits}, "dc:system", "system", RecordOptions{}),
		"limits": v.ValidateRecordsWith(limits, "dc:system/limits", "limits", RecordOptions{}),
	}
	before := dedupeKeys(results)
	DedupeResults(results, nil)
	if got := dedupeKeys(results); len(before) < 2 || len(got) != len(before) {
		t.Errorf("before %q, after %q: want none dropped", before, got)
	}
}

// #727 round 3, M1 safety net: two checks at the same schema depth whose
// copies point at different lines are both kept; the nearer by template
// depth replaces only a copy at the same line.
func TestDedupeResultsSameDepthOtherLine(t *testing.T) {
	v := dedupeValidator(t)
	line := func(n int) Locator {
		return func(int, string) (Position, bool) { return Position{Input: "In", Line: n, Column: 1}, true }
	}
	for _, tc := range []struct {
		name   string
		l1, l2 int
		want   int
	}{{"other line", 2, 3, 2}, {"same line", 2, 2, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			limits := map[string]interface{}{"b": int64(99999)}
			results := map[string]*ValidationResult{
				"a": v.ValidateRecordsWith(limits, "dd:system/limits", "a", RecordOptions{Loc: line(tc.l1), Nesting: 1}),
				"b": v.ValidateRecordsWith(limits, "dd:system/limits", "b", RecordOptions{Loc: line(tc.l2), Nesting: 2}),
			}
			DedupeResults(results, nil)
			if got := dedupeKeys(results); len(got) != tc.want {
				t.Errorf("got %q, want %d", got, tc.want)
			}
		})
	}
}

// #737: a secondary copy about another value than the finding that is not
// secondary (the value changed between the checks) is never dropped for
// it: the value the output holds is named too. A secondary copy about the
// same value is dropped, as before.
func TestDedupeResultsSecondaryOtherValueKept(t *testing.T) {
	v := dedupeValidator(t)
	sec := func(int, string) bool { return true }
	for _, tc := range []struct {
		name    string
		changed bool
		want    []string
	}{
		{"value changed", true, []string{"first b -99999", "view b 99999"}},
		{"same value", false, []string{"first b 99999"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limits := map[string]interface{}{"b": int64(99999)}
			if tc.changed {
				limits["b"] = int64(-99999)
			}
			first := v.ValidateRecordsWith(limits, "dd:system/limits", "first", RecordOptions{})
			limits["b"] = int64(99999)
			results := map[string]*ValidationResult{
				"first": first,
				"view":  v.ValidateRecordsWith(limits, "dd:system/limits", "view", RecordOptions{Secondary: sec}),
			}
			DedupeResults(results, nil)
			var got []string
			for _, k := range []string{"first", "view"} {
				for _, e := range results[k].Errors {
					got = append(got, fmt.Sprintf("%s %s %v", k, e.Field, e.val))
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
