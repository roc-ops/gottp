package yang

import (
	"reflect"
	"regexp"
	"sort"
)

// DedupeResults drops repeated findings across the validation results of
// one parse (#710). Two checks of one parse can see the same value: a
// bound group with no lines of its own checks the map its child groups
// save into whole, and a "**" merge checks the dict as saved, with what it
// held before. Each reports what is wrong with every value it sees, rather
// than leaving out what another check might cover, which can't be known
// reliably; their copies of another check's findings are dropped here.
//
// Two findings are the same when they have the same severity, the same
// schema node (by identity, as each check resolved it), the same data node
// in the output (by identity, after canon), the same field, and the same
// message once its item numbers (" in item N") are ignored. Only secondary
// findings (RecordOptions.Secondary) are dropped: when one of the same
// findings is not secondary, every secondary one is dropped; else one is
// kept, the one with a sample line if any has, then found by the check
// that started deepest in the schema (the nearest bound group), then first
// in the results' keys, sorted. Findings that are not secondary are kept
// as they are, repeats included. A finding about no one data node is
// never dropped. A result left without errors is valid.
//
// canon maps a data node a check validated to the node in the output it
// stands for (a copy, or a view of a merged dict); nil when there is none.
func DedupeResults(results map[string]*ValidationResult, canon func(map[string]interface{}) map[string]interface{}) {
	keys := make([]string, 0, len(results))
	for k, r := range results {
		if r != nil {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	type id struct {
		warning bool
		node    uintptr
		holder  uintptr
		field   string
		msg     string
	}
	groups := map[id][]place{}
	var order []id
	for _, k := range keys {
		r := results[k]
		for wi, list := range [][]*ValidationError{r.Errors, r.Warnings} {
			for i, e := range list {
				if e.node == nil || e.holder == nil {
					continue
				}
				h := e.holder
				if canon != nil {
					h = canon(h)
				}
				d := id{warning: wi == 1, node: reflect.ValueOf(e.node).Pointer(), holder: reflect.ValueOf(h).Pointer(), field: e.Field, msg: inItemRe.ReplaceAllString(e.Message, "")}
				if _, seen := groups[d]; !seen {
					order = append(order, d)
				}
				groups[d] = append(groups[d], place{key: k, warning: wi == 1, i: i})
			}
		}
	}
	gone := map[*ValidationError]bool{}
	touched := map[string]bool{}
	for _, d := range order {
		ps := groups[d]
		if len(ps) < 2 {
			continue
		}
		var keep *ValidationError
		primary := false
		for _, p := range ps {
			if !at(results, p).secondary {
				primary = true
			}
		}
		if !primary {
			for _, p := range ps {
				if e := at(results, p); keep == nil || better(e, keep) {
					keep = e
				}
			}
		}
		for _, p := range ps {
			if e := at(results, p); e.secondary && e != keep {
				gone[e] = true
				touched[p.key] = true
			}
		}
	}
	for k := range touched {
		r := results[k]
		r.Errors = without(r.Errors, gone)
		r.Warnings = without(r.Warnings, gone)
		if len(r.Errors) == 0 {
			r.Valid = true
		}
	}
}

// inItemRe matches the item number in a finding's message.
var inItemRe = regexp.MustCompile(` in item \d+`)

// place is where a finding is in the results: its key, list and index.
type place struct {
	key     string
	warning bool
	i       int
}

// at is the finding at p in results.
func at(results map[string]*ValidationResult, p place) *ValidationError {
	r := results[p.key]
	if p.warning {
		return r.Warnings[p.i]
	}
	return r.Errors[p.i]
}

// better reports whether a is kept over b, the same finding (see
// DedupeResults).
func better(a, b *ValidationError) bool {
	if (a.Line > 0) != (b.Line > 0) {
		return a.Line > 0
	}
	return a.depth > b.depth
}

// without is list without the findings in gone, in order.
func without(list []*ValidationError, gone map[*ValidationError]bool) []*ValidationError {
	out := list[:0]
	for _, e := range list {
		if !gone[e] {
			out = append(out, e)
		}
	}
	return out
}
