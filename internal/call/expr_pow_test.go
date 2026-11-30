package call

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestFloatPowMatchesPython: every float power gottp gives is Python's
// (testdata/pow_cases.txt, written by powcases.py), and the ones it
// refuses, as their last digit depends on the platform's pow, are few.
func TestFloatPowMatchesPython(t *testing.T) {
	f, err := os.Open("testdata/pow_cases.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n, refused := 0, 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Fields(sc.Text())
		x, _ := strconv.ParseFloat(p[0], 64)
		y, _ := strconv.ParseFloat(p[1], 64)
		n++
		r, err := floatPow(x, y)
		switch {
		case err != nil && err == errPowPlatform:
			refused++
		case err != nil:
			if p[2] != "ERR" {
				t.Errorf("%v ** %v: Python gives %s, gottp fails: %v", x, y, p[2], err)
			}
		case p[2] == "ERR":
			t.Errorf("%v ** %v: Python fails, gottp gives %v", x, y, r)
		default:
			if w, _ := strconv.ParseFloat(p[2], 64); r.(float64) != w {
				t.Errorf("%v ** %v: Python gives %s, gottp %v", x, y, p[2], r)
			}
		}
	}
	if n < 3000 || refused > n/10 {
		t.Errorf("%d cases, %d refused", n, refused)
	}
}

// TestFloatPowExact: a power whose exact value is a float is that float.
func TestFloatPowExact(t *testing.T) {
	for _, c := range []struct{ x, y, want float64 }{
		{9, 0.5, 3}, {2, 10, 1024}, {0.5, 3, 0.125}, {4, -0.5, 0.5}, {10, 22, 1e22}, {0.5, 1074, 5e-324}, {2, -1074, 5e-324},
	} {
		r, err := floatPow(c.x, c.y)
		if err != nil || r.(float64) != c.want {
			t.Errorf("%v ** %v = %v, %v; want %v", c.x, c.y, r, err, c.want)
		}
	}
}
