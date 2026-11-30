package compiled

import (
	"runtime"
	"testing"
)

// The tests here check the side tables keyed by a dict's address (#421).
// Each records an entry for a dict and then drops the dict, collects
// garbage, and makes new dicts, which are likely to get the freed
// dict's memory; none of them may take the entry.

// reuseRounds is how many times a test drops a dict and makes new ones.
const reuseRounds = 50

// heapDict is a new one-key dict on the heap, as a parse's records are
// (a dict that doesn't escape may live on the stack, where no other dict
// gets its memory).
//
//go:noinline
func heapDict(k string, v int) map[string]interface{} {
	return map[string]interface{}{k: v}
}

// freshDicts makes n new one-key dicts after collecting garbage: enough
// that the allocator moves on to the spans the collection freed memory in.
func freshDicts(n int) []map[string]interface{} {
	runtime.GC()
	out := make([]map[string]interface{}, n)
	for i := range out {
		out[i] = heapDict("fresh", i)
	}
	return out
}

func TestMapTableSurvivesMemoryReuse(t *testing.T) {
	var tab mapTable[int]
	for round := 0; round < reuseRounds; round++ {
		func() {
			m := heapDict("round", round)
			tab.set(m, round+1)
		}()
		for _, m := range freshDicts(512) {
			if v, ok := tab.get(m); ok {
				t.Fatalf("round %d: a new dict took the entry %d of a dropped one", round, v)
			}
		}
	}
	if len(tab) != reuseRounds {
		t.Fatalf("the table has %d entries, want %d", len(tab), reuseRounds)
	}
}

// TestSourceMapOwnersSurviveMemoryReuse: a new map must not take the
// owner of a record map recorded before it.
func TestSourceMapOwnersSurviveMemoryReuse(t *testing.T) {
	obs := newSMObserver()
	for round := 0; round < reuseRounds; round++ {
		func() {
			obs.owners.set(heapDict("round", round), &smRecord{rel: "r"})
		}()
		for _, m := range freshDicts(512) {
			if owner := obs.owners.at(m); owner != nil {
				t.Fatalf("round %d: a new map took a dropped record's owner", round)
			}
		}
	}
}

// TestPathValuesSurviveMemoryReuse: the path values noted for a record
// the parse drops must not be restored into a later record.
func TestPathValuesSurviveMemoryReuse(t *testing.T) {
	var pv pathValues
	for round := 0; round < reuseRounds; round++ {
		func() {
			m := heapDict("round", round)
			pv.note(m, map[string]interface{}{"name": round})
		}()
		for _, m := range freshDicts(512) {
			if got := pv.restore(m); len(got) != 1 {
				t.Fatalf("round %d: a new record was restored as %v", round, got)
			}
		}
	}
}

// TestYANGIncompleteSurvivesMemoryReuse: a record YANG validates must not
// be taken for an incomplete one recorded before it.
func TestYANGIncompleteSurvivesMemoryReuse(t *testing.T) {
	tr := &treeRun{}
	for round := 0; round < reuseRounds; round++ {
		func() {
			tr.yangIncomplete.set(heapDict("round", round), true)
		}()
		if tr.incomplete(freshDicts(512)) != nil {
			t.Fatalf("round %d: a new record is marked incomplete", round)
		}
	}
}

// TestMatchListSurvivesMemoryReuse: a dict a macro replaced, which only
// its shape remembers, must not pair with a new dict that got its memory.
func TestMatchListSurvivesMemoryReuse(t *testing.T) {
	for round := 0; round < reuseRounds; round++ {
		s := func() *smShape {
			return snapshotShape([]interface{}{heapDict("round", round)})
		}()
		after := make([]interface{}, 0, 8)
		for _, m := range freshDicts(512) {
			after = append(after, m)
		}
		if got := matchList(s.elems, after); got[0] != -1 {
			t.Fatalf("round %d: the dropped dict {round: %d} paired with %v", round, round, after[got[0]])
		}
	}
}

// TestCerberusCacheSurvivesMemoryReuse: a schema dict made during a parse
// must not get the cached schema of an earlier dict that had its memory.
func TestCerberusCacheSurvivesMemoryReuse(t *testing.T) {
	r := NewRuntime(compileForMacroTest(t, "<group name=\"g\">\nhostname {{ name }}\n</group>\n")).beginParse()
	doc := map[string]interface{}{"f": "text"}
	for round := 0; round < reuseRounds; round++ {
		for _, typ := range []string{"string", "integer"} {
			valid := func() bool {
				runtime.GC()
				schema := map[string]interface{}{"f": map[string]interface{}{"type": typ}}
				s, err := r.cerberusSchema("sch", schema, false)
				if err != nil {
					t.Fatal(err)
				}
				res, err := s.Validate(doc)
				if err != nil {
					t.Fatal(err)
				}
				return res.Valid
			}()
			if valid != (typ == "string") {
				t.Fatalf("round %d: {f: text} against {f: {type: %s}} is valid=%v", round, typ, valid)
			}
		}
	}
}
