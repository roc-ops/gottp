package macro

import (
	"fmt"
	"sort"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"

	"github.com/roc-ops/gottp/internal/runename"
)

// pythonSource rewrites Python syntax that Starlark's parser rejects into
// the Starlark that means the same thing, so a <macro> block written as
// Python compiles as TTP's exec would run it (#212). It changes only:
//
//   - A generator expression that is a call's argument is wrapped in
//     brackets, making it a list comprehension: f(x for x in y) becomes
//     f([x for x in y]) and f(a, (x for x in y)) becomes
//     f(a, ([x for x in y])) (#228). Every item is computed at once, where
//     Python's generator computes each when it is asked for: any(f(x) for
//     x in y) calls f on every item, where Python stops at the first true
//     one. A generator expression anywhere else, g = (x for x in y), is
//     an error (*UnsupportedSyntaxError): Python's generator can be
//     iterated only once, so list(g) twice, or zip(g, g), would give a
//     different result as a list.
//   - Adjacent string literals, which Python joins ("a" "b" is "ab"), are
//     joined with + inside parentheses: ("a" + "b"), so the joined string
//     is one operand, as in Python ("%s-" "%s" % v formats "%s-%s"). A u
//     prefix is dropped, as Python 3's str needs none (#228).
//   - A \N{name} escape in a str literal is written as the \u or \U escape
//     of the character Unicode names name (case-insensitive, as Python's);
//     a name Unicode doesn't have is left for Starlark to reject, as
//     Python rejects it (#228).
//   - An escape Python doesn't recognise in a non-raw string or bytes
//     literal (\S, \d, \., ...) has its backslash doubled, so the string
//     keeps the backslash as Python's does (Python 3.12 warns but keeps it).
//   - A \xHH or octal escape above 0x7F in a str literal is written as
//     \u00HH: both are that code point in Python, and Starlark accepts only
//     the \u form in a str.
//
// Comments, raw strings, f-strings and valid escapes are left alone. No
// newline is added or removed, so line numbers in Starlark's errors stay
// right; a column after an inserted character on the same line moves right
// by the characters inserted before it.
func pythonSource(src string) (string, error) {
	type insert struct {
		at  int
		s   string
		del int // bytes of src replaced, from at
		// first is set for a generator expression's "[", which goes
		// before any other insertion at its offset: the "(" of a run of
		// string literals that starts the generator's item.
		first bool
	}
	var edits []insert
	type frame struct {
		open     byte
		at       int // offset of the opening bracket
		call     bool
		sawFor   bool
		sawComma bool
		walrus   bool // a := in the brackets, at any depth
		// arg is set for a "(" that starts an argument of a call: the
		// first token after the call's "(", one of its commas or a
		// keyword argument's "=".
		arg bool
	}
	var stack []frame
	add := func(at int, s string, del int) { edits = append(edits, insert{at: at, s: s, del: del}) }
	// prev is the last significant token before the current one: an
	// identifier or keyword, a closing bracket, or "" for anything else.
	prev := ""
	// lastPunct is the last token (not a comment) when it was punctuation
	// (a comma, a bracket, an operator), 0 otherwise.
	var lastPunct byte
	// A run of adjacent string literals: runStart is the offset of the
	// first one (its prefix), runEnd the offset after the last, runLen how
	// many there are; 0 when the last token wasn't a string literal.
	runStart, runEnd, runLen := 0, 0, 0
	endRun := func() {
		if runLen > 1 {
			edits = append(edits, insert{at: runStart, s: "("}, insert{at: runEnd, s: ")"})
		}
		runLen = 0
	}
	str := func(start, end int) {
		if runLen > 0 {
			add(runEnd, " +", 0)
		} else {
			runStart = start
		}
		runEnd = end
		runLen++
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		case c == '\\' && i+1 < len(src) && (src[i+1] == '\n' || src[i+1] == '\r'):
			i += 2 // line continuation outside a string
			continue
		case c == '\n' && len(stack) == 0:
			endRun() // a newline outside brackets ends the statement
			i++
			continue
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			i++
			continue
		case c == '"' || c == '\'':
			end := scanPyString(src, i, i, add)
			str(i, end)
			i = end
			prev = ")" // a string can be called in Python ("".join is a dot)
			lastPunct = 0
			continue
		case isIdentStart(c):
			j := i
			for j < len(src) && isIdentPart(src[j]) {
				j++
			}
			word := src[i:j]
			lastPunct = 0
			if j < len(src) && (src[j] == '"' || src[j] == '\'') && isStringPrefix(word) {
				end := scanPyString(src, i, j, add)
				str(i, end)
				i = end
				prev = ")"
				continue
			}
			endRun()
			if word == "for" && len(stack) > 0 {
				stack[len(stack)-1].sawFor = true
			}
			prev = word
			i = j
			continue
		case c >= '0' && c <= '9':
			endRun()
			// A number, which may be followed by letters (1e5, 0x1f, 1j).
			for i < len(src) && (isIdentPart(src[i]) || src[i] == '.') {
				i++
			}
			prev = ""
			lastPunct = 0
			continue
		case c == '(' || c == '[' || c == '{':
			endRun()
			call := c == '(' && (prev == ")" || (prev != "" && !pyKeywords[prev]))
			n := len(stack)
			arg := c == '(' && !call && n > 0 && stack[n-1].call && (lastPunct == '(' || lastPunct == ',' || lastPunct == '=')
			stack = append(stack, frame{open: c, at: i, call: call, arg: arg})
			prev = ""
		case c == ')' || c == ']' || c == '}':
			endRun()
			if n := len(stack); n > 0 {
				f := stack[n-1]
				stack = stack[:n-1]
				// A for directly in parentheses is a generator expression:
				// a call's only argument or in parentheses of its own.
				// f(x for x in y,) is a SyntaxError in Python too.
				if c == ')' && f.open == '(' && f.sawFor && !f.sawComma && lastPunct != ',' {
					if f.walrus && !walrusUnread(src, f.at, i+1) {
						return "", unsupported(src, f.at, "an assignment expression (:=) in a generator expression is not supported in gottp's macros where its name is used outside the generator: gottp computes the generator as a list, so the name would be left bound to the last item's value, where Python's generator stops when its consumer does (any(), next(), ...); use a list comprehension or a for loop")
					}
					if !f.call && !(f.arg && endsArg(src, i+1)) {
						return "", unsupported(src, f.at, "a generator expression that isn't a call's argument, such as g = (x for x in y), is not supported in gottp's macros: gottp computes it as a list, which, unlike Python's generator, can be iterated more than once; write a list comprehension, [x for x in y], or pass the generator straight to the call that uses it")
					}
					edits = append(edits, insert{at: f.at + 1, s: "[", first: true}, insert{at: i, s: "]"})
				}
			}
			prev = ")"
		case c == ',':
			endRun()
			// A comma before the for is another argument; one after it is
			// in the for's targets or iterable.
			if n := len(stack); n > 0 && !stack[n-1].sawFor {
				stack[n-1].sawComma = true
			}
			prev = ""
		case c == ':' && i+1 < len(src) && src[i+1] == '=':
			endRun()
			for k := range stack {
				stack[k].walrus = true
			}
			prev = ""
		default:
			endRun()
			prev = ""
		}
		lastPunct = c
		i++
	}
	endRun()
	if len(edits) == 0 {
		return src, nil
	}
	// At one offset, insertions go before a replacement (a string's
	// prefix), a generator expression's "[" first, and the others in the
	// order they were made.
	sort.SliceStable(edits, func(a, b int) bool {
		ea, eb := edits[a], edits[b]
		if ea.at != eb.at {
			return ea.at < eb.at
		}
		if (ea.del == 0) != (eb.del == 0) {
			return ea.del == 0
		}
		return ea.first && !eb.first
	})
	var b strings.Builder
	b.Grow(len(src) + len(edits))
	last := 0
	for _, e := range edits {
		b.WriteString(src[last:e.at])
		b.WriteString(e.s)
		last = e.at + e.del
	}
	b.WriteString(src[last:])
	return b.String(), nil
}

// UnsupportedSyntaxError is the error of a macro block that uses Python
// syntax gottp's macros don't support, where Python TTP runs it: gottp
// refuses the block rather than run it differently.
type UnsupportedSyntaxError struct {
	Pos syntax.Position
	Msg string
}

func (e *UnsupportedSyntaxError) Error() string { return fmt.Sprintf("%s: %s", e.Pos, e.Msg) }

// unsupported returns the UnsupportedSyntaxError msg at offset at of src.
func unsupported(src string, at int, msg string) error {
	line := strings.Count(src[:at], "\n") + 1
	col := at - strings.LastIndexByte(src[:at], '\n')
	return &UnsupportedSyntaxError{Pos: syntax.MakePosition(&macroFileName, int32(line), int32(col)), Msg: msg}
}

var macroFileName = "<macro>"

// endsArg reports whether the next token of src from offset i ends a
// call's argument: a comma or the call's ")".
func endsArg(src string, i int) bool {
	for i < len(src) {
		switch c := src[i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			i++
		case c == '\\' && i+1 < len(src) && (src[i+1] == '\n' || src[i+1] == '\r'):
			i += 2
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		default:
			return c == ',' || c == ')'
		}
	}
	return false
}

// scanPyString scans the string literal whose prefix starts at start and
// whose opening quote is at q, records the escape rewrites pythonSource
// makes in it with add, and returns the offset after its closing quote (or the end
// of the line or source, for an unterminated literal, which Starlark then
// reports).
func scanPyString(src string, start, q int, add func(at int, s string, del int)) int {
	prefix := strings.ToLower(src[start:q])
	raw := strings.Contains(prefix, "r")
	isBytes := strings.Contains(prefix, "b")
	fstr := strings.Contains(prefix, "f")
	// Starlark knows only the prefixes r, b and rb, in lower case. Python
	// also takes upper case, br, and u (a plain str in Python 3).
	if !fstr {
		norm := strings.ReplaceAll(prefix, "u", "")
		if norm == "br" {
			norm = "rb"
		}
		if norm != src[start:q] {
			add(start, norm, q-start)
		}
	}
	quote := src[q]
	triple := q+2 < len(src) && src[q+1] == quote && src[q+2] == quote
	i := q + 1
	if triple {
		i = q + 3
	}
	for i < len(src) {
		c := src[i]
		if c == quote {
			if !triple {
				return i + 1
			}
			if i+2 < len(src) && src[i+1] == quote && src[i+2] == quote {
				return i + 3
			}
			i++
			continue
		}
		if c == '\n' && !triple {
			return i
		}
		if c != '\\' {
			i++
			continue
		}
		if i+1 >= len(src) {
			return i + 1
		}
		if raw || fstr {
			i += 2 // a backslash escapes the next character, which stays
			continue
		}
		n := src[i+1]
		switch {
		case n == '\n' || n == '\r' || n == '\\' || n == '\'' || n == '"' ||
			n == 'a' || n == 'b' || n == 'f' || n == 'n' || n == 'r' || n == 't' || n == 'v':
			i += 2
		case n >= '0' && n <= '7':
			j, v := i+1, 0
			for j < len(src) && j < i+4 && src[j] >= '0' && src[j] <= '7' {
				v = v*8 + int(src[j]-'0')
				j++
			}
			if !isBytes && v > 0x7f && v <= 0x1ff {
				add(i, fmt.Sprintf(`\u%04x`, v), j-i)
			}
			i = j
		case n == 'x':
			if !isBytes && i+3 < len(src) && isHex(src[i+2]) && isHex(src[i+3]) && src[i+2] >= '8' {
				add(i+1, "u00", 1)
			}
			i += 2
		case n == 'N' && !isBytes:
			// Python's \N{name}, which Starlark doesn't have.
			if j := strings.IndexByte(src[i:], '}'); i+2 < len(src) && src[i+2] == '{' && j > 0 {
				if r, ok := runename.Lookup(src[i+3 : i+j]); ok {
					esc := fmt.Sprintf(`\u%04x`, r)
					if r > 0xffff {
						esc = fmt.Sprintf(`\U%08x`, r)
					}
					add(i, esc, j+1)
					i += j + 1
					continue
				}
			}
			i += 2
		case (n == 'u' || n == 'U') && !isBytes:
			i += 2 // Python's \u and \U, which Starlark has
		default:
			// Python keeps the backslash of an escape it doesn't know.
			add(i, `\`, 0)
			i += 2
		}
	}
	return i
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isIdentPart(c byte) bool { return isIdentStart(c) || c >= '0' && c <= '9' }

// isStringPrefix reports whether word is a Python string literal prefix.
func isStringPrefix(word string) bool {
	switch strings.ToLower(word) {
	case "r", "u", "b", "f", "br", "rb", "fr", "rf":
		return true
	}
	return false
}

// pyKeywords are Python's keywords: a "(" after one starts a parenthesised
// expression, not a call.
var pyKeywords = map[string]bool{
	"False": true, "None": true, "True": true, "and": true, "as": true, "assert": true,
	"async": true, "await": true, "break": true, "class": true, "continue": true,
	"def": true, "del": true, "elif": true, "else": true, "except": true,
	"finally": true, "for": true, "from": true, "global": true, "if": true,
	"import": true, "in": true, "is": true, "lambda": true, "nonlocal": true,
	"not": true, "or": true, "pass": true, "raise": true, "return": true,
	"try": true, "while": true, "with": true, "yield": true,
}

// pyIterName is the predeclared function wrapForIterables calls on what a
// for loop or comprehension iterates.
const pyIterName = "__gottp_pyiter__"

// stringIterBuiltins are the Starlark built-ins that take an iterable and
// raise "got string, want iterable" for a string, which Python iterates by
// its characters: list("ab") is ["a", "b"]. The value is the index of the
// positional argument that is the iterable, or -1 for all of them. min and
// max take a string only as their sole argument.
var stringIterBuiltins = map[string]int{
	"list": 0, "tuple": 0, "set": 0, "sorted": 0, "reversed": 0, "enumerate": 0,
	"any": 0, "all": 0, "min": 0, "max": 0, "zip": -1,
}

// wrapForIterables makes f iterate a string by its characters wherever
// Python does and Starlark raises "string is not iterable": what a for
// loop or comprehension iterates, the argument of s.join(x), and the
// iterable argument of the stringIterBuiltins (unless the block binds the
// name itself). Each becomes pyIterName(x), which returns any value but a
// string unchanged, so nothing else changes.
func wrapForIterables(f *syntax.File) {
	wrap := func(x syntax.Expr) syntax.Expr {
		start, end := x.Span()
		return &syntax.CallExpr{
			Fn:     &syntax.Ident{NamePos: start, Name: pyIterName},
			Lparen: start,
			Args:   []syntax.Expr{x},
			Rparen: end,
		}
	}
	bound := boundNames(f)
	isPositional := func(x syntax.Expr) bool {
		if b, ok := x.(*syntax.BinaryExpr); ok && b.Op == syntax.EQ {
			return false
		}
		if u, ok := x.(*syntax.UnaryExpr); ok && (u.Op == syntax.STAR || u.Op == syntax.STARSTAR) {
			return false
		}
		return true
	}
	for _, stmt := range f.Stmts {
		syntax.Walk(stmt, func(n syntax.Node) bool {
			switch n := n.(type) {
			case *syntax.ForStmt:
				n.X = wrap(n.X)
			case *syntax.ForClause:
				n.X = wrap(n.X)
			case *syntax.CallExpr:
				switch fn := n.Fn.(type) {
				case *syntax.DotExpr:
					if fn.Name.Name == "join" && len(n.Args) == 1 && isPositional(n.Args[0]) {
						n.Args[0] = wrap(n.Args[0])
					}
				case *syntax.Ident:
					argIndex, ok := stringIterBuiltins[fn.Name]
					if !ok || bound[fn.Name] {
						break
					}
					positional := 0
					for _, a := range n.Args {
						if isPositional(a) {
							positional++
						}
					}
					if (fn.Name == "min" || fn.Name == "max") && (positional != 1 || len(n.Args) != 1) {
						break
					}
					for i, a := range n.Args {
						if isPositional(a) && (argIndex < 0 || i == argIndex) {
							n.Args[i] = wrap(a)
						}
					}
				}
			}
			return true
		})
	}
}

// boundNames returns every name f binds anywhere: functions, parameters,
// assignment, for and comprehension variables, and loads.
func boundNames(f *syntax.File) map[string]bool {
	bound := make(map[string]bool)
	var bind func(x syntax.Expr)
	bind = func(x syntax.Expr) {
		switch x := x.(type) {
		case *syntax.Ident:
			bound[x.Name] = true
		case *syntax.TupleExpr:
			for _, e := range x.List {
				bind(e)
			}
		case *syntax.ListExpr:
			for _, e := range x.List {
				bind(e)
			}
		case *syntax.ParenExpr:
			bind(x.X)
		case *syntax.BinaryExpr: // a parameter with a default
			bind(x.X)
		case *syntax.UnaryExpr: // *args, **kwargs
			if x.X != nil {
				bind(x.X)
			}
		}
	}
	for _, stmt := range f.Stmts {
		syntax.Walk(stmt, func(n syntax.Node) bool {
			switch n := n.(type) {
			case *syntax.DefStmt:
				bound[n.Name.Name] = true
				for _, p := range n.Params {
					bind(p)
				}
			case *syntax.LambdaExpr:
				for _, p := range n.Params {
					bind(p)
				}
			case *syntax.AssignStmt:
				bind(n.LHS)
			case *syntax.ForStmt:
				bind(n.Vars)
			case *syntax.ForClause:
				bind(n.Vars)
			case *syntax.CallExpr:
				if name, _, ok := walrusTarget(n); ok {
					bound[name] = true
				}
			case *syntax.LoadStmt:
				for _, id := range n.To {
					bound[id.Name] = true
				}
			}
			return true
		})
	}
	return bound
}

// pyIter returns a string's characters as a list, and any other value as
// it is, for wrapForIterables.
func pyIter(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 1 {
		return nil, fmt.Errorf("%s: want 1 argument", pyIterName)
	}
	if s, ok := args[0].(starlark.String); ok {
		v, _ := pyIterable(s)
		return v.(starlark.Value), nil
	}
	return args[0], nil
}

// HasFString reports whether src, a macro block's Python source, has an
// f-string: a string literal whose prefix has an f (f"...", rf'...',
// F"""...""") (#232). Text inside other string literals and comments
// doesn't count, nor does an f that isn't a literal's prefix (data["f"]).
func HasFString(src string) bool {
	nop := func(int, string, int) {}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'':
			i = scanPyString(src, i, i, nop)
		case isIdentPart(c):
			j := i
			for j < len(src) && isIdentPart(src[j]) {
				j++
			}
			if word := src[i:j]; j < len(src) && (src[j] == '"' || src[j] == '\'') && isStringPrefix(word) {
				if strings.ContainsAny(word, "fF") {
					return true
				}
				j = scanPyString(src, i, j, nop)
			}
			i = j
		default:
			i++
		}
	}
	return false
}

// walrusUnread reports whether the names the walruses in the generator
// expression src[a:b] bind can't be read after it: no other token of src
// names them (a read, an assignment, a global or nonlocal statement, a
// del), no f-string outside the generator holds them, and the generator
// has no lambda, which could read them later. gottp computes the
// generator as a list, which leaves the names bound to the last item's
// values, where Python's generator stops when its consumer does; inside
// the generator each item reads the values the items before it bound, as
// in Python, so the difference can't be seen.
func walrusUnread(src string, a, b int) bool {
	toks := pyTokens(src)
	names := map[string]bool{}
	for k, t := range toks {
		if t.start < a || t.end > b {
			continue
		}
		if t.kind == tokName && t.text == "lambda" {
			return false
		}
		if isOpTok(t, ":=") {
			if k == 0 || toks[k-1].kind != tokName {
				return false
			}
			names[toks[k-1].text] = true
		}
	}
	if len(names) == 0 {
		return false
	}
	for _, t := range toks {
		if t.start >= a && t.end <= b {
			continue
		}
		switch t.kind {
		case tokName:
			if names[t.text] {
				return false
			}
		case tokString:
			str := src[t.start:t.end]
			prefix := str[:strings.IndexAny(str, `"'`)]
			if strings.ContainsAny(prefix, "fF") {
				for n := range names {
					if strings.Contains(str, n) {
						return false
					}
				}
			}
		}
	}
	return true
}
