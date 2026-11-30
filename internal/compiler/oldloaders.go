package compiler

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/internal/variable"
)

// checkOldLoaders checks a template saved by a gottp before v0.3
// (ConfigParserINI unset), whose ini tags were loaded by gottp's own ini
// reader and whose <vars> loaded a bytes literal as text, against the
// loaders of this gottp (#307, #242). The saved values are what the old
// loaders gave, and the template's text, which the new loaders would read,
// isn't saved, so:
//
//   - an ini table whose values show the loaders differ (a [DEFAULT]
//     section beside other sections, which configparser adds to each of
//     them; a "%", which it interpolates; a key outside any section, which
//     it doesn't load) fails the load, rather than parse with values
//     Python TTP doesn't give;
//   - any other ini tag (whose continuation lines or repeated sections
//     the saved values can't show) and a <vars> value that looks like the
//     text the old loader gave for a bytes literal (b"x) add a warning.
//
// Either way, recompiling the template from its text gives TTP's values.
func (t *CompiledTemplate) checkOldLoaders() error {
	for _, child := range t.Templates {
		if err := child.checkOldLoaders(); err != nil {
			return err
		}
	}
	if t.Own != nil {
		if err := t.Own.checkOldLoaders(); err != nil {
			return err
		}
	}
	if t.ConfigParserINI {
		return nil
	}
	const recompile = "the template was saved by a gottp before v0.3, whose ini loader didn't follow Python's configparser as Python TTP's does (#307); recompile it from its text"
	var warn []string
	check := func(tag string, data interface{}) error {
		if reason := oldINIDiffers(data); reason != "" {
			return fmt.Errorf("failed to load template: %s %s: %s", tag, reason, recompile)
		}
		warn = append(warn, tag)
		return nil
	}
	for _, l := range t.Lookups {
		if strings.EqualFold(l.Load, "ini") {
			if err := check(fmt.Sprintf("<lookup name=%q load=\"ini\">", l.Name), l.Data); err != nil {
				return err
			}
		}
	}
	for _, vw := range t.VarsWithName {
		if strings.EqualFold(vw.Attributes["load"], "ini") {
			if err := check(fmt.Sprintf("<vars name=%q load=\"ini\">", vw.Name), vw.Vars); err != nil {
				return err
			}
		}
	}
	for _, o := range t.Outputs {
		if strings.EqualFold(o.Attributes["load"], "ini") {
			if err := check(fmt.Sprintf("<output name=%q load=\"ini\">", o.Name), o.TagLoad); err != nil {
				return err
			}
		}
	}
	for _, in := range t.Inputs {
		if strings.EqualFold(in.Attributes["load"], "ini") {
			warn = append(warn, fmt.Sprintf("<input name=%q load=\"ini\">", in.Name))
		}
	}
	if len(warn) > 0 {
		t.Warnings = append(t.Warnings, fmt.Sprintf("%s: %s, so its values may not be Python TTP's (an indented line that goes on the value above, a section or key written twice); an unnamed <vars load=\"ini\"> can't be told apart and may be affected too", strings.Join(warn, ", "), recompile))
	}
	if names := oldBytesVars(t.Vars); len(names) > 0 {
		t.Warnings = append(t.Warnings, fmt.Sprintf("<vars> %s: the value looks like the text a gottp before v0.3 loaded for a bytes literal (b\"x\"), which now fails the compile (#242); recompile the template from its text", strings.Join(names, ", ")))
	}
	return nil
}

// oldINIDiffers returns why configparser reads the ini data an old gottp
// loaded as data differently, or "" when the data doesn't show it.
func oldINIDiffers(data interface{}) string {
	top, ok := data.(map[string]interface{})
	if !ok {
		return ""
	}
	names := make([]string, 0, len(top))
	for k := range top {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		sect, ok := top[name].(map[string]interface{})
		if !ok {
			return fmt.Sprintf("has the key %q outside any [section], which configparser doesn't load", name)
		}
		if name == "DEFAULT" && len(sect) > 0 && len(top) > 1 {
			return "has a [DEFAULT] section, whose options configparser adds to every section"
		}
		for k, v := range sect {
			if s, ok := v.(string); ok && strings.Contains(s, "%") {
				return fmt.Sprintf("has a %% in [%s] %s, which configparser interpolates", name, k)
			}
		}
	}
	return ""
}

var oldBytesText = regexp.MustCompile(`^(?i:b|rb|br)["']`)

// oldBytesVars names the variables whose value (or a string inside it)
// starts as a bytes literal does.
func oldBytesVars(vars map[string]interface{}) []string {
	var names []string
	var has func(interface{}) bool
	has = func(v interface{}) bool {
		switch x := v.(type) {
		case string:
			return oldBytesText.MatchString(x)
		case map[string]interface{}:
			for _, e := range x {
				if has(e) {
					return true
				}
			}
		case []interface{}:
			for _, e := range x {
				if has(e) {
					return true
				}
			}
		}
		return false
	}
	for k, v := range vars {
		if has(v) {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return names
}

// checkKeyOrderSaved warns, for a template saved by a gottp that didn't
// save the key order of its <vars> dicts and <lookup> tables
// (KeyOrderSaved unset), about those with a dict of more than one key:
// the copies the results get of them (a lookup's add_field, a default=
// dict, set) walk their keys sorted, not in the order they were written,
// which is Python TTP's (#414). Recompiling the template from its text
// gives TTP's order.
func (t *CompiledTemplate) checkKeyOrderSaved() {
	for _, child := range t.Templates {
		child.checkKeyOrderSaved()
	}
	if t.Own != nil {
		t.Own.checkKeyOrderSaved()
	}
	if t.KeyOrderSaved {
		return
	}
	var tags []string
	var vars []string
	for name, v := range t.Vars {
		if hasMultiKeyDict(v, 0) && !hasDictOrder(t.VarsKeyOrder.Var(name)) {
			vars = append(vars, name)
		}
	}
	if len(vars) > 0 {
		sort.Strings(vars)
		tags = append(tags, "<vars> "+strings.Join(vars, ", "))
	}
	for _, l := range t.Lookups {
		if l.KeyOrder == nil && l.TopKeyOrder == nil && hasMultiKeyDict(l.Data, 0) {
			tags = append(tags, fmt.Sprintf("<lookup name=%q>", l.Name))
		}
	}
	if len(tags) > 0 {
		t.Warnings = append(t.Warnings, fmt.Sprintf("%s: the template was saved by a gottp before v0.3, which didn't save the order of their dicts' keys, so the results' copies of them have their keys sorted, not in Python TTP's order (#414); recompile the template from its text", strings.Join(tags, "; ")))
	}
}

// hasDictOrder reports whether o holds a dict's order (not only the
// marks of tuples, variable.TupleMark).
func hasDictOrder(o variable.KeyOrder) bool {
	for _, keys := range o {
		if !(len(keys) == 1 && keys[0] == variable.TupleMark[0]) {
			return true
		}
	}
	return false
}

// hasMultiKeyDict reports whether v is or holds a dict of more than one
// key, whose key order shows.
func hasMultiKeyDict(v interface{}, depth int) bool {
	if depth > 100 {
		return false
	}
	switch x := v.(type) {
	case map[string]interface{}:
		if len(x) > 1 {
			return true
		}
		for _, item := range x {
			if hasMultiKeyDict(item, depth+1) {
				return true
			}
		}
	case []interface{}:
		for _, item := range x {
			if hasMultiKeyDict(item, depth+1) {
				return true
			}
		}
	}
	return false
}
