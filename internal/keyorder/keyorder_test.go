package keyorder

import (
	"reflect"
	"sync"
	"testing"
	"time"
)

func keys(t *Table, m map[string]interface{}) []string { return t.Keys(m) }

func TestKeys(t *testing.T) {
	tb := New()
	m := map[string]interface{}{"ip": 1, "mask": 2, "interface": 3}
	if got := keys(tb, m); !reflect.DeepEqual(got, []string{"interface", "ip", "mask"}) {
		t.Errorf("unknown map: %v", got)
	}
	tb.Set(m, []string{"ip", "mask", "interface", "gone"})
	if got := keys(tb, m); !reflect.DeepEqual(got, []string{"ip", "mask", "interface"}) {
		t.Errorf("recorded: %v", got)
	}
	// Keys added without Add come after the recorded ones, sorted; a
	// recorded key the map lost is skipped.
	m["z"], m["a"] = 0, 0
	delete(m, "mask")
	if got := keys(tb, m); !reflect.DeepEqual(got, []string{"ip", "interface", "a", "z"}) {
		t.Errorf("changed map: %v", got)
	}
	var nilTable *Table
	if got := keys(nilTable, m); !reflect.DeepEqual(got, []string{"a", "interface", "ip", "z"}) {
		t.Errorf("nil table: %v", got)
	}
}

func TestAddUpdateSettleCarry(t *testing.T) {
	tb := New()
	shared := []string{"b", "a"}
	m1 := map[string]interface{}{"b": 1, "a": 2}
	m2 := map[string]interface{}{"b": 1, "a": 2}
	tb.Set(m1, shared)
	tb.Set(m2, shared)
	tb.Add(m1, "c")
	m1["c"] = 3
	if got := keys(tb, m1); !reflect.DeepEqual(got, []string{"b", "a", "c"}) {
		t.Errorf("Add: %v", got)
	}
	if got := keys(tb, m2); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Errorf("Add changed a map sharing the order: %v", got)
	}
	dst := map[string]interface{}{"x": 0}
	tb.Update(dst, m1)
	for k, v := range m1 {
		dst[k] = v
	}
	if got := keys(tb, dst); !reflect.DeepEqual(got, []string{"x", "b", "a", "c"}) {
		t.Errorf("Update: %v", got)
	}
	// Settle fixes keys added since, so later ones go after them.
	m2["z"], m2["y"] = 0, 0
	tb.Settle(m2)
	tb.Add(m2, "q")
	m2["q"] = 0
	if got := keys(tb, m2); !reflect.DeepEqual(got, []string{"b", "a", "y", "z", "q"}) {
		t.Errorf("Settle: %v", got)
	}
	// Carry gives a new map its source's order.
	out := map[string]interface{}{"a": 1, "b": 2, "n": 3}
	tb.Carry(out, m1)
	if got := keys(tb, out); !reflect.DeepEqual(got, []string{"b", "a", "n"}) {
		t.Errorf("Carry: %v", got)
	}
}

func TestParentsCopyDeepForget(t *testing.T) {
	static := New()
	inner := map[string]interface{}{"z": 1, "a": 2}
	outer := map[string]interface{}{"k": inner, "b": []interface{}{inner}}
	static.Set(inner, []string{"z", "a"})
	static.Set(outer, []string{"k", "b"})
	tb := New()
	tb.AddParent(static)
	tb.AddParent(static)
	if len(tb.s.parents) != 1 {
		t.Errorf("parents %d", len(tb.s.parents))
	}
	if got := keys(tb, inner); !reflect.DeepEqual(got, []string{"z", "a"}) {
		t.Errorf("parent's order: %v", got)
	}
	cp := map[string]interface{}{"k": map[string]interface{}{"z": 1, "a": 2}, "b": []interface{}{map[string]interface{}{"z": 1, "a": 2}}}
	tb.CarryDeep(cp, outer)
	if got := keys(tb, cp["b"].([]interface{})[0].(map[string]interface{})); !reflect.DeepEqual(got, []string{"z", "a"}) {
		t.Errorf("CarryDeep: %v", got)
	}
	keep := cp["k"].(map[string]interface{})
	tb.ForgetAll(cp, func(m map[string]interface{}) bool { return id(m) == id(keep) })
	if tb.Len() != 1 || !tb.Has(keep) {
		t.Errorf("ForgetAll with keep left %d", tb.Len())
	}
	tb.ForgetAll(cp, nil)
	if tb.Len() != 0 {
		t.Errorf("ForgetAll left %d", tb.Len())
	}
	// Adding to a map the parent holds starts from the parent's order.
	tb.Add(inner, "m")
	inner["m"] = 0
	if got := keys(tb, inner); !reflect.DeepEqual(got, []string{"z", "a", "m"}) {
		t.Errorf("Add over parent: %v", got)
	}
	if got := static.Recorded(inner); !reflect.DeepEqual(got, []string{"z", "a"}) {
		t.Errorf("parent changed: %v", got)
	}
}

func TestSessionSweep(t *testing.T) {
	tb := New()
	old := map[string]interface{}{"b": 1, "a": 2}
	tb.Set(old, []string{"b", "a"})
	sess := tb.Session()
	if !sess.InSession() || tb.InSession() || !sess.SameTable(tb) {
		t.Fatal("session flags")
	}
	// Recording a map the table held logs nothing.
	sess.Set(old, []string{"a", "b"})
	in := map[string]interface{}{"y": 1, "x": 2}
	out := map[string]interface{}{"z": in, "q": 1}
	dead := map[string]interface{}{"d": 1, "c": 2}
	shared := map[string]interface{}{"s": map[string]interface{}{"u": 1, "t": 2}, "r": 1}
	sess.Set(in, []string{"y", "x"})
	sess.Set(out, []string{"z", "q"})
	sess.Set(dead, []string{"d", "c"})
	sess.Set(shared, []string{"s", "r"})
	sess.Set(shared["s"].(map[string]interface{}), []string{"u", "t"})
	sess.Add(dead, "e") // logged once
	if got := sess.Logged(); got != 5 {
		t.Fatalf("logged %d, want 5", got)
	}
	n := sess.Sweep(func(m map[string]interface{}) bool { return id(m) == id(shared) }, []interface{}{out})
	if n != 1 || tb.Has(dead) || !tb.Has(in) || !tb.Has(out) || !tb.Has(old) || !tb.Has(shared["s"].(map[string]interface{})) {
		t.Errorf("Sweep dropped %d; dead %v in %v out %v old %v", n, tb.Has(dead), tb.Has(in), tb.Has(out), tb.Has(old))
	}
	// The maps live from roots stay logged; those keep kept don't.
	if got := sess.Logged(); got != 2 {
		t.Errorf("logged %d after Sweep, want 2 (in, out)", got)
	}
	if n := sess.Sweep(nil, out); n != 0 || !tb.Has(in) {
		t.Errorf("second Sweep dropped %d", n)
	}
	if n := sess.Sweep(nil); n != 2 || tb.Has(in) || !tb.Has(shared) {
		t.Errorf("Sweep without roots dropped %d", n)
	}
	// Another session's maps are not this one's.
	other := tb.Session()
	mine := map[string]interface{}{"m": 1}
	theirs := map[string]interface{}{"o": 1}
	sess.Set(mine, []string{"m"})
	other.Set(theirs, []string{"o"})
	sess.Sweep(nil)
	if tb.Has(mine) || !tb.Has(theirs) {
		t.Errorf("Sweep crossed sessions: mine %v theirs %v", tb.Has(mine), tb.Has(theirs))
	}
	// Persist keeps what was logged.
	other.Persist()
	other.Sweep(nil)
	if !tb.Has(theirs) {
		t.Errorf("Persist")
	}
	tb.Set(in, []string{"y", "x"})
	if n := tb.Retain(out); n == 0 || tb.Has(theirs) || !tb.Has(in) {
		t.Errorf("Retain dropped %d", n)
	}
}

// TestConcurrentSessions records into one table from several goroutines
// while others read it (go test -race).
func TestConcurrentSessions(t *testing.T) {
	tb := New()
	static := New()
	sm := map[string]interface{}{"b": 1, "a": 2}
	static.Set(sm, []string{"b", "a"})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sess := tb.Session()
			sess.AddParent(static)
			var keep []interface{}
			for i := 0; i < 200; i++ {
				m := map[string]interface{}{"y": 1, "x": 2}
				sess.Set(m, []string{"y", "x"})
				sess.Add(m, "w")
				m["w"] = 3
				c := map[string]interface{}{"y": 1, "x": 2, "w": 3}
				sess.Carry(c, m)
				sess.CarryDeep([]interface{}{map[string]interface{}{"b": 1, "a": 2}}, []interface{}{sm})
				if got := tb.Keys(m); !reflect.DeepEqual(got, []string{"y", "x", "w"}) {
					t.Errorf("Keys %v", got)
					return
				}
				_ = tb.Len()
				if i%2 == 0 {
					keep = append(keep, m)
				}
				if i%50 == 49 {
					sess.Sweep(nil, keep...)
				}
			}
		}()
	}
	wg.Wait()
}

// Tables that are each other's parents (the Python-style API's
// templates') record concurrently without waiting on each other.
func TestMutualParentsConcurrent(t *testing.T) {
	a, b := New(), New()
	a.SetParents(a, b)
	b.SetParents(a, b)
	ma := map[string]interface{}{"y": 1, "x": 2}
	mb := map[string]interface{}{"q": 1, "p": 2}
	a.Set(ma, []string{"y", "x"})
	b.Set(mb, []string{"q", "p"})
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				t1, other := a, mb
				if g%2 == 1 {
					t1, other = b, ma
				}
				for i := 0; i < 2000; i++ {
					c := map[string]interface{}{}
					for k, v := range other {
						c[k] = v
					}
					t1.Carry(c, other)
					t1.CarryDeep([]interface{}{c}, []interface{}{other})
					t1.Settle(c)
					t1.Add(c, "z")
					_ = t1.Keys(other)
				}
			}(g)
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("tables that are each other's parents deadlocked")
	}
}

// Knows trusts an order that was recorded, not one made up of sorted
// keys for want of it.
func TestKnows(t *testing.T) {
	tb := New()
	one := map[string]interface{}{"a": 1}
	if !tb.Knows(one) || !(*Table)(nil).Knows(one) {
		t.Error("a map of one key has its order")
	}
	set := map[string]interface{}{"b": 1, "a": 2}
	if tb.Knows(set) {
		t.Error("an unrecorded map is known")
	}
	tb.Set(set, []string{"b", "a"})
	if !tb.Knows(set) {
		t.Error("a recorded map isn't known")
	}
	set["c"] = 3
	if tb.Knows(set) {
		t.Error("a key added without recording it is known")
	}
	tb.Add(set, "d")
	set["d"] = 4
	if tb.Knows(set) {
		t.Error("c's place is known")
	}
	added := map[string]interface{}{"y": 1, "x": 2}
	tb.Add(added, "z") // y and x sorted, for want of their order
	added["z"] = 3
	if tb.Knows(added) {
		t.Error("an order with sorted keys is known")
	}
	cp := map[string]interface{}{"y": 1, "x": 2, "z": 3}
	tb.Carry(cp, added)
	if tb.Knows(cp) {
		t.Error("a copy of a guessed order is known")
	}
	dst := map[string]interface{}{"k": 1}
	tb.Set(dst, []string{"k"})
	tb.Update(dst, map[string]interface{}{"q": 1, "p": 2})
	dst["q"], dst["p"] = 1, 2
	if tb.Knows(dst) {
		t.Error("an update from an unknown dict is known")
	}
	src := map[string]interface{}{"q": 1, "p": 2}
	tb.Set(src, []string{"q", "p"})
	dst2 := map[string]interface{}{"k": 1}
	tb.Set(dst2, []string{"k"})
	tb.Update(dst2, src)
	dst2["q"], dst2["p"] = 1, 2
	if !tb.Knows(dst2) {
		t.Error("an update from a known dict isn't known")
	}
}
