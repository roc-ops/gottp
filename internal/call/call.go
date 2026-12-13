// Package call reads function calls the way Python TTP 0.10.1's
// get_attributes (ttp/utils/get_attributes.py) does, for every scope that
// takes them: match variables, group attributes and functions=/chain=,
// input functions and output functions.
//
// A chain such as `contains("vlan") | upper | split(".")` is split on every
// "|", quotes or not, as TTP splits it (a "|" inside quotes breaks the call
// in two; see QuotedPipes). Each call is read with TTP's regular expression
// for a call, `^(?P<name>\S+?)\s?(\((?P<options>.*)\))?$`, and its options
// are evaluated as Python call arguments: positional values, then keyword
// arguments, each a Python literal. A bare name is its own text, and true,
// false and none in any case are True, False and None (TTP's _UndefSubst).
//
// Calls are read once, when a template compiles; the runtime runs the
// parsed calls.
package call

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/pyunicode"
	"github.com/roc-ops/gottp/internal/variable"
)

// Call is one function call of a chain.
type Call struct {
	// Name is the function's name.
	Name string
	// Text is the call as written, trimmed.
	Text string
	// Args are the positional arguments as Python values: string, int,
	// float64, bool, nil (None), []interface{} (a list or tuple) or
	// map[string]interface{} (a dict).
	Args []interface{}
	// Kwargs are the keyword arguments in the order written.
	Kwargs []Kwarg

	// Strs are Args as strings (Python's str()), the form gottp's
	// functions take their arguments in.
	Strs []string
	// KwargStrs maps each keyword argument to its value as a string; nil
	// when the call has none.
	KwargStrs map[string]interface{}
	// Notes describe the arguments that are bare words Python fails to
	// evaluate (auto-decision, 10.0.0.1), which are passed as their raw
	// text (see Parse); BareWords are those arguments.
	Notes     []string
	BareWords []string

	// strArg[i] is true when Args[i] is a string, which a template
	// variable of that name replaces (ResolvedStrs).
	strArg []bool
	// tupleArg[i] is true when Args[i] is a tuple literal; nil when no
	// argument is one.
	tupleArg []bool
	// unhashArg[i] is the type Python's hash() of Args[i] names in its
	// TypeError ("list" or "dict"; for a tuple, one it holds), "" for a
	// hashable argument; nil when every argument is hashable.
	unhashArg []string
}

// Tuple is a tuple argument where a function tells it from a list: its
// Python type name is "tuple" and its str() is "(a, b)" ("(a,)" for one
// item). Args holds a tuple as a []interface{}; TupleArgs wraps it.
type Tuple []interface{}

// TupleArgs returns args (Args, or a copy of them with template variables
// resolved) with each argument that is a tuple literal as a Tuple, for the
// functions whose result or error names the argument's type (#412). It
// returns args itself when no argument is a tuple.
func (c *Call) TupleArgs(args []interface{}) []interface{} {
	if c.tupleArg == nil {
		return args
	}
	var out []interface{}
	for i, a := range args {
		l, ok := a.([]interface{})
		if !ok || !c.IsTuple(i) {
			continue
		}
		if out == nil {
			out = append([]interface{}{}, args...)
		}
		out[i] = Tuple(l)
	}
	if out == nil {
		return args
	}
	return out
}

// IsTuple reports whether positional argument i is a tuple: a list and a
// tuple are both []interface{} in Args.
func (c *Call) IsTuple(i int) bool {
	return i >= 0 && i < len(c.tupleArg) && c.tupleArg[i]
}

// Unhashable returns the type Python's hash() of positional argument i
// names in its TypeError: "list" or "dict" for a list or a dict literal,
// and for a tuple one it holds at any depth (("a", ["b"]) is "list"); ""
// for a hashable argument.
func (c *Call) Unhashable(i int) string {
	if i >= 0 && i < len(c.unhashArg) {
		return c.unhashArg[i]
	}
	return ""
}

// Resolvable reports whether positional argument i is a string that a
// template variable of that name replaces (ResolvedStrs).
func (c *Call) Resolvable(i int) bool {
	return i >= 0 && i < len(c.strArg) && c.strArg[i]
}

// Kwarg is one keyword argument.
type Kwarg struct {
	Key   string
	Value interface{}
}

// Kwarg returns the value of keyword argument key.
func (c *Call) Kwarg(key string) (interface{}, bool) {
	for _, kw := range c.Kwargs {
		if kw.Key == key {
			return kw.Value, true
		}
	}
	return nil, false
}

// ResolvedStrs returns Strs with every string argument that names one of
// vars replaced by that variable's value as a string, as gottp has always
// resolved function arguments. It returns Strs itself when nothing is
// replaced.
func (c *Call) ResolvedStrs(vars map[string]interface{}) []string {
	if len(vars) == 0 {
		return c.Strs
	}
	var out []string
	for i, s := range c.Strs {
		if !c.strArg[i] {
			continue
		}
		v, ok := vars[s]
		if !ok {
			continue
		}
		if out == nil {
			out = append([]string(nil), c.Strs...)
		}
		out[i] = fmt.Sprintf("%v", v)
	}
	if out == nil {
		return c.Strs
	}
	return out
}

// ResolvedArgs is ResolvedStrs followed by each keyword argument as
// "key=value", the form input, output and group functions take keyword
// arguments in.
func (c *Call) ResolvedArgs(vars map[string]interface{}) []string {
	args := c.ResolvedStrs(vars)
	if len(c.Kwargs) == 0 {
		return args
	}
	out := make([]string, 0, len(args)+len(c.Kwargs))
	out = append(out, args...)
	for _, kw := range c.Kwargs {
		out = append(out, kw.Key+"="+Str(kw.Value))
	}
	return out
}

// KwargValues maps each keyword argument to its Python value; nil when the
// call has none.
func (c *Call) KwargValues() map[string]interface{} {
	if len(c.Kwargs) == 0 {
		return nil
	}
	m := make(map[string]interface{}, len(c.Kwargs))
	for _, kw := range c.Kwargs {
		m[kw.Key] = kw.Value
	}
	return m
}

// Split splits a chain on every "|", as TTP's get_attributes does
// (`line.split("|")`, quotes or not), and returns the trimmed, non-empty
// parts.
func Split(chain string) []string {
	var parts []string
	for _, part := range strings.Split(chain, "|") {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

// ParseChain splits chain (Split) and parses each call.
func ParseChain(chain string) ([]*Call, error) {
	parts := Split(chain)
	calls := make([]*Call, 0, len(parts))
	for _, part := range parts {
		c, err := Parse(part)
		if err != nil {
			return nil, err
		}
		calls = append(calls, c)
	}
	return calls, nil
}

// Name returns the name TTP reads from one call, without evaluating its
// arguments; "" if text is not a call.
func Name(text string) string {
	name, _, _, ok := splitCall(strings.TrimSpace(text))
	if !ok {
		return ""
	}
	return name
}

// ArgsText returns the text between the parentheses of one call, as
// written, trimmed; "" if text is not a call or has no arguments.
func ArgsText(text string) string {
	_, options, _, ok := splitCall(strings.TrimSpace(text))
	if !ok {
		return ""
	}
	return strings.TrimSpace(options)
}

// NameArg reports whether positional argument i, as written, is a bare
// name (H, or (H)), which Parse reads as its own text ("H"), as Python
// TTP's get_attributes does. It is false for a string literal, any other
// expression, and when a *x argument is written (its positions aren't in
// the text).
func (c *Call) NameArg(i int) bool {
	s := ArgsText(c.Text)
	spans, err := splitArgs(s)
	if err != nil {
		return false
	}
	pos := 0
	for _, sp := range spans {
		raw := s[sp.start:sp.end]
		if strings.HasPrefix(raw, "*") {
			return false
		}
		if variable.IdentStartAt(raw, 0) {
			k := skipSpace(raw, variable.IdentEnd(raw, 0))
			if k < len(raw) && raw[k] == '=' && (k+1 >= len(raw) || raw[k+1] != '=') {
				continue // a keyword argument
			}
		}
		if pos == i {
			n, err := parseExpr(raw, false)
			if err != nil {
				return false
			}
			name, ok := n.(nameNode)
			if !ok {
				return false
			}
			v, err := resolveName(name.name)
			_, isStr := v.(string)
			return err == nil && isStr
		}
		pos++
	}
	return false
}

// Parse parses one call (a part of a chain, see Split). It fails on text
// that doesn't fit TTP's call syntax and on broken argument syntax (an
// unterminated quote, unbalanced brackets; see parseArgs), on an argument
// Python TTP fails to evaluate and on one gottp doesn't evaluate. An
// argument that is a Python expression is evaluated (#272); a bare word
// such as auto-decision that Python TTP fails to evaluate is passed as
// its raw text and described in Notes.
func Parse(text string) (*Call, error) {
	text = strings.TrimSpace(text)
	name, options, hasOptions, ok := splitCall(text)
	if !ok {
		return nil, fmt.Errorf("cannot read function call %q", text)
	}
	c := &Call{Name: name, Text: text}
	if hasOptions && options != "" {
		args, tuples, unhash, kwargs, notes, bare, err := parseArgs(text, len(text)-1-len(options), options)
		if err != nil {
			return nil, fmt.Errorf("cannot read the arguments of %q: %w", text, err)
		}
		c.Args, c.tupleArg, c.unhashArg, c.Kwargs, c.Notes, c.BareWords = args, tuples, unhash, kwargs, notes, bare
	}
	c.derive()
	return c, nil
}

// WithArgs returns a copy of c with the positional arguments args and the
// keyword arguments kwargs. The first len(c.Args) of args keep their
// tuple marks and Unhashable types; the others are no tuples. An argument i with literal[i]
// true is never replaced by a template variable (ResolvedStrs).
func (c *Call) WithArgs(args []interface{}, kwargs []Kwarg, literal []bool) *Call {
	n := &Call{Name: c.Name, Text: c.Text, Args: args, Kwargs: kwargs, Notes: c.Notes, BareWords: c.BareWords}
	for i := range args {
		if c.IsTuple(i) {
			if n.tupleArg == nil {
				n.tupleArg = make([]bool, len(args))
			}
			n.tupleArg[i] = true
		}
		if k := c.Unhashable(i); k != "" {
			if n.unhashArg == nil {
				n.unhashArg = make([]string, len(args))
			}
			n.unhashArg[i] = k
		}
	}
	n.derive()
	for i, lit := range literal {
		if lit && i < len(n.strArg) {
			n.strArg[i] = false
		}
	}
	return n
}

// derive sets the fields read from Args and Kwargs.
func (c *Call) derive() {
	if len(c.Args) > 0 {
		c.Strs = make([]string, len(c.Args))
		c.strArg = make([]bool, len(c.Args))
		for i, a := range c.Args {
			if l, ok := a.([]interface{}); ok && c.IsTuple(i) {
				// Python's str() of a tuple: "('a',)" (#412).
				a = Tuple(l)
			}
			c.Strs[i] = Str(a)
			_, c.strArg[i] = a.(string)
		}
	}
	if len(c.Kwargs) > 0 {
		c.KwargStrs = make(map[string]interface{}, len(c.Kwargs))
		for _, kw := range c.Kwargs {
			c.KwargStrs[kw.Key] = Str(kw.Value)
		}
	}
}

// splitCall matches text against TTP's call expression
// `^(?P<name>\S+?)\s?(\((?P<options>.*)\))?$` (Python re: "." doesn't
// match a newline). The name is the shortest run of non-space characters
// after which the rest is empty or, after at most one space, "(...)".
func splitCall(text string) (name, options string, hasOptions, ok bool) {
	n := len(text)
	if n == 0 {
		return "", "", false, false
	}
	// lastNL is the last newline before the final character: the options
	// may not span one.
	lastNL := -1
	if n > 1 {
		lastNL = strings.LastIndexByte(text[:n-1], '\n')
	}
	closes := text[n-1] == ')'
	for k := 1; k <= n; k++ {
		if isSpace(text[k-1]) {
			return "", "", false, false
		}
		if k == n {
			return text, "", false, true
		}
		if !closes {
			continue
		}
		for _, open := range [2]int{k + 1, k} { // \s? is greedy: one space first
			if open == k+1 && !isSpace(text[k]) {
				continue
			}
			if open < n-1 && text[open] == '(' && lastNL < open+1 {
				return text[:k], text[open+1 : n-1], true, true
			}
		}
	}
	return "", "", false, false
}

func isSpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '\f', '\v':
		return true
	}
	return false
}

// parseArgs evaluates options as Python call arguments, as TTP does with
// eval("_get_args_kwargs(" + options + ")"). A literal is read as Python
// reads it, with bare names read as TTP's _UndefSubst reads them; any other
// argument is evaluated as a Python expression (evalArg), *x and **x
// unpacking included. A bare word such as auto-decision or 10.0.0.1, which
// Python fails to evaluate, is passed as its raw text, with a note (Notes).
// Everything else that Python fails on, and every expression gottp doesn't
// evaluate, is an error, as are call syntax that no Python call has (an
// unterminated string, unbalanced brackets, an empty argument, a
// positional argument after a keyword argument, a repeated keyword
// argument) and literals nested too deeply. text is the whole call and off
// is the offset of options in it, for the notes. tuples[i] is true when
// args[i] is a tuple; tuples is nil when none is.
func parseArgs(text string, off int, s string) (args []interface{}, tuples []bool, unhash []string, kwargs []Kwarg, notes, bare []string, err error) {
	segs, err := splitArgs(s)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	sawDoubleStar := false
	addArg := func(v interface{}, tuple bool, kind string) {
		if tuple {
			for len(tuples) < len(args) {
				tuples = append(tuples, false)
			}
			tuples = append(tuples, true)
		}
		if kind != "" {
			for len(unhash) < len(args) {
				unhash = append(unhash, "")
			}
			unhash = append(unhash, kind)
		}
		args = append(args, v)
	}
	// starKeys are the keyword arguments a **x gave.
	starKeys := map[string]bool{}
	addKwarg := func(key string, v interface{}, fromStar bool) error {
		for _, kw := range kwargs {
			if kw.Key == key {
				if fromStar || starKeys[key] {
					return fmt.Errorf("keyword argument %s is given twice: Python TTP fails with TypeError: _get_args_kwargs() got multiple values for keyword argument '%s', and exits", key, key)
				}
				return fmt.Errorf("keyword argument repeated: %s", key)
			}
		}
		kwargs = append(kwargs, Kwarg{Key: key, Value: v})
		if fromStar {
			starKeys[key] = true
		}
		return nil
	}
	for _, seg := range segs {
		i := seg.start
		key, star := "", ""
		switch {
		case strings.HasPrefix(s[i:seg.end], "**"):
			star, i = "**", skipSpace(s, i+2)
		case s[i] == '*':
			star, i = "*", skipSpace(s, i+1)
		case variable.IdentStartAt(s, i):
			j := variable.IdentEnd(s, i)
			k := skipSpace(s, j)
			if k < seg.end && s[k] == '=' && (k+1 >= seg.end || s[k+1] != '=') {
				key = s[i:j]
				i = skipSpace(s, k+1)
				if i >= seg.end {
					return nil, nil, nil, nil, nil, nil, fmt.Errorf("keyword argument %s has no value", key)
				}
			}
		}
		if i >= seg.end {
			return nil, nil, nil, nil, nil, nil, fmt.Errorf("argument %s is not valid Python (SyntaxError: invalid syntax): Python TTP fails to read it and exits", s[seg.start:seg.end])
		}
		raw := s[i:seg.end]
		if star == "" && key == "" && sawDoubleStar {
			return nil, nil, nil, nil, nil, nil, fmt.Errorf("positional argument follows keyword argument unpacking")
		}
		if star == "" && key == "" && len(kwargs) > 0 {
			return nil, nil, nil, nil, nil, nil, fmt.Errorf("positional argument follows keyword argument")
		}
		if star == "*" && sawDoubleStar {
			return nil, nil, nil, nil, nil, nil, fmt.Errorf("iterable argument unpacking follows keyword argument unpacking")
		}
		val, err := evalArg(raw)
		if err == nil {
			err = checkSize(val)
		}
		if err != nil {
			var ee *exprError
			if !errors.As(err, &ee) {
				return nil, nil, nil, nil, nil, nil, fmt.Errorf("argument %s: %w", raw, err)
			}
			if errors.Is(err, variable.ErrBytesLiteral) {
				return nil, nil, nil, nil, nil, nil, fmt.Errorf("argument %s: %w", raw, err)
			}
			setText := star == "" && ee.kind == errUnsupported && ee.msg == errSetDisplay && strings.HasPrefix(raw, "{")
			// sformat's format string written without quotes, which
			// Python fails on (Gi{}, {}-{}, vlan{}): gottp formats with
			// its text, as before #272 (the compiler warns that it isn't
			// portable, #401).
			fmtText := star == "" && key == "" && len(args) == 0 && ee.kind != errUnsupported &&
				strings.Contains(raw, "{") && callName(text) == "sformat"
			if star == "" && (ee.kind != errUnsupported && lenientBareWord(raw, ee.kind == errSyntax) || setText || fmtText) {
				// Python TTP fails on it and exits (or, for a set
				// display such as an unquoted format string {x}, passes
				// a set, which its functions fail on); gottp keeps its
				// text, as it always has, and warns.
				switch {
				case setText:
					notes = append(notes, setArgNote(text, raw))
				case fmtText && !lenientBareWord(raw, ee.kind == errSyntax):
					fails := "is not valid Python (" + ee.msg + "): Python TTP fails to read it"
					if ee.kind == errPython {
						fails = "is a Python expression: Python TTP evaluates it, fails with " + ee.msg + ","
					}
					notes = append(notes, fmt.Sprintf(`argument %s of %s %s and exits; gottp uses its text %q. Quote it so that Python TTP reads it too`, raw, text, fails, raw))
				default:
					notes = append(notes, rawArgNote(text, off+i, off+seg.end, raw))
				}
				bare = append(bare, raw)
				if key != "" {
					if err := addKwarg(key, raw, false); err != nil {
						return nil, nil, nil, nil, nil, nil, err
					}
				} else {
					addArg(raw, false, "")
				}
				continue
			}
			return nil, nil, nil, nil, nil, nil, exprArgError(star+raw, ee)
		}
		switch star {
		case "*":
			items, ok := iterate(val)
			if !ok {
				return nil, nil, nil, nil, nil, nil, exprArgError(star+raw, pyErr("TypeError", "_get_args_kwargs() argument after * must be an iterable, not %s", typeName(val)).(*exprError))
			}
			for _, item := range items {
				v, tuple, err := exportValue(item)
				if err != nil {
					return nil, nil, nil, nil, nil, nil, exprArgError(star+raw, err.(*exprError))
				}
				addArg(v, tuple, unhashKind(item))
			}
		case "**":
			d, ok := val.(*pyDict)
			if !ok {
				return nil, nil, nil, nil, nil, nil, exprArgError(star+raw, pyErr("TypeError", "_get_args_kwargs() argument after ** must be a mapping, not %s", typeName(val)).(*exprError))
			}
			for j, k := range d.keys {
				ks, ok := k.(string)
				if !ok {
					return nil, nil, nil, nil, nil, nil, exprArgError(star+raw, pyErr("TypeError", "keywords must be strings").(*exprError))
				}
				v, _, err := exportValue(d.vals[j])
				if err != nil {
					return nil, nil, nil, nil, nil, nil, exprArgError(star+raw, err.(*exprError))
				}
				if err := addKwarg(ks, v, true); err != nil {
					return nil, nil, nil, nil, nil, nil, fmt.Errorf("argument %s: %v", star+raw, err)
				}
			}
			sawDoubleStar = true
		default:
			v, tuple, err := exportValue(val)
			if err != nil {
				return nil, nil, nil, nil, nil, nil, exprArgError(raw, err.(*exprError))
			}
			if key != "" {
				if err := addKwarg(key, v, false); err != nil {
					return nil, nil, nil, nil, nil, nil, err
				}
			} else {
				addArg(v, tuple, unhashKind(val))
			}
		}
	}
	if tuples != nil {
		for len(tuples) < len(args) {
			tuples = append(tuples, false)
		}
	}
	if unhash != nil {
		for len(unhash) < len(args) {
			unhash = append(unhash, "")
		}
	}
	return args, tuples, unhash, kwargs, notes, bare, nil
}

// callName is the name of the call text, the text before its "(".
func callName(text string) string {
	name, _, _ := strings.Cut(text, "(")
	return strings.TrimSpace(name)
}

// exprArgError is the error for an argument that Python fails on or that
// gottp doesn't evaluate.
func exprArgError(raw string, e *exprError) error {
	switch e.kind {
	case errSyntax:
		return fmt.Errorf("argument %s is not valid Python (%s): Python TTP fails to read it and exits", raw, e.msg)
	case errPython:
		return fmt.Errorf("argument %s: Python TTP evaluates it, fails with %s, and exits", raw, e.msg)
	}
	return fmt.Errorf("argument %s is a Python expression that gottp doesn't evaluate: %s. gottp evaluates literals, names, f-strings, operators, comparisons, conditional expressions, subscripts and str methods", raw, e.msg)
}

// identStartBefore returns the start of the ASCII word that ends at s[i],
// i when there is none.
func identStartBefore(s string, i int) int {
	k := i
	for k > 0 && (s[k-1] >= 'a' && s[k-1] <= 'z' || s[k-1] >= 'A' && s[k-1] <= 'Z' || s[k-1] >= '0' && s[k-1] <= '9' || s[k-1] == '_') {
		k--
	}
	return k
}

// argSpan is one argument of a call's options: s[start:end], trimmed.
type argSpan struct{ start, end int }

// splitArgs splits options at the commas outside strings and brackets and
// returns the trimmed arguments. A trailing comma is allowed, as in
// Python. It fails on an unterminated string, unbalanced brackets and an
// empty argument.
func splitArgs(s string) ([]argSpan, error) {
	var spans []argSpan
	var stack []byte
	segStart := 0
	add := func(end int, last bool) error {
		a, b := skipSpace(s, segStart), end
		for b > a && isSpace(s[b-1]) {
			b--
		}
		if a == b {
			if last && (len(spans) > 0 || skipSpace(s, 0) == len(s)) {
				return nil // trailing comma, or no arguments
			}
			return fmt.Errorf("empty argument at offset %d", a)
		}
		spans = append(spans, argSpan{a, b})
		return nil
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\'':
			if k := identStartBefore(s, i); k < i && strings.ContainsAny(s[k:i], "fF") && isPyStringPrefix(s[k:i]) {
				// An f-string's fields may hold strings in its own
				// quotes (PEP 701): f'{'a,b'}'.
				_, end, err := scanString(s, i, s[k:i], 0)
				if err != nil {
					return nil, fmt.Errorf("string starting at offset %d: %w", k, err)
				}
				i = end - 1
				continue
			}
			q := s[i : i+1]
			if strings.HasPrefix(s[i:], strings.Repeat(q, 3)) {
				q = strings.Repeat(q, 3)
			}
			j := i + len(q)
			for ; j < len(s); j++ {
				if s[j] == '\\' {
					j++
					continue
				}
				if strings.HasPrefix(s[j:], q) {
					break
				}
			}
			if j >= len(s) {
				return nil, fmt.Errorf("unterminated string starting at offset %d", i)
			}
			i = j + len(q) - 1
		case '(', '[', '{':
			stack = append(stack, c)
		case ')', ']', '}':
			open := map[byte]byte{')': '(', ']': '[', '}': '{'}[c]
			if len(stack) == 0 || stack[len(stack)-1] != open {
				return nil, fmt.Errorf("unbalanced %q at offset %d", c, i)
			}
			stack = stack[:len(stack)-1]
		case ',':
			if len(stack) == 0 {
				if err := add(i, false); err != nil {
					return nil, err
				}
				segStart = i + 1
			}
		}
	}
	if len(stack) > 0 {
		return nil, fmt.Errorf("unclosed %q", stack[len(stack)-1])
	}
	if err := add(len(s), true); err != nil {
		return nil, err
	}
	return spans, nil
}

// rawArgNote describes a bare word that Python TTP fails to evaluate,
// which gottp passes as its raw text. text[start:end] is the argument in
// the call.
func rawArgNote(text string, start, end int, raw string) string {
	quoted := `"` + strings.ReplaceAll(raw, `\`, `\\`) + `"`
	return fmt.Sprintf(`argument %s of %s is not a Python literal: Python TTP evaluates it as a Python expression and fails; gottp uses its text %q. Quote it, e.g. %s, so that Python TTP reads it too`,
		raw, text, raw, text[:start]+quoted+text[end:])
}

// setArgNote describes an argument that is a Python set display, such as
// an unquoted format string ({x}), which gottp passes as its text.
func setArgNote(text, raw string) string {
	return fmt.Sprintf(`argument %s of %s is a Python set display: Python TTP evaluates it to a set, which its functions fail on; gottp uses its text %q. Quote it so that Python TTP reads it too`, raw, text, raw)
}

// lenientBareWord reports a bare word (isBareWord) that Python fails to
// evaluate (syntax: it fails to parse it) and gottp passes as its text
// with a note, as it always has: text such as auto-decision, N/A, a.b,
// -VM-, 10.0.0.1 or a b. An expression is not one, and fails as it does
// in Python: text with a Python keyword (1 in 2), an operator between
// spaces (x - 1, None + 1, 1 # x), a character no Python expression has
// outside a string (";", "$", "?", "`"), and, when Python parses it, a
// leading operator (-x, ~x) or no name (1.5//0.0, ...-...).
func lenientBareWord(raw string, syntax bool) bool {
	if !isBareWord(raw) || strings.ContainsAny(raw, ";$?`") {
		return false
	}
	if r, _ := utf8.DecodeRuneInString(raw); !syntax && !variable.IsIdentRune(r) {
		return false
	}
	if strings.ContainsAny(raw, " \t\r\n\f") {
		for _, chunk := range strings.Fields(raw) {
			if strings.IndexFunc(chunk, func(r rune) bool { return !variable.IsIdentRune(r) }) >= 0 {
				return false // words and operators between spaces: an expression
			}
		}
	}
	named := false
	for _, w := range strings.FieldsFunc(raw, func(r rune) bool { return !variable.IsIdentRune(r) }) {
		switch {
		case pyKeywords[w] && w != "True" && w != "False" && w != "None":
			return false
		case !variable.IsIdentStartRune([]rune(w)[0]):
		case strings.EqualFold(w, "true"), strings.EqualFold(w, "false"), strings.EqualFold(w, "none"):
		default:
			named = true
		}
	}
	return named || syntax
}

// isBareWord reports an unquoted word such as auto-decision or 10.0.0.1,
// which Python TTP evaluates as an expression of names and numbers
// (auto - decision) and fails on. Text with quotes, brackets or spaces, or
// with only "+" and "*" between its names and numbers (which Python can
// evaluate), isn't one.
func isBareWord(raw string) bool {
	name, other := false, false
	prevIdent := false
	for _, r := range raw {
		switch {
		case strings.ContainsRune(`"'()[]{}`, r):
			return false
		case variable.IsIdentStartRune(r) && !prevIdent:
			name = true
		case variable.IsIdentRune(r), r == '+', r == '*':
		default:
			other = true
		}
		prevIdent = variable.IsIdentRune(r)
	}
	return other && (name || strings.Count(raw, ".") > 1)
}

func skipSpace(s string, i int) int {
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	return i
}

// Str is Python's str() of a value read from a call.
func Str(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int:
		return strconv.Itoa(x)
	case *big.Int:
		return x.String()
	case float64:
		return floatRepr(x)
	}
	return Repr(v)
}

// Repr is Python's repr() of a value read from a call. A dict's keys are
// sorted (the order they were written in isn't kept).
func Repr(v interface{}) string {
	switch x := v.(type) {
	case string:
		return stringRepr(x)
	case []interface{}:
		parts := make([]string, len(x))
		for i, item := range x {
			parts[i] = Repr(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case Tuple:
		parts := make([]string, len(x))
		for i, item := range x {
			parts[i] = Repr(item)
		}
		if len(parts) == 1 {
			return "(" + parts[0] + ",)"
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case map[string]interface{}:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = stringRepr(k) + ": " + Repr(x[k])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case nil, bool, int, *big.Int, float64:
		return Str(v)
	case interface{ PyRepr() string }:
		// An ipaddress object (package pyipaddr).
		return x.PyRepr()
	}
	return fmt.Sprintf("%v", v)
}

// floatRepr is Python's repr() of a float: the shortest digits that read
// back, in fixed notation for exponents -4 to 15 and with ".0" when whole.
func floatRepr(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	e := strconv.FormatFloat(f, 'e', -1, 64) // d.ddde±XX
	mant, expStr, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expStr)
	if exp < -4 || exp >= 16 {
		sign := "+"
		if exp < 0 {
			sign, exp = "-", -exp
		}
		return fmt.Sprintf("%se%s%02d", mant, sign, exp)
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// stringRepr is Python's repr() of a str (unicode_repr in
// Objects/unicodeobject.c).
func stringRepr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == rune(quote):
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x7f || pyunicode.IsPrintable(r):
			b.WriteRune(r)
		// A character str.isprintable rejects is escaped, in the
		// shortest of \xhh, \uhhhh and \Uhhhhhhhh.
		case r <= 0xff:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}

// Broken is a call that a "|" inside quotes breaks into Parts when the
// chain is split (Split).
type Broken struct {
	// Call is the call as written, "|" included.
	Call string
	// Parts are the pieces Split makes of it.
	Parts []string
}

// QuotedPipes returns the calls of chain that a "|" inside quotes breaks
// (#23). Python TTP splits on that "|" too, so gottp does the same and
// warns.
func QuotedPipes(chain string) []Broken {
	if !strings.Contains(chain, "|") {
		return nil
	}
	pieces := strings.Split(chain, "|")
	// joined[i] is true when the "|" after pieces[i] is inside quotes.
	joined := make([]bool, len(pieces))
	any := false
	piece := 0
	var quote byte
	for i := 0; i < len(chain); i++ {
		c := chain[i]
		switch {
		case c == '|':
			if quote != 0 {
				joined[piece] = true
				any = true
			}
			piece++
		case quote != 0 && c == '\\':
			if i+1 < len(chain) && chain[i+1] != '|' {
				i++
			}
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		}
	}
	if !any {
		return nil
	}
	var out []Broken
	for i := 0; i < len(pieces); i++ {
		if !joined[i] {
			continue
		}
		j := i
		for j < len(pieces)-1 && joined[j] {
			j++
		}
		b := Broken{Call: strings.TrimSpace(strings.Join(pieces[i:j+1], "|"))}
		for _, p := range pieces[i : j+1] {
			if p = strings.TrimSpace(p); p != "" {
				b.Parts = append(b.Parts, p)
			}
		}
		out = append(out, b)
		i = j
	}
	return out
}

// QuotedPipeWarning is the compile warning for a call that a "|" inside
// quotes breaks. scope names where the chain is, such as
// `match variable "direction"`.
func QuotedPipeWarning(scope string, b Broken) string {
	parts := make([]string, len(b.Parts))
	for i, p := range b.Parts {
		parts[i] = strconv.Quote(p)
	}
	return fmt.Sprintf(`%s: the "|" inside quotes in %s splits the function chain, as in Python TTP, so %s are read as separate functions; to pass an argument containing "|", define it in <vars> and pass the variable's name`,
		scope, b.Call, strings.Join(parts, " and "))
}

// UnknownWarning is the compile warning for a function name that isn't
// known in its scope (`match variable "v"`, `group "g"`, ...), with TTP's
// suggestions from candidates (Guess). kind names the function kind, such
// as "match variable".
func UnknownWarning(scope, kind, name string, candidates []string) string {
	msg := fmt.Sprintf("%s: unknown %s function %q is skipped", scope, kind, name)
	if similar := Guess(name, candidates); len(similar) > 0 {
		msg += "; the most similar: " + strings.Join(similar, ", ")
	}
	return msg
}

// UnsupportedWarning is the compile warning for a Python TTP function that
// gottp doesn't implement, such as the group function lookup. It has no
// suggestions: the name isn't a typo.
func UnsupportedWarning(scope, kind, name string) string {
	return fmt.Sprintf("%s: %s function %q is a Python TTP function that is not supported by gottp; it is skipped", scope, kind, name)
}

// Lookup finds a function by name in gottp's one lookup order: the
// per-parse overrides (ParseOptions.Functions), then the compile-time
// overrides (CompileOptions.Functions), then the built-in functions.
func Lookup[F any](name string, perParse, compileTime map[string]F, builtin func(string) (F, bool)) (F, bool) {
	if fn, ok := perParse[name]; ok {
		return fn, true
	}
	if fn, ok := compileTime[name]; ok {
		return fn, true
	}
	return builtin(name)
}
