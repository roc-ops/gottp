package deepdiff

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// decodePy decodes JSON written by Python's json module keeping Python's
// types: "1" is an int, "1.0" a float.
func decodePy(t *testing.T, data []byte) interface{} {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return pyTypes(v)
}

func pyTypes(v interface{}) interface{} {
	switch x := v.(type) {
	case json.Number:
		s := string(x)
		if strings.ContainsAny(s, ".eE") {
			f, err := x.Float64()
			if err != nil {
				panic(err)
			}
			return f
		}
		bi, ok := new(big.Int).SetString(s, 10)
		if !ok {
			panic(s)
		}
		n, _ := normalize(bi)
		return n
	case []interface{}:
		for i := range x {
			x[i] = pyTypes(x[i])
		}
	case map[string]interface{}:
		for k := range x {
			x[k] = pyTypes(x[k])
		}
	}
	return v
}

// strictEqual is equality that tells ints, floats and bools apart, as
// Python's json output does.
func strictEqual(a, b interface{}) bool {
	if typeName(a) != typeName(b) {
		return false
	}
	switch x := a.(type) {
	case []interface{}:
		y := b.([]interface{})
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if !strictEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]interface{}:
		y := b.(map[string]interface{})
		if len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !strictEqual(v, w) {
				return false
			}
		}
		return true
	case *big.Int:
		return x.Cmp(b.(*big.Int)) == 0
	}
	return reflect.DeepEqual(a, b)
}

func jsonText(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestDeepDiffAgainstPython compares Diff with Python's DeepDiff 8.6.2 on
// the generated cases in testdata/cases.json (gen_cases.py).
func TestDeepDiffAgainstPython(t *testing.T) {
	data, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	cases := decodePy(t, data).([]interface{})
	fails := 0
	for i, c := range cases {
		cm := c.(map[string]interface{})
		kw := cm["kwargs"].(map[string]interface{})
		want := cm["expected"].(map[string]interface{})
		o, err := OptionsFromKwargs(kw)
		var got map[string]interface{}
		if err == nil {
			got, err = Diff(cm["t1"], cm["t2"], o)
		}
		if _, isErr := want["__error__"]; isErr {
			if err == nil {
				t.Errorf("case %d: want error %v, got %s", i, want["__error__"], jsonText(got))
				fails++
			}
			continue
		}
		if err != nil {
			t.Errorf("case %d: %v", i, err)
			fails++
			continue
		}
		if !strictEqual(got, want) {
			fails++
			if fails <= 15 {
				t.Errorf("case %d kwargs=%s\n t1=%s\n t2=%s\nwant %s\n got %s", i, jsonText(kw), jsonText(cm["t1"]), jsonText(cm["t2"]), jsonText(want), jsonText(got))
			}
		}
	}
	if fails > 0 {
		t.Errorf("%d of %d cases differ", fails, len(cases))
	}
}

func TestOptionsFromKwargs(t *testing.T) {
	for _, tc := range []struct {
		kw   map[string]interface{}
		want string
	}{
		{map[string]interface{}{"verbose_level": 3}, "verbose_level should be 0, 1, or 2"},
		{map[string]interface{}{"bogus": 1}, "not valid: bogus"},
		{map[string]interface{}{"exclude_paths": []interface{}{"root['a']"}}, "exclude_paths is not supported by gottp"},
		{map[string]interface{}{"report_repetition": true}, "report_repetition is not supported by gottp"},
		{map[string]interface{}{"view": "tree"}, "only the default text view"},
		{map[string]interface{}{"cutoff_distance_for_pairs": 2}, "positive float max 1"},
	} {
		_, err := OptionsFromKwargs(tc.kw)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v, want an error with %q", tc.kw, err, tc.want)
		}
	}
	o, err := OptionsFromKwargs(map[string]interface{}{"report_repetition": false, "ignore_order": true, "verbose_level": 2, "view": "text"})
	if err != nil || !o.IgnoreOrder || o.VerboseLevel != 2 {
		t.Errorf("got %+v, %v", o, err)
	}
}

func TestPaths(t *testing.T) {
	got, err := Diff(map[string]interface{}{"it's": 1, `q"t`: 1, "x": []interface{}{1}}, map[string]interface{}{"it's": 2, `q"t`: 2, "x": []interface{}{2}}, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for p := range got["values_changed"].(map[string]interface{}) {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	want := `[root["it's"] root['q"t'] root['x'][0]]`
	if fmt.Sprint(paths) != want {
		t.Errorf("got %v, want %v", paths, want)
	}
}

func TestUnsupportedValue(t *testing.T) {
	if _, err := Diff(struct{}{}, 1, DefaultOptions()); err == nil {
		t.Error("want an error for a Go struct")
	}
}
