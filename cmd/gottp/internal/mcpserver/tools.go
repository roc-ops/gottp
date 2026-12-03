package mcpserver

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// KindParsers, KindParser, KindInferSchema and KindSave are the kinds of the
// results the MCP server makes itself; check, parse and test results are the
// engine's own.
const (
	KindParsers     = "parsers"
	KindParser      = "parser"
	KindInferSchema = "infer-schema"
	KindSave        = "save"
)

// addTool registers a tool. It is the only place the server registers one,
// and a handler can only return a *reply, so every result goes through
// respond and the sample guard. A tool named after a person step is refused.
func addTool[In any](s *server, name, desc string, h func(ctx context.Context, in In) (*reply, error)) {
	if library.IsPersonStep(strings.ReplaceAll(name, "_", " ")) {
		panic("mcpserver: " + name + " is a person step and never offered over MCP")
	}
	mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		r, err := h(ctx, in)
		return s.respond(r, err), nil, nil
	})
}

func (s *server) register() {
	addTool(s, ToolListParsers, "List the library's parsers as a platform → software version → command tree, each with its test status (pass, fail or unapproved), plus the library id and digest.", s.listParsers)
	addTool(s, ToolReadParser, "Read one parser: its manifest, template, schema, and each sample with its text, version evidence and approved output.", s.readParser)
	addTool(s, ToolParse, "Run gate 1 and gate 2 on one sample and return the output (never compares). The template is the stored one, or a draft you pass; the sample is one of the parser's samples, or text you pass.", s.parse)
	addTool(s, ToolCheck, "Check a stored parser, or a draft template (and schema) against a stored parser's samples: gate 1, gate 2 and the compare with each approved output. A failing parser is a successful result holding failure reports.", s.check)
	addTool(s, ToolInferSchema, "Infer a parser's schema.yang (and the template's yang= binding) from its template, stored or draft, and the output of every sample. Returns the text; writes nothing.", s.inferSchema)
	addTool(s, ToolRunTests, "Run the test runner over the whole library, or over the platform, software version and parser folders named.", s.runTests)
	if s.opts.AllowWrite {
		addTool(s, ToolSaveParser, "Save a parser's template, schema and manifest fields (platform, software version, command, model provenance, sensitive tags), creating its folder if needed. Refused unless gate 1 and gate 2 pass on every sample the parser has (a new parser with no samples only has to compile and validate). Never writes samples, approved outputs or guard.yaml. Returns the changed files.", s.saveParser)
	}
}

// --- list_parsers ---

type listInput struct{}

type listParser struct {
	Command         string `json:"command"`
	Path            string `json:"path"`
	Samples         int    `json:"samples"`
	SoftwareVersion string `json:"software_version"`
	// Status is pass, fail or unapproved.
	Status string `json:"status"`
}

type listVersion struct {
	Dir     string       `json:"dir"`
	Parsers []listParser `json:"parsers"`
}

type listPlatform struct {
	Dir      string        `json:"dir"`
	Platform string        `json:"platform,omitempty"`
	Versions []listVersion `json:"versions"`
}

type listResult struct {
	Anonymized    bool             `json:"anonymized,omitempty"`
	FormatVersion int              `json:"format_version"`
	Kind          string           `json:"kind"`
	LibraryDigest string           `json:"library_digest"`
	LibraryID     string           `json:"library_id"`
	Passed        bool             `json:"passed"`
	Platforms     []listPlatform   `json:"platforms"`
	Problems      []parser.Problem `json:"problems"`
}

func (s *server) listParsers(_ context.Context, _ listInput) (*reply, error) {
	v, err := s.readView()
	if err != nil {
		return nil, err
	}
	tr, err := library.Test(v.fsys, &library.TestOptions{})
	if err != nil {
		return nil, failf(v.fsys, "%v", err)
	}
	out := &listResult{Anonymized: v.anonymized, FormatVersion: parser.ResultFormatVersion, Kind: KindParsers, LibraryDigest: v.digest, LibraryID: v.id, Passed: tr.Passed, Platforms: []listPlatform{}, Problems: tr.Problems}
	plats := map[string]*listPlatform{}
	versions := map[string]*listVersion{}
	platform := func(dir string) *listPlatform {
		if p, ok := plats[dir]; ok {
			return p
		}
		p := &listPlatform{Dir: dir, Versions: []listVersion{}}
		plats[dir] = p
		return p
	}
	version := func(dir string) *listVersion {
		if lv, ok := versions[dir]; ok {
			return lv
		}
		lv := &listVersion{Dir: dir, Parsers: []listParser{}}
		versions[dir] = lv
		return lv
	}
	if lib, err := library.Load(v.fsys); err == nil {
		for _, p := range lib.Platforms {
			platform(p.Dir).Platform = p.Config.Platform
			for _, ver := range p.Versions {
				version(ver)
			}
		}
	}
	for _, c := range tr.Parsers {
		status := parser.StatusPass
		if !c.Passed {
			status = parser.StatusUnapproved
			if len(c.Failures) > 0 {
				status = parser.StatusFail
			}
			for _, sr := range c.Samples {
				if sr.Status == parser.StatusFail {
					status = parser.StatusFail
				}
			}
			if len(c.Samples) == 0 {
				status = parser.StatusFail
			}
		}
		dir := path.Dir(c.Parser.Path)
		version(dir).Parsers = append(version(dir).Parsers, listParser{Command: c.Parser.Command, Path: c.Parser.Path, Samples: len(c.Samples), SoftwareVersion: c.Parser.SoftwareVersion, Status: status})
		if p := platform(path.Dir(dir)); p.Platform == "" {
			p.Platform = c.Parser.Platform
		}
	}
	for dir, lv := range versions {
		p := platform(path.Dir(dir))
		p.Versions = append(p.Versions, *lv)
	}
	var pdirs []string
	for d := range plats {
		pdirs = append(pdirs, d)
	}
	sort.Strings(pdirs)
	for _, d := range pdirs {
		p := plats[d]
		sort.Slice(p.Versions, func(i, j int) bool { return p.Versions[i].Dir < p.Versions[j].Dir })
		out.Platforms = append(out.Platforms, *p)
	}
	return &reply{payload: out, fsys: v.fsys}, nil
}

// --- read_parser ---

type readInput struct {
	Parser string `json:"parser" jsonschema:"the parser id, <platform>/<software_version>/<command_stem>, or a sample id, <parser>/samples/<name>, to read only that sample"`
}

type readFile struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

type readSample struct {
	Anonymized bool `json:"anonymized,omitempty"`
	// ApprovedOutput is expected/<name>.json as it is; absent when the
	// sample is unapproved.
	ApprovedOutput  *readFile `json:"approved_output,omitempty"`
	ExpectEmpty     bool      `json:"expect_empty,omitempty"`
	Name            string    `json:"name"`
	Path            string    `json:"path"`
	SoftwareVersion string    `json:"software_version"`
	Text            string    `json:"text"`
	VersionEvidence *readFile `json:"version_evidence,omitempty"`
	VersionSource   string    `json:"version_source"`
}

type readResult struct {
	Anonymized    bool             `json:"anonymized,omitempty"`
	FormatVersion int              `json:"format_version"`
	Kind          string           `json:"kind"`
	LibraryDigest string           `json:"library_digest"`
	LibraryID     string           `json:"library_id"`
	Manifest      string           `json:"manifest"`
	Parser        parser.ParserRef `json:"parser"`
	Samples       []readSample     `json:"samples"`
	Schema        string           `json:"schema,omitempty"`
	Template      string           `json:"template"`
}

func (s *server) readParser(_ context.Context, in readInput) (*reply, error) {
	id, err := parseID(in.Parser)
	if err != nil {
		return nil, err
	}
	v, err := s.readView()
	if err != nil {
		return nil, err
	}
	p, err := loadParser(v, id)
	if err != nil {
		return nil, err
	}
	out := &readResult{Anonymized: v.anonymized, FormatVersion: parser.ResultFormatVersion, Kind: KindParser, LibraryDigest: v.digest, LibraryID: v.id, Manifest: string(p.ManifestData), Parser: ref(p), Samples: []readSample{}, Schema: string(p.Schema), Template: string(p.Template)}
	sources := []string{p.Dir}
	if id.Sample != "" {
		sources = nil
	}
	for _, sm := range p.Samples {
		if id.Sample != "" && sm.Name != id.Sample {
			continue
		}
		if id.Sample != "" {
			// Only this sample's files are carried.
			for _, f := range []string{sm.Path, sm.ExpectedPath, sm.VersionEvidencePath} {
				if f != "" {
					sources = append(sources, f)
				}
			}
		}
		rs := readSample{Anonymized: sm.Meta.Anonymized, ExpectEmpty: sm.Meta.ExpectEmpty, Name: sm.Name, Path: sm.Path, SoftwareVersion: sm.Meta.SoftwareVersion, Text: string(sm.Text), VersionSource: sm.Meta.VersionSource}
		if sm.ExpectedPath != "" {
			rs.ApprovedOutput = &readFile{Path: sm.ExpectedPath, Text: string(sm.Expected)}
		}
		if sm.VersionEvidencePath != "" {
			rs.VersionEvidence = &readFile{Path: sm.VersionEvidencePath, Text: string(sm.VersionEvidence)}
		}
		out.Samples = append(out.Samples, rs)
	}
	if id.Sample != "" && len(out.Samples) == 0 {
		return nil, failf(v.fsys, "parser %s has no sample %q", id.ParserDir(), id.Sample)
	}
	return &reply{payload: out, fsys: v.fsys, sources: sources}, nil
}

// --- parse ---

type parseInput struct {
	Parser      string  `json:"parser,omitempty" jsonschema:"the parser id, <platform>/<software_version>/<command_stem>; may be left out with a draft template and sample text"`
	Sample      string  `json:"sample,omitempty" jsonschema:"the name of one of the parser's samples; give sample or text"`
	Text        *string `json:"text,omitempty" jsonschema:"sample text you supply yourself; give sample or text"`
	Name        string  `json:"name,omitempty" jsonschema:"the name of the sample text you supply (default: input)"`
	Template    *string `json:"template,omitempty" jsonschema:"a draft template to use in place of the stored one"`
	Schema      *string `json:"schema,omitempty" jsonschema:"a draft schema.yang to use with the draft template"`
	ExpectEmpty bool    `json:"expect_empty,omitempty" jsonschema:"the sample text legitimately has nothing to record"`
}

func (s *server) parse(_ context.Context, in parseInput) (*reply, error) {
	if (in.Sample == "") == (in.Text == nil) {
		return nil, failf(nil, "give exactly one of sample (a sample of the parser) or text (sample text you supply)")
	}
	if in.Schema != nil && in.Template == nil {
		return nil, failf(nil, "a draft schema needs a draft template")
	}
	d, err := s.draftFor(in.Parser, in.Template, in.Schema, in.Sample != "")
	if err != nil {
		return nil, err
	}
	name, text := in.Name, []byte(nil)
	opts := &parser.ParseOptions{ExpectEmpty: in.ExpectEmpty}
	var sources []string
	if in.Sample != "" {
		var sm *parser.Sample
		for i := range d.p.Samples {
			if d.p.Samples[i].Name == in.Sample {
				sm = &d.p.Samples[i]
			}
		}
		if sm == nil {
			return nil, failf(d.fsys, "parser %s has no sample %q", d.p.Dir, in.Sample)
		}
		name, text = sm.Name, sm.Text
		opts.ExpectEmpty = opts.ExpectEmpty || sm.Meta.ExpectEmpty
		sources = []string{sm.Path}
	} else {
		if name == "" {
			name = "input"
		}
		text = []byte(*in.Text)
	}
	res, err := d.p.Parse(name, text, opts)
	if err != nil {
		return nil, failf(d.fsys, "%v", err)
	}
	if d.inLibrary {
		res.SetLibrary(d.id, d.digest)
	}
	r := &reply{payload: res, fsys: d.fsys, sources: sources}
	switch {
	case !d.inLibrary && in.Text != nil:
		r.llm = []string{""}
	default:
		parserLevel := len(res.Failures)
		var reportFailures int
		if res.Report != nil {
			reportFailures = len(res.Report.Failures)
		}
		if in.Text != nil {
			// The sample text, its output and its own failures are the
			// LLM's.
			r.llm = append(r.llm, "/sample", "/output", "/report/sample", "/report/input", "/report/output")
			for k := parserLevel; k < reportFailures; k++ {
				r.llm = append(r.llm, "/report/failures/"+strconv.Itoa(k))
			}
		}
		if d.draft {
			r.llm = append(r.llm, "/failures", "/warnings", "/report/template")
			if d.draftSchema {
				r.llm = append(r.llm, "/report/schema")
			}
			for k := 0; k < parserLevel && k < reportFailures; k++ {
				r.llm = append(r.llm, "/report/failures/"+strconv.Itoa(k))
			}
		}
	}
	return r, nil
}

// --- check ---

type checkInput struct {
	Parser   string  `json:"parser,omitempty" jsonschema:"the parser id, <platform>/<software_version>/<command_stem>; may be left out with a draft template (which then has no samples)"`
	Template *string `json:"template,omitempty" jsonschema:"a draft template to check in place of the stored one"`
	Schema   *string `json:"schema,omitempty" jsonschema:"a draft schema.yang to check with the draft template"`
}

func (s *server) check(_ context.Context, in checkInput) (*reply, error) {
	if in.Schema != nil && in.Template == nil {
		return nil, failf(nil, "a draft schema needs a draft template")
	}
	d, err := s.draftFor(in.Parser, in.Template, in.Schema, false)
	if err != nil {
		return nil, err
	}
	res, err := d.p.Check()
	if err != nil {
		return nil, failf(d.fsys, "%v", err)
	}
	r := &reply{payload: res, fsys: d.fsys}
	if d.inLibrary {
		res.SetLibrary(d.id, d.digest)
	}
	if !d.inLibrary {
		r.llm = []string{""}
	} else if d.draft {
		r.llm = draftCheckPointers("", res, d.draftSchema)
	}
	return r, nil
}

// draftCheckPointers are the parts of a check result of a draft template
// that come from the draft: the parser-level failures and warnings, and each
// report's template (and schema) and its copy of the parser-level failures.
func draftCheckPointers(at string, res *parser.CheckResult, draftSchema bool) []string {
	ptrs := []string{at + "/failures", at + "/warnings"}
	for i, rep := range res.Reports {
		base := at + "/reports/" + strconv.Itoa(i)
		ptrs = append(ptrs, base+"/template")
		if draftSchema {
			ptrs = append(ptrs, base+"/schema")
		}
		for k := 0; k < len(res.Failures) && k < len(rep.Failures); k++ {
			ptrs = append(ptrs, base+"/failures/"+strconv.Itoa(k))
		}
	}
	return ptrs
}

// --- infer_schema ---

type inferInput struct {
	Parser   string  `json:"parser" jsonschema:"the parser id, <platform>/<software_version>/<command_stem>"`
	Template *string `json:"template,omitempty" jsonschema:"a draft template to infer from in place of the stored one"`
	Revision string  `json:"revision,omitempty" jsonschema:"the schema's revision date, YYYY-MM-DD (default: today, UTC)"`
}

type inferResult struct {
	Failures      []parser.Failure `json:"failures"`
	FormatVersion int              `json:"format_version"`
	Kind          string           `json:"kind"`
	LibraryDigest string           `json:"library_digest"`
	LibraryID     string           `json:"library_id"`
	Message       string           `json:"message,omitempty"`
	Module        string           `json:"module,omitempty"`
	Namespace     string           `json:"namespace,omitempty"`
	Parser        parser.ParserRef `json:"parser"`
	Passed        bool             `json:"passed"`
	Schema        string           `json:"schema,omitempty"`
	Template      string           `json:"template,omitempty"`
}

func (s *server) inferSchema(_ context.Context, in inferInput) (*reply, error) {
	if in.Parser == "" {
		return nil, failf(nil, "infer_schema needs a parser: the schema is inferred from its samples")
	}
	rev := in.Revision
	if rev == "" {
		rev = s.opts.Now().UTC().Format(time.DateOnly)
	} else if t, err := time.Parse(time.DateOnly, rev); err != nil || t.Format(time.DateOnly) != rev {
		return nil, failf(nil, "revision %q is not a date YYYY-MM-DD", rev)
	}
	d, err := s.draftFor(in.Parser, in.Template, nil, false)
	if err != nil {
		return nil, err
	}
	lib, err := library.Load(d.fsys)
	if err != nil {
		return nil, failf(d.fsys, "the library doesn't load, so the schema's namespace can't be told: %v", err)
	}
	out := &inferResult{Failures: []parser.Failure{}, FormatVersion: parser.ResultFormatVersion, Kind: KindInferSchema, LibraryDigest: d.digest, LibraryID: d.id, Parser: ref(d.p)}
	res, err := d.p.InferSchema(parser.InferOptions{NamespaceBase: lib.NamespaceBase(d.p), Revision: rev})
	var ie *parser.InferError
	switch {
	case errors.As(err, &ie):
		// The parser's failure is an answer, not a failed call.
		out.Message = ie.Message
		out.Failures = append(out.Failures, ie.Failures...)
	case err != nil:
		return nil, failf(d.fsys, "%v", err)
	default:
		out.Passed = true
		out.Module, out.Namespace = res.Module, res.Namespace
		out.Schema, out.Template = string(res.Schema), string(res.Template)
	}
	r := &reply{payload: out, fsys: d.fsys, sources: []string{d.p.Dir}}
	if d.draft {
		r.llm = []string{"/template"}
	}
	return r, nil
}

// --- run_tests ---

type testInput struct {
	Paths []string `json:"paths,omitempty" jsonschema:"library-relative platform, software version or parser folders to test; empty tests the whole library"`
}

func (s *server) runTests(_ context.Context, in testInput) (*reply, error) {
	v, err := s.readView()
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(in.Paths))
	for i, p := range in.Paths {
		paths[i] = strings.TrimPrefix(strings.TrimRight(p, "/"), "./")
	}
	res, err := library.Test(v.fsys, &library.TestOptions{Paths: paths, GottpVersion: s.opts.Version})
	if err != nil {
		return nil, failf(v.fsys, "%v", err)
	}
	return &reply{payload: res, fsys: v.fsys}, nil
}

// --- shared ---

func parseID(s string) (library.ID, error) {
	id, err := library.ParseID(strings.TrimPrefix(strings.TrimRight(s, "/"), "./"))
	if err != nil {
		return library.ID{}, failf(nil, "%v", err)
	}
	return id, nil
}

// loadParser loads the parser an id names from a view.
func loadParser(v *view, id library.ID) (*parser.Parser, error) {
	dir := id.ParserDir()
	if _, err := fs.Stat(v.fsys, path.Join(dir, parser.ManifestFile)); err != nil {
		return nil, failf(v.fsys, "no parser %s in the library", dir)
	}
	p, err := parser.Load(v.fsys, dir)
	if err != nil {
		return nil, failf(v.fsys, "parser %s doesn't load: %v", dir, err)
	}
	return p, nil
}

func ref(p *parser.Parser) parser.ParserRef {
	return parser.ParserRef{Path: p.Dir, Platform: p.Manifest.Platform, SoftwareVersion: p.Manifest.SoftwareVersion, Command: p.Manifest.Command, CommandStem: p.Manifest.CommandStem}
}

// draft is the parser a call works on: a stored parser, or a draft template
// (and schema) in a stored parser's place or on its own.
type draft struct {
	p *parser.Parser
	// fsys is the view, with the draft's files over it.
	fsys       fs.FS
	id, digest string
	// inLibrary is false for a draft with no parser: nothing in it comes
	// from the library.
	inLibrary          bool
	draft, draftSchema bool
}

// draftFor loads the parser a call names, with the draft template and schema
// over it when given. A draft is judged as save_parser would save it: with
// model provenance, so the template allowlist is strict. With no parser
// id, a draft stands alone, with no samples; needSample says the call needs
// the parser's samples.
func (s *server) draftFor(idArg string, template, schema *string, needSample bool) (*draft, error) {
	if idArg == "" {
		if template == nil {
			return nil, failf(nil, "give a parser id, or a draft template")
		}
		if needSample {
			return nil, failf(nil, "a library sample needs a parser id")
		}
		files, err := buildFiles(nil, ".", identity{Platform: "draft", SoftwareVersion: parser.UnknownSoftwareVersion, Command: "draft"}, draftProvenance(provenanceInput{}, "", nil), *template, schema, nil)
		if err != nil {
			return nil, failf(nil, "%v", err)
		}
		fsys := overlay(nil, files)
		p, err := parser.Load(fsys, ".")
		if err != nil {
			return nil, failf(nil, "the draft doesn't load: %v", err)
		}
		return &draft{p: p, fsys: fsys, draft: true, draftSchema: schema != nil}, nil
	}
	id, err := parseID(idArg)
	if err != nil {
		return nil, err
	}
	if id.Sample != "" {
		return nil, failf(nil, "%s names a sample; give the parser, %s", id, id.ParserDir())
	}
	v, err := s.readView()
	if err != nil {
		return nil, err
	}
	p, err := loadParser(v, id)
	if err != nil {
		return nil, err
	}
	d := &draft{p: p, fsys: v.fsys, id: v.id, digest: v.digest, inLibrary: true}
	if template == nil {
		return d, nil
	}
	files, err := buildFiles(p, p.Dir, identityOf(p.Manifest), draftProvenance(provenanceInput{}, "", &p.Manifest.Provenance), *template, schema, nil)
	if err != nil {
		return nil, failf(nil, "%v", err)
	}
	d.fsys = overlay(v.fsys, files)
	if d.p, err = parser.Load(d.fsys, p.Dir); err != nil {
		return nil, failf(d.fsys, "the draft doesn't load: %v", err)
	}
	d.draft, d.draftSchema = true, schema != nil
	return d, nil
}

func identityOf(m parser.Manifest) identity {
	return identity{Platform: m.Platform, SoftwareVersion: m.SoftwareVersion, Command: m.Command}
}
