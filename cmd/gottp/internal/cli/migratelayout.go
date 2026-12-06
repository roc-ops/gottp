package cli

// TEMPORARY (#661): gottp library migrate-layout, the one-off migration
// from the layout before ADR 0005 (library.MigrateLayout). It is hidden
// from the usage listing and deleted before the next release, with this
// file and its test.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/roc-ops/gottp/library"
)

func init() {
	hiddenCommands = append(hiddenCommands, command{
		"library", "migrate-layout [--dry-run] --out <dir> <old-library>",
		"internal and temporary: convert a library in the layout before ADR 0005 (a folder per software version) to the layout by command, in a new folder, if its test results and guard findings stay the same",
		runLibraryInternal,
	})
}

func runLibraryInternal(ctx context.Context, e *env, args []string) error {
	if len(args) == 0 || args[0] != "migrate-layout" {
		return broken("usage: gottp %s %s", e.cmd.name, e.cmd.args)
	}
	return runMigrateLayout(ctx, e, args[1:])
}

func runMigrateLayout(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	out := fl.String("out", "", "the new folder to write the migrated library into; it must not exist (required)")
	dryRun := fl.Bool("dry-run", false, "migrate and compare in memory, and write nothing")
	pos, err := e.parse(fl, args, 1)
	if err != nil {
		return err
	}
	if e.format != "text" {
		return broken("migrate-layout prints text only")
	}
	if len(pos) != 1 {
		return broken("name the library to migrate (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}
	if *out == "" {
		return broken("--out is required: the new folder to write the migrated library into")
	}
	src, target := e.abs(pos[0]), e.abs(*out)
	if !isFile(filepath.Join(src, library.LibraryFile)) {
		return broken("%s: no %s there (give the library root)", src, library.LibraryFile)
	}
	if _, err := os.Lstat(target); err == nil {
		return broken("%s already exists; migrate-layout only writes a new folder", target)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return broken("%s: %v", target, err)
	}
	if err := checkNotInLibrary(target); err != nil {
		return err
	}
	opts := &library.MigrateOptions{}
	if v := gottpVersion(); v != develVersion {
		opts.GottpVersion = v
	} else {
		e.printf("note: this is a development build, with no gottp version: the stamp information and the classification of failures by gottp version aren't compared. Run a release build for the real migration.\n")
	}
	res, err := library.MigrateLayout(os.DirFS(src), opts)
	if err != nil {
		var re *library.MigrateRefusedError
		if errors.As(err, &re) {
			return broken("%s: %v\nNothing was written.", src, err)
		}
		return broken("%s: %v", src, err)
	}
	for _, c := range res.Commands {
		e.printf("%s: %d software %s, %d %s, %d schema %s\n", c.Dir, len(c.Versions), plural(len(c.Versions), "version", "versions"), c.Templates, plural(c.Templates, "template", "templates"), c.Revisions, plural(c.Revisions, "revision", "revisions"))
	}
	for _, n := range res.Notes {
		e.printf("note: %s\n", n)
	}
	if len(res.Differences) > 0 {
		e.printf("\nThe migrated library doesn't give the same results (%d %s):\n", len(res.Differences), plural(len(res.Differences), "difference", "differences"))
		for _, d := range res.Differences {
			e.printf("  %s\n", d)
		}
		e.printf("Nothing was written.\n")
		return &exitError{code: ExitCheckFailed}
	}
	verb := "migrated"
	if *dryRun {
		verb = "would migrate"
	} else if err := importInto(target, res.Files); err != nil {
		return broken("%v", err)
	}
	e.printf("%s %d %s (%d %s) into %s, %d %s; test results and guard findings are the same\n", verb, res.Parsers, plural(res.Parsers, "parser", "parsers"), res.Samples, plural(res.Samples, "sample", "samples"), target, len(res.Files), plural(len(res.Files), "file", "files"))
	return nil
}
