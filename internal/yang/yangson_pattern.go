package yang

import (
	"strings"
)

// yangson checks which members an object may and must have with schema
// patterns (schpattern.py): each internal schema node has a pattern built
// from its children, and the object's members are consumed one by one by
// the pattern's derivative; a member the pattern doesn't allow is
// member-not-allowed, and a pattern that isn't nullable at the end is
// missing-data. This is a port of those classes. Every when a pattern
// holds is evaluated first, as yangson does (SchemaPattern._eval_when),
// whether or not its member is there: one yangson raises on fails the
// whole validation, so one gottp can't decide is an UnsupportedError.

type spat interface {
	nullable(ct contentType) bool
	deriv(x string, ct contentType) spat
	empty() bool
	// mandatory returns the mandatory members; ok false is None.
	mandatory(ct contentType) (names []string, ok bool)
}

type (
	pEmpty       struct{}
	pEmptyConfig struct{}
	pNotAllowed  struct{}
	pCond        struct {
		p spat
		w *whenVal
	}
	pMember struct {
		name  string
		ctype contentType
		w     *whenVal // nil: no when
	}
	pAlt struct {
		l, r spat
	}
	pChoice struct {
		pAlt
		ctype contentType
	}
	pPair struct {
		l, r spat
	}
)

func (pEmpty) nullable(contentType) bool                   { return true }
func (pEmpty) deriv(string, contentType) spat              { return pNotAllowed{} }
func (pEmpty) empty() bool                                 { return true }
func (pEmpty) mandatory(contentType) ([]string, bool)      { return nil, false }
func (pEmptyConfig) nullable(ct contentType) bool          { return ct == ctConfig }
func (pEmptyConfig) deriv(string, contentType) spat        { return pNotAllowed{} }
func (pEmptyConfig) empty() bool                           { return false }
func (pNotAllowed) nullable(contentType) bool              { return false }
func (p pNotAllowed) deriv(string, contentType) spat       { return p }
func (pNotAllowed) empty() bool                            { return false }
func (pNotAllowed) mandatory(contentType) ([]string, bool) { return nil, false }

func (pEmptyConfig) mandatory(ct contentType) ([]string, bool) {
	if ct&ctNonconfig != 0 {
		return []string{}, true
	}
	return nil, false
}

// whenVal is a when of a pattern, evaluated on first use: at a dummy
// member named dummy of node (a data node's own when), or at node itself.
type whenVal struct {
	c     *condition
	node  *yinst
	dummy string
	child *ysNode
	v     *ysValidator
	done  bool
	val   bool
}

func (w *whenVal) value() bool {
	if w.done {
		return w.val
	}
	if w.c.when == nil {
		panic(ysPanic{unsupported("when %s of node %s, which yangson's XPath parser rejects", pyStrRepr(w.c.arg), w.child.name)})
	}
	var dummy *ysNode
	if w.dummy != "" {
		dummy = w.child
	}
	switch w.v.evalWhen(w.c, w.v.xnodeOf(w.node), dummy, 0) {
	case triTrue:
		w.val = true
	case triFalse:
		w.val = false
	default:
		panic(ysPanic{unsupported("gottp can't evaluate when %s of node %s here", pyStrRepr(w.c.arg), w.child.name)})
	}
	w.done = true
	return w.val
}

// condEmpty is Conditional.empty(): a when that is false.
func condEmpty(w *whenVal) bool { return w != nil && !w.value() }
func checkWhen(w *whenVal) bool { return w == nil || w.value() }

func (p pCond) nullable(ct contentType) bool { return !checkWhen(p.w) || p.p.nullable(ct) }
func (p pCond) deriv(x string, ct contentType) spat {
	if checkWhen(p.w) {
		return p.p.deriv(x, ct)
	}
	return pNotAllowed{}
}
func (p pCond) empty() bool { return condEmpty(p.w) }
func (p pCond) mandatory(ct contentType) ([]string, bool) {
	if checkWhen(p.w) {
		return p.p.mandatory(ct)
	}
	return nil, false
}

// active is Member._active: its when, then its content type.
func (p *pMember) active(ct contentType) bool {
	return checkWhen(p.w) && p.ctype&ct != 0
}
func (p *pMember) nullable(ct contentType) bool { return !p.active(ct) }
func (p *pMember) deriv(x string, ct contentType) spat {
	if p.name == x && p.active(ct) {
		return pEmpty{}
	}
	return pNotAllowed{}
}
func (p *pMember) empty() bool { return condEmpty(p.w) }
func (p *pMember) mandatory(ct contentType) ([]string, bool) {
	if p.active(ct) {
		return []string{p.name}, true
	}
	return nil, false
}

func combineAlt(p, q spat) spat {
	if _, na := p.(pNotAllowed); na {
		return q
	}
	if _, na := q.(pNotAllowed); na {
		return p
	}
	return pAlt{p, q}
}

func optional(p spat) spat       { return combineAlt(pEmpty{}, p) }
func optionalConfig(p spat) spat { return combineAlt(pEmptyConfig{}, p) }

func (p pAlt) nullable(ct contentType) bool { return p.l.nullable(ct) || p.r.nullable(ct) }
func (p pAlt) deriv(x string, ct contentType) spat {
	return combineAlt(p.l.deriv(x, ct), p.r.deriv(x, ct))
}
func (p pAlt) empty() bool { return false }
func (p pAlt) mandatory(ct contentType) ([]string, bool) {
	// None when either side is None: the right side isn't read then.
	lm, lok := p.l.mandatory(ct)
	if !lok {
		return nil, false
	}
	rm, rok := p.r.mandatory(ct)
	if !rok {
		return nil, false
	}
	return append(append([]string{}, lm...), rm...), true
}

func (p pChoice) nullable(ct contentType) bool { return p.ctype&ct == 0 }
func (p pChoice) deriv(x string, ct contentType) spat {
	if p.ctype&ct != 0 {
		return p.pAlt.deriv(x, ct)
	}
	return pNotAllowed{}
}

func combinePair(p, q spat) spat {
	if p.empty() {
		return q
	}
	if q.empty() {
		return p
	}
	if _, na := p.(pNotAllowed); na {
		return p
	}
	if _, na := q.(pNotAllowed); na {
		return q
	}
	return pPair{p, q}
}

func (p pPair) nullable(ct contentType) bool { return p.l.nullable(ct) && p.r.nullable(ct) }
func (p pPair) deriv(x string, ct contentType) spat {
	return combineAlt(combinePair(p.l.deriv(x, ct), p.r), combinePair(p.r.deriv(x, ct), p.l))
}
func (p pPair) empty() bool { return false }
func (p pPair) mandatory(ct contentType) ([]string, bool) {
	lm, lok := p.l.mandatory(ct)
	if !lok {
		return p.r.mandatory(ct)
	}
	rm, rok := p.r.mandatory(ct)
	if !rok {
		return lm, true
	}
	return append(append([]string{}, lm...), rm...), true
}

// schemaPattern is InternalNode._check_schema_pattern of obj.
func (v *ysValidator) schemaPattern(obj *yinst) error {
	p, err := v.pattern(obj.sn, obj)
	if err != nil {
		return err
	}
	evalWhens(p)
	for _, m := range obj.members {
		np := p.deriv(m.iname, v.ctype)
		if _, na := np.(pNotAllowed); na {
			tag := "member-not-allowed"
			if v.ctype != ctAll {
				tag = v.ctype.name() + " " + tag
			}
			return validationError("SchemaError", obj, tag, m.iname)
		}
		p = np
	}
	if !p.nullable(v.ctype) {
		mms, ok := p.mandatory(v.ctype)
		if !ok {
			return &PythonError{Type: "TypeError", Message: "object of type 'NoneType' has no len()"}
		}
		msg := ""
		if len(mms) > 1 {
			msg = "one of "
		}
		reprs := make([]string, len(mms))
		for i, n := range mms {
			reprs[i] = pyStrRepr(n)
		}
		return validationError("SchemaError", obj, "missing-data", "expected "+msg+strings.Join(reprs, ", "))
	}
	return nil
}

// evalWhens is SchemaPattern._eval_when: it evaluates the whens of p, in
// yangson's order.
func evalWhens(p spat) {
	switch p := p.(type) {
	case pCond:
		p.w.value()
		evalWhens(p.p)
	case *pMember:
		if p.w != nil {
			p.w.value()
		}
	case pAlt:
		evalWhens(p.l)
		evalWhens(p.r)
	case pChoice:
		evalWhens(p.l)
		evalWhens(p.r)
	case pPair:
		evalWhens(p.l)
		evalWhens(p.r)
	}
}

// pattern is the schema pattern of the internal node sn
// (_schema_pattern), for the object cnode its whens are evaluated in.
func (v *ysValidator) pattern(sn *ysNode, cnode *yinst) (spat, error) {
	var todo []*ysNode
	for _, c := range sn.children {
		if c.bad != nil {
			return nil, c.bad
		}
		if c.status != statusObsolete {
			todo = append(todo, c)
		}
	}
	var prev spat = pEmpty{}
	if len(todo) > 0 {
		var err error
		if prev, err = v.entry(todo[0], cnode); err != nil {
			return nil, err
		}
		for _, c := range todo[1:] {
			e, err := v.entry(c, cnode)
			if err != nil {
				return nil, err
			}
			prev = pPair{e, prev}
		}
	}
	if sn.when != nil && sn.kind != ysChoice && sn.kind != ysRoot {
		prev = pCond{prev, &whenVal{c: sn.when, node: cnode, child: sn, v: v}}
	}
	return prev, nil
}

// entry is the pattern a child c contributes to its parent's
// (_pattern_entry), wrapped in the whens of the uses and augments that add
// it.
func (v *ysValidator) entry(c *ysNode, cnode *yinst) (spat, error) {
	var e spat
	member := func() *pMember {
		m := &pMember{name: c.iname(), ctype: c.ctype}
		if c.when != nil {
			m.w = &whenVal{c: c.when, node: cnode, dummy: c.name, child: c, v: v}
		}
		return m
	}
	switch c.kind {
	case ysContainer:
		m := member()
		switch {
		case c.status == statusDeprecated:
			e = optional(m)
		case c.isMandatory():
			if c.isMandatoryConfig() {
				e = m
			} else {
				e = optionalConfig(m)
			}
		default:
			e = optional(m)
		}
	case ysLeaf, ysLeafList, ysList, ysAnydata:
		m := member()
		if c.isMandatory() && c.status != statusDeprecated {
			e = m
		} else {
			e = optional(m)
		}
	case ysChoice:
		if len(c.children) == 0 {
			e = pEmpty{}
			break
		}
		for _, cc := range c.children {
			if cc.bad != nil {
				return nil, cc.bad
			}
		}
		prev, err := v.pattern(c.children[0], cnode)
		if err != nil {
			return nil, err
		}
		if len(c.children) == 1 {
			// yangson sets the choice's content type on the one case's
			// pattern: a member's, when it is one.
			if pm, ok := prev.(*pMember); ok {
				pm.ctype = c.ctype
			}
		}
		for _, cc := range c.children[1:] {
			cp, err := v.pattern(cc, cnode)
			if err != nil {
				return nil, err
			}
			prev = pChoice{pAlt{cp, prev}, c.ctype}
		}
		if !c.mandatory {
			prev = optional(prev)
		}
		if c.when != nil {
			prev = pCond{prev, &whenVal{c: c.when, node: cnode, child: c, v: v}}
		}
		e = prev
	case ysCase:
		p, err := v.pattern(c, cnode)
		if err != nil {
			return nil, err
		}
		e = p
	default:
		return nil, unsupported("node %s", c.name)
	}
	for i := len(c.groupWhens) - 1; i >= 0; i-- {
		e = pCond{e, &whenVal{c: c.groupWhens[i], node: cnode, child: c, v: v}}
	}
	return e, nil
}
