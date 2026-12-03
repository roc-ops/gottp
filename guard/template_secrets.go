package guard

import (
	"sort"
	"strings"
)

// A template's placeholders ({{ name | WORD | default("x") }}) are template
// syntax, not values: the secret rules must not read a placeholder's name,
// filters or "|" as a secret (#501). Literal text a person wrote in a
// placeholder's arguments can still hold a real secret, so it is scanned.

// placeholder is one {{ … }} on a template line: [start, end) in the line,
// and the literal arguments of its functions.
type placeholder struct {
	start, end int
	args       []tmplArg
	// pipes are the body's top-level "|"; parens its functions' "(…)" and
	// quotes its quoted strings outside them, [start, end) with the
	// brackets or quotes.
	pipes          []int
	parens, quotes [][2]int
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
		p := placeholder{start: i}
		if !placeholderEnd(line, i+2, &p) {
			break
		}
		out = append(out, p)
		i = p.end
	}
	return out
}

// placeholderEnd reads a placeholder's body from i into p: the index after
// its closing "}}", the literal arguments of its functions, and its pipes,
// parentheses and quoted strings.
func placeholderEnd(line string, i int, p *placeholder) bool {
	for i < len(line) {
		switch c := line[i]; {
		case c == '}' && i+1 < len(line) && line[i+1] == '}':
			p.end = i + 2
			return true
		case c == '"' || c == '\'':
			e, ok := quoteEnd(line, i)
			if !ok {
				return false
			}
			p.quotes = append(p.quotes, [2]int{i, e})
			i = e
		case c == '(':
			fn := funcName(line, i)
			e, as, ok := argsEnd(line, i+1, fn)
			if !ok {
				return false
			}
			p.args = append(p.args, as...)
			p.parens = append(p.parens, [2]int{i, e})
			i = e
		case c == '|':
			p.pipes = append(p.pipes, i)
			i++
		default:
			i++
		}
	}
	return false
}

// segments are the views of a placeholder's text outside its functions'
// parentheses: each "|"-separated part of its body, with the parentheses
// and quoted strings blanked, and each quoted string's text. skip is the
// variable's name, [start, end) in the line: a hit inside it is not one.
// The body is blanked once, so the views cost the body's length.
func (p placeholder) segments(line string) (views [][2]int, blanked []string, skip [2]int) {
	bodyStart, bodyEnd := p.start+2, p.end-2
	b := []byte(line[bodyStart:bodyEnd])
	for _, rs := range [][][2]int{p.parens, p.quotes} {
		for _, r := range rs {
			for j := max(r[0], bodyStart); j < min(r[1], bodyEnd); j++ {
				b[j-bodyStart] = ' '
			}
		}
	}
	body := string(b)
	bounds := append(append([]int{bodyStart - 1}, p.pipes...), bodyEnd)
	for k := 0; k+1 < len(bounds); k++ {
		s, e := bounds[k]+1, bounds[k+1]
		part := body[s-bodyStart : e-bodyStart]
		if k == 0 {
			j := 0
			for j < len(part) && part[j] == ' ' {
				j++
			}
			n := j
			for n < len(part) && part[n] != ' ' {
				n++
			}
			skip = [2]int{s + j, s + n}
		}
		views = append(views, [2]int{s, e})
		blanked = append(blanked, part)
	}
	for _, q := range p.quotes {
		if q[1]-q[0] > 2 {
			views = append(views, [2]int{q[0] + 1, q[1] - 1})
			blanked = append(blanked, line[q[0]+1:q[1]-1])
		}
	}
	return views, blanked, skip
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

// valueWindow is how much of the line on each side of a placeholder the
// view of its second and later values holds.
const valueWindow = 256

// values are a placeholder's default(...) and set(...) literals: each is
// a value the variable takes. A set(...) of the variable's own name
// ({{ password | set(password) }}) names it, not a value.
func (p placeholder) values(line string) []tmplArg {
	body := strings.TrimLeft(line[p.start+2:p.end-2], " \t")
	name := body[:len(body)-len(strings.TrimLeft(body, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-."))]
	var out []tmplArg
	for _, a := range p.args {
		if a.fn == "default" || (a.fn == "set" && line[a.start:a.end] != name) {
			out = append(out, a)
		}
	}
	return out
}

// templateSecretHits finds the secrets in one template line. The rules read
//
//   - the line with each placeholder masked to one word;
//   - the line with each placeholder replaced by its first default(...) or
//     set(...) literal, as the value the variable takes (one view for all
//     placeholders), and, for a placeholder's later literals, the line
//     around it (valueWindow bytes each side) with it replaced by each;
//   - each literal argument of a placeholder's functions on its own (a
//     set("password x") or re("secret x") is person-written text); in a
//     re(...) argument, a value that is only regex syntax (re("password
//     \\S+")) is the pattern, not a secret;
//   - each "|"-separated part of a placeholder, with its functions'
//     parentheses blanked, and each quoted string in it outside them
//     ({{ x | password hunter2 }}, a macro's "{{ enable secret x }}"),
//     but not the variable's name.
//
// Each view's length is bounded by the line's, or by a placeholder's
// body plus the windows, so a line costs near-linear time however many
// placeholders and literals it holds. Columns are mapped back to the
// line; a value found by more than one reading is one hit.
func templateSecretHits(line string) []hit {
	phs := placeholders(line)
	if len(phs) == 0 {
		return scanSecrets(line, true)
	}
	type view struct {
		text   string
		origin []int
		re     bool // a re(...) argument
		skip   [2]int
	}
	vals := make([][]tmplArg, len(phs))
	for k, p := range phs {
		vals[k] = p.values(line)
	}
	// masked builds line[lo:hi] with each placeholder in it masked, or
	// replaced by the literal sub gives for it. A placeholder lo or hi cuts
	// is masked whole.
	masked := func(lo, hi int, sub func(k int) (tmplArg, bool)) view {
		var b strings.Builder
		var origin []int
		at := lo
		first := sort.Search(len(phs), func(k int) bool { return phs[k].end > lo })
		for k := first; k < len(phs) && phs[k].start < hi; k++ {
			p := phs[k]
			for j := at; j < p.start; j++ {
				b.WriteByte(line[j])
				origin = append(origin, j)
			}
			if a, ok := sub(k); ok {
				for j := a.start; j < a.end; j++ {
					b.WriteByte(line[j])
					origin = append(origin, j)
				}
			} else {
				b.WriteString(placeholderMask)
				for j := range len(placeholderMask) {
					origin = append(origin, min(p.start+j, p.end-1))
				}
			}
			at = max(at, p.end)
		}
		for j := at; j < hi; j++ {
			b.WriteByte(line[j])
			origin = append(origin, j)
		}
		return view{text: b.String(), origin: origin}
	}
	none := func(int) (tmplArg, bool) { return tmplArg{}, false }
	views := []view{masked(0, len(line), none)}
	views = append(views, masked(0, len(line), func(k int) (tmplArg, bool) {
		if len(vals[k]) == 0 {
			return tmplArg{}, false
		}
		return vals[k][0], true
	}))
	for k, p := range phs {
		if len(vals[k]) > 1 {
			lo, hi := windowAround(line, phs, k)
			for _, a := range vals[k][1:] {
				views = append(views, masked(lo, hi, func(j int) (tmplArg, bool) { return a, j == k }))
			}
		}
		for _, a := range p.args {
			origin := make([]int, a.end-a.start)
			for j := range origin {
				origin[j] = a.start + j
			}
			views = append(views, view{text: line[a.start:a.end], origin: origin, re: a.fn == "re"})
		}
		spans, texts, skip := p.segments(line)
		for j, sp := range spans {
			origin := make([]int, sp[1]-sp[0])
			for n := range origin {
				origin[n] = sp[0] + n
			}
			views = append(views, view{text: texts[j], origin: origin, skip: skip})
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
			// The rule may have stripped brackets off the value ("[^"
			// gives "^"), so the whole word it sits in is judged.
			if v.re && regexSyntax(wordAt(v.text, h.col, len(h.value))) {
				continue
			}
			h.col = v.origin[h.col]
			if h.col < v.skip[1] && h.col+len(h.value) > v.skip[0] {
				continue
			}
			k := key{h.col, h.value, h.rule}
			if !seen[k] {
				seen[k] = true
				out = append(out, h)
			}
		}
	}
	return out
}

// windowAround is the part of the line [lo, hi) within valueWindow bytes
// of placeholder k, widened to whole placeholders and cut at spaces, so
// no word is cut off.
func windowAround(line string, phs []placeholder, k int) (lo, hi int) {
	lo, hi = max(0, phs[k].start-valueWindow), min(len(line), phs[k].end+valueWindow)
	if j := sort.Search(k, func(j int) bool { return phs[j].end > lo }); j < k && phs[j].start < lo {
		lo = phs[j].start
	} else if lo > 0 {
		for lo < phs[k].start && line[lo-1] != ' ' {
			lo++
		}
	}
	if j := sort.Search(len(phs), func(j int) bool { return phs[j].end > hi }); j < len(phs) && phs[j].start < hi {
		hi = phs[j].end
	} else if hi < len(line) {
		for hi > phs[k].end && line[hi] != ' ' {
			hi--
		}
	}
	return lo, hi
}

// wordAt is the space-delimited word of text holding [col, col+n).
func wordAt(text string, col, n int) string {
	s, e := col, col+n
	for s > 0 && text[s-1] != ' ' {
		s--
	}
	for e < len(text) && text[e] != ' ' {
		e++
	}
	return text[s:e]
}

// regexSyntax says a value is only regex syntax: made entirely of class
// escapes (\S \s \d \D \w \W \b \B, with any run of backslashes, as a
// template's quoted string doubles them), character classes ([^ ], [^\s]),
// ".", quantifiers (+ * ? {n,m}) and anchors (^ $), and holding at least
// one of them other than an anchor. A literal word ("hunter2") or other
// punctuation ("!@#%^&*") in a pattern still counts as a value.
func regexSyntax(v string) bool {
	construct := false
	for i := 0; i < len(v); {
		switch c := v[i]; c {
		case '\\':
			for i < len(v) && v[i] == '\\' {
				i++
			}
			if i == len(v) || !strings.ContainsRune("sSdDwWbB", rune(v[i])) {
				return false
			}
			construct = true
			i++
		case '.', '+', '*', '?':
			construct = true
			i++
		case '^', '$':
			i++
		case '[':
			// A class of spaces, "^" and class escapes; may be cut off
			// where the rule's value ends.
			i++
			for i < len(v) && v[i] != ']' {
				switch {
				case v[i] == '^' || v[i] == ' ':
					i++
				case v[i] == '\\':
					for i < len(v) && v[i] == '\\' {
						i++
					}
					if i == len(v) || !strings.ContainsRune("sSdDwW", rune(v[i])) {
						return false
					}
					i++
				default:
					return false
				}
			}
			if i < len(v) {
				i++
			}
			construct = true
		case '{':
			// {n}, {n,}, {n,m}; may be cut off at the value's end.
			i++
			for i < len(v) && (isDigit(v[i]) || v[i] == ',') {
				i++
			}
			if i < len(v) {
				if v[i] != '}' {
					return false
				}
				i++
			}
			construct = true
		default:
			return false
		}
	}
	return construct
}
