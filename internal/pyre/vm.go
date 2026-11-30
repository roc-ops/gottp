package pyre

import (
	"regexp"
	"regexp/syntax"
	"sync"
	"unicode/utf8"
)

// The VM is a Pike VM, after Go's regexp/exec.go, that runs a regex where
// Go's regexp can't match as Python's re does:
//
//   - \b and \B outside (?a) use Python's Unicode word characters (Go's
//     are ASCII), and neither matches in an empty string, as in Python
//     3.12 (#215).
//   - $ outside MULTILINE mode also matches before a final newline.
//   - A search can start at any position, with the text before it as
//     context, and can refuse an empty match there: what re.sub and
//     re.finditer do after an empty match (Python 3.7+), which keeps an
//     empty match right after a non-empty one (#216).
//
// It finds the leftmost match, preferring alternatives in order, as Go's
// regexp (leftmost-first) and Python's backtracking engine both do. Go's
// regexp is much faster, so pyre uses the VM only where they differ.

// Assertion bits: Go's syntax.EmptyOp bits, and the markers' (outVM).
const (
	condASCIIWord = 1 << (8 + iota)
	condASCIINonWord
	condPyDollar
)

type vmInst struct {
	op   syntax.InstOp
	out  uint32
	arg  uint32
	cond uint32 // the assertion of an InstEmptyWidth
	inst *syntax.Inst
}

// vmProg is a compiled VM program.
type vmProg struct {
	insts     []vmInst
	start     uint32
	ncap      int
	startText bool // the regex starts with \A
	words     bool // the regex has \b or \B
	// first are the instructions that can take a match's first rune.
	first []*vmInst
	re    *regexp.Regexp
	pool  sync.Pool
}

// compileVM compiles the outVM translation expr; re is the Go regexp of the
// pattern, for SubexpIndex.
func compileVM(expr string, re *regexp.Regexp) (*vmProg, error) {
	parsed, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return nil, err
	}
	prog, err := syntax.Compile(parsed.Simplify())
	if err != nil {
		return nil, err
	}
	p := &vmProg{start: uint32(prog.Start), ncap: prog.NumCap, re: re,
		startText: prog.StartCond()&syntax.EmptyBeginText != 0}
	if p.ncap < 2 {
		p.ncap = 2
	}
	p.insts = make([]vmInst, len(prog.Inst))
	for i := range prog.Inst {
		in := &prog.Inst[i]
		v := vmInst{op: in.Op, out: in.Out, arg: in.Arg, inst: in}
		switch in.Op {
		case syntax.InstEmptyWidth:
			v.cond = in.Arg
			if syntax.EmptyOp(in.Arg)&(syntax.EmptyWordBoundary|syntax.EmptyNoWordBoundary) != 0 {
				p.words = true
			}
		case syntax.InstRune1:
			switch in.Rune[0] {
			case markerDollar:
				v.op, v.cond = syntax.InstEmptyWidth, condPyDollar
			case markerASCIIWord:
				v.op, v.cond, p.words = syntax.InstEmptyWidth, condASCIIWord, true
			case markerASCIINonWord:
				v.op, v.cond, p.words = syntax.InstEmptyWidth, condASCIINonWord, true
			}
		}
		p.insts[i] = v
	}
	seen := make([]bool, len(p.insts))
	var walk func(pc uint32)
	walk = func(pc uint32) {
		if seen[pc] {
			return
		}
		seen[pc] = true
		in := &p.insts[pc]
		switch in.op {
		case syntax.InstAlt, syntax.InstAltMatch:
			walk(in.out)
			walk(in.arg)
		case syntax.InstEmptyWidth, syntax.InstNop, syntax.InstCapture:
			walk(in.out)
		case syntax.InstRune, syntax.InstRune1, syntax.InstRuneAny, syntax.InstRuneAnyNotNL:
			p.first = append(p.first, in)
		}
	}
	walk(p.start)
	return p, nil
}

// canStart reports whether a non-empty match can start with r (-1: none).
func (p *vmProg) canStart(r rune) bool {
	if r < 0 {
		return false
	}
	for _, in := range p.first {
		switch in.op {
		case syntax.InstRune:
			if in.inst.MatchRune(r) {
				return true
			}
		case syntax.InstRune1:
			if r == in.inst.Rune[0] {
				return true
			}
		case syntax.InstRuneAny:
			return true
		case syntax.InstRuneAnyNotNL:
			if r != '\n' {
				return true
			}
		}
	}
	return false
}

type vmThread struct {
	pc  uint32
	cap []int
}

type vmEntry struct {
	pc uint32
	t  *vmThread
}

type vmQueue struct {
	sparse []uint32
	dense  []vmEntry
}

type vmMachine struct {
	p        *vmProg
	q0, q1   vmQueue
	pool     []*vmThread
	matched  bool
	matchcap []int
	s        string
	// noEmptyAt is the position where an empty match is refused, or -1.
	noEmptyAt int
}

func (p *vmProg) get(s string) *vmMachine {
	m, _ := p.pool.Get().(*vmMachine)
	if m == nil {
		n := len(p.insts)
		m = &vmMachine{p: p,
			q0:       vmQueue{sparse: make([]uint32, n), dense: make([]vmEntry, 0, n)},
			q1:       vmQueue{sparse: make([]uint32, n), dense: make([]vmEntry, 0, n)},
			matchcap: make([]int, p.ncap)}
	}
	m.s = s
	return m
}

func (p *vmProg) put(m *vmMachine) {
	m.s = ""
	p.pool.Put(m)
}

func (m *vmMachine) alloc(pc uint32) *vmThread {
	var t *vmThread
	if n := len(m.pool); n > 0 {
		t = m.pool[n-1]
		m.pool = m.pool[:n-1]
	} else {
		t = &vmThread{cap: make([]int, m.p.ncap)}
	}
	t.pc = pc
	return t
}

func isWordASCII(r rune) bool {
	return r == '_' || (r >= '0' && r <= '9') || isASCIILetter(r)
}

func isWordPy(r rune) bool {
	if r < utf8.RuneSelf {
		return r >= 0 && isWordASCII(r)
	}
	return isWord(r)
}

// cond returns the assertions that hold at position i of m.s, between
// the runes r1 and r2 (-1 at the ends).
func (m *vmMachine) cond(i int, r1, r2 rune) uint32 {
	var c uint32
	if r1 < 0 {
		c |= uint32(syntax.EmptyBeginText | syntax.EmptyBeginLine)
	} else if r1 == '\n' {
		c |= uint32(syntax.EmptyBeginLine)
	}
	if r2 < 0 {
		c |= uint32(syntax.EmptyEndText | syntax.EmptyEndLine)
	} else if r2 == '\n' {
		c |= uint32(syntax.EmptyEndLine)
	}
	s := m.s
	if i == len(s) || (i == len(s)-1 && r2 == '\n') {
		c |= condPyDollar
	}
	if m.p.words && len(s) > 0 { // Python's \b and \B never match in an empty string
		if isWordPy(r1) != isWordPy(r2) {
			c |= uint32(syntax.EmptyWordBoundary)
		} else {
			c |= uint32(syntax.EmptyNoWordBoundary)
		}
		if isWordASCII(r1) != isWordASCII(r2) {
			c |= condASCIIWord
		} else {
			c |= condASCIINonWord
		}
	}
	return c
}

func (m *vmMachine) add(q *vmQueue, pc uint32, pos int, cap []int, cond uint32, t *vmThread) *vmThread {
again:
	if pc == 0 {
		return t
	}
	if j := q.sparse[pc]; j < uint32(len(q.dense)) && q.dense[j].pc == pc {
		return t
	}
	j := len(q.dense)
	q.dense = q.dense[:j+1]
	d := &q.dense[j]
	d.t = nil
	d.pc = pc
	q.sparse[pc] = uint32(j)
	in := &m.p.insts[pc]
	switch in.op {
	case syntax.InstFail:
	case syntax.InstAlt, syntax.InstAltMatch:
		t = m.add(q, in.out, pos, cap, cond, t)
		pc = in.arg
		goto again
	case syntax.InstEmptyWidth:
		if in.cond&^cond == 0 {
			pc = in.out
			goto again
		}
	case syntax.InstNop:
		pc = in.out
		goto again
	case syntax.InstCapture:
		if int(in.arg) < len(cap) {
			old := cap[in.arg]
			cap[in.arg] = pos
			m.add(q, in.out, pos, cap, cond, nil)
			cap[in.arg] = old
		} else {
			pc = in.out
			goto again
		}
	default: // InstMatch and the rune instructions
		if t == nil {
			t = m.alloc(pc)
		} else {
			t.pc = pc
		}
		if &t.cap[0] != &cap[0] {
			copy(t.cap, cap)
		}
		d.t = t
		t = nil
	}
	return t
}

func (m *vmMachine) step(runq, nextq *vmQueue, pos, nextPos int, c rune, nextCond uint32) {
	for j := 0; j < len(runq.dense); j++ {
		d := &runq.dense[j]
		t := d.t
		if t == nil {
			continue
		}
		in := &m.p.insts[t.pc]
		add := false
		switch in.op {
		case syntax.InstMatch:
			if pos == m.noEmptyAt && t.cap[0] == pos {
				break // the empty match re.sub refuses here
			}
			t.cap[1] = pos
			copy(m.matchcap, t.cap)
			// Leftmost-first: drop the threads after this one.
			for _, d := range runq.dense[j+1:] {
				if d.t != nil {
					m.pool = append(m.pool, d.t)
				}
			}
			runq.dense = runq.dense[:0]
			m.matched = true
		case syntax.InstRune:
			add = in.inst.MatchRune(c)
		case syntax.InstRune1:
			add = c == in.inst.Rune[0]
		case syntax.InstRuneAny:
			add = true
		case syntax.InstRuneAnyNotNL:
			add = c != '\n'
		}
		if add {
			t = m.add(nextq, in.out, nextPos, t.cap, nextCond, t)
		}
		if t != nil {
			m.pool = append(m.pool, t)
		}
	}
	runq.dense = runq.dense[:0]
}

func (m *vmMachine) clear(q *vmQueue) {
	for _, d := range q.dense {
		if d.t != nil {
			m.pool = append(m.pool, d.t)
		}
	}
	q.dense = q.dense[:0]
}

// search finds the first match in m.s at or after pos (with anchored, at
// pos only), refusing an empty match at pos with noEmpty, and returns its
// submatch indexes or nil.
func (m *vmMachine) search(pos int, noEmpty, anchored bool) []int {
	s := m.s
	start := pos
	m.matched = false
	m.noEmptyAt = -1
	if noEmpty {
		m.noEmptyAt = pos
	}
	for i := range m.matchcap {
		m.matchcap[i] = -1
	}
	runq, nextq := &m.q0, &m.q1
	prev := rune(-1)
	if pos > 0 {
		prev, _ = utf8.DecodeLastRuneInString(s[:pos])
	}
	r, width := rune(-1), 0
	if pos < len(s) {
		r, width = utf8.DecodeRuneInString(s[pos:])
	}
	cond := m.cond(pos, prev, r)
	for {
		if len(runq.dense) == 0 {
			if m.matched || (m.p.startText && pos != 0) || (anchored && pos != start) {
				break
			}
		}
		if !m.matched && (pos == 0 || !m.p.startText) && (!anchored || pos == start) {
			m.matchcap[0] = pos
			m.add(runq, m.p.start, pos, m.matchcap, cond, nil)
		}
		r2, width2 := rune(-1), 0
		if pos+width < len(s) {
			r2, width2 = utf8.DecodeRuneInString(s[pos+width:])
		}
		next := cond
		if width > 0 {
			next = m.cond(pos+width, r, r2)
		}
		m.step(runq, nextq, pos, pos+width, r, next)
		if width == 0 {
			break
		}
		pos += width
		r, width = r2, width2
		cond = next
		runq, nextq = nextq, runq
	}
	m.clear(nextq)
	m.clear(runq)
	if !m.matched {
		return nil
	}
	return append([]int(nil), m.matchcap...)
}

// FindStringSubmatchIndex is regexp.Regexp.FindStringSubmatchIndex.
func (p *vmProg) FindStringSubmatchIndex(s string) []int {
	m := p.get(s)
	defer p.put(m)
	return m.search(0, false, false)
}

// FindStringSubmatch is regexp.Regexp.FindStringSubmatch.
func (p *vmProg) FindStringSubmatch(s string) []string {
	return submatches(s, p.FindStringSubmatchIndex(s))
}

// MatchString is regexp.Regexp.MatchString.
func (p *vmProg) MatchString(s string) bool { return p.FindStringSubmatchIndex(s) != nil }

// FindAllStringSubmatchIndex is Python's re.finditer: after an empty match
// the next search refuses an empty match at the same position, so an empty
// match right after a non-empty one is kept (Go's regexp skips it).
func (p *vmProg) FindAllStringSubmatchIndex(s string, n int) [][]int {
	if n == 0 {
		return nil
	}
	m := p.get(s)
	defer p.put(m)
	return m.findAll(nil, 0, false, n)
}

// findAll appends to out the matches re.finditer finds from pos (refusing
// an empty match there with noEmpty), up to n in all (n < 0: all).
func (m *vmMachine) findAll(out [][]int, pos int, noEmpty bool, n int) [][]int {
	for (n < 0 || len(out) < n) && pos <= len(m.s) {
		loc := m.search(pos, noEmpty, false)
		if loc == nil {
			break
		}
		out = append(out, loc)
		noEmpty = loc[0] == loc[1]
		pos = loc[1]
	}
	return out
}

// findAllWith is FindAllStringSubmatchIndex from Go's matches all, which
// were found where the VM would find them (no \b next to a non-ASCII word
// character, no $ before a final newline). Go's and Python's matches
// differ only around an empty match, which re.finditer also allows right
// after a non-empty match (Go skips it), and after which it searches again
// at the same position for a non-empty match (Go moves on one character).
// So the VM is asked only there, with searches anchored at the position,
// and runs on alone only if Python finds such a non-empty match.
func (p *vmProg) findAllWith(s string, all [][]int, n int) [][]int {
	if n == 0 {
		return nil
	}
	m := p.get(s)
	defer p.put(m)
	out := make([][]int, 0, len(all))
	full := func() bool { return n >= 0 && len(out) >= n }
	// afterEmpty handles Python's search at q after an empty match there:
	// a non-empty match at q, which Go never looks for, ends the shortcut.
	afterEmpty := func(q int) bool {
		if q >= len(s) {
			return false
		}
		if r, _ := utf8.DecodeRuneInString(s[q:]); !p.canStart(r) {
			return false
		}
		if loc := m.search(q, true, true); loc != nil {
			out = m.findAll(append(out, loc), loc[1], false, n)
			return true
		}
		return false
	}
	for i, g := range all {
		out = append(out, g)
		if full() {
			return out
		}
		if g[0] == g[1] {
			if afterEmpty(g[0]) {
				return out
			}
			continue
		}
		e := g[1]
		if i+1 < len(all) && all[i+1][0] == e {
			continue // Go's search at e found this non-empty match too
		}
		// Go's search at e found an empty match there (and skipped it),
		// or a match further on.
		if loc := m.search(e, false, true); loc != nil {
			out = append(out, loc)
			if loc[0] != loc[1] {
				// Not what Go found: let the VM go on.
				return m.findAll(out, loc[1], false, n)
			}
			if full() || afterEmpty(e) {
				return out
			}
		}
	}
	return out
}

// SubexpIndex is regexp.Regexp.SubexpIndex.
func (p *vmProg) SubexpIndex(name string) int { return p.re.SubexpIndex(name) }

// NumSubexp is regexp.Regexp.NumSubexp.
func (p *vmProg) NumSubexp() int { return p.re.NumSubexp() }

func submatches(s string, loc []int) []string {
	if loc == nil {
		return nil
	}
	out := make([]string, len(loc)/2)
	for i := range out {
		if loc[2*i] >= 0 {
			out[i] = s[loc[2*i]:loc[2*i+1]]
		}
	}
	return out
}

// nullable reports whether the regex re can match an empty string, taking
// every assertion as one that may hold.
func nullable(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpNoMatch, syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return false
	case syntax.OpLiteral:
		return len(re.Rune) == 0
	case syntax.OpCapture, syntax.OpPlus:
		return nullable(re.Sub[0])
	case syntax.OpStar, syntax.OpQuest:
		return true
	case syntax.OpRepeat:
		return re.Min == 0 || nullable(re.Sub[0])
	case syntax.OpConcat:
		for _, s := range re.Sub {
			if !nullable(s) {
				return false
			}
		}
		return true
	case syntax.OpAlternate:
		for _, s := range re.Sub {
			if nullable(s) {
				return true
			}
		}
		return false
	}
	return true // OpEmptyMatch and the assertions
}

// emptyFirstLoop reports whether re has a repetition (of more than one
// iteration) whose body can match empty and, at some choice in it, tries
// an empty match before a non-empty one: an alternative that can match
// empty before another one, or a lazy ??, *? or {0,n}?. Python's re ends
// the repetition at an iteration that matched empty, where Go's RE2 goes on
// to the next choice, so the two find other matches (#337). A body whose
// preferred choice is the non-empty one, such as (\d*\.?)+, finds the same
// matches; only the capture of a last empty iteration differs.
func emptyFirstLoop(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpStar, syntax.OpPlus, syntax.OpRepeat:
		if (re.Op != syntax.OpRepeat || re.Max < 0 || re.Max > 1) && nullable(re.Sub[0]) && prefersEmpty(re.Sub[0]) {
			return true
		}
	}
	for _, sub := range re.Sub {
		if emptyFirstLoop(sub) {
			return true
		}
	}
	return false
}

// emptyLoopCaptures returns the capture groups of re that can match empty
// inside a greedy repetition without a maximum (*, +, {n,}) whose body can
// match empty, or nil. Python's re runs one more iteration of such a
// repetition once the text is used up, which matches empty and sets those
// groups to an empty capture at the match's end: (a|)+ on "a" gives group
// 1 "", (\d*\.?)+ on "1.2" gives "". Go's regexp never runs that
// iteration and keeps the capture of the one before ("a", "2"), so the
// matches are the same but these captures differ (#337). A group that
// can't match empty, such as (a) in (?:(a)|)+, keeps its last capture in
// both. A bounded repetition ((a|){1,3}), which Go runs as optional
// copies of its body, and a lazy one ((a?)+?, (a|)*?b) capture what
// Python's do: TestEmptyLoopCaptureReplacement checks them against
// Python's results.
func emptyLoopCaptures(re *syntax.Regexp) map[int]bool {
	var caps map[int]bool
	var walk func(re *syntax.Regexp, inLoop bool)
	walk = func(re *syntax.Regexp, inLoop bool) {
		switch re.Op {
		case syntax.OpStar, syntax.OpPlus, syntax.OpRepeat:
			if re.Flags&syntax.NonGreedy == 0 && (re.Op != syntax.OpRepeat || re.Max < 0) && nullable(re.Sub[0]) {
				inLoop = true
			}
		case syntax.OpCapture:
			if inLoop && nullable(re.Sub[0]) {
				if caps == nil {
					caps = make(map[int]bool)
				}
				caps[re.Cap] = true
			}
		}
		for _, sub := range re.Sub {
			walk(sub, inLoop)
		}
	}
	walk(re, false)
	return caps
}

// prefersEmpty reports whether re has a choice that tries an empty match
// before a non-empty one (emptyFirstLoop).
func prefersEmpty(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpAlternate:
		for _, sub := range re.Sub[:len(re.Sub)-1] {
			if nullable(sub) {
				return true
			}
		}
		// Only an alternative that can match empty can end an iteration
		// empty; a lazy quantifier or empty-first choice inside one that
		// can't (x.*?y, or the (?:|c) RE2 factors out of ab|abc) can't.
		for _, sub := range re.Sub {
			if nullable(sub) && prefersEmpty(sub) {
				return true
			}
		}
		return false
	case syntax.OpQuest, syntax.OpStar:
		if re.Flags&syntax.NonGreedy != 0 {
			return true
		}
	case syntax.OpRepeat:
		if re.Min == 0 && re.Flags&syntax.NonGreedy != 0 {
			return true
		}
	}
	for _, sub := range re.Sub {
		if prefersEmpty(sub) {
			return true
		}
	}
	return false
}
