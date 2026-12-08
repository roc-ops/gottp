package parser_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// overwrites returns res's merge-overwritten failures, and fails the test
// on any other failure but those in also.
func overwrites(t *testing.T, res *parser.Gate1Result, also ...string) []parser.Failure {
	t.Helper()
	var out []parser.Failure
	for _, f := range res.Failures {
		switch {
		case f.Rule == parser.RuleMergeOverwritten:
			out = append(out, f)
		case !strings.Contains(strings.Join(also, " "), f.Rule):
			t.Errorf("unexpected %s failure:\n%s", f.Rule, describe([]parser.Failure{f}))
		}
	}
	return out
}

// wantOverwrite checks f is a merge-overwritten failure at sample line
// line and template line tline whose message names the path, the lost
// value and the value that replaced it.
func wantOverwrite(t *testing.T, f parser.Failure, line, tline int, path, lost, by string) {
	t.Helper()
	if f.Sample != "s" || !reflect.DeepEqual(f.Lines, []int{line}) || f.TemplateLine != tline {
		t.Errorf("want sample s line %d from template line %d, got:\n%s", line, tline, describe([]parser.Failure{f}))
	}
	for _, want := range []string{"at " + path, "lost " + lost, "replaced by " + by} {
		if !strings.Contains(f.Message, want) {
			t.Errorf("message %q doesn't name %q", f.Message, want)
		}
	}
	if f.Fingerprint == "" {
		t.Errorf("no fingerprint: %s", describe([]parser.Failure{f}))
	}
}

// #715: a "_" path merges each record into the dict at the path before it
// (the results themselves at the top) with dict.update, so the later
// record's value replaces the earlier one. Python TTP 0.10.1 saves
// {"speed": "20"}; the line with speed 10 lost its value.
func TestGate1MergeOverwrittenTopLevel(t *testing.T) {
	tmpl := "<group name=\"_\">\nspeed {{ speed }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "speed 10\nspeed 20\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 1, 2, "speed", `"10"`, `"20"`)
	if !strings.Contains(fs[0].Message, `text "10" captured as speed`) {
		t.Errorf("message %q doesn't show the line's captured text", fs[0].Message)
	}
}

// A "_" child of a "**" group merges into the parent's one dict: mtu 2
// replaces mtu 1. Python TTP 0.10.1 saves
// {"system": {"host": "r1", "mtu": "2"}}.
func TestGate1MergeOverwrittenUnderDoubleStar(t *testing.T) {
	tmpl := "<group name=\"system**\">\nhostname {{ host }}\n<group name=\"_\">\nmtu {{ mtu }}\n</group>\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "hostname r1\nmtu 1\nmtu 2\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 2, 4, "system.mtu", `"1"`, `"2"`)
}

// A "**" parent whose second record's mtu merge-dropped reports, and a
// "_" child whose second speed replaces the first: each rule reports its
// own line. Python TTP 0.10.1 saves {"system": {"mtu": "1", "speed": "2"}}.
func TestGate1MergeOverwrittenBesideMergeDropped(t *testing.T) {
	tmpl := "<group name=\"system**\">\nmtu {{ mtu }}\n<group name=\"_\">\nspeed {{ speed }}\n</group>\n</group>\n"
	res := gate1(t, humanMade, tmpl, map[string]string{"s": "mtu 1\nspeed 1\nmtu 2\nspeed 2\n"})
	fs := overwrites(t, res, parser.RuleMergeDropped)
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 2, 4, "system.speed", `"1"`, `"2"`)
	if ds := mergeDrops(t, res, parser.RuleMergeOverwritten); len(ds) != 1 || !reflect.DeepEqual(ds[0].Lines, []int{3}) {
		t.Errorf("want merge-dropped at line 3, got:\n%s", describe(ds))
	}
}

// A "_" child of a normal group, and of a list group, merges into its
// parent record: the parent's dict at ifs (ifs[0] for the list) keeps the
// last mtu. Python TTP 0.10.1 saves
// {"ifs": [{"name": "e1", "mtu": "2"}, {"name": "e2", "mtu": "3"}]} for both.
func TestGate1MergeOverwrittenChildOfGroup(t *testing.T) {
	for name, path := range map[string]string{"ifs": "ifs[0].mtu", "ifs*": "ifs[0].mtu"} {
		t.Run(name, func(t *testing.T) {
			tmpl := "<group name=\"" + name + "\">\ninterface {{ name }}\n<group name=\"_\">\n mtu {{ mtu }}\n</group>\n</group>\n"
			fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "interface e1\n mtu 1\n mtu 2\ninterface e2\n mtu 3\n"}))
			if len(fs) != 1 {
				t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
			}
			wantOverwrite(t, fs[0], 2, 4, path, `"1"`, `"2"`)
		})
	}
}

// A "_" child that captures a field its parent captured replaces the
// parent's value: the parent's line lost it. Python TTP 0.10.1 saves
// {"ifs": {"name": "e1", "mtu": "1"}}.
func TestGate1MergeOverwrittenParentField(t *testing.T) {
	tmpl := "<group name=\"ifs\">\ninterface {{ name }} {{ mtu }}\n<group name=\"_\">\n mtu {{ mtu }}\n</group>\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "interface e1 9\n mtu 1\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 1, 2, "ifs.mtu", `"9"`, `"1"`)
}

// Three records; only the third differs, so only the second record's
// line, whose value it replaced, is reported, and only for that field.
// Python TTP 0.10.1 saves {"name": "a", "mtu": 6, "speed": "fast"}.
func TestGate1MergeOverwrittenOnlyTheConflict(t *testing.T) {
	tmpl := "<group name=\"_\">\nrec {{ name }} {{ mtu | to_int }} {{ speed }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "rec a 5 fast\nrec a 5 fast\nrec a 6 fast\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 2, 2, "mtu", "5", "6")
	for _, other := range []string{"name:", "at name", "speed", "fast"} {
		if strings.Contains(fs[0].Message, other) {
			t.Errorf("message %q names %s, which was the same in every record", fs[0].Message, other)
		}
	}
}

// A value that differs from the one replacing it only by type ("5" and 5)
// is lost: the output holds the other type. Python TTP 0.10.1 saves
// {"mtu": 5}.
func TestGate1MergeOverwrittenTypeOnly(t *testing.T) {
	tmpl := "<group name=\"_\">\nmtu {{ mtu | _start_ }}\nmtuint {{ mtu | to_int | _start_ }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "mtu 5\nmtuint 5\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 1, 2, "mtu", `"5"`, "5")
}

// A value replaced by a different one and then by its equal again is in
// the output after all: only the line whose value the output doesn't hold
// is reported, and the message gives the output's value. Python TTP
// 0.10.1 saves {"mtu": "5"}, losing the int 5 of line 2.
func TestGate1MergeOverwrittenOutputHoldsItAgain(t *testing.T) {
	tmpl := "<group name=\"_\">\nmtu {{ mtu | _start_ }}\nmtuint {{ mtu | to_int | _start_ }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "mtu 5\nmtuint 5\nmtu 5\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 2, 3, "mtu", "5", `"5"`)
}

// A captured value a later record's default replaces is lost from the
// sample: reported. Python TTP 0.10.1 saves
// {"speed": "auto", "duplex": "full"}.
func TestGate1MergeOverwrittenByDefault(t *testing.T) {
	tmpl := "<group name=\"_\">\nspeed {{ speed | _start_ }}\nduplex {{ duplex | _start_ }}\nspeed2 {{ speed | DIGIT | default(\"auto\") }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "speed 10\nduplex full\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 1, 2, "speed", `"10"`, `"auto"`)
}

// A macro that only renames a field (speed to bw): the lost value is tied
// to the captured variable whose value equals it, as for merge-dropped.
// Python TTP 0.10.1 saves {"bw": "20"}, losing "10".
func TestGate1MergeOverwrittenRenameMacro(t *testing.T) {
	tmpl := "<macro>\ndef ren(d):\n    d[\"bw\"] = d.pop(\"speed\")\n    return d\n</macro>\n<group name=\"_\" macro=\"ren\">\nspeed {{ speed }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "speed 10\nspeed 20\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 1, 7, "bw", `"10"`, `"20"`)
	if !strings.Contains(fs[0].Message, "captured as speed") {
		t.Errorf("message %q doesn't name the captured variable speed", fs[0].Message)
	}
}

// Equal values, a path without "_", one record, a lost default (not a
// value from the sample) and a renamed-and-changed value (can't be tied to
// a line) are silent.
func TestGate1MergeOverwrittenSilent(t *testing.T) {
	for name, c := range map[string]struct{ tmpl, sample string }{
		"equal values": {"<group name=\"_\">\nmtu {{ mtu | to_int }}\n</group>\n", "mtu 5\nmtu 5\n"},
		"no _":         {"<group name=\"system\">\nmtu {{ mtu | to_int }}\n</group>\n", "mtu 5\nmtu 6\n"},
		"one record":   {"<group name=\"_\">\nmtu {{ mtu | to_int }}\n</group>\n", "mtu 5\n"},
		"lost default": {"<group name=\"_\">\nspeed {{ speed | _start_ }}\nduplex {{ duplex | _start_ }}\nspeed2 {{ speed | DIGIT | default(\"auto\") }}\n</group>\n",
			"duplex full\nspeed 10\n"},
		"rename and change": {"<macro>\ndef rc(d):\n    d[\"bw\"] = int(d.pop(\"speed\")) * 2\n    return d\n</macro>\n<group name=\"_\" macro=\"rc\">\nspeed {{ speed }}\n</group>\n",
			"speed 10\nspeed 20\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if fs := overwrites(t, gate1(t, humanMade, c.tmpl, map[string]string{"s": c.sample})); len(fs) != 0 {
				t.Errorf("want no merge-overwritten failure, got:\n%s", describe(fs))
			}
		})
	}
}

// Other "_" paths merge the same way. Python TTP 0.10.1 saves, in order,
// {"speed": "20"}, {"a": {"_": {}, "speed": "20"}},
// {"a": {"_": [], "speed": "20"}},
// {"ifs": {"a": {"_": {}, "speed": "2"}, "b": {"_": {}, "speed": "3"}}},
// {"host": "b", "_": {"mtu": "1"}, "mtu": "2"} (the first nested record goes
// under "_", so only host is lost) and {"speed": "20"}.
func TestGate1MergeOverwrittenPaths(t *testing.T) {
	for name, c := range map[string]struct {
		tmpl, sample   string
		line, tline    int
		path, lost, by string
	}{
		"_*":   {"<group name=\"_*\">\nspeed {{ speed }}\n</group>\n", "speed 10\nspeed 20\n", 1, 2, "speed", `"10"`, `"20"`},
		"a._":  {"<group name=\"a._\">\nspeed {{ speed }}\n</group>\n", "speed 10\nspeed 20\n", 1, 2, "a.speed", `"10"`, `"20"`},
		"a._*": {"<group name=\"a._*\">\nspeed {{ speed }}\n</group>\n", "speed 10\nspeed 20\n", 1, 2, "a.speed", `"10"`, `"20"`},
		"dynamic": {"<group name=\"ifs.{{ n }}._\">\nif {{ n }} {{ speed }}\n</group>\n", "if a 1\nif a 2\nif b 3\n",
			1, 2, "ifs.a.speed", `"1"`, `"2"`},
		"nested": {"<group name=\"_\">\nhost {{ host }}\n<group name=\"_\">\n mtu {{ mtu }}\n</group>\n</group>\n", "host a\n mtu 1\n mtu 2\nhost b\n",
			1, 2, "host", `"a"`, `"b"`},
		"two groups": {"<group name=\"_\">\nspeed {{ speed }}\n</group>\n<group name=\"_\">\nrate {{ speed }}\n</group>\n", "speed 10\nrate 20\n",
			1, 2, "speed", `"10"`, `"20"`},
	} {
		t.Run(name, func(t *testing.T) {
			fs := overwrites(t, gate1(t, humanMade, c.tmpl, map[string]string{"s": c.sample}))
			if len(fs) != 1 {
				t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
			}
			wantOverwrite(t, fs[0], c.line, c.tline, c.path, c.lost, c.by)
		})
	}
}

// A parent line after a child group starts a merge_with_last record that
// merges into the parent's dict (TTP's _merge_recursively): description b
// replaces a there, and a later "_" child replaces b. The line whose value
// the "_" merge replaced is line 4, not the parent's first line, whose
// value differs (#718 review B1). Python TTP 0.10.1 saves, in order,
// {"ifs": {"name": "e1", "desc": "a", "ipv4": {"ip": "192.0.2.1"}}},
// {"ifs": [{"name": "e1", "desc": "c", "ipv4": {...}}]} and
// {"ifs": [{"name": "e1", "ipv4": {...}, "desc": "c"}]}.
func TestGate1MergeOverwrittenMergeWithLast(t *testing.T) {
	for name, c := range map[string]struct {
		tmpl, sample string
		line, tline  int
		path, by     string
	}{
		"restored": {"<group name=\"ifs\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4\">\n ip address {{ ip }}\n</group>\n<group name=\"_\">\n alias {{ desc }}\n</group>\n</group>\n",
			"interface e1\n description a\n ip address 192.0.2.1\n description b\n alias a\n", 4, 3, "ifs.desc", `"a"`},
		"list": {"<group name=\"ifs*\">\ninterface {{ name }}\n description {{ desc }}\n<group name=\"ipv4\">\n ip address {{ ip }}\n</group>\n<group name=\"_\">\n alias {{ desc }}\n</group>\n</group>\n",
			"interface e1\n description a\n ip address 192.0.2.1\n description b\n alias c\n", 4, 3, "ifs[0].desc", `"c"`},
		"no prior value": {"<group name=\"ifs*\">\ninterface {{ name }}\n<group name=\"ipv4\">\n ip address {{ ip }}\n</group>\n description {{ desc }}\n<group name=\"_\">\n alias {{ desc }}\n</group>\n</group>\n",
			"interface e1\n ip address 192.0.2.1\n description b\n alias c\n", 3, 6, "ifs[0].desc", `"c"`},
	} {
		t.Run(name, func(t *testing.T) {
			res := gate1(t, humanMade, c.tmpl, map[string]string{"s": c.sample})
			fs := overwrites(t, res, parser.RuleMergeWithLast)
			if len(fs) != 1 {
				t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
			}
			wantOverwrite(t, fs[0], c.line, c.tline, c.path, `"b"`, c.by)
			// "list": line 2's "a", which description b replaced, is
			// merge-with-last's (#719); "restored": the output has "a".
			wl := withLasts(t, res, parser.RuleMergeOverwritten)
			if name == "list" {
				if len(wl) != 1 {
					t.Fatalf("want one merge-with-last failure, got:\n%s", describe(wl))
				}
				wantWithLast(t, wl[0], 2, 3, "ifs[0].desc", `"a"`, `"b"`)
			} else if len(wl) != 0 {
				t.Errorf("want no merge-with-last failure, got:\n%s", describe(wl))
			}
		})
	}
}

// A group macro returning a list of pairs updates the dict pair by pair:
// b 20's speed, which the pairs wrote and c 10 replaced, is tied to the b
// line, and a 10's "10", which the output holds, is silent (#718 review
// N1, round 2 B2). Python TTP 0.10.1 saves {"speed": "10"}.
func TestGate1MergeOverwrittenListOfPairs(t *testing.T) {
	tmpl := "<macro>\ndef lp(d):\n    return [(\"speed\", d[\"speed\"])]\n</macro>\n<group name=\"_\">\na {{ speed }}\n</group>\n<group name=\"_\" macro=\"lp\">\nb {{ speed }}\n</group>\n<group name=\"_\">\nc {{ speed }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "a 10\nb 20\nc 10\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 2, 9, "speed", `"20"`, `"10"`)
}

// A group function that changes a value (to_int=, sformat) leaves the
// record's value different from the line's text: the line is still the
// one whose value was lost (#718 round 2 B1). Python TTP 0.10.1 saves
// {"speed": 20}, {"speed": "20x"} and {"sys": {"mtu": "2"}}.
func TestGate1MergeOverwrittenGroupFunctions(t *testing.T) {
	for name, c := range map[string]struct {
		tmpl, sample   string
		path, lost, by string
	}{
		"to_int":  {"<group name=\"_\" to_int=\"speed\">\nspeed {{ speed }}\n</group>\n", "speed 10\nspeed 20\n", "speed", "10", "20"},
		"sformat": {"<group name=\"_\" sformat=\"string='{speed}x', add_field='speed'\">\nspeed {{ speed }}\n</group>\n", "speed 10\nspeed 20\n", "speed", `"10x"`, `"20x"`},
		"to_int under **": {"<group name=\"sys**\" to_int=\"mtu\">\nmtu {{ mtu }}\n</group>\n<group name=\"sys._\">\nxmtu {{ mtu }}\n</group>\n",
			"mtu 1\nxmtu 2\n", "sys.mtu", "1", `"2"`},
	} {
		t.Run(name, func(t *testing.T) {
			fs := overwrites(t, gate1(t, humanMade, c.tmpl, map[string]string{"s": c.sample}))
			if len(fs) != 1 {
				t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
			}
			wantOverwrite(t, fs[0], 1, 2, c.path, c.lost, c.by)
		})
	}
}

// A group macro's list of pairs is applied pair by pair, so the fields it
// doesn't set keep their writers: m 5's mtu, replaced by n 6, is still
// reported (#718 round 2 B2). Python TTP 0.10.1 saves
// {"mtu": "6", "speed": "20"}.
func TestGate1MergeOverwrittenAfterListOfPairs(t *testing.T) {
	tmpl := "<macro>\ndef lp(d):\n    return [(\"speed\", d[\"speed\"])]\n</macro>\n<group name=\"_\">\na {{ speed }}\nm {{ mtu }}\n</group>\n<group name=\"_\" macro=\"lp\">\nb {{ speed }}\n</group>\n<group name=\"_\">\nn {{ mtu }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "a 10\nm 5\nb 20\nn 6\n"}))
	if len(fs) != 2 {
		t.Fatalf("want two merge-overwritten failures, got:\n%s", describe(fs))
	}
	// a 10's speed, which the pairs replaced with "20", and m 5's mtu.
	wantOverwrite(t, fs[0], 1, 6, "speed", `"10"`, `"20"`)
	wantOverwrite(t, fs[1], 2, 7, "mtu", `"5"`, `"6"`)
}

// A macro that swaps two fields: the record's speed holds bw's line's
// value, so a later "_" record that replaces speed loses line 2's "99",
// not line 1's "10", which the output holds as bw (#718 round 2 N1).
// Python TTP 0.10.1 saves {"bw": "10", "speed": "77"}.
func TestGate1MergeOverwrittenSwapMacro(t *testing.T) {
	tmpl := "<macro>\ndef sw(d):\n    d[\"speed\"], d[\"bw\"] = d[\"bw\"], d[\"speed\"]\n    return d\n</macro>\n<group name=\"_\" macro=\"sw\">\nspeed {{ speed }}\nbw {{ bw }}\n</group>\n<group name=\"_\">\nx {{ speed }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "speed 10\nbw 99\nx 77\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 2, 8, "speed", `"99"`, `"77"`)
	if !strings.Contains(fs[0].Message, "captured as bw") {
		t.Errorf("message %q doesn't name the captured variable bw", fs[0].Message)
	}
}

// A group lookup= replaces the value: the lost "ten" is still tied to its
// line (#718 round 3 B1). Python TTP 0.10.1 saves {"speed": "twenty"}.
func TestGate1MergeOverwrittenGroupLookup(t *testing.T) {
	tmpl := "<lookup name=\"L\" load=\"python\">\n{\"10\": \"ten\", \"20\": \"twenty\"}\n</lookup>\n<group name=\"_\" lookup=\"speed, name='L'\">\nspeed {{ speed }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "speed 10\nspeed 20\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 1, 5, "speed", `"ten"`, `"twenty"`)
}

// The a line's "10x" is in the output as a: the lost "10x" is speed's,
// from line 1 (#718 round 3 B2). Python TTP 0.10.1 saves
// {"a": "10x", "speed": "20x"}.
func TestGate1MergeOverwrittenNotAnEqualField(t *testing.T) {
	tmpl := "<group name=\"_\" sformat=\"string='{speed}x', add_field='speed'\">\nspeed {{ speed }}\na {{ a }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "speed 10\na 10x\nspeed 20\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 1, 2, "speed", `"10x"`, `"20x"`)
}

// A macro copies bw into speed; a later "_" record replaces the copy.
// Line 2's "99" is in the output as bw and line 1's "10" was destroyed by
// the macro, not a merge: no line lost its value to the merge, so it is
// silent (#718 round 3). Python TTP 0.10.1 saves {"bw": "99", "speed": "77"}.
func TestGate1MergeOverwrittenCopyMacroSilent(t *testing.T) {
	tmpl := "<macro>\ndef cp(d):\n    d[\"speed\"] = d[\"bw\"]\n    return d\n</macro>\n<group name=\"_\" macro=\"cp\">\nspeed {{ speed }}\nbw {{ bw }}\n</group>\n<group name=\"_\">\nx {{ speed }}\n</group>\n"
	if fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "speed 10\nbw 99\nx 77\n"})); len(fs) != 0 {
		t.Errorf("want no merge-overwritten failure, got:\n%s", describe(fs))
	}
}

// A macro copies the captured value into a nested list/dict: the output
// holds the lost value there, so no line is reported (#730 review 1).
// Python TTP 0.10.1 saves {"speed": "77", "meta": [{"orig": "10"}]} and
// {"speed": "77", "meta": {"bw": "99"}}.
func TestGate1MergeOverwrittenNestedCopySilent(t *testing.T) {
	for name, c := range map[string]struct{ tmpl, sample string }{
		"by name": {"<macro>\ndef m(d):\n    d[\"meta\"] = [{\"orig\": d[\"speed\"]}]\n    return d\n</macro>\n<group name=\"_\" macro=\"m\">\nspeed {{ speed }}\n</group>\n<group name=\"_\">\nx {{ speed }}\n</group>\n", "speed 10\nx 77\n"},
		"renamed": {"<macro>\ndef m(d):\n    d[\"meta\"] = {\"bw\": d[\"bw\"]}\n    d[\"speed\"] = d.pop(\"bw\")\n    return d\n</macro>\n<group name=\"_\" macro=\"m\">\nspeed {{ speed }}\nbw {{ bw }}\n</group>\n<group name=\"_\">\nx {{ speed }}\n</group>\n", "speed 10\nbw 99\nx 77\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if fs := overwrites(t, gate1(t, humanMade, c.tmpl, map[string]string{"s": c.sample})); len(fs) != 0 {
				t.Errorf("want no merge-overwritten failure, got:\n%s", describe(fs))
			}
		})
	}
}
