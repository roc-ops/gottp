package gottp

import (
	"strings"
	"testing"
)

// On a line of text whose only variables are set() variables, each set()
// checks what reaches it against the line's text, as TTP's set_func does
// with data.rstrip() == match_line: a function before set() that changes
// the text, or a second set(), drops the line (#394). Results checked
// against TTP 0.10.1.
func TestSetLineCheckAfterFunctions(t *testing.T) {
	g := func(line string) string { return "<group>\nv {{ x }}\n" + line + "\n</group>" }
	for _, tt := range []struct{ name, tpl, data, want string }{
		{"upper drops", g(`foo {{ y | upper | set("abc") }}`), "v a\nfoo\n", `[[[{"x":"a"}]]]`},
		{"strip drops the newline", g(`foo {{ y | strip | set("abc") }}`), "v a\nfoo\n", `[[[{"x":"a"}]]]`},
		{"lower keeps", g(`foo {{ y | lower | set("abc") }}`), "v a\nfoo\n", `[[[{"x":"a","y":"abc"}]]]`},
		{"passing filter keeps", g(`foo {{ y | contains("o") | set("v") }}`), "v a\nfoo\n", `[[[{"x":"a","y":"v"}]]]`},
		{"failing filter drops", g(`foo {{ y | contains("z") | set("v") }}`), "v a\nfoo\n", `[[[{"x":"a"}]]]`},
		{"second set drops", g(`ch {{ c | set("v") | set("w") }}`), "v a\nch\n", `[[[{"x":"a"}]]]`},
		{"one variable drops the line", g(`foo {{ y | set("v") }} {{ z | upper | set("w") }}`), "v a\nfoo\n", `[[[{"x":"a"}]]]`},
		{"functions after set run", g(`foo {{ y | set("abc") | upper }}`), "v a\nfoo\n", `[[[{"x":"a","y":"ABC"}]]]`},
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
	// A value without rstrip reaching set() raises AttributeError, as in TTP.
	_, err := parsePython(t, g(`foo {{ y | to_list | set("abc") }}`), "v a\nfoo\n")
	if err == nil || !strings.Contains(err.Error(), "AttributeError: 'list' object has no attribute 'rstrip'") {
		t.Errorf("err = %v, want AttributeError", err)
	}
}
