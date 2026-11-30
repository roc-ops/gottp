package macro

import (
	"errors"
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"sort"

	"go.starlark.net/starlark"
)

// TTPData is the data a parse's Starlark macros see in _ttp_ (#206). Each
// function returns the map as it is when a macro reads it, so a macro sees
// the values recorded so far, as TTP's macros see its live dicts.
type TTPData struct {
	// Vars is _ttp_["vars"]: the template's <vars>, the parse's vars and
	// the variables of the input being parsed (TTP's parser vars).
	Vars func() map[string]interface{}
	// GlobalVars is _ttp_["global_vars"]: the variables record() and
	// count(globvar=) saved in the parse.
	GlobalVars func() map[string]interface{}
	// Tuples, when not nil, tells the lists of v, the value of the
	// variable name in Vars, that were written as tuples: it returns a
	// function that reports whether the list at a path from v (dict keys
	// and list indexes) is one, or nil when none is. A macro gets such a
	// list as a tuple, as Python TTP's does.
	Tuples func(name string, v interface{}) func(path []interface{}) bool
	// KeyOrder gives the macro's data's dicts their key order, and
	// records that of the dicts it returns (#414); nil sorts.
	KeyOrder *keyorder.Table
}

// ErrTTPLimit is the error, wrapped, of a macro using _ttp_ in a way
// Python TTP allows and gottp doesn't: setting a key of _ttp_ or of its
// vars or global_vars, which are read-only in gottp, or reading a key
// gottp's _ttp_ doesn't have (ttpUnsupported).
var ErrTTPLimit = errors.New("a limit of gottp's _ttp_")

// ttpLimitError is an ErrTTPLimit error.
type ttpLimitError struct{ msg string }

func (e *ttpLimitError) Error() string        { return e.msg }
func (e *ttpLimitError) Is(target error) bool { return target == ErrTTPLimit }

// ttpUnsupported are the keys of Python TTP's _ttp_ that gottp's macros
// don't get: TTP's Python objects (the parser, results and template
// objects) and its function tables. Reading one fails with ErrTTPLimit,
// rather than a KeyError, which a match variable macro would swallow
// (#146), giving a different result silently. "k in _ttp_" is True for
// one, as in Python TTP, so that it agrees with _ttp_[k], which doesn't
// raise KeyError; they aren't among _ttp_'s keys(), len() or iteration.
var ttpUnsupported = map[string]bool{
	"ttp_object": true, "template_obj": true, "parser_object": true, "results_object": true,
	"dynamic_path_key_to_int": true, "_custom_functions_": true,
	"match": true, "group": true, "input": true, "output": true, "returners": true,
	"formatters": true, "variable": true, "lookup": true, "macro_tag": true, "utils": true,
}

// ttpDict is _ttp_ for a parse's macros: a read-only dict of "macro" (the
// macro blocks' functions, by name), "python_major_version" (3),
// "global_vars" and "vars".
type ttpDict struct {
	keys    []string
	entries map[string]starlark.Value
	// loading is set while the blocks' top-level code runs, at the
	// compile (loadTimeTTP) and in a parse's module
	// (StarlarkEngine.NewModule): it sees what TTP's sees when it loads
	// the template, empty vars, global_vars and macro dicts (each read a
	// new one, so a change to one is lost).
	loading bool
}

// entry returns _ttp_[k] as a macro sees it now, and whether k is one of
// the keys.
func (t *ttpDict) entry(k string) (starlark.Value, bool) {
	v, ok := t.entries[k]
	if ok && t.loading && k != "python_major_version" {
		return starlark.NewDict(0), true
	}
	return v, ok
}

// NewTTPDict returns _ttp_ for StarlarkEngine.NewModule, with d's data.
// It holds data only, never a function that reaches the host.
func NewTTPDict(d TTPData) starlark.Value {
	empty := func() map[string]interface{} { return nil }
	if d.Vars == nil {
		d.Vars = empty
	}
	if d.GlobalVars == nil {
		d.GlobalVars = empty
	}
	t := &ttpDict{
		keys: []string{"macro", "python_major_version", "global_vars", "vars"},
		entries: map[string]starlark.Value{
			"macro":                starlark.NewDict(0),
			"python_major_version": starlark.MakeInt(3),
			"global_vars":          &liveDict{name: `_ttp_["global_vars"]`, get: d.GlobalVars},
			"vars":                 &liveDict{name: `_ttp_["vars"]`, get: d.Vars, tuples: d.Tuples},
		},
	}
	return t
}

// setMacros sets _ttp_["macro"] to the module's functions, as TTP's
// _ttp_["macro"] holds the template's macros. It is a plain dict, which
// a macro may change, as it may change TTP's.
func (t *ttpDict) setMacros(globals map[string]starlark.Value) {
	d := starlark.NewDict(len(globals))
	names := make([]string, 0, len(globals))
	for name, v := range globals {
		if _, ok := v.(starlark.Callable); ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		_ = d.SetKey(starlark.String(name), globals[name])
	}
	t.entries["macro"] = d
}

var (
	_ starlark.IterableMapping = (*ttpDict)(nil)
	_ starlark.HasSetKey       = (*ttpDict)(nil)
	_ starlark.HasAttrs        = (*ttpDict)(nil)
	_ starlark.IterableMapping = (*liveDict)(nil)
	_ starlark.HasSetKey       = (*liveDict)(nil)
	_ starlark.HasAttrs        = (*liveDict)(nil)
)

func (t *ttpDict) String() string        { return t.dict().String() }
func (t *ttpDict) Type() string          { return "dict" }
func (t *ttpDict) Freeze()               {}
func (t *ttpDict) Truth() starlark.Bool  { return starlark.True }
func (t *ttpDict) Hash() (uint32, error) { return 0, fmt.Errorf("unhashable type: dict") }
func (t *ttpDict) Len() int              { return len(t.keys) }

func (t *ttpDict) Get(k starlark.Value) (starlark.Value, bool, error) {
	s, ok := k.(starlark.String)
	if !ok {
		return nil, false, nil
	}
	if v, ok := t.entry(string(s)); ok {
		return v, true, nil
	}
	if ttpUnsupported[string(s)] {
		// found, so that "in" (which ignores the error) agrees.
		return nil, true, &ttpLimitError{fmt.Sprintf(`_ttp_[%q] is not available in gottp's macros: gottp's _ttp_ has only "vars", "global_vars", "macro" and "python_major_version" (Python TTP's also holds its own objects and functions)`, string(s))}
	}
	return nil, false, nil
}

func (t *ttpDict) SetKey(k, v starlark.Value) error {
	return &ttpLimitError{fmt.Sprintf("_ttp_ is read-only in gottp's macros: can't set _ttp_[%s] (Python TTP's macros can)", k)}
}

func (t *ttpDict) Items() []starlark.Tuple {
	items := make([]starlark.Tuple, len(t.keys))
	for i, k := range t.keys {
		v, _ := t.entry(k)
		items[i] = starlark.Tuple{starlark.String(k), v}
	}
	return items
}

func (t *ttpDict) Iterate() starlark.Iterator { return keysIterator(t.keys) }

func (t *ttpDict) dict() *starlark.Dict {
	d := starlark.NewDict(len(t.keys))
	for _, kv := range t.Items() {
		_ = d.SetKey(kv[0], kv[1])
	}
	return d
}

func (t *ttpDict) Attr(name string) (starlark.Value, error) {
	return mappingAttr(t, name)
}

func (t *ttpDict) AttrNames() []string { return mappingAttrNames }

// liveDict is a read-only dict view of a Go map, read when it is used:
// _ttp_["vars"] and _ttp_["global_vars"]. Its values are converted to
// Starlark on each read and frozen, so changing one fails rather than
// changing a copy that is then lost.
type liveDict struct {
	name string
	get  func() map[string]interface{}
	// tuples, when not nil, marks the lists written as tuples (see
	// TTPData.Tuples).
	tuples func(name string, v interface{}) func(path []interface{}) bool
}

// value converts the value v of the key k to Starlark, frozen.
func (d *liveDict) value(k string, v interface{}) starlark.Value {
	if d.tuples != nil {
		if isTuple := d.tuples(k, v); isTuple != nil {
			sv := toStarlarkTuples(v, nil, isTuple, 0)
			sv.Freeze()
			return sv
		}
	}
	return frozen(v)
}

// toStarlarkTuples is ToStarlark that makes each list under v that
// isTuple reports, by its path from v, a tuple.
func toStarlarkTuples(v interface{}, path []interface{}, isTuple func([]interface{}) bool, depth int) starlark.Value {
	if depth > maxTupleDepth {
		return (*Converter)(nil).ToStarlark(v)
	}
	sub := func(k interface{}) []interface{} {
		return append(append(make([]interface{}, 0, len(path)+1), path...), k)
	}
	switch x := v.(type) {
	case []interface{}:
		items := make([]starlark.Value, len(x))
		for i, item := range x {
			items[i] = toStarlarkTuples(item, sub(i), isTuple, depth+1)
		}
		if isTuple(path) {
			return starlark.Tuple(items)
		}
		return starlark.NewList(items)
	case map[string]interface{}:
		// As ToStarlark converts a map: its keys sorted.
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		dict := starlark.NewDict(len(x))
		for _, k := range keys {
			_ = dict.SetKey(starlark.String(k), toStarlarkTuples(x[k], sub(k), isTuple, depth+1))
		}
		return dict
	}
	return (*Converter)(nil).ToStarlark(v)
}

// maxTupleDepth bounds how deeply toStarlarkTuples follows the paths of
// tuples: as deep as a <vars> literal nests.
const maxTupleDepth = 100

func (d *liveDict) String() string        { return d.dict().String() }
func (d *liveDict) Type() string          { return "dict" }
func (d *liveDict) Freeze()               {}
func (d *liveDict) Truth() starlark.Bool  { return d.Len() > 0 }
func (d *liveDict) Hash() (uint32, error) { return 0, fmt.Errorf("unhashable type: dict") }
func (d *liveDict) Len() int              { return len(d.get()) }

func (d *liveDict) Get(k starlark.Value) (starlark.Value, bool, error) {
	s, ok := k.(starlark.String)
	if !ok {
		return nil, false, nil
	}
	v, ok := d.get()[string(s)]
	if !ok {
		return nil, false, nil
	}
	return d.value(string(s), v), true, nil
}

func (d *liveDict) SetKey(k, v starlark.Value) error {
	return &ttpLimitError{fmt.Sprintf("%s is read-only in gottp's macros: can't set %s[%s] (Python TTP's macros can)", d.name, d.name, k)}
}

func (d *liveDict) sortedKeys() []string {
	m := d.get()
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (d *liveDict) Items() []starlark.Tuple {
	m := d.get()
	keys := d.sortedKeys()
	items := make([]starlark.Tuple, len(keys))
	for i, k := range keys {
		items[i] = starlark.Tuple{starlark.String(k), d.value(k, m[k])}
	}
	return items
}

func (d *liveDict) Iterate() starlark.Iterator { return keysIterator(d.sortedKeys()) }

func (d *liveDict) dict() *starlark.Dict {
	items := d.Items()
	dict := starlark.NewDict(len(items))
	for _, kv := range items {
		_ = dict.SetKey(kv[0], kv[1])
	}
	return dict
}

func (d *liveDict) Attr(name string) (starlark.Value, error) {
	return mappingAttr(d, name)
}

func (d *liveDict) AttrNames() []string { return mappingAttrNames }

// frozen converts v to Starlark, frozen.
func frozen(v interface{}) starlark.Value {
	sv := (*StarlarkEngine)(nil).goToStarlark(v)
	sv.Freeze()
	return sv
}

// mappingAttrNames are the methods of the read-only dicts: dict's methods
// that don't change it.
var mappingAttrNames = []string{"copy", "get", "items", "keys", "values"}

// mappingAttr returns dict method name of m, a read-only dict; copy
// returns a real dict, which the macro may change.
func mappingAttr(m starlark.IterableMapping, name string) (starlark.Value, error) {
	switch name {
	case "get":
		return starlark.NewBuiltin("get", func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
			var key, dflt starlark.Value = nil, starlark.None
			if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 1, &key, &dflt); err != nil {
				return nil, err
			}
			v, found, err := m.Get(key)
			if err != nil {
				return nil, err
			}
			if !found {
				return dflt, nil
			}
			return v, nil
		}), nil
	case "keys", "values", "items", "copy":
		return starlark.NewBuiltin(name, func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
			if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 0); err != nil {
				return nil, err
			}
			items := m.Items()
			switch name {
			case "copy":
				d := starlark.NewDict(len(items))
				for _, kv := range items {
					_ = d.SetKey(kv[0], kv[1])
				}
				return d, nil
			case "items":
				l := make([]starlark.Value, len(items))
				for i, kv := range items {
					l[i] = kv
				}
				return starlark.NewList(l), nil
			}
			l := make([]starlark.Value, len(items))
			for i, kv := range items {
				if name == "keys" {
					l[i] = kv[0]
				} else {
					l[i] = kv[1]
				}
			}
			return starlark.NewList(l), nil
		}), nil
	}
	return nil, nil
}

// keysIterator iterates keys, as strings.
func keysIterator(keys []string) starlark.Iterator {
	return &stringsIterator{keys: keys}
}

type stringsIterator struct {
	keys []string
	i    int
}

func (it *stringsIterator) Next(p *starlark.Value) bool {
	if it.i >= len(it.keys) {
		return false
	}
	*p = starlark.String(it.keys[it.i])
	it.i++
	return true
}

func (it *stringsIterator) Done() {}
