package library_test

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// #660: an export returns the publication records of the draft revisions
// it includes; written into schema.yaml (opt-in), they are the library's
// record: re-exports reuse them, and a published revision never changes.

func recordInto(t *testing.T, f fstest.MapFS, res *library.BundleResult) []library.File {
	t.Helper()
	files, err := library.PublicationFiles(f, res.Publications)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range files {
		f[x.Path] = &fstest.MapFile{Data: x.Data}
	}
	return files
}

func TestExportRecordsPublications(t *testing.T) {
	f := bundleLibrary(t)
	divergeArp(t, f, "2026-11-25")
	one := mustExport(t, f, exportOpts("example-os"))
	if len(one.Publications) == 0 {
		t.Fatal("no publication records")
	}
	dates := arpDates(one)
	for _, p := range one.Publications {
		if p.Date == "" || len(p.SHA256) != 64 || !strings.HasSuffix(p.Path, "/schema.yaml") || p.Revision < 1 {
			t.Errorf("record %+v", p)
		}
	}
	files := recordInto(t, f, one)
	if len(files) == 0 {
		t.Fatal("nothing to record")
	}
	// Recorded: a second export the next day, to a new folder, reuses the
	// dates and records nothing new.
	opts := exportOpts("example-os")
	opts.Now = exportNow.Add(24 * time.Hour)
	two := mustExport(t, f, opts)
	if got := arpDates(two); !reflect.DeepEqual(got, dates) {
		t.Errorf("dates %v, want the recorded %v", got, dates)
	}
	if len(two.Publications) != 0 {
		t.Errorf("records again: %v", two.Publications)
	}
	// An unchanged library gives the same bytes on any later day.
	opts.Now = exportNow.Add(72 * time.Hour)
	three := mustExport(t, f, opts)
	if !reflect.DeepEqual(fileMap(two.Files), fileMap(three.Files)) {
		t.Error("an unchanged library exported on another day gives other bytes")
	}
	four := exportOver(t, f, three, exportNow.Add(96*time.Hour))
	if got := arpDates(four); !reflect.DeepEqual(got, dates) {
		t.Errorf("over the previous bundle: dates %v, want %v", got, dates)
	}
	// Recording again writes nothing.
	if again, err := library.PublicationFiles(f, one.Publications); err != nil || len(again) != 0 {
		t.Errorf("recorded twice: %v %v", again, err)
	}

	// A published revision changed is a load error naming the next number.
	rev := strings.TrimSuffix(one.Publications[0].Path, "schema.yaml") + "schema/" + itoa(one.Publications[0].Revision) + ".yang"
	f[rev] = &fstest.MapFile{Data: append(append([]byte(nil), f[rev].Data...), "\n// edited\n"...)}
	_, err := library.Load(f)
	var le *parser.LoadError
	if !errors.As(err, &le) || !strings.Contains(err.Error(), "a published revision never changes. Save the change as revision") {
		t.Errorf("load: %v", err)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// A record is never overwritten, and a file changed since the export isn't
// recorded.
func TestPublicationFilesNeverOverwrite(t *testing.T) {
	f := bundleLibrary(t)
	one := mustExport(t, f, exportOpts("example-os"))
	p := one.Publications[0]
	other := p
	other.Date = "2026-01-01"
	recordInto(t, f, &library.BundleResult{Publications: []library.PublicationRecord{other}})
	if _, err := library.PublicationFiles(f, []library.PublicationRecord{p}); err == nil || !strings.Contains(err.Error(), "never overwritten") {
		t.Errorf("overwrite: %v", err)
	}
	g := bundleLibrary(t)
	changed := p
	changed.SHA256 = strings.Repeat("0", 64)
	if _, err := library.PublicationFiles(g, []library.PublicationRecord{changed}); err == nil || !strings.Contains(err.Error(), "changed since the export") {
		t.Errorf("a changed file: %v", err)
	}
}

// Two revisions of one module recorded on the same day is an export error,
// and so is a record the previous bundle disagrees with.
func TestExportRecordedDatesChecked(t *testing.T) {
	f := bundleLibrary(t)
	divergeArp(t, f, "2026-11-25")
	one := mustExport(t, f, exportOpts("example-os"))
	var arp []library.PublicationRecord
	for _, p := range one.Publications {
		if p.Module == "example-os-show-arp" {
			arp = append(arp, p)
		}
	}
	if len(arp) < 2 {
		t.Fatalf("arp records %v", arp)
	}
	g := cloneFS(f)
	same := append([]library.PublicationRecord(nil), arp...)
	for i := range same {
		same[i].Date = "2026-12-02"
	}
	recordInto(t, g, &library.BundleResult{Publications: same})
	res, err := library.ExportBundle(g, exportOpts("example-os"))
	if err != nil || res.Passed || !problemSays(res, "never published on the same day") {
		t.Errorf("same day: %v %+v", err, res.Problems)
	}

	// Recorded otherwise than the previous bundle published it.
	h := cloneFS(f)
	moved := append([]library.PublicationRecord(nil), arp...)
	for i := range moved {
		moved[i].Date = "2026-10-0" + itoa(i+1)
	}
	recordInto(t, h, &library.BundleResult{Publications: moved})
	opts := exportOpts("example-os")
	opts.Previous = previousOf(one)
	res, err = library.ExportBundle(h, opts)
	if err != nil || res.Passed || !problemSays(res, "the library's record and the previous bundle disagree") {
		t.Errorf("disagree: %v %+v", err, res.Problems)
	}
}

func problemSays(res *library.BundleResult, s string) bool {
	for _, p := range res.Problems {
		if strings.Contains(p.Message, s) {
			return true
		}
	}
	return false
}

func cloneFS(f fstest.MapFS) fstest.MapFS {
	out := fstest.MapFS{}
	for k, v := range f {
		out[k] = &fstest.MapFile{Data: append([]byte(nil), v.Data...), Mode: v.Mode}
	}
	return out
}

// B4: a new draft is dated after every revision schema.yaml records for
// its module, even one no version list names any more, and never on a
// recorded day.
func TestExportDatesAfterEveryRecord(t *testing.T) {
	f := sharedFS(t)
	one := mustExport(t, f, exportOpts("example-os"))
	recordInto(t, f, one)
	recorded := map[int]string{}
	for _, p := range one.Publications {
		recorded[p.Revision] = p.Date
	}
	if len(recorded) != 2 {
		t.Fatalf("records %v", one.Publications)
	}
	// 2.0 moves to a new revision 3: revision 2 is unused now.
	changed := strings.Replace(string(viewFile(f, shared20+"/schema.yang")), "\n  revision ", "\n  description \"ARP entries\";\n\n  revision ", 1)
	real, err := library.Writeback(f, []parser.File{{Path: shared20 + "/schema.yang", Data: []byte(changed)}})
	if err != nil {
		t.Fatal(err)
	}
	apply(f, real)
	two := mustExport(t, f, exportOpts("example-os"))
	if len(two.Publications) != 1 || two.Publications[0].Revision != 3 {
		t.Fatalf("publications %v", two.Publications)
	}
	d := two.Publications[0].Date
	for n, r := range recorded {
		if d <= r {
			t.Errorf("revision 3 dated %s, on or before recorded revision %d (%s)", d, n, r)
		}
	}
	// Recording it is fine; two records on one day, used or not, aren't.
	recordInto(t, f, two)
	g := cloneFS(f)
	replaceIn(g, sharedCmd+"/schema.yaml", "date: \""+recorded[2]+"\"", "date: \""+recorded[1]+"\"")
	res, err := library.ExportBundle(g, exportOpts("example-os"))
	if err != nil || res.Passed || !problemSays(res, "revisions 1 and 2 of example-os-show-arp are both recorded as published on "+recorded[1]) {
		t.Errorf("same day, one unused: %v %+v", err, res.Problems)
	}
}
