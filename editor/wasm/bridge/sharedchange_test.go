package bridge_test

import (
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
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
	w, resp := bridge.Writeback(f, bridge.Files{"example-os/1-0/show-arp/template.ttp": []byte(upper)})
	if resp == nil || resp.Error == "" || len(w) != 0 {
		t.Fatalf("written: %v %+v", w, resp)
	}
	if !strings.Contains(resp.Error, "lab-1") {
		t.Errorf("error %q doesn't name the problem", resp.Error)
	}
}
