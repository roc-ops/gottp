package compiled

import (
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

// dynKeyMap is what a map a dynamic path segment made holds: the segment's
// variable, and its value for each key of the map. name is "" when two
// segments with different variables made keys in it.
type dynKeyMap struct {
	name string
	vals map[string]interface{}
}

// dynEntry is the variable whose value keys an entry of a map a dynamic
// segment made, and the record whose save made the entry.
type dynEntry struct {
	name string
	rec  *smRecord
}

// pathVarsChecked is the variables of the path segs that YANG validates
// with the records of group, bound to yangPath (see
// yang.Validator.PathVarChecked). It notes the key leaves those that are
// keys of a list above the node are checked against (yangPathKeys).
func (r *Runtime) pathVarsChecked(group *compiler.CompiledGroup, segs []string, yangPath string) []string {
	if pk := r.yangValidator.PathVarPlan(yangPath, segs); pk != nil {
		if r.yangPathKeys == nil {
			r.yangPathKeys = make(map[*compiler.CompiledGroup]yang.PathKeys)
		}
		r.yangPathKeys[group] = pk
	}
	var out []string
	for _, seg := range segs {
		if !strings.Contains(seg, "{{") {
			continue
		}
		for _, sub := range dynPathVarRe.FindAllStringSubmatch(seg, -1) {
			if !slices.Contains(out, sub[1]) && r.yangValidator.PathVarChecked(yangPath, sub[1]) {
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
func (r *Runtime) noteDynKeys(root map[string]interface{}, segs []string, parts []pathPart, vals map[string]interface{}, smr *smRecord) {
	if len(vals) == 0 || len(segs) != len(parts) {
		return
	}
	for i := 1; i < len(segs); i++ {
		sub := wholeVarSegRe.FindStringSubmatch(segs[i])
		if sub == nil || sub[2] == "*" {
			continue
		}
		v, ok := vals[sub[1]]
		if !ok {
			continue
		}
		holder := lastMapAt(root, parts[:i])
		if holder == nil {
			continue
		}
		if _, ok := holder[parts[i].key]; !ok {
			continue
		}
		d := r.yangDynKeys.at(holder)
		if d == nil {
			d = &dynKeyMap{name: sub[1], vals: map[string]interface{}{}}
			r.yangDynKeys.set(holder, d)
		} else if d.name != sub[1] {
			d.name = ""
		}
		if _, seen := d.vals[parts[i].key]; !seen {
			d.vals[parts[i].key] = v
		}
		if smr != nil {
			if entry := lastMapAt(root, parts[:i+1]); entry != nil && r.yangDynEntry.at(entry) == nil {
				r.yangDynEntry.set(entry, &dynEntry{name: sub[1], rec: smr})
			}
		}
	}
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
		}
	}
}

// isPathVar is RecordOptions.PathVar: field of holder is a path value put
// back (notePathVars).
func (r *Runtime) isPathVar(holder map[string]interface{}, field string) bool {
	return slices.Contains(r.yangRestored.at(holder), field)
}

// locateIn is RecordOptions.LocateIn: where field of the record holder,
// stored in the results as itself, came from (smRecord.position), or
// false when source maps are off or holder is no record's map.
func (r *Runtime) locateIn(holder map[string]interface{}, field string) (yang.Position, bool) {
	if r.smObs == nil {
		return yang.Position{}, false
	}
	if rec := r.smObs.owners.at(holder); rec != nil {
		return rec.position(field)
	}
	// An entry that is no record's own map (a "**" merge's, or one above
	// the record): only its key is located, where the record that made it
	// captured the variable.
	if d := r.yangDynEntry.at(holder); d != nil && field == d.name {
		return d.rec.position(field)
	}
	return yang.Position{}, false
}
