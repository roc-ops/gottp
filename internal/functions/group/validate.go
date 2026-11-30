package group

import (
	"errors"
	"fmt"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/cerberus"
	"github.com/roc-ops/gottp/internal/pymethod"
)

// The group functions validate and cerberus port Python TTP 0.10.1's
// ttp/group/validate_cerberus.py, which validate a record with Cerberus
// (package cerberus) against the schema in the template variable the
// schema argument names. A schema argument that names no variable, or one
// whose value is empty, leaves the record as it is (TTP logs an error). A
// schema Cerberus rejects fails the parse, as Cerberus's SchemaError fails
// TTP's (the compiler fails first, for a schema in the template's <vars>).
// Validation changes nothing but the fields these functions add: Cerberus
// validates a copy of the record.

// boundArgs returns the call's arguments bound to sig: those the pipeline
// bound (Internal.Args), or, for a direct call, args read as the call's
// text and bound the same way.
func boundArgs(name string, kwargs map[string]interface{}, args []string, sig call.Signature) (map[string]interface{}, error) {
	if pyArgs := internalOf(kwargs).Args; len(pyArgs) == len(sig.Params) {
		out := make(map[string]interface{}, len(sig.Params))
		for i, p := range sig.Params {
			out[p] = pyArgs[i]
		}
		return out, nil
	}
	c, err := call.Parse(name + "(" + strings.Join(args, ", ") + ")")
	if err != nil {
		return nil, err
	}
	bound, _, err := sig.Bind(name, c.Args, c.Kwargs)
	if err != nil {
		return nil, fmt.Errorf("TypeError: %w", err)
	}
	return bound, nil
}

// schemaVar is TTP's _ttp_["vars"].get(schema, None): the template
// variable the schema argument names. ok is false when there is none or
// its value is empty (Python's `if not schema_data`), where TTP logs an
// error and keeps the record unchanged.
func schemaVar(kwargs map[string]interface{}, schema interface{}) (interface{}, bool, error) {
	name, isStr := schema.(string)
	if !isStr {
		switch schema.(type) {
		case []interface{}, map[string]interface{}:
			return nil, false, fmt.Errorf("TypeError: unhashable type: '%s'", pymethod.TypeName(schema))
		}
		return nil, false, nil
	}
	v, found := lookupVar(kwargs, name)
	if !found || !pyTruthy(v) {
		return nil, false, nil
	}
	return v, true, nil
}

// prepared returns the schema in the variable the schema argument names,
// checked: once per parse through the runtime, or on each direct call.
func prepared(kwargs map[string]interface{}, name, schema, allowUnknown interface{}) (*cerberus.Schema, error) {
	if f := internalOf(kwargs).CerberusSchema; f != nil {
		return f(name.(string), schema, allowUnknown)
	}
	return cerberus.Prepare(schema, allowUnknown, nil)
}

// pyTruthy is Python's bool(v) for a template variable's value.
func pyTruthy(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []interface{}:
		return len(x) > 0
	case map[string]interface{}:
		return len(x) > 0
	case int:
		return x != 0
	case float64:
		return x != 0
	}
	return true
}

// validate is TTP's validate(data, schema, result="valid", info="",
// errors="", allow_unknown=True): it adds the verdict as result, info
// formatted with the record (sformat) as "info", and Cerberus's errors as
// errors, and keeps the record either way.
func validate(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	p, err := boundArgs("validate", kwargs, args, cerberus.GroupValidateSignature)
	if err != nil {
		return data, true, err
	}
	schema, ok, err := schemaVar(kwargs, p["schema"])
	if err != nil || !ok {
		return data, true, err
	}
	s, err := prepared(kwargs, p["schema"], schema, p["allow_unknown"])
	if err != nil {
		return data, true, err
	}
	res, err := s.Validate(data)
	if err != nil {
		return data, true, err
	}
	resultKey, err := cerberus.ResultKey(p["result"])
	if err != nil {
		return data, true, err
	}
	in := internalOf(kwargs)
	in.put(data, resultKey, res.Valid)
	if pyTruthy(p["info"]) {
		info, ok, err := Sformat(data, p["info"], kwargs)
		if err != nil {
			return data, true, err
		}
		if ok {
			in.put(data, "info", info)
		}
	}
	if pyTruthy(p["errors"]) {
		errorsKey, err := cerberus.ResultKey(p["errors"])
		if err != nil {
			return data, true, err
		}
		in.put(data, errorsKey, res.Errors)
	}
	return data, true, nil
}

// cerberusValidate is TTP's cerberus_validate(data, schema, log_errors=False,
// allow_unknown=True, add_errors=False): a record Cerberus finds invalid is
// dropped, or with add_errors kept with Cerberus's errors as
// "validation_errors". log_errors logs nothing in gottp.
func cerberusValidate(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error) {
	p, err := boundArgs("cerberus_validate", kwargs, args, cerberus.GroupCerberusSignature)
	if err != nil {
		return data, true, err
	}
	schema, ok, err := schemaVar(kwargs, p["schema"])
	if err != nil || !ok {
		return data, true, err
	}
	s, err := prepared(kwargs, p["schema"], schema, p["allow_unknown"])
	if err != nil {
		return data, true, err
	}
	res, err := s.Validate(data)
	if err != nil {
		return data, true, err
	}
	if !res.Valid {
		if pyTruthy(p["add_errors"]) {
			data["validation_errors"] = res.Errors
			return data, true, nil
		}
		return data, false, nil
	}
	return data, true, nil
}

// Sformat is TTP's sformat(data, string=s, add_field=...) as validate's
// info uses it: s.format(**data), or on KeyError with the recorded and
// template variables under the record's values; ok is false when that
// raises KeyError too (no field is added). Any other exception is the
// error. A dict a field writes has its keys in the order of the
// Internal's KeyOrder (#414).
func Sformat(data map[string]interface{}, s interface{}, kwargs map[string]interface{}) (string, bool, error) {
	str, isStr := s.(string)
	if !isStr {
		return "", false, fmt.Errorf("AttributeError: '%s' object has no attribute 'format'", pymethod.TypeName(s))
	}
	keys := internalOf(kwargs).KeyOrder.Func()
	out, err := pymethod.FormatKeywordsOrdered(str, keys, data)
	if err == nil {
		return out, true, nil
	}
	if !isKeyError(err) {
		return "", false, err
	}
	kw := make(map[string]interface{}, len(kwargs)+len(data))
	for k, v := range internalOf(kwargs).RecordedVars {
		kw[k] = v
	}
	for k, v := range kwargs {
		if k != InternalKey {
			kw[k] = v
		}
	}
	for k, v := range data {
		kw[k] = v
	}
	out, err = pymethod.FormatKeywordsOrdered(str, keys, kw)
	if err == nil {
		return out, true, nil
	}
	if isKeyError(err) {
		return "", false, nil
	}
	return "", false, err
}

func isKeyError(err error) bool {
	var pe *pymethod.Error
	return errors.As(err, &pe) && pe.Type == "KeyError"
}
