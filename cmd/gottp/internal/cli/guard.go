package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

func runGuard(ctx context.Context, e *env, args []string) error {
	if len(args) > 0 && args[0] == "accept" {
		return runGuardAccept(ctx, e, args[1:])
	}
	fl := e.flags()
	libFlag := libraryFlag(fl)
	staged := fl.Bool("staged", false, "scan the files staged in git's index (what the next commit holds), not the working folder")
	pos, err := e.parse(fl, args, -1)
	if err != nil {
		return err
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	var fsys fs.FS = os.DirFS(root)
	if *staged {
		if fsys, err = stagedFS(ctx, root); err != nil {
			return err
		}
	}
	var paths []string
	for _, p := range pos {
		paths = append(paths, strings.TrimPrefix(strings.TrimRight(p, "/"), "./"))
	}
	res, err := library.GuardScan(fsys, &guard.Options{Paths: paths})
	if err != nil {
		return broken("%v", err)
	}
	res.SetLibrary(libraryIdentity(fsys))
	if e.format == "json" {
		if err := e.json(res); err != nil {
			return err
		}
	} else {
		e.printGuard(e.inv.Stdout, res, *staged)
	}
	return guardExit(res)
}

// guardExit is exit 3 when the guard found something unaccepted, else exit
// 2 when it couldn't check something, else nil.
func guardExit(res *guard.Result) error {
	switch {
	case len(res.Findings) > 0:
		return &exitError{code: ExitGuardBlocked}
	case len(res.Problems) > 0:
		return &exitError{code: ExitBroken}
	}
	return nil
}

// libraryIdentity returns the library's id and digest, or empty strings
// for what can't be read.
func libraryIdentity(fsys fs.FS) (string, string) {
	var id string
	if data, err := fs.ReadFile(fsys, library.LibraryFile); err == nil {
		if c, err := library.ParseConfig(data); err == nil {
			id = c.ID
		}
	}
	digest, _ := library.Digest(fsys)
	return id, digest
}

// printGuard writes a guard result as text: each finding with its file,
// line, column, kind and masked preview, each problem, and a verdict.
func (e *env) printGuard(w io.Writer, res *guard.Result, staged bool) {
	printFindings(w, res)
	what := "the library"
	if staged {
		what = "the staged files"
	}
	switch {
	case len(res.Findings) > 0:
		fmt.Fprintf(w, "\nThe sample guard blocks %s: %d %s (%d accepted), %d %s scanned.\n", what,
			len(res.Findings), plural(len(res.Findings), "finding", "findings"), res.Accepted, res.Files, plural(res.Files, "file", "files"))
		fmt.Fprintf(w, "Anonymize the values, or accept each safe one: gottp guard accept <file> --value <value> --kind <kind> --reason <why>\n")
	case len(res.Problems) > 0:
		fmt.Fprintf(w, "\nThe sample guard couldn't check %s: %d %s.\n", what, len(res.Problems), plural(len(res.Problems), "problem", "problems"))
	default:
		fmt.Fprintf(w, "The sample guard passes %s: no finding (%d accepted), %d %s scanned.\n", what, res.Accepted, res.Files, plural(res.Files, "file", "files"))
	}
}

// printFindings writes each finding of a guard result, with its file,
// line, column, kind and masked preview, and each problem.
func printFindings(w io.Writer, res *guard.Result) {
	for _, f := range res.Findings {
		where := fmt.Sprintf("%s:%d:%d", f.File, f.Line, f.Column)
		if f.Line == 0 {
			where = f.File + " (name)" // the value is in the file's or folder's name
		}
		if f.Pointer != "" {
			where += " " + f.Pointer
		}
		detail := f.Layer
		if f.Variable != "" {
			detail += " " + f.Variable
		}
		if f.Rule != "" {
			detail += " " + f.Rule
		}
		fmt.Fprintf(w, "BLOCK %s %s %q (%s)\n", where, f.Kind, f.Preview, detail)
	}
	for _, p := range res.Problems {
		fmt.Fprintf(w, "PROBLEM %s: %s\n", p.Path, p.Message)
	}
}

func runGuardAccept(_ context.Context, e *env, args []string) error {
	e.cmd.name = "guard accept"
	e.cmd.args = "[--library <dir>] <file> --value <value> --kind <kind> --reason <text> [--by <name>] [--scope file|parser|library] [--at <time>] [--dry-run]"
	e.cmd.summary = "accept a finding as safe to publish, recording it in guard.yaml"
	fl := e.flags()
	libFlag := libraryFlag(fl)
	value := fl.String("value", "", "the flagged value, exactly")
	kind := fl.String("kind", "", "the finding's kind: "+strings.Join(guard.AcceptKinds(), ", "))
	reason := fl.String("reason", "", "why the value is safe to publish")
	by := fl.String("by", "", "who accepts it (default: git config user.name)")
	scope := fl.String("scope", guard.ScopeFile, "file (this file only), parser (its whole parser) or library (the whole library)")
	at := fl.String("at", "", "when, as an RFC 3339 timestamp (default: now)")
	dryRun := fl.Bool("dry-run", false, "print the file that would be written and write nothing")
	pos, err := e.parse(fl, args, 1)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return broken("name the file the finding is in (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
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
	file, err := libraryPath(root, e.abs(pos[0]))
	if err != nil {
		return err
	}
	if *by == "" {
		name, err := gitOutput(context.Background(), root, "config", "user.name")
		*by = strings.TrimSpace(name)
		if err != nil || *by == "" {
			return broken("who is accepting? pass --by <name>, or set git config user.name")
		}
	}
	if *at == "" {
		*at = time.Now().UTC().Format(time.RFC3339)
	}
	f, err := library.GuardAccept(os.DirFS(root), guard.AcceptRequest{
		File: file, Value: *value, Kind: *kind, Reason: *reason, By: *by, At: *at, Scope: *scope,
	})
	if err != nil {
		return broken("%v", err)
	}
	target := filepath.Join(root, filepath.FromSlash(f.Path))
	before, readErr := os.ReadFile(target)
	if !*dryRun {
		if err := replaceGuardFile(target, f.Data, before, readErr); err != nil {
			return err
		}
	}
	if e.format == "json" {
		return e.json(struct {
			DryRun bool     `json:"dry_run"`
			Files  []string `json:"files"`
		}{*dryRun, []string{f.Path}})
	}
	verb := "wrote"
	if *dryRun {
		verb = "would write"
	}
	e.printf("accepted %s %q for %s\n%s %s\n", *kind, guard.PreviewKind(*kind, *value), file, verb, target)
	return nil
}

// libraryPath returns abs as a slash path relative to root, or an error
// when it is outside the library.
func libraryPath(root, abs string) (string, error) {
	rel, err := filepath.Rel(root, abs)
	if err != nil || !filepath.IsLocal(rel) {
		return "", broken("%s is not inside the library at %s", abs, root)
	}
	return filepath.ToSlash(rel), nil
}

// replaceGuardFile writes guard.yaml atomically (writeNew, or writeTemp then
// a rename, as replaceFiles does), refusing when the file changed since it was read (before, or
// readErr when it didn't exist).
func replaceGuardFile(target string, data, before []byte, readErr error) error {
	now, err := os.ReadFile(target)
	switch {
	case errors.Is(readErr, fs.ErrNotExist) && errors.Is(err, fs.ErrNotExist):
		return writeNew(target, data)
	case readErr == nil && err == nil && bytes.Equal(before, now):
	default:
		return broken("%s changed while gottp was writing it; run the command again", target)
	}
	if fi, err := os.Lstat(target); err != nil || !fi.Mode().IsRegular() {
		return broken("refusing to replace %s: not a regular file", target)
	}
	tmp, err := writeTemp(target, data)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// gitCommand runs git in dir. GIT_DIR and GIT_WORK_TREE are removed from
// its environment: git exports them to a hook (a pre-commit hook running
// gottp guard --staged), and with GIT_DIR set, git takes dir itself as the
// top of the working tree, so a library in a subfolder (in a linked
// worktree above all) would be read wrong. git finds the repository from
// dir instead. GIT_INDEX_FILE stays: in a hook it names the index the
// commit is made from (git commit <paths> uses a temporary one).
func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	env := os.Environ()
	kept := env[:0:0]
	for _, kv := range env {
		if strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "GIT_WORK_TREE=") {
			continue
		}
		kept = append(kept, kv)
	}
	cmd.Env = kept
	return cmd
}

// gitOutput runs git in dir and returns its stdout. Only the CLI calls git.
func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := gitCommand(ctx, dir, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// stagedFS reads the library's files as git's index holds them (what the
// next commit holds) into memory, rooted at the library root. Files only in
// the working folder are left out; a staged file is read as staged.
func stagedFS(ctx context.Context, root string) (fs.FS, error) {
	topOut, err := gitOutput(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, broken("--staged needs a git repository: %v", err)
	}
	top, err := filepath.EvalSymlinks(strings.TrimSpace(topOut))
	if err != nil {
		return nil, err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	prefix, err := filepath.Rel(top, realRoot)
	if err != nil || !filepath.IsLocal(prefix) && prefix != "." {
		return nil, broken("the library %s is not inside the git repository %s", root, top)
	}
	prefix = filepath.ToSlash(prefix)
	// --literal-pathspecs: the library's folder name is a path, never a
	// pattern.
	list, err := gitOutput(ctx, top, "--literal-pathspecs", "ls-files", "--stage", "-z", "--", prefix)
	if err != nil {
		return nil, broken("--staged: %v", err)
	}
	type entry struct{ mode, sha, path string }
	var entries []entry
	for _, rec := range strings.Split(list, "\x00") {
		if rec == "" {
			continue
		}
		meta, p, ok := strings.Cut(rec, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 {
			return nil, broken("--staged: can't read git's index entry %q", rec)
		}
		if f[2] != "0" {
			return nil, broken("--staged: %s has a merge conflict; resolve it first", p)
		}
		rel := p
		if prefix != "." {
			rel = strings.TrimPrefix(p, prefix+"/")
		}
		entries = append(entries, entry{f[0], f[1], rel})
	}
	snap := fstest.MapFS{}
	var blobs []entry
	for _, en := range entries {
		switch en.mode {
		case "160000": // a submodule: not part of the library's files
		case "120000":
			snap[en.path] = &fstest.MapFile{Mode: fs.ModeSymlink}
		default:
			blobs = append(blobs, en)
		}
	}
	if len(blobs) > 0 {
		var in bytes.Buffer
		for _, b := range blobs {
			in.WriteString(b.sha + "\n")
		}
		cmd := gitCommand(ctx, top, "cat-file", "--batch")
		cmd.Stdin = &in
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			return nil, broken("--staged: git cat-file: %v: %s", err, strings.TrimSpace(errb.String()))
		}
		r := bufio.NewReader(&out)
		for _, b := range blobs {
			header, err := r.ReadString('\n')
			if err != nil {
				return nil, broken("--staged: reading %s from git: %v", b.path, err)
			}
			h := strings.Fields(header)
			if len(h) != 3 || h[0] != b.sha {
				return nil, broken("--staged: unexpected git output for %s: %q", b.path, header)
			}
			n, err := strconv.Atoi(h[2])
			if err != nil {
				return nil, broken("--staged: unexpected git output for %s: %q", b.path, header)
			}
			data := make([]byte, n)
			if _, err := io.ReadFull(r, data); err != nil {
				return nil, broken("--staged: reading %s from git: %v", b.path, err)
			}
			if _, err := r.ReadByte(); err != nil {
				return nil, broken("--staged: reading %s from git: %v", b.path, err)
			}
			snap[b.path] = &fstest.MapFile{Data: data, Mode: 0o644}
		}
	}
	// Folders, so the file system lists them.
	for p := range snap {
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			if _, ok := snap[d]; !ok {
				snap[d] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
			}
		}
	}
	return snap, nil
}

// checkReportsPath refuses a failure-report file inside the library (it
// would be a stray file there) or one that exists (writes never overwrite).
func checkReportsPath(root, abs string) (string, error) {
	if rel, err := filepath.Rel(root, abs); err == nil && filepath.IsLocal(rel) {
		return "", broken("--reports %s is inside the library; write failure reports outside it", abs)
	}
	if _, err := os.Lstat(abs); err == nil {
		return "", broken("refusing to overwrite %s", abs)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return abs, nil
}

// exportReports writes a test run's failure reports to target through the
// sample guard (guard.ExportFailureReports, which has no unguarded variant).
// When the guard blocks it writes nothing, lists the findings on stderr and
// returns exit 3.
func (e *env) exportReports(root, target string, res *library.TestResult) error {
	reports := testReports(res)
	name := filepath.Base(target)
	lib, gv := guardFS(os.DirFS(root))
	f, _, err := guard.ExportFailureReports(gv, name, reports)
	if blocked, ok := guard.IsBlocked(err); ok {
		lib.RealGuard(blocked)
		blocked.SetLibrary(res.LibraryID, res.LibraryDigest)
		fmt.Fprintf(e.inv.Stderr, "gottp test: the sample guard blocks writing the failure reports to %s; nothing was written.\n", target)
		e.printGuard(e.inv.Stderr, blocked, false)
		return &exitError{code: ExitGuardBlocked}
	}
	if err != nil {
		return broken("failure reports: %v", err)
	}
	if err := writeNew(target, f.Data); err != nil {
		return err
	}
	fmt.Fprintf(e.inv.Stderr, "wrote %d failure %s to %s\n", len(reports), plural(len(reports), "report", "reports"), target)
	return nil
}

// testReports collects a test run's failure reports.
func testReports(res *library.TestResult) []parser.FailureReport {
	var reports []parser.FailureReport
	for i := range res.Parsers {
		reports = append(reports, res.Parsers[i].Reports...)
	}
	return reports
}

// guardedJSON prints v as JSON only when the sample guard lets it leave
// (guard.CheckOutput over the exact bytes printed): machine output is what
// gets piped, saved and pasted. It is the only way to print a value that
// holds failure reports (e.json refuses one). When the guard blocks it
// prints the guard's result (masked findings) in v's place, says so on
// stderr, and returns exit 3. The text view, for a person at the terminal,
// is local display and isn't guarded.
func (e *env) guardedJSON(root string, v any, id, digest string) error {
	return e.guardedJSONFS(os.DirFS(root), v, id, digest)
}

// guardedJSONFS is guardedJSON for a library that isn't on disk (yet),
// such as a zip being imported.
func (e *env) guardedJSONFS(fsys fs.FS, v any, id, digest string) error {
	show, err := e.checkedJSON(fsys, v, id, digest)
	if err != nil {
		return err
	}
	return show()
}

// checkedJSON is guardedJSONFS in two steps, for a command that must know
// its JSON output may leave before it writes anything: it encodes v and
// runs the guard over it, and returns a function printing it. When the
// guard blocks, it prints the guard's result in v's place and returns the
// exit-3 error (isGuardBlock).
func (e *env) checkedJSON(fsys fs.FS, v any, id, digest string) (func() error, error) {
	data, err := encodeJSON(v)
	if err != nil {
		return nil, err
	}
	lib, gv := guardFS(fsys)
	_, err = checkOutput(gv, "stdout", data)
	if blocked, ok := guard.IsBlocked(err); ok {
		lib.RealGuard(blocked)
		blocked.SetLibrary(id, digest)
		if err := e.json(blocked); err != nil {
			return nil, err
		}
		fmt.Fprintf(e.inv.Stderr, "gottp %s: the sample guard blocks the JSON output, which holds values no guard.yaml accepts; its findings are printed instead (masked). Accept or anonymize them, or use the text output.\n", e.cmd.name)
		return nil, &exitError{code: ExitGuardBlocked}
	}
	if err != nil {
		return nil, broken("the sample guard can't check the JSON output: %v", err)
	}
	return func() error { _, err := e.inv.Stdout.Write(data); return err }, nil
}

// isGuardBlock reports whether err is checkedJSON's exit-3 error.
func isGuardBlock(err error) bool {
	var xe *exitError
	return errors.As(err, &xe) && xe.code == ExitGuardBlocked
}

// checkOutput is guard.CheckOutput; a test replaces it to make the guard
// block a JSON output.
var checkOutput = guard.CheckOutput

// guardFS is what the sample guard checks a library through: its guard
// view (library.Library.GuardView), each software version's parser as a
// parser folder. fsys that holds no library arranged by command (a view
// already, say) is returned as it is, with a nil library.
func guardFS(fsys fs.FS) (*library.Library, fs.FS) {
	lib, err := library.Load(fsys)
	if err != nil && len(lib.Parsers) == 0 {
		return nil, fsys
	}
	return lib, lib.GuardView()
}
