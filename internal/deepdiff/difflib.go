package deepdiff

import (
	"fmt"
	"sort"
	"strings"
)

// sequenceMatcher is Python's difflib.SequenceMatcher (CPython 3.12) for
// sequences of keys, with isjunk=None. Two elements match when their keys
// are equal: the caller maps elements that Python's == and hash() make
// equal (1, 1.0 and True) to one key.
type sequenceMatcher struct {
	a, b    []string
	b2j     map[string][]int
	popular map[string]bool
	blocks  [][3]int
	opcodes []opcode
}

type opcode struct {
	tag            string
	i1, i2, j1, j2 int
}

func newSequenceMatcher(a, b []string, autojunk bool) *sequenceMatcher {
	m := &sequenceMatcher{a: a, b: b, b2j: make(map[string][]int), popular: make(map[string]bool)}
	for i, elt := range b {
		m.b2j[elt] = append(m.b2j[elt], i)
	}
	// isjunk is None, so there is no junk; autojunk drops popular elements.
	n := len(b)
	if autojunk && n >= 200 {
		ntest := n/100 + 1
		for elt, idxs := range m.b2j {
			if len(idxs) > ntest {
				m.popular[elt] = true
			}
		}
		for elt := range m.popular {
			delete(m.b2j, elt)
		}
	}
	return m
}

func (m *sequenceMatcher) findLongestMatch(alo, ahi, blo, bhi int) (int, int, int) {
	a, b := m.a, m.b
	besti, bestj, bestsize := alo, blo, 0
	j2len := map[int]int{}
	for i := alo; i < ahi; i++ {
		newj2len := map[int]int{}
		for _, j := range m.b2j[a[i]] {
			if j < blo {
				continue
			}
			if j >= bhi {
				break
			}
			k := j2len[j-1] + 1
			newj2len[j] = k
			if k > bestsize {
				besti, bestj, bestsize = i-k+1, j-k+1, k
			}
		}
		j2len = newj2len
	}
	// bjunk is empty (isjunk is None), so these extend the match with
	// equal popular elements only.
	for besti > alo && bestj > blo && a[besti-1] == b[bestj-1] {
		besti, bestj, bestsize = besti-1, bestj-1, bestsize+1
	}
	for besti+bestsize < ahi && bestj+bestsize < bhi && a[besti+bestsize] == b[bestj+bestsize] {
		bestsize++
	}
	return besti, bestj, bestsize
}

func (m *sequenceMatcher) matchingBlocks() [][3]int {
	if m.blocks != nil {
		return m.blocks
	}
	la, lb := len(m.a), len(m.b)
	queue := [][4]int{{0, la, 0, lb}}
	var blocks [][3]int
	for len(queue) > 0 {
		q := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		alo, ahi, blo, bhi := q[0], q[1], q[2], q[3]
		i, j, k := m.findLongestMatch(alo, ahi, blo, bhi)
		if k > 0 {
			blocks = append(blocks, [3]int{i, j, k})
			if alo < i && blo < j {
				queue = append(queue, [4]int{alo, i, blo, j})
			}
			if i+k < ahi && j+k < bhi {
				queue = append(queue, [4]int{i + k, ahi, j + k, bhi})
			}
		}
	}
	sort.Slice(blocks, func(x, y int) bool {
		if blocks[x][0] != blocks[y][0] {
			return blocks[x][0] < blocks[y][0]
		}
		if blocks[x][1] != blocks[y][1] {
			return blocks[x][1] < blocks[y][1]
		}
		return blocks[x][2] < blocks[y][2]
	})
	i1, j1, k1 := 0, 0, 0
	var nonAdjacent [][3]int
	for _, blk := range blocks {
		i2, j2, k2 := blk[0], blk[1], blk[2]
		if i1+k1 == i2 && j1+k1 == j2 {
			k1 += k2
		} else {
			if k1 > 0 {
				nonAdjacent = append(nonAdjacent, [3]int{i1, j1, k1})
			}
			i1, j1, k1 = i2, j2, k2
		}
	}
	if k1 > 0 {
		nonAdjacent = append(nonAdjacent, [3]int{i1, j1, k1})
	}
	nonAdjacent = append(nonAdjacent, [3]int{la, lb, 0})
	m.blocks = nonAdjacent
	return m.blocks
}

func (m *sequenceMatcher) getOpcodes() []opcode {
	if m.opcodes != nil {
		return m.opcodes
	}
	i, j := 0, 0
	answer := []opcode{}
	for _, blk := range m.matchingBlocks() {
		ai, bj, size := blk[0], blk[1], blk[2]
		tag := ""
		switch {
		case i < ai && j < bj:
			tag = "replace"
		case i < ai:
			tag = "delete"
		case j < bj:
			tag = "insert"
		}
		if tag != "" {
			answer = append(answer, opcode{tag, i, ai, j, bj})
		}
		i, j = ai+size, bj+size
		if size > 0 {
			answer = append(answer, opcode{"equal", ai, i, bj, j})
		}
	}
	m.opcodes = answer
	return answer
}

func (m *sequenceMatcher) groupedOpcodes(n int) [][]opcode {
	codes := append([]opcode(nil), m.getOpcodes()...)
	if len(codes) == 0 {
		codes = []opcode{{"equal", 0, 1, 0, 1}}
	}
	if codes[0].tag == "equal" {
		c := codes[0]
		codes[0] = opcode{c.tag, max(c.i1, c.i2-n), c.i2, max(c.j1, c.j2-n), c.j2}
	}
	if last := len(codes) - 1; codes[last].tag == "equal" {
		c := codes[last]
		codes[last] = opcode{c.tag, c.i1, min(c.i2, c.i1+n), c.j1, min(c.j2, c.j1+n)}
	}
	nn := n + n
	var groups [][]opcode
	var group []opcode
	for _, c := range codes {
		i1, j1 := c.i1, c.j1
		if c.tag == "equal" && c.i2-c.i1 > nn {
			group = append(group, opcode{c.tag, i1, min(c.i2, i1+n), j1, min(c.j2, j1+n)})
			groups = append(groups, group)
			group = nil
			i1, j1 = max(i1, c.i2-n), max(j1, c.j2-n)
		}
		group = append(group, opcode{c.tag, i1, c.i2, j1, c.j2})
	}
	if len(group) > 0 && !(len(group) == 1 && group[0].tag == "equal") {
		groups = append(groups, group)
	}
	return groups
}

// unifiedDiff is difflib.unified_diff(a, b, lineterm="") with empty file
// names and dates.
func unifiedDiff(a, b []string) []string {
	var out []string
	started := false
	for _, group := range newSequenceMatcher(a, b, true).groupedOpcodes(3) {
		if !started {
			started = true
			out = append(out, "--- ", "+++ ")
		}
		first, last := group[0], group[len(group)-1]
		out = append(out, fmt.Sprintf("@@ -%s +%s @@", formatRangeUnified(first.i1, last.i2), formatRangeUnified(first.j1, last.j2)))
		for _, c := range group {
			if c.tag == "equal" {
				for _, line := range a[c.i1:c.i2] {
					out = append(out, " "+line)
				}
				continue
			}
			if c.tag == "replace" || c.tag == "delete" {
				for _, line := range a[c.i1:c.i2] {
					out = append(out, "-"+line)
				}
			}
			if c.tag == "replace" || c.tag == "insert" {
				for _, line := range b[c.j1:c.j2] {
					out = append(out, "+"+line)
				}
			}
		}
	}
	return out
}

func formatRangeUnified(start, stop int) string {
	beginning := start + 1
	length := stop - start
	if length == 1 {
		return fmt.Sprintf("%d", beginning)
	}
	if length == 0 {
		beginning--
	}
	return fmt.Sprintf("%d,%d", beginning, length)
}

// splitLines is Python's str.splitlines().
func splitLines(s string) []string {
	var lines []string
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch r {
		case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			lines = append(lines, b.String())
			b.Reset()
			if r == '\r' && i+1 < len(rs) && rs[i+1] == '\n' {
				i++
			}
		default:
			b.WriteRune(r)
		}
	}
	if b.Len() > 0 {
		lines = append(lines, b.String())
	}
	return lines
}
