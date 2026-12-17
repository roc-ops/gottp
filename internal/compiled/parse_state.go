package compiled

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/match"
	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/memlimit"
	"github.com/roc-ops/gottp/internal/yang"
)

// Per-parse state (#83).
//
// A Runtime is built once per compiled template and may be reused for many
// Parse calls, including concurrent ones. Everything a parse writes therefore
// lives on a shallow copy made by beginParse, never on the shared Runtime:
// the registries, compiled template and compile-time functions are shared
// read-only, while the fields reset below start fresh for every call.
//
// The dynamic-path cache follows Python TTP 0.10.1, which keeps
// dyn_path_cache on a _results_class created for every input it parses: a
// value matched in one input never names the path of a record from another.
// gottp walks groups first and inputs second, so a parse holds one
// PathResolver per input and usePathResolverFor selects it.

// lastParseResults holds the outputs callers read back after Parse through
// GetValidationResults and GetKeyFields. It is shared by a Runtime and all of
// its per-parse copies. When parses on one Runtime overlap, it holds the
// outputs of whichever finished last.
type lastParseResults struct {
	mu                sync.Mutex
	validationResults map[string]*yang.ValidationResult
	yangValidated     map[*compiler.CompiledGroup]bool
	keyFields         map[string][]string
}

func (l *lastParseResults) get() (map[string]*yang.ValidationResult, map[string][]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	validationResults, keyFields := l.validationResults, l.keyFields
	if validationResults == nil {
		validationResults = make(map[string]*yang.ValidationResult)
	}
	if keyFields == nil {
		keyFields = make(map[string][]string)
	}
	return validationResults, keyFields
}

// beginParse returns a private copy of r with fresh per-parse state.
func (r *Runtime) beginParse() *Runtime {
	run := *r
	run.validationResults = make(map[string]*yang.ValidationResult)
	run.yangValidated = make(map[*compiler.CompiledGroup]bool)
	run.yangCanon = mapTable[map[string]interface{}]{}
	run.yangHeld, run.yangOwnJobs, run.yangSavedIn = nil, nil, nil
	run.yangRestored, run.yangDynKeys, run.yangDynEntry, run.yangPathKeys, run.yangFormed, run.yangOwnDyn, run.yangOwnKeys = nil, nil, nil, nil, nil, nil, nil
	run.yangOwnDynAt, run.yangOwnSaved, run.yangStarKey, run.yangStarLit, run.yangOwnHeld = nil, nil, nil, nil, nil
	run.yangPutBack = mapTable[[]string]{}
	run.yangNull, run.nullChecks, run.nullCheckSeen = nil, nil, nil
	run.yangW, run.yangWOff = nil, false
	run.yangPlaces, run.yangPlaceOrder, run.yangCounted, run.yangInput, run.yangListInfo = nil, nil, nil, "", nil
	run.keyFields = make(map[string][]string)
	run.recordedVars = make(map[string]interface{})
	run.cerberus = &cerberusCache{}
	run.lookupOrders = &lookupOrderCache{}
	run.runtimeLookups = nil
	run.runtimeOrders = nil
	run.runtimeFunctions = nil
	run.pathResolvers = make(map[string]*PathResolver)
	run.pathResolver = NewPathResolver()
	run.matchCollector = NewMatchCollector()
	run.smObs = nil
	run.pipelines = nil
	run.parseVars = nil
	run.parseOptVars = nil
	run.parseLateVars = nil
	run.knownGetters = nil
	run.intKeys = nil
	run.keyOrder = nil
	run.templateResults = nil
	run.lookupTemplates = nil
	run.earlierResult = nil
	run.clearedInputs = false
	run.lastDatumVars = nil
	run.raised = &methodRaise{}
	run.starlarkModule = nil
	run.parseMacroLimits = macro.Limits{}
	run.parseBudget = nil
	run.parseShared = nil
	run.releaseParse = nil
	run.dictOrders = &dictOrderSet{}
	run.sharedCycle = false
	run.resultRoots = nil
	run.afterRoots = nil
	run.sharedCopies = match.NewSharedCopies(nil)
	return &run
}

// finishParse publishes run's outputs on r for GetValidationResults and
// GetKeyFields and drops the dict orders it recorded.
func (r *Runtime) finishParse(run *Runtime) {
	run.dictOrders.forget()
	r.publishParse(run)
}

// publishParse publishes run's outputs on r for GetValidationResults and
// GetKeyFields.
func (r *Runtime) publishParse(run *Runtime) {
	// Any checks after the save and "_" key checks still pending
	// (yang_aftersave.go, yang_nullkey.go).
	run.checkAfterSave(nil)
	run.checkNullKeys()
	if run.releaseParse != nil {
		run.releaseParse()
	}
	// One value can be checked by several groups' checks (#710).
	yang.DedupeResults(run.validationResults, run.canonOf)
	r.lastParse.mu.Lock()
	defer r.lastParse.mu.Unlock()
	r.lastParse.validationResults = run.validationResults
	r.lastParse.yangValidated = run.yangValidated
	r.lastParse.keyFields = run.keyFields
}

// usePathResolverFor makes inputName's dynamic-path cache the active one,
// creating it on first use. Only valid on a copy returned by beginParse.
func (r *Runtime) usePathResolverFor(inputName string) {
	pr, ok := r.pathResolvers[inputName]
	if !ok {
		pr = NewPathResolver()
		r.pathResolvers[inputName] = pr
	}
	r.pathResolver = pr
	r.datumKey = inputName
}

// ParseShared is the context and macro step budget (MacroLimits
// ParseTimeout and ParseSteps, #363) that the parses of one call share,
// so that a template's child templates and the outputs run after them
// count against one budget. The first parse that uses it makes them, from
// its ParseOptions.Context and its resolved limits; Release releases the
// context's timer. A ParseShared is used by one call at a time.
//
// The ParseTimeout clock stops while a ParseStream callback runs (pause
// and resume), so the time a caller takes with each record doesn't count.
type ParseShared struct {
	once   sync.Once
	budget *macro.ParseBudget
	cancel context.CancelCauseFunc

	// The ParseTimeout timer: it cancels the context with cause when it
	// fires. left is the time left while paused (paused > 0).
	mu       sync.Mutex
	timer    *time.Timer
	cause    error
	deadline time.Time
	left     time.Duration
	paused   int
}

// NewParseShared returns a new ParseShared.
func NewParseShared() *ParseShared { return &ParseShared{} }

// Release releases the shared context's resources. It may be called more
// than once, and on nil.
func (s *ParseShared) Release() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.timer != nil {
		s.timer.Stop()
	}
	s.mu.Unlock()
	s.budget.Meter().Stop()
	s.budget.Release()
	if s.cancel != nil {
		s.cancel(nil)
	}
}

// init makes the shared context and budget, once.
func (s *ParseShared) init(ctx context.Context, l macro.Limits) {
	s.once.Do(func() {
		if l.ParseTimeout > 0 || l.ParseMemory > 0 {
			if ctx == nil {
				ctx = context.Background()
			}
			ctx, s.cancel = context.WithCancelCause(ctx)
		}
		if l.ParseTimeout > 0 {
			s.cause = macro.ParseTimeoutError(l.ParseTimeout)
			s.deadline = time.Now().Add(l.ParseTimeout)
			s.timer = time.AfterFunc(l.ParseTimeout, func() { s.cancel(s.cause) })
		}
		// The parse's memory (#929): its ParseAlloc budget, and with a
		// ParseMemory a Meter that watches the heap and cancels the
		// parse's context when it goes over. The budget holds it, so a
		// parse without either costs nothing more.
		//
		// With the Sandbox there is always a Meter, with no budget when
		// ParseAlloc is off: its JavaScript checks (the Sandbox's limit of
		// arrays joined inside each other) run with it, and without them
		// goja's own join of an array that holds itself overflows the Go
		// stack and ends the process (#952 review r952n S1).
		var meter *memlimit.Meter
		if l.ParseAlloc > 0 || l.ParseMemory > 0 || l.Sandbox {
			alloc := l.ParseAlloc
			if alloc <= 0 && l.Sandbox {
				alloc = 1 << 60 // none in practice; the Meter adds an eighth
			}
			cancel := s.cancel
			meter = memlimit.Start(alloc, l.ParseMemory, func(err error) { cancel(err) })
		}
		s.budget = macro.NewParseBudget(ctx, l.ParseSteps, meter)
	})
}

// pause stops the ParseTimeout clock and the ParseMemory Meter until
// resume; pauses nest. On nil, or without either limit, it does nothing.
func (s *ParseShared) pause() {
	if s == nil || (s.timer == nil && s.budget.Meter() == nil) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused++
	if s.paused > 1 {
		return
	}
	s.budget.Meter().Pause()
	s.left = 0
	if s.timer == nil {
		return
	}
	if s.timer.Stop() {
		// Not fired yet: keep what is left. A timer that fired has
		// cancelled the context already.
		s.left = max(time.Until(s.deadline), 1)
	}
}

// resume starts the clock pause stopped again, with the time that was left.
func (s *ParseShared) resume() {
	if s == nil || (s.timer == nil && s.budget.Meter() == nil) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused--
	if s.paused > 0 {
		return
	}
	s.budget.Meter().Resume()
	if s.timer == nil || s.left <= 0 {
		return
	}
	s.deadline = time.Now().Add(s.left)
	s.timer.Reset(s.left)
}

// setParseBudget gives the parse its context and step budget: options'
// Shared one, else one of its own, which publishParse releases.
func (r *Runtime) setParseBudget(options *ParseOptions) {
	var ctx context.Context
	var sh *ParseShared
	if options != nil {
		ctx, sh = options.Context, options.Shared
	}
	if sh == nil {
		sh = NewParseShared()
		r.releaseParse = sh.Release
	}
	sh.init(ctx, r.callLimits())
	r.parseBudget = sh.budget
	r.parseShared = sh
}

// noteSharedCycle records that macro name made a dict the records share
// hold itself (#383, #396). Python TTP keeps such a dict, and the parse
// fails only if a result holds it: one saved already (checked here), or
// one saved later (runPipeline checks those).
func (r *Runtime) noteSharedCycle(name string) error {
	r.sharedCycle = true
	if r.resultRoots == nil {
		return nil
	}
	for _, v := range r.resultRoots() {
		if macro.HoldsItself(v) {
			return fmt.Errorf("group macro %s failed: a dict it made hold itself is in an earlier record: %w", name, macro.ErrCyclicResult)
		}
	}
	return nil
}

// parseErr returns the error of a parse whose context is done (#363):
// it wraps macro.ErrLimit and the context's error.
func (r *Runtime) parseErr() error {
	return r.parseBudget.Err()
}
