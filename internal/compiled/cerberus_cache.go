package compiled

import (
	"errors"
	"fmt"
	"reflect"
	"sync"

	"github.com/roc-ops/gottp/internal/cerberus"
	"github.com/roc-ops/gottp/internal/variable"
)

// cerberusCache holds the Cerberus schemas a parse validates with, checked
// once (cerberus.Prepare) rather than for every record.
type cerberusCache struct {
	mu      sync.Mutex
	schemas map[cerberusKey]cerberusEntry
}

// cerberusKey names a schema: the variable it is in, the dict it is (a
// Parse vars dict replaces the template's) and allow_unknown.
type cerberusKey struct {
	name         string
	dict         uintptr
	allowUnknown string
}

// cerberusEntry is a checked schema and the dict it was checked from,
// which the entry holds: a schema dict a parse replaces (a variable
// set or recorded again) can't free its memory for another dict, which
// would get its schema (#421).
type cerberusEntry struct {
	dict   map[string]interface{}
	schema *cerberus.Schema
	err    error
}

// cerberusSchema returns the schema in variable name, whose value is
// schema, checked with allowUnknown. The template's own <vars> value keeps
// its written order (CompiledTemplate.VarsKeyOrder, looked up by name);
// any other (a Parse vars dict) has its keys sorted. A dict's result is
// cached for the parse.
func (r *Runtime) cerberusSchema(name string, schema, allowUnknown interface{}) (*cerberus.Schema, error) {
	m, isMap := schema.(map[string]interface{})
	if !isMap {
		return cerberus.Prepare(schema, allowUnknown, nil)
	}
	key := cerberusKey{name: name, dict: mapID(m), allowUnknown: fmt.Sprintf("%T:%#v", allowUnknown, allowUnknown)}
	c := r.cerberus
	if c == nil {
		c = &cerberusCache{}
		r.cerberus = c
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.schemas[key]; ok && mapID(e.dict) == mapID(m) {
		return e.schema, e.err
	}
	order, isTemplateVar := r.templateVarOrder(name, m)
	s, err := cerberus.Prepare(schema, allowUnknown, order)
	var oe *cerberus.OrderError
	if isTemplateVar && errors.As(err, &oe) && !oe.AllowUnknown {
		// The compile checks a template's own schemas with their order,
		// so only a saved template can lack it: one saved by a gottp
		// that didn't save the order (CompiledTemplate.VarsKeyOrder).
		oe.Why = fmt.Sprintf("which this template doesn't record for its variable %q", name)
		if r.compiled.Loaded() {
			oe.Why += ": it was saved by an older gottp, which didn't save the written order of the <vars> dicts"
		}
		oe.Fix = "recompile the template from its text (and save it again)"
	}
	if c.schemas == nil {
		c.schemas = map[cerberusKey]cerberusEntry{}
	}
	c.schemas[key] = cerberusEntry{dict: m, schema: s, err: err}
	return s, err
}

// templateVarOrder is the written order of the template variable name's
// dicts when m is that variable's value (isTemplateVar), or nil.
func (r *Runtime) templateVarOrder(name string, m map[string]interface{}) (order variable.KeyOrder, isTemplateVar bool) {
	tv, ok := r.compiled.Vars[name].(map[string]interface{})
	if !ok || reflect.ValueOf(tv).Pointer() != reflect.ValueOf(m).Pointer() {
		return nil, false
	}
	return r.compiled.VarsKeyOrder.Var(name), true
}

// varKeyOrder is the written order of the keys of m, the value of the
// variable name, when m is the template's own <vars> dict of that name and
// the template recorded its order (match.VarOrder), or nil.
func (r *Runtime) varKeyOrder(name string, m map[string]interface{}) []string {
	order, ok := r.templateVarOrder(name, m)
	if !ok {
		return nil
	}
	keys, _ := order.Keys(nil)
	return keys
}
