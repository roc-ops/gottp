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
	Description string `json:"description,omitempty"`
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
	Generator   string `json:"generator"`
	HumanEdited bool   `json:"human_edited,omitempty"`
	Manifest    string `json:"manifest"`
	// MultiInput marks a multi-input parser (#477), which the editor
	// can't open yet: it is listed read-only, and its samples have no
	// path, so nothing in the editor can write over a sample folder.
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
	// Expected is the path of the approved output; absent when the sample
	// is unapproved.
	Expected string `json:"expected,omitempty"`
	Name     string `json:"name"`
	// Path is the sample file's path; empty for a multi-input parser's
	// sample, which is a folder of captures the editor can't edit yet.
	Path            string `json:"path"`
	SoftwareVersion string `json:"software_version"`
	VersionEvidence string `json:"version_evidence,omitempty"`
	VersionSource   string `json:"version_source"`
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
		Kind:      KindLoad,
		Platforms: []PlatformEntry{},
		Parsers:   []ParserEntry{},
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
	if p.Schema != nil {
		e.Schema = join(p.Dir, parser.SchemaFile)
		if name, err := parser.SchemaModule(p.Schema); err == nil {
			e.SchemaModule = name
		}
	}
	for _, s := range p.Samples {
		path := s.Path
		if m.MultiInput() {
			path = ""
		}
		e.Samples = append(e.Samples, SampleEntry{
			ExpectEmpty:     s.Meta.ExpectEmpty.All,
			Expected:        s.ExpectedPath,
			Name:            s.Name,
			Path:            path,
			SoftwareVersion: s.Meta.SoftwareVersion,
			VersionEvidence: s.VersionEvidencePath,
			VersionSource:   s.Meta.VersionSource,
		})
	}
	return e
}

func join(dir, name string) string {
	if dir == "" || dir == "." {
		return name
	}
	return dir + "/" + name
}
