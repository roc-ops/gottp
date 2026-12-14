package variable

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strings"
)

// A python <vars> body is run by Python TTP's load_python_exec with exec.
// LoadPython follows the part of Python exec it can follow exactly
// (#904): it splits the body into Python's statements (a triple-quoted
// string, a bracket or a \ continuation goes on over lines; ; separates
// statements on a line; comments are dropped) and runs
//
//   - name = value and a = b = value, where value is a literal, a name
//     set before, or +, a conditional expression (x if c else y), not,
//     and or or of those;
//   - name += value, for str, numbers, lists and tuples (a list is
//     extended in place, so a name sharing it sees it too);
//   - if, elif and else whose conditions are such values, so a dead
//     block (if False:) sets nothing;
//   - pass, and a bare value (a string is the docstring, __doc__, when it
//     is the first statement).
//
// Any other statement (for, while, def, del, d[k] = v, a, b = 1, 2, k -= 1,
// an if whose condition it can't evaluate, ...) it doesn't run: it is a
// finding (Skipped), with the names it may set (SkippedNames), and a later
// value read from such a name is a finding too (Warnings).

// pyLogical is a logical line of a python body: its first physical line
// (from 1), that line's indentation (a tab to the next multiple of 8) and
// its text, with comments dropped and \ continuations joined.
type pyLogical struct {
	line, indent int
	text         string
}

// pythonLogicalLines splits data into its logical lines, as Python's
// tokenizer does. A string or bracket never closed is a
// *PythonSyntaxError.
func pythonLogicalLines(data string) ([]pyLogical, error) {
	data = strings.ReplaceAll(data, "\r\n", "\n")
	data = strings.ReplaceAll(data, "\r", "\n")
	var out []pyLogical
	var cur strings.Builder
	var curLine, curIndent int
	have := false
	var stack []byte
	var stackLine []int
	lineNo := 1
	atStart := true
	flush := func() {
		if have {
			out = append(out, pyLogical{line: curLine, indent: curIndent, text: strings.TrimSpace(cur.String())})
		}
		cur.Reset()
		have = false
	}
	n := len(data)
	for i := 0; i < n; {
		if atStart {
			atStart = false
			j, width := i, 0
			for j < n && (data[j] == ' ' || data[j] == '\t' || data[j] == '\f') {
				switch data[j] {
				case ' ':
					width++
				case '\t':
					width = (width/8 + 1) * 8
				case '\f':
					width = 0
				}
				j++
			}
			i = j
			if j < n && data[j] != '\n' && data[j] != '#' {
				curLine, curIndent, have = lineNo, width, true
			}
			continue
		}
		c := data[i]
		switch {
		case c == '\n':
			lineNo++
			i++
			if len(stack) > 0 {
				cur.WriteByte('\n')
				continue
			}
			flush()
			atStart = true
			continue
		case c == '#':
			for i < n && data[i] != '\n' {
				i++
			}
			continue
		case c == '\\' && i+1 < n && data[i+1] == '\n':
			// An explicit line join.
			cur.WriteByte(' ')
			lineNo++
			i += 2
			if !have {
				curLine, have = lineNo-1, true
			}
			continue
		case c == '"' || c == '\'':
			end, nl, ok := scanString(data, i)
			if !ok {
				return nil, &PythonSyntaxError{Msg: fmt.Sprintf("unterminated string literal (line %d)", lineNo)}
			}
			cur.WriteString(data[i:end])
			lineNo += nl
			i = end
			have = true
			continue
		case isIdentStart(c):
			j := i
			for j < n && (isIdentStart(data[j]) || (data[j] >= '0' && data[j] <= '9')) {
				j++
			}
			if j < n && (data[j] == '"' || data[j] == '\'') && isPyStringPrefix(data[i:j]) {
				end, nl, ok := scanString(data, j)
				if !ok {
					return nil, &PythonSyntaxError{Msg: fmt.Sprintf("unterminated string literal (line %d)", lineNo)}
				}
				cur.WriteString(data[i:end])
				lineNo += nl
				i = end
				have = true
				continue
			}
			cur.WriteString(data[i:j])
			i = j
			have = true
			continue
		case c == '(' || c == '[' || c == '{':
			stack = append(stack, c)
			stackLine = append(stackLine, lineNo)
		case c == ')' || c == ']' || c == '}':
			if len(stack) == 0 {
				return nil, &PythonSyntaxError{Msg: fmt.Sprintf("unmatched '%c' (line %d)", c, lineNo)}
			}
			stack, stackLine = stack[:len(stack)-1], stackLine[:len(stackLine)-1]
		}
		cur.WriteByte(c)
		if c != ' ' && c != '\t' && c != '\f' {
			have = true
		}
		i++
	}
	if len(stack) > 0 {
		return nil, &PythonSyntaxError{Msg: fmt.Sprintf("'%c' was never closed (line %d): a bracket is never closed", stack[len(stack)-1], stackLine[len(stackLine)-1])}
	}
	flush()
	return out, nil
}

// pyScanTop calls f with the offset of each byte of s outside string
// literals and brackets (depth 0), until f returns false.
func pyScanTop(s string, f func(i int) bool) {
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\'':
			if end, _, ok := scanString(s, i); ok {
				i = end - 1
				continue
			}
			return
		case isIdentStart(c):
			j := i
			for j < len(s) && (isIdentStart(s[j]) || (s[j] >= '0' && s[j] <= '9')) {
				j++
			}
			if j < len(s) && (s[j] == '"' || s[j] == '\'') && isPyStringPrefix(s[i:j]) {
				if end, _, ok := scanString(s, j); ok {
					i = end - 1
					continue
				}
				return
			}
			if depth == 0 && !f(i) {
				return
			}
			i = j - 1
			continue
		case c == '(' || c == '[' || c == '{':
			if depth == 0 && !f(i) {
				return
			}
			depth++
			continue
		case c == ')' || c == ']' || c == '}':
			depth--
			continue
		}
		if depth == 0 && !f(i) {
			return
		}
	}
}

// pySplitTop splits s at each sep byte at depth 0, outside strings.
func pySplitTop(s string, sep byte) []string {
	var parts []string
	last := 0
	pyScanTop(s, func(i int) bool {
		if s[i] == sep {
			parts = append(parts, s[last:i])
			last = i + 1
		}
		return true
	})
	return append(parts, s[last:])
}

// pyCompound are the keywords that start a compound statement.
var pyCompound = map[string]bool{
	"if": true, "elif": true, "else": true, "for": true, "while": true,
	"def": true, "class": true, "try": true, "except": true, "finally": true,
	"with": true, "async": true,
}

// pyFirstWord is s's leading identifier ("" when there is none).
func pyFirstWord(s string) string {
	if s == "" || !isIdentStart(s[0]) {
		return ""
	}
	return s[:IdentEnd(s, 0)]
}

// pyHeader splits a compound statement's line at its header's ":" (at
// depth 0, not :=): the header, without the ":", and the text after it
// (a body on the same line). ok is false when it has none.
func pyHeader(text string) (head, rest string, ok bool) {
	at := -1
	pyScanTop(text, func(i int) bool {
		if text[i] == ':' && !(i+1 < len(text) && text[i+1] == '=') {
			at = i
			return false
		}
		return true
	})
	if at < 0 {
		return "", "", false
	}
	return strings.TrimSpace(text[:at]), strings.TrimSpace(text[at+1:]), true
}

// pyKind tells a list from a tuple, which gottp's values don't.
type pyKind int

const (
	pyOther pyKind = iota
	pyList
	pyTupleKind
)

// pyVal is a value an expression gives: its kind, the id of the list or
// dict object it is (0 for others), and whether it was read from a
// variable an unread statement may have set (unsure, naming it).
type pyVal struct {
	v      interface{}
	kind   pyKind
	id     int
	unsure []string
}

// pyInterp runs a python body's statements (see LoadPython).
type pyInterp struct {
	l      *Loader
	vals   map[string]interface{}
	order  []string
	kind   map[string]pyKind
	id     map[string]int
	nextID int
	unsure map[string]bool // set by a statement gottp didn't run
	first  bool            // the next statement is the body's first
}

func (in *pyInterp) set(name string, v pyVal) {
	if _, ok := in.vals[name]; !ok {
		in.order = append(in.order, name)
	}
	in.vals[name] = v.v
	in.kind[name] = v.kind
	in.id[name] = v.id
	if len(v.unsure) > 0 {
		in.unsure[name] = true
	} else {
		delete(in.unsure, name)
	}
}

// skip records a statement gottp doesn't run, text, which may set names.
func (in *pyInterp) skip(text string, names []string) {
	in.l.Skipped = append(in.l.Skipped, text)
	in.l.skippedNames = append(in.l.skippedNames, names)
	for _, n := range names {
		in.unsure[n] = true
	}
}

// warnUnsure records that name's value, from statement text, was read
// from variables a statement gottp didn't run may have set.
func (in *pyInterp) warnUnsure(name, text string, from []string) {
	in.l.Warnings = append(in.l.Warnings, fmt.Sprintf("<vars> %s: the value of %s is read from %s, which a statement gottp doesn't run may set first; gottp can't read %s's value (Python TTP runs the text as Python code)", shorten(text, 80), name, strings.Join(from, ", "), name))
}

// block runs lines[i:] at indentation indent, up to a line indented less;
// it returns the index of that line.
func (in *pyInterp) block(lines []pyLogical, i, indent int, run bool) (int, error) {
	for i < len(lines) {
		ln := lines[i]
		if ln.indent < indent {
			return i, nil
		}
		if ln.indent > indent {
			return i, &PythonSyntaxError{Msg: fmt.Sprintf("unexpected indent (line %d)", ln.line)}
		}
		word := pyFirstWord(ln.text)
		if !pyCompound[word] {
			for _, s := range pySplitTop(ln.text, ';') {
				if s = strings.TrimSpace(s); s != "" {
					if run {
						if err := in.simple(s); err != nil {
							return i, err
						}
					}
					in.first = false
				}
			}
			i++
			continue
		}
		// A compound statement: with if, its elif and else clauses.
		type clause struct {
			word, head string
			inline     string
			from, to   int // its block's lines (from == to: inline)
		}
		var clauses []clause
		for {
			ln := lines[i]
			head, rest, ok := pyHeader(ln.text)
			if !ok {
				return i, &PythonSyntaxError{Msg: fmt.Sprintf("expected ':' (line %d)", ln.line)}
			}
			c := clause{word: pyFirstWord(ln.text), head: head, inline: rest, from: i + 1, to: i + 1}
			i++
			if rest == "" {
				if i >= len(lines) || lines[i].indent <= indent {
					return i, &PythonSyntaxError{Msg: fmt.Sprintf("expected an indented block (line %d)", ln.line)}
				}
				// The block's lines: those indented more than the header.
				for i < len(lines) && lines[i].indent > indent {
					i++
				}
				c.to = i
			}
			clauses = append(clauses, c)
			if c.word != "if" && c.word != "elif" || i >= len(lines) || lines[i].indent != indent {
				break
			}
			if w := pyFirstWord(lines[i].text); w != "elif" && w != "else" {
				break
			}
		}
		in.first = false
		for _, c := range clauses {
			if c.from == c.to {
				continue
			}
			end, err := in.block(lines[:c.to], c.from, lines[c.from].indent, false)
			if err != nil {
				return end, err
			}
			if end < c.to {
				return end, &PythonSyntaxError{Msg: fmt.Sprintf("unindent does not match any outer indentation level (line %d)", lines[end].line)}
			}
		}
		if !run {
			continue
		}
		runClause := func(c clause) error {
			if c.from == c.to {
				for _, s := range pySplitTop(c.inline, ';') {
					if s = strings.TrimSpace(s); s != "" {
						if err := in.simple(s); err != nil {
							return err
						}
					}
				}
				return nil
			}
			_, err := in.block(lines[:c.to], c.from, lines[c.from].indent, true)
			return err
		}
		text := func() string {
			var b strings.Builder
			for k, c := range clauses {
				if k > 0 {
					b.WriteString("\n")
				}
				b.WriteString(c.head + ":")
				if c.inline != "" {
					b.WriteString(" " + c.inline)
				}
				for _, l := range lines[c.from:c.to] {
					b.WriteString("\n" + strings.Repeat(" ", l.indent-indent) + l.text)
				}
			}
			return b.String()
		}
		names := func() []string {
			var ns []string
			for _, c := range clauses {
				ns = append(ns, pyHeaderNames(c.head)...)
				if c.from == c.to {
					ns = append(ns, pyAssignedNames(c.inline)...)
				}
				for _, l := range lines[c.from:c.to] {
					if pyCompound[pyFirstWord(l.text)] {
						h, rest, _ := pyHeader(l.text)
						ns = append(ns, pyHeaderNames(h)...)
						ns = append(ns, pyAssignedNames(rest)...)
						continue
					}
					ns = append(ns, pyAssignedNames(l.text)...)
				}
			}
			return uniqueNames(ns)
		}
		if word != "if" {
			in.skip(text(), names())
			continue
		}
		// Run the first clause whose condition holds, if gottp can tell
		// which.
		chosen, known := -1, true
		var unsure []string
		for k, c := range clauses {
			if c.word == "else" {
				chosen = k
				break
			}
			cond := strings.TrimSpace(c.head[len(c.word):])
			v, err := in.eval(cond)
			if err != nil {
				known = false
				break
			}
			unsure = append(unsure, v.unsure...)
			t, ok := pyTruth(v.v)
			if !ok {
				known = false
				break
			}
			if t {
				chosen = k
				break
			}
		}
		if !known || len(unsure) > 0 {
			in.skip(text(), names())
			continue
		}
		if chosen >= 0 {
			if err := runClause(clauses[chosen]); err != nil {
				return i, err
			}
		}
	}
	return i, nil
}

var pyNameRe = regexp.MustCompile(`[\p{L}_][\p{L}\p{N}_]*`)

// pyHeaderNames are the names a compound statement's header may set:
// for's targets, def's and class's name, and with's and except's "as".
func pyHeaderNames(head string) []string {
	var out []string
	switch pyFirstWord(head) {
	case "for":
		if m := regexp.MustCompile(`^for\s+(.+?)\s+in\b`).FindStringSubmatch(head); m != nil {
			out = append(out, pyNameRe.FindAllString(m[1], -1)...)
		}
	case "def", "class":
		f := strings.Fields(head)
		if len(f) > 1 {
			out = append(out, pyFirstWord(f[1]))
		}
	case "async":
		return pyHeaderNames(strings.TrimSpace(head[len("async"):]))
	}
	for _, m := range regexp.MustCompile(`\bas\s+([\p{L}_][\p{L}\p{N}_]*)`).FindAllStringSubmatch(head, -1) {
		out = append(out, m[1])
	}
	return out
}

// pyAssignedNames are the names the simple statements of text may set:
// the leading name of each assignment target, del's and import's names.
func pyAssignedNames(text string) []string {
	var out []string
	for _, s := range pySplitTop(text, ';') {
		s = strings.TrimSpace(s)
		switch pyFirstWord(s) {
		case "del", "global", "nonlocal":
			out = append(out, pyNameRe.FindAllString(s[len(pyFirstWord(s)):], -1)...)
			continue
		case "import", "from":
			out = append(out, pyImportNames(s)...)
			continue
		}
		targets, _, _ := pyAssignParts(s)
		for _, t := range targets {
			for _, piece := range pySplitTop(t, ',') {
				piece = strings.TrimLeft(strings.TrimSpace(piece), "([*")
				for strings.HasPrefix(piece, "(") || strings.HasPrefix(piece, "[") || strings.HasPrefix(piece, "*") {
					piece = strings.TrimLeft(piece, "([* ")
				}
				if w := pyFirstWord(piece); w != "" {
					out = append(out, w)
				}
			}
		}
	}
	return out
}

// pyImportNames are the names an import statement binds.
func pyImportNames(s string) []string {
	var out []string
	if i := strings.Index(s, " import "); strings.HasPrefix(s, "from ") && i >= 0 {
		s = s[i+len(" import "):]
	} else {
		s = strings.TrimPrefix(s, "import ")
	}
	s = strings.Trim(strings.TrimSpace(s), "()")
	for _, piece := range strings.Split(s, ",") {
		f := strings.Fields(piece)
		switch {
		case len(f) == 3 && f[1] == "as":
			out = append(out, f[2])
		case len(f) >= 1:
			out = append(out, pyFirstWord(f[0]))
		}
	}
	return out
}

func uniqueNames(ns []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range ns {
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// pyAssignParts splits a simple statement at its assignment: the targets
// and the value of a = b = value (op ""), or the target and the value of
// an augmented assignment (op "+", "-", ...). With no assignment,
// targets is nil.
func pyAssignParts(s string) (targets []string, value, op string) {
	last := 0
	pyScanTop(s, func(i int) bool {
		if s[i] != '=' || (i+1 < len(s) && s[i+1] == '=') {
			return true
		}
		p := byte(0)
		if i > 0 {
			p = s[i-1]
		}
		switch {
		case p == '=' || p == '!':
			return true // == or !=
		case p == '<' || p == '>':
			if i < 2 || s[i-2] != p {
				return true // <= or >=
			}
			op = string(p) + string(p)
		case p == ':':
			op = ":" // a walrus outside brackets: a SyntaxError
		case strings.IndexByte("+-*/%&|^@", p) >= 0:
			op = string(p)
			if (p == '*' || p == '/') && i >= 2 && s[i-2] == p {
				op = string(p) + string(p)
			}
		}
		if op != "" {
			targets = []string{strings.TrimSpace(s[:i-len(op)])}
			value = strings.TrimSpace(s[i+1:])
			if op == ":" {
				targets[0] = strings.TrimSpace(s[:i-1])
			}
			return false
		}
		targets = append(targets, strings.TrimSpace(s[last:i]))
		last = i + 1
		return true
	})
	if op == "" && targets != nil {
		value = strings.TrimSpace(s[last:])
	}
	return targets, value, op
}

// simple runs one simple statement, s.
func (in *pyInterp) simple(s string) error {
	first := in.first
	in.first = false
	if testHookLine != nil {
		testHookLine()
	}
	switch pyFirstWord(s) {
	case "pass":
		if s == "pass" {
			return nil
		}
	case "del", "global", "nonlocal", "import", "from", "assert", "raise",
		"return", "break", "continue", "yield", "print", "exec", "lambda", "await":
		in.skip(s, pyAssignedNames(s))
		return nil
	}
	targets, value, op := pyAssignParts(s)
	if targets == nil {
		// A bare value: Python evaluates it and drops it; the body's
		// first statement, a string, is the docstring.
		v, err := in.eval(s)
		if err != nil {
			if errors.Is(err, ErrBytesLiteral) {
				return bytesVarError("", s, err)
			}
			in.skip(s, nil)
			return nil
		}
		if str, ok := v.v.(string); ok && first && !strings.ContainsAny(s[:strings.IndexAny(s, `"'`)], "fF") {
			in.set("__doc__", pyVal{v: str})
		}
		return nil
	}
	for _, t := range targets {
		if !isPythonIdentifier(t) {
			in.skip(s, pyAssignedNames(s))
			return nil
		}
	}
	switch op {
	case "":
		return in.assign(s, targets, value)
	case "+":
		return in.augAdd(s, targets[0], value)
	}
	in.skip(s, targets)
	return nil
}

// assign runs targets = value; s is the statement.
func (in *pyInterp) assign(s string, targets []string, value string) error {
	v, err := in.eval(value)
	if errors.Is(err, ErrBytesLiteral) || errors.Is(err, ErrMixedBytes) {
		return bytesVarError(targets[0], value, err)
	}
	if err != nil {
		// Not a value gottp can evaluate: read it as before #904 (a
		// literal JSON reads, or else its text), a finding (NotLiteral).
		key := targets[len(targets)-1]
		in.l.fellBack = false
		parsed, perr := in.l.parsePythonValue(key, value)
		switch {
		case errors.Is(perr, ErrBytesLiteral):
			return bytesVarError(key, value, perr)
		case perr == nil:
		case strings.HasPrefix(value, "{"):
			parsed = value
		default:
			parsed = strings.Trim(value, `"'`)
		}
		for _, t := range targets {
			in.set(t, pyVal{v: parsed})
		}
		if perr != nil || in.l.fellBack {
			in.l.NotLiteral = append(in.l.NotLiteral, NotLiteralLine{Key: key, Value: value, Line: s})
		}
		return nil
	}
	if v.kind == pyList || isDict(v.v) {
		if v.id == 0 {
			in.nextID++
			v.id = in.nextID
		}
	}
	for _, t := range targets {
		in.set(t, v)
		if len(v.unsure) > 0 {
			in.warnUnsure(t, s, v.unsure)
		}
	}
	return nil
}

func isDict(v interface{}) bool {
	_, ok := v.(map[string]interface{})
	return ok
}

// augAdd runs name += value; s is the statement.
func (in *pyInterp) augAdd(s, name, value string) error {
	cur, defined := in.vals[name]
	if !defined {
		in.skip(s, []string{name})
		return nil
	}
	v, err := in.eval(value)
	if errors.Is(err, ErrBytesLiteral) || errors.Is(err, ErrMixedBytes) {
		return bytesVarError(name, value, err)
	}
	if err != nil {
		in.skip(s, []string{name})
		return nil
	}
	a := pyVal{v: cur, kind: in.kind[name], id: in.id[name]}
	if in.unsure[name] {
		a.unsure = []string{name}
	}
	if a.kind == pyList && (v.kind == pyList || v.kind == pyTupleKind) {
		// list += iterable extends the list in place: every name holding
		// it sees it.
		items := append(append([]interface{}{}, seqItems(a.v)...), seqItems(v.v)...)
		unsure := append(a.unsure, v.unsure...)
		for _, other := range in.order {
			if other == name || (a.id != 0 && in.id[other] == a.id) {
				in.set(other, pyVal{v: items, kind: pyList, id: a.id, unsure: unsure})
				if len(unsure) > 0 {
					in.warnUnsure(other, s, unsure)
				}
			}
		}
		return nil
	}
	sum, err := pyAdd(a, v)
	if err != nil {
		in.skip(s, []string{name})
		return nil
	}
	in.set(name, sum)
	if len(sum.unsure) > 0 {
		in.warnUnsure(name, s, sum.unsure)
	}
	return nil
}

func seqItems(v interface{}) []interface{} {
	switch s := v.(type) {
	case []interface{}:
		return s
	case pyTuple:
		return s
	}
	return nil
}

// errPyEval is the error of a value gottp can't evaluate as Python does.
var errPyEval = errors.New("not a value gottp can evaluate")

// eval evaluates s, a Python expression of literals, names set before,
// +, conditional expressions, not, and and or.
func (in *pyInterp) eval(s string) (pyVal, error) {
	p := &pyExpr{in: in, s: s}
	v, err := p.cond()
	if err != nil {
		return pyVal{}, err
	}
	p.skipSpace()
	if p.i != len(p.s) {
		return pyVal{}, errPyEval
	}
	if v.err != nil {
		return pyVal{}, v.err
	}
	return v.pyVal, nil
}

// pyExpr parses and evaluates an expression. A value's err is an error
// Python raises evaluating it (a name not set); a parse error is
// returned, and makes the whole expression one gottp can't evaluate.
type pyExpr struct {
	in *pyInterp
	s  string
	i  int
}

type pyRes struct {
	pyVal
	err error
}

func (p *pyExpr) skipSpace() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n' || p.s[p.i] == '\f') {
		p.i++
	}
}

// keyword reports whether the keyword kw is next, and moves past it.
func (p *pyExpr) keyword(kw string) bool {
	p.skipSpace()
	if !strings.HasPrefix(p.s[p.i:], kw) {
		return false
	}
	end := p.i + len(kw)
	if end < len(p.s) && IdentStartAt(p.s, end) || end < len(p.s) && p.s[end] >= '0' && p.s[end] <= '9' {
		return false
	}
	p.i = end
	return true
}

func (p *pyExpr) cond() (pyRes, error) {
	v, err := p.or()
	if err != nil {
		return v, err
	}
	save := p.i
	if !p.keyword("if") {
		p.i = save
		return v, nil
	}
	c, err := p.or()
	if err != nil {
		return v, err
	}
	if !p.keyword("else") {
		return v, errPyEval
	}
	e, err := p.cond()
	if err != nil {
		return v, err
	}
	if c.err != nil {
		return c, nil
	}
	t, ok := pyTruth(c.v)
	if !ok {
		return v, errPyEval
	}
	var r pyRes
	if t {
		r = v
	} else {
		r = e
	}
	r.unsure = append(append([]string{}, c.unsure...), r.unsure...)
	return r, nil
}

// boolOp parses operands joined by kw (and, or): Python gives the first
// operand that decides it (for or a true one, for and a false one), or
// the last.
func (p *pyExpr) boolOp(kw string, next func() (pyRes, error), stopOn bool) (pyRes, error) {
	v, err := next()
	if err != nil {
		return v, err
	}
	decided := false
	var unsure []string
	for {
		save := p.i
		if !p.keyword(kw) {
			p.i = save
			break
		}
		w, err := next()
		if err != nil {
			return v, err
		}
		if decided || v.err != nil {
			continue
		}
		t, ok := pyTruth(v.v)
		if !ok {
			return v, errPyEval
		}
		unsure = append(unsure, v.unsure...)
		if t == stopOn {
			decided = true
			continue
		}
		v = w
	}
	if len(unsure) > 0 {
		v.unsure = append(append([]string{}, unsure...), v.unsure...)
	}
	return v, nil
}

func (p *pyExpr) or() (pyRes, error) { return p.boolOp("or", p.and, true) }

func (p *pyExpr) and() (pyRes, error) { return p.boolOp("and", p.not, false) }

func (p *pyExpr) not() (pyRes, error) {
	save := p.i
	if !p.keyword("not") {
		p.i = save
		return p.sum()
	}
	v, err := p.not()
	if err != nil || v.err != nil {
		return v, err
	}
	t, ok := pyTruth(v.v)
	if !ok {
		return v, errPyEval
	}
	return pyRes{pyVal: pyVal{v: !t, unsure: v.unsure}}, nil
}

func (p *pyExpr) sum() (pyRes, error) {
	v, err := p.atom()
	if err != nil {
		return v, err
	}
	for {
		p.skipSpace()
		if p.i >= len(p.s) || p.s[p.i] != '+' {
			return v, nil
		}
		p.i++
		w, err := p.atom()
		if err != nil {
			return v, err
		}
		if v.err != nil {
			continue
		}
		if w.err != nil {
			v = w
			continue
		}
		s, err := pyAdd(v.pyVal, w.pyVal)
		if err != nil {
			v = pyRes{err: err}
			continue
		}
		v = pyRes{pyVal: s}
	}
}

// pyKeywords are Python's keywords, which are no names.
var pyKeywords = map[string]bool{
	"and": true, "as": true, "assert": true, "async": true, "await": true, "break": true,
	"class": true, "continue": true, "def": true, "del": true, "elif": true, "else": true,
	"except": true, "finally": true, "for": true, "from": true, "global": true, "if": true,
	"import": true, "in": true, "is": true, "lambda": true, "nonlocal": true, "not": true,
	"or": true, "pass": true, "raise": true, "return": true, "try": true, "while": true,
	"with": true, "yield": true,
}

func (p *pyExpr) atom() (pyRes, error) {
	p.skipSpace()
	if p.i >= len(p.s) {
		return pyRes{}, errPyEval
	}
	start := p.i
	if IdentStartAt(p.s, p.i) {
		end := IdentEnd(p.s, p.i)
		word := p.s[p.i:end]
		quoted := end < len(p.s) && (p.s[end] == '"' || p.s[end] == '\'')
		switch {
		case quoted:
		case word == "True" || word == "False" || word == "None":
		case pyKeywords[word]:
			return pyRes{}, errPyEval
		default:
			p.i = end
			if next := p.peek(); next == '(' || next == '[' || next == '.' {
				return pyRes{}, errPyEval
			}
			v, ok := p.in.vals[word]
			if !ok {
				return pyRes{err: fmt.Errorf("name %q is not defined", word)}, nil
			}
			r := pyRes{pyVal: pyVal{v: v, kind: p.in.kind[word], id: p.in.id[word]}}
			if p.in.unsure[word] {
				r.unsure = []string{word}
			}
			return r, nil
		}
	}
	lp := &pyLiteralParser{s: p.s, i: p.i, keys: p.in.l.keys, order: p.in.l.order}
	v, err := lp.value()
	if err != nil {
		if errors.Is(err, ErrBytesLiteral) || errors.Is(err, ErrMixedBytes) {
			return pyRes{}, err
		}
		return pyRes{}, errPyEval
	}
	p.i = lp.i
	if next := p.peek(); next == '(' || next == '[' || next == '.' {
		return pyRes{}, errPyEval
	}
	r := pyRes{pyVal: pyVal{v: v}}
	switch v.(type) {
	case []interface{}, pyTuple:
		r.kind = pyList
		if p.s[start] == '(' {
			r.kind = pyTupleKind
		}
	}
	return r, nil
}

// peek is the next byte after spaces, or 0.
func (p *pyExpr) peek() byte {
	j := p.i
	for j < len(p.s) && (p.s[j] == ' ' || p.s[j] == '\t') {
		j++
	}
	if j < len(p.s) {
		return p.s[j]
	}
	return 0
}

// pyTruth is Python's truth of v; ok is false for a value gottp can't
// tell.
func pyTruth(v interface{}) (truth, ok bool) {
	switch x := v.(type) {
	case nil:
		return false, true
	case bool:
		return x, true
	case int:
		return x != 0, true
	case *big.Int:
		return x.Sign() != 0, true
	case float64:
		return x != 0, true
	case string:
		return x != "", true
	case []interface{}:
		return len(x) > 0, true
	case pyTuple:
		return len(x) > 0, true
	case map[string]interface{}:
		return len(x) > 0, true
	}
	return false, false
}

// pyAdd is Python's a + b for str, numbers (bool as int), lists and
// tuples; other operands are an error (Python raises TypeError).
func pyAdd(a, b pyVal) (pyVal, error) {
	unsure := append(append([]string{}, a.unsure...), b.unsure...)
	if x, ok := a.v.(string); ok {
		if y, ok := b.v.(string); ok {
			return pyVal{v: x + y, unsure: unsure}, nil
		}
		return pyVal{}, errPyEval
	}
	if a.kind != pyOther || b.kind != pyOther {
		if a.kind != b.kind {
			return pyVal{}, errPyEval
		}
		items := append(append([]interface{}{}, seqItems(a.v)...), seqItems(b.v)...)
		var v interface{} = items
		if _, ok := a.v.(pyTuple); ok {
			v = pyTuple(items)
		}
		return pyVal{v: v, kind: a.kind, unsure: unsure}, nil
	}
	x, xok := pyNumber(a.v)
	y, yok := pyNumber(b.v)
	if !xok || !yok {
		return pyVal{}, errPyEval
	}
	if fx, isF := x.(float64); isF {
		fy, ok := pyFloat(y)
		if !ok {
			return pyVal{}, errPyEval
		}
		return pyVal{v: fx + fy, unsure: unsure}, nil
	}
	if fy, isF := y.(float64); isF {
		fx, ok := pyFloat(x)
		if !ok {
			return pyVal{}, errPyEval
		}
		return pyVal{v: fx + fy, unsure: unsure}, nil
	}
	s := new(big.Int).Add(x.(*big.Int), y.(*big.Int))
	if s.IsInt64() && s.Int64() >= math.MinInt && s.Int64() <= math.MaxInt {
		return pyVal{v: int(s.Int64()), unsure: unsure}, nil
	}
	return pyVal{v: s, unsure: unsure}, nil
}

// pyNumber is v as a *big.Int (an int, a bool) or a float64.
func pyNumber(v interface{}) (interface{}, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return big.NewInt(1), true
		}
		return big.NewInt(0), true
	case int:
		return big.NewInt(int64(x)), true
	case *big.Int:
		return x, true
	case float64:
		return x, true
	}
	return nil, false
}

// pyFloat is Python's float() of an int, which raises for one too large.
func pyFloat(v interface{}) (float64, bool) {
	b := v.(*big.Int)
	f, _ := new(big.Float).SetInt(b).Float64()
	if math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// SkippedNames are the names each statement in Skipped may set, in the
// same order (nil for one that sets none gottp can tell).
func (l *Loader) SkippedNames() [][]string { return l.skippedNames }
