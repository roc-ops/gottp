package macro

import (
	"errors"
	"fmt"
	"github.com/roc-ops/gottp/internal/keyorder"
	"math/big"
	"reflect"
	"slices"
	"unsafe"

	"go.starlark.net/starlark"
)

// ErrCyclicResult is the error, wrapped, of a Starlark macro whose result
// holds itself (d["self"] = d): Python TTP keeps such a dict, but a gottp
// result is plain Go data, which can't hold a cycle (encoding/json and
// most callers would never finish walking it), so the parse fails (#396).
var ErrCyclicResult = errors.New("the macro's result holds itself (a dict or list inside itself), which a gottp result can't")

// Converter converts a macro's data between Go and Starlark values.
//
// The zero Converter (and a nil one, for ToStarlark) copies: every Go
// map becomes a new Starlark dict and every dict a new Go map. A
// Converter from NewSharingConverter keeps identity instead, for a group
// macro's call (#383): a Go map reached twice becomes one Starlark dict,
// and when the macro's data comes back, a dict that came from a Go map
// is written back into that map, which keeps its identity. So a dict that
// several records share (a lookup's result, a template variable's dict
// added with set) is one object to the macro, and its edit reaches every
// record that holds it, as in Python TTP, where the records hold the
// same dict.
//
// ToGo fails with ErrCyclicResult on a value that holds itself. A
// Converter is used by one goroutine, for one macro call (or a chain of
// macros on one record).
type Converter struct {
	share bool
	// entries pair each Go map ToStarlark converted (by identity) with
	// its Starlark dict, and each dict ToGo converted with the Go map it
	// came from or became; written marks the dicts ToGo has written back
	// or made, so a dict reached twice is one Go map. byMap and byDict
	// index them once there are many. An entry holds its Go map (m), and
	// byMap's keys are unsafe.Pointers the GC follows, so a map's address
	// can't be reused while the Converter has it.
	entries []convEntry
	byMap   map[unsafe.Pointer]int
	byDict  map[*starlark.Dict]int
	// root is the dict of the macro's data, when it is a map, which Flush
	// leaves alone.
	root *starlark.Dict
	// stack holds the dicts and lists ToGo is inside of, to find a cycle.
	stack []starlark.Value
	buf   [8]starlark.Value
	// flushing is set while Flush writes back the shared dicts, which may
	// hold themselves; cyclic records that one did (see Flush).
	flushing, cyclic bool
	// tuples is how many tuples ToGo is inside of, which count toward
	// ResultNest with the stack (a tuple can't hold itself). An int32,
	// in the bools' padding, so a Converter is no bigger.
	tuples int32
	// orders, when set, gives each Go map's keys in order (the results'
	// key order, #414, #410), and records the order of each map ToGo
	// writes: the dict's.
	orders *keyorder.Table
}

// SetKeyOrder makes c take each Go map's keys in t's order, and record
// in t the key order of each map ToGo writes (#414). Without it a map's
// keys go in sorted.
func (c *Converter) SetKeyOrder(t *keyorder.Table) {
	c.orders = t
}

type convEntry struct {
	id      unsafe.Pointer // the Go map's identity; nil for a dict ToGo made
	m       map[string]interface{}
	d       *starlark.Dict
	written bool
}

// indexAt is the number of entries from which a Converter indexes them.
const indexAt = 8

// NewSharingConverter returns a Converter that keeps identity (see
// Converter).
func NewSharingConverter() *Converter {
	return &Converter{share: true}
}

// add adds e, returning its index.
func (c *Converter) add(e convEntry) int {
	i := len(c.entries)
	c.entries = append(c.entries, e)
	if c.byMap != nil || i+1 >= indexAt {
		if c.byMap == nil {
			c.byMap = make(map[unsafe.Pointer]int)
			c.byDict = make(map[*starlark.Dict]int)
			for j, x := range c.entries[:i] {
				c.index(j, x)
			}
		}
		c.index(i, e)
	}
	return i
}

func (c *Converter) index(i int, e convEntry) {
	if e.id != nil {
		c.byMap[e.id] = i
	}
	c.byDict[e.d] = i
}

// ofMap and ofDict find an entry, or return -1.
func (c *Converter) ofMap(id unsafe.Pointer) int {
	if c.byMap != nil {
		if i, ok := c.byMap[id]; ok {
			return i
		}
		return -1
	}
	for i, e := range c.entries {
		if e.id == id {
			return i
		}
	}
	return -1
}

func (c *Converter) ofDict(d *starlark.Dict) int {
	if c.byDict != nil {
		if i, ok := c.byDict[d]; ok {
			return i
		}
		return -1
	}
	for i, e := range c.entries {
		if e.d == d {
			return i
		}
	}
	return -1
}

// ToStarlark converts a Go value to a Starlark value.
func (c *Converter) ToStarlark(v interface{}) starlark.Value {
	return c.ToStarlarkOrdered(v, nil, nil)
}

// ToStarlarkOrdered is ToStarlark that gives v, when it is a map, its
// keys in order: order's that v has, then more's, then its others, sorted
// (#376). Its values' maps have theirs sorted.
func (c *Converter) ToStarlarkOrdered(v interface{}, order, more []string) starlark.Value {
	var sv starlark.Value
	if m, ok := v.(map[string]interface{}); ok {
		sv = c.toStarlarkMap(m, order, more)
		if c != nil && c.share && c.root == nil {
			c.root, _ = sv.(*starlark.Dict)
		}
	} else {
		sv = c.toStarlark(v)
	}
	return sv
}

func (c *Converter) toStarlark(v interface{}) starlark.Value {
	switch val := v.(type) {
	case string:
		return starlark.String(val)
	case int:
		return starlark.MakeInt(val)
	case int64:
		return starlark.MakeInt64(val)
	case *big.Int:
		return starlark.MakeBigInt(val)
	case float64:
		return starlark.Float(val)
	case bool:
		return starlark.Bool(val)
	case []interface{}:
		list := make([]starlark.Value, len(val))
		for i, item := range val {
			list[i] = c.toStarlark(item)
		}
		return starlark.NewList(list)
	case []map[string]interface{}:
		list := make([]starlark.Value, len(val))
		for i, item := range val {
			list[i] = c.toStarlark(item)
		}
		return starlark.NewList(list)
	case []string:
		list := make([]starlark.Value, len(val))
		for i, item := range val {
			list[i] = starlark.String(item)
		}
		return starlark.NewList(list)
	case map[string]interface{}:
		return c.toStarlarkMap(val, nil, nil)
	case nil:
		return starlark.None
	default:
		return starlark.String(fmt.Sprintf("%v", v))
	}
}

// toStarlarkMap converts a map, with its keys in order's order, then
// more's, then the others sorted.
func (c *Converter) toStarlarkMap(val map[string]interface{}, order, more []string) starlark.Value {
	{
		var id unsafe.Pointer
		if c != nil && c.share && val != nil {
			id = reflect.ValueOf(val).UnsafePointer()
			if i := c.ofMap(id); i >= 0 {
				return c.entries[i].d
			}
		}
		// A Go map has no order: its keys go in sorted, so a macro that
		// iterates a dict (data.keys(), for k in data, str(data)) gives
		// the same result every time (#365), after the keys of order: a
		// record's, in the order Python TTP added its values (#376).
		var buf [16]string
		keys := buf[:0]
		if c != nil && c.orders != nil && order == nil && more == nil {
			keys = c.orders.Keys(val)
		}
		for _, k := range order {
			if _, ok := val[k]; ok && !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
		for _, k := range more {
			if _, ok := val[k]; ok && !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
		n := len(keys)
		if n < len(val) {
			keys = keys[:n:n]
			for k := range val {
				if n == 0 || !slices.Contains(keys[:n], k) {
					keys = append(keys, k)
				}
			}
			slices.Sort(keys[n:])
		}
		dict := starlark.NewDict(len(val))
		if id != nil {
			// Before the values, so a map that holds itself is one dict.
			c.add(convEntry{id: id, m: val, d: dict})
		}
		for _, k := range keys {
			dict.SetKey(starlark.String(k), c.toStarlark(val[k]))
		}
		return dict
	}
}

// ToGo converts a Starlark value to a Go value (see Converter).
func (c *Converter) ToGo(v starlark.Value) (interface{}, error) {
	if c.stack == nil {
		c.stack = c.buf[:0]
	}
	switch val := v.(type) {
	case starlark.String:
		return string(val), nil
	case starlark.Int:
		if i, ok := val.Int64(); ok {
			return i, nil
		}
		// Beyond int64: a Python int all the same, so keep it a number.
		return val.BigInt(), nil
	case starlark.Float:
		return float64(val), nil
	case starlark.Bool:
		return bool(val), nil
	case starlark.Tuple:
		// A tuple is a list in Python TTP's JSON results (#146).
		if len(c.stack)+int(c.tuples) >= ResultNest {
			return nil, resultNestError()
		}
		c.tuples++
		defer func() { c.tuples-- }()
		result := make([]interface{}, len(val))
		for i, item := range val {
			x, err := c.ToGo(item)
			if err != nil {
				return nil, err
			}
			result[i] = x
		}
		return result, nil
	case *starlark.List:
		if err := c.enter(val); err != nil {
			return nil, err
		}
		defer c.leave()
		result := make([]interface{}, val.Len())
		for i := range result {
			x, err := c.ToGo(val.Index(i))
			if err != nil {
				return nil, err
			}
			result[i] = x
		}
		return result, nil
	case *starlark.Dict:
		var target map[string]interface{}
		at := -1
		if c.share {
			if at = c.ofDict(val); at >= 0 {
				if c.entries[at].written {
					return c.entries[at].m, nil
				}
				target = c.entries[at].m
			}
		}
		if err := c.enter(val); err != nil {
			if c.flushing && at >= 0 && err == ErrCyclicResult {
				// A shared dict that holds itself: its Go map holds itself
				// too, as in Python (see Flush).
				c.cyclic = true
				return c.entries[at].m, nil
			}
			return nil, err
		}
		defer c.leave()
		items := val.Items()
		result := target
		if result != nil {
			// Written back into the map the dict came from, which keeps
			// its identity, so every record that holds it sees the edit.
			// (Converting a value never reads a Go map.)
			clear(result)
		} else {
			result = make(map[string]interface{}, len(items))
		}
		if c.share && at < 0 {
			// Before the values, so that Flush finds a dict inside itself.
			at = c.add(convEntry{m: result, d: val})
		}
		var order []string
		if c.orders != nil {
			order = make([]string, 0, len(items))
		}
		for _, item := range items {
			x, err := c.ToGo(item[1])
			if err != nil {
				return nil, err
			}
			k := dictKey(item[0])
			if order != nil {
				if _, dup := result[k]; !dup {
					order = append(order, k)
				}
			}
			result[k] = x
		}
		if order != nil {
			c.orders.Set(result, order)
		}
		if c.share {
			c.entries[at].written = true
		}
		return result, nil
	case starlark.NoneType:
		return nil, nil
	case deletedName:
		return nil, val.err()
	default:
		return val.String(), nil
	}
}

// Flush writes back every dict that came from a Go map and that ToGo
// hasn't reached (a sharing Converter's; see Converter), as a macro that
// edits a shared dict and then returns another value still changed it,
// in Python. The macro's data itself is left alone: a macro that returns
// another value replaces it.
//
// A shared dict the macro made hold itself (d["x"]["self"] = d["x"]) is
// written back as a Go map that holds itself, as Python's dict does, and
// Cyclic then reports it: no result may hold that map (see
// ErrCyclicResult), which the caller checks. A cycle through a list still
// fails with ErrCyclicResult.
func (c *Converter) Flush() error {
	if !c.share {
		return nil
	}
	c.flushing = true
	defer func() { c.flushing = false }()
	for i := 0; i < len(c.entries); i++ {
		if e := c.entries[i]; !e.written && e.d != c.root {
			if _, err := c.ToGo(e.d); err != nil {
				return err
			}
		}
	}
	return nil
}

// Cyclic reports whether Flush wrote back a Go map that holds itself.
func (c *Converter) Cyclic() bool { return c != nil && c.cyclic }

// HoldsItself reports whether v, a Go value, holds itself: a map or a
// list inside itself.
func HoldsItself(v interface{}) bool { return holdsItself(v) }

// enter pushes x, a dict or list ToGo converts, failing when ToGo is
// already inside it, a value that holds itself, or is ResultNest deep.
func (c *Converter) enter(x starlark.Value) error {
	if len(c.stack)+int(c.tuples) >= ResultNest {
		return resultNestError()
	}
	for _, y := range c.stack {
		if y == x {
			return ErrCyclicResult
		}
	}
	c.stack = append(c.stack, x)
	return nil
}

func (c *Converter) leave() { c.stack = c.stack[:len(c.stack)-1] }

// macroResult converts the result of macro name to Go, failing with an
// error that names the macro for a result that holds itself.
func macroResult(name string, v starlark.Value) (interface{}, error) {
	var c Converter
	res, err := c.ToGo(v)
	if err != nil {
		return nil, fmt.Errorf("macro %s: %w", name, err)
	}
	return res, nil
}

// holdsItself reports whether v, a Go value, holds itself: a map or a
// list inside itself.
func holdsItself(v interface{}) bool {
	var stack []unsafe.Pointer
	var walk func(v interface{}) bool
	walk = func(v interface{}) bool {
		var id unsafe.Pointer
		switch x := v.(type) {
		case map[string]interface{}:
			id = reflect.ValueOf(x).UnsafePointer()
		case []interface{}:
			if len(x) == 0 {
				return false
			}
			id = unsafe.Pointer(&x[0])
		default:
			return false
		}
		if slices.Contains(stack, id) {
			return true
		}
		stack = append(stack, id)
		defer func() { stack = stack[:len(stack)-1] }()
		switch x := v.(type) {
		case map[string]interface{}:
			for _, y := range x {
				if walk(y) {
					return true
				}
			}
		case []interface{}:
			for _, y := range x {
				if walk(y) {
					return true
				}
			}
		}
		return false
	}
	return walk(v)
}
