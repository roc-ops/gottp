package strictyaml

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type inner struct {
	Name string `yaml:"name"`
}

type doc struct {
	Version int               `yaml:"format_version"`
	Text    string            `yaml:"text"`
	Flag    bool              `yaml:"flag"`
	Inner   *inner            `yaml:"inner"`
	Map     map[string]string `yaml:"map"`
	Rec     *doc              `yaml:"rec"`
}

func TestDecode(t *testing.T) {
	good := "format_version: 1\ntext: '15.2'\nflag: true\ninner: {name: x}\nmap: {a: b}\nrec: {text: 2026-12-01T10:00:00Z}\n"
	var d doc
	if err := Decode([]byte(good), &d); err != nil {
		t.Fatalf("good: %v", err)
	}
	if d.Version != 1 || d.Text != "15.2" || !d.Flag || d.Inner.Name != "x" || d.Map["a"] != "b" || d.Rec.Text != "2026-12-01T10:00:00Z" {
		t.Fatalf("decoded wrong: %+v", d)
	}
	bad := map[string]string{
		"unknown field":   "text: a\nextra: 1\n",
		"nested unknown":  "inner: {name: x, nmae: y}\n",
		"want a string":   "text: 15.2\n",
		"want an integer": "format_version: '1'\n",
		"true or false":   "flag: yes please\n",
		"already defined": "text: a\ntext: b\n",
		"null":            "text:\n",
		"empty":           "",
		"more than one":   "text: a\n---\ntext: b\n",
		"aliases":         "text: &a x\nrec: {text: *a}\n",
		"want a mapping":  "- a\n",
		"map key dup":     "map: {a: b, a: c}\n",
	}
	for name, src := range bad {
		var d doc
		err := Decode([]byte(src), &d)
		if err == nil {
			t.Errorf("%s: decoded without error", name)
			continue
		}
		want := name
		switch name {
		case "map key dup":
			want = "already defined"
		case "nested unknown":
			want = "unknown field"
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %q doesn't say %q", name, err, want)
		}
	}
}

// twoForms is a value written as a boolean or a list of strings.
type twoForms struct {
	Bool bool
	List []string
}

func (twoForms) CheckYAML(n *yaml.Node) error {
	if n.Kind == yaml.SequenceNode || (n.Kind == yaml.ScalarNode && n.Tag == "!!bool") {
		return nil
	}
	return errors.New("want true or a list")
}

func (f *twoForms) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.SequenceNode {
		return n.Decode(&f.List)
	}
	return n.Decode(&f.Bool)
}

// A NodeChecker type checks its own node, in place of the decoder's type
// checks; anchors, aliases and nulls are still refused.
func TestDecodeNodeChecker(t *testing.T) {
	type doc struct {
		V twoForms `yaml:"v"`
	}
	for in, want := range map[string]twoForms{
		"v: true\n":   {Bool: true},
		"v: [a, b]\n": {List: []string{"a", "b"}},
	} {
		var d doc
		if err := Decode([]byte(in), &d); err != nil {
			t.Errorf("%q: %v", in, err)
		} else if !reflect.DeepEqual(d.V, want) {
			t.Errorf("%q: got %+v", in, d.V)
		}
	}
	for _, in := range []string{"v: 'yes'\n", "v: {a: 1}\n", "v: null\n", "v: &x true\n"} {
		var d doc
		if err := Decode([]byte(in), &d); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestDecodeIntegerKeys(t *testing.T) {
	type numbered struct {
		Items map[int]string `yaml:"items"`
	}
	var n numbered
	if err := Decode([]byte("items:\n  1: a\n  2: b\n"), &n); err != nil {
		t.Fatalf("good: %v", err)
	}
	if n.Items[1] != "a" || n.Items[2] != "b" {
		t.Fatalf("decoded wrong: %+v", n)
	}
	for in, want := range map[string]string{
		"items:\n  a: x\n":         "keys must be integers",
		"items:\n  '1': x\n":       "keys must be integers",
		"items:\n  1: a\n  1: b\n": "already defined",
	} {
		if err := Decode([]byte(in), &numbered{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want an error with %q, got %v", in, want, err)
		}
	}
}
