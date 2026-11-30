package variable

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// UnmarshalYAML is yaml.Unmarshal that reads a mapping that repeats a key
// as PyYAML's safe_load does: the last value wins, at the place of the
// first. Python TTP loads YAML with safe_load; yaml.v3 rejects a repeated
// key ("mapping key already defined").
func UnmarshalYAML(data []byte, out interface{}) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if doc.Kind == 0 {
		// An empty document: let yaml.Unmarshal set out as it does.
		return yaml.Unmarshal(data, out)
	}
	if err := yamlBinary(&doc, map[*yaml.Node]bool{}); err != nil {
		return err
	}
	dedupeYAMLKeys(&doc, map[*yaml.Node]bool{})
	return doc.Decode(out)
}

// yamlBinary fails on a !!binary value under n, which PyYAML loads as
// bytes, as a bytes literal in <vars> fails (#242): gottp has no value
// for bytes, and yaml.v3 would load other text.
func yamlBinary(n *yaml.Node, seen map[*yaml.Node]bool) error {
	if n == nil || seen[n] {
		return nil
	}
	seen[n] = true
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!binary" {
		return fmt.Errorf("line %d: a !!binary value, which Python TTP (PyYAML) loads as bytes: %w", n.Line, ErrBytesVar)
	}
	for _, c := range n.Content {
		if err := yamlBinary(c, seen); err != nil {
			return err
		}
	}
	return yamlBinary(n.Alias, seen)
}

// dedupeYAMLKeys removes the repeated keys of every mapping under n,
// keeping the first key with the last value. Keys are compared as a Python
// dict compares the values they load as: 1, 0x1, 1.0 and true are the same
// key, 1 and "1" are not. A key that isn't a scalar is left alone. Several
// << merge keys in one mapping become one, at the place of the first, that
// merges what they merge as PyYAML does (see mergeYAMLMergeKeys).
func dedupeYAMLKeys(n *yaml.Node, seen map[*yaml.Node]bool) {
	if n == nil || seen[n] {
		return
	}
	seen[n] = true
	for _, c := range n.Content {
		dedupeYAMLKeys(c, seen)
	}
	if n.Kind != yaml.MappingNode || len(n.Content) < 4 {
		return
	}
	at := map[string]int{} // key -> index of its first key node in kept
	kept := n.Content[:0:0]
	mergeAt := -1
	var merges []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if isYAMLMergeKey(k) {
			merges = append(merges, v)
			if mergeAt >= 0 {
				continue
			}
			mergeAt = len(kept)
		} else if id, ok := yamlKeyID(k); ok {
			if j, dup := at[id]; dup {
				kept[j+1] = v
				continue
			}
			at[id] = len(kept)
		}
		kept = append(kept, k, v)
	}
	if len(merges) > 1 {
		kept[mergeAt+1] = mergeYAMLMergeKeys(merges)
	}
	n.Content = kept
}

// mergeYAMLMergeKeys is one << value that merges what the << values
// merge, in a mapping that repeats <<. PyYAML's flatten_mapping merges
// each << in turn, a later one's keys replacing an earlier one's, and the
// mappings of a list last to first; yaml.v3 merges a list's mappings with
// the first one's keys winning. So the list is every merged mapping, the
// one PyYAML merges last first.
func mergeYAMLMergeKeys(vs []*yaml.Node) *yaml.Node {
	var order []*yaml.Node // in the order PyYAML merges them
	for _, v := range vs {
		target := v
		if target.Kind == yaml.AliasNode && target.Alias != nil {
			target = target.Alias
		}
		if target.Kind == yaml.SequenceNode {
			for i := len(target.Content) - 1; i >= 0; i-- {
				order = append(order, target.Content[i])
			}
			continue
		}
		order = append(order, v)
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for i := len(order) - 1; i >= 0; i-- {
		seq.Content = append(seq.Content, order[i])
	}
	return seq
}

// isYAMLMergeKey reports whether k is the << merge key.
func isYAMLMergeKey(k *yaml.Node) bool {
	return k.Kind == yaml.ScalarNode && (k.Tag == "!!merge" || (k.Tag == "" && k.Value == "<<"))
}

// yamlKeyID is a mapping key's identity: its loaded value and type.
func yamlKeyID(k *yaml.Node) (string, bool) {
	if k.Kind != yaml.ScalarNode || isYAMLMergeKey(k) {
		return "", false
	}
	var v interface{}
	if err := k.Decode(&v); err != nil {
		return "", false
	}
	return pyKeyIdentity(v), true
}
