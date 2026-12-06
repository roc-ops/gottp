package yang

import (
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// The schema tree validate_yangson validates against, built from goyang's
// entries the way yangson builds its SchemaNode tree: the data nodes of the
// implemented modules and of their augments, without the nodes whose
// if-features the library doesn't support, with yangson's content types,
// mandatory flags and child order.

type ysKind uint8

const (
	ysRoot ysKind = iota
	ysContainer
	ysList
	ysLeaf
	ysLeafList
	ysChoice
	ysCase
	ysAnydata
)

// contentType is yangson's ContentType: a bit set of config and
// nonconfig.
type contentType uint8

const (
	ctConfig    contentType = 1
	ctNonconfig contentType = 2
	ctAll       contentType = 3
)

func (c contentType) name() string {
	switch c {
	case ctConfig:
		return "config"
	case ctNonconfig:
		return "nonconfig"
	}
	return "all"
}

type nodeStatus uint8

const (
	statusCurrent nodeStatus = iota
	statusDeprecated
	statusObsolete
)

// ysNode is a node of the schema tree.
type ysNode struct {
	kind     ysKind
	name     string // the local name
	ns       string // the module whose namespace the node is in
	entry    *yang.Entry
	parent   *ysNode
	children []*ysNode
	pos      int // preorder position, for the order of members
	ctype    contentType
	status   nodeStatus
	// ownNonconfig is set when the node's own config (its statement's,
	// a refine's or a deviation's) is false.
	ownNonconfig bool

	presence bool
	// mandatory is a leaf's, anydata's or choice's mandatory statement
	// (a list key is mandatory too); min and max a list's or leaf-list's
	// min-elements and max-elements (max 0: unbounded).
	mandatory bool
	min, max  uint64
	keys      []*ysNode // a list's key leaves
	// mandChildren are the mandatory children an internal node holds:
	// [0] those that are not mandatory in configuration, [1] those that
	// are.
	mandChildren [2][]*ysNode

	// when is the node's own when (a choice's or case's is evaluated at
	// the data node above it); groupWhens are those of the uses and
	// augments with a when that add the node, each a yangson GroupNode.
	when       *condition
	groupWhens []*condition
	musts      []*mustExpr
	typ        *ysType
	hasDefault bool
	unique     [][]ysUnique // a list's unique statements: each a list of paths
	// bad, when set, is why gottp can't validate an instance of the
	// node's parent the way yangson does; badInst why it can't validate
	// an instance of the node itself.
	bad, badInst *UnsupportedError
	// dflt, when set, are the default statements refines leave a leaf
	// or leaf-list (dfltSet), or the default case of a choice.
	dflt    []string
	dfltSet bool
	// op is set for an rpc or notification at the top (the root's ops),
	// which an instance may name but never validly hold.
	op  bool
	ops map[string]*ysNode // the root's, by instance name
}

// ysUnique is a path of a unique statement.
type ysUnique struct {
	arg  string
	expr xexpr
}

// mustExpr is a must statement.
type mustExpr struct {
	arg            string
	expr           xexpr
	node           yang.Node
	ns             string // the node's module, of the unprefixed names
	errTag, errMsg string
	hasTag, hasMsg bool
}

func (n *ysNode) isData() bool {
	switch n.kind {
	case ysContainer, ysList, ysLeaf, ysLeafList, ysAnydata:
		return true
	}
	return false
}

// dataParent is the closest data node above n, nil at the top.
func (n *ysNode) dataParent() *ysNode {
	for p := n.parent; p != nil; p = p.parent {
		if p.isData() {
			return p
		}
	}
	return nil
}

// iname is n's instance name: qualified with its module unless its data
// parent is in the same module.
func (n *ysNode) iname() string {
	if dp := n.dataParent(); dp != nil && dp.ns == n.ns {
		return n.name
	}
	return n.ns + ":" + n.name
}

// isMandatory is yangson's mandatory property.
func (n *ysNode) isMandatory() bool {
	switch n.kind {
	case ysContainer:
		return !n.presence && (len(n.mandChildren[0]) > 0 || len(n.mandChildren[1]) > 0)
	case ysList, ysLeafList:
		return n.min > 0
	case ysLeaf, ysAnydata, ysChoice:
		return n.mandatory
	}
	return len(n.mandChildren[0]) > 0 || len(n.mandChildren[1]) > 0
}

func (n *ysNode) isConfig() bool { return n.ctype&ctConfig != 0 }

// isMandatoryConfig is yangson's mandatory_config property.
func (n *ysNode) isMandatoryConfig() bool {
	if n.kind == ysContainer {
		return len(n.mandChildren[1]) > 0
	}
	return n.isMandatory() && n.isConfig()
}

// addMandatoryChild is yangson's _add_mandatory_child.
func (n *ysNode) addMandatoryChild(c *ysNode) {
	if n.kind == ysContainer {
		propagate := !(n.presence || n.isMandatory())
		n.addMandatory(c)
		if propagate && n.parent != nil {
			n.parent.addMandatoryChild(n)
		}
		return
	}
	n.addMandatory(c)
}

func (n *ysNode) addMandatory(c *ysNode) {
	i := 0
	if c.isMandatoryConfig() {
		i = 1
	}
	for _, x := range n.mandChildren[i] {
		if x == c {
			return
		}
	}
	n.mandChildren[i] = append(n.mandChildren[i], c)
}

// dataChild is yangson's get_data_child: the data node name (in module
// ns) directly under n or under its choices and cases.
func (n *ysNode) dataChild(name, ns string) *ysNode {
	var todo []*ysNode
	for _, c := range n.children {
		if c.name == name && c.ns == ns {
			if c.isData() {
				return c
			}
			todo = append([]*ysNode{c}, todo...)
		} else if !c.isData() {
			todo = append(todo, c)
		}
	}
	for _, c := range todo {
		if r := c.dataChild(name, ns); r != nil {
			return r
		}
	}
	return nil
}

// buildSchema builds the schema tree of the implemented modules.
func (m *YangsonModel) buildSchema() error {
	root := &ysNode{kind: ysRoot, ctype: ctAll}
	b := &schemaBuilder{m: m}
	for _, name := range m.sequence {
		mod, ok := m.ms.GetSchema(name)
		if !ok || mod == nil {
			continue
		}
		for _, cname := range b.order(mod) {
			child := mod.Dir[cname]
			if child.RPC != nil || child.Kind == yang.NotificationEntry {
				if op := b.opNode(root, name, cname, child); op != nil {
					if root.ops == nil {
						root.ops = map[string]*ysNode{}
					}
					root.ops[op.ns+":"+op.name] = op
				}
				continue
			}
			if n := b.node(root, mod, cname, child); n != nil {
				root.children = append(root.children, n)
			}
		}
	}
	if err := b.applyDeviations(root); err != nil {
		return err
	}
	pos, deepest := 0, 0
	var number func(n *ysNode, depth int)
	number = func(n *ysNode, depth int) {
		n.pos = pos
		pos++
		deepest = max(deepest, depth)
		for _, c := range n.children {
			number(c, depth+1)
		}
	}
	number(root, 0)
	if deepest > ysMaxNesting {
		// yangson builds the schema recursively (see ysMaxNesting).
		return unsupported("validate_yangson: the schema nodes nest %d deep, more than %d; near Python's recursion limit yangson raises RecursionError", deepest, ysMaxNesting)
	}
	postProcess(root)
	m.root = root
	return nil
}

type schemaBuilder struct {
	m *YangsonModel
	// devTrackers are the deviated nodes' statements (applyDeviations).
	devTrackers map[*ysNode]devTracker
}

// node makes the schema node for child, the child name of entry, under
// parent; nil when the library leaves it out of the schema.
func (b *schemaBuilder) node(parent *ysNode, entry *yang.Entry, name string, child *yang.Entry) *ysNode {
	ns, err := child.InstantiatingModule()
	if err != nil {
		ns = ""
	}
	if !b.m.implemented[ns] {
		// A node of an import-only module, or of its augment.
		return nil
	}
	n := &ysNode{name: name, ns: ns, entry: child, parent: parent}
	switch {
	case child.IsChoice():
		n.kind = ysChoice
	case child.IsCase():
		n.kind = ysCase
	case child.Kind == yang.AnyDataEntry || child.Kind == yang.AnyXMLEntry:
		n.kind = ysAnydata
	case child.IsList():
		n.kind = ysList
	case child.IsLeafList():
		n.kind = ysLeafList
	case child.IsLeaf():
		n.kind = ysLeaf
	case child.IsContainer():
		n.kind = ysContainer
	default:
		n.bad = unsupported("node %s is a %v, which validate_yangson's port doesn't handle", name, child.Kind)
		return n
	}
	v := b.m.v
	// Conditions: an if-feature that is false leaves the node out of the
	// schema; a when is evaluated in the instance. (The refines are
	// applied below, as yangson applies them.)
	if cs := v.conditionsOf(entry, name); cs != nil {
		for _, c := range cs.conds {
			switch c.keyword {
			case "if-feature":
				switch b.m.evalCondFeature(c) {
				case triFalse:
					return nil
				case triUnknown:
					n.bad = unsupported("if-feature %q of node %s", c.arg, name)
				}
			case "when":
				if c.when == nil {
					b.m.xpathError("when %q of node %s", c.arg, name)
				} else {
					b.m.checkPrefixes(c.when, c.node, "when %q of node %s", c.arg, name)
				}
				if c.self || (n.kind == ysChoice || n.kind == ysCase) && isOwnCond(child, c) {
					n.when = c
				} else {
					n.groupWhens = append(n.groupWhens, c)
				}
			}
		}
	}
	if len(n.groupWhens) > 0 && (parent.kind == ysChoice) {
		n.bad = unsupported("a uses or augment with a when that adds case %s to choice %s", name, parent.name)
	}
	if s, explicit := statementStatus(child); explicit {
		n.status = s
	} else {
		n.status = parent.status
	}
	// Content type: a config false makes the node and the nodes under it
	// nonconfig; a leaf's is config or nonconfig, an internal node's
	// all or nonconfig.
	rf := b.refine(n, child)
	n.ownNonconfig = child.Config == yang.TSFalse || rf.nonconfig
	n.setCtype()
	n.presence = rf.presence
	n.mandatory = rf.mandatory
	if n.kind == ysList || n.kind == ysLeafList {
		n.min = rf.min
		if rf.max != ^uint64(0) {
			n.max = rf.max
		}
	}
	if st := ownStatement(child); st != nil && n.kind != ysCase {
		for _, s := range st.SubStatements() {
			if s.Keyword == "must" {
				me := &mustExpr{arg: s.Argument, node: child.Node, ns: n.ns}
				var err error
				if me.expr, err = parseXPath(s.Argument); err != nil {
					b.m.xpathError("must %q of node %s", s.Argument, name)
				} else {
					b.m.checkPrefixes(me.expr, child.Node, "must %q of node %s", s.Argument, name)
				}
				if t := findSub(s, "error-app-tag", ""); t != nil {
					me.errTag, me.hasTag = t.Argument, true
				}
				if t := findSub(s, "error-message", ""); t != nil {
					me.errMsg, me.hasMsg = t.Argument, true
				}
				n.musts = append(n.musts, me)
			}
		}
	}
	n.musts = append(n.musts, rf.musts...)
	switch n.kind {
	case ysLeaf, ysLeafList:
		// A type gottp can't check fails the validation when a value of
		// the node is cooked (fromRaw), not when the node is absent.
		t, err := b.m.newType(child.Type, child, n)
		if t == nil {
			t = &ysType{bad: err, model: b.m}
		}
		n.typ = t
		n.hasDefault = len(n.defaultTexts()) > 0
	case ysList:
		if l, ok := child.Node.(*yang.List); ok {
			for _, u := range l.Unique {
				if u == nil {
					continue
				}
				var paths []ysUnique
				for _, f := range strings.Fields(u.Name) {
					e, err := parseXPath(f)
					if err != nil {
						b.m.xpathError("the unique statement %q of list %s", u.Name, name)
						continue
					}
					b.m.checkPrefixes(e, u, "the unique statement %q of list %s", u.Name, name)
					paths = append(paths, ysUnique{arg: f, expr: e})
				}
				n.unique = append(n.unique, paths)
			}
		}
	}
	if child.Dir != nil && n.kind != ysLeaf && n.kind != ysLeafList && n.kind != ysAnydata {
		for _, cname := range b.order(child) {
			if c := b.node(n, child, cname, child.Dir[cname]); c != nil {
				if c.entry.RPC != nil || c.entry.Kind == yang.NotificationEntry {
					continue
				}
				n.children = append(n.children, c)
			}
		}
	}
	if n.kind == ysList && child.Key != "" {
		for _, k := range strings.Fields(child.Key) {
			if _, local, ok := strings.Cut(k, ":"); ok {
				k = local
			}
			kn := n.dataChild(k, n.ns)
			if kn == nil {
				n.badInst = unsupported("the key %s of list %s", k, name)
				continue
			}
			n.keys = append(n.keys, kn)
		}
	}
	return n
}

// setCtype sets n's content type from its own config and its parent's
// content type: a config false makes the node and the nodes under it
// nonconfig; a leaf's is config or nonconfig, an internal node's all or
// nonconfig.
func (n *ysNode) setCtype() {
	switch n.kind {
	case ysLeaf, ysLeafList, ysAnydata:
		switch {
		case n.ownNonconfig:
			n.ctype = ctNonconfig
		case n.parent.isConfig():
			n.ctype = ctConfig
		default:
			n.ctype = ctNonconfig
		}
	default:
		n.ctype = n.parent.ctype
		if n.ownNonconfig {
			n.ctype = ctNonconfig
		}
	}
}

// setCtypes sets the content types of n and the nodes under it.
func (n *ysNode) setCtypes() {
	n.setCtype()
	for _, c := range n.children {
		c.setCtypes()
	}
}

// isOwnCond reports whether c is written on entry's own statement.
func isOwnCond(entry *yang.Entry, c *condition) bool {
	st := ownStatement(entry)
	if st == nil {
		return false
	}
	for _, s := range st.SubStatements() {
		if s.Keyword == "when" && s.Argument == c.arg {
			return c.node == entry.Node
		}
	}
	return false
}

// statementStatus is the status statement of entry's own statement.
func statementStatus(entry *yang.Entry) (nodeStatus, bool) {
	st := ownStatement(entry)
	if st == nil {
		return statusCurrent, false
	}
	if s := findSub(st, "status", ""); s != nil {
		switch s.Argument {
		case "deprecated":
			return statusDeprecated, true
		case "obsolete":
			return statusObsolete, true
		}
		return statusCurrent, true
	}
	return statusCurrent, false
}

// postProcess sets the mandatory children of the internal nodes, as
// yangson's _post_process does: children first, then a list's keys.
func postProcess(n *ysNode) {
	for _, c := range n.children {
		postProcess(c)
	}
	if n.parent == nil {
		return
	}
	// A node a uses or augment with a when adds is under a yangson
	// GroupNode, which doesn't pass its mandatory children on.
	holder := n.parent
	switch n.kind {
	case ysLeaf, ysAnydata, ysChoice:
		if n.mandatory && len(n.groupWhens) == 0 {
			holder.addMandatoryChild(n)
		}
	case ysList, ysLeafList:
		if n.min > 0 && len(n.groupWhens) == 0 {
			holder.addMandatoryChild(n)
		}
	}
	if n.kind == ysList {
		for _, k := range n.keys {
			if !k.mandatory {
				k.mandatory = true
				if len(k.groupWhens) == 0 {
					n.addMandatoryChild(k)
				}
			}
		}
	}
}

// order returns the names of entry's children in yangson's order: as its
// statement and the groupings its uses name list them, then the nodes
// augments add, by module and name.
func (b *schemaBuilder) order(entry *yang.Entry) []string {
	seen := map[string]bool{}
	var names []string
	if entry.Node != nil {
		walkDataStatements(entry.Node, 0, func(name string) {
			if _, ok := entry.Dir[name]; ok && !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		})
	}
	var rest []string
	for name := range entry.Dir {
		if !seen[name] {
			rest = append(rest, name)
		}
	}
	modIndex := map[string]int{}
	for i, s := range b.m.sequence {
		modIndex[s] = i
	}
	sort.Slice(rest, func(i, j int) bool {
		mi, _ := entry.Dir[rest[i]].InstantiatingModule()
		mj, _ := entry.Dir[rest[j]].InstantiatingModule()
		if modIndex[mi] != modIndex[mj] {
			return modIndex[mi] < modIndex[mj]
		}
		return rest[i] < rest[j]
	})
	return append(names, rest...)
}

var dataStatementKeywords = map[string]bool{
	"container": true, "list": true, "leaf": true, "leaf-list": true,
	"choice": true, "case": true, "anydata": true, "anyxml": true,
}

// walkDataStatements calls f with the names of the data definitions of
// node's statement in order, a uses's grouping's in its place.
func walkDataStatements(node yang.Node, depth int, f func(name string)) {
	st := node.Statement()
	if st == nil || depth > 32 {
		return
	}
	var uses []*yang.Uses
	if v := reflect.ValueOf(node); v.Kind() == reflect.Ptr && v.Elem().Kind() == reflect.Struct {
		if fv := v.Elem().FieldByName("Uses"); fv.IsValid() {
			uses, _ = fv.Interface().([]*yang.Uses)
		}
	}
	for _, s := range st.SubStatements() {
		switch {
		case dataStatementKeywords[s.Keyword]:
			f(s.Argument)
		case s.Keyword == "uses":
			for _, u := range uses {
				if u.Source == s {
					if g := yang.FindGrouping(u, u.Name, map[string]bool{}); g != nil {
						walkDataStatements(g, depth+1, f)
					}
				}
			}
		}
	}
}

// xpathError records an XPath expression yangson's parser rejects, which
// makes its DataModel fail to load.
func (m *YangsonModel) xpathError(format string, args ...interface{}) {
	if m.xpathErr == nil && m.inRef == 0 {
		m.xpathErr = unsupported("validate_yangson: yangson's DataModel fails to load the "+format+", an XPath expression its parser rejects", args...)
	}
}

// checkPrefixes records an expression with a prefix the module it is
// written in (node) doesn't declare: yangson's DataModel raises
// UnknownPrefix.
func (m *YangsonModel) checkPrefixes(e xexpr, node yang.Node, format string, args ...interface{}) {
	for _, p := range xpathPrefixes(e) {
		if yang.FindModuleByPrefix(node, p) == nil {
			if m.xpathErr == nil && m.inRef == 0 {
				m.xpathErr = unsupported("validate_yangson: yangson's DataModel fails to load the "+format+", whose prefix "+p+" is not declared", args...)
			}
			return
		}
	}
}

// opNode makes the schema node of an rpc or notification at the top of
// module mod: yangson cooks the raw data of one (from_raw), then fails to
// validate it.
func (b *schemaBuilder) opNode(root *ysNode, mod, name string, entry *yang.Entry) *ysNode {
	ns, err := entry.InstantiatingModule()
	if err != nil || !b.m.implemented[ns] {
		return nil
	}
	op := &ysNode{kind: ysContainer, name: name, ns: ns, entry: entry, parent: root, op: true, ctype: ctAll}
	addChildren := func(n *ysNode, e *yang.Entry) {
		for _, cname := range b.order(e) {
			if c := b.node(n, e, cname, e.Dir[cname]); c != nil {
				n.children = append(n.children, c)
			}
		}
	}
	if entry.RPC != nil {
		for _, io := range []struct {
			name string
			e    *yang.Entry
		}{{"input", entry.RPC.Input}, {"output", entry.RPC.Output}} {
			if io.e == nil {
				continue
			}
			n := &ysNode{kind: ysContainer, name: io.name, ns: ns, entry: io.e, parent: op, ctype: ctAll}
			addChildren(n, io.e)
			op.children = append(op.children, n)
		}
	} else {
		addChildren(op, entry)
	}
	return op
}

// ysRefined is what the refines of a node leave it (yangson's refine:
// the node handles the refine's substatements as its own).
type ysRefined struct {
	presence, mandatory, nonconfig bool
	min, max                       uint64
	musts                          []*mustExpr
}

// refine applies to n, the node of entry, the refines of the uses that
// add it, in yangson's order. A refine whose path yangson finds no node
// at is ignored, as yangson ignores it; a refine statement yangson fails
// to load the data model with is recorded (xpathError).
func (b *schemaBuilder) refine(n *ysNode, entry *yang.Entry) ysRefined {
	r := ysRefined{mandatory: entry.Mandatory == yang.TSTrue}
	if c, ok := entry.Node.(*yang.Container); ok && c.Presence != nil {
		r.presence = true
	}
	if la := entry.ListAttr; la != nil {
		r.min, r.max = la.MinElements, la.MaxElements
	}
	refines, _ := refinesFor(entry)
	isSeq := n.kind == ysList || n.kind == ysLeafList
	fail := func(what string) {
		if b.m.loadErr == nil {
			b.m.loadErr = unsupported("validate_yangson: yangson's DataModel fails to load the refine of node %s: %s", n.name, what)
		}
	}
	for _, ref := range refines {
		if ref.Source == nil {
			continue
		}
		for _, s := range ref.Source.SubStatements() {
			arg := strings.TrimSpace(s.Argument)
			switch s.Keyword {
			case "presence":
				if n.kind != ysContainer {
					fail("presence on a node that is not a container")
				}
				r.presence = true
			case "mandatory":
				switch s.Argument {
				case "true":
					r.mandatory = true
				case "false":
					r.mandatory = false
				}
			case "min-elements", "max-elements":
				if !isSeq {
					fail(s.Keyword + " on a node that is not a list or leaf-list")
					continue
				}
				if s.Keyword == "max-elements" && s.Argument == "unbounded" {
					r.max = ^uint64(0)
					continue
				}
				v, err := strconv.ParseUint(arg, 10, 64)
				if err != nil {
					fail(s.Keyword + " " + pyStrRepr(s.Argument))
					continue
				}
				if s.Keyword == "min-elements" {
					r.min = v
				} else {
					r.max = v
				}
			case "config":
				if s.Argument == "false" {
					r.nonconfig = true
				}
			case "must":
				me := &mustExpr{arg: s.Argument, node: ref, ns: n.ns}
				var err error
				if me.expr, err = parseXPath(s.Argument); err != nil {
					b.m.xpathError("must %q of node %s", s.Argument, n.name)
				} else {
					b.m.checkPrefixes(me.expr, ref, "must %q of node %s", s.Argument, n.name)
				}
				if t := findSub(s, "error-app-tag", ""); t != nil {
					me.errTag, me.hasTag = t.Argument, true
				}
				if t := findSub(s, "error-message", ""); t != nil {
					me.errMsg, me.hasMsg = t.Argument, true
				}
				r.musts = append(r.musts, me)
			case "default":
				switch n.kind {
				case ysLeaf, ysChoice:
					n.dflt, n.dfltSet = []string{s.Argument}, true
				case ysLeafList:
					if !n.dfltSet {
						n.dflt, n.dfltSet = append([]string(nil), entry.Default...), true
					}
					n.dflt = append(n.dflt, s.Argument)
				default:
					fail("default on a node that is not a leaf, leaf-list or choice")
				}
			}
		}
	}
	return r
}

// defaultTexts are the default statements of leaf or leaf-list n (or the
// type's default), after the refines.
func (n *ysNode) defaultTexts() []string {
	if n.dfltSet {
		return n.dflt
	}
	return n.entry.DefaultValues()
}
