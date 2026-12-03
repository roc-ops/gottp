package library

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"
	"testing/fstest"
	"unicode/utf8"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// Kinds of the zip results in the result format.
const (
	KindZipExport = "zip-export"
	KindZipImport = "zip-import"
)

// Limits on a zip ReadZip reads, against zip bombs. A parser library is
// text, so both are generous: far beyond any real library, and small enough
// that a zip can't make gottp (or the editor, in the browser) unpack
// without bound.
const (
	// MaxZipBytes is the most a zip may unpack to, in bytes, over all its
	// files: 256 MiB.
	MaxZipBytes = 256 << 20
	// MaxZipEntries is the most entries a zip may hold, counting files,
	// folders and the dot entries left out.
	MaxZipEntries = 20000
)

// The zip format ExportZip writes, fixed so the same files always give the
// same bytes: no folder entries, and every file entry with the same
// timestamp, mode and compression.
const (
	// zipDate and zipTime are the MS-DOS date and time of every entry:
	// 1980-01-01 00:00:00, the earliest a zip can hold. No extended
	// timestamp field is written.
	zipDate = 1<<5 | 1
	zipTime = 0
	// zipMode is every entry's mode, written as Unix permissions.
	zipMode = 0o644
	// zipLevel is the deflate compression level.
	zipLevel = flate.BestCompression
)

// ZipOptions are ExportZip's options.
type ZipOptions struct {
	// Key is the library's anonymizer key, or nil. With a key, a sample
	// guard block is answered with an anonymized copy (guard.Anonymize,
	// self-checked): the zip holds the copy when the guard passes it.
	// Without one, a block gives no zip.
	Key []byte
	// By and At are the person and the time (RFC 3339) recorded with the
	// fakes' acceptances in the copy's guard.yaml files; required with a
	// key.
	By string
	At string
}

// ZipResult is the outcome of ExportZip.
type ZipResult struct {
	// Kind is KindZipExport.
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	// LibraryID and LibraryDigest name the library and its state as read.
	LibraryID     string `json:"library_id"`
	LibraryDigest string `json:"library_digest"`
	// Passed is true when the sample guard passed the zip's files: then,
	// and only then, Zip holds the zip.
	Passed bool `json:"passed"`
	// Anonymized is true when the zip holds an anonymized copy of the
	// library, not the library as it is.
	Anonymized bool `json:"anonymized"`
	// Digest is the library digest of the zip's files, which ReadZip and
	// Digest give back from the zip: LibraryDigest, or the anonymized
	// copy's digest. Empty with no zip.
	Digest string `json:"digest,omitempty"`
	// FileName is the zip's default file name,
	// "<library name>-<first 12 hex digits of Digest>.zip", the name
	// cleaned as folder names are (parser.CleanName; "library" when
	// nothing is left). Empty with no zip.
	FileName string `json:"file_name,omitempty"`
	// Files are the zip's entries, sorted; empty with no zip.
	Files []string `json:"files"`
	// Guard is the sample guard's result: over the zip's files when it
	// passed, else the block.
	Guard *guard.Result `json:"guard"`
	// Anonymize is the anonymization, when the guard blocked and a key was
	// given: its Mapping and Originals hold the real values and stay on
	// the person's machine.
	Anonymize *guard.AnonymizeResult `json:"anonymize,omitempty"`

	// Zip is the zip's bytes; nil unless Passed.
	Zip []byte `json:"-"`
}

// ExportZip is a person step ("zip export" in PersonSteps): never offer it
// over MCP.
//
// ExportZip builds a zip of the whole library at the root of fsys, which
// must load cleanly: the library folder verbatim, with library.yaml at the
// zip's root, every file of the library's file set (FileSet: guard.yaml
// included, dotfiles and dot folders left out) and nothing added. The zip
// is deterministic: entries sorted by path, no folder entries, and every
// entry with the same fixed timestamp (1980-01-01 00:00:00), mode (0644) and
// compression (deflate, best compression). The same files always give the
// same bytes, and the digest of the zip's files (ReadZip, then Digest)
// equals the library digest.
//
// The sample guard runs over every file first (guard.Scan), with the
// library's guard.yaml acceptances, and there is no way around it. When it
// blocks:
//
//   - with no key, ExportZip returns no zip, the result with the guard's
//     findings, and a *guard.Blocked error;
//   - with a key, it anonymizes a copy of the library (guard.Anonymize over
//     every sample not yet anonymized, with its self-check), runs the guard
//     over the whole copy again, and returns a zip of the copy only if that
//     passes. If the anonymizer refuses or the guard still blocks (a finding
//     in a template, say, which the anonymizer never rewrites), it returns
//     no zip and a *guard.Blocked error, with Anonymize saying why.
//
// When the guard passes, a key is not used. ExportZip reads the library
// once and never writes; it returns the zip as data.
//
// It returns an error when the library doesn't load cleanly (a
// *parser.LoadError), the options are wrong, or the anonymizer can't run.
func ExportZip(fsys fs.FS, opts *ZipOptions) (*ZipResult, error) {
	if opts == nil {
		opts = &ZipOptions{}
	}
	snap, digest, err := snapshot(fsys)
	if err != nil {
		return nil, err
	}
	lib, err := Load(snap)
	if err != nil {
		return nil, err
	}
	res := &ZipResult{
		Kind: KindZipExport, FormatVersion: parser.ResultFormatVersion,
		LibraryID: lib.Config.ID, LibraryDigest: digest, Files: []string{},
	}
	gres, err := guard.Scan(snap, nil)
	if err != nil {
		return nil, err
	}
	gres.SetLibrary(lib.Config.ID, digest)
	res.Guard = gres

	out := snap
	if !gres.Passed {
		if opts.Key == nil {
			return res, &guard.Blocked{Result: gres}
		}
		ares, err := guard.Anonymize(snap, &guard.AnonymizeOptions{Key: opts.Key, By: opts.By, At: opts.At})
		if err != nil {
			return nil, err
		}
		ares.SetLibrary(lib.Config.ID, digest)
		res.Anonymize = ares
		if ares.Refused {
			return res, &guard.Blocked{Result: gres}
		}
		out = guard.OverlayFS(snap, ares.Files)
		if _, err := Load(out); err != nil {
			return nil, fmt.Errorf("the anonymized copy doesn't load: %w", err)
		}
		again, err := guard.Scan(out, nil)
		if err != nil {
			return nil, err
		}
		again.SetLibrary(lib.Config.ID, digest)
		res.Guard = again
		if !again.Passed {
			return res, &guard.Blocked{Result: again}
		}
		res.Anonymized = true
	}

	files, err := FileSet(out)
	if err != nil {
		return nil, err
	}
	data, err := writeZip(out, files)
	if err != nil {
		return nil, err
	}
	if res.Digest, err = Digest(out); err != nil {
		return nil, err
	}
	name := parser.CleanName(lib.Config.Name)
	if name == "" {
		name = "library"
	}
	res.FileName = name + "-" + strings.TrimPrefix(res.Digest, "sha256:")[:12] + ".zip"
	res.Files = files
	res.Zip = data
	res.Passed = true
	return res, nil
}

// writeZip writes the files of fsys, in the order given, as a zip in the
// fixed format.
func writeZip(fsys fs.FS, files []string) ([]byte, error) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, zipLevel)
	})
	for _, p := range files {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, fmt.Errorf("%s: cannot read: %w", p, err)
		}
		h := &zip.FileHeader{Name: p, Method: zip.Deflate, ModifiedDate: zipDate, ModifiedTime: zipTime}
		h.SetMode(zipMode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// ZipError is the error ReadZip returns for a zip it refuses.
type ZipError struct {
	// Entry is the entry the refusal is about, or empty for the whole zip.
	Entry   string
	Message string
}

func (e *ZipError) Error() string {
	if e.Entry == "" {
		return e.Message
	}
	return fmt.Sprintf("%q: %s", e.Entry, e.Message)
}

func zipErr(entry, format string, args ...any) error {
	return &ZipError{Entry: entry, Message: fmt.Sprintf(format, args...)}
}

// ReadZip reads a library zip (the library folder verbatim, as ExportZip
// writes it) into memory and returns its files as a read-only file system
// for the loader (Load) and the digest (Digest). Folder entries are
// allowed; dotfiles and the contents of dot folders are left out, as the
// loader and the digest leave them out.
//
// It refuses, with a *ZipError, a zip that isn't a library zip, rather than
// reading part of it:
//
//   - an entry name that isn't a clean library-relative path: absolute, with
//     a "." or ".." segment or an empty one, a backslash, a NUL, or not
//     UTF-8;
//   - two entries of one name, or of names that differ only in case (they
//     would be one file on a case-insensitive file system), or a name that
//     is both a file and a folder;
//   - a symlink or other entry that is neither a regular file nor a folder;
//   - an encrypted entry, or one compressed other than stored or deflated;
//   - no library.yaml at the zip's root (a zip of the folder holding the
//     library, rather than of the library, is told so);
//   - more than MaxZipEntries entries, or files that unpack to more than
//     MaxZipBytes, whatever their headers say.
//
// It doesn't load the library: ImportZip does both.
func ReadZip(data []byte) (fs.FS, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, zipErr("", "not a zip file: %v", err)
	}
	if len(zr.File) > MaxZipEntries {
		return nil, zipErr("", "more than %d entries (a library zip holds a parser library's text files)", MaxZipEntries)
	}
	var declared uint64
	for _, f := range zr.File {
		declared += f.UncompressedSize64
	}
	if declared > MaxZipBytes {
		return nil, zipErr("", "its files unpack to more than %d MiB", MaxZipBytes>>20)
	}

	names := map[string]bool{}      // every entry name, as written
	kind := map[string]bool{}       // clean path → is a folder
	spelling := map[string]string{} // lower-cased path → its spelling
	files := map[string]*zip.File{} // clean path → entry
	addPath := func(p string, dir bool) error {
		if was, ok := kind[p]; ok {
			if was != dir {
				return zipErr(p, "both a file and a folder")
			}
			if !dir {
				return zipErr(p, "more than one entry")
			}
		}
		kind[p] = dir
		low := strings.ToLower(p)
		if s, ok := spelling[low]; ok && s != p {
			return zipErr(p, "differs from %q only in case (one file on a case-insensitive file system)", s)
		}
		spelling[low] = p
		return nil
	}
	for _, f := range zr.File {
		name := f.Name
		if err := checkZipName(name); err != nil {
			return nil, err
		}
		if names[name] {
			return nil, zipErr(name, "more than one entry")
		}
		names[name] = true
		mode := f.Mode()
		dir := strings.HasSuffix(name, "/") || mode.IsDir()
		clean := strings.TrimSuffix(name, "/")
		switch {
		case f.Flags&0x1 != 0:
			return nil, zipErr(clean, "encrypted (a library zip is never encrypted)")
		case !dir && mode&fs.ModeType != 0:
			return nil, zipErr(clean, "not a regular file (symlinks and special files are not allowed)")
		case !dir && f.Method != zip.Store && f.Method != zip.Deflate:
			return nil, zipErr(clean, "compressed with method %d (only stored and deflated entries are read)", f.Method)
		}
		if dottedPath(clean) {
			continue
		}
		for d := parentPath(clean); d != ""; d = parentPath(d) {
			if err := addPath(d, true); err != nil {
				return nil, err
			}
		}
		if err := addPath(clean, dir); err != nil {
			return nil, err
		}
		if !dir {
			files[clean] = f
		}
	}
	if _, ok := files[LibraryFile]; !ok {
		var nested []string
		for p := range files {
			if strings.HasSuffix(p, "/"+LibraryFile) {
				nested = append(nested, p)
			}
		}
		sort.Strings(nested)
		if len(nested) > 0 {
			return nil, zipErr("", "no %s at the zip's root, but %s: zip the library folder's contents, not the folder holding them", LibraryFile, nested[0])
		}
		return nil, zipErr("", "no %s at the zip's root (a library zip holds the library folder verbatim)", LibraryFile)
	}

	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := fstest.MapFS{}
	var total int64
	for _, p := range paths {
		rc, err := files[p].Open()
		if err != nil {
			return nil, zipErr(p, "%v", err)
		}
		b, err := io.ReadAll(io.LimitReader(rc, MaxZipBytes-total+1))
		rc.Close()
		if err != nil {
			return nil, zipErr(p, "%v", err)
		}
		total += int64(len(b))
		if total > MaxZipBytes {
			return nil, zipErr("", "its files unpack to more than %d MiB", MaxZipBytes>>20)
		}
		out[p] = &fstest.MapFile{Data: b, Mode: 0o644}
	}
	for p, dir := range kind {
		if dir {
			if _, ok := out[p]; !ok {
				out[p] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
			}
		}
	}
	return out, nil
}

func checkZipName(name string) error {
	switch {
	case !utf8.ValidString(name):
		return zipErr(name, "an entry name that isn't valid UTF-8")
	case strings.Contains(name, "\x00"):
		return zipErr(name, "a NUL in an entry name")
	case name == "" || name == "/":
		return zipErr(name, "an empty entry name")
	case strings.Contains(name, "\\"):
		return zipErr(name, "a backslash in an entry name")
	case strings.HasPrefix(name, "/"):
		return zipErr(name, "an absolute path")
	}
	for _, seg := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return zipErr(name, "not a clean library-relative path")
		}
	}
	return nil
}

// dottedPath reports whether a path has a dot segment (a dotfile or a file
// in a dot folder), which the loader and the digest leave out.
func dottedPath(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func parentPath(p string) string {
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return ""
	}
	return p[:i]
}

// ZipImportResult is the outcome of ImportZip: a library zip that loads.
type ZipImportResult struct {
	// Kind is KindZipImport.
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	// LibraryID, LibraryName and LibraryDigest are the zip's library: its
	// id and name from library.yaml, and the digest of its files (the
	// digest of the folder it was exported from).
	LibraryID     string `json:"library_id"`
	LibraryName   string `json:"library_name"`
	LibraryDigest string `json:"library_digest"`
	// Paths are the library-relative paths of the files, sorted.
	Paths []string `json:"files"`

	// Files are the files to write, sorted by path.
	Files []File `json:"-"`
	// Library is the library as loaded.
	Library *Library `json:"-"`
}

// ImportZip is a person step ("zip import" in PersonSteps): never offer it
// over MCP.
//
// ImportZip reads a library zip (ReadZip) and loads the whole library
// through the loader (Load). It returns the files to write only when the
// zip reads and the library loads with no problem: on any error it returns
// none, so a bad zip never leaves a half-imported library. The error is a
// *ZipError for a zip ReadZip refuses and a *parser.LoadError for a library
// that doesn't load. It never writes.
func ImportZip(data []byte) (*ZipImportResult, error) {
	fsys, err := ReadZip(data)
	if err != nil {
		return nil, err
	}
	lib, err := Load(fsys)
	if err != nil {
		return nil, err
	}
	digest, err := Digest(fsys)
	if err != nil {
		return nil, err
	}
	paths, err := FileSet(fsys)
	if err != nil {
		return nil, err
	}
	res := &ZipImportResult{
		Kind: KindZipImport, FormatVersion: parser.ResultFormatVersion,
		LibraryID: lib.Config.ID, LibraryName: lib.Config.Name, LibraryDigest: digest,
		Paths: paths, Library: lib,
	}
	for _, p := range paths {
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, err
		}
		res.Files = append(res.Files, File{Path: p, Data: b})
	}
	return res, nil
}
