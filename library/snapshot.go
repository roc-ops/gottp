package library

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing/fstest"
)

// snapshot reads the library at the root of fsys once, into memory, and
// returns that copy with the digest of exactly those bytes. Everything the
// loader looks at is copied: folders, files and non-regular entries (kept
// as entries, so the loader still reports them). Dotfiles and dot folders
// are left out, as the loader ignores them and the digest doesn't cover
// them.
//
// When a folder or file can't be read, or the file set holds a non-regular
// file, there is no digest: snapshot returns fsys itself (so the loader
// reports what it finds there) and the reason.
func snapshot(fsys fs.FS) (fs.FS, string, error) {
	snap := fstest.MapFS{}
	var files []string
	var bad error
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		switch {
		case d.IsDir():
			snap[p] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
		case !d.Type().IsRegular():
			snap[p] = &fstest.MapFile{Mode: d.Type()}
			if bad == nil {
				bad = fmt.Errorf("%s: not a regular file (symlinks and special files are not allowed)", p)
			}
		default:
			data, err := fs.ReadFile(fsys, p)
			if err != nil {
				return fmt.Errorf("%s: cannot read: %w", p, err)
			}
			snap[p] = &fstest.MapFile{Data: data, Mode: 0o644}
			files = append(files, p)
		}
		return nil
	})
	if err == nil {
		err = bad
	}
	if err != nil {
		return fsys, "", err
	}
	sort.Strings(files)
	h := sha256.New()
	var n [8]byte
	for _, p := range files {
		data := snap[p].Data
		h.Write([]byte(p))
		h.Write([]byte{0})
		binary.BigEndian.PutUint64(n[:], uint64(len(data)))
		h.Write(n[:])
		h.Write(data)
	}
	return snap, "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}
