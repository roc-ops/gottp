package compiled

import (
	"fmt"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/cerberus"
	"github.com/roc-ops/gottp/internal/functions/group"
)

// runOutputValidate runs Python TTP's output function validate on data: it
// validates the results with Cerberus (package cerberus) against the
// schema in the template variable the schema argument names, and returns
// {result: verdict, "info": info, errors: Cerberus's errors} in their
// place: for a dict, that dict; for a list (results="per_input"), one for
// each of its dicts, its other items dropped; for anything else, None, as
// TTP's function returns nothing then. info is formatted with the results
// and the variables (sformat); when that fails it is kept as written. A
// schema argument naming no variable, or an empty one, returns data as it
// is (TTP logs an error).
//
// TTP's sformat also adds the formatted info to the results it validates,
// as "inf", which an output returning its data (returner="terminal", not
// "self") passes on; gottp leaves the results unchanged.
func (r *Runtime) runOutputValidate(c *call.Call, data interface{}, vars map[string]interface{}) (interface{}, error) {
	bound, _, err := cerberus.OutputValidateSignature.Bind("validate", c.Args, c.Kwargs)
	if err != nil {
		return nil, fmt.Errorf("output function validate failed: Python TTP fails with \"TypeError: %v\"", err)
	}
	name, ok := bound["schema"].(string)
	if !ok {
		switch bound["schema"].(type) {
		case []interface{}, map[string]interface{}:
			return nil, fmt.Errorf("output function validate failed: TypeError: unhashable type: %s", call.Repr(pyTypeName(bound["schema"])))
		}
		return data, nil
	}
	schema, found := vars[name]
	if !found || !truthy(schema) {
		return data, nil
	}
	one := func(item map[string]interface{}) (map[string]interface{}, error) {
		// Checked once for the parse, when the first item is validated.
		prepared, err := r.cerberusSchema(name, schema, bound["allow_unknown"])
		if err != nil {
			return nil, fmt.Errorf("output function validate failed: %w", err)
		}
		res, err := prepared.Validate(item)
		if err != nil {
			return nil, fmt.Errorf("output function validate failed: %w", err)
		}
		resultKey, err := cerberus.ResultKey(bound["result"])
		if err != nil {
			return nil, fmt.Errorf("output function validate failed: %w", err)
		}
		out := map[string]interface{}{resultKey: res.Valid}
		r.keyOrder.Set(out, []string{resultKey, "info"})
		if info := bound["info"]; truthy(info) {
			out["info"] = info
			kwargs := make(map[string]interface{}, len(r.lastDatumVars)+1)
			for k, v := range r.lastDatumVars {
				kwargs[k] = v
			}
			kwargs[group.InternalKey] = &group.Internal{RecordedVars: r.recordedVars, KeyOrder: r.keyOrder}
			if s, ok, err := group.Sformat(item, info, kwargs); err == nil && ok {
				out["info"] = s
			}
		}
		if errs := bound["errors"]; truthy(errs) {
			errorsKey, err := cerberus.ResultKey(errs)
			if err != nil {
				return nil, fmt.Errorf("output function validate failed: %w", err)
			}
			r.keyOrder.Add(out, errorsKey)
			out[errorsKey] = res.Errors
		}
		return out, nil
	}
	switch d := data.(type) {
	case map[string]interface{}:
		return one(d)
	case []interface{}:
		out := []interface{}{}
		for _, item := range d {
			if m, ok := item.(map[string]interface{}); ok {
				v, err := one(m)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
		}
		return out, nil
	}
	return nil, nil
}
