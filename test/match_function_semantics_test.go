package test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// A match function call TTP 0.10.1 raises on fails the parse with TTP's
// exception: a call Python's binding rejects (#317), {{ v | ignore }}
// (#243), to_float of text float() can't read (#318), to_ip of text
// ipaddress can't read (#92), raise, and arguments of a type the function
// can't use. Checked against TTP 0.10.1; the repros can't hold an
// exception.
func TestMatchFunctionRaises(t *testing.T) {
	g := func(line string) string { return "<group name=\"g\">\n" + line + "\n</group>" }
	for _, tt := range []struct {
		name, tpl, data, want string
	}{
		{"to_int extra argument", g("v {{ v | to_int(5) }}"), "v abc\n", "TypeError: to_int() takes 1 positional argument but 2 were given"},
		{"to_int unknown keyword", g("v {{ v | to_int(foo=1) }}"), "v abc\n", "TypeError: to_int() got an unexpected keyword argument 'foo'"},
		{"join extra argument", g(`v {{ v | join(",", 1) }}`), "v abc\n", "TypeError: join() takes 2 positional arguments but 3 were given"},
		{"join without argument", g("v {{ v | join }}"), "v abc\n", "TypeError: join() missing 1 required positional argument: 'char'"},
		{"lessthan extra argument", g(`v {{ v | upper | lessthan("2", "3") }}`), "v abc\n", "TypeError: lessthan() takes 2 positional arguments but 3 were given"},
		{"unrange without arguments", g("v {{ v | unrange }}"), "v 1-3\n", "TypeError: unrange() missing 2 required positional arguments: 'rangechar' and 'joinchar'"},
		{"copy python name", g("v {{ v | copy }}"), "v abc\n", "TypeError: copy_func() missing 1 required positional argument: 'name'"},
		{"print python name", g("v {{ v | print(1) }}"), "v abc\n", "TypeError: sprint() takes 1 positional argument but 2 were given"},
		{"conditional set extra argument", "<group name=\"g\">\ni {{ n }}\nflag {{ f | set('x', 'y') }}\n</group>", "i 1\nflag\n", "TypeError: set_func() got multiple values for argument 'match_line'"},
		{"ignore as a function", g("i {{ n }} {{ v | ignore }}"), "i 1 2\n", "KeyError: 'v'"},
		{"ignore with a regex", g(`i {{ n }} {{ v | ignore("\\d+") }}`), "i 1 2\n", "KeyError: 'v'"},
		{"to_float of text", g("v {{ v | to_float }}"), "v abc\n", "ValueError: could not convert string to float: 'abc'"},
		{"to_float of hex", g("v {{ v | to_float }}"), "v 0x10\n", "ValueError: could not convert string to float: '0x10'"},
		{"to_ip of text", g("v {{ v | to_ip }}"), "v abc\n", "ValueError: 'abc' does not appear to be an IPv4 or IPv6 address"},
		{"raise", g(`v {{ v | raise("boom") }}`), "v abc\n", "RuntimeError: boom"},
		{"truncate with a string", g(`v {{ v | truncate("1") }}`), "v abc\n", "TypeError: '>=' not supported between instances of 'int' and 'str'"},
		{"append an int", g("v {{ v | append(1) }}"), "v abc\n", "TypeError: can only concatenate str (not \"int\") to str"},
		{"prepend an int", g("v {{ v | prepend(1) }}"), "v abc\n", "TypeError: unsupported operand type(s) for +: 'int' and 'str'"},
		{"resub string count", g("v {{ v | resub('a', 'X', count='2') }}"), "v abc\n", "TypeError: 'str' object cannot be interpreted as an integer"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parsePython(t, tt.tpl, tt.data)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

// A call that raises raises only when a match reaches it: a condition
// before it that rejects the match, or a line that never matches, keeps
// the parse going, as in TTP.
func TestMatchFunctionRaiseOnlyWhenReached(t *testing.T) {
	for _, tt := range []struct{ name, tpl, data, want string }{
		{"condition first", "<group name=\"g\">\nv {{ v | equal(\"x\") | to_int(5) }}\n</group>", "v abc\n", `[[{}]]`},
		{"variable before ignore rejects", "<group name=\"g\">\ni {{ n | equal(\"x\") }} {{ v | ignore }}\n</group>", "i 1 2\n", `[[{}]]`},
		{"line never matches", "<group name=\"g\">\ni {{ n }}\nj {{ v | to_int(5) }}\n</group>", "i 1\n", `[[{"g":{"n":"1"}}]]`},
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

// A bytes argument fails the template (#217): TTP passes bytes, which its
// str functions reject (re(b"\d+") raises TypeError) or never match.
func TestMatchFunctionBytesArgument(t *testing.T) {
	p := gottp.NewParser()
	err := p.AddTemplate("<group name=\"g\">\na {{ v | contains(b\"4\") }}\n</group>")
	if err == nil {
		p.AddInput("a 42\n", "Default_Input")
		err = p.Parse()
	}
	if err == nil || !strings.Contains(err.Error(), "bytes literal") {
		t.Errorf("error = %v, want a bytes literal error", err)
	}
}
