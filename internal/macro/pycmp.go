package macro

import (
	"fmt"
	"sort"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// Python orders a bool as the int it is (#416): True < 2, sorted([True,
// 0, 2]) is [0, True, 2], max(True, 0) is True, and True & 1 is 1.
// Starlark refuses to compare or combine a bool with an int, so:
//
//   - a < b, a <= b, a > b and a >= b are calls of cmpHelperNames' helper
//     for the operator, pyLtName(a, b), ..., when boolNumberOperands (a
//     bool held by a name and met by a number literal, x < 2, still
//     fails, as Starlark fails it: rewriting x < 2 would slow every
//     macro's loops);
//   - sorted, min and max compare with pyCompare when a value they compare
//     holds a bool, and are Starlark's otherwise;
//   - abs and range take a bool as its int, and so do x[i] and
//     x[lo:hi:step] (pyIndexBuiltin, sliceIndices);
//   - a & b, a | b, a ^ b and a - b with a bool and an int (or two bools)
//     are Python's (pyBinBuiltin, boolArith), when boolNumberOperands.
//
// The other arithmetic (True + 1, True * 3, -True, "ab" * True, x - 1
// with a bool x) still fails the macro: rewriting every + and * would
// slow every macro.
const (
	pyLtName = "__gottp_lt__"
	pyLeName = "__gottp_le__"
	pyGtName = "__gottp_gt__"
	pyGeName = "__gottp_ge__"
)

// cmpHelperNames are the helpers of the comparisons, by operator.
var cmpHelperNames = map[syntax.Token]string{syntax.LT: pyLtName, syntax.LE: pyLeName, syntax.GT: pyGtName, syntax.GE: pyGeName}

// cmpHelpers are the comparisons' helpers and the built-ins that order
// values, for boolHelpers and pythonBuiltins.
func cmpHelpers() starlark.StringDict {
	h := starlark.StringDict{
		"sorted": starlark.NewBuiltin("sorted", pySorted),
		"min":    starlark.NewBuiltin("min", pyMinMax),
		"max":    starlark.NewBuiltin("max", pyMinMax),
		"abs":    starlark.NewBuiltin("abs", pyAbs),
		"range":  starlark.NewBuiltin("range", pyRange),
	}
	for op, name := range cmpHelperNames {
		h[name] = starlark.NewBuiltin(name, pyCmpBuiltin(op))
	}
	return h
}

// deepBool reports whether v is a bool or a list or tuple holding one, at
// any depth: a value Python orders otherwise than Starlark.
func deepBool(v starlark.Value) bool {
	switch x := v.(type) {
	case starlark.Bool:
		return true
	case starlark.Tuple:
		for _, e := range x {
			if deepBool(e) {
				return true
			}
		}
	case *starlark.List:
		for i := 0; i < x.Len(); i++ {
			if deepBool(x.Index(i)) {
				return true
			}
		}
	}
	return false
}

// pyCompare is Python's a op b for an ordering op: a bool is the int it
// is, also in lists and tuples, which compare item by item.
func pyCompare(op syntax.Token, a, b starlark.Value, depth int) (bool, error) {
	if depth < 1 {
		return false, fmt.Errorf("RecursionError: maximum recursion depth exceeded in comparison")
	}
	_, aBool := a.(starlark.Bool)
	_, bBool := b.(starlark.Bool)
	if (aBool || bBool) && isNumeric(a) && isNumeric(b) {
		x, _ := boolNumber(a)
		y, _ := boolNumber(b)
		return starlark.Compare(op, x, y)
	}
	var xs, ys []starlark.Value
	switch x := a.(type) {
	case *starlark.List:
		y, ok := b.(*starlark.List)
		if !ok || (!deepBool(x) && !deepBool(y)) {
			break
		}
		for i := 0; i < x.Len(); i++ {
			xs = append(xs, x.Index(i))
		}
		for i := 0; i < y.Len(); i++ {
			ys = append(ys, y.Index(i))
		}
	case starlark.Tuple:
		y, ok := b.(starlark.Tuple)
		if !ok || (!deepBool(x) && !deepBool(y)) {
			break
		}
		xs, ys = x, y
	}
	if xs == nil && ys == nil {
		return starlark.Compare(op, a, b)
	}
	// The first items that differ decide; else the shorter is less.
	for i := 0; i < len(xs) && i < len(ys); i++ {
		eq, err := pyEqual(xs[i], ys[i], depth-1)
		if err != nil {
			return false, err
		}
		if !eq {
			return pyCompare(op, xs[i], ys[i], depth-1)
		}
	}
	return starlark.Compare(op, starlark.MakeInt(len(xs)), starlark.MakeInt(len(ys)))
}

// pyCmpBuiltin is the helper of the comparison op: helper(a, b) is
// Python's a op b.
func pyCmpBuiltin(op syntax.Token) func(*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
		if len(args) != 2 {
			return nil, fmt.Errorf("%s: want 2 arguments", b.Name())
		}
		x, y := args[0], args[1]
		if !boolSensitive(x) && !boolSensitive(y) {
			ok, err := starlark.Compare(op, x, y)
			return starlark.Bool(ok), err
		}
		ok, err := pyCompare(op, x, y, maxCompareDepth)
		return starlark.Bool(ok), err
	}
}

// boolArith is Python's a op b for &, |, ^ and - when an operand is a
// bool and the other an int, a float or a bool; ok is false otherwise.
// Two bools give a bool for &, | and ^, as in Python.
func boolArith(op syntax.Token, a, b starlark.Value) (starlark.Value, bool, error) {
	x, aBool := a.(starlark.Bool)
	y, bBool := b.(starlark.Bool)
	if (!aBool && !bBool) || !isNumeric(a) || !isNumeric(b) {
		return nil, false, nil
	}
	if aBool && bBool && op != syntax.MINUS {
		switch op {
		case syntax.AMP:
			return x && y, true, nil
		case syntax.PIPE:
			return x || y, true, nil
		case syntax.CIRCUMFLEX:
			return starlark.Bool(x != y), true, nil
		}
	}
	m, _ := boolNumber(a)
	n, _ := boolNumber(b)
	v, err := starlark.Binary(op, m, n)
	return v, true, err
}

// orderKeys returns the keys sorted, min and max order items by: each
// item's key(item), or the items themselves without a key.
func orderKeys(thread *starlark.Thread, items []starlark.Value, key starlark.Value) ([]starlark.Value, error) {
	if key == nil || key == starlark.None {
		return items, nil
	}
	keys := make([]starlark.Value, len(items))
	for i, v := range items {
		k, err := starlark.Call(thread, key, starlark.Tuple{v}, nil)
		if err != nil {
			return nil, err
		}
		keys[i] = k
	}
	return keys, nil
}

func anyDeepBool(vs []starlark.Value) bool {
	for _, v := range vs {
		if deepBool(v) {
			return true
		}
	}
	return false
}

// pySorted is Python's sorted(iterable, key=None, reverse=False): stable,
// with Python's order of a bool and an int when a key holds a bool, else
// Starlark's sorted.
func pySorted(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var iterable starlark.Iterable
	var key, reverse starlark.Value
	if err := starlark.UnpackArgs("sorted", args, kwargs, "iterable", &iterable, "key?", &key, "reverse?", &reverse); err != nil {
		return nil, err
	}
	items, err := pyItems(iterable)
	if err != nil {
		return nil, err
	}
	keys, err := orderKeys(thread, items, key)
	if err != nil {
		return nil, err
	}
	if !anyDeepBool(keys) && (key == nil || key == starlark.None) {
		return starlark.Call(thread, starlark.Universe["sorted"], args, kwargs)
	}
	desc := reverse != nil && bool(reverse.Truth())
	idx := make([]int, len(items))
	for i := range idx {
		idx[i] = i
	}
	var cmpErr error
	sort.SliceStable(idx, func(i, j int) bool {
		if cmpErr != nil {
			return false
		}
		a, c := keys[idx[i]], keys[idx[j]]
		if desc {
			a, c = c, a
		}
		less, err := pyCompare(syntax.LT, a, c, maxCompareDepth)
		if err != nil {
			cmpErr = err
		}
		return less
	})
	if cmpErr != nil {
		return nil, fmt.Errorf("sorted: %w", cmpErr)
	}
	out := make([]starlark.Value, len(items))
	for i, k := range idx {
		out[i] = items[k]
	}
	return starlark.NewList(out), nil
}

// pyMinMax is Python's min and max: the first least (greatest) value,
// with Python's order of a bool and an int when a key holds a bool, else
// Starlark's.
func pyMinMax(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	native := starlark.Universe[b.Name()]
	var key, dflt starlark.Value
	var keyKw []starlark.Tuple // kwargs without default, for native
	for _, kv := range kwargs {
		switch name, _ := starlark.AsString(kv[0]); name {
		case "key":
			key = kv[1]
			keyKw = append(keyKw, kv)
		case "default":
			dflt = kv[1]
		default:
			return starlark.Call(thread, native, args, kwargs)
		}
	}
	var items []starlark.Value
	switch {
	case len(args) == 1:
		var err error
		if items, err = pyItems(args[0]); err != nil {
			return starlark.Call(thread, native, args, kwargs)
		}
	case len(args) > 1:
		if dflt != nil {
			return starlark.Call(thread, native, args, kwargs)
		}
		items = args
	default:
		return starlark.Call(thread, native, args, kwargs)
	}
	keys, err := orderKeys(thread, items, key)
	if err != nil {
		return nil, err
	}
	if len(items) > 0 && !anyDeepBool(keys) && (key == nil || key == starlark.None) {
		return starlark.Call(thread, native, args, keyKw)
	}
	if len(items) == 0 {
		if dflt != nil {
			return dflt, nil
		}
		return nil, fmt.Errorf("ValueError: %s() iterable argument is empty", b.Name())
	}
	op := syntax.LT
	if b.Name() == "max" {
		op = syntax.GT
	}
	best := 0
	for i := 1; i < len(items); i++ {
		better, err := pyCompare(op, keys[i], keys[best], maxCompareDepth)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", b.Name(), err)
		}
		if better {
			best = i
		}
	}
	return items[best], nil
}

// pyAbs is abs(x), a bool's as its int's.
func pyAbs(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(args) == 1 && len(kwargs) == 0 {
		if n, ok := boolNumber(args[0]); ok {
			return n, nil
		}
	}
	return starlark.Call(thread, starlark.Universe["abs"], args, kwargs)
}

// pyRange is range(...), a bool argument read as its int.
func pyRange(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	copied := false
	for i, a := range args {
		if n, ok := boolNumber(a); ok {
			if !copied {
				args, copied = append(starlark.Tuple(nil), args...), true
			}
			args[i] = n
		}
	}
	return starlark.Call(thread, starlark.Universe["range"], args, kwargs)
}
