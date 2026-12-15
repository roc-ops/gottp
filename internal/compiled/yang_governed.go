package compiled

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/yang"
)

// Gate 2 checks every place in the output the bound schema governs,
// whichever group saved there (#734).
//
// The places checkAfterSave checks are the ones bound groups saved to. A
// value elsewhere under a bound node was silent: at a place only unbound
// groups saved to, at a path with a '_' in the middle, at "_anonymous_",
// or in an input (per_input) where no bound group saved.
//
// A place is governed when it is at the output path of a bound group: the
// group's path (its parents' paths, then its own, as TTP saves it), with
// any trailing '_' segments dropped (they merge into the value before
// them). checkAfterSave walks each results map along each bound group's
// path, entering every key a dynamic segment ("{{ name }}") may have made,
// every dict entry of a list on the way, and, at a '_' segment, both the
// value it merges into and a '_' key it may have left. The keys the bound
// paths take are the output's skeleton: each is a bound path's, and what
// is at its end is that path's place, judged there.
//
// The invariant. A value at a governed place is skipped only when a bound
// group's check is proven to have run on that value where it is, after it
// was last written: a check after the save saw the dict that holds it (it
// saw the output as it is), or a check of the records saw that dict with
// that field after the field's last write (the group wrote the value
// there and its check ran on it), or itemize appended it for a bound
// group, whose check ran on the record it came from. A key of the
// skeleton is not a value of the place: it is the bound path's (a '_'
// key's dicts merge into the place's level, and are judged as it). Every
// other value is checked as the place's node when there is one candidate
// for it, or, when there are several (groups bound to different nodes
// reach the place, a bound path through it names another node there, the
// schema's child of that name is another node, or an unbound group's
// static path names it, which says no node), reported in one warning
// that the place can't be checked, naming the candidates. A dict a bound
// group stored as its record has that group's node. Nothing is skipped
// because a place, or the last writer of a key, is covered: the decision
// is per value (judgePlace, fieldCheckedAs, govCovered).
//
// Where the output's shape doesn't match the schema, that is a finding,
// not a reason to skip: a value that isn't a record (a scalar, a list's
// scalar items) where the node is a container or a list (an error, naming
// the group that wrote each value), at the place or at a segment above it
// that stands for a container or a list of the schema; a list where a
// segment above stands for a container (a warning). A segment stands for
// a schema node when it and every segment after it, up to the place, name
// the node's data ancestors in order ('_' segments, which merge, left
// out; the place stands for the bound node, and, for a list bound with a
// key segment last, the segment before it for the list's map): a
// dynamic or "_anonymous_" segment, or another name, ends that. A scalar
// at a dynamic key that names a leaf of the parent container is that
// leaf's value, and checked as it.
//
// A dynamic last segment of a group bound to a container (not a list's
// key) takes every key of the dicts above it, but only the keys the
// group saved are its places. The others are the dict's own keys, judged
// by the schema under the node the dict is: the node the segment before
// the dynamic one stands for, '_' segments left out, a container or a
// list's entry (judgeSibling, #749). A place a bound path also reaches
// is that path's.
//
// A bound path that keys an entry of a list (its own literal key, or a
// key segment at a list above its node) makes every entry of that list's
// map a place of its own, judged as the list's entry with its keys put
// back, whichever group saved it (#773): the entry above the bound node,
// and the entries beside the one the path names. Its skeleton keys (the
// bound paths below it) are left to their places, a key a bound group's
// records' check judged is not judged again, and an entry a bound path
// ends at, or a bound group saved, is that group's (entryLists). Under a
// dynamic segment above the list's map, the map is judged only where gg
// saved a place through that key that no other group's path claims: else
// the node there is unknowable, and nothing is added (#785). At a level
// of a multi-key list's map above its last, a record (partialRecord) is
// an entry its path keyed with fewer segments than the list has keys:
// that is reported (partialKeyPath), and the record judged as the entry
// with the keys it was given; a dict in it named as a node of the list
// is its field when its fields are that node's, the next key's entry
// when none are, and one warning when it holds both (childReading,
// #794); any other dict is the next key's entry (#785). A list the
// schema places from the bound node up, which PathPlan doesn't (one
// segment for several keys, a segment above it the schema doesn't
// name), is such a list too, and a key segment of a list above the bound
// node is no dynamic segment whose node is unknowable (#794).
//
// A key segment that is one variable with formatters ("{{ name | upper }}",
// which TTP writes into the output as it is) is a dynamic segment for the
// walk: the map's other keys are the list's entries, as beside the
// variable alone; its own key is opaque, never put back, checked or
// compared with a key leaf (opaqueSeg, #812). Where a bound list path's own
// keys are all variables, a scalar at the list's map is not a record, as
// entryLists' walk finds beside a literal own key (firstOwn, #812). An
// unbound path with no bound group above it, through another entry of a
// list a bound path keys, names that list's nodes as the bound path does
// (besideNode, #812): a candidate with a node, not an unknown one.
//
// A kept finding says where it is in the output and names the group that
// saved the value (or the node) there when that is known; it is at a line
// only when the line captured the value (the line rule of checkPlace),
// else at none. It is in the results of the bound group whose path the
// place is on. The walk is linear in the output: each bound group's walk
// enters only values on its path, and a value at most once per '_'
// expansion.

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
	// raw is segs with their formatters (ownKeySegs), and ownKeys,
	// for a group bound to a list, which of its last segments key that
	// list's entry (one per key, PathPlan's Own keys and literals), true
	// for a dynamic one (#744).
	raw     []string
	ownKeys []bool
	// lastVar is the variable of the path's last segment when it is one
	// variable alone (its key in the output is the variable's value).
	lastVar string
	// node is the bound node's identity, kind its kind (NodeKind), and
	// name its name.
	node uintptr
	kind string
	name string
	// entryLists are the lists whose entries gg's path keys, literally or
	// not, above its node or (literally) as its own keys: every entry of
	// their maps is judged as the list's entry (#773).
	entryLists []*govEntryList
	// entryKeys is set for the group an entryList judges the entries of a
	// list as (govEntryList.as): the list's key leaves, which the last
	// keys of a place's path key there.
	entryKeys []string
	// sibAt is the indices of its literal key segments of a list above
	// its node, where the walk enters the entry's siblings too: the rest
	// of the path goes into a list (a nested list, or the bound one),
	// whose maps in every entry are that list's (#803).
	sibAt map[int]bool
	// starKey is, for a group bound to a list whose path ends in its key
	// segment followed by one '*' (yang.Validator.OwnStarKey, #752), the
	// key leaf's name.
	starKey string
	// opaque is set when a segment of its path is one variable with
	// formatters (opaqueSeg), a key of the map whatever its value (#812);
	// plainKeys caches plainOwnKeySegs.
	opaque    bool
	plainKeys []ownKeySeg
	plainDone bool
}

// plainOwnKeySegs is ownKeySegs of gg's path with its formatted segments
// read as the variables alone (plainVarSegs): the keys a sibling entry's
// segments give it there, the opaque one's left out by restoreKey (#812).
func (gg *govGroup) plainOwnKeySegs(r *Runtime) []ownKeySeg {
	if gg.plainDone {
		return gg.plainKeys
	}
	gg.plainDone = true
	segs := plainVarSegs(gg.raw)
	pk := r.yangValidator.PathVarPlan(gg.yang, segs)
	for i, s := range segs {
		sub := wholeVarSegRe.FindStringSubmatch(s)
		if sub == nil || sub[2] == "*" {
			continue
		}
		for _, k := range pk[sub[1]] {
			if k.Own && k.Seg == i {
				gg.plainKeys = append(gg.plainKeys, ownKeySeg{seg: i, field: k.Leaf.Name})
			}
		}
	}
	if n := len(segs); n > 0 && gg.starKey != "" && (len(gg.plainKeys) == 0 || gg.plainKeys[len(gg.plainKeys)-1].seg != n-1) {
		if sub := wholeVarSegRe.FindStringSubmatch(segs[n-1]); sub != nil && sub[2] == "*" {
			gg.plainKeys = append(gg.plainKeys, ownKeySeg{seg: n - 1, field: gg.starKey})
		}
	}
	return gg.plainKeys
}

// litKeysAfter reports whether every segment of gg's path after the
// segment i is a literal key segment of the list gg binds, one of its own
// keys (ownKeys): the entry ends at the path's end (#873).
func (gg *govGroup) litKeysAfter(i int) bool {
	n, k := len(gg.segs), len(gg.ownKeys)
	if gg.kind != "list" || i >= n-1 || i < n-k {
		return false
	}
	for s := i + 1; s < n; s++ {
		if gg.ownKeys[s-(n-k)] {
			return false
		}
	}
	return true
}

// plainVarSegs is segs with each segment that is one variable with
// formatters ("{{ name | upper }}", yang.OneVarSeg) written as the
// variable alone, its '*'s kept: a key of the map all the same, whatever
// its value, as a dynamic segment's is (#812). The key it makes in the
// output is opaque (opaqueSeg): never put back nor compared.
func plainVarSegs(segs []string) []string {
	var out []string
	for i, s := range segs {
		k := strings.TrimRight(s, "*")
		if !opaqueSeg(k) {
			continue
		}
		if out == nil {
			out = slices.Clone(segs)
		}
		name, _, _ := strings.Cut(strings.TrimSpace(k[2:len(k)-2]), "|")
		out[i] = "{{ " + strings.TrimSpace(name) + " }}" + s[len(k):]
	}
	if out == nil {
		return segs
	}
	return out
}

// opaqueSeg reports whether seg, a path segment or a key in the output,
// is one variable with formatters: TTP writes it into the output as it
// is (#803), a key whose value tells nothing.
func opaqueSeg(seg string) bool {
	return yang.OneVarSeg(seg) && !wholeVarSegRe.MatchString(seg)
}

// dynLast reports whether gg's path's last segment is dynamic: its keys
// are entries' keys (with one '*' too, "ent.{{ name }}*", whose lastVar
// is unset, #803), not a static name.
func (gg *govGroup) dynLast() bool {
	return len(gg.segs) > 0 && dynPathVarRe.MatchString(gg.segs[len(gg.segs)-1])
}

// govEntryList is a list whose map of entries a bound group's path goes
// through: the segments start..start+n-1 of its path key the list's
// entry, one per key leaf. as is the group its entries are judged as: the
// bound group's (its results, its name), bound to the list (#773).
type govEntryList struct {
	start, n int
	as       *govGroup
	// given is the number of the path's segments that key the entry:
	// n, or, for a path through a list with several keys that gives it
	// one segment (top.two.2.cfg for key "a c", #794), 1: what is saved
	// at that segment's key is a record keyed by fewer segments than
	// the list has keys (partialRecord), else a level of the map.
	given int
	// unplanned is set for a list PathPlan doesn't place the path's key
	// segments at (entryLists' second reading): no bound group's records'
	// check judges a literal key there, so the entries' check does.
	unplanned bool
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
	// next is, for a path through the place, the keys its next segments
	// make there: the next key's ("*" for a dynamic one: any key), and
	// "_" when a '_' segment comes first (a '_' key it may leave).
	next []string
	// litNode is, for an unbound group's path that ends at the place, the
	// list entry its last segment, a literal key, makes there as the
	// bound group above it places it (#740's PathLitsBelow), or 0.
	litNode uintptr
	litPath string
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
	next []string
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
			w.notePath(tg.path)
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
			gg.raw = tg.path[:len(gg.segs)]
			if len(gg.segs) == 0 {
				// "_" alone merges into the results themselves: the
				// group's records' own check is all there is.
				r.noteClaims(w, tg, nil)
				continue
			}
			if sub := wholeVarSegRe.FindStringSubmatch(tg.path[len(gg.segs)-1]); sub != nil && sub[2] != "*" {
				gg.lastVar = sub[1]
			}
			gg.node, gg.kind = r.yangValidator.SchemaNodeID(tg.yang), r.yangValidator.NodeKind(tg.yang)
			gg.ownKeys = r.ownKeyKinds(plainVarSegs(gg.raw), tg.yang)
			gg.opaque = slices.ContainsFunc(gg.raw, func(s string) bool { return opaqueSeg(strings.TrimRight(s, "*")) })
			gg.starKey, _ = r.yangValidator.OwnStarKey(tg.yang, gg.raw)
			gg.name = tg.yang[strings.LastIndexAny(tg.yang, "/:")+1:]
			gg.aligned = make([]*yang.Ancestor, len(gg.segs))
			anc := r.yangValidator.AncestorsOf(tg.yang)
			j := 0
			start := len(gg.segs) - 2
			if n := len(gg.segs); gg.kind == "list" && n >= 2 && gg.segs[n-2] == gg.name && gg.segs[n-1] != "_" {
				// A list bound with its key segment last ("lim.{{ id }}",
				// "lim.7"): the segment before is the list's map.
				gg.aligned[n-2] = &yang.Ancestor{Name: gg.name, ID: gg.node, Path: tg.yang}
				start = n - 3
			}
			for i := start; i >= 0 && j < len(anc); i-- {
				if gg.segs[i] == "_" {
					continue // merges: no level of its own
				}
				if !anc[j].Container && gg.segs[i] != anc[j].Name && i >= 1 && gg.segs[i-1] == anc[j].Name {
					// A list above, its key segment ("nport.3",
					// "nport.{{ id }}"): the key is an entry of the
					// list, the segment before it the list's map.
					gg.aligned[i] = &anc[j]
					gg.aligned[i-1] = &anc[j]
					i--
					j++
					continue
				}
				if g := partialKeySegs(gg.segs, i, anc[j], r.yangValidator.ListKeys(anc[j].Path)); g > 0 {
					// A list with several keys given more than one segment
					// but fewer than it has keys ("three.1.x" for key
					// "a b c", #803): each is a key of an entry, the
					// segment before them the list's map.
					for d := 0; d <= g; d++ {
						gg.aligned[i-d] = &anc[j]
					}
					i -= g
					j++
					continue
				}
				if gg.segs[i] != anc[j].Name {
					break
				}
				gg.aligned[i] = &anc[j]
				j++
			}
			gg.entryLists = r.entryLists(gg)
			gg.sibAt = siblingSegs(gg)
			r.noteClaims(w, tg, gg)
			w.bound = append(w.bound, gg)
			if w.byGroup == nil {
				w.byGroup = map[*compiler.CompiledGroup]*govGroup{}
			}
			w.byGroup[tg.cg] = gg
		}
	}
	return w.bound
}

// siblingSegs is gg's sibAt: the literal key segments of each list
// above its node whose entry its path keys with a segment per key
// (entryLists), when a list is below them on the path.
func siblingSegs(gg *govGroup) map[int]bool {
	var out map[int]bool
	for _, el := range gg.entryLists {
		if el.unplanned || el.as.node == gg.node {
			continue
		}
		end := el.start + el.n
		below := gg.kind == "list"
		for j := end; !below && j < len(gg.segs); j++ {
			below = gg.aligned[j] != nil && !gg.aligned[j].Container
		}
		if !below {
			continue
		}
		for j := el.start; j < end; j++ {
			if !dynPathVarRe.MatchString(gg.segs[j]) {
				if out == nil {
					out = map[int]bool{}
				}
				out[j] = true
			}
		}
	}
	return out
}

// partialKeySegs is, for the segment i of segs at a list above a bound
// node (anc, with the key leaves keys), the number g of segments that
// end at i and come right after the list's name, when g is more than
// one and fewer than the list has keys ("three.1.x" for key "a b c",
// #803): the path gives the list's entry g of its keys. 0 otherwise (one
// segment is the rule before it; a segment per key is PathPlan's).
func partialKeySegs(segs []string, i int, anc yang.Ancestor, keys []string) int {
	if anc.Container || segs[i] == anc.Name {
		return 0
	}
	for g := 2; g < len(keys) && i-g >= 0; g++ {
		if s := segs[i-g+1]; s == "_" || s == anc.Name {
			return 0
		}
		if segs[i-g] == anc.Name {
			return g
		}
	}
	return 0
}

// notePath notes a group's path, as the keys it makes in the output:
// formatters dropped, '_' segments (which merge) left out (w.paths).
func (w *yangWrites) notePath(path []string) {
	var keys []string
	for _, seg := range path {
		if k := strings.TrimRight(seg, "*"); k != "_" {
			keys = append(keys, k)
		}
	}
	if len(keys) > 0 {
		w.paths = append(w.paths, keys)
	}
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
			if gg == nil && !full {
				// An unbound child's path under its bound parent: the
				// node the parent's schema gives it there.
				c.node, c.nodePath = r.childNode(tg, path)
				if c.node == 0 && !boundAbove(tg) {
					c.node, c.nodePath = r.besideNode(keys)
				}
			}
			if !full {
				for _, n := range tg.path[i+1:] {
					n = strings.TrimRight(n, "*")
					if n == "_" {
						c.next = append(c.next, "_")
						continue
					}
					if dynPathVarRe.MatchString(n) {
						n = "*"
					}
					c.next = append(c.next, n)
					break
				}
			} else if gg == nil {
				c.litNode, c.litPath = r.litEntryNode(tg)
				if c.litNode == 0 {
					c.litNode, c.litPath = r.childNode(tg, ownPath)
				}
				if c.litNode == 0 && !boundAbove(tg) {
					c.litNode, c.litPath = r.besideNode(keys)
				}
			}
			w.claims[path] = append(list, c)
		}
	}
}

// boundAbove reports whether a bound group is above tg in the output:
// one above it in its tree, up to a path from the results' top (abs).
func boundAbove(tg *treeGroup) bool {
	if tg.abs {
		return false
	}
	for x := tg.parent; x != nil; x = x.parent {
		if x.yang != "" {
			return true
		}
		if x.abs {
			return false
		}
	}
	return false
}

// besideNode is the schema node keys, an unbound group's static path
// with no bound group above it, names, when the path goes through an
// entry of a list a bound path keys other than that path's (a literal
// key where the bound path has another, or a variable: top.ent.e2.sub
// beside top.ent.{{ name }}), matched down from the module's top as the
// bound path is: a container is its name's segment, a list its name's
// followed by one literal key segment per key, and the node is the list
// at an entry's last key. The list must be the bound node or above it.
// 0 when no bound path places it so, or two place it at different
// nodes (#812).
func (r *Runtime) besideNode(keys []string) (uintptr, string) {
	var id uintptr
	var at string
	for _, b := range r.boundFullPaths() {
		var bs []string
		plain := true
		for _, s := range b.path {
			k := strings.TrimRight(s, "*")
			plain = plain && k != "_"
			bs = append(bs, k)
		}
		mod, _, ok := strings.Cut(b.yang, ":")
		if !plain || !ok || len(bs) == 0 || len(keys) == 0 || bs[0] != keys[0] {
			continue
		}
		node := mod + ":" + keys[0]
		kind := r.yangValidator.NodeKind(node)
		diverged := ""
		for i := 1; kind != "" && i < len(keys); {
			if kind == "list" {
				nk := len(r.yangValidator.ListKeys(node))
				if nk == 0 || i+nk > len(keys) {
					kind = ""
					break
				}
				for j := i; j < i+nk; j++ {
					if lit, ok := yang.LitKeySeg(keys[j]); !ok || lit != keys[j] {
						kind = ""
						break
					}
					if diverged == "" && (j >= len(bs) || bs[j] != keys[j]) {
						if j < len(bs) {
							diverged = node
						} else {
							kind = "" // below the bound path: its own rules
						}
					}
				}
				if i += nk; kind == "" || i == len(keys) {
					break
				}
			}
			if diverged == "" && (i >= len(bs) || bs[i] != keys[i]) {
				kind = ""
				break
			}
			ck, _, cp := r.yangValidator.ChildOf(node, keys[i])
			if ck != "container" && ck != "list" {
				kind = ""
				break
			}
			node, kind = cp, ck
			i++
		}
		if kind == "" || diverged == "" || (b.yang != diverged && !strings.HasPrefix(b.yang, diverged+"/")) {
			continue
		}
		n := r.yangValidator.SchemaNodeID(node)
		if n == 0 || (id != 0 && id != n) {
			return 0, ""
		}
		id, at = n, node
	}
	return id, at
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
	// dyn is set once the path took a dynamic segment's key; unplaced
	// once it took one that isn't the key of a list the schema places
	// there from the bound node up (gg.aligned): a key segment of a list
	// above is that list's entry whatever its value (#794).
	dyn, unplaced bool
	// sib is set once the walk took a key of a sibling entry (sibAt):
	// not the one the path names (#803).
	sib bool
	// keys and dicts are the keys the walk took to m, and the dict at
	// each (m last), for the keys a path's own key segments took
	// (ownKeysAt, #744).
	keys  []string
	dicts []map[string]interface{}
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
	keys := append(slices.Clip(at.keys), key)
	switch x := v.(type) {
	case map[string]interface{}:
		next = append(next, govAt{x, where, path, at.claimed, at.dyn, at.unplaced, at.sib, keys, append(slices.Clip(at.dicts), x)})
	case []interface{}:
		for i, item := range x {
			if m, ok := item.(map[string]interface{}); ok {
				next = append(next, govAt{m, fmt.Sprintf("%s[%d]", where, i), path, at.claimed, at.dyn, at.unplaced, at.sib, keys, append(slices.Clip(at.dicts), m)})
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
	// root and input are the results map's; parent is, for a place a
	// dynamic segment's key made under a container the path stands for,
	// that container (a scalar there may be its leaf's value).
	root   map[string]interface{}
	input  string
	parent *yang.Ancestor
	// keys and dicts are the keys from root to the place (its own key
	// last) and the dict at each but the last (govAt).
	keys  []string
	dicts []map[string]interface{}
	// sib is, for the keys of a dict a dynamic segment bound to a
	// container takes that its group didn't save (siblings of its
	// instances), that group, and sibParent the node the dict is an
	// instance (or a list's entry) of: sibKeys, the keys no bound path
	// reaches too, are judged by the schema under it, the dict their
	// conditions' context (#749). Such a place is the dict's (key "",
	// where the dict's); each key's own place (byKey) is judged only
	// when a bound path reaches it (inOrder).
	sib       *govGroup
	sibParent *yang.Ancestor
	sibKeys   []string
	sibSet    map[string]bool // sibKeys, for a constant-time look-up
	inOrder   bool
	// entryLit is, for the place of a list's entry a bound path keys
	// (#773), whether each of its keys is a literal a bound path names
	// at that level (its records' check judges it).
	entryLit []bool
	// partial is, for such a place where the path gave fewer keys than
	// the list has (a record at a key level, #785), how many it gave.
	partial int
	// partialRec is that record (the first, for a list of them), whose
	// incomplete key path judgePlace reports (partialKeyPath); nextKeys
	// are the keys of its dicts that are the next key's entries, judged
	// as such, not as its fields.
	partialRec map[string]interface{}
	nextKeys   map[string]bool
	// itemWhere is, for a place whose records are judged each at its own
	// item of the list there (judgePlace's itemAt), each record's place,
	// by its canonical dict (#803).
	itemWhere map[uintptr]string
	// ambiguous is set for the place of a dict in such a record whose key
	// names a node of the list and is a value of the next key too, the
	// dict holding fields of both readings (childReading, #794): one
	// warning says it can't be checked.
	ambiguous bool
}

// governedPlaces walks root (of input) along every bound group's path and
// returns its governed places, noting the skeleton the bound paths take
// and reporting, on the way, the lists and the values that aren't records
// at segments that stand for a container or a list (see above).
func (r *Runtime) governedPlaces(w *yangWrites, root map[string]interface{}, input string) []*govPlace {
	if w.walked == nil {
		w.walked = map[uintptr]bool{}
	}
	if root == nil || w.walked[mapID(root)] {
		return nil
	}
	w.walked[mapID(root)] = true
	if w.skeleton == nil {
		w.skeleton = map[uintptr]map[string]bool{}
	}
	skel := func(m map[string]interface{}, k string) {
		set := w.skeleton[mapID(m)]
		if set == nil {
			set = map[string]bool{}
			w.skeleton[mapID(m)] = set
		}
		set[k] = true
	}
	// A list at a place a bound group saved to is that group's (its
	// shape is checked by checkYANGShape, or the group binds a list).
	noted := map[afterPlaceKey]bool{}
	notedBy := map[afterPlaceKey][]*compiler.CompiledGroup{}
	for _, p := range w.places {
		pk := afterPlaceKey{container: mapID(p.container), key: p.key}
		noted[pk] = true
		notedBy[pk] = append(notedBy[pk], p.group)
	}
	shaped := map[afterPlaceKey]bool{}
	byKey := map[afterPlaceKey]*govPlace{}
	sibs := map[uintptr]*govPlace{}
	var order []*govPlace
	// The maps of the lists whose entries a bound path keys (#773).
	type entryMap struct {
		at govAt
		el *govEntryList
	}
	var entryMaps []entryMap
	// A list map under a dynamic segment above it is that list's only
	// where gg itself saved a place through it that no other group's
	// static path claims: then gg's own record there is judged as the
	// list's, and so is the map (#785). Elsewhere the node the dynamic
	// key stands for is not known, and nothing is added.
	type dynEntryMap struct {
		em entryMap
		gg *govGroup
	}
	var dynMaps []dynEntryMap
	confirmed := map[*govGroup]map[uintptr]bool{}
	sibMaps := map[uintptr]bool{}
	// notRec gathers the scalars at a map whose bound path's keys are
	// all variables (firstOwn).
	var notRec govResults
	defer notRec.merge(r)
	for _, gg := range r.boundGroups(w) {
		cur := []govAt{{m: root}}
		for i, seg := range gg.segs {
			last := i == len(gg.segs)-1
			for _, el := range gg.entryLists {
				if el.start != i {
					continue
				}
				for _, at := range cur {
					// Not where candidates differ; under a dynamic key
					// only where gg saved through it (dynMaps).
					switch {
					case len(at.claimed) > 0:
					case at.unplaced:
						dynMaps = append(dynMaps, dynEntryMap{entryMap{at, el}, gg})
					default:
						entryMaps = append(entryMaps, entryMap{at, el})
					}
				}
			}
			var next []govAt
			if seg == "_" {
				// The records merged into the value before the '_', or
				// went under a '_' key it left there.
				for _, at := range cur {
					next = append(next, at)
					if _, ok := at.m["_"]; ok {
						skel(at.m, "_")
					}
					next = appendDicts(next, at.m["_"], at, "_")
				}
				cur = next
				continue
			}
			keys := []string{seg}
			dynamic := dynPathVarRe.MatchString(seg) || yang.OneVarSeg(seg)
			// A key segment of a list above the bound node, as the schema
			// places it from that node up.
			keyPlaced := i >= 1 && gg.aligned[i] != nil && !gg.aligned[i].Container && gg.aligned[i-1] == gg.aligned[i]
			// A dynamic key bound to a container (not a list's key) can
			// be any key of the dict above it: only the keys the group
			// saved are its places; the others are that dict's own keys,
			// judged by the schema under the node the dict is (#749).
			sibling := dynamic && last && gg.kind != "list"
			// The first of a list's own key segments when all of them are
			// dynamic (two.{{ a }}.{{ c }}): its keys are the map's (#812).
			firstOwn := dynamic && gg.kind == "list" && len(gg.ownKeys) >= 2 && i == len(gg.segs)-len(gg.ownKeys) && !slices.Contains(gg.ownKeys, false)
			var parent *yang.Ancestor
			if sibling {
				parent = dictNode(gg, i)
			}
			for _, at := range cur {
				if at.sib && last && dynamic && gg.kind == "list" && !sibMaps[mapID(at.m)] {
					// The bound list's map in a sibling entry: its own
					// map's check, as the map the group saved in gets
					// (checkOwnDyn): the map-wide findings (#803).
					sibMaps[mapID(at.m)] = true
					r.siblingMap(w, gg, at, input)
				}
				if dynamic || gg.sibAt[i] {
					// A literal key of a list above the node (sibAt):
					// every entry, the one the path names first.
					keys = keys[:0]
					for k := range at.m {
						if k == seg || !dynamic && k == "_" && w.skeleton[mapID(at.m)]["_"] {
							continue
						}
						keys = append(keys, k)
					}
					sort.Strings(keys)
					if !dynamic {
						keys = append([]string{seg}, keys...)
					} else if _, ok := at.m[seg]; ok {
						keys = append(keys, seg)
						sort.Strings(keys)
					}
				}
				for _, k := range keys {
					v, ok := at.m[k]
					if !ok {
						continue
					}
					if firstOwn && !at.unplaced && len(at.claimed) == 0 && !isRecords(v) && v != nil {
						// A scalar at a key of the map of the list gg
						// binds, its own keys all dynamic: not a record
						// where an entry is (#742), as entryLists' walk
						// finds beside a literal own key (#803, #812).
						pk := afterPlaceKey{container: mapID(at.m), key: k}
						if _, isList := v.([]interface{}); !isList && !noted[pk] && !shaped[pk] {
							shaped[pk] = true
							// Gathered, one merge per key: a merge per value
							// would cost the findings so far each time.
							notRec.add(r.govKey(w, gg), &yang.ValidationResult{Valid: false, Errors: []*yang.ValidationError{r.notRecordErr(gg, joinWhere(at.where, k), input, v, w.last(at.m, k))}, Warnings: []*yang.ValidationError{}})
						}
						continue
					}
					at := at
					at.dyn = at.dyn || dynamic
					at.sib = at.sib || (gg.sibAt[i] && k != seg)
					at.unplaced = at.unplaced || (dynamic && !keyPlaced)
					if sibling && !w.savedAt(gg, notedBy[afterPlaceKey{container: mapID(at.m), key: k}], at.m[k]) {
						if parent == nil || (k == "_" && w.skeleton[mapID(at.m)]["_"]) {
							// No node known for the dict (as before #749),
							// or the '_' key the walk merged.
							continue
						}
						pk := afterPlaceKey{container: mapID(at.m), key: k}
						if byKey[pk] == nil {
							// The key's own place, for a bound path that
							// reaches it too.
							byKey[pk] = &govPlace{container: at.m, key: k, where: joinWhere(at.where, k), root: root, input: input, keys: append(slices.Clip(at.keys), k), dicts: at.dicts}
						}
						sb := sibs[mapID(at.m)]
						if sb == nil {
							sb = &govPlace{container: at.m, where: at.where, root: root, input: input, keys: at.keys, dicts: at.dicts, sib: gg, sibParent: parent, inOrder: true}
							sibs[mapID(at.m)] = sb
							order = append(order, sb)
						}
						if !sb.sibSet[k] {
							if sb.sibSet == nil {
								sb.sibSet = map[string]bool{}
							}
							sb.sibSet[k] = true
							sb.sibKeys = append(sb.sibKeys, k)
						}
						continue
					}
					if last && at.dyn {
						// The other groups' static paths at the place a
						// dynamic key led to (a path that ends above the
						// place is no candidate at it).
						skip, claimed := r.dynamicClaim(w, gg, joinWhere(at.path, k))
						if skip {
							// A group bound to another node saves at that
							// static path: the place is its (its walk
							// reaches it), not this group's.
							continue
						}
						if len(claimed) > 0 {
							at.claimed = append(slices.Clip(at.claimed), claimed...)
						}
					}
					if last {
						skel(at.m, k) // the place itself
						pk := afterPlaceKey{container: mapID(at.m), key: k}
						if at.dyn && len(gg.entryLists) > 0 && len(at.claimed) == 0 && w.savedAt(gg, notedBy[pk], v) {
							if confirmed[gg] == nil {
								confirmed[gg] = map[uintptr]bool{}
							}
							for _, d := range at.dicts {
								confirmed[gg][mapID(d)] = true
							}
						}
						gp := byKey[pk]
						if gp == nil {
							gp = &govPlace{container: at.m, key: k, where: joinWhere(at.where, k), root: root, input: input, keys: append(slices.Clip(at.keys), k), dicts: at.dicts}
							byKey[pk] = gp
						}
						if !gp.inOrder {
							gp.inOrder = true
							order = append(order, gp)
						}
						if len(gp.groups) == 0 && dynamic && i > 0 && gg.aligned[i-1] != nil && gg.aligned[i-1].Container {
							// The first group whose place it is (a sibling's
							// place may have been made before).
							gp.parent = gg.aligned[i-1]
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
					if len(next) > n {
						skel(at.m, k) // a key the walk goes on into
					}
					anc := gg.aligned[i]
					if anc == nil || len(at.claimed) > 0 {
						continue
					}
					sk := afterPlaceKey{container: mapID(at.m), key: k}
					if shaped[sk] || noted[sk] {
						continue
					}
					switch x := v.(type) {
					case map[string]interface{}:
					case []interface{}:
						if anc.Container && len(next)-n > 1 {
							shaped[sk] = true
							r.govShape(w, gg, anc, joinWhere(at.where, k), input, next[n:], len(x))
						}
						var writers []*yangWrite
						for idx, item := range x {
							if _, ok := item.(map[string]interface{}); !ok {
								if writers == nil {
									writers = w.itemWriters(at.m, k, x)
								}
								shaped[sk] = true
								r.scalarAbove(w, gg, anc, at.m, k, fmt.Sprintf("%s[%d]", joinWhere(at.where, k), idx), input, item, writers[idx])
							}
						}
					default:
						// A scalar where a container or a list is: no
						// check of any node proves it.
						shaped[sk] = true
						r.scalarAbove(w, gg, anc, at.m, k, joinWhere(at.where, k), input, v, w.last(at.m, k))
					}
				}
			}
			cur = next
		}
	}
	// A sibling key a bound path reaches too is that path's place.
	for _, sb := range sibs {
		keep := sb.sibKeys[:0]
		for _, k := range sb.sibKeys {
			if gp := byKey[afterPlaceKey{container: mapID(sb.container), key: k}]; gp == nil || len(gp.groups) == 0 {
				keep = append(keep, k)
			}
		}
		sb.sibKeys = keep
	}
	// Every entry of a list map a bound path keys is the list's entry,
	// whichever group saved it: judged as one (#773), unless a bound
	// path ends there (its place) or a bound group saved there (its
	// checks).
	for _, dm := range dynMaps {
		if confirmed[dm.gg][mapID(dm.em.at.m)] {
			entryMaps = append(entryMaps, dm.em)
		}
	}
	// A list's entries below another's first: a bound path's place below
	// an entry is judged before the entry, whose check leaves it to that
	// place (entryUnder), as the walk's own places are (#803).
	slices.SortStableFunc(entryMaps, func(a, b entryMap) int { return b.el.start - a.el.start })
	entrySeen := map[afterPlaceKey]bool{}
	litTaken := map[afterPlaceKey]bool{}
	for _, em := range entryMaps {
		m := em.at.m
		if em.el.unplanned {
			continue
		}
		for d := 0; d < em.el.given && m != nil; d++ {
			seg := em.el.as.segs[em.el.start+d]
			if dynPathVarRe.MatchString(seg) {
				break
			}
			litTaken[afterPlaceKey{container: mapID(m), key: seg}] = true
			m, _ = m[seg].(map[string]interface{})
		}
	}
	for _, em := range entryMaps {
		as := em.el.as
		// schemaChild caches whether a name is a data node under the
		// list (a field of its entry, not a next key).
		childOf := map[string]bool{}
		schemaChild := func(name string) bool {
			c, ok := childOf[name]
			if !ok {
				kind, _, _ := r.yangValidator.ChildOf(as.yang, name)
				c = kind != ""
				childOf[name] = c
			}
			return c
		}
		// childIn caches whether a name is a data node under a node of
		// the list (childReading).
		childNodes := map[[2]string]bool{}
		childIn := func(path, name string) bool {
			c, ok := childNodes[[2]string{path, name}]
			if !ok {
				kind, _, _ := r.yangValidator.ChildOf(path, name)
				c = kind != ""
				childNodes[[2]string{path, name}] = c
			}
			return c
		}
		// walk walks a level of the map at depth; only, when set, is the
		// keys of at.m that are the level's (the next-key children of a
		// record saved at the level above, #785).
		var walk func(at govAt, depth int, lit []bool, only map[string]bool)
		walk = func(at govAt, depth int, lit []bool, only map[string]bool) {
			keys := make([]string, 0, len(at.m))
			for k := range at.m {
				if only != nil && !only[k] {
					continue
				}
				if k == "_" && w.skeleton[mapID(at.m)]["_"] {
					continue // the '_' a path merged: no entry
				}
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				v := at.m[k]
				// The key is judged by a bound group's records' check when
				// a bound path names it literally (#740's PathLits), or a
				// bound group's record captured it (its path values).
				judged := litTaken[afterPlaceKey{container: mapID(at.m), key: k}]
				if x, ok := v.(map[string]interface{}); ok && !judged {
					if de := r.yangDynEntry.at(x); de != nil && de.rec != nil && de.rec.group != nil {
						judged = w.byGroup[de.rec.group] != nil
					}
				}
				lk := append(slices.Clip(lit), judged)
				switch v.(type) {
				case map[string]interface{}, []interface{}, nil:
				default:
					// A scalar at a key of the map, where an entry is: not
					// a record (#742), as at a dynamic key's place (#803).
					// One a bound path's walk reached is judged there; at a
					// level below the first, the level is a record its
					// parent holds (partialRecord).
					pk := afterPlaceKey{container: mapID(at.m), key: k}
					if gp := byKey[pk]; depth > 0 || noted[pk] || shaped[pk] || (gp != nil && len(gp.groups) > 0) {
						continue
					}
					if sk := (afterPlaceKey{container: mapID(at.m), key: k, path: as.yang}); !entrySeen[sk] {
						entrySeen[sk] = true
						r.addGovFinding(r.govKey(w, as), r.notRecordErr(as, joinWhere(at.where, k), input, v, w.last(at.m, k)), true)
					}
					continue
				}
				if depth < em.el.n-1 {
					rec := w.partialRecord(v, schemaChild)
					if x, ok := v.(map[string]interface{}); ok && rec == nil && em.el.unplanned && depth == em.el.given-1 {
						// No record there, but the bound path goes on
						// into a node of the list: the path keys the entry
						// with fewer segments all the same (#803).
						for sk := range w.skeleton[mapID(x)] {
							if !schemaChild(sk) {
								continue
							}
							if pk := (afterPlaceKey{container: mapID(at.m), key: k, path: as.yang}); !entrySeen[pk] {
								entrySeen[pk] = true
								gp := &govPlace{container: at.m, key: k, where: joinWhere(at.where, k), root: root, input: input, keys: append(slices.Clip(at.keys), k), dicts: at.dicts, partial: depth + 1}
								r.addGovFinding(r.govKey(w, as), r.partialKeyErr(w, as, gp, x), true)
							}
							break
						}
					}
					if rec == nil {
						if x, ok := v.(map[string]interface{}); ok {
							walk(govAt{m: x, where: joinWhere(at.where, k), path: joinWhere(at.path, k), keys: append(slices.Clip(at.keys), k), dicts: append(slices.Clip(at.dicts), x)}, depth+1, lk, nil)
						}
						continue
					}
					// A record where the next key's map should be: a path
					// keyed the entry with fewer segments than the list
					// has keys (#785). That is reported, and the record is
					// checked as the entry with the keys its path gave. A
					// dict in it named as a node of the list is its field;
					// any other is the next key's entry, as the map reads
					// it (#772), and is walked as one.
					var holders []map[string]interface{}
					switch x := v.(type) {
					case map[string]interface{}:
						holders = []map[string]interface{}{x}
					case []interface{}:
						for _, item := range x {
							holders = append(holders, item.(map[string]interface{}))
						}
					}
					var next map[string]bool
					for hi, h := range holders {
						where := joinWhere(at.where, k)
						if _, isList := v.([]interface{}); isList {
							where = fmt.Sprintf("%s[%d]", where, hi)
						}
						var only map[string]bool
						fields := make([]string, 0, len(h))
						for f := range h {
							fields = append(fields, f)
						}
						sort.Strings(fields)
						for _, f := range fields {
							reading := readEntry
							if schemaChild(f) {
								reading = r.childReading(as.yang, f, h[f], childIn)
							} else if !isRecords(h[f]) {
								reading = readField
							}
							if reading == readField {
								continue
							}
							if next == nil {
								next = map[string]bool{}
							}
							next[f] = true
							if reading == readAmbiguous {
								// Neither reading is sure: one finding at the
								// group that saved it, not a guess (#794).
								if sk := (afterPlaceKey{container: mapID(h), key: f, path: as.yang}); !entrySeen[sk] {
									entrySeen[sk] = true
									order = append(order, &govPlace{container: h, key: f, where: joinWhere(where, f), root: root, input: input, groups: []*govGroup{as}, inOrder: true, ambiguous: true, partial: depth + 1})
								}
								continue
							}
							if only == nil {
								only = map[string]bool{}
							}
							only[f] = true
						}
						if only != nil {
							walk(govAt{m: h, where: where, path: joinWhere(at.path, k), keys: append(slices.Clip(at.keys), k), dicts: append(slices.Clip(at.dicts), h)}, depth+1, lk, only)
						}
					}
					pk := afterPlaceKey{container: mapID(at.m), key: k}
					if noted[pk] {
						continue
					}
					if gp := byKey[pk]; gp != nil && len(gp.groups) > 0 {
						continue
					}
					if sk := (afterPlaceKey{container: mapID(at.m), key: k, path: as.yang}); entrySeen[sk] {
						continue
					} else {
						entrySeen[sk] = true
					}
					order = append(order, &govPlace{container: at.m, key: k, where: joinWhere(at.where, k), root: root, input: input, keys: append(slices.Clip(at.keys), k), dicts: at.dicts, groups: []*govGroup{as}, inOrder: true, entryLit: lk, partial: depth + 1, partialRec: rec, nextKeys: next})
					continue
				}
				switch v.(type) {
				case map[string]interface{}, []interface{}:
				default:
					continue // not an entry (shapes are judged elsewhere)
				}
				pk := afterPlaceKey{container: mapID(at.m), key: k}
				if noted[pk] {
					continue
				}
				if gp := byKey[pk]; gp != nil && len(gp.groups) > 0 {
					continue
				}
				if sk := (afterPlaceKey{container: mapID(at.m), key: k, path: as.yang}); entrySeen[sk] {
					continue
				} else {
					entrySeen[sk] = true
				}
				order = append(order, &govPlace{container: at.m, key: k, where: joinWhere(at.where, k), root: root, input: input, keys: append(slices.Clip(at.keys), k), dicts: at.dicts, groups: []*govGroup{as}, inOrder: true, entryLit: lk})
			}
		}
		walk(em.at, 0, nil, nil)
	}
	return order
}

// The readings of a dict field of a record a path keyed with fewer
// segments than its list has keys (childReading).
const (
	readField     = iota // a field of the record: the node it names
	readEntry            // the next key's entry, keyed by the field's name
	readAmbiguous        // either: it holds fields of both
)

// childReading is how the value c at the key f of a record saved at a
// level of the map of list above its last is read, f naming a data node
// of the list (#794). The key is a value of the next key leaf as much as
// it is a node's name: c is read as that node only when its fields
// belong to it (all of them: a container's, or a list entry's, when c
// holds a scalar; a list's map of entries otherwise). When none do, or
// the node is a leaf (which holds no dict), c is the next key's entry, as
// a key the list has no node of is; when some do and some don't, which
// it is isn't known. in reports whether a name is a data node under a
// node's path. A value that isn't a non-empty dict is the node's.
func (r *Runtime) childReading(list, f string, c interface{}, in func(path, name string) bool) int {
	if l, ok := c.([]interface{}); ok {
		// A list of records where a container or a leaf is named: they
		// hold no list of records, so it is the next key's entry, a
		// list at it (#752's '*', "two.2.cfg*", #803). A nested list's
		// own entries, or a leaf-list's values, are the node's.
		switch kind, _, _ := r.yangValidator.ChildOf(list, f); kind {
		case "container", "leaf", "leaf-list":
			if slices.ContainsFunc(l, func(x interface{}) bool { _, ok := x.(map[string]interface{}); return ok }) {
				return readEntry
			}
		}
		return readField
	}
	m, ok := c.(map[string]interface{})
	if !ok || len(m) == 0 {
		return readField
	}
	kind, _, path := r.yangValidator.ChildOf(list, f)
	switch kind {
	case "leaf", "leaf-list":
		return readEntry
	case "list":
		if !holdsScalar(m) {
			return readField // the list's map of entries
		}
	case "container":
	default:
		return readField
	}
	mine, other := 0, 0
	for k := range m {
		if k == "_" {
			continue
		}
		if in(path, k) {
			mine++
		} else {
			other++
		}
	}
	switch {
	case mine == 0 && other > 0:
		return readEntry
	case mine > 0 && other > 0:
		return readAmbiguous
	}
	return readField
}

// withoutKeys is entries, each without the keys of drop it holds, in a
// copy noted as standing for it (noteCanon).
func (r *Runtime) withoutKeys(entries []map[string]interface{}, drop map[string]bool) []map[string]interface{} {
	out := make([]map[string]interface{}, len(entries))
	var copies, of []map[string]interface{}
	for i, e := range entries {
		out[i] = e
		has := false
		for k := range drop {
			if _, ok := e[k]; ok {
				has = true
				break
			}
		}
		if !has {
			continue
		}
		c := make(map[string]interface{}, len(e))
		for k, v := range e {
			if !drop[k] {
				c[k] = v
			}
		}
		out[i] = c
		copies, of = append(copies, c), append(of, e)
	}
	r.noteCanon(copies, of)
	return out
}

// isRecords reports whether v is a dict, or a list holding one (#752's
// '*' list at a key, #803).
func isRecords(v interface{}) bool {
	switch x := v.(type) {
	case map[string]interface{}:
		return true
	case []interface{}:
		return slices.ContainsFunc(x, func(it interface{}) bool { _, ok := it.(map[string]interface{}); return ok })
	}
	return false
}

// holdsScalar reports whether the dict m holds a scalar: a record, not a
// level of a list's map, whose keys are its entries (or #752's lists of
// them).
func holdsScalar(m map[string]interface{}) bool {
	for _, v := range m {
		switch v.(type) {
		case map[string]interface{}, []interface{}, nil:
		default:
			return true
		}
	}
	return false
}

// partialRecord is, for v, the value at a key of a level of a list's
// map above its last (a map of the next key's entries), a record saved
// there instead: a dict holding a scalar, or a list of dicts (#752's
// '*', or a record merged into a list beside a level of the map a bound
// path goes through, #794), one of them holding a scalar: an item a bound
// path goes through to a node of the list (field: a bound child "cfg" of
// the entry) is a record, any other a level. It returns that record (the
// first such item), or nil.
func (w *yangWrites) partialRecord(v interface{}, field func(string) bool) map[string]interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		if holdsScalar(x) {
			return x
		}
	case []interface{}:
		var first map[string]interface{}
		for _, item := range x {
			m, ok := item.(map[string]interface{})
			if !ok {
				return nil
			}
			level := false
			for k := range w.skeleton[mapID(m)] {
				level = level || !field(k)
			}
			if level {
				// A level a bound path goes through (top.two.2.x), a
				// record merged beside it (#794): the record is still one.
				continue
			}
			if first == nil && holdsScalar(m) {
				first = m
			}
		}
		return first
	}
	return nil
}

// partialKeyPath reports the record rec at gp, a level of the map of the
// list as judges, keyed by fewer path segments than the list has keys
// (gp.partial): the path that saved it gives an incomplete key path
// (#785). It is about the path, not a captured value: no line.
func (r *Runtime) partialKeyPath(w *yangWrites, as *govGroup, gp *govPlace, rec map[string]interface{}, acc *govResults) {
	// Gathered with the places' findings (one merge per key): a merge
	// per record would cost the findings so far each time.
	acc.add(r.govKey(w, as), &yang.ValidationResult{Valid: false, Errors: []*yang.ValidationError{r.partialKeyErr(w, as, gp, rec)}, Warnings: []*yang.ValidationError{}})
}

// partialKeyErr is partialKeyPath's finding; rec is the record there, or
// the dict the path made there when it saved none (#803).
func (r *Runtime) partialKeyErr(w *yangWrites, as *govGroup, gp *govPlace, rec map[string]interface{}) *yang.ValidationError {
	// The entry's label: every key its path gave ("1.x", #803).
	label := gp.key
	if n := len(gp.keys); gp.partial > 1 && n >= gp.partial {
		label = strings.Join(gp.keys[n-gp.partial:], ".")
	}
	msg := fmt.Sprintf("Field '%s' entry '%s' is keyed by %d of the list's %d keys (%s): a path keys an entry of '%s' with one segment per key, in the order of its key statement",
		as.name, label, gp.partial, len(as.entryKeys), strings.Join(as.entryKeys, " "), as.name)
	note := r.recordNote(w, gp, rec, gp.input)
	if w.stored.at(rec) == nil {
		// Merged ('**'): the group that wrote its first scalar.
		fields := make([]string, 0, len(rec))
		for f, x := range rec {
			switch x.(type) {
			case map[string]interface{}, []interface{}, nil:
			default:
				fields = append(fields, f)
			}
		}
		sort.Strings(fields)
		for _, f := range fields {
			if wr := w.last(rec, f); wr != nil && wr.group != nil {
				note += ", saved by " + govGroupName(wr.group)
				break
			}
		}
	}
	if !strings.Contains(note, ", saved by ") {
		// Nothing saved there: the bound path made it (#803).
		note += ", made by the path of " + govGroupName(as.cg)
	}
	return &yang.ValidationError{GroupName: as.cg.Name, Path: as.yang, Field: as.name, Message: msg + note}
}

// entryLists is gg's govEntryLists: the lists above its node whose entry
// its path keys (yang.Validator.AboveKeySegs, dynamic or literal keys),
// and the list it binds when one of its own keys is a literal (a dynamic
// own key's map is walked whole already, #748). A list counts only where
// the path keys its entry with one segment per key leaf, in a row, right
// after the list's name.
func (r *Runtime) entryLists(gg *govGroup) []*govEntryList {
	bySegs := map[string][]int{}
	for _, a := range r.yangValidator.AboveKeySegs(gg.yang, gg.raw) {
		bySegs[a.List] = append(bySegs[a.List], a.Seg)
	}
	if gg.kind == "list" && slices.Contains(gg.ownKeys, false) {
		n, k := len(gg.segs), len(gg.ownKeys)
		for j := range gg.ownKeys {
			bySegs[gg.yang] = append(bySegs[gg.yang], n-k+j)
		}
	} else if n := len(gg.raw); n > 0 && !strings.Contains(gg.raw[n-1], "{{") {
		// A literal key followed by one '*' ("ent.e1*", #752): the map
		// there is the list's entries too.
		if _, ok := r.yangValidator.OwnStarKey(gg.yang, gg.raw); ok {
			bySegs[gg.yang] = append(bySegs[gg.yang], n-1)
		}
	}
	lists := make([]string, 0, len(bySegs))
	for l := range bySegs {
		lists = append(lists, l)
	}
	sort.Strings(lists)
	var out []*govEntryList
	for _, list := range lists {
		segs := bySegs[list]
		slices.Sort(segs)
		segs = slices.Compact(segs)
		keys := r.yangValidator.ListKeys(list)
		if len(keys) == 0 || len(segs) != len(keys) {
			continue
		}
		start, end := segs[0], segs[0]+len(segs)
		name := list[strings.LastIndexAny(list, "/:")+1:]
		if start < 1 || end > len(gg.segs) || gg.segs[start-1] != name {
			continue
		}
		ok := true
		for j, s := range segs {
			ok = ok && s == start+j && gg.segs[s] != "_"
		}
		node := r.yangValidator.SchemaNodeID(list)
		if !ok || node == 0 {
			continue
		}
		as := &govGroup{cg: gg.cg, yang: list, label: gg.label, nesting: gg.nesting, segs: gg.segs[:end:end], raw: gg.raw[:end:end], node: node, kind: "list", name: name, entryKeys: keys}
		out = append(out, &govEntryList{start: start, n: len(keys), as: as, given: len(keys)})
	}
	// A list above the bound node whose key segment, right after its
	// name, the schema places from the bound node up (gg.aligned), that
	// PathPlan doesn't: the path gives a list with several keys one
	// segment (top.two.2.cfg bound to top/two/cfg), or a segment above
	// the list doesn't match the schema (top.{{ d }}.ent.e1.cfg bound to
	// top/ent/cfg). The bound node is in an entry of that list all the
	// same, so the map is the list's entries; with one segment for
	// several keys, its levels hold the record saved there
	// (partialRecord, #794). Only where the path names the bound node
	// itself: a dynamic last segment's keys may be any node's (#749).
	nseg := len(gg.segs)
	named := nseg > 0 && gg.segs[nseg-1] == gg.name
	if gg.kind == "list" && nseg >= 2 && gg.segs[nseg-2] == gg.name {
		named = true
	}
	for i := 1; named && i < nseg; i++ {
		a := gg.aligned[i]
		if a == nil || a.Container || gg.aligned[i-1] != a || a.ID == gg.node || slices.Contains(lists, a.Path) || gg.segs[i] == "_" {
			continue
		}
		if i >= 2 && gg.aligned[i-2] == a {
			continue // a key segment after the first (partialKeySegs)
		}
		keys := r.yangValidator.ListKeys(a.Path)
		if len(keys) == 0 {
			continue
		}
		// The segments the path gives the entry: one, or, for a list
		// with several keys, up to one fewer than it has (#803).
		given := 1
		for i+given < nseg && gg.aligned[i+given] == a && given < len(keys)-1 {
			given++
		}
		end := i + given
		as := &govGroup{cg: gg.cg, yang: a.Path, label: gg.label, nesting: gg.nesting, segs: gg.segs[:end:end], raw: gg.raw[:end:end], node: a.ID, kind: "list", name: a.Name, entryKeys: keys}
		out = append(out, &govEntryList{start: i, n: len(keys), as: as, given: given, unplanned: true})
	}
	return out
}

// dictNode is the schema node the dicts a dynamic last segment of gg's
// path (gg bound to a container) takes its keys of are: the node the
// segment before it stands for, '_' segments (which merge) left out; a
// list's when that segment is the list's (its name or an entry's key
// segment: the dicts are its entries). nil when not known.
func dictNode(gg *govGroup, i int) *yang.Ancestor {
	for j := i - 1; j >= 0; j-- {
		if gg.segs[j] == "_" {
			continue
		}
		return gg.aligned[j]
	}
	return nil
}

// savedAt reports whether gg saved v, the value at a key whose noted
// places are noted's groups': a noted place of its there, or a record it
// stored there.
func (w *yangWrites) savedAt(gg *govGroup, noted []*compiler.CompiledGroup, v interface{}) bool {
	if slices.Contains(noted, gg.cg) {
		return true
	}
	by := func(d interface{}) bool {
		x, ok := d.(map[string]interface{})
		if !ok {
			return false
		}
		wr := w.stored.at(x)
		return wr != nil && wr.group == gg.cg
	}
	switch v := v.(type) {
	case map[string]interface{}:
		return by(v)
	case []interface{}:
		return slices.ContainsFunc(v, by)
	}
	return false
}

// dynamicClaim judges a key a dynamic segment of gg's path took, at path:
// skip when a group bound to another node saves at that path (its place,
// its own checks); else the other groups whose static paths name it or go
// through it, as candidates for its node (judgePlace).
func (r *Runtime) dynamicClaim(w *yangWrites, gg *govGroup, path string) (bool, []govCand) {
	var cands []govCand
	for _, c := range w.claims[path] {
		if c.cg == gg.cg || (c.yang == gg.yang && c.full) {
			continue
		}
		bound := w.byGroup[c.cg] != nil // a yang= that names a node
		if bound && c.full {
			return true, nil
		}
		d := govCand{cg: c.cg, full: c.full, next: c.next}
		switch {
		case !bound && c.full && c.litNode == 0 && (ownKeyPlace(gg, path) || otherTextPlace(gg, path)):
			// An unbound path ending in a literal key where gg's last
			// segment keys the list gg binds: that list's entry, as
			// #740 reads the literal (#748 review).
			d.desc, d.node, d.bound = fmt.Sprintf("'%s' (the entry the last segment of the path of %s keys)", gg.yang, govGroupName(c.cg)), gg.node, true
		case !bound && !c.full && c.node == 0 && opaqueOwn(gg, path):
			// A path through gg's own formatted key, the text of its
			// segment (top.ent.{{ name | upper }}.cfg beside a bound
			// top.ent.{{ name | upper }}): the entry gg keys, as an
			// unbound path ending there is (ownKeyPlace, #812).
			d.desc, d.node, d.bound = fmt.Sprintf("'%s' (the entry the path of %s goes through)", gg.yang, govGroupName(c.cg)), gg.node, true
		case c.litNode != 0:
			// A literal key under a bound group (the entry #740 reads it
			// as), or a '_' child merging into its bound parent's place:
			// that names the node.
			d.desc, d.node, d.bound = fmt.Sprintf("'%s' (where the path of %s ends, under its bound parent)", c.litPath, govGroupName(c.cg)), c.litNode, true
		case !bound && !c.full && c.node != 0:
			d.desc, d.node, d.bound = fmt.Sprintf("'%s' (where the path of %s goes through, under its bound parent)", c.nodePath, govGroupName(c.cg)), c.node, true
		case !bound && c.full && c.yang != "":
			d.desc = "the path of " + govGroupName(c.cg) + ", whose yang= names no node"
		case !bound && c.full:
			d.desc = "the path of " + govGroupName(c.cg)
		case !bound:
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

// ownKeyPlace reports whether path, a place gg's walk reached, is the
// entry gg's key segments, one of them a variable, make in the map of
// the list gg binds (one segment per key, #744): its keys above them are
// gg's own segments, literally, each key at a variable's segment is a
// literal key segment (yang.LitKeySeg), and each at a literal one is that
// literal.
//
// A group whose path places no key of the list (a single segment at a
// list with several keys, which fills none, #743) keeps #748's rule:
// its last segment, a variable, after the list's name.
// siblingMap checks at.m, the map of the list gg binds (its last segment
// a dynamic key) in an entry of a list above beside the one gg's path
// names (sibAt), as checkOwnDyn checks the map gg saved in: the findings
// about the map as a whole (an entry that is a list, repeated keys, the
// count) are kept; an entry's values are its place's (#803). It passes no
// BoundRecord, so mergedMulti checks no record here: a record's key value
// is one of an entry's values, its place's check's, and checking it here
// too would report it twice or in another shape's output (#873 review).
func (r *Runtime) siblingMap(w *yangWrites, gg *govGroup, at govAt, input string) {
	if len(at.dicts) < 2 || len(at.keys) < 1 {
		return
	}
	container, key := at.dicts[len(at.dicts)-2], at.keys[len(at.keys)-1]
	if m, ok := container[key].(map[string]interface{}); !ok || mapID(m) != mapID(at.m) {
		return
	}
	res := r.yangValidator.ValidateDynamicEntries(at.m, container, gg.yang, gg.cg.Name, key, "", yang.RecordOptions{DynamicKeys: r.dynKeys, DynamicKeyList: r.dynKeyList, LocateIn: r.locateIn, Nesting: gg.nesting, StarKey: r.starRepeats(gg.cg), Shared: r.sharedNode(gg.cg)})
	drop := func(e *yang.ValidationError) bool {
		return !e.IsCount() && e.UniqueLeaves() == nil && len(e.EntryKeys()) == 0
	}
	res.Errors = slices.DeleteFunc(res.Errors, drop)
	res.Warnings = slices.DeleteFunc(res.Warnings, drop)
	if len(res.Errors)+len(res.Warnings) == 0 {
		return
	}
	res.Valid = len(res.Errors) == 0
	for _, list := range [][]*yang.ValidationError{res.Errors, res.Warnings} {
		for _, e := range list {
			if e.IsCount() {
				e.Message = countInput(e.Message, input)
			}
		}
	}
	k := r.govKey(w, gg)
	r.validationResults[k] = yang.MergeResults(r.validationResults[k], res)
}

// samePrefix reports whether keys[:n] are gg's segments there, a key of
// a sibling entry of a list above its node at a sibAt segment counting
// as the segment (#803).
func (gg *govGroup) samePrefix(keys []string, n int) bool {
	for i := 0; i < n; i++ {
		if keys[i] == gg.segs[i] {
			continue
		}
		if _, ok := yang.LitKeySeg(keys[i]); !gg.sibAt[i] || !ok {
			return false
		}
	}
	return true
}

// opaqueOwn reports whether path, a place gg's walk reached, is gg's own
// place keyed by its formatted segments' text (ownKeyPlace), at least one
// of its own keys being one (#812).
func opaqueOwn(gg *govGroup, path string) bool {
	keys := strings.Split(path, ".")
	if len(keys) != len(gg.segs) || !ownKeyPlace(gg, path) {
		return false
	}
	for i, k := range keys {
		if opaqueSeg(gg.segs[i]) && k == gg.segs[i] {
			return true
		}
	}
	return false
}

func ownKeyPlace(gg *govGroup, path string) bool {
	return ownKeyPlaceText(gg, path, false)
}

// otherTextPlace reports whether path, the static path of an unbound
// group that saved there, is the entry gg's key segments make, as
// ownKeyPlace reads it, with at least one of its keys at a variable of
// gg's own another formatted segment's text (top.ent.{{ q | upper }}
// beside a bound top.ent.{{ name | upper }} or top.ent.{{ name }}): that
// group's segment made the key, its text, so it is an entry of the list
// with a key never read as a value (#873).
func otherTextPlace(gg *govGroup, path string) bool {
	return ownKeyPlaceText(gg, path, true)
}

// ownKeyPlaceText is ownKeyPlace; with other, a key at a variable of
// gg's own may be any formatted segment's text, and one must be.
func ownKeyPlaceText(gg *govGroup, path string, other bool) bool {
	n, k := len(gg.segs), len(gg.ownKeys)
	if other && k == 0 {
		return false
	}
	if k == 0 {
		if gg.kind != "list" || gg.lastVar == "" || n < 2 || gg.segs[n-2] != gg.name {
			return false
		}
		keys := strings.Split(path, ".")
		if len(keys) != n || !gg.samePrefix(keys, n-1) {
			return false
		}
		_, ok := yang.LitKeySeg(keys[n-1])
		return ok
	}
	if gg.kind != "list" || k == 0 || n < k+1 || gg.segs[n-k-1] != gg.name || !slices.Contains(gg.ownKeys, true) {
		return false
	}
	keys := strings.Split(path, ".")
	if len(keys) != n || !gg.samePrefix(keys, n-k) {
		// A key above it another segment took (a dynamic one's to
		// another node, #750 round 2): not gg's list.
		return false
	}
	texts := false
	for j, dyn := range gg.ownKeys {
		i := n - k + j
		if !dyn {
			if keys[i] != gg.segs[i] {
				return false
			}
			continue
		}
		if other && opaqueSeg(keys[i]) && keys[i] != gg.segs[i] {
			texts = true
			continue
		}
		if _, ok := yang.LitKeySeg(keys[i]); !ok && !(opaqueSeg(gg.segs[i]) && keys[i] == gg.segs[i]) {
			// A formatted segment's own text is its key too: an
			// unbound path with the same text saves at the same key
			// (#812).
			return false
		}
	}
	return !other || texts
}

// judgePlace judges a governed place, once the noted places' checks have
// run (the invariant above): each value no check is proven to have run
// on is checked as its one candidate node (the checks it returns, and a
// scalar's finding), or reported in one warning naming the candidates.
func (r *Runtime) judgePlace(w *yangWrites, gp *govPlace, acc *govResults) []*afterPlace {
	if gp.sib != nil && gp.key == "" {
		return r.judgeSiblings(w, gp)
	}
	val, ok := gp.container[gp.key]
	if !ok {
		return nil
	}
	if gp.ambiguous {
		r.ambiguousEntry(w, gp, val, acc)
		return nil
	}
	for _, gg := range gp.groups {
		r.aboveKeys(w, gg, gp)
	}
	if gp.partialRec != nil {
		r.partialKeyPath(w, gp.groups[0], gp, gp.partialRec, acc)
	}
	// The candidates: the bound groups' nodes, the nodes the bound paths
	// through it name there (0: one not aligned, not known), the
	// schema's child of the key's name under the parent container (for a
	// dynamic key), and, for an unbound group's static path that names
	// it, no node (0).
	nodes := map[uintptr]bool{}
	for _, gg := range gp.groups {
		nodes[gg.node] = true
	}
	var cands []string
	for _, gg := range gp.groups {
		cands = append(cands, fmt.Sprintf("'%s' (the node of %s)", gg.yang, govGroupName(gg.cg)))
	}
	for _, c := range gp.claimed {
		if c.bound && nodes[c.node] && c.node != 0 {
			continue
		}
		nodes[c.node] = true
		if !slices.Contains(cands, c.desc) {
			cands = append(cands, c.desc)
		}
	}
	var leaf string // the parent's leaf (or leaf-list) the key names
	if gp.parent != nil {
		kind, id, path := r.yangValidator.ChildOf(gp.parent.Path, gp.key)
		switch kind {
		case "leaf", "leaf-list":
			leaf = path
		case "container", "list":
			if !nodes[id] {
				nodes[id] = true
				cands = append(cands, fmt.Sprintf("'%s' (the schema's node '%s' under '%s')", path, gp.key, gp.parent.Name))
			}
		}
	}
	single := len(nodes) == 1 && !nodes[0]
	gg0 := gp.groups[0]
	leafParent := ""
	if leaf != "" {
		leafParent = gp.parent.Path
	} else if gg0.lastVar == "" && !gg0.dynLast() && (gg0.kind == "container" || gg0.kind == "list") {
		// The bound node's own leaf-list (or leaf) the place's key, the
		// path's last (static) segment, names: an itemize there writes
		// its values. (A dynamic last segment's keys are entries' keys.)
		if kind, _, path := r.yangValidator.ChildOf(gg0.yang, gp.key); kind == "leaf" || kind == "leaf-list" {
			leaf, leafParent = path, gg0.yang
		}
	}
	undefined := false // a dynamic key the parent container doesn't define
	if gp.parent != nil && leaf == "" {
		if kind, _, _ := r.yangValidator.ChildOf(gp.parent.Path, gp.key); kind == "" {
			undefined = true
		}
	}

	// The values: the dicts (the value, a list's dict entries, and the
	// dicts under the skeleton's '_' keys of those, which merge into
	// their level) and the scalars.
	var dicts []map[string]interface{}
	type scalar struct {
		where string
		v     interface{}
		by    *yangWrite
	}
	var scalars []scalar
	isList := false
	switch x := val.(type) {
	case map[string]interface{}:
		dicts = append(dicts, x)
	case []interface{}:
		isList = true
		var writers []*yangWrite
		for i, item := range x {
			if m, ok := item.(map[string]interface{}); ok {
				dicts = append(dicts, m)
				continue
			}
			if writers == nil {
				writers = w.itemWriters(gp.container, gp.key, x)
			}
			// A bound itemize's value at a leaf (leaf-list) the place's
			// key names had its check on the record it came from. At the
			// node itself the output holds the value, not that record:
			// it is judged (#958).
			if wr := writers[i]; !w.boundItem(wr) || leaf == "" {
				scalars = append(scalars, scalar{fmt.Sprintf("%s[%d]", gp.where, i), item, wr})
			}
		}
	default:
		// No check of the place's node proves a scalar: it is judged.
		scalars = append(scalars, scalar{gp.where, x, w.last(gp.container, gp.key)})
	}
	// itemAt is, when items of the list at the place were left out, the
	// index in it of each record kept (#794).
	var itemAt map[uintptr]int
	if gp.partialRec != nil && isList {
		// An item that holds nothing but the next key's entries is a
		// level of the map a bound path went through, not a record
		// (#794): its entries are judged as such.
		idx := make(map[uintptr]int, len(dicts))
		for i, m := range dicts {
			idx[mapID(m)] = i
		}
		n := len(dicts)
		dicts = slices.DeleteFunc(dicts, func(m map[string]interface{}) bool {
			for k := range m {
				if !gp.nextKeys[k] {
					return false
				}
			}
			return len(m) > 0
		})
		if len(dicts) < n {
			itemAt = idx
		}
	}
	under := len(dicts) // the dicts from here on are under a '_' key
	for i := 0; i < len(dicts); i++ {
		if w.skeleton[mapID(dicts[i])]["_"] {
			switch x := dicts[i]["_"].(type) {
			case map[string]interface{}:
				dicts = append(dicts, x)
			case []interface{}:
				for _, item := range x {
					if m, ok := item.(map[string]interface{}); ok {
						dicts = append(dicts, m)
					}
				}
			}
		}
	}
	// A dict under a '_' key that holds nothing but '_' keys is what the
	// '_' segments of a path left there ({"_":{}}), no record: it is no
	// instance of the node, whose lists it would count as empty (#776
	// review).
	dicts = slices.Concat(dicts[:under], slices.DeleteFunc(slices.Clone(dicts[under:]), func(m map[string]interface{}) bool {
		for k := range m {
			if k != "_" {
				return false
			}
		}
		return true
	}))

	// Each dict: one a check after the save saw is covered whole; one a
	// bound group stored as its record has that group's node; the rest
	// have the place's candidates.
	assigned := map[*govGroup][]map[string]interface{}{}
	var uncertain []map[string]interface{}
	for _, d := range dicts {
		if wr := w.stored.at(d); wr != nil && wr.group != nil && (single || isList) {
			if g := w.byGroup[wr.group]; g != nil {
				// A bound group's record: its node (an entry of the
				// list there, or at a place with that one candidate; a
				// dict that is the place itself, where the candidates
				// differ, is not told by who stored it).
				if !w.afterSawAs(d, g.node) {
					assigned[g] = append(assigned[g], d)
				}
				continue
			}
		}
		switch {
		case single:
			if !w.afterSawAs(d, gg0.node) {
				assigned[gg0] = append(assigned[gg0], d)
			}
		case w.uncheckedIn(d, nodes):
			// The candidates differ: a value is proven only when a
			// check judged it as each of them (an unknown one, as none):
			// one candidate's check doesn't tell which node it is.
			uncertain = append(uncertain, d)
		}
	}

	// Each scalar: a leaf's value, or not a record where the one node is
	// a container or a list, or uncertain.
	nScalars := 0
	for _, sc := range scalars {
		switch {
		case leaf != "":
			r.checkAsLeaf(w, gg0, gp, leafParent, leaf, sc.where, sc.v, sc.by, acc)
		case undefined:
			r.notDefined(w, gg0, gp, sc.v, sc.by, acc)
		case single && (gg0.kind == "container" || gg0.kind == "list"):
			r.notRecord(w, gg0, sc.where, gp.input, sc.v, sc.by, acc)
		case !single:
			nScalars++
		}
	}

	var out []*afterPlace
	_, isMap := val.(map[string]interface{})
	for _, gg := range append(append([]*govGroup(nil), gp.groups...), otherOwners(assigned, gp.groups)...) {
		es := assigned[gg]
		if len(es) == 0 {
			continue
		}
		var under map[uintptr]bool
		if gg.entryKeys != nil || gg.kind == "list" {
			// A bound path's place below the entry is that path's, judged
			// there (#773; for a list entry of the group's own, #812).
			under = w.skeletonUnder(es)
		}
		if itemAt != nil {
			gp.itemWhere = map[uintptr]string{}
			for _, e := range es {
				gp.itemWhere[mapID(e)] = fmt.Sprintf("%s[%d]", gp.where, itemAt[mapID(e)])
			}
		}
		if len(gp.nextKeys) > 0 {
			// The next key's entries in the record: judged as entries.
			es = r.withoutKeys(es, gp.nextKeys)
		}
		es = r.restoreKey(w, gg, gp, es, gp.input)
		var unkeyed []string
		if gg.entryKeys != nil && gp.partial > 0 {
			unkeyed = gg.entryKeys[gp.partial:]
		}
		if itemAt != nil {
			// Each record kept, at its own item of the list.
			for i, e := range es {
				where := fmt.Sprintf("%s[%d]", gp.where, itemAt[mapID(assigned[gg][i])])
				out = append(out, &afterPlace{unkeyed: unkeyed, entryUnder: under, container: gp.container, key: gp.key, root: mapID(gp.root), group: gg.cg, resKey: r.govKey(w, gg), path: gg.yang, nesting: gg.nesting, where: where, gov: true, input: gp.input, entries: []map[string]interface{}{e}, single: true, entry: gg.entryKeys != nil})
			}
			continue
		}
		out = append(out, &afterPlace{unkeyed: unkeyed, entryUnder: under, container: gp.container, key: gp.key, root: mapID(gp.root), group: gg.cg, resKey: r.govKey(w, gg), path: gg.yang, nesting: gg.nesting, where: gp.where, gov: true, input: gp.input, entries: es, single: isMap && len(es) == 1, entry: gg.entryKeys != nil})
	}
	if len(uncertain) > 0 || nScalars > 0 {
		stored := 0
		for _, e := range uncertain {
			if w.stored.at(e) != nil {
				stored++
			}
		}
		n := len(uncertain) + nScalars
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
		names := w.savers(uncertain)
		for _, sc := range scalars {
			if sc.by != nil && sc.by.group != nil && !slices.Contains(names, govGroupName(sc.by.group)) {
				names = append(names, govGroupName(sc.by.group))
			}
		}
		if len(names) > 0 {
			what += ", saved by " + strings.Join(names, " and ") + ","
			advice = fmt.Sprintf("bind the %s that saved %s, or give %s a path of its own", plural(len(names), "group", "groups"), plural(n, "it", "them"), plural(len(names), "it", "them"))
		}
		msg := fmt.Sprintf("'%s' in the output%s can't be checked: nothing tells which YANG node %s %s: %s; %s",
			gp.where, ofInput(gp.input), what, plural(n, "is", "are"), strings.Join(cands, " or "), advice)
		acc.add(r.govKey(w, gg0), &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{{GroupName: gg0.cg.Name, Path: gg0.yang, Message: msg}}})
	}
	return out
}

// ambiguousEntry reports the dict val at gp (gp.ambiguous): its key names
// a node of the list gp's group judges entries of, and is a value of the
// key after the ones its path gave; it holds fields of both. Which it is
// isn't known, and a guess could be a false finding, so it is one warning
// naming the group that saved it, at no line (#794).
func (r *Runtime) ambiguousEntry(w *yangWrites, gp *govPlace, val interface{}, acc *govResults) {
	as := gp.groups[0]
	m, _ := val.(map[string]interface{})
	_, _, path := r.yangValidator.ChildOf(as.yang, gp.key)
	var mine, other []string
	for k := range m {
		if k == "_" {
			continue
		}
		if kind, _, _ := r.yangValidator.ChildOf(path, k); kind != "" {
			mine = append(mine, k)
		} else {
			other = append(other, k)
		}
	}
	sort.Strings(mine)
	sort.Strings(other)
	what := "the value there"
	if names := w.savers([]map[string]interface{}{m}); len(names) > 0 {
		what += ", saved by " + strings.Join(names, " and ") + ","
	}
	msg := fmt.Sprintf("'%s' in the output%s can't be checked: nothing tells which YANG node %s is: '%s' (the node '%s' of the list '%s') or the entry of '%s' whose key '%s' is '%s'; it holds fields of both (%s of '%s'; %s not); save it under a path that gives each of the list's keys (%s) a segment of its own, or under one that only names the node",
		gp.where, ofInput(gp.input), what, path, gp.key, as.name, as.name, as.entryKeys[gp.partial], gp.key, strings.Join(mine, ", "), gp.key, strings.Join(other, ", "), strings.Join(as.entryKeys, " "))
	acc.add(r.govKey(w, as), &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{{GroupName: as.cg.Name, Path: as.yang, Field: gp.key, Message: msg}}})
}

// otherOwners are the groups of assigned that aren't in groups, in a
// stable order.
func otherOwners(assigned map[*govGroup][]map[string]interface{}, groups []*govGroup) []*govGroup {
	var out []*govGroup
	for g := range assigned {
		if !slices.Contains(groups, g) {
			out = append(out, g)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].yang+out[i].cg.Name < out[j].yang+out[j].cg.Name })
	return out
}

// afterSawAs reports whether a check after the save saw d as the schema
// node node.
func (w *yangWrites) afterSawAs(d map[string]interface{}, node uintptr) bool {
	return slices.Contains(w.afterSaw.at(d), node)
}

// fieldCheckedAs reports whether a check is proven to have run on the
// value of field of the dict h where it is, as one of the schema nodes
// nodes (a proof by a check that judged it as another node counts for
// nothing, #733 M1): a check after the save saw h as one (the output as
// it is), or a check of the records saw h as one with the field after
// the field's last write.
func (w *yangWrites) fieldCheckedAs(h map[string]interface{}, field string, nodes map[uintptr]bool) bool {
	for _, s := range w.afterSaw.at(h) {
		if nodes[s] {
			return true
		}
	}
	wr := w.last(h, field)
	for _, s := range w.seen.at(h) {
		if _, ok := s.m[field]; ok && nodes[s.schema] && (wr == nil || wr.seq < s.seq) {
			return true
		}
	}
	return false
}

// uncheckedIn reports whether the dict d, at a place whose candidate
// nodes differ (nodes; 0 for one not known), holds a value not proven as
// each of them: a field that isn't a key of the skeleton (a bound
// path's, judged at its place) for which some candidate's check didn't
// run on it (fieldCheckedAs). An unknown candidate proves nothing.
func (w *yangWrites) uncheckedIn(d map[string]interface{}, nodes map[uintptr]bool) bool {
	skel := w.skeleton[mapID(d)]
	for k := range d {
		if skel[k] {
			continue
		}
		for n := range nodes {
			if n == 0 || !w.fieldCheckedAs(d, k, map[uintptr]bool{n: true}) {
				return true
			}
		}
	}
	return false
}

// govCovered reports whether e, a finding of a governed place's check, is
// about a key of the skeleton: a bound path's, judged at its place. (A
// value a check saw as the node this one sees it as is dropped by
// newAfterSave and afterSeen.)
func (r *Runtime) govCovered(w *yangWrites, e *yang.ValidationError) bool {
	h := e.Holder()
	if h == nil || e.Field == "" {
		return false
	}
	node := r.canonOf(h)
	if _, ok := node[e.Field]; !ok {
		return false // a field the node lacks: about the node
	}
	return w.skeleton[mapID(node)][e.Field]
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
func (r *Runtime) govShape(w *yangWrites, gg *govGroup, anc *yang.Ancestor, where, input string, entries []govAt, total int) {
	ms := make([]map[string]interface{}, len(entries))
	for i, e := range entries {
		ms[i] = e.m
	}
	node := gg.yang[strings.LastIndex(gg.yang, "/")+1:]
	if i := strings.LastIndex(node, ":"); i >= 0 {
		node = node[i+1:]
	}
	checked := "each entry"
	if other := total - len(entries); other > 0 {
		checked = fmt.Sprintf("each entry that is a record (%d %s not)", other, plural(other, "is", "are"))
	}
	msg := fmt.Sprintf("'%s' in the output%s is a list of %d entries, where the YANG node '%s' is a container; the bound node '%s' is checked in %s%s",
		where, ofInput(input), total, anc.Name, node, checked, w.savedEntries(ms))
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

// trailingItemRe is a record check's index of the item a finding is in, at
// the end of its message.
var trailingItemRe = regexp.MustCompile(` in item [0-9]+$`)

// nestedWhere is, for holder, a dict below the one entry checked at the
// governed place p, through a nested list's map (an entry of it, or a
// dict in one, #812), its keys below
// the entry (".sub.s0"), and whether it is an item of a list there (a
// '*' record). ok is false for the entry itself, for a place of several
// entries, and for a dict not in it. The keys are worked out once per
// place.
func (r *Runtime) nestedWhere(p *afterPlace, holder map[string]interface{}) (string, int, bool) {
	if holder == nil || len(p.entries) != 1 {
		return "", -1, false
	}
	if p.nested == nil {
		p.nested = map[uintptr]nestedAt{}
		// node is the schema path of m's node ("" once unknown); via
		// whether the walk went through a list's map to get there.
		var walk func(m map[string]interface{}, at, node string, entry, via bool)
		walk = func(m map[string]interface{}, at, node string, entry, via bool) {
			for k, v := range m {
				cnode, centry, cvia := "", false, via
				switch {
				case node == "":
				case entry:
					// m is a list's map: k is an entry's key.
					cnode, cvia = node, true
				default:
					if kind, _, path := r.yangValidator.ChildOf(node, k); kind == "container" {
						cnode = path
					} else if kind == "list" {
						cnode, centry = path, true
					}
				}
				switch x := v.(type) {
				case map[string]interface{}:
					if _, seen := p.nested[mapID(x)]; !seen {
						p.nested[mapID(x)] = nestedAt{at + "." + k, false, cvia, -1}
						walk(x, at+"."+k, cnode, centry, cvia)
					}
				case []interface{}:
					for idx, it := range x {
						if d, ok := it.(map[string]interface{}); ok {
							if _, seen := p.nested[mapID(d)]; !seen {
								// A '*' list of records: each an entry.
								p.nested[mapID(d)] = nestedAt{at + "." + k, true, cvia || centry, idx}
								walk(d, at+"."+k, cnode, false, cvia || centry)
							}
						}
					}
				}
			}
		}
		walk(r.canonOf(p.entries[0]), "", p.path, false, false)
	}
	n, ok := p.nested[mapID(r.canonOf(holder))]
	if !ok || !n.via || mapID(r.canonOf(holder)) == mapID(r.canonOf(p.entries[0])) {
		return "", -1, false
	}
	return n.at, n.item, true
}

// nestedAt is a dict's place below a governed place's entry
// (nestedWhere).
type nestedAt struct {
	at   string
	list bool
	via  bool // below an entry of a nested list's map
	item int  // its index in the list, for a list's item (else -1)
}

// govNote is what a kept finding at a governed place p adds to its
// message: where it is, and who saved the value there when known.
func (r *Runtime) govNote(w *yangWrites, p *afterPlace, e *yang.ValidationError, items []map[string]interface{}) string {
	where := p.where
	if p.probe != nil {
		if w, ok := p.probe.keeps(r, e); ok && w != "" {
			where = w
		} else if ok {
			where = joinWhere(p.where, e.Field)
		}
	}
	if p.probe == nil {
		if sub, item, ok := r.nestedWhere(p, e.Holder()); ok {
			// A finding about a dict below the entry (an entry of a
			// nested list's map): at that dict's own place, as the walk
			// of a bound path into it gives it (#811, #812). An index
			// the record's check gave its entry in that map is the
			// place's key now.
			where += sub
			if item < 0 {
				e.Message = trailingItemRe.ReplaceAllString(e.Message, "")
			} else {
				// A record of a '*' list there: its own index in it.
				e.Message = trailingItemRe.ReplaceAllString(e.Message, fmt.Sprintf(" in item %d", item))
			}
		}
	}
	at := fmt.Sprintf("; at '%s' in the output%s", where, ofInput(p.input))
	if p.probe != nil && e.IsCount() && strings.Contains(e.Message, "in the output"+ofInput(p.input)) {
		at = fmt.Sprintf("; at '%s'", where) // the count names its input
	}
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
	var own []ownKeyAt
	var ownSeg []int // the segment of gg's path each of own's keys is at
	if gg.entryKeys != nil && gp.partial > 0 {
		own = entryKeysAt(gg.entryKeys[:gp.partial], gp.keys, gp.dicts)
	} else if gg.entryKeys != nil {
		own = entryKeysAt(gg.entryKeys, gp.keys, gp.dicts)
	} else {
		segs := r.ownKeySegs(gg.cg, gg.raw, gg.yang)
		if gg.opaque || (len(segs) > 0 && segs[len(segs)-1].seg != len(gg.segs)-1 && gg.starKey != "") {
			// A formatted segment among its own keys, or a variable last
			// key followed by one '*' after others (two.{{ a }}.{{ c }}*):
			// every own key, the formatted ones read as their variable
			// (their keys are left out below), the last as its star key
			// (#812).
			if p := gg.plainOwnKeySegs(r); len(p) > 0 {
				segs = p
			}
		}
		last := gg.raw[len(gg.raw)-1]
		if len(segs) == 0 && gg.starKey != "" && (!strings.Contains(last, "{{") || wholeVarSegRe.MatchString(last)) {
			// Its key followed by one '*' ("ent.{{ name }}*", #752):
			// the map's keys are the list's keys all the same, an
			// entry another group saved there included (#785). A key
			// with a formatter is the formatted value: not put back
			// nor compared with the key leaf (#803).
			segs = []ownKeySeg{{seg: len(gg.segs) - 1, field: gg.starKey}}
		}
		if len(segs) == 0 && gg.opaque {
			segs = gg.plainOwnKeySegs(r)
		}
		own = ownKeysAt(segs, len(gg.segs), gp.keys, gp.dicts)
		if own == nil && len(segs) > 0 && gg.litKeysAfter(segs[len(segs)-1].seg) && len(gp.keys) >= len(gg.segs) {
			// Its own keys end in literal key segments after the
			// variables' (top.two.{{ a }}.x, or {{ a | upper }}): the
			// entry ends at the path's end all the same, its keys at
			// the variables' segments those the place's path has there;
			// a formatted segment's text is left out below (#873). The
			// literal ones are its records' check's (PathLits).
			n := segs[len(segs)-1].seg + 1
			own = ownKeysAt(segs, n, gp.keys[:len(gp.keys)-(len(gg.segs)-n)], gp.dicts)
		}
		if own != nil {
			ownSeg = make([]int, len(segs))
			for j, sg := range segs {
				ownSeg[j] = sg.seg
			}
		}
	}
	if ownSeg == nil {
		// An entry list's keys are the path's last segments.
		ownSeg = make([]int, len(own))
		for j := range own {
			ownSeg[j] = len(gg.segs) - len(own) + j
		}
	}
	// A key a segment with a formatter made, written as it is: never put
	// back nor compared with the key leaf (#803); a sibling's key at that
	// segment is a key all the same (#812). Which it is is told by the
	// segment: a formatted one whose text the key is, not a key that
	// merely reads like one (a value another group captured, #812).
	var opaque []string
	madeBy := map[string]bool{}
	// litField is, per own key, whether a bound path names it as a
	// literal there (gp.entryLit, by own's index before the formatted
	// keys are dropped: an index after it would be another key's, #832).
	litField := map[string]bool{}
	for j, k := range own {
		if j < len(gp.entryLit) && gp.entryLit[j] {
			litField[k.field] = true
		}
	}
	for j, k := range own {
		if !opaqueSeg(k.key) {
			continue
		}
		if r.madeByFormatted(w, gg, entries, k, ownSeg[j]) {
			madeBy[k.field] = true
		}
	}
	own = slices.DeleteFunc(own, func(k ownKeyAt) bool {
		if madeBy[k.field] {
			opaque = append(opaque, k.field)
			return true
		}
		return false
	})
	for _, e := range entries {
		var lacks []string
		for _, f := range opaque {
			if _, has := e[f]; !has {
				lacks = append(lacks, f)
			}
		}
		if len(lacks) > 0 {
			w.opaqueAt.set(r.canonOf(e), lacks)
		}
	}
	// litAt reports whether the key k, for an entry place (#773), is
	// judged by a bound group's records' check (a literal a bound path
	// names there, #740's PathLits, or a key a bound record captured):
	// not judged again here. A key leaf an entry holds is compared once,
	// here or in aboveKeys (aboveSeen).
	litAt := func(k ownKeyAt) bool {
		return litField[k.field]
	}
	out := r.putBackKeys(entries, own, "", func(e map[string]interface{}, k ownKeyAt, held interface{}) {
		if gg.entryKeys != nil {
			ak := afterPlaceKey{container: mapID(e), key: k.field}
			if w.aboveSeen[ak] {
				return
			}
			if w.aboveSeen == nil {
				w.aboveSeen = map[afterPlaceKey]bool{}
			}
			w.aboveSeen[ak] = true
		}
		// The key on its own, as the leaf (the value the entry holds is
		// checked with it, as it holds it).
		if !litAt(k) {
			kr := r.yangValidator.PathKeyFindings(gg.yang, gg.cg.Name, k.field, k.key)
			for li, list := range [][]*yang.ValidationError{kr.Errors, kr.Warnings} {
				for _, ke := range list {
					ve := &yang.ValidationError{GroupName: gg.cg.Name, Path: gg.yang, Field: ke.Field, Message: ke.Message + r.recordNote(w, gp, e, input)}
					if pos, ok := r.keyPosAt(e, k); ok {
						ve.Input, ve.Line, ve.Column = pos.Input, pos.Line, pos.Column
					}
					r.addGovFinding(r.govKey(w, gg), ve, li == 0)
				}
			}
		}
		if msg, differ := r.yangValidator.PathKeyDiff(gg.yang, k.field, k.key, held); differ {
			r.keyDisagrees(w, gg, gp, e, k.field, held, msg, input)
		}
	})
	if gg.entryKeys != nil {
		// A literal a bound path names, put back: its group's records'
		// check judged it (as yangPutBack keys are, checkPlace).
		var lits []string
		for _, k := range own {
			if litField[k.field] {
				lits = append(lits, k.field)
			}
		}
		for i, e := range out {
			if len(lits) == 0 || mapID(e) == mapID(entries[i]) {
				continue
			}
			var put []string
			for _, f := range lits {
				if _, held := entries[i][f]; !held {
					put = append(put, f)
				}
			}
			if len(put) > 0 {
				r.yangPutBack.set(e, append(slices.Clip(r.yangPutBack.at(e)), put...))
			}
		}
	}
	return out
}

// madeByFormatted reports whether the key k of the entries, at the
// segment i of gg's path, was made by a formatted segment (#812 review
// 3): the segment at i of the path of the group that saved the entries
// (or, when none did, the dict at the key) is formatted and k's text is that segment's.
// A key a plain segment made holds a captured value, which is checked
// whatever its text. When no group saved there, the path that made the
// key is gg's own, or that of a group that saved below the entries.
func (r *Runtime) madeByFormatted(w *yangWrites, gg *govGroup, entries []map[string]interface{}, k ownKeyAt, i int) bool {
	if i < 0 {
		return false
	}
	r.boundFullPaths()
	// The entries' savers made every key of their path. The dict at a
	// key above them is shared with sibling entries, whose savers made
	// only their own keys: it is asked only when the entries name no
	// saver (#812 review 4).
	savers := map[*compiler.CompiledGroup]bool{}
	saversOf := func(dicts []map[string]interface{}) {
		for _, d := range dicts {
			d = r.canonOf(d)
			if wr := w.stored.at(d); wr != nil && wr.group != nil {
				savers[wr.group] = true
			}
			for f := range d {
				if wr := w.last(d, f); wr != nil && wr.group != nil {
					savers[wr.group] = true
				}
			}
		}
	}
	saversOf(entries)
	if len(savers) == 0 && k.at != nil {
		saversOf([]map[string]interface{}{k.at})
	}
	if len(savers) == 0 {
		if i < len(gg.segs) && opaqueSeg(gg.segs[i]) && k.key == gg.segs[i] {
			return true
		}
		// No group saved at the key: a path through it made it (a
		// deeper group's, top.ent.{{ q | upper }}.sub.…). Only the groups
		// that saved below these entries went through the key; a group
		// elsewhere in the template with the same formatted text at i
		// did not make it (#812 review 5).
		seen := map[uintptr]bool{}
		var below func(v interface{})
		below = func(v interface{}) {
			switch x := v.(type) {
			case map[string]interface{}:
				if seen[mapID(x)] {
					return
				}
				seen[mapID(x)] = true
				saversOf([]map[string]interface{}{x})
				for _, c := range x {
					below(c)
				}
			case []interface{}:
				for _, c := range x {
					below(c)
				}
			}
		}
		for _, e := range entries {
			for _, c := range r.canonOf(e) {
				below(c)
			}
		}
		if len(savers) == 0 {
			return false
		}
	}
	for _, p := range r.yangAllFull {
		if !savers[p.g] {
			continue
		}
		var segs []string
		for _, seg := range p.path {
			if t := strings.TrimRight(seg, "*"); t != "_" {
				segs = append(segs, t)
			}
		}
		if i < len(segs) && opaqueSeg(segs[i]) && segs[i] == k.key {
			return true
		}
	}
	return false
}

// skeletonUnder is the dicts under the skeleton keys of entries (or of
// their canonical dicts), at any depth: a bound path's.
func (w *yangWrites) skeletonUnder(entries []map[string]interface{}) map[uintptr]bool {
	under := map[uintptr]bool{}
	var add func(v interface{})
	add = func(v interface{}) {
		switch x := v.(type) {
		case map[string]interface{}:
			if under[mapID(x)] {
				return
			}
			under[mapID(x)] = true
			for _, c := range x {
				add(c)
			}
		case []interface{}:
			for _, c := range x {
				add(c)
			}
		}
	}
	for _, e := range entries {
		for k := range w.skeleton[mapID(e)] {
			add(e[k])
		}
	}
	return under
}

// entryKeysAt is the keys of a list's entry at a place whose last keys
// key it, one per key leaf of keys (govGroup.entryKeys), as ownKeysAt
// gives them.
func entryKeysAt(keys, at []string, dicts []map[string]interface{}) []ownKeyAt {
	n := len(keys)
	if len(at) < n {
		return nil
	}
	out := make([]ownKeyAt, n)
	for j, f := range keys {
		i := len(at) - n + j
		out[j] = ownKeyAt{field: f, key: at[i]}
		if j < n-1 && i < len(dicts) {
			out[j].at = dicts[i]
		}
	}
	return out
}

// aboveKeys compares, at the place gp of gg, each key segment of gg's
// path at a list above its node (yang.Validator.PathPlan, not Own) with
// the key leaf the entry it keys in the output holds, as values of the
// leaf's type (PathKeyDiff): a disagreement is reported at the line that
// captured the held value, or at none (#767). An entry a group bound to
// that list stored is that group's check's (its records hold the key).
// Each entry's key leaf is compared once.
func (r *Runtime) aboveKeys(w *yangWrites, gg *govGroup, gp *govPlace) {
	if w.aboveSegs == nil {
		w.aboveSegs = map[*govGroup][]yang.AboveKey{}
	}
	segs, ok := w.aboveSegs[gg]
	if !ok {
		segs = r.yangValidator.AboveKeySegs(gg.yang, gg.raw)
		w.aboveSegs[gg] = segs
	}
	if len(segs) == 0 {
		return
	}
	// idx[i] is the index in gp.keys of the key gg.segs[i] took ('_'
	// segments take a '_' key only where the walk entered one).
	idx := make([]int, len(gg.segs))
	j := 0
	for i, seg := range gg.segs {
		idx[i] = -1
		if seg == "_" {
			if j < len(gp.keys) && gp.keys[j] == "_" {
				j++
			}
			continue
		}
		if j >= len(gp.keys) {
			return
		}
		idx[i] = j
		j++
	}
	if j != len(gp.keys) {
		return
	}
	for _, a := range segs {
		if a.Seg >= len(idx) || idx[a.Seg] < 0 || idx[a.Seg] >= len(gp.dicts) {
			continue
		}
		e := gp.dicts[idx[a.Seg]]
		held, has := e[a.Leaf]
		if !has {
			continue
		}
		listPath := a.List
		if wr := w.stored.at(e); wr != nil && wr.group != nil {
			if og := w.byGroup[wr.group]; og != nil && og.yang == listPath {
				continue // its records' check compares them
			}
		}
		if w.aboveSeen == nil {
			w.aboveSeen = map[afterPlaceKey]bool{}
		}
		ak := afterPlaceKey{container: mapID(e), key: a.Leaf}
		if w.aboveSeen[ak] {
			continue
		}
		w.aboveSeen[ak] = true
		key := gp.keys[idx[a.Seg]]
		msg, differ := r.yangValidator.PathKeyDiff(listPath, a.Leaf, key, held)
		if !differ {
			continue
		}
		msg += fmt.Sprintf("; at '%s' in the output%s", strings.Join(gp.keys[:idx[a.Seg]+1], "."), ofInput(gp.input))
		wr := w.last(e, a.Leaf)
		if wr != nil && wr.group != nil {
			msg += ", saved by " + govGroupName(wr.group)
		}
		ve := &yang.ValidationError{GroupName: gg.cg.Name, Path: gg.yang, Field: a.Leaf, Message: msg}
		if pos, ok := wr.position(a.Leaf, held); ok {
			ve.Input, ve.Line, ve.Column = pos.Input, pos.Line, pos.Column
		}
		r.addGovFinding(r.govKey(w, gg), ve, true)
	}
}

// whereOf is where the record e is at gp: its item of the list there,
// when its records are judged each at its own (itemWhere), else gp's.
func (gp *govPlace) whereOf(r *Runtime, e map[string]interface{}) string {
	if w, ok := gp.itemWhere[mapID(r.canonOf(e))]; ok {
		return w
	}
	return gp.where
}

// recordNote is a finding's place at gp and the group that saved the
// record e there.
func (r *Runtime) recordNote(w *yangWrites, gp *govPlace, e map[string]interface{}, input string) string {
	note := fmt.Sprintf("; at '%s' in the output%s", gp.whereOf(r, e), ofInput(input))
	if wr := w.stored.at(r.canonOf(e)); wr != nil && wr.group != nil {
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

// keyDisagrees reports msg (yang.Validator.PathKeyDiff): entry e at gp
// holds its list key leaf field as held, another value than the path
// segment's key; at the line that captured held, or at none.
func (r *Runtime) keyDisagrees(w *yangWrites, gg *govGroup, gp *govPlace, e map[string]interface{}, field string, held interface{}, msg, input string) {
	msg += fmt.Sprintf("; at '%s' in the output%s", gp.whereOf(r, e), ofInput(input))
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

// litEntryNode is the list entry the last segment of tg, an unbound
// group's path, keys as a literal key under the deepest bound group
// above it (yang.Validator.PathLitsBelow, as litKeysOfTree reads it), or
// 0.
func (r *Runtime) litEntryNode(tg *treeGroup) (uintptr, string) {
	var deepest *treeGroup
	for x := tg.parent; x != nil; x = x.parent {
		if x.yang != "" {
			deepest = x
			break
		}
		if x.abs {
			break
		}
	}
	if deepest == nil || len(deepest.path) >= len(tg.path) {
		return 0, ""
	}
	for _, l := range r.yangValidator.PathLitsBelow(deepest.yang, tg.path, len(deepest.path), endsInChain(tg, deepest)) {
		if l.Seg == len(tg.path)-1 && l.Leaf != nil && l.Leaf.Parent != nil {
			var names []string
			for e := l.Leaf.Parent; e != nil && e.Parent != nil; e = e.Parent {
				if !e.IsChoice() && !e.IsCase() {
					names = append([]string{e.Name}, names...)
				}
			}
			mod, _, _ := strings.Cut(deepest.yang, ":")
			return reflect.ValueOf(l.Leaf.Parent).Pointer(), mod + ":" + strings.Join(names, "/")
		}
	}
	return 0, ""
}

// itemWrite is a scalar itemize appended to a list, and its group.
type itemWrite struct {
	group *compiler.CompiledGroup
	value interface{}
}

// noteItem notes that group's itemize appended item to the list at parts
// below root.
func (r *Runtime) noteItem(group *compiler.CompiledGroup, root map[string]interface{}, parts []pathPart, item interface{}) {
	w := r.writes()
	if w == nil || len(parts) == 0 {
		return
	}
	switch item.(type) {
	case map[string]interface{}, []interface{}:
		return
	}
	c, k, _ := placeOf(root, parts)
	if c == nil {
		return
	}
	if w.items == nil {
		w.items = map[afterPlaceKey][]itemWrite{}
	}
	pk := afterPlaceKey{container: mapID(c), key: k}
	w.items[pk] = append(w.items[pk], itemWrite{group, item})
}

// itemWriters are the saves that wrote each scalar item of the list l at
// key of container (nil for a dict): the itemize that appended it,
// matched in one pass, in order, with what itemize appended there (item
// is set), or, for one none matches, the last write of the key.
func (w *yangWrites) itemWriters(container map[string]interface{}, key string, l []interface{}) []*yangWrite {
	log := w.items[afterPlaceKey{container: mapID(container), key: key}]
	// The log's positions by value, each list read forward: one pass.
	at := map[string][]int{}
	for k, it := range log {
		v := scalarKey(it.value)
		at[v] = append(at[v], k)
	}
	out := make([]*yangWrite, len(l))
	last := w.last(container, key)
	j := 0 // the log position after the last item matched
	for i, x := range l {
		if _, ok := x.(map[string]interface{}); ok {
			continue
		}
		out[i] = last
		v := scalarKey(x)
		q := at[v]
		for len(q) > 0 && q[0] < j {
			q = q[1:]
		}
		if len(q) > 0 {
			out[i] = &yangWrite{group: log[q[0]].group, item: true}
			j = q[0] + 1
			q = q[1:]
		}
		at[v] = q
	}
	return out
}

// scalarKey is a scalar's type and value, for matching items.
func scalarKey(v interface{}) string {
	return fmt.Sprintf("%T|%v", v, v)
}

// boundItem reports whether wr, an item's writer, is a bound group's
// itemize (itemWriter matched it): its check ran on the record the item
// came from. That proves the item only as an element of a leaf-list the
// record held (the place's key names the leaf); at the node itself the
// output holds the item, not that record, and it is judged (#958).
func (w *yangWrites) boundItem(wr *yangWrite) bool {
	return wr != nil && wr.item && wr.group != nil && wr.group.Attributes["yang"] != ""
}

// shownValue is v as JSON, cut to 60 bytes on a character boundary.
func shownValue(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	t := string(b)
	if len(t) > 60 {
		cut := 60
		for cut > 0 && !utf8.RuneStart(t[cut]) {
			cut--
		}
		t = t[:cut] + "…"
	}
	return t
}

// notRecord reports v, at where in a governed place of gg's, a value that
// isn't a record where gg's node is a container or a list, written by by.
func (r *Runtime) notRecord(w *yangWrites, gg *govGroup, where, input string, v interface{}, by *yangWrite, acc *govResults) {
	acc.add(r.govKey(w, gg), &yang.ValidationResult{Valid: false, Errors: []*yang.ValidationError{r.notRecordErr(gg, where, input, v, by)}, Warnings: []*yang.ValidationError{}})
}

// notRecordErr is notRecord's finding.
func (r *Runtime) notRecordErr(gg *govGroup, where, input string, v interface{}, by *yangWrite) *yang.ValidationError {
	inst := "an instance of the container"
	if gg.kind == "list" {
		inst = "an entry of the list"
	}
	msg := fmt.Sprintf("'%s' in the output%s is %s, not a record, where YANG has %s '%s' there", where, ofInput(input), shownValue(v), inst, gg.name)
	if by != nil && by.group != nil {
		msg += ", saved by " + govGroupName(by.group)
	}
	return &yang.ValidationError{GroupName: gg.cg.Name, Path: gg.yang, Message: msg}
}

// scalarAbove reports v, a value that isn't a record at key of m, a
// segment of gg's path above its place that stands for the container or
// list anc of the schema: nothing under it holds gg's node.
func (r *Runtime) scalarAbove(w *yangWrites, gg *govGroup, anc *yang.Ancestor, m map[string]interface{}, key, where, input string, v interface{}, by *yangWrite) {
	what := "the container"
	if !anc.Container {
		what = "the list"
	}
	under := fmt.Sprintf("the bound node '%s' under it can't be in it", gg.name)
	if anc.ID == gg.node {
		under = "its entries can't be in it" // the bound list's own map
	}
	msg := fmt.Sprintf("'%s' in the output%s is %s, not a record, where YANG has %s '%s' there; %s", where, ofInput(input), shownValue(v), what, anc.Name, under)
	if by != nil && by.group != nil {
		msg += ", saved by " + govGroupName(by.group)
	}
	r.addGovFinding(r.govKey(w, gg), &yang.ValidationError{GroupName: gg.cg.Name, Path: gg.yang, Message: msg}, true)
}

// checkAsLeaf checks v, at gp, whose key names the leaf (or leaf-list)
// leafPath of the container parent (the parent a dynamic key is under,
// or the bound node an itemize writes the leaf-list of), as that leaf's
// value (an element of a leaf-list).
func (r *Runtime) checkAsLeaf(w *yangWrites, gg *govGroup, gp *govPlace, parent, leafPath, where string, v interface{}, by *yangWrite, acc *govResults) {
	var val interface{} = v
	if r.yangValidator.NodeKind(leafPath) == "leaf-list" {
		val = []interface{}{v} // an element of it
	}
	probe := map[string]interface{}{gp.key: val}
	res := r.yangValidator.ValidateRecordsWith(probe, parent, gg.cg.Name, yang.RecordOptions{Counted: true, Shaped: true, OneInstance: true,
		// The probe holds only the one key: a must reading another of the
		// parent's nodes is not decided from it (#931).
		Shared: true})
	out := &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{}}
	for i, list := range [][]*yang.ValidationError{res.Errors, res.Warnings} {
		for _, e := range list {
			if e.Field != gp.key || e.Holder() == nil || mapID(e.Holder()) != mapID(probe) {
				continue
			}
			// The probe's one element is the item at where.
			m := strings.Replace(e.Message, "leaf-list element [0]", "leaf-list element", 1)
			ve := &yang.ValidationError{GroupName: gg.cg.Name, Path: leafPath, Field: e.Field, Message: m + fmt.Sprintf("; at '%s' in the output%s", where, ofInput(gp.input))}
			if by != nil && by.group != nil {
				ve.Message += ", saved by " + govGroupName(by.group)
			}
			if pos, ok := by.position(gp.key, v); ok {
				ve.Input, ve.Line, ve.Column = pos.Input, pos.Line, pos.Column
			}
			if i == 0 {
				out.Valid = false
				out.Errors = append(out.Errors, ve)
			} else {
				out.Warnings = append(out.Warnings, ve)
			}
		}
	}
	if len(out.Errors)+len(out.Warnings) > 0 {
		acc.add(r.govKey(w, gg), out)
	}
}

// childNode is the node at path, which tg's path (an unbound group's)
// ends at or goes through, as the nearest bound group above tg places it:
// that group's node when path is its own place (a '_' child merges into
// it), else the node its schema gives the keys below its place (a list's
// key segment an entry of it), at any depth; 0 when path isn't below it
// or the schema has no node there.
func (r *Runtime) childNode(tg *treeGroup, path string) (uintptr, string) {
	for x := tg.parent; x != nil; x = x.parent {
		if x.yang == "" {
			if x.abs {
				return 0, ""
			}
			continue
		}
		var keys []string
		for _, s := range x.path {
			if k := strings.TrimRight(s, "*"); k != "_" {
				keys = append(keys, k)
			}
		}
		own := strings.Join(keys, ".")
		if path == own {
			return r.yangValidator.SchemaNodeID(x.yang), x.yang
		}
		if !strings.HasPrefix(path, own+".") {
			return 0, ""
		}
		node, kind := x.yang, r.yangValidator.NodeKind(x.yang)
		entry := false // at a list's entry (its key segment taken)
		for _, k := range strings.Split(strings.TrimPrefix(path, own+"."), ".") {
			if kind == "list" && !entry {
				if ck, _, _ := r.yangValidator.ChildOf(node, k); ck == "" {
					entry = true // a key segment: an entry of the list
					continue
				}
			}
			ck, _, cp := r.yangValidator.ChildOf(node, k)
			if ck != "container" && ck != "list" {
				return 0, ""
			}
			node, kind, entry = cp, ck, false
		}
		return r.yangValidator.SchemaNodeID(node), node
	}
	return 0, ""
}

// notDefined reports v, a scalar at a dynamic key of gp that the parent
// container doesn't define: not defined in the schema, as the parent's
// check would say.
func (r *Runtime) notDefined(w *yangWrites, gg *govGroup, gp *govPlace, v interface{}, by *yangWrite, acc *govResults) {
	msg := fmt.Sprintf("Field '%s' not defined in YANG schema; at '%s' in the output%s (%s)", gp.key, gp.where, ofInput(gp.input), shownValue(v))
	if by != nil && by.group != nil {
		msg += ", saved by " + govGroupName(by.group)
	}
	acc.add(r.govKey(w, gg), &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{{GroupName: gg.cg.Name, Path: gp.parent.Path, Field: gp.key, Message: msg}}})
}

// judgeSiblings judges gp's sibling keys (sibKeys), the keys of a dict a
// dynamic segment bound to a container took that its group didn't save
// (#749), by the schema under the node the dict is (gp.sibParent): the
// node's check of the dict, its other keys left in as the context the
// schema's conditions (when, must) read, and only the findings about
// those keys and what is under them kept. A key a check is proven to
// have run on as the node, where it is, is left out (a dict the node's
// check after the save saw, all of them).
//
// Under them, a map at a list that an unbound path's segment made, a
// variable's or a literal's, holds that list's entries keyed by its key
// leaf, whatever the variable is called, as a bound path's map is read
// (#748, #756): the segment is the key.
func (r *Runtime) judgeSiblings(w *yangWrites, gp *govPlace) []*afterPlace {
	gg, parent := gp.sib, gp.sibParent
	if len(gp.sibKeys) == 0 || w.afterSawAs(gp.container, parent.ID) {
		return nil
	}
	proven := map[uintptr]bool{parent.ID: true}
	report := map[string]bool{}
	sv := &sibWalk{r: r, w: w, where: map[uintptr]string{}, keyed: map[uintptr]sibKeyed{}, skip: map[afterPlaceKey]bool{}}
	var out []*afterPlace
	for _, k := range gp.sibKeys {
		val, ok := gp.container[k]
		if !ok {
			continue
		}
		kind, _, path := r.yangValidator.ChildOf(parent.Path, k)
		switch kind {
		case "leaf", "leaf-list", "":
			if w.fieldCheckedAs(gp.container, k, proven) {
				continue
			}
			if x, ok := val.([]interface{}); ok && kind == "leaf-list" && len(x) > 0 {
				writers := w.itemWriters(gp.container, k, x)
				if !slices.ContainsFunc(writers, func(wr *yangWrite) bool { return !w.boundItem(wr) }) {
					continue // each item a bound itemize's
				}
			}
		}
		where := joinWhere(gp.where, k)
		sv.walk(path, kind, val, where, append(slices.Clip(gp.keys), k), gp.container, k)
		if sv.skip[afterPlaceKey{container: mapID(gp.container), key: k}] {
			continue // a list's map not known how to read: as before #749
		}
		report[k] = true
		if kind == "container" || kind == "list" {
			if p := r.nullMerged(w, gg, gp, k, val, path, where); p != nil {
				out = append(out, p)
			}
		}
	}
	if len(report) == 0 {
		return out
	}
	ctx := make(map[string]interface{}, len(gp.container)+1)
	for k, v := range gp.container {
		ctx[k] = v
	}
	// A list's entry that its key segment keys, without its key leaf:
	// the key put back, as the segment's key (checked with the keys).
	if keys := r.yangValidator.ListKeys(parent.Path); len(keys) == 1 && len(gp.dicts) >= 2 && len(gp.keys) >= 1 {
		if _, has := ctx[keys[0]]; !has {
			if m, ok := gp.dicts[len(gp.dicts)-2][gp.keys[len(gp.keys)-1]].(map[string]interface{}); ok && mapID(m) == mapID(gp.container) {
				ctx[keys[0]] = r.yangValidator.PathKeyValue(parent.Path, keys[0], gp.keys[len(gp.keys)-1])
				report[keys[0]] = true
			}
		}
	}
	r.noteCanon([]map[string]interface{}{ctx}, []map[string]interface{}{gp.container})
	p := &afterPlace{container: gp.container, root: mapID(gp.root), group: gg.cg, resKey: r.govKey(w, gg), path: parent.Path, nesting: gg.nesting, where: gp.where, gov: true, input: gp.input, entries: []map[string]interface{}{ctx}, single: true,
		probe: &sibProbe{ctx: ctx, keys: report, where: sv.where, keyed: sv.keyed, skip: sv.skip}}
	return append([]*afterPlace{p}, out...)
}

// sibProbe is a check of a dict's sibling keys (judgeSiblings): ctx, the
// copy of the dict checked, keys, the keys whose findings at it are kept,
// where, where each dict under them is in the output (the findings in
// other dicts are not kept), and keyed, the maps under them read as a
// list's entries keyed by its key leaf.
type sibProbe struct {
	ctx   map[string]interface{}
	keys  map[string]bool
	where map[uintptr]string
	keyed map[uintptr]sibKeyed
	skip  map[afterPlaceKey]bool
}

// sibKeyed is a map read as a list's entries keyed by the key leaf name,
// its keys' path values vals (RecordOptions.DynamicKeys).
type sibKeyed struct {
	name string
	vals map[string]interface{}
}

// dynKeys is RecordOptions.DynamicKeys for p's check.
func (p *sibProbe) dynKeys(r *Runtime) func(m map[string]interface{}) (string, map[string]interface{}, bool) {
	return func(m map[string]interface{}) (string, map[string]interface{}, bool) {
		if k, ok := p.keyed[mapID(m)]; ok {
			return k.name, k.vals, true
		}
		return r.dynKeys(m)
	}
}

// keeps reports whether e, a finding of p's check, is about one of its
// keys or what is under them, and where that is in the output.
func (p *sibProbe) keeps(r *Runtime, e *yang.ValidationError) (string, bool) {
	h := e.Holder()
	if h == nil {
		return "", false
	}
	if mapID(h) == mapID(p.ctx) {
		return "", p.keys[e.Field]
	}
	c := r.canonOf(h)
	where, ok := p.where[mapID(c)]
	if ok && p.skip[afterPlaceKey{container: mapID(c), key: e.Field}] {
		return "", false // a list's map not known how to read
	}
	return where, ok
}

// sibWalk notes where each dict under a sibling key is (every dict,
// whatever the schema says of it), and, where the schema is known, the
// maps at a list that hold its entries keyed by its key leaves, one level
// per key (#756's reading, the validator's keyedMap): a group's path
// puts key segments there, literal or variable, whatever their text, for
// a list with one key or several (#768). A map at a list that no group
// stored as a record and no path keys is left unchecked, as before #749
// (skip): nothing tells how to read it.
type sibWalk struct {
	r     *Runtime
	w     *yangWrites
	where map[uintptr]string
	keyed map[uintptr]sibKeyed
	skip  map[afterPlaceKey]bool
}

// walk walks v, at key field of parent, where in the output, its keys
// from the results out (list indices left out), as the node path of kind
// kind ("" when the schema has none there).
func (s *sibWalk) walk(path, kind string, v interface{}, where string, out []string, parent map[string]interface{}, field string) {
	switch x := v.(type) {
	case []interface{}:
		for i, item := range x {
			at := fmt.Sprintf("%s[%d]", where, i)
			if kind == "list" {
				s.entry(path, item, at, out)
				continue
			}
			s.walk(path, kind, item, at, out, parent, field)
		}
	case map[string]interface{}:
		if _, seen := s.where[mapID(x)]; seen {
			return
		}
		if kind == "list" {
			switch n := s.keyLevels(x, path, out); {
			case n < 0:
				// Not known to be an entry or a map of entries.
				s.skip[afterPlaceKey{container: mapID(parent), key: field}] = true
				return
			case n > 0:
				s.keyedLevel(x, path, where, out, s.r.yangValidator.ListKeys(path), 0, s.noteNamed(x, path), nil)
				return
			}
		}
		s.where[mapID(x)] = where
		s.children(path, kind, x, where, out)
	}
}

// noteNamed reports whether m, a map at the list path, needs its levels
// noted as keyed by the list's keys: not when the list has one key and m
// was noted under it (a bound path's map), which the validator reads as
// it is.
func (s *sibWalk) noteNamed(m map[string]interface{}, path string) bool {
	keys := s.r.yangValidator.ListKeys(path)
	d := s.r.yangDynKeys.at(m)
	return !(len(keys) == 1 && d != nil && d.name == keys[0])
}

// keyedLevel notes m, the map of the depth-th key leaf of the list path's
// keys, as keyed by it (override: not as noted), and walks its values:
// the next level's maps, or, at the last, the entries.
//
// vars are the variables that made the levels above, by key leaf: an
// entry made under variables named otherwise than the key leaves gets
// them as aliases, so a finding about a key is at the line that captured
// it (#772 review).
func (s *sibWalk) keyedLevel(m map[string]interface{}, path, where string, out, keys []string, depth int, override bool, vars map[string]dynKeyVar) {
	s.where[mapID(m)] = where
	if override {
		vals := make(map[string]interface{}, len(m))
		for k := range m {
			vals[k] = yang.LitKey(k)
		}
		s.keyed[mapID(m)] = sibKeyed{keys[depth], vals}
	}
	for k, e := range m {
		at, o := joinWhere(where, k), append(slices.Clip(out), k)
		x, isMap := e.(map[string]interface{})
		lv := vars
		if isMap && len(keys) > 1 {
			if de := s.r.yangDynEntry.at(x); de != nil && de.varName != keys[depth] {
				lv = make(map[string]dynKeyVar, len(vars)+1)
				for n, a := range vars {
					lv[n] = a
				}
				lv[keys[depth]] = dynKeyVar{de.varName, de.rec}
			}
		}
		if depth < len(keys)-1 {
			if isMap {
				if _, seen := s.where[mapID(x)]; !seen {
					s.keyedLevel(x, path, at, o, keys, depth+1, override, lv)
				}
			}
			continue
		}
		if de := s.r.yangDynEntry.at(x); isMap && de != nil && len(lv) > 0 {
			if de.alias == nil {
				de.alias = map[string]dynKeyVar{}
			}
			for n, a := range lv {
				if _, has := de.alias[n]; !has && n != de.name {
					de.alias[n] = a
				}
			}
		}
		s.entry(path, e, at, o)
	}
}

// entry walks e, an entry of the list path.
func (s *sibWalk) entry(path string, e interface{}, where string, out []string) {
	m, ok := e.(map[string]interface{})
	if !ok {
		return
	}
	if _, seen := s.where[mapID(m)]; seen {
		return
	}
	s.where[mapID(m)] = where
	s.children(path, "list", m, where, out)
}

func (s *sibWalk) children(path, kind string, m map[string]interface{}, where string, out []string) {
	for k, c := range m {
		ck, cp := "", ""
		if kind == "container" || kind == "list" {
			ck, _, cp = s.r.yangValidator.ChildOf(path, k)
		}
		s.walk(cp, ck, c, joinWhere(where, k), append(slices.Clip(out), k), m, k)
	}
}

// keyLevels is how to read m, a map at the list path whose keys from the
// results are out: 0 as an entry (a list without keys, or a record a
// group stored there), the number of its keys when it holds the entries
// keyed by them (a map a bound path noted under its one key leaf, or one
// a group's path puts a key segment per key at, literal or variable), or
// -1 when not known.
func (s *sibWalk) keyLevels(m map[string]interface{}, path string, out []string) int {
	keys := s.r.yangValidator.ListKeys(path)
	if len(keys) == 0 || s.w.stored.at(m) != nil {
		return 0
	}
	if d := s.r.yangDynKeys.at(m); d != nil && d.name == keys[0] {
		return len(keys)
	}
	for _, p := range s.w.paths {
		if len(p) < len(out)+len(keys) {
			continue
		}
		match := true
		for i, k := range out {
			if !strings.Contains(p[i], "{{") && p[i] != k {
				match = false
				break
			}
		}
		if match {
			return len(keys)
		}
	}
	return -1
}

// nullMerged is the check, as the container or list path, of the dicts
// under the skeleton's '_' keys of val, the value of the sibling key k:
// they merge into their level (as judgePlace takes them); nil when there
// are none no check after the save saw as it.
func (r *Runtime) nullMerged(w *yangWrites, gg *govGroup, gp *govPlace, k string, val interface{}, path, where string) *afterPlace {
	var merged []map[string]interface{}
	var dicts []map[string]interface{}
	switch x := val.(type) {
	case map[string]interface{}:
		dicts = append(dicts, x)
	case []interface{}:
		for _, item := range x {
			if m, ok := item.(map[string]interface{}); ok {
				dicts = append(dicts, m)
			}
		}
	}
	node := r.yangValidator.SchemaNodeID(path)
	for i := 0; i < len(dicts); i++ {
		if !w.skeleton[mapID(dicts[i])]["_"] {
			continue
		}
		var under []map[string]interface{}
		switch x := dicts[i]["_"].(type) {
		case map[string]interface{}:
			under = append(under, x)
		case []interface{}:
			for _, item := range x {
				if m, ok := item.(map[string]interface{}); ok {
					under = append(under, m)
				}
			}
		}
		for _, m := range under {
			dicts = append(dicts, m)
			if !w.afterSawAs(m, node) {
				merged = append(merged, m)
			}
		}
	}
	if len(merged) == 0 {
		return nil
	}
	return &afterPlace{container: gp.container, key: k, root: mapID(gp.root), group: gg.cg, resKey: r.govKey(w, gg), path: path, nesting: gg.nesting, where: where, gov: true, input: gp.input, entries: merged}
}
