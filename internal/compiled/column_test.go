package compiled

import (
	"reflect"
	"testing"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/pattern"
)

func TestReadHeaderLine836(t *testing.T) {
	cases := []struct {
		name, line string
		headers    []string
		want       *headerCells
	}{
		{"named and other words", "NAME  RX-PKTS  MTU", []string{"NAME", "MTU"},
			&headerCells{named: map[string]colSpan{"NAME": {0, 4}, "MTU": {15, 18}}, others: []colSpan{{6, 13}}}},
		{"a header with a space", "Address  Age (sec)  MAC", []string{"Age (sec)"},
			&headerCells{named: map[string]colSpan{"Age (sec)": {9, 18}}, others: []colSpan{{0, 7}, {20, 23}}}},
		{"tabs", "A\tB", []string{"B"},
			&headerCells{named: map[string]colSpan{"B": {8, 9}}, others: []colSpan{{0, 1}}}},
		{"characters", "ééé A", []string{"A"},
			&headerCells{named: map[string]colSpan{"A": {4, 5}}, others: []colSpan{{0, 3}}}},
		{"missing", "NAME  MTU", []string{"NAME", "STATE"}, nil},
		{"not a whole word", "NAMES  MTU", []string{"NAME"}, nil},
		{"case-sensitive", "Name  MTU", []string{"NAME"}, nil},
		{"a tab is not a boundary inside a header", "Age\t(sec)", []string{"Age (sec)"}, nil},
		{"ambiguous", "NAME  MTU  NAME", []string{"NAME", "MTU"},
			&headerCells{ambiguous: true, named: map[string]colSpan{"NAME": {0, 4}, "MTU": {6, 9}}}},
		{"overlapping occurrences are ambiguous", "A A A", []string{"A A"},
			&headerCells{ambiguous: true, named: map[string]colSpan{"A A": {0, 3}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := readHeaderLine(c.line, c.headers); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestHeaderCellsPass836(t *testing.T) {
	h := readHeaderLine("NAME  RX-PKTS  MTU   TX-PKTS  STATE", []string{"NAME", "MTU"})
	for _, c := range []struct {
		name string
		hdr  string
		v    colSpan
		want bool
	}{
		{"left-aligned", "MTU", colSpan{15, 19}, true},
		{"right-aligned", "MTU", colSpan{16, 18}, true},
		{"under another named header", "NAME", colSpan{15, 18}, false},
		{"under an unnamed header", "MTU", colSpan{6, 10}, false},
		{"running into the gap after its header", "MTU", colSpan{17, 21}, true},
		{"touching a neighbour by one, less than its own", "MTU", colSpan{16, 22}, false},
		{"covering a neighbour more", "MTU", colSpan{17, 24}, false},
		{"a tie fails", "MTU", colSpan{16, 23}, false},
		{"between columns", "MTU", colSpan{19, 21}, false},
		{"an unknown header", "STATE", colSpan{30, 32}, false},
	} {
		if got := h.pass(c.hdr, c.v); got != c.want {
			t.Errorf("%s: pass(%s, %v) = %v, want %v", c.name, c.hdr, c.v, got, c.want)
		}
	}
	amb := readHeaderLine("NAME  MTU  NAME", []string{"NAME", "MTU"})
	if amb.pass("MTU", colSpan{6, 9}) {
		t.Error("an ambiguous header line passed a value")
	}
	var none *headerCells
	if none.pass("MTU", colSpan{0, 1}) {
		t.Error("no header line passed a value")
	}
}

func TestColumnMatchPass836(t *testing.T) {
	in := newInputLines("NAME  MTU\neth0  1500\r\nNAME  MTU\n")
	headers := []string{"NAME", "MTU"}
	v := &pattern.MatchVariable{Name: "mtu", Columns: []string{"MTU"}}
	line1 := in.offsets[1]
	group := &compiler.CompiledGroup{Patterns: []*pattern.CompiledPattern{{ColumnHeaders: headers}}}
	at := func(loc []int, base int) *columnMatch {
		return lineColumnMatch(in, group, headers, loc, base, nil)
	}
	// eth0's mtu: bytes 6-10 of line 1.
	if !at([]int{0, 10, 6, 10}, line1).pass(v, 1, false) {
		t.Error("a value under its header failed")
	}
	if !at([]int{0, 10, -1, -1}, line1).pass(v, 1, false) {
		t.Error("an uncaptured value failed")
	}
	if !at([]int{0, 10, 10, 10}, line1).pass(v, 1, false) {
		t.Error("an empty capture failed")
	}
	if at([]int{0, 10, 6, 10}, line1).pass(v, 1, true) {
		t.Error("a whole-match line passed")
	}
	if at([]int{0, 12, 6, 12}, line1).pass(v, 1, false) {
		t.Error("a value spanning lines passed")
	}
	if at([]int{0, 9, 6, 9}, in.offsets[2]).pass(v, 1, false) {
		t.Error("a header line passed as a row")
	}
	bad := &pattern.MatchVariable{Name: "mtu", ColumnBad: true}
	if at([]int{0, 10, 6, 10}, line1).pass(bad, 1, false) {
		t.Error("a column() with no valid header text passed")
	}
	scoped := lineColumnMatch(in, group, headers, []int{0, 10, 6, 10}, line1, func(int) int { return line1 })
	if scoped.pass(v, 1, false) {
		t.Error("a header outside the scope was used")
	}
	var nilMatch *columnMatch
	if nilMatch.pass(v, 1, false) {
		t.Error("a variable with column() passed without a column match")
	}
	if idx := in.columnIndex(headers); !reflect.DeepEqual(idx.nearest, []int32{-1, 0, 0, 2}) {
		t.Errorf("nearest = %v", idx.nearest)
	}
}
