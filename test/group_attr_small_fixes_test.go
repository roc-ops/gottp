package test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// The group attribute str_to_unicode="" warns that gottp doesn't support
// it, as functions="str_to_unicode" does (#251).
func TestUnsupportedGroupFunctionAttributeWarns(t *testing.T) {
	ct, err := gottp.CompileTemplate("<group name=\"g\" str_to_unicode=\"\">\ni {{ n }}\n</group>")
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

// A group set() whose key is None, a bool or a number makes the
// json.dumps text of that value the key, with a compile warning; a tuple
// key fails the compile (#322). Python TTP keeps the Python value as the key.
func TestGroupSetNonStringKey(t *testing.T) {
	ct, err := gottp.CompileTemplate("<group name=\"g\" set=\"a, None\">\nv {{ a }}\n</group>")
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
	// A tuple key fails the compile.
	for _, attr := range []string{`(1, 2)`, `x, (1, 2)`} {
		if _, err := gottp.CompileTemplate("<group name=\"g\" set=\"" + attr + "\">\nv {{ a }}\n</group>"); err == nil || !strings.Contains(err.Error(), "TypeError: keys must be str, int, float, bool or None, not") {
			t.Errorf("set=%q: error = %v", attr, err)
		}
	}
	// A later source kwarg doesn't override an earlier target kwarg.
	ct, err = gottp.CompileTemplate("<group name=\"g\" set=\"target='y', source=None\">\nv {{ a }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "#322") {
			t.Errorf("target='y', source=None: warning %q", w)
		}
	}
	// A string key gives no warning.
	ct, err = gottp.CompileTemplate("<group name=\"g\" set=\"a, b\">\nv {{ a }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "#322") {
			t.Errorf("warning %q", w)
		}
	}
}

// A group set() key that isn't a string is the Python dict key Python TTP
// writes: equal keys (True, 1 and 1.0) are one key, which keeps the text
// of the first; a key whose text another key of the record already has
// (None and the variable null) fails the parse, as gottp's string keys
// can't keep both (#322).
func TestGroupSetPythonKeyIdentity(t *testing.T) {
	for _, tc := range []struct{ name, funcs, want, err string }{
		{"variable null", `set('x', None)`, "", `the record's key is Python's None, whose result key "null" the record already has as Python's 'null'`},
		{"string null after None", `set('x', None) | set('y', 'null')`, "", `the record's key is Python's 'null', whose result key "null" the record already has as Python's None`},
		{"1 then True", `set('x', 1) | set('y', True)`, `{"a":"1","1":"y"}`, ""},
		{"True then 1", `set('x', True) | set('y', 1)`, `{"a":"1","true":"y"}`, ""},
		{"1 then 1.0", `set('x', 1) | set('y', 1.0)`, `{"a":"1","1":"y"}`, ""},
		{"None twice", `set('x', None) | set('y', None)`, `{"a":"1","null":"y"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := "<group name=\"g\" functions=\"" + tc.funcs + "\">\nv {{ a }}\n</group>"
			if tc.name == "variable null" {
				tmpl = "<group name=\"g\" functions=\"" + tc.funcs + "\">\nv {{ null }}\n</group>"
			}
			ct, err := gottp.CompileTemplate(tmpl)
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "v 1\n"}, nil, nil)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Errorf("error = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var want interface{}
			if err := json.Unmarshal([]byte(`[{"g":`+tc.want+`}]`), &want); err != nil {
				t.Fatal(err)
			}
			got, _ := json.Marshal(res)
			wb, _ := json.Marshal(want)
			if string(got) != string(wb) {
				t.Errorf("result %s, want %s", got, wb)
			}
		})
	}
}
