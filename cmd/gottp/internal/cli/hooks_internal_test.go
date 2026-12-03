package cli

import (
	"io/fs"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
)

// SetRenameFile replaces the rename replaceFiles uses, for a test that makes
// one fail, and returns a function restoring it.
func SetRenameFile(f func(oldpath, newpath string) error) func() {
	old := renameFile
	renameFile = f
	return func() { renameFile = old }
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
	old := linkFile
	linkFile = f
	return func() { linkFile = old }
}
