package library

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
	"gopkg.in/yaml.v3"
)

// KindGeneratedSave is the kind of a GeneratedResult.
const KindGeneratedSave = "generated-save"

// GeneratedParser is a parser a model generated, as the editor's Generate
// panel saves it: its identity, template, optional schema, the model's
// provenance and the samples the generation used.
type GeneratedParser struct {
	// Platform, SoftwareVersion and Command are the parser's identity, as
	// its manifest writes them; the parser folder is derived from them.
	Platform        string
	SoftwareVersion string
	Command         string
	// Template is template.ttp. Required.
	Template string
	// Schema is schema.yang, or nil: then an existing parser's schema
	// stays as it is, and a new parser has none.
	Schema *string
	// Provenance names the generator, the model (if any), the template
	// allowlist version and the reference doc (name and hash only).
	Provenance GeneratedProvenance
	// Samples are the samples the generation used, saved unapproved.
	Samples []GeneratedSample
	// Created is when the template was made (RFC 3339). Required.
	Created string
}

// GeneratedProvenance is the provenance of a generated parser, as the
// generator that made it gives it.
type GeneratedProvenance struct {
	// Generator is heuristic, model or hybrid; empty is model. A heuristic
	// template names no model; a model or hybrid one names its model_id.
	Generator        string `json:"generator,omitempty"`
	ModelID          string `json:"model_id,omitempty"`
	ModelVersion     string `json:"model_version,omitempty"`
	GeneratorVersion string `json:"generator_version,omitempty"`
	// AllowlistVersion is the template allowlist version the template was
	// checked under; nil is the latest. A version this gottp doesn't know
	// is refused.
	AllowlistVersion *int `json:"allowlist_version,omitempty"`
	// ReferenceDoc names the vendor documentation the template was
	// generated from, by name and hash only, never its text; nil is none.
	ReferenceDoc *GeneratedReferenceDoc `json:"reference_doc,omitempty"`
}

// GeneratedReferenceDoc is the reference doc of a generated parser: its
// name and the sha256 hash of its text ("sha256:<64 lowercase hex>").
type GeneratedReferenceDoc struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

// maxReferenceDocName bounds a reference doc's name.
const maxReferenceDocName = 200

var referenceDocHashRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// provenance checks g and returns the manifest provenance it records.
func (g GeneratedProvenance) provenance(created string) (parser.Provenance, error) {
	gen := g.Generator
	if gen == "" {
		gen = parser.GeneratorModel
	}
	switch gen {
	case parser.GeneratorHeuristic:
		if g.ModelID != "" || g.ModelVersion != "" {
			return parser.Provenance{}, errors.New("a heuristic template names no model: model_id and model_version are for generator model or hybrid")
		}
	case parser.GeneratorModel, parser.GeneratorHybrid:
		if strings.TrimSpace(g.ModelID) == "" {
			return parser.Provenance{}, fmt.Errorf("generator %s needs the model_id of the model that made the template", gen)
		}
	default:
		return parser.Provenance{}, fmt.Errorf("generator %q is not heuristic, model or hybrid: a generated save records the generator that made the template", gen)
	}
	allow := parser.LatestAllowlistVersion()
	if g.AllowlistVersion != nil {
		if !slices.Contains(parser.AllowlistVersions(), *g.AllowlistVersion) {
			return parser.Provenance{}, fmt.Errorf("allowlist_version %d is not a template allowlist version this gottp knows (%v)", *g.AllowlistVersion, parser.AllowlistVersions())
		}
		allow = *g.AllowlistVersion
	}
	prov := parser.Provenance{
		Generator:        gen,
		ModelID:          g.ModelID,
		ModelVersion:     g.ModelVersion,
		GeneratorVersion: g.GeneratorVersion,
		Created:          created,
		AllowlistVersion: &allow,
	}
	if d := g.ReferenceDoc; d != nil {
		name := strings.TrimSpace(d.Name)
		switch {
		case name == "":
			return parser.Provenance{}, errors.New("reference_doc.name is missing")
		case len(name) > maxReferenceDocName || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }):
			return parser.Provenance{}, fmt.Errorf("reference_doc.name must be one line of printable text of at most %d bytes", maxReferenceDocName)
		case !referenceDocHashRe.MatchString(d.Hash):
			return parser.Provenance{}, fmt.Errorf("reference_doc.hash %q must be sha256:<64 lowercase hex>", d.Hash)
		}
		prov.ReferenceDoc = &parser.ReferenceDoc{Name: name, Hash: d.Hash}
	}
	return prov, nil
}

// GeneratedSample is one sample a generation used.
type GeneratedSample struct {
	// Name is the sample's name: samples/<Name>.txt.
	Name string `json:"name"`
	Text []byte `json:"-"`
	// ExpectEmpty marks a sample that legitimately has nothing to record.
	ExpectEmpty bool `json:"expect_empty,omitempty"`
}

// GeneratedResult is the outcome of SaveGenerated: the files to write.
type GeneratedResult struct {
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	LibraryID     string `json:"library_id"`
	LibraryDigest string `json:"library_digest,omitempty"`
	// Path is the parser folder derived from the identity.
	Path string `json:"path"`
	// Replaces is true when a parser is at Path already: the caller asks
	// before writing.
	Replaces bool `json:"replaces"`
	// Previous is the replaced parser's provenance, recorded in full as
	// provenance.previous of the new one, summarised for the person asked
	// to replace it.
	Previous *PreviousProvenance `json:"previous,omitempty"`
	// Changed are the files to write, and Unchanged those already holding
	// the same bytes; both sorted.
	Changed   []string `json:"changed"`
	Unchanged []string `json:"unchanged"`
	// Files are the files to write (Changed), library-relative and sorted.
	Files []parser.File `json:"-"`
}

// PreviousProvenance is the provenance of the parser a generated save
// replaces, as the person asked to replace it sees it.
type PreviousProvenance struct {
	Generator        string `json:"generator"`
	ModelID          string `json:"model_id,omitempty"`
	ModelVersion     string `json:"model_version,omitempty"`
	GeneratorVersion string `json:"generator_version,omitempty"`
	GottpVersion     string `json:"gottp_version,omitempty"`
	Created          string `json:"created,omitempty"`
	Accepted         string `json:"accepted,omitempty"`
	HumanEdited      bool   `json:"human_edited,omitempty"`
}

// SaveGenerated returns the files that save a generated parser into the
// library at the root of fsys, for the caller to write; it reads only and
// never writes. It writes the same file set as the MCP save_parser
// (template.ttp, schema.yang when given, manifest.yaml) plus the samples
// used, each with a manifest entry, and never an approved output or a
// guard.yaml: the samples stay unapproved until a person approves them.
//
// The manifest records the generator as given (heuristic, model or hybrid;
// empty is model), the model's ids, the template allowlist version given
// (or the latest), the reference doc's name and hash, Created, and no stamp
// or acceptance. When a
// parser is at the derived folder already it is replaced: its provenance is
// kept as provenance.previous (and returned as Previous), its manifest is
// edited in place (comments, key order, sample entries and sensitive tags
// stay), its samples and approved outputs stay, and its schema stays when
// no schema is given.
//
// It refuses (an error, and no result) a platform with no platform.yaml (a
// person creates platforms) or one naming another platform, a folder that
// holds no manifest.yaml, a parser that doesn't load or is for another
// identity, a sample name that isn't a sample name or is given twice, and a
// sample the parser has already with other text (its approved output would
// no longer be of it), and provenance that isn't a generator's: an unknown
// generator (human included), a heuristic one naming a model, a model or
// hybrid one with no model_id, an unknown allowlist version, or a reference
// doc without a name or a sha256 hash. The parser as saved must load.
func SaveGenerated(fsys fs.FS, req *GeneratedParser) (*GeneratedResult, error) {
	if req == nil {
		return nil, errors.New("no parser to save")
	}
	if strings.TrimSpace(req.Template) == "" {
		return nil, errors.New("the template is empty")
	}
	if req.Created == "" {
		return nil, errors.New("created is missing: when was the template made?")
	}
	prov, err := req.Provenance.provenance(req.Created)
	if err != nil {
		return nil, err
	}
	cfgData, err := fs.ReadFile(fsys, LibraryFile)
	if err != nil {
		return nil, fmt.Errorf("not a library: %s: %w", LibraryFile, err)
	}
	cfg, err := ParseConfig(cfgData)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", LibraryFile, err)
	}
	id, err := IDFor(req.Platform, req.SoftwareVersion, req.Command)
	if err != nil {
		return nil, err
	}
	parts := []string{id.Platform, id.SoftwareVersion, id.CommandStem}
	dir := id.ParserDir()

	// The platform must exist: platform.yaml is a person's.
	pfPath := path.Join(parts[0], PlatformFile)
	pf, err := fs.ReadFile(fsys, pfPath)
	if err != nil {
		return nil, fmt.Errorf("no platform folder %s with a %s in the library; a person creates platforms", parts[0], PlatformFile)
	}
	pc, err := ParsePlatformConfig(pf)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pfPath, err)
	}
	if pc.Platform != req.Platform {
		return nil, fmt.Errorf("platform %q doesn't match %s, which says %q", req.Platform, pfPath, pc.Platform)
	}

	// The library's parsers as put together in memory (Library.View):
	// the parser at dir is read from there, and the files written to it
	// are mapped back to the library's own (Writeback).
	lib, _ := Load(fsys)
	view := lib.View()
	var old *parser.Parser
	if _, err := fs.Stat(view, path.Join(dir, parser.ManifestFile)); err == nil {
		if old, err = parser.Load(view, dir); err != nil {
			return nil, fmt.Errorf("the parser at %s doesn't load, so it can't be replaced: %w", dir, err)
		}
		m := old.Manifest
		if m.Platform != req.Platform || m.SoftwareVersion != req.SoftwareVersion || m.Command != req.Command {
			return nil, fmt.Errorf("the parser at %s is for %q %q %q, not this one", dir, m.Platform, m.SoftwareVersion, m.Title())
		}
	} else if _, err := fs.Stat(view, dir); err == nil {
		return nil, fmt.Errorf("%s exists but holds no %s", dir, parser.ManifestFile)
	}

	source := parser.VersionAsserted
	if req.SoftwareVersion == parser.UnknownSoftwareVersion {
		source = parser.VersionUnknown
	}
	seen := map[string]bool{}
	entries := map[string]parser.SampleMeta{}
	var files []parser.File
	for _, s := range req.Samples {
		if seen[s.Name] {
			return nil, fmt.Errorf("sample %s is given twice", s.Name)
		}
		seen[s.Name] = true
		meta := parser.SampleMeta{SoftwareVersion: req.SoftwareVersion, VersionSource: source, ExpectEmpty: parser.ExpectEmpty{All: s.ExpectEmpty}}
		sp := path.Join(dir, "samples", s.Name+".txt")
		if old != nil {
			if _, ok := old.Manifest.Samples[s.Name]; ok {
				have, err := fs.ReadFile(view, sp)
				if err != nil || !bytes.Equal(have, s.Text) {
					return nil, fmt.Errorf("the parser at %s already has a sample %s with other text; its approved output would no longer be of it. Save the sample under another name", dir, s.Name)
				}
				files = append(files, parser.File{Path: sp, Data: have})
				continue
			}
		}
		entries[s.Name] = meta
		files = append(files, parser.File{Path: sp, Data: append([]byte(nil), s.Text...)})
	}

	want := parser.Manifest{
		FormatVersion:   parser.FormatVersion,
		Platform:        req.Platform,
		SoftwareVersion: req.SoftwareVersion,
		Command:         req.Command,
		CommandStem:     parts[2],
		Samples:         entries,
	}
	var manifest []byte
	res := &GeneratedResult{Kind: KindGeneratedSave, FormatVersion: parser.ResultFormatVersion, LibraryID: cfg.ID, Path: dir, Changed: []string{}, Unchanged: []string{}}
	if old != nil && old.Bound() && req.Schema != nil {
		return nil, fmt.Errorf("parser %s is bound to a standard YANG model (%s): it has no schema.yang of its own, so a schema can't be saved for it. Save the template alone", dir, parser.BindingList(old.Manifest.Binding))
	}
	if old != nil {
		// A binding to a standard model is kept as it is.
		want.Binding = old.Manifest.Binding
		res.Replaces = true
		prev := old.Manifest.Provenance
		prov.Previous = &prev
		res.Previous = &PreviousProvenance{
			Generator: prev.Generator, ModelID: prev.ModelID, ModelVersion: prev.ModelVersion, GeneratorVersion: prev.GeneratorVersion,
			GottpVersion: prev.GottpVersion, Created: prev.Created, Accepted: prev.Accepted, HumanEdited: prev.HumanEdited,
		}
		want.Sensitive = old.Manifest.Sensitive
		merged := map[string]parser.SampleMeta{}
		for k, v := range old.Manifest.Samples {
			merged[k] = v
		}
		for k, v := range entries {
			merged[k] = v
		}
		want.Samples = merged
		want.Provenance = prov
		if manifest, err = editGeneratedManifest(old.ManifestData, prov, entries); err != nil {
			return nil, err
		}
	} else {
		want.Provenance = prov
		if len(want.Samples) == 0 {
			want.Samples = nil
		}
		if manifest, err = encodeManifest(&want); err != nil {
			return nil, err
		}
	}
	back, err := parser.ParseManifest(manifest)
	if err != nil {
		return nil, fmt.Errorf("the manifest doesn't validate: %w", err)
	}
	if len(want.Samples) == 0 {
		want.Samples = nil
	}
	if len(back.Samples) == 0 {
		back.Samples = nil
	}
	if !reflect.DeepEqual(*back, want) {
		return nil, errors.New("internal error: the manifest doesn't load as the manifest wanted")
	}

	files = append(files,
		parser.File{Path: path.Join(dir, parser.TemplateFile), Data: []byte(req.Template)},
		parser.File{Path: path.Join(dir, parser.ManifestFile), Data: manifest})
	if req.Schema != nil {
		files = append(files, parser.File{Path: path.Join(dir, parser.SchemaFile), Data: []byte(*req.Schema)})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })

	// The parser as saved must load.
	if _, err := parser.Load(guard.OverlayFS(view, files), dir); err != nil {
		return nil, fmt.Errorf("the parser as saved doesn't load: %w", err)
	}
	for _, f := range files {
		if strings.Contains(f.Path, "/expected/") || path.Base(f.Path) == "guard.yaml" {
			return nil, fmt.Errorf("internal error: would write %s", f.Path)
		}
	}
	real, err := Writeback(fsys, files)
	if err != nil {
		return nil, err
	}
	for _, f := range real {
		if cur, err := fs.ReadFile(fsys, f.Path); err == nil && bytes.Equal(cur, f.Data) {
			res.Unchanged = append(res.Unchanged, f.Path)
			continue
		}
		res.Files = append(res.Files, f)
		res.Changed = append(res.Changed, f.Path)
	}
	sort.Slice(res.Files, func(i, j int) bool { return res.Files[i].Path < res.Files[j].Path })
	sort.Strings(res.Changed)
	sort.Strings(res.Unchanged)
	if d, err := Digest(fsys); err == nil {
		res.LibraryDigest = d
	}
	return res, nil
}

func encodeManifest(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// editGeneratedManifest returns manifest.yaml data with provenance replaced
// by prov and the sample entries in add appended, editing the YAML node
// tree: every other key keeps its value, place and comments.
func editGeneratedManifest(data []byte, prov parser.Provenance, add map[string]parser.SampleMeta) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", parser.ManifestFile, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s is not a mapping", parser.ManifestFile)
	}
	root := doc.Content[0]
	var pn yaml.Node
	if err := pn.Encode(prov); err != nil {
		return nil, err
	}
	if v := nodeValue(root, "provenance"); v != nil {
		pn.HeadComment, pn.LineComment, pn.FootComment = v.HeadComment, v.LineComment, v.FootComment
		*v = pn
	} else {
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "provenance"}, &pn)
	}
	if len(add) > 0 {
		samples := nodeValue(root, "samples")
		if samples == nil {
			samples = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "samples"}, samples)
		}
		if samples.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s: samples is not a mapping", parser.ManifestFile)
		}
		samples.Style = 0
		names := make([]string, 0, len(add))
		for n := range add {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			var sn yaml.Node
			if err := sn.Encode(add[n]); err != nil {
				return nil, err
			}
			samples.Content = append(samples.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: n}, &sn)
		}
	}
	return encodeManifest(&doc)
}

func nodeValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}
