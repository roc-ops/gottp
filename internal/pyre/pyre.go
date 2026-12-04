// Package pyre compiles the regexes of TTP templates, which are Python 3.12
// re patterns, to Go regexps (#151).
//
// Translate reads a pattern with Python's syntax (re/_parser.py) and writes
// it in Go's RE2 syntax:
//
//   - \d, \s and \w (and \D, \S, \W), inside and outside classes, match what
//     Python's re matches in a str pattern: Unicode digits, whitespace and
//     word characters (tables.go, generated from Python 3.12). Under (?a)
//     they are ASCII, as in Python.
//   - \Z is \z, \uXXXX and \UXXXXXXXX are code points, {,n} is {0,n}, (?#...)
//     is a comment, (?x) is verbose mode, (?a) and (?u) set the classes,
//     and a [ inside a class is a literal (Go would read [:alpha:]).
//   - What RE2 can't express (backreferences, lookahead and lookbehind,
//     conditional and atomic groups, possessive quantifiers, \N{...}) is an
//     *Error naming the construct, with Unsupported set.
//
// Go-only syntax Python rejects is kept with Go's meaning, as gottp always
// had it: \p{...}, \P{...} and \z, and the flags i, m and s set after the
// start of a pattern (Python allows global flags only at the start). This
// matters because a re() regex sits inside its line's regex.
//
//   - (?i) matches what Python's matches (casefold.go): Python folds by
//     lowercase, with a few extra pairs (i also matches ı and İ), and
//     under (?a) folds ASCII letters only; Go folds by Unicode orbits.
//
// A Regexp holds two Go regexps. The ASCII one is exact on ASCII input,
// where Python's Unicode classes match what the ASCII classes match, and is
// the one used when the input is ASCII, at today's speed. The Unicode one is
// compiled the first time non-ASCII input comes. Where Go's regexp can't
// match as Python does, pyre runs the regex in its VM (vm.go): a \b or \B
// next to a non-ASCII word character (Go's are ASCII), a \B in an empty
// string, a $ before a final newline, and the empty matches of Sub and
// FindAllStringSubmatchIndex (re.sub and re.finditer keep an empty match
// right after a non-empty one; Go skips it).
package pyre

//go:generate sh -c "python3.12 gen_tables.py > tables.go"

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Matcher is the engine For and ForText pick for a text: a Go regexp, or
// pyre's VM where Go's regexp would match differently from Python.
type Matcher interface {
	MatchString(s string) bool
	FindStringSubmatch(s string) []string
	FindStringSubmatchIndex(s string) []int
	FindAllStringSubmatchIndex(s string, n int) [][]int
	SubexpIndex(name string) int
	NumSubexp() int
}

// goMatcher is a Go regexp whose FindAllStringSubmatchIndex runs in the VM
// when the regex can match an empty string.
type goMatcher struct {
	*regexp.Regexp
	py *Regexp
}

// FindAllStringSubmatchIndex is Python's re.finditer (see vmProg's).
func (m *goMatcher) FindAllStringSubmatchIndex(s string, n int) [][]int {
	if m.py.isNullable() {
		return m.py.vmProg().findAllWith(s, m.Regexp.FindAllStringSubmatchIndex(s, -1), n)
	}
	return m.Regexp.FindAllStringSubmatchIndex(s, n)
}

// What needs the VM (Regexp.special).
const (
	spUniBoundary = 1 << iota // \b or \B outside (?a): on non-ASCII words
	spNonBoundary             // \B: on an empty string
	spDollar                  // $ outside MULTILINE: before a final newline
)

// Error is a pattern Translate can't translate, or a replacement template
// Sub can't read.
type Error struct {
	Pattern string
	// Replacement is true for an error in a replacement template (Pattern
	// is then the template).
	Replacement bool
	// Pos is the position of the construct in Pattern, in characters, as
	// Python's re.error counts it; -1 when not known.
	Pos int
	Msg string
	// Unsupported is true for a construct Python's re accepts but Go's RE2
	// can't express; otherwise Python rejects the pattern too.
	Unsupported bool
}

func (e *Error) Error() string {
	kind := "regex"
	if e.Replacement {
		kind = "replacement"
	}
	at := ""
	if e.Pos >= 0 {
		at = fmt.Sprintf(" at position %d", e.Pos)
	}
	if e.Unsupported {
		return fmt.Sprintf("%s %q: %s%s is not supported: Go's RE2 regex engine can't express it", kind, e.Pattern, e.Msg, at)
	}
	return fmt.Sprintf("%s %q: %s%s", kind, e.Pattern, e.Msg, at)
}

// Regexp is a compiled Python regex.
type Regexp struct {
	src   string
	ascii *regexp.Regexp
	// hasUni is false when the ASCII regexp is exact on all input. The
	// Unicode regexp is translated from src and compiled only when needed.
	hasUni bool
	// names numbers the named groups Go holds unnamed, such as (?P<é>x).
	names map[string]int
	// emptyLoopCaps are the groups whose capture can differ from
	// Python's (emptyLoopCaptures); a replacement can't name them (#337).
	emptyLoopCaps map[int]bool
	// special is what makes some text need the VM (the sp constants).
	special int
	asciiM  *goMatcher

	nullOnce sync.Once
	null     bool

	vmOnce sync.Once
	vm     *vmProg

	uniM *goMatcher

	uniOnce sync.Once
	uni     *regexp.Regexp
}

// Compile translates the Python pattern src and compiles it.
func Compile(src string) (*Regexp, error) { return compile(src, false) }

// CompileMatchOnly is Compile for a regex used only to test whether it
// matches (Search, MatchString): it accepts the repeated groups Compile
// rejects for #337, whose matches differ from Python's in span but not in
// whether there is one.
func CompileMatchOnly(src string) (*Regexp, error) { return compile(src, true) }

func compile(src string, matchOnly bool) (*Regexp, error) {
	a, err := translate(src, 0)
	if err != nil {
		return nil, err
	}
	re, err := regexp.Compile(a.expr)
	if err != nil {
		// Python accepted the pattern (Translate did), so it is beyond one of
		// RE2's limits, such as a repeat count over 1000.
		msg := err.Error()
		var se *syntax.Error
		if errors.As(err, &se) {
			msg = string(se.Code)
			if se.Code == syntax.ErrInvalidRepeatSize {
				msg = "a repeat count over 1000" // Python allows it; RE2 doesn't
			}
			if se.Expr != "" {
				msg += ": " + se.Expr
			}
		}
		return nil, &Error{Pattern: src, Pos: -1, Msg: msg, Unsupported: true}
	}
	if parsed, err := syntax.Parse(a.expr, syntax.Perl); !matchOnly && err == nil && emptyFirstLoop(parsed) {
		return nil, &Error{Pattern: src, Pos: -1, Unsupported: true,
			Msg: "a repeated group that can match empty and tries an empty match before a non-empty one, such as (?:|a)+, (\\s*|-)+ or (?:a??)+ (Python ends the repetition at the empty match, Go's RE2 doesn't; #337)"}
	}
	var emptyCaps map[int]bool
	if parsed, err := syntax.Parse(a.expr, syntax.Perl); err == nil {
		emptyCaps = emptyLoopCaptures(parsed)
	}
	if a.markerClash && (a.asciiBoundary || a.pyDollar) {
		return nil, &Error{Pattern: src, Pos: -1, Unsupported: true,
			Msg: "a literal U+10FFF0-U+10FFFF (pyre's VM uses them) with $ or a (?a) \\b or \\B"}
	}
	r := &Regexp{src: src, ascii: re, hasUni: a.differ, names: a.names, emptyLoopCaps: emptyCaps}
	if a.uniBoundary {
		r.special |= spUniBoundary
	}
	if a.nonBoundary {
		r.special |= spNonBoundary
	}
	if a.pyDollar {
		r.special |= spDollar
	}
	r.asciiM = &goMatcher{Regexp: re, py: r}
	return r, nil
}

// CheckInline reports why src, written inside a larger pattern as a TTP
// re() regex sits inside its line's regex, would not compile with both
// engines: gottp's (Compile) and Python 3.12's re. Translate reads src with
// Python's syntax and Python's errors (re/_parser.py), so a pattern it
// accepts compiles in Python, except for the Go-only syntax pyre keeps
// (\p{...}, \P{...}, \z, (?<name>...)) and global flags, which Python
// accepts only at the very start of the whole pattern: CheckInline rejects
// those too, and every named group (?P<name>...), since the line's regex
// names its groups after the line's variables. It returns nil when src
// compiles in both.
func CheckInline(src string) error {
	if _, err := translate(src, outInline); err != nil {
		return err
	}
	_, err := Compile(src)
	return err
}

// MustCompile is Compile that panics on an error.
func MustCompile(src string) *Regexp {
	r, err := Compile(src)
	if err != nil {
		panic(err)
	}
	return r
}

type cached struct {
	re  *Regexp
	err error
}

var (
	cache     sync.Map
	cacheSize int
	cacheMu   sync.Mutex
)

// maxCached bounds the process-wide cache. A cached regex holds about 1 KB,
// or about 29 KB once its Unicode and newline variants are built, so the
// worst case is roughly 120 MB, kept for the life of the process.
const maxCached = 4096

// Cached is Compile with a cache, for match functions that get their
// regex as an argument on each call.
func Cached(src string) (*Regexp, error) {
	if c, ok := cache.Load(src); ok {
		c := c.(cached)
		return c.re, c.err
	}
	re, err := Compile(src)
	cacheMu.Lock()
	if cacheSize < maxCached {
		if _, loaded := cache.LoadOrStore(src, cached{re, err}); !loaded {
			cacheSize++
		}
	}
	cacheMu.Unlock()
	return re, err
}

// CachedMatchOnly is CompileMatchOnly with Cached's cache.
func CachedMatchOnly(src string) (*Regexp, error) {
	key := "\x00match:" + src
	if c, ok := cache.Load(key); ok {
		c := c.(cached)
		return c.re, c.err
	}
	re, err := CompileMatchOnly(src)
	cacheMu.Lock()
	if cacheSize < maxCached {
		if _, loaded := cache.LoadOrStore(key, cached{re, err}); !loaded {
			cacheSize++
		}
	}
	cacheMu.Unlock()
	return re, err
}

// String returns the Python source of the regex.
func (r *Regexp) String() string { return r.src }

// ASCII returns the Go regexp that is exact on ASCII input.
func (r *Regexp) ASCII() *regexp.Regexp { return r.ascii }

// For returns the engine to run on s.
func (r *Regexp) For(s string) Matcher {
	return r.ForText(s, false)
}

// ForText is For for s taken from a text the caller checked with IsASCII
// once: with allASCII true, s isn't scanned again.
func (r *Regexp) ForText(s string, allASCII bool) Matcher {
	if r.special != 0 && r.needVM(s, allASCII) {
		return r.vmProg()
	}
	if !r.hasUni || allASCII || isASCII(s) {
		return r.asciiM
	}
	r.uniOnce.Do(func() {
		r.uni = r.compileVariant(outUni)
		r.uniM = &goMatcher{Regexp: r.uni, py: r}
	})
	return r.uniM
}

// needVM reports whether Go's regexp could match s differently from
// Python's re; allASCII is ForText's.
func (r *Regexp) needVM(s string, allASCII bool) bool {
	if r.special&spDollar != 0 && len(s) > 0 && s[len(s)-1] == '\n' {
		return true
	}
	if r.special&spNonBoundary != 0 && s == "" {
		return true
	}
	return r.special&spUniBoundary != 0 && !allASCII && hasNonASCIIWord(s)
}

// hasNonASCIIWord reports whether s has a non-ASCII character Python's \w
// matches, which Go's \b doesn't take for a word character.
func hasNonASCIIWord(s string) bool {
	i := firstNonASCII(s)
	if i < 0 {
		return false
	}
	for _, c := range s[i:] {
		if c >= utf8.RuneSelf && isWord(c) {
			return true
		}
	}
	return false
}

// vmProg returns the regex compiled for the VM.
func (r *Regexp) vmProg() *vmProg {
	r.vmOnce.Do(func() {
		t, err := translate(r.src, outUni|outVM)
		var p *vmProg
		if err == nil {
			p, err = compileVM(t.expr, r.ascii)
		}
		if err != nil {
			panic(fmt.Sprintf("pyre: regex %q compiles for ASCII input but not for the VM: %v", r.src, err))
		}
		r.vm = p
	})
	return r.vm
}

// isNullable reports whether the regex may match an empty string.
func (r *Regexp) isNullable() bool {
	r.nullOnce.Do(func() {
		re, err := syntax.Parse(r.ascii.String(), syntax.Perl)
		r.null = err != nil || nullable(re)
	})
	return r.null
}

// compileVariant compiles r's source with the translate options out.
func (r *Regexp) compileVariant(out int) *regexp.Regexp {
	t, err := translate(r.src, out)
	var re *regexp.Regexp
	if err == nil {
		re, err = regexp.Compile(t.expr)
	}
	if err != nil {
		// The variant has the ASCII regexp's structure with larger
		// classes; Go's limits on class sizes are far above anything a
		// template has.
		panic(fmt.Sprintf("pyre: regex %q compiles for ASCII input but not as variant %d: %v", r.src, out, err))
	}
	return re
}

// Search reports whether s contains a match, as Python's re.search(...) is
// not None; it is MatchString.
func (r *Regexp) Search(s string) bool { return r.MatchString(s) }

// MatchString reports whether s contains a match, as Python's re.search.
// A $ outside MULTILINE mode also matches before a final newline.
func (r *Regexp) MatchString(s string) bool { return r.For(s).MatchString(s) }

// FindStringSubmatch is regexp.Regexp.FindStringSubmatch.
func (r *Regexp) FindStringSubmatch(s string) []string { return r.For(s).FindStringSubmatch(s) }

// FindString is regexp.Regexp.FindString.
func (r *Regexp) FindString(s string) string {
	if loc := r.For(s).FindStringSubmatchIndex(s); loc != nil {
		return s[loc[0]:loc[1]]
	}
	return ""
}

// FindStringSubmatchIndex is regexp.Regexp.FindStringSubmatchIndex.
func (r *Regexp) FindStringSubmatchIndex(s string) []int {
	return r.For(s).FindStringSubmatchIndex(s)
}

// FindAllStringSubmatchIndex is Python's re.finditer, with the arguments
// of regexp.Regexp.FindAllStringSubmatchIndex.
func (r *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	return r.For(s).FindAllStringSubmatchIndex(s, n)
}

// LiteralPrefix is regexp.Regexp.LiteralPrefix (of either regexp: they
// differ only in classes).
func (r *Regexp) LiteralPrefix() (prefix string, complete bool) { return r.ascii.LiteralPrefix() }

// NumSubexp is regexp.Regexp.NumSubexp.
func (r *Regexp) NumSubexp() int { return r.ascii.NumSubexp() }

// MarshalText returns the Python source, so a saved template keeps it.
func (r *Regexp) MarshalText() ([]byte, error) { return []byte(r.src), nil }

// UnmarshalText compiles the Python source text.
func (r *Regexp) UnmarshalText(text []byte) error {
	n, err := Compile(string(text))
	if err != nil {
		return err
	}
	r.src, r.ascii, r.hasUni, r.names, r.special, r.emptyLoopCaps = n.src, n.ascii, n.hasUni, n.names, n.special, n.emptyLoopCaps
	r.uni, r.uniM, r.vm, r.null = nil, nil, nil, false
	r.asciiM = &goMatcher{Regexp: r.ascii, py: r}
	r.uniOnce, r.vmOnce, r.nullOnce = sync.Once{}, sync.Once{}, sync.Once{}
	return nil
}

// MarshalBinary is MarshalText, for gob.
func (r *Regexp) MarshalBinary() ([]byte, error) { return r.MarshalText() }

// UnmarshalBinary is UnmarshalText, for gob.
func (r *Regexp) UnmarshalBinary(data []byte) error { return r.UnmarshalText(data) }

// Sub is Python's re.sub(pattern, repl, s, count): it replaces the first
// count matches (all for count 0) with repl, a Python replacement template
// (\1, \g<1>, \g<name>, and string escapes such as \n). As in Python 3.7+,
// an empty match right after a match is replaced too.
func (r *Regexp) Sub(repl, s string, count int) (string, error) {
	out, _, err := r.Subn(repl, s, count)
	return out, err
}

// Subn is Python's re.subn: Sub, and the number of matches replaced.
func (r *Regexp) Subn(repl, s string, count int) (string, int, error) {
	tmpl, err := r.parseTemplate(repl)
	if err != nil {
		return "", 0, err
	}
	n := -1
	if count > 0 {
		n = count
	}
	matches := r.FindAllStringSubmatchIndex(s, n)
	if len(matches) == 0 {
		return s, 0, nil
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		b.WriteString(s[last:m[0]])
		for _, part := range tmpl {
			if part.group < 0 {
				b.WriteString(part.lit)
			} else if lo, hi := m[2*part.group], m[2*part.group+1]; lo >= 0 {
				b.WriteString(s[lo:hi])
			}
		}
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String(), len(matches), nil
}

// CheckReplacement reports an error in the replacement template repl, as
// Sub would.
func (r *Regexp) CheckReplacement(repl string) error {
	_, err := r.parseTemplate(repl)
	return err
}

type templatePart struct {
	lit   string
	group int // -1 for a literal
}

// parseTemplate reads a replacement template as Python's
// re._parser.parse_template does.
func (r *Regexp) parseTemplate(repl string) ([]templatePart, error) {
	if !strings.Contains(repl, `\`) {
		return []templatePart{{lit: repl, group: -1}}, nil
	}
	var parts []templatePart
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			parts = append(parts, templatePart{lit: lit.String(), group: -1})
			lit.Reset()
		}
	}
	bad := func(msg string) error {
		return &Error{Pattern: repl, Replacement: true, Pos: -1, Msg: msg}
	}
	group := func(n int) error {
		if n > r.NumSubexp() {
			return bad(fmt.Sprintf("invalid group reference %d", n))
		}
		if r.emptyLoopCaps[n] {
			// Python keeps the capture of the repetition's last, empty,
			// iteration ("" for (a|)+ on "a"), Go's regexp the one
			// before it ("a"): fail rather than replace with other text.
			return &Error{Pattern: r.src, Pos: -1, Unsupported: true,
				Msg: fmt.Sprintf("a replacement naming group %d, which can match empty inside a repeated group that can match empty, such as (a|)+ (Python's capture is that of a last, empty, iteration, Go's RE2's the one before; #337)", n)}
		}
		flush()
		parts = append(parts, templatePart{group: n})
		return nil
	}
	isOct := func(i int) bool { return i < len(repl) && repl[i] >= '0' && repl[i] <= '7' }
	isDig := func(i int) bool { return i < len(repl) && repl[i] >= '0' && repl[i] <= '9' }
	for i := 0; i < len(repl); i++ {
		c := repl[i]
		if c != '\\' {
			lit.WriteByte(c)
			continue
		}
		if i+1 >= len(repl) {
			return nil, bad(`bad escape (end of pattern)`)
		}
		i++
		e := repl[i]
		switch {
		case e == 'g':
			if i+1 >= len(repl) || repl[i+1] != '<' {
				return nil, bad("missing <")
			}
			end := strings.IndexByte(repl[i+2:], '>')
			if end < 0 {
				return nil, bad("missing >, unterminated name")
			}
			name := repl[i+2 : i+2+end]
			i += 2 + end
			idx := -1
			if n, err := strconv.Atoi(name); err == nil && name != "" && strings.Trim(name, "0123456789") == "" {
				idx = n
			} else {
				idx = r.ascii.SubexpIndex(name)
				if n, ok := r.names[name]; ok {
					idx = n
				}
				if idx < 0 {
					return nil, bad(fmt.Sprintf("unknown group name %q", name))
				}
			}
			if err := group(idx); err != nil {
				return nil, err
			}
		case e == '0':
			j := i + 1
			for j < len(repl) && j < i+3 && isOct(j) {
				j++
			}
			n, _ := strconv.ParseUint(repl[i:j], 8, 32)
			lit.WriteRune(rune(n & 0xff))
			i = j - 1
		case e >= '1' && e <= '9':
			j := i + 1
			if isDig(j) {
				j++
				if e <= '7' && isOct(j-1) && isOct(j) {
					n, _ := strconv.ParseUint(repl[i:j+1], 8, 32)
					if n > 0o377 {
						return nil, bad(fmt.Sprintf(`octal escape value \%s outside of range 0-0o377`, repl[i:j+1]))
					}
					lit.WriteRune(rune(n))
					i = j
					continue
				}
			}
			n, _ := strconv.Atoi(repl[i:j])
			if err := group(n); err != nil {
				return nil, err
			}
			i = j - 1
		default:
			if l, ok := simpleEscapes[e]; ok {
				lit.WriteRune(l)
			} else if isASCIILetter(rune(e)) {
				return nil, bad(fmt.Sprintf(`bad escape \%c`, e))
			} else {
				// Python keeps an unknown escape as it is.
				lit.WriteByte('\\')
				lit.WriteByte(e)
			}
		}
	}
	flush()
	return parts, nil
}

var simpleEscapes = map[byte]rune{'a': '\a', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v', '\\': '\\'}

func isASCIILetter(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }

// IsASCII reports whether s has only ASCII bytes (see ForText).
func IsASCII(s string) bool { return isASCII(s) }

// isASCII reports whether s has only ASCII bytes.
func isASCII(s string) bool { return firstNonASCII(s) < 0 }

// firstNonASCII returns the offset of s's first non-ASCII byte, or -1,
// looking at eight bytes at a time.
func firstNonASCII(s string) int {
	i := 0
	for ; i+8 <= len(s); i += 8 {
		v := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		if v&0x8080808080808080 != 0 {
			break
		}
	}
	for ; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return i
		}
	}
	return -1
}

// Escape is Python's re.escape: s with the characters re gives a meaning
// escaped with a backslash.
func Escape(s string) string {
	const special = "()[]{}?*+-|^$\\.&~# \t\n\r\v\f"
	if !strings.ContainsAny(s, special) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r < utf8.RuneSelf && strings.ContainsRune(special, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
