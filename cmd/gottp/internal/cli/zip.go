package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing/fstest"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// gottp zip export and gottp zip import are person steps
// (library.PersonSteps): never offer them over MCP.

// zipCommands are the subcommands of gottp zip.
var zipCommands = []command{
	{"zip export", "[--library <dir>] [--out <file.zip | dir>] [--anonymize [--by <name>] [--reuse-key]] [--dry-run]", "build a deterministic zip of the whole library through the sample guard, print its digest and write it (a person step)", runZipExport},
	{"zip import", "<file.zip> --into <dir> [--dry-run]", "load a library zip through the library loader and write it into a new, empty folder, or nothing at all (a person step)", runZipImport},
}

func runZip(ctx context.Context, e *env, args []string) error {
	if len(args) > 0 {
		for _, c := range zipCommands {
			if c.name == "zip "+args[0] {
				e.cmd = c
				return c.run(ctx, e, args[1:])
			}
		}
	}
	if len(args) > 0 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help") {
		e.zipUsage(e.inv.Stdout)
		return errHelp
	}
	e.zipUsage(e.inv.Stderr)
	if len(args) == 0 {
		return broken("want a subcommand")
	}
	return broken("unknown subcommand %q", args[0])
}

func (e *env) zipUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	for _, c := range zipCommands {
		fmt.Fprintf(w, "  gottp %s %s\n      %s\n", c.name, c.args, c.summary)
	}
}

func runZipExport(ctx context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	out := fl.String("out", "", "the zip file to write, or an existing folder to write it into (default: <library name>-<first 12 hex of the digest>.zip in the current folder, or next to the library when the current folder is inside it). Never overwrites, and never inside the library")
	anonymize := fl.Bool("anonymize", false, "when the sample guard blocks, export a self-checked anonymized copy instead (with the library's key from 'gottp anonymize key'); the library itself is unchanged")
	reuse := fl.Bool(ReuseKeyFlag, false, "with --anonymize, use the key of this library's id although it was made for another library folder (a moved library, or a fresh clone), and record this folder as its library")
	by := fl.String("by", "", "with --anonymize, who anonymizes, recorded with the fakes in the copy's guard.yaml (default: git config user.name)")
	dryRun := fl.Bool("dry-run", false, "build the zip and run every check, print the digest and where it would go, and write nothing")
	if _, err := e.parse(fl, args, 0); err != nil {
		return err
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	if *by != "" && !*anonymize {
		return broken("--by only applies with --anonymize")
	}
	if *reuse && !*anonymize {
		return broken("--%s only applies with --anonymize", ReuseKeyFlag)
	}

	opts := &library.ZipOptions{}
	var cfg, id, at string
	if *anonymize {
		if id, err = libraryIDOf(root); err != nil {
			return err
		}
		if cfg, err = configRoot(); err != nil {
			return err
		}
		if opts.Key, err = libraryKey(cfg, id, root, *reuse, *dryRun); err != nil {
			return err
		}
		if *by == "" {
			name, err := gitOutput(ctx, root, "config", "user.name")
			*by = strings.TrimSpace(name)
			if err != nil || *by == "" {
				return broken("who is anonymizing? pass --by <name>, or set git config user.name")
			}
		}
		at = e.now().UTC().Truncate(time.Second).Format(time.RFC3339)
		opts.By, opts.At = *by, at
	}

	res, err := library.ExportZip(os.DirFS(root), opts)
	if blocked, ok := guard.IsBlocked(err); ok {
		return e.zipBlocked(root, res, blocked, cfg, at, *dryRun)
	}
	if err != nil {
		var le *parser.LoadError
		if errors.As(err, &le) {
			return loadError(root, err)
		}
		return broken("%v", err)
	}

	target, err := zipTarget(e, root, *out, res.FileName)
	if err != nil {
		return err
	}
	// Machine output is guarded before anything is written: a blocked JSON
	// output writes no zip.
	var printJSON func() error
	if e.format == "json" {
		if printJSON, err = e.checkedJSON(os.DirFS(root), res, res.LibraryID, res.LibraryDigest); err != nil {
			if isGuardBlock(err) {
				fmt.Fprintf(e.inv.Stderr, "gottp %s: nothing was written.\n", e.cmd.name)
			}
			return err
		}
	}
	var stored string
	if !*dryRun {
		if res.Anonymized {
			if stored, err = storeOriginals(cfg, res.LibraryID, at, res.Anonymize, false); err != nil {
				return err
			}
		}
		if err := writeNew(target, res.Zip); err != nil {
			return err
		}
	}
	if printJSON != nil {
		return printJSON()
	}
	if res.Anonymized {
		e.printAnonymize(res.Anonymize, root, *dryRun)
	}
	verb := "wrote"
	if *dryRun {
		verb = "would write"
	}
	e.printf("%s %s (%d %s)\n", verb, target, len(res.Files), plural(len(res.Files), "file", "files"))
	e.printf("digest %s\n", res.Digest)
	switch {
	case res.Anonymized:
		e.printf("the zip holds an anonymized copy of the library; the sample guard passes it (%d accepted)\n", res.Guard.Accepted)
		if stored != "" {
			e.printf("the reverse mapping is in %s (outside the library; keep it on this machine)\n", stored)
		}
	default:
		e.printf("the sample guard passes the library (%d accepted)\n", res.Guard.Accepted)
	}
	return nil
}

// zipBlocked reports a guard block: the findings, and with --anonymize why
// the anonymized copy couldn't lift it. Nothing is written but, when the
// anonymizer refused, its local failure report.
func (e *env) zipBlocked(root string, res *library.ZipResult, blocked *guard.Result, cfg, at string, dryRun bool) error {
	var report string
	if a := res.Anonymize; a != nil && a.Refused && !dryRun {
		var err error
		if report, err = writeAnonymizeReport(cfg, res.LibraryID, at, a.Report); err != nil {
			return err
		}
	}
	if e.format == "json" {
		if err := e.guardedJSON(root, res, res.LibraryID, res.LibraryDigest); err != nil {
			return err
		}
	} else {
		if a := res.Anonymize; a != nil {
			e.printAnonymize(a, root, dryRun)
		}
		e.printGuard(e.inv.Stdout, blocked, false)
	}
	switch a := res.Anonymize; {
	case a == nil:
		fmt.Fprintf(e.inv.Stderr, "gottp %s: the sample guard blocks the zip, so nothing was written. Accept the findings (gottp guard accept), anonymize the samples (gottp anonymize), or export an anonymized copy (--anonymize).\n", e.cmd.name)
	case a.Refused && report != "":
		fmt.Fprintf(e.inv.Stderr, "gottp %s: the sample guard blocks the zip and the anonymizer refused to make a copy, so nothing was written. The local failure report, with the real values, is %s (keep it on this machine).\n", e.cmd.name, report)
	case a.Refused:
		fmt.Fprintf(e.inv.Stderr, "gottp %s: the sample guard blocks the zip and the anonymizer refused to make a copy, so nothing was written.\n", e.cmd.name)
	default:
		fmt.Fprintf(e.inv.Stderr, "gottp %s: the sample guard still blocks the anonymized copy (the anonymizer rewrites only samples, version evidence and approved outputs), so nothing was written. Fix or accept these findings.\n", e.cmd.name)
	}
	if err := guardExit(blocked); err != nil {
		return err
	}
	return &exitError{code: ExitGuardBlocked}
}

// zipTarget is where the zip goes: --out (a file, or an existing folder to
// put the default name in), else the default name in the working folder,
// or next to the library when the working folder is inside it. It is never
// inside the library, and never an existing file. "Inside" compares file
// identity, as export bundle does (resolveExisting, ancestorIs), not names:
// a path reaching the library through a symlink, in another case on a
// case-insensitive file system, or in another Unicode normalization is
// still inside.
func zipTarget(e *env, root, out, name string) (string, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", broken("library %s: %v", root, err)
	}
	rootInfo, err := os.Stat(realRoot)
	if err != nil {
		return "", broken("library %s: %v", root, err)
	}
	insideLibrary := func(p string) (bool, error) {
		real, err := resolveExisting(p)
		if err != nil {
			return false, broken("%s: %v", p, err)
		}
		return ancestorIs(real, rootInfo), nil
	}
	var target string
	switch {
	case out == "":
		dir := e.inv.Dir
		in, err := insideLibrary(dir)
		if err != nil {
			return "", err
		}
		if in {
			dir = filepath.Dir(root)
		}
		target = filepath.Join(dir, name)
	default:
		target = e.abs(out)
		if fi, err := os.Stat(target); err == nil && fi.IsDir() {
			target = filepath.Join(target, name)
		}
	}
	if in, err := insideLibrary(target); err != nil {
		return "", err
	} else if in {
		return "", broken("refusing to write the zip to %s: it is inside the library at %s (the next export would hold it); write it outside", target, root)
	}
	if _, err := os.Lstat(target); err == nil {
		return "", broken("refusing to overwrite %s", target)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return target, nil
}

func runZipImport(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	into := fl.String("into", "", "the folder to import into: new, or empty (required)")
	dryRun := fl.Bool("dry-run", false, "read and load the zip, list its files, and write nothing")
	pos, err := e.parse(fl, args, 1)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return broken("name the zip to import (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}
	if *into == "" {
		return broken("--into is required: the new, empty folder to import the library into")
	}
	src, target := e.abs(pos[0]), e.abs(*into)
	if err := checkNotInLibrary(target); err != nil {
		return err
	}
	if err := checkImportTarget(target); err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return broken("%v", err)
	}
	imp, err := library.ImportZip(data, &library.ZipReadOptions{MaxBytes: library.MaxZipBytes, MaxEntries: library.MaxZipEntries})
	if err != nil {
		var le *parser.LoadError
		if errors.As(err, &le) {
			return broken("%s: the library in the zip doesn't load, so nothing was imported (%d %s):%s", src, len(le.Problems), plural(len(le.Problems), "problem", "problems"), problemList(le))
		}
		return broken("%s: %v; nothing was imported", src, err)
	}

	// Machine output is guarded before anything is written, against the
	// zip's own library (its guard.yaml holds the acceptances).
	var printJSON func() error
	if e.format == "json" {
		if printJSON, err = e.checkedJSON(filesFS(imp.Files), imp, imp.LibraryID, imp.LibraryDigest); err != nil {
			if isGuardBlock(err) {
				fmt.Fprintf(e.inv.Stderr, "gottp %s: nothing was imported.\n", e.cmd.name)
			}
			return err
		}
	}
	if !*dryRun {
		if err := importInto(target, imp.Files); err != nil {
			return err
		}
	}
	if printJSON != nil {
		return printJSON()
	}
	verb := "imported"
	if *dryRun {
		verb = "would import"
	}
	e.printf("%s library %q (id %s), %d %s, into %s\n", verb, imp.LibraryName, imp.LibraryID, len(imp.Files), plural(len(imp.Files), "file", "files"), target)
	e.printf("digest %s\n", imp.LibraryDigest)
	return nil
}

// filesFS is the files as a read-only file system.
func filesFS(files []library.File) fs.FS {
	m := fstest.MapFS{}
	for _, f := range files {
		m[f.Path] = &fstest.MapFile{Data: f.Data, Mode: 0o644}
	}
	return m
}

func problemList(le *parser.LoadError) string {
	var b strings.Builder
	for _, p := range le.Problems {
		b.WriteString("\n  " + p.Error())
	}
	return b.String()
}

// checkImportTarget refuses a target that exists and isn't an empty
// folder. Unlike init, a folder holding only dotfiles (such as .git) counts
// as not empty: import puts the library in place with one rename, which
// needs an empty folder.
func checkImportTarget(dir string) error {
	fi, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return broken("%s is not a folder", dir)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(ents) > 0 {
		names := make([]string, len(ents))
		for i, ent := range ents {
			names[i] = ent.Name()
		}
		return broken("%s is not empty (holds %s); zip import only writes into a new or empty folder", dir, strings.Join(names, ", "))
	}
	return nil
}

// checkNotInLibrary refuses a new library folder at dir when dir, resolved
// through symlinks, is inside another library: a library can't hold
// another.
func checkNotInLibrary(dir string) error {
	real, err := resolveExisting(dir)
	if err != nil {
		return broken("%s: %v", dir, err)
	}
	if outer, ok := walkUp(filepath.Dir(real)); ok {
		return broken("%s is inside the library at %s; a library can't hold another", dir, outer)
	}
	return nil
}

// importInto writes the files into a new temporary folder next to target,
// then renames it into place: target holds the whole library or nothing,
// and on any error no file is left behind, not even the parent folders it
// made. The rename replaces an empty target folder (replaceEmptyDir), and
// a failure leaves that folder as it was.
func importInto(target string, files []library.File) (err error) {
	parent := filepath.Dir(target)
	made, err := mkdirAllNew(parent)
	defer func() {
		if err != nil {
			for i := len(made) - 1; i >= 0; i-- {
				os.Remove(made[i]) // only ever empty: removes nothing else
			}
		}
	}()
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".gottp-import-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(tmp)
		}
	}()
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if err := importWrite(tmp, files); err != nil {
		return fmt.Errorf("%w; nothing was imported", err)
	}
	if err := renameDir(tmp, target); err != nil {
		if err := replaceEmptyDir(tmp, target, err); err != nil {
			return fmt.Errorf("%w; nothing was imported", err)
		}
	}
	return nil
}

// replaceEmptyDir renames tmp over target after a first rename failed with
// renameErr, which some file systems (macOS) do rather than replace an
// empty folder. Only a target that Lstat shows is a folder, and that is
// still empty, is removed; if the second rename fails too, the empty
// folder is made again, so --into is never lost.
func replaceEmptyDir(tmp, target string, renameErr error) error {
	fi, err := os.Lstat(target)
	if err != nil || !fi.IsDir() {
		return renameErr
	}
	if ents, err := os.ReadDir(target); err != nil || len(ents) > 0 {
		return renameErr
	}
	if err := os.Remove(target); err != nil {
		return renameErr
	}
	if err := renameDir(tmp, target); err != nil {
		if mkErr := os.Mkdir(target, fi.Mode().Perm()); mkErr != nil {
			return fmt.Errorf("%w; and %s, which was an empty folder, couldn't be made again: %v", err, target, mkErr)
		}
		return err
	}
	return nil
}

// mkdirAllNew is os.MkdirAll, returning the folders it made, outermost
// first, so a failure can remove them again.
func mkdirAllNew(dir string) ([]string, error) {
	var missing []string
	for p := filepath.Clean(dir); ; p = filepath.Dir(p) {
		if _, err := os.Lstat(p); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		missing = append(missing, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	for i, j := 0, len(missing)-1; i < j; i, j = i+1, j-1 {
		missing[i], missing[j] = missing[j], missing[i]
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		// Remove whatever was made before the failure.
		var made []string
		for _, p := range missing {
			if _, err := os.Lstat(p); err == nil {
				made = append(made, p)
			}
		}
		return made, err
	}
	return missing, nil
}

// importWrite and renameDir are writeFiles and os.Rename; tests replace
// them to make an import fail part way.
var (
	importWrite = func(root string, files []library.File) error { return writeFiles(root, files, false) }
	renameDir   = os.Rename
)
