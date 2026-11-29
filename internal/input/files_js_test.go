//go:build js

package input

import (
	"errors"
	"testing"
)

// Without a file system ListFiles says so, rather than finding nothing.
func TestListFilesNoFileSystem(t *testing.T) {
	if _, _, err := ListFiles("a.txt", nil, nil); !errors.Is(err, ErrNoFileSystem) {
		t.Errorf("ListFiles = %v, want ErrNoFileSystem", err)
	}
}
