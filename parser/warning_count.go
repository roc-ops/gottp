package parser

import (
	"bytes"
	"encoding/json"
)

// WarningCounts are the fields a check, parse or approve result's JSON
// adds after its own: derived from Passed and Warnings when the result is
// encoded, so they never disagree with them. A result that passed with warnings is not
// finished: each warning is fixed, or reported to the person.
type WarningCounts struct {
	// WarningCount is len(Warnings).
	WarningCount int `json:"warning_count"`
	// PassedWithWarnings is Passed with at least one warning.
	PassedWithWarnings bool `json:"passed_with_warnings"`
}

func warningCounts(passed bool, warnings []Failure) WarningCounts {
	return WarningCounts{WarningCount: len(warnings), PassedWithWarnings: passed && len(warnings) > 0}
}

// MarshalJSON writes the result with warning_count and
// passed_with_warnings (WarningCounts).
func (c CheckResult) MarshalJSON() ([]byte, error) {
	type plain CheckResult
	return marshalNoEscape(struct {
		plain
		WarningCounts
	}{plain(c), warningCounts(c.Passed, c.Warnings)})
}

// MarshalJSON writes the result with warning_count and
// passed_with_warnings (WarningCounts).
func (r ParseResult) MarshalJSON() ([]byte, error) {
	type plain ParseResult
	return marshalNoEscape(struct {
		plain
		WarningCounts
	}{plain(r), warningCounts(r.Passed, r.Warnings)})
}

// MarshalJSON writes the approval with warning_count and
// passed_with_warnings (WarningCounts): the gates passed, with warnings.
// gottp approve --strict approves nothing then.
func (r ApproveResult) MarshalJSON() ([]byte, error) {
	type plain ApproveResult
	return marshalNoEscape(struct {
		plain
		WarningCounts
	}{plain(r), warningCounts(r.Passed, r.Warnings)})
}

// marshalNoEscape encodes v without HTML escaping: the encoder that called
// MarshalJSON escapes the bytes if it was asked to, and leaves them as they
// are if not (gottp's own output writes template text as it is).
func marshalNoEscape(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
