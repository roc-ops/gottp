package parser

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"reflect"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// MaxSampleNameLength is the longest sample name AddSample takes, in bytes,
// so that samples/<name>.txt and evidence/<name>-version.txt fit in a file
// name on every common file system.
const MaxSampleNameLength = 200

// EvidenceSuffix ends the version evidence file AddSample writes for a
// sample: evidence/<name>-version.txt. The evidence file is always named
// after its sample, never after a file the person picked, so a device's
// host name in that file's name never reaches the library.
const EvidenceSuffix = "-version.txt"

// AddSampleRequest is one sample to add to a parser.
type AddSampleRequest struct {
	// Name is the sample's name: samples/<Name>.txt. It follows the
	// manifest's sample-name rule (a lowercase letter or digit, then
	// lowercase letters, digits, '.', '_' or '-') and must not end in
	// ".txt".
	Name string
	// Text is the sample, kept byte for byte. It must be UTF-8 without NUL
	// and, unless ExpectEmpty, hold more than whitespace.
	Text []byte
	// SoftwareVersion and VersionSource are the sample's manifest entry:
	// VersionSource is evidence, asserted or unknown.
	SoftwareVersion string
	VersionSource   string
	// Evidence is the version evidence text, written to
	// evidence/<Name>-version.txt. Required with version_source evidence
	// and refused otherwise.
	Evidence []byte
	// ExpectEmpty marks a sample whose command legitimately prints nothing
	// to record. A single-command parser's sample only.
	ExpectEmpty bool

	// Inputs are a multi-input parser's sample set: every declared input
	// name to its capture, each written to samples/<Name>/<input>.txt
	// byte for byte. Required for a multi-input parser (with Text nil),
	// refused for a single-command one.
	Inputs map[string][]byte
	// VersionInput names the input whose capture in the set is the
	// sample's version evidence, with VersionSource input (a multi-input
	// parser only). Its capture must hold text, and SoftwareVersion must
	// be the parser's; an empty SoftwareVersion is taken to be.
	VersionInput string
	// ExpectEmptyInputs lists the inputs whose capture legitimately has
	// nothing to record (a multi-input parser only), written as the
	// sample's expect_empty list. Only a listed input's capture may be
	// empty.
	ExpectEmptyInputs []string

	// GottpVersion is the version of the gottp adding the sample, recorded
	// with the template's and schema's digests as the entry's added_with
	// (SampleRecord). Empty for a build with no version: the record then
	// has none, and the test runner can't classify the sample's failures
	// as drift.
	GottpVersion string
	// Hardware is the device model the sample was captured on, free text,
	// for information only (SampleMeta.Hardware); empty records none.
	Hardware string
}

// AddSample returns the files that add one sample to the parser:
// samples/<name>.txt (for a multi-input parser, the set
// samples/<name>/<input>.txt, one per declared input),
// evidence/<name>-version.txt when Evidence is given, and manifest.yaml with the new entry (AddSampleEntry), sorted by path
// and relative to the root of the fs.FS the parser was loaded from. It
// reads only and never writes.
//
// The manifest entry records the parser as it is now, in added_with: the
// template's and schema's digests and req.GottpVersion.
//
// Adding a sample approves nothing and changes no provenance: the sample
// has no approved output, and a model-made parser no person approved stays
// so. It refuses (an error, and no files) a bad name, a name or evidence
// file the parser has already, text or evidence that isn't UTF-8 or holds
// NUL, empty text without ExpectEmpty, version_source evidence without
// evidence or with another software version than the parser's, evidence
// with another version_source, unknown with a version other than
// "unknown", and asserted with the version "unknown". For a multi-input
// parser it also refuses a set missing a declared input's capture or
// holding an undeclared one (every capture is required; an empty one is
// listed in ExpectEmptyInputs), applies the text rules to each capture,
// and refuses version_source input without a declared VersionInput whose
// capture holds text, or with another software version than the parser's.
func (p *Parser) AddSample(req *AddSampleRequest) ([]File, error) {
	if req == nil {
		return nil, errors.New("no sample to add")
	}
	if err := CheckNewSampleName(req.Name); err != nil {
		return nil, err
	}
	multi := p.Manifest.MultiInput()
	evidencePath := EvidenceDir + "/" + req.Name + EvidenceSuffix
	if _, ok := p.Manifest.Samples[req.Name]; ok {
		return nil, fmt.Errorf("the parser already has a sample %s", req.Name)
	}
	for _, s := range p.Samples {
		if s.Meta.VersionEvidence == evidencePath {
			return nil, fmt.Errorf("the parser already has %s, the version evidence of sample %s", evidencePath, s.Name)
		}
	}
	var texts []File // parser-relative
	var expectEmpty ExpectEmpty
	if multi {
		var err error
		if texts, expectEmpty, err = p.sampleSet(req); err != nil {
			return nil, err
		}
	} else {
		switch {
		case req.Inputs != nil:
			return nil, errors.New("a single-command parser's sample is one text: a set of captures is for a multi-input parser")
		case req.VersionInput != "" || req.ExpectEmptyInputs != nil:
			return nil, errors.New("version_input and an expect_empty list are for a multi-input parser's sample")
		}
		if err := checkText("the sample", req.Text); err != nil {
			return nil, err
		}
		if !req.ExpectEmpty && len(bytes.TrimSpace(req.Text)) == 0 {
			return nil, errors.New("the sample is empty: give its text, or mark it expect_empty when the command legitimately prints nothing")
		}
		texts = []File{{Path: SamplesDir + "/" + req.Name + ".txt", Data: append([]byte{}, req.Text...)}}
		expectEmpty = ExpectEmpty{All: req.ExpectEmpty}
	}
	softwareVersion := req.SoftwareVersion
	if req.VersionSource == VersionFromInput && softwareVersion == "" {
		softwareVersion = p.Manifest.SoftwareVersion
	}
	if err := NoControl("software_version", softwareVersion); err != nil {
		return nil, err
	}
	if err := NoControl("hardware", req.Hardware); err != nil {
		return nil, err
	}
	meta := SampleMeta{SoftwareVersion: softwareVersion, VersionSource: req.VersionSource, Hardware: req.Hardware, ExpectEmpty: expectEmpty, AddedWith: recordOf(p, req.GottpVersion)}
	if req.VersionInput != "" && req.VersionSource != VersionFromInput {
		return nil, fmt.Errorf("version_input %s is given but version_source is %s, not input", req.VersionInput, req.VersionSource)
	}
	switch req.VersionSource {
	case VersionFromEvidence:
		if req.Evidence == nil {
			return nil, errors.New("version_source evidence needs the version evidence text")
		}
		if err := checkText("the version evidence", req.Evidence); err != nil {
			return nil, err
		}
		if len(bytes.TrimSpace(req.Evidence)) == 0 {
			return nil, errors.New("the version evidence is empty")
		}
		if req.SoftwareVersion != p.Manifest.SoftwareVersion {
			return nil, fmt.Errorf("software_version %q is confirmed by evidence but the parser is for %q: a sample of another version goes in that version's parser, or is asserted", req.SoftwareVersion, p.Manifest.SoftwareVersion)
		}
		meta.VersionEvidence = evidencePath
	case VersionFromInput:
		if !multi {
			return nil, fmt.Errorf("version_source input is for a multi-input parser's sample: use evidence")
		}
		if req.Evidence != nil {
			return nil, errors.New("version evidence is given but version_source is input: the capture of the version input is the evidence")
		}
		text, ok := req.Inputs[req.VersionInput]
		switch {
		case req.VersionInput == "":
			return nil, errors.New("version_source input needs the version input: the input whose capture shows the version")
		case !ok:
			return nil, fmt.Errorf("version input %q is not one of the parser's inputs (%s)", req.VersionInput, strings.Join(p.Manifest.InputNames(), ", "))
		case len(bytes.TrimSpace(text)) == 0:
			return nil, fmt.Errorf("the version input %s's capture is empty, so it can't show the version", req.VersionInput)
		}
		if softwareVersion != p.Manifest.SoftwareVersion {
			return nil, fmt.Errorf("software_version %q is confirmed by input %s but the parser is for %q: a sample of another version goes in that version's parser, or is asserted", softwareVersion, req.VersionInput, p.Manifest.SoftwareVersion)
		}
		meta.VersionInput = req.VersionInput
	case VersionAsserted, VersionUnknown:
		if req.Evidence != nil {
			return nil, fmt.Errorf("version evidence is given but version_source is %s, not evidence", req.VersionSource)
		}
		if req.VersionSource == VersionAsserted && req.SoftwareVersion == UnknownSoftwareVersion {
			return nil, fmt.Errorf("software_version %q is asserted: use version_source unknown", UnknownSoftwareVersion)
		}
	default:
		sources := "evidence, asserted, unknown"
		if multi {
			sources += ", input"
		}
		return nil, fmt.Errorf("version_source %q is not one of %s", req.VersionSource, sources)
	}
	if err := meta.validate(req.Name, &p.Manifest); err != nil {
		return nil, err
	}
	manifest, err := AddSampleEntry(p.ManifestData, req.Name, meta)
	if err != nil {
		return nil, err
	}
	join := func(rel string) string {
		if p.Dir == "." || p.Dir == "" {
			return rel
		}
		return p.Dir + "/" + rel
	}
	files := []File{{Path: join(ManifestFile), Data: manifest}}
	for _, t := range texts {
		files = append(files, File{Path: join(t.Path), Data: t.Data})
	}
	if req.Evidence != nil {
		files = append(files, File{Path: join(evidencePath), Data: append([]byte{}, req.Evidence...)})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// sampleSet checks a multi-input parser's new sample set (req.Inputs and
// req.ExpectEmptyInputs) and returns its capture files, parser-relative,
// and its expect_empty list.
func (p *Parser) sampleSet(req *AddSampleRequest) ([]File, ExpectEmpty, error) {
	names := p.Manifest.InputNames()
	switch {
	case req.Text != nil:
		return nil, ExpectEmpty{}, fmt.Errorf("a multi-input parser's sample is a set of captures, one per input (%s), not one text", strings.Join(names, ", "))
	case req.ExpectEmpty:
		return nil, ExpectEmpty{}, fmt.Errorf("a multi-input parser's sample lists the inputs whose capture legitimately has nothing to record (%s), rather than expect_empty true", strings.Join(names, ", "))
	}
	for in := range req.Inputs {
		if _, ok := p.Manifest.Inputs[in]; !ok {
			return nil, ExpectEmpty{}, fmt.Errorf("%q is not one of the parser's inputs (%s)", in, strings.Join(names, ", "))
		}
	}
	var missing []string
	for _, in := range names {
		if _, ok := req.Inputs[in]; !ok {
			missing = append(missing, in)
		}
	}
	if len(missing) > 0 {
		return nil, ExpectEmpty{}, fmt.Errorf("the capture of %s is missing: a sample set has every declared input (%s); a command that printed nothing is an empty capture listed in the set's expect_empty (--expect-empty-input <input> on the command line)", strings.Join(missing, ", "), strings.Join(names, ", "))
	}
	empty := map[string]bool{}
	for _, in := range req.ExpectEmptyInputs {
		if _, ok := p.Manifest.Inputs[in]; !ok {
			return nil, ExpectEmpty{}, fmt.Errorf("expect-empty %q is not one of the parser's inputs (%s)", in, strings.Join(names, ", "))
		}
		if empty[in] {
			return nil, ExpectEmpty{}, fmt.Errorf("expect-empty lists %s twice", in)
		}
		empty[in] = true
	}
	var files []File
	for _, in := range names {
		text := req.Inputs[in]
		if err := checkText("the capture of input "+in, text); err != nil {
			return nil, ExpectEmpty{}, err
		}
		if !empty[in] && len(bytes.TrimSpace(text)) == 0 {
			return nil, ExpectEmpty{}, fmt.Errorf("the capture of input %s is empty: give its text, or list %s in the set's expect_empty (--expect-empty-input %s on the command line) when the command legitimately prints nothing", in, in, in)
		}
		files = append(files, File{Path: SamplesDir + "/" + req.Name + "/" + in + ".txt", Data: append([]byte{}, text...)})
	}
	var ee ExpectEmpty
	if len(empty) > 0 {
		ee.Inputs = sortedKeys(empty)
	}
	return files, ee, nil
}

// CheckNewSampleName checks a name for a new sample, as AddSample does.
func CheckNewSampleName(name string) error {
	if !sampleNameRe.MatchString(name) {
		return fmt.Errorf("sample name %q must start with a lowercase letter or digit and hold only lowercase letters, digits, '.', '_' and '-'", name)
	}
	if strings.HasSuffix(name, ".txt") {
		return fmt.Errorf("sample name %q ends in .txt: give the name without it", name)
	}
	if len(name) > MaxSampleNameLength {
		return fmt.Errorf("sample name is too long (%d bytes; at most %d)", len(name), MaxSampleNameLength)
	}
	if path.Base(name) != name {
		return fmt.Errorf("sample name %q is not a file name", name)
	}
	return nil
}

// NoControl refuses a value for a new manifest field that holds a control
// character (a newline, tab, DEL or C1 control), a format character (a bidi
// override, a zero-width space or joiner) or any other character that isn't
// printable, other than a plain space: such a value would be written quoted
// and escaped, or would show as something it isn't, and is never a
// platform, software version or command anyone means.
func NoControl(field, v string) error {
	for _, r := range v {
		switch {
		case unicode.IsControl(r):
			return fmt.Errorf("%s %q holds a control character", field, v)
		case r != ' ' && !unicode.IsPrint(r):
			return fmt.Errorf("%s %q holds a character that isn't printable (%U)", field, v, r)
		}
	}
	return nil
}

// checkText refuses text that isn't UTF-8 or holds NUL, as the sample guard
// does.
func checkText(what string, data []byte) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("%s is not valid UTF-8", what)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return fmt.Errorf("%s holds a NUL byte", what)
	}
	return nil
}

// manifestOrder is the order of the manifest's top-level fields, where
// AddSampleEntry puts a samples: field the manifest doesn't have yet.
var manifestOrder = []string{"format_version", "platform", "software_version", "name", "command", "command_stem", "inputs", "provenance", "samples", "sensitive"}

// AddSampleEntry returns the manifest.yaml data with one more sample entry,
// name: meta. Every other field keeps its value, keys keep their order and
// comments are kept. The entry goes before the first sample with a larger
// name (last when there is none); a manifest with no samples: field gets
// one in the manifest's field order.
// The YAML is written again with two-space indentation, as StampManifest
// writes it. It writes nothing.
//
// It fails when data isn't a manifest the strict decoder loads, when the
// manifest has a sample of that name already, or when the result wouldn't
// load as the same manifest with the new entry.
func AddSampleEntry(data []byte, name string, meta SampleMeta) ([]byte, error) {
	before, err := ParseManifest(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	if _, ok := before.Samples[name]; ok {
		return nil, fmt.Errorf("%s already has a sample %s", ManifestFile, name)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s is not a mapping", ManifestFile)
	}
	root := doc.Content[0]
	samples := mappingValue(root, "samples")
	if samples == nil || (samples.Kind == yaml.ScalarNode && samples.Tag == "!!null") {
		node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		if samples != nil {
			*samples = *node
			node = samples
		} else {
			rank := slices.Index(manifestOrder, "samples")
			at := len(root.Content)
			for i := 0; i+1 < len(root.Content); i += 2 {
				if r := slices.Index(manifestOrder, root.Content[i].Value); r > rank {
					at = i
					break
				}
			}
			k := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "samples"}
			root.Content = slices.Insert(root.Content, at, k, node)
		}
		samples = node
	}
	if samples.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: samples is not a mapping", ManifestFile)
	}
	samples.Style = 0
	var entry yaml.Node
	if err := entry.Encode(meta); err != nil {
		return nil, err
	}
	at := len(samples.Content)
	for i := 0; i+1 < len(samples.Content); i += 2 {
		if samples.Content[i].Value > name {
			at = i
			break
		}
	}
	key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}
	samples.Content = slices.Insert(samples.Content, at, key, &entry)

	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	after, err := ParseManifest(b.Bytes())
	if err != nil {
		return nil, fmt.Errorf("the %s with sample %s doesn't load: %w", ManifestFile, name, err)
	}
	want := *before
	want.Samples = map[string]SampleMeta{}
	for k, v := range before.Samples {
		want.Samples[k] = v
	}
	want.Samples[name] = meta
	if !reflect.DeepEqual(&want, after) {
		return nil, fmt.Errorf("the %s with sample %s doesn't load as the same manifest with that sample", ManifestFile, name)
	}
	return b.Bytes(), nil
}

// SetSampleHardware returns the manifest data with sample name's hardware
// set to hardware (SampleMeta.Hardware, free text, information only; empty
// removes it). Only that sample's entry is written again; the rest of the
// YAML (comments, order) stays, with two-space indentation as
// AddSampleEntry writes it. It writes nothing.
//
// It fails when data isn't a manifest the strict decoder loads, when it has
// no sample of that name, when hardware holds a control character, or when
// the result wouldn't load as the same manifest with only that field
// changed.
func SetSampleHardware(data []byte, name, hardware string) ([]byte, error) {
	before, err := ParseManifest(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	meta, ok := before.Samples[name]
	if !ok {
		return nil, fmt.Errorf("%s has no sample %s", ManifestFile, name)
	}
	if err := NoControl("samples."+name+".hardware", hardware); err != nil {
		return nil, err
	}
	if meta.Hardware == hardware {
		return append([]byte{}, data...), nil
	}
	meta.Hardware = hardware
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s is not a mapping", ManifestFile)
	}
	samples := mappingValue(doc.Content[0], "samples")
	if samples == nil || samples.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: samples is not a mapping", ManifestFile)
	}
	entry := mappingValue(samples, name)
	if entry == nil {
		return nil, fmt.Errorf("%s has no sample %s", ManifestFile, name)
	}
	var fresh yaml.Node
	if err := fresh.Encode(meta); err != nil {
		return nil, err
	}
	fresh.HeadComment, fresh.LineComment, fresh.FootComment = entry.HeadComment, entry.LineComment, entry.FootComment
	*entry = fresh
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	after, err := ParseManifest(b.Bytes())
	if err != nil {
		return nil, fmt.Errorf("the %s with sample %s's hardware set doesn't load: %w", ManifestFile, name, err)
	}
	want := *before
	want.Samples = map[string]SampleMeta{}
	for k, v := range before.Samples {
		want.Samples[k] = v
	}
	want.Samples[name] = meta
	if !reflect.DeepEqual(&want, after) {
		return nil, fmt.Errorf("the %s with sample %s's hardware set doesn't load as the same manifest with only that changed", ManifestFile, name)
	}
	return b.Bytes(), nil
}
