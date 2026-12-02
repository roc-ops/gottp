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
// over every sample; see docs/PARSER_LIBRARY.md.
//
// The package reads through io/fs.FS and never writes.
package parser
