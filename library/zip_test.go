package library_test

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/internal/jsonschema"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

func exportZip(t *testing.T, f fs.FS, opts *library.ZipOptions) *library.ZipResult {
	t.Helper()
	res, err := library.ExportZip(f, opts)
	if err != nil {
		t.Fatalf("ExportZip: %v", err)
	}
	if !res.Passed || res.Zip == nil {
		t.Fatalf("ExportZip didn't pass: %+v", res)
	}
	return res
}

// Two exports of one library are byte-identical, and the digest of the
// zip's files read back equals the folder's digest.
func TestExportZipIsDeterministicAndKeepsTheDigest(t *testing.T) {
	a := exportZip(t, zipLibrary(), nil)
	b := exportZip(t, zipLibrary(), nil)
	if !bytes.Equal(a.Zip, b.Zip) {
		t.Fatal("two exports of the same library differ")
	}
	folder := digest(t, zipLibrary())
	if a.Digest != folder || a.LibraryDigest != folder || a.Anonymized {
		t.Errorf("digests %s / %s, want the folder's %s", a.Digest, a.LibraryDigest, folder)
	}
	back, err := library.ReadZip(a.Zip, nil)
	if err != nil {
		t.Fatalf("ReadZip of an export: %v", err)
	}
	if d, err := library.Digest(back); err != nil || d != folder {
		t.Errorf("the zip read back has digest %s (%v), want the folder's %s", d, err, folder)
	}
	if _, err := library.Load(back); err != nil {
		t.Errorf("the zip read back doesn't load: %v", err)
	}
	want, _ := library.FileSet(zipLibrary())
	if !reflect.DeepEqual(a.Files, want) {
		t.Errorf("files %v, want the file set %v", a.Files, want)
	}
	if !regexp.MustCompile(`^example-parsers-[0-9a-f]{12}\.zip$`).MatchString(a.FileName) || !strings.Contains(folder, strings.TrimSuffix(strings.TrimPrefix(a.FileName, "example-parsers-"), ".zip")) {
		t.Errorf("file name %q, want example-parsers-<first 12 hex of %s>.zip", a.FileName, folder)
	}
	checkResultJSON(t, a)
	if a.Guard == nil || !a.Guard.Passed || a.Guard.LibraryDigest != folder {
		t.Errorf("guard result %+v", a.Guard)
	}

	// The format is fixed: sorted file entries only, each with the same
	// time and mode, stored uncompressed, and no extra fields; dotfiles
	// left out; guard.yaml in.
	zr, err := zip.NewReader(bytes.NewReader(a.Zip), int64(len(a.Zip)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		if f.Method != zip.Store || f.CompressedSize64 != f.UncompressedSize64 || f.Mode() != 0o644 || len(f.Extra) != 0 || f.Comment != "" ||
			f.ModifiedDate != 1<<5|1 || f.ModifiedTime != 0 || f.Modified.Format(time.DateTime) != "1980-01-01 00:00:00" {
			t.Errorf("%s: method %d mode %v extra %x modified %v", f.Name, f.Method, f.Mode(), f.Extra, f.Modified)
		}
	}
	if !sort.StringsAreSorted(names) || !reflect.DeepEqual(names, want) {
		t.Errorf("entries %v", names)
	}
	for _, n := range names {
		if strings.HasPrefix(n, ".") || strings.Contains(n, "/.") {
			t.Errorf("dotfile %s exported", n)
		}
	}
	if !contains(names, "guard.yaml") || !contains(names, "library.yaml") {
		t.Errorf("guard.yaml and library.yaml must be in the zip: %v", names)
	}
}

// zipLibrary is goodLibrary with a guard.yaml the guard reads, so the
// guard passes it.
func zipLibrary() fstest.MapFS {
	f := goodLibrary()
	f["guard.yaml"] = &fstest.MapFile{Data: []byte("format_version: 1\naccepted: []\n")}
	return f
}

// checkResultJSON validates a result's JSON against the published result
// schema.
func checkResultJSON(t *testing.T, res any) {
	t.Helper()
	testSchemaOnce.Do(func() { testSchemaOnce.s, testSchemaOnce.err = jsonschema.Compile(parser.ResultSchema()) })
	if testSchemaOnce.err != nil {
		t.Fatal(testSchemaOnce.err)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if err := testSchemaOnce.s.Validate(doc); err != nil {
		t.Fatalf("result doesn't fit the published result schema: %v\n%s", err, b)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// A library ExportZip exports, ImportZip gives back file for file.
func TestImportZipRoundTrip(t *testing.T) {
	lib := zipLibrary()
	res := exportZip(t, lib, nil)
	imp, err := library.ImportZip(res.Zip, nil)
	if err != nil {
		t.Fatalf("ImportZip: %v", err)
	}
	if imp.Kind != library.KindZipImport || imp.LibraryDigest != res.Digest || imp.LibraryName != "example-parsers" || imp.LibraryID == "" || imp.Library == nil {
		t.Errorf("import result %+v", imp)
	}
	checkResultJSON(t, imp)
	want, _ := library.FileSet(lib)
	if !reflect.DeepEqual(imp.Paths, want) || len(imp.Files) != len(want) {
		t.Fatalf("imported %v, want %v", imp.Paths, want)
	}
	for _, f := range imp.Files {
		if !bytes.Equal(f.Data, lib[f.Path].Data) {
			t.Errorf("%s differs after the round trip", f.Path)
		}
	}
}

const (
	zDir = "example-os/1-2-3-a/show-interfaces"
	// zTemplate is zDir's template file in the library.
	zTemplate = "example-os/commands/show-interfaces/templates/1.ttp"
	zTmpl     = "<group name=\"interfaces*\">\ninterface {{ name | re(\"Gi\\\\S+\") }} host {{ hostname | re(\"[a-z0-9-]+\") }} ip {{ ip | IP }} mac {{ mac | MAC }}\n</group>\n"
)

var zKey = bytes.Repeat([]byte{0x5a}, guard.KeySize)

// realValues are the sensitive values in blockedLibrary's sample.
var realValues = []string{"10.0.3.77", "172.20.1.9", "02:1a:2b:3c:4d:5e", "core-rtr1", "edge-sw2"}

// blockedLibrary is a library whose sample holds private addresses, a
// locally administered MAC and invented host names: the guard blocks it.
func blockedLibrary(t *testing.T) fstest.MapFS {
	t.Helper()
	v := fstest.MapFS{
		zDir + "/manifest.yaml": {Data: []byte("format_version: 1\nplatform: Example OS\nsoftware_version: 1.2(3)A\ncommand: show interfaces\ncommand_stem: show-interfaces\nprovenance:\n  generator: human\nsamples:\n" +
			"  edge-1:\n    software_version: 1.2(3)A\n    version_source: asserted\n")},
		zDir + "/template.ttp":       {Data: []byte(zTmpl)},
		zDir + "/samples/edge-1.txt": {Data: []byte("interface Gi0/0 host core-rtr1 ip 10.0.3.77 mac 02:1a:2b:3c:4d:5e\ninterface Gi0/1 host edge-sw2 ip 172.20.1.9 mac 02:1a:2b:3c:4d:5e\n")},
	}
	p, err := parser.Load(v, zDir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Parse("edge-1", p.Samples[0].Text, nil)
	if err != nil || !r.Passed {
		t.Fatalf("fixture: %v %+v", err, r)
	}
	data, err := parser.ApprovedOutput(r.Output)
	if err != nil {
		t.Fatal(err)
	}
	v[zDir+"/expected/edge-1.json"] = &fstest.MapFile{Data: data}
	f := fstest.MapFS{
		"library.yaml":             {Data: []byte(libraryYAML)},
		"example-os/platform.yaml": {Data: []byte("platform: Example OS\n")},
	}
	placeAll(f, v)
	return f
}

// A guard block with no acceptance and no key gives no zip.
func TestExportZipBlockedGivesNoZip(t *testing.T) {
	res, err := library.ExportZip(blockedLibrary(t), nil)
	blocked, ok := guard.IsBlocked(err)
	if !ok {
		t.Fatalf("want a guard block, got %v", err)
	}
	if res == nil || res.Passed || res.Zip != nil || res.FileName != "" || res.Digest != "" || len(res.Files) != 0 || res.Anonymize != nil {
		t.Fatalf("a block must give no zip: %+v", res)
	}
	checkResultJSON(t, res)
	if len(blocked.Findings) == 0 || res.Guard != blocked {
		t.Errorf("the block lists the findings: %+v", blocked)
	}
	for _, f := range blocked.Findings {
		for _, v := range realValues {
			if strings.Contains(f.Preview, v) {
				t.Errorf("finding %+v shows the value", f)
			}
		}
	}
}

// Acceptances in guard.yaml apply to the export as to any guard run.
func TestExportZipHonoursAcceptances(t *testing.T) {
	f := blockedLibrary(t)
	res, err := library.ExportZip(f, nil)
	blocked, _ := guard.IsBlocked(err)
	if blocked == nil {
		t.Fatalf("fixture must block: %v %+v", err, res)
	}
	// Accept every real value, by kind, for the whole library.
	kinds := map[string]string{"10.0.3.77": "ipv4", "172.20.1.9": "ipv4", "02:1a:2b:3c:4d:5e": "mac", "core-rtr1": "hostname", "edge-sw2": "hostname"}
	for _, v := range realValues {
		lib, _ := library.Load(f)
		gf, err := guard.Accept(lib.GuardView(), guard.AcceptRequest{File: zDir + "/samples/edge-1.txt", Value: v, Kind: kinds[v], Reason: "lab values", By: "Test Person", At: "2026-12-02T10:00:00Z", Scope: "library"})
		if err != nil {
			t.Fatalf("accept %s: %v", v, err)
		}
		placeView(f, gf)
	}
	ok := exportZip(t, f, nil)
	if ok.Anonymized || ok.Guard.Accepted == 0 || ok.Digest != digest(t, f) {
		t.Errorf("accepted export %+v", ok)
	}
}

// With a key, a block is answered with an anonymized copy that passes the
// guard; the library itself is untouched.
func TestExportZipAnonymizesOnABlockWithAKey(t *testing.T) {
	f := blockedLibrary(t)
	before := digest(t, f)
	opts := &library.ZipOptions{Key: zKey, By: "Test Person", At: "2026-12-02T10:00:00Z"}
	a := exportZip(t, f, opts)
	b := exportZip(t, blockedLibrary(t), opts)
	if !bytes.Equal(a.Zip, b.Zip) {
		t.Error("two anonymized exports with the same key and time differ")
	}
	if !a.Anonymized || a.Anonymize == nil || a.Anonymize.Refused || a.Anonymize.Replaced == 0 || !a.Guard.Passed {
		t.Fatalf("anonymized export %+v", a)
	}
	checkResultJSON(t, a)
	if digest(t, f) != before || a.LibraryDigest != before {
		t.Error("the library changed")
	}
	back, err := library.ReadZip(a.Zip, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := library.Digest(back); d != a.Digest || d == before {
		t.Errorf("zip digest %s, result %s, library %s", d, a.Digest, before)
	}
	if !strings.Contains(a.FileName, strings.TrimPrefix(a.Digest, "sha256:")[:12]) {
		t.Errorf("file name %s doesn't carry the zip's digest %s", a.FileName, a.Digest)
	}
	if _, err := library.Load(back); err != nil {
		t.Errorf("the anonymized zip doesn't load: %v", err)
	}
	backLib, _ := library.Load(back)
	if g, err := guard.Scan(backLib.GuardView(), nil); err != nil || !g.Passed {
		t.Errorf("the anonymized zip doesn't pass the guard: %v %+v", err, g)
	}
	tr, err := library.Test(back, nil)
	if err != nil || !tr.Passed {
		t.Errorf("the anonymized zip's tests don't pass: %v %+v", err, tr)
	}
	fs.WalkDir(back, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, _ := fs.ReadFile(back, p)
		for _, v := range realValues {
			if strings.Contains(string(data), v) {
				t.Errorf("%s still holds %s", p, v)
			}
		}
		return nil
	})
	if len(a.Anonymize.Mapping) == 0 {
		t.Error("the reverse mapping is returned to the caller")
	}
}

// With a key, a finding the anonymizer never rewrites (outside samples,
// evidence and approved outputs) still blocks, and there is no zip.
func TestExportZipStillBlockedAfterAnonymizing(t *testing.T) {
	f := blockedLibrary(t)
	f["README.md"] = &fstest.MapFile{Data: []byte("Lab notes: the jump host is 10.200.1.5.\n")}
	res, err := library.ExportZip(f, &library.ZipOptions{Key: zKey, By: "Test Person", At: "2026-12-02T10:00:00Z"})
	blocked, ok := guard.IsBlocked(err)
	if !ok {
		t.Fatalf("want a guard block, got %v", err)
	}
	if res.Passed || res.Zip != nil || res.Anonymized || res.Anonymize == nil {
		t.Fatalf("no zip: %+v", res)
	}
	checkResultJSON(t, res)
	if len(blocked.Findings) != 1 || blocked.Findings[0].File != "README.md" {
		t.Errorf("the copy's re-scan blocks on README.md only: %+v", blocked.Findings)
	}
}

// #526: a sample's host name typed into the template blocks the export,
// and still blocks with a key: the anonymizer replaces it in the sample,
// never in the template, so the copy's re-scan alone can't see it.
func TestExportZipTemplateCopyBlocksAfterAnonymizing(t *testing.T) {
	f := blockedLibrary(t)
	placeView(f, parser.File{Path: zDir + "/template.ttp", Data: []byte(zTmpl + "<doc>\nCaptured on core-rtr1.\n</doc>\n")})
	_, err := library.ExportZip(f, nil)
	blocked, ok := guard.IsBlocked(err)
	if !ok {
		t.Fatalf("want a guard block, got %v", err)
	}
	inTemplate := 0
	for _, fd := range blocked.Findings {
		if fd.File == zTemplate {
			inTemplate++
		}
	}
	if inTemplate != 1 {
		t.Fatalf("template findings %d: %+v", inTemplate, blocked.Findings)
	}
	res, err := library.ExportZip(f, &library.ZipOptions{Key: zKey, By: "Test Person", At: "2026-12-02T10:00:00Z"})
	blocked, ok = guard.IsBlocked(err)
	if !ok {
		t.Fatalf("with a key: want a guard block, got %v", err)
	}
	if res.Passed || res.Zip != nil || res.Anonymized || res.Anonymize == nil {
		t.Fatalf("no zip: %+v", res)
	}
	checkResultJSON(t, res)
	if len(blocked.Findings) != 1 || blocked.Findings[0].File != zTemplate || strings.Contains(blocked.Findings[0].Preview, "core-rtr1") {
		t.Errorf("the template's copy blocks: %+v", blocked.Findings)
	}
}

// With no block, a key changes nothing.
func TestExportZipKeyUnusedWhenTheGuardPasses(t *testing.T) {
	plain := exportZip(t, zipLibrary(), nil)
	keyed := exportZip(t, zipLibrary(), &library.ZipOptions{Key: zKey, By: "Test Person", At: "2026-12-02T10:00:00Z"})
	if !bytes.Equal(plain.Zip, keyed.Zip) || keyed.Anonymized || keyed.Anonymize != nil {
		t.Error("a key must not change an export the guard passes")
	}
}

// A library that doesn't load isn't exported.
func TestExportZipRefusesABrokenLibrary(t *testing.T) {
	f := zipLibrary()
	f["example-os/stray.txt"] = &fstest.MapFile{Data: []byte("x\n")}
	res, err := library.ExportZip(f, nil)
	var le *parser.LoadError
	if !errors.As(err, &le) || res != nil {
		t.Fatalf("want a load error and no result, got %v %+v", err, res)
	}
}

type zipEntry struct {
	name, data string
	header     func(*zip.FileHeader)
	raw        bool // write data as is, with the header's method and sizes
}

func buildZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.header != nil {
			e.header(h)
		}
		var w interface{ Write([]byte) (int, error) }
		var err error
		if e.raw {
			h.CompressedSize64 = uint64(len(e.data))
			h.UncompressedSize64 = uint64(len(e.data))
			w, err = zw.CreateRaw(h)
		} else {
			w, err = zw.CreateHeader(h)
		}
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(e.data))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func libZip(t *testing.T, extra ...zipEntry) []byte {
	return buildZip(t, append([]zipEntry{{name: "library.yaml", data: libraryYAML}}, extra...)...)
}

// ReadZip refuses anything that isn't a clean library zip, loudly.
func TestReadZipRefuses(t *testing.T) {
	cases := map[string]struct {
		data []byte
		msg  string
	}{
		"not a zip":         {[]byte("PK? not a zip"), "not a zip"},
		"parent path":       {libZip(t, zipEntry{name: "../evil.txt", data: "x"}), "not a clean"},
		"inner parent path": {libZip(t, zipEntry{name: "a/../../evil.txt", data: "x"}), "not a clean"},
		"dot segment":       {libZip(t, zipEntry{name: "a/./b.txt", data: "x"}), "not a clean"},
		"empty segment":     {libZip(t, zipEntry{name: "a//b.txt", data: "x"}), "not a clean"},
		"absolute path":     {buildZip(t, zipEntry{name: "/library.yaml", data: "x"}), "absolute"},
		"backslash":         {libZip(t, zipEntry{name: `a\b.txt`, data: "x"}), "backslash"},
		"NUL":               {libZip(t, zipEntry{name: "a\x00.txt", data: "x"}), "NUL"},
		"not UTF-8":         {libZip(t, zipEntry{name: "a\xff.txt", data: "x"}), "UTF-8"},
		"duplicate":         {libZip(t, zipEntry{name: "library.yaml", data: "y"}), "more than one entry"},
		"duplicate folder":  {libZip(t, zipEntry{name: "a/"}, zipEntry{name: "a/"}), "more than one entry"},
		"case duplicate":    {libZip(t, zipEntry{name: "a/Notes.md", data: "x"}, zipEntry{name: "a/notes.md", data: "y"}), "case folding"},
		"case folder":       {libZip(t, zipEntry{name: "Example-OS/a.md", data: "x"}, zipEntry{name: "example-os/b.md", data: "y"}), "case folding"},
		"case of root file": {libZip(t, zipEntry{name: "LIBRARY.YAML", data: "x"}), "case folding"},
		// Unicode-equivalent names: one file on a normalizing or
		// case-insensitive file system.
		"NFC and NFD":      {libZip(t, zipEntry{name: "a/caf\u00e9.md", data: "x"}, zipEntry{name: "a/cafe\u0301.md", data: "y"}), "normalization (NFC) and case folding"},
		"NFD folder":       {libZip(t, zipEntry{name: "caf\u00e9/a.md", data: "x"}, zipEntry{name: "cafe\u0301/b.md", data: "y"}), "case folding"},
		"long s":           {libZip(t, zipEntry{name: "a/\u017fample.md", data: "x"}, zipEntry{name: "a/sample.md", data: "y"}), "case folding"},
		"sharp s":          {libZip(t, zipEntry{name: "a/stra\u00dfe.md", data: "x"}, zipEntry{name: "a/strasse.md", data: "y"}), "case folding"},
		"capital sharp s":  {libZip(t, zipEntry{name: "a/STRA\u1e9eE.md", data: "x"}, zipEntry{name: "a/strasse.md", data: "y"}), "case folding"},
		"file and folder":  {libZip(t, zipEntry{name: "a", data: "x"}, zipEntry{name: "a/b.txt", data: "y"}), "both a file and a folder"},
		"folder then file": {libZip(t, zipEntry{name: "a/"}, zipEntry{name: "a", data: "y"}), "both a file and a folder"},
		"symlink": {libZip(t, zipEntry{name: "link", data: "/etc/passwd", header: func(h *zip.FileHeader) {
			h.SetMode(fs.ModeSymlink | 0o777)
		}}), "not a regular file"},
		"symlink folder": {libZip(t, zipEntry{name: "link/", header: func(h *zip.FileHeader) {
			h.SetMode(fs.ModeSymlink | 0o777)
		}}), "not a regular file or folder"},
		"device": {libZip(t, zipEntry{name: "dev", header: func(h *zip.FileHeader) {
			h.SetMode(fs.ModeDevice | 0o644)
		}}), "not a regular file"},
		"encrypted": {libZip(t, zipEntry{name: "secret.md", data: "x", header: func(h *zip.FileHeader) {
			h.Flags |= 0x1
		}}), "encrypted"},
		"unknown method": {libZip(t, zipEntry{name: "a.md", data: "x", raw: true, header: func(h *zip.FileHeader) {
			h.Method = 99
		}}), "method 99"},
		"no library.yaml": {buildZip(t, zipEntry{name: "README.md", data: "x"}), "no library.yaml at the zip's root"},
		"wrapped folder":  {buildZip(t, zipEntry{name: "lib/library.yaml", data: libraryYAML}), "lib/library.yaml"},
		"dot library":     {buildZip(t, zipEntry{name: ".hidden/library.yaml", data: libraryYAML}), "no library.yaml"},
	}
	for name, c := range cases {
		fsys, err := library.ReadZip(c.data, nil)
		var ze *library.ZipError
		if fsys != nil || !errors.As(err, &ze) || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: want a *ZipError saying %q, got %v (%T)", name, c.msg, err, err)
		}
	}
}

// The limits against zip bombs: entry count, and the bytes the files
// unpack to whatever their headers say.
func TestReadZipLimits(t *testing.T) {
	var many []zipEntry
	for i := 0; i < library.MaxZipEntries; i++ {
		many = append(many, zipEntry{name: fmt.Sprintf("d/%05d.md", i)})
	}
	if _, err := library.ReadZip(libZip(t, many...), nil); err == nil || !strings.Contains(err.Error(), "entries") {
		t.Errorf("%d entries: want a refusal, got %v", library.MaxZipEntries+1, err)
	}
	if _, err := library.ReadZip(libZip(t, many[1:]...), nil); err != nil {
		t.Errorf("%d entries must be read: %v", library.MaxZipEntries, err)
	}

	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	w, _ := zw.Create("library.yaml")
	w.Write([]byte(libraryYAML))
	w, _ = zw.Create("bomb.md")
	chunk := make([]byte, 1<<20)
	for i := 0; i <= library.MaxZipBytes>>20; i++ {
		w.Write(chunk)
	}
	zw.Close()
	bomb := b.Bytes()
	if _, err := library.ReadZip(bomb, nil); err == nil || !strings.Contains(err.Error(), "MiB") {
		t.Errorf("a zip bomb: want a refusal, got %v", err)
	}
	// A header that understates the size is no way around the limit.
	lying := bytes.Clone(bomb)
	zr, _ := zip.NewReader(bytes.NewReader(bomb), int64(len(bomb)))
	for _, f := range zr.File {
		if f.Name == "bomb.md" {
			setSizes(t, lying, f, 1)
		}
	}
	if _, err := library.ReadZip(lying, nil); err == nil {
		t.Error("a zip bomb with a lying header must be refused")
	}
}

// The limits are an option: the editor reads with smaller ones than the
// command line's defaults.
func TestReadZipLimitOptions(t *testing.T) {
	data := libZip(t, zipEntry{name: "a.md", data: strings.Repeat("x", 200)}, zipEntry{name: "b.md", data: "y"})
	if _, err := library.ReadZip(data, nil); err != nil {
		t.Fatalf("default limits: %v", err)
	}
	if _, err := library.ReadZip(data, &library.ZipReadOptions{MaxEntries: 2}); err == nil || !strings.Contains(err.Error(), "more than 2 entries") {
		t.Errorf("MaxEntries 2: want a refusal, got %v", err)
	}
	if _, err := library.ReadZip(data, &library.ZipReadOptions{MaxBytes: 100}); err == nil || !strings.Contains(err.Error(), "more than 100 bytes") {
		t.Errorf("MaxBytes 100: want a refusal, got %v", err)
	}
	if _, err := library.ImportZip(data, &library.ZipReadOptions{MaxEntries: 2}); err == nil || !strings.Contains(err.Error(), "entries") {
		t.Errorf("ImportZip takes the limits too: %v", err)
	}
	if _, err := library.ReadZip(data, &library.ZipReadOptions{MaxEntries: 3, MaxBytes: 1 << 20}); err != nil {
		t.Errorf("within the limits: %v", err)
	}
}

// setSizes overwrites the uncompressed size of f in the central directory
// of data (and its data descriptor), so the header lies about it.
func setSizes(t *testing.T, data []byte, f *zip.File, size uint32) {
	t.Helper()
	// Central directory header: signature 0x02014b50, uncompressed size at
	// offset 24; find the entry by its name.
	sig := []byte{0x50, 0x4b, 0x01, 0x02}
	for i := 0; i+46 < len(data); i++ {
		if !bytes.Equal(data[i:i+4], sig) {
			continue
		}
		n := int(data[i+28]) | int(data[i+29])<<8
		if string(data[i+46:i+46+n]) == f.Name {
			data[i+24], data[i+25], data[i+26], data[i+27] = byte(size), byte(size>>8), byte(size>>16), byte(size>>24)
			return
		}
	}
	t.Fatal("central directory entry not found")
}

// Folder entries are allowed; dotfiles and dot folders are left out, as
// the loader and the digest leave them out.
func TestReadZipSkipsDotEntries(t *testing.T) {
	data := libZip(t,
		zipEntry{name: ".git/HEAD", data: "ref: refs/heads/main\n"},
		zipEntry{name: "example-os/"},
		zipEntry{name: "example-os/.DS_Store", data: "x"},
		zipEntry{name: "example-os/platform.yaml", data: "platform: Example OS\n"},
	)
	fsys, err := library.ReadZip(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := library.FileSet(fsys)
	if !reflect.DeepEqual(got, []string{"example-os/platform.yaml", "library.yaml"}) {
		t.Errorf("files %v", got)
	}
	if _, err := fs.Stat(fsys, ".git"); err == nil {
		t.Error(".git must be left out")
	}
}

// A zip of a library that doesn't load imports nothing.
func TestImportZipRefusesABrokenLibrary(t *testing.T) {
	f := zipLibrary()
	f["example-os/stray.txt"] = &fstest.MapFile{Data: []byte("x\n")}
	var entries []zipEntry
	for p, mf := range f {
		entries = append(entries, zipEntry{name: p, data: string(mf.Data)})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	imp, err := library.ImportZip(buildZip(t, entries...), nil)
	var le *parser.LoadError
	if imp != nil || !errors.As(err, &le) || len(le.Problems) != 1 || le.Problems[0].Path != "example-os/stray.txt" {
		t.Fatalf("want the loader's problem and nothing imported, got %+v %v", imp, err)
	}
	imp, err = library.ImportZip([]byte("not a zip"), nil)
	var ze *library.ZipError
	if imp != nil || !errors.As(err, &ze) {
		t.Fatalf("want a *ZipError, got %+v %v", imp, err)
	}
}

func TestZipStepsArePersonSteps(t *testing.T) {
	for _, s := range []string{"zip export", "zip import"} {
		if !library.IsPersonStep(s) {
			t.Errorf("%s must be a person step", s)
		}
	}
}
