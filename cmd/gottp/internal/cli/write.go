package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/roc-ops/gottp/library"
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
// replaced. Each file is written to a temporary file in its folder, synced,
// then renamed into place, so a reader sees the old file or the whole new
// one. A command that writes several files is atomic per file, not as a
// set. With dryRun it only checks and writes nothing.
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
	for i, f := range files {
		if err := writeReplace(targets[i], f.Data); err != nil {
			return err
		}
	}
	return nil
}

// writeReplace atomically writes path with data, replacing it if it exists.
func writeReplace(path string, data []byte) error {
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
	return os.Rename(tmp.Name(), path)
}
