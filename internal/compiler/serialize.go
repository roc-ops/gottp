package compiler

import (
	"bytes"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"reflect"
	"slices"
	"sort"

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
	compiled = compiled.forSave()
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

	compiled.expandSharedOrders()
	// The indicator profile is derived, not saved: rebuild it so a template
	// saved under older rules also gets the current (Python TTP) ones.
	compiled.rebuildProfiles()
	// A root marked Sandbox marks its child templates (and Own), which
	// each run with their own Runtime: bytes made by hand can mark the
	// root only.
	if compiled.Sandbox {
		compiled.SetSandbox()
	}
	if err := compiled.checkOldLoaders(); err != nil {
		return nil, err
	}
	compiled.checkKeyOrderSaved()
	compiled.markLoaded()
	compiled.fillNamedVars()
	compiled.fillTemplateIndex()
	compiled.fillOutputSettingOrder()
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

// markLoaded marks t, its child templates and Own as loaded from a save
// (Loaded).
func (t *CompiledTemplate) markLoaded() {
	t.loaded = true
	for _, child := range t.Templates {
		child.markLoaded()
	}
	if t.Own != nil {
		t.Own.markLoaded()
	}
}

// Loaded reports whether t was loaded from a save (LoadCompiledTemplate)
// rather than compiled from its text.
func (t *CompiledTemplate) Loaded() bool { return t.loaded }

// rebuildProfiles recomputes the indicator profile of every group, including
// nested groups, child templates' groups and the template's own (Own).
func (t *CompiledTemplate) rebuildProfiles() {
	for _, g := range t.Groups {
		g.RebuildProfile()
	}
	for _, child := range t.Templates {
		child.rebuildProfiles()
	}
	if t.Own != nil {
		t.Own.rebuildProfiles()
	}
}

// fillOutputSettingOrder sets CompiledOutput.SettingOrder on a loaded
// template saved before it existed (gottp v0.1.14 and earlier, which have
// no FuncAttrs either, and unreleased builds whose FuncAttrs held only the
// functions, macro, deepdiff and validate_yangson tag attributes), so the
// output functions written as settings run as a fresh compile runs them,
// and a traverse= attribute or a deepdiff in the tag's body isn't dropped. The order of its other settings
// wasn't saved, so they follow the FuncAttrs (or the functions and macro
// attributes, in the order MacroBeforeFunctions gives) in sorted order;
// saving the template again from its text keeps the tag's order.
func (t *CompiledTemplate) fillOutputSettingOrder() {
	for _, o := range t.Outputs {
		if len(o.SettingOrder) > 0 || len(o.Attributes) == 0 {
			continue
		}
		order := slices.Clone(o.FuncAttrs)
		if len(order) == 0 {
			order = []string{"functions", "macro"}
			if o.MacroBeforeFunctions {
				order = []string{"macro", "functions"}
			}
			order = slices.DeleteFunc(order, func(k string) bool {
				_, ok := o.Attributes[k]
				return !ok
			})
		}
		var rest []string
		for k := range o.Attributes {
			if !slices.Contains(order, k) {
				rest = append(rest, k)
			}
		}
		sort.Strings(rest)
		o.SettingOrder = append(order, rest...)
	}
	for _, child := range t.Templates {
		child.fillOutputSettingOrder()
	}
}

// fillTemplateIndex sets CompiledGroup.Template and CompiledInput.Template
// on a loaded template as CompileTemplate sets them, so a template saved
// before they existed (gottp v0.1.13 and earlier) routes its inputs within
// each child <template> too, as a fresh compile does. The layout gives them:
// CompileTemplate appends each child's Groups and Inputs, in child order,
// after the template's own, so the last len(Templates[i].Groups) groups
// before those of the later children are child i's (Template i+1), and the
// rest are the template's own (Template 0). A child's own child templates'
// groups are among the child's, so they get i+1 too. It sets every index,
// so it is idempotent and runs on every load.
func (t *CompiledTemplate) fillTemplateIndex() {
	ownGroups, ownInputs := len(t.Groups), len(t.Inputs)
	for _, child := range t.Templates {
		ownGroups -= len(child.Groups)
		ownInputs -= len(child.Inputs)
	}
	if ownGroups < 0 || ownInputs < 0 {
		return // not CompileTemplate's layout
	}
	for _, g := range t.Groups[:ownGroups] {
		g.Template = 0
	}
	for _, in := range t.Inputs[:ownInputs] {
		in.Template = 0
	}
	gi, ii := ownGroups, ownInputs
	for ci, child := range t.Templates {
		child.setTemplateIndex(ci + 1)
		for _, g := range t.Groups[gi : gi+len(child.Groups)] {
			g.Template = ci + 1
		}
		for _, in := range t.Inputs[ii : ii+len(child.Inputs)] {
			in.Template = ci + 1
		}
		gi += len(child.Groups)
		ii += len(child.Inputs)
	}
}

// setTemplateIndex sets the Template of every group and input of t and of
// its child templates to index, as CompileTemplate's hoisting into t's
// parent leaves them.
func (t *CompiledTemplate) setTemplateIndex(index int) {
	for _, g := range t.Groups {
		g.Template = index
	}
	for _, in := range t.Inputs {
		in.Template = index
	}
	for _, child := range t.Templates {
		child.setTemplateIndex(index)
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

// forSave returns the template as it is saved: a copy whose variables'
// and lookups' key orders hold each distinct order once
// (VarsKeyOrderShared, CompiledLookup.KeyOrderShared), and the same for
// its child templates and Own. t doesn't change.
func (t *CompiledTemplate) forSave() *CompiledTemplate {
	if t == nil {
		return nil
	}
	c := *t
	if len(c.VarsKeyOrder) > 0 {
		c.VarsKeyOrderShared = c.VarsKeyOrder.Share(c.Vars)
		c.VarsKeyOrder = nil
	}
	if len(c.Lookups) > 0 {
		c.Lookups = make([]*CompiledLookup, len(t.Lookups))
		for i, l := range t.Lookups {
			if l == nil || len(l.KeyOrder) == 0 {
				c.Lookups[i] = l
				continue
			}
			lc := *l
			data, _ := l.Data.(map[string]interface{})
			lc.KeyOrderShared = l.KeyOrder.Share(data)
			lc.KeyOrder = nil
			c.Lookups[i] = &lc
		}
	}
	if len(c.Templates) > 0 {
		c.Templates = make([]*CompiledTemplate, len(t.Templates))
		for i, child := range t.Templates {
			c.Templates[i] = child.forSave()
		}
	}
	c.Own = t.Own.forSave()
	return &c
}

// expandSharedOrders moves the key orders a template was saved with
// (forSave) back to VarsKeyOrder and CompiledLookup.KeyOrder, in t, its
// child templates and Own.
func (t *CompiledTemplate) expandSharedOrders() {
	if t == nil {
		return
	}
	if t.VarsKeyOrderShared != nil {
		o := t.VarsKeyOrderShared.Expand(t.Vars)
		if t.VarsKeyOrder == nil {
			t.VarsKeyOrder = o
		} else {
			for name, sub := range o {
				t.VarsKeyOrder[name] = sub
			}
		}
		t.VarsKeyOrderShared = nil
	}
	for _, l := range t.Lookups {
		if l != nil && l.KeyOrderShared != nil {
			data, _ := l.Data.(map[string]interface{})
			o := l.KeyOrderShared.Expand(data)
			if l.KeyOrder == nil {
				l.KeyOrder = o
			} else {
				for name, sub := range o {
					l.KeyOrder[name] = sub
				}
			}
			l.KeyOrderShared = nil
		}
	}
	for _, child := range t.Templates {
		child.expandSharedOrders()
	}
	t.Own.expandSharedOrders()
}
