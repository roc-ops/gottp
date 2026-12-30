package macro

import (
	"fmt"

	"go.starlark.net/syntax"
)

// rewritePython rewrites the operations of f, a macro block, whose
// Python meaning differs from Starlark's into calls of the helpers in
// pystr.go (#332, #341), which do what Python does and otherwise what
// Starlark does:
//   - x % y, Python's printf-style formatting of a string x;
//   - x.format(...), Python's str.format;
//   - x[i] (unless i is a string literal, a dict key) and x[lo:hi:step],
//     which index and slice a string by characters;
//   - x.find(...), rfind, index, rindex, count, startswith and endswith,
//     whose offsets count characters;
//   - a == b and a != b where a or b is a type built-in (str, int, ...) or
//     a call of type(), and type(x) in ... and not in, so that
//     type("a") == str is True (and type(x) == "dict", for macros written
//     for gottp when type() returned Starlark's name of the type);
//   - x is y and x is not y (marked by pythonOperators, #364): == and !=
//     when either is None, True or False, which are singletons, typeEqual
//     when either is a type (type(x) is str), else Python's identity
//     (pyIs); either a str, bytes or number literal (x is "a", x is 1) is
//     refused (*UnsupportedSyntaxError), as CPython's answer depends on
//     interning and it warns;
//   - x %= y, Python's %, and x **= y (marked), Python's **, as x = x % y
//     and x = x ** y (#367); the target is evaluated twice, so one with a
//     call in it (d[f()] %= 1) is refused (*UnsupportedSyntaxError).
//
// An assignment's target (x[i] = v, x[i] += 1) stays as it is. A name the
// block binds itself (a function or variable called type or str) isn't a
// built-in, so its comparisons stay as they are.
func rewritePython(f *syntax.File, marks pyMarks, mem bool) error {
	rw := &pyRewriter{bound: boundNames(f), marks: marks, deleted: deletedNames(f), mem: mem}
	for _, stmt := range f.Stmts {
		rw.stmt(stmt)
	}
	return rw.err
}

type pyRewriter struct {
	bound map[string]bool
	marks pyMarks
	// deleted are the names a del deletes (#407): each read of one is
	// checked (pyReadName).
	deleted map[string]bool
	depth   int   // the defs and lambdas the rewrite is in
	err     error // the first UnsupportedSyntaxError
	// mem, under the Sandbox option, sends x * y, x *= y, x + y, x += y
	// and the list and string methods memMethods names through helpers
	// that check the parse's memory limit before they make a value
	// (#929).
	mem bool
}

// typeBuiltins are the built-ins type() == compares with.
var typeBuiltins = map[string]bool{
	"str": true, "int": true, "float": true, "bool": true, "list": true,
	"tuple": true, "dict": true, "set": true, "bytes": true,
}

// mark returns what the operator at pos was in Python (pythonOperators).
func (rw *pyRewriter) mark(pos syntax.Position) pyMark {
	if rw.marks == nil {
		return 0
	}
	return rw.marks[[2]int32{pos.Line, pos.Col}]
}

// isSingleton reports whether e is None, True or False.
func isSingleton(e syntax.Expr) bool {
	for {
		p, ok := e.(*syntax.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	id, ok := e.(*syntax.Ident)
	return ok && (id.Name == "None" || id.Name == "True" || id.Name == "False")
}

// valueLiteralKind returns Python's name of the kind of literal e is (a
// str, bytes, int or float literal, perhaps signed or in parentheses), or
// "" for any other expression; None, True and False are not.
func valueLiteralKind(e syntax.Expr) string {
	for {
		switch x := e.(type) {
		case *syntax.ParenExpr:
			e = x.X
			continue
		case *syntax.UnaryExpr:
			if x.X != nil && (x.Op == syntax.MINUS || x.Op == syntax.PLUS || x.Op == syntax.TILDE) {
				e = x.X
				continue
			}
		case *syntax.Literal:
			switch x.Token {
			case syntax.STRING:
				return "str"
			case syntax.BYTES:
				return "bytes"
			case syntax.INT:
				return "int"
			case syntax.FLOAT:
				return "float"
			}
		}
		return ""
	}
}

// cloneRead returns a copy of e, an augmented assignment's target, to read
// it with, or false when evaluating it twice could differ from once: only
// names, literals, and attributes and subscripts of those are safe.
func cloneRead(e syntax.Expr) (syntax.Expr, bool) {
	switch x := e.(type) {
	case *syntax.Ident:
		return &syntax.Ident{NamePos: x.NamePos, Name: x.Name}, true
	case *syntax.Literal:
		c := *x
		return &c, true
	case *syntax.ParenExpr:
		in, ok := cloneRead(x.X)
		return &syntax.ParenExpr{Lparen: x.Lparen, X: in, Rparen: x.Rparen}, ok
	case *syntax.UnaryExpr:
		if x.Op != syntax.MINUS && x.Op != syntax.PLUS || x.X == nil {
			return nil, false
		}
		in, ok := cloneRead(x.X)
		return &syntax.UnaryExpr{OpPos: x.OpPos, Op: x.Op, X: in}, ok
	case *syntax.DotExpr:
		in, ok := cloneRead(x.X)
		return &syntax.DotExpr{X: in, Dot: x.Dot, NamePos: x.NamePos, Name: &syntax.Ident{NamePos: x.Name.NamePos, Name: x.Name.Name}}, ok
	case *syntax.IndexExpr:
		a, ok1 := cloneRead(x.X)
		b, ok2 := cloneRead(x.Y)
		return &syntax.IndexExpr{X: a, Lbrack: x.Lbrack, Y: b, Rbrack: x.Rbrack}, ok1 && ok2
	}
	return nil, false
}

// augmented rewrites s when it is x %= y or a marked x **= y, as
// x = x % y or x = x ** y with the helper, and reports whether it was.
func (rw *pyRewriter) augmented(s *syntax.AssignStmt) bool {
	if setOp, ok := inplaceOps[s.Op]; ok && !isNumberOrNeg(s.RHS) && !isStrLiteral(s.RHS) {
		// s |= t on a set holding a bool (#416); a target with a call in
		// it stays Starlark's.
		read, safe := cloneRead(s.LHS)
		if !safe {
			return false
		}
		rhs := rw.expr(s.RHS)
		read = rw.expr(read)
		s.LHS = rw.target(s.LHS)
		s.Op = syntax.EQ
		op := &syntax.Literal{Token: syntax.STRING, TokenPos: s.OpPos, Raw: `"` + setOp + `"`, Value: setOp}
		s.RHS = helperCall(s.RHS, pyInplaceName, op, read, rhs)
		return true
	}
	var name, op string
	switch {
	case s.Op == syntax.PERCENT_EQ:
		name, op = pyPercentName, "%="
	case s.Op == syntax.STAR_EQ && rw.mark(s.OpPos) == markPowAssign:
		name, op = pyPowName, "**="
	case rw.mem && s.Op == syntax.STAR_EQ:
		// Starlark's x *= y is x = x * y, a new value, for a list too.
		// A target with a call in it stays Starlark's (#929).
		if _, ok := cloneRead(s.LHS); !ok {
			return false
		}
		name, op = pyMemMulName, "*="
	case rw.mem && s.Op == syntax.PLUS_EQ && !isNumberOrNeg(s.RHS):
		// x += y, with a list's += in place, as Starlark's (#929).
		if _, ok := cloneRead(s.LHS); !ok {
			return false
		}
		name, op = pyMemIaddName, "+="
	default:
		return false
	}
	read, ok := cloneRead(s.LHS)
	if !ok {
		if rw.err == nil {
			rw.err = &UnsupportedSyntaxError{Pos: s.OpPos, Msg: "an augmented assignment " + op + " whose target has a call in it, such as d[f()] " + op + " y, is not supported in gottp's macros: gottp evaluates the target twice; assign the key to a variable first"}
		}
		return true
	}
	rhs := rw.expr(s.RHS)
	read = rw.expr(read)
	s.LHS = rw.target(s.LHS)
	s.Op = syntax.EQ
	s.RHS = helperCall(s.RHS, name, read, rhs)
	return true
}

// inplaceOps are the augmented assignments pyInplaceName does, with
// their operator's text (binOps).
var inplaceOps = map[syntax.Token]string{syntax.PIPE_EQ: "|", syntax.AMP_EQ: "&", syntax.CIRCUMFLEX_EQ: "^", syntax.MINUS_EQ: "-"}

// boolNumberOperands reports whether a op b, an ordering or a |, &, ^ or
// -, could meet a bool and a number (or two sets or dicts) and so goes to
// its helper (#416): neither operand is a str literal, and neither is a
// number literal unless the other is True or False. x < 2 and n - 1 stay
// Starlark's, which fails on a bool: rewriting them would slow every
// macro's loops.
func boolNumberOperands(a, b syntax.Expr) bool {
	if isStrLiteral(a) || isStrLiteral(b) {
		return false
	}
	if isNumberOrNeg(a) || isNumberOrNeg(b) {
		return isBoolLiteral(a) || isBoolLiteral(b)
	}
	return true
}

// isBoolLiteral reports whether e is True or False, perhaps in
// parentheses.
func isBoolLiteral(e syntax.Expr) bool {
	for {
		p, ok := e.(*syntax.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	id, ok := e.(*syntax.Ident)
	return ok && (id.Name == "True" || id.Name == "False")
}

// isNumber reports whether e is an int or float literal.
func isNumber(e syntax.Expr) bool {
	lit, ok := e.(*syntax.Literal)
	return ok && (lit.Token == syntax.INT || lit.Token == syntax.FLOAT)
}

// isNumberOrNeg reports whether e is a number literal or a unary minus or
// plus applied to one.
func isNumberOrNeg(e syntax.Expr) bool {
	if u, ok := e.(*syntax.UnaryExpr); ok && (u.Op == syntax.MINUS || u.Op == syntax.PLUS) {
		return isNumber(u.X)
	}
	return isNumber(e)
}

func (rw *pyRewriter) stmts(list []syntax.Stmt) {
	for _, s := range list {
		rw.stmt(s)
	}
}

func (rw *pyRewriter) stmt(s syntax.Stmt) {
	switch s := s.(type) {
	case *syntax.AssignStmt:
		if rw.augmented(s) {
			return
		}
		s.LHS = rw.target(s.LHS)
		s.RHS = rw.expr(s.RHS)
	case *syntax.ExprStmt:
		s.X = rw.expr(s.X)
	case *syntax.ReturnStmt:
		if s.Result != nil {
			s.Result = rw.expr(s.Result)
		}
	case *syntax.IfStmt:
		s.Cond = rw.expr(s.Cond)
		rw.stmts(s.True)
		rw.stmts(s.False)
	case *syntax.ForStmt:
		s.Vars = rw.target(s.Vars)
		s.X = rw.expr(s.X)
		rw.stmts(s.Body)
	case *syntax.WhileStmt:
		s.Cond = rw.expr(s.Cond)
		rw.stmts(s.Body)
	case *syntax.DefStmt:
		rw.params(s.Params)
		rw.depth++
		rw.stmts(s.Body)
		rw.depth--
	}
}

// params rewrites parameters' default values.
func (rw *pyRewriter) params(params []syntax.Expr) {
	for _, p := range params {
		if b, ok := p.(*syntax.BinaryExpr); ok && b.Op == syntax.EQ {
			b.Y = rw.expr(b.Y)
		}
	}
}

// target rewrites what an assignment target evaluates (x and i of x[i])
// but not the target itself.
func (rw *pyRewriter) target(e syntax.Expr) syntax.Expr {
	switch x := e.(type) {
	case *syntax.IndexExpr:
		container, safe := cloneRead(x.X)
		keyed := !isStrLiteral(x.Y)
		x.X = rw.expr(x.X)
		x.Y = rw.expr(x.Y)
		if keyed && safe {
			// d[True] = v sets the key 1 d has (#416).
			x.Y = helperCall(x.Y, pyKeyName, rw.expr(container), x.Y)
		}
	case *syntax.DotExpr:
		x.X = rw.expr(x.X)
	case *syntax.TupleExpr:
		for i, item := range x.List {
			x.List[i] = rw.target(item)
		}
	case *syntax.ListExpr:
		for i, item := range x.List {
			x.List[i] = rw.target(item)
		}
	case *syntax.ParenExpr:
		x.X = rw.target(x.X)
	case *syntax.SliceExpr:
		return rw.expr(e)
	}
	return e
}

// isStrLiteral reports whether e is a str or bytes literal, perhaps in
// parentheses: no bool or int equals it.
func isStrLiteral(e syntax.Expr) bool {
	k := valueLiteralKind(e)
	return k == "str" || k == "bytes"
}

// isKeywordArg reports whether the call argument e is name=value.
func isKeywordArg(e syntax.Expr) bool {
	b, ok := e.(*syntax.BinaryExpr)
	return ok && b.Op == syntax.EQ
}

// boolEqOperands reports whether a == b could differ between Python and
// Starlark: neither is a str literal or None (#416).
func boolEqOperands(a, b syntax.Expr) bool {
	for _, e := range [2]syntax.Expr{a, b} {
		if isStrLiteral(e) {
			return false
		}
		for {
			p, ok := e.(*syntax.ParenExpr)
			if !ok {
				break
			}
			e = p.X
		}
		if id, ok := e.(*syntax.Ident); ok && id.Name == "None" {
			return false
		}
	}
	return true
}

// helperCall returns the call of the helper name with args, at e's position.
func helperCall(e syntax.Expr, name string, args ...syntax.Expr) *syntax.CallExpr {
	start, end := e.Span()
	return &syntax.CallExpr{
		Fn:     &syntax.Ident{NamePos: start, Name: name},
		Lparen: start,
		Args:   args,
		Rparen: end,
	}
}

// isTypeOperand reports whether e is a type built-in or a call of type().
func (rw *pyRewriter) isTypeOperand(e syntax.Expr) bool {
	switch x := e.(type) {
	case *syntax.Ident:
		return typeBuiltins[x.Name] && !rw.bound[x.Name]
	case *syntax.CallExpr:
		return rw.isTypeCall(x)
	case *syntax.ParenExpr:
		return rw.isTypeOperand(x.X)
	}
	return false
}

func (rw *pyRewriter) isTypeCall(c *syntax.CallExpr) bool {
	id, ok := c.Fn.(*syntax.Ident)
	return ok && id.Name == "type" && !rw.bound["type"] && len(c.Args) == 1
}

func (rw *pyRewriter) expr(e syntax.Expr) syntax.Expr {
	switch x := e.(type) {
	case nil:
		return nil
	case *syntax.Ident:
		if rw.deleted[x.Name] {
			// A read of a name a del deletes fails after the del (#407).
			depth := &syntax.Literal{Token: syntax.INT, TokenPos: x.NamePos, Raw: fmt.Sprint(rw.depth), Value: int64(rw.depth)}
			return helperCall(x, pyReadName, x, depth)
		}
		return x
	case *syntax.BinaryExpr:
		// Read the operands before they are rewritten.
		var is pyMark
		if x.Op == syntax.EQL || x.Op == syntax.NEQ {
			is = rw.mark(x.OpPos)
		}
		typeCmp := (x.Op == syntax.EQL || x.Op == syntax.NEQ) && (rw.isTypeOperand(x.X) || rw.isTypeOperand(x.Y))
		typeIn := x.Op == syntax.IN || x.Op == syntax.NOT_IN
		if typeIn {
			c, ok := x.X.(*syntax.CallExpr)
			typeIn = ok && rw.isTypeCall(c)
		}
		// x is "Gi1/0", x is 1001: CPython's answer depends on interning
		// and its small-int cache (int("1001") is 1001 is False) and it
		// warns, so gottp refuses it rather than guess.
		if is != 0 && rw.err == nil {
			for _, op := range [2]syntax.Expr{x.X, x.Y} {
				if kind := valueLiteralKind(op); kind != "" {
					word := "is"
					if is == markIsNot {
						word = "is not"
					}
					art := "a"
					if kind == "int" {
						art = "an"
					}
					rw.err = &UnsupportedSyntaxError{Pos: x.OpPos, Msg: fmt.Sprintf("%q with %s %s literal is not supported in gottp's macros: Python compares identity, which for %s %s depends on the interpreter, and warns; use == to compare values", word, art, kind, art, kind)}
					break
				}
			}
		}
		// x is None, x is True: Starlark's ==, as None, True and False
		// equal only themselves.
		singleton := is != 0 && (isSingleton(x.X) || isSingleton(x.Y))
		x.X = rw.expr(x.X)
		x.Y = rw.expr(x.Y)
		var out syntax.Expr
		switch {
		case typeCmp:
			out = helperCall(x, pyTypeEqName, x.X, x.Y)
			if x.Op == syntax.NEQ {
				out = &syntax.UnaryExpr{OpPos: x.OpPos, Op: syntax.NOT, X: out}
			}
		case singleton:
			return x
		case is != 0:
			out = helperCall(x, pyIsName, x.X, x.Y)
			if is == markIsNot {
				out = &syntax.UnaryExpr{OpPos: x.OpPos, Op: syntax.NOT, X: out}
			}
		case typeIn:
			out = helperCall(x, pyTypeInName, x.X, x.Y)
			if x.Op == syntax.NOT_IN {
				out = &syntax.UnaryExpr{OpPos: x.OpPos, Op: syntax.NOT, X: out}
			}
		case (x.Op == syntax.EQL || x.Op == syntax.NEQ) && boolEqOperands(x.X, x.Y):
			// 1 == True (#416).
			out = helperCall(x, pyEqName, x.X, x.Y)
			if x.Op == syntax.NEQ {
				out = &syntax.UnaryExpr{OpPos: x.OpPos, Op: syntax.NOT, X: out}
			}
		case (x.Op == syntax.IN || x.Op == syntax.NOT_IN) && !isStrLiteral(x.X) && !isStrLiteral(x.Y):
			// True in [1] (#416).
			out = helperCall(x, pyInName, x.X, x.Y)
			if x.Op == syntax.NOT_IN {
				out = &syntax.UnaryExpr{OpPos: x.OpPos, Op: syntax.NOT, X: out}
			}
		case cmpHelperNames[x.Op] != "" && boolNumberOperands(x.X, x.Y):
			// True < b (#416).
			out = helperCall(x, cmpHelperNames[x.Op], x.X, x.Y)
		case binHelperNames[x.Op] != "" && boolNumberOperands(x.X, x.Y):
			// {1} | {True} is {1} (#416).
			out = helperCall(x, binHelperNames[x.Op], x.X, x.Y)
		case rw.mem && x.Op == syntax.STAR && !(isNumberOrNeg(x.X) && isNumberOrNeg(x.Y)):
			// "a" * n, [0] * n: the size is checked first (#929).
			out = helperCall(x, pyMemMulName, x.X, x.Y)
		case rw.mem && x.Op == syntax.PLUS && !isNumberOrNeg(x.X) && !isNumberOrNeg(x.Y):
			// s + s, which doubles a string in one step (#929); n + 1
			// stays Starlark's.
			out = helperCall(x, pyMemAddName, x.X, x.Y)
		case x.Op == syntax.PERCENT && !isNumberOrNeg(x.X):
			// A number literal's remainder (7 % n) stays Starlark's; any
			// other left side may be a format string ("%s" % 1.0 or
			// fmt % 3), and the helper is exact for a number's remainder.
			out = helperCall(x, pyPercentName, x.X, x.Y)
		default:
			return x
		}
		return out
	case *syntax.UnaryExpr:
		if x.X != nil {
			x.X = rw.expr(x.X)
		}
		return x
	case *syntax.CallExpr:
		for i, a := range x.Args {
			x.Args[i] = rw.arg(a)
		}
		if dot, ok := x.Fn.(*syntax.DotExpr); ok {
			recv := rw.expr(dot.X)
			switch name := dot.Name.Name; {
			case name == "get" && len(x.Args) > 0 && !isStrLiteral(x.Args[0]) && !isKeywordArg(x.Args[0]):
				// d.get(True) finds the key 1 (#416).
				return helperCall(x, pyGetName, append([]syntax.Expr{recv}, x.Args...)...)
			case boolMethods[name] && len(x.Args) > 0 && !isStrLiteral(x.Args[0]):
				// d.pop(True) finds the key 1 (#416).
				lit := &syntax.Literal{Token: syntax.STRING, TokenPos: dot.Name.NamePos, Raw: `"` + name + `"`, Value: name}
				return helperCall(x, pyBoolMethName, append([]syntax.Expr{recv, lit}, x.Args...)...)
			case name == "format":
				return helperCall(x, pyFormatName, append([]syntax.Expr{recv}, x.Args...)...)
			case pyStrMethods[name] || rw.mem && memMethods[name]:
				lit := &syntax.Literal{Token: syntax.STRING, TokenPos: dot.Name.NamePos, Raw: `"` + name + `"`, Value: name}
				return helperCall(x, pyStrMethodName, append([]syntax.Expr{recv, lit}, x.Args...)...)
			}
			dot.X = recv
			return x
		}
		x.Fn = rw.expr(x.Fn)
		if id, ok := x.Fn.(*syntax.Ident); ok && (id.Name == pySetName || (id.Name == "dict" || id.Name == "set") && !rw.bound[id.Name]) {
			// set([1, True]) has one item (#416).
			return helperCall(x, pyBoolKeysName, x)
		}
		return x
	case *syntax.DotExpr:
		x.X = rw.expr(x.X)
		if rw.mem && memMethods[x.Name.Name] {
			// j = "".join: the method with its size check (#929).
			lit := &syntax.Literal{Token: syntax.STRING, TokenPos: x.Name.NamePos, Raw: `"` + x.Name.Name + `"`, Value: x.Name.Name}
			return helperCall(x, pyMemAttrName, x.X, lit)
		}
		return x
	case *syntax.IndexExpr:
		x.X = rw.expr(x.X)
		x.Y = rw.expr(x.Y)
		if lit, ok := x.Y.(*syntax.Literal); ok && lit.Token == syntax.STRING {
			return x // a dict key: no string is indexed by a string
		}
		return helperCall(x, pyIndexName, x.X, x.Y)
	case *syntax.SliceExpr:
		none := func(p syntax.Expr) syntax.Expr {
			if p != nil {
				return rw.expr(p)
			}
			return &syntax.Ident{NamePos: x.Lbrack, Name: "None"}
		}
		return helperCall(x, pySliceName, rw.expr(x.X), none(x.Lo), none(x.Hi), none(x.Step))
	case *syntax.ParenExpr:
		x.X = rw.expr(x.X)
		return x
	case *syntax.CondExpr:
		x.Cond = rw.expr(x.Cond)
		x.True = rw.expr(x.True)
		x.False = rw.expr(x.False)
		return x
	case *syntax.ListExpr:
		for i, item := range x.List {
			x.List[i] = rw.expr(item)
		}
		return x
	case *syntax.TupleExpr:
		for i, item := range x.List {
			x.List[i] = rw.expr(item)
		}
		return x
	case *syntax.DictExpr:
		strKeys := true
		seen := map[string]bool{}
		var args []syntax.Expr
		for _, item := range x.List {
			if entry, ok := item.(*syntax.DictEntry); ok {
				if lit, ok := entry.Key.(*syntax.Literal); ok && lit.Token == syntax.STRING {
					// {"a": 1, "a": 2}: Starlark's display fails.
					k := fmt.Sprint(lit.Value)
					strKeys = strKeys && !seen[k]
					seen[k] = true
				} else {
					strKeys = false
				}
				entry.Key = rw.expr(entry.Key)
				entry.Value = rw.expr(entry.Value)
				args = append(args, entry.Key, entry.Value)
			}
		}
		if !strKeys {
			// {1: "a", True: "b", 1.0: "c"} is {1: 'c'}: keys equal in
			// Python are one, the first, with the last value (#416).
			return helperCall(x, pyDictDisplayName, args...)
		}
		return x
	case *syntax.Comprehension:
		x.Body = rw.expr(x.Body)
		for _, cl := range x.Clauses {
			switch cl := cl.(type) {
			case *syntax.ForClause:
				cl.Vars = rw.target(cl.Vars)
				cl.X = rw.expr(cl.X)
			case *syntax.IfClause:
				cl.Cond = rw.expr(cl.Cond)
			}
		}
		if _, isDict := x.Body.(*syntax.DictEntry); isDict {
			return helperCall(x, pyBoolKeysName, x)
		}
		return x
	case *syntax.LambdaExpr:
		rw.params(x.Params)
		rw.depth++
		x.Body = rw.expr(x.Body)
		rw.depth--
		return x
	}
	return e
}

// arg rewrites a call argument: a keyword argument's value, a *args or
// **kwargs operand, or a positional argument.
func (rw *pyRewriter) arg(a syntax.Expr) syntax.Expr {
	switch x := a.(type) {
	case *syntax.BinaryExpr:
		if x.Op == syntax.EQ {
			x.Y = rw.expr(x.Y)
			return x
		}
	case *syntax.UnaryExpr:
		if x.Op == syntax.STAR || x.Op == syntax.STARSTAR {
			x.X = rw.expr(x.X)
			return x
		}
	}
	return rw.expr(a)
}
