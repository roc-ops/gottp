package cli

import (
	"flag"
	"io/fs"
	"os"
)

// yangDirFlag adds --yang-dir, which may be given more than once: module
// folders a person supplies for the parsers bound to a standard YANG model
// (#633).
func yangDirFlag(fl *flag.FlagSet) *stringList {
	var dirs stringList
	fl.Var(&dirs, "yang-dir", "a folder of standard YANG modules (<module>@<revision>.yang) for the parsers bound to a standard model, read after the library's yang/ folder (may be given more than once, read in order): a module is used only when its sha256 is the one pinned. Only read; never written to the library or exported")
	return &dirs
}

// yangDir opens each --yang-dir, in order; nil when none is given.
func (e *env) yangDir(dirs *stringList) ([]fs.FS, error) {
	var out []fs.FS
	for _, v := range *dirs {
		dir := e.abs(v)
		fi, err := os.Stat(dir)
		if err != nil {
			return nil, broken("--yang-dir: %v", err)
		}
		if !fi.IsDir() {
			return nil, broken("--yang-dir %s is not a folder", dir)
		}
		out = append(out, os.DirFS(dir))
	}
	return out, nil
}
