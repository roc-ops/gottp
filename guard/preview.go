package guard

import (
	"strings"
	"unicode/utf8"
)

// Preview masks a value for showing in a finding: it keeps at most a few of
// the first characters (none for a value of four characters or fewer) and
// replaces every other character with "*", so the length shows but the value
// doesn't. A preview never contains the whole value.
func Preview(value string) string {
	n := utf8.RuneCountInString(value)
	keep := 0
	if n > 4 {
		keep = min(3, n/4)
	}
	r := []rune(value)
	candidates := []string{
		string(r[:keep]) + strings.Repeat("*", n-keep),
		strings.Repeat("*", n),
		strings.Repeat("#", n),
	}
	for _, c := range candidates {
		if value == "" || !strings.Contains(c, value) {
			return c
		}
	}
	// Unreachable: a non-empty value of n characters is in n "*" only
	// when it is all "*", and then not in n "#".
	return ""
}
