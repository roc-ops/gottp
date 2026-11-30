package pymethod

import (
	"strings"
	"unicode"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pyunicode"
)

//go:generate sh -c "python3.12 gen_unicode.py > unicode_tables.go"

// runeRanges is a sorted list of inclusive code point ranges.
type runeRanges [][2]rune

func (t runeRanges) has(r rune) bool {
	lo, hi := 0, len(t)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		switch {
		case r < t[m][0]:
			hi = m
		case r > t[m][1]:
			lo = m + 1
		default:
			return true
		}
	}
	return false
}

// The character classes of Python's str methods (Objects/unicodectype.c).
func isAlpha(r rune) bool { return r < 0x80 && asciiAlpha(r) || r >= 0x80 && alphaTable.has(r) }
func isDecimal(r rune) bool {
	return r < 0x80 && '0' <= r && r <= '9' || r >= 0x80 && decimalTable.has(r)
}
func isDigit(r rune) bool { return r < 0x80 && '0' <= r && r <= '9' || r >= 0x80 && digitTable.has(r) }
func isNumeric(r rune) bool {
	return r < 0x80 && '0' <= r && r <= '9' || r >= 0x80 && numericTable.has(r)
}
func isSpace(r rune) bool     { return spaceTable.has(r) }
func isPrintable(r rune) bool { return pyunicode.IsPrintable(r) }
func isLower(r rune) bool     { return lowerTable.has(r) }
func isUpper(r rune) bool     { return upperTable.has(r) }
func isTitle(r rune) bool     { return titleTable.has(r) }
func isCased(r rune) bool     { return isLower(r) || isUpper(r) || isTitle(r) }
func isAlnum(r rune) bool     { return isAlpha(r) || isDecimal(r) || isDigit(r) || isNumeric(r) }

func asciiAlpha(r rune) bool { return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' }

func isCaseIgnorable(r rune) bool { return caseIgnorableTable.has(r) }

// Python's full case mappings of one character.
func upperOf(r rune) string {
	if s, ok := upperFullMap[r]; ok {
		return s
	}
	return string(unicode.ToUpper(r))
}

func lowerOf(r rune) string {
	if s, ok := lowerFullMap[r]; ok {
		return s
	}
	return string(unicode.ToLower(r))
}

func titleOf(r rune) string {
	if s, ok := titleFullMap[r]; ok {
		return s
	}
	return string(unicode.ToTitle(r))
}

func foldOf(r rune) string {
	if s, ok := foldMap[r]; ok {
		return s
	}
	return lowerOf(r)
}

// lowerAt is Python's lower_ucs4: the lowercase of rs[i], with a capital
// sigma in the final position (after a cased letter, not before one,
// skipping case-ignorable characters) as "ς".
func lowerAt(rs []rune, i int) string {
	if rs[i] != 'Σ' {
		return lowerOf(rs[i])
	}
	j := i - 1
	for j >= 0 && isCaseIgnorable(rs[j]) {
		j--
	}
	final := j >= 0 && isCased(rs[j])
	if final && i+1 < len(rs) {
		j = i + 1
		for j < len(rs) && isCaseIgnorable(rs[j]) {
			j++
		}
		final = j == len(rs) || !isCased(rs[j])
	}
	if final {
		return "ς"
	}
	return "σ"
}

func pyUpper(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		b.WriteString(upperOf(r))
	}
	return b.String()
}

func pyLower(s string) string {
	rs := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	for i := range rs {
		b.WriteString(lowerAt(rs, i))
	}
	return b.String()
}

func pyCasefold(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		b.WriteString(foldOf(r))
	}
	return b.String()
}

func pySwapcase(s string) string {
	rs := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	for i, r := range rs {
		switch {
		case isUpper(r):
			b.WriteString(lowerAt(rs, i))
		case isLower(r):
			b.WriteString(upperOf(r))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// pyTitle is Python's str.title: a character after a cased one is
// lowercased, any other titlecased.
func pyTitle(s string) string {
	rs := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	prevCased := false
	for i, r := range rs {
		if prevCased {
			b.WriteString(lowerAt(rs, i))
		} else {
			b.WriteString(titleOf(r))
		}
		prevCased = isCased(r)
	}
	return b.String()
}

// pyCapitalize is Python's str.capitalize: the first character titlecased
// (since 3.8), the rest lowercased.
func pyCapitalize(s string) string {
	rs := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	for i, r := range rs {
		if i == 0 {
			b.WriteString(titleOf(r))
		} else {
			b.WriteString(lowerAt(rs, i))
		}
	}
	return b.String()
}

// IsSpace reports whether r is whitespace as Python's str.isspace() and the
// \s of a str regex read it.
func IsSpace(r rune) bool { return isSpace(r) }

// StripIsDigit is Python's s.strip().isdigit(): true when s, less its
// leading and trailing whitespace, is one or more digits (any Unicode
// digit, such as ² or ٣, not only 0-9).
func StripIsDigit(s string) bool {
	s = strings.TrimFunc(s, isSpace)
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isDigit(r) {
			return false
		}
	}
	return true
}

// ASCIIDecimals replaces each Unicode decimal digit of s (str.isdecimal(),
// such as ٣ or ５) with its ASCII digit, as Python's int() and float() read
// their argument (_PyUnicode_TransformDecimalAndSpaceToASCII). Other
// characters are kept.
func ASCIIDecimals(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r >= 0x80 && isDecimal(r) {
			b.WriteRune('0' + decimalValue(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// decimalValue is the value of the decimal digit r. Unicode keeps decimal
// digits in runs of ten, 0 to 9, so the value is r's offset in its run of
// consecutive decimals, modulo 10.
func decimalValue(r rune) rune {
	start := r
	for isDecimal(start - 1) {
		start--
	}
	return (r - start) % 10
}

// Lower is Python's str.lower.
func Lower(s string) string { return pyLower(s) }

// IsAlnum is Python's str.isalnum: s is not empty and every character
// is alphanumeric.
func IsAlnum(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isAlnum(r) {
			return false
		}
	}
	return true
}

// PathKeyInt is Python TTP's dynamic_path_key_to_int for one result path
// key: int(name) if name.isdigit() else name. isKey is false for a key
// that stays a str (not all digits, or empty); otherwise n is the int's
// decimal digits, without leading zeros. A key of digits int() can't read
// (str.isdigit() takes superscripts such as ² that aren't decimal) is the
// ValueError TTP raises.
func PathKeyInt(name string) (n string, isKey bool, err error) {
	if name == "" {
		return "", false, nil
	}
	for _, r := range name {
		if !isDigit(r) {
			return "", false, nil
		}
	}
	for _, r := range name {
		if !isDecimal(r) {
			return "", true, raise("ValueError", "invalid literal for int() with base 10: %s", call.Repr(name))
		}
	}
	n = strings.TrimLeft(ASCIIDecimals(name), "0")
	if n == "" {
		n = "0"
	}
	return n, true, nil
}
