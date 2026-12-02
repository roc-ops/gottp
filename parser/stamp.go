package parser

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"gopkg.in/yaml.v3"
)

// provenanceOrder is the order of provenance's fields in Provenance, where
// StampManifest puts a field the manifest doesn't have yet.
var provenanceOrder = []string{
	"generator", "model_id", "model_version", "generator_version", "gottp_version",
	"created", "accepted", "human_edited", "reference_doc", "allowlist_version", "previous",
}

// AcceptedTime is how Approve writes provenance.accepted: RFC 3339 in UTC,
// to the second.
func AcceptedTime(t time.Time) string {
	return t.UTC().Truncate(time.Second).Format(time.RFC3339)
}

// StampManifest returns the manifest.yaml data with provenance.gottp_version
// set to gottpVersion and, when accepted isn't empty, provenance.accepted
// set to accepted (an RFC 3339 timestamp). It changes nothing else: every
// other field keeps its value, keys keep their order and comments are
// kept. A field the manifest doesn't have yet goes in Provenance's field
// order. The YAML is written again with two-space indentation, so other
// layout (indentation, blank lines inside a mapping, flow style) may be
// normalised. Approve and stamp use it; it writes nothing.
//
// It fails when data isn't a manifest the strict decoder loads, or when
// the result wouldn't load as the same manifest with the new stamp.
func StampManifest(data []byte, gottpVersion, accepted string) ([]byte, error) {
	if gottpVersion == "" {
		return nil, errors.New("no gottp version to stamp")
	}
	before, err := ParseManifest(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	prov := mappingValue(doc.Content[0], "provenance")
	if prov == nil || prov.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: provenance is not a mapping", ManifestFile)
	}
	setScalar(prov, "gottp_version", gottpVersion)
	if accepted != "" {
		setScalar(prov, "accepted", accepted)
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
		return nil, fmt.Errorf("the stamped %s doesn't load: %w", ManifestFile, err)
	}
	want := *before
	want.Provenance.GottpVersion = gottpVersion
	if accepted != "" {
		want.Provenance.Accepted = accepted
	}
	if !reflect.DeepEqual(&want, after) {
		return nil, fmt.Errorf("the stamped %s doesn't load as the same manifest", ManifestFile)
	}
	return b.Bytes(), nil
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

// setScalar sets provenance key to the string value, adding the key in
// provenanceOrder's place when it's missing. A value that would read as
// another YAML type is quoted.
func setScalar(m *yaml.Node, key, value string) {
	if v := mappingValue(m, key); v != nil {
		*v = yaml.Node{Kind: yaml.ScalarNode, Tag: strTag(value), Value: value, LineComment: v.LineComment, HeadComment: v.HeadComment, FootComment: v.FootComment}
		return
	}
	rank := slices.Index(provenanceOrder, key)
	at := 0
	for i := 0; i+1 < len(m.Content); i += 2 {
		if r := slices.Index(provenanceOrder, m.Content[i].Value); r >= 0 && r < rank {
			at = i + 2
		}
	}
	k := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	v := &yaml.Node{Kind: yaml.ScalarNode, Tag: strTag(value), Value: value}
	m.Content = slices.Insert(m.Content, at, k, v)
}

// strTag is the tag a stamped value is written with: plain for a
// timestamp, which the strict decoder reads as a string and the manifest's
// own examples write plain, and !!str (quoted if it must be) otherwise.
func strTag(value string) string {
	if timestampRe.MatchString(value) {
		return "!!timestamp"
	}
	return "!!str"
}
