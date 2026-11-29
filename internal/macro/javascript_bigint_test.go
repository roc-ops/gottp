package macro

import (
	"math/big"
	"testing"
)

// An int beyond int64 reaches a JS macro as a number (rounded to float64),
// as it did when gottp read such ints as float64, not as a string.
func TestJavaScriptWideIntIsNumber(t *testing.T) {
	engine := NewJavaScriptEngine()
	if err := engine.RegisterMacro("kind", "function kind(d) { return typeof d.n + ' ' + (d.n > 1e29) + ' ' + typeof d.u; }"); err != nil {
		t.Fatal(err)
	}
	n, _ := new(big.Int).SetString("123456789012345678901234567890", 10)
	got, err := engine.ExecuteMacro("kind", map[string]interface{}{"n": n, "u": uint64(1 << 63)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "number true number" {
		t.Errorf("got %v, want \"number true number\"", got)
	}
}
