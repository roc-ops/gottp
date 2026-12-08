package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/yang"
)

// #741: a bound container's list is counted once every group and input
// has saved, per results root: each input's results with per_input (the
// default), the one shared result with per_template.

const lc741Module = `module t-lc {
  namespace "urn:t:lc";
  prefix l;
  container system {
    leaf name { type string; }
    list mport { key id; min-elements 2; max-elements 3; leaf id { type uint8; } }
  }
}`

const lc741Groups = `<group name="system" yang="t-lc:system">
host {{ name }}
</group>
<group name="system.mport.{{ id }}" yang="t-lc:system/mport">
port {{ id | to_int }}
</group>`

// lc741Counts parses inputs with tmpl and returns every error and warning
// about an entry count, as "group: field: message", each at no line.
func lc741Counts(t *testing.T, tmpl string, inputs gottp.Inputs) []string {
	t.Helper()
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(inputs, nil, &gottp.ParseOptions{
		EnableSourceMap: true,
		YANGModules:     &gottp.YANGModules{Modules: map[string]string{"t-lc": lc741Module}}})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for key, vr := range res.ValidationResults {
		for _, list := range [][]*yang.ValidationError{vr.Errors, vr.Warnings} {
			for _, e := range list {
				if !strings.Contains(e.Message, "-elements") {
					continue
				}
				if e.Line != 0 {
					t.Errorf("want no line on %q, got line %d", e.Message, e.Line)
				}
				out = append(out, key+": "+e.Field+": "+e.Message)
			}
		}
	}
	return out
}

func TestYANGCountAfterEveryGroupPerInput(t *testing.T) {
	// a holds two entries, valid; b one, too few in its own results.
	got := lc741Counts(t, lc741Groups, gottp.Inputs{"a": "host r1\nport 1\nport 2\n", "b": "host r2\nport 3\n"})
	if len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), "Field 'mport' has 1 entry, fewer than min-elements 2") {
		t.Errorf("want the too-few count of b, got %q", got)
	}
	for _, g := range got {
		if strings.Contains(g, "0 entries") || strings.Contains(g, "2 entries") {
			t.Errorf("want no count about a, got %q", got)
		}
	}
	got = lc741Counts(t, lc741Groups, gottp.Inputs{"a": "host r1\nport 1\nport 2\n", "b": "host r2\nport 3\nport 4\nport 5\nport 6\n"})
	if !strings.Contains(strings.Join(got, "\n"), "Field 'mport' has 4 entries, more than max-elements 3") {
		t.Errorf("want the too-many count of b, got %q", got)
	}
	got = lc741Counts(t, lc741Groups, gottp.Inputs{"a": "host r1\nport 1\nport 2\n", "b": "host r2\nport 3\nport 4\n"})
	if len(got) != 0 {
		t.Errorf("want no count finding, got %q", got)
	}
}

func TestYANGCountAfterEveryGroupPerTemplate(t *testing.T) {
	tmpl := `<template results="per_template">
` + lc741Groups + `
</template>`
	// One shared result: a's entry and b's make two.
	got := lc741Counts(t, tmpl, gottp.Inputs{"a": "host r1\nport 1\n", "b": "port 2\n"})
	if len(got) != 0 {
		t.Errorf("want no count finding, got %q", got)
	}
	got = lc741Counts(t, tmpl, gottp.Inputs{"a": "host r1\nport 1\n", "b": "port 2\nport 3\nport 4\n"})
	if !strings.Contains(strings.Join(got, "\n"), "Field 'mport' has 4 entries, more than max-elements 3") {
		t.Errorf("want the too-many count, got %q", got)
	}
	got = lc741Counts(t, tmpl, gottp.Inputs{"a": "host r1\n", "b": "port 2\n"})
	if !strings.Contains(strings.Join(got, "\n"), "Field 'mport' has 1 entry, fewer than min-elements 2") {
		t.Errorf("want the too-few count, got %q", got)
	}
}

// The counts are judged once (pruneCounts): its time grows linearly with
// the records, each of which lacks a list with min-elements.
func TestYANGCountPruneScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive; skipped in -short mode")
	}
	const mod = `module t-lcs {
  namespace "urn:t:lcs";
  prefix s;
  container system {
    list lim { key id; leaf id { type string; } list sub { key n; min-elements 1; leaf n { type string; } } }
  }
}`
	ct, err := gottp.CompileTemplate(`<group name="system.lim*" yang="t-lcs:system/lim">
la {{ id }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	const (
		smallRows   = 2500
		largeRows   = smallRows * 8
		maxSlowdown = 18.0
		maxLarge    = 20 * time.Second
	)
	opts := &gottp.ParseOptions{EnableSourceMap: true, YANGModules: &gottp.YANGModules{Modules: map[string]string{"t-lcs": mod}}}
	measure := func(rows, runs int) time.Duration {
		var sb strings.Builder
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&sb, "la a%d\n", i)
		}
		in := gottp.Inputs{"Default_Input": sb.String()}
		best := time.Duration(1<<62 - 1)
		for i := 0; i < runs; i++ {
			start := time.Now()
			res, err := ct.ParseWithValidation(in, nil, opts)
			if err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d < best {
				best = d
			}
			if i == 0 && rows == smallRows {
				n := 0
				for _, vr := range res.ValidationResults {
					for _, e := range vr.Errors {
						if strings.Contains(e.Message, "min-elements") {
							n++
						}
					}
				}
				if n != rows {
					t.Fatalf("want one count per record (%d), got %d", rows, n)
				}
			}
		}
		return best
	}
	ratio, small, large := bestScalingRatio(t, maxSlowdown, func() (time.Duration, time.Duration) {
		l := measure(largeRows, 2)
		return measure(smallRows, 3), l
	})
	t.Logf("%d rows: %v; %d rows: %v; ratio %.1f", smallRows, small, largeRows, large, ratio)
	if large > maxLarge {
		t.Errorf("%d rows took %v", largeRows, large)
	}
	if ratio > maxSlowdown {
		t.Errorf("%dx the rows took %.1fx the time", largeRows/smallRows, ratio)
	}
}
