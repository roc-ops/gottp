package compiled

import (
	"fmt"
	"regexp"
	"slices"

	"github.com/roc-ops/gottp/internal/yang"
)

// inItemRe is the " in item N" a record check's message names its record
// by, which a copy of the finding from another check may lack.
var inItemRe = regexp.MustCompile(` in item \d+`)

// rejudgeReplaced judges what the output holds (#762): a finding that
// judges a leaf's value (its type, range, length, pattern or fraction
// digits), made by a check that saw one value, about a field that a later
// save replaced with another, is about a value the output doesn't hold.
// It is dropped when the value the output holds is valid, and otherwise
// replaced by what the same check finds about that value, at the line
// that captured it, or at none (relocate then applies the line rule). A
// re-judged finding another check already makes about the held value is
// dropped as its copy, and so is every re-judged finding when a check of
// the records saw the held value (its own findings stand): the held value
// is reported by the check that judged it, never left unreported.
func (r *Runtime) rejudgeReplaced(w *yangWrites) {
	if r.yangValidator == nil {
		return
	}
	type key struct {
		node         uintptr
		field, value string
		msg          string
	}
	keyOf := func(e *yang.ValidationError, node map[string]interface{}, v interface{}) key {
		return key{mapID(node), e.Field, fmt.Sprintf("%#v", v), inItemRe.ReplaceAllString(e.Message, "")}
	}
	type replaced struct {
		res  *yang.ValidationResult
		e    *yang.ValidationError
		node map[string]interface{}
		cur  interface{}
	}
	var found []replaced
	for _, res := range r.validationResults {
		if res == nil {
			continue
		}
		for _, e := range res.Errors {
			if node, cur, ok := r.replacedValue(e); ok {
				found = append(found, replaced{res, e, node, cur})
			}
		}
	}
	if len(found) == 0 {
		return
	}
	// The findings about values the output holds, to find copies by.
	old := map[*yang.ValidationError]bool{}
	for _, f := range found {
		old[f.e] = true
	}
	held := map[key]bool{}
	for _, res := range r.validationResults {
		if res == nil {
			continue
		}
		for _, e := range res.Errors {
			if old[e] || e.Field == "" || e.Holder() == nil {
				continue
			}
			if v, ok := e.CheckedValue(); ok {
				held[keyOf(e, r.canonOf(e.Holder()), v)] = true
			}
		}
	}
	news := map[*yang.ValidationError][]*yang.ValidationError{}
	for _, f := range found {
		var keep []*yang.ValidationError
		if w != nil && w.seenField(f.node, f.e.Field, f.e.NodeID()) {
			// A check saw the held value (the bound group that wrote
			// it, or a check after the write): its findings are the
			// held value's, filed under the group that wrote it; a
			// re-judged copy would blame this check's group.
			news[f.e] = nil
			continue
		}
		for _, n := range r.yangValidator.Rejudge(f.e, f.cur) {
			k := keyOf(n, f.node, f.cur)
			if held[k] {
				continue // another check reports the held value so
			}
			held[k] = true
			if w != nil {
				if wr := w.last(f.node, f.e.Field); wr != nil {
					if pos, ok := wr.position(f.e.Field, f.cur); ok {
						n.Input, n.Line, n.Column = pos.Input, pos.Line, pos.Column
					}
				}
			}
			keep = append(keep, n)
		}
		news[f.e] = keep
	}
	for _, res := range r.validationResults {
		if res == nil {
			continue
		}
		n := len(res.Errors)
		var out []*yang.ValidationError
		for _, e := range res.Errors {
			if repl, ok := news[e]; ok {
				out = append(out, repl...)
				continue
			}
			out = append(out, e)
		}
		res.Errors = slices.Clip(out)
		if n > 0 && len(res.Errors) == 0 {
			res.Valid = true
		}
	}
}

// replacedValue reports whether e judges a leaf's value that the output
// no longer holds: the field's node, as the output has it, holds cur in
// its place. A path key, which the output holds as a key, not in the
// node, is not such a value.
func (r *Runtime) replacedValue(e *yang.ValidationError) (map[string]interface{}, interface{}, bool) {
	if !e.IsValueCheck() || e.Field == "" || e.Holder() == nil {
		return nil, nil, false
	}
	v, ok := e.CheckedValue()
	if !ok {
		return nil, nil, false
	}
	holder := e.Holder()
	if r.isPathVar(holder, e.Field) {
		return nil, nil, false
	}
	node := r.canonOf(holder)
	cur, ok := node[e.Field]
	if !ok || !isScalarValue(cur) || fmt.Sprintf("%#v", cur) == fmt.Sprintf("%#v", v) {
		return nil, nil, false
	}
	return node, cur, true
}
