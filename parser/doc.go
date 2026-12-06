// Package parser loads one self-validating parser: a folder holding a
// manifest, a template, an optional schema, samples, the approved output for
// each sample and the version evidence that confirms a sample's software
// version.
//
// A parser folder looks like this:
//
//	manifest.yaml        identity, provenance, per-sample entries, sensitive tags
//	template.ttp         the template
//	schema.yang          optional schema
//	guard.yaml           optional accepted findings
//	samples/<name>.txt   one sample per file; each has an entry in the manifest
//	expected/<name>.json the approved output for samples/<name>.txt, if any
//	evidence/<file>.txt  version evidence, named by a sample's version_evidence
//
// Dotfiles and folders (such as .git) and *.md files are allowed anywhere and
// ignored. Any other file is a loud error, as is a manifest field gottp doesn't
// know.
//
// Parser.Gate1 runs gate 1 and the template allowlist (TemplateAllowlist)
// over every sample, and Parser.Gate2 validates every sample's output against
// schema.yang, counting YANG warnings as failures. Compare compares an output
// with its approved output, listing differences by JSON Pointer.
// Parser.Check runs every test case (gate 1, gate 2, compare) and gives a
// failure report for each failing sample; Parser.Parse runs the gates on any
// sample text, and Parser.Captures maps sample text to the variables that
// captured it (the sample guard's field layer). CheckResult, ParseResult and
// FailureReport are the engine's published result format (ResultSchema).
// Parser.InferSchema is the schema inferrer: it derives schema.yang and the
// template's yang= bindings from the template and every sample's output, and
// returns them as files; InferJSONSchema derives one command's schema the
// same way from samples of its native JSON output. Parser.Approve, a person step never offered over
// MCP, returns the approved outputs and the stamped manifest (StampManifest)
// to write, as an ApproveResult. Parser.InputsFrom builds the gottp.Inputs a
// consumer parses with from captures keyed by full command. See
// docs/PARSER_LIBRARY.md.
//
// The package reads through io/fs.FS and never writes.
package parser
