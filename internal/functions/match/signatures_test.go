package match

import (
	"math"
	"reflect"
	"testing"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pymethod"
)

// Bind binds a call as Python binds func(data, *args, **kwargs), with
// TTP 0.10.1's messages, and passes a keyword argument for a parameter
// positionally (#317).
func TestBind(t *testing.T) {
	for _, tt := range []struct {
		text    string
		err     string
		args    []interface{}
		literal []bool // Resolvable(i) is false
	}{
		{text: "to_int(5)", err: "TypeError: to_int() takes 1 positional argument but 2 were given"},
		{text: "to_int(foo=1)", err: "TypeError: to_int() got an unexpected keyword argument 'foo'"},
		{text: `join(",", 1)`, err: "TypeError: join() takes 2 positional arguments but 3 were given"},
		{text: "join", err: "TypeError: join() missing 1 required positional argument: 'char'"},
		{text: `lessthan("2", "3")`, err: "TypeError: lessthan() takes 2 positional arguments but 3 were given"},
		{text: "copy", err: "TypeError: copy_func() missing 1 required positional argument: 'name'"},
		{text: "count('c','g',1)", err: "TypeError: count() takes from 1 to 3 positional arguments but 4 were given"},
		{text: "unrange('-')", err: "TypeError: unrange() missing 1 required positional argument: 'joinchar'"},
		{text: "print(1)", err: "TypeError: sprint() takes 1 positional argument but 2 were given"},
		{text: "set('a', 'b')", err: "TypeError: set_func() got multiple values for argument 'match_line'"},
		{text: "set(foo=1)", err: "TypeError: set_func() got an unexpected keyword argument 'foo'"},
		{text: "item(item_index=0)", args: []interface{}{0}, literal: []bool{true}},
		{text: "resub(old='a', new='X')", args: []interface{}{"a", "X"}},
		{text: "resub('a', new='X', count=0)", args: []interface{}{"a", "X", 0}},
		{text: "equal(value='V')", args: []interface{}{"V"}, literal: []bool{true}},
		{text: "append(char='V')", args: []interface{}{"V"}},
		{text: "set(value='x')", args: []interface{}{"x"}, literal: []bool{true}},
		{text: "set('x', match_line='z')", args: []interface{}{"x"}},
		{text: "lookup(name='aux', add_field='f')", args: nil},
		{text: "contains('a', 'b')", args: []interface{}{"a", "b"}},
	} {
		c, err := call.Parse(tt.text)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tt.text, err)
		}
		b := Bind(c)
		if b == nil {
			t.Errorf("Bind(%q) = nil", tt.text)
			continue
		}
		if tt.err != "" {
			if b.Err == nil || b.Err.Error() != tt.err {
				t.Errorf("Bind(%q) error = %v, want %q", tt.text, b.Err, tt.err)
			}
			continue
		}
		if b.Err != nil {
			t.Errorf("Bind(%q) error = %v", tt.text, b.Err)
			continue
		}
		if !reflect.DeepEqual(b.Call.Args, tt.args) {
			t.Errorf("Bind(%q) args = %#v, want %#v", tt.text, b.Call.Args, tt.args)
		}
		for i, lit := range tt.literal {
			if lit && b.Call.Resolvable(i) {
				t.Errorf("Bind(%q) argument %d is resolvable, want literal", tt.text, i)
			}
		}
	}
	for _, name := range []string{"to", "IP", "default", "joinmatches", "upper"} {
		if Bind(&call.Call{Name: name}) != nil {
			t.Errorf("Bind(%s) is not nil: it isn't one of TTP's match functions", name)
		}
	}
}

func TestToIPForms(t *testing.T) {
	for _, tt := range []struct {
		value string
		args  []string
		want  string
		err   string
	}{
		{value: "10.0.0.1", want: "10.0.0.1"},
		{value: "10.0.0.1/24", want: "10.0.0.1/24"},
		{value: "10.0.0.1 255.255.255.0", want: "10.0.0.1/24"},
		{value: "10.0.0.1/255.255.255.0", want: "10.0.0.1/24"},
		{value: "10.0.0.1 0.0.0.255", want: "10.0.0.1/24"},
		{value: "2001:db8::1", want: "2001:db8::1"},
		{value: "2001:DB8:0::1 64", want: "2001:db8::1/64"},
		{value: "10.0.0.1 255.255.255.0", args: []string{"ipv4"}, want: "10.0.0.1/24"},
		{value: "2001:db8::1/64", args: []string{"ipv6"}, want: "2001:db8::1/64"},
		{value: "abc", err: "ValueError: 'abc' does not appear to be an IPv4 or IPv6 address"},
		{value: "10.0.0.1 abc", err: "ValueError: '10.0.0.1/abc' does not appear to be an IPv4 or IPv6 interface"},
		{value: "2001:db8::1", args: []string{"ipv4"}, err: "AddressValueError: Expected 4 octets in '2001:db8::1'"},
		{value: "2001:db8::1 64", args: []string{"ipv6"}, err: "AddressValueError: Only hex digits permitted in '1 64' in '2001:db8::1 64'"},
	} {
		got, err := toIP(tt.value, tt.args, nil)
		if tt.err != "" {
			if err == nil || err.Error() != tt.err {
				t.Errorf("to_ip(%q, %v) error = %v, want %q", tt.value, tt.args, err, tt.err)
			}
			continue
		}
		// to_ip returns an ipaddress object (#324); its str() is the text.
		if err != nil || pymethod.Str(got) != tt.want {
			t.Errorf("to_ip(%q, %v) = %v, %v, want %q", tt.value, tt.args, got, err, tt.want)
		}
	}
	if _, err := toIP(5, nil, nil); err == nil || err.Error() != "TypeError: argument of type 'int' is not iterable" {
		t.Errorf("to_ip(5) error = %v", err)
	}
}

// is_ip accepts what to_ip reads, IPv6 included (#290).
func TestIsIPForms(t *testing.T) {
	for _, tt := range []struct {
		value interface{}
		args  []string
		want  bool
	}{
		{"10.0.0.1", nil, true},
		{"2001:db8::1", nil, true},
		{"2001:db8::1/64", nil, true},
		{"fe80::1%eth0", nil, true},
		{"10.0.0.1 255.255.255.0", nil, true},
		{"10.0.0.300", nil, false},
		{"abc", nil, false},
		{"2001:db8::1", []string{"ipv4"}, false},
		{"2001:db8::1", []string{"ipv6"}, true},
		{5, nil, false},
	} {
		got, err := isIP(tt.value, tt.args, nil)
		if err != nil || got.(*ConditionResult).Condition != tt.want {
			t.Errorf("is_ip(%v, %v) = %v, %v, want %v", tt.value, tt.args, got, err, tt.want)
		}
	}
}

// to_float is Python's float(): ValueError for text it can't read,
// TypeError (which TTP catches) keeps the value (#318).
func TestToFloatPython(t *testing.T) {
	for _, tt := range []struct {
		value interface{}
		want  interface{}
		err   string
	}{
		{value: "1.5", want: 1.5},
		{value: " 1_000.5 ", want: 1000.5},
		{value: "١٢", want: 12.0},
		{value: "-INF", want: math.Inf(-1)},
		{value: int64(5), want: 5.0},
		{value: true, want: 1.0},
		{value: nil, want: nil},
		{value: []interface{}{"a"}, want: []interface{}{"a"}},
		{value: "abc", err: "ValueError: could not convert string to float: 'abc'"},
		{value: "0x10", err: "ValueError: could not convert string to float: '0x10'"},
		{value: "6.1.2", err: "ValueError: could not convert string to float: '6.1.2'"},
		{value: "1__0", err: "ValueError: could not convert string to float: '1__0'"},
	} {
		got, err := toFloat(tt.value, nil, nil)
		if tt.err != "" {
			if err == nil || err.Error() != tt.err {
				t.Errorf("to_float(%#v) error = %v, want %q", tt.value, err, tt.err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("to_float(%#v) = %#v, %v, want %#v", tt.value, got, err, tt.want)
		}
	}
}

// truncate keeps the first words, as TTP's truncate does.
func TestTruncateWords(t *testing.T) {
	for _, tt := range []struct {
		value string
		n     string
		want  string
	}{
		{"abc", "1", "abc"},
		{"a b c", "2", "a b"},
		{"a b c", "5", "a b c"},
		{"a b c", "-1", "a b"},
		{"a b c", "-5", ""},
		{"a b c", "True", "a"},
	} {
		got, err := truncate(tt.value, []string{tt.n}, nil)
		if err != nil || got != tt.want {
			t.Errorf("truncate(%q, %s) = %v, %v, want %q", tt.value, tt.n, got, err, tt.want)
		}
	}
	if _, err := truncate(int64(5), []string{"1"}, nil); err == nil || err.Error() != "AttributeError: 'int' object has no attribute 'split'" {
		t.Errorf("truncate(5) error = %v", err)
	}
}

func TestVoidAndRaise(t *testing.T) {
	got, _ := void("x", nil, nil)
	if r, ok := got.(*ConditionResult); !ok || r.Condition {
		t.Errorf("void = %#v, want a failed condition (#248)", got)
	}
	if _, err := raise("x", []string{"boom"}, nil); err == nil || err.Error() != "RuntimeError: boom" {
		t.Errorf("raise error = %v", err)
	}
	if _, err := raise("x", nil, nil); err == nil || err.Error() != "RuntimeError: " {
		t.Errorf("raise() error = %v", err)
	}
}
