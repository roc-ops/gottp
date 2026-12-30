package macro

import (
	"fmt"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// Python's bool is an int in sets and dict merges too (#416): {1} | {True}
// is {1}, {1, 2} - {True} is {2}, {1: "a"} | {True: "b"} is {1: 'b'}.
// rewritePython sends these operations to the helpers below, which do
// what Python does when a bool could meet an int (an operand holds a
// bool, hasBool), and Starlark's operation otherwise:
//
//   - a | b, a & b, a ^ b and a - b (binHelperNames' helper for the
//     operator), when boolNumberOperands;
//   - x |= y, x &= y, x ^= y and x -= y (pyInplaceName), whose target is
//     evaluated twice, so only a target cloneRead can read again; Python
//     changes a set (and a dict's |=) in place;
//   - a set's union, difference, intersection, symmetric_difference,
//     issubset, issuperset, isdisjoint, update, discard and remove
//     (pyBoolMethName, setMethod);
//   - a dict display (pyDictDisplayName), whose keys Python takes for one
//     are one (the first key, with the last value), where Starlark's
//     display fails on a repeated key: {1: "a", True: "b", 1.0: "c"} is
//     {1: 'c'}.
const (
	pyOrName          = "__gottp_or__"
	pyAndName         = "__gottp_and__"
	pyXorName         = "__gottp_xor__"
	pySubName         = "__gottp_sub__"
	pyInplaceName     = "__gottp_inplace__"
	pyDictDisplayName = "__gottp_dictdisplay__"
)

// setHelpers are the helpers above, for boolHelpers.
func setHelpers() starlark.StringDict {
	h := starlark.StringDict{
		pyInplaceName:     starlark.NewBuiltin(pyInplaceName, pyInplaceBuiltin),
		pyDictDisplayName: starlark.NewBuiltin(pyDictDisplayName, pyDictDisplay),
	}
	for op, name := range binHelperNames {
		h[name] = starlark.NewBuiltin(name, pyBinBuiltin(op))
	}
	return h
}

// binHelperNames are the helpers of a | b, a & b, a ^ b and a - b, by
// operator.
var binHelperNames = map[syntax.Token]string{syntax.PIPE: pyOrName, syntax.AMP: pyAndName, syntax.CIRCUMFLEX: pyXorName, syntax.MINUS: pySubName}

// binOps are the operators pyInplaceName takes, by the text
// rewritePython passes.
var binOps = map[string]syntax.Token{"|": syntax.PIPE, "&": syntax.AMP, "^": syntax.CIRCUMFLEX, "-": syntax.MINUS}

// setMethods are a set's methods setMethod does as Python does.
var setMethods = map[string]bool{
	"union": true, "difference": true, "intersection": true, "symmetric_difference": true,
	"issubset": true, "issuperset": true, "isdisjoint": true, "update": true, "discard": true, "remove": true,
}

// setHasBool reports whether an item of s holds a bool (hasBool).
func setHasBool(s *starlark.Set) bool {
	for v := range s.Elements() {
		if hasBool(v) {
			return true
		}
	}
	return false
}

func setItems(s *starlark.Set) []starlark.Value {
	out := make([]starlark.Value, 0, s.Len())
	for v := range s.Elements() {
		out = append(out, v)
	}
	return out
}

// pySetFrom is set(items) in Python: the first of the items equal in
// Python kept.
func pySetFrom(items []starlark.Value) (*starlark.Set, error) {
	out := starlark.NewSet(len(items))
	for _, v := range items {
		if err := pySetAdd(out, v); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// pySetAdd is Python's s.add(v): nothing when s has an item equal to v.
func pySetAdd(s *starlark.Set, v starlark.Value) error {
	found, err := pySetHas(s, v)
	if err != nil || found {
		return err
	}
	return s.Insert(v)
}

// pySetDiscard is Python's s.discard(v), reporting whether an item went.
func pySetDiscard(s *starlark.Set, v starlark.Value) (bool, error) {
	item, found, err := pySetFind(s, v)
	if err != nil || !found {
		return false, err
	}
	return s.Delete(item)
}

// pySetOp is Python's a op b for two sets, op one of binOps' tokens, as
// CPython computes it: | adds b's items a lacks to a copy of a; - keeps
// a's items b lacks; & walks the smaller set (b when they are as large)
// and keeps its items the other has; ^ starts from a copy of b and, for
// each item of a, drops it from the copy when the copy has it, else adds
// it.
func pySetOp(op syntax.Token, a, b *starlark.Set) (*starlark.Set, error) {
	switch op {
	case syntax.PIPE:
		out, err := pySetFrom(setItems(a))
		if err != nil {
			return nil, err
		}
		for _, v := range setItems(b) {
			if err := pySetAdd(out, v); err != nil {
				return nil, err
			}
		}
		return out, nil
	case syntax.MINUS:
		out := starlark.NewSet(a.Len())
		for _, v := range setItems(a) {
			found, err := pySetHas(b, v)
			if err != nil {
				return nil, err
			}
			if !found {
				if err := out.Insert(v); err != nil {
					return nil, err
				}
			}
		}
		return out, nil
	case syntax.AMP:
		walk, other := b, a
		if b.Len() > a.Len() {
			walk, other = a, b
		}
		out := starlark.NewSet(walk.Len())
		for _, v := range setItems(walk) {
			found, err := pySetHas(other, v)
			if err != nil {
				return nil, err
			}
			if found {
				if err := pySetAdd(out, v); err != nil {
					return nil, err
				}
			}
		}
		return out, nil
	case syntax.CIRCUMFLEX:
		out, err := pySetFrom(setItems(b))
		if err != nil {
			return nil, err
		}
		for _, v := range setItems(a) {
			gone, err := pySetDiscard(out, v)
			if err != nil {
				return nil, err
			}
			if !gone {
				if err := out.Insert(v); err != nil {
					return nil, err
				}
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("set operator %s", op)
}

// pyDictUnion sets the items of src in dst, each at dst's own key equal to
// its key in Python (Python's dict update).
func pyDictUnion(dst *starlark.Dict, src starlark.IterableMapping) error {
	for _, kv := range src.Items() {
		if err := dst.SetKey(pyDictKey(dst, kv[0]), kv[1]); err != nil {
			return err
		}
	}
	return nil
}

// boolOperands reports whether a op b could differ in Python and
// Starlark: both are sets or both dicts, and one holds a bool key.
func boolOperands(a, b starlark.Value) bool {
	switch x := a.(type) {
	case *starlark.Set:
		y, ok := b.(*starlark.Set)
		return ok && (setHasBool(x) || setHasBool(y))
	case *starlark.Dict:
		y, ok := b.(*starlark.Dict)
		return ok && (anyBoolKey(x.Keys()) || anyBoolKey(y.Keys()))
	}
	return false
}

// pyBinBuiltin is the helper of the operator op: helper(a, b) is
// Python's a op b.
func pyBinBuiltin(op syntax.Token) func(*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return func(thread *starlark.Thread, bi *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
		if len(args) != 2 {
			return nil, fmt.Errorf("%s: want 2 arguments", bi.Name())
		}
		if err := setOpCheck(thread, op, args[0], args[1]); err != nil {
			return nil, err
		}
		return pyBinary(op, args[0], args[1])
	}
}

// pyBinary is Python's a op b, op one of binHelperNames' operators.
func pyBinary(op syntax.Token, a, b starlark.Value) (starlark.Value, error) {
	if _, ok := a.(starlark.Int); ok {
		if _, ok := b.(starlark.Int); ok {
			return starlark.Binary(op, a, b)
		}
	}
	if v, ok, err := boolArith(op, a, b); ok {
		return v, err
	}
	if boolOperands(a, b) {
		switch x := a.(type) {
		case *starlark.Set:
			return pySetOp(op, x, b.(*starlark.Set))
		case *starlark.Dict:
			if op == syntax.PIPE {
				out := starlark.NewDict(x.Len())
				for _, kv := range x.Items() {
					if err := out.SetKey(kv[0], kv[1]); err != nil {
						return nil, err
					}
				}
				return out, pyDictUnion(out, b.(*starlark.Dict))
			}
		}
	}
	return starlark.Binary(op, a, b)
}

// pyInplaceBuiltin is pyInplaceName(op, x, y), the value x op= y assigns
// to x: Python changes a set, and a dict with |, in place, and returns
// it.
func pyInplaceBuiltin(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 3 {
		return nil, fmt.Errorf("%s: want 3 arguments", pyInplaceName)
	}
	opText, _ := starlark.AsString(args[0])
	op := binOps[opText]
	x, y := args[1], args[2]
	if v, ok, err := boolArith(op, x, y); ok {
		return v, err
	}
	if err := setOpCheck(thread, op, x, y); err != nil {
		return nil, err // the new set, or dict, x becomes
	}
	switch t := x.(type) {
	case *starlark.Set:
		other, ok := y.(*starlark.Set)
		if !ok {
			break
		}
		res, err := pySetOp(op, t, other)
		if err != nil {
			return nil, err
		}
		if err := t.Clear(); err != nil {
			return nil, err
		}
		for v := range res.Elements() {
			if err := t.Insert(v); err != nil {
				return nil, err
			}
		}
		return t, nil
	case *starlark.Dict:
		other, ok := y.(*starlark.Dict)
		if !ok || op != syntax.PIPE {
			break
		}
		return t, pyDictUnion(t, other)
	}
	return starlark.Binary(op, x, y)
}

// pyDictDisplay is pyDictDisplayName(k1, v1, k2, v2, ...), the dict
// display {k1: v1, k2: v2, ...}: a key equal in Python to an earlier one
// sets the earlier key's value, as in Python.
func pyDictDisplay(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args)%2 != 0 {
		return nil, fmt.Errorf("%s: want key and value pairs", pyDictDisplayName)
	}
	d := starlark.NewDict(len(args) / 2)
	for i := 0; i < len(args); i += 2 {
		if err := d.SetKey(pyDictKey(d, args[i]), args[i+1]); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// setMethod is Python's s.name(*args) for setMethods, when an item of s
// or of an argument holds a bool; handled is false otherwise, and the
// set's own method runs.
func setMethod(s *starlark.Set, name string, args starlark.Tuple) (v starlark.Value, handled bool, err error) {
	if name == "discard" || name == "remove" {
		if len(args) != 1 || (!hasBool(args[0]) && !setHasBool(s)) {
			return nil, false, nil
		}
		gone, err := pySetDiscard(s, args[0])
		if err != nil {
			return nil, true, err
		}
		if !gone && name == "remove" {
			return nil, true, fmt.Errorf("KeyError: %s", pyReprOf(args[0]))
		}
		return starlark.None, true, nil
	}
	others := make([][]starlark.Value, len(args))
	bools := setHasBool(s)
	for i, a := range args {
		items, err := pyItems(a)
		if err != nil {
			return nil, false, nil // the set's own method's error
		}
		others[i] = items
		if !bools {
			bools = anyBoolKey(items)
		}
	}
	if !bools && name != "isdisjoint" {
		// Starlark's sets have no isdisjoint.
		return nil, false, nil
	}
	asSet := func(i int) (*starlark.Set, error) {
		if o, ok := args[i].(*starlark.Set); ok {
			return o, nil
		}
		return pySetFrom(others[i])
	}
	switch name {
	case "union", "update":
		out := s
		if name == "union" {
			if out, err = pySetFrom(setItems(s)); err != nil {
				return nil, true, err
			}
		}
		for _, items := range others {
			for _, v := range items {
				if err := pySetAdd(out, v); err != nil {
					return nil, true, err
				}
			}
		}
		if name == "update" {
			return starlark.None, true, nil
		}
		return out, true, nil
	case "difference":
		out, err := pySetFrom(setItems(s))
		if err != nil {
			return nil, true, err
		}
		for _, items := range others {
			for _, v := range items {
				if _, err := pySetDiscard(out, v); err != nil {
					return nil, true, err
				}
			}
		}
		return out, true, nil
	case "intersection":
		out := s
		if len(args) == 0 {
			out, err = pySetFrom(setItems(s))
			return out, true, err
		}
		for i := range args {
			if o, ok := args[i].(*starlark.Set); ok {
				if out, err = pySetOp(syntax.AMP, out, o); err != nil {
					return nil, true, err
				}
				continue
			}
			// A non-set's items, each kept when out has it.
			next := starlark.NewSet(0)
			for _, v := range others[i] {
				found, err := pySetHas(out, v)
				if err != nil {
					return nil, true, err
				}
				if found {
					if err := pySetAdd(next, v); err != nil {
						return nil, true, err
					}
				}
			}
			out = next
		}
		return out, true, nil
	case "symmetric_difference":
		if len(args) != 1 {
			return nil, false, nil
		}
		o, err := asSet(0)
		if err != nil {
			return nil, true, err
		}
		out, err := pySetOp(syntax.CIRCUMFLEX, s, o)
		return out, true, err
	case "issubset", "issuperset", "isdisjoint":
		if len(args) != 1 {
			return nil, false, nil
		}
		o, err := asSet(0)
		if err != nil {
			return nil, true, err
		}
		in, of := s, o // every item of in is in of
		if name == "issuperset" {
			in, of = o, s
		}
		for _, v := range setItems(in) {
			found, err := pySetHas(of, v)
			if err != nil {
				return nil, true, err
			}
			if name == "isdisjoint" && found {
				return starlark.False, true, nil
			}
			if name != "isdisjoint" && !found {
				return starlark.False, true, nil
			}
		}
		return starlark.True, true, nil
	}
	return nil, false, nil
}
