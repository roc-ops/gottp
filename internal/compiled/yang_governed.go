package compiled

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/yang"
)

// Gate 2 checks every place in the output the bound schema governs,
// whichever group saved there (#734).
//
// The places checkAfterSave checks are the ones bound groups saved to. A
// value elsewhere under a bound node was silent: at a place only unbound
// groups saved to (the bound group matched nothing there, or an unbound
// parent turned the place's parent into a list and saved under its new
// entry), at a path with a '_' in the middle, at "_anonymous_", or in an
// input (per_input) where no bound group saved.
//
// A place is governed when it is at the output path of a bound group: the
// group's path (its parents' paths, then its own, as TTP saves it), with
// any trailing '_' segments dropped (they merge into the value before
// them). checkAfterSave walks each results map along each bound group's
// path, entering every key a dynamic segment ("{{ name }}") may have made,
// every dict entry of a list on the way (TTP saves a child under the last
// one, but every entry is in the output), and, at a '_' segment, both the
// value it merges into and a '_' key it may have left. Each place found
// that no bound group's save noted is checked as the node the group's
// yang= names, as checkPlace checks a noted place.
//
// Where the output's shape there doesn't match the schema, that is a
// warning, not a reason to skip: a list where the bound node is a
// container (its dict entries are each checked as an instance, as at a
// noted place), and a list at a segment of the path above it that stands
// for a container of the schema. A segment stands for a schema node when
// it and every segment after it, up to the place, name the node's data
// ancestors in order (the place itself stands for the bound node,
// whatever its name): "system.limits" bound to "am:system/limits" makes
// "system" the container "system"; a dynamic, '_' or "_anonymous_"
// segment, or another name, ends that.
//
// A place a bound group saved to, and a record or entry at a governed
// place that a group bound to another node saved, is that group's: its
// own checks cover it. So is a key a dynamic segment took that a group
// bound to another node names with its static path. A record no bound
// group saved is checked as the place's node when the place has one; when
// it could have several (groups bound to different nodes reach it, or an
// unbound group's static path names a dynamic segment's key), one
// warning says it can't be checked and names the candidates
// (splitPlace): never a guessed node, never silence.
//
// A finding at such a place that a check of the records, or the check of
// a noted place, saw already (as the same schema node) is not reported
// again (newAfterSave). A kept finding says where it is in the output and
// names the group that saved the value (or the node) there when that is
// known; it is at a line only when the line captured the value (the line
// rule of checkPlace), else at none. It is in the results of the bound
// group whose path the place is on.
//
// The walk is linear in the output: each bound group's walk enters only
// values on its path, and a value at most once per '_' expansion.

// govGroup is a bound group whose places checkAfterSave walks to.
type govGroup struct {
	cg      *compiler.CompiledGroup
	yang    string
	label   string // its label in the validation results (labelTree)
	nesting int
	// segs are the path's keys, formatters dropped, trailing '_'s too;
	// aligned[i] is the schema node segs[i] stands for, or nil.
	segs    []string
	aligned []*yang.Ancestor
}

// afterRoot is a results map checkAfterSave walks, and its input, for
// per_input results ("" otherwise).
type afterRoot struct {
	m     map[string]interface{}
	input string
}

// govClaim is a group whose path, with no dynamic segment up to there,
// reaches a place (full) or goes through it.
type govClaim struct {
	cg   *compiler.CompiledGroup
	yang string
	full bool
}

// boundGroups are the template's bound groups whose places are walked,
// computed once per parse, with the static paths every group's path
// reaches or goes through (w.claims).
func (r *Runtime) boundGroups(w *yangWrites) []*govGroup {
	if w.boundDone {
		return w.bound
	}
	w.boundDone = true
	if r.compiled == nil {
		return nil
	}
	w.claims = map[string][]govClaim{}
	for _, g := range r.compiled.Groups {
		if g.IsNested {
			continue
		}
		_, tgs := buildTree(g)
		for _, tg := range tgs {
			r.noteClaims(w, tg)
			if tg.yang == "" || r.yangValidator.SchemaNodeID(tg.yang) == 0 {
				continue
			}
			gg := &govGroup{cg: tg.cg, yang: tg.yang, label: tg.label, nesting: tg.nesting()}
			for _, s := range tg.path {
				gg.segs = append(gg.segs, strings.TrimRight(s, "*"))
			}
			for len(gg.segs) > 0 && gg.segs[len(gg.segs)-1] == "_" {
				gg.segs = gg.segs[:len(gg.segs)-1]
			}
			if len(gg.segs) == 0 {
				// "_" alone merges into the results themselves: the
				// group's records' own check is all there is.
				continue
			}
			gg.aligned = make([]*yang.Ancestor, len(gg.segs))
			anc := r.yangValidator.AncestorsOf(tg.yang)
			j := 0
			for i := len(gg.segs) - 2; i >= 0 && j < len(anc); i-- {
				if gg.segs[i] != anc[j].Name {
					break
				}
				gg.aligned[i] = &anc[j]
				j++
			}
			w.bound = append(w.bound, gg)
		}
	}
	return w.bound
}

// noteClaims notes the static paths tg's path reaches or goes through:
// its keys up to its first dynamic segment, '_' segments (which merge)
// left out.
func (r *Runtime) noteClaims(w *yangWrites, tg *treeGroup) {
	var keys []string
	for i, s := range tg.path {
		k := strings.TrimRight(s, "*")
		if dynPathVarRe.MatchString(k) {
			return
		}
		if k != "_" {
			keys = append(keys, k)
		}
		if len(keys) == 0 || (k == "_" && i < len(tg.path)-1) {
			continue
		}
		path := strings.Join(keys, ".")
		full := i == len(tg.path)-1
		list := w.claims[path]
		if !slices.ContainsFunc(list, func(c govClaim) bool { return c.cg == tg.cg && c.full == full }) {
			w.claims[path] = append(list, govClaim{cg: tg.cg, yang: tg.yang, full: full})
		}
	}
}

// govAt is a dict the walk of a bound group's path reached, where it is
// in the output (with list indices), its path of keys, and, for a branch
// a dynamic segment took to a key another group's static path names, the
// groups that make the node there uncertain.
type govAt struct {
	m       map[string]interface{}
	where   string
	path    string
	claimed []string
}

func joinWhere(where, key string) string {
	if where == "" {
		return key
	}
	return where + "." + key
}

// appendDicts appends v's dicts to next: v itself, or a list's dict
// entries, reached from at by key.
func appendDicts(next []govAt, v interface{}, at govAt, key string) []govAt {
	where, path := joinWhere(at.where, key), joinWhere(at.path, key)
	switch x := v.(type) {
	case map[string]interface{}:
		next = append(next, govAt{x, where, path, at.claimed})
	case []interface{}:
		for i, item := range x {
			if m, ok := item.(map[string]interface{}); ok {
				next = append(next, govAt{m, fmt.Sprintf("%s[%d]", where, i), path, at.claimed})
			}
		}
	}
	return next
}

// govPlace is a governed place: the bound groups whose paths reach it
// (one per YANG path), and the other groups whose static paths make the
// node there uncertain.
type govPlace struct {
	container map[string]interface{}
	key       string
	where     string
	groups    []*govGroup
	claimed   []string
}

// governedPlaces walks root (of input) along every bound group's path and
// returns the checks of the places there no bound group's save noted
// (afterPlace.gov), adding the shape warnings of the lists on the way and
// a warning for each place holding records whose node can't be told.
func (r *Runtime) governedPlaces(w *yangWrites, root map[string]interface{}, input string) []*afterPlace {
	if w.walked == nil {
		w.walked = map[uintptr]bool{}
	}
	if root == nil || w.walked[mapID(root)] {
		return nil
	}
	w.walked[mapID(root)] = true
	// The places bound groups saved to are theirs: checked by their own
	// checks there (whatever node another bound path names them), and a
	// list there is that group's (its shape is checked by
	// checkYANGShape, or the group binds a list).
	noted := map[afterPlaceKey]bool{}
	for _, p := range w.places {
		noted[afterPlaceKey{container: mapID(p.container), key: p.key}] = true
	}
	shaped := map[afterPlaceKey]bool{}
	byKey := map[afterPlaceKey]*govPlace{}
	var order []*govPlace
	for _, gg := range r.boundGroups(w) {
		cur := []govAt{{m: root}}
		for i, seg := range gg.segs {
			last := i == len(gg.segs)-1
			var next []govAt
			if seg == "_" {
				// The records merged into the value before the '_', or
				// went under a '_' key it left there.
				for _, at := range cur {
					next = append(next, at)
					next = appendDicts(next, at.m["_"], at, "_")
				}
				cur = next
				continue
			}
			keys := []string{seg}
			dynamic := dynPathVarRe.MatchString(seg)
			for _, at := range cur {
				if dynamic {
					keys = keys[:0]
					for k := range at.m {
						keys = append(keys, k)
					}
					sort.Strings(keys)
				}
				for _, k := range keys {
					v, ok := at.m[k]
					if !ok {
						continue
					}
					at := at
					if dynamic {
						skip, claimed := r.dynamicClaim(w, gg, joinWhere(at.path, k))
						if skip {
							continue
						}
						if len(claimed) > 0 {
							at.claimed = append(slices.Clip(at.claimed), claimed...)
						}
					}
					if last {
						pk := afterPlaceKey{container: mapID(at.m), key: k}
						if noted[pk] {
							continue
						}
						gp := byKey[pk]
						if gp == nil {
							gp = &govPlace{container: at.m, key: k, where: joinWhere(at.where, k)}
							byKey[pk] = gp
							order = append(order, gp)
						}
						if !slices.ContainsFunc(gp.groups, func(x *govGroup) bool { return x.yang == gg.yang }) {
							gp.groups = append(gp.groups, gg)
						}
						for _, c := range at.claimed {
							if !slices.Contains(gp.claimed, c) {
								gp.claimed = append(gp.claimed, c)
							}
						}
						continue
					}
					n := len(next)
					next = appendDicts(next, v, at, k)
					if _, list := v.([]interface{}); list && len(next)-n > 1 && gg.aligned[i] != nil && gg.aligned[i].Container && len(at.claimed) == 0 {
						sk := afterPlaceKey{container: mapID(at.m), key: k}
						if !shaped[sk] && !noted[sk] {
							shaped[sk] = true
							r.govShape(w, gg, gg.aligned[i], joinWhere(at.where, k), input, next[n:])
						}
					}
				}
			}
			cur = next
		}
	}
	var out []*afterPlace
	for _, gp := range order {
		out = append(out, r.splitPlace(w, gp, root, input)...)
	}
	return out
}

// dynamicClaim judges a key a dynamic segment of gg's path took, at path:
// skip when another group's static path names it and only groups bound
// to other nodes do (their own checks cover it); else the groups that
// make its node uncertain (an unbound group's path names it), or none.
func (r *Runtime) dynamicClaim(w *yangWrites, gg *govGroup, path string) (bool, []string) {
	var unbound []string
	other := false
	for _, c := range w.claims[path] {
		switch {
		case c.cg == gg.cg:
		case c.yang == "":
			if d := "the path of " + govGroupName(c.cg); !slices.Contains(unbound, d) {
				unbound = append(unbound, d)
			}
		case c.yang != gg.yang:
			other = true
		}
	}
	if len(unbound) > 0 {
		return false, unbound
	}
	return other, nil
}

// splitPlace turns a governed place into its checks: each entry (the
// value itself, or a list's dict entries) a bound group saved is checked
// as that group's node when a group bound to it governs the place, and
// left to its own checks when not; an entry no bound group saved is
// checked as the place's one node, or, where the place has several
// candidate nodes, reported in one warning as unchecked.
func (r *Runtime) splitPlace(w *yangWrites, gp *govPlace, root map[string]interface{}, input string) []*afterPlace {
	var entries []map[string]interface{}
	single := false
	switch v := gp.container[gp.key].(type) {
	case map[string]interface{}:
		entries, single = []map[string]interface{}{v}, true
	case []interface{}:
		for _, item := range v {
			if m, ok := item.(map[string]interface{}); ok {
				entries = append(entries, m)
			}
		}
	}
	if len(entries) == 0 {
		return nil
	}
	ambiguous := len(gp.groups) > 1 || len(gp.claimed) > 0
	assigned := map[*govGroup][]map[string]interface{}{}
	var unchecked []map[string]interface{}
	for _, e := range entries {
		if wr := w.stored.at(e); wr != nil && wr.group != nil && wr.group.Attributes["yang"] != "" {
			i := slices.IndexFunc(gp.groups, func(g *govGroup) bool { return g.yang == wr.group.Attributes["yang"] })
			if i >= 0 {
				assigned[gp.groups[i]] = append(assigned[gp.groups[i]], e)
			}
			continue // another node's record: its own checks
		}
		if ambiguous {
			unchecked = append(unchecked, e)
		} else {
			assigned[gp.groups[0]] = append(assigned[gp.groups[0]], e)
		}
	}
	var out []*afterPlace
	for _, gg := range gp.groups {
		es := assigned[gg]
		if len(es) == 0 {
			continue
		}
		out = append(out, &afterPlace{container: gp.container, key: gp.key, root: mapID(root), group: gg.cg, resKey: r.govKey(w, gg), path: gg.yang, nesting: gg.nesting, where: gp.where, gov: true, input: input, entries: es, single: single})
	}
	if len(unchecked) > 0 {
		var cands []string
		for _, gg := range gp.groups {
			cands = append(cands, fmt.Sprintf("'%s' (the node of %s)", gg.yang, govGroupName(gg.cg)))
		}
		cands = append(cands, gp.claimed...)
		gg := gp.groups[0]
		by := ""
		if names := w.savers(unchecked); len(names) > 0 {
			by = ", saved by " + strings.Join(names, " and ") + ","
		}
		msg := fmt.Sprintf("'%s' in the output%s can't be checked: nothing tells which YANG node the %d %s there%s %s: %s; bind the %s that saved %s, or give it a path of its own",
			gp.where, ofInput(input), len(unchecked), plural(len(unchecked), "record", "records"), by, plural(len(unchecked), "is", "are"), strings.Join(cands, " or "),
			plural(len(unchecked), "group", "groups"), plural(len(unchecked), "it", "them"))
		r.addGovFinding(r.govKey(w, gg), &yang.ValidationError{GroupName: gg.cg.Name, Path: gg.yang, Message: msg}, false)
	}
	return out
}

// govKey is the key of gg's validation results: the key its records'
// checks used, or its label.
func (r *Runtime) govKey(w *yangWrites, gg *govGroup) string {
	if k, ok := w.resKeys[gg.cg]; ok {
		return k
	}
	return gg.label
}

// govShape warns that the value at where, a segment of gg's path that
// stands for the container anc of the schema, is a list of entries.
func (r *Runtime) govShape(w *yangWrites, gg *govGroup, anc *yang.Ancestor, where, input string, entries []govAt) {
	ms := make([]map[string]interface{}, len(entries))
	for i, e := range entries {
		ms[i] = e.m
	}
	node := gg.yang[strings.LastIndex(gg.yang, "/")+1:]
	if i := strings.LastIndex(node, ":"); i >= 0 {
		node = node[i+1:]
	}
	msg := fmt.Sprintf("'%s' in the output%s is a list of %d entries, where the YANG node '%s' is a container; the bound node '%s' is checked in each entry%s",
		where, ofInput(input), len(entries), anc.Name, node, w.savedEntries(ms))
	r.addGovFinding(r.govKey(w, gg), &yang.ValidationError{GroupName: gg.cg.Name, Path: gg.yang, Message: msg}, false)
}

func ofInput(input string) string {
	if input == "" {
		return ""
	}
	return fmt.Sprintf(" of input '%s'", input)
}

// addGovFinding adds e to the results under key.
func (r *Runtime) addGovFinding(key string, e *yang.ValidationError, isErr bool) {
	res := &yang.ValidationResult{Valid: !isErr, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{}}
	if isErr {
		res.Errors = append(res.Errors, e)
	} else {
		res.Warnings = append(res.Warnings, e)
	}
	r.validationResults[key] = yang.MergeResults(r.validationResults[key], res)
}

// govGroupName names a group in a message, "(unbound)" for a group
// without yang= (an unbound and a bound group may share a name).
func govGroupName(g *compiler.CompiledGroup) string {
	name := fmt.Sprintf("group '%s'", g.Name)
	if g.Name == "" {
		name = "an unnamed group"
	}
	if g.Attributes["yang"] == "" {
		name += " (unbound)"
	}
	return name
}

// savedEntries names the groups that stored entries as records, as
// "; saved there by group 'x'", or "" when none is known.
func (w *yangWrites) savedEntries(entries []map[string]interface{}) string {
	names := w.savers(entries)
	if len(names) == 0 {
		return ""
	}
	return "; saved there by " + strings.Join(names, " and ")
}

// savers names the groups that stored entries as records.
func (w *yangWrites) savers(entries []map[string]interface{}) []string {
	var names []string
	for _, e := range entries {
		if wr := w.stored.at(e); wr != nil && wr.group != nil {
			if n := govGroupName(wr.group); !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	return names
}

// govNote is what a kept finding at a governed place p adds to its
// message: where it is, and who saved the value there when known.
func (r *Runtime) govNote(w *yangWrites, p *afterPlace, e *yang.ValidationError, items []map[string]interface{}) string {
	at := fmt.Sprintf("; at '%s' in the output%s", p.where, ofInput(p.input))
	holder := e.Holder()
	if holder == nil {
		return at + w.savedEntries(items)
	}
	node := r.canonOf(holder)
	var wr *yangWrite
	if _, ok := node[e.Field]; ok && e.Field != "" {
		wr = w.last(node, e.Field)
	} else {
		wr = w.stored.at(node)
	}
	if wr == nil || wr.group == nil {
		return at
	}
	return at + ", saved by " + govGroupName(wr.group)
}

// afterSawAt notes that the check after the save of a place saw node as
// schema.
func (w *yangWrites) afterSawAt(node map[string]interface{}, schema uintptr) {
	list := w.afterSaw.at(node)
	if !slices.Contains(list, schema) {
		w.afterSaw.set(node, append(list, schema))
	}
}

// afterSeen reports whether e, a finding at a governed place, is about a
// data node the check of a noted place (or an earlier governed place) saw
// as the same schema node: that check reported it.
func (r *Runtime) afterSeen(w *yangWrites, e *yang.ValidationError, items []map[string]interface{}) bool {
	if holder := e.Holder(); holder != nil {
		return slices.Contains(w.afterSaw.at(r.canonOf(holder)), e.NodeID())
	}
	list := e.ListNodeID()
	for _, it := range items {
		if !slices.Contains(w.afterSaw.at(it), list) {
			return false
		}
	}
	return len(items) > 0
}

// govResults gathers the governed places' findings by key in the
// validation results, in the order the keys come.
type govResults struct {
	keys []string
	by   map[string]*yang.ValidationResult
}

func (g *govResults) add(key string, res *yang.ValidationResult) {
	if g.by == nil {
		g.by = map[string]*yang.ValidationResult{}
	}
	cur := g.by[key]
	if cur == nil {
		cur = &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{}}
		g.by[key] = cur
		g.keys = append(g.keys, key)
	}
	cur.Valid = cur.Valid && res.Valid
	cur.Errors = append(cur.Errors, res.Errors...)
	cur.Warnings = append(cur.Warnings, res.Warnings...)
}

// merge merges the findings into r's results, once per key.
func (g *govResults) merge(r *Runtime) {
	for _, k := range g.keys {
		r.validationResults[k] = yang.MergeResults(r.validationResults[k], g.by[k])
	}
}
