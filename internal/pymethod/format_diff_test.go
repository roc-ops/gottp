package pymethod

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/pyipaddr"
)

// formatCase is str.format(value) with format, the value a Python literal
// or ip_address/ip_interface/ip_network of one.
type formatCase struct {
	Value  string `json:"value"`
	Format string `json:"format"`
}

var formatCases = func() []formatCase {
	var cs []formatCase
	add := func(value string, formats ...string) {
		for _, f := range formats {
			cs = append(cs, formatCase{value, f})
		}
	}
	// ipaddress __format__: '' and 's' are str's, b/x/X/n (with '#' and
	// '_') the address's int zero-padded; anything else raises. An
	// interface formats as its address; a network takes only ''.
	ipSpecs := []string{"{}", "{:s}", "{:>20s}", "{:10s}", "{:<5s}", "{:#s}", "{:xs}", "{:>20}", "{:x}", "{:X}", "{:b}", "{:n}",
		"{:#x}", "{:_x}", "{:#_b}", "{:#_n}", "{:_X}", "{:#X}", "{:_b}", "{:d}", "{:>20x}", "{:^20}", "{:xx}", "{:s }", "{:#}", "{:_}", "{!r:>30}", "{!s:>20}"}
	for _, v := range []string{`ip_address("10.1.2.3")`, `ip_address("0.0.0.1")`, `ip_address("2001:db8::1")`, `ip_address("fe80::1%eth0")`,
		`ip_interface("10.1.2.3/24")`, `ip_interface("2001:db8::1/64")`, `ip_network("10.0.0.0/8")`, `ip_network("2001:db8::/32")`} {
		add(v, ipSpecs...)
	}
	// '#' with no type keeps the point of a float written in scientific
	// notation.
	for _, v := range []string{"1e16", "1e20", "1e-07", "1e22", "-1e16", "1.5e-05", "1e15", "12345678901234567.0", "1.0", "1.5", "0.0", "123.0", "1e300", "5e-324"} {
		add(v, "{:#}", "{:#>14}", "{:#.3}", "{:#g}", "{:#,}", "{:#_}", "{:#12}")
	}
	// error texts
	add("True", "{:s}", "{:x}", "{:.2}", "{:q}", "{:,x}", "{:_n}", "{:c}", "{:#c}")
	add(`"a"`, "{: }", "{:,n}", "{:,s}", "{:_s}", "{:+}", "{:,}", "{:_}", "{:=}", "{:#}", "{:z}", "{:n}")
	add("5", "{:,n}", "{:_n}", "{:,x}", "{:_c}", "{:,c}", "{:,s}", "{: }", "{:,o}", "{:_o}", "{:_b}", "{:,b}", "{:,X}")
	add("5.0", "{:,n}", "{:_n}", "{:,s}", "{:,%}", "{:_e}")
	add("1", "{0!}", "{!}", "{0!:}", "{0!r", "{0!rr}", "{0", "{", "{0:", "{0[", "{0!r:", "{0:{}", "{0:{1}")
	add(`{"a": 1}`, "{0[0]x}", "{0[a]x}", "{0[b]x}", "{0[0]}")
	add("[1]", "{0[0]x}", "{0[1]x}")
	add(`"ab"`, "{0[0]x}", "{0[5]x}")
	// {:c} of a surrogate: a Go string can't hold one.
	add("55296", "{:c}")
	add("57343", "{:c}")
	add("55295", "{:c}")
	add("1114111", "{:c}")
	add("None", "{:s}", "{}")
	add("[1]", "{:s}")
	add(`{"a": 1}`, "{:>5}")
	return cs
}()

func formatGoValue(t *testing.T, src string) interface{} {
	t.Helper()
	for name, mk := range map[string]func(interface{}) (pyipaddr.Value, error){
		"ip_address": func(v interface{}) (pyipaddr.Value, error) {
			a, err := pyipaddr.IPAddress(v)
			if err != nil {
				return nil, err
			}
			return a, nil
		},
		"ip_interface": func(v interface{}) (pyipaddr.Value, error) {
			a, err := pyipaddr.IPInterface(v)
			if err != nil {
				return nil, err
			}
			return a, nil
		},
		"ip_network": func(v interface{}) (pyipaddr.Value, error) {
			a, err := pyipaddr.IPNetwork(v)
			if err != nil {
				return nil, err
			}
			return a, nil
		},
	} {
		if strings.HasPrefix(src, name+"(") {
			v, err := mk(goValue(t, strings.TrimSuffix(strings.TrimPrefix(src, name+"("), ")")))
			if err != nil {
				t.Fatalf("%s: %v", src, err)
			}
			return v
		}
	}
	return goValue(t, src)
}

// TestFormatMatchesPython runs each case through FormatArgs and Python
// 3.12's str.format and compares the text, or the exception's class and
// message.
func TestFormatMatchesPython(t *testing.T) {
	in, err := json.Marshal(formatCases)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(pythonBin(t), "-I", "testdata/pyformat.py")
	cmd.Stdin = bytes.NewReader(in)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("pyformat.py: %v\n%s", err, stderr.String())
	}
	var py []map[string]interface{}
	if err := json.Unmarshal(out, &py); err != nil || len(py) != len(formatCases) {
		t.Fatalf("pyformat.py output: %v (%d results for %d cases)", err, len(py), len(formatCases))
	}
	for i, c := range formatCases {
		want := py[i]
		got, err := FormatArgs(c.Format, formatGoValue(t, c.Value))
		switch {
		case want["surrogate"] == true:
			// Python's text holds a lone surrogate: gottp must fail.
			if err == nil {
				t.Errorf("%q.format(%s) = %q, want an error (Python gives a lone surrogate)", c.Format, c.Value, got)
			}
		case want["type"] != nil:
			e, _ := err.(*Error)
			if e == nil || e.Type != want["type"] || e.Msg != want["msg"] {
				t.Errorf("%q.format(%s) = %q, %v; want %s: %s", c.Format, c.Value, got, err, want["type"], want["msg"])
			}
		default:
			if err != nil || got != want["out"] {
				t.Errorf("%q.format(%s) = %q, %v; want %q", c.Format, c.Value, got, err, want["out"])
			}
		}
	}
}
