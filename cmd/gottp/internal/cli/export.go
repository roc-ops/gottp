package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// exportCommands are the subcommands of gottp export.
var exportCommands = []command{
	{"export bundle", "[--library <dir>] --out <dir> [--namespace-base <base>] [--dry-run] <platform>...", "build, prove and write the schema bundle of each platform named, outside the library (a person step)", runExportBundle},
}

func runExport(ctx context.Context, e *env, args []string) error {
	if len(args) > 0 {
		for _, c := range exportCommands {
			if c.name == "export "+args[0] {
				e.cmd = c
				return c.run(ctx, e, args[1:])
			}
		}
	}
	if len(args) > 0 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help") {
		e.exportUsage(e.inv.Stdout)
		return errHelp
	}
	e.exportUsage(e.inv.Stderr)
	if len(args) == 0 {
		return broken("want a subcommand")
	}
	return broken("unknown subcommand %q", args[0])
}

func (e *env) exportUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	for _, c := range exportCommands {
		fmt.Fprintf(w, "  gottp %s %s\n      %s\n", c.name, c.args, c.summary)
	}
}

func runExportBundle(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	out := fl.String("out", "", "the folder to write the bundles to, one folder per platform (required; outside the library). A previous bundle there is what removed commands are found against, and is replaced")
	base := fl.String("namespace-base", "", "the schema namespace base (default: each platform's, from platform.yaml or library.yaml)")
	dryRun := fl.Bool("dry-run", false, "build and prove the bundles, list the files, and write nothing")
	pos, err := e.parse(fl, args, -1)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return broken("name at least one platform folder (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}
	if *out == "" {
		return broken("--out is required: the bundles are written outside the library, into the folder it names")
	}
	version := gottpVersion()
	if version == develVersion && !*dryRun {
		return broken("this is a development build of gottp, with no version to record in bundle.yaml (--dry-run still works). Build one with a version, from the repository root:\n  %s\n(see CONTRIBUTING.md)", develBuildHint)
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	platforms, _ := selectionPaths(pos)
	outDir, err := checkOutside(root, e.abs(*out), platforms)
	if err != nil {
		return err
	}

	// A previous bundle of each platform is read, and later replaced.
	previous := map[string][]string{} // platform -> its files, bundle-relative
	for _, p := range platforms {
		files, err := previousBundleFiles(filepath.Join(outDir, filepath.FromSlash(p)))
		if err != nil {
			return err
		}
		previous[p] = files
	}
	opts := library.BundleOptions{Platforms: platforms, NamespaceBase: *base, GottpVersion: version, Now: e.now()}
	if fi, err := os.Stat(outDir); err == nil && fi.IsDir() {
		opts.Previous = os.DirFS(outDir)
	}

	res, err := library.ExportBundle(os.DirFS(root), opts)
	if blocked, ok := guard.IsBlocked(err); ok {
		fmt.Fprintf(e.inv.Stderr, "gottp %s: the sample guard blocks the bundle; nothing was written.\n", e.cmd.name)
		if e.format == "json" {
			if err := e.json(blocked); err != nil {
				return err
			}
		} else {
			e.printGuard(e.inv.Stdout, blocked, false)
		}
		return &exitError{code: ExitGuardBlocked}
	}
	if err != nil {
		var le *parser.LoadError
		if errors.As(err, &le) {
			return loadError(root, err)
		}
		return broken("%v", err)
	}
	if !res.Passed {
		if e.format == "json" {
			if err := e.guardedJSON(root, res, res.LibraryID, res.LibraryDigest); err != nil {
				return err
			}
		} else {
			e.printBundleFailures(res)
		}
		fmt.Fprintf(e.inv.Stderr, "gottp %s: the bundle can't be built or proved; nothing was written.\n", e.cmd.name)
		return &exitError{code: ExitCheckFailed}
	}

	// Write: every file, bundle.yaml of each platform last; then remove
	// the files of a previous bundle the new one doesn't have.
	files := append([]library.File(nil), res.Files...)
	sort.SliceStable(files, func(i, j int) bool {
		return filepath.Base(files[i].Path) != library.BundleFile && filepath.Base(files[j].Path) == library.BundleFile
	})
	keep := map[string]bool{}
	for _, f := range files {
		keep[f.Path] = true
	}
	var stale []string
	for _, p := range platforms {
		for _, rel := range previous[p] {
			if full := p + "/" + rel; !keep[full] {
				stale = append(stale, full)
			}
		}
	}
	sort.Strings(stale)
	if err := replaceFiles(outDir, files, *dryRun); err != nil {
		return err
	}
	if !*dryRun {
		for _, s := range stale {
			if err := os.Remove(filepath.Join(outDir, filepath.FromSlash(s))); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return broken("removing %s, which the new bundle no longer has: %v", s, err)
			}
		}
		for _, p := range platforms {
			removeEmptyDirs(filepath.Join(outDir, filepath.FromSlash(p)))
		}
	}

	if e.format == "json" {
		return e.guardedJSON(root, res, res.LibraryID, res.LibraryDigest)
	}
	verb, removed := "wrote", "removed"
	if *dryRun {
		verb, removed = "would write", "would remove"
	}
	for _, f := range files {
		e.printf("%s %s\n", verb, filepath.Join(outDir, filepath.FromSlash(f.Path)))
	}
	for _, s := range stale {
		e.printf("%s %s\n", removed, filepath.Join(outDir, filepath.FromSlash(s)))
	}
	for _, b := range res.Platforms {
		e.printf("\nbundle %s (%s), namespace base %s\n", b.Dir, b.Platform, b.NamespaceBase)
		for _, m := range b.Modules {
			e.printf("  module %s revision %s: %d %s\n", m.Name, m.Revision, len(m.Submodules), plural(len(m.Submodules), "submodule", "submodules"))
			if len(m.Removed) > 0 {
				e.printf("    removed since the previous bundle: %s\n", strings.Join(m.Removed, ", "))
			}
		}
		for _, s := range b.Skipped {
			e.printf("  skipped %s: %s\n", s.Parser, s.Reason)
		}
	}
	e.printf("\nproved %d %s; the sample guard passes the bundle (%d accepted)\n", len(res.Proof), plural(len(res.Proof), "parser", "parsers"), res.Guard.Accepted)
	return nil
}

// printBundleFailures lists why a bundle can't be built or proved.
func (e *env) printBundleFailures(res *library.BundleResult) {
	for _, p := range res.Problems {
		e.printf("PROBLEM %s: %s\n", p.Path, p.Message)
	}
	for _, c := range res.Proof {
		if c.Passed {
			e.printf("ok   %s\n", c.Parser.Path)
			continue
		}
		e.printf("FAIL %s (against the bundle)\n", c.Parser.Path)
		e.printCheckFailures(c)
		for _, s := range c.Samples {
			if s.Status == parser.StatusUnapproved {
				e.printf("  UNAPPROVED %s: the proof compares every sample with its approved output\n", s.Sample)
			}
		}
	}
}

// checkOutside resolves out (and the library root), through symlinks, and
// refuses an output folder that is the library or inside it, or a
// platform's bundle folder that holds the library. It returns out.
func checkOutside(root, out string, platforms []string) (string, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", broken("library %s: %v", root, err)
	}
	realOut, err := resolveExisting(out)
	if err != nil {
		return "", broken("--out %s: %v", out, err)
	}
	if within(realRoot, realOut) {
		return "", broken("--out %s is inside the library at %s; a schema bundle is always written outside the library", out, root)
	}
	for _, p := range platforms {
		if within(filepath.Join(realOut, filepath.FromSlash(p)), realRoot) {
			return "", broken("--out %s: the bundle folder for %s would hold the library at %s", out, p, root)
		}
	}
	return out, nil
}

// within reports whether p is dir or inside it.
func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// resolveExisting resolves the symlinks of the longest existing prefix of
// p, and joins the rest to it.
func resolveExisting(p string) (string, error) {
	p = filepath.Clean(p)
	var rest []string
	for {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			for i := len(rest) - 1; i >= 0; i-- {
				real = filepath.Join(real, rest[i])
			}
			return real, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", err
		}
		rest = append(rest, filepath.Base(p))
		p = parent
	}
}

// previousBundleFiles lists the files of a platform's previous bundle in
// dir, bundle-relative. A missing or empty folder has none. A folder holding
// anything but a bundle's files (bundle.yaml among them) is refused: the
// export replaces a bundle and never touches other files.
func previousBundleFiles(dir string) ([]string, error) {
	fi, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, broken("%s is not a folder; refusing to write a bundle there", dir)
	}
	var files []string
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if !d.Type().IsRegular() || !library.IsBundleFile(rel) {
			return broken("%s holds %s, which isn't a file of a schema bundle; refusing to write a bundle there (use an empty folder, or one holding only a previous bundle)", dir, rel)
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) > 0 && !contains(files, library.BundleFile) {
		return nil, broken("%s holds files but no %s, so it isn't a previous bundle; refusing to write a bundle there", dir, library.BundleFile)
	}
	return files, nil
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// removeEmptyDirs removes the empty folders under dir (not dir itself),
// deepest first.
func removeEmptyDirs(dir string) {
	var dirs []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != dir {
			dirs = append(dirs, p)
		}
		return nil
	})
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, d := range dirs {
		_ = os.Remove(d) // fails, as wanted, when the folder isn't empty
	}
}
