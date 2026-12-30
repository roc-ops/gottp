package compiled

import (
	"fmt"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/yang"
	"regexp"
	"slices"
	"strings"
)

// A dynamic path segment ({{ k }}) takes its variable out of the record:
// the output holds its value as a key, not a field (#713). YANG validates
// the record with the value put back only where the schema judges it
// (yang.Validator.PathVarChecked, pathVarsChecked), and is told which
// fields are such values (yangRestored, RecordOptions.PathVar). The maps a
// dynamic segment made are noted (noteDynKeys, RecordOptions.DynamicKeys),
// so a bound parent judges one at a list node keyed by the variable as
// that list's entries.

// wholeVarSegRe matches a path segment that is one variable and nothing
// else, with its formatter.
var wholeVarSegRe = regexp.MustCompile(`^\{\{\s*(\S+?)\s*\}\}(\**)$`)

// dynKeyMap is what a map a dynamic path segment made holds: the key leaf
// the segment fills (a bound group's path places it, PathVarPlan), or
// else the segment's variable, and the variable's value for each key of
// the map. name is "" when two segments that fill different keys made
// keys in it.
type dynKeyMap struct {
	name string
	vals map[string]interface{}
	// bound is set when a bound group's path placed the segment that
	// named the map (name is that key leaf): an unbound group's segment
	// saving into the same map, whose variable may be named otherwise,
	// makes entries of the same list and keeps the name (#748).
	bound bool
	// list is the identity of the list whose key leaf name is, when a
	// bound group's path placed the segment (PathKeys.ListAt), else 0:
	// another list's check reads the map by its own key (#808).
	list uintptr
	// placed is set when name came from an unbound group's segment that
	// the schema below a bound group places at a key leaf (noteDynKeys's
	// below), not from a bound group's own path: a key of another list
	// (list set: a bound path's, or a literal beside a twin) takes it
	// over, and such a segment saving into a map a key of another list
	// named keeps that name, the bound node above reading it by its own
	// key (otherList), whichever saves first (#827).
	placed bool
	// savers holds, by key, the first group whose literal segment made
	// it (noteLitKey): a finding about that entry names it (#776 review).
	savers map[string]*compiler.CompiledGroup
}

// dynEntry is the key leaf (name) and the variable (varName) whose value
// keys an entry of a map a dynamic segment made, and the record whose
// save made the entry.
type dynEntry struct {
	name, varName string
	rec           *smRecord
	// alias holds the key leaves of the levels above, for a list with
	// several keys whose consecutive segments made the levels (#757): each
	// key leaf (or variable, where no leaf is known) with the variable and
	// the record that captured it, so a finding about it is at that line.
	alias map[string]dynKeyVar
}

// dynKeyVar is a variable that keyed a level of a map, and the record
// that captured it.
type dynKeyVar struct {
	varName string
	rec     *smRecord
}

// keyVar is the variable and record that captured field, a key of the
// entry d notes, under another name, or ok false.
func (d *dynEntry) keyVar(field string) (dynKeyVar, bool) {
	if field == d.name && d.varName != field {
		return dynKeyVar{d.varName, d.rec}, true
	}
	a, ok := d.alias[field]
	if ok && a.varName == field {
		return dynKeyVar{}, false
	}
	return a, ok
}

// pathVarsChecked is the variables of the path segs that YANG validates
// with the records of group, bound to yangPath (see
// yang.Validator.PathVarChecked), and those the path places at a list's
// key (yang.Validator.PathVarPlan, noted in yangPathKeys).
func (r *Runtime) pathVarsChecked(group *compiler.CompiledGroup, segs []string, yangPath string) []string {
	pk, lits := r.yangValidator.PathPlan(yangPath, segs)
	if pk != nil {
		if r.yangPathKeys == nil {
			r.yangPathKeys = make(map[*compiler.CompiledGroup]yang.PathKeys)
		}
		r.yangPathKeys[group] = pk
	}
	if r.yangPathLits == nil {
		r.yangPathLits = make(map[*compiler.CompiledGroup][]yang.PathLit)
	}
	r.yangPathLits[group] = r.normalizeLits(segs, lits)
	if leaf, ok := r.yangValidator.OwnStarKey(yangPath, segs); ok {
		if r.yangStarKey == nil {
			r.yangStarKey = map[*compiler.CompiledGroup]string{}
		}
		r.yangStarKey[group] = leaf
		if lit, ok := r.yangValidator.OwnStarLit(yangPath, segs); ok {
			if r.yangStarLit == nil {
				r.yangStarLit = map[*compiler.CompiledGroup]yang.PathLit{}
			}
			r.yangStarLit[group] = r.normalizeLits(segs, []yang.PathLit{lit})[0]
		}
	}
	var out []string
	for _, seg := range segs {
		if !strings.Contains(seg, "{{") {
			continue
		}
		for _, sub := range dynPathVarRe.FindAllStringSubmatch(seg, -1) {
			if slices.Contains(out, sub[1]) {
				continue
			}
			if _, mapped := pk[sub[1]]; mapped || r.yangValidator.PathVarChecked(yangPath, sub[1]) {
				out = append(out, sub[1])
			}
		}
	}
	return out
}

// pathVarValues is the value of each variable of a segment of segs that
// is one variable alone, as formPath will resolve it for record m (from
// m, the dynamic-path cache, or vars), or nil when there is none.
func (r *Runtime) pathVarValues(segs []string, m, vars map[string]interface{}) map[string]interface{} {
	var out map[string]interface{}
	for _, seg := range segs {
		sub := wholeVarSegRe.FindStringSubmatch(seg)
		if sub == nil {
			continue
		}
		name := sub[1]
		var v interface{}
		var ok bool
		if v, ok = m[name]; !ok {
			if v, ok = r.pathResolver.dynPathCache[name]; !ok {
				v, ok = vars[name]
			}
		}
		if ok {
			if out == nil {
				out = make(map[string]interface{})
			}
			out[name] = v
		}
	}
	return out
}

// noteDynKeys notes the maps in root that the segments of segs which are
// one variable alone made keys in, once a record was saved at parts (its
// formed path); vals is pathVarValues before the path was formed. A
// segment with "*" makes a list at its key, not an entry, and is left
// out; so is the first segment, whose map is the results.
//
// smr is the saved record's smRecord (nil when source maps are off): the
// entry each segment made at its key is noted with it, the first time,
// so a finding about the entry's key is located where that record
// captured it (locateIn).
//
// bound is the bound groups whose path segs begins with, deepest first
// (the saving group, when bound, and the bound groups above it): a
// segment is the key leaf the deepest one covering it places it at
// (PathVarPlan), whatever the variable's name, so a map is noted under
// that leaf even when an unbound group below saved the record (#732). A
// map the last segment of such a group's path made at the list it binds
// is checked as that list's entries (yangOwnDyn, checkOwnDyn).
//
// lits is the key leaf each literal segment of segs fills (litKeysOf,
// litKeysOfTree): the map such a segment made a key in is noted under
// that leaf too, the segment's key its value, so a bound parent reads it
// as the list's entries as it does a dynamic one's (#740). Its entry is
// not noted for locating: a literal segment is template text, which no
// line captured.
//
// below is the key leaf each segment of an unbound group's path below
// every bound path fills, where the schema below a bound group places it
// (dynKeysBelow): a variable with a formatter there is noted under that
// leaf too, its text the key (yang.OpaqueKey), never a value of the leaf,
// so the bound node above reads the map as the list's entries (#873).
func (r *Runtime) noteDynKeys(group *compiler.CompiledGroup, root map[string]interface{}, segs []string, parts []pathPart, vals map[string]interface{}, smr *smRecord, bound []boundPath, lits, below map[int]string) {
	if (len(vals) == 0 && len(lits) == 0 && len(below) == 0) || len(segs) != len(parts) {
		return
	}
	prevDyn := false // the segment before was a noted dynamic key
	for i := 1; i < len(segs); i++ {
		wasDyn := prevDyn
		prevDyn = false
		if key, ok := lits[i]; ok {
			b := ownerOf(bound, i)
			// A bound group's own key followed by one '*' ("ent.e1*",
			// "ent.{{ name }}*") names the map as a bound path does: an
			// unbound group's dynamic key there is an entry of the same
			// list (#748), not another map (#794).
			star := b != nil && i == b.n-1 && r.yangStarKey[b.g] != ""
			var list uintptr
			switch {
			case star:
				// The key leaf of the list b binds: another list's check
				// reads the map by its own key (#808, #827).
				list = r.yangValidator.SchemaNodeID(b.g.Attributes["yang"])
			case b != nil && b.g == group && r.ownLitAt(group, i):
				// A bound group's own literal key of the list it binds,
				// above its last segment ("pair.two.1.{{ w }}" bound to
				// twin2/two): that list's, as its dynamic key is, so
				// another list's check reads the map by its own key
				// (otherList, #871).
				list = r.yangValidator.SchemaNodeID(b.g.Attributes["yang"])
			case b == nil:
				// An unbound group's key beside a group bound to a list
				// (unboundLitKeys): that list's, so a bound node above
				// reads the map by its own key (#827).
				list = r.yangLitLists[litListKey(group, segs)][i]
			}
			// An unbound group's key no group bound to a list is beside:
			// the schema below a bound group places it (unboundLitKeys),
			// as dynKeyMap.placed notes.
			placed := b == nil && list == 0
			holder := r.noteLitKey(group, root, parts, i, key, star, list, placed)
			if sub := wholeVarSegRe.FindStringSubmatch(segs[i]); sub != nil && sub[2] == "*" {
				// A variable key followed by one '*' placed as a key
				// leaf (StarKeyBelow): its records' key is where the
				// variable was captured (#808 review).
				r.noteStarRecordKey(root, parts, i, sub[1], key, smr)
			}
			if seg := strings.TrimRight(segs[i], "*"); holder != nil && yang.OneVarSeg(seg) && !wholeVarSegRe.MatchString(seg) {
				// A variable with a formatter, written as it is (#803).
				if d := r.yangDynKeys.at(holder); d != nil {
					d.vals[parts[i].key] = yang.OpaqueKey(parts[i].key)
				}
			}
			// A bound group's own map at the list it binds, made by its
			// last segment, is checked as the list's entries, as for a
			// dynamic segment: their count and repeated keys (#740
			// review).
			if holder != nil && b != nil && i == b.n-1 {
				r.noteOwnMap(*b, root, holder, parts, i)
			}
			continue
		}
		sub := wholeVarSegRe.FindStringSubmatch(segs[i])
		var opaque interface{}
		if _, placed := below[i]; sub == nil && placed && ownerOf(bound, i) == nil && opaqueSeg(segs[i]) && !r.groupInMap(group, segs, i) {
			// An unbound group's variable with a formatter, below every
			// bound path, at a key the schema below a bound group
			// places (top.two.{{ a | upper }}.x under a bound top): a
			// key of the list's map all the same, its text, never a
			// value (#803, #873). Not where another group saves through
			// the same map (a group bound to the list there, or a holder
			// such as ….x.cfg): an entry there may be a holder and a
			// record together, which the node above can't tell from an
			// array, so it is left as before (#873 review).
			name, _, _ := strings.Cut(strings.TrimSpace(segs[i][2:len(segs[i])-2]), "|")
			sub = []string{segs[i], strings.TrimSpace(name), ""}
			opaque = yang.OpaqueKey(parts[i].key)
		}
		if b := ownerOf(bound, i); sub == nil && b != nil && b.g == group && opaqueSeg(segs[i]) && !r.groupInMap(group, segs, i) {
			// A bound group's own key of the list it binds, a variable
			// with a formatter, above its last segment
			// (top.two.{{ a | upper }}.x bound to top/two): the map's
			// key all the same, its text, never a value, as a variable
			// alone's is, so a bound node above reads the map as the
			// list's entries (#873). Only where no other group saves
			// through the same map (a holder such as ….x.cfg): there an
			// entry may be a holder and a record together, which the
			// node above can't tell from an array, so it is left as
			// before (#873 review).
			if leaf := r.ownKeyLeafAt(*b, i); leaf != "" {
				sub = []string{segs[i], leaf, ""}
				opaque = yang.OpaqueKey(parts[i].key)
			}
		}
		if sub == nil {
			continue
		}
		v, ok := vals[sub[1]]
		if opaque != nil {
			v, ok = opaque, true
		}
		if !ok {
			continue
		}
		holder := lastMapAt(root, parts[:i])
		if holder == nil {
			continue
		}
		_, placed := below[i]
		if sub[2] == "*" && i < len(segs)-1 && ((placed && ownerOf(bound, i) == nil) || r.ownStarMid(bound, sub[1], i)) {
			// A key followed by one '*' with segments after it, which
			// the schema below a bound group places at a list's key leaf
			// (KeySegsBelow): the map's key, read as the key without
			// '*' is, each entry a list of records (#808 review round
			// 4). Its records hold what the segments after it name.
			sub[2] = ""
		}
		if sub[2] == "*" {
			// A key followed by one '*' makes a list at it, no map's
			// key; but an unbound group's last one in a map a bound path
			// names is an entry of that list all the same, as its key
			// without the '*' is (#748), each a list of records (#803).
			d := r.yangDynKeys.at(holder)
			if i != len(segs)-1 || (d != nil && (!d.bound || d.name == "")) || ownerOf(bound, i) != nil {
				continue
			}
			if _, ok := holder[parts[i].key]; !ok {
				continue
			}
			if d == nil {
				// Saved before a bound path named the map: that path
				// names it when it saves (as for the key without '*').
				d = &dynKeyMap{name: sub[1], vals: map[string]interface{}{}}
				r.yangDynKeys.set(holder, d)
			}
			if _, seen := d.vals[parts[i].key]; !seen {
				d.vals[parts[i].key] = v
			}
			r.noteSaver(d, parts[i].key, group)
			continue
		}
		if _, ok := holder[parts[i].key]; !ok {
			continue
		}
		// The map's entries are keyed by the key leaf the bound group's
		// path places the segment at, whatever the variable's name
		// (PathVarPlan), else by the variable (#732).
		key := sub[1]
		var owner *boundPath
		for b := range bound {
			if bound[b].n > i {
				owner = &bound[b]
				break
			}
		}
		var list uintptr
		if owner != nil {
			if k := r.yangPathKeys[owner.g].KeyAt(sub[1], i); k != "" {
				key = k
				list = r.yangPathKeys[owner.g].ListAt(sub[1], i)
			} else {
				// No key leaf placed: named by the variable, for the
				// node the bound group binds, not for a list another
				// group's schema has there (#808).
				list = r.yangValidator.SchemaNodeID(owner.g.Attributes["yang"])
			}
		}
		// Below every bound group's path, the segment is the key leaf
		// the schema under the deepest one places it at, whatever the
		// variable's name (dynKeysBelow, #757, #766).
		byPath := owner != nil
		if k, ok := below[i]; ok && owner == nil {
			key, byPath = k, true
		}
		placedKey := owner == nil && byPath
		d := r.yangDynKeys.at(holder)
		switch {
		case d == nil:
			d = &dynKeyMap{name: key, vals: map[string]interface{}{}, bound: byPath, list: list, placed: placedKey}
			r.yangDynKeys.set(holder, d)
		case d.name == key:
			d.bound = d.bound || byPath
			if byPath {
				// An unbound key no schema places, of the same name,
				// leaves the map placed as it was (#871).
				d.placed = d.placed && placedKey
			}
			if d.list == 0 {
				d.list = list
			}
		case !byPath && d.bound:
			// An unbound group's key in a bound group's map: an entry of
			// the same list, keyed by the bound path's key leaf (#748).
		case placedKey && !d.placed && d.list != 0 && d.name != "":
			// An unbound group's key the schema places, in a map a key of
			// another list named (a bound path's, or a literal beside a
			// twin: #827): an entry of both, the bound node above reading
			// it by its own key (otherList).
		case byPath && (!d.bound || (d.placed && !placedKey && list != 0)) && d.name != "":
			// A bound path names the map an unbound one made first, or
			// names it for another list where an unbound key the schema
			// places named it first (#827).
			d.name, d.bound, d.list, d.placed = key, true, list, false
		case owner != nil && d.bound && !d.placed && d.list != 0 && list != 0 && d.list != list:
			// Two bound paths naming the map for two other lists (#827):
			// it keeps the first's name, so a bound node above reads it by
			// its own key (otherList), as for one.
		default:
			d.name = ""
		}
		if _, seen := d.vals[parts[i].key]; !seen {
			d.vals[parts[i].key] = v
		}
		if !byPath || placedKey {
			// An unbound group's key beside a bound path's (#748): its
			// saver, named in a finding about its entry (#803).
			r.noteSaver(d, parts[i].key, group)
		}
		if owner != nil && i == owner.n-1 {
			r.noteOwnMap(*owner, root, holder, parts, i)
		}
		prevDyn = true
		if smr != nil {
			if entry := lastMapAt(root, parts[:i+1]); entry != nil && r.yangDynEntry.at(entry) == nil {
				de := &dynEntry{name: key, varName: sub[1], rec: smr}
				if wasDyn {
					// The level above, made by the segment before: its
					// keys are this entry's too (a list with several
					// keys).
					if up := r.yangDynEntry.at(holder); up != nil {
						de.alias = make(map[string]dynKeyVar, len(up.alias)+1)
						for k, a := range up.alias {
							de.alias[k] = a
						}
						de.alias[up.name] = dynKeyVar{up.varName, up.rec}
					}
				}
				r.yangDynEntry.set(entry, de)
			}
		}
	}
}

// ownLitAt reports whether segment i of group's path is a literal key of
// the list group binds (yang.PathLit.Own).
func (r *Runtime) ownLitAt(group *compiler.CompiledGroup, i int) bool {
	for _, l := range r.yangPathLits[group] {
		if l.Seg == i {
			return l.Own
		}
	}
	return false
}

// ownStarMid reports whether segment i, variable name followed by one
// '*' with segments after it, is a key the path of the bound group whose
// path covers it places at a key leaf of the list it binds
// (PathVarPlan): "pair.two.{{ a }}*.{{ c }}" bound to pair/two. The map
// it makes a key in is that list's entries keyed by it, each a list of
// records, as for an unbound group's key the schema places (#827).
func (r *Runtime) ownStarMid(bound []boundPath, name string, i int) bool {
	for _, b := range bound {
		if b.n > i {
			return r.yangPathKeys[b.g].KeyAt(name, i) != ""
		}
	}
	return false
}

// noteStarRecordKey notes the record a variable key segment i followed
// by one '*' (variable varName, placed at the key leaf name) just saved at
// the end of the list it makes, so a check of the record as the entry it
// is (#808) finds the key at the line that captured it.
func (r *Runtime) noteStarRecordKey(root map[string]interface{}, parts []pathPart, i int, varName, name string, smr *smRecord) {
	if smr == nil {
		return
	}
	if rec := lastMapAt(root, parts[:i+1]); rec != nil && r.yangDynEntry.at(rec) == nil {
		r.yangDynEntry.set(rec, &dynEntry{name: name, varName: varName, rec: smr})
	}
}

// noteLitKey notes the map in root that the literal segment i of a path
// (formed as parts) made a key in, as keyed by the key leaf key, the
// segment's key its value (yang.LitKey), and returns it (nil when the
// output holds no such key there; noteDynKeys). bound is set for a key
// that names the map as a bound path's dynamic key does (noteDynKeys's
// byPath), list the identity of the list whose key leaf key is, when
// known (dynKeyMap.list), and placed for an unbound group's key the
// schema below a bound group places, beside no group bound to a list
// (dynKeyMap.placed).
func (r *Runtime) noteLitKey(group *compiler.CompiledGroup, root map[string]interface{}, parts []pathPart, i int, key string, bound bool, list uintptr, placed bool) map[string]interface{} {
	holder := lastMapAt(root, parts[:i])
	if holder == nil {
		return nil
	}
	if _, ok := holder[parts[i].key]; !ok {
		return nil
	}
	d := r.yangDynKeys.at(holder)
	switch {
	case d == nil:
		d = &dynKeyMap{name: key, vals: map[string]interface{}{}, bound: bound, list: list, placed: placed}
		r.yangDynKeys.set(holder, d)
	case d.name == key:
		d.bound = d.bound || bound
		d.placed = d.placed && placed
		if d.list == 0 {
			d.list = list
		}
	case bound && !d.bound && d.name != "":
		// The bound path names the map an unbound one made first.
		d.name, d.bound, d.list, d.placed = key, true, list, placed
	case list != 0 && d.placed && d.list == 0 && d.name != "":
		// A key of a list (a twin's own key followed by one '*', or a
		// literal key beside a twin: unboundLitKeys), in a map an
		// unbound key the schema places named first (#827 review 3): the
		// map takes the list's name, so that list's check reads it by
		// its own key and the bound node above by its own (otherList),
		// as when the list's key saves first.
		d.name, d.list, d.placed = key, list, false
	case placed && d.list != 0 && d.name != "":
		// An unbound key the schema places ("{{ n }}*" at a key leaf),
		// in a map a key of a list named first (#827 review 3): the map
		// keeps that name, the bound node above reading it by its own
		// key (otherList), as noteDynKeys does for "{{ n }}".
	case !bound && list != 0 && d.list != 0 && d.list != list && !d.placed && d.name != "":
		// A literal key beside a twin (unboundLitKeys) in a map a key of
		// another list named first (#871): the map keeps that name, each
		// other list's check reading it by its own key (otherList), as
		// for two bound paths (noteDynKeys).
	default:
		d.name = ""
	}
	if _, seen := d.vals[parts[i].key]; !seen {
		d.vals[parts[i].key] = yang.LitKey(parts[i].key)
	}
	r.noteSaver(d, parts[i].key, group)
	return holder
}

// noteSaver notes group as the first to save at key in the map d notes
// (entrySaver).
func (r *Runtime) noteSaver(d *dynKeyMap, key string, group *compiler.CompiledGroup) {
	if d.savers == nil {
		d.savers = map[string]*compiler.CompiledGroup{}
	}
	if _, seen := d.savers[key]; !seen {
		d.savers[key] = group
	}
}

// entrySaver is the group whose literal segment made the entry key keys
// in m, a map of a list's entries (dynKeyMap.savers), or nil. For a list
// with several keys, key is the entry's keys joined with "." ("1.x", as
// the own-map check labels it): the group whose segment made the last
// level's key (#777).
func (r *Runtime) entrySaver(m map[string]interface{}, key string) *compiler.CompiledGroup {
	d := r.yangDynKeys.at(m)
	if d == nil {
		return nil
	}
	if g := d.savers[key]; g != nil || !strings.Contains(key, ".") {
		return g
	}
	parts := strings.Split(key, ".")
	for _, p := range parts[:len(parts)-1] {
		next, ok := m[p].(map[string]interface{})
		if !ok {
			return nil
		}
		if m, d = next, r.yangDynKeys.at(next); d == nil {
			return nil
		}
	}
	return d.savers[parts[len(parts)-1]]
}

// ownerOf is the deepest of bound (deepest first) whose path covers the
// segment i, or nil.
func ownerOf(bound []boundPath, i int) *boundPath {
	for b := range bound {
		if bound[b].n > i {
			return &bound[b]
		}
	}
	return nil
}

// normalizeLits is lits, the literal key segments of the path segs, with
// each value the key formPath makes of it (an int key normalized).
func (r *Runtime) normalizeLits(segs []string, lits []yang.PathLit) []yang.PathLit {
	if r.intKeys == nil {
		return lits
	}
	out := make([]yang.PathLit, len(lits))
	for i, l := range lits {
		if l.Seg == 0 || strings.TrimRight(segs[l.Seg-1], "*") != "_" {
			l.Value = r.intKeys.normalize(l.Value)
		}
		out[i] = l
	}
	return out
}

// recordLits is the literal segments of group's path its records are
// checked with (RecordOptions.PathLits): yangPathLits, and its last
// segment when it is the literal key of the list it binds followed by one
// '*' (yangStarLit, "ent.e1*"): each record saved there is the entry that
// key keys in the output, so it lacks no key leaf (#785).
func (r *Runtime) recordLits(group *compiler.CompiledGroup) []yang.PathLit {
	lits := r.yangPathLits[group]
	star, ok := r.yangStarLit[group]
	if !ok {
		return lits
	}
	return append(slices.Clip(lits), star)
}

// withStarKey is lits, the key leaf of each literal key segment of
// group's path segs, with its last segment's when it is the key of the
// list the group binds followed by one '*' (yangStarKey): the map that
// segment makes keys in is that list's entries, each a list of records,
// read and counted as such (noteDynKeys, #752).
func (r *Runtime) withStarKey(group *compiler.CompiledGroup, segs []string, lits map[int]string) map[int]string {
	leaf, ok := r.yangStarKey[group]
	if !ok || len(segs) == 0 {
		return lits
	}
	out := make(map[int]string, len(lits)+1)
	for k, v := range lits {
		out[k] = v
	}
	out[len(segs)-1] = leaf
	// A key segment before the last that is a variable with a formatter
	// ("two.{{ a | upper }}.x*"): TTP writes it as it is, a key of the
	// map all the same (#803).
	if keys := r.yangValidator.ListKeys(group.Attributes["yang"]); len(keys) > 1 && len(segs) >= len(keys) {
		for j, k := range keys[:len(keys)-1] {
			i := len(segs) - len(keys) + j
			if s := segs[i]; yang.OneVarSeg(s) && !wholeVarSegRe.MatchString(s) {
				out[i] = k
			}
		}
	}
	return out
}

// unboundLitKeys is, for the path segs of the unbound group cg that no
// bound group covers in its tree, the key leaf each of its literal key
// segments fills, by segment, as a bound group of the same template
// places it, or nil (#776 review, #777):
//
//   - beside a group bound to a list whose path is segs' above the list's
//     key segments (a literal key of a list above its node may be another
//     entry's, #803) and ends in the list's name and one segment per key
//     (system.mport.{{ id }}, nested or not): segs' key segments, each
//     literal, the last with at most one '*' (system.mport.9*,
//     pair.two.1.x*), key that list's entries in the same map;
//   - below a group whose static path segs begins with (a bound system):
//     its key segments matched down from that group's node, as an
//     unbound child's are (litKeysOfTree).
//
// The map such a segment makes a key in is then the list's entries,
// read and counted as such (noteDynKeys). Where two bound groups place a
// segment at different keys, which is meant can't be known, and nothing
// is placed; but a place through another entry of a bound group's list
// yields to one matched down from a bound path above (ownPlaces, #827).
//
// A segment placed beside a group bound to a list (the last case) is an
// entry of that list, noted in yangLitLists (#827). Where that list is
// another than the one a bound group above places the segment in (a twin
// list: system.mport.{{ k }} bound to twin/mport, below a bound system),
// the segment is placed beside it: the map is the twin's, and the bound
// node above reads it by its own key (otherList), as it does the twin's
// own entries.
func (r *Runtime) unboundLitKeys(cg *compiler.CompiledGroup, segs []string) map[int]string {
	out, lists := r.unboundLitPlaces(cg, segs)
	if len(lists) > 0 {
		if r.yangLitLists == nil {
			r.yangLitLists = map[string]map[int]uintptr{}
		}
		r.yangLitLists[litListKey(cg, segs)] = lists
	}
	return out
}

// litListKey is the yangLitLists key of cg's path segs.
func litListKey(cg *compiler.CompiledGroup, segs []string) string {
	return fmt.Sprintf("%p\x00%s", cg, strings.Join(segs, "\x00"))
}

// unboundLitPlaces is unboundLitKeys, with the list each segment placed
// beside a bound list path is an entry of, by segment.
func (r *Runtime) unboundLitPlaces(cg *compiler.CompiledGroup, segs []string) (map[int]string, map[int]uintptr) {
	if merged, back, ok := nullMerged(segs); ok {
		// A '_' segment merges: the keys are placed in the path the
		// output has (#808).
		out, lists := r.unboundLitPlaces(cg, merged)
		var rl map[int]uintptr
		if lists != nil {
			rl = make(map[int]uintptr, len(lists))
			for i, l := range lists {
				if i >= 0 && i < len(back) {
					rl[back[i]] = l
				}
			}
		}
		return remapSegs(out, back), rl
	}
	n := len(segs)
	if r.yangValidator == nil || r.compiled == nil || n < 2 {
		return nil, nil
	}
	tmpl := r.groupTemplates()[cg]
	ends := r.endsInTemplate(tmpl, segs)
	type place struct {
		leaf string
		list uintptr // beside a group bound to this list, else 0
		sib  bool    // through another entry of a bound group's list
	}
	places := map[int][]place{}
	sib := false
	add := func(seg int, leaf string) {
		places[seg] = append(places[seg], place{leaf: leaf, sib: sib})
	}
	addBeside := func(seg int, leaf string, list uintptr) {
		places[seg] = append(places[seg], place{leaf: leaf, list: list})
	}
	for _, b := range r.boundFullPaths() {
		if b.template != tmpl {
			continue
		}
		bs := mergedPlace(b.path)
		if len(bs) < n && staticPrefix(bs, segs) {
			for _, l := range r.yangValidator.PathLitsBelow(b.yang, segs, len(bs), ends) {
				add(l.Seg, l.Leaf.Name)
			}
			if leaf, ok := r.yangValidator.StarKeyBelow(b.yang, segs, len(bs), ends); ok {
				for _, l := range r.yangValidator.StarLitsBelow(b.yang, segs, len(bs), ends) {
					add(l.Seg, l.Leaf.Name)
				}
				add(n-1, leaf)
			}
			continue
		}
		if len(bs) < n && siblingEntryPrefix(bs, segs, yangNodeName(b.yang), len(r.yangValidator.ListKeys(b.yang)), r.yangValidator.AboveKeySegs(b.yang, plainVarSegs(bs))) {
			// Through another entry of the list b binds, keyed literally
			// (top.ent.e2.sub.s0 beside top.ent.e1 or top.ent.{{ name }}):
			// what is below the entry is matched down from the list's
			// node, as below b's own (#812).
			sib = true
			keys := r.yangValidator.ListKeys(b.yang)
			for j, k := range keys {
				if i := len(bs) - len(keys) + j; !strings.Contains(segs[i], "{{") {
					add(i, k)
				}
			}
			for _, l := range r.yangValidator.PathLitsBelow(b.yang, segs, len(bs), ends) {
				add(l.Seg, l.Leaf.Name)
			}
			if leaf, ok := r.yangValidator.StarKeyBelow(b.yang, segs, len(bs), ends); ok {
				for _, l := range r.yangValidator.StarLitsBelow(b.yang, segs, len(bs), ends) {
					add(l.Seg, l.Leaf.Name)
				}
				add(n-1, leaf)
			}
			sib = false
			continue
		}
		if len(bs) != n {
			continue
		}
		keys := r.yangValidator.ListKeys(b.yang)
		nk := len(keys)
		if nk == 0 || n < nk+1 || strings.TrimRight(bs[n-1-nk], "*") != yangNodeName(b.yang) {
			continue
		}
		// A literal key of a list above b's node may be another entry's
		// key: the map is that list's in the sibling entry (#803).
		var above map[int]bool
		for _, a := range r.yangValidator.AboveKeySegs(b.yang, bs) {
			if above == nil {
				above = map[int]bool{}
			}
			above[a.Seg] = litKeySegs(bs[a.Seg : a.Seg+1])
		}
		same := true
		for i := 0; i < n-nk; i++ {
			if strings.TrimRight(bs[i], "*") != strings.TrimRight(segs[i], "*") && (!above[i] || segs[i] != strings.TrimRight(segs[i], "*") || !litKeySegs(segs[i:i+1])) {
				same = false
				break
			}
		}
		if !same || !litKeySegs(segs[n-nk:]) {
			continue
		}
		list := r.yangValidator.SchemaNodeID(b.yang)
		for j, k := range keys {
			addBeside(n-nk+j, k, list)
		}
	}
	var out map[int]string
	var lists map[int]uintptr
	for seg, ps := range places {
		ps = ownPlaces(ps, func(p place) bool { return p.sib })
		leaf, list, ok := ps[0].leaf, ps[0].list, true
		var beside *place
		for i := range ps {
			p := &ps[i]
			if p.list == 0 {
				continue
			}
			if beside == nil {
				// Beside the first group bound to a list that places it,
				// in the template's order: the map is that list's, each
				// other list's check reading it by its own key
				// (otherList, #871).
				beside = p
			}
		}
		for _, p := range ps[1:] {
			if p.leaf != leaf {
				// Placed at different keys: beside a twin list's path,
				// it is that list's entry; else which is meant can't be
				// known.
				if beside == nil {
					ok = false
					break
				}
				leaf, list = beside.leaf, beside.list
			}
		}
		if !ok {
			return nil, nil
		}
		if beside != nil && beside.leaf == leaf {
			list = beside.list
		}
		if out == nil {
			out = map[int]string{}
		}
		out[seg] = leaf
		if list != 0 {
			if lists == nil {
				lists = map[int]uintptr{}
			}
			lists[seg] = list
		}
	}
	return out, lists
}

// siblingEntryPrefix reports whether segs, longer than bs, the path of a
// group bound to the list name (with nk keys) that ends in the list's
// name and one segment per key, goes through another entry of that list
// or of a list above it (above, bs's key segments there): each of its
// segments is bs's, static, except that at a key segment (above, or the
// list's own) it is a literal key (LitKeySeg, no '*'), and at one of
// those it differs from bs's, or is bs's own formatted segment (#812).
func siblingEntryPrefix(bs, segs []string, name string, nk int, above []yang.AboveKey) bool {
	nb := len(bs)
	if nk == 0 || nb < nk+1 || len(segs) <= nb || strings.TrimRight(bs[nb-1-nk], "*") != name {
		return false
	}
	key := map[int]bool{}
	for _, a := range above {
		key[a.Seg] = true
	}
	for i := nb - nk; i < nb; i++ {
		key[i] = true
	}
	same, opaque := true, false
	for i := 0; i < nb; i++ {
		if key[i] {
			if segs[i] == strings.TrimRight(bs[i], "*") && opaqueSeg(segs[i]) {
				// bs's own formatted segment, its text: the same key
				// (#812 review 2).
				opaque = true
				continue
			}
			if !keySegLike(segs[i]) {
				return false
			}
			same = same && segs[i] == bs[i]
			continue
		}
		if s := bs[i]; s != segs[i] || s == "" || s == "_" || strings.ContainsAny(s, "*") || strings.Contains(s, "{{") {
			return false
		}
	}
	return !same || opaque
}

// keySegLike reports whether seg keys a list's entry as one segment:
// a literal key with no '*' (LitKeySeg), or one variable alone.
func keySegLike(seg string) bool {
	if lit, ok := yang.LitKeySeg(seg); ok && lit == seg {
		return true
	}
	sub := wholeVarSegRe.FindStringSubmatch(seg)
	return sub != nil && sub[2] == ""
}

// endsInTemplate reports, for segs, whether a group of the template tmpl (by index)
// has a path that ends at segment i: it saves its record there, an entry
// of the list named there (endsInChain).
func (r *Runtime) endsInTemplate(tmpl int, segs []string) func(i int) bool {
	return func(i int) bool {
		for _, p := range r.yangAllFull {
			if p.template != tmpl || len(p.path) != i+1 {
				continue
			}
			same := true
			for j, s := range p.path {
				if strings.TrimRight(s, "*") != strings.TrimRight(segs[j], "*") {
					same = false
					break
				}
			}
			if same {
				return true
			}
		}
		return false
	}
}

// unboundDynKeys is, for an unbound group's path segs that no bound group
// covers in its own tree (a top group, or a child of one), the key leaf
// each dynamic segment fills, placed as unboundLitKeys places literal
// ones below a bound group whose plain path lies above (a bound system
// under which a top system.mport.1* holds sub.{{ x }}), matched down from
// its node (yang.Validator.KeySegsBelow), a merging '_' left out (#808
// review round 4). Where two bound groups would place a segment at
// different keys, nothing is placed; but a place through another entry
// of a bound group's list yields to one matched down from a bound path
// above (ownPlaces, #827).
func (r *Runtime) unboundDynKeys(cg *compiler.CompiledGroup, segs []string) map[int]string {
	if r.yangValidator == nil || r.compiled == nil || len(segs) < 2 {
		return nil
	}
	tmpl := r.groupTemplates()[cg]
	path, _, _, back := mergedBelow(segs, 0, nil)
	ends := r.endsInTemplate(tmpl, path)
	all := map[int][]dynPlace{}
	for _, b := range r.boundFullPaths() {
		if b.template != tmpl {
			continue
		}
		b.path = mergedPlace(b.path)
		type placed struct {
			seg  int
			leaf string
			sib  bool // through another entry of the list b binds
		}
		var keys []placed
		below := func() {
			for _, k := range r.yangValidator.KeySegsBelow(b.yang, path, len(b.path), ends) {
				if !k.Lit {
					keys = append(keys, placed{seg: k.Seg, leaf: k.Leaf.Name})
				}
			}
		}
		switch {
		case len(b.path) < len(path) && staticPrefix(b.path, path):
			below()
		case len(b.path) < len(path) && siblingEntryPrefix(b.path, path, yangNodeName(b.yang), len(r.yangValidator.ListKeys(b.yang)), r.yangValidator.AboveKeySegs(b.yang, plainVarSegs(b.path))):
			// Through another entry of the list b binds (#812), as
			// unboundLitKeys reads it: the entry's own key segments
			// that are variables too.
			lk := r.yangValidator.ListKeys(b.yang)
			for j, k := range lk {
				if i := len(b.path) - len(lk) + j; wholeVarSegRe.MatchString(path[i]) {
					keys = append(keys, placed{seg: i, leaf: k})
				}
			}
			below()
			for j := range keys {
				keys[j].sib = true
			}
		case len(b.path) < len(path) && sameVarPrefix(b.path, path) && len(r.yangValidator.ListKeys(b.yang)) == 0 && len(r.yangValidator.AboveKeySegs(b.yang, b.path)) == 0:
			// Below a bound path with a variable segment that keys no
			// list (top.{{ c }} bound to a container), the same variable
			// there (#827): wherever its value puts the record, a bound
			// record there is the node the segments below are matched
			// down from.
			below()
		default:
			continue
		}
		for _, k := range keys {
			seg := back[k.seg]
			all[seg] = append(all[seg], dynPlace{k.leaf, k.sib})
		}
	}
	var out map[int]string
	for seg, ps := range all {
		ps = ownPlaces(ps, func(p dynPlace) bool { return p.sib })
		for _, p := range ps[1:] {
			if p.leaf != ps[0].leaf {
				return nil
			}
		}
		if out == nil {
			out = map[int]string{}
		}
		out[seg] = ps[0].leaf
	}
	return out
}

// dynPlace is a key leaf unboundDynKeys places a segment at, sib set when
// it is placed through another entry of a bound group's list.
type dynPlace struct {
	leaf string
	sib  bool
}

// ownPlaces is ps, the places a segment is placed at, without those
// through another entry of a bound group's list (sib) when there are
// others (#827 review 3): a bound path above the segment places it in its
// own schema, where the bound node above reads the map, while through
// an entry of another list at the same path (a twin's: system.mport.1.sub
// beside system.mport.{{ k }} bound to twin/mport) its key leaf is the
// twin's, which reads the map by its own key (otherList) once it saves
// there. Before, the two places were a conflict and placed nothing.
func ownPlaces[P any](ps []P, sib func(P) bool) []P {
	var own []P
	for _, p := range ps {
		if !sib(p) {
			own = append(own, p)
		}
	}
	if len(own) == 0 {
		return ps
	}
	return own
}

// nullMerged is segs as the output's keys follow them (walkKeys): a '_'
// segment that isn't the first of two '_' left out (it merges its record
// into the dict above), the segment after it kept, whatever it is, and a
// last '_' left out. back is, by index of merged, the index in segs. ok
// is false when no '_' is left out.
func nullMerged(segs []string) (merged []string, back []int, ok bool) {
	for i := 0; i < len(segs); i++ {
		if segs[i] == "_" {
			ok = true
			if i == len(segs)-1 {
				break
			}
			i++
		}
		merged = append(merged, segs[i])
		back = append(back, i)
	}
	return merged, back, ok
}

// mergedBelow is path, matched down from its segment from with ends
// (yang.Validator.KeySegsBelow), as nullMerged reads it: the merged path,
// from and ends in its indices, and back, by its index, the index in
// path. Unchanged, back the identity, when no '_' is left out.
func mergedBelow(path []string, from int, ends func(i int) bool) ([]string, int, func(i int) bool, []int) {
	merged, back, ok := nullMerged(path)
	if !ok {
		back = make([]int, len(path))
		for i := range back {
			back[i] = i
		}
		return path, from, ends, back
	}
	mfrom := 0
	for mfrom < len(back) && back[mfrom] < from {
		mfrom++
	}
	mends := func(i int) bool { return ends != nil && i < len(back) && ends(back[i]) }
	return merged, mfrom, mends, back
}

// remapSegs is m, keyed by index of a nullMerged path, keyed by index of
// the path it came from (back).
func remapSegs(m map[int]string, back []int) map[int]string {
	if m == nil {
		return nil
	}
	out := make(map[int]string, len(m))
	for i, k := range m {
		if i >= 0 && i < len(back) {
			out[back[i]] = k
		}
	}
	return out
}

// litKeySegs reports whether segs, the key segments of a path, are each
// a literal key, the last followed by at most one '*' and the others by
// none.
func litKeySegs(segs []string) bool {
	for i, s := range segs {
		key := strings.TrimSuffix(s, "*")
		if i < len(segs)-1 && key != s {
			return false
		}
		if key == "" || key == "_" || strings.ContainsAny(key, "*") || strings.Contains(key, "{{") {
			return false
		}
	}
	return true
}

// staticPrefix reports whether segs begins with the segments of bs, each
// a plain key (no variable, formatter or '_'): the place of bs's record
// is then segs' above (unboundLitKeys).
func staticPrefix(bs, segs []string) bool {
	if len(bs) == 0 || len(bs) > len(segs) {
		return false
	}
	for i, s := range bs {
		if s != segs[i] || s == "" || s == "_" || strings.ContainsAny(s, "*") || strings.Contains(s, "{{") {
			return false
		}
	}
	return true
}

// mergedPlace is bs, a bound group's path, as the place its records are
// in the output: one ending in a '_' segment ("system._") merges them
// into the dict at the path before it (#827), and a last segment followed
// by "**" ("system**") into the dict at the segment (#871). Any other path
// is as it is.
func mergedPlace(bs []string) []string {
	n := len(bs)
	if n > 0 && !slices.Contains(bs, "_") {
		if last := strings.TrimSuffix(bs[n-1], "**"); last != bs[n-1] && last != "" && !strings.ContainsAny(last, "*{") {
			return append(slices.Clip(bs[:n-1]), last)
		}
	}
	if n < 2 || bs[n-1] != "_" || slices.Contains(bs[:n-1], "_") {
		return bs
	}
	return bs[:n-1]
}

// sameVarPrefix reports whether segs begins with the segments of bs, each
// a plain key or a whole variable without formatter or '*', and at least
// one a variable (staticPrefix but for the variables, #827).
func sameVarPrefix(bs, segs []string) bool {
	if len(bs) == 0 || len(bs) > len(segs) {
		return false
	}
	vars := false
	for i, s := range bs {
		if s != segs[i] || s == "" || s == "_" || strings.ContainsAny(s, "*|") {
			return false
		}
		if strings.Contains(s, "{{") {
			if !wholeVarSegRe.MatchString(s) {
				return false
			}
			vars = true
		}
	}
	return vars
}

// yangNodeName is the last node name of yangPath, without a prefix.
func yangNodeName(yangPath string) string {
	name := yangPath[strings.LastIndexAny(yangPath, "/")+1:]
	return name[strings.LastIndex(name, ":")+1:]
}

// boundFull is a bound group of the template, with its path from the top
// as its tree builds it (buildTree), its yang= path and the template it
// was written in.
type boundFull struct {
	g        *compiler.CompiledGroup
	path     []string
	yang     string
	template int
}

// boundFullPaths is every bound group of the template, top or nested,
// with its full path (unboundLitKeys), worked out once, with every group
// in yangAllFull. A group under an "_anonymous_" path is left out.
func (r *Runtime) boundFullPaths() []boundFull {
	if r.yangBoundFull != nil {
		return *r.yangBoundFull
	}
	var out, all []boundFull
	tmpls := map[*compiler.CompiledGroup]int{}
	var walk func(cg *compiler.CompiledGroup, parent []string, top bool, tmpl int)
	walk = func(cg *compiler.CompiledGroup, parent []string, top bool, tmpl int) {
		tmpls[cg] = tmpl
		_, named := cg.Attributes["name"]
		var path []string
		switch {
		case top:
			path = topPathSegments(cg)
		case cg.Name == "" && !named:
			path = parent
		case strings.HasPrefix(cg.Name, "/"):
			path = cg.SplitPath(strings.TrimLeft(cg.Name, "/"))
		default:
			path = append(append([]string(nil), parent...), cg.SplitPath(cg.Name)...)
		}
		if !containsSegment(path, "_anonymous_") && !containsSegment(path, "_anonymous_*") {
			all = append(all, boundFull{g: cg, path: path, yang: cg.Attributes["yang"], template: tmpl})
			if all[len(all)-1].yang != "" {
				out = append(out, all[len(all)-1])
			}
		}
		for _, c := range cg.Groups {
			walk(c, path, false, tmpl)
		}
	}
	for _, g := range r.compiled.Groups {
		if !g.IsNested {
			walk(g, nil, true, g.Template)
		}
	}
	r.yangBoundFull = &out
	r.yangAllFull = all
	r.yangGroupTmpl = tmpls
	return out
}

// groupTemplates is the template each group was written in (its top
// group's Template).
func (r *Runtime) groupTemplates() map[*compiler.CompiledGroup]int {
	r.boundFullPaths()
	return r.yangGroupTmpl
}

// litKeysOf is the key leaf name of each of lits by its segment, or nil.
func (r *Runtime) litKeysOf(lits []yang.PathLit) map[int]string {
	if len(lits) == 0 {
		return nil
	}
	out := make(map[int]string, len(lits))
	for _, l := range lits {
		out[l.Seg] = l.Leaf.Name
	}
	return out
}

// endsInChain reports, for the segment i of tg's path, whether a group
// between tg and its bound ancestor deepest has a path ending at i: its
// record is saved there (yang.Validator.KeySegsBelow).
func endsInChain(tg, deepest *treeGroup) func(i int) bool {
	return func(i int) bool {
		for x := tg.parent; x != nil && x != deepest; x = x.parent {
			if len(x.path) == i+1 {
				return true
			}
		}
		return false
	}
}

// dynKeysBelow is the key leaf each dynamic segment of tg's path fills
// below the deepest bound group above or at tg, matched down from its
// node (yang.Validator.KeySegsBelow), by segment: whatever the
// variable's name, the segments after a list's name are its keys, one
// per key (#757, #766). Nil when there is none.
func (r *Runtime) dynKeysBelow(tg *treeGroup) map[int]string {
	var deepest *treeGroup
	for x := tg; x != nil; x = x.parent {
		if x.yang != "" {
			deepest = x
			break
		}
		if x.abs {
			break
		}
	}
	if deepest == nil || len(deepest.path) >= len(tg.path) {
		return nil
	}
	path := tg.path
	if tg.yang == "" {
		// A key followed by one '*' (two.{{ a }}.x*): the segments above
		// it key the levels of a list with several keys (#777).
		if _, ok := r.yangValidator.StarKeyBelow(deepest.yang, path, len(deepest.path), endsInChain(tg, deepest)); ok {
			n := len(path)
			path = append(append([]string(nil), path[:n-1]...), strings.TrimSuffix(path[n-1], "*"))
		}
	}
	// A merging '_' is left out, as litKeysOfTree does (#808 review
	// round 4).
	merged, from, ends, back := mergedBelow(path, len(deepest.path), endsInChain(tg, deepest))
	var out map[int]string
	for _, k := range r.yangValidator.KeySegsBelow(deepest.yang, merged, from, ends) {
		if k.Lit {
			continue
		}
		if out == nil {
			out = map[int]string{}
		}
		out[back[k.Seg]] = k.Leaf.Name
	}
	return out
}

// litKeysOfTree is the key leaf each literal segment of tg's path fills,
// by segment: as the deepest bound group covering the segment places it
// (tg itself, or a group above it whose path tg's begins with), or, for
// a segment below every bound group's path, matched down from the
// deepest one's node (yang.Validator.PathLitsBelow), so the map an
// unbound child's literal segment made under a bound group is read as
// that list's entries too. Nil when no bound group covers the path.
func (r *Runtime) litKeysOfTree(tg *treeGroup) map[int]string {
	var bound []*treeGroup
	for x := tg; x != nil; x = x.parent {
		if x.yang != "" {
			bound = append(bound, x)
		}
		if x.abs {
			break
		}
	}
	if len(bound) == 0 {
		return nil
	}
	var out map[int]string
	add := func(seg int, key string) {
		if _, ok := out[seg]; ok {
			return
		}
		if out == nil {
			out = map[int]string{}
		}
		out[seg] = key
	}
	if deepest := bound[0]; len(deepest.path) < len(tg.path) {
		// The segments as the output's keys follow them: a '_' that
		// merges is left out (#808).
		path, from, ends, back := mergedBelow(tg.path, len(deepest.path), endsInChain(tg, deepest))
		for _, l := range r.yangValidator.PathLitsBelow(deepest.yang, path, from, ends) {
			add(back[l.Seg], l.Leaf.Name)
		}
		if tg.yang == "" {
			// An unbound child's key followed by one '*' (mport.1* under
			// a bound system): the map it makes keys in is the list's
			// entries, each a list of records (#776 review); for a list
			// with several keys, the literal segments before it key the
			// levels above (two.1.x*, #777).
			if leaf, ok := r.yangValidator.StarKeyBelow(deepest.yang, path, from, ends); ok {
				for _, l := range r.yangValidator.StarLitsBelow(deepest.yang, path, from, ends) {
					add(back[l.Seg], l.Leaf.Name)
				}
				add(back[len(path)-1], leaf)
			}
		}
	}
	for _, b := range bound {
		for _, l := range r.yangPathLits[b.cg] {
			// The deepest bound group covering the segment places it.
			if _, ok := out[l.Seg]; !ok && l.Seg < len(b.path) {
				covered := false
				for _, d := range bound {
					if d == b {
						break
					}
					if l.Seg < len(d.path) {
						covered = true
						break
					}
				}
				if !covered {
					add(l.Seg, l.Leaf.Name)
				}
			}
		}
	}
	return out
}

// dropCoveredLits drops from the bound group tg's literal key segments
// above its node those a bound group above it places too (whose path
// tg's begins with): that group checks the segment's key, as its own or
// as a key above its node, so the value is reported once, by it, as a
// dynamic segment's is (#740).
func (r *Runtime) dropCoveredLits(tg *treeGroup) {
	lits := r.yangPathLits[tg.cg]
	if tg.yang == "" || len(lits) == 0 {
		return
	}
	var keep []yang.PathLit
	for _, l := range lits {
		covered := false
		for x := tg; !l.Own && !covered && !x.abs && x.parent != nil; x = x.parent {
			p := x.parent
			if p.yang == "" {
				continue
			}
			for _, pl := range r.yangPathLits[p.cg] {
				if pl.Seg == l.Seg {
					covered = true
				}
			}
		}
		if !covered {
			keep = append(keep, l)
		}
	}
	r.yangPathLits[tg.cg] = keep
}

// dynKeyList is the list a bound path named m for (dynKeyMap.list), or
// 0 (RecordOptions.DynamicKeyList).
func (r *Runtime) dynKeyList(m map[string]interface{}) uintptr {
	if d := r.yangDynKeys.at(m); d != nil && d.name != "" {
		return d.list
	}
	return 0
}

// dynKeys is RecordOptions.DynamicKeys: the variable and values of a map
// a dynamic path segment made (noteDynKeys).
func (r *Runtime) dynKeys(m map[string]interface{}) (string, map[string]interface{}, bool) {
	d := r.yangDynKeys.at(m)
	if d == nil || d.name == "" {
		return "", nil, false
	}
	return d.name, d.vals, true
}

// notePathVars notes, for each copy in list that restoreAll made of the
// record of recs at its index, the fields it put back (yangRestored).
func (r *Runtime) notePathVars(list, recs []map[string]interface{}) {
	for i, m := range list {
		if i >= len(recs) || mapID(m) == mapID(recs[i]) {
			continue
		}
		var added []string
		for k := range m {
			if _, ok := recs[i][k]; !ok {
				added = append(added, k)
			}
		}
		if len(added) > 0 {
			r.yangRestored.set(m, added)
			r.yangFormed.copyTo(recs[i], m)
		}
	}
}

// noteFormed notes parts, the path the record m was saved at, when YANG
// validates m with path values put back (taken): a must over it reads
// them as absent only where that path names the bound node (PathOf,
// #956). The keys are the output's, as formPath made them (call.Str,
// IntKeys), not the values' own text.
func (r *Runtime) noteFormed(m map[string]interface{}, taken map[string]interface{}, parts []pathPart) {
	if len(taken) == 0 {
		return
	}
	segs := make([]yang.PathSeg, len(parts))
	for i, p := range parts {
		segs[i] = yang.PathSeg{Key: p.key, Marker: p.formatter}
	}
	r.yangFormed.set(m, segs)
}

// formedPath is RecordOptions.PathOf: the path the record holder was saved
// at (noteFormed), or nil.
func (r *Runtime) formedPath(holder map[string]interface{}) []yang.PathSeg {
	return r.yangFormed.at(holder)
}

// noteHeldPathValues notes, for each record of recs (validated as the map
// of list at its index), the path values pv holds for it that weren't
// put back because the record holds a field of that name (yangHeld).
func (r *Runtime) noteHeldPathValues(pv pathValues, list, recs []map[string]interface{}) {
	for i, m := range recs {
		if i >= len(list) {
			break
		}
		var held map[string]interface{}
		for k, v := range pv.of(m) {
			if _, ok := m[k]; ok {
				if held == nil {
					held = map[string]interface{}{}
				}
				held[k] = v
			}
		}
		if held != nil {
			r.yangHeld.set(list[i], held)
		}
	}
}

// heldPathValue is RecordOptions.HeldPathValue: the path value of field
// that the record holder holds a field of that name in place of
// (noteHeldPathValues).
func (r *Runtime) heldPathValue(holder map[string]interface{}, field string) (interface{}, bool) {
	v, ok := r.yangHeld.at(holder)[field]
	return v, ok
}

// isPathVar is RecordOptions.PathVar: field of holder is a path value put
// back (notePathVars).
func (r *Runtime) isPathVar(holder map[string]interface{}, field string) bool {
	return slices.Contains(r.yangRestored.at(holder), field)
}

// locateIn is RecordOptions.LocateIn: where the field at path below
// holder came from. The deepest map on the way that a record stored as
// itself (smObserver.owners) locates it: the field when that map is the
// node's, else the key under the record the value is in, when the record
// captured that key's variable (smRecord.position). An entry that is no
// record's own map locates only its key, where the record that made it
// captured the variable. Otherwise, and when source maps are off, false.
func (r *Runtime) locateIn(holder map[string]interface{}, path []yang.PathStep, field string) (yang.Position, bool) {
	if r.smObs == nil {
		return yang.Position{}, false
	}
	rec, depth := r.smObs.owners.at(holder), 0
	node := holder
	for k, st := range path {
		v := node[st.Key]
		if st.Index >= 0 {
			l, ok := v.([]interface{})
			if !ok || st.Index >= len(l) {
				break
			}
			v = l[st.Index]
		}
		m, ok := v.(map[string]interface{})
		if !ok {
			break
		}
		node = m
		if o := r.smObs.owners.at(m); o != nil {
			rec, depth = o, k+1
		}
	}
	if rec == nil {
		d := r.yangDynEntry.at(holder)
		if _, held := holder[field]; held && d != nil && field == d.name && len(path) == 0 {
			// The key leaf a "**" merge wrote into the entry, which no
			// record owns: at the line that wrote it when that line
			// holds the value, never where the entry's key was captured
			// (#772 review).
			if w := r.yangW; w != nil {
				if wr := w.fields.at(holder)[field]; wr != nil {
					return wr.position(field, holder[field])
				}
			}
			return yang.Position{}, false
		}
		if d != nil && len(path) == 0 {
			if field == d.name {
				return d.rec.position(d.varName)
			}
			if a, ok := d.alias[field]; ok {
				return a.rec.position(a.varName)
			}
		}
		return yang.Position{}, false
	}
	if depth == len(path) {
		if d := r.yangDynEntry.at(node); d != nil {
			if kv, ok := d.keyVar(field); ok {
				if _, held := node[field]; !held {
					// The entry's key leaf, which a record captured
					// under another name (#732), at a level above for a
					// list with several keys (#757).
					return kv.rec.position(kv.varName)
				}
			}
		}
		if w := r.yangW; w != nil && field != "" {
			// A value a later save merged into the record's map: at the
			// line that wrote it, or none, never the record's (#733
			// review A1, L3).
			if wr := w.fields.at(node)[field]; wr != nil {
				return wr.position(field, node[field])
			}
		}
		return rec.position(field)
	}
	return rec.position(path[depth].Key)
}

// boundPath is a bound group, the number of segments of its path, and,
// for the record being saved, the group's key in the validation results
// (a child's names its parent record) and its nesting in its template.
type boundPath struct {
	g       *compiler.CompiledGroup
	n       int
	key     string
	nesting int
}

// noteOwnMap notes the map the key segments of b's path that end at its
// last segment i made at the list b binds (noteOwnDyn): holder, the map
// segment i made a key in, for a list with one key; for a list with
// several keys whose path takes one segment per key (PathVarPlan,
// PathPlan: ownKeyCount), the map the first of them made a key in, whose
// values hold the next ones' maps (#744).
func (r *Runtime) noteOwnMap(b boundPath, root, holder map[string]interface{}, parts []pathPart, i int) {
	last := i
	nk := r.ownKeyCount(b.g)
	if _, ok := r.yangStarLit[b.g]; ok {
		nk++ // the literal key before the '*' (two.1.x*, #794)
	}
	if _, ok := r.yangStarKey[b.g]; ok {
		// Its key segments, one per key (OwnStarKey), a variable with a
		// formatter among them ("two.{{ a | upper }}.x*", #803).
		nk = max(nk, len(r.yangValidator.ListKeys(b.g.Attributes["yang"])))
	}
	if nk > 1 {
		if i-nk+1 < 1 {
			return
		}
		i -= nk - 1
		if holder = lastMapAt(root, parts[:i]); holder == nil {
			return
		}
	}
	container := root
	if i > 1 {
		container = lastMapAt(root, parts[:i-1])
	}
	if container == nil {
		return
	}
	r.noteOwnDyn(b, root, holder, container, parts[i-1].key, partsWhere(parts[:i]))
	// The entry the save keyed (its keys joined with ".", as the own-map
	// check labels it): a finding about an entry is filed only under a
	// group that saved it (checkOwnDyn, #776 review).
	k := ownDynKey{group: b.g, holder: mapID(holder)}
	if r.yangOwnSaved == nil {
		r.yangOwnSaved = map[ownDynKey]map[string]bool{}
	}
	if r.yangOwnSaved[k] == nil {
		r.yangOwnSaved[k] = map[string]bool{}
	}
	r.yangOwnSaved[k][partsWhere(parts[i:last+1])] = true
}

// othersSaved reports whether every entry e is about (EntryKeys) was
// saved by a group not in mine, and none by a group in mine, the groups
// whose own check of the map holder made e: another group of now whose
// own map is holder, or an unbound group whose literal segment made the
// key (dynKeyMap.savers). The finding is then that group's: its own
// check reports it, or, for an unbound group, the check of the bound node
// above it, which names it (nameEntrySavers, #776 review).
func (r *Runtime) othersSaved(e *yang.ValidationError, mine []*compiler.CompiledGroup, holder map[string]interface{}, now []ownDyn) bool {
	keys := e.EntryKeys()
	if len(keys) == 0 {
		return false
	}
	savedBy := func(g *compiler.CompiledGroup, k string) bool {
		return r.yangOwnSaved[ownDynKey{group: g, holder: mapID(holder)}][k]
	}
	for _, k := range keys {
		for _, g := range mine {
			if savedBy(g, k) {
				return false
			}
		}
		other := false
		for _, o := range now {
			if !slices.Contains(mine, o.group) && mapID(o.holder) == mapID(holder) && savedBy(o.group, k) {
				other = true
				break
			}
		}
		if !other {
			if g := r.entrySaver(holder, k); g != nil && !slices.Contains(mine, g) {
				other = true
			}
		}
		if !other {
			return false
		}
	}
	return true
}

// ownKeyCount is the number of segments of g's path that the path places
// at the keys of the list g binds, dynamic (PathKeys) and literal
// (PathLits): one per key.
func (r *Runtime) ownKeyCount(g *compiler.CompiledGroup) int {
	n := 0
	for _, pks := range r.yangPathKeys[g] {
		for _, k := range pks {
			if k.Own {
				n++
			}
		}
	}
	for _, l := range r.yangPathLits[g] {
		if l.Own {
			n++
		}
	}
	return n
}

// noteOwnDyn notes holder, a map the last segment of the bound group g's
// path made keys in (noteDynKeys), under key in container, in the results
// root, once.
func (r *Runtime) noteOwnDyn(b boundPath, root, holder, container map[string]interface{}, key, where string) {
	k := ownDynKey{group: b.g, holder: mapID(holder)}
	if r.yangOwnDynAt[k] {
		return
	}
	if r.yangOwnDynAt == nil {
		r.yangOwnDynAt = map[ownDynKey]bool{}
	}
	r.yangOwnDynAt[k] = true
	r.yangOwnDyn = append(r.yangOwnDyn, ownDyn{group: b.g, root: mapID(root), holder: holder, container: container, key: key, where: where, resKey: b.key, nesting: b.nesting})
}

// ownDynKey is a noted map of yangOwnDyn: its group and the map.
type ownDynKey struct {
	group  *compiler.CompiledGroup
	holder uintptr
}

// partsWhere is the keys of parts, joined with ".".
func partsWhere(parts []pathPart) string {
	keys := make([]string, len(parts))
	for i, p := range parts {
		keys[i] = p.key
	}
	return strings.Join(keys, ".")
}

// ownDyn is a map a bound group's last path segment made keys in, the
// map that holds it (container) under key, and the results it is in.
type ownDyn struct {
	group             *compiler.CompiledGroup
	root              uintptr
	holder, container map[string]interface{}
	key               string
	// where is the map's place in the output, its path's keys joined
	// with ".".
	where string
	// resKey and nesting are the group's results key for the record the
	// map is in (the count has no line: the key names that record) and
	// its nesting.
	resKey  string
	nesting int
}

// checkOwnDyn checks each map a bound group's last dynamic segment made
// at the list the group binds, in the results root (every one when root
// is nil), as that list's entries (yang.Validator.ValidateDynamicEntries:
// their keys, unique constraints and count), and forgets them. It runs
// once every group has saved (checkAfterSave), so the map is checked as
// the output holds it, whichever groups saved into it (#732 review). The
// findings go to the group's results at its first key (named after the
// group, at its nesting); a map the output no longer holds there is not
// checked.
func (r *Runtime) checkOwnDyn(root map[string]interface{}) {
	if len(r.yangOwnDyn) == 0 {
		return
	}
	var now, keep []ownDyn
	for _, o := range r.yangOwnDyn {
		if root != nil && o.root != mapID(root) {
			keep = append(keep, o)
			continue
		}
		now = append(now, o)
	}
	r.yangOwnDyn = keep
	r.yangOwnDynAt = nil
	for _, o := range keep {
		if r.yangOwnDynAt == nil {
			r.yangOwnDynAt = map[ownDynKey]bool{}
		}
		r.yangOwnDynAt[ownDynKey{group: o.group, holder: mapID(o.holder)}] = true
	}
	// A map that several groups' literal last segments made
	// (system.mport.1, system.mport.2) is one list instance, checked once
	// (#745): its count is the first group's, and a finding about some of
	// its entries (one that holds a list, a merged record's key, a
	// repeated key) is filed under the groups whose segment keys them.
	lits := map[uintptr][]ownDyn{}
	for _, o := range now {
		if r.ownLitValue(o.group) != "" {
			lits[mapID(o.holder)] = append(lits[mapID(o.holder)], o)
		}
	}
	inputs := r.inputNames()
	for _, o := range now {
		if _, ok := r.yangOwnJobs[o.group]; !ok {
			continue
		}
		inList := false
		switch x := o.container[o.key].(type) {
		case map[string]interface{}:
			if mapID(x) != mapID(o.holder) {
				continue
			}
		case []interface{}:
			// A record merged beside the map made a list of it (#803):
			// the map is checked all the same, but not counted (the
			// list's other items aren't in it).
			if !slices.ContainsFunc(x, func(it interface{}) bool {
				m, ok := it.(map[string]interface{})
				return ok && mapID(m) == mapID(o.holder)
			}) {
				continue
			}
			inList = true
		default:
			continue
		}
		shared := lits[mapID(o.holder)]
		if r.ownLitValue(o.group) != "" && shared[0].group != o.group {
			continue // checked with the first literal group's map
		}
		res := r.yangValidator.ValidateDynamicEntries(o.holder, o.container, o.group.Attributes["yang"], o.group.Name, o.key, r.ownDynSplit(o, now), yang.RecordOptions{DynamicKeys: r.dynKeys, DynamicKeyList: r.dynKeyList, LocateIn: r.locateIn, Nesting: o.nesting, StarKey: r.starRepeats(o.group), BoundRecord: r.boundRecord, Shared: r.sharedNode(o.group)})
		// A finding about entries only other groups saved is theirs, not
		// this check's groups' (o's, or every literal group sharing the
		// map): their own check reports it (#776 review).
		mine := []*compiler.CompiledGroup{o.group}
		if len(shared) >= 2 && shared[0].group == o.group {
			mine = mine[:0]
			for _, x := range shared {
				mine = append(mine, x.group)
			}
		}
		// When nothing else reports it (an unbound saver with no bound
		// node above that reads the map), it comes back here
		// (restoreOwnDyn, #777).
		notMine := func(isErr bool) func(e *yang.ValidationError) bool {
			return func(e *yang.ValidationError) bool {
				if !r.othersSaved(e, mine, o.holder, now) {
					return false
				}
				r.yangOwnHeld = append(r.yangOwnHeld, heldFinding{e: e, resKey: o.resKey, isErr: isErr})
				return true
			}
		}
		if inList {
			res.Errors = slices.DeleteFunc(res.Errors, (*yang.ValidationError).IsCount)
			res.Warnings = slices.DeleteFunc(res.Warnings, (*yang.ValidationError).IsCount)
		}
		res.Errors = slices.DeleteFunc(res.Errors, notMine(true))
		res.Warnings = slices.DeleteFunc(res.Warnings, notMine(false))
		res.Valid = len(res.Errors) == 0
		r.mergedNotes(res, o, r.placeInput(o.root))
		// A count has no line: it names the input (#750 round 2).
		for _, list := range [][]*yang.ValidationError{res.Errors, res.Warnings} {
			for _, e := range list {
				if e.IsCount() {
					if i := strings.Index(e.Message, "; group '"); i >= 0 {
						e.Message = countInput(e.Message[:i], inputs[o.root]) + e.Message[i:]
					} else {
						e.Message = countInput(e.Message, inputs[o.root])
					}
				}
			}
		}
		if len(shared) < 2 || shared[0].group != o.group {
			if len(res.Errors)+len(res.Warnings) > 0 {
				r.validationResults[o.resKey] = yang.MergeResults(r.validationResults[o.resKey], res)
			}
			continue
		}
		r.fileShared(res, shared)
	}
}

// heldFinding is a finding of a bound group's own-map check left to
// another group's check (othersSaved), with the results key it would go
// under.
type heldFinding struct {
	e      *yang.ValidationError
	resKey string
	isErr  bool
}

// restoreOwnDyn adds back each finding the own-map checks left to
// another group's check (yangOwnHeld) that no finding in the results
// tells: the same entries (EntryKeys) of the same list's map, with the
// same message up to its notes. An unbound saver's entry is reported by
// the check of a bound node above that reads the map (nameEntrySavers);
// where none does (no group bound above, or one that doesn't reach the
// map), the own-map check's finding is the only one: a miss is worse
// than a duplicate (#777).
func (r *Runtime) restoreOwnDyn() {
	held := r.yangOwnHeld
	r.yangOwnHeld = nil
	if len(held) == 0 {
		return
	}
	type told struct {
		field, entries, msg string
		m                   uintptr
	}
	key := func(e *yang.ValidationError) (told, bool) {
		keys := e.EntryKeys()
		h := e.Holder()
		if len(keys) == 0 || h == nil || e.Field == "" {
			return told{}, false
		}
		m, ok := r.canonOf(h)[e.Field].(map[string]interface{})
		if !ok {
			return told{}, false
		}
		return told{e.Field, strings.Join(keys, "\x00"), findingCore(e.Message), mapID(m)}, true
	}
	have := map[told]bool{}
	for _, res := range r.validationResults {
		if res == nil {
			continue
		}
		for _, list := range [][]*yang.ValidationError{res.Errors, res.Warnings} {
			for _, e := range list {
				if k, ok := key(e); ok {
					have[k] = true
				}
			}
		}
	}
	for _, h := range held {
		k, ok := key(h.e)
		if !ok || have[k] {
			continue
		}
		have[k] = true
		res := &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{}}
		if h.isErr {
			res.Valid = false
			res.Errors = append(res.Errors, h.e)
		} else {
			res.Warnings = append(res.Warnings, h.e)
		}
		r.validationResults[h.resKey] = yang.MergeResults(r.validationResults[h.resKey], res)
	}
}

// findingCore is msg, a finding's message, without its notes: what
// follows its first ';', and an item it names (" in item 0").
func findingCore(msg string) string {
	if i := strings.Index(msg, ";"); i >= 0 {
		msg = msg[:i]
	}
	if i := strings.LastIndex(msg, " in item "); i >= 0 {
		msg = msg[:i]
	}
	return msg
}

// ownLitValue is the key the literal last segment of group's path gives
// the entry of the list it binds (#740), or "". For a list with several
// keys, it is the keys of its literal key segments joined with ".", as
// the own-map check labels the entry (#744), when every key segment is
// literal; else "": a dynamic segment keys entries of its own.
func (r *Runtime) ownLitValue(group *compiler.CompiledGroup) string {
	if _, ok := r.yangStarKey[group]; ok {
		// A literal key followed by one '*' (#752); a dynamic one keys
		// entries of its own.
		// For a list with several keys, every key segment must be
		// literal (two.1.x*, #794).
		lit, ok := r.yangStarLit[group]
		if !ok {
			return ""
		}
		var vals []string
		for _, l := range r.yangPathLits[group] {
			if l.Own {
				vals = append(vals, l.Value)
			}
		}
		if len(vals) != r.ownKeyCount(group) {
			return ""
		}
		return strings.Join(append(vals, lit.Value), ".")
	}
	var vals []string
	for _, l := range r.yangPathLits[group] {
		if l.Own {
			vals = append(vals, l.Value)
		}
	}
	if len(vals) == 0 || (len(vals) > 1 && len(vals) != r.ownKeyCount(group)) {
		return ""
	}
	if len(vals) == 1 && r.ownKeyCount(group) > 1 {
		return "" // a mixed path: two.{{ a }}.7
	}
	return strings.Join(vals, ".")
}

// fileShared files the findings of the check of a map that the literal
// last segments of the groups shared made (the first group's check):
// a finding about some of its entries goes to each group whose segment
// keys one of them (the first group when none does: a miss is worse than
// a wrong name), any other (its count) to the first group.
func (r *Runtime) fileShared(res *yang.ValidationResult, shared []ownDyn) {
	out := map[string]*yang.ValidationResult{}
	var order []string
	add := func(key string, e *yang.ValidationError, isErr bool) {
		vr := out[key]
		if vr == nil {
			vr = &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{}}
			out[key] = vr
			order = append(order, key)
		}
		if isErr {
			vr.Valid = false
			vr.Errors = append(vr.Errors, e)
		} else {
			vr.Warnings = append(vr.Warnings, e)
		}
	}
	file := func(e *yang.ValidationError, isErr bool) {
		filed := false
		for _, o := range shared {
			if slices.Contains(e.EntryKeys(), r.ownLitValue(o.group)) {
				c := *e
				c.GroupName = o.group.Name
				add(o.resKey, &c, isErr)
				filed = true
			}
		}
		if !filed {
			add(shared[0].resKey, e, isErr)
		}
	}
	for _, e := range res.Errors {
		file(e, true)
	}
	for _, e := range res.Warnings {
		file(e, false)
	}
	for _, key := range order {
		r.validationResults[key] = yang.MergeResults(r.validationResults[key], out[key])
	}
}

// placeInput is the input whose results map root is, with per_input
// results, as the governed pass names it in "in the output of input".
func (r *Runtime) placeInput(root uintptr) string {
	if r.afterRoots == nil {
		return ""
	}
	for _, ar := range r.afterRoots() {
		if mapID(ar.m) == root {
			return ar.input
		}
	}
	return ""
}

// mergedNotes adds to each finding of res about a record merged into a
// list at a key of o's map (#748) where it is in the output and which
// group saved it, as the governed pass names a value's saver.
func (r *Runtime) mergedNotes(res *yang.ValidationResult, o ownDyn, input string) {
	w := r.yangW
	for _, e := range res.Errors {
		if !e.MergedRecord() || len(e.EntryKeys()) == 0 {
			continue
		}
		e.Message += fmt.Sprintf("; at '%s' in the output%s", joinWhere(o.where, e.EntryKeys()[0]), ofInput(input))
		if w == nil {
			continue
		}
		if wr := w.stored.at(r.canonOf(e.Holder())); wr != nil && wr.group != nil {
			e.Message += ", saved by " + govGroupName(wr.group)
		}
	}
}

// ownKeyLeafAt is the key leaf of the list b binds that segment i of its
// path fills, when i is one of the key segments that end the path, above
// its last one; else "".
func (r *Runtime) ownKeyLeafAt(b boundPath, i int) string {
	keys := r.yangValidator.ListKeys(b.g.Attributes["yang"])
	if len(keys) < 2 || i >= b.n-1 || i < b.n-len(keys) {
		return ""
	}
	return keys[i-(b.n-len(keys))]
}

// groupInMap reports whether another group of group's template, bound or
// not, has a path that goes on below the map segment i of segs is a key
// in: the same segments before i, and one at i or more (#873 review). It
// is any other group in the list's map, not only one through this key: a
// literal entry beside it (top.two.300.y) gets its findings from the bound
// list group with its path, which the node above, reading the map, would
// give without one (#873 review r898b).
func (r *Runtime) groupInMap(group *compiler.CompiledGroup, segs []string, i int) bool {
	tmpl := r.groupTemplates()[group]
	for _, b := range r.yangAllFull {
		if b.template == tmpl && b.g != group && len(b.path) > i && slices.Equal(b.path[:i], segs[:i]) {
			return true
		}
	}
	return false
}

// boundRecord reports whether a group bound to a schema node saved the
// record m (yang.RecordOptions.BoundRecord).
func (r *Runtime) boundRecord(m map[string]interface{}) bool {
	if r.yangW == nil {
		return false
	}
	wr := r.yangW.stored.at(r.canonOf(m))
	return wr != nil && wr.group != nil && wr.group.Attributes["yang"] != ""
}

// ownJob is a group's first results key in the validation, and its
// nesting, for checkOwnDyn.
type ownJob struct {
	key     string
	nesting int
}

// ownDynSplit is why the map o may not hold every entry of its list's
// instance, for its min-elements (yang.Validator.ValidateDynamicEntries),
// or "": another group of the template that binds the same list saved
// records elsewhere in the same results (all the maps noted, all), not
// only into o's map. Under a bound group, whose check of
// its record counts the map as the whole list too, it is "".
func (r *Runtime) ownDynSplit(o ownDyn, all []ownDyn) string {
	g := o.group
	if r.yangListsOf().underBound[g] || r.compiled == nil {
		return ""
	}
	id := r.yangValidator.SchemaNodeID(g.Attributes["yang"])
	var other string
	var visit func(c *compiler.CompiledGroup)
	visit = func(c *compiler.CompiledGroup) {
		if other != "" {
			return
		}
		if p := c.Attributes["yang"]; c != g && p != "" && r.yangValidator.SchemaNodeID(p) == id && r.savesElsewhere(c, o, all) {
			other = c.Name
			return
		}
		for _, x := range c.Groups {
			visit(x)
		}
	}
	for _, c := range r.compiled.Groups {
		visit(c)
	}
	if other == "" {
		return ""
	}
	return fmt.Sprintf("group '%s' binds this list too", other)
}

// savesElsewhere reports whether group c saved records anywhere but the
// map o holds, in o's results: into another map its path's last segment
// made there, or, when it made none there, anywhere there.
func (r *Runtime) savesElsewhere(c *compiler.CompiledGroup, o ownDyn, all []ownDyn) bool {
	made := false
	for _, x := range all {
		if x.group != c || x.root != o.root {
			continue // another input's results are another output
		}
		made = true
		if mapID(x.holder) != mapID(o.holder) {
			return true
		}
	}
	return !made && r.yangSavedIn[c][o.root]
}

// noteSavedIn notes that the bound group g saved a record in the results
// root (savesElsewhere).
func (r *Runtime) noteSavedIn(g *compiler.CompiledGroup, root map[string]interface{}) {
	if r.yangSavedIn == nil {
		r.yangSavedIn = map[*compiler.CompiledGroup]map[uintptr]bool{}
	}
	if r.yangSavedIn[g] == nil {
		r.yangSavedIn[g] = map[uintptr]bool{}
	}
	r.yangSavedIn[g][mapID(root)] = true
}

// starRepeats is RecordOptions.StarKey for g's check of the map it saved
// in: its path ends in its list's key followed by one '*' (#752), and it
// is dynamic, so the check of its records doesn't count their repeats
// (they may be entries of several list instances): the check of the map,
// where they are entries of one, does (#827).
func (r *Runtime) starRepeats(g *compiler.CompiledGroup) bool {
	return r.yangStarKey[g] != "" && dynPathVarRe.MatchString(g.Name)
}
