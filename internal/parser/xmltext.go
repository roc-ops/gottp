package parser

import (
	"sort"
	"strings"
)

// elementText writes e as Python's xml.etree.ElementTree.tostring writes an
// element (without its tail): the attributes in document order, text
// escaped, and an element with neither text nor children as "<tag />".
// Python TTP keeps a template's text in that form after it expands its
// <extend> tags (_template_class.template, ttp.get_template). A root
// without child elements is written as Python TTP's construct_etree makes
// it, its text in an _anonymous_ group.
func elementText(e xmlElement, root bool) string {
	var b strings.Builder
	if root && len(e.Children) == 0 {
		b.WriteString(`<template><group name="_anonymous_">`)
		b.WriteString(escapeXMLText(e.Content))
		b.WriteString(`</group></template>`)
		return b.String()
	}
	writeElement(&b, e)
	return b.String()
}

func writeElement(b *strings.Builder, e xmlElement) {
	b.WriteByte('<')
	b.WriteString(e.XMLName.Local)
	written := make(map[string]bool, len(e.Attrs))
	writeAttr := func(name string) {
		if written[name] {
			return
		}
		v, ok := e.Attrs[name]
		if !ok {
			return
		}
		written[name] = true
		b.WriteByte(' ')
		b.WriteString(name)
		b.WriteString(`="`)
		b.WriteString(escapeXMLAttr(v))
		b.WriteByte('"')
	}
	for _, name := range e.AttrOrder {
		writeAttr(name)
	}
	if len(written) < len(e.Attrs) {
		// Attributes without a known order (an element built by hand).
		rest := make([]string, 0, len(e.Attrs))
		for name := range e.Attrs {
			if !written[name] {
				rest = append(rest, name)
			}
		}
		sort.Strings(rest)
		for _, name := range rest {
			writeAttr(name)
		}
	}
	if e.Content == "" && len(e.Children) == 0 {
		b.WriteString(" />")
		return
	}
	b.WriteByte('>')
	prev := 0
	for i, c := range e.Children {
		off := prev
		if i < len(e.ChildOffsets) {
			off = e.ChildOffsets[i]
		}
		if off < prev || off > len(e.Content) {
			off = prev
		}
		b.WriteString(escapeXMLText(e.Content[prev:off]))
		prev = off
		writeElement(b, c)
	}
	b.WriteString(escapeXMLText(e.Content[prev:]))
	b.WriteString("</")
	b.WriteString(e.XMLName.Local)
	b.WriteByte('>')
}

// escapeXMLText escapes text as ElementTree's _escape_cdata does.
var xmlTextEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func escapeXMLText(s string) string { return xmlTextEscaper.Replace(s) }

// escapeXMLAttr escapes an attribute value as ElementTree's _escape_attrib
// does. An XML parser reads a tab or a line break in an attribute as a
// space (attribute-value normalization), which Go's decoder doesn't, so
// they are written as one.
var xmlAttrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\r\n", " ", "\r", " ", "\n", " ", "\t", " ")

func escapeXMLAttr(s string) string { return xmlAttrEscaper.Replace(s) }
