// Package cerberus ports the Cerberus validation library (1.3.8, the
// version Python TTP 0.10.1's "full" extra installs) as Python TTP uses
// it: one Validator, with allow_unknown set, validating a document against
// a schema from the template's variables (ttp/group/validate_cerberus.py,
// ttp/output/validate_cerberus.py).
//
// The verdict and Validator.errors (the BasicErrorHandler's dict of lists
// of messages) are Cerberus's; testdata/golden.json records them for
// random schemas and documents (gen_golden.py), and the fuzz test checks
// more against a live Cerberus when GOTTP_PYTHON names a Python that has
// it. Every rule of Cerberus's own Validator is ported. What can't be:
// a rule whose value is a Python callable (coerce, check_with,
// default_setter, rename_handler, a custom type), which gottp's <vars>
// can't hold, and the custom Validator classes and registries TTP never
// uses. A rule naming a method by a string fails the schema check, as in
// Cerberus, whose own Validator has no such methods.
//
// Values gottp passes in are its results' and variables' values. A Go map
// keeps no order (Python keeps insertion order): a schema's dicts take the
// written order of the <vars> tag they come from (Prepare's order), and
// any other map's keys are sorted. Prepare fails for a schema whose result
// could depend on an order gottp doesn't have. In the errors, an int key (an item of a list) is its digits, as
// in Python TTP's JSON results.
package cerberus

import (
	"fmt"
	"math/big"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/pyjson"
)

// Result is a validation's outcome.
type Result struct {
	// Valid is validate()'s result.
	Valid bool
	// Errors is Validator.errors: field -> list of messages, the last of
	// which may be a dict of the field's own errors.
	Errors map[string]interface{}
}

// Validate is Python TTP's
//
//	validator_engine.allow_unknown = allow_unknown
//	ret = validator_engine.validate(document=document, schema=schema)
//
// on a fresh Validator. An error is the Python exception Cerberus raises
// (SchemaError for a schema it rejects, DocumentError for a document that
// isn't a dict).
func Validate(document, schema, allowUnknown interface{}) (Result, error) {
	s, err := Prepare(schema, allowUnknown, nil)
	if err != nil {
		return Result{}, err
	}
	return s.Validate(document)
}

// checkedAllowUnknown is Validator.allow_unknown = value: a value that
// isn't a bool is checked as the rules of a field named allow_unknown
// (DefinitionSchema(self, {'allow_unknown': value})), which expands it in
// place, so the validator gets the expanded rules.
func checkedAllowUnknown(allowUnknown interface{}) (interface{}, *PyError) {
	au := fromGo(allowUnknown)
	if _, ok := au.(bool); ok {
		return au, nil
	}
	s, perr := checkedSchema(omapOf("allow_unknown", au))
	if perr != nil {
		return nil, perr
	}
	return getItem(s, "allow_unknown"), nil
}

func toPyError(r interface{}) *PyError {
	switch x := r.(type) {
	case *PyError:
		return x
	case schemaRuleTypeError:
		return &PyError{Type: "_SchemaRuleTypeError", Msg: ""}
	case abort:
		return &PyError{Type: "_Abort", Msg: ""}
	}
	return &PyError{Type: "InternalError", Msg: fmt.Sprint(r)}
}

// The signatures of Python TTP's functions that run Cerberus, after data:
// the group functions validate and cerberus (cerberus_validate in
// ttp/group/validate_cerberus.py) and the output function validate
// (ttp/output/validate_cerberus.py).
var (
	GroupValidateSignature = call.Signature{
		Params:   []string{"schema", "result", "info", "errors", "allow_unknown"},
		Defaults: []interface{}{"valid", "", "", true},
	}
	GroupCerberusSignature = call.Signature{
		Params:   []string{"schema", "log_errors", "allow_unknown", "add_errors"},
		Defaults: []interface{}{false, true, false},
	}
	OutputValidateSignature = GroupValidateSignature
)

// ResultKey is the key gottp's results give v, a value Python TTP makes a
// dict key of (validate's result= and errors=): the key json.dumps writes
// for it, as TTP's JSON results have it. A string is itself, True is
// "true", None "null", 2.5 "2.5". A list or dict is Python's TypeError.
func ResultKey(v interface{}) (string, error) {
	switch x := fromGo(v).(type) {
	case string:
		return x, nil
	case bool:
		if x {
			return "true", nil
		}
		return "false", nil
	case nil:
		return "null", nil
	case float64:
		return pyjson.FloatRepr(x), nil
	case int, *big.Int:
		return fmt.Sprint(x), nil
	case []interface{}, *omap, pyset:
		return "", &PyError{Type: "TypeError", Msg: "unhashable type: '" + typeName(x) + "'"}
	}
	return fmt.Sprint(v), nil
}
