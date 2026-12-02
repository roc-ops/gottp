package parser_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

type diff struct {
	Path, Kind, Expected, Actual string
}

func compare(t *testing.T, expected, actual string) []diff {
	t.Helper()
	ds, err := parser.Compare([]byte(expected), []byte(actual))
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	var out []diff
	for _, d := range ds {
		checkResultJSON(t, "difference", d)
		out = append(out, diff{d.Path, d.Kind, string(d.Expected), string(d.Actual)})
	}
	return out
}

func TestCompareEqual(t *testing.T) {
	// Key order and whitespace don't matter; the JSON value does.
	if ds := compare(t, `{"a": 1, "b": [1, {"c": null}]}`, `{"b":[1,{"c":null}],"a":1}`); ds != nil {
		t.Fatalf("want no differences, got %+v", ds)
	}
}

func TestComparePointersEscapeSlashAndTilde(t *testing.T) {
	got := compare(t,
		`{"a/b": {"m~n": 1, "~/": "x"}, "": 2}`,
		`{"a/b": {"m~n": 2, "~/": "y"}, "": 3}`)
	want := []diff{
		{"/", parser.DiffChanged, "2", "3"},
		{"/a~1b/m~0n", parser.DiffChanged, "1", "2"},
		{"/a~1b/~0~1", parser.DiffChanged, `"x"`, `"y"`},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCompareMissingAndExtraKeys(t *testing.T) {
	got := compare(t,
		`{"keep": 1, "gone": {"x": [1]}, "nested": {"old": true}}`,
		`{"keep": 1, "new": "v", "nested": {"added": null}}`)
	want := []diff{
		{"/gone", parser.DiffMissing, `{"x":[1]}`, ""},
		{"/nested/added", parser.DiffExtra, "", "null"},
		{"/nested/old", parser.DiffMissing, "true", ""},
		{"/new", parser.DiffExtra, "", `"v"`},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCompareArrays(t *testing.T) {
	got := compare(t,
		`[[{"name": "Gi0/0", "ip": "192.0.2.1"}, {"name": "Gi0/1"}, {"name": "Gi0/2"}], [1, 2]]`,
		`[[{"name": "Gi0/0", "ip": "192.0.2.9"}, {"name": "Gi0/1"}], [1, 2, 3]]`)
	want := []diff{
		{"/0/0/ip", parser.DiffChanged, `"192.0.2.1"`, `"192.0.2.9"`},
		{"/0/2", parser.DiffMissing, `{"name":"Gi0/2"}`, ""},
		{"/1/2", parser.DiffExtra, "", "3"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// Exact means exact: a type change, or a number written differently, is a
// difference.
func TestCompareIsExact(t *testing.T) {
	got := compare(t,
		`{"a": 1, "b": "1", "c": 1.0, "d": {}, "e": [], "f": null}`,
		`{"a": "1", "b": 1, "c": 1, "d": [], "e": {}, "f": false}`)
	want := []diff{
		{"/a", parser.DiffChanged, "1", `"1"`},
		{"/b", parser.DiffChanged, `"1"`, "1"},
		{"/c", parser.DiffChanged, "1.0", "1"},
		{"/d", parser.DiffChanged, "{}", "[]"},
		{"/e", parser.DiffChanged, "[]", "{}"},
		{"/f", parser.DiffChanged, "null", "false"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCompareRootChange(t *testing.T) {
	got := compare(t, `[1]`, `{"a": 1}`)
	want := []diff{{"", parser.DiffChanged, "[1]", `{"a":1}`}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCompareRejectsInvalidJSON(t *testing.T) {
	for _, c := range [][2]string{{`{`, `{}`}, {`{}`, `[1,]`}, {`{} {}`, `{}`}, {`{"a":1,"a":2}`, `{}`}} {
		if _, err := parser.Compare([]byte(c[0]), []byte(c[1])); err == nil {
			t.Errorf("Compare(%s, %s): want an error", c[0], c[1])
		}
	}
}

// A difference's JSON names its pointer, kind and values, and leaves out the
// value a missing or extra key doesn't have.
func TestDifferenceJSON(t *testing.T) {
	ds, err := parser.Compare([]byte(`{"a": 1}`), []byte(`{"b": null}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(ds)
	want := `[{"path":"/a","kind":"missing","expected":1},{"path":"/b","kind":"extra","actual":null}]`
	if string(b) != want {
		t.Fatalf("got %s\nwant %s", b, want)
	}
}

// Decoding stops at a nesting depth, as encoding/json does, rather than
// recursing without bound.
func TestCompareCapsNestingDepth(t *testing.T) {
	deep := strings.Repeat("[", 10001) + strings.Repeat("]", 10001)
	if _, err := parser.Compare([]byte(deep), []byte("[]")); err == nil || !strings.Contains(err.Error(), "nested") {
		t.Fatalf("want a nesting error, got %v", err)
	}
	ok := strings.Repeat("[", 10000) + strings.Repeat("]", 10000)
	if ds, err := parser.Compare([]byte(ok), []byte(ok)); err != nil || len(ds) != 0 {
		t.Fatalf("depth 10000 must compare: %v %v", ds, err)
	}
}
