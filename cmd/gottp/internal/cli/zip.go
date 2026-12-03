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
	{"zip export", "[--library <dir>] [--out <file.zip | dir>] [--anonymize [--by <name>]] [--dry-run]", "build a deterministic zip of the whole library through the sample guard, print its digest and write it (a person step)", runZipExport},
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

	opts := &library.ZipOptions{}
	var cfg, id, at string
	if *anonymize {
		if id, err = libraryIDOf(root); err != nil {
			return err
		}
		if cfg, err = configRoot(); err != nil {
			return err
		}
		if opts.Key, err = readKey(cfg, id); err != nil {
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
	if e.format == "json" {
		return e.guardedJSON(root, res, res.LibraryID, res.LibraryDigest)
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
// inside the library, and never an existing file.
func zipTarget(e *env, root, out, name string) (string, error) {
	var target string
	switch {
	case out == "":
		dir := e.inv.Dir
		if inside(root, dir) {
			dir = filepath.Dir(root)
		}
		target = filepath.Join(dir, name)
	default:
		target = e.abs(out)
		if fi, err := os.Stat(target); err == nil && fi.IsDir() {
			target = filepath.Join(target, name)
		}
	}
	if inside(root, target) {
		return "", broken("refusing to write the zip to %s: it is inside the library (the next export would hold it); write it outside", target)
	}
	if _, err := os.Lstat(target); err == nil {
		return "", broken("refusing to overwrite %s", target)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return target, nil
}

// inside reports whether p is root or inside it.
func inside(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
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
	if outer, ok := walkUp(filepath.Dir(target)); ok {
		return broken("%s is inside the library at %s; a library can't hold another", target, outer)
	}
	if err := checkImportTarget(target); err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return broken("%v", err)
	}
	imp, err := library.ImportZip(data)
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
		snap := filesFS(imp.Files)
		data, err := encodeJSON(imp)
		if err != nil {
			return err
		}
		if _, err := guard.CheckOutput(snap, "stdout", data); err != nil {
			if _, ok := guard.IsBlocked(err); ok {
				fmt.Fprintf(e.inv.Stderr, "gottp %s: nothing was imported.\n", e.cmd.name)
			}
			return e.guardedJSONFS(snap, imp, imp.LibraryID, imp.LibraryDigest)
		}
		printJSON = func() error { _, err := e.inv.Stdout.Write(data); return err }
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

// importInto writes the files into a new temporary folder next to target,
// then renames it into place: target holds the whole library or nothing,
// and on any error no file is left behind.
func importInto(target string, files []library.File) (err error) {
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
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
		// An empty target folder: replace it.
		if rmErr := os.Remove(target); rmErr != nil {
			return fmt.Errorf("%w; nothing was imported", err)
		}
		if err := renameDir(tmp, target); err != nil {
			return fmt.Errorf("%w; nothing was imported", err)
		}
	}
	return nil
}

// importWrite and renameDir are writeFiles and os.Rename; tests replace
// them to make an import fail part way.
var (
	importWrite = func(root string, files []library.File) error { return writeFiles(root, files, false) }
	renameDir   = os.Rename
)
