package cerberus

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/internal/variable"
)

func ordered(t *testing.T, s string) (interface{}, variable.KeyOrder) {
	t.Helper()
	v, order, ok := variable.PythonLiteralOrder(s)
	if !ok {
		t.Fatalf("gottp can't read the literal %s", s)
	}
	return v, order
}

// TestPrepareKeepsRuleOrder: Cerberus runs a field's rules in their
// written order, and the schema rule stops maxlength here; sorted, the
// maxlength rule would run first and add its error.
func TestPrepareKeepsRuleOrder(t *testing.T) {
	schema, order := ordered(t, `{'a': {'schema': {'type': 'string'}, 'maxlength': 1}}`)
	s, err := Prepare(schema, true, order)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Validate(literal(t, `{'a': {'x': 1, 'y': 2}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := js(res.Errors); got != `{"a":["must be of dict type"]}` {
		t.Errorf("errors %s, want Cerberus's {'a': ['must be of dict type']}", got)
	}
	// The order unknown (a dict passed to Parse): the result could differ.
	if _, err := Prepare(schema, true, nil); !isOrderError(err) {
		t.Errorf("unknown order: error %v, want an OrderError", err)
	}
}

func isOrderError(err error) bool {
	var oe *OrderError
	return errors.As(err, &oe)
}

// TestPrepareOrderErrors: schemas whose result depends on an order gottp
// doesn't have fail; those whose result doesn't, pass.
func TestPrepareOrderErrors(t *testing.T) {
	cases := []struct {
		schema  string
		ordered bool
		want    string // "" for no error
	}{
		{`{'c': {'rename': 'a'}, 'a': {'rename': 'b'}, 'b': {'type': 'integer'}}`, true, ""},
		{`{'a': {'rename': 'x'}, 'b': {'rename': 'x'}}`, true, ""},
		{`{'a': {'rename': 'b'}, 'b': {'type': 'integer'}}`, true, ""},
		{`{'a': {'rename': 'a'}}`, true, ""},
		{`{'a': {'dependencies': 'b', 'regex': 'x'}}`, false, "the rules dependencies, regex run in the order they were written"},
		{`{'a': {'items': [{}], 'minlength': 1}}`, false, "the items rule can stop the others"},
		{`{'a': {'anyof_type': ['string', 'integer'], 'allowed': ['x']}}`, false, "the anyof_type rule"},
		{`{'a': {'type': 'dict', 'schema': {'x': {}}}}`, false, ""},
		{`{'a': {'required': True, 'schema': {'x': {}}, 'nullable': True}}`, false, ""},
		{`{'a': {'regex': 'x', 'allowed': ['x']}}`, false, ""},
		{`{'a': {'dependencies': 'b', 'regex': 'x'}}`, true, ""},
	}
	for _, c := range cases {
		schema, order := ordered(t, c.schema)
		if !c.ordered {
			order = nil
		}
		_, err := Prepare(schema, true, order)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s (ordered %v): error %v, want none", c.schema, c.ordered, err)
		case c.want != "" && (!isOrderError(err) || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s (ordered %v): error %v, want an OrderError containing %q", c.schema, c.ordered, err, c.want)
		}
	}
	// allow_unknown's rules come from a call argument: their order isn't
	// known.
	schema, order := ordered(t, `{'a': {'type': 'string'}}`)
	au := literal(t, `{'dependencies': 'a', 'regex': 'x'}`)
	if _, err := Prepare(schema, au, order); !isOrderError(err) {
		t.Errorf("allow_unknown rules: error %v, want an OrderError", err)
	}
}

// TestRenameOrder: a rename chain or collision validates a record that
// has only one of the fields as Cerberus 1.3.8 does (the wants are its
// results, allow_unknown=True), and fails, naming the fields and the
// record, for a record that has both: Cerberus renames a record's fields
// in the record's order, which gottp's records don't keep.
func TestRenameOrder(t *testing.T) {
	chain := `{'c': {'rename': 'a'}, 'a': {'rename': 'b'}, 'b': {'type': 'integer'}}`
	collision := `{'a': {'rename': 'x'}, 'b': {'rename': 'x'}}`
	swap := `{'a': {'rename': 'b'}, 'b': {'rename': 'a'}}`
	nested := `{'n': {'type': 'dict', 'schema': {'a': {'rename': 'b'}, 'b': {'rename': 'c'}}}}`
	self := `{'g': {'rename': 'f'}, 'f': {'rename': 'f'}}`
	cases := []struct{ schema, doc, want, wantErr string }{
		{chain, `{'c': 1}`, `{"errors":{},"valid":true}`, ""},
		{chain, `{'a': 'x'}`, `{"errors":{"b":["must be of integer type"]},"valid":false}`, ""},
		{chain, `{'c': 1, 'b': 2}`, `{"errors":{},"valid":true}`, ""},
		{chain, `{'c': 1, 'a': 'x'}`, "", "the record {'a': 'x', 'c': 1} has both 'c' and 'a', and the Cerberus schema renames 'c' to 'a' and 'a' to 'b'"},
		{collision, `{'a': 1}`, `{"errors":{},"valid":true}`, ""},
		{collision, `{'b': 2, 'x': 3}`, `{"errors":{},"valid":true}`, ""},
		{collision, `{'a': 1, 'b': 2}`, "", "the record {'a': 1, 'b': 2} has both 'a' and 'b', which the Cerberus schema renames to 'x'"},
		{swap, `{'b': 1}`, `{"errors":{},"valid":true}`, ""},
		{swap, `{'a': 1, 'b': 2}`, "", "has both 'a' and 'b', and the Cerberus schema renames 'a' to 'b' and 'b' to 'a'"},
		{nested, `{'n': {'a': 1}}`, `{"errors":{},"valid":true}`, ""},
		{nested, `{'n': {'a': 1, 'b': 2}}`, "", "the record's dict at ['n'], {'a': 1, 'b': 2}, has both 'a' and 'b'"},
		{self, `{'f': 1}`, `{"errors":{},"valid":true}`, ""},
		{self, `{'g': 1}`, `{"errors":{},"valid":true}`, ""},
		{self, `{'f': 1, 'g': 2}`, "", "has both 'f' and 'g', which the Cerberus schema renames to 'f'"},
	}
	for _, c := range cases {
		schema, order := ordered(t, c.schema)
		s, err := Prepare(schema, true, order)
		if err != nil {
			t.Fatalf("%s: %v", c.schema, err)
		}
		res, err := s.Validate(literal(t, c.doc))
		if c.wantErr != "" {
			var re *RenameOrderError
			if !errors.As(err, &re) || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s %s: error %v, want a RenameOrderError containing %q", c.schema, c.doc, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s %s: %v", c.schema, c.doc, err)
			continue
		}
		if got := js(map[string]interface{}{"valid": res.Valid, "errors": res.Errors}); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.schema, c.doc, got, c.want)
		}
	}
}

// TestPrepareRegexErrors: a regex rule gottp can't compile fails Prepare,
// before any value reaches it: one gottp's RE2 engine can't express and
// one Python rejects too, also inside a logical shortcut.
func TestPrepareRegexErrors(t *testing.T) {
	cases := []struct{ schema, want string }{
		{`{'a': {'regex': 'x(?=y)'}}`, "lookahead (?=...) at position 1 is not supported"},
		{`{'a': {'regex': '(a)\\1'}}`, "backreference"},
		{`{'a': {'regex': 'a++'}}`, "possessive"},
		{`{'a': {'allof_regex': ['a', '(?<!x)a']}}`, "lookbehind"},
		{`{'a': {'keysrules': {'regex': '(?=k)'}}}`, "lookahead"},
		{`{'a': {'regex': '['}}`, "is not a valid Python regex"},
	}
	for _, c := range cases {
		schema, order := ordered(t, c.schema)
		_, err := Prepare(schema, true, order)
		var re *RegexError
		if !errors.As(err, &re) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want a RegexError containing %q", c.schema, err, c.want)
		}
	}
	// A repeated group that tries an empty match first is fine for a
	// full-match test (#337).
	schema, order := ordered(t, `{'a': {'regex': '(?:|a)+'}}`)
	if _, err := Prepare(schema, true, order); err != nil {
		t.Errorf("(?:|a)+: %v", err)
	}
}

// TestSchemaCacheIsBounded: checking ever new schemas doesn't grow the
// cache past its bound.
func TestSchemaCacheIsBounded(t *testing.T) {
	for i := 0; i < 3*maxCachedSchemas; i++ {
		schema, order := ordered(t, fmt.Sprintf(`{'f%d': {'type': 'string'}}`, i))
		if _, err := Prepare(schema, true, order); err != nil {
			t.Fatal(err)
		}
	}
	if n := schemaCache.len(); n > maxCachedSchemas {
		t.Errorf("cache holds %d schemas, more than %d", n, maxCachedSchemas)
	}
}

// TestResultKey: validate's result= and errors= keys are json.dumps's.
func TestResultKey(t *testing.T) {
	for v, want := range map[interface{}]string{"ok": "ok", true: "true", false: "false", nil: "null", 2.5: "2.5", 1: "1", 1e300: "1e+300"} {
		if got, err := ResultKey(v); err != nil || got != want {
			t.Errorf("ResultKey(%#v) = %q, %v; want %q", v, got, err, want)
		}
	}
	if _, err := ResultKey([]interface{}{1}); err == nil || !strings.Contains(err.Error(), "unhashable type: 'list'") {
		t.Errorf("ResultKey(list): %v, want TypeError", err)
	}
}
