package variable

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// The ini loader is a port of what Python TTP 0.10.1's load_ini does with
// Python's configparser (#307):
//
//	cfgparser = configparser.ConfigParser()
//	cfgparser.optionxform = str
//	cfgparser.read(file) for each include= file, then
//	cfgparser.read_string(text_data), each in try/except (logging an error)
//	result = {k: dict(cfgparser.items(k)) for k in cfgparser.keys()}
//	result.pop("DEFAULT") when it is empty
//
// ConfigParser's defaults: "=" and ":" delimiters, "#" and ";" full-line
// comments (no inline comments), strict (a section or an option written
// twice in one text raises), empty lines inside values, the DEFAULT
// section, and BasicInterpolation ("%(name)s" and "%%").

// iniParser is a configparser.ConfigParser: its sections and the DEFAULT
// section, each an ordered map of option to value.
type iniParser struct {
	defaults *iniSection
	sections map[string]*iniSection
	order    []string // section names in the order they were added
}

type iniSection struct {
	keys   []string
	values map[string][]string // a value's lines, joined after the read
	joined map[string]string
}

func newINISection() *iniSection {
	return &iniSection{values: map[string][]string{}, joined: map[string]string{}}
}

func (s *iniSection) set(key string, lines []string) {
	if _, ok := s.values[key]; !ok {
		if _, ok := s.joined[key]; !ok {
			s.keys = append(s.keys, key)
		}
	}
	delete(s.joined, key)
	s.values[key] = lines
}

func newINIParser() *iniParser {
	return &iniParser{defaults: newINISection(), sections: map[string]*iniSection{}}
}

// iniReadError is one of the errors configparser's read raises:
// MissingSectionHeaderError, DuplicateSectionError, DuplicateOptionError
// (which stop the read where they are raised) or ParsingError (raised at
// the end of the text).
type iniReadError struct {
	kind string
	msg  string
}

func (e *iniReadError) Error() string { return e.kind + ": " + e.msg }

// pyIsSpace is Python's str.isspace for one character.
func pyIsSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

// read is configparser's read_string(text) (RawConfigParser._read): the
// options it read before an error stay, as the parser keeps them.
func (p *iniParser) read(text string) error {
	added := map[string]bool{} // sections and section\x00option read from this text
	var cursect *iniSection
	sectname := ""
	optname := ""
	hasOpt := false
	indentLevel := 0
	var parseErr *iniReadError
	defer p.join()
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lineno := i + 1
		// The line as Python reads it, with its newline (the last has none).
		pyLine := line
		if i < len(lines)-1 {
			pyLine += "\n"
		}
		trimmed := strings.TrimFunc(line, pyIsSpace)
		comment := strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";")
		value := trimmed
		if comment {
			value = ""
		}
		if value == "" {
			// empty_lines_in_values: a blank line (not a comment) goes
			// into the value being read.
			if !comment && cursect != nil && hasOpt {
				cursect.values[optname] = append(cursect.values[optname], "")
			}
			continue
		}
		cur := strings.IndexFunc(line, func(r rune) bool { return !pyIsSpace(r) })
		if cur < 0 {
			cur = 0
		}
		if cursect != nil && hasOpt && cur > indentLevel {
			// A continuation line.
			cursect.values[optname] = append(cursect.values[optname], value)
			continue
		}
		indentLevel = cur
		if header, ok := iniSectionHeader(value); ok {
			sectname = header
			switch {
			case p.sections[header] != nil:
				if added[header] {
					return &iniReadError{"DuplicateSectionError", fmt.Sprintf("While reading from '<string>' [line %2d]: section %q already exists", lineno, header)}
				}
				cursect = p.sections[header]
				added[header] = true
			case header == "DEFAULT":
				cursect = p.defaults
			default:
				cursect = newINISection()
				p.sections[header] = cursect
				p.order = append(p.order, header)
				added[header] = true
			}
			hasOpt = false
			continue
		}
		if cursect == nil {
			return &iniReadError{"MissingSectionHeaderError", fmt.Sprintf("File contains no section headers.\nfile: '<string>', line: %d\n%q", lineno, pyLine)}
		}
		// OPTCRE: (?P<option>.*?)\s*(?P<vi>=|:)\s*(?P<value>.*)$
		d := strings.IndexAny(value, "=:")
		if d < 0 {
			if parseErr == nil {
				parseErr = &iniReadError{"ParsingError", "Source contains parsing errors: '<string>'"}
			}
			parseErr.msg += fmt.Sprintf("\n\t[line %2d]: %q", lineno, pyLine)
			continue
		}
		name := strings.TrimRightFunc(value[:d], pyIsSpace)
		if name == "" {
			if parseErr == nil {
				parseErr = &iniReadError{"ParsingError", "Source contains parsing errors: '<string>'"}
			}
			parseErr.msg += fmt.Sprintf("\n\t[line %2d]: %q", lineno, pyLine)
		}
		key := sectname + "\x00" + name
		if added[key] {
			return &iniReadError{"DuplicateOptionError", fmt.Sprintf("While reading from '<string>' [line %2d]: option %q in section %q already exists", lineno, name, sectname)}
		}
		added[key] = true
		// configparser tests optname's truth: a value with an empty
		// option name takes no continuation or blank lines.
		optname, hasOpt = name, name != ""
		cursect.set(name, []string{strings.TrimFunc(value[d+1:], pyIsSpace)})
	}
	if parseErr != nil {
		return parseErr
	}
	return nil
}

// iniSectionHeader is SECTCRE, \[(?P<header>.+)\], matched at the start
// of the (stripped) line: the header runs to the line's last "]".
func iniSectionHeader(value string) (string, bool) {
	if !strings.HasPrefix(value, "[") {
		return "", false
	}
	end := strings.LastIndex(value, "]")
	if end < 2 {
		return "", false
	}
	return value[1:end], true
}

// join is configparser's _join_multiline_values: a value's lines joined
// with newlines, trailing whitespace stripped.
func (p *iniParser) join() {
	for _, s := range append([]*iniSection{p.defaults}, p.sectionList()...) {
		for k, lines := range s.values {
			s.joined[k] = strings.TrimRightFunc(strings.Join(lines, "\n"), pyIsSpace)
		}
		s.values = map[string][]string{}
	}
}

func (p *iniParser) sectionList() []*iniSection {
	out := make([]*iniSection, len(p.order))
	for i, name := range p.order {
		out[i] = p.sections[name]
	}
	return out
}

// INIInterpolationError is a configparser interpolation error, which
// Python TTP's load_ini doesn't catch: loading the tag raises it.
type INIInterpolationError struct {
	Kind, Msg string
}

func (e *INIInterpolationError) Error() string {
	return fmt.Sprintf("ini: %s: %s (Python TTP raises this when it loads the tag)", e.Kind, e.Msg)
}

// maxINIInterpolationDepth is configparser's MAX_INTERPOLATION_DEPTH.
const maxINIInterpolationDepth = 10

// items is cfgparser.items(section): the DEFAULT options, then the
// section's own, each value interpolated (BasicInterpolation).
func (p *iniParser) items(name string) (map[string]interface{}, []string, error) {
	vals := map[string]string{}
	var keys []string
	for _, k := range p.defaults.keys {
		vals[k] = p.defaults.joined[k]
		keys = append(keys, k)
	}
	if s := p.sections[name]; s != nil {
		for _, k := range s.keys {
			if _, ok := vals[k]; !ok {
				keys = append(keys, k)
			}
			vals[k] = s.joined[k]
		}
	}
	out := make(map[string]interface{}, len(keys))
	for _, k := range keys {
		var b strings.Builder
		if err := iniInterpolate(&b, name, k, vals[k], vals, 1); err != nil {
			return nil, nil, err
		}
		out[k] = b.String()
	}
	return out, keys, nil
}

// iniInterpolate is BasicInterpolation._interpolate_some.
func iniInterpolate(b *strings.Builder, section, option, rest string, vals map[string]string, depth int) error {
	if depth > maxINIInterpolationDepth {
		return &INIInterpolationError{"InterpolationDepthError", fmt.Sprintf("Recursion limit exceeded in value substitution: option %q in section %q contains an interpolation key which cannot be substituted in %d steps. Raw value: %q", option, section, maxINIInterpolationDepth, vals[option])}
	}
	for rest != "" {
		p := strings.IndexByte(rest, '%')
		if p < 0 {
			b.WriteString(rest)
			return nil
		}
		b.WriteString(rest[:p])
		rest = rest[p:]
		c := ""
		if len(rest) > 1 {
			c = rest[1:2]
		}
		switch c {
		case "%":
			b.WriteByte('%')
			rest = rest[2:]
		case "(":
			// _KEYCRE: %\(([^)]+)\)s
			end := strings.IndexByte(rest, ')')
			if end < 3 || end+1 >= len(rest) || rest[end+1] != 's' {
				return &INIInterpolationError{"InterpolationSyntaxError", fmt.Sprintf("bad interpolation variable reference %q", rest)}
			}
			v := rest[2:end]
			rest = rest[end+2:]
			val, ok := vals[v]
			if !ok {
				return &INIInterpolationError{"InterpolationMissingOptionError", fmt.Sprintf("Bad value substitution: option %q in section %q contains an interpolation key %q which is not a valid option name. Raw value: %q", option, section, v, vals[option])}
			}
			if strings.Contains(val, "%") {
				if err := iniInterpolate(b, section, option, val, vals, depth+1); err != nil {
					return err
				}
			} else {
				b.WriteString(val)
			}
		default:
			return &INIInterpolationError{"InterpolationSyntaxError", fmt.Sprintf("'%%' must be followed by '%%' or '(', found: %q", rest)}
		}
	}
	return nil
}

// universalNewlines is text as Python's open() reads it by default: "\r\n"
// and "\r" become "\n". configparser's read(file) reads an include= file
// so; read_string, which reads a tag's text, splits it on "\n" only.
func universalNewlines(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

// loadINI loads texts, each read in turn into one configparser (the
// include= files first, then the tag's text, as load_ini reads them), and
// records the written order of the sections and their options.
func (l *Loader) loadINI(texts []string) (map[string]interface{}, error) {
	p := newINIParser()
	for _, text := range texts {
		if err := p.read(text); err != nil {
			var re *iniReadError
			if errors.As(err, &re) {
				// load_ini catches it and logs an error; what was read
				// stays.
				how := "stops reading the text there"
				if re.kind == "ParsingError" {
					how = "skips those lines and reads the rest of the text"
				}
				l.Warnings = append(l.Warnings, fmt.Sprintf("ini: %v; Python TTP's configparser %s (it logs an error), and so does gottp", err, how))
				continue
			}
			return nil, err
		}
	}
	result := map[string]interface{}{}
	names := append([]string{"DEFAULT"}, p.order...)
	var top []string
	for _, name := range names {
		items, keys, err := p.items(name)
		if err != nil {
			return nil, err
		}
		if name == "DEFAULT" && len(items) == 0 {
			continue
		}
		result[name] = items
		top = append(top, name)
		if len(keys) > 1 {
			l.recordPath([]interface{}{name}, keys)
		}
	}
	if len(top) > 1 {
		l.top = top
	}
	return result, nil
}

// LoadINI loads INI-formatted variables as Python TTP's load_ini does,
// with Python's configparser (see iniParser).
func (l *Loader) LoadINI(data string) (map[string]interface{}, error) {
	l.order, l.pathOrder, l.top = nil, nil, nil
	return l.loadINI([]string{data})
}
