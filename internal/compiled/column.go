package compiled

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/pattern"
)

// The column check: gottp's match variable function column("HDR") (ADR
// 0007, #836). A captured value must sit under header cell HDR of its
// header line, or the template line doesn't match the input line, as
// when a condition such as contains fails.
//
// The header line of a value is the nearest line above the value's line,
// within the scope the value's group reads (the whole input for a
// top-level group, the parent record's lines for a nested group), that
// holds every header of some column-using template line of the group
// (CompiledPattern.ColumnHeaders, a header set) as whole words:
// case-sensitive, set apart by the start or end of the line or a space.
// When that line doesn't hold the value's own template line's set, the
// value fails: a later table of the group replaces an earlier one's header
// for every template line of the group, so a row of the later table is not
// read against the earlier header. A header that occurs more than once in
// the header line makes it ambiguous.
//
// Positions are characters (runes) after expanding tabs to 8-column
// stops, in both lines. A header line's cells are the spans of the
// headers the template line names and of every other word of the line
// (a run of characters other than spaces outside those spans). A value
// passes when it overlaps its header's cell by at least one position and
// no other cell at all, not even by as much (ADR 0007, amended
// 2026-12-12). An empty capture passes.
//
// A line that holds no set but holds a header of the group exactly where
// the group's header line has it (the same display columns) and one more
// word of the header line where that line has it, ends the header line's
// scope (#840): it is the header of another table that shares columns
// with the first one, and the values on it and below it fail until the
// next header line. It never looks at cell text other than the header
// line's own words (partialHeader).
//
// It fails when there is no header line in scope, when the header line
// lacks the template line's set or is ambiguous for it, when the value's
// line is itself a header line of any set of the group or a line ending
// its scope (a header is not a row), when the value spans lines and when a
// column() call has no valid header text.

// colSpan is a span of display columns [start, end).
type colSpan struct{ start, end int }

func (s colSpan) overlap(t colSpan) int {
	lo, hi := max(s.start, t.start), min(s.end, t.end)
	if hi > lo {
		return hi - lo
	}
	return 0
}

// headerCells is one header line read for one header set.
type headerCells struct {
	ambiguous bool
	// named is the cell of each header of the set.
	named map[string]colSpan
	// others are the cells of the line's other words.
	others []colSpan
}

// pass reports whether a value spanning v sits under header hdr.
func (h *headerCells) pass(hdr string, v colSpan) bool {
	if h == nil || h.ambiguous {
		return false
	}
	cell, ok := h.named[hdr]
	if !ok {
		return false
	}
	if v.overlap(cell) < 1 {
		return false
	}
	for name, c := range h.named {
		if name != hdr && v.overlap(c) > 0 {
			return false
		}
	}
	for _, c := range h.others {
		if v.overlap(c) > 0 {
			return false
		}
	}
	return true
}

// expandTabs returns line with each tab expanded to the next 8-column
// stop, counting characters.
func expandTabs(line string) string {
	if !strings.Contains(line, "\t") {
		return line
	}
	var b strings.Builder
	b.Grow(len(line) + 8)
	col := 0
	for _, r := range line {
		if r == '\t' {
			n := 8 - col%8
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteRune(r)
		col++
	}
	return b.String()
}

// displayCol returns the display column of byte offset off of line:
// characters before it, tabs expanded to 8-column stops.
func displayCol(line string, off int) int {
	col := 0
	for i, r := range line {
		if i >= off {
			break
		}
		if r == '\t' {
			col += 8 - col%8
		} else {
			col++
		}
	}
	return col
}

// readHeaderLine reads line as a header line of headers: nil when it
// doesn't hold each of them as a whole word.
func readHeaderLine(line string, headers []string) *headerCells {
	if !strings.Contains(line, "\t") {
		// Fast path: a line without a tab holds a header only if it
		// holds its text.
		for _, h := range headers {
			if !strings.Contains(line, h) {
				return nil
			}
		}
	}
	exp := expandTabs(line)
	cells := &headerCells{named: make(map[string]colSpan, len(headers))}
	// covered marks the byte offsets of exp inside a named cell.
	var covered []colSpan // byte spans of exp
	for _, h := range headers {
		found := 0
		for from := 0; from <= len(exp)-len(h); {
			i := strings.Index(exp[from:], h)
			if i < 0 {
				break
			}
			i += from
			end := i + len(h)
			if (i == 0 || exp[i-1] == ' ') && (end == len(exp) || exp[end] == ' ') {
				found++
				if found == 1 {
					start := utf8.RuneCountInString(exp[:i])
					cells.named[h] = colSpan{start, start + utf8.RuneCountInString(h)}
					covered = append(covered, colSpan{i, end})
				}
			}
			_, size := utf8.DecodeRuneInString(exp[i:])
			from = i + size
		}
		if found == 0 {
			return nil
		}
		if found > 1 {
			cells.ambiguous = true
		}
	}
	if cells.ambiguous {
		return cells
	}
	inNamed := func(i int) bool {
		for _, c := range covered {
			if c.start <= i && i < c.end {
				return true
			}
		}
		return false
	}
	col, wordStart := 0, -1
	for i, r := range exp {
		if r == ' ' || inNamed(i) {
			if wordStart >= 0 {
				cells.others = append(cells.others, colSpan{wordStart, col})
				wordStart = -1
			}
		} else if wordStart < 0 {
			wordStart = col
		}
		col++
	}
	if wordStart >= 0 {
		cells.others = append(cells.others, colSpan{wordStart, col})
	}
	return cells
}

// headerWord is a word of a header line, at its display columns: a header
// of the group (named) or another word of the line.
type headerWord struct {
	span  colSpan
	text  string
	named bool
}

// headerWords returns the words of header line line, which readings (one
// per header set of the group, nil for a set the line lacks) read. The
// headers of a reading that is ambiguous are not named words.
func headerWords(line string, readings []*headerCells) []headerWord {
	var words []headerWord
	seen := map[colSpan]bool{}
	for _, c := range readings {
		if c == nil || c.ambiguous {
			continue
		}
		for name, s := range c.named {
			if !seen[s] {
				seen[s] = true
				words = append(words, headerWord{s, name, true})
			}
		}
	}
	named := len(words)
	if named == 0 {
		return nil
	}
	sort.Slice(words, func(i, j int) bool { return words[i].span.start < words[j].span.start })
	rs := []rune(expandTabs(line))
	inNamed := func(s colSpan) bool {
		for _, w := range words[:named] {
			if w.span.overlap(s) > 0 {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(rs); {
		if rs[i] == ' ' {
			i++
			continue
		}
		j := i
		for j < len(rs) && rs[j] != ' ' {
			j++
		}
		if s := (colSpan{i, j}); !inNamed(s) {
			words = append(words, headerWord{s, string(rs[i:j]), false})
		}
		i = j
	}
	return words
}

// partialHeader reports whether line, which holds no header set of the
// group, holds a header of the group and one more word of the group's
// header line (words, headerWords) each as a whole word at that word's own
// display columns: the header line of another table sharing those columns
// (#840).
func partialHeader(line string, words []headerWord) bool {
	if len(words) < 2 {
		return false
	}
	// Fast path: most lines hold no header's text.
	hit := false
	for _, w := range words {
		if w.named && strings.Contains(line, w.text) {
			hit = true
			break
		}
	}
	if !hit {
		return false
	}
	rs := []rune(expandTabs(line))
	named, all := 0, 0
	for _, w := range words {
		s, e := w.span.start, w.span.end
		if e > len(rs) || string(rs[s:e]) != w.text ||
			(s > 0 && rs[s-1] != ' ') || (e < len(rs) && rs[e] != ' ') {
			continue
		}
		all++
		if w.named {
			named++
		}
	}
	return named > 0 && all > 1
}

// columnIndex is one input's header lines for one header set: built once
// per input, in one pass over its lines.
type columnIndex struct {
	// nearest[i] is the nearest header line above line i, or -1.
	nearest []int32
	// cells holds the header lines, by line index.
	cells map[int]*headerCells
}

// columnIndex returns in's header index for headers, building it on first
// use.
func (in *inputLines) columnIndex(headers []string) *columnIndex {
	key := headerKey(headers)
	if idx := in.colIdx[key]; idx != nil {
		return idx
	}
	idx := &columnIndex{nearest: make([]int32, len(in.lines)), cells: map[int]*headerCells{}}
	last := int32(-1)
	for i, line := range in.lines {
		idx.nearest[i] = last
		if c := readHeaderLine(strings.TrimRight(line, "\r"), headers); c != nil {
			idx.cells[i] = c
			last = int32(i)
		}
	}
	if in.colIdx == nil {
		in.colIdx = map[string]*columnIndex{}
	}
	in.colIdx[key] = idx
	return idx
}

// columnMatch is what the column check of one match needs: the match's
// submatch indices (relative to base, an input offset) and a way to find
// a value's line and its header line.
type columnMatch struct {
	loc  []int
	base int
	// locate returns the line holding input offset off: its start
	// offset, its text (without a trailing \r), whether it is itself a
	// header line, and its header line's cells (nil when none in scope).
	locate func(off int) (lineStart int, line string, isHeader bool, hdr *headerCells)
	// failed is set when a value failed its column check: the match's
	// result is then nil for the check (colRejected).
	failed bool
}

// colRejected reports whether a match whose values came out as result was
// rejected by its column check (#840): a start line so rejected doesn't
// take a group's first record from a start line whose check passes
// (assembler.chooseStart).
func (cm *columnMatch) colRejected(result map[string]interface{}) bool {
	return result == nil && cm != nil && cm.failed
}

// pass reports whether variable v, whose capture is submatch group gi,
// passes its column() calls. A wholeMatch line has no capture to place.
func (cm *columnMatch) pass(v *pattern.MatchVariable, gi int, wholeMatch bool) bool {
	if cm == nil {
		return false
	}
	if !cm.check(v, gi, wholeMatch) {
		cm.failed = true
		return false
	}
	return true
}

func (cm *columnMatch) check(v *pattern.MatchVariable, gi int, wholeMatch bool) bool {
	if v.ColumnBad || wholeMatch {
		return false
	}
	if 2*gi+1 >= len(cm.loc) || cm.loc[2*gi] < 0 || cm.loc[2*gi] == cm.loc[2*gi+1] {
		return true // nothing captured: no position
	}
	s, e := cm.base+cm.loc[2*gi], cm.base+cm.loc[2*gi+1]
	lineStart, line, isHeader, hdr := cm.locate(s)
	if isHeader || hdr == nil || e > lineStart+len(line) {
		return false
	}
	span := colSpan{displayCol(line, s-lineStart), displayCol(line, e-lineStart)}
	for _, h := range v.Columns {
		if !hdr.pass(h, span) {
			return false
		}
	}
	return true
}

// groupColumns is one input's header lines for every header set of one
// group's template lines.
type groupColumns struct {
	keys []string
	idxs []*columnIndex
	// ends holds, in order, the lines that end the scope of the group's
	// header line above them (partialHeader); nil when none does.
	ends []int
}

// endBefore returns the last line of gc.ends above line li, or -1, and
// whether li is itself one.
func (gc *groupColumns) endBefore(li int) (int, bool) {
	k := sort.SearchInts(gc.ends, li)
	at := k < len(gc.ends) && gc.ends[k] == li
	if k == 0 {
		return -1, at
	}
	return gc.ends[k-1], at
}

func headerKey(headers []string) string { return strings.Join(headers, "\x00") }

// groupHeaderSets returns the distinct non-empty header sets of patterns,
// in order. An empty set (a line whose column() calls are all bad) names
// no header and makes no header line.
func groupHeaderSets(patterns []*pattern.CompiledPattern) [][]string {
	var sets [][]string
	seen := map[string]bool{}
	for _, p := range patterns {
		if len(p.ColumnHeaders) == 0 {
			continue
		}
		if k := headerKey(p.ColumnHeaders); !seen[k] {
			seen[k] = true
			sets = append(sets, p.ColumnHeaders)
		}
	}
	return sets
}

// groupColumns returns in's header indexes for group's header sets,
// building them on first use.
func (in *inputLines) groupColumns(group *compiler.CompiledGroup) *groupColumns {
	if gc := in.colGroups[group]; gc != nil {
		return gc
	}
	gc := &groupColumns{}
	for _, s := range groupHeaderSets(group.Patterns) {
		gc.keys = append(gc.keys, headerKey(s))
		gc.idxs = append(gc.idxs, in.columnIndex(s))
	}
	if len(gc.idxs) > 0 {
		// One pass for the lines ending a header line's scope: each line
		// below a header line is read against that header line's words.
		var words []headerWord
		readings := make([]*headerCells, len(gc.idxs))
		for i, line := range in.lines {
			full := false
			for k, idx := range gc.idxs {
				readings[k] = idx.cells[i]
				full = full || readings[k] != nil
			}
			line = strings.TrimRight(line, "\r")
			if full {
				words = headerWords(line, readings)
			} else if words != nil && partialHeader(line, words) {
				gc.ends = append(gc.ends, i)
			}
		}
	}
	if in.colGroups == nil {
		in.colGroups = map[*compiler.CompiledGroup]*groupColumns{}
	}
	in.colGroups[group] = gc
	return gc
}

// lineColumnMatch is the columnMatch of a match of a template line with
// header set headers in group, on the input's lines, in a scope whose
// first line is the one holding input offset scope(off) for a value at off
// (nil scope: the whole input).
func lineColumnMatch(in *inputLines, group *compiler.CompiledGroup, headers []string, loc []int, base int, scope func(off int) int) *columnMatch {
	gc := in.groupColumns(group)
	own := in.columnIndex(headers)
	return &columnMatch{loc: loc, base: base, locate: func(off int) (int, string, bool, *headerCells) {
		li := sort.SearchInts(in.offsets[:len(in.lines)], off+1) - 1
		if li < 0 {
			li = 0
		}
		line := strings.TrimRight(in.lines[li], "\r")
		_, isHeader := own.cells[li]
		h := int(own.nearest[li])
		// The group's header line: the nearest line above holding any of
		// its sets.
		for _, idx := range gc.idxs {
			if _, ok := idx.cells[li]; ok {
				isHeader = true
			}
			h = max(h, int(idx.nearest[li]))
		}
		end, isEnd := gc.endBefore(li)
		isHeader = isHeader || isEnd
		if h < 0 || end > h {
			// No header line, or its scope ended above (#840).
			return in.offsets[li], line, isHeader, nil
		}
		if scope != nil {
			if first := sort.SearchInts(in.offsets[:len(in.lines)], scope(off)); h < first {
				return in.offsets[li], line, isHeader, nil
			}
		}
		// nil when the group's header line lacks this set.
		return in.offsets[li], line, isHeader, own.cells[h]
	}}
}

// columnTracker follows the group's header line as a stream reads the
// input line by line (parseGroupStream): a top-level group's scope is the
// whole input.
type columnTracker struct {
	sets [][]string
	// last holds the group's header line read for each set (nil for a
	// set it lacks).
	last []*headerCells
	// here holds, for the current line, whether it is a header line of
	// each set.
	here []*headerCells
	// words are the group's header line's words (headerWords); end is
	// whether the current line ends its scope (partialHeader).
	words []headerWord
	end   bool
}

func newColumnTracker(patterns []*pattern.CompiledPattern) *columnTracker {
	t := &columnTracker{}
	for _, p := range patterns {
		if p.ColumnHeaders != nil && t.set(p.ColumnHeaders) < 0 {
			t.sets = append(t.sets, p.ColumnHeaders)
		}
	}
	if len(t.sets) == 0 {
		return nil
	}
	t.last = make([]*headerCells, len(t.sets))
	t.here = make([]*headerCells, len(t.sets))
	return t
}

func (t *columnTracker) set(headers []string) int {
	key := headerKey(headers)
	for i, s := range t.sets {
		if headerKey(s) == key {
			return i
		}
	}
	return -1
}

// read reads the current line, before its matches. An empty set (only bad
// column() calls) makes no header line.
func (t *columnTracker) read(line string) {
	full := false
	for i, s := range t.sets {
		t.here[i] = nil
		if len(s) > 0 {
			t.here[i] = readHeaderLine(line, s)
		}
		full = full || t.here[i] != nil
	}
	t.end = false
	if full {
		t.words = headerWords(line, t.here)
	} else if t.words != nil {
		t.end = partialHeader(line, t.words)
	}
}

// header reports whether the current line is a header line of any set or
// ends the group's header line's scope.
func (t *columnTracker) header() bool {
	if t.end {
		return true
	}
	for _, c := range t.here {
		if c != nil {
			return true
		}
	}
	return false
}

// next moves past the current line, after its matches: a header line of
// any set becomes the group's header line; a line ending its scope leaves
// the group without one.
func (t *columnTracker) next() {
	if t.header() {
		copy(t.last, t.here)
	}
}

// match is the columnMatch of a match of the current line, which starts at
// input offset lineStart.
func (t *columnTracker) match(headers []string, line string, lineStart int, loc []int) *columnMatch {
	i := t.set(headers)
	return &columnMatch{loc: loc, base: lineStart, locate: func(int) (int, string, bool, *headerCells) {
		return lineStart, line, t.header(), t.last[i]
	}}
}
