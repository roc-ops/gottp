package gottp

import (
	"strings"
	"testing"
)

// The match and group sformat run Python's str.format (#316, #371), so a
// format TTP's str.format raises on fails the parse with that exception.
// A KeyError is not among them: TTP's check_matches keeps the match's value
// for it, and the group sformat adds no field (the repros cover both).
// Checked against TTP 0.10.1; the repros can't hold an exception.
func TestSformatRaises(t *testing.T) {
	match := func(f string) string { return "<group name=\"g\">\nv {{ v | sformat(" + f + ") }}\n</group>" }
	group := func(f string) string { return "<group name=\"g\" sformat=\"" + f + ", y\">\nv {{ x }}\n</group>" }
	for _, tt := range []struct{ name, tpl, want string }{
		{"match format spec for another type", match(`"{:d}"`), "ValueError: Unknown format code 'd' for object of type 'str'"},
		{"match second positional field", match(`"{1}"`), "IndexError: Replacement index 1 out of range for positional args tuple"},
		{"match format not a string", match(`1`), "AttributeError: 'int' object has no attribute 'format'"},
		{"group positional field", group(`'{x}-{0}'`), "IndexError: Replacement index 0 out of range for positional args tuple"},
		{"group format spec for another type", group(`'{x:d}'`), "ValueError: Unknown format code 'd' for object of type 'str'"},
		{"group unknown conversion", group(`'{x!z}'`), "ValueError: Unknown conversion specifier z"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parsePython(t, tt.tpl, "v ab\n")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

// A KeyError raised while formatting with the record's values only is
// followed by a second try with the template's variables; a KeyError there
// too (an attribute of a missing name) adds no field, as in TTP.
func TestGroupSformatSecondKeyError(t *testing.T) {
	res, err := parsePython(t, "<group name=\"g\" sformat=\"'{x}-{y.z}', y\">\nv {{ x }}\n</group>", "v ab\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); got != `[[{"g":{"x":"ab"}}]]` {
		t.Errorf("result = %s", got)
	}
}
