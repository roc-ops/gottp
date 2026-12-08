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
	"path"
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
// the keys as they are, but for a library (arranged by command, ADR 0005)
// the editor also holds each parser's folder of its view (View), at
// "<platform>/<software_version>/<command_stem>/...": FS leaves those out,
// so the engine reads the library's own files only.
func (f Files) FS() fs.FS {
	byCommand := f.byCommand()
	m := make(fstest.MapFS, len(f))
	for p, data := range f {
		if byCommand && isViewPath(p) {
			continue
		}
		m[p] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
	return m
}

// editedFS is FS with the files of paths that are in the library's view
// and differ from what the library puts together (a sample's text as the
// editor holds it, unsaved) written back to the library's own files
// (library.Writeback), in memory: what the guard checks. It fails
// closed: an edit it can't map is an error, never a scan of the saved
// files instead.
func (f Files) editedFS(paths []string) (fs.FS, error) {
	m := f.FS().(fstest.MapFS)
	if !f.byCommand() {
		return m, nil
	}
	lib, _ := library.Load(m)
	var changed []parser.File
	for _, p := range paths {
		data, ok := f[p]
		if !ok || !isViewPath(p) {
			continue
		}
		if cur, err := fs.ReadFile(lib.View(), p); err != nil || !bytes.Equal(cur, data) {
			changed = append(changed, parser.File{Path: p, Data: data})
		}
	}
	if len(changed) == 0 {
		return m, nil
	}
	real, err := library.Writeback(m, changed, library.WritebackOptions{InMemory: true})
	if err != nil {
		return nil, fmt.Errorf("the guard can't check the unsaved edits, so it checks nothing: %w", err)
	}
	for _, w := range real {
		m[w.Path] = &fstest.MapFile{Data: w.Data, Mode: 0o644}
	}
	return m, nil
}

// rawFS is every file as it is, view paths included: what a parser folder
// is loaded from.
func (f Files) rawFS() fs.FS {
	m := make(fstest.MapFS, len(f))
	for p, data := range f {
		m[p] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
	return m
}

// byCommand reports whether the files hold a library arranged by command:
// a platform's commands/ or versions/ folder.
func (f Files) byCommand() bool {
	for p := range f {
		parts := strings.SplitN(p, "/", 3)
		if len(parts) == 3 && (parts[1] == library.CommandsDir || parts[1] == library.VersionsDir) {
			return true
		}
	}
	return false
}

// isViewPath reports whether p is in a parser folder of a library's view:
// "<platform>/<software_version>/<command_stem>/<file>", the second part
// not one of the platform's own folders.
func isViewPath(p string) bool {
	parts := strings.SplitN(p, "/", 4)
	return len(parts) == 4 && parts[1] != library.CommandsDir && parts[1] != library.VersionsDir && !strings.HasPrefix(parts[1], ".")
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
	// Modules is a module folder a person loaded into the editor for the
	// parsers bound to a standard YANG model ("<module>@<revision>.yang"
	// → bytes): read after the library's yang/ folder, never saved.
	Modules Files `json:"-"`
}

// modulesFS is a module folder the editor holds in memory, or nil.
func modulesFS(m Files) fs.FS {
	if len(m) == 0 {
		return nil
	}
	out := fstest.MapFS{}
	for p, data := range m {
		out[p] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
	return out
}

// libraryModules is the library's own yang/ folder among files (its
// standard YANG modules), as a module folder.
func libraryModules(files Files) fs.FS {
	out := fstest.MapFS{}
	for p, data := range files {
		if rest, ok := strings.CutPrefix(p, library.YANGDir+"/"); ok && !strings.Contains(rest, "/") {
			out[rest] = &fstest.MapFile{Data: data, Mode: 0o644}
		}
	}
	return out
}

// Test runs library.Test over the files: what `gottp test --format json`
// prints. A selection path that isn't a folder of the library is an error.
func Test(files Files, opts TestOptions) *Response {
	return checked(files, func(fsys fs.FS) *Response {
		res, err := library.Test(fsys, &library.TestOptions{Paths: opts.Paths, GottpVersion: opts.GottpVersion, YANGDirs: nonNil(modulesFS(opts.Modules))})
		if err != nil {
			return failure(err)
		}
		return result(res)
	})
}

// loadParser loads the parser folder dir from files, which need hold no
// more than that parser's files (keyed library-relative, so dir is the
// parser's library-relative path and results name it so).
//
// A parser bound to a standard YANG model reads its pinned modules from
// the library's yang/ folder among files, then from modules, a folder a
// person loaded into the editor (never saved).
func loadParser(files Files, dir string, modules ...Files) (*parser.Parser, *Response) {
	if dir == "" {
		dir = "."
	}
	if err := files.Check(); err != nil {
		return nil, &Response{Error: err.Error()}
	}
	fsys := files.rawFS()
	if _, ok := files[path.Join(dir, parser.ManifestFile)]; !ok && files.byCommand() {
		// A library's own files only: the parser as put together in
		// its view. (The editor passes the parser's folder of the view,
		// with its edits.)
		lib, _ := library.Load(files.FS())
		fsys = lib.View()
	}
	p, err := parser.Load(fsys, dir)
	if err != nil {
		return nil, failure(err)
	}
	p.StandardModules = []fs.FS{libraryModules(files)}
	for _, m := range modules {
		if d := modulesFS(m); d != nil {
			p.StandardModules = append(p.StandardModules, d)
		}
	}
	return p, nil
}

// Check runs (*parser.Parser).Check on the parser folder dir: gate 1,
// gate 2 when it has a schema, and the exact compare of every sample.
func Check(files Files, dir string, modules ...Files) *Response {
	p, resp := loadParser(files, dir, modules...)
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
func Parse(files Files, dir, name string, text []byte, expectEmpty bool, modules ...Files) *Response {
	p, resp := loadParser(files, dir, modules...)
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
func ParseInputs(files Files, dir, name string, inputs map[string][]byte, expectEmptyInputs []string, modules ...Files) *Response {
	p, resp := loadParser(files, dir, modules...)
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

// KindView is the kind of View's result.
const KindView = "view"

// View returns the parser folders of the library's view (library.View):
// for each software version and command its version list names, the
// parser put together in memory, at "<platform>/<software_version>/
// <command_stem>/" (manifest.yaml, template.ttp, schema.yang, samples/,
// expected/, evidence/, guard.yaml). The editor shows and edits a parser
// through them; Writeback maps its edits back to the library's own files.
func View(files Files) (Written, *Response) {
	if err := files.Check(); err != nil {
		return nil, &Response{Error: err.Error()}
	}
	lib, _ := library.Load(files.FS())
	view := lib.View()
	var out Written
	err := fs.WalkDir(view, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isViewPath(p) {
			return err
		}
		data, err := fs.ReadFile(view, p)
		out = append(out, parser.File{Path: p, Data: data})
		return err
	})
	if err != nil {
		return nil, failure(err)
	}
	if out == nil {
		out = Written{}
	}
	return written(out), result(struct {
		Kind string `json:"kind"`
	}{KindView})
}

// KindWriteback is the kind of Writeback's result.
const KindWriteback = "writeback"

// Kinds of a refused Writeback's Result: the engine's refusal, typed, so
// the editor can show it as it is and offer the engine's own option.
const (
	// KindSharedChange is the shared-change rule's refusal
	// (*library.SharedChangeError): answered by a new number
	// (WritebackOptions.NewNumber).
	KindSharedChange = "shared-change"
	// KindCommandWide is a change to what every software version of a
	// command shares (*library.CommandWideError): answered only by a
	// person's command-wide confirmation (WritebackOptions.CommandWide).
	KindCommandWide = "command-wide"
)

// WritebackOptions are Writeback's options: the engine's own answers to
// its refusals (library.WritebackOptions). The editor sets them only from
// the person's choice in its own dialog, never by itself.
type WritebackOptions struct {
	// CommandWide confirms a change to what every software version of a
	// command shares (a weakened sensitive tag, an acceptance of a shared
	// file) for these parsers only: the versions a CommandWideRefusal
	// named, as the person confirmed them. A write reaching any other is
	// refused again.
	CommandWide []string `json:"command_wide"`
	// NewNumber saves a change to a shared template or draft revision as
	// a new number for the software versions written, leaving it as it is
	// for every other version.
	NewNumber bool `json:"new_number"`
	// Modules is a module folder a person loaded into the editor for the
	// parsers bound to a standard YANG model (TestOptions.Modules): read,
	// never saved. Set by the WebAssembly glue, not the options JSON.
	Modules Files `json:"-"`
}

// SharedChangeRefusal is a refused Writeback's Result for the shared-change
// rule: the shared files, and each software version the change would reach
// with why it may not (library.SharedChangeError).
type SharedChangeRefusal struct {
	Changed  []string                `json:"changed"`
	Failing  []library.SharedFailure `json:"failing"`
	Kind     string                  `json:"kind"`
	Warnings []string                `json:"warnings"`
}

// CommandWideRefusal is a refused Writeback's Result for a change to what
// every software version of a command shares (library.CommandWideError).
type CommandWideRefusal struct {
	// Command is the command folder.
	Command string `json:"command"`
	Kind    string `json:"kind"`
	// Versions are the other software versions' parsers it would reach.
	Versions []string `json:"versions"`
}

// Writeback maps files written to parser folders of the library's view
// (an edited template, sample or manifest) to the library's own files
// (library.Writeback), reading the library from files. A file at a path
// of the library's own layout is returned as it is. A refusal the engine
// answers with an option (the shared-change rule, a command-wide change)
// comes back as an error with a typed Result (SharedChangeRefusal,
// CommandWideRefusal); opts carries the person's answer.
func Writeback(files, changes Files, opts WritebackOptions, reads ...string) (Written, *Response) {
	if err := files.Check(); err != nil {
		return nil, &Response{Error: err.Error()}
	}
	if err := changes.Check(); err != nil {
		return nil, &Response{Error: err.Error()}
	}
	var in []parser.File
	for _, p := range sortedPaths(changes) {
		in = append(in, parser.File{Path: p, Data: changes[p]})
	}
	// A library that doesn't load is never written: what a change does
	// to the software versions that share a file can't be checked.
	lib, err := library.Load(files.FS())
	if err != nil {
		return nil, failure(err)
	}
	real, err := library.Writeback(files.FS(), in, library.WritebackOptions{CommandWide: opts.CommandWide, NewNumber: opts.NewNumber, YANGDirs: nonNil(modulesFS(opts.Modules))})
	if err != nil {
		return nil, refusal(err)
	}
	// Reads are the files a change was made from: the library's own.
	out := []string{}
	seen := map[string]bool{}
	for _, r := range reads {
		if p := lib.RealPath(r); !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return written(real), result(struct {
		Kind  string   `json:"kind"`
		Reads []string `json:"reads"`
	}{KindWriteback, out})
}

// refusal is failure(err), with a typed Result when err is a refusal the
// engine answers with an option.
func refusal(err error) *Response {
	r := failure(err)
	var se *library.SharedChangeError
	var cw *library.CommandWideError
	switch {
	case errors.As(err, &se):
		v := SharedChangeRefusal{Changed: se.Changed, Failing: se.Failing, Kind: KindSharedChange, Warnings: se.Warnings}
		if v.Warnings == nil {
			v.Warnings = []string{}
		}
		if b, err := Marshal(v); err == nil {
			r.Result = b
		}
	case errors.As(err, &cw):
		if b, err := Marshal(CommandWideRefusal{Command: cw.Command, Kind: KindCommandWide, Versions: cw.Versions}); err == nil {
			r.Result = b
		}
	}
	return r
}

func sortedPaths(f Files) []string {
	out := make([]string, 0, len(f))
	for p := range f {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// nonNil is the module folders of d: none when it is nil.
func nonNil(d fs.FS) []fs.FS {
	if d == nil {
		return nil
	}
	return []fs.FS{d}
}
