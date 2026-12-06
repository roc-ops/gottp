package parser

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// The classes of a schema change (SchemaComparison.Class,
// SchemaChange.Class), from least to most severe. They are the YANG update
// rules' (RFC 7950 section 11) and ADR 0006's: a revision label takes a
// patch step for a patch, a minor step for a compatible change and a major
// step for an incompatible one.
const (
	// ChangePatch is a change to a description, reference, contact or
	// organization only: nothing a consumer of the data depends on.
	ChangePatch = "patch"
	// ChangeCompatible is a change RFC 7950 section 11 allows: an
	// optional node added, a range widened, an enum added, a mandatory
	// relaxed.
	ChangeCompatible = "compatible"
	// ChangeIncompatible is anything else: a change section 11 doesn't
	// allow, and any change the classifier can't classify.
	ChangeIncompatible = "incompatible"
)

// SchemaComparison is what ClassifySchemaChange finds between two
// revisions of a YANG module.
type SchemaComparison struct {
	// Class is the most severe class among Changes; ChangePatch when
	// there is no change at all.
	Class string `json:"class"`
	// Changes are every change found, each with its own class, sorted by
	// path and then message. Those of class Class decided it.
	Changes []SchemaChange `json:"changes"`
}

// SchemaChange is one change between two revisions of a YANG module.
type SchemaChange struct {
	// Class is ChangePatch, ChangeCompatible or ChangeIncompatible.
	Class string `json:"class"`
	// Path is where the change is: a schema node identifier
	// ("/show-arp/entry/address", choice and case names included), or
	// "module", or a top-level definition ("typedef port-number",
	// "grouping counters", "identity speed"; a node inside a grouping is
	// "grouping counters/in-octets").
	Path string `json:"path"`
	// Message says what changed, and for an incompatible change why it
	// is one.
	Message string `json:"message"`
}

// classRank orders the classes.
func classRank(c string) int {
	switch c {
	case ChangePatch:
		return 0
	case ChangeCompatible:
		return 1
	default:
		return 2
	}
}

// MoreSevere reports whether change class a is more severe than b
// (incompatible over compatible over patch).
func MoreSevere(a, b string) bool { return classRank(a) > classRank(b) }

// ClassifySchemaChange compares two revisions of a YANG module, old and new
// (each the text of one module, with no import or include), and classifies
// the change by RFC 7950 section 11, strictly: what section 11 allows is
// compatible, a change to descriptions, references, contact or
// organization only is a patch, and anything else, including anything it
// can't classify, is incompatible. It never calls a change compatible that
// it hasn't checked.
//
// Compared are the data nodes (schema node identifiers, so a node moved to
// another parent is removed at one path and added at another), their
// kinds, types (after typedefs are resolved: an inline type replaced by an
// equal typedef is no change), defaults, units, mandatory, config, keys,
// unique, min-elements, max-elements, ordered-by, must, when, presence,
// status and if-feature; and the module's namespace, typedefs, groupings,
// identities, features, extensions, rpcs, notifications, augments and
// deviations. Revision and prefix statements are ignored (section 11
// allows a new prefix). Among the incompatible changes: a removed or moved
// node; a newly mandatory node, or a new mandatory node in an existing
// one; a new must or when, or a changed one (the classifier can't tell a
// relaxed expression from a stricter one); a changed or added list key; a
// container that became a list, a leaf that became a leaf-list, and every
// other kind change; any change of a type's base type (section 11: an int8
// can't become an int16), a narrowed range or length, an added or changed
// pattern, a removed or renumbered enum or bit, a union member added or
// removed; a changed or removed default or units (adding one is allowed).
//
// Last comes a safety net over the two modules as raw statement trees, as
// parsed (descriptions, references, organization, contact, revisions,
// comments, whitespace and quoting aside, and references through each
// module's own prefix read as unprefixed): every statement in one tree and
// not the other must be one a comparison above looked at, or the change is
// incompatible, with a change naming the statement ("statement
// module m/container c/..."). So anything goyang drops or flattens, and
// anything the comparisons don't model, can only make a change
// incompatible, never compatible. When a recognised change is incompatible
// already, the net's findings aren't listed.
//
// It returns an error when either text doesn't parse or resolve as one
// YANG module.
func ClassifySchemaChange(old, new []byte) (*SchemaComparison, error) {
	om, err := loadOneModule(old, "old")
	if err != nil {
		return nil, err
	}
	nm, err := loadOneModule(new, "new")
	if err != nil {
		return nil, err
	}
	c := newComparer(om, nm)
	c.module(om, nm)
	// The safety net. When a recognised change is incompatible already,
	// what it finds adds nothing to the class and would repeat the same
	// statements, so it is reported only otherwise.
	incompatible := false
	for _, ch := range c.changes {
		incompatible = incompatible || ch.Class == ChangeIncompatible
	}
	if !incompatible {
		c.net(om.Statement(), nm.Statement())
	}
	out := &SchemaComparison{Class: ChangePatch, Changes: c.changes}
	if out.Changes == nil {
		out.Changes = []SchemaChange{}
	}
	sort.SliceStable(out.Changes, func(i, j int) bool {
		a, b := out.Changes[i], out.Changes[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Message < b.Message
	})
	for _, ch := range out.Changes {
		if MoreSevere(ch.Class, out.Class) {
			out.Class = ch.Class
		}
	}
	return out, nil
}

// loadOneModule parses and resolves text, which must hold one module.
func loadOneModule(text []byte, which string) (*yang.Module, error) {
	ms := yang.NewModules()
	if err := ms.Parse(string(text), which+".yang"); err != nil {
		return nil, fmt.Errorf("the %s revision doesn't parse as YANG: %v", which, err)
	}
	if len(ms.SubModules) > 0 {
		return nil, fmt.Errorf("the %s revision holds a submodule; compare modules", which)
	}
	var mod *yang.Module
	for _, m := range ms.Modules {
		if mod != nil && m != mod {
			return nil, fmt.Errorf("the %s revision holds more than one module", which)
		}
		mod = m
	}
	if mod == nil {
		return nil, fmt.Errorf("the %s revision holds no module", which)
	}
	if errs := ms.Process(); len(errs) > 0 {
		msgs := make([]string, 0, len(errs))
		for _, e := range errs {
			msgs = append(msgs, e.Error())
		}
		return nil, fmt.Errorf("the %s revision doesn't resolve: %s", which, strings.Join(msgs, "; "))
	}
	return mod, nil
}

type comparer struct {
	changes []SchemaChange
	// The statements the comparison looked at (claim, claimTree,
	// claimNew): the safety net (net) counts any other difference between
	// the two statement trees as incompatible.
	claimed, claimedTree, claimedNew map[*yang.Statement]bool
	// oprefix and nprefix are each module's own prefix.
	oprefix, nprefix string
	// groupings are the new module's grouping statements anywhere, by name.
	groupingsByName map[string][]*yang.Statement
	// oldPaths and newPaths are every data node of each tree, by path to
	// its kind; byName indexes the new tree's by node name, to tell a
	// moved node.
	oldPaths, newPaths map[string]string
	byName             map[string][]string
}

func newComparer(om, nm *yang.Module) *comparer {
	c := &comparer{claimed: map[*yang.Statement]bool{}, claimedTree: map[*yang.Statement]bool{}, claimedNew: map[*yang.Statement]bool{},
		oprefix: subArg(om.Statement(), "prefix"), nprefix: subArg(nm.Statement(), "prefix"), groupingsByName: map[string][]*yang.Statement{}}
	var walk func(s *yang.Statement)
	walk = func(s *yang.Statement) {
		for _, x := range s.SubStatements() {
			if x.Keyword == "grouping" {
				c.groupingsByName[x.Argument] = append(c.groupingsByName[x.Argument], x)
			}
			walk(x)
		}
	}
	walk(nm.Statement())
	return c
}

// claim marks statements (their own keyword and argument, not their
// substatements) as compared.
func (c *comparer) claim(ss ...*yang.Statement) {
	for _, s := range ss {
		if s != nil {
			c.claimed[s] = true
		}
	}
}

// claimTree marks statements and everything under them as compared.
func (c *comparer) claimTree(ss ...*yang.Statement) {
	for _, s := range ss {
		if s != nil {
			c.claimedTree[s] = true
		}
	}
}

// claimNew marks a new definition (a new optional node, typedef,
// grouping) as compared, but for extension statements under it: what an
// extension means is unknown, so one there is still a difference.
func (c *comparer) claimNew(ss ...*yang.Statement) {
	for _, s := range ss {
		if s != nil {
			c.claimedNew[s] = true
		}
	}
}

// claimSubs claims the substatements of s with the keywords given, each
// only itself.
func (c *comparer) claimSubs(s *yang.Statement, kws ...string) {
	for _, kw := range kws {
		c.claim(subs(s, kw)...)
	}
}

func (c *comparer) add(class, path, format string, args ...any) {
	c.changes = append(c.changes, SchemaChange{Class: class, Path: path, Message: fmt.Sprintf(format, args...)})
}

func (c *comparer) incompatible(path, format string, args ...any) {
	c.add(ChangeIncompatible, path, format, args...)
}

func (c *comparer) compatible(path, format string, args ...any) {
	c.add(ChangeCompatible, path, format, args...)
}

func (c *comparer) patch(path, format string, args ...any) {
	c.add(ChangePatch, path, format, args...)
}

// unclassified records a change the classifier doesn't classify: always
// incompatible.
func (c *comparer) unclassified(path, what string) {
	c.incompatible(path, "%s changed, and the classifier can't tell whether that is compatible, so it counts as incompatible", what)
}

// metaKeywords are the statements whose change is a patch.
var metaKeywords = map[string]bool{"description": true, "reference": true, "contact": true, "organization": true}

func (c *comparer) module(om, nm *yang.Module) {
	os, ns := om.Statement(), nm.Statement()
	// The header.
	for _, kw := range []string{"organization", "contact", "description", "reference"} {
		if a, b := subArg(os, kw), subArg(ns, kw); a != b {
			c.patch("module", "the module's %s changed", kw)
		}
	}
	if a, b := subArg(os, "namespace"), subArg(ns, "namespace"); a != b {
		c.incompatible("module", "the namespace changed from %q to %q: every node is another node", a, b)
	}
	if a, b := yangVersion(os), yangVersion(ns); a != b {
		c.unclassified("module", fmt.Sprintf("yang-version (%s to %s)", a, b))
	}
	// Section 11 allows a new prefix; the net reads references through
	// each module's own prefix as unprefixed.
	c.claimSubs(os, "namespace", "prefix", "yang-version")
	c.claimSubs(ns, "namespace", "prefix", "yang-version")

	// The data tree.
	oroot, nroot := yang.ToEntry(om), yang.ToEntry(nm)
	c.oldPaths, c.newPaths, c.byName = map[string]string{}, map[string]string{}, map[string][]string{}
	index(oroot, "", c.oldPaths, nil)
	index(nroot, "", c.newPaths, c.byName)
	c.children(oroot, nroot, "", "")

	// Top-level definitions, by keyword and name.
	handled := map[string]bool{
		"module": true, "namespace": true, "prefix": true, "yang-version": true, "revision": true,
		"organization": true, "contact": true, "description": true, "reference": true,
		"container": true, "leaf": true, "leaf-list": true, "list": true, "choice": true,
		"anydata": true, "anyxml": true, "uses": true,
		"typedef": true, "grouping": true, "identity": true,
	}
	c.typedefs(om, nm)
	c.groupings(om, nm)
	c.identities(om, nm)
	// The top level's uses (their refines and augments).
	c.usesOf(os, ns, "module")
	// Everything else (feature, extension, rpc, notification, augment,
	// deviation, import, include, extension statements): by keyword and
	// argument, added is compatible where section 11 allows it, removed
	// is incompatible, and changed is unclassified.
	addable := map[string]bool{"feature": true, "extension": true, "rpc": true, "notification": true}
	type def struct {
		kw, arg string
		s       *yang.Statement
	}
	collect := func(s *yang.Statement) map[string]def {
		out := map[string]def{}
		for _, sub := range s.SubStatements() {
			if handled[sub.Keyword] {
				continue
			}
			out[sub.Keyword+" "+sub.Argument] = def{sub.Keyword, sub.Argument, sub}
		}
		return out
	}
	odefs, ndefs := collect(os), collect(ns)
	for _, k := range sortedKeys(odefs) {
		o := odefs[k]
		n, ok := ndefs[k]
		switch {
		case !ok:
			c.incompatible(k, "the %s %q was removed", o.kw, o.arg)
		case canonical(o.s, true) != canonical(n.s, true):
			c.unclassified(k, "the "+o.kw)
		case canonical(o.s, false) != canonical(n.s, false):
			c.patch(k, "a description or reference changed")
		}
		if ok {
			c.claimTree(o.s, n.s)
		}
	}
	for _, k := range sortedKeys(ndefs) {
		if _, ok := odefs[k]; ok {
			continue
		}
		n := ndefs[k]
		if addable[n.kw] {
			c.compatible(k, "a new %s %q", n.kw, n.arg)
			c.claimNew(n.s)
		} else {
			c.incompatible(k, "a new %s %q: RFC 7950 section 11 doesn't allow adding one in a revision", n.kw, n.arg)
		}
	}
}

func yangVersion(s *yang.Statement) string {
	if v := subArg(s, "yang-version"); v != "" {
		return v
	}
	return "1"
}

// index records every data node under e by path (its kind) and, when
// byName isn't nil, by name.
func index(e *yang.Entry, path string, paths map[string]string, byName map[string][]string) {
	for _, name := range sortedKeys(e.Dir) {
		ch := e.Dir[name]
		if skipEntry(ch) {
			continue
		}
		p := path + "/" + name
		paths[p] = entryKind(ch)
		if byName != nil {
			byName[name] = append(byName[name], p)
		}
		index(ch, p, paths, byName)
	}
}

func skipEntry(e *yang.Entry) bool {
	return e.RPC != nil || e.Kind == yang.NotificationEntry || e.Kind == yang.InputEntry || e.Kind == yang.OutputEntry
}

// entryKind is a data node's keyword.
func entryKind(e *yang.Entry) string {
	switch e.Kind {
	case yang.ChoiceEntry:
		return "choice"
	case yang.CaseEntry:
		return "case"
	case yang.AnyDataEntry:
		return "anydata"
	case yang.AnyXMLEntry:
		return "anyxml"
	case yang.LeafEntry:
		if e.ListAttr != nil {
			return "leaf-list"
		}
		return "leaf"
	case yang.DirectoryEntry:
		if e.ListAttr != nil {
			return "list"
		}
		return "container"
	}
	return e.Kind.String()
}

// children compares the children of two data nodes (or of two module
// roots, path "") at path; prefix is put before each child's path (a
// grouping's name).
func (c *comparer) children(o, n *yang.Entry, path, prefix string) {
	names := map[string]bool{}
	for k := range o.Dir {
		names[k] = true
	}
	for k := range n.Dir {
		names[k] = true
	}
	for _, name := range sortedKeys(names) {
		oc, nc := o.Dir[name], n.Dir[name]
		// An rpc or notification of the name is no data node: a data node
		// it replaces was removed (it is compared as a statement).
		if oc != nil && skipEntry(oc) {
			oc = nil
		}
		if nc != nil && skipEntry(nc) {
			nc = nil
		}
		if oc == nil && nc == nil {
			continue
		}
		p := path + "/" + name
		show := prefix + p
		switch {
		case nc == nil:
			msg := fmt.Sprintf("the %s was removed", entryKind(oc))
			if prefix == "" {
				var moved []string
				for _, q := range c.byName[name] {
					if c.newPaths[q] == entryKind(oc) && c.oldPaths[q] == "" {
						moved = append(moved, q)
					}
				}
				if len(moved) > 0 {
					msg = fmt.Sprintf("the %s was removed here; a %s of that name is now at %s (moving a node is removing it and adding another)", entryKind(oc), entryKind(oc), strings.Join(moved, ", "))
				}
			}
			c.incompatible(show, "%s", msg)
		case oc == nil:
			switch {
			case n.Kind == yang.ChoiceEntry:
				c.compatible(show, "a new case %q", name)
				c.claimNew(entryStatement(nc))
			case mandatoryNode(nc):
				c.incompatible(show, "a new mandatory %s: data valid for the earlier revision lacks it", entryKind(nc))
			case c.refined(entryStatement(nc), map[*yang.Statement]bool{}):
				c.incompatible(show, "a new %s that brings in a grouping through a uses with a refine or augment (at any depth), which may make a node mandatory, and the classifier doesn't apply refines or a uses' augments: it counts as incompatible", entryKind(nc))
			case c.usesReachRefined(entryStatement(n), map[*yang.Statement]bool{}):
				c.incompatible(show, "a new %s where its parent brings in a grouping through a uses with a refine or augment (at any depth), which may make it mandatory, and the classifier doesn't apply refines or a uses' augments: it counts as incompatible", entryKind(nc))
			default:
				c.compatible(show, "a new optional %s", entryKind(nc))
				c.claimNew(entryStatement(nc))
			}
		default:
			c.node(oc, nc, p, prefix)
		}
	}
}

// refined reports whether a new node's statement, above any presence
// container, has a uses with a refine or an augment, at any depth: in its
// own subtree or in a grouping a uses there brings in (followed by name,
// in every scope: conservative). Either can make a node mandatory, and
// neither is applied to the entries compared.
func (c *comparer) refined(s *yang.Statement, seen map[*yang.Statement]bool) bool {
	if s == nil || seen[s] {
		return false
	}
	seen[s] = true
	if s.Keyword == "container" && sub(s, "presence") != nil {
		return false
	}
	for _, x := range s.SubStatements() {
		switch x.Keyword {
		case "uses":
			if c.usesRefinedDeep(x, seen) {
				return true
			}
		case "container", "list", "choice", "case", "grouping", "augment":
			if c.refined(x, seen) {
				return true
			}
		}
	}
	return false
}

// usesRefinedDeep reports whether a uses statement has a refine or an
// augment, or brings in a grouping that refined finds one in.
func (c *comparer) usesRefinedDeep(u *yang.Statement, seen map[*yang.Statement]bool) bool {
	if sub(u, "refine") != nil || sub(u, "augment") != nil {
		return true
	}
	name := u.Argument
	if i := strings.LastIndex(name, ":"); i >= 0 {
		name = name[i+1:]
	}
	for _, g := range c.groupingsByName[name] {
		if c.refined(g, seen) {
			return true
		}
	}
	return false
}

// usesReachRefined reports whether a parent statement brings in, through
// a uses directly under it, a grouping with a refine or augment at any
// depth: a new child that came that way may be mandatory.
func (c *comparer) usesReachRefined(s *yang.Statement, seen map[*yang.Statement]bool) bool {
	if s == nil {
		return false
	}
	for _, u := range subs(s, "uses") {
		if c.usesRefinedDeep(u, seen) {
			return true
		}
	}
	return false
}

// mandatoryNode reports whether e is a mandatory node (RFC 7950 section
// 3): a leaf, choice, anydata or anyxml with mandatory true, a list or
// leaf-list with min-elements above 0, or a container with no presence
// that has a mandatory node as a child.
func mandatoryNode(e *yang.Entry) bool {
	s := entryStatement(e)
	switch entryKind(e) {
	case "leaf", "choice", "anydata", "anyxml":
		return e.Mandatory == yang.TSTrue || s != nil && subArg(s, "mandatory") == "true"
	case "list", "leaf-list":
		return e.ListAttr != nil && e.ListAttr.MinElements > 0
	case "container":
		if s != nil && sub(s, "presence") != nil {
			return false
		}
		for _, ch := range e.Dir {
			if !skipEntry(ch) && mandatoryNode(ch) {
				return true
			}
		}
	}
	return false
}

func entryStatement(e *yang.Entry) *yang.Statement {
	if e == nil || e.Node == nil {
		return nil
	}
	return e.Node.Statement()
}

// nodeKeywords are the substatements of a data node the comparison
// classifies itself; any other is compared as text (unclassified when it
// changed).
var nodeKeywords = map[string]bool{
	"description": true, "reference": true, "type": true, "default": true, "units": true,
	"mandatory": true, "config": true, "key": true, "unique": true, "min-elements": true,
	"max-elements": true, "ordered-by": true, "must": true, "when": true, "presence": true,
	"status": true, "if-feature": true,
	"container": true, "leaf": true, "leaf-list": true, "list": true, "choice": true,
	"case": true, "anydata": true, "anyxml": true, "uses": true,
	// A node's own typedefs and groupings no one else can name: what they
	// define is compared where it is used.
	"typedef": true, "grouping": true,
}

// node compares two data nodes at path.
func (c *comparer) node(o, n *yang.Entry, path, prefix string) {
	show := prefix + path
	ok, nk := entryKind(o), entryKind(n)
	if ok != nk {
		c.incompatible(show, "the %s became a %s", ok, nk)
		return
	}
	os, ns := entryStatement(o), entryStatement(n)
	if os == nil || ns == nil {
		c.unclassified(show, "the node")
		return
	}
	// What this function compares, for the net.
	c.claim(os, ns)
	for _, s := range []*yang.Statement{os, ns} {
		c.claimSubs(s, "mandatory", "config", "presence", "status", "if-feature", "when", "key", "unique",
			"min-elements", "max-elements", "ordered-by", "default", "units", "typedef", "grouping")
		c.claimTree(subs(s, "must")...)
	}
	// Removing an if-feature or a when is allowed only from a node that
	// isn't mandatory now: data valid where the node was absent must
	// still be valid.
	mandatory := mandatoryNode(n)
	for _, kw := range []string{"description", "reference"} {
		if subArg(os, kw) != subArg(ns, kw) {
			c.patch(show, "its %s changed", kw)
		}
	}

	// mandatory
	om, nm := mandatoryOf(o, os), mandatoryOf(n, ns)
	switch {
	case !om && nm:
		c.incompatible(show, "it became mandatory")
	case om && !nm:
		c.compatible(show, "it is no longer mandatory")
	}
	// config
	if a, b := subArg(os, "config"), subArg(ns, "config"); a != b {
		c.incompatible(show, "its config changed (%s to %s)", orDefault(a, "inherited"), orDefault(b, "inherited"))
	}
	// presence
	switch a, b := sub(os, "presence"), sub(ns, "presence"); {
	case a == nil && b != nil:
		c.incompatible(show, "it became a presence container")
	case a != nil && b == nil:
		c.incompatible(show, "it is no longer a presence container")
	case a != nil && a.Argument != b.Argument:
		c.patch(show, "its presence text changed")
	}
	// status
	c.status(show, subArg(os, "status"), subArg(ns, "status"))
	// if-feature
	ofs, nfs := argSet(os, "if-feature"), argSet(ns, "if-feature")
	for _, f := range sortedKeys(nfs) {
		if !ofs[f] {
			c.incompatible(show, "if-feature %q was added: the node may no longer exist", f)
		}
	}
	for _, f := range sortedKeys(ofs) {
		switch {
		case nfs[f]:
		case mandatory:
			c.incompatible(show, "if-feature %q was removed from a mandatory node: RFC 7950 section 11 allows it only on a node that isn't mandatory, as data valid without the feature lacks the node", f)
		default:
			c.compatible(show, "if-feature %q was removed", f)
		}
	}
	// must
	omu, nmu := argSet(os, "must"), argSet(ns, "must")
	for _, m := range sortedKeys(nmu) {
		if !omu[m] {
			c.incompatible(show, "must %q was added or changed: a new or changed constraint can refuse data the earlier revision allowed", m)
		}
	}
	for _, m := range sortedKeys(omu) {
		if !nmu[m] {
			c.compatible(show, "must %q was removed", m)
		}
	}
	if !equalStatements(subs(os, "must"), subs(ns, "must")) && sameKeys(omu, nmu) {
		c.unclassified(show, "a must statement's error-message or error-app-tag")
	}
	// when
	switch a, b := sub(os, "when"), sub(ns, "when"); {
	case a == nil && b != nil:
		c.incompatible(show, "when %q was added: the node may no longer exist where it did", b.Argument)
	case a != nil && b == nil && mandatory:
		c.incompatible(show, "its when was removed from a mandatory node (or one holding one): data valid where the condition was false lacks the node")
	case a != nil && b == nil:
		c.compatible(show, "its when was removed")
	case a != nil && a.Argument != b.Argument:
		c.incompatible(show, "its when changed from %q to %q: the classifier can't tell a relaxed condition from a stricter one", a.Argument, b.Argument)
	}

	switch ok {
	case "leaf", "leaf-list":
		c.leaf(o, n, os, ns, show)
	case "list":
		c.listKeys(os, ns, show)
	case "choice":
		if a, b := subArg(os, "default"), subArg(ns, "default"); a != b {
			c.incompatible(show, "the choice's default case changed (%s to %s)", orDefault(a, "none"), orDefault(b, "none"))
		}
	}
	if ok == "list" || ok == "leaf-list" {
		c.listAttrs(o, n, os, ns, show)
	}

	// Anything else the node holds, as text.
	c.otherStatements(os, ns, show, nodeKeywords)
	c.nested(os, ns, show)
	c.usesOf(os, ns, show)

	if o.Dir != nil || n.Dir != nil {
		c.children(o, n, path, prefix)
	}
}

// groupingKeywords are the substatements of a grouping compared other
// than as text: its data nodes (through its entries) and its own
// typedefs and groupings (nested).
var groupingKeywords = map[string]bool{
	"description": true, "reference": true, "status": true, "uses": true,
	"container": true, "leaf": true, "leaf-list": true, "list": true, "choice": true,
	"anydata": true, "anyxml": true, "typedef": true, "grouping": true,
}

// otherStatements compares, as text, the substatements of two statements
// that handled doesn't name (an action, a notification, an extension
// statement): a change other than to descriptions and references is
// unclassified.
func (c *comparer) otherStatements(os, ns *yang.Statement, path string, handled map[string]bool) {
	other := func(s *yang.Statement) []*yang.Statement {
		var out []*yang.Statement
		for _, x := range s.SubStatements() {
			if !handled[x.Keyword] {
				out = append(out, x)
			}
		}
		return out
	}
	a, b := other(os), other(ns)
	if !equalStatements(a, b) {
		if equalStatementsMeta(a, b) {
			c.patch(path, "a description or reference changed")
		} else {
			c.unclassified(path, "a statement the classifier doesn't compare ("+keywords(a, b)+")")
		}
	}
	c.claimTree(a...)
	c.claimTree(b...)
}

// nested compares the typedefs and groupings two statements define
// themselves. What they define is compared where a data node uses it, but
// an action or a notification in the statement's subtree may use them
// too, and those are compared only as text: then any change to them other
// than to descriptions and references is unclassified.
func (c *comparer) nested(os, ns *yang.Statement, path string) {
	// The uses of every grouping defined here, and of those defined in
	// them, are compared wherever the grouping is used or not.
	og, ng := map[string]*yang.Statement{}, map[string]*yang.Statement{}
	for _, x := range subs(os, "grouping") {
		og[x.Argument] = x
	}
	for _, x := range subs(ns, "grouping") {
		ng[x.Argument] = x
	}
	for _, name := range sortedKeys(og) {
		if g := ng[name]; g != nil {
			p := path + "/grouping " + name
			c.claim(og[name], g)
			c.claimSubs(og[name], "status")
			c.claimSubs(g, "status")
			c.usesOf(og[name], g, p)
			c.nested(og[name], g, p)
		}
	}
	if !hasOperation(os) && !hasOperation(ns) {
		return
	}
	defs := func(s *yang.Statement) []*yang.Statement {
		var out []*yang.Statement
		for _, x := range s.SubStatements() {
			if x.Keyword == "typedef" || x.Keyword == "grouping" {
				out = append(out, x)
			}
		}
		return out
	}
	a, b := defs(os), defs(ns)
	if !equalStatements(a, b) && !equalStatementsMeta(a, b) {
		c.unclassified(path, "a typedef or grouping defined here, which an action or notification here may use,")
	}
	c.claimTree(a...)
	c.claimTree(b...)
}

// hasOperation reports whether an action or notification is anywhere
// under s.
func hasOperation(s *yang.Statement) bool {
	for _, x := range s.SubStatements() {
		if x.Keyword == "action" || x.Keyword == "notification" || hasOperation(x) {
			return true
		}
	}
	return false
}

func mandatoryOf(e *yang.Entry, s *yang.Statement) bool {
	switch entryKind(e) {
	case "leaf", "choice", "anydata", "anyxml":
		return subArg(s, "mandatory") == "true"
	}
	return false
}

// status compares two status values: section 11 allows current to
// deprecated or obsolete, and deprecated to obsolete.
func (c *comparer) status(path, a, b string) {
	a, b = orDefault(a, "current"), orDefault(b, "current")
	rank := map[string]int{"current": 0, "deprecated": 1, "obsolete": 2}
	switch {
	case a == b:
	case rank[b] > rank[a]:
		c.compatible(path, "its status changed from %s to %s", a, b)
	default:
		c.incompatible(path, "its status changed from %s back to %s", a, b)
	}
}

// leaf compares two leaves or leaf-lists: type, default and units.
func (c *comparer) leaf(o, n *yang.Entry, os, ns *yang.Statement, path string) {
	c.typ(o.Type, n.Type, path, "")
	c.typeText(leafTypeStmt(o), leafTypeStmt(n), path)
	c.claimType(leafTypeStmt(o), map[*yang.Type]bool{})
	c.claimType(leafTypeStmt(n), map[*yang.Type]bool{})
	od, nd := defaults(o), defaults(n)
	switch {
	case len(od) == 0 && len(nd) > 0:
		c.compatible(path, "a default (%s) was added", strings.Join(nd, ", "))
	case len(od) > 0 && len(nd) == 0:
		c.incompatible(path, "its default (%s) was removed: a consumer reading the absent node as %s no longer can", strings.Join(od, ", "), strings.Join(od, ", "))
	case strings.Join(od, "\x00") != strings.Join(nd, "\x00"):
		c.incompatible(path, "its default changed from %s to %s", strings.Join(od, ", "), strings.Join(nd, ", "))
	}
	ou, nu := units(o, os), units(n, ns)
	switch {
	case ou == nu:
	case ou == "":
		c.compatible(path, "units %q were added", nu)
	case nu == "":
		c.incompatible(path, "its units (%q) were removed", ou)
	default:
		c.incompatible(path, "its units changed from %q to %q", ou, nu)
	}
}

// defaults are a leaf's or leaf-list's default values: its own, else its
// type's.
func defaults(e *yang.Entry) []string {
	if len(e.Default) > 0 {
		return e.Default
	}
	if e.Type != nil && e.Type.HasDefault {
		return []string{e.Type.Default}
	}
	return nil
}

func units(e *yang.Entry, s *yang.Statement) string {
	if u := subArg(s, "units"); u != "" {
		return u
	}
	if e.Type != nil {
		return e.Type.Units
	}
	return ""
}

// typ compares two resolved types; where names which one (a union
// member).
func (c *comparer) typ(o, n *yang.YangType, path, where string) {
	if o == nil || n == nil {
		if o != n {
			c.unclassified(path, "its type"+where)
		}
		return
	}
	if o.Kind != n.Kind {
		c.incompatible(path, "its type%s changed from %s to %s: RFC 7950 section 11 allows no change of a type's base type (an int8 can't become an int16)", where, typeName(o), typeName(n))
		return
	}
	switch o.Kind {
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64, yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64, yang.Ydecimal64:
		if o.Kind == yang.Ydecimal64 && o.FractionDigits != n.FractionDigits {
			c.incompatible(path, "its type%s's fraction-digits changed from %d to %d", where, o.FractionDigits, n.FractionDigits)
		}
		c.rangeChange(o.Range, n.Range, path, "range", where)
	case yang.Ystring, yang.Ybinary:
		c.rangeChange(o.Length, n.Length, path, "length", where)
		c.patterns(o.Pattern, n.Pattern, path, "pattern", where)
		c.patterns(o.POSIXPattern, n.POSIXPattern, path, "posix-pattern", where)
	case yang.Yenum:
		c.enums(o.Enum, n.Enum, path, "enum", where)
	case yang.Ybits:
		c.enums(o.Bit, n.Bit, path, "bit", where)
	case yang.Yunion:
		switch {
		case len(n.Type) > len(o.Type):
			c.incompatible(path, "a member type was added to its union%s (%d to %d members): RFC 7950 section 11 allows no type change but a wider range, length or pattern, and a new member can change how a value is read", where, len(o.Type), len(n.Type))
		case len(n.Type) < len(o.Type):
			c.incompatible(path, "a member type was removed from its union%s (%d to %d members): values of that type are no longer valid", where, len(o.Type), len(n.Type))
		default:
			for i := range o.Type {
				c.typ(o.Type[i], n.Type[i], path, fmt.Sprintf("%s (union member %d)", where, i+1))
			}
		}
	case yang.Yidentityref:
		if a, b := identityName(o.IdentityBase), identityName(n.IdentityBase); a != b {
			c.incompatible(path, "its identityref%s's base changed from %s to %s", where, a, b)
		}
	case yang.Yleafref:
		if o.Path != n.Path {
			c.incompatible(path, "its leafref%s's path changed from %q to %q", where, o.Path, n.Path)
		}
		if o.OptionalInstance != n.OptionalInstance {
			c.incompatible(path, "its leafref%s's require-instance changed", where)
		}
	case yang.YinstanceIdentifier:
		if o.OptionalInstance != n.OptionalInstance {
			c.incompatible(path, "its instance-identifier%s's require-instance changed", where)
		}
	case yang.Ybool, yang.Yempty:
	default:
		if !o.Equal(n) {
			c.unclassified(path, "its type"+where)
		}
	}
}

// leafTypeStmt is a leaf's or leaf-list's type statement, or nil.
func leafTypeStmt(e *yang.Entry) *yang.Type {
	if l, ok := e.Node.(*yang.Leaf); ok {
		return l.Type
	}
	if l, ok := e.Node.(*yang.LeafList); ok {
		return l.Type
	}
	return nil
}

// typeText compares what a type holds that typ doesn't model: a
// pattern's modifier, an enum's or bit's if-feature or status, an
// extension statement, anything else, through every typedef the type is
// derived from and every union member. Any difference is unclassified.
// Descriptions, references, error-message and error-app-tag may differ.
func (c *comparer) typeText(o, n *yang.Type, path string) {
	if a, b := typeUnmodeled(o, map[*yang.Type]bool{}), typeUnmodeled(n, map[*yang.Type]bool{}); a != b {
		c.unclassified(path, "a part of its type the classifier doesn't model (a pattern's modifier, an enum's or bit's if-feature or status, an extension statement)")
	}
}

// typeModeled are the statements inside a type that typ compares; their
// own substatements are still searched.
var typeModeled = map[string]bool{
	"range": true, "length": true, "pattern": true, "enum": true, "bit": true, "value": true,
	"position": true, "fraction-digits": true, "path": true, "require-instance": true, "base": true,
}

// typeFree may differ freely inside a type.
var typeFree = map[string]bool{"description": true, "reference": true, "error-message": true, "error-app-tag": true}

func typeUnmodeled(t *yang.Type, seen map[*yang.Type]bool) string {
	if t == nil || seen[t] {
		return ""
	}
	seen[t] = true
	var b strings.Builder
	if s := t.Statement(); s != nil {
		var walk func(s *yang.Statement, where string)
		walk = func(s *yang.Statement, where string) {
			for _, x := range s.SubStatements() {
				switch {
				case x.Keyword == "type" || typeFree[x.Keyword]:
				case typeModeled[x.Keyword]:
					walk(x, where+"/"+x.Keyword+" "+x.Argument)
				default:
					b.WriteString(where + ":" + canonical(x, true) + "\n")
				}
			}
		}
		walk(s, "")
	}
	for i, m := range t.Type {
		if inner := typeUnmodeled(m, seen); inner != "" {
			b.WriteString(fmt.Sprintf("member %d{%s}", i, inner))
		}
	}
	// What a typedef holds counts as if written in place, so replacing an
	// inline type with an equal typedef is no change.
	if t.YangType != nil && t.YangType.Base != nil && t.YangType.Base != t {
		b.WriteString(typeUnmodeled(t.YangType.Base, seen))
	}
	return b.String()
}

func typeName(t *yang.YangType) string {
	if t.Name != "" && t.Name != t.Kind.String() {
		return fmt.Sprintf("%s (%s)", t.Name, t.Kind)
	}
	return t.Kind.String()
}

func identityName(i *yang.Identity) string {
	if i == nil {
		return "none"
	}
	return i.Name
}

// rangeChange compares a range or length: widening is compatible,
// anything else incompatible. An empty range is the type's own.
func (c *comparer) rangeChange(o, n yang.YangRange, path, what, where string) {
	if o.Equal(n) {
		return
	}
	switch {
	case len(o) == 0 && len(n) > 0:
		c.incompatible(path, "its type%s gained a %s (%s)", where, what, n)
	case n.Contains(o):
		c.compatible(path, "its type%s's %s widened from %s to %s", where, what, orDefault(o.String(), "none"), orDefault(n.String(), "none"))
	default:
		c.incompatible(path, "its type%s's %s narrowed or moved from %s to %s: values the earlier revision allowed are no longer valid", where, what, o, n)
	}
}

// patterns compares the patterns of two string types: every pattern must
// match, so removing one widens the type, and adding or changing one
// narrows it, or may.
func (c *comparer) patterns(o, n []string, path, what, where string) {
	os, ns := map[string]bool{}, map[string]bool{}
	for _, p := range o {
		os[p] = true
	}
	for _, p := range n {
		ns[p] = true
	}
	for _, p := range sortedKeys(ns) {
		if !os[p] {
			c.incompatible(path, "its type%s has a new or changed %s %q: the classifier can't prove it allows every value the earlier one did", where, what, p)
		}
	}
	for _, p := range sortedKeys(os) {
		if !ns[p] && sameSubset(ns, os) {
			c.compatible(path, "its type%s's %s %q was removed", where, what, p)
		}
	}
}

// sameSubset reports whether every key of a is in b.
func sameSubset(a, b map[string]bool) bool {
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// enums compares two enumerations (or bits): each old name must keep its
// value (or position); new names are compatible.
func (c *comparer) enums(o, n *yang.EnumType, path, what, where string) {
	if o == nil || n == nil {
		if o != n {
			c.unclassified(path, "its "+what+"s"+where)
		}
		return
	}
	om, nm := o.NameMap(), n.NameMap()
	for _, name := range sortedKeys(om) {
		v, ok := nm[name]
		switch {
		case !ok:
			c.incompatible(path, "%s %q was removed from its type%s", what, name, where)
		case v != om[name]:
			c.incompatible(path, "%s %q of its type%s changed from %d to %d", what, name, where, om[name], v)
		}
	}
	for _, name := range sortedKeys(nm) {
		if _, ok := om[name]; !ok {
			c.compatible(path, "%s %q was added to its type%s", what, name, where)
		}
	}
}

// listKeys compares two lists' keys and unique statements.
func (c *comparer) listKeys(os, ns *yang.Statement, path string) {
	ok, nk := strings.Fields(subArg(os, "key")), strings.Fields(subArg(ns, "key"))
	if strings.Join(ok, " ") != strings.Join(nk, " ") {
		switch {
		case len(ok) == 0:
			c.incompatible(path, "the list gained a key (%s): adding a key after a module's first revision is an incompatible change", strings.Join(nk, " "))
		case len(nk) == 0:
			c.incompatible(path, "the list's key (%s) was removed", strings.Join(ok, " "))
		default:
			c.incompatible(path, "the list's key changed from %q to %q", strings.Join(ok, " "), strings.Join(nk, " "))
		}
	}
	norm := func(s *yang.Statement) map[string]bool {
		out := map[string]bool{}
		for _, u := range subs(s, "unique") {
			out[strings.Join(strings.Fields(u.Argument), " ")] = true
		}
		return out
	}
	ou, nu := norm(os), norm(ns)
	for _, u := range sortedKeys(nu) {
		if !ou[u] {
			c.incompatible(path, "unique %q was added", u)
		}
	}
	for _, u := range sortedKeys(ou) {
		if !nu[u] {
			c.incompatible(path, "unique %q was removed: RFC 7950 section 11 doesn't allow it", u)
		}
	}
}

// listAttrs compares min-elements, max-elements and ordered-by.
func (c *comparer) listAttrs(o, n *yang.Entry, os, ns *yang.Statement, path string) {
	if o.ListAttr == nil || n.ListAttr == nil {
		c.unclassified(path, "its list attributes")
		return
	}
	oa, na := o.ListAttr, n.ListAttr
	switch {
	case na.MinElements > oa.MinElements:
		c.incompatible(path, "min-elements rose from %d to %d", oa.MinElements, na.MinElements)
	case na.MinElements < oa.MinElements:
		c.compatible(path, "min-elements fell from %d to %d", oa.MinElements, na.MinElements)
	}
	switch {
	case na.MaxElements < oa.MaxElements:
		c.incompatible(path, "max-elements fell from %s to %s", maxElems(oa.MaxElements), maxElems(na.MaxElements))
	case na.MaxElements > oa.MaxElements:
		c.compatible(path, "max-elements rose from %s to %s", maxElems(oa.MaxElements), maxElems(na.MaxElements))
	}
	if a, b := orDefault(subArg(os, "ordered-by"), "system"), orDefault(subArg(ns, "ordered-by"), "system"); a != b {
		c.incompatible(path, "ordered-by changed from %s to %s", a, b)
	}
}

func maxElems(n uint64) string {
	if n == ^uint64(0) {
		return "unbounded"
	}
	return fmt.Sprint(n)
}

// usesOf compares the refine, augment, when and if-feature statements of
// the uses statements directly under two statements: the classifier
// compares what a uses brings in where it lands, but goyang doesn't apply
// a refine, so any change to these is unclassified.
func (c *comparer) usesOf(os, ns *yang.Statement, path string) {
	keep := map[string]bool{"refine": true, "augment": true, "when": true, "if-feature": true}
	sig := func(s *yang.Statement) []string {
		var out []string
		for _, u := range subs(s, "uses") {
			var b strings.Builder
			b.WriteString(u.Argument)
			for _, x := range u.SubStatements() {
				if keep[x.Keyword] {
					b.WriteString("\x00" + canonical(x, true))
				}
			}
			if b.Len() > len(u.Argument) {
				out = append(out, b.String())
			}
		}
		sort.Strings(out)
		return out
	}
	if strings.Join(sig(os), "\x01") != strings.Join(sig(ns), "\x01") {
		c.unclassified(path, "a uses statement's refine, augment, when or if-feature")
	}
	for _, s := range []*yang.Statement{os, ns} {
		for _, u := range subs(s, "uses") {
			c.claim(u)
			for _, x := range u.SubStatements() {
				if keep[x.Keyword] {
					c.claimTree(x)
				}
			}
		}
	}
}

func (c *comparer) typedefs(om, nm *yang.Module) {
	ot, nt := map[string]*yang.Typedef{}, map[string]*yang.Typedef{}
	for _, t := range om.Typedef {
		ot[t.Name] = t
	}
	for _, t := range nm.Typedef {
		nt[t.Name] = t
	}
	for _, name := range sortedKeys(ot) {
		o, n := ot[name], nt[name]
		p := "typedef " + name
		if n == nil {
			c.incompatible(p, "the typedef was removed: another module may use it")
			continue
		}
		c.typ(o.YangType, n.YangType, p, "")
		c.typeText(o.Type, n.Type, p)
		os, ns := o.Statement(), n.Statement()
		c.claim(os, ns)
		c.claimSubs(os, "status", "default", "units")
		c.claimSubs(ns, "status", "default", "units")
		c.claimType(o.Type, map[*yang.Type]bool{})
		c.claimType(n.Type, map[*yang.Type]bool{})
		for _, kw := range []string{"description", "reference"} {
			if subArg(os, kw) != subArg(ns, kw) {
				c.patch(p, "its %s changed", kw)
			}
		}
		c.status(p, subArg(os, "status"), subArg(ns, "status"))
		switch a, b := subArg(os, "default"), subArg(ns, "default"); {
		case a == b:
		case a == "":
			c.compatible(p, "a default (%s) was added", b)
		default:
			c.incompatible(p, "its default changed from %q to %q", a, b)
		}
		switch a, b := subArg(os, "units"), subArg(ns, "units"); {
		case a == b:
		case a == "":
			c.compatible(p, "units %q were added", b)
		default:
			c.incompatible(p, "its units changed from %q to %q", a, b)
		}
	}
	for _, name := range sortedKeys(nt) {
		if ot[name] == nil {
			c.compatible("typedef "+name, "a new typedef")
			c.claimNew(nt[name].Statement())
		}
	}
}

func (c *comparer) groupings(om, nm *yang.Module) {
	og, ng := map[string]*yang.Grouping{}, map[string]*yang.Grouping{}
	for _, g := range om.Grouping {
		og[g.Name] = g
	}
	for _, g := range nm.Grouping {
		ng[g.Name] = g
	}
	for _, name := range sortedKeys(og) {
		p := "grouping " + name
		n := ng[name]
		if n == nil {
			c.incompatible(p, "the grouping was removed: another module may use it")
			continue
		}
		o := og[name]
		os, ns := o.Statement(), n.Statement()
		for _, kw := range []string{"description", "reference"} {
			if subArg(os, kw) != subArg(ns, kw) {
				c.patch(p, "its %s changed", kw)
			}
		}
		c.status(p, subArg(os, "status"), subArg(ns, "status"))
		c.claim(os, ns)
		c.claimSubs(os, "status")
		c.claimSubs(ns, "status")
		c.usesOf(os, ns, p)
		c.otherStatements(os, ns, p, groupingKeywords)
		c.nested(os, ns, p)
		c.children(yang.ToEntry(o), yang.ToEntry(n), "", p)
	}
	for _, name := range sortedKeys(ng) {
		if og[name] == nil {
			c.compatible("grouping "+name, "a new grouping")
			c.claimNew(ng[name].Statement())
		}
	}
}

func (c *comparer) identities(om, nm *yang.Module) {
	oi, ni := map[string]*yang.Identity{}, map[string]*yang.Identity{}
	for _, i := range om.Identity {
		oi[i.Name] = i
	}
	for _, i := range nm.Identity {
		ni[i.Name] = i
	}
	for _, name := range sortedKeys(oi) {
		p := "identity " + name
		n := ni[name]
		if n == nil {
			c.incompatible(p, "the identity was removed: data naming it is no longer valid")
			continue
		}
		os, ns := oi[name].Statement(), n.Statement()
		c.claim(os, ns)
		c.claimSubs(os, "status", "base", "if-feature")
		c.claimSubs(ns, "status", "base", "if-feature")
		for _, kw := range []string{"description", "reference"} {
			if subArg(os, kw) != subArg(ns, kw) {
				c.patch(p, "its %s changed", kw)
			}
		}
		c.status(p, subArg(os, "status"), subArg(ns, "status"))
		ob, nb := argSet(os, "base"), argSet(ns, "base")
		for _, b := range sortedKeys(ob) {
			if !nb[b] {
				c.incompatible(p, "base %q was removed", b)
			}
		}
		for _, b := range sortedKeys(nb) {
			if !ob[b] {
				c.compatible(p, "base %q was added", b)
			}
		}
		if !sameKeys(argSet(os, "if-feature"), argSet(ns, "if-feature")) {
			c.unclassified(p, "its if-feature")
		}
	}
	for _, name := range sortedKeys(ni) {
		if oi[name] == nil {
			c.compatible("identity "+name, "a new identity")
			c.claimNew(ni[name].Statement())
		}
	}
}

// claimType claims a type statement, everything under it (typ and
// typeText compare it all), and the type statements of every typedef it
// is derived from.
func (c *comparer) claimType(t *yang.Type, seen map[*yang.Type]bool) {
	if t == nil || seen[t] {
		return
	}
	seen[t] = true
	c.claimTree(t.Statement())
	for _, m := range t.Type {
		c.claimType(m, seen)
	}
	if t.YangType != nil && t.YangType.Base != nil {
		c.claimType(t.YangType.Base, seen)
	}
}

// netIgnored are the statements the net doesn't compare: a change to them
// is a patch (or, for revision, no change at all).
var netIgnored = map[string]bool{"description": true, "reference": true, "organization": true, "contact": true, "revision": true}

// The states of a statement's ancestors for the net.
const (
	netNone = iota // nothing above claims it
	netNew         // a new definition above claims it, but for extensions
	netTree        // a claimTree above claims it all
)

// net is the safety net: it compares the two modules as raw statement
// trees, as parsed, ignoring descriptions, references, organization,
// contact and revisions (comments, whitespace and quoting are gone after
// parsing, and references through each module's own prefix are read as
// unprefixed). Every statement in one tree and not the other must be one
// a comparison above looked at (claimed); any other makes the change
// incompatible, with a change naming the statement. A false incompatible
// is acceptable; a false compatible is not.
func (c *comparer) net(os, ns *yang.Statement) {
	if os.Keyword != ns.Keyword || os.Argument != ns.Argument {
		c.incompatible("module", "the module is %s %s, not %s %s: another module", ns.Keyword, ns.Argument, os.Keyword, os.Argument)
		return
	}
	c.netChildren(os, ns, os.Keyword+" "+os.Argument, netNone, netNone)
}

// netKey is a statement's keyword and argument, read through its module's
// own prefix.
func netKey(s *yang.Statement, prefix string) string {
	strip := func(t string) string {
		if prefix == "" {
			return t
		}
		re := regexp.MustCompile(`(^|[^A-Za-z0-9_.\-])` + regexp.QuoteMeta(prefix) + `:`)
		return re.ReplaceAllString(t, "$1")
	}
	k := strip(s.Keyword)
	if s.HasArgument {
		k += " " + strip(s.Argument)
	}
	return k
}

func (c *comparer) netChildren(o, n *yang.Statement, path string, oanc, nanc int) {
	type item struct {
		key string
		s   *yang.Statement
	}
	list := func(s *yang.Statement, prefix string) ([]item, map[string]*yang.Statement) {
		var out []item
		byKey := map[string]*yang.Statement{}
		count := map[string]int{}
		for _, x := range s.SubStatements() {
			if netIgnored[x.Keyword] {
				continue
			}
			k := netKey(x, prefix)
			count[k]++
			if count[k] > 1 {
				k = fmt.Sprintf("%s (#%d)", k, count[k])
			}
			out = append(out, item{k, x})
			byKey[k] = x
		}
		return out, byKey
	}
	oi, ok := list(o, c.oprefix)
	ni, nk := list(n, c.nprefix)
	for _, it := range oi {
		if ns := nk[it.key]; ns != nil {
			c.netChildren(it.s, ns, path+"/"+it.key, c.netState(it.s, oanc), c.netState(ns, nanc))
			continue
		}
		if !c.netClaimed(it.s, oanc) {
			c.incompatible("statement "+path+"/"+it.key, "this statement was removed (or changed), and no change the classifier recognised accounts for it: it counts as incompatible")
		}
	}
	for _, it := range ni {
		if ok[it.key] != nil {
			continue
		}
		if !c.netClaimed(it.s, nanc) {
			c.incompatible("statement "+path+"/"+it.key, "this statement was added (or changed), and no change the classifier recognised accounts for it: it counts as incompatible")
		}
	}
}

// netState is the ancestor state for s's substatements.
func (c *comparer) netState(s *yang.Statement, anc int) int {
	switch {
	case anc == netTree || c.claimedTree[s]:
		return netTree
	case anc == netNew || c.claimedNew[s]:
		return netNew
	}
	return netNone
}

// netClaimed reports whether a statement in one tree only, and all under
// it, was looked at.
func (c *comparer) netClaimed(s *yang.Statement, anc int) bool {
	state := c.netState(s, anc)
	switch {
	case state == netTree:
		return true
	case state == netNew && strings.Contains(s.Keyword, ":"):
		return false
	case state == netNone && !c.claimed[s]:
		return false
	}
	for _, x := range s.SubStatements() {
		if !netIgnored[x.Keyword] && !c.netClaimed(x, state) {
			return false
		}
	}
	return true
}

// canonical is a statement as text: keyword, argument and substatements
// in order, without description and reference statements when noMeta is
// set.
func canonical(s *yang.Statement, noMeta bool) string {
	var b strings.Builder
	var walk func(s *yang.Statement)
	walk = func(s *yang.Statement) {
		b.WriteString(s.Keyword)
		if s.HasArgument {
			b.WriteString(" " + fmt.Sprintf("%q", s.Argument))
		}
		b.WriteString("{")
		for _, x := range s.SubStatements() {
			if noMeta && metaKeywords[x.Keyword] {
				continue
			}
			walk(x)
		}
		b.WriteString("}")
	}
	walk(s)
	return b.String()
}

func equalStatements(a, b []*yang.Statement) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if canonical(a[i], false) != canonical(b[i], false) {
			return false
		}
	}
	return true
}

// equalStatementsMeta reports whether a and b are equal but for
// descriptions and references.
func equalStatementsMeta(a, b []*yang.Statement) bool {
	var x, y []*yang.Statement
	for _, s := range a {
		if !metaKeywords[s.Keyword] {
			x = append(x, s)
		}
	}
	for _, s := range b {
		if !metaKeywords[s.Keyword] {
			y = append(y, s)
		}
	}
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if canonical(x[i], true) != canonical(y[i], true) {
			return false
		}
	}
	return true
}

func keywords(a, b []*yang.Statement) string {
	set := map[string]bool{}
	for _, s := range append(append([]*yang.Statement(nil), a...), b...) {
		set[s.Keyword] = true
	}
	return strings.Join(sortedKeys(set), ", ")
}

func sub(s *yang.Statement, kw string) *yang.Statement {
	if s == nil {
		return nil
	}
	for _, x := range s.SubStatements() {
		if x.Keyword == kw {
			return x
		}
	}
	return nil
}

func subs(s *yang.Statement, kw string) []*yang.Statement {
	var out []*yang.Statement
	if s == nil {
		return nil
	}
	for _, x := range s.SubStatements() {
		if x.Keyword == kw {
			out = append(out, x)
		}
	}
	return out
}

func subArg(s *yang.Statement, kw string) string {
	if x := sub(s, kw); x != nil {
		return x.Argument
	}
	return ""
}

func argSet(s *yang.Statement, kw string) map[string]bool {
	out := map[string]bool{}
	for _, x := range subs(s, kw) {
		out[x.Argument] = true
	}
	return out
}

func sameKeys(a, b map[string]bool) bool {
	return len(a) == len(b) && sameSubset(a, b)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
