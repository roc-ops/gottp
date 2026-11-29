package output

import (
	"reflect"
	"testing"
)

// formatTable returns an error wherever Python TTP's table() raises, instead
// of dropping the item silently.
func TestFormatTableErrorsWhereTTPRaises(t *testing.T) {
	m := func(kv ...string) map[string]interface{} {
		r := map[string]interface{}{}
		for i := 0; i < len(kv); i += 2 {
			r[kv[i]] = kv[i+1]
		}
		return r
	}
	cases := []struct {
		name   string
		data   interface{}
		kwargs map[string]interface{}
	}{
		// TTP: AttributeError, 'str' object has no attribute 'keys'.
		{"key with a non-dict value", []interface{}{
			map[string]interface{}{"interfaces": []interface{}{m("intf", "Lo0"), m("intf", "Lo1")}},
			map[string]interface{}{"interfaces": m("intf", "Gi1", "desc", "up")},
		}, map[string]interface{}{"key": "name"}},
		// TTP: KeyError.
		{"strict path not found", []interface{}{m("a", "1")}, map[string]interface{}{"path": "nope"}},
		// An attribute value is a string, true in Python: strict stays on.
		{"strict=\"False\" attribute", []interface{}{m("a", "1")}, map[string]interface{}{"path": "nope", "strict": "False"}},
		// TTP: TypeError, list indices must be integers.
		{"path through a list", []interface{}{
			map[string]interface{}{"top": []interface{}{map[string]interface{}{"sub": m("x", "1")}}},
		}, map[string]interface{}{"path": "top.sub"}},
		// TTP: AttributeError on the row's keys.
		{"row is not a dict", []interface{}{[]interface{}{"x"}}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := formatTable(c.data, nil, c.kwargs)
			if err == nil {
				t.Fatalf("want an error, got %v", got)
			}
		})
	}
}

func TestFormatTableStrictFalseAndDuplicateHeaders(t *testing.T) {
	// strict=False (a real bool) gives {} for a missing path, which is skipped.
	got, err := formatTable([]interface{}{map[string]interface{}{"a": "1"}}, nil,
		map[string]interface{}{"path": "nope", "strict": false})
	if err != nil || !reflect.DeepEqual(got, [][]interface{}{{}}) {
		t.Fatalf("strict=False: got %v, %v", got, err)
	}
	// As TTP's headers.index(k), a value fills only the first column named k.
	got, err = formatTable([]interface{}{[]interface{}{map[string]interface{}{"ip": "1.1.1.1"}}}, nil,
		map[string]interface{}{"headers": "ip,ip"})
	want := [][]interface{}{{"ip", "ip"}, {"1.1.1.1", ""}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("duplicate headers: got %v, want %v (err %v)", got, want, err)
	}
}
