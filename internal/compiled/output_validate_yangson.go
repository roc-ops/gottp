package compiled

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/output"
	"github.com/roc-ops/gottp/internal/yang"
)

// validateYangsonSignature is the def of Python TTP's validate_yangson,
// after its data argument.
var validateYangsonSignature = call.Signature{
	Params:   []string{"yang_mod_dir", "yang_mod_lib", "validation_scope", "content_type", "to_xml", "metadata"},
	Defaults: []interface{}{nil, "all", "all", false, true},
}

// validateYangsonComment is the comment of a result whose data model
// didn't load.
const validateYangsonComment = "Failed to instantiate DataModel, check YANG library and path to YANG modules."

// runValidateYangson runs Python TTP's output function validate_yangson
// (ttp/output/validate_yangson.py) on data: it loads the data model
// (package yang's port of yangson's DataModel) from the YANG library in
// the output tag's text, else in the yang_mod_lib file, else made from the
// .yang files in yang_mod_dir, and validates each item of data (a list,
// as results="per_input" makes it) or data itself (a dict) with
// validation_scope and content_type. With metadata it returns
//
//	{"result": data, "exception": {index: text}, "valid": {index: bool}, "comment": ""}
//
// (for a dict, "valid" is the bool and "exception" the text), where text
// is the last line of the traceback TTP's result holds. to_xml puts each
// valid item's XML encoding in "result" in place of the data. Without
// metadata it returns "result" when every item is valid, else False.
//
// A data model yangson can't load gives TTP's result for it ("comment"
// says so, "exception" holds the error and "success" is False). What
// gottp can't decide as yangson does fails the parse with an error naming
// it, rather than return a verdict that may differ from yangson's.
//
// The YANG files are read through the Sandbox option's policy, which
// refuses them; the browser (js/wasm) build has no filesystem.
func (r *Runtime) runValidateYangson(o *compiler.CompiledOutput, c *call.Call, data interface{}) (interface{}, error) {
	fail := func(err error) (interface{}, error) {
		return nil, fmt.Errorf("output function validate_yangson failed: %w", err)
	}
	bound, _, err := validateYangsonSignature.Bind("validate_yangson", c.Args, c.Kwargs)
	if err != nil {
		return nil, fmt.Errorf("output function validate_yangson failed: Python TTP fails with \"TypeError: %v\"", err)
	}
	policy := r.policy().For("output function validate_yangson reads YANG module files")
	if err := policy.Check(); err != nil {
		return fail(err)
	}
	if runtime.GOOS == "js" {
		return fail(errors.New("it reads YANG module files, which the browser (js/wasm) build can't: it has no filesystem"))
	}
	dir, ok := bound["yang_mod_dir"].(string)
	if !ok {
		return fail(fmt.Errorf("yang_mod_dir is %s, not a path: gottp reads the YANG modules from a directory", call.Repr(bound["yang_mod_dir"])))
	}
	toXML := !output.PythonFalsy(bound["to_xml"])
	metadata := !output.PythonFalsy(bound["metadata"])

	var result interface{} = data
	if toXML {
		result = []interface{}{}
	}
	ret := map[string]interface{}{
		"result":    result,
		"exception": map[string]interface{}{},
		"valid":     map[string]interface{}{},
		"comment":   "",
	}
	r.keyOrder.Set(ret, []string{"result", "exception", "valid", "comment"})

	// The YANG library: the tag's text, the yang_mod_lib file, or made
	// from the directory.
	var library string
	var lerr error
	switch lib := bound["yang_mod_lib"]; {
	case isNonEmptyString(o.TagLoad):
		library = o.TagLoad.(string)
	case !output.PythonFalsy(lib):
		path, ok := lib.(string)
		if !ok {
			return fail(fmt.Errorf("yang_mod_lib is %s, not a path", call.Repr(lib)))
		}
		b, err := policy.ReadFile(path)
		if err != nil {
			lerr = yang.FileError(err, path)
		}
		library = string(b)
	default:
		library, lerr = yang.MakeYangsonLibrary(policy, dir)
	}
	var model *yang.YangsonModel
	if lerr == nil {
		model, lerr = yang.LoadYangsonModel(policy, library, dir)
	}
	if lerr != nil {
		var pe *yang.PythonError
		if !errors.As(lerr, &pe) {
			return fail(lerr)
		}
		ret["exception"] = pe.Error()
		ret["success"] = false
		ret["comment"] = validateYangsonComment
		if !metadata {
			return false, nil
		}
		return ret, nil
	}

	// An unknown scope or content type leaves TTP's local variable
	// unbound, which each item's validation raises.
	scopeName, _ := bound["validation_scope"].(string)
	scope, scopeOK := map[string]int{"all": yang.ScopeAll, "semantics": yang.ScopeSemantics, "syntax": yang.ScopeSyntax}[scopeName]
	ctName, _ := bound["content_type"].(string)
	ct, ctOK := yang.ContentType(ctName)

	// validate validates one item: nil when it is valid, else the
	// exception TTP's result reports.
	validate := func(item interface{}) (xml string, invalid error, err error) {
		inst, err := model.CookOrdered(item, r.keyOrder.Func(), r.keyOrder.Knows)
		if err == nil {
			switch {
			case !scopeOK:
				err = &yang.PythonError{Type: "UnboundLocalError", Message: "cannot access local variable 'scope' where it is not associated with a value"}
			case !ctOK:
				err = &yang.PythonError{Type: "UnboundLocalError", Message: "cannot access local variable 'ctype' where it is not associated with a value"}
			default:
				err = inst.Validate(scope, ct)
			}
		}
		if err == nil && toXML {
			xml, err = inst.XML()
		}
		if err != nil {
			var pe *yang.PythonError
			if errors.As(err, &pe) {
				return "", pe, nil
			}
			return "", nil, err
		}
		return xml, nil, nil
	}

	switch d := data.(type) {
	case []interface{}:
		exceptions := ret["exception"].(map[string]interface{})
		valid := ret["valid"].(map[string]interface{})
		var xmls []interface{}
		for i, item := range d {
			key := strconv.Itoa(i)
			xml, invalid, err := validate(item)
			if err != nil {
				return fail(err)
			}
			if invalid != nil {
				if !metadata {
					return false, nil
				}
				r.keyOrder.Add(exceptions, key)
				exceptions[key] = invalid.Error()
				r.keyOrder.Add(valid, key)
				valid[key] = false
				continue
			}
			r.keyOrder.Add(valid, key)
			valid[key] = true
			if toXML {
				xmls = append(xmls, xml)
			}
		}
		if toXML {
			if xmls == nil {
				xmls = []interface{}{}
			}
			ret["result"] = xmls
		}
	case map[string]interface{}:
		xml, invalid, err := validate(d)
		if err != nil {
			return fail(err)
		}
		if invalid != nil {
			if !metadata {
				return false, nil
			}
			ret["exception"] = invalid.Error()
			ret["valid"] = false
		} else {
			ret["valid"] = true
			if toXML {
				ret["result"] = xml
			}
		}
	}
	if !metadata {
		return ret["result"], nil
	}
	return ret, nil
}

func isNonEmptyString(v interface{}) bool {
	s, ok := v.(string)
	return ok && s != ""
}
