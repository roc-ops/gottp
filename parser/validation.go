package parser

import (
	"fmt"
	"sort"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// Severities of a ValidationError.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// ValidationError is gottp's public YANG validation error: a schema module
// that doesn't load, or a parse's output that doesn't fit its schema. Gate 2
// counts a warning as a failure, as it does an error.
type ValidationError struct {
	// Severity is "error" or "warning".
	Severity string `json:"severity"`
	// Message says what is wrong.
	Message string `json:"message"`
	// Module is the YANG module the problem is in or validated against.
	Module string `json:"module,omitempty"`
	// Group is the template group (by name) whose records were validated.
	Group string `json:"group,omitempty"`
	// Path is the YANG path validated against, and Field the record field
	// the problem is about.
	Path  string `json:"path,omitempty"`
	Field string `json:"field,omitempty"`
	// Line and Column are the 1-based position in the sample the field (or
	// its record) came from, when known.
	Line   int `json:"line,omitempty"`
	Column int `json:"column,omitempty"`
}

func (e *ValidationError) Error() string {
	if e.Group == "" && e.Path == "" {
		return e.Message
	}
	s := fmt.Sprintf("YANG validation %s in group '%s' at path '%s'", e.Severity, e.Group, e.Path)
	if e.Field != "" {
		s += fmt.Sprintf(", field '%s'", e.Field)
	}
	return s + ": " + e.Message
}

const noSuchModule = "no such module:"

// CheckYANGModule parses content as the YANG module name and resolves it
// together with the already-loaded modules (module name -> content): every
// module is parsed into one set and processed together, the way a parse
// loads ParseOptions.YANGModules, so imports resolve against the other
// loaded modules whatever their load order. A loaded entry stored under name
// is treated as the module being replaced.
//
// It returns nil when the module is usable, else a *ValidationError saying
// whether the module has a syntax error, imports modules that are not
// loaded, or has another problem (an unknown type, for example). Errors
// caused only by the other loaded modules are not blamed on this one.
func CheckYANGModule(name, content string, loaded map[string]string) error {
	fail := func(format string, args ...any) error {
		return &ValidationError{Severity: SeverityError, Module: name, Message: fmt.Sprintf(format, args...)}
	}
	if strings.TrimSpace(content) == "" {
		return fail("YANG module '%s' is empty", name)
	}

	probe := yang.NewModules()
	if err := probe.Parse(content, name); err != nil {
		return fail("syntax error in YANG module '%s': %v", name, err)
	}
	if len(probe.Modules)+len(probe.SubModules) == 0 {
		return fail("YANG module '%s' has no module or submodule statement", name)
	}

	baseline := make(map[string]bool)
	for _, err := range parseOthers(loaded, name).Process() {
		baseline[err.Error()] = true
	}

	ms := parseOthers(loaded, name)
	if err := ms.Parse(content, name); err != nil {
		return fail("YANG module '%s' conflicts with a loaded module: %v", name, err)
	}

	var missing, other []string
	seen := make(map[string]bool)
	for _, err := range ms.Process() {
		msg := err.Error()
		if baseline[msg] || seen[msg] {
			continue
		}
		seen[msg] = true
		if i := strings.Index(msg, noSuchModule); i >= 0 {
			missing = append(missing, strings.TrimSpace(msg[i+len(noSuchModule):]))
			continue
		}
		other = append(other, msg)
	}
	sort.Strings(missing)
	sort.Strings(other)

	switch {
	case len(missing) > 0 && len(other) > 0:
		return fail("YANG module '%s' imports module(s) not loaded: %s (load them first); other errors: %s",
			name, strings.Join(missing, ", "), strings.Join(other, "; "))
	case len(missing) > 0:
		return fail("YANG module '%s' imports module(s) not loaded: %s (load them first)",
			name, strings.Join(missing, ", "))
	case len(other) > 0:
		return fail("YANG module '%s' is invalid: %s", name, strings.Join(other, "; "))
	}
	return nil
}

// parseOthers parses every loaded module except skip into a fresh set.
// Modules that no longer parse are left out: they cannot satisfy an import,
// and their own errors belong to them, not to the module being checked.
func parseOthers(loaded map[string]string, skip string) *yang.Modules {
	names := make([]string, 0, len(loaded))
	for n := range loaded {
		if n != skip {
			names = append(names, n)
		}
	}
	sort.Strings(names)

	ms := yang.NewModules()
	for _, n := range names {
		_ = ms.Parse(loaded[n], n)
	}
	return ms
}

// SchemaModule returns the name of the one module a schema.yang holds, as
// gate 2 reads it (comments and all, through the YANG parser), or an error
// when it doesn't parse or holds other than exactly one module. It is the
// name gate 2 validates against, not the one SchemaModuleName derives from
// a manifest.
func SchemaModule(content []byte) (string, error) { return schemaModuleName(content) }

// schemaModuleName returns the name of the one module schema.yang holds.
func schemaModuleName(content []byte) (string, error) {
	ms := yang.NewModules()
	if err := ms.Parse(string(content), SchemaFile); err != nil {
		return "", fmt.Errorf("syntax error in %s: %v", SchemaFile, err)
	}
	names := map[string]bool{}
	for _, m := range ms.Modules {
		names[m.Name] = true
	}
	if len(ms.SubModules) > 0 || len(names) != 1 {
		return "", fmt.Errorf("%s must hold exactly one module statement, and no submodule", SchemaFile)
	}
	for n := range names {
		return n, nil
	}
	return "", nil
}
