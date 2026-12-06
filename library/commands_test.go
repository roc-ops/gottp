package library_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
)

// #662: what a front end shows of a library arranged by command — each
// command's templates and revisions with the versions using them, and its
// samples by software version — is the engine's reading, not the front
// end's.
func TestCommandsAndVersionLists(t *testing.T) {
	f := sharedFS(t)
	f["example-os/commands/show-arp/schema.yaml"] = &fstest.MapFile{Data: []byte("revisions:\n  1:\n    date: \"2026-12-01\"\n    sha256: " + sha256Of(t, f, "example-os/commands/show-arp/schema/1.yang") + "\n")}
	lib, err := library.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	cmds := lib.Commands()
	if len(cmds) != 1 {
		t.Fatalf("commands = %+v", cmds)
	}
	c := cmds[0]
	if c.Dir != sharedCmd || c.Command != "show arp" || c.Platform != "example-os" {
		t.Errorf("command = %+v", c)
	}
	got, _ := json.Marshal(c.Templates)
	want := `[{"accepted":"2026-12-06T10:00:00Z","generator":"human","gottp_version":"v0.5.0","number":1,"path":"example-os/commands/show-arp/templates/1.ttp","ref":"example-os/commands/show-arp/templates/1","schema":1,"users":["example-os/1-0/show-arp","example-os/1-1/show-arp"]},` +
		`{"accepted":"2026-12-06T10:00:00Z","generator":"human","gottp_version":"v0.5.0","number":2,"path":"example-os/commands/show-arp/templates/2.ttp","ref":"example-os/commands/show-arp/templates/2","schema":2,"users":["example-os/2-0/show-arp"]}]`
	if string(got) != want {
		t.Errorf("templates:\n got %s\nwant %s", got, want)
	}
	if len(c.Revisions) != 2 || c.Revisions[0].Published == nil || c.Revisions[0].Published.Date != "2026-12-01" || c.Revisions[1].Published != nil {
		t.Errorf("revisions = %+v", c.Revisions)
	}
	if u := c.Revisions[1].Users; len(u) != 1 || u[0] != "example-os/2-0/show-arp" {
		t.Errorf("revision 2 users = %v", u)
	}
	if len(c.Versions) != 3 {
		t.Fatalf("versions = %+v", c.Versions)
	}
	v := c.Versions[1]
	if v.Folder != "1-1" || v.SoftwareVersion != "1.1" || v.Parser != "example-os/1-1/show-arp" || v.Template != 1 || v.Schema != 1 {
		t.Errorf("1-1 = %+v", v)
	}
	if len(v.Samples) != 1 || v.Samples[0].Name != "lab-1" || v.Samples[0].Hardware != "EX-9000-48" || v.Samples[0].VersionSource != "asserted" || v.Samples[0].SoftwareVersion != "1.1" {
		t.Errorf("1-1 samples = %+v", v.Samples)
	}

	lists := lib.VersionLists()
	got, _ = json.Marshal(lists)
	want = `[{"commands":{"show-arp":{"schema":1,"template":1}},"folder":"1-0","path":"example-os/versions/1-0.yaml","platform":"example-os","software_version":"1.0"},` +
		`{"commands":{"show-arp":{"schema":1,"template":1}},"folder":"1-1","path":"example-os/versions/1-1.yaml","platform":"example-os","software_version":"1.1"},` +
		`{"commands":{"show-arp":{"schema":2,"template":2}},"folder":"2-0","path":"example-os/versions/2-0.yaml","platform":"example-os","software_version":"2.0"}]`
	if string(got) != want {
		t.Errorf("version lists:\n got %s\nwant %s", got, want)
	}
}

func sha256Of(t *testing.T, f fstest.MapFS, p string) string {
	t.Helper()
	sum := sha256.Sum256(f[p].Data)
	return hex.EncodeToString(sum[:])
}
