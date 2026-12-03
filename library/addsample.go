package library

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/roc-ops/gottp"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
	"gopkg.in/yaml.v3"
)

// Kinds of the AddSample and NewParser results.
const (
	KindSampleAdd = "sample-add"
	KindParserNew = "parser-new"
)

// IDFor returns the id of the parser for an identity, as its manifest
// writes it: each part is the cleaned form of its field (parser.CleanName).
// It fails when a field has no ASCII letter or digit, so names no folder.
// Every step that makes a parser folder from an identity derives it here.
func IDFor(platform, softwareVersion, command string) (ID, error) {
	fields := [3]struct{ name, v string }{{"platform", platform}, {"software_version", softwareVersion}, {"command", command}}
	var parts [3]string
	for i, f := range fields {
		parts[i] = parser.CleanName(f.v)
		if parts[i] == "" {
			return ID{}, fmt.Errorf("%s %q has no letter or digit, so it names no folder", f.name, f.v)
		}
	}
	return ID{Platform: parts[0], SoftwareVersion: parts[1], CommandStem: parts[2]}, nil
}

// AddSampleResult is the outcome of AddSample: the files to write.
type AddSampleResult struct {
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	LibraryID     string `json:"library_id"`
	// LibraryDigest is the digest of the library the engine read, before
	// the files are written.
	LibraryDigest string `json:"library_digest"`
	// Parser is the parser folder and Sample the new sample's name.
	Parser string `json:"parser"`
	Sample string `json:"sample"`
	// Paths are the files' paths, library-relative and sorted.
	Paths []string `json:"files"`
	// Files are the files to write: the new sample, its version evidence
	// when given, and the manifest. The sample and the evidence are new
	// files; only the manifest replaces one.
	Files []parser.File `json:"-"`
}

// AddSample is a person step (PersonSteps): never offer it over MCP.
//
// AddSample returns the files that add one sample to the parser id names
// in the library at the root of fsys ((*parser.Parser).AddSample), for the
// caller to write; it reads only and never writes. The sample is
// unapproved, and nothing in the parser's provenance changes, so a
// model-made parser no person approved stays unapproved.
//
// The library must load cleanly (a broken library returns its
// *parser.LoadError), and must load cleanly again with the new files. An
// id naming no parser returns ErrNoSuchParser, and a sample id is refused.
// Every file is inside the parser folder, and none of the new ones exists.
func AddSample(fsys fs.FS, id ID, req *parser.AddSampleRequest) (*AddSampleResult, error) {
	if id.Sample != "" {
		return nil, fmt.Errorf("%s names a sample; give the parser, %s", id, id.ParserDir())
	}
	snap, digest, err := snapshot(fsys)
	if err != nil {
		return nil, err
	}
	lib, err := Load(snap)
	if err != nil {
		return nil, err
	}
	var p *parser.Parser
	for _, q := range lib.Parsers {
		if q.Dir == id.ParserDir() {
			p = q
		}
	}
	if p == nil {
		return nil, fmt.Errorf("%w %s", ErrNoSuchParser, id.ParserDir())
	}
	files, err := p.AddSample(req)
	if err != nil {
		return nil, err
	}
	res := &AddSampleResult{Kind: KindSampleAdd, FormatVersion: parser.ResultFormatVersion, LibraryID: lib.Config.ID, LibraryDigest: digest, Parser: p.Dir, Sample: req.Name, Paths: []string{}}
	for _, f := range files {
		if !strings.HasPrefix(f.Path, p.Dir+"/") || path.Clean(f.Path) != f.Path {
			return nil, fmt.Errorf("internal error: would write %s, outside %s", f.Path, p.Dir)
		}
		if path.Base(f.Path) != parser.ManifestFile {
			if _, err := fs.Stat(fsys, f.Path); err == nil || !errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("%s exists already", f.Path)
			}
		}
		res.Paths = append(res.Paths, f.Path)
	}
	if _, err := Load(guard.OverlayFS(snap, files)); err != nil {
		return nil, fmt.Errorf("the library with the new sample doesn't load: %v", err)
	}
	res.Files = files
	return res, nil
}

// NewParserRequest is a new, human-made parser.
type NewParserRequest struct {
	// Platform, SoftwareVersion and Command are the parser's identity, as
	// its manifest writes them; the folders are derived from them (IDFor).
	// Platform must equal an existing platform's platform.yaml exactly; a
	// platform with no folder yet gets one.
	Platform        string
	SoftwareVersion string
	Command         string
	// Template is template.ttp. It must compile with Sandbox.
	Template string
	// Created is when the parser was made, written as provenance.created
	// (RFC 3339, UTC, to the second). Required.
	Created time.Time
}

// NewParserResult is the outcome of NewParser: the files to write.
type NewParserResult struct {
	Kind          string `json:"kind"`
	FormatVersion int    `json:"format_version"`
	LibraryID     string `json:"library_id"`
	// LibraryDigest is the digest of the library the engine read, before
	// the files are written.
	LibraryDigest string `json:"library_digest"`
	// Parser is the new parser folder.
	Parser string `json:"parser"`
	// NewPlatform is true when the platform folder is new: Files then
	// holds its platform.yaml.
	NewPlatform bool `json:"new_platform"`
	// Paths are the files' paths, library-relative and sorted.
	Paths []string `json:"files"`
	// Files are the files to write, all new.
	Files []parser.File `json:"-"`
}

// NewParser is a person step (PersonSteps): never offer it over MCP.
//
// NewParser returns the files that create a new parser in the library at
// the root of fsys, for the caller to write; it reads only and never
// writes: manifest.yaml (provenance.generator human, created, no stamp,
// acceptance or samples) and template.ttp, plus platform.yaml when the
// platform is new.
//
// It refuses (an error, and no result) an identity field with no folder
// name, a parser that exists already (under any spelling that cleans to
// its folder), a platform whose platform.yaml names it otherwise, and a
// template that is empty, isn't UTF-8, holds NUL or doesn't compile with
// Sandbox. The library must load cleanly, before (a broken library returns
// its *parser.LoadError) and with the new files, which also refuses a
// software version that collides with another after cleanup.
func NewParser(fsys fs.FS, req *NewParserRequest) (*NewParserResult, error) {
	if req == nil {
		return nil, errors.New("no parser to create")
	}
	if req.Created.IsZero() {
		return nil, errors.New("created is missing: when was the parser made?")
	}
	for _, f := range [3][2]string{{"platform", req.Platform}, {"software_version", req.SoftwareVersion}, {"command", req.Command}} {
		if err := parser.NoControl(f[0], f[1]); err != nil {
			return nil, err
		}
	}
	id, err := IDFor(req.Platform, req.SoftwareVersion, req.Command)
	if err != nil {
		return nil, err
	}
	if err := checkTemplate(req.Template); err != nil {
		return nil, err
	}
	snap, digest, err := snapshot(fsys)
	if err != nil {
		return nil, err
	}
	lib, err := Load(snap)
	if err != nil {
		return nil, err
	}
	dir := id.ParserDir()
	if _, err := fs.Stat(snap, dir); err == nil {
		return nil, fmt.Errorf("a parser %s exists already", dir)
	}
	res := &NewParserResult{Kind: KindParserNew, FormatVersion: parser.ResultFormatVersion, LibraryID: lib.Config.ID, LibraryDigest: digest, Parser: dir, Paths: []string{}}
	var files []parser.File
	var plat *Platform
	for _, pl := range lib.Platforms {
		if pl.Dir == id.Platform {
			plat = pl
		}
	}
	if plat != nil {
		if plat.Config.Platform != req.Platform {
			return nil, fmt.Errorf("platform %q doesn't match %s, which says %q", req.Platform, path.Join(plat.Dir, PlatformFile), plat.Config.Platform)
		}
	} else {
		if _, err := fs.Stat(snap, id.Platform); err == nil {
			return nil, fmt.Errorf("%s exists but is not a platform folder", id.Platform)
		}
		data, err := encodeManifest(&PlatformConfig{Platform: req.Platform})
		if err != nil {
			return nil, err
		}
		if pc, err := ParsePlatformConfig(data); err != nil || pc.Platform != req.Platform {
			return nil, fmt.Errorf("platform %q can't be written as a %s", req.Platform, PlatformFile)
		}
		res.NewPlatform = true
		files = append(files, parser.File{Path: path.Join(id.Platform, PlatformFile), Data: data})
	}
	m := parser.Manifest{
		FormatVersion:   parser.FormatVersion,
		Platform:        req.Platform,
		SoftwareVersion: req.SoftwareVersion,
		Command:         req.Command,
		CommandStem:     id.CommandStem,
		Provenance:      parser.Provenance{Generator: parser.GeneratorHuman, Created: parser.AcceptedTime(req.Created)},
	}
	var node yaml.Node
	if err := node.Encode(&m); err != nil {
		return nil, err
	}
	// created is written plain, as StampManifest writes accepted.
	if c := nodeValue(nodeValue(&node, "provenance"), "created"); c != nil {
		c.Tag, c.Style = "!!timestamp", 0
	}
	manifest, err := encodeManifest(&node)
	if err != nil {
		return nil, err
	}
	if back, err := parser.ParseManifest(manifest); err != nil {
		return nil, fmt.Errorf("the manifest doesn't validate: %w", err)
	} else if back.Platform != m.Platform || back.SoftwareVersion != m.SoftwareVersion || back.Command != m.Command || back.Provenance.Created != m.Provenance.Created {
		return nil, errors.New("internal error: the manifest doesn't load as the manifest wanted")
	}
	files = append(files,
		parser.File{Path: path.Join(dir, parser.ManifestFile), Data: manifest},
		parser.File{Path: path.Join(dir, parser.TemplateFile), Data: []byte(req.Template)})
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })

	after, err := Load(guard.OverlayFS(snap, files))
	if err != nil {
		return nil, fmt.Errorf("the library with the new parser doesn't load: %v", err)
	}
	found := false
	for _, p := range after.Parsers {
		found = found || p.Dir == dir
	}
	if !found {
		return nil, fmt.Errorf("internal error: the new parser %s doesn't load", dir)
	}
	for _, f := range files {
		res.Paths = append(res.Paths, f.Path)
	}
	res.Files = files
	return res, nil
}

// checkTemplate refuses a template that is empty, isn't UTF-8, holds NUL,
// or doesn't compile with Sandbox.
func checkTemplate(text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("the template is empty")
	}
	if !utf8.ValidString(text) {
		return errors.New("the template is not valid UTF-8")
	}
	if strings.IndexByte(text, 0) >= 0 {
		return errors.New("the template holds a NUL byte")
	}
	if _, err := gottp.CompileTemplateWithOptions(text, &gottp.CompileOptions{Sandbox: true}); err != nil {
		return fmt.Errorf("the template doesn't compile (Sandbox): %w", err)
	}
	return nil
}
