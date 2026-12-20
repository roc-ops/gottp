package macro

import (
	"math"
	"strings"
	"unicode"
	_ "unsafe" // go:linkname

	"github.com/dop251/goja"
)

// How deep regexp2 recurses parsing a pattern (PR #997 round 8).
//
// goja hands regexp2 (v1.11.4) a pattern Go's regexp can't run, when it
// compiles it or, for one Go's regexp runs, the first time it matches
// from an index past 0. regexp2's parser (syntax/parser.go) recurses in
// Go only in scanCharSet, once per class subtracted from a class, and
// reads the pattern twice: countCaptures, which reads every class and
// ignores every error, then scanRegex, which stops at the first error.
// regexp2Exact reads the pattern as both do, so its depth is the depth
// regexp2 reaches, not a bound on it: rx2Scan mirrors parser.go, line
// for line, in what moves the read position, what opens a class and
// what fails, and tracks no more of the tree it builds than those need
// (the open groups' kinds, whether a quantifier has something to
// repeat, the options, and the capture slots and names countCaptures
// notes). Every recursion is a frame on a slice here, so a pattern
// nested past what Go's stack holds is read in constant stack.
// TestRegexp2DepthDifferential checks it against regexp2's parser built
// with a depth counter.

// rxUnicode is which of goja's readings of a pattern a check covers:
// without the u flag, with it, or either (flags not known before goja
// converts them).
type rxUnicode int

const (
	rxNotUnicode rxUnicode = iota
	rxUnicodeFlag
	rxEitherUnicode
)

// goja's conversions of a pattern before it compiles one: a string
// value's unpaired surrogates written as \u escapes, then, without the
// u flag, its astral characters as \u escape pairs, or with it, its \u
// escape pairs as astral characters. regexp2 reads what they make.
//
//go:linkname gojaEscapeInvalidUtf16 github.com/dop251/goja.escapeInvalidUtf16
func gojaEscapeInvalidUtf16(s goja.String) string

//go:linkname gojaRegexpToUtf16 github.com/dop251/goja.convertRegexpToUtf16
func gojaRegexpToUtf16(p string) string

//go:linkname gojaRegexpToUnicode github.com/dop251/goja.convertRegexpToUnicode
func gojaRegexpToUnicode(p string) string

// rxToUtf16 is gojaRegexpToUtf16(p), which changes only a character
// past U+FFFF (its UTF-8 starts with a byte from 0xF0), without the
// copy and the decoding for a pattern that has none (PR #997 round 9:
// a pattern long enough to count is megabytes).
func rxToUtf16(p string) string {
	for b := byte(0xF0); b <= 0xF4; b++ {
		if strings.IndexByte(p, b) >= 0 {
			return gojaRegexpToUtf16(p)
		}
	}
	return p
}

// rxToUnicode is gojaRegexpToUnicode(p), which changes only a \u
// escape pair, without the decoding for a pattern that has no \u.
func rxToUnicode(p string) string {
	if strings.Contains(p, `\u`) {
		return gojaRegexpToUnicode(p)
	}
	return p
}

// regexp2Exact is how deep regexp2 recurses parsing p, a pattern as
// goja has it before the u flag's conversion, read as uni says (the
// deeper reading for either), and the byte, of the pattern regexp2 is
// handed, of the [ at which that first passes limit, or -1. Past limit
// it stops reading.
func regexp2Exact(p string, uni rxUnicode, limit int) (most, at int) {
	at = -1
	var prev string
	var runes []rune
	for _, u := range [...]bool{false, true} {
		if u && uni == rxNotUnicode || !u && uni == rxUnicodeFlag {
			continue
		}
		q := rxToUtf16(p)
		if u {
			q = rxToUnicode(p)
		}
		// Both readings are usually of p as it is: its runes once.
		if runes == nil || q != prev {
			prev, runes = q, []rune(q)
		}
		m, a := regexp2DepthRunes(runes, u, limit)
		most = max(most, m)
		if a >= 0 && (at < 0 || a < at) {
			at = a
		}
	}
	return most, at
}

// regexp2Depth2 is how deep regexp2 recurses parsing p, the pattern
// goja hands it (with the Unicode option if u), and the byte of p of
// the [ at which that first passes limit, or -1.
func regexp2Depth2(p string, u bool, limit int) (most, at int) {
	return regexp2DepthRunes([]rune(p), u, limit)
}

// regexp2DepthRunes is regexp2Depth2 of the pattern whose runes are
// pat, which it doesn't change.
func regexp2DepthRunes(pat []rune, u bool, limit int) (most, at int) {
	s := rx2Scan{limit: limit, at: -1, caps: map[int]bool{}}
	s.pat = pat
	if u {
		s.top = rx2U
	}
	s.opts = s.top
	if s.countCaptures() && s.at < 0 {
		s.reset()
		s.scanRegex()
	}
	if s.at < 0 {
		return s.most, -1
	}
	return s.most, len(string(s.pat[:s.at]))
}

// The options rx2Scan tracks, of regexp2's: (?n), (?x) and (?u) change
// what it reads. ECMAScript is always on (goja sets it).
const (
	rx2N = 1 << iota // ExplicitCapture
	rx2X             // IgnorePatternWhitespace
	rx2U             // Unicode
)

// The kinds of group rx2Scan tells apart: a conditional's, whose
// alternatives regexp2 counts, and any other.
const (
	rx2Plain = iota
	rx2Testgroup
	rx2Testref
)

type rx2Group struct {
	kind, children int
}

// rx2Set is a class scanCharSet is reading: its locals that last from
// one character to the next.
type rx2Set struct {
	chPrev             rune
	inRange, firstChar bool
}

// rx2Scan is regexp2's parser, as far as how deep it recurses.
type rx2Scan struct {
	pat       []rune
	pos       int
	top, opts int
	optStack  []int

	// countCaptures' notes.
	autocap, capcount, captop int
	caps                      map[int]bool
	names                     map[string]int
	namelist                  []string
	anyNames                  bool // len(capnames) > 0, for \k
	ignoreNextParen           bool

	// scanRegex's groups.
	group  rx2Group
	groups []rx2Group

	sets            []rx2Set
	most, limit, at int
}

func (p *rx2Scan) charsRight() int      { return len(p.pat) - p.pos }
func (p *rx2Scan) rightChar(i int) rune { return p.pat[p.pos+i] }
func (p *rx2Scan) next() rune {
	ch := p.pat[p.pos]
	p.pos++
	return ch
}

func (p *rx2Scan) reset() {
	p.pos = 0
	p.autocap = 1
	p.ignoreNextParen = false
	p.optStack = p.optStack[:0]
	p.opts = p.top
}

func (p *rx2Scan) pushOptions() { p.optStack = append(p.optStack, p.opts) }

func (p *rx2Scan) popKeepOptions() { p.optStack = p.optStack[:len(p.optStack)-1] }

func (p *rx2Scan) popOptions() {
	p.opts = p.optStack[len(p.optStack)-1]
	p.optStack = p.optStack[:len(p.optStack)-1]
}

func (p *rx2Scan) noteCaptureSlot(i int) {
	if !p.caps[i] {
		p.caps[i] = true
		p.capcount++
		if p.captop <= i {
			if i == math.MaxInt32 {
				p.captop = i
			} else {
				p.captop = i + 1
			}
		}
	}
}

func (p *rx2Scan) noteCaptureName(name string) {
	if p.names == nil {
		p.names = map[string]int{}
	}
	if _, ok := p.names[name]; !ok {
		p.names[name] = 0
		p.namelist = append(p.namelist, name)
	}
}

// assignNameSlots gives each name a slot, as regexp2's does; after it
// capnames also has a name for each slot if any slot is skipped.
func (p *rx2Scan) assignNameSlots() {
	for _, name := range p.namelist {
		for p.caps[p.autocap] {
			p.autocap++
		}
		p.names[name] = p.autocap
		p.noteCaptureSlot(p.autocap)
		p.autocap++
	}
	p.anyNames = len(p.namelist) > 0 || p.capcount < p.captop
}

// countCaptures is regexp2's first reading; false where it fails (a
// group number too large), and regexp2 reads no further.
func (p *rx2Scan) countCaptures() bool {
	p.noteCaptureSlot(0)
	p.autocap = 1
	for p.charsRight() > 0 && p.at < 0 {
		ch := p.next()
		switch ch {
		case '\\':
			if p.charsRight() > 0 {
				p.scanBackslash(true)
			}
		case '#':
			if p.opts&rx2X != 0 {
				p.pos--
				p.scanBlank()
			}
		case '[':
			p.scanCharSet(true)
		case ')':
			if len(p.optStack) > 0 {
				p.popOptions()
			}
		case '(':
			if p.charsRight() >= 2 && p.rightChar(1) == '#' && p.rightChar(0) == '?' {
				p.pos--
				p.scanBlank()
			} else {
				p.pushOptions()
				if p.charsRight() > 0 && p.rightChar(0) == '?' {
					p.pos++
					if p.charsRight() > 1 && (p.rightChar(0) == '<' || p.rightChar(0) == '\'') {
						p.pos++
						ch = p.rightChar(0)
						if ch != '0' && rx2IsWordChar(ch) {
							if ch >= '1' && ch <= '9' {
								dec, ok := p.scanDecimal()
								if !ok {
									return false
								}
								p.noteCaptureSlot(dec)
							} else {
								p.noteCaptureName(p.scanCapname())
							}
						}
					} else {
						p.scanOptions()
						if p.charsRight() > 0 {
							if p.rightChar(0) == ')' {
								p.pos++
								p.popKeepOptions()
							} else if p.rightChar(0) == '(' {
								p.ignoreNextParen = true
								continue
							}
						}
					}
				} else if p.opts&rx2N == 0 && !p.ignoreNextParen {
					p.noteCaptureSlot(p.autocap)
					p.autocap++
				}
			}
			p.ignoreNextParen = false
		}
	}
	p.assignNameSlots()
	return true
}

// scanRegex is regexp2's second reading, to its first error.
func (p *rx2Scan) scanRegex() {
	p.group, p.groups = rx2Group{}, nil
	for p.charsRight() > 0 && p.at < 0 {
		if !p.scanBlank() {
			return
		}
		start := p.pos
		for p.charsRight() > 0 {
			ch := p.rightChar(0)
			stop := rx2IsSpecial(ch)
			if p.opts&rx2X != 0 {
				stop = rx2IsStopperX(ch)
			}
			if stop && !(ch == '{' && !p.isTrueQuantifier()) {
				break
			}
			p.pos++
		}
		end := p.pos
		p.scanBlank()
		var ch rune
		isQuant := false
		if p.charsRight() == 0 {
			ch = '!'
		} else if ch = p.rightChar(0); rx2IsSpecial(ch) {
			isQuant = rx2IsQuantifier(ch)
			p.pos++
		} else {
			ch = ' '
		}
		// What a quantifier would repeat: nothing at the start of a
		// step (each ends with none), the last character before it.
		unit := start < end && isQuant
		switch ch {
		case '!':
			return
		case ' ':
			continue
		case '[':
			if !p.scanCharSet(false) {
				return
			}
			unit = true
		case '(':
			p.pushOptions()
			kind, node, ok := p.scanGroupOpen()
			if !ok {
				return
			}
			if !node {
				p.popKeepOptions()
			} else {
				p.groups = append(p.groups, p.group)
				p.group = rx2Group{kind: kind}
			}
			continue
		case '|':
			if p.group.kind != rx2Plain {
				p.group.children++
			}
			continue
		case ')':
			if len(p.groups) == 0 {
				return
			}
			if p.group.kind != rx2Plain {
				p.group.children++
				if p.group.kind == rx2Testref && p.group.children > 2 || p.group.children > 3 {
					return
				}
			}
			unit = true
			p.group = p.groups[len(p.groups)-1]
			p.groups = p.groups[:len(p.groups)-1]
			if p.group.kind == rx2Testgroup && p.group.children == 0 {
				p.group.children++
				unit = false
			}
			p.popOptions()
			if !unit {
				continue
			}
		case '\\':
			if !p.scanBackslash(false) {
				return
			}
			unit = true
		case '^', '$', '.':
			unit = true
		case '{', '*', '+', '?':
			if !unit {
				return
			}
			p.pos--
		default:
			return
		}
		if !p.scanBlank() {
			return
		}
		if p.charsRight() == 0 || !p.isTrueQuantifier() {
			continue
		}
		var lo, hi int
		switch p.next() {
		case '*', '+':
			hi = math.MaxInt32
		case '?':
			hi = 1
		case '{':
			s := p.pos
			var ok bool
			if lo, ok = p.scanDecimal(); !ok {
				return
			}
			hi = lo
			if s < p.pos && p.charsRight() > 0 && p.rightChar(0) == ',' {
				p.pos++
				if p.charsRight() == 0 || p.rightChar(0) == '}' {
					hi = math.MaxInt32
				} else if hi, ok = p.scanDecimal(); !ok {
					return
				}
			}
			if s == p.pos || p.charsRight() == 0 || p.next() != '}' {
				p.pos = s - 1
				continue
			}
		default:
			return
		}
		if !p.scanBlank() {
			return
		}
		if p.charsRight() > 0 && p.rightChar(0) == '?' {
			p.pos++
		}
		if lo > hi {
			return
		}
	}
}

// scanGroupOpen reads past (: the group's kind, false for an options
// group ((?i)), and false where regexp2 fails.
func (p *rx2Scan) scanGroupOpen() (kind int, node, ok bool) {
	closeCh := '>'
	if p.charsRight() == 0 || p.rightChar(0) != '?' || p.charsRight() > 1 && p.rightChar(1) == ')' {
		if p.opts&rx2N != 0 || p.ignoreNextParen {
			p.ignoreNextParen = false
		}
		return rx2Plain, true, true
	}
	p.pos++
	if p.charsRight() == 0 {
		return 0, false, false
	}
	switch ch := p.next(); ch {
	case ':', '=', '!', '>':
		return rx2Plain, true, true
	case '\'', '<':
		if ch == '\'' {
			closeCh = '\''
		}
		if p.charsRight() == 0 {
			return 0, false, false
		}
		switch ch = p.next(); ch {
		case '=', '!':
			if closeCh == '\'' {
				return 0, false, false
			}
			return rx2Plain, true, true
		default:
			p.pos--
			capnum, uncapnum := -1, -1
			proceed := false
			if ch >= '0' && ch <= '9' {
				if capnum, ok = p.scanDecimal(); !ok {
					return 0, false, false
				}
				if !p.caps[capnum] {
					capnum = -1
				}
				if p.charsRight() > 0 && !(p.rightChar(0) == closeCh || p.rightChar(0) == '-') {
					return 0, false, false
				}
				if capnum == 0 {
					return 0, false, false
				}
			} else if rx2IsWordChar(ch) {
				if slot, ok := p.names[p.scanCapname()]; ok {
					capnum = slot
				}
				if p.charsRight() > 0 && !(p.rightChar(0) == closeCh || p.rightChar(0) == '-') {
					return 0, false, false
				}
			} else if ch == '-' {
				proceed = true
			} else {
				return 0, false, false
			}
			if (capnum != -1 || proceed) && p.charsRight() > 0 && p.rightChar(0) == '-' {
				p.pos++
				if p.charsRight() == 0 {
					return 0, false, false
				}
				ch = p.rightChar(0)
				if ch >= '0' && ch <= '9' {
					if uncapnum, ok = p.scanDecimal(); !ok || !p.caps[uncapnum] {
						return 0, false, false
					}
				} else if rx2IsWordChar(ch) {
					slot, ok := p.names[p.scanCapname()]
					if !ok {
						return 0, false, false
					}
					uncapnum = slot
				} else {
					return 0, false, false
				}
				if p.charsRight() > 0 && p.rightChar(0) != closeCh {
					return 0, false, false
				}
			}
			if (capnum != -1 || uncapnum != -1) && p.charsRight() > 0 && p.next() == closeCh {
				return rx2Plain, true, true
			}
			return 0, false, false
		}
	case '(':
		parenPos := p.pos
		if p.charsRight() > 0 {
			ch = p.rightChar(0)
			if ch >= '0' && ch <= '9' {
				capnum, ok := p.scanDecimal()
				if ok && p.charsRight() > 0 && p.next() == ')' && p.caps[capnum] {
					return rx2Testref, true, true
				}
				return 0, false, false
			} else if rx2IsWordChar(ch) {
				if _, ok := p.names[p.scanCapname()]; ok && p.charsRight() > 0 && p.next() == ')' {
					return rx2Testref, true, true
				}
			}
		}
		p.pos = parenPos - 1
		p.ignoreNextParen = true
		if cr := p.charsRight(); cr >= 3 && p.rightChar(1) == '?' {
			c2 := p.rightChar(2)
			if c2 == '#' || c2 == '\'' || cr >= 4 && c2 == '<' && p.rightChar(3) != '!' && p.rightChar(3) != '=' {
				return 0, false, false
			}
		}
		return rx2Testgroup, true, true
	default:
		p.pos--
		if p.group.kind != rx2Testgroup {
			p.scanOptions()
		}
		if p.charsRight() == 0 {
			return 0, false, false
		}
		switch p.next() {
		case ')':
			return 0, false, true
		case ':':
			return rx2Plain, true, true
		}
		return 0, false, false
	}
}

// scanBackslash reads past \; false where regexp2 fails.
func (p *rx2Scan) scanBackslash(scanOnly bool) bool {
	if p.charsRight() == 0 {
		return false
	}
	switch p.rightChar(0) {
	case 'b', 'B', 'A', 'G', 'Z', 'z', 'w', 'W', 's', 'S', 'd', 'D':
		p.pos++
		return true
	case 'p', 'P':
		p.pos++
		return p.parseProperty()
	}
	return p.scanBasicBackslash(scanOnly)
}

func (p *rx2Scan) scanBasicBackslash(scanOnly bool) bool {
	if p.charsRight() == 0 {
		return false
	}
	angled, k := false, false
	backpos := p.pos
	ch := p.rightChar(0)
	// \k<name> is a reference once a name is known: as countCaptures
	// reads, a name before it; after, any name, or any slot when a slot
	// is skipped (len(capnames) > 0).
	if ch == 'k' && (p.anyNames || len(p.namelist) > 0) {
		if p.charsRight() >= 2 {
			p.pos++
			angled = p.next() == '<'
		}
		if !angled || p.charsRight() <= 0 {
			return false
		}
		ch = p.rightChar(0)
		k = true
	}
	if angled && ch >= '0' && ch <= '9' {
		capnum, ok := p.scanDecimal()
		if !ok {
			return false
		}
		if p.charsRight() > 0 && p.next() == '>' {
			return p.caps[capnum]
		}
	} else if !angled && ch >= '1' && ch <= '9' {
		capnum, ok := p.scanDecimal()
		if !ok {
			return false
		}
		if scanOnly || p.caps[capnum] {
			return true
		}
	} else if angled {
		name := p.scanCapname()
		if name != "" && p.charsRight() > 0 && p.next() == '>' {
			if scanOnly {
				return true
			}
			_, ok := p.names[name]
			return ok
		} else if k {
			return false
		}
	}
	p.pos = backpos
	_, ok := p.scanCharEscape()
	return ok
}

// scanCharSet reads a class, past its [; false where regexp2 fails
// (scanRegex's reading: countCaptures ignores it). A class subtracted
// from it is read as a frame pushed on p.sets, not a call.
func (p *rx2Scan) scanCharSet(scanOnly bool) bool {
	base := len(p.sets)
	p.openSet()
	for len(p.sets) > base {
		if p.at >= 0 {
			return false
		}
		f := &p.sets[len(p.sets)-1]
		if p.charsRight() == 0 {
			// Unterminated.
			if !scanOnly || !p.closeSet(base, scanOnly) {
				return false
			}
			continue
		}
		fTranslated := false
		ch := p.next()
		if ch == ']' {
			// Under ECMAScript a leading ] closes the class too.
			if !p.closeSet(base, scanOnly) {
				return false
			}
			continue
		} else if ch == '\\' && p.charsRight() > 0 {
			ch = p.next()
			switch ch {
			case 'D', 'd', 'S', 's', 'W', 'w':
				if !scanOnly && f.inRange {
					return false
				}
				f.firstChar = false
				continue
			case 'p', 'P':
				if !scanOnly && (f.inRange || !p.parseProperty()) {
					return false
				}
				if scanOnly {
					p.parseProperty()
				}
				f.firstChar = false
				continue
			case '-':
				f.firstChar = false
				continue
			default:
				p.pos--
				var ok bool
				if ch, ok = p.scanCharEscape(); !ok {
					if !scanOnly || !p.closeSet(base, scanOnly) {
						return false
					}
					continue
				}
				fTranslated = true
			}
		} else if ch == '[' {
			// A POSIX name ([:alpha:]) is skipped, and its [ read.
			if p.charsRight() > 0 && p.rightChar(0) == ':' && !f.inRange {
				save := p.pos
				p.pos++
				if p.charsRight() > 1 && p.rightChar(0) == '^' {
					p.pos++
				}
				p.scanCapname()
				if p.charsRight() < 2 || p.next() != ':' || p.next() != ']' {
					p.pos = save
				}
			}
		}
		if f.inRange {
			f.inRange = false
			if !scanOnly {
				if ch == '[' && !fTranslated && !f.firstChar {
					p.openSet()
					continue
				}
				if f.chPrev > ch {
					return false
				}
			}
		} else if p.charsRight() >= 2 && p.rightChar(0) == '-' && p.rightChar(1) != ']' {
			f.chPrev = ch
			f.inRange = true
			p.pos++
		} else if p.charsRight() >= 1 && ch == '-' && !fTranslated && p.rightChar(0) == '[' && !f.firstChar {
			p.pos++
			p.openSet()
			continue
		}
		f.firstChar = false
	}
	return true
}

// openSet starts reading a class, just past its [.
func (p *rx2Scan) openSet() {
	p.sets = append(p.sets, rx2Set{firstChar: true})
	if d := len(p.sets); d > p.most {
		p.most = d
		if d > p.limit && p.at < 0 {
			p.at = p.pos - 1
		}
	}
	if p.charsRight() > 0 && p.rightChar(0) == '^' {
		p.pos++
	}
}

// closeSet ends the class read last; false where regexp2 fails: a
// class after one subtracted (scanRegex's reading).
func (p *rx2Scan) closeSet(base int, scanOnly bool) bool {
	p.sets = p.sets[:len(p.sets)-1]
	if len(p.sets) > base {
		if !scanOnly && p.charsRight() > 0 && p.rightChar(0) != ']' {
			return false
		}
		p.sets[len(p.sets)-1].firstChar = false
	}
	return true
}

func (p *rx2Scan) scanBlank() bool {
	if p.opts&rx2X != 0 {
		for {
			for p.charsRight() > 0 && rx2IsSpace(p.rightChar(0)) {
				p.pos++
			}
			if p.charsRight() == 0 {
				break
			}
			if p.rightChar(0) == '#' {
				for p.charsRight() > 0 && p.rightChar(0) != '\n' {
					p.pos++
				}
			} else if p.charsRight() >= 3 && p.rightChar(2) == '#' && p.rightChar(1) == '?' && p.rightChar(0) == '(' {
				for p.charsRight() > 0 && p.rightChar(0) != ')' {
					p.pos++
				}
				if p.charsRight() == 0 {
					return false
				}
				p.pos++
			} else {
				break
			}
		}
		return true
	}
	for {
		if p.charsRight() < 3 || p.rightChar(2) != '#' || p.rightChar(1) != '?' || p.rightChar(0) != '(' {
			return true
		}
		for p.charsRight() > 0 && p.rightChar(0) != ')' {
			p.pos++
		}
		if p.charsRight() == 0 {
			return false
		}
		p.pos++
	}
}

func (p *rx2Scan) scanCapname() string {
	start := p.pos
	for p.charsRight() > 0 {
		if !rx2IsWordChar(p.next()) {
			p.pos--
			break
		}
	}
	return string(p.pat[start:p.pos])
}

func (p *rx2Scan) scanDecimal() (int, bool) {
	const div10, mod10 = math.MaxInt32 / 10, math.MaxInt32 % 10
	i := 0
	for p.charsRight() > 0 {
		d := int(p.rightChar(0) - '0')
		if d < 0 || d > 9 {
			break
		}
		p.pos++
		if i > div10 || i == div10 && d > mod10 {
			return 0, false
		}
		i = i*10 + d
	}
	return i, true
}

// scanOptions reads options ((?imnsx-imnsx), to the first not one.
func (p *rx2Scan) scanOptions() {
	for off := false; p.charsRight() > 0; p.pos++ {
		ch := p.rightChar(0)
		if ch == '-' {
			off = true
			continue
		} else if ch == '+' {
			off = false
			continue
		}
		var bit int
		switch ch {
		case 'i', 'I', 'm', 'M', 's', 'S', 'd', 'D':
		case 'n', 'N':
			bit = rx2N
		case 'x', 'X':
			bit = rx2X
		case 'u', 'U':
			bit = rx2U
		default: // r and e only at the top, the rest none
			return
		}
		if off {
			p.opts &^= bit
		} else {
			p.opts |= bit
		}
	}
}

// parseProperty reads X of \pX or \p{X}; false where regexp2 fails.
func (p *rx2Scan) parseProperty() bool {
	if p.charsRight() >= 1 && p.rightChar(0) != '{' {
		return rx2UnicodeCat(string(p.next()))
	}
	if p.charsRight() < 3 || p.next() != '{' {
		return false
	}
	start := p.pos
	for p.charsRight() > 0 {
		if ch := p.next(); !(rx2IsWordChar(ch) || ch == '-') {
			p.pos--
			break
		}
	}
	name := string(p.pat[start:p.pos])
	if p.charsRight() == 0 || p.next() != '}' {
		return false
	}
	return rx2UnicodeCat(name)
}

// scanCharEscape reads a character's escape, past \: the character,
// and false where regexp2 fails (under ECMAScript, a \u{ with the
// Unicode option only).
func (p *rx2Scan) scanCharEscape() (rune, bool) {
	ch := p.next()
	if ch >= '0' && ch <= '7' {
		p.pos--
		return p.scanOctal(), true
	}
	pos := p.pos
	var r rune
	ok := true
	switch ch {
	case 'x':
		if p.charsRight() > 0 && p.rightChar(0) == '{' {
			return ch, true
		}
		r, ok = p.scanHex(2)
	case 'u':
		if p.opts&rx2U != 0 && p.charsRight() > 0 && p.rightChar(0) == '{' {
			p.pos++
			return p.scanHexUntilBrace()
		}
		r, ok = p.scanHex(4)
	case 'a':
		return '\u0007', true
	case 'b':
		return '\b', true
	case 'e':
		return '\u001B', true
	case 'f':
		return '\f', true
	case 'n':
		return '\n', true
	case 'r':
		return '\r', true
	case 't':
		return '\t', true
	case 'v':
		return '\u000B', true
	case 'c':
		r, ok = p.scanControl()
	default:
		return ch, true
	}
	if !ok {
		p.pos = pos
		return ch, true
	}
	return r, true
}

func (p *rx2Scan) scanControl() (rune, bool) {
	if p.charsRight() <= 0 {
		return 0, false
	}
	ch := p.next()
	if ch >= 'a' && ch <= 'z' {
		ch -= 'a' - 'A'
	}
	ch -= '@'
	return ch, ch >= 0 && ch < ' '
}

func (p *rx2Scan) scanHexUntilBrace() (rune, bool) {
	i := 0
	hasContent := false
	for p.charsRight() > 0 {
		ch := p.next()
		if ch == '}' {
			return rune(i), hasContent
		}
		hasContent = true
		d := rx2HexDigit(ch)
		if d < 0 {
			return 0, false
		}
		i = i*0x10 + d
		if i > unicode.MaxRune {
			return 0, false
		}
	}
	return 0, false
}

func (p *rx2Scan) scanHex(c int) (rune, bool) {
	i := 0
	if p.charsRight() >= c {
		for c > 0 {
			d := rx2HexDigit(p.next())
			if d < 0 {
				break
			}
			i = i*0x10 + d
			c--
		}
	}
	return rune(i), c == 0
}

func rx2HexDigit(ch rune) int {
	switch {
	case ch >= '0' && ch <= '9':
		return int(ch - '0')
	case ch >= 'a' && ch <= 'f':
		return int(ch-'a') + 0xa
	case ch >= 'A' && ch <= 'F':
		return int(ch-'A') + 0xa
	}
	return -1
}

func (p *rx2Scan) scanOctal() rune {
	c := min(3, p.charsRight())
	i := 0
	d := int(p.rightChar(0) - '0')
	for c > 0 && d <= 7 && d >= 0 {
		if i >= 0x20 { // ECMAScript
			break
		}
		i = i*8 + d
		c--
		p.pos++
		if p.pos != len(p.pat) {
			d = int(p.rightChar(0) - '0')
		}
	}
	return rune(i & 0xFF)
}

func (p *rx2Scan) isTrueQuantifier() bool {
	nChars := p.charsRight()
	if nChars == 0 {
		return false
	}
	startpos := p.pos
	ch := p.pat[startpos]
	if ch != '{' {
		return rx2IsQuantifier(ch)
	}
	pos := startpos
	for {
		nChars--
		if nChars <= 0 {
			break
		}
		pos++
		ch = p.pat[pos]
		if ch < '0' || ch > '9' {
			break
		}
	}
	if nChars == 0 || pos-startpos == 1 {
		return false
	}
	if ch == '}' {
		return true
	}
	if ch != ',' {
		return false
	}
	for {
		nChars--
		if nChars <= 0 {
			break
		}
		pos++
		ch = p.pat[pos]
		if ch < '0' || ch > '9' {
			break
		}
	}
	return nChars > 0 && ch == '}'
}

// regexp2's character categories, below '}'.
const (
	rx2Q = 5 // quantifier
	rx2S = 4 // ordinary stopper
	rx2Z = 3 // ScanBlank stopper
	rx2W = 2 // whitespace
)

var rx2Category = [...]byte{
	0, 0, 0, 0, 0, 0, 0, 0, 0, rx2W, rx2W, rx2W, rx2W, rx2W, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	//  !  "  #  $  %  &  '  (  )  *  +  ,  -  .  /  0  1  2  3  4  5  6  7  8  9  :  ;  <  =  >  ?
	rx2W, 0, 0, rx2Z, rx2S, 0, 0, 0, rx2S, rx2S, rx2Q, rx2Q, 0, 0, rx2S, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, rx2Q,
	// @A  B  C  D  E  F  G  H  I  J  K  L  M  N  O  P  Q  R  S  T  U  V  W  X  Y  Z  [  \  ]  ^  _
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, rx2S, rx2S, 0, rx2S, 0,
	// 'a  b  c  d  e  f  g  h  i  j  k  l  m  n  o  p  q  r  s  t  u  v  w  x  y  z  {  |  }  ~
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, rx2Q, rx2S, 0, 0, 0,
}

func rx2IsSpace(ch rune) bool      { return ch <= ' ' && rx2Category[ch] == rx2W }
func rx2IsSpecial(ch rune) bool    { return ch <= '|' && rx2Category[ch] >= rx2S }
func rx2IsStopperX(ch rune) bool   { return ch <= '|' && rx2Category[ch] >= rx2W }
func rx2IsQuantifier(ch rune) bool { return ch <= '{' && rx2Category[ch] >= rx2Q }

// rx2IsWordChar is regexp2's IsWordChar.
func rx2IsWordChar(r rune) bool {
	return unicode.In(r, unicode.L, unicode.Mn, unicode.Nd, unicode.Pc) || r == '\u200D' || r == '\u200C'
}

// rx2UnicodeCat is regexp2's isValidUnicodeCat: a script, category or
// property name Go's unicode package has.
func rx2UnicodeCat(name string) bool {
	if _, ok := unicode.Scripts[name]; ok {
		return true
	}
	if _, ok := unicode.Categories[name]; ok {
		return true
	}
	_, ok := unicode.Properties[name]
	return ok
}
