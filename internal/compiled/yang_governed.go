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

// boundGroups are the template's bound groups whose places are walked,
// computed once per parse.
func (r *Runtime) boundGroups(w *yangWrites) []*govGroup {
	if w.boundDone {
		return w.bound
	}
	w.boundDone = true
	if r.compiled == nil {
		return nil
	}
	for _, g := range r.compiled.Groups {
		if g.IsNested {
			continue
		}
		_, tgs := buildTree(g)
		for _, tg := range tgs {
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

// govAt is a dict the walk of a bound group's path reached, and where it
// is in the output.
type govAt struct {
	m     map[string]interface{}
	where string
}

func joinWhere(where, key string) string {
	if where == "" {
		return key
	}
	return where + "." + key
}

// appendDicts appends v's dicts to next: v itself, or a list's dict
// entries.
func appendDicts(next []govAt, v interface{}, where string) []govAt {
	switch x := v.(type) {
	case map[string]interface{}:
		next = append(next, govAt{x, where})
	case []interface{}:
		for i, item := range x {
			if m, ok := item.(map[string]interface{}); ok {
				next = append(next, govAt{m, fmt.Sprintf("%s[%d]", where, i)})
			}
		}
	}
	return next
}

// governedPlaces walks root (of input) along every bound group's path and
// returns the places there no bound group's save noted (afterPlace.gov),
// adding the shape warnings of the lists on the way.
func (r *Runtime) governedPlaces(w *yangWrites, root map[string]interface{}, input string) []*afterPlace {
	if w.walked == nil {
		w.walked = map[uintptr]bool{}
	}
	if root == nil || w.walked[mapID(root)] {
		return nil
	}
	w.walked[mapID(root)] = true
	var out []*afterPlace
	found := map[afterPlaceKey]bool{}
	shaped := map[afterPlaceKey]bool{}
	// A list at a place a bound group saved to is that group's: its
	// shape is checked there (checkYANGShape), or the group binds a list.
	for _, p := range w.places {
		shaped[afterPlaceKey{container: mapID(p.container), key: p.key}] = true
	}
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
					next = appendDicts(next, at.m["_"], joinWhere(at.where, "_"))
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
					where := joinWhere(at.where, k)
					if last {
						pk := afterPlaceKey{container: mapID(at.m), key: k, path: gg.yang}
						if w.placeSeen[pk] || found[pk] {
							continue
						}
						found[pk] = true
						out = append(out, &afterPlace{container: at.m, key: k, root: mapID(root), group: gg.cg, resKey: r.govKey(w, gg), path: gg.yang, nesting: gg.nesting, where: where, gov: true, input: input})
						continue
					}
					n := len(next)
					next = appendDicts(next, v, where)
					if _, list := v.([]interface{}); list && len(next)-n > 1 && gg.aligned[i] != nil && gg.aligned[i].Container {
						sk := afterPlaceKey{container: mapID(at.m), key: k}
						if !shaped[sk] {
							shaped[sk] = true
							r.govShape(w, gg, gg.aligned[i], where, input, next[n:])
						}
					}
				}
			}
			cur = next
		}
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

// govGroupName names a group in a message.
func govGroupName(g *compiler.CompiledGroup) string {
	if g.Name == "" {
		return "an unnamed group"
	}
	return fmt.Sprintf("group '%s'", g.Name)
}

// savedEntries names the groups that stored entries as records, as
// "; saved there by group 'x'", or "" when none is known.
func (w *yangWrites) savedEntries(entries []map[string]interface{}) string {
	var names []string
	for _, e := range entries {
		if wr := w.stored.at(e); wr != nil && wr.group != nil {
			if n := govGroupName(wr.group); !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "; saved there by " + strings.Join(names, " and ")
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
