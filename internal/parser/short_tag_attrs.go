package parser

import "strings"

// ttpAttributes lists, by short tag name (and by long name, for a tag name
// not in lower case: see caseTags), the attribute names that Python
// TTP or gottp reads on the tag's long form. TTP reads every attribute of
// a group as an option or a group function (_group_class.get_attributes),
// so the group list is its options, its group functions and gottp's own;
// the output, input and vars lists are the options, functions and settings
// that TTP's outputter, formatters, returners, input and load_struct read,
// and gottp's. A short tag whose attribute outside these lists holds "{{"
// (<g id="{{ id }}">, an SVG element) is text; "{{" in a TTP attribute
// (<g name="ifs.{{ ifname }}">, a dynamic path) is TTP's.
var ttpAttributes = func() map[string]map[string]bool {
	set := func(names ...string) map[string]bool {
		m := make(map[string]bool, len(names))
		for _, n := range names {
			m[n] = true
		}
		return m
	}
	group := set(
		// _group_class.get_attributes options
		"method", "input", "output", "name", "default", "chain", "functions",
		// group functions (ttp/group)
		"contains", "contains_val", "containsall", "del", "equal", "exclude",
		"exclude_val", "excludeall", "expand", "itemize", "items2dict", "lookup",
		"macro", "record", "set", "sformat", "str_to_unicode", "to_int", "to_ip",
		"cerberus", "validate", "void",
		// gottp
		"yang", "keys",
	)
	output := set(
		// _outputter_class.get_attributes options and functions
		"name", "returner", "filename", "format_attributes", "path", "headers",
		"condition", "functions",
		// output functions (ttp/output)
		"deepdiff", "traverse", "dict_to_list", "macro", "validate_yangson",
		"is_equal", "validate", "cerberus",
		// settings the outputter, formatters and returners read
		"format", "load", "include", "description", "url", "missing", "key",
		"strict", "sep", "quote", "table", "tab_name", "update", "method",
		"method_kwargs", "module", "algo", "node_duplicates", "link_duplicates",
		"iterate", "upper", "green", "yellow", "facility", "servers", "port",
		"interval",
	)
	input := set(
		// _input_class.get_attributes options and functions
		"name", "load", "groups", "extensions", "filters", "url", "functions",
		"extract_commands",
		// input functions (ttp/input)
		"commands", "macro", "test",
		// load_struct
		"include",
	)
	vars := set("name", "load", "include")
	return map[string]map[string]bool{
		"g": group, "grp": group, "group": group,
		"o": output, "out": output, "output": output,
		"i": input, "in": input, "input": input,
		"v": vars, "vars": vars, "variables": vars,
	}
}()

// nonTTPTemplateAttr returns the name of the first attribute of the short
// start tag text (from '<' to '>') that holds "{{" and that TTP doesn't
// read on the tag's long form (see ttpAttributes), or "".
func nonTTPTemplateAttr(tag, name string) string {
	known := ttpAttributes[name]
	s := tag[1+len(name):]
	for len(s) > 0 {
		s = strings.TrimLeft(s, " \t\r\n/>")
		eq := strings.IndexAny(s, "= \t\r\n/>")
		if eq <= 0 {
			return ""
		}
		attr := s[:eq]
		s = strings.TrimLeft(s[eq:], " \t\r\n")
		if !strings.HasPrefix(s, "=") {
			continue // an attribute with no value
		}
		s = strings.TrimLeft(s[1:], " \t\r\n")
		var value string
		if len(s) > 0 && (s[0] == '"' || s[0] == '\'') {
			end := strings.IndexByte(s[1:], s[0])
			if end < 0 {
				value, s = s[1:], ""
			} else {
				value, s = s[1:1+end], s[2+end:]
			}
		} else {
			end := strings.IndexAny(s, " \t\r\n/>")
			if end < 0 {
				end = len(s)
			}
			value, s = s[:end], s[end:]
		}
		if strings.Contains(value, "{{") && !known[strings.ToLower(attr)] {
			return attr
		}
	}
	return ""
}

// dataBodyTags are the long tags whose body is text or data, not template
// lines: Python code (<macro>), documentation (<doc>), an input's text
// (<input>), vars (<vars>, <variables>) and a lookup table (<lookup>).
// scanShortTags skips their bodies, so a short name in them is text.
var dataBodyTags = map[string]bool{
	"macro": true, "doc": true, "input": true, "vars": true, "variables": true, "lookup": true,
}

// groupTagNames are the short names of <group>.
var groupTagNames = map[string]bool{"g": true, "grp": true}

// longTagName maps each short tag name to its long form.
var longTagName = map[string]string{
	"g": "group", "grp": "group", "i": "input", "in": "input",
	"o": "output", "out": "output", "v": "vars",
}

// markupTagName returns the name of the start tag at text[i] if it is one
// that TTP doesn't know (<svg ...>, <rect/>, <td>), or "".
func markupTagName(text string, i int) string {
	if i+1 >= len(text) || text[i] != '<' {
		return ""
	}
	c := text[i+1]
	if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
		return ""
	}
	j := i + 1
	for j < len(text) && isMarkupNameByte(text[j]) {
		j++
	}
	if j < len(text) && strings.IndexByte(" \t\r\n>/", text[j]) < 0 {
		return ""
	}
	if tagNameAt(text, i+1, knownTags) != "" || tagNameAt(text, i+1, shortTags) != "" || caseTagName(text, i+1) != "" {
		return ""
	}
	return text[i+1 : j]
}

func isMarkupNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '_' || c == '-' || c == '.' || c == ':'
}

// markupEndTags returns the offsets of every </name end tag in text, in
// order: "</name" followed by a space, '>' or the end of the text.
func markupEndTags(text, name string) []int {
	var ends []int
	for i := 0; i < len(text); {
		j := strings.Index(text[i:], "</"+name)
		if j < 0 {
			break
		}
		i += j
		k := i + 2 + len(name)
		if k >= len(text) || strings.IndexByte(" \t\r\n>", text[k]) >= 0 {
			ends = append(ends, i)
		}
		i = k
	}
	return ends
}
