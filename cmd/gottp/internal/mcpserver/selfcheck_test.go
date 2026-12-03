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
