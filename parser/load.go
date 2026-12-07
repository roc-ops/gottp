package parser

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Parser is one loaded self-validating parser. Every path in it is relative
// to the root of the fs.FS it was loaded from.
type Parser struct {
	// Dir is the parser folder ("." for a standalone parser at the FS root).
	Dir      string
	Manifest Manifest
	// ManifestData is manifest.yaml as read, which Approve and
	// StampManifest edit.
	ManifestData []byte
	// Template is template.ttp.
	Template []byte
	// Schema is schema.yang, or nil when the parser has none.
	Schema []byte
	// Samples are sorted by name.
	Samples []Sample
	// Limits, when not nil, bound every parse p's methods run (see
	// Limits). Load leaves it nil.
	Limits *Limits
	// StandardModules are the module folders a parser bound to a standard
	// YANG model (Manifest.Binding) reads its pinned modules from, each
	// holding "<name>@<revision>.yang" files at its top, in order: a
	// module is taken from the first folder whose copy has the pinned
	// SHA-256. Load leaves it nil; a library sets its yang/ folder, and a
	// caller adds a folder a person supplies. They are read only, never
	// written, exported or copied.
	StandardModules []fs.FS
	// BindingRecord, set by a library for a parser bound to one of its
	// numbered bindings, lets the check tell a binding edited in place
	// since a sample's approval from a version repointed to another
	// binding or revision (RuleBindingChanged). Load leaves it nil.
	BindingRecord *BindingRecord

	// bundle, when set, replaces the standalone schema in gate 2
	// (CheckBundle).
	bundle *BundleSchema
}

// Sample is one sample with its approved output, if any.
//
// A single-command parser's sample is one file, samples/<name>.txt, held in
// Path and Text. A multi-input parser's sample is a set of captures, the
// folder samples/<name>/ (Path) holding one <input>.txt per declared input
// (Inputs); its Text is nil.
type Sample struct {
	// Name is the file (or folder) name without ".txt"; the key of its
	// manifest entry.
	Name string
	Path string
	Text []byte
	// Inputs are a multi-input parser's captures, one per declared input,
	// sorted by input name; nil for a single-command parser.
	Inputs []SampleInput
	Meta   SampleMeta
	// ExpectedPath and Expected are empty when the sample is unapproved.
	ExpectedPath string
	Expected     []byte
	// VersionEvidencePath and VersionEvidence are empty when the sample has
	// no version evidence file (including when its version evidence is one
	// of its own captures: SampleMeta.VersionInput).
	VersionEvidencePath string
	VersionEvidence     []byte
}

// SampleInput is one capture of a multi-input parser's sample:
// samples/<sample>/<input>.txt.
type SampleInput struct {
	// Input is the input's name, a key of Manifest.Inputs.
	Input string
	Path  string
	Text  []byte
}

// Files returns the paths of s's sample text: its one file, or each of
// its captures.
func (s *Sample) Files() []string {
	if s.Inputs == nil {
		return []string{s.Path}
	}
	out := make([]string, len(s.Inputs))
	for i, in := range s.Inputs {
		out[i] = in.Path
	}
	return out
}

// Parser folder file and folder names.
const (
	ManifestFile = "manifest.yaml"
	TemplateFile = "template.ttp"
	SchemaFile   = "schema.yang"
	GuardFile    = "guard.yaml"
	SamplesDir   = "samples"
	ExpectedDir  = "expected"
	EvidenceDir  = "evidence"
)

// LockFile is the library's write lock: the file, at the top of a library,
// that the gottp command holds while it writes the library, so two writers
// never interleave. It is a dotfile, so the loader, the library digest and
// a zip export leave it out, and the sample guard skips it at the top of
// the library. The root module never writes it.
const LockFile = ".gottp.lock"

// Ignored reports whether the loader skips a file or folder name: dotfiles
// and dot folders (such as .git) anywhere, and *.md files anywhere.
func Ignored(name string, isDir bool) bool {
	return strings.HasPrefix(name, ".") || (!isDir && strings.HasSuffix(name, ".md"))
}

// Load loads the parser folder dir of fsys ("." for the root). On any
// problem it returns a nil Parser and a *LoadError listing every problem,
// each naming its file.
func Load(fsys fs.FS, dir string) (*Parser, error) {
	l := &loader{fsys: fsys, dir: path.Clean(dir)}
	p := l.load()
	if len(l.problems) > 0 {
		sort.SliceStable(l.problems, func(i, j int) bool { return l.problems[i].Path < l.problems[j].Path })
		return nil, &LoadError{Problems: l.problems}
	}
	return p, nil
}

type loader struct {
	fsys     fs.FS
	dir      string
	problems []*Problem
}

func (l *loader) join(rel string) string {
	if rel == "" || rel == "." {
		return l.dir
	}
	if l.dir == "." {
		return rel
	}
	return l.dir + "/" + rel
}

func (l *loader) fail(p string, format string, args ...any) {
	l.problems = append(l.problems, &Problem{Path: p, Message: fmt.Sprintf(format, args...)})
}

// entries lists a parser-relative folder, leaving out ignored names and
// reporting entries that are neither folders nor regular files.
func (l *loader) entries(rel string) []fs.DirEntry {
	ents, err := fs.ReadDir(l.fsys, l.join(rel))
	if err != nil {
		l.fail(l.join(rel), "cannot read folder: %v", err)
		return nil
	}
	var out []fs.DirEntry
	for _, e := range ents {
		if Ignored(e.Name(), e.IsDir()) && (e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Type().IsRegular()) {
			continue
		}
		if !e.IsDir() && !e.Type().IsRegular() {
			l.fail(l.join(path.Join(rel, e.Name())), "not a regular file (symlinks and special files are not allowed)")
			continue
		}
		out = append(out, e)
	}
	return out
}

func (l *loader) read(rel string) []byte {
	b, err := fs.ReadFile(l.fsys, l.join(rel))
	if err != nil {
		l.fail(l.join(rel), "cannot read: %v", err)
		return nil
	}
	return b
}

func (l *loader) load() *Parser {
	if _, err := fs.Stat(l.fsys, l.dir); err != nil {
		l.fail(l.dir, "cannot read folder: %v", err)
		return nil
	}
	var hasManifest, hasTemplate, hasSchema, hasSamples bool
	expected := map[string]bool{} // sample name -> present
	evidence := map[string]bool{} // parser-relative path -> present
	for _, e := range l.entries(".") {
		name := e.Name()
		switch {
		case !e.IsDir() && name == ManifestFile:
			hasManifest = true
		case !e.IsDir() && name == TemplateFile:
			hasTemplate = true
		case !e.IsDir() && name == SchemaFile:
			hasSchema = true
		case !e.IsDir() && name == GuardFile:
		case e.IsDir() && name == SamplesDir:
			hasSamples = true
		case e.IsDir() && name == ExpectedDir:
			l.subfolder(ExpectedDir, ".json", "an approved output must be expected/<sample name>.json", expected)
		case e.IsDir() && name == EvidenceDir:
			l.subfolder(EvidenceDir, ".txt", "version evidence must be evidence/<name>.txt", evidence)
		case e.IsDir():
			l.fail(l.join(name), "unexpected folder in a parser folder (expected %s, %s, %s)", SamplesDir, ExpectedDir, EvidenceDir)
		default:
			l.fail(l.join(name), "unexpected file in a parser folder (expected %s, %s, %s, %s)", ManifestFile, TemplateFile, SchemaFile, GuardFile)
		}
	}
	// The manifest says how samples are laid out: a file per sample, or a
	// folder of captures per sample for a multi-input parser.
	var m *Manifest
	var mPath string
	var mData []byte
	if hasManifest {
		mPath = l.join(ManifestFile)
		mData = l.read(ManifestFile)
		var err error
		if m, err = ParseManifest(mData); err != nil {
			l.fail(mPath, "%v", err)
		}
	}
	layout := FormatVersion
	if m != nil {
		layout = m.FormatVersion
	} else if mData != nil {
		layout = peekFormatVersion(mData)
	}
	samples := map[string]bool{} // sample name -> present
	sets := map[string]bool{}    // sample folder name -> present
	if hasSamples {
		switch layout {
		case FormatVersion:
			l.subfolder(SamplesDir, ".txt", "a sample must be samples/<name>.txt", samples)
		case MultiInputFormatVersion:
			l.sampleSets(sets)
		}
		// Any other format version has no layout this gottp knows; the
		// manifest's own problem says so.
	}
	sampleRef := func(name string) string {
		if layout == MultiInputFormatVersion {
			return SamplesDir + "/" + name + "/"
		}
		return SamplesDir + "/" + name + ".txt"
	}
	knownLayout := layout == FormatVersion || layout == MultiInputFormatVersion
	for name := range expected {
		if knownLayout && !samples[name] && !sets[name] {
			l.fail(l.join(ExpectedDir+"/"+name+".json"), "approved output has no sample %s", sampleRef(name))
		}
	}
	if !hasTemplate {
		l.fail(l.join(TemplateFile), "missing: every parser folder needs a template")
	}
	if !hasManifest {
		l.fail(l.join(ManifestFile), "missing: every parser folder needs a manifest")
		return nil
	}
	if m == nil {
		return nil
	}

	if want := CleanName(m.Title()); m.CommandStem != want {
		if m.MultiInput() {
			l.fail(mPath, "command_stem %q should be %q, the cleaned form of name %q", m.CommandStem, want, m.Name)
		} else {
			l.fail(mPath, "command_stem %q should be %q, the cleaned form of command %q", m.CommandStem, want, m.Command)
		}
	}
	p := &Parser{Dir: l.dir, Manifest: *m, ManifestData: mData}
	if hasSchema && len(m.Binding) > 0 {
		l.fail(mPath, "binding is set, and the folder has %s: a parser has its own inferred schema or a binding to a standard YANG model, never both. Remove one", SchemaFile)
	}
	referenced := map[string]bool{}
	for _, name := range sortedKeys(m.Samples) {
		meta := m.Samples[name]
		if !samples[name] && !sets[name] {
			l.fail(mPath, "samples.%s: %s not found", name, l.join(strings.TrimSuffix(sampleRef(name), "/")))
			continue
		}
		if (meta.VersionSource == VersionFromEvidence || meta.VersionSource == VersionFromInput) && meta.SoftwareVersion != m.SoftwareVersion {
			l.fail(mPath, "samples.%s: confirmed software_version %q disagrees with the parser's software_version %q", name, meta.SoftwareVersion, m.SoftwareVersion)
		}
		var s Sample
		if m.MultiInput() {
			s = Sample{Name: name, Path: l.join(SamplesDir + "/" + name), Meta: meta}
			s.Inputs = l.captures(name, m)
		} else {
			s = Sample{Name: name, Path: l.join(SamplesDir + "/" + name + ".txt"), Meta: meta}
			s.Text = l.read(SamplesDir + "/" + name + ".txt")
		}
		if expected[name] {
			s.ExpectedPath = l.join(ExpectedDir + "/" + name + ".json")
			s.Expected = l.read(ExpectedDir + "/" + name + ".json")
		}
		if ev := meta.VersionEvidence; ev != "" {
			referenced[ev] = true
			if !evidence[ev] {
				l.fail(mPath, "samples.%s: version evidence %s not found", name, l.join(ev))
			} else {
				s.VersionEvidencePath = l.join(ev)
				s.VersionEvidence = l.read(ev)
			}
		}
		p.Samples = append(p.Samples, s)
	}
	for name := range samples {
		if _, ok := m.Samples[name]; !ok {
			l.fail(l.join(SamplesDir+"/"+name+".txt"), "sample has no entry under samples in %s", ManifestFile)
		}
	}
	for name := range sets {
		if _, ok := m.Samples[name]; !ok {
			l.fail(l.join(SamplesDir+"/"+name), "sample has no entry under samples in %s", ManifestFile)
		}
	}
	for ev := range evidence {
		if !referenced[ev] {
			l.fail(l.join(ev), "version evidence not referenced by any sample's version_evidence in %s", ManifestFile)
		}
	}
	if hasTemplate {
		p.Template = l.read(TemplateFile)
	}
	if hasSchema {
		p.Schema = l.read(SchemaFile)
	}
	return p
}

// peekFormatVersion reads format_version from a manifest that doesn't pass
// ParseManifest, to tell how its samples are laid out: FormatVersion when
// it can't be read or is missing, and 0 (no known layout) when it is
// quoted.
func peekFormatVersion(data []byte) int {
	if FormatVersionQuoted(data) {
		return 0 // no layout: the manifest's own problem says so
	}
	var v struct {
		FormatVersion int `yaml:"format_version"`
	}
	if yaml.Unmarshal(data, &v) != nil {
		return FormatVersion
	}
	if v.FormatVersion == 0 {
		return FormatVersion
	}
	return v.FormatVersion
}

// sampleSets records the sample folders of a multi-input parser's samples/
// in found, by name. A file there is a problem.
func (l *loader) sampleSets(found map[string]bool) {
	for _, e := range l.entries(SamplesDir) {
		rel := SamplesDir + "/" + e.Name()
		if !e.IsDir() {
			l.fail(l.join(rel), "unexpected file: a multi-input parser's sample is a folder samples/<name>/ holding one <input>.txt per declared input")
			continue
		}
		found[e.Name()] = true
	}
}

// captures reads the captures of the multi-input sample name: exactly one
// samples/<name>/<input>.txt per input m declares. A missing or extra
// capture is a problem.
func (l *loader) captures(name string, m *Manifest) []SampleInput {
	dir := SamplesDir + "/" + name
	have := map[string]bool{}
	for _, e := range l.entries(dir) {
		rel := dir + "/" + e.Name()
		stem, ok := strings.CutSuffix(e.Name(), ".txt")
		switch {
		case e.IsDir():
			l.fail(l.join(rel), "unexpected folder: a sample folder holds one <input>.txt per declared input (%s)", strings.Join(m.InputNames(), ", "))
		case !ok || stem == "":
			l.fail(l.join(rel), "unexpected file: a sample folder holds one <input>.txt per declared input (%s)", strings.Join(m.InputNames(), ", "))
		case m.Inputs[stem] == "":
			l.fail(l.join(rel), "capture of no declared input: the parser's inputs are %s", strings.Join(m.InputNames(), ", "))
		default:
			have[stem] = true
		}
	}
	out := []SampleInput{}
	for _, in := range m.InputNames() {
		rel := dir + "/" + in + ".txt"
		if !have[in] {
			l.fail(l.join(rel), "missing: every sample has a capture of every declared input (a command that printed nothing is an empty capture, listed under the sample's expect_empty)")
			continue
		}
		out = append(out, SampleInput{Input: in, Path: l.join(rel), Text: l.read(rel)})
	}
	return out
}

// subfolder records the files of samples/, expected/ or evidence/ in found:
// by name without ext for samples and expected, by parser-relative path for
// evidence.
func (l *loader) subfolder(dir, ext, rule string, found map[string]bool) {
	for _, e := range l.entries(dir) {
		rel := dir + "/" + e.Name()
		if e.IsDir() {
			l.fail(l.join(rel), "unexpected folder: %s", rule)
			continue
		}
		stem, ok := strings.CutSuffix(e.Name(), ext)
		if !ok || stem == "" {
			l.fail(l.join(rel), "unexpected file: %s", rule)
			continue
		}
		if dir == EvidenceDir {
			found[rel] = true
		} else {
			found[stem] = true
		}
	}
}
