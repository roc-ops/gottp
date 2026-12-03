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

// linkFile is os.Link, which createFiles puts new files in place with;
// tests replace it to make one fail.
var linkFile = os.Link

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

// createFiles writes the files of a step that adds to a parser folder (or
// makes one): created are new files, which must not exist and are never
// overwritten, and replaced are files that exist (a manifest). Every path
// must be inside within (a library-relative folder; "" for anywhere in the
// library), and no folder on the way may be a symlink, so nothing lands
// outside the library.
//
// Every file is first written to a temporary file in its folder and
// synced. Then the new files are linked into place (a hard link fails if
// the file exists), then the replaced ones renamed over theirs, a
// manifest.yaml last in each group, so a manifest never names a file that
// isn't there yet. If anything fails, the new files and the folders made
// for them are removed again and the error (a *writeError) says what was
// written.
func createFiles(root, within string, created, replaced []library.File) error {
	all := append(append([]library.File{}, manifestLast(created)...), manifestLast(replaced)...)
	isNew := len(created)
	targets := make([]string, len(all))
	for i, f := range all {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) || path.Clean(f.Path) != f.Path || (within != "" && !strings.HasPrefix(f.Path, within+"/")) {
			return fmt.Errorf("refusing to write %q: not a path inside %s", f.Path, path.Join(root, within))
		}
		if err := noSymlinkOnTheWay(root, f.Path); err != nil {
			return err
		}
		targets[i] = filepath.Join(root, filepath.FromSlash(f.Path))
		fi, err := os.Lstat(targets[i])
		switch {
		case i < isNew && err == nil:
			return broken("refusing to overwrite %s", targets[i])
		case i >= isNew && err == nil && !fi.Mode().IsRegular():
			return broken("refusing to replace %s: not a regular file", targets[i])
		case i >= isNew && errors.Is(err, fs.ErrNotExist):
			return broken("%s is gone", targets[i])
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return err
		}
	}
	// The folders to make, outermost first, so a failure can remove them.
	var made []string
	for _, t := range targets {
		var missing []string
		for d := filepath.Dir(t); d != root && len(d) > len(root); d = filepath.Dir(d) {
			if _, err := os.Lstat(d); err == nil {
				break
			}
			missing = append(missing, d)
		}
		for i := len(missing) - 1; i >= 0; i-- {
			if err := os.Mkdir(missing[i], 0o755); err != nil {
				removeAll(nil, made)
				return err
			}
			made = append(made, missing[i])
		}
	}
	temps := make([]string, len(all))
	removeTemps := func() {
		for i, t := range temps {
			if t != "" {
				os.Remove(t)
				temps[i] = ""
			}
		}
	}
	defer removeTemps()
	paths := func(from, to int) []string {
		var out []string
		for _, f := range all[from:to] {
			out = append(out, f.Path)
		}
		return out
	}
	for i := range all {
		t, err := writeTemp(targets[i], all[i].Data)
		if err != nil {
			removeTemps()
			removeAll(nil, made)
			return &writeError{err: err, notWritten: paths(0, len(all))}
		}
		temps[i] = t
	}
	var linked []string
	for i := range all {
		var err error
		if i < isNew {
			err = linkFile(temps[i], targets[i])
			if err != nil && !errors.Is(err, fs.ErrExist) {
				// Where hard links aren't supported, check, then
				// rename, as writeNew does.
				if _, statErr := os.Lstat(targets[i]); errors.Is(statErr, fs.ErrNotExist) {
					if err = renameFile(temps[i], targets[i]); err == nil {
						temps[i] = ""
					}
				} else {
					err = fs.ErrExist
				}
			}
			if err == nil {
				linked = append(linked, targets[i])
			} else if errors.Is(err, fs.ErrExist) {
				err = broken("refusing to overwrite %s", targets[i])
			}
		} else {
			err = renameFile(temps[i], targets[i])
		}
		if err != nil {
			// Nothing replaced yet: the new files are removed, so
			// nothing was written. (A rename is the last group, and
			// there is only ever one replaced file, the manifest.)
			removeTemps()
			removeAll(linked, made)
			return &writeError{err: err, notWritten: paths(0, len(all))}
		}
	}
	return nil
}

// manifestLast returns files with any manifest.yaml moved to the end.
func manifestLast(files []library.File) []library.File {
	var out, last []library.File
	for _, f := range files {
		if path.Base(f.Path) == parser.ManifestFile {
			last = append(last, f)
		} else {
			out = append(out, f)
		}
	}
	return append(out, last...)
}

// removeAll removes files, then the folders made for them, innermost
// first (a folder that isn't empty stays).
func removeAll(files, dirs []string) {
	for _, f := range files {
		os.Remove(f)
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		os.Remove(dirs[i])
	}
}

// noSymlinkOnTheWay refuses a library-relative path when a folder on the
// way to it, below root, is a symlink or not a folder.
func noSymlinkOnTheWay(root, rel string) error {
	dir := root
	parts := strings.Split(rel, "/")
	for _, p := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, p)
		fi, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return broken("refusing to write %s: %s is not a folder (symlinks are not allowed)", rel, dir)
		}
	}
	return nil
}
