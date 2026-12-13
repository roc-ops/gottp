package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// KindParsers, KindParser, KindInferSchema, KindInferSchemaJSON and
// KindSave are the kinds of the
// results the MCP server makes itself; check, parse and test results are the
// engine's own.
const (
	KindParsers     = "parsers"
	KindParser      = "parser"
	KindInferSchema = "infer-schema"
	// KindInferSchemaJSON is infer_schema_json's result.
	KindInferSchemaJSON = "infer-schema-json"
	KindSave            = "save"
)

// addTool registers a tool. It is the only place the server registers one,
// and a handler can only return a *reply, so every result goes through
// respond and the sample guard. A tool named after a person step is refused.
func addTool[In any](s *server, name, desc string, h func(ctx context.Context, in In) (*reply, error)) {
	if library.IsPersonStep(strings.ReplaceAll(name, "_", " ")) {
		panic("mcpserver: " + name + " is a person step and never offered over MCP")
	}
	mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (res *mcp.CallToolResult, _ any, _ error) {
		// A panic is an internal error: the panic value may quote the
		// library, so it is neither returned nor logged.
		defer func() {
			if recover() != nil {
				res = s.errorResult(InternalErrorMessage)
			}
		}()
		lim := s.limits(ctx)
		r, err := h(context.WithValue(ctx, limitsKey{}, lim), in)
		return s.respond(r, err, lim), nil, nil
	})
}

type limitsKey struct{}

// limitsOf returns the limits of the call ctx belongs to.
func limitsOf(ctx context.Context) *parser.Limits {
	lim, _ := ctx.Value(limitsKey{}).(*parser.Limits)
	return lim
}

// checkSize refuses an input over MaxInputBytes.
func checkSize(what string, v *string) error {
	if v != nil && len(*v) > MaxInputBytes {
		return failf(nil, "%s is %d bytes, over the 1 MiB (%d bytes) limit on an input", what, len(*v), MaxInputBytes)
	}
	return nil
}

// checkInputsSize refuses a set of captures one of which, or whose sum,
// is over MaxInputBytes.
func checkInputsSize(inputs map[string]string) error {
	total := 0
	for _, n := range sortedKeysOf(inputs) {
		v := inputs[n]
		if err := checkSize("input "+strconv.Quote(n), &v); err != nil {
			return err
		}
		total += len(v)
	}
	if total > MaxInputBytes {
		return failf(nil, "the inputs are %d bytes together, over the 1 MiB (%d bytes) limit on the sum of a set's captures", total, MaxInputBytes)
	}
	return nil
}

// needsApproval returns p's folder when responses may not carry its
// samples or what is built from them: its template was generated (heuristic,
// model or hybrid) and no person has approved it
// (library.ModelMadeUnapproved; save_parser always drops
// provenance.accepted). An --anonymize server withholds them too: the
// anonymizer finds values through the template's variable names, which
// the generator chose, so a generated template can hide a value from it.
func (s *server) needsApproval(p *parser.Parser) string {
	if library.ModelMadeUnapproved(p.Manifest) {
		return p.Dir
	}
	return ""
}

// SamplesVersusInputs is what save_parser's and parse's descriptions say
// about captures (#567): another capture of a command a parser already
// reads is another sample of that parser (or sample set), not another
// input. Agents otherwise add same-command captures as separate inputs.
const SamplesVersusInputs = "Samples or inputs: an input is one command (or other source) a parser reads. Another capture of the same command (another device, another moment) is another sample of that parser (for a multi-input parser, another sample set), which a person adds with gottp sample add; never another input. Declare a second input only for a different command, and never two inputs with the same command."

// WarningsNotFinished is what the descriptions of the tools that report
// gate results (check, parse, run_tests, save_parser) say about warnings
// (#868): an agent otherwise reads passed and stops, and the warnings are
// never fixed or reported.
const WarningsNotFinished = "A result with warnings (warning_count above 0, passed_with_warnings true; for run_tests, summary.parser_warnings and summary.library_warnings) is not finished, even when it passed: fix each warning, or report it to the user."

func (s *server) register() {
	addTool(s, ToolListParsers, "List the library's parsers as a platform → software version → command tree, each with its command (or a multi-input parser's name and inputs) and test status (pass, fail or unapproved; a parser whose current template was generated, by a model or the heuristic generator, and no person has approved is unapproved, with no pass or fail), plus the library id and digest.", s.listParsers)
	addTool(s, ToolReadParser, "Read one parser: its manifest, template, schema, and each sample with its text (a multi-input parser's sample set: inputs, each capture's text by input name), version evidence and approved output. A sample id, <parser>/samples/<name>, reads one sample or sample set; a single capture has no id.", s.readParser)
	addTool(s, ToolParse, "Run gate 1 and gate 2 on one sample and return the output (never compares). The template is the stored one, or a draft you pass; the sample is one of the parser's samples, or text you pass (for a multi-input parser, inputs: one capture per declared input, {input name: text}). With source_map, the result also maps each sample line to the template lines that matched it. "+WarningsNotFinished+" "+SamplesVersusInputs, s.parse)
	addTool(s, ToolCheck, "Check a stored parser, or a draft template (and schema) against a stored parser's samples: gate 1, gate 2 and the compare with each approved output. A failing parser is a successful result holding failure reports. "+WarningsNotFinished, s.check)
	addTool(s, ToolInferSchema, "Infer a parser's schema.yang (and the template's yang= binding) from its template, stored or draft, and the output of every sample. Returns the text; writes nothing.", s.inferSchema)
	addTool(s, ToolInferSchemaJSON, "Infer a command's YANG schema from samples of its native JSON output (NX-OS | json, SR Linux | as json, EOS | json; not Junos), which you pass as {sample name: JSON text}. The schema is named as infer_schema names one (module <platform>-<command_stem>) and is proved: every sample, as it is, passes gate 2 against it. Objects become containers, arrays of objects lists (an object where another sample has an array is one entry of that list), arrays of values leaf-lists; integers become uint32 or int32, booleans boolean, strings string or an IP, prefix or MAC typedef when every value is one. It refuses, naming the path, rather than guess: a null, a non-integer number, an integer past 32 bits, a member name that isn't a YANG identifier, different JSON types at one path, a path that is only ever empty. Each list's candidate keys are reported and never written, and so is each container (single_object_paths: a path that is an object in every sample, as a one-row table is; a sample with two rows makes it a list). Samples give at most "+strconv.Itoa(MaxJSONInferNodes)+" schema nodes. Returns the text; writes nothing.", s.inferSchemaJSON)
	addTool(s, ToolRunTests, "Run the test runner over the whole library, or over the platform, software version and parser folders named. A parser whose current template was generated, by a model or the heuristic generator, and no person has approved is reported unapproved only: no sample results, failures or reports. "+WarningsNotFinished, s.runTests)
	addTool(s, ToolCoverage, "Report what the samples exercise, over the whole library or the platform, software version and parser folders named: each template line that can match, with how many sample lines it matched and in which samples (0 is a gap); each sample's lines as matched, ignored (by a void group) or unmatched, with the unmatched lines' numbers; each schema leaf, with whether an approved output fills it; and percentages per parser and for the selection. Counts come from the engine's own matches; never sample text. A parser whose current template was generated, by a model or the heuristic generator, and no person has approved is reported unapproved only, with no counts.", s.coverage)
	addTool(s, ToolReduce, "Cut a failing sample down to a small anonymized sample that still shows the same failure (the same fingerprint: the same rule on the same template line or schema node), to file or to fix the template from without the original capture. The sample is one of the parser's samples, or text you pass (for a multi-input parser, inputs: one capture per declared input; a capture the failure doesn't need is dropped, left empty). fingerprint picks the failure when the sample has more than one. budget bounds the parses the search runs (at most and by default "+strconv.Itoa(guard.DefaultReduceBudget)+"); when it runs out, the smallest reproduction found is returned with budget_exhausted. The result holds the reduced sample, the failure it reproduces, counts (lines before and after, parse runs) and a failure report with the template and schema excerpts around the failure; never the text removed. A reduction that wouldn't reproduce once anonymized, or that the sample guard blocks, is an error with no sample. Writes nothing.", s.reduce)
	if s.opts.AllowWrite {
		addTool(s, ToolSaveParser, "Save a parser's template, schema and manifest fields (platform, software version, command, or a multi-input parser's name and inputs, model provenance, sensitive tags), creating its folder if needed. An existing multi-input parser's inputs can't be changed. Refused, before any gate runs, over an existing parser whose samples are not returned over MCP (the sample guard blocks them, or its template was generated and no person has approved it). Refused unless gate 1 and gate 2 pass on every sample the parser has (a new parser with no samples only has to compile and validate); such a refusal says only that a gate fails on a sample. May only add sensitive tags. Never writes samples, approved outputs or guard.yaml. In a library arranged by command, software versions may share a template and a schema revision: a change to one they share is saved for every version that uses it, and refused, naming them and why, unless every other version that uses it has samples, none of them fails or changes its output unapproved, and the template's provenance stays (a save always changes it, so a save over a shared template needs new_number); new_number always saves the change as a new number for that software version only, and the shared one stays as it was for every other version. template_number addresses the template by its number (platform + command + number); with more than one version using it, give software_version too. Returns the changed files. "+WarningsNotFinished+" "+SamplesVersusInputs, s.saveParser)
	}
}

// --- list_parsers ---

type listInput struct{}

type listParser struct {
	// Command is a single-command parser's command, and Name a
	// multi-input parser's name.
	Name    string `json:"name,omitempty"`
	Command string `json:"command,omitempty"`
	// Inputs are a multi-input parser's inputs: input name to the full
	// command its capture comes from.
	Inputs          map[string]string `json:"inputs,omitempty"`
	Path            string            `json:"path"`
	Samples         int               `json:"samples"`
	SoftwareVersion string            `json:"software_version"`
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
	// Withheld lists the samples an --anonymize server leaves out: the
	// anonymizer can't prove them, so they are never served.
	Withheld []string `json:"withheld,omitempty"`
	// LeftOut lists the parser folders an --anonymize server left out of
	// the anonymized copy (they don't load, or failed its final check):
	// nothing from them is served, and passed is false.
	LeftOut []string `json:"left_out,omitempty"`
}

func (s *server) listParsers(ctx context.Context, _ listInput) (*reply, error) {
	v, err := s.readView(limitsOf(ctx))
	if err != nil {
		return nil, err
	}
	// A model-made, unapproved parser is reported from its manifest
	// alone: running its template would tell, by the run's time or a
	// limit's error, what its samples hold.
	real, err := v.real()
	if err != nil {
		return nil, err
	}
	tr, err := library.Test(real, &library.TestOptions{Limits: v.lim, SkipUnapproved: true, YANGDirs: s.opts.YANGDirs})
	if err != nil {
		return nil, failf(v.fsys, "%v", err)
	}
	// The runner's passed: false whenever a parser is model-made and
	// unapproved, as gottp test says.
	out := &listResult{Anonymized: v.anonymized, FormatVersion: parser.ResultFormatVersion, Kind: KindParsers, LibraryDigest: v.digest, LibraryID: v.id, Passed: tr.Passed && len(v.leftOut) == 0 && len(v.withheld) == 0, Platforms: []listPlatform{}, Problems: v.scrubProblems(tr.Problems), Withheld: v.withheld, LeftOut: v.leftOut}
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
	if lib, err := library.Load(real); err == nil {
		for _, p := range lib.Platforms {
			platform(p.Dir).Platform = p.Config.Platform
			for _, ver := range p.Versions {
				version(ver)
			}
		}
	}
	for _, c := range tr.Parsers {
		status := parser.StatusPass
		if c.Unapproved {
			// Model-made and unapproved (the runner's status): no pass
			// or fail, which would say whether the model's output equals
			// the approved outputs.
			status = parser.StatusUnapproved
		} else if !c.Passed {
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
		lp := listParser{Name: c.Parser.Name, Command: c.Parser.Command, Path: c.Parser.Path, Samples: len(c.Samples), SoftwareVersion: c.Parser.SoftwareVersion, Status: status}
		if c.Parser.MultiInput() {
			// From the manifest alone: nothing runs.
			if data, err := fs.ReadFile(v.fsys, path.Join(c.Parser.Path, parser.ManifestFile)); err == nil {
				if m, err := parser.ParseManifest(data); err == nil {
					lp.Inputs = m.Inputs
				}
			}
		}
		version(dir).Parsers = append(version(dir).Parsers, lp)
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
	ApprovedOutput *readFile `json:"approved_output,omitempty"`
	ExpectEmpty    bool      `json:"expect_empty,omitempty"`
	// ExpectEmptyInputs is a multi-input parser's sample set's
	// expect_empty: the inputs whose capture legitimately has nothing to
	// record.
	ExpectEmptyInputs []string `json:"expect_empty_inputs,omitempty"`
	// Inputs are a multi-input parser's sample set: each declared input's
	// capture, by input name (an empty capture is ""), in place of Text.
	// Path is then the set's folder.
	Inputs          map[string]string `json:"inputs,omitempty"`
	Name            string            `json:"name"`
	Path            string            `json:"path"`
	SoftwareVersion string            `json:"software_version"`
	// Text is a single-command parser's sample text.
	Text            *string   `json:"text,omitempty"`
	VersionEvidence *readFile `json:"version_evidence,omitempty"`
	// VersionInput names the input whose capture is the sample set's
	// version evidence (version_source input).
	VersionInput  string `json:"version_input,omitempty"`
	VersionSource string `json:"version_source"`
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
	// Withheld lists the parser's samples an --anonymize server leaves
	// out (see listResult).
	Withheld []string `json:"withheld,omitempty"`
}

func (s *server) readParser(ctx context.Context, in readInput) (*reply, error) {
	id, err := parseID(in.Parser)
	if err != nil {
		return nil, err
	}
	v, err := s.readView(limitsOf(ctx))
	if err != nil {
		return nil, err
	}
	if id.Sample != "" {
		// On a parser whose samples MCP withholds, every sample id gets
		// the parser's own (blocked) reply, whether or not the sample
		// exists: the reply never tells which names do.
		whole := id
		whole.Sample = ""
		r, err := s.readParserIn(v, whole)
		if err != nil || s.wouldBlock(r, v.lim) {
			return r, err
		}
	}
	return s.readParserIn(v, id)
}

// readParserIn is read_parser on view v.
func (s *server) readParserIn(v *view, id library.ID) (*reply, error) {
	p, err := loadParser(v, id)
	if err != nil {
		return nil, err
	}
	if dir := s.needsApproval(p); dir != "" {
		return &reply{needsApproval: dir}, nil
	}
	out := &readResult{Anonymized: v.anonymized, FormatVersion: parser.ResultFormatVersion, Kind: KindParser, LibraryDigest: v.digest, LibraryID: v.id, Manifest: string(p.ManifestData), Parser: ref(p), Samples: []readSample{}, Schema: string(p.Schema), Template: string(p.Template)}
	for _, w := range v.withheld {
		if path.Dir(path.Dir(w)) == p.Dir {
			out.Withheld = append(out.Withheld, w)
		}
	}
	sources := []string{p.Dir}
	if id.Sample != "" {
		sources = nil
	}
	for _, sm := range p.Samples {
		if id.Sample != "" && sm.Name != id.Sample {
			continue
		}
		if id.Sample != "" {
			// Only this sample's files are carried: a set's captures.
			for _, f := range append(sm.Files(), sm.ExpectedPath, sm.VersionEvidencePath) {
				if f != "" {
					sources = append(sources, f)
				}
			}
		}
		rs := readSample{Anonymized: sm.Meta.Anonymized, ExpectEmpty: sm.Meta.ExpectEmpty.All, ExpectEmptyInputs: sm.Meta.ExpectEmpty.Inputs, Name: sm.Name, Path: sm.Path, SoftwareVersion: sm.Meta.SoftwareVersion, VersionInput: sm.Meta.VersionInput, VersionSource: sm.Meta.VersionSource}
		if sm.Inputs != nil {
			rs.Inputs = map[string]string{}
			for _, c := range sm.Inputs {
				rs.Inputs[c.Input] = string(c.Text)
			}
		} else {
			text := string(sm.Text)
			rs.Text = &text
		}
		if sm.ExpectedPath != "" {
			rs.ApprovedOutput = &readFile{Path: sm.ExpectedPath, Text: string(sm.Expected)}
		}
		if sm.VersionEvidencePath != "" {
			rs.VersionEvidence = &readFile{Path: sm.VersionEvidencePath, Text: string(sm.VersionEvidence)}
		}
		out.Samples = append(out.Samples, rs)
	}
	if id.Sample != "" && len(out.Samples) == 0 {
		if len(out.Withheld) > 0 {
			return nil, failf(nil, "parser %s has no sample %q it can serve (withheld samples are never served)", id.ParserDir(), id.Sample)
		}
		return nil, failf(v.fsys, "parser %s has no sample %q", id.ParserDir(), id.Sample)
	}
	return &reply{payload: out, fsys: v.fsys, sources: sources}, nil
}

// --- parse ---

type parseInput struct {
	Parser string  `json:"parser,omitempty" jsonschema:"the parser id, <platform>/<software_version>/<command_stem>; may be left out with a draft template and sample text"`
	Sample string  `json:"sample,omitempty" jsonschema:"the name of one of the parser's samples (or sample sets); give sample, text or inputs"`
	Text   *string `json:"text,omitempty" jsonschema:"sample text you supply yourself, for a single-command parser; give sample, text or inputs"`
	// Inputs is a set of captures for a multi-input parser.
	Inputs            map[string]string `json:"inputs,omitempty" jsonschema:"a set of captures you supply yourself, for a multi-input parser: input name to capture text, one per declared input (an empty capture is a command that printed nothing), each a different command; captures of the same command are separate samples, not inputs; give sample, text or inputs"`
	Name              string            `json:"name,omitempty" jsonschema:"the name of the sample text or set you supply (default: input)"`
	Template          *string           `json:"template,omitempty" jsonschema:"a draft template to use in place of the stored one"`
	Schema            *string           `json:"schema,omitempty" jsonschema:"a draft schema.yang to use with the draft template"`
	ExpectEmpty       bool              `json:"expect_empty,omitempty" jsonschema:"the sample text legitimately has nothing to record (single-command parser)"`
	ExpectEmptyInputs []string          `json:"expect_empty_inputs,omitempty" jsonschema:"the inputs whose capture legitimately has nothing to record (multi-input parser)"`
	SourceMap         bool              `json:"source_map,omitempty" jsonschema:"add the output's source map to the result: for each line of the sample (or of each capture), the template lines that matched it (template_line, 1-based), their columns and the variables' columns, and where each record is in the results (result_keys)"`
}

func (s *server) parse(ctx context.Context, in parseInput) (*reply, error) {
	given := 0
	for _, g := range []bool{in.Sample != "", in.Text != nil, in.Inputs != nil} {
		if g {
			given++
		}
	}
	if given != 1 {
		return nil, failf(nil, "give exactly one of sample (a sample of the parser), text (sample text you supply, for a single-command parser) or inputs (a set of captures you supply, for a multi-input parser)")
	}
	if in.Schema != nil && in.Template == nil {
		return nil, failf(nil, "a draft schema needs a draft template")
	}
	for what, v := range map[string]*string{"text": in.Text, "template": in.Template, "schema": in.Schema} {
		if err := checkSize(what, v); err != nil {
			return nil, err
		}
	}
	if err := checkInputsSize(in.Inputs); err != nil {
		return nil, err
	}
	var inputNames []string
	if in.Inputs != nil {
		inputNames = sortedKeysOf(in.Inputs)
	}
	d, err := s.draftFor(ctx, in.Parser, in.Template, in.Schema, in.Sample != "", inputNames)
	if err != nil {
		return nil, err
	}
	if d.approval != "" {
		return &reply{needsApproval: d.approval}, nil
	}
	multi := d.p.Manifest.MultiInput()
	switch {
	case multi && in.Text != nil:
		return nil, failf(nil, "parser %s is a multi-input parser: give inputs, a set of captures (input name to capture text, one per declared input, as list_parsers lists them), not text", d.p.Dir)
	case !multi && in.Inputs != nil:
		return nil, failf(nil, "parser %s is a single-command parser: give text, not inputs (a set of captures is for a multi-input parser)", d.p.Dir)
	}
	name, text := in.Name, []byte(nil)
	var inputs map[string][]byte
	opts := &parser.ParseOptions{ExpectEmpty: in.ExpectEmpty, ExpectEmptyInputs: in.ExpectEmptyInputs, SourceMap: in.SourceMap}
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
		opts.ExpectEmpty = opts.ExpectEmpty || sm.Meta.ExpectEmpty.All
		if multi {
			inputs = map[string][]byte{}
			for _, c := range sm.Inputs {
				inputs[c.Input] = c.Text
			}
			opts.ExpectEmptyInputs = append(opts.ExpectEmptyInputs, sm.Meta.ExpectEmpty.Inputs...)
		}
		for _, f := range append(sm.Files(), sm.ExpectedPath, sm.VersionEvidencePath) {
			if f != "" {
				sources = append(sources, f)
			}
		}
	} else {
		if name == "" {
			name = "input"
		}
		if in.Text != nil {
			text = []byte(*in.Text)
		} else {
			inputs = map[string][]byte{}
			for n, c := range in.Inputs {
				inputs[n] = []byte(c)
			}
		}
	}
	var res *parser.ParseResult
	if multi {
		res, err = d.p.ParseInputs(name, inputs, opts)
	} else {
		res, err = d.p.Parse(name, text, opts)
	}
	if err != nil {
		return nil, failf(d.fsys, "%v", err)
	}
	if d.inLibrary {
		res.SetLibrary(d.id, d.digest)
	}
	if d.draft && d.inLibrary {
		// Gate 1 judges a draft's template-level rules over every sample
		// of the parser, so the verdict says something of each.
		sources = []string{d.stored.Dir}
	} else if res.Report != nil {
		// A report's context samples are the parser's.
		for _, cs := range res.Report.ContextSamples {
			for _, sm := range d.p.Samples {
				if sm.Name == cs.Name {
					sources = append(sources, sm.Path)
				}
			}
		}
	}
	r := &reply{payload: res, fsys: d.fsys, stored: d.storedFS, sources: sources}
	switch {
	case !d.inLibrary && in.Sample == "":
		r.llm = []string{""}
	default:
		parserLevel := len(res.Failures)
		var reportFailures int
		if res.Report != nil {
			reportFailures = len(res.Report.Failures)
		}
		if in.Sample == "" {
			// The sample text (or set of captures), its output, the
			// output's source map and its own failures are the LLM's.
			r.llm = append(r.llm, "/sample", "/output", "/source_map", "/report/sample", "/report/input", "/report/inputs", "/report/output")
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
			r.llm = append(r.llm, sampleTemplateText("/sample", &res.Sample)...)
			for k := parserLevel; k < reportFailures; k++ {
				r.llm = append(r.llm, "/report/failures/"+strconv.Itoa(k)+"/template_text")
			}
		}
	}
	return r, nil
}

// --- reduce ---

type reduceInput struct {
	Parser            string            `json:"parser" jsonschema:"the parser id, <platform>/<software_version>/<command_stem>"`
	Sample            string            `json:"sample,omitempty" jsonschema:"the name of one of the parser's samples (or sample sets) to reduce; give sample, text or inputs"`
	Text              *string           `json:"text,omitempty" jsonschema:"failing sample text you supply yourself, for a single-command parser; give sample, text or inputs"`
	Inputs            map[string]string `json:"inputs,omitempty" jsonschema:"a failing set of captures you supply yourself, for a multi-input parser: input name to capture text, one per declared input; give sample, text or inputs"`
	Name              string            `json:"name,omitempty" jsonschema:"the reduced sample's name (default: reduced)"`
	Fingerprint       string            `json:"fingerprint,omitempty" jsonschema:"the fingerprint (fp1:...) of the failure to reduce, as a parse result's failures carry it; needed when the sample has more than one"`
	Budget            int               `json:"budget,omitempty" jsonschema:"the most parses the search may run, 1 to 2000; 0 or left out means the default, 2000"`
	ExpectEmpty       bool              `json:"expect_empty,omitempty" jsonschema:"the sample text legitimately has nothing to record (single-command parser)"`
	ExpectEmptyInputs []string          `json:"expect_empty_inputs,omitempty" jsonschema:"the inputs whose capture legitimately has nothing to record (multi-input parser)"`
}

// reduce is guard.Reduce over a stored parser. An --anonymize server
// reduces its anonymized copy's samples, with its key; another makes a
// fresh key for each call. The result is guarded as every reply is, over
// the view with the reduced sample and the anonymizer's acceptances of
// its fakes, which is what guard.Reduce checked it against too.
func (s *server) reduce(ctx context.Context, in reduceInput) (*reply, error) {
	given := 0
	for _, g := range []bool{in.Sample != "", in.Text != nil, in.Inputs != nil} {
		if g {
			given++
		}
	}
	if given != 1 {
		return nil, failf(nil, "give exactly one of sample (a sample of the parser), text (sample text you supply, for a single-command parser) or inputs (a set of captures you supply, for a multi-input parser)")
	}
	if in.Budget < 0 || in.Budget > guard.DefaultReduceBudget {
		return nil, failf(nil, "budget must be between 1 and %d; 0, or leaving it out, means the default, %d", guard.DefaultReduceBudget, guard.DefaultReduceBudget)
	}
	if err := checkSize("text", in.Text); err != nil {
		return nil, err
	}
	if err := checkInputsSize(in.Inputs); err != nil {
		return nil, err
	}
	var inputNames []string
	if in.Inputs != nil {
		inputNames = sortedKeysOf(in.Inputs)
	}
	d, err := s.draftFor(ctx, in.Parser, nil, nil, in.Sample != "", inputNames)
	if err != nil {
		return nil, err
	}
	if d.approval != "" {
		return &reply{needsApproval: d.approval}, nil
	}
	multi := d.p.Manifest.MultiInput()
	switch {
	case multi && in.Text != nil:
		return nil, failf(nil, "parser %s is a multi-input parser: give inputs, a set of captures (input name to capture text, one per declared input, as list_parsers lists them), not text", d.p.Dir)
	case !multi && in.Inputs != nil:
		return nil, failf(nil, "parser %s is a single-command parser: give text, not inputs (a set of captures is for a multi-input parser)", d.p.Dir)
	}
	opts := &guard.ReduceOptions{
		Parser: d.p.Dir, Name: in.Name, Fingerprint: in.Fingerprint, Budget: in.Budget,
		ExpectEmpty: in.ExpectEmpty, ExpectEmptyInputs: in.ExpectEmptyInputs,
		Key: s.opts.AnonymizeKey, Limits: limitsOf(ctx),
	}
	switch {
	case in.Sample != "":
		var sm *parser.Sample
		for i := range d.p.Samples {
			if d.p.Samples[i].Name == in.Sample {
				sm = &d.p.Samples[i]
			}
		}
		if sm == nil {
			return nil, failf(d.fsys, "parser %s has no sample %q", d.p.Dir, in.Sample)
		}
		opts.ExpectEmpty = opts.ExpectEmpty || sm.Meta.ExpectEmpty.All
		if multi {
			opts.Inputs = map[string][]byte{}
			for _, c := range sm.Inputs {
				opts.Inputs[c.Input] = c.Text
			}
			opts.ExpectEmptyInputs = append(opts.ExpectEmptyInputs, sm.Meta.ExpectEmpty.Inputs...)
		} else {
			opts.Text = sm.Text
		}
	case in.Text != nil:
		opts.Text = []byte(*in.Text)
	default:
		opts.Inputs = map[string][]byte{}
		for n, c := range in.Inputs {
			opts.Inputs[n] = []byte(c)
		}
	}
	res, err := guard.Reduce(d.fsys, opts)
	if blocked, ok := guard.IsBlocked(err); ok {
		return nil, &fixedError{msg: blockedMessage(blocked, s.opts.AnonymizeKey != nil)}
	}
	var re *guard.ReduceError
	if errors.As(err, &re) {
		return nil, failf(d.fsys, "%s", re.Message)
	}
	if err != nil {
		return nil, failf(d.fsys, "%v", err)
	}
	if d.inLibrary {
		res.SetLibrary(d.id, d.digest)
	}
	return &reply{payload: res, fsys: guard.OverlayFS(d.fsys, res.Files)}, nil
}

// --- check ---

type checkInput struct {
	Parser   string  `json:"parser,omitempty" jsonschema:"the parser id, <platform>/<software_version>/<command_stem>; may be left out with a draft template (which then has no samples)"`
	Template *string `json:"template,omitempty" jsonschema:"a draft template to check in place of the stored one"`
	Schema   *string `json:"schema,omitempty" jsonschema:"a draft schema.yang to check with the draft template"`
}

func (s *server) check(ctx context.Context, in checkInput) (*reply, error) {
	if in.Schema != nil && in.Template == nil {
		return nil, failf(nil, "a draft schema needs a draft template")
	}
	for what, v := range map[string]*string{"template": in.Template, "schema": in.Schema} {
		if err := checkSize(what, v); err != nil {
			return nil, err
		}
	}
	d, err := s.draftFor(ctx, in.Parser, in.Template, in.Schema, false, nil)
	if err != nil {
		return nil, err
	}
	if d.approval != "" {
		return &reply{needsApproval: d.approval}, nil
	}
	res, err := d.p.Check()
	if err != nil {
		return nil, failf(d.fsys, "%v", err)
	}
	r := &reply{payload: res, fsys: d.fsys, stored: d.storedFS}
	if d.inLibrary {
		// The check carries the parser's samples, approved outputs and
		// reports built from them.
		r.sources = []string{d.stored.Dir}
	}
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
// that come from the draft: the parser-level failures and warnings, each
// report's template (and schema) and its copy of the parser-level failures,
// and the template_text of every sample-level failure (see
// sampleTemplateText).
func draftCheckPointers(at string, res *parser.CheckResult, draftSchema bool) []string {
	ptrs := []string{at + "/failures", at + "/warnings"}
	for i := range res.Samples {
		ptrs = append(ptrs, sampleTemplateText(at+"/samples/"+strconv.Itoa(i), &res.Samples[i])...)
	}
	for i, rep := range res.Reports {
		base := at + "/reports/" + strconv.Itoa(i)
		ptrs = append(ptrs, base+"/template")
		if draftSchema {
			ptrs = append(ptrs, base+"/schema")
		}
		for k := range rep.Failures {
			if k < len(res.Failures) {
				ptrs = append(ptrs, base+"/failures/"+strconv.Itoa(k))
			} else {
				ptrs = append(ptrs, base+"/failures/"+strconv.Itoa(k)+"/template_text")
			}
		}
	}
	return ptrs
}

// sampleTemplateText are the template_text pointers of a sample's failures
// (at is the sample result's pointer). In a result of a draft template, a
// failure's template_text is a line of the draft: the LLM's own. Only that
// field: the message, lines and differences come from the sample.
func sampleTemplateText(at string, sr *parser.SampleResult) []string {
	var ptrs []string
	for _, st := range []struct {
		name string
		res  *parser.StepResult
	}{{"gate1", &sr.Gate1}, {"gate2", sr.Gate2}, {"compare", sr.Compare}} {
		if st.res == nil {
			continue
		}
		for k := range st.res.Failures {
			ptrs = append(ptrs, at+"/"+st.name+"/failures/"+strconv.Itoa(k)+"/template_text")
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

func (s *server) inferSchema(ctx context.Context, in inferInput) (*reply, error) {
	if in.Parser == "" {
		return nil, failf(nil, "infer_schema needs a parser: the schema is inferred from its samples")
	}
	if err := checkSize("template", in.Template); err != nil {
		return nil, err
	}
	rev := in.Revision
	if rev == "" {
		rev = s.opts.Now().UTC().Format(time.DateOnly)
	} else if t, err := time.Parse(time.DateOnly, rev); err != nil || t.Format(time.DateOnly) != rev {
		return nil, failf(nil, "revision %q is not a date YYYY-MM-DD", rev)
	}
	d, err := s.draftFor(ctx, in.Parser, in.Template, nil, false, nil)
	if err != nil {
		return nil, err
	}
	if d.approval != "" {
		return &reply{needsApproval: d.approval}, nil
	}
	libFS := d.real
	if libFS == nil {
		libFS = d.fsys // a draft with no parser: no library
	}
	// Only the namespace base is read: another parser's load problem
	// (served apart, scrubbed) doesn't stop it.
	lib, _ := library.Load(libFS)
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
	r := &reply{payload: out, fsys: d.fsys, stored: d.storedFS, sources: []string{d.stored.Dir}}
	if d.draft {
		r.llm = []string{"/template"}
	}
	return r, nil
}

// --- infer_schema_json ---

type inferJSONInput struct {
	Platform      string            `json:"platform" jsonschema:"the platform, as the library's manifests name it (the module is <platform>-<command_stem>)"`
	CommandStem   string            `json:"command_stem" jsonschema:"the command stem, such as show-interface-brief"`
	Samples       map[string]string `json:"samples" jsonschema:"the samples: sample name to the command's JSON output, one JSON object each"`
	Revision      string            `json:"revision,omitempty" jsonschema:"the schema's revision date, YYYY-MM-DD (default: today, UTC)"`
	NamespaceBase string            `json:"namespace_base,omitempty" jsonschema:"the namespace base (default: the library's for the platform)"`
}

type inferJSONResult struct {
	Failures      []parser.Failure      `json:"failures"`
	FormatVersion int                   `json:"format_version"`
	KeyCandidates []parser.KeyCandidate `json:"key_candidates"`
	Kind          string                `json:"kind"`
	LibraryDigest string                `json:"library_digest"`
	LibraryID     string                `json:"library_id"`
	Message       string                `json:"message,omitempty"`
	Module        string                `json:"module,omitempty"`
	Namespace     string                `json:"namespace,omitempty"`
	Passed        bool                  `json:"passed"`
	Schema        string                `json:"schema,omitempty"`
	// SingleObjectPaths are the containers: paths every sample gives as an
	// object, never an array (a one-row table among them).
	SingleObjectPaths []string `json:"single_object_paths"`
}

// MaxJSONInferNodes bounds the schema nodes infer_schema_json infers.
const MaxJSONInferNodes = 5000

func (s *server) inferSchemaJSON(ctx context.Context, in inferJSONInput) (*reply, error) {
	if in.Platform == "" || in.CommandStem == "" {
		return nil, failf(nil, "infer_schema_json needs a platform and a command_stem, which name the schema (module <platform>-<command_stem>)")
	}
	if len(in.Samples) == 0 {
		return nil, failf(nil, "infer_schema_json needs samples: {sample name: the command's JSON output}")
	}
	if err := checkInputsSize(in.Samples); err != nil {
		return nil, err
	}
	rev := in.Revision
	if rev == "" {
		rev = s.opts.Now().UTC().Format(time.DateOnly)
	} else if t, err := time.Parse(time.DateOnly, rev); err != nil || t.Format(time.DateOnly) != rev {
		return nil, failf(nil, "revision %q is not a date YYYY-MM-DD", rev)
	}
	v, err := s.readView(limitsOf(ctx))
	if err != nil {
		return nil, err
	}
	fsys := v.fsys
	base := in.NamespaceBase
	if base == "" {
		// The library on disk, arranged by command, not the view of it.
		real, err := v.real()
		if err != nil {
			return nil, err
		}
		lib, err := library.Load(real)
		if err != nil {
			return nil, failf(fsys, "the library doesn't load, so the schema's namespace can't be told (pass namespace_base to give it): %v", err)
		}
		for _, p := range lib.Platforms {
			// Matched as the module name is made: by the cleaned name.
			if parser.CleanName(p.Config.Platform) == parser.CleanName(in.Platform) {
				base = p.NamespaceBase(lib.Config)
			}
		}
		if base == "" {
			return nil, failf(fsys, "the library has no platform %q (none whose cleaned name is %q), so the schema's namespace base can't be told: pass namespace_base to give it", in.Platform, parser.CleanName(in.Platform))
		}
	}
	samples := make([]parser.JSONSample, 0, len(in.Samples))
	for _, n := range sortedKeysOf(in.Samples) {
		samples = append(samples, parser.JSONSample{Name: n, Data: []byte(in.Samples[n])})
	}
	out := &inferJSONResult{Failures: []parser.Failure{}, FormatVersion: parser.ResultFormatVersion, KeyCandidates: []parser.KeyCandidate{}, SingleObjectPaths: []string{}, Kind: KindInferSchemaJSON, LibraryDigest: v.digest, LibraryID: v.id}
	res, err := parser.InferJSONSchema(samples, parser.JSONInferOptions{Platform: in.Platform, CommandStem: in.CommandStem, NamespaceBase: base, Revision: rev, MaxNodes: MaxJSONInferNodes, Limits: limitsOf(ctx)})
	var ie *parser.InferError
	switch {
	case errors.As(err, &ie):
		// The samples' failure is an answer, not a failed call.
		out.Message = ie.Message
		out.Failures = append(out.Failures, ie.Failures...)
	case err != nil:
		return nil, failf(nil, "%v", err)
	default:
		out.Passed = true
		out.Module, out.Namespace, out.Schema = res.Module, res.Namespace, string(res.Schema)
		out.KeyCandidates, out.SingleObjectPaths = res.KeyCandidates, res.SingleObjectPaths
	}
	// Everything in the reply is built from the samples the LLM passed
	// (and the library's namespace base, which holds no sample data).
	return &reply{payload: out, fsys: fsys, llm: []string{""}}, nil
}

// --- run_tests ---

type testInput struct {
	Paths []string `json:"paths,omitempty" jsonschema:"library-relative platform, software version or parser folders to test; empty tests the whole library"`
}

func (s *server) runTests(ctx context.Context, in testInput) (*reply, error) {
	v, err := s.readView(limitsOf(ctx))
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(in.Paths))
	for i, p := range in.Paths {
		paths[i] = strings.TrimPrefix(strings.TrimRight(p, "/"), "./")
		// A path naming a left-out parser, or inside one, gets its fixed
		// message; a platform or version folder holding one is served
		// without it.
		for _, d := range v.leftOut {
			if paths[i] == d || strings.HasPrefix(paths[i], d+"/") {
				return nil, leftOutError(d)
			}
		}
	}
	// SkipUnapproved: see list_parsers.
	real, err := v.real()
	if err != nil {
		return nil, err
	}
	res, err := library.Test(real, &library.TestOptions{Paths: paths, GottpVersion: s.opts.Version, Limits: v.lim, SkipUnapproved: true, YANGDirs: s.opts.YANGDirs})
	if err != nil {
		return nil, failf(v.fsys, "%v", err)
	}
	// A model-made, unapproved parser is reported unapproved only, as the
	// runner reports and counts it (parsers_unapproved, samples_unapproved,
	// and the run fails), but without the gates' details the runner keeps
	// for a person: they are built from its samples.
	for i, c := range res.Parsers {
		if c.Unapproved {
			// Its warnings go with its details, and so out of the count.
			res.Summary.ParserWarnings -= len(c.Warnings)
			res.Parsers[i] = unapprovedOnly(c)
		}
	}
	res.Problems = v.scrubProblems(res.Problems)
	// A run whose selection holds a parser left out of the anonymized
	// copy, or a withheld sample, didn't test all of it: it never passes.
	// Each withheld sample gets a problem with a fixed message (its path
	// is in the withheld list list_parsers serves).
	selected := func(f string) bool {
		in := len(paths) == 0
		for _, p := range paths {
			in = in || p == "." || f == p || strings.HasPrefix(f, p+"/")
		}
		return in
	}
	for _, d := range v.leftOut {
		if selected(d) {
			res.Passed = false
		}
	}
	for _, w := range v.withheld {
		if selected(w) {
			res.Passed = false
			p, msg := v.scrub(w, WithheldSampleMessage)
			res.Problems = append(res.Problems, parser.Problem{Path: p, Message: msg})
		}
	}
	// The runner's digest is the real one, of the view it ran on: every
	// reply carries the server's keyed digest of the library instead.
	res.LibraryDigest = v.digest
	for i := range res.Parsers {
		res.Parsers[i].SetLibrary(res.Parsers[i].LibraryID, v.digest)
	}
	return &reply{payload: res, fsys: v.fsys}, nil
}

// --- coverage ---

type coverageInput struct {
	Paths []string `json:"paths,omitempty" jsonschema:"library-relative platform, software version or parser folders to report on; empty reports on the whole library"`
}

func (s *server) coverage(ctx context.Context, in coverageInput) (*reply, error) {
	v, err := s.readView(limitsOf(ctx))
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(in.Paths))
	for i, p := range in.Paths {
		paths[i] = strings.TrimPrefix(strings.TrimRight(p, "/"), "./")
		for _, d := range v.leftOut {
			if paths[i] == d || strings.HasPrefix(paths[i], d+"/") {
				return nil, leftOutError(d)
			}
		}
	}
	// SkipUnapproved: a model-made, unapproved parser's coverage is built
	// from its samples, as its check results are (see run_tests).
	real, err := v.real()
	if err != nil {
		return nil, err
	}
	res, err := library.Coverage(real, &library.CoverageOptions{Paths: paths, Limits: v.lim, SkipUnapproved: true})
	if err != nil {
		return nil, failf(v.fsys, "%v", err)
	}
	res.Problems = v.scrubProblems(res.Problems)
	// A withheld sample isn't in the view: the coverage leaves it out, and
	// says so with a problem with a fixed message.
	for _, w := range v.withheld {
		selected := len(paths) == 0
		for _, p := range paths {
			selected = selected || w == p || strings.HasPrefix(w, p+"/")
		}
		if selected {
			p, msg := v.scrub(w, CoverageWithheldMessage)
			res.Problems = append(res.Problems, parser.Problem{Path: p, Message: msg})
		}
	}
	res.LibraryDigest = v.digest
	return &reply{payload: res, fsys: v.fsys}, nil
}

// unapprovedOnly is the check result of a model-made, unapproved parser as
// run_tests returns it: its identity and its unapproved status, with no
// sample results, failures or reports.
func unapprovedOnly(c parser.CheckResult) parser.CheckResult {
	return parser.CheckResult{Kind: c.Kind, FormatVersion: c.FormatVersion, LibraryID: c.LibraryID, LibraryDigest: c.LibraryDigest, Parser: c.Parser, AllowlistVersion: c.AllowlistVersion, Unapproved: true, Failures: []parser.Failure{}, Warnings: []parser.Failure{}, Samples: []parser.SampleResult{}, Reports: []parser.FailureReport{}}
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
	if v.isLeftOut(dir) {
		return nil, leftOutError(dir)
	}
	if _, err := fs.Stat(v.fsys, path.Join(dir, parser.ManifestFile)); err != nil {
		if v.lib.Listed(dir) {
			// A version list names it, but its files have a problem:
			// it couldn't be put together.
			if v.anonymized {
				return nil, leftOutError(dir)
			}
			return nil, failf(nil, "parser %s doesn't load: its library files have problems (list_parsers lists them)", dir)
		}
		return nil, failf(v.fsys, "no parser %s in the library", dir)
	}
	p, err := v.load(v.fsys, dir)
	if err != nil {
		msg := fmt.Sprintf("parser %s doesn't load: %v", dir, err)
		if _, scrubbed := v.scrub(dir, msg); scrubbed == ProblemWithheldMessage {
			// The call fails: nothing from the library is returned.
			return nil, &fixedError{msg: SelfCheckMessage + " the library."}
		} else if scrubbed != msg {
			return nil, &fixedError{msg: scrubbed}
		}
		return nil, failf(v.fsys, "%s", msg)
	}
	return p, nil
}

// scrubProblems returns problems as they may be served: each one whose
// path or message holds a copy of a final-check value (view.scrub) has
// the fixed message instead.
func (v *view) scrubProblems(problems []parser.Problem) []parser.Problem {
	out := make([]parser.Problem, 0, len(problems))
	for _, pr := range problems {
		pr.Path, pr.Message = v.scrub(pr.Path, pr.Message)
		out = append(out, pr)
	}
	return out
}

func ref(p *parser.Parser) parser.ParserRef {
	return p.Ref()
}

// draft is the parser a call works on: a stored parser, or a draft template
// (and schema) in a stored parser's place or on its own.
type draft struct {
	p *parser.Parser
	// fsys is the view, with the draft's files over it.
	fsys fs.FS
	// stored and storedFS are the stored parser and the view without the
	// draft's files (for a stored parser with no draft, p and fsys).
	stored   *parser.Parser
	storedFS fs.FS
	// approval is set when the stored parser's template is model-made and
	// unapproved (needsApproval): nothing built from its samples may be
	// returned.
	approval   string
	id, digest string
	// inLibrary is false for a draft with no parser: nothing in it comes
	// from the library.
	inLibrary          bool
	draft, draftSchema bool
	// real is the view in the library's own layout (view.real).
	real fs.FS
}

// draftFor loads the parser a call names, with the draft template and schema
// over it when given. A draft is judged as save_parser would save it: with
// model provenance, so the template allowlist is strict. With no parser
// id, a draft stands alone, with no samples: a single-command parser's, or,
// when inputs names the inputs of a set the call supplies, a multi-input
// parser's reading those inputs. needSample says the call needs the
// parser's samples.
//
// A draft or a sample name on a parser whose samples MCP withholds
// (withholdsSamples, judged on the same read of the library as the call
// uses) is refused with WithheldMessage before anything parses
// the samples: the draft's reply, or how long it took, would tell what they
// hold, and so would whether a sample name exists.
func (s *server) draftFor(ctx context.Context, idArg string, template, schema *string, needSample bool, inputs []string) (*draft, error) {
	lim := limitsOf(ctx)
	if idArg == "" {
		if template == nil {
			return nil, failf(nil, "give a parser id, or a draft template")
		}
		if needSample {
			return nil, failf(nil, "a library sample needs a parser id")
		}
		id := identity{Platform: "draft", SoftwareVersion: parser.UnknownSoftwareVersion, Command: "draft"}
		if inputs != nil {
			// Each input's command is made up: a draft reads no capture of
			// the library.
			id.Command, id.Name, id.Inputs = "", "draft", map[string]string{}
			for _, n := range inputs {
				id.Inputs[n] = "draft " + n
			}
		}
		files, err := buildFiles(nil, ".", id, draftProvenance(provenanceInput{}, "", nil), *template, schema, nil)
		if err != nil {
			return nil, failf(nil, "%v", err)
		}
		fsys := overlay(nil, files)
		p, err := parser.Load(fsys, ".")
		if err != nil {
			return nil, failf(nil, "the draft doesn't load: %v", err)
		}
		p.Limits = lim
		return &draft{p: p, fsys: fsys, stored: p, storedFS: fsys, draft: true, draftSchema: schema != nil}, nil
	}
	id, err := parseID(idArg)
	if err != nil {
		return nil, err
	}
	if id.Sample != "" {
		return nil, failf(nil, "%s names a sample; give the parser, %s", id, id.ParserDir())
	}
	v, err := s.readView(lim)
	if err != nil {
		return nil, err
	}
	p, err := loadParser(v, id)
	if err != nil {
		return nil, err
	}
	if (template != nil || needSample) && s.withholdsSamples(v, p.Dir) {
		return nil, withheld(p.Dir)
	}
	real, err := v.real()
	if err != nil {
		return nil, err
	}
	d := &draft{p: p, fsys: v.fsys, stored: p, storedFS: v.fsys, id: v.id, digest: v.digest, inLibrary: true, approval: s.needsApproval(p), real: real}
	if template == nil || d.approval != "" {
		return d, nil
	}
	files, err := buildFiles(p, p.Dir, identityOf(p.Manifest), draftProvenance(provenanceInput{}, "", &p.Manifest.Provenance), *template, schema, nil)
	if err != nil {
		return nil, failf(nil, "%v", err)
	}
	d.fsys = overlay(v.fsys, files)
	if d.p, err = v.load(d.fsys, p.Dir); err != nil {
		return nil, failf(d.fsys, "the draft doesn't load: %v", err)
	}
	d.draft, d.draftSchema = true, schema != nil
	return d, nil
}

func identityOf(m parser.Manifest) identity {
	return identity{Platform: m.Platform, SoftwareVersion: m.SoftwareVersion, Command: m.Command, Name: m.Name, Inputs: m.Inputs}
}

// withheld is the call failure WithheldMessage, for the parser at dir (the
// id the call gave).
func withheld(dir string) error {
	return &fixedError{msg: WithheldMessage + " (parser " + dir + ")"}
}
