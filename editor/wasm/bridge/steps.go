package bridge

// The person steps, the sample guard and the ways out of the editor: approve,
// guard, guard accept, anonymize, zip export, failure-report export, new
// library, and the Generate panel's save. Each is one engine call (or, for
// an anonymized failure-report export, engine calls in a row) over the
// files the editor passes in; the result is the engine's own JSON, and the
// files the step writes come back apart for the editor to write through
// its store. Nothing here decides pass or fail.

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// DevelVersion is the version of a build that has none of its own.
const DevelVersion = "(devel)"

// Version is the gottp version this editor build stamps approvals with. A
// release build of the editor sets it with
// -ldflags "-X github.com/roc-ops/gottp/editor/wasm/bridge.Version=v1.2.3"
// (make -C editor wasm GOTTP_VERSION=v1.2.3). A development build has
// none, so, as the gottp command does, it refuses to approve: a stamp must
// name a real engine. It still shows the diff.
var Version = DevelVersion

// DevelHint says how to build an editor whose approvals carry a version.
const DevelHint = "this is a development build of the editor's engine, with no version to stamp approvals with; the diff is shown, but approving needs an editor built with a version: make -C editor wasm GOTTP_VERSION=<version> (see CONTRIBUTING.md), or the gottp command"

// Written are the files a step returns for the editor to write, in path
// order.
type Written []parser.File

func written(files []parser.File) Written {
	out := append(Written{}, files...)
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// identity is the library's id and digest, as the gottp command reads them
// for its results (the id from library.yaml, empty when it doesn't parse).
func identity(fsys fs.FS) (string, string) {
	var id string
	if data, err := fs.ReadFile(fsys, library.LibraryFile); err == nil {
		if c, err := library.ParseConfig(data); err == nil {
			id = c.ID
		}
	}
	d, _ := library.Digest(fsys)
	return id, d
}

// timeOr parses an RFC 3339 time, or returns now (UTC, to the second) when
// s is empty.
func timeOr(s string) (time.Time, error) {
	if s == "" {
		return time.Now().UTC().Truncate(time.Second), nil
	}
	return time.Parse(time.RFC3339, s)
}

// key decodes an anonymizer key given as its hex digits (a key file's
// contents, as guard.EncodeKey writes them).
func key(s string) ([]byte, error) {
	k, err := guard.DecodeKey([]byte(s))
	if err != nil {
		return nil, fmt.Errorf("anonymizer key: %w", err)
	}
	return k, nil
}

// ---- Approve ---------------------------------------------------------------

// ApproveOptions are Approve's options.
type ApproveOptions struct {
	// ID names the parser, or one sample (<parser>/samples/<name>).
	ID string `json:"id"`
	// Accepted is when the person approved (RFC 3339); empty is now. The
	// editor passes the same time to the dry run that shows the diff and
	// to the approval, so they return the same files.
	Accepted string `json:"accepted"`
	// DryRun returns the diff and no file.
	DryRun bool `json:"dry_run"`
	// Modules is a module folder a person loaded into the editor for the
	// parsers bound to a standard YANG model (TestOptions.Modules): read,
	// never saved. Set by the WebAssembly glue, not the options JSON.
	Modules Files `json:"-"`
}

// Approve runs library.Approve, what `gottp approve --format json` prints:
// the gates and, when they pass, the diff against the current approved
// outputs. The files to write (approved outputs and the stamped manifest)
// come back apart, unless DryRun. A development build (Version
// DevelVersion) refuses anything but a dry run.
func Approve(files Files, opts ApproveOptions) (Written, *Response) {
	if err := files.Check(); err != nil {
		return nil, &Response{Error: err.Error()}
	}
	if Version == DevelVersion && !opts.DryRun {
		return nil, &Response{Error: DevelHint}
	}
	id, err := library.ParseID(strings.TrimPrefix(strings.TrimRight(opts.ID, "/"), "./"))
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	at, err := timeOr(opts.Accepted)
	if err != nil {
		return nil, &Response{Error: fmt.Sprintf("accepted: %v", err)}
	}
	res, err := library.Approve(files.FS(), id, library.ApproveOptions{GottpVersion: Version, Accepted: at, YANGDirs: nonNil(modulesFS(opts.Modules))})
	if err != nil {
		return nil, failure(err)
	}
	if opts.DryRun || !res.Passed {
		return nil, result(res)
	}
	return written(res.Files), result(res)
}

// ---- Guard -----------------------------------------------------------------

// GuardOptions are Guard's options.
type GuardOptions struct {
	// Paths selects files or folders, library-relative; empty scans the
	// whole library.
	Paths []string `json:"paths"`
}

// Guard runs the sample guard (guard.Scan) over the files: what `gottp
// guard --format json` prints. The editor shows its findings as passive
// marks while editing; it blocks nothing.
func Guard(files Files, opts GuardOptions) *Response {
	return checked(files, func(fs.FS) *Response {
		// The selected files as the editor holds them, edits and all.
		fsys, err := files.editedFS(opts.Paths)
		if err != nil {
			return failure(err)
		}
		res, err := library.GuardScan(fsys, &guard.Options{Paths: opts.Paths})
		if res != nil {
			// A finding in a file the caller named by its path in the
			// library's view is reported under that path.
			lib, _ := library.Load(fsys)
			given := map[string]string{}
			for _, p := range opts.Paths {
				if r := lib.RealPath(p); r != p {
					given[r] = p
				}
			}
			for i, f := range res.Findings {
				if p, ok := given[f.File]; ok {
					res.Findings[i].File = p
				}
			}
		}
		if err != nil {
			return failure(err)
		}
		res.SetLibrary(identity(fsys))
		return result(res)
	})
}

// AcceptOptions are GuardAccept's options: the fields of `gottp guard
// accept`.
type AcceptOptions struct {
	File   string `json:"file"`
	Value  string `json:"value"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
	By     string `json:"by"`
	// At is when (RFC 3339); empty is now.
	At    string `json:"at"`
	Scope string `json:"scope"`
}

// AcceptResult names the file a guard accept writes, as `gottp guard
// accept --format json` lists it.
type AcceptResult struct {
	Files []string `json:"files"`
}

// GuardAccept runs guard.Accept, what `gottp guard accept` writes: the new
// guard.yaml holding the acceptance, returned for the editor to write. Who
// accepts is required: a person, never a default.
func GuardAccept(files Files, opts AcceptOptions) (Written, *Response) {
	if err := files.Check(); err != nil {
		return nil, &Response{Error: err.Error()}
	}
	if strings.TrimSpace(opts.By) == "" {
		return nil, &Response{Error: "who is accepting? a person's name is required"}
	}
	if opts.At == "" {
		opts.At = time.Now().UTC().Format(time.RFC3339)
	}
	f, err := library.GuardAccept(files.FS(), guard.AcceptRequest{
		File: opts.File, Value: opts.Value, Kind: opts.Kind, Reason: opts.Reason, By: opts.By, At: opts.At, Scope: opts.Scope,
	})
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	return Written{f}, result(AcceptResult{Files: []string{f.Path}})
}

// ---- Anonymize ---------------------------------------------------------------

// AnonymizeOptions are Anonymize's options.
type AnonymizeOptions struct {
	Paths []string `json:"paths"`
	// Key is the library's anonymizer key, as its hex digits. Required.
	Key string `json:"key"`
	By  string `json:"by"`
	// At is when (RFC 3339); empty is now.
	At string `json:"at"`
}

// Secrets are what an anonymization hands back to keep on the person's
// machine, never in the library or a zip: the original files it replaced
// and the reverse mapping. The editor keeps them in the browser's key
// store, by library id.
type Secrets struct {
	Originals Written
	Mapping   []guard.Replacement
}

// marshalMapping encodes a reverse mapping (Marshal; a test replaces it).
var marshalMapping = func(m []guard.Replacement) ([]byte, error) { return Marshal(m) }

// MappingJSON is the reverse mapping as JSON, for the editor's key store.
// It fails loudly: a mapping that can't be encoded is an error, never an
// empty one, since the editor would then keep a run with no way back to
// the real values.
func (s *Secrets) MappingJSON() (string, error) {
	m := s.Mapping
	if m == nil {
		m = []guard.Replacement{}
	}
	b, err := marshalMapping(m)
	if err != nil {
		return "", fmt.Errorf("the anonymization's reverse mapping can't be encoded, so nothing is returned or written: %w", err)
	}
	return string(b), nil
}

// Anonymize runs guard.Anonymize, what `gottp anonymize --in-place
// --format json` prints: the anonymized files (self-checked) come back to
// write, and the originals and the reverse mapping apart. A refusal
// returns the result, with no file and no secret.
func Anonymize(files Files, opts AnonymizeOptions) (Written, *Secrets, *Response) {
	if err := files.Check(); err != nil {
		return nil, nil, &Response{Error: err.Error()}
	}
	k, err := key(opts.Key)
	if err != nil {
		return nil, nil, &Response{Error: err.Error()}
	}
	if strings.TrimSpace(opts.By) == "" {
		return nil, nil, &Response{Error: "who is anonymizing? a person's name is required"}
	}
	at, err := timeOr(opts.At)
	if err != nil {
		return nil, nil, &Response{Error: fmt.Sprintf("at: %v", err)}
	}
	fsys := files.FS()
	// The anonymizer reads each parser as a parser folder of the guard
	// view; its files are mapped back to the library's own.
	lib, _ := library.Load(fsys)
	res, err := guard.Anonymize(lib.GuardView(), &guard.AnonymizeOptions{Key: k, Paths: opts.Paths, By: opts.By, At: at.Format(time.RFC3339), CheckOtherFiles: true})
	if err != nil {
		return nil, nil, failure(err)
	}
	if err := lib.RealAnonymize(fsys, res); err != nil {
		return nil, nil, failure(err)
	}
	res.SetLibrary(identity(fsys))
	if res.Refused {
		return nil, nil, result(res)
	}
	return written(res.Files), &Secrets{Originals: written(res.Originals), Mapping: res.Mapping}, result(res)
}

// ---- Zip export ----------------------------------------------------------------

// ZipExportOptions are ZipExport's options.
type ZipExportOptions struct {
	// Key is the library's anonymizer key (hex), or empty. With a key, a
	// block is answered with a self-checked anonymized copy, as `gottp zip
	// export --anonymize` does.
	Key string `json:"key"`
	By  string `json:"by"`
	At  string `json:"at"`
}

// ZipExport runs library.ExportZip, what `gottp zip export --format json`
// prints: the zip (only when the sample guard passes it) comes back apart,
// with the reverse mapping of an anonymized copy. A guard block is not an
// error: the result says passed false and carries the guard's findings,
// for the editor's block dialog.
func ZipExport(files Files, opts ZipExportOptions) ([]byte, *Secrets, *Response) {
	if err := files.Check(); err != nil {
		return nil, nil, &Response{Error: err.Error()}
	}
	zo := &library.ZipOptions{}
	if opts.Key != "" {
		k, err := key(opts.Key)
		if err != nil {
			return nil, nil, &Response{Error: err.Error()}
		}
		if strings.TrimSpace(opts.By) == "" {
			return nil, nil, &Response{Error: "who is anonymizing? a person's name is required"}
		}
		at, err := timeOr(opts.At)
		if err != nil {
			return nil, nil, &Response{Error: fmt.Sprintf("at: %v", err)}
		}
		zo.Key, zo.By, zo.At = k, opts.By, at.Format(time.RFC3339)
	}
	res, err := library.ExportZip(files.FS(), zo)
	if _, blocked := guard.IsBlocked(err); err != nil && !blocked {
		return nil, nil, failure(err)
	}
	var sec *Secrets
	if res.Anonymized && res.Anonymize != nil {
		sec = &Secrets{Mapping: res.Anonymize.Mapping}
	}
	if !res.Passed {
		return nil, nil, result(res)
	}
	return res.Zip, sec, result(res)
}

// ---- Failure-report export -------------------------------------------------------

// KindReportExport is the kind of a ReportExportResult.
const KindReportExport = "failure-report-export"

// ReportsFile is the name the exported failure reports are scanned under
// and offered as.
const ReportsFile = "failure-reports.json"

// ReportExportOptions are ExportReports' options.
type ReportExportOptions struct {
	// Paths selects the parsers whose failure reports are exported, as
	// `gottp test` selects them; empty is the whole library.
	Paths []string `json:"paths"`
	// Key, By and At, as for ZipExport: with a key, a block is answered by
	// exporting the reports of a self-checked anonymized copy.
	Key string `json:"key"`
	By  string `json:"by"`
	At  string `json:"at"`
}

// ReportExportResult is the outcome of ExportReports. Its parts are the
// engine's own results.
type ReportExportResult struct {
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	LibraryID     string `json:"library_id"`
	LibraryDigest string `json:"library_digest"`
	// Passed is true when the guard passed the reports: then, and only
	// then, there is a file.
	Passed bool `json:"passed"`
	// Anonymized is true when the reports are of an anonymized copy.
	Anonymized bool `json:"anonymized"`
	// Reports is how many failure reports the file holds.
	Reports int `json:"reports"`
	// FileName is the file's name.
	FileName string `json:"file_name,omitempty"`
	// Guard is the guard's result over the reports: the block, or (when
	// it passed) nil.
	Guard *guard.Result `json:"guard,omitempty"`
	// Sources names, for each of Guard's findings in order, the library
	// file its value comes from, found through the finding's JSON Pointer
	// into the reports: the report's sample for its input or output, its
	// approved output, template or schema, or a context sample. A finding
	// in failure-reports.json can't be accepted there (the file isn't in
	// the library); accepting it in its source file, that file's parser or
	// the library lifts it, as the guard accepts a report's findings.
	Sources []string `json:"sources,omitempty"`
	// Anonymize is the anonymization of the copy, when a key was given and
	// the guard blocked.
	Anonymize *guard.AnonymizeResult `json:"anonymize,omitempty"`
}

// ExportReports exports the failure reports of a test run (library.Test
// over the selection) through the sample guard
// (guard.ExportFailureReports), as `gottp test --reports` does. With a key
// and a block, it anonymizes a copy (guard.Anonymize, self-checked; the
// library itself is unchanged), runs the tests over the copy, and exports
// those reports through the guard again; a refusal, or a block that stays,
// gives no file.
func ExportReports(files Files, opts ReportExportOptions) ([]byte, *Secrets, *Response) {
	if err := files.Check(); err != nil {
		return nil, nil, &Response{Error: err.Error()}
	}
	fsys := files.FS()
	id, digest := identity(fsys)
	out := &ReportExportResult{Kind: KindReportExport, FormatVersion: parser.ResultFormatVersion, LibraryID: id, LibraryDigest: digest}
	data, reports, blocked, err := reportsOf(fsys, opts.Paths)
	if err != nil {
		return nil, nil, failure(err)
	}
	if blocked == nil {
		out.Passed, out.Reports, out.FileName = true, len(reports), ReportsFile
		return data, nil, result(out)
	}
	blocked.SetLibrary(id, digest)
	out.Guard, out.Sources = blocked, sources(fsys, blocked, reports)
	if opts.Key == "" {
		return nil, nil, result(out)
	}
	k, err := key(opts.Key)
	if err != nil {
		return nil, nil, &Response{Error: err.Error()}
	}
	if strings.TrimSpace(opts.By) == "" {
		return nil, nil, &Response{Error: "who is anonymizing? a person's name is required"}
	}
	at, err := timeOr(opts.At)
	if err != nil {
		return nil, nil, &Response{Error: fmt.Sprintf("at: %v", err)}
	}
	lib, _ := library.Load(fsys)
	an, err := guard.Anonymize(lib.GuardView(), &guard.AnonymizeOptions{Key: k, By: opts.By, At: at.Format(time.RFC3339)})
	if err != nil {
		return nil, nil, failure(err)
	}
	if err := lib.RealAnonymize(fsys, an); err != nil {
		return nil, nil, failure(err)
	}
	an.SetLibrary(id, digest)
	out.Anonymize = an
	if an.Refused {
		return nil, nil, result(out)
	}
	copyFS := guard.OverlayFS(fsys, an.Files)
	data, reports, blocked, err = reportsOf(copyFS, opts.Paths)
	if err != nil {
		return nil, nil, failure(err)
	}
	if blocked != nil {
		blocked.SetLibrary(identity(copyFS))
		out.Guard, out.Sources = blocked, sources(copyFS, blocked, reports)
		return nil, nil, result(out)
	}
	out.Guard, out.Sources = nil, nil
	out.Passed, out.Anonymized, out.Reports, out.FileName = true, true, len(reports), ReportsFile
	return data, &Secrets{Mapping: an.Mapping}, result(out)
}

// reportsOf runs the tests and exports their failure reports through the
// guard: the file's bytes, or the guard's block; and the reports.
func reportsOf(fsys fs.FS, paths []string) ([]byte, []parser.FailureReport, *guard.Result, error) {
	res, err := library.Test(fsys, &library.TestOptions{Paths: paths})
	if err != nil {
		return nil, nil, nil, err
	}
	var reports []parser.FailureReport
	for i := range res.Parsers {
		reports = append(reports, res.Parsers[i].Reports...)
	}
	lib, _ := library.Load(fsys)
	f, _, err := guard.ExportFailureReports(lib.GuardView(), ReportsFile, reports)
	if blocked, ok := guard.IsBlocked(err); ok {
		lib.RealGuard(blocked)
		return nil, reports, blocked, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	return f.Data, reports, nil, nil
}

// sources maps each finding of a blocked report export to the library file
// its value comes from, through its JSON Pointer (/<report>/<field>/…):
// input and output to the report's sample, approved_output to its approved
// output, template and schema to the parser's, a context sample's input to
// that sample, and anything else (a failure's message) to the report's
// sample, or its template when it has none. A finding outside every
// report (none, as the file is just the reports) maps to the file itself.
func sources(fsys fs.FS, res *guard.Result, reports []parser.FailureReport) []string {
	out := sourcesOf(res, reports)
	// The paths are a parser's files of the library's view: the library's
	// own files.
	lib, _ := library.Load(fsys)
	for i := range out {
		out[i] = lib.RealPath(out[i])
	}
	return out
}

func sourcesOf(res *guard.Result, reports []parser.FailureReport) []string {
	out := make([]string, len(res.Findings))
	for i, f := range res.Findings {
		out[i] = f.File
		parts := strings.Split(strings.TrimPrefix(f.Pointer, "/"), "/")
		n, err := strconv.Atoi(parts[0])
		if f.File != ReportsFile || err != nil || n < 0 || n >= len(reports) {
			continue
		}
		r := reports[n]
		dir := path.Clean(r.Parser.Path)
		sample := path.Join(dir, "samples", r.Sample+".txt")
		if r.Sample == "" {
			sample = path.Join(dir, parser.TemplateFile)
		}
		field := ""
		if len(parts) > 1 {
			field = parts[1]
		}
		switch field {
		case "approved_output":
			if r.Sample != "" {
				out[i] = path.Join(dir, "expected", r.Sample+".json")
			} else {
				out[i] = sample
			}
		case "template":
			out[i] = path.Join(dir, parser.TemplateFile)
		case "schema":
			out[i] = path.Join(dir, parser.SchemaFile)
		case "context_samples":
			out[i] = sample
			if len(parts) > 2 {
				if k, err := strconv.Atoi(parts[2]); err == nil && k >= 0 && k < len(r.ContextSamples) {
					out[i] = path.Join(dir, "samples", r.ContextSamples[k].Name+".txt")
				}
			}
		default:
			out[i] = sample
		}
	}
	return out
}

// ---- Keys --------------------------------------------------------------------

// KeyResult is a key, as its hex digits: the contents of a key file
// without the newline.
type KeyResult struct {
	Key string `json:"key"`
}

// NewKey returns a fresh anonymizer key (guard.NewKey).
func NewKey() *Response {
	k, err := guard.NewKey()
	if err != nil {
		return &Response{Error: err.Error()}
	}
	return result(KeyResult{Key: hex.EncodeToString(k)})
}

// ReadKey reads a key file's contents (guard.DecodeKey) and returns the key
// as its hex digits, or why it isn't a key.
func ReadKey(data []byte) *Response {
	k, err := guard.DecodeKey(data)
	if err != nil {
		return &Response{Error: "not an anonymizer key file: " + err.Error()}
	}
	return result(KeyResult{Key: hex.EncodeToString(k)})
}

// KeyFile is a key's file contents, as `gottp anonymize key export`
// writes them (guard.EncodeKey).
func KeyFile(hexKey string) ([]byte, *Response) {
	k, err := key(hexKey)
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	b, err := guard.EncodeKey(k)
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	return b, &Response{Result: []byte("{}")}
}

// ---- New library ---------------------------------------------------------------

// InitOptions are Init's options.
type InitOptions struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// InitResult names a new library and its files.
type InitResult struct {
	Files []string `json:"files"`
	ID    string   `json:"id"`
	Name  string   `json:"name"`
}

// Init returns a new library's files (library.Init with a fresh
// library.NewID), as `gottp init` writes them: library.yaml.
func Init(opts InitOptions) (Written, *Response) {
	if strings.TrimSpace(opts.Name) == "" {
		return nil, &Response{Error: "a new library needs a name"}
	}
	id, err := library.NewID()
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	lf, err := library.Init(library.InitOptions{Name: opts.Name, Description: opts.Description, ID: id})
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	out := InitResult{ID: id, Name: opts.Name}
	for _, f := range lf {
		out.Files = append(out.Files, f.Path)
	}
	return written(lf), result(out)
}

// ---- Generate panel save --------------------------------------------------------

// GeneratedOptions are SaveGenerated's options, as the Generate panel
// gives them.
type GeneratedOptions struct {
	Platform        string                      `json:"platform"`
	SoftwareVersion string                      `json:"software_version"`
	Command         string                      `json:"command"`
	Template        string                      `json:"template"`
	Schema          *string                     `json:"schema"`
	Provenance      library.GeneratedProvenance `json:"provenance"`
	// Samples are the samples used: name, text and expect_empty.
	Samples []GeneratedSampleOption `json:"samples"`
	// Created is when the template was made (RFC 3339); empty is now.
	Created string `json:"created"`
}

// GeneratedSampleOption is one sample the generation used.
type GeneratedSampleOption struct {
	Name        string `json:"name"`
	Text        string `json:"text"`
	ExpectEmpty bool   `json:"expect_empty"`
}

// SaveGenerated runs library.SaveGenerated: the derived parser folder,
// whether it replaces a parser (and the provenance it records as
// previous), and the files to write: template, schema, manifest and the
// samples used, never an approved output.
func SaveGenerated(files Files, opts GeneratedOptions) (Written, *Response) {
	if err := files.Check(); err != nil {
		return nil, &Response{Error: err.Error()}
	}
	created := opts.Created
	if created == "" {
		created = time.Now().UTC().Format(time.RFC3339)
	}
	req := &library.GeneratedParser{
		Platform: opts.Platform, SoftwareVersion: opts.SoftwareVersion, Command: opts.Command,
		Template: opts.Template, Schema: opts.Schema, Provenance: opts.Provenance, Created: created,
	}
	for _, s := range opts.Samples {
		req.Samples = append(req.Samples, library.GeneratedSample{Name: s.Name, Text: []byte(s.Text), ExpectEmpty: s.ExpectEmpty})
	}
	res, err := library.SaveGenerated(files.FS(), req)
	if err != nil {
		var le *parser.LoadError
		if errors.As(err, &le) {
			return nil, failure(err)
		}
		return nil, &Response{Error: err.Error()}
	}
	return written(res.Files), result(res)
}

// ---- Add sample and new parser ---------------------------------------------------

// AddSampleOptions are AddSample's options: the fields of `gottp sample
// add`, with the sample and the evidence as text (the editor reads a file
// as UTF-8 before it calls).
type AddSampleOptions struct {
	// Parser is the parser folder, library-relative.
	Parser string `json:"parser"`
	// Name is the sample's name: samples/<Name>.txt.
	Name string `json:"name"`
	Text string `json:"text"`
	// SoftwareVersion is the sample's software version; empty (or
	// "unknown") is unknown.
	SoftwareVersion string `json:"software_version"`
	// VersionSource says how SoftwareVersion is known: "evidence" (with
	// Evidence) or "asserted"; it is "unknown" or empty when the version
	// is unknown.
	VersionSource string `json:"version_source"`
	// Hardware is the device model the sample was captured on, free text,
	// information only (gottp sample add records it in command.yaml).
	Hardware string `json:"hardware"`
	// BasedOn names the software version whose version list a new one is
	// started from (gottp sample add --based-on), in place of the nearest
	// by natural sort; empty lets the engine choose. Only used when the
	// sample's software version has no list naming the command.
	BasedOn string `json:"based_on"`
	// Evidence is the version evidence text (such as show version output),
	// written to evidence/<Name>-version.txt; only with "evidence".
	Evidence *string `json:"evidence"`
	// ExpectEmpty marks a sample whose command legitimately prints nothing.
	ExpectEmpty bool `json:"expect_empty"`
	// SourceName is the name of the file the sample was loaded from, as
	// the person's system gave it (empty for a pasted sample). When Name
	// is that file's name cleaned (the name the editor suggests, as gottp
	// sample add names a sample with no --name), the file's own name is
	// checked by the sample guard first, before cleanup turns an address
	// or a dotted host name into something the guard no longer sees.
	SourceName string `json:"source_name"`

	// Inputs are a multi-input parser's sample set, in place of Text:
	// every declared input's name to its capture, written byte for byte
	// to samples/<Name>/<input>.txt (gottp sample add --input). Name is
	// then typed, never taken from a file.
	Inputs map[string]string `json:"inputs"`
	// VersionInput names the input whose capture in the set is its
	// version evidence, with VersionSource "input" (gottp sample add
	// --version-input). SoftwareVersion is then the parser's (empty is
	// taken to be).
	VersionInput string `json:"version_input"`
	// ExpectEmptyInputs lists the inputs whose capture in the set
	// legitimately has nothing to record (gottp sample add
	// --expect-empty-input).
	ExpectEmptyInputs []string `json:"expect_empty_inputs"`
}

// AddSampleResult is what `gottp sample add --format json` prints, after
// the write: the files, and the sample guard's findings in them.
type AddSampleResult struct {
	// BasedOn is set when the sample's software version had no version
	// list naming the command: the version the new list was started from.
	BasedOn       string        `json:"based_on,omitempty"`
	Files         []string      `json:"files"`
	FormatVersion int           `json:"format_version"`
	Guard         *guard.Result `json:"guard"`
	Kind          string        `json:"kind"`
	LibraryDigest string        `json:"library_digest"` // before the write; Guard's is after it
	LibraryID     string        `json:"library_id"`
	Parser        string        `json:"parser"`
	Sample        string        `json:"sample"`
	// Tests are the checks of the new software version's parsers when its
	// list was started or extended (library.AddSampleResult.Tests).
	Tests []library.ParserStatus `json:"tests,omitempty"`
}

// sampleRequest is the engine's request for opts, as `gottp sample add`
// builds it from its flags: an empty version is unknown, a known one says
// how it is known, and evidence goes only with version_source evidence.
func sampleRequest(opts AddSampleOptions) (*parser.AddSampleRequest, error) {
	multi := opts.Inputs != nil
	switch {
	case multi && opts.Text != "":
		return nil, errors.New("a sample set is given as inputs (each declared input's capture), with no text")
	case multi && opts.ExpectEmpty:
		return nil, errors.New("a sample set is marked expect-empty by input: list the inputs under expect_empty_inputs")
	case !multi && (opts.VersionInput != "" || opts.ExpectEmptyInputs != nil):
		return nil, errors.New("version_input and expect_empty_inputs are for a multi-input parser's sample set, given as inputs")
	}
	if base := sourceBase(opts.SourceName); !multi && base != "" && parser.CleanName(base) == opts.Name {
		if err := checkName("the sample file's name", base, "type another name"); err != nil {
			return nil, err
		}
	}
	if err := parser.CheckNewSampleName(opts.Name); err != nil {
		return nil, err
	}
	if err := checkName("the sample name", opts.Name, "type another name"); err != nil {
		return nil, err
	}
	req := &parser.AddSampleRequest{Name: opts.Name, Text: []byte(opts.Text), SoftwareVersion: opts.SoftwareVersion, ExpectEmpty: opts.ExpectEmpty, Hardware: opts.Hardware}
	// The sample's added_with records this build's version; a
	// development build records none.
	if Version != DevelVersion {
		req.GottpVersion = Version
	}
	if multi {
		req.Text = nil
		req.Inputs = make(map[string][]byte, len(opts.Inputs))
		for name, text := range opts.Inputs {
			req.Inputs[name] = []byte(text)
		}
		req.ExpectEmptyInputs = append([]string{}, opts.ExpectEmptyInputs...)
	}
	src := opts.VersionSource
	switch {
	case src == parser.VersionFromInput || opts.VersionInput != "":
		switch {
		case !multi:
			return nil, errors.New("version_source input takes the version from a capture of a multi-input parser's sample set")
		case src != parser.VersionFromInput:
			return nil, fmt.Errorf("version_input names the capture that shows the version: version_source is input, not %q", src)
		case opts.VersionInput == "":
			return nil, errors.New("version_source input needs version_input: the input whose capture shows the version")
		case opts.Evidence != nil:
			return nil, errors.New("version_source input takes the version from the set's own capture: give no version evidence text")
		}
		req.VersionSource, req.VersionInput = src, opts.VersionInput
		return req, nil
	case opts.SoftwareVersion == "" || opts.SoftwareVersion == parser.UnknownSoftwareVersion:
		if src != "" && src != parser.VersionUnknown {
			return nil, fmt.Errorf("version_source %s says how a software version is known: give the version too", src)
		}
		if opts.Evidence != nil {
			return nil, errors.New("version evidence confirms a software version: give the version too")
		}
		req.SoftwareVersion, req.VersionSource = parser.UnknownSoftwareVersion, parser.VersionUnknown
	case src == parser.VersionFromEvidence:
		if opts.Evidence == nil {
			return nil, errors.New("version_source evidence needs the version evidence text")
		}
		req.VersionSource, req.Evidence = src, []byte(*opts.Evidence)
	case src == parser.VersionAsserted:
		if opts.Evidence != nil {
			return nil, errors.New("give version evidence or say the version is asserted, not both")
		}
		req.VersionSource = src
	default:
		return nil, fmt.Errorf("say how software version %q is known: evidence (with the version evidence) or asserted (a person says so)", opts.SoftwareVersion)
	}
	return req, nil
}

// sourceBase is a loaded file's name without its folders and its
// extension, as gottp sample add takes a sample's name from its file
// (filepath.Base, then filepath.Ext trimmed unless it is the whole name).
// The editor's file names may come from any system, so both '/' and '\\'
// end a folder.
func sourceBase(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	return name
}

// AddSample runs library.AddSample, what `gottp sample add` writes: the new
// sample, its version evidence when given, and the manifest with the new,
// unapproved entry, returned for the editor to write. Every file is in the
// parser's folder; only the manifest replaces a file. The result carries
// the sample guard's findings in those files, as the gottp command prints
// them after writing. Adding a sample approves nothing and changes no
// provenance, so a model-made parser no person approved stays unapproved.
func AddSample(files Files, opts AddSampleOptions) (Written, *Response) {
	if err := files.Check(); err != nil {
		return nil, &Response{Error: err.Error()}
	}
	id, err := library.ParseID(strings.TrimPrefix(strings.TrimRight(opts.Parser, "/"), "./"))
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	if id.Sample != "" {
		return nil, &Response{Error: fmt.Sprintf("%s names a sample; give the parser, %s", id, id.ParserDir())}
	}
	req, err := sampleRequest(opts)
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	fsys := files.FS()
	res, err := library.AddSample(fsys, id, req, library.AddSampleOptions{BasedOn: opts.BasedOn})
	if err != nil {
		return nil, failure(err)
	}
	g, err := guardNew(fsys, res.Files)
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	return written(res.Files), result(AddSampleResult{
		BasedOn: res.BasedOn, Files: res.Paths, FormatVersion: res.FormatVersion, Guard: g, Kind: res.Kind,
		LibraryDigest: res.LibraryDigest, LibraryID: res.LibraryID, Parser: res.Parser, Sample: res.Sample, Tests: res.Tests,
	})
}

// NewParserOptions are NewParser's options: the fields of `gottp parser
// new`, and an optional first sample.
type NewParserOptions struct {
	Platform        string `json:"platform"`
	SoftwareVersion string `json:"software_version"`
	// Command is a single-command parser's command. A multi-input parser
	// has Name and Inputs in its place (gottp parser new --name --input).
	Command string `json:"command"`
	// Name is a multi-input parser's name, which a person chooses; its
	// cleaned form names the parser folder.
	Name string `json:"name"`
	// Inputs are a multi-input parser's inputs: input name to the full
	// command its capture comes from, at least two.
	Inputs   map[string]string `json:"inputs"`
	Template string            `json:"template"`
	// Created is when the parser was made (RFC 3339); empty is now.
	Created string `json:"created"`
	// Sample is the parser's first sample (for a multi-input parser, its
	// first sample set, with Inputs), or nil; its Parser is ignored.
	Sample *AddSampleOptions `json:"sample"`
}

// NewParserResult is what `gottp parser new --format json` prints, after
// the write, with the first sample's name when one was added.
type NewParserResult struct {
	Files         []string      `json:"files"`
	FormatVersion int           `json:"format_version"`
	Guard         *guard.Result `json:"guard"`
	Kind          string        `json:"kind"`
	LibraryDigest string        `json:"library_digest"` // before the write; Guard's is after it
	LibraryID     string        `json:"library_id"`
	NewPlatform   bool          `json:"new_platform"`
	Parser        string        `json:"parser"`
	Sample        string        `json:"sample,omitempty"`
}

// NewParser runs library.NewParser, what `gottp parser new` writes: a new,
// human-made parser (manifest and template, and platform.yaml for a new
// platform), returned for the editor to write. With a first sample, the
// sample is added to the new parser as AddSample adds one (unapproved),
// and the files are written as one: the manifest is the one with the
// sample's entry. The result carries the sample guard's findings in the
// files. The platform, software version and command name folders, so, as
// for gottp parser new, none may look like an address or a host name.
func NewParser(files Files, opts NewParserOptions) (Written, *Response) {
	if err := files.Check(); err != nil {
		return nil, &Response{Error: err.Error()}
	}
	if opts.Name != "" || opts.Inputs != nil {
		return newMultiInputParser(files, opts)
	}
	if opts.Sample != nil && opts.Sample.Inputs != nil {
		return nil, &Response{Error: "a first sample set (inputs) is for a multi-input parser: give name and inputs in place of command"}
	}
	for _, f := range [3][2]string{{"the platform", opts.Platform}, {"the software version", opts.SoftwareVersion}, {"the command", opts.Command}} {
		if strings.TrimSpace(f[1]) == "" {
			return nil, &Response{Error: f[0] + " is required"}
		}
		if err := checkTitleName(f[0], f[1]); err != nil {
			return nil, &Response{Error: err.Error()}
		}
	}
	created, err := timeOr(opts.Created)
	if err != nil {
		return nil, &Response{Error: fmt.Sprintf("created: %v", err)}
	}
	var req *parser.AddSampleRequest
	if opts.Sample != nil {
		if req, err = sampleRequest(*opts.Sample); err != nil {
			return nil, &Response{Error: err.Error()}
		}
	}
	fsys := files.FS()
	res, err := library.NewParser(fsys, &library.NewParserRequest{
		Platform: opts.Platform, SoftwareVersion: opts.SoftwareVersion, Command: opts.Command, Template: opts.Template, Created: created,
	})
	if err != nil {
		return nil, failure(err)
	}
	out := res.Files
	paths := res.Paths
	if req != nil {
		id, err := library.ParseID(res.Parser)
		if err != nil {
			return nil, &Response{Error: err.Error()}
		}
		s, err := library.AddSample(guard.OverlayFS(fsys, res.Files), id, req)
		if err != nil {
			var le *parser.LoadError
			if errors.As(err, &le) {
				return nil, failure(err)
			}
			return nil, &Response{Error: fmt.Sprintf("the first sample: %v", err)}
		}
		out = merge(res.Files, s.Files)
		paths = make([]string, len(out))
		for i, f := range out {
			paths[i] = f.Path
		}
	}
	g, err := guardNew(fsys, out)
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	r := NewParserResult{
		Files: paths, FormatVersion: res.FormatVersion, Guard: g, Kind: res.Kind, LibraryDigest: res.LibraryDigest,
		LibraryID: res.LibraryID, NewPlatform: res.NewPlatform, Parser: res.Parser,
	}
	if req != nil {
		r.Sample = req.Name
	}
	return written(out), result(r)
}

// newMultiInputParser is NewParser for a multi-input parser, what `gottp
// parser new --name <name> --input <input>="<command>"...` writes: the
// manifest (format_version 2) and template, platform.yaml for a new
// platform, and, with a first sample set, its captures (and version
// evidence) in the same files. The engine refuses a name that cleans to
// one of its own commands' cleaned forms, two inputs with one command
// once cleaned, and fewer than two inputs. As the gottp command does, the
// name and each input name are checked by the sample guard as given and
// cleaned (#487: the dashed forms of addresses and host names), since
// they name a folder and capture files.
func newMultiInputParser(files Files, opts NewParserOptions) (Written, *Response) {
	if opts.Command != "" {
		return nil, &Response{Error: "give a command (a single-command parser) or a name and inputs (a multi-input parser), not both"}
	}
	for _, f := range [3][2]string{{"the platform", opts.Platform}, {"the software version", opts.SoftwareVersion}, {"the name", opts.Name}} {
		if strings.TrimSpace(f[1]) == "" {
			return nil, &Response{Error: f[0] + " is required"}
		}
		if err := checkTitleName(f[0], f[1]); err != nil {
			return nil, &Response{Error: err.Error()}
		}
	}
	if len(opts.Inputs) < parser.MinInputs {
		return nil, &Response{Error: fmt.Sprintf("a multi-input parser declares at least %d inputs (input name: full command)", parser.MinInputs)}
	}
	names := make([]string, 0, len(opts.Inputs))
	for n := range opts.Inputs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		what := fmt.Sprintf("input %q", n)
		if err := checkName(what, n, "choose another input name"); err != nil {
			return nil, &Response{Error: err.Error()}
		}
		if err := checkCleanName(what, n, "choose another input name"); err != nil {
			return nil, &Response{Error: err.Error()}
		}
	}
	created, err := timeOr(opts.Created)
	if err != nil {
		return nil, &Response{Error: fmt.Sprintf("created: %v", err)}
	}
	req := &library.NewParserRequest{
		Platform: opts.Platform, SoftwareVersion: opts.SoftwareVersion, Name: opts.Name, Inputs: opts.Inputs, Template: opts.Template, Created: created,
	}
	if opts.Sample != nil {
		if opts.Sample.Inputs == nil {
			return nil, &Response{Error: "a multi-input parser's first sample is a sample set: give its captures as inputs"}
		}
		if req.Sample, err = sampleRequest(*opts.Sample); err != nil {
			return nil, &Response{Error: fmt.Sprintf("the first sample set: %v", err)}
		}
	}
	fsys := files.FS()
	res, err := library.NewParser(fsys, req)
	if err != nil {
		return nil, failure(err)
	}
	g, err := guardNew(fsys, res.Files)
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	return written(res.Files), result(NewParserResult{
		Files: res.Paths, FormatVersion: res.FormatVersion, Guard: g, Kind: res.Kind, LibraryDigest: res.LibraryDigest,
		LibraryID: res.LibraryID, NewPlatform: res.NewPlatform, Parser: res.Parser, Sample: res.Sample,
	})
}

// checkTitleName checks one of the names a new parser's folders are named
// after (the platform, the software version, the command or name) as
// given and cleaned, as gottp parser new does: a software version skips
// the address rules (IPv4 and IPv6), as given and cleaned, where the
// guard skips them for the version list file, version folder and fields
// made from it (guard.VersionNameSkips; #487, #862: 9.12.4.37 makes
// 9-12-4-37, "9.12.4.37 mgmt 10.1.2.3" is refused). Every other rule
// applies to it.
func checkTitleName(what, name string) error {
	const hint = "folders are named after it"
	version := what == "the software version"
	if err := checkNameSkip(what, name, hint, version && guard.VersionNameSkips(name, name)); err != nil {
		return err
	}
	clean := parser.CleanName(name)
	return checkCleanNameSkip(what, name, hint, version && guard.VersionNameSkips(name, clean))
}

// checkCleanName is checkName on name's cleaned form, when it differs:
// the guard flags the dashed forms cleanup makes of addresses and host
// names (#487), so "10 1 2 3" is refused as 10-1-2-3 would be, as the
// gottp command's guardName does.
func checkCleanName(what, name, hint string) error {
	return checkCleanNameSkip(what, name, hint, false)
}

// checkCleanNameSkip is checkCleanName leaving out address findings (IPv4
// and IPv6) with skipAddr (the gottp command's guardVersionName).
func checkCleanNameSkip(what, name, hint string, skipAddr bool) error {
	clean := parser.CleanName(name)
	if clean == "" || clean == name {
		return nil
	}
	return checkNameSkip(what, clean, hint, skipAddr)
}

// merge is a's files with b's over them (b's replace a's at the same
// path), sorted by path.
func merge(a, b []parser.File) Written {
	byPath := map[string]parser.File{}
	for _, f := range a {
		byPath[f.Path] = f
	}
	for _, f := range b {
		byPath[f.Path] = f
	}
	out := make([]parser.File, 0, len(byPath))
	for _, f := range byPath {
		out = append(out, f)
	}
	return written(out)
}

// guardNew runs the sample guard over the files a step returns, as they
// will be once written, and nothing else (the gottp command's
// guardWritten).
func guardNew(fsys fs.FS, files []parser.File) (*guard.Result, error) {
	after := guard.OverlayFS(fsys, files)
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	g, err := library.GuardScan(after, &guard.Options{Paths: paths})
	if err != nil {
		return nil, fmt.Errorf("the sample guard couldn't run over the new files, so nothing is returned: %w", err)
	}
	g.SetLibrary(identity(after))
	return g, nil
}

// checkName refuses a name the sample guard's pattern layer flags as a
// file name (an address, a MAC, an email, a dotted host name), as the
// gottp command's sample add and parser new do: it would name a file or
// folder, and names are shown unmasked in paths and messages. A name
// holding '/' or '\\' is split there and each element scanned, so a
// separator never hides a flagged value. The error shows only the guard's
// masked preview; hint says what to do instead, as the gottp command's
// does.
func checkName(what, name, hint string) error {
	return checkNameSkip(what, name, hint, false)
}

// checkNameSkip is checkName leaving out address findings (IPv4 and IPv6)
// with skipAddr.
func checkNameSkip(what, name, hint string, skipAddr bool) error {
	for _, el := range strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' }) {
		if el == "." || el == ".." {
			continue
		}
		p := "n/" + el + ".txt"
		if !fs.ValidPath(p) {
			return fmt.Errorf("%s can't be checked by the sample guard; %s", what, hint)
		}
		g, err := guard.Scan(fstest.MapFS{p: {Data: []byte{}}}, &guard.Options{Paths: []string{p}})
		if err != nil {
			return fmt.Errorf("%s can't be checked by the sample guard (%v); %s", what, err, hint)
		}
		for _, f := range g.Findings {
			if skipAddr && (f.Kind == guard.KindIPv4 || f.Kind == guard.KindIPv6) {
				continue
			}
			return fmt.Errorf("%s looks like %s %s (%q): names must not identify a device or a network; %s", what, article(f.Kind), f.Kind, f.Preview, hint)
		}
	}
	return nil
}

func article(kind string) string {
	if kind != "" && strings.ContainsRune("aeiou", rune(kind[0])) {
		return "an"
	}
	return "a"
}
