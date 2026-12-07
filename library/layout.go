package library

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"

	"github.com/roc-ops/gottp/internal/strictyaml"
	"github.com/roc-ops/gottp/parser"
)

// Folder and file names of a platform arranged by command (ADR 0005):
//
//	<platform>/platform.yaml
//	<platform>/versions/<software_version>.yaml       the version list
//	<platform>/commands/<command_stem>/command.yaml
//	<platform>/commands/<command_stem>/templates.yaml
//	<platform>/commands/<command_stem>/templates/<n>.ttp
//	<platform>/commands/<command_stem>/schema.yaml     optional
//	<platform>/commands/<command_stem>/schema/<n>.yang
//	<platform>/commands/<command_stem>/bindings.yaml   optional
//	<platform>/commands/<command_stem>/guard.yaml      optional
//	<platform>/commands/<command_stem>/samples/<software_version>/<name>.txt
//	<platform>/commands/<command_stem>/expected/<software_version>/<name>.json
//	<platform>/commands/<command_stem>/evidence/<software_version>/<file>.txt
//	yang/<module>@<revision>.yang                      standard modules, optional
const (
	CommandsDir   = "commands"
	VersionsDir   = "versions"
	CommandFile   = "command.yaml"
	TemplatesFile = "templates.yaml"
	// RevisionsFile is a command's schema.yaml: its revisions'
	// publication records.
	RevisionsFile = "schema.yaml"
	TemplatesDir  = "templates"
	SchemaDir     = "schema"
	// BindingsFile is a command's bindings.yaml: its numbered bindings to
	// standard YANG models.
	BindingsFile = "bindings.yaml"
	// YANGDir is the library's folder of standard YANG modules (#633),
	// at the top of the library: freely licensed modules a binding pins,
	// each "<module>@<revision>.yang". It is covered by the library digest
	// and scanned by the sample guard like any other file.
	YANGDir = "yang"
)

// BindingsConfig is a command folder's bindings.yaml: its numbered
// bindings to standard YANG models (#633). A binding is a list of the
// modules of one schema context, each pinned by name, revision and
// SHA-256. A binding number never changes once written: a change is a new
// number, so no software version moves that the change didn't name.
type BindingsConfig struct {
	Bindings map[int]Binding `yaml:"bindings"`
}

// Binding is one numbered binding of bindings.yaml.
type Binding struct {
	// Modules are the pinned modules, sorted by name: the model, every
	// module it imports or includes, and any deviation module.
	Modules []parser.StandardModule `yaml:"modules"`
}

// ParseBindingsConfig strictly decodes bindings.yaml.
func ParseBindingsConfig(data []byte) (*BindingsConfig, error) {
	var c BindingsConfig
	if err := strictyaml.Decode(data, &c); err != nil {
		return nil, err
	}
	for _, n := range sortedNumbers(c.Bindings) {
		if n < 1 {
			return nil, fmt.Errorf("bindings.%d: a binding number is 1 or more", n)
		}
		if len(c.Bindings[n].Modules) == 0 {
			return nil, fmt.Errorf("bindings.%d.modules is empty: a binding pins at least one module", n)
		}
		if err := parser.ValidateBinding(fmt.Sprintf("bindings.%d.modules", n), c.Bindings[n].Modules); err != nil {
			return nil, err
		}
	}
	return &c, nil
}

// CommandConfig is a command folder's command.yaml: what the command is,
// its sensitive tags, and the metadata of each of its samples, by software
// version folder and then by sample name. Fields are declared in sorted
// order so a written file has sorted keys.
//
// A single-command parser has Command; a multi-input parser has Name and
// Inputs in its place, as a parser's manifest does.
type CommandConfig struct {
	Command     string            `yaml:"command,omitempty"`
	CommandStem string            `yaml:"command_stem"`
	Inputs      map[string]string `yaml:"inputs,omitempty"`
	Name        string            `yaml:"name,omitempty"`
	// Samples maps a software version folder (the cleaned form of each of
	// its samples' software_version) to that version's samples, by name.
	Samples   map[string]map[string]parser.SampleMeta `yaml:"samples,omitempty"`
	Sensitive map[string]string                       `yaml:"sensitive,omitempty"`
}

// MultiInput reports whether c is a multi-input parser's command.yaml.
func (c *CommandConfig) MultiInput() bool { return c.Name != "" || c.Inputs != nil }

// ParseCommandConfig strictly decodes command.yaml. The fields it shares
// with a parser's manifest are checked when each software version's
// parser is put together.
func ParseCommandConfig(data []byte) (*CommandConfig, error) {
	var c CommandConfig
	if err := strictyaml.Decode(data, &c); err != nil {
		return nil, err
	}
	if c.CommandStem == "" {
		return nil, fmt.Errorf("command_stem is missing")
	}
	if c.MultiInput() && c.Command != "" {
		return nil, fmt.Errorf("command is set, but a multi-input parser has a name and inputs in its place: write each command under inputs")
	}
	if !c.MultiInput() && c.Command == "" {
		return nil, fmt.Errorf("command is missing (a multi-input parser has a name and inputs in its place)")
	}
	return &c, nil
}

// TemplatesConfig is a command folder's templates.yaml: one entry per
// templates/<n>.ttp, by number.
type TemplatesConfig struct {
	Templates map[int]TemplateEntry `yaml:"templates"`
}

// TemplateEntry is one template's entry in templates.yaml.
type TemplateEntry struct {
	// Provenance is how and when the template was made, as a parser's
	// manifest records it.
	Provenance parser.Provenance `yaml:"provenance"`
	// Schema is the number of the schema revision the template fills
	// (schema/<n>.yang); 0 (absent) when it fills none, as a template
	// bound to a standard YANG model, or one with no schema, does.
	Schema int `yaml:"schema,omitempty"`
}

// ParseTemplatesConfig strictly decodes templates.yaml.
func ParseTemplatesConfig(data []byte) (*TemplatesConfig, error) {
	var c TemplatesConfig
	if err := strictyaml.Decode(data, &c); err != nil {
		return nil, err
	}
	for _, n := range sortedNumbers(c.Templates) {
		if n < 1 {
			return nil, fmt.Errorf("templates.%d: a template number is 1 or more", n)
		}
		if s := c.Templates[n].Schema; s < 0 {
			return nil, fmt.Errorf("templates.%d.schema %d: a revision number is 1 or more", n, s)
		}
	}
	return &c, nil
}

// RevisionsConfig is a command folder's schema.yaml: the publication
// record of each published schema revision, by number, and what each draft
// revision was made from. A revision with no entry under revisions is a
// draft.
type RevisionsConfig struct {
	// Drafts records, for a draft revision, the revision it was created
	// from (ADR 0006): its label is classified against that one when it
	// is published. A module's first revision, and a draft made before
	// this was recorded, has no entry.
	Drafts map[int]Draft `yaml:"drafts,omitempty"`
	// Revisions are the publication records.
	Revisions map[int]Publication `yaml:"revisions,omitempty"`
}

// Draft is what schema.yaml records of a draft revision.
type Draft struct {
	// BasedOn is the number of the revision the draft was created from.
	BasedOn int `yaml:"based_on"`
}

// Publication is a published revision's record: the date a schema bundle
// export gave it and the SHA-256 of the file it published, and its
// revision label (ADR 0006). A published revision never changes. Its
// fields are declared in sorted order, so schema.yaml has sorted keys.
type Publication struct {
	// BasedOn is the number of the revision the draft was created from
	// (Draft.BasedOn, kept when it is published); 0 when none was
	// recorded.
	BasedOn int `yaml:"based_on,omitempty"`
	// Date is the revision date, YYYY-MM-DD.
	Date string `yaml:"date"`
	// Incompatible is set when the revision is an incompatible change
	// (RFC 7950 section 11) to the one its label was classified against,
	// and a person confirmed it. Only with a Label.
	Incompatible bool `yaml:"incompatible,omitempty"`
	// Label is the revision label, MAJOR.MINOR.PATCH with YANG Semver's
	// meaning; empty for a revision published before labels were given
	// (an export computes one, and --record adds it).
	Label string `yaml:"label,omitempty"`
	// SHA256 is the SHA-256 of schema/<n>.yang as published, 64 lowercase
	// hex digits.
	SHA256 string `yaml:"sha256"`
}

var (
	pubDateRe = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])$`)
	sha256Re  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	labelRe   = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
)

// ParseRevisionsConfig strictly decodes schema.yaml.
func ParseRevisionsConfig(data []byte) (*RevisionsConfig, error) {
	var c RevisionsConfig
	if err := strictyaml.Decode(data, &c); err != nil {
		return nil, err
	}
	labels := map[string]int{}
	for _, n := range sortedNumbers(c.Revisions) {
		r := c.Revisions[n]
		switch {
		case n < 1:
			return nil, fmt.Errorf("revisions.%d: a revision number is 1 or more", n)
		case !pubDateRe.MatchString(r.Date):
			return nil, fmt.Errorf("revisions.%d.date %q is missing or not a date (YYYY-MM-DD)", n, r.Date)
		case !sha256Re.MatchString(r.SHA256):
			return nil, fmt.Errorf("revisions.%d.sha256 %q is missing or not 64 lowercase hex digits", n, r.SHA256)
		case r.Label != "" && !labelRe.MatchString(r.Label):
			return nil, fmt.Errorf("revisions.%d.label %q is not a revision label MAJOR.MINOR.PATCH (numbers with no leading zero)", n, r.Label)
		case r.Incompatible && r.Label == "":
			return nil, fmt.Errorf("revisions.%d.incompatible is set with no label", n)
		case r.BasedOn < 0 || r.BasedOn == n:
			return nil, fmt.Errorf("revisions.%d.based_on %d: name the revision it was created from, 1 or more and not itself", n, r.BasedOn)
		}
		if r.Label != "" {
			// Two numbers with one schema are one publication, with one
			// date and one label.
			if o, ok := labels[r.Label]; ok && c.Revisions[o].Date != r.Date {
				return nil, fmt.Errorf("revisions %d and %d are both labelled %s: a label names one revision", o, n, r.Label)
			}
			labels[r.Label] = n
		}
	}
	for _, n := range sortedNumbers(c.Drafts) {
		d := c.Drafts[n]
		switch _, published := c.Revisions[n]; {
		case n < 1:
			return nil, fmt.Errorf("drafts.%d: a revision number is 1 or more", n)
		case published:
			return nil, fmt.Errorf("drafts.%d: revision %d is published (it has a record under revisions), so it isn't a draft", n, n)
		case d.BasedOn < 1 || d.BasedOn == n:
			return nil, fmt.Errorf("drafts.%d.based_on %d: name the revision it was created from, 1 or more and not itself", n, d.BasedOn)
		}
	}
	for _, n := range sortedNumbers(c.Drafts) {
		d := c.Drafts[n]
		switch _, published := c.Revisions[n]; {
		case n < 1:
			return nil, fmt.Errorf("drafts.%d: a revision number is 1 or more", n)
		case published:
			return nil, fmt.Errorf("drafts.%d: revision %d is published (it has a record under revisions), so it isn't a draft", n, n)
		case d.BasedOn < 1 || d.BasedOn == n:
			return nil, fmt.Errorf("drafts.%d.based_on %d: name the revision it was created from, 1 or more and not itself", n, d.BasedOn)
		}
	}
	return &c, nil
}

// VersionList is a platform's versions/<software_version>.yaml: for one
// software version, which template and which schema revision of each
// command apply. It is the library's own list, by number; it is not RFC
// 8525 (a schema bundle export generates those).
type VersionList struct {
	// BasedOn is the software version this list was started from, for
	// information only.
	BasedOn string `yaml:"based_on,omitempty"`
	// Commands maps a command folder name to its template and revision.
	Commands map[string]VersionCommand `yaml:"commands,omitempty"`
	// SoftwareVersion is the raw software version; the file is named by
	// its cleaned form.
	SoftwareVersion string `yaml:"software_version"`
}

// VersionCommand is one command's entry in a version list.
type VersionCommand struct {
	// Binding is the number of the command's binding to a standard YANG
	// model (bindings.yaml) the template fills, in place of a schema
	// revision; 0 (absent) when there is none. A version names a schema
	// revision or a binding, never both.
	Binding int `yaml:"binding,omitempty" json:"binding,omitempty"`
	// Schema is the schema revision's number; 0 (absent) when the
	// template fills none.
	Schema   int `yaml:"schema,omitempty" json:"schema,omitempty"`
	Template int `yaml:"template" json:"template"`
}

// ParseVersionList strictly decodes a version list.
func ParseVersionList(data []byte) (*VersionList, error) {
	var v VersionList
	if err := strictyaml.Decode(data, &v); err != nil {
		return nil, err
	}
	if v.SoftwareVersion == "" {
		return nil, fmt.Errorf("software_version is missing")
	}
	if !hasAlnumRe.MatchString(v.SoftwareVersion) {
		return nil, fmt.Errorf("software_version %q has no letter or digit, so it has no file name", v.SoftwareVersion)
	}
	if err := parser.NoControl("software_version", v.SoftwareVersion); err != nil {
		return nil, err
	}
	if err := parser.NoControl("based_on", v.BasedOn); err != nil {
		return nil, err
	}
	for _, stem := range sortedNames(v.Commands) {
		c := v.Commands[stem]
		if c.Template < 1 {
			return nil, fmt.Errorf("commands.%s.template is missing (a template number is 1 or more)", stem)
		}
		if c.Schema < 0 {
			return nil, fmt.Errorf("commands.%s.schema %d: a revision number is 1 or more", stem, c.Schema)
		}
		if c.Binding < 0 {
			return nil, fmt.Errorf("commands.%s.binding %d: a binding number is 1 or more", stem, c.Binding)
		}
		if c.Binding != 0 && c.Schema != 0 {
			return nil, fmt.Errorf("commands.%s names schema revision %d and binding %d: a software version uses the command's own schema or a binding to a standard YANG model, never both", stem, c.Schema, c.Binding)
		}
	}
	return &v, nil
}

// numberedFile reads "<n><ext>" (n a positive decimal integer with no
// leading zero), returning n, or 0 when name isn't one.
func numberedFile(name, ext string) int {
	if len(name) <= len(ext) || name[len(name)-len(ext):] != ext {
		return 0
	}
	s := name[:len(name)-len(ext)]
	if s[0] == '0' {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || strconv.Itoa(n) != s {
		return 0
	}
	return n
}

func sortedNumbers[V any](m map[int]V) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

func sortedNames[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
