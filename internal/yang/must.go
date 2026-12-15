package yang

import (
	"fmt"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// must statements (RFC 7950 7.5.3, #652). A data node's must is evaluated
// with the node as the context node: each entry of a list or leaf-list,
// the value of a leaf, a container. A false one is an error, with the
// statement's error-message when it has one; an undecided one (the
// evaluation is unknown, see xpath.go and xdoc.go) gets a warning that it
// isn't checked, never a pass. This follows yangson's check (its
// InstanceNode._check_must, ported in yangson_instance.go), which
// evaluates the same statements on the same nodes; it stops at the first
// violation, where the validator reports each. Over a record, gottp
// decides less than yangson does over a whole instance (it supplies no
// default, and a node the record doesn't hold is unknown, unless it is an
// optional leaf of a record that holds all its data, which is absent:
// must_absent.go, #931), and where
// XPath 1.0 and yangson's Python semantics disagree it decides neither.

// mustCond is a must statement.
type mustCond struct {
	arg  string    // the expression as written
	node yang.Node // where it is written, for its prefixes
	expr xexpr     // nil when the expression doesn't parse
	// defNS is the module of the node the must is on: the namespace of
	// the expression's unprefixed names.
	defNS string
	// errMsg is the statement's error-message, "" for none.
	errMsg string
}

func newMust(node yang.Node, st *yang.Statement, arg string) *mustCond {
	m := &mustCond{arg: arg, node: node}
	m.expr, _ = parseXPath(arg)
	if st != nil {
		for _, sub := range st.SubStatements() {
			if sub.Keyword == "error-message" {
				m.errMsg = sub.Argument
			}
		}
	}
	return m
}

// ownMusts returns the must statements of the data node entry's own
// statement.
func ownMusts(entry *yang.Entry) []*mustCond {
	if entry.IsChoice() || entry.IsCase() {
		return nil
	}
	st := ownStatement(entry)
	if st == nil {
		return nil
	}
	var musts []*mustCond
	for _, sub := range st.SubStatements() {
		if sub.Keyword == "must" {
			musts = append(musts, newMust(entry.Node, sub, sub.Argument))
		}
	}
	return musts
}

// hasMusts reports whether the node has must statements to check, or
// ones a deviation changes.
func (p *nodeProps) hasMusts() bool {
	return len(p.musts) > 0 || p.mustDeviated
}

func (n *xnode) isRoot() bool { return n != nil && n.root }

// checkChildMusts checks the must statements of the field name (entry) of
// s's node, on each of its data nodes.
func (w *walker) checkChildMusts(name string, entry *yang.Entry, s scope) {
	if s.node == nil {
		w.checkMusts(nil, name, entry, s)
		return
	}
	ctx := w.mustCtx(s.node, nil, s)
	kids, known := ctx.children(s.node, xqname{kind: qnName, name: name, prefix: "\x00"}, nil)
	if !known {
		kids = nil
	} else if len(kids) == 0 {
		return
	}
	w.checkMusts(kids, name, entry, s)
}

// mustCtx sets the walker's evaluation context to context node n, in s.
func (w *walker) mustCtx(n *xnode, m *mustCond, s scope) *xctx {
	if w.modules == nil {
		w.modules = map[*yang.Entry]string{}
	}
	ctx := &w.ctx
	*ctx = xctx{node: n, origin: n, nodes: &w.whenNodes, modules: w.modules, free: &w.freeCtx, doc: w.doc}
	if w.hideNames != nil && w.doc == nil {
		// The path values the record holds aren't the output's (#956).
		ctx.hide, ctx.hideData = w.hideNames, w.hideData
	}
	if m != nil {
		ctx.module, ctx.defNS = m.node, m.defNS
	}
	if w.doc == nil && !w.shared && !w.recordIncomplete(s) && !w.pathValues[max(s.item, 0)] {
		// The record holds all its data: an optional leaf it doesn't
		// hold is absent (#931).
		w.held = xheld{v: w.v}
		ctx.held = &w.held
	}
	w.whenNodes = 0
	return ctx
}

// checkMusts checks entry's must statements on nodes, the data nodes of
// field name of s's node ("" for s's node itself, a record). nil nodes
// means they can't be told: each must is undecided.
func (w *walker) checkMusts(nodes []*xnode, name string, entry *yang.Entry, s scope) {
	p := w.v.props(entry)
	what := fmt.Sprintf("Field '%s'", name)
	if name == "" {
		what = "The record"
		if s.path != "" {
			what = fmt.Sprintf("The record (%s)", s.path)
		}
	}
	if p.mustDeviated {
		w.warn(s, name, fmt.Sprintf("%s has must statements a deviation changes, which gottp doesn't apply, so they aren't checked", what), true)
	}
	for _, m := range p.musts {
		if m.expr == nil {
			w.warn(s, name, fmt.Sprintf("%s has must %q, which gottp's XPath parser rejects, so it isn't checked", what, m.arg), true)
			continue
		}
		if nodes == nil {
			w.warn(s, name, fmt.Sprintf("%s has must %q, which gottp can't decide here (%s), so it isn't checked", what, m.arg, w.undecidedWhy()), true)
			continue
		}
		for i, n := range nodes {
			switch evalBool(m.expr, w.mustCtx(n, m, s)) {
			case triTrue:
				continue
			case triUnknown:
				w.warn(s, name, fmt.Sprintf("%s has must %q, which gottp can't decide here (%s), so it isn't checked", what, m.arg, w.undecidedWhy()), true)
				continue
			}
			subject := what
			if len(nodes) > 1 || n.index >= 0 {
				switch {
				case entry.IsLeafList():
					subject = fmt.Sprintf("%s leaf-list element [%d]", what, i)
				case entry.IsList():
					subject = fmt.Sprintf("%s entry [%d]", what, i)
				}
			}
			msg := fmt.Sprintf("%s fails must %q", subject, m.arg)
			if m.errMsg != "" {
				msg += ": " + strings.TrimSpace(m.errMsg)
			}
			w.fail(s, name, msg+s.inItem())
		}
	}
}
