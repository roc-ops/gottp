package yang

import (
	"fmt"
	"sort"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// entryInfo is what the validator derives once from a schema entry and
// reuses for every record validated against it.
type entryInfo struct {
	// names is the entry's Dir keys, sorted, so errors come in a stable
	// order.
	names []string
	// conds holds the conditions of the children that exist only under
	// one: a when or if-feature on the node itself, or on the uses,
	// augment, choice or case that adds it (see conditions.go).
	conds map[string]*condSet
	// condsBelow is set when a node under the entry (at any depth) has
	// conditions or must statements, so its data nodes are needed to
	// evaluate them.
	condsBelow bool
	// keys holds the key leaves of a list entry (RFC 7950 7.8.2).
	keys []string
	// unique holds a list entry's key and unique constraints.
	unique []uniqueConstraint
	// absent is what is missing when the entry is a non-presence
	// container whose parent exists but that the data doesn't hold.
	absent []requirement
}

// requirement is a node that must exist under an absent non-presence
// container: path is its parent's path relative to the container's parent
// ("/c" or "/c/d"), field the node's name and msg the error (empty for a
// mandatory leaf, whose message names its path: requiredMessage).
// readOnly is set for a node under config false, which configuration data
// doesn't hold (RecordOptions.Config).
type requirement struct {
	path, field, msg string
	readOnly         bool
	// count is set on a list's or leaf-list's min-elements.
	count bool
}

// info returns entry's entryInfo, computing it on first use.
func (v *Validator) info(entry *yang.Entry) *entryInfo {
	if ei, ok := v.infos.Load(entry); ok {
		return ei.(*entryInfo)
	}
	ei := &entryInfo{names: make([]string, 0, len(entry.Dir))}
	for name := range entry.Dir {
		ei.names = append(ei.names, name)
	}
	sort.Strings(ei.names)
	for _, name := range ei.names {
		if cs := v.conditionsOf(entry, name); cs != nil {
			if ei.conds == nil {
				ei.conds = map[string]*condSet{}
			}
			ei.conds[name] = cs
		}
	}
	ei.condsBelow = len(ei.conds) > 0
	for _, name := range ei.names {
		if ei.condsBelow {
			break
		}
		child := entry.Dir[name]
		ei.condsBelow = v.props(child).hasMusts()
		if !ei.condsBelow && child.Dir != nil && child != entry {
			ei.condsBelow = v.condsBelow(child, 0)
		}
	}
	if entry.IsList() && entry.Key != "" {
		for _, k := range strings.Fields(entry.Key) {
			if _, name, ok := strings.Cut(k, ":"); ok {
				k = name
			}
			ei.keys = append(ei.keys, k)
		}
	}
	if entry.IsList() {
		ei.unique = v.listConstraints(entry, ei.keys)
	}
	if v.nonPresence(entry) {
		ei.absent = v.absentRequirements(entry, "/"+entry.Name)
	}
	actual, _ := v.infos.LoadOrStore(entry, ei)
	return actual.(*entryInfo)
}

// absentRequirements lists the nodes that must exist under container,
// which is absent while its parent exists, so a non-presence container
// that exists too (RFC 7950 7.5.1): its mandatory leaves and choices
// (7.6.5, 7.9.4), its lists and leaf-lists with min-elements (7.7.5), and
// those of the non-presence containers under it. A node under a when or
// if-feature is left out, as are presence containers, lists and cases,
// which may be absent. prefix is container's path from its parent.
func (v *Validator) absentRequirements(container *yang.Entry, prefix string) []requirement {
	var reqs []requirement
	ei := &entryInfo{}
	for name := range container.Dir {
		ei.names = append(ei.names, name)
	}
	sort.Strings(ei.names)
	for _, name := range ei.names {
		child := container.Dir[name]
		if v.conditionsOf(container, name) != nil {
			continue
		}
		p := v.props(child)
		switch {
		case child.IsChoice():
			if p.mandatory {
				reqs = append(reqs, requirement{prefix, name, missingChoiceMessage(child), child.ReadOnly(), false})
			}
		case child.IsCase():
		case v.nonPresence(child):
			reqs = append(reqs, v.absentRequirements(child, prefix+"/"+name)...)
		case child.ListAttr != nil:
			if p.min > 0 {
				reqs = append(reqs, requirement{prefix, name, countMessage(name, 0, "fewer", "min-elements", p.min), child.ReadOnly(), true})
			}
		case p.mandatory:
			reqs = append(reqs, requirement{prefix, name, "", child.ReadOnly(), false})
		}
	}
	return reqs
}

func missingChoiceMessage(choice *yang.Entry) string {
	var cases []string
	for name := range choice.Dir {
		cases = append(cases, name)
	}
	sort.Strings(cases)
	return fmt.Sprintf("Required choice '%s' is missing: no node from any of its cases (%s) is present",
		choice.Name, strings.Join(cases, ", "))
}

func countMessage(name string, n int, cmp, stmt string, limit uint64) string {
	entries := "entries"
	if n == 1 {
		entries = "entry"
	}
	return fmt.Sprintf("Field '%s' has %d %s, %s than %s %d", name, n, entries, cmp, stmt, limit)
}

// atLeastMessage is countMessage for more than max-elements where only a
// lower bound is known: n entries are objects, and others aren't, so they
// can't be counted (#776 review).
func atLeastMessage(name string, n int, limit uint64) string {
	return fmt.Sprintf("Field '%s' has at least %d entries, more than max-elements %d", name, n, limit)
}

// nonPresence reports whether entry is a container without a presence
// statement (RFC 7950 7.5.1), after the refines that apply to it.
func (v *Validator) nonPresence(entry *yang.Entry) bool {
	return entry.IsContainer() && !v.props(entry).presence
}

// condsBelow reports whether entry or a node under it has children with
// conditions or must statements. It doesn't use info, which calls it, to keep the recursion
// out of the cache.
func (v *Validator) condsBelow(entry *yang.Entry, depth int) bool {
	if depth > 64 {
		return true
	}
	for name, child := range entry.Dir {
		if v.conditionsOf(entry, name) != nil || v.props(child).hasMusts() {
			return true
		}
		if child.Dir != nil && v.condsBelow(child, depth+1) {
			return true
		}
	}
	return false
}
