package compiled

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/pymethod"
)

// IntKeys records the result path keys Python TTP's dynamic_path_key_to_int
// turns into ints (ttp.py list_to_dict_fwd and dict_by_path: int(name) if
// name.isdigit()). gottp's results keep every key a string, so the Go
// results, and the json they give (json.dumps writes an int key as a
// string), are TTP's; the formatters that show a key's type (yaml,
// pprint) read IntKeys to write such a key as an int. A key is recorded
// with the map that holds it, which the table keeps alive, so a copy of
// the map (a macro's, deepdiff's) has no int keys: runOutput fails an
// output that could see one (checkIntKeyOutput).
//
// A nil *IntKeys converts nothing. An IntKeys is not safe for concurrent
// use: one parse fills it, and the outputs run on its results read it.
type IntKeys struct {
	maps map[uintptr]*intKeyMap
}

type intKeyMap struct {
	m    map[string]interface{} // keeps the map alive, so its address isn't reused
	keys map[string]string      // key text -> the int's digits
}

// NewIntKeys returns an empty table, for a parse with
// dynamic_path_key_to_int.
func NewIntKeys() *IntKeys {
	return &IntKeys{maps: map[uintptr]*intKeyMap{}}
}

// Len is the number of maps with int keys.
func (ik *IntKeys) Len() int {
	if ik == nil {
		return 0
	}
	return len(ik.maps)
}

// Lookup reports whether the key k of m is an int, with its digits.
func (ik *IntKeys) Lookup(m map[string]interface{}, k string) (string, bool) {
	if ik == nil || m == nil {
		return "", false
	}
	e := ik.maps[reflect.ValueOf(m).Pointer()]
	if e == nil {
		return "", false
	}
	d, ok := e.keys[k]
	return d, ok
}

// pathKey records that the path key k of m is an int, if TTP makes it one.
// existed is set when m held k before the path reached it. It fails where
// gottp's string keys can't stand for TTP's keys: a key int() can't read
// (TTP's ValueError), a key TTP would keep apart from a str key of the
// same text m already holds, or two keys that are one int in TTP ("01" and
// "1"), which TTP merges.
func (ik *IntKeys) pathKey(m map[string]interface{}, k string, existed bool) error {
	if ik == nil {
		return nil
	}
	digits, isInt, err := pymethod.PathKeyInt(k)
	if err != nil {
		return fmt.Errorf("dynamic_path_key_to_int: result path key %q: %w", k, err)
	}
	if !isInt {
		return nil
	}
	ptr := reflect.ValueOf(m).Pointer()
	e := ik.maps[ptr]
	if e != nil {
		if _, ok := e.keys[k]; ok {
			return nil
		}
	}
	if existed {
		return fmt.Errorf("dynamic_path_key_to_int: the result path key %s and the key %q are two keys in Python TTP (an int and a str), which gottp's string keys can't keep apart", digits, k)
	}
	if e == nil {
		e = &intKeyMap{m: m, keys: map[string]string{}}
		ik.maps[ptr] = e
	}
	for other, d := range e.keys {
		if d == digits {
			return fmt.Errorf("dynamic_path_key_to_int: the result path keys %q and %q are both the int %s, which Python TTP merges into one key; gottp keeps them apart", other, k, digits)
		}
	}
	e.keys[k] = digits
	return nil
}

// moved records the int keys of from that merging from into to moved to
// to (mergeRecursively).
func (ik *IntKeys) moved(from, to map[string]interface{}, k string) error {
	if ik == nil {
		return nil
	}
	if _, ok := ik.Lookup(from, k); !ok {
		return nil
	}
	if _, ok := ik.Lookup(to, k); ok {
		return nil
	}
	_, existed := to[k]
	return ik.pathKey(to, k, existed)
}

// keysIn returns the int keys of the maps in v, for an error message.
func (ik *IntKeys) keysIn(v interface{}) []string {
	var out []string
	seen := map[uintptr]bool{}
	var walk func(v interface{}, depth int)
	walk = func(v interface{}, depth int) {
		if depth > 1000 {
			return
		}
		switch x := v.(type) {
		case map[string]interface{}:
			p := reflect.ValueOf(x).Pointer()
			if seen[p] {
				return
			}
			seen[p] = true
			if e := ik.maps[p]; e != nil {
				for _, d := range e.keys {
					out = append(out, d)
				}
			}
			for _, item := range x {
				walk(item, depth+1)
			}
		case []interface{}:
			for _, item := range x {
				walk(item, depth+1)
			}
		}
	}
	if ik != nil {
		walk(v, 0)
	}
	sort.Strings(out)
	return out
}

// intKeyFormats are the formats that write a result's int keys as TTP
// does: json (as strings, as json.dumps does), yaml and pprint, and no
// format or raw, which return the results themselves.
var intKeyFormats = map[string]bool{"": true, "raw": true, "json": true, "yaml": true, "pprint": true}

// checkIntKeyOutput fails an output that would show the results' int keys
// (IntKeys) otherwise than TTP: a format other than intKeyFormats, a
// custom formatter or returner, an output function other than traverse
// (one that copies or rebuilds the results loses which keys are ints),
// and a returner that prints or writes a value that isn't text (Python's
// str() of it, which gottp writes with str keys). steps are the output's
// steps (outputSteps), returners its returner names; value is what the
// output starts from.
func (ik *IntKeys) checkIntKeyOutput(label, format string, customFormat bool, steps, returners []string, customReturner func(string) bool, value interface{}) error {
	if ik.Len() == 0 {
		return nil
	}
	keys := ik.keysIn(value)
	if len(keys) == 0 {
		return nil
	}
	fail := func(what string) error {
		return fmt.Errorf("%s: %s with dynamic_path_key_to_int: Python TTP gives it the int keys %s, which gottp's results hold as strings; use format json, yaml or pprint", label, what, strings.Join(keys, ", "))
	}
	if customFormat || !intKeyFormats[format] {
		return fail(fmt.Sprintf("format %q", format))
	}
	for _, s := range steps {
		if s != "traverse" {
			return fail(fmt.Sprintf("output function %q", s))
		}
	}
	for _, rt := range returners {
		if customReturner(rt) {
			return fail(fmt.Sprintf("custom returner %q", rt))
		}
		if (rt == "terminal" || rt == "file" || rt == "syslog") && (format == "" || format == "raw") {
			return fail(fmt.Sprintf("returner %q without a text format", rt))
		}
	}
	return nil
}

// checkValueToList fails a record saved where a record already is (TTP's
// value_to_list) at a path with a key TTP makes an int: value_to_list
// looks the path's keys up as strs, finds no int key, and sets the path's
// first key to None, dropping its results. gottp fails rather than drop
// them or give other results.
func (ik *IntKeys) checkValueToList(parts []pathPart) error {
	if ik == nil {
		return nil
	}
	keys := make([]string, len(parts))
	for i, p := range parts {
		keys[i] = p.key
	}
	for i, p := range parts {
		if _, isInt, _ := pymethod.PathKeyInt(p.key); isInt {
			lost := "the results"
			if i > 0 {
				lost = fmt.Sprintf("%q", keys[i-1])
			}
			return fmt.Errorf("dynamic_path_key_to_int: a second record at the result path %s, whose key %q is an int: Python TTP's value_to_list looks the key up as a str, doesn't find it and sets %s to None, dropping the records there; gottp fails instead (end the path with \"*\" to keep a list from the first record)", strings.Join(keys, "."), p.key, lost)
		}
	}
	return nil
}
