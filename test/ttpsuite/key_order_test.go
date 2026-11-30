package ttpsuite

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/roc-ops/gottp"
)

// Key order (#414): a case whose results match TTP's must also give each
// dict's keys in the order TTP's dicts had them. The recorded results are
// TTP's dicts written by json.dumps without sort_keys, so each object of
// a case's expected JSON has its keys in that order; gottp's come from
// the parser's KeyOrder.

// orderedJSON is a JSON value whose objects keep their keys' order.
type orderedJSON struct {
	keys  []string                // an object's keys, in order
	obj   map[string]*orderedJSON // an object's values
	items []*orderedJSON          // an array's items
	isObj bool
	isArr bool
}

// decodeOrdered decodes JSON text keeping each object's key order.
func decodeOrdered(b []byte) (*orderedJSON, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return decodeOrderedValue(dec)
}

func decodeOrderedValue(dec *json.Decoder) (*orderedJSON, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch d := tok.(type) {
	case json.Delim:
		switch d {
		case '{':
			v := &orderedJSON{isObj: true, obj: map[string]*orderedJSON{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k := kt.(string)
				item, err := decodeOrderedValue(dec)
				if err != nil {
					return nil, err
				}
				if _, dup := v.obj[k]; !dup {
					v.keys = append(v.keys, k)
				}
				v.obj[k] = item
			}
			_, err := dec.Token()
			return v, err
		case '[':
			v := &orderedJSON{isArr: true}
			for dec.More() {
				item, err := decodeOrderedValue(dec)
				if err != nil {
					return nil, err
				}
				v.items = append(v.items, item)
			}
			_, err := dec.Token()
			return v, err
		}
	}
	return &orderedJSON{}, nil
}

// orderDiff describes the first dict of got whose keys are in another
// order than the same dict of want's, or returns "". got is a case's
// result before the JSON round trip, whose maps order gives key order.
func orderDiff(wantRaw []byte, got interface{}, order *gottp.KeyOrder) string {
	if len(wantRaw) == 0 {
		return ""
	}
	want, err := decodeOrdered(wantRaw)
	if err != nil {
		return "expected JSON: " + err.Error()
	}
	return orderDiffAt(want, got, order, "$", 0)
}

func orderDiffAt(want *orderedJSON, got interface{}, order *gottp.KeyOrder, path string, depth int) string {
	if depth > 200 {
		return ""
	}
	switch {
	case want.isObj:
		m, ok := got.(map[string]interface{})
		if !ok {
			return ""
		}
		keys := order.Keys(m)
		if !slices.Equal(keys, want.keys) {
			return fmt.Sprintf("%s: keys in order %s, TTP's %s", path, strings.Join(keys, ", "), strings.Join(want.keys, ", "))
		}
		for _, k := range want.keys {
			if d := orderDiffAt(want.obj[k], m[k], order, path+"."+k, depth+1); d != "" {
				return d
			}
		}
	case want.isArr:
		l, ok := got.([]interface{})
		if !ok {
			return ""
		}
		for i := 0; i < len(l) && i < len(want.items); i++ {
			if d := orderDiffAt(want.items[i], l[i], order, fmt.Sprintf("%s[%d]", path, i), depth+1); d != "" {
				return d
			}
		}
	}
	return ""
}
