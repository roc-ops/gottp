package match

import (
	"fmt"
	"reflect"
	"testing"
)

func sameMap(a, b interface{}) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

// Copy shares a copy of a list or dict inside the stable values (the
// template's StableSet or the parse's own), per scope, and copies any
// other value every time, so an edit made in place between two calls
// shows in the second copy (#293).
func TestSharedCopies(t *testing.T) {
	inner := map[string]interface{}{"z": 1}
	list := []interface{}{"a", "b"}
	vars := map[string]interface{}{"d": map[string]interface{}{"k": inner}, "l": list}
	template := NewStableSet(vars)
	t.Run("parse vars", func(t *testing.T) { testSharedCopies(t, NewSharedCopies(nil, vars), inner, list) })
	t.Run("template vars", func(t *testing.T) { testSharedCopies(t, NewSharedCopies(template), inner, list) })
	// The template's set serves every parse.
	t.Run("template vars again", func(t *testing.T) { testSharedCopies(t, NewSharedCopies(template), inner, list) })
}

func testSharedCopies(t *testing.T, s *SharedCopies, inner map[string]interface{}, list []interface{}) {

	a, b := s.Copy(nil, inner), s.Copy(nil, inner)
	if !sameMap(a, b) || sameMap(a, inner) {
		t.Errorf("a stable dict: copies %p and %p of %p, want one copy shared", a, b, inner)
	}
	if c := s.Copy("other", inner); sameMap(c, a) {
		t.Error("another scope got the nil scope's copy")
	}
	if x, y := s.Copy(nil, list), s.Copy(nil, list); fmt.Sprintf("%p", x) != fmt.Sprintf("%p", y) {
		t.Error("a stable list: two copies, want one shared")
	}

	// A value made during the parse is copied every time, and an edit in
	// place shows in the next copy.
	made := []interface{}{"x", "y"}
	first := s.Copy(nil, made).([]interface{})
	made[0] = "edited"
	second := s.Copy(nil, made).([]interface{})
	if first[0] != "x" || second[0] != "edited" {
		t.Errorf("a list edited in place: copies %v then %v, want [x y] then [edited y]", first, second)
	}
	m := map[string]interface{}{"k": 1}
	c1 := s.Copy(nil, m)
	m["k"] = 2
	if c2 := s.Copy(nil, m).(map[string]interface{}); sameMap(c1, c2) || c2["k"] != 2 {
		t.Errorf("a dict edited in place: second copy %v, want a new copy with k=2", c2)
	}

	// Share trusts its caller: a lookup table's value is shared per scope.
	table := map[string]interface{}{"r": 1}
	if x, y := s.Share(nil, table), s.Share(nil, table); !sameMap(x, y) || sameMap(x, table) {
		t.Error("Share: want one copy, never the table itself")
	}
	var nilS *SharedCopies
	if x, y := nilS.Copy(nil, inner), nilS.Share(nil, inner); sameMap(x, y) || sameMap(x, inner) {
		t.Error("a nil SharedCopies: want a new copy every time")
	}
}
