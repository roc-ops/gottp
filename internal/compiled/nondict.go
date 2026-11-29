package compiled

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/functions/group"
)

// A group macro may return a value that is not a dict (#97), and TTP passes
// that value as it is to the group functions after the macro. Each of them
// does what Python does with a str, list or number where it expects a dict:
// `key in data` is a substring or membership test (and raises for a
// number), and data[key], data.get, data.pop, data.update or data.keys
// raise. nonDictGroupFunc ports the built-in group functions of
// ttp/group/*.py for such a value; gottp's own group functions take a dict.

// pyIn is Python's `key in v` for a value that is not a dict.
func pyIn(v interface{}, key string) (bool, error) {
	switch x := v.(type) {
	case string:
		return strings.Contains(x, key), nil
	case []interface{}:
		for _, item := range x {
			if s, ok := item.(string); ok && s == key {
				return true, nil
			}
		}
		return false, nil
	}
	return false, pyExc("TypeError", "argument of type '%s' is not iterable", pyTypeName(v))
}

// pyGetItem is the error Python raises reading v[key] for a string key and
// a value that is not a dict.
func pyGetItem(v interface{}) error {
	switch v.(type) {
	case string:
		return pyExc("TypeError", "string indices must be integers, not 'str'")
	case []interface{}:
		return pyExc("TypeError", "list indices must be integers or slices, not str")
	}
	return pyExc("TypeError", "'%s' object is not subscriptable", pyTypeName(v))
}

// pyPop is the error Python raises calling v.pop(key) for a string key: a
// list's pop takes an index, and nothing else that is not a dict has one.
func pyPop(v interface{}) error {
	if _, ok := v.([]interface{}); ok {
		return pyExc("TypeError", "'str' object cannot be interpreted as an integer")
	}
	return noAttrRaw(v, "pop")
}

// nonDictFuncs are the built-in group functions nonDictGroupFunc ports.
var nonDictFuncs = map[string]bool{
	"contains": true, "containsall": true, "exclude": true, "excludeall": true,
	"del": true, "delete": true, "set": true, "to_int": true, "equal": true,
	"contains_val": true, "exclude_val": true, "sformat": true,
	"items2dict": true, "to_ip": true, "record": true, "expand": true,
	"cerberus": true, "validate": true,
}

// nonDictGroupFunc runs the built-in group function name on value, a group
// macro's result that is not a dict, as TTP's function runs on it. It
// returns whether the value is kept, or the Python exception TTP raises.
// defaults are the group's defaults (TTP's record["DEFAULTS"]) and kwargs
// the function's keyword arguments (the template and parse vars).
func nonDictGroupFunc(name string, value interface{}, args []string, kwargs, defaults map[string]interface{}) (bool, error) {
	switch name {
	case "contains":
		for _, key := range args {
			in, err := pyIn(value, key)
			if err != nil {
				return false, err
			}
			if in {
				if _, ok := defaults[key]; ok {
					// DEFAULTS[var] == data[var]
					return false, pyGetItem(value)
				}
				return true, nil
			}
		}
		return false, nil
	case "containsall":
		for _, key := range args {
			in, err := pyIn(value, key)
			if err != nil {
				return false, err
			}
			if !in {
				return false, nil
			}
			if _, ok := defaults[key]; ok {
				return false, pyGetItem(value)
			}
		}
		return true, nil
	case "exclude":
		for _, key := range args {
			in, err := pyIn(value, key)
			if err != nil {
				return false, err
			}
			if in {
				if _, ok := defaults[key]; ok {
					continue
				}
				return false, nil
			}
		}
		return true, nil
	case "excludeall":
		found := 0
		for _, key := range args {
			in, err := pyIn(value, key)
			if err != nil {
				return false, err
			}
			if in {
				if _, ok := defaults[key]; !ok {
					found++
				}
			}
		}
		// list(args) == found_vars
		return found != len(args), nil
	case "del", "delete":
		for _, key := range args {
			in, err := pyIn(value, key)
			if err != nil {
				return false, err
			}
			if in {
				return false, pyPop(value)
			}
		}
		return true, nil
	case "set":
		return false, noAttrRaw(value, "update")
	case "to_int":
		for _, arg := range args {
			if a := strings.TrimSpace(arg); a != "" && !strings.HasPrefix(a, "intlist=") {
				return false, pyGetItem(value)
			}
		}
		return false, noAttrRaw(value, "keys")
	case "equal", "contains_val":
		return false, noAttrRaw(value, "get")
	case "exclude_val":
		return false, pyGetItem(value)
	case "sformat":
		return false, pyExc("TypeError", "str.format() argument after ** must be a mapping, not %s", pyTypeName(value))
	case "items2dict":
		keys, ok := group.BindArgs(args, "key_name", "value_name")
		if !ok {
			return false, pyExc("TypeError", "items2dict() missing required arguments")
		}
		for _, key := range keys {
			in, err := pyIn(value, key)
			if err != nil {
				return false, err
			}
			if !in {
				return false, nil
			}
		}
		return false, pyPop(value)
	case "to_ip":
		if len(args) < 2 {
			return true, nil
		}
		for _, key := range args[:2] {
			in, err := pyIn(value, key)
			if err != nil {
				return false, err
			}
			if !in {
				return true, nil
			}
		}
		return false, pyGetItem(value)
	case "record":
		if len(args) < 1 {
			return true, nil
		}
		in, err := pyIn(value, args[0])
		if err != nil {
			return false, err
		}
		if in {
			return false, pyGetItem(value)
		}
		return true, nil
	case "expand":
		// expand returns data unchanged when it isn't a dict.
		return true, nil
	case "cerberus", "validate":
		if len(args) < 1 {
			return true, nil
		}
		schemaName := strings.Trim(args[0], `"'`)
		schema, _ := kwargs["schema"].(map[string]interface{})
		if schema == nil {
			schema, _ = kwargs[schemaName].(map[string]interface{})
		}
		if len(schema) == 0 {
			// No schema: TTP logs it and keeps the data.
			return true, nil
		}
		return false, pyExc("DocumentError", "'%s' is not a document, must be a dict", pyStr(value))
	}
	return false, fmt.Errorf("group function %s can't take a group macro's result of type %s", name, pyTypeName(value))
}

// nonDictItemize ports TTP's itemize(data, key, path) for a value that is
// not a dict. `key in data` decides whether the value is kept; then
// dyn_path_cache.update(data) runs (which fails for anything but a list of
// pairs, whose pairs go into dyn), and data.pop(key) (without a path) or
// data[key] (with one) raises.
func nonDictItemize(value interface{}, key string, hasPath bool, dyn map[string]interface{}) (bool, error) {
	in, err := pyIn(value, key)
	if err != nil || !in {
		return false, err
	}
	tmp := map[string]interface{}{}
	if err := pyUpdate(tmp, value); err != nil {
		return false, err
	}
	for k, v := range tmp {
		if dyn != nil {
			dyn[k] = v
		}
	}
	if hasPath {
		return false, pyGetItem(value)
	}
	return false, pyPop(value)
}

// pyStr is Python's str(v) for a value from a macro.
func pyStr(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return pyRepr(v)
}

// pyRepr is Python's repr(v) for a value from a macro. A dict's keys come
// out sorted, as a Go map keeps no order.
func pyRepr(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case string:
		q := "'"
		if strings.Contains(x, "'") && !strings.Contains(x, `"`) {
			q = `"`
		}
		r := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`, "\t", `\t`, q, `\`+q)
		return q + r.Replace(x) + q
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		switch {
		case math.IsInf(x, 1):
			return "inf"
		case math.IsInf(x, -1):
			return "-inf"
		case math.IsNaN(x):
			return "nan"
		case x == math.Trunc(x) && math.Abs(x) < 1e16:
			return strconv.FormatFloat(x, 'f', 1, 64)
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case []interface{}:
		parts := make([]string, len(x))
		for i, item := range x {
			parts[i] = pyRepr(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]interface{}:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = pyRepr(k) + ": " + pyRepr(x[k])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprint(v)
}
