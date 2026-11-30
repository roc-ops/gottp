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
// name.isdigit()). gottp's results keep every key a string: an int key is
// the int's decimal text (formPath writes "007" and "١٠" as "7" and "10"),
// which is what json.dumps writes for it, so the Go results and the json
// they give are TTP's; the formatters that show a key's type (yaml,
// pprint) read IntKeys to write such a key as an int. A str key with the
// text of an int key in the same dict, which TTP keeps apart from it,
// fails the parse (strKeysOnto). A key is recorded
// with the map that holds it, which the table keeps alive, so a copy of
// the map (a macro's, deepdiff's) has no int keys: runOutput fails an
// output that could see one (checkIntKeyOutput).
//
// A nil *IntKeys converts nothing. An IntKeys is not safe for concurrent
// use: one parse fills it, and the outputs run on its results read it.
type IntKeys struct {
	maps map[uintptr]*intKeyMap
	next int // the next key's seq
}

type intKeyMap struct {
	m    map[string]interface{} // keeps the map alive, so its address isn't reused
	keys map[string]string      // key text -> the int's digits
	// seq is the order the int keys were added to m in, which is the
	// order Python's dict keeps them in (str() of the results, a key=
	// column's rows, #406).
	seq map[string]int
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

// Seq reports whether the key k of m is an int, with the order it was
// added to m in: of two int keys of m, the one with the smaller seq is
// first in Python's dict.
func (ik *IntKeys) Seq(m map[string]interface{}, k string) (int, bool) {
	if ik == nil || m == nil {
		return 0, false
	}
	e := ik.maps[reflect.ValueOf(m).Pointer()]
	if e == nil {
		return 0, false
	}
	n, ok := e.seq[k]
	return n, ok
}

// pathKey records that the path key k of m is an int, if TTP makes it one.
// existed is set when m held k before the path reached it. It fails where
// gottp's string keys can't stand for TTP's keys: a key int() can't read
// (TTP's ValueError), or a key TTP would keep apart from a str key of the
// same text m already holds. k is the int's decimal text (formPath); a
// key that isn't (one after a "_", which dict_by_path keeps a str) is not
// recorded: dictByPath raises TTP's KeyError on it.
func (ik *IntKeys) pathKey(m map[string]interface{}, k string, existed bool) error {
	if ik == nil {
		return nil
	}
	digits, isInt, err := pymethod.PathKeyInt(k)
	if err != nil {
		return fmt.Errorf("dynamic_path_key_to_int: result path key %q: %w", k, err)
	}
	if !isInt || digits != k {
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
		e = &intKeyMap{m: m, keys: map[string]string{}, seq: map[string]int{}}
		ik.maps[ptr] = e
	}
	e.keys[k] = digits
	e.seq[k] = ik.next
	ik.next++
	return nil
}

// normalize is the key text of the path key k: with
// dynamic_path_key_to_int, the decimal text of the int TTP makes of a key
// of digits ("007" is 7, "١٠" is 10), which json.dumps writes for it, so
// the Go results hold what TTP's json does and two keys TTP makes one int
// are one key. A key int() can't read stays as it is (pathKey fails on
// it).
func (ik *IntKeys) normalize(k string) string {
	if ik == nil {
		return k
	}
	if digits, isInt, err := pymethod.PathKeyInt(k); isInt && err == nil {
		return digits
	}
	return k
}

// isInt reports whether the key k of m is an int.
func (ik *IntKeys) isInt(m map[string]interface{}, k string) bool {
	_, ok := ik.Lookup(m, k)
	return ok
}

// strKeysOnto fails when a key of src, a dict TTP writes into dst with
// update() or _merge_recursively, is a str with the text of an int key of
// dst: TTP keeps the two apart (5 and '5'), and gottp's string keys can't.
func (ik *IntKeys) strKeysOnto(dst map[string]interface{}, src interface{}) error {
	if ik.Len() == 0 {
		return nil
	}
	m, ok := src.(map[string]interface{})
	if !ok || len(dst) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if ik.isInt(dst, k) && !ik.isInt(m, k) {
			return strIntClash(k)
		}
	}
	return nil
}

// strIntClash is the error for the str key k saved where the int of the
// same text is a key.
func strIntClash(k string) error {
	return fmt.Errorf("dynamic_path_key_to_int: the key %q and the result path key %s are two keys in Python TTP (a str and an int), which gottp's string keys can't keep apart", k, k)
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
	seen := map[uintptr]bool{} // dicts of v, all alive while the walk runs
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
// does: json (as strings, as json.dumps does), yaml and pprint, and table,
// csv and tabulate (an int key in a cell's dict, a key= column or a
// header, #406). They get IntKeys.Lookup as output.IntKeyArg.
var intKeyFormats = map[string]bool{"json": true, "yaml": true, "pprint": true, "table": true, "csv": true, "tabulate": true}

// checkIntKeyOutput fails an output that would show the results' int keys
// (IntKeys) otherwise than TTP: a format other than intKeyFormats, no
// format or raw (which return the results themselves), a custom formatter
// or returner, an output function other than traverse (one that copies or
// rebuilds the results loses which keys are ints), and the syslog
// returner without a text format (each message's JSON, which gottp writes
// with str keys). The terminal and file returners write Python's str() of
// a value with its int keys. steps are the output's steps (outputSteps),
// returners its returner names; value is what the output starts from.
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
	if customFormat || (format != "" && format != "raw" && !intKeyFormats[format]) {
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
		if rt == "syslog" && (format == "" || format == "raw") {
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

// mergeOrder returns data's keys in the order mergeRecursively moves
// them into another dict: data's int keys in the order data got them, as
// TTP's data.items() walks them, so the dict they move to gets them in
// that order (Seq); then the other keys, sorted.
func (ik *IntKeys) mergeOrder(data map[string]interface{}) []string {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if ik.Len() == 0 {
		return keys
	}
	e := ik.maps[reflect.ValueOf(data).Pointer()]
	if e == nil {
		return keys
	}
	sort.SliceStable(keys, func(i, j int) bool {
		a, aInt := e.seq[keys[i]]
		b, bInt := e.seq[keys[j]]
		if aInt != bInt {
			return aInt
		}
		return aInt && a < b
	})
	return keys
}
