package keyorder

import (
	"math/rand"
	"slices"
	"testing"
)

// UpdateMissing records what Update(src, dst) then Update(dst, src) do to
// dst (#725): the same keys in the same order, and the same Knows, for
// every state the two maps' orders can be in.
func TestUpdateMissingMatchesTwoUpdates(t *testing.T) {
	alpha := []string{"a", "b", "c", "d", "e", "f"}
	rng := rand.New(rand.NewSource(725))
	type state struct {
		keys  []string // the map's keys
		kind  int      // how its order is recorded
		order []string // recorded order, for kinds that set one
	}
	pick := func() state {
		var keys []string
		for _, k := range alpha {
			if rng.Intn(2) == 0 {
				keys = append(keys, k)
			}
		}
		order := slices.Clone(keys)
		rng.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
		s := state{keys: keys, kind: rng.Intn(6), order: order}
		switch s.kind {
		case 2: // a key left unrecorded
			if len(s.order) > 0 {
				s.order = s.order[1:]
			}
		case 3: // a stale key the map doesn't hold
			s.order = append(s.order, alpha[rng.Intn(len(alpha))])
		}
		return s
	}
	build := func(tb, parent *Table, s state) map[string]interface{} {
		m := map[string]interface{}{}
		for i, k := range s.keys {
			m[k] = i
		}
		switch s.kind {
		case 1, 2, 3:
			tb.Set(m, s.order)
		case 4: // guessed: keys added to a map the table didn't know
			if len(s.keys) > 0 {
				last := s.keys[len(s.keys)-1]
				delete(m, last)
				tb.Add(m, last)
				m[last] = 0
			}
		case 5:
			parent.Set(m, s.order)
		}
		return m
	}
	for n := 0; n < 20000; n++ {
		ds, ss := pick(), pick()
		run := func(merge func(tb *Table, dst, src map[string]interface{})) ([]string, bool, bool) {
			parent := New()
			tb := New()
			tb.AddParent(parent)
			dst := build(tb, parent, ds)
			src := build(tb, parent, ss)
			dstKnew := tb.Knows(dst)
			merge(tb, dst, src)
			return slices.Clone(tb.Keys(dst)), tb.Knows(dst), dstKnew
		}
		wantKeys, wantKnows, knew := run(func(tb *Table, dst, src map[string]interface{}) {
			tb.Update(src, dst)
			for k, v := range dst {
				src[k] = v
			}
			tb.Update(dst, src)
			for k, v := range src {
				dst[k] = v
			}
		})
		gotKeys, gotKnows, _ := run(func(tb *Table, dst, src map[string]interface{}) {
			tb.UpdateMissing(dst, src)
			for k, v := range src {
				if _, ok := dst[k]; !ok {
					dst[k] = v
				}
			}
		})
		if !slices.Equal(gotKeys, wantKeys) {
			t.Fatalf("dst %+v, src %+v: keys %v, want %v", ds, ss, gotKeys, wantKeys)
		}
		// The documented difference: a dst not known before stays not known.
		if knew && gotKnows != wantKnows {
			t.Fatalf("dst %+v, src %+v: Knows %v, want %v", ds, ss, gotKnows, wantKnows)
		}
		if !knew && gotKnows {
			t.Fatalf("dst %+v, src %+v: an unknown dst became known", ds, ss)
		}
	}
}
