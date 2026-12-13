package yang

import (
	"reflect"
	"regexp"
	"sort"
	"strings"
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
// message once its item numbers (" in item N") are ignored. A secondary
// finding (RecordOptions.Secondary) is dropped when one that is not
// secondary is about the same value (the same scalar value, or, for
// findings about a list, a dict or a node itself, whose value isn't
// printed, any such value); else one secondary finding is kept per value.
// A copy about another value than the finding kept is never dropped: a
// value that changed between the checks is reported by each, so the value
// the output holds is named (#737). Of the findings that are not
// secondary, one is kept of those about the same scalar value, as each
// check saw it (#714: a bound group and its bound child both check the
// child's values): the one found by the check that started deepest in the
// schema, then by the group deepest in its template
// (RecordOptions.Nesting), the nearest bound group's, sample line or not;
// then the first in the results' keys, sorted. A copy from a check that
// started as deep as the kept one's is dropped only when it points at the
// same line (replaced). One about a value that
// changed between the checks, or about a list, a dict or a node itself
// (Field ""), is kept too. Of secondary findings about one value, the one
// kept is the one
// whose check started deepest in the schema, then one whose value the
// checking group's subtree wrote (not foreign), then the group deepest in
// its template, then the first in the results' keys; never
// chosen by its sample line, which only a parse with source maps has, so
// the same group reports it with source maps on and off (#728). When the
// kept one has no line and a dropped copy about the same scalar value
// has, the kept one takes that line: a copy's line is the one that
// captured the value it checked. A finding about no one data node is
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
		// keepFor is the finding kept of those that are not secondary, by
		// value; covered the values a finding that is not secondary is
		// about (composite for one whose value wasn't printed), whose
		// secondary copies are dropped; keepSec the secondary one kept,
		// by value, of those no finding that is not secondary covers.
		keepFor := map[string]*ValidationError{}
		covered := map[string]bool{}
		for _, p := range ps {
			if e := at(results, p); !e.secondary {
				covered[valueClass(e)] = true
				if !e.scalar {
					continue // kept: its value wasn't printed
				}
				if k := keepFor[e.value]; k == nil || nearer(e, k) || sameDepthWithLine(e, k) {
					keepFor[e.value] = e
				}
			}
		}
		keepSec := map[string]*ValidationError{}
		for _, p := range ps {
			if e := at(results, p); e.secondary && !covered[valueClass(e)] {
				if k := keepSec[valueClass(e)]; k == nil || better(e, k) {
					keepSec[valueClass(e)] = e
				}
			}
		}
		for _, p := range ps {
			e := at(results, p)
			keep := keepSec[valueClass(e)]
			if e.secondary && e != keep || !e.secondary && e.scalar && replaced(e, keepFor[e.value]) {
				gone[e] = true
				touched[p.key] = true
				if keep != nil && e.secondary && keep.Line == 0 && e.Line > 0 && keep.scalar && e.scalar {
					keep.Input, keep.Line, keep.Column = e.Input, e.Line, e.Column
				}
			}
		}
	}
	// A merged record's key disagreement (MergedRecord) that its group's
	// own check of the same records already gave, at the same field and
	// line, is that finding again with the place named: a bound group
	// whose own path is the literal entry checks the records merged there
	// itself (#873 review r898b).
	for _, k := range keys {
		r := results[k]
		for _, e := range r.Errors {
			if !e.merged {
				continue
			}
			for _, f := range r.Errors {
				if f != e && !f.merged && f.Field == e.Field && f.Input == e.Input && f.Line == e.Line && strings.HasPrefix(e.Message, f.Message+"; at '") {
					gone[e] = true
					touched[k] = true
					break
				}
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

// valueClass is the value e is about, for DedupeResults: its value,
// printed, when it is a scalar, else one class for every finding whose
// value wasn't printed (a list, a dict, or the node itself), which can't
// be told apart.
func valueClass(e *ValidationError) string {
	if e.scalar {
		return "=" + e.value
	}
	return "composite"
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

// better reports whether a is kept over b, the same finding, both
// secondary: the one whose check started deeper in the schema, then the
// one whose value the checking group's subtree wrote, then the one deeper
// in its template (see DedupeResults). Not by sample line, which a parse
// without source maps has none of (#728).
func better(a, b *ValidationError) bool {
	if a.depth != b.depth {
		return a.depth > b.depth
	}
	if a.foreign != b.foreign {
		return b.foreign
	}
	return a.nesting > b.nesting
}

// replaced reports whether e, a finding that is not secondary, is dropped
// for k, the one kept of its same findings: k is not e, and k's check
// started deeper in the schema, or as deep and e has no line or k points
// at e's line (#727 round 3, M1). Two checks at the same depth that point
// at different lines may each locate the value at another record: both
// are kept, as a duplicate is better than a miss.
func replaced(e, k *ValidationError) bool {
	if k == nil || k == e {
		return false
	}
	return k.depth > e.depth || e.Line == 0 || k.Input == e.Input && k.Line == e.Line
}

// sameDepthWithLine reports whether a, from a check as deep as b's and
// not nearer by template depth, is kept over b for its sample line, which
// b lacks.
func sameDepthWithLine(a, b *ValidationError) bool {
	return a.depth == b.depth && !nearer(b, a) && a.Line > 0 && b.Line == 0
}

// nearer reports whether a was found by a nearer bound group than b: one
// whose check started deeper in the schema, then deeper in its template.
// Of findings that are not secondary the nearer is kept whether or not it
// has a sample line (#727 review F3): a farther group's line is its own
// record's, not the value's, and no line is better than a wrong one.
func nearer(a, b *ValidationError) bool {
	if a.depth != b.depth {
		return a.depth > b.depth
	}
	return a.nesting > b.nesting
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
