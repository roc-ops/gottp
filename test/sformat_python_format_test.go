package test

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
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

// Python formats {0.upper} (a method) and {0.__class__} as their repr,
// and {:c} of a surrogate as a str gottp can't hold: gottp fails the parse
// as unsupported, not with an exception Python TTP doesn't raise.
func TestSformatUnsupported(t *testing.T) {
	for _, tt := range []struct{ name, tpl, input, want string }{
		{"method", "<group name=\"g\">\nv {{ v | sformat(\"{0.upper}\") }}\n</group>", "v ab\n", `gottp can't format attribute "upper" of a str value`},
		{"dunder", "<group name=\"g\">\nv {{ v | sformat(\"{0.__class__}\") }}\n</group>", "v ab\n", `gottp can't format attribute "__class__" of a str value`},
		{"group method", "<group name=\"g\" sformat=\"'{x.upper}', y\">\nv {{ x }}\n</group>", "v ab\n", `gottp can't format attribute "upper" of a str value`},
		{"surrogate", "<group name=\"g\">\nv {{ v | to_int | sformat(\"{:c}\") }}\n</group>", "v 55296\n", "a lone surrogate code point (U+D800)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parsePython(t, tt.tpl, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one containing %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "Python TTP's parse fails") {
				t.Errorf("error = %v: Python TTP doesn't fail here", err)
			}
		})
	}
}

// A variable getter that finds nothing leaves the variable out of the
// group sformat's fields, as TTP's run_var_functions leaves it out of
// _ttp_["vars"], so the field isn't added; gottp used the getter's name.
func TestGroupSformatFalsyGetter(t *testing.T) {
	tpl := "<vars>\nhostname=\"gethostname\"\n</vars>\n<group name=\"g\" sformat=\"'{x}-{hostname}', y\">\nx {{ x }}\n</group>"
	for _, tt := range []struct{ input, want string }{
		{"x ab\n", `[[{"g":{"x":"ab"}}]]`},
		{"R1#show run\nx ab\n", `[[{"g":{"x":"ab","y":"ab-R1"}}]]`},
	} {
		res, err := parsePython(t, tpl, tt.input)
		if err != nil {
			t.Fatal(err)
		}
		if got := mustJSON(t, res); got != tt.want {
			t.Errorf("%q: result = %s, want %s", tt.input, got, tt.want)
		}
	}
}

// An unquoted format string works in gottp, but Python TTP evaluates it
// ({x} is a set, Gi{} isn't Python, {}-{} subtracts dicts) and fails: the
// compile warns.
func TestSformatUnquotedWarns(t *testing.T) {
	for _, s := range []string{`{x}, y`, `{x}-{x}, y`, `{x} {x}, y`,
		`Gi{}, y`, `{} {}, y`, `{}-{}, y`, `{}.{}, y`, `{}/1, y`, `{}%, y`, `vlan{}, y`, `vlan{x}, y`} {
		ct, err := gottp.CompileTemplate("<group name=\"g\" sformat=\"" + s + "\">\nx {{ x }}\n</group>")
		if err != nil {
			t.Fatal(err)
		}
		w := strings.Join(ct.GetWarnings(), "\n")
		if !strings.Contains(w, "not portable to Python TTP: the format string must be quoted") {
			t.Errorf("sformat=%q: warnings %q", s, w)
		}
	}
	for _, s := range []string{`Gi{}`, `{}/1`, `vlan{}`, `{}-{}`, `{}.{}`, `{} {}`} {
		ct, err := gottp.CompileTemplate("interface {{ x | sformat(" + s + ") }}")
		if err != nil {
			t.Fatalf("sformat(%s): %v", s, err)
		}
		w := strings.Join(ct.GetWarnings(), "\n")
		if !strings.Contains(w, "not portable to Python TTP: the format string must be quoted") {
			t.Errorf("sformat(%s): warnings %q", s, w)
		}
		if strings.Count(s, "{}") > 1 {
			continue // str.format fails: one argument, two fields
		}
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "interface 1\n"}, nil, nil)
		if err != nil {
			t.Fatalf("sformat(%s): %v", s, err)
		}
		if got, want := mustJSON(t, res), strings.ReplaceAll(s, "{}", "1"); !strings.Contains(got, want) {
			t.Errorf("sformat(%s): result %s, want it to hold %q", s, got, want)
		}
	}
	ct, err := gottp.CompileTemplate("<group name=\"g\" sformat=\"'{x}', y\">\nx {{ x }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	if w := ct.GetWarnings(); len(w) != 0 {
		t.Errorf("quoted: warnings %q", w)
	}
}
