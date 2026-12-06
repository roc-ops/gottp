package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// schemaCommands are the subcommands of gottp schema.
var schemaCommands = []command{
	{"schema infer", "[--library <dir>] [--replace] [--revision <YYYY-MM-DD>] [--dry-run] <parser>", "infer schema.yang from the template and every sample's output, and write the template's yang= binding", runSchemaInfer},
}

func runSchema(ctx context.Context, e *env, args []string) error {
	if len(args) > 0 {
		for _, c := range schemaCommands {
			if c.name == "schema "+args[0] {
				e.cmd = c
				return c.run(ctx, e, args[1:])
			}
		}
	}
	if len(args) > 0 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help") {
		e.schemaUsage(e.inv.Stdout)
		return errHelp
	}
	e.schemaUsage(e.inv.Stderr)
	if len(args) == 0 {
		return broken("want a subcommand")
	}
	return broken("unknown subcommand %q", args[0])
}

func (e *env) schemaUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	for _, c := range schemaCommands {
		fmt.Fprintf(w, "  gottp %s %s\n      %s\n", c.name, c.args, c.summary)
	}
}

func runSchemaInfer(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	replace := fl.Bool("replace", false, "replace an existing schema.yang")
	revision := fl.String("revision", "", "the schema's revision date, YYYY-MM-DD (default: today, UTC)")
	dryRun := fl.Bool("dry-run", false, "print the files that would be written and write nothing")
	pos, err := e.parse(fl, args, 1)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return broken("want a parser (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}
	idArg := strings.TrimPrefix(strings.TrimRight(pos[0], "/"), "./")
	id, err := library.ParseID(idArg)
	if err != nil {
		return broken("%v", err)
	}
	if id.Sample != "" {
		return broken("%s names a sample; give the parser, %s", id, id.ParserDir())
	}
	if *revision == "" {
		*revision = time.Now().UTC().Format(time.DateOnly)
	} else if d, err := time.Parse(time.DateOnly, *revision); err != nil || d.Format(time.DateOnly) != *revision {
		return broken("--revision %q is not a date YYYY-MM-DD", *revision)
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
	lib, err := library.Load(os.DirFS(root))
	if err != nil {
		return loadError(root, err)
	}
	var p *parser.Parser
	for _, q := range lib.Parsers {
		if q.Dir == id.ParserDir() {
			p = q
		}
	}
	if p == nil {
		return broken("no parser %s in library %s", id, root)
	}
	if p.Schema != nil && !*replace {
		return broken("refusing to overwrite %s: the parser has a schema; pass --replace to replace it", filepath.Join(root, filepath.FromSlash(id.ParserDir()), parser.SchemaFile))
	}

	res, err := p.InferSchema(parser.InferOptions{NamespaceBase: lib.NamespaceBase(p), Revision: *revision})
	if err != nil {
		var ie *parser.InferError
		if errors.As(err, &ie) {
			e.printInferError(id.String(), ie)
			return &exitError{code: ExitCheckFailed}
		}
		return broken("%s: %v", id, err)
	}

	// The template always exists and schema.yang may (with --replace):
	// both may be replaced, and a file whose bytes don't change is left
	// alone.
	var files []library.File
	var unchanged []string
	for _, f := range res.Files {
		old, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
		if err == nil && bytes.Equal(old, f.Data) {
			unchanged = append(unchanged, f.Path)
			continue
		}
		files = append(files, f)
	}
	if err := replaceFiles(root, files, *dryRun); err != nil {
		return err
	}

	if e.format == "json" {
		type fileOut struct {
			Content string `json:"content"`
			Path    string `json:"path"`
		}
		out := struct {
			DryRun    bool      `json:"dry_run"`
			Files     []fileOut `json:"files"`
			Module    string    `json:"module"`
			Namespace string    `json:"namespace"`
			Parser    string    `json:"parser"`
			Unchanged []string  `json:"unchanged"`
		}{DryRun: *dryRun, Files: []fileOut{}, Module: res.Module, Namespace: res.Namespace, Parser: id.ParserDir(), Unchanged: append([]string{}, unchanged...)}
		for _, f := range files {
			out.Files = append(out.Files, fileOut{Content: string(f.Data), Path: f.Path})
		}
		return e.json(out)
	}
	verb := "wrote"
	if *dryRun {
		verb = "would write"
	}
	for _, f := range files {
		e.printf("%s %s\n", verb, filepath.Join(root, filepath.FromSlash(f.Path)))
		if *dryRun {
			e.printf("%s", f.Data)
		}
	}
	for _, p := range unchanged {
		e.printf("unchanged %s\n", filepath.Join(root, filepath.FromSlash(p)))
	}
	e.printf("module %s, namespace %s\n", res.Module, res.Namespace)
	return nil
}

// printInferError lists why the schema inferrer couldn't infer a schema.
func (e *env) printInferError(id string, ie *parser.InferError) {
	for _, f := range ie.Failures {
		fmt.Fprintf(e.inv.Stderr, "FAIL %s\n", describeFailure(f))
	}
	fmt.Fprintf(e.inv.Stderr, "gottp %s: %s: %s\n", e.cmd.name, id, ie.Message)
}
