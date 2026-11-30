package input

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/pyre"
	"github.com/roc-ops/gottp/internal/sandbox"
)

// ErrNoFileSystem is returned where gottp runs without a file system (the
// browser editor, GOOS=js), which can't read the files a template names.
var ErrNoFileSystem = errors.New("in the browser gottp can't read files, so a template's <input url=...> and group input= paths work only where gottp runs with a file system")

// ListFiles returns the files path names, as Python TTP's
// load_files(path, extensions, filters, read=False) finds them
// (ttp/utils/loaders.py):
//   - path itself when it is a file, absolute or relative to the working
//     directory;
//   - else the file of that name inside the directory the
//     TTP_TEMPLATES_DIR environment variable names;
//   - else, when path is a directory, each file in it (not its
//     subdirectories, and not recursively), whose last "."-separated name
//     part is one of extensions (when there are any) and in which every
//     regex in filters finds a match (Python's re.search). The names are
//     path joined with each file's name as Python's os.path.join joins
//     them, sorted by name: TTP takes os.listdir's order, which is the
//     file system's.
//
// found is false when path is none of those: TTP then reads path as text
// data. An invalid filters regex is an error, as Python's re raises.
// An enabled policy (the Sandbox option) refuses, before it looks at
// anything; without a file system (GOOS=js) err is ErrNoFileSystem.
func ListFiles(p sandbox.Policy, path string, extensions, filters []string) (files []string, found bool, err error) {
	if err := p.Check(); err != nil {
		return nil, false, err
	}
	if runtime.GOOS == "js" {
		return nil, false, ErrNoFileSystem
	}
	if path == "" {
		return nil, false, nil
	}
	if isFile(p, path) {
		return []string{path}, true, nil
	}
	if dir := p.Getenv("TTP_TEMPLATES_DIR"); dir != "" {
		inDir := path
		if !filepath.IsAbs(path) {
			// As Python's os.path.join: "./a.txt" stays as it is.
			inDir = pyJoin(dir, path)
		}
		if isFile(p, inDir) {
			return []string{inDir}, true, nil
		}
	}
	info, err := p.Stat(path)
	if err != nil || !info.IsDir() {
		return nil, false, nil
	}
	files, err = ListDir(p, path, extensions, filters)
	return files, true, err
}

// ListDir returns the files in the directory dir (not its subdirectories,
// and not recursively; a symbolic link to a file counts, as Python's
// os.path.isfile follows it) whose last "."-separated name part is one of
// extensions (when there are any) and in which every regex in filters
// finds a match (Python's re.search). The names are dir joined with each
// file's name as Python's os.path.join joins them, sorted by name: Python
// TTP takes os.listdir's order, which is the file system's. An invalid
// filters regex is an error, as Python's re raises. An enabled policy
// (the Sandbox option) refuses.
func ListDir(p sandbox.Policy, dir string, extensions, filters []string) ([]string, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	res := make([]*pyre.Regexp, 0, len(filters))
	for _, f := range filters {
		re, err := pyre.Compile(f)
		if err != nil {
			return nil, fmt.Errorf("filters regex %q: %w", f, err)
		}
		res = append(res, re)
	}
	entries, err := p.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		name := e.Name()
		full := pyJoin(dir, name)
		if !isFile(p, full) {
			continue
		}
		if len(extensions) > 0 && !contains(extensions, name[strings.LastIndex(name, ".")+1:]) {
			continue
		}
		keep := true
		for _, re := range res {
			if !re.Search(name) {
				keep = false
				break
			}
		}
		if keep {
			files = append(files, full)
		}
	}
	return files, nil
}

// ReadTextFile reads the file path names as Python's open(path, "r",
// encoding="utf-8").read() does: UTF-8 text, with universal newlines
// ("\r\n" and "\r" read as "\n"). An enabled policy (the Sandbox option)
// refuses.
func ReadTextFile(p sandbox.Policy, path string) (string, error) {
	b, err := p.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return "", fmt.Errorf("file %q is not UTF-8 text", path)
	}
	s := string(b)
	if strings.IndexByte(s, '\r') >= 0 {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "\n")
	}
	return s, nil
}

// isFile reports whether path names a regular file, following symbolic
// links, as Python's os.path.isfile.
func isFile(p sandbox.Policy, path string) bool {
	info, err := p.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// pyJoin joins dir and name as Python's os.path.join on POSIX: a "/"
// between them unless dir ends with one.
func pyJoin(dir, name string) string {
	if dir == "" || strings.HasSuffix(dir, "/") || strings.HasSuffix(dir, string(filepath.Separator)) {
		return dir + name
	}
	return dir + string(filepath.Separator) + name
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
