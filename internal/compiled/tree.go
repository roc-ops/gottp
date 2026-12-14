package compiled

import (
	"fmt"
	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/keyorder"
	"slices"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/pattern"
	"github.com/roc-ops/gottp/internal/pymethod"
)

// A top group with child groups is parsed as Python TTP 0.10.1 parses it
// (refactor C2, #60): one stream of matches for the whole tree, one
// assembler, and each record saved at its PATH under the last record of its
// parent.
//
//   - Matching ports _parser_class.run_re. A group's start patterns run on
//     its region of the input; the region then narrows to the span from the
//     first start match to the last end match after the last start, and the
//     end and ordinary patterns run there. The children run on the narrowed
//     region. A group whose start patterns match nothing keeps a default
//     start (at the end of the stream) if its start line has defaults, and
//     its children run only if it has no regexes at all or they have
//     defaults of their own.
//   - All the matches are sorted by position, then by group in run_re's
//     depth-first order and by pattern, and fed to one assembler
//     (assembler.go), as TTP feeds one _results_class.
//   - Each finished record runs its group's pipeline (pipeline.go) when it
//     is saved, as TTP's processgrp runs: a parent before its children. It
//     is then saved with a port of save_curelements at its own path in the
//     input's results: its group's whole path (the top group's path, then
//     the child's), formed from the record's values with form_path. On the
//     way dict_by_path follows the last item of every list, so a child's
//     record goes under the last record at its parent's path. A group whose
//     PATH is outside the top group's (an absolute name such as "/vlans",
//     or "/", which is "_anonymous_*") saves there the same way.
//
// parseTree returns the top group's records for YANG validation; they are
// already in the results.

// treeGroup is one group of a top group's tree.
type treeGroup struct {
	cg       *compiler.CompiledGroup
	asm      *asmGroup
	parent   *treeGroup
	children []*treeGroup
	// path is TTP's group.path: the result path's segments, with their
	// formatters, unresolved. rel is the part below the top group's path,
	// or, for an outside group (abs), the whole path: abs groups save from
	// the input's results instead of the top group's last record.
	path []string
	rel  []string
	abs  bool
	// anon is set on a child group without a name=, whose records are
	// records of their own at its parent's path.
	anon bool
	// label names the group in its YANG validation results (see
	// labelTree).
	label string
	// start, end and ordinary are the pattern indices of TTP's start_re,
	// end_re and re, in template order. Lines TTP has no regex for
	// (unconditional set() lines) are in none of them.
	start, end, ordinary []int
	// defaults is the record of a default start: every variable with
	// default(), first pattern first.
	defaults map[string]interface{}
	yang     string
	// pathVars is the path variables YANG validates with the records (see
	// takenPathValues), set when YANG validates.
	pathVars []string
	// litKeys is the key leaf each literal segment of path fills, by the
	// bound groups' paths (litKeysOfTree, noteDynKeys, #740).
	litKeys map[int]string
	// dynKeys is the key leaf each dynamic segment of path below the
	// bound groups' paths fills (dynKeysBelow, noteDynKeys, #757).
	dynKeys map[int]string
	void    bool
}

// buildTree builds the tree of top; groups[i] is the group with asm id i.
func buildTree(top *compiler.CompiledGroup) (*treeGroup, []*treeGroup) {
	var groups []*treeGroup
	rankBase := 0
	var build func(cg *compiler.CompiledGroup, parent *treeGroup) *treeGroup
	build = func(cg *compiler.CompiledGroup, parent *treeGroup) *treeGroup {
		tg := &treeGroup{cg: cg, parent: parent, yang: cg.Attributes["yang"], void: isVoidGroup(cg)}
		// A child group without a name= is anonymous: its records are
		// records of their own at its parent's path. A child's name=""
		// is not: TTP's extract_name adds the segment "" to the path, so
		// its records go under the key "" in the parent's record (#244).
		// A top group's name="" is anonymous, as in TTP
		// (set_anonymous_path), which topPathSegments handles.
		_, named := cg.Attributes["name"]
		anonymous := cg.Name == "" && (parent == nil || !named)
		switch {
		case parent == nil:
			tg.path = topPathSegments(cg)
		case anonymous:
			tg.path = parent.path
		case strings.HasPrefix(cg.Name, "/"):
			// TTP's extract_name: under a parent whose path has an
			// "_anonymous_" segment the path goes below "_anonymous_*", and
			// "/" alone is "_anonymous_*".
			abs := cg.SplitPath(strings.TrimLeft(cg.Name, "/"))
			switch {
			case containsSegment(parent.path, "_anonymous_"):
				tg.path = append([]string{"_anonymous_*"}, abs...)
			case cg.Name == "/":
				tg.path = []string{"_anonymous_*"}
			default:
				tg.path = abs
			}
		default:
			tg.path = append(append([]string(nil), parent.path...), cg.SplitPath(cg.Name)...)
		}
		if parent != nil {
			// dict_by_path ignores formatters, so "/interfaces*" saves at the
			// top group "interfaces" path.
			// A void top group saves nothing, so its descendants save from
			// the input's results, as in TTP, where processgrp drops only
			// the void group's own records.
			topPath := groups[0].path
			if !groups[0].void && len(tg.path) >= len(topPath) && samePathKeys(tg.path[:len(topPath)], topPath) {
				tg.rel = tg.path[len(topPath):]
			} else {
				tg.rel = tg.path
				tg.abs = true
			}
		}
		name := strings.Join(tg.path, ".")
		if anonymous {
			name += "._anonymous_"
		}
		parentID := -1
		if parent != nil {
			parentID = parent.asm.id
		}
		tg.anon = anonymous && parent != nil
		tg.asm = buildAsmGroup(cg, len(groups), parentID, name, strings.Join(tg.path, "\x00"), rankBase)
		rankBase += 4*len(cg.Patterns) + 1
		groups = append(groups, tg)

		prof := cg.Profile()
		for i := range cg.Patterns {
			if !prof.Matches(i) {
				continue
			}
			switch prof.Pattern(i).Role {
			case compiler.RoleStart:
				tg.start = append(tg.start, i)
			case compiler.RoleEnd:
				tg.end = append(tg.end, i)
			case compiler.RoleOrdinary:
				tg.ordinary = append(tg.ordinary, i)
			}
			// A line TTP has no regex for (an unconditional set() line)
			// isn't run: its value is a group default (#71).
		}
		tg.defaults = defaultsRecord(cg)

		for _, child := range cg.Groups {
			tg.children = append(tg.children, build(child, tg))
		}
		return tg
	}
	root := build(top, nil)
	labelTree(root)
	return root, groups
}

// boundInChain reports whether tg or a group above it whose path tg's
// begins with is bound (litKeysOfTree's bound groups).
func boundInChain(tg *treeGroup) bool {
	for x := tg; x != nil; x = x.parent {
		if x.yang != "" {
			return true
		}
		if x.abs {
			break
		}
	}
	return false
}

// topPathSegments is a top group's path as TTP's extract_name splits it: the
// name without its leading "/"s, split on its template's pathchar; an
// anonymous group (and "/") saves at "_anonymous_*".
func topPathSegments(g *compiler.CompiledGroup) []string {
	if g.Name == "" || g.Name == "/" {
		return []string{"_anonymous_*"}
	}
	return g.SplitPath(strings.TrimLeft(g.Name, "/"))
}

func containsSegment(path []string, seg string) bool {
	for _, p := range path {
		if p == seg {
			return true
		}
	}
	return false
}

// samePathKeys reports whether two paths name the same keys, formatters
// aside.
func samePathKeys(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.TrimRight(a[i], "*") != strings.TrimRight(b[i], "*") {
			return false
		}
	}
	return true
}

// defaultsRecord is TTP's group defaults from default(): every variable of
// group with default(), set to its default value. TTP's extract_default
// updates group.defaults with each default() in turn, so a name with
// several takes the last one's (#580).
func defaultsRecord(group *compiler.CompiledGroup) map[string]interface{} {
	out := make(map[string]interface{})
	for _, cp := range group.Patterns {
		for _, varName := range cp.VariableOrder {
			variable := cp.Variables[varName]
			if variable == nil || pattern.IsIndicatorVar(varName) {
				continue
			}
			for _, c := range variable.Calls().All {
				if c.Name == "default" {
					out[varName] = defaultOf(c)
				}
			}
		}
	}
	return out
}

// defaultOf is the value of a default() call, as TTP's extract_default
// takes it: its one argument as Python reads it (a quoted string, a
// literal, or a bare name, true/false/none in any case being True, False
// and None), and "None" for any other number of arguments.
func defaultOf(c *call.Call) interface{} {
	if len(c.Args) == 1 {
		return c.Args[0]
	}
	return "None"
}

// hasStartReDefault is TTP's has_start_re_default: a variable of a start
// pattern has a default (default() or the group's default= string), or the
// group has no start pattern and its default= names a dict.
func (t *treeRun) hasStartReDefault(tg *treeGroup) bool {
	var dictDefault map[string]interface{}
	stringDefault := false
	if attr := tg.cg.Attributes["default"]; attr != "" {
		if m, ok := t.lookupVar(attr).(map[string]interface{}); ok {
			if len(tg.start) == 0 {
				return true
			}
			dictDefault = m
		} else {
			stringDefault = true
		}
	}
	for _, pi := range tg.start {
		for varName := range tg.cg.Patterns[pi].Variables {
			if pattern.IsIndicatorVar(varName) {
				continue
			}
			if stringDefault {
				return true
			}
			if _, ok := tg.defaults[varName]; ok {
				return true
			}
			if _, ok := dictDefault[varName]; ok {
				return true
			}
		}
	}
	return false
}

func (t *treeRun) lookupVar(name string) interface{} {
	if v, ok := t.vars[name]; ok {
		return v
	}
	if v, ok := t.r.compiled.Vars[name]; ok {
		return v
	}
	return name
}

// treeRun is one parse of a top group's tree on one input.
type treeRun struct {
	r      *Runtime
	top    *treeGroup
	groups []*treeGroup
	in     *inputLines
	vars   map[string]interface{}
	obs    *smObserver
	// results is the input's results map, where every record is saved at
	// its own path (TTP's self.results, shared by the template's top
	// groups).
	results map[string]interface{}

	matches []patternMatch
	nextDef int // position of the next default start, past the input

	// top0 holds the records saved at the top group's path, the group's
	// result; itemized holds the top group's itemized values.
	top0 []map[string]interface{}
	// topDefault is set when the top group's start lines matched nothing
	// and it has a default start: its record matched no input.
	topDefault bool
	itemized   []interface{}
	isItemized bool

	count  map[*treeGroup]int       // records saved per group
	lastSM map[*treeGroup]*smRecord // the smRecord of each group's last record
	// used marks, with source map detail, the matches a record took, so
	// the others are recorded as unused (SourceMap.Unused); nil otherwise.
	used []bool

	// ic is where itemize with a path saves (the input's results).
	ic itemizeCtx

	// topYang and topYangSM are the records YANG validates at the top
	// group's path (see flatSaver.yangRecs), and
	// their smRecords when source maps are on.
	topYang   []map[string]interface{}
	topYangSM []*smRecord

	// yangOrder and yangLists collect each nested group's records per
	// parent record, for YANG validation once the tree is complete, and
	// yangSMs their smRecords.
	yangOrder []yangKey
	yangLists map[yangKey][]map[string]interface{}
	yangSMs   map[yangKey][]*smRecord
	// mergedYANG holds the maps "**" paths merged records into, which
	// YANG validates in their place.
	mergedYANG yangMerges
	// lineless holds the bound groups with no lines of their own, whose
	// child groups save into the map at their path (noteLineless, #710).
	lineless []*linelessGroup
	// saved marks the groups that saved a record, an itemized value or a
	// macro's value, for linelessJobs.
	saved map[*treeGroup]bool
	// yangIncomplete holds the records YANG validates (by identity) that
	// hold only some of their data: an itemized record of a group with
	// children, whose records are saved nowhere. An entry holds its
	// record (mapTable).
	yangIncomplete mapTable[bool]
	// pathVals holds, per saved record of a yang= group (by identity), the
	// path-variable values forming its path removed from it, so YANG
	// validates the record as it was matched.
	pathVals pathValues
}

type yangKey struct {
	g      *treeGroup
	parent int
}

// parseTree parses a top group with child groups (see the top of this file).
func (r *Runtime) parseTree(top *compiler.CompiledGroup, inputData string, vars map[string]interface{}) (groupFinish, bool, error) {
	root, groups := buildTree(top)
	if r.yangValidator != nil {
		for _, g := range groups {
			if g.yang != "" {
				g.pathVars = r.pathVarsChecked(g.cg, g.path, g.yang)
			}
		}
		for _, g := range groups {
			g.litKeys = r.litKeysOfTree(g)
			if g.yang != "" {
				g.litKeys = r.withStarKey(g.cg, g.path, g.litKeys)
			} else if !boundInChain(g) {
				// No bound group covers it: its literal keys of a list a
				// bound group keys (#776 review, #777).
				g.litKeys = r.unboundLitKeys(g.cg, g.path)
			}
			g.dynKeys = r.dynKeysBelow(g)
			if g.yang == "" && !boundInChain(g) {
				// No bound group covers it: its dynamic keys below a
				// bound group's plain path (#808 review round 4).
				g.dynKeys = r.unboundDynKeys(g.cg, g.path)
			}
			r.dropCoveredLits(g)
		}
	}
	t := &treeRun{
		r:       r,
		top:     root,
		groups:  groups,
		in:      newInputLines(inputData),
		vars:    vars,
		obs:     r.smObs,
		nextDef: len(inputData) + 10000000,
		count:   make(map[*treeGroup]int),
		results: r.treeResults,
	}
	if t.results == nil {
		t.results = make(map[string]interface{})
	}
	t.ic = itemizeCtx{root: t.results, dyn: r.pathResolver.dynPathCache, keepRec: r.yangValidator != nil}

	// TTP's DATATEXT is "\n" + data + "\n\n", and run_re's top region is
	// DATATEXT[0:-1]. Regions are kept in DATATEXT offsets (input offset
	// + 1) so run_re's arithmetic carries over unchanged.
	t.runRe(root, 0, len(inputData)+2)
	return func() (interface{}, []yangJob, error) { return t.finish(len(inputData)) }, len(t.matches) > 0, nil
}

// finish assembles the records of the tree's matches and runs each through
// its group's pipeline as it is saved.
func (t *treeRun) finish(inputLen int) (interface{}, []yangJob, error) {
	r := t.r
	t.noteLineless()
	if len(t.matches) > 0 {
		if err := r.datumMatched(); err != nil {
			return nil, nil, err
		}
	}

	sort.Slice(t.matches, func(i, j int) bool {
		a, b := &t.matches[i], &t.matches[j]
		if a.spanStart != b.spanStart {
			return a.spanStart < b.spanStart
		}
		return t.rank(a) < t.rank(b)
	})

	asmGroups := make([]*asmGroup, len(t.groups))
	for i, tg := range t.groups {
		asmGroups[i] = tg.asm
	}
	asm := newTreeAssembler(asmGroups, t.obs != nil, t.save)
	asm.allOrder = t.r.keyOrder != nil
	asm.trackDropped = t.obs != nil && t.obs.detail
	if t.obs != nil {
		t.lastSM = make(map[*treeGroup]*smRecord)
		asm.credit = func(g *asmGroup, idx int) {
			tg := t.groups[g.id]
			if rec := t.lastSM[tg]; rec != nil {
				t.obs.addMatches(rec, tg.cg, t.matches, []int{idx}, nil)
				t.markUsed(idx)
			}
		}
	}
	for i := range t.matches {
		m := &t.matches[i]
		if err := asm.add(asmMatch{idx: i, group: m.group, pattern: m.patternIdx, start: m.spanStart, end: m.spanEnd, result: m.result, order: m.order, colReject: m.colReject}); err != nil {
			return nil, nil, err
		}
	}
	if t.obs != nil && t.obs.detail {
		t.used = make([]bool, len(t.matches))
	}
	if err := asm.finish(inputLen); err != nil {
		return nil, nil, err
	}
	for i, u := range t.used {
		if !u {
			m := &t.matches[i]
			t.obs.addUnused(t.groups[m.group].cg, m)
		}
	}
	if t.obs != nil {
		t.obs.headerRows(t.matches, func(m *patternMatch) *compiler.CompiledGroup { return t.groups[m.group].cg })
	}
	return t.result()
}

// markUsed marks matches a record took, with source map detail (used).
func (t *treeRun) markUsed(idx ...int) {
	for _, i := range idx {
		if i >= 0 && i < len(t.used) {
			t.used[i] = true
		}
	}
}

func (t *treeRun) rank(m *patternMatch) int {
	return t.groups[m.group].asm.patterns[m.patternIdx].rank
}

// matchIn appends the matches of pattern pi of tg in the region [startT,
// endT) (DATATEXT offsets) and returns them.
func (t *treeRun) matchIn(tg *treeGroup, pi, startT, endT int) []patternMatch {
	n := len(t.matches)
	var scope func(int) int
	if tg.parent != nil && tg.cg.Patterns[pi].ColumnHeaders != nil {
		scope = t.recordScope(tg.parent, startT-1)
	}
	t.matches = t.r.matchPattern(tg.cg, pi, tg.asm.id, t.in, startT-1, endT-1, t.vars, t.obs != nil, nil, scope, t.matches)
	return t.matches[n:]
}

// recordScope is the column() scope of a child of parent (ADR 0007): the
// lines of the parent record a value is in. That record starts at the
// nearest start match of parent at or above the value, and the region
// the child reads starts at lo (an input offset). A rejected start match
// counts too: the scope is never wider than the record.
func (t *treeRun) recordScope(parent *treeGroup, lo int) func(int) int {
	var starts []int
	for i := range t.matches {
		m := &t.matches[i]
		if m.group == parent.asm.id && slices.Contains(parent.start, m.patternIdx) {
			starts = append(starts, m.spanStart)
		}
	}
	sort.Ints(starts)
	return func(off int) int {
		i := sort.SearchInts(starts, off+1) - 1
		if i >= 0 && starts[i] > lo {
			return starts[i]
		}
		return max(lo, 0)
	}
}

// runRe ports run_re for tg on the region [start, end) of DATATEXT.
func (t *treeRun) runRe(tg *treeGroup, start, end int) {
	s := 0  // the lowest start match position, relative to start
	se := 0 // TTP's "start end": the end of the last start match
	e := -1 // the end of the last end match, relative to the new start
	found := false
	first := len(t.matches)

	// TTP's region start: start is a line's first character in DATATEXT
	// (one past the newline TTP's line regexes begin with), or 0 for the
	// whole input. A match of a line at input offset L starts at L in TTP.
	ttpOld := start - 1
	if ttpOld < 0 {
		ttpOld = 0
	}
	for _, pi := range tg.start {
		ms := t.matchIn(tg, pi, start, end)
		if len(ms) == 0 {
			continue
		}
		rel0 := ms[0].spanStart - ttpOld
		if s > rel0 || !found {
			found = true
			s = rel0
		}
		// TTP compares the relative start of the last match with se, which
		// holds an absolute end; the arithmetic is kept as is.
		last := ms[len(ms)-1]
		if se < last.spanStart-ttpOld && !tg.asm.patterns[pi].isLine {
			se = last.spanEnd + 1
		}
	}
	if found {
		start = ttpOld + s + 1
	}

	if !found {
		if t.hasStartReDefault(tg) {
			// TTP saves an empty record that processgrp fills with the
			// group's defaults. The record starts with the default()
			// values so the assembler keeps it (the pipeline adds the
			// rest), and the virtual start pattern (index len(Patterns))
			// keeps them even when the start line is a startempty one.
			result := make(map[string]interface{}, len(tg.defaults))
			for k, v := range tg.defaults {
				result[k] = t.r.shareDefault(tg.cg, t.r.resolveDefault(v, t.vars), v)
			}
			t.matches = append(t.matches, patternMatch{group: tg.asm.id, patternIdx: len(tg.cg.Patterns), spanStart: t.nextDef, spanEnd: t.nextDef, result: result})
			t.nextDef++
			if tg == t.top {
				t.topDefault = true
			}
		}
		for _, child := range tg.children {
			if len(tg.start) == 0 || t.hasStartReDefault(child) {
				t.runRe(child, start, end)
			}
		}
		return
	}

	// start is now the first start match's line start in DATATEXT, and
	// TTP's region start the newline before it.
	ttpStart := start - 1
	endSpan := 0 // the input end of the end match that sets e
	for _, pi := range tg.end {
		ms := t.matchIn(tg, pi, start, end)
		if len(ms) == 0 {
			continue
		}
		lastEnd := ms[len(ms)-1].spanEnd + 1 - ttpStart
		if e < lastEnd && lastEnd > se {
			e, endSpan = lastEnd, ms[len(ms)-1].spanEnd
		}
	}
	if e != -1 {
		end = ttpStart + e
		// Drop this group's matches that start past the last end match (a
		// _line_ start line can match there). The line right after the
		// end line starts at its newline, which is end, so it stays, as in
		// TTP's "span_start > end" (#139). A match's span leaves out the
		// line's trailing \r (#33), so on CRLF input that line starts past
		// end by the \r: after counts it, keeping the line as on LF input.
		after := end
		for i := endSpan; i < len(t.in.data) && t.in.data[i] == '\r'; i++ {
			after++
		}
		// Of the group's start matches of one line past the end, TTP
		// keeps the 2nd, 4th, ...: its list.remove inside a for loop
		// over the same list skips the item after each one it removes
		// (#181, runReScope.cutKeep). The matches of the line that
		// other groups added before are never removed and come first,
		// so they don't change which. The group's matches are in run_re's
		// order: start patterns in template order, then end patterns
		// (which never start past the end).
		var past pastLineCount
		kept := filterByLine(t.matches[first:], func(m *patternMatch) bool {
			return m.spanStart <= after || past.keep(m.spanStart)
		})
		t.matches = t.matches[:first+len(kept)]
	}

	for _, pi := range tg.ordinary {
		t.matchIn(tg, pi, start, end)
	}
	for _, child := range tg.children {
		t.runRe(child, start, end)
	}
}

// save is the assembler's emit: TTP's processgrp and save_curelements for
// one finished record.
func (t *treeRun) save(rec asmRecord) error {
	r := t.r
	tg := t.groups[rec.group.id]
	r.matchCollector.Clear()

	var smr *smRecord
	if t.obs != nil {
		smr = t.obs.recordTree(tg.cg, t.matches, rec.used, rec.dropped)
		t.lastSM[tg] = smr
		t.markUsed(rec.used...)
	}

	result := rec.result
	// A merge_with_last record is rebuilt on a copy of the group's last
	// saved record (TTP's reconstruct_last_element), processed, and merged
	// back into it.
	var target map[string]interface{}
	if rec.mergeWithLast {
		var err error
		if target, err = t.lastElement(tg, result); err != nil {
			return err
		}
		if target != nil {
			rebuilt := make(map[string]interface{}, len(target)+len(result))
			for k, v := range target {
				rebuilt[k] = v
			}
			for k, v := range result {
				rebuilt[k] = v
			}
			result = rebuilt
		}
	}

	pl := r.pipelineFor(tg.cg, t.vars)
	order := rec.order
	if target != nil {
		// TTP's reconstruct_last_element: target.copy(), then update
		// with the record.
		order = appendMissing(slices.Clone(r.keyOrder.Keys(target)), rec.order)
	}
	value, keep, itemized, err := r.runPipeline(pl, result, t.vars, rec.mergeWithLast, &t.ic, order)
	if err != nil {
		return err
	}
	if !keep {
		if smr != nil {
			smr.dropped = true
		}
		return nil
	}
	if itemized {
		return t.saveItem(tg, value, smr)
	}
	if m, ok := value.(map[string]interface{}); ok {
		return t.saveRecord(tg, m, smr, target)
	}
	return t.saveNonDict(tg, value, smr, rec.mergeWithLast)
}

// setRecordOrder records order, a record's keys in the order TTP's
// record has them (asmRecord.order), as rec's, with the group's defaults
// after them in template order, as TTP's processgrp adds them (#376, #414).
func (r *Runtime) setRecordOrder(rec map[string]interface{}, order []string, pl *groupPipeline) {
	if r.keyOrder == nil {
		return
	}
	r.keyOrder.Set(rec, appendMissing(slices.Clip(order), pl.defaultOrder))
}

// appendMissing appends to order the keys of more it lacks; order itself
// when it lacks none.
func appendMissing(order, more []string) []string {
	for _, k := range more {
		if !slices.Contains(order, k) {
			order = append(order, k)
		}
	}
	return order
}

// saveNonDict saves a group macro's result that is not a dict (#97) at
// tg's path, as TTP's save_curelements saves it: added to a list like a
// record, or failing the parse where TTP raises (saveCurElementsAt). A
// merge_with_last record fails, as _merge_recursively calls items() on it.
// Such a value has no children, so tg's child records go under it only if
// they find a dict (dict_by_path finds none, and saves them nowhere).
func (t *treeRun) saveNonDict(tg *treeGroup, value interface{}, smr *smRecord, mergeWithLast bool) error {
	if err := t.r.nonDictPathCheck(tg.path, value, t.vars); err != nil {
		return err
	}
	parts, ok := t.formPath(tg, nil)
	if !ok {
		if smr != nil {
			smr.dropped = true
		}
		return nil
	}
	if mergeWithLast {
		// _merge_recursively(E[-1], value) calls value.items(), except for
		// a falsy value at a list, which is not saved.
		if _, isList := lastItemListAt(t.results, parts); !isList || truthy(value) {
			return noAttr(value, "items")
		}
		return nil
	}
	if _, err := saveAt(t.results, parts, value, smr, t.obs, t.r.intKeys, t.r.keyOrder, t.r.writes(), tg.cg); err != nil {
		return err
	}
	t.mergedYANG.hint(t.results, parts, value, tg)
	t.markSaved(tg)
	t.count[tg]++
	return nil
}

// topLevel reports whether tg's records go to the top group's path: the top
// group's own, and those of an anonymous child (TTP gives it its parent's
// path).
func (t *treeRun) topLevel(tg *treeGroup) bool {
	return len(tg.rel) == 0 && !tg.abs
}

// saveRecord saves one processed record of tg at its own path in the input's
// results, as TTP's save_curelements does: the path is formed from the
// record's values (form_path, which drops the record when a path variable
// has no value), and dict_by_path follows the last item of every list on the
// way, so a child record goes under the last record at its parent's path. A
// merge_with_last record (target set) is merged into target.
func (t *treeRun) saveRecord(tg *treeGroup, m map[string]interface{}, smr *smRecord, target map[string]interface{}) error {
	var taken map[string]interface{}
	var dynVals map[string]interface{}
	if t.r.yangValidator != nil && target == nil {
		if tg.yang != "" {
			taken = takenPathValues(tg.path, m, tg.pathVars)
		}
		dynVals = t.r.pathVarValues(tg.path, m, t.vars)
	}
	parts, ok := t.formPath(tg, m)
	if !ok {
		if smr != nil {
			smr.dropped = true
		}
		return nil
	}
	if target != nil {
		var before *smShape
		var notes *mergeNotes
		if smr != nil {
			before = withLastSnapshot(target, m)
			if t.obs.detail {
				notes = new(mergeNotes)
				t.obs.withLastOverwrites(notes, smr, target, m)
				notes.mergedWithLast(target, m)
				smr.noteVals(m)
			}
		}
		yw := t.r.writes()
		if yw != nil {
			wn := notes
			if wn == nil {
				wn = &mergeNotes{keysOnly: true}
				wn.mergedWithLast(target, m)
			}
			yw.noteSave(tg.cg, smr, wn, nil, saveMerged, true)
		}
		if err := mergeRecursively(target, m, t.r.intKeys, t.r.keyOrder); err != nil {
			return err
		}
		t.mergedYANG.hint(t.results, parts, m, tg)
		if notes != nil {
			// The record's values replace the target's (#718 review B1),
			// so a "_" merge that replaces one of them later is tied to
			// this record's lines; the values it replaced are tied to
			// their writers' lines (#719).
			t.obs.noteMerge(smr, notes)
		}
		if smr != nil {
			// A macro on the record returns copies of the child records
			// already saved in target, which the merge puts in their
			// place (#187).
			t.obs.rebindCopies(before, target)
			if owner := t.obs.owners.at(target); owner != nil {
				smr.alias = owner
			} else {
				// A map no record was saved as (one dict_by_path made):
				// the source map finds it in the results.
				smr.final = target
				smr.rel = locatePath(t.results, segmentKeys(parts))
			}
		}
		t.markSaved(tg)
		return nil
	}
	yrec := m
	merges := t.r.yangValidator != nil && parts[len(parts)-1].formatter == "**"
	if merges {
		// The merge updates m with the values already at the path; when
		// the map it merges into can't be found, YANG validates the
		// record's own fields as it was parsed.
		yrec = copyRecord(m)
	}
	var snap mergeSnapshot
	if merges {
		snap = t.mergedYANG.before(tg.cg, lastMapAt(t.results, parts))
	}
	pre := t.r.nullKeysBefore(t.results, parts, m)
	if saved, err := saveAt(t.results, parts, m, smr, t.obs, t.r.intKeys, t.r.keyOrder, t.r.writes(), tg.cg); !saved || err != nil {
		if err == nil && tg.yang != "" && t.r.yangStarKey[tg.cg] != "" {
			// An empty record at a key followed by '*' leaves an empty
			// list there: the map is still the list's entries (#752).
			t.r.noteDynKeys(tg.cg, t.results, tg.path, parts, dynVals, smr, t.boundPaths(tg), tg.litKeys, tg.dynKeys)
		}
		return err
	}
	if tg.yang != "" {
		t.r.noteSavedIn(tg.cg, t.results)
	}
	t.r.noteDynKeys(tg.cg, t.results, tg.path, parts, dynVals, smr, t.boundPaths(tg), tg.litKeys, tg.dynKeys)
	t.mergedYANG.hint(t.results, parts, m, tg)
	noteYANG := true
	if merges {
		// YANG validates the map the record merged into, as saved, once
		// per group: it holds the values the merges kept (the first of
		// each field), and what the records' child groups save into it
		// (#704).
		if into := lastMapAt(t.results, parts); into != nil {
			yrec, noteYANG = t.mergedYANG.add(tg.cg, into, snap, yrec, smr)
		}
	}
	if noteYANG {
		t.pathVals.note(yrec, taken)
		t.r.noteFormed(yrec, taken, parts)
	}
	if t.r.yangValidator != nil {
		key := t.yangKey(tg)
		t.r.noteNullKeys(tg.cg, key, tg.yang, t.results, parts, smr, pre)
		t.r.noteAfterPlace(tg.cg, key, tg.yang, tg.nesting(), t.results, tg.path, parts)
		if tg.yang != "" {
			t.r.noteNullInto(tg.cg, t.results, parts, m, yrec)
		}
		if t.r.notesPlaces() {
			counts := tg == t.top && t.r.countsPlaces(tg.cg, tg.path)
			t.r.noteYANGPlace(tg.cg, key, t.results, parts, counts, tg == t.top && t.topDefault)
		}
	}
	if t.topLevel(tg) {
		t.top0 = append(t.top0, m)
	}
	t.markSaved(tg)
	t.count[tg]++
	if noteYANG {
		t.noteYANG(tg, yrec, smr)
	}
	return nil
}

// saveItem saves an itemized value: itemize changes the record's path to end
// in "*", so the values form a list at the group's path.
func (t *treeRun) saveItem(tg *treeGroup, item interface{}, smr *smRecord) error {
	parts, ok := t.formPath(tg, nil)
	if !ok {
		if smr != nil {
			smr.dropped = true
		}
		return nil
	}
	parts[len(parts)-1].formatter = "*"
	rec := t.ic.rec // the record item came from, for YANG
	if saved, err := saveAt(t.results, parts, item, smr, t.obs, t.r.intKeys, t.r.keyOrder, t.r.writes(), tg.cg); !saved || err != nil {
		return err
	}
	t.r.noteItem(tg.cg, t.results, parts, item)
	t.mergedYANG.hint(t.results, parts, item, tg)
	t.markSaved(tg)
	if tg == t.top {
		t.isItemized = true
		t.itemized = append(t.itemized, item)
	}
	if rec != nil {
		if len(tg.children) > 0 {
			// The record's child groups find no dict to save into (the
			// path holds the itemized values), so YANG checks only the
			// fields the record holds.
			t.yangIncomplete.set(rec, true)
		}
		t.noteYANG(tg, rec, smr)
	}
	return nil
}

// yangKey is the key of tg's YANG validation results: its label, and,
// for a child group, the index of the record of the nearest ancestor that
// has records.
func (t *treeRun) yangKey(tg *treeGroup) string {
	if tg.parent == nil {
		return tg.cg.Name
	}
	return fmt.Sprintf("%s[%d]", tg.label, t.parentIndex(tg))
}

// labelTree sets the label of tg and the groups below it: a group's name,
// or, for a child group without a name=, its parent's label and
// "(unnamed)" (#714), as a bare "[0]" names no group; when its parent has
// several, "(unnamed N)", N counting them from 1 in template order, so
// each has a label of its own (#727 review F2).
func labelTree(tg *treeGroup) {
	if !tg.anon {
		tg.label = tg.cg.Name
	}
	n := 0
	for _, c := range tg.children {
		if c.anon {
			n++
		}
	}
	i := 0
	for _, c := range tg.children {
		if c.anon {
			i++
			u := "(unnamed)"
			if n > 1 {
				u = fmt.Sprintf("(unnamed %d)", i)
			}
			if tg.label != "" {
				u = tg.label + " " + u
			}
			c.label = u
		}
		labelTree(c)
	}
}

// nesting is how deep tg is in its template: 0 for the top group.
func (tg *treeGroup) nesting() int {
	n := 0
	for p := tg.parent; p != nil; p = p.parent {
		n++
	}
	return n
}

// parentIndex is the index of the parent record a child group's record
// is saved in, as its key in the validation results names it.
func (t *treeRun) parentIndex(tg *treeGroup) int {
	for p := tg.parent; p != nil; p = p.parent {
		if n := t.count[p]; n > 0 {
			return n - 1
		}
	}
	return 0
}

// noteYANG collects rec, a record of tg as it was parsed whose smRecord is
// smr, for YANG validation: at the top group's path, or in the list of
// tg's records under their parent record.
func (t *treeRun) noteYANG(tg *treeGroup, rec map[string]interface{}, smr *smRecord) {
	if t.r.yangValidator == nil {
		return
	}
	if t.topLevel(tg) && t.top.yang != "" {
		t.topYang = append(t.topYang, rec)
		if t.obs != nil {
			t.topYangSM = append(t.topYangSM, smr)
		}
	}
	if tg.yang != "" && tg.parent != nil {
		key := yangKey{g: tg, parent: t.parentIndex(tg)}
		if t.yangLists == nil {
			t.yangLists = make(map[yangKey][]map[string]interface{})
		}
		if _, seen := t.yangLists[key]; !seen {
			t.yangOrder = append(t.yangOrder, key)
		}
		t.yangLists[key] = append(t.yangLists[key], rec)
		if t.obs != nil {
			if t.yangSMs == nil {
				t.yangSMs = make(map[yangKey][]*smRecord)
			}
			t.yangSMs[key] = append(t.yangSMs[key], smr)
		}
	}
}

// lastElement is the record a merge_with_last record of tg merges into: the
// last item at tg's path in the input's results, or nil. The path is formed
// as TTP's reconstruct_last_element forms it, from rec first.
//
// It fails when that item is a group macro's result that is not a dict
// (#97): reconstruct_last_element calls copy() and update() on it.
func (t *treeRun) lastElement(tg *treeGroup, rec map[string]interface{}) (map[string]interface{}, error) {
	parts, ok := t.formPath(tg, rec)
	if !ok {
		return nil, nil
	}
	switch item := lastItemAt(t.results, parts).(type) {
	case nil, map[string]interface{}:
		m, _ := item.(map[string]interface{})
		return m, nil
	case []interface{}:
		return nil, noAttr(item, "update")
	default:
		return nil, noAttr(item, "copy")
	}
}

// lastMapAt is the last item at parts below root, as a map, or nil when
// there is none. It creates nothing.
func lastMapAt(root map[string]interface{}, parts []pathPart) map[string]interface{} {
	m, _ := lastItemAt(root, parts).(map[string]interface{})
	return m
}

// lastItemAt is the last item at parts below root (the element there, or
// its list's last item), or nil when there is none. It creates nothing.
func lastItemAt(root map[string]interface{}, parts []pathPart) interface{} {
	var cur interface{} = root
	for _, key := range walkKeys(parts) {
		m, ok := lastMap(cur)
		if !ok {
			return nil
		}
		cur, ok = m[key]
		if !ok {
			return nil
		}
	}
	if l, ok := cur.([]interface{}); ok {
		if len(l) == 0 {
			return nil
		}
		return l[len(l)-1]
	}
	return cur
}

// lastItemListAt reports whether the element at parts below root is a
// list. It creates nothing.
func lastItemListAt(root map[string]interface{}, parts []pathPart) ([]interface{}, bool) {
	var cur interface{} = root
	for _, key := range walkKeys(parts) {
		m, ok := lastMap(cur)
		if !ok {
			return nil, false
		}
		if cur, ok = m[key]; !ok {
			return nil, false
		}
	}
	l, ok := cur.([]interface{})
	return l, ok
}

// walkKeys is the keys dict_by_path walks for parts: a "_" segment is
// skipped, and the segment after it taken as a key even when it is "_"
// too; a "_" last segment ends the path.
func walkKeys(parts []pathPart) []string {
	keys := make([]string, 0, len(parts))
	for i := 0; i < len(parts); i++ {
		if parts[i].key == "_" {
			if i == len(parts)-1 {
				break
			}
			i++
		}
		keys = append(keys, parts[i].key)
	}
	return keys
}

// lastMap is v, or the last item of v if v is a list, as a map.
func lastMap(v interface{}) (map[string]interface{}, bool) {
	if l, ok := v.([]interface{}); ok {
		if len(l) == 0 {
			return nil, false
		}
		v = l[len(l)-1]
	}
	m, ok := v.(map[string]interface{})
	return m, ok
}

// pathValues maps a saved record (by identity) to the values of its path
// variables that forming its path removed from it and YANG validates with
// it (see takenPathValues).
// An entry holds its record (mapTable): a record the parse drops after
// noting it can't pass its values to a later record given its memory.
type pathValues mapTable[map[string]interface{}]

// takenPathValues is the values in m of the variables of the path segs
// that YANG validates with the group's records (keys, see
// yang.Validator.PathVarChecked), which formPath removes from m, or nil
// when m has none. A path variable becomes a key in the output, not a
// field of the record, so one the schema can't judge there isn't
// validated as a field (#713): only a leaf the bound node defines, or a
// key of a list above it, is. A value the output holds as a field (a
// "**" record merged into a dict that has it) is in the dict validated,
// so it is checked there.
func takenPathValues(segs []string, m map[string]interface{}, keys []string) map[string]interface{} {
	if len(keys) == 0 {
		return nil
	}
	var taken map[string]interface{}
	for _, seg := range segs {
		if !strings.Contains(seg, "{{") {
			continue
		}
		for _, sub := range dynPathVarRe.FindAllStringSubmatch(seg, -1) {
			if !slices.Contains(keys, sub[1]) {
				continue
			}
			if v, ok := m[sub[1]]; ok {
				if taken == nil {
					taken = make(map[string]interface{})
				}
				taken[sub[1]] = v
			}
		}
	}
	return taken
}

// note records taken as the path values removed from the saved record m.
func (pv *pathValues) note(m map[string]interface{}, taken map[string]interface{}) {
	if len(taken) == 0 {
		return
	}
	(*mapTable[map[string]interface{}])(pv).set(m, taken)
}

// of is the path values noted for m, or nil.
func (pv pathValues) of(m map[string]interface{}) map[string]interface{} {
	return mapTable[map[string]interface{}](pv).at(m)
}

// restore is m as YANG validates it: a copy with its removed path values
// back, or m itself when forming its path removed none.
func (pv pathValues) restore(m map[string]interface{}) map[string]interface{} {
	taken := pv.of(m)
	if len(taken) == 0 {
		return m
	}
	c := make(map[string]interface{}, len(m)+len(taken))
	for k, v := range m {
		c[k] = v
	}
	for k, v := range taken {
		if _, ok := c[k]; !ok {
			c[k] = v
		}
	}
	return c
}

// restoreAll restores each record of records (see restore).
func (pv pathValues) restoreAll(records []map[string]interface{}) []map[string]interface{} {
	if len(pv) == 0 {
		return records
	}
	out := make([]map[string]interface{}, len(records))
	for i, m := range records {
		out[i] = pv.restore(m)
	}
	return out
}

// pathPart is one resolved path segment and its formatter ("", "*" or
// "**").
type pathPart struct {
	key       string
	formatter string
}

// formPath forms tg's whole path for record m (see Runtime.formPath).
func (t *treeRun) formPath(tg *treeGroup, m map[string]interface{}) ([]pathPart, bool) {
	return t.r.formPath(tg.path, m, t.vars)
}

// formPath ports TTP's form_path for a path's segments (split on "." with
// their formatters, unresolved). A segment's formatter is its trailing "*"s,
// counted before its {{ variables }} are substituted, and the path is split
// before they are, so a value with a "." or a trailing "*" stays one key
// (#76). Each variable takes the record m's value (removed from m and kept
// in the input's dynamic-path cache), else the cache's, else a recorded
// var's or a template variable's. It fails (TTP drops the record) when a
// variable has no value, which is also the case when a group function or
// macro removed it from the record. With dynamic_path_key_to_int a key of
// digits is the decimal text of the int TTP makes of it
// (IntKeys.normalize), but for one after a "_", which TTP's dict_by_path
// doesn't convert.
func (r *Runtime) formPath(segs []string, m map[string]interface{}, vars map[string]interface{}) ([]pathPart, bool) {
	parts := make([]pathPart, 0, len(segs))
	for i, seg := range segs {
		key := strings.TrimRight(seg, "*")
		formatter := seg[len(key):]
		if strings.Contains(key, "{{") {
			var ok bool
			key, ok = r.resolveSegment(key, m, vars)
			if !ok {
				return nil, false
			}
		}
		if r.intKeys != nil && (i == 0 || parts[i-1].key != "_") {
			key = r.intKeys.normalize(key)
		}
		parts = append(parts, pathPart{key: key, formatter: formatter})
	}
	return parts, true
}

// resolveSegment substitutes the {{ variables }} of one path segment (see
// formPath). Like TTP, it finds them with {{\s*(\S+)\s*}} in the segment,
// so "{{x}}{{y}}" names one variable "x}}{{y" that has no value.
func (r *Runtime) resolveSegment(seg string, m map[string]interface{}, vars map[string]interface{}) (string, bool) {
	dyn := r.pathResolver.dynPathCache
	for _, sub := range dynPathVarRe.FindAllStringSubmatch(seg, -1) {
		name := sub[1]
		var value interface{}
		if v, ok := m[name]; ok {
			value = v
			dyn[name] = v
			delete(m, name)
		} else if v, ok := dyn[name]; ok {
			value = v
		} else if v, ok := vars[name]; ok {
			value = v
		} else {
			return "", false
		}
		seg = strings.ReplaceAll(seg, sub[0], call.Str(value))
	}
	return seg, true
}

// saveAt saves data (a record, or an itemized value) at parts below root
// with saveCurElements and tells smr (nil when source maps are off) where it
// went: a record stored as itself is found by identity, one merged into a
// record's map takes that record's path, and anything else gets the path it
// was stored at. It reports whether data was stored (an empty record or
// value is not added to a list), and fails where TTP raises saving a value
// that is not a dict (saveCurElementsAt).
func saveAt(root map[string]interface{}, parts []pathPart, data interface{}, smr *smRecord, obs *smObserver, ik *IntKeys, ko *keyorder.Table, yw *yangWrites, group *compiler.CompiledGroup) (bool, error) {
	// An empty record already at the path is filled by data (TTP updates
	// it; saveCurElements stores data in its place), so its matches belong
	// to data's record.
	var empty map[string]interface{}
	_, isMap := data.(map[string]interface{})
	// fresh is set when there is no element at parts, or an empty one, so
	// that a macro's list of pairs (not a dict) fills it.
	fresh := false
	if smr != nil {
		el := lastMapAt(root, parts)
		if el != nil && len(el) == 0 {
			empty = el
		}
		fresh = !isMap && len(el) == 0 && parts[len(parts)-1].key != "_"
	}
	var notes *mergeNotes
	if smr != nil && obs != nil && obs.detail {
		notes = new(mergeNotes)
		smr.noteVals(data)
	} else if yw != nil {
		// The check after the save wants the fields the save wrote
		// (yang_aftersave.go).
		notes = &mergeNotes{keysOnly: true}
	}
	saved, at, err := saveCurElementsAt(root, parts, data, ik, ko, notes)
	if err != nil {
		return false, err
	}
	yw.noteSave(group, smr, notes, data, saved, false)
	if notes != nil && !notes.keysOnly {
		if dm, ok := data.(map[string]interface{}); ok && saved == saveStored {
			// The record is the dict now: it wrote every field of it.
			notes.wrote(dm, dm, true)
		}
		obs.noteMerge(smr, notes)
	}
	if saved == saveSkipped {
		if smr != nil {
			smr.dropped = true
		}
		return false, nil
	}
	if smr == nil {
		return true, nil
	}
	if m, ok := data.(map[string]interface{}); ok {
		if saved == saveStored {
			smr.final = m
			obs.owners.set(m, smr)
			if empty != nil && mapID(empty) != mapID(m) {
				if prev := obs.owners.at(empty); prev != nil && prev != smr {
					prev.alias = smr
				}
				// m took empty's place in the results, so no record owns
				// empty any more.
				obs.owners.del(empty)
			}
			return true, nil
		}
		if el := lastMapAt(root, at); el != nil {
			if owner := obs.owners.at(el); owner != nil && owner != smr {
				smr.alias = owner
				return true, nil
			}
		}
	} else if el := lastMapAt(root, at); fresh && saved == saveMerged && len(el) > 0 {
		// A macro's list of pairs filled the empty element (#97): the
		// element is this record's, found by identity once a later record
		// turns the path into a list.
		if owner := obs.owners.at(el); owner != nil && owner != smr {
			smr.alias = owner
			return true, nil
		}
		smr.final = el
		obs.owners.set(el, smr)
		return true, nil
	}
	smr.rel = locatePath(root, segmentKeys(at))
	if _, isMap := data.(map[string]interface{}); !isMap && saved == saveStored {
		// A value that is not a dict can't be found by identity: its slot
		// finds it once a later record turns a dict on its path into a list.
		smr.slot = locateSlot(root, segmentKeys(at))
	}
	return true, nil
}

// incomplete reports which of recs, records YANG validates, hold only some
// of their data (yangIncomplete), or is nil when all are complete.
func (t *treeRun) incomplete(recs []map[string]interface{}) func(int) bool {
	var flags []bool
	for i, rec := range recs {
		if t.yangIncomplete.at(rec) {
			if flags == nil {
				flags = make([]bool, len(recs))
			}
			flags[i] = true
		}
	}
	if flags == nil {
		return nil
	}
	return func(i int) bool { return i < len(flags) && flags[i] }
}

// result is the top group's result, as parseGroup returns it: its records
// (each already saved at its own path in the input's results), or the
// itemized values, or nil when it saved nothing. It also validates the
// tree's YANG paths.
func (t *treeRun) result() (interface{}, []yangJob, error) {
	r := t.r
	var jobs []yangJob
	if r.yangValidator != nil {
		t.mergedYANG.finish(t.r)
		linelessJobs := t.linelessJobs()
		if t.top.yang != "" && len(t.topYang) > 0 {
			jobs = append(jobs, yangJob{key: t.top.cg.Name, path: t.top.yang, name: t.top.cg.Name, group: t.top.cg,
				data: oneMerged(r, t.mergedYANG, t.top.cg, r.restoreAll(t.pathVals, t.topYang), t.topYang), loc: yangLocator(t.topYangSM), incomplete: t.incomplete(t.topYang),
				secondary: t.mergedYANG.secondary(r, t.top.cg, t.topYang)})
		}
		for _, key := range t.yangOrder {
			recs := t.yangLists[key]
			list := r.restoreAll(t.pathVals, recs)
			var data interface{} = list
			if len(list) == 1 {
				data = list[0]
			}
			jobs = append(jobs, yangJob{key: fmt.Sprintf("%s[%d]", key.g.label, key.parent), path: key.g.yang, name: key.g.label, group: key.g.cg, data: data,
				loc: yangLocator(t.yangSMs[key]), incomplete: t.incomplete(recs), nesting: key.g.nesting(),
				secondary: t.mergedYANG.secondary(r, key.g.cg, recs)})
		}
		jobs = append(jobs, linelessJobs...)
	}
	if t.isItemized {
		return t.itemized, jobs, nil
	}
	if len(t.top0) == 0 {
		return nil, jobs, nil
	}
	return t.top0, jobs, nil
}

// saveResult says what saveCurElements did with a record.
type saveResult uint8

const (
	saveMerged  saveResult = iota // merged into a map already at the path
	saveStored                    // stored as itself
	saveSkipped                   // not stored: an empty record for a list
)

// saveCurElements ports save_curelements for a record saved at parts below
// root (the top group's last record).
func saveCurElements(root map[string]interface{}, parts []pathPart, data interface{}, ik *IntKeys, ko *keyorder.Table) (saveResult, error) {
	saved, _, err := saveCurElementsAt(root, parts, data, ik, ko, nil)
	return saved, err
}

// saveCurElementsAt is saveCurElements, also returning the path data went
// to: parts, except when value_to_list merged data at a null path, which it
// reads without parts' leading "_" (see below).
//
// data may be a group macro's result that is not a dict (#97). As in TTP,
// such a value is added to a list like a record, and saving it where TTP
// calls a dict method on it raises: it updates an empty element (any value
// but an empty string or list, or a list of pairs, raises), it merges into
// a "**" or "_" path, and so on (pyDictUpdate).
//
// When notes is not nil, it gets what the save did to a dict already in
// the results (mergeNotes): the fields of data a "**" merge dropped
// because the element held a different value, which TTP keeps (#708); the
// values a "_" merge replaced with a different one of data's (#715); and
// the fields data put into such a dict.
func saveCurElementsAt(root map[string]interface{}, parts []pathPart, data interface{}, ik *IntKeys, ko *keyorder.Table, notes *mergeNotes) (saveResult, []pathPart, error) {
	orig := parts
	parts = append([]pathPart(nil), parts...)
	e, err := dictByPath(parts, root, ik, ko, notes)
	if err != nil {
		return saveSkipped, orig, err
	}
	// dict_by_path pops a leading "_" from the record's own PATH list when
	// more follows, so value_to_list below sees the path without it.
	if len(parts) > 1 && parts[0].key == "_" {
		parts = parts[1:]
	}
	dataMap, isMap := data.(map[string]interface{})
	switch el := e.(type) {
	case nil:
		// The path runs into a value that is not a dict, such as a parent
		// macro's string (#97): dict_by_path finds no element, and the
		// record is saved nowhere.
		return saveSkipped, orig, nil
	case *listRef:
		if !truthy(data) {
			return saveSkipped, orig, nil
		}
		*el.list = append(*el.list, data)
		el.store()
		notes.turn(el.dict, el.key)
		return saveStored, orig, nil
	case map[string]interface{}:
		switch {
		case parts[len(parts)-1].formatter == "**":
			if !isMap {
				// result_data.update(E)
				return saveSkipped, orig, noAttr(data, "update")
			}
			// TTP keeps a str key of data apart from an int key of el.
			if err := ik.strKeysOnto(el, dataMap); err != nil {
				return saveSkipped, orig, err
			}
			if notes != nil {
				if !notes.keysOnly {
					notes.drops = appendMergeDrops(notes.drops, el, dataMap)
				}
				notes.wrote(el, dataMap, false)
			}
			// TTP's data.update(E); E.update(data): E keeps its values
			// and gains data's other keys, in data's order. Only data's
			// keys are walked, not E's (#725): E may hold every earlier
			// record's child groups. data, which TTP leaves holding all of
			// E, is not read after the save.
			ko.UpdateMissing(el, dataMap)
			for k, v := range dataMap {
				if _, ok := el[k]; !ok {
					el[k] = v
				}
			}
		case len(el) != 0:
			if err := ik.checkValueToList(parts); err != nil {
				return saveSkipped, orig, err
			}
			if err := valueToList(root, parts, data, ik, ko, notes); err != nil {
				return saveSkipped, orig, err
			}
			if parts[len(parts)-1].key == "_" {
				// A null path merges data into the element at parts
				// instead (the root for "_._").
				return saveMerged, parts, nil
			}
			return saveStored, orig, nil
		case isMap:
			// TTP updates the empty element; storing the record itself
			// keeps its identity for the source map.
			if replaceEmpty(root, parts, el, dataMap) {
				return saveStored, orig, nil
			}
			if notes != nil {
				notes.wrote(el, dataMap, true)
			}
			ko.Update(el, dataMap)
			for k, v := range dataMap {
				el[k] = v
			}
		default:
			if notes != nil {
				if pm, ok := pairsMap(data); ok {
					notes.wrote(el, pm, true)
				} else {
					notes.untracked = append(notes.untracked, el)
				}
			}
			if err := pyDictUpdate(el, data, ko); err != nil {
				return saveSkipped, orig, err
			}
		}
	}
	return saveMerged, orig, nil
}

// listRef is a list found by dictByPath, with a way to store it back after
// appending (Go slices are values).
type listRef struct {
	list  *[]interface{}
	store func()
	// dict and key are where the list is.
	dict map[string]interface{}
	key  string
}

func truthy(v interface{}) bool {
	switch t := v.(type) {
	case nil:
		return false
	case map[string]interface{}:
		return len(t) > 0
	case []interface{}:
		return len(t) > 0
	case string:
		return t != ""
	case bool:
		return t
	case int:
		return t != 0
	case int64:
		return t != 0
	case float64:
		return t != 0
	}
	return true
}

// dictByPath ports dict_by_path: it walks parts from element, creating
// missing keys as list_to_dict_fwd does and entering the last item of every
// list, and returns the element at the end (a map, or a *listRef). With ik
// (dynamic_path_key_to_int) it records the keys TTP makes ints.
func dictByPath(parts []pathPart, element map[string]interface{}, ik *IntKeys, ko *keyorder.Table, notes *mergeNotes) (interface{}, error) {
	cur := element
	for i := 0; i < len(parts); i++ {
		name := parts[i].key
		strKey := false
		if name == "_" {
			if i == len(parts)-1 {
				return cur, nil
			}
			i++
			name = parts[i].key
			// dict_by_path doesn't convert the key after a "_": a str of
			// digits finds only a str key; else list_to_dict_fwd adds the
			// int key and ELEMENT[name] raises.
			if _, isInt, _ := pymethod.PathKeyInt(name); isInt && ik != nil {
				if _, present := cur[name]; !present || ik.isInt(cur, name) {
					return nil, pyExc("KeyError", "%s", call.Repr(name))
				}
				strKey = true
			}
		}
		v, ok := cur[name]
		if !ok {
			branch, err := listToDictFwd(parts[i:], ik)
			if err != nil {
				return nil, err
			}
			ko.Add(cur, name)
			for k, nv := range branch {
				cur[k] = nv
				notes.turn(cur, k)
			}
			v = cur[name]
		}
		if !strKey {
			if err := ik.pathKey(cur, name, ok); err != nil {
				return nil, err
			}
		}
		if i == len(parts)-1 {
			if l, ok := v.([]interface{}); ok {
				c, key := cur, name
				ref := &listRef{list: &l, dict: c, key: key}
				ref.store = func() { c[key] = *ref.list }
				return ref, nil
			}
			if m, ok := v.(map[string]interface{}); ok {
				return m, nil
			}
			return nil, nil
		}
		switch t := v.(type) {
		case map[string]interface{}:
			cur = t
		case []interface{}:
			if len(t) == 0 {
				m, err := listToDictFwd(parts[i+1:], ik)
				if err != nil {
					return nil, err
				}
				for k := range m {
					if err := ik.pathKey(m, k, false); err != nil {
						return nil, err
					}
				}
				t = append(t, m)
				cur[name] = t
				notes.turn(cur, name)
			}
			last, ok := t[len(t)-1].(map[string]interface{})
			if !ok {
				return nil, nil
			}
			cur = last
		default:
			return nil, nil
		}
	}
	return cur, nil
}

// listToDictFwd ports list_to_dict_fwd: the nested branch for parts, with a
// list where a segment ends in a single "*". The branch's top key is
// recorded in ik by the caller, which moves it into its map.
func listToDictFwd(parts []pathPart, ik *IntKeys) (map[string]interface{}, error) {
	if len(parts) == 0 {
		return map[string]interface{}{}, nil
	}
	// TTP's list_to_dict_fwd means to skip a "_" here too, but it compares
	// the (key, formatter) tuple with "_", so a "_" is always a key.
	name := parts[0].key
	var inner interface{}
	if parts[0].formatter == "*" && len(parts) == 1 {
		inner = []interface{}{}
		if name == "_" {
			// A backing array of its own, so the stray "_" list a null
			// segment makes has an identity (nullValueID).
			inner = make([]interface{}, 0, 1)
		}
	} else {
		sub, err := listToDictFwd(parts[1:], ik)
		if err != nil {
			return nil, err
		}
		for k := range sub {
			if err := ik.pathKey(sub, k, false); err != nil {
				return nil, err
			}
		}
		inner = sub
		if parts[0].formatter == "*" {
			inner = []interface{}{sub}
		}
	}
	return map[string]interface{}{name: inner}, nil
}

// valueToList ports value_to_list: the map at parts below data becomes a
// list holding it and result; with a "_" last segment result is merged into
// it instead, and notes (when not nil) gets the values that merge replaced
// and the fields it wrote (mergeNotes).
func valueToList(data map[string]interface{}, parts []pathPart, result interface{}, ik *IntKeys, ko *keyorder.Table, notes *mergeNotes) error {
	var cur interface{} = data
	for i := 0; i < len(parts); i++ {
		name := parts[i].key
		if name == "_" {
			if i == len(parts)-1 {
				m, ok := lastMap(cur)
				if !ok {
					if l, isList := cur.([]interface{}); isList && len(l) > 0 {
						// DATA[-1].update(result) on an item that is not a
						// dict (a macro's result).
						return noAttr(l[len(l)-1], "update")
					}
					return nil
				}
				if err := ik.strKeysOnto(m, result); err != nil {
					return err
				}
				if notes != nil {
					rm, ok := result.(map[string]interface{})
					if !ok {
						// A macro's list of pairs: the fields it sets, the
						// last pair winning (#718 round 2 B2).
						rm, ok = pairsMap(result)
					}
					if ok {
						if !notes.keysOnly {
							notes.overwrites = appendOverwrites(notes.overwrites, m, rm)
						}
						notes.wrote(m, rm, true)
					} else {
						notes.untracked = append(notes.untracked, m)
					}
				}
				return pyDictUpdate(m, result, ko)
			}
			i++
			name = parts[i].key
		}
		m, ok := lastMap(cur)
		if !ok {
			return nil
		}
		v, ok := m[name]
		if !ok {
			return nil
		}
		if i == len(parts)-1 {
			m[name] = []interface{}{v, result}
			notes.turn(m, name)
			return nil
		}
		cur = v
	}
	return nil
}

// replaceEmpty stores data in place of the empty map el found at parts below
// root, so the stored map is data itself. It reports whether it could.
func replaceEmpty(root map[string]interface{}, parts []pathPart, el, data map[string]interface{}) bool {
	if len(parts) == 0 || parts[len(parts)-1].key == "_" {
		return false
	}
	keys := walkKeys(parts)
	var cur interface{} = root
	for _, k := range keys[:len(keys)-1] {
		m, ok := lastMap(cur)
		if !ok {
			return false
		}
		cur = m[k]
	}
	m, ok := lastMap(cur)
	if !ok {
		return false
	}
	key := keys[len(keys)-1]
	if existing, ok := m[key].(map[string]interface{}); ok && mapID(existing) == mapID(el) {
		m[key] = data
		return true
	}
	return false
}

// mergeRecursively ports _merge_recursively: data's values go into element,
// merging into maps element already holds. A key of data that ik records
// as an int stays one in element.
func mergeRecursively(element, data map[string]interface{}, ik *IntKeys, ko *keyorder.Table) error {
	// TTP's element.get(nk) misses an int key for the str nk, and sets
	// the str key beside it.
	if err := ik.strKeysOnto(element, data); err != nil {
		return err
	}
	// In data's order, int keys and str keys (#406), the order new keys
	// go into element in.
	for _, k := range ko.Keys(data) {
		v := data[k]
		if dm, ok := v.(map[string]interface{}); ok {
			if em, ok := element[k].(map[string]interface{}); ok && len(em) > 0 {
				if err := ik.moved(data, element, k); err != nil {
					return err
				}
				if err := mergeRecursively(em, dm, ik, ko); err != nil {
					return err
				}
				continue
			}
		}
		if err := ik.moved(data, element, k); err != nil {
			return err
		}
		ko.Add(element, k)
		element[k] = v
	}
	return nil
}

// boundPaths is the bound groups whose path tg's path begins with,
// deepest first: tg and the groups above it, up to an outside group,
// whose path is its own, each with its results key for the record being
// saved (noteDynKeys).
func (t *treeRun) boundPaths(tg *treeGroup) []boundPath {
	var out []boundPath
	for x := tg; x != nil; x = x.parent {
		if x.yang != "" {
			out = append(out, boundPath{g: x.cg, n: len(x.path), key: t.yangKey(x), nesting: x.nesting()})
		}
		if x.abs {
			break
		}
	}
	return out
}
