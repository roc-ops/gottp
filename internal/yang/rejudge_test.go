package yang

import (
	"strings"
	"testing"
)

const rejudgeYANG = `module rj {
  namespace "urn:rj";
  prefix rj;
  container top {
    leaf n { type int16; }
    leaf s { type string { length "1..3"; pattern '[a-z]+'; } }
    leaf-list l { type int16; }
  }
}
`

// #762: Rejudge judges another value as a value check judged the one it
// saw: its type first, and only a value of the type by its restrictions.
func TestRejudge(t *testing.T) {
	ms := NewModuleSet()
	if err := ms.AddModule("rj", rejudgeYANG); err != nil {
		t.Fatal(err)
	}
	if err := ms.ProcessAllModules(); err != nil {
		t.Fatal(err)
	}
	v := NewValidator(ms)
	res := v.ValidateRecords([]map[string]interface{}{{"n": 99999, "s": "abcd", "l": []interface{}{"x"}}}, "rj:top", "g", nil, nil, false)
	byField := map[string]*ValidationError{}
	for _, e := range res.Errors {
		if e.Field == "l" && e.IsValueCheck() {
			t.Errorf("a leaf-list element's finding is no scalar value check: %s", e.Message)
		}
		if e.IsValueCheck() {
			byField[e.Field] = e
		}
	}
	n, s := byField["n"], byField["s"]
	if n == nil || s == nil {
		t.Fatalf("want value checks of n and s, got %v", res.Errors)
	}
	msgs := func(es []*ValidationError) string {
		var out []string
		for _, e := range es {
			if e.Line != 0 || e.Holder() == nil || !e.IsValueCheck() {
				t.Errorf("a re-judged finding with a line, no holder or no value check: %+v", e)
			}
			out = append(out, e.Message)
		}
		return strings.Join(out, "; ")
	}
	for _, tc := range []struct {
		e    *ValidationError
		v    interface{}
		want string
	}{
		{n, 5, ""},
		{n, 88888, "Field 'n' value is out of range in item 0"},
		{n, "abc", "Field 'n' has invalid type string in item 0, expected int16"},
		{n, true, "Field 'n' has invalid type bool in item 0, expected int16"},
		{s, "ab", ""},
		{s, "toolong", "Field 's' length is out of range in item 0"},
		{s, "A1", "Field 's' value \"A1\" does not match pattern '[a-z]+' in item 0"},
		{s, 7, "Field 's' has invalid type int in item 0, expected string"},
	} {
		if got := msgs(v.Rejudge(tc.e, tc.v)); got != tc.want {
			t.Errorf("Rejudge(%s, %#v) = %q, want %q", tc.e.Field, tc.v, got, tc.want)
		}
	}
}
