package guard_test

// Tests for #544: with CheckOtherFiles (what `gottp anonymize` writes in
// place or to --out), a value the anonymizer replaces in the samples that
// still stands, unaccepted, in a file of the parser it doesn't rewrite (its
// template, schema, manifest, notes) is a refusal: once the samples hold
// fakes, the guard no longer knows the real value. The host names are
// invented.

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

func anonymizeOther(t *testing.T, f fstest.MapFS, paths ...string) *guard.AnonymizeResult {
	t.Helper()
	res, err := guard.Anonymize(f, &guard.AnonymizeOptions{Key: testKey, Paths: paths, By: "Test Person", At: "2026-12-03T10:00:00Z", CheckOtherFiles: true})
	if err != nil {
		t.Fatalf("Anonymize: %v", err)
	}
	checkAnonymizeJSON(t, res)
	return res
}

// otherFileFailures returns the failures about file.
func otherFileFailures(res *guard.AnonymizeResult, file string) []guard.AnonymizeFailure {
	var out []guard.AnonymizeFailure
	for _, f := range res.Failures {
		if f.Path == file {
			out = append(out, f)
		}
	}
	return out
}

// checkRefusedFor checks res is refused for a copy in file, naming what
// the file is, with the value masked, and returns nothing to write.
func checkRefusedFor(t *testing.T, res *guard.AnonymizeResult, file, what string, real ...string) {
	t.Helper()
	if !res.Refused || len(res.Files) != 0 || len(res.Originals) != 0 || len(res.Mapping) != 0 || len(res.Changed) != 0 {
		t.Fatalf("not refused, or files returned: refused %v, files %d, failures %+v", res.Refused, len(res.Files), res.Failures)
	}
	got := otherFileFailures(res, file)
	if len(got) == 0 {
		t.Fatalf("no failure for %s: %+v", file, res.Failures)
	}
	for _, f := range got {
		if f.Check != guard.CheckLeftover {
			t.Errorf("check %q, want %q", f.Check, guard.CheckLeftover)
		}
		if !strings.Contains(f.Message, what) || !strings.Contains(f.Message, "doesn't rewrite") {
			t.Errorf("message doesn't say it is the %s the anonymizer doesn't rewrite: %s", what, f.Message)
		}
		for _, v := range real {
			if strings.Contains(strings.ToLower(f.Message), strings.ToLower(v)) {
				t.Errorf("message shows %q: %s", v, f.Message)
			}
		}
	}
	// The local report holds the real value, for the person's machine.
	found := false
	for _, e := range res.Report.Failures {
		if e.Path == file && e.Check == guard.CheckLeftover {
			for _, v := range real {
				found = found || strings.Contains(e.Message, v)
			}
		}
	}
	if !found {
		t.Errorf("the local report doesn't name the real value: %+v", res.Report.Failures)
	}
}

// A host name (and an address) the anonymizer replaces in the samples, left
// in the template's <doc>, the schema's description, a manifest comment or
// the notes, refuses the run, in any case and glued, and nothing is
// returned to write. Without CheckOtherFiles (MCP, zip export) the run
// goes on as before.
func TestAnonymizeRefusesCopiesInOtherFiles(t *testing.T) {
	manifest := anonManifest("show-interfaces", "show interfaces", "edge-1", "edge-2")
	schema := "module x {\n  namespace \"urn:example:x\";\n  prefix x;\n  description \"from CORE-RTR1\";\n" +
		"  container show-interfaces {\n    config false;\n    list interfaces {\n      key name;\n" +
		"      leaf name { type string; }\n      leaf hostname { type string; }\n      leaf ip { type string; }\n" +
		"      leaf mac { type string; }\n      leaf peer_as { type int64; }\n    }\n  }\n}\n"
	bound := strings.Replace(anonTmpl, `<group name="interfaces*">`, `<group name="interfaces*" yang="x:show-interfaces/interfaces">`, 1)
	for _, c := range []struct {
		name, file, what string
		files            map[string]string
		real             []string
	}{
		{"template doc", anonDir + "/template.ttp", "template", map[string]string{anonDir + "/template.ttp": anonTmpl + "<doc>\nCaptured on core-rtr1.\n</doc>\n"}, []string{"core-rtr1"}},
		{"schema description", anonDir + "/schema.yang", "schema", map[string]string{anonDir + "/schema.yang": schema, anonDir + "/template.ttp": bound}, []string{"core-rtr1"}},
		{"manifest comment", anonDir + "/manifest.yaml", "manifest", map[string]string{anonDir + "/manifest.yaml": strings.Replace(manifest, "provenance:", "# captured on core-rtr1\nprovenance:", 1)}, []string{"core-rtr1"}},
		{"notes glued", anonDir + "/notes.md", "notes", map[string]string{anonDir + "/notes.md": "Captured on core-rtr1x.\n"}, []string{"core-rtr1"}},
		{"notes address", anonDir + "/notes.md", "notes", map[string]string{anonDir + "/notes.md": "Mgmt at 10.0.3.77.\n"}, []string{"10.0.3.77"}},
		{"other notes file", anonDir + "/LAB.md", "notes", map[string]string{anonDir + "/LAB.md": "edge-sw2 is the lab switch\n"}, []string{"edge-sw2"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := anonLib(t, c.files)
			before := map[string]string{}
			for k, v := range f {
				before[k] = string(v.Data)
			}
			res := anonymizeOther(t, f)
			checkRefusedFor(t, res, c.file, c.what, c.real...)
			for k, v := range f {
				if before[k] != string(v.Data) {
					t.Fatalf("the input %s changed", k)
				}
			}
			// The same run without the check (MCP, zip export) isn't refused
			// for the copy.
			if res := anonymize(t, f); len(otherFileFailures(res, c.file)) != 0 {
				t.Fatalf("without CheckOtherFiles: %+v", res.Failures)
			}
		})
	}
}

// The check respects guard.yaml as the guard's copy search does: an
// acceptance of the value, as the sample holds it or as the copy is
// written, scoped to the file the copy is in or to its parser. One scoped
// to the sample alone doesn't cover the template.
func TestAnonymizeOtherFileCopyAccepted(t *testing.T) {
	tmpl := anonTmpl + "<doc>\nCaptured on CORE-RTR1.\n</doc>\n"
	for _, c := range []struct {
		name   string
		accept guard.Acceptance
		ok     bool
	}{
		{"file scope", acc("core-rtr1", guard.KindHostname, "template.ttp"), true},
		{"file scope as written", acc("CORE-RTR1", guard.KindHostname, "template.ttp"), true},
		{"parser scope as written", acc("CORE-RTR1", guard.KindHostname, "parser"), true},
		{"another file", acc("CORE-RTR1", guard.KindHostname, "notes.md"), false},
		{"another kind", acc("CORE-RTR1", guard.KindDomain, "template.ttp"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := anonLib(t, map[string]string{anonDir + "/template.ttp": tmpl})
			f[anonDir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(c.accept))}
			res := anonymizeOther(t, f)
			if !c.ok {
				checkRefusedFor(t, res, anonDir+"/template.ttp", "template", "core-rtr1")
				return
			}
			if res.Refused {
				t.Fatalf("refused: %+v", res.Failures)
			}
			// The sample's value is still replaced.
			fakeOf(t, res, "core-rtr1")
		})
	}
	// Scoped to the parser as the sample holds it: the value is kept
	// everywhere, so nothing is replaced and nothing refused.
	f := anonLib(t, map[string]string{anonDir + "/template.ttp": tmpl})
	f[anonDir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("core-rtr1", guard.KindHostname, "parser")))}
	if res := anonymizeOther(t, f); res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
}

// Files the anonymizer rewrites (the selected samples, their version
// evidence and approved outputs) and guard.yaml aren't other files; another
// sample's version evidence, which it doesn't rewrite, is. Values it
// doesn't look for (a short or all-digit one, a description's ordinary
// word) don't refuse.
func TestAnonymizeOtherFilesScope(t *testing.T) {
	m := anonManifest("show-interfaces", "show interfaces", "edge-1", "edge-2")
	ev := strings.Replace(m, "  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
		"  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n", 1)
	f := anonLib(t, map[string]string{
		anonDir + "/manifest.yaml":       ev,
		anonDir + "/evidence/edge-1.txt": "Example OS 1.2(3)A on core-rtr1\n",
		anonDir + "/notes.md":            "mtu 65001 and 1234, interface Gi0/0\n",
	})
	if res := anonymizeOther(t, f); res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	// Anonymizing edge-2 alone: edge-1's evidence isn't rewritten, so its
	// copy of core-rtr1 (replaced in edge-2) refuses.
	res := anonymizeOther(t, f, anonDir+"/samples/edge-2.txt")
	checkRefusedFor(t, res, anonDir+"/evidence/edge-1.txt", "version evidence", "core-rtr1")
}

// A multi-input set (format 2): a host name of one capture, left in the
// template, refuses the set.
func TestAnonymizeSetCopyInTemplate(t *testing.T) {
	f := setLibraryWith(t, setTmpl+"<doc>\nLab peer core-rtr7.\n</doc>\n", setLinks, setVersion)
	res, err := guard.Anonymize(f, &guard.AnonymizeOptions{Key: testKey, By: "tester", At: "2026-12-03T10:00:00Z", CheckOtherFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	checkRefusedFor(t, res, setDir+"/template.ttp", "template", "core-rtr7")
	// Accepted for the template: anonymized.
	f[setDir+"/guard.yaml"] = &fstest.MapFile{Data: []byte(guardYAML(acc("core-rtr7", guard.KindHostname, "template.ttp")))}
	res, err = guard.Anonymize(f, &guard.AnonymizeOptions{Key: testKey, By: "tester", At: "2026-12-03T10:00:00Z", CheckOtherFiles: true})
	if err != nil || res.Refused {
		t.Fatalf("accepted: %v %+v", err, res.Failures)
	}
	setFake(t, res, "core-rtr7")
}
