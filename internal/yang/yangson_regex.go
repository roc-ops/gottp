package yang

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// validate_yangson's patterns. yangson compiles a YANG pattern with
// re.compile(elementpath.translate_pattern(p, back_references=False,
// lazy_quantifiers=False, anchors=False)) (constraint.py, elementpath
// 4.8): elementpath parses the XSD regular expression, writes each
// character class as the set of code points it means (XSD semantics:
// \w is everything but punctuation, separators and "other" characters)
// and passes everything else to Python's re, so an escape outside a class
// has Python's meaning (\w is a letter, a digit or '_', \s is Unicode
// whitespace). This is a port of translate_pattern and of elementpath's
// CharacterClass that writes a Go (RE2) regular expression with the same
// meaning.
//
// gottp's own YANG validation (pattern.go) keeps XSD semantics.

// ysPatternKind says what yangson does with a pattern gottp can't check.
type ysPatternKind uint8

const (
	// ysPatternOK: re is the pattern.
	ysPatternOK ysPatternKind = iota
	// ysPatternInvalid: elementpath raises RegexError, which yangson
	// raises as InvalidArgument(pattern) when it loads the data model.
	ysPatternInvalid
	// ysPatternLoadUnknown: Python's re may reject the translation when
	// yangson loads the data model; gottp can't tell.
	ysPatternLoadUnknown
	// ysPatternValueUnsupported: yangson loads the pattern, but RE2 can't
	// express it: values of the type can't be checked.
	ysPatternValueUnsupported
)

// ysCompiledPattern is a YANG pattern compiled as yangson compiles it.
type ysCompiledPattern struct {
	kind ysPatternKind
	re   *regexp.Regexp
	why  string // what gottp can't decide, for the other kinds
}

var ysPatternCache sync.Map // pattern -> *ysCompiledPattern

// compileYangsonPattern compiles the YANG pattern p as yangson does.
func compileYangsonPattern(p string) *ysCompiledPattern {
	if cp, ok := ysPatternCache.Load(p); ok {
		return cp.(*ysCompiledPattern)
	}
	cp := &ysCompiledPattern{}
	expr, err := translateYangsonPattern(p)
	var te *ysPatternError
	switch {
	case errors.As(err, &te):
		cp.kind, cp.why = te.kind, te.why
	case err != nil:
		cp.kind, cp.why = ysPatternLoadUnknown, err.Error()
	default:
		re, err := regexp.Compile(expr)
		if err != nil {
			cp.kind = ysPatternLoadUnknown
			var se *syntax.Error
			if errors.As(err, &se) && (se.Code == syntax.ErrInvalidRepeatSize || se.Code == syntax.ErrLarge || se.Code == syntax.ErrNestingDepth) {
				// Python's re takes repeats up to 4294967294 and nests
				// deeper than RE2.
				cp.kind = ysPatternValueUnsupported
			}
			cp.why = fmt.Sprintf("Go's RE2 rejects its translation (%v)", err)
		} else {
			cp.re = re
		}
	}
	actual, _ := ysPatternCache.LoadOrStore(p, cp)
	return actual.(*ysCompiledPattern)
}

type ysPatternError struct {
	kind ysPatternKind
	why  string
}

func (e *ysPatternError) Error() string { return e.why }

func regexError(format string, args ...interface{}) error {
	return &ysPatternError{kind: ysPatternInvalid, why: fmt.Sprintf(format, args...)}
}

func loadUnknown(format string, args ...interface{}) error {
	return &ysPatternError{kind: ysPatternLoadUnknown, why: fmt.Sprintf(format, args...)}
}

// errIndex is Python's IndexError in parse_character_class, which
// translate_pattern raises as RegexError ("unterminated character class").
var errIndex = regexError("unterminated character class")

// Python's re classes of a str pattern (Unicode 15.0.0, as Python 3.12's
// and Go's unicode tables): \d is Nd, \w is str.isalnum() or '_' (L and N),
// \s is str.isspace().
const (
	pyReDigit    = `\p{Nd}`
	pyReNotDigit = `\P{Nd}`
	pyReWord     = `[\p{L}\p{N}_]`
	pyReNotWord  = `[^\p{L}\p{N}_]`
	pySpaceSet   = `\t\n\x0b\x0c\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`
	pyReSpace    = `[` + pySpaceSet + `]`
	pyReNotSpace = `[^` + pySpaceSet + `]`
)

// translateYangsonPattern is elementpath's translate_pattern(p,
// back_references=False, lazy_quantifiers=False, anchors=False), written as
// an anchored Go regular expression.
func translateYangsonPattern(pattern string) (string, error) {
	p := []rune(pattern)
	n := len(p)
	if err := forbiddenEscape(p); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(`\A(?:`)
	nested := 0
	var deferred error // what Python's re rejects in the translation
	for pos := 0; pos < n; pos++ {
		ch := p[pos]
		switch ch {
		case '.':
			b.WriteString(`[^\r\n]`)
		case '^', '$':
			b.WriteByte('\\')
			b.WriteRune(ch)
		case '[':
			cc, err := parseCharacterClass(p, &pos)
			if err != nil {
				return "", err
			}
			b.WriteString(cc.re2())
		case '{':
			if pos == 0 {
				return "", regexError("unexpected quantifier '{' at position 0")
			}
			q, ok := matchQuantifier(p[pos:])
			if !ok {
				return "", regexError("invalid quantifier at position %d", pos)
			}
			if strings.IndexFunc(q, func(r rune) bool { return r > 0x7f }) >= 0 {
				// elementpath's \d is Unicode, Python re's quantifier
				// digits are ASCII: with another Nd digit Python's re
				// reads no quantifier, and the text is literal.
				b.WriteString(regexp.QuoteMeta(q))
			} else {
				if err := checkRepeat(q); err != nil && deferred == nil {
					deferred = err
				}
				b.WriteString(q)
			}
			pos += len([]rune(q))
			if pos < n && strings.ContainsRune("?+*", p[pos]) {
				return "", regexError("unexpected meta character %q at position %d", p[pos], pos)
			}
			pos-- // the loop's pos++
		case '(':
			if pos+1 < n && p[pos+1] == '?' && !(pos+2 < n && p[pos+2] == ':') {
				return "", regexError("invalid '(?...)' extension notation at position %d", pos)
			}
			nested++
			b.WriteString(`(?:`)
		case ']':
			return "", regexError("unexpected meta character ']' at position %d", pos)
		case ')':
			if nested == 0 {
				return "", regexError("unbalanced parenthesis ')' at position %d", pos)
			}
			nested--
			b.WriteByte(')')
		case '?', '*', '+':
			if pos == 0 {
				return "", regexError("unexpected quantifier %q at position 0", ch)
			}
			if pos < n-1 && strings.ContainsRune("?+*{", p[pos+1]) {
				return "", regexError("unexpected meta character %q at position %d", p[pos+1], pos+1)
			}
			b.WriteRune(ch)
		case '\\':
			pos++
			if pos >= n {
				// Python's re rejects the trailing backslash.
				if deferred == nil {
					deferred = loadUnknown("a trailing backslash")
				}
				continue
			}
			c := p[pos]
			switch {
			case isPyDigit(c):
				// A back-reference after an escaped backslash (Nd digits
				// are forbidden escapes): Python's re rejects it; other
				// digits make DIGITS_PATTERN.match() None (AttributeError).
				return "", loadUnknown("the escape \\%c", c)
			case c == 'i':
				b.WriteString(setFromShortcut(iShortcut).re2())
			case c == 'I':
				b.WriteString(setFromShortcut(iShortcut).complement().re2())
			case c == 'c':
				b.WriteString(setFromShortcut(cShortcut).re2())
			case c == 'C':
				b.WriteString(setFromShortcut(cShortcut).complement().re2())
			case c == 'p' || c == 'P':
				blockPos := pos - 1
				if pos+1 >= n || p[pos+1] != '{' {
					return "", regexError("truncated unicode block escape at position %d", blockPos)
				}
				for p[pos] != '}' {
					pos++
					if pos >= n {
						return "", regexError("truncated unicode block escape at position %d", blockPos)
					}
				}
				name := string(p[blockPos+3 : pos])
				set, err := unicodeSubset(name)
				if err != nil {
					return "", err
				}
				if c == 'P' {
					set = set.complement()
				}
				b.WriteString(set.re2())
			default:
				esc, err := pyReEscape(c)
				if err != nil {
					// Python's re raises when yangson compiles the
					// translation, after elementpath's RegexErrors.
					if deferred == nil {
						deferred = err
					}
					esc = `(?:)`
				}
				b.WriteString(esc)
			}
		case '|':
			b.WriteByte('|')
		default:
			b.WriteString(regexp.QuoteMeta(string(ch)))
		}
	}
	if nested > 0 {
		return "", regexError("unterminated subpattern in expression")
	}
	if deferred != nil {
		return "", deferred
	}
	b.WriteString(`)\z`)
	return b.String(), nil
}

// pyReEscape is Python's re of the escape \c outside a class (sre_parse
// _escape), for the escapes translate_pattern passes on.
func pyReEscape(c rune) (string, error) {
	switch c {
	case 'd':
		return pyReDigit, nil
	case 'D':
		return pyReNotDigit, nil
	case 'w':
		return pyReWord, nil
	case 'W':
		return pyReNotWord, nil
	case 's':
		return pyReSpace, nil
	case 'S':
		return pyReNotSpace, nil
	case 'n':
		return `\n`, nil
	case 'r':
		return `\r`, nil
	case 't':
		return `\t`, nil
	case 'f':
		return `\x0c`, nil
	case 'v':
		return `\x0b`, nil
	case 'a':
		return `\x07`, nil
	}
	if c < 0x80 && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
		// \b, \B, \A, \Z after an escaped backslash, \x, \u, \U, \N and
		// the letters Python's re doesn't know ("bad escape").
		return "", loadUnknown("the escape \\%c, which Python's re reads differently or rejects", c)
	}
	return regexp.QuoteMeta(string(c)), nil
}

// isPyDigit reports whether Python's str.isdigit() is true of r.
func isPyDigit(r rune) bool {
	if unicode.Is(unicode.Nd, r) {
		return true
	}
	for _, d := range pyDigitNotNd {
		if d == r {
			return true
		}
	}
	return false
}

// forbiddenEscape is translate_pattern's FORBIDDEN_ESCAPES_NOREF_PATTERN
// search: (?<!\\)\\(U[\da-fA-F]{8}|u[\da-fA-F]{4}|x[\da-fA-F]{2}|o{\d+}|\d+|A|Z|z|B|b|o|0\d{2}),
// with Python's Unicode \d.
func forbiddenEscape(p []rune) error {
	isHex := func(r rune) bool { return unicode.Is(unicode.Nd, r) || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' }
	hexRun := func(i, k int) bool {
		if i+k > len(p) {
			return false
		}
		for _, r := range p[i : i+k] {
			if !isHex(r) {
				return false
			}
		}
		return true
	}
	for i := 0; i+1 < len(p); i++ {
		if p[i] != '\\' || i > 0 && p[i-1] == '\\' {
			continue
		}
		c := p[i+1]
		switch {
		case c == 'U' && hexRun(i+2, 8), c == 'u' && hexRun(i+2, 4), c == 'x' && hexRun(i+2, 2),
			strings.ContainsRune("AZzBbo", c), unicode.Is(unicode.Nd, c):
			return regexError("not allowed escape sequence at position %d", i)
		}
	}
	return nil
}

// matchQuantifier is QUANTIFIER_PATTERN.match: {\d+(,(\d+)?)?}.
func matchQuantifier(p []rune) (string, bool) {
	i := 1
	digits := func() bool {
		start := i
		for i < len(p) && unicode.Is(unicode.Nd, p[i]) {
			i++
		}
		return i > start
	}
	if len(p) == 0 || p[0] != '{' || !digits() {
		return "", false
	}
	if i < len(p) && p[i] == ',' {
		i++
		digits()
	}
	if i < len(p) && p[i] == '}' {
		return string(p[:i+1]), true
	}
	return "", false
}

// checkRepeat checks the quantifier q, of ASCII digits, as Python's re
// reads it.
func checkRepeat(q string) error {
	body := q[1 : len(q)-1]
	lo, hi, hasComma := strings.Cut(body, ",")
	parse := func(s string) (uint64, bool) {
		var v uint64
		for _, r := range s {
			v = v*10 + uint64(r-'0')
			if v >= 4294967295 {
				return 0, false
			}
		}
		return v, true
	}
	l, ok := parse(lo)
	if !ok {
		return loadUnknown("the quantifier %s is too large for Python's re", q)
	}
	if hasComma && hi != "" {
		h, ok := parse(hi)
		if !ok {
			return loadUnknown("the quantifier %s is too large for Python's re", q)
		}
		if h < l {
			return loadUnknown("the quantifier %s: Python's re raises 'min repeat greater than max repeat'", q)
		}
	}
	return nil
}

// --- character classes ---

// cpSet is a set of code points: sorted, disjoint, non-adjacent inclusive
// ranges.
type cpSet []cpRange

type cpRange struct{ lo, hi rune }

const maxUnicode = unicode.MaxRune

func (s cpSet) normalize() cpSet {
	if len(s) == 0 {
		return nil
	}
	sort.Slice(s, func(i, j int) bool { return s[i].lo < s[j].lo })
	out := cpSet{s[0]}
	for _, r := range s[1:] {
		last := &out[len(out)-1]
		if r.lo <= last.hi+1 {
			if r.hi > last.hi {
				last.hi = r.hi
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

func (s cpSet) union(t cpSet) cpSet {
	return append(append(cpSet{}, s...), t...).normalize()
}

func (s cpSet) complement() cpSet {
	var out cpSet
	next := rune(0)
	for _, r := range s {
		if r.lo > next {
			out = append(out, cpRange{next, r.lo - 1})
		}
		next = r.hi + 1
	}
	if next <= maxUnicode {
		out = append(out, cpRange{next, maxUnicode})
	}
	return out
}

func (s cpSet) minus(t cpSet) cpSet     { return s.intersect(t.complement()) }
func (s cpSet) intersect(t cpSet) cpSet { return s.complement().union(t.complement()).complement() }
func (s cpSet) empty() bool             { return len(s) == 0 }

// re2 writes the set as an RE2 character class (without the surrogates,
// which a Go string never holds).
func (s cpSet) re2() string {
	s = s.minus(cpSet{{0xD800, 0xDFFF}})
	if s.empty() {
		return `[^\x00-\x{10FFFF}]`
	}
	var b strings.Builder
	b.WriteByte('[')
	for _, r := range s {
		fmt.Fprintf(&b, `\x{%x}`, r.lo)
		if r.hi > r.lo {
			fmt.Fprintf(&b, `-\x{%x}`, r.hi)
		}
	}
	b.WriteByte(']')
	return b.String()
}

func setOf(rs ...rune) cpSet {
	var s cpSet
	for _, r := range rs {
		s = append(s, cpRange{r, r})
	}
	return s.normalize()
}

// characterClass is elementpath's CharacterClass: a code point is in it
// when it is in positive, or (when negative isn't empty) not in negative.
type characterClass struct {
	positive, negative cpSet
}

func (c *characterClass) set() cpSet {
	if !c.negative.empty() {
		return c.negative.complement().union(c.positive)
	}
	return c.positive
}

func (c *characterClass) re2() string { return c.set().re2() }

func (c *characterClass) complement() {
	if !c.positive.empty() || !c.negative.empty() {
		c.positive, c.negative = c.negative, c.positive
	} else {
		c.positive = cpSet{{0, maxUnicode}}
	}
}

// subtract is CharacterClass.__isub__.
func (c *characterClass) subtract(o *characterClass) {
	if !c.negative.empty() {
		if !o.negative.empty() {
			c.positive = c.positive.union(o.negative.minus(c.negative))
			c.negative = nil
		}
		c.negative = c.negative.union(o.positive)
	} else if !o.negative.empty() {
		c.positive = c.positive.intersect(o.negative)
	}
	c.positive = c.positive.minus(o.positive)
}

// parseCharacterClass is translate_pattern's parse_character_class: *pos
// is at the '[' and is left at the class's last character.
func parseCharacterClass(p []rune, pos *int) (*characterClass, error) {
	at := func(i int) (rune, error) {
		if i < 0 || i >= len(p) {
			return 0, errIndex
		}
		return p[i], nil
	}
	*pos++
	c, err := at(*pos)
	if err != nil {
		return nil, err
	}
	negative := false
	if c == '^' {
		*pos++
		negative = true
	}
	start := *pos
	var cc *characterClass
	for {
		c, err := at(*pos)
		if err != nil {
			return nil, err
		}
		if c == '[' {
			return nil, regexError("invalid character '[' at position %d", *pos)
		}
		if c == '\\' {
			d, err := at(*pos + 1)
			if err != nil {
				return nil, err
			}
			if isPyDigit(d) {
				return nil, regexError("illegal back-reference in character class at position %d", *pos)
			}
			*pos += 2
			continue
		}
		if c == ']' || c == '-' && *pos+1 < len(p) && p[*pos+1] == '[' {
			if *pos == start {
				return nil, regexError("empty character class at position %d", *pos)
			}
			ccp := p[start:*pos]
			if hasDoubleHyphen(ccp) && *pos-start > 2 {
				return nil, regexError("invalid character range '--' at position %d", *pos)
			}
			if hasInvalidHyphen(ccp) {
				return nil, regexError("unescaped character '-' at position %d", *pos)
			}
			cc, err = newCharacterClass(ccp)
			if err != nil {
				return nil, err
			}
			if negative {
				cc.complement()
			}
			break
		}
		*pos++
	}
	if p[*pos] != ']' {
		// A class subtraction: -[...].
		*pos++
		sub, err := parseCharacterClass(p, pos)
		if err != nil {
			return nil, err
		}
		*pos++
		cc.subtract(sub)
	}
	return cc, nil
}

// hasDoubleHyphen is HYPHENS_PATTERN.search: (?<!\\)--.
func hasDoubleHyphen(s []rune) bool {
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '-' && s[i+1] == '-' && (i == 0 || s[i-1] != '\\') {
			return true
		}
	}
	return false
}

// hasInvalidHyphen is INVALID_HYPHEN_PATTERN.search: [^\\]-[^\\]-[^\\].
func hasInvalidHyphen(s []rune) bool {
	for i := 0; i+4 < len(s); i++ {
		if s[i] != '\\' && s[i+1] == '-' && s[i+2] != '\\' && s[i+3] == '-' && s[i+4] != '\\' {
			return true
		}
	}
	return false
}

// newCharacterClass is CharacterClass(charset).
func newCharacterClass(charset []rune) (*characterClass, error) {
	cc := &characterClass{}
	for _, part := range splitCharset(charset) {
		ps := string(part)
		if esc, ok := classEscapes[ps]; ok {
			switch {
			case esc.char != 0:
				cc.positive = cc.positive.union(setOf(esc.char))
			case unicode.IsLower(rune(ps[len(ps)-1])):
				cc.positive = cc.positive.union(esc.set())
			default:
				cc.negative = cc.negative.union(esc.set())
			}
			continue
		}
		if strings.HasPrefix(ps, `\p`) || strings.HasPrefix(ps, `\P`) {
			if !unicodeRefRE.MatchString(ps) {
				return nil, regexError("wrong Unicode block specification %q", ps)
			}
			name := string(part[3 : len(part)-1])
			set, err := unicodeSubset(name)
			if err != nil {
				var pe *ysPatternError
				if !errors.As(err, &pe) || pe.kind != ysPatternInvalid || !strings.HasPrefix(string(part[3:]), "Is") {
					return nil, err
				}
				// An unknown block (XSD 1.1's Is prefix): every code point.
				cc.positive = cpSet{{0, maxUnicode}}
				continue
			}
			if ps[1] == 'p' {
				cc.positive = cc.positive.union(set)
			} else {
				cc.negative = cc.negative.union(set)
			}
			continue
		}
		set, err := iterparseCharacterSubset(part)
		if err != nil {
			return nil, err
		}
		cc.positive = cc.positive.union(set)
	}
	return cc, nil
}

// unicodeRefRE is CharacterClass._re_unicode_ref (searched): \\([pP]){([\w-]+)}.
var unicodeRefRE = regexp.MustCompile(`\\[pP]\{[\p{L}\p{N}_-]+\}`)

// splitCharset is CharacterClass._re_char_set.split(charset):
// (?<!.-)(\\[nrt|.\-^?*+{}()\]sSdDiIcCwW]|\\[pP]{[a-zA-Z\-0-9]+}), the
// texts between the escapes and the escapes.
func splitCharset(s []rune) [][]rune {
	var parts [][]rune
	last := 0
	for i := 0; i < len(s); {
		if s[i] == '\\' && !(i >= 2 && s[i-1] == '-' && s[i-2] != '\n') {
			if m := charsetEscapeLen(s[i:]); m > 0 {
				parts = append(parts, s[last:i], s[i:i+m])
				i += m
				last = i
				continue
			}
		}
		i++
	}
	return append(parts, s[last:])
}

func charsetEscapeLen(s []rune) int {
	if len(s) < 2 {
		return 0
	}
	if strings.ContainsRune(`nrt|.-^?*+{}()]sSdDiIcCwW`, s[1]) {
		return 2
	}
	if (s[1] == 'p' || s[1] == 'P') && len(s) > 3 && s[2] == '{' {
		i := 3
		for i < len(s) && (s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z' || s[i] >= '0' && s[i] <= '9' || s[i] == '-') {
			i++
		}
		if i > 3 && i < len(s) && s[i] == '}' {
			return i + 1
		}
	}
	return 0
}

// classEscape is a CHARACTER_ESCAPES entry: a character, or a set.
type classEscape struct {
	char rune
	set  func() cpSet
}

var classEscapes = func() map[string]classEscape {
	m := map[string]classEscape{
		`\n`: {char: '\n'}, `\r`: {char: '\r'}, `\t`: {char: '\t'},
		`\\`: {char: '\\'},
	}
	for _, c := range `|.-^?*+{}()[]` {
		m[`\`+string(c)] = classEscape{char: c}
	}
	s := func() cpSet { return setOf(' ', '\t', '\n', '\r') }
	d := func() cpSet { return unicodeCategory("Nd") }
	i := func() cpSet { return setFromShortcut(iShortcut) }
	c := func() cpSet { return setFromShortcut(cShortcut) }
	w := func() cpSet {
		return unicodeCategory("L").union(unicodeCategory("M")).union(unicodeCategory("N")).union(unicodeCategory("S"))
	}
	for k, f := range map[string]func() cpSet{"s": s, "d": d, "i": i, "c": c, "w": w} {
		m[`\`+k] = classEscape{set: f}
		m[`\`+strings.ToUpper(k)] = classEscape{set: f}
	}
	return m
}()

// iterparseCharacterSubset is elementpath's iterparse_character_subset.
func iterparseCharacterSubset(s []rune) (cpSet, error) {
	var out cpSet
	yield := func(lo, hi rune) { out = append(out, cpRange{lo, hi}) }
	escaped, onRange := false, false
	var char rune
	n := len(s)
	for k := 0; k < n; k++ {
		if k == 0 {
			char = s[0]
			switch {
			case char == '\\':
				escaped = true
			case (char == '[' || char == ']') && n > 1:
				return nil, regexError("bad character %q at position 0", char)
			case n <= 2 || s[1] != '-':
				yield(char, char)
			}
			continue
		}
		c := s[k]
		switch {
		case c == '-':
			switch {
			case escaped || k == n-1:
				char = c
				yield(c, c)
				escaped = false
			case onRange:
				char = c
				yield(c, c)
				onRange = false
			default:
				onRange = true
				k++
				end := s[k]
				if end == '\\' && k < n-1 {
					if strings.ContainsRune(`-|.^?*+{}()[]`, s[k+1]) {
						k++
						end = s[k]
					} else if strings.ContainsRune(`sSdDiIcCwWpP`, s[k+1]) {
						return nil, regexError("bad character range '%c-\\%c'", char, s[k+1])
					}
				}
				if char > end {
					return nil, regexError("bad character range '%c-%c'", char, end)
				}
				yield(char, end)
			}
		case strings.ContainsRune(`|.^?*+{}()`, c):
			escaped = false
			onRange = false
			char = c
			yield(c, c)
		case c == '[' || c == ']':
			if !escaped && n > 1 {
				return nil, regexError("bad character %q at position %d", c, k)
			}
			escaped, onRange = false, false
			char = c
			if k >= n-2 || s[k+1] != '-' {
				yield(c, c)
			}
		case c == '\\':
			if escaped {
				escaped, onRange = false, false
				char = '\\'
				yield('\\', '\\')
			} else {
				escaped = true
			}
		default:
			if escaped {
				escaped = false
				yield('\\', '\\')
			}
			onRange = false
			char = c
			if k >= n-2 || s[k+1] != '-' {
				yield(c, c)
			}
		}
	}
	if escaped {
		yield('\\', '\\')
	}
	return out.normalize(), nil
}

// I_SHORTCUT_REPLACE and C_SHORTCUT_REPLACE.
const (
	iShortcut = ":A-Z_a-z\u00C0-\u00D6\u00D8-\u00F6\u00F8-\u02FF\u0370-\u037D\u037F-\u1FFF" +
		"\u200C-\u200D\u2070-\u218F\u2C00-\u2FEF\u3001-\uD7FF\uF900-\uFDCF\uFDF0-\uFFFD"
	cShortcut = "-.0-9:A-Z_a-z\u00B7\u00C0-\u00D6\u00D8-\u00F6\u00F8-\u037D\u037F-\u1FFF\u200C-" +
		"\u200D\u203F\u2040\u2070-\u218F\u2C00-\u2FEF\u3001-\uD7FF\uF900-\uFDCF\uFDF0-\uFFFD"
)

// setFromShortcut reads a shortcut: characters and ranges, a '-' first
// being itself.
func setFromShortcut(s string) cpSet {
	set, _ := iterparseCharacterSubset([]rune(s))
	return set
}

// unicodeSubset is elementpath's unicode_subset(name): a block (IsName) or
// a general category, for Unicode 15.0.0.
func unicodeSubset(name string) (cpSet, error) {
	if strings.HasPrefix(name, "Is") {
		if set, ok := unicodeBlock(name[2:]); ok {
			return set, nil
		}
		return nil, regexError("%q doesn't match any Unicode block", name)
	}
	if _, ok := elementpathCategories[name]; !ok {
		return nil, regexError("%q doesn't match any Unicode category", name)
	}
	return unicodeCategory(name), nil
}

var elementpathCategories = map[string]bool{
	"C": true, "Cc": true, "Cf": true, "Cn": true, "Co": true, "Cs": true,
	"L": true, "Ll": true, "Lm": true, "Lo": true, "Lt": true, "Lu": true,
	"M": true, "Mc": true, "Me": true, "Mn": true,
	"N": true, "Nd": true, "Nl": true, "No": true,
	"P": true, "Pc": true, "Pd": true, "Pe": true, "Pf": true, "Pi": true, "Po": true, "Ps": true,
	"S": true, "Sc": true, "Sk": true, "Sm": true, "So": true,
	"Z": true, "Zl": true, "Zp": true, "Zs": true,
}

var categoryCache sync.Map // name -> cpSet

// unicodeCategory is a general category's code points, from Go's unicode
// tables (Unicode 15.0.0, elementpath's for Python 3.12; Go's C holds Cn,
// the unassigned code points, as elementpath's does).
func unicodeCategory(name string) cpSet {
	if s, ok := categoryCache.Load(name); ok {
		return s.(cpSet)
	}
	var set cpSet
	switch name {
	case "Cn":
		// Go 1.24's tables have no Cn and a C without it; Go 1.25's have
		// both. The unassigned code points are those of no other category.
		var assigned cpSet
		for _, c := range []string{"L", "M", "N", "P", "S", "Z", "Cc", "Cf", "Co", "Cs"} {
			assigned = assigned.union(tableSet(unicode.Categories[c]))
		}
		set = assigned.complement()
	case "C":
		set = unicodeCategory("Cn")
		for _, c := range []string{"Cc", "Cf", "Co", "Cs"} {
			set = set.union(tableSet(unicode.Categories[c]))
		}
	default:
		set = tableSet(unicode.Categories[name])
	}
	categoryCache.Store(name, set)
	return set
}

func tableSet(t *unicode.RangeTable) cpSet {
	var s cpSet
	for _, r := range t.R16 {
		for c := rune(r.Lo); c <= rune(r.Hi); c += rune(r.Stride) {
			if r.Stride == 1 {
				s = append(s, cpRange{rune(r.Lo), rune(r.Hi)})
				break
			}
			s = append(s, cpRange{c, c})
		}
	}
	for _, r := range t.R32 {
		for c := rune(r.Lo); c <= rune(r.Hi); c += rune(r.Stride) {
			if r.Stride == 1 {
				s = append(s, cpRange{rune(r.Lo), rune(r.Hi)})
				break
			}
			s = append(s, cpRange{c, c})
		}
	}
	return s.normalize()
}

// unicodeBlock is a Unicode block of elementpath's (Unicode 15.0.0, the
// XSD names: spaces and underscores removed), or NoBlock.
func unicodeBlock(name string) (cpSet, bool) {
	if name == "NoBlock" {
		var all cpSet
		for _, r := range unicodeBlocks {
			all = append(all, cpRange{r.lo, r.hi})
		}
		return all.normalize().complement(), true
	}
	var set cpSet
	for _, b := range unicodeBlocks {
		if b.name == name {
			set = append(set, cpRange{b.lo, b.hi})
		}
	}
	return set.normalize(), set != nil
}
