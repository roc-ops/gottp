package variable

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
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
