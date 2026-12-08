package library_test

import (
	"io/fs"
	"path"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// #657 (ADR 0006): each revision an export publishes gets a revision
// label, classified against the revision its draft was based on; an
// incompatible one needs a person's confirmation.

const arpModule = "example-os-show-arp"

// labelOpts are export options that confirm nothing.
func labelOpts(now time.Time) library.BundleOptions {
	return library.BundleOptions{Platforms: []string{"example-os"}, GottpVersion: "v0.5.0", Now: now}
}

func exportLabels(t *testing.T, f fstest.MapFS, opts library.BundleOptions) *library.BundleResult {
	t.Helper()
	res, err := library.ExportBundle(f, opts)
	if err != nil {
		t.Fatal(err)
	}
	checkBundleJSON(t, res)
	return res
}

// labelOf is the label the export gives revision n of show-arp.
func labelOf(t *testing.T, res *library.BundleResult, n int) library.RevisionLabel {
	t.Helper()
	for _, l := range res.Labels {
		for _, r := range l.Revisions {
			if l.Module == arpModule && r == n {
				return l
			}
		}
	}
	t.Fatalf("no label for revision %d: %+v", n, res.Labels)
	return library.RevisionLabel{}
}

// changeSchema writes software version dir's schema with each old (of
// old, new pairs) replaced by its new, through Writeback.
func changeSchema(t *testing.T, f fstest.MapFS, dir string, pairs ...string) {
	t.Helper()
	s := string(viewFile(f, dir+"/schema.yang"))
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(s, pairs[i]) {
			t.Fatalf("%q isn't in %s:\n%s", pairs[i], dir, s)
		}
		s = strings.Replace(s, pairs[i], pairs[i+1], 1)
	}
	real, err := library.Writeback(f, []parser.File{{Path: dir + "/schema.yang", Data: []byte(s)}})
	if err != nil {
		t.Fatal(err)
	}
	apply(f, real)
}

func revisionsConfig(t *testing.T, f fstest.MapFS) *library.RevisionsConfig {
	t.Helper()
	file := f[sharedCmd+"/schema.yaml"]
	if file == nil {
		return &library.RevisionsConfig{}
	}
	rc, err := library.ParseRevisionsConfig(file.Data)
	if err != nil {
		t.Fatal(err)
	}
	return rc
}

const optionalLeaf = "      leaf mac {\n        type mac-address;\n        mandatory true;\n      }\n"

func TestRevisionLabels(t *testing.T) {
	f := sharedFS(t)
	// Revision 2 (2.0) was made from revision 1 and adds a mandatory
	// leaf: an incompatible change.
	f[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte("drafts:\n  2:\n    based_on: 1\n")}
	day := exportNow

	// The first export: revision 1 is the module's first, 1.0.0;
	// revision 2 is 2.0.0 and incompatible, and the export stops until a
	// person confirms it.
	one := exportLabels(t, f, labelOpts(day))
	// The proof still runs, so its failures are reported too.
	if one.Passed || len(one.Files) != 0 || len(one.Proof) == 0 {
		t.Fatalf("an unconfirmed export passed, wrote or wasn't proved: %+v", one)
	}
	if l := labelOf(t, one, 1); l.Label != "1.0.0" || l.Class != library.LabelFirst || l.Incompatible {
		t.Errorf("revision 1: %+v", l)
	}
	l2 := labelOf(t, one, 2)
	if l2.Label != "2.0.0" || l2.Class != parser.ChangeIncompatible || !l2.Incompatible || l2.Confirmed || l2.BasedOn != "1.0.0" {
		t.Errorf("revision 2: %+v", l2)
	}
	if !hasChange(l2, "/show-arp/entries/age", "mandatory") {
		t.Errorf("revision 2's changes don't name the new mandatory leaf: %+v", l2.Changes)
	}
	if un := one.Unconfirmed(); len(un) != 1 || un[0].Label != "2.0.0" {
		t.Errorf("unconfirmed %+v", un)
	}

	opts := labelOpts(day)
	opts.ConfirmIncompatible = listed(one)
	one = mustExport(t, f, opts)
	if l := labelOf(t, one, 2); !l.Confirmed {
		t.Errorf("confirmed: %+v", l)
	}
	// Labels are in bundle.yaml, never in a module's text.
	files := fileMap(one.Files)
	if !strings.Contains(files["example-os/bundle.yaml"], "label: 2.0.0") || !strings.Contains(files["example-os/bundle.yaml"], "incompatible: true") {
		t.Errorf("bundle.yaml:\n%s", files["example-os/bundle.yaml"])
	}
	for p, text := range files {
		if strings.HasSuffix(p, ".yang") && (strings.Contains(text, "1.0.0") || strings.Contains(text, "2.0.0") || strings.Contains(text, "ysv") || strings.Contains(text, "non-backwards")) {
			t.Errorf("%s holds a label:\n%s", p, text)
		}
	}
	recordInto(t, f, one)
	rc := revisionsConfig(t, f)
	if rc.Revisions[1].Label != "1.0.0" || rc.Revisions[2].Label != "2.0.0" || !rc.Revisions[2].Incompatible || rc.Revisions[2].BasedOn != 1 || len(rc.Drafts) != 0 {
		t.Fatalf("schema.yaml: %+v", rc)
	}
	// Over the previous bundle, nothing new is labelled, and the recorded
	// labels need no confirmation again; the digests check out.
	prev := previousOf(one)
	again := labelOpts(day.Add(24 * time.Hour))
	again.Previous = prev
	re := mustExport(t, f, again)
	if len(re.Labels) != 0 {
		t.Errorf("labelled again: %+v", re.Labels)
	}

	// Two lines: 1.1 adds an optional leaf to revision 1. Writeback makes
	// revision 3, based on 1; it is 1.1.0, not 3.0.0.
	changeSchema(t, f, shared11, optionalLeaf, optionalLeaf+"      leaf flags {\n        type string;\n      }\n")
	if d := revisionsConfig(t, f).Drafts[3]; d.BasedOn != 1 {
		t.Fatalf("revision 3's based_on: %+v", revisionsConfig(t, f))
	}
	two := exportLabels(t, f, labelOpts(day.Add(48*time.Hour)))
	if l := labelOf(t, two, 3); l.Label != "1.1.0" || l.Class != parser.ChangeCompatible || l.Incompatible || l.BasedOn != "1.0.0" || !two.Passed {
		t.Fatalf("revision 3: %+v (passed %v, problems %+v)", l, two.Passed, two.Problems)
	}
	recordInto(t, f, two)

	// A description-only change of 1.1's: revision 4, based on 3, a
	// patch on 1.1.0.
	changeSchema(t, f, shared11, "  container show-arp {\n", "  container show-arp {\n    description \"The ARP table.\";\n")
	three := exportLabels(t, f, labelOpts(day.Add(72*time.Hour)))
	if l := labelOf(t, three, 4); l.Label != "1.1.1" || l.Class != parser.ChangePatch || l.BasedOn != "1.1.0" || !three.Passed {
		t.Fatalf("revision 4: %+v", l)
	}
	recordInto(t, f, three)

	// The same description on 1.0: revision 5, based on 1. It lacks 1.1.0's
	// leaf, so it is not compatible with every revision of major line 1:
	// the next free major.
	changeSchema(t, f, shared10, "  container show-arp {\n", "  container show-arp {\n    description \"The ARP table.\";\n")
	four := exportLabels(t, f, labelOpts(day.Add(96*time.Hour)))
	l5 := labelOf(t, four, 5)
	if l5.Label != "3.0.0" || !l5.Incompatible || four.Passed {
		t.Fatalf("revision 5: %+v", l5)
	}
	if !hasChangeAgainst(l5, "1.1.0", "/show-arp/entries/flags", "removed") {
		t.Errorf("revision 5's changes don't say it lacks 1.1.0's leaf: %+v", l5.Changes)
	}

	// Removing a node from 1.1 (revision 6, based on 4): the next free
	// major, incompatible, refused without a confirmation.
	g := cloneFS(f)
	changeSchema(t, g, shared11, "      leaf flags {\n        type string;\n      }\n", "", "The ARP table.", "ARP entries.")
	opts = labelOpts(day.Add(96 * time.Hour))
	five := exportLabels(t, g, labelOpts(day.Add(96*time.Hour)))
	opts.ConfirmIncompatible = listed(five)
	l6 := labelOf(t, five, 6)
	if l6.Label != "4.0.0" || !l6.Incompatible || five.Passed || !hasChangeAgainst(l6, "1.1.1", "/show-arp/entries/flags", "removed") {
		t.Fatalf("revision 6: %+v (5 is %+v)", l6, labelOf(t, five, 5))
	}
	if five = mustExport(t, g, opts); labelOf(t, five, 6).Label != "4.0.0" {
		t.Fatalf("confirmed: %+v", five.Labels)
	}
}

func hasChange(l library.RevisionLabel, path, word string) bool {
	for _, c := range l.Changes {
		if c.Path == path && strings.Contains(c.Message, word) {
			return true
		}
	}
	return false
}

func hasChangeAgainst(l library.RevisionLabel, against, path, word string) bool {
	for _, c := range l.Changes {
		if c.Against == against && c.Path == path && strings.Contains(c.Message, word) {
			return true
		}
	}
	return false
}

// A draft with no based_on that isn't the module's first can't be
// classified: incompatible, with the reason.
func TestRevisionLabelWithNoBasedOn(t *testing.T) {
	f := sharedFS(t)
	res := exportLabels(t, f, labelOpts(exportNow))
	l := labelOf(t, res, 2)
	if l.Label != "2.0.0" || !l.Incompatible || !hasChange(l, "module", "no based_on") {
		t.Errorf("revision 2: %+v", l)
	}
}

// listed names each unconfirmed revision of res as a confirmation does.
func listed(res *library.BundleResult) []string {
	var out []string
	for _, l := range res.Unconfirmed() {
		out = append(out, l.Module+"@"+l.Date)
	}
	return out
}

// confirmedExport exports f, confirming what it lists.
func confirmedExport(t *testing.T, f fstest.MapFS, opts library.BundleOptions) *library.BundleResult {
	t.Helper()
	opts.ConfirmIncompatible = append(opts.ConfirmIncompatible, listed(exportLabels(t, f, opts))...)
	return mustExport(t, f, opts)
}

// A person may raise a class, never lower one; a raise to incompatible
// confirms it. Raises and confirmations name one revision each.
func TestRevisionLabelRaise(t *testing.T) {
	f := sharedFS(t)
	f[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte("drafts:\n  2:\n    based_on: 1\n")}
	recordInto(t, f, confirmedExport(t, f, labelOpts(exportNow)))

	changeSchema(t, f, shared11, "  container show-arp {\n", "  container show-arp {\n    description \"The ARP table.\";\n")
	opts := labelOpts(exportNow.Add(24 * time.Hour))
	plain := mustExport(t, f, opts)
	l3 := labelOf(t, plain, 3)
	if l3.Label != "1.0.1" || l3.Class != parser.ChangePatch || l3.StepFrom != "1.0.0" {
		t.Fatalf("revision 3: %+v", l3)
	}
	ref := arpModule + "@" + l3.Date
	opts.Raise = map[string]string{ref: parser.ChangeCompatible}
	res := mustExport(t, f, opts)
	if l := labelOf(t, res, 3); l.Label != "1.1.0" || l.Class != parser.ChangeCompatible || !l.Raised {
		t.Errorf("raised to compatible: %+v", l)
	}
	opts.Raise = map[string]string{ref: parser.ChangeIncompatible}
	res = mustExport(t, f, opts)
	if l := labelOf(t, res, 3); l.Label != "3.0.0" || !l.Incompatible || !l.Confirmed || !l.Raised {
		t.Errorf("raised to incompatible: %+v", l)
	}
	// A raise naming no revision the export labels is a problem.
	opts.Raise = map[string]string{arpModule + "@2020-01-01": parser.ChangeCompatible}
	if res, err := library.ExportBundle(f, opts); err != nil || res.Passed || !problemSays(res, "labels no revision of that name") {
		t.Errorf("a raise of nothing: %v %+v", err, res.Problems)
	}
	// A raise of a revision labelled already says so; an impossible date
	// is refused.
	recorded := revisionsConfig(t, f).Revisions[1].Date
	opts.Raise = map[string]string{arpModule + "@" + recorded: parser.ChangeIncompatible}
	if res, err := library.ExportBundle(f, opts); err != nil || res.Passed || !problemSays(res, "is labelled 1.0.0 already") {
		t.Errorf("a raise of a labelled revision: %v %+v", err, res.Problems)
	}
	opts.Raise = map[string]string{arpModule + "@2026-02-30": parser.ChangeIncompatible}
	if _, err := library.ExportBundle(f, opts); err == nil || !strings.Contains(err.Error(), "is not a date") {
		t.Errorf("a raise of 2026-02-30: %v", err)
	}
	c := labelOpts(exportNow)
	c.ConfirmIncompatible = []string{arpModule + "@2026-02-30"}
	if _, err := library.ExportBundle(f, c); err == nil || !strings.Contains(err.Error(), "is not a date") {
		t.Errorf("a confirmation of 2026-02-30: %v", err)
	}
	// The module-only form is gone.
	opts.Raise = map[string]string{arpModule: parser.ChangeCompatible}
	if _, err := library.ExportBundle(f, opts); err == nil {
		t.Error("a raise of a module: no error")
	}

	// Never lowered: revision 2 is incompatible, and compatible is
	// lower. A first revision has no class to raise.
	h := sharedFS(t)
	h[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte("drafts:\n  2:\n    based_on: 1\n")}
	first := exportLabels(t, h, labelOpts(exportNow))
	opts = labelOpts(exportNow)
	opts.Raise = map[string]string{arpModule + "@" + labelOf(t, first, 2).Date: parser.ChangeCompatible}
	res, err := library.ExportBundle(h, opts)
	if err != nil || res.Passed || !problemSays(res, "never lower one") {
		t.Errorf("lowered: %v %+v", err, res.Problems)
	}
	// #677: a raise to incompatible of a revision the classifier calls
	// incompatible already confirms it (asking for incompatible states the
	// intent); the class isn't raised.
	if l := labelOf(t, first, 2); !l.Incompatible || l.Confirmed {
		t.Fatalf("revision 2 unconfirmed first: %+v", l)
	}
	opts.Raise = map[string]string{arpModule + "@" + labelOf(t, first, 2).Date: parser.ChangeIncompatible}
	res, err = library.ExportBundle(h, opts)
	if err != nil || !res.Passed || len(res.Unconfirmed()) != 0 {
		t.Errorf("raised to incompatible, incompatible already: %v %+v %+v", err, res.Problems, res.Unconfirmed())
	} else if l := labelOf(t, res, 2); l.Label != labelOf(t, first, 2).Label || !l.Incompatible || !l.Confirmed || l.Raised {
		t.Errorf("raised to incompatible, incompatible already: %+v", l)
	}
	opts.Raise = map[string]string{arpModule + "@" + labelOf(t, first, 1).Date: parser.ChangeIncompatible}
	res, err = library.ExportBundle(h, opts)
	if err != nil || res.Passed || !problemSays(res, "no class to raise") {
		t.Errorf("raised a first revision: %v %+v", err, res.Problems)
	}
	opts.Raise = map[string]string{ref: "patch"}
	if _, err := library.ExportBundle(h, opts); err == nil {
		t.Error("a raise to patch: no error")
	}
}

// S2: a confirmation names one revision. With two incompatible revisions
// of one module in an export, confirming one leaves the other
// unconfirmed; and a raise of a third revision works beside them.
func TestRevisionLabelConfirmPerRevision(t *testing.T) {
	f := sharedFS(t)
	f[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte("drafts:\n  2:\n    based_on: 1\n")}
	recordInto(t, f, confirmedExport(t, f, labelOpts(exportNow)))
	// 1.0 and 2.0 each remove a node, in one export.
	changeSchema(t, f, shared10, "      leaf interface {\n        type string;\n        mandatory true;\n      }\n", "", "  container show-arp {\n", "  container show-arp {\n    description \"x\";\n")
	changeSchema(t, f, shared20, "      leaf interface {\n        type string;\n        mandatory true;\n      }\n", "")
	opts := labelOpts(exportNow.Add(24 * time.Hour))
	res := exportLabels(t, f, opts)
	un := listed(res)
	if len(un) != 2 {
		t.Fatalf("unconfirmed %v", un)
	}
	opts.ConfirmIncompatible = un[:1]
	res = exportLabels(t, f, opts)
	if got := listed(res); len(got) != 1 || got[0] != un[1] || res.Passed {
		t.Fatalf("confirming %s left %v (passed %v)", un[0], got, res.Passed)
	}
}

// Revisions published before labels were given get theirs at the next
// export: only the label is added to their record.
func TestRevisionLabelsForPublishedHistory(t *testing.T) {
	f := sharedFS(t)
	f[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte("drafts:\n  2:\n    based_on: 1\n")}
	one := confirmedExport(t, f, labelOpts(exportNow))
	recordInto(t, f, one)
	// As an earlier gottp recorded them: no label.
	rc := revisionsConfig(t, f)
	for n, r := range rc.Revisions {
		r.Label, r.Incompatible = "", false
		rc.Revisions[n] = r
	}
	f[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte(revisionsYAML(rc))}

	two := confirmedExport(t, f, labelOpts(exportNow))
	if len(two.Labels) != 2 || len(two.Publications) != 2 {
		t.Fatalf("labels %+v publications %+v", two.Labels, two.Publications)
	}
	files := recordInto(t, f, two)
	if len(files) != 1 {
		t.Fatalf("recorded %v", files)
	}
	after := revisionsConfig(t, f)
	for n, r := range after.Revisions {
		if r.Date != one.Publications[n-1].Date || r.SHA256 != one.Publications[n-1].SHA256 {
			t.Errorf("revision %d's record changed: %+v", n, r)
		}
	}
	if after.Revisions[1].Label != "1.0.0" || after.Revisions[2].Label != "2.0.0" || !after.Revisions[2].Incompatible {
		t.Errorf("labels %+v", after.Revisions)
	}
	// A label is never overwritten.
	other := two.Publications[0]
	other.Label = "7.0.0"
	if _, err := library.PublicationFiles(f, []library.PublicationRecord{other}); err == nil || !strings.Contains(err.Error(), "never overwritten") {
		t.Errorf("overwrite a label: %v", err)
	}
}

func revisionsYAML(rc *library.RevisionsConfig) string {
	var b strings.Builder
	b.WriteString("revisions:\n")
	for _, n := range []int{1, 2} {
		r := rc.Revisions[n]
		b.WriteString("  " + itoa(n) + ":\n")
		if r.BasedOn != 0 {
			b.WriteString("    based_on: " + itoa(r.BasedOn) + "\n")
		}
		b.WriteString("    date: \"" + r.Date + "\"\n    sha256: " + r.SHA256 + "\n")
	}
	return b.String()
}

func TestParseRevisionsConfigLabels(t *testing.T) {
	sum := strings.Repeat("a", 64)
	for _, tc := range []struct{ yaml, want string }{
		{"revisions:\n  1:\n    date: \"2026-01-01\"\n    sha256: " + sum + "\n    label: \"1.0\"\n", "not a revision label"},
		{"revisions:\n  1:\n    date: \"2026-01-01\"\n    sha256: " + sum + "\n    label: 01.0.0\n", "not a revision label"},
		{"revisions:\n  1:\n    date: \"2026-01-01\"\n    sha256: " + sum + "\n    incompatible: true\n", "with no label"},
		{"revisions:\n  1:\n    date: \"2026-01-01\"\n    sha256: " + sum + "\n    label: 1.0.0\n  2:\n    date: \"2026-01-02\"\n    sha256: " + sum + "\n    label: 1.0.0\n", "both labelled 1.0.0"},
		{"drafts:\n  1:\n    based_on: 1\n", "not itself"},
		{"drafts:\n  2:\n    based_on: 1\nrevisions:\n  2:\n    date: \"2026-01-01\"\n    sha256: " + sum + "\n", "isn't a draft"},
	} {
		if _, err := library.ParseRevisionsConfig([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.yaml, err, tc.want)
		}
	}
	f := sharedFS(t)
	f[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte("drafts:\n  2:\n    based_on: 9\n")}
	if _, err := library.Load(f); err == nil || !strings.Contains(err.Error(), "drafts.2.based_on: revision 9 doesn't exist") {
		t.Errorf("based_on a missing revision: %v", err)
	}
}

// dropVersions removes software versions 1.0 and 1.1 from the shared
// library: their lists, samples and approved outputs. Revision 1 is then
// used by no version.
func dropVersions(f fstest.MapFS) {
	for p := range f {
		for _, v := range []string{"1-0", "1-1"} {
			if p == "example-os/versions/"+v+".yaml" || strings.HasPrefix(p, sharedCmd+"/samples/"+v+"/") || strings.HasPrefix(p, sharedCmd+"/expected/"+v+"/") {
				delete(f, p)
			}
		}
	}
	cfg := string(f[sharedCmd+"/command.yaml"].Data)
	i, j := strings.Index(cfg, "  1-0:\n"), strings.Index(cfg, "  2-0:\n")
	f[sharedCmd+"/command.yaml"] = &fstest.MapFile{Data: []byte(cfg[:i] + cfg[j:])}
}

// stripLabels removes the labels from a bundle's bundle.yaml, as a bundle
// of a gottp before labels has none.
func stripLabels(prev fstest.MapFS) {
	p := "example-os/bundle.yaml"
	var keep []string
	for _, line := range strings.Split(string(prev[p].Data), "\n") {
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "label:") || strings.HasPrefix(t, "incompatible:") {
			continue
		}
		keep = append(keep, line)
	}
	prev[p] = &fstest.MapFile{Data: []byte(strings.Join(keep, "\n"))}
}

// B5 and S1 (review of #672): a revision only the previous bundle's
// history has, published with no record, is still published. A later
// revision is never the module's first, and a revision based on it is
// compared with it: its number is found by digest, its text from the
// library.
func TestRevisionLabelsAgainstHistoryOnly(t *testing.T) {
	f := sharedFS(t)
	f[sharedCmd+"/schema.yaml"] = &fstest.MapFile{Data: []byte("drafts:\n  2:\n    based_on: 1\n")}
	one := confirmedExport(t, f, labelOpts(exportNow))
	prev := previousOf(one)
	stripLabels(prev)
	// Revision 1 leaves the bundle: only the history has it now.
	dropVersions(f)
	opts := labelOpts(exportNow.Add(24 * time.Hour))
	opts.Previous = prev
	two := exportLabels(t, f, opts)
	var hist, l2 library.RevisionLabel
	for _, l := range two.Labels {
		if l.Date == labelOf(t, one, 1).Date {
			hist = l
		}
	}
	l2 = labelOf(t, two, 2)
	if hist.Label != "1.0.0" || hist.Class != library.LabelFirst || len(hist.Revisions) != 1 || hist.Revisions[0] != 1 {
		t.Errorf("the history-only revision: %+v", hist)
	}
	if l2.Label != "2.0.0" || !l2.Incompatible || l2.Confirmed || l2.BasedOn != "1.0.0" || !hasChange(l2, "/show-arp/entries/age", "mandatory") {
		t.Errorf("revision 2: %+v", l2)
	}
	if two.Passed {
		t.Error("an unconfirmed export passed")
	}
	opts.ConfirmIncompatible = listed(two)
	two = mustExport(t, f, opts)
	if !strings.Contains(fileMap(two.Files)["example-os/bundle.yaml"], "label: 1.0.0") {
		t.Errorf("the history's label isn't in bundle.yaml:\n%s", fileMap(two.Files)["example-os/bundle.yaml"])
	}

	// With no based_on, the revision still isn't the module's first.
	g := sharedFS(t)
	one = confirmedExport(t, g, labelOpts(exportNow))
	prev = previousOf(one)
	stripLabels(prev)
	dropVersions(g)
	opts = labelOpts(exportNow.Add(24 * time.Hour))
	opts.Previous = prev
	two = exportLabels(t, g, opts)
	if l := labelOf(t, two, 2); l.Label == "1.0.0" || !l.Incompatible || l.Confirmed {
		t.Errorf("revision 2 with a history before it: %+v", l)
	}
}

// S3 (review of #672): a new parser for an existing command, saved with a
// schema of its own (save_parser, schema infer), gets a new revision
// based on the revision of the nearest software version, as sample add
// picks it: lower first, then higher.
func TestWritebackNewVersionBasedOnNearest(t *testing.T) {
	for _, tc := range []struct {
		from, version string
		want          int
	}{
		{shared20, "2.5", 2}, // nearest lower: 2.0, revision 2
		{shared10, "0.9", 1}, // none lower; nearest higher: 1.0, revision 1
	} {
		f := sharedFS(t)
		lib, err := library.Load(f)
		if err != nil {
			t.Fatal(err)
		}
		dir := "example-os/" + parser.CleanName(tc.version) + "/show-arp"
		oldVersion := map[string]string{shared20: "2.0", shared10: "1.0"}[tc.from]
		var files []parser.File
		err = fs.WalkDir(lib.View(), tc.from, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := fs.ReadFile(lib.View(), p)
			if err != nil {
				return err
			}
			text := string(data)
			switch path.Base(p) {
			case parser.ManifestFile:
				text = strings.ReplaceAll(text, `"`+oldVersion+`"`, `"`+tc.version+`"`)
			case parser.SchemaFile:
				text = strings.Replace(text, "  container show-arp {\n", "  container show-arp {\n    description \"New.\";\n", 1)
			}
			files = append(files, parser.File{Path: dir + strings.TrimPrefix(p, tc.from), Data: []byte(text)})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		real, err := library.Writeback(f, files)
		if err != nil {
			t.Fatalf("%s: %v", tc.version, err)
		}
		apply(f, real)
		if d := revisionsConfig(t, f).Drafts[3]; d.BasedOn != tc.want {
			t.Errorf("%s: revision 3's based_on %d, want %d: %+v", tc.version, d.BasedOn, tc.want, revisionsConfig(t, f))
		}
	}
}
