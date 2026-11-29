package test

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/roc-ops/gottp"
)

// Baseline cluster 5 PR B: the per-datum variables store, <vars> parsing,
// default records and empty group-function attributes. record.py replays
// results only, so the cases here (Python exceptions, compile warnings, a
// map of inputs, time getters) are pinned from Python TTP 0.10.1 by hand.

func parseErr(t *testing.T, tpl, data string) error {
	t.Helper()
	p := gottp.NewParser()
	if err := p.AddTemplate(tpl); err != nil {
		t.Fatal(err)
	}
	p.AddInput(data, "Default_Input")
	return p.Parse()
}

// An empty built-in group-function attribute is a call without arguments,
// as in TTP; a function with required arguments raises TypeError when it
// runs on a record (#194). The wording is Python's.
func TestEmptyGroupFunctionAttributeTypeError(t *testing.T) {
	for attr, want := range map[string]string{
		"set":          "TypeError: set_func() missing 1 required positional argument: 'source'",
		"record":       "TypeError: record() missing 1 required positional argument: 'source'",
		"sformat":      "TypeError: sformat() missing 2 required positional arguments: 'string' and 'add_field'",
		"equal":        "TypeError: equal() missing 2 required positional arguments: 'key' and 'value'",
		"items2dict":   "TypeError: items2dict() missing 2 required positional arguments: 'key_name' and 'value_name'",
		"to_ip":        "TypeError: to_ip() missing 2 required positional arguments: 'ip_key' and 'mask_key'",
		"contains_val": "TypeError: contains_val() missing 2 required positional arguments: 'key' and 'value'",
		"exclude_val":  "TypeError: exclude_val() missing 2 required positional arguments: 'key' and 'value'",
		"itemize":      "TypeError: itemize() missing 1 required positional argument: 'key'",
	} {
		t.Run(attr, func(t *testing.T) {
			tpl := "<group name=\"g\" " + attr + "=\"\">\ni {{ n }}\n</group>"
			err := parseErr(t, tpl, "i 5\n")
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("Parse error = %v, want it to contain %q", err, want)
			}
			// With no record the function never runs, so TTP doesn't raise.
			if err := parseErr(t, tpl, "nothing\n"); err != nil {
				t.Fatalf("Parse with no match: %v", err)
			}
		})
	}
	// The same through functions=, and a keyword argument counts.
	err := parseErr(t, "<group name=\"g\" functions=\"equal(key='n')\">\ni {{ n }}\n</group>", "i 5\n")
	if want := "TypeError: equal() missing 1 required positional argument: 'value'"; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Parse error = %v, want it to contain %q", err, want)
	}
}

// count adds one to a variable as Python's += does, so a string variable
// fails the parse with TypeError, as in TTP.
func TestCountStringVarTypeError(t *testing.T) {
	tpl := "<vars>\ns = \"a\"\n</vars>\n<group name=\"i*\">\n{{ intf }} {{ st | count(var=\"s\") }}\n</group>"
	err := parseErr(t, tpl, "Gi1 up\n")
	if want := `TypeError: can only concatenate str (not "int") to str`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Parse error = %v, want it to contain %q", err, want)
	}
}

// count's totals are known only after the whole input matched (TTP's
// run_re matches every line first), so a group reading a variable a count
// adds to doesn't stream. A count nobody reads does: count keeps the
// matched value, so the streamed records are Parse's.
func TestCountStreamability(t *testing.T) {
	for _, tc := range []struct {
		name, tpl string
		reader    bool
	}{
		{"plain count", "<group name=\"i*\">\n{{ intf }} {{ st | count }}\n</group>", false},
		{"unread var", "<group name=\"i*\">\n{{ intf }} {{ st | count(var=\"c\") }}\n</group>", false},
		{"unread globvar", "<group name=\"i*\">\n{{ intf }} {{ st | count(globvar=\"c\") }}\n</group>", false},
		{"set on a matched line", "<group name=\"i*\">\n{{ intf }} {{ st | count(var=\"c\") }}\n</group>\n<group name=\"b\">\nb {{ x }} {{ y | set(\"c\") }}\n</group>", true},
		{"functions= mentions it", "<group name=\"i*\">\n{{ intf }} {{ st | count(globvar=\"c\") }}\n</group>\n<group name=\"b\" functions=\"contains('c')\">\nb {{ x }}\n</group>", true},
		// chain= names a <vars> variable holding functions that read it (#221 review).
		{"chain= variable mentions it", "<vars>ch=\"equal('j', 'c')\"</vars>\n<group name=\"b\" chain=\"ch\">\nj {{ j | to_int }}\n</group>\n<group name=\"i*\">\n{{ intf }} {{ st | count(var=\"c\") }}\n</group>", true},
		{"equal= mentions it", "<group name=\"i*\">\n{{ intf }} {{ st | count(globvar=\"c\") }}\n</group>\n<group name=\"b\" equal=\"x, c\">\nb {{ x }}\n</group>", true},
		{"path names it", "<group name=\"i*\">\n{{ intf }} {{ st | count(var=\"c\") }}\n</group>\n<group name=\"b.{{ c }}\">\nb {{ x }}\n</group>", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tc.tpl)
			if err != nil {
				t.Fatal(err)
			}
			ok, reasons := gottp.WhyNotStreamable(ct)
			if !tc.reader {
				if !ok {
					t.Fatalf("WhyNotStreamable = %v, %v; want streamable", ok, reasons)
				}
				data := "Gi1 up\nGi2 down\n"
				var streamed []map[string]interface{}
				if err := ct.ParseStream(gottp.Inputs{"Default_Input": data}, nil, nil, func(m map[string]interface{}, _ [2]int, _ string) error {
					streamed = append(streamed, m)
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				parsed, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				got, _ := json.Marshal(streamed)
				want, _ := json.Marshal(parsed.([]interface{})[0].(map[string]interface{})["i"])
				if string(got) != string(want) {
					t.Fatalf("ParseStream records = %s, Parse's = %s", got, want)
				}
				return
			}
			found := false
			for _, r := range reasons {
				if strings.Contains(r, "reads a variable count or record() writes") {
					found = true
				}
			}
			if ok || !found {
				t.Fatalf("WhyNotStreamable = %v, %v; want a count reader reason", ok, reasons)
			}
		})
	}
}

// A <vars> value that is JSON but not a Python literal is read as JSON with
// a warning; Python TTP fails to load the block ({"a": true} raises
// TypeError in its exec, a bare true NameError).
func TestVarsJSONFallbackWarns(t *testing.T) {
	ct, err := gottp.CompileTemplate("<vars>\nJ = {\"a\": true, \"b\": null}\nT = true\nP = {'a': True}\n</vars>\n<group name=\"g\">\nv {{ v }}\nset J {{ j | set(\"J\") }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	var warned []string
	for _, w := range ct.GetWarnings() {
		if strings.Contains(w, "not a Python literal") {
			warned = append(warned, w)
		}
	}
	if len(warned) != 2 || !strings.Contains(strings.Join(warned, "\n"), "J = ") || !strings.Contains(strings.Join(warned, "\n"), "T = true") {
		t.Fatalf("warnings = %q, want one for J and one for T (P is a Python literal)", warned)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "v 1\nset J\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res)
	if want := `[{"g":{"j":{"a":true,"b":null},"v":"1"}}]`; string(b) != want {
		t.Fatalf("Parse = %s, want %s", b, want)
	}
}

// CompiledTemplate.Parse with a map of inputs and results="per_template"
// parses each input with every group in turn, as TTP does (#168): records
// come in input order, then group order. Python TTP 0.10.1 gives
// {"x": [{"a": "1"}, {"b": "1"}, {"a": "2"}, {"b": "2"}]} for inputs i1 and
// i2 added in that order (gottp sorts a map's names).
func TestPerTemplateMapInputsDatumOrder(t *testing.T) {
	ct, err := gottp.CompileTemplate("<template results=\"per_template\">\n<group name=\"x\">\na {{ a }}\n</group>\n<group name=\"x\">\nb {{ b }}\n</group>\n</template>")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"i1": "a 1\nb 1\n", "i2": "a 2\nb 2\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res)
	if want := `{"x":[{"a":"1"},{"b":"1"},{"a":"2"},{"b":"2"}]}`; string(b) != want {
		t.Fatalf("Parse = %s, want %s", b, want)
	}
}

// The time getters give the current time in TTP's formats; a variable
// passed to the parse is never a getter (TTP's add_vars comes after the
// template picks its getters).
func TestTimeGetters(t *testing.T) {
	tpl := "<vars name=\"t\">\nd = \"get_date\"\ntm = \"get_time\"\nts = \"get_timestamp\"\nms = \"get_timestamp_ms\"\niso = \"get_timestamp_iso\"\nns = \"get_time_ns\"\n</vars>\n<group name=\"g\">\nv {{ v }}\n</group>"
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "v 1\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	vals := res.([]interface{})[0].(map[string]interface{})["t"].(map[string]interface{})
	for key, re := range map[string]string{
		"d":   `^\d{4}-\d\d-\d\d$`,
		"tm":  `^\d\d:\d\d:\d\d$`,
		"ts":  `^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d$`,
		"ms":  `^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{1,3}$`,
		"iso": `^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{6})?\+00:00$`,
	} {
		s, ok := vals[key].(string)
		if !ok || !regexp.MustCompile(re).MatchString(s) {
			t.Errorf("%s = %#v, want a string matching %s", key, vals[key], re)
		}
	}
	if _, ok := vals["ns"].(int); !ok {
		t.Errorf("ns = %#v, want an int", vals["ns"])
	}

	res, err = ct.Parse(gottp.Inputs{"Default_Input": "v 1\n"}, gottp.Vars{"d": "get_date"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := res.([]interface{})[0].(map[string]interface{})["t"].(map[string]interface{})["d"]; d != "get_date" {
		t.Errorf("passed d = %#v, want \"get_date\" (not a getter)", d)
	}
}

// mainSavedVarsName is a template saved as JSON by gottp v0.1.13 (main
// before this change), which kept a named <vars> tag's variables only in
// VarsWithName ("Vars" is empty). Built by hand in that shape from
//
//	<vars name="info">hostname="gethostname"; site="dc1"</vars>
//	<group name="intf">
//	interface {{ name }}
//	</group>
const mainSavedVarsName = `{
  "Name": "_root_template_",
  "ResultsMethod": "per_input",
  "PathChar": ".",
  "Groups": [
    {
      "Name": "intf",
      "Patterns": [
        {
          "Regex": "^interface[ \\t]+(\\S+)[\\t ]*$",
          "Variables": {
            "name": {"Name": "name", "Functions": [], "Pattern": "\\S+"}
          },
          "VariableOrder": ["name"],
          "Original": "interface {{ name }}",
          "HasAnchors": true
        }
      ],
      "Attributes": {"name": "intf"},
      "AttrOrder": ["name"],
      "Defaults": {},
      "Streamable": true,
      "NormalizedPath": "intf"
    }
  ],
  "Vars": {},
  "VarsWithName": [
    {
      "Name": "info",
      "Vars": {"hostname": "gethostname", "site": "dc1"},
      "Attributes": {"name": "info"}
    }
  ],
  "Version": "1.0.0",
  "Warnings": [],
  "Streamable": true
}`

// A template saved before named <vars> tags' variables were template
// variables still gets them at load, so its <vars name> results keep their
// values (and the getter runs).
func TestLoadSavedTemplateNamedVars(t *testing.T) {
	ct, err := gottp.LoadCompiledTemplate([]byte(mainSavedVarsName), "json")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "R1#show run\ninterface Gi1\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(res)
	if want := `[{"info":{"hostname":"R1","site":"dc1"},"intf":{"name":"Gi1"}}]`; string(got) != want {
		t.Fatalf("result = %s, want %s", got, want)
	}
	// Saved again and loaded, the template is unchanged.
	b, err := gottp.SaveCompiledTemplate(ct, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	ct2, err := gottp.LoadCompiledTemplate(b, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	res, err = ct2.Parse(gottp.Inputs{"Default_Input": "R2#show run\ninterface Gi2\n"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ = json.Marshal(res)
	if want := `[{"info":{"hostname":"R2","site":"dc1"},"intf":{"name":"Gi2"}}]`; string(got) != want {
		t.Fatalf("result after a YAML round trip = %s, want %s", got, want)
	}
}

// A dict variable a record gets through a set() line without text or the
// group set= function is a copy: changing one parse's result doesn't reach
// the template's variables, so the next parse (or a concurrent one) still
// gets the template's value. The result is TTP's.
func TestDictVarCopiedIntoRecords(t *testing.T) {
	ct, err := gottp.CompileTemplate("<vars>\nd = {\"a\": \"x\"}\n</vars>\n<group name=\"g\">\ni {{ n }}\n {{ dd | set(\"d\") }}\n</group>\n<group name=\"h\" set=\"d, ee\">\nj {{ m }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"g":{"dd":{"a":"x"},"n":"1"},"h":{"ee":{"a":"x"},"m":"2"}}]`
	for i := 0; i < 2; i++ {
		res, err := ct.Parse(gottp.Inputs{"Default_Input": "i 1\nj 2\n"}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(res)
		if string(got) != want {
			t.Fatalf("parse %d: result = %s, want %s", i+1, got, want)
		}
		top := res.([]interface{})[0].(map[string]interface{})
		top["g"].(map[string]interface{})["dd"].(map[string]interface{})["a"] = "changed"
		top["h"].(map[string]interface{})["ee"].(map[string]interface{})["a"] = "changed"
	}
	// Concurrent parses changing their results don't race (go test -race).
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := ct.Parse(gottp.Inputs{"Default_Input": "i 1\nj 2\n"}, nil, nil)
			if err != nil {
				t.Error(err)
				return
			}
			top := res.([]interface{})[0].(map[string]interface{})
			top["g"].(map[string]interface{})["dd"].(map[string]interface{})["a"] = "changed"
			top["h"].(map[string]interface{})["ee"].(map[string]interface{})["a"] = "changed"
		}()
	}
	wg.Wait()
}

// mainSavedVarsBoth is the template of TestLoadSavedTemplateVarsInBothTags
// compiled and saved as JSON by main (eae64d2, before #221): the unnamed
// tag's a in Vars, the named tag's variables only in VarsWithName.
const mainSavedVarsBoth = `{
 "Name": "_root_template_",
 "BasePath": "",
 "ResultsMethod": "per_input",
 "PathChar": ".",
 "Doc": "",
 "Groups": [
  {
   "Name": "intf",
   "Input": "",
   "Output": "",
   "Method": "",
   "Functions": "",
   "Chain": "",
   "Macro": "",
   "Patterns": [
    {
     "Regex": "^interface[ \\t]+(\\S+)[\\t ]*$",
     "Variables": {
      "name": {
       "Name": "name",
       "Functions": [],
       "Pattern": "\\S+",
       "HasSet": false,
       "HasJoinMatches": false,
       "DefaultFallback": false
      }
     },
     "VariableOrder": [
      "name"
     ],
     "Original": "interface {{ name }}",
     "Tail": false,
     "Headers": false,
     "HasAnchors": true,
     "HasOnlySpecialIndicators": false,
     "HasJoinMatches": false,
     "WholeMatch": false
    }
   ],
   "Groups": null,
   "Attributes": {
    "name": "intf"
   },
   "AttrOrder": [
    "name"
   ],
   "IsNested": false,
   "Defaults": {},
   "Streamable": true,
   "NonStreamableReasons": null,
   "NormalizedPath": "intf"
  }
 ],
 "Inputs": null,
 "Outputs": null,
 "Lookups": null,
 "Macros": null,
 "Templates": null,
 "Vars": {
  "a": "unnamed"
 },
 "VarsWithName": [
  {
   "Name": "info",
   "Vars": {
    "a": "named",
    "b": 5,
    "h": "gethostname"
   },
   "Attributes": {
    "name": "info"
   }
  }
 ],
 "Version": "1.0.0",
 "Warnings": [],
 "Streamable": true
}`

// A variable in both an unnamed and a named <vars> tag: a template saved by
// main gives the same results when loaded as a fresh compile, the later
// (named) tag's value, as Python TTP 0.10.1 gives. A template saved now
// keeps the order a fresh compile used, so a named tag before an unnamed one
// still gives the unnamed value after a save and load, as in TTP.
func TestLoadSavedTemplateVarsInBothTags(t *testing.T) {
	const tpl = "<vars>a=\"unnamed\"</vars>\n<vars name=\"info\">\na=\"named\"\nb=5\nh=\"gethostname\"\n</vars>\n<group name=\"intf\">\ninterface {{ name }}\n</group>\n"
	const reversed = "<vars name=\"info\">\na=\"named\"\nb=5\n</vars>\n<vars>a=\"unnamed\"</vars>\n<group name=\"intf\">\ninterface {{ name }}\n</group>\n"
	in := gottp.Inputs{"Default_Input": "R1#show run\ninterface Gi1\n"}
	parse := func(ct *gottp.CompiledTemplate) string {
		t.Helper()
		res, err := ct.Parse(in, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(res)
		return string(b)
	}
	loaded, err := gottp.LoadCompiledTemplate([]byte(mainSavedVarsBoth), "json")
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"info":{"a":"named","b":5,"h":"R1"},"intf":{"name":"Gi1"}}]`
	if got := parse(fresh); got != want {
		t.Fatalf("fresh compile = %s, want %s", got, want)
	}
	if got := parse(loaded); got != want {
		t.Fatalf("main's saved template = %s, want %s", got, want)
	}
	for _, format := range []string{"json", "yaml"} {
		ct, err := gottp.CompileTemplate(reversed)
		if err != nil {
			t.Fatal(err)
		}
		b, err := gottp.SaveCompiledTemplate(ct, format)
		if err != nil {
			t.Fatal(err)
		}
		ct2, err := gottp.LoadCompiledTemplate(b, format)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := parse(ct2), `[{"info":{"a":"unnamed","b":5},"intf":{"name":"Gi1"}}]`; got != want {
			t.Fatalf("named tag first, %s round trip = %s, want %s", format, got, want)
		}
	}
}
