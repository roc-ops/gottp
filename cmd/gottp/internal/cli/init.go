package cli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/roc-ops/gottp/library"
)

// initWrite is the write init makes its files with; tests replace it.
var initWrite = writeFiles

func runInit(_ context.Context, e *env, args []string) (retErr error) {
	fl := e.flags()
	name := fl.String("name", "", "library name (default: the folder's name)")
	desc := fl.String("description", "", "library description")
	dryRun := fl.Bool("dry-run", false, "print the files that would be written and write nothing")
	pos, err := e.parse(fl, args, 1)
	if err != nil {
		return err
	}
	dir := e.inv.Dir
	if len(pos) == 1 {
		dir = e.abs(pos[0])
	}
	if err := checkNotInLibrary(dir); err != nil {
		return err
	}
	if err := checkEmpty(dir); err != nil {
		return err
	}
	if !*dryRun {
		// The new library's write lock, so two inits of one folder (or
		// a writer finding the library half made) can't interleave; then
		// the folder is checked again under it. The folders init makes
		// for it are removed again when it fails (after the lock is
		// released, which the deferred calls' order ensures).
		made, err := mkdirAllNew(dir)
		defer func() {
			if retErr != nil {
				// Deepest first; a folder another process has put a
				// file in stays (Remove fails on it).
				for i := len(made) - 1; i >= 0; i-- {
					if os.Remove(made[i]) != nil {
						break
					}
				}
			}
		}()
		if err != nil {
			return err
		}
		unlock, err := e.lockFor(dir, false)
		if err != nil {
			return err
		}
		defer unlock()
		if err := checkEmpty(dir); err != nil {
			return err
		}
	}
	if *name == "" {
		*name = filepath.Base(dir)
	}
	id, err := library.NewID()
	if err != nil {
		return err
	}
	files, err := library.Init(library.InitOptions{Name: *name, Description: *desc, ID: id})
	if err != nil {
		return broken("%v", err)
	}
	if err := initWrite(dir, files, *dryRun); err != nil {
		return err
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	if e.format == "json" {
		return e.json(struct {
			DryRun bool     `json:"dry_run"`
			Files  []string `json:"files"`
			ID     string   `json:"id"`
			Name   string   `json:"name"`
			Root   string   `json:"root"`
		}{*dryRun, sortedCopy(paths), id, *name, dir})
	}
	verb := "wrote"
	if *dryRun {
		verb = "would write"
	}
	for _, p := range sortedCopy(paths) {
		e.printf("%s %s\n", verb, filepath.Join(dir, filepath.FromSlash(p)))
	}
	if !*dryRun {
		e.printf("created library %q (id %s)\n", *name, id)
	}
	return nil
}

// checkEmpty refuses a folder holding anything but dotfiles (such as .git).
// A folder that doesn't exist yet counts as empty.
func checkEmpty(dir string) error {
	fi, err := os.Stat(dir)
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
	var found []string
	for _, ent := range ents {
		if !strings.HasPrefix(ent.Name(), ".") {
			found = append(found, ent.Name())
		}
	}
	if len(found) > 0 {
		return broken("%s is not empty (holds %s); init only writes into an empty folder", dir, strings.Join(found, ", "))
	}
	return nil
}
