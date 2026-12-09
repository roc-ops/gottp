package yang

import (
	"fmt"

	"github.com/openconfig/goyang/pkg/yang"
)

// ValidationError represents a YANG validation error
type ValidationError struct {
	GroupName string
	Path      string
	Message   string
	Field     string
	// Input, Line and Column are where in the parsed input the field (or,
	// when the field has no position of its own, its record) came from:
	// the input's key in the source map, and a 1-based line and column.
	// They are set by ParseWithValidation with ParseOptions.EnableSourceMap
	// and are "" and 0 otherwise, or when the position is not known.
	Input  string `json:",omitempty"`
	Line   int
	Column int

	once bool // reported once per group (Validate call, and across inputs), not per item

	// keyCount is set on the warning about a list key missing in some of
	// a list's entries: the entries counted, for its message.
	keyCount *keyCount

	// node is the schema node of the data node holder, whose field the
	// finding is about (or holder itself, for Field ""), and depth the
	// depth of the schema node the validation that found it started at;
	// both unset for a finding about no one data node. DedupeResults
	// compares them.
	node   *yang.Entry
	holder map[string]interface{}
	depth  int
	// nesting is RecordOptions.Nesting of the validation that found it,
	// and value the field's value as that validation saw it, printed,
	// when scalar is set (a scalar value): DedupeResults compares them.
	nesting int
	value   string
	scalar  bool
	// secondary is set on a finding DedupeResults may drop as a copy
	// (RecordOptions.Secondary), and foreign when a group outside the
	// checking group's subtree wrote the value (RecordOptions.Foreign):
	// of secondary copies from checks at the same schema depth,
	// DedupeResults keeps one that is not foreign, before template
	// nesting (#728).
	secondary bool
	foreign   bool
	// leaves are, for a finding about entries of a list that repeat a key
	// or unique value, the paths of the constraint's leaves from an entry.
	leaves [][]string
	// list is, with leaves, the list's schema node (its entries').
	list *yang.Entry
	// val is the scalar value the check saw (with scalar).
	val interface{}
	// count is set on an entry count (IsCount), and countHolder and
	// countNode are the data node whose check counted it and its schema
	// node (CountedIn).
	count       bool
	recCount    bool
	countHolder map[string]interface{}
	countNode   *yang.Entry
	countKey    string
	// entries are, for a finding about entries of a map a path segment
	// keys (its shape, a key, a repeated key), the keys of the entries it
	// is about (EntryKeys); merged is set on a record merged into a list
	// at such a key whose key leaf disagrees with it (MergedRecord).
	entries []string
	merged  bool
	// rep is, with leaves, the entry (or record) that first repeats the
	// constraint's values (RepeatedEntry), and repAt, for an entry of a
	// list in the data, that entry as the data holds it (RepeatedAt).
	rep   map[string]interface{}
	repAt map[string]interface{}
	// template is set on a finding about a value the template made, not
	// one captured from the input (MarkTemplateValue).
	template bool
	// valueCheck is set on a finding that judges a leaf's scalar value
	// itself (its type, range, length, pattern or fraction digits), and
	// index is the item its message names (-1 for none): Rejudge judges
	// another value as its check would (IsValueCheck).
	valueCheck bool
	index      int
}

// IsValueCheck reports whether the finding judges a leaf's scalar value
// itself, as CheckedValue gives it: its type, range, length, pattern or
// fraction digits, which the value alone decides (not a when condition,
// a must, a leafref's instances or the field's presence).
func (e *ValidationError) IsValueCheck() bool { return e.valueCheck }

// TemplateValueNote ends the message of a finding about a value no input
// line captured: the template set it (set(), let, a default, a macro), so
// the finding has no line (#747).
const TemplateValueNote = " (value set by the template, not captured by this record's lines)"

// MarkTemplateValue notes that e is about a value the template made, not
// one captured from the input, ending its message with TemplateValueNote
// once.
func MarkTemplateValue(e *ValidationError) {
	if e.template {
		return
	}
	e.template = true
	e.Message += TemplateValueNote
}

// RepeatedEntry is, for a finding about entries (or records) that repeat
// a key or unique value (UniqueLeaves), the first entry that repeats
// them, or nil.
func (e *ValidationError) RepeatedEntry() map[string]interface{} { return e.rep }

// RepeatedAt is, for a finding with RepeatedEntry about the entries of a
// list in the data (not a group's records), the first repeating entry as
// the data holds it: RepeatedEntry may be a copy with its key filled in
// from a dynamic map's key. Nil otherwise.
func (e *ValidationError) RepeatedAt() map[string]interface{} { return e.repAt }

// TemplateValue reports whether e is about a value the template made
// (MarkTemplateValue).
func (e *ValidationError) TemplateValue() bool { return e.template }

// Error implements the error interface
func (e *ValidationError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("YANG validation error in group '%s' at path '%s', field '%s': %s", e.GroupName, e.Path, e.Field, e.Message)
	}
	return fmt.Sprintf("YANG validation error in group '%s' at path '%s': %s", e.GroupName, e.Path, e.Message)
}

// ValidationResult contains validation results for a group
type ValidationResult struct {
	Valid    bool
	Errors   []*ValidationError
	Warnings []*ValidationError

	// keyCounts counts the entries of each list with a key, and those
	// missing it, so MergeResults can add up two inputs' counts.
	keyCounts map[keyCountID]*keyCount
}

// HasErrors returns true if there are any errors
func (r *ValidationResult) HasErrors() bool {
	return len(r.Errors) > 0
}

// HasWarnings returns true if there are any warnings
func (r *ValidationResult) HasWarnings() bool {
	return len(r.Warnings) > 0
}

// Holder is the data node whose field the finding is about (or the node
// itself, for Field ""), as the check that found it resolved it; nil for a
// finding about no one data node (a count, a level error, repeated keys
// across records).
func (e *ValidationError) Holder() map[string]interface{} { return e.holder }

// IsCount reports whether the finding is a list's or leaf-list's entry
// count against its min-elements or max-elements, made by the check of a
// data node that holds the list (or lacks it). Such a count is judged on
// the output once every group has saved (#741): the runtime drops a check
// of the records' copy where the check after the save counted the same
// node. A count has no line: no one line's captured text is the count.
func (e *ValidationError) IsCount() bool { return e.count }

// IsRecordCount reports whether the finding is the warning that a group's
// records, counted as entries of the list its path names, are more than
// its max-elements or fewer than its min-elements: the records may not be
// one list instance's entries, so it is never an error. The runtime drops
// it where the check of the node that holds the list counted the list
// the records are in (#751).
func (e *ValidationError) IsRecordCount() bool { return e.recCount }

// CountedIn is, for a count (IsCount), the data node whose check counted
// it (the node holding the list, or, for a list under an absent container,
// the node above the container), the identity of its schema node, as
// RecordOptions.Visit gives them, and the list's path from it, as
// RecordOptions.CountSeen gives them; nil, 0 and "" when not known.
func (e *ValidationError) CountedIn() (map[string]interface{}, uintptr, string) {
	return e.countHolder, entryID(e.countNode), e.countKey
}

// EntryKeys are, for a finding of ValidateDynamicEntries about entries of
// the map (an entry that holds a list, a merged record's key, a repeated
// key), the keys of those entries in the map (the repeating ones, for a
// repeated key); nil for a finding about the map as a whole (a count).
func (e *ValidationError) EntryKeys() []string { return e.entries }

// MergedRecord reports whether the finding is about a record merged into
// a list at a key of such a map whose key leaf disagrees with the key
// (ValidateDynamicEntries, #748): Holder is that record.
func (e *ValidationError) MergedRecord() bool { return e.merged }

// UniqueLeaves are, for a finding about entries of a list that repeat its
// key or a unique statement's values, the paths of those leaves from an
// entry (each a list of field names); nil for any other finding.
func (e *ValidationError) UniqueLeaves() [][]string { return e.leaves }

// NodeID is the identity of the schema node of the data node the finding
// is about (Holder), as RecordOptions.Visit gives it; 0 for none.
func (e *ValidationError) NodeID() uintptr { return entryID(e.node) }

// ListNodeID is, for a finding with UniqueLeaves, the identity of the
// list's schema node, which its entries are checked as; 0 otherwise.
func (e *ValidationError) ListNodeID() uintptr { return entryID(e.list) }

// CheckedValue is the field's value as the check that found it saw it,
// when it is a scalar (a leaf's value); ok is false otherwise.
func (e *ValidationError) CheckedValue() (v interface{}, ok bool) { return e.val, e.scalar }
