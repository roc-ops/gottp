package keyorder

import (
	"reflect"
	"testing"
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
	if len(tb.parents) != 1 {
		t.Errorf("parents %d", len(tb.parents))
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
