package macro

import (
	"regexp"
	"strings"
)

// IsPythonLanguage reports whether a <macro> block's language attribute
// names Python ("python" or "py", in any case), which gottp doesn't run
// (#104, ErrPythonMacro).
func IsPythonLanguage(language string) bool {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "python", "py":
		return true
	}
	return false
}

// pythonDef matches a def statement, capturing its indentation and name.
var pythonDef = regexp.MustCompile(`^([ \t]*)def[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]*\(`)

// PythonDefNames returns the names of the functions a Python macro block
// defines at its top level: each def at the block's least indentation (a
// block written indented inside its tag is read as Python TTP dedents it).
// It doesn't run or parse the block, so a name bound another way (f =
// lambda: ..., exec) isn't found; a def inside a function or class is
// indented further and isn't either.
func PythonDefNames(source string) []string {
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	indent := -1
	for _, l := range lines {
		t := strings.TrimLeft(l, " \t")
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if n := len(l) - len(t); indent < 0 || n < indent {
			indent = n
		}
	}
	var names []string
	for _, l := range lines {
		if m := pythonDef.FindStringSubmatch(l); m != nil && len(m[1]) == indent {
			names = append(names, m[2])
		}
	}
	return names
}
