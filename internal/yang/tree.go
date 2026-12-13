package yang

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// The YANG tree: a module's schema as RFC 8340 draws it (the layout of
// `pyang -f tree`), built from goyang's entries, with each node's details
// for a viewer. The gottp command's `yang tree` prints it and the editor's
// YANG viewer shows it.

// Tree is one module's schema tree.
type Tree struct {
	// Keyword is "module" or "submodule".
	Keyword string `json:"keyword"`
	// Module is the module's (or submodule's) name.
	Module string `json:"module"`
	// BelongsTo is a submodule's module.
	BelongsTo string `json:"belongs_to,omitempty"`
	// Data are the module's top-level data nodes.
	Data []*TreeNode `json:"data,omitempty"`
	// Augments are the module's augments of other modules' nodes. An
	// augment of the module's own nodes is in Data, where it adds them.
	Augments []*TreeAugment `json:"augments,omitempty"`
	// RPCs and Notifications are the module's rpcs and notifications.
	RPCs          []*TreeNode `json:"rpcs,omitempty"`
	Notifications []*TreeNode `json:"notifications,omitempty"`
}

// TreeAugment is an augment of another module's node.
type TreeAugment struct {
	// Target is the augment's argument, as written.
	Target string      `json:"target"`
	Nodes  []*TreeNode `json:"nodes"`
	// targetPath is Target's node names, prefixes cut (Filter).
	targetPath []string
}

// TreeNode is one schema node of a Tree.
type TreeNode struct {
	// Name is the node's name; Prefix is set (to its module's own prefix)
	// when the node is another module's, added by an augment.
	Name   string `json:"name"`
	Prefix string `json:"prefix,omitempty"`
	// Kind is the YANG keyword: container, list, leaf, leaf-list, choice,
	// case, anydata, anyxml, rpc, action, notification, input or output.
	Kind string `json:"kind"`
	// Status is "deprecated" or "obsolete"; empty for current.
	Status string `json:"status,omitempty"`
	// Config is the RFC 8340 flags, as pyang gives them: "rw"
	// (configuration), "ro" (state, an output's or a top-level
	// notification's node), "-w" (an input's), "-x" (an rpc or action), "-n"
	// (a notification); empty for a case and for the nodes of a notification
	// inside a data node (pyang prints "+--" with no flags for them).
	Config string `json:"config,omitempty"`
	// Type is the type as the tree shows it: the type statement's argument
	// as written, "-> <path>" for a leafref, "<anydata>" or "<anyxml>".
	Type string `json:"type,omitempty"`
	// Keys are a list's keys.
	Keys []string `json:"keys,omitempty"`
	// Key is set on a list's key leaf.
	Key bool `json:"key,omitempty"`
	// Mandatory is set on a mandatory leaf, anydata, anyxml or choice.
	Mandatory bool `json:"mandatory,omitempty"`
	// Presence is a presence container's presence text.
	Presence   string   `json:"presence,omitempty"`
	IfFeatures []string `json:"if_features,omitempty"`
	// The node's limits and other properties, as the module states them.
	Range    string   `json:"range,omitempty"`
	Length   string   `json:"length,omitempty"`
	Patterns []string `json:"patterns,omitempty"`
	// InvertMatchPatterns are the patterns with "modifier invert-match":
	// a value must not match them.
	InvertMatchPatterns []string `json:"invert_match_patterns,omitempty"`
	Enums               []string `json:"enums,omitempty"`
	Bits                []string `json:"bits,omitempty"`
	MinElements         uint64   `json:"min_elements,omitempty"`
	MaxElements         string   `json:"max_elements,omitempty"`
	OrderedBy           string   `json:"ordered_by,omitempty"`
	Unique              []string `json:"unique,omitempty"`
	When                []string `json:"when,omitempty"`
	// InheritedWhen are the when conditions of the uses and augment
	// statements that added the node: it exists only when they hold too.
	InheritedWhen []string `json:"inherited_when,omitempty"`
	Must          []string `json:"must,omitempty"`
	// Default is a leaf's or choice's default, or a leaf-list's defaults,
	// refines applied.
	Default []string `json:"default,omitempty"`
	// DefaultFromType says Default is the type's (a typedef's): the node
	// states none.
	DefaultFromType bool   `json:"default_from_type,omitempty"`
	Units           string `json:"units,omitempty"`
	// UnitsFromType says Units are the type's (a typedef's).
	UnitsFromType bool   `json:"units_from_type,omitempty"`
	Description   string `json:"description,omitempty"`
	// File and Line say where the node's statement is: the name the
	// module or submodule holding it was loaded under (Source.Name) and
	// its 1-based line. A node a grouping adds is at its line in the
	// grouping. Line is 0 when unknown.
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	// Binding is the node's data path as a template's yang= names it,
	// "<module>:<node>/<node>...", with no choice or case. Empty for a
	// choice, a case, and the nodes of an rpc, action or notification.
	Binding  string      `json:"binding,omitempty"`
	Children []*TreeNode `json:"children,omitempty"`

	// unfiltered is the node's Children before Filter cut them: pyang
	// sizes a choice's or case's column over all its children, shown or
	// not.
	unfiltered []*TreeNode
	filtered   bool
}

// BuildTree builds the tree of the module (or submodule) in main. lookup
// finds the text of the modules and submodules it imports and includes,
// and theirs, by name and, when the import or include gives one, revision
// (else it should give the latest); for a submodule, also the module it
// belongs to.
// Only the modules main needs are loaded, so the tree shows what pyang's
// shows for main alone: no other module's augments.
func BuildTree(main Source, lookup func(name, revision string) (Source, bool)) (*Tree, error) {
	stmts, err := yang.Parse(main.Content, main.Name)
	if err != nil {
		return nil, fmt.Errorf("%s doesn't parse as YANG: %w", main.Name, err)
	}
	if len(stmts) != 1 || (stmts[0].Keyword != "module" && stmts[0].Keyword != "submodule") {
		return nil, fmt.Errorf("%s must hold exactly one module or submodule", main.Name)
	}
	top := stmts[0]
	srcs := []Source{main}
	loaded := map[string]bool{top.Argument: true}
	var missing []string
	queue := []*yang.Statement{top}
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		for _, sub := range s.SubStatements() {
			if sub.Keyword != "import" && sub.Keyword != "include" && sub.Keyword != "belongs-to" {
				continue
			}
			name := sub.Argument
			if loaded[name] {
				continue
			}
			loaded[name] = true
			rev := ""
			if r := subStmt(sub, "revision-date"); r != nil {
				rev = r.Argument
			}
			src, ok := lookup(name, rev)
			if !ok {
				missing = append(missing, name)
				continue
			}
			if src.Err != nil {
				return nil, fmt.Errorf("%s (which %s needs): %w", name, top.Argument, src.Err)
			}
			ss, err := yang.Parse(src.Content, src.Name)
			if err != nil {
				return nil, fmt.Errorf("%s (which %s needs) doesn't parse as YANG: %w", name, top.Argument, err)
			}
			if len(ss) != 1 || ss[0].Argument != name {
				return nil, fmt.Errorf("the text found for %s (which %s needs) doesn't hold module %s", name, top.Argument, name)
			}
			srcs = append(srcs, src)
			queue = append(queue, ss[0])
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("%s needs %s, which %s not found", top.Argument, strings.Join(missing, ", "), map[bool]string{true: "was", false: "were"}[len(missing) == 1])
	}
	ms, err := BuildModuleSet(srcs, nil)
	if err != nil {
		return nil, err
	}
	return ms.tree(top.Keyword, top.Argument)
}

// cfg is a node's config as pyang works it out (its i_config): true,
// false, or none for the nodes of an rpc, action or notification.
type cfg int8

const (
	cfgNone cfg = iota
	cfgTrue
	cfgFalse
)

// tree builds the Tree of module (or submodule) name of ms.
func (ms *ModuleSet) tree(keyword, name string) (*Tree, error) {
	b := &treeBuilder{ms: ms, v: NewValidator(ms), usesDone: map[*yang.Entry]map[*yang.Uses]bool{}, augCtx: map[*yang.Entry]walkCtx{}, augRank: map[*yang.Augment]int{}, mention: map[string]int{}}
	t := &Tree{Keyword: keyword, Module: name}
	var root *yang.Entry
	var mod *yang.Module
	if keyword == "submodule" {
		mod = ms.mset.SubModules[name]
		if mod == nil {
			return nil, fmt.Errorf("submodule %s didn't load", name)
		}
		if mod.BelongsTo != nil {
			t.BelongsTo = mod.BelongsTo.Name
		}
		// A submodule's tree is pyang's: its module's nodes that it and
		// the submodules it includes define, with their augments applied
		// (and no others').
		b.modName = t.BelongsTo
		var ok bool
		if root, ok = ms.GetSchema(t.BelongsTo); !ok {
			return nil, fmt.Errorf("submodule %s: module %s has no schema", name, t.BelongsTo)
		}
		b.sub = mod
	} else {
		var ok bool
		mod, ok = ms.GetModule(name)
		if !ok {
			return nil, fmt.Errorf("module %s didn't load", name)
		}
		root, ok = ms.GetSchema(name)
		if !ok {
			return nil, fmt.Errorf("module %s has no schema", name)
		}
		b.modName = name
	}
	if errs := root.GetErrors(); len(errs) > 0 {
		return nil, fmt.Errorf("module %s: %w", name, errors.Join(errs...))
	}
	// The includes the text states (gottp links a submodule to its module
	// and sibling submodules with includes of its own: linkSubmoduleScopes).
	mods := []*yang.Module{mod}
	stated := subArgs(mod.Statement(), "include")
	for _, inc := range mod.Include {
		if inc.Module != nil && containsString(stated, inc.Name) {
			mods = append(mods, inc.Module)
		}
	}
	own := includedUnits(mod)
	b.own = own
	b.rankAugments(mod, own)
	// Top-level data nodes are configuration (pyang walks them with
	// config true); node gives an rpc or notification none.
	for _, c := range b.children(root) {
		switch {
		case isOperation(c.e):
			if n := b.node(c, "rpc", "", root, cfgTrue); n != nil {
				t.RPCs = append(t.RPCs, n)
			}
		case c.e.Kind == yang.NotificationEntry:
			if n := b.node(c, "notification", "", root, cfgTrue); n != nil {
				t.Notifications = append(t.Notifications, n)
			}
		default:
			if n := b.node(c, "data", b.modName+":", root, cfgTrue); n != nil {
				t.Data = append(t.Data, n)
			}
		}
	}
	// Augments of other modules' nodes, the module's and its included
	// submodules', in their order.
	for _, m := range mods {
		for _, a := range m.Augment {
			// goyang links a submodule's scope to its module's: keep the
			// augments the shown text holds.
			if r := yang.RootNode(a); r == nil || !own[r.Name] {
				continue
			}
			target := ms.augmentTarget(root, a)
			if target == nil {
				continue
			}
			if tm, err := instantiatingModule(target); err == nil && tm == b.modName {
				continue // an augment of the module's own node: in Data
			}
			mode := "augment"
			switch target.Kind {
			case yang.InputEntry:
				mode = "input"
			case yang.OutputEntry:
				mode = "output"
			case yang.NotificationEntry:
				mode = "notification"
			}
			ta := &TreeAugment{Target: a.Name, targetPath: pathSteps(a.Name)}
			binding := ""
			if mode == "augment" {
				if tb := bindingOf(target); tb != "" {
					binding = tb + "/"
				}
			}
			// The augment's nodes take the target's config (pyang's
			// v_inherit_properties on each node an augment adds).
			inherited := b.cfgOf(target, 0)
			var adds []child
			var uaugs []usesAugment
			b.walk(a, a.Statement(), walkCtx{}, func(n string, ctx walkCtx) {
				if ce := target.Dir[n]; ce != nil {
					adds = append(adds, child{e: ce, aug: a.Statement(), ctx: ctx})
				}
			}, func(u *yang.Uses, ctx walkCtx) { uaugs = append(uaugs, usesAugment{u, ctx}) })
			for _, ua := range uaugs {
				b.applyUsesAugment(target, ua.u, ua.ctx)
			}
			for _, c := range adds {
				// A node (not a case) an augment adds to a choice is in an
				// implicit case goyang makes; pyang's augment section
				// draws the node with no case line (the module's own tree
				// draws the case).
				if kindOf(c.e) == "case" && len(c.e.Dir) == 1 {
					if st := statementOf(c.e); st == nil || st.Keyword != "case" {
						for _, x := range c.e.Dir {
							c.e = x
						}
					}
				}
				if n := b.node(c, mode, binding, target, inherited); n != nil {
					ta.Nodes = append(ta.Nodes, n)
				}
			}
			if len(ta.Nodes) > 0 {
				t.Augments = append(t.Augments, ta)
			}
		}
	}
	return t, nil
}

// includedUnits returns the names of mod and of the submodules its text
// includes, and theirs, in turn.
func includedUnits(mod *yang.Module) map[string]bool {
	own := map[string]bool{}
	var visit func(m *yang.Module)
	visit = func(m *yang.Module) {
		if own[m.Name] {
			return
		}
		own[m.Name] = true
		stated := subArgs(m.Statement(), "include")
		for _, inc := range m.Include {
			if inc.Module != nil && containsString(stated, inc.Name) {
				visit(inc.Module)
			}
		}
	}
	visit(mod)
	return own
}

// rankAugments fills augRank and mention for the augments of mod and of
// the submodules it includes (own names them all).
func (b *treeBuilder) rankAugments(mod *yang.Module, own map[string]bool) {
	rank := 0
	visited := map[string]bool{}
	var visit func(m *yang.Module)
	visit = func(m *yang.Module) {
		if visited[m.Name] {
			return
		}
		visited[m.Name] = true
		stated := subArgs(m.Statement(), "include")
		for _, inc := range m.Include {
			if inc.Module != nil && containsString(stated, inc.Name) && own[inc.Module.Name] {
				visit(inc.Module)
			}
		}
		for _, a := range m.Augment {
			if r := yang.RootNode(a); r == nil || !own[r.Name] {
				continue
			}
			rank++
			b.augRank[a] = rank
			steps := pathSteps(a.Name)
			for k := 1; k <= len(steps); k++ {
				b.note(strings.Join(steps[:k], "/"), rank)
			}
		}
	}
	visit(mod)
}

// note records rank as a mention of the node at path when it is the first.
func (b *treeBuilder) note(path string, rank int) {
	if r, ok := b.mention[path]; !ok || rank < r {
		b.mention[path] = rank
	}
}

// schemaPath returns e's schema node names from its module down, joined by
// "/" (choices, cases, input and output included, as augment paths name
// them).
func schemaPath(e *yang.Entry) string {
	var names []string
	for ; e != nil && e.Parent != nil; e = e.Parent {
		names = append(names, e.Name)
	}
	for i, j := 0, len(names)-1; i < j; i, j = i+1, j-1 {
		names[i], names[j] = names[j], names[i]
	}
	return strings.Join(names, "/")
}

// augmentTarget finds the entry augment a of root's module targets.
func (ms *ModuleSet) augmentTarget(root *yang.Entry, a *yang.Augment) *yang.Entry {
	steps := strings.Split(strings.TrimPrefix(a.Name, "/"), "/")
	if len(steps) == 0 {
		return nil
	}
	first := steps[0]
	prefix, _, ok := strings.Cut(first, ":")
	modName := ""
	if ok {
		if m := yang.FindModuleByPrefix(a, prefix); m != nil {
			modName = m.Name
			if m.Kind() == "submodule" && m.BelongsTo != nil {
				modName = m.BelongsTo.Name
			}
		}
	}
	e := root
	if modName != "" {
		if r, ok := ms.GetSchema(modName); ok {
			e = r
		}
	}
	return descend(e, steps)
}

// descend follows the schema node names steps (prefixes cut) down from e,
// into an rpc's or action's input and output too.
func descend(e *yang.Entry, steps []string) *yang.Entry {
	for _, s := range steps {
		if _, n, ok := strings.Cut(s, ":"); ok {
			s = n
		}
		next := e.Dir[s]
		if next == nil && e.RPC != nil {
			switch s {
			case "input":
				next = e.RPC.Input
			case "output":
				next = e.RPC.Output
			}
			// goyang gives an rpc with no input (or output) statement an
			// empty one with no parent and no statement; an augment can
			// still add to it (#883). Hang it under its rpc so its module
			// and config can be found.
			if next != nil && next.Parent == nil {
				next.Parent = e
			}
		}
		if next == nil {
			return nil
		}
		e = next
	}
	return e
}

type treeBuilder struct {
	ms *ModuleSet
	v  *Validator
	// modName is the module whose tree it is (a submodule's module).
	modName string
	// usesDone holds, per entry, the uses whose augment was applied under
	// it; augCtx the walkCtx of the entries applyUsesAugment adds to
	// Augmented.
	usesDone map[*yang.Entry]map[*yang.Uses]bool
	augCtx   map[*yang.Entry]walkCtx
	// augRank orders the module's augments as pyang applies them: its
	// included submodules' (in include order, depth first), then its own,
	// each in statement order. mention holds, per schema node path (names
	// joined by "/"), the first rank whose augment adds that node or names
	// it on its target path: pyang places a node an augment's path names
	// before it exists where that augment would add it.
	augRank map[*yang.Augment]int
	mention map[string]int
	// sub is the submodule whose tree it is (nil for a module); own holds
	// the names of the module or submodule and of the submodules it
	// includes.
	sub *yang.Module
	own map[string]bool
}

// walkCtx is what the uses and augment statements on the way to a node
// give it: their if-features (RFC 7950 7.21.2: a uses' if-feature applies
// to every node it adds) and their when conditions.
type walkCtx struct {
	feats, whens []string
}

// with returns c plus s's if-features and when.
func (c walkCtx) with(s *yang.Statement) walkCtx {
	return walkCtx{
		feats: append(append([]string(nil), c.feats...), subArgs(s, "if-feature")...),
		whens: append(append([]string(nil), c.whens...), subArgs(s, "when")...),
	}
}

// child is a child entry and, when an augment added it, the augment.
type child struct {
	e   *yang.Entry
	aug *yang.Statement
	ctx walkCtx
}

// usesAugment is a uses' augment (RFC 7950 7.17: it augments a node the
// uses adds) and the walkCtx of the uses.
type usesAugment struct {
	u   *yang.Uses
	ctx walkCtx
}

// dataKeywords are the statements that add a node to the tree.
var dataKeywords = map[string]bool{
	"container": true, "leaf": true, "leaf-list": true, "list": true,
	"choice": true, "case": true, "anydata": true, "anyxml": true,
	"rpc": true, "action": true, "notification": true,
}

// walk calls add with the name of each node statement s (of AST node n)
// adds, in their order: a uses adds its grouping's (in place), an include
// its submodule's. usesAug, when not nil, is called with each uses that
// has an augment.
func (b *treeBuilder) walk(n yang.Node, s *yang.Statement, ctx walkCtx, add func(string, walkCtx), usesAug func(*yang.Uses, walkCtx)) {
	b.walkDepth(n, s, ctx, add, usesAug, 0)
}

func (b *treeBuilder) walkDepth(n yang.Node, s *yang.Statement, ctx walkCtx, add func(string, walkCtx), usesAug func(*yang.Uses, walkCtx), depth int) {
	if s == nil || depth > 64 {
		return
	}
	for _, sub := range s.SubStatements() {
		switch {
		case dataKeywords[sub.Keyword]:
			add(sub.Argument, ctx)
		case sub.Keyword == "input" || sub.Keyword == "output":
			add(sub.Keyword, ctx)
		case sub.Keyword == "uses":
			inner := ctx.with(sub)
			if g := yang.FindGrouping(n, sub.Argument, map[string]bool{}); g != nil {
				b.walkDepth(g, g.Statement(), inner, add, usesAug, depth+1)
			}
			if usesAug != nil {
				if u := usesNode(n, sub); u != nil && u.Augment != nil {
					usesAug(u, inner)
				}
			}
		case sub.Keyword == "include":
			if m, ok := n.(*yang.Module); ok {
				for _, inc := range m.Include {
					if inc.Name == sub.Argument && inc.Module != nil {
						b.walkDepth(inc.Module, inc.Module.Statement(), ctx, add, usesAug, depth+1)
					}
				}
			}
		}
	}
}

// usesNode returns the uses of AST node n whose statement is s.
func usesNode(n yang.Node, s *yang.Statement) *yang.Uses {
	v := reflect.ValueOf(n)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil
	}
	f := v.Elem().FieldByName("Uses")
	if !f.IsValid() {
		return nil
	}
	us, ok := f.Interface().([]*yang.Uses)
	if !ok {
		return nil
	}
	for _, u := range us {
		if u != nil && u.Statement() == s {
			return u
		}
	}
	return nil
}

// applyUsesAugment adds the nodes of u's augment to its target, a node u
// adds under e (goyang applies only a module's own augments). The nodes
// are copies, as a grouping's uses (and so its augment) can be used in
// several places.
func (b *treeBuilder) applyUsesAugment(e *yang.Entry, u *yang.Uses, ctx walkCtx) {
	if b.usesDone[e] == nil {
		b.usesDone[e] = map[*yang.Uses]bool{}
	}
	if b.usesDone[e][u] {
		return
	}
	b.usesDone[e][u] = true
	target := descend(e, pathSteps(u.Augment.Name))
	if target == nil {
		return
	}
	ae := yang.ToEntry(u.Augment)
	if ae == nil || len(ae.Errors) > 0 {
		return
	}
	cp := dupEntry(ae, target, 0)
	for name, ce := range cp.Dir {
		if target.Dir == nil {
			target.Dir = map[string]*yang.Entry{}
		}
		if _, ok := target.Dir[name]; !ok {
			ce.Parent = target
			target.Dir[name] = ce
		}
	}
	target.Augmented = append(target.Augmented, cp)
	b.augCtx[cp] = ctx
}

// dupEntry returns a copy of e and its children under parent.
func dupEntry(e, parent *yang.Entry, depth int) *yang.Entry {
	if e == nil || depth > 64 {
		return e
	}
	c := *e
	c.Parent = parent
	if e.Dir != nil {
		c.Dir = make(map[string]*yang.Entry, len(e.Dir))
		for k, v := range e.Dir {
			c.Dir[k] = dupEntry(v, &c, depth+1)
		}
	}
	if e.RPC != nil {
		r := *e.RPC
		r.Input = dupEntry(e.RPC.Input, &c, depth+1)
		r.Output = dupEntry(e.RPC.Output, &c, depth+1)
		c.RPC = &r
	}
	return &c
}

// children returns e's children in the module's order (RFC 7950 7.13: a
// uses adds its grouping's nodes in its place), then those augments add,
// in the augments' order, then any other (such as an implicit case's
// node) by name.
func (b *treeBuilder) children(e *yang.Entry) []child {
	if e.RPC != nil {
		var out []child
		if in := e.RPC.Input; in != nil && len(in.Dir) > 0 {
			out = append(out, child{e: in})
		}
		if o := e.RPC.Output; o != nil && len(o.Dir) > 0 {
			out = append(out, child{e: o})
		}
		return out
	}
	seen := map[string]bool{}
	var out []child
	collect := func(aug *yang.Statement) func(string, walkCtx) {
		return func(name string, ctx walkCtx) {
			if seen[name] {
				return
			}
			if ce := e.Dir[name]; ce != nil {
				seen[name] = true
				out = append(out, child{e: ce, aug: aug, ctx: ctx})
			}
		}
	}
	var uaugs []usesAugment
	ua := func(u *yang.Uses, ctx walkCtx) { uaugs = append(uaugs, usesAugment{u, ctx}) }
	switch {
	case b.sub != nil && e.Parent == nil:
		b.walk(b.sub, b.sub.Statement(), walkCtx{}, collect(nil), ua)
	case e.Node != nil:
		b.walk(e.Node, e.Node.Statement(), walkCtx{}, collect(nil), ua)
	}
	// The augments' nodes, in pyang's order: by the rank of the augment
	// that adds a node, or of an earlier augment whose path names it.
	augs := make([]*yang.Entry, 0, len(e.Augmented))
	for _, a := range e.Augmented {
		if a != nil && a.Node != nil && b.shows(a) {
			augs = append(augs, a)
		}
	}
	sort.SliceStable(augs, func(i, j int) bool { return b.rankOf(augs[i]) < b.rankOf(augs[j]) })
	nOwn := len(out)
	for _, a := range augs {
		b.walk(a.Node, a.Node.Statement(), b.augCtx[a], collect(a.Node.Statement()), ua)
	}
	if len(b.mention) > 0 && len(out) > nOwn+1 {
		base := schemaPath(e)
		if base != "" {
			base += "/"
		}
		ranks := map[*yang.Entry]int{}
		for _, a := range augs {
			r := b.rankOf(a)
			for name := range a.Dir {
				k := r
				if m, ok := b.mention[base+name]; ok && m < k {
					k = m
				}
				if ce := e.Dir[name]; ce != nil {
					ranks[ce] = k
				}
			}
		}
		added := out[nOwn:]
		sort.SliceStable(added, func(i, j int) bool { return ranks[added[i].e] < ranks[added[j].e] })
	}
	// A uses' augment adds to a node below e: apply it before that node's
	// children are listed.
	for _, u := range uaugs {
		b.applyUsesAugment(e, u.u, u.ctx)
	}
	var rest []string
	for name := range e.Dir {
		// A submodule's tree has none of the nodes its module's other
		// submodules add.
		if !seen[name] && (b.sub == nil || e.Parent != nil && !b.hiddenAugment(e.Dir[name])) {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	for _, name := range rest {
		out = append(out, child{e: e.Dir[name]})
	}
	return out
}

// shows reports whether the nodes of a (an entry in a target's Augmented)
// are in the tree: in a submodule's tree, an augment of its module's other
// submodules is not.
func (b *treeBuilder) shows(a *yang.Entry) bool {
	au, ok := a.Node.(*yang.Augment)
	if b.sub == nil || !ok {
		return true
	}
	if _, ranked := b.augRank[au]; ranked {
		return true
	}
	r := yang.RootNode(au)
	if r == nil {
		return true
	}
	unit := r.Name
	if r.Kind() == "submodule" && r.BelongsTo != nil {
		unit = r.BelongsTo.Name
	}
	return unit != b.modName && !b.own[r.Name]
}

// hiddenAugment reports whether ce comes from an augment a submodule's
// tree doesn't show.
func (b *treeBuilder) hiddenAugment(ce *yang.Entry) bool {
	if ce == nil || ce.Node == nil {
		return false
	}
	for n := ce.Node; n != nil; n = n.ParentNode() {
		if au, ok := n.(*yang.Augment); ok {
			return !b.shows(&yang.Entry{Node: au})
		}
	}
	return false
}

// rankOf returns the rank of the augment whose entry (in a target's
// Augmented) a is: a uses' augment comes first (pyang applies it as it
// expands the grouping), an augment of another module last.
func (b *treeBuilder) rankOf(a *yang.Entry) int {
	if au, ok := a.Node.(*yang.Augment); ok {
		if r, ok := b.augRank[au]; ok {
			return r
		}
	}
	if _, ok := b.augCtx[a]; ok {
		return 0
	}
	return math.MaxInt32
}

// kindOf returns e's YANG keyword.
func kindOf(e *yang.Entry) string {
	switch {
	case isOperation(e):
		if e.Node != nil && e.Node.Kind() == "action" {
			return "action"
		}
		return "rpc"
	case e.Kind == yang.NotificationEntry:
		return "notification"
	case e.Kind == yang.InputEntry:
		return "input"
	case e.Kind == yang.OutputEntry:
		return "output"
	case e.Kind == yang.AnyDataEntry:
		return "anydata"
	case e.Kind == yang.AnyXMLEntry:
		return "anyxml"
	case e.IsChoice():
		return "choice"
	case e.IsCase():
		return "case"
	case e.IsList():
		return "list"
	case e.IsLeafList():
		return "leaf-list"
	case e.IsLeaf():
		return "leaf"
	}
	return "container"
}

// subArgs returns the arguments of s's substatements with keyword kw.
func subArgs(s *yang.Statement, kw string) []string {
	if s == nil {
		return nil
	}
	var out []string
	for _, sub := range s.SubStatements() {
		if sub.Keyword == kw {
			out = append(out, sub.Argument)
		}
	}
	return out
}

func subStmt(s *yang.Statement, kw string) *yang.Statement {
	if s == nil {
		return nil
	}
	for _, sub := range s.SubStatements() {
		if sub.Keyword == kw {
			return sub
		}
	}
	return nil
}

var locationRE = regexp.MustCompile(`^(.*):(\d+):(\d+)$`)

// bindingOf returns e's data path as yang= names it: the module's name,
// then the names of the data nodes from the top (no choice or case).
func bindingOf(e *yang.Entry) string {
	var names []string
	var top *yang.Entry
	for x := e; x != nil && x.Parent != nil; x = x.Parent {
		top = x
		if x.IsChoice() || x.IsCase() {
			continue
		}
		if isOperation(x) || x.Kind == yang.NotificationEntry || x.Kind == yang.InputEntry || x.Kind == yang.OutputEntry {
			return ""
		}
		names = append(names, x.Name)
	}
	if top == nil || len(names) == 0 {
		return ""
	}
	mod, err := instantiatingModule(top)
	if err != nil {
		if mod = rootModuleOf(top); mod == "" {
			return ""
		}
	}
	for i, j := 0, len(names)-1; i < j; i, j = i+1, j-1 {
		names[i], names[j] = names[j], names[i]
	}
	return mod + ":" + strings.Join(names, "/")
}

// rootModuleOf names the module top, a top-level node, is in, when
// goyang's InstantiatingModule can't tell (two revisions of one module in
// the set make its namespace match both, #883): the module entry top hangs
// from, when that is a module (not a submodule) of top's own namespace.
// "" otherwise.
func rootModuleOf(top *yang.Entry) string {
	root := top.Parent
	if root == nil || root.Parent != nil || root.Node == nil {
		return ""
	}
	m, ok := root.Node.(*yang.Module)
	if !ok || m.Kind() != "module" || m.Namespace == nil {
		return ""
	}
	ns := top.Namespace()
	if ns == nil || ns.Name != m.Namespace.Name {
		return ""
	}
	return m.Name
}

// isOperation says e is an rpc or action. goyang leaves RPC nil for an
// action with no input and no output (#883), so the statement says too.
func isOperation(e *yang.Entry) bool {
	if e.RPC != nil {
		return true
	}
	if e.Node != nil {
		k := e.Node.Kind()
		return k == "rpc" || k == "action"
	}
	return false
}

// instantiatingModule is e.InstantiatingModule, but an error, not a
// panic, when goyang can't find e's module (an entry with no statement
// and no parent panics in goyang).
func instantiatingModule(e *yang.Entry) (mod string, err error) {
	defer func() {
		if r := recover(); r != nil {
			mod, err = "", fmt.Errorf("no module for %s: %v", e.Name, r)
		}
	}()
	return e.InstantiatingModule()
}

// statementOf returns e's statement, nil when it has none.
func statementOf(e *yang.Entry) *yang.Statement {
	if e == nil || e.Node == nil {
		return nil
	}
	return e.Node.Statement()
}

// addedByAugment reports whether an augment statement holds e's.
func addedByAugment(e *yang.Entry) bool {
	if e == nil || e.Node == nil {
		return false
	}
	p := e.Node.ParentNode()
	return p != nil && p.Kind() == "augment"
}

// configOf returns the config st (refined by refines, the last one
// winning) states, if any.
func configOf(st *yang.Statement, refines []*yang.Refine) (cfg, bool) {
	val := ""
	if c := subStmt(st, "config"); c != nil {
		val = c.Argument
	}
	for _, r := range refines {
		if r.Config != nil {
			val = r.Config.Name
		}
	}
	switch val {
	case "true":
		return cfgTrue, true
	case "false":
		return cfgFalse, true
	}
	return cfgNone, false
}

// cfgOf works out e's config as pyang does (v_inherit_properties): an
// rpc, action or notification and what it holds have none, unless an
// augment adds it (pyang then gives it the target's); a config statement
// sets it, else it is the parent's.
func (b *treeBuilder) cfgOf(e *yang.Entry, depth int) cfg {
	if e == nil || e.Parent == nil || depth > 64 {
		return cfgTrue
	}
	parent := b.cfgOf(e.Parent, depth+1)
	return ownCfg(kindOf(e), addedByAugment(e), parent, statementOf(e), e)
}

// ownCfg is a node's config given its parent's (inherited).
func ownCfg(kind string, byAugment bool, inherited cfg, st *yang.Statement, e *yang.Entry) cfg {
	if (kind == "rpc" || kind == "action" || kind == "notification") && !byAugment {
		return cfgNone
	}
	if inherited == cfgNone {
		return cfgNone
	}
	refines, _ := refinesFor(e)
	if v, ok := configOf(st, refines); ok {
		return v
	}
	return inherited
}

// prefixOf returns the prefix shown before e's name: its module's own
// prefix when e is another module's node, added by an augment.
func (b *treeBuilder) prefixOf(e *yang.Entry) string {
	if mod, err := instantiatingModule(e); err == nil && mod != b.modName {
		if m, ok := b.ms.GetModule(mod); ok && m.Prefix != nil {
			return m.Prefix.Name
		}
	}
	return ""
}

// node builds c's TreeNode, and those of its children; nil when an
// if-feature of it is false with every feature on (pyang drops such a
// node). mode is pyang's: "data", "augment", "input", "output", "rpc" or
// "notification". binding is the binding of c's parent plus "/"
// ("<module>:" at the top); "" under an rpc, action or notification.
// parent is c's parent entry, inherited its config.
func (b *treeBuilder) node(c child, mode, binding string, parent *yang.Entry, inherited cfg) *TreeNode {
	e := c.e
	kind := kindOf(e)
	if kind == "input" || kind == "output" {
		mode = kind
	}
	n := &TreeNode{Name: e.Name, Kind: kind, Prefix: b.prefixOf(e)}
	st := statementOf(e)
	refines, _ := refinesFor(e)
	own := ownCfg(kind, c.aug != nil, inherited, st, e)
	// pyang's flags (get_flags_str).
	switch {
	case kind == "case":
	case mode == "input":
		n.Config = "-w"
	case kind == "rpc" || kind == "action":
		n.Config = "-x"
	case kind == "notification":
		n.Config = "-n"
	case own == cfgTrue:
		n.Config = "rw"
	case own == cfgFalse || mode == "output" || mode == "notification":
		n.Config = "ro"
	}
	if s := subStmt(st, "status"); s != nil && s.Argument != "current" {
		n.Status = s.Argument
	}
	// An implicit case (RFC 7950 7.9.2) has no statement of its own: it
	// shows its node's status, as pyang's does, and nothing else of it.
	implicitCase := kind == "case" && (st == nil || st.Keyword != "case")
	if implicitCase {
		st = nil
		refines = nil
	}
	// if-features: the node's own, its uses', its refines', its
	// augment's.
	n.IfFeatures = subArgs(st, "if-feature")
	addFeats := func(fs []string) {
		for _, f := range fs {
			if !containsString(n.IfFeatures, f) {
				n.IfFeatures = append(n.IfFeatures, f)
			}
		}
	}
	if !implicitCase {
		addFeats(c.ctx.feats)
		for _, r := range refines {
			for _, f := range r.IfFeature {
				addFeats([]string{f.Name})
			}
		}
		if c.aug != nil {
			addFeats(subArgs(c.aug, "if-feature"))
		}
	}
	for _, f := range n.IfFeatures {
		if !ifFeatureOn(f) {
			return nil
		}
	}
	p := b.v.props(e)
	switch kind {
	case "leaf", "anydata", "anyxml", "choice":
		n.Mandatory = p.mandatory
	}
	if kind == "leaf" && parent != nil && parent.IsList() {
		for _, k := range strings.Fields(parent.Key) {
			if _, name, ok := strings.Cut(k, ":"); ok {
				k = name
			}
			if k == e.Name {
				n.Key = true
			}
		}
	}
	if kind == "container" {
		if ps := subStmt(st, "presence"); ps != nil {
			n.Presence = ps.Argument
		}
		for _, r := range refines {
			if r.Presence != nil {
				n.Presence = r.Presence.Name
			}
		}
	}
	if kind == "list" {
		if k := subStmt(st, "key"); k != nil {
			n.Keys = strings.Fields(k.Argument)
		}
		n.Unique = subArgs(st, "unique")
	}
	if kind == "list" || kind == "leaf-list" {
		n.MinElements = p.min
		if p.max != 0 && p.max != math.MaxUint64 {
			n.MaxElements = strconv.FormatUint(p.max, 10)
		}
		if ob := subStmt(st, "ordered-by"); ob != nil {
			n.OrderedBy = ob.Argument
		}
	}
	n.When = subArgs(st, "when")
	if !implicitCase {
		n.InheritedWhen = append(append([]string(nil), c.ctx.whens...), subArgs(c.aug, "when")...)
	}
	n.Must = subArgs(st, "must")
	n.Default = subArgs(st, "default")
	if !implicitCase {
		n.Description = e.Description
	}
	for _, r := range refines {
		for _, m := range r.Must {
			if m != nil {
				n.Must = append(n.Must, m.Name)
			}
		}
		if r.Default != nil {
			n.Default = []string{r.Default.Name}
		}
		if r.Description != nil {
			n.Description = r.Description.Name
		}
	}
	if u := subStmt(st, "units"); u != nil {
		n.Units = u.Argument
	} else {
		n.Units = e.Units
	}
	switch kind {
	case "leaf", "leaf-list":
		n.Type = typeName(st, b.ownPrefix(e))
		if t := e.Type; t != nil && t.Kind != yang.Yleafref {
			typeDetails(n, e, t)
		}
	case "anydata":
		n.Type = "<anydata>"
	case "anyxml":
		n.Type = "<anyxml>"
	}
	if st != nil {
		if m := locationRE.FindStringSubmatch(st.Location()); m != nil {
			n.File = m[1]
			n.Line, _ = strconv.Atoi(m[2])
		}
	}
	// A leaf with no default or units of its own takes its type's
	// (a typedef's, RFC 7950 7.3.4 and 7.6.1); a leaf-list too, with no
	// min-elements (7.7.2). Not a mandatory leaf or a key.
	if t := e.Type; t != nil && (kind == "leaf" || kind == "leaf-list") {
		if len(n.Default) == 0 && t.HasDefault && t.Default != "" && !n.Mandatory && !n.Key && n.MinElements == 0 {
			n.Default = []string{t.Default}
			n.DefaultFromType = true
		}
		if n.Units == "" && t.Units != "" {
			n.Units = t.Units
			n.UnitsFromType = true
		}
	}
	childBinding := ""
	switch {
	case binding == "" || mode != "data" && mode != "augment":
	case kind == "choice" || kind == "case":
		childBinding = binding
	case kind == "rpc" || kind == "action" || kind == "notification":
	default:
		n.Binding = binding + e.Name
		childBinding = n.Binding + "/"
	}
	for _, cc := range b.children(e) {
		cn := b.node(cc, mode, childBinding, e, own)
		// A choice's node that isn't a case is in an implicit case of its
		// name (RFC 7950 7.9.2), which pyang shows even when it drops the
		// node for its if-feature. goyang makes these cases in data
		// trees, not in an input, output or notification.
		if kind == "choice" && kindOf(cc.e) != "case" {
			ic := &TreeNode{Name: cc.e.Name, Kind: "case", Prefix: b.prefixOf(cc.e)}
			if s := subStmt(statementOf(cc.e), "status"); s != nil && s.Argument != "current" {
				ic.Status = s.Argument
			}
			if cn != nil {
				ic.Children = []*TreeNode{cn}
			}
			cn = ic
		}
		if cn != nil {
			n.Children = append(n.Children, cn)
		}
	}
	return n
}

// typeDetails sets n's limits from its type t, the type statement of e
// and the typedefs it is derived from: a range or length only when one of
// them states it (not a built-in type's own, such as decimal64's).
func typeDetails(n *TreeNode, e *yang.Entry, t *yang.YangType) {
	var ast *yang.Type
	switch x := e.Node.(type) {
	case *yang.Leaf:
		ast = x.Type
	case *yang.LeafList:
		ast = x.Type
	}
	// The type statements, the leaf's first, then each typedef's.
	var chain []*yang.Type
	for x, depth := ast, 0; x != nil && depth < 64; depth++ {
		chain = append(chain, x)
		if x.YangType == nil || x.YangType.Base == nil || x.YangType.Base == x {
			break
		}
		x = x.YangType.Base
	}
	var hasRange, hasLength bool
	for _, x := range chain {
		hasRange = hasRange || x.Range != nil
		hasLength = hasLength || x.Length != nil
	}
	if hasRange && len(t.Range) > 0 {
		n.Range = t.Range.String()
	}
	if hasLength && len(t.Length) > 0 {
		n.Length = t.Length.String()
	}
	// Patterns, the base type's first (as RFC 7950 9.4.6 ANDs them all),
	// each once.
	type pat struct {
		re     string
		invert bool
	}
	seen := map[pat]bool{}
	for i := len(chain) - 1; i >= 0; i-- {
		for _, p := range chain[i].Pattern {
			if p == nil {
				continue
			}
			k := pat{p.Name, p.Modifier != nil && p.Modifier.Name == "invert-match"}
			if seen[k] {
				continue
			}
			seen[k] = true
			if k.invert {
				n.InvertMatchPatterns = append(n.InvertMatchPatterns, k.re)
			} else {
				n.Patterns = append(n.Patterns, k.re)
			}
		}
	}
	if ast == nil {
		// No statement to read modifiers from: goyang's list.
		n.Patterns = append([]string(nil), t.Pattern...)
	}
	if t.Enum != nil {
		n.Enums = byValue(t.Enum)
	}
	if t.Bit != nil {
		n.Bits = byValue(t.Bit)
	}
}

// byValue returns an enumeration's names or bits' names in the order of
// their values or positions (the module's order, unless it sets them).
func byValue(et *yang.EnumType) []string {
	var names []string
	for _, v := range et.Values() {
		names = append(names, et.Name(v))
	}
	return names
}

// ifFeatureOn evaluates an if-feature expression (RFC 7950 7.20.2) with
// every feature on, as pyang does by default: "f" and "a or b" are true,
// "not f" and "a and not b" false. An expression it can't read is true.
func ifFeatureOn(expr string) bool {
	expr = strings.NewReplacer("(", " ( ", ")", " ) ").Replace(expr)
	toks := strings.Fields(expr)
	pos := 0
	var orExpr func() (bool, bool)
	var factor func() (bool, bool)
	factor = func() (bool, bool) {
		if pos >= len(toks) {
			return false, false
		}
		t := toks[pos]
		pos++
		switch t {
		case "not":
			v, ok := factor()
			return !v, ok
		case "(":
			v, ok := orExpr()
			if !ok || pos >= len(toks) || toks[pos] != ")" {
				return false, false
			}
			pos++
			return v, true
		case ")", "and", "or":
			return false, false
		}
		return true, true
	}
	andExpr := func() (bool, bool) {
		v, ok := factor()
		for ok && pos < len(toks) && toks[pos] == "and" {
			pos++
			var w bool
			w, ok = factor()
			v = v && w
		}
		return v, ok
	}
	orExpr = func() (bool, bool) {
		v, ok := andExpr()
		for ok && pos < len(toks) && toks[pos] == "or" {
			pos++
			var w bool
			w, ok = andExpr()
			v = v || w
		}
		return v, ok
	}
	v, ok := orExpr()
	if !ok || pos != len(toks) {
		return true
	}
	return v
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ownPrefix returns the prefix e's module gives itself.
func (b *treeBuilder) ownPrefix(e *yang.Entry) string {
	mod, err := instantiatingModule(e)
	if err != nil {
		return ""
	}
	if m, ok := b.ms.GetModule(mod); ok && m.Prefix != nil {
		return m.Prefix.Name
	}
	return ""
}

// typeName returns a leaf's or leaf-list's type as pyang's tree shows it
// (get_typename): the type statement's argument, or for a leafref
// "-> <path>" with each step's prefix shown only where the module changes.
func typeName(st *yang.Statement, ownPrefix string) string {
	t := subStmt(st, "type")
	if t == nil {
		return ""
	}
	if t.Argument != "leafref" {
		return t.Argument
	}
	p := subStmt(t, "path")
	if p == nil {
		return t.Argument
	}
	cur := ownPrefix
	var target []string
	for _, step := range strings.Split(p.Argument, "/") {
		prefix, name, ok := strings.Cut(step, ":")
		if !ok || prefix == cur {
			if ok {
				step = name
			}
			target = append(target, step)
			continue
		}
		target = append(target, prefix+":"+name)
		cur = prefix
	}
	return "-> " + strings.Join(target, "/")
}

// pathSteps splits a schema path into its node names, prefixes cut.
func pathSteps(path string) []string {
	path = strings.TrimPrefix(path, "/")
	if path == "" {
		return nil
	}
	steps := strings.Split(path, "/")
	for i, s := range steps {
		if _, n, ok := strings.Cut(s, ":"); ok {
			steps[i] = n
		}
	}
	return steps
}

// Filter returns the tree cut to the nodes on path, a schema node path
// ("/system/server", prefixes allowed, choices and cases named as pyang's
// --tree-path names them), and everything under its last node; ok is
// false when no node is on it. An augment section is kept when path
// starts with its target, and filtered by the rest of path.
func (t *Tree) Filter(path string) (*Tree, bool) {
	steps := pathSteps(path)
	if len(steps) == 0 {
		return t, true
	}
	out := &Tree{Keyword: t.Keyword, Module: t.Module, BelongsTo: t.BelongsTo}
	found := false
	out.Data, found = filterNodes(t.Data, steps, found)
	out.RPCs, found = filterNodes(t.RPCs, steps, found)
	out.Notifications, found = filterNodes(t.Notifications, steps, found)
	for _, a := range t.Augments {
		tp := a.targetPath
		if len(steps) < len(tp) || !equalSteps(steps[:len(tp)], tp) {
			continue
		}
		nodes := a.Nodes
		if rest := steps[len(tp):]; len(rest) > 0 {
			nodes, _ = filterNodes(a.Nodes, rest, false)
		}
		if len(nodes) > 0 {
			found = true
			out.Augments = append(out.Augments, &TreeAugment{Target: a.Target, Nodes: nodes, targetPath: tp})
		}
	}
	return out, found
}

func equalSteps(a, b []string) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return len(a) == len(b)
}

// filterNodes keeps the nodes on steps; found is or-ed with whether the
// path's last step was reached.
func filterNodes(nodes []*TreeNode, steps []string, found bool) ([]*TreeNode, bool) {
	var out []*TreeNode
	for _, n := range nodes {
		if n.Name != steps[0] {
			continue
		}
		if len(steps) == 1 {
			out = append(out, n)
			found = true
			continue
		}
		kids, ok := filterNodes(n.Children, steps[1:], false)
		if !ok {
			continue
		}
		cp := *n
		if !n.filtered {
			cp.unfiltered, cp.filtered = n.Children, true
		}
		cp.Children = kids
		out = append(out, &cp)
		found = true
	}
	return out, found
}

// Text returns the tree in RFC 8340's layout, as `pyang -f tree` prints
// it (no line length limit): empty for a module with nothing to show.
func (t *Tree) Text() string {
	var sb strings.Builder
	header := false
	printHeader := func() {
		if header {
			return
		}
		header = true
		if t.BelongsTo != "" && t.Keyword == "submodule" {
			fmt.Fprintf(&sb, "%s: %s (belongs-to %s)\n", t.Keyword, t.Module, t.BelongsTo)
		} else {
			fmt.Fprintf(&sb, "%s: %s\n", t.Keyword, t.Module)
		}
	}
	if len(t.Data) > 0 {
		printHeader()
		printChildren(&sb, t.Data, "", 0)
	}
	for i, a := range t.Augments {
		printHeader()
		if i == 0 {
			sb.WriteString("\n")
		}
		fmt.Fprintf(&sb, "  augment %s:\n", a.Target)
		printChildren(&sb, a.Nodes, "  ", 0)
	}
	if len(t.RPCs) > 0 {
		printHeader()
		sb.WriteString("\n  rpcs:\n")
		printChildren(&sb, t.RPCs, "  ", 0)
	}
	if len(t.Notifications) > 0 {
		printHeader()
		sb.WriteString("\n  notifications:\n")
		printChildren(&sb, t.Notifications, "  ", 0)
	}
	return sb.String()
}

func (n *TreeNode) shownName() string {
	if n.Prefix != "" {
		return n.Prefix + ":" + n.Name
	}
	return n.Name
}

// nameWidth is pyang's get_width: a choice's or case's width is over all
// its children, those a --path hides too.
func nameWidth(w int, nodes []*TreeNode) int {
	for _, n := range nodes {
		var l int
		if n.Kind == "choice" || n.Kind == "case" {
			kids := n.Children
			if n.filtered {
				kids = n.unfiltered
			}
			l = 3 + nameWidth(0, kids)
		} else {
			l = len(n.shownName())
		}
		if l > w {
			w = l
		}
	}
	return w
}

// printChildren is pyang's print_children: width 0 is computed from
// nodes.
func printChildren(sb *strings.Builder, nodes []*TreeNode, prefix string, width int) {
	if width == 0 {
		width = nameWidth(0, nodes)
	}
	for i, n := range nodes {
		np := prefix + "  |"
		if i == len(nodes)-1 {
			np = prefix + "   "
		}
		printNode(sb, n, np, width)
	}
}

// printNode is pyang's print_node, without line wrapping.
func printNode(sb *strings.Builder, n *TreeNode, prefix string, width int) {
	status := "+"
	switch n.Status {
	case "deprecated":
		status = "x"
	case "obsolete":
		status = "o"
	}
	line := prefix[:len(prefix)-1] + status + "--"
	name := n.shownName()
	switch n.Kind {
	case "list":
		line += n.Config + " " + name + "*"
	case "container":
		if n.Presence != "" {
			name += "!"
		}
		line += n.Config + " " + name
	case "choice":
		line += n.Config + " (" + name + ")"
		if !n.Mandatory {
			line += "?"
		}
	case "case":
		line += ":(" + name + ")"
	default:
		switch {
		case n.Kind == "leaf-list":
			name += "*"
		case n.Kind == "leaf" && !n.Key, n.Kind == "anydata", n.Kind == "anyxml":
			if !n.Mandatory {
				name += "?"
			}
		}
		if n.Type == "" {
			line += n.Config + " " + name
		} else {
			line += fmt.Sprintf("%s %-*s   %s", n.Config, width+1, name, n.Type)
		}
	}
	if n.Kind == "list" {
		line += " [" + strings.Join(n.Keys, " ") + "]"
	}
	if len(n.IfFeatures) > 0 {
		line += " {" + strings.Join(n.IfFeatures, ",") + "}?"
	}
	sb.WriteString(line + "\n")
	if n.Kind == "choice" || n.Kind == "case" {
		printChildren(sb, n.Children, prefix, width-3)
	} else {
		printChildren(sb, n.Children, prefix, 0)
	}
}
