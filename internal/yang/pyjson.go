package yang

import "fmt"

// pyJSONError is the message of the json.JSONDecodeError Python's
// json.loads (CPython's C scanner) raises for text, "" when it parses it.
func pyJSONError(text string) string {
	s := []rune(text)
	p := &pyJSONScan{s: s}
	if len(s) > 0 && s[0] == 0xfeff {
		return p.msg("Unexpected UTF-8 BOM (decode using utf-8-sig)", 0)
	}
	idx := p.ws(0)
	end, err := p.scan(idx, 0)
	if err != "" {
		return err
	}
	end = p.ws(end)
	if end != len(s) {
		return p.msg("Extra data", end)
	}
	return ""
}

type pyJSONScan struct{ s []rune }

// msg is JSONDecodeError's str(): the message and where.
func (p *pyJSONScan) msg(m string, pos int) string {
	line, last := 1, -1
	for i := 0; i < pos && i < len(p.s); i++ {
		if p.s[i] == '\n' {
			line++
			last = i
		}
	}
	return fmt.Sprintf("%s: line %d column %d (char %d)", m, line, pos-last, pos)
}

func (p *pyJSONScan) ws(i int) int {
	for i < len(p.s) && (p.s[i] == ' ' || p.s[i] == '\t' || p.s[i] == '\n' || p.s[i] == '\r') {
		i++
	}
	return i
}

func (p *pyJSONScan) has(i int, word string) bool {
	w := []rune(word)
	if i+len(w) > len(p.s) {
		return false
	}
	for k, r := range w {
		if p.s[i+k] != r {
			return false
		}
	}
	return true
}

// scan is scan_once: the end of the value at idx, or the error message
// (StopIteration is "Expecting value").
func (p *pyJSONScan) scan(idx, depth int) (int, string) {
	if depth > 1000 {
		return 0, "RecursionError"
	}
	if idx >= len(p.s) {
		return 0, p.msg("Expecting value", idx)
	}
	switch p.s[idx] {
	case '"':
		return p.str(idx + 1)
	case '{':
		return p.object(idx+1, depth)
	case '[':
		return p.array(idx+1, depth)
	case 'n':
		if p.has(idx, "null") {
			return idx + 4, ""
		}
	case 't':
		if p.has(idx, "true") {
			return idx + 4, ""
		}
	case 'f':
		if p.has(idx, "false") {
			return idx + 5, ""
		}
	case 'N':
		if p.has(idx, "NaN") {
			return idx + 3, ""
		}
	case 'I':
		if p.has(idx, "Infinity") {
			return idx + 8, ""
		}
	case '-':
		if p.has(idx, "-Infinity") {
			return idx + 9, ""
		}
	}
	return p.number(idx)
}

func isASCIIDigit(r rune) bool { return r >= '0' && r <= '9' }

func (p *pyJSONScan) number(start int) (int, string) {
	idx, end := start, len(p.s)-1
	if p.s[idx] == '-' {
		idx++
		if idx > end {
			return 0, p.msg("Expecting value", start)
		}
	}
	switch c := p.s[idx]; {
	case c >= '1' && c <= '9':
		idx++
		for idx <= end && isASCIIDigit(p.s[idx]) {
			idx++
		}
	case c == '0':
		idx++
	default:
		return 0, p.msg("Expecting value", start)
	}
	if idx < end && p.s[idx] == '.' && isASCIIDigit(p.s[idx+1]) {
		idx += 2
		for idx <= end && isASCIIDigit(p.s[idx]) {
			idx++
		}
	}
	if idx < end && (p.s[idx] == 'e' || p.s[idx] == 'E') {
		e := idx
		idx++
		if idx < end && (p.s[idx] == '-' || p.s[idx] == '+') {
			idx++
		}
		for idx <= end && isASCIIDigit(p.s[idx]) {
			idx++
		}
		if !isASCIIDigit(p.s[idx-1]) {
			idx = e
		}
	}
	return idx, ""
}

// str is scanstring: the end of the string whose content starts at
// begin+1... (end is the index after the opening quote).
func (p *pyJSONScan) str(end int) (int, string) {
	begin := end - 1
	n := len(p.s)
	next := end
	for {
		for ; next < n; next++ {
			c := p.s[next]
			if c == '"' || c == '\\' {
				break
			}
			if c <= 0x1f {
				return 0, p.msg("Invalid control character at", next)
			}
		}
		if next >= n {
			return 0, p.msg("Unterminated string starting at", begin)
		}
		if p.s[next] == '"' {
			return next + 1, ""
		}
		next++ // the backslash
		if next == n {
			return 0, p.msg("Unterminated string starting at", begin)
		}
		c := p.s[next]
		if c != 'u' {
			switch c {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			default:
				return 0, p.msg("Invalid \\escape", next-1)
			}
			next++
			continue
		}
		next++
		e := next + 4
		if e >= n {
			return 0, p.msg("Invalid \\uXXXX escape", next-1)
		}
		var u rune
		for ; next < e; next++ {
			d, ok := hexVal(p.s[next])
			if !ok {
				return 0, p.msg("Invalid \\uXXXX escape", e-5)
			}
			u = u<<4 | d
		}
		// A high surrogate followed by \u and a low one: a pair.
		if u >= 0xd800 && u <= 0xdbff && e+6 < n && p.s[next] == '\\' && p.s[next+1] == 'u' {
			e2 := next + 6
			var u2 rune
			ok := true
			for k := next + 2; k < e2; k++ {
				d, isHex := hexVal(p.s[k])
				if !isHex {
					return 0, p.msg("Invalid \\uXXXX escape", e2-5)
				}
				u2 = u2<<4 | d
			}
			if ok && u2 >= 0xdc00 && u2 <= 0xdfff {
				next = e2
			}
		}
	}
}

func hexVal(r rune) (rune, bool) {
	switch {
	case r >= '0' && r <= '9':
		return r - '0', true
	case r >= 'a' && r <= 'f':
		return r - 'a' + 10, true
	case r >= 'A' && r <= 'F':
		return r - 'A' + 10, true
	}
	return 0, false
}

func (p *pyJSONScan) object(idx, depth int) (int, string) {
	end := len(p.s) - 1
	idx = p.ws(idx)
	if idx > end || p.s[idx] != '}' {
		for {
			if idx > end || p.s[idx] != '"' {
				return 0, p.msg("Expecting property name enclosed in double quotes", idx)
			}
			next, err := p.str(idx + 1)
			if err != "" {
				return 0, err
			}
			idx = p.ws(next)
			if idx > end || p.s[idx] != ':' {
				return 0, p.msg("Expecting ':' delimiter", idx)
			}
			idx = p.ws(idx + 1)
			next, err = p.scan(idx, depth+1)
			if err != "" {
				return 0, err
			}
			idx = p.ws(next)
			if idx <= end && p.s[idx] == '}' {
				break
			}
			if idx > end || p.s[idx] != ',' {
				return 0, p.msg("Expecting ',' delimiter", idx)
			}
			idx = p.ws(idx + 1)
		}
	}
	return idx + 1, ""
}

func (p *pyJSONScan) array(idx, depth int) (int, string) {
	end := len(p.s) - 1
	idx = p.ws(idx)
	if idx > end || p.s[idx] != ']' {
		for {
			next, err := p.scan(idx, depth+1)
			if err != "" {
				return 0, err
			}
			idx = p.ws(next)
			if idx <= end && p.s[idx] == ']' {
				break
			}
			if idx > end || p.s[idx] != ',' {
				return 0, p.msg("Expecting ',' delimiter", idx)
			}
			idx = p.ws(idx + 1)
		}
	}
	return idx + 1, ""
}
