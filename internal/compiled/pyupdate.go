package compiled

import (
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
)

// A group macro may return a value that is not a dict (#97). TTP doesn't
// check: save_curelements stores the value as it would a record, which
// works when it is added to a list, and raises when it calls dict methods
// on it. The helpers here port those dict methods for a non-dict value.

// pyTypeName is Python's type name for a value from a macro.
func pyTypeName(v interface{}) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case int, int64:
		return "int"
	case float64:
		return "float"
	case []interface{}:
		return "list"
	case map[string]interface{}:
		return "dict"
	}
	return fmt.Sprintf("%T", v)
}

// pyExc is a Python exception, as "Kind: message".
func pyExc(kind, format string, args ...interface{}) error {
	return fmt.Errorf("%s: %s", kind, fmt.Sprintf(format, args...))
}

// saveRaise is the error TTP raises saving a group's result.
func saveRaise(kind, format string, args ...interface{}) error {
	return fmt.Errorf("saving group result: %w", pyExc(kind, format, args...))
}

// noAttrRaw is the AttributeError Python raises reading the attribute attr
// of v, which has none (a dict method called on a value that isn't a dict).
func noAttrRaw(v interface{}, attr string) error {
	return pyExc("AttributeError", "'%s' object has no attribute '%s'", pyTypeName(v), attr)
}

// noAttr is the AttributeError Python raises calling a dict method on v.
func noAttr(v interface{}, attr string) error {
	return fmt.Errorf("saving group result: %w", noAttrRaw(v, attr))
}

// pyDictUpdate ports Python's el.update(v): a dict's items, or the pairs
// of a sequence (each an iterable of two items, the key and its value), go
// into el. Anything else raises, as it does in TTP.
func pyDictUpdate(el map[string]interface{}, v interface{}, ko *keyorder.Table) error {
	if err := pyUpdate(el, v, ko); err != nil {
		return fmt.Errorf("saving group result: %w", err)
	}
	return nil
}

// pyUpdate is dict.update(v) on el, failing with the bare Python error.
// ko records el's new keys, in the order update adds them.
func pyUpdate(el map[string]interface{}, v interface{}, ko *keyorder.Table) error {
	switch x := v.(type) {
	case map[string]interface{}:
		ko.Update(el, x)
		for k, val := range x {
			el[k] = val
		}
		return nil
	case string:
		if x == "" {
			return nil
		}
		return pyExc("ValueError", "dictionary update sequence element #0 has length 1; 2 is required")
	case []interface{}:
		for i, item := range x {
			var key, val interface{}
			switch p := item.(type) {
			case []interface{}:
				if len(p) != 2 {
					return pyExc("ValueError", "dictionary update sequence element #%d has length %d; 2 is required", i, len(p))
				}
				key, val = p[0], p[1]
			case string:
				r := []rune(p)
				if len(r) != 2 {
					return pyExc("ValueError", "dictionary update sequence element #%d has length %d; 2 is required", i, len(r))
				}
				key, val = string(r[0]), string(r[1])
			case map[string]interface{}:
				if len(p) != 2 {
					return pyExc("ValueError", "dictionary update sequence element #%d has length %d; 2 is required", i, len(p))
				}
				// Iterating a dict gives its keys, in insertion order, which
				// a Go map doesn't keep: a group macro's dict has its order
				// recorded (dictKeys); any other can't be read.
				keys, ok := dictKeys(p)
				if !ok && ko.Has(p) {
					ks := ko.Keys(p)
					keys, ok = [2]string{ks[0], ks[1]}, true
				}
				if !ok {
					return pyExc("TypeError", "gottp can't update a dict from a dict's keys (element #%d, #193)", i)
				}
				key, val = keys[0], keys[1]
			default:
				return pyExc("TypeError", "cannot convert dictionary update sequence element #%d to a sequence", i)
			}
			k, err := pyDictKey(key)
			if err != nil {
				return err
			}
			ko.Add(el, k)
			el[k] = val
		}
		return nil
	}
	return pyExc("TypeError", "'%s' object is not iterable", pyTypeName(v))
}

// pyDictKey is a Python dict key as gottp's results hold it: a string, or
// what json.dumps writes for a number, bool or None key. A list or dict is
// not hashable.
func pyDictKey(k interface{}) (string, error) {
	switch x := k.(type) {
	case string:
		return x, nil
	case bool:
		return strconv.FormatBool(x), nil
	case nil:
		return "null", nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case int:
		return strconv.Itoa(x), nil
	case float64:
		return call.Str(x), nil
	}
	return "", pyExc("TypeError", "unhashable type: '%s'", pyTypeName(k))
}

// nonDictPathCheck ports what form_path does with a non-dict record (rec):
// for each {{ variable }} of the path segs, in order, it tests `name in
// rec`, which raises for a number, and then reads rec[name], which raises
// for a string or list holding name. A variable rec doesn't hold
// takes its value from the dynamic-path cache or the variables; checking
// stops at one with no value, where form_path drops the record.
func (r *Runtime) nonDictPathCheck(segs []string, rec interface{}, vars map[string]interface{}) error {
	for _, seg := range segs {
		for _, sub := range dynPathVarRe.FindAllStringSubmatch(seg, -1) {
			name := sub[1]
			switch x := rec.(type) {
			case string:
				if strings.Contains(x, name) {
					return saveRaise("TypeError", "string indices must be integers, not 'str'")
				}
			case []interface{}:
				for _, item := range x {
					if s, ok := item.(string); ok && s == name {
						return saveRaise("TypeError", "list indices must be integers or slices, not str")
					}
				}
			default:
				return saveRaise("TypeError", "argument of type '%s' is not iterable", pyTypeName(rec))
			}
			if _, ok := r.pathResolver.dynPathCache[name]; ok {
				continue
			}
			if _, ok := vars[name]; ok {
				continue
			}
			return nil
		}
	}
	return nil
}
