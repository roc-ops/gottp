package compiled

import (
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/pattern"
	"github.com/roc-ops/gottp/internal/pymethod"
	"github.com/roc-ops/gottp/internal/yang"
)

// The source map is recorded from the matches parseGroup actually uses
// (refactor A2, #60). parseGroup reports to an smObserver, which lives on the
// per-parse Runtime copy only when ParseOptions.EnableSourceMap is set; with
// source maps off Runtime.smObs is nil and every hook is skipped.
//
// The observer collects three things:
//   - smMatch: one per match a record consumed (line, columns, group, pattern
//     index, variable spans), reported once the merge phase has decided which
//     matches belong to which record;
//   - smRecord: one per record, followed through record=, filters, macros and
//     storing, so it knows the map it ended up as (or that it was dropped);
//   - the results maps, walked once at the end to turn each stored record map
//     into its path ("interfaces[1].ipv4[0]").

// smObserver collects source-map events during one parse. Match positions
// are offsets in the input's (processed) data: a top group and all its
// descendants are matched on the whole input (tree.go).
type smObserver struct {
	input       string // input the current top-level group is parsing
	data        string // that input's (processed) data
	lineOffsets []int  // byte offset of each line of that input's (processed) data, plus a sentinel
	matches     []*smMatch
	// owners maps each record map stored as itself in the results to its
	// smRecord, so a record merged into it (a "**" path) takes its path.
	// An entry holds its map (mapTable), so a map a later record replaces
	// can't give its owner to a map that gets its memory.
	owners mapTable[*smRecord]
	// own holds, by input, the results map of each top group with a
	// group-specific output (#110), which saves its records (and its
	// descendants') there instead of in the input's results; their paths
	// are relative to it. It is keyed by the top group and by each of its
	// descendant groups.
	own map[string]map[*compiler.CompiledGroup]map[string]interface{}
	// detail records each match's group and dropped variables
	// (SourceMap.Detail; ParseOptions.SourceMapDetail), and dropped holds
	// the names of the values each match's record already had (assembler
	// addValues); both are off for an ordinary source map.
	detail  bool
	dropped map[*smMatch][]string
	// unused are, with detail, the matches no record took (addUnused).
	unused []smUnused
	// mergeDrops are, with detail, the fields "**" merges dropped from
	// records (noteMerge, #708).
	mergeDrops []recordDrops
	// overwrites are, with detail, the values "_" merges replaced
	// (noteMerge, #715), and writers, by dict, the record that last
	// wrote each field into it and the value it wrote.
	overwrites []recordOverwrite
	writers    mapTable[map[string]fieldWriter]
}

// smUnused is a match no record took (SourceMap.Unused).
type smUnused struct {
	input      string
	line       int
	group      *compiler.CompiledGroup
	patternIdx int
}

// addUnused records m, a match of group's pattern that no record took,
// for a source map with detail.
func (o *smObserver) addUnused(group *compiler.CompiledGroup, m *patternMatch) {
	if m.patternIdx >= len(group.Patterns) || m.result == nil {
		// A default start matched no text, and a match a function
		// invalidated (exclude, ...) kept only to end a record didn't
		// match either.
		return
	}
	line, _ := o.position(m.spanStart)
	o.unused = append(o.unused, smUnused{input: o.input, line: line, group: group, patternIdx: m.patternIdx})
}

// headerRows records each match of matches that is a table's header row
// (#431): a {{ _headers_ }} line's match whose exclude(header) functions
// invalidated it, and whose every column, stripped as the line's strip
// does, is its header. No record takes it, but the line consumed the row,
// so the source map shows the row matched by that line, with no variables
// and no result path, as a void group's line. Any other row the excludes
// dropped (a data row with a header's name inside its column) stays
// unmatched: the data in it is lost, and gate 1 must say so. group gives
// a match's group (its patternMatch.group is the id in a tree).
func (o *smObserver) headerRows(matches []patternMatch, group func(m *patternMatch) *compiler.CompiledGroup) {
	for i := range matches {
		m := &matches[i]
		if m.result != nil || m.sm == nil {
			continue
		}
		g := group(m)
		if m.patternIdx >= len(g.Patterns) || !g.Patterns[m.patternIdx].Headers || !o.isHeaderRow(g.Patterns[m.patternIdx], m.sm) {
			continue
		}
		line, startCol := o.position(m.spanStart)
		o.matches = append(o.matches, &smMatch{
			input:      o.input,
			line:       line,
			startCol:   startCol,
			endCol:     startCol + (m.spanEnd - m.spanStart),
			group:      g,
			patternIdx: m.patternIdx,
			vars:       map[string]*VarRange{},
		})
	}
}

// isHeaderRow reports whether the {{ _headers_ }} line cp's match info is
// the header row: each header's column, stripped, is the header.
func (o *smObserver) isHeaderRow(cp *pattern.CompiledPattern, info *smMatchInfo) bool {
	for k, name := range cp.VariableOrder {
		g := k + 1
		if g*2+1 >= len(info.idx) || info.idx[g*2] < 0 {
			return false
		}
		s, e := info.idx[g*2]+info.base, info.idx[g*2+1]+info.base
		if s < 0 || e > len(o.data) || s > e {
			return false
		}
		if strings.TrimFunc(o.data[s:e], pymethod.IsSpace) != name {
			return false
		}
	}
	return len(cp.VariableOrder) > 0
}

func newSMObserver() *smObserver {
	return &smObserver{owners: make(mapTable[*smRecord])}
}

// ownResults records that top group saves the current input's records in
// results, a map of its own (a group with a group-specific output), and so
// do its descendant groups, which save under its records.
func (o *smObserver) ownResults(group *compiler.CompiledGroup, results map[string]interface{}) {
	if o.own == nil {
		o.own = make(map[string]map[*compiler.CompiledGroup]map[string]interface{})
	}
	byGroup := o.own[o.input]
	if byGroup == nil {
		byGroup = make(map[*compiler.CompiledGroup]map[string]interface{})
		o.own[o.input] = byGroup
	}
	var add func(g *compiler.CompiledGroup)
	add = func(g *compiler.CompiledGroup) {
		byGroup[g] = results
		for _, child := range g.Groups {
			add(child)
		}
	}
	add(group)
}

// smRecord follows one record from the merge phase to the results.
type smRecord struct {
	input  string
	group  *compiler.CompiledGroup
	parent *smRecord // record of the parent group (nil for a top-level group)
	// alias is the record this one was merged into (record=, an unnamed child
	// group merged into its parent, or several records collapsed into one).
	alias   *smRecord
	final   map[string]interface{} // the map stored in the results, matched by identity
	rel     string                 // fallback path: relative to parent, or the full path at top level
	dropped bool                   // not stored (filtered out, void, empty)
	// slot is where a value that is not a dict (a group macro's result,
	// #97, or an itemized value) was stored, so its path is found once a
	// later record turns a dict on the way into a list; nil otherwise.
	slot *smSlot
	// matches are the matches the record consumed, in order, for the
	// positions of its YANG validation errors (position).
	matches []*smMatch
	// owners locate, for the first record a "**" path merged into a map,
	// the fields of the map YANG validates for it (yangMerges): each at
	// the record that put its value there, this one or a later one.
	owners map[string]*smRecord
	// vals is, with detail, for a record of a group that may change its
	// values (groupMayChange), a copy of the record as it was saved, so
	// dropSource can tell a field holding a value from a line that lost it.
	vals map[string]interface{}
}

// position is where the record's field came from: the last of its matches
// that captured the variable field, or for field "" (or a field no match
// captured, such as one a function set) its first match. ok is false for a
// record that consumed no match (a default record).
func (rec *smRecord) position(field string) (pos yang.Position, ok bool) {
	if rec != nil && field != "" {
		if o := rec.owners[field]; o == noLine {
			// A value no record of the merge put there (#727 review
			// N1): located at no line, not the record's.
			return yang.Position{}, true
		} else if o != nil && o != rec {
			// A value a later record merged into the map: its field, or
			// that record's first line for one no match captured.
			if pos, ok := o.position(field); ok {
				return pos, true
			}
			return o.position("")
		}
	}
	if rec == nil || len(rec.matches) == 0 {
		return yang.Position{}, false
	}
	m, col := rec.matches[0], rec.matches[0].startCol
	if field != "" {
		found := false
		for _, cand := range rec.matches {
			if vr, has := cand.vars[field]; has {
				m, col, found = cand, vr.StartCol, true
			}
		}
		if !found {
			return yang.Position{}, false
		}
	}
	return yang.Position{Input: m.input, Line: m.line + 1, Column: col + 1}, true
}

// yangLocator locates the fields of YANG-validated records from their
// smRecords, recs[i] being the i-th record's; nil when source maps are off.
func yangLocator(recs []*smRecord) yang.Locator {
	if recs == nil {
		return nil
	}
	return func(item int, field string) (yang.Position, bool) {
		if item < 0 || item >= len(recs) {
			return yang.Position{}, false
		}
		return recs[item].position(field)
	}
}

// smSlot is the place of a stored value that is not a dict: the key of
// the dict that holds it (or the list it is in), and its index in that
// list (-1 when the value is the key's value itself). Lists only grow, so
// the index stays right; the dict is found by identity.
type smSlot struct {
	holder map[string]interface{}
	key    string
	index  int
}

// locateSlot is the slot of the value just stored at keys in results,
// walked as locateStored walks it, or nil.
func locateSlot(results map[string]interface{}, keys []string) *smSlot {
	var cur interface{} = results
	for i, key := range keys {
		m, ok := cur.(map[string]interface{})
		if !ok {
			return nil
		}
		v, ok := m[key]
		if !ok {
			return nil
		}
		l, isList := v.([]interface{})
		if i == len(keys)-1 {
			if isList {
				if len(l) == 0 {
					return nil
				}
				return &smSlot{holder: m, key: key, index: len(l) - 1}
			}
			return &smSlot{holder: m, key: key, index: -1}
		}
		cur = v
		if isList && len(l) > 0 {
			cur = l[len(l)-1]
		}
	}
	return nil
}

// smMatch is one match a record consumed.
type smMatch struct {
	input      string
	line       int
	startCol   int
	endCol     int
	group      *compiler.CompiledGroup
	patternIdx int
	vars       map[string]*VarRange
	values     map[string]interface{} // the match's extracted values (for #25 aliasing)
	rec        *smRecord
	// raw holds, for each captured variable, the text the line holds
	// there: a value is located there only when it is that text (#733).
	raw map[string]string
}

// smMatchInfo carries a match's submatch indices from the matching phase to
// the observer. idx is relative to offset base of the input.
type smMatchInfo struct {
	idx  []int
	base int
}

// submatchStrings is regexp's FindStringSubmatch built from the indices of
// FindStringSubmatchIndex, so parseGroup runs each regex once.
func submatchStrings(s string, loc []int) []string {
	out := make([]string, len(loc)/2)
	for i := range out {
		if loc[2*i] >= 0 {
			out[i] = s[loc[2*i]:loc[2*i+1]]
		}
	}
	return out
}

// beginInput starts a top-level group on one input's (processed) data.
func (o *smObserver) beginInput(input, data string) {
	o.input = input
	o.data = data
	o.lineOffsets = o.lineOffsets[:0]
	o.lineOffsets = append(o.lineOffsets, 0)
	for i := 0; i < len(data); i++ {
		if data[i] == '\n' {
			o.lineOffsets = append(o.lineOffsets, i+1)
		}
	}
	o.lineOffsets = append(o.lineOffsets, len(data)+1)
}

func (o *smObserver) newRecord(group *compiler.CompiledGroup) *smRecord {
	return &smRecord{input: o.input, group: group}
}

// position turns an offset of the input into a line and column.
func (o *smObserver) position(abs int) (line, col int) {
	line = sort.SearchInts(o.lineOffsets, abs+1) - 1
	if line < 0 {
		line = 0
	}
	return line, abs - o.lineOffsets[line]
}

// recordTree creates the smRecord of one record of group and an smMatch for
// every match it consumed (used holds the indices into allMatches, dropped
// the names of the values the record dropped, by index). A default start,
// which matched no text, has no smMatch.
func (o *smObserver) recordTree(group *compiler.CompiledGroup, allMatches []patternMatch, used []int, dropped map[int][]string) *smRecord {
	rec := o.newRecord(group)
	o.addMatches(rec, group, allMatches, used, dropped)
	return rec
}

// addMatches adds an smMatch to rec for each match of group at the indices
// used of allMatches; dropped holds, by index, the names of the values the
// record dropped (nil for none).
func (o *smObserver) addMatches(rec *smRecord, group *compiler.CompiledGroup, allMatches []patternMatch, used []int, dropped map[int][]string) {
	for _, mi := range used {
		m := &allMatches[mi]
		if m.patternIdx >= len(group.Patterns) {
			continue
		}
		line, startCol := o.position(m.spanStart)
		sm := &smMatch{
			input:      o.input,
			line:       line,
			startCol:   startCol,
			endCol:     startCol + (m.spanEnd - m.spanStart),
			group:      group,
			patternIdx: m.patternIdx,
			values:     m.result,
			rec:        rec,
		}
		if d := dropped[mi]; d != nil && o.detail {
			if o.dropped == nil {
				o.dropped = make(map[*smMatch][]string)
			}
			o.dropped[sm] = d
		}
		act := group.Profile().Pattern(m.patternIdx).Action
		sm.vars = o.varRanges(group.Patterns[m.patternIdx], m.sm, line, act == compiler.ActionAdd || act == compiler.ActionJoin)
		o.noteRaw(sm)
		o.matches = append(o.matches, sm)
		rec.matches = append(rec.matches, sm)
	}
}

// varRanges returns each captured variable's columns on line, mapping capture
// groups to variables the way extractMatchResult does. keeps is whether the
// line's action keeps its values (add or join): a WholeMatch line maps its
// variables to the whole match only then.
func (o *smObserver) varRanges(cp *pattern.CompiledPattern, info *smMatchInfo, line int, keeps bool) map[string]*VarRange {
	ranges := make(map[string]*VarRange)
	if info == nil {
		return ranges
	}
	lineStart := o.lineOffsets[line]
	varIndex := 1
	for _, varName := range cp.VariableOrder {
		v, ok := cp.Variables[varName]
		if !ok {
			continue
		}
		if cp.WholeMatch {
			// Each variable's value is the whole match (extractMatchTTP),
			// except an ignore variable's (none) and a set() one's.
			if keeps && varName != pattern.VarIgnore && !hasIgnoreFunction(v) && !v.HasSet && len(info.idx) >= 2 && info.idx[0] >= 0 {
				ranges[varName] = &VarRange{StartCol: info.idx[0] + info.base - lineStart, EndCol: info.idx[1] + info.base - lineStart}
			}
			continue
		}
		if pattern.IsNonCapturingVar(varName) {
			if !pattern.IsExactIndicator(varName) { // no capture group
				varIndex++
			}
			continue
		}
		if varIndex*2+1 < len(info.idx) {
			s, e := info.idx[varIndex*2], info.idx[varIndex*2+1]
			if s >= 0 && e >= 0 {
				s += info.base - lineStart
				e += info.base - lineStart
				if s >= 0 && e >= 0 {
					ranges[varName] = &VarRange{StartCol: s, EndCol: e}
				}
			}
		}
		varIndex++
	}
	return ranges
}

// mapID identifies a map by its header pointer.
func mapID(m map[string]interface{}) uintptr {
	return reflect.ValueOf(m).Pointer()
}

// indexMaps records the path of every map inside v, keyed by identity. The
// first path found wins; keys are visited in sorted order so it's stable.
func indexMaps(v interface{}, path string, out map[uintptr]string) {
	switch t := v.(type) {
	case map[string]interface{}:
		if path != "" {
			if _, seen := out[mapID(t)]; !seen {
				out[mapID(t)] = path
			}
		}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			p := escapePathKey(k)
			if path != "" {
				p = path + "." + p
			}
			indexMaps(t[k], p, out)
		}
	case []interface{}:
		for i, e := range t {
			indexMaps(e, path+"["+strconv.Itoa(i)+"]", out)
		}
	case []map[string]interface{}:
		for i, e := range t {
			indexMaps(e, path+"["+strconv.Itoa(i)+"]", out)
		}
	}
}

// build turns the collected events into sourceMap. inputResults returns
// the results map an input's records were stored in; a record of a group
// with a group-specific output was stored in that group's own map (own),
// and its path is relative to it.
func (o *smObserver) build(sourceMap *SourceMap, inputResults func(input string) map[string]interface{}) {
	for _, u := range o.unused {
		if in := sourceMap.Inputs[u.input]; in == nil || u.line < 0 || u.line >= len(in.Lines) {
			continue
		}
		if sourceMap.Unused == nil {
			sourceMap.Unused = make(map[string][]UnusedMatch)
		}
		sourceMap.Unused[u.input] = append(sourceMap.Unused[u.input], UnusedMatch{Line: u.line, Group: u.group, PatternIndex: u.patternIdx})
	}
	resultsFor := func(rec *smRecord) map[string]interface{} {
		if m, ok := o.own[rec.input][rec.group]; ok {
			return m
		}
		return inputResults(rec.input)
	}
	// tables index the results maps' dicts by address (indexMaps). Every
	// key is a dict alive in the results while build runs, and every
	// lookup is of a live map (a record's final map, which the record
	// holds), so no address can stand for two maps.
	tables := make(map[uintptr]map[uintptr]string)
	tableFor := func(rec *smRecord) map[uintptr]string {
		results := resultsFor(rec)
		if results == nil {
			return nil
		}
		id := mapID(results)
		t, ok := tables[id]
		if !ok {
			t = make(map[uintptr]string)
			indexMaps(results, "", t)
			tables[id] = t
		}
		return t
	}

	root := func(rec *smRecord) *smRecord {
		for rec != nil && rec.alias != nil {
			rec = rec.alias
		}
		return rec
	}
	paths := make(map[*smRecord]string)
	var pathOf func(rec *smRecord) string
	pathOf = func(rec *smRecord) string {
		rec = root(rec)
		if rec == nil || rec.dropped {
			return ""
		}
		if p, ok := paths[rec]; ok {
			return p
		}
		var p string
		found := false
		if rec.final != nil {
			if t := tableFor(rec); t != nil {
				p, found = t[mapID(rec.final)]
			}
		}
		if !found && rec.slot != nil {
			p, found = slotPath(rec.slot, resultsFor(rec), tableFor(rec))
		}
		if !found {
			switch {
			case rec.parent != nil:
				pp := pathOf(rec.parent)
				switch {
				case pp == "":
					p = ""
				case rec.rel == "":
					p = pp
				default:
					p = pp + "." + rec.rel
				}
			default:
				p = rec.rel
			}
		}
		paths[rec] = p
		return p
	}

	o.aliasMacroRenames(root)
	var mergeDropped map[*smMatch][]MergeDrop
	var overwritten map[*smMatch][]MergeOverwrite
	if o.detail {
		mergeDropped = o.resolveMergeDrops(pathOf)
		overwritten = o.resolveOverwrites(pathOf, func(rec *smRecord, dict map[string]interface{}) (string, bool) {
			if results := resultsFor(rec); results != nil && mapID(results) == mapID(dict) {
				return "", true
			}
			t := tableFor(rec)
			p, ok := t[mapID(dict)]
			return p, ok
		})
	}

	for _, m := range o.matches {
		in := sourceMap.Inputs[m.input]
		if in == nil || m.line < 0 || m.line >= len(in.Lines) {
			continue
		}
		lm := in.Lines[m.line]
		lm.Matched = true
		mm := &MatchMapping{
			StartCol:     m.startCol,
			EndCol:       m.endCol,
			GroupName:    m.group.Name,
			PatternIndex: m.patternIdx,
			Variables:    m.vars,
			ResultPath:   pathOf(m.rec),
			Group:        m.group,
		}
		lm.Matches = append(lm.Matches, mm)
		if o.detail {
			if sourceMap.Detail == nil {
				sourceMap.Detail = make(map[*MatchMapping]*MatchDetail)
			}
			sourceMap.Detail[mm] = &MatchDetail{Group: m.group, Dropped: droppedVars(m, o.dropped[m], root), MergeDropped: mergeDropped[m], MergeOverwritten: overwritten[m]}
		}
	}
}

// droppedVars returns the names of m's captured variables whose values
// never reached the results, sorted: the values its record already had,
// or all of them when the record was dropped. nil when none.
func droppedVars(m *smMatch, dropped []string, root func(*smRecord) *smRecord) []string {
	var out []string
	if r := root(m.rec); r == nil || r.dropped {
		for name := range m.vars {
			out = append(out, name)
		}
	} else {
		for _, name := range dropped {
			if _, ok := m.vars[name]; ok {
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// aliasMacroRenames gives fields a group macro renamed the source span of the
// field they came from (#25). A field of the final record with no span of its
// own gets the span of a captured variable of the same record whose value is
// equal. It can't see what the macro did, so a renamed and transformed value
// stays without a span, and of two captured variables with the same value the
// first in name order wins.
func (o *smObserver) aliasMacroRenames(root func(*smRecord) *smRecord) {
	byRecord := make(map[*smRecord][]*smMatch)
	var order []*smRecord
	for _, m := range o.matches {
		if m.group.Macro == "" {
			continue
		}
		rec := root(m.rec)
		if rec == nil || rec.dropped || rec.final == nil {
			continue
		}
		if _, seen := byRecord[rec]; !seen {
			order = append(order, rec)
		}
		byRecord[rec] = append(byRecord[rec], m)
	}
	for _, rec := range order {
		matches := byRecord[rec]
		direct := make(map[string]bool)
		preValue := make(map[string]interface{})
		preOwner := make(map[string]*smMatch)
		for _, m := range matches {
			for varName := range m.vars {
				direct[varName] = true
				if v, ok := m.values[varName]; ok {
					preValue[varName] = v
					preOwner[varName] = m
				}
			}
		}
		origKeys := make([]string, 0, len(preValue))
		for k := range preValue {
			origKeys = append(origKeys, k)
		}
		sort.Strings(origKeys)
		newKeys := make([]string, 0, len(rec.final))
		for k := range rec.final {
			newKeys = append(newKeys, k)
		}
		sort.Strings(newKeys)
		for _, newKey := range newKeys {
			if direct[newKey] {
				continue
			}
			newVal := rec.final[newKey]
			for _, origKey := range origKeys {
				if origKey == newKey || !reflect.DeepEqual(preValue[origKey], newVal) {
					continue
				}
				owner := preOwner[origKey]
				if r, ok := owner.vars[origKey]; ok {
					owner.vars[newKey] = r
				}
				break
			}
		}
	}
}

// smShape is the shape of a saved value before a merge changes it in
// place: each dict and list in it, by identity, with a deep copy of what it
// held (val).
type smShape struct {
	// dict is the dict itself, nil for a list: the shape holds it, so
	// its memory can't go to a map the merge makes and be taken for it.
	dict  map[string]interface{}
	val   interface{}
	kids  map[string]*smShape
	elems []*smShape
}

// snapshotShape records the dicts and lists inside v and a copy of what each
// holds, or returns nil for any other value.
func snapshotShape(v interface{}) *smShape {
	s, _ := snapshotValue(v)
	return s
}

// withLastSnapshot is the shape saveRecord takes of a merge_with_last target
// before the merge. A test swaps in the full snapshotShape(target), which
// snapshotMerge must agree with (TestSnapshotMergeMatchesFull731).
var withLastSnapshot = snapshotMerge

// snapshotMerge is snapshotShape(target) for a merge of data into target
// (mergeRecursively), leaving out what the merge can't replace (#731).
// A value of target that data doesn't set, or sets to the very dict or
// list target already holds (a merge_with_last record carries its
// target's children over as they are), is still the same value after the
// merge, and rebindCopies would only walk it to find nothing to rebind; a
// record whose child list grows with each merge would cost a walk of the
// whole list per merge. A dict data merges into (a non-empty dict in both)
// is followed the same way, as mergeRecursively follows it; target and
// such a dict stay the same maps, so their own copies (val) are never
// read and aren't made.
func snapshotMerge(target, data map[string]interface{}) *smShape {
	s := &smShape{dict: target, kids: make(map[string]*smShape)}
	for k, dv := range data {
		tv, ok := target[k]
		if !ok || sameContainer(tv, dv) {
			continue
		}
		if dm, ok := dv.(map[string]interface{}); ok {
			if em, ok := tv.(map[string]interface{}); ok && len(em) > 0 {
				s.kids[k] = snapshotMerge(em, dm)
				continue
			}
		}
		if ks := snapshotShape(tv); ks != nil {
			s.kids[k] = ks
		}
	}
	return s
}

// sameContainer reports whether a and b are one dict, or one list of the
// same length over the same elements: storing b where a is changes nothing.
func sameContainer(a, b interface{}) bool {
	switch x := a.(type) {
	case map[string]interface{}:
		y, ok := b.(map[string]interface{})
		return ok && x != nil && y != nil && mapID(x) == mapID(y)
	case []interface{}:
		y, ok := b.([]interface{})
		return ok && len(x) == len(y) && len(x) > 0 && &x[0] == &y[0]
	}
	return false
}

// snapshotValue returns v's shape and a deep copy of v. A child's copy is
// shared with its parent's, so the whole value is copied once.
func snapshotValue(v interface{}) (*smShape, interface{}) {
	switch t := v.(type) {
	case map[string]interface{}:
		c := make(map[string]interface{}, len(t))
		s := &smShape{dict: t, val: c, kids: make(map[string]*smShape, len(t))}
		for k, e := range t {
			ks, ec := snapshotValue(e)
			c[k] = ec
			if ks != nil {
				s.kids[k] = ks
			}
		}
		return s, c
	case []interface{}:
		c := make([]interface{}, len(t))
		s := &smShape{val: c, elems: make([]*smShape, len(t))}
		for i, e := range t {
			s.elems[i], c[i] = snapshotValue(e)
		}
		return s, c
	}
	return nil, v
}

// rebindMap moves the record saved as the map old to its copy b, unless b
// is already some record's map.
func (o *smObserver) rebindMap(old, b map[string]interface{}) {
	if owner := o.owners.at(old); owner != nil && o.owners.at(b) == nil {
		owner.final = b
		o.owners.set(b, owner)
		o.owners.del(old)
	}
}

// locateStored returns the paths of the last n values stored at keys (a
// dotted path split into keys, formatters removed) in results, just after
// they were stored there. A list met on the way is entered at its last
// element, which is where saveCurElements (dict_by_path) put the newest
// value. It is the fallback path of records whose maps were copied while
// being stored (a "**" path merges a record into an existing dict) or later
// (a Starlark macro on the parent), so they can't be found by identity.
func locateStored(results map[string]interface{}, keys []string, n int) []string {
	var b strings.Builder
	var cur interface{} = results
	for i, key := range keys {
		m, ok := cur.(map[string]interface{})
		if !ok {
			return nil
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(escapePathKey(key))
		cur = m[key]
		if l, ok := cur.([]interface{}); ok && len(l) > 0 {
			if i == len(keys)-1 {
				base := b.String()
				paths := make([]string, n)
				for j := 0; j < n; j++ {
					k := len(l) - n + j
					if k < 0 {
						k = 0
					}
					paths[j] = base + "[" + strconv.Itoa(k) + "]"
				}
				return paths
			}
			b.WriteString("[" + strconv.Itoa(len(l)-1) + "]")
			cur = l[len(l)-1]
		}
	}
	paths := make([]string, n)
	for j := range paths {
		paths[j] = b.String()
	}
	return paths
}

// slotPath is the path of the value at slot, with t the paths of the maps
// in results (indexMaps). It reports false when the slot's dict is no
// longer in results or the slot no longer holds a value.
func slotPath(slot *smSlot, results map[string]interface{}, t map[uintptr]string) (string, bool) {
	if results == nil || t == nil {
		return "", false
	}
	var base string
	if mapID(slot.holder) != mapID(results) {
		var ok bool
		if base, ok = t[mapID(slot.holder)]; !ok {
			return "", false
		}
	}
	v, ok := slot.holder[slot.key]
	if !ok {
		return "", false
	}
	p := escapePathKey(slot.key)
	if base != "" {
		p = base + "." + p
	}
	if slot.index >= 0 {
		l, ok := v.([]interface{})
		if !ok || slot.index >= len(l) {
			return "", false
		}
		p += "[" + strconv.Itoa(slot.index) + "]"
	}
	return p, true
}

// locatePath is the path of the value just stored at keys in results (see
// locateStored), or "".
func locatePath(results map[string]interface{}, keys []string) string {
	if paths := locateStored(results, keys, 1); len(paths) == 1 {
		return paths[0]
	}
	return ""
}

// escapePathKey escapes a result key for a ResultPath: a "." or "*" in a key
// (a dynamic path value such as "lag-4:1629.*", #76) gets a "\" before it,
// as do a "\" and a "[", so none can be read as a separator, a path
// formatter or an array index ("Gi[1]" is the key "Gi\[1]", not item 1 of
// "Gi", #184).
func escapePathKey(k string) string {
	if !strings.ContainsAny(k, ".*\\[") {
		return k
	}
	var b strings.Builder
	for i := 0; i < len(k); i++ {
		if c := k[i]; c == '.' || c == '*' || c == '\\' || c == '[' {
			b.WriteByte('\\')
		}
		b.WriteByte(k[i])
	}
	return b.String()
}

// segmentKeys returns the keys of resolved path segments. A "_" segment
// (TTP's null path) is skipped as dict_by_path skips it (walkKeys).
func segmentKeys(parts []pathPart) []string {
	keys := walkKeys(parts)
	out := keys[:0]
	for _, k := range keys {
		if k != "" {
			out = append(out, k)
		}
	}
	return out
}

// noteRaw keeps, for each variable sm captured, the text its line holds
// there (smMatch.raw).
func (o *smObserver) noteRaw(sm *smMatch) {
	for name, vr := range sm.vars {
		start := o.lineOffsets[sm.line]
		s, e := start+vr.StartCol, start+vr.EndCol
		if s < 0 || e > len(o.data) || s > e {
			continue
		}
		if sm.raw == nil {
			sm.raw = map[string]string{}
		}
		sm.raw[name] = macEUIRaw(sm, name, o.data[s:e])
	}
}

// macFullRe is the MAC pattern, whole.
var macFullRe = regexp.MustCompile(`^(?:` + pattern.PatternMAC + `)$`)

// macEUIRaw is raw as {{ v | MAC | mac_eui }} stores it: the EUI form of
// a MAC the line holds, when the variable runs mac_eui directly after the
// MAC pattern and raw is a whole MAC (12 hex digits, so mac_eui only
// rewrites them, #869); raw itself otherwise. A value is then located at
// the line whose MAC it is, in any of the MAC forms.
func macEUIRaw(sm *smMatch, name, raw string) string {
	pv := patternVar(sm, name)
	if pv == nil {
		return raw
	}
	fns := pv.Functions
	for i := 1; i < len(fns); i++ {
		if fns[i] == "mac_eui" && fns[i-1] == "MAC" {
			t := strings.TrimSpace(raw)
			if !macFullRe.MatchString(t) {
				return raw
			}
			var b strings.Builder
			for _, r := range strings.ToLower(t) {
				if r != ':' && r != '-' && r != '.' {
					if b.Len() > 0 && b.Len()%3 == 2 {
						b.WriteByte(':')
					}
					b.WriteRune(r)
				}
			}
			return b.String()
		}
	}
	return raw
}
