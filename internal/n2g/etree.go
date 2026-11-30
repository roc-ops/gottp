// Package n2g ports the part of the N2G library (0.3.x) that Python TTP
// 0.10.1's n2g formatter (ttp/formatters/n2g_formatter.py) uses for a yEd
// diagram: N2G's yed_diagram with from_list and from_dict, shape nodes,
// links, labels, the duplicate rules and dump_xml, which writes the
// diagram with Python's xml.etree.ElementTree. The output is N2G's text
// byte for byte.
//
// What it doesn't port fails loudly (an *Unsupported error): the drawio
// module, layouts (algo, python-igraph), SVG nodes (a node's pic), and
// diagram methods other than from_list and from_dict.
package n2g

import (
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strings"
)

// element is an xml.etree.ElementTree Element: a tag "{uri}local" or
// "local", attributes in insertion order, and text and tail (nil is None).
type element struct {
	tag      string
	attrs    []attr
	text     *string
	tail     *string
	children []*element
}

type attr struct{ key, value string }

func strPtr(s string) *string { return &s }

func (e *element) get(key string) (string, bool) {
	for _, a := range e.attrs {
		if a.key == key {
			return a.value, true
		}
	}
	return "", false
}

// set is Element.set and attrib.update for one key: an existing key keeps
// its place, a new one goes last, as in a Python dict.
func (e *element) set(key, value string) {
	for i, a := range e.attrs {
		if a.key == key {
			e.attrs[i].value = value
			return
		}
	}
	e.attrs = append(e.attrs, attr{key, value})
}

func (e *element) appendChild(c *element) { e.children = append(e.children, c) }

// fromString is ET.fromstring: the root element, its text and tails kept,
// comments and processing instructions dropped (ElementTree's default
// TreeBuilder), namespace declarations removed from the attributes.
func fromString(s string) (*element, error) {
	d := xml.NewDecoder(strings.NewReader(s))
	var stack []*element
	var root *element
	// last is the element whose tail character data after an end tag
	// goes to.
	var last *element
	addData := func(data string) {
		switch {
		case last != nil:
			if last.tail == nil {
				last.tail = strPtr(data)
			} else {
				*last.tail += data
			}
		case len(stack) > 0:
			top := stack[len(stack)-1]
			if top.text == nil {
				top.text = strPtr(data)
			} else {
				*top.text += data
			}
		}
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("xml.etree.ElementTree.ParseError: %v", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			el := &element{tag: qname(t.Name)}
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
					continue
				}
				el.attrs = append(el.attrs, attr{qname(a.Name), a.Value})
			}
			if len(stack) > 0 {
				stack[len(stack)-1].appendChild(el)
			} else if root == nil {
				root = el
			}
			stack = append(stack, el)
			last = nil
		case xml.EndElement:
			last = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				addData(string(t))
			}
		}
	}
	if root == nil {
		return nil, fmt.Errorf("xml.etree.ElementTree.ParseError: no element found")
	}
	return root, nil
}

func qname(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	return "{" + n.Space + "}" + n.Local
}

// defaultNamespaces is ElementTree's _namespace_map with N2G's
// register_namespace calls applied.
var defaultNamespaces = map[string]string{
	"http://www.w3.org/XML/1998/namespace":                          "xml",
	"http://www.w3.org/1999/xhtml":                                  "html",
	"http://www.w3.org/1999/02/22-rdf-syntax-ns#":                   "rdf",
	"http://schemas.xmlsoap.org/wsdl/":                              "wsdl",
	"http://www.w3.org/2001/XMLSchema":                              "xs",
	"http://www.w3.org/2001/XMLSchema-instance":                     "xsi",
	"http://purl.org/dc/elements/1.1/":                              "dc",
	"http://graphml.graphdrawing.org/xmlns":                         "_default_ns_",
	"http://www.yworks.com/xml/yfiles-common/1.0/java":              "java",
	"http://www.yworks.com/xml/yfiles-common/markup/primitives/2.0": "sys",
	"http://www.yworks.com/xml/yfiles-common/markup/2.0":            "x",
	"http://www.yworks.com/xml/graphml":                             "y",
	"http://www.yworks.com/xml/yed/3":                               "yed",
}

// toString is ET.tostring(root, encoding="unicode"): the namespaces the
// tree uses declared on the root, sorted by prefix, then each element's
// attributes in order, an empty element as "<tag />".
func toString(root *element) string {
	namespaces := map[string]string{} // uri -> prefix
	qnames := map[string]string{}
	addQName := func(q string) {
		if _, ok := qnames[q]; ok {
			return
		}
		if !strings.HasPrefix(q, "{") {
			qnames[q] = q
			return
		}
		i := strings.LastIndex(q, "}")
		if i < 0 {
			// yed.go refuses such a key before it gets here.
			qnames[q] = q
			return
		}
		uri, local := q[1:i], q[i+1:]
		prefix, ok := namespaces[uri]
		if !ok {
			if prefix, ok = defaultNamespaces[uri]; !ok {
				prefix = fmt.Sprintf("ns%d", len(namespaces))
			}
			if prefix != "xml" {
				namespaces[uri] = prefix
			}
		}
		if prefix != "" {
			qnames[q] = prefix + ":" + local
		} else {
			qnames[q] = local
		}
	}
	var walk func(e *element)
	walk = func(e *element) {
		addQName(e.tag)
		for _, a := range e.attrs {
			addQName(a.key)
		}
		for _, c := range e.children {
			walk(c)
		}
	}
	walk(root)
	type nsDecl struct{ uri, prefix string }
	var decls []nsDecl
	for uri, prefix := range namespaces {
		decls = append(decls, nsDecl{uri, prefix})
	}
	sort.Slice(decls, func(i, j int) bool { return decls[i].prefix < decls[j].prefix })

	var b strings.Builder
	var write func(e *element, top bool)
	write = func(e *element, top bool) {
		tag := qnames[e.tag]
		b.WriteString("<" + tag)
		if top {
			for _, d := range decls {
				k := ""
				if d.prefix != "" {
					k = ":" + d.prefix
				}
				b.WriteString(" xmlns" + k + `="` + escapeAttrib(d.uri) + `"`)
			}
		}
		for _, a := range e.attrs {
			b.WriteString(" " + qnames[a.key] + `="` + escapeAttrib(a.value) + `"`)
		}
		if e.text != nil && *e.text != "" || len(e.children) > 0 {
			b.WriteString(">")
			if e.text != nil {
				b.WriteString(escapeCData(*e.text))
			}
			for _, c := range e.children {
				write(c, false)
			}
			b.WriteString("</" + tag + ">")
		} else {
			b.WriteString(" />")
		}
		if e.tail != nil {
			b.WriteString(escapeCData(*e.tail))
		}
	}
	write(root, true)
	return b.String()
}

var attribEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\r", "&#13;", "\n", "&#10;", "\t", "&#09;")
var cdataEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func escapeAttrib(s string) string { return attribEscaper.Replace(s) }
func escapeCData(s string) string  { return cdataEscaper.Replace(s) }
