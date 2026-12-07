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
