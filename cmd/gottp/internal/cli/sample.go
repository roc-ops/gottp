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
	"strings"
	"testing/fstest"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// gottp sample add and gottp parser new are person steps
// (library.PersonSteps): never offer them over MCP.

// sampleCommands and parserCommands are the subcommands of gottp sample and
// gottp parser.
var (
	sampleCommands = []command{
		{"sample add", "[--library <dir>] <parser> <file> [--name <name>] [--version <v> (--evidence <file> | --asserted)] [--expect-empty] [--dry-run]", "add a sample to a parser, unapproved, and show what the sample guard finds in it (a person step)", runSampleAdd},
	}
	parserCommands = []command{
		{"parser new", "[--library <dir>] --platform <name> --version <v> --command <cmd> --template <file> [--dry-run]", "create a new, human-made parser from a template (a person step)", runParserNew},
	}
)

func runSample(ctx context.Context, e *env, args []string) error {
	return e.subcommand(ctx, args, "sample", sampleCommands)
}

func runParser(ctx context.Context, e *env, args []string) error {
	return e.subcommand(ctx, args, "parser", parserCommands)
}

// subcommand runs the subcommand of group that args name.
func (e *env) subcommand(ctx context.Context, args []string, group string, cmds []command) error {
	if len(args) > 0 {
		for _, c := range cmds {
			if c.name == group+" "+args[0] {
				e.cmd = c
				return c.run(ctx, e, args[1:])
			}
		}
	}
	usage := func(w io.Writer) {
		fmt.Fprintln(w, "Usage:")
		for _, c := range cmds {
			fmt.Fprintf(w, "  gottp %s %s\n      %s\n", c.name, c.args, c.summary)
		}
	}
	if len(args) > 0 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help") {
		usage(e.inv.Stdout)
		return errHelp
	}
	usage(e.inv.Stderr)
	if len(args) == 0 {
		return broken("want a subcommand")
	}
	return broken("unknown subcommand %q", args[0])
}

// readInput reads a file the person named (a sample, version evidence or
// template), which must be a regular file.
func (e *env) readInput(what, name string) ([]byte, error) {
	p := e.abs(name)
	fi, err := os.Stat(p)
	if err != nil {
		return nil, broken("%s %s: %v", what, p, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, broken("%s %s is not a regular file", what, p)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, broken("%s %s: %v", what, p, err)
	}
	return data, nil
}

func runSampleAdd(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	name := fl.String("name", "", "the sample's name (default: the file's name without its extension, cleaned); never a device's host name")
	version := fl.String("version", "", "the sample's software version (default: unknown); needs --evidence or --asserted")
	evidence := fl.String("evidence", "", "a file holding version evidence (such as show version output) that confirms --version; stored as evidence/<name>-version.txt")
	asserted := fl.Bool("asserted", false, "--version is what a person says, unconfirmed by evidence")
	expectEmpty := fl.Bool("expect-empty", false, "the command legitimately prints nothing to record")
	dryRun := fl.Bool("dry-run", false, "check, show the files and the guard's findings, and write nothing")
	pos, err := e.parse(fl, args, 2)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return broken("want a parser and a sample file (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}
	id, err := library.ParseID(strings.TrimPrefix(strings.TrimRight(pos[0], "/"), "./"))
	if err != nil {
		return broken("%v", err)
	}
	if id.Sample != "" {
		return broken("%s names a sample; give the parser, %s, and name the sample with --name", id, id.ParserDir())
	}
	req := &parser.AddSampleRequest{Name: *name, SoftwareVersion: *version, ExpectEmpty: *expectEmpty}
	switch {
	case *evidence != "" && *asserted:
		return broken("give --evidence or --asserted, not both")
	case *version == "" && (*evidence != "" || *asserted):
		return broken("--evidence and --asserted say how --version is known: give --version too")
	case *version == "":
		req.SoftwareVersion, req.VersionSource = parser.UnknownSoftwareVersion, parser.VersionUnknown
	case *evidence != "":
		req.VersionSource = parser.VersionFromEvidence
	case *asserted:
		req.VersionSource = parser.VersionAsserted
	default:
		return broken("say how --version %q is known: --evidence <file> (confirmed) or --asserted (a person says so)", *version)
	}
	if req.Name == "" {
		base := filepath.Base(pos[1])
		if ext := filepath.Ext(base); ext != base {
			base = strings.TrimSuffix(base, ext)
		}
		// The file's own name, before cleanup turns an address or a
		// dotted host name into something the guard no longer sees.
		if err := guardName("the sample file's name", base, "pass --name <name>"); err != nil {
			return err
		}
		req.Name = parser.CleanName(base)
		if req.Name == "" {
			return broken("the sample file's name has no letter or digit; pass --name <name>")
		}
	}
	// The name's own rules first, so --name x.txt is told it ends in .txt.
	if err := parser.CheckNewSampleName(req.Name); err != nil {
		return broken("%v", err)
	}
	if err := guardName("the sample name", req.Name, "pass another --name <name>"); err != nil {
		return err
	}
	if req.Text, err = e.readInput("sample", pos[1]); err != nil {
		return err
	}
	if *evidence != "" {
		if req.Evidence, err = e.readInput("version evidence", *evidence); err != nil {
			return err
		}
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
	res, err := library.AddSample(os.DirFS(root), id, req)
	var le *parser.LoadError
	switch {
	case errors.As(err, &le):
		return loadError(root, err)
	case errors.Is(err, library.ErrNoSuchParser):
		return broken("no parser %s in library %s", id.ParserDir(), root)
	case err != nil:
		return broken("%s: %v", id, err)
	}

	var created, replaced []library.File
	before := map[string][]byte{}
	for _, f := range res.Files {
		if path.Base(f.Path) == parser.ManifestFile {
			replaced = append(replaced, f)
		} else {
			created = append(created, f)
		}
	}
	if !*dryRun {
		beforeWrite()
		if err := checkUnchanged(root, res.LibraryDigest, "sample add"); err != nil {
			return err
		}
		// The manifest as the engine read it: if another writer replaces
		// it before ours goes in, nothing is written.
		for _, f := range replaced {
			if before[f.Path], err = os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path))); err != nil {
				return err
			}
		}
		if err := checkUnchanged(root, res.LibraryDigest, "sample add"); err != nil {
			return err
		}
		if err := createFiles(root, res.Parser, created, replaced, before); err != nil {
			return err
		}
	}
	g, err := guardWritten(root, res.Files, *dryRun)
	if err != nil {
		return err
	}

	if e.format == "json" {
		return e.json(struct {
			DryRun        bool          `json:"dry_run"`
			Files         []string      `json:"files"`
			FormatVersion int           `json:"format_version"`
			Guard         *guard.Result `json:"guard"`
			Kind          string        `json:"kind"`
			LibraryDigest string        `json:"library_digest"` // before the write; Guard's is after it
			LibraryID     string        `json:"library_id"`
			Parser        string        `json:"parser"`
			Sample        string        `json:"sample"`
		}{*dryRun, res.Paths, res.FormatVersion, g, res.Kind, res.LibraryDigest, res.LibraryID, res.Parser, res.Sample})
	}
	verb := "wrote"
	if *dryRun {
		verb = "would write"
	}
	for _, p := range res.Paths {
		e.printf("%s %s\n", verb, filepath.Join(root, filepath.FromSlash(p)))
	}
	if *dryRun {
		e.printf("would add sample %s to %s, unapproved\n", res.Sample, res.Parser)
	} else {
		e.printf("added sample %s to %s, unapproved: approve it with gottp approve %s/samples/%s\n", res.Sample, res.Parser, res.Parser, res.Sample)
	}
	e.printWrittenGuard(g)
	return nil
}

// guardWritten runs the sample guard over the files a step wrote, or would
// write with dryRun, and nothing else.
func guardWritten(root string, files []library.File, dryRun bool) (*guard.Result, error) {
	var fsys fs.FS = os.DirFS(root)
	if dryRun {
		fsys = guard.OverlayFS(fsys, files)
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	g, err := guard.Scan(fsys, &guard.Options{Paths: paths})
	if err != nil {
		if dryRun {
			return nil, broken("the sample guard couldn't run: %v", err)
		}
		return nil, broken("the files were written, but the sample guard couldn't run: %v", err)
	}
	g.SetLibrary(libraryIdentity(fsys))
	return g, nil
}

// printWrittenGuard lists the guard's findings in the files a step wrote,
// masked, and what to do about them.
func (e *env) printWrittenGuard(g *guard.Result) {
	printFindings(e.inv.Stdout, g)
	n := len(g.Findings)
	switch {
	case n > 0:
		e.printf("\nThe sample guard finds %d %s in these files (%d accepted): anonymize them (gottp anonymize) or accept each safe one (gottp guard accept <file> --value <value> --kind <kind> --reason <why>) before they leave this machine.\n",
			n, plural(n, "value", "values"), g.Accepted)
	case len(g.Problems) > 0:
		e.printf("\nThe sample guard couldn't check these files: %d %s.\n", len(g.Problems), plural(len(g.Problems), "problem", "problems"))
	default:
		e.printf("The sample guard passes these files: no finding (%d accepted).\n", g.Accepted)
	}
}

// guardName refuses a name the sample guard's pattern layer flags as a
// file name (an address, a MAC, an email, a dotted host name): it would
// name a file or folder, and names are shown unmasked in paths and
// messages. A name holding '/' or '\\' is split there, and each element
// (other than an empty one, "." and "..") is scanned, so a separator never
// hides a flagged value. A scan that can't run refuses too. The error shows
// only the guard's masked preview.
func guardName(what, name, hint string) error {
	for _, el := range strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' }) {
		if el == "." || el == ".." {
			continue
		}
		p := "n/" + el + ".txt"
		if !fs.ValidPath(p) {
			return broken("%s can't be checked by the sample guard; %s", what, hint)
		}
		g, err := guard.Scan(fstest.MapFS{p: {Data: []byte{}}}, &guard.Options{Paths: []string{p}})
		if err != nil {
			return broken("%s can't be checked by the sample guard (%v); %s", what, err, hint)
		}
		if len(g.Findings) == 0 {
			continue
		}
		f := g.Findings[0]
		return broken("%s looks like %s %s (%q): names must not identify a device or a network; %s", what, article(f.Kind), f.Kind, f.Preview, hint)
	}
	return nil
}

func article(kind string) string {
	if strings.ContainsRune("aeiou", rune(kind[0])) {
		return "an"
	}
	return "a"
}

func runParserNew(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	platform := fl.String("platform", "", "the platform, exactly as its platform.yaml says it (a new platform gets a platform.yaml)")
	version := fl.String("version", "", "the software version, or unknown")
	cmd := fl.String("command", "", "the full command, with no alias expansion")
	tmpl := fl.String("template", "", "the template file, written as template.ttp")
	dryRun := fl.Bool("dry-run", false, "check, show the files, and write nothing")
	if _, err := e.parse(fl, args, 0); err != nil {
		return err
	}
	for _, f := range []struct{ flag, v string }{{"--platform", *platform}, {"--version", *version}, {"--command", *cmd}, {"--template", *tmpl}} {
		if f.v == "" {
			return broken("%s is required (usage: gottp %s %s)", f.flag, e.cmd.name, e.cmd.args)
		}
	}
	for _, f := range []struct{ what, v string }{{"--platform", *platform}, {"--version", *version}, {"--command", *cmd}} {
		if err := guardName(f.what, f.v, "folders are named after it"); err != nil {
			return err
		}
	}
	text, err := e.readInput("template", *tmpl)
	if err != nil {
		return err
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
	res, err := library.NewParser(os.DirFS(root), &library.NewParserRequest{
		Platform: *platform, SoftwareVersion: *version, Command: *cmd, Template: string(text), Created: e.now(),
	})
	var le *parser.LoadError
	switch {
	case errors.As(err, &le):
		return loadError(root, err)
	case err != nil:
		return broken("%v", err)
	}
	if !*dryRun {
		beforeWrite()
		if err := checkUnchanged(root, res.LibraryDigest, "parser new"); err != nil {
			return err
		}
		if err := createFiles(root, "", res.Files, nil, nil); err != nil {
			return err
		}
	}
	g, err := guardWritten(root, res.Files, *dryRun)
	if err != nil {
		return err
	}
	if e.format == "json" {
		return e.json(struct {
			DryRun        bool          `json:"dry_run"`
			Files         []string      `json:"files"`
			FormatVersion int           `json:"format_version"`
			Guard         *guard.Result `json:"guard"`
			Kind          string        `json:"kind"`
			LibraryDigest string        `json:"library_digest"` // before the write; Guard's is after it
			LibraryID     string        `json:"library_id"`
			NewPlatform   bool          `json:"new_platform"`
			Parser        string        `json:"parser"`
		}{*dryRun, res.Paths, res.FormatVersion, g, res.Kind, res.LibraryDigest, res.LibraryID, res.NewPlatform, res.Parser})
	}
	verb := "wrote"
	if *dryRun {
		verb = "would write"
	}
	for _, p := range res.Paths {
		e.printf("%s %s\n", verb, filepath.Join(root, filepath.FromSlash(p)))
	}
	if !*dryRun {
		e.printf("created parser %s; add samples with gottp sample add %s <file>\n", res.Parser, res.Parser)
	}
	e.printWrittenGuard(g)
	return nil
}

// beforeWrite runs between the engine's read and the write; tests set it
// to change the library there.
var beforeWrite = func() {}

// checkUnchanged refuses to write when the library's files changed since
// the engine read them: the files to write were checked against what it
// read.
func checkUnchanged(root, digest, cmd string) error {
	now, err := library.Digest(os.DirFS(root))
	if err != nil || now != digest {
		return broken("the library's files changed while gottp %s read them, so nothing was written: run it again", cmd)
	}
	return nil
}
