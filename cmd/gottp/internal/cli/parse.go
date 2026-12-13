package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// stringList is a flag that may be given more than once.
type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ", ") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

func runParse(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	expectEmpty := fl.Bool("expect-empty", false, "the sample legitimately has nothing to record (as a manifest's expect_empty marks a library sample): gate 2 wants output with no record")
	var inputs, emptyInputs stringList
	fl.Var(&inputs, "input", "a multi-input parser's capture, as `name=file`: give one for each declared input, in place of the sample file")
	fl.Var(&emptyInputs, "expect-empty-input", "a multi-input parser's `input` whose capture legitimately has nothing to record (as a manifest's expect_empty list marks it); may be given more than once")
	setName := fl.String("name", "set", "the sample set's name, with --input")
	strict := fl.Bool("strict", false, "fail a parse that passes with warnings: exit 1 and say why, after printing the output and the warnings as without it")
	sourceMap := fl.Bool("source-map", false, "add the output's source map to the parse result (needs --format json): for each sample line, the template lines that matched it")
	yangFlag := yangDirFlag(fl)
	pos, err := e.parse(fl, args, 2)
	if err != nil {
		return err
	}
	yangDir, err := e.yangDir(yangFlag)
	if err != nil {
		return err
	}
	if *sourceMap && e.format != "json" {
		return broken("--source-map adds the source map to the JSON parse result, which the sample guard checks: use it with --format json")
	}
	multi := len(inputs) > 0
	switch {
	case multi && len(pos) != 1:
		return broken("want a parser, and its captures as --input name=file, with no sample file (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	case !multi && len(pos) != 2:
		return broken("want a parser and a sample file, or a multi-input parser's captures as --input name=file (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	case !multi && len(emptyInputs) > 0:
		return broken("--expect-empty-input marks a capture of a multi-input parser's set: give the captures with --input name=file")
	case multi && *expectEmpty:
		return broken("a multi-input parser's set is marked expect-empty by input: use --expect-empty-input <input>")
	}
	// Shell completion writes "./" before and "/" after a folder.
	idArg := strings.TrimPrefix(strings.TrimRight(pos[0], "/"), "./")
	id, err := library.ParseID(idArg)
	if err != nil {
		return broken("%v", err)
	}
	if id.Sample != "" {
		return broken("%s names a sample; give the parser, %s, and the sample file", id, id.ParserDir())
	}
	var text []byte
	var samplePath string
	set := map[string][]byte{}
	if multi {
		for _, in := range inputs {
			name, file, ok := strings.Cut(in, "=")
			if !ok || name == "" || file == "" {
				return broken("--input %q: want name=file", in)
			}
			if _, dup := set[name]; dup {
				return broken("--input %s is given twice", name)
			}
			data, err := os.ReadFile(e.abs(file))
			if err != nil {
				return broken("--input %s: %v", name, err)
			}
			set[name] = data
		}
	} else {
		samplePath = e.abs(pos[1])
		if text, err = os.ReadFile(samplePath); err != nil {
			return broken("sample file: %v", err)
		}
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	lib, err := library.Load(os.DirFS(root))
	if err != nil {
		return loadError(root, err)
	}
	lib.SupplyModules(yangDir...)
	var p *parser.Parser
	for _, q := range lib.Parsers {
		if q.Dir == id.ParserDir() {
			p = q
		}
	}
	if p == nil {
		return broken("no parser %s in library %s", id, root)
	}

	var res *parser.ParseResult
	switch {
	case multi && !p.Manifest.MultiInput():
		return broken("%s is a single-command parser: give one sample file, not --input", id)
	case !multi && p.Manifest.MultiInput():
		return broken("%s is a multi-input parser: give a capture of each declared input as --input name=file (%s), not a sample file", id, strings.Join(p.Manifest.InputNames(), ", "))
	case multi:
		res, err = p.ParseInputs(*setName, set, &parser.ParseOptions{ExpectEmptyInputs: emptyInputs, SourceMap: *sourceMap})
	default:
		base := filepath.Base(samplePath)
		name := strings.TrimSuffix(base, filepath.Ext(base))
		if name == "" {
			name = base // ".txt": nothing is left without the extension
		}
		res, err = p.Parse(name, text, &parser.ParseOptions{ExpectEmpty: *expectEmpty, SourceMap: *sourceMap})
	}
	if err != nil {
		return broken("%s: %v", id, err)
	}
	digest, err := library.Digest(os.DirFS(root))
	if err != nil {
		return broken("library %s: %v", root, err)
	}
	res.SetLibrary(lib.Config.ID, digest)
	if e.format == "json" {
		if err := e.guardedJSON(root, res, lib.Config.ID, digest); err != nil {
			return err
		}
	} else {
		if res.Output != nil {
			var b bytes.Buffer
			if err := json.Indent(&b, res.Output, "", "  "); err != nil {
				return err
			}
			b.WriteByte('\n')
			if _, err := e.inv.Stdout.Write(b.Bytes()); err != nil {
				return err
			}
		}
		e.printFailures(res)
	}
	if !res.Passed {
		return &exitError{code: ExitCheckFailed}
	}
	// --strict fails a parse that passed with warnings (#903), as approve
	// --strict refuses to approve one: the result is printed as without
	// it, then the exit is 1.
	if n := len(res.Warnings); *strict && n > 0 {
		at := "listed above"
		if e.format == "json" {
			at = "in the JSON result on stdout, under warnings"
		}
		return &exitError{code: ExitCheckFailed, msg: fmt.Sprintf("--strict: %s passed on %s with %d %s (%s); under --strict a parse with warnings fails: fix each one or report it", res.Parser.Path, res.Sample.Sample, n, plural(n, "warning", "warnings"), at)}
	}
	return nil
}

// printFailures lists a parse's failures and warnings on stderr, and
// how many warnings a parse that passed has.
func (e *env) printFailures(res *parser.ParseResult) {
	w := e.inv.Stderr
	var all []parser.Failure
	all = append(all, res.Failures...)
	all = append(all, res.Sample.Gate1.Failures...)
	if res.Sample.Gate2 != nil {
		all = append(all, res.Sample.Gate2.Failures...)
	}
	for _, f := range all {
		fmt.Fprintf(w, "FAIL %s\n", describeFailure(f))
	}
	for _, f := range res.Warnings {
		fmt.Fprintf(w, "WARN %s\n", describeFailure(f))
	}
	if res.Passed {
		// A parse that passed with warnings isn't finished (#887): the
		// count goes under the warnings, as gottp test's verdict line
		// carries it.
		if n := len(res.Warnings); n > 0 {
			fmt.Fprintf(w, "gottp parse: %s passed on %s with %d %s (listed above)\n", res.Parser.Path, res.Sample.Sample, n, plural(n, "warning", "warnings"))
		}
		return
	}
	fmt.Fprintf(w, "gottp parse: %s failed on %s\n", res.Parser.Path, res.Sample.Sample)
}

// describeFailure is one failure on a line: rule, where, message.
func describeFailure(f parser.Failure) string {
	return failureAt(f, false) + ": " + f.Message
}

// describeSetFailure is a multi-input parser's failure on a line: rule,
// where (its sample named as a set), message.
func describeSetFailure(f parser.Failure) string { return failureAt(f, true) + ": " + f.Message }

// describerFor returns how a parser's failures are written on a line:
// describeSetFailure for a multi-input parser, else describeFailure.
func describerFor(multi bool) func(parser.Failure) string {
	if multi {
		return describeSetFailure
	}
	return describeFailure
}

// failureAt is a failure's rule and where it is (sample, input, line and
// template line), without its message. With set, the sample is named as a
// set even when no input is named.
func failureAt(f parser.Failure, set bool) string {
	var at []string
	if f.Sample != "" {
		s := f.Sample
		switch {
		case f.Input != "":
			// A multi-input parser's sample set and its capture, told
			// apart: "set lab, input version line 2".
			s = "set " + f.Sample + ", input " + f.Input
		case set:
			s = "set " + f.Sample
		}
		if len(f.Lines) > 0 {
			s += fmt.Sprintf(" line %d", f.Lines[0])
		}
		at = append(at, s)
	}
	if f.TemplateLine > 0 {
		at = append(at, fmt.Sprintf("template line %d", f.TemplateLine))
	}
	s := f.Rule
	if len(at) > 0 {
		s += " (" + strings.Join(at, ", ") + ")"
	}
	return s
}
