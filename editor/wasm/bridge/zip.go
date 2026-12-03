package bridge

import (
	"errors"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// MaxZipSize is the most a zip import unpacks, in bytes, over all its
// files: 64 MiB, a quarter of the command line's limit, since the editor
// holds the whole library in the browser's memory.
const MaxZipSize = 64 << 20

// MaxZipEntries is the most entries (files, folders and the dot entries
// left out) a zip import reads: half the command line's limit, and ample
// for a text library.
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
// at its root) and loads it through the library loader, with the engine's
// zip import (library.ImportZip): the one zip reader the command line uses
// too. It returns the files to put in the working copy only when the whole
// library loads with no problem: on any error nothing is imported, and the
// response says why. Dotfiles and dot folders in the zip are left out, as
// the loader and the library digest leave them out; anything unusual is
// refused loudly (see library.ReadZip).
func ImportZip(data []byte) (Files, *Response) {
	imp, err := library.ImportZip(data, &library.ZipReadOptions{MaxBytes: MaxZipSize, MaxEntries: MaxZipEntries})
	if err != nil {
		var le *parser.LoadError
		if errors.As(err, &le) {
			r := failure(err)
			r.Error = "zip import: the library doesn't load, so nothing was imported: " + r.Error
			return nil, r
		}
		return nil, &Response{Error: "zip import: " + err.Error()}
	}
	files := make(Files, len(imp.Files))
	for _, f := range imp.Files {
		files[f.Path] = f.Data
	}
	return files, result(ZipImportResult{
		Digest: imp.LibraryDigest, Files: imp.Paths, ID: imp.LibraryID, Kind: KindZipImport, Name: imp.LibraryName,
	})
}
