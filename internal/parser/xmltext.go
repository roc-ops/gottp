package parser

import (
	"sort"
	"strings"
)

// elementText writes e as Python's xml.etree.ElementTree.tostring writes an
// element (without its tail): the attributes in document order, text
// escaped, and an element with neither text nor children as "<tag />".
// Python TTP keeps a template's text in that form after it expands its
// <extend> tags (_template_class.template, ttp.get_template).
func elementText(e xmlElement) string {
	var b strings.Builder
	writeElement(&b, e)
	return b.String()
}

// rootText writes a template's root element as elementText does, after its
// <extend> tags are expanded. anonymous reports whether the root had no
// child tags before they were (Python TTP's construct_etree runs before
// handle_extend): TTP then writes the template's text in an _anonymous_
// group, '<template><group name="_anonymous_">\n{text}\n</group></template>',
// with text the template as written, so a template that is one
// <template> element without tags is written inside that group, with the
// whitespace around it. raw is the template's text as written.
func rootText(e xmlElement, anonymous bool, raw string) string {
	if !anonymous {
		return elementText(e)
	}
	var b strings.Builder
	b.WriteString(`<template><group name="_anonymous_">`)
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(trimmed), "<template") {
		// The root is the template's own <template> element.
		lead := raw[:len(raw)-len(strings.TrimLeft(raw, " \t\r\n"))]
		trail := raw[len(strings.TrimRight(raw, " \t\r\n")):]
		b.WriteString("\n" + lead)
		writeElement(&b, e)
		b.WriteString(trail + "\n")
	} else {
		// The root is the "<template>\n" + text + "\n</template>" that
		// wraps the template, as TTP's.
		writeContent(&b, e, 0, len(e.Content))
	}
	b.WriteString(`</group></template>`)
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
		writeContent(b, e, prev, off)
		prev = off
		writeElement(b, c)
		if c.HasTail {
			b.WriteString(escapeXMLText(c.Tail))
		}
	}
	writeContent(b, e, prev, len(e.Content))
	b.WriteString("</")
	b.WriteString(e.XMLName.Local)
	b.WriteByte('>')
}

// writeContent writes e.Content[from:to], escaped, leaving out the ranges
// in e.SkipText (the blank tails of expanded <extend> tags, which TTP
// drops).
func writeContent(b *strings.Builder, e xmlElement, from, to int) {
	for from < to {
		end := to
		for _, r := range e.SkipText {
			if r[0] <= from && from < r[1] {
				from = r[1]
				end = -1
				break
			}
			if from < r[0] && r[0] < end {
				end = r[0]
			}
		}
		if end < 0 {
			continue
		}
		b.WriteString(escapeXMLText(e.Content[from:end]))
		from = end
	}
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
