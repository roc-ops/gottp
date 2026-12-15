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
	for _, r := range []run{{"mi", miMod, itemizedShapeCases}, {"mx", mxMod, pathValueMustCases}, {"mr", mrMod, pathValueKeyCases}} {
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

// mrMod has containers named as Python writes a boolean and None in a
// path key (True, None), beside one named as JSON writes it (true).
const mrMod = `module mr { yang-version 1.1; namespace "urn:mr"; prefix mr;
  container top { config false;
    container true { must "boolean(a) = boolean(b)" { error-message "AB"; }
      leaf a { type string; } leaf b { type string; } }
    container True { must "boolean(a) = boolean(b)" { error-message "AB"; }
      leaf a { type string; } leaf b { type string; } }
    container None { must "boolean(a) = boolean(b)" { error-message "AB"; }
      leaf a { type string; } leaf b { type string; } }
    container nm { must "not(a)" { error-message "NA"; }
      leaf a { type string; } leaf b { type string; } }
    container sys { must "boolean(a) = boolean(b)" { error-message "AB"; }
      leaf a { type string; } leaf b { type string; } }
    container wrap { container nm { must "not(a)" { error-message "WNA"; }
      leaf a { type string; } leaf b { type string; } } }
    list ent { key k; must "boolean(a) = boolean(b)" { error-message "EAB"; }
      leaf k { type string; } leaf a { type string; } leaf b { type string; } }
    list ent2 { key "k j"; must "boolean(a) = boolean(b)" { error-message "E2AB"; }
      leaf k { type string; } leaf j { type string; } leaf a { type string; } leaf b { type string; } } } }`

func mrSet(v string) string {
	return "<macro>\ndef seta(data):\n    data[\"a\"] = " + v + "\n    return data\n</macro>\n"
}

// pathValueKeyCases place a path value by the key the output has (#956
// review r962a): the runtime writes it as Python would (True, None,
// 1.5), and a path's other variables and literal text count. Where the
// key isn't the bound node's name, the must stays undecided.
var pathValueKeyCases = []silentCase{
	{"True is not the node true", mrSet("True") + `<group name="top.{{ a }}" yang="mr:top/true" macro="seta">
aa {{ a }}
</group>`, "aa x\n", []string{`can't decide`}},
	{"True is not the node true, b held", mrSet("True") + `<group name="top.{{ a }}" yang="mr:top/true" macro="seta">
aa {{ a }} {{ b }}
</group>`, "aa x y\n", []string{`'top.True' in the output of input 'Default_Input' can't be checked`, `can't decide`}},
	{"True is the node True", mrSet("True") + `<group name="top.{{ a }}" yang="mr:top/True" macro="seta">
aa {{ a }} {{ b }}
</group>`, "aa x y\n", []string{`fails must "boolean(a) = boolean(b)": AB`}},
	{"True is the node True, must holds", mrSet("True") + `<group name="top.{{ a }}" yang="mr:top/True" macro="seta">
aa {{ a }}
</group>`, "aa x\n", nil},
	{"None is the node None", mrSet("None") + `<group name="top.{{ a }}" yang="mr:top/None" macro="seta">
aa {{ a }} {{ b }}
</group>`, "aa x y\n", []string{`fails must "boolean(a) = boolean(b)": AB`, `Field 'a' has invalid type <nil>`}}, // the type: #713's, as before
	{"a float is no node's name", mrSet("1.0") + `<group name="top.{{ a }}" yang="mr:top/sys" macro="seta">
aa {{ a }} {{ b }}
</group>`, "aa x y\n", []string{`can't decide`}},
	{"an int is no node's name", `<group name="top.{{ a }}" yang="mr:top/sys">
aa {{ a | to_int }} {{ b }}
</group>`, "aa 5 y\n", []string{`can't decide`}},
	{"a template variable first: valid", `<vars>
t = "top"
</vars>
<group name="{{ t }}.{{ a }}" yang="mr:top/nm">
aa {{ a }} {{ b }}
</group>`, "aa nm y\n", nil},
	{"a template variable first: must fails", `<vars>
t = "top"
</vars>
<group name="{{ t }}.{{ a }}" yang="mr:top/sys">
aa {{ a }} {{ b }}
</group>`, "aa sys y\n", []string{`fails must "boolean(a) = boolean(b)": AB`}},
	{"a variable first", `<group name="{{ c }}.{{ a }}" yang="mr:top/sys">
aa {{ c }} {{ a }} {{ b }}
</group>`, "aa top sys y\n", []string{`fails must "boolean(a) = boolean(b)": AB`}},
	{"a variable part of a segment", `<group name="top.s{{ a }}" yang="mr:top/sys">
aa {{ a }} {{ b }}
</group>`, "aa ys y\n", []string{`fails must "boolean(a) = boolean(b)": AB`}},
	{"a variable part of a segment, must holds", `<group name="top.s{{ a }}" yang="mr:top/nm">
aa {{ a }} {{ b }}
</group>`, "aa ys y\n", []string{`'top.sys' in the output of input 'Default_Input' can't be checked`, `can't decide`}},
	{"a variable part of a segment, valid", `<group name="top.n{{ a }}" yang="mr:top/nm">
aa {{ a }} {{ b }}
</group>`, "aa m y\n", nil},
	// #956 review r962b: a "*" in a key value is the key's text, not a
	// formatter; a path that stops below the module's top node saves the
	// record elsewhere; a "*" on a container's segment makes the output's
	// value a list. None names the bound node: undecided.
	{"a key value nm* is not nm", `<group name="top.{{ a }}" yang="mr:top/nm">
r {{ a }} {{ b }}
</group>`, "r nm* y\n", []string{`can't decide`}},
	{"a key value nm** is not nm", `<group name="top.{{ a }}" yang="mr:top/nm">
r {{ a }} {{ b }}
</group>`, "r nm** y\n", []string{`can't decide`}},
	{"a key value sys* is not sys", `<group name="top.{{ a }}" yang="mr:top/sys">
r {{ a }}
</group>`, "r sys*\n", []string{`can't decide`}},
	{"a path that stops below top", `<group name="{{ a }}" yang="mr:top/nm">
r {{ a }} {{ b }}
</group>`, "r nm y\n", []string{`can't decide`}},
	{"a template variable path that stops below top", `<vars>
t = "wrap"
</vars>
<group name="{{ t }}.{{ a }}" yang="mr:top/wrap/nm">
r {{ a }} {{ b }}
</group>`, "r nm y\n", []string{`can't decide`}},
	{"a list marker on a container path, template variable", `<vars>
t = "top"
</vars>
<group name="{{ t }}.{{ a }}*" yang="mr:top/nm">
r {{ a }} {{ b }}
</group>`, "r nm y\n", []string{`Container 'nm' is a list of 1 entry`, `can't decide`}},
	{"a list marker on a container path, record variable", `<group name="{{ c }}.{{ a }}*" yang="mr:top/nm">
r {{ c }} {{ a }} {{ b }}
</group>`, "r top nm y\n", []string{`Container 'nm' is a list of 1 entry`, `can't decide`}},
	{"a list marker on a container path, under _", `<group name="_.top.{{ a }}*" yang="mr:top/nm">
r {{ a }} {{ b }}
</group>`, "r nm y\n", []string{`can't decide`}},
	// #956 review r962c: a "*" on a list's name or key segment makes a
	// list where the output has the keyed map (#713): not the node.
	{"a list marker on a list's name segment", `<group name="top.{{ e }}*.{{ k }}" yang="mr:top/ent">
aa {{ e }} {{ k }}
</group>`, "aa ent e1\n", []string{`can't decide`}},
	{"a list marker on a list's key segment", `<group name="top.{{ e }}.{{ k }}*" yang="mr:top/ent">
aa {{ e }} {{ k }}
</group>`, "aa ent e1\n", []string{`can't decide`}},
	{"a list marker on a two-key list's name segment", `<group name="top.{{ e }}*.{{ k }}.{{ j }}" yang="mr:top/ent2">
aa {{ e }} {{ k }} {{ j }}
</group>`, "aa ent2 k1 j1\n", []string{`can't decide`}},
	{"a list marker on a two-key list's last key segment", `<group name="top.{{ e }}.{{ k }}.{{ j }}*" yang="mr:top/ent2">
aa {{ e }} {{ k }} {{ j }}
</group>`, "aa ent2 k1 j1\n", []string{`can't decide`}},
	{"the whole path names the node: decided", `<group name="top.wrap.{{ a }}" yang="mr:top/wrap/nm">
r {{ a }} {{ b }}
</group>`, "r nm y\n", nil},
}

// pathValuePrefixCases keep #785: segments above the module's top node
// are a non-schema prefix, so the path below them names the node and
// the must is decided. yangson reads the whole output, which has no
// such prefix in the module, so these aren't run through it.
var pathValuePrefixCases = []silentCase{
	{"a prefix above top: must holds", `<group name="x.top.{{ a }}" yang="mr:top/nm">
r {{ a }} {{ b }}
</group>`, "r nm y\n", nil},
	{"a prefix above top: must fails", `<group name="x.top.{{ a }}" yang="mr:top/sys">
r {{ a }} {{ b }}
</group>`, "r sys y\n", []string{`fails must "boolean(a) = boolean(b)": AB`}},
}

func TestYANGMustPathValueKey(t *testing.T) {
	mods := map[string]string{"mr": mrMod}
	for _, tc := range append(append([]silentCase{}, pathValueKeyCases...), pathValuePrefixCases...) {
		t.Run(tc.name, func(t *testing.T) {
			got, data := silentFindings(t, tc.tpl, tc.in, mods)
			checkSilentWant(t, got, tc.want)
			if t.Failed() {
				t.Logf("output %v", data)
			}
		})
	}
}
