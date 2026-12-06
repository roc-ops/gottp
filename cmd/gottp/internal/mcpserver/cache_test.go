package mcpserver

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
	"time"
)

// With --anonymize, an unchanged library (same real digest) reuses the
// last anonymized copy; a changed one gets a new copy.
func TestAnonymizedViewIsCachedByDigest(t *testing.T) {
	const dir = "example-os/1-2-3-a/show-hosts"
	raw := func(host string) fstest.MapFS {
		return fstest.MapFS{
			"library.yaml":             {Data: []byte("format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: example-parsers\n")},
			"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")},
			dir + "/manifest.yaml": {Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
				"samples:\n  lab-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n")},
			dir + "/template.ttp":      {Data: []byte("<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"[a-z0-9-]+\") }}\n</group>\n")},
			dir + "/samples/lab-1.txt": {Data: []byte("interface Gi0/0 host " + host + "\n")},
		}
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "library.yaml"), raw("x")["library.yaml"].Data, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(Options{Root: root, AnonymizeKey: bytes.Repeat([]byte{7}, 32), Now: func() time.Time { return time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC) }})
	if err != nil {
		t.Fatal(err)
	}
	lim := s.limits(context.Background())
	a, err := s.viewOf(raw("core-rtr1"), lim)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.viewOf(raw("core-rtr1"), lim)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.ValueOf(a.fsys).Pointer() != reflect.ValueOf(b.fsys).Pointer() {
		t.Fatal("an unchanged library made a new anonymized copy")
	}
	c, err := s.viewOf(raw("core-rtr2"), lim)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.ValueOf(a.fsys).Pointer() == reflect.ValueOf(c.fsys).Pointer() || c.digest == a.digest {
		t.Fatal("a changed library reused the old copy")
	}
	if bytes.Contains(c.fsys.(fstest.MapFS)[dir+"/samples/lab-1.txt"].Data, []byte("core-rtr2")) {
		t.Fatal("the new copy isn't anonymized")
	}
}
