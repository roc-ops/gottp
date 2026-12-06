// Package jsonschema validates JSON values against the subset of JSON Schema
// (draft 2020-12) that gottp's published schemas use. It exists so tests can
// check the published schemas against the strict decoders without a new
// dependency. A schema using a keyword outside the subset is rejected, so a
// schema can never pass by being partly ignored.
package jsonschema

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Schema is a compiled schema.
type Schema struct {
	root map[string]any
}

var known = map[string]bool{
	"$schema": true, "$id": true, "$comment": true, "title": true, "description": true,
	"$defs": true, "$ref": true, "type": true, "properties": true, "required": true,
	"additionalProperties": true, "propertyNames": true, "enum": true, "const": true,
	"pattern": true, "minLength": true, "minimum": true, "items": true, "allOf": true,
	"if": true, "then": true, "else": true, "not": true, "examples": true, "default": true,
	"minProperties": true, "minItems": true, "uniqueItems": true,
}

// Compile parses a JSON schema document.
func Compile(data []byte) (*Schema, error) {
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	s := &Schema{root: root}
	if err := s.lint(root, "#"); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Schema) lint(node any, at string) error {
	switch v := node.(type) {
	case bool:
		return nil
	case map[string]any:
		for k, sub := range v {
			if !known[k] {
				return fmt.Errorf("%s: unsupported keyword %q", at, k)
			}
			switch k {
			case "properties", "$defs":
				m, ok := sub.(map[string]any)
				if !ok {
					return fmt.Errorf("%s/%s: want an object", at, k)
				}
				for name, ps := range m {
					if err := s.lint(ps, at+"/"+k+"/"+name); err != nil {
						return err
					}
				}
			case "additionalProperties", "propertyNames", "items", "if", "then", "else", "not":
				if err := s.lint(sub, at+"/"+k); err != nil {
					return err
				}
			case "allOf":
				for i, ps := range sub.([]any) {
					if err := s.lint(ps, fmt.Sprintf("%s/allOf/%d", at, i)); err != nil {
						return err
					}
				}
			case "pattern":
				if _, err := regexp.Compile(sub.(string)); err != nil {
					return fmt.Errorf("%s/pattern: %v", at, err)
				}
			case "$ref":
				if _, err := s.resolve(sub.(string)); err != nil {
					return fmt.Errorf("%s: %v", at, err)
				}
			}
		}
		return nil
	}
	return fmt.Errorf("%s: a schema must be an object or a boolean", at)
}

func (s *Schema) resolve(ref string) (any, error) {
	name, ok := strings.CutPrefix(ref, "#/$defs/")
	if !ok {
		return nil, fmt.Errorf("unsupported $ref %q", ref)
	}
	defs, _ := s.root["$defs"].(map[string]any)
	d, ok := defs[name]
	if !ok {
		return nil, fmt.Errorf("unknown $ref %q", ref)
	}
	return d, nil
}

// Validate reports the first way v breaks the schema, or nil.
func (s *Schema) Validate(v any) error {
	return s.validate(s.root, v, "")
}

func (s *Schema) validate(node any, v any, at string) error {
	if b, ok := node.(bool); ok {
		if !b {
			return fmt.Errorf("%s: not allowed", loc(at))
		}
		return nil
	}
	sch := node.(map[string]any)
	if ref, ok := sch["$ref"].(string); ok {
		d, err := s.resolve(ref)
		if err != nil {
			return err
		}
		if err := s.validate(d, v, at); err != nil {
			return err
		}
	}
	if t, ok := sch["type"]; ok {
		if !typeOK(t, v) {
			return fmt.Errorf("%s: want type %v, got %s", loc(at), t, typeName(v))
		}
	}
	if c, ok := sch["const"]; ok && !equal(c, v) {
		return fmt.Errorf("%s: want %v", loc(at), c)
	}
	if e, ok := sch["enum"].([]any); ok {
		found := false
		for _, c := range e {
			if equal(c, v) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%s: %v is not one of %v", loc(at), v, e)
		}
	}
	if str, ok := v.(string); ok {
		if p, ok := sch["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(str) {
			return fmt.Errorf("%s: %q does not match %s", loc(at), str, p)
		}
		if m, ok := sch["minLength"].(float64); ok && float64(len([]rune(str))) < m {
			return fmt.Errorf("%s: shorter than %v", loc(at), m)
		}
	}
	if n, ok := number(v); ok {
		if m, ok := sch["minimum"].(float64); ok && n < m {
			return fmt.Errorf("%s: below minimum %v", loc(at), m)
		}
	}
	if obj, ok := v.(map[string]any); ok {
		if m, ok := sch["minProperties"].(float64); ok && float64(len(obj)) < m {
			return fmt.Errorf("%s: fewer than %v properties", loc(at), m)
		}
		if req, ok := sch["required"].([]any); ok {
			for _, r := range req {
				if _, ok := obj[r.(string)]; !ok {
					return fmt.Errorf("%s: missing required property %q", loc(at), r)
				}
			}
		}
		props, _ := sch["properties"].(map[string]any)
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if pn, ok := sch["propertyNames"]; ok {
				if err := s.validate(pn, k, at+"/"+k+" (name)"); err != nil {
					return err
				}
			}
			if ps, ok := props[k]; ok {
				if err := s.validate(ps, obj[k], at+"/"+k); err != nil {
					return err
				}
			} else if ap, ok := sch["additionalProperties"]; ok {
				if b, isBool := ap.(bool); isBool && !b {
					return fmt.Errorf("%s: unknown property %q", loc(at), k)
				}
				if err := s.validate(ap, obj[k], at+"/"+k); err != nil {
					return err
				}
			}
		}
	}
	if arr, ok := v.([]any); ok {
		if m, ok := sch["minItems"].(float64); ok && float64(len(arr)) < m {
			return fmt.Errorf("%s: fewer than %v items", loc(at), m)
		}
		if u, ok := sch["uniqueItems"].(bool); ok && u {
			for i := range arr {
				for j := 0; j < i; j++ {
					if equal(arr[i], arr[j]) {
						return fmt.Errorf("%s: items %d and %d are equal", loc(at), j, i)
					}
				}
			}
		}
		if it, ok := sch["items"]; ok {
			for i, e := range arr {
				if err := s.validate(it, e, at+"/"+strconv.Itoa(i)); err != nil {
					return err
				}
			}
		}
	}
	if all, ok := sch["allOf"].([]any); ok {
		for _, sub := range all {
			if err := s.validate(sub, v, at); err != nil {
				return err
			}
		}
	}
	if not, ok := sch["not"]; ok {
		if s.validate(not, v, at) == nil {
			return fmt.Errorf("%s: matches a schema it must not", loc(at))
		}
	}
	if cond, ok := sch["if"]; ok {
		if s.validate(cond, v, at) == nil {
			if th, ok := sch["then"]; ok {
				return s.validate(th, v, at)
			}
		} else if el, ok := sch["else"]; ok {
			return s.validate(el, v, at)
		}
	}
	return nil
}

func loc(at string) string {
	if at == "" {
		return "/"
	}
	return at
}

func typeOK(t any, v any) bool {
	switch tt := t.(type) {
	case string:
		return isType(tt, v)
	case []any:
		for _, x := range tt {
			if isType(x.(string), v) {
				return true
			}
		}
	}
	return false
}

func isType(t string, v any) bool {
	switch t {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "null":
		return v == nil
	case "number":
		_, ok := number(v)
		return ok
	case "integer":
		n, ok := number(v)
		return ok && n == math.Trunc(n)
	}
	return false
}

func typeName(v any) string {
	switch v.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case bool:
		return "boolean"
	case nil:
		return "null"
	}
	if _, ok := number(v); ok {
		return "number"
	}
	return fmt.Sprintf("%T", v)
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	}
	return 0, false
}

func equal(a, b any) bool {
	if x, ok := number(a); ok {
		y, ok := number(b)
		return ok && x == y
	}
	return fmt.Sprint(a) == fmt.Sprint(b) && typeName(a) == typeName(b)
}

// FromYAML converts one YAML document to the JSON value a YAML-aware JSON
// Schema tool sees: timestamps stay strings, as YAML 1.2's core schema reads
// them.
func FromYAML(data []byte) (any, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, nil
	}
	return fromNode(doc.Content[0])
}

func fromNode(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.AliasNode:
		return fromNode(n.Alias)
	case yaml.MappingNode:
		m := map[string]any{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			v, err := fromNode(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			m[n.Content[i].Value] = v
		}
		return m, nil
	case yaml.SequenceNode:
		out := []any{}
		for _, c := range n.Content {
			v, err := fromNode(c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!null":
			return nil, nil
		case "!!bool", "!!int", "!!float":
			var v any
			if err := n.Decode(&v); err != nil {
				return nil, err
			}
			if i, ok := v.(int); ok {
				return int64(i), nil
			}
			return v, nil
		default:
			return n.Value, nil
		}
	}
	return nil, errors.New("unsupported YAML node")
}
