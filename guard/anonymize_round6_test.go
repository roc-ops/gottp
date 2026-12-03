package guard_test

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
)

// evidenceLib is reviewLib with one sample, edge-1, whose version evidence
// is evidence/edge-1.txt.
func evidenceLib(t *testing.T, tmpl, sample, evidence string) fstest.MapFS {
	t.Helper()
	f := reviewLib(t, tmpl, "", map[string]string{"edge-1": sample})
	f[reviewDir+"/manifest.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(anonManifest("show-review", "show review", "edge-1"),
		"    version_source: asserted\n", "    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n", 1))}
	f[reviewDir+"/evidence/edge-1.txt"] = &fstest.MapFile{Data: []byte(evidence)}
	return f
}

// The sixth review: a standalone copy of a replaced value in another case
// is replaced, in its case pattern; a host name glued to other letters or
// digits is still refused.
func TestAnonymizeReplacesCaseVariantsAndRefusesGluedHostNames(t *testing.T) {
	for _, c := range []struct {
		note    string
		refused bool
	}{
		{"CORE-RTR1", false}, {"Core-Rtr1", false}, {"core-rtr1x", true}, {"xcore-rtr1", true}, {"CORE-RTR1X", true},
	} {
		f := anonLib(t, nil)
		f[anonDir+"/samples/edge-2.txt"] = &fstest.MapFile{Data: []byte("interface Gi0/5 host core-rtr1 ip 172.20.1.9 mac 02:1a:2b:3c:4d:5e as 65001\nnote " + c.note + "\n")}
		f[anonDir+"/template.ttp"] = &fstest.MapFile{Data: []byte(anonTmpl + "<group name=\"notes\">\nnote {{ text }}\n</group>\n")}
		delete(f, anonDir+"/expected/edge-1.json")
		delete(f, anonDir+"/expected/edge-2.json")
		approveAll(t, f)
		res := anonymize(t, f)
		if !c.refused {
			if res.Refused {
				t.Fatalf("%s: refused: %+v", c.note, res.Failures)
			}
			after := overlay(f, res.Files)
			if g := scan(t, after); !g.Passed {
				t.Fatalf("%s: the guard blocks: %v", c.note, summary(g))
			}
			fake := fakeOf(t, res, "core-rtr1")
			want := fake
			if c.note == "CORE-RTR1" {
				want = strings.ToUpper(fake)
			}
			for _, p := range []string{anonDir + "/samples/edge-2.txt", anonDir + "/expected/edge-2.json"} {
				got := string(after[p].Data)
				if strings.Contains(strings.ToLower(got), "core-rtr1") {
					t.Errorf("%s: %s holds the host name:\n%s", c.note, p, got)
				}
				if !strings.Contains(got, want) {
					t.Errorf("%s: %s doesn't hold %q:\n%s", c.note, p, want, got)
				}
			}
			continue
		}
		if !res.Refused {
			t.Fatalf("%s: not refused", c.note)
		}
		var paths []string
		for _, fl := range res.Failures {
			if fl.Check != guard.CheckLeftover {
				t.Errorf("%s: failure %+v", c.note, fl)
			}
			paths = append(paths, fl.Path)
		}
		if want := []string{anonDir + "/expected/edge-2.json", anonDir + "/samples/edge-2.txt"}; !reflect.DeepEqual(sortedCopy(paths), want) {
			t.Errorf("%s: failure paths %v, want %v", c.note, paths, want)
		}
	}
}

// Version evidence holding the sample's host name in capitals is
// anonymized; glued to a letter, it is refused.
func TestAnonymizeCaseVariantAndGluedEvidence(t *testing.T) {
	for _, ev := range []string{"CORE-RTR1 uptime is 3 days\n", "core-rtr1x uptime is 3 days\n"} {
		f := anonLib(t, map[string]string{
			anonDir + "/evidence/edge-1.txt": ev,
			anonDir + "/manifest.yaml": strings.Replace(anonManifest("show-interfaces", "show interfaces", "edge-1", "edge-2"),
				"  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n",
				"  edge-1:\n    software_version: 1.2(3)A\n    version_source: evidence\n    version_evidence: evidence/edge-1.txt\n", 1),
		})
		res := anonymize(t, f)
		if strings.HasPrefix(ev, "CORE") {
			if res.Refused {
				t.Fatalf("%q: refused: %+v", ev, res.Failures)
			}
			got := string(overlay(f, res.Files)[anonDir+"/evidence/edge-1.txt"].Data)
			if want := strings.ToUpper(fakeOf(t, res, "core-rtr1")) + " uptime is 3 days\n"; got != want {
				t.Fatalf("evidence %q, want %q", got, want)
			}
			continue
		}
		if !res.Refused || len(res.Failures) != 1 || res.Failures[0].Check != guard.CheckLeftover || res.Failures[0].Path != anonDir+"/evidence/edge-1.txt" {
			t.Fatalf("%q: failures %+v", ev, res.Failures)
		}
	}
}

// A username or description is often an everyday word: its glued copies
// aren't leftovers, and a standalone copy in another case is replaced.
func TestAnonymizeUsernameAndDescriptionWords(t *testing.T) {
	t.Run("username admin", func(t *testing.T) {
		f := evidenceLib(t, "<group name=\"users*\">\nusername {{ username }} privilege {{ level | DIGIT }}\n</group>\n",
			"username admin privilege 15\n", "Gi0/1 is administratively down\n")
		res := anonymizeWith(t, testKey, f)
		if res.Refused {
			t.Fatalf("refused: %+v", res.Failures)
		}
		after := overlay(f, res.Files)
		if g := scan(t, after); !g.Passed {
			t.Fatalf("the guard blocks: %v", summary(g))
		}
		if got := string(after[reviewDir+"/evidence/edge-1.txt"].Data); got != "Gi0/1 is administratively down\n" {
			t.Fatalf("evidence %q", got)
		}
		if strings.Contains(string(after[reviewDir+"/samples/edge-1.txt"].Data), "admin ") {
			t.Fatalf("the username stayed: %s", after[reviewDir+"/samples/edge-1.txt"].Data)
		}
	})
	t.Run("description Management", func(t *testing.T) {
		f := evidenceLib(t, "<group name=\"interfaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} description {{ description }}\n</group>\n",
			"interface Gi0/0 description Management\n", "vrf management\n")
		res := anonymizeWith(t, testKey, f)
		if res.Refused {
			t.Fatalf("refused: %+v", res.Failures)
		}
		after := overlay(f, res.Files)
		if g := scan(t, after); !g.Passed {
			t.Fatalf("the guard blocks: %v", summary(g))
		}
		fake := fakeOf(t, res, "Management")
		if got, want := string(after[reviewDir+"/evidence/edge-1.txt"].Data), "vrf "+strings.ToLower(fake)+"\n"; got != want {
			t.Fatalf("evidence %q, want %q", got, want)
		}
	})
}

// A host name glued into a longer word is refused, and the advice says to
// accept a common word in guard.yaml; accepting it lets the run through.
func TestAnonymizeGluedCommonWordAdvice(t *testing.T) {
	tmpl := "<group name=\"system\">\nhostname {{ hostname }}\n</group>\n"
	f := evidenceLib(t, tmpl, "hostname Router\n", "routerboot 6.1\n")
	res := anonymizeWith(t, testKey, f)
	if !res.Refused || len(res.Failures) != 1 || res.Failures[0].Check != guard.CheckLeftover || res.Failures[0].Path != reviewDir+"/evidence/edge-1.txt" {
		t.Fatalf("failures %+v", res.Failures)
	}
	msg := res.Failures[0].Message
	if !strings.Contains(msg, "accept the value in guard.yaml") || strings.Contains(msg, "Router\"") {
		t.Fatalf("message %q", msg)
	}
	f[reviewDir+"/guard.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\naccepted:\n  - value: Router\n    kind: hostname\n    scope: parser\n    reason: a common word\n    accepted_by: Example Person\n    accepted_at: \"2026-12-01T09:00:00Z\"\n")}
	if res := anonymizeWith(t, testKey, f); res.Refused {
		t.Fatalf("refused with the value accepted: %+v", res.Failures)
	}
}

// ValuesFrom: a sample left out of the run still supplies its values, so a
// copy of them in another sample's files is replaced; the source sample's
// own files aren't rewritten.
func TestAnonymizeValuesFrom(t *testing.T) {
	f := reviewLib(t, "<group name=\"hosts*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname }}\n</group>\n<group name=\"notes\">\nnote {{ text | ORPHRASE }}\n</group>\n", "", map[string]string{
		"edge-1": "interface Gi0/0 host core-rtr1\n",
		"edge-2": "interface Gi0/1 host lab-sw5\nnote uplink core-rtr1\n",
	})
	edge1, edge2 := reviewDir+"/samples/edge-1.txt", reviewDir+"/samples/edge-2.txt"
	without := anonymizeWith(t, testKey, f, edge2)
	if got := string(overlay(f, without.Files)[edge2].Data); !strings.Contains(got, "core-rtr1") {
		t.Fatalf("without ValuesFrom the note is expected to keep the value (the test's premise): %s", got)
	}
	res, err := guard.Anonymize(f, &guard.AnonymizeOptions{Key: testKey, Paths: []string{edge2}, ValuesFrom: []string{edge1}, By: "Test Person", At: "2026-12-02T10:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Refused {
		t.Fatalf("refused: %+v", res.Failures)
	}
	after := overlay(f, res.Files)
	if got := string(after[edge2].Data); strings.Contains(strings.ToLower(got), "core-rtr1") || !strings.Contains(got, fakeOf(t, res, "core-rtr1")) {
		t.Fatalf("edge-2 %q", got)
	}
	for _, file := range res.Files {
		if strings.Contains(file.Path, "edge-1") {
			t.Fatalf("the source sample was rewritten: %s", file.Path)
		}
	}
	if !reflect.DeepEqual(res.Samples, []guard.AnonymizedSample{{Parser: reviewDir, Sample: "edge-2", Replaced: res.Samples[0].Replaced}}) {
		t.Fatalf("samples %+v", res.Samples)
	}
	// A ValuesFrom path that names nothing is an error.
	if _, err := guard.Anonymize(f, &guard.AnonymizeOptions{Key: testKey, Paths: []string{edge2}, ValuesFrom: []string{"nope"}, By: "Test Person", At: "2026-12-02T10:00:00Z"}); err == nil {
		t.Fatal("no error for a missing ValuesFrom path")
	}
}

// HoldsCopy is the leftover rule.
func TestHoldsCopy(t *testing.T) {
	for _, c := range []struct {
		text, kind, value string
		want              bool
	}{
		{"uplink CORE-RTR1 up", guard.KindHostname, "core-rtr1", true},
		{"uplink core-rtr1x up", guard.KindHostname, "core-rtr1", true},
		{"Gi0/1 is administratively down", guard.KindUsername, "admin", false},
		{"user ADMIN", guard.KindUsername, "admin", true},
		{"vrf management", guard.KindDescription, "Management", true},
		{"mtu 7", guard.KindASN, "7", false},
	} {
		if got := guard.HoldsCopy(c.text, c.kind, c.value); got != c.want {
			t.Errorf("HoldsCopy(%q, %s, %q) = %v", c.text, c.kind, c.value, got)
		}
	}
}
