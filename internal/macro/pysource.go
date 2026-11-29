package macro

import (
	"fmt"
	"sort"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// pythonSource rewrites Python syntax that Starlark's parser rejects into
// the Starlark that means the same thing, so a <macro> block written as
// Python compiles as TTP's exec would run it (#212). It changes only:
//
//   - A generator expression that is a call's only argument is wrapped in
//     brackets: f(x for x in y) becomes f([x for x in y]). That is the only
//     place Python allows one without its own parentheses.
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
func pythonSource(src string) string {
	type insert struct {
		at  int
		s   string
		del int // bytes of src replaced, from at
	}
	var edits []insert
	type frame struct {
		open     byte
		at       int // offset of the opening bracket
		call     bool
		sawFor   bool
		sawComma bool
	}
	var stack []frame
	add := func(at int, s string, del int) { edits = append(edits, insert{at, s, del}) }
	// prev is the last significant token before the current one: an
	// identifier or keyword, a closing bracket, or "" for anything else.
	prev := ""
	// afterComma is whether the last token (not a comment) was a comma.
	afterComma := false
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
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			i++
			continue
		case c == '"' || c == '\'':
			i = scanPyString(src, i, i, add)
			prev = ")" // a string can be called in Python ("".join is a dot)
			afterComma = false
			continue
		case isIdentStart(c):
			j := i
			for j < len(src) && isIdentPart(src[j]) {
				j++
			}
			word := src[i:j]
			afterComma = false
			if j < len(src) && (src[j] == '"' || src[j] == '\'') && isStringPrefix(word) {
				i = scanPyString(src, i, j, add)
				prev = ")"
				continue
			}
			if word == "for" && len(stack) > 0 {
				stack[len(stack)-1].sawFor = true
			}
			prev = word
			i = j
			continue
		case c >= '0' && c <= '9':
			// A number, which may be followed by letters (1e5, 0x1f, 1j).
			for i < len(src) && (isIdentPart(src[i]) || src[i] == '.') {
				i++
			}
			prev = ""
			afterComma = false
			continue
		case c == '(' || c == '[' || c == '{':
			call := c == '(' && (prev == ")" || (prev != "" && !pyKeywords[prev]))
			stack = append(stack, frame{open: c, at: i, call: call})
			prev = ""
		case c == ')' || c == ']' || c == '}':
			if n := len(stack); n > 0 {
				f := stack[n-1]
				stack = stack[:n-1]
				// f(x for x in y,) is a SyntaxError in Python too.
				if c == ')' && f.open == '(' && f.call && f.sawFor && !f.sawComma && !afterComma {
					edits = append(edits, insert{f.at + 1, "[", 0}, insert{i, "]", 0})
				}
			}
			prev = ")"
		case c == ',':
			// A comma before the for is another argument; one after it is
			// in the for's targets or iterable.
			if n := len(stack); n > 0 && !stack[n-1].sawFor {
				stack[n-1].sawComma = true
			}
			prev = ""
		default:
			prev = ""
		}
		afterComma = c == ','
		i++
	}
	if len(edits) == 0 {
		return src
	}
	sort.SliceStable(edits, func(a, b int) bool { return edits[a].at < edits[b].at })
	var b strings.Builder
	b.Grow(len(src) + len(edits))
	last := 0
	for _, e := range edits {
		b.WriteString(src[last:e.at])
		b.WriteString(e.s)
		last = e.at + e.del
	}
	b.WriteString(src[last:])
	return b.String()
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
		case (n == 'u' || n == 'U' || n == 'N') && !isBytes:
			i += 2 // Python's \u, \U and \N{name}; Starlark has no \N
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
