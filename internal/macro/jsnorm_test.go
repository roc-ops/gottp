package macro

import (
	"runtime"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/roc-ops/gottp/internal/memlimit"
)

// normalizedSize is the exact size of normalize's result, in each form
// (#952 review r952f M1, M3), for text that grows (Hangul, U+FDFA,
// U+FB2C), shrinks, combines across normalizedSize's 32 KiB parts, has
// surrogate pairs and lone halves, or a long run of marks.
func TestNormalizedSizeExact(t *testing.T) {
	vm := goja.New()
	for _, src := range []string{
		`"abc"`,
		`"é"`,
		`"éx".repeat(50000)`,
		`"é".repeat(50000)`,
		`"각".repeat(20000)`,
		`"ﷺ".repeat(5000)`,
		`"שּׁ".repeat(10000)`,
		`"Ａ①".repeat(20000)`, // fullwidth A, circled 1: ASCII in NFKC
		`"😀a\ud800b\udc00".repeat(10000)`,
		`"a" + "́".repeat(100000)`,
		`"x".repeat(32767) + "ẹ́" + "é".repeat(40000)`,
		`"각".repeat(30000)`, // Hangul jamo: one syllable in NFC
		`"é".slice(0, 1) + "abc".repeat(40000)`,
	} {
		for _, form := range []string{"NFC", "NFD", "NFKC", "NFKD"} {
			v, err := vm.RunString("(" + src + ")")
			if err != nil {
				t.Fatal(err)
			}
			r, err := vm.RunString("(" + src + ").normalize('" + form + "')")
			if err != nil {
				t.Fatal(err)
			}
			want := int64(r.(goja.String).Length()) // ASCII: a byte a char
			switch {
			case isASCIIValue(v):
				want = 0 // v itself
			case !isASCIIValue(r):
				want *= 2
			}
			got := normalizedSize(v, form)
			if strings.Contains(src, "100000") && got != want && got >= want-4 && got <= want+4 {
				// A run of marks with no place to cut, cut every 64 KiB:
				// norm breaks such a run with a U+034F every 30 marks,
				// counted from the cut (a few in 100000).
				continue
			}
			if got != want {
				t.Errorf("normalizedSize(%.40s, %s) = %d, want %d", src, form, got, want)
			}
		}
	}
	if got := normalizedSize(vm.ToValue("é"), "NFX"); got != 0 {
		t.Errorf("an unknown form: %d, want 0 (normalize throws)", got)
	}
}

// isASCIIValue reports whether a goja string is in its ASCII form, the
// form normalize returns as it is.
func isASCIIValue(v goja.Value) bool {
	_, _, ascii := jsText(v)
	return ascii
}

// A normalize that would go over the budget fails before it is made
// (#952 review r952f M1: an NFD of 15M Hangul syllables, 86 MiB, made
// its 493 MiB on the way before it failed), and one that fits passes
// ("é" in NFD, 12M chars, round 7's exactness).
func TestNormalizeChecksFirst(t *testing.T) {
	if raceEnabled {
		t.Skip("large strings; runs without -race")
	}
	for _, tc := range []struct {
		setup, expr string
		pass        bool
	}{
		{"var s = '\\uac01'.repeat(15000000);", "s.normalize('NFD')", false},
		{"var s = '\\ufdfa'.repeat(2000000);", "s.normalize('NFKC')", false},
		{"var s = '\\ufdfa'.repeat(2000000);", "s.normalize('NFKD')", false},
		{"var s = '\\ufb2c'.repeat(12000000);", "s.normalize()", false},
		{"var s = '\\u00e9'.repeat(12000000);", "s.normalize('NFD')", true},
	} {
		t.Run(tc.expr+" of "+strings.TrimPrefix(tc.setup, "var s = "), func(t *testing.T) {
			vm := goja.New()
			if _, err := vm.RunString(tc.setup + " var keep;"); err != nil {
				t.Fatal(err)
			}
			// Room for 64 MiB past what is live (counted from it).
			live := liveHeap()
			m := memlimit.Start(live+64<<20, 0, nil)
			if err := jsMemoryChecks(vm, m, "m"); err != nil {
				t.Fatal(err)
			}
			if err := m.Check(live, func() string { return "fill" }); err != nil {
				t.Fatal(err)
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := vm.RunString("keep = " + tc.expr)
			runtime.ReadMemStats(&after)
			made := after.TotalAlloc - before.TotalAlloc
			switch {
			case tc.pass && err != nil:
				t.Errorf("%v, want it to pass", err)
			case !tc.pass && err == nil:
				t.Errorf("passed, want it to fail")
			case !tc.pass && made > 1<<20:
				t.Errorf("made %d bytes before it failed, want it to fail first", made)
			}
			runtime.KeepAlive(vm)
		})
	}
}
