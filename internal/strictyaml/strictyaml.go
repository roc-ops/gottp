// Package strictyaml decodes one YAML document into a Go struct and fails
// loudly on anything a loose decode would let through: unknown fields,
// duplicate keys, aliases, more than one document, and scalars whose YAML
// type doesn't match the Go field (a bare 15.2 for a string field, which a
// JSON Schema validator would read as a number).
//
// Field names come from `yaml` struct tags. A `!!timestamp` scalar is read as
// a string, as JSON Schema tools treat it.
package strictyaml

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Decode decodes data, which must hold exactly one YAML mapping document,
// into out (a pointer to a struct).
func Decode(data []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("file is empty")
		}
		return err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return fmt.Errorf("line %d: more than one YAML document", extra.Line)
	} else if !errors.Is(err, io.EOF) {
		return err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return errors.New("file is empty")
	}
	root := doc.Content[0]
	rv := reflect.ValueOf(out)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return errors.New("strictyaml: out must be a non-nil pointer")
	}
	if err := check(root, rv.Type().Elem(), ""); err != nil {
		return err
	}
	return root.Decode(out)
}

// NodeChecker is a type whose YAML value may take more than one form (a
// boolean or a list, say). Decode calls CheckYAML in place of its own type
// checks on the type's node, and the type decodes itself (as a
// yaml.Unmarshaler). CheckYAML is called on the zero value.
type NodeChecker interface {
	CheckYAML(n *yaml.Node) error
}

var nodeCheckerType = reflect.TypeOf((*NodeChecker)(nil)).Elem()

func check(n *yaml.Node, t reflect.Type, path string) error {
	where := func() string {
		if path == "" {
			return fmt.Sprintf("line %d", n.Line)
		}
		return fmt.Sprintf("line %d: %s", n.Line, path)
	}
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return fmt.Errorf("%s: YAML anchors and aliases are not allowed", where())
	}
	if n.Tag == "!!null" {
		return fmt.Errorf("%s: value is empty (null)", where())
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if reflect.PointerTo(t).Implements(nodeCheckerType) {
		if err := reflect.New(t).Interface().(NodeChecker).CheckYAML(n); err != nil {
			return fmt.Errorf("%s: %w", where(), err)
		}
		return nil
	}
	switch t.Kind() {
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return fmt.Errorf("%s: want a mapping, got %s", where(), describe(n))
		}
		fields := structFields(t)
		seen := map[string]int{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind != yaml.ScalarNode || k.Tag != "!!str" {
				return fmt.Errorf("line %d: %s: keys must be strings", k.Line, joinPath(path, k.Value))
			}
			if line, dup := seen[k.Value]; dup {
				return fmt.Errorf("line %d: key %q already defined at line %d", k.Line, joinPath(path, k.Value), line)
			}
			seen[k.Value] = k.Line
			ft, ok := fields[k.Value]
			if !ok {
				return fmt.Errorf("line %d: unknown field %q (known fields: %s)", k.Line, joinPath(path, k.Value), knownList(fields))
			}
			if err := check(v, ft, joinPath(path, k.Value)); err != nil {
				return err
			}
		}
		return nil
	case reflect.Map:
		if n.Kind != yaml.MappingNode {
			return fmt.Errorf("%s: want a mapping, got %s", where(), describe(n))
		}
		seen := map[string]int{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			switch {
			case isInt(t.Key().Kind()):
				if k.Kind != yaml.ScalarNode || k.Tag != "!!int" {
					return fmt.Errorf("line %d: %s: keys must be integers, got %s", k.Line, path, describe(k))
				}
			case k.Kind != yaml.ScalarNode || k.Tag != "!!str":
				return fmt.Errorf("line %d: %s: keys must be strings, got %s", k.Line, path, describe(k))
			}
			if line, dup := seen[k.Value]; dup {
				return fmt.Errorf("line %d: key %q already defined at line %d", k.Line, joinPath(path, k.Value), line)
			}
			seen[k.Value] = k.Line
			if err := check(v, t.Elem(), joinPath(path, k.Value)); err != nil {
				return err
			}
		}
		return nil
	case reflect.Slice:
		if n.Kind != yaml.SequenceNode {
			return fmt.Errorf("%s: want a list, got %s", where(), describe(n))
		}
		for i, c := range n.Content {
			if err := check(c, t.Elem(), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		return nil
	case reflect.String:
		if n.Kind != yaml.ScalarNode || (n.Tag != "!!str" && n.Tag != "!!timestamp") {
			return fmt.Errorf("%s: want a string, got %s (quote it)", where(), describe(n))
		}
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n.Kind != yaml.ScalarNode || n.Tag != "!!int" {
			return fmt.Errorf("%s: want an integer, got %s", where(), describe(n))
		}
		return nil
	case reflect.Bool:
		if n.Kind != yaml.ScalarNode || n.Tag != "!!bool" {
			return fmt.Errorf("%s: want true or false, got %s", where(), describe(n))
		}
		return nil
	}
	return fmt.Errorf("strictyaml: unsupported Go type %s", t)
}

func isInt(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

func describe(n *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		return "a mapping"
	case yaml.SequenceNode:
		return "a list"
	case yaml.ScalarNode:
		return fmt.Sprintf("%s %q", strings.TrimPrefix(n.Tag, "!!"), n.Value)
	}
	return "an unsupported node"
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func structFields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = strings.ToLower(f.Name)
		}
		out[name] = f.Type
	}
	return out
}

func knownList(fields map[string]reflect.Type) string {
	names := make([]string, 0, len(fields))
	for k := range fields {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}
