package mcpserver

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// withholdsSamples is judged on the read of the library the call's data
// comes from, never on a fresh read of the folder: a library changed on
// disk between the two reads can't make the check and the data disagree.
func TestWithheldCheckUsesTheCallsSnapshot(t *testing.T) {
	const dir = "example-os/1-2-3-a/show-hosts"
	manifest := "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n"
	withSample := manifest + "samples:\n  lab-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n"
	blocked := map[string]string{
		"library.yaml":             "format_version: 1\nid: 5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69\nname: example-parsers\n",
		"example-os/platform.yaml": "platform: Example OS\n",
		dir + "/manifest.yaml":     withSample,
		dir + "/template.ttp":      "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"[a-z0-9-]+\") }}\n</group>\n",
		dir + "/samples/lab-1.txt": "interface Gi0/0 host core-rtr1\ninterface Gi0/1 host edge-sw2\n",
	}
	write := func(t *testing.T, root string, files map[string]string) {
		for p, data := range files {
			full := filepath.Join(root, filepath.FromSlash(p))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	// clean is the library with the parser's sample gone: nothing to
	// withhold.
	clean := func(raw fstest.MapFS) {
		delete(raw, dir+"/samples/lab-1.txt")
		delete(raw, dir+"/samples")
		raw[dir+"/manifest.yaml"] = &fstest.MapFile{Data: []byte(manifest), Mode: 0o644}
	}
	check := func(t *testing.T, root string, change func(fstest.MapFS), want bool) {
		t.Helper()
		s, err := newServer(Options{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		lim := s.limits(context.Background())
		raw, err := readTree(root)
		if err != nil {
			t.Fatal(err)
		}
		change(raw)
		v, err := s.viewOf(raw, lim)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.withholdsSamples(v, dir); got != want {
			t.Fatalf("withholdsSamples = %v on the call's read, want %v", got, want)
		}
	}
	t.Run("blocked on disk, clean in the call's read", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, blocked)
		check(t, root, clean, false)
	})
	t.Run("clean on disk, blocked in the call's read", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, blocked)
		raw, err := readTree(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(root, filepath.FromSlash(path.Join(dir, "samples")))); err != nil {
			t.Fatal(err)
		}
		write(t, root, map[string]string{dir + "/manifest.yaml": manifest})
		check(t, root, func(m fstest.MapFS) {
			for p, f := range raw {
				m[p] = f
			}
		}, true)
	})
}
