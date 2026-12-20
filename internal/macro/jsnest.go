package macro

import (
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// JSSourceNest is gottp's limit of how deeply JavaScript source may nest
// for goja to compile it: a macro's source, and a string a macro passes
// to eval, Function or another of goja's compile paths (#975). goja's
// parser and compiler recurse on Go's stack, a level of nesting at a
// time, and past about 480,000 nested brackets (or a few million
// operators in one expression) they overflowed it: a fatal error that
// ended the host process, whatever the macro limits and with or without
// the Sandbox.
//
// Each bracket ((, [, {, and a template's ${) still open counts 2, and
// each name, literal or operator in one unbroken expression or
// statement chain counts 1: a comma, a semicolon, a closing bracket or
// a line where a statement ends starts the count again at its
// bracket's. The limit is 200,000, a nesting of 100,000 brackets: at
// most about a quarter of Go's 1 GB stack, measured for the deepest
// shapes (arrows, functions, classes, objects, templates). A regular
// expression literal's groups open at once count 1 each (goja's regular
// expression parser recurses a group at a time, and overflowed the
// stack at a few million). A source that nests deeper fails with a loud
// error naming this limit.
//
// A source shorter than JSSourceNest/2 bytes can't reach it (no byte
// counts more than 2), so it isn't scanned: the check costs nothing for
// a source of usual size.
var JSSourceNest = 200_000

// sourceNestError is the error of a source that nests past
// JSSourceNest, at byte offset at.
func sourceNestError(at int) error {
	return &limitError{fmt.Sprintf("JavaScript source nested too deeply for gottp to compile, at byte %d (gottp's limit: %d nested brackets, JSSourceNest; each name or operator in one unbroken expression counts half a bracket)", at, JSSourceNest/2), ErrLimit}
}

// jsSourceNest reports the byte offset where src first nests past
// JSSourceNest, or -1 when it doesn't (see JSSourceNest). It is one pass
// over src, a rough lexer: it skips strings, comments, template text and
// regular expression literals, so a bracket inside one doesn't count.
// Where it can't tell a regular expression from a division it errs
// toward counting more, never less.
func jsSourceNest(src string) int {
	if len(src) < JSSourceNest/2 {
		return -1
	}
	const (
		bracket = 2
		token   = 1
	)
	type frame struct {
		open     byte  // '(', '[', '{' or '`' (a template's ${)
		restore  int64 // the cost before the bracket opened
		base     int64 // the cost just inside it, where a comma resets it
		ctrlHead bool  // the ( of if, while, for or with: its statement nests
	}
	var (
		stack []frame
		cost  int64
		limit = int64(JSSourceNest)
		// last is the kind of the previous token: what a / after it is
		// and whether a line break after it can end a statement.
		last    = lastNone
		lastCtl bool // the previous token was if, while, for or with
		newline bool // a line break since the previous token
	)
	reset := func() {
		if n := len(stack); n > 0 {
			cost = stack[n-1].base
		} else {
			cost = 0
		}
	}
	add := func(w int64) bool {
		cost += w
		return cost > limit
	}
	n := len(src)
	i := 0
	if n >= 2 && src[0] == '#' && src[1] == '!' {
		i = jsLineEnd(src, i)
	}
	// startTok begins a token of kind k at i: a line break before it
	// ends the statement where the previous token can end one and this
	// one can't go on from it (automatic semicolon insertion, roughly).
	startTok := func(k int, word string) {
		if newline && last == lastEnd && startsStatement(k, word) {
			reset()
		}
		newline = false
	}
	for i < n {
		c := src[i]
		switch {
		case c == '\n' || c == '\r':
			newline = true
			i++
			continue
		case c == ' ' || c == '\t' || c == '\v' || c == '\f':
			i++
			continue
		case c >= 0x80:
			// U+2028 and U+2029 end a line; other spaces (U+00A0,
			// U+FEFF, Zs) separate tokens as a space does.
			if r, size := utf8.DecodeRuneInString(src[i:]); jsSpace(r) {
				newline = newline || r == 0x2028 || r == 0x2029
				i += size
				continue
			}
		case c == '/' && i+1 < n && src[i+1] == '/':
			i = jsLineEnd(src, i)
			continue
		case c == '/' && i+1 < n && src[i+1] == '*':
			i += 2
			for i < n && !(src[i] == '*' && i+1 < n && src[i+1] == '/') {
				if jsLineTerminatorAt(src, i) > 0 {
					newline = true
				}
				i++
			}
			i += 2
			continue
		}
		at := i
		switch {
		case c == '"' || c == '\'':
			startTok(kindLiteral, "")
			i = skipQuoted(src, i)
			last, lastCtl = lastEnd, false
			if add(token) {
				return at
			}
		case c == '`':
			startTok(kindLiteral, "")
			var open bool
			i, open = skipTemplate(src, i+1)
			if open {
				stack = append(stack, frame{open: '`', restore: cost, base: cost + bracket})
				if add(bracket) {
					return at
				}
				last, lastCtl = lastNone, false
				continue
			}
			last, lastCtl = lastEnd, false
			if add(token) {
				return at
			}
		case c == '(' || c == '[' || c == '{':
			startTok(kindOpen, "")
			stack = append(stack, frame{open: c, restore: cost, base: cost + bracket, ctrlHead: c == '(' && lastCtl})
			i++
			last, lastCtl = lastNone, false
			if add(bracket) {
				return at
			}
		case c == ')' || c == ']' || c == '}':
			newline = false
			i++
			k := len(stack)
			if k == 0 {
				// Unbalanced: goja rejects it; count it as a token.
				last, lastCtl = lastEnd, false
				if add(token) {
					return at
				}
				continue
			}
			f := stack[k-1]
			stack = stack[:k-1]
			cost = f.restore
			if f.open == '`' && c == '}' {
				// The end of a template's ${...}: the template goes on.
				var open bool
				i, open = skipTemplate(src, i)
				if open {
					stack = append(stack, frame{open: '`', restore: cost, base: cost + bracket})
					if add(bracket) {
						return at
					}
					last, lastCtl = lastNone, false
					continue
				}
			}
			last, lastCtl = lastEnd, false
			if f.ctrlHead {
				// if (...), while (...), for (...), with (...): the
				// statement after it is inside it, whatever line it is on.
				last = lastNone
			}
			if add(token) {
				return at
			}
		case c == ',' || c == ';':
			newline = false
			i++
			reset()
			last, lastCtl = lastNone, false
		case jsIdentStart(c):
			j := identEnd(src, i)
			word := src[i:j]
			startTok(kindWord, word)
			i = j
			ctl, ends := jsKeyword(word)
			if ends {
				last = lastEnd
			} else {
				last = lastNone
			}
			lastCtl = ctl
			if add(token) {
				return at
			}
		case c >= '0' && c <= '9' || c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9':
			startTok(kindLiteral, "")
			j := i + 1
			for j < n && (jsIdentPart(src[j]) || src[j] == '.' ||
				(src[j] == '+' || src[j] == '-') && (src[j-1] == 'e' || src[j-1] == 'E')) {
				j++
			}
			i = j
			last, lastCtl = lastEnd, false
			if add(token) {
				return at
			}
		case c == '/' && last != lastEnd:
			// A regular expression literal: after an operator, an open
			// bracket, a keyword or the start, as the parser reads it.
			// goja's regular expression parser recurses a group at a
			// time too, and regexp2 a group or a class subtracted from
			// a class: each open at once, by the reading that nests it
			// more (regexpDepth), counts 1 while the literal is read.
			startTok(kindLiteral, "")
			var groups int64
			i, groups = skipRegexp(src, i+1)
			last, lastCtl = lastEnd, false
			if add(token + groups) {
				return at
			}
			cost -= groups
		default:
			op := jsPunctuator(src[i:])
			startTok(kindOp, op)
			i += len(op)
			last, lastCtl = lastNone, false
			if op == "++" || op == "--" {
				last = lastEnd
			}
			if add(token) {
				return at
			}
		}
	}
	return -1
}

// What the previous token was, for jsSourceNest: one that can end an
// expression (a name, a literal, a closing bracket) or not.
const (
	lastNone = iota
	lastEnd
)

// Token kinds for startsStatement.
const (
	kindWord = iota
	kindLiteral
	kindOpen
	kindOp
)

// startsStatement reports whether a token of kind k (word, its text)
// after a line break, after a token that can end an expression, begins
// a new statement rather than going on with the expression: a name or a
// literal does, but not a keyword that only goes on (in, instanceof,
// else, catch, finally), an operator, ( or [ (a call, an index).
func startsStatement(k int, word string) bool {
	switch k {
	case kindLiteral:
		return true
	case kindWord:
		switch word {
		case "in", "instanceof", "else", "catch", "finally", "of":
			return false
		}
		return true
	case kindOp:
		return word == "!" || word == "~"
	}
	// ( [ {: a call, an index or a block; { starts a statement, but a
	// bracket counts on its own anyway.
	return false
}

// jsKeyword reports whether word is one whose ( heads a nested
// statement (ctl: if, while, for, with), and whether it can end an
// expression (ends: a name, this, null, true, false, super; not another
// reserved word).
func jsKeyword(word string) (ctl, ends bool) {
	switch word {
	case "if", "while", "for", "with":
		return true, false
	case "break", "case", "catch", "class", "const", "continue", "debugger", "default", "delete", "do",
		"else", "export", "extends", "finally", "function", "import", "in", "instanceof", "new", "return",
		"switch", "throw", "try", "typeof", "var", "void", "yield", "let", "await", "of":
		return false, false
	}
	return false, true
}

// jsSpace reports whether r, past ASCII, is white space or a line
// terminator to JavaScript.
func jsSpace(r rune) bool {
	return r == 0x2028 || r == 0x2029 || r == 0xFEFF || unicode.Is(unicode.Zs, r)
}

// identEnd returns the offset just past the name (or keyword) at i.
func identEnd(src string, i int) int {
	i++
	for i < len(src) {
		c := src[i]
		if c < 0x80 {
			if !jsIdentPart(c) {
				return i
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(src[i:])
		if jsSpace(r) {
			return i
		}
		i += size
	}
	return i
}

func jsIdentStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || c == '\\' || c >= 0x80
}

func jsIdentPart(c byte) bool {
	return jsIdentStart(c) || c >= '0' && c <= '9'
}

// jsPunctuators are JavaScript's punctuators longer than one character,
// longest first.
var jsPunctuators = []string{
	">>>=", "...", "===", "!==", "**=", "<<=", ">>=", ">>>", "&&=", "||=", "??=",
	"=>", "==", "!=", "<=", ">=", "&&", "||", "??", "?.", "++", "--", "+=", "-=", "*=", "/=", "%=",
	"&=", "|=", "^=", "**", "<<", ">>",
}

// jsPunctuator is the punctuator s starts with (one character, if none
// longer matches).
func jsPunctuator(s string) string {
	for _, p := range jsPunctuators {
		if len(s) >= len(p) && s[:len(p)] == p {
			return p
		}
	}
	return s[:1]
}

// jsLineTerminatorAt is the size of the line terminator at src[i] (LF,
// CR, U+2028 or U+2029, as goja's lexer ends a line), or 0.
func jsLineTerminatorAt(src string, i int) int {
	switch src[i] {
	case '\n', '\r':
		return 1
	case 0xE2:
		if i+2 < len(src) && src[i+1] == 0x80 && (src[i+2] == 0xA8 || src[i+2] == 0xA9) {
			return 3
		}
	}
	return 0
}

// jsLineEnd is the offset of the first line terminator at or after i
// (jsLineTerminatorAt), or len(src): where a // comment ends.
func jsLineEnd(src string, i int) int {
	for i < len(src) && jsLineTerminatorAt(src, i) == 0 {
		i++
	}
	return i
}

// skipQuoted returns the offset just past the string literal at i.
func skipQuoted(src string, i int) int {
	q := src[i]
	i++
	for i < len(src) {
		switch src[i] {
		case q:
			return i + 1
		case '\\':
			i += 2
			continue
		case '\n', '\r':
			return i // unterminated: goja rejects it
		}
		i++
	}
	return i
}

// skipTemplate scans template text from i (just past ` or a ${...}'s
// }): it returns the offset past the closing `, or, open true, past a
// ${ that starts a substitution.
func skipTemplate(src string, i int) (int, bool) {
	for i < len(src) {
		switch src[i] {
		case '`':
			return i + 1, false
		case '\\':
			i += 2
			continue
		case '$':
			if i+1 < len(src) && src[i+1] == '{' {
				return i + 2, true
			}
		}
		i++
	}
	return i, false
}

// skipRegexp returns the offset just past the regular expression
// literal whose body starts at i, and the most groups or subtracted classes open
// at once in it (regexpDepth).
func skipRegexp(src string, i int) (int, int64) {
	start := i
	class := false
	for i < len(src) {
		switch src[i] {
		case '\\':
			i += 2
			continue
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				body := src[start:i]
				i++
				flags := i
				for i < len(src) && jsIdentPart(src[i]) {
					i++
				}
				uni := rxNotUnicode
				if strings.IndexByte(src[flags:i], 'u') >= 0 {
					uni = rxUnicodeFlag
				}
				most, _ := regexpDepth(body, uni, math.MaxInt)
				return i, int64(most)
			}
		case '\n', '\r', 0xE2:
			if jsLineTerminatorAt(src, i) > 0 {
				return i, 0 // unterminated: goja rejects it
			}
		}
		i++
	}
	return i, 0
}
