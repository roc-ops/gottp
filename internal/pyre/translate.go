package pyre

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/runename"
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
	// outVM writes the regex for the VM (vm.go), which is exact where Go's
	// regexp isn't: Python's $ outside MULTILINE mode, and \b and \B under
	// (?a), are written as marker runes the VM reads as those assertions,
	// and Go's \b and \B are read as Python's Unicode ones.
	outVM
	// outInline rejects the Go-only syntax pyre otherwise keeps (\p{...},
	// \P{...}, \z, (?<name>...)), every global flag and every named
	// group, for CheckInline.
	outInline
)

// The marker runes of outVM, each written twice (markerText) so that Go's
// parser never merges one into a class with another single character, as
// it does with the alternatives of a|b. Compile rejects a pattern with a
// literal among them where the VM would read it as a marker (markerClash).
const (
	markerDollar       = 0x10FFFB
	markerASCIIWord    = 0x10FFFC
	markerASCIINonWord = 0x10FFFD
	markerZoneStart    = 0x10FFF0
)

func markerText(r rune) string { s := fmt.Sprintf(`\x{%x}`, r); return s + s }

type translation struct {
	expr string
	// differ reports whether the ASCII and Unicode outputs differ; the
	// Unicode one is written only when asked for, as its classes are large
	// (\w alone is about 5 KB).
	differ bool
	// names numbers the groups whose names Go can't hold (see goGroupOpen).
	names map[string]int
	// uniBoundary is a \b or \B outside (?a), whose Python meaning Go's
	// regexp has only on ASCII text; asciiBoundary one under (?a).
	uniBoundary, asciiBoundary bool
	// nonBoundary is a \B, which Python never matches in an empty string.
	nonBoundary bool
	// pyDollar is a $ outside MULTILINE mode.
	pyDollar bool
	// markerClash is a literal in the marker runes' zone, which the VM
	// would read as a marker.
	markerClash bool
}

// translate writes the Go syntax of src with the options out.
func translate(src string, out int) (translation, error) {
	t := &translator{src: src, uni: out&outUni != 0, vm: out&outVM != 0, inline: out&outInline != 0}
	t.out.Grow(len(src) + 8)
	if err := t.run(); err != nil {
		return translation{}, err
	}
	tr := translation{expr: t.out.String(), differ: t.differ,
		uniBoundary: t.uniBoundary, asciiBoundary: t.asciiBoundary, nonBoundary: t.nonBoundary,
		pyDollar: t.pyDollar, markerClash: t.markerClash}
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

type mode struct{ verbose, ascii, multiline, ignore bool }

// goIgnore reports whether Go's i is on in m: Python's (?i) outside (?a).
// Under (?a) the translation folds ASCII letters itself.
func (m mode) goIgnore() bool { return m.ignore && !m.ascii }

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
	// vm is outVM.
	vm bool
	// inline is outInline.
	inline bool
	// The translation's flags of the same names.
	uniBoundary, asciiBoundary, nonBoundary, pyDollar, markerClash bool
	// startFlags are the Go flags of the global flags at the start.
	startFlags string
	// lastAt is true right after an assertion (\b, ^, $...), which Python
	// doesn't let a quantifier repeat.
	lastAt bool
	out    strings.Builder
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
		at := t.lastAt
		t.lastAt = false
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
			if at {
				return t.fail(start, "nothing to repeat")
			}
			t.emit(string(c))
			if err := t.quantifierSuffix(start); err != nil {
				return err
			}
		case '{':
			if err := t.brace(start, at); err != nil {
				return err
			}
		case '$':
			t.lastAt = true
			if t.mode.multiline {
				t.emit("$")
				break
			}
			// Go's $ is \z here; Python's also matches before a final
			// newline, which the VM does (Regexp.needVM).
			t.pyDollar = true
			if t.vm {
				t.emit(markerText(markerDollar))
			} else {
				t.emit("$")
			}
		case '.', '^':
			t.lastAt = c == '^'
			t.emit(string(c))
		default:
			t.emitLiteral(c)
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
func (t *translator) brace(start int, at bool) error {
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
	if at {
		return t.fail(start, "nothing to repeat")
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
			if t.inline {
				// TTP's line regex names its groups after the line's
				// variables: a named group there is a redefinition
				// error or a field of its own.
				return t.fail(start, "named group (?P<...>) inside a TTP line's regex, whose named groups are its variables: write (?:...)")
			}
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
		if t.inline {
			return t.fail(start, "(?<name>...) is Go's named group, which Python 3.12 rejects: write (?P<name>...)")
		}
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
	if strings.Contains(add, "i") {
		m.ignore = true
	}
	if strings.Contains(del, "i") {
		m.ignore = false
	}
	was := t.mode.goIgnore()
	t.frames = append(t.frames, frame{mode: t.mode, start: t.pos(start)})
	t.mode = m
	t.atStart = false
	// Go's i follows mode.goIgnore, not Python's i.
	goAdd, goDel := goFlags(add, false), goFlags(del, false)
	if m.goIgnore() && (!was || strings.Contains(add, "i")) {
		goAdd = goFlags(add, true)
		if !strings.Contains(goAdd, "i") {
			goAdd = "i" + goAdd
		}
	}
	if !m.goIgnore() && (was || strings.Contains(del, "i")) {
		goDel = goFlags(del, true)
		if !strings.Contains(goDel, "i") {
			goDel = "i" + goDel
		}
	}
	if goDel != "" {
		goDel = "-" + goDel
	}
	t.emit("(?" + goAdd + goDel + ":")
	return nil
}

// goFlags keeps the flags Go has: m and s, and i with withI.
func goFlags(f string, withI bool) string {
	var b strings.Builder
	for _, c := range f {
		if (c == 'i' && withI) || c == 'm' || c == 's' {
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
	if t.inline {
		return t.fail(start, "global flags (?%s) inside a larger pattern, which Python 3.12 rejects (\"global flags not at the start of the expression\"): use a scoped group such as (?%s:...)", add, add)
	}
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
		if strings.Contains(add, "i") {
			t.mode.ignore = true
		}
		// Only global flags came before, so the output is their Go flags:
		// write them again with these, as (?a) after (?i) turns Go's i off.
		for _, c := range goFlags(add, true) {
			if !strings.ContainsRune(t.startFlags, c) {
				t.startFlags += string(c)
			}
		}
		g := t.startFlags
		if !t.mode.goIgnore() {
			g = strings.ReplaceAll(g, "i", "")
		}
		t.out.Reset()
		if g != "" {
			t.emit("(?" + g + ")")
		}
		return nil
	}
	if goFlags(add, true) != add {
		return t.fail(start, "global flags not at the start of the expression")
	}
	if strings.Contains(add, "m") {
		t.mode.multiline = true
	}
	if strings.Contains(add, "i") {
		t.mode.ignore = true
		if !t.mode.goIgnore() {
			add = strings.ReplaceAll(add, "i", "")
		}
	}
	if add != "" {
		t.emit("(?" + add + ")")
	}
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
	case 'b', 'B':
		t.lastAt = true
		if c == 'B' {
			t.nonBoundary = true
		}
		if t.mode.ascii {
			t.asciiBoundary = true
			if t.vm {
				m := rune(markerASCIIWord)
				if c == 'B' {
					m = markerASCIINonWord
				}
				t.emit(markerText(m))
				return nil
			}
		} else {
			t.uniBoundary = true
		}
		t.emit(`\` + string(c))
		return nil
	case 'A':
		t.lastAt = true
		t.emit(`\A`)
		return nil
	case 'Z', 'z':
		t.lastAt = true
		// \z is Go's, which Python 3.12 rejects; gottp keeps it.
		if c == 'z' && t.inline {
			return t.fail(start, "bad escape \\z (Go's end of text, which Python 3.12 rejects: write \\Z)")
		}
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
	t.emitLiteral(r)
	return nil
}

// unicodeClass reads Go's \pL or \p{Name} (gottp's extension).
func (t *translator) unicodeClass(start int, c rune) (string, error) {
	if t.inline {
		return "", t.fail(start, "bad escape \\%c (Go's Unicode class, which Python 3.12's re rejects)", c)
	}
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
		// Python's \N{name}: the character Unicode names name
		// (sre_parse's getuntil for the name).
		if !t.match('{') {
			return 0, t.fail(t.i, "missing {")
		}
		end := strings.IndexByte(t.src[t.i:], '}')
		switch {
		case end == 0:
			return 0, t.fail(t.i, "missing character name")
		case end < 0 && t.i == len(t.src):
			return 0, t.fail(t.i, "missing character name")
		case end < 0:
			return 0, t.fail(t.i, "missing }, unterminated name")
		}
		name := t.src[t.i : t.i+end]
		t.i += end + 1
		r, ok := runename.Lookup(name)
		if !ok {
			// Python also knows Unicode's name aliases and Hangul
			// syllable names, which gottp doesn't.
			return 0, t.unsupported(start, `named character escape \N{%s}: gottp doesn't know this character name (it knows Unicode's character names, not their aliases or Hangul syllable names; write the character itself instead)`, name)
		}
		return r, nil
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
	if t.mode.goIgnore() {
		// Python doesn't fold a category; Go folds the class written.
		d := caseData()
		py := pyCategory(c)
		ta, tu := a.alone, u.alone
		if !equalSets(intersect(py, asciiSet), intersect(d.goCategory(c, false, true), asciiSet)) {
			ta = noFold(setClass(intersect(py, asciiSet), false))
		}
		if !equalSets(py, d.goCategory(c, true, true)) {
			tu = noFold(setClass(py, false))
		}
		t.emit2(ta, tu)
		return
	}
	t.emit2(a.alone, u.alone)
}

// classItem is an item of a class: a category (cat), Go's \p{...} (text),
// or the rune or range lo-hi (isRange when written as a range).
type classItem struct {
	lo, hi  rune
	isRange bool
	cat     rune
	text    string
}

// class reads a class; the "[" is at start.
func (t *translator) class(start int) error {
	neg := t.match('^')
	var items []classItem
	for {
		itemStart := t.i
		c, ok := t.next()
		if !ok {
			return t.fail(start, "unterminated character set")
		}
		if c == ']' && len(items) > 0 {
			t.emitClass(items, neg)
			return nil
		}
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
				items = append(items, classItem{cat: e})
				continue
			case 'p', 'P':
				s, err := t.unicodeClass(itemStart, e)
				if err != nil {
					return err
				}
				if t.peekRange() {
					return t.fail(itemStart, "bad character range %s-%s", s, t.rangeEnd())
				}
				items = append(items, classItem{text: s})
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
			items = append(items, classItem{lo: lo, hi: hi, isRange: true})
			continue
		}
		if lo >= markerZoneStart {
			t.markerClash = true
		}
		items = append(items, classItem{lo: lo, hi: lo})
	}
}

// renderClass writes a class of items for the ASCII or (uni) the Unicode
// output, with the ranges extra added.
func (t *translator) renderClass(items []classItem, neg, uni bool, extra runeSet) string {
	var b strings.Builder
	b.WriteByte('[')
	if neg {
		b.WriteByte('^')
	}
	for _, it := range items {
		switch {
		case it.cat != 0:
			set := categorySets[it.cat]
			a, u := set.ascii, set.uni
			if t.mode.ascii {
				a, u = set.pyASCII, set.pyASCII
			}
			if uni {
				b.WriteString(u.items)
			} else {
				b.WriteString(a.items)
			}
		case it.text != "":
			b.WriteString(it.text)
		case it.isRange:
			b.WriteString(classRune(it.lo) + "-" + classRune(it.hi))
		default:
			b.WriteString(classRune(it.lo))
		}
	}
	b.WriteString(rangeItems(extra))
	b.WriteByte(']')
	return b.String()
}

// emitClass writes a class, folded as Python's (?i) folds it.
func (t *translator) emitClass(items []classItem, neg bool) {
	var extra runeSet
	if t.mode.ignore && t.mode.ascii {
		var lits []rune
		var tail []pyItem
		simple := true
		for _, it := range items {
			if it.cat == 0 && it.text == "" {
				lits = append(lits, it.lo, it.hi)
				if it.hi > 0xFFFF {
					tail = append(tail, pyItem{lo: it.lo, hi: it.hi, lit: !it.isRange})
				}
			}
			if it.text != "" {
				simple = false
			}
		}
		if len(tail) > 0 && simple && !(len(items) == 1 && tail[0].lit) {
			// Past U+FFFF Python folds a class under (?a) with Unicode case
			// data too (pyASCIIClass).
			set := caseData().pyASCIIClass(items, tail)
			t.emit(setClass(set, neg))
			return
		}
		extra = swapASCII(normSet(lits))
	}
	normA, normU := t.renderClass(items, neg, false, extra), t.renderClass(items, neg, true, extra)
	if !t.mode.goIgnore() {
		t.emit2(normA, normU)
		return
	}
	if f, ok := foldedClasses.Load(normU); ok {
		f := f.([2]string)
		t.emit2(f[0], f[1])
		return
	}
	ta, tu := foldClass(items, neg, normA, normU)
	if foldedCount.Add(1) <= maxCached {
		foldedClasses.Store(normU, [2]string{ta, tu})
	}
	t.emit2(ta, tu)
}

// foldedClasses caches foldClass by the class's Unicode text under (?i),
// which takes a millisecond or so to work out.
var (
	foldedClasses sync.Map
	foldedCount   atomic.Int64
)

// foldClass returns the ASCII and Unicode texts of a class under (?i)
// outside (?a): the Go class normA or normU where Go's i folds it as
// Python does, else the characters Python matches with Go's i off.
func foldClass(items []classItem, neg bool, normA, normU string) (string, string) {
	var lits []pyItem
	var litPairs []rune
	var cats []runeSet
	for _, it := range items {
		switch {
		case it.text != "":
			// Go's \p{...} keeps Go's folding.
			return normA, normU
		case it.cat != 0:
			cats = append(cats, pyCategory(it.cat))
		default:
			lits = append(lits, pyItem{lo: it.lo, hi: it.hi, lit: !it.isRange})
			litPairs = append(litPairs, it.lo, it.hi)
		}
	}
	d := caseData()
	var py runeSet
	if len(items) == 1 && len(lits) == 1 && lits[0].lit {
		// re/_parser.py reads [c] and [^c] as the literal c.
		py = d.pyLiteral(lits[0].lo)
	} else {
		py = d.pyClass(lits, union(cats...))
	}
	litSet := d.goFold(normSet(litPairs))
	goA, goU := []runeSet{litSet}, []runeSet{litSet}
	for _, it := range items {
		if it.cat != 0 {
			goA = append(goA, d.goCategory(it.cat, false, false))
			goU = append(goU, d.goCategory(it.cat, true, false))
		}
	}
	ta, tu := normA, normU
	if pa := intersect(py, asciiSet); !equalSets(pa, intersect(union(goA...), asciiSet)) {
		ta = noFold(setClass(pa, neg))
	}
	if !equalSets(py, union(goU...)) {
		tu = noFold(setClass(py, neg))
	}
	return ta, tu
}

// emitLiteral writes the literal r, folded as Python's (?i) folds it.
func (t *translator) emitLiteral(r rune) {
	if r >= markerZoneStart {
		t.markerClash = true
	}
	switch {
	case !t.mode.ignore:
	case t.mode.ascii:
		if isASCIILetter(r) {
			t.emit("[" + string(r) + string(r^0x20) + "]")
			return
		}
	default:
		if lf, ok := caseData().lit[r]; ok {
			a, u := literal(r), literal(r)
			if lf.ascii != "" {
				a = lf.ascii
			}
			if lf.uni != "" {
				u = lf.uni
			}
			t.emit2(a, u)
			return
		}
	}
	t.emit(literal(r))
}

// pyCategory is what Python's Unicode \d, \D, \s, \S, \w or \W matches.
func pyCategory(c rune) runeSet {
	var s runeSet
	switch c {
	case 'd', 'D':
		s = digitTable
	case 's', 'S':
		s = spaceTable
	default:
		s = wordTable
	}
	if c == 'D' || c == 'S' || c == 'W' {
		return complementSet(s)
	}
	return s
}

// goCategory is what Go's (?i) matches for the category c as the
// translation writes it, in the ASCII or (uni) the Unicode output, alone
// or in a class. Go folds a class's items and then negates it, and folds a
// Perl class (\d, \w) before negating it (\D, \W).
func (d *foldData) goCategory(c rune, uni, alone bool) runeSet {
	var pos runeSet
	switch c {
	case 'd', 'D':
		pos = runeSet{'0', '9'}
	case 's', 'S':
		pos = runeSet{'\t', '\r', 0x1c, ' '}
	default:
		pos = runeSet{'0', '9', 'A', 'Z', '_', '_', 'a', 'z'}
	}
	if uni {
		pos = pyCategory(c | 0x20)
	}
	if c&0x20 != 0 {
		return d.goFold(pos)
	}
	perl := !uni && c != 'S'
	if alone || perl {
		return complementSet(d.goFold(pos))
	}
	return d.goFold(complementSet(pos))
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
