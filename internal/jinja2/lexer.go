// Package jinja2 renders the subset of Jinja2 3.1 templates that Python
// TTP users write in <output format="jinja2"> (ttp/formatters/
// jinja2_formatter.py): TTP's environment, trim_blocks=True and
// lstrip_blocks=True, with the results as _data_.
//
// Values follow Python's rules: printing a value prints Python's str() of
// it, arithmetic and comparisons are Python's, and attribute lookup is
// Jinja2's (a Python attribute first, then an item). A dict's keys come in
// sorted order, as gottp's dicts keep no insertion order.
//
// Anything outside the subset is an error, when the template compiles if
// it can be found then: unknown tags (macro, include, extends, with, ...),
// filters, tests and Python attributes gottp doesn't port. A template that
// renders renders as Jinja2 renders it. See SUPPORTED for the list.
package jinja2

import (
	"fmt"
	"strings"
	"unicode"
)

// Error is a template error: TemplateSyntaxError when the template
// compiles, or an error Jinja2 raises while it renders (UndefinedError,
// TypeError, ...), or a construct gottp doesn't support.
type Error struct {
	Kind string // "TemplateSyntaxError", "UndefinedError", "TypeError", "unsupported", ...
	Line int
	Msg  string
}

func (e *Error) Error() string {
	prefix := "jinja2"
	if e.Line > 0 {
		prefix = fmt.Sprintf("jinja2 line %d", e.Line)
	}
	if e.Kind == "unsupported" {
		return fmt.Sprintf("%s: %s is not supported by gottp", prefix, e.Msg)
	}
	return fmt.Sprintf("%s: %s: %s", prefix, e.Kind, e.Msg)
}

func errorf(kind string, line int, format string, a ...interface{}) *Error {
	return &Error{Kind: kind, Line: line, Msg: fmt.Sprintf(format, a...)}
}

type tokKind int

const (
	tData tokKind = iota
	tVarBegin
	tVarEnd
	tBlockBegin
	tBlockEnd
	tName
	tString
	tInt
	tFloat
	tOp
	tEOF
)

type token struct {
	kind tokKind
	val  string
	line int
}

// lexer is Jinja2's Lexer with trim_blocks=True, lstrip_blocks=True and
// the default delimiters.
type lexer struct {
	src  string
	pos  int
	line int
	toks []token
	// lineStarting is Jinja2's line_starting: the last match ended a line.
	lineStarting bool
}

// normalize is the lexer's source preparation: newlines are \n, and one
// trailing newline is dropped (keep_trailing_newline=False).
func normalize(src string) string {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\r", "\n")
	return strings.TrimSuffix(src, "\n")
}

func lex(src string) ([]token, error) {
	l := &lexer{src: normalize(src), line: 1, lineStarting: true}
	if err := l.run(); err != nil {
		return nil, err
	}
	l.toks = append(l.toks, token{kind: tEOF, line: l.line})
	return l.toks, nil
}

func (l *lexer) emit(kind tokKind, val string) {
	l.toks = append(l.toks, token{kind: kind, val: val, line: l.line})
	l.line += strings.Count(val, "\n")
}

// isPySpace is Python re's \s for str patterns.
func isPySpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '\f', '\v', 0x1c, 0x1d, 0x1e, 0x1f, 0x85:
		return true
	}
	return unicode.IsSpace(r)
}

func pyRStrip(s string) string { return strings.TrimRightFunc(s, isPySpace) }

func allSpace(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isPySpace(r) {
			return false
		}
	}
	return true
}

// nextTag finds the next "{{", "{%" or "{#" at or after pos.
func (l *lexer) nextTag() (int, byte) {
	for i := l.pos; i+1 < len(l.src); i++ {
		if l.src[i] == '{' {
			switch c := l.src[i+1]; c {
			case '{', '%', '#':
				return i, c
			}
		}
	}
	return -1, 0
}

// lstrip applies the strip rules to the text before a tag: "-" strips all
// trailing whitespace; otherwise, for a block or comment tag without "+",
// lstrip_blocks strips the spaces and tabs before the tag on its line.
func (l *lexer) lstrip(text string, sign byte, isVar bool) string {
	if sign == '-' {
		return pyRStrip(text)
	}
	if sign != '+' && !isVar {
		lpos := strings.LastIndexByte(text, '\n') + 1
		if lpos > 0 || l.lineStarting {
			if allSpace(text[lpos:]) {
				return text[:lpos]
			}
		}
	}
	return text
}

// skipSpaceAfter consumes the whitespace after a "-" end delimiter.
func (l *lexer) skipSpaceAfter() string {
	start := l.pos
	for l.pos < len(l.src) {
		r := []rune(l.src[l.pos:min(l.pos+4, len(l.src))])[0]
		if !isPySpace(r) {
			break
		}
		l.pos += len(string(r))
	}
	return l.src[start:l.pos]
}

func (l *lexer) run() error {
	for l.pos < len(l.src) {
		at, kind := l.nextTag()
		if at < 0 {
			l.emit(tData, l.src[l.pos:])
			l.pos = len(l.src)
			return nil
		}
		sign := byte(0)
		if at+2 < len(l.src) && (l.src[at+2] == '-' || l.src[at+2] == '+') {
			sign = l.src[at+2]
		}
		// Jinja2's root rule: "{{" takes "-" or "+" too.
		text := l.lstrip(l.src[l.pos:at], sign, kind == '{')
		if text != "" {
			l.emit(tData, text)
		}
		// Count the lines of the stripped text too.
		l.line += strings.Count(l.src[l.pos:at], "\n") - strings.Count(text, "\n")
		l.pos = at + 2
		if sign != 0 {
			l.pos++
		}
		l.lineStarting = false
		switch kind {
		case '#':
			if err := l.comment(); err != nil {
				return err
			}
		case '{':
			l.emit(tVarBegin, "")
			if err := l.expr(true); err != nil {
				return err
			}
		case '%':
			if raw, err := l.tryRaw(); raw || err != nil {
				if err != nil {
					return err
				}
				continue
			}
			l.emit(tBlockBegin, "")
			if err := l.expr(false); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *lexer) comment() error {
	end := strings.Index(l.src[l.pos:], "#}")
	if end < 0 {
		return errorf("TemplateSyntaxError", l.line, "Missing end of comment tag")
	}
	body := l.src[l.pos : l.pos+end]
	l.line += strings.Count(body, "\n")
	l.pos += end + 2
	switch {
	case strings.HasSuffix(body, "-"):
		l.line += strings.Count(l.skipSpaceAfter(), "\n")
	case strings.HasSuffix(body, "+"):
	default:
		l.trimNewline()
	}
	l.lineStarting = strings.HasSuffix(l.src[:l.pos], "\n")
	return nil
}

// trimNewline is trim_blocks: the first newline after a block tag goes.
func (l *lexer) trimNewline() {
	if l.pos < len(l.src) && l.src[l.pos] == '\n' {
		l.pos++
		l.line++
	}
}

// tryRaw lexes "{% raw %}...{% endraw %}" at the position after "{%".
func (l *lexer) tryRaw() (bool, error) {
	i := l.pos
	for i < len(l.src) && isPySpace(rune(l.src[i])) {
		i++
	}
	if !strings.HasPrefix(l.src[i:], "raw") {
		return false, nil
	}
	i += 3
	for i < len(l.src) && isPySpace(rune(l.src[i])) {
		i++
	}
	switch {
	case strings.HasPrefix(l.src[i:], "-%}"):
		l.pos = i + 3
		l.skipSpaceAfter()
	case strings.HasPrefix(l.src[i:], "%}"):
		// The raw tag's own end doesn't trim the newline.
		l.pos = i + 2
	default:
		return false, nil
	}
	if l.pos >= len(l.src) {
		// Jinja2's lexer stops quietly at the end of the source.
		return true, nil
	}
	// Find {%[-+]? endraw [+-]?%}
	for j := l.pos; j+1 < len(l.src); j++ {
		if l.src[j] != '{' || l.src[j+1] != '%' {
			continue
		}
		k := j + 2
		sign := byte(0)
		if k < len(l.src) && (l.src[k] == '-' || l.src[k] == '+') {
			sign = l.src[k]
			k++
		}
		for k < len(l.src) && isPySpace(rune(l.src[k])) {
			k++
		}
		if !strings.HasPrefix(l.src[k:], "endraw") {
			continue
		}
		k += 6
		for k < len(l.src) && isPySpace(rune(l.src[k])) {
			k++
		}
		var endSign byte
		switch {
		case strings.HasPrefix(l.src[k:], "+%}"):
			endSign, k = '+', k+3
		case strings.HasPrefix(l.src[k:], "-%}"):
			endSign, k = '-', k+3
		case strings.HasPrefix(l.src[k:], "%}"):
			k += 2
		default:
			continue
		}
		text := l.lstrip(l.src[l.pos:j], sign, false)
		if text != "" {
			l.emit(tData, text)
		}
		l.line += strings.Count(l.src[l.pos:j], "\n") - strings.Count(text, "\n")
		l.line += strings.Count(l.src[j:k], "\n")
		l.pos = k
		switch endSign {
		case '-':
			l.line += strings.Count(l.skipSpaceAfter(), "\n")
		case '+':
		default:
			l.trimNewline()
		}
		l.lineStarting = strings.HasSuffix(l.src[:l.pos], "\n")
		return true, nil
	}
	return false, errorf("TemplateSyntaxError", l.line, "Missing end of raw directive")
}

var operators = []string{"//", "**", "==", "!=", ">=", "<=", "+", "-", "/", "*", "%", "~", "[", "]", "(", ")", "{", "}", ">", "<", "=", ".", ":", "|", ",", ";"}

// expr lexes the tokens of a variable tag (isVar) or block tag up to its
// end delimiter.
func (l *lexer) expr(isVar bool) error {
	var balance []byte
	end := "%}"
	if isVar {
		end = "}}"
	}
	for {
		for l.pos < len(l.src) && isPySpace(rune(l.src[l.pos])) {
			if l.src[l.pos] == '\n' {
				l.line++
			}
			l.pos++
		}
		if l.pos >= len(l.src) {
			if isVar {
				return errorf("TemplateSyntaxError", l.line, "unexpected end of template, expected 'end of print statement'")
			}
			return errorf("TemplateSyntaxError", l.line, "unexpected end of template, expected 'end of statement block'")
		}
		rest := l.src[l.pos:]
		if len(balance) == 0 {
			switch {
			case strings.HasPrefix(rest, "-"+end):
				l.pos += 3
				l.line += strings.Count(l.skipSpaceAfter(), "\n")
				l.endTag(isVar)
				return nil
			case !isVar && strings.HasPrefix(rest, "+"+end):
				l.pos += 3
				l.endTag(isVar)
				return nil
			case strings.HasPrefix(rest, end):
				l.pos += 2
				if !isVar {
					l.trimNewline()
				}
				l.endTag(isVar)
				return nil
			}
		}
		c := rest[0]
		switch {
		case c == '\'' || c == '"':
			s, n, err := lexString(rest, l.line)
			if err != nil {
				return err
			}
			l.emit(tString, s)
			l.line += strings.Count(rest[:n], "\n") - strings.Count(s, "\n")
			l.pos += n
		case c >= '0' && c <= '9':
			kind, n := lexNumber(rest, l.pos > 0 && l.src[l.pos-1] == '.')
			l.emit(kind, strings.ReplaceAll(rest[:n], "_", ""))
			l.pos += n
		case c == '_' || unicode.IsLetter([]rune(rest)[0]):
			n := 0
			for i, r := range rest {
				if !(r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)) {
					break
				}
				n = i + len(string(r))
			}
			l.emit(tName, rest[:n])
			l.pos += n
		default:
			op := ""
			for _, o := range operators {
				if strings.HasPrefix(rest, o) {
					op = o
					break
				}
			}
			if op == "" {
				return errorf("TemplateSyntaxError", l.line, "unexpected char %q", []rune(rest)[0])
			}
			switch op {
			case "(", "[", "{":
				balance = append(balance, op[0])
			case ")", "]", "}":
				want := map[string]byte{")": '(', "]": '[', "}": '{'}[op]
				if len(balance) == 0 || balance[len(balance)-1] != want {
					return errorf("TemplateSyntaxError", l.line, "unexpected '%s'", op)
				}
				balance = balance[:len(balance)-1]
			}
			l.emit(tOp, op)
			l.pos += len(op)
		}
	}
}

func (l *lexer) endTag(isVar bool) {
	if isVar {
		l.emit(tVarEnd, "")
	} else {
		l.emit(tBlockEnd, "")
	}
	l.lineStarting = strings.HasSuffix(l.src[:l.pos], "\n")
}

// lexNumber returns the kind and length of the number token at the start
// of s, as Jinja2 3.1's float_re and integer_re match it: the float first,
// unless a "." precedes it (afterDot), then the int. An int is 0b, 0o or 0x
// digits, each optionally after an underscore, or a decimal without a
// leading zero, or zeros; a float's parts are digits with single
// underscores between them, and may start with zeros.
func lexNumber(s string, afterDot bool) (tokKind, int) {
	isDigit := func(i int) bool { return i < len(s) && s[i] >= '0' && s[i] <= '9' }
	// digits matches (\d+_)*\d+ at i: the end, or -1.
	digits := func(i int) int {
		if !isDigit(i) {
			return -1
		}
		j := i
		for {
			for isDigit(j) {
				j++
			}
			if j < len(s) && s[j] == '_' && isDigit(j+1) {
				j++
				continue
			}
			return j
		}
	}
	if !afterDot {
		if i := digits(0); i > 0 {
			frac := -1
			if i < len(s) && s[i] == '.' {
				frac = digits(i + 1)
			}
			exp := func(j int) int {
				if j < len(s) && (s[j] == 'e' || s[j] == 'E') {
					k := j + 1
					if k < len(s) && (s[k] == '+' || s[k] == '-') {
						k++
					}
					return digits(k)
				}
				return -1
			}
			if frac > 0 {
				if e := exp(frac); e > 0 {
					return tFloat, e
				}
				return tFloat, frac
			}
			if e := exp(i); e > 0 {
				return tFloat, e
			}
		}
	}
	if len(s) > 1 && s[0] == '0' {
		var set string
		switch s[1] {
		case 'b', 'B':
			set = "01"
		case 'o', 'O':
			set = "01234567"
		case 'x', 'X':
			set = "0123456789abcdefABCDEF"
		}
		if set != "" {
			// (_?[set])+
			j := 2
			for {
				k := j
				if k < len(s) && s[k] == '_' {
					k++
				}
				if k < len(s) && strings.IndexByte(set, s[k]) >= 0 {
					j = k + 1
					continue
				}
				break
			}
			if j > 2 {
				return tInt, j
			}
		}
	}
	// [1-9](_?\d)* or 0(_?0)*
	want := func(c byte) bool { return c >= '0' && c <= '9' }
	if s[0] == '0' {
		want = func(c byte) bool { return c == '0' }
	}
	j := 1
	for {
		k := j
		if k < len(s) && s[k] == '_' {
			k++
		}
		if k < len(s) && want(s[k]) {
			j = k + 1
			continue
		}
		return tInt, j
	}
}

// lexString reads a quoted string and decodes its escapes as Python's
// unicode-escape codec does (Jinja2's string token).
func lexString(s string, line int) (string, int, error) {
	q := s[0]
	var b strings.Builder
	i := 1
	for i < len(s) {
		c := s[i]
		if c == q {
			return b.String(), i + 1, nil
		}
		if c != '\\' {
			b.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(s) {
			break
		}
		e := s[i+1]
		i += 2
		switch e {
		case '\n':
		case '\\':
			b.WriteByte('\\')
		case '\'':
			b.WriteByte('\'')
		case '"':
			b.WriteByte('"')
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case 'x', 'u', 'U':
			n := map[byte]int{'x': 2, 'u': 4, 'U': 8}[e]
			if i+n > len(s) {
				return "", 0, errorf("TemplateSyntaxError", line, "truncated \\%cXX escape", e)
			}
			var r rune
			for _, h := range s[i : i+n] {
				var d rune
				switch {
				case h >= '0' && h <= '9':
					d = h - '0'
				case h >= 'a' && h <= 'f':
					d = h - 'a' + 10
				case h >= 'A' && h <= 'F':
					d = h - 'A' + 10
				default:
					return "", 0, errorf("TemplateSyntaxError", line, "truncated \\%cXX escape", e)
				}
				r = r*16 + d
			}
			if r > 0x10ffff {
				return "", 0, errorf("TemplateSyntaxError", line, "illegal Unicode character")
			}
			if r >= 0xd800 && r <= 0xdfff {
				// Python keeps a lone surrogate in a str; gottp's
				// strings are UTF-8, which can't hold one.
				return "", 0, errorf("unsupported", line, "a surrogate code point in a string")
			}
			b.WriteRune(r)
			i += n
		case '0', '1', '2', '3', '4', '5', '6', '7':
			r := rune(e - '0')
			for k := 0; k < 2 && i < len(s) && s[i] >= '0' && s[i] <= '7'; k++ {
				r = r*8 + rune(s[i]-'0')
				i++
			}
			b.WriteRune(r)
		case 'N':
			return "", 0, errorf("unsupported", line, `the \N{...} string escape`)
		default:
			b.WriteByte('\\')
			b.WriteByte(e)
		}
	}
	return "", 0, errorf("TemplateSyntaxError", line, "unexpected end of string")
}
