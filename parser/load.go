package parser

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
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

	// bundle, when set, replaces the standalone schema in gate 2
	// (CheckBundle).
	bundle *BundleSchema
}

// Sample is one sample with its approved output, if any.
type Sample struct {
	// Name is the file name without ".txt"; the key of its manifest entry.
	Name string
	Path string
	Text []byte
	Meta SampleMeta
	// ExpectedPath and Expected are empty when the sample is unapproved.
	ExpectedPath string
	Expected     []byte
	// VersionEvidencePath and VersionEvidence are empty when the sample has
	// no version evidence.
	VersionEvidencePath string
	VersionEvidence     []byte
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
	var hasManifest, hasTemplate, hasSchema bool
	samples := map[string]bool{}  // sample name -> present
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
			l.subfolder(SamplesDir, ".txt", "a sample must be samples/<name>.txt", samples)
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
	for name := range expected {
		if !samples[name] {
			l.fail(l.join(ExpectedDir+"/"+name+".json"), "approved output has no sample %s", SamplesDir+"/"+name+".txt")
		}
	}
	if !hasTemplate {
		l.fail(l.join(TemplateFile), "missing: every parser folder needs a template")
	}
	if !hasManifest {
		l.fail(l.join(ManifestFile), "missing: every parser folder needs a manifest")
		return nil
	}
	mPath := l.join(ManifestFile)
	mData := l.read(ManifestFile)
	m, err := ParseManifest(mData)
	if err != nil {
		l.fail(mPath, "%v", err)
		return nil
	}

	if want := CleanName(m.Command); m.CommandStem != want {
		l.fail(mPath, "command_stem %q should be %q, the cleaned form of command %q", m.CommandStem, want, m.Command)
	}
	p := &Parser{Dir: l.dir, Manifest: *m, ManifestData: mData}
	referenced := map[string]bool{}
	for _, name := range sortedKeys(m.Samples) {
		meta := m.Samples[name]
		if !samples[name] {
			l.fail(mPath, "samples.%s: %s not found", name, l.join(SamplesDir+"/"+name+".txt"))
			continue
		}
		if meta.VersionSource == VersionFromEvidence && meta.SoftwareVersion != m.SoftwareVersion {
			l.fail(mPath, "samples.%s: confirmed software_version %q disagrees with the parser's software_version %q", name, meta.SoftwareVersion, m.SoftwareVersion)
		}
		s := Sample{Name: name, Path: l.join(SamplesDir + "/" + name + ".txt"), Meta: meta}
		s.Text = l.read(SamplesDir + "/" + name + ".txt")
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
