package parser

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// Difference kinds (Difference.Kind).
const (
	// DiffChanged: both sides have a value at the path, and they differ.
	DiffChanged = "changed"
	// DiffMissing: the approved output has a value at the path and the
	// output doesn't.
	DiffMissing = "missing"
	// DiffExtra: the output has a value at the path and the approved output
	// doesn't.
	DiffExtra = "extra"
)

// Difference is one place where a parse's output differs from the approved
// output.
type Difference struct {
	// Path is a JSON Pointer (RFC 6901) to the value: "" is the whole
	// output, and "~" and "/" in a key are written "~0" and "~1".
	Path string `json:"path"`
	// Kind is DiffChanged, DiffMissing or DiffExtra.
	Kind string `json:"kind"`
	// Expected is the approved output's value, absent for DiffExtra;
	// Actual the output's, absent for DiffMissing. Each is compact JSON
	// with object keys sorted and numbers as written.
	Expected json.RawMessage `json:"expected,omitempty"`
	Actual   json.RawMessage `json:"actual,omitempty"`
}

// Compare compares a parse's output (actual) with the approved output
// (expected), both JSON, and lists every difference: walking both values,
// object keys in sorted order and arrays by index, it reports a value only
// one side has, and a value of another type or another value. The compare
// is exact: object key order and whitespace don't matter, but every value
// does, so a number written differently ("1.0" and "1"), or a string and a
// number, differ. It returns an error, and no differences, when either side
// isn't one JSON value or has an object with a repeated key.
func Compare(expected, actual []byte) ([]Difference, error) {
	e, err := decodeExact(expected)
	if err != nil {
		return nil, fmt.Errorf("approved output: %v", err)
	}
	a, err := decodeExact(actual)
	if err != nil {
		return nil, fmt.Errorf("output: %v", err)
	}
	var ds []Difference
	diffValues("", e, a, &ds)
	return ds, nil
}

// jsonValue is a decoded JSON value that keeps numbers as written.
type jsonValue struct {
	kind byte // 'n' null, 'b' bool, '#' number, 's' string, 'a' array, 'o' object
	b    bool
	s    string // a string, or a number's text
	arr  []*jsonValue
	obj  map[string]*jsonValue
}

func decodeExact(data []byte) (*jsonValue, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON value")
	}
	return v, nil
}

// maxDepth is the deepest nesting of arrays and objects decodeValue reads,
// as encoding/json caps it.
const maxDepth = 10000

func decodeValue(dec *json.Decoder, depth int) (*jsonValue, error) {
	tok, err := dec.Token()
	if err != nil {
		if err == io.EOF {
			return nil, errors.New("no JSON value")
		}
		return nil, err
	}
	switch t := tok.(type) {
	case nil:
		return &jsonValue{kind: 'n'}, nil
	case bool:
		return &jsonValue{kind: 'b', b: t}, nil
	case json.Number:
		return &jsonValue{kind: '#', s: string(t)}, nil
	case string:
		return &jsonValue{kind: 's', s: t}, nil
	case json.Delim:
		if depth >= maxDepth {
			return nil, fmt.Errorf("JSON nested more than %d levels deep", maxDepth)
		}
		switch t {
		case '[':
			v := &jsonValue{kind: 'a', arr: []*jsonValue{}}
			for dec.More() {
				el, err := decodeValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				v.arr = append(v.arr, el)
			}
			_, err := dec.Token()
			return v, err
		case '{':
			v := &jsonValue{kind: 'o', obj: map[string]*jsonValue{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k := kt.(string)
				if _, dup := v.obj[k]; dup {
					return nil, fmt.Errorf("object key %q is repeated", k)
				}
				el, err := decodeValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				v.obj[k] = el
			}
			_, err := dec.Token()
			return v, err
		}
	}
	return nil, fmt.Errorf("unexpected JSON token %v", tok)
}

func diffValues(path string, e, a *jsonValue, ds *[]Difference) {
	switch {
	case e.kind != a.kind:
		*ds = append(*ds, Difference{Path: path, Kind: DiffChanged, Expected: e.raw(), Actual: a.raw()})
	case e.kind == 'o':
		keys := make([]string, 0, len(e.obj)+len(a.obj))
		for k := range e.obj {
			keys = append(keys, k)
		}
		for k := range a.obj {
			if _, ok := e.obj[k]; !ok {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			p := path + "/" + EscapePointerToken(k)
			ev, eok := e.obj[k]
			av, aok := a.obj[k]
			switch {
			case !aok:
				*ds = append(*ds, Difference{Path: p, Kind: DiffMissing, Expected: ev.raw()})
			case !eok:
				*ds = append(*ds, Difference{Path: p, Kind: DiffExtra, Actual: av.raw()})
			default:
				diffValues(p, ev, av, ds)
			}
		}
	case e.kind == 'a':
		n := max(len(e.arr), len(a.arr))
		for i := 0; i < n; i++ {
			p := path + "/" + strconv.Itoa(i)
			switch {
			case i >= len(a.arr):
				*ds = append(*ds, Difference{Path: p, Kind: DiffMissing, Expected: e.arr[i].raw()})
			case i >= len(e.arr):
				*ds = append(*ds, Difference{Path: p, Kind: DiffExtra, Actual: a.arr[i].raw()})
			default:
				diffValues(p, e.arr[i], a.arr[i], ds)
			}
		}
	case e.b != a.b || e.s != a.s:
		*ds = append(*ds, Difference{Path: path, Kind: DiffChanged, Expected: e.raw(), Actual: a.raw()})
	}
}

// EscapePointerToken escapes one JSON Pointer reference token (RFC 6901):
// "~" becomes "~0" and "/" becomes "~1".
func EscapePointerToken(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

// raw is v as compact JSON, object keys sorted, numbers as written.
func (v *jsonValue) raw() json.RawMessage {
	var b bytes.Buffer
	v.write(&b)
	return b.Bytes()
}

func (v *jsonValue) write(b *bytes.Buffer) {
	switch v.kind {
	case 'n':
		b.WriteString("null")
	case 'b':
		b.WriteString(strconv.FormatBool(v.b))
	case '#':
		b.WriteString(v.s)
	case 's':
		writeJSONString(b, v.s)
	case 'a':
		b.WriteByte('[')
		for i, el := range v.arr {
			if i > 0 {
				b.WriteByte(',')
			}
			el.write(b)
		}
		b.WriteByte(']')
	case 'o':
		keys := make([]string, 0, len(v.obj))
		for k := range v.obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSONString(b, k)
			b.WriteByte(':')
			v.obj[k].write(b)
		}
		b.WriteByte('}')
	}
}

func writeJSONString(b *bytes.Buffer, s string) {
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	b.Truncate(b.Len() - 1) // Encode's newline
}
