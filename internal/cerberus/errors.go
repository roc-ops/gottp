package cerberus

import (
	"fmt"
	"sort"
	"strings"
)

// PyError is a Python exception Cerberus raises: SchemaError for a schema
// it rejects, DocumentError for a document that isn't a dict, and the
// TypeError, AttributeError and so on that its code raises on odd input.
type PyError struct {
	Type string
	Msg  string
	// Errors is a SchemaError's errors (Cerberus's SchemaErrorHandler
	// tree), as gottp values; nil when the error is a message.
	Errors interface{}
}

func (e *PyError) Error() string { return e.Type + ": " + e.Msg }

// raise panics with a Python exception; the API functions recover it.
func raise(kind, format string, a ...interface{}) {
	panic(&PyError{Type: kind, Msg: fmt.Sprintf(format, a...)})
}

// schemaRuleTypeError is Cerberus's _SchemaRuleTypeError, raised when a
// schema rule meant for a list's items meets a mapping.
type schemaRuleTypeError struct{}

// abort is SchemaValidatorMixin's _Abort.
type abort struct{}

// errDef is Cerberus's ErrorDefinition.
type errDef struct {
	code int
	rule string // "" is None
}

var (
	errCustom          = errDef{0x00, ""}
	errRequiredField   = errDef{0x02, "required"}
	errUnknownField    = errDef{0x03, ""}
	errDependencies    = errDef{0x04, "dependencies"}
	errDependenciesVal = errDef{0x05, "dependencies"}
	errExcludesField   = errDef{0x06, "excludes"}
	errEmptyNotAllowed = errDef{0x22, "empty"}
	errNotNullable     = errDef{0x23, "nullable"}
	errBadType         = errDef{0x24, "type"}
	errBadTypeSchema   = errDef{0x25, "schema"}
	errItemsLength     = errDef{0x26, "items"}
	errMinLength       = errDef{0x27, "minlength"}
	errMaxLength       = errDef{0x28, "maxlength"}
	errRegexMismatch   = errDef{0x41, "regex"}
	errMinValue        = errDef{0x42, "min"}
	errMaxValue        = errDef{0x43, "max"}
	errUnallowedValue  = errDef{0x44, "allowed"}
	errUnallowedValues = errDef{0x45, "allowed"}
	errForbiddenValue  = errDef{0x46, "forbidden"}
	errForbiddenValues = errDef{0x47, "forbidden"}
	errMissingMembers  = errDef{0x48, "contains"}
	errReadonlyField   = errDef{0x63, "readonly"}
	errMappingSchema   = errDef{0x81, "schema"}
	errSequenceSchema  = errDef{0x82, "schema"}
	errKeysrules       = errDef{0x83, "keysrules"}
	errValuesrules     = errDef{0x84, "valuesrules"}
	errBadItems        = errDef{0x8F, "items"}
	errNoneof          = errDef{0x91, "noneof"}
	errOneof           = errDef{0x92, "oneof"}
	errAnyof           = errDef{0x93, "anyof"}
	errAllof           = errDef{0x94, "allof"}
)

// messages are BasicErrorHandler.messages.
var messages = map[int]string{
	0x00: "{0}",
	0x01: "document is missing",
	0x02: "required field",
	0x03: "unknown field",
	0x04: "field '{0}' is required",
	0x05: "depends on these values: {constraint}",
	0x06: "{0} must not be present with '{field}'",
	0x21: "'{0}' is not a document, must be a dict",
	0x22: "empty values not allowed",
	0x23: "null value not allowed",
	0x24: "must be of {constraint} type",
	0x25: "must be of dict type",
	0x26: "length of list should be {0}, it is {1}",
	0x27: "min length is {constraint}",
	0x28: "max length is {constraint}",
	0x41: "value does not match regex '{constraint}'",
	0x42: "min value is {constraint}",
	0x43: "max value is {constraint}",
	0x44: "unallowed value {value}",
	0x45: "unallowed values {0}",
	0x46: "unallowed value {value}",
	0x47: "unallowed values {0}",
	0x48: "missing members {0}",
	0x61: "field '{field}' cannot be coerced: {0}",
	0x62: "field '{field}' cannot be renamed: {0}",
	0x63: "field is read-only",
	0x64: "default value for '{field}' cannot be set: {0}",
	0x81: "mapping doesn't validate subschema: {0}",
	0x82: "one or more sequence-items don't validate: {0}",
	0x83: "one or more keys of a mapping  don't validate: {0}",
	0x84: "one or more values in a mapping don't validate: {0}",
	0x85: "one or more sequence-items don't validate: {0}",
	0x91: "one or more definitions validate",
	0x92: "none or more than one rule validate",
	0x93: "no definitions validate",
	0x94: "one or more definitions don't validate",
}

// path is a document or schema path: a tuple, or (for the schema path of
// a required error that only require_all makes) the string
// "__require_all__", which Cerberus keeps as a str, so dropping a node
// from it drops a character.
type path struct {
	elems []interface{}
	isStr bool
}

func strPath(s string) path {
	p := path{isStr: true}
	for _, r := range s {
		p.elems = append(p.elems, string(r))
	}
	return p
}

func (p path) len() int { return len(p.elems) }

// add is p + elems (p is a tuple).
func (p path) add(elems ...interface{}) path {
	out := make([]interface{}, 0, len(p.elems)+len(elems))
	out = append(out, p.elems...)
	out = append(out, elems...)
	return path{elems: out}
}

// slice is p[from:], with Python's negative start.
func (p path) slice(from int) []interface{} {
	if from < 0 {
		from += len(p.elems)
		if from < 0 {
			from = 0
		}
	}
	if from >= len(p.elems) {
		return nil
	}
	return p.elems[from:]
}

// drop is drop_item_from_tuple(p, i): t[:i] + t[i+1:].
func (p path) drop(i int) path {
	if i >= len(p.elems) || i < 0 {
		return p
	}
	out := make([]interface{}, 0, len(p.elems)-1)
	out = append(out, p.elems[:i]...)
	out = append(out, p.elems[i+1:]...)
	return path{elems: out, isStr: p.isStr}
}

// index is p[i], or Python's IndexError.
func (p path) index(i int) interface{} {
	if i < 0 || i >= len(p.elems) {
		raise("IndexError", "tuple index out of range")
	}
	return p.elems[i]
}

func (p path) equal(q path) bool {
	return p.isStr == q.isStr && seqEq(p.elems, q.elems)
}

// verr is Cerberus's ValidationError.
type verr struct {
	docPath    path
	schemaPath path
	code       int
	rule       string
	constraint interface{}
	value      interface{}
	info       []interface{}
}

func (e *verr) isGroup() bool { return e.code&0x80 != 0 }
func (e *verr) isLogic() bool { return e.code&(0x90-0x80) != 0 }

// children is child_errors.
func (e *verr) children() []*verr {
	if !e.isGroup() {
		return nil
	}
	c, _ := e.info[0].([]*verr)
	return c
}

// field is the error's field: the document path's last node.
func (e *verr) field() interface{} {
	if e.docPath.len() == 0 {
		return nil
	}
	return e.docPath.elems[e.docPath.len()-1]
}

// defErrors is definitions_errors: the child errors of an *of-rule error
// by the index of the definition they come from, in order of first
// occurrence.
func (e *verr) defErrors() (keys []interface{}, groups map[interface{}][]*verr) {
	groups = map[interface{}][]*verr{}
	for _, c := range e.children() {
		i := c.schemaPath.index(e.schemaPath.len())
		k := canon(i)
		if _, ok := groups[k]; !ok {
			keys = append(keys, i)
		}
		groups[k] = append(groups[k], c)
	}
	return keys, groups
}

// clone is deepcopy(error) for what the error handler rewrites: the
// paths, here and in the child errors.
func (e *verr) clone() *verr {
	n := *e
	n.docPath = path{elems: append([]interface{}(nil), e.docPath.elems...), isStr: e.docPath.isStr}
	if e.isGroup() {
		kids := e.children()
		nk := make([]*verr, len(kids))
		for i, k := range kids {
			nk[i] = k.clone()
		}
		n.info = append([]interface{}{nk}, e.info[1:]...)
	}
	return &n
}

// verrLt is ValidationError.__lt__.
func verrLt(a, b *verr) bool {
	if !a.docPath.equal(b.docPath) {
		return comparePathsLt(a.docPath, b.docPath)
	}
	return comparePathsLt(a.schemaPath, b.schemaPath)
}

// comparePathsLt is Cerberus's compare_paths_lt.
func comparePathsLt(x, y path) bool {
	n := x.len()
	if y.len() < n {
		n = y.len()
	}
	if x.isStr == y.isStr && seqEq(x.elems[:n], y.elems[:n]) {
		return x.len() == n
	}
	for i := 0; i < n; i++ {
		a, b := x.elems[i], y.elems[i]
		for _, kind := range []func(interface{}) bool{isInt, isStr, isTuple} {
			if kind(a) {
				if !kind(b) {
					return true
				}
				break
			}
		}
		if eq(a, b) {
			continue
		}
		r, ok := lt(a, b)
		if !ok {
			raise("TypeError", "'<' not supported between instances of '%s' and '%s'", typeName(a), typeName(b))
		}
		return r
	}
	raise("RuntimeError", "")
	return false
}

func isTuple(v interface{}) bool {
	_, ok := v.(tuple)
	return ok
}

// sortErrors is list.sort() on an ErrorList, as CPython 3.12 sorts a list
// shorter than 64 items: count_run, reversing a descending run, then a
// binary insertion sort. compare_paths_lt calls two equal paths each less
// than the other, so the order of equal errors depends on the algorithm.
// A longer list is sorted stably.
func sortErrors(a []*verr) {
	n := len(a)
	if n < 2 {
		return
	}
	if n >= 64 {
		sort.SliceStable(a, func(i, j int) bool { return verrLt(a[i], a[j]) })
		return
	}
	run := 2
	if verrLt(a[1], a[0]) {
		for run < n && verrLt(a[run], a[run-1]) {
			run++
		}
		for i, j := 0, run-1; i < j; i, j = i+1, j-1 {
			a[i], a[j] = a[j], a[i]
		}
	} else {
		for run < n && !verrLt(a[run], a[run-1]) {
			run++
		}
	}
	for start := run; start < n; start++ {
		pivot := a[start]
		l, r := 0, start
		for l < r {
			p := l + (r-l)>>1
			if verrLt(pivot, a[p]) {
				r = p
			} else {
				l = p + 1
			}
		}
		copy(a[l+1:start+1], a[l:start])
		a[l] = pivot
	}
}

// hasCode is `definition in error_list`.
func hasCode(errs []*verr, d errDef) bool {
	for _, e := range errs {
		if e.code == d.code {
			return true
		}
	}
	return false
}

// errTree is Cerberus's DocumentErrorTree, which the readonly and
// dependencies rules query.
type errTree struct {
	errors      []*verr
	descendants map[interface{}]*errTree
}

func newErrTree() *errTree { return &errTree{descendants: map[interface{}]*errTree{}} }

func (t *errTree) add(e *verr) {
	if e.docPath.len() == 0 {
		t.errors = append(t.errors, e)
		return
	}
	t.addAt(t, e, 0)
}

// addAt is ErrorTreeNode.add for the node at depth.
func (t *errTree) addAt(root *errTree, e *verr, depth int) {
	key := e.docPath.elems[depth]
	k := canon(key)
	node, ok := t.descendants[k]
	if !ok {
		node = newErrTree()
		t.descendants[k] = node
	}
	if e.docPath.len() == depth+1 {
		node.errors = append(node.errors, e)
		if e.isGroup() {
			for _, c := range e.children() {
				root.add(c)
			}
		}
		return
	}
	node.addAt(root, e, depth+1)
}

// fetchNode is fetch_node_from(path): nil when there is no node.
func (t *errTree) fetchNode(p path) *errTree {
	node := t
	for _, key := range p.elems {
		next, ok := node.descendants[canon(key)]
		if !ok {
			return nil
		}
		node = next
	}
	return node
}

func (t *errTree) fetchErrors(p path) []*verr {
	if n := t.fetchNode(p); n != nil {
		return n.errors
	}
	return nil
}

// handler is BasicErrorHandler (schemaHandler: SchemaErrorHandler, whose
// message for an unknown field is "unknown rule").
type handler struct {
	tree          *omap
	schemaHandler bool
}

// format runs the handler on errs and returns its pretty_tree.
func formatErrors(errs []*verr, schemaHandler bool) *omap {
	h := &handler{tree: newOmap(), schemaHandler: schemaHandler}
	for _, e := range errs {
		h.add(e.clone())
	}
	for _, k := range h.tree.keys {
		v, _ := h.tree.Get(k)
		purgeEmptyDicts(v.([]interface{}), func(nv []interface{}) { h.tree.Set(k, nv) })
	}
	return h.tree
}

// purgeEmptyDicts is _purge_empty_dicts; set stores the shortened list.
func purgeEmptyDicts(list []interface{}, set func([]interface{})) {
	sub := list[len(list)-1].(*omap)
	if sub.Len() == 0 {
		set(list[:len(list)-1])
		return
	}
	for _, k := range sub.keys {
		v, _ := sub.Get(k)
		purgeEmptyDicts(v.([]interface{}), func(nv []interface{}) { sub.Set(k, nv) })
	}
}

func (h *handler) add(e *verr) {
	h.rewritePath(e, 0)
	switch {
	case e.isLogic():
		h.insertLogic(e)
	case e.isGroup():
		h.insertGroup(e)
	default:
		if _, ok := messages[e.code]; ok {
			h.insert(h.tree, e.docPath.elems, h.message(e.field(), e))
		}
	}
}

func (h *handler) message(field interface{}, e *verr) string {
	msg := messages[e.code]
	if h.schemaHandler && e.code == 0x03 {
		msg = "unknown rule"
	}
	var b strings.Builder
	for i := 0; i < len(msg); i++ {
		if msg[i] != '{' {
			b.WriteByte(msg[i])
			continue
		}
		j := strings.IndexByte(msg[i:], '}')
		name := msg[i+1 : i+j]
		i += j
		switch name {
		case "constraint":
			b.WriteString(str(e.constraint))
		case "field":
			b.WriteString(str(field))
		case "value":
			b.WriteString(str(e.value))
		default:
			n := int(name[0] - '0')
			if n >= len(e.info) {
				raise("IndexError", "Replacement index %d out of range for positional args tuple", n)
			}
			b.WriteString(str(e.info[n]))
		}
	}
	return b.String()
}

// insert is _insert_error: tree[field] is a list of messages ending with
// the dict of the field's subtree.
func (h *handler) insert(tree *omap, p []interface{}, node string) {
	field := p[0]
	if len(p) == 1 {
		if v, ok := tree.Get(field); ok {
			list := v.([]interface{})
			sub := list[len(list)-1]
			list = append(list[:len(list)-1:len(list)-1], node, sub)
			tree.Set(field, list)
		} else {
			tree.Set(field, []interface{}{node, newOmap()})
		}
		return
	}
	v, ok := tree.Get(field)
	if !ok {
		v = []interface{}{newOmap()}
		tree.Set(field, v)
	}
	list := v.([]interface{})
	h.insert(list[len(list)-1].(*omap), p[1:], node)
}

func (h *handler) insertGroup(e *verr) {
	for _, c := range e.children() {
		switch {
		case c.isLogic():
			h.insertLogic(c)
		case c.isGroup():
			h.insertGroup(c)
		default:
			h.insert(h.tree, c.docPath.elems, h.message(c.field(), c))
		}
	}
}

func (h *handler) insertLogic(e *verr) {
	field := e.field()
	h.insert(h.tree, e.docPath.elems, h.message(field, e))
	keys, groups := e.defErrors()
	for _, k := range keys {
		for _, c := range groups[canon(k)] {
			switch {
			case c.isLogic():
				h.insertLogic(c)
			case c.isGroup():
				h.insertGroup(c)
			default:
				h.insert(h.tree, c.docPath.elems, h.message(field, c))
			}
		}
	}
}

func (h *handler) rewritePath(e *verr, offset int) {
	switch {
	case e.isLogic():
		start := e.docPath.len() - offset
		keys, groups := e.defErrors()
		for _, k := range keys {
			defs := groups[canon(k)]
			if len(defs) == 0 {
				continue
			}
			p := e.docPath.add(fmt.Sprintf("%s definition %s", e.rule, str(k)))
			for _, c := range defs {
				c.docPath = p.add(c.docPath.slice(start)...)
				h.rewritePath(c, offset+1)
			}
		}
	case e.isGroup():
		start := e.docPath.len() - offset
		for _, c := range e.children() {
			c.docPath = e.docPath.add(c.docPath.slice(start)...)
			h.rewritePath(c, offset)
		}
	}
}
