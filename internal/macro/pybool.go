package macro

import (
	"fmt"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// Python's bool is a subclass of int (#416): True == 1, 0 == False,
// {1: "a"}[True] is "a", True in [1] is True, and {1: "a", True: "b"} is
// one key. Starlark keeps bool and int apart, so rewritePython calls these
// helpers where the two could meet without an error:
//
//   - a == b and a != b, unless an operand is a str literal or None
//     (pyEqName);
//   - x in y and x not in y, unless an operand is a str literal (pyInName);
//   - x.get(k, ...) with a key that isn't a str literal (pyGetName), and a
//     dict's update, setdefault and pop, a list's remove and a set's add
//     with a first argument that isn't one (pyBoolMethName);
//   - d[k] = v and d[k] op= v: the key is the dict's own key equal to k,
//     if it has one (pyKeyName), as Python keeps a dict's first key;
//   - a dict or set display or comprehension with a key that isn't a str
//     literal, and a call of dict() or set(): keys equal in Python are one
//     (pyBoolKeysName).
//
// pyIndexBuiltin finds a dict's key equal in Python, and takes a bool as
// a list's index; pyDelItem deletes it. Arithmetic, ordering and the other
// operations Starlark doesn't define between a bool and an int (True + 1,
// True < 2, sorted([True, 0]), -True, abs(True)) fail the macro, loudly,
// rather than give another value.
const (
	pyEqName       = "__gottp_eq__"
	pyInName       = "__gottp_in__"
	pyGetName      = "__gottp_get__"
	pyKeyName      = "__gottp_key__"
	pyBoolKeysName = "__gottp_boolkeys__"
	pyBoolMethName = "__gottp_boolmeth__"
)

// boolMethods are the methods rewritePython sends to pyBoolMethName: a
// dict's update, setdefault and pop, a list's remove and a set's add,
// which find a key or item equal in Python.
var boolMethods = map[string]bool{"update": true, "setdefault": true, "pop": true, "remove": true, "add": true}

// boolHelpers are the helpers above, for pyHelpers.
func boolHelpers() starlark.StringDict {
	return starlark.StringDict{
		pyEqName:       starlark.NewBuiltin(pyEqName, pyEqBuiltin),
		pyInName:       starlark.NewBuiltin(pyInName, pyInBuiltin),
		pyGetName:      starlark.NewBuiltin(pyGetName, pyGetBuiltin),
		pyKeyName:      starlark.NewBuiltin(pyKeyName, pyKeyBuiltin),
		pyBoolKeysName: starlark.NewBuiltin(pyBoolKeysName, pyBoolKeysBuiltin),
		pyBoolMethName: starlark.NewBuiltin(pyBoolMethName, pyBoolMethBuiltin),
	}
}

// boolNumber returns v as the number Python's bool is (0 or 1).
func boolNumber(v starlark.Value) (starlark.Value, bool) {
	if b, ok := v.(starlark.Bool); ok {
		if b {
			return starlark.MakeInt(1), true
		}
		return starlark.MakeInt(0), true
	}
	return v, false
}

// isNumeric reports whether v is an int, a float or a bool.
func isNumeric(v starlark.Value) bool {
	switch v.(type) {
	case starlark.Int, starlark.Float, starlark.Bool:
		return true
	}
	return false
}

// holdsBoolOrNumber reports whether v could compare otherwise in Python
// than in Starlark: a bool, or a container (whose items might be bools).
func boolSensitive(v starlark.Value) bool {
	switch v.(type) {
	case starlark.Bool, *starlark.List, starlark.Tuple, *starlark.Dict, *starlark.Set:
		return true
	}
	return false
}

// pyEqual is Python's a == b for Starlark values: a bool equals the int
// (or float) of its value, also inside lists, tuples, dicts and sets.
func pyEqual(a, b starlark.Value, depth int) (bool, error) {
	if !boolSensitive(a) && !boolSensitive(b) {
		return starlark.EqualDepth(a, b, depth)
	}
	if depth < 1 {
		return false, fmt.Errorf("RecursionError: maximum recursion depth exceeded in comparison")
	}
	if isNumeric(a) && isNumeric(b) {
		x, _ := boolNumber(a)
		y, _ := boolNumber(b)
		return starlark.EqualDepth(x, y, depth)
	}
	switch x := a.(type) {
	case *starlark.List:
		y, ok := b.(*starlark.List)
		if !ok || x.Len() != y.Len() {
			return false, nil
		}
		for i := 0; i < x.Len(); i++ {
			if eq, err := pyEqual(x.Index(i), y.Index(i), depth-1); err != nil || !eq {
				return false, err
			}
		}
		return true, nil
	case starlark.Tuple:
		y, ok := b.(starlark.Tuple)
		if !ok || len(x) != len(y) {
			return false, nil
		}
		for i := range x {
			if eq, err := pyEqual(x[i], y[i], depth-1); err != nil || !eq {
				return false, err
			}
		}
		return true, nil
	case *starlark.Dict:
		y, ok := b.(*starlark.Dict)
		if !ok || x.Len() != y.Len() {
			return false, nil
		}
		for _, kv := range x.Items() {
			v, found, err := pyDictGet(y, kv[0])
			if err != nil || !found {
				return false, err
			}
			if eq, err := pyEqual(kv[1], v, depth-1); err != nil || !eq {
				return false, err
			}
		}
		return true, nil
	case *starlark.Set:
		y, ok := b.(*starlark.Set)
		if !ok || x.Len() != y.Len() {
			return false, nil
		}
		for k := range x.Elements() {
			if found, err := pySetHas(y, k); err != nil || !found {
				return false, err
			}
		}
		return true, nil
	}
	return starlark.EqualDepth(a, b, depth)
}

// boolKeyAlt returns the key a dict might hold for k in Python: the int
// for a bool, the bool for an int or float of 0 or 1.
func boolKeyAlt(k starlark.Value) (starlark.Value, bool) {
	switch x := k.(type) {
	case starlark.Bool:
		return boolNumber(x)
	case starlark.Int:
		if n, ok := x.Int64(); ok && (n == 0 || n == 1) {
			return starlark.Bool(n == 1), true
		}
	case starlark.Float:
		if x == 0 || x == 1 {
			return starlark.Bool(x == 1), true
		}
	}
	return nil, false
}

// pyDictGet is Python's lookup of k in d: a key equal to k in Python.
func pyDictGet(d *starlark.Dict, k starlark.Value) (starlark.Value, bool, error) {
	v, found, err := d.Get(k)
	if err != nil || found {
		return v, found, err
	}
	if alt, ok := boolKeyAlt(k); ok {
		return d.Get(alt)
	}
	return nil, false, nil
}

// pyDictKey returns d's own key equal to k in Python, or k.
func pyDictKey(d *starlark.Dict, k starlark.Value) starlark.Value {
	if _, found, err := d.Get(k); err != nil || found {
		return k
	}
	if alt, ok := boolKeyAlt(k); ok {
		if _, found, _ := d.Get(alt); found {
			return alt
		}
	}
	return k
}

// pySetHas is Python's k in s.
func pySetHas(s *starlark.Set, k starlark.Value) (bool, error) {
	found, err := s.Has(k)
	if err != nil || found {
		return found, err
	}
	if alt, ok := boolKeyAlt(k); ok {
		return s.Has(alt)
	}
	return false, nil
}

// pyEqBuiltin is Python's a == b (pyEqual).
func pyEqBuiltin(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyEqName)
	}
	eq, err := pyEqual(args[0], args[1], maxCompareDepth)
	return starlark.Bool(eq), err
}

// maxCompareDepth bounds the nesting pyEqual compares, as Starlark's
// own CompareLimit does.
const maxCompareDepth = 10000

// pyInBuiltin is Python's x in y: a list's, tuple's or set's item or a
// dict's key equal to x in Python; else Starlark's in.
func pyInBuiltin(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyInName)
	}
	x, y := args[0], args[1]
	switch c := y.(type) {
	case *starlark.List, starlark.Tuple:
		seq := c.(starlark.Indexable)
		for i := 0; i < seq.Len(); i++ {
			eq, err := pyEqual(x, seq.Index(i), maxCompareDepth)
			if err != nil {
				return nil, err
			}
			if eq {
				return starlark.True, nil
			}
		}
		return starlark.False, nil
	case *starlark.Dict:
		_, found, err := pyDictGet(c, x)
		return starlark.Bool(found), err
	case *starlark.Set:
		found, err := pySetHas(c, x)
		return starlark.Bool(found), err
	}
	return starlark.Binary(syntax.IN, x, y)
}

// pyGetBuiltin is x.get(*args): a dict's get finds a key equal in Python;
// any other value's get is its own.
func pyGetBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("%s: want a receiver", pyGetName)
	}
	x, rest := args[0], args[1:]
	if d, ok := x.(*starlark.Dict); ok && len(kwargs) == 0 && (len(rest) == 1 || len(rest) == 2) {
		v, found, err := pyDictGet(d, rest[0])
		if err != nil {
			return nil, err
		}
		if found {
			return v, nil
		}
		if len(rest) == 2 {
			return rest[1], nil
		}
		return starlark.None, nil
	}
	method, err := getattr(x, "get")
	if err != nil {
		return nil, err
	}
	return starlark.Call(thread, method, rest, kwargs)
}

// pyKeyBuiltin is the key d[k] = v sets: d's own key equal to k in
// Python, for a dict; a bool's int, for a list's index; else k.
func pyKeyBuiltin(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyKeyName)
	}
	switch d := args[0].(type) {
	case *starlark.Dict:
		return pyDictKey(d, args[1]), nil
	case *starlark.List:
		n, _ := boolNumber(args[1])
		return n, nil
	}
	return args[1], nil
}

// pyBoolKeysBuiltin returns its dict or set with the keys Python takes
// for one made one: the first one kept, with the last one's value, as
// Python's dict keeps a key it has and updates its value. A dict or set
// without a bool key, and any other value, is returned as it is.
func pyBoolKeysBuiltin(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("%s: want 1 argument", pyBoolKeysName)
	}
	switch x := args[0].(type) {
	case *starlark.Dict:
		if !anyBoolKey(x.Keys()) {
			return x, nil
		}
		out := starlark.NewDict(x.Len())
		for _, kv := range x.Items() {
			if err := out.SetKey(pyDictKey(out, kv[0]), kv[1]); err != nil {
				return nil, err
			}
		}
		return out, nil
	case *starlark.Set:
		var keys []starlark.Value
		for k := range x.Elements() {
			keys = append(keys, k)
		}
		if !anyBoolKey(keys) {
			return x, nil
		}
		out := starlark.NewSet(x.Len())
		for _, k := range keys {
			found, err := pySetHas(out, k)
			if err != nil {
				return nil, err
			}
			if !found {
				if err := out.Insert(k); err != nil {
					return nil, err
				}
			}
		}
		return out, nil
	}
	return args[0], nil
}

func anyBoolKey(keys []starlark.Value) bool {
	for _, k := range keys {
		if _, ok := k.(starlark.Bool); ok {
			return true
		}
	}
	return false
}

// pyBoolMethBuiltin is x.name(*args, **kwargs) (boolMethods): with the
// key or item equal in Python for a dict, a list or a set; any other
// value's own method.
func pyBoolMethBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("%s: want 2 arguments", pyBoolMethName)
	}
	x, rest := args[0], args[1:]
	name, _ := starlark.AsString(rest[0])
	rest = rest[1:]
	method, err := getattr(x, name)
	if err != nil {
		return nil, err
	}
	switch c := x.(type) {
	case *starlark.Dict:
		switch name {
		case "pop", "setdefault":
			if len(rest) >= 1 {
				rest = append(starlark.Tuple{pyDictKey(c, rest[0])}, rest[1:]...)
			}
		case "update":
			res, err := starlark.Call(thread, method, rest, kwargs)
			if err != nil || !anyBoolKey(c.Keys()) {
				return res, err
			}
			// Keys equal in Python are one: the first, with the last
			// value.
			items := c.Items()
			if err := c.Clear(); err != nil {
				return nil, err
			}
			for _, kv := range items {
				if err := c.SetKey(pyDictKey(c, kv[0]), kv[1]); err != nil {
					return nil, err
				}
			}
			return res, nil
		}
	case *starlark.List:
		if name == "remove" && len(rest) == 1 && len(kwargs) == 0 {
			for i := 0; i < c.Len(); i++ {
				eq, err := pyEqual(c.Index(i), rest[0], maxCompareDepth)
				if err != nil {
					return nil, err
				}
				if eq {
					return pyDelItem(thread, nil, starlark.Tuple{c, starlark.MakeInt(i)}, nil)
				}
			}
			return nil, fmt.Errorf("ValueError: list.remove(x): x not in list")
		}
	case *starlark.Set:
		if name == "add" && len(rest) == 1 && len(kwargs) == 0 {
			found, err := pySetHas(c, rest[0])
			if err != nil || found {
				return starlark.None, err
			}
		}
	}
	return starlark.Call(thread, method, rest, kwargs)
}
