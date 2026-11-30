package compiled

import (
	"sync"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/keyorder"
	"github.com/roc-ops/gottp/internal/variable"
)

// Key order of the results (#414): see package keyorder. The parse records
// each map of its results in ParseOptions.KeyOrder (Runtime.keyOrder) as
// it builds them; a compiled template's variables and lookups, which
// records hold copies of (a lookup's add_field, a default= dict, set),
// have the order their <vars> and <lookup> tags wrote them in, in a table
// built once per template (staticKeyOrder), which the parse's table reads
// as a parent.

// staticOrders caches a compiled template's staticKeyOrder.
type staticOrders struct {
	once sync.Once
	t    *keyorder.Table
}

// staticKeyOrder returns the key order of ct's variables and lookups,
// built once for the PipelineCache's template.
func (c *PipelineCache) staticKeyOrder(ct *compiler.CompiledTemplate) *keyorder.Table {
	if c == nil || ct == nil {
		return nil
	}
	c.orders.once.Do(func() { c.orders.t = buildStaticKeyOrder(ct) })
	return c.orders.t
}

// buildStaticKeyOrder records the written key order of ct's variables
// and lookups (compiler.CompiledTemplate.VarsKeyOrder and
// CompiledLookup.KeyOrder, TopKeyOrder).
func buildStaticKeyOrder(ct *compiler.CompiledTemplate) *keyorder.Table {
	t := keyorder.New()
	for name, v := range ct.Vars {
		recordWrittenOrder(t, v, ct.VarsKeyOrder.Var(name), nil)
	}
	for _, lk := range ct.Lookups {
		recordLookupOrder(t, lk.Data, lk.TopKeyOrder, lk.KeyOrder)
	}
	return t
}

// recordLookupOrder records the written order of a lookup table data:
// top that of its own keys, sub those of the dicts inside it.
func recordLookupOrder(t *keyorder.Table, data interface{}, top []string, sub variable.VarsOrder) {
	m, ok := data.(map[string]interface{})
	if !ok {
		return
	}
	if len(top) > 1 {
		t.Set(m, top)
	}
	for k, v := range m {
		recordWrittenOrder(t, v, sub.Var(k), nil)
	}
}

// recordWrittenOrder records the order order gives each dict in v, at its
// path from v.
func recordWrittenOrder(t *keyorder.Table, v interface{}, order variable.KeyOrder, path []interface{}) {
	if len(order) == 0 || len(path) > 100 {
		return
	}
	switch x := v.(type) {
	case map[string]interface{}:
		if keys, ok := order.Keys(path); ok {
			t.Set(x, keys)
		}
		for k, item := range x {
			switch item.(type) {
			case map[string]interface{}, []interface{}:
				recordWrittenOrder(t, item, order, append(path[:len(path):len(path)], k))
			}
		}
	case []interface{}:
		for i, item := range x {
			switch item.(type) {
			case map[string]interface{}, []interface{}:
				recordWrittenOrder(t, item, order, append(path[:len(path):len(path)], i))
			}
		}
	}
}

// NeedsKeyOrder reports whether a parse of ct shows its results' key
// order: ct has outputs (formatters and output functions that print or
// walk dicts) or macros (which see a dict's keys in order). Without them
// and without ParseOptions.KeyOrder a parse records none, which costs
// nothing; its results' dicts are then walked sorted, as the Go maps give
// no order.
func NeedsKeyOrder(ct *compiler.CompiledTemplate) bool {
	if ct == nil {
		return false
	}
	if len(ct.Outputs) > 0 || len(ct.Macros) > 0 {
		return true
	}
	for _, child := range ct.Templates {
		if NeedsKeyOrder(child) {
			return true
		}
	}
	return ct.Own != nil && NeedsKeyOrder(ct.Own)
}

// NeedsKeyOrder is NeedsKeyOrder of r's template.
func (r *Runtime) NeedsKeyOrder() bool { return NeedsKeyOrder(r.compiled) }

// startKeyOrder readies the parse's key order table, when it records one
// (ParseOptions.KeyOrder, or NeedsKeyOrder): it reads the template's
// variables' and lookups' written order, and the order
// ParseOptions.LookupKeyOrders gives the lookups the parse passes, and
// records the order of the copies the parse makes of them.
//
// With session set (ParseStream), the parse records through its own
// session (keyorder.Table.Session), so that it can drop the order of the
// maps that left its records as it goes (sweepStream); the order it sets
// up here (its lookups') stays.
func (r *Runtime) startKeyOrder(session bool) {
	if r.keyOrder == nil {
		if !NeedsKeyOrder(r.compiled) {
			return
		}
		r.keyOrder = keyorder.New()
	}
	if session && !r.keyOrder.InSession() {
		r.keyOrder = r.keyOrder.Session()
		defer r.keyOrder.Persist()
	}
	r.keyOrder.AddParent(r.shared.staticKeyOrder(r.compiled))
	for name, o := range r.runtimeOrders {
		if data, ok := r.runtimeLookups[name]; ok {
			recordLookupOrder(r.keyOrder, data, o.Top, o.Sub)
		}
	}
	ko := r.keyOrder
	r.sharedCopies.SetOnCopy(func(src, dst interface{}) { ko.CarryDeep(dst, src) })
}

// copyOrdered is a deep copy of v whose dicts keep v's key order.
func (r *Runtime) copyOrdered(v interface{}) interface{} {
	c := deepCopyValue(v)
	r.keyOrder.CarryDeep(c, v)
	return c
}

// sweepStream drops, in a stream (startKeyOrder with session), the key
// order of the maps the parse recorded that nothing it keeps reaches: the
// records fn had, the dicts a macro or a function replaced, the records a
// group dropped (#414). It keeps the maps reachable from live (the
// matches not yet assembled into a record), the parse's recorded
// variables (record()'s values, which later records read) and the dicts
// the parse shares between its records (match.SharedCopies), so the
// table stays as small as the stream's state.
func (r *Runtime) sweepStream(live ...interface{}) {
	if !r.keyOrder.InSession() || r.keyOrder.Logged() == 0 {
		return
	}
	if len(r.recordedVars) > 0 {
		live = append(live, r.recordedVars)
	}
	r.keyOrder.Sweep(r.sharedCopies.IsShared, live...)
}
