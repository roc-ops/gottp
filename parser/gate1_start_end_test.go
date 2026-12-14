package parser_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/parser"
)

// #920: one header line may be the _start_ of one group and the _end_ of
// another. Two tables are scoped by their headers: each table's group
// starts on its own header and ends on the other table's, so a row is
// read only under the header it sits under. On a header line both groups
// match, but the _end_ match ends a group and makes no record: it is no
// double match. Every sample is invented.

// scopedTables reads sensors (digits in Temp) and fans (lower-case
// Status) under their headers; each row capture reads neither header.
const scopedTables = `<group name="_">
| Sensor | Temp | {{ _start_ }}
| Fan | Status | {{ _end_ }}
<group name="sensors*">
| {{ sensor | WORD }} | {{ temp | DIGIT }} |
</group>
</group>
<group name="_">
| Fan | Status | {{ _start_ }}
| Sensor | Temp | {{ _end_ }}
<group name="fans*">
| {{ fan | WORD }} | {{ status | re("[a-z]+") }} |
</group>
</group>
`

const scopedSample = `| Sensor | Temp |
| cpu | 45 |
| psu | 30 |
| Fan | Status |
| fan1 | ok |
| fan2 | fail |
| Sensor | Temp |
| gpu | 50 |
`

// The scoped template passes: each header line opens one group and
// closes the other (sample lines 4 and 7), whether written by hand or
// by Generate.
func TestGate1StartEndSharedLinePasses(t *testing.T) {
	for _, prov := range []string{humanMade, generatedV2} {
		wantPass(t, gate1(t, prov, scopedTables, map[string]string{"s": scopedSample}))
	}
	// The other way round: the fans table first, so the first header's
	// line is the _end_ of a group that never started.
	fansFirst := "| Fan | Status |\n| fan1 | ok |\n| Sensor | Temp |\n| cpu | 45 |\n| Fan | Status |\n| fan2 | fail |\n"
	wantPass(t, gate1(t, humanMade, scopedTables, map[string]string{"s": fansFirst}))
	// A void group that ignores the line where another group ends: the
	// _end_ makes no record of the ignored line.
	voidEnd := `<group void="">
| Fan | Status | {{ _start_ }}
</group>
<group name="_">
| Sensor | Temp | {{ _start_ }}
| Fan | Status | {{ _end_ }}
<group name="sensors*">
| {{ sensor | WORD }} | {{ temp | DIGIT }} |
</group>
</group>
`
	wantPass(t, gate1(t, humanMade, voidEnd, map[string]string{"s": "| Sensor | Temp |\n| cpu | 45 |\n| Fan | Status |\n"}))
}

// A real double match still fails.
func TestGate1StartEndRealDoubleMatchFails(t *testing.T) {
	// A fans row both tables' row lines read: the sensors line's match is
	// dropped (its parent ended), but the patterns match each other's
	// lines, so an unseen row could be read by either.
	both := strings.Replace(scopedTables, `re("[a-z]+")`, `re("[a-z0-9]+")`, 1)
	sample := strings.Replace(scopedSample, "| fan2 | fail |\n", "| fan2 | fail |\n| fan3 | 12 |\n", 1)
	fs := wantFail(t, gate1(t, humanMade, both, map[string]string{"s": sample}), parser.RuleDoubleMatch)
	if len(fs) != 1 || !reflect.DeepEqual(fs[0].Lines, []int{7}) {
		t.Errorf("want one double match, on the fan3 row (sample line 7), got:\n%s", describe(fs))
	}

	// An _end_ a child row shadows: the sensors row line reads the Fan
	// header too, so TTP reads it as a sensor (start lines win over an
	// _end_) and never ends the group. The header line still fails.
	shadow := strings.Replace(scopedTables, "{{ temp | DIGIT }}", "{{ temp | WORD }}", 1)
	fs = wantFail(t, gate1(t, humanMade, shadow, map[string]string{"s": scopedSample}), parser.RuleDoubleMatch)
	if !containsLine(fs, 4) {
		t.Errorf("want a double match on the Fan header (sample line 4), got:\n%s", describe(fs))
	}

	// Two groups that both end on a line, and nothing else: unchanged, a
	// double match (no other group matches it).
	twoEnds := `<group name="a">
a {{ x | WORD }}
total {{ _end_ }}
</group>
<group name="b">
b {{ y | WORD }}
total {{ _end_ }}
</group>
`
	fs = wantFail(t, gate1(t, humanMade, twoEnds, map[string]string{"s": "a one\nb two\ntotal\n"}), parser.RuleDoubleMatch)
	if !containsLine(fs, 3) {
		t.Errorf("want a double match on the total line (sample line 3), got:\n%s", describe(fs))
	}

	// Two groups that start on one line still fail, an _end_ beside them
	// or not.
	twoStarts := scopedTables + "<group name=\"other\">\n| Fan | Status | {{ _start_ }}\n</group>\n"
	fs = wantFail(t, gate1(t, humanMade, twoStarts, map[string]string{"s": scopedSample}), parser.RuleDoubleMatch)
	if !containsLine(fs, 4) {
		t.Errorf("want a double match on the Fan header (sample line 4), got:\n%s", describe(fs))
	}
}

// The void+data fake header check still fires for every match that is no
// _end_: a data row that reads a line a void group ignores is a record of
// an ignored line, an _end_ on that line or not.
func TestGate1StartEndFakeHeaderStillFires(t *testing.T) {
	tmpl := `<group void="">
| Fan | Status | {{ _start_ }}
</group>
<group name="_">
| Sensor | Temp | {{ _start_ }}
| Fan | Status | {{ _end_ }}
<group name="sensors*">
| {{ sensor | WORD }} | {{ temp | DIGIT }} |
</group>
</group>
<group name="rows*">
| {{ a | WORD }} | {{ b | re("S[a-z]+s") }} |
</group>
`
	fs := wantFail(t, gate1(t, humanMade, tmpl, map[string]string{"s": "| Sensor | Temp |\n| cpu | 45 |\n| Fan | Status |\n"}), parser.RuleDoubleMatch)
	if len(fs) != 1 || !reflect.DeepEqual(fs[0].Lines, []int{3}) || fs[0].TemplateLine != 12 || !strings.Contains(fs[0].Message, "a void group and a data group both match this line") {
		t.Errorf("want the fake header record on sample line 3, at the rows line (template line 12), got:\n%s", describe(fs))
	}
}

func containsLine(fs []parser.Failure, n int) bool {
	for _, f := range fs {
		for _, l := range f.Lines {
			if l == n {
				return true
			}
		}
	}
	return false
}

// Python TTP reads the scoped template as gottp does: each header line
// opens one table's group and closes the other's, and an unseen row is
// read under the header it sits under only (GOTTP_PYTHON).
func TestGate1StartEndSharedLineDifferential(t *testing.T) {
	inputs := []string{
		scopedSample,
		// Unseen rows: more rows, a third header, the fans table first.
		scopedSample + "| Fan | Status |\n| fan9 | ok |\n| fan10 | absent |\n| Sensor | Temp |\n| hdd | 7 |\n",
		"| Fan | Status |\n| fan1 | ok |\n| Sensor | Temp |\n| cpu | 45 |\n| Fan | Status |\n| fan2 | fail |\n",
	}
	want := []string{
		`{"fans":[{"fan":"fan1","status":"ok"},{"fan":"fan2","status":"fail"}],"sensors":[{"sensor":"cpu","temp":"45"},{"sensor":"psu","temp":"30"},{"sensor":"gpu","temp":"50"}]}`,
		`{"fans":[{"fan":"fan1","status":"ok"},{"fan":"fan2","status":"fail"},{"fan":"fan9","status":"ok"},{"fan":"fan10","status":"absent"}],"sensors":[{"sensor":"cpu","temp":"45"},{"sensor":"psu","temp":"30"},{"sensor":"gpu","temp":"50"},{"sensor":"hdd","temp":"7"}]}`,
		`{"fans":[{"fan":"fan1","status":"ok"},{"fan":"fan2","status":"fail"}],"sensors":[{"sensor":"cpu","temp":"45"}]}`,
	}
	differential(t, scopedTables, inputs, want)
}

// differential checks that gottp and Python TTP both read tmpl's inputs
// as want.
func differential(t *testing.T, tmpl string, inputs, want []string) {
	t.Helper()
	ct, err := gottp.CompileTemplate(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	var gotGo []any
	for _, in := range inputs {
		out, err := ct.Parse(gottp.Inputs{"Default_Input": in}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		gotGo = append(gotGo, normJSON(t, out))
	}
	script := `import json, sys, logging
logging.disable(logging.CRITICAL)
from ttp import ttp
req = json.load(sys.stdin)
out = []
for d in req["inputs"]:
    p = ttp(data=d, template=req["template"])
    p.parse()
    out.append(p.result()[0][0])
print(json.dumps(out))
`
	var gotPy []any
	pythonTTP(t, script, map[string]any{"template": tmpl, "inputs": inputs}, &gotPy)
	for i := range inputs {
		w := normJSON(t, json.RawMessage(want[i]))
		if !reflect.DeepEqual(gotPy[i], w) {
			t.Errorf("input %d: Python TTP gives %s, want %s", i, mustJSON(gotPy[i]), want[i])
		}
		if !reflect.DeepEqual(gotGo[i], w) {
			t.Errorf("input %d: gottp gives %s, want %s", i, mustJSON(gotGo[i]), want[i])
		}
	}
}

// normJSON is v through JSON, so outputs compare as JSON values.
func normJSON(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	for {
		l, ok := out.([]any)
		if !ok || len(l) != 1 {
			return out
		}
		out = l[0]
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// scoped3 is scopedTables with a third table: each header line opens its
// table's group and closes the two others', one of which is not open
// (it closed at an earlier header): that _end_ does nothing.
const scoped3 = `<group name="_">
| Sensor | Temp | {{ _start_ }}
| Fan | Status | {{ _end_ }}
| Lane | Rate | {{ _end_ }}
<group name="sensors*">
| {{ sensor | WORD }} | {{ temp | DIGIT }} |
</group>
</group>
<group name="_">
| Fan | Status | {{ _start_ }}
| Sensor | Temp | {{ _end_ }}
| Lane | Rate | {{ _end_ }}
<group name="fans*">
| {{ fan | WORD }} | {{ status | re("[a-z]+") }} |
</group>
</group>
<group name="_">
| Lane | Rate | {{ _start_ }}
| Sensor | Temp | {{ _end_ }}
| Fan | Status | {{ _end_ }}
<group name="lanes*">
| {{ lane | re("[0-9/]+") }} | {{ rate | re("[0-9]+G") }} |
</group>
</group>
`

var scoped3Inputs = []string{
	"| Sensor | Temp |\n| cpu | 45 |\n| Fan | Status |\n| fan1 | ok |\n| Lane | Rate |\n| 7/1 | 25G |\n| Fan | Status |\n| fan2 | fail |\n| Sensor | Temp |\n| gpu | 50 |\n",
	"| Lane | Rate |\n| 7/1 | 25G |\n| Sensor | Temp |\n| cpu | 45 |\n| Lane | Rate |\n| 7/2 | 10G |\n| Fan | Status |\n| fan1 | ok |\n",
}

// With three tables, a header line also holds the _end_ of a group that
// is not open, which TTP drops (unused): it is no double match either,
// unless a line of its own top group matches there too.
func TestGate1StartEndThreeTables(t *testing.T) {
	for _, in := range scoped3Inputs {
		for _, prov := range []string{humanMade, generatedV2} {
			wantPass(t, gate1(t, prov, scoped3, map[string]string{"s": in}))
		}
	}
	// A sensors row line that reads the Lane header: TTP reads the header
	// as a sensor where sensors is open, and the line fails.
	shadow := strings.Replace(scoped3, "{{ temp | DIGIT }}", "{{ temp | WORD }}", 1)
	fs := wantFail(t, gate1(t, humanMade, shadow, map[string]string{"s": scoped3Inputs[1]}), parser.RuleDoubleMatch)
	if !containsLine(fs, 5) {
		t.Errorf("want a double match on the Lane header under sensors (sample line 5), got:\n%s", describe(fs))
	}
}

// Python TTP reads the three scoped tables as gottp does.
func TestGate1StartEndThreeTablesDifferential(t *testing.T) {
	want := []string{
		`{"fans":[{"fan":"fan1","status":"ok"},{"fan":"fan2","status":"fail"}],"lanes":[{"lane":"7/1","rate":"25G"}],"sensors":[{"sensor":"cpu","temp":"45"},{"sensor":"gpu","temp":"50"}]}`,
		`{"fans":[{"fan":"fan1","status":"ok"}],"lanes":[{"lane":"7/1","rate":"25G"},{"lane":"7/2","rate":"10G"}],"sensors":[{"sensor":"cpu","temp":"45"}]}`,
	}
	differential(t, scoped3, scoped3Inputs, want)
}
