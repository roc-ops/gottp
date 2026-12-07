package compiled

import "github.com/roc-ops/gottp/internal/compiler"

// yangMerges holds, per group, the maps in the results a "**" path merged
// the group's records into, each with the smRecord of the first record
// merged there (nil when source maps are off). YANG validates such a map,
// as saved, in place of the records merged into it: the merge keeps the
// first value of each field, so a value it dropped is not in the results
// and isn't judged, and every value it kept is (#704).
type yangMerges map[*compiler.CompiledGroup]mapTable[*smRecord]

// add notes that a record of g, whose smRecord is smr, merged into into.
// The first time it returns into and true: YANG validates into in the
// record's place. After that it returns false, into being validated
// already; smr then locates the fields whose values the record put there
// (smRecord.position).
func (ms *yangMerges) add(g *compiler.CompiledGroup, into map[string]interface{}, smr *smRecord) (map[string]interface{}, bool) {
	if *ms == nil {
		*ms = yangMerges{}
	}
	t := (*ms)[g]
	if first, seen := t.get(into); seen {
		if first != nil && smr != nil {
			first.merged = append(first.merged, smr)
		}
		return nil, false
	}
	t.set(into, smr)
	(*ms)[g] = t
	return into, true
}
