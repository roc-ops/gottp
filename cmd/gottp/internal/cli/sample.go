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
		{"sample add", "[--library <dir>] <parser> <file> [--name <name>] [--version <v> (--evidence <file> | --asserted)] [--based-on <v>] [--yang-dir <dir>]... [--expect-empty] [--dry-run] | [--library <dir>] <parser> --name <name> --input <input>=<file>... [--version-input <input> | --version <v> (--evidence <file> | --asserted)] [--expect-empty-input <input>]... [--dry-run]", "add a sample (or a multi-input parser's sample set) to a parser, unapproved, and show what the sample guard finds in it (a person step)", runSampleAdd},
	}
	parserCommands = []command{
		{"parser new", "[--library <dir>] --platform <name> --version <v> (--command <cmd> | --name <name> --input <input>=<command>...) --template <file> [--sample <name> --sample-input <input>=<file>... [--version-input <input> | --evidence <file> | --asserted] [--expect-empty-input <input>]...] [--dry-run]", "create a new, human-made parser from a template: a single-command parser, or a multi-input parser with an optional first sample set (a person step)", runParserNew},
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
	name := fl.String("name", "", "the sample's name (default: the file's name without its extension, cleaned; required for a sample set); never a device's host name")
	version := fl.String("version", "", "the sample's software version (default: unknown); needs --evidence or --asserted")
	evidence := fl.String("evidence", "", "a file holding version evidence (such as show version output) that confirms --version; stored as evidence/<name>-version.txt")
	asserted := fl.Bool("asserted", false, "--version is what a person says, unconfirmed by evidence")
	expectEmpty := fl.Bool("expect-empty", false, "the command legitimately prints nothing to record (a single-command parser's sample)")
	var inputs, emptyInputs stringList
	fl.Var(&emptyInputs, "expect-empty-input", "a multi-input parser's `input` whose capture in the set legitimately has nothing to record; may be given more than once")
	fl.Var(&inputs, "input", "a multi-input parser's capture, as `input=file`: give one for each declared input, in place of the sample file")
	versionInput := fl.String("version-input", "", "a multi-input parser's `input` whose capture in the set shows the sample's software version (version_source input): the version is the parser's")
	dryRun := fl.Bool("dry-run", false, "check, show the files and the guard's findings, and write nothing")
	basedOn := fl.String("based-on", "", "for a software version with no version list yet: the software version whose list it starts from (default: the nearest by natural sort, lower first, then higher)")
	yangFlag := yangDirFlag(fl)
	pos, err := e.parse(fl, args, 2)
	if err != nil {
		return err
	}
	yangDir, err := e.yangDir(yangFlag)
	if err != nil {
		return err
	}
	multi := len(inputs) > 0
	switch {
	case multi && len(pos) != 1:
		return broken("want a parser, and its sample set as --input input=file, with no sample file (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	case !multi && len(pos) != 2:
		return broken("want a parser and a sample file, or a multi-input parser's sample set as --input input=file (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	case !multi && *versionInput != "":
		return broken("--version-input names a capture of a multi-input parser's sample set: give the set with --input input=file")
	case !multi && len(emptyInputs) > 0:
		return broken("--expect-empty-input marks a capture in a multi-input parser's sample set, which is given as --name <set> --input <input>=<file>... in place of a sample file (a single-command parser's sample is marked with --expect-empty instead)")
	case multi && *expectEmpty:
		return broken("a multi-input parser's sample set is marked expect-empty by input: use --expect-empty-input <input>")
	case multi && *name == "":
		return broken("--name is required for a sample set: there is no one file to take it from")
	}
	id, err := library.ParseID(strings.TrimPrefix(strings.TrimRight(pos[0], "/"), "./"))
	if err != nil {
		return broken("%v", err)
	}
	if id.Sample != "" {
		return broken("%s names a sample; give the parser, %s, and name the sample with --name", id, id.ParserDir())
	}
	req := &parser.AddSampleRequest{Name: *name, SoftwareVersion: *version, ExpectEmpty: *expectEmpty, ExpectEmptyInputs: emptyInputs, GottpVersion: recordVersion()}
	switch {
	case *versionInput != "" && (*version != "" || *evidence != "" || *asserted):
		return broken("--version-input takes the version from the set's own capture: give it alone, without --version, --evidence or --asserted")
	case *versionInput != "":
		req.VersionSource, req.VersionInput = parser.VersionFromInput, *versionInput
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
		hint := ""
		if multi {
			hint = ", or --version-input <input> (the set's own capture)"
		}
		return broken("say how --version %q is known: --evidence <file> (confirmed) or --asserted (a person says so)%s", *version, hint)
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
	if multi {
		if req.Inputs, err = e.readSet(inputs); err != nil {
			return err
		}
	} else if req.Text, err = e.readInput("sample", pos[1]); err != nil {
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
	res, err := library.AddSample(os.DirFS(root), id, req, library.AddSampleOptions{BasedOn: *basedOn, YANGDirs: yangDir})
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
	// The library's own files: a layout file (command.yaml, templates.yaml,
	// a version list) there already is replaced, every other file is new.
	for _, f := range res.Files {
		_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(f.Path)))
		if library.IsLayoutDoc(f.Path) && err == nil {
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
		if err := createFiles(root, "", created, replaced, before); err != nil {
			return err
		}
	}
	g, err := guardWritten(root, res.Files, *dryRun)
	if err != nil {
		return err
	}
	if e.format == "json" {
		return e.json(struct {
			DryRun        bool                   `json:"dry_run"`
			Files         []string               `json:"files"`
			FormatVersion int                    `json:"format_version"`
			Guard         *guard.Result          `json:"guard"`
			Kind          string                 `json:"kind"`
			LibraryDigest string                 `json:"library_digest"` // before the write; Guard's is after it
			LibraryID     string                 `json:"library_id"`
			Parser        string                 `json:"parser"`
			Sample        string                 `json:"sample"`
			BasedOn       string                 `json:"based_on,omitempty"`
			Tests         []library.ParserStatus `json:"tests,omitempty"`
		}{*dryRun, res.Paths, res.FormatVersion, g, res.Kind, res.LibraryDigest, res.LibraryID, res.Parser, res.Sample, res.BasedOn, res.Tests})
	}
	verb := "wrote"
	if *dryRun {
		verb = "would write"
	}
	for _, p := range res.Paths {
		e.printf("%s %s\n", verb, filepath.Join(root, filepath.FromSlash(p)))
	}
	if res.BasedOn != "" {
		e.printf("version list of %s based on %s (its pointers, no file copied)\n", path.Dir(res.Parser), res.BasedOn)
		for _, t := range res.Tests {
			e.printf("  %s %s\n", strings.ToUpper(t.Status), t.Parser)
		}
	}
	for _, n := range res.Notes {
		e.printf("note: %s\n", n)
	}
	if *dryRun {
		e.printf("would add sample %s to %s, unapproved\n", res.Sample, res.Parser)
	} else {
		e.printf("added sample %s to %s, unapproved: approve it with gottp approve %s/samples/%s\n", res.Sample, res.Parser, res.Parser, res.Sample)
	}
	e.printWrittenGuard(g)
	return nil
}

// readSet reads a multi-input parser's sample set, given as input=file
// flags, byte for byte. An input given twice is refused.
func (e *env) readSet(inputs []string) (map[string][]byte, error) {
	set := map[string][]byte{}
	for _, in := range inputs {
		name, file, ok := strings.Cut(in, "=")
		if !ok || name == "" || file == "" {
			return nil, broken("--input %q: want input=file", in)
		}
		if _, dup := set[name]; dup {
			return nil, broken("--input %s is given twice", name)
		}
		data, err := e.readInput("the capture of input "+name, file)
		if err != nil {
			return nil, err
		}
		set[name] = data
	}
	return set, nil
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
	g, err := library.GuardScan(fsys, &guard.Options{Paths: paths})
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
// file name (an address, a MAC, an email, a dotted host name), as it is or
// in its cleaned form (parser.CleanName), which is what names a folder or
// file: "rtr1 corp lab zz" and "10 1 2 3" become a dashed host name and
// address only once cleaned. It would name a file or folder, and names
// are shown unmasked in paths and messages. A name holding '/' or '\\' is
// split there, and each element (other than an empty one, "." and "..")
// is scanned, so a separator never hides a flagged value. A scan that
// can't run refuses too. The error shows only the guard's masked preview.
func guardName(what, name, hint string) error {
	return guardNameAs(what, name, hint, false)
}

// guardVersionName is guardName for a software version, which names a
// library's version list file (<platform>/versions/<v>.yaml) and a
// parser's version folder in the library's view: as the guard does for
// those names and the fields that hold the version (#487, #512, #862),
// the address rules (IPv4 and IPv6) are skipped on the version as given
// and on its cleaned form when the guard skips them there
// (guard.VersionNameSkips: one token with one address, bounded by the
// token's ends, a letter, '-' or '_'), so a four-part version such as
// 9.12.4.37 (cleaned, 9-12-4-37) passes and "9.12.4.37 mgmt 10.1.2.3" or
// http://10.1.2.3/x doesn't. Every other rule (a MAC, an email, a host
// name) applies as to any name.
func guardVersionName(what, name, hint string) error {
	return guardNameAs(what, name, hint, true)
}

func guardNameAs(what, name, hint string, version bool) error {
	if err := scanName(what, name, hint, version && guard.VersionNameSkips(name, name)); err != nil {
		return err
	}
	clean := parser.CleanName(name)
	if clean == "" || clean == name {
		return nil
	}
	return scanName(what, clean, hint, version && guard.VersionNameSkips(name, clean))
}

// scanName is guardName on one form of a name, leaving out address
// findings (IPv4 and IPv6) with skipAddr.
func scanName(what, name, hint string, skipAddr bool) error {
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
		for _, f := range g.Findings {
			if skipAddr && (f.Kind == guard.KindIPv4 || f.Kind == guard.KindIPv6) {
				continue
			}
			return broken("%s looks like %s %s (%q): names must not identify a device or a network; %s", what, article(f.Kind), f.Kind, f.Preview, hint)
		}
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
	cmd := fl.String("command", "", "the full command, with no alias expansion (a single-command parser)")
	name := fl.String("name", "", "a multi-input parser's name, which says what it joins (such as \"interfaces with version\"); its folder is the cleaned name")
	var inputs, sampleInputs, emptyInputs stringList
	fl.Var(&inputs, "input", "a multi-input parser's input, as `input=\"command\"` (the full command its capture comes from); give at least two")
	tmpl := fl.String("template", "", "the template file, written as template.ttp")
	sample := fl.String("sample", "", "a multi-input parser's first sample set's name (optional); never a device's host name")
	fl.Var(&sampleInputs, "sample-input", "a capture of the first sample set, as `input=file`: one for each declared input")
	versionInput := fl.String("version-input", "", "the first sample set's `input` whose capture shows its software version (version_source input); the version is --version")
	evidence := fl.String("evidence", "", "a file holding version evidence that confirms --version for the first sample set; stored as evidence/<sample>-version.txt")
	asserted := fl.Bool("asserted", false, "the first sample set's version is --version, as a person says, unconfirmed")
	fl.Var(&emptyInputs, "expect-empty-input", "an `input` whose capture in the first sample set legitimately has nothing to record; may be given more than once")
	expectEmpty := fl.Bool("expect-empty", false, "not for parser new: a single-command parser's samples are added with gottp sample add, and a first sample set's captures are marked with --expect-empty-input <input>")
	dryRun := fl.Bool("dry-run", false, "check, show the files, and write nothing")
	if _, err := e.parse(fl, args, 0); err != nil {
		return err
	}
	multi := *name != "" || len(inputs) > 0
	required := []struct{ flag, v string }{{"--platform", *platform}, {"--version", *version}, {"--template", *tmpl}}
	if multi {
		required = append(required, struct{ flag, v string }{"--name", *name})
	} else {
		required = append(required, struct{ flag, v string }{"--command", *cmd})
	}
	for _, f := range required {
		if f.v == "" {
			return broken("%s is required (usage: gottp %s %s)", f.flag, e.cmd.name, e.cmd.args)
		}
	}
	sampleFlags := *sample != "" || len(sampleInputs) > 0 || *versionInput != "" || *evidence != "" || *asserted || len(emptyInputs) > 0
	switch {
	case multi && *cmd != "":
		return broken("give --command (a single-command parser) or --name and --input (a multi-input parser), not both")
	case *expectEmpty && multi:
		return broken("a multi-input parser's sample set is marked expect-empty by input: use --expect-empty-input <input>")
	case *expectEmpty:
		return broken("--expect-empty marks a single-command parser's sample: add it with gottp sample add <parser> <file> --expect-empty")
	case multi && len(inputs) < parser.MinInputs:
		return broken("a multi-input parser declares at least %d inputs: --input <input>=\"<command>\" for each", parser.MinInputs)
	case !multi && sampleFlags:
		return broken("a first sample set is for a multi-input parser: add a single-command parser's samples with gottp sample add")
	case sampleFlags && (*sample == "" || len(sampleInputs) == 0):
		return broken("a first sample set needs --sample <name> and its captures as --sample-input <input>=<file>")
	}
	title := []struct{ what, v string }{{"--platform", *platform}, {"--version", *version}, {"--command", *cmd}}
	if multi {
		title[2] = struct{ what, v string }{"--name", *name}
	}
	for _, f := range title {
		check := guardName
		if f.what == "--version" {
			check = guardVersionName
		}
		if err := check(f.what, f.v, "folders are named after it"); err != nil {
			return err
		}
	}
	req := &library.NewParserRequest{Platform: *platform, SoftwareVersion: *version, Command: *cmd, Name: *name, Created: e.now()}
	if multi {
		req.Inputs = map[string]string{}
		for _, in := range inputs {
			n, c, ok := strings.Cut(in, "=")
			if !ok || n == "" || c == "" {
				return broken("--input %q: want input=\"command\"", in)
			}
			if _, dup := req.Inputs[n]; dup {
				return broken("--input %s is given twice", n)
			}
			// An input name names every capture file of the parser.
			if err := guardName("--input "+n, n, "choose another input name"); err != nil {
				return err
			}
			req.Inputs[n] = c
		}
	}
	text, err := e.readInput("template", *tmpl)
	if err != nil {
		return err
	}
	req.Template = string(text)
	if *sample != "" {
		sreq := &parser.AddSampleRequest{Name: *sample, ExpectEmptyInputs: emptyInputs, GottpVersion: recordVersion()}
		switch {
		case *versionInput != "" && (*evidence != "" || *asserted), *evidence != "" && *asserted:
			return broken("say how the first sample set's version is known once: --version-input <input>, --evidence <file> or --asserted")
		case *versionInput != "":
			sreq.SoftwareVersion, sreq.VersionSource, sreq.VersionInput = *version, parser.VersionFromInput, *versionInput
		case *evidence != "":
			sreq.SoftwareVersion, sreq.VersionSource = *version, parser.VersionFromEvidence
			if sreq.Evidence, err = e.readInput("version evidence", *evidence); err != nil {
				return err
			}
		case *asserted:
			sreq.SoftwareVersion, sreq.VersionSource = *version, parser.VersionAsserted
		default:
			sreq.SoftwareVersion, sreq.VersionSource = parser.UnknownSoftwareVersion, parser.VersionUnknown
		}
		if err := parser.CheckNewSampleName(sreq.Name); err != nil {
			return broken("--sample: %v", err)
		}
		if err := guardName("the sample name", sreq.Name, "pass another --sample <name>"); err != nil {
			return err
		}
		if sreq.Inputs, err = e.readSet(sampleInputs); err != nil {
			return err
		}
		req.Sample = sreq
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
	res, err := library.NewParser(os.DirFS(root), req)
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
		var created, replaced []library.File
		before := map[string][]byte{}
		for _, f := range res.Files {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
			if library.IsLayoutDoc(f.Path) && err == nil {
				replaced = append(replaced, f)
				before[f.Path] = data
			} else {
				created = append(created, f)
			}
		}
		if err := createFiles(root, "", created, replaced, before); err != nil {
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
			Sample        string        `json:"sample,omitempty"`
		}{*dryRun, res.Paths, res.FormatVersion, g, res.Kind, res.LibraryDigest, res.LibraryID, res.NewPlatform, res.Parser, res.Sample})
	}
	verb := "wrote"
	if *dryRun {
		verb = "would write"
	}
	for _, p := range res.Paths {
		e.printf("%s %s\n", verb, filepath.Join(root, filepath.FromSlash(p)))
	}
	switch {
	case *dryRun:
	case res.Sample != "":
		e.printf("created parser %s with sample set %s, unapproved: approve it with gottp approve %s/samples/%s\n", res.Parser, res.Sample, res.Parser, res.Sample)
	case multi:
		e.printf("created parser %s; add sample sets with gottp sample add %s --name <name> --input <input>=<file>...\n", res.Parser, res.Parser)
	default:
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
