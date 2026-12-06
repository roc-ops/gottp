package guard

import (
	"regexp"
	"strconv"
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

// SecretMask is the preview of every secret: a fixed mask that shows
// neither the secret's length nor any of its characters.
const SecretMask = "••••••••"

// PreviewKind masks a value of a finding kind: SecretMask for a secret,
// Preview for every other kind. It never contains the whole value.
func PreviewKind(kind, value string) string {
	if kind != KindSecret {
		return Preview(value)
	}
	for _, c := range []string{SecretMask, "########"} {
		if value == "" || !strings.Contains(c, value) {
			return c
		}
	}
	// Unreachable: a value in SecretMask is all "•", which isn't in
	// "########".
	return ""
}

// quotedRe finds the Go-quoted ("...") and backquoted (`...`) strings in a
// message.
var quotedRe = regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`")

// maskQuoted masks every quoted string in a message (errors quote the
// values they read: a manifest's sensitive kind, a regex, a YAML scalar),
// keeping its quotes.
func maskQuoted(msg string) string {
	return quotedRe.ReplaceAllStringFunc(msg, func(q string) string {
		v := q[1 : len(q)-1]
		if q[0] == '"' {
			if u, err := strconv.Unquote(q); err == nil {
				v = u
			}
		}
		if v == "" {
			return q
		}
		return strconv.Quote(Preview(v))
	})
}
