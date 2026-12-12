package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// ttpExport is gottp export ttp --format json's output.
type ttpExport struct {
	// Out is the file the template was written to; "" when it is
	// Template.
	Out      string                    `json:"out,omitempty"`
	Template *string                   `json:"template,omitempty"`
	Warnings []parser.TTPExportWarning `json:"warnings"`
}

// runExportTTP writes the Python TTP copy of a template file or of a
// library parser's template (parser.ExportTTP): to --out, or to stdout,
// with each warning on stderr. Warnings don't change the exit code.
func runExportTTP(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	out := fl.String("out", "", "a new file to write the Python TTP template to (default: stdout); never an existing file, nor a file inside a library")
	pos, err := e.parse(fl, args, 1)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return broken("name a template file, a library template or a library parser (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}

	// A file is a template; anything else names a library template
	// (<platform>/commands/<stem>/templates/<n>) or a library parser.
	var text []byte
	var root string // the library, for a parser or a library template
	what := pos[0]
	idArg := strings.TrimPrefix(strings.TrimRight(pos[0], "/"), "./")
	if fi, err := os.Stat(e.abs(pos[0])); err == nil && fi.Mode().IsRegular() {
		if text, err = os.ReadFile(e.abs(pos[0])); err != nil {
			return broken("template file: %v", err)
		}
	} else if library.IsTemplateRef(idArg) {
		ref, err := library.ParseTemplateRef(idArg)
		if err != nil {
			return broken("%v", err)
		}
		if root, err = e.findLibrary(*libFlag); err != nil {
			return err
		}
		text, err = fs.ReadFile(os.DirFS(root), ref.Path())
		if errors.Is(err, fs.ErrNotExist) {
			return broken("no template %s in library %s (want the file %s)", ref, root, ref.Path())
		}
		if err != nil {
			return broken("%s: %v", ref, err)
		}
		what = ref.String()
	} else {
		id, err := library.ParseID(idArg)
		if err != nil {
			return broken("%s is not a template file, nor a parser: %v", pos[0], err)
		}
		if id.Sample != "" {
			return broken("%s names a sample; give the parser, %s", id, id.ParserDir())
		}
		if root, err = e.findLibrary(*libFlag); err != nil {
			return err
		}
		lib, err := library.Load(os.DirFS(root))
		if err != nil {
			return loadError(root, err)
		}
		for _, q := range lib.Parsers {
			if q.Dir == id.ParserDir() {
				text = q.Template
			}
		}
		if text == nil {
			return broken("no parser %s in library %s", id, root)
		}
		what = id.String()
	}

	exported, warnings, err := parser.ExportTTP(text)
	if err != nil {
		return broken("%s: %v", what, err)
	}

	if *out != "" {
		if err := writeTTPCopy(e.abs(*out), root, exported); err != nil {
			return err
		}
	}

	if e.format == "json" {
		res := ttpExport{Warnings: warnings}
		if res.Warnings == nil {
			res.Warnings = []parser.TTPExportWarning{}
		}
		if *out != "" {
			res.Out = e.abs(*out)
		} else {
			s := string(exported)
			res.Template = &s
		}
		return e.json(res)
	}
	for _, w := range warnings {
		fmt.Fprintf(e.inv.Stderr, "warning: %s: %s\n", what, w)
	}
	if *out == "" {
		_, err := e.inv.Stdout.Write(exported)
		return err
	}
	e.printf("wrote %s (%d %s)\n", e.abs(*out), len(warnings), plural(len(warnings), "warning", "warnings"))
	return nil
}

// writeTTPCopy writes the Python TTP copy to path, a new file outside every
// library: never over an existing file (the template exported, another
// template, an earlier copy), and never inside a library folder, found by
// walking up from path's folder for library.yaml the way library commands
// find their library, or inside root, the library the template came from.
func writeTTPCopy(path, root string, data []byte) error {
	if _, err := os.Lstat(path); err == nil {
		return broken("--out %s exists; gottp export ttp never overwrites a file: remove it or choose a new name", path)
	}
	real, err := resolveExisting(path)
	if err != nil {
		return broken("--out %s: %v", path, err)
	}
	// Walk up from the folder as given, then as resolved (a symlink into
	// a library).
	lib, ok := walkUp(filepath.Dir(path))
	if !ok {
		lib, ok = walkUp(filepath.Dir(real))
	}
	if ok {
		return broken("--out %s is inside the library at %s; write the Python TTP copy outside every library", path, lib)
	}
	if root != "" {
		if err := outsideLibrary(root, real); err != nil {
			return err
		}
	}
	// writeNew fails if path exists by now: the check and the write are
	// one step.
	if err := writeNew(path, data); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return broken("--out %s exists; gottp export ttp never overwrites a file: remove it or choose a new name", path)
		}
		return broken("--out: %v", err)
	}
	return nil
}

// outsideLibrary refuses a file in the library at root: a Python TTP copy
// is no library file.
func outsideLibrary(root, path string) error {
	ri, err := os.Stat(root)
	if err != nil {
		return broken("library %s: %v", root, err)
	}
	real, err := resolveExisting(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return broken("--out %s: %v", path, err)
	}
	if err == nil && ancestorIs(real, ri) {
		return broken("--out %s is inside the library at %s; write the Python TTP copy outside the library", path, root)
	}
	return nil
}
