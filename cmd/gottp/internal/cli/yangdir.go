package cli

import (
	"flag"
	"io/fs"
	"os"
)

// yangDirFlag adds --yang-dir: a module folder a person supplies for the
// parsers bound to a standard YANG model (#633).
func yangDirFlag(fl *flag.FlagSet) *string {
	return fl.String("yang-dir", "", "a folder of standard YANG modules (<module>@<revision>.yang) for the parsers bound to a standard model, read after the library's yang/ folder: a module is used only when its sha256 is the one pinned. Only read; never written to the library or exported")
}

// yangDir opens --yang-dir; nil when it isn't given.
func (e *env) yangDir(v string) (fs.FS, error) {
	if v == "" {
		return nil, nil
	}
	dir := e.abs(v)
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, broken("--yang-dir: %v", err)
	}
	if !fi.IsDir() {
		return nil, broken("--yang-dir %s is not a folder", dir)
	}
	return os.DirFS(dir), nil
}
