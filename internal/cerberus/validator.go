package cerberus

import (
	"slices"
	"strings"

	"github.com/roc-ops/gottp/internal/pyre"
)

// This file ports cerberus/validator.py (Cerberus 1.3.8): BareValidator's
// normalization and validation, rule by rule, with Cerberus's control flow
// (rules dropped from the queue, _SchemaRuleTypeError, child validators)
// kept as it is, so the verdicts and the errors are Cerberus's. Rules that
// take a Python callable or a custom validator method can't occur: gottp's
// <vars> can't hold a callable, and a string naming a method fails the
// schema check, as it does in Cerberus (no such method exists on
// Cerberus's own Validator, which TTP uses).

// config is a validator's _config: what a child validator inherits.
type config struct {
	allowUnknown interface{} // bool or a rules mapping
	requireAll   interface{}
	purgeUnknown interface{}
	isChild      bool
	hasRoot      bool
	rootAllow    interface{}
	rootRequire  interface{}
	rootDocument *omap
	isNormalized bool
	// meta is set for a SchemaValidator, which validates schemas.
	meta *metaCtx
}

// metaCtx is what a SchemaValidator and its children share.
type metaCtx struct {
	knownRulesSetRefs map[string]bool
	knownSchemaRefs   map[string]bool
	// valid is Validator._valid_schemas: the hashes of the schemas and
	// rules sets found valid, for this one schema check.
	valid map[string]bool
}

type validator struct {
	cfg        config
	schema     interface{} // *omap or nil
	document   *omap
	errs       []*verr
	tree       *errTree
	docPath    path
	schemaPath path
	update     bool
	unrequired []interface{} // _unrequired_by_excludes
	remaining  []string
}

func newValidator(cfg config, schema interface{}) *validator {
	return &validator{cfg: cfg, schema: schema, tree: newErrTree()}
}

// child is _get_child_validator. docCrumb and schemaCrumb extend the
// paths; set changes the child's config.
func (v *validator) child(docCrumb, schemaCrumb []interface{}, schema interface{}, set func(*config)) *validator {
	cfg := v.cfg
	if !v.cfg.isChild {
		cfg.isChild = true
		cfg.hasRoot = true
		cfg.rootAllow = v.cfg.allowUnknown
		cfg.rootRequire = v.cfg.requireAll
		cfg.rootDocument = v.document
	}
	if set != nil {
		set(&cfg)
	}
	c := newValidator(cfg, schema)
	c.docPath = v.docPath.add(docCrumb...)
	c.schemaPath = v.schemaPath.add(schemaCrumb...)
	return c
}

// crumb is a document_crumb or schema_crumb: a tuple extends the path by
// its items, anything else by itself.
func crumb(c interface{}) []interface{} {
	if t, ok := c.(tuple); ok {
		return t
	}
	return []interface{}{c}
}

func (v *validator) rootAllowUnknown() interface{} {
	if v.cfg.hasRoot {
		return v.cfg.rootAllow
	}
	return v.cfg.allowUnknown
}

func (v *validator) rootDocument() *omap {
	if v.cfg.hasRoot {
		return v.cfg.rootDocument
	}
	return v.document
}

// Errors

// errBulk is _error(errors).
func (v *validator) errBulk(errs []*verr) {
	v.errs = append(v.errs, errs...)
	sortErrors(v.errs)
	for _, e := range errs {
		v.tree.add(e)
	}
}

// errMsg is _error(field, message): a custom error.
func (v *validator) errMsg(field interface{}, msg string) {
	v.err(field, errCustom, msg)
}

// err is _error(field, definition, *info).
func (v *validator) err(field interface{}, d errDef, info ...interface{}) {
	docPath := v.docPath.add(field)
	schemaPath := v.schemaPath
	if d.code != errUnknownField.code && d.rule != "" {
		schemaPath = schemaPath.add(field, d.rule)
	}
	var constraint interface{}
	if d.rule != "" {
		s := resolveSchema(v.schema)
		if s == nil {
			raise("TypeError", "'NoneType' object is not subscriptable")
		}
		rs := resolveRulesSet(getItem(s, field))
		if rs == nil {
			raise("AttributeError", "'NoneType' object has no attribute 'get'")
		}
		switch d.rule {
		case "nullable":
			constraint = rs.GetOr(d.rule, false)
		case "required":
			constraint = rs.GetOr(d.rule, v.cfg.requireAll)
			if !rs.Has(d.rule) {
				schemaPath = strPath("__require_all__")
			}
		default:
			constraint = getItem(rs, d.rule)
		}
	}
	value, _ := v.document.Get(field)
	e := &verr{docPath: docPath, schemaPath: schemaPath, code: d.code, rule: d.rule, constraint: constraint, value: value, info: info}
	v.errBulk([]*verr{e})
}

// getItem is m[k], or Python's KeyError.
func getItem(m *omap, k interface{}) interface{} {
	val, ok := m.Get(k)
	if !ok {
		raise("KeyError", "%s", repr(k))
	}
	return val
}

// getAttr is x.get(k, def) on a value that must be a dict.
func getAttr(x interface{}, k, def interface{}) interface{} {
	m, ok := x.(*omap)
	if !ok {
		raise("AttributeError", "'%s' object has no attribute 'get'", typeName(x))
	}
	return m.GetOr(k, def)
}

// dropNodes is _drop_nodes_from_errorpaths.
func (v *validator) dropNodes(errs []*verr, dp, sp []int) {
	dpBase, spBase := v.docPath.len(), v.schemaPath.len()
	for _, e := range errs {
		for i := len(dp) - 1; i >= 0; i-- {
			e.docPath = e.docPath.drop(dpBase + dp[i])
		}
		for i := len(sp) - 1; i >= 0; i-- {
			e.schemaPath = e.schemaPath.drop(spBase + sp[i])
		}
		if e.isGroup() {
			v.dropNodes(e.children(), dp, sp)
		}
	}
}

// lookupField is _lookup_field: the field a dependency names and its
// value; found is false where Cerberus returns (None, None).
func (v *validator) lookupField(p interface{}) (name interface{}, value interface{}, found bool) {
	s, ok := p.(string)
	if !ok {
		raise("AttributeError", "'%s' object has no attribute 'startswith'", typeName(p))
	}
	var context interface{} = v.document
	if strings.HasPrefix(s, "^") {
		s = s[1:]
		if !strings.HasPrefix(s, "^") {
			context = v.rootDocument()
		}
	}
	parts := strings.Split(s, ".")
	for _, part := range parts {
		if !in(part, context) {
			return nil, nil, false
		}
		context = getAttr(context, part, newOmap())
	}
	return parts[len(parts)-1], context, true
}

func resolveRulesSet(x interface{}) *omap {
	m, _ := x.(*omap)
	return m
}

func resolveSchema(x interface{}) *omap {
	m, _ := x.(*omap)
	return m
}

// dropRemaining is _drop_remaining_rules; no rules empties the queue.
func (v *validator) dropRemaining(rules ...string) {
	if len(rules) == 0 {
		v.remaining = nil
		return
	}
	for _, r := range rules {
		if i := slices.Index(v.remaining, r); i >= 0 {
			v.remaining = slices.Delete(v.remaining, i, i+1)
		}
	}
}

// Document processing

// initProcessing is __init_processing (a schema passed to validate() is
// handled by the API, which validates it first).
func (v *validator) initProcessing(document interface{}) {
	v.errs = nil
	v.tree = newErrTree()
	if m, ok := document.(*omap); ok {
		v.document = m.Copy()
	}
	if !v.cfg.isChild {
		v.cfg.isNormalized = false
	}
	if v.schema == nil {
		if isMapping(v.cfg.allowUnknown) {
			v.schema = newOmap()
		} else {
			panic(&PyError{Type: "SchemaError", Msg: "validation schema missing"})
		}
	}
	if document == nil {
		panic(&PyError{Type: "DocumentError", Msg: "document is missing"})
	}
	if !isMapping(document) {
		panic(&PyError{Type: "DocumentError", Msg: "'" + str(document) + "' is not a document, must be a dict"})
	}
}

// normalized is normalized(document, always_return_document=True).
func (v *validator) normalized(document interface{}) *omap {
	v.initProcessing(document)
	v.normalizeMapping(v.document, v.schema)
	return v.document
}

func (v *validator) normalizeMapping(mapping *omap, schemaArg interface{}) {
	s, ok := schemaArg.(*omap)
	if !ok {
		raise("AttributeError", "'%s' object has no attribute 'copy'", typeName(schemaArg))
	}
	schema := s.Copy()
	for _, f := range schema.keys {
		val, _ := schema.Get(f)
		if rs := resolveRulesSet(val); rs != nil {
			schema.Set(f, rs)
		} else {
			schema.Set(f, nil)
		}
	}
	v.renameFields(mapping, schema)
	if truthy(v.cfg.purgeUnknown) && !truthy(v.cfg.allowUnknown) {
		for _, f := range mapping.Keys() {
			if !schema.Has(f) {
				mapping.Del(f)
			}
		}
	}
	v.validateReadonlyFields(mapping, schema)
	v.normalizeDefaultFields(mapping, schema)
	v.normalizeCoerce(mapping, schema)
	v.normalizeContainers(mapping, schema)
	v.cfg.isNormalized = true
}

// inRules is `rule in rules` for a field's (resolved) rules, which may be
// None.
func inRules(rule string, rules interface{}) bool {
	if rules == nil {
		raise("TypeError", "argument of type 'NoneType' is not iterable")
	}
	return in(rule, rules)
}

func (v *validator) renameFields(mapping, schema *omap) {
	v.checkRenameOrder(mapping, schema)
	for _, f := range mapping.Keys() {
		if rules, ok := schema.Get(f); ok {
			if inRules("rename", rules) {
				val := getItem(mapping, f)
				mapping.Set(getItem(rules.(*omap), "rename"), val)
				mapping.Del(f)
			}
			if inRules("rename_handler", rules) {
				v.renameHandler(mapping, f, getItem(rules.(*omap), "rename_handler"))
			}
		} else if au, ok := v.cfg.allowUnknown.(*omap); ok && au.Has("rename_handler") {
			v.renameHandler(mapping, f, getItem(au, "rename_handler"))
		}
	}
}

// checkRenameOrder fails, with a *RenameOrderError, for a mapping whose
// renamed result depends on its fields' order: Cerberus renames a
// document's fields in the document's order, which gottp's records don't
// keep. That is when the mapping has two fields the schema renames to the
// same name, or a field renamed to another field it has that is renamed
// too (a chain, or two fields renamed to each other). A schema with such
// renames validates any record that has only one of the fields as
// Cerberus does.
func (v *validator) checkRenameOrder(mapping, schema *omap) {
	type rename struct{ field, target interface{} }
	var renames []rename
	for _, f := range mapping.keys {
		rules, ok := schema.GetOr(f, nil).(*omap)
		if !ok || !rules.Has("rename") {
			continue
		}
		t, _ := rules.Get("rename")
		renames = append(renames, rename{f, t})
	}
	if len(renames) < 2 {
		return
	}
	for i, a := range renames {
		for _, b := range renames[i+1:] {
			if eq(a.target, b.target) {
				panic(&RenameOrderError{Fields: [2]interface{}{a.field, b.field}, Targets: [2]interface{}{a.target, b.target}, Record: mapping.Copy(), Path: v.docPath.elems})
			}
		}
	}
	for _, a := range renames {
		for _, b := range renames {
			if !eq(a.field, b.field) && eq(a.target, b.field) {
				panic(&RenameOrderError{Fields: [2]interface{}{a.field, b.field}, Targets: [2]interface{}{a.target, b.target}, Record: mapping.Copy(), Path: v.docPath.elems})
			}
		}
	}
}

func (v *validator) renameHandler(mapping *omap, field, handler interface{}) {
	newName := v.normalizeCoerceValue(handler, field, field, false, errDef{0x62, "rename_handler"})
	if !eq(newName, field) {
		mapping.Set(newName, getItem(mapping, field))
		mapping.Del(field)
	}
}

// normalizeCoerceValue is __normalize_coerce. gottp's <vars> hold no
// callables, so a processor can only be a string (no Validator method
// coerces by name) or a list of them.
func (v *validator) normalizeCoerceValue(processor, field, value interface{}, nullable bool, d errDef) interface{} {
	switch p := processor.(type) {
	case string:
		raise("RuntimeError", "There's no handler for '%s' in the 'normalize_coerce' domain.", p)
	case []interface{}, tuple, *omap, pyset:
		result := value
		for _, item := range iter(p) {
			result = v.normalizeCoerceValue(item, field, result, nullable, d)
			if hasCode(v.tree.fetchErrors(v.docPath.add(field)), errDef{0x61, "coerce"}) {
				break
			}
		}
		return result
	}
	if !(nullable && value == nil) {
		v.err(field, d, "'"+typeName(processor)+"' object is not callable")
	}
	return value
}

func (v *validator) normalizeCoerce(mapping, schema *omap) {
	d := errDef{0x61, "coerce"}
	for _, f := range mapping.Keys() {
		rules, inSchema := schema.Get(f)
		if inSchema && inRules("coerce", rules) {
			r := rules.(*omap)
			val := getItem(mapping, f)
			mapping.Set(f, v.normalizeCoerceValue(getItem(r, "coerce"), f, val, truthy(r.GetOr("nullable", false)), d))
		} else if au, ok := v.cfg.allowUnknown.(*omap); ok && au.Has("coerce") {
			val := getItem(mapping, f)
			mapping.Set(f, v.normalizeCoerceValue(getItem(au, "coerce"), f, val, truthy(au.GetOr("nullable", false)), d))
		}
	}
}

func (v *validator) validateReadonlyFields(mapping, schema *omap) {
	for _, f := range schema.Keys() {
		if !mapping.Has(f) {
			continue
		}
		rules, _ := schema.Get(f)
		if truthy(getAttr(rules, "readonly", nil)) {
			v.ruleReadonly(getItem(rules.(*omap), "readonly"), f, getItem(mapping, f))
		}
	}
}

func (v *validator) normalizeDefaultFields(mapping, schema *omap) {
	var empty []interface{}
	for _, f := range schema.Keys() {
		val, ok := mapping.Get(f)
		if !ok {
			empty = append(empty, f)
			continue
		}
		if val == nil {
			rules, _ := schema.Get(f)
			if !truthy(getAttr(rules, "nullable", false)) {
				empty = append(empty, f)
			}
		}
	}
	var withDefault []interface{}
	for _, f := range empty {
		rules, _ := schema.Get(f)
		if rules == nil {
			panic(schemaRuleTypeError{})
		}
		if in("default", rules) {
			withDefault = append(withDefault, f)
		}
	}
	for _, f := range withDefault {
		rules, _ := schema.Get(f)
		mapping.Set(f, getItem(rules.(*omap), "default"))
	}
	for _, f := range empty {
		rules, _ := schema.Get(f)
		if !in("default_setter", rules) {
			continue
		}
		// No Validator method sets a default by name, and <vars> hold no
		// callables: the setter fails.
		msg := "'" + typeName(getItem(rules.(*omap), "default_setter")) + "' object is not callable"
		if s, ok := getItem(rules.(*omap), "default_setter").(string); ok {
			msg = "There's no handler for '" + s + "' in the 'normalize_default_setter' domain."
		}
		v.err(f, errDef{0x64, "default_setter"}, msg)
	}
}

func (v *validator) normalizeContainers(mapping, schema *omap) {
	for _, f := range mapping.Keys() {
		rulesVal := schema.GetOr(f, tuple{})
		if rulesVal == nil {
			raise("TypeError", "'NoneType' object is not iterable")
		}
		rules := iter(rulesVal)
		has := func(r string) bool { return contains(rules, r) }
		val := getItem(mapping, f)
		switch {
		case isMapping(val):
			if has("keysrules") {
				v.normalizeKeysrules(f, mapping, getItem(rulesVal.(*omap), "keysrules"))
			}
			if has("valuesrules") {
				v.normalizeValuesrules(f, mapping, getItem(rulesVal.(*omap), "valuesrules"))
			}
			if has("allow_unknown") || has("purge_unknown") || has("schema") || isMapping(v.cfg.allowUnknown) {
				func() {
					defer func() {
						if r := recover(); r != nil {
							if _, ok := r.(schemaRuleTypeError); !ok {
								panic(r)
							}
						}
					}()
					v.normalizePerSchema(f, mapping, schema)
				}()
			}
		case isStr(val):
			continue
		case isSequence(val):
			if has("schema") {
				v.normalizeSequence(f, mapping, getItem(getItem(schema, f).(*omap), "schema"), "schema")
			} else if has("items") {
				items := getItem(getItem(schema, f).(*omap), "items")
				if pyLen(items) != pyLen(val) {
					continue
				}
				v.normalizeSequence(f, mapping, items, "items")
			}
		}
	}
}

func (v *validator) normalizeKeysrules(field interface{}, mapping *omap, rules interface{}) {
	sub := getItem(mapping, field).(*omap)
	schema, document := newOmap(), newOmap()
	for _, k := range sub.Keys() {
		schema.Set(k, rules)
		document.Set(k, k)
	}
	c := v.child([]interface{}{field}, []interface{}{field, "keysrules"}, schema, nil)
	result := c.normalized(document)
	if len(c.errs) > 0 {
		v.dropNodes(c.errs, nil, []int{2, 4})
		v.errBulk(c.errs)
	}
	for _, k := range result.Keys() {
		nk := getItem(result, k)
		if eq(k, nk) {
			continue
		}
		if in(nk, sub) {
			sub.Set(nk, getItem(sub, k))
		} else {
			sub.Set(nk, getItem(sub, k))
			sub.Del(k)
		}
	}
}

func (v *validator) normalizeValuesrules(field interface{}, mapping *omap, rules interface{}) {
	sub := getItem(mapping, field).(*omap)
	schema := newOmap()
	for _, k := range sub.Keys() {
		schema.Set(k, rules)
	}
	c := v.child([]interface{}{field}, []interface{}{field, "valuesrules"}, schema, nil)
	mapping.Set(field, c.normalized(sub))
	if len(c.errs) > 0 {
		v.dropNodes(c.errs, nil, []int{2})
		v.errBulk(c.errs)
	}
}

func (v *validator) normalizePerSchema(field interface{}, mapping, schema *omap) {
	var rules interface{} = schema.GetOr(field, newOmap())
	if !truthy(rules) && isMapping(v.cfg.allowUnknown) {
		rules = v.cfg.allowUnknown
	}
	sub := getAttr(rules, "schema", newOmap())
	allow := getAttr(rules, "allow_unknown", v.cfg.allowUnknown)
	purge := getAttr(rules, "purge_unknown", v.cfg.purgeUnknown)
	require := getAttr(rules, "require_all", v.cfg.requireAll)
	c := v.child([]interface{}{field}, []interface{}{field, "schema"}, sub, func(cfg *config) {
		cfg.allowUnknown, cfg.purgeUnknown, cfg.requireAll = allow, purge, require
	})
	result := c.normalized(getItem(mapping, field))
	mapping.Set(field, result.Copy())
	if len(c.errs) > 0 {
		v.errBulk(c.errs)
	}
}

// normalizeSequence is __normalize_sequence_per_schema (rule "schema":
// every item gets rules) and __normalize_sequence_per_items (rule "items":
// item i gets rules[i]).
func (v *validator) normalizeSequence(field interface{}, mapping *omap, rules interface{}, rule string) {
	values := iter(getItem(mapping, field))
	schema, document := newOmap(), newOmap()
	var ruleList []interface{}
	if rule == "items" {
		ruleList = iter(rules)
	}
	for i, val := range values {
		if rule == "items" {
			schema.Set(i, ruleList[i])
		} else {
			schema.Set(i, rules)
		}
		document.Set(i, val)
	}
	c := v.child([]interface{}{field}, []interface{}{field, rule}, schema, nil)
	result := c.normalized(document)
	newVal := result.Values()
	if _, ok := getItem(mapping, field).(tuple); ok {
		mapping.Set(field, tuple(newVal))
	} else {
		mapping.Set(field, newVal)
	}
	if len(c.errs) > 0 {
		v.dropNodes(c.errs, nil, []int{2})
		v.errBulk(c.errs)
	}
}

// Validation

// validate is validate(document, update=update, normalize=normalize) on
// a validator that has its schema.
func (v *validator) validate(document interface{}, update, normalize bool) bool {
	v.update = update
	v.unrequired = nil
	v.initProcessing(document)
	if normalize {
		v.normalizeMapping(v.document, v.schema)
	}
	schema, ok := v.schema.(*omap)
	if !ok {
		raise("AttributeError", "'%s' object has no attribute 'get'", typeName(v.schema))
	}
	for _, f := range v.document.Keys() {
		defs, ok := schema.Get(f)
		if ok && defs != nil {
			v.validateDefinitions(defs, f)
		} else {
			v.validateUnknown(f)
		}
	}
	if !v.update {
		v.validateRequired()
	}
	return len(v.errs) == 0
}

var (
	priorityValidations = []string{"nullable", "readonly", "type", "empty"}
	normalizationRules  = []string{"coerce", "default", "default_setter", "purge_unknown", "rename", "rename_handler"}
	unqueuedRules       = []string{"allow_unknown", "require_all", "meta", "required"}
)

func (v *validator) validateDefinitions(defsArg, field interface{}) {
	defs := resolveRulesSet(defsArg)
	if defs == nil {
		raise("TypeError", "argument of type 'NoneType' is not iterable")
	}
	value := getItem(v.document, field)
	var queue []string
	for _, r := range priorityValidations {
		if defs.Has(r) || r == "nullable" {
			queue = append(queue, r)
		}
	}
	for _, k := range defs.keys {
		r, ok := k.(string)
		if !ok {
			// A rule's handler name is built with rule.replace(...).
			raise("AttributeError", "'%s' object has no attribute 'replace'", typeName(k))
		}
		if slices.Contains(queue, r) || slices.Contains(normalizationRules, r) || slices.Contains(unqueuedRules, r) {
			continue
		}
		queue = append(queue, r)
	}
	v.remaining = queue
	for len(v.remaining) > 0 {
		rule := v.remaining[0]
		v.remaining = v.remaining[1:]
		stop := false
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(schemaRuleTypeError); !ok {
						panic(r)
					}
					stop = true
				}
			}()
			constraint := defs.GetOr(rule, nil)
			stop = v.runRule(rule, constraint, field, value)
		}()
		if stop {
			break
		}
	}
	v.remaining = nil
}

// runRule runs the validation rule's handler; true stops the field's
// remaining rules (only dependencies returns it).
func (v *validator) runRule(rule string, constraint, field, value interface{}) bool {
	switch strings.ReplaceAll(rule, " ", "_") {
	case "allowed":
		v.ruleAllowed(constraint, field, value)
	case "check_with":
		v.ruleCheckWith(constraint, field, value)
	case "contains":
		v.ruleContains(constraint, field, value)
	case "dependencies":
		return v.ruleDependencies(constraint, field, value)
	case "empty":
		v.ruleEmpty(constraint, field, value)
	case "excludes":
		v.ruleExcludes(constraint, field, value)
	case "forbidden":
		v.ruleForbidden(constraint, field, value)
	case "items":
		v.ruleItems(constraint, field, value)
	case "anyof", "allof", "noneof", "oneof":
		v.ruleLogical(rule, constraint, field, value)
	case "max":
		if r, ok := gt(value, constraint); ok && r {
			v.err(field, errMaxValue)
		}
	case "min":
		if r, ok := lt(value, constraint); ok && r {
			v.err(field, errMinValue)
		}
	case "maxlength":
		if isIterable(value) && compareLen(pyLen(value), constraint, gt) {
			v.err(field, errMaxLength, pyLen(value))
		}
	case "minlength":
		if isIterable(value) && compareLen(pyLen(value), constraint, lt) {
			v.err(field, errMinLength, pyLen(value))
		}
	case "nullable":
		v.ruleNullable(constraint, field, value)
	case "keysrules":
		v.ruleKeysrules(constraint, field, value)
	case "readonly":
		v.ruleReadonly(constraint, field, value)
	case "regex":
		v.ruleRegex(constraint, field, value)
	case "schema":
		v.ruleSchema(constraint, field, value)
	case "type":
		v.ruleType(constraint, field, value)
	case "valuesrules":
		v.ruleValuesrules(constraint, field, value)
	case "logical":
		if v.cfg.meta != nil {
			v.metaLogical(constraint, field, value)
			return false
		}
		fallthrough
	default:
		raise("RuntimeError", "There's no handler for '%s' in the 'validate' domain.", rule)
	}
	return false
}

// compareLen is len(value) > constraint (or <), raising TypeError where
// Python does.
func compareLen(n int, constraint interface{}, op func(a, b interface{}) (bool, bool)) bool {
	r, ok := op(n, constraint)
	if !ok {
		raise("TypeError", "'>' not supported between instances of 'int' and '%s'", typeName(constraint))
	}
	return r
}

func (v *validator) ruleAllowed(allowed, field, value interface{}) {
	if isIterable(value) && !isStr(value) {
		var unallowed tuple
		for _, x := range iter(value) {
			if !in(x, allowed) {
				unallowed = append(unallowed, x)
			}
		}
		if len(unallowed) > 0 {
			v.err(field, errUnallowedValues, unallowed)
		}
	} else if !in(value, allowed) {
		v.err(field, errUnallowedValue, value)
	}
}

func (v *validator) ruleCheckWith(checks, field, value interface{}) {
	switch c := checks.(type) {
	case string:
		if v.cfg.meta != nil {
			v.metaCheckWith(c, field, value)
			return
		}
		raise("RuntimeError", "There's no handler for '%s' in the 'validator' domain.", c)
	case []interface{}, tuple, *omap, pyset:
		for _, item := range iter(c) {
			v.ruleCheckWith(item, field, value)
		}
	default:
		raise("TypeError", "'%s' object is not callable", typeName(checks))
	}
}

func (v *validator) ruleContains(expected, field, value interface{}) {
	if !isIterable(value) {
		return
	}
	var exp pyset
	if !isIterable(expected) || isStr(expected) {
		exp = newSet([]interface{}{expected})
	} else {
		exp = newSet(iter(expected))
	}
	have := newSet(iter(value))
	var missing pyset
	for _, e := range exp {
		if !contains(have, e) {
			missing = append(missing, e)
		}
	}
	if len(missing) > 0 {
		v.err(field, errMissingMembers, missing)
	}
}

func (v *validator) ruleDependencies(deps, field, value interface{}) bool {
	if isStr(deps) || !isIterable(deps) {
		deps = tuple{deps}
	}
	switch d := deps.(type) {
	case string, []interface{}, tuple:
		for _, dep := range iter(d) {
			if _, _, found := v.lookupField(dep); !found {
				v.err(field, errDependencies, dep)
			}
		}
	case *omap:
		counter := 0
		info := newOmap()
		for _, name := range d.Keys() {
			vals := getItem(d, name)
			if !isSequence(vals) || isStr(vals) {
				vals = []interface{}{vals}
			}
			_, wanted, _ := v.lookupField(name)
			if in(wanted, vals) {
				counter++
			} else {
				info.Set(name, wanted)
			}
		}
		if counter != d.Len() {
			v.err(field, errDependenciesVal, info)
		}
	}
	return v.tree.fetchNode(v.schemaPath.add(field, "dependencies")) != nil
}

func (v *validator) ruleEmpty(empty, field, value interface{}) {
	if isIterable(value) && pyLen(value) == 0 {
		v.dropRemaining("allowed", "forbidden", "items", "minlength", "maxlength", "regex", "check_with")
		if !truthy(empty) {
			v.err(field, errEmptyNotAllowed)
		}
	}
}

func (v *validator) ruleExcludes(excluded, field, value interface{}) {
	if isHashable(excluded) {
		excluded = []interface{}{excluded}
	}
	items := iter(excluded)
	schema := v.schema.(*omap)
	required := func() bool {
		return truthy(getAttr(getItem(schema, field), "required", v.cfg.requireAll))
	}
	if required() {
		v.addUnrequired(field)
	}
	for _, ex := range items {
		if in(ex, schema) && required() {
			v.addUnrequired(ex)
		}
	}
	present := false
	for _, ex := range items {
		if in(ex, v.document) {
			present = true
			break
		}
	}
	if present {
		parts := make([]string, len(items))
		for i, ex := range items {
			parts[i] = "'" + str(ex) + "'"
		}
		v.err(field, errExcludesField, strings.Join(parts, ", "))
	}
}

func (v *validator) addUnrequired(f interface{}) {
	canon(f)
	if !contains(v.unrequired, f) {
		v.unrequired = append(v.unrequired, f)
	}
}

func (v *validator) ruleForbidden(forbidden, field, value interface{}) {
	if isSequence(value) && !isStr(value) {
		a, b := newSet(iter(value)), newSet(iter(forbidden))
		// set.__and__ iterates the smaller set (the argument when they
		// are the same size), so the items come from it.
		small, large := b, a
		if len(a) < len(b) {
			small, large = a, b
		}
		var common []interface{}
		for _, e := range small {
			if contains(large, e) {
				common = append(common, e)
			}
		}
		if len(common) > 0 {
			v.err(field, errForbiddenValues, common)
		}
	} else if in(value, forbidden) {
		v.err(field, errForbiddenValue, value)
	}
}

func (v *validator) ruleItems(items, field, values interface{}) {
	if pyLen(items) != pyLen(values) {
		v.err(field, errItemsLength, pyLen(items), pyLen(values))
		return
	}
	schema, document := newOmap(), newOmap()
	for i, def := range iter(items) {
		schema.Set(i, def)
	}
	for i, val := range iter(values) {
		document.Set(i, val)
	}
	c := v.child([]interface{}{field}, []interface{}{field, "items"}, schema, nil)
	if !c.validate(document, v.update, false) {
		v.err(field, errBadItems, c.errs)
	}
}

// logical is __validate_logical: the number of definitions that validate,
// and the errors of those that don't.
func (v *validator) logical(op string, defs, field interface{}) (int, []*verr) {
	valid := 0
	var errs []*verr
	parentRules := getItem(v.schema.(*omap), field)
	for i, def := range iter(defs) {
		d, ok := def.(*omap)
		if !ok {
			raise("AttributeError", "'%s' object has no attribute 'copy'", typeName(def))
		}
		rules := d.Copy()
		for _, r := range []string{"allow_unknown", "type"} {
			if !rules.Has(r) && in(r, parentRules) {
				rules.Set(r, getItem(parentRules.(*omap), r))
			}
		}
		if !rules.Has("allow_unknown") {
			rules.Set("allow_unknown", v.cfg.allowUnknown)
		}
		schema := omapOf(field, rules)
		c := v.child(nil, []interface{}{field, op, i}, schema, func(cfg *config) { cfg.allowUnknown = true })
		if c.validate(v.document, v.update, false) {
			valid++
		} else {
			v.dropNodes(c.errs, nil, []int{3})
			errs = append(errs, c.errs...)
		}
	}
	return valid, errs
}

func (v *validator) ruleLogical(op string, defs, field, value interface{}) {
	valid, errs := v.logical(op, defs, field)
	n := pyLen(defs)
	switch op {
	case "anyof":
		if valid < 1 {
			v.err(field, errAnyof, errs, valid, n)
		}
	case "allof":
		if valid < n {
			v.err(field, errAllof, errs, valid, n)
		}
	case "noneof":
		if valid > 0 {
			v.err(field, errNoneof, errs, valid, n)
		}
	case "oneof":
		if valid != 1 {
			v.err(field, errOneof, errs, valid, n)
		}
	}
}

func (v *validator) ruleNullable(nullable, field, value interface{}) {
	if value != nil {
		return
	}
	if !truthy(nullable) {
		v.err(field, errNotNullable)
	}
	v.dropRemaining("allof", "allowed", "anyof", "empty", "forbidden", "items", "keysrules", "min", "max",
		"minlength", "maxlength", "noneof", "oneof", "regex", "schema", "type", "valuesrules")
}

func (v *validator) ruleKeysrules(rules, field, value interface{}) {
	m, ok := value.(*omap)
	if !ok {
		return
	}
	schema, document := newOmap(), newOmap()
	for _, k := range m.Keys() {
		schema.Set(k, rules)
		document.Set(k, k)
	}
	c := v.child([]interface{}{field}, []interface{}{field, "keysrules"}, schema, nil)
	if !c.validate(document, false, false) {
		v.dropNodes(c.errs, nil, []int{2, 4})
		v.err(field, errKeysrules, c.errs)
	}
}

func (v *validator) ruleReadonly(readonly, field, value interface{}) {
	if !truthy(readonly) {
		return
	}
	if !v.cfg.isNormalized {
		v.err(field, errReadonlyField)
	}
	hasErr := hasCode(v.tree.fetchErrors(v.docPath.add(field)), errReadonlyField)
	if v.cfg.isNormalized && hasErr {
		v.dropRemaining()
	}
}

func (v *validator) ruleRegex(pattern, field, value interface{}) {
	s, ok := value.(string)
	if !ok {
		return
	}
	p, ok := pattern.(string)
	if !ok {
		raise("AttributeError", "'%s' object has no attribute 'endswith'", typeName(pattern))
	}
	re := compileMatch(p)
	if !re.Search(s) {
		v.err(field, errRegexMismatch)
	}
}

// compileMatch compiles pattern for re.match (anchored at the start), with
// the "$" Cerberus appends when the pattern doesn't end with one.
func compileMatch(pattern string) *pyre.Regexp {
	if !strings.HasSuffix(pattern, "$") {
		pattern += "$"
	}
	// Global flags (?i) must stay at the start.
	flags := ""
	for strings.HasPrefix(pattern[len(flags):], "(?") {
		rest := pattern[len(flags)+2:]
		j := 0
		for j < len(rest) && strings.ContainsRune("aiLmsux", rune(rest[j])) {
			j++
		}
		if j == 0 || j >= len(rest) || rest[j] != ')' {
			break
		}
		flags = pattern[:len(flags)+2+j+1]
	}
	end := ")"
	if strings.Contains(flags, "x") {
		// A verbose pattern's trailing comment ends at a newline.
		end = "\n)"
	}
	re, err := pyre.CachedMatchOnly(flags + `\A(?:` + pattern[len(flags):] + end)
	if err != nil {
		raise("re.error", "%s", err.Error())
	}
	return re
}

func (v *validator) ruleSchema(schema, field, value interface{}) {
	if schema == nil {
		return
	}
	switch {
	case isSequence(value) && !isStr(value):
		s := newOmap()
		items := iter(value)
		document := newOmap()
		for i, item := range items {
			s.Set(i, schema)
			document.Set(i, item)
		}
		allow := v.cfg.allowUnknown
		c := v.child([]interface{}{field}, []interface{}{field, "schema"}, s, func(cfg *config) { cfg.allowUnknown = allow })
		c.validate(document, v.update, false)
		if len(c.errs) > 0 {
			v.dropNodes(c.errs, nil, []int{2})
			v.err(field, errSequenceSchema, c.errs)
		}
	case isMapping(value):
		var sub interface{}
		if s := resolveSchema(schema); s != nil {
			sub = s
		}
		fieldRules := resolveRulesSet(getItem(v.schema.(*omap), field))
		if fieldRules == nil {
			raise("AttributeError", "'NoneType' object has no attribute 'get'")
		}
		allow := fieldRules.GetOr("allow_unknown", v.cfg.allowUnknown)
		require := fieldRules.GetOr("require_all", v.cfg.requireAll)
		c := v.child([]interface{}{field}, []interface{}{field, "schema"}, sub, func(cfg *config) {
			cfg.allowUnknown, cfg.requireAll = allow, require
		})
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(schemaRuleTypeError); ok {
						v.err(field, errBadTypeSchema)
					}
					panic(r)
				}
			}()
			if !c.validate(value, v.update, false) {
				v.err(field, errMappingSchema, c.errs)
			}
		}()
	}
}

func (v *validator) ruleType(dataType, field, value interface{}) {
	if !truthy(dataType) {
		return
	}
	types := []interface{}{dataType}
	if !isStr(dataType) {
		types = iter(dataType)
	}
	for _, t := range types {
		name, ok := t.(string)
		if !ok {
			canon(t)
			raise("AttributeError", "'%s' object has no attribute 'replace'", typeName(t))
		}
		matched, known := v.typeMatches(name, value)
		if !known {
			raise("RuntimeError", "There's no handler for '%s' in the 'validate_type' domain.", name)
		}
		if matched {
			return
		}
	}
	v.err(field, errBadType)
	v.dropRemaining()
}

// typeMatches is Validator.types_mapping (SchemaValidator's has callable
// and hashable too). gottp values hold no bytes, dates or sets.
func (v *validator) typeMatches(name string, value interface{}) (matched, known bool) {
	switch name {
	case "binary", "date", "datetime", "set":
		return false, true
	case "boolean":
		return isBool(value), true
	case "container":
		return isIterable(value) && !isStr(value), true
	case "dict":
		return isMapping(value), true
	case "float":
		return isFloat(value) || isInt(value), true
	case "integer":
		return isInt(value), true
	case "list":
		return isSequence(value) && !isStr(value), true
	case "number":
		return (isInt(value) || isFloat(value)) && !isBool(value), true
	case "string":
		return isStr(value), true
	}
	if v.cfg.meta != nil {
		switch name {
		case "callable":
			return false, true
		case "hashable":
			return isHashable(value), true
		}
	}
	return false, false
}

func (v *validator) ruleValuesrules(rules, field, value interface{}) {
	m, ok := value.(*omap)
	if !ok {
		return
	}
	schema := newOmap()
	for _, k := range m.Keys() {
		schema.Set(k, rules)
	}
	c := v.child([]interface{}{field}, []interface{}{field, "valuesrules"}, schema, nil)
	c.validate(m, v.update, false)
	if len(c.errs) > 0 {
		v.dropNodes(c.errs, nil, []int{2})
		v.err(field, errValuesrules, c.errs)
	}
}

func (v *validator) validateUnknown(field interface{}) {
	if !truthy(v.cfg.allowUnknown) {
		v.err(field, errUnknownField)
		return
	}
	value := getItem(v.document, field)
	switch v.cfg.allowUnknown.(type) {
	case *omap, string:
		c := "__allow_unknown__"
		if v.cfg.isChild {
			c = "allow_unknown"
		}
		ch := v.child(nil, []interface{}{c}, omapOf(field, v.cfg.allowUnknown), nil)
		if !ch.validate(omapOf(field, value), false, false) {
			v.errBulk(ch.errs)
		}
	}
}

func (v *validator) validateRequired() {
	schema := v.schema.(*omap)
	var required []interface{}
	for _, f := range schema.Keys() {
		def, _ := schema.Get(f)
		rs := resolveRulesSet(def)
		if rs == nil {
			if v.cfg.isChild && v.schemaPath.len() == 0 {
				raise("IndexError", "tuple index out of range")
			}
			if v.cfg.isChild && eq(v.schemaPath.elems[v.schemaPath.len()-1], "schema") {
				panic(schemaRuleTypeError{})
			}
			raise("AttributeError", "'%s' object has no attribute 'get'", typeName(def))
		}
		if r, ok := rs.GetOr("required", v.cfg.requireAll).(bool); ok && r {
			required = append(required, f)
		}
	}
	for _, f := range required {
		if !contains(v.unrequired, f) && !v.document.Has(f) {
			v.err(f, errRequiredField)
		}
	}
	if len(v.unrequired) > 0 {
		present := func(f interface{}) bool {
			val, ok := v.document.Get(f)
			return ok && val != nil
		}
		disjoint := true
		for _, f := range v.unrequired {
			if present(f) {
				disjoint = false
			}
		}
		if disjoint {
			for _, f := range v.unrequired {
				v.err(f, errRequiredField)
			}
		}
	}
}
