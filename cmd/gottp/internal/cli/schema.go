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
	"sort"
	"strings"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// schemaCommands are the subcommands of gottp schema.
var schemaCommands = []command{
	{"schema infer", "[--library <dir>] [--replace] [--revision <YYYY-MM-DD>] [--new-number] [--dry-run] <parser>\n  gottp schema infer --json --platform <platform> --command-stem <stem> --out <file.yang> [--namespace-base <base>] [--library <dir>] [--replace] [--revision <YYYY-MM-DD>] [--dry-run] <sample.json>...", "infer schema.yang from the template and every sample's output, and write the template's yang= binding; with --json, infer a command's schema from samples of its native JSON output and write it to --out", runSchemaInfer},
	{"schema bind", "[--library <dir>] --yang-dir <dir> [--store] [--dry-run] <parser> <module>[@<revision>]...", "bind a parser to a standard YANG model in place of its own schema: work out every module the named ones import or include from --yang-dir, pin each by revision and sha256 in the command's bindings.yaml (an identical binding keeps its number, any other is the next number), and point the parser's software version at it; --store also copies the modules into the library's yang/ folder (for freely licensed modules)", runSchemaBind},
	{"schema rename-modules", "[--library <dir>] [--yang-dir <dir>]... [--dry-run] [<platform>...]", "give every command's schema the version-free module name <platform>-<command_stem> (ADR 0004): rename draft revisions in place, move published ones' versions to a new draft, rewrite the templates' yang= bindings (resetting their approval), and merge templates and revisions that are then the same; writes only if every software version's test results and guard findings stay the same", runSchemaRenameModules},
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
	if p.Bound() {
		where := "its manifest's binding"
		if n, file := lib.BindingOf(id.ParserDir()); n != 0 {
			where = fmt.Sprintf("binding %d in %s", n, file)
		}
		return broken("refusing to infer a schema for %s: it is bound to a standard YANG model (%s, %s), and a parser has its own inferred schema or a binding, never both", id, parser.BindingList(p.Manifest.Binding), where)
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

func runSchemaRenameModules(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	dryRun := fl.Bool("dry-run", false, "rename and compare in memory, list every file it would write or remove and every merge, and write nothing")
	yangFlag := yangDirFlag(fl)
	pos, err := e.parse(fl, args, -1)
	if err != nil {
		return err
	}
	yangDir, err := e.yangDir(yangFlag)
	if err != nil {
		return err
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	unlock, err := e.lockFor(root, *dryRun)
	if err != nil {
		return err
	}
	defer unlock()
	opts := &library.RenameOptions{YANGDirs: yangDir}
	for _, p := range pos {
		opts.Platforms = append(opts.Platforms, strings.TrimSuffix(p, "/"))
	}
	if v := gottpVersion(); v != develVersion {
		opts.GottpVersion = v
	} else if e.format == "text" {
		e.printf("note: this is a development build, with no gottp version: the stamp information and the classification of failures by gottp version aren't compared.\n")
	}
	res, err := library.RenameModules(os.DirFS(root), opts)
	if err != nil {
		var re *library.RenameRefusedError
		if errors.As(err, &re) {
			return broken("%s: %v\nNothing was written.", root, err)
		}
		return broken("%s: %v", root, err)
	}
	written := len(res.Differences) == 0 && !*dryRun
	if written {
		if err := replaceFiles(root, res.Files, false); err != nil {
			return err
		}
		if err := removeFiles(root, res.Removed); err != nil {
			return err
		}
	}
	if e.format == "json" {
		out := struct {
			Commands      []library.RenamedCommand `json:"commands"`
			Differences   []string                 `json:"differences"`
			DryRun        bool                     `json:"dry_run"`
			Files         []string                 `json:"files"`
			NeedsApproval []string                 `json:"needs_approval"`
			Notes         []string                 `json:"notes"`
			Removed       []string                 `json:"removed"`
			Review        []string                 `json:"review"`
			Written       bool                     `json:"written"`
		}{Commands: append([]library.RenamedCommand{}, res.Commands...), Differences: append([]string{}, res.Differences...), DryRun: *dryRun,
			Files: []string{}, NeedsApproval: append([]string{}, res.NeedsApproval...), Notes: append([]string{}, res.Notes...), Removed: append([]string{}, res.Removed...), Review: append([]string{}, res.Review...), Written: written}
		for _, f := range res.Files {
			out.Files = append(out.Files, f.Path)
		}
		if err := e.json(out); err != nil {
			return err
		}
		if len(res.Differences) > 0 {
			return &exitError{code: ExitCheckFailed}
		}
		return nil
	}
	if len(res.Commands) == 0 {
		e.printf("nothing to rename: every module of %s is named <platform>-<command_stem> already\n", root)
		return nil
	}
	for _, c := range res.Commands {
		e.printf("%s: module %s\n", c.Dir, c.Module)
		for _, r := range c.Revisions {
			if r.Draft != 0 {
				e.printf("  revision %d (%s) is published and stays as it is; its software versions move to new draft revision %d, based on %d\n", r.Number, r.From, r.Draft, r.Number)
			} else {
				e.printf("  revision %d renamed from %s\n", r.Number, r.From)
			}
		}
		for _, t := range c.Templates {
			switch {
			case t.ApprovalReset:
				e.printf("  template %d: yang= rewritten; its approval (provenance.accepted) is removed, so it needs a person's approval again\n", t.Number)
			case t.Review:
				e.printf("  template %d: binding rewritten in a human-made template; review it\n", t.Number)
			default:
				e.printf("  template %d: yang= rewritten\n", t.Number)
			}
		}
		for _, m := range c.Merges {
			e.printf("  %s %d merged into %s %d\n", m.Kind, m.From, m.Kind, m.Into)
		}
		for _, v := range sortedKeys(c.Versions) {
			p := c.Versions[v]
			e.printf("  software version %s now uses template %d, revision %d\n", v, p.Template, p.Schema)
		}
	}
	for _, n := range res.Notes {
		e.printf("note: %s\n", n)
	}
	if len(res.Differences) > 0 {
		e.printf("\nThe renamed library doesn't give the same results (%d %s):\n", len(res.Differences), plural(len(res.Differences), "difference", "differences"))
		for _, d := range res.Differences {
			e.printf("  %s\n", d)
		}
		e.printf("Nothing was written.\n")
		return &exitError{code: ExitCheckFailed}
	}
	write, remove := "wrote", "removed"
	if *dryRun {
		write, remove = "would write", "would remove"
	}
	for _, f := range res.Files {
		e.printf("%s %s\n", write, filepath.Join(root, filepath.FromSlash(f.Path)))
	}
	for _, p := range res.Removed {
		e.printf("%s %s\n", remove, filepath.Join(root, filepath.FromSlash(p)))
	}
	if len(res.Review) > 0 {
		e.printf("binding rewritten in a human-made template; review it: %s\n", strings.Join(res.Review, ", "))
	}
	if len(res.NeedsApproval) > 0 {
		e.printf("test results and guard findings are the same, but for the approvals reset: %s %s a person's approval again (gottp approve <parser>): %s\n", plural(len(res.NeedsApproval), "this parser", "these parsers"), plural(len(res.NeedsApproval), "needs", "need"), strings.Join(res.NeedsApproval, ", "))
		return nil
	}
	e.printf("test results and guard findings are the same\n")
	return nil
}

// removeFiles removes the library files a rename merged away, after the
// files that no longer name them are written.
func removeFiles(rootDir string, paths []string) error {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return err
	}
	defer root.Close()
	var done []string
	for _, p := range paths {
		if err := root.Remove(filepath.FromSlash(p)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%v; every other file is written, and removed: %s; remove the rest by hand: %s", err, listOrNone(done), strings.Join(paths[len(done):], ", "))
		}
		done = append(done, p)
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func runSchemaBind(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	yangFlag := yangDirFlag(fl)
	store := fl.Bool("store", false, "also copy the pinned modules into the library's yang/ folder, for modules whose licence lets the library hold them (a module there already must have the same bytes)")
	dryRun := fl.Bool("dry-run", false, "print the binding and the files that would be written, and write nothing")
	pos, err := e.parse(fl, args, -1)
	if err != nil {
		return err
	}
	if len(pos) < 2 {
		return broken("want a parser and at least one module (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}
	switch len(*yangFlag) {
	case 0:
		return broken("--yang-dir is required: the folder of modules the binding is worked out from")
	case 1:
	default:
		return broken("schema bind works the binding out from one --yang-dir; it is given %d times", len(*yangFlag))
	}
	dirs, err := e.yangDir(yangFlag)
	if err != nil {
		return err
	}
	dir := dirs[0]
	id, err := library.ParseID(strings.TrimPrefix(strings.TrimRight(pos[0], "/"), "./"))
	if err != nil {
		return broken("%v", err)
	}
	if id.Sample != "" {
		return broken("%s names a sample; give the parser, %s", id, id.ParserDir())
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	unlock, err := e.lockFor(root, *dryRun)
	if err != nil {
		return err
	}
	defer unlock()
	res, err := library.Bind(os.DirFS(root), id, library.BindOptions{Modules: pos[1:], Dir: dir, Store: *store})
	var le *parser.LoadError
	switch {
	case errors.As(err, &le):
		return loadError(root, err)
	case err != nil:
		return broken("%s: %v", id, err)
	}
	if err := replaceFiles(root, res.Files, *dryRun); err != nil {
		return err
	}
	// The modules --store puts in yang/ are library files like any other:
	// the sample guard reports what it finds in them.
	var stored []library.File
	for _, f := range res.Files {
		if strings.HasPrefix(f.Path, library.YANGDir+"/") {
			stored = append(stored, f)
		}
	}
	var g *guard.Result
	if len(stored) > 0 {
		if g, err = guardWritten(root, stored, *dryRun); err != nil {
			return err
		}
	}
	if e.format == "json" {
		type fileOut struct {
			Content string `json:"content"`
			Path    string `json:"path"`
		}
		out := struct {
			*library.BindResult
			DryRun bool          `json:"dry_run"`
			Files  []fileOut     `json:"files"`
			Guard  *guard.Result `json:"guard,omitempty"`
		}{BindResult: res, DryRun: *dryRun, Files: []fileOut{}, Guard: g}
		for _, f := range res.Files {
			c := string(f.Data)
			if strings.HasPrefix(f.Path, library.YANGDir+"/") {
				c = "" // a standard module's text isn't echoed
			}
			out.Files = append(out.Files, fileOut{Content: c, Path: f.Path})
		}
		return e.json(out)
	}
	verb := "wrote"
	if *dryRun {
		verb = "would write"
	}
	for _, f := range res.Files {
		e.printf("%s %s\n", verb, filepath.Join(root, filepath.FromSlash(f.Path)))
	}
	what := "binding"
	if res.New {
		what = "new binding"
	}
	e.printf("%s now uses %s %d:\n", res.Parser, what, res.Binding)
	for _, m := range res.Modules {
		e.printf("  %s sha256 %s\n", m, m.SHA256)
	}
	if !*store {
		e.printf("check it with: gottp test --yang-dir %s %s\n", e.abs((*yangFlag)[0]), res.Parser)
	}
	if g != nil {
		e.printWrittenGuard(g)
	}
	return nil
}
