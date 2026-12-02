package strictyaml

import (
	"strings"
	"testing"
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
