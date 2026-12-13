package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
	"gopkg.in/yaml.v3"
)

// identity is a parser's identity in its manifest: a single-command
// parser's Command, or a multi-input parser's Name and Inputs (input name
// to full command) in its place.
type identity struct {
	Platform, SoftwareVersion, Command string
	Name                               string
	Inputs                             map[string]string
}

// multiInput reports whether id is a multi-input parser's.
func (id identity) multiInput() bool { return id.Name != "" }

// title is the command, or a multi-input parser's name.
func (id identity) title() string {
	if id.multiInput() {
		return id.Name
	}
	return id.Command
}

// sameParser reports whether id and o name the same parser: platform,
// software version and command (or name). The inputs are not compared.
func (id identity) sameParser(o identity) bool {
	return id.Platform == o.Platform && id.SoftwareVersion == o.SoftwareVersion && id.Command == o.Command && id.Name == o.Name
}

func (id identity) dir() (string, error) {
	what := "command"
	if id.multiInput() {
		what = "name"
	}
	parts := []string{parser.CleanName(id.Platform), parser.CleanName(id.SoftwareVersion), parser.CleanName(id.title())}
	for i, w := range []string{"platform", "software_version", what} {
		if parts[i] == "" {
			return "", fmt.Errorf("%s %q has no letter or digit, so it names no folder", w, []string{id.Platform, id.SoftwareVersion, id.title()}[i])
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
// An existing parser (old) keeps its samples' entries and its sensitive
// tags, and gets the sensitive tags given that it doesn't have yet (see
// addOnlySensitive); its schema stays when no schema is given. Its
// manifest is edited in place (editManifest), so comments and key order
// stay.
func buildFiles(old *parser.Parser, dir string, id identity, prov parser.Provenance, template string, schema *string, sensitive map[string]string) ([]parser.File, error) {
	stem := parser.CleanName(id.title())
	want := parser.Manifest{FormatVersion: parser.FormatVersion, Platform: id.Platform, SoftwareVersion: id.SoftwareVersion, Command: id.Command, CommandStem: stem, Provenance: prov, Sensitive: sensitive}
	if id.multiInput() {
		want.FormatVersion, want.Name, want.Inputs = parser.MultiInputFormatVersion, id.Name, id.Inputs
	}
	var data []byte
	if old != nil && old.Bound() && schema != nil {
		return nil, fmt.Errorf("parser %s is bound to a standard YANG model (%s): it has no schema.yang of its own, so a schema can't be saved for it. Save the template alone", old.Dir, parser.BindingList(old.Manifest.Binding))
	}
	if old != nil {
		// A binding to a standard model is kept as it is: save_parser
		// never writes one.
		want.Binding = old.Manifest.Binding
		want.Samples = old.Manifest.Samples
		want.Sensitive = mergedSensitive(old.Manifest.Sensitive, sensitive)
		var err error
		if data, err = editManifest(old.ManifestData, prov, sensitive); err != nil {
			return nil, err
		}
	} else {
		if len(want.Sensitive) == 0 {
			want.Sensitive = nil
		}
		var err error
		if data, err = encodeYAML(&want); err != nil {
			return nil, err
		}
	}
	back, err := parser.ParseManifest(data)
	if err != nil {
		return nil, fmt.Errorf("the manifest doesn't validate: %w", err)
	}
	if len(want.Sensitive) == 0 {
		want.Sensitive = nil
	}
	if len(back.Sensitive) == 0 {
		back.Sensitive = nil
	}
	if !reflect.DeepEqual(*back, want) {
		return nil, errors.New("internal error: the edited manifest doesn't load as the manifest wanted")
	}
	// The samples' entries are evidence: never changed.
	if old != nil && !reflect.DeepEqual(back.Samples, old.Manifest.Samples) {
		return nil, errors.New("internal error: the manifest's sample entries would change")
	}
	files := []parser.File{{Path: path.Join(dir, parser.TemplateFile), Data: []byte(template)}}
	if schema != nil {
		files = append(files, parser.File{Path: path.Join(dir, parser.SchemaFile), Data: []byte(*schema)})
	}
	files = append(files, parser.File{Path: path.Join(dir, parser.ManifestFile), Data: data})
	return files, nil
}

func encodeYAML(v any) ([]byte, error) {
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

// editManifest returns manifest.yaml data with provenance replaced by prov
// and the sensitive tags in add that it doesn't have yet added, editing
// the YAML node tree as parser.StampManifest does: every other key keeps
// its value, place and comments. Only provenance's own content is written
// anew (the old provenance is in prov.Previous).
func editManifest(data []byte, prov parser.Provenance, add map[string]string) ([]byte, error) {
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
	if v := mappingValue(root, "provenance"); v != nil {
		pn.HeadComment, pn.LineComment, pn.FootComment = v.HeadComment, v.LineComment, v.FootComment
		*v = pn
	} else {
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "provenance"}, &pn)
	}
	if len(add) > 0 {
		sens := mappingValue(root, "sensitive")
		if sens == nil {
			sens = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "sensitive"}, sens)
		}
		if sens.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s: sensitive is not a mapping", parser.ManifestFile)
		}
		sens.Style = 0
		for _, k := range sortedKeysOf(add) {
			if mappingValue(sens, k) != nil {
				continue
			}
			sens.Content = append(sens.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: add[k]})
		}
	}
	return encodeYAML(&doc)
}

// dropSampleEntries returns manifest.yaml data without the samples' entries
// named, editing the YAML node tree.
func dropSampleEntries(data []byte, names []string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", parser.ManifestFile, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, fmt.Errorf("%s is not a mapping", parser.ManifestFile)
	}
	samples := mappingValue(doc.Content[0], "samples")
	if samples == nil || samples.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s has no samples mapping", parser.ManifestFile)
	}
	drop := map[string]bool{}
	for _, n := range names {
		drop[n] = true
	}
	var kept []*yaml.Node
	for i := 0; i+1 < len(samples.Content); i += 2 {
		if !drop[samples.Content[i].Value] {
			kept = append(kept, samples.Content[i], samples.Content[i+1])
		}
	}
	samples.Content = kept
	if len(kept) == 0 {
		samples.Style = yaml.FlowStyle
	}
	return encodeYAML(&doc)
}

// mappingValue returns the value of key in mapping m, or nil.
func mappingValue(m *yaml.Node, key string) *yaml.Node {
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

// addOnlySensitive refuses sensitive tags (given) that would do more than
// add to the existing ones (old): a tag of kind none, a tag left out
// (removed) or a tag of another kind. Taking a tag away loosens the guard,
// which is a person's step. nil given keeps the existing tags.
func addOnlySensitive(old, given map[string]string) error {
	if given == nil {
		return nil
	}
	var why []string
	for _, k := range sortedKeysOf(given) {
		if given[k] == parser.SensitiveNone && old[k] != parser.SensitiveNone {
			why = append(why, fmt.Sprintf("%s: none", k))
		}
	}
	for _, k := range sortedKeysOf(old) {
		switch v, ok := given[k]; {
		case !ok:
			why = append(why, fmt.Sprintf("%s: left out (removed)", k))
		case v != old[k]:
			// The kinds aren't quoted: "secret" next to a value reads as
			// a secret line to the guard.
			why = append(why, fmt.Sprintf("%s: another kind than its tag has", k))
		}
	}
	if len(why) > 0 {
		return fmt.Errorf("save_parser can only add sensitive tags, and refuses: %s. Tagging a variable none, removing a tag or changing its kind is a person's step: give every existing tag as it is (or leave sensitive out to keep them)", strings.Join(why, "; "))
	}
	return nil
}

// mergedSensitive is old with the tags of add it doesn't have.
func mergedSensitive(old, add map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range old {
		out[k] = v
	}
	for k, v := range add {
		if _, ok := out[k]; !ok {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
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
	SoftwareVersion  string            `json:"software_version,omitempty" jsonschema:"the software version, or unknown; may be left out with template_number"`
	Command          string            `json:"command,omitempty" jsonschema:"a single-command parser's full command, with no alias expansion; give command, or name and inputs"`
	Name             string            `json:"name,omitempty" jsonschema:"a multi-input parser's name, in place of command; give it with inputs"`
	Inputs           map[string]string `json:"inputs,omitempty" jsonschema:"a multi-input parser's inputs: input name to the full command its capture comes from, at least two, each a different command (more captures of the same command are more sample sets, not more inputs); an existing parser's inputs can't be changed here"`
	Template         string            `json:"template" jsonschema:"template.ttp"`
	Schema           *string           `json:"schema,omitempty" jsonschema:"schema.yang; left out, an existing schema stays as it is"`
	Sensitive        map[string]string `json:"sensitive,omitempty" jsonschema:"the manifest's sensitive tags: variable path to finding kind (or none); left out, existing tags stay"`
	ModelID          string            `json:"model_id,omitempty" jsonschema:"the model that generated the template"`
	ModelVersion     string            `json:"model_version,omitempty" jsonschema:"the model's version"`
	GeneratorVersion string            `json:"generator_version,omitempty" jsonschema:"the generator or prompt version"`
	TemplateNumber   int               `json:"template_number,omitempty" jsonschema:"in a library arranged by command: the number of the command's template to save over (platform + command + number); the change is for every software version whose version list names it. With software_version too, that version must use it"`
	NewNumber        bool              `json:"new_number,omitempty" jsonschema:"save a change to a template or schema revision other software versions share as a new number for this software version only, whether or not it would hold for them; the shared one stays as it was for every other version (the answer to a refused shared change)"`
}

type saveResult struct {
	// Changed are the files written (or that would have been), sorted.
	Changed []string `json:"changed"`
	// Check is the parser's check as saved (or as it would have been).
	// It is left out (see Withheld) whenever the saved parser needs a
	// person's approval, which a template saved over MCP always does (a
	// writing server never anonymizes).
	Check   *parser.CheckResult `json:"check,omitempty"`
	Created bool                `json:"created"`
	// Failures are the check's parser-level failures (of the template and
	// schema), and Samples each sample's status: unapproved when Check is
	// withheld, with no pass or fail.
	Failures      []parser.Failure `json:"failures"`
	FormatVersion int              `json:"format_version"`
	Kind          string           `json:"kind"`
	LibraryDigest string           `json:"library_digest,omitempty"`
	LibraryID     string           `json:"library_id"`
	Path          string           `json:"path"`
	// PreviousRecorded is true when an existing parser's provenance was
	// kept as provenance.previous.
	PreviousRecorded bool `json:"previous_recorded"`
	// Reasons say why the save was refused.
	Reasons   []string     `json:"reasons"`
	Samples   []saveSample `json:"samples"`
	Saved     bool         `json:"saved"`
	Unchanged []string     `json:"unchanged"`
	// Withheld says why Check is left out.
	Withheld string `json:"withheld,omitempty"`
	// WarningCount is the number of the check's gate 1 warnings (of the
	// template: the LLM's own), and PassedWithWarnings is Saved with at
	// least one: a save with warnings isn't finished.
	WarningCount       int  `json:"warning_count"`
	PassedWithWarnings bool `json:"passed_with_warnings"`
}

type saveSample struct {
	Sample string `json:"sample"`
	Status string `json:"status"`
}

// withheldCheck is saveResult.Withheld.
const withheldCheck = "The check's failure reports and sample results are not returned, and each sample is reported unapproved: the saved template was generated and no person has approved it, so nothing built from the parser's samples is returned over MCP until a person approves it (gottp approve). The parser-level failures are returned."

// SaveWithheldMessage is all save_parser says when it refuses, before any
// gate runs, to save over a parser whose samples MCP withholds.
const SaveWithheldMessage = "save_parser refused, nothing was written: this parser's samples are not returned over MCP (the sample guard blocks them, or its current template was generated, by a model or the heuristic generator, and no person has approved it), so it can't be saved over: being saved or refused would tell what they hold. A person can review the parser and approve it (gottp approve) or accept safe values (gottp guard accept). A new parser can be saved."

// SaveInputsMessage is save_parser's refusal to change an existing
// multi-input parser's inputs (add, remove or rename one, or change its
// command): that changes what its stored sample sets mean, so it is a
// person's step. The parser's path follows it.
const SaveInputsMessage = "save_parser refused, nothing was written: it can't change a multi-input parser's inputs (add, remove or rename one, or change its command), because that changes what its stored sample sets mean. Give its inputs exactly as its manifest has them. Changing them is a person's step: a person edits the manifest and the sample sets together, or makes a new parser (gottp parser new). The parser:"

// SaveGateMessage is all save_parser says when it refuses because a gate
// fails on a sample: no sample, count, status or reason.
const SaveGateMessage = "save_parser refused, nothing was written: a gate fails on a sample. A person can run gottp test on the parser to see which."

// SaveLockedMessage is all save_parser says when another writer holds the
// library's write lock: who holds it is for the person (the gottp command
// says, naming the lock file).
const SaveLockedMessage = "save_parser refused, nothing was written: another gottp command is writing the library (it holds the library's write lock, .gottp.lock). Try again when it has finished. If none is running, the lock is stale: a person can run gottp info on the library to see who held it and how to clear it."

// SaveLockFailedMessage is all save_parser says when it can't take the
// library's write lock for any other reason than another writer holding it
// (a folder it can't write to, for one).
const SaveLockFailedMessage = "save_parser refused, nothing was written: it can't take the library's write lock (.gottp.lock at the library's top). A person can run a gottp command that writes the library to see why."

// LockHeldError is the error Options.Lock returns when another writer
// holds the library's write lock; any other error is a lock it couldn't
// take.
type LockHeldError struct{ Err error }

func (e *LockHeldError) Error() string { return e.Err.Error() }
func (e *LockHeldError) Unwrap() error { return e.Err }

func (s *server) saveParser(ctx context.Context, in saveInput) (*reply, error) {
	lim := limitsOf(ctx)
	if err := checkSize("template", &in.Template); err != nil {
		return nil, err
	}
	if err := checkSize("schema", in.Schema); err != nil {
		return nil, err
	}
	if s.opts.Lock != nil {
		// Before the library is read: the checks below and the write are
		// one step for every other writer.
		release, err := s.opts.Lock(s.opts.Root)
		var held *LockHeldError
		if errors.As(err, &held) {
			return nil, failf(nil, "%s", SaveLockedMessage)
		}
		if err != nil {
			return nil, failf(nil, "%s", SaveLockFailedMessage)
		}
		defer release()
	}
	switch {
	case in.Command != "" && (in.Name != "" || in.Inputs != nil):
		return nil, failf(nil, "give command (a single-command parser) or name and inputs (a multi-input parser), not both")
	case in.Command == "" && in.Name == "":
		return nil, failf(nil, "give command (a single-command parser), or name and inputs (a multi-input parser)")
	case in.Name != "" && len(in.Inputs) == 0:
		return nil, failf(nil, "a multi-input parser needs its inputs: input name to the full command its capture comes from, at least two")
	}
	disk, err := readTree(s.opts.Root)
	if err != nil {
		return nil, failf(nil, "can't read the library: %v", err)
	}
	if in.TemplateNumber != 0 {
		// Addressed by platform + command + number: saved through a
		// software version that uses the template.
		sv, err := templateVersion(disk, in)
		if err != nil {
			return nil, failf(nil, "%v", err)
		}
		in.SoftwareVersion = sv
	} else if in.SoftwareVersion == "" {
		return nil, failf(nil, "give software_version, or template_number")
	}
	id := identity{Platform: in.Platform, SoftwareVersion: in.SoftwareVersion, Command: in.Command, Name: in.Name, Inputs: in.Inputs}
	dir, err := id.dir()
	if err != nil {
		return nil, failf(nil, "%v", err)
	}
	raw := disk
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
	// One read of the library: the withheld check, the gates and the
	// reply all see the same bytes.
	v, err := s.viewOf(disk, lim)
	if err != nil {
		return nil, err
	}
	// The parser is read and drafted as a parser folder of the view;
	// the files written are the library's own (library.Writeback).
	raw = v.raw
	var old *parser.Parser
	if _, ok := raw[path.Join(dir, parser.ManifestFile)]; ok {
		if old, err = parser.Load(raw, dir); err != nil {
			return nil, failf(raw, "the parser at %s doesn't load, so it can't be replaced: %v", dir, err)
		}
		// Before anything is judged against its samples: a save over a
		// parser whose samples MCP withholds would tell, by being saved
		// or refused, what they hold.
		// Judged on raw, the read the gates run on.
		if s.withholdsSamples(v, dir) {
			return nil, failf(nil, "%s", SaveWithheldMessage)
		}
		// Nor over a template or revision it shares with a software
		// version whose samples MCP withholds: the shared-change rule
		// checks the change against them.
		for _, o := range sharers(disk, dir) {
			if s.withholdsSamples(v, o) {
				return nil, failf(nil, "%s", SaveWithheldMessage)
			}
		}
		if !identityOf(old.Manifest).sameParser(id) {
			return nil, failf(raw, "the parser at %s is for %q %q %q, not this one", dir, old.Manifest.Platform, old.Manifest.SoftwareVersion, old.Manifest.Title())
		}
		if old.Manifest.MultiInput() && !maps.Equal(old.Manifest.Inputs, id.Inputs) {
			return nil, failf(nil, "%s %s.", SaveInputsMessage, dir)
		}
	} else if _, ok := raw[dir]; ok {
		return nil, failf(raw, "%s exists but holds no %s", dir, parser.ManifestFile)
	}
	var previous *parser.Provenance
	var oldTags map[string]string
	if old != nil {
		previous = &old.Manifest.Provenance
		oldTags = old.Manifest.Sensitive
	}
	if err := addOnlySensitive(oldTags, in.Sensitive); err != nil {
		return nil, failf(nil, "%v", err)
	}
	created := s.opts.Now().UTC().Format(time.RFC3339)
	files, err := buildFiles(old, dir, id, draftProvenance(provenanceInput{ModelID: in.ModelID, ModelVersion: in.ModelVersion, GeneratorVersion: in.GeneratorVersion}, created, previous), in.Template, in.Schema, in.Sensitive)
	if err != nil {
		return nil, failf(raw, "%v", err)
	}
	out := &saveResult{Changed: []string{}, Created: old == nil, Failures: []parser.Failure{}, FormatVersion: parser.ResultFormatVersion, Kind: KindSave, Path: dir, PreviousRecorded: previous != nil, Reasons: []string{}, Samples: []saveSample{}, Unchanged: []string{}}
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

	// The gates, on the library as it would be. A gate failing on a
	// sample is reported in one fixed message: which sample, how many
	// failures and why would say what the samples hold.
	after := overlay(raw, files)
	wopts := library.WritebackOptions{NewNumber: in.NewNumber}
	realFiles, err := library.Writeback(disk, files, wopts)
	if err != nil {
		return nil, sharedFail(raw, err)
	}
	afterLib := overlay(disk, realFiles)
	reasons, sampleFails, err := gateReasons(after, afterLib, dir, lim, v.modules)
	if lim.Exceeded() {
		return nil, failf(nil, "%s", s.limitMessage())
	}
	if err != nil && !sampleFails {
		return nil, failf(after, "%v", err)
	}
	if sampleFails {
		return nil, failf(nil, "%s", SaveGateMessage)
	}
	out.Reasons = reasons

	// What the LLM sees is the parser's check on its view of the library
	// as it would be.
	shown := overlay(v.fsys, files)
	r := &reply{payload: out, fsys: shown, stored: v.fsys}
	if p, err := v.load(shown, dir); err == nil {
		if c, err := p.Check(); err == nil {
			c.SetLibrary(v.id, "")
			out.Failures = c.Failures
			out.WarningCount = len(c.Warnings)
			// The parser-level failures are the draft's.
			r.llm = append(r.llm, "/failures")
			if s.needsApproval(p) != "" {
				// No pass or fail: a sample's status would say
				// whether the draft's output equals its approved
				// output.
				out.Withheld = withheldCheck
				for _, sr := range c.Samples {
					out.Samples = append(out.Samples, saveSample{Sample: sr.Sample, Status: parser.StatusUnapproved})
				}
			} else {
				for _, sr := range c.Samples {
					out.Samples = append(out.Samples, saveSample{Sample: sr.Sample, Status: sr.Status})
				}
				out.Check = c
				r.llm = append(r.llm, draftCheckPointers("/check", c, in.Schema != nil)...)
				if old != nil {
					// The check carries the parser's samples: scan them
					// through the stored parser.
					r.sources = []string{dir}
				}
			}
		}
	}
	out.LibraryID = v.id
	if len(reasons) > 0 {
		r.refused = true
		r.message = "save_parser refused, nothing was written: " + strings.Join(reasons, "; ")
		return r, nil
	}

	// The reply is guarded before anything is written: a save whose reply
	// the guard would block is refused.
	out.Saved = true
	out.PassedWithWarnings = out.WarningCount > 0
	if d, err := library.Digest(afterLib); err == nil {
		out.LibraryDigest = s.keyedDigest(d)
	}
	if s.wouldBlock(r, lim) {
		out.Saved, out.LibraryDigest, out.PassedWithWarnings = false, "", false
		r.blockNote = "save_parser refused, nothing was written: the sample guard blocks its reply."
		return r, nil
	}
	if len(write) > 0 {
		realWrite, err := library.Writeback(disk, write, wopts)
		if err != nil {
			return nil, sharedFail(raw, err)
		}
		if err := s.safeTargets(disk, dir, realWrite); err != nil {
			return nil, failf(raw, "%v", err)
		}
		if err := s.opts.Write(s.opts.Root, realWrite); err != nil {
			return nil, failf(raw, "writing %s: %v", dir, err)
		}
	}
	return r, nil
}

// gateReasons says why the parser at dir in fsys may not be saved: gate 1
// or gate 2 fails on any of its samples (sampleFails, with no reason
// given), or (with no samples) its template doesn't compile or its schema
// doesn't validate, or the library would no longer load. A compare
// mismatch or an unapproved sample doesn't stop it.
func gateReasons(fsys, lib fs.FS, dir string, lim *parser.Limits, modules []fs.FS) (reasons []string, sampleFails bool, err error) {
	p, err := parser.Load(fsys, dir)
	if err != nil {
		return []string{fmt.Sprintf("the parser doesn't load: %v", err)}, false, nil
	}
	p.Limits = lim
	p.StandardModules = modules
	c, err := p.Check()
	if err != nil {
		return nil, len(p.Samples) > 0, err
	}
	for _, sr := range c.Samples {
		if !sr.Gate1.Passed || (sr.Gate2 != nil && !sr.Gate2.Passed) {
			return nil, true, nil
		}
	}
	if len(p.Samples) > 0 && len(c.Failures) > 0 {
		// A parser-level failure fails every sample.
		return nil, true, nil
	}
	for _, f := range c.Failures {
		if f.Rule == parser.RuleNoSamples && len(p.Samples) == 0 {
			continue
		}
		reasons = append(reasons, fmt.Sprintf("%s: %s", f.Rule, f.Message))
	}
	if _, err := library.Load(lib); err != nil {
		var le *parser.LoadError
		if errors.As(err, &le) {
			for _, pr := range le.Problems {
				reasons = append(reasons, "the library would not load: "+pr.Error())
			}
		} else {
			reasons = append(reasons, "the library would not load: "+err.Error())
		}
	}
	return reasons, false, nil
}

// withholdsSamples reports whether MCP withholds the samples of the stored
// parser at dir: read_parser would return them only blocked, by the
// approval rule or by the sample guard through the stored parser. It is
// judged on v, the same read of the library as the data it protects.
func (s *server) withholdsSamples(v *view, dir string) bool {
	id, err := parseID(dir)
	if err != nil {
		return true
	}
	r, err := s.readParserIn(v, id)
	if err != nil {
		return true
	}
	return s.wouldBlock(r, v.lim)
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
	// A save repoints its own software version's list only: another
	// version's is never written over MCP.
	own := parts[0] + "/" + library.VersionsDir + "/" + parts[1] + ".yaml"
	for _, f := range files {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) {
			return fmt.Errorf("refusing to write %s: not inside the library", f.Path)
		}
		if fp := strings.Split(f.Path, "/"); len(fp) == 3 && fp[1] == library.VersionsDir && f.Path != own {
			return fmt.Errorf("refusing to write %s: save_parser changes only %s's version list", f.Path, dir)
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

// templateVersion is the software version a save addressed by template
// number goes through: in.SoftwareVersion, which must use the template,
// else the one known version that does (more than one, or only unknown,
// needs software_version).
func templateVersion(disk fstest.MapFS, in saveInput) (string, error) {
	title := in.Command
	if in.Name != "" {
		title = in.Name
	}
	ref := library.TemplateRef{Platform: parser.CleanName(in.Platform), CommandStem: parser.CleanName(title), Number: in.TemplateNumber}
	lib, err := library.Load(disk)
	if lib == nil {
		return "", fmt.Errorf("the library doesn't load: %v", err)
	}
	users := lib.Users(ref)
	if len(users) == 0 {
		return "", fmt.Errorf("no version list names template %d of %s (%s)", in.TemplateNumber, ref.CommandStem, ref.Path())
	}
	if in.SoftwareVersion != "" {
		want := ref.Platform + "/" + parser.CleanName(in.SoftwareVersion) + "/" + ref.CommandStem
		if !slices.Contains(users, want) {
			return "", fmt.Errorf("software version %q doesn't use template %d of %s: %s do", in.SoftwareVersion, in.TemplateNumber, ref.CommandStem, strings.Join(users, ", "))
		}
		return in.SoftwareVersion, nil
	}
	// Without software_version: the one version that uses it, never
	// unknown.
	if len(users) > 1 {
		return "", fmt.Errorf("template %d of %s is used by %s: give software_version, the one the save is for", in.TemplateNumber, ref.CommandStem, strings.Join(users, ", "))
	}
	if strings.Split(users[0], "/")[1] == parser.UnknownSoftwareVersion {
		return "", fmt.Errorf("template %d of %s is used by %s alone: give software_version unknown to save through it", in.TemplateNumber, ref.CommandStem, users[0])
	}
	for _, p := range lib.Parsers {
		if p.Dir == users[0] {
			return p.Manifest.SoftwareVersion, nil
		}
	}
	return "", fmt.Errorf("internal error: no parser %s", users[0])
}

// sharers are the other parsers that share the template or revision of
// the parser at dir.
func sharers(disk fstest.MapFS, dir string) []string {
	lib, _ := library.Load(disk)
	if lib == nil {
		return nil
	}
	t, sch, ok := lib.Pointer(dir)
	if !ok {
		return nil
	}
	parts := strings.Split(dir, "/")
	set := map[string]bool{}
	for _, u := range lib.Users(library.TemplateRef{Platform: parts[0], CommandStem: parts[2], Number: t}) {
		set[u] = true
	}
	for _, u := range lib.RevisionUsers(parts[0], parts[2], sch) {
		set[u] = true
	}
	delete(set, dir)
	return slices.Sorted(maps.Keys(set))
}

// sharedFail is save_parser's refusal for a write error: the shared-change
// rule's names each software version the change may not reach and why
// (never a sample).
func sharedFail(raw fs.FS, err error) error {
	var se *library.SharedChangeError
	if errors.As(err, &se) {
		why := map[string][]string{}
		for _, f := range se.Failing {
			why[f.Parser] = append(why[f.Parser], f.Reason)
		}
		var parts []string
		for _, p := range se.FailingParsers() {
			parts = append(parts, fmt.Sprintf("%s (%s)", p, strings.Join(why[p], "; ")))
		}
		return failf(nil, "save_parser refused, nothing was written: %s %s shared with other software versions, and the change may not reach %s. A change to a shared template or schema revision lands for every software version that uses it only when each has samples, none fails or changes its output unapproved, and the template's provenance stays (a save over MCP always changes it). Pass new_number: true to save it as a new number for this software version only, which leaves the shared one as it is for the others", strings.Join(se.Changed, " and "), map[bool]string{true: "is", false: "are"}[len(se.Changed) == 1], strings.Join(parts, ", "))
	}
	return failf(raw, "%v", err)
}
