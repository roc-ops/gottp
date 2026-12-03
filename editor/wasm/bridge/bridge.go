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
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing/fstest"
	"unicode/utf8"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// Files are the files of a library, or of one parser, keyed by
// slash-separated library-relative path.
type Files map[string][]byte

// FS returns an in-memory fs.FS over the files. Folders are implied by the
// paths. Every engine call checks the files first (Check): FS itself takes
// the keys as they are.
func (f Files) FS() fs.FS {
	m := make(fstest.MapFS, len(f))
	for p, data := range f {
		m[p] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
	return m
}

// Check refuses files whose keys aren't library-relative paths an fs.FS can
// hold: every key must pass fs.ValidPath (no leading slash, no empty, "."
// or ".." segment), be valid UTF-8, and hold no backslash or NUL. The
// error names the first bad key in sorted order.
func (f Files) Check() error {
	bad := make([]string, 0)
	for p := range f {
		if !utf8.ValidString(p) || !fs.ValidPath(p) || p == "." || strings.ContainsAny(p, "\\\x00") {
			bad = append(bad, p)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	sort.Strings(bad)
	return fmt.Errorf("files: %q is not a library-relative path (slash-separated, no leading slash, no empty, \".\" or \"..\" segment, no backslash or NUL, valid UTF-8)", bad[0])
}

// checked runs call when the files pass Check, and refuses them otherwise.
func checked(files Files, call func(fs.FS) *Response) *Response {
	if err := files.Check(); err != nil {
		return &Response{Error: err.Error()}
	}
	return call(files.FS())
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

// TestOptions are Test's options, as JavaScript passes them.
type TestOptions struct {
	Paths        []string `json:"paths"`
	GottpVersion string   `json:"gottp_version"`
}

// Test runs library.Test over the files: what `gottp test --format json`
// prints. A selection path that isn't a folder of the library is an error.
func Test(files Files, opts TestOptions) *Response {
	return checked(files, func(fsys fs.FS) *Response {
		res, err := library.Test(fsys, &library.TestOptions{Paths: opts.Paths, GottpVersion: opts.GottpVersion})
		if err != nil {
			return failure(err)
		}
		return result(res)
	})
}

// loadParser loads the parser folder dir from files, which need hold no
// more than that parser's files (keyed library-relative, so dir is the
// parser's library-relative path and results name it so).
func loadParser(files Files, dir string) (*parser.Parser, *Response) {
	if dir == "" {
		dir = "."
	}
	if err := files.Check(); err != nil {
		return nil, &Response{Error: err.Error()}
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

// ParseInputs runs (*parser.Parser).ParseInputs on the multi-input parser
// folder dir: gate 1 and gate 2 on a set of captures (inputs maps each
// declared input's name to its capture), as a sample set named name, and
// its one output document. expectEmptyInputs lists the inputs whose
// capture legitimately has nothing to record. It never compares.
func ParseInputs(files Files, dir, name string, inputs map[string][]byte, expectEmptyInputs []string) *Response {
	p, resp := loadParser(files, dir)
	if resp != nil {
		return resp
	}
	res, err := p.ParseInputs(name, inputs, &parser.ParseOptions{ExpectEmptyInputs: expectEmptyInputs})
	if err != nil {
		return failure(err)
	}
	return result(res)
}

// InferOptions are InferSchema's options.
type InferOptions struct {
	// Revision is the schema's revision date, YYYY-MM-DD; empty writes none.
	Revision string `json:"revision"`
}

// InferResult is InferSchema's result: the schema the schema inferrer
// derived and proved (gate 2 on every sample) and the template with its
// yang= bindings, or passed false with the inferrer's message and gate 2
// failures. It writes nothing.
type InferResult struct {
	Passed    bool             `json:"passed"`
	Module    string           `json:"module,omitempty"`
	Namespace string           `json:"namespace,omitempty"`
	Schema    string           `json:"schema,omitempty"`
	Template  string           `json:"template,omitempty"`
	Message   string           `json:"message,omitempty"`
	Failures  []parser.Failure `json:"failures"`
}

// InferSchema runs the schema inferrer ((*parser.Parser).InferSchema) on
// the parser folder dir, with the namespace base of its platform.yaml or
// library.yaml when files hold them (else library.DefaultNamespaceBase).
func InferSchema(files Files, dir string, opts InferOptions) *Response {
	p, resp := loadParser(files, dir)
	if resp != nil {
		return resp
	}
	base := library.DefaultNamespaceBase
	if b, ok := files[library.LibraryFile]; ok {
		if cfg, err := library.ParseConfig(b); err == nil {
			base = cfg.NamespaceBase()
			plat := strings.SplitN(strings.TrimPrefix(dir, "./"), "/", 2)[0]
			if pb, ok := files[plat+"/"+library.PlatformFile]; ok {
				if pc, err := library.ParsePlatformConfig(pb); err == nil && pc.Platform == p.Manifest.Platform {
					base = (&library.Platform{Config: *pc}).NamespaceBase(*cfg)
				}
			}
		}
	}
	res, err := p.InferSchema(parser.InferOptions{NamespaceBase: base, Revision: opts.Revision})
	if err != nil {
		var ie *parser.InferError
		if errors.As(err, &ie) {
			failures := ie.Failures
			if failures == nil {
				failures = []parser.Failure{}
			}
			return result(InferResult{Message: ie.Message, Failures: failures})
		}
		return failure(err)
	}
	return result(InferResult{Passed: true, Module: res.Module, Namespace: res.Namespace, Schema: string(res.Schema), Template: string(res.Template), Failures: []parser.Failure{}})
}
