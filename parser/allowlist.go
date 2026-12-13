package parser

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"sort"
	"sync"
)

// Allowlist is one version of the template allowlist: the template features
// a generated template may use. Anything not named here is outside it. gottp
// owns the allowlist as versioned data (parser/allowlists/v<N>.json); a
// parser's provenance records the version it was accepted under, and gate 1
// re-checks it against that version, so a later version never quietly
// changes the verdict on an older parser.
//
// Safety does not come from the allowlist: gate 1 always compiles with
// CompileOptions.Sandbox. The allowlist keeps generated templates to a small
// subset that a model can learn, a person can review and Python TTP runs the
// same way (every feature but the yang group attribute).
type Allowlist struct {
	Version int `json:"version"`
	// Description says where this version came from.
	Description string `json:"description"`
	// Tags are the allowed tags.
	Tags []string `json:"tags"`
	// TagConditions maps an allowed tag to the condition its use must
	// meet (version 4):
	//
	//	sample-legend   <lookup name="NAME"> (load="python" or "json", no
	//	                other attribute) holding a flat text -> text
	//	                table, each KEY -> meaning pair written
	//	                "KEY - meaning" in a line a void group of the same
	//	                template ignores in at least one sample
	//	named-regexes   <vars> (no attribute but load="python") holding
	//	                only regex strings, each compiling in gottp and
	//	                Python TTP and used only as re("NAME")
	//	top-of-template <doc> (no attribute), at most one, first in the
	//	                template (only blank lines and comments before
	//	                it, inside the optional <template> wrapper),
	//	                outside groups, holding text and no tag; gate 1
	//	                never reads its text for meaning (#562)
	TagConditions map[string]string `json:"tag_conditions,omitempty"`
	// TemplateAttributes are the allowed attributes of a <template> tag.
	TemplateAttributes []string `json:"template_attributes"`
	// GroupAttributes maps each allowed group attribute to its allowed
	// values; an empty list allows any value.
	GroupAttributes map[string][]string `json:"group_attributes"`
	// GroupAttributeConditions maps a group attribute to the condition
	// its use must meet:
	//
	//	input-routing  input="<one declared input>" on a multi-input
	//	               parser's top-level group, and nowhere else
	//	               (enforced by gate 1's input-routing rule, which
	//	               fails every template, so not repeated as a
	//	               breach; on a single-command parser the
	//	               attribute is a breach, as in earlier versions)
	GroupAttributeConditions map[string]string `json:"group_attribute_conditions,omitempty"`
	// MaxGroupDepth caps group nesting: a top-level group is depth 1.
	MaxGroupDepth int `json:"max_group_depth"`
	// Functions are the allowed match variable functions and indicators.
	Functions []string `json:"functions"`
	// Conditions maps a function to the condition its use must meet:
	//
	//	literal-argument     one quoted string argument, written inline
	//	void-group-only      only inside a void group (enforced by gate 1's
	//	                     own rules, so not repeated as a breach)
	//	ignored-header-text  a literal argument on a data-group variable,
	//	                     whose text is in a line a void group of the
	//	                     same template ignores in at least one sample
	//	                     (exclude: no regex metacharacter; column,
	//	                     version 5: a header text, matched as plain
	//	                     text, so "Age (sec)" is fine, with no tab or
	//	                     line break, no space at either end and no two
	//	                     spaces in a row)
	//
	//	after-mac-pattern    mac_eui only (version 6, #869): directly after
	//	                     the MAC pattern, which is the variable's only
	//	                     pattern (no other pattern name, no re()), so
	//	                     it only rewrites a MAC the sample holds
	//	                     ("0207.1122.7a73" -> "02:07:11:22:7a:73");
	//	                     after any other text it pads that text out
	//	                     to a MAC the sample never held
	//
	// notequal("HDR") (version 6, #807) is under ignored-header-text with
	// column's header text form: it compares the whole value with plain
	// text, never a regex, so "OK?" is fine. A data line it drops is matched
	// by no template line, so gate 1 reports it as unmatched.
	//
	// column("HDR") (version 5, #836) is gottp only: the value must sit
	// under header cell HDR of the nearest header line above it, or its
	// template line doesn't match (ADR 0007). Python TTP has no column
	// function, so a parser that uses it runs in gottp only.
	Conditions map[string]string `json:"conditions"`
}

// Allowlist conditions (Allowlist.Conditions).
const (
	conditionLiteralArgument   = "literal-argument"
	conditionVoidGroupOnly     = "void-group-only"
	conditionIgnoredHeaderText = "ignored-header-text"
	conditionInputRouting      = "input-routing"
	conditionAddField          = "add-field"
	conditionSampleLegend      = "sample-legend"
	conditionNamedRegexes      = "named-regexes"
	conditionTopOfTemplate     = "top-of-template"
	conditionAfterMACPattern   = "after-mac-pattern"
)

// Functions with a condition of their own (Allowlist.Conditions).
const (
	macEUIFunction   = "mac_eui"
	notequalFunction = "notequal"
	macPatternName   = "MAC"
)

//go:embed allowlists/*.json
var allowlistFiles embed.FS

var (
	allowlistsOnce sync.Once
	allowlists     map[int]*Allowlist
	allowlistsErr  error
)

func loadAllowlists() (map[int]*Allowlist, error) {
	allowlistsOnce.Do(func() {
		allowlists = map[int]*Allowlist{}
		names, err := fs.Glob(allowlistFiles, "allowlists/*.json")
		if err != nil {
			allowlistsErr = err
			return
		}
		for _, name := range names {
			data, err := allowlistFiles.ReadFile(name)
			if err != nil {
				allowlistsErr = err
				return
			}
			var a Allowlist
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&a); err != nil {
				allowlistsErr = fmt.Errorf("%s: %w", name, err)
				return
			}
			if want := fmt.Sprintf("allowlists/v%d.json", a.Version); name != want {
				allowlistsErr = fmt.Errorf("%s: version %d belongs in %s", name, a.Version, want)
				return
			}
			for fn, cond := range a.Conditions {
				switch cond {
				case conditionLiteralArgument, conditionVoidGroupOnly, conditionIgnoredHeaderText, conditionAddField:
				case conditionAfterMACPattern:
					if fn != macEUIFunction {
						allowlistsErr = fmt.Errorf("%s: the %s condition is for %s only, not %s", name, cond, macEUIFunction, fn)
						return
					}
				default:
					allowlistsErr = fmt.Errorf("%s: unknown condition %q for %s", name, cond, fn)
					return
				}
				if !slices.Contains(a.Functions, fn) {
					allowlistsErr = fmt.Errorf("%s: condition for %s, which is not an allowed function", name, fn)
					return
				}
			}
			for tag, cond := range a.TagConditions {
				if (tag != "lookup" || cond != conditionSampleLegend) && (tag != "vars" || cond != conditionNamedRegexes) && (tag != "doc" || cond != conditionTopOfTemplate) {
					allowlistsErr = fmt.Errorf("%s: unknown tag condition %q for <%s>", name, cond, tag)
					return
				}
				if !slices.Contains(a.Tags, tag) {
					allowlistsErr = fmt.Errorf("%s: condition for <%s>, which is not an allowed tag", name, tag)
					return
				}
			}
			for _, tag := range []string{"lookup", "vars", "doc"} {
				// Only a condition makes these tags safe to allow.
				if slices.Contains(a.Tags, tag) && a.TagConditions[tag] == "" {
					allowlistsErr = fmt.Errorf("%s: <%s> is allowed only under a tag condition", name, tag)
					return
				}
			}
			if slices.Contains(a.Functions, macEUIFunction) && a.Conditions[macEUIFunction] != conditionAfterMACPattern {
				allowlistsErr = fmt.Errorf("%s: %s is allowed only under the %s condition", name, macEUIFunction, conditionAfterMACPattern)
				return
			}
			if slices.Contains(a.Functions, notequalFunction) && a.Conditions[notequalFunction] != conditionIgnoredHeaderText {
				allowlistsErr = fmt.Errorf("%s: %s is allowed only under the %s condition", name, notequalFunction, conditionIgnoredHeaderText)
				return
			}
			if slices.Contains(a.Functions, "lookup") && a.Conditions["lookup"] != conditionAddField {
				allowlistsErr = fmt.Errorf("%s: lookup is allowed only under the add-field condition", name)
				return
			}
			for attr, cond := range a.GroupAttributeConditions {
				if cond != conditionInputRouting {
					allowlistsErr = fmt.Errorf("%s: unknown group attribute condition %q for %s", name, cond, attr)
					return
				}
				if _, ok := a.GroupAttributes[attr]; !ok {
					allowlistsErr = fmt.Errorf("%s: condition for group attribute %s, which is not an allowed group attribute", name, attr)
					return
				}
			}
			allowlists[a.Version] = &a
		}
		for v := 1; v <= len(allowlists); v++ {
			if allowlists[v] == nil {
				allowlistsErr = fmt.Errorf("allowlist versions must run 1..%d with no gap: version %d is missing", len(allowlists), v)
				return
			}
		}
	})
	return allowlists, allowlistsErr
}

func mustAllowlists() map[int]*Allowlist {
	a, err := loadAllowlists()
	if err != nil {
		panic("parser: embedded template allowlists: " + err.Error())
	}
	return a
}

// AllowlistVersions returns every template allowlist version this gottp
// knows, in order.
func AllowlistVersions() []int {
	a := mustAllowlists()
	out := make([]int, 0, len(a))
	for v := range a {
		out = append(out, v)
	}
	sort.Ints(out)
	return out
}

// LatestAllowlistVersion returns the newest template allowlist version, the
// one a newly generated template is accepted under.
func LatestAllowlistVersion() int {
	v := AllowlistVersions()
	return v[len(v)-1]
}

// TemplateAllowlist returns a copy of the template allowlist of the given
// version, or an error when this gottp doesn't know that version.
func TemplateAllowlist(version int) (*Allowlist, error) {
	a := mustAllowlists()[version]
	if a == nil {
		return nil, fmt.Errorf("template allowlist version %d is unknown to this gottp (it knows %v)", version, AllowlistVersions())
	}
	c := *a
	c.Tags = slices.Clone(a.Tags)
	c.TemplateAttributes = slices.Clone(a.TemplateAttributes)
	c.Functions = slices.Clone(a.Functions)
	c.Conditions = maps.Clone(a.Conditions)
	c.GroupAttributeConditions = maps.Clone(a.GroupAttributeConditions)
	c.TagConditions = maps.Clone(a.TagConditions)
	c.GroupAttributes = make(map[string][]string, len(a.GroupAttributes))
	for k, v := range a.GroupAttributes {
		c.GroupAttributes[k] = slices.Clone(v)
	}
	return &c, nil
}

func (a *Allowlist) allowsFunction(name string) bool { return slices.Contains(a.Functions, name) }
func (a *Allowlist) allowsTag(name string) bool      { return slices.Contains(a.Tags, name) }
