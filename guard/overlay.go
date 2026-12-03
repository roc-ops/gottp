package guard

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"path"
	"sort"
	"time"

	"github.com/roc-ops/gottp/parser"
)

// overlayFS is a read-only file system: base with some files written over
// it (and new ones added), so the guard can re-scan a library as it would be
// after the anonymizer's files are written, without writing them.
type overlayFS struct {
	base  fs.FS
	files map[string][]byte
	// dirs are the folders the overlay's files imply.
	dirs map[string]bool
}

// OverlayFS returns base as it would be with files written over it (and
// new ones added), read-only and in memory: what a command can check, with
// Scan, before it writes anything. A later file of the same path wins.
func OverlayFS(base fs.FS, files []parser.File) fs.FS {
	m := make(map[string][]byte, len(files))
	for _, f := range files {
		m[f.Path] = f.Data
	}
	return newOverlayFS(base, m)
}

func newOverlayFS(base fs.FS, files map[string][]byte) *overlayFS {
	o := &overlayFS{base: base, files: files, dirs: map[string]bool{".": true}}
	for p := range files {
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			o.dirs[d] = true
		}
	}
	return o
}

var (
	_ fs.ReadDirFS  = (*overlayFS)(nil)
	_ fs.ReadFileFS = (*overlayFS)(nil)
	_ fs.StatFS     = (*overlayFS)(nil)
)

func (o *overlayFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if data, ok := o.files[name]; ok {
		return &memFile{info: memInfo{name: path.Base(name), size: int64(len(data))}, r: bytes.NewReader(data)}, nil
	}
	fi, err := o.Stat(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	if !fi.IsDir() {
		return o.base.Open(name)
	}
	ents, err := o.ReadDir(name)
	if err != nil {
		return nil, err
	}
	return &dirFile{info: fi, ents: ents}, nil
}

func (o *overlayFS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrInvalid}
	}
	if data, ok := o.files[name]; ok {
		return append([]byte(nil), data...), nil
	}
	return fs.ReadFile(o.base, name)
}

func (o *overlayFS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	if data, ok := o.files[name]; ok {
		return memInfo{name: path.Base(name), size: int64(len(data))}, nil
	}
	fi, err := fs.Stat(o.base, name)
	if errors.Is(err, fs.ErrNotExist) && o.dirs[name] {
		return memInfo{name: path.Base(name), dir: true}, nil
	}
	return fi, err
}

// ReadDir lists base's entries with the overlay's files and folders merged
// in, sorted by name.
func (o *overlayFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	byName := map[string]fs.DirEntry{}
	ents, err := fs.ReadDir(o.base, name)
	if err != nil && !(errors.Is(err, fs.ErrNotExist) && o.dirs[name]) {
		return nil, err
	}
	for _, e := range ents {
		byName[e.Name()] = e
	}
	child := func(p string) (string, bool) {
		if name == "." {
			return p, true
		}
		if len(p) > len(name)+1 && p[:len(name)] == name && p[len(name)] == '/' {
			return p[len(name)+1:], true
		}
		return "", false
	}
	for p, data := range o.files {
		if rest, ok := child(p); ok && path.Base(rest) == rest {
			byName[rest] = fs.FileInfoToDirEntry(memInfo{name: rest, size: int64(len(data))})
		}
	}
	for d := range o.dirs {
		if d == "." {
			continue
		}
		if rest, ok := child(d); ok && path.Base(rest) == rest {
			if _, have := byName[rest]; !have {
				byName[rest] = fs.FileInfoToDirEntry(memInfo{name: rest, dir: true})
			}
		}
	}
	out := make([]fs.DirEntry, 0, len(byName))
	for _, e := range byName {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out, nil
}

type memInfo struct {
	name string
	size int64
	dir  bool
}

func (i memInfo) Name() string { return i.name }
func (i memInfo) Size() int64  { return i.size }
func (i memInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o755
	}
	return 0o644
}
func (i memInfo) ModTime() time.Time { return time.Time{} }
func (i memInfo) IsDir() bool        { return i.dir }
func (i memInfo) Sys() any           { return nil }

type memFile struct {
	info memInfo
	r    *bytes.Reader
}

func (f *memFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *memFile) Read(b []byte) (int, error) { return f.r.Read(b) }
func (f *memFile) Close() error               { return nil }

// dirFile is an open folder of the overlay: its merged entries.
type dirFile struct {
	info fs.FileInfo
	ents []fs.DirEntry
	pos  int
}

func (d *dirFile) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *dirFile) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.info.Name(), Err: errors.New("is a directory")}
}
func (d *dirFile) Close() error { return nil }

// ReadDir reads the folder's entries as fs.ReadDirFile says: n <= 0 gives
// the rest, n > 0 at most n (io.EOF at the end).
func (d *dirFile) ReadDir(n int) ([]fs.DirEntry, error) {
	rest := d.ents[d.pos:]
	if n <= 0 {
		d.pos = len(d.ents)
		return rest, nil
	}
	if len(rest) == 0 {
		return nil, io.EOF
	}
	n = min(n, len(rest))
	d.pos += n
	return rest[:n], nil
}

var (
	_ io.Reader      = (*memFile)(nil)
	_ fs.ReadDirFile = (*dirFile)(nil)
)
