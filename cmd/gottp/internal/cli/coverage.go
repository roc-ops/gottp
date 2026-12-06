package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

func runCoverage(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	pos, err := e.parse(fl, args, -1)
	if err != nil {
		return err
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	paths, typed := selectionPaths(pos)
	res, err := library.Coverage(os.DirFS(root), &library.CoverageOptions{Paths: paths})
	var pe *library.PathError
	if errors.As(err, &pe) {
		return broken("%q: %s (want %s)", typed[pe.Path], pe.Reason, library.PathHint)
	}
	if err != nil {
		return broken("library %s: %v", root, err)
	}
	if e.format == "json" {
		if err := e.guardedJSON(root, res, res.LibraryID, res.LibraryDigest); err != nil {
			return err
		}
	} else {
		e.printCoverage(res)
	}
	if len(res.Problems) > 0 {
		problems := make([]*parser.Problem, len(res.Problems))
		for i := range res.Problems {
			problems[i] = &res.Problems[i]
		}
		return loadError(root, &parser.LoadError{Problems: problems})
	}
	if res.SelectionEmpty {
		return broken("no parser matched %s", strings.Join(res.Paths, ", "))
	}
	return nil
}

// printCoverage writes a coverage result as text: each parser's summary
// line, then its gaps (template lines no sample matches, unmatched sample
// lines by number, leaves no approved output fills), and the library's
// summary. Only names, numbers and counts: never sample text.
func (e *env) printCoverage(res *library.CoverageResult) {
	w := e.inv.Stdout
	fmt.Fprintf(w, "library %s %s\n", orNone(res.LibraryID), orNone(res.LibraryDigest))
	for i := range res.Parsers {
		c := &res.Parsers[i]
		if c.Unapproved {
			fmt.Fprintf(w, "--   %s (unapproved: its template was generated and no person has approved it)\n", c.Parser.Path)
			continue
		}
		fmt.Fprintf(w, "%s: %s\n", c.Parser.Path, coverageLine(c.Summary, c.LeavesError == "" && len(c.Leaves) > 0))
		for _, in := range c.Inputs {
			prefix := "  "
			if in.Input != "" {
				fmt.Fprintf(w, "  input %s: %s\n", in.Input, lineSummary(in.Summary))
				prefix = "    "
			}
			for _, tl := range in.TemplateLines {
				if tl.Matches == 0 {
					fmt.Fprintf(w, "%sgap: %s matches no sample line\n", prefix, templateLineName(tl))
				}
			}
			for _, s := range in.Samples {
				switch {
				case s.NotParsed:
					fmt.Fprintf(w, "%s%s: not parsed (its parse failed; gottp test says why)\n", prefix, s.Sample)
				case s.Unmatched > 0:
					fmt.Fprintf(w, "%s%s: %d unmatched %s: %s\n", prefix, s.Sample, s.Unmatched, plural(s.Unmatched, "line", "lines"), joinInts(s.UnmatchedLines))
				}
			}
		}
		if c.LeavesError != "" {
			fmt.Fprintf(w, "  leaves: can't be listed: %s\n", c.LeavesError)
		}
		for _, l := range c.Leaves {
			if !l.Filled {
				fmt.Fprintf(w, "  leaf %s: no approved output fills it\n", l.Path)
			}
		}
	}
	if res.SelectionEmpty {
		fmt.Fprintf(w, "\nNo parser matched %s.\n", strings.Join(res.Paths, ", "))
	}
	s := res.Summary
	fmt.Fprintf(w, "\n%d %s", s.Parsers, plural(s.Parsers, "parser", "parsers"))
	if s.ParsersUnapproved > 0 {
		fmt.Fprintf(w, " (%d unapproved, not counted)", s.ParsersUnapproved)
	}
	fmt.Fprintf(w, ": %s.", coverageLine(s.CoverageSummary, s.Leaves > 0))
	if len(res.Problems) > 0 {
		fmt.Fprintf(w, " The library is broken: %d %s (on stderr).", len(res.Problems), plural(len(res.Problems), "problem", "problems"))
	}
	fmt.Fprintln(w)
}

func coverageLine(s parser.CoverageSummary, leaves bool) string {
	out := lineSummary(s.LineSummary)
	if s.SamplesNotParsed > 0 {
		out += fmt.Sprintf(", %d %s not parsed", s.SamplesNotParsed, plural(s.SamplesNotParsed, "sample", "samples"))
	}
	if leaves {
		out += fmt.Sprintf(", leaves %d/%d filled%s (from %d approved %s)", s.LeavesFilled, s.Leaves, percentText(s.LeavesPercent), s.ApprovedOutputs, plural(s.ApprovedOutputs, "output", "outputs"))
	}
	return out
}

func lineSummary(s parser.LineSummary) string {
	return fmt.Sprintf("template lines %d/%d exercised%s, sample lines %d/%d matched%s, %d ignored%s, %d unmatched",
		s.TemplateLinesExercised, s.TemplateLines, percentText(s.TemplateLinesPercent),
		s.SampleLinesMatched, s.SampleLines, percentText(s.SampleLinesMatchedPercent),
		s.SampleLinesIgnored, percentText(s.SampleLinesIgnoredPercent), s.SampleLinesUnmatched)
}

func percentText(p *float64) string {
	if p == nil {
		return ""
	}
	return fmt.Sprintf(" (%.1f%%)", *p)
}

func templateLineName(tl parser.TemplateLineCoverage) string {
	group := "an unnamed group"
	if tl.Group != "" {
		group = fmt.Sprintf("group %q", tl.Group)
	}
	kind := ""
	if tl.Void {
		kind = "void "
	}
	if tl.Line == 0 {
		return fmt.Sprintf("%sline %d of %s", kind, tl.PatternIndex+1, group)
	}
	return fmt.Sprintf("template line %d (%s%s)", tl.Line, kind, group)
}

func joinInts(ns []int) string {
	s := make([]string, len(ns))
	for i, n := range ns {
		s[i] = fmt.Sprint(n)
	}
	return strings.Join(s, ", ")
}
