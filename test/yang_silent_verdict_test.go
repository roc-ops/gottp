package test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// #958: a bound group that itemizes without a path saves the itemized
// values, not its record, at its node: the output holds a list of them
// there. Their shape is judged where they are, after a macro or alone,
// never passed because the record they came from was checked.
const miMod = `module mi { yang-version 1.1; namespace "urn:mi"; prefix mi;
  container top { config false;
    container sys { must "boolean(a) = boolean(b)" { error-message "a and b or neither"; }
      leaf a { type string; } leaf b { type string; } leaf c { type string; }
      leaf-list ll { type string; } }
    list ent { key k; leaf k { type string; } leaf a { type string; } } } }`

const miAddB = "<macro>\ndef addb(data):\n    data[\"b\"] = \"y\"\n    return data\n</macro>\n"
const miDictA = "<macro>\ndef dicta(data):\n    data[\"a\"] = {\"b\": \"y\"}\n    return data\n</macro>\n"

// silentCase is a template, its input, and the findings gottp should
// make, in sorted order, each a part of one finding.
type silentCase struct {
	name, tpl, in string
	want          []string
}

var itemizedShapeCases = []silentCase{
	{"a macro, then itemize", miAddB + `<group name="top.sys" yang="mi:top/sys" functions="macro('addb') | itemize('a')">
aa {{ a }}
</group>`, "aa x\n", []string{`E top.sys  'top.sys[0]' in the output of input 'Default_Input' is "x", not a record, where YANG has an instance of the container 'sys' there`}},
	{"itemize alone, in functions", `<group name="top.sys" yang="mi:top/sys" functions="itemize('a')">
aa {{ a }}
</group>`, "aa x\n", []string{
		`E top.sys  'top.sys[0]' in the output of input 'Default_Input' is "x", not a record, where YANG has an instance of the container 'sys' there`,
		`W top.sys  The record (mi:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
	{"itemize alone, attribute", `<group name="top.sys" yang="mi:top/sys" itemize="a">
aa {{ a }}
</group>`, "aa x\n", []string{
		`E top.sys  'top.sys[0]' in the output of input 'Default_Input' is "x", not a record, where YANG has an instance of the container 'sys' there`,
		`W top.sys  The record (mi:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
	{"itemize into a list", `<group name="top.ent" yang="mi:top/ent" itemize="k">
ee {{ k }}
</group>`, "ee e1\nee e2\n", []string{
		`E top.ent  'top.ent[0]' in the output of input 'Default_Input' is "e1", not a record, where YANG has an entry of the list 'ent' there`,
		`E top.ent  'top.ent[1]' in the output of input 'Default_Input' is "e2", not a record, where YANG has an entry of the list 'ent' there`}},
	{"a macro, then itemize a dict", miDictA + `<group name="top.sys" yang="mi:top/sys" functions="macro('dicta') | itemize('a')">
aa {{ a }}
</group>`, "aa x\n", []string{
		// The record's dict a is no leaf's value: never silent. (The
		// output's one-entry list at the container isn't itself told.)
		`E top.sys a Field 'a' has invalid type map[string]interface {} in item 0, expected string`,
		`W top.sys  The record (mi:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`,
		`W top.sys  The record (mi:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
	// Itemize into the bound node's own leaf-list: the values are the
	// leaf-list's, checked as before.
	{"itemize into the node's leaf-list", `<group name="top.sys.ll" yang="mi:top/sys" itemize="b">
bb {{ b }}
</group>`, "bb y\nbb z\n", []string{
		`W top.sys.ll  The record (mi:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
}

func TestYANGItemizedShape(t *testing.T) {
	mods := map[string]string{"mi": miMod}
	for _, tc := range itemizedShapeCases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := silentFindings(t, tc.tpl, tc.in, mods)
			checkSilentWant(t, got, tc.want)
		})
	}
}

// silentFindings parses tpl over in with YANG validation and returns the
// findings ("E|W key field message"), sorted, and the output.
func silentFindings(t *testing.T, tpl, in string, mods map[string]string) ([]string, interface{}) {
	t.Helper()
	ct, err := gottp.CompileTemplate(tpl)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(one(in), nil, &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Modules: mods}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for k, vr := range res.ValidationResults {
		for _, e := range vr.Errors {
			got = append(got, fmt.Sprintf("E %s %s %s", k, e.Field, e.Message))
		}
		for _, e := range vr.Warnings {
			got = append(got, fmt.Sprintf("W %s %s %s", k, e.Field, e.Message))
		}
	}
	sort.Strings(got)
	return got, res.Data
}

func checkSilentWant(t *testing.T, got, want []string) {
	t.Helper()
	bad := len(got) != len(want)
	for i := 0; !bad && i < len(got); i++ {
		bad = !strings.Contains(got[i], want[i])
	}
	if bad {
		t.Errorf("findings:\n  %s\nwant, in order:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// #956, #958: every verdict gottp decides on these shapes is yangson's on
// the whole output (one input, its top-level keys the module's): an
// error where yangson rejects it, none where it accepts it. Where
// yangson rejects it, gottp is never silent: an error, or a warning
// that something isn't checked.
func TestYANGSilentVerdictsYangson(t *testing.T) {
	py := os.Getenv("GOTTP_YANGSON_PYTHON")
	if py == "" {
		t.Skip("GOTTP_YANGSON_PYTHON not set")
	}
	type run struct {
		mod, src string
		cases    []silentCase
	}
	for _, r := range []run{{"mi", miMod, itemizedShapeCases}, {"mx", mxMod, pathValueMustCases}} {
		var docs []interface{}
		var gots [][]string
		for _, tc := range r.cases {
			got, data := silentFindings(t, tc.tpl, tc.in, map[string]string{r.mod: r.src})
			gots = append(gots, got)
			docs = append(docs, moduleDoc(t, r.mod, data))
		}
		verdicts := yangsonOn(t, py, r.mod, r.src, docs)
		for i, tc := range r.cases {
			v := verdicts[i]
			if strings.HasPrefix(v, "timeout:") {
				t.Errorf("%s: no yangson verdict: %s", tc.name, v)
				continue
			}
			var errs, warns int
			for _, g := range gots[i] {
				if strings.HasPrefix(g, "E ") {
					errs++
				} else {
					warns++
				}
			}
			switch {
			case v == "valid" && errs > 0:
				t.Errorf("%s: yangson accepts the output, gottp finds:\n  %s", tc.name, strings.Join(gots[i], "\n  "))
			case v != "valid" && errs+warns == 0:
				t.Errorf("%s: yangson rejects the output (%s), gottp is silent", tc.name, v)
			case v != "valid" && errs == 0:
				t.Logf("%s: yangson rejects the output (%s), gottp only warns:\n  %s", tc.name, v, strings.Join(gots[i], "\n  "))
			}
		}
	}
}

// moduleDoc is a parse's output for one input as an instance document of
// module mod: its top-level keys qualified with the module's name.
func moduleDoc(t *testing.T, mod string, data interface{}) interface{} {
	t.Helper()
	l, ok := data.([]interface{})
	if !ok || len(l) != 1 {
		t.Fatalf("output %v: want one input's", data)
	}
	m, ok := l[0].(map[string]interface{})
	if !ok {
		t.Fatalf("output %v: want a dict", l[0])
	}
	doc := map[string]interface{}{}
	for k, v := range m {
		doc[mod+":"+k] = v
	}
	return doc
}

// yangsonOn runs yangson_oracle.py on docs: one verdict each.
func yangsonOn(t *testing.T, py, mod, src string, docs []interface{}) []string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, mod+".yang"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := json.Marshal(docs)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(py, "-I", filepath.Join("..", "internal", "yang", "testdata", "yangson_oracle.py"), dir, mod)
	cmd.Stdin = strings.NewReader(string(in))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("yangson oracle: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(docs) {
		t.Fatalf("yangson gave %d verdicts for %d documents:\n%s", len(lines), len(docs), out)
	}
	return lines
}

// pathValueMustCases are #956's shapes over mx: a path value (#713) is
// the output's key, not a leaf, so a must reads it as absent.
var pathValueMustCases = []silentCase{
	{"a path value hides no violation", `<group name="top.{{ a }}" yang="mx:top/sys">
aa {{ a }} {{ b }}
</group>`, "aa sys y\n", []string{`fails must "boolean(a) = boolean(b)": a and b or neither`}},
	{"a path value hides no violation (**)", `<group name="top.{{ a }}**" yang="mx:top/sys">
aa {{ a }} {{ b }}
</group>`, "aa sys y\n", []string{`fails must "boolean(a) = boolean(b)": a and b or neither`}},
	{"a path value alone", `<group name="top.{{ a }}" yang="mx:top/sys">
aa {{ a }}
</group>`, "aa sys\n", nil},
	{"a path value and a leaf", `<group name="top.{{ c }}" yang="mx:top/sys">
aa {{ c }} {{ a }} {{ b }}
</group>`, "aa sys x y\n", nil},
	{"a path value, a leaf missing", `<group name="top.{{ c }}" yang="mx:top/sys">
aa {{ c }} {{ a }}
</group>`, "aa sys x\n", []string{`fails must "boolean(a) = boolean(b)": a and b or neither`}},
	{"a path value makes no false finding", `<group name="top.{{ a }}" yang="mx:top/ns">
aa {{ a }} {{ b }}
</group>`, "aa ns y\n", nil},
	{"a path value makes no false finding (**)", `<group name="top.{{ a }}**" yang="mx:top/ns">
aa {{ a }} {{ b }}
</group>`, "aa ns y\n", nil},
	{"a path value, must fails without it", `<group name="top.{{ b }}" yang="mx:top/ns">
aa {{ a }} {{ b }}
</group>`, "aa x ns\n", []string{`fails must "not(a) or b = 'z'": NA`}},
}

func TestYANGMustPathValue(t *testing.T) {
	mods := map[string]string{"mx": mxMod}
	for _, tc := range pathValueMustCases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := silentFindings(t, tc.tpl, tc.in, mods)
			checkSilentWant(t, got, tc.want)
		})
	}
}
