package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// schemaCommands are the subcommands of gottp schema.
var schemaCommands = []command{
	{"schema infer", "[--library <dir>] [--replace] [--revision <YYYY-MM-DD>] [--new-number] [--dry-run] <parser>\n  gottp schema infer --json --platform <platform> --command-stem <stem> --out <file.yang> [--namespace-base <base>] [--library <dir>] [--replace] [--revision <YYYY-MM-DD>] [--dry-run] <sample.json>...", "infer schema.yang from the template and every sample's output, and write the template's yang= binding; with --json, infer a command's schema from samples of its native JSON output and write it to --out", runSchemaInfer},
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
	newNumber := fl.Bool("new-number", false, "save a change to a template or revision other software versions share as a new number for this software version only, whether or not it would hold for them; the shared one stays as it was for the others (the answer to a refused shared change)")
	jf := jsonInferFlags{
		json:          fl.Bool("json", false, "infer from samples of the command's native JSON output (files), not from a parser"),
		platform:      fl.String("platform", "", "with --json: the platform, as manifests name it (the module is <platform>-<command_stem>)"),
		commandStem:   fl.String("command-stem", "", "with --json: the command stem"),
		out:           fl.String("out", "", "with --json: the schema file to write"),
		namespaceBase: fl.String("namespace-base", "", "with --json: the namespace base (default: the library's for the platform, when there is a library, else "+library.DefaultNamespaceBase+")"),
	}
	pos, err := e.parse(fl, args, -1)
	if err != nil {
		return err
	}
	if *jf.json {
		return e.runSchemaInferJSON(jf, *libFlag, *replace, *revision, *dryRun, pos)
	}
	if *jf.platform != "" || *jf.commandStem != "" || *jf.out != "" || *jf.namespaceBase != "" {
		return broken("--platform, --command-stem, --out and --namespace-base go with --json")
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
		return broken("refusing to overwrite %s: the parser has a schema; pass --replace to replace it", filepath.Join(root, filepath.FromSlash(lib.RealPath(id.ParserDir()+"/"+parser.SchemaFile))))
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
	// The inferred files are the parser folder's (the library's view):
	// written as the library's own (library.Writeback).
	var changed []library.File
	var unchanged []string
	view := lib.View()
	for _, f := range res.Files {
		if old, err := fs.ReadFile(view, f.Path); err == nil && bytes.Equal(old, f.Data) {
			unchanged = append(unchanged, lib.RealPath(f.Path))
			continue
		}
		changed = append(changed, f)
	}
	files, err := library.Writeback(os.DirFS(root), changed, library.WritebackOptions{NewNumber: *newNumber})
	if err != nil {
		return broken("%s: %v", id, err)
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

// jsonInferFlags are gottp schema infer's --json flags.
type jsonInferFlags struct {
	json                                      *bool
	platform, commandStem, out, namespaceBase *string
}

// runSchemaInferJSON is gottp schema infer --json: the JSON schema
// inferrer over sample files, writing the schema to --out.
func (e *env) runSchemaInferJSON(jf jsonInferFlags, libFlag string, replace bool, revision string, dryRun bool, files []string) error {
	if *jf.platform == "" || *jf.commandStem == "" {
		return broken("--json needs --platform and --command-stem, which name the schema (module <platform>-<command_stem>)")
	}
	if *jf.out == "" {
		return broken("--json needs --out, the schema file to write")
	}
	if len(files) == 0 {
		return broken("--json needs at least one sample file of the command's JSON output")
	}
	if revision == "" {
		revision = time.Now().UTC().Format(time.DateOnly)
	} else if d, err := time.Parse(time.DateOnly, revision); err != nil || d.Format(time.DateOnly) != revision {
		return broken("--revision %q is not a date YYYY-MM-DD", revision)
	}
	base := *jf.namespaceBase
	if base == "" {
		var err error
		if base, err = e.jsonNamespaceBase(libFlag, *jf.platform); err != nil {
			return err
		}
	}
	out := e.abs(*jf.out)
	var existing []byte
	if fi, err := os.Lstat(out); err == nil {
		if !replace {
			return broken("refusing to overwrite %s; pass --replace to replace it", out)
		}
		if !fi.Mode().IsRegular() {
			return broken("refusing to replace %s: not a regular file", out)
		}
		if existing, err = os.ReadFile(out); err != nil {
			return broken("%v", err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return broken("%v", err)
	}
	samples := make([]parser.JSONSample, len(files))
	for i, f := range files {
		data, err := os.ReadFile(e.abs(f))
		if err != nil {
			return broken("%v", err)
		}
		samples[i] = parser.JSONSample{Name: filepath.ToSlash(filepath.Clean(f)), Data: data}
	}

	res, err := parser.InferJSONSchema(samples, parser.JSONInferOptions{Platform: *jf.platform, CommandStem: *jf.commandStem, NamespaceBase: base, Revision: revision, Existing: existing})
	if err != nil {
		var ie *parser.InferError
		if errors.As(err, &ie) {
			e.printInferError("the JSON samples", ie)
			return &exitError{code: ExitCheckFailed}
		}
		return broken("%v", err)
	}
	unchanged := existing != nil && bytes.Equal(existing, res.Schema)
	if !unchanged {
		f := []library.File{{Path: filepath.Base(out), Data: res.Schema}}
		dir := filepath.Dir(out)
		if existing != nil {
			err = replaceFiles(dir, f, dryRun)
		} else {
			err = writeFiles(dir, f, dryRun)
		}
		if err != nil {
			return err
		}
	}

	if e.format == "json" {
		type fileOut struct {
			Content string `json:"content"`
			Path    string `json:"path"`
		}
		o := struct {
			DryRun            bool                  `json:"dry_run"`
			File              fileOut               `json:"file"`
			KeyCandidates     []parser.KeyCandidate `json:"key_candidates"`
			Module            string                `json:"module"`
			Namespace         string                `json:"namespace"`
			SingleObjectPaths []string              `json:"single_object_paths"`
			Unchanged         bool                  `json:"unchanged"`
		}{DryRun: dryRun, File: fileOut{Content: string(res.Schema), Path: out}, KeyCandidates: res.KeyCandidates, Module: res.Module, Namespace: res.Namespace, SingleObjectPaths: res.SingleObjectPaths, Unchanged: unchanged}
		return e.json(o)
	}
	switch {
	case unchanged:
		e.printf("unchanged %s\n", out)
	case dryRun:
		e.printf("would write %s\n%s", out, res.Schema)
	default:
		e.printf("wrote %s\n", out)
	}
	e.printf("module %s, namespace %s\n", res.Module, res.Namespace)
	if len(res.KeyCandidates) == 0 {
		e.printf("key candidates: none (no list has a leaf present and unique in every entry)\n")
	} else {
		e.printf("key candidates (reported, not written):\n")
		for _, k := range res.KeyCandidates {
			e.printf("  %s: %s\n", k.List, strings.Join(k.Leaves, ", "))
		}
	}
	if len(res.SingleObjectPaths) > 0 {
		e.printf("containers (an object in every sample, never an array; if one is a table with one row, add a sample with two rows to make it a list):\n")
		for _, p := range res.SingleObjectPaths {
			e.printf("  %s\n", p)
		}
	}
	return nil
}

// jsonNamespaceBase is the namespace base of a JSON-inferred schema with
// no --namespace-base: when --library is given or the working folder is in
// a library, the platform's (its platform.yaml override, else
// library.yaml's), matched by cleaned name; a library that doesn't load or
// has no such platform is refused. With no library, DefaultNamespaceBase.
func (e *env) jsonNamespaceBase(libFlag, platform string) (string, error) {
	root := ""
	if libFlag != "" {
		r, err := e.findLibrary(libFlag)
		if err != nil {
			return "", err
		}
		root = r
	} else if r, ok := walkUp(e.inv.Dir); ok {
		root = r
	}
	if root == "" {
		return library.DefaultNamespaceBase, nil
	}
	lib, err := library.Load(os.DirFS(root))
	if err != nil {
		// A broken library may not say its platform's base: refuse rather
		// than name the schema with the wrong one.
		le := loadError(root, err).(*exitError)
		le.msg += "\n(the namespace base comes from the library; pass --namespace-base to give it)"
		return "", le
	}
	for _, p := range lib.Platforms {
		// Matched as the module name is made: by the cleaned name.
		if parser.CleanName(p.Config.Platform) == parser.CleanName(platform) {
			return p.NamespaceBase(lib.Config), nil
		}
	}
	return "", broken("library %s has no platform %q (none whose cleaned name is %q), so the schema's namespace base can't be told: pass --namespace-base to give it", root, platform, parser.CleanName(platform))
}
