package comparison

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
)

// #725: a "**" path's merge saves TTP's data.update(E); E.update(data) by
// adding only data's new keys to E. Its results, key order included, must
// be Python TTP's: E keeps its values (the first record's), gains each
// record's new fields in the record's order, after the keys its earlier
// records and their child groups put there. The inputs repeat keys and
// change values between records, at a few sizes.
func TestStaticMergeMatchesPythonTTP(t *testing.T) {
	requirePythonTTP(t)
	issue := "<group name=\"system**\">\nsys {{ name }}\n area {{ area }}\n mtu {{ mtu }}\n zone {{ zone }}\n<group name=\"{{id}}\">\n port {{ id }} {{ pname }}\n</group>\n</group>"
	review := "<group name=\"system**\">\nport {{ id }} {{ name }}\n mtu {{ mtu }}\n<group name=\"{{d}}\">\n desc {{ d }} {{ note }}\n</group>\n</group>"
	flat := "<group name=\"system**\">\nport {{ id }} {{ name }}\n mtu {{ mtu }}\n</group>"
	// Two groups merging into one map: the second finds the first's keys.
	two := "<group name=\"system**\">\nsys {{ name }}\n mtu {{ mtu }}\n</group>\n<group name=\"system**\">\nport {{ id }} {{ pname }}\n<group name=\"{{d}}\">\n desc {{ d }}\n</group>\n</group>"
	under := "<group name=\"top.{{host}}.system**\">\nsys {{ host }} {{ name }}\n mtu {{ mtu }}\n<group name=\"{{id}}\">\n port {{ id }} {{ pname }}\n</group>\n</group>"
	null := "<group name=\"system._\">\nport {{ id }} {{ name }}\n mtu {{ mtu }}\n<group name=\"{{d}}\">\n desc {{ d }}\n</group>\n</group>"
	sysInput := func(n int) string {
		var sb strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&sb, "sys s%d\n", i%3)
			if i%3 == 1 {
				// New fields, several at once, in no sorted order.
				fmt.Fprintf(&sb, " area a%d\n mtu %d\n zone z%d\n", i, 1500+i, i)
			}
			fmt.Fprintf(&sb, " port p%d x%d\n", i%4, i)
		}
		return sb.String()
	}
	portInput := func(n int) string {
		var sb strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&sb, "port p%d n%d\n", i%4, i)
			if i%3 == 2 {
				fmt.Fprintf(&sb, " mtu %d\n", 9000+i)
			}
			fmt.Fprintf(&sb, " desc d%d v%d\n", i%5, i)
		}
		return sb.String()
	}
	hostInput := func(n int) string {
		var sb strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&sb, "sys h%d s%d\n", i%2, i)
			if i%4 == 3 {
				fmt.Fprintf(&sb, " mtu %d\n", i)
			}
			fmt.Fprintf(&sb, " port p%d x%d\n", i%3, i)
		}
		return sb.String()
	}
	both := func(n int) string { return sysInput(n) + portInput(n) }
	for _, tc := range []struct {
		name, tmpl string
		input      func(int) string
	}{
		{"#725", issue, sysInput},
		{"#724 review", review, portInput},
		{"flat", flat, portInput},
		{"two groups", two, both},
		{"dynamic prefix", under, hostInput},
		{"null path", null, portInput},
	} {
		for _, n := range []int{1, 2, 5, 13, 40} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, n), func(t *testing.T) {
				data := tc.input(n)
				want := pythonOrderedJSON(t, tc.tmpl, data)
				// Python TTP's default results method (runGoTTP).
				ct, err := gottp.CompileTemplate(`<template results_method="per_input">` + tc.tmpl + `</template>`)
				if err != nil {
					t.Fatal(err)
				}
				ko := gottp.NewKeyOrder()
				res, err := ct.Parse(gottp.Inputs{"Default_Input": data}, nil, &gottp.ParseOptions{KeyOrder: ko})
				if err != nil {
					t.Fatal(err)
				}
				var got bytes.Buffer
				// Python's result() is a list of each template's results.
				writeOrderedJSON(&got, []interface{}{res}, ko)
				if got.String() != want {
					t.Errorf("gottp:\n%s\nPython TTP:\n%s", got.String(), want)
				}
			})
		}
	}
}

// pythonOrderedJSON is Python TTP's results for tmpl and data as compact
// JSON, each dict's keys in its order.
func pythonOrderedJSON(t *testing.T, tmpl, data string) string {
	t.Helper()
	in, err := json.Marshal(map[string]string{"template": tmpl, "data": data})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(pythonBin(), "-I", "-c", `import json, sys
from ttp import ttp
d = json.load(sys.stdin)
p = ttp(data=d["data"], template=d["template"])
p.parse()
sys.stdout.write(json.dumps(p.result(), separators=(",", ":"), ensure_ascii=False))`)
	cmd.Stdin = bytes.NewReader(in)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python ttp: %v\n%s", err, stderr.String())
	}
	return string(out)
}

// writeOrderedJSON writes v as compact JSON, as Python's json.dumps with
// those separators does, each map's keys in ko's order.
func writeOrderedJSON(b *bytes.Buffer, v interface{}, ko *gottp.KeyOrder) {
	switch t := v.(type) {
	case map[string]interface{}:
		b.WriteByte('{')
		for i, k := range ko.Keys(t) {
			if i > 0 {
				b.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			b.Write(kb)
			b.WriteByte(':')
			writeOrderedJSON(b, t[k], ko)
		}
		b.WriteByte('}')
	case []interface{}:
		b.WriteByte('[')
		for i, item := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			writeOrderedJSON(b, item, ko)
		}
		b.WriteByte(']')
	default:
		enc := json.NewEncoder(b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(t)
		b.Truncate(b.Len() - 1) // Encode's newline
	}
}
