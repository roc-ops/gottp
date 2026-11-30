package pyipaddr

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"reflect"
	"testing"
)

// attrCase is one constructor call of testdata/attrs.json (written by
// gen_attrs.py from Python 3.12.3): its error, or the object's repr, str,
// attributes, supernet() and int().
type attrCase struct {
	Ctor     string                 `json:"ctor"`
	Arg      string                 `json:"arg"`
	Error    string                 `json:"error"`
	Repr     string                 `json:"repr"`
	Str      string                 `json:"str"`
	Attrs    map[string]interface{} `json:"attrs"`
	Supernet interface{}            `json:"supernet"`
	Int      json.Number            `json:"int"`
}

func construct(ctor, arg string) (Value, *Error) {
	switch ctor {
	case "ip_address":
		return wrap(IPAddress(arg))
	case "ip_interface":
		return wrap(IPInterface(arg))
	case "ip_network":
		return wrap(IPNetwork(arg))
	case "IPv4Address", "IPv6Address":
		return wrap(NewAddress(ctor == "IPv6Address", arg))
	case "IPv4Interface", "IPv6Interface":
		return wrap(NewInterface(ctor == "IPv6Interface", arg))
	case "IPv4Network", "IPv6Network":
		return wrap(NewNetwork(ctor == "IPv6Network", arg))
	}
	panic(ctor)
}

func wrap[T Value](v T, err *Error) (Value, *Error) {
	if err != nil {
		return nil, err
	}
	return v, nil
}

// rep is gen_attrs.py's rep() of a Go attribute value, in the form
// json.Decoder (UseNumber) reads the fixture's.
func rep(v interface{}) interface{} {
	switch x := v.(type) {
	case Value:
		return Repr(x)
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, item := range x {
			out[i] = rep(item)
		}
		return out
	case int:
		return json.Number(fmt.Sprint(x))
	case uint64:
		return json.Number(fmt.Sprint(x))
	case *big.Int:
		return json.Number(x.String())
	}
	return v
}

func TestAttrsMatchPython(t *testing.T) {
	f, err := os.Open("testdata/attrs.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.UseNumber()
	var cases []attrCase
	if err := dec.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		name := fmt.Sprintf("%s(%q)", c.Ctor, c.Arg)
		v, perr := construct(c.Ctor, c.Arg)
		if c.Error != "" {
			if perr == nil {
				t.Errorf("%s = %s, want %s", name, Repr(v), c.Error)
			} else if perr.Error() != c.Error {
				t.Errorf("%s raised %s, want %s", name, perr.Error(), c.Error)
			}
			continue
		}
		if perr != nil {
			t.Errorf("%s raised %s, want %s", name, perr.Error(), c.Repr)
			continue
		}
		if got := Repr(v); got != c.Repr {
			t.Errorf("repr(%s) = %s, want %s", name, got, c.Repr)
		}
		if got := v.String(); got != c.Str {
			t.Errorf("str(%s) = %s, want %s", name, got, c.Str)
		}
		for _, a := range AttrNames {
			want, has := c.Attrs[a]
			got, found, aerr := Attr(v, a)
			if !has {
				if found || aerr != nil {
					t.Errorf("%s.%s = %v, want AttributeError", name, a, rep(got))
				}
				continue
			}
			if m, isErr := want.(map[string]interface{}); isErr {
				if aerr == nil || aerr.Error() != m["error"] {
					t.Errorf("%s.%s = %v, %v, want %s", name, a, rep(got), aerr, m["error"])
				}
				continue
			}
			if !found || aerr != nil {
				t.Errorf("%s.%s: not found (%v), want %v", name, a, aerr, want)
				continue
			}
			if g := rep(got); !reflect.DeepEqual(g, want) {
				t.Errorf("%s.%s = %#v, want %#v", name, a, g, want)
			}
		}
		if n, ok := v.(Network); ok {
			s, err := n.Supernet(1, -1)
			if err != nil || Repr(s) != c.Supernet {
				t.Errorf("%s.supernet() = %s, %v, want %v", name, Repr(s), err, c.Supernet)
			}
		}
		if c.Int != "" {
			var got interface{}
			switch x := v.(type) {
			case Address:
				got = x.Int()
			case Interface:
				got = x.Int()
			}
			if rep(got) != c.Int {
				t.Errorf("int(%s) = %v, want %s", name, got, c.Int)
			}
		}
	}
}
