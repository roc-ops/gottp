package cerberus

import (
	"container/list"
	"math"
	"math/big"
	"sort"
	"strings"
	"sync"

	"github.com/roc-ops/gottp/internal/call"
)

// This file ports cerberus/schema.py: DefinitionSchema, which expands a
// schema (logical shortcuts such as anyof_type, deprecated rule names) and
// validates it with a SchemaValidator against the rules' own schema
// (Validator.rules), raising SchemaError with the SchemaValidator's
// errors. Cerberus's schema and rules-set registries are empty in TTP, so
// a schema or rules set named by a string is never found.

// targetRules is Validator.rules, with the dict order Cerberus builds it
// in; validationRules is Validator.validation_rules.
var targetRules, validationRules = func() (*omap, *omap) {
	callableOrList := func() *omap {
		return omapOf("oneof", []interface{}{
			omapOf("type", "callable"),
			omapOf("type", "list", "schema", omapOf("oneof", []interface{}{
				omapOf("type", "callable"),
				omapOf("type", "string", "allowed", tuple{}),
			})),
			omapOf("type", "string", "allowed", tuple{}),
		})
	}
	validation := omapOf(
		"allof", omapOf("type", "list", "logical", "allof"),
		"allow_unknown", omapOf("oneof", []interface{}{
			omapOf("type", "boolean"),
			omapOf("type", []interface{}{"dict", "string"}, "check_with", "bulk_schema"),
		}),
		"allowed", omapOf("type", "container"),
		"anyof", omapOf("type", "list", "logical", "anyof"),
		"check_with", callableOrList(),
		"contains", omapOf("empty", false),
		"dependencies", omapOf("type", tuple{"dict", "hashable", "list"}, "check_with", "dependencies"),
		"empty", omapOf("type", "boolean"),
		"excludes", omapOf("type", tuple{"hashable", "list"}, "schema", omapOf("type", "hashable")),
		"forbidden", omapOf("type", "list"),
		"items", omapOf("type", "list", "check_with", "items"),
		"keysrules", omapOf("type", []interface{}{"dict", "string"}, "check_with", "bulk_schema", "forbidden", []interface{}{"rename", "rename_handler"}),
		"max", omapOf("nullable", false),
		"maxlength", omapOf("type", "integer"),
		"meta", newOmap(),
		"min", omapOf("nullable", false),
		"minlength", omapOf("type", "integer"),
		"noneof", omapOf("type", "list", "logical", "noneof"),
		"nullable", omapOf("type", "boolean"),
		"oneof", omapOf("type", "list", "logical", "oneof"),
		"readonly", omapOf("type", "boolean"),
		"regex", omapOf("type", "string"),
		"require_all", omapOf("type", "boolean"),
		"required", omapOf("type", "boolean"),
		"schema", omapOf("type", []interface{}{"dict", "string"}, "anyof", []interface{}{
			omapOf("check_with", "schema"),
			omapOf("check_with", "bulk_schema"),
		}),
		"type", omapOf("type", []interface{}{"string", "list"}, "check_with", "type"),
		"valuesrules", omapOf("type", []interface{}{"dict", "string"}, "check_with", "bulk_schema", "forbidden", []interface{}{"rename", "rename_handler"}),
	)
	all := validation.Copy()
	all.Set("coerce", callableOrList())
	all.Set("default", omapOf("nullable", true))
	all.Set("default_setter", omapOf("oneof", []interface{}{
		omapOf("type", "callable"),
		omapOf("type", "string", "allowed", tuple{}),
	}))
	all.Set("purge_unknown", omapOf("type", "boolean"))
	all.Set("rename", omapOf("type", "hashable"))
	all.Set("rename_handler", callableOrList())
	return all, validation
}()

// typeNames is Validator.types.
var typeNames = []interface{}{"binary", "boolean", "container", "date", "datetime", "dict", "float", "integer", "list", "number", "set", "string"}

// definitionSchema is DefinitionSchema(validator, schema): the schema,
// expanded and validated.
func definitionSchema(schema interface{}) *omap {
	m, ok := schema.(*omap)
	if !ok {
		m = dictOf(schema)
	}
	m = expand(m)
	validateSchema(m)
	return m
}

// dictOf is dict(x) for a schema that isn't a mapping, or the SchemaError
// DefinitionSchema raises when that fails.
func dictOf(x interface{}) *omap {
	fail := func() {
		panic(&PyError{Type: "SchemaError", Msg: "schema definition for field '" + str(x) + "' must be a dict"})
	}
	var items []interface{}
	switch y := x.(type) {
	case []interface{}:
		items = y
	case tuple:
		items = y
	default:
		fail()
	}
	m := newOmap()
	for _, item := range items {
		if !isSequence(item) {
			fail()
		}
		pair := iter(item)
		if len(pair) != 2 || !isHashable(pair[0]) {
			fail()
		}
		m.Set(pair[0], pair[1])
	}
	return m
}

// expand is DefinitionSchema.expand, which changes schema in place.
func expand(schema *omap) *omap {
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(*PyError); !ok {
					panic(r)
				}
			}
		}()
		expandLogicalShortcuts(schema)
		expandSubschemas(schema)
	}()
	renameDeprecated(schema)
	return schema
}

func expandOne(rules interface{}) interface{} {
	m := omapOf(0, rules)
	expand(m)
	return getItem(m, 0)
}

func isOfRule(x interface{}) bool {
	s, ok := x.(string)
	if !ok {
		return false
	}
	for _, p := range []string{"allof_", "anyof_", "noneof_", "oneof_"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func expandLogicalShortcuts(schema *omap) {
	for _, f := range schema.Keys() {
		rules := getItem(schema, f)
		var ofRules []interface{}
		for _, x := range iter(rules) {
			if isOfRule(x) {
				ofRules = append(ofRules, x)
			}
		}
		for _, of := range ofRules {
			r, ok := rules.(*omap)
			if !ok {
				raise("AttributeError", "'%s' object has no attribute 'update'", typeName(rules))
			}
			op, rule, _ := strings.Cut(of.(string), "_")
			list := []interface{}{}
			r.Set(op, list)
			for _, val := range iter(getItem(r, of)) {
				list = append(list, omapOf(rule, val))
				r.Set(op, list)
			}
			r.Del(of)
		}
	}
}

func expandSubschemas(schema *omap) {
	for _, f := range schema.Keys() {
		rulesVal := getItem(schema, f)
		if rules, ok := rulesVal.(*omap); ok && rules.Has("schema") {
			sub := getItem(rules, "schema")
			subMap, ok := sub.(*omap)
			if !ok {
				raise("AttributeError", "'%s' object has no attribute 'values'", typeName(sub))
			}
			mapping := true
			for _, val := range subMap.Values() {
				if !isMapping(val) {
					mapping = false
				}
			}
			if mapping {
				rules.Set("schema", expand(subMap))
			} else {
				rules.Set("schema", expandOne(subMap))
			}
		}
		for _, rule := range []string{"keysrules", "valuesrules", "keyschema", "valueschema"} {
			if in(rule, getItem(schema, f)) {
				rules := itemSetter(getItem(schema, f))
				rules.Set(rule, expandOne(getItem(rules, rule)))
			}
		}
		for _, rule := range []string{"allof", "anyof", "items", "noneof", "oneof"} {
			if in(rule, getItem(schema, f)) {
				rules := itemSetter(getItem(schema, f))
				val := getItem(rules, rule)
				if !isSequence(val) {
					continue
				}
				var out []interface{}
				for _, item := range iter(val) {
					out = append(out, expandOne(item))
				}
				rules.Set(rule, out)
			}
		}
	}
}

// itemSetter is a value Python assigns an item of with a string key: a
// dict, or the TypeError for anything else.
func itemSetter(x interface{}) *omap {
	m, ok := x.(*omap)
	if !ok {
		if isStr(x) {
			raise("TypeError", "'str' object does not support item assignment")
		}
		raise("TypeError", "'%s' object is not subscriptable", typeName(x))
	}
	return m
}

func renameDeprecated(schema *omap) {
	for _, f := range schema.Keys() {
		rules := getItem(schema, f)
		if isStr(rules) {
			continue
		}
		for _, pair := range [][2]string{{"keyschema", "keysrules"}, {"validator", "check_with"}, {"valueschema", "valuesrules"}} {
			old, nw := pair[0], pair[1]
			if !in(old, rules) {
				continue
			}
			if in(nw, rules) {
				raise("RuntimeError", "The rule '{new}' is also present with its old name '{old}' in the same set of rules.")
			}
			r := itemSetter(rules)
			r.Set(nw, getItem(r, old))
			r.Del(old)
		}
	}
}

// validateSchema is DefinitionSchema.validate(schema).
func validateSchema(schema *omap) {
	hashCanon(schema, false)
	test := newOmap()
	for _, f := range schema.Keys() {
		rules := getItem(schema, f)
		if s, ok := rules.(string); ok {
			test.Set(f, s)
			continue
		}
		m, ok := rules.(*omap)
		if !ok {
			raise("AttributeError", "'%s' object has no attribute 'items'", typeName(rules))
		}
		tr := newOmap()
		for _, rule := range m.Keys() {
			name, ok := rule.(string)
			if !ok {
				raise("AttributeError", "'%s' object has no attribute 'replace'", typeName(rule))
			}
			tr.Set(strings.ReplaceAll(name, " ", "_"), getItem(m, rule))
		}
		test.Set(f, tr)
	}
	sv := newValidator(config{
		allowUnknown: omapOf("allow_unknown", false, "schema", targetRules, "type", "dict"),
		meta:         &metaCtx{knownRulesSetRefs: map[string]bool{}, knownSchemaRefs: map[string]bool{}, valid: map[string]bool{}},
	}, nil)
	if !sv.validate(test, false, false) {
		tree := formatErrors(sv.errs, true)
		panic(&PyError{Type: "SchemaError", Msg: repr(tree), Errors: toGo(tree)})
	}
}

// metaCheckWith runs the SchemaValidator's check_with handlers.
func (v *validator) metaCheckWith(name string, field, value interface{}) {
	switch name {
	case "bulk_schema":
		v.checkBulkSchema(field, value)
	case "dependencies":
		switch x := value.(type) {
		case string:
		case *omap:
			c := v.child([]interface{}{field}, nil, omapOf("valuesrules", omapOf("type", "list")), func(cfg *config) { cfg.allowUnknown = true })
			if !c.validate(x, false, false) {
				v.errBulk(c.errs)
			}
		case []interface{}, tuple:
			for _, item := range iter(x) {
				if !isHashable(item) {
					p := v.docPath.add(field)
					v.errMsg(tuple(p.elems), "All dependencies must be a hashable type.")
					break
				}
			}
		}
	case "items":
		for i, s := range iter(value) {
			v.checkBulkSchema(tuple{field, i}, s)
		}
	case "schema":
		if s, ok := value.(string); ok {
			if v.cfg.meta.knownSchemaRefs[s] {
				return
			}
			v.cfg.meta.knownSchemaRefs[s] = true
			p := v.docPath.add(field)
			v.errMsg(tuple(p.elems), "Schema definition "+s+" not found.")
			return
		}
		h := "map:" + hashCanon(value, false)
		if v.cfg.meta.valid[h] {
			return
		}
		m, ok := value.(*omap)
		if !ok {
			raise("AttributeError", "'%s' object has no attribute 'items'", typeName(value))
		}
		expanded := newOmap()
		for _, k := range m.Keys() {
			val := getItem(m, k)
			if isStr(val) {
				val = nil
			}
			expanded.Set(k, val)
		}
		allow := v.rootAllowUnknown()
		c := v.child([]interface{}{field}, nil, nil, func(cfg *config) { cfg.allowUnknown = allow })
		c.validate(expanded, false, false)
		if len(c.errs) > 0 {
			v.errBulk(c.errs)
		} else {
			v.cfg.meta.valid[h] = true
		}
	case "type":
		var vals pyset
		if isStr(value) {
			vals = newSet([]interface{}{value})
		} else {
			vals = newSet(iter(value))
		}
		var invalid []string
		for _, t := range vals {
			if contains(typeNames, t) {
				continue
			}
			s, ok := t.(string)
			if !ok {
				raise("TypeError", "sequence item 0: expected str instance, %s found", typeName(t))
			}
			invalid = append(invalid, s)
		}
		if len(invalid) > 0 {
			v.errMsg(field, "Unsupported types: "+strings.Join(invalid, ", "))
		}
	default:
		raise("RuntimeError", "There's no handler for '%s' in the 'validator' domain.", name)
	}
}

// checkBulkSchema is _check_with_bulk_schema: value is a rules set.
func (v *validator) checkBulkSchema(field, value interface{}) {
	if s, ok := value.(string); ok {
		if v.cfg.meta.knownRulesSetRefs[s] {
			return
		}
		v.cfg.meta.knownRulesSetRefs[s] = true
		v.errMsg(field, "Rules set definition "+s+" not found.")
		return
	}
	h := "turing:" + hashCanon(omapOf("turing", value), false)
	if v.cfg.meta.valid[h] {
		return
	}
	c := v.child(crumb(field), nil, targetRules, func(cfg *config) { cfg.allowUnknown = false })
	c.validate(value, false, false)
	if len(c.errs) > 0 {
		v.errBulk(c.errs)
	} else {
		v.cfg.meta.valid[h] = true
	}
}

// metaLogical is SchemaValidatorMixin._validate_logical: each definition
// of an *of-rule is a rules set without normalization rules.
func (v *validator) metaLogical(rule, field, value interface{}) {
	if !isSequence(value) {
		v.err(field, errBadType)
		return
	}
	c := v.child(crumb(rule), nil, validationRules, func(cfg *config) { cfg.allowUnknown = false })
	for _, constraints := range iter(value) {
		h := "turing:" + hashCanon(omapOf("turing", constraints), false)
		if v.cfg.meta.valid[h] {
			continue
		}
		c.validate(constraints, false, false)
		if len(c.errs) > 0 {
			v.errBulk(c.errs)
		} else {
			v.cfg.meta.valid[h] = true
		}
	}
}

// hashCanon is a canonical form of Cerberus's mapping_hash(m) (the
// frozenset mapping_to_frozenset makes of it), which raises TypeError for
// what it can't hash. Values Python's hash calls equal (1, 1.0, True) get
// the same form.
func hashCanon(v interface{}, inSeq bool) string {
	switch x := v.(type) {
	case *omap:
		items := make([]string, 0, x.Len())
		for _, k := range x.Keys() {
			val := getItem(x, k)
			var vs string
			switch y := val.(type) {
			case *omap:
				vs = hashCanon(y, false)
			case string:
				// A str is a Sequence: a tuple of its characters.
				vs = hashCanon(iter(y), false)
			case []interface{}, tuple:
				parts := []string{}
				for _, item := range iter(y) {
					if m, ok := item.(*omap); ok {
						parts = append(parts, hashCanon(m, false))
					} else {
						parts = append(parts, scalarCanon(item))
					}
				}
				vs = "T(" + strings.Join(parts, ",") + ")"
			default:
				vs = scalarCanon(val)
			}
			items = append(items, scalarCanon(k)+":"+vs)
		}
		sort.Strings(items)
		return "F{" + strings.Join(items, ",") + "}"
	case []interface{}:
		parts := []string{}
		for _, item := range x {
			parts = append(parts, scalarCanon(item))
		}
		return "T(" + strings.Join(parts, ",") + ")"
	}
	return scalarCanon(v)
}

// scalarCanon is the canonical form of a value hashed as it is.
func scalarCanon(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return "N"
	case string:
		return "s" + call.Repr(x)
	case bool:
		if x {
			return "n1"
		}
		return "n0"
	case int:
		return "n" + itoa(x)
	case *big.Int:
		return "n" + x.String()
	case float64:
		if x == math.Trunc(x) && !math.IsInf(x, 0) {
			f := new(big.Float).SetFloat64(x)
			i, _ := f.Int(nil)
			return "n" + i.String()
		}
		return "f" + call.Repr(x)
	case tuple:
		parts := []string{}
		for _, item := range x {
			parts = append(parts, scalarCanon(item))
		}
		return "t(" + strings.Join(parts, ",") + ")"
	case *omap:
		return hashCanon(x, true)
	case []interface{}:
		raise("TypeError", "unhashable type: 'list'")
	case pyset:
		raise("TypeError", "unhashable type: 'set'")
	}
	return "o" + str(v)
}

// schemaCache holds the result of checking the schemas gottp has seen
// most recently (DefinitionSchema), keyed by the schema's repr: Python TTP
// checks a schema once per validator too (Cerberus's _valid_schemas). It
// keeps at most maxCachedSchemas, dropping the least recently used, so a
// long-running caller passing ever new schemas doesn't grow it without
// bound.
var schemaCache = newLRU(maxCachedSchemas)

const maxCachedSchemas = 256

type checked struct {
	schema *omap
	err    *PyError
}

func checkedSchema(schema interface{}) (*omap, *PyError) {
	key := typeName(schema) + ":" + repr(schema)
	if ch, ok := schemaCache.get(key); ok {
		return ch.schema, ch.err
	}
	ch := &checked{}
	func() {
		defer func() {
			if r := recover(); r != nil {
				ch.err = toPyError(r)
			}
		}()
		ch.schema = definitionSchema(schema)
	}()
	schemaCache.put(key, ch)
	return ch.schema, ch.err
}

// lru is a mutex-guarded least-recently-used cache.
type lru struct {
	mu    sync.Mutex
	max   int
	items map[string]*list.Element
	order *list.List // front: most recently used
}

type lruEntry struct {
	key string
	val *checked
}

func newLRU(max int) *lru {
	return &lru{max: max, items: map[string]*list.Element{}, order: list.New()}
}

func (c *lru) get(key string) (*checked, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(e)
	return e.Value.(*lruEntry).val, true
}

func (c *lru) put(key string, val *checked) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[key]; ok {
		e.Value.(*lruEntry).val = val
		c.order.MoveToFront(e)
		return
	}
	c.items[key] = c.order.PushFront(&lruEntry{key, val})
	for c.order.Len() > c.max {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.items, last.Value.(*lruEntry).key)
	}
}

func (c *lru) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}
