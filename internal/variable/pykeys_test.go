package variable

import (
	"math/big"
	"testing"
)

// A python or yaml table's keys that aren't strings keep their type, so a
// value is found by its Python value: 1 == 1.0 == True, and 1 != "1".
func TestPyKeys(t *testing.T) {
	for _, c := range []struct{ format, body string }{
		{"python", `m = {1: "int-one", "2": "str-two", 3.0: "float-three", None: "none"}`},
		{"yaml", "m:\n  1: int-one\n  \"2\": str-two\n  3.0: float-three\n  null: none\n"},
	} {
		l := NewLoader()
		data, err := l.LoadTag(c.body, nil, c.format, "")
		if err != nil {
			t.Fatalf("%s: %v", c.format, err)
		}
		m, ok := data["m"].(map[string]interface{})
		if !ok {
			t.Fatalf("%s: m is %T", c.format, data["m"])
		}
		path := []string{"m"}
		for _, tc := range []struct {
			key  interface{}
			want interface{}
		}{
			{1, "int-one"}, {int64(1), "int-one"}, {1.0, "int-one"}, {true, "int-one"}, {big.NewInt(1), "int-one"},
			{"1", nil}, {"2", "str-two"}, {2, nil}, {int64(3), "float-three"}, {"3", nil}, {nil, "none"}, {"None", nil},
		} {
			got, found := l.PyKeys.Get(m, path, tc.key)
			if (tc.want == nil) == found || (found && got != tc.want) {
				t.Errorf("%s: Get(%#v) = %v, %v; want %v", c.format, tc.key, got, found, tc.want)
			}
		}
		if l.PyKeys.IsStringKey(nil, "m") != true || l.PyKeys.IsStringKey(path, "1") {
			t.Errorf("%s: IsStringKey wrong", c.format)
		}
	}
	// A table of strings only (ini) has no PyKeys: an int finds nothing.
	l := NewLoader()
	data, err := l.LoadTag("[m]\n1 = one\n", nil, "ini", "")
	if err != nil {
		t.Fatal(err)
	}
	if l.PyKeys != nil {
		t.Fatalf("ini PyKeys = %q", l.PyKeys)
	}
	m := data["m"].(map[string]interface{})
	if _, found := l.PyKeys.Get(m, []string{"m"}, 1); found {
		t.Error("int 1 found the ini key \"1\"")
	}
	if v, found := l.PyKeys.Get(m, []string{"m"}, "1"); !found || v != "one" {
		t.Errorf(`Get("1") = %v, %v`, v, found)
	}
}

// An int key past 64 bits (2**70) in a python table is found by the
// *big.Int to_int gives, and by the float 2.0**70, which Python finds
// equal; 2**70+1 and the string of its digits find nothing.
func TestPyKeysBigInt(t *testing.T) {
	l := NewLoader()
	data, err := l.LoadTag(`m = {1180591620717411303424: "big", 18446744073709551615: "u64"}`, nil, "python", "")
	if err != nil {
		t.Fatal(err)
	}
	m := data["m"].(map[string]interface{})
	big70, _ := new(big.Int).SetString("1180591620717411303424", 10)
	big70plus1 := new(big.Int).Add(big70, big.NewInt(1))
	for _, tc := range []struct {
		key  interface{}
		want interface{}
	}{
		{big70, "big"}, {float64(1 << 62 * 256), "big"}, {big70plus1, nil}, {"1180591620717411303424", nil},
		{uint64(18446744073709551615), "u64"}, {new(big.Int).SetUint64(18446744073709551615), "u64"},
	} {
		got, found := l.PyKeys.Get(m, []string{"m"}, tc.key)
		if (tc.want == nil) == found || (found && got != tc.want) {
			t.Errorf("Get(%v) = %v, %v; want %v", tc.key, got, found, tc.want)
		}
	}
}
