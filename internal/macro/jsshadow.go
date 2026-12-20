package macro

import (
	"math"
	"math/bits"
	"strings"
)

// jsShadowNest is a second count of how deeply src nests (brackets, a
// template's ${, and a regular expression literal's groups and
// subtracted classes), one that needs no lexer: it is at least what
// goja nests at every byte of a program goja's parser accepts, however
// goja splits that program into tokens (PR #997 round 11). It returns
// the byte at which that count first passes JSSourceNest, or -1.
// onClose, when it isn't nil, gets the offset of each regular
// expression literal's last byte and its depth, once for each reading
// that closes one there (a test takes the deepest).
//
// jsSourceNest's lexer decides, at each /, whether goja reads a regular
// expression or a division, and at each }, whether it closes a block
// or a template's ${; where it decides wrong, it can read code as text
// or text as code, and so miss brackets and literals that goja nests.
// This pass doesn't decide where the bytes alone can't: it runs every
// way of reading src at once. It reads each byte as goja's lexer does
// in each lexical state (code, a string, a template's text, a comment,
// a regular expression's body, a class in it, an escape), and where
// the next state depends on what goja's parser expects, it goes on in
// each that may be goja's:
//   - a / in code is a division unless the code byte before it (but
//     for spaces) leaves goja's parser expecting an operand
//     (shDivAfter), and a regular expression unless that byte ends a
//     whole operand on the same line (shReAfter);
//   - a } in code closes a bracket if one may be open since the
//     innermost ${, and closes the ${ if one may be open and no
//     bracket need be.
//
// Readings in the same state are merged into one that keeps the most
// of each count (and, of the brackets open since the innermost ${, the
// least too) and either of each "may" (and, for the ${ bookkeeping,
// only readings with the same number of ${ open, up to shTK; past it,
// a ${'s close falls back to a count that is never less). Every step
// only adds to, takes from, or keeps a count, and only adds readings
// as a "may" grows; so the merged reading never counts less than any
// reading merged into it, and never drops a turn one of them takes.
// A reading also ends where goja can't parse what follows (a \ in code
// that doesn't start a \u escape, a number, quote or \ right after a
// regular expression's closing /, a } with no bracket or ${ open):
// goja's own reading of a program it parses never does that. Where
// goja's lexer reads a regular expression's class past what the
// language allows, this pass reads it the same way: a line break in a
// class ends the literal with an empty pattern and code goes on, and
// the end of src closes it.
//
// So goja's own reading is one of those this pass runs, and the
// brackets it has open at a byte, and the depth of a regular
// expression literal it compiles (regexpDepth: jsGroupDepth's groups
// and regexp2Bound's bound on regexp2's classes, which this pass
// counts from the same bytes), are never above this pass's count
// there; no way of splitting src into tokens that goja may take can
// hide a literal or a bracket from it. The states are finite and each
// byte moves each one once: one pass, linear in len(src), with no
// recursion.
//
// It can count more than goja does, where a reading goja never makes
// is merged with goja's, but only by the brackets that reading reads
// as code in a string, comment or regular expression goja reads, or
// hides in text around a / or } it reads both ways; in real code that
// stays far under the limit (TestJSShadowNestBundle).
func jsShadowNest(src string, onClose func(at int, depth int64)) int {
	return shadowNest(src, onClose, int64(JSSourceNest))
}

// shadowNest is jsShadowNest, taking a literal's exact count where the
// bound passes exactFrom: JSSourceNest, or less in a test, to check the
// exact counts against goja's.
func shadowNest(src string, onClose func(at int, depth int64), exactFrom int64) int {
	s := shScan{src: src, limit: int64(JSSourceNest), exactFrom: exactFrom, onClose: onClose}
	s.alive[0] = 1 << shCode
	s.buf[0][0][shCode] = shReading{re: true}
	n := len(src)
	for i := 0; i < n; i++ {
		if s.idle() && shPlain[src[i]] {
			// No state changes on these bytes: skip to the next byte
			// that could change one. The last that isn't a space
			// says, in code, whether a / after it may be a division
			// or start a regular expression.
			i0 := i
			for i+1 < n && shPlain[src[i+1]] {
				i++
			}
			j := i
			for j >= i0 && shBlank(src[j]) {
				j--
			}
			if j >= i0 {
				re, div := shReAfter(src, j), shDivAfter(src, j)
				for t := range s.alive {
					if s.alive[t]&(1<<shCode) != 0 {
						r := &s.buf[s.p][t][shCode]
						r.re, r.div = re, div
					}
				}
			}
			continue
		}
		s.step(i)
		if s.failed {
			return i
		}
	}
	if s.atEnd() {
		return n - 1
	}
	return -1
}

// atEnd closes the regular expression literals that src ends inside a
// class of: goja's lexer reads the end of src as the class's close (a
// class's end and the end of src are both -1 to it) and compiles the
// bytes between the opening / and the last byte. It reports whether one
// nests past the limit.
func (s *shScan) atEnd() bool {
	n := int64(len(s.src))
	for t := range s.alive {
		for _, st := range []int{shReCls, shReClsEsc, shReClsEscCR} {
			if s.alive[t]&(1<<st) == 0 {
				continue
			}
			r := s.buf[s.p][t][st]
			depth := s.depth(&r, len(s.src)-1)
			if s.onClose != nil {
				s.onClose(int(n-1), depth)
			}
			if 2*r.d+1+depth > s.limit {
				return true
			}
		}
	}
	return false
}

// depth is how deeply r's regular expression literal, whose pattern
// ends before byte end, nests: the bound r counts (its groups, and 1
// plus its "-[" once it has a class: no more than regexp2 opens, see
// regexp2Bound), and where that passes the limit (exactFrom), the
// exact count the
// lexer takes too (regexpDepth) of the pattern from r's opening /, if
// every reading merged in r opened it there. All of them read the same
// pattern then: from a given /, goja's lexer reads the literal's end
// one way. Readings with different opening / that are alive at once
// merge into at most one per bucket and state, so the exact counts
// cost at most that many passes over src (and the last is kept).
func (s *shScan) depth(r *shReading, end int) int64 {
	depth := r.m
	if r.b {
		depth = max(depth, 1+r.k)
	}
	if 2*r.d+1+depth <= s.exactFrom || r.many {
		return depth
	}
	if s.exactS0 != r.s0+1 || s.exactEnd != end {
		most, _ := regexpDepth(s.src[r.s0+1:end], math.MaxInt)
		s.exactS0, s.exactEnd, s.exact = r.s0+1, end, int64(most)
	}
	return min(depth, s.exact)
}

// shTK is how many ${ open at once jsShadowNest keeps apart: readings
// with more are merged in one more bucket.
const shTK = 4

// shScan is jsShadowNest's state: for each number of ${ open (up to
// shTK, then one bucket for more) and each lexical state, the merged
// reading in it, if one is alive, double-buffered by p.
type shScan struct {
	src     string
	limit   int64
	onClose func(at int, depth int64)
	buf     [2][shTK + 2][shN]shReading
	p       int
	alive   [shTK + 2]uint32
	nalive  [shTK + 2]uint32
	failed  bool
	// The last exact count depth took: of src[exactS0:exactEnd]; it
	// takes them where its bound passes exactFrom.
	exactFrom int64
	exactS0   int64
	exactEnd  int
	exact     int64
	// The byte being read, at i, and whether it is a line terminator
	// goja's lexer reads as one (LF, CR, U+2028, U+2029).
	i  int
	c  byte
	lt bool
}

// idle reports whether no reading is in a state that a byte leaves
// whatever it is.
func (s *shScan) idle() bool {
	for _, a := range s.alive {
		if a&shPending != 0 {
			return false
		}
	}
	return true
}

func (s *shScan) step(i int) {
	src := s.src
	c := src[i]
	s.i, s.c = i, c
	s.lt = c == '\n' || c == '\r' ||
		c == 0xE2 && i+2 < len(src) && src[i+1] == 0x80 && (src[i+2] == 0xA8 || src[i+2] == 0xA9)
	s.nalive = [shTK + 2]uint32{}
	for t, a := range s.alive {
		for a != 0 {
			st := bits.TrailingZeros32(a)
			a &= a - 1
			s.read(st, s.buf[s.p][t][st])
		}
	}
	s.p = 1 - s.p
	s.alive = s.nalive
}

// put adds r to the readings in state st after this byte.
func (s *shScan) put(st int, r *shReading) {
	t := int(min(r.tpl, shTK+1))
	if s.nalive[t]&(1<<st) == 0 {
		s.buf[1-s.p][t][st] = *r
		s.nalive[t] |= 1 << st
		return
	}
	s.buf[1-s.p][t][st].merge(r)
}

// open is code's (, [ or {.
func (s *shScan) open(r shReading) {
	r.d++
	r.e++
	r.en++
	if 2*r.d > s.limit {
		s.failed = true
	}
	s.put(shCode, &r)
}

// closeTpl is a } that closes the innermost ${: on in its template's
// text, with the count of brackets open since the ${ around it back.
func (s *shScan) closeTpl(r shReading) {
	r.d = max(r.d-1, 0)
	r.tpl--
	switch l := r.tpl; {
	case l >= shTK:
		// From the merged bucket, whose readings may have had
		// different numbers of ${ open: what they saved no longer
		// lines up, and the bracket count, never less, stands in.
		r.e, r.en = r.d, 0
		for k := range r.sv {
			r.sv[k], r.svn[k] = math.MaxInt64, 0
		}
	case l == 0:
		r.e, r.en = r.d, 0
	default:
		r.e, r.en = min(r.sv[l-1], r.d), r.svn[l-1]
	}
	s.put(shTpl, &r)
}

func (s *shScan) code(r shReading) {
	src, i, c := s.src, s.i, s.c
	switch {
	case c == '/':
	case s.lt:
		r.re = true
	case !shBlank(c):
		r.re = shReAfter(src, i)
		r.div = shDivAfter(src, i)
	}
	switch c {
	case '(', '[', '{':
		s.open(r)
	case ')', ']':
		r.d = max(r.d-1, 0)
		r.e = max(r.e-1, 0)
		r.en = max(r.en-1, 0)
		s.put(shCode, &r)
	case '}':
		if r.e > 0 {
			// It closes a bracket opened since the innermost ${
			// (with none open, e is d).
			b := r
			b.d--
			b.e--
			b.en = max(b.en-1, 0)
			s.put(shCode, &b)
		}
		if r.tpl > 0 && r.en == 0 {
			// It closes the ${, unless every reading has a bracket
			// open since.
			s.closeTpl(r)
		}
	case '\'':
		s.put(shSq, &r)
	case '"':
		s.put(shDq, &r)
	case '`':
		s.put(shTpl, &r)
	case '/':
		s.put(shSlash, &r)
	case '\\':
		// In code goja reads a \ only as a name's \u escape: a reading
		// with another (a regular expression's \( read as code) isn't
		// goja's, and ends.
		if i+1 < len(src) && src[i+1] == 'u' {
			s.put(shCode, &r)
		}
	default:
		s.put(shCode, &r)
	}
}

func (s *shScan) regexp(r shReading, st int) {
	src, i, c, lt := s.src, s.i, s.c, s.lt
	if c == '[' {
		r.b = true
		if i > 0 && src[i-1] == '-' {
			r.k++
		}
	}
	switch st {
	case shRe:
		switch {
		case lt:
			// A regular expression can't run past it.
		case c == '\\':
			s.put(shReEsc, &r)
		case c == '[':
			s.put(shReCls, &r)
		case c == '(':
			r.c++
			r.m = max(r.m, r.c)
			s.put(shRe, &r)
		case c == ')':
			r.c = max(r.c-1, 0)
			s.put(shRe, &r)
		case c == '/':
			depth := s.depth(&r, i)
			if s.onClose != nil {
				s.onClose(i, depth)
			}
			if 2*r.d+1+depth > s.limit {
				s.failed = true
			}
			if i+1 < len(src) && shNoAfterRegexp(src, i+1) {
				// goja can't parse what follows: this reading isn't
				// goja's.
				break
			}
			r.c, r.m, r.k, r.b = 0, 0, 0, false
			r.re, r.div = false, true
			s.put(shCode, &r)
		default:
			s.put(shRe, &r)
		}
	case shReEsc:
		if !lt {
			s.put(shRe, &r)
		}
	case shReCls:
		switch c {
		case '\n', '\r':
			// goja's lexer ends a class's literal here without an
			// error: an empty pattern, and code goes on past the line
			// break.
			r.c, r.m, r.k, r.b = 0, 0, 0, false
			r.re, r.div = true, true
			s.put(shCode, &r)
		case '\\':
			s.put(shReClsEsc, &r)
		case ']':
			s.put(shRe, &r)
		default:
			// U+2028 and U+2029 may stand in a class.
			s.put(shReCls, &r)
		}
	case shReClsEsc:
		if c == '\r' {
			s.put(shReClsEscCR, &r)
		} else {
			s.put(shReCls, &r) // an escaped LF goes on to the next line
		}
	}
}

// read moves r, a reading in state st, over the byte.
func (s *shScan) read(st int, r shReading) {
	c, lt := s.c, s.lt
	switch st {
	case shCode:
		s.code(r)
	case shSlash:
		switch c {
		case '/':
			s.put(shLine, &r)
		case '*':
			s.put(shBlock, &r)
		default:
			re := r.re
			if r.div {
				dv := r
				dv.re, dv.div = true, false // the / is an operator
				s.code(dv)
			}
			if re {
				r.c, r.m, r.k, r.b = 0, 0, 0, false
				r.s0, r.many = int64(s.i-1), false
				s.regexp(r, shRe)
			}
		}
	case shSq, shDq:
		q := byte('\'')
		if st == shDq {
			q = '"'
		}
		switch c {
		case q:
			r.re, r.div = false, true
			s.put(shCode, &r)
		case '\\':
			s.put(st+1, &r)
		case '\n', '\r':
		default:
			s.put(st, &r)
		}
	case shSqEsc, shDqEsc:
		if c == '\r' {
			s.put(st+1, &r)
		} else {
			s.put(st-1, &r)
		}
	case shSqEscCR, shDqEscCR:
		str := st - 2
		q := byte('\'')
		if str == shDq {
			q = '"'
		}
		switch c {
		case '\n':
			s.put(str, &r)
		case q:
			r.re, r.div = false, true
			s.put(shCode, &r)
		case '\\':
			s.put(str+1, &r)
		case '\r':
		default:
			s.put(str, &r)
		}
	case shTpl:
		switch c {
		case '`':
			r.re, r.div = false, true
			s.put(shCode, &r)
		case '\\':
			s.put(shTplEsc, &r)
		case '$':
			s.put(shTplDollar, &r)
		default:
			s.put(shTpl, &r)
		}
	case shTplEsc:
		s.put(shTpl, &r)
	case shTplDollar:
		switch c {
		case '{':
			// A ${: keep the count of brackets open since the ${
			// around it, and count from none.
			if 1 <= r.tpl && r.tpl <= shTK {
				r.sv[r.tpl-1], r.svn[r.tpl-1] = r.e, r.en
			}
			r.tpl++
			r.e, r.en = -1, -1
			r.re, r.div = true, false
			s.open(r)
		case '`':
			r.re, r.div = false, true
			s.put(shCode, &r)
		case '\\':
			s.put(shTplEsc, &r)
		case '$':
			s.put(shTplDollar, &r)
		default:
			s.put(shTpl, &r)
		}
	case shLine:
		if lt {
			r.re = true
			s.put(shCode, &r)
		} else {
			s.put(shLine, &r)
		}
	case shBlock, shBlockStar:
		if lt {
			r.re = true
		}
		switch {
		case c == '*':
			s.put(shBlockStar, &r)
		case c == '/' && st == shBlockStar:
			s.put(shCode, &r)
		default:
			s.put(shBlock, &r)
		}
	case shReClsEscCR:
		if c == '\n' {
			s.put(shReCls, &r)
		} else {
			s.regexp(r, shReCls)
		}
	default:
		s.regexp(r, st)
	}
}

// shReading is what jsShadowNest keeps of the readings in one state:
// the most brackets open (d), template ${ open (tpl), brackets open
// since the innermost ${ (e; with none open, d) and the least of
// those of the readings merged (en), and what e and en were in each ${
// around it (sv and svn, by its tpl); in a regular expression's body,
// groups open (c) and the most at once (m), the "-[" read (k), and
// whether a [ was (b); and, in code, whether a / may start a regular
// expression (re, see shReAfter) or be a division (div, shDivAfter).
type shReading struct {
	d, tpl, e, en, c, m, k int64
	sv, svn                [shTK]int64
	b, re, div             bool
	// In a regular expression's body, the offset of its opening / (s0)
	// and whether readings merged in it opened theirs at different
	// ones (many).
	s0   int64
	many bool
}

func (r *shReading) merge(o *shReading) {
	r.d = max(r.d, o.d)
	r.tpl = max(r.tpl, o.tpl)
	r.e = max(r.e, o.e)
	r.en = min(r.en, o.en)
	for k := range r.sv {
		r.sv[k] = max(r.sv[k], o.sv[k])
		r.svn[k] = min(r.svn[k], o.svn[k])
	}
	r.c = max(r.c, o.c)
	r.m = max(r.m, o.m)
	r.k = max(r.k, o.k)
	r.b = r.b || o.b
	r.re = r.re || o.re
	r.div = r.div || o.div
	r.many = r.many || o.many || r.s0 != o.s0
}

// jsShadowNest's lexical states.
const (
	shCode       = iota
	shSlash      // a / in code: a comment, a division or a regular expression
	shSq         // in a '' string
	shSqEsc      // just after its \
	shSqEscCR    // just after its \ and a CR, where an LF may follow
	shDq         // the same for ""
	shDqEsc      //
	shDqEscCR    //
	shTpl        // in a template's text
	shTplEsc     // just after its \
	shTplDollar  // just after its $
	shLine       // in a // comment
	shBlock      // in a /* comment
	shBlockStar  // just after its *
	shRe         // in a regular expression's body
	shReEsc      // just after its \
	shReCls      // in a class in it
	shReClsEsc   // just after the class's \
	shReClsEscCR // just after it and a CR
	shN
)

// shPending are the states a byte leaves whatever it is.
const shPending = 1<<shSlash | 1<<shSqEsc | 1<<shSqEscCR | 1<<shDqEsc | 1<<shDqEscCR |
	1<<shTplEsc | 1<<shTplDollar | 1<<shBlockStar | 1<<shReEsc | 1<<shReClsEsc | 1<<shReClsEscCR

// shPlain are the bytes that change no state but those in shPending.
var shPlain = func() (p [256]bool) {
	for c := range p {
		p[c] = true
	}
	for _, c := range []byte("/*\\'\"`${}()[]\n\r\xE2") {
		p[c] = false
	}
	return p
}()

// shNoAfterRegexp reports whether the byte at j can't come right after a
// regular expression literal's closing / in a program goja parses: a
// digit, a quote, or a \ that doesn't start a \u escape. goja's lexer
// reads flags only from a name right after the /; a number, a string or
// a \ there is a token no rule lets follow an expression on the same
// line, and a parse error.
func shNoAfterRegexp(src string, j int) bool {
	switch c := src[j]; {
	case '0' <= c && c <= '9', c == '"', c == '\'':
		return true
	case c == '\\':
		return j+1 >= len(src) || src[j+1] != 'u'
	}
	return false
}

// shBlank reports whether c is a space or tab that goja's lexer skips
// between tokens without ending a line. Any other byte, including those
// of a multi-byte space, is not.
func shBlank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\v' || c == '\f'
}

// shReAfter reports whether a / may start a regular expression when,
// in goja's reading, the code byte at j is the last before it but for
// shBlank bytes. It is false only where goja's parser has just read a
// whole operand, so reads a / as a division:
//   - after ], which ends an array literal or a member access;
//   - after a name or number that ends at j and isn't a word a regular
//     expression may follow (shReWords): a name is the longest run of
//     ASCII name bytes, as goja's lexer reads it, and no \ escape, }
//     or non-ASCII byte comes right before it (then it may be longer,
//     or a keyword spelled with escapes); a number, which may run into
//     a keyword (1nin), counts if a shReWords word ends it.
//
// Quotes and template ends are handled where a string or template
// ends, and a line terminator (where ASI may start a statement) makes
// it true, as does every other byte.
func shReAfter(src string, j int) bool {
	c := src[j]
	if c == ']' {
		return false
	}
	if !shNameByte(c) {
		return true
	}
	if j+1 < len(src) && shNameByte(src[j+1]) {
		return true // not the run's end; the next byte decides
	}
	k := j
	for k > 0 && shNameByte(src[k-1]) {
		k--
	}
	if k > 0 && (src[k-1] == '\\' || src[k-1] == '}' || src[k-1] >= 0x80) {
		return true
	}
	word := src[k : j+1]
	if '0' <= word[0] && word[0] <= '9' {
		for w := range shReWords {
			if strings.HasSuffix(word, w) {
				return true
			}
		}
		return false
	}
	return shReWords[word]
}

func shNameByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_' || c == '$'
}

// shReWords are the words after which goja's parser may expect an
// operand, so read a / as a regular expression: its keywords but this,
// super, null, true and false, and the names it reads as keywords in
// some places. More words only cost a fork.
var shReWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`break case catch class const continue
		debugger default delete do else enum export extends finally for
		function if import in instanceof new return switch throw try typeof
		var void while with yield await let static async of get set as from
		implements interface package private protected public target meta`) {
		m[w] = true
	}
	return m
}()

// shDivAfter reports whether a / may be a division when, in goja's
// reading, the code byte at j is the last before it but for shBlank
// bytes and line terminators. It is false only after a punctuator that
// leaves goja's parser expecting an operand, where no division can
// stand: ( [ { , ; : ? = ! ~ & | ^ < > * %, and a + or - that doesn't
// follow another (a++ / 2 is a division). Quotes, template ends and
// regular expression ends are handled where they end.
func shDivAfter(src string, j int) bool {
	switch c := src[j]; c {
	case '(', '[', '{', ',', ';', ':', '?', '=', '!', '~', '&', '|', '^', '<', '>', '*', '%':
		return false
	case '+', '-':
		return j > 0 && src[j-1] == c
	}
	return true
}
