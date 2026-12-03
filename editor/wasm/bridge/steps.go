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
	res, err := library.Approve(files.FS(), id, library.ApproveOptions{GottpVersion: Version, Accepted: at})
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
	return checked(files, func(fsys fs.FS) *Response {
		res, err := guard.Scan(fsys, &guard.Options{Paths: opts.Paths})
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
	f, err := guard.Accept(files.FS(), guard.AcceptRequest{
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
	res, err := guard.Anonymize(fsys, &guard.AnonymizeOptions{Key: k, Paths: opts.Paths, By: opts.By, At: at.Format(time.RFC3339)})
	if err != nil {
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
	out.Guard, out.Sources = blocked, sources(blocked, reports)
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
	an, err := guard.Anonymize(fsys, &guard.AnonymizeOptions{Key: k, By: opts.By, At: at.Format(time.RFC3339)})
	if err != nil {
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
		out.Guard, out.Sources = blocked, sources(blocked, reports)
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
	f, _, err := guard.ExportFailureReports(fsys, ReportsFile, reports)
	if blocked, ok := guard.IsBlocked(err); ok {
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
func sources(res *guard.Result, reports []parser.FailureReport) []string {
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
