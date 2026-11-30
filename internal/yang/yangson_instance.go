package yang

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/openconfig/goyang/pkg/yang"

	"github.com/roc-ops/gottp/internal/call"
)

// An instance validated as yangson validates it: DataModel.from_raw cooks
// the raw data tree (RFC 7951 JSON, here a Python TTP result), raising
// RawMemberError for a member the schema doesn't have and RawTypeError for
// a value of the wrong kind; InstanceNode.validate(scope, ctype) then
// walks it from the root, checking at each node what yangson checks, in
// yangson's order, and raises the first error as yangson does.
//
// The members of an object are visited in the order of their names, the
// order gottp's results give a dict's keys. yangson visits them in the raw
// data's order (the order Python TTP's results inserted them), which
// gottp's results don't keep (#265), so when an instance has several
// errors gottp may report another one than yangson; the verdict is the
// same.

// Validation scopes (yangson's ValidationScope).
const (
	ScopeSyntax    = 1
	ScopeSemantics = 2
	ScopeAll       = 3
)

// ContentType parses yangson's ContentType name: "all", "config" or
// "nonconfig".
func ContentType(name string) (ct contentType, ok bool) {
	switch name {
	case "all":
		return ctAll, true
	case "config":
		return ctConfig, true
	case "nonconfig":
		return ctNonconfig, true
	}
	return 0, false
}

// yinst is a node of a cooked instance: an object (the root, a container
// or a list entry), an array (a list or leaf-list member) or a scalar (a
// leaf, a leaf-list entry or an anydata value).
type yinst struct {
	sn     *ysNode
	parent *yinst // the instance node above: for an entry, its array
	route  string // yangson's instance route
	iname  string // a member's name

	isObject bool
	members  []*yinst          // an object's, in the order of their raw names
	byName   map[string]*yinst // an object's members by instance name
	bare     map[string]interface{}

	isArray bool
	entries []*yinst

	index int         // an entry's index
	val   interface{} // a scalar's cooked value
	raw   interface{} // a scalar's raw value, or an anydata's

	xn *xnode
}

// YangsonInstance is a cooked instance of a YangsonModel.
type YangsonInstance struct {
	m    *YangsonModel
	root *yinst
}

// ysPanic carries an error out of the pattern evaluation.
type ysPanic struct{ err error }

func rawMemberError(path string) error {
	return &PythonError{Type: "yangson.exceptions.RawMemberError", Message: path}
}

func rawTypeError(path, expected string) error {
	return &PythonError{Type: "yangson.exceptions.RawTypeError", Message: "{" + path + "} expected " + expected}
}

// validationError is yangson's SchemaError, SemanticError or
// YangTypeError at inst; tag "" is None.
func validationError(class string, inst *yinst, tag, msg string) error {
	if tag == "" {
		tag = "None"
	}
	m := "{" + inst.instanceRoute() + "} " + tag
	if msg != "" {
		m += ": " + msg
	}
	return &PythonError{Type: "yangson.exceptions." + class, Message: m}
}

func (n *yinst) instanceRoute() string {
	if n.route == "" {
		return "/"
	}
	return n.route
}

// Cook is DataModel.from_raw.
func (m *YangsonModel) Cook(data interface{}) (*YangsonInstance, error) {
	c := &cooker{m: m}
	root, err := c.object(m.root, data, "", nil, "")
	if err != nil {
		return nil, err
	}
	inst := &YangsonInstance{m: m, root: root}
	return inst, nil
}

type cooker struct {
	m *YangsonModel
}

// object cooks raw, the value of an internal node sn (the root, a
// container or a list entry), at JSON pointer jptr.
func (c *cooker) object(sn *ysNode, raw interface{}, jptr string, parent *yinst, route string) (*yinst, error) {
	d, ok := toDict(raw)
	if !ok {
		return nil, rawTypeError(jptr, "object")
	}
	obj := &yinst{sn: sn, parent: parent, route: route, isObject: true, byName: map[string]*yinst{}, bare: map[string]interface{}{}}
	type rawMember struct {
		qn string
		ch *ysNode
	}
	var rms []rawMember
	for qn := range d {
		rm := rawMember{qn: qn}
		if !strings.HasPrefix(qn, "@") {
			name, ns := qn, sn.ns
			if p, local, ok := strings.Cut(qn, ":"); ok {
				name, ns = local, p
			}
			if sn.kind != ysRoot || ns != "" {
				rm.ch = sn.dataChild(name, ns)
			}
		}
		rms = append(rms, rm)
	}
	sort.Slice(rms, func(i, j int) bool { return rms[i].qn < rms[j].qn })
	for _, rm := range rms {
		if strings.HasPrefix(rm.qn, "@") {
			return nil, unsupported("the metadata annotation %q", rm.qn)
		}
		npath := jptr + "/" + rm.qn
		if rm.ch == nil {
			if sn.kind == ysRoot && c.m.isOperation(rm.qn) {
				return nil, unsupported("the rpc, action or notification %q", rm.qn)
			}
			return nil, rawMemberError(npath)
		}
		ch := rm.ch
		if ch.bad != nil {
			return nil, ch.bad
		}
		if ch.badInst != nil {
			return nil, ch.badInst
		}
		iname := ch.name
		if jptr == "" || sn.ns != ch.ns {
			iname = ch.ns + ":" + ch.name
		}
		mroute := route + "/" + iname
		mem, err := c.member(ch, d[rm.qn], npath, obj, mroute)
		if err != nil {
			return nil, err
		}
		mem.iname = iname
		if old, dup := obj.byName[iname]; dup {
			for i, x := range obj.members {
				if x == old {
					obj.members = append(obj.members[:i], obj.members[i+1:]...)
					break
				}
			}
		}
		obj.byName[iname] = mem
		obj.members = append(obj.members, mem)
		obj.bare[ch.name] = mem.bareValue()
	}
	return obj, nil
}

// rawDepth is how deep the JSON value v nests lists and objects, stopping
// past ysMaxNesting.
func rawDepth(v interface{}, depth int) int {
	if depth > ysMaxNesting {
		return depth
	}
	deepest := depth
	if d, ok := toDict(v); ok {
		for _, e := range d {
			deepest = max(deepest, rawDepth(e, depth+1))
		}
	} else if l, ok := toList(v); ok {
		for _, e := range l {
			deepest = max(deepest, rawDepth(e, depth+1))
		}
	}
	return deepest
}

// bareValue is the value the XPath evaluator (xpath.go) reads for n.
func (n *yinst) bareValue() interface{} {
	switch {
	case n.isObject:
		return n.bare
	case n.isArray:
		l := make([]interface{}, len(n.entries))
		for i, e := range n.entries {
			l[i] = e.bareValue()
		}
		return l
	}
	switch v := n.val.(type) {
	case ysInt:
		return v.v
	case ysEmpty:
		return nil
	case string, bool:
		return v
	}
	// A value whose XPath string gottp doesn't derive (xpath.go's
	// canonicalString leaves it unknown).
	return n
}

// member cooks raw, the value of data node ch, a member of obj.
func (c *cooker) member(ch *ysNode, raw interface{}, jptr string, obj *yinst, route string) (*yinst, error) {
	switch ch.kind {
	case ysContainer:
		return c.object(ch, raw, jptr, obj, route)
	case ysLeaf:
		v, err := terminalFromRaw(ch, raw, jptr)
		if err != nil {
			return nil, err
		}
		return &yinst{sn: ch, parent: obj, route: route, val: v, raw: raw}, nil
	case ysAnydata:
		if rawDepth(raw, 0) > ysMaxNesting {
			// yangson converts the value recursively (see ysMaxNesting).
			return nil, unsupported("the value of anydata %s nests more than %d deep; near Python's recursion limit yangson raises RecursionError", jptr, ysMaxNesting)
		}
		return &yinst{sn: ch, parent: obj, route: route, raw: raw, val: raw}, nil
	case ysList, ysLeafList:
		l, ok := toList(raw)
		if !ok {
			return nil, rawTypeError(jptr, "array")
		}
		arr := &yinst{sn: ch, parent: obj, route: route, isArray: true}
		for i, item := range l {
			var e *yinst
			var err error
			if ch.kind == ysList {
				element := "="
				if len(ch.keys) > 0 {
					d, ok := toDict(item)
					if !ok {
						return nil, rawTypeError(fmt.Sprintf("%s/%d", jptr, i), "object")
					}
					keys := make([]string, len(ch.keys))
					for k, kn := range ch.keys {
						if kv, ok := d[kn.name]; ok {
							keys[k] = call.Str(kv)
						} else {
							keys[k] = "<missing>"
						}
					}
					element += strings.Join(keys, ",")
				}
				e, err = c.object(ch, item, jptr+element, arr, "")
			} else {
				var v interface{}
				v, err = terminalFromRaw(ch, item, jptr+"/"+strconv.Itoa(i))
				e = &yinst{sn: ch, parent: arr, val: v, raw: item}
			}
			if err != nil {
				return nil, err
			}
			e.index = i
			arr.entries = append(arr.entries, e)
		}
		for _, e := range arr.entries {
			e.route = route + e.entrySelector()
			if e.isObject {
				e.reroute()
			}
		}
		return arr, nil
	}
	return nil, unsupported("node %s", ch.name)
}

// reroute sets the routes under an entry, now that its own is known.
func (n *yinst) reroute() {
	for _, m := range n.members {
		m.route = n.route + "/" + m.iname
		if m.isObject {
			m.reroute()
		}
		if m.isArray {
			for _, e := range m.entries {
				e.route = m.route + e.entrySelector()
				if e.isObject {
					e.reroute()
				}
			}
		}
	}
}

// entrySelector is yangson's _instance_route_entry of an entry: its keys,
// its value (a leaf-list's) or its index.
func (n *yinst) entrySelector() string {
	sn := n.sn
	if sn.kind == ysLeafList {
		return "[.=" + pyJSONString(pyStr(n.val)) + "]"
	}
	if len(sn.keys) == 0 {
		return fmt.Sprintf("[%d]", n.index+1)
	}
	var b strings.Builder
	for _, k := range sn.keys {
		kn := k.name
		key := k.name
		if k.ns != sn.ns {
			kn = k.ns + ":" + k.name
			key = kn
		}
		m := n.byName[key]
		if m == nil {
			return fmt.Sprintf("[%d]", n.index+1)
		}
		s, ok := k.typ.canonical(m.val)
		if !ok {
			return fmt.Sprintf("[%d]", n.index+1)
		}
		b.WriteString("[" + kn + "=" + pyJSONString(s) + "]")
	}
	return b.String()
}

// pyJSONString is Python's json.dumps of a str (ensure_ascii).
func pyJSONString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20 || (r > 0x7f && r <= 0xffff):
			fmt.Fprintf(&b, `\u%04x`, r)
		case r > 0xffff:
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, r1, r2)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// terminalFromRaw is TerminalNode.from_raw.
func terminalFromRaw(sn *ysNode, raw interface{}, jptr string) (interface{}, error) {
	if sn.typ == nil {
		return nil, unsupported("node %s has no type", sn.name)
	}
	v, err := sn.typ.fromRaw(raw)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, rawTypeError(jptr, sn.typ.yangType()+" value")
	}
	return v, nil
}

// isOperation reports whether a top-level member name names an rpc,
// action or notification, which yangson reads as a subschema.
func (m *YangsonModel) isOperation(qn string) bool {
	p, local, ok := strings.Cut(qn, ":")
	if !ok {
		return false
	}
	mod, ok := m.ms.GetSchema(p)
	if !ok || mod == nil {
		return false
	}
	e := mod.Dir[local]
	return e != nil && (e.RPC != nil || e.Kind == yang.NotificationEntry)
}

// Validate is InstanceNode.validate(scope, ctype) of the root.
func (inst *YangsonInstance) Validate(scope int, ctype contentType) (err error) {
	defer func() {
		if r := recover(); r != nil {
			p, ok := r.(ysPanic)
			if !ok {
				panic(r)
			}
			err = p.err
		}
	}()
	v := &ysValidator{m: inst.m, scope: scope, ctype: ctype, inst: inst}
	inst.root.xn = &xnode{value: inst.root.bare}
	return v.internal(inst.root)
}

type ysValidator struct {
	m     *YangsonModel
	scope int
	ctype contentType
	inst  *YangsonInstance
}

func (v *ysValidator) syntax() bool    { return v.scope&ScopeSyntax != 0 }
func (v *ysValidator) semantics() bool { return v.scope&ScopeSemantics != 0 }

// xnodeOf returns the XPath node of n.
func (v *ysValidator) xnodeOf(n *yinst) *xnode {
	if n.xn != nil {
		return n.xn
	}
	var parent *xnode
	p := n.parent
	if p != nil && p.isArray {
		p = p.parent
	}
	if p != nil && p.sn.kind != ysRoot {
		parent = v.xnodeOf(p)
	}
	n.xn = &xnode{value: n.bareValue(), entry: n.sn.entry, parent: parent}
	return n.xn
}

// internal is InternalNode._validate of an object: its schema pattern
// (syntax), then its members.
func (v *ysValidator) internal(obj *yinst) error {
	if v.syntax() {
		if err := v.schemaPattern(obj); err != nil {
			return err
		}
	}
	for _, m := range obj.members {
		if err := v.member(m); err != nil {
			return err
		}
	}
	return nil
}

// member validates a member of an object, as its schema node's _validate
// does.
func (v *ysValidator) member(m *yinst) error {
	sn := m.sn
	switch sn.kind {
	case ysContainer:
		if err := v.musts(m); err != nil {
			return err
		}
		return v.internal(m)
	case ysLeaf:
		if err := v.musts(m); err != nil {
			return err
		}
		return v.terminal(m)
	case ysAnydata:
		return v.musts(m)
	case ysList, ysLeafList:
		if v.semantics() {
			if err := v.listProps(m); err != nil {
				return err
			}
			n := uint64(len(m.entries))
			if n < sn.min {
				return validationError("SemanticError", m, "too-few-elements", "")
			}
			if sn.max > 0 && n > sn.max {
				return validationError("SemanticError", m, "too-many-elements", "")
			}
		}
		for _, e := range m.entries {
			if err := v.musts(e); err != nil {
				return err
			}
			if sn.kind == ysList {
				if err := v.internal(e); err != nil {
					return err
				}
			} else if err := v.terminal(e); err != nil {
				return err
			}
		}
		return nil
	}
	return unsupported("node %s", sn.name)
}

// musts checks n's must statements (semantics).
func (v *ysValidator) musts(n *yinst) error {
	if !v.semantics() {
		return nil
	}
	for _, me := range n.sn.musts {
		if me.expr == nil {
			return unsupported("must %q of node %s is outside the XPath subset gottp evaluates", me.arg, n.sn.name)
		}
		ctx := &xctx{node: v.xnodeOf(n), module: me.node, complete: v.m.v}
		switch evalBool(me.expr, ctx) {
		case triFalse:
			tag := "must-violation"
			if me.hasTag && me.errTag != "" {
				tag = me.errTag
			}
			return validationError("SemanticError", n, tag, me.errMsg)
		case triUnknown:
			return unsupported("gottp can't evaluate must %q of node %s here", me.arg, n.sn.name)
		}
	}
	return nil
}

// terminal is TerminalNode._validate: the value's type (syntax) and a
// leafref's target (semantics).
func (v *ysValidator) terminal(n *yinst) error {
	t := n.sn.typ
	if v.syntax() {
		ok, tag, msg, err := t.contains(n.val)
		if err != nil {
			return err
		}
		if !ok {
			return validationError("YangTypeError", n, tag, msg)
		}
	}
	if t.kind == yang.Yleafref && v.semantics() && t.required {
		found, err := v.deref(n)
		if err != nil {
			return err
		}
		if !found {
			return validationError("SemanticError", n, "instance-required", "")
		}
	}
	return nil
}

// listProps is _check_list_props: a list's keys and unique statements, a
// config leaf-list's repeated values.
func (v *ysValidator) listProps(arr *yinst) error {
	sn := arr.sn
	if sn.kind == ysLeafList {
		if sn.ctype == ctConfig {
			seen := map[string]bool{}
			for _, e := range arr.entries {
				k := pyEqualKey(e.val)
				if seen[k] {
					return validationError("SemanticError", arr, "repeated-leaf-list-value", "")
				}
				seen[k] = true
			}
		}
		return nil
	}
	if len(sn.keys) > 0 {
		seen := map[string]bool{}
		for i, e := range arr.entries {
			var parts []string
			var vals []interface{}
			for _, k := range sn.keys {
				key := k.name
				if k.ns != sn.ns {
					key = k.ns + ":" + k.name
				}
				m := e.byName[key]
				if m == nil {
					return validationError("SchemaError", arr.entries[i], "list-key-missing", key)
				}
				parts = append(parts, pyEqualKey(m.val))
				vals = append(vals, m.val)
			}
			id := strings.Join(parts, "\x01")
			if seen[id] {
				var r string
				if len(vals) == 1 {
					r = pyRepr(vals[0])
				} else {
					rs := make([]string, len(vals))
					for j, x := range vals {
						rs[j] = pyRepr(x)
					}
					r = "(" + strings.Join(rs, ", ") + ")"
				}
				return validationError("SemanticError", arr, "non-unique-key", r)
			}
			seen[id] = true
		}
	}
	for _, u := range sn.unique {
		all := map[string]bool{}
		for i, e := range arr.entries {
			var uvals [][]string
			for _, path := range u {
				vals, err := v.uniqueValues(e, path)
				if err != nil {
					return err
				}
				uvals = append(uvals, vals)
			}
			tups := product(uvals)
			for _, t := range tups {
				if all[t] {
					return validationError("SemanticError", arr, fmt.Sprintf("data-not-unique: entry %d", i), "")
				}
			}
			for _, t := range tups {
				all[t] = true
			}
		}
	}
	return nil
}

func product(lists [][]string) []string {
	out := []string{""}
	for i, l := range lists {
		var next []string
		for _, prefix := range out {
			for _, x := range l {
				if i == 0 {
					next = append(next, x)
				} else {
					next = append(next, prefix+"\x02"+x)
				}
			}
		}
		out = next
	}
	return out
}

// uniqueValues returns the values the unique path reaches from entry e
// (with the defaults yangson adds).
func (v *ysValidator) uniqueValues(e *yinst, path []string) ([]string, error) {
	nodes := []*yinst{e}
	sn := e.sn
	for _, step := range path {
		name, ns := step, sn.ns
		if p, local, ok := strings.Cut(step, ":"); ok {
			name = local
			if mod := yang.FindModuleByPrefix(sn.entry.Node, p); mod != nil {
				ns = mod.Name
				if mod.Kind() == "submodule" && mod.BelongsTo != nil {
					ns = mod.BelongsTo.Name
				}
			}
		}
		child := sn.dataChild(name, ns)
		if child == nil {
			return nil, unsupported("the unique path %q of list %s", strings.Join(path, "/"), e.sn.name)
		}
		var next []*yinst
		for _, n := range nodes {
			var m *yinst
			for _, x := range n.members {
				if x.sn == child {
					m = x
				}
			}
			if m == nil {
				if child.hasDefault || (child.kind == ysContainer && !child.presence && hasDefaultsBelow(child)) {
					return nil, unsupported("the unique statement of list %s reaches node %s, which is absent and has a default", e.sn.name, child.name)
				}
				continue
			}
			if m.isArray {
				next = append(next, m.entries...)
			} else {
				next = append(next, m)
			}
		}
		nodes = next
		sn = child
	}
	var out []string
	for _, n := range nodes {
		out = append(out, pyEqualKey(n.val))
	}
	return out, nil
}

func hasDefaultsBelow(sn *ysNode) bool {
	for _, c := range sn.children {
		if c.hasDefault {
			return true
		}
		if (c.kind == ysContainer && !c.presence) || c.kind == ysChoice || c.kind == ysCase {
			if hasDefaultsBelow(c) {
				return true
			}
		}
	}
	return false
}

// deref reports whether the leafref n refers to an instance: a node its
// path reaches whose canonical string is n's.
func (v *ysValidator) deref(n *yinst) (bool, error) {
	t := n.sn.typ
	path := strings.TrimSpace(t.refPath)
	if strings.ContainsAny(path, "[]()*|") {
		return false, unsupported("the leafref path %q of node %s", t.refPath, n.sn.name)
	}
	own, ok := t.canonical(n.val)
	if !ok {
		return false, unsupported("the value of leafref node %s", n.sn.name)
	}
	var nodes []*yinst
	if strings.HasPrefix(path, "/") {
		nodes = []*yinst{v.inst.root}
		path = path[1:]
	} else {
		nodes = []*yinst{n}
	}
	for _, step := range strings.Split(path, "/") {
		step = strings.TrimSpace(step)
		var next []*yinst
		switch step {
		case "", ".":
			continue
		case "..":
			for _, x := range nodes {
				p := x.parent
				if p != nil && p.isArray {
					p = p.parent
				}
				if p == nil {
					return false, unsupported("the leafref path %q of node %s goes above the root", t.refPath, n.sn.name)
				}
				next = appendUnique(next, p)
			}
		default:
			name := step
			prefix, local, qualified := strings.Cut(step, ":")
			if qualified {
				name = local
			}
			for _, x := range nodes {
				if !x.isObject {
					continue
				}
				ns := x.sn.ns
				if qualified {
					mod := yang.FindModuleByPrefix(n.sn.entry.Node, prefix)
					if mod == nil {
						return false, unsupported("the prefix %s in the leafref path of node %s", prefix, n.sn.name)
					}
					ns = mod.Name
					if mod.Kind() == "submodule" && mod.BelongsTo != nil {
						ns = mod.BelongsTo.Name
					}
				} else if x.sn.kind == ysRoot {
					return false, unsupported("the leafref path %q of node %s", t.refPath, n.sn.name)
				}
				child := x.sn.dataChild(name, ns)
				if child == nil {
					continue
				}
				var m *yinst
				for _, mm := range x.members {
					if mm.sn == child {
						m = mm
					}
				}
				if m == nil {
					if child.hasDefault || (child.kind == ysContainer && !child.presence && hasDefaultsBelow(child)) {
						return false, unsupported("the leafref path of node %s reaches node %s, which is absent and has a default", n.sn.name, child.name)
					}
					continue
				}
				if m.isArray {
					next = append(next, m.entries...)
				} else {
					next = append(next, m)
				}
			}
		}
		nodes = next
	}
	for _, x := range nodes {
		if x.isObject || x.isArray || x.sn.typ == nil {
			continue
		}
		if s, ok := x.sn.typ.canonical(x.val); ok && s == own {
			return true, nil
		}
	}
	return false, nil
}

func appendUnique(l []*yinst, n *yinst) []*yinst {
	for _, x := range l {
		if x == n {
			return l
		}
	}
	return append(l, n)
}
