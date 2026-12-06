// Package resultpath reads a source map's result path
// (gottp.MatchMapping.ResultPath): keys joined by ".", each key's ".",
// "*", "[" and "\" escaped with "\", and "[n]" after a key for an item of
// a list. It is the Go twin of the editor's parseResultPath
// (editor/js/result-path.js).
package resultpath

import "strconv"

// Segment is one key of a result path and the list indices after it,
// outermost first ("a[0][1]" is item 1 of item 0 of "a").
type Segment struct {
	Key     string
	Indices []int
}

// Split returns path's segments, each key unescaped. Only unescaped
// trailing "[digits]"s are indices, so "Gi\[1]" is the key "Gi[1]" and
// "Gi[1]" item 1 of "Gi". A key's trailing unescaped "*"s (path
// formatters) are dropped. "" (the root) gives none.
func Split(path string) []Segment {
	if path == "" {
		return nil
	}
	type char struct {
		c   byte
		esc bool
	}
	var segs []Segment
	var chars []char
	end := func() {
		var indices []int
		n := len(chars)
		for n >= 3 && chars[n-1].c == ']' && !chars[n-1].esc {
			j := n - 2
			for j >= 0 && !chars[j].esc && chars[j].c >= '0' && chars[j].c <= '9' {
				j--
			}
			if !(j >= 0 && j < n-2 && chars[j].c == '[' && !chars[j].esc) {
				break
			}
			digits := make([]byte, 0, n-1-j-1)
			for _, ch := range chars[j+1 : n-1] {
				digits = append(digits, ch.c)
			}
			i, err := strconv.Atoi(string(digits))
			if err != nil {
				break
			}
			indices = append([]int{i}, indices...)
			n = j
		}
		for n > 0 && chars[n-1].c == '*' && !chars[n-1].esc {
			n--
		}
		key := make([]byte, n)
		for i, ch := range chars[:n] {
			key[i] = ch.c
		}
		segs = append(segs, Segment{Key: string(key), Indices: indices})
		chars = chars[:0]
	}
	for i := 0; i < len(path); i++ {
		switch c := path[i]; {
		case c == '\\' && i+1 < len(path):
			i++
			chars = append(chars, char{path[i], true})
		case c == '.':
			end()
		default:
			chars = append(chars, char{c, false})
		}
	}
	end()
	return segs
}
