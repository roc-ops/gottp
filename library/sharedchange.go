package library

import (
	"bytes"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// SharedChangeError is the shared-change rule's refusal (ADR 0005): a
// change to a template or draft revision lands in place for the other
// software versions that use it only when every one of them has samples of
// the command, no sample of theirs that didn't fail before fails with it,
// no sample's output changes unless that sample is approved and still
// passes the compare, and the template's provenance is unchanged but for
// gottp_version. WritebackOptions.NewNumber saves the change as a new
// number instead, for the software versions written alone.
type SharedChangeError struct {
	// Changed are the shared files the change would make in place,
	// library paths ("<platform>/commands/<command_stem>/templates/<n>.ttp"),
	// sorted.
	Changed []string
	// Failing are the software versions it reaches and why it may not
	// reach them, sorted by parser, then reason.
	Failing []SharedFailure
	// Warnings are, for information, the gate 1 warnings (an allowlist
	// breach) and load warnings the change would give the versions it
	// reaches that they don't have now.
	Warnings []string
}

// Why a shared change may not reach a software version (SharedFailure).
const (
	// SharedFails: a check (gate 1, gate 2 or the compare) of a sample,
	// or a parser-level check, that didn't fail before fails with it.
	SharedFails = "fails"
	// SharedOutputChanged: a sample's output changes, and it has no
	// approved output (or no longer passes the compare against it).
	SharedOutputChanged = "output changed on unapproved sample"
	// SharedNoLoad: the version's parser doesn't load, before or after
	// the change, so what it does there can't be checked.
	SharedNoLoad = "doesn't load"
	// SharedNoSamples: the version has no samples of the command, so
	// nothing shows the change works for it.
	SharedNoSamples = "no samples"
	// SharedProvenance: the change comes with other provenance for the
	// template than the version has (gottp_version aside): what vouches
	// for its template would change unasked.
	SharedProvenance = "provenance change"
)

// SharedFailure is one software version's parser a shared change reaches
// and may not: Reason is one of the Shared* reasons, and Samples the
// samples it concerns, sorted (empty for no samples, a provenance change,
// or a parser that no longer loads).
type SharedFailure struct {
	Parser  string   `json:"parser"`
	Reason  string   `json:"reason"`
	Samples []string `json:"samples"`
}

func (e *SharedChangeError) Error() string {
	var parts []string
	for _, f := range e.Failing {
		why := f.Reason
		if len(f.Samples) > 0 {
			why += ": " + strings.Join(f.Samples, ", ")
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", f.Parser, why))
	}
	msg := fmt.Sprintf("%s %s shared, and the change may not reach %s, which %s it too: a change to a shared template or draft revision lands for every software version that uses it only when each has samples, none of them fails or changes its output unapproved, and the template's provenance stays. Change it so it holds for them too, or save it as a new number for the software versions you changed, which leaves it as it is for the others (gottp: --new-number; MCP save_parser: new_number)",
		strings.Join(e.Changed, " and "), plural(len(e.Changed), "is", "are"), strings.Join(parts, ", "), plural(len(e.FailingParsers()), "uses", "use"))
	if len(e.Warnings) > 0 {
		msg += ". For information, it would also give them these warnings: " + strings.Join(e.Warnings, "; ")
	}
	return msg
}

// FailingParsers are the parsers of Failing, each once.
func (e *SharedChangeError) FailingParsers() []string {
	var out []string
	for _, f := range e.Failing {
		if len(out) == 0 || out[len(out)-1] != f.Parser {
			out = append(out, f.Parser)
		}
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// claim records that in's write changes template (kind "t") or revision
// ("s") n of its command in place to data for every version using it,
// and reports whether it may: another write of this step that changes it
// in place otherwise can't (it gets its own number instead).
//
// An in-memory mapping (WritebackOptions.InMemory) never claims: the rule
// isn't checked there, so the writing version gets its own number, as
// before the rule, and no other version's view changes.
func (w *writeback) claim(in *intent, kind string, n int, data []byte) bool {
	if w.opts.InMemory || w.opts.noClaims {
		return false
	}
	k := claimKey(in.cdir, kind, n)
	c := w.claims[k]
	if c == nil {
		c = &claim{cdir: in.cdir, kind: kind, n: n, data: data, writers: map[string]bool{}}
		w.claims[k] = c
	} else if !bytes.Equal(c.data, data) {
		return false
	}
	c.writers[in.vdir] = true
	return true
}

// sharedOthers returns, by parser (view folder), the claims each parser
// that this write doesn't write alike is held to: every parser pointing at
// a claimed template or revision before the write and still after it,
// whose own write (if any) didn't ask for the claimed bytes.
func (w *writeback) sharedOthers() map[string][]*claim {
	out := map[string][]*claim{}
	for _, k := range sortedNames(w.claims) {
		c := w.claims[k]
		for dir, p := range w.a.parsers {
			if p.commandDir() != c.cdir {
				continue
			}
			was := p.template
			if c.kind == "s" {
				was = p.schema
			}
			if was != c.n {
				continue
			}
			if in := w.byDir[dir]; in != nil {
				now, wants := in.template, in.desT
				if c.kind == "s" {
					now, wants = in.schema, in.desS
				}
				if now != c.n || bytes.Equal(wants, c.data) && !w.opts.checkWriters {
					continue
				}
			}
			out[dir] = append(out[dir], c)
		}
	}
	return out
}

// sharedFailures checks each parser a claimed change reaches but this
// write doesn't write alike (sharedOthers) before and after the write
// (out), against the shared-change rule (SharedChangeError), and returns
// why it may not reach each one, with the new warnings it would give them.
func (w *writeback) sharedFailures(out []parser.File) ([]SharedFailure, []string, error) {
	others := w.sharedOthers()
	if len(others) == 0 {
		return nil, nil, nil
	}
	after := assemble(guard.OverlayFS(w.a.fsys, out))
	var failing []SharedFailure
	var warnings []string
	for _, dir := range sortedNames(others) {
		fail := func(reason string, samples []string) {
			failing = append(failing, SharedFailure{Parser: dir, Reason: reason, Samples: append([]string{}, samples...)})
		}
		for _, c := range others[dir] {
			if c.kind != "t" {
				continue
			}
			cur := TemplateEntry{}
			if cf := w.a.commands[w.a.parsers[dir].platform+"/"+w.a.parsers[dir].stem]; cf != nil && cf.templates != nil {
				cur = cf.templates.Templates[c.n]
			}
			if now, ok := w.entries[fmt.Sprintf("%s/%d", c.cdir, c.n)]; ok && !sameTemplateEntry(cur, now) {
				fail(SharedProvenance, nil)
			}
		}
		before := checkedParser(w.a, dir, w.opts.YANGDir)
		now := checkedParser(after, dir, w.opts.YANGDir)
		switch {
		case before == nil || now == nil:
			fail(SharedNoLoad, nil)
			continue
		case len(now.p.Samples) == 0:
			fail(SharedNoSamples, nil)
			continue
		}
		var fails, changed []string
		newParserFailure := false
		hadFailure := map[string]bool{}
		for _, x := range before.res.Failures {
			hadFailure[x.Rule+"\x00"+x.Message] = true
		}
		for _, x := range now.res.Failures {
			if !hadFailure[x.Rule+"\x00"+x.Message] {
				newParserFailure = true
			}
		}
		for _, sr := range now.res.Samples {
			// Each check on its own: one that newly fails counts even on
			// a sample another check failed already.
			if newParserFailure || newlyFails(before.steps[sr.Sample], sr) {
				fails = append(fails, sr.Sample)
				continue
			}
			if !bytes.Equal(before.output[sr.Sample], now.output[sr.Sample]) {
				// A changed output is vouched for only by an approved
				// output it still equals.
				if !now.approved[sr.Sample] || sr.Status != parser.StatusPass {
					changed = append(changed, sr.Sample)
				}
			}
		}
		sort.Strings(fails)
		sort.Strings(changed)
		if len(fails) > 0 {
			fail(SharedFails, fails)
		}
		if len(changed) > 0 {
			fail(SharedOutputChanged, changed)
		}
		had := map[string]bool{}
		if before != nil {
			for _, x := range before.res.Warnings {
				had[x.Message] = true
			}
		}
		for _, x := range now.res.Warnings {
			if !had[x.Message] {
				warnings = append(warnings, dir+": "+x.Message)
			}
		}
	}
	had := map[string]bool{}
	for _, x := range w.a.warnings {
		had[x.Path+"\x00"+x.Message] = true
	}
	for _, x := range after.warnings {
		if !had[x.Path+"\x00"+x.Message] {
			warnings = append(warnings, x.Path+": "+x.Message)
		}
	}
	sort.SliceStable(failing, func(i, j int) bool {
		if failing[i].Parser != failing[j].Parser {
			return failing[i].Parser < failing[j].Parser
		}
		return failing[i].Reason < failing[j].Reason
	})
	return failing, warnings, nil
}

// sharedChecked is a parser checked, with each sample's status and output and
// whether it has an approved output.
type sharedChecked struct {
	p        *parser.Parser
	res      *parser.CheckResult
	steps    map[string]parser.SampleResult
	output   map[string][]byte
	approved map[string]bool
}

// newlyFails reports whether a sample's gate 1, gate 2 or compare fails
// now (sr) where it didn't before (was; zero for a new sample).
func newlyFails(was, sr parser.SampleResult) bool {
	if was.Sample == "" {
		return sr.Status == parser.StatusFail
	}
	failed := func(s *parser.StepResult) bool { return s != nil && !s.Passed }
	return failed(&sr.Gate1) && !failed(&was.Gate1) ||
		failed(sr.Gate2) && !failed(was.Gate2) ||
		failed(sr.Compare) && !failed(was.Compare) ||
		sr.Status == parser.StatusFail && was.Status != parser.StatusFail
}

// checkedParser checks the parser at the view folder dir of a and parses
// each of its samples; nil when it isn't put together, doesn't load or
// can't be checked.
func checkedParser(a *assembly, dir string, yangDir fs.FS) *sharedChecked {
	if a.parsers[dir] == nil {
		return nil
	}
	p, err := parser.Load(a.view, dir)
	if err != nil {
		return nil
	}
	p.StandardModules = []fs.FS{a.modules}
	if yangDir != nil {
		p.StandardModules = append(p.StandardModules, yangDir)
	}
	c := checkOne(p)
	if c.err != nil {
		return nil
	}
	out := &sharedChecked{p: p, res: c.res, steps: map[string]parser.SampleResult{}, output: map[string][]byte{}, approved: map[string]bool{}}
	for _, sr := range c.res.Samples {
		out.steps[sr.Sample] = sr
	}
	for _, s := range p.Samples {
		out.approved[s.Name] = s.Expected != nil
		var r *parser.ParseResult
		if len(s.Inputs) > 0 {
			in := map[string][]byte{}
			for _, x := range s.Inputs {
				in[x.Input] = x.Text
			}
			r, err = p.ParseInputs(s.Name, in, nil)
		} else {
			r, err = p.Parse(s.Name, s.Text, nil)
		}
		if err == nil && r != nil {
			out.output[s.Name] = r.Output
		}
	}
	return out
}

// sharedChangeError is the refusal of a write whose shared change may not
// reach the parsers failing.
func (w *writeback) sharedChangeError(failing []SharedFailure, warnings []string) error {
	others := w.sharedOthers()
	set := map[string]bool{}
	for _, f := range failing {
		for _, c := range others[f.Parser] {
			sub, ext := TemplatesDir, ".ttp"
			if c.kind == "s" {
				sub, ext = SchemaDir, ".yang"
			}
			set[fmt.Sprintf("%s/%s/%d%s", c.cdir, sub, c.n, ext)] = true
		}
	}
	return &SharedChangeError{Changed: sortedNames(set), Failing: failing, Warnings: warnings}
}

// untouched checks that a write (out) leaves every software version it
// doesn't write as it was: the same template and revision text, and the
// same template entry. NewNumber's second pass must; anything else is a
// bug, refused rather than written.
func (w *writeback) untouched(out []parser.File) error {
	after := assemble(guard.OverlayFS(w.a.fsys, out))
	read := func(a *assembly, p *assembledParser) (t, s []byte, e TemplateEntry) {
		t, _ = fs.ReadFile(a.fsys, fmt.Sprintf("%s/%s/%d.ttp", p.commandDir(), TemplatesDir, p.template))
		if p.schema != 0 {
			s, _ = fs.ReadFile(a.fsys, fmt.Sprintf("%s/%s/%d.yang", p.commandDir(), SchemaDir, p.schema))
		}
		if c := a.commands[p.platform+"/"+p.stem]; c != nil && c.templates != nil {
			e = c.templates.Templates[p.template]
		}
		return t, s, e
	}
	for _, dir := range sortedNames(w.a.parsers) {
		if w.byDir[dir] != nil {
			continue
		}
		np := after.parsers[dir]
		if np == nil {
			return fmt.Errorf("internal error: a new-number write removed %s", dir)
		}
		t0, s0, e0 := read(w.a, w.a.parsers[dir])
		t1, s1, e1 := read(after, np)
		// gottp_version aside: a stamp updates a template's entry in
		// place for every version that uses it.
		if !bytes.Equal(t0, t1) || !bytes.Equal(s0, s1) || !sameTemplateEntry(e0, e1) {
			return fmt.Errorf("internal error: a new-number write would still change %s's template or revision; nothing is written", dir)
		}
	}
	return nil
}
