package compiled

import (
	"fmt"
	"github.com/roc-ops/gottp/internal/call"
	"slices"
	"strings"

	"github.com/roc-ops/gottp/internal/compiler"
)

// The record assembler is a port of Python TTP 0.10.1's _results_class
// (ttp.py: make_results, start, startempty, add, join, end) for a top group
// and its descendants. It turns their pattern matches, in input order, into
// records. It does
// no post-processing: group functions, chain, macro, defaults, YANG and
// record= stay with the caller, as TTP's processgrp and the output stage do.
//
// TTP keeps one results dict per top group, keyed by match position. At each
// position it picks one winning match (make_results' tier rules, ported by
// choose) and then applies the winner's ACTION:
//
//   - start: save the current record and start a new one with the values;
//   - startempty: the same, but the new record starts empty (a variable
//     named _start_);
//   - add: add values the record doesn't have yet (no overwrite);
//   - join: joinmatches and _line_ lines; a string grows by the join
//     character, a list is extended (or the value appended), any other value
//     becomes a list;
//   - end: mark the group ended; the line's own values are discarded.
//
// A start line whose condition rejects it (TTP's result False) ends the
// group too. An ended group takes no more matches until its next start.
//
// Children (refactor C2). TTP runs a top group's child regexes over the
// parent's region and puts every match in the same position-keyed dict, so
// one assembler sees the whole tree (tree.go collects the matches). Each
// asmGroup carries TTP's group_id, parent_group_id and PATH (kept
// unresolved, so two sibling groups with the same name compare equal):
//   - candidates at a position are ordered by group (run_re's depth-first
//     order) and then by pattern, which is what rank encodes;
//   - choose prefers the current record's group, then (start tiers) a child
//     of it or a group whose parent started, then (ordinary tier) a started
//     group;
//   - add and join for a started group whose PATH differs from the current
//     record's start a record marked merge_with_last, which the caller
//     merges into the group's last saved record; end ignores the end line of
//     the last started group when the current record has another PATH;
//   - matches of a group whose parent ended are skipped.
//
// Every asmRecord carries its group, so the caller can place the record in
// the results tree.
//
// The assembler takes matches one at a time and keeps only the matches at
// the current position and the current record, so ParseStream can feed it a
// line at a time with bounded memory.

// asmPattern is what the assembler needs to know about one pattern of a
// group, from the group's indicator profile.
type asmPattern struct {
	action compiler.PatternAction
	isLine bool // TTP's IS_LINE: the lowest tier when patterns tie
	// rank is the pattern's place in the list TTP appends a position's
	// matches in: start_re, then end_re, then re, each in template order.
	rank int
	// joinVars are the line's joinmatches variables and their join
	// characters, in template order (TTP's join takes the last one present).
	joinVars []asmJoinVar
	// none marks a line TTP has no regex for (an unconditional set() line);
	// its matches never take part in choosing the winner.
	none bool
	// vars are the line's variables in the regex's group order, the order
	// TTP's match result has its keys in (#376); varsDistinct says no
	// variable repeats.
	vars         []string
	varsDistinct bool
}

type asmJoinVar struct {
	name string
	char string
}

// asmGroup is one group as the assembler sees it.
type asmGroup struct {
	name     string // TTP's group_id[0] (the dotted PATH), for choose's prefix rule
	path     string // TTP's PATH, unresolved: records with equal paths take each other's lines
	id       int    // TTP's group_id: the group's index in the assembler's groups
	parentID int    // TTP's parent_group_id; -1 for a top group
	patterns []asmPattern
	// keyOrder asks for each record's key order (asmRecord.order): the
	// group has a macro, or functions that may run one (#376).
	keyOrder bool
}

// newAsmGroup builds the assembler's view of a top group without children.
func newAsmGroup(group *compiler.CompiledGroup) *asmGroup {
	return buildAsmGroup(group, 0, -1, group.Name, group.Name, 0)
}

// buildAsmGroup builds the assembler's view of group with TTP's identity:
// id and parentID, name (group_id[0]) and path (PATH). rankBase orders its
// patterns after those of the groups before it in run_re's depth-first
// order. One more pattern, at index len(group.Patterns), stands for TTP's
// default start (a group that matched nothing but has start-line defaults,
// or that has no regexes at all); only tree.go feeds it.
func buildAsmGroup(group *compiler.CompiledGroup, id, parentID int, name, path string, rankBase int) *asmGroup {
	prof := group.Profile()
	n := len(group.Patterns)
	g := &asmGroup{name: name, path: path, id: id, parentID: parentID, patterns: make([]asmPattern, n+1),
		keyOrder: group.Macro != "" || group.Functions != "" || group.Chain != ""}
	g.patterns[n] = asmPattern{action: compiler.ActionStart, rank: rankBase + 4*n}
	for i, cp := range group.Patterns {
		pp := prof.Pattern(i)
		ap := asmPattern{action: pp.Action, isLine: pp.IsLine, vars: slices.Clip(cp.VariableOrder)}
		ap.varsDistinct = len(slices.Compact(slices.Sorted(slices.Values(ap.vars)))) == len(ap.vars)
		switch pp.Role {
		case compiler.RoleStart:
			ap.rank = rankBase + i
		case compiler.RoleEnd:
			ap.rank = rankBase + n + i
		case compiler.RoleOrdinary:
			ap.rank = rankBase + 2*n + i
		default:
			ap.rank = rankBase + 3*n + i
			ap.none = true
		}
		for _, name := range cp.VariableOrder {
			v := cp.Variables[name]
			if v == nil {
				continue
			}
			for _, c := range v.Calls().All {
				if c.Name == "joinmatches" {
					ap.joinVars = append(ap.joinVars, asmJoinVar{name: name, char: joinMatchesCharOf(c)})
					break
				}
			}
		}
		g.patterns[i] = ap
	}
	return g
}

// asmMatch is one pattern match fed to the assembler.
type asmMatch struct {
	idx     int // the caller's index for the match, reported in asmRecord.used; -1 for none
	group   int // the group's id (its index in the assembler's groups)
	pattern int // pattern index in the group
	start   int // span start: matches with the same start tie
	end     int // span end
	// result is the match's values; nil for a start line rejected by a
	// condition (TTP's result False).
	result map[string]interface{}
	// order is result's keys in TTP's order when a match function added a
	// field (patternMatch.order); nil otherwise.
	order []string
	// colReject: result is nil because the match failed its column check
	// (gottp's column(), ADR 0007).
	colReject bool
}

// asmRecord is one finished record.
type asmRecord struct {
	group  *asmGroup
	result map[string]interface{}
	// mergeWithLast is TTP's merge_with_last: the record holds lines of a
	// started group that came after another group's record, and belongs to
	// that group's last saved record.
	mergeWithLast bool
	// used holds the idx of every match the record took (start, add, join
	// and end), in input order; nil unless the assembler tracks them.
	used []int
	// dropped maps the idx of a match the record took to the names of
	// its values the record already had, so they were dropped (addValues);
	// nil unless the assembler tracks dropped values (trackDropped) and
	// one was dropped.
	dropped map[int][]string
	// srcRange is [start of the starting match, end]: the end of the match
	// that ended the record, else the start of the match that started the
	// next one, else the end passed to finish.
	srcRange [2]int
	// order is result's keys in the order TTP's record has them (#376);
	// nil unless the group asks for it (asmGroup.keyOrder).
	order []string
}

// asmCurrent is TTP's self.record: the record being assembled.
type asmCurrent struct {
	group         *asmGroup
	result        map[string]interface{}
	used          []int
	dropped       map[int][]string // see asmRecord.dropped
	start         int
	closedAt      int // end of the match that ended the group, or -1
	mergeWithLast bool
	order         []string // see asmRecord.order
}

// assembler assembles the records of one group and its descendants.
type assembler struct {
	groups    []*asmGroup // by id
	trackUsed bool
	// trackDropped, with trackUsed, records the values a record dropped
	// (asmRecord.dropped), for a source map with detail
	// (ParseOptions.SourceMapDetail).
	trackDropped bool
	// credit, when set (with trackUsed), takes an end match that ended a
	// group other than the current record's (a parent's end line while a
	// child record is open), so the caller can credit it to that group's
	// last record.
	credit func(g *asmGroup, idx int)
	emit   func(asmRecord) error
	// allOrder asks for every record's key order (asmRecord.order), as
	// asmGroup.keyOrder does for one group's: the parse records the
	// results' key order (#414).
	allOrder bool

	pending []asmMatch // matches at the current position, not yet resolved

	rec     *asmCurrent // nil until the first start (TTP's initial record is never saved)
	started []int       // TTP's started_groups
	ended   map[int]bool
}

// newAssembler starts an assembler for the single group g. If g has a
// parent ID, the parent counts as started, as it is in TTP when a child's
// matches come after the parent's start line (the unit tests use this).
func newAssembler(g *asmGroup, trackUsed bool, emit func(asmRecord) error) *assembler {
	a := newTreeAssembler([]*asmGroup{g}, trackUsed, emit)
	if g.parentID >= 0 {
		a.started = append(a.started, g.parentID)
	}
	return a
}

// newTreeAssembler starts an assembler for a top group and its descendants;
// groups[i].id must be i.
func newTreeAssembler(groups []*asmGroup, trackUsed bool, emit func(asmRecord) error) *assembler {
	return &assembler{groups: groups, trackUsed: trackUsed, emit: emit, ended: make(map[int]bool)}
}

// ordered reports whether g's records get their key order.
func (a *assembler) ordered(g *asmGroup) bool {
	return a.allOrder || g.keyOrder
}

// add feeds one match. Matches must come in order of start; matches with the
// same start are resolved together when a later one arrives or at finish.
func (a *assembler) add(m asmMatch) error {
	if len(a.pending) > 0 && a.pending[0].start != m.start {
		if err := a.resolve(); err != nil {
			return err
		}
	}
	a.pending = append(a.pending, m)
	return nil
}

// finish resolves the last position and emits the last record, whose
// srcRange ends at end unless an end pattern closed it.
func (a *assembler) finish(end int) error {
	if err := a.resolve(); err != nil {
		return err
	}
	if a.rec != nil {
		rec := a.rec
		a.rec = nil
		return a.emitRecord(rec, end)
	}
	return nil
}

// resolve picks the winner among the pending matches and applies it.
func (a *assembler) resolve() error {
	if len(a.pending) == 0 {
		return nil
	}
	cands := a.pending
	// Lines TTP has no regex for (an unconditional set() line) match
	// nothing: their value is a group default, which fills the record
	// when it is saved (#71). tree.go no longer runs such lines, so this
	// filter is defensive: it keeps a match of one, should any reach the
	// assembler, out of choosing the winner (the assembler tests feed it
	// such matches directly).
	n := 0
	for _, c := range cands {
		if a.pat(c).none {
			continue
		}
		cands[n] = c
		n++
	}
	cands = cands[:n]
	var err error
	if len(cands) > 0 {
		err = a.apply(a.choose(cands))
	}
	for i := range a.pending {
		a.pending[i] = asmMatch{}
	}
	a.pending = a.pending[:0]
	return err
}

// pat returns the pattern of m.
func (a *assembler) pat(m asmMatch) asmPattern { return a.groups[m.group].patterns[m.pattern] }

// grp returns the group of m.
func (a *assembler) grp(m asmMatch) *asmGroup { return a.groups[m.group] }

// choose ports make_results' winner selection for a position matched by
// several patterns: startempty beats start, start beats ordinary and end
// patterns, and _line_ patterns lose to everything. Within a tier the
// candidates are tried in TTP's list order, preferring the current record's
// group, then (start tiers) its children or a group whose parent started,
// then (ordinary tier) a started group; if none qualifies the last
// candidate tried wins. Before the first record of a group, two start
// patterns on one line therefore give the second one, as in TTP.
func (a *assembler) choose(cands []asmMatch) asmMatch {
	if len(cands) == 1 {
		return cands[0]
	}
	// Order by TTP's list order (insertion sort: a position has few matches).
	for i := 1; i < len(cands); i++ {
		for j := i; j > 0 && a.pat(cands[j]).rank < a.pat(cands[j-1]).rank; j-- {
			cands[j], cands[j-1] = cands[j-1], cands[j]
		}
	}
	var startEmpty, start, normal, line []int
	for i, c := range cands {
		p := a.pat(c)
		switch {
		case p.isLine:
			line = append(line, i)
		case p.action == compiler.ActionStart:
			start = append(start, i)
		case p.action == compiler.ActionStartEmpty:
			startEmpty = append(startEmpty, i)
		default:
			normal = append(normal, i)
		}
	}
	var recGroup *asmGroup
	if a.rec != nil {
		recGroup = a.rec.group
	}
	switch {
	case len(startEmpty) > 0:
		return a.chooseStart(cands, startEmpty, recGroup)
	case len(start) > 0:
		return a.chooseStart(cands, start, recGroup)
	case len(normal) > 0:
		var w asmMatch
		for _, i := range normal {
			if w = cands[i]; a.grp(w) == recGroup {
				return w
			}
		}
		for _, i := range normal {
			if w = cands[i]; a.isStarted(a.grp(w).id) {
				return w
			}
		}
		return w
	default:
		var w asmMatch
		for _, i := range line {
			if w = cands[i]; a.grp(w) == recGroup {
				return w
			}
		}
		return w
	}
}

// chooseStart is choose for the start and startempty tiers, which skip
// rejected matches while looking for a preferred one.
func (a *assembler) chooseStart(cands []asmMatch, idxs []int, recGroup *asmGroup) asmMatch {
	var w asmMatch
	for _, i := range idxs {
		w = cands[i]
		if w.result == nil {
			continue
		}
		if a.grp(w) == recGroup {
			return w
		}
	}
	for _, i := range idxs {
		w = cands[i]
		if w.result == nil {
			continue
		}
		g := a.grp(w)
		if recGroup != nil && strings.HasPrefix(g.name, recGroup.name) {
			return w
		}
		if a.isStarted(g.parentID) {
			return w
		}
	}
	if w.colReject {
		// No candidate qualifies (a group's first record): the last one
		// wins, as in TTP, but a start line its column check rejected
		// counts as not matching the line (ADR 0007, #840), so the last
		// candidate not so rejected wins when there is one.
		for k := len(idxs) - 1; k >= 0; k-- {
			if c := cands[idxs[k]]; !c.colReject {
				return c
			}
		}
	}
	return w
}

func (a *assembler) isStarted(id int) bool {
	for _, s := range a.started {
		if s == id {
			return true
		}
	}
	return false
}

// apply is make_results' handling of the winning match.
func (a *assembler) apply(m asmMatch) error {
	g := a.grp(m)
	p := a.pat(m)
	if m.result == nil {
		// A rejected start line ends the group.
		a.ended[g.id] = true
		if a.rec != nil && a.rec.group == g && a.rec.closedAt < 0 {
			a.rec.closedAt = m.start
		}
		return nil
	}
	// The matches of a group whose parent ended are skipped.
	if g.parentID >= 0 && a.ended[g.parentID] {
		return nil
	}
	isStart := p.action == compiler.ActionStart || p.action == compiler.ActionStartEmpty
	if a.ended[g.id] {
		if !isStart {
			return nil
		}
		delete(a.ended, g.id)
	}
	switch p.action {
	case compiler.ActionStart:
		return a.startRecord(g, m, m.result, false)
	case compiler.ActionStartEmpty:
		return a.startRecord(g, m, nil, false)
	case compiler.ActionAdd:
		if a.samePath(g) {
			a.addValues(m)
		} else if a.isStarted(g.id) {
			// A line of a started group after another group's record (a
			// parent's tail line, say): TTP starts a record that it merges
			// into the group's last saved record.
			return a.startRecord(g, m, m.result, true)
		}
	case compiler.ActionJoin:
		if a.samePath(g) {
			a.join(m)
		} else if a.isStarted(g.id) {
			return a.startRecord(g, m, m.result, true)
		}
	case compiler.ActionEnd:
		// The end line of the last started group doesn't end anything when
		// the current record has another PATH.
		if !a.samePath(g) && len(a.started) > 0 && a.started[len(a.started)-1] == g.id {
			return nil
		}
		a.ended[g.id] = true
		if a.rec != nil && a.rec.group == g {
			a.use(m)
			a.rec.closedAt = m.end
		} else if a.trackUsed && a.credit != nil && m.idx >= 0 {
			a.credit(g, m.idx)
		}
	}
	return nil
}

// samePath reports whether the current record has g's PATH (TTP compares
// self.record["PATH"]; before the first record it is empty).
func (a *assembler) samePath(g *asmGroup) bool {
	return a.rec != nil && (a.rec.group == g || a.rec.group.path == g.path)
}

// startRecord is TTP's start/startempty: trace the started groups, save the
// current record and start a new one with values (nil for startempty).
func (a *assembler) startRecord(g *asmGroup, m asmMatch, values map[string]interface{}, mergeWithLast bool) error {
	traced := false
	for len(a.started) > 0 {
		if g.parentID == a.started[len(a.started)-1] {
			a.started = append(a.started, g.id)
			traced = true
			break
		}
		if a.pat(m).isLine {
			// TTP appends here every time; skipping a repeat keeps the
			// stack bounded when streaming a _line_ group (nothing reads
			// the duplicates).
			if a.started[len(a.started)-1] != g.id {
				a.started = append(a.started, g.id)
			}
			traced = true
			break
		}
		a.started = a.started[:len(a.started)-1]
	}
	if !traced && !a.isStarted(g.id) {
		a.started = append(a.started, g.id)
	}

	if a.rec != nil {
		if err := a.emitRecord(a.rec, m.start); err != nil {
			return err
		}
	}
	result := make(map[string]interface{}, len(values))
	for k, v := range values {
		result[k] = v
	}
	a.rec = &asmCurrent{group: g, result: result, start: m.start, closedAt: -1, mergeWithLast: mergeWithLast}
	if a.ordered(g) {
		if p := a.pat(m); m.order == nil && p.varsDistinct && hasAll(values, p.vars) {
			// The line's variables, shared by its records (clipped: an
			// append copies them).
			a.rec.order = p.vars
		} else {
			a.rec.order = matchOrder(p, m.order, values, make([]string, 0, len(values)+4))
		}
	}
	a.use(m)
	return nil
}

// matchOrder appends to order the keys of values, a match's result, in
// the order TTP's has them: mo, the match's own order when a match
// function added a field (each variable's value, then its fields), else
// the line's variables in the regex's group order; then any other key,
// sorted.
func matchOrder(p asmPattern, mo []string, values map[string]interface{}, order []string) []string {
	n := len(order)
	keys := p.vars
	if mo != nil {
		keys = mo
	}
	for _, k := range keys {
		if _, ok := values[k]; ok && !slices.Contains(order[n:], k) {
			order = append(order, k)
		}
	}
	if len(order)-n < len(values) {
		var rest []string
		for k := range values {
			if !slices.Contains(order[n:], k) {
				rest = append(rest, k)
			}
		}
		slices.Sort(rest)
		order = append(order, rest...)
	}
	return order
}

// hasAll reports whether values's keys are keys.
func hasAll(values map[string]interface{}, keys []string) bool {
	if len(values) != len(keys) {
		return false
	}
	for _, k := range keys {
		if _, ok := values[k]; !ok {
			return false
		}
	}
	return true
}

// addValues is TTP's add: values the record lacks are added. TTP does
// result.update(record); record = result, so the match's keys come first
// in the record's order, then the record's others.
func (a *assembler) addValues(m asmMatch) {
	for k, v := range m.result {
		if _, ok := a.rec.result[k]; !ok {
			a.rec.result[k] = v
		} else if a.trackDropped && m.idx >= 0 {
			if a.rec.dropped == nil {
				a.rec.dropped = make(map[int][]string)
			}
			a.rec.dropped[m.idx] = append(a.rec.dropped[m.idx], k)
		}
	}
	if a.ordered(a.rec.group) {
		order := matchOrder(a.pat(m), m.order, m.result, make([]string, 0, len(m.result)+len(a.rec.order)))
		for _, k := range a.rec.order {
			if _, ok := m.result[k]; !ok {
				order = append(order, k)
			}
		}
		a.rec.order = order
	}
	a.use(m)
}

// join is TTP's join for the current record.
func (a *assembler) join(m asmMatch) {
	char := "\n"
	for _, jv := range a.pat(m).joinVars {
		// As in TTP, a joinmatches without an argument keeps the
		// character an earlier variable on the line set.
		if _, ok := m.result[jv.name]; ok && jv.char != "" {
			char = jv.char
		}
	}
	rec := a.rec.result
	if a.ordered(a.rec.group) {
		// New keys are added after the record's.
		n := len(a.rec.order)
		a.rec.order = matchOrder(a.pat(m), m.order, m.result, a.rec.order)
		// Only the keys the record lacks are new.
		kept := a.rec.order[:n]
		for _, k := range a.rec.order[n:] {
			if _, ok := rec[k]; !ok {
				kept = append(kept, k)
			}
		}
		a.rec.order = kept
	}
	for k, v := range m.result {
		old, ok := rec[k]
		if !ok {
			rec[k] = v
			continue
		}
		switch o := old.(type) {
		case string:
			js := &asmJoinedString{}
			js.b.WriteString(o)
			js.b.WriteString(char)
			js.b.WriteString(joinString(v))
			rec[k] = js
		case *asmJoinedString:
			o.b.WriteString(char)
			o.b.WriteString(joinString(v))
		case []interface{}:
			jl := &asmJoinedList{items: append([]interface{}(nil), o...)}
			jl.extend(v)
			rec[k] = jl
		case []string:
			jl := &asmJoinedList{items: make([]interface{}, 0, len(o)+1)}
			for _, s := range o {
				jl.items = append(jl.items, s)
			}
			jl.extend(v)
			rec[k] = jl
		case *asmJoinedList:
			o.extend(v)
		default:
			rec[k] = &asmJoinedList{items: []interface{}{old, v}}
		}
	}
	a.use(m)
}

// joinString is the text TTP appends to a joined string. TTP concatenates
// with +, which fails for a value that isn't a string; gottp formats it.
func joinString(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

// asmJoinedString and asmJoinedList hold a value that join is growing, so
// a long run of joined lines costs linear time. emitRecord turns them back
// into a string and a []interface{}.
type asmJoinedString struct{ b strings.Builder }

type asmJoinedList struct{ items []interface{} }

func (l *asmJoinedList) extend(v interface{}) {
	switch t := v.(type) {
	case []interface{}:
		l.items = append(l.items, t...)
	case []string:
		for _, s := range t {
			l.items = append(l.items, s)
		}
	default:
		l.items = append(l.items, v)
	}
}

func (a *assembler) use(m asmMatch) {
	if a.trackUsed && m.idx >= 0 {
		a.rec.used = append(a.rec.used, m.idx)
	}
}

func (a *assembler) emitRecord(rec *asmCurrent, end int) error {
	for k, v := range rec.result {
		switch t := v.(type) {
		case *asmJoinedString:
			rec.result[k] = t.b.String()
		case *asmJoinedList:
			rec.result[k] = t.items
		}
	}
	if rec.closedAt >= 0 {
		end = rec.closedAt
	}
	return a.emit(asmRecord{group: rec.group, result: rec.result, mergeWithLast: rec.mergeWithLast, used: rec.used, dropped: rec.dropped, srcRange: [2]int{rec.start, end}, order: rec.order})
}

// joinMatchesCharOf is the join character of a joinmatches call: its first
// argument, or "" when it has none (join then keeps the character already in
// effect, a newline by default).
func joinMatchesCharOf(c *call.Call) string {
	if len(c.Strs) > 0 {
		return c.Strs[0]
	}
	return ""
}
