package parser

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/roc-ops/gottp/internal/macro"
	"github.com/roc-ops/gottp/internal/sandbox"
)

// This file ports Python TTP 0.10.1's <extend> tag (ttp/ttp.py
// _template_class.handle_extend and filter_extend). TTP replaces each
// <extend> tag with the tags of the template it names before it reads the
// template, as if they were written in its place, so gottp does the same
// on the parsed XML elements: the order of <vars>, <group>, <input> and
// the other tags is the order TTP reads them in.
//
// Where TTP's handle_extend drops template content by accident, gottp
// keeps it (see test/comparison/KNOWN_DIFFERENCES.md):
//   - the text after an <extend> tag (TTP loses the tag's XML tail when it
//     replaces the tag);
//   - an <extend> right after an <extend> that adds no tag (TTP removes
//     children of the element it is iterating over, which skips the next
//     one);
//   - the <vars>, <input>, <lookup>, <output> and <macro> tags of a
//     template extended by a top-level extended template (TTP expands
//     extends inside an extended template as if they were inside a group);
//   - an <extend> inside a <g> or <grp> group (TTP expands only those
//     inside <group>).

// maxExtendDepth bounds how deep <extend> tags nest. Python TTP recurses
// until RecursionError when a template extends itself.
const maxExtendDepth = 32

// readExtendTemplate reads the template an <extend template="..."> names
// (see ReadTemplateFile); a path that names no file is an error.
func readExtendTemplate(p sandbox.Policy, path string) (string, error) {
	content, found, err := ReadTemplateFile(p, path)
	if err != nil || found {
		return content, err
	}
	if runtime.GOOS == "js" {
		// The browser editor (editor/wasm) has no file system.
		return "", fmt.Errorf("no file at path %q (in the browser gottp can't read files, so <extend> works only where gottp runs with a file system)", path)
	}
	return "", fmt.Errorf("no file at path %q (Python TTP: \"template.extend: failed load extend tag content at path: %s\")", path, path)
}

// ReadTemplateFile reads the template file path names, as Python TTP's
// load_files finds one: a path to a file, absolute or relative to the
// working directory, or else a path inside the directory the
// TTP_TEMPLATES_DIR environment variable names. found is false when
// neither is a file. Python TTP reads "ttp://path" from the ttp_templates
// package, which gottp doesn't have: gottp looks for the path without
// "ttp://" in those places. An enabled policy (the Sandbox option)
// refuses, before it looks at anything.
func ReadTemplateFile(p sandbox.Policy, path string) (content string, found bool, err error) {
	if err := p.Check(); err != nil {
		return "", false, err
	}
	name := strings.TrimPrefix(path, "ttp://")
	candidates := []string{name}
	// os.path.join keeps an absolute path as it is, so only a relative
	// one is looked for in TTP_TEMPLATES_DIR.
	if dir := p.Getenv("TTP_TEMPLATES_DIR"); dir != "" && !filepath.IsAbs(name) {
		candidates = append(candidates, filepath.Join(dir, name))
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if info, err := p.Stat(c); err != nil || !info.Mode().IsRegular() {
			continue
		}
		b, err := p.ReadFile(c)
		if err != nil {
			return "", true, err
		}
		return string(b), true, nil
	}
	return "", false, nil
}

// extender expands the <extend> tags of one template.
type extender struct {
	// macros are the template's own top-level <macro> tags: Python TTP
	// runs an extend's macro= only from these, loaded before any <extend>
	// is expanded.
	macros   []xmlElement
	registry *macro.MacroRegistry
	language string
	warnings []string
	// policy is the template's side-effect policy.
	policy sandbox.Policy
	// goMacro is Options.GoMacro.
	goMacro func(name string) bool
}

// expandExtends replaces the <extend> tags in a template's root element,
// and in its groups, with the tags of the templates they extend. It
// returns warnings about extended content that is ignored.
//
// An enabled policy (the Sandbox option) fails on the first <extend>,
// before it reads anything.
func expandExtends(root *xmlElement, p sandbox.Policy, goMacro func(string) bool) ([]string, error) {
	x := &extender{policy: p, goMacro: goMacro}
	hasExtend := false
	for _, c := range root.Children {
		switch strings.ToLower(c.XMLName.Local) {
		case "macro":
			x.macros = append(x.macros, c)
		case "extend":
			hasExtend = true
		case "g", "grp", "group":
			hasExtend = hasExtend || containsExtend(c)
		}
	}
	if !hasExtend {
		return nil, nil
	}
	err := x.expand(root, true, "", 0)
	return x.warnings, err
}

// containsExtend reports whether a group holds an <extend> tag, at any
// depth.
func containsExtend(e xmlElement) bool {
	for _, c := range e.Children {
		switch strings.ToLower(c.XMLName.Local) {
		case "extend":
			return true
		case "g", "grp", "group":
			if containsExtend(c) {
				return true
			}
		}
	}
	return false
}

// expand replaces each <extend> child of parent with the extended
// template's tags, and expands the <extend> tags in parent's groups. top
// reports whether parent is the template itself (or a template a
// top-level <extend> extends): inside a group, only an extended template's
// <group> and <extend> tags are loaded. group names the group parent is in,
// for warnings.
//
// The text of an extended template that is only text is added to parent's
// text before its first child tag, as TTP appends it to the element's
// .text.
func (x *extender) expand(parent *xmlElement, top bool, group string, depth int) error {
	offsets := parent.ChildOffsets
	if len(offsets) != len(parent.Children) {
		offsets = make([]int, len(parent.Children))
	}
	headEnd := len(parent.Content)
	if len(offsets) > 0 {
		headEnd = offsets[0]
	}
	var text strings.Builder
	var skip [][2]int // blank tails of the <extend> tags, for elementText
	children := make([]xmlElement, 0, len(parent.Children))
	childOffsets := make([]int, 0, len(parent.Children))
	for i, child := range parent.Children {
		switch strings.ToLower(child.XMLName.Local) {
		case "extend":
			added, extText, isText, err := x.load(child, top, group, depth)
			if err != nil {
				return err
			}
			// TTP drops the tag's tail with the tag (handle_extend).
			// gottp keeps a tail with template lines, so only a blank
			// one is left out of the template's text.
			tailEnd := len(parent.Content)
			if i+1 < len(offsets) {
				tailEnd = offsets[i+1]
			}
			if offsets[i] < tailEnd && tailEnd <= len(parent.Content) && strings.TrimSpace(parent.Content[offsets[i]:tailEnd]) == "" {
				skip = append(skip, [2]int{offsets[i], tailEnd})
			}
			if isText {
				text.WriteString(extText)
				continue
			}
			for _, a := range added {
				children = append(children, a)
				childOffsets = append(childOffsets, offsets[i])
			}
			continue
		case "g", "grp", "group":
			if err := x.expand(&child, false, child.Attrs["name"], depth); err != nil {
				return err
			}
		}
		children = append(children, child)
		childOffsets = append(childOffsets, offsets[i])
	}
	if text.Len() > 0 {
		parent.Content = parent.Content[:headEnd] + text.String() + parent.Content[headEnd:]
		for i := range childOffsets {
			childOffsets[i] += text.Len()
		}
		for i := range skip {
			skip[i][0] += text.Len()
			skip[i][1] += text.Len()
		}
		for i := range parent.SkipText {
			parent.SkipText[i][0] += text.Len()
			parent.SkipText[i][1] += text.Len()
		}
	}
	parent.Children = children
	parent.ChildOffsets = childOffsets
	parent.SkipText = append(parent.SkipText, skip...)
	return nil
}

// load reads, filters and expands the template an <extend> tag names. It
// returns the tags to put in the tag's place, or, when the extended
// template is only text, that text (isText).
func (x *extender) load(ext xmlElement, top bool, group string, depth int) (added []xmlElement, text string, isText bool, err error) {
	path := ext.Attrs["template"]
	if depth >= maxExtendDepth {
		return nil, "", false, fmt.Errorf("<extend template=%q>: extend tags nest more than %d deep; does a template extend itself?", path, maxExtendDepth)
	}
	p := x.policy.For(fmt.Sprintf("<extend template=%q> reads a file", path))
	if p.Skipping() {
		return nil, "", false, nil
	}
	if err := p.Check(); err != nil {
		return nil, "", false, err
	}
	content, err := readExtendTemplate(p, path)
	if err != nil {
		return nil, "", false, fmt.Errorf("<extend template=%q>: %w", path, err)
	}
	if name, ok := ext.Attrs["macro"]; ok {
		if content, err = x.runMacro(name, content); err != nil {
			return nil, "", false, err
		}
	}
	root, _, warnings, err := parseRoot(content)
	if err != nil {
		return nil, "", false, fmt.Errorf("<extend template=%q>: %w", path, err)
	}
	for _, w := range warnings {
		x.warnings = append(x.warnings, fmt.Sprintf("extended template %q: %s", path, w))
	}
	if t, ok := extendedText(root); ok {
		return nil, t, true, nil
	}
	if top && root.Attrs["name"] != "" {
		// A template that is a named <template> becomes a nested
		// template. TTP puts it in place as the child of
		// "<template>\n{text}\n</template>", so its tail is "\n".
		root.Tail, root.HasTail = "\n", true
		return []xmlElement{root}, "", false, nil
	}
	setTails(&root)
	kept, dropped := filterExtend(root.Children, ext.Attrs, top)
	if len(dropped) > 0 {
		x.warnings = append(x.warnings, fmt.Sprintf("<extend template=%q> inside group %q loads only the extended template's <group> and <extend> tags, as in Python TTP: its %s ignored", path, group, dropped))
	}
	holder := xmlElement{Children: kept}
	if err := x.expand(&holder, top, group, depth+1); err != nil {
		return nil, "", false, err
	}
	if line := FirstTextLine(holder.Content); line != "" {
		x.warnings = append(x.warnings, fmt.Sprintf("<extend template=%q>: the text of a template it extends is ignored, as in Python TTP, because %q has tags: %q", path, path, line))
	}
	return holder.Children, "", false, nil
}

// setTails gives each child of an extended template's root the text after
// it in the root as its Tail, which elementText writes after the element
// wherever an <extend> puts it, as TTP's ElementTree keeps an element's
// tail with the element.
func setTails(root *xmlElement) {
	for i := range root.Children {
		if i >= len(root.ChildOffsets) {
			return
		}
		start, end := root.ChildOffsets[i], len(root.Content)
		if i+1 < len(root.ChildOffsets) {
			end = root.ChildOffsets[i+1]
		}
		if start > end || end > len(root.Content) {
			continue
		}
		root.Children[i].Tail, root.Children[i].HasTail = root.Content[start:end], true
	}
}

// extendedText returns the text of an extended template that is only text,
// as Python TTP's handle_extend reads it: a template whose one child tag
// is named _anonymous_, which a template without tags becomes.
func extendedText(root xmlElement) (string, bool) {
	switch {
	case len(root.Children) == 0:
		return root.Content, true
	case len(root.Children) == 1 && root.Children[0].Attrs["name"] == "_anonymous_":
		c := root.Children[0]
		if len(c.ChildOffsets) > 0 {
			return c.Content[:c.ChildOffsets[0]], true
		}
		return c.Content, true
	}
	return "", false
}

// filterExtend picks the extended template's tags that an <extend> tag
// loads (Python TTP filter_extend). At the top level the groups=, inputs=,
// vars=, lookups= and outputs= filters each keep the tags of their kind
// whose name= they list (groups= also takes a group's index among the
// groups, from 0), and every tag without a filter for its kind is kept.
// Inside a group only <group> tags, which groups= filters, and <extend>
// tags are kept; dropped describes the kinds of the other tags.
func filterExtend(children []xmlElement, attrs map[string]string, top bool) (kept []xmlElement, dropped string) {
	list := func(key string) []string {
		var out []string
		for _, s := range strings.Split(attrs[key], ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	has := func(names []string, name string) bool {
		for _, n := range names {
			if n == name {
				return true
			}
		}
		return false
	}
	groups := list("groups")
	groupIndex := 0
	keepGroup := func(name string) bool {
		ok := len(groups) == 0 || has(groups, name) || has(groups, strconv.Itoa(groupIndex))
		groupIndex++
		return ok
	}
	if top {
		if len(attrs) == 1 {
			return children, ""
		}
		inputs, vars, lookups, outputs := list("inputs"), list("vars"), list("lookups"), list("outputs")
		for _, c := range children {
			name := c.Attrs["name"]
			keep := true
			switch tag := strings.ToLower(c.XMLName.Local); {
			case len(inputs) > 0 && (tag == "i" || tag == "in" || tag == "input"):
				keep = has(inputs, name)
			case len(vars) > 0 && (tag == "v" || tag == "vars" || tag == "variables"):
				keep = has(vars, name)
			case len(groups) > 0 && (tag == "g" || tag == "grp" || tag == "group"):
				keep = keepGroup(name)
			case len(lookups) > 0 && tag == "lookup":
				keep = has(lookups, name)
			case len(outputs) > 0 && (tag == "o" || tag == "out" || tag == "output"):
				keep = has(outputs, name)
			}
			if keep {
				kept = append(kept, c)
			}
		}
		return kept, ""
	}
	seen := map[string]bool{}
	for _, c := range children {
		switch tag := strings.ToLower(c.XMLName.Local); tag {
		case "g", "grp", "group":
			if keepGroup(c.Attrs["name"]) {
				kept = append(kept, c)
			}
		case "extend":
			kept = append(kept, c)
		default:
			seen["<"+tag+">"] = true
		}
	}
	if len(seen) == 0 {
		return kept, ""
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	verb := "are"
	if len(names) == 1 {
		verb = "is"
	}
	return kept, strings.Join(names, ", ") + " " + verb
}

// runMacro runs an <extend> tag's macro= on the extended template's text,
// as Python TTP does before it reads that text: a name no macro block of
// the template defines is skipped, with a warning, and a macro that fails
// fails the template (#146). The macro must return the text to use. Python
// TTP also runs a macro added with add_function(scope="macro"); a Go macro
// the caller provides takes a dict, not the text, so naming one fails
// (#295).
func (x *extender) runMacro(name, content string) (string, error) {
	if x.registry == nil {
		x.registry = macro.NewMacroRegistry()
		// The macro language is the first block's that names one, as
		// the runtime's macroLanguage reads it.
		x.language = ""
		for _, m := range x.macros {
			lang := m.Attrs["language"]
			if x.language == "" && lang != "" {
				x.language = lang
			}
			// A macro block that doesn't load fails the compile later
			// (compiler.CompileTemplate checks every block); here its
			// functions are just missing.
			_ = x.registry.RegisterMacro(lang, "", m.Content)
		}
	}
	if x.language == "" {
		x.language = "starlark"
	}
	res, err := x.registry.ExecuteMacro(x.language, name, content, nil)
	if err != nil {
		if errors.Is(err, macro.ErrMacroNotFound) {
			if x.goMacro != nil && x.goMacro(name) {
				return "", fmt.Errorf("<extend macro=%q>: %q is a Go macro (CompileOptions.Functions.Macro or AddFunction with scope \"macro\"), which takes a dict, not the extended template's text; Python TTP runs a macro added with add_function on the text, which gottp can't do with a Go macro: write the macro in the template's <macro> tag", name, name)
			}
			x.warnings = append(x.warnings, fmt.Sprintf("<extend macro=%q>: no <macro> of the template that loads defines %q, so the extended template is used as it is (as in Python TTP); a <macro> that fails to load fails the compile, with its error", name, name))
			return content, nil
		}
		return "", fmt.Errorf("<extend> macro %s failed: %w", name, err)
	}
	s, ok := res.(string)
	if !ok {
		return "", fmt.Errorf("<extend> macro %s returned %T, not the template's text (Python TTP fails to load the template)", name, res)
	}
	return s, nil
}
