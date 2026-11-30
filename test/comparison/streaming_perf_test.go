//go:build prodbaseline

package comparison

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
)

func TestParseStream_NoRegression_Verbose(t *testing.T) {
	tmpl, err := os.ReadFile(filepath.Join(casaChassisB851, "show_cable_modem_verbose.ttp"))
	if err != nil {
		t.Fatal(err)
	}
	input, err := os.ReadFile(filepath.Join(prodCaptureRoot, "show_cable_modem_verbose.txt"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := gottp.CompileTemplate(string(tmpl))
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	inputs := gottp.Inputs{"Default_Input": string(input)}

	c.Parse(inputs, nil, nil)

	// The best of several runs of each, so one GC pause or a noisy
	// neighbour doesn't decide a 10% limit (#335).
	const runs = 5
	best := func(run func() error) time.Duration {
		b := time.Duration(1<<62 - 1)
		for i := 0; i < runs; i++ {
			t0 := time.Now()
			if err := run(); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(t0); d < b {
				b = d
			}
		}
		return b
	}
	parseTime := best(func() error {
		_, err := c.Parse(inputs, nil, nil)
		return err
	})
	streamTime := best(func() error {
		return c.ParseStream(inputs, nil, nil,
			func(m map[string]interface{}, sr [2]int, gp string) error { return nil })
	})

	ratio := float64(streamTime) / float64(parseTime)
	fmt.Printf("Parse=%v ParseStream=%v ratio=%.2f\n", parseTime, streamTime, ratio)

	const maxRatio = 1.10
	if ratio > maxRatio {
		t.Errorf("ParseStream is %.2fx slower than Parse (limit %.2fx)", ratio, maxRatio)
	}
}
