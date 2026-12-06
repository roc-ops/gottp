package library

import (
	"bytes"
	"crypto/rand"
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/roc-ops/gottp/parser"
)

// File is one file an engine operation asks its caller to write. Its Path
// is slash-separated and relative to the library root.
type File = parser.File

// InitOptions describe a new library.
type InitOptions struct {
	Name        string
	Description string
	// ID is the library's UUID, normally from NewID.
	ID string
}

// Init returns the files of a new, empty library: library.yaml with the
// given name, description and id. It writes nothing. The same options always
// give the same bytes.
func Init(opts InitOptions) ([]File, error) {
	c := Config{
		Description:   opts.Description,
		FormatVersion: FormatVersion,
		ID:            opts.ID,
		Name:          opts.Name,
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&c); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	if _, err := ParseConfig(buf.Bytes()); err != nil {
		return nil, fmt.Errorf("library.yaml does not read back: %w", err)
	}
	return []File{{Path: LibraryFile, Data: buf.Bytes()}}, nil
}

// NewID returns a fresh random library id: a lowercase version 4 UUID.
func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
