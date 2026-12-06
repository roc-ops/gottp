// Package udiff writes a unified diff of two texts, line by line, as
// "diff -u" does. It finds a shortest edit script with Myers' linear-space
// algorithm (divide and conquer on the middle snake), so memory grows with
// the lines, not with the edits.
package udiff

import (
	"fmt"
	"strings"
)

// maxWork bounds the search, in diagonal steps and line comparisons, so a
// diff of two huge, wholly different texts still ends in seconds. It is
// about 12 times what 20,000 lines with every third changed take (9×10^7,
// a quarter of a second). Past it, each region not yet searched is shown
// as one replaced block: still a correct diff, only not a minimal one, and
// Unified says so.
var maxWork = 1 << 30

type opKind byte

const (
	opEqual opKind = ' '
	opDel   opKind = '-'
	opIns   opKind = '+'
)

type op struct {
	kind opKind
	a, b int // 0-based line in a and b where the op is
}

// Unified returns the unified diff of a and b with context lines of
// context, headed "--- aName" and "+++ bName", or "" when they are equal.
// A text that doesn't end in a newline gets diff's
// "\ No newline at end of file" marker. minimal is false when the texts
// differ too much to search for a shortest edit script within the bound:
// the diff is then still correct, but may change more lines than it must.
func Unified(aName, bName, a, b string, context int) (diff string, minimal bool) {
	if a == b {
		return "", true
	}
	al, bl := lines(a), lines(b)
	ops, minimal := editScript(al, bl)
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", aName, bName)
	for _, h := range hunks(ops, context) {
		writeHunk(&sb, ops[h[0]:h[1]], al, bl)
	}
	return sb.String(), minimal
}

// lines splits s into lines, each keeping its newline; a last line without
// one is marked so it never equals a line with one.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	out := strings.SplitAfter(s, "\n")
	if out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// differ finds an edit script with Myers' linear-space algorithm. vf and vb
// are the forward and backward furthest-reaching x on each diagonal, reused
// by every middle-snake search.
type differ struct {
	a, b   []string
	vf, vb []int
	work   int
	capped bool
	ops    []op
}

// editScript returns the edit script turning a into b, deletions before
// insertions in each changed run, and whether it is a shortest one.
func editScript(a, b []string) ([]op, bool) {
	size := (len(a)+len(b)+1)/2 + 2
	d := &differ{a: a, b: b, vf: make([]int, 2*size+1), vb: make([]int, 2*size+1), work: maxWork}
	d.ops = make([]op, 0, max(len(a), len(b)))
	d.compare(0, len(a), 0, len(b))
	groupRuns(d.ops)
	return d.ops, !d.capped
}

// compare appends the edit script turning a[a0:a1] into b[b0:b1].
func (d *differ) compare(a0, a1, b0, b1 int) {
	for a0 < a1 && b0 < b1 && d.a[a0] == d.b[b0] {
		d.ops = append(d.ops, op{opEqual, a0, b0})
		a0++
		b0++
	}
	suf := 0
	for a1-suf > a0 && b1-suf > b0 && d.a[a1-1-suf] == d.b[b1-1-suf] {
		suf++
	}
	a1, b1 = a1-suf, b1-suf
	switch {
	case a0 == a1 || b0 == b1:
		d.replace(a0, a1, b0, b1)
	default:
		x, y, u, v, ok := d.middleSnake(a0, a1, b0, b1)
		if !ok {
			d.capped = true
			d.replace(a0, a1, b0, b1)
			break
		}
		d.compare(a0, x, b0, y)
		for ; x < u; x, y = x+1, y+1 {
			d.ops = append(d.ops, op{opEqual, x, y})
		}
		d.compare(u, a1, v, b1)
	}
	for i := 0; i < suf; i++ {
		d.ops = append(d.ops, op{opEqual, a1 + i, b1 + i})
	}
}

// replace appends a[a0:a1] deleted and b[b0:b1] inserted.
func (d *differ) replace(a0, a1, b0, b1 int) {
	for i := a0; i < a1; i++ {
		d.ops = append(d.ops, op{opDel, i, b0})
	}
	for j := b0; j < b1; j++ {
		d.ops = append(d.ops, op{opIns, a1, j})
	}
}

// middleSnake finds the middle snake of a shortest edit script turning
// a[a0:a1] into b[b0:b1], both non-empty and differing at both ends: the
// diagonal run from (x, y) to (u, v), in absolute lines, that a shortest
// path crosses halfway. It reports false past the work bound.
func (d *differ) middleSnake(a0, a1, b0, b1 int) (x, y, u, v int, ok bool) {
	n, m := a1-a0, b1-b0
	delta := n - m
	odd := delta&1 != 0
	maxD := (n + m + 1) / 2
	off := maxD + 1
	vf, vb := d.vf, d.vb
	vf[off+1], vb[off+1] = 0, 0
	for e := 0; e <= maxD; e++ {
		d.work -= 2*e + 2
		if d.work < 0 {
			return 0, 0, 0, 0, false
		}
		// Forward: x is how far along a the path on diagonal k reaches.
		for k := -e; k <= e; k += 2 {
			var px int
			if k == -e || (k != e && vf[off+k-1] < vf[off+k+1]) {
				px = vf[off+k+1]
			} else {
				px = vf[off+k-1] + 1
			}
			py := px - k
			sx, sy := px, py
			for px < n && py < m && d.a[a0+px] == d.b[b0+py] {
				px++
				py++
			}
			d.work -= px - sx
			vf[off+k] = px
			// Backward diagonal kr = delta - k, reached with e-1 edits.
			if kr := delta - k; odd && kr >= -(e-1) && kr <= e-1 && px+vb[off+kr] >= n {
				return a0 + sx, b0 + sy, a0 + px, b0 + py, true
			}
		}
		// Backward: x is how many lines from the end of a the path on
		// diagonal kr reaches.
		for kr := -e; kr <= e; kr += 2 {
			var px int
			if kr == -e || (kr != e && vb[off+kr-1] < vb[off+kr+1]) {
				px = vb[off+kr+1]
			} else {
				px = vb[off+kr-1] + 1
			}
			py := px - kr
			sx, sy := px, py
			for px < n && py < m && d.a[a1-1-px] == d.b[b1-1-py] {
				px++
				py++
			}
			d.work -= px - sx
			vb[off+kr] = px
			if k := delta - kr; !odd && k >= -e && k <= e && px+vf[off+k] >= n {
				return a1 - px, b1 - py, a1 - sx, b1 - sy, true
			}
		}
	}
	panic("udiff: no middle snake") // unreachable: a path has at most n+m edits
}

// groupRuns puts the deletions of each changed run before its insertions,
// as diff -u shows them. The script still turns a into b, and is as short.
func groupRuns(ops []op) {
	for i := 0; i < len(ops); {
		if ops[i].kind == opEqual {
			i++
			continue
		}
		j := i
		for j < len(ops) && ops[j].kind != opEqual {
			j++
		}
		var dels, inss []op
		for _, o := range ops[i:j] {
			if o.kind == opDel {
				dels = append(dels, o)
			} else {
				inss = append(inss, o)
			}
		}
		if len(dels) > 0 && len(inss) > 0 {
			aEnd, bStart := dels[len(dels)-1].a+1, inss[0].b
			k := i
			for _, o := range dels {
				o.b = bStart
				ops[k] = o
				k++
			}
			for _, o := range inss {
				o.a = aEnd
				ops[k] = o
				k++
			}
		}
		i = j
	}
}

// hunks returns [start, end) ranges of ops, each a change with up to
// context equal lines around it; changes closer than 2*context lines share
// a hunk.
func hunks(ops []op, context int) [][2]int {
	var out [][2]int
	for i := 0; i < len(ops); {
		if ops[i].kind == opEqual {
			i++
			continue
		}
		start := max(i-context, 0)
		end := i
		for end < len(ops) {
			if ops[end].kind != opEqual {
				end++
				continue
			}
			run := end
			for run < len(ops) && ops[run].kind == opEqual {
				run++
			}
			if run == len(ops) || run-end > 2*context {
				end = min(end+context, run)
				break
			}
			end = run
		}
		if len(out) > 0 && start < out[len(out)-1][1] {
			start = out[len(out)-1][1]
		}
		out = append(out, [2]int{start, end})
		i = end
	}
	return out
}

func writeHunk(sb *strings.Builder, ops []op, a, b []string) {
	var aStart, bStart, aLen, bLen int
	aStart, bStart = -1, -1
	for _, o := range ops {
		if o.kind != opIns {
			if aStart < 0 {
				aStart = o.a
			}
			aLen++
		}
		if o.kind != opDel {
			if bStart < 0 {
				bStart = o.b
			}
			bLen++
		}
	}
	if aStart < 0 {
		aStart = ops[0].a
	}
	if bStart < 0 {
		bStart = ops[0].b
	}
	fmt.Fprintf(sb, "@@ -%s +%s @@\n", rng(aStart, aLen), rng(bStart, bLen))
	for _, o := range ops {
		var line string
		switch o.kind {
		case opIns:
			line = b[o.b]
		default:
			line = a[o.a]
		}
		sb.WriteByte(byte(o.kind))
		sb.WriteString(line)
		if !strings.HasSuffix(line, "\n") {
			sb.WriteString("\n\\ No newline at end of file\n")
		}
	}
}

// rng writes a hunk range as diff -u does: "start,len" 1-based, "start"
// alone for one line, and the line before for an empty range.
func rng(start, n int) string {
	switch n {
	case 0:
		return fmt.Sprintf("%d,0", start)
	case 1:
		return fmt.Sprintf("%d", start+1)
	}
	return fmt.Sprintf("%d,%d", start+1, n)
}
