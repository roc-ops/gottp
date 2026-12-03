package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
	"gopkg.in/yaml.v3"
)

// identity is a parser's identity in its manifest.
type identity struct {
	Platform, SoftwareVersion, Command string
}

func (id identity) dir() (string, error) {
	parts := []string{parser.CleanName(id.Platform), parser.CleanName(id.SoftwareVersion), parser.CleanName(id.Command)}
	for i, what := range []string{"platform", "software_version", "command"} {
		if parts[i] == "" {
			return "", fmt.Errorf("%s %q has no letter or digit, so it names no folder", what, []string{id.Platform, id.SoftwareVersion, id.Command}[i])
		}
	}
	return path.Join(parts...), nil
}

// provenanceInput is the model provenance save_parser records.
type provenanceInput struct {
	ModelID, ModelVersion, GeneratorVersion string
}

// draftProvenance is the provenance of a template the LLM wrote: generator
// model, checked against the latest template allowlist, strictly. It keeps
// the earlier revision's provenance as previous. A template saved over MCP
// is never stamped or approved: gottp_version and accepted are a person's.
func draftProvenance(in provenanceInput, created string, previous *parser.Provenance) parser.Provenance {
	v := parser.LatestAllowlistVersion()
	p := parser.Provenance{
		Generator:        parser.GeneratorModel,
		ModelID:          in.ModelID,
		ModelVersion:     in.ModelVersion,
		GeneratorVersion: in.GeneratorVersion,
		Created:          created,
		AllowlistVersion: &v,
	}
	if previous != nil {
		prev := *previous
		p.Previous = &prev
	}
	return p
}

// savedFiles are the only files save_parser writes, in a parser folder.
var savedFiles = map[string]bool{parser.TemplateFile: true, parser.SchemaFile: true, parser.ManifestFile: true}

// buildFiles returns the files that make a parser of the template (and
// schema) in dir: template.ttp, schema.yang when given, and manifest.yaml.
// An existing parser (old) keeps its samples' entries, and its sensitive
// tags unless new ones are given; its schema stays when no schema is given.
func buildFiles(old *parser.Parser, dir string, id identity, prov parser.Provenance, template string, schema *string, sensitive map[string]string) ([]parser.File, error) {
	stem := parser.CleanName(id.Command)
	m := parser.Manifest{FormatVersion: parser.FormatVersion, Platform: id.Platform, SoftwareVersion: id.SoftwareVersion, Command: id.Command, CommandStem: stem, Provenance: prov}
	if old != nil {
		m.Samples = old.Manifest.Samples
		m.Sensitive = old.Manifest.Sensitive
	}
	if sensitive != nil {
		m.Sensitive = sensitive
		if len(sensitive) == 0 {
			m.Sensitive = nil
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&m); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	back, err := parser.ParseManifest(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("the manifest doesn't validate: %w", err)
	}
	// The samples' entries are evidence: never changed.
	if old != nil && !reflect.DeepEqual(back.Samples, old.Manifest.Samples) {
		return nil, errors.New("internal error: the manifest's sample entries would change")
	}
	files := []parser.File{{Path: path.Join(dir, parser.TemplateFile), Data: []byte(template)}}
	if schema != nil {
		files = append(files, parser.File{Path: path.Join(dir, parser.SchemaFile), Data: []byte(*schema)})
	}
	files = append(files, parser.File{Path: path.Join(dir, parser.ManifestFile), Data: buf.Bytes()})
	return files, nil
}

// overlay returns base (nil for an empty folder) with files over it.
func overlay(base fs.FS, files []parser.File) fs.FS {
	if base == nil {
		base = fstest.MapFS{}
	}
	return guard.OverlayFS(base, files)
}

// --- save_parser ---

type saveInput struct {
	Platform         string            `json:"platform" jsonschema:"the platform, exactly as its platform.yaml says it"`
	SoftwareVersion  string            `json:"software_version" jsonschema:"the software version, or unknown"`
	Command          string            `json:"command" jsonschema:"the full command, with no alias expansion"`
	Template         string            `json:"template" jsonschema:"template.ttp"`
	Schema           *string           `json:"schema,omitempty" jsonschema:"schema.yang; left out, an existing schema stays as it is"`
	Sensitive        map[string]string `json:"sensitive,omitempty" jsonschema:"the manifest's sensitive tags: variable path to finding kind (or none); left out, existing tags stay"`
	ModelID          string            `json:"model_id,omitempty" jsonschema:"the model that generated the template"`
	ModelVersion     string            `json:"model_version,omitempty" jsonschema:"the model's version"`
	GeneratorVersion string            `json:"generator_version,omitempty" jsonschema:"the generator or prompt version"`
}

type saveResult struct {
	// Changed are the files written (or that would have been), sorted.
	Changed []string `json:"changed"`
	// Check is the parser's check as saved (or as it would have been).
	Check         *parser.CheckResult `json:"check"`
	Created       bool                `json:"created"`
	FormatVersion int                 `json:"format_version"`
	Kind          string              `json:"kind"`
	LibraryDigest string              `json:"library_digest,omitempty"`
	LibraryID     string              `json:"library_id"`
	Path          string              `json:"path"`
	// PreviousRecorded is true when an existing parser's provenance was
	// kept as provenance.previous.
	PreviousRecorded bool `json:"previous_recorded"`
	// Reasons say why the save was refused.
	Reasons   []string `json:"reasons"`
	Saved     bool     `json:"saved"`
	Unchanged []string `json:"unchanged"`
}

func (s *server) saveParser(_ context.Context, in saveInput) (*reply, error) {
	id := identity{Platform: in.Platform, SoftwareVersion: in.SoftwareVersion, Command: in.Command}
	dir, err := id.dir()
	if err != nil {
		return nil, failf(nil, "%v", err)
	}
	raw, err := readTree(s.opts.Root)
	if err != nil {
		return nil, failf(nil, "can't read the library: %v", err)
	}
	// The platform must exist: platform.yaml is a person's.
	platDir := strings.Split(dir, "/")[0]
	pf, ok := raw[path.Join(platDir, library.PlatformFile)]
	if !ok {
		return nil, failf(raw, "no platform folder %s with a %s in the library; a person creates platforms", platDir, library.PlatformFile)
	}
	pc, err := library.ParsePlatformConfig(pf.Data)
	if err != nil {
		return nil, failf(raw, "%s: %v", path.Join(platDir, library.PlatformFile), err)
	}
	if pc.Platform != in.Platform {
		return nil, failf(raw, "platform %q doesn't match %s, which says %q", in.Platform, path.Join(platDir, library.PlatformFile), pc.Platform)
	}
	var old *parser.Parser
	if _, ok := raw[path.Join(dir, parser.ManifestFile)]; ok {
		if old, err = parser.Load(raw, dir); err != nil {
			return nil, failf(raw, "the parser at %s doesn't load, so it can't be replaced: %v", dir, err)
		}
		if identityOf(old.Manifest) != id {
			return nil, failf(raw, "the parser at %s is for %q %q %q, not this one", dir, old.Manifest.Platform, old.Manifest.SoftwareVersion, old.Manifest.Command)
		}
	} else if _, ok := raw[dir]; ok {
		return nil, failf(raw, "%s exists but holds no %s", dir, parser.ManifestFile)
	}
	var previous *parser.Provenance
	if old != nil {
		previous = &old.Manifest.Provenance
	}
	created := s.opts.Now().UTC().Format(time.RFC3339)
	files, err := buildFiles(old, dir, id, draftProvenance(provenanceInput{ModelID: in.ModelID, ModelVersion: in.ModelVersion, GeneratorVersion: in.GeneratorVersion}, created, previous), in.Template, in.Schema, in.Sensitive)
	if err != nil {
		return nil, failf(raw, "%v", err)
	}
	out := &saveResult{Changed: []string{}, Created: old == nil, FormatVersion: parser.ResultFormatVersion, Kind: KindSave, Path: dir, PreviousRecorded: previous != nil, Reasons: []string{}, Unchanged: []string{}}
	var write []parser.File
	for _, f := range files {
		if !savedFiles[path.Base(f.Path)] || path.Dir(f.Path) != dir {
			return nil, fmt.Errorf("internal error: save_parser would write %s", f.Path)
		}
		if cur, ok := raw[f.Path]; ok && bytes.Equal(cur.Data, f.Data) {
			out.Unchanged = append(out.Unchanged, f.Path)
			continue
		}
		write = append(write, f)
		out.Changed = append(out.Changed, f.Path)
	}

	sort.Strings(out.Changed)
	sort.Strings(out.Unchanged)

	// The gates, on the library as it would be.
	after := overlay(raw, files)
	reasons, err := gateReasons(after, dir)
	if err != nil {
		return nil, failf(after, "%v", err)
	}
	out.Reasons = reasons

	// What the LLM sees is the parser's check on its view of the library
	// as it would be: the anonymized copy with --anonymize.
	v, err := s.readView()
	if err != nil {
		return nil, err
	}
	shown := overlay(v.fsys, files)
	if p, err := parser.Load(shown, dir); err == nil {
		if c, err := p.Check(); err == nil {
			c.SetLibrary(v.id, "")
			out.Check = c
		}
	}
	out.LibraryID = v.id
	r := &reply{payload: out, fsys: shown}
	if len(reasons) > 0 {
		r.refused = true
		r.message = "save_parser refused, nothing was written: " + strings.Join(reasons, "; ")
		if out.Check != nil {
			r.llm = draftCheckPointers("/check", out.Check, in.Schema != nil)
		}
		return r, nil
	}

	if len(write) > 0 {
		if err := s.safeTargets(raw, dir, write); err != nil {
			return nil, failf(raw, "%v", err)
		}
		if err := s.opts.Write(s.opts.Root, write); err != nil {
			return nil, failf(raw, "writing %s: %v", dir, err)
		}
	}
	out.Saved = true
	if d, err := library.Digest(os.DirFS(s.opts.Root)); err == nil {
		out.LibraryDigest = d
	}
	return r, nil
}

// gateReasons says why the parser at dir in fsys may not be saved: gate 1
// or gate 2 fails on any of its samples, or (with no samples) its template
// doesn't compile or its schema doesn't validate, or the library would no
// longer load. A compare mismatch or an unapproved sample doesn't stop it.
func gateReasons(fsys fs.FS, dir string) ([]string, error) {
	var reasons []string
	p, err := parser.Load(fsys, dir)
	if err != nil {
		return []string{fmt.Sprintf("the parser doesn't load: %v", err)}, nil
	}
	c, err := p.Check()
	if err != nil {
		return nil, err
	}
	for _, f := range c.Failures {
		if f.Rule == parser.RuleNoSamples && len(p.Samples) == 0 {
			continue
		}
		reasons = append(reasons, fmt.Sprintf("%s: %s", f.Rule, f.Message))
	}
	for _, sr := range c.Samples {
		if !sr.Gate1.Passed {
			reasons = append(reasons, fmt.Sprintf("sample %s fails gate 1 (%d failure(s))", sr.Sample, len(sr.Gate1.Failures)))
		}
		if sr.Gate2 != nil && !sr.Gate2.Passed {
			reasons = append(reasons, fmt.Sprintf("sample %s fails gate 2 (%d failure(s))", sr.Sample, len(sr.Gate2.Failures)))
		}
	}
	if _, err := library.Load(fsys); err != nil {
		var le *parser.LoadError
		if errors.As(err, &le) {
			for _, pr := range le.Problems {
				reasons = append(reasons, "the library would not load: "+pr.Error())
			}
		} else {
			reasons = append(reasons, "the library would not load: "+err.Error())
		}
	}
	return reasons, nil
}

// safeTargets refuses to write through a symlink or outside the library, or
// over a file that changed since the library was read.
func (s *server) safeTargets(raw fstest.MapFS, dir string, files []parser.File) error {
	root, err := filepath.EvalSymlinks(s.opts.Root)
	if err != nil {
		return err
	}
	// Each folder from the platform down must be a real folder, or not
	// exist yet.
	parts := strings.Split(dir, "/")
	for i := range parts {
		p := filepath.Join(root, filepath.FromSlash(path.Join(parts[:i+1]...)))
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return err
		}
		if !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("refusing to write under %s: not a folder (symlinks are not followed)", p)
		}
	}
	for _, f := range files {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) {
			return fmt.Errorf("refusing to write %s: not inside the library", f.Path)
		}
		target := filepath.Join(root, filepath.FromSlash(f.Path))
		fi, err := os.Lstat(target)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if _, was := raw[f.Path]; was {
				return fmt.Errorf("%s was removed since the library was read; nothing was written", f.Path)
			}
			continue
		case err != nil:
			return err
		case !fi.Mode().IsRegular():
			return fmt.Errorf("refusing to replace %s: not a regular file", target)
		}
		cur, err := os.ReadFile(target)
		if err != nil {
			return err
		}
		if was, ok := raw[f.Path]; !ok || !bytes.Equal(was.Data, cur) {
			return fmt.Errorf("%s changed since the library was read; nothing was written", f.Path)
		}
	}
	return nil
}
