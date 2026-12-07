package bridge

import (
	"errors"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// KindLoad is the kind of a LoadResult.
const KindLoad = "load"

// LoadResult is what the editor needs to show a library: its identity and
// digest, the platform → software version → command tree, and for each
// parser the paths of its files. It is built only from what library.Load
// returns; the editor reads the file contents from the files it passed
// in. Fields are declared in sorted order so its JSON has sorted keys.
type LoadResult struct {
	// Commands are the library's command folders (ADR 0005): each one's
	// numbered templates and schema revisions with the software versions
	// that use them, and its samples by software version
	// (library.Commands).
	Commands    []library.CommandInfo `json:"commands"`
	Description string                `json:"description,omitempty"`
	// Digest is the library digest of the files; absent when it can't be
	// computed (a problem then says why).
	Digest        string `json:"digest,omitempty"`
	FormatVersion int    `json:"format_version"`
	ID            string `json:"id,omitempty"`
	Kind          string `json:"kind"`
	Name          string `json:"name,omitempty"`
	// Parsers are the parsers that loaded cleanly, sorted by path.
	Parsers []ParserEntry `json:"parsers"`
	// Platforms are the platform folders, sorted.
	Platforms []PlatformEntry `json:"platforms"`
	// VersionLists are the platforms' version lists
	// (library.VersionLists).
	VersionLists []library.VersionListInfo `json:"version_lists"`
}

// PlatformEntry is one platform folder.
type PlatformEntry struct {
	DisplayName string `json:"display_name,omitempty"`
	Path        string `json:"path"`
	Platform    string `json:"platform"`
	// SoftwareVersions are the platform's software version folders,
	// library-relative and sorted, including those with no parsers.
	SoftwareVersions []string `json:"software_versions"`
}

// ParserEntry is one parser and the library-relative paths of its files.
type ParserEntry struct {
	// Binding is the parser's binding to a standard YANG model (#633),
	// the modules it pins sorted by name; absent for any other parser.
	Binding     []parser.StandardModule `json:"binding,omitempty"`
	Generator   string                  `json:"generator"`
	HumanEdited bool                    `json:"human_edited,omitempty"`
	// Inputs are a multi-input parser's declared inputs: input name to
	// the full command its capture comes from. Absent for a
	// single-command parser.
	Inputs   map[string]string `json:"inputs,omitempty"`
	Manifest string            `json:"manifest"`
	// MultiInput marks a multi-input parser (#477): its samples are sets
	// of captures, each sample's Inputs, and have no Path.
	MultiInput bool             `json:"multi_input,omitempty"`
	Parser     parser.ParserRef `json:"parser"`
	Samples    []SampleEntry    `json:"samples"`
	// Schema is the path of schema.yang; absent when the parser has none.
	Schema string `json:"schema,omitempty"`
	// SchemaModule is the name of the module schema.yang holds, as gate 2
	// reads it (parser.SchemaModule); absent when there is no schema or
	// it doesn't hold exactly one module (gate 2 then says why).
	SchemaModule string `json:"schema_module,omitempty"`
	Template     string `json:"template"`
}

// SampleEntry is one sample of a parser.
type SampleEntry struct {
	ExpectEmpty bool `json:"expect_empty,omitempty"`
	// ExpectEmptyInputs are a multi-input parser's sample set's
	// expect_empty inputs: those whose capture legitimately has nothing
	// to record.
	ExpectEmptyInputs []string `json:"expect_empty_inputs,omitempty"`
	// Expected is the path of the approved output; absent when the sample
	// is unapproved.
	Expected string `json:"expected,omitempty"`
	// Hardware is the sample's hardware, free text, information only.
	Hardware string `json:"hardware,omitempty"`
	// Inputs are a multi-input parser's sample set's captures: input name
	// to the capture file's path (samples/<set>/<input>.txt), one per
	// declared input. Absent for a single-command parser's sample.
	Inputs map[string]string `json:"inputs,omitempty"`
	Name   string            `json:"name"`
	// Path is the sample file's path; empty for a multi-input parser's
	// sample, which is a folder of captures (Inputs): a step that writes
	// "the sample" can never write over the folder.
	Path            string `json:"path"`
	SoftwareVersion string `json:"software_version"`
	VersionEvidence string `json:"version_evidence,omitempty"`
	// VersionInput is the input whose capture is the sample set's version
	// evidence (version_source input).
	VersionInput  string `json:"version_input,omitempty"`
	VersionSource string `json:"version_source"`
}

// Load runs library.Load over the files and describes what loaded. A
// library with load problems still gives a result, holding the parsers that
// loaded cleanly, together with the problems; the editor shows both, as
// `gottp test` checks every parser that loads.
func Load(files Files) *Response {
	if err := files.Check(); err != nil {
		return &Response{Error: err.Error()}
	}
	fsys := files.FS()
	lib, err := library.Load(fsys)
	var le *parser.LoadError
	if err != nil && !errors.As(err, &le) {
		return failure(err)
	}
	res := LoadResult{
		Kind:         KindLoad,
		Commands:     []library.CommandInfo{},
		Platforms:    []PlatformEntry{},
		Parsers:      []ParserEntry{},
		VersionLists: []library.VersionListInfo{},
	}
	var probs []parser.Problem
	if le != nil {
		probs = problems(le)
	}
	if lib != nil {
		res.Description = lib.Config.Description
		res.FormatVersion = lib.Config.FormatVersion
		res.ID = lib.Config.ID
		res.Name = lib.Config.Name
		for _, pl := range lib.Platforms {
			res.Platforms = append(res.Platforms, PlatformEntry{
				DisplayName:      pl.Config.DisplayName,
				Path:             pl.Dir,
				Platform:         pl.Config.Platform,
				SoftwareVersions: append([]string{}, pl.Versions...),
			})
		}
		for _, p := range lib.Parsers {
			res.Parsers = append(res.Parsers, parserEntry(p))
		}
		res.Commands = append(res.Commands, lib.Commands()...)
		res.VersionLists = append(res.VersionLists, lib.VersionLists()...)
	}
	if d, err := library.Digest(fsys); err == nil {
		res.Digest = d
	} else {
		probs = append(probs, parser.Problem{Path: ".", Message: "no library digest: " + err.Error()})
	}
	b, err := Marshal(res)
	if err != nil {
		return &Response{Error: err.Error()}
	}
	return &Response{Result: b, Problems: probs}
}

func parserEntry(p *parser.Parser) ParserEntry {
	m := p.Manifest
	e := ParserEntry{
		Generator:   m.Provenance.Generator,
		HumanEdited: m.Provenance.HumanEdited,
		Manifest:    join(p.Dir, parser.ManifestFile),
		MultiInput:  m.MultiInput(),
		Parser:      p.Ref(),
		Samples:     []SampleEntry{},
		Template:    join(p.Dir, parser.TemplateFile),
	}
	if m.MultiInput() {
		e.Inputs = map[string]string{}
		for name, cmd := range m.Inputs {
			e.Inputs[name] = cmd
		}
	}
	if p.Bound() {
		e.Binding = parser.SortedBinding(m.Binding)
	}
	if p.Schema != nil {
		e.Schema = join(p.Dir, parser.SchemaFile)
		if name, err := parser.SchemaModule(p.Schema); err == nil {
			e.SchemaModule = name
		}
	}
	for _, s := range p.Samples {
		se := SampleEntry{
			ExpectEmpty:     s.Meta.ExpectEmpty.All,
			Expected:        s.ExpectedPath,
			Hardware:        s.Meta.Hardware,
			Name:            s.Name,
			Path:            s.Path,
			SoftwareVersion: s.Meta.SoftwareVersion,
			VersionEvidence: s.VersionEvidencePath,
			VersionInput:    s.Meta.VersionInput,
			VersionSource:   s.Meta.VersionSource,
		}
		if m.MultiInput() {
			se.Path = ""
			se.ExpectEmptyInputs = append([]string{}, s.Meta.ExpectEmpty.Inputs...)
			se.Inputs = map[string]string{}
			for _, in := range s.Inputs {
				se.Inputs[in.Input] = in.Path
			}
		}
		e.Samples = append(e.Samples, se)
	}
	return e
}

func join(dir, name string) string {
	if dir == "" || dir == "." {
		return name
	}
	return dir + "/" + name
}
