package macro

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// Python operators Starlark's parser rejects (#364).
//
// pythonOperators rewrites them, after pythonSource, into Starlark that
// parses, and returns marks: the positions of the operators it left for
// rewritePython to finish, which needs the parsed expression:
//
//   - x is y and x is not y become x == y and x != y (the "not" is blanked
//     out, so no column moves), marked markIs and markIsNot;
//   - x **= y becomes x *= y, marked markPowAssign;
//   - x ** y becomes pyPowName(x, y), with Python's precedence: the left
//     operand is the primary before the ** (so -x ** 2 is -(x ** 2)) and
//     the right one a unary expression, itself perhaps a power (so
//     a ** b ** c is a ** (b ** c));
//   - a set display, {a, b}, becomes pySetName([a, b]), and a set
//     comprehension, {x for x in y}, pySetName([x for x in y]).
//
// A ** that isn't a binary operator (f(**kw), def f(**kw)) is left alone,
// as is a dict display, {} included, and {**d}, which Starlark rejects.
func pythonOperators(src string) (string, pyMarks, error) {
	toks := pyTokens(src)
	if len(toks) == 0 {
		return src, nil, nil
	}
	match := matchBrackets(toks)
	se, err := pythonSyntax(src, toks, match)
	if err != nil {
		return "", nil, err
	}
	// pythonSyntax's opening edits go first at an offset, its closing ones
	// last (the sort below is stable).
	edits := append([]opEdit(nil), se.pre...)
	for i, t := range toks {
		switch {
		case t.kind == tokName && t.text == "is":
			if i+1 < len(toks) && toks[i+1].kind == tokName && toks[i+1].text == "not" {
				n := toks[i+1]
				edits = append(edits,
					opEdit{at: t.start, del: 2, s: "!=", mark: markIsNot},
					opEdit{at: n.start, del: 3, s: "   "})
			} else {
				edits = append(edits, opEdit{at: t.start, del: 2, s: "==", mark: markIs})
			}
		case t.kind == tokOp && t.text == "**=":
			edits = append(edits, opEdit{at: t.start, del: 3, s: "*= ", mark: markPowAssign})
		case t.kind == tokOp && t.text == "**":
			if i == 0 || !toks[i-1].endsOperand() || i+1 >= len(toks) {
				continue
			}
			left := primaryStart(toks, match, i-1)
			right := unaryEnd(toks, match, i+1)
			if left < 0 || right < 0 {
				continue // not Python; Starlark reports it
			}
			edits = append(edits,
				opEdit{at: toks[left].start, s: pyPowName + "("},
				opEdit{at: t.start, del: 2, s: ","},
				opEdit{at: toks[right].end, s: ")", closing: true})
		case t.kind == tokOpen && t.text == "{":
			j := match[i]
			if j < 0 || se.sets[i] || !isSetDisplay(toks, match, i, j) {
				continue
			}
			edits = append(edits,
				opEdit{at: t.start, del: 1, s: pySetName + "(["},
				opEdit{at: toks[j].start, del: 1, s: "])"})
		}
	}
	edits = append(edits, se.post...)
	if len(edits) == 0 {
		return src, nil, nil
	}
	// A span a rewrite moves (the targets of a = b = v) must have no other
	// edit in it.
	for _, m := range se.moved {
		for _, e := range edits {
			if e.at > m[0] && e.at < m[1] {
				return "", nil, unsupported(src, m[0], "a chained assignment (a = b = v) whose later targets need rewriting themselves is not supported in gottp's macros; assign the value to a name first, then each target")
			}
		}
	}
	// At one offset, a ")" that closes a call goes before a "pow(" that
	// opens one, and insertions go before a replacement; otherwise the
	// order they were made in.
	sort.SliceStable(edits, func(a, b int) bool {
		ea, eb := edits[a], edits[b]
		if ea.at != eb.at {
			return ea.at < eb.at
		}
		if ea.closing != eb.closing {
			return ea.closing
		}
		return ea.del == 0 && eb.del != 0
	})
	var b strings.Builder
	b.Grow(len(src) + 16*len(edits))
	var marks pyMarks
	last := 0
	line, col := int32(1), int32(1) // of b's end
	advance := func(s string) {
		for len(s) > 0 {
			i := strings.IndexByte(s, '\n')
			if i < 0 {
				col += int32(utf8.RuneCountInString(s))
				break
			}
			line++
			col = 1
			s = s[i+1:]
		}
	}
	write := func(s string) {
		b.WriteString(s)
		advance(s)
	}
	for _, e := range edits {
		write(src[last:e.at])
		if e.mark != 0 {
			if marks == nil {
				marks = make(pyMarks)
			}
			marks[[2]int32{line, col}] = e.mark
		}
		write(e.s)
		last = e.at + e.del
	}
	write(src[last:])
	return b.String(), marks, nil
}

// pyMark is what an operator pythonOperators rewrote was.
type pyMark uint8

const (
	markIs pyMark = iota + 1
	markIsNot
	markPowAssign
)

// pyMarks are pythonOperators' marks by the operator's line and column
// (Starlark's, in runes) in the source it returns.
type pyMarks map[[2]int32]pyMark

type opEdit struct {
	at, del int
	s       string
	mark    pyMark
	closing bool
}

type tokKind uint8

const (
	tokName tokKind = iota + 1
	tokNumber
	tokString
	tokOp
	tokOpen
	tokClose
	tokNewline // the end of a logical line
)

type pyToken struct {
	kind       tokKind
	start, end int
	text       string // for names, operators and brackets
}

// endsOperand reports whether t can end an operand: a name that isn't a
// keyword (but None, True and False), a number, a string or a closing
// bracket.
func (t pyToken) endsOperand() bool {
	switch t.kind {
	case tokNumber, tokString, tokClose:
		return true
	case tokName:
		return !pyKeywords[t.text] || t.text == "None" || t.text == "True" || t.text == "False"
	}
	return false
}

// pyOps3 and pyOps2 are Python's three- and two-character operators.
var (
	pyOps3 = map[string]bool{"**=": true, "//=": true, ">>=": true, "<<=": true, "...": true}
	pyOps2 = map[string]bool{
		"**": true, "//": true, "<<": true, ">>": true, "<=": true, ">=": true, "==": true, "!=": true,
		"->": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true, "&=": true, "|=": true,
		"^=": true, "@=": true, ":=": true,
	}
)

// pyTokens returns src's tokens, without comments and line continuations.
// A line break outside brackets that isn't continued with a backslash ends
// a logical line, and is a tokNewline (one for a run of them), so that an
// operand doesn't reach into the next statement: in x = g, then (2) ** 2
// on the next line, the "(2)" is not a call of g.
func pyTokens(src string) []pyToken {
	nop := func(int, string, int) {}
	var toks []pyToken
	depth := 0
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '\\' && i+1 < len(src) && src[i+1] == '\n':
			i += 2
		case c == '\\' && i+2 < len(src) && src[i+1] == '\r' && src[i+2] == '\n':
			i += 3
		case c == '\n':
			if depth == 0 && len(toks) > 0 && toks[len(toks)-1].kind != tokNewline {
				toks = append(toks, pyToken{kind: tokNewline, start: i, end: i + 1})
			}
			i++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\\':
			i++
		case c == '"' || c == '\'':
			end := scanPyString(src, i, i, nop)
			toks = append(toks, pyToken{kind: tokString, start: i, end: end})
			i = end
		case isIdentStart(c):
			j := i
			for j < len(src) && isIdentPart(src[j]) {
				j++
			}
			if j < len(src) && (src[j] == '"' || src[j] == '\'') && isStringPrefix(src[i:j]) {
				end := scanPyString(src, i, j, nop)
				toks = append(toks, pyToken{kind: tokString, start: i, end: end})
				i = end
				continue
			}
			toks = append(toks, pyToken{kind: tokName, start: i, end: j, text: src[i:j]})
			i = j
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9' &&
			(len(toks) == 0 || !toks[len(toks)-1].endsOperand()):
			j := scanPyNumber(src, i)
			toks = append(toks, pyToken{kind: tokNumber, start: i, end: j})
			i = j
		case c == '(' || c == '[' || c == '{':
			toks = append(toks, pyToken{kind: tokOpen, start: i, end: i + 1, text: src[i : i+1]})
			depth++
			i++
		case c == ')' || c == ']' || c == '}':
			if depth > 0 {
				depth--
			}
			toks = append(toks, pyToken{kind: tokClose, start: i, end: i + 1, text: src[i : i+1]})
			i++
		default:
			n := 1
			if i+3 <= len(src) && pyOps3[src[i:i+3]] {
				n = 3
			} else if i+2 <= len(src) && pyOps2[src[i:i+2]] {
				n = 2
			}
			toks = append(toks, pyToken{kind: tokOp, start: i, end: i + n, text: src[i : i+n]})
			i += n
		}
	}
	return toks
}

// scanPyNumber returns the offset after the number literal at i: digits,
// letters (0x1f, 1j), underscores, a point and an exponent's sign (1e-5).
func scanPyNumber(src string, i int) int {
	start := i
	radix := i+1 < len(src) && src[i] == '0' && strings.IndexByte("xXoObB", src[i+1]) >= 0
	for i < len(src) {
		c := src[i]
		switch {
		case isIdentPart(c) || c == '.':
			i++
		case (c == '+' || c == '-') && !radix && i > start && (src[i-1] == 'e' || src[i-1] == 'E'):
			i++
		default:
			return i
		}
	}
	return i
}

// matchBrackets returns, for each bracket token, the index of the one it
// pairs with, and -1 for any other token or an unpaired bracket.
func matchBrackets(toks []pyToken) []int {
	match := make([]int, len(toks))
	var stack []int
	for i, t := range toks {
		match[i] = -1
		switch t.kind {
		case tokOpen:
			stack = append(stack, i)
		case tokClose:
			if n := len(stack); n > 0 {
				match[i], match[stack[n-1]] = stack[n-1], i
				stack = stack[:n-1]
			}
		}
	}
	return match
}

// primaryStart returns the index of the first token of the primary (an
// atom and its trailers: a.b, f(x), x[i]) that ends at token k, or -1.
// It stops at a tokNewline, which is no operand: a bracket that starts a
// logical line is an atom, not a trailer of the line before.
func primaryStart(toks []pyToken, match []int, k int) int {
	for {
		t := toks[k]
		switch t.kind {
		case tokClose:
			if match[k] < 0 {
				return -1
			}
			k = match[k]
			// A call's or subscript's brackets are a trailer of what is
			// before them; a parenthesis, list or dict is an atom.
			if t.text != "}" && k > 0 && toks[k-1].endsOperand() {
				k--
				continue
			}
			return k
		case tokName, tokNumber, tokString:
			if k >= 2 && toks[k-1].kind == tokOp && toks[k-1].text == "." && t.kind == tokName {
				k -= 2
				continue
			}
			return k
		}
		return -1
	}
}

// unaryEnd returns the index of the last token of the unary expression
// (unary +, - and ~ before a primary, which may be raised to a power)
// that starts at token k, or -1. Its trailers stop at a tokNewline.
func unaryEnd(toks []pyToken, match []int, k int) int {
	for k < len(toks) && toks[k].kind == tokOp && (toks[k].text == "-" || toks[k].text == "+" || toks[k].text == "~") {
		k++
	}
	if k >= len(toks) {
		return -1
	}
	switch t := toks[k]; t.kind {
	case tokOpen:
		if k = match[k]; k < 0 {
			return -1
		}
	case tokName:
		if pyKeywords[t.text] && t.text != "None" && t.text != "True" && t.text != "False" {
			return -1
		}
	case tokNumber, tokString:
	default:
		return -1
	}
	for k+1 < len(toks) {
		next := toks[k+1]
		switch {
		case next.kind == tokOpen && (next.text == "(" || next.text == "["):
			if match[k+1] < 0 {
				return -1
			}
			k = match[k+1]
		case next.kind == tokOp && next.text == "." && k+2 < len(toks) && toks[k+2].kind == tokName:
			k += 2
		case next.kind == tokOp && next.text == "**":
			return unaryEnd(toks, match, k+2)
		default:
			return k
		}
	}
	return k
}

// isSetDisplay reports whether the braces at tokens i and j are a set
// display or comprehension: not empty, with no ":" (a dict's) and not
// starting with ** (a dict's unpacking) at their own level.
func isSetDisplay(toks []pyToken, match []int, i, j int) bool {
	if j == i+1 || toks[i+1].kind == tokOp && toks[i+1].text == "**" {
		return false
	}
	for k := i + 1; k < j; k++ {
		switch t := toks[k]; {
		case t.kind == tokOpen:
			if match[k] < 0 {
				return false
			}
			k = match[k]
		case t.kind == tokOp && t.text == ":":
			return false
		case t.kind == tokName && t.text == "lambda":
			return false // its ":" is ambiguous here; leave it to Starlark
		}
	}
	return true
}
