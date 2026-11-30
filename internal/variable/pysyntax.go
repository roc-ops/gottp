package variable

import (
	"fmt"
	"strings"
)

// PythonSyntaxCheck returns a *PythonSyntaxError when data, a python
// <vars> body, has an error Python's compile is sure to raise, which
// makes Python TTP's load_python log the SyntaxError and load nothing
// from the tag (#413): a bracket never closed, or closed by the wrong
// bracket or by none; a string never closed; a backslash not at a line's
// end; a line indented where no block starts (unexpected indent), not
// indented after a line ending with ":" (expected an indented block), or
// dedented to no outer level. It is conservative: a body whose
// indentation has a tab is not checked for indentation, and nil says only
// that none of these was found, not that Python compiles the body.
func PythonSyntaxCheck(data string) error {
	type logical struct {
		line   int  // its first physical line, from 1
		indent int  // the first physical line's indentation
		tabbed bool // the indentation has a tab
		opener bool // it ends with ":" outside brackets
	}
	var lines []logical
	var stack []byte // open brackets
	var stackLine []int
	lineNo := 1
	atStart := true // at the start of a logical line
	cont := false   // a backslash continues the line
	var cur logical
	have := false // cur has a token
	lastColon := false
	flush := func() {
		if have {
			cur.opener = lastColon
			lines = append(lines, cur)
		}
		have, lastColon = false, false
	}
	errAt := func(line int, msg string) error {
		return &PythonSyntaxError{Msg: fmt.Sprintf("%s (line %d)", msg, line)}
	}
	n := len(data)
	for i := 0; i < n; {
		c := data[i]
		if atStart && len(stack) == 0 && !cont {
			// Indentation.
			j, width, tabbed := i, 0, false
			for j < n && (data[j] == ' ' || data[j] == '\t' || data[j] == '\f') {
				switch data[j] {
				case ' ':
					width++
				case '\t':
					width = (width/8 + 1) * 8
					tabbed = true
				case '\f':
					width = 0
				}
				j++
			}
			atStart = false
			if j >= n || data[j] == '\n' || data[j] == '\r' || data[j] == '#' {
				// A blank or comment line: no indentation.
				i = j
				continue
			}
			cur = logical{line: lineNo, indent: width, tabbed: tabbed}
			have = true
			i = j
			continue
		}
		atStart = false
		switch {
		case c == '\n':
			lineNo++
			i++
			if cont {
				cont = false
				continue
			}
			if len(stack) == 0 {
				flush()
				atStart = true
			}
			continue
		case c == '\r':
			i++
			continue
		case c == '#':
			for i < n && data[i] != '\n' {
				i++
			}
			continue
		case c == '\\':
			if i+1 < n && data[i+1] == '\n' {
				cont = true
				i++
				continue
			}
			if i+2 < n && data[i+1] == '\r' && data[i+2] == '\n' {
				cont = true
				i += 2
				continue
			}
			if i+1 >= n {
				return errAt(lineNo, "unexpected EOF while parsing")
			}
			return errAt(lineNo, "unexpected character after line continuation character")
		case c == ' ' || c == '\t' || c == '\f':
			i++
			continue
		}
		have = true
		lastColon = false
		switch {
		case c == '(' || c == '[' || c == '{':
			stack = append(stack, c)
			stackLine = append(stackLine, lineNo)
			i++
		case c == ')' || c == ']' || c == '}':
			if len(stack) == 0 {
				return errAt(lineNo, fmt.Sprintf("unmatched '%c'", c))
			}
			open := stack[len(stack)-1]
			if (open == '(' && c != ')') || (open == '[' && c != ']') || (open == '{' && c != '}') {
				return errAt(lineNo, fmt.Sprintf("closing parenthesis '%c' does not match opening parenthesis '%c'", c, open))
			}
			stack, stackLine = stack[:len(stack)-1], stackLine[:len(stackLine)-1]
			i++
		case c == '\'' || c == '"':
			end, nl, ok := scanString(data, i)
			if !ok {
				return errAt(lineNo, "unterminated string literal")
			}
			lineNo += nl
			i = end
		case isIdentStart(c):
			j := i
			for j < n && (isIdentStart(data[j]) || (data[j] >= '0' && data[j] <= '9')) {
				j++
			}
			if j < n && (data[j] == '\'' || data[j] == '"') && isPyStringPrefix(data[i:j]) {
				end, nl, ok := scanString(data, j)
				if !ok {
					return errAt(lineNo, "unterminated string literal")
				}
				lineNo += nl
				i = end
				continue
			}
			i = j
		case c == ':':
			if i+1 < n && data[i+1] == '=' {
				i += 2
				continue
			}
			lastColon = len(stack) == 0
			i++
		default:
			i++
		}
	}
	if len(stack) > 0 {
		return errAt(stackLine[len(stackLine)-1], fmt.Sprintf("'%c' was never closed", stack[len(stack)-1]))
	}
	if cont {
		return errAt(lineNo, "unexpected EOF while parsing")
	}
	flush()
	for _, l := range lines {
		if l.tabbed {
			return nil
		}
	}
	levels := []int{0}
	for k, l := range lines {
		top := levels[len(levels)-1]
		opened := k > 0 && lines[k-1].opener
		switch {
		case opened && l.indent <= top:
			return errAt(l.line, "expected an indented block")
		case opened:
			levels = append(levels, l.indent)
		case l.indent > top:
			return errAt(l.line, "unexpected indent")
		case l.indent < top:
			for len(levels) > 1 && levels[len(levels)-1] > l.indent {
				levels = levels[:len(levels)-1]
			}
			if levels[len(levels)-1] != l.indent {
				return errAt(l.line, "unindent does not match any outer indentation level")
			}
		}
	}
	if len(lines) > 0 && lines[len(lines)-1].opener {
		return errAt(lines[len(lines)-1].line, "expected an indented block")
	}
	return nil
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

// isPyStringPrefix reports whether p is a Python string prefix (r, b, u,
// f, rb, br, fr, rf, in any case).
func isPyStringPrefix(p string) bool {
	switch strings.ToLower(p) {
	case "r", "u", "b", "f", "br", "rb", "fr", "rf":
		return true
	}
	return false
}

// scanString returns the end of the string literal whose quote is at
// data[i], and the newlines it holds; ok is false when it is never
// closed. A backslash skips the character after it (also in a raw
// string, where it keeps a quote from closing it).
func scanString(data string, i int) (end, newlines int, ok bool) {
	q := data[i]
	triple := i+2 < len(data) && data[i+1] == q && data[i+2] == q
	j := i + 1
	if triple {
		j = i + 3
	}
	for j < len(data) {
		switch c := data[j]; {
		case c == '\\':
			if j+1 < len(data) && data[j+1] == '\n' {
				newlines++
			}
			j += 2
			continue
		case c == '\n':
			if !triple {
				return 0, 0, false
			}
			newlines++
		case c == q:
			if !triple {
				return j + 1, newlines, true
			}
			if j+2 < len(data) && data[j+1] == q && data[j+2] == q {
				return j + 3, newlines, true
			}
		}
		j++
	}
	return 0, 0, false
}
