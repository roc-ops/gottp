package parser_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// mergeDrops returns res's merge-dropped failures, and fails the test on
// any other failure but those in also.
func mergeDrops(t *testing.T, res *parser.Gate1Result, also ...string) []parser.Failure {
	t.Helper()
	var out []parser.Failure
	for _, f := range res.Failures {
		switch {
		case f.Rule == parser.RuleMergeDropped:
			out = append(out, f)
		case !strings.Contains(strings.Join(also, " "), f.Rule):
			t.Errorf("unexpected %s failure:\n%s", f.Rule, describe([]parser.Failure{f}))
		}
	}
	return out
}

// wantMergeDrop checks f is a merge-dropped failure at sample line line
// and template line tline whose message names the path, the kept value and
// the dropped value.
func wantMergeDrop(t *testing.T, f parser.Failure, line, tline int, path, kept, dropped string) {
	t.Helper()
	if f.Sample != "s" || !reflect.DeepEqual(f.Lines, []int{line}) || f.TemplateLine != tline {
		t.Errorf("want sample s line %d from template line %d, got:\n%s", line, tline, describe([]parser.Failure{f}))
	}
	for _, want := range []string{path, "kept " + kept, dropped} {
		if !strings.Contains(f.Message, want) {
			t.Errorf("message %q doesn't name %s", f.Message, want)
		}
	}
	if f.Fingerprint == "" {
		t.Errorf("no fingerprint: %s", describe([]parser.Failure{f}))
	}
}

// #708: a "**" path merges the group's records into one dict and keeps the
// first value of each field (TTP's result_data.update(E); E.update(...)),
// so mtu 99999 is dropped in favour of 5. Python TTP 0.10.1 saves
// {"system": {"mtu": 5}}.
func TestGate1MergeDroppedExample(t *testing.T) {
	tmpl := "<group name=\"system**\">\nmtu {{ mtu | to_int }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "mtu 5\nmtu 99999\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 2, 2, "system.mtu", "5", "99999")
}

// A "**" group under a "**" group: the second parent record merges into
// the same system dict, and its child record into the same limits dict,
// where lim 1 is kept and lim 2 dropped. host is the same in both records,
// so it stays silent. Python TTP 0.10.1 saves
// {"system": {"host": "a", "limits": {"lim": 1}}}.
func TestGate1MergeDroppedNested(t *testing.T) {
	tmpl := "<group name=\"system**\">\nhost {{ host }}\n<group name=\"limits**\">\n lim {{ lim | to_int }}\n</group>\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "host a\n lim 1\nhost a\n lim 2\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 4, 4, "system.limits.lim", "1", "2")
}

// Three records merge; only the third holds a value that differs from the
// one kept, and only that field of it is reported.
func TestGate1MergeDroppedOnlyTheConflict(t *testing.T) {
	tmpl := "<group name=\"system**\">\nrec {{ name }} {{ mtu | to_int }} {{ speed }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "rec a 5 fast\nrec a 5 fast\nrec a 6 fast\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 3, 2, "system.mtu", "5", "6")
	for _, other := range []string{"name", "speed", "fast"} {
		if strings.Contains(fs[0].Message, other) {
			t.Errorf("message %q names %s, which was the same in every record", fs[0].Message, other)
		}
	}
}

// Identical repeats, a path without "**" and a "**" dict per parent record
// (each parent has its own) drop nothing that differs: no failure.
func TestGate1MergeDroppedSilent(t *testing.T) {
	for name, c := range map[string]struct{ tmpl, sample string }{
		"equal values": {"<group name=\"system**\">\nmtu {{ mtu | to_int }}\n</group>\n", "mtu 5\nmtu 5\n"},
		"no **":        {"<group name=\"system\">\nmtu {{ mtu | to_int }}\n</group>\n", "mtu 5\nmtu 99999\n"},
		"one record":   {"<group name=\"system**\">\nmtu {{ mtu | to_int }}\n</group>\n", "mtu 5\n"},
		"per parent": {"<group name=\"ifs*\">\ninterface {{ name }}\n<group name=\"stats**\">\n mtu {{ mtu | to_int }}\n</group>\n</group>\n",
			"interface a\n mtu 1\ninterface b\n mtu 3\n"},
		// A macro that renames and changes the value: the dropped value
		// can't be tied to a line, so it isn't reported (a known gap).
		"rename and change": {"<macro>\ndef rc(d):\n    d[\"bw\"] = int(d.pop(\"speed\")) * 2\n    return d\n</macro>\n<group name=\"system**\" macro=\"rc\">\nspeed {{ speed }}\n</group>\n",
			"speed 10\nspeed 20\n"},
		"dynamic keys": {"<group name=\"ifs.{{ name }}**\">\ninterface {{ name }} mtu {{ mtu | to_int }}\n</group>\n",
			"interface a mtu 1\ninterface b mtu 2\ninterface a mtu 1\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if fs := mergeDrops(t, gate1(t, humanMade, c.tmpl, map[string]string{"s": c.sample})); len(fs) != 0 {
				t.Errorf("want no merge-dropped failure, got:\n%s", describe(fs))
			}
		})
	}
}

// A dynamic "**" path merges only the records with the same key: the
// third record's mtu 3 is dropped from ifs.a, which kept 1.
func TestGate1MergeDroppedDynamicPath(t *testing.T) {
	tmpl := "<group name=\"ifs.{{ name }}**\">\ninterface {{ name }} mtu {{ mtu | to_int }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "interface a mtu 1\ninterface b mtu 2\ninterface a mtu 3\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 3, 2, "ifs.a.mtu", "1", "3")
}

// A value that differs from the one kept only by type ("5" and 5) is a
// different value: the output holds the kept one's type, which is not
// what the dropped line gives (and Python's "5" == 5 is False).
// Python TTP 0.10.1 saves {"system": {"mtu": 5}}.
func TestGate1MergeDroppedTypeOnly(t *testing.T) {
	tmpl := "<group name=\"system**\">\nmtu {{ mtu | _start_ }}\nmtuint {{ mtu | to_int | _start_ }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "mtuint 5\nmtu 5\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 2, 2, "system.mtu", "5", `"5"`)
}

// A value no match captured (a default) that the merge drops is not a
// value from the device: no failure. Python TTP 0.10.1 saves
// {"system": {"speed": "10", "mtu": 5}}, dropping mtu 6 (reported) and
// the second record's default speed "auto" (not reported).
func TestGate1MergeDroppedDefaultSilent(t *testing.T) {
	tmpl := "<group name=\"system**\">\nmtu {{ mtu | to_int }}\nspeed {{ speed | default(\"auto\") }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "mtu 5\nspeed 10\nmtu 6\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure (mtu), got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 3, 2, "system.mtu", "5", "6")
}

// A macro that only renames a field (speed to bw) still drops the line's
// value: it is tied to the captured variable whose value equals it.
// Python TTP 0.10.1 saves {"system": {"bw": "10"}}, losing "20".
func TestGate1MergeDroppedRenameMacro(t *testing.T) {
	tmpl := "<macro>\ndef ren(d):\n    d[\"bw\"] = d.pop(\"speed\")\n    return d\n</macro>\n<group name=\"system**\" macro=\"ren\">\nspeed {{ speed }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "speed 10\nspeed 20\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 2, 7, "system.bw", `"10"`, `"20"`)
	if !strings.Contains(fs[0].Message, "captured as speed") {
		t.Errorf("message %q doesn't name the captured variable speed", fs[0].Message)
	}
}

// A macro that keeps the name but changes the value: the message shows
// the line's text and the value the record held after the macro.
// Python TTP 0.10.1 saves {"system": {"speed": 20}}, dropping 40.
func TestGate1MergeDroppedChangingMacro(t *testing.T) {
	tmpl := "<macro>\ndef dbl(d):\n    d[\"speed\"] = int(d[\"speed\"]) * 2\n    return d\n</macro>\n<group name=\"system**\" macro=\"dbl\">\nspeed {{ speed }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "speed 10\nspeed 20\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 2, 7, "system.speed", "20", "40")
	if !strings.Contains(fs[0].Message, `text "20"`) {
		t.Errorf("message %q doesn't show the line's captured text", fs[0].Message)
	}
}

// A whole float and an int differ, and the float prints as Python's json
// does (5.0). Python TTP 0.10.1 saves {"system": {"mtu": 5.0}}.
func TestGate1MergeDroppedFloatInt(t *testing.T) {
	tmpl := "<group name=\"system**\">\nmtu {{ mtu | to_float }}\n</group>\n<group name=\"system**\">\nmtuint {{ mtu | to_int }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "mtu 5\nmtuint 5\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 2, 5, "system.mtu", "5.0", "dropped 5)")
}

// joinmatches: the record's value joins several lines; the failure is at
// the first line that contributes to it, with the joined value shown.
// Python TTP 0.10.1 saves {"system": {"host": "a", "mtu": "4"}}.
func TestGate1MergeDroppedJoinmatches(t *testing.T) {
	tmpl := "<group name=\"system**\">\nhost {{ host | _start_ }}\n mtu {{ mtu | joinmatches }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "host a\n mtu 4\nhost a\n mtu 5\n mtu 7\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 4, 3, "system.mtu", `"4"`, `"5\n7"`)
}

// A value a "**" merge dropped that the dict holds at the end anyway (a
// "_" merge set it later) reaches the output: not reported (#718 review
// N2). Python TTP 0.10.1 saves {"sys": {"mtu": "2"}}; line 1's "1" is
// merge-overwritten's.
func TestGate1MergeDroppedOutputHoldsIt(t *testing.T) {
	tmpl := "<group name=\"sys**\">\nmtu {{ mtu }}\n</group>\n<group name=\"sys._\">\nxmtu {{ mtu }}\n</group>\n"
	if fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "mtu 1\nmtu 2\nxmtu 2\n"}), parser.RuleMergeOverwritten); len(fs) != 0 {
		t.Errorf("want no merge-dropped failure, got:\n%s", describe(fs))
	}
}

// A group function that changes the value (to_int=) still ties the
// dropped value to its line (#712; #718 round 2 B1). Python TTP 0.10.1
// saves {"sys": {"mtu": 1}}.
func TestGate1MergeDroppedGroupFunction(t *testing.T) {
	tmpl := "<group name=\"sys**\" to_int=\"mtu\">\nmtu {{ mtu }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "mtu 1\nmtu 2\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 2, 2, "sys.mtu", "1", "2")
}

// A macro that swaps two fields: the dropped speed is bw's line's value
// (#718 round 2 N1). Python TTP 0.10.1 saves
// {"s": {"speed": "77", "bw": "10"}}, dropping "99".
func TestGate1MergeDroppedSwapMacro(t *testing.T) {
	tmpl := "<macro>\ndef sw(d):\n    d[\"speed\"], d[\"bw\"] = d[\"bw\"], d[\"speed\"]\n    return d\n</macro>\n<group name=\"s**\">\nx {{ speed }}\n</group>\n<group name=\"s**\" macro=\"sw\">\nspeed {{ speed }}\nbw {{ bw }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "x 77\nspeed 10\nbw 99\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 3, 11, "s.speed", `"77"`, `"99"`)
}

// A group lookup= replaces the value (TTP's group lookup, replace=True):
// the dropped "twenty" is still tied to its line (#718 round 3 B1).
// Python TTP 0.10.1 saves {"sys": {"speed": "ten"}}.
func TestGate1MergeDroppedGroupLookup(t *testing.T) {
	tmpl := "<lookup name=\"L\" load=\"python\">\n{\"10\": \"ten\", \"20\": \"twenty\"}\n</lookup>\n<group name=\"sys**\" lookup=\"speed, name='L'\">\nspeed {{ speed }}\n</group>\n"
	fs := mergeDrops(t, gate1(t, humanMade, tmpl, map[string]string{"s": "speed 10\nspeed 20\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
	}
	wantMergeDrop(t, fs[0], 2, 5, "sys.speed", `"ten"`, `"twenty"`)
}

// A field of the record holding a value equal to the dropped one (vlan 2,
// to_int'd; vlan "2x") is accounted for by that field: the drop is the
// mtu line's, not the vlan line's (#718 round 3 B2). Python TTP 0.10.1
// saves {"sys": {"mtu": 1, "vlan": 2}} and
// {"sys": {"mtu": "1x", "vlan": "2x"}}.
func TestGate1MergeDroppedNotAnEqualField(t *testing.T) {
	for name, c := range map[string]struct{ tmpl, sample, kept, dropped string }{
		"to_int": {"<group name=\"sys**\" to_int=\"mtu\">\nmtu {{ mtu }}\nvlan {{ vlan | to_int }}\n</group>\n", "mtu 1\nmtu 2\nvlan 2\n", "1", "2"},
		"sformat": {"<group name=\"sys**\" sformat=\"string='{mtu}x', add_field='mtu'\">\nmtu {{ mtu }}\nvlan {{ vlan }}\n</group>\n",
			"mtu 1\nmtu 2\nvlan 2x\n", `"1x"`, `"2x"`},
	} {
		t.Run(name, func(t *testing.T) {
			fs := mergeDrops(t, gate1(t, humanMade, c.tmpl, map[string]string{"s": c.sample}))
			if len(fs) != 1 {
				t.Fatalf("want one merge-dropped failure, got:\n%s", describe(fs))
			}
			wantMergeDrop(t, fs[0], 2, 2, "sys.mtu", c.kept, c.dropped)
		})
	}
}
