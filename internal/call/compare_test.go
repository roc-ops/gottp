package call

import (
	"math"
	"math/big"
	"testing"
)

func TestCompareNumbers(t *testing.T) {
	big30, _ := new(big.Int).SetString("123456789012345678901234567890", 10)
	pow53p1 := int64(1<<53 + 1)
	cases := []struct {
		a, b interface{}
		want int
		ok   bool
	}{
		{1, 1, 0, true},
		{1, 2, -1, true},
		{true, 1, 0, true},
		{false, 0.0, 0, true},
		{big30, big30, 0, true},
		{big30, new(big.Int).Add(big30, big.NewInt(1)), -1, true},
		{big30, 1.2345678901234568e+29, 1, true}, // the float is ...677877719597056
		{1.2345678901234568e+29, big30, -1, true},
		{pow53p1, float64(1 << 53), 1, true}, // Python: 2**53+1 != 2.0**53
		{int64(5), 5.0, 0, true},
		{uint64(math.MaxUint64), new(big.Int).SetUint64(math.MaxUint64), 0, true},
		{big30, math.Inf(1), -1, true},
		{big30, math.Inf(-1), 1, true},
		{1, math.NaN(), 0, false},
		{"1", 1, 0, false},
		{nil, 0, 0, false},
	}
	for _, tc := range cases {
		got, ok := Compare(tc.a, tc.b)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("Compare(%v, %v) = %d, %v; want %d, %v", tc.a, tc.b, got, ok, tc.want, tc.ok)
		}
	}
	if !Equal(big30, new(big.Int).Set(big30)) || Equal(big30, "123456789012345678901234567890") {
		t.Error("Equal of *big.Int")
	}
}
