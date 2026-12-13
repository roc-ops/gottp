package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/roc-ops/gottp/cmd/gottp/internal/udiff"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// diffContext is the number of unchanged lines around each change in a
// compare failure's diff, as diff -u shows.
const diffContext = 3

func runTest(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	reportsFlag := fl.String("reports", "", "write the failure reports to this file (a JSON array), through the sample guard; exit 3 and write nothing when it blocks")
	strictFlag := fl.Bool("strict", false, "fail the run (exit 1) on any warning, a parser's gate 1 warning or a library load warning, as on a failure")
	yangFlag := yangDirFlag(fl)
	pos, err := e.parse(fl, args, -1)
	if err != nil {
		return err
	}
	yangDir, err := e.yangDir(yangFlag)
	if err != nil {
		return err
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	reportsPath := ""
	if *reportsFlag != "" {
		if reportsPath, err = checkReportsPath(root, e.abs(*reportsFlag)); err != nil {
			return err
		}
	}
	paths, typed := selectionPaths(pos)
	opts := &library.TestOptions{Paths: paths, YANGDirs: yangDir}
	// A development build has no version a parser could be stamped with,
	// so stamps are compared only for a released gottp.
	if v := gottpVersion(); v != develVersion {
		opts.GottpVersion = v
	}
	res, err := library.Test(os.DirFS(root), opts)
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
		e.printTest(res)
	}
	if reportsPath != "" {
		if err := e.exportReports(root, reportsPath, res); err != nil {
			return err
		}
	}
	if len(res.Problems) > 0 {
		problems := make([]*parser.Problem, len(res.Problems))
		for i := range res.Problems {
			problems[i] = &res.Problems[i]
		}
		return loadError(root, &parser.LoadError{Problems: problems})
	}
	if !res.Passed {
		return &exitError{code: ExitCheckFailed}
	}
	if *strictFlag {
		if err := strictWarnings(res.Summary, e.format == "json"); err != nil {
			return err
		}
	}
	return nil
}

// strictWarnings is --strict's verdict on a run that passed: any warning
// fails it, and the message says how many, of which kind, and where they
// are: listed above in text output, in the JSON result on stdout under
// --format json.
func strictWarnings(s library.TestSummary, asJSON bool) error {
	if s.ParserWarnings+s.LibraryWarnings == 0 {
		return nil
	}
	var parts, where []string
	if s.ParserWarnings > 0 {
		where = append(where, "parsers[].warnings")
		parts = append(parts, fmt.Sprintf("%d %s on %d %s", s.ParserWarnings, plural(s.ParserWarnings, "warning", "warnings"), s.ParsersPassedWithWarnings, plural(s.ParsersPassedWithWarnings, "parser", "parsers")))
	}
	if s.LibraryWarnings > 0 {
		where = append(where, "warnings")
		parts = append(parts, fmt.Sprintf("%d library %s", s.LibraryWarnings, plural(s.LibraryWarnings, "warning", "warnings")))
	}
	at := "listed above"
	if asJSON {
		at = "in the JSON result on stdout, under " + strings.Join(where, " and ")
	}
	return &exitError{code: ExitCheckFailed, msg: fmt.Sprintf("--strict: the run passed with %s (%s); under --strict a warning fails the run: fix each one or report it", strings.Join(parts, " and "), at)}
}

// selectionPaths turns selection arguments into library paths, with a map
// from each back to the argument as typed. Shell completion writes "./"
// before and "/" after a folder; both are dropped.
func selectionPaths(args []string) (paths []string, typed map[string]string) {
	typed = map[string]string{}
	for _, p := range args {
		lp := strings.TrimPrefix(strings.TrimRight(p, "/"), "./")
		if _, ok := typed[lp]; !ok {
			typed[lp] = p
		}
		paths = append(paths, lp)
	}
	return paths, typed
}

// printTest writes a test result as text: each parser's verdict with its
// failures, a unified diff of the pretty-printed JSON for each compare
// failure, then the unapproved samples and the information apart, and a
// summary.
func (e *env) printTest(res *library.TestResult) {
	w := e.inv.Stdout
	fmt.Fprintf(w, "library %s %s\n", orNone(res.LibraryID), orNone(res.LibraryDigest))
	var unapproved []string
	for i := range res.Parsers {
		c := &res.Parsers[i]
		describe := describerFor(c.Parser.MultiInput())
		if c.Unapproved {
			fmt.Fprintf(w, "--   %s (unapproved: its template was generated, by a model or the heuristic generator, and no person has approved it; neither pass nor fail until gottp approve)\n", c.Parser.Path)
			for _, f := range c.Warnings {
				fmt.Fprintf(w, "  WARN %s\n", describe(f))
			}
			continue
		}
		for _, s := range c.Samples {
			if s.Status == parser.StatusUnapproved {
				unapproved = append(unapproved, c.Parser.Path+"/samples/"+s.Sample)
			}
		}
		failed := len(c.Failures) > 0
		for _, s := range c.Samples {
			failed = failed || s.Status == parser.StatusFail
		}
		switch {
		case failed:
			fmt.Fprintf(w, "FAIL %s\n", c.Parser.Path)
			e.printCheckFailures(c)
		case c.Passed:
			fmt.Fprintf(w, "ok   %s (%d %s%s)\n", c.Parser.Path, len(c.Samples), plural(len(c.Samples), "sample", "samples"), warningCount(len(c.Warnings)))
		default:
			fmt.Fprintf(w, "--   %s (unapproved samples, below)\n", c.Parser.Path)
		}
		for _, f := range c.Warnings {
			fmt.Fprintf(w, "  WARN %s\n", describe(f))
		}
	}
	if len(unapproved) > 0 {
		fmt.Fprintf(w, "\nUnapproved (no approved output yet; each counts as a failure):\n")
		for _, u := range unapproved {
			fmt.Fprintf(w, "  %s\n", u)
		}
	}
	if len(res.Information) > 0 {
		fmt.Fprintf(w, "\nInformation (not failures):\n")
		for _, in := range res.Information {
			fmt.Fprintf(w, "  %s: %s\n", in.Parser, in.Message)
		}
	}
	if len(res.Warnings) > 0 {
		fmt.Fprintf(w, "\nWarnings (not failures):\n")
		for _, wn := range res.Warnings {
			fmt.Fprintf(w, "  %s: %s\n", wn.Path, wn.Message)
		}
	}
	if res.SelectionEmpty {
		fmt.Fprintf(w, "\nNo parser matched %s: nothing was checked, so the run fails.\n", strings.Join(res.Paths, ", "))
	}
	s := res.Summary
	fmt.Fprintf(w, "\n%d %s: %d passed", s.Parsers, plural(s.Parsers, "parser", "parsers"), s.ParsersPassed)
	if s.ParsersPassedWithWarnings > 0 {
		fmt.Fprintf(w, " (%d with warnings)", s.ParsersPassedWithWarnings)
	}
	fmt.Fprintf(w, ", %d failed", s.ParsersFailed)
	if s.ParsersUnapproved > 0 {
		fmt.Fprintf(w, ", %d unapproved", s.ParsersUnapproved)
	}
	fmt.Fprintf(w, ". %d %s: %d passed, %d failed, %d unapproved.",
		s.Samples, plural(s.Samples, "sample", "samples"), s.SamplesPassed, s.SamplesFailed, s.SamplesUnapproved)
	if s.Problems > 0 {
		fmt.Fprintf(w, " The library is broken: %d %s (on stderr).", s.Problems, plural(s.Problems, "problem", "problems"))
	}
	fmt.Fprintln(w)
}

// printCheckFailures lists a failing parser's failures, each sample's
// under it, with a diff for each compare failure.
func (e *env) printCheckFailures(c *parser.CheckResult) {
	w := e.inv.Stdout
	describe := describerFor(c.Parser.MultiInput())
	for _, f := range c.Failures {
		fmt.Fprintf(w, "  FAIL %s\n", describe(f))
	}
	reports := map[string]*parser.FailureReport{}
	for i := range c.Reports {
		reports[c.Reports[i].Sample] = &c.Reports[i]
	}
	for _, s := range c.Samples {
		if s.Status != parser.StatusFail {
			continue
		}
		var fs []parser.Failure
		fs = append(fs, s.Gate1.Failures...)
		if s.Gate2 != nil {
			fs = append(fs, s.Gate2.Failures...)
		}
		if s.Compare != nil {
			fs = append(fs, s.Compare.Failures...)
		}
		if why := classMeaning[s.Classification]; why != "" {
			fmt.Fprintf(w, "  %s is %s: %s\n", s.Sample, s.Classification, why)
		}
		if len(fs) == 0 {
			fmt.Fprintf(w, "  FAIL %s: fails with the parser-level failures above\n", s.Sample)
		}
		for _, f := range fs {
			fmt.Fprintf(w, "  FAIL %s\n", describe(f))
			if f.Rule == parser.RuleOutputMismatch {
				if rep := reports[s.Sample]; rep != nil {
					e.printDiff(c, s.Sample, rep)
				}
			}
		}
	}
}

// classMeaning says what each classification of a failing sample means,
// for the human output.
var classMeaning = map[string]string{
	parser.ClassRegression: "its output was approved, and the template, schema or gottp version has changed since",
	parser.ClassDrift:      "added after the template's last change, by this gottp version, and never approved: device output the parser never handled",
	parser.ClassUnknown:    "the library's records can't tell drift from regression",
}

// printDiff writes the unified diff of the pretty-printed approved output
// and output, indented under its failure. A multi-input parser's output
// is named by its sample set's folder.
func (e *env) printDiff(c *parser.CheckResult, sample string, rep *parser.FailureReport) {
	want, err1 := pretty(rep.ApprovedOutput)
	got, err2 := pretty(rep.Output)
	if err1 != nil || err2 != nil {
		return
	}
	expected := c.Parser.Path + "/expected/" + sample + ".json"
	output := c.Parser.Path + "/samples/" + sample + ".txt (output)"
	if c.Parser.MultiInput() {
		output = c.Parser.Path + "/samples/" + sample + "/ (output)"
	}
	d, minimal := udiff.Unified(expected, output, want, got, diffContext)
	if !minimal {
		fmt.Fprintf(e.inv.Stdout, "    (the outputs differ too much for a shortest diff; some changed regions are shown whole)\n")
	}
	for _, l := range strings.SplitAfter(d, "\n") {
		if l != "" {
			fmt.Fprintf(e.inv.Stdout, "    %s", l)
		}
	}
}

// pretty writes JSON indented with sorted keys, keeping each number as
// written (1 and 1.0 stay apart, as the compare keeps them).
func pretty(raw json.RawMessage) (string, error) {
	if raw == nil {
		return "", errors.New("no JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return b.String(), nil
}

// warningCount is the ", N warnings" a passing parser's verdict line
// ends with; empty without a warning.
func warningCount(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(", %d %s", n, plural(n, "warning", "warnings"))
}

func orNone(s string) string {
	if s == "" {
		return "(unknown)"
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
