package test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// Group macros that change their data in place (#97). The Starlark cases
// are recorded against TTP in test/ttpsuite/testdata/gottp-repros
// (issue97_*); these cover what TTP can't record: Go macros, mixing Go and
// Starlark macros, and results TTP fails on.

func parseGroupMacro(t *testing.T, template, data string, macros map[string]gottp.MacroFunc) (string, error) {
	t.Helper()
	opts := &gottp.CompileOptions{}
	if macros != nil {
		opts.Functions = &gottp.Functions{Macro: macros}
	}
	compiled, err := gottp.CompileTemplateWithOptions(template, opts)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	res, err := compiled.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b), nil
}

func TestGroupMacroInPlace_GoMacroReturnsNil(t *testing.T) {
	// A Go macro that changes the map and returns nil keeps the change, as
	// a Starlark macro returning None does.
	got, err := parseGroupMacro(t, `<group name="g" macro="f">
i {{ n }}
</group>`, "i a\n", map[string]gottp.MacroFunc{
		"f": func(data map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
			data["x"] = "1"
			return nil, true, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"g":{"n":"a","x":"1"}}]`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestGroupMacroInPlace_StarlarkThenGoThenStarlark(t *testing.T) {
	// Starlark's in-place change reaches the Go macro, and the Go macro's
	// reaches the next Starlark macro.
	got, err := parseGroupMacro(t, `<macro>
def s1(data):
    data["a"] = "1"

def s2(data):
    data["c"] = data["b"] + "3"
</macro>
<group name="g" macro="s1, go1, s2">
i {{ n }}
</group>`, "i a\n", map[string]gottp.MacroFunc{
		"go1": func(data map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
			data["b"] = data["a"].(string) + "2"
			return nil, true, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"g":{"a":"1","b":"12","c":"123","n":"a"}}]`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestGroupMacroInPlace_GoMacroFalseDrops(t *testing.T) {
	got, err := parseGroupMacro(t, `<group name="g" macro="f">
i {{ n }}
</group>`, "i a\ni b\n", map[string]gottp.MacroFunc{
		"f": func(data map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
			return nil, data["n"] != "a", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"g":{"n":"b"}}]`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestGroupMacroInPlace_NonDictResultFails(t *testing.T) {
	// TTP 0.10.1 raises when a group's final result is not a dict (a
	// string, list or number from the last macro); gottp returns an error
	// instead of keeping the record unchanged.
	for _, ret := range []string{`"s"`, `[data]`, `5`, `0`} {
		_, err := parseGroupMacro(t, `<macro>
def f(data):
    return `+ret+`
</macro>
<group name="g" macro="f">
i {{ n }}
</group>`, "i a\n", nil)
		if err == nil || !strings.Contains(err.Error(), "not a dict") {
			t.Errorf("return %s: got error %v, want a not-a-dict error", ret, err)
		}
	}
}
