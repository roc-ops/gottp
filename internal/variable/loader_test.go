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

// TestLoadPythonExpression checks a text that defines no names, which
// Python TTP's load_python_exec evals: a dict literal loads, comments load
// nothing, and anything else is an error.
func TestLoadPythonExpression(t *testing.T) {
	got, err := NewLoader().LoadPython("# c\n{\n  'a': 1,  # c\n  2: (3, None),\n  'a': True,\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"a": true, "2": []interface{}{3, nil}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dict: got %#v, want %#v", got, want)
	}
	if got, err := NewLoader().LoadPython("# only a comment\n"); err != nil || len(got) != 0 {
		t.Errorf("comments: got %#v, %v; want no variables", got, err)
	}
	// A text that is a string is its docstring: exec sets __doc__, as
	// Python TTP gives it (#904).
	if got, err := NewLoader().LoadPython(`"abc"`); err != nil || !reflect.DeepEqual(got, map[string]interface{}{"__doc__": "abc"}) {
		t.Errorf(`LoadPython("abc") = %#v, %v; want __doc__ "abc"`, got, err)
	}
	for _, text := range []string{"[1, 2]", `{"a": 1 + 2}`, "dict(a=1)", "hello world"} {
		if got, err := NewLoader().LoadPython(text); err == nil {
			t.Errorf("LoadPython(%q) = %#v, want an error", text, got)
		}
	}
}

// TestLoadPythonNames checks that only a name is read as an assignment
// target, and that a value naming an earlier variable is its value.
func TestLoadPythonNames(t *testing.T) {
	l := NewLoader()
	got, err := l.LoadPython("a = 1\nb = a\nf(x=1)\nc == 2\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]interface{}{"a": 1, "b": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
	if want := []string{"f(x=1)", "c == 2"}; !reflect.DeepEqual(l.Skipped, want) {
		t.Errorf("Skipped = %q, want %q", l.Skipped, want)
	}
}

// TestLoadCSV checks Python TTP's load_csv: rows keyed by the first column
// (or key=), without it; blank rows skipped; short rows; the last row of a
// key wins.
func TestLoadCSV(t *testing.T) {
	data := "k,v,w\nGi1,one,uno\n\nGi2\nGi1,again\n"
	got, err := NewLoader().LoadCSV(data, "")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{
		"Gi1": map[string]interface{}{"v": "again"},
		"Gi2": map[string]interface{}{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
	got, err = NewLoader().LoadCSV("k,v\nGi1,one\n", "v")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]interface{}{"one": map[string]interface{}{"k": "Gi1"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("key=v: got %#v, want %#v", got, want)
	}
	// A quoted field keeps its newline, where TTP's splitlines() drops it
	// (KNOWN_DIFFERENCES.md).
	got, err = NewLoader().LoadCSV("k,v\nGi1,\"line1\nline2\"\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]interface{}{"Gi1": map[string]interface{}{"v": "line1\nline2"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("quoted newline: got %#v, want %#v", got, want)
	}
	for _, c := range []struct{ data, key string }{
		{"k,v\nGi1,one\n", "zz"},     // no such column
		{"k,v\nGi1,one,extra\n", ""}, // more columns than headers
		{"k,v\none\n", "v"},          // no key column
	} {
		if got, err := NewLoader().LoadCSV(c.data, c.key); err == nil {
			t.Errorf("LoadCSV(%q, %q) = %#v, want an error", c.data, c.key, got)
		}
	}
}

// TestLoadTag checks include= data: after the body for yaml, under the
// body for ini.
func TestLoadTag(t *testing.T) {
	got, err := NewLoader().LoadTag("a: body\n", []string{"b: file\n"}, "YAML", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]interface{}{"a": "body", "b": "file"}; !reflect.DeepEqual(got, want) {
		t.Errorf("yaml: got %#v, want %#v", got, want)
	}
	got, err = NewLoader().LoadTag("[s]\na = body\n", []string{"[s]\na = file\nb: file\n[t]\nc = 1\n"}, "ini", "")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{
		"s": map[string]interface{}{"a": "body", "b": "file"},
		"t": map[string]interface{}{"c": "1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ini: got %#v, want %#v", got, want)
	}
	got, err = NewLoader().LoadINI("[s]\nurl = http://x\n")
	if err != nil || !reflect.DeepEqual(got, map[string]interface{}{"s": map[string]interface{}{"url": "http://x"}}) {
		t.Errorf("ini first delimiter: got %#v, %v", got, err)
	}
}
