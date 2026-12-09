package yang

// Rejudge judges value as e's check judged the value it saw, e being a
// finding that judges a leaf's scalar value (IsValueCheck): the leaf's
// type, then, for a value of the type, its range, length, patterns and
// fraction digits. It returns the findings that check makes about value,
// with e's group, path, item and data node and no line; none when value
// passes. The runtime uses it when the output holds another value than
// the one the check saw, a later save having replaced it (#762): only
// the value the output holds is judged.
func (v *Validator) Rejudge(e *ValidationError, value interface{}) []*ValidationError {
	if !e.valueCheck || e.node == nil || e.Field == "" || !isScalar(value) {
		return nil
	}
	leaf, ok := lookupChild(e.node, e.Field)
	if !ok || leaf.Type == nil || leaf.ListAttr != nil {
		return nil
	}
	data := map[string]interface{}{e.Field: value}
	w := &walker{v: v, group: e.GroupName, res: &ValidationResult{Valid: true}, depth: e.depth, nesting: e.nesting}
	s := scope{path: e.Path, index: e.index, item: -1, schema: e.node, holder: data, noLine: true}
	typ, typEntry := v.effectiveType(leaf)
	if typ == nil {
		return nil
	}
	if !v.validateValueType(value, typ, typEntry, false) {
		w.fail(s, e.Field, typeMessage(e.Field, value, typ, e.index))
		w.res.Errors[len(w.res.Errors)-1].valueCheck = true
	} else {
		w.validateConstraints(data, []string{e.Field}, e.node, s)
	}
	var out []*ValidationError
	for _, n := range w.res.Errors {
		if !n.valueCheck {
			continue
		}
		n.holder, n.secondary, n.foreign = e.holder, e.secondary, e.foreign
		out = append(out, n)
	}
	return out
}
