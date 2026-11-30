package macro

import (
	"reflect"
	"testing"
)

func TestPythonDefNames(t *testing.T) {
	for src, want := range map[string][]string{
		"def a(x):\n    def inner(y):\n        return y\n    return x\n\ndef b (x): return x\n": {"a", "b"},
		"\n    # comment\n    def a(x):\n        return x\n    def b(x):\n        return x\n":   {"a", "b"},
		"f = lambda x: x\nclass C:\n    def m(self):\n        pass\n":                           nil,
		"\r\ndef a(x):\r\n    return x\r\n":                                                     {"a"},
	} {
		if got := PythonDefNames(src); !reflect.DeepEqual(got, want) {
			t.Errorf("PythonDefNames(%q) = %q, want %q", src, got, want)
		}
	}
	for lang, want := range map[string]bool{"python": true, "py": true, " Python ": true, "": false, "starlark": false, "javascript": false} {
		if got := IsPythonLanguage(lang); got != want {
			t.Errorf("IsPythonLanguage(%q) = %v", lang, got)
		}
	}
}
