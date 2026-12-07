package library

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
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
	// BasedOn is set when the sample's software version had no version
	// list naming the command: the software version whose list the new or
	// extended one was started from (its based_on).
	BasedOn string `json:"based_on,omitempty"`
	// Tests are the checks of that software version's parsers on the
	// library with the files written, when its list was started or
	// extended: every command its list now names. Each parser's status is
	// pass, fail or unapproved (a parser with no sample of that version
	// fails: it has no samples).
	Tests []ParserStatus `json:"tests,omitempty"`
	// Notes are worth a person's look and change nothing: the deviation
	// modules a new software version inherits with a binding from its base
	// (a deviation describes one software version's differences, so check
	// it applies to the new one).
	Notes []string `json:"notes,omitempty"`
}

// ParserStatus is one parser's check, in brief.
type ParserStatus struct {
	Parser string `json:"parser"`
	// Status is StatusPass, StatusFail or StatusUnapproved (package
	// parser): fail when any sample fails or the parser has a
	// parser-level failure, else unapproved when any sample is.
	Status string `json:"status"`
}

// AddSampleOptions are AddSample's options.
type AddSampleOptions struct {
	// BasedOn names the software version (raw, or its folder) whose
	// version list a new one is started from, in place of the nearest by
	// natural sort.
	BasedOn string
	// YANGDirs is TestOptions.YANGDirs: module folders a person supplies
	// for the parsers bound to a standard YANG model, which the tests of
	// a new software version read. Never written.
	YANGDirs []fs.FS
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
func AddSample(fsys fs.FS, id ID, req *parser.AddSampleRequest, opts ...AddSampleOptions) (*AddSampleResult, error) {
	var o AddSampleOptions
	for _, x := range opts {
		if x.BasedOn != "" {
			o.BasedOn = x.BasedOn
		}
		o.YANGDirs = append(o.YANGDirs, x.YANGDirs...)
	}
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
	// A sample of another software version goes to that version's
	// parser of the command (ADR 0005: a sample's folder is its software
	// version). When that version's list doesn't name the command yet, it
	// is started (or extended) from the nearest software version's list
	// (seedVersion), and its parsers are tested.
	base := fs.FS(snap)
	var seeded []parser.File
	var basedOn, seededDir string
	if folder := parser.CleanName(req.SoftwareVersion); req.VersionSource != parser.VersionFromInput && folder != "" && folder != id.SoftwareVersion {
		tdir := id.Platform + "/" + folder + "/" + id.CommandStem
		var tp *parser.Parser
		for _, q := range lib.Parsers {
			if q.Dir == tdir {
				tp = q
			}
		}
		if tp == nil {
			if seeded, basedOn, err = lib.seedVersion(snap, p, folder, req.SoftwareVersion, o.BasedOn); err != nil {
				return nil, err
			}
			seededDir = id.Platform + "/" + folder
			base = guard.OverlayFS(snap, seeded)
			seededLib, err := Load(base)
			if err != nil {
				return nil, fmt.Errorf("the library with a parser for software version %s doesn't load: %v", req.SoftwareVersion, err)
			}
			for _, q := range seededLib.Parsers {
				if q.Dir == tdir {
					tp = q
				}
			}
			if tp == nil {
				return nil, fmt.Errorf("internal error: no parser %s for software version %s", tdir, req.SoftwareVersion)
			}
		}
		p = tp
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
	}
	real, err := Writeback(base, files)
	if err != nil {
		return nil, err
	}
	for _, sf := range seeded {
		if !slices.ContainsFunc(real, func(f parser.File) bool { return f.Path == sf.Path }) {
			real = append(real, sf)
		}
	}
	for _, f := range real {
		if !isLayoutDoc(f.Path) {
			if _, err := fs.Stat(fsys, f.Path); err == nil || !errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("%s exists already", f.Path)
			}
		}
		res.Paths = append(res.Paths, f.Path)
	}
	sort.Strings(res.Paths)
	after := guard.OverlayFS(snap, real)
	if _, err := Load(after); err != nil {
		return nil, fmt.Errorf("the library with the new sample doesn't load: %v", err)
	}
	res.Files = real
	if seededDir != "" {
		res.BasedOn = basedOn
		if res.Tests, err = versionTests(after, seededDir, o.YANGDirs); err != nil {
			return nil, err
		}
		res.Notes = inheritedDeviations(after, seededDir, basedOn, o.YANGDirs)
	}
	return res, nil
}

// versionTests checks the parsers of one software version folder
// ("<platform>/<software_version>") of the library at the root of fsys.
func versionTests(fsys fs.FS, vdir string, yangDirs []fs.FS) ([]ParserStatus, error) {
	t, err := Test(fsys, &TestOptions{Paths: []string{vdir}, YANGDirs: yangDirs})
	if err != nil {
		return nil, err
	}
	out := []ParserStatus{}
	for _, c := range t.Parsers {
		st := parser.StatusPass
		switch {
		case !c.Passed && (len(c.Failures) > 0 || slices.ContainsFunc(c.Samples, func(s parser.SampleResult) bool { return s.Status == parser.StatusFail })):
			st = parser.StatusFail
		case !c.Passed:
			st = parser.StatusUnapproved
		}
		out = append(out, ParserStatus{Parser: c.Parser.Path, Status: st})
	}
	return out, nil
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
	// Name and Inputs make a multi-input parser (format_version 2) in
	// place of Command: Name is the name a person chose, its cleaned form
	// the parser folder, and Inputs maps each input name (the sample name
	// rule) to its full command, at least two. Name may not clean to the
	// cleaned form of one of its own commands, and no two inputs may have
	// the same command once cleaned.
	Name   string
	Inputs map[string]string
	// Sample is the new parser's first sample set, unapproved, or nil
	// for none (a multi-input parser only; a single-command parser gets
	// its samples with AddSample).
	Sample *parser.AddSampleRequest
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
	// Sample is the first sample set's name, when one was given.
	Sample string `json:"sample,omitempty"`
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
// platform is new. With Name and Inputs in place of Command it makes a
// multi-input parser (format_version 2), and with Sample it also adds its
// first sample set, as (*parser.Parser).AddSample would, so the manifest
// lists it.
//
// It refuses (an error, and no result) an identity field with no folder
// name, a parser that exists already (under any spelling that cleans to
// its folder), a platform whose platform.yaml names it otherwise, and a
// template that is empty, isn't UTF-8, holds NUL or doesn't compile with
// Sandbox; for a multi-input parser also fewer than two inputs, a bad
// input name, two inputs with the same command once cleaned, a name that
// cleans to one of its own commands' cleaned form, and any sample set
// AddSample refuses. The library must load cleanly, before (a broken library returns
// its *parser.LoadError) and with the new files, which also refuses a
// software version that collides with another after cleanup.
func NewParser(fsys fs.FS, req *NewParserRequest) (*NewParserResult, error) {
	if req == nil {
		return nil, errors.New("no parser to create")
	}
	if req.Created.IsZero() {
		return nil, errors.New("created is missing: when was the parser made?")
	}
	multi := req.Name != "" || req.Inputs != nil
	title := req.Command
	switch {
	case multi && req.Command != "":
		return nil, errors.New("give a command (a single-command parser) or a name and inputs (a multi-input parser), not both")
	case multi && req.Name == "":
		return nil, errors.New("a multi-input parser needs a name: what the parser joins, such as \"interfaces with version\"")
	case multi && len(req.Inputs) < parser.MinInputs:
		return nil, fmt.Errorf("a multi-input parser declares at least %d inputs (name: command); %d given", parser.MinInputs, len(req.Inputs))
	case !multi && req.Sample != nil:
		return nil, errors.New("a first sample is for a multi-input parser: add a single-command parser's samples with sample add")
	case multi:
		title = req.Name
	}
	titleField := "command"
	if multi {
		titleField = "name"
	}
	for _, f := range [3][2]string{{"platform", req.Platform}, {"software_version", req.SoftwareVersion}, {titleField, title}} {
		if err := parser.NoControl(f[0], f[1]); err != nil {
			return nil, err
		}
	}
	if multi {
		if err := checkNewInputs(req.Name, req.Inputs); err != nil {
			return nil, err
		}
	}
	id, err := IDFor(req.Platform, req.SoftwareVersion, title)
	if err != nil {
		if multi {
			err = errors.New(strings.Replace(err.Error(), "command ", "name ", 1))
		}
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
	if _, err := fs.Stat(lib.View(), dir); err == nil {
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
	if multi {
		m.FormatVersion, m.Name, m.Inputs = parser.MultiInputFormatVersion, req.Name, req.Inputs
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
	} else if back.Platform != m.Platform || back.SoftwareVersion != m.SoftwareVersion || back.Command != m.Command || back.Name != m.Name || !maps.Equal(back.Inputs, m.Inputs) || back.Provenance.Created != m.Provenance.Created {
		return nil, errors.New("internal error: the manifest doesn't load as the manifest wanted")
	}
	files = append(files,
		parser.File{Path: path.Join(dir, parser.ManifestFile), Data: manifest},
		parser.File{Path: path.Join(dir, parser.TemplateFile), Data: []byte(req.Template)})
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })

	real, err := Writeback(snap, files)
	if err != nil {
		return nil, err
	}
	after, err := Load(guard.OverlayFS(snap, real))
	if err != nil {
		return nil, fmt.Errorf("the library with the new parser doesn't load: %v", err)
	}
	var made *parser.Parser
	for _, p := range after.Parsers {
		if p.Dir == dir {
			made = p
		}
	}
	if made == nil {
		return nil, fmt.Errorf("internal error: the new parser %s doesn't load", dir)
	}
	if req.Sample != nil {
		// The first sample set, added as AddSample adds one. A sample
		// goes in its own software version's parser (ADR 0005): one of
		// another software version (unknown, say) goes to that version's
		// parser of the new command, on the same template.
		base := guard.OverlayFS(snap, real)
		target := made
		var seeded []parser.File
		if folder := parser.CleanName(req.Sample.SoftwareVersion); req.Sample.VersionSource != parser.VersionFromInput && folder != "" && folder != id.SoftwareVersion {
			if seeded, _, err = after.seedVersion(base, made, folder, req.Sample.SoftwareVersion, ""); err != nil {
				return nil, fmt.Errorf("sample %s: %w", req.Sample.Name, err)
			}
			base = guard.OverlayFS(base, seeded)
			seededLib, err := Load(base)
			if err != nil {
				return nil, fmt.Errorf("the library with a parser for software version %s doesn't load: %v", req.Sample.SoftwareVersion, err)
			}
			target = nil
			for _, p := range seededLib.Parsers {
				if p.Dir == id.Platform+"/"+folder+"/"+id.CommandStem {
					target = p
				}
			}
			if target == nil {
				return nil, fmt.Errorf("internal error: no parser for software version %s", req.Sample.SoftwareVersion)
			}
		}
		sfiles, err := target.AddSample(req.Sample)
		if err != nil {
			return nil, fmt.Errorf("sample %s: %w", req.Sample.Name, err)
		}
		for _, f := range sfiles {
			if !strings.HasPrefix(f.Path, target.Dir+"/") || path.Clean(f.Path) != f.Path {
				return nil, fmt.Errorf("internal error: would write %s, outside %s", f.Path, target.Dir)
			}
		}
		more, err := Writeback(base, sfiles)
		if err != nil {
			return nil, err
		}
		byPath := map[string]int{}
		for i, f := range real {
			byPath[f.Path] = i
		}
		for _, f := range append(seeded, more...) {
			if i, ok := byPath[f.Path]; ok {
				real[i] = f
			} else {
				byPath[f.Path] = len(real)
				real = append(real, f)
			}
		}
		if _, err := Load(guard.OverlayFS(snap, real)); err != nil {
			return nil, fmt.Errorf("the library with the new parser and its sample doesn't load: %v", err)
		}
		res.Sample = req.Sample.Name
	}
	for _, f := range real {
		res.Paths = append(res.Paths, f.Path)
	}
	sort.Strings(res.Paths)
	res.Files = real
	return res, nil
}

// checkNewInputs checks a new multi-input parser's inputs: each name
// follows the sample name rule and each command names a folder and holds
// no control character, no two commands are one once cleaned, and the
// parser's name doesn't clean to one of its own commands' cleaned form
// (so it can't be taken for that command's single-command parser).
func checkNewInputs(name string, inputs map[string]string) error {
	stem := parser.CleanName(name)
	byCommand := map[string]string{}
	for _, in := range slices.Sorted(maps.Keys(inputs)) {
		cmd := inputs[in]
		if err := parser.CheckNewSampleName(in); err != nil {
			return errors.New(strings.Replace(err.Error(), "sample name", "input name", 1))
		}
		if err := parser.NoControl("input "+in+"'s command", cmd); err != nil {
			return err
		}
		c := parser.CleanName(cmd)
		if c == "" {
			return fmt.Errorf("input %s's command %q has no letter or digit", in, cmd)
		}
		if other, dup := byCommand[c]; dup {
			return fmt.Errorf("inputs %s and %s have the same command once cleaned (%q): each input is a different command", other, in, c)
		}
		byCommand[c] = in
		if c == stem {
			return fmt.Errorf("name %q cleans to %q, the cleaned form of its own input %s's command %q: choose a name that says what the parser joins, so it can't be taken for a single-command parser of %q", name, stem, in, cmd, cmd)
		}
	}
	return nil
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

// seedVersion returns the version list of software version sv (folder its
// cleaned form) naming p's command (#627, ADR 0005). A list that exists
// gets the command, pointing where its base version points. A new list
// is a copy of its base's: every pointer, never a file, with based_on
// naming it. The base is basedOn when given (a software version of the
// platform, raw or its folder), else the nearest software version by
// natural sort that has a list (lower first, then higher; never unknown),
// else p's. For an existing list's new command the base is the nearest
// one that names the command; with none, p's template and revision. It
// also returns the base's software version.
func (l *Library) seedVersion(snap fs.FS, p *parser.Parser, folder, sv, basedOn string) ([]parser.File, string, error) {
	ap := l.asm.parsers[p.Dir]
	if ap == nil {
		return nil, "", fmt.Errorf("internal error: %s wasn't put together", p.Dir)
	}
	var lists []*versionListFile
	for _, vl := range l.asm.lists {
		if vl.platform == ap.platform && vl.folder != folder {
			lists = append(lists, vl)
		}
	}
	sort.Slice(lists, func(i, j int) bool { return lists[i].folder < lists[j].folder })
	var given *versionListFile
	if basedOn == parser.UnknownSoftwareVersion {
		return nil, "", fmt.Errorf("--based-on %q: unknown is never a base: its samples are checked only in its own context (ADR 0004), so a known version's list never starts from it", basedOn)
	}
	if basedOn != "" {
		for _, vl := range lists {
			if vl.list.SoftwareVersion == basedOn || vl.folder == basedOn || vl.folder == parser.CleanName(basedOn) {
				given = vl
			}
		}
		if given == nil {
			return nil, "", fmt.Errorf("--based-on %q: no version list of that software version in %s/%s", basedOn, ap.platform, VersionsDir)
		}
	}
	// pick is basedOn's list, or the nearest list (of those has accepts).
	pick := func(has func(*versionListFile) bool) *versionListFile {
		if given != nil {
			return given
		}
		if sv == parser.UnknownSoftwareVersion {
			return nil
		}
		var lower, higher *versionListFile
		for _, vl := range lists {
			v := vl.list.SoftwareVersion
			if v == parser.UnknownSoftwareVersion || !has(vl) {
				continue
			}
			switch {
			case naturalLess(v, sv):
				if lower == nil || naturalLess(lower.list.SoftwareVersion, v) {
					lower = vl
				}
			case naturalLess(sv, v):
				if higher == nil || naturalLess(v, higher.list.SoftwareVersion) {
					higher = vl
				}
			}
		}
		if lower != nil {
			return lower
		}
		return higher
	}
	names := func(vl *versionListFile) bool { _, ok := vl.list.Commands[ap.stem]; return ok }
	// The command's pointer: where the base's list points, else where p
	// is (the parser the sample was given to).
	pointer := func(base *versionListFile) VersionCommand {
		if base != nil {
			if vc, ok := base.list.Commands[ap.stem]; ok {
				return vc
			}
		}
		return VersionCommand{Template: ap.template, Schema: ap.schema, Binding: ap.binding}
	}
	list := ap.platform + "/" + VersionsDir + "/" + folder + ".yaml"
	var vl *VersionList
	base := ""
	if data, err := fs.ReadFile(snap, list); err == nil {
		if vl, err = ParseVersionList(data); err != nil {
			return nil, "", fmt.Errorf("%s: %w", list, err)
		}
		if vl.SoftwareVersion != sv {
			return nil, "", fmt.Errorf("software_version %q and %q (in %s) both clean to %q (a collision after cleanup)", sv, vl.SoftwareVersion, list, folder)
		}
		from := pick(names)
		if vl.Commands == nil {
			vl.Commands = map[string]VersionCommand{}
		}
		vl.Commands[ap.stem] = pointer(from)
		if from != nil {
			base = from.list.SoftwareVersion
		} else {
			base = p.Manifest.SoftwareVersion
		}
	} else {
		from := pick(func(*versionListFile) bool { return true })
		vl = &VersionList{SoftwareVersion: sv, Commands: map[string]VersionCommand{}}
		if from != nil {
			vl.BasedOn = from.list.SoftwareVersion
			maps.Copy(vl.Commands, from.list.Commands)
		} else {
			vl.BasedOn = p.Manifest.SoftwareVersion
			maps.Copy(vl.Commands, l.asm.lists[ap.platform+"/"+ap.version].list.Commands)
		}
		if _, ok := vl.Commands[ap.stem]; !ok {
			// The base names no such command: the nearest that does.
			vl.Commands[ap.stem] = pointer(pick(names))
		}
		base = vl.BasedOn
	}
	data, err := encodeYAML(vl)
	if err != nil {
		return nil, "", err
	}
	return []parser.File{{Path: list, Data: data}}, base, nil
}

// inheritedDeviations notes, for each parser of the new software version
// folder vdir bound to a standard YANG model, the deviation modules its
// binding pins: inherited from basedOn, they may not apply to the new
// version. A pinned module that can't be read to tell is noted too.
func inheritedDeviations(fsys fs.FS, vdir, basedOn string, yangDirs []fs.FS) []string {
	lib, _ := Load(fsys)
	lib.SupplyModules(yangDirs...)
	var notes []string
	for _, p := range lib.Parsers {
		if !strings.HasPrefix(p.Dir, vdir+"/") || !p.Bound() {
			continue
		}
		var devs, unread []string
		for _, m := range parser.SortedBinding(p.Manifest.Binding) {
			text, err := parser.ReadStandardModule(p.StandardModules, m)
			if err != nil {
				unread = append(unread, m.String())
				continue
			}
			if h, err := moduleHeader(text, m); err == nil && len(h.deviates) > 0 {
				devs = append(devs, m.String())
			}
		}
		n, _ := lib.BindingOf(p.Dir)
		if len(devs) > 0 {
			notes = append(notes, fmt.Sprintf("%s inherits binding %d from %s, which pins the deviation module%s %s: a deviation describes one software version's differences, so check %s for %s too (if not, bind it with gottp schema bind)", p.Dir, n, basedOn, plural(len(devs), "", "s"), strings.Join(devs, ", "), plural(len(devs), "it applies", "they apply"), p.Manifest.SoftwareVersion))
		}
		if len(unread) > 0 {
			notes = append(notes, fmt.Sprintf("%s inherits binding %d from %s; %s can't be read (supply --yang-dir), so whether %s deviation modules for %s isn't known", p.Dir, n, basedOn, strings.Join(unread, ", "), plural(len(unread), "it is a", "they are"), p.Manifest.SoftwareVersion))
		}
	}
	sort.Strings(notes)
	return notes
}
