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

// stampVersion returns the gottp version to stamp a parser with. A
// development build has none, so it can't stamp: the stamp would say
// nothing about which engine vouched for the parser.
func stampVersion() (string, error) {
	v := gottpVersion()
	if v == develVersion {
		return "", broken("this is a development build of gottp, with no version to stamp parsers with; build a released gottp (go install github.com/roc-ops/gottp/cmd/gottp@<version>) or set the version with -ldflags \"-X github.com/roc-ops/gottp/cmd/gottp/internal/cli.Version=<version>\"")
	}
	return v, nil
}

func (e *env) now() time.Time {
	if e.inv.Now != nil {
		return e.inv.Now()
	}
	return time.Now()
}

func runApprove(_ context.Context, e *env, args []string) error {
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
	version, err := stampVersion()
	if err != nil {
		return err
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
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
		if res.Passed && !*dryRun {
			if err := replaceFiles(root, res.Files, false); err != nil {
				return err
			}
		}
		if err := e.json(res); err != nil {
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
	e.printChanges(res.Changes)
	if len(res.Files) == 0 {
		e.printf("Nothing to approve: the approved outputs and the stamp (gottp %s) are already current.\n", version)
		return nil
	}
	if *dryRun {
		for _, f := range res.Files {
			e.printf("would write %s\n", filepath.Join(root, filepath.FromSlash(f.Path)))
		}
		return nil
	}
	if !*yes && !e.confirm(fmt.Sprintf("Approve %s and write %d %s? Type yes to approve: ", id, len(res.Files), plural(len(res.Files), "file", "files"))) {
		return &exitError{code: ExitCheckFailed, msg: "not approved: nothing was written"}
	}
	if err := replaceFiles(root, res.Files, false); err != nil {
		return err
	}
	for _, f := range res.Files {
		e.printf("wrote %s\n", filepath.Join(root, filepath.FromSlash(f.Path)))
	}
	e.printf("approved %s (gottp %s, %s)\n", id, res.GottpVersion, res.Accepted)
	return nil
}

// confirm asks a question on stdout and reads the answer from stdin: only
// "yes" (in any case) agrees; anything else, or no answer, doesn't.
func (e *env) confirm(question string) bool {
	e.printf("%s", question)
	line, err := bufio.NewReader(e.inv.Stdin).ReadString('\n')
	if err != nil && line == "" {
		e.printf("\n")
		return false
	}
	return strings.EqualFold(strings.TrimSpace(line), "yes")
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

// printApproveFailures lists the failures that stop an approval.
func (e *env) printApproveFailures(res *parser.ApproveResult) {
	for _, f := range res.Failures {
		e.printf("FAIL %s\n", describeFailure(f))
	}
	for _, s := range res.Samples {
		var fs []parser.Failure
		fs = append(fs, s.Gate1.Failures...)
		if s.Gate2 != nil {
			fs = append(fs, s.Gate2.Failures...)
		}
		for _, f := range fs {
			e.printf("FAIL %s\n", describeFailure(f))
		}
	}
	for _, f := range res.Warnings {
		e.printf("WARN %s\n", describeFailure(f))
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
	version, err := stampVersion()
	if err != nil {
		return err
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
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
			return err
		}
	}
	if e.format == "json" {
		if err := e.json(res); err != nil {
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
