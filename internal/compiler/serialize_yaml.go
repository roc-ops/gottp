package compiler

import (
	"crypto/rand"
	"encoding"
	"encoding/hex"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// yaml.v3 (v3.0.1) writes a string with a line break as a literal block
// scalar (|). When the string starts with a space or a line break, it adds
// an indentation indicator, always its indent step (|4), but the indicator
// counts from the parent node's indentation, and inside a sequence ("- k:")
// the content is written fewer columns in than that: the text doesn't load
// ("did not find expected key"), or loads with the wrong value. A macro's
// source (the text after <macro>, which starts with a line break) is
// written this way. A string whose first line starts with a tab is written
// as a literal block with no indicator, which yaml.v3 reads as a tab used
// for indentation and rejects.
//
// Saving as YAML therefore writes each such string double-quoted, which
// yaml.v3 writes and reads exactly. Other strings are written as before, so
// a template that has none is saved as it was, and the loader is unchanged.

// yamlStrings records the strings encodableCopy replaced by placeholders,
// which yamlEncodable then writes double-quoted.
type yamlStrings struct {
	prefix string
	orig   map[string]string // placeholder -> string
}

func newYAMLStrings() (*yamlStrings, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	return &yamlStrings{prefix: "gottp-yaml-str-" + hex.EncodeToString(b[:]) + "-", orig: map[string]string{}}, nil
}

func (ys *yamlStrings) add(s string) string {
	p := fmt.Sprintf("%s%d", ys.prefix, len(ys.orig))
	ys.orig[p] = s
	return p
}

// replace returns a copy of v holding a placeholder when v is a string, or
// a value yaml.v3 writes with its MarshalText (such as a *pyre.Regexp),
// whose text needs quoting.
func (ys *yamlStrings) replace(v reflect.Value) (reflect.Value, bool) {
	t := v.Type()
	if t.Implements(yamlMarshaler) {
		return v, false
	}
	if t.Implements(textMarshaler) {
		if t.Kind() != reflect.Pointer || v.IsNil() || !t.Implements(textUnmarshaler) {
			return v, false
		}
		text, err := v.Interface().(encoding.TextMarshaler).MarshalText()
		if err != nil || !yamlNeedsQuoting(string(text)) {
			return v, false
		}
		n := reflect.New(t.Elem())
		if n.Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(ys.add(string(text)))) != nil {
			return v, false
		}
		return n, true
	}
	if v.Kind() != reflect.String || !yamlNeedsQuoting(v.String()) {
		return v, false
	}
	out := reflect.New(t).Elem()
	out.SetString(ys.add(v.String()))
	return out, true
}

var textUnmarshaler = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()

// yamlNeedsQuoting reports whether yaml.v3 may write s as a block scalar it
// can't read back as s. Strings without a line break, and strings yaml.v3
// writes as base64 (invalid UTF-8), are never block scalars.
func yamlNeedsQuoting(s string) bool {
	if !strings.Contains(s, "\n") || !utf8.ValidString(s) {
		return false
	}
	switch r, _ := utf8.DecodeRuneInString(s); r {
	case ' ', '\t', '\n', '\r', '\u0085', '\u2028', '\u2029':
		return true
	}
	return !yamlBlockRoundTrips(s)
}

// yamlBlockRoundTrips reports whether s, written as yaml.v3 writes a string
// at the depth of a macro's source (a mapping in a sequence in a mapping),
// reads back as s. It is a safety net for any other case the emitter gets
// wrong: in 300,000 random strings with a line break that the rule above
// doesn't quote, it never fired. It checks this one depth only.
func yamlBlockRoundTrips(s string) bool {
	in := map[string][]map[string]string{"a": {{"b": s}}}
	b, err := yaml.Marshal(in)
	if err != nil {
		return false
	}
	var out map[string][]map[string]string
	if yaml.Unmarshal(b, &out) != nil || len(out["a"]) != 1 {
		return false
	}
	return out["a"][0]["b"] == s
}

// yamlEncodable returns the value SaveCompiledTemplate encodes as YAML: the
// encodable copy of compiled, or, when it has strings that need quoting, a
// yaml.Node of it in which they are double-quoted.
func yamlEncodable(compiled *CompiledTemplate) (interface{}, error) {
	ys, err := newYAMLStrings()
	if err != nil {
		return nil, err
	}
	c := encodableCopy(reflect.ValueOf(compiled), ys).Interface()
	if len(ys.orig) == 0 {
		return c, nil
	}
	var n yaml.Node
	if err := n.Encode(c); err != nil {
		return nil, err
	}
	var restore func(*yaml.Node) bool
	restore = func(n *yaml.Node) bool {
		if n.Kind == yaml.ScalarNode {
			if s, ok := ys.orig[n.Value]; ok {
				n.Value, n.Tag, n.Style = s, "!!str", yaml.DoubleQuotedStyle
				return true
			}
			return false
		}
		keyRestored := false
		for i, c := range n.Content {
			if restore(c) && n.Kind == yaml.MappingNode && i%2 == 0 {
				keyRestored = true
			}
		}
		if keyRestored {
			sortMappingByKey(n)
		}
		return false
	}
	restore(&n)
	return &n, nil
}

// sortMappingByKey puts the pairs of the mapping node n in the byte order
// of their keys. yaml.v3 sorted n by the placeholders that stood in for
// some of its keys, whose numbers follow Go's random map order, so without
// this a save wouldn't be repeatable. (yaml.v3's own order can't be asked
// for: its Node.Encode mangles these very keys.) Other mappings keep
// yaml.v3's order.
func sortMappingByKey(n *yaml.Node) {
	type pair struct{ k, v *yaml.Node }
	pairs := make([]pair, 0, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		pairs = append(pairs, pair{n.Content[i], n.Content[i+1]})
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].k.Value < pairs[j].k.Value })
	n.Content = n.Content[:0]
	for _, p := range pairs {
		n.Content = append(n.Content, p.k, p.v)
	}
}
