package variable

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/runename"
)

// parsePythonLiteral evaluates s as a Python literal: a string (with
// Python's escape rules, prefixes and implicit concatenation), an int, a
// float, True, False, None, or a list, tuple or dict of literals. Python
// TTP loads <vars> with exec, so a value is whatever Python makes of it;
// this covers the literals <vars> values are written as. Tuples become
// []interface{}. It reports false if s is not such a literal.
func parsePythonLiteral(s string) (interface{}, bool) {
	return parsePythonLiteralKeys(s, nil)
}

// parsePythonLiteralKeys is parsePythonLiteral that records the dicts'
// keys that aren't strings in kt (see PyKeys).
func parsePythonLiteralKeys(s string, kt keyTypes) (interface{}, bool) {
	return parsePythonLiteralOrder(s, kt, nil)
}

// parsePythonLiteralOrder is parsePythonLiteralKeys that also records each
// dict's keys in written order in order, by the dict's identity.
func parsePythonLiteralOrder(s string, kt keyTypes, order dictOrders) (interface{}, bool) {
	v, err := parsePythonLiteralErr(s, kt, order)
	return v, err == nil
}

// parsePythonLiteralErr is parsePythonLiteralOrder that returns why s is
// not a literal: ErrBytesLiteral for a bytes literal in it.
func parsePythonLiteralErr(s string, kt keyTypes, order dictOrders) (interface{}, error) {
	p := &pyLiteralParser{s: s, keys: kt, order: order}
	p.skipSpace()
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.i != len(p.s) {
		return nil, fmt.Errorf("unexpected text at offset %d", p.i)
	}
	return v, nil
}

// PythonLiteral evaluates s as a Python literal (see parsePythonLiteral).
// It reports false if s is not one.
func PythonLiteral(s string) (interface{}, bool) {
	return parsePythonLiteral(s)
}

// PythonLiteralOrder is PythonLiteral that also gives the written order of
// the value's dicts, with paths from the value (see KeyOrder).
func PythonLiteralOrder(s string) (interface{}, KeyOrder, bool) {
	order := dictOrders{}
	v, ok := parsePythonLiteralOrder(s, nil, order)
	if !ok {
		return nil, nil, false
	}
	out := KeyOrder{}
	walkKeyOrder(v, nil, order, func(path []interface{}, keys []string) { out[KeyOrderPath(path)] = keys }, 0)
	return convertTuples(v, 0), out, true
}

// PythonStringLiteral evaluates s as a Python string literal (quotes,
// escapes, an r or u prefix, adjacent literals). It reports false if s is
// not one.
func PythonStringLiteral(s string) (string, bool) {
	v, ok := parsePythonLiteral(s)
	if !ok {
		return "", false
	}
	str, ok := v.(string)
	return str, ok
}

type pyLiteralParser struct {
	s string
	i int
	// names reads an identifier the way TTP's get_attributes evaluates it
	// (_UndefSubst): true, false and none in any case are True, False and
	// None, and any other name is the name as a string.
	names bool
	// depth is the nesting depth of lists, tuples and dicts, bounded by
	// maxLiteralDepth.
	depth int
	// tuple is set when the last list or tuple read was a tuple.
	tuple bool
	// unhashable is, for the last value read, the type Python's hash()
	// of it names in its TypeError: "list" or "dict" for a list or a
	// dict, and for a tuple the first such type it holds, at any depth;
	// "" for a hashable value.
	unhashable string
	// keys, when not nil, records the dicts' keys that aren't strings.
	keys keyTypes
	// order, when not nil, records each dict's keys in written order,
	// and a tuple is read as a pyTuple.
	order dictOrders
}

// maxLiteralDepth bounds how deeply lists, tuples and dicts nest, so a
// template can't exhaust the stack.
const maxLiteralDepth = 100

// PythonValueAt reads one Python value from s at byte offset i and returns
// it with the offset just after it. With names, an identifier is read the
// way TTP's get_attributes evaluates call arguments (_UndefSubst): true,
// false and none in any case are True, False and None, and any other name
// is its own text. Without names an identifier other than True, False and
// None is an error.
func PythonValueAt(s string, i int, names bool) (interface{}, int, error) {
	v, next, _, err := PythonValueTupleAt(s, i, names)
	return v, next, err
}

// PythonValueTupleAt is PythonValueAt that also reports whether the value,
// when it is a []interface{}, is a tuple rather than a list: both read as
// []interface{}, but some Python functions take only one of them.
func PythonValueTupleAt(s string, i int, names bool) (v interface{}, next int, tuple bool, err error) {
	v, next, tuple, _, err = PythonValueHashAt(s, i, names)
	return v, next, tuple, err
}

// PythonValueHashAt is PythonValueTupleAt that also reports, as
// unhashable, the type Python's hash() of the value names in its
// TypeError ("list" or "dict"), or "" when the value is hashable: a
// tuple is unhashable when it holds a list or a dict at any depth
// (("a", ["b"]) is "list").
func PythonValueHashAt(s string, i int, names bool) (v interface{}, next int, tuple bool, unhashable string, err error) {
	p := &pyLiteralParser{s: s, i: i, names: names}
	p.skipSpace()
	v, err = p.value()
	_, seq := v.([]interface{})
	return v, p.i, seq && p.tuple, p.unhashable, err
}

func (p *pyLiteralParser) skipSpace() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		case '#':
			for p.i < len(p.s) && p.s[p.i] != '\n' {
				p.i++
			}
		case '\\':
			// An explicit line join.
			if strings.HasPrefix(p.s[p.i:], "\\\n") {
				p.i += 2
				continue
			}
			return
		default:
			return
		}
	}
}

func (p *pyLiteralParser) value() (interface{}, error) {
	if p.i >= len(p.s) {
		return nil, fmt.Errorf("unexpected end")
	}
	switch c := p.s[p.i]; {
	case c == '[' || c == '(' || c == '{':
		if p.depth >= maxLiteralDepth {
			return nil, fmt.Errorf("literal nested more than %d deep", maxLiteralDepth)
		}
		p.depth++
		defer func() { p.depth-- }()
		p.i++
		switch c {
		case '[':
			v, err := p.sequence(']')
			p.unhashable = "list"
			return v, err
		case '(':
			return p.sequence(')')
		}
		v, err := p.dict()
		p.unhashable = "dict"
		return v, err
	}
	p.unhashable = ""
	switch c := p.s[p.i]; {
	case c == '"' || c == '\'':
		return p.stringLiterals()
	case IdentStartAt(p.s, p.i):
		start := p.i
		p.i = IdentEnd(p.s, p.i)
		word := p.s[start:p.i]
		if p.i < len(p.s) && (p.s[p.i] == '"' || p.s[p.i] == '\'') && (p.stringPrefix(word) || isBytesPrefix(word)) {
			p.i = start
			return p.stringLiterals()
		}
		switch word {
		case "True":
			return true, nil
		case "False":
			return false, nil
		case "None":
			return nil, nil
		}
		if p.names {
			switch strings.ToLower(word) {
			case "true":
				return true, nil
			case "false":
				return false, nil
			case "none":
				return nil, nil
			}
			return word, nil
		}
		return nil, fmt.Errorf("name %q is not a literal", word)
	case c >= utf8.RuneSelf:
		r, _ := utf8.DecodeRuneInString(p.s[p.i:])
		return nil, fmt.Errorf("unexpected %q", r)
	default:
		return p.number()
	}
}

// sequence parses list or tuple items up to end. A parenthesized value
// without a comma, (x), is the value itself, as in Python.
func (p *pyLiteralParser) sequence(end byte) (interface{}, error) {
	items := []interface{}{}
	comma := false
	inner := "" // the first unhashable type among the items
	for {
		p.skipSpace()
		if p.i < len(p.s) && p.s[p.i] == end {
			p.i++
			p.unhashable = inner
			if end == ')' && len(items) == 1 && !comma {
				return items[0], nil
			}
			p.tuple = end == ')'
			if p.tuple && p.order != nil {
				// A tuple while the loader tracks them: its type marks
				// it, until the load records its path and makes it a
				// list (convertTuples). It keeps a backing array of
				// its own even when empty, so it is never the same
				// slice as another value.
				if cap(items) == 0 {
					items = make([]interface{}, 0, 1)
				}
				p.order[tuplesSeen] = dictOrder{}
				return pyTuple(items), nil
			}
			return items, nil
		}
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		if inner == "" {
			inner = p.unhashable
		}
		items = append(items, v)
		p.skipSpace()
		if p.i >= len(p.s) {
			return nil, fmt.Errorf("unterminated sequence")
		}
		if p.s[p.i] == ',' {
			p.i++
			comma = true
			continue
		}
		if p.s[p.i] != end {
			return nil, fmt.Errorf("expected %q", end)
		}
	}
}

func (p *pyLiteralParser) dict() (interface{}, error) {
	out := map[string]interface{}{}
	// keys maps a key's Python identity to the result key it was first
	// given, so keys Python finds equal (1, 1.0 and True) are one key that
	// keeps its first form and takes the last value, as in a Python dict.
	keys := map[string]string{}
	var written []string
	for {
		p.skipSpace()
		if p.i < len(p.s) && p.s[p.i] == '}' {
			p.i++
			p.recordOrder(out, written)
			return out, nil
		}
		k, err := p.value()
		if err != nil {
			return nil, err
		}
		p.skipSpace()
		if p.i >= len(p.s) || p.s[p.i] != ':' {
			return nil, fmt.Errorf("expected ':'")
		}
		p.i++
		p.skipSpace()
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		id := pyKeyIdentity(k)
		key, seen := keys[id]
		if !seen {
			key = fmt.Sprint(k)
			keys[id] = key
			written = append(written, key)
		}
		out[key] = v
		p.keys.set(out, key, k)
		p.skipSpace()
		if p.i >= len(p.s) {
			return nil, fmt.Errorf("unterminated dict")
		}
		if p.s[p.i] == ',' {
			p.i++
			continue
		}
		if p.s[p.i] != '}' {
			return nil, fmt.Errorf("expected '}'")
		}
	}
}

func (p *pyLiteralParser) number() (interface{}, error) {
	start := p.i
	if p.i < len(p.s) && (p.s[p.i] == '-' || p.s[p.i] == '+') {
		p.i++
	}
	for p.i < len(p.s) && strings.IndexByte("0123456789._eExXoObBaAcCdDfF+-", p.s[p.i]) >= 0 {
		// A sign is part of the number only right after an exponent.
		if (p.s[p.i] == '+' || p.s[p.i] == '-') && !(p.s[p.i-1] == 'e' || p.s[p.i-1] == 'E') {
			break
		}
		p.i++
	}
	text := strings.ReplaceAll(p.s[start:p.i], "_", "")
	if text == "" {
		r, _ := utf8.DecodeRuneInString(p.s[start:])
		return nil, fmt.Errorf("unexpected %q", r)
	}
	if n, err := strconv.ParseInt(text, 0, 64); err == nil && !isLeadingZeroInt(text) {
		return int(n), nil
	} else if errors.Is(err, strconv.ErrRange) && !isLeadingZeroInt(text) {
		// An int beyond int64 keeps every digit, as Python's does.
		if b, ok := new(big.Int).SetString(text, 0); ok {
			return b, nil
		}
	}
	if f, err := strconv.ParseFloat(text, 64); err == nil && !strings.ContainsAny(text, "xXoObB") {
		return f, nil
	}
	return nil, fmt.Errorf("bad number %q", text)
}

// isLeadingZeroInt reports a decimal like "012", which Python rejects but
// strconv base 0 reads as octal.
func isLeadingZeroInt(text string) bool {
	t := strings.TrimLeft(text, "+-")
	// Python's 00 is the int 0: only a nonzero digit after a leading 0
	// is refused.
	return len(t) > 1 && t[0] == '0' && t[1] >= '0' && t[1] <= '9' && strings.Trim(t, "0") != ""
}

// stringLiterals parses one or more adjacent string literals, which Python
// concatenates.
func (p *pyLiteralParser) stringLiterals() (interface{}, error) {
	var b strings.Builder
	n := 0
	sawBytes, sawStr := false, false
	for {
		save := p.i
		if n > 0 {
			p.skipSpace()
		}
		start := p.i
		p.i = IdentEnd(p.s, p.i)
		prefix := p.s[start:p.i]
		quoted := p.i < len(p.s) && (p.s[p.i] == '"' || p.s[p.i] == '\'')
		isBytes := quoted && isBytesPrefix(prefix)
		if !quoted || (!isBytes && !p.stringPrefix(prefix)) {
			p.i = save
			break
		}
		s, err := p.stringBody(strings.ContainsAny(prefix, "rR"))
		if isBytes {
			// A bytes literal: Python makes bytes, which gottp has no
			// value for (#217, #242).
			sawBytes = true
			if err != nil || sawStr {
				break
			}
			n++
			continue
		}
		if err != nil {
			return nil, err
		}
		sawStr = true
		if sawBytes {
			break
		}
		if strings.ContainsAny(prefix, "fF") {
			if s, err = fStringText(s); err != nil {
				return nil, err
			}
		}
		b.WriteString(s)
		n++
	}
	switch {
	case sawBytes && sawStr:
		return nil, ErrMixedBytes
	case sawBytes:
		return nil, ErrBytesLiteral
	case n == 0:
		return nil, fmt.Errorf("expected a string")
	}
	return b.String(), nil
}

// stringBody parses a quoted string at p.i, decoding escapes unless raw.
func (p *pyLiteralParser) stringBody(raw bool) (string, error) {
	q := p.s[p.i]
	quote := string(q)
	if strings.HasPrefix(p.s[p.i:], strings.Repeat(quote, 3)) {
		quote = strings.Repeat(quote, 3)
	}
	p.i += len(quote)
	start := p.i
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == '\\':
			p.i += 2
		case strings.HasPrefix(p.s[p.i:], quote):
			body := p.s[start:p.i]
			p.i += len(quote)
			if raw {
				return body, nil
			}
			if err := pyEscapeUnread(body); err != nil {
				return "", err
			}
			return decodePythonEscapes(body), nil
		case c == '\n' && len(quote) == 1:
			return "", fmt.Errorf("newline in string")
		default:
			p.i++
		}
	}
	return "", fmt.Errorf("unterminated string")
}

// pyEscapeUnread is the error of an escape in a str literal's body that
// gottp can't decode as Python does: a \N{...} naming a character it
// doesn't know, and a surrogate (\ud800 to \udfff, as \u or \U), which
// Python keeps as a lone code point that a Go string can't hold (#904).
func pyEscapeUnread(body string) error {
	for i := 0; i+1 < len(body); i++ {
		if body[i] != '\\' {
			continue
		}
		i++
		switch body[i] {
		case 'N':
			if end := strings.IndexByte(body[i:], '}'); i+1 < len(body) && body[i+1] == '{' && end > 0 {
				if _, ok := runename.Lookup(body[i+2 : i+end]); !ok {
					return fmt.Errorf(`the \N{%s} escape names a character gottp doesn't know`, body[i+2:i+end])
				}
			}
		case 'u', 'U':
			width := map[byte]int{'u': 4, 'U': 8}[body[i]]
			if i+1+width <= len(body) {
				if n, err := strconv.ParseUint(body[i+1:i+1+width], 16, 32); err == nil && n >= 0xD800 && n <= 0xDFFF {
					return fmt.Errorf("the surrogate escape \\%s makes a str a Go string can't hold", body[i:i+1+width])
				}
			}
		}
	}
	return nil
}

// decodePythonEscapes applies Python's string escapes to body. Unknown
// escapes such as \s or \d stay as they are, so a regex written with
// single backslashes keeps them, and \\ becomes \.
func decodePythonEscapes(body string) string {
	if !strings.Contains(body, "\\") {
		return body
	}
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' || i+1 >= len(body) {
			b.WriteByte(c)
			continue
		}
		e := body[i+1]
		switch e {
		case '\n':
			i++
		case '\\', '\'', '"':
			b.WriteByte(e)
			i++
		case 'a':
			b.WriteByte('\a')
			i++
		case 'b':
			b.WriteByte('\b')
			i++
		case 'f':
			b.WriteByte('\f')
			i++
		case 'n':
			b.WriteByte('\n')
			i++
		case 'r':
			b.WriteByte('\r')
			i++
		case 't':
			b.WriteByte('\t')
			i++
		case 'v':
			b.WriteByte('\v')
			i++
		case '0', '1', '2', '3', '4', '5', '6', '7':
			j := i + 1
			for j < len(body) && j < i+4 && body[j] >= '0' && body[j] <= '7' {
				j++
			}
			n, _ := strconv.ParseUint(body[i+1:j], 8, 32)
			b.WriteRune(rune(n))
			i = j - 1
		case 'N':
			if end := strings.IndexByte(body[i:], '}'); i+2 < len(body) && body[i+2] == '{' && end > 0 {
				if r, ok := runename.Lookup(body[i+3 : i+end]); ok {
					b.WriteRune(r)
					i += end
					continue
				}
			}
			b.WriteByte(c)
		case 'x', 'u', 'U':
			width := map[byte]int{'x': 2, 'u': 4, 'U': 8}[e]
			if i+2+width <= len(body) {
				if n, err := strconv.ParseUint(body[i+2:i+2+width], 16, 32); err == nil && utf8.ValidRune(rune(n)) {
					b.WriteRune(rune(n))
					i += 1 + width
					continue
				}
			}
			// Python rejects a bad \x, \u or \U; keep it as written.
			b.WriteByte(c)
		default:
			// Unknown escape (\s, \d, \S, \w, \., ...): Python keeps it.
			b.WriteByte(c)
		}
	}
	return b.String()
}

// IsIdentStartRune approximates Python's XID_Start, the characters an
// identifier may start with: a letter (categories L and Nl) or "_".
func IsIdentStartRune(r rune) bool {
	if r < utf8.RuneSelf {
		return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
	}
	return unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || unicode.Is(unicode.Other_ID_Start, r)
}

// IsIdentRune approximates Python's XID_Continue, the characters after the
// first: XID_Start, digits (Nd), combining marks (Mn, Mc) and connector
// punctuation (Pc).
func IsIdentRune(r rune) bool {
	if r < utf8.RuneSelf {
		return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
	}
	return IsIdentStartRune(r) || unicode.In(r, unicode.Nd, unicode.Mn, unicode.Mc, unicode.Pc) ||
		unicode.Is(unicode.Other_ID_Continue, r)
}

// IdentStartAt reports whether a Python identifier starts at byte offset i
// of s.
func IdentStartAt(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	if c := s[i]; c < utf8.RuneSelf {
		return IsIdentStartRune(rune(c))
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return IsIdentStartRune(r)
}

// IdentEnd returns the offset just after the identifier characters of s
// starting at byte offset i (i itself if there are none).
func IdentEnd(s string, i int) int {
	for i < len(s) {
		if c := s[i]; c < utf8.RuneSelf {
			if !IsIdentRune(rune(c)) {
				break
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if !IsIdentRune(r) {
			break
		}
		i += size
	}
	return i
}

// isStringPrefix reports a string prefix gottp evaluates: none, r and u
// in either case. Byte and f-strings are left to the old loader.
func isStringPrefix(prefix string) bool {
	switch strings.ToLower(prefix) {
	case "", "r", "u":
		return true
	}
	return false
}

// isBytesPrefix reports a bytes literal's prefix: b, rb or br in any case.
func isBytesPrefix(prefix string) bool {
	switch strings.ToLower(prefix) {
	case "b", "rb", "br":
		return true
	}
	return false
}

// stringPrefix reports a string prefix p reads. Reading call arguments
// (names), it also reads f-strings (f, rf, fr) and bytes (b, rb, br), as
// TTP's eval of the arguments does (#217).
func (p *pyLiteralParser) stringPrefix(prefix string) bool {
	if isStringPrefix(prefix) {
		return true
	}
	if !p.names {
		return false
	}
	switch strings.ToLower(prefix) {
	case "f", "rf", "fr", "b", "rb", "br":
		return true
	}
	return false
}

// ErrBytesLiteral is the error for a bytes literal (b"...") among call
// arguments: TTP passes bytes, which its functions, written for str,
// reject or never match, so gottp doesn't read one.
var ErrBytesLiteral = errors.New("a bytes literal (b\"...\") is not supported: Python TTP passes bytes, which its functions, written for str, reject or never match; use a str")

// ErrMixedBytes is the error for a bytes literal next to a str literal
// ("a" b"b"), which Python doesn't concatenate: it raises SyntaxError. It
// matches ErrBytesLiteral, so it fails where a bytes literal fails.
var ErrMixedBytes = fmt.Errorf("cannot mix bytes and nonbytes literals (Python raises SyntaxError): %w", ErrBytesLiteral)

// fStringText is the text of an f-string's body s (its escapes already
// decoded): "{{" and "}}" are "{" and "}". A replacement field ({x}) is an
// expression, which is no literal, so it is an error.
func fStringText(s string) (string, error) {
	if !strings.ContainsAny(s, "{}") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '{' || c == '}' {
			if i+1 < len(s) && s[i+1] == c {
				b.WriteByte(c)
				i++
				continue
			}
			return "", fmt.Errorf("f-string replacement field is not a literal")
		}
		b.WriteByte(c)
	}
	return b.String(), nil
}

// pyKeyIdentity is a dict key's identity as Python's == and hash see it:
// True, 1 and 1.0 are the same key, and "1" another.
func pyKeyIdentity(k interface{}) string {
	switch x := k.(type) {
	case pyTuple:
		return pyKeyIdentity(convertTuples(x, 0))
	case bool:
		if x {
			return "n:1"
		}
		return "n:0"
	case int:
		return fmt.Sprintf("n:%d", x)
	case int64:
		return fmt.Sprintf("n:%d", x)
	case int32:
		return fmt.Sprintf("n:%d", x)
	case uint64:
		return fmt.Sprintf("n:%d", x)
	case uint:
		return fmt.Sprintf("n:%d", x)
	case float32:
		return pyKeyIdentity(float64(x))
	case *big.Int:
		if x.IsInt64() {
			return pyKeyIdentity(x.Int64())
		}
		return "n:" + x.String()
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<62 {
			return fmt.Sprintf("n:%d", int64(x))
		}
		if x == math.Trunc(x) && !math.IsInf(x, 0) {
			// A float past 2**62 with no fraction is the int of its
			// exact value, as Python's 2.0**70 == 2**70.
			i, _ := big.NewFloat(x).Int(nil)
			return "n:" + i.String()
		}
		return fmt.Sprintf("n:%v", x)
	}
	return fmt.Sprintf("%T:%v", k, k)
}

// DecodeEscapes applies Python's string escapes to the body of a str
// literal that isn't raw, as Python's tokenizer does; see
// decodePythonEscapes. It doesn't check the escapes: a caller that must
// reject the ones Python rejects (a short \x, \N{...}) checks them first.
func DecodeEscapes(body string) string {
	return decodePythonEscapes(body)
}
