package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// runReduce is gottp reduce: guard.Reduce over a sample file (or a
// multi-input parser's captures) for a parser of the library. Every run
// anonymizes with a fresh key, so its fakes match no other run's. It writes
// nothing: the reduced sample goes to stdout (text), or the result
// (--format json), through the sample guard either way. A refused reduction
// exits 1, a guard block 3.
func runReduce(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	fingerprint := fl.String("fingerprint", "", "the `fp1:...` fingerprint of the failure to reduce, when the sample has more than one")
	budget := fl.Int("budget", guard.DefaultReduceBudget, "the most parses the search may run; when it runs out, the smallest reproduction found so far is printed and flagged")
	expectEmpty := fl.Bool("expect-empty", false, "the sample legitimately has nothing to record (as gottp parse takes it)")
	var inputs, emptyInputs stringList
	fl.Var(&inputs, "input", "a multi-input parser's capture, as `name=file`: give one for each declared input, in place of the sample file")
	fl.Var(&emptyInputs, "expect-empty-input", "a multi-input parser's `input` whose capture legitimately has nothing to record; may be given more than once")
	pos, err := e.parse(fl, args, 2)
	if err != nil {
		return err
	}
	multi := len(inputs) > 0
	switch {
	case *budget < 1:
		return broken("--budget must be 1 or more")
	case multi && len(pos) != 1:
		return broken("want a parser, and its captures as --input name=file, with no sample file (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	case !multi && len(pos) != 2:
		return broken("want a parser and a sample file, or a multi-input parser's captures as --input name=file (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	case !multi && len(emptyInputs) > 0:
		return broken("--expect-empty-input marks a capture of a multi-input parser's set: give the captures with --input name=file")
	case multi && *expectEmpty:
		return broken("a multi-input parser's set is marked expect-empty by input: use --expect-empty-input <input>")
	}
	idArg := strings.TrimPrefix(strings.TrimRight(pos[0], "/"), "./")
	id, err := library.ParseID(idArg)
	if err != nil {
		return broken("%v", err)
	}
	if id.Sample != "" {
		return broken("%s names a sample; give the parser, %s, and the sample file", id, id.ParserDir())
	}
	opts := &guard.ReduceOptions{Parser: id.ParserDir(), Fingerprint: *fingerprint, Budget: *budget, ExpectEmpty: *expectEmpty, ExpectEmptyInputs: emptyInputs}
	if multi {
		opts.Inputs = map[string][]byte{}
		for _, in := range inputs {
			name, file, ok := strings.Cut(in, "=")
			if !ok || name == "" || file == "" {
				return broken("--input %q: want name=file", in)
			}
			if _, dup := opts.Inputs[name]; dup {
				return broken("--input %s is given twice", name)
			}
			data, err := os.ReadFile(e.abs(file))
			if err != nil {
				return broken("--input %s: %v", name, err)
			}
			opts.Inputs[name] = data
		}
	} else if opts.Text, err = os.ReadFile(e.abs(pos[1])); err != nil {
		return broken("sample file: %v", err)
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	fsys := os.DirFS(root)
	lib, err := library.Load(fsys)
	if err != nil {
		return loadError(root, err)
	}
	var p *parser.Parser
	for _, q := range lib.Parsers {
		if q.Dir == id.ParserDir() {
			p = q
		}
	}
	switch {
	case p == nil:
		return broken("no parser %s in library %s", id, root)
	case multi && !p.Manifest.MultiInput():
		return broken("%s is a single-command parser: give one sample file, not --input", id)
	case !multi && p.Manifest.MultiInput():
		return broken("%s is a multi-input parser: give a capture of each declared input as --input name=file (%s), not a sample file", id, strings.Join(p.Manifest.InputNames(), ", "))
	}
	// The reduction reads the parser as a parser folder of the library's
	// view, and its files are written as the library's own.
	fsys = lib.GuardView()
	disk := os.DirFS(root)
	res, err := guard.Reduce(fsys, opts)
	if blocked, ok := guard.IsBlocked(err); ok {
		blocked.SetLibrary(lib.Config.ID, "")
		if e.format == "json" {
			if jerr := e.json(blocked); jerr != nil {
				return jerr
			}
		}
		return &exitError{code: ExitGuardBlocked, msg: fmt.Sprintf("the sample guard blocks the reduced sample's result (%d %s), so nothing is printed: gottp guard shows what the template, schema or manifest holds, which the anonymizer doesn't rewrite", len(blocked.Findings), plural(len(blocked.Findings), "finding", "findings"))}
	}
	var re *guard.ReduceError
	if errors.As(err, &re) {
		return &exitError{code: ExitCheckFailed, msg: re.Message}
	}
	if err != nil {
		return broken("%s: %v", id, err)
	}
	digest, err := library.Digest(disk)
	if err != nil {
		return broken("library %s: %v", root, err)
	}
	res.SetLibrary(lib.Config.ID, digest)
	if e.format == "json" {
		return e.guardedJSONFS(guard.OverlayFS(fsys, res.Files), res, lib.Config.ID, digest)
	}
	w := e.inv.Stdout
	if res.Inputs == nil {
		fmt.Fprint(w, res.Input)
	} else {
		names := make([]string, 0, len(res.Inputs))
		for n := range res.Inputs {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Fprintf(w, "--- input %s\n%s", n, res.Inputs[n])
			if t := res.Inputs[n]; t != "" && !strings.HasSuffix(t, "\n") {
				fmt.Fprintln(w)
			}
		}
	}
	f := res.Failure
	fmt.Fprintf(e.inv.Stderr, "gottp reduce: %s (%s) reproduced in %d of %d %s, after %d %s, anonymized\n",
		failureAt(f, multi), f.Fingerprint, res.LinesAfter, res.LinesBefore, plural(res.LinesBefore, "line", "lines"), res.ParseRuns, plural(res.ParseRuns, "parse", "parses"))
	if len(res.DroppedInputs) > 0 {
		fmt.Fprintf(e.inv.Stderr, "gottp reduce: the failure doesn't need input %s, left empty\n", strings.Join(res.DroppedInputs, ", "))
	}
	if res.BudgetExhausted {
		fmt.Fprintf(e.inv.Stderr, "gottp reduce: the budget of %d parses ran out: this is the smallest reproduction found, not a minimal one (raise --budget)\n", res.Budget)
	}
	return nil
}
