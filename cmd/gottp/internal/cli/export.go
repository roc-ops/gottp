package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// exportCommands are the subcommands of gottp export.
var exportCommands = []command{
	{"export bundle", "[--library <dir>] --out <dir> [--namespace-base <base>] [--record] [--dry-run] <platform>...", "build, prove and write the schema bundle of each platform named, outside the library (a person step)", runExportBundle},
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
	out := fl.String("out", "", "the folder to write the bundles to, one folder per platform (required; outside the library). Point it at the previous bundles: every export publishes: a revision keeps its date while the bundle there has its content, any other is dated from the export date, after its module's latest date ever exported, and no module@date ever takes other content. These guarantees hold only when --out is the previously published bundle; a new folder starts a new history. The bundle there is replaced. Only the files its bundle.yaml lists are removed; any other file there is refused")
	base := fl.String("namespace-base", "", "the schema namespace base (default: each platform's, from platform.yaml or library.yaml)")
	dryRun := fl.Bool("dry-run", false, "build and prove the bundles, list the files, and write nothing")
	record := fl.Bool("record", false, "also record each draft revision the bundles publish (its date and sha256) in its command's schema.yaml in the library, never overwriting a record: re-exports then reuse the dates, and changing a recorded revision is a load error")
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
	platforms, err := platformNames(pos)
	if err != nil {
		return err
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	outDir, err := checkOutside(root, e.abs(*out), platforms)
	if err != nil {
		return err
	}
	// --record writes the library: its write lock, before it is read,
	// held until the records are in place.
	unlock, err := e.lockFor(root, *dryRun || !*record)
	if err != nil {
		return err
	}
	defer unlock()

	// A previous bundle of each platform is read, and later replaced.
	previous := map[string][]string{} // platform -> its files, bundle-relative
	for _, p := range platforms {
		files, err := previousBundleFiles(outDir, p)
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
	if e.format != "json" {
		for _, w := range res.Warnings {
			fmt.Fprintf(e.inv.Stderr, "warning: %s: %s\n", w.Path, w.Message)
		}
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

	// The JSON output may leave only through the guard: check it before
	// anything is written, so a block writes nothing.
	var showJSON func() error
	if e.format == "json" {
		show, err := e.checkedJSON(os.DirFS(root), res, res.LibraryID, res.LibraryDigest)
		if err != nil {
			if isGuardBlock(err) {
				fmt.Fprintf(e.inv.Stderr, "gottp %s: nothing was written.\n", e.cmd.name)
			}
			return err
		}
		showJSON = show
	}

	// The records, before anything is written: the library must still be
	// what was exported, and no record is ever overwritten.
	var records []library.File
	if *record {
		if records, err = library.PublicationFiles(os.DirFS(root), res.Publications); err != nil {
			return broken("the publications can't be recorded, so nothing was written: %v", err)
		}
		if !*dryRun && len(records) > 0 {
			if err := checkUnchanged(root, res.LibraryDigest, e.cmd.name); err != nil {
				return err
			}
		}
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
			removeEmptyDirs(filepath.Join(outDir, filepath.FromSlash(p)), previous[p])
		}
	}

	if *record {
		// Written after the bundles: a record names a publication that
		// happened.
		if err := replaceFiles(root, records, *dryRun); err != nil {
			return broken("the bundles were written, but their publications couldn't be recorded: %v", err)
		}
	}

	if showJSON != nil {
		return showJSON()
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
	for _, f := range records {
		e.printf("%s %s\n", verb, filepath.Join(root, filepath.FromSlash(f.Path)))
	}
	if *record {
		for _, p := range res.Publications {
			e.printf("recorded revision %d of %s (%s) as published on %s\n", p.Revision, p.Module, p.Path, p.Date)
		}
	} else if len(res.Publications) > 0 {
		e.printf("%d draft %s published; pass --record to record %s in schema.yaml\n", len(res.Publications), plural(len(res.Publications), "revision", "revisions"), plural(len(res.Publications), "it", "them"))
	}
	for _, b := range res.Platforms {
		e.printf("\nbundle %s (%s), namespace base %s\n", b.Dir, b.Platform, b.NamespaceBase)
		for _, m := range b.Modules {
			e.printf("  module %s: %d %s\n", m.Name, len(m.Revisions), plural(len(m.Revisions), "revision", "revisions"))
			for _, r := range m.Revisions {
				e.printf("    revision %s: %s\n", r.Date, strings.Join(r.SoftwareVersions, ", "))
			}
			if len(m.Removed) > 0 {
				e.printf("    revisions removed since the previous bundle: %s\n", strings.Join(m.Removed, ", "))
			}
		}
		if len(b.Removed) > 0 {
			e.printf("  modules removed since the previous bundle: %s\n", strings.Join(b.Removed, ", "))
		}
		for _, v := range b.Versions {
			e.printf("  version list %s: software version %s, %d %s\n", v.List, v.SoftwareVersion, len(v.Modules), plural(len(v.Modules), "module", "modules"))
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

// platformNames checks the platform arguments before anything is read: each
// must name a platform folder at the top of the library (a cleaned
// platform name, such as example-os), so no bundle folder lies outside
// --out. A trailing slash or a leading ./ is allowed; a platform named
// twice is exported once.
func platformNames(args []string) ([]string, error) {
	paths, typed := selectionPaths(args)
	var out []string
	seen := map[string]bool{}
	for _, p := range paths {
		if p == "" || !fs.ValidPath(p) || p != parser.CleanName(p) {
			return nil, broken("%q is not a platform folder name: name a platform folder at the top of the library, such as example-os (the cleaned platform name: lower case letters, digits and dashes)", typed[p])
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// checkOutside refuses an output folder that is the library or inside it,
// or a platform's bundle folder that is the library or holds it. It
// compares file identity (os.SameFile), not names, so a path naming the
// library through a symlink, in another case on a case-insensitive
// filesystem, or in another Unicode normalization is still caught. It
// returns out.
func checkOutside(root, out string, platforms []string) (string, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", broken("library %s: %v", root, err)
	}
	rootInfo, err := os.Stat(realRoot)
	if err != nil {
		return "", broken("library %s: %v", root, err)
	}
	realOut, err := resolveExisting(out)
	if err != nil {
		return "", broken("--out %s: %v", out, err)
	}
	if ancestorIs(realOut, rootInfo) {
		return "", broken("--out %s is inside the library at %s; a schema bundle is always written outside the library", out, root)
	}
	for _, p := range platforms {
		fi, err := os.Stat(filepath.Join(realOut, filepath.FromSlash(p)))
		if err != nil {
			continue // a folder that doesn't exist holds no library
		}
		if ancestorIs(realRoot, fi) {
			return "", broken("--out %s: the bundle folder for %s would hold the library at %s", out, p, root)
		}
	}
	return out, nil
}

// ancestorIs reports whether p, or a folder it is in, is the file target,
// comparing each existing one by identity, from the deepest up to the
// filesystem root.
func ancestorIs(p string, target fs.FileInfo) bool {
	for p = filepath.Clean(p); ; {
		if fi, err := os.Stat(p); err == nil && os.SameFile(fi, target) {
			return true
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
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

// previousBundleFiles lists the files of platform's previous bundle in
// outDir, bundle-relative: the files its bundle.yaml lists, which are the
// only files replacing it may remove. A missing or empty folder has none.
// Any other file in the folder (or a folder with files but no bundle.yaml)
// is refused before anything is written: the export replaces a bundle and
// never touches other files.
func previousBundleFiles(outDir, platform string) ([]string, error) {
	dir := filepath.Join(outDir, filepath.FromSlash(platform))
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
	listed, err := library.PreviousBundleFiles(os.DirFS(outDir), platform)
	if err != nil {
		return nil, broken("%v; refusing to replace it", err)
	}
	known := map[string]bool{}
	for _, f := range listed {
		known[f] = true
	}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		switch {
		case listed == nil:
			return broken("%s holds %s but no %s, so it isn't a previous bundle; refusing to write a bundle there (use an empty folder, or one holding only a previous bundle)", dir, rel, library.BundleFile)
		case !d.Type().IsRegular() || !known[rel]:
			return broken("%s holds %s, which the previous bundle's bundle.yaml doesn't list, so it isn't a file of that bundle; refusing to write a bundle there, and nothing was written or removed (move it elsewhere first)", dir, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return listed, nil
}

// removeEmptyDirs removes the folders under dir (not dir itself) that the
// previous bundle's files were in, when they are now empty, deepest first.
// A folder the previous bundle had no file in is never removed.
func removeEmptyDirs(dir string, previous []string) {
	set := map[string]bool{}
	for _, f := range previous {
		for d := path.Dir(f); d != "."; d = path.Dir(d) {
			set[d] = true
		}
	}
	dirs := make([]string, 0, len(set))
	for d := range set {
		dirs = append(dirs, d)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, d := range dirs {
		_ = os.Remove(filepath.Join(dir, filepath.FromSlash(d))) // fails, as wanted, when the folder isn't empty
	}
}
