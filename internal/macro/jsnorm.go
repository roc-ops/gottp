package macro

import (
	"unicode/utf16"
	"unicode/utf8"

	"github.com/dop251/goja"
	"golang.org/x/text/unicode/norm"
)

// normChunk is the UTF-8 bytes normalizedSize normalizes at a time.
const normChunk = 32 << 10

// normalizedSize is the bytes of v.normalize(form)'s result, which goja
// keeps (#952 review r952f M1, M3): its length, exactly, from a walk in
// Go before it is made, a char (a UTF-16 unit) 2 bytes when one isn't
// ASCII, else 1. An ASCII v is its own result (0). goja normalizes v's
// UTF-8 text with golang.org/x/text/unicode/norm, as this does a part
// at a time (cut where the form may cut, a char that starts a
// normalization segment), so that the walk keeps 32 KiB, not a copy.
// A form that isn't one of the four is 0 (normalize throws).
func normalizedSize(v goja.Value, form string) int64 {
	var f norm.Form
	switch form {
	case "NFC":
		f = norm.NFC
	case "NFD":
		f = norm.NFD
	case "NFKC":
		f = norm.NFKC
	case "NFKD":
		f = norm.NFKD
	default:
		return 0
	}
	s, _, ascii := jsText(v)
	if ascii {
		return 0
	}
	var (
		units int64
		wide  bool
		it    norm.Iter
		buf   = make([]byte, 0, normChunk+2*utf8.UTFMax)
		enc   [utf8.UTFMax]byte
	)
	flush := func() {
		it.Init(f, buf)
		for !it.Done() {
			seg := it.Next()
			for i := 0; i < len(seg); {
				r, n := utf8.DecodeRune(seg[i:])
				i += n
				switch {
				case r >= 0x10000:
					units += 2
					wide = true
				case r >= 0x80:
					units++
					wide = true
				default:
					units++
				}
			}
		}
		buf = buf[:0]
	}
	for i, l := 0, s.Length(); i < l; i++ {
		r := rune(s.CharAt(i))
		if utf16.IsSurrogate(r) {
			// A pair is its char; a lone half is U+FFFD in goja's UTF-8.
			if r < 0xdc00 && i+1 < l {
				if lo := rune(s.CharAt(i + 1)); lo >= 0xdc00 && lo < 0xe000 {
					r = utf16.DecodeRune(r, lo)
					i++
				} else {
					r = utf8.RuneError
				}
			} else {
				r = utf8.RuneError
			}
		}
		n := utf8.EncodeRune(enc[:], r)
		// Cut before a char the form may cut before, or (a run that is
		// never cut, which norm itself breaks every 30 marks) when the
		// part is twice its size.
		if len(buf) >= normChunk && (f.Properties(enc[:n]).BoundaryBefore() || len(buf) >= 2*normChunk-utf8.UTFMax) {
			flush()
		}
		buf = append(buf, enc[:n]...)
	}
	flush()
	if wide {
		return 2 * units
	}
	return units
}
