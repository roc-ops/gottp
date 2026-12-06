package guard_test

import (
	"context"
	"testing"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// Options.Limits bound the field layer's parses: a parse past a limit is a
// problem that blocks, and the limits say they were hit.
func TestScanAndCheckOutputLimits(t *testing.T) {
	fsys := lib("", "<group name=\"x\">\nhost {{ hostname }}\n</group>\n", "host core-rtr1\n", "", nil)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	lim := &parser.Limits{Context: cancelled}
	res, err := guard.Scan(fsys, &guard.Options{Limits: lim})
	if _, blocked := guard.IsBlocked(err); err != nil && !blocked {
		t.Fatal(err)
	}
	if res.Passed || len(res.Problems) == 0 || !lim.Exceeded() {
		t.Fatalf("Scan past a limit: passed %v, problems %v, exceeded %v", res.Passed, res.Problems, lim.Exceeded())
	}

	report := `{"kind": "failure-report", "format_version": 1, "parser": {"path": "` + pdir + `", "platform": "Example OS", "software_version": "1.2(3)A", "command": "show interfaces", "command_stem": "show-interfaces"}, "template": "<group name=\"x\">\nhost {{ hostname }}\n</group>\n", "input": "host core-rtr1\n", "failures": []}`
	lim = &parser.Limits{Context: cancelled}
	res, err = guard.CheckOutputWithOptions(fsys, "response", []byte(report), &guard.Options{Limits: lim})
	if _, blocked := guard.IsBlocked(err); err != nil && !blocked {
		t.Fatal(err)
	}
	if res.Passed || !lim.Exceeded() {
		t.Fatalf("CheckOutput past a limit: passed %v, exceeded %v", res.Passed, lim.Exceeded())
	}
}
