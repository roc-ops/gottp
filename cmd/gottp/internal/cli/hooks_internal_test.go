package cli

import (
	"io/fs"
	"os"
	"path/filepath"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
)

// SetRenameFile replaces the rename replaceFiles and createFiles use, for
// a test that makes one fail, and returns a function restoring it.
func SetRenameFile(f func(oldpath, newpath string) error) func() {
	old, oldRoot := renameFile, rootRename
	renameFile = f
	rootRename = func(r *os.Root, o, n string) error { return f(filepath.Join(r.Name(), o), filepath.Join(r.Name(), n)) }
	return func() { renameFile, rootRename = old, oldRoot }
}

// SetImportHooks replaces the file writes and the final rename of zip
// import, for a test that makes one fail, and returns a function restoring
// them.
func SetImportHooks(write func(root string, files []library.File) error, rename func(oldpath, newpath string) error) func() {
	oldWrite, oldRename := importWrite, renameDir
	if write != nil {
		importWrite = write
	}
	if rename != nil {
		renameDir = rename
	}
	return func() { importWrite, renameDir = oldWrite, oldRename }
}

// SetCheckOutput replaces the guard check of JSON output, for a test that
// makes it block, and returns a function restoring it.
func SetCheckOutput(f func(fsys fs.FS, name string, data []byte) (*guard.Result, error)) func() {
	old := checkOutput
	checkOutput = f
	return func() { checkOutput = old }
}

// WriteFiles is writeFiles, for a test's write hook.
func WriteFiles(root string, files []library.File) error { return writeFiles(root, files, false) }

// SetLinkFile replaces the hard link createFiles puts new files in place
// with, for a test that makes one fail, and returns a function restoring
// it.
func SetLinkFile(f func(oldpath, newpath string) error) func() {
	old := rootLink
	rootLink = func(r *os.Root, o, n string) error { return f(filepath.Join(r.Name(), o), filepath.Join(r.Name(), n)) }
	return func() { rootLink = old }
}

// SetBeforeWrite sets a function sample add and parser new run between the
// engine's read and the write, for a test that changes the library there,
// and returns a function restoring it.
func SetBeforeWrite(f func()) func() {
	old := beforeWrite
	beforeWrite = f
	return func() { beforeWrite = old }
}

// SetLockAlive replaces how the library write lock tells whether a process
// on this host runs, and returns a function restoring it.
func SetLockAlive(f func(pid int) (alive, known bool)) func() {
	old := lockAlive
	lockAlive = f
	return func() { lockAlive = old }
}

// SetInitWrite replaces the write init makes its files with, for a test
// that makes it fail, and returns a function restoring it.
func SetInitWrite(f func(root string, files []library.File, dryRun bool) error) func() {
	old := initWrite
	initWrite = f
	return func() { initWrite = old }
}
