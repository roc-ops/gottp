package yang

// ValidateNullKey is the finding about the key '_' of holder, the data
// node yangPath names, which a '_' segment of a group's path left in the
// output (#709): a warning that the schema doesn't define '_' there, with
// msg as its message, located at loc's first record. It is nil when the
// schema defines '_' there, or the path isn't found or names a node
// without children (as validation checks no fields there) (the group's own
// validation reports that).
//
// A group whose records are validated as they were parsed never shows its
// checks the dict they merged into, where the key is. The finding is
// secondary (RecordOptions.Secondary): a check that saw holder whole, the
// dict a "**" path merged into or a parent group's record, reports the
// same finding (with RecordOptions.NullKey), and DedupeResults keeps one.
func (v *Validator) ValidateNullKey(yangPath, groupName string, holder map[string]interface{}, msg string, loc Locator) *ValidationResult {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil || entry.Dir == nil {
		return nil
	}
	if _, defined := lookupChild(entry, "_"); defined {
		return nil
	}
	depth := 0
	for p := entry.Parent; p != nil; p = p.Parent {
		depth++
	}
	e := &ValidationError{GroupName: groupName, Path: yangPath, Field: "_", Message: msg, node: entry, holder: holder, depth: depth, secondary: true}
	if loc != nil {
		if pos, ok := loc(0, ""); ok {
			e.Input, e.Line, e.Column = pos.Input, pos.Line, pos.Column
		}
	}
	return &ValidationResult{Valid: true, Errors: []*ValidationError{}, Warnings: []*ValidationError{e}}
}
