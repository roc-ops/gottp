package output

import "testing"

// PythonStr is Python's str(): a string inside a list or dict is quoted and
// escaped as repr() writes it, choosing " when the text holds ' and no ".
// The wants are Python 3.12's str() of each value (#265).
func TestPythonStrEscapesStrings(t *testing.T) {
	for _, tt := range []struct {
		v    interface{}
		want string
	}{
		{"it's", "it's"},
		{[]interface{}{"it's"}, `["it's"]`},
		{[]interface{}{`a"b'c`}, `['a"b\'c']`},
		{[]interface{}{`\`}, `['\\']`},
		{[]interface{}{"\x01\t\n"}, `['\x01\t\n']`},
		{[]interface{}{"é☃"}, `['é☃']`},
		{map[string]interface{}{"k'": []interface{}{nil, true, 1.0, 2, "x"}}, `{"k'": [None, True, 1.0, 2, 'x']}`},
		{map[string]interface{}{"ip": "1", "interface": "2"}, `{'interface': '2', 'ip': '1'}`},
	} {
		if got := PythonStr(tt.v); got != tt.want {
			t.Errorf("PythonStr(%#v) = %s, want %s", tt.v, got, tt.want)
		}
		want := tt.want
		if want == `{'interface': '2', 'ip': '1'}` {
			// A cell puts ip before interface, as TTP adds them for the
			// common interface/ip address template.
			want = `{'ip': '1', 'interface': '2'}`
		}
		if got := PyStr(tt.v); got != want {
			t.Errorf("PyStr(%#v) = %s, want %s", tt.v, got, want)
		}
	}
}
