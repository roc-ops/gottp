package call

import "testing"

// FuzzParseExpr: no call's arguments make Parse panic or run away (#272).
func FuzzParseExpr(f *testing.F) {
	for _, s := range []string{
		`1+2`, `f'{x!r:>{w}}'`, `*[1], **{'a': 1}`, `'ab'[::-1]`, `1 if x else 2`, `2**-1`, `(1,)*3`,
		`f'{x=}'`, `'a'.split(',')`, `{**{}}`, `[*'ab']`, `1<2<3`, `not a or b and c`, `...-...`,
		`f'{'`, `f'{1:{2:{3}}}'`, `0x_1f`, `1_000.5e-3`, `'\x41'`, `rb'x'`, `~True`, `-7.5 % 2`,
		`.0%20**202**8`, `4**2**62`, `1<<9223372036854775807`, `'{:>1000000000}'.format(1)`, `f'{f'{'a'}'}'`, `2.0**0.5`, `15**-19`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = Parse("f(" + s + ")")
	})
}
