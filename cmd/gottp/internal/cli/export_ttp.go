package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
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
	out := fl.String("out", "", "the file to write the Python TTP template to (default: stdout); never the template exported, nor a file in the library")
	pos, err := e.parse(fl, args, 1)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return broken("name a template file or a library parser (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}

	// A file is a template; anything else names a library parser.
	var text []byte
	var source fs.FileInfo // the template file, never overwritten
	var root string        // the library, for a parser
	what := pos[0]
	if fi, err := os.Stat(e.abs(pos[0])); err == nil && fi.Mode().IsRegular() {
		if text, err = os.ReadFile(e.abs(pos[0])); err != nil {
			return broken("template file: %v", err)
		}
		source = fi
	} else {
		idArg := strings.TrimPrefix(strings.TrimRight(pos[0], "/"), "./")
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
		path := e.abs(*out)
		if source != nil {
			if fi, err := os.Stat(path); err == nil && os.SameFile(fi, source) {
				return broken("--out %s is the template being exported; write the Python TTP copy to another file", *out)
			}
		}
		if root != "" {
			if err := outsideLibrary(root, path); err != nil {
				return err
			}
		}
		if err := os.WriteFile(path, exported, 0o644); err != nil {
			return broken("--out: %v", err)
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
