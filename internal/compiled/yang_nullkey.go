package compiled

import (
	"fmt"
	"reflect"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/yang"
)

// A '_' segment of a group's path (a null segment) merges the group's
// records into the element at the path before it. Where that element
// doesn't exist yet, TTP's list_to_dict_fwd makes it with the rest of the
// path below it, '_' included as a key, so the output holds a stray "_"
// key there: "system._" gives {"system": {"_": {}, ...}}, "system._*"
// "_": [], and "a._.b" "_": {"b": {}} (dictByPath). Wherever a bound
// group's check sees such a key and the schema doesn't define '_' there,
// it is a yang-warning (which fails gate 2), as any field the schema
// doesn't define is, but its message says where the key comes from: the
// '_' segment of the group's path, so the path is what to change (#709).
//
// Before each save at a path with a null segment, the runtime notes the
// segments whose element (the path before them) doesn't exist yet
// (nullKeysBefore): only there can the save make the key, as in Python
// TTP. After it, the dicts that now hold a "_" key one of those segments
// made are noted (noteNullKeys), with the group whose path made it. A
// "_" the record itself holds and the save kept (a captured "_", a
// macro's) is the record's, not the path's: it gets the usual message.
// A check that sees a noted key (the dict a "**" path merged into, a
// parent group's record, a lineless group's map) reports it with the path
// message (nullKeyMessage) while the dict still holds the value the path
// made, compared by identity: a later save of a record's own "_" into the
// dict makes it the record's. A bound group whose records merge into the
// dict that holds the key ("system._", "system._*") validates its records
// as they were parsed, which don't hold it, so the dict's key is checked
// for it besides, once every record is saved (nullChecks, checkNullKeys);
// when a check above also
// sees it, the copy is dropped (yang.DedupeResults).
//
// A key outside every bound group's data isn't checked, as gate 2 checks
// nothing there: a "_" in the middle of a top group's path puts it above
// the node the group binds, and "system._._" puts it in system, above the
// list its records form at system["_"].

// nullKeyOwner is the group whose path made a dict's "_" key, and the
// identity of the value the save made for it (nullValueID): the key is the
// path's only while the dict holds that same value. A later save of a
// record's own "_" into the dict replaces it, and the key is then the
// record's.
type nullKeyOwner struct {
	group string
	id    uintptr
}

// nullValueID is the identity of a "_" value a null segment can make (a
// dict, or a list for "_*"), and false for any other value, which is a
// record's own (a capture, a macro's). listToDictFwd gives an empty "_"
// list a backing array of its own, so its identity is unique.
func nullValueID(v interface{}) (uintptr, bool) {
	switch t := v.(type) {
	case map[string]interface{}:
		return mapID(t), true
	case []interface{}:
		if cap(t) == 0 {
			return 0, false
		}
		return reflect.ValueOf(t).Pointer(), true
	}
	return 0, false
}

// nullCheck is the check of the "_" key of holder for a bound group whose
// records merge into holder: key is the group's key in the validation
// results, path its yang= path, and smr the record that noted it (nil
// when source maps are off), which locates the finding.
type nullCheck struct {
	key, path string
	group     *compiler.CompiledGroup
	holder    map[string]interface{}
	smr       *smRecord
}

// nullSegments returns the indexes in parts of the null segments, as
// walkKeys reads them: a "_" taken as a key after another isn't one.
func nullSegments(parts []pathPart) []int {
	var at []int
	for i := 0; i < len(parts); i++ {
		if parts[i].key == "_" {
			at = append(at, i)
			i++
		}
	}
	return at
}

// nullPre is what nullKeysBefore saw before a save: the null segments
// whose element didn't exist (their indexes in the path), and the
// record's own "_" value, if it has one.
type nullPre struct {
	missing []int
	own     interface{}
	hasOwn  bool
}

// nullKeysBefore is called before data is saved at parts below root.
func (r *Runtime) nullKeysBefore(root map[string]interface{}, parts []pathPart, data interface{}) nullPre {
	if r.yangValidator == nil {
		return nullPre{}
	}
	var pre nullPre
	for _, i := range nullSegments(parts) {
		if i == 0 {
			continue // TTP drops a leading '_': it makes no key
		}
		if lastItemAt(root, parts[:i]) == nil {
			pre.missing = append(pre.missing, i)
		}
	}
	if len(pre.missing) > 0 {
		if m, ok := data.(map[string]interface{}); ok {
			pre.own, pre.hasOwn = m["_"]
		}
	}
	return pre
}

// nullCheckKey identifies a nullCheck: the group, its key in the
// validation results, and the dict.
type nullCheckKey struct {
	key    string
	group  *compiler.CompiledGroup
	holder uintptr
}

// noteNullKeys notes, after group (whose key in the validation results is
// key, and yang= path yangPath, "" when unbound) saved a record at parts
// below root, the dicts holding a "_" key a null segment of parts made
// (nullKeyOwner), and the checks the group needs of them (nullCheck). pre
// is nullKeysBefore's for the save.
func (r *Runtime) noteNullKeys(group *compiler.CompiledGroup, key, yangPath string, root map[string]interface{}, parts []pathPart, smr *smRecord, pre nullPre) {
	if len(pre.missing) == 0 {
		return
	}
	depth := -1
	for _, i := range pre.missing {
		holder := lastMapAt(root, parts[:i])
		if holder == nil {
			continue
		}
		id, ok := nullValueID(holder["_"])
		if !ok {
			continue // no "_", or the record's own value
		}
		if own, isID := nullValueID(pre.own); pre.hasOwn && isID && own == id {
			continue // the record's own "_" dict or list, which the save kept
		}
		if _, ok := r.yangNull.get(holder); !ok {
			r.yangNull.set(holder, &nullKeyOwner{group: group.Name, id: id})
		}
		// The group's records merge into holder when no key follows the
		// segment.
		if yangPath == "" {
			continue
		}
		if depth < 0 {
			depth = len(walkKeys(parts))
		}
		if len(walkKeys(parts[:i])) != depth {
			continue
		}
		k := nullCheckKey{key: key, group: group, holder: mapID(holder)}
		if _, seen := r.nullCheckSeen[k]; seen {
			continue
		}
		if r.nullCheckSeen == nil {
			r.nullCheckSeen = map[nullCheckKey]struct{}{}
		}
		r.nullCheckSeen[k] = struct{}{}
		r.nullChecks = append(r.nullChecks, &nullCheck{key: key, path: yangPath, group: group, holder: holder, smr: smr})
	}
}

// nullPathKeyPrefix begins nullKeyMessage's message, before the group's
// name (dedupeNullShapes).
const nullPathKeyPrefix = "Field '_' not defined in YANG schema: it comes from the '_' segment of the path of group "

// nullKeyMessage is the message for a field '_' the schema doesn't define
// in holder (a map a check validated) when a null segment made it, else
// "" (yang.RecordOptions.NullKey).
func (r *Runtime) nullKeyMessage(holder map[string]interface{}) string {
	o, ok := r.yangNull.get(r.canonOf(holder))
	if !ok {
		return ""
	}
	if id, ok := nullValueID(holder["_"]); !ok || id != o.id {
		return "" // a later save put the record's own "_" there
	}
	return fmt.Sprintf(nullPathKeyPrefix+"'%s', which leaves a '_' key in the output where the element before it didn't exist yet; change the group's path rather than the schema", o.group)
}

// checkNullKeys runs the pending nullChecks whose dict still holds the
// "_" value the path made, adding their findings to the validation
// results, merged once per key. It runs once every record is saved (with
// the entry counts, before outputs), so a later save of a record's own "_"
// into the dict is seen.
func (r *Runtime) checkNullKeys() {
	if r.yangValidator == nil || len(r.nullChecks) == 0 {
		return
	}
	check := r.yangValidator.NullKeyChecker()
	byKey := map[string]*yang.ValidationResult{}
	var keys []string
	for _, c := range r.nullChecks {
		msg := r.nullKeyMessage(c.holder)
		if msg == "" {
			continue
		}
		var loc yang.Locator
		if c.smr != nil {
			loc = yangLocator([]*smRecord{c.smr})
		}
		e := check(c.path, c.group.Name, c.holder, msg, loc)
		if e == nil {
			continue
		}
		res := byKey[c.key]
		if res == nil {
			res = &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{}}
			byKey[c.key] = res
			keys = append(keys, c.key)
		}
		res.Warnings = append(res.Warnings, e)
	}
	for _, k := range keys {
		r.validationResults[k] = yang.MergeResults(r.validationResults[k], byKey[k])
	}
	r.nullChecks, r.nullCheckSeen = nil, nil
}
