package test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// #931: a list-level must that reads an optional leaf the record doesn't
// hold is decided, the path being an empty node-set, through the whole
// parse: a template whose child groups fill the leaves.
const maMod = `module ma { yang-version 1.1; namespace "urn:ma"; prefix ma;
  container top { config false;
    leaf above { type uint16; }
    list modems { key mac_address;
      must "not(ds/node) or ds/node = us/node" { error-message "ds node differs from us node"; }
      must "boolean(us/node) = boolean(ds/node)" { error-message "both nodes or neither"; }
      must "not(../above) or ../above = 1";
      leaf mac_address { type string; }
      container us { leaf node { type uint16; } }
      container ds { leaf node { type uint16; } } } } }`

func TestYANGMustAbsentOptionalLeaf(t *testing.T) {
	mods := map[string]string{"ma": maMod}
	const tpl = `<group name="top">
<group name="modems*" yang="ma:top/modems">
modem {{ mac_address }}
<group name="us">
 us {{ node | to_int }}
</group>
<group name="ds">
 ds {{ node | to_int }}
</group>
</group>
</group>`
	// The must that leaves the record (../above) stays undecided.
	const leaves = `W modems*[0]  The record (ma:top/modems) has must "not(../above) or ../above = 1", which gottp can't decide here`
	for _, tc := range []struct {
		name, in string
		want     []string
	}{
		{"neither node", "modem m1\n", []string{leaves}},
		{"both equal", "modem m1\n us 3\n ds 3\n", []string{leaves}},
		{"both differ", "modem m1\n us 3\n ds 4\n", []string{leaves, "ds node differs from us node"}},
		{"only ds", "modem m1\n ds 4\n", []string{leaves, "ds node differs from us node", "both nodes or neither"}},
		{"only us", "modem m1\n us 3\n", []string{leaves, "both nodes or neither"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := govFindingsIn(t, tpl, one(tc.in), mods)
			bad := len(got) != len(tc.want)
			for _, w := range tc.want {
				n := 0
				for _, g := range got {
					if strings.Contains(g, w) {
						n++
					}
				}
				bad = bad || n != 1
			}
			if bad {
				t.Errorf("findings:\n  %s\nwant one each of:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}

// #931: where another group of the template may write into a bound
// group's node, its records may lack what that group writes, so a must
// reading an optional leaf they lack stays undecided: the output, which
// holds both leaves, is valid and gets no "fails must". A group alone at
// its node, with a child writing the other leaf, decides it.
const mxMod = `module mx { yang-version 1.1; namespace "urn:mx"; prefix mx;
  container sys { config false; must "boolean(a) = boolean(b)" { error-message "a and b or neither"; }
    leaf a { type string; } leaf b { type string; } }
  container top { config false;
    container sys { must "boolean(a) = boolean(b)" { error-message "a and b or neither"; }
      leaf a { type string; } leaf b { type string; } leaf c { type string; } }
    container ns { must "not(a) or b = 'z'" { error-message "NA"; }
      leaf a { type string; } leaf b { type string; } }
    list ent { key k; must "boolean(a) = boolean(b)" { error-message "a and b or neither"; }
      leaf k { type string; } leaf a { type string; } leaf b { type string; } }
    container wrap { list entk { key k;
      must "boolean(k) = boolean(b)" { error-message "KB"; }
      must "not(k = 'wrap') or b" { error-message "KW"; }
      leaf k { type string; } leaf a { type string; } leaf b { type string; } } } } }`

func TestYANGMustAbsentSharedNode(t *testing.T) {
	mods := map[string]string{"mx": mxMod}
	const undecided = `The record (mx:sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`
	for _, tc := range []struct {
		name, tpl string
		in        gottp.Inputs
		want      []string
	}{
		{"an unbound group at the same path", `<group name="sys**" yang="mx:sys">
aa {{ a | _start_ }}
</group>
<group name="sys**">
bb {{ b | _start_ }}
</group>`, one("aa x\nbb y\n"), []string{undecided}},
		{"two bound groups at the same path", `<group name="sys**" yang="mx:sys">
aa {{ a | _start_ }}
</group>
<group name="sys**" yang="mx:sys">
bb {{ b | _start_ }}
</group>`, one("aa x\nbb y\n"), []string{undecided}},
		{"an unbound sibling at the same path", `<group name="sys">
<group name="_" yang="mx:sys">
aa {{ a }}
</group>
<group name="_">
bb {{ b }}
</group>
</group>`, one("aa x\nbb y\n"), []string{undecided, "Field '_' not defined in YANG schema"}},
		{"an unbound group writing below a dynamic path", `<group name="sys**" yang="mx:sys">
aa {{ a | _start_ }}
</group>
<group name="{{ n }}**">
bb {{ b | _start_ }} {{ n }}
</group>`, one("aa x\nbb y sys\n"), []string{undecided}},
		// A "_" segment is skipped where the results are written (r951a
		// item 1): a group "_" writes into its parent's node, and
		// "top._.sys" into "top.sys".
		{"a parent writing into a bound _ child's node", `<group name="sys">
aa {{ a }}
<group name="_" yang="mx:sys">
bb {{ b }}
</group>
</group>`, one("aa x\nbb y\n"), []string{undecided}},
		{"a list entry's parent writing into a bound _ child's node", `<group name="top.ent*">
ea {{ k }} {{ a }}
<group name="_" yang="mx:top/ent">
eb {{ b }}
</group>
</group>`, one("ea e1 x\neb y\n"), []string{`The record (mx:top/ent) has must "boolean(a) = boolean(b)", which gottp can't decide here`,
			// The child's records lack the key the parent's hold, as on base.
			"List key 'k' is missing"}},
		{"a group writing through a _ segment", `<group name="top.sys**" yang="mx:top/sys">
aa {{ a | _start_ }}
</group>
<group name="top._.sys**">
bb {{ b | _start_ }}
</group>`, one("aa x\nbb y\n"), []string{`The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		// An output's macro may fill b after the records are validated
		// (r951a item 2).
		{"an output macro", `<group name="sys**" yang="mx:sys">
aa {{ a | _start_ }}
</group>
<macro>
def fill(data):
    return data
</macro>
<output macro="fill"/>`, one("aa x\n"), []string{undecided}},
		{"a child writing into the record decides", `<group name="sys" yang="mx:sys">
aa {{ a | _start_ }}
<group name="_">
bb {{ b }}
</group>
</group>`, one("aa x\nbb y\n"), nil},
		// A path value (#713) stays in the record while the output holds
		// it as a key, not as a leaf: a must is decided over what the
		// output holds, the value absent (#956). Output
		// {"top":{"sys":{}}}, which yangson takes as valid.
		{"a path value", `<group name="top.{{ a }}" yang="mx:top/sys">
aa {{ a }}
</group>`, one("aa sys\n"), nil},
		// A list key from the path is the entry's key leaf in the output
		// too: the must is decided.
		{"a list key from the path decides", `<group name="top.ent.{{ k }}" yang="mx:top/ent">
ea {{ k }} {{ a }}
</group>`, one("ea e1 x\n"), []string{`fails must "boolean(a) = boolean(b)": a and b or neither`}},
		// a is the entry's key in the output, not its leaf: the entry
		// holds neither a nor b, so the must holds (#956).
		{"a non-key leaf from a list path", `<group name="top.ent.{{ a }}" yang="mx:top/ent">
ea {{ k }} {{ a }}
</group>`, one("ea e1 x\n"), []string{"List key 'k' is 'e1', but the path segment 'x' keys this entry in the output"}},
		// A variable named as the list's key but filling a container's
		// segment isn't in the output (r951c M1): output
		// {"top":{"wrap":{"entk":[{"a":"x"}]}}}.
		{"a key-named variable in a container's segment", `<group name="top.{{ k }}.entk*" yang="mx:top/wrap/entk">
ea {{ k }} {{ a }}
</group>`, one("ea wrap x\n"), []string{
			`The record (mx:top/wrap/entk) has must "boolean(k) = boolean(b)", which gottp can't decide here`,
			`The record (mx:top/wrap/entk) has must "not(k = 'wrap') or b", which gottp can't decide here`}},
		// The same variable fills the list's own key segment too: the
		// output keys the entry by it, so it holds k ("wrap"), and
		// yangson rejects {"top":{"wrap":{"entk":[{"k":"wrap","a":"x"}]}}}
		// on both musts.
		{"a key-named variable in a container's segment and the key's", `<group name="top.{{ k }}.entk.{{ k }}" yang="mx:top/wrap/entk">
ea {{ k }} {{ a }}
</group>`, one("ea wrap x\n"), []string{`fails must "boolean(k) = boolean(b)": KB`, `fails must "not(k = 'wrap') or b": KW`}},
		// An itemized record isn't an instance of the node (r951c S3).
		{"an itemizing group, path value", `<group name="top.{{ a }}" yang="mx:top/sys" itemize="a">
aa {{ a }}
</group>`, one("aa sys\n"), []string{"Field 'sys' entry [0] has a string, expected an object",
			"Field 'sys' is a container, which holds one instance, but its value is a list of 1 entry",
			`The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`,
			`Field 'sys' has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		{"an itemizing group", `<group name="top.sys" yang="mx:top/sys" itemize="a">
aa {{ a }}
</group>`, one("aa sys\n"), []string{`'top.sys[0]' in the output of input 'Default_Input' is "sys", not a record, where YANG has an instance of the container 'sys' there`,
			`The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		// Another group's itemize path saves into the bound node, so the
		// output holds b, which the record lacks (r951d M1).
		{"another group itemizes into the node", `<group name="top.sys" yang="mx:top/sys">
cc {{ c }}
</group>
<group name="oth" itemize="b, top.sys.b">
bb {{ b }}
</group>`, one("cc x\nbb y\n"), []string{`The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		{"another group itemizes into the node, a held", `<group name="top.sys" yang="mx:top/sys">
aa {{ a }}
</group>
<group name="oth" itemize="b, top.sys.b">
bb {{ b }}
</group>`, one("aa x\nbb y\n"), []string{`The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		{"another group itemizes into the node, not(a) or b", `<group name="top.ns" yang="mx:top/ns">
cc {{ a }}
</group>
<group name="oth" itemize="b, top.ns.b">
bb {{ b }}
</group>`, one("cc x\nbb z\n"), []string{`The record (mx:top/ns) has must "not(a) or b = 'z'", which gottp can't decide here`}},
		{"another group itemizes into the node, from functions", `<group name="top.sys" yang="mx:top/sys">
cc {{ c }}
</group>
<group name="oth" functions="itemize(key='b', path='top.sys.b')">
bb {{ b }}
</group>`, one("cc x\nbb y\n"), []string{`The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		{"another group itemizes above the node", `<group name="top.sys" yang="mx:top/sys">
cc {{ c }}
</group>
<group name="oth" itemize="b, top">
bb {{ b }}
</group>`, one("cc x\nbb y\n"), []string{`'top[1]' in the output of input 'Default_Input' is "y", not a record`, `The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		{"a chain elsewhere in the template", `<vars>
ch = "contains('b')"
</vars>
<group name="top.sys" yang="mx:top/sys">
cc {{ c }}
</group>
<group name="oth" chain="ch">
bb {{ b }}
</group>`, one("cc x\nbb y\n"), []string{`The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		{"vars saved into the node", `<vars name="top.sys">
b = "y"
</vars>
<group name="top.sys" yang="mx:top/sys">
cc {{ c }}
</group>`, one("cc x\n"), []string{"Container 'sys' is a list of 2 entries", `The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		// functions= naming a variable is a chain: the pipeline looks the
		// value up in the vars, as it does chain= (r951e M1).
		{"functions naming a template var that itemizes into the node", `<vars>
fx = "itemize('b', path='top.sys.b')"
</vars>
<group name="top.sys" yang="mx:top/sys">
cc {{ c }}
</group>
<group name="oth" functions="fx">
bb {{ b }}
</group>`, one("cc x\nbb y\n"), []string{`The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		{"functions naming a template var that itemizes into the node, a held", `<vars>
fx = "itemize('b', path='top.sys.b')"
</vars>
<group name="top.sys" yang="mx:top/sys">
cc {{ a }}
</group>
<group name="oth" functions="fx">
bb {{ b }}
</group>`, one("cc x\nbb y\n"), []string{`The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		{"own functions naming a var that itemizes", `<vars>
fx = "itemize('a')"
</vars>
<group name="top.sys" yang="mx:top/sys" functions="fx">
cc {{ a }}
</group>`, one("cc x\n"), []string{`'top.sys[0]' in the output of input 'Default_Input' is "x", not a record, where YANG has an instance of the container 'sys' there`,
			`The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		// A <vars name> path above the node reaches it only through a
		// var named as the node's key (r951e S1).
		{"vars saved above the node, other keys, decide", `<vars name="top">
zz = "q"
</vars>
<group name="top.sys" yang="mx:top/sys">
cc {{ a }}
</group>`, one("cc x\n"), []string{`fails must "boolean(a) = boolean(b)"`}},
		{"vars saved above the node, its key", `<vars name="top">
sys = "q"
</vars>
<group name="top.sys" yang="mx:top/sys">
cc {{ c }}
</group>`, one("cc x\n"), []string{`'top.sys' in the output of input 'Default_Input' is "q", not a record`, `The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		{"vars saved above the node at a dynamic path", `<vars name="{{ t }}">
zz = "q"
t = "top"
</vars>
<group name="top.sys" yang="mx:top/sys">
cc {{ c }}
</group>`, one("cc x\n"), []string{`The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		// An itemize path elsewhere doesn't touch the node: decided.
		{"an itemize path elsewhere decides", `<group name="top.sys" yang="mx:top/sys">
cc {{ a }}
</group>
<group name="oth" itemize="b, items">
bb {{ b }}
</group>`, one("cc x\nbb y\n"), []string{`fails must "boolean(a) = boolean(b)"`}},
		// A function whose argument names itemize isn't itemize (r951d N2).
		{"an argument naming itemize isn't itemize", `<group name="top.sys" yang="mx:top/sys" functions="contains('a') | to_str('itemize')">
cc {{ a }}
</group>`, one("cc x\n"), []string{`fails must "boolean(a) = boolean(b)"`}},
		// The output, {"top":{"sys":{"b":"y"}}}, breaks the must
		// (yangson): the record's a is the path's key, not a leaf of the
		// output, so the must reads it as absent (#956).
		{"a path value doesn't hide a must violation", `<group name="top.{{ a }}" yang="mx:top/sys">
aa {{ a }} {{ b }}
</group>`, one("aa sys y\n"), []string{`fails must "boolean(a) = boolean(b)": a and b or neither`}},
		{"a path value doesn't hide a must violation (**)", `<group name="top.{{ a }}**" yang="mx:top/sys">
aa {{ a }} {{ b }}
</group>`, one("aa sys y\n"), []string{`fails must "boolean(a) = boolean(b)": a and b or neither`}},
		// ... nor make a false one: {"top":{"ns":{"b":"y"}}} is valid
		// (yangson), as the output holds no a (#956 r951c).
		{"a path value makes no false must finding", `<group name="top.{{ a }}" yang="mx:top/ns">
aa {{ a }} {{ b }}
</group>`, one("aa ns y\n"), nil},
		{"a path value makes no false must finding (**)", `<group name="top.{{ a }}**" yang="mx:top/ns">
aa {{ a }} {{ b }}
</group>`, one("aa ns y\n"), nil},
		// The output holds b = 'z' and no a: valid either way.
		{"a path value, must holds", `<group name="top.{{ a }}" yang="mx:top/ns">
aa {{ a }} {{ b }}
</group>`, one("aa ns z\n"), nil},
		// An unnamed child saves its records beside its bound parent's,
		// so neither holds the whole node (r951b item 6).
		{"an unnamed child of a bound group", `<group name="sys" yang="mx:sys">
aa {{ a }}
<group>
bb {{ b }}
</group>
</group>`, one("aa x\nbb y\n"), []string{"Container 'sys' is a list of 2 entries", undecided}},
		{"a lone group decides: valid", `<group name="sys**" yang="mx:sys">
aa {{ a | _start_ }}
</group>`, one("cc\n"), nil},
		{"a lone group decides: invalid", `<group name="sys**" yang="mx:sys">
aa {{ a | _start_ }}
</group>`, one("aa x\n"), []string{`fails must "boolean(a) = boolean(b)": a and b or neither`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := govFindingsIn(t, tc.tpl, tc.in, mods)
			bad := len(got) != len(tc.want)
			for i, g := range got {
				bad = bad || i < len(tc.want) && !strings.Contains(g, tc.want[i]) || strings.Contains(g, "fails must") && !strings.Contains(tc.want[i], "fails must")
			}
			if bad {
				t.Errorf("findings:\n  %s\nwant, in order:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}

// functions= naming a variable the parse passes, or one a record() of the
// template saves while it runs, is a chain too (r951e M1, r951f M1): the
// variable may itemize into the bound node, so its must isn't decided
// from the record. A name no variable can have, or a template variable
// whose own value can't itemize, is decided (r951f L1, L3).
func TestYANGMustAbsentFunctionsVar(t *testing.T) {
	mods := map[string]string{"mx": mxMod}
	const undecided = `The record (mx:top/sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`
	const fx = "itemize('b', path='top.sys.b')"
	sys := "<group name=\"top.sys\" yang=\"mx:top/sys\">\ncc {{ c }}\n</group>\n"
	sysA := "<group name=\"top.sys\" yang=\"mx:top/sys\">\ncc {{ a }}\n</group>\n"
	oth := "<group name=\"oth\" functions=\"fx\">\nbb {{ b }}\n</group>\n"
	rec := "<group name=\"rec\" record=\"fx\">\nff {{ fx | re(\".+\") }}\n</group>\n"
	own := &gottp.Functions{Group: map[string]gottp.GroupFunc{
		"keep": func(d map[string]interface{}, _ []string, _ map[string]interface{}) (map[string]interface{}, bool, error) {
			return d, true, nil
		},
	}}
	// A custom match function called with keyword arguments gets the
	// datum's vars, and may save any name there (r951g N1).
	ownMatch := &gottp.Functions{Group: own.Group, Match: map[string]gottp.MatchFunc{
		"savefx": func(v interface{}, _ []string, kw map[string]interface{}) (interface{}, error) {
			if dv, ok := kw["_datum_vars"].(map[string]interface{}); ok {
				dv["fx"] = fx
			}
			return v, nil
		},
	}}
	// writes registers the match function name, which saves fx in the
	// datum's vars when it gets them, with own's group functions when
	// group is set (r951h).
	writes := func(name string, group bool) *gottp.Functions {
		f := &gottp.Functions{Match: map[string]gottp.MatchFunc{name: ownMatch.Match["savefx"]}}
		if group {
			f.Group = own.Group
		}
		return f
	}
	const lkPy = "<lookup name=\"lk\" load=\"python\">\n{\"" + fx + "\": [\"*\"]}\n</lookup>\n"
	const lkJSON = "<lookup name=\"lk\" load=\"json\">\n{\"" + fx + "\": [\"*\"]}\n</lookup>\n"
	for _, tc := range []struct {
		name, tpl, in string
		pv            gottp.Vars
		ov            map[string]interface{}
		fns           *gottp.Functions
		want          []string
	}{
		// gpvlookup(..., record=) saves the keys it finds, here fx's
		// functions, in the datum's vars (r951g G1, G1j, G2, G14).
		{"gpvlookup record=, python lookup", lkPy + "<group name=\"rr\">\nff {{ v | gpvlookup('lk', record='fx') }}\n</group>\n" + sysA + oth, "ff q\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		{"gpvlookup record=, json lookup", lkJSON + "<group name=\"rr\">\nff {{ v | gpvlookup(\"lk\", record=\"fx\") }}\n</group>\n" + sysA + oth, "ff q\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		{"gpvlookup positional record", lkPy + "<group name=\"rr\">\nff {{ v | gpvlookup('lk', False, 'fx') }}\n</group>\n" + sysA + oth, "ff q\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		{"a template var gpvlookup may replace", "<vars>\nfx = \"contains('b')\"\n</vars>\n" + lkPy + "<group name=\"rr\">\nff {{ v | gpvlookup('lk', record='fx') }}\n</group>\n" + sysA + oth, "ff q\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		// gpvlookup's other arguments save nothing.
		{"gpvlookup without record", lkPy + "<group name=\"rr\">\nff {{ v | gpvlookup('lk', 'fx') }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"keep"`, 1), "ff q\ncc x\nbb y\n", nil, nil, own, []string{`fails must "boolean(a) = boolean(b)"`}},
		// gpvlookup saves under its record as the runtime keys it, a
		// non-string as Python's str of it in TTP's spelling: True as
		// "true", None as "null" (r951h H1-H6).
		{"gpvlookup record=True saves true", lkPy + "<group name=\"rr\">\nff {{ v | gpvlookup('lk', record=True) }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"true"`, 1), "ff q\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		{"gpvlookup record=None saves null", lkPy + "<group name=\"rr\">\nff {{ v | gpvlookup('lk', record=None) }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"null"`, 1), "ff q\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		{"gpvlookup record=1.0 saves 1", lkPy + "<group name=\"rr\">\nff {{ v | gpvlookup('lk', record=1.0) }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"1"`, 1), "ff q\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		{"gpvlookup record=['a'] saves [a]", lkPy + "<group name=\"rr\">\nff {{ v | gpvlookup('lk', record=['a']) }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"[a]"`, 1), "ff q\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		{"gpvlookup record=True saves no True", lkPy + "<group name=\"rr\">\nff {{ v | gpvlookup('lk', record=True) }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"True"`, 1), "ff q\ncc x\nbb y\n", nil, nil, own, []string{`fails must "boolean(a) = boolean(b)"`}},
		{"gpvlookup record=False saves nothing", lkPy + "<group name=\"rr\">\nff {{ v | gpvlookup('lk', record=False) }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"False"`, 1), "ff q\ncc x\nbb y\n", nil, nil, own, []string{`fails must "boolean(a) = boolean(b)"`}},
		{"a custom match function", "<group name=\"rr\">\nff {{ v | savefx(x=1) }}\n</group>\n" + sysA + oth, "ff q\ncc x\nbb y\n", nil, nil, ownMatch, []string{undecided}},
		// Only a custom match function the template calls so that it
		// gets the datum's vars may save a name, and only where the
		// group's pipeline is built from them (r951h C2-C6, W2, W4).
		{"a custom match function, unused", sysA + strings.Replace(oth, `"fx"`, `"keep"`, 1), "cc x\nbb y\n", nil, nil, writes("unused", true), []string{`fails must "boolean(a) = boolean(b)"`}},
		{"a custom match function, unused, Parse vars", sysA + strings.Replace(oth, `"fx"`, `"keep"`, 1), "cc x\nbb y\n", gottp.Vars{"zz": "1"}, nil, writes("unused", false), []string{`fails must "boolean(a) = boolean(b)"`}},
		{"a custom match function without keyword arguments", "<group name=\"rr\">\nff {{ v | idm }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"keep"`, 1), "ff q\ncc x\nbb y\n", nil, nil, writes("idm", true), []string{`fails must "boolean(a) = boolean(b)"`}},
		{"a custom match function, shared pipeline", "<group name=\"rr\">\nff {{ v | wr(x=1) }}\n</group>\n" + sysA + oth, "ff q\ncc x\nbb y\n", gottp.Vars{"zz": "1"}, nil, writes("wr", false), []string{`fails must "boolean(a) = boolean(b)"`}},
		{"a custom record", "<group name=\"rr\">\nff {{ v | record('zz') }}\n</group>\n" + sysA + oth, "ff q\ncc x\nbb y\n", nil, nil, writes("record", true), []string{undecided}},
		{"Parse vars", sysA + oth, "cc x\nbb y\n", gottp.Vars{"fx": fx}, nil, nil, []string{undecided}},
		{"ParseOptions.Vars", sys + oth, "cc x\nbb y\n", nil, map[string]interface{}{"fx": fx}, nil, []string{undecided}},
		// With the parse's own group functions a group's pipeline is
		// built from the datum's vars, which a group's record() adds to.
		{"a recorded var", rec + sys + oth, "ff " + fx + "\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		// Without them the pipelines are built from the template's
		// vars: fx is a function's name, and the must is decided.
		{"a recorded var, no own group functions", rec + sysA + oth, "ff " + fx + "\ncc x\nbb y\n", nil, nil, nil, []string{`fails must "boolean(a) = boolean(b)"`}},
		// A record() saves any name, not only a bare one (r951f M1).
		{"a match's record() saves my-fx", "<group name=\"rr\">\nff {{ v | re(\".+\") | record(\"my-fx\") }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"my-fx"`, 1), "ff " + fx + "\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		{"a group's record= saves a.b", "<group name=\"rr\" record=\"v, a.b\">\nff {{ v | re(\".+\") }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"a.b"`, 1), "ff " + fx + "\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		{"a record() in functions saves my-fx", "<group name=\"rr\" functions=\"record('v', 'my-fx')\">\nff {{ v | re(\".+\") }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"my-fx"`, 1), "ff " + fx + "\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		// A name no variable can have is the function's own (r951f L1).
		{"own group function by its name", sysA + strings.Replace(oth, `"fx"`, `"keep"`, 1), "cc x\nbb y\n", nil, nil, own, []string{`fails must "boolean(a) = boolean(b)"`}},
		{"a built-in function by its name, own group functions", sysA + strings.Replace(oth, `"fx"`, `"joinmatches"`, 1), "cc x\nbb y\n", nil, nil, own, []string{`fails must "boolean(a) = boolean(b)"`}},
		// ... unless a record() may save that name.
		{"own group function's name recorded", "<group name=\"rr\" record=\"v, keep\">\nff {{ v | re(\".+\") }}\n</group>\n" + sysA + strings.Replace(oth, `"fx"`, `"keep"`, 1), "ff " + fx + "\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		// A template variable's own value, which can't itemize, is no
		// chain (r951f L3)...
		{"a template var that can't itemize", "<vars>\nfx = \"contains('b')\"\n</vars>\n" + sysA + oth, "cc x\nbb y\n", nil, nil, nil, []string{`fails must "boolean(a) = boolean(b)"`}},
		{"a template var list that can't itemize", "<vars>\nfx = [\"contains('b')\", \"keep\"]\n</vars>\n" + sysA + oth, "cc x\nbb y\n", nil, nil, own, []string{`fails must "boolean(a) = boolean(b)"`}},
		// ... but a getter's value comes from the input, a record() may
		// replace a variable's value, and so may the parse's vars.
		{"a getter", "<vars>\nfx = \"gethostname\"\n</vars>\n" + sysA + oth, "cc x\nbb y\n", nil, nil, nil, []string{undecided}},
		{"a template var a record() may replace", "<vars>\nfx = \"contains('b')\"\n</vars>\n" + rec + sysA + oth, "ff " + fx + "\ncc x\nbb y\n", nil, nil, own, []string{undecided}},
		{"a template var the parse's vars replace", "<vars>\nfx = \"contains('b')\"\n</vars>\n" + sysA + oth, "cc x\nbb y\n", gottp.Vars{"fx": fx}, nil, nil, []string{undecided}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := gottp.CompileTemplate(tc.tpl)
			if err != nil {
				t.Fatal(err)
			}
			res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": tc.in}, tc.pv, &gottp.ParseOptions{Vars: tc.ov, Functions: tc.fns, YANGModules: &gottp.YANGModules{Modules: mods}})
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
			bad := len(got) != len(tc.want)
			for i, g := range got {
				bad = bad || i < len(tc.want) && !strings.Contains(g, tc.want[i]) || strings.Contains(g, "fails must") && !strings.Contains(tc.want[i], "fails must")
			}
			if bad {
				t.Errorf("findings:\n  %s\nwant, in order:\n  %s\noutput: %v", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "), res.Data)
			}
		})
	}
}

// With per_template results a group's records from several inputs merge
// into one node: one input holding a, another b, is valid output, and the
// must stays undecided. With per_input results each input's output is its
// own, so each fails.
func TestYANGMustAbsentSeveralInputs(t *testing.T) {
	mods := map[string]string{"mx": mxMod}
	const group = `<group name="sys**" yang="mx:sys">
aa {{ a | _start_ }}
bb {{ b | _start_ }}
</group>`
	in := gottp.Inputs{"in1": "aa x\n", "in2": "bb y\n"}
	for _, tc := range []struct {
		name, tpl string
		want      []string
	}{
		{"per_template", `<template results="per_template">` + group + `</template>`, []string{
			`W sys**  The record (mx:sys) has must "boolean(a) = boolean(b)", which gottp can't decide here`}},
		{"per_input", group, []string{
			`E sys**  The record (mx:sys) fails must "boolean(a) = boolean(b)": a and b or neither @in1:1`,
			`E sys**  The record (mx:sys) fails must "boolean(a) = boolean(b)": a and b or neither @in2:1`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := govFindingsIn(t, tc.tpl, in, mods)
			bad := len(got) != len(tc.want)
			for i := 0; !bad && i < len(got); i++ {
				bad = !strings.HasPrefix(got[i], tc.want[i])
			}
			if bad {
				t.Errorf("findings:\n  %s\nwant, in order:\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}
