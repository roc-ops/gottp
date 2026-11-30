package pyfmt

import (
	"bytes"
	"encoding/json"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
)

// goldenCase is one value written by Python TTP's pprint and yaml
// formatters (testdata/gen_golden.py).
type goldenCase struct {
	Data   interface{} `json:"data"`
	PPrint string      `json:"pprint"`
	YAML   string      `json:"yaml"`
}

// pyValue turns a decoded golden value into the value Python had: a
// number is an int, and {"__float__": repr} a float.
func pyValue(t *testing.T, v interface{}) interface{} {
	memo := map[string]interface{}{}
	makeShared(v, memo)
	return pyValueShared(t, v, memo)
}

// makeShared makes an empty Go value for each {"__id__": n, "__value__":
// v} in v, which pyValueShared fills, so a __ref__ met first in a map's
// order finds it.
func makeShared(v interface{}, memo map[string]interface{}) {
	switch x := v.(type) {
	case []interface{}:
		for _, item := range x {
			makeShared(item, memo)
		}
	case map[string]interface{}:
		if id, ok := x["__id__"].(json.Number); ok && len(x) == 2 {
			switch items := x["__value__"].(type) {
			case []interface{}:
				memo[id.String()] = make([]interface{}, len(items))
			case map[string]interface{}:
				memo[id.String()] = make(map[string]interface{}, len(items))
			}
			makeShared(x["__value__"], memo)
			return
		}
		for _, item := range x {
			makeShared(item, memo)
		}
	}
}

// pyValueShared is pyValue with the lists and dicts the case holds more
// than once ({"__id__": n, "__value__": v}, then {"__ref__": n}) shared,
// as one Go map or slice (#293).
func pyValueShared(t *testing.T, v interface{}, memo map[string]interface{}) interface{} {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return int(i)
		}
		n, ok := new(big.Int).SetString(x.String(), 10)
		if !ok {
			t.Fatalf("bad int %s", x)
		}
		return n
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, item := range x {
			out[i] = pyValueShared(t, item, memo)
		}
		return out
	case map[string]interface{}:
		if ref, ok := x["__ref__"].(json.Number); ok && len(x) == 1 {
			shared, ok := memo[ref.String()]
			if !ok {
				t.Fatalf("__ref__ %s before its __id__", ref)
			}
			return shared
		}
		if id, ok := x["__id__"].(json.Number); ok && len(x) == 2 {
			shared := memo[id.String()]
			switch items := x["__value__"].(type) {
			case []interface{}:
				list := shared.([]interface{})
				for i, item := range items {
					list[i] = pyValueShared(t, item, memo)
				}
			case map[string]interface{}:
				m := shared.(map[string]interface{})
				for k, item := range items {
					m[k] = pyValueShared(t, item, memo)
				}
			}
			return shared
		}
		if f, ok := x["__float__"].(string); ok && len(x) == 1 {
			n, err := strconv.ParseFloat(f, 64)
			if err != nil {
				t.Fatalf("bad float %s: %v", f, err)
			}
			return n
		}
		out := make(map[string]interface{}, len(x))
		for k, item := range x {
			out[k] = pyValueShared(t, item, memo)
		}
		return out
	}
	return v
}

func TestGolden(t *testing.T) {
	path := "testdata/golden.json"
	if p := os.Getenv("PYFMT_GOLDEN"); p != "" {
		path = p // a larger set from gen_golden.py
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var cases []goldenCase
	if err := dec.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 1000 {
		t.Fatalf("only %d golden cases", len(cases))
	}
	fails := 0
	for i, c := range cases {
		v := pyValue(t, c.Data)
		got, err := PFormat(v)
		if err != nil || got != c.PPrint {
			fails++
			if fails <= 10 {
				t.Errorf("case %d pprint of %#v:\n got  %q (%v)\n want %q", i, v, got, err, c.PPrint)
			}
		}
		got, err = YAMLDump(v)
		if err != nil || got != c.YAML {
			fails++
			if fails <= 10 {
				t.Errorf("case %d yaml of %#v:\n got  %q (%v)\n want %q", i, v, got, err, c.YAML)
			}
		}
	}
	if fails > 0 {
		t.Errorf("%d of %d texts differ", fails, 2*len(cases))
	}
}

// TestGoTypes checks the Go types results hold besides those JSON gives:
// the sized ints, float32, typed maps and slices, and nil ones.
func TestGoTypes(t *testing.T) {
	v := map[string]interface{}{
		"i64": int64(-3), "u8": uint8(7), "f32": float32(0.5),
		"strs":  []string{"a", "b"},
		"maps":  []map[string]interface{}{{"x": 1}},
		"smap":  map[string]string{"k": "v"},
		"nilsl": []string(nil),
		"num":   json.Number("12"),
	}
	p, err := PFormat(v)
	if err != nil {
		t.Fatal(err)
	}
	wantP := "{   'f32': 0.5,\n    'i64': -3,\n    'maps': [{'x': 1}],\n    'nilsl': None,\n    'num': 12,\n    'smap': {'k': 'v'},\n    'strs': ['a', 'b'],\n    'u8': 7}"
	if p != wantP {
		t.Errorf("pprint:\n got  %q\n want %q", p, wantP)
	}
	y, err := YAMLDump(v)
	if err != nil {
		t.Fatal(err)
	}
	wantY := strings.Join([]string{"f32: 0.5", "i64: -3", "maps:", "- x: 1", "nilsl: null", "num: 12",
		"smap:", "  k: v", "strs:", "- a", "- b", "u8: 7", ""}, "\n")
	if y != wantY {
		t.Errorf("yaml:\n got  %q\n want %q", y, wantY)
	}
}
