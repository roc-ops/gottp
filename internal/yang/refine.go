package yang

import (
	"math"
	"strconv"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// goyang (1.6.3) expands a uses into copies of its grouping's nodes but
// never applies the uses' refine statements (RFC 7950 7.13.2), so an
// entry keeps the properties its grouping gave it. The validator applies
// the refines that matter to what it requires of the data itself:
// presence, mandatory, if-feature, min-elements and max-elements.

// nodeProps is what the validator requires of a schema node, after the
// refines that apply to it.
type nodeProps struct {
	// mandatory is set for a mandatory leaf, anydata, anyxml or choice.
	mandatory bool
	// presence is set for a container with a presence statement.
	presence bool
	// refineConds are the if-features refines add to the node.
	refineConds []*condition
	// min and max are a list's or leaf-list's min-elements and
	// max-elements.
	min, max uint64
	// skip is set when a refine applies to the node, or to a node above
	// it, that the validator can't apply reliably: a property it can't
	// parse, a path it can't follow to the end, or a node a deviation
	// also changes (RFC 7950 7.20.3: the deviation comes last). Nothing
	// is then required of the node and the nodes under it, and their
	// counts are not checked.
	skip bool
	// musts are the node's must statements (RFC 7950 7.5.3), its own and
	// those refines add (must.go). mustDeviated is set when a deviation
	// adds, replaces or deletes one, which the validator doesn't apply.
	musts        []*mustCond
	mustDeviated bool
}

// props returns entry's nodeProps, computing them on first use.
func (v *Validator) props(entry *yang.Entry) *nodeProps {
	if p, ok := v.propsMap.Load(entry); ok {
		return p.(*nodeProps)
	}
	p := &nodeProps{mandatory: entry.Mandatory == yang.TSTrue}
	if c, ok := entry.Node.(*yang.Container); ok && c.Presence != nil {
		p.presence = true
	}
	if la := entry.ListAttr; la != nil {
		p.min, p.max = la.MinElements, la.MaxElements
	}
	if entry.Parent != nil && v.props(entry.Parent).skip {
		p.skip = true
	}
	refines, partial := refinesFor(entry)
	if partial {
		p.skip = true
	}
	if len(refines) > 0 && v.moduleSet != nil && v.moduleSet.isDeviated(entry) {
		p.skip = true
	}
	p.musts = ownMusts(entry)
	for _, r := range refines {
		if !p.apply(r, entry) {
			p.skip = true
		}
		for _, m := range r.Must {
			if m != nil {
				p.musts = append(p.musts, newMust(r, m.Statement(), m.Name))
			}
		}
	}
	if len(p.musts) > 0 {
		if ns, ok := entryModule(entry); ok {
			for _, m := range p.musts {
				m.defNS = ns
			}
		}
	}
	p.mustDeviated = v.moduleSet != nil && v.moduleSet.mustDeviated(entry)
	actual, _ := v.propsMap.LoadOrStore(entry, p)
	return actual.(*nodeProps)
}

// apply applies refine r to p, the properties of entry. It reports false
// when r has a property it can't apply.
func (p *nodeProps) apply(r *yang.Refine, entry *yang.Entry) bool {
	ok := true
	for _, f := range r.IfFeature {
		if f != nil {
			p.refineConds = append(p.refineConds, newFeatureCond(r, f.Name))
		}
	}
	if r.Presence != nil {
		if entry.IsContainer() {
			p.presence = true
		} else {
			ok = false
		}
	}
	if r.Mandatory != nil {
		switch strings.TrimSpace(r.Mandatory.Name) {
		case "true":
			p.mandatory = true
		case "false":
			p.mandatory = false
		default:
			ok = false
		}
	}
	if r.MinElements != nil {
		n, err := strconv.ParseUint(strings.TrimSpace(r.MinElements.Name), 10, 64)
		if err != nil || entry.ListAttr == nil {
			ok = false
		} else {
			p.min = n
		}
	}
	if r.MaxElements != nil {
		s := strings.TrimSpace(r.MaxElements.Name)
		n, err := strconv.ParseUint(s, 10, 64)
		if s == "unbounded" {
			n, err = math.MaxUint64, nil
		}
		if err != nil || entry.ListAttr == nil {
			ok = false
		} else {
			p.max = n
		}
	}
	return ok
}

// refinesFor returns the refine statements that apply to entry, in the
// order they apply: those of the uses nearest to entry first, as an outer
// uses refines the nodes an inner one has refined. A refine's path is a
// descendant schema node identifier relative to the node holding its uses
// (RFC 7950 7.13.2), which in goyang's expanded tree is that node's entry.
// partial reports a refine on a holder above entry whose path leads to
// entry but can't be followed past it (so it names a node under entry
// that the tree doesn't have, or that the validator can't find).
func refinesFor(entry *yang.Entry) (refines []*yang.Refine, partial bool) {
	var levels [][]*yang.Refine
	for holder, depth := entry.Parent, 0; holder != nil && depth < 64; holder, depth = holder.Parent, depth+1 {
		var level []*yang.Refine
		check := func(r *yang.Refine) {
			target, full := resolveRefine(holder, r.Name)
			if target != entry {
				return
			}
			if full {
				level = append(level, r)
			} else {
				partial = true
			}
		}
		collectRefines(holder.Uses, check, 0)
		for _, a := range holder.Augmented {
			if a != nil {
				collectRefines(a.Uses, check, 0)
			}
		}
		if len(level) > 0 {
			levels = append(levels, level)
		}
	}
	for _, level := range levels {
		refines = append(refines, level...)
	}
	return refines, partial
}

// collectRefines calls check with the refines of uses and of the uses
// inside their groupings (at the grouping's top, whose paths are relative
// to the same holder), the inner ones first.
func collectRefines(uses []*yang.UsesStmt, check func(*yang.Refine), depth int) {
	if depth > 32 {
		return
	}
	for _, u := range uses {
		if u == nil {
			continue
		}
		if u.Grouping != nil {
			collectRefines(u.Grouping.Uses, check, depth+1)
		}
		if u.Uses == nil {
			continue
		}
		for _, r := range u.Uses.Refine {
			if r != nil {
				check(r)
			}
		}
	}
}

// resolveRefine follows a refine's path from holder. It returns the node
// the path names and true, or the last node it could reach and false. A
// shorthand case (RFC 7950 7.9.2), whose implicit case node has the name
// of the node it holds, may be left out of the path; a path ending at one
// names the node it holds.
func resolveRefine(holder *yang.Entry, path string) (*yang.Entry, bool) {
	cur := holder
	for _, comp := range strings.Split(strings.TrimSpace(path), "/") {
		comp = strings.TrimSpace(comp)
		if comp == "" {
			continue
		}
		if _, name, ok := strings.Cut(comp, ":"); ok {
			comp = name
		}
		next := cur.Dir[comp]
		if next == nil {
			if inner := implicitCaseNode(cur); inner != nil {
				next = inner.Dir[comp]
			}
		}
		if next == nil {
			return cur, false
		}
		cur = next
	}
	if inner := implicitCaseNode(cur); inner != nil {
		cur = inner
	}
	return cur, cur != holder
}

// implicitCaseNode returns the node a shorthand case holds when entry is
// the implicit case goyang makes for it (FixChoice), or nil.
func implicitCaseNode(entry *yang.Entry) *yang.Entry {
	if entry == nil || !entry.IsCase() || len(entry.Dir) != 1 {
		return nil
	}
	inner := entry.Dir[entry.Name]
	if inner == nil || inner.Node == nil || entry.Node == nil {
		return nil
	}
	if _, isCase := inner.Node.(*yang.Case); isCase {
		return nil
	}
	if entry.Node.Statement() != inner.Node.Statement() {
		return nil
	}
	return inner
}
