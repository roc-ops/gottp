package parser

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/roc-ops/gottp/internal/strictyaml"
	"gopkg.in/yaml.v3"
)

// FormatVersion is the parser folder format of a single-command parser,
// which this gottp reads and writes.
const FormatVersion = 1

// MultiInputFormatVersion is the parser folder format of a multi-input
// parser: one that reads several commands' captures from one device
// (Manifest.Inputs).
const MultiInputFormatVersion = 2

// MinInputs is the fewest inputs a multi-input parser declares.
const MinInputs = 2

// UnknownSoftwareVersion is the software version of a parser, or a sample,
// whose version can't be confirmed. It is an ordinary software version.
const UnknownSoftwareVersion = "unknown"

// Generator kinds: how a template was produced.
const (
	GeneratorHeuristic = "heuristic"
	GeneratorModel     = "model"
	GeneratorHybrid    = "hybrid"
	GeneratorHuman     = "human"
)

// How a sample's software version is known.
const (
	// VersionFromEvidence: confirmed by the sample's version evidence.
	VersionFromEvidence = "evidence"
	// VersionAsserted: a person said so; shown as unconfirmed.
	VersionAsserted = "asserted"
	// VersionUnknown: not known; the sample's software_version is "unknown".
	VersionUnknown = "unknown"
	// VersionFromInput: confirmed by the sample's own capture of one of a
	// multi-input parser's inputs (SampleMeta.VersionInput), such as its
	// "show version". Only a multi-input parser's sample uses it.
	VersionFromInput = "input"
)

// SensitiveKinds lists the kinds a manifest's sensitive map may give a
// variable path. SensitiveNone removes a default tag.
var SensitiveKinds = []string{
	"asn", "description", "domain", "email", "hostname", "ipv4", "ipv6",
	"mac", SensitiveNone, "secret", "serial", "username",
}

// SensitiveNone in a manifest's sensitive map removes a default tag.
const SensitiveNone = "none"

// Manifest is a parser's manifest.yaml. The manifest is the truth: folder
// names are derived from it.
//
// A single-command parser (FormatVersion 1) names its Command. A
// multi-input parser (FormatVersion MultiInputFormatVersion) has a Name a
// person chose in its place, and declares its Inputs: it parses a set of
// captures from one device, one per input, into one output.
type Manifest struct {
	FormatVersion int `yaml:"format_version"`
	// Platform must equal its library platform's platform.yaml exactly.
	Platform string `yaml:"platform"`
	// SoftwareVersion may be "unknown".
	SoftwareVersion string `yaml:"software_version"`
	// Name is a multi-input parser's name, which a person chooses; empty
	// for a single-command parser.
	Name string `yaml:"name,omitempty"`
	// Command is a single-command parser's full command, with no alias
	// expansion; empty for a multi-input parser.
	Command string `yaml:"command,omitempty"`
	// CommandStem is the filename form, already clean (see CleanName): of
	// Command, or of a multi-input parser's Name.
	CommandStem string `yaml:"command_stem"`
	// Inputs maps a multi-input parser's input names to the full command
	// each one's capture comes from; nil for a single-command parser. An
	// input name follows the sample name rule.
	Inputs     map[string]string `yaml:"inputs,omitempty"`
	Provenance Provenance        `yaml:"provenance"`
	// Samples holds one entry per sample, keyed by name: samples/<name>.txt
	// for a single-command parser, the folder samples/<name>/ holding one
	// <input>.txt per input for a multi-input one.
	Samples map[string]SampleMeta `yaml:"samples,omitempty"`
	// Sensitive maps a variable path to a finding kind, adding a tag or,
	// with "none", removing a default one.
	Sensitive map[string]string `yaml:"sensitive,omitempty"`
	// Binding binds the parser to a standard YANG model (OpenConfig, IETF
	// or a vendor's native modules) in place of its own schema.yang: every
	// module of the composed schema context, pinned by name, revision and
	// SHA-256 (see StandardModule). A parser has a binding or a
	// schema.yang, never both.
	Binding []StandardModule `yaml:"binding,omitempty"`
}

// Provenance records how and when a parser was made.
type Provenance struct {
	// Generator is heuristic, model, hybrid or human.
	Generator        string `yaml:"generator"`
	ModelID          string `yaml:"model_id,omitempty"`
	ModelVersion     string `yaml:"model_version,omitempty"`
	GeneratorVersion string `yaml:"generator_version,omitempty"`
	// GottpVersion is the gottp version that last checked the parser.
	GottpVersion string `yaml:"gottp_version,omitempty"`
	// Created and Accepted are RFC 3339 timestamps.
	Created      string        `yaml:"created,omitempty"`
	Accepted     string        `yaml:"accepted,omitempty"`
	HumanEdited  bool          `yaml:"human_edited,omitempty"`
	ReferenceDoc *ReferenceDoc `yaml:"reference_doc,omitempty"`
	// AllowlistVersion is the template allowlist version the template was
	// accepted under; gate 1 re-checks it against that version. Required
	// for a generated template (heuristic, model or hybrid); a human-made
	// one without it is checked against the latest version.
	AllowlistVersion *int `yaml:"allowlist_version,omitempty"`
	// Previous is the earlier revision's provenance, kept when a parser is
	// replaced.
	Previous *Provenance `yaml:"previous,omitempty"`
}

// ReferenceDoc names the vendor documentation a template was generated
// from. Only its name and hash are kept, never its text.
type ReferenceDoc struct {
	Name string `yaml:"name"`
	// Hash is "sha256:<hex>".
	Hash string `yaml:"hash"`
}

// SampleMeta is a sample's manifest entry.
type SampleMeta struct {
	SoftwareVersion string `yaml:"software_version"`
	// VersionSource is evidence, asserted or unknown, or (a multi-input
	// parser's sample only) input.
	VersionSource string `yaml:"version_source"`
	// VersionEvidence is the parser-relative path of the version evidence
	// file, "evidence/<file>.txt". Required when VersionSource is evidence.
	VersionEvidence string `yaml:"version_evidence,omitempty"`
	// VersionInput names the input whose capture in this sample is its
	// version evidence. Required when VersionSource is input.
	VersionInput string `yaml:"version_input,omitempty"`
	// Hardware is the device model the sample was captured on, free text
	// (such as "C9300-48P"), for information only: it is shown with the
	// sample's results and never selects a template, a schema revision
	// or a version list, nor changes a check.
	Hardware   string `yaml:"hardware,omitempty"`
	Anonymized bool   `yaml:"anonymized,omitempty"`
	// AnonymizerRulesVersion is set exactly when Anonymized is true.
	AnonymizerRulesVersion *int `yaml:"anonymizer_rules_version,omitempty"`
	// ExpectEmpty marks a sample whose command legitimately prints
	// nothing to record (such as "no neighbors"): gate 2 then wants output
	// with no record, and fails one with records. Unmarked, output with
	// no record fails gate 2. A single-command parser's sample writes
	// true; a multi-input parser's sample writes the list of the inputs
	// whose capture legitimately prints nothing.
	ExpectEmpty ExpectEmpty `yaml:"expect_empty,omitempty"`
	// AddedWith records the parser as it was when sample add added the
	// sample; ApprovedWith, as it was when approve last approved the
	// sample's output. Each is absent in a library written before gottp
	// kept them, and the test runner then classifies the sample's failures
	// as unknown (see Classify).
	AddedWith    *SampleRecord `yaml:"added_with,omitempty"`
	ApprovedWith *SampleRecord `yaml:"approved_with,omitempty"`
}

// SampleRecord is what a sample's manifest entry records of the parser at
// one moment (added_with, approved_with): the digests of its template and
// schema, and the gottp version that ran the step. The test runner
// compares them with the parser now to classify a failure (Classify).
type SampleRecord struct {
	// TemplateDigest is TemplateDigest of template.ttp. Required.
	TemplateDigest string `yaml:"template_digest"`
	// SchemaDigest is TemplateDigest of schema.yang's bytes, or for a
	// parser bound to a standard model, of its binding (BindingText);
	// absent when the parser had neither.
	SchemaDigest string `yaml:"schema_digest,omitempty"`
	// GottpVersion is the version of the gottp that ran the step. Required
	// for approved_with; absent from added_with when the gottp that added
	// the sample had no version (a development build).
	GottpVersion string `yaml:"gottp_version,omitempty"`
	// Binding is, in a library, the number of the binding to a standard
	// YANG model the parser pointed at (BindingRecord.Number); 0 (absent)
	// for any other parser, and in a record written before gottp kept
	// it. A check tells a binding changed in place (the same number, now
	// another digest) from a version repointed to another binding by it.
	Binding int `yaml:"binding,omitempty"`
}

// recordOf is the record of p as it is now, as gottp version.
func recordOf(p *Parser, gottpVersion string) *SampleRecord {
	r := &SampleRecord{TemplateDigest: TemplateDigest(p.Template), GottpVersion: gottpVersion}
	if p.Schema != nil {
		r.SchemaDigest = TemplateDigest(p.Schema)
	} else if p.Bound() {
		r.SchemaDigest = TemplateDigest(BindingText(p.Manifest.Binding))
		if p.BindingRecord != nil {
			r.Binding = p.BindingRecord.Number
		}
	}
	return r
}

func (r *SampleRecord) validate(at string, versionRequired bool) error {
	if r == nil {
		return nil
	}
	if !digestRe.MatchString(r.TemplateDigest) {
		return fmt.Errorf("%s.template_digest %q must be sha256: and 64 lowercase hex digits", at, r.TemplateDigest)
	}
	if r.Binding < 0 || r.Binding > 0 && r.SchemaDigest == "" {
		return fmt.Errorf("%s.binding %d: a binding number is 1 or more, and goes with the binding's schema_digest", at, r.Binding)
	}
	if r.SchemaDigest != "" && !digestRe.MatchString(r.SchemaDigest) {
		return fmt.Errorf("%s.schema_digest %q must be sha256: and 64 lowercase hex digits", at, r.SchemaDigest)
	}
	if versionRequired && r.GottpVersion == "" {
		return fmt.Errorf("%s.gottp_version is missing", at)
	}
	return NoControl(at+".gottp_version", r.GottpVersion)
}

// ExpectEmpty is a sample's expect_empty, which has two forms: true for a
// single-command parser's sample (All), and a list of input names for a
// multi-input parser's sample (Inputs). The manifest check refuses the
// form that doesn't fit the parser. The zero value is unmarked.
type ExpectEmpty struct {
	// All is the single-command form: the sample legitimately has
	// nothing to record.
	All bool
	// Inputs is the multi-input form: the inputs whose capture
	// legitimately has nothing to record. It is non-nil when the
	// manifest wrote a list, even an empty one.
	Inputs []string
}

// CheckYAML accepts a boolean or a list of strings (strictyaml.NodeChecker).
func (ExpectEmpty) CheckYAML(n *yaml.Node) error {
	switch {
	case n.Kind == yaml.ScalarNode && n.Tag == "!!bool":
		return nil
	case n.Kind == yaml.SequenceNode:
		for _, c := range n.Content {
			if c.Kind != yaml.ScalarNode || c.Tag != "!!str" {
				return errors.New("expect_empty: want true, or a list of input names")
			}
		}
		return nil
	}
	return errors.New("expect_empty: want true, or a list of input names")
}

// UnmarshalYAML reads either form.
func (e *ExpectEmpty) UnmarshalYAML(n *yaml.Node) error {
	*e = ExpectEmpty{}
	if n.Kind == yaml.SequenceNode {
		e.Inputs = []string{}
		return n.Decode(&e.Inputs)
	}
	return n.Decode(&e.All)
}

// MarshalYAML writes the list form when there are inputs, else true.
func (e ExpectEmpty) MarshalYAML() (any, error) {
	if len(e.Inputs) > 0 {
		return e.Inputs, nil
	}
	return e.All, nil
}

// IsZero reports whether the sample is unmarked, so that omitempty leaves
// expect_empty out.
func (e ExpectEmpty) IsZero() bool { return !e.All && len(e.Inputs) == 0 }

// MultiInput reports whether m is a multi-input parser's manifest.
func (m *Manifest) MultiInput() bool { return m.FormatVersion == MultiInputFormatVersion }

// Title is what the parser is called: its command, or a multi-input
// parser's name.
func (m *Manifest) Title() string {
	if m.MultiInput() {
		return m.Name
	}
	return m.Command
}

// InputNames returns a multi-input parser's input names, sorted (the order
// of its output's elements); nil for a single-command parser.
func (m *Manifest) InputNames() []string {
	if len(m.Inputs) == 0 {
		return nil
	}
	return sortedKeys(m.Inputs)
}

var (
	cleanRe        = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	hasAlnumRe     = regexp.MustCompile(`[A-Za-z0-9]`)
	timestampRe    = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])T([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]+)?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)
	hashRe         = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	sampleNameRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	evidencePathRe = regexp.MustCompile(`^evidence/[a-z0-9][a-z0-9._-]*\.txt$`)
	digestRe       = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	noSpaceRe      = regexp.MustCompile(`^\S+$`)
)

// ParseManifest strictly decodes manifest.yaml: unknown fields, wrong YAML
// types, missing required fields and values outside their allowed set are
// errors. It checks only the manifest itself, not the files around it.
func ParseManifest(data []byte) (*Manifest, error) {
	var doc yaml.Node
	root := (*yaml.Node)(nil)
	if yaml.Unmarshal(data, &doc) == nil && len(doc.Content) == 1 {
		root = doc.Content[0]
	}
	if err := quotedFormatVersion(root); err != nil {
		return nil, err
	}
	var m Manifest
	if err := strictyaml.Decode(data, &m); err != nil {
		return nil, err
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	if err := m.presentFields(root); err != nil {
		return nil, err
	}
	return &m, nil
}

// quotedFormatVersion refuses a format_version written as a string, such
// as "2", before the rest of the manifest is judged under either layout.
func quotedFormatVersion(root *yaml.Node) error {
	if root == nil {
		return nil
	}
	if v := mapValue(root, "format_version"); v != nil && v.Kind == yaml.ScalarNode && v.Tag == "!!str" {
		return fmt.Errorf("format_version is the string %q: write the number %s without quotes", v.Value, v.Value)
	}
	return nil
}

// FormatVersionQuoted reports whether a manifest's format_version is
// written as a string, so it has no layout this gottp knows.
func FormatVersionQuoted(data []byte) bool {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) != 1 {
		return false
	}
	return quotedFormatVersion(doc.Content[0]) != nil
}

// presentFields refuses the fields that don't fit the parser's format by
// their presence, even with an empty value (the struct can't tell an
// empty value from a missing one): name, inputs and a sample's
// version_input on a single-command parser; command, and a boolean
// expect_empty, on a multi-input one.
func (m *Manifest) presentFields(root *yaml.Node) error {
	if root == nil {
		return nil
	}
	if m.MultiInput() {
		if mapValue(root, "command") != nil {
			return fmt.Errorf("command is set, but a multi-input parser (format_version %d) has a name and inputs in its place: write each command under inputs", MultiInputFormatVersion)
		}
	} else {
		if mapValue(root, "name") != nil {
			return fmt.Errorf("name is set, but only a multi-input parser (format_version %d) has a name: a single-command parser is named by its command", MultiInputFormatVersion)
		}
		if mapValue(root, "inputs") != nil {
			return fmt.Errorf("inputs is set, but only a multi-input parser (format_version %d) declares inputs", MultiInputFormatVersion)
		}
	}
	samples := mapValue(root, "samples")
	if samples == nil || samples.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(samples.Content); i += 2 {
		at := "samples." + samples.Content[i].Value
		s := samples.Content[i+1]
		if !m.MultiInput() && mapValue(s, "version_input") != nil {
			return fmt.Errorf("%s.version_input is set, but only a multi-input parser's sample (format_version %d) takes its version from one of its captures", at, MultiInputFormatVersion)
		}
		if v := mapValue(s, "expect_empty"); m.MultiInput() && v != nil && v.Kind == yaml.ScalarNode {
			return expectEmptyBoolean(at, m)
		}
	}
	return nil
}

func mapValue(n *yaml.Node, key string) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func expectEmptyBoolean(at string, m *Manifest) error {
	return fmt.Errorf("%s.expect_empty is true or false, but a multi-input parser's sample lists the inputs whose capture legitimately has nothing to record (for example [%s])", at, m.InputNames()[0])
}

func (m *Manifest) validate() error {
	if m.FormatVersion != FormatVersion && m.FormatVersion != MultiInputFormatVersion {
		return fmt.Errorf("format_version %d is missing or unsupported (this gottp reads %d, and %d for a multi-input parser)", m.FormatVersion, FormatVersion, MultiInputFormatVersion)
	}
	titleField := "command"
	if m.MultiInput() {
		titleField = "name"
	}
	if err := m.validateInputs(); err != nil {
		return err
	}
	for _, f := range []struct{ name, v string }{
		{"platform", m.Platform}, {"software_version", m.SoftwareVersion}, {titleField, m.Title()},
	} {
		if err := needName(f.name, f.v); err != nil {
			return err
		}
	}
	if !cleanRe.MatchString(m.CommandStem) {
		return fmt.Errorf("command_stem %q must be lowercase letters and digits joined by single dashes (for example %q)", m.CommandStem, CleanName(m.Title()))
	}
	if err := m.Provenance.validate("provenance"); err != nil {
		return err
	}
	if m.Provenance.Generated() && m.Provenance.AllowlistVersion == nil {
		return fmt.Errorf("provenance.allowlist_version is missing: a generated template (generator %s) records the template allowlist version it was accepted under", m.Provenance.Generator)
	}
	for _, name := range sortedKeys(m.Samples) {
		if err := m.Samples[name].validate(name, m); err != nil {
			return err
		}
	}
	if err := ValidateBinding("binding", m.Binding); err != nil {
		return err
	}
	for _, path := range sortedKeys(m.Sensitive) {
		if !noSpaceRe.MatchString(path) {
			return fmt.Errorf("sensitive: variable path %q must be non-empty with no spaces", path)
		}
		if !oneOf(m.Sensitive[path], SensitiveKinds) {
			return fmt.Errorf("sensitive.%s: kind %q is not one of %s", path, m.Sensitive[path], strings.Join(SensitiveKinds, ", "))
		}
	}
	return nil
}

// validateInputs checks the fields that set a single-command parser apart
// from a multi-input one.
func (m *Manifest) validateInputs() error {
	if !m.MultiInput() {
		if m.Name != "" {
			return fmt.Errorf("name is set, but only a multi-input parser (format_version %d) has a name: a single-command parser is named by its command", MultiInputFormatVersion)
		}
		if m.Inputs != nil {
			return fmt.Errorf("inputs is set, but only a multi-input parser (format_version %d) declares inputs", MultiInputFormatVersion)
		}
		return nil
	}
	if m.Command != "" {
		return fmt.Errorf("command is set, but a multi-input parser (format_version %d) has a name and inputs in its place: write each command under inputs", MultiInputFormatVersion)
	}
	if len(m.Inputs) < MinInputs {
		return fmt.Errorf("inputs: a multi-input parser declares at least %d inputs (input name: full command); it has %d", MinInputs, len(m.Inputs))
	}
	stem := CleanName(m.Name)
	byCommand := map[string]string{} // cleaned command -> input
	for _, in := range sortedKeys(m.Inputs) {
		cmd := m.Inputs[in]
		if !sampleNameRe.MatchString(in) {
			return fmt.Errorf("inputs: input name %q must start with a lowercase letter or digit and hold only lowercase letters, digits, '.', '_' and '-' (it names the capture file samples/<sample>/%s.txt)", in, in)
		}
		if err := needName("inputs."+in, cmd); err != nil {
			return err
		}
		if other, dup := byCommand[CleanName(cmd)]; dup {
			return fmt.Errorf("inputs.%s: command %q is input %s's command %q once cleaned (%q); each input is a different command", in, cmd, other, m.Inputs[other], CleanName(cmd))
		}
		byCommand[CleanName(cmd)] = in
		if CleanName(cmd) == stem {
			return fmt.Errorf("name %q cleans to %q, the cleaned form of its own input %s's command %q: choose a name that says what the parser joins, so it can't be taken for a single-command parser of %q", m.Name, stem, in, cmd, cmd)
		}
	}
	return nil
}

func (p *Provenance) validate(at string) error {
	kinds := []string{GeneratorHeuristic, GeneratorModel, GeneratorHybrid, GeneratorHuman}
	if !oneOf(p.Generator, kinds) {
		return fmt.Errorf("%s.generator %q is missing or not one of %s", at, p.Generator, strings.Join(kinds, ", "))
	}
	for _, f := range []struct{ name, v string }{{"created", p.Created}, {"accepted", p.Accepted}} {
		if f.v == "" {
			continue
		}
		if !timestampRe.MatchString(f.v) {
			return fmt.Errorf("%s.%s %q is not an RFC 3339 timestamp", at, f.name, f.v)
		}
		if _, err := time.Parse(time.RFC3339Nano, f.v); err != nil {
			return fmt.Errorf("%s.%s %q is not an RFC 3339 timestamp", at, f.name, f.v)
		}
	}
	if d := p.ReferenceDoc; d != nil {
		if d.Name == "" {
			return fmt.Errorf("%s.reference_doc.name is missing", at)
		}
		if !hashRe.MatchString(d.Hash) {
			return fmt.Errorf("%s.reference_doc.hash %q must be sha256:<64 lowercase hex>", at, d.Hash)
		}
	}
	if v := p.AllowlistVersion; v != nil && !slices.Contains(AllowlistVersions(), *v) {
		return fmt.Errorf("%s.allowlist_version %d is not a template allowlist version this gottp knows (%v)", at, *v, AllowlistVersions())
	}
	if p.Previous != nil {
		return p.Previous.validate(at + ".previous")
	}
	return nil
}

// Generated reports whether the template was generated (heuristic, model
// or hybrid) rather than written by a person.
func (p *Provenance) Generated() bool { return p.Generator != GeneratorHuman }

// StrictAllowlist reports whether leaving the template allowlist fails gate
// 1 (a generated template nobody edited) rather than being a warning (a
// human-made or human-edited template).
func (p *Provenance) StrictAllowlist() bool { return p.Generated() && !p.HumanEdited }

func (s SampleMeta) validate(name string, m *Manifest) error {
	at := "samples." + name
	if !sampleNameRe.MatchString(name) {
		return fmt.Errorf("samples: sample name %q must start with a lowercase letter or digit and hold only lowercase letters, digits, '.', '_' and '-' (names differing only in case would clash on case-insensitive file systems)", name)
	}
	if err := needName(at+".software_version", s.SoftwareVersion); err != nil {
		return err
	}
	if err := NoControl(at+".hardware", s.Hardware); err != nil {
		return err
	}
	switch s.VersionSource {
	case VersionFromEvidence:
		if s.VersionEvidence == "" {
			return fmt.Errorf("%s.version_evidence is missing (version_source is evidence)", at)
		}
	case VersionAsserted, VersionUnknown, VersionFromInput:
		if s.VersionEvidence != "" {
			return fmt.Errorf("%s.version_evidence is set but version_source is %s, not evidence", at, s.VersionSource)
		}
		if s.VersionSource == VersionUnknown && s.SoftwareVersion != UnknownSoftwareVersion {
			return fmt.Errorf("%s.software_version is %q but version_source is unknown (write %q)", at, s.SoftwareVersion, UnknownSoftwareVersion)
		}
	default:
		sources := "evidence, asserted, unknown"
		if m.MultiInput() {
			sources += ", input"
		}
		return fmt.Errorf("%s.version_source %q is missing or not one of %s", at, s.VersionSource, sources)
	}
	switch {
	case s.VersionSource == VersionFromInput && !m.MultiInput():
		return fmt.Errorf("%s.version_source is input, but only a multi-input parser's sample (format_version %d) takes its version from one of its captures: use evidence", at, MultiInputFormatVersion)
	case s.VersionSource == VersionFromInput && s.VersionInput == "":
		return fmt.Errorf("%s.version_input is missing (version_source is input): name the input whose capture shows the version", at)
	case s.VersionSource != VersionFromInput && s.VersionInput != "":
		return fmt.Errorf("%s.version_input is set but version_source is %s, not input", at, s.VersionSource)
	case s.VersionInput != "" && m.Inputs[s.VersionInput] == "":
		return fmt.Errorf("%s.version_input %q is not one of the parser's inputs (%s)", at, s.VersionInput, strings.Join(m.InputNames(), ", "))
	}
	if err := s.ExpectEmpty.validate(at, m); err != nil {
		return err
	}
	if s.VersionEvidence != "" && !evidencePathRe.MatchString(s.VersionEvidence) {
		return fmt.Errorf("%s.version_evidence %q must be evidence/<name>.txt", at, s.VersionEvidence)
	}
	if s.Anonymized && s.AnonymizerRulesVersion == nil {
		return fmt.Errorf("%s.anonymizer_rules_version is missing (anonymized is true)", at)
	}
	if s.AnonymizerRulesVersion != nil {
		if !s.Anonymized {
			return fmt.Errorf("%s.anonymizer_rules_version is set but anonymized is not true", at)
		}
		if *s.AnonymizerRulesVersion < 1 {
			return fmt.Errorf("%s.anonymizer_rules_version must be 1 or more", at)
		}
	}
	if err := s.AddedWith.validate(at+".added_with", false); err != nil {
		return err
	}
	return s.ApprovedWith.validate(at+".approved_with", true)
}

func (e ExpectEmpty) validate(at string, m *Manifest) error {
	if !m.MultiInput() {
		if e.Inputs != nil {
			return fmt.Errorf("%s.expect_empty is a list, but a single-command parser's sample writes true (a list of input names is for a multi-input parser's sample)", at)
		}
		return nil
	}
	if e.All {
		return expectEmptyBoolean(at, m)
	}
	if e.Inputs != nil && len(e.Inputs) == 0 {
		return fmt.Errorf("%s.expect_empty is an empty list: list the inputs whose capture legitimately has nothing to record, or leave it out", at)
	}
	seen := map[string]bool{}
	for _, in := range e.Inputs {
		if m.Inputs[in] == "" {
			return fmt.Errorf("%s.expect_empty: %q is not one of the parser's inputs (%s)", at, in, strings.Join(m.InputNames(), ", "))
		}
		if seen[in] {
			return fmt.Errorf("%s.expect_empty lists %q twice", at, in)
		}
		seen[in] = true
	}
	return nil
}

// needName checks a field that a folder or YANG name is derived from.
func needName(field, v string) error {
	if v == "" {
		return fmt.Errorf("%s is missing", field)
	}
	if !hasAlnumRe.MatchString(v) {
		return fmt.Errorf("%s %q has no letter or digit, so it has no folder name", field, v)
	}
	return nil
}

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
