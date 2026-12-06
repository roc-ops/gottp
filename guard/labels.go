package guard

import (
	"net/netip"
	"regexp"
	"strings"
)

// labelHit is a value standing after a label on a line (lineLabels).
type labelHit struct {
	col   int    // the value's column, 0-based bytes
	name  string // the label's name ("system_name")
	kind  string // the name's kind (defaultSensitive)
	value string
}

var (
	// labelMIBPrefix and labelInstance are an SNMP MIB prefix
	// ("SNMPv2-MIB::") and instance suffix (".0"), dropped from a label word.
	labelMIBPrefix = regexp.MustCompile(`^.*::`)
	labelInstance  = regexp.MustCompile(`(\.\d+)+$`)
	labelSep       = regexp.MustCompile(`[^a-z0-9_]+`)
	labelName      = regexp.MustCompile(`^[a-z][a-z_]*$`)
	// labelSeparator is a token between a label and its value; after "="
	// an SNMP type tag (labelTypeTag: "STRING:", "Hex-STRING:") may follow.
	labelSeparator = regexp.MustCompile(`^(?i:=|:|=>|is|-+)$`)
	labelTypeTag   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*:$`)
)

// normLabel turns a label word into a name: an SNMP MIB prefix and
// instance suffix, and separators, dropped ("SNMPv2-MIB::sysName.0" is
// "sysname", "System" is "system", "host-name" is "host_name").
func normLabel(w string) string {
	w = labelMIBPrefix.ReplaceAllString(w, "")
	w = labelInstance.ReplaceAllString(w, "")
	w = strings.TrimRight(w, ":=")
	w = labelSep.ReplaceAllString(strings.ToLower(w), "_")
	return strings.Trim(w, "_")
}

// lineWord is a word of a line and where it starts and ends (bytes).
type lineWord struct {
	s, e int
	w    string
}

// lineWords splits a line at spaces and tabs.
func lineWords(line string) []lineWord {
	var out []lineWord
	for i := 0; i < len(line); {
		if line[i] == ' ' || line[i] == '\t' {
			i++
			continue
		}
		j := i
		for j < len(line) && line[j] != ' ' && line[j] != '\t' {
			j++
		}
		out = append(out, lineWord{s: i, e: j, w: line[i:j]})
		i = j
	}
	return out
}

// lineLabels returns the value after the label of a line, when the
// label names a sensitive variable (labelKind):
//
//	hostname edge-1                        hostname  edge-1
//	set system host-name edge-1            host_name edge-1
//	System Name: edge-1                    system_name edge-1
//	SNMPv2-MIB::sysName.0 = STRING: edge-1 sysname   edge-1
//
// A label is one to three words at the line's start, one space apart,
// whose names (normLabel) are letters and "_" only; it ends at the first
// word with a colon when one of the first three words (before a
// separator) has one, and a word glued to its value after a colon
// ("Name:edge-1") is two. Separators may
// follow it (=, :, =>, is, dashes, and an SNMP type tag such as STRING:
// after =). The value is the rest of the line, words with one space
// between them (as TTP's ORPHRASE matches): a line whose value has wider
// gaps is a table's, and isn't read. The label's last word, or its last
// two joined ("system_name"), is the name. Of a line's labels the longest
// is taken.
func lineLabels(line string) []labelHit {
	if strings.Contains(line, "{{") || strings.Contains(line, "}}") {
		return nil
	}
	words := lineWords(line)
	// A label ending at a colon: the first word of the first three with
	// one, before a separator ("= STRING:" is a type tag).
	colon := 0
	for i := 0; i < len(words) && i < 3; i++ {
		if labelSeparator.MatchString(words[i].w) {
			break
		}
		if c := gluedColon(words[i].w); c > 0 {
			// "Name:edge-1": the label word and the value.
			w := words[i]
			words = append(words[:i:i], append([]lineWord{{s: w.s, e: w.s + c + 1, w: w.w[:c+1]}, {s: w.s + c + 1, e: w.e, w: w.w[c+1:]}}, words[i+1:]...)...)
		}
		if strings.HasSuffix(words[i].w, ":") {
			colon = i + 1
			break
		}
	}
	var best *labelHit
	for k := 1; k <= 3 && k < len(words); k++ {
		if colon > 0 && k != colon {
			continue
		}
		names := make([]string, k)
		ok := true
		for i := 0; i < k; i++ {
			names[i] = normLabel(words[i].w)
			if !labelName.MatchString(names[i]) || (i > 0 && words[i].s != words[i-1].e+1) {
				ok = false
				break
			}
		}
		if !ok {
			break
		}
		v := k
		if v < len(words) && labelSeparator.MatchString(words[v].w) {
			v++
			if words[v-1].w == "=" && v < len(words)-1 && labelTypeTag.MatchString(words[v].w) {
				v++
			}
		}
		if v >= len(words) {
			continue
		}
		rest := strings.TrimRight(line[words[v].s:], " \t")
		if strings.Contains(rest, "  ") || strings.Contains(rest, "\t") {
			continue
		}
		cands := []string{names[k-1]}
		if k >= 2 {
			cands = append(cands, names[k-2]+"_"+names[k-1])
		}
		for _, name := range cands {
			kind := labelKind(name)
			if kind == "" {
				continue
			}
			// A configuration line ("username jdoe privilege 15"): its
			// value is the keyword's first word.
			cfg := k == 1 && colon == 0 && v == k && configKeywords[names[0]]
			off, val, ok := labelValue(kind, names[:k], rest, cfg)
			if !ok {
				continue
			}
			best = &labelHit{col: words[v].s + off, name: name, kind: kind, value: val}
		}
	}
	if best == nil {
		return nil
	}
	return []labelHit{*best}
}

// gluedColon returns where a word's colon stands when it glues a label
// word of letters to a value ("Name:edge-1", not "SNMPv2-MIB::sysName"
// or "2600::1"), else 0.
func gluedColon(w string) int {
	c := strings.IndexByte(w, ':')
	if c <= 0 || c == len(w)-1 || w[c+1] == ':' || strings.Contains(w, "::") {
		return 0
	}
	for i := 0; i < c; i++ {
		if !(w[i] >= 'a' && w[i] <= 'z' || w[i] >= 'A' && w[i] <= 'Z') {
			return 0
		}
	}
	return c
}

// labelKind is the kind of a label's name: its default kind
// (defaultSensitive), but for a secret's or an email's name (the pattern
// layer's secret-line and email rules find those), and the names too
// common as a label word to name a variable (labelNotNames).
func labelKind(name string) string {
	k := defaultSensitive[name]
	if k == KindSecret || k == KindEmail || labelNotNames[name] {
		return ""
	}
	return k
}

// labelNotNames are default sensitive names that a command's output uses
// as a label word for other things: "Device ID:", "Device: information",
// "Device mem:" (a variable named device is a host name; a label "Device"
// mostly isn't).
var labelNotNames = map[string]bool{"device": true}

// configKeywords are the labels that start a configuration line whose
// value is the first word after them, options following it: "username
// jdoe privilege 15 secret 5 ...", "hostname edge-1".
var configKeywords = map[string]bool{"username": true, "hostname": true}

// labelPlaceholders are the values that stand for no value ("not set",
// "N/A", "<none>", "Primary") or are no value's first word ("and"), lower
// case, brackets and quotes taken off.
var labelPlaceholders = map[string]bool{
	"": true, "none": true, "null": true, "nil": true, "n/a": true, "na": true, "not set": true, "not configured": true,
	"not specified": true, "not advertised": true, "unknown": true, "empty": true, "default": true, "any": true, "all": true,
	"yes": true, "no": true, "true": true, "false": true, "enabled": true, "disabled": true, "on": true, "off": true,
	"primary": true, "secondary": true, "active": true, "standby": true, "information": true, "summary": true,
	"local": true, "remote": true,
	// Words that start a sentence, not a value ("Hostname and Name Server
	// Settings").
	"and": true, "or": true, "not": true, "is": true, "the": true, "to": true, "of": true, "for": true, "name": true,
}

// noValue reports whether v stands for no value (labelPlaceholders),
// or holds no letter or digit.
func noValue(v string) bool {
	t := strings.ToLower(strings.Trim(v, "\"'`()[]<>{},;:"))
	return labelPlaceholders[t] || !hasAlnum(t)
}

// labelValue returns the value after a label of the given kind (label is
// its names), and its offset in rest, when it is one the guard flags:
//
//   - a description: the rest, a leading ":" or run of dots off, unless
//     it is a placeholder, an interface's name alone or as a default
//     description ("GigabitEthernet0/0/1 Interface"), or the label is a
//     system's ("System Description", "sysDescr": a vendor's software
//     banner);
//   - an AS number: the first word, a trailing "," or ";" off, when it
//     reads as one ("65011, local AS 65011");
//   - a host name, domain, serial or username: the rest when it is one
//     word (on a configuration line, configKeywords, its first word), a leading ":" or "#:" and a trailing "," or ";" off, starting
//     with a letter or digit; not a placeholder, a common word
//     (commonWords: "Software"), the label's own name ("sysName" after
//     sysName), a word ending in ":" or holding "..." (another label), an
//     address or a MAC (the pattern layer's), or, for a serial, a word
//     without a digit ("Number").
func labelValue(kind string, label []string, rest string, cfg bool) (int, string, bool) {
	switch kind {
	case KindDescription:
		if len(label) >= 2 && (label[len(label)-2] == "system" || label[len(label)-2] == "sys") || label[len(label)-1] == "sysdescr" {
			return 0, "", false
		}
		off := len(rest) - len(strings.TrimLeft(rest, ":. "))
		d := rest[off:]
		first, tail, _ := strings.Cut(d, " ")
		if noValue(d) || fieldNeverFlagged(kind, d) || (InterfaceShaped(first) && (tail == "" || strings.EqualFold(tail, "interface"))) {
			return 0, "", false
		}
		return off, d, true
	case KindASN:
		w, _, _ := strings.Cut(rest, " ")
		w = strings.TrimRight(w, ",;")
		if _, ok := parseASN(w); !ok || fieldNeverFlagged(kind, w) {
			return 0, "", false
		}
		return 0, w, true
	}
	if cfg {
		rest, _, _ = strings.Cut(rest, " ")
	} else if strings.Contains(rest, " ") {
		return 0, "", false
	}
	off := len(rest) - len(strings.TrimLeft(rest, ":#"))
	w := strings.TrimRight(rest[off:], ",;")
	if w == "" || !isAlnum(w[0]) || noValue(w) || commonWord(w) || fieldNeverFlagged(kind, w) ||
		strings.HasSuffix(w, ":") || strings.Contains(w, "...") || normLabel(w) == label[len(label)-1] {
		return 0, "", false
	}
	if kind == KindSerial && !strings.ContainsAny(w, "0123456789") {
		return 0, "", false
	}
	if _, err := netip.ParseAddr(w); err == nil || addressShaped(w) {
		return 0, "", false
	}
	return off, w, true
}

// LabelValues returns the values after labels (lineLabels) in text, a
// sample or its version evidence, in order, each once with its kind.
func LabelValues(text string) []FoundValue {
	var out []FoundValue
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		for _, h := range labelHits(strings.TrimSuffix(line, "\r")) {
			if !seen[h.value] {
				seen[h.value] = true
				out = append(out, FoundValue{Kind: h.kind, Value: h.value})
			}
		}
	}
	return out
}

// addressShaped reports whether w is, whole, an address or a MAC the
// pattern layer reads (flagged or not: a documentation address is no host
// name either).
func addressShaped(w string) bool {
	if _, ok := parseIPv4(w); ok {
		return true
	}
	for _, re := range []*regexp.Regexp{macColonRe, macDashRe, macDottedRe, macHuaweiRe} {
		if re.FindString(w) == w {
			return true
		}
	}
	return false
}

// labelHits returns the line's label values (lineLabels) but one the
// pattern layer finds as it stands (a dotted host name, an address): its
// finding is the value's.
func labelHits(line string) []labelHit {
	hs := lineLabels(line)
	if len(hs) == 0 {
		return nil
	}
	out := hs[:0]
	for _, h := range hs {
		dup := false
		for _, p := range lineHits(line, false) {
			if p.col == h.col && p.value == h.value {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, h)
		}
	}
	return out
}

// TextValues returns the values the guard reads from a sample's text or
// version evidence without a template, in order, each once: the device
// names in its prompts (PromptHosts), as host names, then the values
// after its labels (LabelValues).
func TextValues(text string) []FoundValue {
	var out []FoundValue
	seen := map[string]bool{}
	for _, w := range PromptHosts(text) {
		seen[w] = true
		out = append(out, FoundValue{Kind: KindHostname, Value: w})
	}
	for _, v := range LabelValues(text) {
		if !seen[v.Value] {
			seen[v.Value] = true
			out = append(out, v)
		}
	}
	return out
}
