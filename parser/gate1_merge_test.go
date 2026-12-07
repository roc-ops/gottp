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
