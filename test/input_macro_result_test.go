package test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// TestInputMacroResultNotText checks an input macro that returns a value
// other than the text, True, False or None (#340): Python TTP parses it as
// the input's text and raises, so the parse fails with TTP's exception,
// where gottp parsed the value's Go text. With GOTTP_PYTHON set, each
// expected exception is checked against Python TTP.
func TestInputMacroResultNotText(t *testing.T) {
	for _, tc := range []struct{ ret, want string }{
		{"data, True", "TypeError: expected string or bytes-like object, got 'tuple'"},
		{"[data]", "TypeError: expected string or bytes-like object, got 'list'"},
		{"5", "TypeError: 'int' object is not subscriptable"},
		{"1.5", "TypeError: 'float' object is not subscriptable"},
		{"{'a': 1}", "KeyError: slice(0, -1, None)"},
		{"b'x'", "TypeError: cannot use a string pattern on a bytes-like object"},
	} {
		tmpl := "<input macro=\"m\"/>\n<macro>\ndef m(data):\n    return " + tc.ret + "\n</macro>\n<group name=\"i\">\ninterface {{ intf }}\n</group>\n"
		ct, err := gottp.CompileTemplate(tmpl)
		if err != nil {
			t.Fatalf("%s: %v", tc.ret, err)
		}
		_, err = ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "input macro m") {
			t.Errorf("return %s: error %v, want %q", tc.ret, err, tc.want)
		}
		if py := os.Getenv("GOTTP_PYTHON"); py != "" {
			script := "from ttp import ttp\ntry:\n    p = ttp(data='interface Gi1\\n', template=open(0).read(), log_level='CRITICAL'); p.parse(); print('OK', p.result())\nexcept Exception as e:\n    print('%s: %s' % (type(e).__name__, e))\n"
			cmd := exec.Command(py, "-I", "-c", script)
			cmd.Stdin = strings.NewReader(tmpl)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("python: %v", err)
			}
			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Errorf("return %s: Python TTP raises %q, the test expects %q", tc.ret, got, tc.want)
			}
		}
	}
	// JavaScript (a gottp extension): an array is a list.
	ct, err := gottp.CompileTemplate("<input macro=\"m\"/>\n<macro language=\"js\">\nfunction m(data) { return [data]; }\n</macro>\n<group name=\"i\">\ninterface {{ intf }}\n</group>\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ct.Parse(gottp.Inputs{"Default_Input": "interface Gi1\n"}, nil, nil); err == nil || !strings.Contains(err.Error(), "got 'list'") {
		t.Errorf("js: error %v", err)
	}
}
