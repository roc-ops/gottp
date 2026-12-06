package parser

import "strings"

// Problem is one loud loader error, tied to the file or folder it is about.
type Problem struct {
	// Path is the slash-separated path of the file or folder, relative to the
	// root of the fs.FS the loader read (library-relative for a library).
	Path string `json:"path"`
	// Message says what is wrong.
	Message string `json:"message"`
}

func (p *Problem) Error() string { return p.Path + ": " + p.Message }

// LoadError is returned when a parser or library fails to load. It lists
// every problem found, sorted by path.
type LoadError struct {
	Problems []*Problem
}

func (e *LoadError) Error() string {
	lines := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		lines[i] = p.Error()
	}
	return strings.Join(lines, "\n")
}
