package guard

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

// KeySize is the size of an anonymizer key in bytes.
const KeySize = 32

// NewKey returns a new random anonymizer key from crypto/rand. A library's
// key is the only secret the anonymizer uses: every fake value is derived
// from it, so a new key gives new fakes, which won't match those made with
// an earlier key. The engine never stores a key; its caller keeps it outside
// the library.
func NewKey() ([]byte, error) {
	return newKey(rand.Reader)
}

func newKey(r io.Reader) ([]byte, error) {
	key := make([]byte, KeySize)
	if _, err := io.ReadFull(r, key); err != nil {
		return nil, fmt.Errorf("can't make an anonymizer key: %w", err)
	}
	return key, nil
}

// EncodeKey writes a key as the text a key file holds: its 64 lowercase hex
// digits and a newline. The editor and the command line export and import
// keys in this form.
func EncodeKey(key []byte) ([]byte, error) {
	if len(key) != KeySize {
		return nil, errKeySize(len(key))
	}
	return []byte(hex.EncodeToString(key) + "\n"), nil
}

// DecodeKey reads a key file's text (EncodeKey's form; surrounding
// whitespace is allowed). Its errors never quote the text, which may be a
// key.
func DecodeKey(data []byte) ([]byte, error) {
	s := strings.TrimSpace(string(data))
	if len(s) != 2*KeySize {
		return nil, fmt.Errorf("not an anonymizer key: want %d hex digits", 2*KeySize)
	}
	key, err := hex.DecodeString(s)
	if err != nil {
		return nil, errors.New("not an anonymizer key: it holds a character that isn't a hex digit")
	}
	return key, nil
}

func errKeySize(n int) error {
	return fmt.Errorf("an anonymizer key is %d bytes, not %d", KeySize, n)
}
