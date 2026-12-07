package yang

import "github.com/openconfig/goyang/pkg/yang"

// NullKeyChecker returns a function that gives the finding about the key
// '_' of holder, the data node yangPath names, which a '_' segment of a
// group's path left in the output (#709): a warning that the schema
// doesn't define '_' there, with msg as its message, located at loc's
// first record. It returns nil when the schema defines '_' there, or the
// path isn't found or names a node without children (as validation checks
// no fields there). The function looks each path up once.
//
// A group whose records are validated as they were parsed never shows its
// checks the dict they merged into, where the key is. The finding is
// secondary (RecordOptions.Secondary): a check that saw holder whole, the
// dict a "**" path merged into or a parent group's record, reports the
// same finding (with RecordOptions.NullKey), and DedupeResults keeps one.
func (v *Validator) NullKeyChecker() func(yangPath, groupName string, holder map[string]interface{}, msg string, loc Locator) *ValidationError {
	type found struct {
		entry *yang.Entry // nil: nothing to report at the path
		depth int
	}
	entries := map[string]found{}
	return func(yangPath, groupName string, holder map[string]interface{}, msg string, loc Locator) *ValidationError {
		f, ok := entries[yangPath]
		if !ok {
			entry, err := v.moduleSet.FindSchemaByPath(yangPath)
			if err == nil && entry != nil && entry.Dir != nil {
				if _, defined := lookupChild(entry, "_"); !defined {
					f.entry = entry
					for p := entry.Parent; p != nil; p = p.Parent {
						f.depth++
					}
				}
			}
			entries[yangPath] = f
		}
		if f.entry == nil {
			return nil
		}
		e := &ValidationError{GroupName: groupName, Path: yangPath, Field: "_", Message: msg, node: f.entry, holder: holder, depth: f.depth, secondary: true}
		if loc != nil {
			if pos, ok := loc(0, ""); ok {
				e.Input, e.Line, e.Column = pos.Input, pos.Line, pos.Column
			}
		}
		return e
	}
}
