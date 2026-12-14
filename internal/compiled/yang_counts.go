package compiled

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/roc-ops/gottp/internal/call"
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/functions/match"
	"github.com/roc-ops/gottp/internal/yang"
)

// Entry counts of a yang= group's list, per list instance (#343).
//
// A top group's records are entries of the list its yang= path names.
// Each record is saved at its path in the results, and the records saved
// at one place there are entries of one instance of the list. So, while
// a template has a top yang= group whose records are counted, the runtime
// notes, for each record any group saves, where it went (the dict that
// holds the path's last key, and the key) and which group saved it. When
// the parse has saved everything (and before outputs run), it counts the
// entries at each place a counted group saved to, in the final results,
// after merges, filters and macros, and checks them against the list's
// min-elements and max-elements (yang.EntryLimits).
//
// yang= says each record is an entry of the list; it doesn't say the
// results' paths mirror the YANG tree, so one list may be split across
// several places. A false error is the worst outcome, so a count beyond
// the limits is an error only where it is certain:
//
//   - more than max-elements: when every record at the place was saved by
//     a group whose yang= names the same list (a place's count of the
//     list's entries can't exceed the list's total);
//   - fewer than min-elements: when, besides that, the place holds the
//     whole list: every group of the template whose yang= names the list
//     is a top group saving to this one static path (no dynamic or null
//     segment), and the records there matched input (not only a default=
//     placeholder).
//
// Otherwise the breach is a warning that says why. Where the entries
// can't be counted at all it is a warning, as before v0.3, comparing the
// group's own number of records there: the results at the place hold
// values that aren't records (an itemized value, a macro's result that
// isn't a dict), the place is no longer in the results, the path has a
// null segment ("_"), which merges a record into another element, or the
// place is "_anonymous_", which holds every anonymous group's records.
//
// The check of the node that holds the list owns its count (#751): where
// it counted the list at a place (the check after the save of a bound
// group whose node holds it, or a check of the records that check kept),
// the count here, which only says how many entries a place holds, defers
// to it (pruneCounts), so one list gets one count with one severity. It
// stays where no node's check counts the list: no group binds the node
// that holds it (a top "system.mport*" with no group bound to system),
// or the place's key isn't the list's name.
//
// Not counted here: a group whose path ends in a dynamic segment
// ("interfaces.{{ name }}"), whose records each have a place of their own,
// so that the list instance is the dict around them (its entries are
// counted as the list's, ValidateDynamicEntries, #732), or in a literal key
// of the list it binds ("system.port.p1", whose map is counted the same
// way, with every other group's entries there, #745), or in its key
// followed by one '*' ("system.port.p1*", whose map's entries are lists
// of records: their shape is reported, never a count, #752); a list
// under another
// list, whose instances a group's results don't tell apart; a child
// group's records (its parent record's list, which the parent's yang=
// check counts); and itemized groups, whose records aren't saved.
// ParseStream doesn't validate.

// yangPlace is a place in the results where groups saved records.
type yangPlace struct {
	container map[string]interface{} // the dict holding key
	key       string
	path      string  // the path's keys, joined with "."
	input     string  // the input, for per_input results; "" otherwise
	root      uintptr // the results map the place is in
	// saves are the groups that saved records there, in order.
	saves []*yangSaves
	// counted is set when a counted group saved there, and shaped when a
	// group whose container's instances are checked there did (#682).
	counted bool
	shaped  bool
	// uncertain says why the entries there can't be counted, or "".
	uncertain string
}

// yangSaves is what one group saved at a place.
type yangSaves struct {
	group *compiler.CompiledGroup
	// key is the group's key in the validation results: its name, or a
	// nested group's "name[parent]".
	key   string
	saved int // records saved
	// placeholders are the records saved that matched no input: a
	// default= record of a group whose start lines matched nothing.
	placeholders int
	// nullTargets are, for a shaped group whose path has a null segment
	// ('_'), the values its records merged into (nullTargetOf), and
	// nullUnknown is set when one couldn't be found.
	nullTargets []nullTarget
	nullUnknown bool
}

// nullTarget is the value a record saved at a path with a null segment
// ('_') merges into: the value at the path before the segment, in
// container under key, or the results themselves (container nil), which
// are one dict.
type nullTarget struct {
	container map[string]interface{}
	key       string
	path      string
}

// nullTargetOf returns the value a record saved at parts below root
// merges into, when parts has a null segment: ok is false when it has
// none, or when the value can't be found.
func nullTargetOf(root map[string]interface{}, parts []pathPart) (nullTarget, bool) {
	at := -1
	for i, part := range parts {
		if part.key == "_" {
			at = i
			break
		}
	}
	if at < 0 {
		return nullTarget{}, false
	}
	if at == 0 {
		return nullTarget{}, true
	}
	cur := root
	keys := make([]string, at)
	for i, part := range parts[:at] {
		keys[i] = part.key
		if i == at-1 {
			return nullTarget{container: cur, key: part.key, path: strings.Join(keys, ".")}, true
		}
		switch v := cur[part.key].(type) {
		case map[string]interface{}:
			cur = v
		case []interface{}:
			last, ok := lastDict(v)
			if !ok {
				return nullTarget{}, false
			}
			cur = last
		default:
			return nullTarget{}, false
		}
	}
	return nullTarget{}, false
}

// lastDict is the last item of l when it is a dict.
func lastDict(l []interface{}) (map[string]interface{}, bool) {
	if len(l) == 0 {
		return nil, false
	}
	m, ok := l[len(l)-1].(map[string]interface{})
	return m, ok
}

type yangPlaceKey struct {
	container uintptr
	key       string
}

// yangList is what the template's groups say about one YANG list.
type yangList struct {
	lim yang.EntryLimits
	// whole is the static path (topPathSegments, joined with ".") of the
	// one place that holds every entry of the list: set when every group
	// of the template whose yang= names the list is a top group with
	// this path, with no dynamic or null segment.
	whole string
	// groups is the number of the template's groups whose yang= names
	// the list, and why says why no place holds the whole list.
	groups int
	why    string
}

// yangLists is the template's groups' YANG lists, found once per parse.
type yangLists struct {
	byPath map[string]*yangList // by yang= path; nil when it names no list with limits
	// counting is set when a top group's record places are counted, or
	// a group's container instances checked: every group's saves are
	// then noted.
	counting bool
	// shaped holds the groups whose yang= path names a container whose
	// instances are checked per place in the results (#682), with the
	// container's name. A "**" path merges records into one instance, so
	// the records' count says nothing; the results after the merges do.
	// Checked: a top group's container that isn't under a list (whose
	// every entry holds an instance), and a child group's, whose records
	// saved in one parent record are of one instance, unless a group
	// above it is bound, whose check sees the child's data in its records
	// already. A path ending in a dynamic segment has a place per key.
	shaped map[*compiler.CompiledGroup]string
	// underBound holds the groups with a bound group above them.
	underBound map[*compiler.CompiledGroup]bool
	// shared holds the bound groups whose node another group of the
	// template may write into (sharedNodes, #931), and outputsChange is
	// set when an output's macro or functions may change the results
	// after they are validated.
	shared        map[*compiler.CompiledGroup]bool
	outputsChange bool
	// recordable holds the names a record() of the template may save
	// (recordable), and customWrites whether a custom match function of
	// the template gets the datum's vars (customMatchWrites): 0 not yet
	// found, 1 no, 2 yes.
	recordable   map[string]bool
	customWrites int
}

// sharedNode reports whether the records of g, a bound group, may lack
// what is written into their node elsewhere: by another group of the
// template (sharedNodes), by another input whose per_template results
// merge into the same node, or by an output's macro or functions, which
// change the results after they are validated; or when g itemizes its
// records (itemizes). A must reading an optional leaf the records lack is
// then not decided from them (yang.RecordOptions.Shared, #931).
func (r *Runtime) sharedNode(g *compiler.CompiledGroup) bool {
	ls := r.yangListsOf()
	return ls.shared[g] || ls.outputsChange || r.itemizes(g) || r.compiled != nil && r.compiled.ResultsMethod != "per_input" && len(r.datumNames) > 1
}

// itemizes reports whether the group may itemize its records: an
// itemized record isn't an instance of the group's node (r951c). A chain
// is taken as one that may: its functions may come from a parse's vars.
func (r *Runtime) itemizes(g *compiler.CompiledGroup) bool {
	if g == nil {
		return false
	}
	calls, chain := itemizeCalls(g, r.chainItems)
	return chain || len(calls) > 0
}

// chainItems returns the functions g's functions value v stands for when
// the group's pipeline is built, as addChain reads it: addChain looks the
// whole value up in the vars the pipeline is built with (as
// ResolveGroupChain does), and takes the variable's functions when there
// is one, else v itself. known is false when the variable's value is
// known only when the parse runs: a variable of the parse (Parse's vars,
// ParseOptions.Vars or LateVars) or of the compile, a getter, whose value
// comes from the input, or, when g's pipeline is built from the datum's
// vars (datumPipeline), a name a record(), count() or gpvlookup() of the
// template may save (recordable, r951f/r951g/r951h) or any name at all
// when a custom match function of the template gets those vars
// (customMatchWrites, r951h). A template variable none of these touch has
// its own value.
func (r *Runtime) chainItems(g *compiler.CompiledGroup, v string) (items []string, known bool) {
	for _, m := range []map[string]interface{}{r.parseVars, r.parseOptVars, r.parseLateVars} {
		if _, ok := m[v]; ok {
			return nil, false
		}
	}
	if r.compiled == nil {
		return []string{v}, true
	}
	if _, ok := r.compiled.CompileVars[v]; ok {
		return nil, false
	}
	if (r.recordable()[v] || r.customMatchWrites()) && r.datumPipeline(g) {
		return nil, false
	}
	val, ok := r.compiled.Vars[v]
	if !ok {
		return []string{v}, true
	}
	if _, getter := r.templateGetter(v); getter {
		return nil, false
	}
	switch val := val.(type) {
	case string:
		return []string{val}, true
	case []interface{}:
		for _, item := range val {
			if s, ok := item.(string); ok {
				items = append(items, s)
			}
		}
		return items, true
	}
	return []string{v}, true
}

// datumPipeline reports whether g's pipeline is built from the datum's
// vars, which the template's record()s and custom match functions add to
// while the parse runs, rather than the one built once from the
// template's vars, which none of them reach: exactly when pipelineFor
// doesn't take the shared one (sharedPipeline).
func (r *Runtime) datumPipeline(g *compiler.CompiledGroup) bool {
	return r.sharedPipeline(g) == nil
}

// customMatchWrites reports whether a match function the parse or the
// compile registers of its own (matchFuncOverridden), whether a new name
// or one replacing a built-in, is called by the template so that it gets
// the keyword map (matchCallGetsKwargs, as the runtime decides), which
// carries the datum's vars (kwargs["_datum_vars"]): it may then save any
// name there. The calls are the template's, as recordable finds them
// (templateCalls). It is found once per parse (yangLists).
func (r *Runtime) customMatchWrites() bool {
	ls := r.yangListsOf()
	if ls.customWrites == 0 {
		ls.customWrites = 1
		r.templateCalls(func(c *call.Call) {
			if r.matchFuncOverridden(c.Name) && matchCallGetsKwargs(c.Name, c) {
				ls.customWrites = 2
			}
		})
	}
	return ls.customWrites == 2
}

// recordable returns every name a record() of the template may save as a
// variable, whatever its shape: the arguments of each record() and
// count() the template calls (templateCalls), as written (call.Str, as
// they save it), and gpvlookup()'s record, which saves the keys it finds
// under the name the runtime binds and keys (match.LookupRecordName:
// record=True saves "true", None "null"). A record() saves its target, or
// its source without one; both are taken. It is found once per parse
// (yangLists).
func (r *Runtime) recordable() map[string]bool {
	ls := r.yangListsOf()
	if ls.recordable != nil {
		return ls.recordable
	}
	names := map[string]bool{}
	ls.recordable = names
	r.templateCalls(func(c *call.Call) {
		switch c.Name {
		case "record", "count":
		case "gpvlookup":
			if name, ok := match.LookupRecordName(c); ok {
				names[name] = true
			}
			return
		default:
			return
		}
		for _, a := range c.Args {
			if s := call.Str(a); s != "" {
				names[s] = true
			}
		}
		for _, kw := range c.Kwargs {
			if s := call.Str(kw.Value); s != "" {
				names[s] = true
			}
		}
	})
	return names
}

// templateCalls calls add with every function call the template may run:
// each call of a match variable, each group's record= (as a record()) and
// each call in a group's functions or chain, in a template variable or in
// a variable the parse passes (any of which a chain may run). Group calls
// are taken as well as match calls (conservative: a name may be both).
func (r *Runtime) templateCalls(add func(*call.Call)) {
	addText := func(text string) {
		for _, part := range call.Split(text) {
			if c, err := call.Parse(part); err == nil {
				add(c)
			}
		}
	}
	addValue := func(v interface{}) {
		switch v := v.(type) {
		case string:
			addText(v)
		case []interface{}:
			for _, item := range v {
				if s, ok := item.(string); ok {
					addText(s)
				}
			}
		}
	}
	var visit func(g *compiler.CompiledGroup)
	visit = func(g *compiler.CompiledGroup) {
		for _, p := range g.Patterns {
			for _, mv := range p.Variables {
				for _, c := range mv.Calls().All {
					add(c)
				}
			}
		}
		if rec, ok := g.Attributes["record"]; ok {
			if c, err := call.Parse("record(" + rec + ")"); err == nil {
				add(c)
			}
		}
		for _, attr := range [...]string{"functions", "chain"} {
			addText(g.Attributes[attr])
		}
		addText(g.Functions)
		addText(g.Chain)
		for _, ch := range g.Groups {
			visit(ch)
		}
	}
	if r.compiled != nil {
		for _, g := range r.compiled.Groups {
			visit(g)
		}
		for _, m := range []map[string]interface{}{r.compiled.Vars, r.compiled.CompileVars} {
			for _, v := range m {
				addValue(v)
			}
		}
	}
	for _, m := range []map[string]interface{}{r.parseVars, r.parseOptVars, r.parseLateVars} {
		for _, v := range m {
			addValue(v)
		}
	}
}

// itemizeCalls returns g's itemize calls, from its itemize attribute and
// its functions, as the group's pipeline reads them (buildPipeline,
// addChain, with chainItems for what a functions value stands for);
// chain reports that g has a chain, or functions naming a variable whose
// value is known only when the parse runs (r951e, r951f).
func itemizeCalls(g *compiler.CompiledGroup, chainItems func(*compiler.CompiledGroup, string) ([]string, bool)) (calls []*call.Call, chain bool) {
	if g.Chain != "" {
		return nil, true
	}
	fns := g.Functions
	if fns == "" {
		fns = g.Attributes["functions"]
	}
	var items []string
	if fns != "" {
		var known bool
		if items, known = chainItems(g, fns); !known {
			return nil, true
		}
	}
	if v, ok := g.Attributes["itemize"]; ok {
		if c, err := call.Parse("itemize(" + v + ")"); err == nil {
			calls = append(calls, c)
		}
	}
	for _, item := range items {
		for _, part := range call.Split(item) {
			if c, err := call.Parse(part); err == nil && c.Name == "itemize" {
				calls = append(calls, c)
			}
		}
	}
	return calls, false
}

// pathWriter is a path, from the results' root, that the template saves
// at other than its groups' own paths (pathWriters). vars marks a <vars
// name> path, which saves keys, the names of its vars, at the path.
type pathWriter struct {
	path []string
	vars bool
	keys []string
}

// pathWriters returns the paths the template saves at other than its
// groups' own paths: each itemize path (itemizeToPath) and each <vars
// name> path (storeVarsWithName); anywhere reports a chain, or functions
// that may name a variable, which may itemize to any path (#931, r951d,
// r951e).
func (r *Runtime) pathWriters() (writers []pathWriter, anywhere bool) {
	split := func(p string) []string {
		segs := strings.Split(p, ".")
		for i := range segs {
			segs[i] = strings.TrimSpace(segs[i])
		}
		return segs
	}
	var visit func(g *compiler.CompiledGroup)
	visit = func(g *compiler.CompiledGroup) {
		calls, chain := itemizeCalls(g, r.chainItems)
		if chain {
			anywhere = true
		}
		fs := groupSignatures["itemize"]
		for _, c := range calls {
			bound, _, err := fs.sig.Bind(fs.py, c.Args, c.Kwargs)
			if err != nil {
				continue
			}
			if p := call.Str(bound["path"]); p != "" {
				writers = append(writers, pathWriter{path: split(p)})
			}
		}
		for _, ch := range g.Groups {
			visit(ch)
		}
	}
	for _, g := range r.compiled.Groups {
		visit(g)
	}
	for _, vw := range r.compiled.VarsWithName {
		if vw.Name != "" && len(vw.Vars) > 0 {
			w := pathWriter{path: split(vw.Name), vars: true}
			for k := range vw.Vars {
				w.keys = append(w.keys, k)
			}
			writers = append(writers, w)
		}
	}
	return writers, anywhere
}

// yangListsOf returns the YANG lists of the template's groups.
func (r *Runtime) yangListsOf() *yangLists {
	if r.yangListInfo != nil {
		return r.yangListInfo
	}
	ls := &yangLists{byPath: map[string]*yangList{}, shaped: map[*compiler.CompiledGroup]string{}, underBound: map[*compiler.CompiledGroup]bool{}}
	r.yangListInfo = ls
	if r.yangValidator == nil || r.compiled == nil {
		return ls
	}
	byKey := map[string]*yangList{}
	var visit func(g *compiler.CompiledGroup, top, boundAbove bool)
	visit = func(g *compiler.CompiledGroup, top, boundAbove bool) {
		if boundAbove {
			ls.underBound[g] = true
		}
		if p := g.Attributes["yang"]; p != "" && !boundAbove {
			if name, underList, ok := r.yangValidator.ContainerOf(p); ok && (!top || !underList) {
				ls.shaped[g] = name
				ls.counting = true
			}
		}
		if p := g.Attributes["yang"]; p != "" {
			l, seen := ls.byPath[p]
			if !seen {
				if lim, ok := r.yangValidator.EntryLimits(p); ok {
					if l = byKey[lim.Key]; l == nil {
						l = &yangList{lim: lim}
						byKey[lim.Key] = l
					}
				}
				ls.byPath[p] = l
			}
			if l != nil {
				segs := topPathSegments(g)
				path := strings.Join(segs, ".")
				l.groups++
				switch {
				case l.why != "":
				case !top:
					l.why = fmt.Sprintf("group '%s', a child group, saves entries of this list in its parent's records", g.Name)
				case !staticPath(segs):
					l.why = fmt.Sprintf("group '%s' has a dynamic or null segment in its path, so the list's entries can be split across several places", g.Name)
				case l.groups > 1 && path != l.whole:
					l.why = fmt.Sprintf("group '%s' saves entries of this list at '%s' too", g.Name, path)
				default:
					l.whole = path
				}
				if l.why != "" {
					l.whole = ""
				}
				if top && r.countsPlaces(g, segs) {
					ls.counting = true
				}
			}
		}
		for _, c := range g.Groups {
			visit(c, false, boundAbove || g.Attributes["yang"] != "")
		}
	}
	for _, g := range r.compiled.Groups {
		visit(g, true, false)
	}
	writers, anywhere := r.pathWriters()
	ls.shared = sharedNodes(r.compiled.Groups, writers, anywhere)
	for _, o := range r.compiled.Outputs {
		if strings.TrimSpace(o.Macro) != "" || strings.TrimSpace(o.Functions) != "" {
			ls.outputsChange = true
		}
	}
	return ls
}

// sharedNodes returns the bound groups whose node in the results another
// group of the template may write into: one that is neither the group nor
// below it, whose path is the group's path or goes below it, both paths
// as the results hold them (walkKeys: a "_" segment is skipped, so a
// group "_" writes into its parent's node, and "top._.sys" at
// "top.sys"). Such a group's records may lack what the other group
// writes, so a must reading a node they lack is not decided from them
// (yang.RecordOptions.Shared, #931). A dynamic segment may be any key, so
// it matches any segment; one before a "_" or after it may move the keys
// the path walks, so its group's node is taken as shared, and so is any
// node such a group's path may reach. A group below b counts only when
// its keys are b's own, as an unnamed child's are. writers are the paths
// the template saves at other than its groups' own (pathWriters): one at
// the node, above it or below it marks it shared, though a <vars name>
// path above it only when one of its vars is named as the node's next key
// or the path is dynamic (r951e); anywhere marks every bound group.
func sharedNodes(tops []*compiler.CompiledGroup, writers []pathWriter, anywhere bool) map[*compiler.CompiledGroup]bool {
	type placed struct {
		g     *compiler.CompiledGroup
		path  []string
		below map[*compiler.CompiledGroup]bool
		w     *pathWriter
	}
	var all []*placed
	var visit func(g *compiler.CompiledGroup, parent []string, top bool, above []*placed)
	visit = func(g *compiler.CompiledGroup, parent []string, top bool, above []*placed) {
		// The group's path as buildTree forms it.
		var path []string
		_, named := g.Attributes["name"]
		switch {
		case top:
			path = topPathSegments(g)
		case g.Name == "" && !named:
			path = parent
		case strings.HasPrefix(g.Name, "/"):
			abs := g.SplitPath(strings.TrimLeft(g.Name, "/"))
			switch {
			case containsSegment(parent, "_anonymous_"):
				path = append([]string{"_anonymous_*"}, abs...)
			case g.Name == "/":
				path = []string{"_anonymous_*"}
			default:
				path = abs
			}
		default:
			path = append(append([]string(nil), parent...), g.SplitPath(g.Name)...)
		}
		p := &placed{g: g, path: path, below: map[*compiler.CompiledGroup]bool{}}
		all = append(all, p)
		for _, a := range above {
			a.below[g] = true
		}
		above = append(above, p)
		for _, c := range g.Groups {
			visit(c, path, false, above)
		}
	}
	for _, g := range tops {
		visit(g, nil, true, nil)
	}
	// A path another route saves at (pathWriters) is a writer of no
	// group: nothing is below it, and it is below no group, as its path
	// starts at the results' root.
	for i := range writers {
		w := &writers[i]
		all = append(all, &placed{path: w.path, below: map[*compiler.CompiledGroup]bool{}, w: w})
	}
	same := func(a, b string) bool {
		return dynPathVarRe.MatchString(a) || dynPathVarRe.MatchString(b) || a == b
	}
	shared := map[*compiler.CompiledGroup]bool{}
	for _, b := range all {
		if b.g == nil || b.g.Attributes["yang"] == "" {
			continue
		}
		bKeys, exact := resultKeys(b.path)
		if !exact || anywhere {
			shared[b.g] = true
			continue
		}
	others:
		for _, o := range all {
			if o == b {
				continue
			}
			oKeys, oExact := resultKeys(o.path)
			if b.below[o.g] {
				// A group below b writes into b's own node when its
				// keys are b's (an unnamed child, or one named "_"):
				// its records may sit beside b's there.
				if oExact && slices.Equal(oKeys, bKeys) {
					shared[b.g] = true
					break
				}
				continue
			}
			if !oExact {
				// Its keys may be anywhere: it may write into b's node.
				shared[b.g] = true
				break
			}
			n := len(bKeys)
			if len(oKeys) < n {
				if o.g != nil {
					continue
				}
				// A value saved at a node above b's may turn the
				// node b's records are in into a list (saveCurElements).
				// <vars name> saves only its vars' names there: it
				// reaches b's node when one of them is b's next key, or
				// when its path is dynamic (r951e).
				n = len(oKeys)
				if o.w != nil && o.w.vars && !anyDynamic(oKeys) {
					next := bKeys[n]
					if !slices.ContainsFunc(o.w.keys, func(k string) bool { return same(k, next) }) {
						continue
					}
				}
			}
			for i, s := range bKeys[:n] {
				if !same(s, oKeys[i]) {
					continue others
				}
			}
			shared[b.g] = true
			break
		}
	}
	return shared
}

// resultKeys is the keys a group's path (its segments with formatters)
// walks in the results, as walkKeys takes them: the formatters dropped, a
// "_" skipped and the key after it taken as it is. exact is unset when a
// dynamic segment sits next to a "_", where the value it takes may move
// the keys.
func resultKeys(path []string) (keys []string, exact bool) {
	segs := make([]string, len(path))
	for i, s := range path {
		segs[i] = strings.TrimRight(s, "*")
	}
	for i := 0; i < len(segs); i++ {
		if segs[i] == "_" {
			if i > 0 && dynPathVarRe.MatchString(segs[i-1]) || i+1 < len(segs) && dynPathVarRe.MatchString(segs[i+1]) {
				return nil, false
			}
			if i == len(segs)-1 {
				break
			}
			i++
		}
		keys = append(keys, segs[i])
	}
	return keys, true
}

// anyDynamic reports whether a key is a dynamic segment.
func anyDynamic(keys []string) bool {
	return slices.ContainsFunc(keys, dynPathVarRe.MatchString)
}

// staticPath reports whether a group's path has no dynamic, null or
// anonymous segment.
func staticPath(segs []string) bool {
	for _, s := range segs {
		k := strings.TrimRight(s, "*")
		if dynPathVarRe.MatchString(s) || k == "_" || strings.HasPrefix(k, "_anonymous_") {
			return false
		}
	}
	return true
}

// countsPlaces reports whether a top group's records are counted per
// place: it has a yang= path and its path's last segment isn't dynamic,
// or a literal key of the list it binds (system.port.p1), whose map the
// own-map check counts as the list's entries, with every other group's
// entries there (checkOwnDyn, #745).
func (r *Runtime) countsPlaces(group *compiler.CompiledGroup, segs []string) bool {
	if r.yangValidator == nil || group.Attributes["yang"] == "" || len(segs) == 0 {
		return false
	}
	return !dynPathVarRe.MatchString(segs[len(segs)-1]) && !r.ownLitLast(group, segs)
}

// ownLitLast reports whether the last of segs, group's path, is a literal
// segment at the key of the list group binds (yang.Validator.PathPlan,
// #740): its records are entries of a map counted by checkOwnDyn.
func (r *Runtime) ownLitLast(group *compiler.CompiledGroup, segs []string) bool {
	if v, ok := r.yangOwnLit[group]; ok {
		return v
	}
	own := false
	if p := group.Attributes["yang"]; p != "" && r.yangValidator != nil {
		// A key followed by one '*' (system.mport.1*): the map at the
		// list holds its records, a list at the key (#752).
		_, own = r.yangValidator.OwnStarKey(p, segs)
	}
	if p := group.Attributes["yang"]; p != "" && r.yangValidator != nil && len(segs) > 0 {
		_, lits := r.yangValidator.PathPlan(p, segs)
		for _, l := range lits {
			if l.Own && l.Seg == len(segs)-1 {
				own = true
			}
		}
	}
	if r.yangOwnLit == nil {
		r.yangOwnLit = map[*compiler.CompiledGroup]bool{}
	}
	r.yangOwnLit[group] = own
	return own
}

// notesPlaces reports whether the places of the records groups save are
// noted.
func (r *Runtime) notesPlaces() bool {
	return r.yangValidator != nil && r.yangListsOf().counting
}

func mapPtr(m map[string]interface{}) uintptr { return reflect.ValueOf(m).Pointer() }

// noteYANGPlace notes that group, whose key in the validation results is
// resultKey, saved a record at parts below root; counts is set when the group's
// places are counted (countsPlaces), and placeholder when the record
// matched no input (a default= record).
func (r *Runtime) noteYANGPlace(group *compiler.CompiledGroup, resultKey string, root map[string]interface{}, parts []pathPart, counts, placeholder bool) {
	container, key, uncertain := placeOf(root, parts)
	if container == nil {
		return
	}
	k := yangPlaceKey{container: mapPtr(container), key: key}
	p := r.yangPlaces[k]
	if p == nil {
		keys := make([]string, len(parts))
		for i, part := range parts {
			keys[i] = part.key
		}
		p = &yangPlace{container: container, key: key, path: strings.Join(keys, "."), input: r.yangInput, root: mapPtr(root), uncertain: uncertain}
		if r.yangPlaces == nil {
			r.yangPlaces = map[yangPlaceKey]*yangPlace{}
		}
		r.yangPlaces[k] = p
		r.yangPlaceOrder = append(r.yangPlaceOrder, p)
	}
	var s *yangSaves
	for _, x := range p.saves {
		if x.group == group {
			s = x
			break
		}
	}
	if s == nil {
		s = &yangSaves{group: group, key: resultKey}
		p.saves = append(p.saves, s)
	}
	if _, ok := r.yangListsOf().shaped[group]; ok {
		p.shaped = true
		if t, ok := nullTargetOf(root, parts); ok {
			if !slices.ContainsFunc(s.nullTargets, func(x nullTarget) bool { return x.key == t.key && mapPtr(x.container) == mapPtr(t.container) }) {
				s.nullTargets = append(s.nullTargets, t)
			}
		} else if slices.ContainsFunc(parts, func(x pathPart) bool { return x.key == "_" }) {
			s.nullUnknown = true
		}
	}
	s.saved++
	if placeholder {
		s.placeholders++
	}
	if counts {
		p.counted = true
		if r.yangCounted == nil {
			r.yangCounted = map[*compiler.CompiledGroup]bool{}
		}
		r.yangCounted[group] = true
	}
}

// placeOf returns the dict that holds a record just saved at parts below
// root, and its key there: dictByPath's walk, entering the last item of
// a list. uncertain is set for a path with a null segment, and for the
// "_anonymous_" place.
func placeOf(root map[string]interface{}, parts []pathPart) (map[string]interface{}, string, string) {
	cur := root
	for i, part := range parts {
		if part.key == "_" {
			return root, part.key, "its path has a null segment ('_'), which merges a record into another element"
		}
		if i == len(parts)-1 {
			if strings.HasPrefix(part.key, "_anonymous_") {
				return cur, part.key, "it has no name, so its records are saved under '_anonymous_' with every other anonymous group's"
			}
			return cur, part.key, ""
		}
		switch v := cur[part.key].(type) {
		case map[string]interface{}:
			cur = v
		case []interface{}:
			if len(v) == 0 {
				return nil, "", ""
			}
			last, ok := v[len(v)-1].(map[string]interface{})
			if !ok {
				return nil, "", ""
			}
			cur = last
		default:
			return nil, "", ""
		}
	}
	return nil, "", ""
}

// entries counts the list entries at p in the results, or says why it
// can't.
func (p *yangPlace) entries() (int, string) {
	if p.uncertain != "" {
		return 0, p.uncertain
	}
	switch v := p.container[p.key].(type) {
	case map[string]interface{}:
		return 1, ""
	case []interface{}:
		for _, item := range v {
			if _, ok := item.(map[string]interface{}); !ok {
				return 0, "the results there hold values that are not records (an itemized value, or a macro's result that isn't a dict)"
			}
		}
		return len(v), ""
	}
	return 0, "the results no longer hold the records there"
}

// checkYANGCounts checks the entry counts of the places noted in the
// results map root (every place when root is nil), and forgets them.
func (r *Runtime) checkYANGCounts(root map[string]interface{}) {
	if len(r.yangPlaceOrder) == 0 {
		return
	}
	var rootPtr uintptr
	if root != nil {
		rootPtr = mapPtr(root)
	}
	keep := r.yangPlaceOrder[:0]
	for _, p := range r.yangPlaceOrder {
		if root != nil && p.root != rootPtr {
			keep = append(keep, p)
			continue
		}
		delete(r.yangPlaces, yangPlaceKey{container: mapPtr(p.container), key: p.key})
		if p.counted {
			r.checkYANGPlace(p)
		}
		if p.shaped {
			r.checkYANGShape(p)
		}
	}
	for i := len(keep); i < len(r.yangPlaceOrder); i++ {
		r.yangPlaceOrder[i] = nil
	}
	r.yangPlaceOrder = keep
}

// checkYANGPlace checks the entries at p against the limits of the lists
// of the counted groups that saved there.
func (r *Runtime) checkYANGPlace(p *yangPlace) {
	ls := r.yangListsOf()
	done := map[*yangList]bool{}
	for _, s := range p.saves {
		l := ls.byPath[s.group.Attributes["yang"]]
		if l == nil || done[l] || !r.yangCounted[s.group] {
			continue
		}
		done[l] = true
		r.checkYANGList(p, l)
	}
}

// checkYANGList checks the entries at p against the limits of the list
// l, for the groups at p whose yang= names it.
func (r *Runtime) checkYANGList(p *yangPlace, l *yangList) {
	ls := r.yangListsOf()
	lim := l.lim
	var mine []*yangSaves
	var other *compiler.CompiledGroup
	saved, placeholders := 0, 0
	for _, s := range p.saves {
		if ls.byPath[s.group.Attributes["yang"]] == l {
			mine = append(mine, s)
			saved += s.saved
			placeholders += s.placeholders
		} else if other == nil {
			other = s.group
		}
	}
	where := fmt.Sprintf("at '%s'", p.path)
	if p.input != "" {
		where += fmt.Sprintf(" of input '%s'", p.input)
	}
	n, why := p.entries()
	errs := false
	var msg string
	if why != "" {
		n = saved
		if len(mine) == 1 {
			why = "its entries there can't be counted: " + why
		} else {
			why = "the entries there can't be counted: " + why
		}
		switch {
		case uint64(n) > lim.Max:
			msg = fmt.Sprintf("%s %d %s for list '%s' %s, more than its max-elements %d; not an error, as %s", savedBy(mine), n, plural(n, "record", "records"), lim.List, where, lim.Max, why)
		case uint64(n) < lim.Min:
			msg = fmt.Sprintf("%s %d %s for list '%s' %s, fewer than its min-elements %d; not an error, as %s", savedBy(mine), n, plural(n, "record", "records"), lim.List, where, lim.Min, why)
		default:
			return
		}
	} else {
		has := fmt.Sprintf("List '%s' has %d %s in the results %s", lim.List, n, plural(n, "entry", "entries"), where)
		otherWhy := ""
		if other != nil {
			otherWhy = fmt.Sprintf("group '%s', whose records may not be entries of this list, saves records there too", other.Name)
		}
		switch {
		case n > 0 && uint64(n) > lim.Max:
			msg = fmt.Sprintf("%s, more than its max-elements %d", has, lim.Max)
			if otherWhy != "" {
				msg += "; not an error, as " + otherWhy
			} else {
				errs = true
			}
		case n > 0 && uint64(n) < lim.Min:
			msg = fmt.Sprintf("%s, fewer than its min-elements %d", has, lim.Min)
			switch {
			case otherWhy != "":
				msg += "; not an error, as " + otherWhy
			case l.whole == "":
				msg += "; not an error, as the place may not hold the whole list: " + l.why
			case placeholders > 0:
				msg += "; not an error, as the records there matched no input: a group's default= record"
			default:
				errs = true
			}
		default:
			return
		}
	}
	reported := map[string]bool{}
	for _, s := range mine {
		if reported[s.group.Name] {
			continue
		}
		reported[s.group.Name] = true
		res := &yang.ValidationResult{Valid: !errs, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{}}
		e := &yang.ValidationError{GroupName: s.group.Name, Path: s.group.Attributes["yang"], Message: msg}
		if w := r.writes(); w != nil {
			// The check of the node that holds the list, where it counts
			// the same list there, owns the count (#751): pruneCounts
			// drops this one then.
			w.placeCounts = append(w.placeCounts, placeCount{e: e, container: p.container, key: p.key, list: lim.List})
		}
		if errs {
			res.Errors = append(res.Errors, e)
		} else {
			res.Warnings = append(res.Warnings, e)
		}
		r.validationResults[s.group.Name] = yang.MergeResults(r.validationResults[s.group.Name], res)
	}
}

// savedBy is the subject of a count warning: "The group saved", or, for
// several groups, "Groups 'a' and 'b' saved".
func savedBy(saves []*yangSaves) string {
	if len(saves) == 1 {
		return "The group saved"
	}
	names := make([]string, len(saves))
	for i, s := range saves {
		names[i] = "'" + s.group.Name + "'"
	}
	return "Groups " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1] + " saved"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// shapeSavers names the groups that saved records at a place: "the
// group", or the groups by name, an unnamed group counted.
func shapeSavers(saves []*yangSaves) string {
	if len(saves) == 1 {
		return "the group"
	}
	var names []string
	unnamed := 0
	for _, s := range saves {
		if s.group.Name == "" {
			unnamed++
		} else {
			names = append(names, "'"+s.group.Name+"'")
		}
	}
	switch unnamed {
	case 0:
	case 1:
		names = append(names, "an unnamed group")
	default:
		names = append(names, fmt.Sprintf("%d unnamed groups", unnamed))
	}
	if len(names) == 1 {
		return names[0]
	}
	return "groups " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// checkYANGShape checks that each container the shaped groups at p bind
// has one instance where their records went: the results hold one dict
// there, not a list (#682). For a path with a null segment ('_') that is
// the value its records merge into (nullTarget). Where that can't be told
// (p.uncertain, a merge target not found, or results there that aren't
// records) and the groups saved more than one record there, it is a
// warning that says why, which gate 2 counts as a failure: nothing it
// can't judge passes silently. The records are validated one by one
// besides.
func (r *Runtime) checkYANGShape(p *yangPlace) {
	ls := r.yangListsOf()
	null := slices.ContainsFunc(strings.Split(p.path, "."), func(k string) bool { return k == "_" })
	done := map[string]bool{}
	for _, s := range p.saves {
		name, ok := ls.shaped[s.group]
		path := s.group.Attributes["yang"]
		if !ok || done[path] {
			continue
		}
		done[path] = true
		var mine []*yangSaves
		var other *compiler.CompiledGroup
		saved := 0
		for _, x := range p.saves {
			if x.group.Attributes["yang"] == path {
				mine = append(mine, x)
				saved += x.saved
			} else if other == nil {
				other = x.group
			}
		}
		at := func(path string) string {
			where := fmt.Sprintf("at '%s'", path)
			if p.input != "" {
				where += fmt.Sprintf(" of input '%s'", p.input)
			}
			return where
		}
		type finding struct {
			msg string
			err bool
		}
		var found []finding
		cantCheck := func(where, why string) {
			if saved > 1 { // one record makes at most one instance
				found = append(found, finding{msg: fmt.Sprintf("Container '%s' %s can't be checked for one instance: %s; %s saved %d records there", name, where, why, shapeSavers(mine), saved)})
			}
		}
		// The values the records went into, by where they are.
		type target struct {
			where string
			val   interface{}
		}
		var targets []target
		switch {
		case null:
			unknown := false
			for _, x := range mine {
				unknown = unknown || x.nullUnknown
				for _, t := range x.nullTargets {
					if t.container == nil {
						continue // the results are one dict
					}
					// A record merges into the dict at the path, or the
					// last of a list there (the '*' of the path, or
					// another group's records): one instance.
					v := t.container[t.key]
					if l, ok := v.([]interface{}); ok {
						if m, ok := lastDict(l); ok {
							v = m
						} else {
							v = nil
						}
					}
					targets = append(targets, target{at(t.path), v})
				}
			}
			if unknown {
				cantCheck(at(p.path), "its path has a null segment ('_'), and the value its records merge into can't be found")
			}
		case p.uncertain != "":
			cantCheck(at(p.path), p.uncertain)
		default:
			targets = append(targets, target{at(p.path), p.container[p.key]})
		}
		for _, t := range targets {
			switch v := t.val.(type) {
			case map[string]interface{}:
				// one instance
			case []interface{}:
				if !slices.ContainsFunc(v, func(item interface{}) bool { _, ok := item.(map[string]interface{}); return !ok }) {
					msg := fmt.Sprintf("Container '%s' is a list of %d %s in the results %s, where YANG has one instance", name, len(v), plural(len(v), "entry", "entries"), t.where)
					if other == nil {
						msg += ": bind the list they are entries of, or save one record there"
					} else {
						msg += fmt.Sprintf("; not an error, as group '%s', whose records may not be instances of this container, saves records there too", other.Name)
					}
					found = append(found, finding{msg: msg, err: other == nil})
				} else {
					cantCheck(t.where, "the results there hold values that are not records (an itemized value, or a macro's result that isn't a dict)")
				}
			default:
				cantCheck(t.where, "the results no longer hold the records there")
			}
		}
		if len(found) == 0 {
			continue
		}
		reported := map[string]bool{}
		for _, x := range mine {
			if reported[x.key] {
				continue
			}
			reported[x.key] = true
			res := &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{}}
			for _, f := range found {
				e := &yang.ValidationError{GroupName: x.group.Name, Path: path, Message: f.msg}
				if f.err {
					res.Valid = false
					res.Errors = append(res.Errors, e)
				} else {
					res.Warnings = append(res.Warnings, e)
				}
			}
			r.validationResults[x.key] = yang.MergeResults(r.validationResults[x.key], res)
		}
	}
}
