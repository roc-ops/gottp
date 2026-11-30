package compiler

import (
	"errors"
	"fmt"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/cerberus"
)

// checkCerberus fails the compile for a call of a function that validates
// with Cerberus (the group functions validate and cerberus, the output
// function validate) whose schema, the template variable its schema
// argument names, cerberus.Prepare rejects (with the variable's written
// order): one gottp can't run as Cerberus does (a regex beyond RE2, rules
// whose order matters and isn't known), or one Cerberus rejects: Python TTP raises Cerberus's
// SchemaError when the first record (or the results) reach the function,
// so such a template can never validate anything. A schema variable gottp
// couldn't read as a Python literal fails too: it holds Python code (a
// lambda for coerce or check_with, say), which gottp can't run. A call
// whose arguments don't bind, or whose schema names no variable, compiles:
// TTP raises TypeError, or logs an error and skips the validation, when
// the call runs, and so does gottp.
func (c *callChecker) checkCerberus(scope string, scopeKind Scope, cl *call.Call) error {
	var sig call.Signature
	py := cl.Name
	switch {
	case scopeKind == ScopeGroup && cl.Name == "validate":
		sig = cerberus.GroupValidateSignature
	case scopeKind == ScopeGroup && cl.Name == "cerberus":
		sig, py = cerberus.GroupCerberusSignature, "cerberus_validate"
	case scopeKind == ScopeOutput && cl.Name == "validate":
		sig = cerberus.OutputValidateSignature
	default:
		return nil
	}
	bound, _, err := sig.Bind(py, cl.Args, cl.Kwargs)
	if err != nil {
		return nil
	}
	name, ok := bound["schema"].(string)
	if !ok {
		return nil
	}
	if c.schemaVars == nil {
		c.schemaVars = map[string]bool{}
	}
	c.schemaVars[name] = true
	schema, ok := c.vars[name]
	if !ok || !pyTruthy(schema) {
		return nil
	}
	if s, isStr := schema.(string); isStr && strings.HasPrefix(strings.TrimSpace(s), "{") {
		return fmt.Errorf("%s: %s: the schema variable %q is not a Python literal gottp can read (%s); a Cerberus schema with Python code in it, such as a lambda for coerce or check_with, is not supported by gottp", scope, cl.Text, name, shortText(s))
	}
	if _, err := cerberus.Prepare(schema, bound["allow_unknown"], c.varsOrder.Var(name)); err != nil {
		var oe *cerberus.OrderError
		var re *cerberus.RegexError
		if errors.As(err, &oe) && !oe.AllowUnknown {
			oe.Why = "which gottp couldn't read from the <vars> tag (a yaml mapping with a << merge key or a key that isn't a string, or a loader other than python, json and yaml, keeps no order)"
			oe.Fix = "write the schema in a python, json or yaml <vars> tag, without << merge keys"
		}
		if oe != nil || errors.As(err, &re) {
			return fmt.Errorf("%s: %s: gottp can't validate with the Cerberus schema in variable %q: %v", scope, cl.Text, name, err)
		}
		return fmt.Errorf("%s: %s: Cerberus rejects the schema in variable %q: %v (Python TTP raises this when the function runs)", scope, cl.Text, name, err)
	}
	return nil
}

func shortText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 60 {
		return s[:57] + "..."
	}
	return s
}
