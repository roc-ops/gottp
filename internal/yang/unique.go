package yang

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// The entries of one list instance have distinct keys (RFC 7950 7.8.2)
// and distinct values of each unique statement's leaves (7.8.3), and
// their number is within min-elements and max-elements (7.7.5-6).
//
// A list held inside a record (as a child group saves it) is one list
// instance, so its entries are checked: a repeated key or unique value is
// a warning that leaves Valid as it is, one per list and constraint with a
// count, or with StrictListKeys an error per entry, like a missing key.
//
// The records of a yang= group naming a list are entries of that list,
// but not provably of one instance: a "**" path merges records that share
// a key into one entry, another group or input may add entries to the
// same instance, and per_input results keep each input's apart. Their
// repeated keys and unique values and a record count beyond the list's
// limits are a warning that leaves Valid as it is, also with
// StrictListKeys. Records that are normally entries of several instances
// are not checked at all (recordsSpread): a group with a dynamic path, and
// one for a list under another list.

// recordsSpread reports whether the group's records for the list entry
// are normally spread over several list instances, so their count and
// repeated keys say nothing: the group's path is dynamic, or the list is
// under another list, whose every entry holds an instance of it (a
// subinterface 0 of each interface, say).
func (w *walker) recordsSpread(entry *yang.Entry) bool {
	if w.oneInstance {
		return false
	}
	if w.dynamic {
		return true
	}
	for p := entry.Parent; p != nil; p = p.Parent {
		if p.IsList() {
			return true
		}
	}
	return false
}

// dupCount counts the entries of a list (by path, for one constraint)
// that repeat an earlier entry's values.
type dupCount struct {
	dups, total int
	warning     *ValidationError
	first       string // the first repeat, for the message
}

// uniqueConstraint is a list's key or one of its unique statements: the
// paths of the leaves whose combined values must differ between entries.
type uniqueConstraint struct {
	what  string     // "key (a b)" or "unique (a b/c)"
	paths [][]string // each leaf's path from the entry
	// typed holds, per leaf, whether its values compare with their JSON
	// type: a union's (or a leafref's, or one the schema doesn't
	// resolve), where 1 and "1" may be values of different member types
	// (RFC 7951 6.10).
	typed []bool
}

// addLeaf adds the leaf at path from entry to c.
func (c *uniqueConstraint) addLeaf(entry *yang.Entry, path []string) {
	c.paths = append(c.paths, path)
	c.typed = append(c.typed, !singleType(entry, path))
}

// singleType reports whether the leaf at path from entry has a type that
// is not a union or a leafref, whose values compare by their lexical form
// alone.
func singleType(entry *yang.Entry, path []string) bool {
	for _, comp := range path {
		child, ok := lookupChild(entry, comp)
		if !ok {
			return false
		}
		entry = child
	}
	if entry.Type == nil {
		return false
	}
	switch entry.Type.Kind {
	case yang.Yunion, yang.Yleafref:
		return false
	}
	return true
}

// listConstraints computes a list's key and unique constraints. A list a
// deviation changes keeps only its key, as a deviation may add or remove
// unique statements goyang doesn't apply.
func (v *Validator) listConstraints(entry *yang.Entry, keys []string) []uniqueConstraint {
	var out []uniqueConstraint
	if len(keys) > 0 {
		c := uniqueConstraint{what: fmt.Sprintf("key (%s)", strings.Join(keys, " "))}
		for _, k := range keys {
			c.addLeaf(entry, []string{k})
		}
		out = append(out, c)
	}
	list, ok := entry.Node.(*yang.List)
	if !ok || (v.moduleSet != nil && v.moduleSet.isDeviated(entry)) {
		return out
	}
	for _, u := range list.Unique {
		if u == nil {
			continue
		}
		var names []string
		c := uniqueConstraint{}
		for _, f := range strings.Fields(u.Name) {
			var path []string
			for _, comp := range strings.Split(f, "/") {
				if _, name, ok := strings.Cut(comp, ":"); ok {
					comp = name
				}
				if comp != "" {
					path = append(path, comp)
				}
			}
			if len(path) == 0 {
				continue
			}
			names = append(names, strings.Join(path, "/"))
			c.addLeaf(entry, path)
		}
		if len(c.paths) == 0 {
			continue
		}
		c.what = fmt.Sprintf("unique (%s)", strings.Join(names, " "))
		out = append(out, c)
	}
	return out
}

// tuple is the combined values of c's leaves in data, an unambiguous
// encoding of each leaf's lexical form (with its JSON type, for the leaves
// c.typed marks). ok is false when a leaf is absent or its value is not a
// single value: the entry is then not compared (RFC 7950 7.8.3 compares
// only the entries holding all the leaves; a leaf with a default counts as
// held there, which gottp doesn't apply, so it may miss a repeat but never
// reports one that isn't).
func tuple(c uniqueConstraint, data map[string]interface{}) (key string, ok bool) {
	var kb strings.Builder
	for i, path := range c.paths {
		v, ok := leafAt(data, path)
		if !ok {
			return "", false
		}
		s, quoted, ok := scalarString(v)
		if !ok {
			return "", false
		}
		if c.typed[i] {
			switch {
			case quoted:
				kb.WriteByte('s')
			case v == nil:
				kb.WriteByte('e')
			default:
				if _, isBool := v.(bool); isBool {
					kb.WriteByte('b')
				} else {
					kb.WriteByte('n')
				}
			}
		}
		kb.WriteString(strconv.Itoa(len(s)))
		kb.WriteByte(':')
		kb.WriteString(s)
	}
	return kb.String(), true
}

// describeTuple describes c's leaves' values in data, for messages.
func describeTuple(c uniqueConstraint, data map[string]interface{}) string {
	var parts []string
	for _, path := range c.paths {
		v, _ := leafAt(data, path)
		s, quoted, _ := scalarString(v)
		if quoted {
			s = strconv.Quote(s)
		}
		parts = append(parts, strings.Join(path, "/")+"="+s)
	}
	return strings.Join(parts, ", ")
}

// leafAt returns the value at path under data.
func leafAt(data map[string]interface{}, path []string) (interface{}, bool) {
	var cur interface{} = data
	for _, comp := range path {
		m, isMap := cur.(map[string]interface{})
		if !isMap {
			return nil, false
		}
		var ok bool
		if cur, ok = m[comp]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// scalarString is a leaf value as compared for uniqueness: its lexical
// form, the same for 1 and 1.0 from JSON. Lists and maps are not compared.
func scalarString(v interface{}) (s string, quoted, ok bool) {
	switch val := v.(type) {
	case string:
		return val, true, true
	case bool:
		return strconv.FormatBool(val), false, true
	case nil:
		return "", false, true // an empty leaf
	case float64:
		if isWhole(val) {
			return strconv.FormatFloat(val, 'f', -1, 64), false, true
		}
		return strconv.FormatFloat(val, 'g', -1, 64), false, true
	case float32:
		return scalarString(float64(val))
	}
	if r := exactInt(v); r != nil {
		return r.Num().String(), false, true
	}
	return "", false, false
}

// checkUnique checks the entries of a list instance against its key and
// unique constraints. s is the scope of the node holding the list (for
// records, the group's path), listName the list's name, and indices the
// entries' item numbers. records is set for a group's records, which may
// not be one instance.
func (w *walker) checkUnique(s scope, listName string, entry *yang.Entry, entries []map[string]interface{}, indices []int, records bool) {
	if len(entries) < 2 {
		return
	}
	for _, c := range w.v.info(entry).unique {
		seen := make(map[string]int, len(entries))
		var count *dupCount
		isKey := strings.HasPrefix(c.what, "key ")
		if isKey && w.across != nil {
			continue
		}
		// For checkUniqueAcross, the entries (each array's records, the
		// object entries) a value was seen in: a repeat within one of
		// them is counted by that one's check.
		var seenIn map[string]map[int]bool
		for i, data := range entries {
			if isKey && w.keyed != nil && !records {
				data = w.keyTuple(w.keyed, indices[i], data, entry)
			}
			key, ok := tuple(c, data)
			if !ok {
				continue
			}
			first, dup := seen[key]
			if w.across != nil {
				g := w.across[i]
				if seenIn == nil {
					seenIn = map[string]map[int]bool{}
				}
				if seenIn[key] == nil {
					seenIn[key] = map[int]bool{}
				}
				in := seenIn[key][g]
				seenIn[key][g] = true
				if dup && in {
					continue
				}
			}
			if !dup {
				seen[key] = indices[i]
				continue
			}
			desc := describeTuple(c, data)
			es := s
			if records {
				es.item = indices[i]
				es.noLine = w.litTuple(indices[i], c.paths)
			}
			this, that := strconv.Itoa(indices[i]), strconv.Itoa(first)
			if k := w.keyed; k == nil && (!records || w.oneInstance) {
				// An entry of a list in the data: at the repeating entry's
				// line for the constraint's first leaf, or none, never the
				// line of the record holding the list (#733 review L3).
				leaf := c.paths[0]
				es.ent, es.entField = entries[i], leaf[len(leaf)-1]
				for _, step := range leaf[:len(leaf)-1] {
					es.entPath = append(es.entPath, PathStep{Key: step, Index: -1})
				}
			}
			if k := w.keyed; k != nil && !records {
				// A dynamic map's entries (#713): at the repeating
				// entry's line for the constraint's first leaf, or none,
				// each entry named by its key.
				leaf := c.paths[0]
				es.ent, es.entField = k.origs[indices[i]], leaf[len(leaf)-1]
				for _, step := range leaf[:len(leaf)-1] {
					es.entPath = append(es.entPath, PathStep{Key: step, Index: -1})
				}
				es.noLine = es.ent == nil
				es.secondary = w.keyedCopy
				this, that = "'"+k.labels[indices[i]]+"'", "'"+k.labels[first]+"'"
			}
			var label string
			if k := w.keyed; k != nil && !records {
				label = k.labels[indices[i]]
			}
			if !records && w.v.StrictListKeys {
				e := w.newError(es, listName, fmt.Sprintf("List '%s' entry %s repeats the %s of entry %s: %s", listName, this, c.what, that, desc)+es.inItem())
				e.leaves, e.list, e.rep, e.repAt = c.paths, entry, data, es.ent
				if label != "" {
					e.entries = []string{label}
				}
				w.res.Valid = false
				w.res.Errors = append(w.res.Errors, e)
				continue
			}
			if count == nil {
				count = w.dupCounter(es, listName, c.what, records)
				count.warning.leaves, count.warning.list = c.paths, entry
				if w.v.Legacy827 {
					count.warning.rep, count.warning.repAt = data, es.ent
				}
			}
			if count.dups == 0 && !w.v.Legacy827 {
				// The first repeat, which the message names, is where
				// the warning is: a later call for another item's list
				// (two items' records, #827) adds to the count only.
				count.warning.rep, count.warning.repAt = data, es.ent
			}
			if count.dups == 0 {
				if records && w.oneInstance {
					count.first = fmt.Sprintf("entry %d repeats entry %d, %s", indices[i], first, desc)
				} else if records {
					count.first = fmt.Sprintf("item %d repeats item %d, %s", indices[i], first, desc)
				} else {
					count.first = fmt.Sprintf("entry %s repeats entry %s, %s", this, that, desc) + es.inItem()
				}
			}
			count.dups++
			if label != "" && !slices.Contains(count.warning.entries, label) {
				// Once per entry: the records at one key (#808) repeat
				// it as often as they are.
				count.warning.entries = append(count.warning.entries, label)
			}
		}
		if count != nil && w.across == nil {
			count.total += len(entries)
		}
	}
}

// dupCounter returns the counter of repeats of what in the list at s's
// path, adding its warning on first use.
func (w *walker) dupCounter(s scope, listName, what string, records bool) *dupCount {
	if w.dups == nil {
		w.dups = map[[3]string]*dupCount{}
	}
	kind := "list"
	if records {
		kind = "records"
	}
	path := s.path
	if !records {
		path += "/" + listName
	}
	id := [3]string{path, what, kind}
	c := w.dups[id]
	if c == nil {
		field := listName
		if records {
			field = ""
		}
		c = &dupCount{warning: w.newError(s, field, "")}
		w.dups[id] = c
		w.res.Warnings = append(w.res.Warnings, c.warning)
		w.dupOrder = append(w.dupOrder, id)
	}
	return c
}

// finishDupWarnings sets the messages of the repeated-value warnings, now
// that the entries are counted.
func (w *walker) finishDupWarnings() {
	for _, id := range w.dupOrder {
		c := w.dups[id]
		listName := id[0][strings.LastIndex(id[0], "/")+1:]
		if id[2] == "records" && w.oneInstance {
			c.warning.Message = fmt.Sprintf("%d of %d entries of list '%s' in the output repeat the %s of an earlier entry (first: %s); YANG requires them to differ",
				c.dups, c.total, listName, id[1], c.first)
			continue
		}
		if id[2] == "records" {
			c.warning.Message = fmt.Sprintf("%d of %d records repeat the %s of an earlier record (first: %s); if the records are entries of one list instance, YANG requires them to differ",
				c.dups, c.total, id[1], c.first)
			continue
		}
		entries := "entries that repeat"
		if c.dups == 1 {
			entries = "entry that repeats"
		}
		c.warning.Message = fmt.Sprintf("List '%s' has %d %s the %s of an earlier entry of the same list (first: %s); YANG requires them to differ",
			listName, c.dups, entries, id[1], c.first)
	}
}

// checkRecordCount warns when a group has more records for the list its
// path names than the list's max-elements, or fewer (but some) than its
// min-elements. They may not be one list instance's entries (see above),
// so it is not an error. A group without records is not checked: the
// list's parent may not exist, and min-elements applies only when it does
// (RFC 7950 7.7.5).
func (w *walker) checkRecordCount(entry *yang.Entry, yangPath string, n int) {
	if n == 0 || w.counted || entry.ListAttr == nil || entry.Dir == nil {
		return
	}
	p := w.v.props(entry)
	if p.skip {
		return
	}
	records := "records"
	if n == 1 {
		records = "record"
	}
	s := scope{path: yangPath, index: -1, item: -1}
	switch {
	case uint64(n) > p.max:
		w.warn(s, "", fmt.Sprintf("The group has %d %s for list '%s', more than its max-elements %d; if they are entries of one list instance, YANG allows at most %d",
			n, records, entry.Name, p.max, p.max), false)
	case uint64(n) < p.min:
		w.warn(s, "", fmt.Sprintf("The group has %d %s for list '%s', fewer than its min-elements %d; unless other groups or inputs add entries to the same list instance, YANG requires at least %d",
			n, records, entry.Name, p.min, p.min), false)
	default:
		return
	}
	w.res.Warnings[len(w.res.Warnings)-1].recCount = true
}

// EntryLimits are the min-elements and max-elements of the list a yang=
// path names, against which the caller counts the entries of each of its
// instances in the results (#343).
type EntryLimits struct {
	List     string // the list's name
	Key      string // the list's schema path, the same for every yang= path naming it
	Min, Max uint64 // Max is math.MaxUint64 when unbounded
}

// EntryLimits returns the limits of the list yangPath names. ok is false
// when the path names no list, a list under another list (whose
// instances, one per entry of that list, a group's results don't tell
// apart), or a list whose counts aren't checked (a refine the validator
// can't apply, nodeProps.skip).
func (v *Validator) EntryLimits(yangPath string) (EntryLimits, bool) {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil || !entry.IsList() || entry.ListAttr == nil || entry.Dir == nil {
		return EntryLimits{}, false
	}
	for p := entry.Parent; p != nil; p = p.Parent {
		if p.IsList() {
			return EntryLimits{}, false
		}
	}
	p := v.props(entry)
	if p.skip {
		return EntryLimits{}, false
	}
	return EntryLimits{List: entry.Name, Key: entry.Path(), Min: p.min, Max: p.max}, true
}
