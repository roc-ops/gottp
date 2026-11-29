package compiled

import (
	"math/big"
	"reflect"
	"testing"
	"time"
)

func rec(kv ...interface{}) map[string]interface{} {
	m := make(map[string]interface{})
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

// deepCopy copies dicts and lists, as a Starlark macro's return does.
func deepCopy(v interface{}) interface{} {
	_, c := snapshotValue(v)
	return c
}

func TestMatchList(t *testing.T) {
	a := rec("ip", "1")
	b := rec("ip", "2")
	c := rec("ip", "3")
	withOpts := rec("ip", "4", "opts", []interface{}{rec("o", "x"), rec("o", "y")})
	cases := []struct {
		name   string
		before []interface{}
		after  func(old []interface{}) []interface{}
		want   []int
	}{
		{"unchanged copies", []interface{}{a, b, c},
			func(o []interface{}) []interface{} { return deepCopy(o).([]interface{}) }, []int{0, 1, 2}},
		{"unchanged with duplicates pairs by place", []interface{}{a, deepCopy(a), b},
			func(o []interface{}) []interface{} { return deepCopy(o).([]interface{}) }, []int{0, 1, 2}},
		{"reversed", []interface{}{a, b, c},
			func(o []interface{}) []interface{} {
				return []interface{}{deepCopy(c), deepCopy(b), deepCopy(a)}
			}, []int{2, 1, 0}},
		{"reordered duplicates are ambiguous", []interface{}{a, deepCopy(a), b},
			func(o []interface{}) []interface{} {
				return []interface{}{deepCopy(b), deepCopy(a), deepCopy(a)}
			}, []int{-1, -1, 0}},
		{"filtered", []interface{}{a, b, c},
			func(o []interface{}) []interface{} { return []interface{}{deepCopy(c), deepCopy(a)} }, []int{1, -1, 0}},
		{"edited own field", []interface{}{a, b},
			func(o []interface{}) []interface{} {
				return []interface{}{rec("ip", "9"), deepCopy(a)}
			}, []int{1, -1}},
		{"identity kept", []interface{}{a, b},
			func(o []interface{}) []interface{} { return []interface{}{b, deepCopy(a)} }, []int{1, 0}},
		{"nested list reordered matches on own fields", []interface{}{a, withOpts},
			func(o []interface{}) []interface{} {
				w := deepCopy(withOpts).(map[string]interface{})
				opts := w["opts"].([]interface{})
				w["opts"] = []interface{}{opts[1], opts[0]}
				return []interface{}{w, deepCopy(a)}
			}, []int{1, 0}},
		{"types differ", []interface{}{rec("n", 1), rec("n", int64(1)), rec("n", 1.0), rec("n", big.NewInt(1))},
			func(o []interface{}) []interface{} {
				return []interface{}{rec("n", big.NewInt(1)), rec("n", 1.0), rec("n", int64(1)), rec("n", 1)}
			}, []int{3, 2, 1, 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := snapshotShape(tc.before)
			// The shape's identities are the originals'.
			for i, e := range tc.before {
				if m, ok := e.(map[string]interface{}); ok {
					s.elems[i].id = mapID(m)
				}
			}
			got := matchList(s.elems, tc.after(tc.before))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestMatchListManyDuplicates checks that many equal elements, reordered,
// stay unpaired without a quadratic scan.
func TestMatchListManyDuplicates(t *testing.T) {
	const n = 20000
	before := make([]interface{}, n)
	for i := range before {
		before[i] = rec("ip", "1.1.1.1")
	}
	before[0] = rec("ip", "first")
	s := snapshotShape(before)
	after := deepCopy(before).([]interface{})
	after[0], after[n-1] = after[n-1], after[0]
	start := time.Now()
	got := matchList(s.elems, after)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("matchList of %d duplicates took %v", n, d)
	}
	if got[0] != n-1 {
		t.Errorf("unique element: got %d, want %d", got[0], n-1)
	}
	for i := 1; i < n; i++ {
		if got[i] != -1 {
			t.Fatalf("duplicate %d paired with %d", i, got[i])
		}
	}
}
