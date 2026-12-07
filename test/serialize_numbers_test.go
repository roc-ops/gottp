package test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// The JSON output TTP 0.10.1 writes for serializeNumbersTemplate: ints stay
// ints (5, 7, 9 and a 20-digit int) and whole floats stay floats (2.0, 3.0,
// 4.0).
const serializeNumbersTTP = `[
    {
        "r": [
            {
                "k": "a",
                "lv": 5,
                "pf": 4.0,
                "pi": 9,
                "vf": 3.0,
                "vi": 7
            },
            {
                "k": "big",
                "lv": 12345678901234567890,
                "pf": 4.0,
                "pi": 9,
                "vf": 3.0,
                "vi": 7
            },
            {
                "k": "f",
                "lv": 2.0,
                "pf": 4.0,
                "pi": 9,
                "vf": 3.0,
                "vi": 7
            }
        ]
    }
]`

const serializeNumbersTemplate = `<lookup name="lk" load="json">
{"a": 5, "big": 12345678901234567890, "f": 2.0}
</lookup>
VARS
<group name="r">
key {{ k | lookup("lk", add_field="lv") }}
{{ vi | set(vi) }}
{{ vf | set(vf) }}
{{ pi | set(pi) }}
{{ pf | set(pf) }}
</group>
<output format="json"/>
`

func jsonOutputText(t *testing.T, ct *gottp.CompiledTemplate) string {
	t.Helper()
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "key a\nkey big\nkey f\n"}, nil, nil)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// The formatter's text is the result itself, as in TTP (#98).
	s, ok := res.(string)
	if !ok {
		t.Fatalf("result is %T, not the formatter's text: %v", res, res)
	}
	return s
}

// The same vars, from a JSON <vars> and from a Python <vars>.
var serializeNumbersVars = map[string]string{
	"json":   "<vars load=\"json\">\n{\"vi\": 7, \"vf\": 3.0, \"pi\": 9, \"pf\": 4.0}\n</vars>",
	"python": "<vars>\nvi = 7\nvf = 3.0\npi = 9\npf = 4.0\n</vars>",
}

// A compiled template saved and loaded in any format keeps ints as ints and
// whole floats as floats, as they were compiled (and as TTP writes them).
func TestSaveLoadKeepsNumberTypes(t *testing.T) {
	for vars, block := range serializeNumbersVars {
		t.Run(vars+"_vars", func(t *testing.T) {
			testSaveLoadKeepsNumberTypes(t, strings.Replace(serializeNumbersTemplate, "VARS", block, 1))
		})
	}
}

func testSaveLoadKeepsNumberTypes(t *testing.T, template string) {
	ct, err := gottp.CompileTemplate(template)
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonOutputText(t, ct); got != serializeNumbersTTP {
		t.Fatalf("before saving:\n%s\nwant (TTP):\n%s", got, serializeNumbersTTP)
	}
	for _, format := range []string{"gob", "json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			data, err := gottp.SaveCompiledTemplate(ct, format)
			if err != nil {
				t.Fatalf("save: %v", err)
			}
			loaded, err := gottp.LoadCompiledTemplate(data, format)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if got := jsonOutputText(t, loaded); got != serializeNumbersTTP {
				t.Errorf("after a %s round trip:\n%s\nwant (TTP):\n%s", format, got, serializeNumbersTTP)
			}
			// A second round trip changes nothing more.
			data2, err := gottp.SaveCompiledTemplate(loaded, format)
			if err != nil {
				t.Fatalf("save again: %v", err)
			}
			if format != "gob" && string(data2) != string(data) {
				t.Errorf("a second %s save differs from the first", format)
			}
		})
	}
}

func TestLoadLookupFromJSONKeepsInts(t *testing.T) {
	lk, err := gottp.LoadLookupFromJSON("lk", []byte(`{"a": {"n": 5, "f": 2.0, "big": 12345678901234567890}}`))
	if err != nil {
		t.Fatal(err)
	}
	row := lk["lk"]["a"].(map[string]interface{})
	for key, want := range map[string]string{"n": "int 5", "f": "float64 2", "big": "*big.Int 12345678901234567890"} {
		if got := fmt.Sprintf("%T %v", row[key], row[key]); got != want {
			t.Errorf("%s: got %s, want %s", key, got, want)
		}
	}
	ct, err := gottp.CompileTemplate("<group name=\"r\">\nkey {{ k | lookup(\"lk\", add_field=\"lv\") }}\n</group>\n<output format=\"json\"/>\n")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.Parse(gottp.Inputs{"Default_Input": "key a\n"}, nil, &gottp.ParseOptions{Lookups: lk})
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprint(res); !strings.Contains(s, `"n": 5`) || !strings.Contains(s, `"f": 2.0`) || !strings.Contains(s, `"big": 12345678901234567890`) {
		t.Errorf("JSON output doesn't keep the lookup's numbers: %s", s)
	}
}

func TestLoadLookupsFromJSONKeepsNumbers(t *testing.T) {
	lk, err := gottp.LoadLookupsFromJSON([]byte(`{"lk": {"a": {"n": 5, "f": 2.0, "big": 12345678901234567890, "l": [1, 2.0]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	row := lk["lk"]["a"].(map[string]interface{})
	for key, want := range map[string]string{"n": "int64 5", "f": "float64 2", "big": "*big.Int 12345678901234567890", "l": "[]interface {} [1 2]"} {
		if got := fmt.Sprintf("%T %v", row[key], row[key]); got != want {
			t.Errorf("%s: got %s, want %s", key, got, want)
		}
	}
	if l := row["l"].([]interface{}); fmt.Sprintf("%T %T", l[0], l[1]) != "int64 float64" {
		t.Errorf("list items: %T %T, want int64 float64", l[0], l[1])
	}
}

// TestSaveLoadWideIntegers pins what each format keeps of an integer beyond
// int64: JSON and gob keep every digit; YAML keeps 2**63..2**64-1 and turns
// one above 2**64-1 or below -2**63 into a float64 (KNOWN_DIFFERENCES.md).
func TestSaveLoadWideIntegers(t *testing.T) {
	for _, tc := range []struct {
		v        string
		yamlKeep bool
	}{
		{"9223372036854775808", true},
		{"18446744073709551615", true},
		{"18446744073709551616", false},
		{"-9223372036854775809", false},
	} {
		ct, err := gottp.CompileTemplate(`<vars load="json">{"v": ` + tc.v + `}</vars>
<group name="g">
x {{ x }}
{{ b | set("v") }}
</group>`)
		if err != nil {
			t.Fatal(err)
		}
		for _, format := range []string{"json", "gob", "yaml"} {
			data, err := gottp.SaveCompiledTemplate(ct, format)
			if err != nil {
				t.Fatalf("%s save: %v", format, err)
			}
			ct2, err := gottp.LoadCompiledTemplate(data, format)
			if err != nil {
				t.Fatalf("%s load: %v", format, err)
			}
			res, err := ct2.Parse(gottp.Inputs{"Default_Input": "x 1\n"}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			b := res.([]interface{})[0].(map[string]interface{})["g"].(map[string]interface{})["b"]
			got := fmt.Sprintf("%T %v", b, b)
			keep := format != "yaml" || tc.yamlKeep
			if want := "*big.Int " + tc.v; keep != (got == want) {
				t.Errorf("%s %s: got %s (want kept=%v)", format, tc.v, got, keep)
			}
		}
	}
}

// A saved template keeps the types of its lookup tables' keys that aren't
// strings, so lookup() still finds the int 1 under the key 1 only.
func TestSaveLoadKeepsLookupKeyTypes(t *testing.T) {
	ct, err := gottp.CompileTemplate(`<lookup name="p" load="python">
m = {1: "int-one", "2": "str-two"}
</lookup>
<group name="g">
v {{ v | to_int | lookup("p.m", add_field="f") }}
</group>
<group name="g" lookup="v, name='p.m', add_field='f'">
s {{ v }}
</group>`)
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"g":[{"f":"int-one","v":1},{"v":2},{"v":"1"},{"f":"str-two","v":"2"}]}]`
	parse := func(ct *gottp.CompiledTemplate) string {
		r, err := ct.Parse(gottp.Inputs{"Default_Input": "v 1\nv 2\ns 1\ns 2\n"}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return toJSONString(t, r)
	}
	if got := parse(ct); got != want {
		t.Fatalf("before saving: %s, want %s", got, want)
	}
	for _, format := range []string{"gob", "json", "yaml"} {
		data, err := gottp.SaveCompiledTemplate(ct, format)
		if err != nil {
			t.Fatalf("%s save: %v", format, err)
		}
		loaded, err := gottp.LoadCompiledTemplate(data, format)
		if err != nil {
			t.Fatalf("%s load: %v", format, err)
		}
		if got := parse(loaded); got != want {
			t.Errorf("after a %s round trip: %s, want %s", format, got, want)
		}
	}
}

func toJSONString(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
