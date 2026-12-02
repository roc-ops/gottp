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

func runParse(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	expectEmpty := fl.Bool("expect-empty", false, "the sample legitimately has nothing to record (as a manifest's expect_empty marks a library sample): gate 2 wants output with no record")
	pos, err := e.parse(fl, args, 2)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return broken("want a parser and a sample file (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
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
	samplePath := e.abs(pos[1])
	text, err := os.ReadFile(samplePath)
	if err != nil {
		return broken("sample file: %v", err)
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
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

	base := filepath.Base(samplePath)
	name := strings.TrimSuffix(base, filepath.Ext(base))
	if name == "" {
		name = base // ".txt": nothing is left without the extension
	}
	res, err := p.Parse(name, text, &parser.ParseOptions{ExpectEmpty: *expectEmpty})
	if err != nil {
		return broken("%s: %v", id, err)
	}
	digest, err := library.Digest(os.DirFS(root))
	if err != nil {
		return broken("library %s: %v", root, err)
	}
	res.SetLibrary(lib.Config.ID, digest)
	if e.format == "json" {
		var reports []parser.FailureReport
		if res.Report != nil {
			reports = append(reports, *res.Report)
		}
		if err := e.guardedJSON(root, res, reports, lib.Config.ID, digest); err != nil {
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
	return nil
}

// printFailures lists a parse's failures and warnings on stderr.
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
		return
	}
	fmt.Fprintf(w, "gottp parse: %s failed on %s\n", res.Parser.Path, res.Sample.Sample)
}

// describeFailure is one failure on a line: rule, where, message.
func describeFailure(f parser.Failure) string {
	var at []string
	if f.Sample != "" {
		s := f.Sample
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
	return s + ": " + f.Message
}
