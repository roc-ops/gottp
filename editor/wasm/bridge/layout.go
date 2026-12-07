package bridge

// The editor's calls for a library arranged by command (ADR 0005, #662):
// approve a template by number, a sample's hardware, and the schema bundle
// export with its opt-in publication records. Each is one engine call over
// the files the editor passes in; the files a step writes come back apart
// for the editor to write through its store, as the other steps' do.

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// ---- Approve a template ----------------------------------------------------

// ApproveTemplateOptions are ApproveTemplate's options.
type ApproveTemplateOptions struct {
	// Modules is a module folder a person loaded into the editor for the
	// parsers bound to a standard YANG model (TestOptions.Modules): read,
	// never saved. Set by the WebAssembly glue, not the options JSON.
	Modules Files `json:"-"`

	// Template is the template's address,
	// "<platform>/commands/<command_stem>/templates/<n>".
	Template string `json:"template"`
	// Accepted is when the person approved (RFC 3339); empty is now. The
	// editor passes the same time to the dry run and to the approval.
	Accepted string `json:"accepted"`
	// DryRun returns the result (the versions, their new outputs, the
	// skipped ones) and no file.
	DryRun bool `json:"dry_run"`
}

// ApproveTemplate runs library.ApproveTemplate, what `gottp approve
// <platform>/commands/<stem>/templates/<n> --format json` prints: every
// software version that uses the template approved in one step. Its new
// outputs (NewOutputs) are what the person must see before approving; the
// editor shows them in the dry run. A development build refuses anything
// but a dry run, as Approve does.
func ApproveTemplate(files Files, opts ApproveTemplateOptions) (Written, *Response) {
	if err := files.Check(); err != nil {
		return nil, &Response{Error: err.Error()}
	}
	if Version == DevelVersion && !opts.DryRun {
		return nil, &Response{Error: DevelHint}
	}
	ref, err := library.ParseTemplateRef(opts.Template)
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	at, err := timeOr(opts.Accepted)
	if err != nil {
		return nil, &Response{Error: fmt.Sprintf("accepted: %v", err)}
	}
	res, err := library.ApproveTemplate(files.FS(), ref, library.ApproveOptions{GottpVersion: Version, Accepted: at, YANGDirs: nonNil(modulesFS(opts.Modules))})
	if err != nil {
		return nil, failure(err)
	}
	if opts.DryRun || !res.Passed {
		return nil, result(res)
	}
	return written(res.Files), result(res)
}

// ---- A sample's hardware ---------------------------------------------------

// KindSampleHardware is the kind of SampleHardware's result.
const KindSampleHardware = "sample-hardware"

// SampleHardwareOptions are SampleHardware's options.
type SampleHardwareOptions struct {
	// Parser is the parser's id (<platform>/<software_version>/
	// <command_stem>) and Sample the sample's name.
	Parser string `json:"parser"`
	Sample string `json:"sample"`
	// Hardware is the new value, free text; empty removes it.
	Hardware string `json:"hardware"`
}

// SampleHardware returns the parser's manifest (of the library's view) with
// one sample's hardware set (parser.SetSampleHardware), for the editor to
// save through Writeback, which writes it to the command's command.yaml.
// Hardware is information only: it selects nothing and changes no check.
func SampleHardware(files Files, opts SampleHardwareOptions) (Written, *Response) {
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
	lib, err := library.Load(files.FS())
	if err != nil {
		return nil, failure(err)
	}
	p := id.ParserDir() + "/" + parser.ManifestFile
	data, err := fs.ReadFile(lib.View(), p)
	if err != nil {
		return nil, &Response{Error: fmt.Sprintf("%s: no such parser", id.ParserDir())}
	}
	out, err := parser.SetSampleHardware(data, opts.Sample, opts.Hardware)
	if err != nil {
		return nil, &Response{Error: err.Error()}
	}
	return written([]parser.File{{Path: p, Data: out}}), result(struct {
		Kind   string `json:"kind"`
		Parser string `json:"parser"`
		Sample string `json:"sample"`
	}{KindSampleHardware, id.ParserDir(), opts.Sample})
}

// ---- Schema bundle export ----------------------------------------------------

// BundleExportOptions are ExportBundle's options.
type BundleExportOptions struct {
	// Modules is a module folder a person loaded into the editor for the
	// parsers bound to a standard YANG model (TestOptions.Modules): read,
	// never saved. Set by the WebAssembly glue, not the options JSON.
	Modules Files `json:"-"`

	// Platforms are the platform folders to export; at least one.
	Platforms []string `json:"platforms"`
	// Record asks for the publication records (each draft revision's date
	// and sha256) to be written into its command's schema.yaml, as
	// `gottp export bundle --record` writes them. Opt-in: once recorded, a
	// revision never changes, and a change is the next number.
	Record bool `json:"record"`
	// Now is the export time (RFC 3339); empty is now. It dates the new
	// revisions.
	Now string `json:"now"`
	// DryRun builds and proves the bundle and returns its result, with no
	// zip and no record. A development build exports only as a dry run.
	DryRun bool `json:"dry_run"`
	// ConfirmIncompatible and Raise are a person's confirmations and
	// raises of revision labels (#657, ADR 0006), passed on to
	// library.BundleOptions: each names a revision "<module>@<date>" as
	// the result's bundle.labels list it. The editor's export dialog has
	// the place for them (LibraryMode.bundleExtraOptions). Person steps,
	// never offered over MCP.
	ConfirmIncompatible []string          `json:"confirm_incompatible,omitempty"`
	Raise               map[string]string `json:"raise,omitempty"`
}

// BundleExportResult is ExportBundle's result: the engine's bundle result
// (library.BundleResult, as `gottp export bundle --format json` prints it),
// and the files the records would change.
type BundleExportResult struct {
	Bundle *library.BundleResult `json:"bundle"`
	// FileName is the zip's name when there is one.
	FileName string `json:"file_name,omitempty"`
	Kind     string `json:"kind"`
	// Recorded are the schema.yaml files the records write, sorted; empty
	// when nothing is new or Record is off.
	Recorded []string `json:"recorded"`
}

// KindBundleExport is the kind of a BundleExportResult.
const KindBundleExport = "bundle-export"

// ExportBundle runs library.ExportBundle over the files, as `gottp export
// bundle` does, and returns the bundle as a zip (its files, under each
// platform's folder) with no previous bundle: dates come from the
// library's own records, and new drafts are dated by the export. With
// Record, the publication records (library.PublicationFiles) come back as
// files for the editor to write in one change set, read from the same
// files as the export, so they hold for the library as exported. A bundle
// that can't be built or proved, or that the sample guard blocks, gives
// no zip and no record: the result says why (the guard's findings are in
// the bundle result).
func ExportBundle(files Files, opts BundleExportOptions) (Written, []byte, *Response) {
	if err := files.Check(); err != nil {
		return nil, nil, &Response{Error: err.Error()}
	}
	if Version == DevelVersion && !opts.DryRun {
		return nil, nil, &Response{Error: "this is a development build of the editor's engine, with no version to record in bundle.yaml; a dry run still builds and proves the bundle. Build the editor with a version: make -C editor wasm GOTTP_VERSION=<version> (see CONTRIBUTING.md), or use the gottp command"}
	}
	now, err := timeOr(opts.Now)
	if err != nil {
		return nil, nil, &Response{Error: fmt.Sprintf("now: %v", err)}
	}
	fsys := files.FS()
	res, err := library.ExportBundle(fsys, library.BundleOptions{Platforms: opts.Platforms, GottpVersion: Version, Now: now, YANGDirs: nonNil(modulesFS(opts.Modules)),
		ConfirmIncompatible: opts.ConfirmIncompatible, Raise: opts.Raise})
	if blocked, ok := guard.IsBlocked(err); ok {
		r := result(BundleExportResult{Bundle: &library.BundleResult{Kind: library.KindBundle, Guard: blocked, Problems: []parser.Problem{}, Warnings: []parser.Problem{}}, Kind: KindBundleExport, Recorded: []string{}})
		r.Error = "the sample guard blocks the bundle, so nothing was exported or recorded: accept or anonymize its findings first (Sample guard…)"
		return nil, nil, r
	}
	if err != nil {
		return nil, nil, failure(err)
	}
	out := BundleExportResult{Bundle: res, Kind: KindBundleExport, Recorded: []string{}}
	if !res.Passed || opts.DryRun {
		r := result(out)
		if !res.Passed {
			r.Error = "the bundle can't be built or proved, so nothing was exported or recorded"
			if un := res.Unconfirmed(); len(un) > 0 && len(res.Problems) == 0 {
				var refs []string
				for _, l := range un {
					refs = append(refs, l.Module+"@"+l.Date)
				}
				r.Error += fmt.Sprintf("; revisions that are an incompatible change no one has confirmed: %s. Check each one's changes in bundle.labels, and confirm it", strings.Join(refs, ", "))
			}
		}
		return nil, nil, r
	}
	var records []library.File
	if opts.Record {
		if records, err = library.PublicationFiles(fsys, res.Publications); err != nil {
			return nil, nil, &Response{Error: fmt.Sprintf("the publications can't be recorded, so nothing was exported: %v", err)}
		}
		for _, f := range records {
			out.Recorded = append(out.Recorded, f.Path)
		}
		sort.Strings(out.Recorded)
	}
	z, err := zipFiles(res.Files, now)
	if err != nil {
		return nil, nil, &Response{Error: err.Error()}
	}
	out.FileName = "bundle-" + strings.Join(opts.Platforms, "-") + ".zip"
	return written(records), z, result(out)
}

// zipFiles writes files into a zip in path order, each dated at.
func zipFiles(files []library.File, at time.Time) ([]byte, error) {
	sorted := append([]library.File(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, f := range sorted {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.Path, Method: zip.Deflate, Modified: at.UTC()})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.Data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
