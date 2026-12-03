package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// writeFiles writes the files an engine operation returned under root. It
// never overwrites: if any target exists it writes nothing. Each file is
// written to a temporary file in its folder, synced, then linked into place,
// so a reader sees either no file or the whole file. With dryRun it only
// checks and writes nothing.
func writeFiles(root string, files []library.File, dryRun bool) error {
	targets := make([]string, len(files))
	for i, f := range files {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) {
			return fmt.Errorf("refusing to write %q: not a path inside %s", f.Path, root)
		}
		targets[i] = filepath.Join(root, filepath.FromSlash(f.Path))
		if _, err := os.Lstat(targets[i]); err == nil {
			return broken("refusing to overwrite %s", targets[i])
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if dryRun {
		return nil
	}
	for i, f := range files {
		if err := writeNew(targets[i], f.Data); err != nil {
			return err
		}
	}
	return nil
}

// writeNew atomically creates path with data, failing if it exists.
func writeNew(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gottp-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// A hard link fails if path exists, so the check and the write are one
	// step. Where links aren't supported, fall back to check-then-rename.
	if err := os.Link(tmp.Name(), path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return broken("refusing to overwrite %s", path)
		}
		if _, statErr := os.Lstat(path); statErr == nil {
			return broken("refusing to overwrite %s", path)
		}
		return os.Rename(tmp.Name(), path)
	}
	return nil
}

// replaceFiles writes the files an engine operation returned under root,
// replacing any that exist: the caller has already decided they may be
// replaced. It writes every file to a temporary file in its folder and
// syncs it first; only when all of them are written does it rename them
// into place, a manifest.yaml last, so a parser's manifest (and its stamp)
// never changes before the files it vouches for. A reader sees each old
// file or the whole new one. If a write fails, nothing is renamed; if a
// rename fails, the error (a *writeError) says which files were written and
// which weren't. With dryRun it only checks and writes nothing.
func replaceFiles(root string, files []library.File, dryRun bool) error {
	targets := make([]string, len(files))
	for i, f := range files {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) {
			return fmt.Errorf("refusing to write %q: not a path inside %s", f.Path, root)
		}
		targets[i] = filepath.Join(root, filepath.FromSlash(f.Path))
		if fi, err := os.Lstat(targets[i]); err == nil && !fi.Mode().IsRegular() {
			return broken("refusing to replace %s: not a regular file", targets[i])
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if dryRun {
		return nil
	}
	order := make([]int, 0, len(files))
	for _, last := range []bool{false, true} {
		for i, f := range files {
			if (path.Base(f.Path) == parser.ManifestFile) == last {
				order = append(order, i)
			}
		}
	}
	temps := make([]string, len(files))
	defer func() {
		for _, t := range temps {
			if t != "" {
				os.Remove(t)
			}
		}
	}()
	notWritten := func(from int) []string {
		var out []string
		for _, i := range order[from:] {
			out = append(out, files[i].Path)
		}
		return out
	}
	for _, i := range order {
		t, err := writeTemp(targets[i], files[i].Data)
		if err != nil {
			return &writeError{err: err, notWritten: notWritten(0)}
		}
		temps[i] = t
	}
	var written []string
	for n, i := range order {
		if err := renameFile(temps[i], targets[i]); err != nil {
			return &writeError{err: err, written: written, notWritten: notWritten(n)}
		}
		temps[i] = ""
		written = append(written, files[i].Path)
	}
	return nil
}

// renameFile is os.Rename; tests replace it to make a rename fail.
var renameFile = os.Rename

// writeError is replaceFiles' error: what failed, and which files (by
// their paths under root) were written and which weren't.
type writeError struct {
	err                 error
	written, notWritten []string
}

func (e *writeError) Error() string {
	if len(e.written) == 0 {
		return fmt.Sprintf("%v; nothing was written (not written: %s)", e.err, listOrNone(e.notWritten))
	}
	return fmt.Sprintf("%v; written: %s; not written: %s", e.err, listOrNone(e.written), listOrNone(e.notWritten))
}

func (e *writeError) Unwrap() error { return e.err }

// listOrNone lists paths, or says "none".
func listOrNone(paths []string) string {
	if len(paths) == 0 {
		return "none"
	}
	return strings.Join(paths, ", ")
}

// writeTemp writes data to a new temporary file in path's folder, synced
// and closed, and returns its name.
func writeTemp(path string, data []byte) (name string, err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".gottp-*.tmp")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return "", err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	return tmp.Name(), nil
}
