package yang

import (
	"fmt"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// A must over a record that holds all its data (#931). Over a record, a
// node the record doesn't hold is unknown (xpath_record.go's children):
// another group or input may provide it. Of the nodes inside the record,
// though, the record holds all it has, as its mandatory leaves are
// checked to be there (validateRequired); a record that holds only some
// of its data (ValidateRecords' incomplete) is the exception. So, in a
// must, an optional leaf inside the record that the record doesn't hold
// is absent: the path to it is an empty node-set, as XPath 1.0 and RFC
// 7950 7.5.3 have it, and the must is decided. So is a non-presence
// container the record doesn't hold that holds only such leaves (and
// such containers): it exists, empty (RFC 7950 7.5.1), as yangson has
// it.
//
// What stays unknown: a path that leaves the record (".." above it, an
// absolute path), a mandatory leaf or a list key (missing, which is
// reported as such), a leaf with a default (yangson evaluates with it,
// and gottp doesn't supply it), a leaf in a mandatory choice, a container
// with a when or if-feature or inside a choice, or one that holds any
// other node, and any other node: a leaf-list, a list, a presence
// container, anydata, anyxml. A when is evaluated as before.

// xheld is the context of a must evaluated over a record that holds all
// its data.
type xheld struct {
	v *Validator
	// implicit holds the (empty) data of the absent non-presence
	// containers the evaluation reached, by parent and name, so every
	// path reaches the same node.
	implicit map[xid]map[string]interface{}
}

// absent is children's result for the node name (child, a node of
// holder, the schema of n) that the record doesn't hold.
func (h *xheld) absent(c *xctx, n *xnode, holder *yang.Entry, name string, child *yang.Entry, kids []*xnode) ([]*xnode, bool) {
	if !h.v.absentEmpty(holder, name, child) {
		return kids, false
	}
	if !child.IsContainer() {
		return kids, true // an optional leaf: no node
	}
	if !c.count(1) {
		return kids, false
	}
	key := xid{p: n.id().p, name: name, index: -5}
	data := h.implicit[key]
	if data == nil {
		if h.implicit == nil {
			h.implicit = map[xid]map[string]interface{}{}
		}
		data = map[string]interface{}{}
		h.implicit[key] = data
	}
	return append(kids, &xnode{value: data, entry: child, parent: n, name: name, index: -1}), true
}

// absentEmpty reports whether child, the data node name of holder, is
// known to be absent when a record that holds all its data doesn't hold
// it: an optional leaf with no default, or a non-presence container that
// exists empty (see the top of the file).
func (v *Validator) absentEmpty(holder *yang.Entry, name string, child *yang.Entry) bool {
	if r, ok := v.absents.Load(child); ok {
		return r.(bool)
	}
	r := v.computeAbsentEmpty(holder, name, child, 0)
	v.absents.Store(child, r)
	return r
}

func (v *Validator) computeAbsentEmpty(holder *yang.Entry, name string, child *yang.Entry, depth int) bool {
	p := v.props(child)
	if p.skip || depth > 64 {
		return false
	}
	switch {
	case child.IsLeaf():
		if p.mandatory || len(child.Default) > 0 || child.Type != nil && child.Type.HasDefault {
			return false
		}
		if holder.IsList() && isListKey(holder, name) {
			return false
		}
		// A leaf in a choice: a mandatory choice requires a case.
		for e := child.Parent; e != nil && e != holder; e = e.Parent {
			if e.IsChoice() && v.props(e).mandatory {
				return false
			}
		}
		return true
	case child.IsContainer():
		if p.presence || holder.Dir[name] != child || v.conditionsOf(holder, name) != nil {
			return false
		}
		for n, k := range child.Dir {
			if !(k.IsLeaf() || k.IsContainer()) || !v.computeAbsentEmpty(child, n, k, depth+1) {
				return false
			}
		}
		return true
	}
	return false
}

// isListKey reports whether name is a key leaf of list.
func isListKey(list *yang.Entry, name string) bool {
	for _, k := range strings.Fields(list.Key) {
		if k == name {
			return true
		}
	}
	return false
}

// notePathValues notes the path variables' values that rec, the record
// of item item, holds as fields (RecordOptions.PathVar, HeldPathValue).
//
// A value the caller put back (PathVar) is a key of the output's path, or
// not in it at all: the output's node doesn't hold it as a leaf. A must
// over the record reads it as the output has it, absent (#956): it is
// hidden from the evaluation (xctx.hide), which takes it as absent where
// the record holds all its data and as not known otherwise. Reading it as
// the record holds it decided a must from a value the output doesn't hold,
// passing a real violation (r951b) or failing a valid output.
//
// A value the record held itself (HeldPathValue, a "**" merge) is the
// output's field, but the record isn't the output's whole node: a must
// over it doesn't take an optional leaf it lacks as absent (pathValues).
//
// A variable that fills the bound list's own key segment and is named as
// that key leaf (PathKeys) is neither: the output holds it as the entry's
// key leaf. One named as a key but sitting elsewhere in the path
// (top.{{ k }}.entk) is hidden (r951c).
func (w *walker) notePathValues(item int, rec map[string]interface{}) {
	if w.pathVar == nil && w.heldPath == nil {
		return
	}
	item = max(item, 0)
	placed := -1 // pathPlaced(rec), once needed
	for name := range rec {
		if w.ownKeyVar(name) {
			continue
		}
		if w.pathVar != nil && w.pathVar(rec, name) {
			if placed < 0 {
				placed = 0
				if w.pathPlaced(rec) {
					placed = 1
				}
			}
			if placed == 0 {
				// Not known to be the output's node: as before #956.
				if w.pathValues == nil {
					w.pathValues = map[int]bool{}
				}
				w.pathValues[item] = true
				continue
			}
			if w.hidden == nil {
				w.hidden = map[int]map[string]bool{}
			}
			if w.hidden[item] == nil {
				w.hidden[item] = map[string]bool{}
			}
			w.hidden[item][name] = true
			if _, local, ok := strings.Cut(name, ":"); ok {
				w.hidden[item][local] = true
			}
			continue
		}
		if w.heldPath != nil {
			if _, held := w.heldPath(rec, name); held {
				if w.pathValues == nil {
					w.pathValues = map[int]bool{}
				}
				w.pathValues[item] = true
			}
		}
	}
}

// pathPlaced reports whether the group's path (pathSegs), with the
// values rec holds in place of its variables, matches the schema of the
// bound node exactly (exactVarPlan): the record is then the output's node,
// and a path value it holds is a key of the output's path the schema
// names, not a leaf of the node. A path that names another node
// (top.{{ b }} with b "y" for top/sys), a segment that is not one
// variable alone, or a variable the record doesn't hold, can't be told.
func (w *walker) pathPlaced(rec map[string]interface{}) bool {
	if len(w.pathSegs) == 0 {
		return false
	}
	segs := make([]string, len(w.pathSegs))
	for i, s := range w.pathSegs {
		base := strings.TrimRight(s, "*")
		if !strings.Contains(base, "{{") {
			segs[i] = s
			continue
		}
		name := wholeVar(base)
		if name == "" {
			return false
		}
		v, ok := rec[name]
		if !ok || v == nil {
			return false
		}
		switch v.(type) {
		case map[string]interface{}, []interface{}:
			return false
		}
		segs[i] = fmt.Sprint(v) + s[len(base):]
	}
	_, ok := w.v.exactVarPlan(w.root, segs)
	return ok
}

// ownKeyVar reports whether the path variable name fills the bound list's
// own key segment, the key leaf being called name (PathKeys).
func (w *walker) ownKeyVar(name string) bool {
	for _, pk := range w.pathKeys[name] {
		if pk.Own && pk.Leaf != nil && pk.Leaf.Name == name {
			return true
		}
	}
	return false
}
