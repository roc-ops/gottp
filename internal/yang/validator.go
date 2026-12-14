package yang

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"slices"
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
	leafrefs  sync.Map // leafrefKey -> *leafrefInfo
	absents   sync.Map // *yang.Entry -> bool (absentEmpty, must_absent.go)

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
	// Shared is set when another group of the template may write into the
	// records' node: a record may then lack what that group writes, so a
	// must reading an optional leaf the record lacks is not decided from
	// it, as with an Incomplete record (#931).
	Shared  bool
	Dynamic bool
	// Counted is set when the caller checks the entry counts of the
	// path's list itself, per list instance in the results (EntryLimits):
	// the records' count is then not warned about.
	Counted bool
	// Shaped is set when the caller checks, in the results after merges,
	// that a container the path names has one instance where it is saved
	// (#682): the records' count, which a "**" path's merge makes no
	// measure of it, is then not checked.
	Shaped bool
	// Config validates the data as configuration (RFC 8342's intended
	// configuration; yangson's content type "config"): a node under config
	// false is an error, and the mandatory statements, min-elements and
	// mandatory choices of those nodes don't apply. By default the data is
	// operational: config and state nodes alike, each required as the
	// schema says.
	Config bool
	// Instance, when set, is the whole instance document: its top-level
	// members by module name, each module's members by local name (deeper
	// members may be module-qualified, as RFC 7951 names them). The data
	// validated is then that instance's data of the module the path names
	// ("<module>:"), and the instance is complete: a leafref's absolute
	// path is resolved against it, and a node it lacks is absent. Without
	// it, the records are partial, and a leafref whose path leaves the
	// record can't be checked (a warning says so).
	Instance map[string]map[string]interface{}
	// RFC7951 validates the data as RFC 7951 JSON exactly, as a document
	// from NETCONF or gNMI is, rather than in the forms a parse's output
	// takes: an int64, uint64 or decimal64 value is a JSON string (6.1),
	// an empty leaf's value is [null] (6.9), a leaf's value is no array
	// or object, a leaf-list and a list are arrays (5.3-4), a container
	// is an object (5.2), and a member of another module than its
	// parent's is module-qualified (4).
	RFC7951 bool
	// Secondary, when set, reports the fields of record item (by name; ""
	// for the record itself; item 0 for a single record) whose findings
	// repeat what another validation of the parse may report about the
	// same value: DedupeResults drops such a finding as a copy whenever a
	// finding that is not secondary repeats it (#710); one that is not
	// secondary only for the nearest bound group's repeat of it (#714).
	Secondary func(item int, field string) bool
	// NullKey, when set, is the message for a field '_' the schema doesn't
	// define in the data node holder: a key a '_' segment of a group's
	// path left in the output (#709). "" keeps the usual message.
	NullKey func(holder map[string]interface{}) string
	// PathVar, when set, reports that field of the record holder is a
	// path variable's value the caller put back into it, not a field of
	// the output: it is judged as the key it is in the output, and one the
	// node doesn't define is checked against the key leaf PathKeys maps
	// it to (#713, pathvars.go).
	PathVar func(holder map[string]interface{}, field string) bool
	// HeldPathValue, when set, reports the path value of the variable
	// field that the caller didn't put back into the record holder,
	// because holder holds field already (a "**" record merged into a
	// dict that has it): the field is the output's, and the value is the
	// key the record was saved at. Where the path places the variable at
	// the bound list's own key under another name, that key leaf is set
	// from it (#732).
	HeldPathValue func(holder map[string]interface{}, field string) (interface{}, bool)
	// PathKeys maps the group's path variables to the key leaf of the
	// list above the node their segment is the key of (PathVarPlan).
	PathKeys PathKeys
	// PathOf is the path the record holder (one PathVar names fields of)
	// was saved at in the output, by segment, each the key as the output
	// has it followed by its formatter, or nil when it isn't known. A
	// must over a record that holds a path value (PathVar) reads that
	// value as absent, as the output has it, only where that path matches
	// the schema of the bound node exactly (pathPlaced); otherwise the
	// value is not known, and the must takes no leaf the record lacks as
	// absent (#956).
	PathOf func(holder map[string]interface{}) []string
	// PathLits is the group's literal path segments at a single-key
	// list's key (PathPlan, #740), each with its key in the output.
	PathLits []PathLit
	// DynamicKeys, when set, reports for a map in the data that a group's
	// dynamic path segment made, the key leaf the segment fills (the
	// variable, unless a bound group's path places it at a key leaf of
	// another name, #732) and the variable's value for each key of the
	// map. At a list node keyed by that leaf, the map is the list's
	// entries (#713, pathvars.go).
	DynamicKeys func(m map[string]interface{}) (name string, values map[string]interface{}, ok bool)
	// DynamicKeyList, when set, is for a DynamicKeys map the identity
	// (SchemaNodeID) of the list whose key the bound path that named the
	// map placed its segment at, or 0. A map named so for another list
	// than the one checked (a template that binds one path to two lists)
	// is still the checked list's entries there, one per key, keyed by
	// its own key leaf (#808).
	DynamicKeyList func(m map[string]interface{}) uintptr
	// LocateIn, when set, locates field of the data node holder (by
	// identity), for the findings in an entry of a DynamicKeys map: the
	// record that entry is. Without it, or when it finds no position,
	// such a finding has none (never the validated record's).
	// The field is at path below holder (empty for holder's own field;
	// "" locates the record holder is, its first line).
	LocateIn func(holder map[string]interface{}, path []PathStep, field string) (pos Position, ok bool)
	// Nesting is how deep in its template the bound group whose records
	// these are is (0 for a top group). Of the same findings of two
	// checks that started at the same schema node depth, DedupeResults
	// keeps the deeper group's: the nearest bound group's (#714).
	Nesting int
	// Visit, when set, is called with each data node (JSON object) whose
	// fields the validation checks: node is the node of the data it stands
	// for (a copy validated in its place maps to it), and seen is the map
	// as checked, whose keys are the fields it saw (#717), and schema the
	// identity of the schema node it was checked as (SchemaNodeID).
	Visit func(node, seen map[string]interface{}, schema uintptr)
	// WrittenBy, when set, locates a finding about field of the data node
	// holder at the line that wrote the value there, in place of the
	// record's (Loc): set reports that it does, and ok that the line is
	// known (no line when not). A value another group changed is named at
	// its line, or at none, never at the record's (#717).
	WrittenBy func(holder map[string]interface{}, field string) (pos Position, ok, set bool)
	// OneInstance is set when the records are the entries of one list
	// instance (the entries at one place in the output): their keys,
	// unique statements and count are checked whatever lists are above
	// the node (#717).
	OneInstance bool
	// Foreign, when set, reports whether a group outside the checking
	// group's subtree wrote field of the data node holder. Of the copies of
	// a secondary finding from checks at the same schema depth,
	// DedupeResults keeps one whose value the checking group's subtree
	// wrote, before template nesting and never by its sample line, so
	// which group reports a value doesn't depend on whether source maps
	// are on (#728).
	Foreign func(holder map[string]interface{}, field string) bool
	// CountSeen, when set, is called for each list (or leaf-list) whose
	// entry count the check judged within min-elements and max-elements
	// (or not required: absent, its container existing or its condition
	// false), with the data node holder whose check counted it, the
	// identity of its schema node, and the list's path from it ("/mport",
	// or "/limits/lim" under a non-presence container), as
	// ValidationError.CountedIn names a count (#741).
	CountSeen func(holder map[string]interface{}, schema uintptr, key string)
	// StarKey, for ValidateDynamicEntries, says the group's path ends in
	// its list's key followed by one '*' (#752) and the check of its
	// records doesn't count their repeats (a dynamic group's): the records
	// it saves at one key are each an entry, so their repeats of one
	// another's keys and unique values are reported here (#827). Without
	// it, records at one key are a collision the entry's shape finding
	// already says, or repeats the records' check counts.
	StarKey bool
	// BoundRecord, for ValidateDynamicEntries, reports whether a bound
	// group saved the record m: its records' check compares the key
	// leaves it holds with its own path's segments (#740), so a list of
	// several keys' records merged at one entry are compared here only
	// when another group saved them (#873).
	BoundRecord func(m map[string]interface{}) bool
}

// newWalker is a walker of a validation of yangPath for groupName with
// the options o.
func (v *Validator) newWalker(yangPath, groupName string, o RecordOptions) *walker {
	return &walker{v: v, group: groupName, loc: o.Loc, incomplete: o.Incomplete, dynamic: o.Dynamic, counted: o.Counted, shaped: o.Shaped, config: o.Config, strict: o.RFC7951, instance: o.Instance, secondary: o.Secondary, nullKey: o.NullKey, nesting: o.Nesting, pathVar: o.PathVar, heldPath: o.HeldPathValue, pathKeys: o.PathKeys, pathOf: o.PathOf, pathLits: o.PathLits, dynKeys: o.DynamicKeys, dynList: o.DynamicKeyList, locIn: o.LocateIn, visit: o.Visit, writtenBy: o.WrittenBy, foreign: o.Foreign, oneInstance: o.OneInstance, countOK: o.CountSeen, starKey: o.StarKey, boundRec: o.BoundRecord, shared: o.Shared, root: yangPath, res: &ValidationResult{
		Valid:    true,
		Errors:   []*ValidationError{},
		Warnings: []*ValidationError{},
	}}
}

// ValidateRecordsWith is ValidateRecords with its options in o.
func (v *Validator) ValidateRecordsWith(data interface{}, yangPath, groupName string, o RecordOptions) *ValidationResult {
	w := v.newWalker(yangPath, groupName, o)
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
	shaped     bool // the caller checks a container's instances (RecordOptions)
	// shapeSeen holds the lists whose entries were checked as a field's
	// value, by identity (backing array and length): records a "**" path merged share their child
	// data, which is checked once.
	shapeSeen map[[2]uintptr]bool
	config    bool // the data is configuration (RecordOptions.Config)
	strict    bool // the data is RFC 7951 JSON exactly (RecordOptions.RFC7951)
	// depth is the depth of the schema node validated (its ancestors), for
	// DedupeResults, and secondary RecordOptions.Secondary.
	depth     int
	secondary func(item int, field string) bool
	nesting   int                                        // RecordOptions.Nesting
	nullKey   func(holder map[string]interface{}) string // RecordOptions.NullKey
	// pathVar, pathKeys, dynKeys and locIn are RecordOptions.PathVar,
	// PathKeys, DynamicKeys and LocateIn. Per record (item; -1 for a
	// single one), keyChecks holds the path values checked against the
	// key leaf of a list above the node, and renamed the key leaves set
	// from a path variable named otherwise, with that variable, which
	// locates them (pathvars.go).
	pathVar   func(holder map[string]interface{}, field string) bool
	heldPath  func(holder map[string]interface{}, field string) (interface{}, bool)
	pathKeys  PathKeys
	dynKeys   func(m map[string]interface{}) (string, map[string]interface{}, bool)
	dynList   func(m map[string]interface{}) uintptr
	locIn     func(holder map[string]interface{}, path []PathStep, field string) (Position, bool)
	keyChecks map[int][]keyCheck
	renamed   map[int]map[string]string
	// pathLits is RecordOptions.PathLits. Per record, lineless holds the
	// key leaves set from a literal segment (no line holds them), and
	// litDiffers the key leaves that disagree with one (pathlits.go).
	pathLits   []PathLit
	lineless   map[int]map[string]bool
	litDiffers map[int][]litDiff
	// litOwnChecked is set when a record's key leaf or the literal
	// segment at the bound list's own key isn't of the key leaf's type:
	// checkLitKeys then checks the segment too.
	litOwnChecked bool
	// visit, writtenBy, foreign and oneInstance are RecordOptions.Visit,
	// WrittenBy, Foreign and OneInstance.
	visit       func(node, seen map[string]interface{}, schema uintptr)
	writtenBy   func(holder map[string]interface{}, field string) (Position, bool, bool)
	foreign     func(holder map[string]interface{}, field string) bool
	oneInstance bool
	// countOK is RecordOptions.CountSeen.
	countOK func(holder map[string]interface{}, schema uintptr, key string)
	// starKey is RecordOptions.StarKey.
	starKey bool
	// boundRec is RecordOptions.BoundRecord.
	boundRec func(m map[string]interface{}) bool
	// keyed is set while checkUnique checks a dynamic map's entries: their
	// findings are located at the repeating entry and name it by its key.
	// keyedCopies maps each copy validated in place of a node of the data
	// (by identity, holding the copy) to that node (noteCopy). keyedCopy
	// is set while a parent's check of a dynamic map checks the list as a
	// whole: those findings are secondary, copies of what the group whose
	// map it is finds (ValidateDynamicEntries), dropped when it does.
	keyed       *keyedSet
	canonCopies map[uintptr]canonCopy
	keyedCopy   bool
	// across is set while checkUniqueAcross checks a list's entries and
	// the records its array entries hold together: by index, the entry
	// (an array's index, or -1 for every object entry) each was read from.
	across []int
	// instance is RecordOptions.Instance, and root the validated path.
	instance map[string]map[string]interface{}
	root     string
	// anc holds the data nodes (JSON objects) above the node whose fields
	// are being checked, from the record down, with that node last; a
	// leafref's relative path climbs them (leafref.go).
	anc []map[string]interface{}
	// lrSets caches the values an absolute leafref path without predicates
	// selects (leafref.go).
	lrSets map[*leafrefInfo]*leafrefSet
	res    *ValidationResult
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
	// doc is set when the record is a whole document (xdoc.go).
	doc *xdoc
	// held is the context a must is evaluated in over a record that
	// holds all its data (must_absent.go).
	held xheld
	// shared is RecordOptions.Shared: a must doesn't take an optional
	// leaf the record lacks as absent. pathValues holds the records (by
	// item, 0 for a lone record) that hold a path variable's value the
	// record held itself (HeldPathValue): neither does a must over them.
	// hidden holds, by item, the fields that are path values the caller
	// put back (PathVar), which the output doesn't hold as leaves: a must
	// over the record reads them as absent, or as not known where the
	// record's path doesn't name its node (notePathValues, #956).
	// hideNames and hideData are the record being walked's (validateItem).
	shared     bool
	pathValues map[int]bool
	hidden     map[int]map[string]bool
	pathOf     func(map[string]interface{}) []string
	hideNames  map[string]bool
	hideData   uintptr

	// opaqueKeys holds, by a record copy's identity (recordEntries),
	// the key leaves a formatted path segment keys it by: present in the
	// output, with no value to check (#808 review, #811).
	opaqueKeys map[uintptr][]string
	// inRecords is set while the records at a '*' key are checked
	// (checkRecordEntries): their findings are secondary.
	inRecords bool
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
	// schema and holder are the schema node and data node whose children
	// are checked (set by validateItem), for DedupeResults; nil above.
	schema *yang.Entry
	holder map[string]interface{}
	// node is the data node whose children are checked, for evaluating
	// when conditions (set by validateItem); parent is the data node
	// above it, nil above the record.
	node, parent *xnode
	// ent is, under an entry of a map a dynamic path segment made
	// (keyedEntries), the entry's map in the data, and entPath the steps
	// from it to the node: findings are located there
	// (RecordOptions.LocateIn), or nowhere. entField, when set, is the
	// field they are located at in place of their own.
	ent      map[string]interface{}
	entPath  []PathStep
	entField string
	// entWhole locates a finding under ent at the entry's record itself
	// (its first line), whatever its field; noLine gives a finding no
	// line (a count over a dynamic map's entries).
	entWhole, noLine bool
	// secondary marks the findings made in s secondary
	// (RecordOptions.Secondary): a parent's copy of a finding about a
	// dynamic map as a whole (keyedCopy).
	secondary bool
	// locAs, at a record's level, is the record's field a finding is
	// located at in place of its own (a key checked for a path variable
	// named otherwise, checkKeys).
	locAs string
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
	c := scope{path: s.path + "/" + name, index: index, item: s.item, top: s.top, parent: s.node, ent: s.ent, entWhole: s.entWhole, noLine: s.noLine}
	if c.top == "" {
		c.top = name
	}
	if c.ent != nil {
		c.entPath = append(append([]PathStep(nil), s.entPath...), PathStep{Key: name, Index: -1})
	}
	return c
}

// isScalar reports whether v is a leaf's value: no list, dict or pointer.
func isScalar(v interface{}) bool {
	switch v.(type) {
	case nil, string, bool, int, int64, uint64, float64, json.Number:
		return true
	case map[string]interface{}, []interface{}:
		return false
	}
	switch reflect.ValueOf(v).Kind() {
	case reflect.Map, reflect.Slice, reflect.Array, reflect.Struct, reflect.Ptr, reflect.Interface, reflect.Func, reflect.Chan:
		return false
	}
	return true
}

// newError makes an error or warning about field of s's node, positioned
// with the locator.
func (w *walker) newError(s scope, field, msg string) *ValidationError {
	holder := s.holder
	if orig := w.standsFor(holder); orig != nil {
		// A copy validated in place of a node of the output (a record
		// with its path values read as keys, a dynamic map's entry with
		// its key filled in) stands for it, for DedupeResults.
		holder = orig
	}
	e := &ValidationError{GroupName: w.group, Path: s.path, Field: field, Message: msg, node: s.schema, holder: holder, depth: w.depth, nesting: w.nesting, index: s.index}
	if s.holder != nil && field != "" {
		// The value as this check saw it: DedupeResults drops a finding
		// another check repeats only about the same value (#714). Only a
		// scalar is printed (#727 review F4); a finding about a list, a
		// dict or the node itself is never dropped that way.
		if val, ok := s.holder[field]; ok && isScalar(val) {
			e.value, e.scalar, e.val = fmt.Sprintf("%#v", val), true, val
		}
	}
	if w.secondary != nil {
		top := s.top
		if top == "" {
			top = field
		}
		item := s.item
		if item < 0 {
			item = 0
		}
		e.secondary = w.secondary(item, top)
	}
	if s.secondary || w.inRecords {
		e.secondary = true
	}
	if e.secondary && w.foreign != nil && field != "" && holder != nil {
		e.foreign = w.foreign(holder, field)
	}
	if s.noLine {
		return e
	}
	if s.ent != nil {
		// Under an entry of a dynamic map: at the line its value came
		// from, or none, never the record's (#713).
		path, key := s.entPath, field
		if s.entField != "" {
			key = s.entField
		}
		if s.entWhole {
			path, key = nil, ""
		}
		if w.locIn != nil {
			if pos, ok := w.locIn(s.ent, path, key); ok {
				e.Input, e.Line, e.Column = pos.Input, pos.Line, pos.Column
			}
		}
		return e
	}
	if top := s.top; w.lineless != nil && (top != "" || field != "") {
		if top == "" {
			top = field
		}
		if w.lineless[s.item][top] {
			return e // a key a literal path segment set (#740)
		}
	}
	if w.writtenBy != nil && field != "" && holder != nil {
		if pos, ok, set := w.writtenBy(holder, field); set {
			if ok {
				e.Input, e.Line, e.Column = pos.Input, pos.Line, pos.Column
			}
			return e
		}
	}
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
	if s.locAs != "" && s.top == "" {
		key = s.locAs
	} else if alt := w.renamed[s.item][key]; alt != "" {
		key = alt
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

// failCount reports an entry count of the list field of s's node
// (ValidationError.IsCount), at no line; at is the scope of the data node
// whose check counted it (s's, or the record's above an absent
// container), and key the list's path from it ("/mport",
// "/limits/lim"), which CountedIn names.
func (w *walker) failCount(s, at scope, key, field, msg string) {
	s.noLine = true
	w.fail(s, field, msg)
	e := w.res.Errors[len(w.res.Errors)-1]
	e.count, e.countNode, e.countKey = true, at.schema, key
	e.countHolder = w.countHolderOf(at)
}

// countHolderOf is the data node of the output scope s checks: the node a
// copy validated in its place stands for.
func (w *walker) countHolderOf(s scope) map[string]interface{} {
	if orig := w.standsFor(s.holder); orig != nil {
		return orig
	}
	return s.holder
}

// countSeen tells RecordOptions.CountSeen that the list at key below s's
// node was counted (or not required) and is within its limits.
func (w *walker) countSeen(s scope, key string) {
	if w.countOK == nil || s.holder == nil {
		return
	}
	w.countOK(w.countHolderOf(s), entryID(s.schema), key)
}

// absentCountsSeen tells RecordOptions.CountSeen that the counts the
// non-presence container child of s's node requires when it is absent
// are not reported at s's node: the container exists, and its own check
// counts them, or they don't apply.
func (w *walker) absentCountsSeen(s scope, child *yang.Entry) {
	if w.countOK == nil {
		return
	}
	for _, r := range w.v.info(child).absent {
		if r.count {
			w.countSeen(s, r.path+"/"+r.field)
		}
	}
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

	for p := schemaEntry.Parent; p != nil; p = p.Parent {
		w.depth++
	}

	if w.config && schemaEntry.ReadOnly() {
		result.Valid = false
		result.Errors = append(result.Errors, &ValidationError{
			GroupName: w.group,
			Path:      yangPath,
			Message:   fmt.Sprintf("YANG path '%s' is config false (state data), which configuration data can't hold", yangPath),
			once:      true,
		})
		return
	}

	var item map[string]interface{}
	switch d := data.(type) {
	case map[string]interface{}:
		w.notePathValues(-1, d)
		d = w.litRecord(-1, w.pathVarRecord(-1, d, schemaEntry), schemaEntry)
		item = w.localNames(d, schemaEntry, scope{path: yangPath, index: -1, item: -1})
	case []map[string]interface{}:
		var local []map[string]interface{}
		for i, orig := range d {
			w.notePathValues(i, orig)
			rec := w.litRecord(i, w.pathVarRecord(i, orig, schemaEntry), schemaEntry)
			if m := w.localNames(rec, schemaEntry, scope{path: yangPath, index: i, item: i}); !sameMap(m, orig) {
				if local == nil {
					local = append([]map[string]interface{}(nil), d...)
				}
				local[i] = m
			}
		}
		if local != nil {
			d = local
		}
		if e := levelError(d, schemaEntry, yangPath, w.group); e != nil {
			result.Valid = false
			result.Errors = append(result.Errors, e)
		} else if len(d) > 1 && !w.shaped && isContainer(schemaEntry) && !w.recordsSpread(schemaEntry) {
			// #682: a container has one instance, so one record; the
			// records are still checked one by one below. (A level error
			// already says the path names the container, not its list.)
			result.Valid = false
			result.Errors = append(result.Errors, &ValidationError{GroupName: w.group, Path: yangPath, Message: fmt.Sprintf(
				"YANG path '%s' names container '%s', which holds one instance, but the group has %d records: bind the list they are entries of, or save one record",
				yangPath, schemaEntry.Name, len(d))})
		}
		for i, item := range d {
			w.validateItem(item, schemaEntry, scope{path: yangPath, index: i, item: i})
			w.checkKeys(i, scope{path: yangPath, index: i, item: i})
			w.checkLits(i, scope{path: yangPath, index: i, item: i})
		}
		if len(d) > 0 {
			w.checkLitKeys(scope{path: yangPath, index: -1, item: -1})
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
		item = w.localNames(item, schemaEntry, scope{path: yangPath, index: -1, item: -1})
	}

	if e := levelError([]map[string]interface{}{item}, schemaEntry, yangPath, w.group); e != nil {
		result.Valid = false
		result.Errors = append(result.Errors, e)
	}
	w.validateItem(item, schemaEntry, scope{path: yangPath, index: -1, item: -1})
	w.checkKeys(-1, scope{path: yangPath, index: -1, item: -1})
	w.checkLits(-1, scope{path: yangPath, index: -1, item: -1})
	w.checkLitKeys(scope{path: yangPath, index: -1, item: -1})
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
	s.schema, s.holder = schemaEntry, data
	if w.visit != nil {
		node := data
		if orig := w.standsFor(data); orig != nil {
			node = orig
		}
		w.visit(node, data, entryID(schemaEntry))
	}
	info := w.v.info(schemaEntry)
	if s.top == "" && s.item < 0 && w.instance != nil && w.incomplete == nil && schemaEntry.Parent == nil {
		// A module's top-level data of a whole document: its node is the
		// document's root (xdoc.go).
		w.doc = w.v.newXdoc(schemaEntry.Name, schemaEntry, data, w.instance)
		s.node = w.doc.root
	} else if info.condsBelow || s.top == "" && w.v.props(schemaEntry).hasMusts() {
		s.node = &xnode{value: data, entry: schemaEntry, parent: s.parent, index: -1}
	}
	if s.top == "" {
		// A record: the path values it holds aren't the output's
		// (notePathValues).
		w.hideNames, w.hideData = w.hidden[max(s.item, 0)], 0
		if w.hideNames != nil {
			w.hideData = dataIdentity(data)
		}
	}
	if s.top == "" && !s.node.isRoot() && w.v.props(schemaEntry).hasMusts() {
		// The record is a node of its own: its must statements apply.
		w.checkMusts([]*xnode{s.node}, "", schemaEntry, s)
	}
	if s.top == "" {
		// A record: what is above it isn't known (leafref.go).
		w.anc = w.anc[:0]
	}
	w.anc = append(w.anc, data)
	depth := len(w.anc) - 1
	lacking := w.lacking(s)
	for _, k := range info.keys {
		if lacking {
			break
		}
		_, ok := data[k]
		ok = ok || slices.Contains(w.opaqueKeys[mapPtr(data)], k)
		if !w.v.StrictListKeys {
			w.countKey(s, k, !ok)
		} else if !ok {
			w.fail(s, k, fmt.Sprintf("List key '%s' is missing", k)+s.inItem())
		}
	}
	w.validateRequired(data, schemaEntry, s)
	w.validateFieldTypes(data, names, schemaEntry, s)
	w.validateConstraints(data, names, schemaEntry, s)
	w.anc = w.anc[:depth]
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
		if w.config && child.ReadOnly() {
			// Configuration data holds no config false node.
			continue
		}
		// required reports whether the node's existence is true, so a
		// requirement of it applies; it is evaluated only where one
		// would. An undecided when is warned about (#652): what it
		// requires isn't checked.
		required := func() bool {
			state, c := w.condVerdict(info.conds[name], name, child, s.node, s)
			if state == triUnknown && c != nil {
				w.warn(s, name, fmt.Sprintf("Field '%s' is required if %s holds, which gottp can't decide here (%s), so whether the field is missing isn't checked", name, c.describe(), w.undecidedWhy()), true)
			}
			return state == triTrue
		}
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
				if p.mandatory && !lacking && required() {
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
			if lacking {
				continue
			}
			switch {
			case child.ListAttr != nil:
				if p.min > 0 && required() {
					w.failCount(s, s, "/"+name, name, countMessage(name, 0, "fewer", "min-elements", p.min)+s.inItem())
				} else {
					w.countSeen(s, "/"+name)
				}
			case w.v.nonPresence(child):
				if !w.absentRequires(child) || !required() {
					w.absentCountsSeen(s, child)
					continue
				}
				for _, r := range w.v.info(child).absent {
					if w.config && r.readOnly {
						continue
					}
					// r.path starts with "/"+name.
					cs := s.child(name, s.index)
					cs.path = s.path + r.path
					msg := r.msg
					if msg == "" {
						msg = w.requiredMessage(cs.path, r.field)
					}
					if r.count {
						w.failCount(cs, s, r.path+"/"+r.field, r.field, msg+s.inItem())
						continue
					}
					w.fail(cs, r.field, msg+s.inItem())
				}
			case p.mandatory:
				if required() {
					w.fail(s, name, w.requiredMessage(s.path, name)+s.inItem())
				}
			}
			continue
		}
		if w.v.nonPresence(child) {
			// The container exists: the counts it requires are judged
			// in it (absentCountsSeen).
			w.absentCountsSeen(s, child)
		}
		if child.ListAttr != nil && !p.skip {
			n := entryCount(value)
			cs := s
			if m, ok := value.(map[string]interface{}); ok {
				if keyed, ok := w.keyedMap(m, child); ok {
					if !keyed.countable() {
						// An entry that is not an object (a list of
						// records saved at its key): its shape is
						// reported, and the entries can't be counted
						// (#752), unless the objects alone are more
						// than max-elements, which is then certain.
						// Judged here all the same, so no other check's
						// count of the map stays.
						if n := keyed.objects(); uint64(n) > p.max {
							cs.noLine, cs.secondary = true, true
							w.failCount(cs, s, "/"+name, name, atLeastMessage(name, n, p.max)+s.inItem())
						} else {
							w.countSeen(s, "/"+name)
						}
						continue
					}
					// A count over a dynamic map's entries: no line
					// holds it (#713). A bound group whose path made
					// the map counts them too (ValidateDynamicEntries,
					// #732): this copy is then dropped.
					n, cs.noLine, cs.secondary = len(keyed.values), true, true
				}
			}
			if uint64(n) < p.min {
				w.failCount(cs, s, "/"+name, name, countMessage(name, n, "fewer", "min-elements", p.min)+s.inItem())
			}
			if uint64(n) > p.max {
				w.failCount(cs, s, "/"+name, name, countMessage(name, n, "more", "max-elements", p.max)+s.inItem())
			}
			if uint64(n) >= p.min && uint64(n) <= p.max {
				w.countSeen(s, "/"+name)
			}
		}
	}
}

// absentRequires reports whether the non-presence container entry, absent,
// lacks a node it must hold (validateRequired).
func (w *walker) absentRequires(entry *yang.Entry) bool {
	for _, r := range w.v.info(entry).absent {
		if !w.config || !r.readOnly {
			return true
		}
	}
	return false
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
		value := asList(data[name])
		childEntry, exists := lookupChild(schemaEntry, name)
		if !exists {
			// Field not in schema - this might be okay if schema allows additional fields
			// For now, we'll just warn
			msg := fmt.Sprintf("Field '%s' not defined in YANG schema", name)
			if name == "_" && w.nullKey != nil {
				if m := w.nullKey(data); m != "" {
					msg = m
				}
			}
			w.warn(s, name, msg, false)
			continue
		}

		if w.config && childEntry.ReadOnly() {
			// RFC 8342 5.1: configuration holds no config false node. The
			// nodes under it aren't checked.
			w.fail(s, name, fmt.Sprintf("Field '%s' is config false (state data), which configuration data can't hold", name)+s.inItem())
			continue
		}

		if c, state := w.presentCondition(info, schemaEntry, name, childEntry, s); state == triFalse {
			w.fail(s, name, fmt.Sprintf("Field '%s' is present, but its condition (%s) is false", name, c.describe())+s.inItem())
		} else {
			if c != nil {
				// #652: an undecided when is said, not passed.
				w.warn(s, name, fmt.Sprintf("Field '%s' is present under %s, which gottp can't decide here (%s), so whether the field may exist isn't checked", name, c.describe(), w.undecidedWhy()), true)
			}
			if w.v.props(childEntry).hasMusts() {
				w.checkChildMusts(name, childEntry, s)
			}
		}

		if w.strict {
			if !w.checkEncoding(name, value, childEntry, s) {
				continue
			}
			if t, _ := v.effectiveType(childEntry); t != nil && t.Kind == yang.Yempty && childEntry.ListAttr == nil {
				value = nil // [null], checkEncoding checked
			}
		}

		// Validate type: a leafref's values are its target's (RFC 7950
		// 9.9), and must be values of the target's instances (leafref.go).
		if childEntry.Type != nil {
			typ, typEntry := v.effectiveType(childEntry)
			slice, isList := value.([]interface{})
			if isList && childEntry.ListAttr == nil && typ != nil && typ.Kind == yang.Yempty && len(slice) == 1 && slice[0] == nil {
				// An empty leaf in RFC 7951's encoding, [null].
				value, slice, isList = nil, nil, false
			}
			if isList && childEntry.ListAttr == nil {
				// A leaf has one value; only a leaf-list takes a list
				// (#682).
				w.fail(s, name, fmt.Sprintf("Field '%s' is a leaf, which holds one value, but its value is a list of %d %s", name, len(slice), plural(len(slice), "value", "values"))+s.inItem())
			} else if isList {
				// A leaf-list: validate each element individually
				for i, elem := range slice {
					if !v.validateValueType(elem, typ, typEntry, w.strict) {
						got, expected := describeMismatch(elem, typ)
						msg := fmt.Sprintf("Field '%s' leaf-list element [%d] has %s, expected %s", name, i, got, expected)
						if s.index >= 0 {
							msg = fmt.Sprintf("Field '%s' leaf-list element [%d] has %s in item %d, expected %s", name, i, got, s.index, expected)
						}
						w.fail(s, name, msg)
					} else {
						w.checkLeafref(data, name, i, elem, childEntry, s)
					}
				}
			} else if !v.validateValueType(value, typ, typEntry, w.strict) {
				w.fail(s, name, typeMessage(name, value, typ, s.index))
				w.res.Errors[len(w.res.Errors)-1].valueCheck = true
			} else {
				w.checkLeafref(data, name, -1, value, childEntry, s)
			}
		}

		// Recursively validate nested objects. A value of the wrong shape
		// is an error, never skipped (#682); RFC 7951 data had
		// checkEncoding say so already.
		if childEntry.Dir != nil {
			var ks *keyedSet
			if nestedMap, ok := value.(map[string]interface{}); ok {
				if keyed, ok := w.keyedMap(nestedMap, childEntry); ok {
					// A map a dynamic path segment made: the list's
					// entries, keyed by its variable (#713).
					value, ks = keyed.values, keyed
					for _, h := range keyed.nulls {
						// A stray '_' a path's '_' segment made beside
						// the entries (#827): said as where it is.
						ns := s.child(name, s.index)
						ns.schema, ns.holder = childEntry, h
						w.warn(ns, "_", w.nullKey(h), false)
					}
				}
			}
			if nestedMap, ok := value.(map[string]interface{}); ok {
				w.validateItem(nestedMap, childEntry, s.child(name, s.index))
			} else if nestedArray, ok := value.([]interface{}); ok {
				if len(nestedArray) > 0 {
					id := [2]uintptr{reflect.ValueOf(nestedArray).Pointer(), uintptr(len(nestedArray))}
					if w.shapeSeen[id] {
						continue // checked already, in another record
					}
					if w.shapeSeen == nil {
						w.shapeSeen = map[[2]uintptr]bool{}
					}
					w.shapeSeen[id] = true
				}
				if isContainer(childEntry) {
					w.fail(s, name, fmt.Sprintf("Field '%s' is a container, which holds one instance, but its value is a list of %d %s", name, len(nestedArray), plural(len(nestedArray), "entry", "entries"))+s.inItem())
				}
				// Validate the entries, of a list or (wrongly) of a
				// container alike.
				var entries []map[string]interface{}
				var indices []int
				for i, item := range nestedArray {
					if itemMap, ok := item.(map[string]interface{}); ok {
						cs := s.child(name, i)
						if ks != nil {
							cs.ent, cs.entPath = ks.origs[i], nil
						} else if cs.ent != nil {
							cs.entPath[len(cs.entPath)-1].Index = i
						}
						w.validateItem(itemMap, childEntry, cs)
						if ks != nil {
							w.checkLitEntry(ks, i, childEntry, cs)
						}
						entries = append(entries, itemMap)
						indices = append(indices, i)
					} else if ks != nil {
						// At the first record the entry holds, or no line.
						es := s
						es.ent, es.entWhole = firstMap(item), true
						es.noLine = es.ent == nil
						es.secondary = true
						w.fail(es, name, fmt.Sprintf("Field '%s' entry '%s' has %s, expected an object", name, ks.labels[i], jsonKind(item))+s.inItem())
						w.res.Errors[len(w.res.Errors)-1].entries = []string{ks.labels[i]}
						w.checkRecordEntries(ks, i, name, childEntry, s)
					} else {
						w.fail(s, name, fmt.Sprintf("Field '%s' entry [%d] has %s, expected an object", name, i, jsonKind(item))+s.inItem())
					}
				}
				if childEntry.IsList() {
					w.keyed, w.keyedCopy = ks, ks != nil
					w.checkUnique(s, name, childEntry, entries, indices, false)
					w.keyed, w.keyedCopy = nil, false
					if ks != nil && len(entries) < len(nestedArray) {
						w.checkUniqueAcross(ks, name, childEntry, s, true)
					}
				}
			} else {
				what := "a container"
				if childEntry.IsList() {
					what = "a list"
				}
				w.fail(s, name, fmt.Sprintf("Field '%s' is %s, but its value has %s, expected an object", name, what, jsonKind(value))+s.inItem())
			}
		}
	}
}

// checkRecordEntries checks the records entry i of ks holds, a list of
// records saved at the entry's keys (recordEntries, #808), each as the
// entry of the list node entry (field name of s's node) the output keys
// by those keys: its leaves, its key leaves against the segments (each at
// the line that captured it), a key that fails its key leaf (at no
// line), and the records' repeats of one another's keys. Each record's
// findings are located in it.
func (w *walker) checkRecordEntries(ks *keyedSet, i int, name string, entry *yang.Entry, s scope) {
	rs := w.recordEntries(ks, i, entry)
	if rs == nil {
		return
	}
	// The records aren't noted as seen (Visit): a check after the save
	// that judges them (a bound list group's place, #777) still does,
	// as it did, naming where they are and who saved them; this copy is
	// then a duplicate, never a miss.
	// Every finding in them, at any depth, is secondary: another
	// check's copy of it (the check after the save walks them too) is
	// kept, and one copy when there is none (#808 review round 3).
	visit, inRecords := w.visit, w.inRecords
	w.visit, w.inRecords = nil, true
	defer func() { w.visit, w.inRecords = visit, inRecords }()
	ne := len(w.res.Errors)
	defer func() {
		// A key put back in each record fails alike in each: one fact,
		// told once. (A repeat's warning is counted, its message set at
		// the end: never folded here.)
		w.res.Errors = append(w.res.Errors[:ne], uniqueFindings(w.res.Errors[ne:], keyNames(entry))...)
	}()
	var entries []map[string]interface{}
	var indices []int
	for j, val := range rs.values {
		m := val.(map[string]interface{})
		cs := s.child(name, i)
		cs.ent, cs.entPath = rs.origs[j], nil
		cs.secondary = true
		w.validateItem(m, entry, cs)
		w.checkLitEntry(rs, j, entry, cs)
		entries = append(entries, m)
		indices = append(indices, j)
	}
	keyed, keyedCopy := w.keyed, w.keyedCopy
	w.keyed, w.keyedCopy = rs, true
	w.checkUnique(s, name, entry, entries, indices, false)
	w.keyed, w.keyedCopy = keyed, keyedCopy
}

// checkUniqueAcross checks the unique constraints (not the key) of the
// list node entry (field name of s's node) across the entries of ks when
// some are lists of records saved at their keys (#752, #808): those
// records are entries of the list as much as an object entry is, so a
// record repeating another entry's unique values is a repeat (#827). The
// repeats within one entry's records, and among the object entries, are
// counted already (checkRecordEntries, checkUnique), so only the others
// are counted here, in the same warning. secondary is a parent's check of
// the map (keyedCopy).
func (w *walker) checkUniqueAcross(ks *keyedSet, name string, entry *yang.Entry, s scope, secondary bool) {
	all := &keyedSet{}
	var entries []map[string]interface{}
	var indices, groups []int
	add := func(m, orig map[string]interface{}, label string, group int) {
		all.origs = append(all.origs, orig)
		all.labels = append(all.labels, label)
		indices = append(indices, len(entries))
		entries = append(entries, m)
		groups = append(groups, group)
	}
	arrays := 0
	for i, v := range ks.values {
		switch v := v.(type) {
		case map[string]interface{}:
			add(v, ks.origs[i], ks.labels[i], -1)
		case []interface{}:
			rs := w.recordEntries(ks, i, entry)
			if rs == nil {
				continue
			}
			arrays++
			for j, r := range rs.values {
				add(r.(map[string]interface{}), rs.origs[j], rs.labels[j], i)
			}
		}
	}
	if arrays == 0 {
		return
	}
	keyed, keyedCopy, across := w.keyed, w.keyedCopy, w.across
	w.keyed, w.keyedCopy, w.across = all, secondary, groups
	w.checkUnique(s, name, entry, entries, indices, false)
	w.keyed, w.keyedCopy, w.across = keyed, keyedCopy, across
}

// uniqueFindings is list without the findings about one of the key
// leaves keys that an earlier one of it repeats: same field, message,
// input and line.
func uniqueFindings(list []*ValidationError, keys []string) []*ValidationError {
	type told struct {
		field, msg, input string
		line              int
	}
	seen := make(map[told]bool, len(list))
	out := list[:0:0]
	for _, e := range list {
		k := told{e.Field, e.Message, e.Input, e.Line}
		if !slices.Contains(keys, e.Field) || !seen[k] {
			seen[k] = true
			out = append(out, e)
		}
	}
	return out
}

// typeMessage is the message of the finding that value, field name's
// value in item index (-1 for none), is not of the type typ.
func typeMessage(name string, value interface{}, typ *yang.YangType, index int) string {
	got, expected := describeMismatch(value, typ)
	if index >= 0 {
		return fmt.Sprintf("Field '%s' has %s in item %d, expected %s", name, got, index, expected)
	}
	return fmt.Sprintf("Field '%s' has %s, expected %s", name, got, expected)
}

// validateValueType checks if a value matches the expected YANG type. fd
// holds a union's decimal64 member to its fraction-digits too (RFC 7951
// data: see validateConstraints).
func (v *Validator) validateValueType(value interface{}, yangType *yang.YangType, entry *yang.Entry, fd bool) bool {
	// member is set for a union's member type, whose restrictions decide
	// whether the value is of that member type.
	return v.typeOK(value, yangType, entry, entry != nil && entry.Type != yangType, fd)
}

// valueOfType is validateValueType, where member says whether yangType's
// restrictions (range, length, patterns) decide too: they
// do for a union's member type and a leafref's target type, while a leaf's
// own are checked, with specific messages, by validateConstraints.
func (v *Validator) valueOfType(value interface{}, yangType *yang.YangType, entry *yang.Entry, member bool) bool {
	return v.typeOK(value, yangType, entry, member, false)
}

// typeOK is valueOfType, where fd holds a member decimal64 type to its
// fraction-digits (RFC 7950 9.3.4) too.
func (v *Validator) typeOK(value interface{}, yangType *yang.YangType, entry *yang.Entry, member, fd bool) bool {
	if yangType == nil {
		return true
	}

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
		case string:
			// RFC 7951 6.1: an int64 is a JSON string. The range check
			// decides whether it fits.
			ok = yangType.Kind == yang.Yint64 && integerLexical(val)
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
		case string:
			// RFC 7951 6.1: a uint64 is a JSON string ("-0" is 0).
			ok = yangType.Kind == yang.Yuint64 && integerLexical(val)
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
			// RFC 7951 6.1: a decimal64 is a JSON string, in the lexical
			// form of RFC 7950 9.3.1.
			ok = decimalLexical(val)
		}
		if ok && member && fd && !fractionDigitsOK(value, yangType.FractionDigits) {
			return false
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
		// A union's leafref member: the value is of its target's type,
		// restrictions included. (A leaf's own leafref is checked against
		// its target's type by effectiveType's callers.) A path gottp
		// can't resolve leaves the type unchecked; checkLeafref warns.
		if t := v.leafref(entry, yangType); t.target != nil {
			return v.typeOK(value, t.target.Type, t.target, true, fd)
		}
		return true
	case yang.Yempty:
		// Empty type - value should be null or empty
		return value == nil
	case yang.Yunion:
		// Union type - check if value matches any of the union types
		if yangType.Type != nil {
			for _, unionType := range yangType.Type {
				if v.typeOK(value, unionType, entry, true, fd) {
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
		value := asList(data[name])
		childEntry, exists := lookupChild(schemaEntry, name)
		if !exists || childEntry.Type == nil || w.config && childEntry.ReadOnly() {
			continue
		}
		// A leafref's restrictions are its target's.
		typ, typEntry := v.effectiveType(childEntry)
		// ofType reports whether val is of the leaf's type: a value of
		// another type has its type finding only (validateFieldTypes),
		// never also a range, length, pattern or fraction-digits finding
		// that judges it as if it were of the type (#762). Asked only of a
		// value a restriction fails.
		ofType := func(val interface{}) bool {
			return v.validateValueType(val, typ, typEntry, w.strict)
		}
		// fail reports msg about the scalar value (element < 0) or a
		// leaf-list element: one about the scalar judges the value
		// (ValidationError.IsValueCheck).
		fail := func(msg string, element int) {
			w.fail(s, name, msg)
			if element < 0 {
				w.res.Errors[len(w.res.Errors)-1].valueCheck = true
			}
		}

		// RFC 7950 9.3.4: a decimal64 value has at most fraction-digits
		// digits after the point. Checked only in RFC 7951 data: the
		// schema inferrer gives every to_float leaf fraction-digits 6,
		// counting on a parse's output not being held to it.
		if w.strict && typ.Kind == yang.Ydecimal64 {
			checkFD := func(val interface{}, element int) {
				if fractionDigitsOK(val, typ.FractionDigits) || !ofType(val) {
					return
				}
				what := fmt.Sprintf("Field '%s'", name)
				if element >= 0 {
					what = fmt.Sprintf("Field '%s' leaf-list element [%d]", name, element)
				}
				fail(fmt.Sprintf("%s value %s has more fraction digits than its type's fraction-digits %d", what, quoteValue(val), typ.FractionDigits)+s.inItem(), element)
			}
			if slice, ok := value.([]interface{}); ok {
				for i, elem := range slice {
					checkFD(elem, i)
				}
			} else {
				checkFD(value, -1)
			}
		}

		// Validate range constraints for numeric types
		if typ.Range != nil {
			if slice, ok := value.([]interface{}); ok {
				// Validate range for each leaf-list element
				for i, elem := range slice {
					if !v.validateRange(elem, typ.Range) && ofType(elem) {
						msg := fmt.Sprintf("Field '%s' leaf-list element [%d] value is out of range", name, i)
						if index >= 0 {
							msg = fmt.Sprintf("Field '%s' leaf-list element [%d] value is out of range in item %d", name, i, index)
						}
						w.fail(s, name, msg)
					}
				}
			} else if !v.validateRange(value, typ.Range) && ofType(value) {
				msg := fmt.Sprintf("Field '%s' value is out of range", name)
				if index >= 0 {
					msg = fmt.Sprintf("Field '%s' value is out of range in item %d", name, index)
				}
				fail(msg, -1)
			}
		}

		// Validate length constraints for string types
		if typ.Length != nil {
			if slice, ok := value.([]interface{}); ok {
				for i, elem := range slice {
					if strElem, ok := elem.(string); ok {
						if !v.validateLength(strElem, typ.Length) && ofType(strElem) {
							msg := fmt.Sprintf("Field '%s' leaf-list element [%d] length is out of range", name, i)
							if index >= 0 {
								msg = fmt.Sprintf("Field '%s' leaf-list element [%d] length is out of range in item %d", name, i, index)
							}
							w.fail(s, name, msg)
						}
					}
				}
			} else if strValue, ok := value.(string); ok {
				if !v.validateLength(strValue, typ.Length) && ofType(strValue) {
					msg := fmt.Sprintf("Field '%s' length is out of range", name)
					if index >= 0 {
						msg = fmt.Sprintf("Field '%s' length is out of range in item %d", name, index)
					}
					fail(msg, -1)
				}
			}
		}

		// Validate pattern constraints for string types. Union members'
		// patterns are checked by validateValueType.
		if len(typ.Pattern) > 0 && typ.Kind == yang.Ystring {
			check := func(str string, element int) {
				failed, ok := v.checkPatterns(str, typ)
				if ok || !ofType(str) {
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
				fail(msg, element)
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
		for _, msg := range v.uncheckablePatterns(typ) {
			w.warn(s, name, fmt.Sprintf("Field '%s' %s; values are not checked against it", name, msg), true)
		}
	}
}

func (v *Validator) validateRange(value interface{}, ranges yang.YangRange) bool {
	n := exactInt(value)
	if str, ok := value.(string); ok && n == nil && decimalLexical(str) {
		// RFC 7951's string form of a 64-bit or decimal64 value: compared
		// exactly, as a float64 would round it.
		n, _ = new(big.Rat).SetString(str)
	}
	if n != nil {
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

// presentCondition evaluates the conditions of the data node name under
// entry (on it, and on the choices and cases it is in) in s's node: it
// returns triFalse with the condition that is false, or, when none is,
// the when that is undecided (nil when none is: condVerdict).
func (w *walker) presentCondition(info *entryInfo, entry *yang.Entry, name string, child *yang.Entry, s scope) (*condition, tri) {
	if !info.condsBelow {
		return nil, triTrue
	}
	var undecided *condition
	holder := entry
	for depth := 0; depth < 64; depth++ {
		if depth > 0 {
			info = w.v.info(holder)
		}
		if holder.Dir[name] == child {
			state, c := w.condVerdict(info.conds[name], name, child, s.node, s)
			if state == triFalse {
				return c, triFalse
			}
			if undecided == nil {
				undecided = c
			}
			return undecided, triUnknown
		}
		// Descend into the choice or case holding name.
		var next *yang.Entry
		for _, n := range info.names {
			c := holder.Dir[n]
			if !c.IsChoice() && !c.IsCase() {
				continue
			}
			if found, ok := lookupChild(c, name); ok && found == child {
				state, cond := w.condVerdict(info.conds[n], n, c, s.node, s)
				if state == triFalse {
					return cond, triFalse
				}
				if undecided == nil {
					undecided = cond
				}
				next = c
				break
			}
		}
		if next == nil {
			return undecided, triUnknown
		}
		holder = next
	}
	return undecided, triUnknown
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

// isContainer reports whether e is a container: a node with children that
// is not a list (nor a choice or case, which aren't data nodes).
func isContainer(e *yang.Entry) bool {
	return e.Dir != nil && e.ListAttr == nil && !e.IsChoice() && !e.IsCase()
}

// jsonKind names the JSON kind of a decoded value, for a message.
func jsonKind(v interface{}) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case map[string]interface{}:
		return "an object"
	case []interface{}, []map[string]interface{}:
		return "an array"
	default:
		return fmt.Sprintf("a number (%T)", v)
	}
}

// asList returns v as a []interface{} when it is a list of objects in
// another Go type, so that the checks of a value's shape see a list.
func asList(v interface{}) interface{} {
	if l, ok := v.([]map[string]interface{}); ok {
		out := make([]interface{}, len(l))
		for i, m := range l {
			out[i] = m
		}
		return out
	}
	return v
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ContainerOf reports whether yangPath names a container, and whether
// that container is under a list, whose every entry holds an instance of
// it.
func (v *Validator) ContainerOf(yangPath string) (name string, underList, ok bool) {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil || !isContainer(entry) {
		return "", false, false
	}
	for p := entry.Parent; p != nil; p = p.Parent {
		if p.IsList() {
			return entry.Name, true, true
		}
	}
	return entry.Name, false, true
}

// entryID is the identity of a schema node.
func entryID(e *yang.Entry) uintptr {
	if e == nil {
		return 0
	}
	return reflect.ValueOf(e).Pointer()
}

// SchemaNodeID is the identity of the schema node yangPath names (0 when
// it names none): the same node a finding's NodeID and a RecordOptions.Visit
// give for data checked as that node.
func (v *Validator) SchemaNodeID(yangPath string) uintptr {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil {
		return 0
	}
	return entryID(entry)
}

// Ancestor is a data node above a schema node (AncestorsOf).
type Ancestor struct {
	Name      string
	Container bool // a container, not a list
	// ID is the node's identity (SchemaNodeID), and Path its path as a
	// yang= path names it ("<module>:a/b").
	ID   uintptr
	Path string
}

// AncestorsOf lists the data nodes above the node yangPath names, nearest
// first, up to its module (choices and cases, which aren't data nodes,
// left out); nil when the path names no node.
func (v *Validator) AncestorsOf(yangPath string) []Ancestor {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil {
		return nil
	}
	mod, _, _ := strings.Cut(yangPath, ":")
	var out []Ancestor
	for p := entry.Parent; p != nil && p.Parent != nil; p = p.Parent {
		if p.IsChoice() || p.IsCase() {
			continue
		}
		var names []string
		for q := p; q != nil && q.Parent != nil; q = q.Parent {
			if !q.IsChoice() && !q.IsCase() {
				names = append([]string{q.Name}, names...)
			}
		}
		out = append(out, Ancestor{Name: p.Name, Container: isContainer(p), ID: entryID(p), Path: mod + ":" + strings.Join(names, "/")})
	}
	return out
}

// NodeKind is the kind of data node yangPath names: "container", "list",
// "leaf" or "leaf-list", or "" when it names none of those.
func (v *Validator) NodeKind(yangPath string) string {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	switch {
	case err != nil || entry == nil:
		return ""
	case entry.IsList():
		return "list"
	case isContainer(entry):
		return "container"
	case entry.IsLeafList():
		return "leaf-list"
	case entry.IsLeaf():
		return "leaf"
	}
	return ""
}

// AboveKey is a key segment of a group's path at a list above its bound
// node (AboveKeySegs): its index, the key leaf's name, and the list's
// path.
type AboveKey struct {
	Seg  int
	Leaf string
	List string
}

// AboveKeySegs is the segments of segs, the path of a group bound to
// yangPath, that PathPlan places at the key of a list above the bound
// node, dynamic or literal, in no particular order.
func (v *Validator) AboveKeySegs(yangPath string, segs []string) []AboveKey {
	pk, lits := v.PathPlan(yangPath, segs)
	mod, _, _ := strings.Cut(yangPath, ":")
	pathOf := func(e *yang.Entry) string {
		var names []string
		for x := e; x != nil && x.Parent != nil; x = x.Parent {
			if !x.IsChoice() && !x.IsCase() {
				names = append([]string{x.Name}, names...)
			}
		}
		return mod + ":" + strings.Join(names, "/")
	}
	var out []AboveKey
	for _, list := range pk {
		for _, k := range list {
			if !k.Own && k.Leaf != nil {
				out = append(out, AboveKey{Seg: k.Seg, Leaf: k.Leaf.Name, List: pathOf(k.Leaf.Parent)})
			}
		}
	}
	for _, l := range lits {
		if !l.Own && l.Leaf != nil {
			out = append(out, AboveKey{Seg: l.Seg, Leaf: l.Leaf.Name, List: pathOf(l.Leaf.Parent)})
		}
	}
	return out
}

// ListKeys is the key leaves of the list yangPath names, in the order of
// its key statement, without a module prefix; nil for another node.
func (v *Validator) ListKeys(yangPath string) []string {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil {
		return nil
	}
	return keyNames(entry)
}

// ChildOf is the data node named name directly under the node parentPath
// names (choices and cases looked through): its kind (NodeKind), identity
// and path; "" when there is none.
func (v *Validator) ChildOf(parentPath, name string) (kind string, id uintptr, path string) {
	entry, err := v.moduleSet.FindSchemaByPath(parentPath)
	if err != nil || entry == nil {
		return "", 0, ""
	}
	child, ok := lookupChild(entry, name)
	if !ok || child == nil {
		return "", 0, ""
	}
	path = parentPath + "/" + name
	return v.NodeKind(path), entryID(child), path
}
