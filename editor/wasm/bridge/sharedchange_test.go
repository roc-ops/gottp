package bridge_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
	"github.com/roc-ops/gottp/library"
)

// #660 review: the editor never writes a library whose parsers don't load,
// so a change can't land unchecked on a version it can't check (here 1.1,
// whose sample file is missing).
func TestWritebackRefusesALibraryThatDoesntLoad(t *testing.T) {
	src := os.DirFS("../../../library/testdata/shared-library")
	f := bridge.Files{}
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(src, p)
		f[p] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	const tmpl = "example-os/commands/show-arp/templates/1.ttp"
	upper := strings.Replace(string(f[tmpl]), "{{ interface }}", "{{ interface | upper }}", 1)
	delete(f, "example-os/commands/show-arp/samples/1-1/lab-1.txt")
	w, resp := bridge.Writeback(f, bridge.Files{"example-os/1-0/show-arp/template.ttp": []byte(upper)}, bridge.WritebackOptions{})
	if resp == nil || resp.Error == "" || len(w) != 0 {
		t.Fatalf("written: %v %+v", w, resp)
	}
	if !strings.Contains(resp.Error, "lab-1") {
		t.Errorf("error %q doesn't name the problem", resp.Error)
	}
}

func sharedFiles(t *testing.T) bridge.Files {
	t.Helper()
	src := os.DirFS("../../../library/testdata/shared-library")
	f := bridge.Files{}
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(src, p)
		f[p] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// #662: a shared-template edit that breaks another version is refused
// with the engine's reasons, typed, so the editor can offer the engine's
// new number; with it, only the version written is repointed.
func TestWritebackSharedChangeRefusalAndNewNumber(t *testing.T) {
	f := sharedFiles(t)
	const tmpl = "example-os/commands/show-arp/templates/1.ttp"
	upper := strings.Replace(string(f[tmpl]), "{{ interface }}", "{{ interface | upper }}", 1)
	change := bridge.Files{"example-os/1-0/show-arp/template.ttp": []byte(upper)}

	w, resp := bridge.Writeback(f, change, bridge.WritebackOptions{})
	if resp.Error == "" || len(w) != 0 {
		t.Fatalf("written: %v %+v", w, resp)
	}
	var ref bridge.SharedChangeRefusal
	if err := json.Unmarshal(resp.Result, &ref); err != nil {
		t.Fatalf("result %s: %v", resp.Result, err)
	}
	if ref.Kind != bridge.KindSharedChange || len(ref.Changed) != 1 || ref.Changed[0] != tmpl || len(ref.Failing) != 1 || ref.Failing[0].Parser != "example-os/1-1/show-arp" {
		t.Errorf("refusal = %+v", ref)
	}
	if !strings.Contains(resp.Error, "example-os/1-1/show-arp") {
		t.Errorf("the engine's words: %q", resp.Error)
	}

	w, resp = bridge.Writeback(f, change, bridge.WritebackOptions{NewNumber: true})
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	got := map[string]string{}
	for _, x := range w {
		got[x.Path] = string(x.Data)
	}
	if got["example-os/commands/show-arp/templates/3.ttp"] != upper {
		t.Errorf("no template 3 with the change: %v", keys(got))
	}
	if _, ok := got[tmpl]; ok {
		t.Error("template 1 was written")
	}
	if l, ok := got["example-os/versions/1-0.yaml"]; !ok || !strings.Contains(l, "template: 3") {
		t.Errorf("1-0's list = %q", l)
	}
	if _, ok := got["example-os/versions/1-1.yaml"]; ok {
		t.Error("1-1's list was written")
	}
}

// #662: a weakened sensitive tag from one version is refused as a
// command-wide change, typed; only the confirmation lands it.
func TestWritebackCommandWideRefusal(t *testing.T) {
	f := sharedFiles(t)
	const cmd = "example-os/commands/show-arp/command.yaml"
	f[cmd] = append(f[cmd], []byte("sensitive:\n  entries.interface: hostname\n")...)
	lib, _ := library.Load(f.FS())
	m, err := fs.ReadFile(lib.View(), "example-os/1-0/show-arp/manifest.yaml")
	if err != nil {
		t.Fatal(err)
	}
	weak := strings.Replace(string(m), "entries.interface: hostname", "entries.interface: none", 1)
	if weak == string(m) {
		t.Fatalf("no tag in the view's manifest:\n%s", m)
	}
	change := bridge.Files{"example-os/1-0/show-arp/manifest.yaml": []byte(weak)}
	_, resp := bridge.Writeback(f, change, bridge.WritebackOptions{})
	var ref bridge.CommandWideRefusal
	if err := json.Unmarshal(resp.Result, &ref); err != nil || ref.Kind != bridge.KindCommandWide || ref.Command != "example-os/commands/show-arp" || strings.Join(ref.Versions, " ") != "example-os/1-1/show-arp example-os/2-0/show-arp" {
		t.Fatalf("refusal = %+v (%v) %q", ref, err, resp.Error)
	}
	// A new number is no answer to it.
	if _, resp := bridge.Writeback(f, change, bridge.WritebackOptions{NewNumber: true}); resp.Error == "" {
		t.Error("a new number answered a command-wide refusal")
	}
	// Confirmed for fewer versions than it reaches: refused again.
	if _, resp := bridge.Writeback(f, change, bridge.WritebackOptions{CommandWide: []string{"example-os/1-1/show-arp"}}); resp.Error == "" {
		t.Error("a confirmation for 1-1 alone landed a change reaching 2-0")
	}
	if w, resp := bridge.Writeback(f, change, bridge.WritebackOptions{CommandWide: ref.Versions}); resp.Error != "" || len(w) == 0 {
		t.Errorf("confirmed: %v %q", w, resp.Error)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
