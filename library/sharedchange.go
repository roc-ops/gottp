package library

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/parser"
)

// SharedChangeError is the shared-change rule's refusal (ADR 0005): a
// change to a template or draft revision that other software versions
// use too must pass gate 1, gate 2 and the approved-output compare for
// each of them, and these fail with it. WritebackOptions.KeepFailing
// keeps them on the template or revision as it was, under a new number,
// and makes the change for the rest.
type SharedChangeError struct {
	// Changed are the shared files the change makes in place, library
	// paths ("<platform>/commands/<command_stem>/templates/<n>.ttp"),
	// sorted.
	Changed []string
	// Failing are the software versions' parsers that fail with the
	// change, sorted by parser.
	Failing []SharedFailure
}

// SharedFailure is one software version's parser that a shared change
// fails: Samples are the samples that passed (or weren't failing) before
// and fail with it, sorted; empty when the parser as a whole no longer
// loads or fails a parser-level check.
type SharedFailure struct {
	Parser  string   `json:"parser"`
	Samples []string `json:"samples"`
}

func (e *SharedChangeError) Error() string {
	var parts []string
	for _, f := range e.Failing {
		if len(f.Samples) == 0 {
			parts = append(parts, f.Parser)
			continue
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", f.Parser, strings.Join(f.Samples, ", ")))
	}
	return fmt.Sprintf("%s %s shared, and the change fails for %s, which %s it too: a change to a shared template or draft revision must pass gate 1, gate 2 and the compare for every software version that uses it. Change it so it passes for them too, or save it keeping the failing versions on it as it is, under a new number (gottp: --keep-failing; MCP save_parser: keep_failing)",
		strings.Join(e.Changed, " and "), plural(len(e.Changed), "is", "are"), strings.Join(parts, ", "), plural(len(e.Failing), "uses", "use"))
}

// FailingParsers are the parsers of Failing.
func (e *SharedChangeError) FailingParsers() []string {
	out := make([]string, 0, len(e.Failing))
	for _, f := range e.Failing {
		out = append(out, f.Parser)
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// approves reports whether provenance des approves the template where
// cur didn't, or at another time: an accepted time it didn't have.
func approves(cur, des parser.Provenance) bool {
	return des.Accepted != "" && des.Accepted != cur.Accepted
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
	if w.opts.InMemory {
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
			was, now := p.template, p.template
			if c.kind == "s" {
				was, now = p.schema, p.schema
			}
			if was != c.n {
				continue
			}
			if in := w.byDir[dir]; in != nil {
				now = in.template
				wants := in.desT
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
// (out): it fails when a sample that didn't fail before fails after, or
// the parser no longer loads.
func (w *writeback) sharedFailures(out []parser.File) ([]SharedFailure, error) {
	others := w.sharedOthers()
	if len(others) == 0 {
		return nil, nil
	}
	after := assemble(guard.OverlayFS(w.a.fsys, out))
	var failing []SharedFailure
	for _, dir := range sortedNames(others) {
		before := sampleStatuses(w.a, dir)
		now := sampleStatuses(after, dir)
		if now == nil {
			if before != nil {
				failing = append(failing, SharedFailure{Parser: dir, Samples: []string{}})
			}
			continue
		}
		f := SharedFailure{Parser: dir, Samples: []string{}}
		for _, name := range sortedNames(now) {
			if now[name] == parser.StatusFail && (before == nil || before[name] != parser.StatusFail) {
				f.Samples = append(f.Samples, name)
			}
		}
		if len(f.Samples) > 0 {
			failing = append(failing, f)
		}
	}
	return failing, nil
}

// sampleStatuses checks the parser at the view folder dir of a and
// returns each sample's status; a parser-level failure fails every
// sample. Nil when the parser doesn't load or can't be checked.
func sampleStatuses(a *assembly, dir string) map[string]string {
	if a.parsers[dir] == nil {
		return nil
	}
	p, err := parser.Load(a.view, dir)
	if err != nil {
		return nil
	}
	c := checkOne(p)
	if c.err != nil {
		return nil
	}
	out := map[string]string{}
	for _, s := range c.res.Samples {
		out[s.Sample] = s.Status
	}
	return out
}

// sharedChangeError is the refusal of a write whose shared change fails
// for the parsers failing.
func (w *writeback) sharedChangeError(failing []SharedFailure) error {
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
	changed := sortedNames(set)
	sort.Strings(changed)
	return &SharedChangeError{Changed: changed, Failing: failing}
}
