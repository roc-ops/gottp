package bridge

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// MaxZipSize is the most a zip import unpacks, in bytes, over all its
// files: a parser library is text, so anything larger is refused rather
// than read into the browser's memory.
const MaxZipSize = 64 << 20

// MaxZipEntries is the most entries (files, folders and the dot entries
// left out) a zip import reads: ample for a text library, and a bound on
// the work a zip of many tiny entries can ask for.
const MaxZipEntries = 10000

// KindZipImport is the kind of a ZipImportResult.
const KindZipImport = "zip-import"

// ZipImportResult describes a zip that imported: its library digest (equal
// to the digest of the folder it was exported from) and its files, sorted.
type ZipImportResult struct {
	Digest string   `json:"digest"`
	Files  []string `json:"files"`
	ID     string   `json:"id"`
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
}

// ImportZip reads a library zip (the library folder verbatim, library.yaml
// at its root) and loads it through the library loader. It returns the
// files to put in the working copy only when the whole library loads with
// no problem: on any error nothing is imported, and the response says why.
// Dotfiles and dot folders in the zip are left out, as the loader and the
// library digest leave them out.
//
// The engine's own zip reader belongs to the zip export and import slice
// (#457); this reader keeps to what import needs and refuses anything
// unusual loudly: absolute paths, "..", backslashes, NULs, names that
// aren't UTF-8, duplicate entries, symlinks and other non-regular entries,
// more than MaxZipEntries entries and more than MaxZipSize bytes.
func ImportZip(data []byte) (Files, *Response) {
	files, err := readZip(data)
	if err != nil {
		return nil, &Response{Error: "zip import: " + err.Error()}
	}
	fsys := files.FS()
	lib, err := library.Load(fsys)
	if err != nil {
		r := failure(err)
		r.Error = "zip import: the library doesn't load, so nothing was imported: " + r.Error
		return nil, r
	}
	d, err := library.Digest(fsys)
	if err != nil {
		return nil, &Response{Error: "zip import: " + err.Error()}
	}
	res := ZipImportResult{Digest: d, ID: lib.Config.ID, Kind: KindZipImport, Name: lib.Config.Name}
	for p := range files {
		res.Files = append(res.Files, p)
	}
	sort.Strings(res.Files)
	return files, result(res)
}

func readZip(data []byte) (Files, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("not a zip file: %w", err)
	}
	if len(zr.File) > MaxZipEntries {
		return nil, fmt.Errorf("more than %d entries (a library zip holds a parser library's text files)", MaxZipEntries)
	}
	files := Files{}
	dirs := map[string]bool{}
	var total int64
	for _, f := range zr.File {
		name := f.Name
		if err := checkEntryName(name); err != nil {
			return nil, err
		}
		mode := f.Mode()
		isDir := strings.HasSuffix(name, "/") || mode.IsDir()
		clean := strings.TrimSuffix(name, "/")
		if dotted(clean) {
			continue
		}
		if isDir {
			if _, dup := files[clean]; dup {
				return nil, fmt.Errorf("%s: both a file and a folder", clean)
			}
			dirs[clean] = true
			continue
		}
		if mode&fs.ModeType != 0 {
			return nil, fmt.Errorf("%s: not a regular file (symlinks and special files are not allowed)", clean)
		}
		if _, dup := files[clean]; dup || dirs[clean] {
			return nil, fmt.Errorf("%s: more than one entry", clean)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", clean, err)
		}
		b, err := io.ReadAll(io.LimitReader(rc, MaxZipSize-total+1))
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", clean, err)
		}
		total += int64(len(b))
		if total > MaxZipSize {
			return nil, fmt.Errorf("more than %d MiB of files", MaxZipSize>>20)
		}
		files[clean] = b
	}
	for p := range files {
		for d := parentDir(p); d != ""; d = parentDir(d) {
			if _, clash := files[d]; clash {
				return nil, fmt.Errorf("%s: both a file and a folder", d)
			}
		}
	}
	if _, ok := files[library.LibraryFile]; !ok {
		return nil, fmt.Errorf("no %s at the zip's root (a library zip holds the library folder verbatim)", library.LibraryFile)
	}
	return files, nil
}

func checkEntryName(name string) error {
	switch {
	case !utf8.ValidString(name):
		return fmt.Errorf("%q: an entry name that isn't valid UTF-8", name)
	case strings.Contains(name, "\x00"):
		return fmt.Errorf("%q: a NUL in an entry name", name)
	case name == "" || name == "/":
		return fmt.Errorf("an entry has an empty name")
	case strings.Contains(name, "\\"):
		return fmt.Errorf("%q: a backslash in an entry name", name)
	case strings.HasPrefix(name, "/"):
		return fmt.Errorf("%q: an absolute path", name)
	}
	for _, seg := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%q: not a clean library-relative path", name)
		}
	}
	return nil
}

// dotted reports whether a path has a dot segment (a dotfile or a file in
// a dot folder), which the loader skips.
func dotted(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if parser.Ignored(seg, true) {
			return true
		}
	}
	return false
}

func parentDir(p string) string {
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return ""
	}
	return p[:i]
}
