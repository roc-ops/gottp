// Package cli is the gottp command line: argument parsing, the shared rules
// every command follows, and the commands themselves. It is a thin front end
// over the engine packages; the only files it writes are those the engine
// returns.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/roc-ops/gottp/parser"
)

// Exit codes, shared by every command.
const (
	// ExitOK: the command did what was asked.
	ExitOK = 0
	// ExitCheckFailed: a check failed or a sample is unapproved.
	ExitCheckFailed = 1
	// ExitBroken: the library or the invocation is broken.
	ExitBroken = 2
	// ExitGuardBlocked: the sample guard blocked data leaving the machine.
	ExitGuardBlocked = 3
)

// Invocation is one run of the command line.
type Invocation struct {
	Args   []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Dir is the working folder: relative paths and the --library walk-up
	// start here.
	Dir string
	// Now gives the time approve stamps as accepted; nil means time.Now.
	Now func() time.Time
}

type command struct {
	name, args, summary string
	run                 func(ctx context.Context, env *env, args []string) error
}

var commands = []command{
	{"anonymize", "[--library <dir>] (--in-place | --out <dir>) [--discard-originals] [--by <name>] [--reuse-key] [--dry-run] [<path>...] | key new | key export <file> | key import <file>", "replace the findings in samples, version evidence and approved outputs with consistent, self-checked fakes (a person step); 'key' manages the library's anonymizer key", runAnonymize},
	{"approve", "[--library <dir>] [--yes] [--dry-run] [--strict] [--yang-dir <dir>] <parser>[/samples/<name>] | <platform>/commands/<command_stem>/templates/<n>", "run the gates, show the diff against the approved output, and on confirmation write the approved output and stamp the parser, or every software version that uses the template (a person step)", runApprove},
	{"coverage", "[--library <dir>] [<path>...]", "report what the samples exercise: template lines matched, sample lines matched, ignored or unmatched, and schema leaves the approved outputs fill; writes nothing", runCoverage},
	{"export", "bundle [flags] <platform>... | ttp [flags] <template-file> | <template> | <parser>", "build, prove and write schema bundles outside the library (a person step), or write a template's Python TTP copy", runExport},
	{"init", "[--name <name>] [--description <text>] [--dry-run] [<dir>]", "create a new, empty parser library", runInit},
	{"info", "[--library <dir>]", "show a library's name, id, format version, digest and parser counts", runInfo},
	{"guard", "[--library <dir>] [--staged] [<path>...] | accept <file> --value <v> --kind <k> --reason <text> [--by <name>]", "run the sample guard over the library (or the staged files); 'accept' records a safe finding in guard.yaml", runGuard},
	{"mcp", "[--library <dir>] [--allow-write] [--anonymize] [--yang-dir <dir>]", "serve the library to an external LLM over MCP on stdio: list, read, parse, check, infer schemas, run tests and report coverage; save_parser only with --allow-write", runMCP},
	{"parse", "[--library <dir>] [--expect-empty] [--source-map] [--strict] [--yang-dir <dir>] <parser> <sample-file> | [--library <dir>] [--yang-dir <dir>] [--name <name>] [--expect-empty-input <input>]... [--source-map] [--strict] <parser> --input <name>=<file>...", "run gate 1 and gate 2 on a sample file, or on a multi-input parser's set of captures, and print the output (with --source-map and --format json, and its source map); no compare, writes nothing", runParse},
	{"parser", "new [flags]", "create a new, human-made parser from a template (a person step)", runParser},
	{"reduce", "[--library <dir>] [--fingerprint <fp>] [--budget <n>] [--expect-empty] <parser> <sample-file> | [--library <dir>] [--fingerprint <fp>] [--budget <n>] [--expect-empty-input <input>]... <parser> --input <name>=<file>...", "cut a failing sample (or set of captures) down to a small anonymized sample that shows the same failure, through the sample guard, and print it; writes nothing", runReduce},
	{"sample", "add [flags] <parser> <file>", "add a sample to a parser and show what the sample guard finds in it (a person step)", runSample},
	{"schema", "infer [flags] <parser> | bind [flags] <parser> <module>... | rename-modules [flags]", "infer a parser's schema.yang and write its template's yang= binding; bind a parser to a standard YANG model instead; give commands' schemas version-free module names", runSchema},
	{"stamp", "[--library <dir>] [--dry-run] [--yang-dir <dir>] [<path>...]", "re-stamp the gottp version on the selected parsers, only if every test passes unchanged (a person step)", runStamp},
	{"test", "[--library <dir>] [--reports <file>] [--strict] [--yang-dir <dir>] [<path>...]", "check every test case of the library, or of the platform, software version and parser folders named; writes nothing but --reports", runTest},
	{"version", "", "show the gottp version", runVersion},
	{"yang", "tree [flags] <module file> | <module>[@<revision>]", "print a YANG module's RFC 8340 tree (the `pyang -f tree` layout), or one schema node path of it; writes nothing", runYANG},
	{"zip", "export [flags] | import <file.zip> --into <dir>", "export the library as a deterministic zip through the sample guard, or import one into a new folder (person steps)", runZip},
}

// Run runs the command line and returns the exit code.
func Run(ctx context.Context, inv Invocation) int {
	e := &env{inv: inv}
	if len(inv.Args) == 0 {
		e.usage(inv.Stderr)
		return ExitBroken
	}
	name, args := inv.Args[0], inv.Args[1:]
	switch name {
	case "help", "-h", "-help", "--help":
		e.usage(inv.Stdout)
		return ExitOK
	}
	for _, c := range commands {
		if c.name != name {
			continue
		}
		e.cmd = c
		err := c.run(ctx, e, args)
		return e.finish(err)
	}
	fmt.Fprintf(inv.Stderr, "gottp: unknown command %q\n\n", name)
	e.usage(inv.Stderr)
	return ExitBroken
}

func (e *env) usage(w io.Writer) {
	fmt.Fprintln(w, "Usage: gottp <command> [flags] [args]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Commands:")
	for _, c := range commands {
		fmt.Fprintf(w, "  %-9s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Run 'gottp <command> -h' for a command's flags.")
	fmt.Fprintln(w, "Exit codes: 0 ok, 1 a check failed, 2 library or invocation broken, 3 guard blocked.")
}

type env struct {
	inv    Invocation
	cmd    command
	format string
}

// exitError carries an exit code with its message.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

func broken(format string, args ...any) error {
	return &exitError{code: ExitBroken, msg: fmt.Sprintf(format, args...)}
}

var errHelp = errors.New("help shown")

func (e *env) finish(err error) int {
	if err == nil {
		return ExitOK
	}
	if errors.Is(err, errHelp) {
		return ExitOK
	}
	var x *exitError
	if errors.As(err, &x) {
		if x.msg != "" {
			fmt.Fprintf(e.inv.Stderr, "gottp %s: %s\n", e.cmd.name, x.msg)
		}
		return x.code
	}
	fmt.Fprintf(e.inv.Stderr, "gottp %s: %v\n", e.cmd.name, err)
	return ExitBroken
}

// flags returns a flag set for the current command with the shared
// --format flag.
func (e *env) flags() *flag.FlagSet {
	fs := flag.NewFlagSet("gottp "+e.cmd.name, flag.ContinueOnError)
	fs.SetOutput(e.inv.Stderr)
	fs.StringVar(&e.format, "format", "text", "output format: text or json")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: gottp %s %s\n\n%s.\n\nFlags:\n", e.cmd.name, e.cmd.args, e.cmd.summary)
		fs.PrintDefaults()
	}
	return fs
}

// parse parses flags that may come before, between or after positional
// arguments, and checks the shared ones. It returns the positional
// arguments; maxPositional < 0 allows any number.
func (e *env) parse(fs *flag.FlagSet, args []string, maxPositional int) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, errHelp
			}
			return nil, &exitError{code: ExitBroken}
		}
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
	if e.format != "text" && e.format != "json" {
		return nil, broken("--format must be text or json, not %q", e.format)
	}
	if maxPositional >= 0 && len(pos) > maxPositional {
		return nil, broken("too many arguments: %s (usage: gottp %s %s)", strings.Join(pos, " "), e.cmd.name, e.cmd.args)
	}
	return pos, nil
}

// abs resolves p against the working folder.
func (e *env) abs(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(e.inv.Dir, p)
}

// json writes v as indented JSON with a trailing newline. Map keys are
// sorted by encoding/json; result structs declare their fields in sorted
// order.
//
// It refuses a value that holds a failure report (parser.FailureReport,
// anywhere in it, by type): failure reports carry samples, and leave only
// through the sample guard, so such a value is printed with guardedJSON.
func (e *env) json(v any) error {
	if holdsFailureReport(reflect.ValueOf(v), map[reflect.Type]bool{}) {
		return fmt.Errorf("internal error: refusing to print %T as JSON without the sample guard: it holds failure reports (print it with guardedJSON)", v)
	}
	b, err := encodeJSON(v)
	if err != nil {
		return err
	}
	_, err = e.inv.Stdout.Write(b)
	return err
}

// encodeJSON is the JSON every command prints. No HTML escaping: output
// text is written as it is, as Python TTP writes it.
func encodeJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

var failureReportType = reflect.TypeOf(parser.FailureReport{})

// holdsFailureReport reports whether v's type can hold a failure report
// (whatever v holds now: an empty list of reports counts), looking into
// interface values too.
func holdsFailureReport(v reflect.Value, seen map[reflect.Type]bool) bool {
	if !v.IsValid() {
		return false
	}
	if typeHoldsFailureReport(v.Type(), seen) {
		return true
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return false
		}
		return holdsFailureReport(v.Elem(), seen)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if holdsFailureReport(v.Field(i), seen) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			if holdsFailureReport(v.Index(i), seen) {
				return true
			}
		}
	case reflect.Map:
		it := v.MapRange()
		for it.Next() {
			if holdsFailureReport(it.Key(), seen) || holdsFailureReport(it.Value(), seen) {
				return true
			}
		}
	}
	return false
}

// typeHoldsFailureReport reports whether a value of type t can hold a
// failure report without an interface in between.
func typeHoldsFailureReport(t reflect.Type, seen map[reflect.Type]bool) bool {
	if t == failureReportType {
		return true
	}
	if done, ok := seen[t]; ok {
		return done
	}
	seen[t] = false // a cycle holds nothing more
	holds := false
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		holds = typeHoldsFailureReport(t.Elem(), seen)
	case reflect.Map:
		holds = typeHoldsFailureReport(t.Key(), seen) || typeHoldsFailureReport(t.Elem(), seen)
	case reflect.Struct:
		for i := 0; i < t.NumField() && !holds; i++ {
			holds = typeHoldsFailureReport(t.Field(i).Type, seen)
		}
	}
	seen[t] = holds
	return holds
}

func (e *env) printf(format string, args ...any) {
	fmt.Fprintf(e.inv.Stdout, format, args...)
}

func sortedCopy(s []string) []string {
	out := append([]string(nil), s...)
	sort.Strings(out)
	return out
}
