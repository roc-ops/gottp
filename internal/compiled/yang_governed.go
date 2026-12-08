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
	// lastVar is the variable of the path's last segment when it is one
	// variable alone (its key in the output is the variable's value).
	lastVar string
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
	// node is, for a bound group's path that goes through the place, the
	// schema node its segment there stands for (its aligned ancestor), 0
	// when not known; nodePath is that node's path.
	node     uintptr
	nodePath string
	// next is, for a path through the place, the key its next segment
	// makes there ("*" for a dynamic one: any key).
	next string
}

// govCand is a candidate for the node of a place a dynamic segment's key
// reached, besides the dynamic group's own: a group's static path that
// names it or goes through it. node is the schema node it stands for
// there (0: not known, an unbound group's), bound whether the group is.
type govCand struct {
	desc  string
	node  uintptr
	bound bool
	// cg, full and next are the claim's (govClaim).
	cg   *compiler.CompiledGroup
	full bool
	next string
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
			if tg.yang == "" || r.yangValidator.SchemaNodeID(tg.yang) == 0 {
				r.noteClaims(w, tg, nil)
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
				r.noteClaims(w, tg, nil)
				continue
			}
			if sub := wholeVarSegRe.FindStringSubmatch(tg.path[len(gg.segs)-1]); sub != nil && sub[2] == "" {
				gg.lastVar = sub[1]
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
			r.noteClaims(w, tg, gg)
			w.bound = append(w.bound, gg)
		}
	}
	return w.bound
}

// noteClaims notes the static paths tg's path reaches or goes through:
// its keys up to its first dynamic segment, '_' segments (which merge)
// left out; gg is tg as a bound group (nil when unbound), whose segments'
// aligned nodes say which node a path through a place names there.
func (r *Runtime) noteClaims(w *yangWrites, tg *treeGroup, gg *govGroup) {
	// The path's own place: its keys, trailing '_'s (which merge into
	// it) left out.
	var own []string
	for _, s := range tg.path {
		if k := strings.TrimRight(s, "*"); k != "_" {
			own = append(own, k)
		}
	}
	ownPath := strings.Join(own, ".")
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
		if !full && path == ownPath {
			continue // its own place, before trailing '_'s
		}
		list := w.claims[path]
		if !slices.ContainsFunc(list, func(c govClaim) bool { return c.cg == tg.cg && c.full == full }) {
			c := govClaim{cg: tg.cg, yang: tg.yang, full: full}
			if gg != nil && !full && i < len(gg.aligned) && gg.aligned[i] != nil {
				c.node, c.nodePath = gg.aligned[i].ID, gg.aligned[i].Path
			}
			if !full {
				for _, n := range tg.path[i+1:] {
					n = strings.TrimRight(n, "*")
					if n == "_" {
						continue
					}
					c.next = n
					if dynPathVarRe.MatchString(n) {
						c.next = "*"
					}
					break
				}
			}
			w.claims[path] = append(list, c)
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
	claimed []govCand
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
	claimed   []govCand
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
							if !slices.ContainsFunc(gp.claimed, func(x govCand) bool { return x.cg == c.cg && x.full == c.full }) {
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
// skip when a group bound to another node saves at that path (its place,
// its own checks); else the other groups whose static paths name it or go
// through it, as candidates for its node (splitPlace).
func (r *Runtime) dynamicClaim(w *yangWrites, gg *govGroup, path string) (bool, []govCand) {
	var cands []govCand
	for _, c := range w.claims[path] {
		if c.cg == gg.cg || (c.yang == gg.yang && c.full) {
			continue
		}
		if c.yang != "" && c.full {
			return true, nil
		}
		d := govCand{cg: c.cg, full: c.full, next: c.next}
		switch {
		case c.yang == "" && c.full:
			d.desc = "the path of " + govGroupName(c.cg)
		case c.yang == "":
			d.desc = "a path through it of " + govGroupName(c.cg)
		case c.node != 0:
			d.desc, d.node, d.bound = fmt.Sprintf("'%s' (the node the path of %s names there)", c.nodePath, govGroupName(c.cg)), c.node, true
		default:
			d.desc, d.bound = "a path through it of "+govGroupName(c.cg), true
		}
		cands = append(cands, d)
	}
	return false, cands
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
	// The candidates for the place's node: the bound groups' nodes, and
	// those the bound paths through it stand for there (0: one not
	// aligned, not known). An unbound path names no node; it makes the
	// node uncertain only where it put something there in this output.
	nodes := map[uintptr]bool{}
	for _, gg := range gp.groups {
		nodes[r.yangValidator.SchemaNodeID(gg.yang)] = true
	}
	boundNext := map[string]bool{}
	unboundNext := map[string]bool{}
	unboundHere := map[*compiler.CompiledGroup]bool{}
	for _, c := range gp.claimed {
		switch {
		case c.bound:
			nodes[c.node] = true
			boundNext[c.next] = true
		case c.full:
			unboundHere[c.cg] = true
		default:
			unboundNext[c.next] = true
		}
	}
	multi := len(nodes) > 1 || nodes[0]
	assigned := map[*govGroup][]map[string]interface{}{}
	var unchecked []map[string]interface{}
	for _, e := range entries {
		wr := w.stored.at(e)
		if wr != nil && wr.group != nil && wr.group.Attributes["yang"] != "" {
			i := slices.IndexFunc(gp.groups, func(g *govGroup) bool { return g.yang == wr.group.Attributes["yang"] })
			if i >= 0 {
				assigned[gp.groups[i]] = append(assigned[gp.groups[i]], e)
			}
			continue // another node's record: its own checks
		}
		uncertain := multi
		switch {
		case wr != nil && wr.group != nil:
			// An unbound group's record: its own path names no node.
			uncertain = uncertain || unboundHere[wr.group]
		case wr == nil:
			// A dict no group saved (a path made it on its way): what a
			// bound path through it put there is that group's, checked
			// below it; any other key makes it a value to check.
			var extra []string
			for k := range e {
				if !boundNext[k] && !boundNext["*"] {
					extra = append(extra, k)
				}
			}
			if len(extra) == 0 && len(boundNext) > 0 {
				continue
			}
			if len(extra) > 0 && len(unboundHere) > 0 {
				uncertain = true // an unbound path ending here merged into it
			}
			for _, k := range extra {
				if unboundNext[k] || unboundNext["*"] {
					uncertain = true
				}
			}
		}
		if uncertain {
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
		es = r.restoreKey(w, gg, gp, es, input)
		out = append(out, &afterPlace{container: gp.container, key: gp.key, root: mapID(root), group: gg.cg, resKey: r.govKey(w, gg), path: gg.yang, nesting: gg.nesting, where: gp.where, gov: true, input: input, entries: es, single: single})
	}
	if len(unchecked) > 0 {
		var cands []string
		for _, gg := range gp.groups {
			cands = append(cands, fmt.Sprintf("'%s' (the node of %s)", gg.yang, govGroupName(gg.cg)))
		}
		named := map[uintptr]bool{}
		for _, gg := range gp.groups {
			named[r.yangValidator.SchemaNodeID(gg.yang)] = true
		}
		for _, c := range gp.claimed {
			if c.node != 0 && named[c.node] || slices.Contains(cands, c.desc) {
				continue // a node named already
			}
			named[c.node] = c.node != 0
			cands = append(cands, c.desc)
		}
		gg := gp.groups[0]
		// A record a group saved, or a value no group saved as one (a
		// dict a deeper path made on its way).
		stored := 0
		for _, e := range unchecked {
			if w.stored.at(e) != nil {
				stored++
			}
		}
		n := len(unchecked)
		var what string
		switch {
		case stored == n:
			what = fmt.Sprintf("the %d %s there", n, plural(n, "record", "records"))
		case n == 1:
			what = "the value there"
		case stored == 0:
			what = fmt.Sprintf("the %d values there", n)
		default:
			what = fmt.Sprintf("the %d entries there", n)
		}
		advice := "give the groups that save there paths of their own"
		if names := w.savers(unchecked); len(names) > 0 {
			what += ", saved by " + strings.Join(names, " and ") + ","
			advice = fmt.Sprintf("bind the %s that saved %s, or give %s a path of its own", plural(len(names), "group", "groups"), plural(stored, "it", "them"), plural(len(names), "it", "them"))
		}
		msg := fmt.Sprintf("'%s' in the output%s can't be checked: nothing tells which YANG node %s %s: %s; %s",
			gp.where, ofInput(input), what, plural(n, "is", "are"), strings.Join(cands, " or "), advice)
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
	}
	if wr == nil {
		// A field no write names (a key the path put back): the record's.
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

// restoreKey is the entries at gp's key, a key gg's last segment (one
// variable alone) made, as gg's records' own checks see theirs
// (restoreAll): the key is the variable's value, so where the schema
// judges the variable with the records (a leaf of the node, its list's
// key), an entry without that field is checked as a copy with the key
// put back as it, judged as the key it is in the output (its type
// checked). An entry that holds the field itself is checked as it is (the
// value it holds is checked as the leaf), and the key is checked on its
// own as the leaf; when both are valid but differ, read as the leaf's
// type, that is reported: the output holds both, and they disagree
// (#713, #732; the wording of #740's literal keys).
func (r *Runtime) restoreKey(w *yangWrites, gg *govGroup, gp *govPlace, entries []map[string]interface{}, input string) []map[string]interface{} {
	if gg.lastVar == "" {
		return entries
	}
	field := r.yangPathKeys[gg.cg].KeyAt(gg.lastVar, len(gg.segs)-1)
	if field == "" {
		if !r.yangValidator.PathVarChecked(gg.yang, gg.lastVar) {
			return entries
		}
		field = gg.lastVar
	}
	out := make([]map[string]interface{}, len(entries))
	var copies, of []map[string]interface{}
	for i, e := range entries {
		held, has := e[field]
		if !has {
			c := make(map[string]interface{}, len(e)+1)
			for k, v := range e {
				c[k] = v
			}
			c[field] = gp.key
			r.yangRestored.set(c, []string{field})
			out[i] = c
			copies, of = append(copies, c), append(of, e)
			continue
		}
		out[i] = e
		keyErrs := r.probeLeaf(gg, field, gp.key, true)
		for _, ke := range keyErrs {
			ke.ve.Message += r.recordNote(w, gp, e, input)
			if pos, ok := r.keyPos(e, gp.key); ok {
				ke.ve.Input, ke.ve.Line, ke.ve.Column = pos.Input, pos.Line, pos.Column
			}
			r.addGovFinding(r.govKey(w, gg), ke.ve, ke.err)
		}
		if len(keyErrs) > 0 || len(r.probeLeaf(gg, field, held, false)) > 0 {
			continue // a value that isn't the leaf's: reported as such
		}
		if same, ok := r.yangValidator.SamePathKey(gg.yang, field, gp.key, held); ok && !same {
			r.keyDisagrees(w, gg, gp, e, field, held, input)
		}
	}
	r.noteCanon(copies, of)
	return out
}

// probed is a finding of probeLeaf, and whether it is an error.
type probed struct {
	ve  *yang.ValidationError
	err bool
}

// probeLeaf checks v as the field (a key leaf) of gg's node alone: as a
// path key put back (judged as the key it is in the output) when key is
// set. It returns the findings about the field.
func (r *Runtime) probeLeaf(gg *govGroup, field string, v interface{}, key bool) []probed {
	probe := map[string]interface{}{field: v}
	if key {
		r.yangRestored.set(probe, []string{field})
	}
	res := r.yangValidator.ValidateRecordsWith(probe, gg.yang, gg.cg.Name, yang.RecordOptions{Counted: true, Shaped: true, OneInstance: true, PathVar: r.isPathVar})
	var out []probed
	for i, list := range [][]*yang.ValidationError{res.Errors, res.Warnings} {
		for _, e := range list {
			if e.Field == field && e.Holder() != nil && mapID(e.Holder()) == mapID(probe) {
				out = append(out, probed{&yang.ValidationError{GroupName: e.GroupName, Path: e.Path, Field: e.Field, Message: e.Message}, i == 0})
			}
		}
	}
	return out
}

// recordNote is a finding's place at gp and the group that saved the
// record e there.
func (r *Runtime) recordNote(w *yangWrites, gp *govPlace, e map[string]interface{}, input string) string {
	note := fmt.Sprintf("; at '%s' in the output%s", gp.where, ofInput(input))
	if wr := w.stored.at(e); wr != nil && wr.group != nil {
		note += ", saved by " + govGroupName(wr.group)
	}
	return note
}

// keyPos is the line that captured key, the dynamic path key of the entry
// e (noteDynKeys), when its captured text is key, or no line.
func (r *Runtime) keyPos(e map[string]interface{}, key string) (yang.Position, bool) {
	de := r.yangDynEntry.at(e)
	if de == nil || de.rec == nil {
		return yang.Position{}, false
	}
	return capturedAt(de.rec, de.varName, key)
}

// keyDisagrees reports that entry e at gp holds its list key leaf field
// as held, another value than the path segment's key: at the line that
// captured held, or at none.
func (r *Runtime) keyDisagrees(w *yangWrites, gg *govGroup, gp *govPlace, e map[string]interface{}, field string, held interface{}, input string) {
	msg := fmt.Sprintf("List key '%s' is '%v', but the path segment '%s' keys this entry in the output; at '%s' in the output%s", field, held, gp.key, gp.where, ofInput(input))
	wr := w.last(e, field)
	if wr == nil {
		wr = w.stored.at(e)
	}
	if wr != nil && wr.group != nil {
		msg += ", saved by " + govGroupName(wr.group)
	}
	ve := &yang.ValidationError{GroupName: gg.cg.Name, Path: gg.yang, Field: field, Message: msg}
	if pos, ok := wr.position(field, held); ok {
		ve.Input, ve.Line, ve.Column = pos.Input, pos.Line, pos.Column
	}
	r.addGovFinding(r.govKey(w, gg), ve, true)
}
