package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/roc-ops/gottp/cmd/gottp/internal/udiff"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// gottp approve and gottp stamp are person steps (library.PersonSteps): a
// person runs them from the terminal, or a script a person wrote with
// --yes. Never offer them over MCP.

// develBuildHint is how to build a gottp that has a version: from the
// repository root, setting Version with -ldflags. (go install …@<version>
// doesn't work while cmd/gottp's go.mod has a replace; see
// CONTRIBUTING.md.)
const develBuildHint = `go build -C cmd/gottp -ldflags "-X github.com/roc-ops/gottp/cmd/gottp/internal/cli.Version=<version>" -o gottp .`

// stampVersion returns the gottp version to stamp a parser with. A
// development build has none, so it can't stamp: the stamp would say
// nothing about which engine vouched for the parser. With dryRun nothing
// is written, so a development build may go on, showing (devel) as the
// stamp.
func stampVersion(dryRun bool) (string, error) {
	v := gottpVersion()
	if v == develVersion && !dryRun {
		return "", broken("this is a development build of gottp, with no version to stamp parsers with (--dry-run still works). Build one with a version, from the repository root:\n  %s\n(see CONTRIBUTING.md)", develBuildHint)
	}
	return v, nil
}

func (e *env) now() time.Time {
	if e.inv.Now != nil {
		return e.inv.Now()
	}
	return time.Now()
}

func runApprove(ctx context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	yes := fl.Bool("yes", false, "approve without asking (for a script a person runs deliberately)")
	dryRun := fl.Bool("dry-run", false, "show the diff and the files that would be written, and write nothing")
	pos, err := e.parse(fl, args, 1)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return broken("want a parser or a sample (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}
	if e.format == "json" && !*yes && !*dryRun {
		return broken("--format json can't ask for confirmation: pass --yes or --dry-run")
	}
	idArg := strings.TrimPrefix(strings.TrimRight(pos[0], "/"), "./")
	id, err := library.ParseID(idArg)
	if err != nil {
		return broken("%v", err)
	}
	version, err := stampVersion(*dryRun)
	if err != nil {
		return err
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	// The write lock, before the library is read: held until the last
	// file is in place, and released on every return.
	unlock, err := e.lockFor(root, *dryRun)
	if err != nil {
		return err
	}
	defer unlock()
	res, err := library.Approve(os.DirFS(root), id, library.ApproveOptions{GottpVersion: version, Accepted: e.now()})
	var le *parser.LoadError
	switch {
	case errors.As(err, &le):
		return loadError(root, err)
	case errors.Is(err, library.ErrNoSuchParser):
		return broken("no parser %s in library %s", id.ParserDir(), root)
	case errors.Is(err, parser.ErrNoSuchSample):
		return broken("no sample %s in library %s (want %s)", id, root, id.ParserDir()+"/samples/<name>")
	case err != nil:
		return broken("%s: %v", id, err)
	}

	if e.format == "json" {
		written := false
		if res.Passed && !*dryRun {
			if err := writeApproval(root, res); err != nil {
				return err
			}
			written = len(res.Files) > 0
		}
		// The result carries failure reports and the approved outputs: it
		// is printed through the sample guard. A multi-input parser's
		// approved outputs come from captures the guard can't check by
		// variable yet, so they are withheld.
		var out any = res
		if multiInput(res) {
			out = withheldApproval(res, *dryRun)
		}
		if err := e.guardedJSON(root, out, res.LibraryID, res.LibraryDigest); err != nil {
			if written {
				fmt.Fprintf(e.inv.Stderr, "gottp approve: %s was approved and its files written; only the JSON output is blocked.\n", id)
			}
			return err
		}
		if !res.Passed {
			return &exitError{code: ExitCheckFailed}
		}
		return nil
	}

	if !res.Passed {
		e.printApproveFailures(res)
		return &exitError{code: ExitCheckFailed, msg: fmt.Sprintf("%s fails its gates, so nothing was approved", id)}
	}
	if multiInput(res) {
		e.printWithheldChanges(res.Changes, *dryRun)
	} else {
		e.printChanges(res.Changes)
	}
	e.printCaptureWarnings(res)
	if res.StampKept != "" {
		e.printf("The stamp is kept: %s.\n", res.StampKept)
	}
	if len(res.Files) == 0 {
		if res.StampKept != "" {
			e.printf("Nothing to approve: the approved output is already current.\n")
		} else {
			e.printf("Nothing to approve: the approved outputs and the stamp (gottp %s) are already current.\n", version)
		}
		return nil
	}
	if *dryRun {
		if version == develVersion {
			fmt.Fprintf(e.inv.Stderr, "gottp approve: this is a development build, so the stamp shown is %s; a real approval needs a gottp with a version\n", develVersion)
		}
		for _, f := range res.Files {
			e.printf("would write %s\n", filepath.Join(root, filepath.FromSlash(f.Path)))
		}
		return nil
	}
	if !*yes {
		ok, err := e.confirm(ctx, fmt.Sprintf("Approve %s and write %d %s? Type yes to approve: ", id, len(res.Files), plural(len(res.Files), "file", "files")))
		if err != nil {
			return &exitError{code: ExitCheckFailed, msg: "not approved (interrupted): nothing was written"}
		}
		if !ok {
			return &exitError{code: ExitCheckFailed, msg: "not approved: nothing was written"}
		}
	}
	if err := writeApproval(root, res); err != nil {
		return err
	}
	for _, f := range res.Files {
		e.printf("wrote %s\n", filepath.Join(root, filepath.FromSlash(f.Path)))
	}
	if res.StampKept != "" {
		e.printf("approved %s (%s); the stamp was kept\n", id, res.Accepted)
	} else {
		e.printf("approved %s (gottp %s, %s)\n", id, res.GottpVersion, res.Accepted)
	}
	return nil
}

// writeApproval writes an approval's files, but only if the library still
// holds exactly what was approved: a file changed since (say, while the
// question waited for an answer) would otherwise be overwritten with an
// approval of something the person never saw.
func writeApproval(root string, res *parser.ApproveResult) error {
	digest, err := library.Digest(os.DirFS(root))
	if err != nil || digest != res.LibraryDigest {
		return &exitError{code: ExitCheckFailed, msg: "the library's files changed since approve read them, so nothing was written: run gottp approve again to see the new diff"}
	}
	return replaceFiles(root, res.Files, false)
}

// confirm asks a question on stderr, so stdout keeps only the diff, and
// reads the answer from stdin: only "yes" (in any case) agrees; anything
// else, or no answer, doesn't. When ctx is cancelled (Ctrl-C) before an
// answer comes, it returns ctx's error: that's no approval either.
func (e *env) confirm(ctx context.Context, question string) (bool, error) {
	fmt.Fprint(e.inv.Stderr, question)
	if err := ctx.Err(); err != nil {
		fmt.Fprintln(e.inv.Stderr)
		return false, err
	}
	type answer struct {
		line string
		err  error
	}
	// The read can't be interrupted; on cancel it's left behind, and the
	// command exits.
	got := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(e.inv.Stdin).ReadString('\n')
		got <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		fmt.Fprintln(e.inv.Stderr)
		return false, ctx.Err()
	case a := <-got:
		if a.err != nil && a.line == "" {
			fmt.Fprintln(e.inv.Stderr)
			return false, nil
		}
		return strings.EqualFold(strings.TrimSpace(a.line), "yes"), nil
	}
}

// MultiInputApproveNote is what approve prints, in place of the approved
// outputs and their diffs, for a multi-input parser: its outputs come from
// captures, and the sample guard can't check a set of captures by variable
// yet (#477 slice 4), so a value from a capture would leave unchecked.
// The files themselves are written in full: dryRun words the note for
// --dry-run, which writes nothing.
func MultiInputApproveNote(dryRun bool) string {
	files := "approving writes the files in full"
	if dryRun {
		files = "--dry-run writes nothing; approving without it writes the files in full"
	}
	return "a multi-input parser's approved outputs are withheld from approve's output (only each file's path, status and line counts are shown) until the sample guard checks sample sets (slice 4 of #477); " + files + ". To see an output on this machine, run gottp parse <parser> --input <input>=<file>... or open the file."
}

// MultiInputFailureNote is what approve and test print in text, after a
// multi-input parser's failures and warnings, in place of their messages
// and output diffs: a message or a diff can quote a capture's values,
// which the sample guard can't check by variable yet (#477 slice 4).
const MultiInputFailureNote = "a multi-input parser's failure messages and output diffs are withheld from the text output (only each failure's rule, sample set, input and line, and each diff's line counts, are shown) until the sample guard checks sample sets (slice 4 of #477). To see them on this machine, run gottp parse <parser> --input <input>=<file>..."

// multiInput reports whether res is an approval of a multi-input parser.
func multiInput(res *parser.ApproveResult) bool {
	return res.Parser.Name != ""
}

// withheldChange is a parser.Change with its texts and differences left
// out: the file's path, status and how many lines it adds and removes.
type withheldChange struct {
	Path         string `json:"path"`
	Sample       string `json:"sample,omitempty"`
	Status       string `json:"status"`
	LinesAdded   int    `json:"lines_added"`
	LinesRemoved int    `json:"lines_removed"`
}

// withheldChanges are changes with their texts withheld.
func withheldChanges(changes []parser.Change) []withheldChange {
	out := make([]withheldChange, len(changes))
	for i, c := range changes {
		out[i] = withheldChange{Path: c.Path, Sample: c.Sample, Status: c.Status}
		out[i].LinesAdded, out[i].LinesRemoved = lineCounts(c)
	}
	return out
}

// lineCounts returns how many lines c's diff adds and removes.
func lineCounts(c parser.Change) (added, removed int) {
	if c.Status == parser.ChangeUnchanged {
		return 0, 0
	}
	return diffCounts(c.Previous, c.Data)
}

// diffCounts returns how many lines a unified diff from a to b adds and
// removes.
func diffCounts(a, b string) (added, removed int) {
	d, _ := udiff.Unified("a", "b", a, b, 0)
	for i, l := range strings.Split(d, "\n") {
		switch {
		case i < 2 && (strings.HasPrefix(l, "--- ") || strings.HasPrefix(l, "+++ ")):
		case strings.HasPrefix(l, "+"):
			added++
		case strings.HasPrefix(l, "-"):
			removed++
		}
	}
	return added, removed
}

// withheldApproval is approve's JSON result for a multi-input parser: the
// result with each change's data, previous text and differences left out,
// and GuardNote saying why. Approve writes the files as for any parser.
func withheldApproval(res *parser.ApproveResult, dryRun bool) any {
	return struct {
		*parser.ApproveResult
		Changes   []withheldChange `json:"changes"`
		GuardNote string           `json:"guard_note"`
	}{res, withheldChanges(res.Changes), MultiInputApproveNote(dryRun)}
}

// printWithheldChanges is printChanges for a multi-input parser: each
// file's status, path and line counts, with no diff, then
// MultiInputApproveNote.
func (e *env) printWithheldChanges(changes []parser.Change, dryRun bool) {
	for _, c := range withheldChanges(changes) {
		switch c.Status {
		case parser.ChangeUnchanged:
			e.printf("unchanged %s\n", c.Path)
		case parser.ChangeNew:
			e.printf("new       %s (%d %s)\n", c.Path, c.LinesAdded, plural(c.LinesAdded, "line", "lines"))
		default:
			e.printf("changed   %s (+%d -%d %s)\n", c.Path, c.LinesAdded, c.LinesRemoved, plural(c.LinesAdded+c.LinesRemoved, "line", "lines"))
		}
	}
	if len(changes) > 0 {
		e.printf("Note: %s\n", MultiInputApproveNote(dryRun))
	}
}

// printChanges shows each file's diff against the file there now: a
// unified diff, from /dev/null for a new file, or that it's unchanged.
func (e *env) printChanges(changes []parser.Change) {
	for _, c := range changes {
		switch c.Status {
		case parser.ChangeUnchanged:
			e.printf("unchanged %s\n", c.Path)
			continue
		case parser.ChangeNew:
			e.printf("new       %s\n", c.Path)
		default:
			e.printf("changed   %s\n", c.Path)
		}
		from := c.Path
		if c.Status == parser.ChangeNew {
			from = "/dev/null"
		}
		d, minimal := udiff.Unified(from, c.Path, c.Previous, c.Data, diffContext)
		if !minimal {
			e.printf("    (the files differ too much for a shortest diff; some changed regions are shown whole)\n")
		}
		if d == "" {
			continue
		}
		for _, l := range strings.SplitAfter(d, "\n") {
			if l != "" {
				e.printf("    %s", l)
			}
		}
	}
}

// printCaptureWarnings prints on stderr approve's warnings about a
// model-made template's captured values that the guard would miss
// (parser.ApproveResult.CaptureWarnings): by variable and kind, never a
// value. They don't block.
func (e *env) printCaptureWarnings(res *parser.ApproveResult) {
	for _, w := range res.CaptureWarnings {
		name := w.Variable[strings.LastIndex(w.Variable, ".")+1:]
		article := "a"
		if strings.ContainsRune("aeiou", rune(w.Kind[0])) {
			article = "an"
		}
		fmt.Fprintf(e.inv.Stderr, "gottp approve: warning: variable %s captures values that look like %s %s, but this template was generated (a model or the heuristic generator chose its variable names) and the variable has neither a name the sample guard knows nor a sensitive: tag, so the guard and the anonymizer won't find its values. Add a tag to manifest.yaml (sensitive: {%s: %s}), or approve anyway.\n", w.Variable, article, w.Kind, name, w.Kind)
	}
}

// printApproveFailures lists the failures that stop an approval. A
// multi-input parser's show only where each is, then
// MultiInputFailureNote.
func (e *env) printApproveFailures(res *parser.ApproveResult) {
	describe := describeFailure
	if multiInput(res) {
		describe = describeWithheld
	}
	for _, f := range res.Failures {
		e.printf("FAIL %s\n", describe(f))
	}
	for _, s := range res.Samples {
		var fs []parser.Failure
		fs = append(fs, s.Gate1.Failures...)
		if s.Gate2 != nil {
			fs = append(fs, s.Gate2.Failures...)
		}
		for _, f := range fs {
			e.printf("FAIL %s\n", describe(f))
		}
	}
	for _, f := range res.Warnings {
		e.printf("WARN %s\n", describe(f))
	}
	if multiInput(res) {
		e.printf("Note: %s\n", MultiInputFailureNote)
	}
}

func runStamp(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	dryRun := fl.Bool("dry-run", false, "show the parsers that would be stamped and write nothing")
	pos, err := e.parse(fl, args, -1)
	if err != nil {
		return err
	}
	version, err := stampVersion(*dryRun)
	if err != nil {
		return err
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	// The write lock, before the library is read: held until the last
	// file is in place, and released on every return.
	unlock, err := e.lockFor(root, *dryRun)
	if err != nil {
		return err
	}
	defer unlock()
	paths, typed := selectionPaths(pos)
	res, err := library.Stamp(os.DirFS(root), &library.StampOptions{Paths: paths, GottpVersion: version})
	var pe *library.PathError
	if errors.As(err, &pe) {
		return broken("%q: %s (want %s)", typed[pe.Path], pe.Reason, library.PathHint)
	}
	if err != nil {
		return broken("library %s: %v", root, err)
	}
	if !res.Refused && !*dryRun {
		if err := replaceFiles(root, res.Files, false); err != nil {
			var we *writeError
			if errors.As(err, &we) {
				parsers := func(paths []string) string {
					dirs := make([]string, len(paths))
					for i, p := range paths {
						dirs[i] = strings.TrimSuffix(p, "/"+parser.ManifestFile)
					}
					return listOrNone(dirs)
				}
				return broken("writing the stamped manifests failed: %v; stamped: %s; not stamped: %s", we.err, parsers(we.written), parsers(we.notWritten))
			}
			return err
		}
	}
	if e.format == "json" {
		// The result carries the test run's failure reports: it is
		// printed through the sample guard.
		if err := e.guardedJSON(root, res, res.Test.LibraryID, res.Test.LibraryDigest); err != nil {
			if !res.Refused && !*dryRun && len(res.Changes) > 0 {
				fmt.Fprintf(e.inv.Stderr, "gottp stamp: the parsers were stamped; only the JSON output is blocked.\n")
			}
			return err
		}
	} else if res.Refused {
		e.printTest(res.Test)
		e.printf("\nRefusing to stamp: every selected test must pass unchanged first. Nothing was written.\n")
	} else {
		verb := "stamped"
		if *dryRun {
			verb = "would stamp"
		}
		for _, c := range res.Changes {
			e.printf("%s %s (gottp %s)\n", verb, strings.TrimSuffix(c.Path, "/"+parser.ManifestFile), version)
		}
		for _, p := range res.Current {
			e.printf("current %s\n", p)
		}
		e.printf("%d %s %s, %d already current.\n", len(res.Changes), plural(len(res.Changes), "parser", "parsers"), verb, len(res.Current))
	}
	if res.Refused {
		// The runner's exit codes: 2 for a broken library or invocation,
		// else 1.
		if len(res.Test.Problems) > 0 {
			problems := make([]*parser.Problem, len(res.Test.Problems))
			for i := range res.Test.Problems {
				problems[i] = &res.Test.Problems[i]
			}
			return loadError(root, &parser.LoadError{Problems: problems})
		}
		return &exitError{code: ExitCheckFailed}
	}
	return nil
}
