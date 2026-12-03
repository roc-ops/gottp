// Package mcpserver is gottp's MCP server: the tools an external LLM uses to
// read, parse, check and test the parsers of one library, and (only when the
// person starting the server allows it) to save a parser's template, schema
// and manifest fields.
//
// It is a front end over the engine (packages parser, library and guard) and
// makes no pass or fail decision of its own. It never offers a person step
// (library.PersonSteps): no approve, stamp, guard accept, anonymize, bundle
// or zip export.
//
// Every tool result leaves through one function, respond, which runs the
// sample guard over the exact bytes returned. The only way to add a tool is
// addTool, and a tool handler can't build an MCP result itself: it returns a
// *reply, which only respond turns into one.
package mcpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"testing/fstest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// Options configure a server.
type Options struct {
	// Root is the library root folder on disk.
	Root string
	// AllowWrite registers save_parser. Without it the server never writes.
	AllowWrite bool
	// AnonymizeKey is the library's anonymizer key. When set, every
	// response is built from a self-checked anonymized copy of the library
	// (made in memory, never written) and says so. Nil serves the library
	// as it is, through the guard.
	AnonymizeKey []byte
	// Version is the running gottp's version, "" for a development build:
	// run_tests compares stamps with it.
	Version string
	// Write writes files under root atomically, replacing those that exist
	// (the command line's writer). Required with AllowWrite.
	Write func(root string, files []parser.File) error
	// Now is the clock save_parser records provenance with; nil is
	// time.Now.
	Now func() time.Time
}

// Tool names. ToolNames lists those a server registers.
const (
	ToolListParsers = "list_parsers"
	ToolReadParser  = "read_parser"
	ToolParse       = "parse"
	ToolCheck       = "check"
	ToolInferSchema = "infer_schema"
	ToolRunTests    = "run_tests"
	ToolSaveParser  = "save_parser"
)

// ToolNames returns the tools a server registers, in registration order.
func ToolNames(allowWrite bool) []string {
	names := []string{ToolListParsers, ToolReadParser, ToolParse, ToolCheck, ToolInferSchema, ToolRunTests}
	if allowWrite {
		names = append(names, ToolSaveParser)
	}
	return names
}

// MetaAnonymized is the _meta key every result of an --anonymize server
// carries, set to true.
const MetaAnonymized = "gottp/anonymized"

// AnonymizedNotice starts every result of an --anonymize server.
const AnonymizedNotice = "ANONYMIZED: this result was built from a self-checked anonymized copy of the library, made in memory by the server: addresses, names, serials and secrets in samples, version evidence and approved outputs are consistent fakes, not the real values. Templates, schemas and manifests are not anonymized. Nothing was written."

type server struct {
	opts Options
	mcp  *mcp.Server
}

// New returns a server for the library at opts.Root. It reads the library
// once to fail early on a missing or broken library.yaml; every tool call
// reads it again, so it sees changes made since.
func New(opts Options) (*mcp.Server, error) {
	if opts.AllowWrite && opts.Write == nil {
		return nil, errors.New("mcpserver: AllowWrite needs a Write function")
	}
	if opts.AnonymizeKey != nil && len(opts.AnonymizeKey) != guard.KeySize {
		return nil, fmt.Errorf("mcpserver: the anonymizer key must be %d bytes", guard.KeySize)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	data, err := os.ReadFile(path.Join(opts.Root, library.LibraryFile))
	if err != nil {
		return nil, fmt.Errorf("%s: no %s there: %w", opts.Root, library.LibraryFile, err)
	}
	if _, err := library.ParseConfig(data); err != nil {
		return nil, fmt.Errorf("%s: %w", path.Join(opts.Root, library.LibraryFile), err)
	}
	s := &server{opts: opts}
	instr := "Tools over one gottp parser library. Parsers are named by library-relative ids, <platform>/<software_version>/<command_stem>, as list_parsers shows them. A failing parser is a successful result whose JSON holds the failure report; isError means the call itself failed or the sample guard blocked the response. Approving output, stamping, accepting guard findings, anonymizing and exporting are a person's steps and are not offered here."
	if opts.AnonymizeKey != nil {
		instr += " " + AnonymizedNotice
	}
	s.mcp = mcp.NewServer(&mcp.Implementation{Name: "gottp", Version: versionOr(opts.Version)}, &mcp.ServerOptions{Instructions: instr})
	s.register()
	return s.mcp, nil
}

func versionOr(v string) string {
	if v == "" {
		return "(devel)"
	}
	return v
}

// reply is what a tool handler returns: a payload and what the guard needs to
// know about it. Only respond turns it into an MCP result.
type reply struct {
	// payload is encoded to JSON once; those exact bytes are guarded and
	// returned.
	payload any
	// fsys is the library view the payload was built from: its guard.yaml
	// files hold the acceptances.
	fsys fs.FS
	// refused marks a call that failed but carries a payload (save_parser
	// refusing on its gates); message says why.
	refused bool
	message string
	// llm lists the JSON Pointers (prefixes) of content the LLM supplied
	// itself in this call, which the guard doesn't hold against the
	// response. "" alone means the whole payload is the LLM's own.
	llm []string
	// sources are library files and folders whose content the payload
	// carries or is derived from: the guard also scans them, with both
	// layers (a sensitive variable's value in a sample is only found
	// through the parser's source map).
	sources []string
}

// callError is a call failure whose message is guarded against fsys.
type callError struct {
	fsys fs.FS
	err  error
}

func (e *callError) Error() string { return e.err.Error() }

// failf returns a call failure.
func failf(fsys fs.FS, format string, args ...any) error {
	return &callError{fsys: fsys, err: fmt.Errorf(format, args...)}
}

// respond is the one way a result leaves the server. It encodes the reply's
// payload, runs the sample guard over those exact bytes (and over the
// library files the payload carries), and returns them, or, when the guard
// blocks, an isError result with the guard's masked findings only. A call
// failure's message goes through the guard too.
func (s *server) respond(r *reply, err error) *mcp.CallToolResult {
	if err != nil {
		var fsys fs.FS
		var ce *callError
		if errors.As(err, &ce) {
			fsys = ce.fsys
		}
		if fsys == nil {
			fsys = os.DirFS(s.opts.Root)
		}
		r = &reply{payload: map[string]string{"error": err.Error()}, fsys: fsys, refused: true, message: err.Error()}
	}
	data, encErr := encodeJSON(r.payload)
	if encErr != nil {
		return s.errorResult("internal error: the result doesn't encode as JSON: " + encErr.Error())
	}
	res, gerr := guardResponse(r.fsys, data, r.llm, r.sources)
	if gerr != nil {
		return s.errorResult("the sample guard couldn't check this response, so it is not returned: " + gerr.Error())
	}
	if !res.Passed {
		masked, mErr := encodeJSON(res)
		if mErr != nil {
			return s.errorResult("the sample guard blocked this response")
		}
		return s.withLabel(&mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{
				&mcp.TextContent{Text: blockedMessage(res, s.opts.AnonymizeKey != nil)},
				&mcp.TextContent{Text: string(masked)},
			},
		})
	}
	if r.refused {
		// A call failure carries no structured content.
		content := []mcp.Content{&mcp.TextContent{Text: r.message}}
		if err == nil {
			content = append(content, &mcp.TextContent{Text: string(data)})
		}
		return s.withLabel(&mcp.CallToolResult{IsError: true, Content: content})
	}
	return s.withLabel(&mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(data)}},
		StructuredContent: json.RawMessage(data),
	})
}

// errorResult is a call failure with a fixed message, which carries nothing
// from the library.
func (s *server) errorResult(msg string) *mcp.CallToolResult {
	return s.withLabel(&mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}})
}

// withLabel labels every result of an --anonymize server.
func (s *server) withLabel(r *mcp.CallToolResult) *mcp.CallToolResult {
	if s.opts.AnonymizeKey != nil {
		r.Content = append([]mcp.Content{&mcp.TextContent{Text: AnonymizedNotice}}, r.Content...)
		r.Meta = mcp.Meta{MetaAnonymized: true}
	}
	return r
}

func blockedMessage(res *guard.Result, anonymized bool) string {
	msg := fmt.Sprintf("The sample guard blocked this response: it holds %d finding(s) no acceptance covers and %d problem(s). The values are not returned; the guard result below lists each finding with a masked preview. ", len(res.Findings), len(res.Problems))
	if anonymized {
		return msg + "Samples that fail their checks now can't be anonymized and stay as they are, as do templates, schemas and manifests. A person can fix them, accept a safe value (gottp guard accept) or anonymize the library (gottp anonymize)."
	}
	return msg + "A person can accept a safe value (gottp guard accept), anonymize the library (gottp anonymize), or start the server with --anonymize."
}

// guardResponse runs the sample guard over data, the exact bytes of a
// response built from fsys: guard.CheckOutput over the document, less the
// findings in content the LLM supplied (llm, JSON Pointer prefixes), and
// guard.Scan over sources. It returns a result whose Passed says whether the
// response may leave.
func guardResponse(fsys fs.FS, data []byte, llm, sources []string) (*guard.Result, error) {
	if len(llm) == 1 && llm[0] == "" {
		// Nothing in it came from the library.
		return &guard.Result{Kind: guard.KindGuard, FormatVersion: guard.FormatVersion, Passed: true, Paths: []string{}, Findings: []guard.Finding{}, Problems: []parser.Problem{}}, nil
	}
	res, err := guard.CheckOutput(fsys, "response", data)
	if err != nil {
		if _, blocked := guard.IsBlocked(err); !blocked {
			return nil, err
		}
	}
	kept := res.Findings[:0:0]
	for _, f := range res.Findings {
		if !underAny(f.Pointer, llm) {
			kept = append(kept, f)
		}
	}
	res.Findings = kept
	if len(sources) > 0 {
		sres, err := guard.Scan(fsys, &guard.Options{Paths: sources})
		if err != nil {
			if _, blocked := guard.IsBlocked(err); !blocked {
				return nil, err
			}
		}
		res.Files += sres.Files
		res.Accepted += sres.Accepted
		res.Findings = append(res.Findings, sres.Findings...)
		res.Problems = append(res.Problems, sres.Problems...)
	}
	res.Passed = len(res.Findings) == 0 && len(res.Problems) == 0
	return res, nil
}

// underAny reports whether ptr is one of prefixes or inside one.
func underAny(ptr string, prefixes []string) bool {
	if ptr == "" {
		return false
	}
	for _, p := range prefixes {
		if ptr == p || strings.HasPrefix(ptr, p+"/") {
			return true
		}
	}
	return false
}

// encodeJSON is the JSON every result carries: indented, no HTML escaping,
// as the command line prints it.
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

// view is the library as one call sees it.
type view struct {
	// fsys is what responses are built from: the library read into memory,
	// or its anonymized copy.
	fsys fs.FS
	// raw is the library read into memory, as it is on disk.
	raw fstest.MapFS
	// id and digest are the library's id and digest (of the files on
	// disk).
	id, digest string
	// anonymized is true when fsys is an anonymized copy; left lists the
	// samples left as they are because the anonymizer can't prove them
	// (they fail their checks now): the guard blocks any response
	// carrying them.
	anonymized bool
	left       []string
}

// readView reads the library into memory and, with --anonymize, makes its
// anonymized copy.
func (s *server) readView() (*view, error) {
	raw, err := readTree(s.opts.Root)
	if err != nil {
		return nil, failf(nil, "can't read the library: %v", err)
	}
	v := &view{fsys: raw, raw: raw}
	if f, ok := raw[library.LibraryFile]; ok {
		if c, err := library.ParseConfig(f.Data); err == nil {
			v.id = c.ID
		}
	}
	if d, err := library.Digest(raw); err == nil {
		v.digest = d
	}
	if s.opts.AnonymizeKey == nil {
		return v, nil
	}
	return v, s.anonymizeView(v)
}

// anonymizeView replaces v.fsys with a self-checked anonymized copy. A
// sample the anonymizer refuses as its baseline (it fails its checks now,
// so nothing could prove its anonymized copy) is left out and stays raw;
// any other refusal fails the call.
func (s *server) anonymizeView(v *view) error {
	var todo []string
	for _, p := range sortedKeys(v.raw) {
		if path.Base(p) != parser.ManifestFile {
			continue
		}
		pr, err := parser.Load(v.raw, path.Dir(p))
		if err != nil {
			continue // the anonymizer's selection reports it
		}
		for _, sm := range pr.Samples {
			if !sm.Meta.Anonymized {
				todo = append(todo, sm.Path)
			}
		}
	}
	at := s.opts.Now().UTC().Format(time.RFC3339)
	var left []string
	for len(todo) > 0 {
		res, err := guard.Anonymize(v.raw, &guard.AnonymizeOptions{Key: s.opts.AnonymizeKey, Paths: todo, By: "gottp mcp --anonymize", At: at})
		if err != nil {
			return failf(v.raw, "--anonymize: can't anonymize the library: %v", err)
		}
		if !res.Refused {
			v.fsys = guard.OverlayFS(v.raw, res.Files)
			v.anonymized = true
			v.left = left
			return nil
		}
		drop := map[string]bool{}
		var other []string
		for _, f := range res.Failures {
			if f.Check == guard.CheckBaseline {
				drop[f.Path] = true
			} else {
				other = append(other, f.Check+": "+f.Message)
			}
		}
		if len(other) > 0 || len(drop) == 0 {
			return failf(v.raw, "--anonymize: the anonymized copy of the library failed its self-check, so nothing from the library is returned (run gottp anonymize --dry-run for the details): %s", strings.Join(other, "; "))
		}
		var next []string
		for _, p := range todo {
			if drop[p] {
				left = append(left, p)
			} else {
				next = append(next, p)
			}
		}
		todo = next
	}
	// Nothing to anonymize: every sample is already anonymized, or left.
	v.anonymized = true
	v.left = left
	return nil
}

// readTree reads the library folder into memory: every folder and file but
// dotfiles and dot folders (which no tool returns), keeping a non-regular
// file as an entry so the loader reports it.
func readTree(root string) (fstest.MapFS, error) {
	fsys := os.DirFS(root)
	out := fstest.MapFS{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		switch {
		case d.IsDir():
			out[p] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
		case !d.Type().IsRegular():
			out[p] = &fstest.MapFile{Mode: d.Type()}
		default:
			data, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			out[p] = &fstest.MapFile{Data: data, Mode: 0o644}
		}
		return nil
	})
	return out, err
}

func sortedKeys(m fstest.MapFS) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
