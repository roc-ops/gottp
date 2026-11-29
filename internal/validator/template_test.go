package validator

import (
	"testing"

	"github.com/roc-ops/gottp/internal/parser"
)

// The group pattern check reads the pattern as a Python regex, as the
// compiler does (#151).
func TestValidateGroupPatternIsPython(t *testing.T) {
	for _, tc := range []struct {
		pattern string
		valid   bool
	}{
		{`a\Z`, true},        // Python's \Z; Go's regexp rejects it
		{`x{,2}(?#c)`, true}, // Python-only syntax
		{`(?=a)`, false},     // RE2 can't express it
		{`(ab`, false},       // Python rejects it
	} {
		g := &parser.Group{Name: "g", Pattern: tc.pattern}
		res := NewValidator().ValidateTemplate(&parser.Template{Groups: []*parser.Group{g}})
		if res.Valid != tc.valid {
			t.Errorf("pattern %q: valid = %v (%v), want %v", tc.pattern, res.Valid, res.Errors, tc.valid)
		}
	}
}
