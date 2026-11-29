package jinja2

import (
	"math"
	"math/big"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pymethod"
)

// scope is a frame of variables; a for loop's body gets a new one for each
// iteration, as in Jinja2.
type scope struct {
	vars   map[string]interface{}
	parent *scope
	// konst evaluates as Jinja2's as_const() does (fold.go).
	konst bool
}

func (s *scope) lookup(name string) (interface{}, bool) {
	for f := s; f != nil; f = f.parent {
		if v, ok := f.vars[name]; ok {
			return v, true
		}
	}
	return nil, false
}

func (s *scope) child() *scope { return &scope{vars: map[string]interface{}{}, parent: s} }

var globals = map[string]*builtin{
	"range":     {name: "range", fn: rangeFn},
	"dict":      {name: "dict", fn: dictFn},
	"namespace": {name: "namespace", fn: namespaceFn},
}

var unsupportedGlobals = map[string]bool{"lipsum": true, "cycler": true, "joiner": true}

// markupTests are the tests that don't read a Markup string's value.
var markupTests = setOf("defined undefined none")

func (s *scope) eval(e expr) (interface{}, error) {
	switch x := e.(type) {
	case *constExpr:
		return x.v, nil
	case *raiseExpr:
		return nil, x.err
	case *nameExpr:
		if v, ok := s.lookup(x.name); ok {
			return v, nil
		}
		if g, ok := globals[x.name]; ok {
			return g, nil
		}
		if unsupportedGlobals[x.name] {
			return nil, errorf("unsupported", x.line, "the global %s()", x.name)
		}
		if x.name == "self" {
			// Jinja2's global self, a TemplateReference.
			return nil, errorf("unsupported", x.line, "the global self")
		}
		return undef("'%s' is undefined", x.name), nil
	case *listExpr:
		out := make([]interface{}, len(x.items))
		for i, item := range x.items {
			v, err := s.eval(item)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case *tupleExpr:
		out := make(tuple, len(x.items))
		for i, item := range x.items {
			v, err := s.eval(item)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case *dictExpr:
		out := newDict(len(x.keys))
		for i := range x.keys {
			k, err := s.eval(x.keys[i])
			if err != nil {
				return nil, err
			}
			ks, ok := k.(string)
			if !ok {
				return nil, errorf("unsupported", 0, "a dict key of type %s (gottp's dicts have string keys)", typeName(k))
			}
			v, err := s.eval(x.values[i])
			if err != nil {
				return nil, err
			}
			out.set(ks, v)
		}
		return out, nil
	case *getattrExpr:
		obj, err := s.eval(x.obj)
		if err != nil {
			return nil, err
		}
		if _, ok := obj.(*markup); ok {
			return nil, errMarkup(x.line)
		}
		return getattr(obj, x.attr, x.line)
	case *getitemExpr:
		obj, err := s.eval(x.obj)
		if err != nil {
			return nil, err
		}
		key, err := s.eval(x.key)
		if err != nil {
			return nil, err
		}
		if _, ok := obj.(*markup); ok || hasMarkup(key) {
			return nil, errMarkup(x.line)
		}
		return getitem(obj, key, x.line)
	case *sliceExpr:
		return s.evalSlice(x)
	case *callExpr:
		fn, err := s.eval(x.fn)
		if err != nil {
			return nil, err
		}
		args, kwargs, err := s.evalArgs(x.args, x.kwargs)
		if err != nil {
			return nil, err
		}
		if err := checkArgsMarkup(x.line, args, kwargs); err != nil {
			return nil, err
		}
		if err := checkMarkup(x.line, fn); err != nil {
			// a method of a value holding a Markup string
			return nil, err
		}
		return callValue(fn, args, kwargs, x.line)
	case *filterExpr:
		arg, err := s.eval(x.arg)
		if err != nil {
			return nil, err
		}
		return s.applyFilter(x, arg)
	case *testExpr:
		arg, err := s.eval(x.arg)
		if err != nil {
			return nil, err
		}
		args, kwargs, err := s.evalArgs(x.args, x.kwargs)
		if err != nil {
			return nil, err
		}
		if !markupTests[x.name] {
			if err := checkMarkup(x.line, arg); err != nil {
				return nil, err
			}
			if err := checkArgsMarkup(x.line, args, kwargs); err != nil {
				return nil, err
			}
		}
		ok, err := tests[x.name](arg, args, kwargs, x.line)
		if err != nil {
			return nil, err
		}
		return ok != x.negate, nil
	case *binExpr:
		l, err := s.eval(x.left)
		if err != nil {
			return nil, err
		}
		r, err := s.eval(x.right)
		if err != nil {
			return nil, err
		}
		if err := checkMarkup(x.line, l, r); err != nil {
			return nil, err
		}
		return binop(x.op, l, r, x.line)
	case *unaryExpr:
		v, err := s.eval(x.arg)
		if err != nil {
			return nil, err
		}
		if err := checkMarkup(x.line, v); err != nil {
			return nil, err
		}
		return unary(x.op, v, x.line)
	case *compareExpr:
		left, err := s.eval(x.first)
		if err != nil {
			return nil, err
		}
		for i, op := range x.ops {
			right, err := s.eval(x.rest[i])
			if err != nil {
				return nil, err
			}
			if err := checkMarkup(x.line, left, right); err != nil {
				return nil, err
			}
			ok, err := compareOp(op, left, right, x.line)
			if err != nil {
				return nil, err
			}
			if !ok {
				return false, nil
			}
			left = right
		}
		return true, nil
	case *andExpr:
		l, err := s.eval(x.left)
		if err != nil || !truthy(l) {
			return l, err
		}
		return s.eval(x.right)
	case *orExpr:
		l, err := s.eval(x.left)
		if err != nil || truthy(l) {
			return l, err
		}
		return s.eval(x.right)
	case *notExpr:
		v, err := s.eval(x.arg)
		if err != nil {
			return nil, err
		}
		return !truthy(v), nil
	case *condExpr:
		t, err := s.eval(x.test)
		if err != nil {
			return nil, err
		}
		if truthy(t) {
			return s.eval(x.then)
		}
		if x.orElse == nil {
			if s.konst {
				// as_const() leaves the undefined to the runtime.
				return nil, errImpossible
			}
			return undef("the inline if-expression evaluated to false and no else section was defined."), nil
		}

		return s.eval(x.orElse)
	case *concatExpr:
		var b strings.Builder
		for _, item := range x.items {
			v, err := s.eval(item)
			if err != nil {
				return nil, err
			}
			str, err := toStr(v, 0)
			if err != nil {
				return nil, err
			}
			b.WriteString(str)
		}
		return b.String(), nil
	}
	return nil, errorf("unsupported", 0, "the expression %T", e)
}

func (s *scope) evalArgs(args []expr, kwargs []kwarg) ([]interface{}, []kwargValue, error) {
	var av []interface{}
	for _, a := range args {
		v, err := s.eval(a)
		if err != nil {
			return nil, nil, err
		}
		av = append(av, v)
	}
	var kv []kwargValue
	for _, k := range kwargs {
		v, err := s.eval(k.value)
		if err != nil {
			return nil, nil, err
		}
		kv = append(kv, kwargValue{k.key, v})
	}
	return av, kv, nil
}

func (s *scope) evalSlice(x *sliceExpr) (interface{}, error) {
	// Jinja2 compiles obj[a:b:c] to a plain Python subscript: obj, then
	// the bounds, then obj.__getitem__(slice(a, b, c)).
	obj, err := s.eval(x.obj)
	if err != nil {
		return nil, err
	}
	var parts [3]interface{}
	for i, e := range []expr{x.start, x.stop, x.step} {
		if e == nil {
			continue
		}
		if parts[i], err = s.eval(e); err != nil {
			return nil, err
		}
	}
	v, err := sliceValue(obj, parts, x.line)
	if err != nil && s.konst && getitemCatches(err) {
		// as_const() subscripts with environment.getitem.
		return undef("%s has no element %s", objectTypeRepr(obj), sliceRepr(parts)), nil
	}
	return v, err
}

func sliceRepr(parts [3]interface{}) string {
	r := make([]string, 3)
	for i, p := range parts {
		r[i] = reprOr(p)
	}
	return "slice(" + strings.Join(r, ", ") + ")"
}

// sliceValue is obj[slice(parts...)].
func sliceValue(obj interface{}, parts [3]interface{}, line int) (interface{}, error) {
	switch o := obj.(type) {
	case *undefined:
		return nil, errorf("UndefinedError", line, "%s", o.msg)
	case *markup:
		return nil, errMarkup(line)
	case *dict:
		// dict.__getitem__ looks the slice up as a key.
		if err := checkMarkup(line, parts[0], parts[1], parts[2]); err != nil {
			return nil, err
		}
		return nil, errorf("KeyError", line, "%s", sliceRepr(parts))
	case *builtin:
		// range[...] and dict[...] are a type's __class_getitem__.
		return nil, errorf("unsupported", line, "subscripting %s", o.name)
	case []interface{}, tuple, string, rangeV:
	default:
		return nil, errorf("TypeError", line, "'%s' object is not subscriptable", typeName(obj))
	}
	// PySlice_Unpack reads the step first, and fails on a zero step
	// before it reads the start and the stop.
	var idx [3]*int
	var bigs [3]*big.Int
	for _, i := range [3]int{2, 0, 1} {
		p := parts[i]
		if p == nil {
			continue
		}
		b, ok := toBig(p)
		if !ok {
			if hasMarkup(p) {
				return nil, errMarkup(line)
			}
			return nil, errorf("TypeError", line, "slice indices must be integers or None or have an __index__ method")
		}
		if i == 2 && b.Sign() == 0 {
			return nil, errorf("ValueError", line, "slice step cannot be zero")
		}
		bigs[i] = b
		// Python clamps an index past the size of a C ssize_t; a
		// sequence here is shorter than 2**62.
		const limit = 1 << 62
		n := limit
		switch {
		case b.Cmp(big.NewInt(limit)) > 0:
		case b.Cmp(big.NewInt(-limit)) < 0:
			n = -limit
		default:
			n = int(b.Int64())
		}
		idx[i] = &n
	}
	if r, ok := obj.(rangeV); ok {
		return sliceRange(r, bigs, line)
	}
	items, _ := iterate(obj, line)
	a, b, st, err := sliceIndices(len(items), idx[0], idx[1], idx[2], line)
	if err != nil {
		return nil, err
	}
	var out []interface{}
	for i := a; (st > 0 && i < b) || (st < 0 && i > b); i += st {
		out = append(out, items[i])
	}
	switch obj.(type) {
	case string:
		var sb strings.Builder
		for _, c := range out {
			sb.WriteString(c.(string))
		}
		return sb.String(), nil
	case tuple:
		return tuple(out), nil
	}
	if out == nil {
		out = []interface{}{}
	}
	return out, nil
}

// sliceIndices is slice.indices(n): PySlice_Unpack and
// PySlice_AdjustIndices.
func sliceIndices(n int, start, stop, step *int, line int) (int, int, int, error) {
	st := 1
	if step != nil {
		st = *step
	}
	if st == 0 {
		return 0, 0, 0, errorf("ValueError", line, "slice step cannot be zero")
	}
	adjust := func(p *int, dflt int) int {
		if p == nil {
			return dflt
		}
		v := *p
		if v < 0 {
			v += n
			if v < 0 {
				if st < 0 {
					return -1
				}
				return 0
			}
		} else if v >= n {
			if st < 0 {
				return n - 1
			}
			return n
		}
		return v
	}
	if st > 0 {
		return adjust(start, 0), adjust(stop, n), st, nil
	}
	return adjust(start, n-1), adjust(stop, -1), st, nil
}

// pythonAttrs are the Python attributes of the types results hold. Jinja2
// looks an attribute up on the object before it looks for an item, so a
// dict key named like one of these gives the method, not the value.
var pythonAttrs = map[string]map[string]bool{
	"dict":  setOf("clear copy fromkeys get items keys pop popitem setdefault update values"),
	"list":  setOf("append clear copy count extend index insert pop remove reverse sort"),
	"tuple": setOf("count index"),
	"str": setOf("capitalize casefold center count encode endswith expandtabs find format format_map index isalnum isalpha isascii " +
		"isdecimal isdigit isidentifier islower isnumeric isprintable isspace istitle isupper join ljust lower lstrip maketrans " +
		"partition removeprefix removesuffix replace rfind rindex rjust rpartition rsplit rstrip split splitlines startswith strip " +
		"swapcase title translate upper zfill"),
	"int":   setOf("as_integer_ratio bit_count bit_length conjugate denominator from_bytes imag is_integer numerator real to_bytes"),
	"bool":  setOf("as_integer_ratio bit_count bit_length conjugate denominator from_bytes imag is_integer numerator real to_bytes"),
	"float": setOf("as_integer_ratio conjugate fromhex hex imag is_integer real"),
	"range": setOf("count index start step stop"),
}

func setOf(names string) map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(names) {
		m[n] = true
	}
	return m
}

// portedMethods are the Python attributes gottp runs: str, int and float
// through package pymethod, the others here.
var portedMethods = map[string]map[string]bool{
	"dict":  setOf("copy get items keys values"),
	"list":  setOf("copy count index"),
	"tuple": setOf("count index"),
	"range": setOf("start step stop"),
	"str":   setOf(strings.Join(pymethod.Names("str"), " ")),
	"int":   setOf(strings.Join(pymethod.Names("int"), " ")),
	"bool":  setOf(strings.Join(pymethod.Names("int"), " ")),
	"float": setOf(strings.Join(pymethod.Names("float"), " ")),
}

// dataAttrs are the data attributes (not methods) among them.
var dataAttrs = setOf("real imag numerator denominator start stop step")

// getattr is Jinja2's environment.getattr: the Python attribute, else the
// item, else undefined.
func getattr(obj interface{}, attr string, line int) (interface{}, error) {
	if strings.HasPrefix(attr, "__") {
		// Every object has some (an Undefined's __class__ is its
		// class).
		return nil, errorf("unsupported", line, "the Python attribute %s", attr)
	}
	switch o := obj.(type) {
	case *undefined:
		return nil, errorf("UndefinedError", line, "%s", o.msg)
	case *loopV:
		return o.attr(attr, line)
	case *namespace:
		if v, ok := o.attrs[attr]; ok {
			return v, nil
		}
		return undef("%s has no attribute '%s'", objectTypeRepr(obj), attr), nil
	}
	if pythonAttrs[typeName(obj)][attr] {
		return boundAttr(obj, attr, line)
	}
	if m, ok := obj.(*dict); ok {
		if v, ok := m.m[attr]; ok {
			return v, nil
		}
	}
	return undef("%s has no attribute '%s'", objectTypeRepr(obj), attr), nil
}

// boundAttr returns the Python attribute attr of obj: a bound method, or
// the value of a data attribute.
func boundAttr(obj interface{}, attr string, line int) (interface{}, error) {
	t := typeName(obj)
	if !portedMethods[t][attr] {
		return nil, errorf("unsupported", line, "the Python attribute %s.%s", t, attr)
	}
	if r, ok := obj.(rangeV); ok {
		switch attr {
		case "start":
			return r.start, nil
		case "stop":
			return r.stop, nil
		}
		return r.step, nil
	}
	if dataAttrs[attr] {
		return callMethod(obj, attr, nil, nil, line)
	}
	return &method{self: obj, name: attr}, nil
}

// getitem is Jinja2's environment.getitem: obj[key], else the Python
// attribute named key, else undefined.
func getitem(obj interface{}, key interface{}, line int) (interface{}, error) {
	if u, ok := obj.(*undefined); ok {
		return nil, errorf("UndefinedError", line, "%s", u.msg)
	}
	if _, ok := key.(*undefined); ok {
		return nil, errorf("unsupported", line, "an undefined subscript")
	}
	switch o := obj.(type) {
	case *dict:
		if k, ok := key.(string); ok {
			if v, ok := o.m[k]; ok {
				return v, nil
			}
		} else if !isNum(key) && key != nil {
			if _, hashable := key.(tuple); !hashable {
				// unhashable key: TypeError, caught.
				return undef("%s has no element %s", objectTypeRepr(obj), reprOr(key)), nil
			}
		}
	case []interface{}, tuple, string, rangeV:
		items, _ := iterate(o, line)
		if b, ok := toBig(key); ok && b.IsInt64() {
			i := int(b.Int64())
			if i < 0 {
				i += len(items)
			}
			if i >= 0 && i < len(items) {
				return items[i], nil
			}
		}
	case *namespace:
		if k, ok := key.(string); ok {
			if v, ok := o.attrs[k]; ok {
				return v, nil
			}
		}
	case *loopV:
		if k, ok := key.(string); ok {
			return o.attr(k, line)
		}
	}
	if k, ok := key.(string); ok {
		if strings.HasPrefix(k, "__") {
			return nil, errorf("unsupported", line, "the Python attribute %s", k)
		}
		if pythonAttrs[typeName(obj)][k] {
			return boundAttr(obj, k, line)
		}
		return undef("%s has no attribute '%s'", objectTypeRepr(obj), k), nil
	}
	return undef("%s has no element %s", objectTypeRepr(obj), reprOr(key)), nil
}

func reprOr(v interface{}) string {
	s, err := toRepr(v, 0)
	if err != nil {
		return typeName(v)
	}
	return s
}

func callValue(fn interface{}, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
	switch f := fn.(type) {
	case *undefined:
		return nil, errorf("UndefinedError", line, "%s", f.msg)
	case *builtin:
		return f.fn(args, kwargs, line)
	case *method:
		return callMethod(f.self, f.name, args, kwargs, line)
	}
	return nil, errorf("TypeError", line, "'%s' object is not callable", typeName(fn))
}

// callMethod runs Python method name of self.
func callMethod(self interface{}, name string, args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
	t := typeName(self)
	switch t {
	case "dict":
		m := self.(*dict)
		switch name {
		case "items", "keys", "values":
			if len(args)+len(kwargs) > 0 {
				return nil, errorf("TypeError", line, "dict.%s() takes no arguments (%d given)", name, len(args)+len(kwargs))
			}
			v := &view{kind: name}
			for _, k := range m.keys {
				switch name {
				case "items":
					v.items = append(v.items, tuple{k, m.m[k]})
				case "keys":
					v.items = append(v.items, k)
				default:
					v.items = append(v.items, m.m[k])
				}
			}
			return v, nil
		case "get":
			if len(kwargs) > 0 || len(args) < 1 || len(args) > 2 {
				return nil, errorf("TypeError", line, "get expected 1 or 2 arguments")
			}
			k, ok := args[0].(string)
			if ok {
				if v, found := m.m[k]; found {
					return v, nil
				}
			}
			if len(args) == 2 {
				return args[1], nil
			}
			return nil, nil
		case "copy":
			out := newDict(len(m.keys))
			for _, k := range m.keys {
				out.set(k, m.m[k])
			}
			return out, nil
		}
	case "list", "tuple":
		items, _ := iterate(self, line)
		switch name {
		case "copy":
			return append([]interface{}(nil), items...), nil
		case "count":
			if len(args) != 1 || len(kwargs) > 0 {
				return nil, errorf("TypeError", line, "%s.count() takes exactly one argument", t)
			}
			n := 0
			for _, it := range items {
				if equal(it, args[0]) {
					n++
				}
			}
			return n, nil
		case "index":
			if len(args) != 1 || len(kwargs) > 0 {
				return nil, errorf("unsupported", line, "%s.index() with start or stop", t)
			}
			for i, it := range items {
				if equal(it, args[0]) {
					return i, nil
				}
			}
			return nil, errorf("ValueError", line, "%s is not in %s", reprOr(args[0]), t)
		}
	case "str", "int", "bool", "float":
		if err := checkAlloc(self, name, args, line); err != nil {
			return nil, err
		}
		if name == "format" || name == "format_map" {
			for _, a := range args {
				if hasHugeInt(a) {
					return nil, errorf("unsupported", line, "str.%s with an int past %d digits", name, maxStrDigits)
				}
			}
			for _, k := range kwargs {
				if hasHugeInt(k.value) {
					return nil, errorf("unsupported", line, "str.%s with an int past %d digits", name, maxStrDigits)
				}
			}
		}
		pargs := make([]interface{}, len(args))
		for i, a := range args {
			p, err := plain(a, line)
			if err != nil {
				return nil, err
			}
			if _, isTuple := a.(tuple); isTuple {
				return nil, errorf("unsupported", line, "a tuple argument to %s.%s()", t, name)
			}
			pargs[i] = p
		}
		c := &call.Call{Name: name, Args: pargs}
		for _, k := range kwargs {
			p, err := plain(k.value, line)
			if err != nil {
				return nil, err
			}
			c.Kwargs = append(c.Kwargs, call.Kwarg{Key: k.key, Value: p})
		}
		res, found, err := pymethod.Call(self, c)
		if err != nil {
			if pe, ok := err.(*pymethod.Error); ok {
				return nil, errorf(pe.Type, line, "%s", pe.Msg)
			}
			return nil, errorf("TypeError", line, "%v", err)
		}
		if !found {
			return nil, errorf("unsupported", line, "the Python method %s.%s with these arguments", t, name)
		}
		switch name {
		case "partition", "rpartition", "as_integer_ratio":
			if l, ok := res.([]interface{}); ok {
				return tuple(l), nil
			}
		}
		return normalizeValue(res)
	}
	return nil, errorf("unsupported", line, "the Python method %s.%s", t, name)
}

func (l *loopV) attr(name string, line int) (interface{}, error) {
	n := len(l.items)
	switch name {
	case "index":
		return l.i + 1, nil
	case "index0":
		return l.i, nil
	case "revindex":
		return n - l.i, nil
	case "revindex0":
		return n - l.i - 1, nil
	case "first":
		return l.i == 0, nil
	case "last":
		return l.i == n-1, nil
	case "length":
		return n, nil
	case "depth":
		return 1, nil
	case "depth0":
		return 0, nil
	case "previtem":
		if l.i == 0 {
			return undef("there is no previous item"), nil
		}
		return l.items[l.i-1], nil
	case "nextitem":
		if l.i >= n-1 {
			return undef("there is no next item"), nil
		}
		return l.items[l.i+1], nil
	case "cycle":
		i := l.i
		return &builtin{name: "cycle", fn: func(args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
			if len(args) == 0 {
				return nil, errorf("TypeError", line, "no items for cycling given")
			}
			return args[i%len(args)], nil
		}}, nil
	case "changed":
		return nil, errorf("unsupported", line, "loop.changed()")
	}
	return undef("'LoopContext object' has no attribute '%s'", name), nil
}

func rangeFn(args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
	if len(kwargs) > 0 {
		return nil, errorf("TypeError", line, "range() takes no keyword arguments")
	}
	if len(args) > 3 {
		return nil, errorf("TypeError", line, "range expected at most 3 arguments, got %d", len(args))
	}
	var ns []int
	for _, a := range args {
		b, ok := toBig(a)
		if !ok {
			return nil, errorf("TypeError", line, "'%s' object cannot be interpreted as an integer", typeName(a))
		}
		n, ok := rangeInt(b)
		if !ok {
			return nil, errRangeSize(line)
		}
		ns = append(ns, n)
	}
	switch len(ns) {
	case 1:
		return rangeV{0, ns[0], 1}, nil
	case 2:
		return rangeV{ns[0], ns[1], 1}, nil
	case 3:
		if ns[2] == 0 {
			return nil, errorf("ValueError", line, "range() arg 3 must not be zero")
		}
		return rangeV{ns[0], ns[1], ns[2]}, nil
	}
	return nil, errorf("TypeError", line, "range expected at most 3 arguments, got %d", len(ns))
}

func dictFn(args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
	if len(args) > 0 {
		return nil, errorf("unsupported", line, "dict() with positional arguments")
	}
	out := newDict(len(kwargs))
	for _, k := range kwargs {
		out.set(k.key, k.value)
	}
	return out, nil
}

func namespaceFn(args []interface{}, kwargs []kwargValue, line int) (interface{}, error) {
	ns := &namespace{attrs: map[string]interface{}{}}
	for _, a := range args {
		m, ok := a.(*dict)
		if !ok {
			return nil, errorf("unsupported", line, "namespace() with a positional argument that isn't a dict")
		}
		for k, v := range m.m {
			ns.attrs[k] = v
		}
	}
	for _, k := range kwargs {
		ns.attrs[k.key] = k.value
	}
	return ns, nil
}

func unary(op string, v interface{}, line int) (interface{}, error) {
	switch x := v.(type) {
	case float64:
		if op == "-" {
			return -x, nil
		}
		return x, nil
	case bool, int, *big.Int:
		b, _ := toBig(x)
		if op == "-" {
			return bigOrInt(new(big.Int).Neg(b)), nil
		}
		return bigOrInt(b), nil
	case *undefined:
		return nil, errorf("UndefinedError", line, "%s", x.msg)
	}
	return nil, errorf("TypeError", line, "bad operand type for unary %s: '%s'", op, typeName(v))
}

func binop(op string, l, r interface{}, line int) (interface{}, error) {
	if u, ok := l.(*undefined); ok {
		return nil, errorf("UndefinedError", line, "%s", u.msg)
	}
	if s, ok := l.(string); ok && op == "%" {
		// str.__mod__ runs before the Undefined's __rmod__: it fails
		// only where the format reads the value.
		return percentFormat(s, r, line)
	}
	if _, ok := r.(*view); ok {
		return nil, errorf("unsupported", line, "the operator %s on a dict view (a set operation)", op)
	}
	if _, ok := l.(*view); ok {
		return nil, errorf("unsupported", line, "the operator %s on a dict view (a set operation)", op)
	}
	if u, ok := r.(*undefined); ok {
		return nil, errorf("UndefinedError", line, "%s", u.msg)
	}
	if isNum(l) && isNum(r) {
		return numop(op, l, r, line)
	}
	switch op {
	case "+":
		switch x := l.(type) {
		case string:
			if y, ok := r.(string); ok {
				return x + y, nil
			}
		case []interface{}:
			if y, ok := r.([]interface{}); ok {
				return append(append([]interface{}{}, x...), y...), nil
			}
		case tuple:
			if y, ok := r.(tuple); ok {
				return append(append(tuple{}, x...), y...), nil
			}
		}
	case "*":
		for _, p := range [][2]interface{}{{l, r}, {r, l}} {
			if seq, n, ok := seqTimes(p[0], p[1]); ok {
				if size, _ := pyLen(seq, line); n > 0 && size > 0 && n > maxAlloc/size {
					return nil, errorf("MemoryError", line, "a sequence this long (gottp renders at most %d items)", maxAlloc)
				}
				return repeat(seq, n), nil
			}
		}
	case "%":
		if s, ok := l.(string); ok {
			return percentFormat(s, r, line)
		}
	}
	return nil, errorf("TypeError", line, "unsupported operand type(s) for %s: '%s' and '%s'", op, typeName(l), typeName(r))
}

// maxAlloc caps the length of a string or list a method, a format width or
// * makes: Python allocates it or raises MemoryError, gottp raises
// MemoryError past it rather than hang.
const maxAlloc = 1 << 26

// checkAlloc fails a str method that would pad to more than maxAlloc
// characters: center, ljust, rjust and zfill with such a width, expandtabs
// with such a tab size, and format with such a width or precision.
func checkAlloc(self interface{}, name string, args []interface{}, line int) error {
	str, ok := self.(string)
	if !ok {
		return nil
	}
	tooBig := func(v interface{}) bool {
		n, ok := toBig(v)
		return ok && n.Cmp(big.NewInt(maxAlloc)) > 0
	}
	switch name {
	case "center", "ljust", "rjust", "zfill", "expandtabs":
		for _, a := range args {
			if tooBig(a) {
				return errorf("MemoryError", line, "a string this long (gottp renders at most %d characters)", maxAlloc)
			}
		}
	case "format", "format_map":
		// A replacement field whose spec has a 9-digit number.
		depth, digits := 0, 0
		for _, r := range str {
			switch {
			case r == '{':
				depth++
			case r == '}':
				depth--
			case depth > 0 && r >= '0' && r <= '9':
				if digits++; digits >= 9 {
					return errorf("MemoryError", line, "a format width this large (gottp renders at most %d characters)", maxAlloc)
				}
				continue
			}
			digits = 0
		}
	}
	return nil
}

func seqTimes(a, b interface{}) (interface{}, int, bool) {
	switch a.(type) {
	case string, []interface{}, tuple:
		if n, ok := toBig(b); ok && n.IsInt64() {
			return a, int(n.Int64()), true
		}
	}
	return nil, 0, false
}

func repeat(seq interface{}, n int) interface{} {
	if n < 0 {
		n = 0
	}
	switch x := seq.(type) {
	case string:
		return strings.Repeat(x, n)
	case []interface{}:
		var out []interface{}
		for i := 0; i < n; i++ {
			out = append(out, x...)
		}
		if out == nil {
			out = []interface{}{}
		}
		return out
	case tuple:
		var out tuple
		for i := 0; i < n; i++ {
			out = append(out, x...)
		}
		return out
	}
	return seq
}

func numop(op string, l, r interface{}, line int) (interface{}, error) {
	_, lf := l.(float64)
	_, rf := r.(float64)
	if op == "/" && !lf && !rf {
		// int / int: exact, then rounded once.
		x, _ := toBig(l)
		y, _ := toBig(r)
		if y.Sign() == 0 {
			return nil, errorf("ZeroDivisionError", line, "division by zero")
		}
		f, _ := new(big.Rat).SetFrac(x, y).Float64()
		if math.IsInf(f, 0) {
			return nil, errorf("OverflowError", line, "integer division result too large for a float")
		}
		if f == 0 && (x.Sign() < 0) != (y.Sign() < 0) && (x.Sign() != 0 || y.Sign() < 0) {
			// 0 / -2 and an underflow keep the quotient's sign: -0.0.
			f = math.Copysign(0, -1)
		}
		return f, nil
	}
	if lf || rf {
		a, err := toFloatChecked(l, line)
		if err != nil {
			return nil, err
		}
		b, err := toFloatChecked(r, line)
		if err != nil {
			return nil, err
		}
		switch op {
		case "+":
			return a + b, nil
		case "-":
			return a - b, nil
		case "*":
			return a * b, nil
		case "/":
			if b == 0 {
				return nil, errorf("ZeroDivisionError", line, "float division by zero")
			}
			return a / b, nil
		case "//":
			if b == 0 {
				return nil, errorf("ZeroDivisionError", line, "float floor division by zero")
			}
			return pyFloorDiv(a, b), nil
		case "%":
			if b == 0 {
				return nil, errorf("ZeroDivisionError", line, "float modulo")
			}
			return pyFmod(a, b), nil
		case "**":
			if a == 0 && b < 0 {
				return nil, errorf("ZeroDivisionError", line, "0.0 cannot be raised to a negative power")
			}
			if a < 0 && b != math.Trunc(b) {
				return nil, errorf("unsupported", line, "a negative number to a fractional power (a complex result)")
			}
			return floatPow(a, b, line)
		}
	}
	x, _ := toBig(l)
	y, _ := toBig(r)
	switch op {
	case "+":
		return bigOrInt(new(big.Int).Add(x, y)), nil
	case "-":
		return bigOrInt(new(big.Int).Sub(x, y)), nil
	case "*":
		return bigOrInt(new(big.Int).Mul(x, y)), nil
	case "//", "%":
		if y.Sign() == 0 {
			return nil, errorf("ZeroDivisionError", line, "integer division or modulo by zero")
		}
		q, m := new(big.Int), new(big.Int)
		q.DivMod(x, y, m) // Euclidean: m >= 0
		if m.Sign() != 0 && y.Sign() < 0 {
			// Python floors: the remainder has the divisor's sign.
			q.Sub(q, big.NewInt(1))
			m.Add(m, y)
		}
		if op == "//" {
			return bigOrInt(q), nil
		}
		return bigOrInt(m), nil
	case "**":
		if y.Sign() < 0 {
			a, err := toFloatChecked(l, line)
			if err != nil {
				return nil, err
			}
			b, err := toFloatChecked(r, line)
			if err != nil {
				return nil, err
			}
			if a == 0 {
				return nil, errorf("ZeroDivisionError", line, "0.0 cannot be raised to a negative power")
			}
			return floatPow(a, b, line)
		}
		if y.BitLen() > 20 {
			return nil, errorf("unsupported", line, "an exponent this large")
		}
		return bigOrInt(new(big.Int).Exp(x, y, nil)), nil
	}
	return nil, errorf("TypeError", line, "unsupported operand %s", op)
}

// floatPow is a float ** b: OverflowError where the result overflows
// from finite operands, as Python raises.
func floatPow(a, b float64, line int) (interface{}, error) {
	r := math.Pow(a, b)
	if math.IsInf(r, 0) && !math.IsInf(a, 0) && !math.IsInf(b, 0) {
		return nil, errorf("OverflowError", line, "(34, 'Result too large')")
	}
	return r, nil
}

func pyFloorDiv(a, b float64) float64 {
	mod := pyFmod(a, b)
	div := (a - mod) / b
	if div != 0 {
		f := math.Floor(div)
		if div-f > 0.5 {
			f++
		}
		return f
	}
	return math.Copysign(0, a/b)
}

func pyFmod(a, b float64) float64 {
	m := math.Mod(a, b)
	if m != 0 {
		if (b < 0) != (m < 0) {
			m += b
		}
	} else {
		m = math.Copysign(0, b)
	}
	return m
}

func compareOp(op string, l, r interface{}, line int) (bool, error) {
	switch op {
	case "==":
		return equal(l, r), nil
	case "!=":
		return !equal(l, r), nil
	case "in", "notin":
		in, err := contains(r, l, line)
		if err != nil {
			return false, err
		}
		return in == (op == "in"), nil
	}
	_, lv := l.(*view)
	_, rv := r.(*view)
	if lv || rv {
		return false, errorf("unsupported", line, "the operator %s on a dict view (a set comparison)", op)
	}
	c, err := compare(l, r, op, line)
	if err != nil {
		return false, err
	}
	if c == 2 {
		return false, nil
	}
	switch op {
	case "<":
		return c < 0, nil
	case "<=":
		return c <= 0, nil
	case ">":
		return c > 0, nil
	case ">=":
		return c >= 0, nil
	}
	return false, nil
}

// contains is Python's item in container.
func contains(container, item interface{}, line int) (bool, error) {
	switch c := container.(type) {
	case string:
		s, ok := item.(string)
		if !ok {
			if u, isU := item.(*undefined); isU {
				return false, errorf("UndefinedError", line, "%s", u.msg)
			}
			return false, errorf("TypeError", line, "'in <string>' requires string as left operand, not %s", typeName(item))
		}
		return strings.Contains(c, s), nil
	case *dict:
		if k, ok := item.(string); ok {
			_, ok := c.m[k]
			return ok, nil
		}

		if t, ok := unhashable(item); ok {
			return false, errorf("TypeError", line, "unhashable type: '%s'", t)
		}
		return false, nil
	case *undefined:
		return false, nil
	case *view:
		// keys() hashes the item; items() hashes a pair's key only (and
		// a value that isn't a pair isn't in it).
		key := item
		if c.kind == "items" {
			pair, ok := item.(tuple)
			if !ok || len(pair) != 2 {
				return false, nil
			}
			key = pair[0]
		}
		if t, ok := unhashable(key); ok && c.kind != "values" {
			return false, errorf("TypeError", line, "unhashable type: '%s'", t)
		}
	case *loopV, *namespace, *method, *builtin:
		return false, errorf("TypeError", line, "argument of type '%s' is not iterable", typeName(container))
	}
	if g, ok := container.(*gen); ok {
		// in consumes a generator up to the item.
		for {
			it, ok, err := g.Next(line)
			if err != nil || !ok {
				return false, err
			}
			if equal(it, item) {
				return true, nil
			}
		}
	}
	items, err := iterate(container, line)
	if err != nil {
		return false, errorf("TypeError", line, "argument of type '%s' is not iterable", typeName(container))
	}
	for _, it := range items {
		if equal(it, item) {
			return true, nil
		}
	}
	return false, nil
}

// rangeLimit bounds the start, stop and step of gottp's ranges, so that
// their arithmetic can't overflow; Python's ranges take any int.
const rangeLimit = 1 << 60

func rangeInt(b *big.Int) (int, bool) {
	if b.CmpAbs(big.NewInt(rangeLimit)) > 0 {
		return 0, false
	}
	return int(b.Int64()), true
}

func errRangeSize(line int) error {
	return errorf("unsupported", line, "a range with a start, stop or step past 2**60")
}

// sliceRange is r[slice(parts...)], as Python's compute_slice does it with
// _PySlice_GetLongIndices: exact, with no clamping.
func sliceRange(r rangeV, parts [3]*big.Int, line int) (interface{}, error) {
	one := big.NewInt(1)
	length := big.NewInt(int64(r.length()))
	step := one
	if parts[2] != nil {
		step = parts[2]
	}
	lower, upper := big.NewInt(0), new(big.Int).Set(length)
	if step.Sign() < 0 {
		lower = big.NewInt(-1)
		upper = new(big.Int).Add(length, lower)
	}
	bound := func(p *big.Int, dflt *big.Int) *big.Int {
		if p == nil {
			return dflt
		}
		v := new(big.Int).Set(p)
		if v.Sign() < 0 {
			v.Add(v, length)
			if v.Cmp(lower) < 0 {
				v.Set(lower)
			}
		} else if v.Cmp(upper) > 0 {
			v.Set(upper)
		}
		return v
	}
	var start, stop *big.Int
	if step.Sign() < 0 {
		start, stop = bound(parts[0], upper), bound(parts[1], lower)
	} else {
		start, stop = bound(parts[0], lower), bound(parts[1], upper)
	}
	item := func(i *big.Int) *big.Int {
		v := new(big.Int).Mul(i, big.NewInt(int64(r.step)))
		return v.Add(v, big.NewInt(int64(r.start)))
	}
	var out [3]int
	for i, b := range [3]*big.Int{item(start), item(stop), new(big.Int).Mul(step, big.NewInt(int64(r.step)))} {
		n, ok := rangeInt(b)
		if !ok {
			return nil, errRangeSize(line)
		}
		out[i] = n
	}
	return rangeV{out[0], out[1], out[2]}, nil
}
