package gottp

import (
	"strings"
	"testing"
)

// The group attribute str_to_unicode="" warns that gottp doesn't support
// it, as functions="str_to_unicode" does (#251).
func TestUnsupportedGroupFunctionAttributeWarns(t *testing.T) {
	ct, err := CompileTemplate("<group name=\"g\" str_to_unicode=\"\">\ni {{ n }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range ct.GetWarnings() {
		found = found || strings.Contains(w, `group function "str_to_unicode" is a Python TTP function that is not supported by gottp`)
	}
	if !found {
		t.Errorf("warnings %q", ct.GetWarnings())
	}
}

// A group set() whose key is None or a bool makes the JSON text of that
// value the key, with a compile warning; a tuple key fails the parse
// (#322). Python TTP keeps the Python value as the key.
func TestGroupSetNonStringKey(t *testing.T) {
	ct, err := CompileTemplate("<group name=\"g\" set=\"a, None\">\nv {{ a }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range ct.GetWarnings() {
		found = found || strings.Contains(w, "(#322)") && strings.Contains(w, `the key is "null"`)
	}
	if !found {
		t.Errorf("warnings %q", ct.GetWarnings())
	}
	ct, err = CompileTemplate("<group name=\"g\" set=\"(1, 2)\">\nv {{ a }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ct.Parse(Inputs{"Default_Input": "v 1\n"}, nil, nil); err == nil || !strings.Contains(err.Error(), "TypeError: keys must be str, int, float, bool or None, not tuple") {
		t.Errorf("tuple key: error = %v", err)
	}
	// A string key gives no warning.
	ct, err = CompileTemplate("<group name=\"g\" set=\"a, b\">\nv {{ a }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "#322") {
			t.Errorf("warning %q", w)
		}
	}
}
