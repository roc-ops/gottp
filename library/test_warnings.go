package library

import (
	"bytes"
	"encoding/json"
)

// PassedWithWarnings reports whether the run passed with a warning: a
// checked parser's gate 1 warning or a library load warning. gottp test
// --strict fails such a run.
func (res *TestResult) PassedWithWarnings() bool {
	return res.Passed && res.Summary.ParserWarnings+res.Summary.LibraryWarnings > 0
}

// MarshalJSON writes the result with passed_with_warnings
// (PassedWithWarnings), derived when it is encoded so it never disagrees
// with passed and the summary.
func (res TestResult) MarshalJSON() ([]byte, error) {
	type plain TestResult
	v := struct {
		plain
		PassedWithWarnings bool `json:"passed_with_warnings"`
	}{plain(res), res.PassedWithWarnings()}
	// No HTML escaping here: the encoder that called MarshalJSON escapes
	// the bytes if it was asked to.
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
