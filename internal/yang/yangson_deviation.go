package yang

import (
	"strconv"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// The deviations (RFC 7950 7.20.3) of validate_yangson's data model,
// applied to the schema tree as yangson's DataModel applies them: after
// the augments, those of each implemented module in yangson's module
// order, each deviate and each of its substatements in turn.
//
// goyang, which gottp loads the modules with, has applied the deviations
// to its entries already, so the tree is built without the not-supported
// nodes and with the replaced types. applyDeviations sets the rest as
// yangson does (after the refines, which yangson applies first) and
// refuses, with an UnsupportedError, every deviation it can't apply
// exactly: where yangson and RFC 7950 disagree, where the deviation is
// ambiguous, or where gottp's port can't follow yangson.

// devTracker is a node's statements of one keyword, as its own statement,
// its refines and the deviations so far leave them (the last is the
// value of a single-valued one).
type devTracker map[string][]string

func (b *schemaBuilder) applyDeviations(root *ysNode) error {
	m := b.m
	for _, name := range m.sequence {
		ym := m.byName[name]
		if ym == nil || ym.stmt == nil || !ym.hasDeviation {
			continue
		}
		gmod := m.ms.mset.Modules[name]
		if gmod == nil {
			return unsupported("module %s has deviations, and goyang didn't load it", name)
		}
		for _, dev := range ym.stmt.subs {
			if dev.pref != "" || dev.kw != "deviation" {
				continue
			}
			if err := b.applyDeviation(root, ym, gmod, dev); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *schemaBuilder) applyDeviation(root *ysNode, ym *yangsonModule, gmod *yang.Module, dev *ysStmt) error {
	if dev.arg == nil {
		return unsupported("a deviation statement of module %s has no argument", ym.name)
	}
	path := strings.TrimSpace(*dev.arg)
	where := "the deviation " + pyStrRepr(path) + " of module " + ym.name
	target, err := b.deviationTarget(root, ym, gmod, path, where)
	if err != nil {
		return err
	}
	var deviates []*ysStmt
	for _, d := range dev.subs {
		if d.pref == "" && d.kw == "deviate" {
			deviates = append(deviates, d)
		}
	}
	if target == nil {
		// yangson ignores a deviation whose target isn't in the schema
		// (a node of an import-only module, or one an if-feature leaves
		// out). goyang has removed a not-supported target already.
		return nil
	}
	if b.devTrackers == nil {
		b.devTrackers = map[*ysNode]devTracker{}
	}
	tr := b.devTrackers[target]
	if tr == nil {
		tr = b.devTrack(target)
		b.devTrackers[target] = tr
	}
	touched := map[string]bool{}
	for _, d := range deviates {
		action := d.argument()
		if action == "replace" && target.kind == ysLeafList {
			nd := 0
			for _, s := range d.subs {
				if s.pref == "" && s.kw == "default" {
					nd++
				}
			}
			if nd > 1 {
				// yangson empties the defaults for each default
				// statement, so only the last stays; RFC 7950 replaces
				// them with all of them.
				return unsupported("%s: deviate replace with %d defaults on leaf-list %s, which yangson and RFC 7950 apply differently", where, nd, target.name)
			}
		}
		switch action {
		case "not-supported":
			// goyang removes the node, so the tree has none: a target
			// that is still there wasn't removed as yangson removes it.
			return unsupported("%s: deviate not-supported on node %s, which goyang, which gottp loads the modules with, didn't remove", where, target.name)
		case "add", "replace", "delete":
		default:
			return unsupported("%s: deviate %s, which is not add, replace, delete or not-supported", where, pyStrRepr(action))
		}
		for _, s := range d.subs {
			if s.pref != "" {
				continue // an extension, which yangson ignores
			}
			if err := b.deviate(target, tr, ym, gmod, action, s, where); err != nil {
				return err
			}
			touched[s.kw] = true
		}
	}
	b.devSettle(target, tr, touched)
	return nil
}

// deviationTarget is the schema node path names (an absolute schema node
// identifier), nil when the tree has none.
func (b *schemaBuilder) deviationTarget(root *ysNode, ym *yangsonModule, gmod *yang.Module, path, where string) (*ysNode, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, unsupported("%s: the target is not an absolute schema node identifier", where)
	}
	cur := root
	for i, step := range strings.Split(path[1:], "/") {
		step = strings.TrimSpace(step)
		prefix, local, qualified := strings.Cut(step, ":")
		ns := ym.name
		if qualified {
			mod := yang.FindModuleByPrefix(gmod, prefix)
			if mod == nil {
				return nil, unsupported("%s: module %s declares no prefix %s", where, ym.name, prefix)
			}
			ns = moduleName(mod)
		} else {
			local = step
		}
		if local == "" {
			return nil, unsupported("%s: the target has an empty step", where)
		}
		if cur.bad != nil {
			return nil, unsupported("%s: the target is under node %s, which gottp can't validate as yangson does: %s", where, cur.name, cur.bad.What)
		}
		var next *ysNode
		for _, c := range cur.children {
			if c.name == local && c.ns == ns {
				next = c
				break
			}
		}
		if next == nil {
			if i == 0 && root.ops[ns+":"+local] != nil {
				return nil, unsupported("%s: the target is in an rpc or notification, whose deviations gottp's port doesn't apply", where)
			}
			return nil, nil
		}
		cur = next
	}
	return cur, nil
}

// devTrack is the deviation-relevant statements of n before the
// deviations: its own statement's, then its refines'.
func (b *schemaBuilder) devTrack(n *ysNode) devTracker {
	tr := devTracker{}
	add := func(st *yang.Statement) {
		if st == nil {
			return
		}
		for _, s := range st.SubStatements() {
			switch s.Keyword {
			case "config", "mandatory", "min-elements", "max-elements", "units", "default":
				tr[s.Keyword] = append(tr[s.Keyword], s.Argument)
			}
		}
	}
	add(ownStatement(n.entry))
	refines, _ := refinesFor(n.entry)
	for _, r := range refines {
		if r.Source == nil {
			continue
		}
		for _, s := range r.Source.SubStatements() {
			switch s.Keyword {
			case "config", "mandatory", "min-elements", "max-elements":
				tr[s.Keyword] = append(tr[s.Keyword], s.Argument)
			case "default":
				if n.kind == ysLeafList {
					tr["default"] = append(tr["default"], s.Argument)
				} else {
					tr["default"] = []string{s.Argument}
				}
			}
		}
	}
	return tr
}

// last is the value of a single-valued statement; ok is false for none.
func (tr devTracker) last(kw string) (string, bool) {
	if v := tr[kw]; len(v) > 0 {
		return v[len(v)-1], true
	}
	return "", false
}

// deviate applies substatement s of a deviate action to node n.
func (b *schemaBuilder) deviate(n *ysNode, tr devTracker, ym *yangsonModule, gmod *yang.Module, action string, s *ysStmt, where string) error {
	arg := s.argument()
	refuse := func(why string, args ...interface{}) error {
		return unsupported("%s: deviate %s %s on node %s: "+why, append([]interface{}{where, action, s.kw, n.name}, args...)...)
	}
	kinds := map[string][]ysKind{
		"config":       {ysContainer, ysList, ysLeaf, ysLeafList, ysChoice, ysAnydata},
		"default":      {ysLeaf, ysLeafList, ysChoice},
		"mandatory":    {ysLeaf, ysChoice, ysAnydata},
		"min-elements": {ysList, ysLeafList},
		"max-elements": {ysList, ysLeafList},
		"must":         {ysContainer, ysList, ysLeaf, ysLeafList, ysAnydata},
		"type":         {ysLeaf, ysLeafList},
		"units":        {ysLeaf, ysLeafList},
	}
	allowed, known := kinds[s.kw]
	if !known {
		if s.kw == "unique" {
			// yangson reads the unique's unprefixed names in the deviation
			// module, RFC 7950 in the list's.
			return refuse("gottp's port doesn't apply a deviated unique")
		}
		return refuse("not a property a deviation can change")
	}
	ok := false
	for _, k := range allowed {
		ok = ok || n.kind == k
	}
	if !ok {
		return refuse("the node has no such property")
	}
	if action == "delete" {
		// RFC 7950 7.20.3.2: the argument must be the target's.
		switch s.kw {
		case "must":
			for i, me := range n.musts {
				if me.arg == arg {
					if me.expr != nil && me.ns != ym.name && xpathHasUnprefixed(me.expr) {
						// yangson compares the expressions with the
						// unprefixed names read in the deviation's
						// module, so it deletes nothing.
						return refuse("the must has a name without a prefix, which yangson reads in module %s, so it doesn't delete the must, and RFC 7950 does", ym.name)
					}
					n.musts = append(n.musts[:i:i], n.musts[i+1:]...)
					return nil
				}
			}
			return refuse("the node has no must %s to delete", pyStrRepr(arg))
		case "type":
			return refuse("a type can only be replaced")
		case "default":
			if n.kind == ysLeafList {
				// goyang refuses it, and yangson deletes the first equal
				// value.
				return refuse("gottp's port doesn't delete a leaf-list's default")
			}
		}
		if v, has := tr.last(s.kw); !has || v != arg {
			return refuse("the node's %s is not %s", s.kw, pyStrRepr(arg))
		}
		delete(tr, s.kw)
		return nil
	}
	switch s.kw {
	case "config":
		switch arg {
		case "false":
		case "true":
			// yangson ignores a config true; RFC 7950 makes the node
			// config, which matters when it is config false now (or its
			// parent is).
			if b.devNonconfig(n, tr) || !n.parent.isConfig() {
				return refuse("yangson leaves a config false node nonconfig, where RFC 7950 makes it config")
			}
		default:
			return refuse("the argument is not true or false")
		}
		tr["config"] = []string{arg}
	case "mandatory":
		if arg != "true" && arg != "false" {
			return refuse("the argument is not true or false")
		}
		tr["mandatory"] = []string{arg}
	case "min-elements":
		if _, err := strconv.ParseUint(arg, 10, 64); err != nil {
			return refuse("the argument is not a number")
		}
		tr["min-elements"] = []string{arg}
	case "max-elements":
		if _, err := strconv.ParseUint(arg, 10, 64); err != nil && arg != "unbounded" {
			return refuse("the argument is not a number")
		}
		tr["max-elements"] = []string{arg}
	case "units":
		tr["units"] = []string{arg}
	case "default":
		switch {
		case n.kind != ysLeafList:
			tr["default"] = []string{arg}
		case action == "add":
			tr["default"] = append(tr["default"], arg)
		default:
			tr["default"] = []string{arg}
		}
	case "must":
		if action == "replace" {
			// yangson empties the musts for each must statement, RFC 7950
			// doesn't say what replacing one of several musts does.
			return refuse("a must can only be added or deleted")
		}
		me := &mustExpr{arg: arg, node: gmod, ns: ym.name}
		e, err := parseXPath(arg)
		if err != nil {
			b.m.xpathError("must %q of node %s", arg, n.name)
		} else {
			me.expr = e
			b.m.checkPrefixes(e, gmod, "must %q of node %s", arg, n.name)
			if ym.name != n.ns && xpathHasUnprefixed(e) {
				// yangson reads an unprefixed name in the deviation's
				// module, RFC 7950 6.4.1 in the node's.
				return refuse("the must has a name without a prefix, which yangson reads in module %s and RFC 7950 in module %s", ym.name, n.ns)
			}
		}
		if t := s.find1("error-app-tag", ""); t != nil {
			me.errTag, me.hasTag = t.argument(), true
		}
		if t := s.find1("error-message", ""); t != nil {
			me.errMsg, me.hasMsg = t.argument(), true
		}
		n.musts = append(n.musts, me)
	case "type":
		if action != "replace" {
			// yangson ignores a deviate add of a type, goyang applies it.
			return refuse("a type can only be replaced")
		}
		if _, twice := tr["type"]; twice {
			return refuse("the node's type is replaced twice, which goyang may apply in another order")
		}
		tr["type"] = []string{arg}
		orig := leafTypeStatement(n.entry)
		if n.entry.Type == nil || orig != nil && n.entry.Type == orig.YangType {
			return refuse("goyang, which gottp loads the modules with, didn't replace the type")
		}
		if k, bad := devTypeKind(n.entry.Type); bad {
			return refuse("the new type is or holds a %s, whose statements gottp's port reads from the node's own type, not the deviation's", k)
		}
	}
	return nil
}

// devNonconfig reports whether n's own config is false as tr leaves it
// (yangson reads only a config false).
func (b *schemaBuilder) devNonconfig(n *ysNode, tr devTracker) bool {
	for _, v := range tr["config"] {
		if v == "false" {
			return true
		}
	}
	return false
}

// devTypeKind is the first type kind in t (or its union's members) that
// gottp's port can't check when a deviation replaced the node's type.
func devTypeKind(t *yang.YangType) (yang.TypeKind, bool) {
	switch t.Kind {
	case yang.Yenum, yang.Ybits, yang.Yidentityref, yang.Yleafref, yang.YinstanceIdentifier:
		return t.Kind, true
	case yang.Yunion:
		for _, m := range t.Type {
			if k, bad := devTypeKind(m); bad {
				return k, true
			}
		}
	}
	return 0, false
}

// devSettle sets n's properties the deviations touched from tr.
func (b *schemaBuilder) devSettle(n *ysNode, tr devTracker, touched map[string]bool) {
	if touched["config"] {
		n.ownNonconfig = b.devNonconfig(n, tr)
		n.setCtypes()
	}
	if touched["mandatory"] {
		v, _ := tr.last("mandatory")
		n.mandatory = v == "true"
	}
	if touched["min-elements"] {
		v, _ := tr.last("min-elements")
		n.min, _ = strconv.ParseUint(v, 10, 64)
	}
	if touched["max-elements"] {
		v, _ := tr.last("max-elements")
		n.max = 0 // unbounded
		if x, err := strconv.ParseUint(v, 10, 64); err == nil {
			n.max = x
		}
	}
	if n.kind == ysLeaf || n.kind == ysLeafList || n.kind == ysChoice {
		if touched["default"] || touched["mandatory"] || touched["min-elements"] || touched["type"] {
			// yangson's default: the default statements, else the type's.
			d := append([]string(nil), tr["default"]...)
			if len(d) == 0 && n.kind != ysChoice && n.entry.Type != nil && n.entry.Type.HasDefault {
				d = []string{n.entry.Type.Default}
			}
			n.dflt, n.dfltSet = d, true
		}
		if n.kind != ysChoice {
			n.hasDefault = len(n.defaultTexts()) > 0
		}
	}
}

// xpathHasUnprefixed reports whether e has a name test without a prefix.
func xpathHasUnprefixed(e xexpr) bool {
	found := false
	walkXPathSteps(e, func(s *xStep) {
		if s.qn.kind == qnName && s.qn.prefix == "" {
			found = true
		}
	})
	return found
}
