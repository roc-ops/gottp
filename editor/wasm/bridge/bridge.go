// Package bridge holds the editor's engine calls: the stateless functions
// the WebAssembly module exports for a parser library. Each call takes the
// files the editor passes in (library-relative path → bytes), reads them
// through an in-memory fs.FS and calls the engine (packages parser and
// library). Nothing is kept between calls, and the bridge makes no pass or
// fail decision of its own: every result is the engine's, in the engine's
// published result format.
//
// The package has no syscall/js, so its tests run on the host; the
// WebAssembly main package only converts JavaScript values to and from the
// arguments and Response here.
package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// Files are the files of a library, or of one parser, keyed by
// slash-separated library-relative path.
type Files map[string][]byte

// FS returns an in-memory fs.FS over the files. Folders are implied by the
// paths.
func (f Files) FS() fs.FS {
	m := make(fstest.MapFS, len(f))
	for p, data := range f {
		m[p] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
	return m
}

// Response is what every engine call returns to JavaScript, as JSON.
// Result is the engine's own JSON for the call (Marshal of its result
// value). Error says why a call couldn't run; Problems are a library's or
// parser's load problems, sorted by path, as the engine's LoadError lists
// them. A load with problems may still have a Result (Load returns the
// parsers that loaded cleanly).
type Response struct {
	Result   json.RawMessage  `json:"result,omitempty"`
	Error    string           `json:"error,omitempty"`
	Problems []parser.Problem `json:"problems,omitempty"`
}

// JSON returns the response as JSON.
func (r *Response) JSON() string {
	b, err := Marshal(r)
	if err != nil {
		// Marshal of a Response can only fail on a Result that isn't JSON,
		// which Marshal itself produced.
		return `{"error":` + quote(err.Error()) + `}`
	}
	return string(b)
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Marshal writes v as the engine's JSON: encoding/json with nothing
// HTML-escaped (output text is written as it is, as the gottp command
// writes it), compact, with no trailing newline.
func Marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// result builds a Response holding v.
func result(v any) *Response {
	b, err := Marshal(v)
	if err != nil {
		return &Response{Error: err.Error()}
	}
	return &Response{Result: b}
}

// failure builds a Response for an error, listing a LoadError's problems.
func failure(err error) *Response {
	r := &Response{Error: err.Error()}
	var le *parser.LoadError
	if errors.As(err, &le) {
		r.Problems = problems(le)
	}
	return r
}

func problems(le *parser.LoadError) []parser.Problem {
	out := make([]parser.Problem, len(le.Problems))
	for i, p := range le.Problems {
		out[i] = *p
	}
	return out
}

// Digest returns library.Digest of the files, as a JSON string.
func Digest(files Files) *Response {
	d, err := library.Digest(files.FS())
	if err != nil {
		return failure(err)
	}
	return result(d)
}

// Info returns library.ReadInfo of the files: what `gottp info --format
// json` prints. A broken library gives no result and its load problems.
func Info(files Files) *Response {
	info, err := library.ReadInfo(files.FS())
	if err != nil {
		return failure(err)
	}
	return result(info)
}

// TestOptions are Test's options, as JavaScript passes them.
type TestOptions struct {
	Paths        []string `json:"paths"`
	GottpVersion string   `json:"gottp_version"`
}

// Test runs library.Test over the files: what `gottp test --format json`
// prints. A selection path that isn't a folder of the library is an error.
func Test(files Files, opts TestOptions) *Response {
	res, err := library.Test(files.FS(), &library.TestOptions{Paths: opts.Paths, GottpVersion: opts.GottpVersion})
	if err != nil {
		return failure(err)
	}
	return result(res)
}

// loadParser loads the parser folder dir from files, which need hold no
// more than that parser's files (keyed library-relative, so dir is the
// parser's library-relative path and results name it so).
func loadParser(files Files, dir string) (*parser.Parser, *Response) {
	if dir == "" {
		dir = "."
	}
	p, err := parser.Load(files.FS(), dir)
	if err != nil {
		return nil, failure(err)
	}
	return p, nil
}

// Check runs (*parser.Parser).Check on the parser folder dir: gate 1,
// gate 2 when it has a schema, and the exact compare of every sample.
func Check(files Files, dir string) *Response {
	p, resp := loadParser(files, dir)
	if resp != nil {
		return resp
	}
	res, err := p.Check()
	if err != nil {
		return failure(err)
	}
	return result(res)
}

// Parse runs (*parser.Parser).Parse on the parser folder dir: gate 1 and
// gate 2 on text, as a sample named name, and its output. It never
// compares.
func Parse(files Files, dir, name string, text []byte, expectEmpty bool) *Response {
	p, resp := loadParser(files, dir)
	if resp != nil {
		return resp
	}
	res, err := p.Parse(name, text, &parser.ParseOptions{ExpectEmpty: expectEmpty})
	if err != nil {
		return failure(err)
	}
	return result(res)
}
