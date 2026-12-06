package yang_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/yang"
)

const ifModule = `module example-if {
  yang-version 1.1;
  namespace "urn:example:if";
  prefix eif;
  revision 2026-12-01;
  revision 2026-01-15;
  feature wide-stats;
  identity if-type;
  identity ethernet { base if-type; }
  container interfaces {
    list interface {
      key name;
      leaf name { type string; }
      leaf type { type identityref { base if-type; } }
      leaf mtu { type uint16 { range "68..9216"; } }
      leaf enabled { type boolean; }
      leaf shutdown { type empty; }
      leaf in-octets { type uint64; }
      leaf offset { type int64; }
      leaf counter { type union { type uint64; type enumeration { enum unknown; } } }
      leaf-list address { type string; }
      leaf status { type enumeration { enum up; enum down; } }
      leaf wide { if-feature wide-stats; type string; }
    }
  }
  leaf hostname { type string; }
}
`

const extModule = `module example-ext {
  yang-version 1.1;
  namespace "urn:example:ext";
  prefix ext;
  import example-if { prefix eif; }
  revision 2026-12-02;
  augment "/eif:interfaces/eif:interface" {
    leaf speed { type uint32; }
  }
}
`

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"example-if@2026-12-01.yang":  {Data: []byte(ifModule)},
		"example-ext@2026-12-02.yang": {Data: []byte(extModule)},
	}
}

var testSet = []yang.Module{{Name: "example-if", Revision: "2026-12-01"}, {Name: "example-ext", Revision: "2026-12-02"}}

func newContext(t *testing.T, features []string) *yang.Context {
	t.Helper()
	c, err := yang.NewContext(testFS(), testSet, features)
	if err != nil {
		t.Fatalf("NewContext: %v", err)
	}
	return c
}

func validate(t *testing.T, c *yang.Context, doc string) *yang.Result {
	t.Helper()
	res, err := c.Validate([]byte(doc))
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if _, err := json.Marshal(res); err != nil {
		t.Fatal(err)
	}
	return res
}

const validDoc = `{
  "example-if:hostname": "edge-1.example.net",
  "example-if:interfaces": {
    "interface": [
      {
        "name": "Gi0/0",
        "type": "example-if:ethernet",
        "mtu": 1500,
        "enabled": true,
        "shutdown": [null],
        "in-octets": "18446744073709551615",
        "offset": "-9223372036854775808",
        "counter": "42",
        "address": ["192.0.2.1", "2001:db8::1"],
        "status": "up",
        "example-ext:speed": 1000
      },
      {"name": "Gi0/1", "counter": "unknown", "wide": "x"}
    ]
  }
}`

func TestValidDocument(t *testing.T) {
	res := validate(t, newContext(t, nil), validDoc)
	if !res.Valid || len(res.Errors) != 0 {
		t.Fatalf("want valid, got %+v", res.Errors)
	}
}

func TestInvalidDocumentCarriesPaths(t *testing.T) {
	doc := `{
  "example-if:interfaces": {
    "interface": [
      {"name": "Gi0/0", "mtu": 20, "status": "sideways", "in-octets": "-1", "bogus": 1},
      {"mtu": 1500}
    ]
  },
  "hostname": "x",
  "other-mod:thing": 1
}`
	res := validate(t, newContext(t, nil), doc)
	if res.Valid {
		t.Fatal("want invalid")
	}
	got := map[string][]string{}
	for _, e := range res.Errors {
		if e.Path == "" || e.Rule == "" || e.Message == "" {
			t.Errorf("error without path, rule or message: %+v", e)
		}
		got[e.Path] = append(got[e.Path], e.Rule)
	}
	want := map[string]string{
		"/example-if:interfaces/interface/mtu":       yang.RuleYANGError,
		"/example-if:interfaces/interface/status":    yang.RuleYANGError,
		"/example-if:interfaces/interface/in-octets": yang.RuleYANGError,
		"/example-if:interfaces/interface/name":      yang.RuleYANGError, // the second entry's key
		"/example-if:interfaces/interface/bogus":     yang.RuleYANGWarning,
		"/hostname":                                  yang.RuleMemberName,
		"/other-mod:thing":                           yang.RuleMemberName,
	}
	for path, rule := range want {
		if !contains(got[path], rule) {
			t.Errorf("want a %s at %s; got %+v", rule, path, res.Errors)
		}
	}
	// The order is the same on every run.
	again := validate(t, newContext(t, nil), doc)
	if !reflect.DeepEqual(res, again) {
		t.Errorf("two runs differ:\n%+v\n%+v", res, again)
	}
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func TestNotAJSONObject(t *testing.T) {
	c := newContext(t, nil)
	for _, doc := range []string{``, `[]`, `null`, `{"a": 1} {}`, `{"a":`} {
		if _, err := c.Validate([]byte(doc)); err == nil {
			t.Errorf("Validate(%q): want an error", doc)
		}
	}
}

func TestFeatures(t *testing.T) {
	doc := `{"example-if:interfaces": {"interface": [{"name": "Gi0/0", "wide": "x"}]}}`
	cases := []struct {
		name     string
		features []string
		valid    bool
	}{
		{"nil leaves if-feature unevaluated", nil, true},
		{"empty supports no feature", []string{}, false},
		{"listed feature", []string{"example-if:wide-stats"}, true},
		{"bare feature name", []string{"wide-stats"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := validate(t, newContext(t, tc.features), doc)
			if res.Valid != tc.valid {
				t.Fatalf("valid = %v, want %v: %+v", res.Valid, tc.valid, res.Errors)
			}
		})
	}
}

// A feature no module of the set defines is an error naming it, not a
// context that fails every document.
func TestUnknownFeature(t *testing.T) {
	for _, features := range [][]string{{"no-such-feature"}, {"example-if:wide-stats", "example-if:no-such-feature"}, {"other-mod:wide-stats"}} {
		_, err := yang.NewContext(testFS(), testSet, features)
		bad := features[len(features)-1]
		if err == nil || !strings.Contains(err.Error(), `"`+bad+`"`) {
			t.Errorf("features %q: want an error naming %q, got %v", features, bad, err)
		}
	}
}

func TestTwoRevisionsOfOneModule(t *testing.T) {
	fsys := testFS()
	fsys["example-if@2026-01-15.yang"] = &fstest.MapFile{Data: []byte(ifModule)}
	set := append([]yang.Module{{Name: "example-if", Revision: "2026-01-15"}}, testSet...)
	_, err := yang.NewContext(fsys, set, nil)
	if err == nil || !strings.Contains(err.Error(), "two revisions of module example-if") {
		t.Fatalf("want a two-revisions error, got %v", err)
	}
	_, err = yang.NewContext(fsys, append(set[1:2], testSet...), nil)
	if err == nil || !strings.Contains(err.Error(), "names example-if@2026-12-01 twice") {
		t.Fatalf("want a listed-twice error, got %v", err)
	}
}

func TestModuleSetErrors(t *testing.T) {
	cases := []struct {
		name string
		fsys fstest.MapFS
		set  []yang.Module
		want string
	}{
		{"missing file", fstest.MapFS{}, []yang.Module{{Name: "example-if", Revision: "2026-12-01"}}, "names example-if@2026-12-01, but there is no example-if@2026-12-01.yang"},
		{"empty set", testFS(), nil, "names no module"},
		{"wrong module", fstest.MapFS{"other@2026-12-01.yang": {Data: []byte(ifModule)}}, []yang.Module{{Name: "other", Revision: "2026-12-01"}}, "holds module example-if, not other"},
		{"wrong revision", fstest.MapFS{"example-if@2026-01-15.yang": {Data: []byte(ifModule)}}, []yang.Module{{Name: "example-if", Revision: "2026-01-15"}}, "latest revision is 2026-12-01"},
		{"path in name", testFS(), []yang.Module{{Name: "../example-if", Revision: "2026-12-01"}}, "no path separator"},
		{"import missing", testFS(), []yang.Module{{Name: "example-ext", Revision: "2026-12-02"}}, "example-if"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := yang.NewContext(tc.fsys, tc.set, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want an error containing %q, got %v", tc.want, err)
			}
		})
	}
}

// recordFS records every name opened through it.
type recordFS struct {
	fs.FS
	mu     sync.Mutex
	opened []string
}

func (r *recordFS) Open(name string) (fs.File, error) {
	r.mu.Lock()
	r.opened = append(r.opened, name)
	r.mu.Unlock()
	return r.FS.Open(name)
}

func (r *recordFS) ReadFile(name string) ([]byte, error) {
	r.mu.Lock()
	r.opened = append(r.opened, name)
	r.mu.Unlock()
	return fs.ReadFile(r.FS, name)
}

// NewContext reads exactly the files the module set names, from the
// fs.FS, and Validate reads none.
func TestReadsOnlyTheModuleSetsFiles(t *testing.T) {
	fsys := testFS()
	fsys["unrelated.yang"] = &fstest.MapFile{Data: []byte("module unrelated { prefix u; namespace urn:u; }")}
	rec := &recordFS{FS: fsys}
	c, err := yang.NewContext(rec, testSet, nil)
	if err != nil {
		t.Fatal(err)
	}
	validate(t, c, validDoc)
	got := append([]string(nil), rec.opened...)
	sort.Strings(got)
	want := []string{"example-ext@2026-12-02.yang", "example-if@2026-12-01.yang"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("opened %v, want %v", got, want)
	}
}

// The package builds its context with the code ParseWithValidation uses:
// the same records, validated through a template's yang= binding and as
// an RFC 7951 document, give the same messages.
func TestSameValidatorAsParseWithValidation(t *testing.T) {
	tmpl := `<group name="interfaces.interface*" yang="example-if:interfaces/interface">
{{ name | re("Gi\\S+") }} {{ mtu | to_int }} {{ status | WORD }}
</group>
`
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := ct.ParseWithValidation(gottp.Inputs{"_root_template_": "Gi0/0 20 up\nGi0/1 1500 sideways\n"}, nil, &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Modules: map[string]string{"example-if": ifModule}}})
	if err != nil {
		t.Fatal(err)
	}
	var fromParse []string
	for _, vr := range pr.ValidationResults {
		for _, e := range vr.Errors {
			fromParse = append(fromParse, e.Message)
		}
	}
	sort.Strings(fromParse)
	if len(fromParse) != 2 {
		t.Fatalf("want 2 errors from ParseWithValidation, got %v", fromParse)
	}

	doc := `{"example-if:interfaces": {"interface": [{"name": "Gi0/0", "mtu": 20, "status": "up"}, {"name": "Gi0/1", "mtu": 1500, "status": "sideways"}]}}`
	res := validate(t, newContext(t, nil), doc)
	var fromPkg []string
	for _, e := range res.Errors {
		fromPkg = append(fromPkg, e.Message)
	}
	sort.Strings(fromPkg)
	if !reflect.DeepEqual(fromParse, fromPkg) {
		t.Fatalf("messages differ:\nParseWithValidation %q\nyang.Validate       %q", fromParse, fromPkg)
	}
}

func TestModulesAndFile(t *testing.T) {
	c := newContext(t, nil)
	got := c.Modules()
	want := []yang.Module{{Name: "example-ext", Revision: "2026-12-02"}, {Name: "example-if", Revision: "2026-12-01"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Modules() = %v, want %v", got, want)
	}
	if f := (yang.Module{Name: "m"}).File(); f != "m.yang" {
		t.Errorf("File() = %q", f)
	}
	var e error = yang.Error{Path: "/m:x", Rule: yang.RuleYANGError, Message: "bad"}
	if !errors.As(e, new(yang.Error)) || e.Error() != "/m:x: bad (yang-error)" {
		t.Errorf("Error() = %q", e.Error())
	}
}
