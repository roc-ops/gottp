package library

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// FileSet returns the library-relative paths of the files that make up a
// library, sorted byte-wise: every regular file except dotfiles and the
// contents of dot folders (such as .git). It is the file set a zip export
// holds and the library digest covers. It fails on a symlink or other
// non-regular file.
func FileSet(fsys fs.FS) ([]string, error) {
	var files []string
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
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s: not a regular file (symlinks and special files are not allowed)", p)
		}
		files = append(files, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// Digest returns the library digest, "sha256:<hex>": the SHA-256 over the
// library's file set (see FileSet). For each file in sorted order the hash
// takes its library-relative path, a zero byte, its length as an 8-byte
// big-endian integer and its bytes. The same contents always give the same
// digest; any change to a path or a byte gives a new one. The digest is
// computed on demand and never stored in the library.
func Digest(fsys fs.FS) (string, error) {
	files, err := FileSet(fsys)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var n [8]byte
	for _, p := range files {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return "", fmt.Errorf("%s: cannot read: %w", p, err)
		}
		h.Write([]byte(p))
		h.Write([]byte{0})
		binary.BigEndian.PutUint64(n[:], uint64(len(data)))
		h.Write(n[:])
		h.Write(data)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}
