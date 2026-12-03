package guard

import "strings"

// A template's placeholders ({{ name | WORD | default("x") }}) are template
// syntax, not values: the secret rules must not read a placeholder's name,
// filters or "|" as a secret (#501). Literal text a person wrote in a
// placeholder's arguments can still hold a real secret, so it is scanned.

// placeholder is one {{ … }} on a template line: [start, end) in the line,
// and the literal arguments of its functions.
type placeholder struct {
	start, end int
	args       []tmplArg
}

// tmplArg is one argument of a placeholder's function: the function's name
// and the argument's text, [start, end) in the line, without its quotes or
// keyword.
type tmplArg struct {
	fn         string
	start, end int
}

// placeholders finds the {{ … }} on a template line. Quotes inside a
// placeholder are honoured, so "}}" in a quoted argument doesn't end it. An
// unclosed "{{" is not a placeholder.
func placeholders(line string) []placeholder {
	var out []placeholder
	for i := 0; i+1 < len(line); {
		if line[i] != '{' || line[i+1] != '{' {
			i++
			continue
		}
		end, args, ok := placeholderEnd(line, i+2)
		if !ok {
			break
		}
		out = append(out, placeholder{start: i, end: end, args: args})
		i = end
	}
	return out
}

// placeholderEnd reads a placeholder's body from i and returns the index
// after its closing "}}" and the literal arguments of its functions.
func placeholderEnd(line string, i int) (int, []tmplArg, bool) {
	var args []tmplArg
	for i < len(line) {
		switch c := line[i]; {
		case c == '}' && i+1 < len(line) && line[i+1] == '}':
			return i + 2, args, true
		case c == '"' || c == '\'':
			e, ok := quoteEnd(line, i)
			if !ok {
				return 0, nil, false
			}
			i = e
		case c == '(':
			fn := funcName(line, i)
			e, as, ok := argsEnd(line, i+1, fn)
			if !ok {
				return 0, nil, false
			}
			args = append(args, as...)
			i = e
		default:
			i++
		}
	}
	return 0, nil, false
}

// quoteEnd returns the index after the quote that closes the one at i; a
// backslash escapes the next byte.
func quoteEnd(line string, i int) (int, bool) {
	q := line[i]
	for j := i + 1; j < len(line); j++ {
		switch line[j] {
		case '\\':
			j++
		case q:
			return j + 1, true
		}
	}
	return 0, false
}

// funcName is the identifier before the "(" at i, or "".
func funcName(line string, i int) string {
	j := i
	for j > 0 && line[j-1] == ' ' {
		j--
	}
	e := j
	for j > 0 && (isAlnum(line[j-1]) || line[j-1] == '_') {
		j--
	}
	return line[j:e]
}

// argsEnd reads a function's arguments from i (after its "(") and returns
// the index after its ")" and each top-level argument's literal text.
func argsEnd(line string, i int, fn string) (int, []tmplArg, bool) {
	var args []tmplArg
	argStart, depth := i, 0
	for i < len(line) {
		switch c := line[i]; c {
		case '"', '\'':
			e, ok := quoteEnd(line, i)
			if !ok {
				return 0, nil, false
			}
			i = e
			continue
		case '(', '[':
			depth++
		case ']':
			depth--
		case ')':
			if depth > 0 {
				depth--
				break
			}
			args = appendArg(args, line, argStart, i, fn)
			return i + 1, args, true
		case ',':
			if depth == 0 {
				args = appendArg(args, line, argStart, i, fn)
				argStart = i + 1
			}
		}
		i++
	}
	return 0, nil, false
}

// appendArg adds the argument line[s:e], trimmed, without a leading
// keyword= and without its enclosing quotes.
func appendArg(args []tmplArg, line string, s, e int, fn string) []tmplArg {
	for s < e && line[s] == ' ' {
		s++
	}
	for e > s && line[e-1] == ' ' {
		e--
	}
	// keyword=value
	if k := strings.IndexByte(line[s:e], '='); k > 0 && isIdent(strings.TrimRight(line[s:s+k], " ")) {
		s += k + 1
		for s < e && line[s] == ' ' {
			s++
		}
	}
	if e-s >= 2 && (line[s] == '"' || line[s] == '\'') && line[e-1] == line[s] {
		s, e = s+1, e-1
	}
	if s >= e {
		return args
	}
	return append(args, tmplArg{fn: fn, start: s, end: e})
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isAlnum(s[i]) && s[i] != '_' {
			return false
		}
	}
	return true
}

// placeholderMask stands for a placeholder in the text the secret rules
// read: one word, which a rule that captures it drops (unenclose leaves
// nothing of it, and it holds "{{").
const placeholderMask = "{{}}"

// templateSecretHits finds the secrets in one template line. The rules read
//
//   - the line with each placeholder masked to one word;
//   - for each default(...) literal, the line with that placeholder
//     replaced by the literal, as the value the variable takes when the
//     device text has none;
//   - each literal argument of a placeholder's functions on its own (a
//     set("password x") or re("secret x") is person-written text); in a
//     re(...) argument, a value that is only regex syntax (re("password
//     \\S+")) is the pattern, not a secret.
//
// Columns are mapped back to the line; a value found by more than one
// reading is one hit.
func templateSecretHits(line string) []hit {
	phs := placeholders(line)
	if len(phs) == 0 {
		return scanSecrets(line, true)
	}
	type view struct {
		text   string
		origin []int
		re     bool // a re(...) argument
	}
	// masked builds the line with each placeholder masked, but sub's
	// placeholder replaced by line[s:e].
	masked := func(sub, s, e int) view {
		var b strings.Builder
		var origin []int
		at := 0
		for k, p := range phs {
			for j := at; j < p.start; j++ {
				b.WriteByte(line[j])
				origin = append(origin, j)
			}
			if k == sub {
				for j := s; j < e; j++ {
					b.WriteByte(line[j])
					origin = append(origin, j)
				}
			} else {
				b.WriteString(placeholderMask)
				for j := range len(placeholderMask) {
					origin = append(origin, min(p.start+j, p.end-1))
				}
			}
			at = p.end
		}
		for j := at; j < len(line); j++ {
			b.WriteByte(line[j])
			origin = append(origin, j)
		}
		return view{text: b.String(), origin: origin}
	}
	views := []view{masked(-1, 0, 0)}
	for k, p := range phs {
		for _, a := range p.args {
			if a.fn == "default" {
				views = append(views, masked(k, a.start, a.end))
			}
			origin := make([]int, a.end-a.start)
			for j := range origin {
				origin[j] = a.start + j
			}
			views = append(views, view{text: line[a.start:a.end], origin: origin, re: a.fn == "re"})
		}
	}
	type key struct {
		col         int
		value, rule string
	}
	seen := map[key]bool{}
	var out []hit
	for _, v := range views {
		for _, h := range scanSecrets(v.text, true) {
			if v.re && regexSyntax(h.value) {
				continue
			}
			h.col = v.origin[h.col]
			k := key{h.col, h.value, h.rule}
			if !seen[k] {
				seen[k] = true
				out = append(out, h)
			}
		}
	}
	return out
}

// regexSyntax says a value is only regex syntax: with its escapes (\S, or
// \\S in a template's quoted string) and metacharacters taken out, no
// letter or digit is left. A literal word written in a pattern ("hunter2")
// still counts as a value.
func regexSyntax(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' {
			// A run of backslashes escapes the byte after it.
			for i+1 < len(v) && v[i+1] == '\\' {
				i++
			}
			i++
			continue
		}
		if isAlnum(v[i]) {
			return false
		}
	}
	return true
}
