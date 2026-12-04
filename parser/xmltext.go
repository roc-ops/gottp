package parser

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// xmlTextProblem is one thing in a template's text that Python's XML
// parser (expat, which TTP reads a template with) rejects.
type xmlTextProblem struct {
	line      int // 1-based
	what, fix string
}

// xmlTextProblems finds, in a template's whole text outside comments,
// CDATA sections and processing instructions, what Python's XML parser
// rejects in text or in a quoted attribute value: a raw "<" that starts
// no markup, an "&" that starts no well-formed entity (one of the five
// predefined ones, or a character reference to a character XML allows),
// a "]]>" outside CDATA, and a raw character XML doesn't allow. It reports
// each kind once per line, in order (#570 review 3). It checks nothing
// else of the XML's form: gottp's own reading of the template does.
func xmlTextProblems(text string) []xmlTextProblem {
	var out []xmlTextProblem
	seen := map[string]bool{}
	line := 1
	add := func(what, fix string) {
		k := fmt.Sprint(line, "\x00", what)
		if !seen[k] {
			seen[k] = true
			out = append(out, xmlTextProblem{line, what, fix})
		}
	}
	// skip moves past the first end after i, counting lines; to the text's
	// end when there is none.
	skip := func(i int, end string) int {
		j := strings.Index(text[i:], end)
		if j < 0 {
			j = len(text) - i
		} else {
			j += len(end)
		}
		line += strings.Count(text[i:i+j], "\n")
		return i + j
	}
	// char checks the text at i outside markup and returns the index after
	// what it read. inAttr is the quote of the attribute value it is in.
	char := func(i int, inAttr bool) int {
		switch c := text[i]; {
		case c == '\n':
			line++
		case c == '&':
			n, problem := xmlEntity(text[i:])
			if problem != "" {
				add(problem, "write &amp; for a literal &")
				return i + 1
			}
			return i + n
		case c == '<' && inAttr:
			add("an attribute value has a raw <", "write &lt;")
		case c == ']' && !inAttr && strings.HasPrefix(text[i:], "]]>"):
			add(`"]]>" outside CDATA`, "write ]]&gt;")
			return i + 3
		default:
			r, n := utf8.DecodeRuneInString(text[i:])
			if !xmlChar(r) || (r == utf8.RuneError && n == 1) {
				add(fmt.Sprintf("the character %U is not one XML allows", r), "remove it")
			}
			return i + n
		}
		return i + 1
	}
	for i := 0; i < len(text); {
		if text[i] != '<' {
			i = char(i, false)
			continue
		}
		rest := text[i:]
		switch {
		case strings.HasPrefix(rest, "<!--"):
			i = skip(i, "-->")
		case strings.HasPrefix(rest, "<![CDATA["):
			i = skip(i, "]]>")
		case strings.HasPrefix(rest, "<?"):
			i = skip(i, "?>")
		case len(rest) > 1 && (rest[1] == '/' || xmlNameStart(rest[1:])):
			// A tag: its quoted attribute values are text.
			i++
			var quote byte
			for i < len(text) {
				c := text[i]
				switch {
				case quote != 0 && c == quote:
					quote = 0
				case quote != 0:
					i = char(i, true)
					continue
				case c == '"' || c == '\'':
					quote = c
				case c == '\n':
					line++
				case c == '>':
				}
				i++
				if c == '>' && quote == 0 {
					break
				}
			}
		default:
			add("a raw < that starts no tag", "write &lt;")
			i++
		}
	}
	return out
}

// xmlNameStart reports whether s starts with a character an XML name may
// start with (a letter, _ or :, or any non-ASCII character).
func xmlNameStart(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return r == '_' || r == ':' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= 0x80
}

// xmlChar reports whether XML allows r: #x9 | #xA | #xD | [#x20-#xD7FF] |
// [#xE000-#xFFFD] | [#x10000-#x10FFFF].
func xmlChar(r rune) bool {
	return r == 0x9 || r == 0xA || r == 0xD || r >= 0x20 && r <= 0xD7FF ||
		r >= 0xE000 && r <= 0xFFFD || r >= 0x10000 && r <= 0x10FFFF
}

// xmlEntity reads the entity s starts with ("&..."), as Python's XML
// parser with no DTD does, and returns its length, or what is wrong
// with it.
func xmlEntity(s string) (int, string) {
	end := strings.IndexByte(s, ';')
	if end < 0 {
		return 0, "a raw & that starts no XML entity"
	}
	body := s[1:end]
	switch body {
	case "lt", "gt", "amp", "quot", "apos":
		return end + 1, ""
	}
	digits, base := "", 10
	switch {
	case strings.HasPrefix(body, "#x"):
		digits, base = body[2:], 16
	case strings.HasPrefix(body, "#"):
		digits = body[1:]
	default:
		return 0, "a raw & that starts no XML entity"
	}
	if digits == "" {
		return 0, "a raw & that starts no XML entity"
	}
	v := 0
	for _, c := range digits {
		d := -1
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case base == 16 && c >= 'a' && c <= 'f':
			d = int(c-'a') + 10
		case base == 16 && c >= 'A' && c <= 'F':
			d = int(c-'A') + 10
		}
		if d < 0 {
			return 0, "a raw & that starts no XML entity"
		}
		if v <= 0x10FFFF {
			v = v*base + d
		}
	}
	if v > 0x10FFFF || !xmlChar(rune(v)) {
		return 0, fmt.Sprintf("the character reference &%s; is to a character XML doesn't allow", body)
	}
	return end + 1, ""
}
