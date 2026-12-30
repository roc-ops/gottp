package yang

import (
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"

	"github.com/roc-ops/gottp/internal/call"
)

// A group's dynamic path segment ({{ k }}) takes the variable out of the
// record: the output holds its value as a key, not as a field (#713). The
// runtime puts the value back into the copy of the record it validates
// only where the schema can judge it
// (PathVarChecked): a leaf the bound node defines (a key of the bound list
// included), or a key of a list above the bound node. A value put back is
// judged as the key it is in the output: its string (as the path got it),
// read as the leaf's type (keyValue), so "3" and 3 make the same key and
// 3.0 (key "3.0") is no uint8.
// One the bound node doesn't define is checked against the key leaf of
// the list its segment belongs to in the group's path (PathVarPlan,
// RecordOptions.PathKeys); where the path can't be matched to the schema,
// it is reported as a field the node doesn't define, as before.
//
// A map a dynamic segment made (results "port" → {"3": {...}, "4": ...})
// sits where a bound parent's record holds the list node port. It is that
// list's entries keyed by the variable, or by the key leaf the bound
// group's path places the segment at (RecordOptions.DynamicKeys): each
// entry is validated as a list entry with its key leaf set to the map key,
// read as the key leaf's type, so a bad key or value is still reported.
// An entry that holds the key leaf is compared with its key as values of
// the leaf's type (sameKey): "02" holding 2 is the entry keyed 2, and one
// holding another value is still the list's entry, the disagreement
// reported (#758, #759). Every check reads such a map one way (keyedMap):
// one level per key, in the order of the key statement.

// keyNames is the names of entry's keys, without a module prefix.
func keyNames(entry *yang.Entry) []string {
	if entry == nil || !entry.IsList() || entry.Key == "" {
		return nil
	}
	var out []string
	for _, k := range strings.Fields(entry.Key) {
		if _, name, ok := strings.Cut(k, ":"); ok {
			k = name
		}
		out = append(out, k)
	}
	return out
}

// ancestorKey reports whether a list above entry has a key named name.
func ancestorKey(entry *yang.Entry, name string) bool {
	for p := entry.Parent; p != nil; p = p.Parent {
		for _, k := range keyNames(p) {
			if k == name {
				return true
			}
		}
	}
	return false
}

// PathVarChecked reports whether a group bound to yangPath has its path
// variable name put back into its records: when the node defines a leaf
// of that name (its list's keys included), or a list above the node has
// a key of that name. Otherwise putting it back would only give a false
// "not defined" (#713).
func (v *Validator) PathVarChecked(yangPath, name string) bool {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil {
		return false
	}
	if _, ok := lookupChild(entry, name); ok {
		return true
	}
	return ancestorKey(entry, name)
}

// PathKey is the key leaf a path variable's segment is the key of
// (PathVarPlan): of a list above the bound node, or (Own) of the bound
// list itself. Seg is the index of the key's segment in the group's
// path.
type PathKey struct {
	Leaf *yang.Entry
	Own  bool
	Seg  int
}

// KeyAt is the name of the key leaf (without a module prefix) that the
// path segment seg, the variable name alone, fills, or "" (#732).
func (pk PathKeys) KeyAt(name string, seg int) string {
	for _, k := range pk[name] {
		if k.Seg == seg {
			return k.Leaf.Name
		}
	}
	return ""
}

// ListAt is the identity (SchemaNodeID) of the list whose key leaf the
// path segment seg, the variable name alone, fills, or 0 (#808).
func (pk PathKeys) ListAt(name string, seg int) uintptr {
	for _, k := range pk[name] {
		if k.Seg == seg && k.Leaf != nil {
			return entryID(k.Leaf.Parent)
		}
	}
	return 0
}

// PathKeys maps a group's path variables to the keys their segments fill,
// one for each key segment the variable is (a variable in two key
// segments fills both keys, and is checked against each).
type PathKeys map[string][]PathKey

// PathStep is one step from a data node down to a node under it: the key
// of a map, and the index in the list there (-1 for no list).
type PathStep struct {
	Key   string
	Index int
}

// wholeVar is the variable of seg when seg is one variable and nothing
// else, or "".
func wholeVar(seg string) string {
	s := strings.TrimSpace(seg)
	if !strings.HasPrefix(s, "{{") || !strings.HasSuffix(s, "}}") {
		return ""
	}
	name := strings.TrimSpace(s[2 : len(s)-2])
	if name == "" || strings.ContainsAny(name, "{} \t") {
		return ""
	}
	return name
}

// PathVarPlan matches the path segments segs of a group bound to yangPath
// (formatters included) to the schema, from the bound node up: a
// container is its name's segment, and a list its name's segment
// followed by its key's (the bound list may also be its name's segment
// alone). Each segment that is one variable and the key of a list with
// one key is mapped to that key leaf, whatever the variable's name, for a
// list above the node and for the bound list (Own); a variable in several
// key segments is mapped to each of their keys. A list with several keys
// is its name's segment followed by one segment per key, in the order of
// its key statement, each mapped to its key leaf (#744); a single key
// segment there fills none of them. Segments above the module's top
// node are a prefix the schema doesn't name (x.top.ent.{{ name }}.cfg),
// and the path below them is matched (#785). When the path doesn't
// match the schema exactly, it returns nil: no variable is mapped (#713).
func (v *Validator) PathVarPlan(yangPath string, segs []string) PathKeys {
	if keys, ok := v.exactVarPlan(yangPath, segs); ok {
		return keys
	}
	keys, _ := v.ownTail(yangPath, segs)
	return keys
}

// ownTail is the plan of the bound list's own key segments alone, when
// the path ends in the list's name and one segment per key (or one, for
// a list with one key), whatever the segments above them (#746, #744
// review 2): x.system.limits.two.{{ p }}.{{ q }} bound to limits/two
// keys two's entry by p and q though x isn't in the schema. The keys of
// the lists above, which the path can't be matched to, aren't placed.
// Dynamic segments are mapped (Own), literal ones returned as PathLits.
func (v *Validator) ownTail(yangPath string, segs []string) (PathKeys, []PathLit) {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil || !entry.IsList() {
		return nil, nil
	}
	names := make([]string, len(segs))
	for i, s := range segs {
		names[i] = strings.TrimRight(s, "*")
	}
	i := len(names) - 1
	k := keyNames(entry)
	n := keySegs(entry, names, i)
	if n == 0 || n != len(k) {
		return nil, nil
	}
	var keys PathKeys
	var lits []PathLit
	for j, key := range k {
		seg := i - n + 1 + j
		if name := wholeVar(names[seg]); name != "" {
			if leaf, ok := lookupChild(entry, key); ok {
				if keys == nil {
					keys = PathKeys{}
				}
				keys[name] = append(keys[name], PathKey{Leaf: leaf, Own: true, Seg: seg})
			}
			continue
		}
		if lit := litKeyAt(entry, segs[seg], seg, j, n); lit != nil {
			lit.Own = true
			lits = append(lits, *lit)
		}
	}
	return keys, lits
}

// OwnStarKey reports whether the last of segs, the path of a group bound
// to yangPath, a list, is the list's key segment followed by one '*'
// ("system.mport.1*", "system.mport.{{ id }}*"), after the list's name
// (and, for a list with several keys, a segment for each key before the
// last, none with a formatter: "two.1.x*", #794): the group saves a list
// of records at the key, so the map there is the list's entries keyed by
// those segments, each of which is a list, not one entry (#752). It
// returns the last key leaf's name.
func (v *Validator) OwnStarKey(yangPath string, segs []string) (string, bool) {
	n := len(segs)
	if n < 2 {
		return "", false
	}
	last := segs[n-1]
	key := strings.TrimSuffix(last, "*")
	if key == last || strings.HasSuffix(key, "*") || key == "" || key == "_" {
		return "", false
	}
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil || !entry.IsList() {
		return "", false
	}
	k := keyNames(entry)
	nk := len(k)
	if nk == 0 || n < nk+1 || strings.TrimRight(segs[n-1-nk], "*") != entry.Name {
		return "", false
	}
	if strings.Contains(key, "{{") && !OneVarSeg(key) {
		return "", false
	}
	// The keys before the last, for a list with several (two.1.x*,
	// #794): a segment each, literal or one variable, its formatters
	// included (two.{{ a | upper }}.x*, #803: the key is the formatted
	// value, never compared with a key leaf).
	for _, s := range segs[n-nk : n-1] {
		if s == "" || s == "_" || strings.Contains(s, "*") || (strings.Contains(s, "{{") && !OneVarSeg(s)) {
			return "", false
		}
	}
	return k[nk-1], true
}

// OneVarSeg reports whether seg is one variable, with or without
// formatters ("{{ a }}", "{{ a | upper }}"), and nothing else: one key in
// the output, whatever its value (#803).
func OneVarSeg(seg string) bool {
	s := strings.TrimSpace(seg)
	if !strings.HasPrefix(s, "{{") || !strings.HasSuffix(s, "}}") || strings.Count(s, "{{") != 1 || strings.Count(s, "}}") != 1 {
		return false
	}
	name, _, _ := strings.Cut(strings.TrimSpace(s[2:len(s)-2]), "|")
	name = strings.TrimSpace(name)
	return name != "" && !strings.ContainsAny(name, " \t")
}

// OwnStarLit is, for segs whose last segment is a literal key of the
// list yangPath names followed by one '*' (OwnStarKey: "ent.e1*"), that
// segment as a literal at the list's own key: each record the group saves
// in the list at that key is keyed by it in the output, as one at
// "ent.e1" is (#785). ok is false for any other path, a dynamic last
// segment's included.
func (v *Validator) OwnStarLit(yangPath string, segs []string) (PathLit, bool) {
	key, ok := v.OwnStarKey(yangPath, segs)
	if !ok {
		return PathLit{}, false
	}
	n := len(segs)
	val := strings.TrimSuffix(segs[n-1], "*")
	if strings.Contains(val, "{{") {
		return PathLit{}, false
	}
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil {
		return PathLit{}, false
	}
	leaf, ok := lookupChild(entry, key)
	if !ok || leaf == nil {
		return PathLit{}, false
	}
	// For a list with several keys, the check of the map (mergedKeys)
	// compares no key leaf: the records' check compares it (#794).
	return PathLit{Leaf: leaf, Own: true, Seg: n - 1, Value: val, Star: len(keyNames(entry)) == 1}, true
}

// exactVarPlan is PathVarPlan where the path matches the schema exactly
// (ok), else not ok.
func (v *Validator) exactVarPlan(yangPath string, segs []string) (PathKeys, bool) {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil {
		return nil, false
	}
	names := make([]string, len(segs))
	for i, s := range segs {
		names[i] = strings.TrimRight(s, "*")
	}
	var out PathKeys
	i := len(names) - 1
	for e := entry; e != nil && e.Parent != nil && i >= 0; e = e.Parent {
		if e.IsChoice() || e.IsCase() {
			continue
		}
		switch {
		case e.IsList() && keySegs(e, names, i) > 0:
			k := keyNames(e)
			n := keySegs(e, names, i)
			if n == len(k) {
				for j, key := range k {
					seg := i - n + 1 + j
					if name := wholeVar(names[seg]); name != "" {
						if leaf, ok := lookupChild(e, key); ok {
							if out == nil {
								out = PathKeys{}
							}
							out[name] = append(out[name], PathKey{Leaf: leaf, Own: e == entry, Seg: seg})
						}
					}
				}
			}
			i -= n + 1
		case names[i] == e.Name && (!e.IsList() || e == entry):
			i--
		default:
			return nil, false
		}
	}
	// Segments left above the module's top node are a non-schema prefix
	// (x.top.ent.e0.cfg): the path below them matches the schema (#785).
	return out, true
}

// PathSeg is one segment of the path a record was saved at in the output
// (RecordOptions.PathOf): the key as the output has it, and its formatter
// ("*" or "**", or "") apart, so a key whose value holds a "*" is never
// read as a formatter.
type PathSeg struct {
	Key, Marker string
}

// pathNamesNode reports whether segs, the path a record was saved at,
// names the node at yangPath exactly, as exactVarPlan matches a path
// bottom-up, but on keys as the output has them: a container's segment
// is its name with no "*" (which makes the output's value there a list,
// not the container; "**" keeps it a dict), a list's segment its name
// and its key segments, none with a "*" (a list there, not the keyed
// map gottp saves a list's entries as, #713), and the
// path reaches the module's top node (segments left above it are a
// non-schema prefix, #785; a path that runs out below it saves the
// record elsewhere in the output). Any key value fills a list's key
// segment.
func (v *Validator) pathNamesNode(yangPath string, segs []PathSeg) bool {
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil {
		return false
	}
	names := make([]string, len(segs))
	for i, s := range segs {
		names[i] = s.Key
	}
	i := len(names) - 1
	e := entry
	for ; e != nil && e.Parent != nil; e = e.Parent {
		if e.IsChoice() || e.IsCase() {
			continue
		}
		if i < 0 {
			return false
		}
		switch {
		case e.IsList() && keySegs(e, names, i) > 0:
			n := keySegs(e, names, i)
			for _, s := range segs[i-n : i+1] {
				if s.Marker == "*" {
					return false
				}
			}
			i -= n + 1
		case names[i] == e.Name && e.IsList() && e == entry:
			i--
		case names[i] == e.Name && !e.IsList() && segs[i].Marker != "*":
			i--
		default:
			return false
		}
	}
	return e != nil
}

// keySegs is the number of key segments of the list e that end at
// index i of the path names (formatters dropped), whose list name's
// segment comes before them: all of its keys, one segment each in the
// order of its key statement (two.{{ a }}.{{ c }} for key "a c", #744),
// or else one segment (a list with one key, or a list with several keys
// keyed by one segment, which fills none of them); 0 when the path
// doesn't take e's name and key segments there.
func keySegs(e *yang.Entry, names []string, i int) int {
	if k := len(keyNames(e)); k > 1 && i >= k && names[i-k] == e.Name && !slices.Contains(names[i-k+1:i+1], "_") {
		return k
	}
	if i >= 1 && names[i-1] == e.Name {
		return 1
	}
	return 0
}

// keyValue is the value a key string s of the output stands for, as a
// leaf of yangType, read with the validator's lexical rules (RFC 7950
// 9.2.1, 9.3.1): an integer type's s with an optional sign and decimal
// digits as that integer, a decimal64's s as itself (which the validator
// takes in decimal64's lexical form only, compared exactly), a boolean's
// "true" or "false", and s itself for any other type or when it doesn't
// read as one (which the type check then reports). A union takes its
// first member type that s reads as and accepts.
func (v *Validator) keyValue(s string, yangType *yang.YangType, entry *yang.Entry) interface{} {
	if yangType == nil {
		return s
	}
	switch yangType.Kind {
	case yang.Yint8, yang.Yint16, yang.Yint32, yang.Yint64, yang.Yuint8, yang.Yuint16, yang.Yuint32, yang.Yuint64:
		if integerLexical(s) {
			if n, ok := new(big.Int).SetString(strings.TrimPrefix(s, "+"), 10); ok {
				switch {
				case n.IsInt64():
					return n.Int64()
				case n.IsUint64():
					return n.Uint64()
				}
				return n
			}
		}
	case yang.Ybool:
		switch s {
		case "true":
			return true
		case "false":
			return false
		}
	case yang.Yunion:
		for _, m := range yangType.Type {
			if val := v.keyValue(s, m, entry); v.validateValueType(val, m, entry, false) {
				return val
			}
		}
	}
	return s
}

// leafKeyValue is keyValue for the leaf entry (a leafref's target type).
func (v *Validator) leafKeyValue(s string, leaf *yang.Entry) interface{} {
	typ, typEntry := v.effectiveType(leaf)
	return v.keyValue(s, typ, typEntry)
}

// keyCheck is a path value of a record checked against the key leaf of a
// list above the record's node (checkKeys): the variable that captured
// it, the leaf, and the value read as the leaf's type.
type keyCheck struct {
	name  string
	leaf  *yang.Entry
	value interface{}
}

// pathVarRecord returns rec, the record of item item, as it is validated:
// each path value put back (RecordOptions.PathVar) read as the key it is
// in the output (keyValue). One the path places at keys (PathKeys) is
// checked against each list above the node's key leaf (keyChecks,
// checkKeys), and is the bound list's key leaf when its segment is that
// list's key: kept as the record's field when named as the key, else set
// as the key leaf (renamed) unless the record holds the key leaf already
// (with another value, the variable stays as it is: not a field the node
// defines). A path value at no bound list key is taken out of the record.
// It is a copy, or rec when nothing changes.
func (w *walker) pathVarRecord(item int, rec map[string]interface{}, entry *yang.Entry) map[string]interface{} {
	if w.pathVar == nil || entry == nil {
		return rec
	}
	var out map[string]interface{}
	edit := func() {
		if out == nil {
			out = make(map[string]interface{}, len(rec))
			for k, x := range rec {
				out[k] = x
			}
		}
	}
	names := make([]string, 0, len(rec))
	for name := range rec {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		val := rec[name]
		if !w.pathVar(rec, name) {
			w.heldOwnKey(item, rec, name, edit, &out)
			continue
		}
		switch val.(type) {
		case map[string]interface{}, []interface{}, nil:
			continue
		}
		str := call.Str(val)
		if pks := w.pathKeys[name]; len(pks) > 0 {
			var ownKey *yang.Entry
			for _, pk := range pks {
				if pk.Own {
					ownKey = pk.Leaf
					continue
				}
				if w.keyChecks == nil {
					w.keyChecks = map[int][]keyCheck{}
				}
				w.keyChecks[item] = append(w.keyChecks[item], keyCheck{name: name, leaf: pk.Leaf, value: w.v.leafKeyValue(str, pk.Leaf)})
			}
			if ownKey == nil {
				edit()
				delete(out, name)
				continue
			}
			kv := w.v.leafKeyValue(str, ownKey)
			key := ownKey.Name
			if key == name {
				if !sameScalar(kv, val) {
					edit()
					out[name] = kv
				}
				continue
			}
			if own, has := rec[key]; has {
				// The record holds its key leaf: the variable's value
				// is the entry's key in the output, not a field. The
				// two are compared as values of the key leaf's type
				// (sameKey), whatever the variable is called (#758):
				// a disagreement is reported at the line that
				// captured the key leaf (checkLits), and a key that
				// fails its leaf where the variable was captured
				// (checkKeys). A held value that fails the leaf is
				// reported by its own check.
				edit()
				delete(out, name)
				w.heldKeyDiffers(item, rec, entry, ownKey, name, own, str, kv)
				continue
			}
			edit()
			delete(out, name)
			out[key] = kv
			if w.renamed == nil {
				w.renamed = map[int]map[string]string{}
			}
			if w.renamed[item] == nil {
				w.renamed[item] = map[string]string{}
			}
			w.renamed[item][key] = name
			continue
		}
		leaf, ok := lookupChild(entry, name)
		if !ok || leaf.Type == nil {
			continue
		}
		if kv := w.v.leafKeyValue(str, leaf); !sameScalar(kv, val) {
			edit()
			out[name] = kv
		}
	}
	if out == nil {
		return rec
	}
	w.noteCopy(out, rec)
	return out
}

// heldKeyDiffers notes, for the record rec (item item) of the list
// entry that holds its key leaf ownKey as own while the path variable
// name keys it as str (kv read as the leaf's type), a key that fails the
// leaf (keyChecks, at the variable's line), and else a held value that
// disagrees with it, both valid values of the leaf (litDiffers, at the
// key leaf's line).
func (w *walker) heldKeyDiffers(item int, rec map[string]interface{}, entry, ownKey *yang.Entry, name string, own interface{}, str string, kv interface{}) {
	switch own.(type) {
	case map[string]interface{}, []interface{}, nil:
		return // reported as the field it is
	}
	if !w.v.keyValid(str, ownKey) {
		if w.keyChecks == nil {
			w.keyChecks = map[int][]keyCheck{}
		}
		w.keyChecks[item] = append(w.keyChecks[item], keyCheck{name: name, leaf: ownKey, value: kv})
		return
	}
	held := call.Str(own)
	if same, ok := w.v.sameKey(held, str, ownKey); ok && !same {
		if w.litDiffers == nil {
			w.litDiffers = map[int][]litDiff{}
		}
		w.litDiffers[item] = append(w.litDiffers[item], litDiff{key: ownKey.Name, value: held, lit: str, rec: rec, entry: entry})
	}
}

// heldOwnKey sets the bound list's key leaf of the record rec (item
// item) from the path value of the variable name, when the record holds
// name as a field of the output rather than as that value put back
// (RecordOptions.HeldPathValue), the path places name at the bound
// list's own key under another name, and the record holds no such key
// leaf: the record is the entry at that key in the output. name stays,
// a field of the output (#732).
func (w *walker) heldOwnKey(item int, rec map[string]interface{}, name string, edit func(), out *map[string]interface{}) {
	if w.heldPath == nil {
		return
	}
	var ownKey *yang.Entry
	for _, pk := range w.pathKeys[name] {
		if pk.Own {
			ownKey = pk.Leaf
		}
	}
	if ownKey == nil || ownKey.Name == name {
		return
	}
	if _, has := rec[ownKey.Name]; has {
		return
	}
	val, ok := w.heldPath(rec, name)
	if !ok {
		return
	}
	switch val.(type) {
	case map[string]interface{}, []interface{}, nil:
		return
	}
	edit()
	(*out)[ownKey.Name] = w.v.leafKeyValue(call.Str(val), ownKey)
	if w.renamed == nil {
		w.renamed = map[int]map[string]string{}
	}
	if w.renamed[item] == nil {
		w.renamed[item] = map[string]string{}
	}
	w.renamed[item][ownKey.Name] = name
}

// checkKeys checks the path values of the record of item item (s its
// scope) that the path places at the key of a list above the node
// (pathVarRecord) against that key leaf, as the key's own field, located
// where the variable was captured.
func (w *walker) checkKeys(item int, s scope) {
	for _, kc := range w.keyChecks[item] {
		data := map[string]interface{}{kc.leaf.Name: kc.value}
		ks := s
		ks.locAs = kc.name
		ks.schema, ks.holder = kc.leaf.Parent, data
		depth := len(w.anc)
		w.anc = append(w.anc, data)
		ne, nw := len(w.res.Errors), len(w.res.Warnings)
		w.validateFieldTypes(data, []string{kc.leaf.Name}, kc.leaf.Parent, ks)
		w.validateConstraints(data, []string{kc.leaf.Name}, kc.leaf.Parent, ks)
		w.anc = w.anc[:depth]
		// A finding the record's own check made already, word for word
		// at the same line (a held key leaf that fails the leaf as the
		// key does), is not repeated.
		w.res.Errors = append(w.res.Errors[:ne], dropRepeats(w.res.Errors[:ne], w.res.Errors[ne:])...)
		w.res.Warnings = append(w.res.Warnings[:nw], dropRepeats(w.res.Warnings[:nw], w.res.Warnings[nw:])...)
	}
}

// dropRepeats is added without the findings that one of had already
// has, same field, message and line.
func dropRepeats(had, added []*ValidationError) []*ValidationError {
	var out []*ValidationError
	for _, a := range added {
		dup := false
		for _, h := range had {
			if h.Field == a.Field && h.Message == a.Message && h.Input == a.Input && h.Line == a.Line {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, a)
		}
	}
	return out
}

// countable reports whether every entry of ks is an object, so that the
// map's keys count the list's entries: an entry that is a list of records
// (saved at its key by a path ending in '*') may hold several entries, or
// none (#752).
func (ks *keyedSet) countable() bool {
	return ks.objects() == len(ks.values)
}

// objects is the number of entries of ks that are objects: at least that
// many entries, whatever the others hold, so more of them than
// max-elements is certain (#776 review).
func (ks *keyedSet) objects() int {
	n := 0
	for _, v := range ks.values {
		if _, ok := v.(map[string]interface{}); ok {
			n++
		}
	}
	return n
}

// ValidateDynamicEntries checks a map a dynamic path segment of a group
// bound to the list yangPath made, as the list's entries keyed by the
// variable (keyedEntries): their keys and unique constraints, and that
// each is one entry, not a list of records. The entries' own fields are
// the group's records', which ValidateRecordsWith checks. Findings are
// located in the entries (o.LocateIn), or have no line (#713).
//
// container is the data node that holds the map (the parent group's
// record, under a bound parent), which the findings are about, as a
// parent's check of the map's entries finds them: the parent's copy is
// then dropped (DedupeResults), and this check's kept.
//
// outKey is the map's key in container, which names the list in the
// findings, as the output does. The entries are counted against the list's min-elements and
// max-elements (#732), at no line: no one line holds a count. Too many is
// an error; too few is one unless split says why the map may not hold
// every entry of the list instance, which the warning then says.
func (v *Validator) ValidateDynamicEntries(holder, container map[string]interface{}, yangPath, groupName, outKey, split string, o RecordOptions) *ValidationResult {
	w := v.newWalker(yangPath, groupName, o)
	entry, err := v.moduleSet.FindSchemaByPath(yangPath)
	if err != nil || entry == nil || !entry.IsList() {
		return w.res
	}
	parent := yangPath
	if i := strings.LastIndex(yangPath, "/"); i >= 0 {
		parent = yangPath[:i]
	}
	s := scope{path: parent, index: -1, item: -1, holder: container}
	for p := entry.Parent; p != nil; p = p.Parent {
		if !p.IsChoice() && !p.IsCase() {
			s.schema = p
			break
		}
	}
	ks, ok := w.keyedMap(holder, entry)
	if !ok {
		// A key no path segment noted (an unbound group's entry beside
		// the bound one): the map can't be read as the list's entries
		// whole, so nothing is counted, but an entry a segment did key
		// that holds a list of records is still one (#752, #794).
		for _, a := range w.notedArrays(holder, entry) {
			es := s
			es.ent, es.entWhole = firstMap(a.val), true
			es.noLine = es.ent == nil
			w.fail(es, outKey, fmt.Sprintf("Field '%s' entry '%s' has %s, expected an object", outKey, a.label, jsonKind(a.val)))
			w.res.Errors[len(w.res.Errors)-1].entries = []string{a.label}
			w.mergedKeys(s, entry, holder, a.val, a.label, a.segs, a.ops)
		}
		return w.res
	}
	var entries []map[string]interface{}
	var indices []int
	for i, val := range ks.values {
		if m, ok := val.(map[string]interface{}); ok {
			entries = append(entries, m)
			indices = append(indices, i)
			continue
		}
		es := s
		es.ent, es.entWhole = firstMap(val), true
		es.noLine = es.ent == nil
		w.fail(es, outKey, fmt.Sprintf("Field '%s' entry '%s' has %s, expected an object", outKey, ks.labels[i], jsonKind(val)))
		w.res.Errors[len(w.res.Errors)-1].entries = []string{ks.labels[i]}
		var segs []string
		var ops []bool
		if i < len(ks.segs) && i < len(ks.opaque) {
			segs, ops = ks.segs[i], ks.opaque[i]
		}
		w.mergedKeys(s, entry, holder, val, ks.labels[i], segs, ops)
		if w.starKey {
			w.recordRepeats(ks, i, outKey, entry, s)
		}
	}
	w.keyed = ks
	w.checkUnique(s, outKey, entry, entries, indices, false)
	w.keyed = nil
	if w.starKey && len(entries) < len(ks.values) {
		w.checkUniqueAcross(ks, outKey, entry, s, false)
	}
	if p := v.props(entry); !p.skip && entry.ListAttr != nil && (ks.countable() || uint64(ks.objects()) > p.max) {
		// An entry that is not an object is reported above, and the
		// entries can't be counted then (a wrong count is worse than
		// none, #752), unless the objects alone are too many.
		cs := s
		cs.noLine = true
		n := len(ks.values)
		if !ks.countable() {
			n = ks.objects()
		}
		if uint64(n) > p.max {
			msg := countMessage(outKey, n, "more", "max-elements", p.max)
			if !ks.countable() {
				msg = atLeastMessage(outKey, n, p.max)
			}
			w.fail(cs, outKey, msg)
			w.res.Errors[len(w.res.Errors)-1].count = true
		}
		if uint64(n) < p.min {
			msg := countMessage(outKey, n, "fewer", "min-elements", p.min)
			if split == "" {
				w.fail(cs, outKey, msg)
				w.res.Errors[len(w.res.Errors)-1].count = true
			} else {
				w.warn(cs, outKey, msg+"; "+split+", so the list may have more entries elsewhere", false)
				w.res.Warnings[len(w.res.Warnings)-1].count = true
			}
		}
	}
	w.finishDupWarnings()
	w.res.Warnings = dedupeOnce(w.res.Warnings)
	return w.res
}

// recordRepeats checks the records entry i of ks holds, a list of
// records saved at the entry's keys (recordEntries), for repeats of one
// another's keys and unique values, as checkRecordEntries does for a
// parent's check of the map (#827): the group whose map it is says so
// too, with no bound parent. Their fields are the records' own check's.
func (w *walker) recordRepeats(ks *keyedSet, i int, name string, entry *yang.Entry, s scope) {
	rs := w.recordEntries(ks, i, entry)
	if rs == nil || len(rs.values) < 2 {
		return
	}
	entries := make([]map[string]interface{}, len(rs.values))
	indices := make([]int, len(rs.values))
	for j, v := range rs.values {
		entries[j], indices[j] = v.(map[string]interface{}), j
	}
	keyed := w.keyed
	w.keyed = rs
	w.checkUnique(s, name, entry, entries, indices, false)
	w.keyed = keyed
}

// mergedKeys reports, for val, the records a list holds at the key k of a
// map whose keys are the list entry's keys (several records saved at one
// key, #748), each record whose key leaf holds another value than k,
// both read as the leaf's type (sameKey): the output keys them all by k.
// Each is at the line that captured the key leaf, or none. A value not of
// the leaf's type is reported by its record's own check. A list of
// several keys has its entry at the segments segs, one per key, each
// compared with its own key leaf (#873), for a record no bound group saved
// (RecordOptions.BoundRecord: a bound one is its records' check's, #740),
// but for a formatted segment's text (ops, #803: no value of the leaf).
func (w *walker) mergedKeys(s scope, entry *yang.Entry, holder map[string]interface{}, val interface{}, k string, segs []string, ops []bool) {
	l, ok := val.([]interface{})
	keys := keyNames(entry)
	if ok && len(keys) > 1 && len(segs) == len(keys) && len(ops) == len(keys) {
		w.mergedMulti(s, entry, l, k, keys, segs, ops)
		return
	}
	if !ok || len(keys) != 1 {
		return
	}
	if _, vals, ok := w.dynKeys(holder); ok {
		if _, opaque := vals[k].(OpaqueKey); opaque {
			return // no value of the key leaf (#803)
		}
	}
	leaf, ok := lookupChild(entry, keys[0])
	if !ok {
		return
	}
	for _, x := range l {
		m, ok := x.(map[string]interface{})
		if !ok {
			continue
		}
		own, has := m[keys[0]]
		if !has {
			continue
		}
		switch own.(type) {
		case map[string]interface{}, []interface{}, nil:
			continue
		}
		if same, ok := w.v.sameKey(call.Str(own), k, leaf); ok && !same {
			ds := s
			ds.schema, ds.holder, ds.ent, ds.entPath, ds.noLine = entry, m, m, nil, false
			w.fail(ds, keys[0], litDiffMessage(keys[0], call.Str(own), k))
			e := w.res.Errors[len(w.res.Errors)-1]
			e.entries, e.merged = []string{k}, true
		}
	}
}

// mergedMulti is mergedKeys for a list of several keys, its records in l
// at the entry label, keyed by the segments segs (#873).
func (w *walker) mergedMulti(s scope, entry *yang.Entry, l []interface{}, label string, keys, segs []string, ops []bool) {
	leaves := make([]*yang.Entry, len(keys))
	for j, name := range keys {
		leaf, ok := lookupChild(entry, name)
		if !ok {
			return
		}
		leaves[j] = leaf
	}
	for _, x := range l {
		m, ok := x.(map[string]interface{})
		if !ok || w.boundRec == nil || w.boundRec(m) {
			continue // its records' check compares its keys
		}
		for j, leaf := range leaves {
			if ops[j] {
				continue
			}
			own, has := m[leaf.Name]
			if !has {
				continue
			}
			switch own.(type) {
			case map[string]interface{}, []interface{}, nil:
				continue
			}
			if same, ok := w.v.sameKey(call.Str(own), segs[j], leaf); ok && !same {
				ds := s
				ds.schema, ds.holder, ds.ent, ds.entPath, ds.noLine = entry, m, m, nil, false
				w.fail(ds, leaf.Name, litDiffMessage(leaf.Name, call.Str(own), segs[j]))
				e := w.res.Errors[len(w.res.Errors)-1]
				e.entries, e.merged = []string{label}, true
			}
		}
	}
}

// keyedSet is the entries of a map a dynamic path segment made, in key
// order: each value with its key leaf set (values), the entry's own map
// in the data, which its findings are located in (origs; nil for a value
// that is no map), and its key (labels).
type keyedSet struct {
	values []interface{}
	origs  []map[string]interface{}
	labels []string
	// diffs holds, by index, the key leaves of an entry that disagree
	// with the segment keying it, and badKeys the keys of an entry that
	// fail their key leaf while the entry holds that leaf (litEntry,
	// #740, #759).
	diffs   map[int][]keyDiff
	badKeys map[int][]keyDiff
	// segs and lits are, by index, the segments keying the entry, one
	// per key in the order of the key statement, and whether each is a
	// literal one (LitKey): the keys a list of records saved there is put
	// back with (recordEntries, #808).
	segs [][]string
	lits [][]bool
	// opaque is, by index, whether each segment is a variable with a
	// formatter, written as it is (OpaqueKey): never a key leaf's value
	// (#811), so a record there isn't given it (#808 review).
	opaque [][]bool
	// nulls holds the maps read whose stray '_' key a '_' segment of a
	// path made (RecordOptions.NullKey): no entry, but a field the check
	// of the list's parent reports with the path's message (#827).
	nulls []map[string]interface{}
}

// pathNull reports whether key k of m, a map read as a list's entries, is
// the stray '_' a '_' segment of a group's path made where the element
// before it didn't exist yet (RecordOptions.NullKey): not one of the
// list's entries (#827).
func (w *walker) pathNull(m map[string]interface{}, k string) bool {
	return k == "_" && w.nullKey != nil && w.nullKey(m) != ""
}

// recordEntries is, for entry i of ks that is a list of records saved at
// its keys (a path ending in a key and '*', #752), those records read as
// the list's entries, keyed by the same segments (#808): each with its key
// leaves set from the keys, or, when it holds one, as it is, compared with
// its key as keyedEntries does (litEntry). The output keys every record
// by those keys, so each is checked as the entry would be: its leaves,
// its key leaves against the segments, and, the records keyed alike,
// their repeats. nil when entry i is no list or holds no record, or its
// keys aren't all known (a level above the last that isn't a map).
func (w *walker) recordEntries(ks *keyedSet, i int, entry *yang.Entry) *keyedSet {
	l, ok := ks.values[i].([]interface{})
	keys := keyNames(entry)
	if !ok || i >= len(ks.segs) || len(ks.segs[i]) != len(keys) || i >= len(ks.opaque) {
		return nil
	}
	leaves := make([]*yang.Entry, len(keys))
	for j, k := range keys {
		leaf, ok := lookupChild(entry, k)
		if !ok {
			return nil
		}
		leaves[j] = leaf
	}
	rs := &keyedSet{}
	for _, x := range l {
		e, ok := x.(map[string]interface{})
		if !ok {
			continue // its own finding (the record's check) or none
		}
		n := len(rs.values)
		rs.origs = append(rs.origs, e)
		rs.labels = append(rs.labels, ks.labels[i])
		rs.segs = append(rs.segs, ks.segs[i])
		rs.lits = append(rs.lits, ks.lits[i])
		rs.opaque = append(rs.opaque, ks.opaque[i])
		var c map[string]interface{}
		var opaque []string
		for j, leaf := range leaves {
			seg := ks.segs[i][j]
			if ks.opaque[i][j] {
				// A formatted segment (#811): the output keys the record,
				// but by no key leaf's value; the leaf is there, never
				// put back or checked (opaqueKeys).
				if _, has := e[leaf.Name]; !has {
					if c == nil {
						c = make(map[string]interface{}, len(e)+len(leaves))
						for f, x := range e {
							c[f] = x
						}
					}
					opaque = append(opaque, leaf.Name)
				}
				continue
			}
			if own, has := e[leaf.Name]; has {
				w.litEntry(rs, n, own, seg, leaf, ks.lits[i][j])
				continue
			}
			if c == nil {
				c = make(map[string]interface{}, len(e)+len(leaves))
				for f, x := range e {
					c[f] = x
				}
			}
			c[leaf.Name] = w.v.leafKeyValue(seg, leaf)
		}
		if c == nil {
			rs.values = append(rs.values, e)
			continue
		}
		w.noteCopy(c, e)
		if len(opaque) > 0 {
			if w.opaqueKeys == nil {
				w.opaqueKeys = map[uintptr][]string{}
			}
			w.opaqueKeys[mapPtr(c)] = opaque
		}
		rs.values = append(rs.values, c)
	}
	if len(rs.values) == 0 {
		return nil
	}
	return rs
}

// opaqueCopy is a copy of c (e, or a copy of it with keys put back),
// standing for the entry e, whose key leaves keys a formatted segment's
// text keys it by in the output (opaqueKeys): present, with no value to
// check (#873).
func (w *walker) opaqueCopy(c, e map[string]interface{}, keys []string) map[string]interface{} {
	out := make(map[string]interface{}, len(c))
	for f, x := range c {
		out[f] = x
	}
	w.noteCopy(out, e)
	if w.opaqueKeys == nil {
		w.opaqueKeys = map[uintptr][]string{}
	}
	w.opaqueKeys[mapPtr(out)] = keys
	return out
}

// keyTuple is entry i of ks (data) as the list's key constraint judges
// it: an entry whose key leaf disagrees with its key is keyed in the
// output by the key, so it repeats another by its key, not by the value
// it holds (#772 review F1).
func (w *walker) keyTuple(ks *keyedSet, i int, data map[string]interface{}, entry *yang.Entry) map[string]interface{} {
	if ks == nil || len(ks.diffs[i]) == 0 {
		return data
	}
	out := make(map[string]interface{}, len(data))
	for k, x := range data {
		out[k] = x
	}
	for _, d := range ks.diffs[i] {
		if leaf, ok := lookupChild(entry, d.leaf); ok {
			out[d.leaf] = w.v.leafKeyValue(d.seg, leaf)
		}
	}
	return out
}

// keyDiff is a key leaf (leaf) of an entry, the value it holds (held),
// and the segment's key that keys the entry there in the output (seg).
type keyDiff struct {
	leaf, held, seg string
}

// keyedMap reports whether m, the value of the list node entry, is a map
// the groups' path segments made at the list (RecordOptions.DynamicKeys),
// one level per key in the order of entry's key statement, and if so
// returns its entries (keyedEntries, keyedMulti). It is how every check
// reads a keyed list's map: a bound group's own map, a bound parent's
// record, the check of a dict's siblings.
func (w *walker) keyedMap(m map[string]interface{}, entry *yang.Entry) (*keyedSet, bool) {
	if ks, ok := w.keyedEntries(m, entry); ok {
		return ks, true
	}
	return w.keyedMulti(m, entry)
}

// keyedEntries reports whether m, the value of the list node entry, is a
// map a path segment made (RecordOptions.DynamicKeys) noted under
// entry's one key, and if so returns its entries, each with its key leaf
// set to the map key read as the leaf's type, or, when it holds the key
// leaf, as it is (its own value is checked). An entry holding the key
// leaf is compared with its key as values of the leaf's type (sameKey,
// #759): one that disagrees, or whose key fails the leaf, is still the
// list's entry, and that is reported (litEntry, checkLitEntry). Any value
// that is not a map is returned as is.
func (w *walker) keyedEntries(m map[string]interface{}, entry *yang.Entry) (*keyedSet, bool) {
	if w.dynKeys == nil || !entry.IsList() {
		return nil, false
	}
	keys := keyNames(entry)
	if len(keys) != 1 {
		return nil, false
	}
	name, vals, ok := w.dynKeys(m)
	if ok && name != keys[0] && w.otherList(m, entry) {
		// Named by a bound path for another list (#808): this list's
		// entries all the same, by its own key.
		name = keys[0]
	}
	if !ok || name != keys[0] {
		return nil, false
	}
	leaf, ok := lookupChild(entry, name)
	if !ok {
		return nil, false
	}
	mk := make([]string, 0, len(m))
	var nulls []map[string]interface{}
	for k := range m {
		if _, ok := vals[k]; !ok {
			if w.pathNull(m, k) {
				nulls = append(nulls, m)
				continue
			}
			return nil, false // a key no dynamic segment made
		}
		mk = append(mk, k)
	}
	sort.Strings(mk)
	ks := &keyedSet{nulls: nulls}
	for _, k := range mk {
		e, ok := m[k].(map[string]interface{})
		ks.origs = append(ks.origs, e)
		ks.labels = append(ks.labels, k)
		_, lit := vals[k].(LitKey)
		_, op := vals[k].(OpaqueKey)
		ks.segs = append(ks.segs, []string{k})
		ks.lits = append(ks.lits, []bool{lit})
		ks.opaque = append(ks.opaque, []bool{op})
		if !ok {
			ks.values = append(ks.values, m[k])
			continue
		}
		if _, has := e[name]; op && !has {
			// A formatted segment's text (#803): the output keys the
			// entry, but by no key leaf's value; the leaf is there,
			// never put back or checked (opaqueKeys, #873).
			ks.values = append(ks.values, w.opaqueCopy(e, e, []string{name}))
			continue
		}
		if own, has := e[name]; has {
			// The entry holds its key leaf: its own value is checked,
			// and compared with the key (a formatted segment's text is
			// never compared).
			if !op {
				w.litEntry(ks, len(ks.values), own, k, leaf, lit)
			}
			ks.values = append(ks.values, e)
			continue
		}
		c := make(map[string]interface{}, len(e)+1)
		for f, x := range e {
			c[f] = x
		}
		c[name] = w.v.leafKeyValue(k, leaf)
		w.noteCopy(c, e)
		ks.values = append(ks.values, c)
	}
	return ks, true
}

// otherList reports whether m, a DynamicKeys map, was named by a bound
// path for a list other than entry (RecordOptions.DynamicKeyList): the
// template binds the path to two lists (#808).
func (w *walker) otherList(m map[string]interface{}, entry *yang.Entry) bool {
	if w.dynList == nil {
		return false
	}
	id := w.dynList(m)
	return id != 0 && id != entryID(entry)
}

// keyedMulti is keyedEntries for a list entry with several keys (#744):
// m is the map its path's first key segment made, each of whose values is
// the map the next key segment made, and so on, one level per key in the
// order of the key statement (two.{{ a }}.{{ c }} for key "a c"), each
// level a map the runtime noted as keyed by that key leaf
// (RecordOptions.DynamicKeys). Its entries are the values at the last
// level, each with its key leaves set from its keys, read as the leaves'
// types, or, when it holds one, as it is; each is labeled by its keys,
// joined with "." as the output's path is. A value above the last level
// that is not a map is returned as is, an entry where the next level's
// map should be. A key no segment made at a level makes m no such map. A
// key leaf an entry holds is compared with its key at that level as
// keyedEntries does.
func (w *walker) keyedMulti(m map[string]interface{}, entry *yang.Entry) (*keyedSet, bool) {
	keys := keyNames(entry)
	if w.dynKeys == nil || len(keys) < 2 {
		return nil, false
	}
	leaves := make([]*yang.Entry, len(keys))
	for j, k := range keys {
		leaf, ok := lookupChild(entry, k)
		if !ok {
			return nil, false
		}
		leaves[j] = leaf
	}
	ks := &keyedSet{}
	var walk func(m map[string]interface{}, depth int, path []string, lits, ops []bool) bool
	walk = func(m map[string]interface{}, depth int, path []string, lits, ops []bool) bool {
		name, vals, ok := w.dynKeys(m)
		if ok && name != keys[depth] && w.otherList(m, entry) {
			// Named by a bound path for another list (#808, #827):
			// this list's level all the same, by its own key.
			name = keys[depth]
		}
		if !ok || name != keys[depth] {
			return false
		}
		mk := make([]string, 0, len(m))
		for k := range m {
			if _, ok := vals[k]; !ok {
				if w.pathNull(m, k) {
					ks.nulls = append(ks.nulls, m)
					continue
				}
				return false // a key no segment made
			}
			mk = append(mk, k)
		}
		sort.Strings(mk)
		for _, k := range mk {
			at := append(slices.Clip(path), k)
			_, lit := vals[k].(LitKey)
			lits := append(slices.Clip(lits), lit)
			_, op := vals[k].(OpaqueKey)
			ops := append(slices.Clip(ops), op)
			v := m[k]
			e, isMap := v.(map[string]interface{})
			if isMap && depth < len(keys)-1 {
				if !walk(e, depth+1, at, lits, ops) {
					return false
				}
				continue
			}
			ks.origs = append(ks.origs, e)
			ks.labels = append(ks.labels, strings.Join(at, "."))
			ks.segs = append(ks.segs, at)
			ks.lits = append(ks.lits, lits)
			ks.opaque = append(ks.opaque, ops)
			if !isMap || depth < len(keys)-1 {
				ks.values = append(ks.values, v)
				continue
			}
			var c map[string]interface{}
			var opaque []string
			for j, leaf := range leaves {
				if own, has := e[leaf.Name]; has {
					if !ops[j] {
						w.litEntry(ks, len(ks.values), own, at[j], leaf, lits[j])
					}
					continue
				}
				if ops[j] {
					// A formatted segment's text (#803): never put back
					// or checked (opaqueKeys, #873).
					opaque = append(opaque, leaf.Name)
					continue
				}
				if c == nil {
					c = make(map[string]interface{}, len(e)+len(leaves))
					for f, x := range e {
						c[f] = x
					}
				}
				c[leaf.Name] = w.v.leafKeyValue(at[j], leaf)
			}
			if len(opaque) > 0 {
				if c == nil {
					c = e
				}
				ks.values = append(ks.values, w.opaqueCopy(c, e, opaque))
				continue
			}
			if c == nil {
				ks.values = append(ks.values, e)
				continue
			}
			w.noteCopy(c, e)
			ks.values = append(ks.values, c)
		}
		return true
	}
	if !walk(m, 0, nil, nil, nil) {
		return nil, false
	}
	return ks, true
}

// notedArray is a list of records at the keys of a list's map
// (notedArrays): its keys joined with ".", and the list.
type notedArray struct {
	label string
	val   []interface{}
	// segs are the entry's key segments, and ops whether each is a
	// formatted segment's text (OpaqueKey).
	segs []string
	ops  []bool
}

// notedArrays is, for m, the value of the list node entry that is not
// wholly a map path segments made (keyedMap fails: a key no segment
// noted), the lists of records at keys path segments did note, one level
// per key in the order of the key statement (RecordOptions.DynamicKeys),
// in key order: each such entry is a list, not one entry (#752), whatever
// the map's other keys are (#794).
func (w *walker) notedArrays(m map[string]interface{}, entry *yang.Entry) []notedArray {
	keys := keyNames(entry)
	if w.dynKeys == nil || len(keys) == 0 {
		return nil
	}
	var out []notedArray
	var walk func(m map[string]interface{}, depth int, path []string, ops []bool)
	walk = func(m map[string]interface{}, depth int, path []string, ops []bool) {
		name, vals, ok := w.dynKeys(m)
		if !ok || name != keys[depth] {
			return
		}
		mk := make([]string, 0, len(vals))
		for k := range vals {
			if _, ok := m[k]; ok {
				mk = append(mk, k)
			}
		}
		sort.Strings(mk)
		for _, k := range mk {
			at := append(slices.Clip(path), k)
			_, op := vals[k].(OpaqueKey)
			ops := append(slices.Clip(ops), op)
			switch x := m[k].(type) {
			case map[string]interface{}:
				if depth < len(keys)-1 {
					walk(x, depth+1, at, ops)
				}
			case []interface{}:
				if depth == len(keys)-1 {
					out = append(out, notedArray{strings.Join(at, "."), x, at, ops})
				}
			}
		}
	}
	walk(m, 0, nil, nil)
	return out
}

// sameScalar reports whether a and b are the same value: equal numbers of
// any Go type, or equal otherwise.
func sameScalar(a, b interface{}) bool {
	if x, y := exactInt(a), exactInt(b); x != nil && y != nil {
		return x.Cmp(y) == 0
	}
	if exactInt(a) != nil || exactInt(b) != nil {
		return false
	}
	if a == nil || b == nil || !reflect.TypeOf(a).Comparable() || !reflect.TypeOf(b).Comparable() {
		return false
	}
	return a == b
}

// firstMap is the first map of v, a list of records, or nil.
func firstMap(v interface{}) map[string]interface{} {
	if l, ok := v.([]interface{}); ok {
		for _, x := range l {
			if m, ok := x.(map[string]interface{}); ok {
				return m
			}
		}
	}
	return nil
}

// canonCopy is a copy the walker validates in place of orig (a record
// with its path values read as keys, a dynamic map's entry with its key
// filled in). It holds the copy, so the copy's address can't be another
// map's while the walker lives.
type canonCopy struct {
	copy, orig map[string]interface{}
}

// mapPtr is m's identity.
func mapPtr(m map[string]interface{}) uintptr {
	return reflect.ValueOf(m).Pointer()
}

// noteCopy notes that c is validated in place of orig.
func (w *walker) noteCopy(c, orig map[string]interface{}) {
	if w.canonCopies == nil {
		w.canonCopies = map[uintptr]canonCopy{}
	}
	if o := w.standsFor(orig); o != nil {
		orig = o
	}
	w.canonCopies[mapPtr(c)] = canonCopy{copy: c, orig: orig}
}

// standsFor is the map m is a copy of (noteCopy), or nil.
func (w *walker) standsFor(m map[string]interface{}) map[string]interface{} {
	if m == nil || w.canonCopies == nil {
		return nil
	}
	if e, ok := w.canonCopies[mapPtr(m)]; ok && mapPtr(e.copy) == mapPtr(m) {
		return e.orig
	}
	return nil
}
