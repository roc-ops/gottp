// Package runename looks up a Unicode character by its name, as Python's
// \N{name} escape does (in a string literal, and in a regex).
package runename

import (
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"golang.org/x/text/unicode/runenames"
)

// Lookup returns the character Unicode names name, ignoring case,
// as Python's \N{name}: a character's name, or CJK UNIFIED IDEOGRAPH-XXXX.
// Python also knows Unicode's name aliases and Hangul syllable names; this
// doesn't. A name is looked up by a scan of every character, which takes
// up to about 10ms, so the answer is cached (names).
func Lookup(name string) (rune, bool) {
	if name == "" || strings.ContainsAny(name, "\n\\'\"") {
		return 0, false
	}
	key := strings.ToUpper(name)
	if hex, ok := strings.CutPrefix(key, "CJK UNIFIED IDEOGRAPH-"); ok {
		r, err := strconv.ParseUint(hex, 16, 32)
		if err == nil && (len(hex) == 4 || len(hex) == 5) && runenames.Name(rune(r)) == "<CJK Ideograph>" {
			return rune(r), true
		}
		return 0, false
	}
	if r, ok := names.Load(key); ok {
		r := r.(rune)
		return r, r >= 0
	}
	found := rune(-1)
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if n := runenames.Name(r); n != "" && n[0] != '<' && strings.EqualFold(n, name) {
			found = r
			break
		}
	}
	if namesLen.Add(1) <= maxNames {
		names.Store(key, found)
	}
	return found, found >= 0
}

// names caches Lookup's answers, by upper-case name: the
// character, or -1 for a name Unicode doesn't have. It keeps at most
// maxNames, so a stream of made-up names can't grow it without bound.
var (
	names    sync.Map
	namesLen atomic.Int64
)

const maxNames = 4096

