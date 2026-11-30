package compiled

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/yang"
)

// Entry counts of a yang= group's list, per list instance (#343).
//
// A top group's records are entries of the list its yang= path names.
// Each record is saved at its path in the results, and the records (of
// this group, and of any other group) saved at one place there are the
// entries of one instance of the list. So the runtime notes, for each
// record a top yang= group saves, where it went: the dict that holds the
// path's last key, and the key. When the parse has saved everything (and
// before outputs run), it counts the entries at each such place in the
// final results, after merges, filters and macros, and checks them
// against the list's min-elements and max-elements (yang.EntryLimits): a
// count beyond them is an error.
//
// Where the count can't be known for certain it is a warning, as before
// v0.3, that says why: the results at the place hold values that aren't
// records (an itemized value, a macro's result that isn't a dict), the
// place is no longer in the results, or the path has a null segment
// ("_"), which merges a record into another element. The group's own
// number of records there is then what is compared.
//
// Not counted, as before: a group whose path ends in a dynamic segment
// ("interfaces.{{ name }}"), whose records each have a place of their own,
// so that the list instance is the dict around them; a list under another
// list, whose instances a group's results don't tell apart; a child
// group's records (its parent record's list, which the parent's yang=
// check counts); and itemized groups, whose records aren't saved.
// ParseStream doesn't validate.

// yangPlace is a place in the results where a top yang= group saved
// records.
type yangPlace struct {
	group     *compiler.CompiledGroup
	container map[string]interface{} // the dict holding key
	key       string
	path      string  // the path's keys, joined with "."
	input     string  // the input, for per_input results; "" otherwise
	root      uintptr // the results map the place is in
	saved     int     // the group's records saved there
	// uncertain says why the entries there can't be counted, or "".
	uncertain string
}

type yangPlaceKey struct {
	group     *compiler.CompiledGroup
	container uintptr
	key       string
}

// countsPlaces reports whether a top group's records are counted per
// place: it has a yang= path and its path's last segment isn't dynamic.
func (r *Runtime) countsPlaces(group *compiler.CompiledGroup, segs []string) bool {
	if r.yangValidator == nil || group.Attributes["yang"] == "" || len(segs) == 0 {
		return false
	}
	return !dynPathVarRe.MatchString(segs[len(segs)-1])
}

func mapPtr(m map[string]interface{}) uintptr { return reflect.ValueOf(m).Pointer() }

// noteYANGPlace notes that group saved a record at parts below root.
func (r *Runtime) noteYANGPlace(group *compiler.CompiledGroup, root map[string]interface{}, parts []pathPart) {
	container, key, uncertain := placeOf(root, parts)
	if container == nil {
		return
	}
	k := yangPlaceKey{group: group, container: mapPtr(container), key: key}
	p := r.yangPlaces[k]
	if p == nil {
		keys := make([]string, len(parts))
		for i, part := range parts {
			keys[i] = part.key
		}
		p = &yangPlace{group: group, container: container, key: key, path: strings.Join(keys, "."), input: r.yangInput, root: mapPtr(root), uncertain: uncertain}
		if r.yangPlaces == nil {
			r.yangPlaces = map[yangPlaceKey]*yangPlace{}
		}
		r.yangPlaces[k] = p
		r.yangPlaceOrder = append(r.yangPlaceOrder, p)
		if r.yangCounted == nil {
			r.yangCounted = map[*compiler.CompiledGroup]bool{}
		}
		r.yangCounted[group] = true
	}
	p.saved++
}

// placeOf returns the dict that holds a record just saved at parts below
// root, and its key there: dictByPath's walk, entering the last item of
// a list. uncertain is set for a path with a null segment.
func placeOf(root map[string]interface{}, parts []pathPart) (map[string]interface{}, string, string) {
	cur := root
	for i, part := range parts {
		if part.key == "_" {
			return root, part.key, "its path has a null segment ('_'), which merges a record into another element"
		}
		if i == len(parts)-1 {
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
		delete(r.yangPlaces, yangPlaceKey{group: p.group, container: mapPtr(p.container), key: p.key})
		r.checkYANGPlace(p)
	}
	for i := len(keep); i < len(r.yangPlaceOrder); i++ {
		r.yangPlaceOrder[i] = nil
	}
	r.yangPlaceOrder = keep
}

// checkYANGPlace checks the entries at p against the limits of its
// group's list.
func (r *Runtime) checkYANGPlace(p *yangPlace) {
	yangPath := p.group.Attributes["yang"]
	lim, ok := r.yangValidator.EntryLimits(yangPath)
	if !ok {
		return
	}
	where := fmt.Sprintf("at '%s'", p.path)
	if p.input != "" {
		where += fmt.Sprintf(" of input '%s'", p.input)
	}
	res := &yang.ValidationResult{Valid: true, Errors: []*yang.ValidationError{}, Warnings: []*yang.ValidationError{}}
	n, why := p.entries()
	if why == "" {
		var msg string
		switch {
		case n > 0 && uint64(n) > lim.Max:
			msg = fmt.Sprintf("List '%s' has %d %s in the results %s, more than its max-elements %d", lim.List, n, plural(n, "entry", "entries"), where, lim.Max)
		case n > 0 && uint64(n) < lim.Min:
			msg = fmt.Sprintf("List '%s' has %d %s in the results %s, fewer than its min-elements %d", lim.List, n, plural(n, "entry", "entries"), where, lim.Min)
		default:
			return
		}
		res.Valid = false
		res.Errors = append(res.Errors, &yang.ValidationError{GroupName: p.group.Name, Path: yangPath, Message: msg})
	} else {
		n = p.saved
		var msg string
		switch {
		case uint64(n) > lim.Max:
			msg = fmt.Sprintf("The group saved %d %s for list '%s' %s, more than its max-elements %d; not an error, as its entries there can't be counted: %s", n, plural(n, "record", "records"), lim.List, where, lim.Max, why)
		case uint64(n) < lim.Min:
			msg = fmt.Sprintf("The group saved %d %s for list '%s' %s, fewer than its min-elements %d; not an error, as its entries there can't be counted: %s", n, plural(n, "record", "records"), lim.List, where, lim.Min, why)
		default:
			return
		}
		res.Warnings = append(res.Warnings, &yang.ValidationError{GroupName: p.group.Name, Path: yangPath, Message: msg})
	}
	r.validationResults[p.group.Name] = yang.MergeResults(r.validationResults[p.group.Name], res)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
