package yang

import (
	"errors"
	"fmt"
	"math"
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
	// Config is the RFC 8340 flags: "rw" (configuration), "ro" (state, an
	// output or a notification's node), "-w" (an input's), "-x" (an rpc or
	// action), "-n" (a notification); empty for a case.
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
	Range       string   `json:"range,omitempty"`
	Length      string   `json:"length,omitempty"`
	Patterns    []string `json:"patterns,omitempty"`
	Enums       []string `json:"enums,omitempty"`
	MinElements uint64   `json:"min_elements,omitempty"`
	MaxElements string   `json:"max_elements,omitempty"`
	OrderedBy   string   `json:"ordered_by,omitempty"`
	Unique      []string `json:"unique,omitempty"`
	When        []string `json:"when,omitempty"`
	Must        []string `json:"must,omitempty"`
	Default     string   `json:"default,omitempty"`
	Units       string   `json:"units,omitempty"`
	Description string   `json:"description,omitempty"`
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
}

// BuildTree builds the tree of the module (or submodule) in main. lookup
// finds the text of the modules and submodules it imports and includes,
// and theirs, by name; for a submodule, also the module it belongs to.
// Only the modules main needs are loaded, so the tree shows what pyang's
// shows for main alone: no other module's augments.
func BuildTree(main Source, lookup func(name string) (Source, bool)) (*Tree, error) {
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
			src, ok := lookup(name)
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

// tree builds the Tree of module (or submodule) name of ms.
func (ms *ModuleSet) tree(keyword, name string) (*Tree, error) {
	b := &treeBuilder{ms: ms, v: NewValidator(ms)}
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
		// A submodule's nodes are its module's: its own entry (goyang
		// builds one for any module node) holds just them.
		root = yang.ToEntry(mod)
		b.modName = t.BelongsTo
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
	for _, c := range b.children(root) {
		switch {
		case c.e.RPC != nil:
			t.RPCs = append(t.RPCs, b.node(c, "rpc", "", root))
		case c.e.Kind == yang.NotificationEntry:
			t.Notifications = append(t.Notifications, b.node(c, "notification", "", root))
		default:
			t.Data = append(t.Data, b.node(c, "data", b.modName+":", root))
		}
	}
	// Augments of other modules' nodes, the module's and its included
	// submodules', in their order.
	// The includes the text states (gottp links a submodule to its module
	// and sibling submodules with includes of its own: linkSubmoduleScopes).
	mods := []*yang.Module{mod}
	stated := subArgs(mod.Statement(), "include")
	for _, inc := range mod.Include {
		if inc.Module != nil && containsString(stated, inc.Name) {
			mods = append(mods, inc.Module)
		}
	}
	own := map[string]bool{}
	for _, m := range mods {
		own[m.Name] = true
	}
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
			if tm, err := target.InstantiatingModule(); err == nil && tm == b.modName {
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
			b.walk(a, a.Statement(), func(n string, feats []string) {
				if ce := target.Dir[n]; ce != nil {
					ta.Nodes = append(ta.Nodes, b.node(child{e: ce, aug: a.Statement(), feats: feats}, mode, binding, target))
				}
			})
			if len(ta.Nodes) > 0 {
				t.Augments = append(t.Augments, ta)
			}
		}
	}
	return t, nil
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
}

// child is a child entry and, when an augment added it, the augment;
// feats are the if-features of the uses statements that added it.
type child struct {
	e     *yang.Entry
	aug   *yang.Statement
	feats []string
}

// dataKeywords are the statements that add a node to the tree.
var dataKeywords = map[string]bool{
	"container": true, "leaf": true, "leaf-list": true, "list": true,
	"choice": true, "case": true, "anydata": true, "anyxml": true,
	"rpc": true, "action": true, "notification": true,
}

// walk calls add with the name of each node statement s (of AST node n)
// adds, in their order: a uses adds its grouping's (in place), an include
// its submodule's. feats are the if-features of the uses statements on the
// way to the node (RFC 7950 7.21.2: a uses' if-feature applies to every
// node it adds).
func (b *treeBuilder) walk(n yang.Node, s *yang.Statement, add func(name string, feats []string)) {
	b.walkDepth(n, s, add, nil, 0)
}

func (b *treeBuilder) walkDepth(n yang.Node, s *yang.Statement, add func(string, []string), feats []string, depth int) {
	if s == nil || depth > 64 {
		return
	}
	for _, sub := range s.SubStatements() {
		switch {
		case dataKeywords[sub.Keyword]:
			add(sub.Argument, feats)
		case sub.Keyword == "input" || sub.Keyword == "output":
			add(sub.Keyword, feats)
		case sub.Keyword == "uses":
			if g := yang.FindGrouping(n, sub.Argument, map[string]bool{}); g != nil {
				f := append(append([]string(nil), feats...), subArgs(sub, "if-feature")...)
				b.walkDepth(g, g.Statement(), add, f, depth+1)
			}
		case sub.Keyword == "include":
			if m, ok := n.(*yang.Module); ok {
				for _, inc := range m.Include {
					if inc.Name == sub.Argument && inc.Module != nil {
						b.walkDepth(inc.Module, inc.Module.Statement(), add, feats, depth+1)
					}
				}
			}
		}
	}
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
	if len(e.Dir) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []child
	collect := func(aug *yang.Statement) func(string, []string) {
		return func(name string, feats []string) {
			if seen[name] {
				return
			}
			if ce := e.Dir[name]; ce != nil {
				seen[name] = true
				out = append(out, child{e: ce, aug: aug, feats: feats})
			}
		}
	}
	if e.Node != nil {
		b.walk(e.Node, e.Node.Statement(), collect(nil))
	}
	for _, a := range e.Augmented {
		if a != nil && a.Node != nil {
			b.walk(a.Node, a.Node.Statement(), collect(a.Node.Statement()))
		}
	}
	var rest []string
	for name := range e.Dir {
		if !seen[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	for _, name := range rest {
		out = append(out, child{e: e.Dir[name]})
	}
	return out
}

// kindOf returns e's YANG keyword.
func kindOf(e *yang.Entry) string {
	switch {
	case e.RPC != nil:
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
		if x.RPC != nil || x.Kind == yang.NotificationEntry || x.Kind == yang.InputEntry || x.Kind == yang.OutputEntry {
			return ""
		}
		names = append(names, x.Name)
	}
	if top == nil || len(names) == 0 {
		return ""
	}
	mod, err := top.InstantiatingModule()
	if err != nil {
		return ""
	}
	for i, j := 0, len(names)-1; i < j; i, j = i+1, j-1 {
		names[i], names[j] = names[j], names[i]
	}
	return mod + ":" + strings.Join(names, "/")
}

// node builds c's TreeNode, and those of its children. mode is pyang's:
// "data", "augment", "input", "output", "rpc" or "notification".
// binding is the binding of c's parent plus "/" ("<module>:" at the top);
// "" under an rpc, action or notification. parent is c's parent entry.
func (b *treeBuilder) node(c child, mode, binding string, parent *yang.Entry) *TreeNode {
	e := c.e
	kind := kindOf(e)
	if kind == "input" || kind == "output" {
		mode = kind
	}
	n := &TreeNode{Name: e.Name, Kind: kind}
	var st *yang.Statement
	if e.Node != nil {
		st = e.Node.Statement()
	}
	if mod, err := e.InstantiatingModule(); err == nil && mod != b.modName {
		if m, ok := b.ms.GetModule(mod); ok && m.Prefix != nil {
			n.Prefix = m.Prefix.Name
		}
	}
	// pyang's flags (get_flags_str).
	switch {
	case kind == "case":
	case mode == "input":
		n.Config = "-w"
	case kind == "rpc" || kind == "action":
		n.Config = "-x"
	case kind == "notification":
		n.Config = "-n"
	case mode == "output" || mode == "notification" || mode == "rpc":
		n.Config = "ro"
	case e.ReadOnly():
		n.Config = "ro"
	default:
		n.Config = "rw"
	}
	if s := subStmt(st, "status"); s != nil && s.Argument != "current" {
		n.Status = s.Argument
	}
	// An implicit case (RFC 7950 7.9.2) has no statement of its own: it
	// shows its node's status, as pyang's does, and nothing else of it.
	if kind == "case" && (st == nil || st.Keyword != "case") {
		st = nil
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
	addFeats(c.feats)
	if refines, _ := refinesFor(e); len(refines) > 0 {
		for _, r := range refines {
			for _, f := range r.IfFeature {
				addFeats([]string{f.Name})
			}
		}
	}
	if c.aug != nil {
		addFeats(subArgs(c.aug, "if-feature"))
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
		} else if p.presence {
			n.Presence = "(refined)"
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
	n.Must = subArgs(st, "must")
	n.Description = e.Description
	if u := subStmt(st, "units"); u != nil {
		n.Units = u.Argument
	} else {
		n.Units = e.Units
	}
	if d := subStmt(st, "default"); d != nil {
		n.Default = d.Argument
	}
	switch kind {
	case "leaf", "leaf-list":
		n.Type = typeName(st, b.ownPrefix(e))
		if t := e.Type; t != nil && t.Kind != yang.Yleafref {
			base := yang.BaseTypedefs[t.Kind.String()]
			if len(t.Range) > 0 && (base == nil || base.YangType == nil || !t.Range.Equal(base.YangType.Range)) {
				n.Range = t.Range.String()
			}
			if len(t.Length) > 0 && (base == nil || base.YangType == nil || !t.Length.Equal(base.YangType.Length)) {
				n.Length = t.Length.String()
			}
			n.Patterns = append([]string(nil), t.Pattern...)
			if t.Enum != nil {
				n.Enums = t.Enum.Names()
			}
		}
	case "anydata":
		n.Type = "<anydata>"
	case "anyxml":
		n.Type = "<anyxml>"
	}
	if e.Node != nil {
		if m := locationRE.FindStringSubmatch(e.Node.Statement().Location()); m != nil {
			n.File = m[1]
			n.Line, _ = strconv.Atoi(m[2])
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
		n.Children = append(n.Children, b.node(cc, mode, childBinding, e))
	}
	return n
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
	mod, err := e.InstantiatingModule()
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

// nameWidth is pyang's get_width.
func nameWidth(w int, nodes []*TreeNode) int {
	for _, n := range nodes {
		var l int
		if n.Kind == "choice" || n.Kind == "case" {
			l = 3 + nameWidth(0, n.Children)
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
