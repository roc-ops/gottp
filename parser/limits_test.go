package parser_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/roc-ops/gottp/parser"
)

// Limits bound every parse a parser's checks run: a parse past
// ParseTimeout, or after Context is done, fails that sample, and Exceeded
// says a limit was hit.
func TestLimitsBoundEveryParse(t *testing.T) {
	f := fixture{template: ifTemplate, schema: ifSchema,
		samples:  map[string]string{"edge-1": ifSample},
		expected: map[string]string{"edge-1": ifOutput}}

	// No limit hit: the check passes and nothing is exceeded.
	p := f.load(t)
	p.Limits = &parser.Limits{ParseTimeout: time.Minute}
	if res, err := p.Check(); err != nil || !res.Passed || p.Limits.Exceeded() {
		t.Fatalf("Check with a generous limit: passed %v, exceeded %v, err %v", res != nil && res.Passed, p.Limits.Exceeded(), err)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, lim := range map[string]*parser.Limits{
		"timeout": {ParseTimeout: 50 * time.Millisecond},
		"context": {Context: cancelled},
	} {
		t.Run(name, func(t *testing.T) {
			slow := f
			slow.template = loopTemplate
			slow.schema = ""
			p := slow.load(t)
			p.Limits = lim
			res, err := p.Check()
			if err != nil {
				t.Fatal(err)
			}
			if res.Passed || !lim.Exceeded() {
				t.Fatalf("Check past a limit: passed %v, exceeded %v", res.Passed, lim.Exceeded())
			}
			if b, _ := json.Marshal(res); !strings.Contains(string(b), `"rule":"parse"`) {
				t.Errorf("no parse failure: %s", b)
			}

			p = slow.load(t)
			lim2 := parser.Limits{Context: lim.Context, ParseTimeout: lim.ParseTimeout}
			p.Limits = &lim2
			start := time.Now()
			if _, err := p.Captures([]byte(ifSample)); err == nil || !lim2.Exceeded() {
				t.Fatalf("Captures past a limit: err %v, exceeded %v", err, lim2.Exceeded())
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("Captures took %s", d)
			}
		})
	}
}

// loopTemplate's macro never returns.
const loopTemplate = "<macro>\ndef m(d):\n    while True:\n        pass\n</macro>\n<group name=\"interfaces*\" macro=\"m\">\n{{ name | re(\"Gi\\\\S+\") }} {{ ip | IP }} {{ status | WORD }}\n</group>\n"
