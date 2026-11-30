package compiled

import (
	"sync"

	"github.com/roc-ops/gottp/internal/variable"
)

// lookupOrderCache holds the written key order of the template's lookups
// (CompiledLookup.KeyOrder and TopKeyOrder), by lookup name, built once
// per parse for rlookup and gpvlookup. A lookup ParseOptions.Lookups
// replaces has no known order.
type lookupOrderCache struct {
	once sync.Once
	sub  map[string]variable.VarsOrder
	top  map[string][]string
}

// lookupKeyOrders returns the parse's lookupOrderCache, filled.
func (r *Runtime) lookupKeyOrders() *lookupOrderCache {
	c := r.lookupOrders
	if c == nil {
		c = &lookupOrderCache{}
	}
	c.once.Do(func() {
		c.sub = map[string]variable.VarsOrder{}
		c.top = map[string][]string{}
		if r.compiled == nil {
			return
		}
		for _, lookup := range r.compiled.Lookups {
			if _, overridden := r.runtimeLookups[lookup.Name]; overridden {
				continue
			}
			if lookup.KeyOrder != nil {
				c.sub[lookup.Name] = lookup.KeyOrder
			}
			if lookup.TopKeyOrder != nil {
				c.top[lookup.Name] = lookup.TopKeyOrder
			}
		}
	})
	return c
}
