package parser

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/roc-ops/gottp"
)

// Limits bound the parses a Parser's methods run (Check, Parse, Gate1,
// Gate2, InferSchema, Captures), over and above the Sandbox option's own
// macro limits. A parse that runs past a limit fails as a parse fails: in
// Check it is a parse failure of that sample, and Captures returns its
// error. Exceeded tells a limit hit apart from a template that fails.
//
// One Limits may serve several parsers, also concurrently; pass a pointer,
// and don't copy it after use.
type Limits struct {
	// Context, when not nil, cancels every parse once it is done.
	Context context.Context
	// ParseTimeout, when more than 0, is the longest one parse of one
	// sample may run, in place of the Sandbox option's 30 s
	// (gottp.MacroLimits.ParseTimeout).
	ParseTimeout time.Duration

	exceeded atomic.Bool
}

// Exceeded reports whether a parse ran past ParseTimeout or was cancelled
// by Context (or a macro call ran past its own time limit).
func (l *Limits) Exceeded() bool { return l != nil && l.exceeded.Load() }

// parseOptions sets opts' context and parse timeout from l.
func (l *Limits) parseOptions(opts *gottp.ParseOptions) *gottp.ParseOptions {
	if l == nil {
		return opts
	}
	if opts == nil {
		opts = &gottp.ParseOptions{}
	}
	opts.Context = l.Context
	if l.ParseTimeout > 0 {
		opts.MacroLimits = &gottp.MacroLimits{ParseTimeout: l.ParseTimeout}
	}
	return opts
}

// note records a parse error that is a limit hit.
func (l *Limits) note(err error) {
	if l == nil || err == nil {
		return
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		l.exceeded.Store(true)
	}
}
