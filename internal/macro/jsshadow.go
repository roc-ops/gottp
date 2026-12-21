package macro

import (
	"math"
	"math/bits"
	"strings"
)

// jsShadowNest counts how deeply goja recurses on src, without trusting
// a lexer: its count is at least what goja's parser and compiler nest at
// every byte of a program goja's parser accepts, however goja splits
// that program into tokens (PR #997 rounds 11 and 12). That covers
// brackets, a template's ${, a regular expression literal's groups and
// subtracted classes, and every chain goja's parser and compiler recurse
// on without one: if, else, label and loop chains, arrow, unary,
// ternary and assignment chains, member and call chains, and binary
// operator chains. It returns the byte at which that count first passes
// JSSourceNest, or -1. onClose, when it isn't nil, gets the offset of
// each regular expression literal's last byte and its depth, once for
// each reading that closes one there (a test takes the deepest).
//
// A lexer decides, at each /, whether goja reads a regular expression
// or a division, and at each }, whether it closes a block or a
// template's ${; where it decides wrong, it can read code as text or
// text as code, and so miss what goja nests. This pass doesn't decide
// where the bytes alone can't: it runs every way of reading src at
// once. It reads each byte as goja's lexer does in each lexical state
// (code, a string, a template's text, a comment, a regular expression's
// body, a class in it, an escape), and where the next state depends on
// what goja's parser expects, it goes on in each that may be goja's:
//   - a / in code is a division unless the code byte before it (but
//     for spaces) leaves goja's parser expecting an operand
//     (shDivAfter), and a regular expression unless that byte ends a
//     whole operand on the same line (shReAfter);
//   - a } in code closes a bracket if one may be open since the
//     innermost ${, and closes the ${ if one may be open and no
//     bracket need be.
//
// A #! at byte 0 starts a comment, as goja's lexer reads it at the very
// start of any source it parses, a string eval's included.
//
// Each reading carries a model of how tall goja's AST is (shLevel,
// shNode): per bracket level, the tokens since the last point where
// goja's parser must start a sibling (tok), the tallest bracket or
// regular expression closed since (maxOp), the most of those at a
// reset (best), and a floor no reset clears (ex, below). goja builds
// each node of a run of tokens from at least one of them and nests a
// bracket's contents under one, so no path of its AST is taller than
// the tokens and brackets counted on it; the count is checked against
// JSSourceNest at every token. A token is what goja's lexer reads as
// one: a run of punctuator bytes is split as its maximal munch does
// (shOpStart), so === counts once; ?. and => count twice, as goja's
// parser builds two nodes on each. A reset is taken only where goja's
// parser can't go on with the same expression (a , counts the tokens
// before it since the last reset, which hold its owner's, as each
// later item's start: shLevel's base; a ; or line break only before a
// token that must start a statement), so a reading never resets where
// goja nests.
//
// A reading ends where goja can't parse what follows, as goja's own
// reading of a program it parses never does:
//   - a ), ] or } that closes no bracket of its kind (each level keeps
//     the kinds of bracket it may be: shKParen and the rest), or a
//     } with no bracket or ${ open;
//   - right after a / read as a division, where goja's parser wants an
//     operand (opReq), a ), ] or }, a , ; : or ?, a . that starts no
//     number, or a keyword that starts no expression (shNoOperand);
//   - a \ in code that doesn't start a \u escape, an @, a # past a
//     source's #! that no name follows, a number, quote or \ right
//     after a regular expression's closing /.
//
// Where goja's lexer reads a regular expression's class past what the
// language allows, this pass reads it the same way: a line break in a
// class ends the literal with an empty pattern and code goes on, and
// the end of src closes it. A comment right after a regular
// expression's closing / doesn't end it: goja's parser reads the name
// after the comment as its flags.
//
// Readings in the same state are merged into one that keeps the most
// of each count (and, of the brackets open since the innermost ${, the
// least too) and either of each "may" (and, for the ${ bookkeeping,
// only readings with the same number of ${ open, up to shTK; past it,
// a ${'s close falls back to a count that is never less). A reading
// that wants an operand is kept apart in code (shCodeOp): merged, it
// would lose its end, and the other its resets. Two depth models
// merge from the innermost level down (shZipTop): level k below the
// innermost of one with level k below the innermost of the other,
// each count the most of the two, either's kinds, down to where the
// two share their levels or one has no more, below which the other's
// go on. This is what keeps a merged count from being reset away:
// from the merge on, both readings read the same bytes, so each push,
// pop and reset they make lands on the same level counted from the
// innermost, and on the merged reading's level there, which holds at
// least what each held: every later count of the merged reading,
// resets included, is at least what each reading's would be. goja's
// own reading never pops past its outermost level in a program it
// parses, so the levels a merged reading has that it lacks are only
// ever more. A merged level equal to one of the two it merges is that
// node itself, so readings that merge often keep sharing their levels.
// Past shZipSteps levels the merge keeps the deeper list, and what the
// other's remaining levels add to any count (their sums, shU: B) is
// kept two ways. The lowest merged level's ex gets what B passes the
// kept levels' own sum p below it: so every count at that level and
// above is at least B, and copies of one history the two lists both
// hold count once, not twice. Its fl gets B whole: a pop puts it under
// the ex of the level around, so each count below is at least B too,
// with what the merged levels above add (at least what the other's
// did). Resets keep both. Every step only adds to,
// takes from, or keeps a count, and a reading only ends where goja's
// can't be; so the merged reading never counts less than any reading
// merged into it, and never drops a turn one of them takes.
//
// So, for a program goja parses, goja's own reading is one of those
// this pass runs, and nothing goja nests there is above this pass's
// count. If no reading is left alive, goja's own isn't either, so goja
// can't parse src: shadowNest
// says so (dead) and jsSourceCheck refuses src loudly rather than go
// on uncounted. The states are finite, each byte moves each one once,
// and a reading's levels are a shared, immutable list: one pass, linear
// in len(src), with no recursion and bounded state per byte.
//
// It can count more than goja does, where a reading goja never makes
// is merged with goja's, and because a token may own no node; in real
// code that stays far under the limit (TestJSShadowNestBundle).
func jsShadowNest(src string, onClose func(at int, depth int64)) int {
	return shadowNest(src, onClose, int64(JSSourceNest)).at
}

// shadowNest runs jsShadowNest's pass over src, taking a literal's
// exact count where the bound passes exactFrom: JSSourceNest, or less
// in a test, to check the exact counts against goja's. It returns the
// pass's state at its end: at is jsShadowNest's result, and dead
// whether no reading of src went on past it.
func shadowNest(src string, onClose func(at int, depth int64), exactFrom int64) *shScan {
	s := &shScan{src: src, limit: int64(JSSourceNest), exactFrom: exactFrom, onClose: onClose}
	// goja's lexer reads #! at the very start of any source it parses
	// (a script, or a string eval or Function compiles) as the start of
	// a comment that runs to the end of the line.
	start := shCode
	if len(src) >= 2 && src[0] == '#' && src[1] == '!' {
		start = shLine
	}
	s.alive[0] = 1 << start
	s.buf[0][0][start] = shReading{re: true}
	s.at = s.run()
	return s
}

func (s *shScan) run() int {
	src := s.src
	n := len(src)
	for i := 0; i < n; i++ {
		if s.idle() && shPlain[src[i]] {
			// No lexical state changes on these bytes: skip to the
			// next byte that could change one, counting the tokens of
			// the readings in code. The last byte that isn't a space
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
			var re, div bool
			if j >= i0 {
				re, div = shReAfter(src, j), shDivAfter(src, j)
			}
			for t := range s.alive {
				if s.alive[t]&(1<<shCode) != 0 {
					r := &s.buf[s.p][t][shCode]
					for k := i0; k <= i; k++ {
						if !s.plain(r, k) {
							s.alive[t] &^= 1 << shCode
							break
						}
					}
					if j >= i0 {
						r.re, r.div, r.ends, r.noRe = re, div, !re, false
					}
				}
			}
			if s.failed {
				return i
			}
			if s.alive == [shTK + 2]uint32{} {
				s.dead = true
				return i
			}
			continue
		}
		s.step(i)
		if s.failed {
			return i
		}
		if s.alive == [shTK + 2]uint32{} {
			// No reading goes on: goja can't parse src (see
			// jsShadowNest), and this pass can't count what follows.
			s.dead = true
			return i
		}
	}
	if s.atEnd() {
		return n - 1
	}
	return -1
}

// atEnd ends the pass: it closes the regular expression literals that
// src ends inside a class of (goja's lexer reads the end of src as the
// class's close, a class's end and the end of src both being -1 to it,
// and compiles the bytes between the opening / and the last byte), and
// closes every bracket each reading still has open (fold). It reports
// whether a count passes the limit.
func (s *shScan) atEnd() bool {
	n := int64(len(s.src))
	for t := range s.alive {
		for a := s.alive[t]; a != 0; a &= a - 1 {
			st := bits.TrailingZeros32(a)
			r := s.buf[s.p][t][st]
			if st == shReCls || st == shReClsEsc || st == shReClsEscCR {
				depth := s.depth(&r, len(s.src)-1)
				if s.onClose != nil {
					s.onClose(int(n-1), depth)
				}
				s.closeRe(&r, depth)
			}
			v := 1 + r.fold()
			s.peak = max(s.peak, v)
			if v > s.limit {
				s.failed = true
			}
		}
	}
	return s.failed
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
	if r.p+r.lv.ex+r.lv.tok+1+depth <= s.exactFrom || r.many {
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
	// The pass's result (jsShadowNest's), whether it ended where no
	// reading went on, and the most any count reached.
	at   int
	dead bool
	peak int64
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
	if st == shCode && r.opReq {
		// Apart from the readings in code that don't want an operand:
		// merged, the reading would keep neither the one's end on a
		// token that is no operand nor the other's reset there.
		st = shCodeOp
	}
	t := int(min(r.tpl, shTK+1))
	if s.nalive[t]&(1<<st) == 0 {
		s.buf[1-s.p][t][st] = *r
		s.nalive[t] |= 1 << st
		return
	}
	s.buf[1-s.p][t][st].merge(r)
}

// open is code's (, [ or {, or a template's ${ (kind, which); ctl, that
// it may be the ( of an if, while, for or with.
func (s *shScan) open(r shReading, ctl bool, kind uint8) {
	r.d++
	r.e++
	r.en++
	s.push(&r, ctl, kind)
	s.put(shCode, &r)
}

// closeTpl is a } that closes the innermost ${: on in its template's
// text, with the count of brackets open since the ${ around it back.
func (s *shScan) closeTpl(r shReading) {
	r.d = max(r.d-1, 0)
	if _, ok := s.pop(&r, shKTpl); !ok {
		return
	}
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
	if r.opReq && (c == ')' || c == ']' || c == '}') {
		// Right after a division, goja's parser wants an operand.
		return
	}
	switch {
	case c == '/', shBlank(c):
	case s.lt:
		r.re = true
		if r.ends && r.pend == shPendNone {
			r.pend = shPendLine
		}
		s.put(shCode, &r)
		return
	default:
		r.re = shReAfter(src, i)
		r.div = shDivAfter(src, i)
		r.ends = !r.re
		r.noRe = false
	}
	switch c {
	case '(':
		s.resolve(&r, i)
		s.open(r, shCtlBefore(src, i), shKParen)
	case '[':
		s.resolve(&r, i)
		s.open(r, false, shKBrack)
	case '{':
		s.resolve(&r, i)
		s.open(r, false, shKBrace)
	case ')', ']':
		s.resolve(&r, i)
		r.d = max(r.d-1, 0)
		r.e = max(r.e-1, 0)
		r.en = max(r.en-1, 0)
		want := uint8(shKParen)
		if c == ']' {
			want = shKBrack
		}
		ctl, ok := s.pop(&r, want)
		if !ok {
			// It closes no bracket of its kind: goja's parser never
			// reads that.
			return
		}
		if c == ')' {
			// A line break after the ) of if (...) doesn't end the
			// statement: the statement it heads goes on. After any
			// other ), a / is a division, even past a line break or a
			// comment (a / goes on with the expression, so no ;
			// goes in before it).
			r.ends = !ctl
			r.noRe = !ctl
		}
		s.put(shCode, &r)
	case '}':
		s.resolve(&r, i)
		if r.e > 0 {
			// It closes a bracket opened since the innermost ${
			// (with none open, e is d).
			b := r
			b.d--
			b.e--
			b.en = max(b.en-1, 0)
			if _, ok := s.pop(&b, shKBrace); ok {
				// A name right after a } starts a statement, or a
				// class's next member (shCut).
				b.ends, b.pend = true, shPendLine
				s.put(shCode, &b)
			}
		}
		if r.tpl > 0 && r.en == 0 {
			// It closes the ${, unless every reading has a bracket
			// open since.
			s.closeTpl(r)
		}
	case '\'', '"', '`':
		s.resolve(&r, i)
		s.addTok(&r, 1)
		switch c {
		case '\'':
			s.put(shSq, &r)
		case '"':
			s.put(shDq, &r)
		default:
			s.put(shTpl, &r)
		}
	case '/':
		s.put(shSlash, &r)
	case '\\':
		// In code goja reads a \ only as a name's \u escape: a reading
		// with another (a regular expression's \( read as code) isn't
		// goja's, and ends.
		if i+1 < len(src) && src[i+1] == 'u' {
			s.resolve(&r, i)
			s.addTok(&r, 1)
			s.put(shCode, &r)
		}
	case '#':
		// Past the #! that starts a source, goja reads a # in code only
		// as a private name's start, so a name must follow it.
		if i+1 < len(src) && shPrivStart(src[i+1]) && s.plain(&r, i) {
			s.put(shCode, &r)
		}
	case '@':
		// goja reads no token from an @ in code.
	default:
		if s.plain(&r, i) {
			s.put(shCode, &r)
		}
	}
}

// shPrivStart reports whether goja's lexer may read c, after a # in
// code, as the start of a private name: an ASCII letter, $ or _, a // (a \u escape) or a byte of a character past ASCII.
func shPrivStart(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '$' || c == '_' || c == '\\' || c >= 0x80
}

// plain counts the byte at i, one that changes no lexical state, in
// the code that r reads: a , or ; ends a run of tokens (reset, or a
// reset that waits on the next token: pend; a , is a token after it,
// that of the node that holds both runs), and each name or number,
// and each punctuator, is a token. That is at least one count for each
// of goja's tokens: a name is the longest run of ASCII name bytes, as
// goja's lexer reads it, and a number with a letter in it (1in, maybe a
// number and a keyword) counts 2; a punctuator is what goja's lexer
// reads as one from where a run of punctuator bytes starts (shOpStart);
// past ASCII, each character counts. It reports whether r goes on: a
// reading where a division is followed by what can't start an operand
// (shNoOperand) isn't goja's.
func (s *shScan) plain(r *shReading, i int) bool {
	src := s.src
	c := src[i]
	if r.opReq && !shBlank(c) && shNoOperand(src, i) {
		return false
	}
	switch {
	case shBlank(c), 0x80 <= c && c < 0xC0:
	case c == ',':
		// What follows is a sibling of what came before, in a node that
		// owns the comma (a sequence, say), under whatever owns that node
		// (a label, an if, a return). Those owners are tokens before the
		// first comma since the last reset, so each item after it counts
		// from there (base): a bound that doesn't grow with the list.
		s.addTok(r, 1)
		b := r.lv.base
		if b == 0 {
			b = r.lv.tok
		}
		r.reset()
		r.pend = shPendNone
		s.addTok(r, b)
		r.lv.base = b
	case c == ';':
		r.pend = shPendSemi
	case shNameByte(c):
		if i > 0 && shNameByte(src[i-1]) {
			return true
		}
		s.resolve(r, i)
		k := int64(1)
		if c <= '9' {
			// A number may run into a keyword (1in): two of goja's
			// tokens.
			for j := i + 1; j < len(src) && shNameByte(src[j]); j++ {
				if src[j] > '9' {
					k = 2
					break
				}
			}
		}
		s.addTok(r, k)
	default:
		if shOpByte(c) && !shOpStart(src, i) {
			return true
		}
		s.resolve(r, i)
		s.addTok(r, 1)
	}
	return true
}

// shOpByte reports whether c may be a byte of a punctuator goja's
// lexer reads as more than one byte.
func shOpByte(c byte) bool {
	switch c {
	case '=', '!', '<', '>', '&', '|', '?', '+', '-', '*', '%', '^', '.':
		return true
	}
	return false
}

// shOpStart reports whether the punctuator byte at i starts one of
// goja's tokens: reading the run of shOpByte bytes that ends at i, from
// its start, a punctuator at a time as goja's lexer does (shOpLen). A
// byte that isn't a shOpByte before the run ends any token it is in
// (a name, a number, a quote, a bracket, a space, a comment's or a
// regular expression's /), so goja starts a token where the run does.
// Past shOpBack bytes back, it says the byte starts one: a count that
// is never less.
func shOpStart(src string, i int) bool {
	j := i
	for j > 0 && i-j < shOpBack && shOpByte(src[j-1]) {
		j--
	}
	if j > 0 && shOpByte(src[j-1]) {
		return true
	}
	for j < i {
		j += shOpLen(src, j)
	}
	return j == i
}

// shOpBack is how far back shOpStart looks for a run's start: the
// longest punctuator is 4 bytes (>>>=).
const shOpBack = 8

// shOpLen is how many bytes goja's lexer reads as one punctuator from
// i, where src[i] is a shOpByte, or 1 if it may read fewer (a count
// that is never less).
func shOpLen(src string, i int) int {
	at := func(k int) byte {
		if i+k < len(src) {
			return src[i+k]
		}
		return 0
	}
	c1, c2, c3 := at(1), at(2), at(3)
	switch src[i] {
	case '.':
		if c1 == '.' && c2 == '.' {
			return 3
		}
	case '+', '-':
		if c1 == '=' || c1 == src[i] {
			return 2
		}
	case '*':
		if c1 == '*' {
			if c2 == '=' {
				return 3
			}
			return 2
		}
		if c1 == '=' {
			return 2
		}
	case '%', '^':
		if c1 == '=' {
			return 2
		}
	case '<':
		if c1 == '<' {
			if c2 == '=' {
				return 3
			}
			return 2
		}
		if c1 == '=' {
			return 2
		}
	case '>':
		if c1 == '>' {
			if c2 == '>' {
				if c3 == '=' {
					return 4
				}
				return 3
			}
			if c2 == '=' {
				return 3
			}
			return 2
		}
		if c1 == '=' {
			return 2
		}
	case '=':
		if c1 == '>' {
			// => is one token, but goja's parser builds two nodes on
			// it (the arrow function and its body), so it counts as
			// two.
			return 1
		}
		if c1 == '=' {
			if c2 == '=' {
				return 3
			}
			return 2
		}
	case '!':
		if c1 == '=' {
			if c2 == '=' {
				return 3
			}
			return 2
		}
	case '&', '|':
		if c1 == src[i] {
			if c2 == '=' {
				return 3
			}
			return 2
		}
		if c1 == '=' {
			return 2
		}
	case '?':
		// ?. is one token, but goja's parser builds two nodes on it
		// (an Optional and the member access), so it counts as two: ?
		// and . each start one here.
		if c1 == '?' {
			if c2 == '=' {
				return 3
			}
			return 2
		}
	}
	return 1
}

// shNoOperand reports whether the token at i can't start an operand, so
// can't follow a division in a program goja parses: a , ; : ? or a .
// that doesn't start a number, or a name that is a keyword no
// expression starts with (shNoOperandWords).
func shNoOperand(src string, i int) bool {
	switch c := src[i]; c {
	case ',', ';', ':', '?':
		return true
	case '.':
		return i+1 >= len(src) || !('0' <= src[i+1] && src[i+1] <= '9')
	}
	if !shNameByte(src[i]) {
		return false
	}
	w, more := shWord(src, i)
	return !more && shNoOperandWords[w]
}

// shNoOperandWords are the keywords that start no expression: goja's
// parser can't read one where it wants an operand.
var shNoOperandWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`break case catch const continue debugger
		default do else export extends finally for if in instanceof return
		switch throw try var while with`) {
		m[w] = true
	}
	return m
}()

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
			s.closeRe(&r, depth)
			if i+1 < len(src) && shNoAfterRegexp(src, i+1) {
				// goja can't parse what follows: this reading isn't
				// goja's.
				break
			}
			r.c, r.m, r.k, r.b = 0, 0, 0, false
			// goja's lexer reads flags past a comment right after
			// the / (/a///c, a line break, then g): a name after it
			// may go on with the literal.
			r.re, r.div, r.ends = false, true, i+1 >= len(src) || src[i+1] != '/'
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
			if s.onClose != nil {
				s.onClose(int(r.s0)+1, 0)
			}
			s.closeRe(&r, 0)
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
	case shCode, shCodeOp:
		s.code(r)
	case shSlash:
		switch c {
		case '/':
			s.put(shLine, &r)
		case '*':
			s.put(shBlock, &r)
		default:
			// A division or a regular expression: a token either way.
			s.resolve(&r, s.i-1)
			re := r.re && !r.noRe
			if r.div {
				dv := r
				dv.re, dv.div, dv.ends, dv.noRe = true, false, false, false // the / is an operator
				s.addTok(&dv, 1)
				// What follows must start an operand (or be the = of /=).
				dv.opReq = true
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
			r.re, r.div, r.ends = false, true, true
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
			r.re, r.div, r.ends = false, true, true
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
			// The template's text is a node under it.
			r.re, r.div, r.ends = false, true, true
			s.addTok(&r, 1)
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
			s.open(r, false, shKTpl)
		case '`':
			// The template's text is a node under it.
			r.re, r.div, r.ends = false, true, true
			s.addTok(&r, 1)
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
			if r.ends && r.pend == shPendNone {
				r.pend = shPendLine
			}
			s.put(shCode, &r)
		} else {
			s.put(shLine, &r)
		}
	case shBlock, shBlockStar:
		if lt {
			// goja reads a comment that holds a line break as one.
			r.re = true
			if r.ends && r.pend == shPendNone {
				r.pend = shPendLine
			}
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
	// The AST height model (see shLevel): the innermost level's counts
	// (lv), the levels around it (up, dep of them), and their sums (p and
	// u, as in shNode); and, in code, a reset that waits on the next
	// token (pend), and whether the last token may end a statement
	// (ends: a line break after it may, shPendLine).
	lv   shLevel
	p, u int64
	up   *shNode
	dep  int64
	pend uint8
	ends bool
	// Whether r just read a / as a division, so goja's parser wants an
	// operand next (see plain).
	opReq bool
	// Whether r's last token is the ) of a bracket that isn't the ( of
	// an if, while, for or with: a / next is a division, never the start
	// of a regular expression.
	noRe bool
}

// shLevel is what jsShadowNest counts in one bracket of a reading (or
// in the source outside any): the tokens since the last reset (tok),
// the most a bracket closed since then or a regular expression literal
// read since then nests (maxOp), the most tok+maxOp was at a reset
// (best), the tokens up to and with the first comma since the last
// reset, if one was read (base, which each item after a comma counts
// from), and whether the bracket may be the ( of an if, while, for or
// with (ctl). goja's parser builds, from the tokens between two resets,
// nodes that each own at least one of them, and nests a bracket's
// contents in one of them; so no path of its AST through the bracket's
// tokens since a reset is taller than tok+maxOp, and none through the
// bracket taller than 1+max(best, tok+maxOp) under the bracket's token.
type shLevel struct {
	tok, maxOp, best, base int64
	ctl                    bool
	// What may have opened the level's bracket (shKParen and the rest;
	// none for the source's own level): a closer of another kind isn't
	// goja's.
	kind uint8
	// A floor under the level's count that no reset takes back (ex):
	// what a merge's levels past shZipSteps nest below it (shZipTop),
	// past what the levels kept below it already count. A pop keeps it
	// in the level around.
	ex int64
	// A floor that a pop puts under the count of the level around (fl):
	// all that a merge's levels past shZipSteps add to any count there
	// (shZipTop).
	fl int64
	// Whether the levels below are what a merge kept in place of
	// others it didn't zip (wild, shZipTop): a pop makes the level
	// around wild too, of every kind and maybe ctl, as the levels
	// dropped may have been.
	wild bool
}

// The kinds of a level's bracket.
const (
	shKParen = 1 << iota
	shKBrack
	shKBrace
	shKTpl
)

// shNode is a level a reading has a bracket open in: its counts when
// the bracket opened (lv), the node of the level around it (parent),
// and the sums over the levels below it, p of 1+tok and u of
// 1+tok+maxOp+best (tok counting the bracket). Nodes are never changed: readings that fork share
// theirs.
type shNode struct {
	lv     shLevel
	p, u   int64
	parent *shNode
}

// Pending resets.
const (
	shPendNone = iota
	// After a line break that follows a token that may end a statement,
	// or after a } in code: a reset if the next token is a name that
	// starts a statement (shStmtStart).
	shPendLine
	// After a ;: a reset unless the next token is else or while (an if
	// or do statement goes on past it) or starts with a \.
	shPendSemi
)

// push opens a bracket of kind in r; ctl, that it may be the ( of an
// if, while, for or with.
func (s *shScan) push(r *shReading, ctl bool, kind uint8) {
	// The bracket is a token of the level around it: the node that
	// holds what the bracket holds (a call, an array, a block) owns it.
	r.lv.tok++
	r.up = &shNode{lv: r.lv, p: r.p, u: r.u, parent: r.up}
	r.p += shP(&r.lv)
	r.u += shU(&r.lv)
	r.lv = shLevel{ctl: ctl, kind: kind}
	r.dep++
	s.check(r)
}

// shP and shU are what a level with a bracket open adds to the sums p
// and u of the levels above it (see shNode).
func shP(l *shLevel) int64 { return 1 + l.ex + l.tok }
func shU(l *shLevel) int64 { return 1 + l.ex + l.tok + l.maxOp + l.best }

// pop closes r's innermost bracket with a closer of kind want: in the
// level around it, what the bracket held nests under the bracket's
// token, and one node more (a statement or a comma's sequence, which
// owns no token counted), and the level's ex stays under it. It reports
// whether the bracket was ctl, and ok false if no bracket of that kind
// may be open: then r isn't goja's reading, which never closes a
// bracket it hasn't opened, or with a closer of another kind.
func (s *shScan) pop(r *shReading, want uint8) (ctl, ok bool) {
	n := r.up
	if n == nil || r.lv.kind&want == 0 {
		return false, false
	}
	ctl = r.lv.ctl
	h := 1 + max(r.lv.best, r.lv.tok+r.lv.maxOp)
	ex := max(r.lv.ex, r.lv.fl)
	wild := r.lv.wild
	r.lv, r.p, r.u, r.up = n.lv, n.p, n.u, n.parent
	if wild {
		r.lv.wild, r.lv.ctl = true, true
		r.lv.kind |= shKParen | shKBrack | shKBrace | shKTpl
	}
	r.dep--
	r.lv.maxOp = max(r.lv.maxOp, h)
	r.lv.ex = max(r.lv.ex, ex)
	s.check(r)
	return ctl, true
}

// addTok counts k tokens in r's innermost level.
func (s *shScan) addTok(r *shReading, k int64) {
	r.lv.tok += k
	s.check(r)
}

// closeRe counts a regular expression literal that nests depth: a
// token, and what goja's regular expression parser nests under it.
func (s *shScan) closeRe(r *shReading, depth int64) {
	r.lv.maxOp = max(r.lv.maxOp, 1+depth)
	s.addTok(r, 1)
}

// check fails the pass where r's count passes the limit: the brackets
// it has open and the tokens before each, what its innermost level
// holds, and the statement around it all (which owns no token counted).
func (s *shScan) check(r *shReading) {
	v := 1 + r.p + r.lv.ex + r.lv.tok + r.lv.maxOp
	s.peak = max(s.peak, v)
	if v > s.limit {
		s.failed = true
	}
}

// reset starts r's innermost level's count again: what goja's parser
// builds after it is a sibling of what it built before. It keeps the
// level's ex, which stands for levels below it.
func (r *shReading) reset() {
	r.lv.best = max(r.lv.best, r.lv.tok+r.lv.maxOp)
	r.lv.tok, r.lv.maxOp, r.lv.base = 0, 0, 0
}

// resolve settles r's pending reset at the token that starts at i.
func (s *shScan) resolve(r *shReading, i int) {
	switch r.pend {
	case shPendSemi:
		if !shSemiGoesOn(s.src, i) {
			r.reset()
		}
	case shPendLine:
		if shStmtStart(s.src, i) {
			r.reset()
		}
	}
	r.pend = shPendNone
	r.opReq = false
}

// fold closes the brackets r has open, at the end of src: how tall
// goja's AST may be through r's tokens.
func (r *shReading) fold() int64 {
	v := r.lv.ex + max(r.lv.best, r.lv.tok+r.lv.maxOp)
	for n := r.up; n != nil; n = n.parent {
		v = n.lv.ex + max(n.lv.best, n.lv.tok+max(n.lv.maxOp, 1+v))
	}
	return v
}

// shWord is the ASCII name run that starts at i, and whether a \ or a
// byte past ASCII follows it (then the name goes on, or is spelled
// with escapes).
func shWord(src string, i int) (string, bool) {
	j := i
	for j < len(src) && shNameByte(src[j]) {
		j++
	}
	return src[i:j], j < len(src) && (src[j] == '\\' || src[j] >= 0x80)
}

// shSemiGoesOn reports whether a statement may go on past a ; at the
// token at i: an else, a do statement's while, or a name that starts
// with a \ (that may spell either).
func shSemiGoesOn(src string, i int) bool {
	if src[i] == '\\' {
		return true
	}
	w, more := shWord(src, i)
	return more && w != "" || w == "else" || w == "while"
}

// shStmtStart reports whether the token at i, after a line break that
// follows a token that may end a statement (or after a } in code),
// surely starts a new statement or class member in goja's reading: a
// name, spelled in ASCII, that no rule lets continue the one before
// (shCut).
func shStmtStart(src string, i int) bool {
	c := src[i]
	if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '_' || c == '$') {
		return false
	}
	w, more := shWord(src, i)
	return !more && !shCut[w]
}

// shCut are the names that may continue a statement or expression past
// a line break or a }: else, a do statement's while, try's catch and
// finally, the operators in and instanceof, for-of's of, import's and
// export's from and as, and a class's extends.
var shCut = map[string]bool{
	"else": true, "while": true, "catch": true, "finally": true, "in": true,
	"instanceof": true, "of": true, "from": true, "as": true, "extends": true,
}

// shCtlBefore reports whether the ( at i may be the ( of an if, while,
// for (and for await) or with: the name before it is one of those, or
// may be (spelled with escapes, past ASCII, or behind a comment or a
// line break). A / before it that isn't the end of a */ is a division
// or ends a regular expression: an expression's ( follows it.
func shCtlBefore(src string, i int) bool {
	k := i - 1
	for k >= 0 && shBlank(src[k]) {
		k--
	}
	if k < 0 {
		return false
	}
	switch c := src[k]; {
	case c == '/':
		return k > 0 && src[k-1] == '*'
	case c == '\n', c == '\r', c >= 0x80:
		return true
	case !shNameByte(c):
		return false
	}
	j := k
	for j > 0 && shNameByte(src[j-1]) {
		j--
	}
	if j > 0 && (src[j-1] == '\\' || src[j-1] >= 0x80) {
		return true
	}
	switch src[j : k+1] {
	case "if", "while", "for", "with", "await":
		return true
	}
	return false
}

// shMaxLevel is a level that counts at least what a and b each do: the
// most of each count, either's kind, and a base only if both have one
// (a level that has read no comma since its reset counts its next
// comma's items from its tokens then, which are never below a base
// either level had).
func shMaxLevel(a, b shLevel) shLevel {
	l := shLevel{
		tok:   max(a.tok, b.tok),
		maxOp: max(a.maxOp, b.maxOp),
		best:  max(a.best, b.best),
		ex:    max(a.ex, b.ex),
		fl:    max(a.fl, b.fl),
		wild:  a.wild || b.wild,
		ctl:   a.ctl || b.ctl,
		kind:  a.kind | b.kind,
	}
	if a.base > 0 && b.base > 0 {
		l.base = max(a.base, b.base)
	}
	return l
}

// shZipTop merges the levels below two readings' innermost, a (ad of
// them) and b (bd), from the top: the levels as far below each
// innermost as each other merge (shMaxLevel), down to where the lists
// share a node or one ends, below which the other's go on. A merged
// level equal to a's or b's, over the same levels, is that node. Past
// shZipSteps levels it keeps the deeper list's, and puts the sum of the
// other's (shU, at least what they add to any count: B) into the
// lowest level merged: in its fl whole, and in its ex past the kept
// levels' own sum p (see the doc at jsShadowNest).
func shZipTop(a *shNode, ad int64, b *shNode, bd int64) *shNode {
	var asA, bsA [64]*shNode
	as, bs := asA[:0], bsA[:0]
	n := 0
	var ex, fl int64
	for a != b {
		if a == nil {
			a = b
			break
		}
		if b == nil {
			break
		}
		if n == shZipSteps {
			if ad < bd {
				a, b = b, a
			}
			fl = b.u + shU(&b.lv)
			ex = max(0, fl-(a.p+shP(&a.lv)))
			break
		}
		as, bs = append(as, a), append(bs, b)
		a, b = a.parent, b.parent
		n++
	}
	up := a
	for k := n - 1; k >= 0; k-- {
		lv := shMaxLevel(as[k].lv, bs[k].lv)
		if k == n-1 {
			lv.ex += ex
			if n == shZipSteps {
				lv.fl, lv.wild = max(lv.fl, fl), true
			}
		}
		switch {
		case lv == as[k].lv && up == as[k].parent:
			up = as[k]
		case lv == bs[k].lv && up == bs[k].parent:
			up = bs[k]
		default:
			up = shNewNode(lv, up)
		}
	}
	return up
}

// shNewNode is the node of a level lv with a bracket open, in the level
// of the node parent.
func shNewNode(lv shLevel, parent *shNode) *shNode {
	n := &shNode{lv: lv, parent: parent}
	if parent != nil {
		n.p = parent.p + shP(&parent.lv)
		n.u = parent.u + shU(&parent.lv)
	}
	return n
}

// setUp sets r's levels below its innermost to the list up, and their
// sums.
func (r *shReading) setUp(up *shNode) {
	r.up, r.p, r.u = up, 0, 0
	if up != nil {
		r.p = up.p + shP(&up.lv)
		r.u = up.u + shU(&up.lv)
	}
}

// shZipSteps bounds the levels shZipTop merges, so a merge costs at
// most a constant. Two lists apart that far are two readings that have
// read apart (in different states) all through those levels: real
// code that nests deep forks readings at most levels, and a bound near
// its depth would sum many floors. A variable so tests can make the
// merge go past it.
var shZipSteps = 1 << 14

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
	// The depth model: the levels merge from the innermost down
	// (shZipTop). From here both readings read the same bytes, so open,
	// close and reset the same levels counted from the innermost: the
	// merged reading's innermost level is reset where either's is, and
	// never below what both are. A level below goja's innermost is reset
	// only once goja's reading has closed every level above it, and the
	// merged reading has closed as many.
	if r.up != o.up {
		r.setUp(shZipTop(r.up, r.dep, o.up, o.dep))
		r.dep = max(r.dep, o.dep)
	}
	r.lv = shMaxLevel(r.lv, o.lv)
	r.pend = min(r.pend, o.pend)
	r.ends = r.ends && o.ends
	r.opReq = r.opReq && o.opReq
	r.noRe = r.noRe && o.noRe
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
	shCodeOp     // code, where goja's parser wants an operand (opReq)
	shN
)

// shPending are the states a byte leaves whatever it is.
const shPending = 1<<shSlash | 1<<shCodeOp | 1<<shSqEsc | 1<<shSqEscCR | 1<<shDqEsc | 1<<shDqEscCR |
	1<<shTplEsc | 1<<shTplDollar | 1<<shBlockStar | 1<<shReEsc | 1<<shReClsEsc | 1<<shReClsEscCR

// shPlain are the bytes that change no state but those in shPending.
var shPlain = func() (p [256]bool) {
	for c := range p {
		p[c] = true
	}
	for _, c := range []byte("/*\\'\"`${}()[]\n\r\xE2#@") {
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
