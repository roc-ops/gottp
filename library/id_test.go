package library_test

import (
	"testing"

	"github.com/roc-ops/gottp/library"
)

func TestParseID(t *testing.T) {
	good := map[string]library.ID{
		"example-os/1-2-3-a/show-version":                 {Platform: "example-os", SoftwareVersion: "1-2-3-a", CommandStem: "show-version"},
		"example-os/unknown/show-clock/samples/edge-1":    {Platform: "example-os", SoftwareVersion: "unknown", CommandStem: "show-clock", Sample: "edge-1"},
		"example-os/unknown/show-clock/samples/core-2.v2": {Platform: "example-os", SoftwareVersion: "unknown", CommandStem: "show-clock", Sample: "core-2.v2"},
	}
	for s, want := range good {
		got, err := library.ParseID(s)
		if err != nil {
			t.Errorf("ParseID(%q): %v", s, err)
			continue
		}
		if got != want {
			t.Errorf("ParseID(%q) = %+v, want %+v", s, got, want)
		}
		if got.String() != s {
			t.Errorf("String() = %q, want %q", got.String(), s)
		}
	}
	for _, s := range []string{
		"", "example-os", "example-os/1-2-3-a", "example-os/1-2-3-a/show-version/",
		"/example-os/1-2-3-a/show-version", "Example-OS/1-2-3-a/show-version",
		"example-os/1.2/show-version", "example-os/1-2-3-a/show-version/expected/edge-1",
		"example-os/1-2-3-a/show-version/samples", "example-os/1-2-3-a/show-version/samples/edge-1.txt/x",
		"example-os/../show-version", "example-os/1-2-3-a/show-version/samples/.hidden",
		"example-os/1-2-3-a/show-version/samples/edge-1.txt", "example-os/1-2-3-a/show-version/samples/Edge-1",
	} {
		if _, err := library.ParseID(s); err == nil {
			t.Errorf("ParseID(%q) accepted", s)
		}
	}
}
