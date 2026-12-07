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
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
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
	// YANGDir is a module folder the person who started the server
	// supplied (gottp mcp --yang-dir) for the parsers bound to a standard
	// YANG model: every check reads it after the library's yang/ folder.
	// Nil for none. The server only reads it, never names its files in a
	// reply, and never writes a binding.
	YANGDir fs.FS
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
	// Lock takes the library's write lock (the command line's), which
	// save_parser holds from before it reads the library until its last
	// file is written; release releases it. When another writer holds
	// it, the error is a *LockHeldError. Nil takes none.
	Lock func(root string) (release func(), err error)
	// Now is the clock save_parser records provenance with; nil is
	// time.Now.
	Now func() time.Time
	// ParseTimeout is the longest one parse of one sample may run; 0 is
	// DefaultParseTimeout. A call whose parse runs past it fails.
	ParseTimeout time.Duration
}

// Limits on what one call may take: MaxInputBytes for each of text,
// template and schema, for each capture of a set of inputs and for their
// sum, and DefaultParseTimeout for each parse.
const (
	MaxInputBytes       = 1 << 20
	DefaultParseTimeout = 10 * time.Second
)

// WriteAnonymizeMessage is why a server won't start with both --allow-write
// and --anonymize: save_parser judges and writes the real library, while
// every response of an --anonymize server is built from its anonymized copy.
const WriteAnonymizeMessage = "--allow-write and --anonymize can't be used together: save_parser writes the real library, while an --anonymize server shows only an anonymized copy. Start the server with one of them"

// InternalErrorMessage is all a call that panicked returns.
const InternalErrorMessage = "internal error"

// ApprovalMessage starts the block of a response that would carry the
// samples, version evidence or approved outputs of a parser whose current
// template was generated (heuristic, model or hybrid) and no person has
// approved yet (or failure reports
// built from them).
const ApprovalMessage = "Not returned: a person must approve this parser first. Its current template was generated (by a model or by gottp's heuristic generator) and no person has approved it since, so samples, version evidence, approved outputs and failure reports built from them are not returned over MCP: the sample guard checks them through the template's own variable names, which the generator chose. --anonymize doesn't serve it either: the anonymizer finds values through the same variable names. A person can review it and approve it (gottp approve)."

// WithheldMessage is all check, parse and infer_schema return, before
// anything reads the samples, when called with a draft template (or parse
// with a sample name) on a parser whose samples MCP withholds: the sample
// guard blocks them, or its current template was generated and no person
// has approved it (library.ModelMadeUnapproved). Running the LLM's draft over them, or naming one, would
// tell what they hold by the reply or by how long it took. The reply ends
// with " (parser <path>)".
const WithheldMessage = "Not run: this parser's samples are not returned over MCP (the sample guard blocks them, or its current template was generated, by a model or the heuristic generator, and no person has approved it), so a draft template is not run against them and none of them is parsed by name: the reply, or how long it took, would tell what they hold. A person can review the parser and approve it (gottp approve) or accept safe values (gottp guard accept). A draft template with sample text you supply and no parser id can still be parsed."

// GuardBlockMessage starts the whole of a response the sample guard
// blocks; the paths of the files involved follow it, then GuardBlockAdvice
// (GuardBlockAdviceAnonymized on an --anonymize server). It carries no
// masked preview, count, pointer or problem message: those are for a
// person (gottp guard, the editor).
const (
	GuardBlockMessage          = "The sample guard blocked this response, so nothing from it is returned. The files involved:"
	GuardBlockAdvice           = "A person can review them (gottp guard), accept safe values (gottp guard accept), anonymize the library (gottp anonymize), or start the server with --anonymize."
	GuardBlockAdviceAnonymized = "Templates, schemas, manifests and notes are not anonymized. A person can review them (gottp guard), fix them, accept safe values (gottp guard accept) or anonymize the library (gottp anonymize)."
	// responseName is the name the guard gives the response itself.
	responseName = "response"
)

// Tool names. ToolNames lists those a server registers.
const (
	ToolListParsers = "list_parsers"
	ToolReadParser  = "read_parser"
	ToolParse       = "parse"
	ToolCheck       = "check"
	ToolInferSchema = "infer_schema"
	// ToolInferSchemaJSON infers a command's schema from native JSON
	// samples the LLM passes.
	ToolInferSchemaJSON = "infer_schema_json"
	ToolRunTests        = "run_tests"
	ToolReduce          = "reduce"
	ToolCoverage        = "coverage"
	ToolSaveParser      = "save_parser"
)

// ToolNames returns the tools a server registers, in registration order.
func ToolNames(allowWrite bool) []string {
	names := []string{ToolListParsers, ToolReadParser, ToolParse, ToolCheck, ToolInferSchema, ToolInferSchemaJSON, ToolRunTests, ToolCoverage, ToolReduce}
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
	// digestKey keys every library digest a reply carries (keyedDigest):
	// DigestKeySize random bytes, made when the server starts and never
	// returned or stored.
	digestKey []byte
	// anonMu guards anonCache: with --anonymize, the last anonymized copy,
	// by the real digest of the library it was made from, so a call on an
	// unchanged library doesn't make it again.
	anonMu    sync.Mutex
	anonCache *anonCopy
}

// anonCopy is an anonymized copy of the library (view.fsys and
// view.withheld) made from the library whose real digest is digest.
type anonCopy struct {
	digest   string
	fsys     fstest.MapFS
	withheld []string
	leftOut  []string
	final    []guard.FoundValue
}

// DigestKeySize is the size of the random key a server keys library
// digests with.
const DigestKeySize = 32

// KeyedDigestPrefix starts every library digest an MCP reply carries.
const KeyedDigestPrefix = "hmac-sha256:"

// keyedDigest is the library digest d as every reply carries it: the
// HMAC-SHA-256 of d under the server's digestKey, "hmac-sha256:<hex>". The
// real digest is a plain SHA-256 of every file of the library, raw samples
// included, so with the files a reply shows (an anonymized copy's, say) a
// client could rebuild the library and test guesses of what the samples
// hold against it. The keyed digest still changes whenever the library
// does, but nothing outside the server can compute it. "" stays "".
func (s *server) keyedDigest(d string) string {
	if d == "" {
		return ""
	}
	m := hmac.New(sha256.New, s.digestKey)
	m.Write([]byte(d))
	return KeyedDigestPrefix + hex.EncodeToString(m.Sum(nil))
}

// New returns a server for the library at opts.Root. It reads the library
// once to fail early on a missing or broken library.yaml; every tool call
// reads it again, so it sees changes made since.
func New(opts Options) (*mcp.Server, error) {
	s, err := newServer(opts)
	if err != nil {
		return nil, err
	}
	s.register()
	return s.mcp, nil
}

// newServer is New without the tools.
func newServer(opts Options) (*server, error) {
	if opts.AllowWrite && opts.Write == nil {
		return nil, errors.New("mcpserver: AllowWrite needs a Write function")
	}
	if opts.AllowWrite && opts.AnonymizeKey != nil {
		return nil, errors.New(WriteAnonymizeMessage)
	}
	if opts.AnonymizeKey != nil && len(opts.AnonymizeKey) != guard.KeySize {
		return nil, fmt.Errorf("mcpserver: the anonymizer key must be %d bytes", guard.KeySize)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.ParseTimeout <= 0 {
		opts.ParseTimeout = DefaultParseTimeout
	}
	data, err := os.ReadFile(path.Join(opts.Root, library.LibraryFile))
	if err != nil {
		return nil, fmt.Errorf("%s: no %s there: %w", opts.Root, library.LibraryFile, err)
	}
	if _, err := library.ParseConfig(data); err != nil {
		return nil, fmt.Errorf("%s: %w", path.Join(opts.Root, library.LibraryFile), err)
	}
	key := make([]byte, DigestKeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("mcpserver: can't make the digest key: %w", err)
	}
	s := &server{opts: opts, digestKey: key}
	instr := "Tools over one gottp parser library. Parsers are named by library-relative ids, <platform>/<software_version>/<command_stem>, as list_parsers shows them. A multi-input parser (one with a name and inputs in place of a command) reads a set of captures from one device, one per input: give it inputs, {input name: capture text}, where a single-command parser takes text; its samples are sets, <parser>/samples/<set>. A failing parser is a successful result whose JSON holds the failure report; isError means the call itself failed or the sample guard blocked the response. Approving output, stamping, accepting guard findings, anonymizing and exporting are a person's steps and are not offered here. Text, template and schema inputs are limited to 1 MiB each, as is each capture of a set of inputs and their sum, and each parse to " + opts.ParseTimeout.String() + "."
	if opts.AnonymizeKey != nil {
		instr += " " + AnonymizedNotice
	}
	s.mcp = mcp.NewServer(&mcp.Implementation{Name: "gottp", Version: versionOr(opts.Version)}, &mcp.ServerOptions{Instructions: instr})
	return s, nil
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
	// fsys is the library view the payload was built from, a draft's
	// files over it included: its guard.yaml files hold the acceptances
	// the pattern layer and the failure reports' field layer use.
	fsys fs.FS
	// stored is the library view without the call's draft files, which
	// sources are scanned in: through the stored parser, whose variable
	// names a draft can't change. nil is fsys.
	stored fs.FS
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
	// needsApproval names a parser whose samples (or what is built from
	// them) the payload would carry while its current template is
	// model-made and unapproved: respond returns ApprovalMessage instead.
	needsApproval string
	// blockNote, when set, ends the message of a guard block.
	blockNote string
}

// callError is a call failure whose message is guarded against fsys.
type callError struct {
	fsys fs.FS
	err  error
}

func (e *callError) Error() string { return e.err.Error() }

// fixedError is a call failure with a fixed message, built from nothing in
// the library but the parser path the call gave: respond returns it as it
// is, without running the guard.
type fixedError struct{ msg string }

func (e *fixedError) Error() string { return e.msg }

// failf returns a call failure.
func failf(fsys fs.FS, format string, args ...any) error {
	return &callError{fsys: fsys, err: fmt.Errorf(format, args...)}
}

// respond is the one way a result leaves the server. It encodes the reply's
// payload, runs the sample guard over those exact bytes (and over the
// library files the payload carries), and returns them, or, when the guard
// blocks, an isError result with a fixed message and the paths of the files
// involved only (blockedMessage). A call
// failure's message goes through the guard too.
func (s *server) respond(r *reply, err error, lim *parser.Limits) *mcp.CallToolResult {
	if lim.Exceeded() {
		return s.errorResult(s.limitMessage())
	}
	if err == nil && r.needsApproval != "" {
		return s.errorResult(ApprovalMessage + " (parser " + r.needsApproval + ")")
	}
	var fe *fixedError
	if errors.As(err, &fe) {
		return s.errorResult(fe.msg)
	}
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
	data, res, fail := s.guardReply(r, lim)
	if fail != nil {
		return fail
	}
	if !res.Passed {
		return s.errorResult(strings.TrimSpace(blockedMessage(res, s.opts.AnonymizeKey != nil) + " " + r.blockNote))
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

// guardReply encodes r's payload and runs the sample guard over it. A
// non-nil result is the call failure to return instead.
func (s *server) guardReply(r *reply, lim *parser.Limits) ([]byte, *guard.Result, *mcp.CallToolResult) {
	data, encErr := encodeJSON(r.payload)
	if encErr != nil {
		return nil, nil, s.errorResult("internal error: the result doesn't encode as JSON: " + encErr.Error())
	}
	stored := r.stored
	if stored == nil {
		stored = r.fsys
	}
	res, gerr := guardResponse(r.fsys, stored, data, r.llm, r.sources, lim)
	if lim.Exceeded() {
		return nil, nil, s.errorResult(s.limitMessage())
	}
	if gerr != nil {
		// The engine's error isn't quoted: it can quote the library.
		return nil, nil, s.errorResult("the sample guard couldn't check this response, so it is not returned")
	}
	return data, res, nil
}

// wouldBlock reports whether respond would block r: the guard, the
// approval rule or a limit.
func (s *server) wouldBlock(r *reply, lim *parser.Limits) bool {
	if r.needsApproval != "" {
		return true
	}
	_, res, fail := s.guardReply(r, lim)
	return fail != nil || !res.Passed
}

func (s *server) limitMessage() string {
	return fmt.Sprintf("the call ran past its time limit (each parse may run %s) or was cancelled, so nothing is returned", s.opts.ParseTimeout)
}

// limits returns the limits of one call.
func (s *server) limits(ctx context.Context) *parser.Limits {
	return &parser.Limits{Context: ctx, ParseTimeout: s.opts.ParseTimeout}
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

// blockedMessage is the whole of a guard block: GuardBlockMessage, the
// paths of the files involved (the findings' and problems', sorted, each
// once; "response" is the response itself), and the advice.
func blockedMessage(res *guard.Result, anonymized bool) string {
	seen := map[string]bool{}
	var paths []string
	add := func(p string) {
		if p == responseName {
			p = "the response itself"
		}
		if p != "" && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	for _, f := range res.Findings {
		add(f.File)
	}
	for _, p := range res.Problems {
		add(p.Path)
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		paths = []string{"the response itself"}
	}
	advice := GuardBlockAdvice
	if anonymized {
		advice = GuardBlockAdviceAnonymized
	}
	return GuardBlockMessage + " " + strings.Join(paths, ", ") + ". " + advice
}

// guardResponse runs the sample guard over data, the exact bytes of a
// response built from fsys: guard.CheckOutput over the document, less the
// findings in content the LLM supplied (llm, JSON Pointer prefixes), and
// guard.Scan over sources in stored, the library without the call's draft
// files. It returns a result whose Passed says whether the response may
// leave.
func guardResponse(fsys, stored fs.FS, data []byte, llm, sources []string, lim *parser.Limits) (*guard.Result, error) {
	if len(llm) == 1 && llm[0] == "" {
		// Nothing in it came from the library.
		return &guard.Result{Kind: guard.KindGuard, FormatVersion: guard.FormatVersion, Passed: true, Paths: []string{}, Findings: []guard.Finding{}, Problems: []parser.Problem{}}, nil
	}
	res, err := guard.CheckOutputWithOptions(fsys, responseName, data, &guard.Options{Limits: lim})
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
		sres, err := guard.Scan(stored, &guard.Options{Paths: sources, Limits: lim})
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
	// id and digest are the library's id and its digest (of the files on
	// disk) keyed by the server (keyedDigest): no reply carries the real
	// digest.
	id, digest string
	// anonymized is true when fsys is an anonymized copy; withheld lists
	// the samples left out of it because the anonymizer can't prove them
	// (they fail their checks now): they are never served.
	anonymized bool
	withheld   []string
	// leftOut lists the parser folders left out of the anonymized copy
	// (they don't load, or failed servedFilesCheck): every call naming one gets
	// LeftOutMessage. final are the values the final check looks for
	// (guard.FinalValues), which no load or problem message served may
	// hold (scrub).
	leftOut []string
	final   []guard.FoundValue
	// finalHits are the final check's hits (servedFilesCheck), for
	// FinalCheck; a cached copy doesn't keep them.
	finalHits []guard.FinalHit
	// lim bounds the call's parses.
	lim *parser.Limits
	// lib is the library as loaded from disk; its RealPath maps a path of
	// raw to the library's own file.
	lib *library.Library
	// disk is the library as read from disk, in its own layout; libFS is
	// fsys in that layout (real), made on first use.
	disk  fstest.MapFS
	libFS fs.FS
	// modules are the module folders the parsers bound to a standard
	// YANG model read: the library's yang/ folder, then Options.YANGDir.
	modules []fs.FS
}

// real returns what the view serves (fsys) in the library's own layout,
// for the library's runner and coverage: disk itself, or the anonymized
// copy mapped back (library.RealCopy).
func (v *view) real() (fs.FS, error) {
	if !v.anonymized {
		return v.disk, nil
	}
	if v.libFS == nil {
		out, err := library.RealCopy(v.disk, v.raw, v.fsys)
		if err != nil {
			// The error may quote the library's files: it isn't served.
			return nil, failf(nil, "--anonymize: can't put the anonymized copy together")
		}
		v.libFS = out
	}
	return v.libFS, nil
}

// load loads a parser of the view, with the call's limits.
func (v *view) load(fsys fs.FS, dir string) (*parser.Parser, error) {
	p, err := parser.Load(fsys, dir)
	if p != nil {
		p.Limits = v.lim
		p.StandardModules = v.modules
	}
	return p, err
}

// readView reads the library into memory and, with --anonymize, makes its
// anonymized copy.
func (s *server) readView(lim *parser.Limits) (*view, error) {
	raw, err := readTree(s.opts.Root)
	if err != nil {
		return nil, failf(nil, "can't read the library: %v", err)
	}
	return s.viewOf(raw, lim)
}

// viewOf is the view of disk, a read of the library: its parsers put
// together in memory (library.Library.GuardView: each software version's
// parser as a parser folder "<platform>/<software_version>/<command_stem>",
// with every library file it holds no copy of), or with --anonymize that
// view's anonymized copy. The digest is of disk.
func (s *server) viewOf(disk fstest.MapFS, lim *parser.Limits) (*view, error) {
	raw := disk
	lib, _ := library.Load(disk)
	if gv, ok := lib.GuardView().(fstest.MapFS); ok {
		raw = gv
	}
	v := &view{fsys: raw, raw: raw, lim: lim, lib: lib, disk: disk, modules: []fs.FS{lib.Modules()}}
	if s.opts.YANGDir != nil {
		v.modules = append(v.modules, s.opts.YANGDir)
	}
	if f, ok := raw[library.LibraryFile]; ok {
		if c, err := library.ParseConfig(f.Data); err == nil {
			v.id = c.ID
		}
	}
	d, derr := library.Digest(disk)
	if derr == nil {
		v.digest = s.keyedDigest(d)
	}
	if s.opts.AnonymizeKey == nil {
		return v, nil
	}
	// The anonymized copy depends only on the library (and the server's
	// key): an unchanged library reuses the last copy.
	s.anonMu.Lock()
	defer s.anonMu.Unlock()
	if c := s.anonCache; derr == nil && c != nil && c.digest == d {
		v.fsys, v.anonymized, v.withheld, v.leftOut, v.final = c.fsys, true, c.withheld, c.leftOut, c.final
		return v, nil
	}
	if err := s.anonymizeView(v); err != nil {
		return v, err
	}
	if derr == nil {
		s.anonCache = &anonCopy{digest: d, fsys: v.fsys.(fstest.MapFS), withheld: v.withheld, leftOut: v.leftOut, final: v.final}
	}
	return v, nil
}

// SelfCheckMessage starts the whole of a call failure of an --anonymize
// server whose anonymized copy failed its self-check other than by a sample
// it can withhold; the paths of the files involved follow it (sorted, each
// once). It carries no preview, rule name or count: those are for a person
// (gottp anonymize --dry-run).
const SelfCheckMessage = "--anonymize: the anonymized copy of the library failed its self-check, so nothing from the library is returned. A person can see why with gottp anonymize --dry-run. The files involved:"

// LeftOutMessage starts the whole of a call failure of an --anonymize
// server for a parser left out of the anonymized copy: it doesn't load,
// or a file or file name of it would carry a value of a final-check kind
// (servedFilesCheck); the parser folder follows it. The rest of the
// library is still served. Like SelfCheckMessage, it carries no file path,
// preview, kind or count.
const LeftOutMessage = "--anonymize: this parser doesn't load, or failed the final check before serving (a file of it, or a file name, would carry a host name, domain, email, secret, serial, AS number or a device name from a command-line prompt), so it is left out of the anonymized copy and nothing from it is returned; the rest of the library is still served. A person can see why with gottp check and gottp anonymize --dry-run. The parser:"

// CoverageWithheldMessage is the message of the problem coverage adds, on
// an --anonymize server, for each withheld sample its selection holds.
const CoverageWithheldMessage = "--anonymize: this sample is withheld from the anonymized copy (the anonymizer can't prove it), so the coverage leaves it out. A person can see its coverage with gottp coverage."

// WithheldSampleMessage is the message of the problem run_tests adds, on
// an --anonymize server, for each withheld sample its selection holds
// (the problem's path is the sample's, as the withheld list prints it):
// the run didn't test that sample, so it doesn't pass. It carries no
// value, preview, kind or count.
const WithheldSampleMessage = "--anonymize: this sample is withheld from the anonymized copy (the anonymizer can't prove it: it fails its checks now, or a value of it can't be replaced), so it wasn't tested and the run doesn't pass. A person can see why with gottp test and gottp anonymize --dry-run."

// ProblemWithheldMessage replaces a load or problem message of an
// --anonymize server that would carry a value of a final-check kind when
// it is about no parser folder that can be named (a library-level file
// such as a platform.yaml): the message alone is withheld, and the rest of
// the reply is served. Like SelfCheckMessage, it carries no file path,
// preview, kind or count. It is served inside a reply, so it avoids words
// the guard's secret patterns take ("secret or ...").
const ProblemWithheldMessage = "--anonymize: this problem's message would carry a value the final check looks for, and it is about no parser that can be named, so the message is withheld; the rest of the reply is served. A person can see it with gottp check."

// FinalCheck runs, over the library at root, the final check an
// --anonymize server with key runs before it serves anything
// (servedFilesCheck), on the same files: the anonymized copy it would
// serve, with the samples it would withhold taken out. gottp anonymize
// --dry-run shows its hits, so a person can see why a parser is left out.
// An error is the fixed call failure the server would return for every
// call (SelfCheckMessage, say), or FinalCheckFailedMessage; neither
// carries a value.
func FinalCheck(root string, key []byte) ([]guard.FinalHit, error) {
	s, err := newServer(Options{Root: root, AnonymizeKey: key})
	if err != nil {
		return nil, errors.New(FinalCheckFailedMessage)
	}
	v, err := s.readView(nil)
	var fe *fixedError
	if errors.As(err, &fe) {
		return nil, fe
	}
	if err != nil {
		return nil, errors.New(FinalCheckFailedMessage)
	}
	return v.finalHits, nil
}

// FinalCheckFailedMessage is FinalCheck's error when it can't make the
// anonymized copy for a reason other than a fixed call failure: its own
// error could quote the library.
const FinalCheckFailedMessage = "gottp mcp --anonymize couldn't make its anonymized copy of the library, so the final check didn't run; gottp check and gottp guard show why"

// anonymizeView replaces v.fsys with a self-checked anonymized copy. A
// sample the anonymizer refuses as its baseline (it fails its checks now,
// so nothing could prove its anonymized copy), or because a real value
// would be left behind in it, its version evidence or its approved output
// (a leftover), is withheld: its text, version evidence, approved output
// and manifest entry are left out of the copy, so no response can carry
// it, and no acceptance can let it through. A withheld sample still
// supplies its values (guard.AnonymizeOptions.ValuesFrom), so they are
// replaced in every file served. A value the anonymizer can't fake (its
// fake would be itself, or another value's) withholds the samples of the
// file it was first found in, and they no longer supply their values
// (withholdFor). Any other refusal, or one of those it can't attribute to
// a sample, fails the call with SelfCheckMessage.
//
// Then no served sample's text, version evidence or approved output may
// hold a copy (guard.HoldsAnyCopy) of a value the guard finds in the raw
// samples of the served parsers; a sample with one is withheld too. Last,
// the final check (servedFilesCheck): a parser any of whose files or paths
// served holds a copy of a host name, domain, email, secret, serial or
// host-shaped value is left out of the copy.
func (s *server) anonymizeView(v *view) error {
	var todo []string
	// dirs are the parser folders of the library; a path a self-check
	// failure names is shown as its parser folder when it holds a value.
	var dirs []string
	// files maps each file of a sample to anonymize (its text, version
	// evidence and approved output) to the samples it belongs to; served
	// does so for every sample of a parser that may be served.
	files := map[string][]string{}
	served := map[string][]string{}
	// checked are the folders whose files or messages may be served: every
	// parser but a model-made, unapproved one, which is never served. One
	// that doesn't load is in it: its load error quotes its manifest.
	var checked, broken []string
	// unapprovedFiles are the sample texts and version evidence of the
	// parsers that are never served. The device names in their prompts
	// (guard.PromptValues, which runs no template) are values: a copy of
	// one in a served file is replaced, or checked.
	var unapprovedFiles []string
	for _, p := range sortedKeys(v.raw) {
		if path.Base(p) != parser.ManifestFile {
			continue
		}
		dirs = append(dirs, path.Dir(p))
		pr, err := parser.Load(v.raw, path.Dir(p))
		if err != nil {
			checked = append(checked, path.Dir(p))
			broken = append(broken, path.Dir(p))
			continue
		}
		if library.ModelMadeUnapproved(pr.Manifest) {
			// Never served (needsApproval), so never anonymized: the
			// anonymizer runs the template, and its time or a limit's
			// error would tell what the samples hold. Their prompts are
			// read as text only.
			for _, sm := range pr.Samples {
				for _, f := range append(sm.Files(), sm.VersionEvidencePath) {
					if f != "" {
						unapprovedFiles = append(unapprovedFiles, f)
					}
				}
			}
			continue
		}
		checked = append(checked, pr.Dir)
		// A multi-input parser's sample is a set: each of its captures
		// belongs to the set (sm.Path, its folder), so a capture that
		// can't be served withholds the whole set.
		for _, sm := range pr.Samples {
			for _, f := range append(sm.Files(), sm.VersionEvidencePath, sm.ExpectedPath) {
				if f != "" {
					served[f] = append(served[f], sm.Path)
				}
			}
			if !sm.Meta.Anonymized {
				todo = append(todo, sm.Path)
				for _, f := range append(sm.Files(), sm.VersionEvidencePath, sm.ExpectedPath) {
					if f != "" {
						files[f] = append(files[f], sm.Path)
					}
				}
			}
		}
	}
	// The values the guard finds in the raw files of the parsers served;
	// a self-check failure never names a path holding one.
	values, err := s.rawValues(v, served, dirs)
	if err != nil {
		return err
	}
	unapproved, err := guard.PromptValues(v.raw, unapprovedFiles)
	if err != nil {
		return failf(v.raw, "--anonymize: can't read the library: %v", err)
	}
	values = addValues(values, unapproved)
	at := s.opts.Now().UTC().Format(time.RFC3339)
	// left are the withheld samples; muted are those of them that no
	// longer supply their values (ValuesFrom): a value of theirs the
	// anonymizer can't fake (its fake is itself, or another value's).
	var left []string
	muted := map[string]bool{}
	var anon []parser.File
	for len(todo) > 0 {
		var from []string
		for _, p := range left {
			if !muted[p] {
				from = append(from, p)
			}
		}
		res, err := guard.Anonymize(v.raw, &guard.AnonymizeOptions{Key: s.opts.AnonymizeKey, Paths: todo, ValuesFrom: from, Values: unapproved, By: "gottp mcp --anonymize", At: at, Limits: v.lim})
		if v.lim.Exceeded() {
			return failf(nil, "%s", s.limitMessage())
		}
		if err != nil {
			return failf(v.raw, "--anonymize: can't anonymize the library: %v", err)
		}
		if !res.Refused {
			anon = res.Files
			break
		}
		drop, mute, other := withholdFor(res.Failures, files, left, muted)
		if len(other) > 0 {
			return selfCheckFailed(other, dirs, values)
		}
		for p := range mute {
			muted[p] = true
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
	// (With nothing left to anonymize, every sample is already anonymized
	// or withheld.)
	for {
		if err := v.withhold(anon, left); err != nil {
			return err
		}
		hits := heldCopies(v, values, served, left)
		if len(hits) == 0 {
			break
		}
		left = append(left, hits...)
	}
	return servedFilesCheck(v, values, checked, broken, dirs)
}

// withholdFor sorts the failures of a refused anonymization (guard.
// Anonymize) given the samples already withheld (left) and those of them
// that no longer supply their values (muted). drop are the samples to
// withhold now: a sample refused as its baseline, and the samples of a
// file with a leftover. mute are samples whose values the anonymizer must
// no longer take (withheld too, when they aren't yet): the samples of the
// file a value it can't fake was first found in (CheckUnchanged: its fake
// would be itself; CheckCollision: another value's). A value of a muted
// sample is no longer replaced elsewhere, so a copy of it in a served
// sample withholds that sample too (heldCopies).
//
// other are the paths of failures it can't attribute to a sample, or
// whose samples are all withheld and muted already: the anonymized copy
// fails (SelfCheckMessage). So does a refusal that changes nothing (other
// is then every failure's path), which keeps the caller's loop from
// running forever: each round that goes on withholds or mutes a sample
// more, and there are finitely many.
func withholdFor(failures []guard.AnonymizeFailure, files map[string][]string, left []string, muted map[string]bool) (drop, mute, other map[string]bool) {
	gone := map[string]bool{}
	for _, p := range left {
		gone[p] = true
	}
	drop, mute, other = map[string]bool{}, map[string]bool{}, map[string]bool{}
	progress := false
	for _, f := range failures {
		switch {
		case f.Check == guard.CheckBaseline:
			drop[f.Path] = true
			progress = progress || !gone[f.Path]
		case (f.Check == guard.CheckLeftover || f.Check == guard.CheckSharedEvidence) && len(files[f.Path]) > 0:
			// A shared-evidence refusal (a sample sharing evidence with a
			// withheld one) withholds every sample sharing it.
			for _, sp := range files[f.Path] {
				drop[sp] = true
				progress = progress || !gone[sp]
			}
		case (f.Check == guard.CheckUnchanged || f.Check == guard.CheckCollision) && len(files[f.Path]) > 0:
			fresh := false
			for _, sp := range files[f.Path] {
				if !muted[sp] {
					fresh = true
					mute[sp] = true
					if !gone[sp] {
						drop[sp] = true
					}
				}
			}
			if !fresh {
				other[f.Path] = true
			}
			progress = progress || fresh
		default:
			other[f.Path] = true
		}
	}
	if !progress && len(other) == 0 {
		for _, f := range failures {
			other[f.Path] = true
		}
	}
	return drop, mute, other
}

// servedFilesCheck is the last check before anything is served
// (guard.FinalCheck): no file of a checked parser in the anonymized copy
// (its template, schema, raw manifest bytes, guard.yaml, notes, samples,
// version evidence and approved outputs), no path of one (sample,
// evidence and approved-output file names; the manifest's sample keys are
// in its bytes), and no withheld sample's path (the withheld list prints
// it) may hold a copy of a value of a final-check kind
// (guard.FinalValues). A value a guard.yaml accepts for the file, and an
// interface name, are exempt. A parser with a hit is left out of the copy
// (leaveOut): calls naming it get LeftOutMessage, and the rest of the
// library is served. A hit that can't be told by its parser folder alone
// (the folder's own name holds the value, or the file is in none) fails
// the call with SelfCheckMessage.
//
// A parser that doesn't load (broken) is left out too: its load error
// quotes its manifest, which isn't anonymized, and the guard can't find
// the values of a parser it can't load (a serial its samples are named
// after, say), so no check could vouch for the message.
func servedFilesCheck(v *view, values []guard.FoundValue, checked, broken, dirs []string) error {
	v.final = guard.FinalValues(values)
	out := map[string]bool{}
	for _, dir := range broken {
		if guard.HoldsAnyCopy(dir, v.final) {
			return selfCheckFailed(map[string]bool{dir: true}, dirs, values)
		}
		out[dir] = true
	}
	if len(v.final) == 0 {
		v.leaveOut(sortedKeysOf(out))
		return nil
	}
	fsys := v.fsys.(fstest.MapFS)
	var files []string
	for _, p := range sortedKeys(fsys) {
		if fsys[p].Mode.IsRegular() && parserDirOf(p, checked) != "" {
			files = append(files, p)
		}
	}
	hits, err := guard.FinalCheck(fsys, values, files, v.withheld)
	if err != nil {
		return selfCheckFailed(map[string]bool{}, dirs, values)
	}
	v.finalHits = hits
	for _, h := range hits {
		dir := parserDirOf(h.File, dirs)
		if dir == "" || guard.HoldsAnyCopy(dir, v.final) {
			return selfCheckFailed(map[string]bool{h.File: true}, dirs, values)
		}
		out[dir] = true
	}
	v.leaveOut(sortedKeysOf(out))
	return nil
}

// leaveOut takes the parsers at dirs out of the anonymized copy: every file
// under them, and their withheld samples.
func (v *view) leaveOut(dirs []string) {
	if len(dirs) == 0 {
		return
	}
	in := map[string]bool{}
	for _, d := range dirs {
		in[d] = true
	}
	out := fstest.MapFS{}
	for p, f := range v.fsys.(fstest.MapFS) {
		if !in[p] && parserDirOf(p, dirs) == "" {
			out[p] = f
		}
	}
	var withheld []string
	for _, w := range v.withheld {
		if parserDirOf(w, dirs) == "" {
			withheld = append(withheld, w)
		}
	}
	v.fsys, v.withheld, v.leftOut = out, withheld, dirs
}

// isLeftOut reports whether the parser at dir was left out of the
// anonymized copy.
func (v *view) isLeftOut(dir string) bool {
	return slices.Contains(v.leftOut, dir)
}

// leftOutError is the call failure LeftOutMessage for the parser at dir.
func leftOutError(dir string) error {
	return &fixedError{msg: LeftOutMessage + " " + dir + "."}
}

// scrub returns p and msg, a load or problem message about the file or
// folder at p, as they may be served: when it holds a copy of a final-check value
// (v.final), LeftOutMessage naming p's parser folder, or
// ProblemWithheldMessage (and no path) when that can't be named either. p
// itself is scrubbed the same way.
func (v *view) scrub(p, msg string) (string, string) {
	if len(v.final) == 0 || (!guard.HoldsAnyCopy(msg, v.final) && !guard.HoldsAnyCopy(p, v.final)) {
		return p, msg
	}
	var dirs []string
	for f := range v.raw {
		if path.Base(f) == parser.ManifestFile {
			dirs = append(dirs, path.Dir(f))
		}
	}
	dir := parserDirOf(p, dirs)
	if dir == "" && slices.Contains(dirs, p) {
		dir = p
	}
	if dir == "" || guard.HoldsAnyCopy(dir, v.final) {
		return "", ProblemWithheldMessage
	}
	return dir, LeftOutMessage + " " + dir + "."
}

// parserDirOf is the parser folder of dirs holding the file p ("" when
// none does).
func parserDirOf(p string, dirs []string) string {
	best := ""
	for _, d := range dirs {
		if strings.HasPrefix(p, d+"/") && len(d) > len(best) {
			best = d
		}
	}
	return best
}

// rawValues returns the values the guard finds, and no acceptance covers,
// in the raw samples, version evidence and approved outputs of the parsers
// that may be served (the files of served).
func (s *server) rawValues(v *view, served map[string][]string, dirs []string) ([]guard.FoundValue, error) {
	if len(served) == 0 {
		return nil, nil
	}
	res, values, err := guard.ScanValues(v.raw, &guard.Options{Paths: sortedKeysOf(served), Limits: v.lim})
	if v.lim.Exceeded() {
		return nil, failf(nil, "%s", s.limitMessage())
	}
	if err != nil {
		return nil, failf(v.raw, "--anonymize: can't scan the library: %v", err)
	}
	if len(res.Problems) > 0 {
		// With no values known yet, each problem is named by its parser
		// folder, never its path.
		paths := map[string]bool{}
		for _, p := range res.Problems {
			paths[parserDirOf(p.Path, dirs)] = true
		}
		return nil, selfCheckFailed(paths, dirs, nil)
	}
	return values, nil
}

// addValues returns values with each of more whose value isn't among
// them yet, sorted by value. (A value of more a guard.yaml accepts for
// the file it was found in is never in it: guard.PromptValues leaves it
// out.)
func addValues(values []guard.FoundValue, more []guard.PlacedValue) []guard.FoundValue {
	have := map[string]bool{}
	for _, v := range values {
		have[v.Value] = true
	}
	for _, v := range more {
		if !have[v.Value] {
			have[v.Value] = true
			values = append(values, guard.FoundValue{Kind: v.Kind, Value: v.Value})
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].Value < values[j].Value })
	return values
}

// heldCopies returns the samples, not yet in left, whose text, version
// evidence or approved output in the anonymized copy holds a copy of one
// of values (for an approved output: in its bytes or in a decoded string
// or key), sorted: they are withheld.
func heldCopies(v *view, values []guard.FoundValue, served map[string][]string, left []string) []string {
	if len(values) == 0 {
		return nil
	}
	gone := map[string]bool{}
	for _, p := range left {
		gone[p] = true
	}
	hit := map[string]bool{}
	for _, file := range sortedKeysOf(served) {
		f, ok := v.fsys.(fstest.MapFS)[file]
		if !ok {
			continue // withheld
		}
		holds := guard.HoldsAnyCopy(string(f.Data), values)
		if !holds && path.Ext(file) == ".json" {
			holds = guard.HoldsAnyCopy(jsonStrings(f.Data), values)
		}
		if !holds {
			continue
		}
		for _, sp := range served[file] {
			if !gone[sp] {
				hit[sp] = true
			}
		}
	}
	return sortedKeysOf(hit)
}

// jsonStrings is every string and key of a JSON document, decoded, one per
// line ("" when it isn't JSON).
func jsonStrings(data []byte) string {
	var doc any
	if json.Unmarshal(data, &doc) != nil {
		return ""
	}
	var b strings.Builder
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case map[string]any:
			for k, e := range x {
				b.WriteString(k)
				b.WriteByte('\n')
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case string:
			b.WriteString(x)
			b.WriteByte('\n')
		}
	}
	walk(doc)
	return b.String()
}

// selfCheckFailed is the call failure SelfCheckMessage, naming the parser
// folder of dirs of each path involved, never a file path: a path in no
// parser folder, or whose folder holds a copy of a final-check value
// (guard.FinalValues: "core-rtr1-os/…"), is named "the library".
func selfCheckFailed(paths map[string]bool, dirs []string, values []guard.FoundValue) error {
	final := guard.FinalValues(values)
	var ps []string
	for p := range paths {
		d := parserDirOf(p, dirs)
		if d == "" && slices.Contains(dirs, p) {
			d = p
		}
		if d == "" || guard.HoldsAnyCopy(d, final) {
			d = "the library"
		}
		ps = append(ps, d)
	}
	sort.Strings(ps)
	ps = slices.Compact(ps)
	if len(ps) == 0 {
		ps = []string{"the library"}
	}
	return &fixedError{msg: SelfCheckMessage + " " + strings.Join(ps, ", ") + "."}
}

// withhold makes v.fsys the raw library with the anonymized files over it
// and the samples in left taken out: each one's text, version evidence
// (unless another sample uses it) and approved output, and its manifest
// entry.
func (v *view) withhold(files []parser.File, left []string) error {
	out := fstest.MapFS{}
	for p, f := range v.raw {
		out[p] = f
	}
	for _, f := range files {
		out[f.Path] = &fstest.MapFile{Data: f.Data, Mode: 0o644}
	}
	byParser := map[string][]string{}
	for _, p := range left {
		dir := path.Dir(path.Dir(p))
		byParser[dir] = append(byParser[dir], p)
	}
	for _, dir := range sortedKeysOf(byParser) {
		p, err := parser.Load(out, dir)
		if err != nil {
			return failf(nil, "--anonymize: parser %s doesn't load: %v", dir, err)
		}
		drop := map[string]bool{}
		for _, sp := range byParser[dir] {
			drop[sp] = true
		}
		var names []string
		evidenceUsed := map[string]bool{}
		for _, sm := range p.Samples {
			if !drop[sm.Path] {
				evidenceUsed[sm.VersionEvidencePath] = true
			}
		}
		for _, sm := range p.Samples {
			if !drop[sm.Path] {
				continue
			}
			names = append(names, sm.Name)
			for _, f := range sm.Files() {
				delete(out, f)
			}
			if sm.Inputs != nil {
				// A set's folder goes with its captures: the loader
				// refuses a sample folder with no manifest entry.
				delete(out, sm.Path)
			}
			if sm.ExpectedPath != "" {
				delete(out, sm.ExpectedPath)
			}
			if sm.VersionEvidencePath != "" && !evidenceUsed[sm.VersionEvidencePath] {
				delete(out, sm.VersionEvidencePath)
			}
		}
		mpath := path.Join(dir, parser.ManifestFile)
		data, err := dropSampleEntries(out[mpath].Data, names)
		if err != nil {
			return failf(nil, "--anonymize: parser %s: %v", dir, err)
		}
		out[mpath] = &fstest.MapFile{Data: data, Mode: 0o644}
	}
	sort.Strings(left)
	v.fsys, v.anonymized, v.withheld = out, true, left
	return nil
}

func sortedKeysOf[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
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
