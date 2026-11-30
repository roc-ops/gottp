package yang

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/openconfig/goyang/pkg/yang"
)

// Validator validates JSON data against YANG schemas. It is safe for
// concurrent use.
type Validator struct {
	moduleSet *ModuleSet
	infos     sync.Map // *yang.Entry -> *entryInfo
	propsMap  sync.Map // *yang.Entry -> *nodeProps
	itemCache sync.Map // *yang.YangType -> the enums or bits SetFeatures supports

	// StrictListKeys makes a list entry without one of its key leaves an
	// error ("List key 'k' is missing in item N", one per entry), as RFC
	// 7950 7.8.2 requires of instance data. By default it is a warning
	// that doesn't affect Valid, one per list and key, since a parsed
	// record may get its key from a later processing step. Set it before
	// the first Validate. It also makes a repeated key or unique value in
	// a list inside a record an error per entry rather than one warning per
	// list (unique.go).
	StrictListKeys bool
}

// NewValidator creates a new validator with a module set
func NewValidator(moduleSet *ModuleSet) *Validator {
	return &Validator{
		moduleSet: moduleSet,
	}
}

// Position is where in the parsed input a validated value came from.
type Position struct {
	Input  string // the input's key in the source map
	Line   int    // 1-based line number
	Column int    // 1-based column
}

// Locator returns the input position of a record's field: item is the
// record's index in the validated data (0 for a single record) and field
// the record's key, or "" for the record itself (its first line). ok is
// false when the position is not known.
type Locator func(item int, field string) (pos Position, ok bool)

// Validate validates JSON data against a YANG path
// data can be a map[string]interface{} or []map[string]interface{}
// yangPath format: "module-name:path/to/node"
func (v *Validator) Validate(data interface{}, yangPath, groupName string) *ValidationResult {
	return v.ValidateWithLocator(data, yangPath, groupName, nil)
}

// ValidateWithLocator is Validate, setting each error's and warning's
// Input, Line and Column from loc (nil leaves them 0): the position of
// the field it is about, or of its record when the field has none (a
// nested node, a missing field).
func (v *Validator) ValidateWithLocator(data interface{}, yangPath, groupName string, loc Locator) *ValidationResult {
	return v.ValidateRecords(data, yangPath, groupName, loc, nil, false)
}

// ValidateRecords is ValidateWithLocator, where incomplete (when not nil)
// reports the validated records (by index, 0 for a single record) that
// hold only some of their data: an itemized record whose child groups'
// data has nowhere to go. Of such a record, only the fields it holds are
// checked: their types, constraints and the nodes under them, not the
// keys and other nodes it lacks. dynamic is set for a group whose path is
// dynamic, whose records are entries of several list instances: their
// count and repeated keys are not checked (unique.go).
func (v *Validator) ValidateRecords(data interface{}, yangPath, groupName string, loc Locator, incomplete func(item int) bool, dynamic bool) *ValidationResult {
	return v.ValidateRecordsWith(data, yangPath, groupName, RecordOptions{Loc: loc, Incomplete: incomplete, Dynamic: dynamic})
}

// RecordOptions are the options of ValidateRecordsWith.
type RecordOptions struct {
	Loc        Locator
	Incomplete func(item int) bool
	Dynamic    bool
	// Counted is set when the caller checks the entry counts of the
	// path's list itself, per list instance in the results (EntryLimits):
	// the records' count is then not warned about.
	Counted bool
}

// ValidateRecordsWith is ValidateRecords with its options in o.
func (v *Validator) ValidateRecordsWith(data interface{}, yangPath, groupName string, o RecordOptions) *ValidationResult {
	w := &walker{v: v, group: groupName, loc: o.Loc, incomplete: o.Incomplete, dynamic: o.Dynamic, counted: o.Counted, res: &ValidationResult{
		Valid:    true,
		Errors:   []*ValidationError{},
		Warnings: []*ValidationError{},
	}}
	if fw := w.featureWarning(); fw != nil {
		w.res.Warnings = append(w.res.Warnings, fw)
	}
	w.validate(data, yangPath)
	w.finishKeyWarnings()
	w.finishDupWarnings()
	w.res.Warnings = dedupeOnce(w.res.Warnings)
	return w.res
}

// MergeResults merges b into a, a group's validation results from two
// inputs: valid only if both are, with the errors and warnings of both. A
// message reported once per validation (a path that names no schema node,
// a warning marked once) stays reported once. Either may be nil.
func MergeResults(a, b *ValidationResult) *ValidationResult {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	r := &ValidationResult{
		Valid:    a.Valid && b.Valid,
		Errors:   dedupeOnce(append(append([]*ValidationError{}, a.Errors...), b.Errors...)),
		Warnings: dedupeOnce(append(append([]*ValidationError{}, a.Warnings...), b.Warnings...)),
	}
	if len(a.keyCounts) > 0 || len(b.keyCounts) > 0 {
		r.keyCounts = map[keyCountID]*keyCount{}
		for _, counts := range []map[keyCountID]*keyCount{a.keyCounts, b.keyCounts} {
			for id, c := range counts {
				if m := r.keyCounts[id]; m != nil {
					m.missing += c.missing
					m.total += c.total
					if m.first < 0 {
						m.first = c.first
					}
				} else {
					cc := *c
					r.keyCounts[id] = &cc
				}
			}
		}
		r.Warnings = mergeKeyWarnings(r.Warnings, r.keyCounts)
	}
	return r
}

// keyCountID names a list key whose missing entries are counted: the
// list's path and the key.
type keyCountID struct{ path, key string }

// keyCount counts a list's entries and those without a key: first is the
// item the first warning names, -1 for none.
type keyCount struct {
	missing, total, first int
}

// keyMessage is the warning about a list key missing in c's entries.
func keyMessage(key string, c *keyCount) string {
	msg := fmt.Sprintf("List key '%s' is missing", key)
	switch {
	case c.total > 1:
		msg += fmt.Sprintf(" in %d of %d items", c.missing, c.total)
		if c.first >= 0 {
			msg += fmt.Sprintf(" (first: item %d)", c.first)
		}
	case c.first >= 0:
		msg += fmt.Sprintf(" in item %d", c.first)
	}
	return msg + "; YANG requires it in instance data"
}

// mergeKeyWarnings keeps the first warning of each list key in warnings,
// with its message counting the entries of both results (counts), and
// drops the others.
func mergeKeyWarnings(warnings []*ValidationError, counts map[keyCountID]*keyCount) []*ValidationError {
	seen := map[keyCountID]bool{}
	out := make([]*ValidationError, 0, len(warnings))
	for _, w := range warnings {
		if w.keyCount != nil {
			id := keyCountID{w.Path, w.Field}
			if seen[id] {
				continue
			}
			seen[id] = true
			cp := *w
			if c := counts[id]; c != nil {
				cp.keyCount = c
				cp.Message = keyMessage(w.Field, c)
			}
			w = &cp
		}
		out = append(out, w)
	}
	return out
}

// dedupeOnce drops repeats of warnings marked once (same field and message).
func dedupeOnce(warnings []*ValidationError) []*ValidationError {
	seen := map[[2]string]bool{}
	out := warnings[:0]
	for _, w := range warnings {
		if w.once {
			key := [2]string{w.Field, w.Message}
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		out = append(out, w)
	}
	return out
}

// walker is one validation: the group whose records are validated, where
// their fields came from, and the result being built.
type walker struct {
	v          *Validator
	group      string
	loc        Locator
	incomplete func(item int) bool
	dynamic    bool // the group's path is dynamic (ValidateRecords)
	counted    bool // the caller counts the path's list entries (RecordOptions)
	res        *ValidationResult
	// dups counts the repeated keys and unique values of each list and
	// constraint, in the order of their warnings (dupOrder).
	dups     map[[3]string]*dupCount
	dupOrder [][3]string
	// ctx and dummy are reused by every when evaluation (evalCond).
	ctx       xctx
	dummy     xnode
	whenNodes int
	// modules caches entryModule for the evaluations, and freeCtx holds
	// their predicates' contexts.
	modules map[*yang.Entry]string
	freeCtx []*xctx
}

// lacking reports whether the nodes s's node lacks go unchecked: s is a
// record that holds only some of its data (ValidateRecords).
func (w *walker) lacking(s scope) bool {
	if w.incomplete == nil || s.top != "" {
		return false
	}
	item := s.item
	if item < 0 {
		item = 0
	}
	return w.incomplete(item)
}

// countKey counts an entry of the list at s.path for key, and warns about
// the first entry that misses it; finishKeyWarnings sets the warning's
// counts.
func (w *walker) countKey(s scope, key string, missing bool) {
	if w.res.keyCounts == nil {
		w.res.keyCounts = map[keyCountID]*keyCount{}
	}
	id := keyCountID{s.path, key}
	c := w.res.keyCounts[id]
	if c == nil {
		c = &keyCount{first: -1}
		w.res.keyCounts[id] = c
	}
	c.total++
	if !missing {
		return
	}
	c.missing++
	if c.missing == 1 {
		c.first = s.index
		e := w.newError(s, key, "")
		e.keyCount = c
		w.res.Warnings = append(w.res.Warnings, e)
	}
}

// finishKeyWarnings sets the messages of the missing list key warnings,
// now that their entries are counted.
func (w *walker) finishKeyWarnings() {
	for _, e := range w.res.Warnings {
		if e.keyCount != nil {
			e.Message = keyMessage(e.Field, e.keyCount)
		}
	}
}

// scope is the data node a check runs on.
type scope struct {
	path  string // YANG path of the node whose children are checked
	index int    // the item messages name ("in item N"); -1 for none
	item  int    // the validated record the node is in; -1 for a single record
	top   string // the record's field the node is under; "" for the record itself
	// node is the data node whose children are checked, for evaluating
	// when conditions (set by validateItem); parent is the data node
	// above it, nil above the record.
	node, parent *xnode
}

// inItem is the suffix of a message about a node of item s.index.
func (s scope) inItem() string {
	if s.index < 0 {
		return ""
	}
	return fmt.Sprintf(" in item %d", s.index)
}

// child is the scope of the node under field name of s's node. index is
// the item the messages under it name.
func (s scope) child(name string, index int) scope {
	c := scope{path: s.path + "/" + name, index: index, item: s.item, top: s.top, parent: s.node}
	if c.top == "" {
		c.top = name
	}
	return c
}

// newError makes an error or warning about field of s's node, positioned
// with the locator.
func (w *walker) newError(s scope, field, msg string) *ValidationError {
	e := &ValidationError{GroupName: w.group, Path: s.path, Field: field, Message: msg}
	if w.loc == nil {
		return e
	}
	item := s.item
	if item < 0 {
		item = 0
	}
	key := s.top
	if key == "" {
		key = field
	}
	pos, ok := w.loc(item, key)
	if !ok && key != "" {
		pos, ok = w.loc(item, "")
	}
	if ok {
		e.Input, e.Line, e.Column = pos.Input, pos.Line, pos.Column
	}
	return e
}

func (w *walker) fail(s scope, field, msg string) {
	w.res.Valid = false
	w.res.Errors = append(w.res.Errors, w.newError(s, field, msg))
}

func (w *walker) warn(s scope, field, msg string, once bool) {
	e := w.newError(s, field, msg)
	e.once = once
	w.res.Warnings = append(w.res.Warnings, e)
}

func (w *walker) validate(data interface{}, yangPath string) {
	result := w.res
	// Find the schema entry for the path
	schemaEntry, err := w.v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil {
		result.Valid = false
		result.Errors = append(result.Errors, &ValidationError{
			GroupName: w.group,
			Path:      yangPath,
			Message:   fmt.Sprintf("YANG path not found: %v", err),
			once:      true,
		})
		return
	}

	var item map[string]interface{}
	switch d := data.(type) {
	case map[string]interface{}:
		item = d
	case []map[string]interface{}:
		if e := levelError(d, schemaEntry, yangPath, w.group); e != nil {
			result.Valid = false
			result.Errors = append(result.Errors, e)
		}
		for i, item := range d {
			w.validateItem(item, schemaEntry, scope{path: yangPath, index: i, item: i})
		}
		if !w.recordsSpread(schemaEntry) {
			w.checkRecordCount(schemaEntry, yangPath, len(d))
		}
		if len(d) > 1 && schemaEntry.IsList() && !w.recordsSpread(schemaEntry) {
			indices := make([]int, len(d))
			for i := range indices {
				indices[i] = i
			}
			w.checkUnique(scope{path: yangPath, index: -1, item: -1}, schemaEntry.Name, schemaEntry, d, indices, true)
		}
		return
	default:
		// Try to convert to map
		jsonBytes, err := json.Marshal(data)
		if err == nil {
			err = json.Unmarshal(jsonBytes, &item)
		}
		if err != nil || item == nil {
			result.Valid = false
			result.Errors = append(result.Errors, &ValidationError{
				GroupName: w.group,
				Path:      yangPath,
				Message:   fmt.Sprintf("Invalid data type for validation: %T", data),
			})
			return
		}
	}

	if e := levelError([]map[string]interface{}{item}, schemaEntry, yangPath, w.group); e != nil {
		result.Valid = false
		result.Errors = append(result.Errors, e)
	}
	w.validateItem(item, schemaEntry, scope{path: yangPath, index: -1, item: -1})
	if !w.recordsSpread(schemaEntry) {
		w.checkRecordCount(schemaEntry, yangPath, 1)
	}
}

// validateItem validates one data node, a record or a node inside one,
// against its schema entry. Its fields are visited in sorted order, so the
// errors and warnings come in the same order on every run.
func (w *walker) validateItem(data map[string]interface{}, schemaEntry *yang.Entry, s scope) {
	if schemaEntry == nil || schemaEntry.Dir == nil {
		return
	}
	names := make([]string, 0, len(data))
	for name := range data {
		names = append(names, name)
	}
	sort.Strings(names)
	info := w.v.info(schemaEntry)
	if info.condsBelow {
		s.node = &xnode{value: data, entry: schemaEntry, parent: s.parent}
	}
	lacking := w.lacking(s)
	for _, k := range info.keys {
		if lacking {
			break
		}
		_, ok := data[k]
		if !w.v.StrictListKeys {
			w.countKey(s, k, !ok)
		} else if !ok {
			w.fail(s, k, fmt.Sprintf("List key '%s' is missing", k)+s.inItem())
		}
	}
	w.validateRequired(data, schemaEntry, s)
	w.validateFieldTypes(data, names, schemaEntry, s)
	w.validateConstraints(data, names, schemaEntry, s)
}

// validateRequired checks the nodes of entry that the data tree must hold
// (RFC 7950 7.6.5, 7.7.5-6, 7.9.4):
//   - mandatory leaves (anydata, anyxml) and choices;
//   - lists and leaf-lists with min-elements, and at most max-elements
//     entries;
//   - under an absent non-presence container, which exists whenever its
//     parent does, the nodes it must hold.
//
// A choice is not a data node: it is satisfied by a node from any one of
// its cases, nodes from two cases are an error, and the nodes a case must
// hold apply only when that case is present (yangson behaves the same). A
// node under a when or if-feature is required only when its conditions
// evaluate to true (see conditions.go). Keys are checked by validateItem.
func (w *walker) validateRequired(data map[string]interface{}, entry *yang.Entry, s scope) {
	info := w.v.info(entry)
	lacking := w.lacking(s)
	isKey := func(name string) bool {
		for _, k := range info.keys {
			if k == name {
				return true
			}
		}
		return false
	}
	for _, name := range info.names {
		child := entry.Dir[name]
		// cond reports whether the node's existence is not known to be
		// true; it is evaluated only where it matters.
		cond := func() bool { return w.condState(info.conds[name], name, child, s.node, s) != triTrue }
		p := w.v.props(child)
		if child.IsChoice() {
			var active []*yang.Entry
			var present [][]string
			for _, caseName := range w.v.info(child).names {
				c := child.Dir[caseName]
				if nodes := presentDataNodes(c, data); len(nodes) > 0 {
					active = append(active, c)
					present = append(present, nodes)
				}
			}
			switch len(active) {
			case 0:
				if p.mandatory && !lacking && !cond() {
					w.fail(s, name, missingChoiceMessage(child)+s.inItem())
				}
			case 1:
				if active[0].IsCase() {
					w.validateRequired(data, active[0], s)
				}
			default:
				var cases []string
				for i, c := range active {
					cases = append(cases, fmt.Sprintf("%s (%s)", c.Name, strings.Join(present[i], ", ")))
				}
				w.fail(s, name, fmt.Sprintf("Fields of choice '%s' come from more than one case: %s", name, strings.Join(cases, ", "))+s.inItem())
			}
			continue
		}
		if isKey(name) {
			continue
		}
		value, exists := data[name]
		if !exists {
			if lacking || cond() {
				continue
			}
			switch {
			case child.ListAttr != nil:
				if p.min > 0 {
					w.fail(s, name, countMessage(name, 0, "fewer", "min-elements", p.min)+s.inItem())
				}
			case w.v.nonPresence(child):
				for _, r := range w.v.info(child).absent {
					// r.path starts with "/"+name.
					cs := s.child(name, s.index)
					cs.path = s.path + r.path
					w.fail(cs, r.field, r.msg+s.inItem())
				}
			case p.mandatory:
				w.fail(s, name, fmt.Sprintf("Required field '%s' is missing", name)+s.inItem())
			}
			continue
		}
		if child.ListAttr != nil && !p.skip {
			n := entryCount(value)
			if uint64(n) < p.min {
				w.fail(s, name, countMessage(name, n, "fewer", "min-elements", p.min)+s.inItem())
			}
			if uint64(n) > p.max {
				w.fail(s, name, countMessage(name, n, "more", "max-elements", p.max)+s.inItem())
			}
		}
	}
}

// entryCount is the number of entries of a list or leaf-list value: a
// list's length, or 1 for a single value (a record holding one entry of a
// list, as a child group with one record saves it).
func entryCount(value interface{}) int {
	if value == nil {
		return 1
	}
	if rv := reflect.ValueOf(value); rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array {
		return rv.Len()
	}
	return 1
}

// presentDataNodes returns the names of the data nodes of entry that data
// holds: entry itself when it is a data node, else the data nodes under it
// (entry being a case, or a node of a case).
func presentDataNodes(entry *yang.Entry, data map[string]interface{}) []string {
	if !entry.IsChoice() && !entry.IsCase() {
		if _, ok := data[entry.Name]; ok {
			return []string{entry.Name}
		}
		return nil
	}
	var names []string
	for _, name := range sortedChildNames(entry) {
		names = append(names, presentDataNodes(entry.Dir[name], data)...)
	}
	return names
}

// sortedChildNames returns the names in entry.Dir, sorted, so errors come
// in a stable order.
func sortedChildNames(entry *yang.Entry) []string {
	names := make([]string, 0, len(entry.Dir))
	for name := range entry.Dir {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// validateFieldTypes validates the types of data's fields (names, sorted)
// against the schema, and the nodes under them.
func (w *walker) validateFieldTypes(data map[string]interface{}, names []string, schemaEntry *yang.Entry, s scope) {
	v := w.v
	info := v.info(schemaEntry)
	for _, name := range names {
		value := data[name]
		childEntry, exists := lookupChild(schemaEntry, name)
		if !exists {
			// Field not in schema - this might be okay if schema allows additional fields
			// For now, we'll just warn
			w.warn(s, name, fmt.Sprintf("Field '%s' not defined in YANG schema", name), false)
			continue
		}

		if c := w.falseCondition(info, schemaEntry, name, childEntry, s); c != nil {
			w.fail(s, name, fmt.Sprintf("Field '%s' is present, but its condition (%s) is false", name, c.describe())+s.inItem())
		}

		// Validate type
		if childEntry.Type != nil {
			// Handle leaf-list: validate each element individually
			if slice, ok := value.([]interface{}); ok {
				for i, elem := range slice {
					if !v.validateValueType(elem, childEntry.Type, childEntry) {
						got, expected := describeMismatch(elem, childEntry.Type)
						msg := fmt.Sprintf("Field '%s' leaf-list element [%d] has %s, expected %s", name, i, got, expected)
						if s.index >= 0 {
							msg = fmt.Sprintf("Field '%s' leaf-list element [%d] has %s in item %d, expected %s", name, i, got, s.index, expected)
						}
						w.fail(s, name, msg)
					}
				}
			} else if !v.validateValueType(value, childEntry.Type, childEntry) {
				got, expected := describeMismatch(value, childEntry.Type)
				msg := fmt.Sprintf("Field '%s' has %s, expected %s", name, got, expected)
				if s.index >= 0 {
					msg = fmt.Sprintf("Field '%s' has %s in item %d, expected %s", name, got, s.index, expected)
				}
				w.fail(s, name, msg)
			}
		}

		// Recursively validate nested objects
		if childEntry.Dir != nil {
			if nestedMap, ok := value.(map[string]interface{}); ok {
				w.validateItem(nestedMap, childEntry, s.child(name, s.index))
			} else if nestedArray, ok := value.([]interface{}); ok && childEntry.ListAttr != nil {
				// Validate list items
				var entries []map[string]interface{}
				var indices []int
				for i, item := range nestedArray {
					if itemMap, ok := item.(map[string]interface{}); ok {
						w.validateItem(itemMap, childEntry, s.child(name, i))
						entries = append(entries, itemMap)
						indices = append(indices, i)
					}
				}
				if childEntry.IsList() {
					w.checkUnique(s, name, childEntry, entries, indices, false)
				}
			}
		}
	}
}

// validateValueType checks if a value matches the expected YANG type
func (v *Validator) validateValueType(value interface{}, yangType *yang.YangType, entry *yang.Entry) bool {
	if yangType == nil {
		return true
	}
	// member is set for a union's member type, whose restrictions decide
	// whether the value is of that member type.
	member := entry != nil && entry.Type != yangType

	switch yangType.Kind {
	case yang.Ystring:
		s, ok := value.(string)
		if ok && member {
			// A union member: the value is of this member type only if it
			// also meets the member's length and patterns (RFC 7950
			// 9.12). (A leaf's own are checked, with a specific message,
			// by validateConstraints.)
			if len(yangType.Length) > 0 && !v.validateLength(s, yangType.Length) {
				return false
			}
			_, ok = v.checkPatterns(s, yangType)
		}
		return ok
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64:
		ok := false
		switch val := value.(type) {
		case int, int8, int16, int32, int64:
			ok = true
		case *big.Int:
			// An integer beyond int64, from JSON or a macro; the range
			// check decides whether it fits.
			ok = val != nil
		case float64:
			// RFC 7950 9.2: integer types admit whole numbers only. A
			// whole float64 is what a JSON round trip makes of an int.
			ok = isWhole(val)
		}
		return ok && v.memberInRange(member, value, yangType)
	case yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64:
		ok := false
		switch val := value.(type) {
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
			ok = true
		case *big.Int:
			// Beyond int64 (a uint64 above it, from JSON or a macro).
			ok = val != nil && val.Sign() >= 0
		case float64:
			ok = val >= 0 && isWhole(val)
		}
		return ok && v.memberInRange(member, value, yangType)
	case yang.Ybool:
		_, ok := value.(bool)
		return ok
	case yang.Ydecimal64:
		// decimal64 can represent both integers and floating point numbers
		// Accept both int and float64 types, and try to convert strings
		ok := false
		switch val := value.(type) {
		case float64, float32:
			ok = true
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, *big.Int:
			ok = true
		case string:
			// Try to parse string as float64
			_, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
			ok = err == nil
		}
		return ok && v.memberInRange(member, value, yangType)
	case yang.Yenum:
		// RFC 7950 9.6: the value must be one of the assigned names, and
		// its if-features hold (9.6.4.2).
		s, ok := value.(string)
		if !ok || yangType.Enum == nil || !yangType.Enum.IsDefined(s) {
			return false
		}
		if set := v.supportedItems(entry, yangType, false); set != nil {
			return set.has(s)
		}
		return true
	case yang.Ybits:
		// RFC 7950 9.7: names of the type's bits whose if-features hold
		// (9.7.4.2), separated by spaces.
		s, ok := value.(string)
		if !ok || yangType.Bit == nil {
			return false
		}
		set := v.supportedItems(entry, yangType, true)
		for _, b := range strings.Fields(s) {
			if !yangType.Bit.IsDefined(b) || set != nil && !set.has(b) {
				return false
			}
		}
		return true
	case yang.Yidentityref:
		s, ok := value.(string)
		return ok && v.identityrefOK(s, yangType.IdentityBase, entry)
	case yang.Yleafref:
		// Leafref can be various types depending on target
		return true
	case yang.Yempty:
		// Empty type - value should be null or empty
		return value == nil
	case yang.Yunion:
		// Union type - check if value matches any of the union types
		if yangType.Type != nil {
			for _, unionType := range yangType.Type {
				if v.validateValueType(value, unionType, entry) {
					return true
				}
			}
		}
		return false
	default:
		// For unknown types, be permissive
		return true
	}
}

// memberInRange reports whether a number is in a union member type's
// range; a leaf's own range is checked, with a specific message, by
// validateConstraints.
func (v *Validator) memberInRange(member bool, value interface{}, yangType *yang.YangType) bool {
	return !member || len(yangType.Range) == 0 || v.validateRange(value, yangType.Range)
}

// validateConstraints validates YANG constraints (ranges, patterns, etc.)
// of data's fields (names, sorted).
func (w *walker) validateConstraints(data map[string]interface{}, names []string, schemaEntry *yang.Entry, s scope) {
	v := w.v
	index := s.index
	for _, name := range names {
		value := data[name]
		childEntry, exists := lookupChild(schemaEntry, name)
		if !exists || childEntry.Type == nil {
			continue
		}

		// Validate range constraints for numeric types
		if childEntry.Type.Range != nil {
			if slice, ok := value.([]interface{}); ok {
				// Validate range for each leaf-list element
				for i, elem := range slice {
					if !v.validateRange(elem, childEntry.Type.Range) {
						msg := fmt.Sprintf("Field '%s' leaf-list element [%d] value is out of range", name, i)
						if index >= 0 {
							msg = fmt.Sprintf("Field '%s' leaf-list element [%d] value is out of range in item %d", name, i, index)
						}
						w.fail(s, name, msg)
					}
				}
			} else if !v.validateRange(value, childEntry.Type.Range) {
				msg := fmt.Sprintf("Field '%s' value is out of range", name)
				if index >= 0 {
					msg = fmt.Sprintf("Field '%s' value is out of range in item %d", name, index)
				}
				w.fail(s, name, msg)
			}
		}

		// Validate length constraints for string types
		if childEntry.Type.Length != nil {
			if slice, ok := value.([]interface{}); ok {
				for i, elem := range slice {
					if strElem, ok := elem.(string); ok {
						if !v.validateLength(strElem, childEntry.Type.Length) {
							msg := fmt.Sprintf("Field '%s' leaf-list element [%d] length is out of range", name, i)
							if index >= 0 {
								msg = fmt.Sprintf("Field '%s' leaf-list element [%d] length is out of range in item %d", name, i, index)
							}
							w.fail(s, name, msg)
						}
					}
				}
			} else if strValue, ok := value.(string); ok {
				if !v.validateLength(strValue, childEntry.Type.Length) {
					msg := fmt.Sprintf("Field '%s' length is out of range", name)
					if index >= 0 {
						msg = fmt.Sprintf("Field '%s' length is out of range in item %d", name, index)
					}
					w.fail(s, name, msg)
				}
			}
		}

		// Validate pattern constraints for string types. Union members'
		// patterns are checked by validateValueType.
		if len(childEntry.Type.Pattern) > 0 && childEntry.Type.Kind == yang.Ystring {
			check := func(str string, element int) {
				failed, ok := v.checkPatterns(str, childEntry.Type)
				if ok {
					return
				}
				what := fmt.Sprintf("Field '%s'", name)
				if element >= 0 {
					what = fmt.Sprintf("Field '%s' leaf-list element [%d]", name, element)
				}
				verb := "does not match"
				if failed.invert {
					verb = "matches invert-match"
				}
				msg := fmt.Sprintf("%s value %q %s pattern '%s'", what, str, verb, failed.pattern)
				if index >= 0 {
					msg += fmt.Sprintf(" in item %d", index)
				}
				w.fail(s, name, msg)
			}
			if slice, ok := value.([]interface{}); ok {
				for i, elem := range slice {
					if str, ok := elem.(string); ok {
						check(str, i)
					}
				}
			} else if str, ok := value.(string); ok {
				check(str, -1)
			}
		}

		// A pattern RE2 can't express leaves the value unchecked: say so
		// rather than pass silently. Reported once per Validate call.
		for _, msg := range v.uncheckablePatterns(childEntry.Type) {
			w.warn(s, name, fmt.Sprintf("Field '%s' %s; values are not checked against it", name, msg), true)
		}
	}
}

func (v *Validator) validateRange(value interface{}, ranges yang.YangRange) bool {
	if n := exactInt(value); n != nil {
		for _, r := range ranges {
			min, ok1 := new(big.Rat).SetString(r.Min.String())
			max, ok2 := new(big.Rat).SetString(r.Max.String())
			if !ok1 || !ok2 {
				continue
			}
			if n.Cmp(min) >= 0 && n.Cmp(max) <= 0 {
				return true
			}
		}
		return false
	}

	// Convert value to float64 for comparison
	var numValue float64
	switch val := value.(type) {
	case float32:
		numValue = float64(val)
	case float64:
		numValue = val
	case string:
		// Try to parse string as float64
		parsed, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		if err != nil {
			return false
		}
		numValue = parsed
	default:
		return false
	}

	// Check if value is within any of the ranges
	for _, r := range ranges {
		// Convert Number to float64 via string parsing
		minStr := r.Min.String()
		maxStr := r.Max.String()
		var min, max float64
		if _, err := fmt.Sscanf(minStr, "%f", &min); err != nil {
			continue
		}
		if _, err := fmt.Sscanf(maxStr, "%f", &max); err != nil {
			continue
		}
		if numValue >= min && numValue <= max {
			return true
		}
	}
	return false
}

// exactInt returns an integer value as a *big.Rat, or nil for anything else.
func exactInt(value interface{}) *big.Rat {
	switch val := value.(type) {
	case int:
		return new(big.Rat).SetInt64(int64(val))
	case int8:
		return new(big.Rat).SetInt64(int64(val))
	case int16:
		return new(big.Rat).SetInt64(int64(val))
	case int32:
		return new(big.Rat).SetInt64(int64(val))
	case int64:
		return new(big.Rat).SetInt64(val)
	case uint:
		return new(big.Rat).SetUint64(uint64(val))
	case uint8:
		return new(big.Rat).SetUint64(uint64(val))
	case uint16:
		return new(big.Rat).SetUint64(uint64(val))
	case uint32:
		return new(big.Rat).SetUint64(uint64(val))
	case uint64:
		return new(big.Rat).SetUint64(val)
	case *big.Int:
		if val == nil {
			return nil
		}
		return new(big.Rat).SetInt(val)
	}
	return nil
}

// validateLength validates a string length against a YANG length constraint
func (v *Validator) validateLength(value string, lengths yang.YangRange) bool {
	// RFC 7950 9.4.4: the length of a string is its number of characters.
	length := float64(utf8.RuneCountInString(value))
	for _, l := range lengths {
		// Convert Number to float64 via string parsing
		minStr := l.Min.String()
		maxStr := l.Max.String()
		var min, max float64
		if _, err := fmt.Sscanf(minStr, "%f", &min); err != nil {
			continue
		}
		if _, err := fmt.Sscanf(maxStr, "%f", &max); err != nil {
			continue
		}
		if length >= min && length <= max {
			return true
		}
	}
	return false
}

// isWhole reports whether f is a finite number with no fractional part.
func isWhole(f float64) bool {
	return !math.IsInf(f, 0) && !math.IsNaN(f) && f == math.Trunc(f)
}

// lookupChild finds the data node called name under entry. choice and case
// nodes are schema-only (RFC 7950 7.9): their children appear in the data
// tree as children of the choice's parent, so the lookup descends through
// them, including nested choices.
func lookupChild(entry *yang.Entry, name string) (*yang.Entry, bool) {
	if entry == nil {
		return nil, false
	}
	if child, ok := entry.Dir[name]; ok && !child.IsChoice() && !child.IsCase() {
		return child, true
	}
	for _, child := range entry.Dir {
		if child.IsChoice() || child.IsCase() {
			if found, ok := lookupChild(child, name); ok {
				return found, true
			}
		}
	}
	return nil, false
}

// falseCondition returns a condition of the data node name under entry
// (on it, or on the choices and cases it is in) that evaluates to false in
// s's node, or nil.
func (w *walker) falseCondition(info *entryInfo, entry *yang.Entry, name string, child *yang.Entry, s scope) *condition {
	if !info.condsBelow {
		return nil
	}
	holder := entry
	for depth := 0; depth < 64; depth++ {
		if depth > 0 {
			info = w.v.info(holder)
		}
		if holder.Dir[name] == child {
			return w.falseCond(info.conds[name], name, child, s.node, s)
		}
		// Descend into the choice or case holding name.
		var next *yang.Entry
		for _, n := range info.names {
			c := holder.Dir[n]
			if !c.IsChoice() && !c.IsCase() {
				continue
			}
			if found, ok := lookupChild(c, name); ok && found == child {
				if cond := w.falseCond(info.conds[n], n, c, s.node, s); cond != nil {
					return cond
				}
				next = c
				break
			}
		}
		if next == nil {
			return nil
		}
		holder = next
	}
	return nil
}

// describeMismatch describes, for an error message, why value failed
// yangType: what was found and what was expected.
func describeMismatch(value interface{}, yangType *yang.YangType) (got, expected string) {
	got, expected = fmt.Sprintf("invalid type %T", value), yangType.Name
	s, isString := value.(string)
	if !isString {
		if yangType.Kind == yang.Yunion && value != nil {
			switch value.(type) {
			case map[string]interface{}, []interface{}:
			default:
				return fmt.Sprintf("invalid value %v", value), "a value of one of the " + yangType.Name + " member types"
			}
		}
		return got, expected
	}
	switch yangType.Kind {
	case yang.Yenum:
		if yangType.Enum != nil {
			// List the names in value (declaration) order.
			var names []string
			for _, val := range yangType.Enum.Values() {
				names = append(names, yangType.Enum.Name(val))
			}
			return fmt.Sprintf("invalid value %q", s), "one of " + strings.Join(names, ", ")
		}
	case yang.Yidentityref:
		if base := yangType.IdentityBase; base != nil {
			return fmt.Sprintf("invalid value %q", s), fmt.Sprintf("an identity derived from %s:%s", identityModule(base), base.Name)
		}
	case yang.Yunion:
		return fmt.Sprintf("invalid value %q", s), "a value of one of the " + yangType.Name + " member types"
	}
	return got, expected
}

// identityrefAccepts reports whether value names an identity derived from
// base (RFC 7950 9.10.2; the base itself is not a valid value). The JSON
// encoding is RFC 7951 6.8: "module:identity", where the module prefix may
// be left out only when the identity is defined in the leaf's own module.
func identityrefAccepts(value string, base *yang.Identity, entry *yang.Entry) bool {
	if base == nil {
		return false
	}
	modName, name, qualified := strings.Cut(value, ":")
	if !qualified {
		name, modName = value, ""
		if entry != nil {
			if m, err := entry.InstantiatingModule(); err == nil {
				modName = m
			}
		}
	}
	for _, id := range base.Values {
		if id.Name != name {
			continue
		}
		// An unknown leaf module (modName == "") accepts the bare name.
		if modName == "" || identityModule(id) == modName {
			return true
		}
	}
	return false
}

// identityModule returns the name of the module that defines id; for an
// identity in a submodule, that is the module the submodule belongs to.
func identityModule(id *yang.Identity) string {
	root := yang.RootNode(id)
	if root == nil {
		return ""
	}
	if root.Kind() == "submodule" && root.BelongsTo != nil {
		return root.BelongsTo.Name
	}
	return root.Name
}

// levelError returns an error when items have fields but none of them is
// defined under entry. The path is then at the wrong level (usually the
// container rather than the list each match maps to, or a leaf), and
// nothing would be checked. The error suggests the children of entry that
// do define some of the fields.
func levelError(items []map[string]interface{}, entry *yang.Entry, yangPath, groupName string) *ValidationError {
	fieldSet := map[string]bool{}
	for _, item := range items {
		for name := range item {
			if _, ok := lookupChild(entry, name); ok {
				return nil
			}
			fieldSet[name] = true
		}
	}
	if len(fieldSet) == 0 {
		return nil
	}
	fields := make([]string, 0, len(fieldSet))
	for name := range fieldSet {
		fields = append(fields, name)
	}
	sort.Strings(fields)

	var suggestions []string
	var collect func(e *yang.Entry)
	collect = func(e *yang.Entry) {
		for _, child := range e.Dir {
			if child.IsChoice() || child.IsCase() {
				collect(child)
				continue
			}
			for _, name := range fields {
				if _, ok := lookupChild(child, name); ok {
					suggestions = append(suggestions, strings.TrimRight(yangPath, "/")+"/"+child.Name)
					break
				}
			}
		}
	}
	collect(entry)
	sort.Strings(suggestions)

	msg := fmt.Sprintf("YANG path '%s' defines none of the fields %s; the path must name the node each match maps to (a list, not its container)",
		yangPath, strings.Join(fields, ", "))
	if len(suggestions) > 0 {
		msg += fmt.Sprintf(": did you mean %s?", strings.Join(suggestions, " or "))
	}
	return &ValidationError{GroupName: groupName, Path: yangPath, Message: msg}
}
