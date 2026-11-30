package macro

import (
	"fmt"
	"sort"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// The walrus operator, NAME := value (#407), with Python 3.12's
// semantics. Starlark has no assignment inside an expression, so it is
// done in two steps:
//
//   - pythonSyntax (walrus, below) checks where each := is, as Python's
//     parser does (a name before it; in parentheses, brackets, a set
//     display, a call's positional argument, a subscript, or an if, elif
//     or while header, never a statement of its own, an assignment's
//     value, a keyword argument or a slice), and rewrites NAME := value
//     as pyWalrusName("NAME", value);
//   - rewriteWalrus, on the parsed block, binds each such name in the
//     function (def or lambda) or module it belongs to (a comprehension's
//     walrus binds in the scope around the comprehension, as in Python)
//     through a box: a one-item list made when the scope starts, holding
//     a deletedName until the name is assigned. Every binding of the name
//     in that scope (=, augmented assignment, a for target, a def, :=)
//     sets the box's item, and every read of it, there or in a function
//     nested in it, reads the box (pyWalrusGetName), which raises
//     Python's NameError or UnboundLocalError while the name has no value.
//     A walrus is then an expression, pyWalrusSetName(box, value), which
//     sets the box and returns the value, so it is exact wherever it is:
//     in short-circuit operands, conditional expressions, comprehensions
//     and while conditions.
//
// rewriteWalrus raises Python's SyntaxErrors (PEP 572): a walrus that
// rebinds a comprehension's iteration variable, or that is in a
// comprehension's iterable. pythonSource refuses a walrus in a generator
// expression whose name is used outside it (gottp computes the generator
// as a list, so the name would end bound to another item's value than in
// Python, where the generator stops when its consumer does; walrusUnread).

// Helpers of the walrus rewrite.
const (
	pyWalrusName    = "__gottp_walrus__"
	pyWalrusNewName = "__gottp_wnew__"
	pyWalrusGetName = "__gottp_wget__"
	pyWalrusSetName = "__gottp_wset__"
	pyWalrusHasName = "__gottp_whas__"
	pyWalrusBox     = "__gottp_w_"
)

// walrusHelpers are the helpers above, for syntaxHelpers.
func walrusHelpers() starlark.StringDict {
	return starlark.StringDict{
		pyWalrusName:    starlark.NewBuiltin(pyWalrusName, pyWalrusUnrewritten),
		pyWalrusNewName: starlark.NewBuiltin(pyWalrusNewName, pyWalrusNew),
		pyWalrusGetName: starlark.NewBuiltin(pyWalrusGetName, pyWalrusGet),
		pyWalrusSetName: starlark.NewBuiltin(pyWalrusSetName, pyWalrusSet),
		pyWalrusHasName: starlark.NewBuiltin(pyWalrusHasName, pyWalrusHas),
	}
}

// pyWalrusUnrewritten is a walrus rewriteWalrus didn't rewrite, which
// never happens.
func pyWalrusUnrewritten(*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return nil, fmt.Errorf("internal error: an assignment expression (:=) was not rewritten")
}

// pyWalrusNew is pyWalrusNewName("n", depth[, value]): the box of the
// name n in a scope depth functions deep, holding value (a parameter's)
// or, without one, no value.
func pyWalrusNew(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 2 && len(args) != 3 {
		return nil, fmt.Errorf("%s: want 2 or 3 arguments", pyWalrusNewName)
	}
	if len(args) == 3 {
		return starlark.NewList([]starlark.Value{args[2]}), nil
	}
	name, _ := starlark.AsString(args[0])
	depth, err := starlark.AsInt32(args[1])
	if err != nil {
		return nil, err
	}
	return starlark.NewList([]starlark.Value{deletedName{name: name, depth: depth}}), nil
}

// walrusBox returns the box argument of a walrus helper.
func walrusBox(args starlark.Tuple, n int, name string) (*starlark.List, error) {
	if len(args) != n {
		return nil, fmt.Errorf("%s: want %d arguments", name, n)
	}
	box, ok := args[0].(*starlark.List)
	if !ok || box.Len() != 1 {
		return nil, fmt.Errorf("%s: not a box", name)
	}
	return box, nil
}

// pyWalrusGet is pyWalrusGetName(box, depth), a read of a boxed name in
// a function depth functions deep: its value, or Python's NameError
// (UnboundLocalError) when it has none.
func pyWalrusGet(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	box, err := walrusBox(args, 2, pyWalrusGetName)
	if err != nil {
		return nil, err
	}
	v := box.Index(0)
	if d, ok := v.(deletedName); ok {
		depth, _ := starlark.AsInt32(args[1])
		return nil, d.errAt(depth)
	}
	return v, nil
}

// pyWalrusSet is pyWalrusSetName(box, value), NAME := value: it sets the
// box and returns value.
func pyWalrusSet(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	box, err := walrusBox(args, 2, pyWalrusSetName)
	if err != nil {
		return nil, err
	}
	if err := box.SetIndex(0, args[1]); err != nil {
		return nil, err
	}
	return args[1], nil
}

// pyWalrusHas reports whether a box holds a value.
func pyWalrusHas(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	box, err := walrusBox(args, 1, pyWalrusHasName)
	if err != nil {
		return nil, err
	}
	_, deleted := box.Index(0).(deletedName)
	return starlark.Bool(!deleted), nil
}

// walrusTarget returns the name of a pyWalrusName call and its value.
func walrusTarget(e syntax.Expr) (string, syntax.Expr, bool) {
	c, ok := e.(*syntax.CallExpr)
	if !ok || len(c.Args) != 2 {
		return "", nil, false
	}
	if id, ok := c.Fn.(*syntax.Ident); !ok || id.Name != pyWalrusName {
		return "", nil, false
	}
	lit, ok := c.Args[0].(*syntax.Literal)
	if !ok || lit.Token != syntax.STRING {
		return "", nil, false
	}
	return lit.Value.(string), c.Args[1], true
}

// hasWalrus reports whether f has a pyWalrusName call.
func hasWalrus(f *syntax.File) bool {
	found := false
	syntax.Walk(f, func(n syntax.Node) bool {
		if found {
			return false
		}
		if e, ok := n.(syntax.Expr); ok {
			if _, _, ok := walrusTarget(e); ok {
				found = true
			}
		}
		return !found
	})
	return found
}

// wScope is a scope of rewriteWalrus: the module, a function (def or
// lambda) or a comprehension.
type wScope struct {
	parent *wScope
	comp   *syntax.Comprehension // for a comprehension's scope
	depth  int                   // functions around the scope's code, itself included
	// locals are a module's or function's names (Python's locals), or a
	// comprehension's iteration variables, with the index of the clause
	// that binds each.
	locals map[string]int
	walrus map[string]bool // names a walrus binds in a module or function
	params map[string]bool // a function's parameters
	// at is, while a comprehension's scope is analysed, the clause being
	// analysed (len(Clauses) for its body).
	at int
}

func (s *wScope) isFunc() bool { return s.comp == nil }

// funcScope returns the module or function a walrus in s binds in.
func (s *wScope) funcScope() *wScope {
	for s.comp != nil {
		s = s.parent
	}
	return s
}

// binder returns the scope whose name a read of name in s is: the
// nearest comprehension or function that binds it, or nil for a
// built-in.
func (s *wScope) binder(name string) *wScope {
	for ; s != nil; s = s.parent {
		if _, ok := s.locals[name]; ok {
			return s
		}
	}
	return nil
}

// walrusRewriter is rewriteWalrus's state.
type walrusRewriter struct {
	scopes map[syntax.Node]*wScope // by *syntax.File, *DefStmt, *LambdaExpr, *Comprehension
	err    error
	// inIterable counts the comprehension iterables the analysis is in.
	inIterable int
}

// rewriteWalrus rewrites f's walrus calls (pythonSyntax's) as described
// above.
func rewriteWalrus(f *syntax.File) error {
	if !hasWalrus(f) {
		return nil
	}
	w := &walrusRewriter{scopes: map[syntax.Node]*wScope{}}
	mod := &wScope{locals: map[string]int{}, walrus: map[string]bool{}}
	w.scopes[f] = mod
	for _, s := range f.Stmts {
		w.bindStmt(s, mod)
	}
	if w.err != nil {
		return w.err
	}
	f.Stmts = w.stmts(f.Stmts, mod)
	if len(mod.walrus) > 0 {
		pos, _ := f.Span()
		var head, tail []syntax.Stmt
		for _, name := range sortedNames(mod.walrus) {
			head = append(head, boxNew(pos, name, mod))
			// The module's name too, when it has a value, for anything
			// that reads the block's globals (a macro made with :=).
			tail = append(tail, &syntax.IfStmt{
				If:   pos,
				Cond: helperAt(pos, pyWalrusHasName, boxIdent(pos, name)),
				True: []syntax.Stmt{&syntax.AssignStmt{OpPos: pos, Op: syntax.EQ, LHS: &syntax.Ident{NamePos: pos, Name: name}, RHS: boxItem(pos, name)}},
			})
		}
		f.Stmts = append(append(head, f.Stmts...), tail...)
	}
	return nil
}

func sortedNames(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// helperAt returns the call of the helper name with args, at pos.
func helperAt(pos syntax.Position, name string, args ...syntax.Expr) *syntax.CallExpr {
	return &syntax.CallExpr{Fn: &syntax.Ident{NamePos: pos, Name: name}, Lparen: pos, Args: args, Rparen: pos}
}

func boxIdent(pos syntax.Position, name string) *syntax.Ident {
	return &syntax.Ident{NamePos: pos, Name: pyWalrusBox + name}
}

// boxItem is box[0], the target that binds a boxed name.
func boxItem(pos syntax.Position, name string) *syntax.IndexExpr {
	zero := &syntax.Literal{Token: syntax.INT, TokenPos: pos, Raw: "0", Value: int64(0)}
	return &syntax.IndexExpr{X: boxIdent(pos, name), Lbrack: pos, Y: zero, Rbrack: pos}
}

func intLit(pos syntax.Position, n int) *syntax.Literal {
	return &syntax.Literal{Token: syntax.INT, TokenPos: pos, Raw: fmt.Sprint(n), Value: int64(n)}
}

func strLit(pos syntax.Position, s string) *syntax.Literal {
	return &syntax.Literal{Token: syntax.STRING, TokenPos: pos, Raw: fmt.Sprintf("%q", s), Value: s}
}

// boxNewCall makes the box of name in scope s.
func boxNewCall(pos syntax.Position, name string, s *wScope) *syntax.CallExpr {
	args := []syntax.Expr{strLit(pos, name), intLit(pos, s.depth)}
	if s.params[name] {
		args = append(args, &syntax.Ident{NamePos: pos, Name: name})
	}
	return helperAt(pos, pyWalrusNewName, args...)
}

// boxNew is the statement that makes the box of name in scope s.
func boxNew(pos syntax.Position, name string, s *wScope) syntax.Stmt {
	return &syntax.AssignStmt{OpPos: pos, Op: syntax.EQ, LHS: boxIdent(pos, name), RHS: boxNewCall(pos, name, s)}
}

func (w *walrusRewriter) fail(pos syntax.Position, msg string) {
	if w.err == nil {
		w.err = syntax.Error{Pos: pos, Msg: msg}
	}
}

// bindTarget records the names an assignment target binds in s.
func bindTarget(e syntax.Expr, s *wScope, clause int) {
	switch x := e.(type) {
	case *syntax.Ident:
		if _, ok := s.locals[x.Name]; !ok {
			s.locals[x.Name] = clause
		}
	case *syntax.TupleExpr:
		for _, it := range x.List {
			bindTarget(it, s, clause)
		}
	case *syntax.ListExpr:
		for _, it := range x.List {
			bindTarget(it, s, clause)
		}
	case *syntax.ParenExpr:
		bindTarget(x.X, s, clause)
	}
}

// paramName returns a parameter's name, or "".
func paramName(p syntax.Expr) string {
	switch x := p.(type) {
	case *syntax.Ident:
		return x.Name
	case *syntax.BinaryExpr:
		if id, ok := x.X.(*syntax.Ident); ok {
			return id.Name
		}
	case *syntax.UnaryExpr:
		if id, ok := x.X.(*syntax.Ident); ok {
			return id.Name
		}
	}
	return ""
}

// newFunc returns the scope of a function with params inside s.
func (w *walrusRewriter) newFunc(n syntax.Node, params []syntax.Expr, s *wScope) *wScope {
	fs := &wScope{parent: s, depth: s.depth + 1, locals: map[string]int{}, walrus: map[string]bool{}, params: map[string]bool{}}
	for _, p := range params {
		if name := paramName(p); name != "" {
			fs.locals[name] = 0
			fs.params[name] = true
		}
		// A default value is the enclosing scope's.
		if b, ok := p.(*syntax.BinaryExpr); ok && b.Op == syntax.EQ {
			w.bindExpr(b.Y, s)
		}
	}
	w.scopes[n] = fs
	return fs
}

// bindStmt analyses s, in scope sc: the names it binds and its walruses.
func (w *walrusRewriter) bindStmt(s syntax.Stmt, sc *wScope) {
	switch s := s.(type) {
	case *syntax.AssignStmt:
		w.bindExpr(s.RHS, sc)
		w.bindExpr(s.LHS, sc) // a subscript's operands
		bindTarget(s.LHS, sc, 0)
	case *syntax.ExprStmt:
		w.bindExpr(s.X, sc)
	case *syntax.ReturnStmt:
		w.bindExpr(s.Result, sc)
	case *syntax.IfStmt:
		w.bindExpr(s.Cond, sc)
		for _, t := range s.True {
			w.bindStmt(t, sc)
		}
		for _, t := range s.False {
			w.bindStmt(t, sc)
		}
	case *syntax.ForStmt:
		w.bindExpr(s.X, sc)
		w.bindExpr(s.Vars, sc)
		bindTarget(s.Vars, sc, 0)
		for _, t := range s.Body {
			w.bindStmt(t, sc)
		}
	case *syntax.WhileStmt:
		w.bindExpr(s.Cond, sc)
		for _, t := range s.Body {
			w.bindStmt(t, sc)
		}
	case *syntax.DefStmt:
		bindTarget(s.Name, sc, 0)
		fs := w.newFunc(s, s.Params, sc)
		for _, t := range s.Body {
			w.bindStmt(t, fs)
		}
	case *syntax.LoadStmt:
		for _, id := range s.To {
			bindTarget(id, sc, 0)
		}
	}
}

// bindExpr analyses e, in scope sc: its walruses, comprehensions and
// lambdas. An assignment target's names are bindTarget's; a bare name
// here binds nothing.
func (w *walrusRewriter) bindExpr(e syntax.Expr, sc *wScope) {
	switch x := e.(type) {
	case nil, *syntax.Ident, *syntax.Literal:
	case *syntax.CallExpr:
		if name, value, ok := walrusTarget(x); ok {
			w.bindExpr(value, sc)
			w.bindWalrus(x, name, sc)
			return
		}
		w.bindExpr(x.Fn, sc)
		for _, a := range x.Args {
			if b, ok := a.(*syntax.BinaryExpr); ok && b.Op == syntax.EQ {
				w.bindExpr(b.Y, sc) // a keyword argument's name is no read
				continue
			}
			w.bindExpr(a, sc)
		}
	case *syntax.BinaryExpr:
		w.bindExpr(x.X, sc)
		w.bindExpr(x.Y, sc)
	case *syntax.UnaryExpr:
		w.bindExpr(x.X, sc)
	case *syntax.DotExpr:
		w.bindExpr(x.X, sc)
	case *syntax.IndexExpr:
		w.bindExpr(x.X, sc)
		w.bindExpr(x.Y, sc)
	case *syntax.SliceExpr:
		w.bindExpr(x.X, sc)
		w.bindExpr(x.Lo, sc)
		w.bindExpr(x.Hi, sc)
		w.bindExpr(x.Step, sc)
	case *syntax.ParenExpr:
		w.bindExpr(x.X, sc)
	case *syntax.CondExpr:
		w.bindExpr(x.Cond, sc)
		w.bindExpr(x.True, sc)
		w.bindExpr(x.False, sc)
	case *syntax.ListExpr:
		for _, it := range x.List {
			w.bindExpr(it, sc)
		}
	case *syntax.TupleExpr:
		for _, it := range x.List {
			w.bindExpr(it, sc)
		}
	case *syntax.DictExpr:
		for _, it := range x.List {
			w.bindExpr(it, sc)
		}
	case *syntax.DictEntry:
		w.bindExpr(x.Key, sc)
		w.bindExpr(x.Value, sc)
	case *syntax.LambdaExpr:
		fs := w.newFunc(x, x.Params, sc)
		w.bindExpr(x.Body, fs)
	case *syntax.Comprehension:
		cs := &wScope{parent: sc, comp: x, depth: sc.depth, locals: map[string]int{}}
		w.scopes[x] = cs
		for i, cl := range x.Clauses {
			if fc, ok := cl.(*syntax.ForClause); ok {
				bindTarget(fc.Vars, cs, i)
			}
		}
		for i, cl := range x.Clauses {
			cs.at = i
			switch cl := cl.(type) {
			case *syntax.ForClause:
				// The first iterable is the enclosing scope's.
				in := cs
				if i == 0 {
					in = sc
				}
				w.inIterable++
				w.bindExpr(cl.X, in)
				w.inIterable--
				w.bindExpr(cl.Vars, cs)
			case *syntax.IfClause:
				w.bindExpr(cl.Cond, cs)
			}
		}
		cs.at = len(x.Clauses)
		w.bindExpr(x.Body, cs)
	}
}

// bindWalrus records the walrus name := ... at c, in scope sc, with
// Python's SyntaxErrors (PEP 572).
func (w *walrusRewriter) bindWalrus(c *syntax.CallExpr, name string, sc *wScope) {
	pos, _ := c.Span()
	if w.inIterable > 0 {
		w.fail(pos, "assignment expression cannot be used in a comprehension iterable expression")
		return
	}
	inner := true
	for s := sc; s.comp != nil; s = s.parent {
		if clause, ok := s.locals[name]; ok {
			if inner && clause > s.at {
				w.fail(pos, fmt.Sprintf("comprehension inner loop cannot rebind assignment expression target '%s'", name))
			} else {
				w.fail(pos, fmt.Sprintf("assignment expression cannot rebind comprehension iteration variable '%s'", name))
			}
			return
		}
		inner = false
	}
	fs := sc.funcScope()
	if _, ok := fs.locals[name]; !ok {
		fs.locals[name] = 0
	}
	fs.walrus[name] = true
}

// boxed returns the scope whose box a read or binding of name in sc
// uses, or nil when name isn't boxed there.
func boxed(name string, sc *wScope) *wScope {
	b := sc.binder(name)
	if b == nil || !b.isFunc() || !b.walrus[name] {
		return nil
	}
	return b
}

// stmts rewrites a statement list of scope sc.
func (w *walrusRewriter) stmts(list []syntax.Stmt, sc *wScope) []syntax.Stmt {
	if len(list) == 0 {
		return list // an IfStmt's Span needs a missing else nil
	}
	out := make([]syntax.Stmt, 0, len(list))
	for _, s := range list {
		out = append(out, w.stmt(s, sc)...)
	}
	return out
}

// stmt rewrites s, in scope sc.
func (w *walrusRewriter) stmt(s syntax.Stmt, sc *wScope) []syntax.Stmt {
	switch s := s.(type) {
	case *syntax.AssignStmt:
		s.RHS = w.expr(s.RHS, sc)
		s.LHS = w.target(s.LHS, sc)
	case *syntax.ExprStmt:
		s.X = w.expr(s.X, sc)
	case *syntax.ReturnStmt:
		if s.Result != nil {
			s.Result = w.expr(s.Result, sc)
		}
	case *syntax.IfStmt:
		s.Cond = w.expr(s.Cond, sc)
		s.True = w.stmts(s.True, sc)
		s.False = w.stmts(s.False, sc)
	case *syntax.ForStmt:
		s.X = w.expr(s.X, sc)
		s.Vars = w.target(s.Vars, sc)
		s.Body = w.stmts(s.Body, sc)
	case *syntax.WhileStmt:
		s.Cond = w.expr(s.Cond, sc)
		s.Body = w.stmts(s.Body, sc)
	case *syntax.DefStmt:
		fs := w.scopes[s]
		w.params(s.Params, sc)
		body := w.stmts(s.Body, fs)
		if len(fs.walrus) > 0 {
			var head []syntax.Stmt
			for _, name := range sortedNames(fs.walrus) {
				head = append(head, boxNew(s.Def, name, fs))
			}
			body = append(head, body...)
		}
		s.Body = body
		if boxed(s.Name.Name, sc) != nil {
			// def n(): ... binds n: its box too.
			set := &syntax.AssignStmt{OpPos: s.Def, Op: syntax.EQ, LHS: boxItem(s.Def, s.Name.Name), RHS: &syntax.Ident{NamePos: s.Def, Name: s.Name.Name}}
			return []syntax.Stmt{s, set}
		}
	}
	return []syntax.Stmt{s}
}

// params rewrites parameters' default values, in the enclosing scope sc.
func (w *walrusRewriter) params(params []syntax.Expr, sc *wScope) {
	for _, p := range params {
		if b, ok := p.(*syntax.BinaryExpr); ok && b.Op == syntax.EQ {
			b.Y = w.expr(b.Y, sc)
		}
	}
}

// target rewrites an assignment target in scope sc: a boxed name becomes
// its box's item; a subscript's operands are reads.
func (w *walrusRewriter) target(e syntax.Expr, sc *wScope) syntax.Expr {
	switch x := e.(type) {
	case *syntax.Ident:
		if boxed(x.Name, sc) != nil {
			return boxItem(x.NamePos, x.Name)
		}
		return x
	case *syntax.TupleExpr:
		for i, it := range x.List {
			x.List[i] = w.target(it, sc)
		}
	case *syntax.ListExpr:
		for i, it := range x.List {
			x.List[i] = w.target(it, sc)
		}
	case *syntax.ParenExpr:
		x.X = w.target(x.X, sc)
	default:
		return w.expr(e, sc)
	}
	return e
}

// expr rewrites e, in scope sc.
func (w *walrusRewriter) expr(e syntax.Expr, sc *wScope) syntax.Expr {
	switch x := e.(type) {
	case nil:
		return nil
	case *syntax.Ident:
		if boxed(x.Name, sc) != nil {
			return helperAt(x.NamePos, pyWalrusGetName, boxIdent(x.NamePos, x.Name), intLit(x.NamePos, sc.depth))
		}
		return x
	case *syntax.CallExpr:
		if name, value, ok := walrusTarget(x); ok {
			pos, _ := x.Span()
			return helperAt(pos, pyWalrusSetName, boxIdent(pos, name), w.expr(value, sc))
		}
		x.Fn = w.expr(x.Fn, sc)
		for i, a := range x.Args {
			if b, ok := a.(*syntax.BinaryExpr); ok && b.Op == syntax.EQ {
				b.Y = w.expr(b.Y, sc)
				continue
			}
			x.Args[i] = w.expr(a, sc)
		}
	case *syntax.BinaryExpr:
		x.X = w.expr(x.X, sc)
		x.Y = w.expr(x.Y, sc)
	case *syntax.UnaryExpr:
		x.X = w.expr(x.X, sc)
	case *syntax.DotExpr:
		x.X = w.expr(x.X, sc)
	case *syntax.IndexExpr:
		x.X = w.expr(x.X, sc)
		x.Y = w.expr(x.Y, sc)
	case *syntax.SliceExpr:
		x.X = w.expr(x.X, sc)
		x.Lo = w.expr(x.Lo, sc)
		x.Hi = w.expr(x.Hi, sc)
		x.Step = w.expr(x.Step, sc)
	case *syntax.ParenExpr:
		x.X = w.expr(x.X, sc)
	case *syntax.CondExpr:
		x.Cond = w.expr(x.Cond, sc)
		x.True = w.expr(x.True, sc)
		x.False = w.expr(x.False, sc)
	case *syntax.ListExpr:
		for i, it := range x.List {
			x.List[i] = w.expr(it, sc)
		}
	case *syntax.TupleExpr:
		for i, it := range x.List {
			x.List[i] = w.expr(it, sc)
		}
	case *syntax.DictExpr:
		for i, it := range x.List {
			x.List[i] = w.expr(it, sc)
		}
	case *syntax.DictEntry:
		x.Key = w.expr(x.Key, sc)
		x.Value = w.expr(x.Value, sc)
	case *syntax.LambdaExpr:
		fs := w.scopes[x]
		w.params(x.Params, sc)
		body := w.expr(x.Body, fs)
		if len(fs.walrus) > 0 {
			// lambda: body, with boxes, is
			// lambda: (lambda box, ...: body)(new box, ...).
			names := sortedNames(fs.walrus)
			inner := &syntax.LambdaExpr{Lambda: x.Lambda, Body: body}
			call := &syntax.CallExpr{Fn: &syntax.ParenExpr{Lparen: x.Lambda, X: inner, Rparen: x.Lambda}, Lparen: x.Lambda, Rparen: x.Lambda}
			for _, name := range names {
				inner.Params = append(inner.Params, boxIdent(x.Lambda, name))
				call.Args = append(call.Args, boxNewCall(x.Lambda, name, fs))
			}
			body = call
		}
		x.Body = body
	case *syntax.Comprehension:
		cs := w.scopes[x]
		for i, cl := range x.Clauses {
			switch cl := cl.(type) {
			case *syntax.ForClause:
				in := cs
				if i == 0 {
					in = sc
				}
				cl.X = w.expr(cl.X, in)
				cl.Vars = w.target(cl.Vars, cs)
			case *syntax.IfClause:
				cl.Cond = w.expr(cl.Cond, cs)
			}
		}
		x.Body = w.expr(x.Body, cs)
	}
	return e
}

// pySyntaxError returns Python's SyntaxError msg at offset at of src.
func pySyntaxError(src string, at int, msg string) error {
	line := strings.Count(src[:at], "\n") + 1
	col := at - strings.LastIndexByte(src[:at], '\n')
	return syntax.Error{Pos: syntax.MakePosition(&macroFileName, int32(line), int32(col)), Msg: msg}
}

// walrusLeftStop reports whether token m, scanning back from a :=, ends
// the expression before it.
func walrusLeftStop(toks []pyToken, m int) bool {
	u := toks[m]
	switch u.kind {
	case tokOpen, tokNewline:
		return true
	case tokOp:
		switch u.text {
		case ",", ";", "=", ":", ":=", "+=", "-=", "*=", "/=", "//=", "%=", "**=", "&=", "|=", "^=", ">>=", "<<=", "@=":
			return true
		case "*", "**":
			return m == 0 || !toks[m-1].endsOperand() // unary: [*x := y]
		}
	case tokName:
		switch u.text {
		case "if", "in":
			// A header's if, or a for's in or a comprehension's if (a for
			// before it at its level), not a comparison's in or a
			// conditional expression's if.
			return m == 0 || toks[m-1].kind == tokNewline || afterFor(toks, m)
		case "elif", "while":
			return m == 0 || toks[m-1].kind == tokNewline
		case "return", "assert", "del", "yield", "for", "import", "from", "with", "as":
			return true
		}
	}
	return false
}

// afterFor reports whether a for is before token m at its level, in its
// brackets or logical line.
func afterFor(toks []pyToken, m int) bool {
	depth := 0
	for k := m - 1; k >= 0; k-- {
		switch t := toks[k]; {
		case t.kind == tokClose:
			depth++
		case t.kind == tokOpen:
			if depth == 0 {
				return false
			}
			depth--
		case t.kind == tokNewline:
			return false
		case depth == 0 && isKw(t, "for"):
			return true
		}
	}
	return false
}

// walrusLeftKind is Python's name for the expression [a, b] before a :=
// that isn't a name ("cannot use assignment expressions with ...").
func walrusLeftKind(toks []pyToken, match []int, a, b int) string {
	if a == b {
		switch t := toks[a]; {
		case t.kind == tokNumber || t.kind == tokString:
			return "literal"
		case t.text == "True" || t.text == "False" || t.text == "None":
			return t.text
		case t.kind == tokName && !pyKeywords[t.text]:
			return "name"
		}
		return "expression"
	}
	if isKw(toks[a], "lambda") {
		return "lambda"
	}
	if primaryStart(toks, match, b) == a {
		switch t := toks[b]; {
		case t.kind == tokName:
			return "attribute"
		case t.text == "]" && match[b] != a:
			return "subscript"
		case t.text == ")" && match[b] != a:
			return "function call"
		case t.text == ")":
			inner := splitTop(toks, match, a+1, b-1)
			if len(inner) == 1 && !hasTopLevel(toks, match, a+1, b-1, ",") {
				return walrusLeftKind(toks, match, inner[0][0], inner[0][1])
			}
			return "tuple"
		case t.text == "]":
			return "list"
		}
	}
	for m := a; m <= b; m++ {
		if toks[m].kind == tokOpen && match[m] >= 0 {
			m = match[m]
			continue
		}
		if isKw(toks[m], "if") {
			return "conditional expression"
		}
	}
	return "expression"
}

// walrus rewrites each NAME := value as pyWalrusName("NAME", value) for
// rewriteWalrus, and fails where Python's parser does: the target isn't a
// name, or the walrus isn't in parentheses, brackets, a set display, a
// call's positional argument, a subscript (not a slice), or an if, elif
// or while header.
func (se *syntaxEdits) walrus(src string, toks []pyToken, match []int) error {
	has := false
	for _, t := range toks {
		if isOpTok(t, ":=") {
			has = true
			break
		}
	}
	if !has {
		return nil
	}
	for k, t := range toks {
		if !isOpTok(t, ":=") {
			continue
		}
		// The expression before the :=, back to what starts it.
		left, stop := k, -1
		for m := k - 1; m >= 0; m-- {
			if toks[m].kind == tokClose && match[m] >= 0 {
				m = match[m]
				left = m
				continue
			}
			if walrusLeftStop(toks, m) {
				stop = m
				break
			}
			left = m
		}
		// lambda: y := 1 is the lambda's.
		if stop >= 0 && isOpTok(toks[stop], ":") {
			for m := stop - 1; m >= 0; m-- {
				if toks[m].kind == tokClose && match[m] >= 0 {
					m = match[m]
					continue
				}
				if isKw(toks[m], "lambda") {
					left, stop = m, -2
					break
				}
				if walrusLeftStop(toks, m) {
					break
				}
			}
		}
		if left == k {
			return pySyntaxError(src, t.start, "invalid syntax")
		}
		if left != k-1 || toks[left].kind != tokName || pyKeywords[toks[left].text] {
			return pySyntaxError(src, toks[left].start, "cannot use assignment expressions with "+walrusLeftKind(toks, match, left, k-1))
		}
		// The value: to the end of its item, header or comprehension
		// element.
		end, lambdas := len(toks), 0
		for m := k + 1; m < len(toks); m++ {
			u := toks[m]
			if u.kind == tokOpen && match[m] >= 0 {
				m = match[m]
				continue
			}
			if isKw(u, "lambda") {
				lambdas++
				continue
			}
			if lambdas > 0 && (isOpTok(u, ",") || isOpTok(u, "=") || isOpTok(u, "*") || isOpTok(u, "**")) {
				continue // a lambda's parameters
			}
			if isOpTok(u, ":") && lambdas > 0 {
				lambdas--
				continue
			}
			if u.kind == tokClose || u.kind == tokNewline || isKw(u, "for") || isKw(u, "async") || (u.kind == tokOp && walrusLeftStop(toks, m)) {
				end = m
				break
			}
		}
		if end == k+1 {
			return pySyntaxError(src, t.end, "invalid syntax")
		}
		// Where Python's grammar has a named expression.
		ok := false
		var endTok pyToken
		if end < len(toks) {
			endTok = toks[end]
		}
		switch {
		case stop < 0:
		case isKw(toks[stop], "if") || isKw(toks[stop], "elif") || isKw(toks[stop], "while"):
			ok = isOpTok(endTok, ":")
		case toks[stop].kind == tokOpen || isOpTok(toks[stop], ","):
			o := stop
			if isOpTok(toks[stop], ",") {
				o = -1
				for m := stop - 1; m >= 0; m-- {
					if toks[m].kind == tokClose && match[m] >= 0 {
						m = match[m]
						continue
					}
					if toks[m].kind == tokOpen {
						o = m
						break
					}
					if toks[m].kind == tokNewline {
						break
					}
				}
			}
			if o < 0 {
				break
			}
			if o >= 2 && toks[o].text == "(" && toks[o-1].kind == tokName && isKw(toks[o-2], "def") {
				break // a parameter
			}
			ok = endTok.kind == tokClose || isOpTok(endTok, ",") || isKw(endTok, "for") || isKw(endTok, "async")
		}
		if !ok {
			return pySyntaxError(src, toks[left].start, "invalid syntax")
		}
		name := toks[left].text
		se.pre = append(se.pre, opEdit{at: toks[left].start, del: t.end - toks[left].start, s: pyWalrusName + `("` + name + `", `})
		se.post = append(se.post, opEdit{at: toks[end-1].end, s: ")", closing: true})
	}
	return nil
}
