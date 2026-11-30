package call

// A safe evaluator for the Python expressions TTP's get_attributes
// evaluates in call arguments (#272).
//
// TTP reads a call's options with
//
//	eval("_get_args_kwargs(" + options + ")", _UndefSubst(globals()))
//
// so an argument is any Python expression, and a name that isn't one of
// get_attributes' module globals is its own text (true, false and none in
// any case are True, False and None). gottp evaluates the subset of Python
// 3.12 expressions that templates use, with Python's semantics: literals,
// f-strings, names, list, tuple and dict displays with * and ** unpacking,
// arithmetic, bitwise and boolean operators, comparisons, conditional
// expressions, subscripts and slices, and str methods. Nothing it
// evaluates has a side effect, and its results are bounded in size. An
// expression outside the subset (a lambda, a comprehension, a set, a
// module global such as re, a method of a value that isn't a str) is an
// error that says so, never evaluated another way.

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/variable"
)

// exprErrKind classifies an evaluation failure.
type exprErrKind int

const (
	// errSyntax: Python can't parse the expression (SyntaxError).
	errSyntax exprErrKind = iota
	// errPython: Python evaluates it and raises an exception.
	errPython
	// errUnsupported: valid Python that gottp doesn't evaluate.
	errUnsupported
)

type exprError struct {
	kind exprErrKind
	msg  string
	// wrapped is an error the message wraps (variable.ErrBytesLiteral).
	wrapped error
}

func (e *exprError) Error() string { return e.msg }
func (e *exprError) Unwrap() error { return e.wrapped }

func syntaxErr(format string, a ...interface{}) error {
	return &exprError{kind: errSyntax, msg: "SyntaxError: " + fmt.Sprintf(format, a...)}
}

func pyErr(typ, format string, a ...interface{}) error {
	return &exprError{kind: errPython, msg: typ + ": " + fmt.Sprintf(format, a...)}
}

func unsupportedErr(format string, a ...interface{}) error {
	return &exprError{kind: errUnsupported, msg: fmt.Sprintf(format, a...)}
}

// errSetDisplay is the message for a set display, which gottp doesn't
// evaluate (a set's order is Python's hash order).
const errSetDisplay = "a set display"

// Exception is a Python exception a hook (StrMethod, FormatSpec) raises,
// such as ValueError from str.index.
type Exception struct {
	Type string
	Msg  string
}

func (e *Exception) Error() string { return e.Type + ": " + e.Msg }

// StrMethod runs Python 3.12's str method name on self with the call's
// arguments (c.Args, c.Kwargs, c.IsTuple). found is false when gottp
// doesn't port the method. An error is an *Exception for a Python
// exception. Package pymethod sets it; while it is nil, str methods are
// not evaluated.
var StrMethod func(self string, c *Call) (result interface{}, found bool, err error)

// FormatSpec is Python's format(v, spec) for a str, bool, int (int or
// *big.Int), float or None. An error is an *Exception for a Python
// exception. Package pymethod sets it; while it is nil, f-string format
// specs are not evaluated.
var FormatSpec func(v interface{}, spec string) (string, error)

// Limits that keep an expression's evaluation small: Python computes any
// size, gottp refuses past these.
const (
	maxExprDepth = 100
	// maxSeqLen bounds a str (in bytes), list or tuple an operator makes.
	maxSeqLen = 1 << 20
	// maxIntBits bounds an int an operator makes: about Python's 4300
	// digit limit on converting an int to a str.
	maxIntBits = 14300
	// maxWork bounds the work of one comparison or dict key (workOf).
	maxWork = 1 << 24
	// maxStrDigits is Python's limit on the digits of an int converted
	// to or from a decimal str (sys.get_int_max_str_digits()).
	maxStrDigits = 4300
)

// Internal values: string, bool, nil (None), *big.Int (int), float64,
// pyList, pyTuple and *pyDict. Callers see the call's value forms
// (exportValue).
type (
	pyList  []interface{}
	pyTuple []interface{}
	pyDict  struct {
		keys, vals []interface{}
		index      map[string]int
	}
	// sliceValue is a subscript's slice, lo:hi:step.
	sliceValue struct{ lo, hi, step interface{} }
	// pyEllipsis is Ellipsis (...): operators raise TypeError on it, and
	// it can't be an argument's value.
	pyEllipsis struct{}
)

func newDict() *pyDict { return &pyDict{index: map[string]int{}} }

func (d *pyDict) set(k, v interface{}) error {
	h, err := dictKey(k)
	if err != nil {
		return err
	}
	if i, ok := d.index[h]; ok {
		d.vals[i] = v // the first key is kept, as in Python
		return nil
	}
	d.index[h] = len(d.keys)
	d.keys = append(d.keys, k)
	d.vals = append(d.vals, v)
	return nil
}

func (d *pyDict) get(k interface{}) (interface{}, bool, error) {
	h, err := dictKey(k)
	if err != nil {
		return nil, false, err
	}
	i, ok := d.index[h]
	if !ok {
		return nil, false, nil
	}
	return d.vals[i], true, nil
}

// moduleNames are the globals of TTP's get_attributes module, which a name
// resolves to instead of its own text.
var moduleNames = map[string]bool{
	"_UndefSubst": true, "__builtins__": true, "__cached__": true, "__doc__": true,
	"__file__": true, "__loader__": true, "__name__": true, "__package__": true,
	"__spec__": true, "_get_args_kwargs": true, "get_attributes": true, "log": true,
	"logging": true, "re": true, "sys": true, "traceback": true,
}

// pyKeywords are Python 3.12's hard keywords.
var pyKeywords = map[string]bool{
	"False": true, "None": true, "True": true, "and": true, "as": true, "assert": true,
	"async": true, "await": true, "break": true, "class": true, "continue": true,
	"def": true, "del": true, "elif": true, "else": true, "except": true,
	"finally": true, "for": true, "from": true, "global": true, "if": true,
	"import": true, "in": true, "is": true, "lambda": true, "nonlocal": true,
	"not": true, "or": true, "pass": true, "raise": true, "return": true,
	"try": true, "while": true, "with": true, "yield": true,
}

// strAttrs are the attributes of Python 3.12's str (dir(str)).
var strAttrs = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(`__add__ __class__ __contains__ __delattr__ __dir__ __doc__ __eq__ __format__ __ge__ __getattribute__ __getitem__ __getnewargs__ __getstate__ __gt__ __hash__ __init__ __init_subclass__ __iter__ __le__ __len__ __lt__ __mod__ __mul__ __ne__ __new__ __reduce__ __reduce_ex__ __repr__ __rmod__ __rmul__ __setattr__ __sizeof__ __str__ __subclasshook__ capitalize casefold center count encode endswith expandtabs find format format_map index isalnum isalpha isascii isdecimal isdigit isidentifier islower isnumeric isprintable isspace istitle isupper join ljust lower lstrip maketrans partition removeprefix removesuffix replace rfind rindex rjust rpartition rsplit rstrip split splitlines startswith strip swapcase title translate upper zfill`) {
		m[n] = true
	}
	return m
}()

// ---------------------------------------------------------------- tokens

type tokKind int

const (
	tEOF tokKind = iota
	tName
	tNum
	tStr
	tOp
)

type token struct {
	kind tokKind
	text string
	pos  int
	// prefix and body of a string literal: body is the text between
	// the quotes, undecoded.
	prefix, body string
}

var exprOps3 = []string{"**=", "//=", ">>=", "<<=", "..."}
var exprOps2 = []string{"**", "//", "<<", ">>", "<=", ">=", "==", "!=", "->", ":=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "@="}

const exprOps1 = "+-*/%@&|^~<>()[]{},:.;="

// tokenizeAt tokenizes s, an f-string field's expression nested depth
// f-strings deep when depth > 0.
func tokenizeAt(s string, depth int) ([]token, error) {
	var toks []token
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			i++
		case c == '\\':
			switch {
			case strings.HasPrefix(s[i:], "\\\n"):
				i += 2
			case strings.HasPrefix(s[i:], "\\\r\n"):
				i += 3
			default:
				return nil, syntaxErr("unexpected character after line continuation character")
			}
		case c == '#':
			return nil, syntaxErr("a comment (#) in a call's arguments comments out the call's closing parenthesis")
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
			end, err := scanNumber(s, i)
			if err != nil {
				return nil, err
			}
			toks = append(toks, token{kind: tNum, text: s[i:end], pos: i})
			i = end
		case c == '"' || c == '\'':
			t, end, err := scanString(s, i, "", depth)
			if err != nil {
				return nil, err
			}
			toks = append(toks, t)
			i = end
		case variable.IdentStartAt(s, i):
			end := variable.IdentEnd(s, i)
			word := s[i:end]
			if end < len(s) && (s[end] == '"' || s[end] == '\'') && isPyStringPrefix(word) {
				t, e, err := scanString(s, end, word, depth)
				if err != nil {
					return nil, err
				}
				t.pos = i
				toks = append(toks, t)
				i = e
				continue
			}
			toks = append(toks, token{kind: tName, text: word, pos: i})
			i = end
		case c >= utf8.RuneSelf:
			r, _ := utf8.DecodeRuneInString(s[i:])
			return nil, syntaxErr("invalid character %q (U+%04X)", r, r)
		default:
			op := ""
			for _, o := range exprOps3 {
				if strings.HasPrefix(s[i:], o) {
					op = o
					break
				}
			}
			if op == "" {
				for _, o := range exprOps2 {
					if strings.HasPrefix(s[i:], o) {
						op = o
						break
					}
				}
			}
			if op == "" && strings.IndexByte(exprOps1, c) >= 0 {
				op = s[i : i+1]
			}
			if op == "" {
				return nil, syntaxErr("invalid syntax at %q", s[i:i+1])
			}
			toks = append(toks, token{kind: tOp, text: op, pos: i})
			i += len(op)
		}
	}
	return append(toks, token{kind: tEOF, pos: len(s)}), nil
}

func isPyStringPrefix(p string) bool {
	switch strings.ToLower(p) {
	case "r", "u", "f", "b", "br", "rb", "fr", "rf":
		return true
	}
	return false
}

// maxFStringDepth bounds f-strings nested in f-strings' fields.
const maxFStringDepth = 50

// scanString reads the string literal whose opening quote is at s[i],
// nested depth f-strings deep.
func scanString(s string, i int, prefix string, depth int) (token, int, error) {
	q := s[i : i+1]
	if strings.HasPrefix(s[i:], strings.Repeat(q, 3)) {
		q = strings.Repeat(q, 3)
	}
	j := i + len(q)
	if strings.ContainsAny(prefix, "fF") {
		// Python 3.12 (PEP 701): a field's expression may hold any
		// string, one in the f-string's own quotes too (f'{'a'}').
		if depth >= maxFStringDepth {
			return token{}, 0, unsupportedErr("f-strings nested more than %d deep", maxFStringDepth)
		}
		end, err := scanFStringBody(s, j, q, depth)
		if err != nil {
			return token{}, 0, err
		}
		return token{kind: tStr, text: s[i : end+len(q)], pos: i, prefix: prefix, body: s[i+len(q) : end]}, end + len(q), nil
	}
	for j < len(s) {
		switch {
		case s[j] == '\\':
			j += 2
			continue
		case strings.HasPrefix(s[j:], q):
			return token{kind: tStr, text: s[i : j+len(q)], pos: i, prefix: prefix, body: s[i+len(q) : j]}, j + len(q), nil
		case s[j] == '\n' && len(q) == 1:
			return token{}, 0, syntaxErr("unterminated string literal")
		}
		j++
	}
	return token{}, 0, syntaxErr("unterminated string literal")
}

// scanFStringBody reads an f-string's text and fields from s[j] to its
// closing quote q and returns the quote's offset.
func scanFStringBody(s string, j int, q string, depth int) (int, error) {
	for j < len(s) {
		switch {
		case s[j] == '\\' && j+1 < len(s) && s[j+1] != '{' && s[j+1] != '}':
			j += 2
		case strings.HasPrefix(s[j:], q):
			return j, nil
		case s[j] == '\n' && len(q) == 1:
			return 0, syntaxErr("unterminated f-string literal")
		case strings.HasPrefix(s[j:], "{{"), strings.HasPrefix(s[j:], "}}"):
			j += 2
		case s[j] == '{':
			end, err := scanFField(s, j+1, q, depth)
			if err != nil {
				return 0, err
			}
			j = end
		default:
			j++
		}
	}
	return 0, syntaxErr("unterminated f-string literal")
}

// scanFField reads an f-string's replacement field from s[j], after its
// "{", and returns the offset after its "}". q is the f-string's quote.
func scanFField(s string, j int, q string, depth int) (int, error) {
	brackets := 0
	for j < len(s) {
		c := s[j]
		switch {
		case c == '\'' || c == '"':
			_, end, err := scanString(s, j, "", depth+1)
			if err != nil {
				return 0, err
			}
			j = end
			continue
		case variable.IdentStartAt(s, j):
			end := variable.IdentEnd(s, j)
			if end < len(s) && (s[end] == '"' || s[end] == '\'') && isPyStringPrefix(s[j:end]) {
				_, e, err := scanString(s, end, s[j:end], depth+1)
				if err != nil {
					return 0, err
				}
				j = e
				continue
			}
			j = end
			continue
		case c == '(' || c == '[' || c == '{':
			brackets++
		case (c == ')' || c == ']') && brackets > 0:
			brackets--
		case c == '}' && brackets > 0:
			brackets--
		case c == '}':
			return j + 1, nil
		case c == ':' && brackets == 0:
			// The format spec: text and nested fields up to the "}".
			for j++; j < len(s); {
				switch {
				case strings.HasPrefix(s[j:], q):
					return 0, syntaxErr("f-string: expecting '}'")
				case s[j] == '{':
					end, err := scanFField(s, j+1, q, depth)
					if err != nil {
						return 0, err
					}
					j = end
				case s[j] == '}':
					return j + 1, nil
				case s[j] == '\\' && j+1 < len(s):
					j += 2
				default:
					j++
				}
			}
			return 0, syntaxErr("f-string: expecting '}'")
		case c == '\n' && len(q) == 1:
			return 0, syntaxErr("unterminated f-string literal")
		}
		j++
	}
	return 0, syntaxErr("f-string: expecting '}'")
}

// numKeywords may follow a number with no space between (1if x else y).
var numKeywords = []string{"and", "else", "for", "if", "in", "is", "not", "or"}

// scanNumber reads the number at s[i] and returns its end.
func scanNumber(s string, i int) (int, error) {
	digits := func(j int, ok func(byte) bool) (int, error) {
		start := j
		for j < len(s) {
			switch {
			case ok(s[j]):
				j++
			case s[j] == '_' && j > start && j+1 < len(s) && ok(s[j+1]):
				j++
			default:
				return j, nil
			}
		}
		return j, nil
	}
	dec := func(c byte) bool { return c >= '0' && c <= '9' }
	j := i
	var err error
	if s[i] == '0' && i+1 < len(s) && strings.IndexByte("xXoObB", s[i+1]) >= 0 {
		var ok func(byte) bool
		switch s[i+1] | 0x20 {
		case 'x':
			ok = func(c byte) bool { return dec(c) || c|0x20 >= 'a' && c|0x20 <= 'f' }
		case 'o':
			ok = func(c byte) bool { return c >= '0' && c <= '7' }
		default:
			ok = func(c byte) bool { return c == '0' || c == '1' }
		}
		k := i + 2
		if k < len(s) && s[k] == '_' {
			k++
		}
		if j, _ = digits(k, ok); j == k {
			return 0, syntaxErr("invalid %s literal", map[byte]string{'x': "hexadecimal", 'o': "octal", 'b': "binary"}[s[i+1]|0x20])
		}
	} else {
		if j, err = digits(j, dec); err != nil {
			return 0, err
		}
		isFloat := false
		if j < len(s) && s[j] == '.' {
			isFloat = true
			if j, err = digits(j+1, dec); err != nil {
				return 0, err
			}
		}
		if j < len(s) && (s[j] == 'e' || s[j] == 'E') {
			k := j + 1
			if k < len(s) && (s[k] == '+' || s[k] == '-') {
				k++
			}
			if e, _ := digits(k, dec); e > k {
				j, isFloat = e, true
			}
		}
		if j < len(s) && (s[j] == 'j' || s[j] == 'J') {
			return 0, unsupportedErr("an imaginary number (%s): complex numbers are not supported", s[i:j+1])
		}
		if !isFloat {
			t := strings.ReplaceAll(s[i:j], "_", "")
			if len(t) > 1 && t[0] == '0' && strings.Trim(t, "0") != "" {
				return 0, syntaxErr("leading zeros in decimal integer literals are not permitted; use an 0o prefix for octal integers")
			}
		}
	}
	if variable.IdentStartAt(s, j) {
		word := s[j:variable.IdentEnd(s, j)]
		for _, k := range numKeywords {
			if word == k {
				return j, nil
			}
		}
		return 0, syntaxErr("invalid decimal literal")
	}
	return j, nil
}

func numberValue(text string) (interface{}, error) {
	t := strings.ReplaceAll(text, "_", "")
	if len(t) > 1 && t[0] == '0' && strings.IndexByte("xXoObB", t[1]) >= 0 {
		base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[t[1]|0x20]
		n, ok := new(big.Int).SetString(t[2:], base)
		if !ok {
			return nil, syntaxErr("invalid number %s", text)
		}
		return checkInt(n)
	}
	if strings.ContainsAny(t, ".eE") {
		f, err := strconv.ParseFloat(t, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, syntaxErr("invalid number %s", text)
		}
		return f, nil
	}
	if len(t) > maxStrDigits {
		return nil, syntaxErr("Exceeds the limit (%d digits) for integer string conversion: value has %d digits; use sys.set_int_max_str_digits() to increase the limit - Consider hexadecimal for huge integer literals to avoid decimal conversion limits.", maxStrDigits, len(t))
	}
	n, ok := new(big.Int).SetString(t, 10)
	if !ok {
		return nil, syntaxErr("invalid number %s", text)
	}
	return checkInt(n)
}

func checkInt(n *big.Int) (interface{}, error) {
	if n.BitLen() > maxIntBits {
		return nil, unsupportedErr("an int of more than %d bits is too large", maxIntBits)
	}
	return n, nil
}

// ---------------------------------------------------------------- AST

type node interface{}

type (
	constNode struct{ v interface{} }
	nameNode  struct{ name string }
	unaryNode struct {
		op string
		x  node
	}
	binNode struct {
		op   string
		x, y node
	}
	boolOpNode struct {
		and bool
		xs  []node
	}
	notNode     struct{ x node }
	compareNode struct {
		ops []string
		xs  []node
	}
	condNode  struct{ cond, a, b node }
	starNode  struct{ x node }
	listNode  struct{ items []node }
	tupleNode struct{ items []node }
	dictItem  struct{ k, v node } // k nil: **v
	dictNode  struct{ items []dictItem }
	subNode   struct{ x, index node }
	sliceNode struct{ lo, hi, step node }
	attrNode  struct {
		x    node
		name string
	}
	kwNode struct {
		name string // "" for **x
		x    node
	}
	callNode struct {
		fn     node
		args   []node // starNode for *x
		kwargs []kwNode
	}
	fieldNode struct {
		x     node
		debug string // the text before "=" of {x=}, "=" included
		conv  byte
		spec  *fstrNode
	}
	fstrNode struct{ parts []interface{} } // string or *fieldNode
)

// ---------------------------------------------------------------- parser

type exprParser struct {
	toks  []token
	i     int
	depth int
}

func (p *exprParser) peek() token { return p.toks[p.i] }

func (p *exprParser) next() token {
	t := p.toks[p.i]
	if t.kind != tEOF {
		p.i++
	}
	return t
}

func (p *exprParser) isOp(op string) bool {
	t := p.toks[p.i]
	return t.kind == tOp && t.text == op
}

func (p *exprParser) isName(name string) bool {
	t := p.toks[p.i]
	return t.kind == tName && t.text == name
}

func (p *exprParser) expectOp(op string) error {
	if !p.isOp(op) {
		return p.unexpected()
	}
	p.i++
	return nil
}

func (p *exprParser) unexpected() error {
	t := p.peek()
	switch {
	case t.kind == tEOF:
		return syntaxErr("unexpected end of the expression")
	case t.kind == tName && (t.text == "for" || t.text == "async"):
		return unsupportedErr("a comprehension or generator expression")
	case t.kind == tOp && t.text == ":=":
		return unsupportedErr("an assignment expression (:=)")
	}
	return syntaxErr("invalid syntax at %q", t.text)
}

func (p *exprParser) enter() error {
	p.depth++
	if p.depth > maxExprDepth {
		return unsupportedErr("an expression nested more than %d deep", maxExprDepth)
	}
	return nil
}

func (p *exprParser) leave() { p.depth-- }

// parseExpr parses s as one expression; with tuple, a comma-separated list
// is a tuple (as inside an f-string's field).
func parseExpr(s string, tuple bool) (node, error) { return parseExprAt(s, tuple, 0) }

// parseExprAt is parseExpr for an f-string field's expression, nested
// depth deep.
func parseExprAt(s string, tuple bool, depth int) (node, error) {
	toks, err := tokenizeAt(s, depth)
	if err != nil {
		return nil, err
	}
	p := &exprParser{toks: toks, depth: depth}
	var n node
	if tuple {
		n, err = p.exprList()
	} else {
		n, err = p.expression()
	}
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tEOF {
		return nil, p.unexpected()
	}
	return n, nil
}

// exprList: star_expressions, a tuple when it has a comma.
func (p *exprParser) exprList() (node, error) {
	first, err := p.starOrExpr()
	if err != nil {
		return nil, err
	}
	if !p.isOp(",") {
		if _, ok := first.(starNode); ok {
			return nil, syntaxErr("can't use starred expression here")
		}
		return first, nil
	}
	items := []node{first}
	for p.isOp(",") {
		p.i++
		if t := p.peek(); t.kind == tEOF || t.kind == tOp && strings.Contains(")]}=!:", t.text) {
			break
		}
		x, err := p.starOrExpr()
		if err != nil {
			return nil, err
		}
		items = append(items, x)
	}
	return tupleNode{items}, nil
}

func (p *exprParser) starOrExpr() (node, error) {
	if p.isOp("*") {
		p.i++
		x, err := p.bitOr()
		if err != nil {
			return nil, err
		}
		return starNode{x}, nil
	}
	return p.expression()
}

// expression: disjunction ['if' disjunction 'else' expression] | lambda.
func (p *exprParser) expression() (node, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	if p.isName("lambda") {
		return nil, unsupportedErr("a lambda")
	}
	if p.isName("yield") || p.isName("await") {
		return nil, syntaxErr("'%s' outside function", p.peek().text)
	}
	if p.peek().kind == tName && p.toks[p.i+1].kind == tOp && p.toks[p.i+1].text == ":=" {
		return nil, unsupportedErr("an assignment expression (:=)")
	}
	x, err := p.disjunction()
	if err != nil {
		return nil, err
	}
	if !p.isName("if") {
		return x, nil
	}
	p.i++
	cond, err := p.disjunction()
	if err != nil {
		return nil, err
	}
	if !p.isName("else") {
		return nil, syntaxErr("expected 'else' after 'if' expression")
	}
	p.i++
	b, err := p.expression()
	if err != nil {
		return nil, err
	}
	return condNode{cond: cond, a: x, b: b}, nil
}

func (p *exprParser) disjunction() (node, error) {
	x, err := p.conjunction()
	if err != nil || !p.isName("or") {
		return x, err
	}
	xs := []node{x}
	for p.isName("or") {
		p.i++
		y, err := p.conjunction()
		if err != nil {
			return nil, err
		}
		xs = append(xs, y)
	}
	return boolOpNode{and: false, xs: xs}, nil
}

func (p *exprParser) conjunction() (node, error) {
	x, err := p.inversion()
	if err != nil || !p.isName("and") {
		return x, err
	}
	xs := []node{x}
	for p.isName("and") {
		p.i++
		y, err := p.inversion()
		if err != nil {
			return nil, err
		}
		xs = append(xs, y)
	}
	return boolOpNode{and: true, xs: xs}, nil
}

func (p *exprParser) inversion() (node, error) {
	if p.isName("not") {
		if err := p.enter(); err != nil {
			return nil, err
		}
		defer p.leave()
		p.i++
		x, err := p.inversion()
		if err != nil {
			return nil, err
		}
		return notNode{x}, nil
	}
	return p.comparison()
}

func (p *exprParser) compOp() string {
	t := p.peek()
	if t.kind == tOp {
		switch t.text {
		case "==", "!=", "<", ">", "<=", ">=":
			return t.text
		}
		return ""
	}
	if t.kind != tName {
		return ""
	}
	switch t.text {
	case "in":
		return "in"
	case "is":
		if n := p.toks[p.i+1]; n.kind == tName && n.text == "not" {
			return "is not"
		}
		return "is"
	case "not":
		if n := p.toks[p.i+1]; n.kind == tName && n.text == "in" {
			return "not in"
		}
	}
	return ""
}

func (p *exprParser) comparison() (node, error) {
	x, err := p.bitOr()
	if err != nil {
		return nil, err
	}
	op := p.compOp()
	if op == "" {
		return x, nil
	}
	c := compareNode{xs: []node{x}}
	for ; op != ""; op = p.compOp() {
		p.i++
		if op == "is not" || op == "not in" {
			p.i++
		}
		y, err := p.bitOr()
		if err != nil {
			return nil, err
		}
		c.ops = append(c.ops, op)
		c.xs = append(c.xs, y)
	}
	return c, nil
}

// binLevels are the binary operators from the loosest to the tightest.
var binLevels = [][]string{{"|"}, {"^"}, {"&"}, {"<<", ">>"}, {"+", "-"}, {"*", "/", "//", "%", "@"}}

func (p *exprParser) bitOr() (node, error) { return p.binary(0) }

func (p *exprParser) binary(level int) (node, error) {
	if level == len(binLevels) {
		return p.factor()
	}
	x, err := p.binary(level + 1)
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tOp || !containsStr(binLevels[level], t.text) {
			return x, nil
		}
		p.i++
		y, err := p.binary(level + 1)
		if err != nil {
			return nil, err
		}
		x = binNode{op: t.text, x: x, y: y}
	}
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (p *exprParser) factor() (node, error) {
	if t := p.peek(); t.kind == tOp && (t.text == "+" || t.text == "-" || t.text == "~") {
		if err := p.enter(); err != nil {
			return nil, err
		}
		defer p.leave()
		p.i++
		x, err := p.factor()
		if err != nil {
			return nil, err
		}
		return unaryNode{op: t.text, x: x}, nil
	}
	return p.power()
}

func (p *exprParser) power() (node, error) {
	x, err := p.primary()
	if err != nil {
		return nil, err
	}
	if !p.isOp("**") {
		return x, nil
	}
	p.i++
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	y, err := p.factor()
	if err != nil {
		return nil, err
	}
	return binNode{op: "**", x: x, y: y}, nil
}

func (p *exprParser) primary() (node, error) {
	x, err := p.atom()
	if err != nil {
		return nil, err
	}
	for {
		switch {
		case p.isOp("."):
			p.i++
			t := p.next()
			if t.kind != tName || pyKeywords[t.text] {
				return nil, syntaxErr("invalid syntax after '.'")
			}
			x = attrNode{x: x, name: t.text}
		case p.isOp("("):
			p.i++
			if x, err = p.callArgs(x); err != nil {
				return nil, err
			}
		case p.isOp("["):
			p.i++
			idx, err := p.subscript()
			if err != nil {
				return nil, err
			}
			x = subNode{x: x, index: idx}
		default:
			return x, nil
		}
	}
}

func (p *exprParser) callArgs(fn node) (node, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	c := callNode{fn: fn}
	sawKw, sawDoubleStar := false, false
	for !p.isOp(")") {
		switch {
		case p.isOp("**"):
			p.i++
			x, err := p.expression()
			if err != nil {
				return nil, err
			}
			c.kwargs = append(c.kwargs, kwNode{x: x})
			sawDoubleStar = true
		case p.isOp("*"):
			if sawDoubleStar {
				return nil, syntaxErr("iterable argument unpacking follows keyword argument unpacking")
			}
			p.i++
			x, err := p.expression()
			if err != nil {
				return nil, err
			}
			c.args = append(c.args, starNode{x})
		case p.peek().kind == tName && p.toks[p.i+1].kind == tOp && p.toks[p.i+1].text == "=":
			name := p.next().text
			if pyKeywords[name] {
				return nil, syntaxErr("cannot assign to %s", name)
			}
			p.i++
			x, err := p.expression()
			if err != nil {
				return nil, err
			}
			for _, kw := range c.kwargs {
				if kw.name == name {
					return nil, syntaxErr("keyword argument repeated: %s", name)
				}
			}
			c.kwargs = append(c.kwargs, kwNode{name: name, x: x})
			sawKw = true
		default:
			x, err := p.expression()
			if err != nil {
				return nil, err
			}
			if sawDoubleStar {
				return nil, syntaxErr("positional argument follows keyword argument unpacking")
			}
			if sawKw {
				return nil, syntaxErr("positional argument follows keyword argument")
			}
			c.args = append(c.args, x)
		}
		if p.isOp(",") {
			p.i++
			continue
		}
		if !p.isOp(")") {
			return nil, p.unexpected()
		}
	}
	p.i++
	return c, nil
}

func (p *exprParser) subscript() (node, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	var items []node
	comma := false
	for !p.isOp("]") {
		x, err := p.sliceItem()
		if err != nil {
			return nil, err
		}
		items = append(items, x)
		if p.isOp(",") {
			p.i++
			comma = true
			continue
		}
		if !p.isOp("]") {
			return nil, p.unexpected()
		}
	}
	p.i++
	switch {
	case len(items) == 0:
		return nil, syntaxErr("invalid syntax: empty subscript")
	case len(items) == 1 && !comma:
		if _, ok := items[0].(starNode); ok {
			return tupleNode{items}, nil
		}
		return items[0], nil
	}
	for _, it := range items {
		if _, ok := it.(sliceNode); ok {
			return nil, unsupportedErr("a subscript with several slices")
		}
	}
	return tupleNode{items}, nil
}

func (p *exprParser) sliceItem() (node, error) {
	if p.isOp("*") {
		return p.starOrExpr()
	}
	var lo node
	var err error
	if !p.isOp(":") {
		if lo, err = p.expression(); err != nil {
			return nil, err
		}
		if !p.isOp(":") {
			return lo, nil
		}
	}
	p.i++ // ':'
	s := sliceNode{lo: lo}
	if !p.isOp(":") && !p.isOp("]") && !p.isOp(",") {
		if s.hi, err = p.expression(); err != nil {
			return nil, err
		}
	}
	if p.isOp(":") {
		p.i++
		if !p.isOp("]") && !p.isOp(",") {
			if s.step, err = p.expression(); err != nil {
				return nil, err
			}
		}
	}
	return s, nil
}

func (p *exprParser) atom() (node, error) {
	t := p.peek()
	switch t.kind {
	case tEOF:
		return nil, syntaxErr("unexpected end of the expression")
	case tNum:
		p.i++
		v, err := numberValue(t.text)
		if err != nil {
			return nil, err
		}
		return constNode{v}, nil
	case tStr:
		return p.strings()
	case tName:
		switch t.text {
		case "True":
			p.i++
			return constNode{true}, nil
		case "False":
			p.i++
			return constNode{false}, nil
		case "None":
			p.i++
			return constNode{nil}, nil
		case "lambda":
			return nil, unsupportedErr("a lambda")
		case "yield", "await":
			return nil, syntaxErr("'%s' outside function", t.text)
		}
		if pyKeywords[t.text] {
			return nil, syntaxErr("invalid syntax at %q", t.text)
		}
		p.i++
		return nameNode{t.text}, nil
	}
	switch t.text {
	case "(":
		return p.paren()
	case "[":
		return p.list()
	case "{":
		return p.brace()
	case "...":
		p.i++
		return constNode{pyEllipsis{}}, nil
	}
	return nil, p.unexpected()
}

func (p *exprParser) paren() (node, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	p.i++
	if p.isOp(")") {
		p.i++
		return tupleNode{}, nil
	}
	if p.isName("yield") {
		return nil, syntaxErr("'yield' outside function")
	}
	first, err := p.starOrExpr()
	if err != nil {
		return nil, err
	}
	if p.isOp(")") {
		p.i++
		if _, ok := first.(starNode); ok {
			return nil, syntaxErr("cannot use starred expression here")
		}
		return first, nil
	}
	if !p.isOp(",") {
		return nil, p.unexpected()
	}
	items := []node{first}
	for p.isOp(",") {
		p.i++
		if p.isOp(")") {
			break
		}
		x, err := p.starOrExpr()
		if err != nil {
			return nil, err
		}
		items = append(items, x)
	}
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	return tupleNode{items}, nil
}

func (p *exprParser) list() (node, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	p.i++
	var items []node
	for !p.isOp("]") {
		x, err := p.starOrExpr()
		if err != nil {
			return nil, err
		}
		items = append(items, x)
		if p.isOp(",") {
			p.i++
			continue
		}
		if !p.isOp("]") {
			return nil, p.unexpected()
		}
	}
	p.i++
	return listNode{items}, nil
}

func (p *exprParser) brace() (node, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	p.i++
	d := dictNode{}
	for !p.isOp("}") {
		if p.isOp("**") {
			p.i++
			x, err := p.bitOr()
			if err != nil {
				return nil, err
			}
			d.items = append(d.items, dictItem{v: x})
		} else {
			if p.isOp("*") {
				return nil, unsupportedErr(errSetDisplay)
			}
			k, err := p.expression()
			if err != nil {
				return nil, err
			}
			if !p.isOp(":") {
				if p.isOp(",") || p.isOp("}") {
					return nil, unsupportedErr(errSetDisplay)
				}
				return nil, p.unexpected()
			}
			p.i++
			v, err := p.expression()
			if err != nil {
				return nil, err
			}
			d.items = append(d.items, dictItem{k: k, v: v})
		}
		if p.isOp(",") {
			p.i++
			continue
		}
		if !p.isOp("}") {
			return nil, p.unexpected()
		}
	}
	p.i++
	return d, nil
}

// strings parses adjacent string literals, which Python concatenates.
func (p *exprParser) strings() (node, error) {
	var parts []interface{}
	sawBytes, sawStr := false, false
	for p.peek().kind == tStr {
		t := p.next()
		pre := strings.ToLower(t.prefix)
		if strings.Contains(pre, "b") {
			sawBytes = true
			continue
		}
		sawStr = true
		raw := strings.Contains(pre, "r")
		if strings.Contains(pre, "f") {
			f, err := p.fstring(t.body, raw)
			if err != nil {
				return nil, err
			}
			parts = append(parts, f.parts...)
			continue
		}
		s, err := decodeStr(t.body, raw)
		if err != nil {
			return nil, err
		}
		parts = append(parts, s)
	}
	switch {
	case sawBytes && sawStr:
		return nil, &exprError{kind: errSyntax, msg: variable.ErrMixedBytes.Error(), wrapped: variable.ErrMixedBytes}
	case sawBytes:
		return nil, &exprError{kind: errUnsupported, msg: variable.ErrBytesLiteral.Error(), wrapped: variable.ErrBytesLiteral}
	}
	allText := true
	for _, part := range parts {
		if _, ok := part.(string); !ok {
			allText = false
		}
	}
	if allText {
		var b strings.Builder
		for _, part := range parts {
			b.WriteString(part.(string))
		}
		return constNode{b.String()}, nil
	}
	return &fstrNode{parts: parts}, nil
}

// decodeStr decodes a str literal's body, as Python's tokenizer does.
func decodeStr(body string, raw bool) (string, error) {
	if raw || !strings.Contains(body, `\`) {
		return body, nil
	}
	for i := 0; i+1 < len(body); i++ {
		if body[i] != '\\' {
			continue
		}
		i++
		switch body[i] {
		case 'N':
			return "", unsupportedErr(`a \N{...} escape`)
		case 'x', 'u', 'U':
			width := map[byte]int{'x': 2, 'u': 4, 'U': 8}[body[i]]
			ok := i+1+width <= len(body)
			if ok {
				n, err := strconv.ParseUint(body[i+1:i+1+width], 16, 32)
				ok = err == nil && (body[i] == 'x' || body[i] == 'u' || n <= 0x10FFFF)
				if ok && (n >= 0xD800 && n <= 0xDFFF) {
					return "", unsupportedErr("a surrogate escape (\\%s)", body[i:i+1+width])
				}
				if ok && n > 0x10FFFF {
					ok = false
				}
			}
			if !ok {
				return "", syntaxErr(`(unicode error) truncated \%cXX escape`, body[i])
			}
		}
	}
	return variable.DecodeEscapes(body), nil
}

// fstring parses an f-string's body into text and fields.
func (p *exprParser) fstring(body string, raw bool) (*fstrNode, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	f, end, err := p.fstringParts(body, 0, raw, false)
	if err != nil {
		return nil, err
	}
	if end != len(body) {
		return nil, syntaxErr("f-string: single '}' is not allowed")
	}
	return f, nil
}

// fstringParts reads text and fields from body[i:] up to its end or, in a
// format spec (spec), the "}" that ends the field.
func (p *exprParser) fstringParts(body string, i int, raw, spec bool) (*fstrNode, int, error) {
	f := &fstrNode{}
	var text strings.Builder
	flush := func() error {
		if text.Len() == 0 {
			return nil
		}
		s, err := decodeStr(text.String(), raw)
		if err != nil {
			return err
		}
		f.parts = append(f.parts, s)
		text.Reset()
		return nil
	}
	for i < len(body) {
		c := body[i]
		switch {
		case c == '\\' && i+1 < len(body) && body[i+1] != '{' && body[i+1] != '}':
			if !raw && body[i+1] == 'N' {
				return nil, 0, unsupportedErr(`a \N{...} escape`)
			}
			text.WriteString(body[i : i+2])
			i += 2
		case c == '{' && !spec && i+1 < len(body) && body[i+1] == '{':
			text.WriteByte('{')
			i += 2
		case c == '}' && spec:
			if err := flush(); err != nil {
				return nil, 0, err
			}
			return f, i, nil
		case c == '}' && i+1 < len(body) && body[i+1] == '}':
			text.WriteByte('}')
			i += 2
		case c == '}':
			return nil, 0, syntaxErr("f-string: single '}' is not allowed")
		case c == '{':
			if err := flush(); err != nil {
				return nil, 0, err
			}
			fld, end, err := p.field(body, i+1, raw)
			if err != nil {
				return nil, 0, err
			}
			f.parts = append(f.parts, fld)
			i = end
		default:
			text.WriteByte(c)
			i++
		}
	}
	if spec {
		return nil, 0, syntaxErr("f-string: expecting '}'")
	}
	if err := flush(); err != nil {
		return nil, 0, err
	}
	return f, i, nil
}

// field reads a replacement field starting at body[i], after its "{",
// and returns the offset after its "}".
func (p *exprParser) field(body string, i int, raw bool) (*fieldNode, int, error) {
	start := i
	depth := 0
	end := -1
	debug := false
scan:
	for ; i < len(body); i++ {
		c := body[i]
		switch {
		case c == '\'' || c == '"':
			// A string in the expression, in any quotes (PEP 701).
			_, end, err := scanString(body, i, "", p.depth+1)
			if err != nil {
				return nil, 0, err
			}
			i = end - 1
		case variable.IdentStartAt(body, i):
			end := variable.IdentEnd(body, i)
			if end < len(body) && (body[end] == '"' || body[end] == '\'') && isPyStringPrefix(body[i:end]) {
				_, e, err := scanString(body, end, body[i:end], p.depth+1)
				if err != nil {
					return nil, 0, err
				}
				end = e
			}
			i = end - 1
		case c == '(' || c == '[' || c == '{':
			depth++
		case (c == ')' || c == ']' || c == '}') && depth > 0:
			depth--
		case depth > 0:
		case c == '}' || c == ':':
			end = i
			break scan
		case c == '!' && (i+1 >= len(body) || body[i+1] != '='):
			end = i
			break scan
		case c == '=' && (i+1 >= len(body) || body[i+1] != '=') && i > start && !strings.ContainsRune("=!<>:", rune(body[i-1])):
			k := i + 1
			for k < len(body) && body[k] == ' ' {
				k++
			}
			if k < len(body) && strings.IndexByte("}!:", body[k]) >= 0 {
				debug = true
				end = k
				break scan
			}
		case c == '#':
			return nil, 0, syntaxErr("f-string expression part cannot include '#'")
		}
	}
	if end < 0 {
		return nil, 0, syntaxErr("f-string: expecting '}'")
	}
	exprText := body[start:end]
	if debug {
		exprText = body[start:strings.LastIndexByte(body[:end], '=')]
	}
	if strings.TrimSpace(exprText) == "" {
		return nil, 0, syntaxErr("f-string: valid expression required before '}'")
	}
	x, err := parseExprAt(exprText, true, p.depth)
	if err != nil {
		return nil, 0, err
	}
	fld := &fieldNode{x: x}
	if debug {
		fld.debug = body[start:end]
	}
	i = end
	if body[i] == '!' {
		if i+1 >= len(body) || strings.IndexByte("sra", body[i+1]) < 0 {
			return nil, 0, syntaxErr("f-string: invalid conversion character: expected 's', 'r', or 'a'")
		}
		fld.conv = body[i+1]
		i += 2
		if i >= len(body) || body[i] != ':' && body[i] != '}' {
			return nil, 0, syntaxErr("f-string: expecting '}'")
		}
	}
	if body[i] == ':' {
		spec, end, err := p.fstringParts(body, i+1, raw, true)
		if err != nil {
			return nil, 0, err
		}
		fld.spec = spec
		i = end
	}
	if i >= len(body) || body[i] != '}' {
		return nil, 0, syntaxErr("f-string: expecting '}'")
	}
	return fld, i + 1, nil
}

// ---------------------------------------------------------------- eval

type evaluator struct{ depth int }

func (e *evaluator) eval(n node) (interface{}, error) {
	e.depth++
	defer func() { e.depth-- }()
	if e.depth > 4*maxExprDepth {
		return nil, unsupportedErr("an expression nested too deeply")
	}
	switch x := n.(type) {
	case constNode:
		return x.v, nil
	case nameNode:
		return resolveName(x.name)
	case unaryNode:
		v, err := e.eval(x.x)
		if err != nil {
			return nil, err
		}
		return unaryOp(x.op, v)
	case notNode:
		v, err := e.eval(x.x)
		if err != nil {
			return nil, err
		}
		return !truth(v), nil
	case binNode:
		a, err := e.eval(x.x)
		if err != nil {
			return nil, err
		}
		b, err := e.eval(x.y)
		if err != nil {
			return nil, err
		}
		return binaryOp(x.op, a, b)
	case boolOpNode:
		var v interface{}
		for _, item := range x.xs {
			var err error
			if v, err = e.eval(item); err != nil {
				return nil, err
			}
			if truth(v) != x.and {
				return v, nil
			}
		}
		return v, nil
	case compareNode:
		a, err := e.eval(x.xs[0])
		if err != nil {
			return nil, err
		}
		for i, op := range x.ops {
			b, err := e.eval(x.xs[i+1])
			if err != nil {
				return nil, err
			}
			ok, err := compare(op, a, b)
			if err != nil {
				return nil, err
			}
			if !ok {
				return false, nil
			}
			a = b
		}
		return true, nil
	case condNode:
		c, err := e.eval(x.cond)
		if err != nil {
			return nil, err
		}
		if truth(c) {
			return e.eval(x.a)
		}
		return e.eval(x.b)
	case listNode:
		items, err := e.items(x.items)
		return pyList(items), err
	case tupleNode:
		items, err := e.items(x.items)
		return pyTuple(items), err
	case dictNode:
		d := newDict()
		for _, it := range x.items {
			if it.k == nil {
				v, err := e.eval(it.v)
				if err != nil {
					return nil, err
				}
				src, ok := v.(*pyDict)
				if !ok {
					return nil, pyErr("TypeError", "'%s' object is not a mapping", typeName(v))
				}
				for i, k := range src.keys {
					if err := d.set(k, src.vals[i]); err != nil {
						return nil, err
					}
				}
				continue
			}
			k, err := e.eval(it.k)
			if err != nil {
				return nil, err
			}
			v, err := e.eval(it.v)
			if err != nil {
				return nil, err
			}
			if err := d.set(k, v); err != nil {
				return nil, err
			}
		}
		return d, nil
	case subNode:
		v, err := e.eval(x.x)
		if err != nil {
			return nil, err
		}
		var idx interface{}
		if s, ok := x.index.(sliceNode); ok {
			sv := sliceValue{}
			for _, part := range []struct {
				n   node
				dst *interface{}
			}{{s.lo, &sv.lo}, {s.hi, &sv.hi}, {s.step, &sv.step}} {
				if part.n == nil {
					continue
				}
				if *part.dst, err = e.eval(part.n); err != nil {
					return nil, err
				}
			}
			idx = sv
		} else if idx, err = e.eval(x.index); err != nil {
			return nil, err
		}
		return subscriptValue(v, idx)
	case attrNode:
		v, err := e.eval(x.x)
		if err != nil {
			return nil, err
		}
		if err := checkAttr(v, x.name); err != nil {
			return nil, err
		}
		return nil, unsupportedErr("the method object %s.%s (only a call of a str method is evaluated)", typeName(v), x.name)
	case callNode:
		return e.call(x)
	case *fstrNode:
		return e.fstring(x)
	case starNode:
		return nil, syntaxErr("can't use starred expression here")
	}
	return nil, unsupportedErr("expression %T", n)
}

// items evaluates a display's items, unpacking *x.
func (e *evaluator) items(nodes []node) ([]interface{}, error) {
	out := []interface{}{}
	for _, n := range nodes {
		if s, ok := n.(starNode); ok {
			v, err := e.eval(s.x)
			if err != nil {
				return nil, err
			}
			items, ok := iterate(v)
			if !ok {
				return nil, pyErr("TypeError", "Value after * must be an iterable, not %s", typeName(v))
			}
			out = append(out, items...)
		} else {
			v, err := e.eval(n)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		if len(out) > maxSeqLen {
			return nil, unsupportedErr("a sequence of more than %d items is too large", maxSeqLen)
		}
	}
	return out, nil
}

// iterate returns v's items as Python's iter() gives them: a str's
// characters, a list's or tuple's items, a dict's keys.
func iterate(v interface{}) ([]interface{}, bool) {
	switch x := v.(type) {
	case string:
		out := make([]interface{}, 0, len(x))
		for _, r := range x {
			out = append(out, string(r))
		}
		return out, true
	case pyList:
		return x, true
	case pyTuple:
		return x, true
	case *pyDict:
		return x.keys, true
	}
	return nil, false
}

func resolveName(name string) (interface{}, error) {
	if name == "__debug__" {
		return true, nil // a constant Python's compiler folds
	}
	if moduleNames[name] {
		return nil, unsupportedErr("the name %s, which is a global of Python TTP's get_attributes module (Python TTP passes that object, not the text %q)", name, name)
	}
	switch strings.ToLower(name) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "none":
		return nil, nil
	}
	return name, nil
}

// checkAttr raises Python's AttributeError for an attribute v's type
// doesn't have; a type other than str is not evaluated.
func checkAttr(v interface{}, name string) error {
	if _, ok := v.(string); !ok {
		return unsupportedErr("the attribute %s of a %s (only str methods are evaluated)", name, typeName(v))
	}
	if !strAttrs[name] {
		return pyErr("AttributeError", "'str' object has no attribute '%s'", name)
	}
	return nil
}

func (e *evaluator) call(c callNode) (interface{}, error) {
	var self interface{}
	method := ""
	if a, ok := c.fn.(attrNode); ok {
		v, err := e.eval(a.x)
		if err != nil {
			return nil, err
		}
		if err := checkAttr(v, a.name); err != nil {
			return nil, err
		}
		self, method = v, a.name
	} else {
		v, err := e.eval(c.fn)
		if err != nil {
			return nil, err
		}
		self = v
	}
	args, err := e.items(c.args)
	if err != nil {
		var ee *exprError
		if errors.As(err, &ee) && strings.HasPrefix(ee.msg, "TypeError: Value after * must be") {
			fn := "str." + method + "()"
			if method == "" {
				fn = "str()"
			}
			err = pyErr("TypeError", "%s argument after * must be an iterable, not %s", fn, strings.TrimPrefix(ee.msg, "TypeError: Value after * must be an iterable, not "))
		}
		return nil, err
	}
	var kwargs []Kwarg
	for _, kw := range c.kwargs {
		v, err := e.eval(kw.x)
		if err != nil {
			return nil, err
		}
		if kw.name != "" {
			kwargs = append(kwargs, Kwarg{Key: kw.name, Value: v})
			continue
		}
		d, ok := v.(*pyDict)
		if !ok {
			return nil, pyErr("TypeError", "argument after ** must be a mapping, not %s", typeName(v))
		}
		for i, k := range d.keys {
			ks, ok := k.(string)
			if !ok {
				return nil, pyErr("TypeError", "keywords must be strings")
			}
			kwargs = append(kwargs, Kwarg{Key: ks, Value: d.vals[i]})
		}
	}
	if method == "" {
		return nil, pyErr("TypeError", "'%s' object is not callable", typeName(self))
	}
	return strMethod(self.(string), method, args, kwargs)
}

// strMethod calls a str method through StrMethod.
func strMethod(self, name string, args []interface{}, kwargs []Kwarg) (interface{}, error) {
	switch {
	case strings.HasPrefix(name, "__"), name == "partition", name == "rpartition", name == "maketrans", name == "encode":
		return nil, unsupportedErr("the str method %s", name)
	case StrMethod == nil:
		return nil, unsupportedErr("str methods (str.%s)", name)
	}
	c := &Call{Name: name}
	for i, a := range args {
		v, tuple, err := methodArg(a, true)
		if err != nil {
			return nil, err
		}
		if tuple {
			if c.tupleArg == nil {
				c.tupleArg = make([]bool, len(args))
			}
			c.tupleArg[i] = true
		}
		c.Args = append(c.Args, v)
	}
	for _, kw := range kwargs {
		v, _, err := methodArg(kw.Value, false)
		if err != nil {
			return nil, err
		}
		for _, prev := range c.Kwargs {
			if prev.Key == kw.Key {
				return nil, pyErr("TypeError", "str.%s() got multiple values for keyword argument '%s'", name, kw.Key)
			}
		}
		c.Kwargs = append(c.Kwargs, Kwarg{Key: kw.Key, Value: v})
	}
	// Bound the result: a str method's result is at most about the
	// receiver times the arguments' text, or an int argument's width.
	// An int is a width for center, ljust, rjust, zfill and expandtabs
	// (a negative one pads nothing), a value for format, and a count or
	// an index, which doesn't enlarge the result, for the others.
	argText := 1
	for _, a := range append(append([]interface{}(nil), args...), kwargValues(kwargs)...) {
		if name == "format" && checkStrDigits(a) != nil {
			// Python fails unless the spec formats it in hex.
			return nil, unsupportedErr("str.format of an int of more than %d digits", maxStrDigits)
		}
		if n, ok := asInt(a); ok {
			switch name {
			case "center", "ljust", "rjust", "zfill", "expandtabs":
				if n.Sign() <= 0 {
					continue
				}
				if n.Cmp(big.NewInt(maxSeqLen)) > 0 {
					return nil, unsupportedErr("a str method argument over %d", maxSeqLen)
				}
				argText += int(n.Int64())
			case "format":
				argText += sizeOf(n, maxSeqLen)
			}
			continue
		}
		argText += sizeOf(a, maxSeqLen)
	}
	if name == "format" {
		// The format string's own widths and precisions
		// ('{:>1000000000}'.format(1)).
		w, err := formatStringWidths(self)
		if err != nil {
			return nil, err
		}
		argText += w
	}
	if argText > maxSeqLen || (len(self)+1)*argText > 4*maxSeqLen {
		return nil, unsupportedErr("a str method result over %d bytes is too large", maxSeqLen)
	}
	c.derive()
	r, found, err := StrMethod(self, c)
	if err != nil {
		var ex *Exception
		if errors.As(err, &ex) {
			return nil, pyErr(ex.Type, "%s", ex.Msg)
		}
		return nil, err
	}
	if !found {
		return nil, unsupportedErr("the str method %s", name)
	}
	return importValue(r, name == "split" || name == "rsplit" || name == "splitlines")
}

// formatStringWidths sums the numbers in the format specs of format
// string s's replacement fields ({:>10}, {0:.{1}f}): the widths and
// precisions str.format pads or extends to. A number over maxSeqLen, or a
// sum over it, is an error.
func formatStringWidths(s string) (int, error) {
	total := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		if i+1 < len(s) && s[i+1] == '{' {
			i++
			continue
		}
		// The field runs to its matching "}"; its spec starts at the
		// first ":" outside brackets.
		depth, spec := 0, false
		j := i + 1
	scan:
		for ; j < len(s); j++ {
			c := s[j]
			switch {
			case c == '{':
				depth++
			case c == '}' && depth == 0:
				break scan
			case c == '}':
				depth--
			case c == '[' && !spec:
				if k := strings.IndexByte(s[j:], ']'); k > 0 {
					j += k
				}
			case c == ':' && depth == 0:
				spec = true
			case spec && c >= '0' && c <= '9':
				k := j
				for k < len(s) && s[k] >= '0' && s[k] <= '9' {
					k++
				}
				run := strings.TrimLeft(s[j:k], "0")
				if len(run) > 7 || len(run) == 7 && run > "1048576" {
					return 0, unsupportedErr("a format width or precision over %d", maxSeqLen)
				}
				n, _ := strconv.Atoi("0" + run)
				if total += n; total > maxSeqLen {
					return 0, unsupportedErr("format widths and precisions over %d in all", maxSeqLen)
				}
				j = k - 1
			}
		}
		i = j
	}
	return total, nil
}

func kwargValues(kwargs []Kwarg) []interface{} {
	out := make([]interface{}, len(kwargs))
	for i, kw := range kwargs {
		out[i] = kw.Value
	}
	return out
}

// methodArg converts an argument of a str method to the form StrMethod
// takes: scalars, and a list or (at the top, top) tuple of scalars.
func methodArg(v interface{}, top bool) (interface{}, bool, error) {
	switch x := v.(type) {
	case string, bool, nil, float64:
		return v, false, nil
	case *big.Int:
		return exportInt(x), false, nil
	case pyList, pyTuple:
		src, tuple := []interface{}(nil), false
		if l, ok := v.(pyList); ok {
			src = l
		} else {
			src, tuple = v.(pyTuple), true
		}
		if tuple && !top {
			return nil, false, unsupportedErr("a tuple inside a str method's argument")
		}
		out := make([]interface{}, len(src))
		for i, item := range src {
			switch item.(type) {
			case pyList, pyTuple, *pyDict:
				return nil, false, unsupportedErr("a nested list, tuple or dict in a str method's argument")
			}
			conv, _, err := methodArg(item, false)
			if err != nil {
				return nil, false, err
			}
			out[i] = conv
		}
		return out, tuple, nil
	}
	return nil, false, unsupportedErr("a %s argument to a str method", typeName(v))
}

// importValue converts a StrMethod result to an internal value.
func importValue(r interface{}, list bool) (interface{}, error) {
	switch x := r.(type) {
	case string, bool, nil, float64:
		return r, nil
	case *big.Int:
		return x, nil
	case int:
		return big.NewInt(int64(x)), nil
	case int64:
		return big.NewInt(x), nil
	case []interface{}:
		if !list {
			break
		}
		out := make(pyList, len(x))
		for i, item := range x {
			v, err := importValue(item, false)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	}
	return nil, unsupportedErr("a str method result of Go type %T", r)
}

func (e *evaluator) fstring(f *fstrNode) (interface{}, error) {
	var b strings.Builder
	for _, part := range f.parts {
		s, ok := part.(string)
		if !ok {
			var err error
			if s, err = e.field(part.(*fieldNode)); err != nil {
				return nil, err
			}
		}
		b.WriteString(s)
		if b.Len() > maxSeqLen {
			return nil, unsupportedErr("a str of more than %d bytes is too large", maxSeqLen)
		}
	}
	return b.String(), nil
}

func (e *evaluator) field(f *fieldNode) (string, error) {
	v, err := e.eval(f.x)
	if err != nil {
		return "", err
	}
	if err := checkSize(v); err != nil {
		return "", err
	}
	if spec := f.spec; f.conv != 0 || spec == nil || !intSpecSkipsDigits(spec) {
		if err := checkStrDigits(v); err != nil {
			return "", err
		}
	}
	conv := f.conv
	if f.debug != "" && conv == 0 && f.spec == nil {
		conv = 'r'
	}
	switch conv {
	case 's':
		v = pyStrOf(v)
	case 'r':
		v = reprOf(v)
	case 'a':
		v = asciiOf(reprOf(v))
	}
	spec := ""
	if f.spec != nil {
		s, err := e.fstring(f.spec)
		if err != nil {
			return "", err
		}
		spec = s.(string)
	}
	out, err := formatValue(v, spec)
	if err != nil {
		return "", err
	}
	return f.debug + out, nil
}

// intSpecSkipsDigits reports a format spec whose last part is literal
// text ending in a type that doesn't convert an int to decimal digits
// (x, X, o, b, c) or that converts it to a float (e, f, g, %), which
// Python's limit on an int's decimal digits doesn't apply to.
func intSpecSkipsDigits(spec *fstrNode) bool {
	if len(spec.parts) == 0 {
		return false
	}
	last, ok := spec.parts[len(spec.parts)-1].(string)
	return ok && last != "" && strings.IndexByte("xXobceEfFgG%", last[len(last)-1]) >= 0
}

// checkStrDigits raises Python's ValueError for converting an int of more
// than maxStrDigits digits, at any depth in v, to a decimal str.
func checkStrDigits(v interface{}) error {
	switch x := v.(type) {
	case *big.Int:
		if x.BitLen() > maxIntBits-100 && len(new(big.Int).Abs(x).String()) > maxStrDigits {
			return pyErr("ValueError", "Exceeds the limit (%d digits) for integer string conversion; use sys.set_int_max_str_digits() to increase the limit", maxStrDigits)
		}
	case pyList, pyTuple:
		items, _ := iterate(x)
		for _, item := range items {
			if err := checkStrDigits(item); err != nil {
				return err
			}
		}
	case *pyDict:
		for i, k := range x.keys {
			if err := checkStrDigits(k); err != nil {
				return err
			}
			if err := checkStrDigits(x.vals[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

// formatValue is Python's format(v, spec).
func formatValue(v interface{}, spec string) (string, error) {
	if spec == "" {
		return pyStrOf(v), nil
	}
	switch x := v.(type) {
	case pyList, pyTuple, *pyDict:
		return "", pyErr("TypeError", "unsupported format string passed to %s.__format__", typeName(v))
	case *big.Int:
		v = exportInt(x)
	}
	if FormatSpec == nil {
		return "", unsupportedErr("an f-string format spec")
	}
	for _, run := range strings.FieldsFunc(spec, func(r rune) bool { return r < '0' || r > '9' }) {
		if run = strings.TrimLeft(run, "0"); len(run) > 7 || len(run) == 7 && run > "1048576" {
			return "", unsupportedErr("a format width or precision over %d", maxSeqLen)
		}
	}
	s, err := FormatSpec(v, spec)
	if err != nil {
		var ex *Exception
		if errors.As(err, &ex) {
			return "", pyErr(ex.Type, "%s", ex.Msg)
		}
		return "", err
	}
	return s, nil
}

// ---------------------------------------------------------------- semantics

func typeName(v interface{}) string {
	switch v.(type) {
	case string:
		return "str"
	case bool:
		return "bool"
	case nil:
		return "NoneType"
	case *big.Int:
		return "int"
	case float64:
		return "float"
	case pyList:
		return "list"
	case pyTuple:
		return "tuple"
	case *pyDict:
		return "dict"
	case pyEllipsis:
		return "ellipsis"
	}
	return fmt.Sprintf("%T", v)
}

func truth(v interface{}) bool {
	switch x := v.(type) {
	case string:
		return x != ""
	case bool:
		return x
	case nil:
		return false
	case *big.Int:
		return x.Sign() != 0
	case float64:
		return x != 0
	case pyList:
		return len(x) > 0
	case pyTuple:
		return len(x) > 0
	case *pyDict:
		return len(x.keys) > 0
	}
	return true
}

// asInt returns an int or a bool as an int.
func asInt(v interface{}) (*big.Int, bool) {
	switch x := v.(type) {
	case *big.Int:
		return x, true
	case bool:
		if x {
			return big.NewInt(1), true
		}
		return big.NewInt(0), true
	}
	return nil, false
}

func isNumber(v interface{}) bool {
	switch v.(type) {
	case *big.Int, bool, float64:
		return true
	}
	return false
}

// toFloat is Python's float() of an int, a bool or a float.
func toFloat(v interface{}) (float64, error) {
	if f, ok := v.(float64); ok {
		return f, nil
	}
	n, _ := asInt(v)
	f, _ := new(big.Float).SetInt(n).Float64()
	if math.IsInf(f, 0) {
		return 0, pyErr("OverflowError", "int too large to convert to float")
	}
	return f, nil
}

func intResult(n *big.Int) (interface{}, error) {
	if n.BitLen() > maxIntBits {
		return nil, unsupportedErr("an int of more than %d bits is too large", maxIntBits)
	}
	return n, nil
}

func unaryOp(op string, v interface{}) (interface{}, error) {
	if n, ok := asInt(v); ok {
		switch op {
		case "-":
			return new(big.Int).Neg(n), nil
		case "+":
			return new(big.Int).Set(n), nil
		case "~":
			return new(big.Int).Not(n), nil
		}
	}
	if f, ok := v.(float64); ok {
		switch op {
		case "-":
			return -f, nil
		case "+":
			return f, nil
		}
	}
	return nil, pyErr("TypeError", "bad operand type for unary %s: '%s'", op, typeName(v))
}

func unsupportedOperands(op string, a, b interface{}) error {
	return pyErr("TypeError", "unsupported operand type(s) for %s: '%s' and '%s'", op, typeName(a), typeName(b))
}

func binaryOp(op string, a, b interface{}) (interface{}, error) {
	ai, aInt := asInt(a)
	bi, bInt := asInt(b)
	if aInt && bInt {
		return intOp(op, a, b, ai, bi)
	}
	if isNumber(a) && isNumber(b) {
		switch op {
		case "+", "-", "*", "/", "//", "%", "**":
			x, err := toFloat(a)
			if err != nil {
				return nil, err
			}
			y, err := toFloat(b)
			if err != nil {
				return nil, err
			}
			return floatOp(op, x, y)
		}
		return nil, unsupportedOperands(op, a, b)
	}
	switch op {
	case "+":
		switch x := a.(type) {
		case string:
			if y, ok := b.(string); ok {
				if len(x)+len(y) > maxSeqLen {
					return nil, unsupportedErr("a str of more than %d bytes is too large", maxSeqLen)
				}
				return x + y, nil
			}
			return nil, pyErr("TypeError", "can only concatenate str (not \"%s\") to str", typeName(b))
		case pyList:
			if y, ok := b.(pyList); ok {
				return concatSeq(x, y, false)
			}
			return nil, pyErr("TypeError", "can only concatenate list (not \"%s\") to list", typeName(b))
		case pyTuple:
			if y, ok := b.(pyTuple); ok {
				return concatSeq(x, y, true)
			}
			return nil, pyErr("TypeError", "can only concatenate tuple (not \"%s\") to tuple", typeName(b))
		}
	case "*":
		if isSeq(a) {
			if bInt {
				return repeatSeq(a, bi)
			}
			return nil, pyErr("TypeError", "can't multiply sequence by non-int of type '%s'", typeName(b))
		}
		if isSeq(b) {
			if aInt {
				return repeatSeq(b, ai)
			}
			return nil, pyErr("TypeError", "can't multiply sequence by non-int of type '%s'", typeName(a))
		}
	case "%":
		if _, ok := a.(string); ok {
			return nil, unsupportedErr("printf-style str formatting (str %% value)")
		}
	case "|":
		_, ad := a.(*pyDict)
		_, bd := b.(*pyDict)
		if ad && bd {
			x, y := a.(*pyDict), b.(*pyDict)
			d := newDict()
			for _, src := range []*pyDict{x, y} {
				for i, k := range src.keys {
					if err := d.set(k, src.vals[i]); err != nil {
						return nil, err
					}
				}
			}
			return d, nil
		}
	}
	return nil, unsupportedOperands(op, a, b)
}

func isSeq(v interface{}) bool {
	switch v.(type) {
	case string, pyList, pyTuple:
		return true
	}
	return false
}

func concatSeq(x, y []interface{}, tuple bool) (interface{}, error) {
	if len(x)+len(y) > maxSeqLen {
		return nil, unsupportedErr("a sequence of more than %d items is too large", maxSeqLen)
	}
	out := make([]interface{}, 0, len(x)+len(y))
	out = append(append(out, x...), y...)
	if tuple {
		return pyTuple(out), nil
	}
	return pyList(out), nil
}

func repeatSeq(seq interface{}, n *big.Int) (interface{}, error) {
	if !n.IsInt64() {
		return nil, pyErr("OverflowError", "cannot fit 'int' into an index-sized integer")
	}
	count := 0
	if n.Sign() > 0 {
		if n.Int64() > maxSeqLen {
			return nil, unsupportedErr("a sequence of more than %d items is too large", maxSeqLen)
		}
		count = int(n.Int64())
	}
	switch x := seq.(type) {
	case string:
		if len(x)*count > maxSeqLen {
			return nil, unsupportedErr("a str of more than %d bytes is too large", maxSeqLen)
		}
		return strings.Repeat(x, count), nil
	case pyList, pyTuple:
		var src []interface{}
		if l, ok := x.(pyList); ok {
			src = l
		} else {
			src = x.(pyTuple)
		}
		if len(src)*count > maxSeqLen {
			return nil, unsupportedErr("a sequence of more than %d items is too large", maxSeqLen)
		}
		out := make([]interface{}, 0, len(src)*count)
		for i := 0; i < count; i++ {
			out = append(out, src...)
		}
		if _, ok := x.(pyTuple); ok {
			return pyTuple(out), nil
		}
		return pyList(out), nil
	}
	return nil, unsupportedErr("repeating a %s", typeName(seq))
}

func intOp(op string, a, b interface{}, x, y *big.Int) (interface{}, error) {
	_, aBool := a.(bool)
	_, bBool := b.(bool)
	switch op {
	case "+":
		return intResult(new(big.Int).Add(x, y))
	case "-":
		return intResult(new(big.Int).Sub(x, y))
	case "*":
		if x.BitLen()+y.BitLen() > maxIntBits+1 {
			return nil, unsupportedErr("an int of more than %d bits is too large", maxIntBits)
		}
		return intResult(new(big.Int).Mul(x, y))
	case "/":
		if y.Sign() == 0 {
			return nil, pyErr("ZeroDivisionError", "division by zero")
		}
		f, _ := new(big.Rat).SetFrac(x, y).Float64()
		if math.IsInf(f, 0) {
			return nil, pyErr("OverflowError", "integer division result too large for a float")
		}
		return f, nil
	case "//", "%":
		if y.Sign() == 0 {
			if op == "//" {
				return nil, pyErr("ZeroDivisionError", "integer division or modulo by zero")
			}
			return nil, pyErr("ZeroDivisionError", "integer modulo by zero")
		}
		q, r := new(big.Int).QuoRem(x, y, new(big.Int))
		if r.Sign() != 0 && (r.Sign() < 0) != (y.Sign() < 0) {
			q.Sub(q, big.NewInt(1))
			r.Add(r, y)
		}
		if op == "//" {
			return q, nil
		}
		return r, nil
	case "**":
		if y.Sign() < 0 {
			fx, err := toFloat(x)
			if err != nil {
				return nil, err
			}
			fy, err := toFloat(y)
			if err != nil {
				return nil, err
			}
			return floatPow(fx, fy)
		}
		// (bits-1)*y bounds the result's bits from below; compare without
		// multiplying, which overflows for a huge y (4**2**62).
		if x.BitLen() > 1 && (!y.IsInt64() || y.Int64() > maxIntBits/int64(x.BitLen()-1)) {
			return nil, unsupportedErr("an int of more than %d bits is too large", maxIntBits)
		}
		if x.CmpAbs(big.NewInt(1)) <= 0 && !y.IsInt64() {
			y = big.NewInt(2 + int64(y.Bit(0)))
		}
		return intResult(new(big.Int).Exp(x, y, nil))
	case "<<", ">>":
		if y.Sign() < 0 {
			return nil, pyErr("ValueError", "negative shift count")
		}
		if op == ">>" {
			if !y.IsInt64() || y.Int64() > int64(x.BitLen())+1 {
				if x.Sign() < 0 {
					return big.NewInt(-1), nil
				}
				return big.NewInt(0), nil
			}
			return new(big.Int).Rsh(x, uint(y.Int64())), nil
		}
		if x.Sign() == 0 {
			return big.NewInt(0), nil
		}
		if !y.IsInt64() || y.Int64() > maxIntBits-int64(x.BitLen()) {
			return nil, unsupportedErr("an int of more than %d bits is too large", maxIntBits)
		}
		return new(big.Int).Lsh(x, uint(y.Int64())), nil
	case "&", "|", "^":
		var r *big.Int
		switch op {
		case "&":
			r = new(big.Int).And(x, y)
		case "|":
			r = new(big.Int).Or(x, y)
		default:
			r = new(big.Int).Xor(x, y)
		}
		if aBool && bBool {
			return r.Sign() != 0, nil
		}
		return r, nil
	}
	return nil, unsupportedOperands(op, a, b)
}

func floatOp(op string, x, y float64) (interface{}, error) {
	switch op {
	case "+":
		return x + y, nil
	case "-":
		return x - y, nil
	case "*":
		return x * y, nil
	case "/":
		if y == 0 {
			return nil, pyErr("ZeroDivisionError", "float division by zero")
		}
		return x / y, nil
	case "//", "%":
		if y == 0 {
			if op == "//" {
				return nil, pyErr("ZeroDivisionError", "float floor division by zero")
			}
			return nil, pyErr("ZeroDivisionError", "float modulo")
		}
		div, mod := floatDivMod(x, y)
		if op == "//" {
			return div, nil
		}
		return mod, nil
	case "**":
		return floatPow(x, y)
	}
	return nil, unsupportedOperands(op, x, y)
}

// floatDivMod is CPython's _float_div_mod.
func floatDivMod(vx, wx float64) (floordiv, mod float64) {
	mod = math.Mod(vx, wx)
	div := (vx - mod) / wx
	if mod != 0 {
		if (wx < 0) != (mod < 0) {
			mod += wx
			div -= 1.0
		}
	} else {
		mod = math.Copysign(0, wx)
	}
	if div != 0 {
		floordiv = math.Floor(div)
		if div-floordiv > 0.5 {
			floordiv += 1.0
		}
	} else {
		floordiv = math.Copysign(0, vx/wx)
	}
	return floordiv, mod
}

func isOddInteger(f float64) bool {
	return math.Abs(math.Mod(f, 2)) == 1
}

// floatPow is CPython 3.12's float_pow.
func floatPow(iv, iw float64) (interface{}, error) {
	switch {
	case iw == 0:
		return 1.0, nil
	case math.IsNaN(iv):
		return iv, nil
	case math.IsNaN(iw):
		if iv == 1.0 {
			return 1.0, nil
		}
		return iw, nil
	case math.IsInf(iw, 0):
		iv = math.Abs(iv)
		if iv == 1.0 {
			return 1.0, nil
		}
		if (iw > 0) == (iv > 1.0) {
			return math.Abs(iw), nil
		}
		return 0.0, nil
	case math.IsInf(iv, 0):
		odd := isOddInteger(iw)
		if iw > 0 {
			if odd {
				return iv, nil
			}
			return math.Abs(iv), nil
		}
		if odd {
			return math.Copysign(0, iv), nil
		}
		return 0.0, nil
	case iv == 0:
		if iw < 0 {
			return nil, pyErr("ZeroDivisionError", "0.0 cannot be raised to a negative power")
		}
		if isOddInteger(iw) {
			return iv, nil
		}
		return 0.0, nil
	}
	negate := false
	if iv < 0 {
		if iw != math.Floor(iw) {
			return nil, unsupportedErr("a negative number raised to a fractional power (Python's result is complex)")
		}
		negate = isOddInteger(iw)
		iv = -iv
	}
	if iv == 1.0 {
		if negate {
			return -1.0, nil
		}
		return 1.0, nil
	}
	r, err := exactPow(iv, iw)
	if err != nil {
		return nil, err
	}
	if negate {
		r = -r
	}
	return r, nil
}

// numCmp compares two numbers exactly; unordered is true for a NaN.
func numCmp(a, b interface{}) (c int, unordered bool) {
	fa, aF := a.(float64)
	fb, bF := b.(float64)
	if aF && math.IsNaN(fa) || bF && math.IsNaN(fb) {
		return 0, true
	}
	switch {
	case aF && bF:
		switch {
		case fa < fb:
			return -1, false
		case fa > fb:
			return 1, false
		}
		return 0, false
	case !aF && !bF:
		x, _ := asInt(a)
		y, _ := asInt(b)
		return x.Cmp(y), false
	}
	toBig := func(v interface{}) *big.Float {
		if f, ok := v.(float64); ok {
			if math.IsInf(f, 0) {
				return new(big.Float).SetInf(f < 0)
			}
			return new(big.Float).SetFloat64(f)
		}
		n, _ := asInt(v)
		return new(big.Float).SetPrec(uint(n.BitLen()) + 64).SetInt(n)
	}
	return toBig(a).Cmp(toBig(b)), false
}

func eq(a, b interface{}) bool {
	if isNumber(a) && isNumber(b) {
		c, un := numCmp(a, b)
		return !un && c == 0
	}
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		return ok && x == y
	case nil:
		return b == nil
	case pyEllipsis:
		_, ok := b.(pyEllipsis)
		return ok
	case pyList:
		y, ok := b.(pyList)
		return ok && seqEq(x, y)
	case pyTuple:
		y, ok := b.(pyTuple)
		return ok && seqEq(x, y)
	case *pyDict:
		y, ok := b.(*pyDict)
		if !ok || len(x.keys) != len(y.keys) {
			return false
		}
		for i, k := range x.keys {
			v, found, err := y.get(k)
			if err != nil || !found || !eq(x.vals[i], v) {
				return false
			}
		}
		return true
	}
	return false
}

func seqEq(x, y []interface{}) bool {
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if !eq(x[i], y[i]) {
			return false
		}
	}
	return true
}

func compare(op string, a, b interface{}) (bool, error) {
	if op != "is" && op != "is not" {
		if err := checkCompare(a, b); err != nil {
			return false, err
		}
	}
	switch op {
	case "==":
		return eq(a, b), nil
	case "!=":
		return !eq(a, b), nil
	case "in", "not in":
		r, err := contains(b, a)
		if op == "not in" {
			r = !r
		}
		return r, err
	case "is", "is not":
		var r bool
		switch {
		case a == nil || b == nil:
			r = a == nil && b == nil
		case isBool(a) || isBool(b):
			r = isBool(a) && isBool(b) && a.(bool) == b.(bool)
		default:
			return false, unsupportedErr("'%s' between a %s and a %s (only None, True and False have a fixed identity)", op, typeName(a), typeName(b))
		}
		if op == "is not" {
			r = !r
		}
		return r, nil
	}
	return order(op, a, b)
}

func isBool(v interface{}) bool {
	_, ok := v.(bool)
	return ok
}

func order(op string, a, b interface{}) (bool, error) {
	test := func(c int) bool {
		switch op {
		case "<":
			return c < 0
		case "<=":
			return c <= 0
		case ">":
			return c > 0
		}
		return c >= 0
	}
	if isNumber(a) && isNumber(b) {
		c, un := numCmp(a, b)
		return !un && test(c), nil
	}
	switch x := a.(type) {
	case string:
		if y, ok := b.(string); ok {
			return test(strings.Compare(x, y)), nil
		}
	case pyList:
		if y, ok := b.(pyList); ok {
			return seqOrder(op, x, y, test)
		}
	case pyTuple:
		if y, ok := b.(pyTuple); ok {
			return seqOrder(op, x, y, test)
		}
	}
	return false, pyErr("TypeError", "'%s' not supported between instances of '%s' and '%s'", op, typeName(a), typeName(b))
}

func seqOrder(op string, x, y []interface{}, test func(int) bool) (bool, error) {
	for i := 0; i < len(x) && i < len(y); i++ {
		if !eq(x[i], y[i]) {
			return order(op, x[i], y[i])
		}
	}
	switch {
	case len(x) < len(y):
		return test(-1), nil
	case len(x) > len(y):
		return test(1), nil
	}
	return test(0), nil
}

func contains(container, item interface{}) (bool, error) {
	switch c := container.(type) {
	case string:
		s, ok := item.(string)
		if !ok {
			return false, pyErr("TypeError", "'in <string>' requires string as left operand, not %s", typeName(item))
		}
		return strings.Contains(c, s), nil
	case pyList:
		return seqContains(c, item), nil
	case pyTuple:
		return seqContains(c, item), nil
	case *pyDict:
		_, found, err := c.get(item)
		return found, err
	}
	return false, pyErr("TypeError", "argument of type '%s' is not iterable", typeName(container))
}

func seqContains(seq []interface{}, item interface{}) bool {
	for _, v := range seq {
		if eq(v, item) {
			return true
		}
	}
	return false
}

// dictKey is hashKey of a key whose work (workOf) is bounded: a tuple
// that repeats a long str (('a'*10**6,)*2**20) would make a huge one.
func dictKey(k interface{}) (string, error) {
	if _, ok := k.(pyTuple); ok && workOf(k, maxWork) > maxWork {
		return "", unsupportedErr("a dict key whose text is over %d bytes is too large", maxWork)
	}
	return hashKey(k)
}

// workOf estimates the work of comparing or hashing v: one for each value
// it holds at any depth plus the bytes of its strs, stopping past limit.
func workOf(v interface{}, limit int) int {
	switch x := v.(type) {
	case string:
		return len(x) + 1
	case pyList, pyTuple:
		var items []interface{}
		if l, ok := x.(pyList); ok {
			items = l
		} else {
			items = x.(pyTuple)
		}
		n := 1
		for _, item := range items {
			if n += workOf(item, limit-n); n > limit {
				return n
			}
		}
		return n
	case *pyDict:
		n := 1
		for i, k := range x.keys {
			if n += workOf(k, limit-n) + workOf(x.vals[i], limit-n); n > limit {
				return n
			}
		}
		return n
	}
	return 1
}

// hasNaN reports a NaN float inside a list, tuple or dict, which Python
// compares by identity first (a list holding one NaN equals itself), as
// gottp, which has no identities, can't.
func hasNaN(v interface{}, top bool) bool {
	switch x := v.(type) {
	case float64:
		return !top && math.IsNaN(x)
	case pyList:
		for _, item := range x {
			if hasNaN(item, false) {
				return true
			}
		}
	case pyTuple:
		for _, item := range x {
			if hasNaN(item, false) {
				return true
			}
		}
	case *pyDict:
		for i := range x.keys {
			if hasNaN(x.keys[i], false) || hasNaN(x.vals[i], false) {
				return true
			}
		}
	}
	return false
}

// checkCompare refuses a comparison whose work is unbounded (two tuples
// that each repeat a long str) or whose result depends on identity (a NaN
// in a container).
func checkCompare(a, b interface{}) error {
	if workOf(a, maxWork)+workOf(b, maxWork) > maxWork {
		return unsupportedErr("comparing values whose text is over %d bytes", maxWork)
	}
	if hasNaN(a, true) || hasNaN(b, true) {
		return unsupportedErr("comparing a list, tuple or dict that holds a NaN (Python compares its items by identity first)")
	}
	return nil
}

// hashKey is a dict key's identity: keys Python finds equal (1, 1.0 and
// True) have the same one.
func hashKey(k interface{}) (string, error) {
	switch x := k.(type) {
	case string:
		return "s" + x, nil
	case nil:
		return "N", nil
	case bool, *big.Int:
		n, _ := asInt(x)
		return "i" + n.String(), nil
	case float64:
		switch {
		case math.IsNaN(x):
			return "", unsupportedErr("a NaN dict key")
		case math.IsInf(x, 0):
			return "f" + strconv.FormatFloat(x, 'g', -1, 64), nil
		case x == math.Trunc(x):
			n, _ := new(big.Float).SetFloat64(x).Int(nil)
			return "i" + n.String(), nil
		}
		return "f" + strconv.FormatFloat(x, 'g', -1, 64), nil
	case pyTuple:
		var b strings.Builder
		b.WriteString("t")
		for _, item := range x {
			h, err := hashKey(item)
			if err != nil {
				return "", err
			}
			b.WriteString(strconv.Itoa(len(h)))
			b.WriteByte(':')
			b.WriteString(h)
		}
		return b.String(), nil
	}
	return "", pyErr("TypeError", "unhashable type: '%s'", typeName(k))
}

const maxIndex = 1 << 62

// indexOf reads a subscript index: an int or a bool.
func indexOf(v interface{}) (int64, bool, error) {
	n, ok := asInt(v)
	if !ok {
		return 0, false, nil
	}
	if !n.IsInt64() || n.Int64() > maxIndex || n.Int64() < -maxIndex {
		return 0, true, pyErr("IndexError", "cannot fit 'int' into an index-sized integer")
	}
	return n.Int64(), true, nil
}

func subscriptValue(v, idx interface{}) (interface{}, error) {
	var seq []interface{}
	kind := ""
	switch x := v.(type) {
	case string:
		if s, ok := idx.(sliceValue); ok {
			runes := []rune(x)
			items := make([]interface{}, len(runes))
			for i, r := range runes {
				items[i] = r
			}
			out, err := sliceSeq(items, s)
			if err != nil {
				return nil, err
			}
			rs := make([]rune, len(out))
			for i, r := range out {
				rs[i] = r.(rune)
			}
			return string(rs), nil
		}
		i, ok, err := indexOf(idx)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, pyErr("TypeError", "string indices must be integers, not '%s'", typeName(idx))
		}
		runes := []rune(x)
		if i < 0 {
			i += int64(len(runes))
		}
		if i < 0 || i >= int64(len(runes)) {
			return nil, pyErr("IndexError", "string index out of range")
		}
		return string(runes[i]), nil
	case pyList:
		seq, kind = x, "list"
	case pyTuple:
		seq, kind = x, "tuple"
	case *pyDict:
		if _, ok := idx.(sliceValue); ok {
			return nil, pyErr("TypeError", "unhashable type: 'slice'")
		}
		r, found, err := x.get(idx)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, pyErr("KeyError", "%s", reprOf(idx))
		}
		return r, nil
	default:
		return nil, pyErr("TypeError", "'%s' object is not subscriptable", typeName(v))
	}
	if s, ok := idx.(sliceValue); ok {
		out, err := sliceSeq(seq, s)
		if err != nil {
			return nil, err
		}
		if kind == "tuple" {
			return pyTuple(out), nil
		}
		return pyList(out), nil
	}
	i, ok, err := indexOf(idx)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, pyErr("TypeError", "%s indices must be integers or slices, not %s", kind, typeName(idx))
	}
	if i < 0 {
		i += int64(len(seq))
	}
	if i < 0 || i >= int64(len(seq)) {
		return nil, pyErr("IndexError", "%s index out of range", kind)
	}
	return seq[i], nil
}

// sliceSeq is CPython's PySlice_Unpack and PySlice_AdjustIndices.
func sliceSeq(seq []interface{}, s sliceValue) ([]interface{}, error) {
	bound := func(v interface{}) (int64, error) {
		n, ok := asInt(v)
		if !ok {
			return 0, pyErr("TypeError", "slice indices must be integers or None or have an __index__ method")
		}
		switch {
		case n.Cmp(big.NewInt(maxIndex)) > 0:
			return maxIndex, nil
		case n.Cmp(big.NewInt(-maxIndex)) < 0:
			return -maxIndex, nil
		}
		return n.Int64(), nil
	}
	step := int64(1)
	if s.step != nil {
		var err error
		if step, err = bound(s.step); err != nil {
			return nil, err
		}
		if step == 0 {
			return nil, pyErr("ValueError", "slice step cannot be zero")
		}
	}
	var start, stop int64
	if s.lo == nil {
		start = 0
		if step < 0 {
			start = maxIndex
		}
	} else {
		var err error
		if start, err = bound(s.lo); err != nil {
			return nil, err
		}
	}
	if s.hi == nil {
		stop = maxIndex
		if step < 0 {
			stop = -maxIndex
		}
	} else {
		var err error
		if stop, err = bound(s.hi); err != nil {
			return nil, err
		}
	}
	n := int64(len(seq))
	adjust := func(i int64) int64 {
		if i < 0 {
			i += n
			if i < 0 {
				if step < 0 {
					return -1
				}
				return 0
			}
		} else if i >= n {
			if step < 0 {
				return n - 1
			}
			return n
		}
		return i
	}
	start, stop = adjust(start), adjust(stop)
	out := []interface{}{}
	if step > 0 {
		for i := start; i < stop; i += step {
			out = append(out, seq[i])
		}
	} else {
		for i := start; i > stop; i += step {
			out = append(out, seq[i])
		}
	}
	return out, nil
}

// pyStrOf is Python's str() of an internal value.
func pyStrOf(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case *big.Int:
		return x.String()
	}
	return reprOf(v)
}

// reprOf is Python's repr() of an internal value.
func reprOf(v interface{}) string {
	switch x := v.(type) {
	case string:
		return stringRepr(x)
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case *big.Int:
		return x.String()
	case float64:
		return floatRepr(x)
	case pyList:
		return "[" + joinRepr(x) + "]"
	case pyTuple:
		if len(x) == 1 {
			return "(" + reprOf(x[0]) + ",)"
		}
		return "(" + joinRepr(x) + ")"
	case *pyDict:
		parts := make([]string, len(x.keys))
		for i, k := range x.keys {
			parts[i] = reprOf(k) + ": " + reprOf(x.vals[i])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case pyEllipsis:
		return "Ellipsis"
	}
	return fmt.Sprintf("%v", v)
}

func joinRepr(items []interface{}) string {
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = reprOf(item)
	}
	return strings.Join(parts, ", ")
}

// asciiOf is Python's ascii() of a repr: every non-ASCII character
// escaped.
func asciiOf(repr string) string {
	var b strings.Builder
	for _, r := range repr {
		switch {
		case r < 0x80:
			b.WriteRune(r)
		case r <= 0xff:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	return b.String()
}

// sizeOf estimates the length of v's repr, stopping past limit: the
// bound that keeps a result's text (an argument's str(), an f-string
// field) small.
func sizeOf(v interface{}, limit int) int {
	switch x := v.(type) {
	case string:
		return len(x) + 2
	case *big.Int:
		return x.BitLen()/3 + 2
	case pyList, pyTuple:
		var items []interface{}
		if l, ok := x.(pyList); ok {
			items = l
		} else {
			items = x.(pyTuple)
		}
		n := 2
		for _, item := range items {
			n += sizeOf(item, limit) + 2
			if n > limit {
				return n
			}
		}
		return n
	case *pyDict:
		n := 2
		for i, k := range x.keys {
			n += sizeOf(k, limit) + sizeOf(x.vals[i], limit) + 4
			if n > limit {
				return n
			}
		}
		return n
	}
	return 24
}

// unhashKind is the type Python's hash() of v names in its TypeError
// ("list" or "dict"; for a tuple, the first it holds at any depth), ""
// for a hashable value (Call.Unhashable).
func unhashKind(v interface{}) string {
	switch x := v.(type) {
	case pyList:
		return "list"
	case *pyDict:
		return "dict"
	case pyTuple:
		for _, item := range x {
			if k := unhashKind(item); k != "" {
				return k
			}
		}
	}
	return ""
}

// checkSize refuses a value whose text would be over maxSeqLen.
func checkSize(v interface{}) error {
	if sizeOf(v, maxSeqLen) > maxSeqLen {
		return unsupportedErr("a value whose text is over %d bytes is too large", maxSeqLen)
	}
	return nil
}

func exportInt(n *big.Int) interface{} {
	if n.IsInt64() && int64(int(n.Int64())) == n.Int64() {
		return int(n.Int64())
	}
	return new(big.Int).Set(n)
}

// exportValue converts an internal value to a call's value form (see
// Call.Args); tuple reports a tuple at the top.
func exportValue(v interface{}) (out interface{}, tuple bool, err error) {
	switch x := v.(type) {
	case string, bool, nil, float64:
		return v, false, nil
	case *big.Int:
		return exportInt(x), false, nil
	case pyList, pyTuple:
		var src []interface{}
		if l, ok := x.(pyList); ok {
			src = l
		} else {
			src, tuple = x.(pyTuple), true
		}
		items := make([]interface{}, len(src))
		for i, item := range src {
			if items[i], _, err = exportValue(item); err != nil {
				return nil, false, err
			}
		}
		return items, tuple, nil
	case *pyDict:
		m := make(map[string]interface{}, len(x.keys))
		for i, k := range x.keys {
			// A call's dict has str keys: a key that isn't a str is
			// Python's str() of it ({True: 1} is {'True': 1}), unless
			// that is another key's ({1: 'a', '1': 'b'}), which gottp
			// can't keep apart.
			ks, ok := k.(string)
			if !ok {
				if err := checkStrDigits(k); err != nil {
					return nil, false, err
				}
				ks = pyStrOf(k)
				for _, other := range x.keys {
					if os, isStr := other.(string); isStr && os == ks {
						return nil, false, unsupportedErr("a dict with the keys %s and %s, whose text is the same", reprOf(k), reprOf(other))
					}
				}
			}
			if m[ks], _, err = exportValue(x.vals[i]); err != nil {
				return nil, false, err
			}
		}
		return m, false, nil
	}
	if _, ok := v.(pyEllipsis); ok {
		return nil, false, unsupportedErr("Ellipsis (...) as a value")
	}
	return nil, false, unsupportedErr("a %s value", typeName(v))
}

// evalArg evaluates one argument's expression text to an internal value.
func evalArg(text string) (interface{}, error) {
	n, err := parseExpr(text, false)
	if err != nil {
		return nil, err
	}
	return (&evaluator{}).eval(n)
}
