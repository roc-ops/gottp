package bridge_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/editor/wasm/bridge"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
	"gopkg.in/yaml.v3"
)

// The fixture's MACs (02:00:5e:…, locally administered but not in a
// documentation range) are findings, so the fixture blocks the guard as it
// is: what the editor's block dialog and the manual check need.

const (
	testKeyHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	testBy     = "Test Person"
	testAt     = "2026-12-03T10:00:00Z"
)

func testKey(t *testing.T) []byte {
	t.Helper()
	k, err := hex.DecodeString(testKeyHex)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func mapFS(f bridge.Files) fstest.MapFS {
	m := fstest.MapFS{}
	for p, b := range realOnly(f) {
		m[p] = &fstest.MapFile{Data: b}
	}
	return m
}

func sameFiles(t *testing.T, got bridge.Written, want []parser.File) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d files, want %d", len(got), len(want))
	}
	byPath := map[string][]byte{}
	for _, f := range want {
		byPath[f.Path] = f.Data
	}
	for i, f := range got {
		if i > 0 && got[i-1].Path >= f.Path {
			t.Errorf("files not sorted: %s before %s", got[i-1].Path, f.Path)
		}
		w, ok := byPath[f.Path]
		if !ok || !bytes.Equal(w, f.Data) {
			t.Errorf("%s differs from the engine's", f.Path)
		}
	}
}

func withVersion(t *testing.T, v string) {
	t.Helper()
	old := bridge.Version
	bridge.Version = v
	t.Cleanup(func() { bridge.Version = old })
}

func TestApproveEqualsEngine(t *testing.T) {
	withVersion(t, "v9.9.9")
	at, _ := time.Parse(time.RFC3339, testAt)
	for _, id := range []string{pInterfaces + "/samples/edge-2", pInterfaces, pArpPass, pArpStale} {
		lid, err := library.ParseID(id)
		if err != nil {
			t.Fatal(err)
		}
		res, err := library.Approve(engineFS(), lid, library.ApproveOptions{GottpVersion: "v9.9.9", Accepted: at})
		if err != nil {
			t.Fatal(err)
		}
		for _, dry := range []bool{true, false} {
			w, resp := bridge.Approve(files(t), bridge.ApproveOptions{ID: id, Accepted: testAt, DryRun: dry})
			wantResult(t, resp, engineJSON(t, res))
			switch {
			case dry || !res.Passed:
				if w != nil {
					t.Errorf("%s dry %v: files with a dry run or failing gates", id, dry)
				}
			default:
				sameFiles(t, w, res.Files)
			}
		}
	}
}

func TestApproveRefusesDevelBuild(t *testing.T) {
	withVersion(t, bridge.DevelVersion)
	w, resp := bridge.Approve(files(t), bridge.ApproveOptions{ID: pInterfaces, Accepted: testAt})
	got := decode(t, resp)
	if w != nil || got.Result != nil || !strings.Contains(got.Error, "development build") {
		t.Fatalf("devel approve: %+v", got)
	}
	// The diff is still shown.
	w, resp = bridge.Approve(files(t), bridge.ApproveOptions{ID: pInterfaces, Accepted: testAt, DryRun: true})
	if got := decode(t, resp); w != nil || got.Error != "" || got.Result == nil {
		t.Fatalf("devel dry run: %+v", got)
	}
}

func TestApproveErrorsEqualEngine(t *testing.T) {
	withVersion(t, "v9.9.9")
	for _, id := range []string{"example-os/1-2-3-a/nothing", pInterfaces + "/samples/none", "bad"} {
		var want string
		if lid, err := library.ParseID(id); err != nil {
			want = err.Error()
		} else if _, err := library.Approve(engineFS(), lid, library.ApproveOptions{GottpVersion: "v9.9.9", Accepted: time.Now()}); err != nil {
			want = err.Error()
		}
		_, resp := bridge.Approve(files(t), bridge.ApproveOptions{ID: id})
		if got := decode(t, resp); want == "" || got.Error != want {
			t.Errorf("%s: error %q, want %q", id, got.Error, want)
		}
	}
}

func TestGuardEqualsEngine(t *testing.T) {
	for _, paths := range [][]string{nil, {pArpPass}, {pArpPass + "/samples/dist-1.txt"}} {
		res, err := library.GuardScan(engineFS(), &guard.Options{Paths: paths})
		if err != nil {
			t.Fatal(err)
		}
		d, _ := library.Digest(engineFS())
		res.SetLibrary("0b7d3c1e-5a2f-4e8d-9c6b-3f1a2e4d5c6b", d)
		// A file selected by its path in the view is reported under it.
		lib, _ := library.Load(engineFS())
		for i, f := range res.Findings {
			for _, p := range paths {
				if lib.RealPath(p) == f.File && p != f.File {
					res.Findings[i].File = p
				}
			}
		}
		wantResult(t, bridge.Guard(files(t), bridge.GuardOptions{Paths: paths}), engineJSON(t, res))
	}
	if got := decode(t, bridge.Guard(files(t), bridge.GuardOptions{Paths: []string{"nowhere"}})); got.Error == "" {
		t.Error("no error for a path naming nothing")
	}
}

func TestGuardAcceptEqualsEngine(t *testing.T) {
	file := pArpPass + "/samples/dist-1.txt"
	for _, scope := range []string{"", "parser", "library"} {
		req := guard.AcceptRequest{File: file, Value: "02:00:5e:10:00:01", Kind: "mac", Reason: "Invented for tests.", By: testBy, At: testAt, Scope: scope}
		want, err := library.GuardAccept(engineFS(), req)
		if err != nil {
			t.Fatal(err)
		}
		w, resp := bridge.GuardAccept(files(t), bridge.AcceptOptions{File: file, Value: req.Value, Kind: req.Kind, Reason: req.Reason, By: testBy, At: testAt, Scope: scope})
		wantResult(t, resp, engineJSON(t, bridge.AcceptResult{Files: []string{want.Path}}))
		sameFiles(t, w, []parser.File{want})

		// The acceptance lifts that finding: the guard over the files
		// with it no longer lists it.
		after := files(t)
		after[want.Path] = want.Data
		var res guard.Result
		if err := json.Unmarshal(decode(t, bridge.Guard(after, bridge.GuardOptions{Paths: []string{file}})).Result, &res); err != nil {
			t.Fatal(err)
		}
		if res.Accepted == 0 {
			t.Errorf("scope %q: nothing accepted after the accept", scope)
		}
	}
	// Who accepts is a person: required.
	if _, resp := bridge.GuardAccept(files(t), bridge.AcceptOptions{File: file, Value: "x", Kind: "mac", Reason: "r"}); decode(t, resp).Error == "" {
		t.Error("an accept with no name")
	}
	// The engine's refusals come through.
	if _, resp := bridge.GuardAccept(files(t), bridge.AcceptOptions{File: "nowhere.txt", Value: "x", Kind: "mac", Reason: "r", By: testBy}); decode(t, resp).Error == "" {
		t.Error("an accept of a missing file")
	}
}

func TestAnonymizeEqualsEngine(t *testing.T) {
	paths := []string{pArpPass}
	lib, _ := library.Load(engineFS())
	want, err := guard.Anonymize(lib.GuardView(), &guard.AnonymizeOptions{Key: testKey(t), Paths: paths, By: testBy, At: testAt, CheckOtherFiles: true})
	if err == nil {
		err = lib.RealAnonymize(engineFS(), want)
	}
	if err != nil {
		t.Fatal(err)
	}
	if want.Refused {
		t.Fatalf("the engine refused: %+v", want.Failures)
	}
	d, _ := library.Digest(engineFS())
	want.SetLibrary("0b7d3c1e-5a2f-4e8d-9c6b-3f1a2e4d5c6b", d)
	w, sec, resp := bridge.Anonymize(files(t), bridge.AnonymizeOptions{Paths: paths, Key: testKeyHex, By: testBy, At: testAt})
	wantResult(t, resp, engineJSON(t, want))
	sameFiles(t, w, want.Files)
	sameFiles(t, sec.Originals, want.Originals)
	if len(sec.Mapping) != len(want.Mapping) || len(sec.Mapping) == 0 {
		t.Fatalf("mapping %d, want %d", len(sec.Mapping), len(want.Mapping))
	}
	// The result never holds a value.
	if r := string(decode(t, resp).Result); strings.Contains(r, "02:00:5e:10:00:01") {
		t.Fatal("the result holds a real value")
	}
	// The anonymized library passes the guard for that parser.
	after := files(t)
	for _, f := range w {
		after[f.Path] = f.Data
	}
	var res guard.Result
	if err := json.Unmarshal(decode(t, bridge.Guard(after, bridge.GuardOptions{Paths: paths})).Result, &res); err != nil {
		t.Fatal(err)
	}
	if !res.Passed {
		t.Fatalf("still blocked after anonymizing: %+v", res.Findings)
	}
}

// #544: as `gottp anonymize --in-place` does, a value the anonymizer
// replaces that still stands in the parser's template (which it doesn't
// rewrite) is a refusal, with no file.
func TestAnonymizeRefusesCopyInTemplate(t *testing.T) {
	fs := files(t)
	tp := pArpPass + "/template.ttp"
	setView(t, fs, tp, append(append([]byte(nil), fs[tp]...), []byte("<doc>\nLab gateway 02:00:5e:10:00:01.\n</doc>\n")...))
	w, sec, resp := bridge.Anonymize(fs, bridge.AnonymizeOptions{Paths: []string{pArpPass}, Key: testKeyHex, By: testBy, At: testAt})
	got := decode(t, resp)
	var res guard.AnonymizeResult
	if err := json.Unmarshal(got.Result, &res); err != nil || !res.Refused || w != nil || sec != nil {
		t.Fatalf("not refused: %+v err %v", got, err)
	}
	found := false
	for _, f := range res.Failures {
		found = found || f.Path == "other-os/commands/show-arp/templates/1.ttp" && f.Check == guard.CheckLeftover
	}
	if !found || strings.Contains(string(got.Result), "02:00:5e:10:00:01") {
		t.Fatalf("failures %+v", res.Failures)
	}
}

func TestAnonymizeRefusalAndMissingKey(t *testing.T) {
	// The stale parser fails its baseline: a refusal, with no file.
	w, sec, resp := bridge.Anonymize(files(t), bridge.AnonymizeOptions{Paths: []string{pArpStale}, Key: testKeyHex, By: testBy, At: testAt})
	got := decode(t, resp)
	var res guard.AnonymizeResult
	if err := json.Unmarshal(got.Result, &res); err != nil || !res.Refused || w != nil || sec != nil {
		t.Fatalf("refusal: %+v err %v", got, err)
	}
	for _, k := range []string{"", "abc", strings.Repeat("zz", 32)} {
		if _, _, resp := bridge.Anonymize(files(t), bridge.AnonymizeOptions{Key: k, By: testBy}); decode(t, resp).Error == "" {
			t.Errorf("key %q accepted", k)
		}
	}
}

func TestZipExportEqualsEngine(t *testing.T) {
	// The fixture blocks: the result with the findings, and no zip.
	want, err := library.ExportZip(engineFS(), &library.ZipOptions{})
	if _, ok := guard.IsBlocked(err); !ok {
		t.Fatalf("the fixture doesn't block: %v", err)
	}
	zip, sec, resp := bridge.ZipExport(files(t), bridge.ZipExportOptions{})
	wantResult(t, resp, engineJSON(t, want))
	if zip != nil || sec != nil {
		t.Fatal("a zip from a block")
	}

	// With a key, the anonymized copy: the same zip as the engine's.
	clean := withoutParser(t, files(t), pArpStale)
	want, err = library.ExportZip(mapFS(clean), &library.ZipOptions{Key: testKey(t), By: testBy, At: testAt})
	if err != nil {
		t.Fatal(err)
	}
	zip, sec, resp = bridge.ZipExport(clean, bridge.ZipExportOptions{Key: testKeyHex, By: testBy, At: testAt})
	wantResult(t, resp, engineJSON(t, want))
	if !want.Anonymized || !bytes.Equal(zip, want.Zip) || sec == nil || len(sec.Mapping) == 0 {
		t.Fatalf("anonymized %v, zip equal %v, mapping %v", want.Anonymized, bytes.Equal(zip, want.Zip), sec)
	}
	// The zip's digest is the one the result names, as gottp zip import
	// would read it.
	imp, err := library.ImportZip(zip, nil)
	if err != nil || imp.LibraryDigest != want.Digest {
		t.Fatalf("import: %v digest %s want %s", err, imp.LibraryDigest, want.Digest)
	}

	// Once the findings are accepted, the export passes as it is.
	accepted := acceptAll(t, clean)
	want, err = library.ExportZip(mapFS(accepted), &library.ZipOptions{})
	if err != nil {
		t.Fatal(err)
	}
	zip, sec, resp = bridge.ZipExport(accepted, bridge.ZipExportOptions{})
	wantResult(t, resp, engineJSON(t, want))
	if !want.Passed || want.Anonymized || !bytes.Equal(zip, want.Zip) || sec != nil {
		t.Fatal("the accepted library doesn't export as the engine exports it")
	}
}

// acceptAll accepts every finding of the files, through the bridge, as a
// person would from the block dialog.
func acceptAll(t *testing.T, f bridge.Files) bridge.Files {
	t.Helper()
	out := bridge.Files{}
	for p, b := range f {
		out[p] = b
	}
	for range 20 {
		var res guard.Result
		if err := json.Unmarshal(decode(t, bridge.Guard(out, bridge.GuardOptions{})).Result, &res); err != nil {
			t.Fatal(err)
		}
		if len(res.Findings) == 0 {
			return out
		}
		fd := res.Findings[0]
		v := valueAt(t, out, fd)
		w, resp := bridge.GuardAccept(out, bridge.AcceptOptions{File: fd.File, Value: v, Kind: fd.Kind, Reason: "Invented for tests.", By: testBy, At: testAt, Scope: "library"})
		if e := decode(t, resp).Error; e != "" {
			t.Fatal(e)
		}
		for _, x := range w {
			out[x.Path] = x.Data
		}
	}
	t.Fatal("findings left after 20 accepts")
	return nil
}

// valueAt is the MAC at a finding's line and column (the fixture's only
// kind of finding).
func valueAt(t *testing.T, f bridge.Files, fd guard.Finding) string {
	t.Helper()
	lines := strings.Split(string(f[fd.File]), "\n")
	if fd.Kind != "mac" || fd.Line < 1 || fd.Line > len(lines) {
		t.Fatalf("unexpected finding %+v", fd)
	}
	// In a JSON file the column is the string's opening quote.
	at := strings.TrimPrefix(lines[fd.Line-1][fd.Column-1:], `"`)
	return at[:17]
}

func TestReportExport(t *testing.T) {
	// The stale parser fails, so there are failure reports; its MACs block
	// them.
	res, err := library.Test(engineFS(), &library.TestOptions{Paths: []string{pArpStale}})
	if err != nil {
		t.Fatal(err)
	}
	var reports []parser.FailureReport
	for _, p := range res.Parsers {
		reports = append(reports, p.Reports...)
	}
	if len(reports) == 0 {
		t.Fatal("no failure report to export")
	}
	elib, _ := library.Load(engineFS())
	_, blocked, err := guard.ExportFailureReports(elib.GuardView(), bridge.ReportsFile, reports)
	if b, ok := guard.IsBlocked(err); ok {
		elib.RealGuard(b)
	}
	if _, ok := guard.IsBlocked(err); !ok {
		t.Fatalf("the reports aren't blocked: %v", err)
	}
	data, sec, resp := bridge.ExportReports(files(t), bridge.ReportExportOptions{Paths: []string{pArpStale}})
	got := decode(t, resp)
	var out bridge.ReportExportResult
	if err := json.Unmarshal(got.Result, &out); err != nil {
		t.Fatal(err)
	}
	if out.Passed || data != nil || sec != nil || out.Guard == nil {
		t.Fatalf("not blocked: %+v", out)
	}
	blocked.SetLibrary(out.LibraryID, out.LibraryDigest)
	if engineJSON(t, out.Guard) != engineJSON(t, blocked) {
		t.Errorf("guard differs:\n got %s\nwant %s", engineJSON(t, out.Guard), engineJSON(t, blocked))
	}

	// Accepted, the reports are exported as the engine writes them.
	accepted := acceptAll(t, files(t))
	file, _, err := guard.ExportFailureReports(mapFS(accepted), bridge.ReportsFile, reportsOf(t, mapFS(accepted), pArpStale))
	if err != nil {
		t.Fatal(err)
	}
	data, _, resp = bridge.ExportReports(accepted, bridge.ReportExportOptions{Paths: []string{pArpStale}})
	if err := json.Unmarshal(decode(t, resp).Result, &out); err != nil {
		t.Fatal(err)
	}
	if !out.Passed || out.Anonymized || !bytes.Equal(data, file.Data) || out.Reports != len(reports) {
		t.Fatalf("accepted export: %+v", out)
	}

	// A key anonymizes a copy; the stale parser can't be (its baseline
	// fails), so it refuses and nothing is exported.
	data, _, resp = bridge.ExportReports(files(t), bridge.ReportExportOptions{Paths: []string{pArpStale}, Key: testKeyHex, By: testBy, At: testAt})
	if err := json.Unmarshal(decode(t, resp).Result, &out); err != nil {
		t.Fatal(err)
	}
	if out.Passed || data != nil || out.Anonymize == nil || !out.Anonymize.Refused {
		t.Fatalf("anonymized stale export: %+v", out)
	}
}

func TestReportExportAnonymizeRefusesFailingParser(t *testing.T) {
	// A failure report exists only for a failing sample, and the anonymizer
	// refuses a sample that fails now (nothing could prove its anonymized
	// copy): an anonymized report export of a compare failure refuses, and
	// nothing is exported. That is the engine's rule; the bridge reports it.
	f := withoutParser(t, files(t), pArpStale)
	exp := pArpPass + "/expected/dist-1.json"
	setView(t, f, exp, bytes.Replace(f[exp], []byte(`"Gi0/1"`), []byte(`"Gi0/9"`), 1))
	data, _, resp := bridge.ExportReports(f, bridge.ReportExportOptions{Key: testKeyHex, By: testBy, At: testAt})
	var out bridge.ReportExportResult
	if err := json.Unmarshal(decode(t, resp).Result, &out); err != nil {
		t.Fatal(err)
	}
	if out.Passed || data != nil || out.Anonymize == nil || !out.Anonymize.Refused {
		t.Fatalf("%+v", out)
	}
	// With nothing failing there are no reports, and the empty export
	// passes.
	data, _, resp = bridge.ExportReports(withoutParser(t, files(t), pArpStale), bridge.ReportExportOptions{Paths: []string{pArpPass}})
	if err := json.Unmarshal(decode(t, resp).Result, &out); err != nil {
		t.Fatal(err)
	}
	if !out.Passed || out.Reports != 0 || data == nil {
		t.Fatalf("empty export: %+v", out)
	}
}

func reportsOf(t *testing.T, fsys fs.FS, path string) []parser.FailureReport {
	t.Helper()
	res, err := library.Test(fsys, &library.TestOptions{Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	var out []parser.FailureReport
	for _, p := range res.Parsers {
		out = append(out, p.Reports...)
	}
	return out
}

func TestKeys(t *testing.T) {
	var k bridge.KeyResult
	if err := json.Unmarshal(decode(t, bridge.NewKey()).Result, &k); err != nil || len(k.Key) != 64 {
		t.Fatalf("new key %q: %v", k.Key, err)
	}
	file, resp := bridge.KeyFile(testKeyHex)
	want, _ := guard.EncodeKey(testKey(t))
	if decode(t, resp).Error != "" || !bytes.Equal(file, want) {
		t.Fatalf("key file %q, want %q", file, want)
	}
	if err := json.Unmarshal(decode(t, bridge.ReadKey(file)).Result, &k); err != nil || k.Key != testKeyHex {
		t.Fatalf("read key %q: %v", k.Key, err)
	}
	for _, bad := range []string{"", "nope\n", testKeyHex[:60] + "\n"} {
		if decode(t, bridge.ReadKey([]byte(bad))).Error == "" {
			t.Errorf("%q read as a key", bad)
		}
	}
}

func TestInitEqualsEngine(t *testing.T) {
	w, resp := bridge.Init(bridge.InitOptions{Name: "lab parsers", Description: "Invented."})
	var r bridge.InitResult
	if err := json.Unmarshal(decode(t, resp).Result, &r); err != nil {
		t.Fatal(err)
	}
	want, err := library.Init(library.InitOptions{Name: "lab parsers", Description: "Invented.", ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	sameFiles(t, w, want)
	c, err := library.ParseConfig(w[0].Data)
	if err != nil || c.ID != r.ID || len(r.ID) != 36 {
		t.Fatalf("config %+v: %v", c, err)
	}
	if _, resp := bridge.Init(bridge.InitOptions{Name: " "}); decode(t, resp).Error == "" {
		t.Error("a library with no name")
	}
}

func TestSaveGeneratedEqualsEngine(t *testing.T) {
	schema := "module x { }\n"
	opts := bridge.GeneratedOptions{
		Platform: "Other-OS", SoftwareVersion: "9.0", Command: "show ip arp",
		Template:   "<group name=\"arp\">\n{{ ip }} {{ mac }}\n</group>\n",
		Schema:     &schema,
		Provenance: library.GeneratedProvenance{ModelID: "example-model"},
		Samples:    []bridge.GeneratedSampleOption{{Name: "lab-1", Text: "192.0.2.1 02:00:00:aa:bb:cc\n"}},
		Created:    testAt,
	}
	want, err := library.SaveGenerated(engineFS(), &library.GeneratedParser{
		Platform: opts.Platform, SoftwareVersion: opts.SoftwareVersion, Command: opts.Command, Template: opts.Template,
		Schema: &schema, Provenance: opts.Provenance, Created: testAt,
		Samples: []library.GeneratedSample{{Name: "lab-1", Text: []byte(opts.Samples[0].Text)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	w, resp := bridge.SaveGenerated(files(t), opts)
	wantResult(t, resp, engineJSON(t, want))
	sameFiles(t, w, want.Files)
	for _, f := range w {
		if strings.Contains(f.Path, "/expected/") {
			t.Fatalf("writes approved output %s", f.Path)
		}
	}
	// Replacing the passing parser records its provenance.
	opts.Command = "show arp"
	opts.Samples = nil
	w, resp = bridge.SaveGenerated(files(t), opts)
	var r library.GeneratedResult
	if err := json.Unmarshal(decode(t, resp).Result, &r); err != nil {
		t.Fatal(err)
	}
	if !r.Replaces || r.Previous == nil || r.Previous.Generator != "human" || r.Path != pArpPass {
		t.Fatalf("replace: %+v", r)
	}
	for _, f := range w {
		if strings.Contains(f.Path, "/expected/") || strings.Contains(f.Path, "/samples/") {
			t.Fatalf("writes %s", f.Path)
		}
	}
	// The engine's refusals come through.
	opts.Platform = "Nowhere"
	if _, resp := bridge.SaveGenerated(files(t), opts); decode(t, resp).Error == "" {
		t.Error("no refusal for a platform with no folder")
	}
}

func TestStepsCheckFiles(t *testing.T) {
	bad := bridge.Files{"../evil.txt": []byte("x")}
	checks := map[string]*bridge.Response{}
	_, checks["approve"] = bridge.Approve(bad, bridge.ApproveOptions{ID: pInterfaces, DryRun: true})
	checks["guard"] = bridge.Guard(bad, bridge.GuardOptions{})
	_, checks["accept"] = bridge.GuardAccept(bad, bridge.AcceptOptions{By: testBy})
	_, _, checks["anonymize"] = bridge.Anonymize(bad, bridge.AnonymizeOptions{Key: testKeyHex, By: testBy})
	_, _, checks["zip"] = bridge.ZipExport(bad, bridge.ZipExportOptions{})
	_, _, checks["reports"] = bridge.ExportReports(bad, bridge.ReportExportOptions{})
	_, checks["generated"] = bridge.SaveGenerated(bad, bridge.GeneratedOptions{})
	for name, r := range checks {
		if !strings.Contains(decode(t, r).Error, "not a library-relative path") {
			t.Errorf("%s took a bad path: %+v", name, decode(t, r))
		}
	}
}

// reportsFile is the failure-report file the bridge scans for the
// selection: the bytes guard.ExportFailureReports writes.
func reportsFile(t *testing.T, f bridge.Files, path string) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	reports := reportsOf(t, mapFS(f), path)
	if reports == nil {
		reports = []parser.FailureReport{}
	}
	if err := enc.Encode(reports); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The review's case: a blocked failure-report export lists findings in
// the virtual failure-reports.json, which guard accept can't name. Each
// finding comes back with the library file it is from (the report's
// sample, approved output, template, …), and accepting it there, at file,
// parser or library scope, lets the export pass.
func TestReportExportFindingsMapToTheirFiles(t *testing.T) {
	for _, scope := range []string{"file", "parser", "library"} {
		t.Run(scope, func(t *testing.T) {
			f := files(t)
			done := map[string]bool{}
			for i := 0; ; i++ {
				if i > 20 {
					t.Fatal("findings left after 20 accepts")
				}
				data, _, resp := bridge.ExportReports(f, bridge.ReportExportOptions{Paths: []string{pArpStale}})
				var out bridge.ReportExportResult
				if err := json.Unmarshal(decode(t, resp).Result, &out); err != nil {
					t.Fatal(err)
				}
				if out.Passed {
					if i == 0 || data == nil {
						t.Fatalf("want a block first, then a file: %+v", out)
					}
					break
				}
				if len(out.Sources) != len(out.Guard.Findings) {
					t.Fatalf("%d sources for %d findings", len(out.Sources), len(out.Guard.Findings))
				}
				fd := out.Guard.Findings[0]
				src := out.Sources[0]
				if fd.File != bridge.ReportsFile || !strings.HasPrefix(src, "example-os/commands/show-arp/") {
					t.Fatalf("finding %+v maps to %q", fd, src)
				}
				if _, ok := f[src]; !ok {
					t.Fatalf("source %q of %s isn't a library file", src, fd.Pointer)
				}
				switch {
				case strings.Contains(fd.Pointer, "/approved_output"):
					if !strings.Contains(src, "/expected/") {
						t.Errorf("%s maps to %s, want the approved output", fd.Pointer, src)
					}
				case strings.HasSuffix(fd.Pointer, "/input"):
					if !strings.Contains(src, "/samples/") {
						t.Errorf("%s maps to %s, want the sample", fd.Pointer, src)
					}
				}
				// The finding's line in the reports file: a JSON string
				// that may hold several MACs. Accept the first not yet
				// accepted where it maps to.
				line := strings.Split(string(reportsFile(t, f, pArpStale)), "\n")[fd.Line-1]
				v := ""
				for _, m := range macRe.FindAllString(line[fd.Column-1:], -1) {
					if !done[scope+" "+src+" "+m] {
						v = m
						break
					}
				}
				if fd.Kind != "mac" || v == "" {
					t.Fatalf("no value for %+v on %q", fd, line)
				}
				done[scope+" "+src+" "+v] = true
				w, resp := bridge.GuardAccept(f, bridge.AcceptOptions{File: src, Value: v, Kind: fd.Kind, Reason: "Invented for tests.", By: testBy, At: testAt, Scope: scope})
				if e := decode(t, resp).Error; e != "" {
					t.Fatalf("accept %s at %s: %s", fd.Pointer, src, e)
				}
				for _, x := range w {
					f[x.Path] = x.Data
				}
			}
		})
	}
}

var macRe = regexp.MustCompile(`[0-9a-f]{2}(?::[0-9a-f]{2}){5}`)

// setView writes data to the file p of f's view (a parser's template, say)
// as the editor saves an edit: through Writeback to the library's own
// files, and then f's view again.
func setView(t *testing.T, f bridge.Files, p string, data []byte) {
	t.Helper()
	w, resp := bridge.Writeback(f, bridge.Files{p: data}, bridge.WritebackOptions{})
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	for _, x := range w {
		f[x.Path] = x.Data
	}
	refreshView(t, f)
}

// refreshView puts f's view (bridge.View) together again from its own
// files, as the editor does after a write.
func refreshView(t *testing.T, f bridge.Files) {
	t.Helper()
	for p := range f {
		parts := strings.SplitN(p, "/", 4)
		if len(parts) == 4 && parts[1] != "commands" && parts[1] != "versions" {
			delete(f, p)
		}
	}
	view, resp := bridge.View(f)
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	for _, x := range view {
		f[x.Path] = x.Data
	}
}

// realOnly is f without its view: the library's own files.
func realOnly(f bridge.Files) bridge.Files {
	out := bridge.Files{}
	for p, b := range f {
		parts := strings.SplitN(p, "/", 4)
		if len(parts) == 4 && parts[1] != "commands" && parts[1] != "versions" {
			continue
		}
		out[p] = b
	}
	return out
}

// withoutParser takes the parser id out of f (the library and its view):
// its command leaves its version list, and with no list naming it, its
// command folder goes.
func withoutParser(t *testing.T, f bridge.Files, id string) bridge.Files {
	t.Helper()
	out := realOnly(f)
	parts := strings.Split(id, "/")
	list := parts[0] + "/versions/" + parts[1] + ".yaml"
	vl, err := library.ParseVersionList(out[list])
	if err != nil {
		t.Fatal(err)
	}
	delete(vl.Commands, parts[2])
	data, err := yaml.Marshal(vl)
	if err != nil {
		t.Fatal(err)
	}
	out[list] = data
	for p := range out {
		if strings.HasPrefix(p, parts[0]+"/commands/"+parts[2]+"/") {
			delete(out, p)
		}
	}
	refreshView(t, out)
	return out
}

// The guard fails closed: an unsaved edit it can't map onto the library's
// files is an error, never a scan of the saved files instead.
func TestGuardFailsClosedOnAnEditItCantMap(t *testing.T) {
	lib, err := library.Load(engineFS())
	if err != nil {
		t.Fatal(err)
	}
	p := pArpPass + "/manifest.yaml"
	m, err := fs.ReadFile(lib.View(), p)
	if err != nil {
		t.Fatal(err)
	}
	f := files(t)
	f[p] = []byte(strings.Replace(string(m), "command_stem: ", "command_stem: x", 1))
	got := decode(t, bridge.Guard(f, bridge.GuardOptions{Paths: []string{p}}))
	if got.Error == "" || len(got.Result) != 0 || !strings.Contains(got.Error, "the guard can't check the unsaved edits, so it checks nothing") {
		t.Errorf("error %q, result %s", got.Error, got.Result)
	}
}
