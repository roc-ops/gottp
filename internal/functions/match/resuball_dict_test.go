package match

import (
	"errors"
	"math/rand"
	"sort"
	"testing"
)

// TestResubDictOrder pins resuball's dict variable to TTP's results: a
// dict whose replacements interact fails the parse, since TTP replaces in
// the dict's written order and gottp doesn't keep it (#336).
func TestResubDictOrder(t *testing.T) {
	tests := []struct {
		name string
		dict map[string]interface{}
		data string
		want string // "" for ErrNotPorted
	}{
		// TTP gives "B" (written order A, C, B); key order alone or its
		// reverse agree on "AC".
		{"three keys, written order matters", map[string]interface{}{"A": "x", "C": "y", "B": "AC"}, "v xy", ""},
		{"independent literals", map[string]interface{}{"X": "a", "Y": "b", "Z": []interface{}{"c", "d"}}, "abcd", "XYZZ"},
		{"interacting but every order agrees", map[string]interface{}{"X": "a", "aY": "b"}, "zz", "zz"},
		{"regex may match a replacement", map[string]interface{}{"Z": "a", "Y": "[A-Z]"}, "a", ""},
		{"seven interacting keys", map[string]interface{}{"a": "b", "b": "c", "c": "d", "d": "e", "e": "f", "f": "g", "g": "h"}, "xyz", ""},
		// The replacement \101 inserts "A", which the other key's regex
		// matches: TTP gives "Q", sorted order alone "A".
		{"replacement escape", map[string]interface{}{"\\101": "x", "Q": "A"}, "x", ""},
		{"seven independent keys", map[string]interface{}{"A": "1", "B": "2", "C": "3", "D": "4", "E": "5", "F": "6", "G": "7"}, "1234567", "ABCDEFG"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resuball(tt.data, []string{"dct"}, map[string]interface{}{"dct": tt.dict})
			if tt.want == "" {
				if !errors.Is(err, ErrNotPorted) {
					t.Fatalf("got %v, %v; want ErrNotPorted", got, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %v, %v; want %q", got, err, tt.want)
			}
		})
	}
}

// TestDictReplacementsIndependent checks that a dict the fast path calls
// independent gives one result in every order, on random small dicts.
func TestDictReplacementsIndependent(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	word := func(max int) string {
		b := make([]byte, rng.Intn(max+1))
		for i := range b {
			b[i] = "abc"[rng.Intn(3)]
		}
		return string(b)
	}
	checked := 0
	for n := 0; n < 20000; n++ {
		regexes := map[string][]string{}
		var keys []string
		for k := 0; k < 2+rng.Intn(3); k++ {
			key := word(3)
			if _, dup := regexes[key]; dup {
				continue
			}
			keys = append(keys, key)
			for r := 0; r < 1+rng.Intn(2); r++ {
				regexes[key] = append(regexes[key], word(3))
			}
		}
		sort.Strings(keys)
		if !dictReplacementsIndependent(keys, regexes) {
			continue
		}
		checked++
		data := word(8)
		var first string
		permute(keys, func(order []string) bool {
			s := data
			for _, k := range order {
				for _, r := range regexes[k] {
					s, _ = pySub(r, k, s, 0)
				}
			}
			if first == "" {
				first = s + "\x00"
			} else if first != s+"\x00" {
				t.Fatalf("dict %v on %q: order %v gives %q, another %q", regexes, data, order, s, first)
			}
			return true
		})
	}
	if checked < 100 {
		t.Fatalf("only %d independent dicts checked", checked)
	}
}
