package cli

// SetRenameFile replaces the rename replaceFiles uses, for a test that makes
// one fail, and returns a function restoring it.
func SetRenameFile(f func(oldpath, newpath string) error) func() {
	old := renameFile
	renameFile = f
	return func() { renameFile = old }
}
