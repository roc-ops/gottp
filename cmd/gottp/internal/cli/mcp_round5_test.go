package cli_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/cmd/gottp/internal/cli"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
)

// digestsIn collects every library_digest value anywhere in v.
func digestsIn(v any, out *[]string) {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			if s, ok := e.(string); ok && k == "library_digest" {
				*out = append(*out, s)
				continue
			}
			digestsIn(e, out)
		}
	case []any:
		for _, e := range v {
			digestsIn(e, out)
		}
	}
}

// diskTree reads the library at root as the server does: every file but
// dotfiles and dot folders.
func diskTree(t *testing.T, root string) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	err := fs.WalkDir(os.DirFS(root), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			out[p] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
			return nil
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		out[p] = &fstest.MapFile{Data: data, Mode: 0o644}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func treeDigest(t *testing.T, fsys fs.FS) string {
	t.Helper()
	d, err := library.Digest(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Every MCP reply carries the server's keyed digest of the library, never
// the real one: under --anonymize a client could otherwise rebuild the raw
// library from the anonymized copy plus a guess of a host name and check
// the guess against the digest (the fifth review's repro).
func TestMCPDigestIsKeyed(t *testing.T) {
	isolateConfig(t)
	root := hostsLibrary(t, "")
	if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
		t.Fatalf("key new: %+v", r)
	}
	samplePath := hostsDir + "/samples/edge-1.txt"
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"list_parsers", nil},
		{"read_parser", map[string]any{"parser": hostsDir}},
		{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}},
		{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}},
		{"parse", map[string]any{"parser": hostsDir, "text": "interface Gi0/9 host lab-sw9\n"}},
		{"check", map[string]any{"parser": hostsDir}},
		{"infer_schema", map[string]any{"parser": hostsDir}},
		{"run_tests", nil},
	}
	raw := diskTree(t, root)
	realDigest := treeDigest(t, raw)
	realHex := realDigest[strings.LastIndex(realDigest, ":")+1:]

	// The anonymized copy the server serves, made here as it does.
	cfg, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	keyData, err := os.ReadFile(filepath.Join(cfg, "gottp", "keys", libraryID(t, root)))
	if err != nil {
		t.Fatal(err)
	}
	key, err := guard.DecodeKey(keyData)
	if err != nil {
		t.Fatal(err)
	}
	res, err := guard.Anonymize(raw, &guard.AnonymizeOptions{Key: key, Paths: []string{samplePath}, By: "gottp mcp --anonymize", At: mcpNow().UTC().Format(time.RFC3339)})
	if err != nil || res.Refused {
		t.Fatalf("anonymize: %v %+v", err, res)
	}
	anon := fstest.MapFS{}
	for p, f := range raw {
		anon[p] = f
	}
	for _, f := range res.Files {
		anon[f.Path] = &fstest.MapFile{Data: f.Data, Mode: 0o644}
	}
	anonDigest := treeDigest(t, anon)

	var first []string
	for i, anonymize := range []bool{true, false} {
		cs := connect(t, cli.MCPConfig{Library: root, Anonymize: anonymize})
		var all []string
		for round := 0; round < 2; round++ {
			for _, c := range calls {
				r := call(t, cs, c.tool, c.args)
				if !anonymize && r.isError && (strings.HasPrefix(r.text, mcpserver.GuardBlockMessage) || strings.HasPrefix(r.text, mcpserver.WithheldMessage)) {
					// Raw host names: blocked or withheld, with no digest.
					continue
				}
				if r.isError {
					t.Fatalf("anonymize=%v %s %v: %s", anonymize, c.tool, c.args, r.text)
				}
				var ds []string
				digestsIn(r.data, &ds)
				if len(ds) == 0 {
					t.Fatalf("anonymize=%v %s %v: no library_digest:\n%s", anonymize, c.tool, c.args, r.text)
				}
				all = append(all, ds...)
				if strings.Contains(r.text, realHex) {
					t.Errorf("anonymize=%v %s: carries the real digest", anonymize, c.tool)
				}
				if anonymize && c.tool == "read_parser" && c.args["parser"] == hostsDir {
					// The reconstruction above is what the server serves.
					samples, _ := r.data["samples"].([]any)
					if len(samples) != 1 || samples[0].(map[string]any)["text"] != string(anon[samplePath].Data) {
						t.Fatalf("the anonymized sample served isn't the one rebuilt here:\n%s", r.text)
					}
				}
			}
		}
		for _, d := range all {
			if d != all[0] {
				t.Fatalf("anonymize=%v: digests differ across tools or calls: %q", anonymize, all)
			}
		}
		d := all[0]
		if !strings.HasPrefix(d, mcpserver.KeyedDigestPrefix) || len(d) != len(mcpserver.KeyedDigestPrefix)+64 {
			t.Fatalf("anonymize=%v: digest %q is not hmac-sha256:<hex>", anonymize, d)
		}
		if d == realDigest || strings.Contains(d, realHex) || d == anonDigest || strings.Contains(d, anonDigest[strings.LastIndex(anonDigest, ":")+1:]) {
			t.Fatalf("anonymize=%v: the reply digest %q is a plain digest (raw %q, anonymized %q)", anonymize, d, realDigest, anonDigest)
		}
		if i == 1 && d == first[0] {
			t.Fatalf("two servers share a digest key")
		}
		first = all
	}

	// The repro: rebuild the raw library from the anonymized copy and a
	// guess of the sample. Even the right guess can't be checked.
	if !strings.Contains(string(anon[samplePath].Data), "interface Gi0/0 host ") {
		t.Fatalf("unexpected anonymized sample %q", anon[samplePath].Data)
	}
	for _, guess := range []string{hostsSample, strings.ReplaceAll(hostsSample, "edge-sw2", "edge-sw3")} {
		g := fstest.MapFS{}
		for p, f := range raw {
			g[p] = f
		}
		g[samplePath] = &fstest.MapFile{Data: []byte(guess), Mode: 0o644}
		gd := treeDigest(t, g)
		for _, d := range first {
			if d == gd || strings.Contains(d, gd[strings.LastIndex(gd, ":")+1:]) {
				t.Fatalf("guess %q checks against the reply digest", guess)
			}
		}
	}
}

// The keyed digest still changes whenever the library does: save_parser's
// reply carries the new state's, and list_parsers shows the same after.
func TestMCPDigestChangesAfterSave(t *testing.T) {
	root := approvedLibrary(t)
	cs := connect(t, cli.MCPConfig{Library: root, AllowWrite: true})
	digestOfReply := func(r toolResult) string {
		t.Helper()
		if r.isError {
			t.Fatalf("%s", r.text)
		}
		d, _ := r.data["library_digest"].(string)
		if !strings.HasPrefix(d, mcpserver.KeyedDigestPrefix) {
			t.Fatalf("digest %q is not keyed", d)
		}
		return d
	}
	d1 := digestOfReply(call(t, cs, "list_parsers", nil))
	if d := digestOfReply(call(t, cs, "list_parsers", nil)); d != d1 {
		t.Fatalf("the digest changed with the library unchanged: %q then %q", d1, d)
	}
	saved := digestOfReply(call(t, cs, "save_parser", map[string]any{
		"platform": "Example OS", "software_version": "2.0(1)", "command": "show clock",
		"template": clockTmpl, "model_id": "example-model",
	}))
	d2 := digestOfReply(call(t, cs, "list_parsers", nil))
	if d2 == d1 || saved != d2 {
		t.Fatalf("before %q, save reply %q, after %q", d1, saved, d2)
	}
	if real := digestOf(t, root); d2 == real || strings.Contains(d2, real[strings.LastIndex(real, ":")+1:]) {
		t.Fatalf("the reply digest is the real one")
	}
}

// hostsEvidenceLibrary is hostsLibrary (person-made) with version evidence
// for edge-1.
func hostsEvidenceLibrary(t *testing.T, evidence string) string {
	t.Helper()
	root := hostsLibrary(t, "")
	writeTree(t, root, map[string]string{
		hostsDir + "/manifest.yaml": "format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show hosts\ncommand_stem: show-hosts\nprovenance:\n  generator: human\n" +
			"samples:\n  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n",
		hostsDir + "/evidence/edge-1.txt": evidence,
	})
	return root
}

// Under --anonymize, version evidence holding a sample's host name in
// another case, or glued to a letter, is a leftover: the sample is
// withheld, and no reply holds the name in any case.
func TestMCPAnonymizeWithholdsACaseVariantLeftover(t *testing.T) {
	for _, ev := range []string{"CORE-RTR1 uptime is 3 days\n", "core-rtr1x uptime is 3 days\n"} {
		isolateConfig(t)
		root := hostsEvidenceLibrary(t, ev)
		if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
			t.Fatalf("key new: %+v", r)
		}
		cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
		for _, c := range []struct {
			tool string
			args map[string]any
		}{
			{"list_parsers", nil},
			{"read_parser", map[string]any{"parser": hostsDir}},
			{"read_parser", map[string]any{"parser": hostsDir + "/samples/edge-1"}},
			{"parse", map[string]any{"parser": hostsDir, "sample": "edge-1"}},
			{"check", map[string]any{"parser": hostsDir}},
			{"infer_schema", map[string]any{"parser": hostsDir}},
			{"run_tests", nil},
		} {
			r := call(t, cs, c.tool, c.args)
			if strings.Contains(strings.ToLower(r.text), "core-rtr1") {
				t.Errorf("%q %s %v: holds the host name:\n%s", ev, c.tool, c.args, r.text)
			}
		}
		r := call(t, cs, "read_parser", map[string]any{"parser": hostsDir})
		if r.isError || !strings.Contains(r.text, `"withheld"`) || !strings.Contains(r.text, hostsDir+"/samples/edge-1.txt") {
			t.Fatalf("%q: edge-1 isn't withheld:\n%s", ev, r.text)
		}
	}
}

// A self-check failure other than a sample to withhold fails the call with
// a fixed message and the paths of the files involved only: no preview,
// rule name or count, so a hit and a miss read the same.
func TestMCPAnonymizeSelfCheckFailureIsFixed(t *testing.T) {
	// The template only matches host names of one shape, so anonymizing
	// changes the parse.
	tmpl := "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"core-[a-z0-9]+\") }}\n</group>\n"
	var replies []toolResult
	for _, sample := range []string{"interface Gi0/0 host core-rtr1\n", "interface Gi0/0 host core-sw77\ninterface Gi0/1 host core-sw78\n"} {
		isolateConfig(t)
		root := hostsLibrary(t, "")
		writeTree(t, root, map[string]string{hostsDir + "/template.ttp": tmpl, hostsDir + "/samples/edge-1.txt": sample})
		if r := run(t, root, "anonymize", "key", "new"); r.code != 0 {
			t.Fatalf("key new: %+v", r)
		}
		cs := connect(t, cli.MCPConfig{Library: root, Anonymize: true})
		r := call(t, cs, "list_parsers", nil)
		want := mcpserver.AnonymizedNotice + "\n" + mcpserver.SelfCheckMessage + " " + hostsDir + "/samples/edge-1.txt."
		if !r.isError || r.text != want {
			t.Fatalf("%q: reply\n%s\nwant\n%s", sample, r.text, want)
		}
		replies = append(replies, r)
	}
	if replies[0].text != replies[1].text || replies[0].isError != replies[1].isError {
		t.Fatalf("hit and miss differ:\n%s\n%s", replies[0].text, replies[1].text)
	}
}
