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
	return marshalNoEscape(v)
}

// ParserWarnings sums the approved software versions' gate 1 warnings
// (each ApproveResult.Warnings), as TestSummary.ParserWarnings sums a test
// run's.
func (res *ApproveTemplateResult) ParserWarnings() int {
	n := 0
	for _, p := range res.Parsers {
		n += len(p.Warnings)
	}
	return n
}

// MarshalJSON writes the result with parser_warnings (ParserWarnings) and
// passed_with_warnings (Passed with at least one), derived when it is
// encoded so they never disagree with passed and parsers. gottp approve
// --strict approves nothing then.
func (res ApproveTemplateResult) MarshalJSON() ([]byte, error) {
	type plain ApproveTemplateResult
	n := res.ParserWarnings()
	v := struct {
		plain
		ParserWarnings     int  `json:"parser_warnings"`
		PassedWithWarnings bool `json:"passed_with_warnings"`
	}{plain(res), n, res.Passed && n > 0}
	return marshalNoEscape(v)
}

// marshalNoEscape encodes v without HTML escaping: the encoder that called
// MarshalJSON escapes the bytes if it was asked to.
func marshalNoEscape(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
