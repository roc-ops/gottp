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
	dedupeYAMLKeys(&doc, map[*yaml.Node]bool{})
	return doc.Decode(out)
}

// dedupeYAMLKeys removes the repeated keys of every mapping under n,
// keeping the first key with the last value. Keys are compared by the
// value they load as (so 1 and 0x1 are the same key, 1 and "1" are not), as
// a Python dict compares them; a key that isn't a scalar, and the << merge
// key, are left alone.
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
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		id, ok := yamlKeyID(k)
		if ok {
			if j, dup := at[id]; dup {
				kept[j+1] = v
				continue
			}
			at[id] = len(kept)
		}
		kept = append(kept, k, v)
	}
	n.Content = kept
}

// yamlKeyID is a mapping key's identity: its loaded value and type.
func yamlKeyID(k *yaml.Node) (string, bool) {
	if k.Kind != yaml.ScalarNode || k.Tag == "!!merge" || (k.Tag == "" && k.Value == "<<") {
		return "", false
	}
	var v interface{}
	if err := k.Decode(&v); err != nil {
		return "", false
	}
	return fmt.Sprintf("%T:%v", v, v), true
}
