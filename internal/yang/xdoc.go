package yang

import (
	"github.com/openconfig/goyang/pkg/yang"
)

// Over a record, a when or must is evaluated three-valued (xpath.go): a
// node the record doesn't hold may exist after all, and the tree above
// the record is not known. When the record is a whole document instead
// (RecordOptions.Instance with the record a module's top-level data, as
// the yang package validates), the evaluation knows more, and decides
// more (#652):
//
//   - an absolute path starts at the document's root, whose children are
//     the top-level nodes of every module of the document, and ".." from
//     a top-level node reaches the root;
//   - a node the document doesn't hold is absent (an empty node-set), as
//     yangson has it, except where yangson would supply a default: a leaf
//     or leaf-list with a default (its own or its type's) is unknown, and
//     a non-presence container exists, empty but for its own absent
//     nodes, unless a condition or a choice decides whether it does
//     (unknown then).
//
// What stays unknown (a wildcard, an ancestor axis, where XPath 1.0 and
// yangson disagree, a node-set larger than maxDocNodes) is reported as
// undecided, never accepted (conditions.go, must.go).

// maxDocNodes is the most nodes the evaluation of a when or must over a
// whole document may visit; beyond it the expression is unknown. It is
// larger than maxWhenNodes, as a document holds whole lists, and bounded
// still, so an expression evaluated in every entry of a long list doesn't
// make validation quadratic without limit.
const maxDocNodes = 1 << 14

// xdoc is the whole document an evaluation over a record reads.
type xdoc struct {
	v *Validator
	// root is the document's root node: its value and entry are the
	// record's, the top-level data of module mod (with local names).
	root *xnode
	mod  string
	// instance is the document's top-level data by module, as given.
	instance map[string]map[string]interface{}
	// implicit holds the (empty) data of the absent non-presence
	// containers the evaluations reached, by parent and name, so every
	// path reaches the same node.
	implicit map[xid]map[string]interface{}
}

// newXdoc makes the document whose module mod's top-level data is data,
// validated against the module's entry.
func (v *Validator) newXdoc(mod string, entry *yang.Entry, data map[string]interface{}, instance map[string]map[string]interface{}) *xdoc {
	return &xdoc{
		v:        v,
		root:     &xnode{value: data, entry: entry, index: -1, root: true},
		mod:      mod,
		instance: instance,
	}
}

// module returns the top-level data and the entry of module mod; the
// entry is nil when mod is no module of the schema. data is the
// record's.
func (d *xdoc) module(mod string, data map[string]interface{}) (map[string]interface{}, *yang.Entry, bool) {
	if mod == d.mod {
		return data, d.root.entry, data != nil
	}
	e, ok := d.v.moduleSet.GetSchema(mod)
	if !ok {
		return nil, nil, true
	}
	m := d.instance[mod]
	if m == nil {
		m = map[string]interface{}{}
	}
	return m, e, true
}

// absent is children's result for the node name (child, a node of
// holder, the schema of n) that the document doesn't hold.
func (d *xdoc) absent(c *xctx, n *xnode, holder *yang.Entry, name string, child *yang.Entry, kids []*xnode) ([]*xnode, bool) {
	switch {
	case child.IsLeaf() || child.IsLeafList():
		if len(child.Default) > 0 || child.Type != nil && child.Type.HasDefault {
			// yangson supplies the default; gottp doesn't derive it.
			return kids, false
		}
		return kids, true
	case child.IsContainer() && !d.v.props(child).presence:
		// RFC 7950 7.5.1: a non-presence container exists whenever its
		// parent does, unless a when, if-feature or choice decides it
		// doesn't.
		if holder.Dir[name] != child || d.v.conditionsOf(holder, name) != nil || d.v.props(child).skip {
			return kids, false
		}
		if !c.count(1) {
			return kids, false
		}
		key := xid{p: n.id().p, name: name, index: -5}
		data := d.implicit[key]
		if data == nil {
			if d.implicit == nil {
				d.implicit = map[xid]map[string]interface{}{}
			}
			data = map[string]interface{}{}
			d.implicit[key] = data
		}
		return append(kids, &xnode{value: data, entry: child, parent: n, name: name, index: -1}), true
	}
	// A list, a presence container, anydata or anyxml: absent.
	return kids, true
}
