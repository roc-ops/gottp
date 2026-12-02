package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// libraryFlag adds the shared --library flag.
func libraryFlag(fs *flag.FlagSet) *string {
	return fs.String("library", "", "library root (default: the nearest folder holding library.yaml, walking up from the current folder)")
}

// findLibrary returns the library root: --library when given (it must hold
// library.yaml), else the nearest folder holding library.yaml at or above
// the working folder.
func (e *env) findLibrary(flagValue string) (string, error) {
	if flagValue != "" {
		root := e.abs(flagValue)
		if !isFile(filepath.Join(root, library.LibraryFile)) {
			return "", broken("--library %s: no %s there (give the library root)", root, library.LibraryFile)
		}
		return root, nil
	}
	if root, ok := walkUp(e.inv.Dir); ok {
		return root, nil
	}
	return "", broken("no %s in %s or any folder above it; run inside a library or pass --library <dir>", library.LibraryFile, e.inv.Dir)
}

// walkUp returns the nearest folder at or above dir holding library.yaml.
func walkUp(dir string) (string, bool) {
	dir = filepath.Clean(dir)
	for {
		if isFile(filepath.Join(dir, library.LibraryFile)) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// loadError turns an engine load error into an exit-2 error listing every
// problem with its library-relative file.
func loadError(root string, err error) error {
	var le *parser.LoadError
	if !errors.As(err, &le) {
		return broken("library %s: %v", root, err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "library %s is broken (%d problem", root, len(le.Problems))
	if len(le.Problems) != 1 {
		b.WriteString("s")
	}
	b.WriteString("):")
	for _, p := range le.Problems {
		b.WriteString("\n  " + p.Error())
	}
	return broken("%s", b.String())
}
