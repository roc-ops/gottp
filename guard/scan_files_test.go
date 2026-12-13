package guard_test

// Some fixtures here hold public addresses on purpose: they prove the guard
// detects them (#469).

import (
	"encoding/binary"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf16"

	"github.com/roc-ops/gottp/guard"
)

// Dotfiles and dot folders are scanned by the pattern layer; only .git is
// skipped.
func TestDotfilesScanned(t *testing.T) {
	fs := textLib("nothing\n")
	fs[pdir+"/samples/.raw-capture.txt"] = &fstest.MapFile{Data: []byte("hostname core-rtr-1 10.1.2.3\n")}
	fs[".notes"] = &fstest.MapFile{Data: []byte("core 10.9.9.9 secret hunter2\n")}
	fs[".hidden/dump.txt"] = &fstest.MapFile{Data: []byte("peer 10.4.4.4\n")}
	fs[".git/config"] = &fstest.MapFile{Data: []byte("url = 10.5.5.5\n")}
	res := scan(t, fs)
	want := []string{
		".hidden/dump.txt:1:6 ipv4 pattern",
		".notes:1:6 ipv4 pattern",
		".notes:1:22 secret pattern",
		pdir + "/samples/.raw-capture.txt:1:10 hostname pattern", // after the label "hostname" (#616)
		pdir + "/samples/.raw-capture.txt:1:21 ipv4 pattern",
	}
	if got := summary(res); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	exactly(t, fs, guard.KindSecret, "hunter2")
}

func utf16LE(s string, bom bool) []byte {
	var out []byte
	if bom {
		out = append(out, 0xff, 0xfe)
	}
	for _, u := range utf16.Encode([]rune(s)) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

// A file that isn't UTF-8, or holds NUL, is a problem that blocks; a file
// with a UTF-16 byte order mark is decoded and scanned.
func TestNotUTF8Blocks(t *testing.T) {
	fs := textLib("nothing\n")
	fs["notes.txt"] = &fstest.MapFile{Data: utf16LE("ip 10.1.2.3\n", true)}
	res := scan(t, fs)
	if got := summary(res); strings.Join(got, " ") != "notes.txt:1:4 ipv4 pattern" {
		t.Fatalf("UTF-16LE with a BOM: %v %v", got, res.Problems)
	}
	exactly(t, fs, guard.KindIPv4, "10.1.2.3")
	be := []byte{0xfe, 0xff}
	for _, u := range utf16.Encode([]rune("ip 10.1.2.4\n")) {
		be = binary.BigEndian.AppendUint16(be, u)
	}
	fs["notes.txt"] = &fstest.MapFile{Data: be}
	if got := summary(scan(t, fs)); strings.Join(got, " ") != "notes.txt:1:4 ipv4 pattern" {
		t.Fatalf("UTF-16BE with a BOM: %v", got)
	}

	for name, data := range map[string][]byte{
		"UTF-16 without a BOM": utf16LE("ip 10.1.2.3\n", false),
		"Latin-1":              []byte("caf\xe9 10.1.2.3\n"),
		"NUL":                  []byte("ip\x0010.1.2.3\n"),
		"odd UTF-16":           append(utf16LE("ip 10.1.2.3\n", true), 'x'),
	} {
		fs := textLib("nothing\n")
		fs["notes.txt"] = &fstest.MapFile{Data: data}
		res := scan(t, fs)
		if res.Passed || len(res.Problems) != 1 || res.Problems[0].Path != "notes.txt" {
			t.Errorf("%s: passed=%v problems=%v", name, res.Passed, res.Problems)
		}
	}
}

// File and folder names are scanned; the finding is against the path, and
// the value is masked wherever the path is shown.
func TestPathSegmentsScanned(t *testing.T) {
	for _, c := range []struct{ file, kind, value string }{
		{"notes/core-10.0.3.9.txt", guard.KindIPv4, "10.0.3.9"},
		{"notes/rtr1.corp-internal.zz.txt", guard.KindHostname, "rtr1.corp-internal.zz"},
		{"10.0.3.8/notes.txt", guard.KindIPv4, "10.0.3.8"},
	} {
		t.Run(c.file, func(t *testing.T) {
			fs := textLib("nothing\n")
			fs[c.file] = &fstest.MapFile{Data: []byte("clean\n")}
			res := scan(t, fs)
			if len(res.Findings) != 1 || res.Findings[0].Kind != c.kind || res.Findings[0].Line != 0 {
				t.Fatalf("findings %v", summary(res))
			}
			if s := res.Findings[0].String() + res.Findings[0].File; strings.Contains(s, c.value) {
				t.Fatalf("the path's value is shown: %s", s)
			}
			exactly(t, fs, c.kind, c.value)
		})
	}
	// A content finding in such a file doesn't show the path's value
	// either, nor does a problem about it.
	fs := textLib("nothing\n")
	fs["notes/core-10.0.3.9.txt"] = &fstest.MapFile{Data: []byte("peer 10.0.3.10\n")}
	fs["notes/core-10.0.3.7.txt"] = &fstest.MapFile{Data: []byte("caf\xe9\n")}
	res := scan(t, fs)
	for _, f := range res.Findings {
		if strings.Contains(f.File, "10.0.3.9") {
			t.Errorf("finding file shows the value: %s", f.File)
		}
	}
	for _, p := range res.Problems {
		if strings.Contains(p.Path+p.Message, "10.0.3.7") {
			t.Errorf("problem shows the value: %s: %s", p.Path, p.Message)
		}
	}
	// Ordinary library names pass.
	if res := scan(t, textLib("nothing\n")); !res.Passed {
		t.Fatalf("a clean library is flagged: %v %v", summary(res), res.Problems)
	}
}

// Only a folder named .git is skipped: a file named .git is scanned.
func TestGitFileScanned(t *testing.T) {
	fs := textLib("nothing\n")
	fs["x/.git"] = &fstest.MapFile{Data: []byte("gitdir: 10.0.3.3\n")}
	if got := summary(scan(t, fs)); strings.Join(got, " ") != "x/.git:1:9 ipv4 pattern" {
		t.Fatalf("findings %v", got)
	}
}
