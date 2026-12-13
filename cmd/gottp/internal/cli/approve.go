package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	strict := fl.Bool("strict", false, "approve nothing for a parser whose gates pass with warnings: exit 1 and say why")
	yangFlag := yangDirFlag(fl)
	pos, err := e.parse(fl, args, 1)
	if err != nil {
		return err
	}
	yangDir, err := e.yangDir(yangFlag)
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
	if library.IsTemplateRef(idArg) {
		ref, err := library.ParseTemplateRef(idArg)
		if err != nil {
			return broken("%v", err)
		}
		return e.approveTemplate(ctx, ref, *libFlag, *yes, *dryRun, *strict, yangDir)
	}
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
	res, err := library.Approve(os.DirFS(root), id, library.ApproveOptions{GottpVersion: version, Accepted: e.now(), YANGDirs: yangDir})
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

	// --strict refuses a parser whose gates passed with warnings: it
	// approves nothing for it (#887).
	refused := *strict && res.Passed && len(res.Warnings) > 0
	res.Refused = refused
	if e.format == "json" {
		written := false
		if res.Passed && !*dryRun && !refused {
			if err := writeApproval(root, res); err != nil {
				return err
			}
			written = len(res.Files) > 0
		}
		// The result carries failure reports and the approved outputs: it
		// is printed through the sample guard.
		if err := e.guardedJSON(root, res, res.LibraryID, res.LibraryDigest); err != nil {
			if written {
				fmt.Fprintf(e.inv.Stderr, "gottp approve: %s was approved and its files written; only the JSON output is blocked.\n", id)
			}
			return err
		}
		if !res.Passed {
			return &exitError{code: ExitCheckFailed}
		}
		if refused {
			return strictApproveRefusal(res.Parser.Path, len(res.Warnings), "in the JSON result on stdout, under warnings")
		}
		return nil
	}

	if !res.Passed {
		e.printApproveFailures(res)
		return &exitError{code: ExitCheckFailed, msg: fmt.Sprintf("%s fails its gates, so nothing was approved", id)}
	}
	e.printApproveWarnings(res)
	if refused {
		return strictApproveRefusal(res.Parser.Path, len(res.Warnings), "listed above")
	}
	e.printChanges(res.Changes)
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

// strictApproveRefusal is approve --strict's refusal of a parser (or a
// template's versions) whose gates passed with n warnings, which are at.
func strictApproveRefusal(what string, n int, at string) error {
	return &exitError{code: ExitCheckFailed, msg: fmt.Sprintf("--strict: %s passed its gates with %d %s (%s); under --strict a parser with warnings isn't approved, so nothing was approved: fix each one or report it", what, n, plural(n, "warning", "warnings"), at)}
}

// printApproveWarnings lists the warnings of an approval whose gates
// passed, under a line that counts them (as gottp test's verdict line
// does); nothing without a warning. A result with warnings isn't
// finished (#887).
func (e *env) printApproveWarnings(res *parser.ApproveResult) {
	n := len(res.Warnings)
	if n == 0 {
		return
	}
	e.printf("%s passed its gates with %d %s:\n", res.Parser.Path, n, plural(n, "warning", "warnings"))
	describe := describerFor(res.Parser.MultiInput())
	for _, f := range res.Warnings {
		e.printf("  WARN %s\n", describe(f))
	}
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
// multi-input parser's name the sample set (and the capture's input).
func (e *env) printApproveFailures(res *parser.ApproveResult) {
	describe := describerFor(res.Parser.MultiInput())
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
}

func runStamp(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	dryRun := fl.Bool("dry-run", false, "show the parsers that would be stamped and write nothing")
	yangFlag := yangDirFlag(fl)
	pos, err := e.parse(fl, args, -1)
	if err != nil {
		return err
	}
	yangDir, err := e.yangDir(yangFlag)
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
	res, err := library.Stamp(os.DirFS(root), &library.StampOptions{Paths: paths, GottpVersion: version, YANGDirs: yangDir})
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

// approveTemplate approves every software version that uses a template
// (library.ApproveTemplate): addressed by platform, command and number.
func (e *env) approveTemplate(ctx context.Context, ref library.TemplateRef, libFlag string, yes, dryRun, strict bool, yangDir []fs.FS) error {
	version, err := stampVersion(dryRun)
	if err != nil {
		return err
	}
	root, err := e.findLibrary(libFlag)
	if err != nil {
		return err
	}
	unlock, err := e.lockFor(root, dryRun)
	if err != nil {
		return err
	}
	defer unlock()
	res, err := library.ApproveTemplate(os.DirFS(root), ref, library.ApproveOptions{GottpVersion: version, Accepted: e.now(), YANGDirs: yangDir})
	var le *parser.LoadError
	switch {
	case errors.As(err, &le):
		return loadError(root, err)
	case errors.Is(err, library.ErrNoSuchParser):
		return broken("%v in library %s", err, root)
	case err != nil:
		return broken("%s: %v", ref, err)
	}
	if len(res.Parsers) == 0 {
		return &exitError{code: ExitCheckFailed, msg: fmt.Sprintf("no software version that uses %s has samples of it, so nothing was approved", ref)}
	}
	// New outputs are outputs no person has seen: approved only when a
	// person answers the prompt that lists them, never unattended.
	var fresh []string
	for _, n := range res.NewOutputs {
		fresh = append(fresh, fmt.Sprintf("%s: %s", n.Parser, strings.Join(n.Samples, ", ")))
	}
	// --strict approves nothing when a version's gates passed with
	// warnings: the versions share the template, so it is all of them or
	// none (#887). It is checked before the new-outputs question, so
	// --yes fails in one step with the real reason.
	warnings := res.ParserWarnings()
	refused := strict && res.Passed && warnings > 0
	res.Refused = refused
	if len(fresh) > 0 && !dryRun && !refused && (yes || e.format == "json") {
		return broken("approving %s would approve new outputs (%s), which a person must see: run it without --yes or --format json and answer the prompt, or approve each parser on its own (gottp approve <parser>)", ref, strings.Join(fresh, "; "))
	}
	write := func() error {
		digest, err := library.Digest(os.DirFS(root))
		if err != nil || digest != res.LibraryDigest {
			return &exitError{code: ExitCheckFailed, msg: "the library's files changed since approve read them, so nothing was written: run gottp approve again to see the new diff"}
		}
		return replaceFiles(root, res.Files, false)
	}
	if e.format == "json" {
		if res.Passed && !dryRun && !refused {
			if err := write(); err != nil {
				return err
			}
		}
		if err := e.guardedJSON(root, res, res.LibraryID, res.LibraryDigest); err != nil {
			return err
		}
		if !res.Passed {
			return &exitError{code: ExitCheckFailed}
		}
		if refused {
			return strictApproveRefusal(ref.String(), warnings, "in the JSON result on stdout, under parsers[].warnings")
		}
		return nil
	}
	var users []string
	for _, p := range res.Parsers {
		users = append(users, p.Parser.Path)
	}
	if !res.Passed {
		for _, p := range res.Parsers {
			if !p.Passed {
				e.printApproveFailures(p)
			}
		}
		return &exitError{code: ExitCheckFailed, msg: fmt.Sprintf("%s fails its gates for a software version that uses it, so nothing was approved", ref)}
	}
	e.printf("template %s is used by %s\n", ref.Path(), strings.Join(users, ", "))
	for _, sk := range res.Skipped {
		e.printf("  %s: %s\n", sk.Parser, sk.Reason)
	}
	for _, p := range res.Parsers {
		e.printApproveWarnings(p)
	}
	if refused {
		return strictApproveRefusal(ref.String(), warnings, "listed above")
	}
	e.printChanges(res.Changes)
	for _, f := range fresh {
		e.printf("new approved output for %s\n", f)
	}
	if len(res.Files) == 0 {
		e.printf("Nothing to approve: the approved outputs and the stamp (gottp %s) are already current.\n", version)
		return nil
	}
	if dryRun {
		for _, f := range res.Files {
			e.printf("would write %s\n", filepath.Join(root, filepath.FromSlash(f.Path)))
		}
		return nil
	}
	if !yes {
		question := fmt.Sprintf("Approve %s for %s and write %d %s", ref, strings.Join(users, ", "), len(res.Files), plural(len(res.Files), "file", "files"))
		if len(fresh) > 0 {
			question += ", with the new outputs of " + strings.Join(fresh, "; ")
		}
		ok, err := e.confirm(ctx, question+"? Type yes to approve: ")
		if err != nil || !ok {
			return &exitError{code: ExitCheckFailed, msg: "not approved: nothing was written"}
		}
	}
	if err := write(); err != nil {
		return err
	}
	for _, f := range res.Files {
		e.printf("wrote %s\n", filepath.Join(root, filepath.FromSlash(f.Path)))
	}
	e.printf("approved %s for %s (gottp %s)\n", ref, strings.Join(users, ", "), version)
	return nil
}
