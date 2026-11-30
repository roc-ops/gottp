package yang

import (
	"reflect"
	"sort"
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
	unique     [][][]string // a list's unique statements: each a list of paths
	// bad, when set, is why gottp can't validate an instance of the
	// node's parent the way yangson does; badInst why it can't validate
	// an instance of the node itself.
	bad, badInst *UnsupportedError
}

// mustExpr is a must statement.
type mustExpr struct {
	arg            string
	expr           xexpr
	node           yang.Node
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
				continue
			}
			if n := b.node(root, mod, cname, child); n != nil {
				root.children = append(root.children, n)
			}
		}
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
	p := v.props(child)
	if p.skip {
		n.bad = unsupported("a refine or deviation of node %s that gottp doesn't apply", name)
	}
	// Conditions: an if-feature that is false leaves the node out of the
	// schema; a when is evaluated in the instance.
	if cs := v.conditionsOf(entry, name); cs != nil {
		if cs.unknown {
			n.bad = unsupported("a refine of node %s that gottp doesn't apply", name)
		}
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
	ownNonconfig := child.Config == yang.TSFalse
	switch n.kind {
	case ysLeaf, ysLeafList, ysAnydata:
		switch {
		case ownNonconfig:
			n.ctype = ctNonconfig
		case parent.isConfig():
			n.ctype = ctConfig
		default:
			n.ctype = ctNonconfig
		}
	default:
		n.ctype = parent.ctype
		if ownNonconfig {
			n.ctype = ctNonconfig
		}
	}
	n.presence = p.presence
	n.mandatory = p.mandatory
	if n.kind == ysList || n.kind == ysLeafList {
		n.min = p.min
		if p.max != ^uint64(0) {
			n.max = p.max
		}
	}
	if st := ownStatement(child); st != nil && n.kind != ysCase {
		for _, s := range st.SubStatements() {
			if s.Keyword == "must" {
				me := &mustExpr{arg: s.Argument, node: child.Node}
				me.expr, _ = parseXPath(s.Argument)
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
	switch n.kind {
	case ysLeaf, ysLeafList:
		// A type gottp can't check fails the validation when a value of
		// the node is cooked (fromRaw), not when the node is absent.
		t, err := b.m.newType(child.Type, child, n)
		if t == nil {
			t = &ysType{bad: err, model: b.m}
		}
		n.typ = t
		n.hasDefault = len(child.DefaultValues()) > 0
	case ysList:
		if l, ok := child.Node.(*yang.List); ok {
			for _, u := range l.Unique {
				if u == nil {
					continue
				}
				var paths [][]string
				for _, f := range strings.Fields(u.Name) {
					var path []string
					for _, comp := range strings.Split(f, "/") {
						if comp != "" {
							path = append(path, comp)
						}
					}
					paths = append(paths, path)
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
