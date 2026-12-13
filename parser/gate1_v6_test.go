package parser_test

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// Version 6 of the template allowlist: mac_eui directly after the MAC
// pattern (#869), and notequal("HDR") under the ignored-header-text
// condition (#807).

const generatedV6 = "  generator: heuristic\n  allowlist_version: 6\n"

// macSample writes one MAC in each of the MAC pattern's forms.
const macSample = `mac 0207.1122.7A73 vlan 10 port Gi0/1
mac 02-07-11-22-7A-74 vlan 20 port Gi0/2
mac 02:07:11:22:7a:75 vlan 30 port Gi0/3
`

func macTemplate(mac string) string {
	return "<group name=\"macs*\">\nmac {{ " + mac + " }} vlan {{ vlan | DIGIT | to_int }} port {{ port | re(\"Gi\\S+\") }}\n</group>\n"
}

func TestGate1V6MacEUI(t *testing.T) {
	samples := map[string]string{"s1": macSample}
	t.Run("directly after MAC", func(t *testing.T) {
		res := gate1(t, generatedV6, macTemplate("mac | MAC | mac_eui"), samples)
		wantPass(t, res)
		if res.AllowlistVersion != 6 || len(res.Warnings) > 0 {
			t.Errorf("version %d, warnings: %s", res.AllowlistVersion, describe(res.Warnings))
		}
	})
	t.Run("directly after MAC, then an allowed function", func(t *testing.T) {
		wantPass(t, gate1(t, generatedV6, macTemplate("mac | MAC | mac_eui | to_list"), samples))
	})
	t.Run("after an indicator and MAC", func(t *testing.T) {
		wantPass(t, gate1(t, generatedV6, macTemplate("mac | _start_ | MAC | mac_eui"), samples))
	})
	breaches := map[string]string{
		"without MAC":               "mac | mac_eui",
		"with WORD":                 "mac | WORD | mac_eui",
		"after re()":                `mac | re("[0-9a-fA-F.:-]+") | mac_eui`,
		"after another function":    "mac | MAC | to_list | mac_eui",
		"before MAC":                "mac | mac_eui | MAC",
		"twice":                     "mac | MAC | mac_eui | mac_eui",
		"MAC with a second pattern": "mac | WORD | MAC | mac_eui",
		"MAC then another pattern":  "mac | MAC | WORD | mac_eui",
		"MAC then re()":             `mac | MAC | re("[0-9a-fA-F.:-]+") | mac_eui`,
	}
	for name, v := range breaches {
		t.Run("breach "+name, func(t *testing.T) {
			wantBreach(t, gate1(t, generatedV6, macTemplate(v), samples), "mac_eui is allowed only directly after the MAC pattern")
		})
	}
	t.Run("a breach under version 5", func(t *testing.T) {
		res := gate1(t, generatedV5, macTemplate("mac | MAC | mac_eui"), samples)
		wantBreach(t, res, "mac_eui is not on the template allowlist")
		if res.AllowlistVersion != 5 {
			t.Errorf("version %d, want 5", res.AllowlistVersion)
		}
	})
	t.Run("a warning for a human-made template", func(t *testing.T) {
		res := gate1(t, humanMade, macTemplate("mac | WORD | mac_eui"), samples)
		wantPass(t, res)
		if got := rules(res.Warnings); !reflect.DeepEqual(got, []string{parser.RuleAllowlist}) {
			t.Errorf("warnings = %v, want [%s]", got, parser.RuleAllowlist)
		}
	})
	t.Run("the output is the reformatted MAC", func(t *testing.T) {
		p := gateParser(t, generatedV6, macTemplate("mac | MAC | mac_eui"), samples)
		res, err := p.Parse("s1", []byte(macSample), nil)
		if err != nil {
			t.Fatal(err)
		}
		var out any
		if err := json.Unmarshal(res.Output, &out); err != nil {
			t.Fatal(err)
		}
		got := macsOf(t, out)
		want := []string{"02:07:11:22:7a:73", "02:07:11:22:7a:74", "02:07:11:22:7a:75"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("macs %v, want %v", got, want)
		}
	})
}

// The gate 1 checks that compare a value with the sample's text read the
// text the variable captured, not the reformatted value: mac_eui changes
// neither which digits are captured nor where.
func TestGate1V6MacEUISampleChecks(t *testing.T) {
	t.Run("uncaptured digits", func(t *testing.T) {
		// Each MAC's digits are captured: no finding, as without mac_eui.
		for _, v := range []string{"mac | MAC", "mac | MAC | mac_eui"} {
			if res := gate1(t, generatedV6, macTemplate(v), map[string]string{"s1": macSample}); !res.Passed {
				t.Errorf("%s: %s", v, describe(res.Failures))
			}
		}
	})
	t.Run("an uncaptured digit is still found", func(t *testing.T) {
		// The line's literal "mac" is followed by a token mac_eui never
		// sees: its digits are still reported.
		tmpl := "<group name=\"macs*\">\nmac {{ mac | MAC | mac_eui }} vlan {{ vlan | DIGIT | to_int }} port Gi0/1\n</group>\n"
		res := gate1(t, generatedV6, tmpl, map[string]string{"s1": "mac 0207.1122.7A73 vlan 10 port Gi0/1\n"})
		fs := wantFail(t, res, parser.RuleUncapturedDigits)
		if !strings.Contains(fs[0].Message, `"Gi0/1"`) {
			t.Errorf("want Gi0/1 reported, got:\n%s", describe(fs))
		}
	})
	t.Run("a dropped value names the captured text", func(t *testing.T) {
		// Two MAC lines in one record: the second never reaches the
		// output (rule 8), whatever mac_eui made of it.
		tmpl := "<group name=\"macs*\">\nport {{ port | re(\"Gi\\S+\") | _start_ }}\n mac {{ mac | MAC | mac_eui }}\n</group>\n"
		res := gate1(t, generatedV6, tmpl, map[string]string{"s1": "port Gi0/1\n mac 0207.1122.7A73\n mac 0207.1122.7A74\n"})
		fs := wantFail(t, res, parser.RuleDroppedMatch)
		if !reflect.DeepEqual(fs[0].Lines, []int{3}) {
			t.Errorf("want line 3, got:\n%s", describe(fs))
		}
	})
}

// macsOf is the mac of each record of a macTemplate parse, in order.
func macsOf(t *testing.T, out any) []string {
	t.Helper()
	var got []string
	walk := func(v any) {}
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			if m, ok := x["mac"].(string); ok {
				got = append(got, m)
				return
			}
			for _, k := range slices.Sorted(maps.Keys(x)) {
				walk(x[k])
			}
		}
	}
	walk(out)
	return got
}

const macModule = "example-os-1-2-3-a-show-interfaces-brief"

func macSchema(macType string) string {
	return `module ` + macModule + ` {
  yang-version 1.1;
  namespace "urn:gottp:parser:example-os:1-2-3-a:show-interfaces-brief";
  prefix sib;
  revision 2026-12-01;
  container macs {
    config false;
    list mac {
      key mac;
      leaf mac { type ` + macType + ` }
      leaf vlan { type uint16; }
      leaf port { type string; }
    }
  }
}
`
}

func macBound(mac string) string {
	return strings.Replace(macTemplate(mac), `<group name="macs*">`, `<group name="mac*" yang="`+macModule+`:macs/mac">`, 1)
}

// Gate 2 locates a finding on a mac_eui value at the sample line that
// captured it, as it does for any value.
func TestGate2V6MacEUI(t *testing.T) {
	eui := `string { pattern '[0-9a-f]{2}(:[0-9a-f]{2}){5}'; }`
	t.Run("passes", func(t *testing.T) {
		res := gate2(t, fixture{provenance: generatedV6, template: macBound("mac | MAC | mac_eui"), schema: macSchema(eui), samples: map[string]string{"s1": macSample}})
		if !res.Passed {
			t.Fatalf("want pass, got:\n%s", describe(res.Failures))
		}
	})
	t.Run("a bad value at its line", func(t *testing.T) {
		upper := `string { pattern '[0-9A-F]{2}(:[0-9A-F]{2}){5}'; }`
		res := gate2(t, fixture{provenance: generatedV6, template: macBound("mac | MAC | mac_eui"), schema: macSchema(upper), samples: map[string]string{"s1": macSample}})
		var lines []int
		for _, f := range wantGate2Fail(t, res, parser.RuleYANGError) {
			lines = append(lines, f.Lines...)
		}
		slices.Sort(lines)
		if !reflect.DeepEqual(lines, []int{1, 2, 3}) {
			t.Errorf("want lines 1, 2 and 3, got:\n%s", describe(res.Failures))
		}
	})
	t.Run("a repeated key at its line", func(t *testing.T) {
		// Two forms of one MAC: the same key after mac_eui, a repeated key
		// (a warning) at the line that repeats it.
		sample := macSample + "mac 0207.1122.7a73 vlan 40 port Gi0/4\n"
		res := gate2(t, fixture{provenance: generatedV6, template: macBound("mac | MAC | mac_eui"), schema: macSchema(eui), samples: map[string]string{"s1": sample}})
		fs := wantGate2Fail(t, res, parser.RuleYANGWarning)
		var lines []int
		for _, f := range fs {
			lines = append(lines, f.Lines...)
		}
		if !reflect.DeepEqual(lines, []int{4}) {
			t.Errorf("want the repeat at line 4, got:\n%s", describe(fs))
		}
	})
}

// A table whose first column is a plain word: without a filter, the data
// row also matches the header line (tableSample, voidHeader).
const tableNotequal = voidHeader + `<group name="interfaces*">
{{ interface | notequal("Interface") }} {{ ip }} {{ ok }} {{ method }} {{ status }} {{ protocol }}
</group>
`

func TestGate1V6Notequal(t *testing.T) {
	samples := map[string]string{"edge-1": tableSample}
	t.Run("a header in an ignored line", func(t *testing.T) {
		res := gate1(t, generatedV6, tableNotequal, samples)
		wantPass(t, res)
		if res.AllowlistVersion != 6 || len(res.Warnings) > 0 {
			t.Errorf("version %d, warnings: %s", res.AllowlistVersion, describe(res.Warnings))
		}
	})
	t.Run("a header with a regex metacharacter", func(t *testing.T) {
		// notequal compares text, never a regex: "OK?" is plain text.
		tmpl := strings.Replace(tableNotequal, `{{ interface | notequal("Interface") }}`, `{{ interface }}`, 1)
		tmpl = strings.Replace(tmpl, `{{ ok }}`, `{{ ok | notequal("OK?") }}`, 1)
		wantPass(t, gate1(t, generatedV6, tmpl, samples))
	})
	t.Run("a header in one sample's ignored line", func(t *testing.T) {
		noHeader := strings.SplitN(tableSample, "\n", 2)[1]
		wantPass(t, gate1(t, generatedV6, tableNotequal, map[string]string{"edge-1": tableSample, "edge-2": noHeader}))
	})
	t.Run("a text in no ignored line", func(t *testing.T) {
		tmpl := strings.Replace(tableTyped, "{{ interface }}", `{{ interface | notequal("Loopback") }}`, 1)
		fs := wantFail(t, gate1(t, generatedV6, tmpl, samples), parser.RuleAllowlist)
		if fs[0].TemplateLine != 5 || !strings.Contains(fs[0].Message, `notequal("Loopback") is allowed only to drop a header a void group ignores`) {
			t.Errorf("want a notequal breach on template line 5, got:\n%s", describe(fs))
		}
	})
	t.Run("a header no void group ignores", func(t *testing.T) {
		// Data text: the data lines are no ignored lines.
		tmpl := strings.Replace(tableTyped, "{{ interface }}", `{{ interface | notequal("GigabitEthernet0/0") }}`, 1)
		wantBreach(t, gate1(t, generatedV6, tmpl, samples), `notequal("GigabitEthernet0/0") is allowed only to drop a header a void group ignores`)
	})
	breaches := map[string]string{
		"unquoted":       `{{ interface | notequal(Interface) }}`,
		"a number":       `{{ interface | notequal(1) }}`,
		"two arguments":  `{{ interface | notequal("Interface", "Port") }}`,
		"an empty text":  `{{ interface | notequal("") }}`,
		"an outer space": `{{ interface | notequal(" Interface") }}`,
		"a double space": `{{ interface | notequal("Interface  IP") }}`,
		"a keyword":      `{{ interface | notequal(value="Interface") }}`,
		"no argument":    `{{ interface | notequal }}`,
	}
	for name, v := range breaches {
		t.Run("breach "+name, func(t *testing.T) {
			tmpl := strings.Replace(tableTyped, "{{ interface }}", v, 1)
			wantBreach(t, gate1(t, generatedV6, tmpl, samples), "notequal needs one quoted header text argument")
		})
	}
	t.Run("in a void group", func(t *testing.T) {
		tmpl := tableTyped + "<group void=\"\">\n{{ ignore(\"-+\") | notequal(\"Interface\") }}\n</group>\n"
		wantBreach(t, gate1(t, generatedV6, tmpl, samples), "notequal is allowed only on a data-group variable")
	})
	t.Run("a <vars> name", func(t *testing.T) {
		// A quoted argument naming a <vars> variable is that variable's
		// value: a breach, as for exclude.
		row := `{{ name | notequal("X") }} is {{ state | re("STATE") }}`
		tmpl := stateTemplate("STATE = \"up|down|administratively down\"\nX = \"Gi0/9\"", row)
		wantBreach(t, gate1(t, generatedV6, tmpl, map[string]string{"s": stateSample}), "reads a <vars> variable")
	})
	t.Run("a breach under version 5", func(t *testing.T) {
		res := gate1(t, generatedV5, tableNotequal, samples)
		wantBreach(t, res, "notequal is not on the template allowlist")
		if res.AllowlistVersion != 5 {
			t.Errorf("version %d, want 5", res.AllowlistVersion)
		}
	})
	t.Run("a warning for a human-made template", func(t *testing.T) {
		tmpl := strings.Replace(tableTyped, "{{ interface }}", `{{ interface | notequal("Loopback") }}`, 1)
		res := gate1(t, humanMade, tmpl, samples)
		wantPass(t, res)
		if got := rules(res.Warnings); !reflect.DeepEqual(got, []string{parser.RuleAllowlist}) {
			t.Errorf("warnings = %v, want [%s]", got, parser.RuleAllowlist)
		}
	})
}

// Safety net: a real data line whose cell is the header text is dropped by
// notequal, so no record holds it: it must show as an unmatched line and
// fail gate 1, never vanish from the output.
func TestGate1V6NotequalSafetyNet(t *testing.T) {
	t.Run("a table row", func(t *testing.T) {
		sample := tableSample + "Interface              203.0.113.1     YES NVRAM  up        up\n"
		fs := wantFail(t, gate1(t, generatedV6, tableNotequal, map[string]string{"edge-1": sample}), parser.RuleUnmatchedLine)
		if len(fs) != 1 || !reflect.DeepEqual(fs[0].Lines, []int{5}) || fs[0].Sample != "edge-1" {
			t.Errorf("want sample edge-1 line 5 unmatched, got:\n%s", describe(fs))
		}
	})
	t.Run("a record's start line", func(t *testing.T) {
		// A data line "Port" (line 4) the void group also ignores:
		// notequal drops it as the start of a record, and its child line
		// (line 5) is left unmatched, so gate 1 sees the loss.
		tmpl := `<group void="">
Port {{ _start_ }}
</group>
<group name="ports*">
{{ port | notequal("Port") | _start_ }}
 speed {{ speed | DIGIT }}
</group>
`
		sample := "Port\neth0\n speed 100\nPort\n speed 10\n"
		fs := wantFail(t, gate1(t, generatedV6, tmpl, map[string]string{"s1": sample}), parser.RuleUnmatchedLine)
		if len(fs) != 1 || !reflect.DeepEqual(fs[0].Lines, []int{5}) {
			t.Errorf("want line 5 unmatched, got:\n%s", describe(fs))
		}
	})
}

// Version 6 is version 5 plus mac_eui and notequal.
func TestAllowlistV6IsV5PlusMacEUIAndNotequal(t *testing.T) {
	v5, err := parser.TemplateAllowlist(5)
	if err != nil {
		t.Fatal(err)
	}
	v6, err := parser.TemplateAllowlist(6)
	if err != nil {
		t.Fatal(err)
	}
	if v6.Conditions["mac_eui"] != "after-mac-pattern" || v6.Conditions["notequal"] != "ignored-header-text" {
		t.Errorf("v6 conditions %v", v6.Conditions)
	}
	w := *v6
	w.Version, w.Description = v5.Version, v5.Description
	w.Functions = slices.DeleteFunc(slices.Clone(w.Functions), func(f string) bool { return f == "mac_eui" || f == "notequal" })
	w.Conditions = maps.Clone(w.Conditions)
	delete(w.Conditions, "mac_eui")
	delete(w.Conditions, "notequal")
	if !reflect.DeepEqual(&w, v5) {
		t.Errorf("v6 is more than v5 plus mac_eui and notequal:\n%+v\n%+v", &w, v5)
	}
}
