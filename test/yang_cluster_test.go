package test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/internal/yang"
)

// End-to-end tests of #51, #123, #170, #171, #183 and #185 against
// testdata/yang/t-ifs.yang.

func parseIfs(t *testing.T, template string, inputs gottp.Inputs, sourceMap bool) map[string]*yang.ValidationResult {
	t.Helper()
	return parseIfsWith(t, template, inputs, &gottp.ParseOptions{EnableSourceMap: sourceMap})
}

// parseIfsWith is parseIfs with options, to which it adds t-ifs.yang.
func parseIfsWith(t *testing.T, template string, inputs gottp.Inputs, opts *gottp.ParseOptions) map[string]*yang.ValidationResult {
	t.Helper()
	ct, err := gottp.CompileTemplate(template)
	if err != nil {
		t.Fatal(err)
	}
	opts.YANGModules = &gottp.YANGModules{Files: []string{filepath.Join("testdata", "yang", "t-ifs.yang")}}
	res, err := ct.ParseWithValidation(inputs, nil, opts)
	if err != nil {
		t.Fatalf("ParseWithValidation: %v", err)
	}
	return res.ValidationResults
}

// errorLines describes vr's errors as "field: message".
func errorLines(vr *yang.ValidationResult) []string {
	var out []string
	for _, e := range vr.Errors {
		out = append(out, e.Field+": "+e.Message)
	}
	return out
}

func wantErrors(t *testing.T, vr *yang.ValidationResult, want ...string) {
	t.Helper()
	if vr == nil {
		t.Fatal("no validation result")
	}
	got := errorLines(vr)
	if vr.Valid != (len(want) == 0) || !reflect.DeepEqual(got, want) && !(len(got) == 0 && len(want) == 0) {
		t.Errorf("Valid=%v errors:\n  %s\nwant:\n  %s", vr.Valid, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// keyWarnings describes vr's warnings about missing list keys as
// "field: message".
func keyWarnings(vr *yang.ValidationResult) []string {
	var out []string
	for _, w := range vr.Warnings {
		if strings.HasPrefix(w.Message, "List key ") {
			out = append(out, w.Field+": "+w.Message)
		}
	}
	return out
}

// #171: each record of a list needs its keys (RFC 7950 7.8.2). A key in a
// dynamic path is validated with the record. A missing key is one warning
// per list and key, which leaves Valid as it is, unless
// YANGStrictListKeys is set.
func TestYANGListKeysRequired(t *testing.T) {
	input := gottp.Inputs{"Default_Input": "interface Gi1\n mtu 1500\ninterface Gi2\n mtu 9000\n"}
	vr := parseIfs(t, `<group name="interfaces*" yang="t-ifs:interfaces/interface">
interface {{ name }}
 mtu {{ mtu | to_int }}
</group>`, input, false)
	wantErrors(t, vr["interfaces*"])

	vr = parseIfs(t, `<group name="interfaces.{{ name }}" yang="t-ifs:interfaces/interface">
interface {{ name }}
 mtu {{ mtu | to_int }}
</group>`, input, false)
	wantErrors(t, vr["interfaces.{{ name }}"])

	vr = parseIfs(t, `<group name="interfaces*" yang="t-ifs:interfaces/interface">
interface {{ ifname }}
 mtu {{ mtu | to_int }}
</group>`, input, false)
	wantErrors(t, vr["interfaces*"])
	want := []string{"name: List key 'name' is missing in 2 of 2 items (first: item 0); YANG requires it in instance data"}
	if got := keyWarnings(vr["interfaces*"]); !reflect.DeepEqual(got, want) {
		t.Errorf("warnings %q, want %q", got, want)
	}
}

// A missing list key is an error per entry with YANGStrictListKeys.
func TestYANGStrictListKeys(t *testing.T) {
	input := gottp.Inputs{"Default_Input": "interface Gi1\n mtu 1500\ninterface Gi2\n mtu 9000\n"}
	tpl := `<group name="interfaces*" yang="t-ifs:interfaces/interface">
interface {{ ifname }}
 mtu {{ mtu | to_int }}
</group>`
	vr := parseIfsWith(t, tpl, input, &gottp.ParseOptions{YANGStrictListKeys: true})
	wantErrors(t, vr["interfaces*"],
		"name: List key 'name' is missing in item 0",
		"name: List key 'name' is missing in item 1")
	if got := keyWarnings(vr["interfaces*"]); len(got) != 0 {
		t.Errorf("unexpected key warnings %q", got)
	}

	// Records that have their key pass either way.
	vr = parseIfsWith(t, `<group name="interfaces*" yang="t-ifs:interfaces/interface">
interface {{ name }}
</group>`, input, &gottp.ParseOptions{YANGStrictListKeys: true})
	wantErrors(t, vr["interfaces*"])
}

// The missing key warning counts the entries of every input, and of a
// list inside the records, in one warning per list and key.
func TestYANGListKeyWarningAggregated(t *testing.T) {
	var a, b strings.Builder
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&a, "interface Gi%d\n mtu 1500\n", i)
	}
	b.WriteString("interface Gi1\n mtu 1500\n")
	tpl := `<group name="interfaces*" yang="t-ifs:interfaces/interface">
interface {{ ifname }}
 mtu {{ mtu | to_int }}
</group>`
	vr := parseIfs(t, tpl, gottp.Inputs{"a": a.String(), "b": b.String()}, false)
	wantErrors(t, vr["interfaces*"])
	want := []string{"name: List key 'name' is missing in 501 of 501 items (first: item 0); YANG requires it in instance data"}
	if got := keyWarnings(vr["interfaces*"]); !reflect.DeepEqual(got, want) {
		t.Errorf("warnings %q, want %q", got, want)
	}

	// Only some records miss the key: the count says how many, and the
	// first names the first of them.
	vr = parseIfs(t, `<group name="interfaces*" yang="t-ifs:interfaces/interface">
interface {{ name }}
port {{ ifname | _start_ }}
 mtu {{ mtu | to_int }}
</group>`, gottp.Inputs{"Default_Input": "interface Gi1\n mtu 1500\nport P2\n mtu 1500\ninterface Gi3\n mtu 1500\nport P4\n mtu 1500\n"}, false)
	wantErrors(t, vr["interfaces*"])
	want = []string{"name: List key 'name' is missing in 2 of 4 items (first: item 1); YANG requires it in instance data"}
	if got := keyWarnings(vr["interfaces*"]); !reflect.DeepEqual(got, want) {
		t.Errorf("warnings %q, want %q", got, want)
	}
}

// #171: max-elements of a leaf-list in a record (RFC 7950 7.7.6).
func TestYANGMaxElements(t *testing.T) {
	tpl := `<group name="interfaces*" yang="t-ifs:interfaces/interface">
interface {{ name }}
 vlans {{ vlans | split(",") }}
</group>`
	vr := parseIfs(t, tpl, gottp.Inputs{"Default_Input": "interface Gi1\n vlans 1,2,3,4\n"}, false)
	wantErrors(t, vr["interfaces*"])
	vr = parseIfs(t, tpl, gottp.Inputs{"Default_Input": "interface Gi1\n vlans 1,2,3,4,5\n"}, false)
	wantErrors(t, vr["interfaces*"], "vlans: Field 'vlans' has 5 entries, more than max-elements 4 in item 0")
}

// #170: a non-presence container exists whenever its parent does, so a
// record without it misses its mandatory leaves (RFC 7950 7.5.1, 7.6.5).
func TestYANGMandatoryLeafInAbsentContainer(t *testing.T) {
	input := gottp.Inputs{"Default_Input": "port P1\n oper up\nport P2\n"}
	vr := parseIfs(t, `<group name="ports*" yang="t-ifs:ports/port">
port {{ name }}
</group>`, input, false)
	wantErrors(t, vr["ports*"],
		"oper: Required field 'state/oper' is missing in item 0",
		"oper: Required field 'state/oper' is missing in item 1")
	if p := vr["ports*"].Errors[0].Path; p != "t-ifs:ports/port/state" {
		t.Errorf("error path %q, want t-ifs:ports/port/state", p)
	}

	// With a child group for the container, only the port without it
	// fails.
	vr = parseIfs(t, `<group name="ports*" yang="t-ifs:ports/port">
port {{ name }}
 <group name="state">
 oper {{ oper }}
 </group>
</group>`, input, false)
	wantErrors(t, vr["ports*"], "oper: Required field 'state/oper' is missing in item 1")
}

// #123: a union member's range decides whether a number is of that member
// type (RFC 7950 9.12).
func TestYANGUnionMemberRange(t *testing.T) {
	tpl := `<group name="interfaces*" yang="t-ifs:interfaces/interface">
interface {{ name }}
 speed {{ speed | to_int }}
</group>`
	vr := parseIfs(t, tpl, gottp.Inputs{"Default_Input": "interface Gi1\n speed 1000\ninterface Gi2\n speed auto\n"}, false)
	wantErrors(t, vr["interfaces*"])
	vr = parseIfs(t, tpl, gottp.Inputs{"Default_Input": "interface Gi1\n speed 5\n"}, false)
	wantErrors(t, vr["interfaces*"], "speed: Field 'speed' has invalid value 5 in item 0, expected a value of one of the union member types")
}

// #183: YANG validates the record an itemized value came from as it was
// parsed.
func TestYANGValidatesItemizedRecordsAsParsed(t *testing.T) {
	input := gottp.Inputs{"Default_Input": "CPU 3 load 5\nCPU 3 load 900\n"}
	for _, tc := range []struct{ name, group, children string }{
		{"itemize", `<group name="cpu" yang="t-ifs:cpus/cpu" itemize="load">`, ""},
		{"itemize with a path", `<group name="cpu" yang="t-ifs:cpus/cpu" itemize="load, loads">`, ""},
		{"itemize in a group with children", `<group name="cpu" yang="t-ifs:cpus/cpu" itemize="load">`, "<group name=\"x\">\nx {{ x }}\n</group>\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tpl := tc.group + "\nCPU {{ id | to_int }} load {{ load | to_int }}\n" + tc.children + "</group>"
			vrs := parseIfs(t, tpl, input, false)
			if len(vrs) != 1 {
				t.Fatalf("want one result, got %v", vrs)
			}
			for _, vr := range vrs {
				want := []string{"load: Field 'load' value is out of range in item 1"}
				if !strings.Contains(tc.group, ",") {
					// Without a path the output holds the itemized
					// values where the list's entries are (#958).
					want = append(want, ": 'cpu[0]' in the output of input 'Default_Input' is 5, not a record, where YANG has an entry of the list 'cpu' there, saved by group 'cpu'",
						": 'cpu[1]' in the output of input 'Default_Input' is 900, not a record, where YANG has an entry of the list 'cpu' there, saved by group 'cpu'")
				}
				wantErrors(t, vr, want...)
			}
		})
	}
}

// #704 (was #183's): a "**" path is validated by its merged result, as
// saved: a value the merge dropped (the later record's; TTP keeps the
// first) is not judged, and a value the result keeps is.
func TestYANGValidatesMergedResultAsSaved(t *testing.T) {
	for _, tc := range []struct{ name, group, children string }{
		{"merge", `<group name="cpu**" yang="t-ifs:cpus/cpu">`, ""},
		{"merge into a dynamic path", `<group name="cpu.{{ id }}**" yang="t-ifs:cpus/cpu">`, ""},
		{"merge in a group with children", `<group name="cpu**" yang="t-ifs:cpus/cpu">`, "<group name=\"x\">\nx {{ x }}\n</group>\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tpl := tc.group + "\nCPU {{ id | to_int }} load {{ load | to_int }}\n" + tc.children + "</group>"
			for _, c := range []struct {
				in   string
				want []string
			}{
				{"CPU 3 load 5\nCPU 3 load 900\n", nil},
				{"CPU 3 load 900\nCPU 3 load 5\n", []string{"load: Field 'load' value is out of range"}},
			} {
				vrs := parseIfs(t, tpl, gottp.Inputs{"Default_Input": c.in}, false)
				if len(vrs) != 1 {
					t.Fatalf("want one result, got %v", vrs)
				}
				for _, vr := range vrs {
					wantErrors(t, vr, c.want...)
				}
			}
		})
	}

	// The merged result keeps the first value, as in TTP.
	ct, err := gottp.CompileTemplate("<group name=\"cpu**\" yang=\"t-ifs:cpus/cpu\">\nCPU {{ id | to_int }} load {{ load | to_int }}\n</group>")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ct.ParseWithValidation(gottp.Inputs{"Default_Input": "CPU 3 load 5\nCPU 3 load 900\n"}, nil, &gottp.ParseOptions{YANGModules: &gottp.YANGModules{Files: []string{filepath.Join("testdata", "yang", "t-ifs.yang")}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(res.Data); string(got) != `[{"cpu":{"id":3,"load":5}}]` {
		t.Errorf("data %s", got)
	}
}

// #183: the map a "**" path merges records into is validated with what
// their child groups save into it (#704), and an itemized record of a group with
// children, whose child data has nowhere to go, only for the fields it
// holds.
func TestYANGRecordsAsParsedKeepChildData(t *testing.T) {
	groups := []struct{ name, group string }{
		{"merge", `<group name="port**" yang="t-ifs:ports/port">`},
		{"merge into a dynamic path", `<group name="port.{{ name }}**" yang="t-ifs:ports/port">`},
		{"itemize", `<group name="port" yang="t-ifs:ports/port" itemize="name">`},
		{"itemize with a path", `<group name="port" yang="t-ifs:ports/port" itemize="name, names">`},
	}
	children := "\nport {{ name }}\n <group name=\"state\">\n oper {{ oper }}\n mtu {{ mtu | to_int }}\n </group>\n</group>"
	for _, tc := range groups {
		t.Run(tc.name, func(t *testing.T) {
			// state holds the mandatory oper.
			for _, in := range []string{"port P1\n oper up\n", "port P1\n oper up\nport P2\n oper down\n"} {
				vrs := parseIfs(t, tc.group+children, gottp.Inputs{"Default_Input": in}, false)
				if len(vrs) != 1 {
					t.Fatalf("want one result, got %v", vrs)
				}
				var want []string
				if tc.name == "merge" && strings.Contains(in, "P2") {
					// port** merges both ports into one entry, whose
					// state is then a list of two: the schema has a
					// container there (#682). The merged result is
					// validated once, as one map (#704).
					want = append(want, "state: Field 'state' is a container, which holds one instance, but its value is a list of 2 entries")
				}
				if tc.name == "itemize" {
					// The output holds the itemized names where the list's
					// entries are (#958).
					want = append(want, ": 'port[0]' in the output of input 'Default_Input' is \"P1\", not a record, where YANG has an entry of the list 'port' there, saved by group 'port'")
					if strings.Contains(in, "P2") {
						want = append(want, ": 'port[1]' in the output of input 'Default_Input' is \"P2\", not a record, where YANG has an entry of the list 'port' there, saved by group 'port'")
					}
				}
				for _, vr := range vrs {
					wantErrors(t, vr, want...)
				}
			}
		})
	}

	// The child data is type-checked with the merged result, one map.
	for _, tc := range groups[:2] {
		vrs := parseIfs(t, tc.group+children, gottp.Inputs{"Default_Input": "port P1\n oper up\n mtu 10\n"}, false)
		for _, vr := range vrs {
			wantErrors(t, vr, "mtu: Field 'mtu' value is out of range")
		}
	}

	// An itemized record is checked for the fields it holds.
	vrs := parseIfs(t, `<group name="cpu" yang="t-ifs:cpus/cpu" itemize="id">
CPU {{ id | to_int }} load {{ load | to_int }}
 <group name="extra">
 x {{ x }}
 </group>
</group>`, gottp.Inputs{"Default_Input": "CPU 3 load 900\n x 1\n"}, false)
	wantErrors(t, vrs["cpu"], "load: Field 'load' value is out of range in item 0",
		": 'cpu[0]' in the output of input 'Default_Input' is 3, not a record, where YANG has an entry of the list 'cpu' there, saved by group 'cpu'") // #958
}

// #51: with source maps on, an error has the input line and column of
// its field (1-based), or of its record's first line when the field has no
// position of its own.
func TestYANGErrorPositions(t *testing.T) {
	tpl := `<group name="interfaces*" yang="t-ifs:interfaces/interface">
interface {{ name }}
 mtu {{ mtu | to_int }}
 extra {{ extra }}
</group>
<group name="ports*" yang="t-ifs:ports/port">
port {{ name }}
</group>`
	inputs := gottp.Inputs{"Default_Input": "interface Gi1\n mtu 1500\ninterface Gi2\n mtu 99999\n extra x\nport P1\n"}
	pos := func(e *yang.ValidationError) string {
		return fmt.Sprintf("%s %s:%d:%d", e.Field, e.Input, e.Line, e.Column)
	}
	vrs := parseIfs(t, tpl, inputs, true)
	if got, want := pos(vrs["interfaces*"].Errors[0]), "mtu Default_Input:4:6"; got != want {
		t.Errorf("mtu error at %s, want %s", got, want)
	}
	if got, want := pos(vrs["interfaces*"].Warnings[0]), "extra Default_Input:5:8"; got != want {
		t.Errorf("extra warning at %s, want %s", got, want)
	}
	if got, want := pos(vrs["ports*"].Errors[0]), "oper Default_Input:6:1"; got != want {
		t.Errorf("oper error at %s, want %s (the record's line)", got, want)
	}

	// Without source maps the positions are not known.
	vrs = parseIfs(t, tpl, inputs, false)
	for _, e := range append(vrs["interfaces*"].Errors, vrs["ports*"].Errors...) {
		if e.Line != 0 || e.Column != 0 || e.Input != "" {
			t.Errorf("%s has a position without source maps", pos(e))
		}
	}
}

// #185: the same parse gives the same validation results, in the same
// order, every time.
func TestYANGResultsStable(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&b, "interface Gi%d a%d b%d c%d d%d mtu %d\n", i, i, i, i, i, 60+i)
	}
	tpl := `<group name="interfaces*" yang="t-ifs:interfaces/interface">
interface {{ name }} {{ f1 }} {{ f2 }} {{ f3 }} {{ f4 }} mtu {{ mtu | to_int }}
</group>`
	first, _ := json.Marshal(parseIfs(t, tpl, gottp.Inputs{"Default_Input": b.String()}, false))
	for run := 0; run < 20; run++ {
		again, _ := json.Marshal(parseIfs(t, tpl, gottp.Inputs{"Default_Input": b.String()}, false))
		if string(again) != string(first) {
			t.Fatalf("run %d differs:\n%s\nvs\n%s", run, again, first)
		}
	}
}
