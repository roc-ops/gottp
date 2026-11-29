package input

import (
	"fmt"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/pyre"
)

// Function represents an input function
// Returns: (processedData, shouldContinue, error)
// shouldContinue: false means stop processing further functions (condition failed)
type Function func(data string, args []string, kwargs map[string]interface{}) (string, bool, error)

// Registry holds all registered input functions
type Registry struct {
	functions map[string]Function
}

// NewRegistry creates a new input function registry
func NewRegistry() *Registry {
	reg := &Registry{
		functions: make(map[string]Function),
	}
	reg.registerBuiltins()
	return reg
}

// Register registers a function
func (r *Registry) Register(name string, fn Function) {
	r.functions[name] = fn
}

// Names returns the names of the registered functions, sorted.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.functions))
	for name := range r.functions {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Get retrieves a function by name
func (r *Registry) Get(name string) (Function, bool) {
	fn, ok := r.functions[name]
	return fn, ok
}

// registerBuiltins registers all built-in input functions
func (r *Registry) registerBuiltins() {
	r.Register("extract_commands", extractCommands)
	r.Register("test", test)
}

// extractCommands ports TTP's extract_commands input function
// (ttp/input/commands.py): with the hostname of the data's first prompt
// (Hostname, TTP's gethostname), it finds, for each command in turn, the
// first match of the Python regex
//
//	hostname[#>] *command *\n([\S\s]+?)(?=hostname[#>]|$)
//
// in the data, and keeps "\n" + match + "\n" of each: the prompt line and
// the command's output up to the next prompt. hostname and command are
// regex text, as TTP writes them in unescaped. Without a hostname, or when
// no command is found, the data is kept as it is. TTP runs it on the
// datum's DATATEXT, "\n" + data + "\n\n", and so does this.
func extractCommands(data string, args []string, kwargs map[string]interface{}) (string, bool, error) {
	if len(args) == 0 {
		return data, true, nil
	}
	text := "\n" + data + "\n\n"
	hostname, ok := Hostname(text)
	if !ok {
		return data, true, nil
	}
	var result strings.Builder
	for _, command := range args {
		match, err := findCommandOutput(text, hostname, command)
		if err != nil {
			return "", false, fmt.Errorf("extract_commands: %w", err)
		}
		if match != "" {
			result.WriteString("\n")
			result.WriteString(match)
			result.WriteString("\n")
		}
	}
	if result.Len() > 0 {
		return result.String(), true, nil
	}
	return data, true, nil
}

// findCommandOutput returns the first match in text of TTP's
// hostname[#>] *command *\n([\S\s]+?)(?=hostname[#>]|$), or "". Go's
// regexp has no lookahead, so the lookahead is matched instead, as
// (?:(?P<stop>hostname[#>])|(?P<end>\n?)\Z): the end of the lookahead's
// first alternative, or Python's $ (the end of text, or before a newline
// that ends it). Nothing follows the lookahead in the regex, so this finds
// the same match, which ends where the stop or end group starts. A
// command may hold a top-level | (TTP writes it in unescaped), and then an
// alternative without the lookahead ends the match where it ends.
func findCommandOutput(text, hostname, command string) (string, error) {
	re, err := pyre.Cached(hostname + `[#>] *` + command + ` *\n([\S\s]+?)(?:(?P<gottp_stop>` + hostname + `[#>])|(?P<gottp_end>\n?)\Z)`)
	if err != nil {
		return "", err
	}
	goRE := re.For(text)
	m := goRE.FindStringSubmatchIndex(text)
	if m == nil {
		return "", nil
	}
	end := m[1]
	for _, name := range []string{"gottp_stop", "gottp_end"} {
		if i := goRE.SubexpIndex(name); i >= 0 && m[2*i] >= 0 {
			end = m[2*i]
			break
		}
	}
	return text[m[0]:end], nil
}

// test is a test function that prints information about the input data
func test(data string, args []string, kwargs map[string]interface{}) (string, bool, error) {
	fmt.Printf("Running input test function, data length %d symbols\n", len(data))
	return data, true, nil
}
