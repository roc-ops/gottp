package variable

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/roc-ops/gottp/internal/runename"
)

// The tokenizer and parser below check a python <vars> body the way
// Python 3's compile does (#904): Python TTP's load_python_exec loads
// nothing from a body Python can't compile, so gottp must not read
// values from one, even where the error is in code that never runs (a
// dead if False: block, the right side of 1 or 01). Where gottp can't
// tell whether Python compiles a statement (a \N{...} name it doesn't
// know, a match statement, global), it says so (pyUnverified).

type pyTokKind int

const (
	tkName pyTokKind = iota
	tkNumber
	tkString
	tkOp
	tkNewline
	tkIndent
	tkDedent
	tkEnd
)

// pyTok is a token: its kind, its text, its byte span in the normalized
// body and its line (from 1).
type pyTok struct {
	kind       pyTokKind
	text       string
	start, end int
	line       int
	// unverified, for a string, is why gottp can't tell whether Python
	// accepts it ("" when it can).
	unverified string
	// fields, for an f-string, are its replacement fields' expressions.
	fields []pyField
	// uni, for a name, is whether it has a non-ASCII letter: its text is
	// then the NFKC form Python reads it as (ﬁ is fi), and it is never a
	// keyword (see pyKw).
	uni bool
}

// pyField is an f-string replacement field's expression text and line.
type pyField struct {
	text string
	line int
	// unchecked: the field holds a comment, which gottp doesn't check.
	unchecked bool
}

func pySyntaxErr(line int, format string, args ...interface{}) error {
	return &PythonSyntaxError{Msg: fmt.Sprintf(format, args...) + fmt.Sprintf(" (line %d)", line)}
}

// pyNormalize is a body's text as Python's compile reads it: \r\n and a
// lone \r are newlines.
func pyNormalize(data string) string {
	data = strings.ReplaceAll(data, "\r\n", "\n")
	return strings.ReplaceAll(data, "\r", "\n")
}

// pyOps are Python's operators and delimiters, longest first.
var pyOps = []string{
	"**=", "//=", ">>=", "<<=", "...",
	"->", ":=", "**", "//", "<<", ">>", "<=", ">=", "==", "!=",
	"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "@=",
	"+", "-", "*", "/", "%", "@", "&", "|", "^", "~", "<", ">",
	"(", ")", "[", "]", "{", "}", ",", ":", ";", ".", "=",
}

// pyTokenize splits src (normalized) into Python's tokens, with NEWLINE,
// INDENT and DEDENT as Python's tokenizer makes them. An error Python's
// tokenizer raises is a *PythonSyntaxError.
func pyTokenize(src string) ([]pyTok, error) {
	var toks []pyTok
	type level struct{ col, alt int }
	indents := []level{{0, 0}}
	var brackets []byte
	var bracketLine []int
	line := 1
	n := len(src)
	i := 0
	atLineStart := true
	lineHasTok := false
	for {
		if atLineStart && len(brackets) == 0 {
			atLineStart = false
			col, alt := 0, 0
			j := i
			for j < n {
				switch src[j] {
				case ' ':
					col++
					alt++
				case '\t':
					col = (col/8 + 1) * 8
					alt++
				case '\f':
					col, alt = 0, 0
				default:
					goto measured
				}
				j++
			}
		measured:
			i = j
			if i >= n || src[i] == '\n' || src[i] == '#' {
				// A blank or comment-only line: no indentation.
				for i < n && src[i] != '\n' {
					i++
				}
				if i >= n {
					break
				}
				i++
				line++
				atLineStart = true
				continue
			}
			top := indents[len(indents)-1]
			switch {
			case col == top.col:
				if alt != top.alt {
					return nil, pySyntaxErr(line, "TabError: inconsistent use of tabs and spaces in indentation")
				}
			case col > top.col:
				if alt <= top.alt {
					return nil, pySyntaxErr(line, "TabError: inconsistent use of tabs and spaces in indentation")
				}
				if len(indents) >= pyMaxIndent {
					return nil, pySyntaxErr(line, "IndentationError: too many levels of indentation")
				}
				indents = append(indents, level{col, alt})
				toks = append(toks, pyTok{kind: tkIndent, start: i, end: i, line: line})
			default:
				for len(indents) > 1 && col < indents[len(indents)-1].col {
					indents = indents[:len(indents)-1]
					toks = append(toks, pyTok{kind: tkDedent, start: i, end: i, line: line})
				}
				top = indents[len(indents)-1]
				if col != top.col {
					return nil, pySyntaxErr(line, "unindent does not match any outer indentation level")
				}
				if alt != top.alt {
					return nil, pySyntaxErr(line, "TabError: inconsistent use of tabs and spaces in indentation")
				}
			}
		}
		if i >= n {
			break
		}
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\f':
			i++
			continue
		case c == '#':
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		case c == '\n':
			if len(brackets) == 0 && lineHasTok {
				toks = append(toks, pyTok{kind: tkNewline, start: i, end: i + 1, line: line})
				lineHasTok = false
			}
			i++
			line++
			if len(brackets) == 0 {
				atLineStart = true
			}
			continue
		case c == '\\':
			if i+1 < n && src[i+1] == '\n' {
				i += 2
				line++
				if i >= n {
					return nil, pySyntaxErr(line, "unexpected EOF while parsing")
				}
				continue
			}
			if i+1 >= n {
				return nil, pySyntaxErr(line, "unexpected EOF while parsing")
			}
			return nil, pySyntaxErr(line, "unexpected character after line continuation character")
		}
		lineHasTok = true
		start := i
		switch {
		case c == '"' || c == '\'':
			t, err := pyScanString(src, i, "", line)
			if err != nil {
				return nil, err
			}
			toks = append(toks, t)
			line += strings.Count(src[t.start:t.end], "\n")
			i = t.end
			continue
		case c >= '0' && c <= '9' || c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9':
			end, err := pyScanNumber(src, i, line)
			if err != nil {
				return nil, err
			}
			toks = append(toks, pyTok{kind: tkNumber, text: src[i:end], start: i, end: end, line: line})
			i = end
			continue
		case IdentStartAt(src, i):
			end := IdentEnd(src, i)
			word := src[i:end]
			if end < n && (src[end] == '"' || src[end] == '\'') && pyValidPrefix(word) {
				t, err := pyScanString(src, end, word, line)
				if err != nil {
					return nil, err
				}
				t.start = i
				t.text = src[i:t.end]
				toks = append(toks, t)
				line += strings.Count(src[t.start:t.end], "\n")
				i = t.end
				continue
			}
			tok := pyTok{kind: tkName, text: word, start: i, end: end, line: line}
			if !pyASCII(word) {
				// Python takes a name's characters only from XID_Start and
				// XID_Continue, and reads it as its NFKC form.
				for k, r := range word {
					if !pyXID(r, k == 0) {
						return nil, pySyntaxErr(line, "invalid character '%c' (U+%04X)", r, r)
					}
				}
				tok.text, tok.uni = norm.NFKC.String(word), true
			}
			toks = append(toks, tok)
			i = end
			continue
		case c >= utf8.RuneSelf:
			r, _ := utf8.DecodeRuneInString(src[i:])
			return nil, pySyntaxErr(line, "invalid character '%c' (U+%04X)", r, r)
		}
		op := ""
		for _, o := range pyOps {
			if strings.HasPrefix(src[i:], o) {
				op = o
				break
			}
		}
		if op == "" {
			if c == '!' {
				return nil, pySyntaxErr(line, "invalid syntax")
			}
			return nil, pySyntaxErr(line, "invalid character '%c'", c)
		}
		switch op {
		case "(", "[", "{":
			if len(brackets) >= pyMaxBrackets {
				return nil, pySyntaxErr(line, "too many nested parentheses")
			}
			brackets = append(brackets, op[0])
			bracketLine = append(bracketLine, line)
		case ")", "]", "}":
			if len(brackets) == 0 {
				return nil, pySyntaxErr(line, "unmatched '%s'", op)
			}
			open := brackets[len(brackets)-1]
			if want := map[byte]byte{'(': ')', '[': ']', '{': '}'}[open]; want != op[0] {
				return nil, pySyntaxErr(line, "closing parenthesis '%s' does not match opening parenthesis '%c'", op, open)
			}
			brackets, bracketLine = brackets[:len(brackets)-1], bracketLine[:len(bracketLine)-1]
		}
		toks = append(toks, pyTok{kind: tkOp, text: op, start: start, end: i + len(op), line: line})
		i += len(op)
	}
	if len(brackets) > 0 {
		return nil, pySyntaxErr(bracketLine[len(bracketLine)-1], "'%c' was never closed", brackets[len(brackets)-1])
	}
	if lineHasTok {
		toks = append(toks, pyTok{kind: tkNewline, start: n, end: n, line: line})
	}
	for len(indents) > 1 {
		indents = indents[:len(indents)-1]
		toks = append(toks, pyTok{kind: tkDedent, start: n, end: n, line: line})
	}
	toks = append(toks, pyTok{kind: tkEnd, start: n, end: n, line: line})
	return toks, nil
}

// pyValidPrefix reports a string prefix Python 3.12 accepts.
func pyValidPrefix(p string) bool {
	switch strings.ToLower(p) {
	case "r", "u", "f", "b", "br", "rb", "fr", "rf":
		return true
	}
	return false
}

// pyNumberFollowers are the keywords that may follow a decimal number with
// no space (1if x else y), which Python 3.12 accepts with a warning.
var pyNumberFollowers = []string{"and", "else", "for", "if", "in", "is", "not", "or"}

// pyScanNumber scans a number at src[i:] as Python's tokenizer does, and
// returns its end.
func pyScanNumber(src string, i, line int) (int, error) {
	n := len(src)
	digits := func(j int, ok func(byte) bool) (int, bool) {
		// digit (["_"] digit)*; false for a "_" not followed by a digit.
		if j >= n || !ok(src[j]) {
			return j, false
		}
		for j < n {
			if ok(src[j]) {
				j++
				continue
			}
			if src[j] == '_' {
				if j+1 < n && ok(src[j+1]) {
					j += 2
					continue
				}
				return j, false
			}
			break
		}
		return j, true
	}
	isDec := func(b byte) bool { return b >= '0' && b <= '9' }
	end := func(j int, kind string) (int, error) {
		if j < n && (IdentStartAt(src, j) || isDec(src[j])) {
			for _, kw := range pyNumberFollowers {
				if strings.HasPrefix(src[j:], kw) && !(j+len(kw) < n && (IdentStartAt(src, j+len(kw)) || isDec(src[j+len(kw)]))) {
					return j, nil
				}
			}
			return 0, pySyntaxErr(line, "invalid %s literal", kind)
		}
		return j, nil
	}
	if src[i] == '0' && i+1 < n && strings.IndexByte("xXoObB", src[i+1]) >= 0 {
		var ok func(byte) bool
		kind := ""
		switch src[i+1] | 0x20 {
		case 'x':
			ok = func(b byte) bool { return isDec(b) || (b|0x20) >= 'a' && (b|0x20) <= 'f' }
			kind = "hexadecimal"
		case 'o':
			ok = func(b byte) bool { return b >= '0' && b <= '7' }
			kind = "octal"
		default:
			ok = func(b byte) bool { return b == '0' || b == '1' }
			kind = "binary"
		}
		j := i + 2
		if j < n && src[j] == '_' {
			j++
		}
		j, good := digits(j, ok)
		if !good || (j < n && isDec(src[j])) {
			return 0, pySyntaxErr(line, "invalid %s literal", kind)
		}
		return end(j, kind)
	}
	j := i
	intPart := false
	if isDec(src[j]) {
		var good bool
		j, good = digits(j, isDec)
		if !good {
			return 0, pySyntaxErr(line, "invalid decimal literal")
		}
		intPart = true
	}
	isFloat := false
	if j < n && src[j] == '.' {
		isFloat = true
		j++
		if j < n && isDec(src[j]) {
			var good bool
			j, good = digits(j, isDec)
			if !good {
				return 0, pySyntaxErr(line, "invalid decimal literal")
			}
		} else if !intPart {
			return 0, pySyntaxErr(line, "invalid syntax")
		}
	}
	if j < n && (src[j] == 'e' || src[j] == 'E') {
		k := j + 1
		if k < n && (src[k] == '+' || src[k] == '-') {
			k++
		}
		if k < n && isDec(src[k]) {
			var good bool
			k, good = digits(k, isDec)
			if !good {
				return 0, pySyntaxErr(line, "invalid decimal literal")
			}
			j = k
			isFloat = true
		} else if !strings.HasPrefix(src[j:], "else") {
			return 0, pySyntaxErr(line, "invalid decimal literal")
		}
	}
	if j < n && (src[j] == 'j' || src[j] == 'J') {
		j++
		isFloat = true
	}
	if !isFloat {
		text := strings.ReplaceAll(src[i:j], "_", "")
		if len(text) > 1 && text[0] == '0' && strings.Trim(text, "0") != "" {
			return 0, pySyntaxErr(line, "leading zeros in decimal integer literals are not permitted; use an 0o prefix for octal integers")
		}
		if len(text) > 4300 {
			return 0, pySyntaxErr(line, "Exceeds the limit (4300 digits) for integer string conversion")
		}
	}
	return end(j, "decimal")
}

// pyScanString scans a string literal whose quote is at src[i] (prefix
// before it) and returns its token (start at the quote; the caller sets
// it to the prefix's start).
func pyScanString(src string, i int, prefix string, line int) (pyTok, error) {
	return pyScanStringIn(src, i, prefix, line, 0)
}

// pyMaxFStrings is how deep f-strings may nest in Python 3.12
// (MAXFSTRINGLEVEL): the 150th is "too many nested f-strings".
const pyMaxFStrings = 150

// pyScanStringIn is pyScanString for a string nested in fstrings
// f-strings' replacement fields.
func pyScanStringIn(src string, i int, prefix string, line, fstrings int) (pyTok, error) {
	lp := strings.ToLower(prefix)
	raw := strings.Contains(lp, "r")
	isBytes := strings.Contains(lp, "b")
	isF := strings.Contains(lp, "f")
	n := len(src)
	q := src[i]
	quote := string(q)
	if strings.HasPrefix(src[i:], strings.Repeat(quote, 3)) {
		quote = strings.Repeat(quote, 3)
	}
	t := pyTok{kind: tkString, start: i, line: line}
	j := i + len(quote)
	bodyStart := j
	curLine := line
	if isF {
		if fstrings+1 >= pyMaxFStrings {
			return t, pySyntaxErr(line, "too many nested f-strings")
		}
		end, fields, err := pyScanFString(src, j, quote, raw, &curLine, fstrings+1)
		if err != nil {
			return t, err
		}
		t.fields = fields
		t.end = end
		t.text = src[i:end]
		body := src[bodyStart : end-len(quote)]
		if !raw {
			if err := pyCheckEscapes(body, false, line, &t); err != nil {
				return t, err
			}
		}
		return t, nil
	}
	for {
		if j >= n {
			if len(quote) == 3 {
				return t, pySyntaxErr(line, "unterminated triple-quoted string literal")
			}
			return t, pySyntaxErr(line, "unterminated string literal")
		}
		c := src[j]
		if c == '\\' {
			if j+1 < n && src[j+1] == '\n' {
				curLine++
			}
			j += 2
			continue
		}
		if c == '\n' {
			if len(quote) == 1 {
				return t, pySyntaxErr(line, "unterminated string literal")
			}
			curLine++
		}
		if strings.HasPrefix(src[j:], quote) {
			break
		}
		j++
	}
	body := src[bodyStart:j]
	t.end = j + len(quote)
	t.text = src[i:t.end]
	if isBytes {
		for k := 0; k < len(body); k++ {
			if body[k] >= utf8.RuneSelf {
				return t, pySyntaxErr(line, "bytes can only contain ASCII literal characters")
			}
		}
	}
	if !raw {
		if err := pyCheckEscapes(body, isBytes, line, &t); err != nil {
			return t, err
		}
	}
	return t, nil
}

// pyCheckEscapes checks a string's escapes as Python's compile does: a
// short \x (or, in a str, \u or \U) or an unknown \N{...} name is a
// SyntaxError. A \N{...} name gottp doesn't know (Python also knows
// aliases) is unverified, not an error.
func pyCheckEscapes(body string, isBytes bool, line int, t *pyTok) error {
	hex := func(s string, w int) bool {
		if len(s) < w {
			return false
		}
		for k := 0; k < w; k++ {
			c := s[k] | 0x20
			if !(s[k] >= '0' && s[k] <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
		return true
	}
	for k := 0; k < len(body); k++ {
		if body[k] != '\\' || k+1 >= len(body) {
			continue
		}
		e := body[k+1]
		rest := body[k+2:]
		switch {
		case e == 'x':
			if !hex(rest, 2) {
				return pySyntaxErr(line, "(unicode error) truncated \\xXX escape")
			}
		case e == 'u' && !isBytes:
			if !hex(rest, 4) {
				return pySyntaxErr(line, "(unicode error) truncated \\uXXXX escape")
			}
		case e == 'U' && !isBytes:
			if !hex(rest, 8) {
				return pySyntaxErr(line, "(unicode error) truncated \\UXXXXXXXX escape")
			}
			var v uint64
			fmt.Sscanf(rest[:8], "%x", &v)
			if v > 0x10FFFF {
				return pySyntaxErr(line, "(unicode error) illegal Unicode character")
			}
		case e == 'N' && !isBytes:
			if !strings.HasPrefix(rest, "{") || !strings.Contains(rest, "}") {
				return pySyntaxErr(line, "(unicode error) malformed \\N character escape")
			}
			name := rest[1:strings.Index(rest, "}")]
			if name == "" {
				return pySyntaxErr(line, "(unicode error) malformed \\N character escape")
			}
			if _, ok := runename.Lookup(name); !ok && t.unverified == "" {
				t.unverified = fmt.Sprintf("the \\N{%s} escape names a character gottp doesn't know", name)
			}
		}
		k++
	}
	return nil
}

// pyScanFString scans an f-string's body from src[j] to its closing
// quote, as Python 3.12 does: a replacement field's expression may hold
// strings with the same quote, and brackets. It returns the end (after
// the quote) and the fields' expressions.
func pyScanFString(src string, j int, quote string, raw bool, line *int, fstrings int) (int, []pyField, error) {
	n := len(src)
	startLine := *line
	var fields []pyField
	// loose: a format spec of a single-quoted f-string has a newline,
	// which Python 3.12 takes in some specs only.
	loose := false
	var scanLiteral func(j int, inSpec bool) (int, error)
	// scanField scans a replacement field's expression from src[j] (after
	// "{") through its "}".
	scanField := func(j int) (int, error) {
		depth := 0
		exprStart := j
		exprEnd := -1
		fieldLine := *line
		unchecked := false
		for j < n {
			c := src[j]
			switch {
			case c == '\n':
				// Python 3.12 takes a newline in a single-quoted
				// f-string's field by rules gottp doesn't check
				// (f"{\n1}" but not f"{1!\nr}").
				if len(quote) == 1 {
					unchecked = true
				}
				*line++
				j++
			case c == '"' || c == '\'':
				// A quote in a field starts a string, its own quote too
				// (PEP 701: f"{"a"}").
				t, err := pyScanStringIn(src, j, "", *line, fstrings)
				if err != nil {
					return 0, err
				}
				*line += strings.Count(src[t.start:t.end], "\n")
				j = t.end
			case IdentStartAt(src, j):
				e := IdentEnd(src, j)
				if e < n && (src[e] == '"' || src[e] == '\'') && pyValidPrefix(src[j:e]) {
					t, err := pyScanStringIn(src, e, src[j:e], *line, fstrings)
					if err != nil {
						return 0, err
					}
					*line += strings.Count(src[t.start:t.end], "\n")
					j = t.end
					continue
				}
				j = e
			case c == '(' || c == '[' || c == '{':
				depth++
				j++
			case (c == ')' || c == ']') && depth > 0:
				depth--
				j++
			case c == '}' && depth > 0:
				depth--
				j++
			case c == '}':
				if exprEnd < 0 {
					exprEnd = j
				}
				fields = append(fields, pyField{text: src[exprStart:exprEnd], line: fieldLine, unchecked: unchecked})
				return j + 1, nil
			case depth == 0 && c == '!' && !(j+1 < n && src[j+1] == '='):
				if exprEnd < 0 {
					exprEnd = j
				}
				k := j + 1
				if k >= n || strings.IndexByte("sra", src[k]) < 0 {
					return 0, pySyntaxErr(fieldLine, "f-string: invalid conversion character: expected 's', 'r', or 'a'")
				}
				k++
				for k < n && (src[k] == ' ' || src[k] == '\t') {
					k++
				}
				if k < n && (src[k] == '\n' || src[k] == '#' || src[k] == '\\') {
					// f"{1!r\n}": Python 3.12 takes a newline or a
					// comment here, by rules gottp doesn't check.
					unchecked = true
					j = k
					continue
				}
				if k >= n || (src[k] != ':' && src[k] != '}') {
					return 0, pySyntaxErr(fieldLine, "f-string: expecting '}'")
				}
				j = k
			case depth == 0 && c == ':':
				if exprEnd < 0 {
					exprEnd = j
				}
				k, err := scanLiteral(j+1, true)
				if err != nil {
					return 0, err
				}
				unchecked = unchecked || loose
				fields = append(fields, pyField{text: src[exprStart:exprEnd], line: fieldLine, unchecked: unchecked})
				return k, nil
			case depth == 0 && c == '=' && exprEnd < 0:
				prev := byte(0)
				if j > exprStart {
					prev = src[j-1]
				}
				if j+1 < n && src[j+1] == '=' {
					j += 2
					continue
				}
				if strings.IndexByte("=!<>:", prev) >= 0 {
					j++
					continue
				}
				// A self-documenting field: {x=}.
				k := j + 1
				for k < n && (src[k] == ' ' || src[k] == '\t') {
					k++
				}
				if k < n && (src[k] == '}' || src[k] == '!' || src[k] == ':') {
					exprEnd = j
					j = k
					continue
				}
				j++
			case c == '#':
				// Python 3.12 reads a comment in a field to the end of
				// its line (in a single-quoted f-string, the field must
				// go on past it); gottp doesn't check such a field.
				unchecked = true
				for j < n && src[j] != '\n' {
					j++
				}
			case c == '\\' && j+1 < n && src[j+1] == '\n':
				*line++
				j += 2
			default:
				j++
			}
		}
		return 0, pySyntaxErr(startLine, "unterminated f-string literal")
	}
	// scanLiteral scans literal text (or a format spec, inSpec) up to the
	// closing quote (or, in a spec, the field's "}").
	scanLiteral = func(j int, inSpec bool) (int, error) {
		for j < n {
			c := src[j]
			switch {
			case !inSpec && strings.HasPrefix(src[j:], quote):
				return j + len(quote), nil
			case c == '\\':
				if j+1 < n && src[j+1] == '\n' {
					*line++
				}
				// A { or } after a backslash is a field's or a literal
				// brace's, raw (rf"\{k}") or not.
				if j+1 >= n || (src[j+1] != '{' && src[j+1] != '}') {
					j += 2
				} else {
					j++
				}
			case c == '\n':
				if len(quote) == 1 {
					if !inSpec {
						return 0, pySyntaxErr(startLine, "unterminated f-string literal")
					}
					loose = true
				}
				*line++
				j++
			case c == '{':
				if !inSpec && j+1 < n && src[j+1] == '{' {
					j += 2
					continue
				}
				k, err := scanField(j + 1)
				if err != nil {
					return 0, err
				}
				j = k
			case c == '}':
				if inSpec {
					return j + 1, nil
				}
				if j+1 < n && src[j+1] == '}' {
					j += 2
					continue
				}
				return 0, pySyntaxErr(*line, "f-string: single '}' is not allowed")
			case inSpec && (c == '"' || c == '\'') && strings.HasPrefix(src[j:], quote):
				return 0, pySyntaxErr(startLine, "f-string: expecting '}'")
			default:
				j++
			}
		}
		if len(quote) == 3 {
			return 0, pySyntaxErr(startLine, "unterminated triple-quoted f-string literal")
		}
		return 0, pySyntaxErr(startLine, "unterminated f-string literal")
	}
	end, err := scanLiteral(j, false)
	return end, fields, err
}

// pyMaxIndent is how many indentation levels Python's tokenizer allows,
// the module's included (MAXINDENT).
const pyMaxIndent = 100

// pyMaxBrackets is how deep brackets may nest in Python 3.12 (MAXLEVEL).
const pyMaxBrackets = 200

func pyASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// pyXID reports whether r is in XID_Start (start) or XID_Continue, the
// characters Python takes for a name: ID_Start (ID_Continue) characters
// whose NFKC form is a name's start (a name's characters), so a name's
// NFKC form is a name too. U+037A, U+309B and U+0E33 (at the start) are
// letters, or Other_ID_Start, that aren't.
func pyXID(r rune, start bool) bool {
	id := func(r rune, start bool) bool {
		if unicode.In(r, unicode.Pattern_Syntax, unicode.Pattern_White_Space) {
			return false
		}
		if start {
			return IsIdentStartRune(r)
		}
		return IsIdentRune(r)
	}
	if !id(r, start) {
		return false
	}
	for k, n := range norm.NFKC.String(string(r)) {
		if !id(n, start && k == 0) {
			return false
		}
	}
	return true
}
