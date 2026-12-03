package cli

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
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

// createFiles writes the files of a step that adds to a parser folder (or
// makes one): created are new files, which must not exist and are never
// overwritten, and replaced are files that exist (a manifest), each of
// which must still hold its bytes in before (when given) right up to the
// moment it is replaced. Every path must be inside within (a
// library-relative folder; "" for anywhere in the library), and no folder
// on the way may be a symlink. Every operation goes through an os.Root at
// root, so nothing lands outside the library even if a folder is swapped
// for a symlink while it writes.
//
// Every file is first written to a temporary file in its folder and
// synced. Then the new files are linked into place (a hard link fails if
// the file exists), then the replaced ones renamed over theirs, a
// manifest.yaml last in each group, so a manifest never names a file that
// isn't there yet. If anything fails, the new files and the folders made
// for them are removed again and the error says nothing was written.
func createFiles(rootDir, within string, created, replaced []library.File, before map[string][]byte) error {
	all := append(append([]library.File{}, manifestLast(created)...), manifestLast(replaced)...)
	isNew := len(created)
	for _, f := range all {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) || path.Clean(f.Path) != f.Path || (within != "" && !strings.HasPrefix(f.Path, within+"/")) {
			return fmt.Errorf("refusing to write %q: not a path inside %s", f.Path, path.Join(rootDir, within))
		}
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return err
	}
	defer root.Close()
	for i, f := range all {
		if err := noSymlinkOnTheWay(root, f.Path); err != nil {
			return err
		}
		target := filepath.Join(rootDir, filepath.FromSlash(f.Path))
		fi, err := root.Lstat(f.Path)
		switch {
		case i < isNew && err == nil:
			return broken("refusing to overwrite %s", target)
		case i >= isNew && err == nil && !fi.Mode().IsRegular():
			return broken("refusing to replace %s: not a regular file", target)
		case i >= isNew && errors.Is(err, fs.ErrNotExist):
			return broken("%s is gone", target)
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return err
		}
	}
	// The folders to make, outermost first, so a failure can remove them.
	var made []string
	undo := func(linked []string) {
		for _, f := range linked {
			root.Remove(f)
		}
		for i := len(made) - 1; i >= 0; i-- {
			root.Remove(made[i])
		}
	}
	for _, f := range all {
		var missing []string
		for d := path.Dir(f.Path); d != "."; d = path.Dir(d) {
			if _, err := root.Lstat(d); err == nil {
				break
			}
			missing = append(missing, d)
		}
		for i := len(missing) - 1; i >= 0; i-- {
			if err := root.Mkdir(missing[i], 0o755); err != nil {
				undo(nil)
				return err
			}
			made = append(made, missing[i])
		}
	}
	temps := make([]string, len(all))
	removeTemps := func() {
		for i, t := range temps {
			if t != "" {
				root.Remove(t)
				temps[i] = ""
			}
		}
	}
	defer removeTemps()
	nothing := func(err error) error {
		var paths []string
		for _, f := range all {
			paths = append(paths, f.Path)
		}
		return &writeError{err: err, notWritten: paths}
	}
	for i, f := range all {
		t, err := rootWriteTemp(root, path.Dir(f.Path), f.Data)
		if err != nil {
			removeTemps()
			undo(nil)
			return nothing(err)
		}
		temps[i] = t
	}
	var linked []string
	for i, f := range all {
		var err error
		if i < isNew {
			err = rootLink(root, temps[i], f.Path)
			if err != nil && !errors.Is(err, fs.ErrExist) {
				// Where hard links aren't supported, check, then
				// rename, as writeNew does.
				if _, statErr := root.Lstat(f.Path); errors.Is(statErr, fs.ErrNotExist) {
					if err = rootRename(root, temps[i], f.Path); err == nil {
						temps[i] = ""
					}
				} else {
					err = fs.ErrExist
				}
			}
			if err == nil {
				linked = append(linked, f.Path)
			} else if errors.Is(err, fs.ErrExist) {
				err = broken("refusing to overwrite %s", filepath.Join(rootDir, filepath.FromSlash(f.Path)))
			}
		} else {
			if want, ok := before[f.Path]; ok {
				if cur, rerr := root.ReadFile(f.Path); rerr != nil || !bytes.Equal(cur, want) {
					removeTemps()
					undo(linked)
					return broken("%s changed while gottp wrote, so nothing was written: run it again", filepath.Join(rootDir, filepath.FromSlash(f.Path)))
				}
			}
			if err = rootRename(root, temps[i], f.Path); err == nil {
				temps[i] = ""
			}
		}
		if err != nil {
			// Nothing replaced yet: the replaced files come last, and
			// there is only ever one, the manifest.
			removeTemps()
			undo(linked)
			return nothing(err)
		}
	}
	return nil
}

// rootLink and rootRename are the link and rename createFiles uses; tests
// replace them to make one fail.
var (
	rootLink   = func(r *os.Root, oldname, newname string) error { return r.Link(oldname, newname) }
	rootRename = func(r *os.Root, oldname, newname string) error { return r.Rename(oldname, newname) }
)

// rootWriteTemp writes data to a new temporary file (a dotfile, which the
// loader ignores) in dir under root, synced and closed, and returns its
// root-relative name.
func rootWriteTemp(root *os.Root, dir string, data []byte) (name string, err error) {
	var f *os.File
	for tries := 0; ; tries++ {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		name = path.Join(dir, ".gottp-"+hex.EncodeToString(b[:])+".tmp")
		f, err = root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) || tries > 10 {
			return "", err
		}
	}
	defer func() {
		if err != nil {
			f.Close()
			root.Remove(name)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return name, nil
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

// noSymlinkOnTheWay refuses a root-relative path when a folder on the way
// to it is a symlink or not a folder.
func noSymlinkOnTheWay(root *os.Root, rel string) error {
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], "/")
		fi, err := root.Lstat(dir)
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
