package output

import (
	"testing"

	"github.com/roc-ops/gottp/internal/keyorder"
)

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
		// A dict whose order isn't recorded has its keys sorted in a
		// cell too.
		if got := PyStr(tt.v); got != tt.want {
			t.Errorf("PyStr(%#v) = %s, want %s", tt.v, got, tt.want)
		}
	}
}

// A dict's keys come in the results' order (#414).
func TestPythonStrKeyOrder(t *testing.T) {
	ko := keyorder.New()
	m := map[string]interface{}{"ip": "1", "interface": "2", "mask": "3"}
	ko.Set(m, []string{"ip", "mask", "interface"})
	v := []interface{}{m}
	if got, want := PythonStrOrdered(v, ko), `[{'ip': '1', 'mask': '3', 'interface': '2'}]`; got != want {
		t.Errorf("PythonStrOrdered = %s, want %s", got, want)
	}
	if got, want := pythonCellString(v, ko, nil), `[{'ip': '1', 'mask': '3', 'interface': '2'}]`; got != want {
		t.Errorf("pythonCellString = %s, want %s", got, want)
	}
}
