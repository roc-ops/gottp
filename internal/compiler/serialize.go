package compiler

import (
	"bytes"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"reflect"

	"gopkg.in/yaml.v3"
)

func init() {
	// JSON lookups and vars keep integers beyond int as *big.Int.
	gob.Register(new(big.Int))
	// Lookup data and vars hold these in interface{} slots.
	gob.Register(map[string]interface{}{})
	gob.Register([]interface{}{})
}

// SerializationFormat represents the format for serialization
type SerializationFormat string

const (
	FormatGob  SerializationFormat = "gob"
	FormatJSON SerializationFormat = "json"
	FormatYAML SerializationFormat = "yaml"
)

// SaveCompiledTemplate saves a compiled template to a writer
func SaveCompiledTemplate(compiled *CompiledTemplate, w io.Writer, format SerializationFormat) error {
	switch format {
	case FormatGob:
		encoder := gob.NewEncoder(w)
		return encoder.Encode(compiled)
	case FormatJSON:
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		return encoder.Encode(encodableCopy(reflect.ValueOf(compiled), nil).Interface())
	case FormatYAML:
		v, err := yamlEncodable(compiled)
		if err != nil {
			return err
		}
		encoder := yaml.NewEncoder(w)
		defer encoder.Close()
		return encoder.Encode(v)
	default:
		return fmt.Errorf("unsupported format: %s", format)
	}
}

// LoadCompiledTemplate loads a compiled template from a reader
func LoadCompiledTemplate(r io.Reader, format SerializationFormat) (*CompiledTemplate, error) {
	compiled := &CompiledTemplate{}

	switch format {
	case FormatGob:
		decoder := gob.NewDecoder(r)
		if err := decoder.Decode(compiled); err != nil {
			return nil, fmt.Errorf("failed to decode gob: %w", err)
		}
	case FormatJSON:
		decoder := json.NewDecoder(r)
		decoder.UseNumber()
		if err := decoder.Decode(compiled); err != nil {
			return nil, fmt.Errorf("failed to decode JSON: %w", err)
		}
		restoreNumbers(reflect.ValueOf(compiled))
	case FormatYAML:
		decoder := yaml.NewDecoder(r)
		if err := decoder.Decode(compiled); err != nil {
			return nil, fmt.Errorf("failed to decode YAML: %w", err)
		}
		restoreNumbers(reflect.ValueOf(compiled))
	default:
		return nil, fmt.Errorf("unsupported format: %s", format)
	}

	// The indicator profile is derived, not saved: rebuild it so a template
	// saved under older rules also gets the current (Python TTP) ones.
	compiled.rebuildProfiles()
	compiled.fillNamedVars()
	return compiled, nil
}

// SaveCompiledTemplateToBytes saves a compiled template to bytes
func SaveCompiledTemplateToBytes(compiled *CompiledTemplate, format SerializationFormat) ([]byte, error) {
	var buf bytes.Buffer
	if err := SaveCompiledTemplate(compiled, &buf, format); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// LoadCompiledTemplateFromBytes loads a compiled template from bytes
func LoadCompiledTemplateFromBytes(data []byte, format SerializationFormat) (*CompiledTemplate, error) {
	return LoadCompiledTemplate(bytes.NewReader(data), format)
}


// rebuildProfiles recomputes the indicator profile of every group, including
// nested groups and child templates' groups.
func (t *CompiledTemplate) rebuildProfiles() {
	for _, g := range t.Groups {
		g.RebuildProfile()
	}
	for _, child := range t.Templates {
		child.rebuildProfiles()
	}
}

// fillNamedVars gives a template saved before named <vars> tags' variables
// were template variables (gottp v0.1.13 and earlier, which kept them only in
// VarsWithName, and didn't set NamedVarsInVars) the Vars a fresh compile
// gives it. Python TTP's parse_vars updates the template variables with each
// <vars> tag in template order, so a later tag's value wins; such a blob
// keeps no order between its unnamed and named tags, so the named tags are
// applied in order after the unnamed ones, the usual layout. A child
// template's variables then fill in the names the template lacks, as
// CompileTemplate merges them.
func (t *CompiledTemplate) fillNamedVars() {
	childNamed := 0
	for _, child := range t.Templates {
		child.fillNamedVars()
		childNamed += len(child.VarsWithName)
	}
	if t.NamedVarsInVars {
		return
	}
	t.NamedVarsInVars = true
	// CompileTemplate appends each child's VarsWithName after the
	// template's own.
	own := len(t.VarsWithName) - childNamed
	if own < 0 {
		own = 0
	}
	for _, vw := range t.VarsWithName[:own] {
		for k, v := range vw.Vars {
			if t.Vars == nil {
				t.Vars = make(map[string]interface{})
			}
			t.Vars[k] = v
		}
	}
	for _, child := range t.Templates {
		for k, v := range child.Vars {
			if _, ok := t.Vars[k]; !ok {
				if t.Vars == nil {
					t.Vars = make(map[string]interface{})
				}
				t.Vars[k] = v
			}
		}
	}
}
