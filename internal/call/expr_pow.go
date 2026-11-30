package call

import (
	"math"
	"math/big"
	"sync"
)

// Python's float ** float calls the C library's pow, whose last digit
// differs between platforms: glibc's (and musl's) is within 0.52 ULP of the
// exact result, macOS's within about 0.505 ULP, and neither is always the
// correctly rounded float. So gottp computes the exact power to hundreds of
// bits and gives the nearest float only when the exact value is within
// powMaxULP of it, where every such pow gives that float too; nearer
// halfway between two floats, Python's result depends on the platform, and
// gottp refuses (#272).

// powMaxULP is 1 - 0.52: an exact value nearer than this to a float is
// further than 0.52 ULP from every other float.
const powMaxULP = 0.48

// powPrec is the precision of the exact power: far more bits than the
// error analysis needs (a 2^-300 relative error is 2^-247 ULP).
const powPrec = 448

var (
	ln2Once sync.Once
	ln2Big  *big.Float
)

func bigLn2() *big.Float {
	ln2Once.Do(func() {
		third := new(big.Float).SetPrec(powPrec+64).Quo(big.NewFloat(1), big.NewFloat(3))
		ln2Big = bigAtanh(third, powPrec+64)
		ln2Big.Mul(ln2Big, big.NewFloat(2))
	})
	return ln2Big
}

// bigAtanh is atanh(z) = z + z^3/3 + z^5/5 + ... for |z| <= 1/3.
func bigAtanh(z *big.Float, prec uint) *big.Float {
	sum := new(big.Float).SetPrec(prec).Set(z)
	z2 := new(big.Float).SetPrec(prec).Mul(z, z)
	pow := new(big.Float).SetPrec(prec).Set(z)
	term := new(big.Float).SetPrec(prec)
	for k := int64(3); ; k += 2 {
		pow.Mul(pow, z2)
		term.Quo(pow, new(big.Float).SetPrec(prec).SetInt64(k))
		if term.Sign() == 0 || term.MantExp(nil)-sum.MantExp(nil) < -int(prec)-8 {
			return sum
		}
		sum.Add(sum, term)
	}
}

// bigLog is ln(x) for a finite x > 0.
func bigLog(x float64, prec uint) *big.Float {
	frac, exp := math.Frexp(x) // x = frac * 2^exp, frac in [0.5, 1)
	f := new(big.Float).SetPrec(prec).SetFloat64(frac)
	if frac < math.Sqrt2/2 {
		f.SetMantExp(f, 1)
		exp--
	}
	// ln f = 2 atanh((f-1)/(f+1)), |(f-1)/(f+1)| < 0.18.
	one := new(big.Float).SetPrec(prec).SetInt64(1)
	num := new(big.Float).SetPrec(prec).Sub(f, one)
	den := new(big.Float).SetPrec(prec).Add(f, one)
	z := new(big.Float).SetPrec(prec).Quo(num, den)
	r := bigAtanh(z, prec)
	r.Mul(r, big.NewFloat(2))
	e := new(big.Float).SetPrec(prec).SetInt64(int64(exp))
	e.Mul(e, bigLn2())
	return r.Add(r, e)
}

// bigExp is e^t for |t| < 2000.
func bigExp(t *big.Float, prec uint) *big.Float {
	ln2 := bigLn2()
	kf := new(big.Float).SetPrec(prec).Quo(t, ln2)
	k, _ := kf.Float64()
	ki := int64(math.Round(k))
	r := new(big.Float).SetPrec(prec).Mul(new(big.Float).SetPrec(prec).SetInt64(ki), ln2)
	r.Sub(t, r) // |r| <= ln2/2
	const halvings = 10
	r.SetMantExp(r, -halvings)
	// Taylor series of e^r.
	sum := new(big.Float).SetPrec(prec).SetInt64(1)
	term := new(big.Float).SetPrec(prec).SetInt64(1)
	for n := int64(1); ; n++ {
		term.Mul(term, r)
		term.Quo(term, new(big.Float).SetPrec(prec).SetInt64(n))
		if term.Sign() == 0 || term.MantExp(nil) < -int(prec)-8 {
			break
		}
		sum.Add(sum, term)
	}
	for i := 0; i < halvings; i++ {
		sum.Mul(sum, sum)
	}
	return sum.SetMantExp(sum, int(ki))
}

// bigPowInt is x^n for n >= 0, by squaring.
func bigPowInt(x float64, n uint64, prec uint) *big.Float {
	result := new(big.Float).SetPrec(prec).SetInt64(1)
	base := new(big.Float).SetPrec(prec).SetFloat64(x)
	for ; n > 0; n >>= 1 {
		if n&1 == 1 {
			result.Mul(result, base)
		}
		if n > 1 {
			base.Mul(base, base)
		}
	}
	return result
}

var errPowPlatform = unsupportedErr("a float power whose exact value is nearly halfway between two floats, or is an inexact subnormal: Python's result depends on the platform's C library (pow)")

// exactPow is Python's pow(x, y) for a finite x > 0 other than 1 and a
// finite y other than 0, when every platform's pow gives the same float.
func exactPow(x, y float64) (float64, error) {
	est := y * math.Log2(x)
	switch {
	case est > 1100:
		return 0, pyErr("OverflowError", "(34, 'Numerical result out of range')")
	case est < -1100:
		return 0, nil // underflows to 0 everywhere
	}
	var v *big.Float
	if y == math.Trunc(y) && math.Abs(y) <= 1<<62 {
		v = bigPowInt(x, uint64(math.Abs(y)), powPrec)
		if y < 0 {
			v.Quo(new(big.Float).SetPrec(powPrec).SetInt64(1), v)
		}
	} else {
		t := bigLog(x, powPrec)
		t.Mul(t, new(big.Float).SetPrec(powPrec).SetFloat64(y))
		v = bigExp(t, powPrec)
	}
	r, _ := v.Float64()
	switch {
	case math.IsInf(r, 0):
		return 0, pyErr("OverflowError", "(34, 'Numerical result out of range')")
	case r == 0:
		if v.MantExp(nil) < -1076 {
			return 0, nil // under half the least subnormal: 0 everywhere
		}
		return 0, errPowPlatform
	case r < 0x1p-1022:
		// A subnormal: only an exact one is the same everywhere.
		if v.Cmp(new(big.Float).SetFloat64(r)) != 0 {
			return 0, errPowPlatform
		}
		return r, nil
	}
	// d: the exact value's distance from r in units of the spacing of
	// floats on its side of r.
	frac, exp := math.Frexp(r)
	ulp := math.Ldexp(1, exp-53)
	diff := new(big.Float).SetPrec(powPrec).Sub(v, new(big.Float).SetFloat64(r))
	if diff.Sign() < 0 && frac == 0.5 {
		ulp /= 2 // below a power of two, floats are twice as dense
	}
	diff.Abs(diff)
	diff.Quo(diff, new(big.Float).SetFloat64(ulp))
	if d, _ := diff.Float64(); d >= powMaxULP {
		return 0, errPowPlatform
	}
	return r, nil
}
