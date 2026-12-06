package guard_test

import (
	"io/fs"
	"os"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
)

// viewFS reads the fixture library at root, arranged by command (ADR
// 0005), and returns its parsers as parser folders: the library's view,
// "<platform>/<software_version>/<command_stem>/", as a copy a test may
// change.
func viewFS(root string) fstest.MapFS {
	lib, _ := library.Load(os.DirFS(root))
	out := fstest.MapFS{}
	_ = fs.WalkDir(lib.View(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(lib.View(), p)
		out[p] = &fstest.MapFile{Data: data}
		return err
	})
	return out
}
