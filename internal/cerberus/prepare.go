package cerberus

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/pyre"
	"github.com/roc-ops/gottp/internal/variable"
)

// Schema is a schema Prepare checked, ready to validate documents with:
// what Python TTP's validator holds after its first validate() call (the
// schema, expanded and checked, and allow_unknown).
type Schema struct {
	schema       *omap
	allowUnknown interface{}
}

// Prepare checks schema and allowUnknown as Validate does, once, for
// validating many documents. order is the written order of the schema's
// dicts (variable.KeyOrder, with paths from the schema), or nil when it
// isn't known: a dict's keys are then sorted.
//
// Besides Cerberus's own exceptions, Prepare fails, with an *OrderError,
// for a schema whose verdict or errors could depend on a dict order gottp
// doesn't have: a field whose rules order isn't known (order has no entry
// for it) and that has a rule that can stop the field's other rules
// (dependencies, schema, items, keysrules, valuesrules or a logical rule
// such as anyof) along with another such queued rule: Cerberus runs a
// field's rules in their written order. (A rename chain or collision
// depends on a record's field order; Validate checks each record for
// one, see RenameOrderError.)
//
// It fails, with a *RegexError, for a regex rule whose pattern gottp can't
// compile: one Python rejects (Cerberus raises re.error when a string
// reaches the rule) or one with a construct gottp's regex engine can't
// express (a lookaround, a backreference, a possessive quantifier).
func Prepare(schema, allowUnknown interface{}, order variable.KeyOrder) (s *Schema, err error) {
	defer func() {
		if r := recover(); r != nil {
			s, err = nil, toPyError(r)
		}
	}()
	au, perr := checkedAllowUnknown(allowUnknown)
	if perr != nil {
		return nil, perr
	}
	// allow_unknown's rules come from a call argument, whose dicts keep no
	// order in gottp.
	ac := &converter{track: true, unknown: map[*omap]bool{}}
	if err := checkOrder(omapOf("allow_unknown", ac.conv(allowUnknown, nil)), ac.unknown); err != nil {
		var oe *OrderError
		if errors.As(err, &oe) {
			oe.AllowUnknown = true
		}
		return nil, err
	}
	c := &converter{order: order, track: true, unknown: map[*omap]bool{}}
	raw := c.conv(schema, nil)
	// The schema as written (DefinitionSchema expands it in place); a
	// SchemaError comes first, as Python TTP raises it.
	orderErr := checkOrder(raw, c.unknown)
	checked, perr := checkedSchema(raw)
	if perr != nil {
		return nil, perr
	}
	if orderErr != nil {
		return nil, orderErr
	}
	if err := checkRegexes(checked, 0); err != nil {
		return nil, err
	}
	return &Schema{schema: checked, allowUnknown: au}, nil
}

// Validate validates document against the prepared schema, as Validate
// does.
func (s *Schema) Validate(document interface{}) (res Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			if re, ok := r.(*RenameOrderError); ok {
				err = re
				return
			}
			err = toPyError(r)
		}
	}()
	v := newValidator(config{allowUnknown: s.allowUnknown}, s.schema)
	res.Valid = v.validate(fromGo(document), false, true)
	res.Errors = toGo(formatErrors(v.errs, false)).(map[string]interface{})
	return res, nil
}

// OrderError is a schema whose result could depend on the order of a
// field's rules, which gottp doesn't have (see Prepare).
type OrderError struct {
	// Rules are the field's queued rules, sorted, and Rule the one that
	// can stop the others.
	Rules []string
	Rule  string
	// AllowUnknown is set when the rules are an allow_unknown argument's.
	AllowUnknown bool
	// Why says why the order isn't known, and Fix what to do about it,
	// replacing the default reason (a dict passed to Parse, or an
	// allow_unknown argument) and fix.
	Why, Fix string
}

func (e *OrderError) Error() string {
	why, fix := e.Why, e.Fix
	if why == "" {
		why = "which gottp doesn't know for this schema (a dict passed to Parse, or an allow_unknown argument, keeps no order)"
		fix = "put the schema in a <vars> tag"
	}
	msg := fmt.Sprintf("the rules %s run in the order they were written, %s: the %s rule can stop the others, so the result could differ from Python TTP's", strings.Join(e.Rules, ", "), why, e.Rule)
	if fix != "" {
		msg += "; " + fix
	}
	return msg
}

// RenameOrderError is a record whose renamed fields depend on the order of
// its fields, which gottp's records don't keep (Cerberus renames a
// document's fields in the document's order): it has two fields the
// schema renames to the same name, or a field renamed to another of its
// fields that is renamed too. Validate fails with it.
type RenameOrderError struct {
	// Fields are the two fields, and Targets the names the schema renames
	// them to.
	Fields  [2]interface{}
	Targets [2]interface{}
	// Record is the dict that has them, and Path its path in the
	// validated document (empty for the document itself).
	Record interface{}
	Path   []interface{}
}

func (e *RenameOrderError) Error() string {
	where := "the record " + repr(e.Record)
	if len(e.Path) > 0 {
		where = fmt.Sprintf("the record's dict at %s, %s,", repr(e.Path), repr(e.Record))
	}
	a, b := repr(e.Fields[0]), repr(e.Fields[1])
	if eq(e.Targets[0], e.Targets[1]) {
		t := repr(e.Targets[0])
		return fmt.Sprintf("%s has both %s and %s, which the Cerberus schema renames to %s: Cerberus renames a record's fields in the record's field order, so which value %s gets depends on that order, which gottp's records don't keep", where, a, b, t, t)
	}
	return fmt.Sprintf("%s has both %s and %s, and the Cerberus schema renames %s to %s and %s to %s: Cerberus renames a record's fields in the record's field order, so the result depends on that order, which gottp's records don't keep", where, a, b, a, b, b, repr(e.Targets[1]))
}

// RegexError is a regex rule gottp can't compile (see Prepare).
type RegexError struct {
	Pattern string
	Err     error
}

func (e *RegexError) Error() string {
	var pe *pyre.Error
	if errors.As(e.Err, &pe) && pe.Unsupported {
		return fmt.Sprintf("the regex rule %s: %v (a Cerberus regex is a Python regex, which gottp runs with Go's RE2 engine)", repr(e.Pattern), e.Err)
	}
	return fmt.Sprintf("the regex rule %s is not a valid Python regex: %v (Python TTP raises re.error when a string value reaches the rule)", repr(e.Pattern), e.Err)
}

func (e *RegexError) Unwrap() error { return e.Err }

// stopRules are the rules that can end a field's remaining rules: a
// failing dependencies rule does, and so does a rule that validates with
// a child validator, when a subschema's rules aren't a dict
// (_SchemaRuleTypeError).
var stopRules = []string{"dependencies", "schema", "items", "keysrules", "valuesrules", "allof", "anyof", "noneof", "oneof"}

// isRuleName reports whether k names one of the Validator's rules, or a
// logical shortcut (anyof_type).
func isRuleName(k interface{}) bool {
	s, ok := k.(string)
	if !ok {
		return false
	}
	if slices.Contains(ruleNames, s) {
		return true
	}
	for _, op := range []string{"allof_", "anyof_", "noneof_", "oneof_"} {
		if rest, ok := strings.CutPrefix(s, op); ok && slices.Contains(ruleNames, rest) {
			return true
		}
	}
	return false
}

// ruleNames are the rules Cerberus's Validator has (with the deprecated
// names DefinitionSchema renames).
var ruleNames = []string{
	"allow_unknown", "allowed", "allof", "anyof", "check_with", "coerce", "contains", "default", "default_setter",
	"dependencies", "empty", "excludes", "forbidden", "items", "keysrules", "max", "maxlength", "meta", "min",
	"minlength", "noneof", "nullable", "oneof", "purge_unknown", "readonly", "regex", "rename", "rename_handler",
	"require_all", "required", "schema", "type", "valuesrules", "validator", "keyschema", "valueschema",
}

// checkOrder walks the schema for what Prepare's OrderError reports.
func checkOrder(v interface{}, unknown map[*omap]bool) error {
	return walkOrder(v, unknown, 0)
}

func walkOrder(v interface{}, unknown map[*omap]bool, depth int) error {
	if depth > 200 {
		return nil
	}
	switch x := v.(type) {
	case *omap:
		if unknown[x] {
			if err := checkRulesOrder(x); err != nil {
				return err
			}
		}
		for _, k := range x.keys {
			val, _ := x.Get(k)
			if err := walkOrder(val, unknown, depth+1); err != nil {
				return err
			}
		}
	case []interface{}:
		for _, e := range x {
			if err := walkOrder(e, unknown, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkRulesOrder reports a rules set (a dict of rule names) whose order
// isn't known and matters: a rule that can stop the others along with
// another queued rule.
func checkRulesOrder(m *omap) error {
	var queued []string
	for _, k := range m.keys {
		if !isRuleName(k) {
			return nil
		}
		r := k.(string)
		if slices.Contains(priorityValidations, r) || slices.Contains(normalizationRules, r) || slices.Contains(unqueuedRules, r) {
			continue
		}
		queued = append(queued, r)
	}
	if len(queued) < 2 {
		return nil
	}
	for _, r := range queued {
		base := r
		if i := strings.Index(r, "of_"); i > 0 {
			base = r[:i+2]
		}
		if slices.Contains(stopRules, base) {
			sort.Strings(queued)
			return &OrderError{Rules: queued, Rule: r}
		}
	}
	return nil
}

// checkRegexes compiles each regex rule's pattern in the expanded schema
// v, as the regex rule compiles it.
func checkRegexes(v interface{}, depth int) (err error) {
	if depth > 200 {
		return nil
	}
	switch x := v.(type) {
	case *omap:
		for _, k := range x.keys {
			val, _ := x.Get(k)
			if p, ok := val.(string); ok && k == "regex" {
				if err := compileRegexRule(p); err != nil {
					return err
				}
				continue
			}
			if err := checkRegexes(val, depth+1); err != nil {
				return err
			}
		}
	case []interface{}:
		for _, e := range x {
			if err := checkRegexes(e, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// compileRegexRule compiles pattern as ruleRegex does, and reports the
// error for the pattern as written.
func compileRegexRule(pattern string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if _, e := pyre.CompileMatchOnly(pattern); e != nil {
				err = &RegexError{Pattern: pattern, Err: e}
				return
			}
			err = &RegexError{Pattern: pattern, Err: toPyError(r)}
		}
	}()
	compileMatch(pattern)
	return nil
}
