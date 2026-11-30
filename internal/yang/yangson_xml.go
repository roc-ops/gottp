package yang

import (
	"sort"
	"strings"

	"github.com/openconfig/goyang/pkg/yang"
)

// XML is ElementTree.tostring(inst.to_xml(), encoding="unicode") of the
// cooked instance, as Python TTP's validate_yangson makes it with
// to_xml=True: a content-data element in the ietf-yang-instance-data
// namespace holding the data tree, each element with an xmlns where its
// module changes. Members come in the raw data's order, as yangson writes
// them (CookOrdered, #414).
func (inst *YangsonInstance) XML() (string, error) {
	var b strings.Builder
	el := &xmlElem{tag: "content-data", attrs: [][2]string{{"xmlns", "urn:ietf:params:xml:ns:yang:ietf-yang-instance-data"}}}
	// yangson's to_xml raises for an anydata value that is a non-empty
	// object or an array; which one first depends on the members' order,
	// which gottp knows only for the dicts whose order the parse recorded
	// (yinst.ordered).
	kinds := map[string]bool{}
	anydataErrors(inst.root, kinds)
	if len(kinds) > 1 && !allOrdered(inst.root, 0) {
		return "", unsupported("the XML encoding of anydata values that yangson fails to encode in two ways, depending on the order of the instance's members")
	}
	if err := inst.objectXML(inst.root, el); err != nil {
		return "", err
	}
	el.write(&b)
	return b.String(), nil
}

type xmlElem struct {
	tag      string
	attrs    [][2]string
	text     string
	children []*xmlElem
}

func (e *xmlElem) write(b *strings.Builder) {
	b.WriteString("<" + e.tag)
	for _, a := range e.attrs {
		b.WriteString(" " + a[0] + "=\"" + escapeAttrib(a[1]) + "\"")
	}
	if e.text == "" && len(e.children) == 0 {
		b.WriteString(" />")
		return
	}
	b.WriteString(">")
	b.WriteString(escapeCData(e.text))
	for _, c := range e.children {
		c.write(b)
	}
	b.WriteString("</" + e.tag + ">")
}

func escapeCData(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func escapeAttrib(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;",
		"\r", "&#13;", "\n", "&#10;", "\t", "&#09;").Replace(s)
}

// namespaceOf is the XML namespace the library gives module.
func (inst *YangsonInstance) namespaceOf(module string) (string, error) {
	ym := inst.m.byName[module]
	if ym == nil {
		return "", yangsonError("MissingModuleNamespace", "%s", module)
	}
	if ym.namespace == nil {
		return "", &PythonError{Type: "TypeError", Message: "cannot serialize None (type NoneType)"}
	}
	return *ym.namespace, nil
}

// objectXML adds the members of the object obj to el.
func (inst *YangsonInstance) objectXML(obj *yinst, el *xmlElem) error {
	for _, m := range obj.members {
		sn := m.sn
		dp := sn.dataParent()
		needNS := dp == nil || dp.ns != sn.ns
		newChild := func() (*xmlElem, error) {
			child := &xmlElem{tag: sn.name}
			if needNS {
				ns, err := inst.namespaceOf(sn.ns)
				if err != nil {
					return nil, err
				}
				child.attrs = append(child.attrs, [2]string{"xmlns", ns})
			}
			return child, nil
		}
		if m.isArray {
			for _, e := range m.entries {
				child, err := newChild()
				if err != nil {
					return err
				}
				if err := inst.nodeXML(e, child); err != nil {
					return err
				}
				el.children = append(el.children, child)
			}
			continue
		}
		child, err := newChild()
		if err != nil {
			return err
		}
		if err := inst.nodeXML(m, child); err != nil {
			return err
		}
		el.children = append(el.children, child)
	}
	return nil
}

// nodeXML fills el with n's value.
func (inst *YangsonInstance) nodeXML(n *yinst, el *xmlElem) error {
	if n.isObject {
		return inst.objectXML(n, el)
	}
	if n.sn.kind == ysAnydata {
		// yangson's to_xml of the value: an object's members have no
		// schema node, an array is NotImplementedError, and anything
		// else (an empty object too) an empty element.
		if err := anydataXMLError(n.raw); err != nil {
			return err
		}
		return nil
	}
	t := n.sn.typ
	if id, ok := n.val.(ysIdent); ok {
		ns, err := inst.namespaceOf(id.module)
		if err != nil {
			return err
		}
		el.attrs = append(el.attrs, [2]string{"xmlns:" + id.module, ns})
	}
	text, ok := t.xmlText(n.val)
	if ok {
		el.text = text
	}
	return nil
}

// xmlText is the type's to_xml of v: ok false is None (no text).
func (t *ysType) xmlText(v interface{}) (string, bool) {
	mt := t.memberFor(v)
	if mt == nil {
		return "", false
	}
	switch x := v.(type) {
	case ysEmpty:
		return "", false
	case string:
		return x, true
	case ysInt:
		return x.v.String(), true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	case ysBits:
		return mt.bitsCanonical(x), true
	}
	return mt.canonical(v)
}

// bitsCanonical is BitsType.canonical_string: the bits by position.
func (t *ysType) bitsCanonical(bits ysBits) string {
	pos := map[string]int64{}
	if t.items != nil {
		pos = t.items.vals
	}
	sorted := append([]string(nil), bits...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if pos[sorted[i]] != pos[sorted[j]] {
			return pos[sorted[i]] < pos[sorted[j]]
		}
		return sorted[i] < sorted[j]
	})
	return strings.Join(sorted, " ")
}

var _ = yang.Ystring

// anydataXMLError is the error yangson's to_xml raises for the anydata
// value raw, nil when it writes an empty element.
func anydataXMLError(raw interface{}) error {
	if d, ok := toDict(raw); ok && len(d) > 0 {
		return &PythonError{Type: "AttributeError", Message: "'AnydataNode' object has no attribute 'get_data_child'"}
	}
	if _, ok := toList(raw); ok {
		return &PythonError{Type: "NotImplementedError"}
	}
	return nil
}

// allOrdered reports whether every object at or under n has its members
// in the raw data's order (yinst.ordered).
func allOrdered(n *yinst, depth int) bool {
	if depth > 1000 {
		return false
	}
	if n.isObject && !n.ordered {
		return false
	}
	for _, m := range n.members {
		if !allOrdered(m, depth+1) {
			return false
		}
	}
	for _, e := range n.entries {
		if !allOrdered(e, depth+1) {
			return false
		}
	}
	return true
}

// anydataErrors adds the kinds of the anydata errors under n to kinds.
func anydataErrors(n *yinst, kinds map[string]bool) {
	if n.sn != nil && n.sn.kind == ysAnydata {
		if err := anydataXMLError(n.raw); err != nil {
			kinds[err.(*PythonError).Type] = true
		}
		return
	}
	for _, m := range n.members {
		anydataErrors(m, kinds)
	}
	for _, e := range n.entries {
		anydataErrors(e, kinds)
	}
}
