package guard

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// jsonLeaf is one string, number or object key of a JSON document, with
// where it is.
type jsonLeaf struct {
	// pointer is the RFC 6901 JSON Pointer of the value (for a key, of the
	// value the key names).
	pointer string
	// keys are the object keys on the way to the value, without array
	// indexes ("interfaces.description" from /0/interfaces/1/description).
	keys []string
	// isKey is true for an object key; value is then the key.
	isKey bool
	// number is true for a number; value is then its text.
	number bool
	value  string
	// offset is the byte offset of the token's first byte (the opening
	// quote of a string).
	offset int
}

type jsonWalker struct {
	data   []byte
	pos    int
	leaves []jsonLeaf
}

// walkJSON reads one JSON document and returns its strings, numbers and keys
// in document order.
func walkJSON(data []byte) ([]jsonLeaf, error) {
	w := &jsonWalker{data: data}
	w.space()
	if err := w.value("", nil, 0); err != nil {
		return nil, err
	}
	w.space()
	if w.pos != len(w.data) {
		return nil, fmt.Errorf("offset %d: more than one JSON value", w.pos)
	}
	return w.leaves, nil
}

func (w *jsonWalker) space() {
	for w.pos < len(w.data) {
		switch w.data[w.pos] {
		case ' ', '\t', '\n', '\r':
			w.pos++
		default:
			return
		}
	}
}

const maxJSONDepth = 1000

func (w *jsonWalker) value(ptr string, keys []string, depth int) error {
	if depth > maxJSONDepth {
		return errors.New("JSON nested too deeply")
	}
	if w.pos >= len(w.data) {
		return errors.New("unexpected end of JSON")
	}
	start := w.pos
	switch c := w.data[w.pos]; {
	case c == '{':
		w.pos++
		w.space()
		if w.pos < len(w.data) && w.data[w.pos] == '}' {
			w.pos++
			return nil
		}
		for {
			w.space()
			kstart := w.pos
			k, err := w.str()
			if err != nil {
				return err
			}
			kptr := ptr + "/" + strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
			kkeys := append(append([]string(nil), keys...), k)
			w.leaves = append(w.leaves, jsonLeaf{pointer: kptr, keys: kkeys, isKey: true, value: k, offset: kstart})
			w.space()
			if w.pos >= len(w.data) || w.data[w.pos] != ':' {
				return fmt.Errorf("offset %d: expected ':'", w.pos)
			}
			w.pos++
			w.space()
			if err := w.value(kptr, kkeys, depth+1); err != nil {
				return err
			}
			w.space()
			if w.pos < len(w.data) && w.data[w.pos] == ',' {
				w.pos++
				continue
			}
			if w.pos < len(w.data) && w.data[w.pos] == '}' {
				w.pos++
				return nil
			}
			return fmt.Errorf("offset %d: expected ',' or '}'", w.pos)
		}
	case c == '[':
		w.pos++
		w.space()
		if w.pos < len(w.data) && w.data[w.pos] == ']' {
			w.pos++
			return nil
		}
		for i := 0; ; i++ {
			w.space()
			if err := w.value(ptr+"/"+strconv.Itoa(i), keys, depth+1); err != nil {
				return err
			}
			w.space()
			if w.pos < len(w.data) && w.data[w.pos] == ',' {
				w.pos++
				continue
			}
			if w.pos < len(w.data) && w.data[w.pos] == ']' {
				w.pos++
				return nil
			}
			return fmt.Errorf("offset %d: expected ',' or ']'", w.pos)
		}
	case c == '"':
		s, err := w.str()
		if err != nil {
			return err
		}
		w.leaves = append(w.leaves, jsonLeaf{pointer: ptr, keys: keys, value: s, offset: start})
		return nil
	case c == '-' || (c >= '0' && c <= '9'):
		for w.pos < len(w.data) && strings.IndexByte("+-.eE0123456789", w.data[w.pos]) >= 0 {
			w.pos++
		}
		text := string(w.data[start:w.pos])
		if !json.Valid([]byte(text)) {
			return fmt.Errorf("offset %d: bad number %q", start, text)
		}
		w.leaves = append(w.leaves, jsonLeaf{pointer: ptr, keys: keys, number: true, value: text, offset: start})
		return nil
	default:
		for _, lit := range []string{"true", "false", "null"} {
			if strings.HasPrefix(string(w.data[w.pos:min(len(w.data), w.pos+len(lit))]), lit) {
				w.pos += len(lit)
				return nil
			}
		}
		return fmt.Errorf("offset %d: unexpected %q", w.pos, c)
	}
}

// str reads a JSON string at w.pos and returns it decoded.
func (w *jsonWalker) str() (string, error) {
	if w.pos >= len(w.data) || w.data[w.pos] != '"' {
		return "", fmt.Errorf("offset %d: expected a string", w.pos)
	}
	start := w.pos
	w.pos++
	for w.pos < len(w.data) {
		switch w.data[w.pos] {
		case '\\':
			w.pos += 2
			continue
		case '"':
			w.pos++
			var s string
			if err := json.Unmarshal(w.data[start:w.pos], &s); err != nil {
				return "", fmt.Errorf("offset %d: %v", start, err)
			}
			return s, nil
		}
		w.pos++
	}
	return "", errors.New("unterminated JSON string")
}
