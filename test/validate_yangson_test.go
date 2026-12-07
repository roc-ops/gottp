package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// The output function validate_yangson validates the results with
// package yang's port of yangson (#276). The results it gives are in the
// ttpsuite (test_yangson_*) and its repros (issue276_*), and its verdicts
// and messages are checked against yangson in internal/yang
// (TestYangsonInstanceOracle); these tests cover what those can't: the
// errors that fail the parse and the documented example.

const yangsonModuleT = `module t {
  namespace "urn:t";
  prefix t;
  container devices {
    list device {
      key name;
      leaf name { type string; }
      leaf mtu { type uint16 { range "68..9216"; } }
    }
  }
}`

// yangsonDir writes module files into a new directory "yang" in a new
// working directory.
func yangsonDir(t *testing.T, modules map[string]string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "yang"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range modules {
		if err := os.WriteFile(filepath.Join(dir, "yang", name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
}

const yangsonTemplate = `<group name="t:devices.device*">
device {{ name }}
 mtu {{ mtu | to_int }}
</group>
<output validate_yangson="yang_mod_dir='yang', metadata=True"/>`

// TestValidateYangsonDocExample: the example of docs/source/Outputs/Functions.rst.
func TestValidateYangsonDocExample(t *testing.T) {
	yangsonDir(t, map[string]string{"t.yang": yangsonModuleT})
	ct, err := gottp.CompileTemplate(yangsonTemplate)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ data, want string }{
		{"device r1\n mtu 1500\n", `{"comment":"","exception":{},"result":[{"t:devices":{"device":[{"mtu":1500,"name":"r1"}]}}],"valid":{"0":true}}`},
		{"device r1\n mtu 10\n", `{"comment":"","exception":{"0":"yangson.exceptions.YangTypeError: {/t:devices/device[name=\"r1\"]/mtu} invalid-type: not in range"},"result":[{"t:devices":{"device":[{"mtu":10,"name":"r1"}]}}],"valid":{"0":false}}`},
	} {
		res, err := ct.Parse(gottp.Inputs{"Default_Input": c.data}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := mustJSON(t, res); got != c.want {
			t.Errorf("data %q:\n got  %s\n want %s", c.data, got, c.want)
		}
	}
}

// TestValidateYangsonUnsupportedFailsTheParse: what gottp can't decide as
// yangson does fails the parse with an error naming it; a data model
// yangson can't load is TTP's result for it.
func TestValidateYangsonUnsupportedFailsTheParse(t *testing.T) {
	yangsonDir(t, map[string]string{"t.yang": strings.Replace(yangsonModuleT,
		`leaf mtu { type uint16 { range "68..9216"; } }`,
		`leaf mtu { type uint16; must "'a' < 1"; }`, 1)})
	ct, err := gottp.CompileTemplate(yangsonTemplate)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ct.Parse(gottp.Inputs{"Default_Input": "device r1\n mtu 1500\n"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "validate_yangson") || !strings.Contains(err.Error(), `must "'a' < 1"`) {
		t.Errorf("Parse error %v, want one naming validate_yangson and the must", err)
	}

	ct, err = gottp.CompileTemplate(strings.Replace(yangsonTemplate, "yang_mod_dir='yang'", "yang_mod_dir='nope'", 1))
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "device r1\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"comment":"Failed to instantiate DataModel, check YANG library and path to YANG modules.","exception":"FileNotFoundError: [Errno 2] No such file or directory: 'nope'","result":[{"t:devices":{"device":[{"name":"r1"}]}}],"success":false,"valid":{}}`
	if got := mustJSON(t, res); got != want {
		t.Errorf("missing directory:\n got  %s\n want %s", got, want)
	}
}

// TestValidateYangsonCustomFunction: a custom output function named
// validate_yangson replaces the built-in, which then reads no file.
func TestValidateYangsonCustomFunction(t *testing.T) {
	ct, err := gottp.CompileTemplateWithOptions(yangsonTemplate, &gottp.CompileOptions{Sandbox: true, Functions: &gottp.Functions{Output: map[string]gottp.OutputFunc{
		"validate_yangson": func(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error) {
			return "custom", nil
		},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "device r1\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustJSON(t, res); got != `"custom"` {
		t.Errorf("got %s", got)
	}
}
