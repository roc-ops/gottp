package mcpserver

import (
	"strings"
	"testing"

	"github.com/roc-ops/gottp/guard"
)

// A self-check failure never prints a file path: each path is named by
// its parser folder, and a path in none, or a folder holding a host name,
// as "the library".
func TestSelfCheckFailedNamesNoHostPath(t *testing.T) {
	const dir = "example-os/1-2-3-a/show-hosts"
	values := []guard.FoundValue{{Kind: guard.KindHostname, Value: "core-rtr1"}, {Kind: guard.KindUsername, Value: "admin"}}
	err := selfCheckFailed(map[string]bool{
		dir + "/samples/CORE-RTR1.txt":               true,
		dir + "/samples/edge-1.txt":                  true,
		"core-rtr1-os/1-0/show-x/samples/edge-2.txt": true,
		dir + "/samples/administratively.txt":        true,
		"notes/outside.txt":                          true,
	}, []string{dir, "core-rtr1-os/1-0/show-x"}, values)
	msg := err.Error()
	if strings.Contains(strings.ToLower(msg), "core-rtr1") {
		t.Fatalf("holds the host name: %s", msg)
	}
	want := SelfCheckMessage + " " + dir + ", the library."
	if msg != want {
		t.Fatalf("got  %s\nwant %s", msg, want)
	}
}

// #532: withholdFor withholds and mutes the samples of a file a self-fake
// or collision is attributed to, fails a refusal it can't attribute, and
// fails one that would change nothing, so anonymizeView's loop always
// ends.
func TestWithholdForAlwaysMakesProgress(t *testing.T) {
	const a, b = "p/samples/a.txt", "p/samples/b.txt"
	files := map[string][]string{a: {a}, b: {b}, "p/evidence/shared.txt": {a, b}}
	keys := func(m map[string]bool) string {
		return strings.Join(sortedKeysOf(m), ",")
	}
	for _, c := range []struct {
		name              string
		fails             []guard.AnonymizeFailure
		left              []string
		muted             map[string]bool
		drop, mute, other string
	}{
		{name: "unchanged", fails: []guard.AnonymizeFailure{{Path: a, Check: guard.CheckUnchanged}}, drop: a, mute: a},
		{name: "collision on shared evidence", fails: []guard.AnonymizeFailure{{Path: "p/evidence/shared.txt", Check: guard.CheckCollision}}, drop: a + "," + b, mute: a + "," + b},
		{name: "unchanged in a withheld sample still supplying values", fails: []guard.AnonymizeFailure{{Path: a, Check: guard.CheckUnchanged}}, left: []string{a}, mute: a},
		{name: "unchanged in a muted sample", fails: []guard.AnonymizeFailure{{Path: a, Check: guard.CheckUnchanged}}, left: []string{a}, muted: map[string]bool{a: true}, other: a},
		{name: "unattributed", fails: []guard.AnonymizeFailure{{Path: ".", Check: guard.CheckUnchanged}, {Path: b, Check: guard.CheckUnchanged}}, drop: b, mute: b, other: "."},
		{name: "other check", fails: []guard.AnonymizeFailure{{Path: a, Check: guard.CheckParse}}, other: a},
		{name: "shared evidence with a withheld sample", fails: []guard.AnonymizeFailure{{Path: "p/evidence/shared.txt", Check: guard.CheckSharedEvidence}}, left: []string{a}, drop: a + "," + b},
		{name: "baseline", fails: []guard.AnonymizeFailure{{Path: a, Check: guard.CheckBaseline}}, drop: a},
		{name: "baseline already withheld", fails: []guard.AnonymizeFailure{{Path: a, Check: guard.CheckBaseline}}, left: []string{a}, drop: a, other: a},
	} {
		muted := c.muted
		if muted == nil {
			muted = map[string]bool{}
		}
		drop, mute, other := withholdFor(c.fails, files, c.left, muted)
		if keys(drop) != c.drop || keys(mute) != c.mute || keys(other) != c.other {
			t.Errorf("%s: drop %q mute %q other %q, want %q %q %q", c.name, keys(drop), keys(mute), keys(other), c.drop, c.mute, c.other)
		}
	}
}
