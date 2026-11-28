package variable

import (
	"reflect"
	"testing"
)

// TestLoadPythonMultiLine checks values written over several lines. The
// expected values are what Python 3 evaluates the <vars> text to (TTP
// loads <vars> with exec).
func TestLoadPythonMultiLine(t *testing.T) {
	data := `
c1 = [
"del(vlan)",
"contains_val(interface, 'Loop')"
]
c2 = [
    "exclude(']')",  # a ] in a string
    'replace("(", "{")',
]
c3 = []
c4 = [
]
d = {
    "k": ["a", "b"],
    "re": "\d{1,3}",
}
e = {
    "re": "x{",
}
c5 = [
    "del(vlan)",
]  # a comment after the list
c6 = ["upper"]  # one line
n = 5 # c
h = "a # b"  # only the second # starts a comment
t0 = '''it's ['''
t1 = ["""del(vlan)""", '''contains_val(interface, 'Loop')''']
after = "x"
`
	want := map[string]interface{}{
		"c1":    []interface{}{"del(vlan)", "contains_val(interface, 'Loop')"},
		"c2":    []interface{}{"exclude(']')", `replace("(", "{")`},
		"c3":    []interface{}{},
		"c4":    []interface{}{},
		"d":     map[string]interface{}{"k": []interface{}{"a", "b"}, "re": `\d{1,3}`},
		"e":     map[string]interface{}{"re": "x{"},
		"c5":    []interface{}{"del(vlan)"},
		"c6":    []interface{}{"upper"},
		"n":     5,
		"h":     "a # b",
		"t0":    "it's [",
		"t1":    []interface{}{"del(vlan)", "contains_val(interface, 'Loop')"},
		"after": "x",
	}
	got, err := NewLoader().LoadPython(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("LoadPython:\n got  %#v\n want %#v", got, want)
	}
}
