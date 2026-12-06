package parser

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strconv"

	"gopkg.in/yaml.v3"
)

// sampleOrder is the order of a sample entry's fields in SampleMeta, where
// MarkAnonymized puts a field the entry doesn't have yet.
var sampleOrder = []string{
	"software_version", "version_source", "version_evidence",
	"anonymized", "anonymizer_rules_version", "expect_empty",
}

// MarkAnonymized returns the manifest.yaml data with each named sample's
// entry marked anonymized: true, with anonymizer_rules_version set to
// rulesVersion. It changes nothing else: every other field keeps its value,
// keys keep their order and comments are kept (the YAML is written again
// with two-space indentation, as StampManifest writes it). The anonymizer
// uses it; it writes nothing.
//
// It fails when data isn't a manifest the strict decoder loads, when a
// name has no sample entry, when a sample is already marked anonymized (the
// anonymizer never anonymizes a sample twice), or when the result wouldn't
// load as the same manifest with only those fields changed.
func MarkAnonymized(data []byte, samples []string, rulesVersion int) ([]byte, error) {
	if len(samples) == 0 {
		return nil, errors.New("no sample to mark anonymized")
	}
	if rulesVersion < 1 {
		return nil, fmt.Errorf("anonymizer rules version %d must be 1 or more", rulesVersion)
	}
	before, err := ParseManifest(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	entries := mappingValue(doc.Content[0], "samples")
	want := *before
	want.Samples = map[string]SampleMeta{}
	for k, v := range before.Samples {
		want.Samples[k] = v
	}
	names := slices.Clone(samples)
	sort.Strings(names)
	for _, name := range names {
		meta, ok := before.Samples[name]
		if !ok {
			return nil, fmt.Errorf("%s: no sample entry %q", ManifestFile, name)
		}
		if meta.Anonymized {
			return nil, fmt.Errorf("%s: sample %q is already anonymized", ManifestFile, name)
		}
		entry := mappingValue(entries, name)
		if entry == nil || entry.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s: samples.%s is not a mapping", ManifestFile, name)
		}
		setSampleField(entry, "anonymized", "!!bool", "true")
		setSampleField(entry, "anonymizer_rules_version", "!!int", strconv.Itoa(rulesVersion))
		v := rulesVersion
		meta.Anonymized, meta.AnonymizerRulesVersion = true, &v
		want.Samples[name] = meta
	}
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
		return nil, fmt.Errorf("the marked %s doesn't load: %w", ManifestFile, err)
	}
	if !reflect.DeepEqual(&want, after) {
		return nil, fmt.Errorf("the marked %s doesn't load as the same manifest", ManifestFile)
	}
	return b.Bytes(), nil
}

// setSampleField sets a sample entry's key to a plain scalar, adding the key
// in sampleOrder's place when it's missing.
func setSampleField(m *yaml.Node, key, tag, value string) {
	if v := mappingValue(m, key); v != nil {
		*v = yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value, LineComment: v.LineComment, HeadComment: v.HeadComment, FootComment: v.FootComment}
		return
	}
	rank := slices.Index(sampleOrder, key)
	at := 0
	for i := 0; i+1 < len(m.Content); i += 2 {
		if r := slices.Index(sampleOrder, m.Content[i].Value); r >= 0 && r < rank {
			at = i + 2
		}
	}
	k := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	v := &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value}
	m.Content = slices.Insert(m.Content, at, k, v)
}
