package parser

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/roc-ops/gottp/internal/strictyaml"
)

// FormatVersion is the parser folder format this gottp reads and writes.
const FormatVersion = 1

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
type Manifest struct {
	FormatVersion int `yaml:"format_version"`
	// Platform must equal its library platform's platform.yaml exactly.
	Platform string `yaml:"platform"`
	// SoftwareVersion may be "unknown".
	SoftwareVersion string `yaml:"software_version"`
	// Command is the full command, with no alias expansion.
	Command string `yaml:"command"`
	// CommandStem is the filename form, already clean (see CleanName).
	CommandStem string     `yaml:"command_stem"`
	Provenance  Provenance `yaml:"provenance"`
	// Samples holds one entry per samples/<name>.txt, keyed by name.
	Samples map[string]SampleMeta `yaml:"samples,omitempty"`
	// Sensitive maps a variable path to a finding kind, adding a tag or,
	// with "none", removing a default one.
	Sensitive map[string]string `yaml:"sensitive,omitempty"`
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
	// VersionSource is evidence, asserted or unknown.
	VersionSource string `yaml:"version_source"`
	// VersionEvidence is the parser-relative path of the version evidence
	// file, "evidence/<file>.txt". Required when VersionSource is evidence.
	VersionEvidence string `yaml:"version_evidence,omitempty"`
	Anonymized      bool   `yaml:"anonymized,omitempty"`
	// AnonymizerRulesVersion is set exactly when Anonymized is true.
	AnonymizerRulesVersion *int `yaml:"anonymizer_rules_version,omitempty"`
	// ExpectEmpty marks a sample whose command legitimately prints
	// nothing to record (such as "no neighbors"): gate 2 then wants output
	// with no record, and fails one with records. Unmarked, output with
	// no record fails gate 2.
	ExpectEmpty bool `yaml:"expect_empty,omitempty"`
}

var (
	cleanRe        = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	hasAlnumRe     = regexp.MustCompile(`[A-Za-z0-9]`)
	timestampRe    = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])T([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]+)?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)
	hashRe         = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	sampleNameRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	evidencePathRe = regexp.MustCompile(`^evidence/[a-z0-9][a-z0-9._-]*\.txt$`)
	noSpaceRe      = regexp.MustCompile(`^\S+$`)
)

// ParseManifest strictly decodes manifest.yaml: unknown fields, wrong YAML
// types, missing required fields and values outside their allowed set are
// errors. It checks only the manifest itself, not the files around it.
func ParseManifest(data []byte) (*Manifest, error) {
	var m Manifest
	if err := strictyaml.Decode(data, &m); err != nil {
		return nil, err
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

func (m *Manifest) validate() error {
	if m.FormatVersion != FormatVersion {
		return fmt.Errorf("format_version %d is missing or unsupported (this gottp reads %d)", m.FormatVersion, FormatVersion)
	}
	for _, f := range []struct{ name, v string }{
		{"platform", m.Platform}, {"software_version", m.SoftwareVersion}, {"command", m.Command},
	} {
		if err := needName(f.name, f.v); err != nil {
			return err
		}
	}
	if !cleanRe.MatchString(m.CommandStem) {
		return fmt.Errorf("command_stem %q must be lowercase letters and digits joined by single dashes (for example %q)", m.CommandStem, CleanName(m.Command))
	}
	if err := m.Provenance.validate("provenance"); err != nil {
		return err
	}
	if m.Provenance.Generated() && m.Provenance.AllowlistVersion == nil {
		return fmt.Errorf("provenance.allowlist_version is missing: a generated template (generator %s) records the template allowlist version it was accepted under", m.Provenance.Generator)
	}
	for _, name := range sortedKeys(m.Samples) {
		if err := m.Samples[name].validate(name); err != nil {
			return err
		}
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

func (s SampleMeta) validate(name string) error {
	at := "samples." + name
	if !sampleNameRe.MatchString(name) {
		return fmt.Errorf("samples: sample name %q must start with a lowercase letter or digit and hold only lowercase letters, digits, '.', '_' and '-' (names differing only in case would clash on case-insensitive file systems)", name)
	}
	if err := needName(at+".software_version", s.SoftwareVersion); err != nil {
		return err
	}
	switch s.VersionSource {
	case VersionFromEvidence:
		if s.VersionEvidence == "" {
			return fmt.Errorf("%s.version_evidence is missing (version_source is evidence)", at)
		}
	case VersionAsserted, VersionUnknown:
		if s.VersionEvidence != "" {
			return fmt.Errorf("%s.version_evidence is set but version_source is %s, not evidence", at, s.VersionSource)
		}
		if s.VersionSource == VersionUnknown && s.SoftwareVersion != UnknownSoftwareVersion {
			return fmt.Errorf("%s.software_version is %q but version_source is unknown (write %q)", at, s.SoftwareVersion, UnknownSoftwareVersion)
		}
	default:
		return fmt.Errorf("%s.version_source %q is missing or not one of evidence, asserted, unknown", at, s.VersionSource)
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
