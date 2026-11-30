package variable

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

// TestINIConfigparser checks the ini loader against Python TTP 0.10.1's
// load_ini (configparser) on each text of testdata/ini_configparser.json,
// written by ini_configparser.py: the values, the sections' and options'
// order, and the texts whose interpolation raises (#307, #370).
func TestINIConfigparser(t *testing.T) {
	data, err := os.ReadFile("testdata/ini_configparser.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]struct {
		Text string                 `json:"text"`
		Want map[string]interface{} `json:"want"`
		Top  []string               `json:"top"`
		Keys map[string][]string    `json:"keys"`
		Err  *string                `json:"err"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			l := NewLoader()
			got, err := l.LoadTag(c.Text, nil, "ini", "")
			if c.Err != nil {
				var ie *INIInterpolationError
				if !errors.As(err, &ie) || ie.Kind != *c.Err {
					t.Fatalf("error = %v, want %s", err, *c.Err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.Want) {
				t.Fatalf("got %#v, want %#v", got, c.Want)
			}
			if len(c.Top) > 1 && !reflect.DeepEqual(l.TopKeyOrder(got), c.Top) {
				t.Errorf("sections %v, want %v", l.TopKeyOrder(got), c.Top)
			}
			order := l.KeyOrder(got)
			for sec, keys := range c.Keys {
				if len(keys) < 2 {
					continue
				}
				if k, _ := order.Var(sec).Keys(nil); !reflect.DeepEqual(k, keys) {
					t.Errorf("section %q keys %v, want %v", sec, k, keys)
				}
			}
		})
	}
}

// The include= files are read first and the tag's text over them, into one
// configparser: a [DEFAULT] in a file reaches the text's sections, and a
// section written in both is merged.
func TestINIIncludedFiles(t *testing.T) {
	l := NewLoader()
	got, err := l.LoadTag("[a]\ny = %(site)s-2\n[b]\nz = 3\n", []string{"[DEFAULT]\nsite = lab\n[a]\nx = 1\ny = 0\n"}, "ini", "")
	if err != nil {
		t.Fatal(err)
	}
	// Python: {'DEFAULT': {'site': 'lab'}, 'a': {'site': 'lab', 'x': '1', 'y': 'lab-2'}, 'b': {'site': 'lab', 'z': '3'}}
	want := map[string]interface{}{
		"DEFAULT": map[string]interface{}{"site": "lab"},
		"a":       map[string]interface{}{"site": "lab", "x": "1", "y": "lab-2"},
		"b":       map[string]interface{}{"site": "lab", "z": "3"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if k, _ := l.KeyOrder(got).Var("a").Keys(nil); !reflect.DeepEqual(k, []string{"site", "x", "y"}) {
		t.Errorf("section a keys %v", k)
	}
}

// A <vars> value with a bytes literal fails the load: Python makes bytes,
// which gottp has no value for (#242). A name starting with b, and a
// string holding b"", are no bytes.
func TestBytesLiteralVar(t *testing.T) {
	for _, text := range []string{
		`b = b"x"`,
		`b = B'x'`,
		`b = rb"x"`,
		`b = Br'x'`,
		`d = {"a": b"x"}`,
		"d = [\n  1,\n  b\"x\",\n]",
		`{"a": b"x"}`,
	} {
		_, err := NewLoader().Load(text, "python")
		if !errors.Is(err, ErrBytesVar) {
			t.Errorf("%q: error = %v, want ErrBytesVar", text, err)
		}
	}
	got, err := NewLoader().Load("bx = 1\ns = 'b\"x\"'\nc = bx\n", "python")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]interface{}{"bx": 1, "s": `b"x"`, "c": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// An include= file is read with universal newlines, as configparser's
// read(file) opens it, so "\r" ends a line there; the tag's text is
// read_string's, split on "\n" only (the "cr only in text" case).
func TestINIIncludedFileCROnly(t *testing.T) {
	l := NewLoader()
	got, err := l.LoadTag("[c]\nz = 3\n", []string{"[a]\rx = 1\r[b]\ry = 2\r"}, "ini", "")
	if err != nil {
		t.Fatal(err)
	}
	// Python: {'a': {'x': '1'}, 'b': {'y': '2'}, 'c': {'z': '3'}}
	want := map[string]interface{}{
		"a": map[string]interface{}{"x": "1"},
		"b": map[string]interface{}{"y": "2"},
		"c": map[string]interface{}{"z": "3"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// A ParsingError reads to the end of the text, and the warning says so;
// the other read errors stop the read where they are raised.
func TestINIReadErrorWarning(t *testing.T) {
	l := NewLoader()
	if _, err := l.LoadTag("[a]\nnodelim\ny = 2\n", nil, "ini", ""); err != nil {
		t.Fatal(err)
	}
	if len(l.Warnings) != 1 || !strings.Contains(l.Warnings[0], "reads the rest of the text") {
		t.Errorf("ParsingError warnings %q", l.Warnings)
	}
	l = NewLoader()
	if _, err := l.LoadTag("[a]\nx = 1\nx = 2\n", nil, "ini", ""); err != nil {
		t.Fatal(err)
	}
	if len(l.Warnings) != 1 || !strings.Contains(l.Warnings[0], "stops reading the text there") {
		t.Errorf("DuplicateOptionError warnings %q", l.Warnings)
	}
}

// A yaml !!binary value, which PyYAML loads as bytes, fails as a bytes
// literal does (#242).
func TestYAMLBinaryVar(t *testing.T) {
	for _, text := range []string{"B: !!binary aGVsbG8=\n", "D:\n  k: [!!binary aGVsbG8=]\n", "B: !<tag:yaml.org,2002:binary> aGVsbG8=\n"} {
		if _, err := NewLoader().LoadTag(text, nil, "yaml", ""); !errors.Is(err, ErrBytesVar) {
			t.Errorf("%q: err %v, want ErrBytesVar", text, err)
		}
	}
	if v, err := NewLoader().LoadTag("B: '!!binary aGVsbG8='\n", nil, "yaml", ""); err != nil || v["B"] != "!!binary aGVsbG8=" {
		t.Errorf("quoted: %v %v", v, err)
	}
}

// A bytes literal next to a str literal is Python's SyntaxError, which the
// error names; it still fails as a bytes literal does.
func TestMixedBytesLiteralVar(t *testing.T) {
	for _, text := range []string{`x = "a" b"b"`, `x = b"a" "b"`, `x = b"a" b"b" "c"`, `{"k": "a" b"b"}`} {
		_, err := NewLoader().Load(text, "python")
		if !errors.Is(err, ErrBytesVar) || !strings.Contains(fmt.Sprint(err), "cannot mix bytes and nonbytes literals") {
			t.Errorf("%q: error = %v", text, err)
		}
	}
	if _, err := NewLoader().Load(`x = b"a" b"b"`, "python"); !errors.Is(err, ErrBytesVar) || strings.Contains(err.Error(), "cannot mix") {
		t.Errorf("bytes only: error = %v", err)
	}
}
