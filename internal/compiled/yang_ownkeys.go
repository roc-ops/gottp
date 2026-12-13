package compiled

import (
	"github.com/roc-ops/gottp/internal/compiler"
	"github.com/roc-ops/gottp/internal/yang"
)

// The checks after the save (yang_aftersave.go, yang_governed.go) judge
// the entries of a bound list as the output holds them. A dynamic segment
// at the list's own key takes its variable out of the record (#713): the
// entry holds its key only as its key in the output. Each such key is put
// back into a copy of the entry as the key leaf the path places it at,
// judged as the output key string (#744), as the records' own check
// (pathVarRecord) does: for the key segment of a list with one key
// (lim.{{ id }}, lim.{{ id }}** alike), and for each key segment of a
// list with several keys (two.{{ a }}.{{ c }} for key "a c", in the order
// of its key statement). A literal key segment is put back by the walker
// itself (RecordOptions.PathLits).

// ownKeySeg is a dynamic segment of a bound group's path at a key of the
// list the group binds: its index in the path, and the key leaf it fills.
type ownKeySeg struct {
	seg   int
	field string
}

// ownKeySegs is the dynamic segments of segs, the path of g bound to
// yangPath (formatters included, trailing '_'s dropped), at the bound
// list's own keys (yang.Validator.PathVarPlan, Own), in path order. Its
// last segment, one variable with no "*" formatter ("**" merges into the
// entry, and keys it) that the plan doesn't place, is the variable's own
// field when the node judges it (yang.Validator.PathVarChecked), as
// before #744. A segment with a "*" formatter makes a list at its key,
// not an entry, and is left out.
func (r *Runtime) ownKeySegs(g *compiler.CompiledGroup, segs []string, yangPath string) []ownKeySeg {
	if r.yangOwnKeys == nil {
		r.yangOwnKeys = map[*compiler.CompiledGroup][]ownKeySeg{}
	}
	if out, ok := r.yangOwnKeys[g]; ok {
		return out
	}
	var out []ownKeySeg
	pk := r.yangPathKeys[g]
	if pk == nil {
		pk = r.yangValidator.PathVarPlan(yangPath, segs)
	}
	for i, s := range segs {
		sub := wholeVarSegRe.FindStringSubmatch(s)
		if sub == nil || sub[2] == "*" {
			continue
		}
		for _, k := range pk[sub[1]] {
			if k.Own && k.Seg == i {
				out = append(out, ownKeySeg{seg: i, field: k.Leaf.Name})
			}
		}
	}
	if n := len(segs); n > 0 && (len(out) == 0 || out[len(out)-1].seg != n-1) {
		if sub := wholeVarSegRe.FindStringSubmatch(segs[n-1]); sub != nil && sub[2] != "*" && pk.KeyAt(sub[1], n-1) == "" && r.yangValidator.PathVarChecked(yangPath, sub[1]) {
			out = append(out, ownKeySeg{seg: n - 1, field: sub[1]})
		}
	}
	r.yangOwnKeys[g] = out
	return out
}

// ownKeyAt is an own key segment's key in the output (ownKeySeg): the key
// leaf it fills, the key, and the dict at that key (nil for the path's
// last segment, whose dicts are the entries themselves), whose maker
// captured it (keyPos).
type ownKeyAt struct {
	field, key string
	at         map[string]interface{}
}

// ownKeysAt is the keys the own key segments segs of a path of n
// segments take in the output, where keys[j] and dicts[j] are the key and
// the dict at it of the place's chain, counted from its end (the last
// segment's key is keys[len(keys)-1]), or nil when the chain is shorter.
func ownKeysAt(segs []ownKeySeg, n int, keys []string, dicts []map[string]interface{}) []ownKeyAt {
	if len(segs) == 0 || segs[len(segs)-1].seg != n-1 {
		return nil
	}
	out := make([]ownKeyAt, 0, len(segs))
	for _, s := range segs {
		j := len(keys) - (n - s.seg)
		if j < 0 {
			return nil
		}
		k := ownKeyAt{field: s.field, key: keys[j]}
		if s.seg < n-1 && j < len(dicts) {
			k.at = dicts[j]
		}
		out = append(out, k)
	}
	return out
}

// putBackKeys is entries, each with the keys of own put back as the key
// leaves it lacks, in a copy noted as standing for the entry (noteCanon).
// With yangPath "", the copy is noted as holding path values put back
// (yangRestored), which the walker reads as the key leaf's type and judges
// as the records' check judges them; else each key is put back read as
// the key leaf of the list yangPath names, a field of its own, noted in
// yangPutBack. held is called for each key leaf an entry holds itself,
// with the value it holds.
func (r *Runtime) putBackKeys(entries []map[string]interface{}, own []ownKeyAt, yangPath string, held func(e map[string]interface{}, k ownKeyAt, v interface{})) []map[string]interface{} {
	if len(own) == 0 {
		return entries
	}
	out := make([]map[string]interface{}, len(entries))
	var copies, of []map[string]interface{}
	for i, e := range entries {
		out[i] = e
		var added []string
		for _, k := range own {
			v, has := e[k.field]
			if has {
				if held != nil {
					held(e, k, v)
				}
				continue
			}
			if len(added) == 0 {
				c := make(map[string]interface{}, len(e)+len(own))
				for f, x := range e {
					c[f] = x
				}
				out[i] = c
			}
			if yangPath == "" {
				out[i][k.field] = k.key
			} else {
				out[i][k.field] = r.yangValidator.PathKeyValue(yangPath, k.field, k.key)
			}
			added = append(added, k.field)
		}
		if len(added) > 0 {
			if yangPath == "" {
				r.yangRestored.set(out[i], added)
			} else {
				r.yangPutBack.set(out[i], added)
			}
			copies, of = append(copies, out[i]), append(of, e)
		}
	}
	r.noteCanon(copies, of)
	return out
}

// keyPosAt is the line that captured key, the dynamic path key k of the
// entry e (the dict at k, for a key above the path's last segment), when
// its captured text is key, or no line.
func (r *Runtime) keyPosAt(e map[string]interface{}, k ownKeyAt) (yang.Position, bool) {
	if k.at != nil {
		e = k.at
	}
	return r.keyPos(e, k.key)
}

// ownKeyKinds is, for segs, the path of a group bound to the list
// yangPath (formatters included), whether each of its last segments that
// key that list's entry is dynamic (true) or literal (false), in path
// order: one per key (yang.Validator.PathPlan, Own, and OwnStarLit for a
// list with several keys), or nil.
func (r *Runtime) ownKeyKinds(segs []string, yangPath string) []bool {
	kind := r.ownKeyKindAt(segs, yangPath)
	n := len(segs)
	out := make([]bool, 0, len(kind))
	for i := n - len(kind); i < n; i++ {
		dyn, ok := kind[i]
		if !ok || i < 0 {
			return nil
		}
		out = append(out, dyn)
	}
	return out
}

// ownKeyKindAt is ownKeyKinds' kinds by segment, those of every
// segment the plan names, contiguous at the end or not.
func (r *Runtime) ownKeyKindAt(segs []string, yangPath string) map[int]bool {
	pk, lits := r.yangValidator.PathPlan(yangPath, segs)
	kind := map[int]bool{}
	for _, list := range pk {
		for _, k := range list {
			if k.Own {
				kind[k.Seg] = true
			}
		}
	}
	for _, l := range lits {
		if l.Own {
			kind[l.Seg] = false
		}
	}
	if len(r.yangValidator.ListKeys(yangPath)) > 1 {
		// The literal last key of a list with several keys, followed by
		// one '*' (two.1.x*, #794): it keys the entry too.
		if l, ok := r.yangValidator.OwnStarLit(yangPath, segs); ok {
			kind[l.Seg] = false
		}
	}
	return kind
}
