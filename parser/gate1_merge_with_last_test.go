package parser_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/parser"
)

// withLasts returns res's merge-with-last failures, and fails the test on
// any other failure but those in also.
func withLasts(t *testing.T, res *parser.Gate1Result, also ...string) []parser.Failure {
	t.Helper()
	var out []parser.Failure
	for _, f := range res.Failures {
		switch {
		case f.Rule == parser.RuleMergeWithLast:
			out = append(out, f)
		case !strings.Contains(strings.Join(also, " "), f.Rule):
			t.Errorf("unexpected %s failure:\n%s", f.Rule, describe([]parser.Failure{f}))
		}
	}
	return out
}

// wantWithLast checks f is a merge-with-last failure at sample line line
// and template line tline whose message names the path, the lost value
// and the value that replaced it.
func wantWithLast(t *testing.T, f parser.Failure, line, tline int, path, lost, by string) {
	t.Helper()
	if f.Rule != parser.RuleMergeWithLast || f.Sample != "s" || !reflect.DeepEqual(f.Lines, []int{line}) || f.TemplateLine != tline {
		t.Errorf("want merge-with-last at sample s line %d from template line %d, got:\n%s", line, tline, describe([]parser.Failure{f}))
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

// ifsBody is a parent group's lines with a child group between them.
const ifsBody = "interface {{ name }}\n description {{ desc }}\n<group name=\"ipv4\">\n ip address {{ ip }}\n</group>\n"

// #719: a parent line that matches again after a child group starts a
// merge_with_last record, which TTP merges into the parent's last record
// (_merge_recursively): description b replaces a. Python TTP 0.10.1
// saves {"ifs": [{"desc": "b", "name": "e1", "ipv4": {...}}]} ({"ifs":
// {...}} for "ifs"); the line with description a lost its value.
func TestGate1MergeWithLastExample(t *testing.T) {
	for name, path := range map[string]string{"ifs*": "ifs[0].desc", "ifs": "ifs.desc"} {
		t.Run(name, func(t *testing.T) {
			tmpl := "<group name=\"" + name + "\">\n" + ifsBody + "</group>\n"
			fs := withLasts(t, gate1(t, humanMade, tmpl, map[string]string{"s": "interface e1\n description a\n ip address 192.0.2.1\n description b\n"}))
			if len(fs) != 1 {
				t.Fatalf("want one merge-with-last failure, got:\n%s", describe(fs))
			}
			wantWithLast(t, fs[0], 2, 3, path, `"a"`, `"b"`)
			if !strings.Contains(fs[0].Message, `text "a" captured as desc`) {
				t.Errorf("message %q doesn't show the line's captured text", fs[0].Message)
			}
		})
	}
}

// Three values, each after a child record: line 2's "a" was replaced by
// "b", which "c" replaced in turn. Each line is reported for its own
// value; line 2's message adds the output's value. Python TTP 0.10.1
// saves {"ifs": [{"desc": "c", ...}]}.
func TestGate1MergeWithLastThree(t *testing.T) {
	tmpl := "<group name=\"ifs*\">\n" + ifsBody + "</group>\n"
	fs := withLasts(t, gate1(t, humanMade, tmpl, map[string]string{"s": "interface e1\n description a\n ip address 192.0.2.1\n description b\n ip address 192.0.2.2\n description c\n"}))
	if len(fs) != 2 {
		t.Fatalf("want two merge-with-last failures, got:\n%s", describe(fs))
	}
	wantWithLast(t, fs[0], 2, 3, "ifs[0].desc", `"a"`, `"b"`)
	if !strings.Contains(fs[0].Message, `the output has "c"`) {
		t.Errorf("message %q doesn't name the output's value", fs[0].Message)
	}
	wantWithLast(t, fs[1], 4, 3, "ifs[0].desc", `"b"`, `"c"`)
}

// A group to_int= converts both values: line 2's 1 is still the one lost.
// Python TTP 0.10.1 saves {"ifs": [{"mtu": 2, ...}]}.
func TestGate1MergeWithLastGroupFunction(t *testing.T) {
	tmpl := "<group name=\"ifs*\" to_int=\"mtu\">\ninterface {{ name }}\n mtu {{ mtu }}\n<group name=\"ipv4\">\n ip address {{ ip }}\n</group>\n</group>\n"
	fs := withLasts(t, gate1(t, humanMade, tmpl, map[string]string{"s": "interface e1\n mtu 1\n ip address 192.0.2.1\n mtu 2\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-with-last failure, got:\n%s", describe(fs))
	}
	wantWithLast(t, fs[0], 2, 3, "ifs[0].mtu", "1", "2")
}

// A macro that renames desc to d: the lost "a" is d's, from the line that
// captured it as desc. Python TTP 0.10.1 saves {"ifs": [{"name": "e1",
// "d": "b", ...}]}.
func TestGate1MergeWithLastRenameMacro(t *testing.T) {
	tmpl := "<macro>\ndef rn(d):\n    d[\"d\"] = d.pop(\"desc\")\n    return d\n</macro>\n<group name=\"ifs*\" macro=\"rn\">\n" + ifsBody + "</group>\n"
	fs := withLasts(t, gate1(t, humanMade, tmpl, map[string]string{"s": "interface e1\n description a\n ip address 192.0.2.1\n description b\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-with-last failure, got:\n%s", describe(fs))
	}
	wantWithLast(t, fs[0], 2, 8, "ifs[0].d", `"a"`, `"b"`)
	if !strings.Contains(fs[0].Message, "captured as desc") {
		t.Errorf("message %q doesn't name the captured variable desc", fs[0].Message)
	}
}

// A macro that swaps desc and alias runs again on the merge_with_last
// record: the output has desc "a" (line 2's value) and alias "b", so only
// line 3's "z" is lost. Line 2 is in the output and is not reported.
// Python TTP 0.10.1 saves {"ifs": [{"alias": "b", "desc": "a", ...}]}.
func TestGate1MergeWithLastSwapMacro(t *testing.T) {
	tmpl := "<macro>\ndef sw(d):\n    d[\"desc\"], d[\"alias\"] = d[\"alias\"], d[\"desc\"]\n    return d\n</macro>\n<group name=\"ifs*\" macro=\"sw\">\n" + ifsBody + " alias {{ alias }}\n</group>\n"
	fs := withLasts(t, gate1(t, humanMade, tmpl, map[string]string{"s": "interface e1\n description a\n alias z\n ip address 192.0.2.1\n description b\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-with-last failure, got:\n%s", describe(fs))
	}
	wantWithLast(t, fs[0], 3, 12, "ifs[0].desc", `"z"`, `"a"`)
	if !strings.Contains(fs[0].Message, "captured as alias") {
		t.Errorf("message %q doesn't name the captured variable alias", fs[0].Message)
	}
}

// A group macro's list of pairs at a "_" path updates the dict like a "_"
// merge: speed 20 replaces speed 10 (#719, fixed with #718's pairs
// tracking). Python TTP 0.10.1 saves {"speed": "20"}.
func TestGate1MergeOverwrittenListOfPairsOneGroup(t *testing.T) {
	tmpl := "<macro>\ndef lp(d):\n    return [(\"speed\", d[\"speed\"])]\n</macro>\n<group name=\"_\" macro=\"lp\">\nspeed {{ speed }}\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "speed 10\nspeed 20\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 1, 6, "speed", `"10"`, `"20"`)
}

// Shapes where no line lost a value to a merge_with_last merge. Python TTP
// 0.10.1 saves, in order:
//   - equal: {"ifs": [{"desc": "a", ...}]}
//   - carried, re-run macro: {"ifs": [{"desc": "a!!", ..., "shut": "x"}]}
//     (the macro ran again on the carried value; no later line captured
//     desc, so line 2 didn't lose it to another line)
//   - copy macro: {"ifs": [{"desc": "b", "alias": "b", ...}]} (alias's
//     "a" was a copy of line 2's desc; line 2 is reported for desc only)
//   - default: {"ifs": [{"name": "e1", "desc": "b", ...}]} (the lost
//     "none" is a default, not a sample value)
//   - no child between: dropped-match's (the repeat is in one record)
func TestGate1MergeWithLastSilent(t *testing.T) {
	for name, c := range map[string]struct {
		tmpl, sample string
		want         int // merge-with-last failures expected, at line 2
		also         []string
	}{
		"equal": {"<group name=\"ifs*\">\n" + ifsBody + "</group>\n", "interface e1\n description a\n ip address 192.0.2.1\n description a\n", 0, nil},
		"carried, re-run macro": {"<macro>\ndef bang(d):\n    d[\"desc\"] = d[\"desc\"] + \"!\"\n    return d\n</macro>\n<group name=\"ifs*\" macro=\"bang\">\n" + ifsBody + " shutdown {{ shut }}\n</group>\n",
			"interface e1\n description a\n ip address 192.0.2.1\n shutdown x\n", 0, nil},
		"copy macro": {"<macro>\ndef cp(d):\n    d[\"alias\"] = d[\"desc\"]\n    return d\n</macro>\n<group name=\"ifs*\" macro=\"cp\">\n" + ifsBody + "</group>\n",
			"interface e1\n description a\n ip address 192.0.2.1\n description b\n", 1, nil},
		"default": {"<group name=\"ifs*\">\ninterface {{ name }}\n description {{ desc | default(\"none\") }}\n<group name=\"ipv4\">\n ip address {{ ip }}\n</group>\n</group>\n",
			"interface e1\n ip address 192.0.2.1\n description b\n", 0, nil},
		"no child between": {"<group name=\"ifs*\">\n" + ifsBody + "</group>\n", "interface e1\n description a\n description b\n", 0, []string{parser.RuleDroppedMatch}},
	} {
		t.Run(name, func(t *testing.T) {
			fs := withLasts(t, gate1(t, humanMade, c.tmpl, map[string]string{"s": c.sample}), c.also...)
			if len(fs) != c.want {
				t.Fatalf("want %d merge-with-last failures, got:\n%s", c.want, describe(fs))
			}
			for _, f := range fs {
				if !reflect.DeepEqual(f.Lines, []int{2}) || !strings.Contains(f.Message, "at ifs[0].desc") {
					t.Errorf("want only line 2's desc, got:\n%s", describe(fs))
				}
			}
		})
	}
}

// A merge_with_last record (shutdown x) carries desc over unchanged, so
// desc's writer stays line 2; a later "_" child that replaces it is
// reported there, as merge-overwritten. Before #719 the merge_with_last
// record took over every field it carried, and the loss was silent.
// Python TTP 0.10.1 saves {"ifs": [{"desc": "c", ..., "shut": "x"}]}.
func TestGate1MergeWithLastCarriedKeepsWriter(t *testing.T) {
	tmpl := "<group name=\"ifs*\">\n" + ifsBody + " shutdown {{ shut }}\n<group name=\"_\">\n alias {{ desc }}\n</group>\n</group>\n"
	fs := overwrites(t, gate1(t, humanMade, tmpl, map[string]string{"s": "interface e1\n description a\n ip address 192.0.2.1\n shutdown x\n alias c\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-overwritten failure, got:\n%s", describe(fs))
	}
	wantOverwrite(t, fs[0], 2, 3, "ifs[0].desc", `"a"`, `"c"`)
}

// A macro that copies desc into a nested dict on the first record: the
// output holds line 2's "a" at meta.orig, so line 2 lost nothing and is
// not reported (#730 review 1). Python TTP 0.10.1 saves
// {"ifs": [{"desc": "b", "name": "e1", "meta": {"orig": "a"}, ...}]}.
func TestGate1MergeWithLastNestedCopySilent(t *testing.T) {
	tmpl := "<macro>\ndef m(d):\n    if \"meta\" not in d:\n        d[\"meta\"] = {\"orig\": d[\"desc\"]}\n    return d\n</macro>\n<group name=\"ifs*\" macro=\"m\">\n" + ifsBody + "</group>\n"
	if fs := withLasts(t, gate1(t, humanMade, tmpl, map[string]string{"s": "interface e1\n description a\n ip address 192.0.2.1\n description b\n"})); len(fs) != 0 {
		t.Errorf("want no merge-with-last failure, got:\n%s", describe(fs))
	}
}

// The lost value came from a "_" child's line (alias a), not from a line
// of the group whose line repeated: the message must not say it was "the
// same group" (#730 review 2). Python TTP 0.10.1 saves
// {"ifs": [{"name": "e1", "desc": "b", ...}]}.
func TestGate1MergeWithLastFromChildLine(t *testing.T) {
	tmpl := "<group name=\"ifs*\">\ninterface {{ name }}\n<group name=\"_\">\n alias {{ desc }}\n</group>\n<group name=\"ipv4\">\n ip address {{ ip }}\n</group>\n description {{ desc }}\n</group>\n"
	fs := withLasts(t, gate1(t, humanMade, tmpl, map[string]string{"s": "interface e1\n alias a\n ip address 192.0.2.1\n description b\n"}))
	if len(fs) != 1 {
		t.Fatalf("want one merge-with-last failure, got:\n%s", describe(fs))
	}
	wantWithLast(t, fs[0], 2, 4, "ifs[0].desc", `"a"`, `"b"`)
	for _, bad := range []string{"same group", "merged it into this record"} {
		if strings.Contains(fs[0].Message, bad) {
			t.Errorf("message %q says %q, which isn't true for a child group's line", fs[0].Message, bad)
		}
	}
}
