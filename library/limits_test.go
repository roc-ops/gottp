package library_test

import (
	"context"
	"testing"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// TestOptions.Limits bound every parse the run's checks make.
func TestTestLimits(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	lim := &parser.Limits{Context: cancelled}
	res, err := library.Test(goodLibrary(), &library.TestOptions{Limits: lim})
	if err != nil {
		t.Fatal(err)
	}
	if res.Passed || !lim.Exceeded() {
		t.Fatalf("a run past a limit: passed %v, exceeded %v", res.Passed, lim.Exceeded())
	}
	lim = &parser.Limits{Context: context.Background()}
	if _, err := library.Test(goodLibrary(), &library.TestOptions{Limits: lim}); err != nil || lim.Exceeded() {
		t.Fatalf("a run within its limits: exceeded %v, err %v", lim.Exceeded(), err)
	}
}
