package yang

import (
	"fmt"
	"sort"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// A node under a when or if-feature (RFC 7950 7.21.5, 7.20.2) exists only
// while its conditions hold: those on the node itself, and on the uses,
// augment, choice or case that adds it. The validator evaluates them per
// data node (condState): true makes the node's mandatory leaves, mandatory
// choices and min-elements apply; false makes the node's data an error.
// A condition it can't decide is unknown, which does neither: the node is
// not required, and its data is checked as if it existed. An unknown when
// is reported (#652): a node present under one, or a required node absent
// under one, gets a warning that its existence isn't checked, so the
// validator never passes what it couldn't decide. (An if-feature left
// unevaluated, with no features set, is not: that is the caller's
// choice.)
//
// A when is evaluated by the XPath subset of xpath.go. An if-feature is
// unknown unless ModuleSet.SetFeatures named the supported features.

// condition is a when or if-feature that decides whether a node exists.
type condition struct {
	keyword string    // "when" or "if-feature"
	arg     string    // the expression as written
	node    yang.Node // where it is written, for its prefixes
	// self is set for a when on the data node itself, evaluated at a
	// dummy node standing for it; else the context is the data node the
	// node is a child of.
	self bool
	when xexpr // nil when yangson's parser rejects the when
	// defNS is the module of the node the condition is for: the
	// namespace of the unprefixed names of a when.
	defNS string
	feat  fexpr // nil when the if-feature can't be parsed
}

// describe names the condition for an error message.
func (c *condition) describe() string {
	return fmt.Sprintf("%s %q", c.keyword, c.arg)
}

// condSet is the conditions a child of an entry exists under. unknown is
// set when whether it exists can't be decided at all: a refine applies to
// it that the validator can't apply (nodeProps.skip).
type condSet struct {
	conds   []*condition
	unknown bool
}

// conditionsOf collects the conditions of the child name of parent.
func (v *Validator) conditionsOf(parent *yang.Entry, name string) *condSet {
	child := parent.Dir[name]
	if child == nil {
		return nil
	}
	cs := &condSet{}
	p := v.props(child)
	cs.unknown = p.skip
	cs.conds = append(cs.conds, p.refineConds...)
	if st := ownStatement(child); st != nil {
		// A data node's own when is evaluated at the node; a choice's or
		// a case's at the closest data node above it.
		self := !child.IsChoice() && !child.IsCase()
		cs.conds = append(cs.conds, statementConds(child.Node, st, self)...)
	}
	cs.conds = append(cs.conds, addedConds(parent, name, 0)...)
	if len(cs.conds) == 0 && !cs.unknown {
		return nil
	}
	if ns, ok := entryModule(child); ok {
		for _, c := range cs.conds {
			if c.defNS == "" {
				c.defNS = ns
			}
		}
	}
	return cs
}

// ownStatement returns the statement entry was made from, or nil for the
// case goyang makes for a shorthand case (whose statement is its node's,
// which holds that node's conditions, not the case's).
func ownStatement(entry *yang.Entry) *yang.Statement {
	if entry.Node == nil {
		return nil
	}
	st := entry.Node.Statement()
	if st == nil {
		return nil
	}
	if entry.IsCase() && st.Keyword != "case" {
		return nil
	}
	return st
}

// addedConds returns the conditions of the uses and augments of holder
// that add name (directly, or through a uses inside a grouping or an
// augment). Their context is the data node holder stands for.
func addedConds(holder *yang.Entry, name string, depth int) []*condition {
	if holder == nil || depth > 32 {
		return nil
	}
	var conds []*condition
	for _, u := range holder.Uses {
		if u == nil || u.Grouping == nil || u.Grouping.Dir[name] == nil {
			continue
		}
		if u.Uses != nil {
			conds = append(conds, statementConds(u.Uses, u.Uses.Statement(), false)...)
		}
		conds = append(conds, addedConds(u.Grouping, name, depth+1)...)
	}
	for _, a := range holder.Augmented {
		if a == nil || a.Dir[name] == nil {
			continue
		}
		if a.Node != nil {
			conds = append(conds, statementConds(a.Node, a.Node.Statement(), false)...)
		}
		conds = append(conds, addedConds(a, name, depth+1)...)
	}
	return conds
}

// statementConds returns the when and if-feature substatements of st, the
// statement of node.
func statementConds(node yang.Node, st *yang.Statement, self bool) []*condition {
	if st == nil {
		return nil
	}
	var conds []*condition
	for _, s := range st.SubStatements() {
		switch s.Keyword {
		case "when":
			c := &condition{keyword: "when", arg: s.Argument, node: node, self: self}
			c.when, _ = parseXPath(s.Argument)
			conds = append(conds, c)
		case "if-feature":
			conds = append(conds, newFeatureCond(node, s.Argument))
		}
	}
	return conds
}

func newFeatureCond(node yang.Node, arg string) *condition {
	c := &condition{keyword: "if-feature", arg: arg, node: node}
	c.feat, _ = parseFeatureExpr(arg)
	return c
}

// condState evaluates whether the child name of holder exists in the data
// node parent (nil when not known). cs is the child's conditions (nil for
// none: it exists).
func (w *walker) condState(cs *condSet, name string, child *yang.Entry, parent *xnode, s scope) tri {
	state, _ := w.condVerdict(cs, name, child, parent, s)
	return state
}

// condVerdict is condState, with the condition that decides it: the first
// of cs's conditions that is false, or, when it is unknown, the first when
// that is (#652: an undecided when is reported, never taken as true). It
// is nil when the state is true, or unknown only through an if-feature
// left unevaluated or a refine the validator can't apply.
func (w *walker) condVerdict(cs *condSet, name string, child *yang.Entry, parent *xnode, s scope) (tri, *condition) {
	if cs == nil {
		return triTrue, nil
	}
	if cs.unknown {
		return triUnknown, nil
	}
	if parent == nil || w.recordIncomplete(s) {
		return triUnknown, firstWhen(cs)
	}
	state := triTrue
	var undecided *condition
	for _, c := range cs.conds {
		t := w.evalCond(c, name, child, parent)
		if t == triFalse {
			return triFalse, c
		}
		if t == triUnknown && undecided == nil && c.keyword == "when" {
			undecided = c
		}
		state = state.and(t)
	}
	if state == triTrue {
		return triTrue, nil
	}
	return state, undecided
}

// firstWhen is the first when of cs, nil for none.
func firstWhen(cs *condSet) *condition {
	for _, c := range cs.conds {
		if c.keyword == "when" {
			return c
		}
	}
	return nil
}

// undecidedWhy says, for a message, why a when or must is undecided.
func (w *walker) undecidedWhy() string {
	if w.doc != nil {
		return "it reads a default gottp doesn't supply, or XPath gottp doesn't evaluate (a wildcard, an ancestor axis, a comparison where XPath 1.0 and yangson differ, too many nodes)"
	}
	return "it reads a node the record doesn't hold, which another group or input may provide, or the data outside the record, or XPath gottp doesn't evaluate over a record"
}

// recordIncomplete reports whether s is in a record that holds only some
// of its data (ValidateRecords), where an absent node may exist after all.
func (w *walker) recordIncomplete(s scope) bool {
	if w.incomplete == nil {
		return false
	}
	item := s.item
	if item < 0 {
		item = 0
	}
	return w.incomplete(item)
}

func (w *walker) evalCond(c *condition, name string, child *yang.Entry, parent *xnode) tri {
	switch c.keyword {
	case "if-feature":
		features := w.v.features()
		if features == nil || c.feat == nil {
			return triUnknown
		}
		return c.feat.eval(c.node, features)
	case "when":
		if c.when == nil {
			return triUnknown
		}
		// The walker's context and dummy node are reused: an evaluation
		// keeps no pointer to them.
		ctx := &w.ctx
		if w.modules == nil {
			w.modules = map[*yang.Entry]string{}
		}
		*ctx = xctx{node: parent, module: c.node, defNS: c.defNS, nodes: &w.whenNodes, modules: w.modules, free: &w.freeCtx, doc: w.doc}
		w.whenNodes = 0
		if c.self {
			w.dummy = xnode{dummy: true, entry: child, parent: parent, name: name, index: -1}
			ctx.setDummy(&w.dummy, name)
		}
		return evalBool(c.when, ctx)
	}
	return triUnknown
}

// features returns the supported features, nil when not set.
func (v *Validator) features() map[string]bool {
	if v.moduleSet == nil {
		return nil
	}
	return v.moduleSet.features
}

// fexpr is a parsed if-feature expression (RFC 7950 7.20.2).
type fexpr interface {
	eval(node yang.Node, features map[string]bool) tri
}

type fNot struct{ e fexpr }

func (f fNot) eval(n yang.Node, fs map[string]bool) tri { return f.e.eval(n, fs).not() }

type fBin struct {
	or   bool
	l, r fexpr
}

func (f fBin) eval(n yang.Node, fs map[string]bool) tri {
	l, r := f.l.eval(n, fs), f.r.eval(n, fs)
	if f.or {
		return l.or(r)
	}
	return l.and(r)
}

type fRef struct{ prefix, name string }

// eval resolves the feature's prefix in the module the expression is
// written in; a prefix it can't resolve is unknown.
func (f fRef) eval(n yang.Node, fs map[string]bool) tri {
	mod := yang.FindModuleByPrefix(n, f.prefix)
	if mod == nil {
		return triUnknown
	}
	modName := mod.Name
	if mod.Kind() == "submodule" && mod.BelongsTo != nil {
		modName = mod.BelongsTo.Name
	}
	return triOf(fs[modName+":"+f.name])
}

// parseFeatureExpr parses an if-feature expression: feature names joined
// by "not", "and", "or" and parentheses.
func parseFeatureExpr(s string) (fexpr, error) {
	toks := strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ").Replace(s))
	pos := 0
	var parseOr, parseAnd, parseFactor func() (fexpr, error)
	parseFactor = func() (fexpr, error) {
		if pos >= len(toks) {
			return nil, errUnsupported
		}
		t := toks[pos]
		pos++
		switch t {
		case "not":
			e, err := parseFactor()
			if err != nil {
				return nil, err
			}
			return fNot{e}, nil
		case "(":
			e, err := parseOr()
			if err != nil {
				return nil, err
			}
			if pos >= len(toks) || toks[pos] != ")" {
				return nil, errUnsupported
			}
			pos++
			return e, nil
		case ")", "and", "or":
			return nil, errUnsupported
		}
		prefix, name, ok := strings.Cut(t, ":")
		if !ok {
			prefix, name = "", t
		}
		return fRef{prefix, name}, nil
	}
	parseAnd = func() (fexpr, error) {
		l, err := parseFactor()
		if err != nil {
			return nil, err
		}
		for pos < len(toks) && toks[pos] == "and" {
			pos++
			r, err := parseFactor()
			if err != nil {
				return nil, err
			}
			l = fBin{l: l, r: r}
		}
		return l, nil
	}
	parseOr = func() (fexpr, error) {
		l, err := parseAnd()
		if err != nil {
			return nil, err
		}
		for pos < len(toks) && toks[pos] == "or" {
			pos++
			r, err := parseAnd()
			if err != nil {
				return nil, err
			}
			l = fBin{or: true, l: l, r: r}
		}
		return l, nil
	}
	e, err := parseOr()
	if err != nil {
		return nil, err
	}
	if pos != len(toks) {
		return nil, errUnsupported
	}
	return e, nil
}

// SetFeatures sets the features the modules support (RFC 7950 7.20.1),
// each "module:feature", or a feature name alone for that feature of
// every module that defines it. Call it after ProcessAllModules, before
// validating. With the features set, an if-feature is evaluated: a node
// under an unsupported feature does not exist, so its data is an error and
// nothing is required of it, and the mandatory nodes and min-elements of a
// node under supported features apply. Without (nil, the default) an
// if-feature is not evaluated: nothing is required of the nodes under it,
// and their data is checked as if they existed. An empty list supports no
// feature. A name no loaded module defines is left out, so one list can
// serve several module sets: SetFeatures returns those names, and each
// validation warns about them (featureWarning).
func (ms *ModuleSet) SetFeatures(names []string) (unknown []string) {
	if names == nil {
		ms.features = nil
		ms.unknownFeatures = nil
		return nil
	}
	ms.mu.RLock()
	defined := map[string][]string{} // feature name -> "module:feature" of each module defining it
	all := map[string]bool{}
	add := func(m *yang.Module, owner string) {
		for _, f := range m.Feature {
			q := owner + ":" + f.Name
			if !all[q] {
				all[q] = true
				defined[f.Name] = append(defined[f.Name], q)
			}
		}
	}
	for _, m := range ms.mset.Modules {
		add(m, m.Name)
	}
	for _, m := range ms.mset.SubModules {
		if m.BelongsTo != nil {
			add(m, m.BelongsTo.Name)
		}
	}
	ms.mu.RUnlock()
	features := map[string]bool{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if strings.Contains(n, ":") {
			if !all[n] {
				unknown = append(unknown, n)
			}
			features[n] = true // harmless: no if-feature names it
			continue
		}
		if len(defined[n]) == 0 {
			unknown = append(unknown, n)
		}
		for _, q := range defined[n] {
			features[q] = true
		}
	}
	sort.Strings(unknown)
	ms.features = features
	ms.unknownFeatures = unknown
	ms.unmetFeatures = ms.dropUnmetFeatures(features)
	return unknown
}

// dropUnmetFeatures removes from features those whose if-features (RFC
// 7950 7.20.1: the features a feature depends on) don't hold, until all
// remaining hold, and returns them, sorted. A server can't support such a
// feature; yangson rejects a YANG library that lists one.
func (ms *ModuleSet) dropUnmetFeatures(features map[string]bool) []string {
	ms.mu.RLock()
	type feat struct {
		q    string
		f    *yang.Feature
		cond []fexpr
	}
	var all []feat
	add := func(m *yang.Module, owner string) {
		for _, f := range m.Feature {
			q := owner + ":" + f.Name
			if !features[q] || len(f.IfFeature) == 0 {
				continue
			}
			ft := feat{q: q, f: f}
			for _, iff := range f.IfFeature {
				if iff == nil {
					continue
				}
				if e, err := parseFeatureExpr(iff.Name); err == nil {
					ft.cond = append(ft.cond, e)
				}
			}
			all = append(all, ft)
		}
	}
	for _, m := range ms.mset.Modules {
		add(m, m.Name)
	}
	for _, m := range ms.mset.SubModules {
		if m.BelongsTo != nil {
			add(m, m.BelongsTo.Name)
		}
	}
	ms.mu.RUnlock()
	var dropped []string
	for changed := true; changed; {
		changed = false
		for _, ft := range all {
			if !features[ft.q] {
				continue
			}
			for _, e := range ft.cond {
				if e.eval(ft.f, features) == triFalse {
					delete(features, ft.q)
					dropped = append(dropped, ft.q)
					changed = true
					break
				}
			}
		}
	}
	sort.Strings(dropped)
	return dropped
}

// featureWarning is the warning about the feature names SetFeatures was
// given that no loaded module defines, nil when there are none.
func (w *walker) featureWarning() *ValidationError {
	ms := w.v.moduleSet
	if ms == nil || len(ms.unknownFeatures) == 0 && len(ms.unmetFeatures) == 0 {
		return nil
	}
	var parts []string
	if len(ms.unknownFeatures) > 0 {
		parts = append(parts, fmt.Sprintf("YANGModules.Features names %s, which no loaded YANG module defines; ignored",
			strings.Join(ms.unknownFeatures, ", ")))
	}
	if len(ms.unmetFeatures) > 0 {
		parts = append(parts, fmt.Sprintf("YANGModules.Features names %s, whose if-feature (the features it depends on, RFC 7950 7.20.1) is false; not supported",
			strings.Join(ms.unmetFeatures, ", ")))
	}
	return &ValidationError{
		GroupName: w.group,
		Message:   strings.Join(parts, "; "),
		once:      true,
	}
}
