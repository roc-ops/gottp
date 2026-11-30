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
	// conditional holds the children that exist only under a condition
	// the validator doesn't evaluate: a when or if-feature on the node
	// itself, or on the uses or augment that adds it (see conditional).
	conditional map[string]bool
	// keys holds the key leaves of a list entry (RFC 7950 7.8.2).
	keys []string
	// absent is what is missing when the entry is a non-presence
	// container whose parent exists but that the data doesn't hold.
	absent []requirement
}

// requirement is a node that must exist under an absent non-presence
// container: path is its parent's path relative to the container's parent
// ("/c" or "/c/d"), field the node's name and msg the error.
type requirement struct {
	path, field, msg string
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
		if v.conditional(entry, name) {
			if ei.conditional == nil {
				ei.conditional = map[string]bool{}
			}
			ei.conditional[name] = true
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
		if v.conditional(container, name) {
			continue
		}
		p := v.props(child)
		switch {
		case child.IsChoice():
			if p.mandatory {
				reqs = append(reqs, requirement{prefix, name, missingChoiceMessage(child)})
			}
		case child.IsCase():
		case v.nonPresence(child):
			reqs = append(reqs, v.absentRequirements(child, prefix+"/"+name)...)
		case child.ListAttr != nil:
			if p.min > 0 {
				reqs = append(reqs, requirement{prefix, name, countMessage(name, 0, "fewer", "min-elements", p.min)})
			}
		case p.mandatory:
			reqs = append(reqs, requirement{prefix, name, fmt.Sprintf("Required field '%s' is missing", name)})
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

// nonPresence reports whether entry is a container without a presence
// statement (RFC 7950 7.5.1), after the refines that apply to it.
func (v *Validator) nonPresence(entry *yang.Entry) bool {
	return entry.IsContainer() && !v.props(entry).presence
}

// conditional reports whether the child name of parent exists only under
// a condition: a when or if-feature on the node itself, on a uses or an
// augment that adds it to parent (directly, or through a uses inside a
// grouping or an augment), or from a refine. gottp evaluates neither when
// nor if-feature, so whether such a node exists, and with it whether its
// mandatory nodes and min-elements apply, is not known. A node a refine
// applies to that the validator can't apply (props.skip) counts as
// conditional too, so nothing is required of it.
func (v *Validator) conditional(parent *yang.Entry, name string) bool {
	child := parent.Dir[name]
	if child == nil {
		return false
	}
	if p := v.props(child); p.cond || p.skip {
		return true
	}
	return hasCondition(child.Node) || addedConditionally(parent, name, 0)
}

// addedConditionally reports whether a uses or augment of holder that adds
// name carries a when or if-feature.
func addedConditionally(holder *yang.Entry, name string, depth int) bool {
	if holder == nil || depth > 32 {
		return false
	}
	for _, u := range holder.Uses {
		if u == nil || u.Grouping == nil || u.Grouping.Dir[name] == nil {
			continue
		}
		if (u.Uses != nil && hasCondition(u.Uses)) || addedConditionally(u.Grouping, name, depth+1) {
			return true
		}
	}
	for _, a := range holder.Augmented {
		if a == nil || a.Dir[name] == nil {
			continue
		}
		if hasCondition(a.Node) || addedConditionally(a, name, depth+1) {
			return true
		}
	}
	return false
}

// hasCondition reports whether node has a when or if-feature substatement.
func hasCondition(node yang.Node) bool {
	if node == nil {
		return false
	}
	st := node.Statement()
	if st == nil {
		return false
	}
	for _, s := range st.SubStatements() {
		if s.Keyword == "when" || s.Keyword == "if-feature" {
			return true
		}
	}
	return false
}
