package parser

import "strings"

// CleanName applies the cleanup rule that turns a manifest or platform field
// into a folder name or a YANG name part: lowercase it, replace each run of
// characters outside [a-z0-9] with one dash, and trim leading and trailing
// dashes. "15.2(4)M3" becomes "15-2-4-m3" and "Cisco IOS-XE" becomes
// "cisco-ios-xe". The result is empty when s has no ASCII letter or digit.
func CleanName(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
			continue
		}
		dash = true
	}
	return b.String()
}
