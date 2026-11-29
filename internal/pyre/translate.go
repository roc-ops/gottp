package pyre

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Translate returns the Go regexp syntax of the Python 3.12 re pattern src:
// ascii is exact on ASCII input, uni on any input (see the package doc). The
// two are equal when the pattern has no class Python makes Unicode-aware.
func Translate(src string) (ascii, uni string, err error) {
	a, err := translate(src, 0)
	if err != nil || !a.differ {
		return a.expr, a.expr, err
	}
	u, err := translate(src, outUni)
	return a.expr, u.expr, err
}

// Output options of translate.
const (
	// outUni writes the Unicode classes; otherwise the ASCII ones.
	outUni = 1 << iota
	// outDollarNL writes a $ outside MULTILINE mode as \n?\z, which
	// consumes a final newline Python's $ only looks at: right for
	// reporting whether there is a match, not for its span.
	outDollarNL
)

type translation struct {
	expr string
	// differ reports whether the ASCII and Unicode outputs differ; the
	// Unicode one is written only when asked for, as its classes are large
	// (\w alone is about 5 KB).
	differ bool
	// dollar reports a $ outside MULTILINE mode, which Python also matches
	// before a final newline.
	dollar bool
	// names numbers the groups whose names Go can't hold (see goGroupOpen).
	names map[string]int
}

// translate writes the Go syntax of src with the options out.
func translate(src string, out int) (translation, error) {
	t := &translator{src: src, uni: out&outUni != 0, dollarNL: out&outDollarNL != 0}
	t.out.Grow(len(src) + 8)
	if err := t.run(); err != nil {
		return translation{}, err
	}
	tr := translation{expr: t.out.String(), differ: t.differ, dollar: t.dollar}
	for name, n := range t.names {
		if !isGoGroupName(name) {
			if tr.names == nil {
				tr.names = make(map[string]int)
			}
			tr.names[name] = n
		}
	}
	return tr, nil
}

type mode struct{ verbose, ascii, multiline bool }

type frame struct {
	mode    mode
	capture int // the group's number, 0 for a group that doesn't capture
	start   int // rune position of the "("
}

type translator struct {
	src string
	i   int // byte offset in src
	// uni selects the Unicode output; otherwise the ASCII one is written.
	uni bool
	// dollarNL is outDollarNL; dollar is translation.dollar.
	dollarNL, dollar bool
	out              strings.Builder
	// differ is true once the ASCII and Unicode outputs differ.
	differ bool

	mode   mode
	frames []frame
	// atStart is true until the pattern has an item (Python's first and
	// empty subpattern): global flags are allowed only then.
	atStart bool
	groups  int          // capture groups opened
	closed  map[int]bool // capture groups closed
	names   map[string]int
}

// pos returns the rune position of byte offset i, for errors.
func (t *translator) pos(i int) int { return utf8.RuneCountInString(t.src[:i]) }

func (t *translator) fail(at int, format string, args ...interface{}) error {
	return &Error{Pattern: t.src, Pos: t.pos(at), Msg: fmt.Sprintf(format, args...)}
}

func (t *translator) unsupported(at int, format string, args ...interface{}) error {
	return &Error{Pattern: t.src, Pos: t.pos(at), Msg: fmt.Sprintf(format, args...), Unsupported: true}
}

// emit writes s, which is the same in both outputs.
func (t *translator) emit(s string) { t.out.WriteString(s) }

// emit2 writes a in the ASCII output or u in the Unicode one.
func (t *translator) emit2(a, u string) {
	if a != u {
		t.differ = true
	}
	if t.uni {
		t.out.WriteString(u)
	} else {
		t.out.WriteString(a)
	}
}

func (t *translator) next() (rune, bool) {
	if t.i >= len(t.src) {
		return 0, false
	}
	r, n := utf8.DecodeRuneInString(t.src[t.i:])
	t.i += n
	return r, true
}

// dollarEndsMatch reports whether a $ just read ends the match: the rest
// of the pattern is only closing parens, or it is at the top level and the
// rest starts another alternative.
func (t *translator) dollarEndsMatch() bool {
	rest := t.src[t.i:]
	if strings.Trim(rest, ")") == "" {
		return true
	}
	return len(t.frames) == 0 && rest[0] == '|'
}

func (t *translator) match(c byte) bool {
	if t.i < len(t.src) && t.src[t.i] == c {
		t.i++
		return true
	}
	return false
}

const pyWhitespace = " \t\n\r\v\f"

func (t *translator) run() error {
	t.atStart = true
	for t.i < len(t.src) {
		start := t.i
		c, _ := t.next()
		if t.mode.verbose {
			if strings.ContainsRune(pyWhitespace, c) {
				continue
			}
			if c == '#' {
				for t.i < len(t.src) {
					if r, _ := t.next(); r == '\n' {
						break
					}
				}
				continue
			}
		}
		switch c {
		case '\\':
			if err := t.escape(start); err != nil {
				return err
			}
		case '[':
			if err := t.class(start); err != nil {
				return err
			}
		case '(':
			if err := t.group(start); err != nil {
				return err
			}
			continue // group sets atStart itself
		case ')':
			if len(t.frames) == 0 {
				return t.fail(start, "unbalanced parenthesis")
			}
			f := t.frames[len(t.frames)-1]
			t.frames = t.frames[:len(t.frames)-1]
			if f.capture > 0 {
				t.closed[f.capture] = true
			}
			t.mode = f.mode
			t.emit(")")
		case '|':
			t.emit("|")
		case '*', '+', '?':
			t.emit(string(c))
			if err := t.quantifierSuffix(start); err != nil {
				return err
			}
		case '{':
			if err := t.brace(start); err != nil {
				return err
			}
		case '$':
			if t.mode.multiline {
				t.emit("$")
				break
			}
			// The newline form consumes the final \n, so it is exact only
			// when nothing after the $ checks the position: the pattern
			// ends, closing parens end it, or a top-level | starts another
			// alternative. Otherwise ($\B, $\Z, $(?m:^)) keep Go's $.
			if !t.dollarEndsMatch() {
				t.emit("$")
				break
			}
			t.dollar = true
			if t.dollarNL {
				t.emit(`(?:\n?\z)`)
			} else {
				t.emit("$")
			}
		case '.', '^':
			t.emit(string(c))
		default:
			t.emit(literal(c))
		}
		t.atStart = false
	}
	if len(t.frames) > 0 {
		f := t.frames[len(t.frames)-1]
		return &Error{Pattern: t.src, Pos: f.start, Msg: "missing ), unterminated subpattern"}
	}
	return nil
}

// quantifierSuffix reads the ? of a lazy quantifier and rejects the + of a
// possessive one.
func (t *translator) quantifierSuffix(start int) error {
	if t.match('?') {
		t.emit("?")
	} else if t.i < len(t.src) && t.src[t.i] == '+' {
		return t.unsupported(start, "possessive quantifier %s", t.src[start:t.i+1])
	}
	return nil
}

// brace reads a {: a repeat {m}, {m,}, {,n} or {m,n}, or a literal {.
func (t *translator) brace(start int) error {
	j := t.i
	lo := j
	for j < len(t.src) && t.src[j] >= '0' && t.src[j] <= '9' {
		j++
	}
	minS, maxS := t.src[lo:j], ""
	comma := false
	if j < len(t.src) && t.src[j] == ',' {
		comma = true
		j++
		hi := j
		for j < len(t.src) && t.src[j] >= '0' && t.src[j] <= '9' {
			j++
		}
		maxS = t.src[hi:j]
	}
	if (minS == "" && !comma) || j >= len(t.src) || t.src[j] != '}' {
		// Not a repeat ("{}", "{a}", "{1"): a literal {.
		t.emit(`\{`)
		return nil
	}
	t.i = j + 1
	if minS == "" {
		minS = "0"
	}
	if maxS != "" {
		mn, _ := strconv.Atoi(minS)
		mx, err := strconv.Atoi(maxS)
		if err == nil && mx < mn {
			return t.fail(start, "min repeat greater than max repeat")
		}
	}
	if comma {
		t.emit("{" + minS + "," + maxS + "}")
	} else {
		t.emit("{" + minS + "}")
	}
	return t.quantifierSuffix(start)
}

// group reads what follows a "(".
func (t *translator) group(start int) error {
	push := func(capture int, m mode) {
		t.frames = append(t.frames, frame{mode: t.mode, capture: capture, start: t.pos(start)})
		t.mode = m
		t.atStart = false
	}
	openCapture := func(name string) {
		t.groups++
		if name != "" {
			if t.names == nil {
				t.names = make(map[string]int)
			}
			t.names[name] = t.groups
		}
		if t.closed == nil {
			t.closed = make(map[int]bool)
		}
		push(t.groups, t.mode)
	}
	if !t.match('?') {
		openCapture("")
		t.emit("(")
		return nil
	}
	c, ok := t.next()
	if !ok {
		return t.fail(start, "unexpected end of pattern")
	}
	switch {
	case c == 'P':
		switch {
		case t.match('<'):
			name, err := t.groupName(start, '>')
			if err != nil {
				return err
			}
			if _, dup := t.names[name]; dup {
				return t.fail(start, "redefinition of group name %q", name)
			}
			openCapture(name)
			t.emit(goGroupOpen(name))
		case t.match('='):
			name, err := t.groupName(start, ')')
			if err != nil {
				return err
			}
			if _, ok := t.names[name]; !ok {
				return t.fail(start, "unknown group name %q", name)
			}
			return t.unsupported(start, "backreference (?P=%s)", name)
		default:
			r, _ := t.next()
			return t.fail(start, "unknown extension ?P%c", r)
		}
	case c == ':':
		push(0, t.mode)
		t.emit("(?:")
	case c == '#':
		for {
			r, ok := t.next()
			if !ok {
				return t.fail(start, "missing ), unterminated comment")
			}
			if r == '\\' {
				t.next()
				continue
			}
			if r == ')' {
				return nil
			}
		}
	case c == '=':
		return t.unsupported(start, "lookahead (?=...)")
	case c == '!':
		return t.unsupported(start, "negative lookahead (?!...)")
	case c == '<':
		switch {
		case t.match('='):
			return t.unsupported(start, "lookbehind (?<=...)")
		case t.match('!'):
			return t.unsupported(start, "negative lookbehind (?<!...)")
		}
		// (?<name>...) is Go's named group, which Python 3.12 rejects;
		// gottp keeps Go's meaning.
		name, err := t.groupName(start, '>')
		if err != nil {
			return err
		}
		openCapture(name)
		t.emit(goGroupOpen(name))
	case c == '(':
		return t.unsupported(start, "conditional group (?(...)...)")
	case c == '>':
		return t.unsupported(start, "atomic group (?>...)")
	case strings.ContainsRune(pyFlags, c) || c == '-':
		return t.flags(start, c)
	default:
		return t.fail(start, "unknown extension ?%c", c)
	}
	return nil
}

// goGroupOpen opens a capture group named name in Go, which allows only
// ASCII word characters in names. A group with another name, such as
// (?P<é>x), is unnamed in Go; translation.names keeps its number, for
// \g<é> in a replacement.
func goGroupOpen(name string) string {
	if !isGoGroupName(name) {
		return "("
	}
	return "(?P<" + name + ">"
}

func isGoGroupName(name string) bool {
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c == '_' || (c >= '0' && c <= '9') || isASCIILetter(rune(c))) {
			return false
		}
	}
	return true
}

func (t *translator) groupName(start int, end byte) (string, error) {
	j := strings.IndexByte(t.src[t.i:], end)
	if j < 0 {
		return "", t.fail(start, "missing %c, unterminated name", end)
	}
	name := t.src[t.i : t.i+j]
	t.i += j + 1
	if !isIdentifier(name) {
		if name == "" {
			return "", t.fail(start, "missing group name")
		}
		return "", t.fail(start, "bad character in group name %q", name)
	}
	return name, nil
}

// isIdentifier approximates Python's str.isidentifier: word characters,
// not starting with a digit.
func isIdentifier(s string) bool {
	for i, r := range s {
		if !isWord(r) || (i == 0 && isDigit(r)) {
			return false
		}
	}
	return s != ""
}

const pyFlags = "aiLmsxu"

// flags reads inline flags after "(?", c being the first: (?flags) or
// (?flags-flags:...).
func (t *translator) flags(start int, c rune) error {
	var add, del string
	if c != '-' {
		for {
			if c == 'L' {
				return t.fail(start, "bad inline flags: cannot use 'L' flag with a str pattern")
			}
			add += string(c)
			if strings.Contains(add, "a") && strings.Contains(add, "u") {
				return t.fail(start, "bad inline flags: flags 'a', 'u' and 'L' are incompatible")
			}
			var ok bool
			c, ok = t.next()
			if !ok {
				return t.fail(start, "missing -, : or )")
			}
			if c == ')' || c == '-' || c == ':' {
				break
			}
			if !strings.ContainsRune(pyFlags, c) {
				if isASCIILetter(c) {
					return t.fail(start, "unknown flag")
				}
				return t.fail(start, "missing -, : or )")
			}
		}
	}
	if c == ')' {
		return t.globalFlags(start, add)
	}
	if c == '-' {
		var ok bool
		c, ok = t.next()
		if !ok {
			return t.fail(start, "missing flag")
		}
		if !strings.ContainsRune(pyFlags, c) {
			if isASCIILetter(c) {
				return t.fail(start, "unknown flag")
			}
			return t.fail(start, "missing flag")
		}
		for {
			if strings.ContainsRune("auL", c) {
				return t.fail(start, "bad inline flags: cannot turn off flags 'a', 'u' and 'L'")
			}
			del += string(c)
			c, ok = t.next()
			if !ok {
				return t.fail(start, "missing :")
			}
			if c == ':' {
				break
			}
			if !strings.ContainsRune(pyFlags, c) {
				if isASCIILetter(c) {
					return t.fail(start, "unknown flag")
				}
				return t.fail(start, "missing :")
			}
		}
	}
	for _, f := range add {
		if strings.ContainsRune(del, f) {
			return t.fail(start, "bad inline flags: flag turned on and off")
		}
	}
	m := t.mode
	if strings.Contains(add, "x") {
		m.verbose = true
	}
	if strings.Contains(del, "x") {
		m.verbose = false
	}
	if strings.Contains(add, "a") {
		m.ascii = true
	}
	if strings.Contains(add, "u") {
		m.ascii = false
	}
	if strings.Contains(add, "m") {
		m.multiline = true
	}
	if strings.Contains(del, "m") {
		m.multiline = false
	}
	t.frames = append(t.frames, frame{mode: t.mode, start: t.pos(start)})
	t.mode = m
	t.atStart = false
	goAdd, goDel := goFlags(add), goFlags(del)
	if goDel != "" {
		goDel = "-" + goDel
	}
	t.emit("(?" + goAdd + goDel + ":")
	return nil
}

// goFlags keeps the flags Go has: i, m and s.
func goFlags(f string) string {
	var b strings.Builder
	for _, c := range f {
		if c == 'i' || c == 'm' || c == 's' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// globalFlags handles (?flags). At the start of the pattern they apply to
// all of it, as in Python. Later, Python rejects them; gottp keeps Go's
// meaning for i, m and s (to the end of the enclosing group), as it always
// had, since a re() regex is never at the start of its line's regex.
func (t *translator) globalFlags(start int, add string) error {
	if t.atStart && len(t.frames) == 0 {
		if strings.Contains(add, "x") {
			t.mode.verbose = true
		}
		if strings.Contains(add, "a") {
			t.mode.ascii = true
		}
		if strings.Contains(add, "m") {
			t.mode.multiline = true
		}
		if g := goFlags(add); g != "" {
			t.emit("(?" + g + ")")
		}
		return nil
	}
	if goFlags(add) != add {
		return t.fail(start, "global flags not at the start of the expression")
	}
	if strings.Contains(add, "m") {
		t.mode.multiline = true
	}
	t.emit("(?" + add + ")")
	return nil
}

// escape reads an escape outside a class; the backslash is at start.
func (t *translator) escape(start int) error {
	c, ok := t.next()
	if !ok {
		return t.fail(start, "bad escape (end of pattern)")
	}
	switch c {
	case 'd', 'D', 's', 'S', 'w', 'W':
		t.category(c, false)
		return nil
	case 'b', 'B', 'A':
		t.emit(`\` + string(c))
		return nil
	case 'Z', 'z':
		// \z is Go's, which Python 3.12 rejects; gottp keeps it.
		t.emit(`\z`)
		return nil
	case 'p', 'P':
		s, err := t.unicodeClass(start, c)
		if err != nil {
			return err
		}
		t.emit(s)
		return nil
	}
	r, err := t.escapedRune(start, c, false)
	if err != nil {
		return err
	}
	t.emit(literal(r))
	return nil
}

// unicodeClass reads Go's \pL or \p{Name} (gottp's extension).
func (t *translator) unicodeClass(start int, c rune) (string, error) {
	if t.match('{') {
		j := strings.IndexByte(t.src[t.i:], '}')
		if j < 0 {
			return "", t.fail(start, "bad escape \\%c", c)
		}
		s := `\` + string(c) + "{" + t.src[t.i:t.i+j] + "}"
		t.i += j + 1
		return s, nil
	}
	r, ok := t.next()
	if !ok {
		return "", t.fail(start, "bad escape \\%c", c)
	}
	return `\` + string(c) + string(r), nil
}

// escapedRune reads the character of an escape \c that stands for one:
// string escapes, \x, \u, \U, octal and escaped punctuation. inClass
// selects Python's rules for classes, where \b is a backspace and digits
// are always octal.
func (t *translator) escapedRune(start int, c rune, inClass bool) (rune, error) {
	switch c {
	case 'a':
		return '\a', nil
	case 'f':
		return '\f', nil
	case 'n':
		return '\n', nil
	case 'r':
		return '\r', nil
	case 't':
		return '\t', nil
	case 'v':
		return '\v', nil
	case '\\':
		return '\\', nil
	case 'x', 'u', 'U':
		width := map[rune]int{'x': 2, 'u': 4, 'U': 8}[c]
		j := t.i
		for j < len(t.src) && j < t.i+width && isHex(t.src[j]) {
			j++
		}
		if j-t.i != width {
			return 0, t.fail(start, `incomplete escape \%c%s`, c, t.src[t.i:j])
		}
		n, _ := strconv.ParseUint(t.src[t.i:j], 16, 32)
		t.i = j
		if n > utf8.MaxRune {
			return 0, t.fail(start, `bad escape \%c%s`, c, t.src[start+2:j])
		}
		return rune(n), nil
	case 'N':
		if !t.match('{') {
			return 0, t.fail(start, "missing {")
		}
		return 0, t.unsupported(start, `named character escape \N{...} (write the character itself instead)`)
	}
	if c >= '0' && c <= '9' {
		if inClass || c == '0' {
			if c > '7' {
				return 0, t.fail(start, `bad escape \%c`, c)
			}
			j := t.i
			for j < len(t.src) && j < t.i+2 && t.src[j] >= '0' && t.src[j] <= '7' {
				j++
			}
			n, _ := strconv.ParseUint(t.src[t.i-1:j], 8, 32)
			t.i = j
			if n > 0o377 {
				return 0, t.fail(start, `octal escape value \%s outside of range 0-0o377`, t.src[start+1:j])
			}
			return rune(n), nil
		}
		// An octal escape of three digits, or a group reference.
		j := t.i
		if j < len(t.src) && isDigitByte(t.src[j]) {
			j++
			if c <= '7' && t.src[j-1] <= '7' && j < len(t.src) && t.src[j] >= '0' && t.src[j] <= '7' {
				j++
				n, _ := strconv.ParseUint(t.src[t.i-1:j], 8, 32)
				t.i = j
				if n > 0o377 {
					return 0, t.fail(start, `octal escape value \%s outside of range 0-0o377`, t.src[start+1:j])
				}
				return rune(n), nil
			}
		}
		ref := t.src[t.i-1 : j]
		t.i = j
		n, _ := strconv.Atoi(ref)
		if n > t.groups {
			return 0, t.fail(start, "invalid group reference %d", n)
		}
		if !t.closed[n] {
			return 0, t.fail(start, "cannot refer to an open group")
		}
		return 0, t.unsupported(start, `backreference \%s`, ref)
	}
	if c < utf8.RuneSelf && isASCIILetter(c) {
		return 0, t.fail(start, `bad escape \%c`, c)
	}
	return c, nil
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isDigitByte(c byte) bool { return c >= '0' && c <= '9' }

// category writes \d, \D, \s, \S, \w or \W, outside a class or (inClass)
// as items of one.
func (t *translator) category(c rune, inClass bool) {
	set := categorySets[c]
	a, u := set.ascii, set.uni
	if t.mode.ascii {
		a, u = set.pyASCII, set.pyASCII
	}
	if inClass {
		t.emit2(a.items, u.items)
		return
	}
	t.emit2(a.alone, u.alone)
}

// class reads a class; the "[" is at start.
func (t *translator) class(start int) error {
	t.emit("[")
	if t.match('^') {
		t.emit("^")
	}
	items := 0
	for {
		itemStart := t.i
		c, ok := t.next()
		if !ok {
			return t.fail(start, "unterminated character set")
		}
		if c == ']' && items > 0 {
			t.emit("]")
			return nil
		}
		items++
		lo := c
		if c == '\\' {
			e, ok := t.next()
			if !ok {
				return t.fail(itemStart, "bad escape (end of pattern)")
			}
			switch e {
			case 'd', 'D', 's', 'S', 'w', 'W':
				if t.peekRange() {
					return t.fail(itemStart, "bad character range %s-%s", t.src[itemStart:t.i], t.rangeEnd())
				}
				t.category(e, true)
				continue
			case 'p', 'P':
				s, err := t.unicodeClass(itemStart, e)
				if err != nil {
					return err
				}
				if t.peekRange() {
					return t.fail(itemStart, "bad character range %s-%s", s, t.rangeEnd())
				}
				t.emit(s)
				continue
			case 'b':
				lo = '\b'
			default:
				r, err := t.escapedRune(itemStart, e, true)
				if err != nil {
					return err
				}
				lo = r
			}
		}
		if t.peekRange() {
			t.i++ // the "-"
			endStart := t.i
			d, _ := t.next()
			hi := d
			if d == '\\' {
				e, ok := t.next()
				if !ok {
					return t.fail(endStart, "bad escape (end of pattern)")
				}
				switch e {
				case 'd', 'D', 's', 'S', 'w', 'W', 'p', 'P':
					return t.fail(itemStart, "bad character range %s", t.src[itemStart:t.i])
				case 'b':
					hi = '\b'
				default:
					r, err := t.escapedRune(endStart, e, true)
					if err != nil {
						return err
					}
					hi = r
				}
			}
			if hi < lo {
				return t.fail(itemStart, "bad character range %s", t.src[itemStart:t.i])
			}
			t.emit(classRune(lo) + "-" + classRune(hi))
			continue
		}
		t.emit(classRune(lo))
	}
}

// peekRange reports a "-" that makes a range: one not followed by "]" or
// the end.
func (t *translator) peekRange() bool {
	return t.i+1 < len(t.src) && t.src[t.i] == '-' && t.src[t.i+1] != ']'
}

// rangeEnd returns the text after the "-" of a range, for an error.
func (t *translator) rangeEnd() string {
	r, n := utf8.DecodeRuneInString(t.src[t.i+1:])
	if r == '\\' && t.i+1+n < len(t.src) {
		r2, _ := utf8.DecodeRuneInString(t.src[t.i+1+n:])
		return `\` + string(r2)
	}
	return string(r)
}

// literal writes r as a Go regexp literal.
func literal(r rune) string {
	if r < utf8.RuneSelf {
		return asciiLiterals[r]
	}
	return hexRune(r)
}

// classRune writes r as a Go class item.
func classRune(r rune) string {
	if r < utf8.RuneSelf {
		return asciiClassItems[r]
	}
	return hexRune(r)
}

// asciiLiterals and asciiClassItems are literal and classRune for ASCII.
var asciiLiterals, asciiClassItems = func() (lit, item [utf8.RuneSelf]string) {
	for r := rune(0); r < utf8.RuneSelf; r++ {
		switch {
		case strings.ContainsRune(`\.+*?()|[]{}^$`, r):
			lit[r] = `\` + string(r)
		case r < ' ' || r == 0x7f:
			lit[r] = fmt.Sprintf(`\x{%x}`, r)
		default:
			lit[r] = string(r)
		}
		switch {
		case r == ' ' || isASCIILetter(r) || (r >= '0' && r <= '9'):
			item[r] = string(r)
		case r == '\t':
			item[r] = `\t`
		case r > ' ' && r < 0x7f:
			item[r] = `\` + string(r)
		default:
			item[r] = fmt.Sprintf(`\x{%x}`, r)
		}
	}
	return
}()

// hexRune writes a non-ASCII rune; a surrogate (which Python allows in a
// pattern) as one no Go string holds.
func hexRune(r rune) string {
	if r >= 0xD800 && r <= 0xDFFF || !utf8.ValidRune(r) {
		return fmt.Sprintf(`\x{%x}`, r)
	}
	return string(r)
}

func isDigit(r rune) bool { return inTable(digitTable, r) }
func isWord(r rune) bool  { return inTable(wordTable, r) }

func inTable(t []rune, r rune) bool {
	lo, hi := 0, len(t)/2
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		switch {
		case r < t[2*m]:
			hi = m
		case r > t[2*m+1]:
			lo = m + 1
		default:
			return true
		}
	}
	return false
}

// classText is a category written alone (a class) and as class items.
type classText struct{ alone, items string }

type categorySet struct {
	// ascii is exact on ASCII input for Python's Unicode class; uni is the
	// Unicode class; pyASCII is the class under Python's (?a).
	ascii, uni, pyASCII classText
}

var categorySets = func() map[rune]categorySet {
	// Python's \s in a str pattern has \x1c-\x1f, and \v.
	asciiSpace := []rune{'\t', '\r', 0x1c, ' '}
	pyASCIISpace := []rune{'\t', '\r', ' ', ' '}
	asciiDigit := []rune{'0', '9'}
	asciiWord := []rune{'0', '9', 'A', 'Z', '_', '_', 'a', 'z'}
	m := map[rune]categorySet{}
	add := func(pos, neg rune, ascii, pyASCII, uni []rune) {
		m[pos] = categorySet{ascii: positive(ascii), uni: positive(uni), pyASCII: positive(pyASCII)}
		m[neg] = categorySet{ascii: negative(ascii), uni: negative(uni), pyASCII: negative(pyASCII)}
	}
	add('d', 'D', asciiDigit, asciiDigit, digitTable)
	add('s', 'S', asciiSpace, pyASCIISpace, spaceTable)
	add('w', 'W', asciiWord, asciiWord, wordTable)
	// Go's own \d, \D, \w and \W are the ASCII classes: keep them, so the
	// ASCII regexp of a pattern is the one gottp always compiled.
	for c, s := range map[rune]string{'d': `\d`, 'D': `\D`, 'w': `\w`, 'W': `\W`} {
		set := m[c]
		set.ascii = classText{alone: s, items: s}
		set.pyASCII = set.ascii
		m[c] = set
	}
	return m
}()

func rangeItems(t []rune) string {
	var b strings.Builder
	for i := 0; i < len(t); i += 2 {
		b.WriteString(classRune(t[i]))
		if t[i+1] != t[i] {
			if t[i+1] > t[i]+1 {
				b.WriteByte('-')
			}
			b.WriteString(classRune(t[i+1]))
		}
	}
	return b.String()
}

func positive(t []rune) classText {
	items := rangeItems(t)
	return classText{alone: "[" + items + "]", items: items}
}

// negative is the complement of t; as class items it is the complement
// written out, so a class can hold it with other items.
func negative(t []rune) classText {
	var comp []rune
	next := rune(0)
	for i := 0; i < len(t); i += 2 {
		if t[i] > next {
			comp = append(comp, next, t[i]-1)
		}
		next = t[i+1] + 1
	}
	if next <= utf8.MaxRune {
		comp = append(comp, next, utf8.MaxRune)
	}
	return classText{alone: "[^" + rangeItems(t) + "]", items: rangeItems(comp)}
}
