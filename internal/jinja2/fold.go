package jinja2

import (
	"math"
	"math/big"
)

// Jinja2 folds constant expressions when it compiles a template
// (compiler.py, optimizer.py and the as_const() methods of nodes.py); fold
// ports where and how:
//
//   - A {{ }} whose expression's as_const() succeeds, and whose str() of
//     the value does, is that text (_output_child_to_const).
//   - Otherwise the compiler compiles the expression. It runs the optimizer
//     on the expressions it compiles through @optimizeconst: an operator,
//     a comparison, and, or, not, ~, an attribute, a subscript or a slice,
//     a filter, a test, an if-expression and a call. The optimizer folds
//     each expression of that subtree, bottom-up, to a constant where its
//     as_const() succeeds and the value has a safe repr. A literal ([...],
//     (...), {...}) that the compiler reaches first, as the value of a
//     {% set %}, the test of an {% if %}, the iterable of a {% for %}, or
//     an item of another such literal, is not folded itself: only what is
//     under it, from those kinds.
//   - The compiler writes a constant into the code with repr(), so one
//     that holds inf or nan is a NameError when it runs, and one that
//     holds an int past 4300 digits fails the compile (ValueError).
//
// as_const() differs from the compiled code where it subscripts: with
// environment.getitem, which turns the TypeError or LookupError of a slice
// ({{ (1)[1:] }}, {{ {}[1:] }}) into an Undefined, where the compiled
// obj[a:b] raises; and an if-expression without an else isn't constant
// when its test is false.

// errImpossible is Jinja2's Impossible: as_const() can't fold the node.
var errImpossible = &Error{Kind: "impossible", Msg: "not a constant"}

// raiseExpr is an expression that fails with err when it runs.
type raiseExpr struct{ err *Error }

// passContextFilters take Jinja2's context, so as_const() doesn't run them.
var passContextFilters = setOf("map select reject selectattr rejectattr")

// foldNodes compiles the expressions of a template's nodes as Jinja2's
// compiler does. An error is one Jinja2 raises when it compiles.
func foldNodes(body []node) error {
	return foldBody(body, []map[string]bool{frameNames(body, nil)})
}

// foldBody compiles body, in the frames given (innermost last): the names
// each frame's symbols know (frameNames).
func foldBody(body []node, frames []map[string]bool) error {
	inner := func(names map[string]bool) []map[string]bool {
		return append(append([]map[string]bool(nil), frames...), names)
	}
	for _, n := range body {
		var err error
		switch x := n.(type) {
		case *outputNode:
			x.expr, err = foldOutput(x.expr)
		case *ifNode:
			for i := range x.conds {
				if x.conds[i], err = compileExpr(x.conds[i]); err != nil {
					return err
				}
				if err = foldBody(x.bodies[i], frames); err != nil {
					return err
				}
			}
			err = foldBody(x.orElse, frames)
		case *forNode:
			if x.iter, err = compileExpr(x.iter); err != nil {
				return err
			}
			if x.filter != nil {
				if x.filter, err = compileExpr(x.filter); err != nil {
					return err
				}
			}
			names := addTargetNames(x.target, map[string]bool{})
			if err = foldBody(x.body, inner(frameNames(x.body, names))); err != nil {
				return err
			}
			err = foldBody(x.orElse, inner(frameNames(x.orElse, nil)))
		case *setNode:
			if x.value != nil {
				if x.value, err = compileExpr(x.value); err != nil {
					return err
				}
			}
			if err = foldFilters(x.filters); err != nil {
				return err
			}
			names := frameNames(x.body, nil)
			if x.isBlock && !namesKnown(x.filters, inner(names)) {
				// Jinja2 3.1.6 looks a block set's filter arguments up
				// in the block's frame, whose symbols come from its body
				// and the enclosing frames: a name they don't know fails
				// the compile (AssertionError).
				return &Error{Kind: "AssertionError", Line: x.filters[0].line, Msg: "Tried to resolve a name to a reference that was unknown to the frame"}
			}
			err = foldBody(x.body, inner(names))
		case *filterBlockNode:
			names := frameNames(x.body, nil)
			for _, f := range x.filters {
				for _, p := range operandsOf(f) {
					exprNames(*p, names)
				}
			}
			if err = foldFilters(x.filters); err != nil {
				return err
			}
			err = foldBody(x.body, inner(names))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// frameNames adds to names (a new set where nil) the names Jinja2's
// FrameSymbolVisitor finds in nodes, the symbols of their frame: it reads
// a for loop's iterable but not its body, a block set's target but not its
// body or filters, and a filter block's filters but not its body.
func frameNames(nodes []node, names map[string]bool) map[string]bool {
	if names == nil {
		names = map[string]bool{}
	}
	for _, n := range nodes {
		switch x := n.(type) {
		case *outputNode:
			exprNames(x.expr, names)
		case *ifNode:
			for i := range x.conds {
				exprNames(x.conds[i], names)
				frameNames(x.bodies[i], names)
			}
			frameNames(x.orElse, names)
		case *forNode:
			exprNames(x.iter, names)
		case *setNode:
			if x.value != nil {
				exprNames(x.value, names)
			}
			addTargetNames(x.target, names)
		case *filterBlockNode:
			for _, f := range x.filters {
				for _, p := range operandsOf(f) {
					exprNames(*p, names)
				}
			}
		}
	}
	return names
}

func exprNames(e expr, names map[string]bool) {
	if n, ok := e.(*nameExpr); ok {
		names[n.name] = true
	}
	for _, p := range operandsOf(e) {
		exprNames(*p, names)
	}
}

func addTargetNames(t target, names map[string]bool) map[string]bool {
	if t.name != "" {
		names[t.name] = true
	}
	for _, it := range t.items {
		addTargetNames(it, names)
	}
	return names
}

// namesKnown reports whether every name in the (folded) filters'
// arguments is in one of the frames.
func namesKnown(fs []*filterExpr, frames []map[string]bool) bool {
	used := map[string]bool{}
	for _, f := range fs {
		for _, p := range operandsOf(f) {
			exprNames(*p, used)
		}
	}
	for name := range used {
		known := false
		for _, fr := range frames {
			known = known || fr[name]
		}
		if !known {
			return false
		}
	}
	return true
}

// foldFilters compiles the filters of a block (a filter block or a block
// set). Each is a filter compiled through @optimizeconst with no operand,
// so the optimizer folds its arguments.
func foldFilters(fs []*filterExpr) error {
	for _, f := range fs {
		for _, p := range operandsOf(f) {
			e, err := optimize(*p)
			if err != nil {
				return err
			}
			if *p, err = emitConsts(e); err != nil {
				return err
			}
		}
	}
	return nil
}

// foldOutput is _output_child_to_const for the expression of a {{ }}, and
// compiles the expression where that fails.
func foldOutput(e expr) (expr, error) {
	v, err := asConst(e)
	if err == nil {
		s, serr := toStr(v, 0)
		if serr == nil {
			return &constExpr{s}, nil
		}
		err = serr
	}
	if isUnknown(err) {
		// gottp can't tell whether Jinja2 folds it.
		return &raiseExpr{err.(*Error)}, nil
	}
	return compileExpr(e)
}

// compileExpr is the compiler's visit of an expression outside an
// optimized subtree.
func compileExpr(e expr) (expr, error) {
	if optimizeConst(e) {
		o, err := optimize(e)
		if err != nil {
			return nil, err
		}
		return emitConsts(o)
	}
	for _, p := range operandsOf(e) {
		var err error
		if *p, err = compileExpr(*p); err != nil {
			return nil, err
		}
	}
	if c, ok := e.(*constExpr); ok {
		return emitConst(c)
	}
	return e, nil
}

// optimizeConst reports whether the compiler visits e through
// @optimizeconst.
func optimizeConst(e expr) bool {
	switch e.(type) {
	case *binExpr, *unaryExpr, *notExpr, *andExpr, *orExpr, *concatExpr, *compareExpr,
		*getattrExpr, *getitemExpr, *sliceExpr, *filterExpr, *testExpr, *condExpr, *callExpr:
		return true
	}
	return false
}

// optimize is Jinja2's Optimizer: it folds e's operands, then e, each to a
// constant where as_const() succeeds with a value that has a safe repr. An
// error is one that escapes as_const() (and the compile).
func optimize(e expr) (expr, error) {
	for _, p := range operandsOf(e) {
		var err error
		if *p, err = optimize(*p); err != nil {
			return nil, err
		}
	}
	if _, ok := e.(*constExpr); ok {
		return e, nil
	}
	v, err := asConst(e)
	switch {
	case err == nil:
		if safeRepr(v) {
			return &constExpr{v}, nil
		}
	case isUnknown(err):
		// gottp can't tell whether Jinja2 folds it, or to what.
		return &raiseExpr{err.(*Error)}, nil
	case err != errImpossible:
		return nil, err
	}
	return e, nil
}

// emitConsts is the compiler's visit of an optimized expression: each
// constant in it is written with repr().
func emitConsts(e expr) (expr, error) {
	if c, ok := e.(*constExpr); ok {
		return emitConst(c)
	}
	for _, p := range operandsOf(e) {
		var err error
		if *p, err = emitConsts(*p); err != nil {
			return nil, err
		}
	}
	return e, nil
}

// emitConst is visit_Const, which writes repr(value) (str() for a float)
// into the code: inf and nan are names Python doesn't know, and repr() of
// an int past 4300 digits raises.
func emitConst(c *constExpr) (expr, error) {
	if hasHugeInt(c.v) {
		_, err := toRepr(c.v, 0)
		return nil, err
	}
	if name := nonFiniteName(c.v); name != "" {
		return &raiseExpr{&Error{Kind: "NameError", Msg: "name '" + name + "' is not defined"}}, nil
	}
	return c, nil
}

// nonFiniteName is the first name repr(v) writes for an infinity or a
// NaN, or "".
func nonFiniteName(v interface{}) string {
	switch x := v.(type) {
	case float64:
		switch {
		case math.IsNaN(x):
			return "nan"
		case math.IsInf(x, 0):
			return "inf"
		}
	case []interface{}:
		return firstNonFinite(x)
	case tuple:
		return firstNonFinite(x)
	case *dict:
		for _, k := range x.keys {
			if n := nonFiniteName(x.m[k]); n != "" {
				return n
			}
		}
	}
	return ""
}

func firstNonFinite(items []interface{}) string {
	for _, it := range items {
		if n := nonFiniteName(it); n != "" {
			return n
		}
	}
	return ""
}

func isUnknown(err error) bool {
	e, ok := err.(*Error)
	return ok && e.Kind == "unsupported"
}

// wrapped is the error of an as_const() that catches every exception
// (raise Impossible() from e): gottp's unsupported stays unknown.
func wrapped(err error) error {
	if err == nil || isUnknown(err) {
		return err
	}
	return errImpossible
}

// asConst is e.as_const(): the value, errImpossible, an unsupported error
// where gottp can't tell, or the exception that escapes as_const() (a
// str() in ~ that raises).
func asConst(e expr) (interface{}, error) {
	switch x := e.(type) {
	case *constExpr:
		return x.v, nil
	case *raiseExpr:
		// An operand gottp can't fold (optimize).
		return nil, x.err
	case *listExpr:
		return constItems(x.items)
	case *tupleExpr:
		items, err := constItems(x.items)
		return tuple(items), err
	case *dictExpr:
		// dict(pair.as_const() for pair in items): each key and value,
		// then the insert.
		out := newDict(len(x.keys))
		for i := range x.keys {
			k, err := asConst(x.keys[i])
			if err != nil {
				return nil, err
			}
			v, err := asConst(x.values[i])
			if err != nil {
				return nil, err
			}
			ks, ok := k.(string)
			if !ok {
				return nil, errorf("unsupported", 0, "a dict key of type %s (gottp's dicts have string keys)", typeName(k))
			}
			out.set(ks, v)
		}
		return out, nil
	case *andExpr:
		l, err := asConst(x.left)
		if err != nil || !truthy(l) {
			return l, err
		}
		return asConst(x.right)
	case *orExpr:
		l, err := asConst(x.left)
		if err != nil || truthy(l) {
			return l, err
		}
		return asConst(x.right)
	case *condExpr:
		t, err := asConst(x.test)
		if err != nil {
			return nil, err
		}
		if truthy(t) {
			return asConst(x.then)
		}
		if x.orElse == nil {
			return nil, errImpossible
		}
		return asConst(x.orElse)
	case *concatExpr:
		var s string
		for _, item := range x.items {
			v, err := asConst(item)
			if err != nil {
				return nil, err
			}
			str, err := toStr(v, 0)
			if err != nil {
				return nil, err
			}
			s += str
		}
		return s, nil
	case *compareExpr:
		// The first operand is outside the try; the rest, and the
		// comparisons, inside.
		value, err := asConst(x.first)
		if err != nil {
			return nil, err
		}
		for i, op := range x.ops {
			r, err := asConst(x.rest[i])
			if err != nil {
				return nil, wrapped(err)
			}
			res, err := konstEval(&compareExpr{first: &constExpr{value}, ops: []string{op}, rest: []expr{&constExpr{r}}, line: x.line})
			if err != nil {
				return nil, wrapped(err)
			}
			if !truthy(res) {
				return false, nil
			}
			value = r
		}
		return true, nil
	case *filterExpr:
		if x.arg == nil || passContextFilters[x.name] {
			return nil, errImpossible
		}
		if _, ok := filters[x.name]; !ok && !knownJinjaFilters[x.name] {
			return nil, errImpossible
		}
		return constCall(x, x.arg, x.args, x.kwargs, false)
	case *testExpr:
		if _, ok := tests[x.name]; !ok && !knownJinjaTests[x.name] {
			return nil, errImpossible
		}
		v, err := constCall(x, x.arg, x.args, x.kwargs, false)
		if x.negate {
			// Not(Test): the not catches the test's exceptions.
			return v, wrapped(err)
		}
		return v, err
	case *binExpr, *unaryExpr, *notExpr, *getattrExpr, *getitemExpr, *sliceExpr:
		// The operands and the operation are inside the try.
		return constCall(e, nil, nil, nil, true)
	}
	// A name, a call and the other nodes have no as_const().
	return nil, errImpossible
}

func constItems(items []expr) ([]interface{}, error) {
	out := make([]interface{}, len(items))
	for i, item := range items {
		v, err := asConst(item)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// constCall evaluates e with its operands' constant values: for a filter
// or a test, its arguments, then its operand, outside the try (unless
// allWrapped), then the call, inside.
func constCall(e expr, arg expr, args []expr, kwargs []kwarg, allWrapped bool) (interface{}, error) {
	cp := shallowCopy(e)
	ops := operandsOf(cp)
	if !allWrapped {
		// args_as_const, then node.as_const.
		ops = append(ops[1:], ops[0])
	}
	for _, p := range ops {
		v, err := asConst(*p)
		if err != nil {
			if allWrapped {
				return nil, wrapped(err)
			}
			return nil, err
		}
		*p = &constExpr{v}
	}
	v, err := konstEval(cp)
	return v, wrapped(err)
}

func konstEval(e expr) (interface{}, error) {
	k := &scope{vars: map[string]interface{}{}, konst: true}
	return k.eval(e)
}

// operandsOf returns pointers to e's operand expressions, in the order
// Python evaluates them.
func operandsOf(e expr) []*expr {
	var ps []*expr
	add := func(p *expr) {
		if *p != nil {
			ps = append(ps, p)
		}
	}
	switch x := e.(type) {
	case *listExpr:
		for i := range x.items {
			add(&x.items[i])
		}
	case *tupleExpr:
		for i := range x.items {
			add(&x.items[i])
		}
	case *dictExpr:
		for i := range x.keys {
			add(&x.keys[i])
			add(&x.values[i])
		}
	case *getattrExpr:
		add(&x.obj)
	case *getitemExpr:
		add(&x.obj)
		add(&x.key)
	case *sliceExpr:
		add(&x.obj)
		add(&x.start)
		add(&x.stop)
		add(&x.step)
	case *callExpr:
		add(&x.fn)
		for i := range x.args {
			add(&x.args[i])
		}
		for i := range x.kwargs {
			add(&x.kwargs[i].value)
		}
	case *filterExpr:
		add(&x.arg)
		for i := range x.args {
			add(&x.args[i])
		}
		for i := range x.kwargs {
			add(&x.kwargs[i].value)
		}
	case *testExpr:
		add(&x.arg)
		for i := range x.args {
			add(&x.args[i])
		}
		for i := range x.kwargs {
			add(&x.kwargs[i].value)
		}
	case *binExpr:
		add(&x.left)
		add(&x.right)
	case *unaryExpr:
		add(&x.arg)
	case *compareExpr:
		add(&x.first)
		for i := range x.rest {
			add(&x.rest[i])
		}
	case *andExpr:
		add(&x.left)
		add(&x.right)
	case *orExpr:
		add(&x.left)
		add(&x.right)
	case *notExpr:
		add(&x.arg)
	case *condExpr:
		add(&x.test)
		add(&x.then)
		add(&x.orElse)
	case *concatExpr:
		for i := range x.items {
			add(&x.items[i])
		}
	}
	return ps
}

// shallowCopy copies e's node and the slices of its operands, so that the
// copy's operands can be replaced.
func shallowCopy(e expr) expr {
	exprs := func(s []expr) []expr { return append([]expr(nil), s...) }
	kws := func(s []kwarg) []kwarg { return append([]kwarg(nil), s...) }
	switch x := e.(type) {
	case *getattrExpr:
		c := *x
		return &c
	case *getitemExpr:
		c := *x
		return &c
	case *sliceExpr:
		c := *x
		return &c
	case *filterExpr:
		c := *x
		c.args, c.kwargs = exprs(x.args), kws(x.kwargs)
		return &c
	case *testExpr:
		c := *x
		c.args, c.kwargs = exprs(x.args), kws(x.kwargs)
		return &c
	case *binExpr:
		c := *x
		return &c
	case *unaryExpr:
		c := *x
		return &c
	case *notExpr:
		c := *x
		return &c
	}
	return e
}

// safeRepr is Jinja2's has_safe_repr: the values the optimizer puts in the
// compiled code.
func safeRepr(v interface{}) bool {
	switch x := v.(type) {
	case nil, bool, int, *big.Int, float64, string, *markup, rangeV:
		return true
	case []interface{}:
		for _, it := range x {
			if !safeRepr(it) {
				return false
			}
		}
		return true
	case tuple:
		for _, it := range x {
			if !safeRepr(it) {
				return false
			}
		}
		return true
	case *dict:
		for _, it := range x.m {
			if !safeRepr(it) {
				return false
			}
		}
		return true
	}
	return false
}

// getitemCatches reports whether environment.getitem catches err: an
// AttributeError, TypeError or LookupError.
func getitemCatches(err error) bool {
	e, ok := err.(*Error)
	if !ok {
		return false
	}
	switch e.Kind {
	case "AttributeError", "TypeError", "KeyError", "IndexError":
		return true
	}
	return false
}
