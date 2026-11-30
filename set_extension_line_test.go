package gottp

import "testing"

// On gottp's set() extension lines, a set() after a capturing variable
// (#154) or with text after it (#338), where TTP never sets the variable,
// the functions after set() run on the value it sets, transforms and
// filters alike, as on the set() lines TTP matches (#380). A filter that
// rejects the value leaves only the set() variable out; the line's
// captured values are kept, as in TTP (#154).
func TestSetExtensionLineFunctions(t *testing.T) {
	g := func(line string) string { return "<group name=\"g\">\nhead {{ h }}\n" + line + "\n</group>" }
	for _, tt := range []struct{ name, tpl, data, want string }{
		{"transform after capture", g(`up {{ cn }} {{ lc | set("abc") | upper }}`), "head 0\nup 1\n", `[[{"g":{"cn":"1","h":"0","lc":"ABC"}}]]`},
		{"to_int after capture", g(`up {{ cn }} {{ lc | set("10") | to_int }}`), "head 0\nup 1\n", `[[{"g":{"cn":"1","h":"0","lc":10}}]]`},
		{"filter keeps", g(`up {{ cn }} {{ lc | set("abc") | contains("b") }}`), "head 0\nup 1\n", `[[{"g":{"cn":"1","h":"0","lc":"abc"}}]]`},
		{"filter drops the set variable only", g(`up {{ cn }} {{ lc | set("abc") | contains("z") }}`), "head 0\nup 1\n", `[[{"g":{"cn":"1","h":"0"}}]]`},
		{"filter before set drops the set variable only", g(`up {{ cn }} {{ lc | contains("x") | set("abc") }}`), "head 0\nup 1\n", `[[{"g":{"cn":"1","h":"0"}}]]`},
		{"transform with text after", g(`up {{ lc | set("abc") | upper }} end`), "head 0\nup end\n", `[[{"g":{"h":"0","lc":"ABC"}}]]`},
		{"filter with text after", g(`up {{ lc | set("abc") | contains("z") }} end`), "head 0\nup end\n", `[[{"g":{"h":"0"}}]]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := parsePython(t, tt.tpl, tt.data)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if got := mustJSON(t, res); got != tt.want {
				t.Errorf("result = %s, want %s", got, tt.want)
			}
		})
	}
}
