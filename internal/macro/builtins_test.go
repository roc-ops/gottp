package macro

import (
	"bytes"
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// evalPy evaluates a Starlark expression with the Python built-ins (#203).
func evalPy(t *testing.T, expr string) (starlark.Value, error) {
	t.Helper()
	thread := &starlark.Thread{Name: "test"}
	return starlark.EvalOptions(syntax.LegacyFileOptions(), thread, "<expr>", expr, PythonBuiltins())
}

// TestPythonBuiltins checks each built-in against what Python 3.12
// returns: the value's repr, type included (2 is an int, 2.0 a float).
func TestPythonBuiltins(t *testing.T) {
	tests := []struct{ expr, want string }{
		// round(x) is an int, half to even
		{`round(2.5)`, `2`}, {`round(3.5)`, `4`}, {`round(-2.5)`, `-2`}, {`round(0.5)`, `0`},
		{`round(-0.5)`, `0`}, {`round(1.4999999999999999)`, `2`}, {`round(2.675)`, `3`},
		{`round(1e20)`, `100000000000000000000`}, {`round(7)`, `7`}, {`round(True)`, `1`},
		{`round(2.5, None)`, `2`}, {`round(number=2.5)`, `2`},
		// round(float, n) is a float, from the exact binary value
		{`round(2.675, 2)`, `2.67`}, {`round(1.005, 2)`, `1.0`}, {`round(0.125, 2)`, `0.12`},
		{`round(0.375, 2)`, `0.38`}, {`round(0.25, 1)`, `0.2`}, {`round(0.35, 1)`, `0.3`},
		{`round(-0.05, 1)`, `-0.1`}, {`round(2.5, 0)`, `2.0`}, {`round(-0.4, 0)`, `-0.0`},
		{`round(1234.5678, -2)`, `1200.0`}, {`round(1250.0, -2)`, `1200.0`}, {`round(1350.0, -2)`, `1400.0`},
		{`round(5.0, -1)`, `0.0`}, {`round(-5.0, -1)`, `-0.0`}, {`round(15.0, -1)`, `20.0`},
		{`round(0.1, 400)`, `0.1`}, {`round(123.0, -400)`, `0.0`}, {`round(-123.0, -400)`, `-0.0`},
		{`round(float("inf"), 2)`, `+inf`}, {`round(5e-324, 400)`, `5e-324`}, {`round(5e-324, 323)`, `0.0`},
		{`round(1.7976931348623157e308, 2)`, `1.7976931348623157e+308`},
		{`round(2.5, ndigits=0)`, `2.0`},
		{`round(5.5, -pow(10, 24))`, `0.0`}, {`round(-5.5, -pow(10, 24))`, `-0.0`}, {`round(5.5, pow(10, 24))`, `5.5`},
		// map and filter iterate a string's characters, as Python does
		{`"".join(filter(lambda c: c.isdigit(), "a1b2"))`, `"12"`}, {`map(lambda c: c, "abc")`, `["a", "b", "c"]`},
		{`filter(None, "a b")`, `["a", " ", "b"]`}, {`map(lambda a, b: a + b, "ab", "xyz")`, `["ax", "by"]`},
		// round(int, n) is an int
		{`round(15, -1)`, `20`}, {`round(25, -1)`, `20`}, {`round(-25, -1)`, `-20`}, {`round(-35, -1)`, `-40`},
		{`round(149, -2)`, `100`}, {`round(150, -2)`, `200`}, {`round(250, -2)`, `200`}, {`round(7, 2)`, `7`},
		{`round(5, -1)`, `0`}, {`round(5, -100)`, `0`}, {`round(99, -2)`, `100`}, {`round(True, 2)`, `1`},
		{`round(123456789012345678901234567890, -10)`, `123456789012345678900000000000`},
		// isinstance
		{`isinstance("a", str)`, `True`}, {`isinstance(1, int)`, `True`}, {`isinstance(True, int)`, `True`},
		{`isinstance(1, bool)`, `False`}, {`isinstance(1, float)`, `False`}, {`isinstance(1.0, float)`, `True`},
		{`isinstance([], list)`, `True`}, {`isinstance((), tuple)`, `True`}, {`isinstance({}, dict)`, `True`},
		{`isinstance([], (str, (int, list)))`, `True`}, {`isinstance(None, (str, int))`, `False`},
		{`isinstance(1, ())`, `False`}, {`isinstance(1, (int, len))`, `True`}, {`isinstance(set(), set)`, `True`},
		// sum
		{`sum([1, 2, 3])`, `6`}, {`sum([1, 2], 10)`, `13`}, {`sum([1, 2], start=10)`, `13`}, {`sum([])`, `0`},
		{`sum([0.1] * 10)`, `1.0`}, {`sum([1, 0.1, 0.2, 0.3])`, `1.6`}, {`sum([0.1, True, 0.2])`, `1.3`},
		{`sum([True, True])`, `2`}, {`sum([[1], [2]], [])`, `[1, 2]`}, {`sum(((1,), (2,)), ())`, `(1, 2)`},
		{`sum([1e100, 1.0, -1e100, 1.0])`, `2.0`}, {`sum([0.1, 0.2], 0.0)`, `0.30000000000000004`},
		{`sum([-0.0])`, `0.0`}, {`sum([-0.0], -0.0)`, `-0.0`},
		// map and filter return lists
		{`map(lambda x: x * 2, [1, 2])`, `[2, 4]`}, {`map(lambda a, b: a + b, [1, 2, 3], [10, 20])`, `[11, 22]`},
		{`map(str, [])`, `[]`}, {`map(None, [])`, `[]`},
		{`filter(None, [0, 1, "", "a", None])`, `[1, "a"]`}, {`filter(lambda x: x > 1, (1, 2, 3))`, `[2, 3]`},
		// bin, oct, hex
		{`bin(5)`, `"0b101"`}, {`bin(-5)`, `"-0b101"`}, {`bin(0)`, `"0b0"`}, {`bin(True)`, `"0b1"`},
		{`oct(8)`, `"0o10"`}, {`hex(255)`, `"0xff"`}, {`hex(-255)`, `"-0xff"`}, {`hex(1 << 70)`, `"0x400000000000000000"`},
		// divmod
		{`divmod(7, 2)`, `(3, 1)`}, {`divmod(-7, 2)`, `(-4, 1)`}, {`divmod(7, -2)`, `(-4, -1)`}, {`divmod(-7, -2)`, `(3, -1)`},
		{`divmod(1, 0.1)`, `(9.0, 0.09999999999999995)`}, {`divmod(7.5, -2)`, `(-4.0, -0.5)`}, {`divmod(-0.0, 1)`, `(-0.0, 0.0)`},
		{`divmod(True, 2)`, `(0, 1)`},
		// pow
		{`pow(2, 10)`, `1024`}, {`pow(2, -2)`, `0.25`}, {`pow(2.5, 2)`, `6.25`}, {`pow(-8, 3)`, `-512`},
		{`pow(3, 4, 7)`, `4`}, {`pow(2, 3, -5)`, `-2`}, {`pow(-2, 3, 5)`, `2`}, {`pow(2, -1, 5)`, `3`}, {`pow(5, 2, 1)`, `0`},
		{`pow(True, 2)`, `1`}, {`pow(-8.0, 2.0)`, `64.0`}, {`pow(base=2, exp=3)`, `8`},
	}
	for _, tt := range tests {
		got, err := evalPy(t, tt.expr)
		if err != nil {
			t.Errorf("%s: error %v, want %s", tt.expr, err, tt.want)
			continue
		}
		if got.String() != tt.want {
			t.Errorf("%s = %s, want %s", tt.expr, got, tt.want)
		}
	}
}

// TestPythonBuiltinsErrors checks the errors, worded as Python's.
func TestPythonBuiltinsErrors(t *testing.T) {
	tests := []struct{ expr, want string }{
		{`round("a")`, `TypeError: type str doesn't define __round__ method`},
		{`round(None)`, `TypeError: type NoneType doesn't define __round__ method`},
		{`round(1.5, 1.0)`, `TypeError: 'float' object cannot be interpreted as an integer`},
		{`round(float("inf"))`, `OverflowError: cannot convert float infinity to integer`},
		{`round(float("nan"))`, `ValueError: cannot convert float NaN to integer`},
		{`round(1.7976931348623157e308, -308)`, `OverflowError: rounded value too large to represent`},
		{`isinstance(1)`, `TypeError: isinstance expected 2 arguments, got 1`},
		{`isinstance(1, "str")`, `TypeError: isinstance() arg 2 must be a type, a tuple of types, or a union`},
		{`isinstance(1, (len, int))`, `TypeError: isinstance() arg 2 must be a type`},
		{`sum(["a"], "")`, `TypeError: sum() can't sum strings [use ''.join(seq) instead]`},
		{`sum(["a"])`, `TypeError: unsupported operand type(s) for +: 'int' and 'str'`},
		{`sum([1], 2, start=3)`, `TypeError: sum() takes at most 2 arguments (3 given)`},
		{`sum(1)`, `TypeError: 'int' object is not iterable`},
		{`map(len)`, `TypeError: map() must have at least two arguments`},
		{`map(None, [1])`, `TypeError: 'NoneType' object is not callable`},
		{`filter(1)`, `TypeError: filter expected 2 arguments, got 1`},
		{`bin(1.0)`, `TypeError: 'float' object cannot be interpreted as an integer`},
		{`hex("1")`, `TypeError: 'str' object cannot be interpreted as an integer`},
		{`bin()`, `TypeError: bin() takes exactly one argument (0 given)`},
		{`divmod(7, 0)`, `ZeroDivisionError: integer division or modulo by zero`},
		{`divmod(7.0, 0)`, `ZeroDivisionError: float divmod()`},
		{`divmod("a", 1)`, `TypeError: unsupported operand type(s) for divmod(): 'str' and 'int'`},
		{`pow(0, -1)`, `ZeroDivisionError: 0.0 cannot be raised to a negative power`},
		{`pow(2, 3, 0)`, `ValueError: pow() 3rd argument cannot be 0`},
		{`pow(2.0, 3, 5)`, `TypeError: pow() 3rd argument not allowed unless all arguments are integers`},
		{`pow(2, -1, 4)`, `ValueError: base is not invertible for the given modulus`},
		{`pow(10.0, 400)`, `OverflowError: (34, 'Result too large')`},
		{`pow(-8, 0.5)`, `ValueError: pow() of a negative number to a fractional power`},
	}
	for _, tt := range tests {
		got, err := evalPy(t, tt.expr)
		if err == nil {
			t.Errorf("%s = %s, want error %q", tt.expr, got, tt.want)
			continue
		}
		if !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error %q, want %q", tt.expr, err, tt.want)
		}
	}
}

// TestPythonBuiltinsDontShadowStarlark checks no built-in replaces one
// Starlark has, but str and repr (#233, #332), len (#341), type and print
// (#367), the type built-ins, which are type objects (#367), and sorted,
// min, max, abs and range, which order or read a bool as an int (#416).
func TestPythonBuiltinsDontShadowStarlark(t *testing.T) {
	for name, v := range PythonBuiltins() {
		switch name {
		case "str", "repr", "len", "type", "print", "sorted", "min", "max", "abs", "range":
			continue
		}
		if _, ok := v.(*pyTypeObj); ok && typeBuiltins[name] {
			continue
		}
		if _, ok := starlark.Universe[name]; ok {
			t.Errorf("%s shadows Starlark's built-in", name)
		}
	}
	e := NewStarlarkEngine()
	if _, ok := e.predeclared["round"]; !ok {
		t.Error("the engine doesn't predeclare round")
	}
}

// roundCases are float rounding cases: halves at every scale, decimals
// that are just off a half in binary, and random floats.
func roundCases() (xs []float64, ns []int) {
	for k := -2000; k <= 2000; k++ {
		xs = append(xs, float64(k)/1000, float64(k)/8, float64(k)+0.5, float64(k)*1.005)
	}
	xs = append(xs, 2.675, 1.005, 0.285, 1.115, 8.345, 1e15+0.5, 4503599627370495.5,
		1e22, 1e-300, 5e-324, 1.7976931348623157e308, 123456.789e10, 0.1, 0.7, 2.5e-5)
	rng := rand.New(rand.NewSource(203))
	for i := 0; i < 3000; i++ {
		xs = append(xs, (rng.Float64()-0.5)*math.Pow(10, float64(rng.Intn(40)-20)))
		xs = append(xs, math.Float64frombits(rng.Uint64()))
	}
	return xs, []int{-310, -20, -5, -2, -1, 0, 1, 2, 3, 5, 10, 15, 17, 20, 50, 300, 320, 330}
}

// TestRoundFloatDifferential compares round(x, n) for thousands of floats
// with CPython's (GOTTP_PYTHON).
func TestRoundFloatDifferential(t *testing.T) {
	py := os.Getenv("GOTTP_PYTHON")
	if py == "" {
		t.Skip("GOTTP_PYTHON is not set: the round differential test needs Python 3.12")
	}
	xs, ns := roundCases()
	var in []string
	for _, x := range xs {
		if !math.IsNaN(x) {
			in = append(in, strconv.FormatFloat(x, 'g', -1, 64))
		}
	}
	input, _ := json.Marshal(map[string]any{"xs": in, "ns": ns})
	script := `
import json, sys
d = json.load(sys.stdin)
out = []
for s in d["xs"]:
    x = float(s)
    row = [repr(round(x))] if x == x and abs(x) != float("inf") else ["-"]
    for n in d["ns"]:
        try:
            row.append(repr(round(x, n)))
        except OverflowError:
            row.append("OverflowError")
    out.append(row)
json.dump(out, sys.stdout)
`
	cmd := exec.Command(py, "-I", "-c", script)
	cmd.Stdin = bytes.NewReader(input)
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	var want [][]string
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	fails := 0
	for i, s := range in {
		x, _ := strconv.ParseFloat(s, 64)
		check := func(expr string, got starlark.Value, err error, want string) {
			var g string
			switch {
			case err == nil && sameAsPy(got, want):
				return
			case err == nil:
				g = got.String()
			case strings.HasPrefix(err.Error(), "OverflowError"):
				g = "OverflowError"
			default:
				g = err.Error()
			}
			if g != want && fails < 20 {
				fails++
				t.Errorf("%s = %s, Python %s", expr, g, want)
			}
		}
		if want[i][0] != "-" {
			got, err := pyRound(nil, starlark.NewBuiltin("round", nil), starlark.Tuple{starlark.Float(x)}, nil)
			check("round("+s+")", got, err, want[i][0])
		}
		for j, n := range ns {
			got, err := roundFloat(x, starlark.MakeInt(n))
			check("round("+s+", "+strconv.Itoa(n)+")", got, err, want[i][j+1])
		}
	}
}

// sameAsPy reports whether v is the value Python's repr want stands for:
// the same int, or the same float bits (so -0.0 isn't 0.0).
func sameAsPy(v starlark.Value, want string) bool {
	f, ok := v.(starlark.Float)
	if !ok {
		return v.String() == want
	}
	w, err := strconv.ParseFloat(want, 64)
	return err == nil && math.Float64bits(float64(f)) == math.Float64bits(w)
}
